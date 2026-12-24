// SPDX-License-Identifier: Apache-2.0

//go:build windows

package ui

import (
	"errors"
	"os"
	"syscall"
	"unsafe"
)

var (
	kernel32             = syscall.NewLazyDLL("kernel32.dll")
	procSetConsoleMode   = kernel32.NewProc("SetConsoleMode")
	procCreateMutex      = kernel32.NewProc("CreateMutexW")
	procSetPriorityClass = kernel32.NewProc("SetPriorityClass")
	procGetCurrentProc   = kernel32.NewProc("GetCurrentProcess")
)

const (
	enableVT            = 0x0004
	errorAlreadyExists  = 183
	belowNormalPriority = 0x4000
)

// isTerminal reports a console and turns on ANSI sequences (Windows 10+).
//
// Without ANSI the status block cannot be redrawn in place.
//
// Returns:
//   - bool: true when standard output is a console that accepts ANSI.
//
// Side effects: changes the console mode of this window.
func isTerminal() bool {
	h := syscall.Handle(os.Stdout.Fd())
	var mode uint32
	if syscall.GetConsoleMode(h, &mode) != nil {
		return false
	}
	r, _, _ := procSetConsoleMode.Call(uintptr(h), uintptr(mode|enableVT))
	return r != 0
}

// ErrAlreadyRunning is another SimTap on this PC.
var ErrAlreadyRunning = errors.New("already running")

// SingleInstance makes sure only one SimTap runs on this PC.
//
// It holds a named mutex while SimTap runs; Windows releases it if the process
// dies. It never touches the other SimTap.
//
// Parameters:
//   - name (string): the lock's name ("collect").
//
// Returns:
//   - func(): releases the lock.
//   - error: ErrAlreadyRunning when another SimTap holds it, or a system error, otherwise nil.
//
// Example:
//
//	release, err := ui.SingleInstance("collect")
//	if err != nil {
//		return
//	}
//	defer release()
func SingleInstance(name string) (func(), error) {
	n, _ := syscall.UTF16PtrFromString(`Local\SimTap-` + name)
	h, _, err := procCreateMutex.Call(0, 0, uintptr(unsafe.Pointer(n)))
	if h == 0 {
		return nil, err
	}
	if e, ok := err.(syscall.Errno); ok && e == errorAlreadyExists {
		syscall.CloseHandle(syscall.Handle(h))
		return nil, ErrAlreadyRunning
	}
	return func() { syscall.CloseHandle(syscall.Handle(h)) }, nil
}

// LowerPriority puts SimTap below normal priority.
//
// The game wins whenever they compete for the CPU. Only SimTap's own process is changed.
//
// Returns:
//   - bool: true when the priority changed.
//
// Side effects: changes this process's priority class.
func LowerPriority() bool {
	p, _, _ := procGetCurrentProc.Call()
	r, _, _ := procSetPriorityClass.Call(p, belowNormalPriority)
	return r != 0
}
