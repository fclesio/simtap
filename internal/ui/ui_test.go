// SPDX-License-Identifier: Apache-2.0

package ui

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/fclesio/simtap/internal/files"
)

// dataFolder points SimTap at an empty data folder.
//
// The folder is allowed for writing, and the log is closed when the test ends.
//
// Parameters:
//   - t (*testing.T): the test handle.
//
// Returns:
//   - string: the folder.
//
// Side effects: sets SIMTAP_DATA for the test.
func dataFolder(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("SIMTAP_DATA", dir)
	files.Reset()
	files.Allow(dir)
	t.Cleanup(func() { CloseLog(); files.Reset() })
	return dir
}

// TestDataFolders checks where SimTap keeps its files.
//
// SIMTAP_DATA wins; without it the folder is Documents/SimTap in the home folder.
//
// Parameters:
//   - t (*testing.T): the test handle; failures are reported on it.
func TestDataFolders(t *testing.T) {
	dir := dataFolder(t)
	if DataDir() != dir || RecordingsDir() != filepath.Join(dir, "recordings") {
		t.Errorf("data %q, recordings %q", DataDir(), RecordingsDir())
	}
	t.Setenv("SIMTAP_DATA", "")
	if want := filepath.Join("Documents", "SimTap"); !strings.HasSuffix(DataDir(), want) {
		t.Errorf("default folder %q", DataDir())
	}
}

// TestLogOfARun checks what a run leaves in its log.
//
// The first run is marked, components are named, DEBUG only appears when verbose, nothing is written after closing, and two runs in the same second get two files.
//
// Parameters:
//   - t (*testing.T): the test handle; failures are reported on it.
func TestLogOfARun(t *testing.T) {
	dir := dataFolder(t)
	l, err := OpenLog(false)
	if err != nil {
		t.Fatal(err)
	}
	if LogPath() != l.Path || filepath.Dir(l.Path) != filepath.Join(dir, "logs") {
		t.Errorf("log at %q", l.Path)
	}
	Logger("rest")("live")
	Mark("first_data", "ms=12")
	Debug("rest", "a detail")
	CloseLog()
	Logger("rest")("too late")
	b, _ := os.ReadFile(l.Path)
	for _, want := range []string{" INFO ux first_run\n", " INFO rest live\n", " INFO ux first_data ms=12\n"} {
		if !strings.Contains(string(b), want) {
			t.Errorf("no %q in the log:\n%s", want, b)
		}
	}
	if strings.Contains(string(b), "a detail") || strings.Contains(string(b), "too late") {
		t.Errorf("unexpected lines in the log:\n%s", b)
	}
	second, err := OpenLog(false)
	if err != nil {
		t.Fatal(err)
	}
	if second.Path == l.Path {
		t.Error("two runs share a log")
	}
	second.Verbose = true
	Debug("rest", "a detail")
	CloseLog()
	b, _ = os.ReadFile(second.Path)
	if strings.Contains(string(b), "first_run") || !strings.Contains(string(b), " DEBUG rest a detail\n") {
		t.Errorf("second log:\n%s", b)
	}
}

// TestPruneLogs checks which old logs are deleted.
//
// The 20 newest stay unless older than 14 days; this run's log always stays, and files that are not SimTap's logs are left alone.
//
// Parameters:
//   - t (*testing.T): the test handle; failures are reported on it.
func TestPruneLogs(t *testing.T) {
	dir := dataFolder(t)
	now := time.Now()
	put := func(name string, age time.Duration) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		os.Chtimes(p, now.Add(-age), now.Add(-age))
		return p
	}
	var logs []string
	for i := 0; i < 25; i++ {
		logs = append(logs, put(fmt.Sprintf("simtap-%02d.log", i), time.Duration(i)*time.Hour))
	}
	mine := put("simtap-mine.log", 30*24*time.Hour)
	other := put("notes.log", 30*24*time.Hour)
	PruneLogs(dir, mine)
	for i, p := range logs {
		if exists(p) != (i < keepLogs) {
			t.Errorf("log %d kept = %v", i, exists(p))
		}
	}
	if !exists(mine) || !exists(other) {
		t.Error("this run's log or another file was deleted")
	}

	old := dataFolder(t)
	dir = old
	newest, stale := put("simtap-a.log", 15*24*time.Hour), put("simtap-b.log", 16*24*time.Hour)
	PruneLogs(old, "")
	if !exists(newest) || exists(stale) {
		t.Errorf("newest kept = %v, stale kept = %v", exists(newest), exists(stale))
	}
}

// TestUnfinishedRunIsReported checks that a run knows how the one before it ended.
//
// A run that ended well says nothing; one that stopped halfway is described with its start, its stage and the logs folder.
//
// Parameters:
//   - t (*testing.T): the test handle; failures are reported on it.
func TestUnfinishedRunIsReported(t *testing.T) {
	dir := dataFolder(t)
	if prev := RunBegin("1"); prev != nil {
		t.Fatalf("first run found %v", prev)
	}
	RunEnd()
	if prev := RunBegin("1"); prev != nil {
		t.Fatalf("after a clean end: %v", prev)
	}
	RunStage("saving the recording")
	prev := RunBegin("2")
	if prev["version"] != "1" || prev["stage"] != "saving the recording" {
		t.Fatalf("after a crash: %v", prev)
	}
	prev["started"] = "2026-01-02T03:04:05"
	msg := LastRunMessage(prev)
	for _, want := range []string{"2026-01-02 03:04:05", "stopped while saving the recording", filepath.Join(dir, "logs")} {
		if !strings.Contains(msg, want) {
			t.Errorf("no %q in %q", want, msg)
		}
	}
	if msg := LastRunMessage(nil); !strings.Contains(msg, "(?) stopped while running") {
		t.Errorf("without details: %q", msg)
	}
	os.WriteFile(filepath.Join(dir, runFile), []byte("{half"), 0o644)
	if prev := RunBegin("3"); prev != nil {
		t.Errorf("a broken file gave %v", prev)
	}
}

// TestSingleInstance checks that a second SimTap is refused.
//
// The lock is free again after the first one releases it.
//
// Parameters:
//   - t (*testing.T): the test handle; failures are reported on it.
func TestSingleInstance(t *testing.T) {
	dataFolder(t)
	release, err := SingleInstance("ui-test")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := SingleInstance("ui-test"); err != ErrAlreadyRunning {
		t.Errorf("second instance: %v", err)
	}
	release()
	release, err = SingleInstance("ui-test")
	if err != nil {
		t.Fatalf("after the release: %v", err)
	}
	release()
}

// TestScreenWithoutTerminal checks the status block when output goes to a file.
//
// Each change is one line, an unchanged text prints nothing, and a live line prints only the first time.
//
// Parameters:
//   - t (*testing.T): the test handle; failures are reported on it.
func TestScreenWithoutTerminal(t *testing.T) {
	var b bytes.Buffer
	s := &Screen{w: &b, lines: map[string]string{}}
	s.Set("game", "waiting", false)
	s.Set("game", "waiting", false)
	s.Set("clock", "0:01", true)
	s.Set("clock", "0:02", true)
	s.Set("game", "found", false)
	if want := "waiting\n0:01\nfound\n"; b.String() != want {
		t.Errorf("printed %q, want %q", b.String(), want)
	}
	if s.Line("clock") != "0:02" {
		t.Errorf("clock = %q", s.Line("clock"))
	}
	s.Drop("clock")
	s.Drop("nothing")
	if s.Line("clock") != "" || s.Line("game") != "found" {
		t.Error("Drop removed the wrong line")
	}
}

// TestScreenOnATerminal checks the ANSI sequences that redraw the block.
//
// The cursor goes up over the old block, each line is cleared before it is written, and a dropped line is cleared too.
//
// Parameters:
//   - t (*testing.T): the test handle; failures are reported on it.
func TestScreenOnATerminal(t *testing.T) {
	var b bytes.Buffer
	s := &Screen{w: &b, tty: true, lines: map[string]string{}}
	steps := []struct {
		do   func()
		want string
	}{
		{func() { s.Set("a", "one", false) }, "\x1b[2Kone\n"},
		{func() { s.Set("b", "two", true) }, "\x1b[1F\x1b[2Kone\n\x1b[2Ktwo\n"},
		{func() { s.Drop("a") }, "\x1b[2F\x1b[2Ktwo\n\x1b[2K\n\x1b[1F"},
	}
	for i, st := range steps {
		b.Reset()
		st.do()
		if b.String() != st.want {
			t.Errorf("step %d wrote %q, want %q", i, b.String(), st.want)
		}
	}
}

// TestFormats checks the clock, the size and the hidden home folder.
//
// The values around one hour and 1 GB change format; the home folder becomes ~ with either slash.
//
// Parameters:
//   - t (*testing.T): the test handle; failures are reported on it.
func TestFormats(t *testing.T) {
	for d, want := range map[time.Duration]string{59 * time.Second: "0:59", 754 * time.Second: "12:34",
		time.Hour: "1:00:00", 3723 * time.Second: "1:02:03"} {
		if got := Clock(d); got != want {
			t.Errorf("Clock(%v) = %q, want %q", d, got, want)
		}
	}
	for n, want := range map[int64]string{0: "0 MB", 210e6: "210 MB", 14e8: "1.4 GB"} {
		if got := Size(n); got != want {
			t.Errorf("Size(%d) = %q, want %q", n, got, want)
		}
	}
	home, err := os.UserHomeDir()
	if err != nil || len(home) <= 3 {
		t.Skip("no home folder")
	}
	for _, h := range []string{home, strings.ReplaceAll(home, `\`, "/"), strings.ReplaceAll(home, "/", `\`)} {
		if got := Redact("--out " + h + "/x"); got != "--out ~/x" {
			t.Errorf("Redact = %q", got)
		}
	}
}
