// SPDX-License-Identifier: Apache-2.0

package lmu

import (
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/fclesio/simtap/internal/files"
)

// put writes a file for a test, with its folders.
//
// It stands in for the game, so it writes directly, not through the files package.
//
// Parameters:
//   - t (*testing.T): the test handle; it fails when the file cannot be written.
//   - path (string): the file.
//   - data (string): its content.
//
// Side effects: writes to disk, inside the test's temporary folder.
func put(t *testing.T, path, data string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
}

// TestLibraryPaths checks that Steam's libraries are read in order and unescaped.
//
// Steam writes Windows paths with doubled backslashes.
//
// Parameters:
//   - t (*testing.T): the test handle; failures are reported on it.
func TestLibraryPaths(t *testing.T) {
	vdf := `"libraryfolders"
{
	"0" { "path"		"C:\\Program Files (x86)\\Steam" "label" "" }
	"1" { "path"		"D:\\Games" }
}`
	want := []string{`C:\Program Files (x86)\Steam`, `D:\Games`}
	if got := LibraryPaths(vdf); !reflect.DeepEqual(got, want) {
		t.Fatalf("got %q, want %q", got, want)
	}
	if got := LibraryPaths("not a vdf"); got != nil {
		t.Fatalf("got %q from a file without libraries", got)
	}
}

// TestFindDir checks where the game folder is looked for.
//
// An explicit folder wins or gives nothing; without one, the game is found in a
// second Steam library listed in libraryfolders.vdf.
//
// Parameters:
//   - t (*testing.T): the test handle; failures are reported on it.
func TestFindDir(t *testing.T) {
	d := t.TempDir()
	if got := FindDir(d); got != d {
		t.Fatalf("explicit folder: got %q", got)
	}
	if got := FindDir(filepath.Join(d, "missing")); got != "" {
		t.Fatalf("a missing explicit folder gave %q", got)
	}
	if steamFromRegistry() != "" {
		t.Skip("this PC has Steam: its libraries come first")
	}
	steam, lib := filepath.Join(d, "steam"), filepath.Join(d, "lib")
	old := defaultSteam
	defaultSteam = []string{steam}
	defer func() { defaultSteam = old }()
	put(t, filepath.Join(steam, "steamapps", "libraryfolders.vdf"),
		`"path" "`+strings.ReplaceAll(lib, `\`, `\\`)+`"`)
	if got := FindDir(""); got != "" {
		t.Fatalf("found %q before the game was installed", got)
	}
	game := filepath.Join(lib, gameSubdir)
	put(t, filepath.Join(game, Exe), "")
	if got := FindDir(""); got != game {
		t.Fatalf("got %q, want %q", got, game)
	}
}

// TestVersion checks that the Steam build is read and unknown values are left out.
//
// Absent is not zero (principle 5): no manifest means no key.
//
// Parameters:
//   - t (*testing.T): the test handle; failures are reported on it.
func TestVersion(t *testing.T) {
	if v := Version(""); len(v) != 0 {
		t.Fatalf("no folder gave %v", v)
	}
	lib := t.TempDir()
	game := filepath.Join(lib, gameSubdir)
	if v := Version(game); len(v) != 0 {
		t.Fatalf("no manifest gave %v", v)
	}
	put(t, filepath.Join(lib, "steamapps", "appmanifest_"+appID+".acf"), `"buildid"		"1234567"`)
	if v := Version(game); v["steam_build"] != "1234567" {
		t.Fatalf("got %v", v)
	}
}

// TestSDKKeepsOnlySettings checks that the game's header never leaves the PC.
//
// The header goes as name, size and SHA-256 only, both in the records and in the
// saved folder; the plugin settings go whole; a file over the cap is skipped.
//
// Parameters:
//   - t (*testing.T): the test handle; failures are reported on it.
func TestSDKKeepsOnlySettings(t *testing.T) {
	game := t.TempDir()
	sdk := filepath.Join(game, "Support", "SharedMemoryInterface")
	put(t, filepath.Join(sdk, "header.hpp"), "abc")
	put(t, filepath.Join(sdk, "big.bin"), strings.Repeat("x", maxFile+1))
	put(t, filepath.Join(game, "Plugins", "CustomPluginVariables.JSON"), "{}")

	fs := SDKFiles(game)
	recs := Records(fs)
	if len(recs) != 2 {
		t.Fatalf("got %d records, want the header and the settings: %+v", len(recs), recs)
	}
	head, set := recs[0], recs[1]
	const sumABC = "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad"
	if head.Name != "SharedMemoryInterface/header.hpp" || head.Size != 3 || head.SHA256 != sumABC || head.B64 != "" {
		t.Fatalf("header record: %+v", head)
	}
	if set.Name != "Plugins/CustomPluginVariables.JSON" || set.B64 != base64.StdEncoding.EncodeToString([]byte("{}")) {
		t.Fatalf("settings record: %+v", set)
	}

	files.Reset()
	defer files.Reset()
	dest := t.TempDir()
	files.Allow(dest)
	if err := Save(fs, dest); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(dest, "sdk", "manifest.json"))
	if err != nil {
		t.Fatal(err)
	}
	var man []SDKRecord
	if err := json.Unmarshal(b, &man); err != nil || len(man) != 2 || man[1].B64 != "" {
		t.Fatalf("manifest: %v %+v", err, man)
	}
	if b, _ := os.ReadFile(filepath.Join(dest, "sdk", "Plugins", "CustomPluginVariables.JSON")); string(b) != "{}" {
		t.Fatalf("saved settings: %q", b)
	}
	if _, err := os.Stat(filepath.Join(dest, "sdk", "SharedMemoryInterface")); !os.IsNotExist(err) {
		t.Fatalf("the game's header was copied: %v", err)
	}
}
