// SPDX-License-Identifier: Apache-2.0

// Package health shows, in words, whether recording is healthy (the rate of
// each live map and what goes out on the network) and, when sending fails,
// the likely cause and what to do. It only counts what SimTap already measures.
package health

import (
	"fmt"
	"strings"
	"time"

	"github.com/fclesio/simtap/internal/games"
	"github.com/fclesio/simtap/internal/stats"
)

// Counters SimTap already keeps.
type Counters struct {
	Sent, SendErrors int64
	Dropped          int
	Sending          bool
}

// Health makes one line per second, and a warning when something passes a limit.
type Health struct {
	st     *stats.Stats
	shown  []games.Shown
	t      time.Time
	frames map[uint8]int
	last   Counters
}

// New makes the health line of a run.
//
// The first Update only remembers the counters; the line starts from the second.
//
// Parameters:
//   - st (*stats.Stats): the shared counters.
//
// Returns:
//   - *Health: the health line, with every game's maps.
func New(st *stats.Stats) *Health { return &Health{st: st, shown: games.ShownAll()} }

// Update makes the health line and the warning since the last call.
//
// The line has the rate of each live map and, when sending, the network
// bandwidth: "LMU 36 Hz · network 120 kB/s". The first call only remembers the
// counters and returns nothing.
//
// Parameters:
//   - now (time.Time): the time of this update.
//   - c (Counters): bytes sent, send errors, dropped records, whether sending.
//
// Returns:
//   - string: the health line, or "" when nothing is live.
//   - string: the warning, or "".
func (h *Health) Update(now time.Time, c Counters) (string, string) {
	frames := h.st.FramesCopy()
	state := h.st.States()
	if h.t.IsZero() {
		h.t, h.frames, h.last = now, frames, c
		return "", ""
	}
	dt := now.Sub(h.t).Seconds()
	if dt <= 0 {
		dt = 1e-6
	}
	var parts []string
	for _, s := range h.shown {
		if state[s.ID] == "live" {
			parts = append(parts, fmt.Sprintf("%s %.0f Hz", s.Name, float64(frames[s.ID]-h.frames[s.ID])/dt))
		}
	}
	if c.Sending && len(parts) > 0 {
		parts = append(parts, fmt.Sprintf("network %.0f kB/s", float64(c.Sent-h.last.Sent)/dt/1000))
	}
	warn := Warning(c.Dropped-h.last.Dropped, c.SendErrors-h.last.SendErrors)
	h.t, h.frames, h.last = now, frames, c
	return strings.Join(parts, " · "), warn
}

// Warning is the warning of the moment.
//
// Records lost because the PC was busy weigh more than network errors.
//
// Parameters:
//   - dropped (int): records dropped since the last check.
//   - sendErrors (int64): send errors since the last check.
//
// Returns:
//   - string: the warning with what to do, or "".
func Warning(dropped int, sendErrors int64) string {
	if dropped > 0 {
		return fmt.Sprintf("! The PC was too busy: %d records were not saved. Close other programs while racing.", dropped)
	}
	if sendErrors > 0 {
		return "! Sending to the receiver fails (network error). Check that this PC is on the same network."
	}
	return ""
}

// OnANetwork reports whether this PC is on a network.
//
// An IPv4 that is neither loopback nor link-local (169.254, no DHCP) counts.
//
// Parameters:
//   - ips ([]string): this PC's addresses.
//
// Returns:
//   - bool: true when one address is on a network.
func OnANetwork(ips []string) bool {
	for _, ip := range ips {
		if !strings.HasPrefix(ip, "127.") && !strings.HasPrefix(ip, "169.254.") && strings.Count(ip, ".") == 3 {
			return true
		}
	}
	return false
}

// SendDiagnosis gives the likely cause when sending does not work.
//
// Not on a network, or a pinned receiver that does not answer the hello.
//
// Parameters:
//   - ips ([]string): this PC's addresses.
//   - pinned (string): the pinned receiver's address, or "".
//   - answered (bool): whether the pinned receiver answered.
//
// Returns:
//   - string: one sentence with what to do, or "" when all is well.
func SendDiagnosis(ips []string, pinned string, answered bool) string {
	if !OnANetwork(ips) {
		return "This PC is not on a network: recording locally only. Connect it to the receiver's network."
	}
	if pinned != "" && !answered {
		return "The receiver at " + pinned + " does not answer. Is it running, on the same network? " +
			"A firewall on that computer can block it."
	}
	return ""
}
