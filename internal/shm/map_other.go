// SPDX-License-Identifier: Apache-2.0

//go:build !windows

package shm

import "errors"

// OpenWindows cannot open the games' maps outside Windows.
//
// Use the fake game (--fake) to run elsewhere.
//
// Parameters:
//   - (string): ignored.
//
// Returns:
//   - Mapping: always nil.
//   - error: always an error that says the maps exist only on Windows.
func OpenWindows(string) (Mapping, error) {
	return nil, errors.New("the games' shared memory exists only on Windows")
}
