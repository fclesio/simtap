// SPDX-License-Identifier: Apache-2.0

package shm

import (
	"encoding/binary"
	"errors"
	"math"
	"sync"
	"time"

	"github.com/fclesio/simtap/internal/sources"
)

// Fake maps, to run without the game (--fake) and in tests. They imitate only
// what SimTap looks at: the rF2 version counter, the vehicle count and whole
// maps whose content changes.
const (
	FakeWholeSize = 324_824
	fakeSmall     = 4096
	FakeCars      = 20
)

type fakeMap struct {
	mu  sync.RWMutex
	buf []byte
}

// Size is the fake map's size.
//
// Fake maps never change size.
//
// Returns:
//   - int: the size in bytes.
func (m *fakeMap) Size() int { return len(m.buf) }

// ReadAt copies bytes from the fake map.
//
// It reads under a lock, so the fake game's writes and the reads do not race.
//
// Parameters:
//   - dst ([]byte): where to copy.
//   - off (int): the offset.
//
// Returns:
//   - error: an error if the range is outside the map, otherwise nil.
func (m *fakeMap) ReadAt(dst []byte, off int) error {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if off < 0 || off+len(dst) > len(m.buf) {
		return errors.New("read outside the map")
	}
	copy(dst, m.buf[off:off+len(dst)])
	return nil
}

// Close does nothing: fake maps live as long as the fake game.
//
// The memory loop may close and reopen a map; the fake one stays.
//
// Returns:
//   - error: always nil.
func (m *fakeMap) Close() error { return nil }

// FakeGame updates the maps as a game would: telemetry 50 Hz, scoring 5 Hz,
// whole maps 50 Hz, the rest 1 Hz.
type FakeGame struct {
	maps  map[string]*fakeMap
	rates map[string]float64
	stop  chan struct{}
	done  chan struct{}
}

// NewFakeGame makes a map for every map of every game.
//
// Whole maps have the real size; rF2 maps with a vehicle table hold 20 cars.
//
// Returns:
//   - *FakeGame: the fake game, not started.
//
// Example:
//
//	g := shm.NewFakeGame()
//	g.Start()
//	defer g.Stop()
//	p := shm.New(g.Open, sources.All(), out, st, 200, 50, log)
func NewFakeGame() *FakeGame {
	g := &FakeGame{maps: map[string]*fakeMap{}, stop: make(chan struct{}), done: make(chan struct{}),
		rates: map[string]float64{"$rFactor2SMMP_Telemetry$": 50, "$rFactor2SMMP_Scoring$": 5, "LMU_Data": 50, "$pcars2$": 50}}
	for _, s := range sources.All() {
		size := fakeSmall
		switch {
		case s.Kind == sources.KindWhole:
			size = FakeWholeSize
		case s.Trim != nil:
			size = s.Trim.Base + sources.MaxVehicles*s.Trim.Stride
		}
		m := &fakeMap{buf: make([]byte, size)}
		if s.Trim != nil {
			binary.LittleEndian.PutUint32(m.buf[s.Trim.NOffset:], FakeCars)
		}
		g.maps[s.Mapping] = m
	}
	return g
}

// Only keeps the maps of one game.
//
// Used by tests that need a single game.
//
// Parameters:
//   - game (string): "lmu" or "ams2".
//
// Returns:
//   - *FakeGame: the same fake game, for chaining.
func (g *FakeGame) Only(game string) *FakeGame {
	for _, s := range sources.All() {
		if s.Game != game {
			delete(g.maps, s.Mapping)
		}
	}
	return g
}

// Open opens a fake map by name.
//
// It has the same contract as OpenWindows, so the loop cannot tell them apart.
//
// Parameters:
//   - name (string): the map name.
//
// Returns:
//   - Mapping: the map, or nil when the fake game has none of that name.
//   - error: always nil.
func (g *FakeGame) Open(name string) (Mapping, error) {
	if m, ok := g.maps[name]; ok {
		return m, nil
	}
	return nil, nil
}

// Start updates the maps in the background, as a game would.
//
// The maps change every 2 ms tick, each at its own rate.
//
// Side effects: starts a goroutine.
func (g *FakeGame) Start() { go g.run() }

// Stop ends the updates.
//
// It waits for the goroutine to end.
//
// Side effects: stops the goroutine.
func (g *FakeGame) Stop() {
	close(g.stop)
	<-g.done
}

// run writes the maps at their rates.
//
// Telemetry 50 Hz, Scoring 5 Hz, whole maps 50 Hz, the rest 1 Hz. rF2 maps
// follow the version protocol: begin is bumped before the write, end after.
//
// Side effects: changes the fake maps until Stop.
func (g *FakeGame) run() {
	defer close(g.done)
	t0 := time.Now()
	last := map[string]int64{}
	tk := time.NewTicker(2 * time.Millisecond)
	defer tk.Stop()
	for {
		select {
		case <-g.stop:
			return
		case <-tk.C:
		}
		t := time.Since(t0).Seconds()
		for name, m := range g.maps {
			rate := g.rates[name]
			if rate == 0 {
				rate = 1
			}
			tick := int64(t * rate)
			if v, ok := last[name]; ok && v == tick {
				continue
			}
			last[name] = tick
			m.mu.Lock()
			le := binary.LittleEndian
			if name == "LMU_Data" || name == "$pcars2$" {
				le.PutUint64(m.buf[0:], uint64(tick))
				le.PutUint64(m.buf[8:], math.Float64bits(t))
			} else {
				begin := le.Uint32(m.buf[0:]) + 1
				le.PutUint32(m.buf[0:], begin) // begin: the write started
				off := 8
				if name == "$rFactor2SMMP_Telemetry$" {
					off = 16
				}
				le.PutUint64(m.buf[off:], math.Float64bits(t))
				le.PutUint32(m.buf[4:], begin) // end: the write finished
			}
			m.mu.Unlock()
		}
	}
}
