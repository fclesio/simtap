// SPDX-License-Identifier: Apache-2.0

package main

import (
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/fclesio/simtap/internal/collect"
	"github.com/fclesio/simtap/internal/discovery"
	"github.com/fclesio/simtap/internal/files"
	"github.com/fclesio/simtap/internal/games"
	"github.com/fclesio/simtap/internal/lmu"
	"github.com/fclesio/simtap/internal/netscope"
	"github.com/fclesio/simtap/internal/rest"
	"github.com/fclesio/simtap/internal/shm"
	"github.com/fclesio/simtap/internal/sources"
	"github.com/fclesio/simtap/internal/ui"
)

const (
	okMark   = "✓"
	warnMark = "!"
	badMark  = "✗"
)

// cmdDoctor checks in a few seconds that recording will work.
//
// It looks at the system, every shared-memory map, the LMU REST, the LMU folder,
// the recordings folder and the receiver, and prints one line per item with what
// to do. It only reads the game, like collect.
//
// Parameters:
//   - args ([]string): the doctor options (--receiver, --rest-url, --lmu-dir, --fake).
//
// Returns:
//   - int: 0 when recording can start, 1 when something essential is missing, 2 on a usage error.
//
// Side effects: opens the maps read-only, sends one GET to the local REST, writes
// and removes a probe file in the recordings folder, broadcasts one hello.
//
// Example:
//
//	simtap doctor --receiver 192.168.1.20
func cmdDoctor(args []string) int { return doctor(args, os.Stdout) }

// doctor runs the checks and prints them to w.
//
// cmdDoctor prints to the screen; simtap report keeps the same lines in its zip.
//
// Parameters:
//   - args ([]string): the doctor options.
//   - w (io.Writer): where the lines go.
//
// Returns:
//   - int: 0 when recording can start, 1 when something essential is missing, 2 on a usage error.
//
// Side effects: the same as cmdDoctor.
func doctor(args []string, w io.Writer) int {
	fs := flag.NewFlagSet("doctor", flag.ContinueOnError)
	receiver := fs.String("receiver", "", "also check this receiver HOST[:PORT]")
	restURL := fs.String("rest-url", "http://127.0.0.1:6397", "the LMU REST")
	lmuDir := fs.String("lmu-dir", "", "the Le Mans Ultimate folder")
	fake := fs.Bool("fake", false, "fake memory sources")
	if fs.Parse(args) != nil {
		return 2
	}
	type row struct{ mark, item, detail string }
	var rows []row
	add := func(m, i, d string) { rows = append(rows, row{m, i, d}) }

	win := runtime.GOOS == "windows"
	if win || *fake {
		add(okMark, "System", runtime.GOOS+"/"+runtime.GOARCH)
	} else {
		add(badMark, "System", runtime.GOOS+" — SimTap records on the Windows PC with the game")
	}
	open := shm.OpenWindows
	var g *shm.FakeGame
	if *fake {
		g = shm.NewFakeGame()
		open = g.Open
	}
	live := 0
	var rf2Missing []string
	for _, s := range sources.All() {
		m, err := open(s.Mapping)
		switch {
		case err != nil && !*fake:
			add(warnMark, s.Mapping, "cannot open: "+err.Error())
		case m == nil && s.Kind == sources.KindVersioned:
			rf2Missing = append(rf2Missing, s.Mapping)
		case m == nil:
			for _, gm := range games.All {
				if gm.ID == s.Game {
					d := "not there — is " + gm.Name + " open and in a session?"
					if gm.OffHint != "" {
						d += " (" + gm.OffHint + ")"
					}
					add(warnMark, s.Mapping, d)
				}
			}
		default:
			live++
			add(okMark, s.Mapping, fmt.Sprintf("%d bytes", m.Size()))
			m.Close()
		}
	}
	if n := len(rf2Missing); n == len(sources.LMU)-1 {
		add(okMark, "rF2 plugin", "not used, on purpose (LMU_Data + REST)")
	} else if n > 0 {
		add(warnMark, "rF2 plugin", "partly: "+strings.Join(rf2Missing, ", ")+" missing (the plugin is not used, on purpose)")
	}

	restOK := false
	if !netscope.LoopbackURL(*restURL) {
		add(badMark, "REST", *restURL+" is not this PC: the game's API is always 127.0.0.1")
	} else {
		path := sources.Endpoints[0].Path
		r := rest.Get(netscope.LoopbackHTTP(500e6), strings.TrimRight(*restURL, "/")+path)
		switch {
		case r.Status != nil && *r.Status >= 200 && *r.Status < 300:
			restOK = true
			add(okMark, "REST", fmt.Sprintf("%s%s → %d in %.0f ms", *restURL, path, *r.Status, r.Ms))
		case r.Status != nil:
			add(warnMark, "REST", fmt.Sprintf("%s%s → HTTP %d — is LMU in a session?", *restURL, path, *r.Status))
		default:
			add(warnMark, "REST", *restURL+" does not answer — is LMU open?")
		}
	}
	if d := lmu.FindDir(*lmuDir); d == "" {
		add(warnMark, "LMU folder", `not found; the header manifest will not be made — use --lmu-dir "...\Le Mans Ultimate"`)
	} else {
		add(okMark, "LMU folder", fmt.Sprintf("%s (%d header/plugin files)", d, len(lmu.SDKFiles(d))))
	}

	rec := ui.RecordingsDir()
	files.Allow(ui.DataDir())
	probe := filepath.Join(rec, ".doctor")
	if err := files.MkdirAll(rec); err == nil && files.WriteFile(probe, nil) == nil {
		files.Remove(probe)
		add(okMark, "Recordings", rec)
	} else {
		add(badMark, "Recordings", "cannot write to "+rec)
	}

	if *receiver == "" {
		if f := discovery.Probe(3e9, nil); f != nil {
			add(okMark, "Receiver", fmt.Sprintf("%s (%s), %s", f.Name, f.IP, f.Version))
		} else {
			add(warnMark, "Receiver", "none found on your network — is it running on the other computer? (or use --receiver <address>)")
		}
	} else {
		h, p := collect.ParseReceiver(*receiver)
		if ip := netscope.Resolve(h); ip == "" {
			add(badMark, "Receiver", fmt.Sprintf("%s:%d does not resolve", h, p))
		} else if far := netscope.ReceiverWarning(ip); far != "" {
			add(warnMark, "Receiver", fmt.Sprintf("%s:%d → %s — %s", h, p, ip, far))
		} else {
			add(okMark, "Receiver", fmt.Sprintf("%s:%d → %s", h, p, net.ParseIP(ip)))
		}
	}

	width := 0
	for _, r := range rows {
		width = max(width, len(r.item))
	}
	for _, r := range rows {
		fmt.Fprintf(w, "  %s %-*s  %s\n", r.mark, width, r.item, r.detail)
	}
	ready := (win || *fake) && (live > 0 || restOK)
	switch {
	case ready:
		fmt.Fprintln(w, "Ready. Run simtap (or double-click simtap.exe) to start recording.")
	case !win && !*fake:
		fmt.Fprintln(w, "Not yet: run this on the Windows PC with the game.")
	default:
		names := make([]string, len(games.All))
		for i, g := range games.All {
			names[i] = g.Name
		}
		fmt.Fprintln(w, "Not yet: open "+strings.Join(names, " or ")+", join a session and run simtap doctor again.")
	}
	if ready {
		return 0
	}
	os.Stdout.Sync()
	return 1
}
