// SPDX-License-Identifier: Apache-2.0

package games

import (
	"testing"

	"github.com/fclesio/simtap/internal/record"
	"github.com/fclesio/simtap/internal/sources"
)

// TestLine checks the game line for each state.
//
// A live game, a paused one, LMU open without a session, and no game.
//
// Parameters:
//   - t (*testing.T): the test handle; failures are reported on it.
func TestLine(t *testing.T) {
	cases := map[string]map[uint8]string{
		"✓ Automobilista 2":                     {record.SrcAMS2Shm: "live"},
		"✓ Le Mans Ultimate":                    {record.SrcNative: "live"},
		"Paused":                                {record.SrcNative: "stale"},
		"LMU is open. Join a session to start.": {record.SrcRESTStandings: "live"},
		"Waiting for Le Mans Ultimate or Automobilista 2…": {},
	}
	for want, st := range cases {
		if got := Line(st); got != want {
			t.Errorf("Line(%v) = %q, want %q", st, got, want)
		}
	}
}

// TestEveryMapBelongsToOneGame checks that the profiles cover every map exactly once.
//
// Each game's primary map is one of its own maps.
//
// Parameters:
//   - t (*testing.T): the test handle; failures are reported on it.
func TestEveryMapBelongsToOneGame(t *testing.T) {
	seen := map[uint8]bool{}
	for _, g := range All {
		found := false
		for _, s := range g.Shm {
			if seen[s.ID] {
				t.Fatalf("map %d in two games", s.ID)
			}
			seen[s.ID] = true
			found = found || s.ID == g.Primary
		}
		if !found {
			t.Fatalf("%s: primary map not among its maps", g.ID)
		}
	}
	if len(seen) != len(sources.All()) {
		t.Fatal("a map with no game")
	}
}

// TestHintsAndDominant checks the hints, the running games and the game of a recording.
//
// AMS2 open without memory and LMU in a session without memory get hints; LMU in the menus and a live game do not.
//
// Parameters:
//   - t (*testing.T): the test handle; failures are reported on it.
func TestHintsAndDominant(t *testing.T) {
	if h := WaitingHint(map[uint8]string{}, map[string]bool{"ams2": true}, nil); h != AMS2.OffHint {
		t.Fatalf("AMS2 open without memory: %q", h)
	}
	if h := WaitingHint(map[uint8]string{record.SrcRESTStandings: "live"}, nil, map[string]float64{"lmu": 12}); h != LMU.SessionHint {
		t.Fatalf("LMU session without memory: %q", h)
	}
	if WaitingHint(map[uint8]string{record.SrcNative: "live"}, map[string]bool{"ams2": true}, nil) != "" {
		t.Fatal("a hint while a game is live")
	}
	if WaitingHint(map[uint8]string{}, map[string]bool{"lmu": true}, nil) != "" {
		t.Fatal("LMU in the menus needs no hint")
	}
	if r := Running(map[string]bool{"ams2avx.exe": true, "explorer.exe": true}); !r["ams2"] || len(r) != 1 {
		t.Fatalf("running: %v", r)
	}
	if g := Dominant(map[uint8]int{record.SrcNative: 10, record.SrcAMS2Shm: 900}); g != &AMS2 {
		t.Fatal("dominant game")
	}
	if Dominant(map[uint8]int{}) != nil {
		t.Fatal("no data, no game")
	}
}

// TestPausedFor checks when LMU's extras pause.
//
// While AMS2 is live and LMU is not, and while AMS2's executable runs and LMU's
// does not (its menus, where the memory stands still).
//
// Parameters:
//   - t (*testing.T): the test handle; failures are reported on it.
func TestPausedFor(t *testing.T) {
	st := map[uint8]string{}
	var open map[string]bool // nil: the process list is not known
	p := PausedFor(&LMU, func() map[uint8]string { return st }, func() map[string]bool { return open })
	if p() {
		t.Fatal("paused with no game")
	}
	st[record.SrcAMS2Shm] = "live"
	if !p() {
		t.Fatal("the LMU extras must pause while AMS2 is live")
	}
	st[record.SrcNative] = "live"
	if p() {
		t.Fatal("LMU live: not paused")
	}
	st = map[uint8]string{record.SrcAMS2Shm: "stale"} // AMS2 in its menus: memory stands still
	open = map[string]bool{"ams2": true}
	if !p() {
		t.Fatal("AMS2 running and LMU not: the LMU extras must pause")
	}
	open = map[string]bool{"ams2": true, "lmu": true}
	if p() {
		t.Fatal("LMU running: not paused")
	}
	open = map[string]bool{}
	if p() {
		t.Fatal("no game running: not paused (LMU may be starting)")
	}
}
