// SPDX-License-Identifier: Apache-2.0

// Package games has one profile per game: the core only walks this list.
//
// A profile says the game's name, its memory maps, which map proves data is
// flowing (Primary), what goes on the health line, its executables (for the
// hint when the game is open without data) and the extras only it has (for
// LMU: the local REST, the interface websocket, the results and the header
// manifest). Adding a game is adding a profile here.
package games

import (
	"strings"

	"github.com/fclesio/simtap/internal/record"
	"github.com/fclesio/simtap/internal/sources"
)

// Shown is one map on the health line.
type Shown struct {
	ID   uint8
	Name string
}

// Game is one profile.
type Game struct {
	ID          string // short, names the recording folder: lmu_<date>
	Name        string
	Shm         []sources.Shm
	Primary     uint8
	Shown       []Shown
	Exes        []string
	OffHint     string // the game is open and its memory is not there
	SessionID   uint8  // another source that shows the game open (LMU: the REST); 0 = none
	OpenLine    string // the line when only that source answers
	SessionHint string // that source live for 10 s and the memory not
}

// LMU is Le Mans Ultimate.
var LMU = Game{
	ID: "lmu", Name: "Le Mans Ultimate", Shm: sources.LMU, Primary: record.SrcNative,
	Shown: []Shown{{record.SrcNative, "LMU"}, {record.SrcRF2Telemetry, "rF2"}},
	Exes:  []string{"Le Mans Ultimate.exe"},
	// no OffHint: in the menus LMU_Data may really be absent; the hint comes from the session (REST live)
	SessionID: record.SrcRESTStandings,
	OpenLine:  "LMU is open. Join a session to start.",
	SessionHint: "LMU is in a session, but its shared memory is not there: " +
		"check the game's shared memory setting and restart the session.",
}

// AMS2 is Automobilista 2.
var AMS2 = Game{
	ID: "ams2", Name: "Automobilista 2", Shm: sources.AMS2, Primary: record.SrcAMS2Shm,
	Shown: []Shown{{record.SrcAMS2Shm, "AMS2"}},
	Exes:  []string{"AMS2AVX.exe", "AMS2.exe"},
	OffHint: "AMS2 is open, but its shared memory is off: Options → System → " +
		"Shared Memory = Project CARS 2, then start the session again.",
}

// All games.
var All = []*Game{&LMU, &AMS2}

// Live is the game delivering data now.
//
// A game is live when its primary map is live.
//
// Parameters:
//   - state (map[uint8]string): the state of each source.
//
// Returns:
//   - *Game: the live game, or nil.
func Live(state map[uint8]string) *Game {
	for _, g := range All {
		if state[g.Primary] == "live" {
			return g
		}
	}
	return nil
}

// PausedFor tells when a game's extras should pause.
//
// They pause, so nothing knocks on a closed game (LMU's REST while AMS2 runs):
//   - while another game is live and this one is not;
//   - while another game's executable runs and this one's does not, which
//     covers the other game's menus and pauses, when its memory stands still.
//
// When the process list is not known (nil), only the first rule applies.
//
// Parameters:
//   - g (*Game): the game whose extras pause.
//   - state (func() map[uint8]string): returns the state of each source.
//   - running (func() map[string]bool): returns the ids of the games whose executable runs, or nil when unknown.
//
// Returns:
//   - func() bool: true while the extras should pause.
func PausedFor(g *Game, state func() map[uint8]string, running func() map[string]bool) func() bool {
	return func() bool {
		st := state()
		if st[g.Primary] == "live" {
			return false
		}
		for _, o := range All {
			if o != g && st[o.Primary] == "live" {
				return true
			}
		}
		if open := running(); open != nil && !open[g.ID] {
			for _, o := range All {
				if o != g && open[o.ID] {
					return true
				}
			}
		}
		return false
	}
}

// Line is what the driver needs to know about the game, in one line.
//
// "✓ <game>" when data flows, "Paused" when it stopped, the open line when only
// the game's API answers, or "Waiting for …" with every game's name.
//
// Parameters:
//   - state (map[uint8]string): the state of each source.
//
// Returns:
//   - string: the line.
func Line(state map[uint8]string) string {
	if g := Live(state); g != nil {
		return "✓ " + g.Name
	}
	for _, g := range All {
		if state[g.Primary] == "stale" {
			return "Paused"
		}
	}
	for _, g := range All {
		if g.SessionID != 0 && state[g.SessionID] == "live" && g.OpenLine != "" {
			return g.OpenLine
		}
	}
	names := make([]string, len(All))
	for i, g := range All {
		names[i] = g.Name
	}
	return "Waiting for " + strings.Join(names, " or ") + "…"
}

// WaitingHint is the hint for a game that is open and sends no data.
//
// AMS2 open without its shared memory gets the setting to change; LMU in a
// session for 10 s without its memory gets its own hint. Nothing while a game is
// live, and nothing for LMU in the menus.
//
// Parameters:
//   - state (map[uint8]string): the state of each source.
//   - open (map[string]bool): the games whose executable is running.
//   - sessionS (map[string]float64): per game, seconds its session source has answered without its memory.
//
// Returns:
//   - string: the hint, or "".
func WaitingHint(state map[uint8]string, open map[string]bool, sessionS map[string]float64) string {
	if Live(state) != nil {
		return ""
	}
	for _, g := range All {
		if g.OffHint != "" && open[g.ID] {
			return g.OffHint
		}
		if g.SessionHint != "" && sessionS[g.ID] >= 10 {
			return g.SessionHint
		}
	}
	return ""
}

// Running finds the games whose executable runs.
//
// Executable names are compared in lower case, as Windows treats them.
//
// Parameters:
//   - names (map[string]bool): the running executables, lower case.
//
// Returns:
//   - map[string]bool: the ids of the games found.
func Running(names map[string]bool) map[string]bool {
	out := map[string]bool{}
	for _, g := range All {
		for _, e := range g.Exes {
			if names[strings.ToLower(e)] {
				out[g.ID] = true
			}
		}
	}
	return out
}

// Dominant is the game of a recording.
//
// The game with the most frames on its primary map names the recording folder.
//
// Parameters:
//   - frames (map[uint8]int): frames per source.
//
// Returns:
//   - *Game: the game, or nil when no game sent data.
func Dominant(frames map[uint8]int) *Game {
	var best *Game
	for _, g := range All {
		if frames[g.Primary] > 0 && (best == nil || frames[g.Primary] > frames[best.Primary]) {
			best = g
		}
	}
	return best
}

// ShownAll lists the maps of every game on the health line.
//
// The order is the order of the profiles, so the line reads the same on every run.
//
// Returns:
//   - []Shown: id and short name of each map, game by game.
func ShownAll() []Shown {
	var out []Shown
	for _, g := range All {
		out = append(out, g.Shown...)
	}
	return out
}
