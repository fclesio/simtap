// SPDX-License-Identifier: Apache-2.0

// Package output numbers records per source, compresses them and hands them to
// the sinks (the file and UDP) on its own goroutine. A full queue drops the
// oldest record and never blocks the readers.
//
// Memory maps go as a delta: XOR with the previous frame of the same source,
// then zlib; a whole key frame every second, on the first frame, when the size
// changes or when the previous frame was dropped (about 5× smaller on real races).
package output

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"encoding/json"
	"sync"
	"time"

	"github.com/fclesio/simtap/internal/record"
)

const (
	compressMin = 256
	keyEvery    = time.Second
	shmLevel    = 6
	// otherLevel is for JSON (REST, websocket, control): 6 is 12–20% smaller than 1 on real races
	otherLevel = 6
)

// DeltaSources are the memory maps.
var DeltaSources = map[uint8]bool{
	record.SrcNative: true, record.SrcRF2Telemetry: true, record.SrcRF2Scoring: true, record.SrcRF2Rules: true,
	record.SrcRF2Extended: true, record.SrcRF2Weather: true, record.SrcRF2PitInfo: true, record.SrcAMS2Shm: true,
}

// Sink receives finished records.
type Sink interface {
	Write(r *record.Record) error
	Close() error
}

type item struct {
	source uint8
	flags  uint8
	seq    uint32
	mono   uint64
	wall   uint64
	data   []byte
}

type ref struct {
	seq  uint32
	data []byte
	key  uint64
}

// Output is the queue between the readers and the sinks.
type Output struct {
	RunID uint32
	Delta bool
	sinks []Sink
	t0    time.Time

	mu      sync.Mutex
	cond    *sync.Cond
	q       []item // ring buffer
	head, n int
	seq     map[uint8]uint32
	closing bool
	done    chan struct{}

	// counters (read under mu by Counters)
	dropped, records, sinkErrors int
	stored                       map[uint8]int64

	refs map[uint8]ref
	zw   map[int]*zlib.Writer
	zbuf bytes.Buffer
	xbuf []byte
}

// New starts the output queue.
//
// Records are numbered per source, compressed and handed to the sinks on one
// goroutine, so readers never wait for the disk or the network.
//
// Parameters:
//   - runID (uint32): this run's id, in every record.
//   - sinks ([]Sink): where finished records go (file, UDP).
//   - maxQ (int): the queue size; a full queue drops the oldest record.
//
// Returns:
//   - *Output: the running queue.
//
// Side effects: starts a goroutine.
//
// Example:
//
//	out := output.New(runID, []output.Sink{file, udp}, 4096)
//	defer out.Close()
func New(runID uint32, sinks []Sink, maxQ int) *Output {
	o := &Output{RunID: runID, Delta: true, sinks: sinks, t0: time.Now(), q: make([]item, maxQ),
		seq: map[uint8]uint32{}, stored: map[uint8]int64{}, refs: map[uint8]ref{}, zw: map[int]*zlib.Writer{},
		done: make(chan struct{})}
	o.cond = sync.NewCond(&o.mu)
	go o.run()
	return o
}

// Put queues one record.
//
// It stamps the monotonic and wall times and the source's next sequence number.
// It never blocks: when the queue is full the oldest record goes and the drop
// is counted.
//
// Parameters:
//   - source (uint8): the source id.
//   - data ([]byte): the payload; the output owns it from now on.
//   - flags (uint8): record flags (TORN, JSON).
//
// Side effects: queues the record.
func (o *Output) Put(source uint8, data []byte, flags uint8) {
	mono := uint64(time.Since(o.t0).Nanoseconds())
	wall := uint64(time.Now().UnixNano())
	o.mu.Lock()
	seq := o.seq[source]
	o.seq[source] = seq + 1
	if o.n == len(o.q) { // full: the oldest goes
		o.head = (o.head + 1) % len(o.q)
		o.n--
		o.dropped++
	}
	o.q[(o.head+o.n)%len(o.q)] = item{source, flags, seq, mono, wall, data}
	o.n++
	o.cond.Signal()
	o.mu.Unlock()
}

// PutJSON queues a JSON record.
//
// Values that cannot be encoded are dropped.
//
// Parameters:
//   - source (uint8): the source id.
//   - v (any): the value to encode.
//
// Side effects: queues the record.
func (o *Output) PutJSON(source uint8, v any) {
	b, err := json.Marshal(v)
	if err != nil {
		return
	}
	o.Put(source, b, record.FlagJSON)
}

// xorInto computes a XOR b into a reused buffer.
//
// Eight bytes at a time, then the tail.
//
// Parameters:
//   - dst ([]byte): the buffer to reuse (grown when too small).
//   - a ([]byte): the new frame.
//   - b ([]byte): the previous frame, same length.
//
// Returns:
//   - []byte: the XOR, in dst's memory.
func xorInto(dst, a, b []byte) []byte {
	if cap(dst) < len(a) {
		dst = make([]byte, len(a))
	}
	dst = dst[:len(a)]
	i := 0
	for ; i+8 <= len(a); i += 8 {
		binary.LittleEndian.PutUint64(dst[i:], binary.LittleEndian.Uint64(a[i:])^binary.LittleEndian.Uint64(b[i:]))
	}
	for ; i < len(a); i++ {
		dst[i] = a[i] ^ b[i]
	}
	return dst
}

// compress zlib-compresses a payload with a reused writer.
//
// A result that is not smaller is not used.
//
// Parameters:
//   - p ([]byte): the payload.
//   - level (int): the zlib level (6 for memory, 1 for the rest).
//
// Returns:
//   - []byte: the compressed bytes, or nil when compression does not help.
func (o *Output) compress(p []byte, level int) []byte {
	o.zbuf.Reset()
	w := o.zw[level]
	if w == nil {
		w, _ = zlib.NewWriterLevel(&o.zbuf, level)
		o.zw[level] = w
	} else {
		w.Reset(&o.zbuf)
	}
	w.Write(p)
	w.Close()
	if o.zbuf.Len() >= len(p) {
		return nil
	}
	return append([]byte(nil), o.zbuf.Bytes()...)
}

// handle turns one queued item into a record and writes it to every sink.
//
// Memory maps become a delta (XOR with the previous frame of the source) when
// the previous frame is there, has the same size and the last key frame is less
// than a second old; otherwise a key frame. Payloads of 256 bytes or more are
// compressed. A sink that fails is counted and the others still get the record.
//
// Parameters:
//   - it (item): the queued item.
//
// Side effects: writes to the sinks, updates counters.
func (o *Output) handle(it item) {
	payload, flags, level := it.data, it.flags, otherLevel
	if o.Delta && DeltaSources[it.source] {
		level = shmLevel
		r, ok := o.refs[it.source]
		if ok && r.seq == it.seq-1 && len(r.data) == len(it.data) && it.mono-r.key < uint64(keyEvery) {
			o.xbuf = xorInto(o.xbuf, it.data, r.data)
			payload, flags = o.xbuf, flags|record.FlagDelta
			o.refs[it.source] = ref{it.seq, it.data, r.key}
		} else {
			o.refs[it.source] = ref{it.seq, it.data, it.mono} // a key frame
		}
	}
	if len(payload) >= compressMin {
		if z := o.compress(payload, level); z != nil {
			payload, flags = z, flags|record.FlagZlib
		}
	}
	if flags&record.FlagDelta != 0 && flags&record.FlagZlib == 0 {
		payload = append([]byte(nil), payload...) // xbuf is reused
	}
	rec := &record.Record{Source: it.source, Flags: flags, RunID: o.RunID, Seq: it.seq,
		MonoNs: it.mono, WallNs: it.wall, Payload: payload}
	errs := 0
	for _, s := range o.sinks {
		if s.Write(rec) != nil {
			errs++
		}
	}
	o.mu.Lock()
	o.records++
	o.stored[it.source] += int64(len(payload))
	o.sinkErrors += errs
	o.mu.Unlock()
}

// run takes items off the queue until Close.
//
// It drains the queue before it ends.
//
// Side effects: writes every record to the sinks.
func (o *Output) run() {
	defer close(o.done)
	for {
		o.mu.Lock()
		for o.n == 0 && !o.closing {
			o.cond.Wait()
		}
		if o.n == 0 && o.closing {
			o.mu.Unlock()
			return
		}
		it := o.q[o.head]
		o.q[o.head] = item{}
		o.head = (o.head + 1) % len(o.q)
		o.n--
		o.mu.Unlock()
		o.handle(it)
	}
}

// Counters is a snapshot of the output's counters.
type Counters struct {
	Records, Dropped, SinkErrors int
	Stored                       map[uint8]int64
}

// Counters returns the output's counters.
//
// The numbers are a snapshot taken under the queue's lock.
//
// Returns:
//   - Counters: records written, records dropped, sink errors, stored bytes per source.
func (o *Output) Counters() Counters {
	o.mu.Lock()
	defer o.mu.Unlock()
	st := make(map[uint8]int64, len(o.stored))
	for k, v := range o.stored {
		st[k] = v
	}
	return Counters{o.records, o.dropped, o.sinkErrors, st}
}

// Close drains the queue and closes the sinks.
//
// It waits up to 10 s for the queue to empty.
//
// Side effects: flushes and closes the file, closes the UDP socket.
func (o *Output) Close() {
	o.mu.Lock()
	o.closing = true
	o.cond.Signal()
	o.mu.Unlock()
	select {
	case <-o.done:
	case <-time.After(10 * time.Second):
	}
	for _, s := range o.sinks {
		s.Close()
	}
}
