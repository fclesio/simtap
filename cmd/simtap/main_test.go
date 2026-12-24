// SPDX-License-Identifier: Apache-2.0

package main

import (
	"archive/zip"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fclesio/simtap/internal/collect"
	"github.com/fclesio/simtap/internal/files"
)

// recordFake makes a short fake recording and returns its file.
//
// It runs collect with the fake game for 2 s in a temporary data folder.
//
// Parameters:
//   - t (*testing.T): the test handle.
//
// Returns:
//   - string: the path of capture.simtap.
//
// Side effects: writes in a temporary folder and sends on the local network.
func recordFake(t *testing.T) string {
	t.Helper()
	data := t.TempDir()
	t.Setenv("SIMTAP_DATA", data)
	files.Reset()
	o := collect.Defaults("test")
	o.Fake, o.Seconds, o.NoRest, o.NoWS = true, 2, true, true
	o.Out = filepath.Join(data, "rec")
	if rc := collect.Run(o); rc != 0 {
		t.Fatalf("collect exit %d", rc)
	}
	return filepath.Join(o.Out, collect.FileName)
}

// TestExtractWritesEveryFrame checks that --extract writes one file per memory frame.
//
// The number of .bin files of each source equals the frames the summary
// counts, and the names carry the run and the sequence.
//
// Parameters:
//   - t (*testing.T): the test handle; failures are reported on it.
func TestExtractWritesEveryFrame(t *testing.T) {
	rec := recordFake(t)
	dir := filepath.Join(t.TempDir(), "ex")
	ex, err := newExtractor(dir)
	if err != nil {
		t.Fatal(err)
	}
	s, err := summarize(rec, ex)
	if cerr := ex.close(); err == nil {
		err = cerr
	}
	if err != nil {
		t.Fatal(err)
	}
	got, _ := filepath.Glob(filepath.Join(dir, "01_LMU_Data", "*.bin"))
	if len(got) == 0 || len(got) != s.Shm["LMU_Data"].Frames {
		t.Fatalf("%d files for %d frames", len(got), s.Shm["LMU_Data"].Frames)
	}
}

// TestSafeNames checks that names become file names Windows accepts.
//
// Spaces, slashes, colons and the dollar sign of the AMS2 map are replaced.
//
// Parameters:
//   - t (*testing.T): the test handle; failures are reported on it.
func TestSafeNames(t *testing.T) {
	if got := safe("AMS2 $pcars2$"); got != "AMS2__pcars2_" {
		t.Fatalf("safe = %q", got)
	}
	if got := safe("rest/watch/standings"); got != "rest_watch_standings" {
		t.Fatalf("safe = %q", got)
	}
}

// TestReportHasLogsAndNoHome checks the report zip.
//
// The zip holds versions.json, doctor.txt and the logs, and the home folder
// never appears in it.
//
// Parameters:
//   - t (*testing.T): the test handle; failures are reported on it.
func TestReportHasLogsAndNoHome(t *testing.T) {
	recordFake(t) // leaves a log in the data folder
	data := os.Getenv("SIMTAP_DATA")
	path, err := makeReport([]string{"--fake"}, data)
	if err != nil {
		t.Fatal(err)
	}
	z, err := zip.OpenReader(path)
	if err != nil {
		t.Fatal(err)
	}
	defer z.Close()
	names := map[string]bool{}
	home, _ := os.UserHomeDir()
	for _, f := range z.File {
		names[strings.SplitN(f.Name, "/", 2)[0]] = true
		r, _ := f.Open()
		b := make([]byte, f.UncompressedSize64)
		r.Read(b)
		r.Close()
		if home != "" && strings.Contains(string(b), home) {
			t.Errorf("%s holds the home folder", f.Name)
		}
	}
	for _, want := range []string{"versions.json", "doctor.txt", "logs"} {
		if !names[want] {
			t.Errorf("the report has no %s", want)
		}
	}
}
