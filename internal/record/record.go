// SPDX-License-Identifier: Apache-2.0

// Package record is the STP1 record format: the same 40-byte header for the
// .simtap file and for UDP, with large records split into fragments.
//
// Header, little-endian:
//
//	magic(4) version(u8) source(u8) flags(u8) reserved(u8) run_id(u32) seq(u32)
//	t_mono_ns(u64) t_wall_ns(u64) frag_index(u16) frag_count(u16) total_len(u32)
//
// STP1 is the same layout as LDE1, its earlier name; readers accept both.
// See docs/PROTOCOL.md.
package record

import (
	"bufio"
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
)

const (
	HeaderSize      = 40
	Version         = 2 // version 2 added FlagDelta; readers accept 1 and 2
	MaxDatagram     = 1200
	MaxFragPayload  = MaxDatagram - HeaderSize
	PingSize        = 12 // magic(4) + nonce(8)
	maxFragmentsU16 = 0xFFFF
)

var (
	Magic       = [4]byte{'S', 'T', 'P', '1'}
	LegacyMagic = [4]byte{'L', 'D', 'E', '1'}
	Ping        = []byte("STPP")
	Pong        = []byte("STPQ")
	LegacyPing  = []byte("LDEP")
	LegacyPong  = []byte("LDEQ")
)

// Flags.
const (
	FlagZlib       = 0x01
	FlagTorn       = 0x02 // the frame changed while it was copied
	FlagUnverified = 0x04
	FlagJSON       = 0x08
	FlagDelta      = 0x10 // payload is XOR with the previous frame of the source (seq-1)
)

// Source ids.
const (
	SrcNative        = 1 // LMU_Data, the game's own shared memory
	SrcRF2Telemetry  = 2
	SrcRF2Scoring    = 3
	SrcRF2Rules      = 4
	SrcRF2Extended   = 5
	SrcRF2Weather    = 6
	SrcRF2PitInfo    = 7
	SrcAMS2Shm       = 8 // Automobilista 2: the whole $pcars2$ map, raw
	SrcRESTStandings = 10
	SrcRESTStrategy  = 11
	SrcRESTGameState = 12
	SrcRESTGarage    = 13
	SrcRESTSwagger   = 14
	SrcRESTExtra     = 15 // every other read-only GET; the path is in the record
	SrcWSUI          = 16 // the LMU interface websocket, topic LiveStandings
	SrcStart         = 30
	SrcStatus        = 31
	SrcStats         = 32
	SrcSDKFile       = 33
	SrcResultsFile   = 34
)

var names = map[uint8]string{
	SrcNative: "LMU_Data", SrcRF2Telemetry: "rF2 Telemetry", SrcRF2Scoring: "rF2 Scoring",
	SrcRF2Rules: "rF2 Rules", SrcRF2Extended: "rF2 Extended", SrcRF2Weather: "rF2 Weather",
	SrcRF2PitInfo: "rF2 PitInfo", SrcAMS2Shm: "AMS2 $pcars2$",
	SrcRESTStandings: "REST standings", SrcRESTStrategy: "REST strategy/usage",
	SrcRESTGameState: "REST GetGameState", SrcRESTGarage: "REST getPlayerGarageData",
	SrcRESTSwagger: "REST swagger-schema", SrcRESTExtra: "REST extra", SrcWSUI: "WS LiveStandings",
	SrcStart: "START", SrcStatus: "STATUS", SrcStats: "STATS", SrcSDKFile: "SDK_FILE",
	SrcResultsFile: "RESULTS_FILE",
}

// SourceName is the readable name of a source id.
//
// The names are the ones in docs/PROTOCOL.md and in the logs.
//
// Parameters:
//   - id (uint8): the source id.
//
// Returns:
//   - string: the name, or "source N" for an unknown id.
//
// Example:
//
//	record.SourceName(record.SrcNative) // "LMU_Data"
func SourceName(id uint8) string {
	if n, ok := names[id]; ok {
		return n
	}
	return fmt.Sprintf("source %d", id)
}

// Record is one record; Payload is as stored or sent (compressed when FlagZlib).
type Record struct {
	Source  uint8
	Flags   uint8
	RunID   uint32
	Seq     uint32
	MonoNs  uint64
	WallNs  uint64
	Payload []byte
}

// Data is the record's payload, decompressed.
//
// Compressed payloads are inflated on every call; the result is not cached.
//
// Returns:
//   - []byte: the payload (the same slice when it is not compressed).
//   - error: an error if the zlib data is broken, otherwise nil.
func (r *Record) Data() ([]byte, error) {
	if r.Flags&FlagZlib == 0 {
		return r.Payload, nil
	}
	z, err := zlib.NewReader(bytes.NewReader(r.Payload))
	if err != nil {
		return nil, err
	}
	defer z.Close()
	return io.ReadAll(z)
}

// JSON decodes a JSON record.
//
// Control records (START, STATUS, STATS) and REST records are JSON.
//
// Parameters:
//   - v (any): a pointer to decode into.
//
// Returns:
//   - error: an error if the payload cannot be decompressed or decoded, otherwise nil.
//
// Example:
//
//	var st map[string]any
//	err := rec.JSON(&st)
func (r *Record) JSON(v any) error {
	d, err := r.Data()
	if err != nil {
		return err
	}
	return json.Unmarshal(d, v)
}

// XOR returns a new slice with a XOR b.
//
// It is the slow, simple form used by readers; the output uses a faster version.
//
// Parameters:
//   - a ([]byte): the first slice.
//   - b ([]byte): the second slice, at least as long as a.
//
// Returns:
//   - []byte: the XOR, as long as a.
func XOR(a, b []byte) []byte {
	out := make([]byte, len(a))
	for i := range a {
		out[i] = a[i] ^ b[i]
	}
	return out
}

// header appends a record's 40-byte header.
//
// Fields are little-endian; the reserved byte is 0.
//
// Parameters:
//   - dst ([]byte): the slice to append to.
//   - r (*Record): the record.
//   - fragIndex (int): this fragment's index.
//   - fragCount (int): the number of fragments.
//
// Returns:
//   - []byte: dst with the header appended.
func header(dst []byte, r *Record, fragIndex, fragCount int) []byte {
	var h [HeaderSize]byte
	copy(h[:4], Magic[:])
	h[4] = Version
	h[5] = r.Source
	h[6] = r.Flags
	le := binary.LittleEndian
	le.PutUint32(h[8:], r.RunID)
	le.PutUint32(h[12:], r.Seq)
	le.PutUint64(h[16:], r.MonoNs)
	le.PutUint64(h[24:], r.WallNs)
	le.PutUint16(h[32:], uint16(fragIndex))
	le.PutUint16(h[34:], uint16(fragCount))
	le.PutUint32(h[36:], uint32(len(r.Payload)))
	return append(dst, h[:]...)
}

// Encode is a whole record as written to a file (fragment 0 of 1).
//
// Files hold records like this one after another.
//
// Parameters:
//   - r (*Record): the record.
//
// Returns:
//   - []byte: header and payload.
func Encode(r *Record) []byte {
	b := header(make([]byte, 0, HeaderSize+len(r.Payload)), r, 0, 1)
	return append(b, r.Payload...)
}

// Fragments splits a record into UDP datagrams of at most 1200 bytes.
//
// Each fragment has the full header with its index and the total payload length.
//
// Parameters:
//   - r (*Record): the record.
//
// Returns:
//   - [][]byte: the datagrams, in order.
//   - error: an error if the record needs more than 65535 fragments, otherwise nil.
func Fragments(r *Record) ([][]byte, error) {
	p := r.Payload
	count := (len(p) + MaxFragPayload - 1) / MaxFragPayload
	if count < 1 {
		count = 1
	}
	if count > maxFragmentsU16 {
		return nil, fmt.Errorf("record too large for UDP: %d bytes", len(p))
	}
	out := make([][]byte, count)
	for i := 0; i < count; i++ {
		lo, hi := i*MaxFragPayload, (i+1)*MaxFragPayload
		if hi > len(p) {
			hi = len(p)
		}
		b := header(make([]byte, 0, HeaderSize+hi-lo), r, i, count)
		out[i] = append(b, p[lo:hi]...)
	}
	return out, nil
}

// Fragment is one parsed datagram: the record carries only this piece.
type Fragment struct {
	Rec        Record
	FragIndex  int
	FragCount  int
	TotalLen   int
	LegacyName bool // LDE1
}

// IsRecordMagic reports whether bytes start with STP1 or LDE1.
//
// Only the first four bytes are looked at.
//
// Parameters:
//   - b ([]byte): the bytes.
//
// Returns:
//   - bool: true for either magic.
func IsRecordMagic(b []byte) bool {
	return len(b) >= 4 && (bytes.Equal(b[:4], Magic[:]) || bytes.Equal(b[:4], LegacyMagic[:]))
}

// Parse reads one datagram, or a header followed by its payload.
//
// STP1 and LDE1, versions 1 and 2, are accepted; the payload slice points into b.
//
// Parameters:
//   - b ([]byte): the bytes.
//
// Returns:
//   - Fragment: the fragment.
//   - bool: false when b is not a valid record.
//
// Example:
//
//	if f, ok := record.Parse(datagram); ok {
//		rec := reassembler.Add(f, now)
//	}
func Parse(b []byte) (Fragment, bool) {
	if len(b) < HeaderSize || !IsRecordMagic(b) || (b[4] != 1 && b[4] != Version) {
		return Fragment{}, false
	}
	le := binary.LittleEndian
	f := Fragment{
		Rec: Record{Source: b[5], Flags: b[6], RunID: le.Uint32(b[8:]), Seq: le.Uint32(b[12:]),
			MonoNs: le.Uint64(b[16:]), WallNs: le.Uint64(b[24:]), Payload: b[HeaderSize:]},
		FragIndex: int(le.Uint16(b[32:])), FragCount: int(le.Uint16(b[34:])),
		TotalLen: int(le.Uint32(b[36:])), LegacyName: b[0] == 'L',
	}
	if f.FragCount < 1 || f.FragIndex >= f.FragCount {
		return Fragment{}, false
	}
	return f, true
}

// Decoder undoes FlagDelta: it keeps the last frame of each (run, source).
type Decoder struct {
	last        map[[2]uint32]lastFrame
	Undecodable int
}

type lastFrame struct {
	seq  uint32
	data []byte
}

// Decode returns a record's frame, undoing the delta.
//
// A delta needs the previous frame of the same run and source (seq-1, same
// size); without it the frame cannot be decoded until the next key frame.
//
// Parameters:
//   - r (*Record): the record.
//
// Returns:
//   - []byte: the frame, or nil when a delta's base is missing (counted in Undecodable).
//   - error: an error if the payload cannot be decompressed, otherwise nil.
//
// Side effects: remembers the frame as the base of the next delta.
func (d *Decoder) Decode(r *Record) ([]byte, error) {
	if d.last == nil {
		d.last = map[[2]uint32]lastFrame{}
	}
	data, err := r.Data()
	if err != nil {
		return nil, err
	}
	key := [2]uint32{r.RunID, uint32(r.Source)}
	if r.Flags&FlagDelta != 0 {
		base, ok := d.last[key]
		if !ok || base.seq != r.Seq-1 || len(base.data) != len(data) {
			delete(d.last, key)
			d.Undecodable++
			return nil, nil
		}
		data = XOR(data, base.data)
	}
	if r.Flags&FlagJSON == 0 {
		d.last[key] = lastFrame{r.Seq, data}
	}
	return data, nil
}

// Reassembler joins fragments by (run, source, seq).
type Reassembler struct {
	TimeoutS float64
	Dropped  int
	pending  map[[3]uint32]*partial
}

type partial struct {
	t     float64
	count int
	parts map[int][]byte
	rec   Record
}

// Add takes one fragment and returns the record when it is complete.
//
// Fragments may arrive in any order.
//
// Parameters:
//   - f (Fragment): the fragment (its payload is copied).
//   - now (float64): the time in seconds, for expiry.
//
// Returns:
//   - *Record: the whole record, or nil while fragments are missing.
func (a *Reassembler) Add(f Fragment, now float64) *Record {
	if f.FragCount == 1 {
		r := f.Rec
		r.Payload = append([]byte(nil), f.Rec.Payload...)
		return &r
	}
	if a.pending == nil {
		a.pending = map[[3]uint32]*partial{}
	}
	key := [3]uint32{f.Rec.RunID, uint32(f.Rec.Source), f.Rec.Seq}
	p := a.pending[key]
	if p == nil {
		p = &partial{t: now, count: f.FragCount, parts: map[int][]byte{}, rec: f.Rec}
		a.pending[key] = p
	}
	p.parts[f.FragIndex] = append([]byte(nil), f.Rec.Payload...)
	if len(p.parts) < p.count {
		return nil
	}
	delete(a.pending, key)
	var buf bytes.Buffer
	for i := 0; i < p.count; i++ {
		buf.Write(p.parts[i])
	}
	r := p.rec
	r.Payload = buf.Bytes()
	return &r
}

// Expire drops records still incomplete after the timeout (1 s by default).
//
// A record whose fragments were lost must not wait forever.
//
// Parameters:
//   - now (float64): the time in seconds.
//
// Returns:
//   - int: how many were dropped now (also added to Dropped).
func (a *Reassembler) Expire(now float64) int {
	t := a.TimeoutS
	if t == 0 {
		t = 1.0
	}
	n := 0
	for k, p := range a.pending {
		if now-p.t > t {
			delete(a.pending, k)
			n++
		}
	}
	a.Dropped += n
	return n
}

// ErrBadRecord is a file with something that is not a record.
var ErrBadRecord = errors.New("not a record")

// Reader reads records from a file; a record cut at the end (a crash) is ignored.
type Reader struct {
	r   *bufio.Reader
	off int64
}

// NewReader reads records from a stream.
//
// Records are read one by one with Next.
//
// Parameters:
//   - r (io.Reader): the stream.
//
// Returns:
//   - *Reader: the reader, with a 1 MB buffer.
func NewReader(r io.Reader) *Reader { return &Reader{r: bufio.NewReaderSize(r, 1<<20)} }

// Next returns the next record.
//
// A record cut at the end (a crash) ends the stream quietly.
//
// Returns:
//   - *Record: the record.
//   - error: io.EOF at the end, or ErrBadRecord with the byte offset.
func (rd *Reader) Next() (*Record, error) {
	head := make([]byte, HeaderSize)
	if _, err := io.ReadFull(rd.r, head); err != nil {
		return nil, io.EOF
	}
	f, ok := Parse(head)
	if !ok {
		return nil, fmt.Errorf("%w at byte %d", ErrBadRecord, rd.off)
	}
	payload := make([]byte, f.TotalLen)
	if _, err := io.ReadFull(rd.r, payload); err != nil {
		return nil, io.EOF
	}
	rd.off += int64(HeaderSize + f.TotalLen)
	r := f.Rec
	r.Payload = payload
	return &r, nil
}

// ReadFile calls a function for each record of a file.
//
// A record cut at the end of the file (a crash) is ignored.
//
// Parameters:
//   - path (string): the file.
//   - fn (func(*Record) error): called for each record; an error stops the reading.
//
// Returns:
//   - error: an error opening or reading the file, or the first error of fn, otherwise nil.
//
// Example:
//
//	n := 0
//	err := record.ReadFile("capture.simtap", func(r *record.Record) error { n++; return nil })
func ReadFile(path string, fn func(*Record) error) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	rd := NewReader(f)
	for {
		r, err := rd.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return fmt.Errorf("%s: %w", path, err)
		}
		if err := fn(r); err != nil {
			return err
		}
	}
}
