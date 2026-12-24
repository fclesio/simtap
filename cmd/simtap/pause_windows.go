// SPDX-License-Identifier: Apache-2.0

//go:build windows

package main

import (
	"bufio"
	"fmt"
	"os"
	"syscall"
	"unsafe"
)

var procGetConsoleProcessList = syscall.NewLazyDLL("kernel32.dll").NewProc("GetConsoleProcessList")

// ownWindow reports whether the console window belongs to SimTap alone.
//
// When the console has a single process, Windows opened it for SimTap (a
// double-click) and closes it as soon as SimTap ends.
//
// Returns:
//   - bool: true when SimTap is the only process attached to the console.
func ownWindow() bool {
	var ids [4]uint32
	n, _, _ := procGetConsoleProcessList.Call(uintptr(unsafe.Pointer(&ids[0])), 4)
	return n == 1
}

// pauseIfOwnWindow keeps a double-clicked window open until Enter.
//
// Without it the last lines (an error, the saved recording) would vanish with
// the window. In a terminal started by the user it does nothing.
//
// Side effects: prints a line and reads standard input.
func pauseIfOwnWindow() {
	if !ownWindow() {
		return
	}
	fmt.Print("\nPress Enter to close this window.")
	bufio.NewReader(os.Stdin).ReadString('\n')
}
