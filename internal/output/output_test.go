// SPDX-License-Identifier: Apache-2.0

package output

import (
	"bytes"
	"sync"
	"testing"

	"github.com/fclesio/simtap/internal/record"
)

type memSink struct {
	mu   sync.Mutex
	recs []*record.Record
}

// Write keeps a record in memory.
//
// The test reads the records back after Close.
//
// Parameters:
//   - r (*record.Record): the record.
//
// Returns:
//   - error: always nil.
func (m *memSink) Write(r *record.Record) error {
	m.mu.Lock()
	m.recs = append(m.recs, r)
	m.mu.Unlock()
	return nil
}

// Close does nothing for the memory sink.
//
// The records stay in memory for the test to read.
//
// Returns:
//   - error: always nil.
func (m *memSink) Close() error { return nil }

// TestFramesSurviveDeltaAndZlib checks that every frame decodes back to the bytes that went in.
//
// Fifty large frames go through delta and zlib; most are deltas, each is small, and each decodes exactly.
//
// Parameters:
//   - t (*testing.T): the test handle; failures are reported on it.
func TestFramesSurviveDeltaAndZlib(t *testing.T) {
	sink := &memSink{}
	o := New(1, []Sink{sink}, 4096)
	var frames [][]byte
	for i := 0; i < 50; i++ {
		f := make([]byte, 324_824)
		f[i] = byte(i + 1)
		f[1000+i] = 0xFF
		frames = append(frames, f)
		o.Put(record.SrcNative, append([]byte(nil), f...), 0)
	}
	o.PutJSON(record.SrcStatus, map[string]string{"state": "live"})
	o.Close()
	var d record.Decoder
	n, deltas := 0, 0
	for _, r := range sink.recs {
		if r.Source != record.SrcNative {
			continue
		}
		got, err := d.Decode(r)
		if err != nil || !bytes.Equal(got, frames[n]) {
			t.Fatalf("frame %d differs", n)
		}
		if r.Flags&record.FlagDelta != 0 {
			deltas++
		}
		if len(r.Payload) > 10_000 {
			t.Fatalf("frame %d stored with %d bytes: not compressed", n, len(r.Payload))
		}
		n++
	}
	if n != 50 || deltas < 40 {
		t.Fatalf("%d frames, %d deltas", n, deltas)
	}
}

// TestFullQueueDropsOldest checks that a full queue drops records and never blocks.
//
// A sink that blocks fills the queue; Put keeps returning and counts the drops.
//
// Parameters:
//   - t (*testing.T): the test handle; failures are reported on it.
func TestFullQueueDropsOldest(t *testing.T) {
	block := make(chan struct{})
	o := New(1, []Sink{blocking(block)}, 4)
	for i := 0; i < 20; i++ {
		o.Put(record.SrcStatus, []byte("x"), record.FlagJSON)
	}
	if c := o.Counters(); c.Dropped == 0 {
		t.Fatal("nothing dropped")
	}
	close(block)
	o.Close()
}

type blocking chan struct{}

// Write blocks until the channel closes.
//
// It holds the output goroutine, so the queue fills up.
//
// Parameters:
//   - (*record.Record): ignored.
//
// Returns:
//   - error: always nil.
func (b blocking) Write(*record.Record) error { <-b; return nil }

// Close does nothing for the blocking sink.
//
// The channel is closed by the test, not here.
//
// Returns:
//   - error: always nil.
func (b blocking) Close() error { return nil }
