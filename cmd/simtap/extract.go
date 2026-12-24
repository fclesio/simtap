// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bufio"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/fclesio/simtap/internal/files"
	"github.com/fclesio/simtap/internal/record"
	"github.com/fclesio/simtap/internal/stats"
)

// extractor writes the content of a recording into plain files.
type extractor struct {
	dir    string
	routes map[string]*jsonl
}

// jsonl is one open JSON Lines file.
type jsonl struct {
	f *os.File
	w *bufio.Writer
}

// newExtractor prepares extraction into a folder.
//
// The folder becomes one SimTap may write in; it is created if needed.
//
// Parameters:
//   - dir (string): the folder to extract into.
//
// Returns:
//   - *extractor: the extractor.
//   - error: an error if the folder cannot be created, otherwise nil.
//
// Side effects: creates the folder.
//
// Example:
//
//	ex, err := newExtractor("out")
//	s, err := summarize("capture.simtap", ex)
//	ex.close()
func newExtractor(dir string) (*extractor, error) {
	files.Allow(dir)
	if err := files.MkdirAll(dir); err != nil {
		return nil, err
	}
	return &extractor{dir: dir, routes: map[string]*jsonl{}}, nil
}

// frame writes one decoded memory frame.
//
// Each frame goes to <dir>/<id>_<source>/<run>_<seq>.bin, exactly as the game
// wrote it, ready for a hex editor or a decoder. A nil extractor does nothing.
//
// Parameters:
//   - r (*record.Record): the record (for source, run and sequence).
//   - data ([]byte): the decoded frame.
//
// Returns:
//   - error: an error if the file cannot be written, otherwise nil.
//
// Side effects: creates a folder per source and a file per frame.
func (e *extractor) frame(r *record.Record, data []byte) error {
	if e == nil {
		return nil
	}
	d := filepath.Join(e.dir, fmt.Sprintf("%02d_%s", r.Source, safe(record.SourceName(r.Source))))
	if err := files.MkdirAll(d); err != nil {
		return err
	}
	return files.WriteFile(filepath.Join(d, fmt.Sprintf("%08x_%08d.bin", r.RunID, r.Seq)), data)
}

// rest appends one REST answer, or one websocket message, to its JSON Lines file.
//
// Each line is the record's JSON with its time ("t_s"); one file per route,
// <dir>/<id>_<route>.jsonl (the websocket goes to 16_ws_LiveStandings.jsonl).
// A nil extractor does nothing.
//
// Parameters:
//   - r (*record.Record): the REST record.
//   - key (string): the route, or the source name.
//   - t (float64): the record's time in seconds.
//
// Returns:
//   - error: an error if the record or the file cannot be read or written, otherwise nil.
//
// Side effects: creates or appends to a .jsonl file.
func (e *extractor) rest(r *record.Record, key string, t float64) error {
	if e == nil {
		return nil
	}
	j := e.routes[key]
	if j == nil {
		name := fmt.Sprintf("%02d_%s.jsonl", r.Source, safe(strings.Trim(key, "/")))
		f, err := files.Create(filepath.Join(e.dir, name))
		if err != nil {
			return err
		}
		j = &jsonl{f: f, w: bufio.NewWriter(f)}
		e.routes[key] = j
	}
	var m map[string]any
	if err := r.JSON(&m); err != nil {
		return err
	}
	m["t_s"] = stats.Round(t, 3)
	b, err := json.Marshal(m)
	if err != nil {
		return err
	}
	j.w.Write(b)
	return j.w.WriteByte('\n')
}

// file writes a file carried whole in a record (plugin settings, results).
//
// SDK_FILE and RESULTS_FILE records hold a name and, when the content may be
// shared, the file in base64; it goes to <dir>/<sub>/<name>. A record without
// content (the game's header is listed, never copied) writes nothing. A nil
// extractor does nothing.
//
// Parameters:
//   - r (*record.Record): the SDK_FILE or RESULTS_FILE record.
//   - sub (string): the subfolder, "sdk" or "results".
//
// Returns:
//   - error: an error if the record or the file cannot be read or written, otherwise nil.
//
// Side effects: creates the file.
func (e *extractor) file(r *record.Record, sub string) error {
	if e == nil {
		return nil
	}
	var j struct {
		Name string `json:"name"`
		B64  string `json:"b64"`
	}
	if err := r.JSON(&j); err != nil || j.B64 == "" {
		return err
	}
	data, err := base64.StdEncoding.DecodeString(j.B64)
	if err != nil {
		return err
	}
	p := filepath.Join(e.dir, sub, filepath.FromSlash(j.Name))
	if !files.Inside(p) || strings.Contains(j.Name, "..") {
		return fmt.Errorf("a file name that leaves the extract folder: %q", j.Name)
	}
	if err := files.MkdirAll(filepath.Dir(p)); err != nil {
		return err
	}
	return files.WriteFile(p, data)
}

// close flushes and closes the JSON Lines files.
//
// A nil extractor does nothing.
//
// Returns:
//   - error: the first error closing a file, otherwise nil.
//
// Side effects: closes files.
func (e *extractor) close() error {
	if e == nil {
		return nil
	}
	var first error
	for _, j := range e.routes {
		if err := j.w.Flush(); err != nil && first == nil {
			first = err
		}
		if err := j.f.Close(); err != nil && first == nil {
			first = err
		}
	}
	return first
}

// safe turns a name into one usable as a file name.
//
// Spaces, slashes and characters Windows does not accept become "_".
//
// Parameters:
//   - s (string): the name.
//
// Returns:
//   - string: the file-safe name.
func safe(s string) string {
	return strings.Map(func(c rune) rune {
		if strings.ContainsRune(` /\:*?"<>|$`, c) {
			return '_'
		}
		return c
	}, s)
}
