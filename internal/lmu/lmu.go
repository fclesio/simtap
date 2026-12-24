// SPDX-License-Identifier: Apache-2.0

// Package lmu finds the Le Mans Ultimate install, its version, the official
// SDK header manifest (name, size and SHA-256 only: the header is never copied)
// and the plugin settings, and watches the race results the game writes.
// Everything here only reads the game's folders.
package lmu

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/fclesio/simtap/internal/files"
)

const (
	appID   = "2399420"
	Exe     = "Le Mans Ultimate.exe"
	maxFile = 4 << 20
)

var (
	gameSubdir   = filepath.Join("steamapps", "common", "Le Mans Ultimate")
	defaultSteam = []string{`C:\Program Files (x86)\Steam`, `C:\Program Files\Steam`}
	pathRE       = regexp.MustCompile(`"path"\s+"([^"]+)"`)
	buildRE      = regexp.MustCompile(`"buildid"\s+"(\d+)"`)
)

// LibraryPaths lists the Steam libraries in a libraryfolders.vdf file.
//
// Backslashes escaped in the file are unescaped.
//
// Parameters:
//   - vdf (string): the file's text.
//
// Returns:
//   - []string: the library folders, in file order.
func LibraryPaths(vdf string) []string {
	var out []string
	for _, m := range pathRE.FindAllStringSubmatch(vdf, -1) {
		out = append(out, strings.ReplaceAll(m[1], `\\`, `\`))
	}
	return out
}

// isDir reports whether a path is an existing folder.
//
// A missing path or a file counts as false.
//
// Parameters:
//   - p (string): the path.
//
// Returns:
//   - bool: true for an existing folder.
func isDir(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.IsDir()
}

// FindDir finds the Le Mans Ultimate folder.
//
// An explicit folder wins when it exists. Otherwise it looks in every Steam
// library: the Steam path from the registry, the default Steam folders and the
// libraries they list.
//
// Parameters:
//   - explicit (string): the --lmu-dir option, or "".
//
// Returns:
//   - string: the game folder, or "" when not found.
//
// Side effects: reads the registry and Steam's files.
//
// Example:
//
//	if dir := lmu.FindDir(""); dir != "" {
//		fmt.Println(lmu.Version(dir))
//	}
func FindDir(explicit string) string {
	if explicit != "" {
		if isDir(explicit) {
			return explicit
		}
		return ""
	}
	steams := append([]string{}, defaultSteam...)
	if reg := steamFromRegistry(); reg != "" {
		steams = append([]string{reg}, steams...)
	}
	var libs []string
	for _, s := range steams {
		libs = append(libs, s)
		if b, err := os.ReadFile(filepath.Join(s, "steamapps", "libraryfolders.vdf")); err == nil {
			libs = append(libs, LibraryPaths(string(b))...)
		}
	}
	for _, l := range libs {
		if g := filepath.Join(l, gameSubdir); isDir(g) {
			return g
		}
	}
	return ""
}

// Version is the installed version of the game.
//
// The Steam build from appmanifest_2399420.acf (it changes at every patch) and
// the exe's file version; what cannot be read is left out.
//
// Parameters:
//   - dir (string): the game folder, or "".
//
// Returns:
//   - map[string]string: "steam_build" and "exe_version" when known; empty for "".
func Version(dir string) map[string]string {
	out := map[string]string{}
	if dir == "" {
		return out
	}
	acf := filepath.Join(filepath.Dir(filepath.Dir(dir)), "appmanifest_"+appID+".acf")
	if b, err := os.ReadFile(acf); err == nil {
		if m := buildRE.FindStringSubmatch(string(b)); m != nil {
			out["steam_build"] = m[1]
		}
	}
	if v := exeVersion(filepath.Join(dir, Exe)); v != "" {
		out["exe_version"] = v
	}
	return out
}

// File is one SDK or plugin file.
type File struct {
	Name string
	Data []byte
}

// SDKFiles reads the official SDK header files and the plugin settings.
//
// The header (Support/SharedMemoryInterface) is read only to list its name, size
// and SHA-256; the two CustomPluginVariables.JSON files are kept whole. Files over
// 4 MB are skipped.
//
// Parameters:
//   - dir (string): the game folder.
//
// Returns:
//   - []File: the files, header first, sorted.
func SDKFiles(dir string) []File {
	var out []File
	sdk := filepath.Join(dir, "Support", "SharedMemoryInterface")
	var names []string
	filepath.WalkDir(sdk, func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			names = append(names, p)
		}
		return nil
	})
	sort.Strings(names)
	for _, p := range names {
		rel, _ := filepath.Rel(sdk, p)
		add(&out, p, "SharedMemoryInterface/"+filepath.ToSlash(rel))
	}
	for _, rel := range []string{"Plugins/CustomPluginVariables.JSON", "UserData/player/CustomPluginVariables.JSON"} {
		add(&out, filepath.Join(dir, filepath.FromSlash(rel)), rel)
	}
	return out
}

// add reads one file into the list if it is a regular file under the size cap.
//
// Unreadable or missing files are skipped silently.
//
// Parameters:
//   - out (*[]File): the list to add to.
//   - path (string): the file on disk.
//   - name (string): the name to record.
//
// Side effects: appends to out.
func add(out *[]File, path, name string) {
	st, err := os.Stat(path)
	if err != nil || !st.Mode().IsRegular() || st.Size() > maxFile {
		return
	}
	if b, err := os.ReadFile(path); err == nil {
		*out = append(*out, File{name, b})
	}
}

// KeepsContent tells whether a file goes whole into a recording.
//
// Only the user's plugin settings do. The game's header must not be redistributed,
// so only its manifest is recorded.
//
// Parameters:
//   - name (string): the recorded name.
//
// Returns:
//   - bool: true for the plugin settings, false for the header.
func KeepsContent(name string) bool { return !strings.HasPrefix(name, "SharedMemoryInterface/") }

// SDKRecord is one SDK_FILE record.
type SDKRecord struct {
	Name   string `json:"name"`
	Size   int    `json:"size"`
	SHA256 string `json:"sha256"`
	B64    string `json:"b64,omitempty"`
}

// Records makes the SDK_FILE records of the files.
//
// Each has the name, size and SHA-256; the content (base64) only when KeepsContent.
//
// Parameters:
//   - fs ([]File): the files.
//
// Returns:
//   - []SDKRecord: one record per file.
func Records(fs []File) []SDKRecord {
	out := make([]SDKRecord, 0, len(fs))
	for _, f := range fs {
		sum := sha256.Sum256(f.Data)
		r := SDKRecord{Name: f.Name, Size: len(f.Data), SHA256: hex.EncodeToString(sum[:])}
		if KeepsContent(f.Name) {
			r.B64 = base64.StdEncoding.EncodeToString(f.Data)
		}
		out = append(out, r)
	}
	return out
}

// Save writes the manifest and the settings next to the recording.
//
// sdk/manifest.json lists every file without content; the plugin settings are
// copied whole under sdk/.
//
// Parameters:
//   - fs ([]File): the files.
//   - dest (string): the recording folder.
//
// Returns:
//   - error: an error if a file cannot be written, otherwise nil.
//
// Side effects: writes inside the recording folder only.
func Save(fs []File, dest string) error {
	d := filepath.Join(dest, "sdk")
	if err := files.MkdirAll(d); err != nil {
		return err
	}
	man := Records(fs)
	for i := range man {
		man[i].B64 = ""
	}
	b, _ := json.MarshalIndent(man, "", " ")
	if err := files.WriteFile(filepath.Join(d, "manifest.json"), append(b, '\n')); err != nil {
		return err
	}
	for _, f := range fs {
		if !KeepsContent(f.Name) {
			continue
		}
		p := filepath.Join(d, filepath.FromSlash(f.Name))
		if err := files.MkdirAll(filepath.Dir(p)); err != nil {
			return err
		}
		if err := files.WriteFile(p, f.Data); err != nil {
			return err
		}
	}
	return nil
}
