// SPDX-License-Identifier: Apache-2.0

//go:build !windows

package games

// ProcessNames lists nothing outside Windows.
//
// The games run on Windows; elsewhere there is nothing to look for.
//
// Returns:
//   - map[string]bool: an empty set.
func ProcessNames() map[string]bool { return map[string]bool{} }
