// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

package treefile_test

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/treefile"
)

// tree is a directory "in" holding sub/a.txt, beside a file "out.txt" that is
// not part of it.
func tree(t *testing.T) (dir, outside string) {
	t.Helper()
	parent := t.TempDir()
	dir, outside = filepath.Join(parent, "in"), filepath.Join(parent, "out.txt")
	if err := os.MkdirAll(filepath.Join(dir, "sub"), 0o750); err != nil {
		t.Fatal(err)
	}
	for path, text := range map[string]string{filepath.Join(dir, "sub", "a.txt"): "a", outside: "outside"} {
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir, outside
}

func TestWrite_NewAndExistingFile_ReadBack(t *testing.T) {
	dir, _ := tree(t)
	for name, text := range map[string]string{filepath.Join("sub", "a.txt"): "b", "new.txt": "new"} {
		if err := treefile.Write(dir, name, []byte(text)); err != nil {
			t.Fatalf("Write %s: %v", name, err)
		}
		if got, err := treefile.Read(dir, name); err != nil || string(got) != text {
			t.Errorf("Read %s = %q, %v, want %q", name, got, err, text)
		}
	}
}

func TestWrite_Modes_ExistingKeptNewOwnerOnly(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows keeps no POSIX permission bits")
	}
	dir, _ := tree(t)
	existing := filepath.Join("sub", "a.txt")
	if err := os.Chmod(filepath.Join(dir, existing), 0o644); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]fs.FileMode{existing: 0o644, "new.txt": 0o600} {
		if err := treefile.Write(dir, name, []byte("x")); err != nil {
			t.Fatal(err)
		}
		info, err := os.Stat(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		if got := info.Mode().Perm(); got != want {
			t.Errorf("%s has mode %o, want %o", name, got, want)
		}
	}
}

func TestReadWrite_NothingThere_ErrNotExist(t *testing.T) {
	dir, _ := tree(t)
	missing := filepath.Join(dir, "missing")
	for _, c := range []struct{ dir, name, says string }{
		{missing, "a.txt", "the directory of a.txt: "},
		{dir, filepath.Join("none", "a.txt"), "in " + dir},
	} {
		_, readErr := treefile.Read(c.dir, c.name)
		for op, err := range map[string]error{"Read": readErr, "Write": treefile.Write(c.dir, c.name, nil)} {
			if !errors.Is(err, fs.ErrNotExist) || !strings.Contains(err.Error(), c.says) {
				t.Errorf("%s %s below %s = %v, want ErrNotExist saying %q", op, c.name, c.dir, err, c.says)
			}
		}
	}
}

// A name or a link that leaves the tree reaches no file outside it.
func TestReadWrite_OutsideTheTree_Refused(t *testing.T) {
	dir, outside := tree(t)
	names := []string{filepath.Join("..", "out.txt"), outside}
	if err := os.Symlink(outside, filepath.Join(dir, "link.txt")); err == nil {
		names = append(names, "link.txt")
	} else {
		t.Logf("no symbolic link here: %v", err)
	}
	for _, name := range names {
		if got, err := treefile.Read(dir, name); err == nil {
			t.Errorf("Read %s = %q, want an error", name, got)
		}
		if err := treefile.Write(dir, name, []byte("overwritten")); err == nil {
			t.Errorf("Write %s succeeded", name)
		}
	}
	if got, err := os.ReadFile(outside); err != nil || string(got) != "outside" {
		t.Errorf("the file outside holds %q, %v", got, err)
	}
}
