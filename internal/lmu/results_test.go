// SPDX-License-Identifier: Apache-2.0

package lmu

import (
	"encoding/base64"
	"os"
	"path/filepath"
	"testing"

	"github.com/fclesio/simtap/internal/record"
)

// keepSink keeps the results files it receives.
type keepSink struct {
	names []string
	data  []string
}

// PutJSON keeps the name and the decoded content of a RESULTS_FILE record.
//
// Any other source is kept as "wrong source", so a test fails on it.
//
// Parameters:
//   - source (uint8): the record's source.
//   - v (any): the record.
func (k *keepSink) PutJSON(source uint8, v any) {
	if source != record.SrcResultsFile {
		k.names = append(k.names, "wrong source")
		return
	}
	m := v.(map[string]any)
	b, _ := base64.StdEncoding.DecodeString(m["b64"].(string))
	k.names = append(k.names, m["name"].(string))
	k.data = append(k.data, string(b))
}

// watch makes a results watcher that is scanned by hand.
//
// The files already in the folder count as seen, as Start does.
//
// Parameters:
//   - dir (string): the results folder.
//
// Returns:
//   - *Results: the watcher, without its goroutine.
//   - *keepSink: what it sent.
func watch(dir string) (*Results, *keepSink) {
	k := &keepSink{}
	w := NewResults(dir, k, func(string) {})
	w.seen = w.list()
	return w, k
}

// TestResultsWaitUntilWritten checks that a file is sent once, whole.
//
// Old files and other types are not sent; a new file waits while it grows and is
// sent when two scans agree; a later change sends it again.
//
// Parameters:
//   - t (*testing.T): the test handle; failures are reported on it.
func TestResultsWaitUntilWritten(t *testing.T) {
	d := t.TempDir()
	put(t, filepath.Join(d, "old.xml"), "old")
	w, k := watch(d)
	put(t, filepath.Join(d, "race.XML"), "<half")
	put(t, filepath.Join(d, "notes.txt"), "no")
	w.Scan(false)
	put(t, filepath.Join(d, "race.XML"), "<half><rest>")
	w.Scan(false)
	if len(k.names) != 0 {
		t.Fatalf("sent %v while the file was growing", k.names)
	}
	w.Scan(false)
	w.Scan(false)
	if len(k.names) != 1 || k.names[0] != "race.XML" || k.data[0] != "<half><rest>" {
		t.Fatalf("sent %v %q, want race.XML once and whole", k.names, k.data)
	}
	put(t, filepath.Join(d, "race.XML"), "<half><rest><more>")
	w.Scan(false)
	w.Scan(false)
	if len(k.names) != 2 || k.data[1] != "<half><rest><more>" {
		t.Fatalf("a changed file was not sent again: %v", k.names)
	}
}

// TestResultsLastFileOnStop checks that the last session's file is not lost.
//
// The game writes it as the session ends, so Stop sends it without a second scan.
//
// Parameters:
//   - t (*testing.T): the test handle; failures are reported on it.
func TestResultsLastFileOnStop(t *testing.T) {
	d := t.TempDir()
	k := &keepSink{}
	w := NewResults(d, k, func(string) {})
	w.Start()
	put(t, filepath.Join(d, "last.xml"), "end")
	w.Stop()
	if len(k.data) != 1 || k.data[0] != "end" {
		t.Fatalf("sent %v", k.names)
	}
}

// TestResultsUnreadableFile checks that an unreadable file is retried, then given up.
//
// A link to nowhere stands in for a file the game holds: listed, but not readable.
//
// Parameters:
//   - t (*testing.T): the test handle; failures are reported on it.
func TestResultsUnreadableFile(t *testing.T) {
	d := t.TempDir()
	w, k := watch(d)
	if err := os.Symlink(filepath.Join(d, "nowhere"), filepath.Join(d, "held.xml")); err != nil {
		t.Skip("no symbolic links here:", err)
	}
	w.Scan(false) // first sight: may still be written
	for i := 1; i < retries; i++ {
		if !w.Scan(false) {
			t.Fatalf("gave up after %d tries, want %d", i, retries)
		}
	}
	if w.Scan(false) {
		t.Fatalf("still waiting after %d tries", retries)
	}
	if len(k.names) != 0 {
		t.Fatalf("sent %v", k.names)
	}
}
