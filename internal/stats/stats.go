// SPDX-License-Identifier: Apache-2.0

// Package stats holds the counters shared by the readers and the report.
package stats

import (
	"math"
	"sort"
	"sync"
)

// Pct is a percentile by nearest rank.
//
// The values are copied and sorted; the input is not changed.
//
// Parameters:
//   - values ([]float64): the values (not changed).
//   - p (float64): the percentile, 0 to 100.
//
// Returns:
//   - float64: the value.
//   - bool: false when values is empty.
//
// Example:
//
//	p95, ok := stats.Pct([]float64{1, 2, 3, 4}, 95)
func Pct(values []float64, p float64) (float64, bool) {
	if len(values) == 0 {
		return 0, false
	}
	s := append([]float64(nil), values...)
	sort.Float64s(s)
	k := int(math.Ceil(p/100*float64(len(s)))) - 1
	if k < 0 {
		k = 0
	}
	if k > len(s)-1 {
		k = len(s) - 1
	}
	return s[k], true
}

// Round rounds to a number of decimals.
//
// Halves round away from zero.
//
// Parameters:
//   - v (float64): the value.
//   - nd (int): the decimals.
//
// Returns:
//   - float64: the rounded value.
func Round(v float64, nd int) float64 {
	m := math.Pow(10, float64(nd))
	return math.Round(v*m) / m
}

// PctPtr is a rounded percentile for JSON.
//
// A missing percentile is written as null in JSON.
//
// Parameters:
//   - values ([]float64): the values.
//   - p (float64): the percentile, 0 to 100.
//   - nd (int): the decimals.
//
// Returns:
//   - *float64: the value, or nil when values is empty.
func PctPtr(values []float64, p float64, nd int) *float64 {
	v, ok := Pct(values, p)
	if !ok {
		return nil
	}
	r := Round(v, nd)
	return &r
}

// Stats is the state shared between the memory loop, the REST and the report.
type Stats struct {
	Mu             sync.Mutex
	State          map[uint8]string
	Frames         map[uint8]int
	Torn           map[uint8]int
	RawBytes       map[uint8]int64
	MapSize        map[uint8]int
	Polls          map[uint8]int
	LoopTicks      int
	LoopMaxLagMs   float64
	RestMs         map[uint8][]float64
	RestCalls      map[uint8]int
	RestErrors     map[uint8]int
	RestRepeats    map[uint8]int
	RestLateRounds int
	PathDt         map[string][]float64
	restLastHash   map[uint8][16]byte
	pathLast       map[string]float64
}

// New returns empty counters.
//
// Every map is created, so callers never check for nil.
//
// Returns:
//   - *Stats: the counters, ready to share between goroutines.
func New() *Stats {
	return &Stats{State: map[uint8]string{}, Frames: map[uint8]int{}, Torn: map[uint8]int{},
		RawBytes: map[uint8]int64{}, MapSize: map[uint8]int{}, Polls: map[uint8]int{},
		RestMs: map[uint8][]float64{}, RestCalls: map[uint8]int{}, RestErrors: map[uint8]int{},
		RestRepeats: map[uint8]int{}, PathDt: map[string][]float64{},
		restLastHash: map[uint8][16]byte{}, pathLast: map[string]float64{}}
}

// SetState records a source's state.
//
// Safe from any goroutine.
//
// Parameters:
//   - id (uint8): the source id.
//   - state (string): the state.
func (s *Stats) SetState(id uint8, state string) {
	s.Mu.Lock()
	s.State[id] = state
	s.Mu.Unlock()
}

// States is a copy of every source's state.
//
// The copy can be read without the lock.
//
// Returns:
//   - map[uint8]string: state per source id.
func (s *Stats) States() map[uint8]string {
	s.Mu.Lock()
	defer s.Mu.Unlock()
	out := make(map[uint8]string, len(s.State))
	for k, v := range s.State {
		out[k] = v
	}
	return out
}

// FramesCopy is a copy of the frame counters.
//
// The copy can be read without the lock.
//
// Returns:
//   - map[uint8]int: frames per source id.
func (s *Stats) FramesCopy() map[uint8]int {
	s.Mu.Lock()
	defer s.Mu.Unlock()
	out := make(map[uint8]int, len(s.Frames))
	for k, v := range s.Frames {
		out[k] = v
	}
	return out
}

// Frame counts one stored frame.
//
// Safe from any goroutine; the memory loop calls it for every stored frame.
//
// Parameters:
//   - id (uint8): the source id.
//   - n (int): its raw size.
//   - torn (bool): whether it was marked TORN.
func (s *Stats) Frame(id uint8, n int, torn bool) {
	s.Mu.Lock()
	s.Frames[id]++
	s.RawBytes[id] += int64(n)
	if torn {
		s.Torn[id]++
	}
	s.Mu.Unlock()
}

// Poll counts one read of a whole map, changed or not.
//
// The ratio of frames to polls shows whether the cap is too low.
//
// Parameters:
//   - id (uint8): the source id.
func (s *Stats) Poll(id uint8) {
	s.Mu.Lock()
	s.Polls[id]++
	s.Mu.Unlock()
}

// RestCall counts one GET.
//
// It keeps the time per call (the last 10 to 20 thousand), the interval between
// calls of the same route, errors and repeated bodies.
//
// Parameters:
//   - id (uint8): the source id.
//   - ms (float64): how long it took.
//   - ok (bool): whether it answered 2xx.
//   - bodyHash (*[16]byte): a hash of the body, or nil.
//   - path (string): the route.
//   - t (float64): when, in seconds.
func (s *Stats) RestCall(id uint8, ms float64, ok bool, bodyHash *[16]byte, path string, t float64) {
	s.Mu.Lock()
	defer s.Mu.Unlock()
	if path != "" {
		if last, ok := s.pathLast[path]; ok {
			d := append(s.PathDt[path], t-last)
			if len(d) > 2000 {
				d = append([]float64(nil), d[1000:]...)
			}
			s.PathDt[path] = d
		}
		s.pathLast[path] = t
	}
	s.RestCalls[id]++
	m := append(s.RestMs[id], ms)
	if len(m) > 20000 {
		m = append([]float64(nil), m[10000:]...)
	}
	s.RestMs[id] = m
	if !ok {
		s.RestErrors[id]++
	}
	if bodyHash != nil {
		if last, seen := s.restLastHash[id]; seen && last == *bodyHash {
			s.RestRepeats[id]++
		}
		s.restLastHash[id] = *bodyHash
	}
}

// Tick counts one loop round and its lag.
//
// Only the worst lag is kept.
//
// Parameters:
//   - lagMs (float64): how late the round was, in ms (0 when on time).
func (s *Stats) Tick(lagMs float64) {
	s.Mu.Lock()
	s.LoopTicks++
	if lagMs > s.LoopMaxLagMs {
		s.LoopMaxLagMs = lagMs
	}
	s.Mu.Unlock()
}
