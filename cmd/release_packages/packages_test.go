// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The recorded runs hold most of packages.go to what the scripts did
// (compare_test.go). These tests have the rest.

func TestNewBuild_CommandLine_Read(t *testing.T) {
	c, _, _ := newTestCall(t)
	b, err := c.newBuild(newFlags(), strings.Fields("--binaries dist --version 1.2.3"), "dist/pypi")
	if err != nil || b.out != c.repository("dist/pypi") || b.binaries != filepath.Join(c.working, "dist") || b.version != "1.2.3" || b.allowUnverified {
		t.Errorf("%+v, %v", b, err)
	}
	if b, err = c.newBuild(newFlags(), strings.Fields("--binaries dist --version 1.2.3 --out x --allow-unverified"), "dist/pypi"); err != nil ||
		b.out != filepath.Join(c.working, "x") || !b.allowUnverified {
		t.Errorf("%+v, %v", b, err)
	}
	if _, err = c.newBuild(newFlags(), strings.Fields("--binaries dist --version 1.2.3 extra"), "dist/pypi"); err == nil {
		t.Error("an argument that is no option was taken")
	}
	c.checkout = ""
	if _, err = c.newBuild(newFlags(), strings.Fields("--binaries dist --version 1.2.3"), "dist/pypi"); err == nil || !strings.Contains(err.Error(), "not in a checkout") {
		t.Errorf("outside a checkout: %v", err)
	}
}

func TestReleaseVersion_Forms(t *testing.T) {
	for version, want := range map[string]bool{
		"0.0.0": true, "1.20.300": true, "9.9.9": true,
		"1.2": false, "1.2.3.4": false, "1.2.03": false, "1.02.3": false, "01.2.3": false, "1.2.3\n": false, "\t1.2.3": false, "1.2.x": false, "1a2a3": false,
	} {
		if releaseVersion.MatchString(version) != want {
			t.Errorf("%q: want %t", version, want)
		}
	}
}

func TestReadText_Unreadable_Named(t *testing.T) {
	c, _, _ := newTestCall(t)
	writeTestFile(t, c.repository("dir/file"), nil)
	if _, err := c.readText("dir"); err == nil || !strings.HasPrefix(err.Error(), "reading a file: ") || !strings.Contains(err.Error(), c.repository("dir")) {
		t.Errorf("a directory: %v", err)
	}
	writeTestFile(t, c.repository("text"), []byte("a\r\nb\rc\n\n"))
	if got, err := c.readText("text"); err != nil || got != "a\nb\nc\n\n" {
		t.Errorf("%q, %v", got, err)
	}
}

// TestEmptyOutput_Directory_OnlyOurs empties what a build left, and leaves
// everything else as it was.
func TestEmptyOutput_Directory_OnlyOurs(t *testing.T) {
	for _, c := range []struct {
		name  string
		files map[string]string
		ours  bool
	}{
		{"no directory", nil, true},
		{"a stopped build", map[string]string{"wheels/jmrplens_arcane_mcp-1.2.3-py3-none-a.whl": "x", "wheels/jmrplens_arcane_mcp-1.2.3-py3-none-b.whl": "x"}, true},
		{"the folder with another file", map[string]string{"wheels/jmrplens_arcane_mcp-1.2.3-py3-none-a.whl": "x", "wheels/notes.txt": "x"}, false},
		{"a file beside the folder", map[string]string{"wheels/jmrplens_arcane_mcp-1.2.3-py3-none-a.whl": "x", "z.txt": "x"}, false},
		{"another project's wheels", map[string]string{"wheels/arcane-1.2.3-py3-none-any.whl": "x"}, false},
		{"a file with the folder's name", map[string]string{"wheels": "x"}, false},
		{"a build", map[string]string{"manifest.json": `{"verified":false,"wheels":[]}`, "wheels/a": "x", "stray": "x"}, true},
		{"another folder", map[string]string{"packages/a": "x"}, false},
		{"a file beside the folder", map[string]string{"wheels/a": "x", "b": "x"}, false},
		{"another channel's build", map[string]string{"manifest.json": `{"verified":true,"packages":[]}`, "packages/a": "x"}, false},
		{"a manifest without the check", map[string]string{"manifest.json": `{"wheels":[]}`}, false},
		{"another manifest", map[string]string{"manifest.json": `{"name":"arcane"}`}, false},
		{"a manifest that is not JSON", map[string]string{"manifest.json": `{`}, false},
		{"files", map[string]string{"a": "x"}, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			b := build{out: filepath.Join(t.TempDir(), "out")}
			for name, data := range c.files {
				writeTestFile(t, filepath.Join(b.out, filepath.FromSlash(name)), []byte(data))
			}
			dir, err := b.emptyOutput("wheels")
			left := len(outputs(t, filepath.Dir(b.out)))
			if c.ours {
				checkEmptied(t, b, dir, left, err)
			} else if err == nil || !strings.HasPrefix(err.Error(), b.out+" has files that no build") || left != len(c.files) {
				t.Errorf("%v, and %d files of %d are left", err, left, len(c.files))
			}
		})
	}
}

// TestIsOutput_StoppedBuild_OfEachChannel: each channel knows its own packages
// and not the other's.
func TestIsOutput_StoppedBuild_OfEachChannel(t *testing.T) {
	for _, c := range []struct {
		folder, name string
		ours         bool
	}{
		{"packages", nugetRuntimeFile, true},
		{"packages", nugetPointerFile, true},
		{"packages", "jmrplens_arcane_mcp-1.2.3-py3-none-win_arm64.whl", false},
		{"packages", "other.1.2.3.nupkg", false},
		{"wheels", nugetPointerFile, false},
	} {
		dir := t.TempDir()
		writeTestFile(t, filepath.Join(dir, c.folder, c.name), nil)
		if ours, err := isOutput(dir, c.folder); err != nil || ours != c.ours {
			t.Errorf("%s in %s: %t, %v", c.name, c.folder, ours, err)
		}
	}
}

// TestEmptyOutput_EmptyDirectory_Taken: a second build goes into a temporary
// directory, which is there and empty.
func TestEmptyOutput_EmptyDirectory_Taken(t *testing.T) {
	b := build{out: t.TempDir()}
	dir, err := b.emptyOutput("wheels")
	checkEmptied(t, b, dir, 0, err)
}

// checkEmptied wants an output directory with nothing but the empty folder.
func checkEmptied(t *testing.T, b build, dir string, left int, err error) {
	t.Helper()
	if want := filepath.Join(b.out, "wheels"); err != nil || dir != want || left != 0 {
		t.Errorf("%s, %v, %d files are left, want %s", dir, err, left, want)
	}
	if info, statErr := os.Stat(dir); statErr != nil || !info.IsDir() {
		t.Errorf("the folder was not made: %v", statErr)
	}
}

func TestWrite_PlaceThatCannotBe_Refused(t *testing.T) {
	dir := t.TempDir()
	writeTestFile(t, filepath.Join(dir, "file"), nil)
	below := build{out: filepath.Join(dir, "file", "out")}
	if _, err := below.emptyOutput("wheels"); err == nil {
		t.Error("an output directory below a file was made")
	}
	if _, err := (build{out: filepath.Join(dir, "out")}).emptyOutput("a\x00b"); err == nil || !strings.HasPrefix(err.Error(), "emptying the output directory: ") {
		t.Errorf("a folder that cannot be made: %v", err)
	}
	if err := below.writeManifest(1); err == nil || !strings.HasPrefix(err.Error(), "writing the manifest: ") {
		t.Errorf("the manifest: %v", err)
	}
	if err := writePackage(filepath.Join(dir, "none", "a.whl"), nil); err == nil || !strings.HasPrefix(err.Error(), "writing a package: ") {
		t.Errorf("a package: %v", err)
	}
	if err := writePackage(filepath.Join(dir, "a.whl"), nil); err != nil {
		t.Error(err)
	}
	if _, err := readFile(filepath.Join(dir, "none")); err == nil || errors.Unwrap(err) != nil || !strings.HasSuffix(err.Error(), "none not found") {
		t.Errorf("a file that is not there: %v", err)
	}
}
