// SPDX-License-Identifier: Apache-2.0

//go:build !windows

package lmu

// exeVersion knows no version outside Windows.
//
// The version resource is a Windows feature.
//
// Parameters:
//   - (string): ignored.
//
// Returns:
//   - string: always "".
func exeVersion(string) string { return "" }

// steamFromRegistry finds no registry outside Windows.
//
// The registry is a Windows feature; the default Steam folders are still searched.
//
// Returns:
//   - string: always "".
func steamFromRegistry() string { return "" }
