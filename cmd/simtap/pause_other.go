// SPDX-License-Identifier: Apache-2.0

//go:build !windows

package main

// pauseIfOwnWindow does nothing outside Windows.
//
// Terminals on other systems stay open after a program ends, so there is
// nothing to keep open.
func pauseIfOwnWindow() {}
