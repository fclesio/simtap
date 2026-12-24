// SPDX-License-Identifier: Apache-2.0

package main

import (
	"crypto/sha256"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"sort"

	"github.com/fclesio/simtap/internal/record"
	"github.com/fclesio/simtap/internal/stats"
	"github.com/fclesio/simtap/internal/ui"
)

// ShmSummary is one memory source of a recording.
type ShmSummary struct {
	Frames      int      `json:"frames"`
	Hz          *float64 `json:"hz"`
	DtP50       *float64 `json:"dt_ms_p50"`
	DtP95       *float64 `json:"dt_ms_p95"`
	RawMin      int      `json:"raw_bytes_min"`
	RawMax      int      `json:"raw_bytes_max"`
	RawTotal    int64    `json:"raw_total"`
	StoredTotal int64    `json:"stored_total"`
	Torn        int      `json:"torn"`
	Undecodable int      `json:"undecodable"`
	Digest      string   `json:"sha256_of_frames"` // equal on two recordings = the same frames
}

// RestSummary is one REST path of a recording.
type RestSummary struct {
	Calls     int            `json:"calls"`
	Status    map[string]int `json:"status"`
	MsP50     *float64       `json:"ms_p50"`
	MsP95     *float64       `json:"ms_p95"`
	RepeatPct float64        `json:"repeat_pct"`
}

// Summary of a recording.
type Summary struct {
	File     string                  `json:"file"`
	Runs     []string                `json:"runs"`
	Start    []map[string]any        `json:"start"`
	Shm      map[string]*ShmSummary  `json:"shm"`
	Rest     map[string]*RestSummary `json:"rest"`
	WS       int                     `json:"ws_messages"`
	Results  []string                `json:"results_files"`
	SDKFiles int                     `json:"sdk_files"`
	Status   []map[string]any        `json:"status"`
	Legacy   bool                    `json:"legacy_lde1,omitempty"`
}

type shmAcc struct {
	s       *ShmSummary
	t       []float64
	h       hashW
	min     int
	started bool
}

type hashW struct{ sum [32]byte }

// summarize reads a recording and counts what is in it.
//
// Per memory source it counts frames, rate, intervals, raw and stored bytes,
// torn frames and frames whose delta base is missing, and a digest of the
// decoded frames (two recordings with the same digest hold the same frames). Per
// REST path it counts calls, statuses, timings and repeated bodies. It also
// lists runs, START records, statuses, websocket messages, results and SDK files.
//
// Parameters:
//   - path (string): the .simtap (or .lde) file.
//   - ex (*extractor): where to extract every frame and record, or nil.
//
// Returns:
//   - *Summary: the summary.
//   - error: an error if the file cannot be opened or holds something that is not a record, otherwise nil.
//
// Example:
//
//	s, err := summarize("capture.simtap", nil)
//	if err != nil {
//		log.Fatal(err)
//	}
//	fmt.Println(s.Shm["LMU_Data"].Frames)
func summarize(path string, ex *extractor) (*Summary, error) {
	out := &Summary{File: path, Shm: map[string]*ShmSummary{}, Rest: map[string]*RestSummary{}}
	acc := map[uint8]*shmAcc{}
	restMs := map[string][]float64{}
	restLast := map[string][32]byte{}
	runs := map[uint32]bool{}
	var dec record.Decoder
	err := record.ReadFile(path, func(r *record.Record) error {
		runs[r.RunID] = true
		t := float64(r.MonoNs) / 1e9
		switch {
		case r.Source >= 1 && r.Source <= 9:
			d, err := dec.Decode(r)
			name := record.SourceName(r.Source)
			a := acc[r.Source]
			if a == nil {
				a = &shmAcc{s: &ShmSummary{}}
				acc[r.Source] = a
				out.Shm[name] = a.s
			}
			if err != nil || d == nil {
				a.s.Undecodable++
				return nil
			}
			a.s.Frames++
			a.t = append(a.t, t)
			if err := ex.frame(r, d); err != nil {
				return err
			}
			if !a.started || len(d) < a.s.RawMin {
				a.s.RawMin = len(d)
			}
			a.started = true
			a.s.RawMax = max(a.s.RawMax, len(d))
			a.s.RawTotal += int64(len(d))
			a.s.StoredTotal += int64(len(r.Payload))
			if r.Flags&record.FlagTorn != 0 {
				a.s.Torn++
			}
			h := sha256.New()
			h.Write(a.h.sum[:])
			h.Write(d)
			copy(a.h.sum[:], h.Sum(nil))
		case r.Source >= 10 && r.Source <= 15:
			var j struct {
				Path   string  `json:"path"`
				Status *int    `json:"status"`
				Ms     float64 `json:"ms"`
				Body   *string `json:"body"`
			}
			if r.JSON(&j) != nil {
				return nil
			}
			key := j.Path
			if key == "" {
				key = record.SourceName(r.Source)
			}
			s := out.Rest[key]
			if s == nil {
				s = &RestSummary{Status: map[string]int{}}
				out.Rest[key] = s
			}
			s.Calls++
			if err := ex.rest(r, key, t); err != nil {
				return err
			}
			st := "null"
			if j.Status != nil {
				st = fmt.Sprint(*j.Status)
			}
			s.Status[st]++
			restMs[key] = append(restMs[key], j.Ms)
			if j.Body != nil {
				h := sha256.Sum256([]byte(*j.Body))
				if last, ok := restLast[key]; ok && last == h {
					s.RepeatPct++
				}
				restLast[key] = h
			}
		case r.Source == record.SrcWSUI:
			out.WS++
			if err := ex.rest(r, "ws/LiveStandings", t); err != nil {
				return err
			}
		case r.Source == record.SrcStatus:
			var j map[string]any
			if r.JSON(&j) == nil {
				j["t_s"] = stats.Round(t, 2)
				out.Status = append(out.Status, j)
			}
		case r.Source == record.SrcStart:
			var j map[string]any
			if r.JSON(&j) == nil {
				out.Start = append(out.Start, j)
			}
		case r.Source == record.SrcSDKFile:
			out.SDKFiles++
			if err := ex.file(r, "sdk"); err != nil {
				return err
			}
		case r.Source == record.SrcResultsFile:
			var j struct {
				Name string `json:"name"`
			}
			if r.JSON(&j) == nil {
				out.Results = append(out.Results, j.Name)
			}
			if err := ex.file(r, "results"); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	for id := range runs {
		out.Runs = append(out.Runs, fmt.Sprintf("%08x", id))
	}
	sort.Strings(out.Runs)
	for _, a := range acc {
		if n := len(a.t); n > 1 {
			span := a.t[n-1] - a.t[0]
			if span > 0 {
				hz := stats.Round(float64(n-1)/span, 1)
				a.s.Hz = &hz
			}
			dt := make([]float64, n-1)
			for i := 1; i < n; i++ {
				dt[i-1] = (a.t[i] - a.t[i-1]) * 1000
			}
			a.s.DtP50, a.s.DtP95 = stats.PctPtr(dt, 50, 2), stats.PctPtr(dt, 95, 2)
		}
		a.s.Digest = fmt.Sprintf("%x", a.h.sum[:8])
	}
	for k, s := range out.Rest {
		s.MsP50, s.MsP95 = stats.PctPtr(restMs[k], 50, 1), stats.PctPtr(restMs[k], 95, 1)
		s.RepeatPct = stats.Round(100*s.RepeatPct/float64(max(1, s.Calls-1)), 1)
	}
	return out, nil
}

// cmdRead prints the summary of a recording.
//
// The text is a table per kind of source; --json prints the Summary for machines
// (the parity tool compares it with the Python reader).
//
// Parameters:
//   - args ([]string): [--json] [--extract DIR] FILE.
//
// Returns:
//   - int: 0 on success, 1 when the file cannot be read, 2 on a usage error.
func cmdRead(args []string) int {
	fs := flag.NewFlagSet("read", flag.ContinueOnError)
	asJSON := fs.Bool("json", false, "the summary as JSON")
	extract := fs.String("extract", "", "also write every frame (.bin) and every REST answer (.jsonl) into DIR")
	if fs.Parse(args) != nil || fs.NArg() != 1 {
		ui.Err("usage: simtap read [--json] [--extract DIR] FILE")
		return 2
	}
	var ex *extractor
	if *extract != "" {
		var err error
		if ex, err = newExtractor(*extract); err != nil {
			ui.Err(err.Error())
			return 1
		}
	}
	s, err := summarize(fs.Arg(0), ex)
	if cerr := ex.close(); err == nil {
		err = cerr
	}
	if err != nil {
		ui.Err(err.Error())
		return 1
	}
	if *asJSON {
		b, _ := json.MarshalIndent(s, "", "  ")
		os.Stdout.Write(append(b, '\n'))
		return 0
	}
	ui.Say(fmt.Sprintf("file: %s · runs: %v", s.File, s.Runs))
	for _, st := range s.Start {
		ui.Say(fmt.Sprintf("  %v %v · %v · started %v", firstKey(st, "simtap", "collector"), st["platform"], st["games"], st["started"]))
	}
	ui.Say("\nshared memory")
	ui.Say(fmt.Sprintf("  %-16s %8s %7s %14s %17s %9s %9s %5s", "source", "frames", "Hz", "dt p50/p95 ms", "bytes min–max", "raw MB", "stored MB", "torn"))
	names := sortedKeys(s.Shm)
	for _, n := range names {
		v := s.Shm[n]
		ui.Say(fmt.Sprintf("  %-16s %8d %7s %14s %17s %9.1f %9.1f %5d", n, v.Frames, fp(v.Hz),
			fp(v.DtP50)+"/"+fp(v.DtP95), fmt.Sprintf("%d–%d", v.RawMin, v.RawMax),
			float64(v.RawTotal)/1e6, float64(v.StoredTotal)/1e6, v.Torn))
	}
	if len(names) == 0 {
		ui.Say("  (no frames)")
	}
	ui.Say("\nREST")
	for _, p := range sortedKeys(s.Rest) {
		v := s.Rest[p]
		ui.Say(fmt.Sprintf("  %-40s %6d calls · p50/p95 %s/%s ms · %v · %.0f%% same", p, v.Calls, fp(v.MsP50), fp(v.MsP95), v.Status, v.RepeatPct))
	}
	ui.Say(fmt.Sprintf("\nwebsocket messages: %d · results files: %d · header/plugin files: %d", s.WS, len(s.Results), s.SDKFiles))
	if *extract != "" {
		ui.Say("extracted into " + *extract)
	}
	return 0
}

// firstKey finds the first of several keys present in a map.
//
// It is used to show the program that wrote a START record, whichever name it used.
//
// Parameters:
//   - m (map[string]any): the map to look in.
//   - keys (...string): the keys, in order of preference.
//
// Returns:
//   - any: "key value" of the first key found, or "" when none is present.
func firstKey(m map[string]any, keys ...string) any {
	for _, k := range keys {
		if v, ok := m[k]; ok {
			return fmt.Sprintf("%s %v", k, v)
		}
	}
	return ""
}

// fp formats an optional number.
//
// Missing values print as "-" so the tables stay aligned.
//
// Parameters:
//   - v (*float64): the value, or nil.
//
// Returns:
//   - string: the number, or "-" when v is nil.
func fp(v *float64) string {
	if v == nil {
		return "-"
	}
	return fmt.Sprint(*v)
}

// sortedKeys returns the keys of a map in order.
//
// Go maps have no order; the summary tables are printed sorted by name.
//
// Parameters:
//   - m (map[string]V): any map with string keys.
//
// Returns:
//   - []string: the keys, sorted.
func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
