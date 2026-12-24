// SPDX-License-Identifier: Apache-2.0

// Package ui is the screen, the log file and the data folder. Only this
// package writes to the terminal.
package ui

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/fclesio/simtap/internal/files"
)

const (
	keepLogs   = 20
	logMaxAge  = 14 * 24 * time.Hour
	logMaxSize = 100 << 20
	runFile    = "run.json"
)

// DataDir is SimTap's data folder.
//
// Documents/SimTap in the user's home; SIMTAP_DATA changes it (tests).
//
// Returns:
//   - string: the folder (not created here).
func DataDir() string {
	if d := os.Getenv("SIMTAP_DATA"); d != "" {
		return d
	}
	home, err := os.UserHomeDir()
	if err != nil {
		home = "."
	}
	return filepath.Join(home, "Documents", "SimTap")
}

// RecordingsDir is where recordings go by default.
//
// Each run makes a subfolder here, named after the game at the end.
//
// Returns:
//   - string: the recordings folder inside the data folder.
func RecordingsDir() string { return filepath.Join(DataDir(), "recordings") }

// Say writes one line on standard output.
//
// For commands and short messages; the status block uses Screen.
//
// Parameters:
//   - s (string): the line.
//
// Side effects: writes to the terminal.
func Say(s string) { fmt.Fprintln(os.Stdout, s) }

// Err writes one line on standard error.
//
// For errors and warnings, so they stay apart from normal output.
//
// Parameters:
//   - s (string): the line.
//
// Side effects: writes to the terminal.
func Err(s string) { fmt.Fprintln(os.Stderr, s) }

// ---- the log ----

// Log is the log file of this run.
type Log struct {
	mu      sync.Mutex
	w       io.Writer
	f       *os.File
	Path    string
	Verbose bool
}

var std = &Log{w: io.Discard}

// OpenLog starts this run's log file and prunes old logs.
//
// The file is logs/simtap-<date>.log in the data folder; --verbose also mirrors
// it on the screen. The very first run is marked in the log.
//
// Parameters:
//   - verbose (bool): mirror the log on standard error.
//
// Returns:
//   - *Log: the log.
//   - error: an error if the folder or file cannot be written, otherwise nil (the log is then discarded).
//
// Side effects: creates the folder and the file, deletes old logs.
func OpenLog(verbose bool) (*Log, error) {
	dir := filepath.Join(DataDir(), "logs")
	first := false
	if _, err := os.Stat(dir); err != nil {
		first = true
	}
	if err := files.MkdirAll(dir); err != nil {
		return std, err
	}
	stamp := time.Now().Format("20060102-150405")
	path := filepath.Join(dir, "simtap-"+stamp+".log")
	for n := 2; exists(path); n++ { // two runs in the same second (tests)
		path = filepath.Join(dir, fmt.Sprintf("simtap-%s-%d.log", stamp, n))
	}
	f, err := files.Append(path)
	if err != nil {
		return std, err
	}
	var w io.Writer = f
	if verbose {
		w = io.MultiWriter(f, os.Stderr)
	}
	std = &Log{w: w, f: f, Path: path, Verbose: verbose}
	if first {
		Mark("first_run")
	}
	PruneLogs(dir, path)
	return std, nil
}

// exists reports whether a path exists.
//
// Any error (not only a missing file) counts as false.
//
// Parameters:
//   - p (string): the path.
//
// Returns:
//   - bool: true when it exists.
func exists(p string) bool { _, err := os.Stat(p); return err == nil }

// CloseLog closes the log file; later lines are discarded.
//
// Called at the end of a run.
//
// Side effects: closes the file.
func CloseLog() {
	std.mu.Lock()
	defer std.mu.Unlock()
	if std.f != nil {
		std.f.Close()
		std.f = nil
		std.w = io.Discard
	}
}

// LogPath is this run's log file.
//
// Shown to the driver when something goes wrong.
//
// Returns:
//   - string: the path, or "" when no log is open.
func LogPath() string { return std.Path }

// write adds one line to the log.
//
// Format: "2006-01-02 15:04:05.000 LEVEL component message".
//
// Parameters:
//   - level (string): INFO or DEBUG.
//   - comp (string): the component (shm, rest, ws, discovery, record, ux).
//   - msg (string): the message.
//
// Side effects: writes to the log.
func write(level, comp, msg string) {
	std.mu.Lock()
	fmt.Fprintf(std.w, "%s %s %s %s\n", time.Now().Format("2006-01-02 15:04:05.000"), level, comp, msg)
	std.mu.Unlock()
}

// Logger is the log function of one component.
//
// Every line carries the time, the level and the component.
//
// Parameters:
//   - comp (string): the component's name.
//
// Returns:
//   - func(string): writes an INFO line for that component.
//
// Example:
//
//	log := ui.Logger("rest")
//	log("live")
func Logger(comp string) func(string) { return func(m string) { write("INFO", comp, m) } }

// Debug writes a DEBUG line, only with --verbose.
//
// Details that would fill the log in a normal run.
//
// Parameters:
//   - comp (string): the component.
//   - msg (string): the message.
func Debug(comp, msg string) {
	if std.Verbose {
		write("DEBUG", comp, msg)
	}
}

// Mark logs a milestone of the experience.
//
// first_run, receiver_found, first_data, recording_saved, error_shown: they show
// in the log how a run went for the driver.
//
// Parameters:
//   - event (string): the milestone.
//   - kv (...string): "key=value" details.
func Mark(event string, kv ...string) {
	write("INFO", "ux", strings.TrimSpace(event+" "+strings.Join(kv, " ")))
}

// PruneLogs removes old logs.
//
// It keeps the 20 newest, none older than 14 days and 100 MB at most in total,
// oldest first; the newest log and this run's log always stay.
//
// Parameters:
//   - dir (string): the logs folder.
//   - keep (string): this run's log.
//
// Side effects: deletes log files.
func PruneLogs(dir, keep string) {
	ents, _ := os.ReadDir(dir)
	type lf struct {
		path string
		mod  time.Time
		size int64
	}
	var logs []lf
	for _, e := range ents {
		if !strings.HasPrefix(e.Name(), "simtap-") || !strings.HasSuffix(e.Name(), ".log") {
			continue
		}
		if i, err := e.Info(); err == nil {
			logs = append(logs, lf{filepath.Join(dir, e.Name()), i.ModTime(), i.Size()})
		}
	}
	sort.Slice(logs, func(a, b int) bool { return logs[a].mod.After(logs[b].mod) })
	var total int64
	for i, l := range logs {
		total += l.size
		if l.path == keep || i == 0 {
			continue
		}
		if i >= keepLogs || time.Since(l.mod) > logMaxAge || total > logMaxSize {
			files.Remove(l.path)
		}
	}
}

// ---- the state of a run: the next run knows if this one did not finish ----

// RunBegin marks the start of a run in run.json.
//
// If the previous run did not reach the end (a crash, the window closed before
// saving), its state is returned so the driver can be told.
//
// Parameters:
//   - version (string): SimTap's version.
//
// Returns:
//   - map[string]string: the previous run's state (version, started, stage), or nil.
//
// Side effects: writes run.json in the data folder.
func RunBegin(version string) map[string]string {
	path := filepath.Join(DataDir(), runFile)
	var prev map[string]string
	if b, err := os.ReadFile(path); err == nil && json.Unmarshal(b, &prev) == nil && prev["stage"] == "" {
		prev = nil
	}
	runWrite(map[string]string{"version": version, "started": time.Now().Format("2006-01-02T15:04:05"), "stage": "starting"})
	return prev
}

// RunStage records the current stage of this run.
//
// Only a word: opening the game's data, recording, saving the recording.
//
// Parameters:
//   - stage (string): the stage.
//
// Side effects: rewrites run.json.
func RunStage(stage string) {
	cur := map[string]string{}
	if b, err := os.ReadFile(filepath.Join(DataDir(), runFile)); err == nil {
		json.Unmarshal(b, &cur)
	}
	cur["stage"] = stage
	runWrite(cur)
}

// RunEnd records that this run finished; the next run says nothing.
//
// A missing run.json at the next start means this run ended well.
//
// Side effects: removes run.json.
func RunEnd() { files.Remove(filepath.Join(DataDir(), runFile)) }

// runWrite writes run.json atomically.
//
// Through a temporary file, so a crash never leaves half a file.
//
// Parameters:
//   - v (map[string]string): the state.
//
// Side effects: writes the file.
func runWrite(v map[string]string) {
	b, _ := json.Marshal(v)
	files.WriteAtomic(filepath.Join(DataDir(), runFile), b)
}

// LastRunMessage is the sentence about a previous run that did not finish.
//
// It names the log folder, so the driver knows what to send.
//
// Parameters:
//   - prev (map[string]string): the state RunBegin returned.
//
// Returns:
//   - string: when it started, at which stage it stopped and what to do.
func LastRunMessage(prev map[string]string) string {
	when := strings.ReplaceAll(prev["started"], "T", " ")
	if when == "" {
		when = "?"
	}
	stage := prev["stage"]
	if stage == "" {
		stage = "running"
	}
	return fmt.Sprintf("! The last run (%s) stopped while %s. Its recording may be incomplete. "+
		"If this happens again, send the log in %s to whoever helps you.", when, stage, filepath.Join(DataDir(), "logs"))
}

// ---- the screen ----

// Screen is a title and state lines by key. With a terminal the block is
// rewritten in place; without one, each change is a new line.
type Screen struct {
	mu    sync.Mutex
	w     io.Writer
	tty   bool
	keys  []string
	lines map[string]string
	drawn int
}

// NewScreen prints the title and starts the status block.
//
// Without a terminal the block prints line by line.
//
// Parameters:
//   - title (string): the first line, for example "SimTap 0.1.0".
//
// Returns:
//   - *Screen: the screen; with a terminal the block is redrawn in place.
//
// Example:
//
//	s := ui.NewScreen("SimTap 0.1.0")
//	s.Set("game", "✓ Le Mans Ultimate", false)
func NewScreen(title string) *Screen {
	s := &Screen{w: os.Stdout, tty: isTerminal(), lines: map[string]string{}}
	fmt.Fprintln(s.w, title)
	return s
}

// Line is the current text of a key.
//
// Used to check what the driver is shown.
//
// Parameters:
//   - key (string): the line's key.
//
// Returns:
//   - string: the text, or "".
func (s *Screen) Line(key string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.lines[key]
}

// Set changes a line of the status block.
//
// With a terminal the block is redrawn in place. Without one each change is a
// new line, and live lines (the clock) are printed only once.
//
// Parameters:
//   - key (string): the line's key (new keys go at the end).
//   - text (string): the text.
//   - live (bool): a line that changes every second.
//
// Side effects: writes to the terminal.
func (s *Screen) Set(key, text string, live bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	old, had := s.lines[key]
	if had && old == text {
		return
	}
	if !had {
		s.keys = append(s.keys, key)
	}
	s.lines[key] = text
	if s.tty {
		s.draw()
	} else if !had || !live {
		fmt.Fprintln(s.w, text)
	}
}

// Drop removes a line of the status block.
//
// Removing a key that is not there does nothing.
//
// Parameters:
//   - key (string): the line's key.
//
// Side effects: redraws the block.
func (s *Screen) Drop(key string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.lines[key]; !ok {
		return
	}
	delete(s.lines, key)
	for i, k := range s.keys {
		if k == key {
			s.keys = append(s.keys[:i], s.keys[i+1:]...)
			break
		}
	}
	if s.tty {
		s.draw()
	}
}

// draw rewrites the status block in place with ANSI sequences.
//
// Lines that disappeared are cleared.
//
// Side effects: writes to the terminal.
func (s *Screen) draw() {
	var b strings.Builder
	if s.drawn > 0 {
		fmt.Fprintf(&b, "\x1b[%dF", s.drawn)
	}
	for _, k := range s.keys {
		b.WriteString("\x1b[2K" + s.lines[k] + "\n")
	}
	if extra := s.drawn - len(s.keys); extra > 0 {
		b.WriteString(strings.Repeat("\x1b[2K\n", extra))
		fmt.Fprintf(&b, "\x1b[%dF", extra)
	}
	io.WriteString(s.w, b.String())
	s.drawn = len(s.keys)
}

// Clock formats a duration as m:ss, or h:mm:ss from an hour.
//
// Used for the recording time on screen.
//
// Parameters:
//   - d (time.Duration): the duration.
//
// Returns:
//   - string: for example "12:34" or "1:02:03".
func Clock(d time.Duration) string {
	s := int(d.Seconds())
	if s >= 3600 {
		return fmt.Sprintf("%d:%02d:%02d", s/3600, s%3600/60, s%60)
	}
	return fmt.Sprintf("%d:%02d", s/60, s%60)
}

// Size formats a size in MB, or GB from 1 GB.
//
// Used for the recording size on screen.
//
// Parameters:
//   - n (int64): bytes.
//
// Returns:
//   - string: for example "210 MB" or "1.4 GB".
func Size(n int64) string {
	if n >= 1e9 {
		return fmt.Sprintf("%.1f GB", float64(n)/1e9)
	}
	return fmt.Sprintf("%.0f MB", float64(n)/1e6)
}

// Redact replaces the user's home folder with "~".
//
// Arguments in the START record pass through it, so a recording does not carry
// the Windows user name.
//
// Parameters:
//   - s (string): the text.
//
// Returns:
//   - string: the text without the home folder.
func Redact(s string) string {
	home, err := os.UserHomeDir()
	if err != nil || len(home) <= 3 {
		return s
	}
	for _, h := range []string{home, strings.ReplaceAll(home, `\`, "/"), strings.ReplaceAll(home, "/", `\`)} {
		s = strings.ReplaceAll(s, h, "~")
	}
	return s
}
