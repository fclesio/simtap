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

// TestOpenersRefuseOutsideAndKeepContent checks Create, Append and OpenLock.
//
// Outside the allowed folder nothing is opened or created; inside, Append and OpenLock keep what the file had and Create empties it.
//
// Parameters:
//   - t (*testing.T): the test handle; failures are reported on it.
func TestOpenersRefuseOutsideAndKeepContent(t *testing.T) {
	Reset()
	defer Reset()
	in, out := t.TempDir(), t.TempDir()
	Allow(in)
	open := map[string]func(string) (*os.File, error){"Create": Create, "Append": Append, "OpenLock": OpenLock}
	want := map[string]string{"Create": "new", "Append": "oldnew", "OpenLock": "new"}
	for name, fn := range open {
		bad := filepath.Join(out, name)
		if _, err := fn(bad); !errors.Is(err, ErrOutside) {
			t.Errorf("%s outside: %v", name, err)
		}
		if _, err := os.Stat(bad); err == nil {
			t.Errorf("%s created a file outside", name)
		}
		p := filepath.Join(in, name)
		if err := WriteFile(p, []byte("old")); err != nil {
			t.Fatal(err)
		}
		f, err := fn(p)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if st, _ := f.Stat(); name != "Create" && st.Size() != 3 {
			t.Errorf("%s truncated the file on opening", name)
		}
		f.WriteString("new")
		f.Close()
		if b, _ := os.ReadFile(p); string(b) != want[name] {
			t.Errorf("%s left %q, want %q", name, b, want[name])
		}
	}
}

// TestWriteAtomicReplacesAndCleansUp checks the write through a temporary file.
//
// The content is replaced, no .tmp file stays behind, and a path outside is refused.
//
// Parameters:
//   - t (*testing.T): the test handle; failures are reported on it.
func TestWriteAtomicReplacesAndCleansUp(t *testing.T) {
	Reset()
	defer Reset()
	in, out := t.TempDir(), t.TempDir()
	Allow(in)
	p := filepath.Join(in, "run.json")
	for _, v := range []string{"first", "second"} {
		if err := WriteAtomic(p, []byte(v)); err != nil {
			t.Fatal(err)
		}
		if b, _ := os.ReadFile(p); string(b) != v {
			t.Fatalf("read %q, want %q", b, v)
		}
	}
	if _, err := os.Stat(p + ".tmp"); err == nil {
		t.Fatal("the temporary file stayed behind")
	}
	if err := WriteAtomic(filepath.Join(out, "x"), nil); !errors.Is(err, ErrOutside) {
		t.Fatalf("outside: %v", err)
	}
}

// TestWriteLogListsEveryAttempt checks the log other tests use to prove where SimTap writes.
//
// Refused paths are listed too; asking Inside is not a write; a folder that only shares a prefix is outside.
//
// Parameters:
//   - t (*testing.T): the test handle; failures are reported on it.
func TestWriteLogListsEveryAttempt(t *testing.T) {
	Reset()
	defer Reset()
	in, out := t.TempDir(), t.TempDir()
	Allow(in)
	good, bad := filepath.Join(in, "a"), filepath.Join(out, "b")
	Record()
	if !Inside(good) || Inside(bad) || Inside(in+"-other") {
		t.Error("Inside gave a wrong answer")
	}
	WriteFile(good, nil)
	WriteFile(bad, nil)
	got := Writes()
	if len(got) != 2 || got[0] != good || got[1] != bad {
		t.Fatalf("writes = %q", got)
	}
	WriteFile(good, nil)
	if n := len(Writes()); n != 2 {
		t.Fatalf("still logging after Writes: %d", n)
	}
}
