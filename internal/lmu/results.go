// SPDX-License-Identifier: Apache-2.0

package lmu

import (
	"encoding/base64"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/fclesio/simtap/internal/record"
)

// ResultsSubdir is where the game writes one XML per session (every lap of every
// driver, sectors, stops, incidents, penalties).
var ResultsSubdir = filepath.Join("UserData", "Log", "Results")

const (
	scanEvery  = 5 * time.Second
	maxResults = 32 << 20
	retries    = 12 // a file the game still holds is read again later, up to a minute
	finalTries = 3
	finalWait  = 500 * time.Millisecond
)

type sig struct {
	mtime int64
	size  int64
}

// Sink receives records.
type Sink interface{ PutJSON(source uint8, v any) }

// Results sends each results file new or changed since the start, once it stops growing.
type Results struct {
	dir     string
	out     Sink
	log     func(string)
	every   time.Duration
	seen    map[string]sig
	pending map[string]sig
	tries   map[string]int
	stop    chan struct{}
	done    chan struct{}
}

// NewResults prepares the watch of a results folder.
//
// Nothing is read until Start, which remembers the files that already exist.
//
// Parameters:
//   - dir (string): UserData/Log/Results in the game folder.
//   - out (Sink): where RESULTS_FILE records go.
//   - log (func(string)): the component's log.
//
// Returns:
//   - *Results: the watcher, not started.
func NewResults(dir string, out Sink, log func(string)) *Results {
	return &Results{dir: dir, out: out, log: log, every: scanEvery, pending: map[string]sig{},
		tries: map[string]int{}, stop: make(chan struct{}), done: make(chan struct{})}
}

// list reads the XML files of the folder with their time and size.
//
// Only .xml files count, in any letter case; folders are skipped.
//
// Returns:
//   - map[string]sig: per file name, its modification time and size; empty when the folder is missing.
func (w *Results) list() map[string]sig {
	out := map[string]sig{}
	ents, err := os.ReadDir(w.dir)
	if err != nil {
		return out
	}
	for _, e := range ents {
		if e.IsDir() || !strings.EqualFold(filepath.Ext(e.Name()), ".xml") {
			continue
		}
		if info, err := e.Info(); err == nil {
			out[e.Name()] = sig{info.ModTime().UnixNano(), info.Size()}
		}
	}
	return out
}

// Start remembers what already exists and watches every 5 s.
//
// Files from before the run are not sent.
//
// Side effects: starts a goroutine that reads the folder.
func (w *Results) Start() {
	w.seen = w.list()
	go func() {
		defer close(w.done)
		t := time.NewTicker(w.every)
		defer t.Stop()
		for {
			select {
			case <-w.stop:
				return
			case <-t.C:
				w.Scan(false)
			}
		}
	}()
}

// Stop ends the watch and picks up the last session's file.
//
// The game writes it when it leaves the session, often while SimTap is stopping;
// it is read up to three more times, half a second apart.
//
// Side effects: may send RESULTS_FILE records.
func (w *Results) Stop() {
	close(w.stop)
	<-w.done
	for i := 0; i < finalTries; i++ {
		if !w.Scan(true) {
			break
		}
		if i < finalTries-1 {
			time.Sleep(finalWait)
		}
	}
}

// Scan sends the files that changed and stopped growing.
//
// A file is sent when its size and time are the same on two scans (on the final
// scan at once). A file the game still holds open is tried again on later scans,
// up to a minute, without counting as a failure.
//
// Parameters:
//   - final (bool): the last scan at the end of the run.
//
// Returns:
//   - bool: true when a file is still held by the game and waits for another try.
//
// Side effects: reads files and sends records.
func (w *Results) Scan(final bool) bool {
	waiting := false
	for name, s := range w.list() {
		if w.seen[name] == s {
			continue
		}
		if w.pending[name] != s && !final {
			w.pending[name] = s // may still be written
			continue
		}
		if w.send(name, s) {
			delete(w.pending, name)
			delete(w.tries, name)
			w.seen[name] = s
			continue
		}
		n := w.tries[name] + 1
		w.tries[name] = n
		limit := retries
		if final {
			limit += finalTries
		}
		if n >= limit {
			w.log(fmt.Sprintf("[results] %s: still open after %d tries; giving up", name, n))
			delete(w.pending, name)
			delete(w.tries, name)
			w.seen[name] = s
			continue
		}
		waiting = true
	}
	return waiting
}

// send reads one results file and records it whole.
//
// Files over 32 MB are logged and skipped.
//
// Parameters:
//   - name (string): the file name.
//   - s (sig): its time and size.
//
// Returns:
//   - bool: true when handled (sent or too large), false when it could not be read now.
//
// Side effects: reads the file, sends a RESULTS_FILE record, logs.
func (w *Results) send(name string, s sig) bool {
	if s.size > maxResults {
		w.log(fmt.Sprintf("[results] %s: %d bytes, over %d; not sent", name, s.size, maxResults))
		return true
	}
	data, err := os.ReadFile(filepath.Join(w.dir, name))
	if err != nil {
		w.log(fmt.Sprintf("[results] %s: still open by the game? (%v); trying again", name, err))
		return false
	}
	w.out.PutJSON(record.SrcResultsFile, map[string]any{"name": name, "size": len(data), "mtime_ns": s.mtime,
		"b64": base64.StdEncoding.EncodeToString(data)})
	w.log(fmt.Sprintf("[results] %s (%d bytes)", name, len(data)))
	return true
}
