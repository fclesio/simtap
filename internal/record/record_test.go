// SPDX-License-Identifier: Apache-2.0

package record

import (
	"bytes"
	"testing"
)

// TestEncodeParseRoundTrip checks that an encoded record parses back unchanged.
//
// Header fields, payload and length survive, and the magic is STP1.
//
// Parameters:
//   - t (*testing.T): the test handle; failures are reported on it.
func TestEncodeParseRoundTrip(t *testing.T) {
	r := &Record{Source: SrcNative, Flags: FlagZlib, RunID: 7, Seq: 42, MonoNs: 1e9, WallNs: 2e9, Payload: []byte("hello")}
	b := Encode(r)
	if len(b) != HeaderSize+5 || !bytes.Equal(b[:4], Magic[:]) {
		t.Fatalf("bad encoding: % x", b[:8])
	}
	f, ok := Parse(b)
	if !ok || f.Rec.Seq != 42 || f.Rec.RunID != 7 || string(f.Rec.Payload) != "hello" || f.TotalLen != 5 {
		t.Fatalf("round trip: %+v", f)
	}
}

// TestLegacyLDE1IsRead checks that LDE1 records stay readable and other magics do not.
//
// Recordings made before SimTap use LDE1, the same layout.
//
// Parameters:
//   - t (*testing.T): the test handle; failures are reported on it.
func TestLegacyLDE1IsRead(t *testing.T) {
	b := Encode(&Record{Source: SrcAMS2Shm, Payload: []byte{1, 2, 3}})
	copy(b[:4], LegacyMagic[:])
	f, ok := Parse(b)
	if !ok || !f.LegacyName || f.Rec.Source != SrcAMS2Shm {
		t.Fatal("LDE1 must stay readable")
	}
	if _, ok := Parse(append([]byte("XXXX"), b[4:]...)); ok {
		t.Fatal("another magic must be refused")
	}
}

// TestFragmentsReassemble checks fragmenting and reassembling a large record.
//
// Every datagram fits in 1200 bytes, fragments join in any order, and an incomplete record expires.
//
// Parameters:
//   - t (*testing.T): the test handle; failures are reported on it.
func TestFragmentsReassemble(t *testing.T) {
	p := make([]byte, 5000)
	for i := range p {
		p[i] = byte(i)
	}
	r := &Record{Source: SrcRF2Telemetry, RunID: 1, Seq: 9, Payload: p}
	frags, err := Fragments(r)
	if err != nil || len(frags) != 5 {
		t.Fatalf("%d fragments, %v", len(frags), err)
	}
	for _, d := range frags {
		if len(d) > MaxDatagram {
			t.Fatalf("datagram of %d bytes", len(d))
		}
	}
	var a Reassembler
	var got *Record
	for i := len(frags) - 1; i >= 0; i-- { // out of order
		f, ok := Parse(frags[i])
		if !ok {
			t.Fatal("fragment not parsed")
		}
		got = a.Add(f, 0)
	}
	if got == nil || !bytes.Equal(got.Payload, p) {
		t.Fatal("not reassembled")
	}
	f, _ := Parse(frags[0])
	a.Add(f, 0)
	if a.Expire(5) != 1 || a.Dropped != 1 {
		t.Fatal("an incomplete record must expire")
	}
}

// TestDecoderDelta checks that delta frames decode, and wait for a key frame without their base.
//
// A delta after its base gives the new frame; a delta with a gap gives nil and is counted.
//
// Parameters:
//   - t (*testing.T): the test handle; failures are reported on it.
func TestDecoderDelta(t *testing.T) {
	a, b := []byte{1, 2, 3, 4}, []byte{1, 9, 3, 7}
	var d Decoder
	if got, _ := d.Decode(&Record{Source: 1, Seq: 0, Payload: a}); !bytes.Equal(got, a) {
		t.Fatal("key frame")
	}
	if got, _ := d.Decode(&Record{Source: 1, Seq: 1, Flags: FlagDelta, Payload: XOR(b, a)}); !bytes.Equal(got, b) {
		t.Fatal("delta frame")
	}
	if got, _ := d.Decode(&Record{Source: 1, Seq: 5, Flags: FlagDelta, Payload: XOR(b, a)}); got != nil || d.Undecodable != 1 {
		t.Fatal("a delta without its base must not decode")
	}
}
