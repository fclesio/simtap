// SPDX-License-Identifier: Apache-2.0

package main

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/fclesio/simtap/internal/files"
	"github.com/fclesio/simtap/internal/record"
)

// capture runs a function and returns what it printed.
//
// Standard output and standard error go to one file during the call.
//
// Parameters:
//   - t (*testing.T): the test handle.
//   - fn (func() int): the command to run.
//
// Returns:
//   - int: what fn returned.
//   - string: everything it printed.
//
// Side effects: replaces os.Stdout and os.Stderr during the call.
func capture(t *testing.T, fn func() int) (int, string) {
	t.Helper()
	f, err := os.CreateTemp(t.TempDir(), "out")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	so, se := os.Stdout, os.Stderr
	os.Stdout, os.Stderr = f, f
	defer func() { os.Stdout, os.Stderr = so, se }()
	code := fn()
	f.Seek(0, io.SeekStart)
	b, _ := io.ReadAll(f)
	return code, string(b)
}

// writeRecording writes records into a recording file.
//
// Each value is stored as JSON, one second after the one before it.
//
// Parameters:
//   - t (*testing.T): the test handle.
//   - recs ([]record.Record): the records; Payload is already set.
//
// Returns:
//   - string: the path of the file.
//
// Side effects: writes in a temporary folder.
func writeRecording(t *testing.T, recs []record.Record) string {
	t.Helper()
	var b []byte
	for i := range recs {
		recs[i].RunID, recs[i].Seq = 0xabc, uint32(i)
		recs[i].MonoNs = uint64(i+1) * 1e9
		b = append(b, record.Encode(&recs[i])...)
	}
	p := filepath.Join(t.TempDir(), "capture.simtap")
	if err := os.WriteFile(p, b, 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

// jsonRec makes a JSON record of a source.
//
// The run, the sequence and the time are filled in by writeRecording.
//
// Parameters:
//   - src (uint8): the source id.
//   - v (any): the content.
//
// Returns:
//   - record.Record: the record.
func jsonRec(src uint8, v any) record.Record {
	b, _ := json.Marshal(v)
	return record.Record{Source: src, Flags: record.FlagJSON, Payload: b}
}

// TestCommandLine checks the exit codes and the answers that need no game.
//
// Help, version and dictionary succeed; an unknown command and bad options are usage errors (2); a missing file is an error (1).
//
// Parameters:
//   - t (*testing.T): the test handle; failures are reported on it.
func TestCommandLine(t *testing.T) {
	for _, c := range []struct {
		args string
		code int
		want string
	}{
		{"--help", 0, "usage: simtap"},
		{"--help-all", 0, "-native-hz"},
		{"--version", 0, "simtap " + Version},
		{"dictionary", 0, "LMU_Data"},
		{"dance", 2, `unknown command "dance"`},
		{"--no-such-option", 2, "no-such-option"},
		{"read", 2, "usage: simtap read"},
		{"read no-such-file.simtap", 1, "no-such-file.simtap"},
		{"listen --no-such-option", 2, "no-such-option"},
	} {
		code, out := capture(t, func() int { return run(strings.Fields(c.args)) })
		if code != c.code || !strings.Contains(out, c.want) {
			t.Errorf("simtap %s: exit %d, want %d; printed:\n%s", c.args, code, c.code, out)
		}
	}
}

// TestDictionaryIsCompleteJSON checks the dictionary other programs read.
//
// It is valid JSON, sorted by id, and lists memory, REST, websocket and control sources, each with a name.
//
// Parameters:
//   - t (*testing.T): the test handle; failures are reported on it.
func TestDictionaryIsCompleteJSON(t *testing.T) {
	_, out := capture(t, func() int { return cmdDictionary(nil) })
	var d struct {
		Format  string
		Sources []struct {
			ID         int
			Name, Type string
		}
	}
	if err := json.Unmarshal([]byte(out), &d); err != nil {
		t.Fatal(err)
	}
	types, last := map[string]bool{}, 0
	for _, s := range d.Sources {
		if s.ID <= last || s.Name == "" || strings.HasPrefix(s.Name, "source ") {
			t.Errorf("source %d %q after %d", s.ID, s.Name, last)
		}
		types[s.Type], last = true, s.ID
	}
	if d.Format != "STP1" || len(types) != 4 {
		t.Errorf("format %q, types %v", d.Format, types)
	}
}

// TestReadCountsAndExtractsEverySource checks simtap read on a recording with one record of each kind.
//
// REST calls, statuses and repeated bodies are counted, and --extract writes the answers and the files the recording carries.
//
// Parameters:
//   - t (*testing.T): the test handle; failures are reported on it.
func TestReadCountsAndExtractsEverySource(t *testing.T) {
	defer files.Reset()
	rest := func(body string) record.Record {
		return jsonRec(record.SrcRESTStandings, map[string]any{"path": "/rest/watch/standings", "status": 200, "ms": 4, "body": body})
	}
	rec := writeRecording(t, []record.Record{
		jsonRec(record.SrcStart, map[string]any{"simtap": "9.9", "platform": "test"}),
		rest("a"), rest("a"), rest("b"),
		jsonRec(record.SrcRESTExtra, map[string]any{"path": "/rest/x", "status": nil, "ms": 1}),
		jsonRec(record.SrcWSUI, map[string]any{"body": "{}"}),
		jsonRec(record.SrcStatus, map[string]any{"state": "live"}),
		jsonRec(record.SrcSDKFile, map[string]any{"name": "header.h"}),
		jsonRec(record.SrcResultsFile, map[string]any{"name": "race.xml", "b64": base64.StdEncoding.EncodeToString([]byte("<xml/>"))}),
	})
	dir := filepath.Join(t.TempDir(), "ex")
	code, out := capture(t, func() int { return cmdRead([]string{"--json", "--extract", dir, rec}) })
	var s Summary
	if err := json.Unmarshal([]byte(out), &s); code != 0 || err != nil {
		t.Fatalf("exit %d, %v:\n%s", code, err, out)
	}
	st := s.Rest["/rest/watch/standings"]
	if st == nil || st.Calls != 3 || st.Status["200"] != 3 || st.RepeatPct != 50 || st.MsP50 == nil || *st.MsP50 != 4 {
		t.Errorf("standings = %+v", st)
	}
	if x := s.Rest["/rest/x"]; x == nil || x.Status["null"] != 1 {
		t.Errorf("a call without an answer = %+v", x)
	}
	if s.WS != 1 || s.SDKFiles != 1 || len(s.Results) != 1 || len(s.Status) != 1 || len(s.Start) != 1 || len(s.Runs) != 1 || s.Runs[0] != "00000abc" {
		t.Errorf("summary = %+v", s)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "results", "race.xml")); string(b) != "<xml/>" {
		t.Errorf("race.xml = %q", b)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "10_rest_watch_standings.jsonl")); strings.Count(string(b), "\n") != 3 || !strings.Contains(string(b), `"t_s":2`) {
		t.Errorf("standings lines:\n%s", b)
	}
	if _, err := os.Stat(filepath.Join(dir, "sdk")); err == nil {
		t.Error("a file listed without content was written")
	}
	code, out = capture(t, func() int { return cmdRead([]string{rec}) })
	for _, want := range []string{"simtap 9.9", "(no frames)", "/rest/watch/standings", "50% same", "websocket messages: 1 · results files: 1 · header/plugin files: 1"} {
		if code != 0 || !strings.Contains(out, want) {
			t.Errorf("exit %d, no %q in:\n%s", code, want, out)
		}
	}
}

// TestExtractNeverLeavesItsFolder checks a recording with a hostile file name.
//
// A name with .. is refused with an error and nothing is written outside the folder.
//
// Parameters:
//   - t (*testing.T): the test handle; failures are reported on it.
func TestExtractNeverLeavesItsFolder(t *testing.T) {
	defer files.Reset()
	rec := writeRecording(t, []record.Record{jsonRec(record.SrcResultsFile,
		map[string]any{"name": "../../escape.txt", "b64": base64.StdEncoding.EncodeToString([]byte("x"))})})
	top := t.TempDir()
	code, out := capture(t, func() int { return cmdRead([]string{"--extract", filepath.Join(top, "a", "b"), rec}) })
	if code != 1 || !strings.Contains(out, "leaves the extract folder") {
		t.Errorf("exit %d:\n%s", code, out)
	}
	if _, err := os.Stat(filepath.Join(top, "escape.txt")); err == nil {
		t.Error("the file was written outside")
	}
}

// TestMeterCountsLossAndJitter checks the network numbers.
//
// A gap in the sequence is loss, another run starts from zero, and only memory sources count for jitter.
//
// Parameters:
//   - t (*testing.T): the test handle; failures are reported on it.
func TestMeterCountsLossAndJitter(t *testing.T) {
	m := newMeter()
	at := func(run, seq uint32, src uint8, monoMs, arriveMs int64) {
		m.record(&record.Record{RunID: run, Seq: seq, Source: src, MonoNs: uint64(monoMs * 1e6)}, arriveMs*1e6)
	}
	at(1, 1, record.SrcNative, 0, 100)
	at(1, 2, record.SrcNative, 20, 123)            // 3 ms late
	at(1, 5, record.SrcNative, 80, 183)            // 3 and 4 lost, on time
	at(2, 90, record.SrcNative, 0, 500)            // another run: no loss
	at(1, 1, record.SrcRESTStandings, 0, 0)        // REST: loss counts,
	at(1, 3, record.SrcRESTStandings, 1000, 9_000) // jitter does not
	if m.Records != 6 || m.Lost != 3 {
		t.Errorf("records %d, lost %d", m.Records, m.Lost)
	}
	if len(m.jitter) != 2 || m.jitter[0] != 3 || m.jitter[1] != 0 {
		t.Errorf("jitter = %v", m.jitter)
	}
}

// TestListenRecordsAndMeasures checks simtap listen with a sender on this PC.
//
// Records arrive whole (one of them in several datagrams), the sender's answers to pings give the round trip, a foreign datagram is counted as bad, and the recording can be read back.
//
// Parameters:
//   - t (*testing.T): the test handle; failures are reported on it.
func TestListenRecordsAndMeasures(t *testing.T) {
	defer files.Reset()
	free, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := free.LocalAddr().(*net.UDPAddr)
	free.Close()
	dir := filepath.Join(t.TempDir(), "rec")
	stop := make(chan struct{})
	sent := make(chan struct{})
	go func() {
		defer close(sent)
		c, err := net.DialUDP("udp4", nil, addr)
		if err != nil {
			return
		}
		defer c.Close()
		buf := make([]byte, 64)
		for seq := uint32(0); ; seq++ {
			select {
			case <-stop:
				return
			case <-time.After(50 * time.Millisecond):
			}
			r := record.Record{Source: record.SrcNative, RunID: 7, Seq: seq, MonoNs: uint64(time.Now().UnixNano()), Payload: make([]byte, 3000)}
			frags, _ := record.Fragments(&r)
			for _, f := range frags {
				c.Write(f)
			}
			c.Write([]byte("not SimTap"))
			c.SetReadDeadline(time.Now().Add(5 * time.Millisecond))
			if n, err := c.Read(buf); err == nil && n == record.PingSize && string(buf[:4]) == string(record.Ping) {
				copy(buf, record.Pong)
				c.Write(buf[:n])
			}
		}
	}()
	code, out := capture(t, func() int {
		return cmdListen([]string{"--bind", "127.0.0.1", "--port", fmt.Sprint(addr.Port), "--out", dir, "--seconds", "2"})
	})
	close(stop)
	<-sent
	if code != 0 || !strings.Contains(out, "(run 00000007)") {
		t.Fatalf("exit %d:\n%s", code, out)
	}
	b, _ := os.ReadFile(filepath.Join(dir, "summary.json"))
	var s struct {
		Records, Pongs int
		Bad            int      `json:"bad_datagrams"`
		RTT            *float64 `json:"rtt_ms_p50"`
	}
	if err := json.Unmarshal(b, &s); err != nil {
		t.Fatal(err)
	}
	if s.Records < 2 || s.Bad == 0 || s.Pongs == 0 || s.RTT == nil || *s.RTT < 0 {
		t.Errorf("summary = %s", b)
	}
	sum, err := summarize(filepath.Join(dir, "capture.simtap"), nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := sum.Shm["LMU_Data"]; got == nil || got.Frames != s.Records || got.RawMin != 3000 {
		t.Errorf("the recording holds %+v, the summary counts %d", got, s.Records)
	}
}
