// SPDX-License-Identifier: Apache-2.0

// Package files is the only door to writing on disk. SimTap writes only inside
// its own folders (the data folder and the recording folder); every create,
// rename, removal and new folder goes through here and is refused anywhere
// else. It never writes to the game (TRUST.md, principle 1).
package files

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

var (
	mu      sync.Mutex
	roots   []string
	writes  []string
	logging bool
)

// ErrOutside is a write outside SimTap's folders.
var ErrOutside = errors.New("outside SimTap's folders")

// Allow adds a folder SimTap may write in.
//
// Subfolders are allowed too. Adding the same folder twice does nothing.
//
// Parameters:
//   - dir (string): the folder (relative paths are made absolute).
//
// Side effects: changes the package's list of allowed folders.
func Allow(dir string) {
	a, err := filepath.Abs(dir)
	if err != nil {
		return
	}
	mu.Lock()
	defer mu.Unlock()
	for _, r := range roots {
		if r == a {
			return
		}
	}
	roots = append(roots, filepath.Clean(a))
}

// Reset forgets every allowed folder.
//
// Used by tests to start clean.
//
// Side effects: empties the list of allowed folders.
func Reset() {
	mu.Lock()
	roots = nil
	mu.Unlock()
}

// Record starts logging every write (tests).
//
// The log is cleared; Writes returns it.
//
// Side effects: turns the write log on.
func Record() {
	mu.Lock()
	logging, writes = true, nil
	mu.Unlock()
}

// Writes stops logging and returns every path written.
//
// Paths refused by the gate are listed too, so a test sees every attempt.
//
// Returns:
//   - []string: the absolute paths, in order.
func Writes() []string {
	mu.Lock()
	defer mu.Unlock()
	logging = false
	return append([]string(nil), writes...)
}

// check decides whether a path may be written.
//
// The path is made absolute and clean (".." cannot escape) and must be an allowed
// folder or inside one. Every check is logged while Record is on.
//
// Parameters:
//   - path (string): the path to write.
//
// Returns:
//   - string: the absolute, clean path.
//   - error: ErrOutside when the path is outside SimTap's folders, otherwise nil.
func check(path string) (string, error) {
	a, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	a = filepath.Clean(a)
	mu.Lock()
	defer mu.Unlock()
	if logging {
		writes = append(writes, a)
	}
	for _, r := range roots {
		if a == r || strings.HasPrefix(a, r+string(filepath.Separator)) {
			return a, nil
		}
	}
	return "", fmt.Errorf("%s: %w", path, ErrOutside)
}

// Inside reports whether a path is inside an allowed folder.
//
// It does not count as a write in the log.
//
// Parameters:
//   - path (string): the path.
//
// Returns:
//   - bool: true when SimTap may write there.
func Inside(path string) bool {
	mu.Lock()
	l := logging
	logging = false
	mu.Unlock()
	_, err := check(path)
	mu.Lock()
	logging = l
	mu.Unlock()
	return err == nil
}

// MkdirAll creates a folder and its parents inside SimTap's folders.
//
// Every folder on the path must be inside an allowed folder; existing folders are fine.
//
// Parameters:
//   - dir (string): the folder.
//
// Returns:
//   - error: ErrOutside, or an error from the system, otherwise nil.
//
// Side effects: creates folders on disk.
func MkdirAll(dir string) error {
	a, err := check(dir)
	if err != nil {
		return err
	}
	return os.MkdirAll(a, 0o755)
}

// Create creates or truncates a file inside SimTap's folders.
//
// The path is checked by the gate before the system is asked; a path outside is refused and nothing is created.
//
// Parameters:
//   - path (string): the file.
//
// Returns:
//   - *os.File: the file, open for writing.
//   - error: ErrOutside, or an error from the system, otherwise nil.
//
// Side effects: creates the file.
//
// Example:
//
//	f, err := files.Create(filepath.Join(dir, "capture.simtap"))
func Create(path string) (*os.File, error) {
	a, err := check(path)
	if err != nil {
		return nil, err
	}
	return os.Create(a)
}

// Append opens a file for appending, creating it if needed (logs).
//
// Used for the log file, which grows during a run and must never be truncated.
//
// Parameters:
//   - path (string): the file.
//
// Returns:
//   - *os.File: the file, open for appending.
//   - error: ErrOutside, or an error from the system, otherwise nil.
//
// Side effects: may create the file.
func Append(path string) (*os.File, error) {
	a, err := check(path)
	if err != nil {
		return nil, err
	}
	return os.OpenFile(a, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
}

// OpenLock opens a lock file for reading and writing without truncating it.
//
// Used for the single-instance lock outside Windows: the file only exists to hold the lock.
//
// Parameters:
//   - path (string): the lock file.
//
// Returns:
//   - *os.File: the open file.
//   - error: ErrOutside, or an error from the system, otherwise nil.
//
// Side effects: may create the file.
func OpenLock(path string) (*os.File, error) {
	a, err := check(path)
	if err != nil {
		return nil, err
	}
	return os.OpenFile(a, os.O_CREATE|os.O_RDWR, 0o644)
}

// WriteFile writes a whole file inside SimTap's folders.
//
// The path is checked by the gate before anything is written.
//
// Parameters:
//   - path (string): the file.
//   - data ([]byte): its content.
//
// Returns:
//   - error: ErrOutside, or an error from the system, otherwise nil.
//
// Side effects: creates or replaces the file.
func WriteFile(path string, data []byte) error {
	a, err := check(path)
	if err != nil {
		return err
	}
	return os.WriteFile(a, data, 0o644)
}

// WriteAtomic writes a file through a temporary file and a rename.
//
// A reader never sees a half-written file.
//
// Parameters:
//   - path (string): the file.
//   - data ([]byte): its content.
//
// Returns:
//   - error: ErrOutside, or an error from the system, otherwise nil.
//
// Side effects: writes path+".tmp", then renames it to path.
func WriteAtomic(path string, data []byte) error {
	tmp := path + ".tmp"
	if err := WriteFile(tmp, data); err != nil {
		return err
	}
	return Rename(tmp, path)
}

// Rename renames a file or folder; both names must be inside SimTap's folders.
//
// Both names are checked, so nothing can be moved out of, or into, a folder that is not SimTap's.
//
// Parameters:
//   - from (string): the current path.
//   - to (string): the new path.
//
// Returns:
//   - error: ErrOutside, or an error from the system, otherwise nil.
//
// Side effects: renames on disk.
func Rename(from, to string) error {
	a, err := check(from)
	if err != nil {
		return err
	}
	b, err := check(to)
	if err != nil {
		return err
	}
	return os.Rename(a, b)
}

// Remove removes one file (or empty folder) inside SimTap's folders.
//
// Used to prune old logs and to clean run.json; it never removes a folder with content.
//
// Parameters:
//   - path (string): the path.
//
// Returns:
//   - error: ErrOutside, or an error from the system, otherwise nil.
//
// Side effects: deletes the file.
func Remove(path string) error {
	a, err := check(path)
	if err != nil {
		return err
	}
	return os.Remove(a)
}
