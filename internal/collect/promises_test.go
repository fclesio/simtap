// SPDX-License-Identifier: Apache-2.0

package collect

// The promises of TRUST.md, as tests. A fake collection runs with every network
// action and every disk write logged by the only two doors SimTap has
// (netscope and files); a scan of the source makes sure nothing goes around them.

import (
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/fclesio/simtap/internal/files"
	"github.com/fclesio/simtap/internal/netscope"
	"github.com/fclesio/simtap/internal/record"
)

// fakeRun records 3 s with the fake game while logging the network and the disk.
//
// The REST and websocket point at a closed local port, so they still try, on this PC.
//
// Parameters:
//   - t (*testing.T): the test handle.
//   - receiver (string): a pinned receiver, or "" for discovery.
//
// Returns:
//   - string: the data folder used.
//   - []netscope.Event: every network action seen.
//   - []string: every path written.
//
// Side effects: records in a temporary folder and sends on the local network.
func fakeRun(t *testing.T, receiver string) (string, []netscope.Event, []string) {
	t.Helper()
	data := t.TempDir()
	t.Setenv("SIMTAP_DATA", data)
	files.Reset()
	netscope.Record()
	files.Record()
	o := Defaults("test")
	o.Fake, o.Seconds, o.Receiver = true, 3, receiver
	o.RestURL = "http://127.0.0.1:1" // nothing answers: the REST and websocket still try, locally
	o.WSURL = "ws://127.0.0.1:1/websocket/ui"
	o.Args = []string{"--fake"}
	if rc := Run(o); rc != 0 {
		t.Fatalf("exit %d", rc)
	}
	return data, netscope.Events(), files.Writes()
}

// checkLocal fails the test for any network action outside this PC and the local network.
//
// It also fails when no datagram was sent at all, so an empty log cannot pass.
//
// Parameters:
//   - t (*testing.T): the test handle.
//   - events ([]netscope.Event): the network log.
func checkLocal(t *testing.T, events []netscope.Event) {
	t.Helper()
	sends := 0
	for _, e := range events {
		host := e.Dest
		if h, _, err := splitHostPort(e.Dest); err == nil {
			host = h
		}
		switch e.Kind {
		case "listen":
			continue
		case "lookup":
			if host != "localhost" && !netscope.IsLocalIP(host) {
				t.Errorf("a name lookup outside: %s", e.Dest)
			}
		case "send":
			sends++
			fallthrough
		default:
			if !netscope.IsLocalIP(host) {
				t.Errorf("SimTap reached outside this PC and the local network: %s %s", e.Kind, e.Dest)
			}
		}
	}
	if sends == 0 {
		t.Error("the test saw no traffic at all")
	}
}

// checkWrites fails the test for any write outside the data folder.
//
// It also fails when nothing was written, so an empty log cannot pass.
//
// Parameters:
//   - t (*testing.T): the test handle.
//   - data (string): the data folder.
//   - writes ([]string): the write log.
func checkWrites(t *testing.T, data string, writes []string) {
	t.Helper()
	root, _ := filepath.EvalSymlinks(data)
	inside := func(p, r string) bool { return p == r || strings.HasPrefix(p, r+string(filepath.Separator)) }
	for _, w := range writes {
		if !inside(w, data) && !inside(w, root) {
			t.Errorf("written outside the data folder: %s", w)
		}
	}
	if len(writes) == 0 {
		t.Error("the test saw no writes at all")
	}
}

// TestNoInternetWithDiscovery checks the promises with discovery on.
//
// No network action leaves this PC and the local network, nothing is written outside the data folder, and the recording is named after its game and holds records.
//
// Parameters:
//   - t (*testing.T): the test handle; failures are reported on it.
func TestNoInternetWithDiscovery(t *testing.T) {
	data, events, writes := fakeRun(t, "")
	checkLocal(t, events)
	checkWrites(t, data, writes)
	// both fake games run; the folder takes the name of the one with more frames, never rec_
	recs, _ := filepath.Glob(filepath.Join(data, "recordings", "*_*", FileName))
	if len(recs) == 1 && strings.HasPrefix(filepath.Base(filepath.Dir(recs[0])), "rec_") {
		recs = nil
	}
	if len(recs) != 1 {
		all, _ := filepath.Glob(filepath.Join(data, "*", "*"))
		t.Fatalf("recording not named after the game: %v (found %v)", recs, all)
	}
	n := 0
	if err := record.ReadFile(recs[0], func(r *record.Record) error { n++; return nil }); err != nil || n < 100 {
		t.Fatalf("%d records, %v", n, err)
	}
}

// TestNoInternetWithPinnedReceiver checks the network promise with a pinned receiver.
//
// With --receiver the broadcast is off; every action must still stay local.
//
// Parameters:
//   - t (*testing.T): the test handle; failures are reported on it.
func TestNoInternetWithPinnedReceiver(t *testing.T) {
	_, events, _ := fakeRun(t, "127.0.0.1:59999")
	checkLocal(t, events)
}

// TestRemoteGameAPIRefused checks that a remote game API is refused.
//
// The game's REST is always on this PC; another host must stop the run with code 2.
//
// Parameters:
//   - t (*testing.T): the test handle; failures are reported on it.
func TestRemoteGameAPIRefused(t *testing.T) {
	o := Defaults("test")
	o.Fake, o.Seconds, o.RestURL = true, 1, "http://203.0.113.9:6397"
	if Run(o) != 2 {
		t.Fatal("a remote REST was accepted")
	}
}

// TestNameByGame checks that a recording without game data keeps its rec_ name.
//
// Only a game that sent data may rename the folder.
//
// Parameters:
//   - t (*testing.T): the test handle; failures are reported on it.
func TestNameByGame(t *testing.T) {
	d := t.TempDir()
	files.Reset()
	files.Allow(d)
	rec := filepath.Join(d, "rec_20261207-120000")
	files.MkdirAll(rec)
	if got := nameByGame(rec, nil); got != rec {
		t.Fatal("no game data: the folder stays rec_")
	}
}

// ---- the source scan: nothing goes around the doors, nothing forbidden is called ----

// sourceFiles reads every non-test Go file of the repository.
//
// It walks the repository from the package folder and skips test files, so the scan reads only what ships.
//
// Parameters:
//   - t (*testing.T): the test handle; it fails when too few files are found.
//
// Returns:
//   - map[string]string: file path to content.
func sourceFiles(t *testing.T) map[string]string {
	t.Helper()
	root := filepath.Join("..", "..")
	out := map[string]string{}
	filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() && strings.HasSuffix(p, ".go") && !strings.HasSuffix(p, "_test.go") {
			b, _ := os.ReadFile(p)
			out[filepath.ToSlash(p)] = string(b)
		}
		return nil
	})
	if len(out) < 20 {
		t.Fatalf("only %d source files found", len(out))
	}
	return out
}

// TestSourceScan scans the source for calls SimTap must never make.
//
// Nothing that opens or changes another process, writes shared memory, runs another program or sends an HTTP method other than GET; no network outside netscope and no disk write outside files.
//
// Parameters:
//   - t (*testing.T): the test handle; failures are reported on it.
func TestSourceScan(t *testing.T) {
	everywhere := map[string]string{
		`OpenProcess`:         "never open the game's process",
		`WriteProcessMemory`:  "never write to another process",
		`CreateRemoteThread`:  "never run code in another process",
		`TerminateProcess`:    "never kill another program",
		`FILE_MAP_WRITE`:      "shared memory is read-only",
		`FILE_MAP_ALL_ACCESS`: "shared memory is read-only",
		`fileMapWrite`:        "shared memory is read-only",
		`"os/exec"`:           "SimTap runs no other program",
		`MethodPost|MethodPut|MethodDelete|MethodPatch|"POST"|"PUT"|"DELETE"`: "only GET to the game's API",
		`http\.Post|http\.Get\(|http\.Head\(`:                                 "HTTP only through netscope.LoopbackHTTP",
	}
	outsideNet := `net\.Dial|net\.Listen|net\.ListenUDP|net\.DialTimeout|net\.DialUDP|net\.ListenPacket|DialContext`
	outsideFiles := `os\.Create\(|os\.WriteFile|os\.OpenFile|os\.Mkdir|os\.Rename|os\.Remove|os\.Chmod|os\.Truncate|os\.Symlink|os\.Link\(`
	for path, src := range sourceFiles(t) {
		code := stripComments(src)
		for pat, why := range everywhere {
			if regexp.MustCompile(pat).MatchString(code) {
				t.Errorf("%s: %s (%s)", path, pat, why)
			}
		}
		if !strings.Contains(path, "internal/netscope/") && regexp.MustCompile(outsideNet).MatchString(code) {
			t.Errorf("%s opens the network without netscope", path)
		}
		if !strings.Contains(path, "internal/files/") && regexp.MustCompile(outsideFiles).MatchString(code) {
			t.Errorf("%s writes to disk without files", path)
		}
	}
}

// stripComments removes line comments, so the scan reads code only.
//
// A "//" inside a string on the same line is kept.
//
// Parameters:
//   - src (string): Go source.
//
// Returns:
//   - string: the source without line comments.
func stripComments(src string) string {
	var b bytes.Buffer
	for _, l := range strings.Split(src, "\n") {
		if i := strings.Index(l, "//"); i >= 0 && !strings.Contains(l[:i], `"`) {
			l = l[:i]
		}
		b.WriteString(l + "\n")
	}
	return b.String()
}

// splitHostPort splits "host:port" (or "[ipv6]:port") at the last colon.
//
// IPv6 addresses keep their brackets off; events without a port are reported as invalid.
//
// Parameters:
//   - s (string): the address.
//
// Returns:
//   - string: the host, without brackets.
//   - string: the port.
//   - error: os.ErrInvalid when there is no colon, otherwise nil.
func splitHostPort(s string) (string, string, error) {
	i := strings.LastIndex(s, ":")
	if i < 0 {
		return s, "", os.ErrInvalid
	}
	return strings.Trim(s[:i], "[]"), s[i+1:], nil
}

var _ = time.Second
