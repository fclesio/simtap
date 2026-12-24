// SPDX-License-Identifier: Apache-2.0

// Package shm reads the games' shared memory, read-only, and stores a frame
// only when it changed.
//
//   - versioned maps (the rF2 plugin): a version counter, begin before the write
//     and end after; a copy whose counters disagree is retried, then marked torn;
//   - whole maps (LMU_Data, $pcars2$): two equal copies in a row are a whole
//     frame; a frame equal to the last one is not stored. At most NativeHz.
package shm

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"time"

	"github.com/fclesio/simtap/internal/record"
	"github.com/fclesio/simtap/internal/sources"
	"github.com/fclesio/simtap/internal/stats"
)

// Mapping is one open shared-memory map.
type Mapping interface {
	Size() int
	// ReadAt copies len(dst) bytes from offset off.
	ReadAt(dst []byte, off int) error
	Close() error
}

// Opener opens a map by name: (nil, nil) when it does not exist.
type Opener func(name string) (Mapping, error)

// Sink receives frames (the output queue).
type Sink interface {
	Put(source uint8, data []byte, flags uint8)
	PutJSON(source uint8, v any)
}

const (
	retryOpen   = 2 * time.Second
	staleAfter  = 10 * time.Second
	staleReopen = 5 * time.Second
	tornRetries = 3
	stallLog    = 250 * time.Millisecond // a late round longer than this is written to the log
)

type src struct {
	s         sources.Shm
	m         Mapping
	state     string
	nextOpen  time.Time
	lastBegin uint32
	hasBegin  bool
	last      []byte // the last stored frame of a whole map
	a, b      []byte // scratch copies
	lastFrame time.Time
	nextWhole time.Time
	reopenAt  time.Time
}

// Poller is the memory loop.
type Poller struct {
	open        Opener
	srcs        []*src
	out         Sink
	st          *stats.Stats
	period      time.Duration
	wholePeriod time.Duration
	log         func(string)
	stop        chan struct{}
	done        chan struct{}
}

// New makes the memory loop.
//
// No map is opened until Start.
//
// Parameters:
//   - open (Opener): opens a map by name (Windows or the fake game).
//   - maps ([]sources.Shm): the maps to read.
//   - out (Sink): where frames and statuses go.
//   - st (*stats.Stats): the shared counters.
//   - hz (float64): the loop rate (200).
//   - wholeHz (float64): the cap for whole maps (50).
//   - log (func(string)): the component's log.
//
// Returns:
//   - *Poller: the loop, not started.
//
// Example:
//
//	p := shm.New(shm.OpenWindows, sources.All(), out, st, 200, 50, log)
//	p.Start()
//	defer p.Stop()
func New(open Opener, maps []sources.Shm, out Sink, st *stats.Stats, hz, wholeHz float64, log func(string)) *Poller {
	p := &Poller{open: open, out: out, st: st, log: log,
		period:      time.Duration(float64(time.Second) / hz),
		wholePeriod: time.Duration(float64(time.Second) / wholeHz),
		stop:        make(chan struct{}), done: make(chan struct{})}
	for _, s := range maps {
		p.srcs = append(p.srcs, &src{s: s})
	}
	return p
}

// Start runs the loop in the background.
//
// Maps that do not exist yet are tried every 2 s.
//
// Side effects: starts a goroutine that reads the maps.
func (p *Poller) Start() { go p.run() }

// Stop ends the loop and closes the maps.
//
// It waits for the loop's current round to end.
//
// Side effects: unmaps every view.
func (p *Poller) Stop() {
	close(p.stop)
	<-p.done
	for _, s := range p.srcs {
		if s.m != nil {
			s.m.Close()
			s.m = nil
		}
	}
}

// setState records a change of a map's state (open, live, stale, waiting).
//
// Only a change is recorded; the same state twice does nothing.
//
// Parameters:
//   - s (*src): the map.
//   - state (string): the new state.
//   - detail (string): why, or "".
//
// Side effects: updates stats, sends a STATUS record, logs.
func (p *Poller) setState(s *src, state, detail string) {
	if s.state == state {
		return
	}
	s.state = state
	p.st.SetState(s.s.ID, state)
	p.out.PutJSON(record.SrcStatus, map[string]any{"source": s.s.ID, "name": s.s.Mapping, "state": state, "detail": detail})
	msg := fmt.Sprintf("[%s] %s", record.SourceName(s.s.ID), state)
	if detail != "" {
		msg += " — " + detail
	}
	p.log(msg)
}

// openSrc tries to open a map.
//
// A missing map is tried again 2 s later.
//
// Parameters:
//   - s (*src): the map.
//   - now (time.Time): the loop's time.
//
// Side effects: opens a read-only view, records its size and state.
func (p *Poller) openSrc(s *src, now time.Time) {
	m, err := p.open(s.s.Mapping)
	if m == nil {
		detail := "the map does not exist (game closed or source off)"
		if err != nil {
			detail = err.Error()
		}
		p.setState(s, "waiting", detail)
		s.nextOpen = now.Add(retryOpen)
		return
	}
	s.m = m
	s.lastFrame = now
	s.reopenAt = now.Add(staleReopen)
	p.st.Mu.Lock()
	p.st.MapSize[s.s.ID] = m.Size()
	p.st.Mu.Unlock()
	if s.state != "stale" {
		p.setState(s, "open", fmt.Sprintf("%d bytes", m.Size()))
	}
}

// checkStale handles a map with no new frame.
//
// After 10 s it is stale (game paused or closed); 5 s later the map is reopened,
// because a game that restarted creates a new one.
//
// Parameters:
//   - s (*src): the map.
//   - now (time.Time): the loop's time.
//
// Side effects: may change the state and reopen the map.
func (p *Poller) checkStale(s *src, now time.Time) {
	if now.Sub(s.lastFrame) < staleAfter {
		return
	}
	if s.state != "stale" {
		p.setState(s, "stale", "no new frame for 10 s (paused or game closed)")
		s.reopenAt = now.Add(staleReopen)
		return
	}
	if !now.Before(s.reopenAt) {
		s.m.Close()
		s.m = nil
		p.openSrc(s, now)
		if s.m != nil {
			s.lastFrame = now.Add(-staleAfter) // stays stale until a new frame
		}
	}
}

// emit stores one frame.
//
// The state becomes live on the first frame.
//
// Parameters:
//   - s (*src): the map.
//   - data ([]byte): the frame (the output owns it).
//   - flags (uint8): TORN or 0.
//   - now (time.Time): the loop's time.
//
// Side effects: queues the record, counts it, marks the map live.
func (p *Poller) emit(s *src, data []byte, flags uint8, now time.Time) {
	s.lastFrame = now
	p.st.Frame(s.s.ID, len(data), flags&record.FlagTorn != 0)
	p.out.Put(s.s.ID, data, flags)
	if s.state != "live" {
		p.setState(s, "live", "")
	}
}

// grow returns a slice of length n, reusing b's memory when it is big enough.
//
// It avoids an allocation per read in the memory loop.
//
// Parameters:
//   - b ([]byte): the slice to reuse.
//   - n (int): the length needed.
//
// Returns:
//   - []byte: a slice of length n.
func grow(b []byte, n int) []byte {
	if cap(b) < n {
		return make([]byte, n)
	}
	return b[:n]
}

// copySize is how much of a map to copy.
//
// Maps with a vehicle table are cut after the last vehicle; a vehicle count out
// of range means the copy is not trusted.
//
// Parameters:
//   - s (*src): the map.
//
// Returns:
//   - int: the bytes to copy.
//   - bool: true when the vehicle count is out of range.
//   - error: an error reading the map, otherwise nil.
func (p *Poller) copySize(s *src) (int, bool, error) {
	size := s.m.Size()
	t := s.s.Trim
	if t == nil {
		return size, false, nil
	}
	var n4 [4]byte
	if err := s.m.ReadAt(n4[:], t.NOffset); err != nil {
		return 0, false, err
	}
	n := int(int32(binary.LittleEndian.Uint32(n4[:])))
	if n < 0 || n > sources.MaxVehicles {
		return size, true, nil
	}
	return min(size, t.Base+n*t.Stride), false, nil
}

// pollVersioned reads a map with a version counter (the rF2 plugin).
//
// Nothing happens while the counter is the same. When it changed, the map is
// copied until begin and end agree (up to 3 tries); otherwise the frame is
// stored marked TORN.
//
// Parameters:
//   - s (*src): the map.
//   - now (time.Time): the loop's time.
//
// Returns:
//   - error: an error reading the map, otherwise nil.
func (p *Poller) pollVersioned(s *src, now time.Time) error {
	var hdr [8]byte
	if err := s.m.ReadAt(hdr[:4], 0); err != nil {
		return err
	}
	begin := binary.LittleEndian.Uint32(hdr[:4])
	if s.hasBegin && begin == s.lastBegin {
		p.checkStale(s, now)
		return nil
	}
	var data []byte
	flags := uint8(record.FlagTorn)
	for i := 0; i < tornRetries; i++ {
		if err := s.m.ReadAt(hdr[:4], 0); err != nil {
			return err
		}
		begin = binary.LittleEndian.Uint32(hdr[:4])
		size, badN, err := p.copySize(s)
		if err != nil {
			return err
		}
		data = make([]byte, size)
		if err := s.m.ReadAt(data, 0); err != nil {
			return err
		}
		if err := s.m.ReadAt(hdr[4:8], 4); err != nil {
			return err
		}
		end := binary.LittleEndian.Uint32(hdr[4:8])
		if begin == end && len(data) >= 4 && binary.LittleEndian.Uint32(data) == begin && !badN {
			flags = 0
			break
		}
	}
	if len(data) >= 4 {
		s.lastBegin = binary.LittleEndian.Uint32(data)
	} else {
		s.lastBegin = begin
	}
	s.hasBegin = true
	p.emit(s, data, flags, now)
	return nil
}

// pollWhole reads a whole map (LMU_Data, $pcars2$), at most at the cap.
//
// Two equal copies in a row make a whole frame (up to 3 tries, otherwise TORN).
// A frame equal to the last stored one is not stored again. The scratch buffers
// are reused; only a new frame allocates. Reads are scheduled from the previous
// deadline, not from "now", so the loop's 5 ms ticks do not stretch a 20 ms
// period to 25 ms (a real race read at 44 Hz instead of 50).
//
// Parameters:
//   - s (*src): the map.
//   - now (time.Time): the loop's time.
//
// Returns:
//   - error: an error reading the map, otherwise nil.
func (p *Poller) pollWhole(s *src, now time.Time) error {
	if now.Before(s.nextWhole) {
		return nil
	}
	s.nextWhole = s.nextWhole.Add(p.wholePeriod)
	if now.Sub(s.nextWhole) > p.wholePeriod { // first read, or far behind: start again from now
		s.nextWhole = now.Add(p.wholePeriod)
	}
	p.st.Poll(s.s.ID)
	size := s.m.Size()
	s.a, s.b = grow(s.a, size), grow(s.b, size)
	flags := uint8(record.FlagTorn)
	for i := 0; i < tornRetries; i++ {
		if err := s.m.ReadAt(s.a, 0); err != nil {
			return err
		}
		if err := s.m.ReadAt(s.b, 0); err != nil {
			return err
		}
		if bytes.Equal(s.a, s.b) { // two equal copies: a whole frame
			flags = 0
			break
		}
	}
	if s.last != nil && bytes.Equal(s.a, s.last) {
		p.checkStale(s, now)
		return nil
	}
	frame := append(make([]byte, 0, size), s.a...) // the output keeps it; the scratch is reused
	s.last = frame
	p.emit(s, frame, flags, now)
	return nil
}

// poll handles one map in one loop round.
//
// It opens the map when needed and reads it; a read error closes the map and
// tries again 2 s later.
//
// Parameters:
//   - s (*src): the map.
//   - now (time.Time): the loop's time.
func (p *Poller) poll(s *src, now time.Time) {
	if s.m == nil {
		if !now.Before(s.nextOpen) {
			p.openSrc(s, now)
		}
		if s.m == nil {
			return
		}
	}
	var err error
	if s.s.Kind == sources.KindWhole {
		err = p.pollWhole(s, now)
	} else {
		err = p.pollVersioned(s, now)
	}
	if err != nil {
		s.m.Close()
		s.m = nil
		s.last, s.hasBegin = nil, false
		p.setState(s, "waiting", "read error: "+err.Error())
		s.nextOpen = now.Add(retryOpen)
	}
}

// run is the loop: every map once per period (5 ms at 200 Hz).
//
// A late round does not pile up: the next one starts from now, and the lag is
// counted in the stats; a round more than 250 ms late is written to the log
// with its delay (on real races about one an hour, with the CPU idle: Windows
// gave the time to something else). One timer serves the whole loop.
//
// Side effects: reads the maps until Stop.
func (p *Poller) run() {
	defer close(p.done)
	next := time.Now()
	timer := time.NewTimer(time.Hour) // one timer for the whole loop: no allocation per round
	defer timer.Stop()
	for {
		now := time.Now()
		for _, s := range p.srcs {
			p.poll(s, now)
		}
		next = next.Add(p.period)
		delay := time.Until(next)
		if delay > 0 {
			p.st.Tick(0)
			timer.Reset(delay)
			select {
			case <-p.stop:
				return
			case <-timer.C:
			}
		} else {
			p.st.Tick(float64(-delay) / 1e6)
			if -delay > stallLog {
				p.log(fmt.Sprintf("[loop] %.0f ms late: SimTap did not get the CPU (frames in that time may be lost)",
					float64(-delay)/1e6))
			}
			next = time.Now() // late: carry on without piling up
			select {
			case <-p.stop:
				return
			default:
			}
		}
	}
}
