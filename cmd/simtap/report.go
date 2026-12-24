// SPDX-License-Identifier: Apache-2.0

package main

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"

	"github.com/fclesio/simtap/internal/files"
	"github.com/fclesio/simtap/internal/ui"
)

// reportLogs is how many of the newest logs go into a report.
const reportLogs = 5

// cmdReport makes a zip for whoever helps the driver.
//
// The zip holds the newest logs, the versions and the doctor's lines. No
// recording goes in, and nothing is sent: the zip stays in the data folder and
// the driver decides what to do with it. The user's home folder becomes "~" in
// every file, and the PC's name is not in it.
//
// Parameters:
//   - args ([]string): the doctor options (--receiver, --fake…), passed on to the doctor.
//
// Returns:
//   - int: 0 when the zip was written, 1 otherwise.
//
// Side effects: runs the doctor (see cmdDoctor), writes the zip in the data folder.
//
// Example:
//
//	simtap report
func cmdReport(args []string) int {
	path, err := makeReport(args, ui.DataDir())
	if err != nil {
		ui.Err("The report could not be written: " + err.Error())
		return 1
	}
	ui.Say("Report saved: " + path)
	ui.Say("Send this file to whoever helps you. It has the logs and versions, no recording.")
	return 0
}

// makeReport writes the report zip into a folder.
//
// It runs the doctor into a buffer, reads the newest logs, removes the home
// folder from both and writes versions.json, doctor.txt and logs/ into
// simtap-report-<date>.zip.
//
// Parameters:
//   - args ([]string): the doctor options.
//   - dir (string): the folder for the zip (the data folder).
//
// Returns:
//   - string: the zip's path.
//   - error: an error if the zip cannot be written, otherwise nil.
//
// Side effects: runs the doctor, creates the zip.
func makeReport(args []string, dir string) (string, error) {
	files.Allow(dir)
	if err := files.MkdirAll(dir); err != nil {
		return "", err
	}
	var doc bytes.Buffer
	code := doctor(args, &doc)
	logs := newestLogs(filepath.Join(dir, "logs"), reportLogs)
	names := make([]string, len(logs))
	for i, l := range logs {
		names[i] = filepath.Base(l)
	}
	info, _ := json.MarshalIndent(map[string]any{"simtap": Version, "go": runtime.Version(),
		"platform": runtime.GOOS + "/" + runtime.GOARCH, "made": time.Now().Format("2006-01-02T15:04:05"),
		"doctor_exit": code, "logs": names}, "", "  ")

	path := filepath.Join(dir, "simtap-report-"+time.Now().Format("20060102-150405")+".zip")
	f, err := files.Create(path)
	if err != nil {
		return "", err
	}
	z := zip.NewWriter(f)
	put := func(name string, data []byte) error {
		w, err := z.Create(name)
		if err != nil {
			return err
		}
		_, err = w.Write(data)
		return err
	}
	err = put("versions.json", info)
	if err == nil {
		err = put("doctor.txt", []byte(ui.Redact(doc.String())))
	}
	for _, l := range logs {
		if err != nil {
			break
		}
		b, rerr := os.ReadFile(l)
		if rerr != nil {
			continue
		}
		err = put("logs/"+filepath.Base(l), []byte(ui.Redact(string(b))))
	}
	if cerr := z.Close(); err == nil {
		err = cerr
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		files.Remove(path)
		return "", err
	}
	return path, nil
}

// newestLogs lists the newest SimTap logs of a folder.
//
// Logs are simtap-*.log files; the newest last, as they happened.
//
// Parameters:
//   - dir (string): the logs folder.
//   - n (int): how many at most.
//
// Returns:
//   - []string: their paths, oldest first; empty when the folder is missing.
func newestLogs(dir string, n int) []string {
	ents, _ := os.ReadDir(dir)
	type lf struct {
		path string
		mod  time.Time
	}
	var all []lf
	for _, e := range ents {
		if !strings.HasPrefix(e.Name(), "simtap-") || !strings.HasSuffix(e.Name(), ".log") {
			continue
		}
		if i, err := e.Info(); err == nil {
			all = append(all, lf{filepath.Join(dir, e.Name()), i.ModTime()})
		}
	}
	sort.Slice(all, func(a, b int) bool { return all[a].mod.Before(all[b].mod) })
	if len(all) > n {
		all = all[len(all)-n:]
	}
	out := make([]string, len(all))
	for i, l := range all {
		out[i] = l.path
	}
	return out
}
