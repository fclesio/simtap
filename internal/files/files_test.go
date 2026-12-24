// SPDX-License-Identifier: Apache-2.0

package files

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// TestWritesOnlyInsideAllowedFolders checks the disk gate.
//
// Writes inside an allowed folder work; every write, rename, removal or new folder outside it is refused, ".." included.
//
// Parameters:
//   - t (*testing.T): the test handle; failures are reported on it.
func TestWritesOnlyInsideAllowedFolders(t *testing.T) {
	Reset()
	defer Reset()
	in, out := t.TempDir(), t.TempDir()
	Allow(in)
	if err := WriteFile(filepath.Join(in, "a.txt"), []byte("x")); err != nil {
		t.Fatal(err)
	}
	if err := MkdirAll(filepath.Join(in, "sub", "deep")); err != nil {
		t.Fatal(err)
	}
	for _, err := range []error{
		WriteFile(filepath.Join(out, "b.txt"), nil),
		MkdirAll(filepath.Join(out, "x")),
		Rename(filepath.Join(in, "a.txt"), filepath.Join(out, "a.txt")),
		Remove(filepath.Join(out, "anything")),
		WriteFile(filepath.Join(in, "..", "escape.txt"), nil),
	} {
		if !errors.Is(err, ErrOutside) {
			t.Fatalf("a write outside was not refused: %v", err)
		}
	}
	if _, err := os.Stat(filepath.Join(out, "b.txt")); err == nil {
		t.Fatal("the file outside exists")
	}
}
