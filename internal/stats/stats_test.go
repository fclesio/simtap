// SPDX-License-Identifier: Apache-2.0

package stats

import "testing"

// TestPct checks percentiles by nearest rank at the edges.
//
// An empty list has no percentile, and the input must stay in its order.
//
// Parameters:
//   - t (*testing.T): the test handle; failures are reported on it.
func TestPct(t *testing.T) {
	v := []float64{4, 1, 3, 2}
	for p, want := range map[float64]float64{0: 1, 25: 1, 50: 2, 95: 4, 100: 4} {
		if got, ok := Pct(v, p); !ok || got != want {
			t.Errorf("p%v: got %v %v, want %v", p, got, ok, want)
		}
	}
	if v[0] != 4 {
		t.Error("the input was sorted")
	}
	if _, ok := Pct(nil, 50); ok || PctPtr(nil, 50, 1) != nil {
		t.Error("an empty list gave a percentile")
	}
	if got := PctPtr([]float64{1.26}, 50, 1); got == nil || *got != 1.3 {
		t.Errorf("rounded percentile: %v", got)
	}
}

// TestRestCall checks what one GET adds to the counters.
//
// The interval is kept per route, a body equal to the last one of the same
// source is a repeat, and a refused call is an error.
//
// Parameters:
//   - t (*testing.T): the test handle; failures are reported on it.
func TestRestCall(t *testing.T) {
	s := New()
	a, b := [16]byte{1}, [16]byte{2}
	s.RestCall(1, 5, true, &a, "/x", 10)
	s.RestCall(1, 5, true, &a, "/x", 12)
	s.RestCall(1, 5, true, &b, "/y", 13)
	s.RestCall(1, 5, false, nil, "/x", 15)
	if s.RestCalls[1] != 4 || s.RestErrors[1] != 1 || s.RestRepeats[1] != 1 {
		t.Fatalf("%d calls, %d errors, %d repeats", s.RestCalls[1], s.RestErrors[1], s.RestRepeats[1])
	}
	if d := s.PathDt["/x"]; len(d) != 2 || d[0] != 2 || d[1] != 3 || len(s.PathDt["/y"]) != 0 {
		t.Fatalf("intervals: %v", s.PathDt)
	}
}

// TestRestCallMemoryIsBounded checks that a long race does not fill the memory.
//
// The oldest half goes when a list is full; the newest call always stays.
//
// Parameters:
//   - t (*testing.T): the test handle; failures are reported on it.
func TestRestCallMemoryIsBounded(t *testing.T) {
	s := New()
	const calls = 45000
	for i := 1; i <= calls; i++ {
		s.RestCall(1, float64(i), true, nil, "/x", float64(i))
	}
	ms := s.RestMs[1]
	if len(ms) > 20000 || len(s.PathDt["/x"]) > 2000 || ms[len(ms)-1] != calls {
		t.Fatalf("%d times, %d intervals, last %v", len(ms), len(s.PathDt["/x"]), ms[len(ms)-1])
	}
}

// TestCopiesAreSeparate checks that the copies do not share the live maps.
//
// They are read without the lock while the loop keeps counting.
//
// Parameters:
//   - t (*testing.T): the test handle; failures are reported on it.
func TestCopiesAreSeparate(t *testing.T) {
	s := New()
	s.SetState(1, "live")
	s.Frame(1, 100, true)
	st, fr := s.States(), s.FramesCopy()
	s.SetState(1, "lost")
	s.Frame(1, 50, false)
	if st[1] != "live" || fr[1] != 1 {
		t.Fatalf("the copies changed: %v %v", st, fr)
	}
	if s.Frames[1] != 2 || s.RawBytes[1] != 150 || s.Torn[1] != 1 {
		t.Fatalf("%d frames, %d bytes, %d torn", s.Frames[1], s.RawBytes[1], s.Torn[1])
	}
}
