// SPDX-License-Identifier: Apache-2.0

//go:build !windows

package ui

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"

	"github.com/fclesio/simtap/internal/files"
)

// isTerminal reports whether standard output is a terminal.
//
// Without a terminal each change of the status block prints a new line.
//
// Returns:
//   - bool: true for a character device.
func isTerminal() bool {
	st, err := os.Stdout.Stat()
	return err == nil && st.Mode()&os.ModeCharDevice != 0
}

// ErrAlreadyRunning is another SimTap on this PC.
var ErrAlreadyRunning = errors.New("already running")

// SingleInstance makes sure only one SimTap runs on this computer.
//
// It holds an exclusive lock on a file in the data folder; the system releases
// it if the process dies. It never touches the other SimTap.
//
// Parameters:
//   - name (string): the lock's name ("collect").
//
// Returns:
//   - func(): releases the lock.
//   - error: ErrAlreadyRunning when another SimTap holds it, or a system error, otherwise nil.
func SingleInstance(name string) (func(), error) {
	dir := DataDir()
	if err := files.MkdirAll(dir); err != nil {
		return nil, err
	}
	f, err := files.OpenLock(filepath.Join(dir, name+".lock"))
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		return nil, ErrAlreadyRunning
	}
	return func() { f.Close() }, nil
}

// LowerPriority does nothing outside Windows.
//
// The game runs on Windows; elsewhere priority is left alone.
//
// Returns:
//   - bool: always false.
func LowerPriority() bool { return false }
