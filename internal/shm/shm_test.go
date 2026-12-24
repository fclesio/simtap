// SPDX-License-Identifier: Apache-2.0

package shm

import (
	"sync"
	"testing"
	"time"

	"github.com/fclesio/simtap/internal/record"
	"github.com/fclesio/simtap/internal/sources"
	"github.com/fclesio/simtap/internal/stats"
)

// nullSink counts what the poller stores and drops it.
type nullSink struct {
	mu     sync.Mutex
	frames int
}

// Put counts one frame.
//
// The data is not kept.
//
// Parameters:
//   - source (uint8): the source id (ignored).
//   - data ([]byte): the frame (ignored).
//   - flags (uint8): the flags (ignored).
func (n *nullSink) Put(source uint8, data []byte, flags uint8) {
	n.mu.Lock()
	n.frames++
	n.mu.Unlock()
}

// PutJSON drops a status record.
//
// Statuses are not counted.
//
// Parameters:
//   - source (uint8): the source id (ignored).
//   - v (any): the value (ignored).
func (n *nullSink) PutJSON(source uint8, v any) {}

// TestWholeMapsAreReadAtTheCap checks that whole maps are read at the full cap.
//
// With a 200 Hz loop and a 50 Hz cap, LMU_Data must be read about 50 times a
// second; scheduling from "now" read it at about 44 (one loop tick lost per read).
//
// Parameters:
//   - t (*testing.T): the test handle; failures are reported on it.
func TestWholeMapsAreReadAtTheCap(t *testing.T) {
	g := NewFakeGame().Only("lmu")
	g.Start()
	defer g.Stop()
	st := stats.New()
	p := New(g.Open, sources.LMU[:1], &nullSink{}, st, 200, 50, func(string) {})
	p.Start()
	time.Sleep(2 * time.Second)
	p.Stop()
	st.Mu.Lock()
	polls := st.Polls[record.SrcNative]
	st.Mu.Unlock()
	if hz := float64(polls) / 2; hz < 47 || hz > 51 {
		t.Fatalf("whole map read at %.1f Hz, want about 50", hz)
	}
}
