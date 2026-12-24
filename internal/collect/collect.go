// SPDX-License-Identifier: Apache-2.0

// Package collect runs on the game PC: it reads, records and sends.
package collect

import (
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/fclesio/simtap/internal/discovery"
	"github.com/fclesio/simtap/internal/files"
	"github.com/fclesio/simtap/internal/forward"
	"github.com/fclesio/simtap/internal/games"
	"github.com/fclesio/simtap/internal/health"
	"github.com/fclesio/simtap/internal/lmu"
	"github.com/fclesio/simtap/internal/netscope"
	"github.com/fclesio/simtap/internal/output"
	"github.com/fclesio/simtap/internal/record"
	"github.com/fclesio/simtap/internal/rest"
	"github.com/fclesio/simtap/internal/shm"
	"github.com/fclesio/simtap/internal/sources"
	"github.com/fclesio/simtap/internal/stats"
	"github.com/fclesio/simtap/internal/ui"
	"github.com/fclesio/simtap/internal/ws"
)

// FileName is the recording inside its folder.
const FileName = "capture.simtap"

const statsEvery = 5 * time.Second

// Options of a run.
type Options struct {
	Version    string
	Receiver   string // host[:port]; "" = find one on the network
	NoRecord   bool
	Out        string // the recording folder; "" = recordings/<game>_<date>
	Hz         float64
	NativeHz   float64
	RestURL    string
	WSURL      string
	NoRest     bool
	NoWS       bool
	RestFull   bool
	LMUDir     string
	Fake       bool
	Seconds    float64
	ForwardUDP string
	Verbose    bool
	Args       []string
	Stop       <-chan struct{} // tests stop the run here; nil = signals only
}

// Defaults returns the options of a normal run.
//
// Memory loop at 200 Hz, whole maps capped at 50 Hz, the LMU REST and websocket
// on this PC, discovery of the receiver on, recording on.
//
// Parameters:
//   - version (string): SimTap's version, written in the START record.
//
// Returns:
//   - Options: the default options.
//
// Example:
//
//	o := collect.Defaults("0.1.0")
//	o.Receiver = "192.168.1.20"
//	os.Exit(collect.Run(o))
func Defaults(version string) Options {
	return Options{Version: version, Hz: 200, NativeHz: 50, RestURL: "http://127.0.0.1:6397", WSURL: ws.URL}
}

// ParseReceiver reads a receiver address.
//
// A port is optional; without one (or with an invalid one) the receiver's
// default port is used.
//
// Parameters:
//   - s (string): "HOST" or "HOST:PORT".
//
// Returns:
//   - string: the host.
//   - int: the port.
//
// Example:
//
//	host, port := collect.ParseReceiver("my-mac:5607")
func ParseReceiver(s string) (string, int) {
	if h, p, err := net.SplitHostPort(s); err == nil {
		var n int
		fmt.Sscan(p, &n)
		if n > 0 {
			return h, n
		}
		return h, output.Port
	}
	return s, output.Port
}

// Run records and sends until it is told to stop.
//
// It checks the options (the game's API must be on this PC), takes the
// single-instance lock, opens the log, warns about a previous run that did not
// finish, then runs the collection. It stops on Ctrl+C, when the window closes,
// after Options.Seconds or when Options.Stop closes. A panic is logged and shown
// as one sentence.
//
// Parameters:
//   - o (Options): the run's options.
//
// Returns:
//   - int: the exit code: 0 done, 1 error, 2 bad options or not on Windows, 3 another SimTap is running.
//
// Side effects: reads the game, writes the recording and logs in SimTap's
// folders, sends on the local network, lowers its own priority on Windows.
func Run(o Options) int {
	if !o.Fake && runtime.GOOS != "windows" {
		ui.Err("SimTap records on the Windows PC with the game. Here: simtap read, simtap listen, " +
			"or simtap --fake to try it with fake sources.")
		return 2
	}
	for _, u := range [][2]string{{"--rest-url", o.RestURL}, {"--ws-url", o.WSURL}} {
		if u[1] != "" && !netscope.LoopbackURL(u[1]) {
			ui.Err(u[0] + " must point to this PC (127.0.0.1): the game's API is always local.")
			return 2
		}
	}
	files.Allow(ui.DataDir())
	release, err := ui.SingleInstance("collect")
	if errors.Is(err, ui.ErrAlreadyRunning) {
		ui.Err("SimTap is already running on this PC. Use that window (it may be minimised), " +
			"or close it before starting another.")
		return 3
	}
	if err != nil {
		ui.Err("SimTap cannot use its folder " + ui.DataDir() + ": " + err.Error())
		return 1
	}
	defer release()
	if _, err := ui.OpenLog(o.Verbose); err != nil {
		ui.Err("cannot write the log: " + err.Error())
	}
	defer ui.CloseLog()
	if prev := ui.RunBegin(o.Version); prev != nil {
		log("the previous run did not finish: " + fmt.Sprint(prev))
		ui.Err(ui.LastRunMessage(prev))
	}
	defer func() {
		if r := recover(); r != nil {
			ui.Logger("simtap")(fmt.Sprintf("unexpected error: %v", r))
			ui.Mark("error_shown")
			ui.Err("Something went wrong. Details: " + ui.LogPath())
			os.Exit(1)
		}
	}()
	return run(o)
}

var log = ui.Logger("record")

// run is the collection itself, after Run has checked and locked.
//
// It opens the sinks (file and UDP), starts the memory loop and LMU's extras
// (header manifest, REST, websocket, results), discovery or the pinned receiver,
// UDP forwarding and the health line, then loops every 100 ms updating the screen
// and writing STATS every 5 s. At the end it stops everything in order, writes
// summary.json and renames the folder after the game.
//
// Parameters:
//   - o (Options): the run's options.
//
// Returns:
//   - int: the exit code (0 done, 1 cannot write or open the network, 2 bad receiver or forward option).
//
// Side effects: everything SimTap does: reads the game, writes, sends, logs.
func run(o Options) int {
	if !o.Fake && ui.LowerPriority() {
		log("priority below normal: the game comes first")
	}
	var rb [4]byte
	rand.Read(rb[:])
	runID := binary.LittleEndian.Uint32(rb[:])
	stamp := time.Now().Format("20060102-150405")

	var sinks []output.Sink
	var outDir string
	var file *output.FileSink
	if !o.NoRecord {
		outDir = o.Out
		if outDir == "" {
			// the game is not known yet: the folder starts rec_<date> and gets the game's name at the end
			outDir = filepath.Join(ui.RecordingsDir(), "rec_"+stamp)
		}
		files.Allow(outDir)
		if err := files.MkdirAll(outDir); err != nil {
			ui.Err("cannot create the recording folder: " + err.Error())
			return 1
		}
		f, err := output.NewFileSink(filepath.Join(outDir, FileName))
		if err != nil {
			ui.Err("cannot create the recording: " + err.Error())
			return 1
		}
		file = f
		sinks = append(sinks, f)
	}
	var pinned *net.UDPAddr
	pinnedHost := ""
	if o.Receiver != "" {
		h, p := ParseReceiver(o.Receiver)
		a, err := netscope.UDPAddr(h, p)
		if err != nil {
			ui.Err("the receiver " + o.Receiver + " does not resolve: " + err.Error())
			return 2
		}
		pinned, pinnedHost = a, h
	}
	udp, err := output.NewUDPSink(pinned)
	if err != nil {
		ui.Err("cannot open the network: " + err.Error())
		return 1
	}
	sinks = append(sinks, udp)
	out := output.New(runID, sinks, 4096)
	st := stats.New()

	var fake *shm.FakeGame
	opener := shm.OpenWindows
	if o.Fake {
		fake = shm.NewFakeGame()
		fake.Start()
		opener = fake.Open
	}

	lmuDir := ""
	if !o.Fake || o.LMUDir != "" {
		lmuDir = lmu.FindDir(o.LMUDir)
	}
	gameNames := []string{}
	for _, g := range games.All {
		gameNames = append(gameNames, g.ID)
	}
	args := make([]string, len(o.Args))
	for i, a := range o.Args {
		args[i] = ui.Redact(a)
	}
	info := map[string]any{"simtap": o.Version, "run_id": runID, "argv": args, "fake": o.Fake,
		"go": runtime.Version(), "platform": runtime.GOOS + "/" + runtime.GOARCH,
		"started": time.Now().Format("2006-01-02T15:04:05"), "hz": o.Hz, "native_hz": o.NativeHz,
		"rest_url": o.RestURL, "games": gameNames}
	if v := lmu.Version(lmuDir); len(v) > 0 {
		info["lmu"] = v
	}
	out.PutJSON(record.SrcStart, info)
	log(fmt.Sprintf("simtap %s · run %08x · %s · %s", o.Version, runID, runtime.Version(), strings.Join(args, " ")))
	if outDir != "" {
		log("recording in " + outDir)
	}

	screen := ui.NewScreen("SimTap " + o.Version)
	gameLine := func() string { return games.Line(st.States()) }
	screen.Set("game", gameLine(), false)

	var disc *discovery.Discovery
	notFound := "No receiver found on your network. " +
		map[bool]string{true: "Not recording (--no-record).", false: "Recording locally."}[o.NoRecord] +
		" Is the receiver running on the other computer?"
	if pinned != nil {
		screen.Set("receiver", "→ Sending to "+pinned.IP.String(), false)
		if far := netscope.ReceiverWarning(pinnedHost); far != "" {
			log(far)
			screen.Set("network", "! "+strings.ToUpper(far[:1])+far[1:], false)
		}
	} else {
		screen.Set("receiver", "… Looking for a receiver on your network…", false)
		onFound := func(f *discovery.Found) {
			if f == nil {
				if udp.Addr() != nil { // still sending to the last receiver while searching
					screen.Set("receiver", "! The receiver stopped answering: still sending to it, and searching…", false)
				} else {
					screen.Set("receiver", notFound, false)
				}
				ui.Mark("receiver_lost")
				return
			}
			if l := screen.Line("receiver"); strings.HasPrefix(l, "…") || strings.HasPrefix(l, "No receiver") {
				ui.Mark("receiver_found", "name="+f.Name, "receiver="+f.Version)
			}
			where := f.Name
			if f.Name != f.IP {
				where = f.Name + " (" + f.IP + ")"
			}
			line := "✓ Sending to " + where
			if f.Status != "" {
				line += " — " + f.Status
			}
			screen.Set("receiver", line, false)
		}
		disc, err = discovery.New(udp, runID, o.Version, discoveryTarget(), onFound, ui.Logger("discovery"))
		if err != nil {
			log("discovery off: " + err.Error())
		} else {
			disc.Start()
		}
	}

	ui.RunStage("opening the game's data")
	poller := shm.New(opener, sources.All(), out, st, o.Hz, o.NativeHz, ui.Logger("shm"))
	type part interface{ Start() }
	var stops []func()
	var starts []part

	// the extras only LMU has: the header manifest, the REST, the websocket, the results
	var running atomic.Pointer[map[string]bool] // the games whose executable runs; nil until known
	paused := games.PausedFor(&games.LMU, st.States, func() map[string]bool {
		if m := running.Load(); m != nil {
			return *m
		}
		return nil
	})
	if lmuDir == "" {
		if !o.Fake {
			log(`LMU folder not found: no header manifest (use --lmu-dir "...\Le Mans Ultimate")`)
		}
	} else {
		fs := lmu.SDKFiles(lmuDir)
		if outDir != "" {
			if err := lmu.Save(fs, outDir); err != nil {
				log("sdk manifest not saved: " + err.Error())
			}
		}
		for _, r := range lmu.Records(fs) {
			out.PutJSON(record.SrcSDKFile, r)
		}
		log(fmt.Sprintf("LMU in %s: manifest of %d header/plugin files", lmuDir, len(fs)))
	}
	if !o.NoRest {
		rp := rest.New(o.RestURL, out, st, ui.Logger("rest"))
		rp.Full, rp.Pause = o.RestFull, paused
		starts, stops = append(starts, rp), append(stops, rp.Stop)
	}
	var wsl *ws.Listener
	if !o.NoWS {
		wsl = ws.New(o.WSURL, out, ui.Logger("ws"))
		wsl.Pause = paused
		starts, stops = append(starts, wsl), append(stops, wsl.Stop)
	}
	if lmuDir != "" {
		rw := lmu.NewResults(filepath.Join(lmuDir, lmu.ResultsSubdir), out, ui.Logger("record"))
		starts, stops = append(starts, rw), append(stops, rw.Stop) // Stop picks up the last session's XML
	}

	var fwd *forward.Forwarder
	if o.ForwardUDP != "" {
		port, targets, err := forward.Parse(o.ForwardUDP)
		if err != nil {
			ui.Err(err.Error())
			return 2
		}
		for _, t := range targets {
			if far := netscope.ReceiverWarning(t.Host); far != "" {
				log(far)
				screen.Set("forward", "! Forwarding: "+far, false)
			}
		}
		fwd = &forward.Forwarder{Port: port, Targets: targets}
		if err := fwd.Start(); err != nil {
			log(fmt.Sprintf("UDP forwarding off: port %d is used by another program (%v)", port, err))
			screen.Set("forward", fmt.Sprintf("! UDP %d is used by another program: not forwarding it", port), false)
			fwd = nil
		} else {
			log(fmt.Sprintf("forwarding UDP %d to %v", port, targets))
		}
	}

	hl := health.New(st)
	answered := make(chan struct{})
	probeStop := make(chan struct{})
	if pinned != nil { // with a pinned receiver, check that it answers the hello
		go func() {
			target := &net.UDPAddr{IP: pinned.IP, Port: discovery.Port}
			for {
				if discovery.Probe(2*time.Second, target) != nil {
					close(answered)
					return
				}
				select {
				case <-probeStop:
					return
				case <-time.After(5 * time.Second):
				}
			}
		}()
	}
	localIPs := discovery.LocalIPs()

	poller.Start()
	for _, p := range starts {
		p.Start()
	}

	sig := make(chan os.Signal, 2)
	signal.Notify(sig, os.Interrupt, syscall.SIGTERM) // on Windows closing the window is SIGTERM
	defer signal.Stop(sig)
	var deadline <-chan time.Time
	if o.Seconds > 0 {
		deadline = time.After(time.Duration(o.Seconds * float64(time.Second)))
	}
	rep := newReport(st, out, udp)
	t0 := time.Now()
	nextStats := t0.Add(statsEvery)
	nextHealth := t0.Add(time.Second)
	var nextProcs time.Time
	open := map[string]bool{}
	sessionSince := map[string]time.Time{}
	firstData := false
	ui.RunStage("recording")
	tick := time.NewTicker(100 * time.Millisecond)
loop:
	for {
		select {
		case <-sig:
			break loop
		case <-deadline:
			break loop
		case <-o.Stop:
			break loop
		case <-tick.C:
		}
		now := time.Now()
		if !now.Before(nextStats) {
			s := rep.build(false)
			out.PutJSON(record.SrcStats, s)
			log(line(s))
			nextStats = nextStats.Add(statsEvery)
		}
		screen.Set("game", gameLine(), false)
		if !now.Before(nextHealth) {
			nextHealth = now.Add(time.Second)
			c := out.Counters()
			sending := udp.Addr() != nil
			hline, warn := hl.Update(now, health.Counters{Sent: udp.Bytes.Load(), SendErrors: udp.Errors.Load(),
				Dropped: c.Dropped, Sending: sending})
			if hline != "" {
				screen.Set("health", hline, true)
			} else {
				screen.Drop("health")
			}
			diag := ""
			if now.Sub(t0) > discovery.LostAfter {
				isAnswered := false
				select {
				case <-answered:
					isAnswered = true
				default:
				}
				p := ""
				if pinned != nil {
					p = pinned.IP.String()
				}
				diag = health.SendDiagnosis(localIPs, p, isAnswered)
			}
			if warn != "" || diag != "" {
				screen.Set("warn", firstOf(warn, diag), false)
			} else {
				screen.Drop("warn")
			}
			// the hint for a game that is open and sends no data
			stt := st.States()
			for _, g := range games.All {
				if g.SessionID != 0 && stt[g.SessionID] == "live" && stt[g.Primary] != "live" {
					if _, ok := sessionSince[g.ID]; !ok {
						sessionSince[g.ID] = now
					}
				} else {
					delete(sessionSince, g.ID)
				}
			}
			if !o.Fake && !now.Before(nextProcs) {
				nextProcs = now.Add(10 * time.Second)
				open = games.Running(games.ProcessNames())
				running.Store(&open)
			}
			secs := map[string]float64{}
			for k, v := range sessionSince {
				secs[k] = now.Sub(v).Seconds()
			}
			if h := games.WaitingHint(stt, open, secs); h != "" {
				screen.Set("hint", h, false)
			} else {
				screen.Drop("hint")
			}
		}
		if !firstData && strings.HasPrefix(screen.Line("game"), "✓") {
			firstData = true
			ui.Mark("first_data", "game="+strings.TrimPrefix(screen.Line("game"), "✓ "))
		}
		if disc != nil && disc.Found() == nil && udp.Addr() == nil && now.Sub(t0) > discovery.LostAfter {
			screen.Set("receiver", notFound, false)
		}
		if file != nil {
			screen.Set("rec", "● Recording "+ui.Clock(now.Sub(t0))+" · "+ui.Size(file.Written.Load()), true)
		}
	}
	tick.Stop()

	log("stopping…")
	ui.RunStage("saving the recording")
	screen.Set("rec", "Stopping…", false)
	if fwd != nil {
		fwd.Stop()
		log(fmt.Sprintf("[forward] %d packets, %d errors", fwd.Packets.Load(), fwd.Errors.Load()))
	}
	close(probeStop)
	if disc != nil {
		disc.Close()
	}
	poller.Stop()
	for i := len(stops) - 1; i >= 0; i-- {
		stops[i]()
	}
	if wsl != nil {
		log(fmt.Sprintf("[WS] %d messages, %.1f MB", wsl.Messages.Load(), float64(wsl.Bytes.Load())/1e6))
	}
	if fake != nil {
		fake.Stop()
	}
	final := rep.build(true)
	out.PutJSON(record.SrcStats, final)
	out.Close()
	if outDir != "" {
		game := games.Dominant(st.FramesCopy())
		var gameID any
		if game != nil {
			gameID = game.ID
		}
		sizes := map[string]int{}
		st.Mu.Lock()
		for k, v := range st.MapSize {
			sizes[record.SourceName(k)] = v
		}
		st.Mu.Unlock()
		b, _ := json.MarshalIndent(map[string]any{"start": info, "game": gameID, "stats": final, "map_sizes": sizes}, "", "  ")
		if err := files.WriteFile(filepath.Join(outDir, "summary.json"), b); err != nil {
			log("summary.json not written: " + err.Error())
		}
		if o.Out == "" {
			outDir = nameByGame(outDir, game)
		}
		log("done: " + outDir)
		screen.Set("rec", "✓ Saved "+outDir, false)
		ui.Mark("recording_saved", fmt.Sprintf("size=%d", file.Written.Load()))
	}
	log("final: " + line(final))
	ui.RunEnd()
	return 0
}

// nameByGame renames a recording folder after its game.
//
// rec_<date> becomes <game>_<date> (lmu_, ams2_). Without game data, or when the
// folder was chosen with --out, it keeps its name. A failed rename is logged and
// the old name stays.
//
// Parameters:
//   - dir (string): the recording folder.
//   - g (*games.Game): the game of the recording, or nil.
//
// Returns:
//   - string: the folder's path after the rename (or the same path).
//
// Side effects: renames the folder inside SimTap's recordings folder.
func nameByGame(dir string, g *games.Game) string {
	base := filepath.Base(dir)
	if g == nil || !strings.HasPrefix(base, "rec_") {
		return dir
	}
	target := filepath.Join(filepath.Dir(dir), g.ID+strings.TrimPrefix(base, "rec"))
	files.Allow(target)
	if err := files.Rename(dir, target); err != nil {
		log(fmt.Sprintf("could not rename %s to %s: %v", base, filepath.Base(target), err))
		return dir
	}
	log(fmt.Sprintf("recording: %s (%s)", filepath.Base(target), g.Name))
	return target
}

// discoveryTarget is where the discovery hello goes.
//
// Normally nil (the broadcasts of the local networks). Tests set
// SIMTAP_DISCOVERY_TARGET=host:port to send it to one address only.
//
// Returns:
//   - *net.UDPAddr: the single target, or nil for broadcast.
func discoveryTarget() *net.UDPAddr {
	// SIMTAP_DISCOVERY_TARGET=host:port sends the hello there only (tests)
	if v := os.Getenv("SIMTAP_DISCOVERY_TARGET"); v != "" {
		h, p := ParseReceiver(v)
		if a, err := netscope.UDPAddr(h, p); err == nil {
			return a
		}
	}
	return nil
}

// firstOf picks the first non-empty text.
//
// The warning line shows a health warning before a send diagnosis.
//
// Parameters:
//   - a (string): the preferred text.
//   - b (string): the fallback.
//
// Returns:
//   - string: a when it is not empty, otherwise b.
func firstOf(a, b string) string {
	if a != "" {
		return a
	}
	return b
}
