// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

package main

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// symlink makes a link, or skips the test on a Windows without the right to.
func symlink(t *testing.T, to, link string) {
	t.Helper()
	if err := os.Symlink(to, link); err != nil {
		if runtime.GOOS == "windows" {
			t.Skipf("no links here: %v", err)
		}
		t.Fatal(err)
	}
}

// resolvedDir is a temporary directory by the path without links that resolve
// gives it.
func resolvedDir(t *testing.T) string {
	t.Helper()
	dir, err := resolve(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestFindPlaces_Checkout_NearestWithThisModule(t *testing.T) {
	base := resolvedDir(t)
	root := filepath.Join(base, "checkout")
	writeTestFile(t, filepath.Join(root, "go.mod"), []byte("module github.com/jmrplens/arcane-mcp/v3\n\ngo 1.27\n"))
	writeTestFile(t, filepath.Join(root, "nested", "go.mod"), []byte("module example.com/github.com/jmrplens/arcane-mcp/v3\n"))
	writeTestFile(t, filepath.Join(base, "elsewhere", "file"), nil)
	for working, checkout := range map[string]string{
		root:                              root,
		filepath.Join(root, "nested"):     root,
		filepath.Join(root, "not", "yet"): root,
		filepath.Join(base, "elsewhere"):  "",
	} {
		got, err := findPlaces(working, "tmp", "")
		if err != nil {
			t.Fatal(err)
		}
		tmp := filepath.Join(working, "tmp") // a relative TMPDIR is of the working directory
		if want := (places{checkout: checkout, working: working, temporary: tmp, runner: tmp}); got != want {
			t.Errorf("%s: %+v, want %+v", working, got, want)
		}
	}
	got, err := findPlaces(root, base, filepath.Join(base, "runner"))
	if err != nil || got.temporary != base || got.runner != filepath.Join(base, "runner") {
		t.Errorf("%+v, %v", got, err)
	}
	if err = got.inCheckout(); err != nil {
		t.Errorf("in a checkout: %v", err)
	}
	if want := filepath.Join(root, "pypi", "README.md"); got.repository("pypi/README.md") != want {
		t.Errorf("a file of the repository is %s, want %s", got.repository("pypi/README.md"), want)
	}
	err = places{working: base}.inCheckout()
	if _, misused := errors.AsType[usageError](err); !misused || err.Error() != base+" is not in a checkout of arcane-mcp: run it from one" {
		t.Errorf("outside one: %v", err)
	}
}

func TestPath_Places_AndNothingElse(t *testing.T) {
	base := resolvedDir(t)
	p := places{
		checkout: filepath.Join(base, "checkout"), working: filepath.Join(base, "checkout", "sub"),
		temporary: filepath.Join(base, "tmp"), runner: filepath.Join(base, "runner"),
	}
	for arg, want := range map[string]string{
		"out":                                   filepath.Join(p.working, "out"),
		".":                                     p.working,
		"../dist/a":                             filepath.Join(p.checkout, "dist", "a"),
		p.checkout:                              p.checkout,
		filepath.Join(p.temporary, "a", "b"):    filepath.Join(p.temporary, "a", "b"),
		filepath.Join(p.runner, "a", "..", "b"): filepath.Join(p.runner, "b"),
	} {
		if got, err := p.path(arg); err != nil || got != want {
			t.Errorf("%s: %s, %v, want %s", arg, got, err, want)
		}
		if got, err := p.optionalPath(arg); err != nil || got != want {
			t.Errorf("optional %s: %s, %v, want %s", arg, got, err, want)
		}
	}
	outside := " is outside the directories it may use: " + strings.Join([]string{p.checkout, p.working, p.temporary, p.runner}, ", ") +
		". Copy what it names into one of them"
	for arg, want := range map[string]string{
		"../..":              `"../.."` + outside,
		"../../checkout-two": `"../../checkout-two"` + outside,
		"":                   "a path is empty",
		"a\nb":               "has a control character",
		"a\x7f":              "has a control character",
	} {
		_, err := p.path(arg)
		if _, misused := errors.AsType[usageError](err); !misused || !strings.HasSuffix(err.Error(), want) {
			t.Errorf("%q: %v, want %s", arg, err, want)
		}
	}
	if got, err := p.optionalPath(""); got != "" || err != nil {
		t.Errorf("an optional path that is empty: %q, %v", got, err)
	}
	// Outside a checkout the message does not name one, and a directory that
	// is two of the places is named once.
	_, err := places{working: base, temporary: base, runner: base}.path("..")
	if err == nil || !strings.Contains(err.Error(), "may use: "+base+". Copy") {
		t.Errorf("one place: %v", err)
	}
}

func TestWithin_RootOfTheFileSystem_HoldsAll(t *testing.T) {
	root := filepath.VolumeName(t.TempDir()) + string(filepath.Separator)
	if !within(filepath.Join(root, "a"), root) || !within(root, root) || within(root, filepath.Join(root, "a")) {
		t.Error("the root holds what is below it, and nothing below holds the root")
	}
}

func TestPath_Links_Followed(t *testing.T) {
	base := resolvedDir(t)
	inside, outside := filepath.Join(base, "inside"), filepath.Join(base, "outside")
	writeTestFile(t, filepath.Join(inside, "real", "file"), nil)
	writeTestFile(t, filepath.Join(outside, "file"), nil)
	p := places{working: inside, temporary: inside, runner: inside}
	symlink(t, filepath.Join(inside, "real"), filepath.Join(inside, "in"))
	symlink(t, outside, filepath.Join(inside, "out"))
	symlink(t, filepath.Join(outside, "missing"), filepath.Join(inside, "nowhere"))
	symlink(t, "loop", filepath.Join(inside, "loop"))
	if got, err := p.path(filepath.Join("in", "new", "dir")); err != nil || got != filepath.Join(inside, "real", "new", "dir") {
		t.Errorf("through a link that stays: %s, %v", got, err)
	}
	for arg, want := range map[string]string{
		filepath.Join("out", "file"):       "outside the directories",
		filepath.Join("out", "new", "one"): "outside the directories",
		"nowhere":                          "is a link that leads nowhere",
		filepath.Join("nowhere", "below"):  "is a link that leads nowhere",
		"loop":                             "following the links of ",
	} {
		_, err := p.path(arg)
		if _, misused := errors.AsType[usageError](err); !misused || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, want %q", arg, err, want)
		}
	}
}

// TestPath_LinkToAControlCharacter_Refused: a path has to fit on one line after
// its links are followed too.
func TestPath_LinkToAControlCharacter_Refused(t *testing.T) {
	inside := resolvedDir(t)
	target := inside + string(filepath.Separator) + "line\nbreak"
	if err := os.Mkdir(target, 0o750); err != nil {
		t.Skipf("no such name here: %v", err)
	}
	symlink(t, target, filepath.Join(inside, "link"))
	p := places{working: inside, temporary: inside, runner: inside}
	for _, arg := range []string{"link", filepath.Join("link", "new")} {
		got, err := p.path(arg)
		if _, misused := errors.AsType[usageError](err); !misused || got != "" || !strings.HasSuffix(err.Error(), "has a control character") || strings.Contains(err.Error(), "\n") {
			t.Errorf("%s: %q, %v", arg, got, err)
		}
	}
}

// TestPath_WithoutItsDrive_AsTheSystemHasIt: Windows takes \x for one on the
// drive of the working directory, and C:x for one in it. Elsewhere there is no
// drive to leave out, and the two are any other path.
func TestPath_WithoutItsDrive_AsTheSystemHasIt(t *testing.T) {
	base := resolvedDir(t)
	p := places{working: filepath.Join(base, "sub"), temporary: base, runner: base}
	drive := filepath.VolumeName(base)
	for arg, want := range map[string]string{
		filepath.Join(strings.TrimPrefix(base, drive), "x"): filepath.Join(base, "x"),
		drive + "x": filepath.Join(p.working, "x"),
	} {
		if got, err := p.path(arg); err != nil || got != want {
			t.Errorf("%s: %s, %v, want %s", arg, got, err, want)
		}
	}
	p = places{working: base, temporary: base, runner: base}
	if got, err := p.path(string(filepath.Separator) + "out"); err == nil {
		t.Errorf("a path from the root was taken for %s", got)
	}
}

// TestPath_AboveALink_AsTheSystemHasIt: outside Windows, what is above a link
// is above the directory it leads to, and not above the link.
func TestPath_AboveALink_AsTheSystemHasIt(t *testing.T) {
	inside := resolvedDir(t)
	writeTestFile(t, filepath.Join(inside, "real", "deep", "file"), nil)
	writeTestFile(t, filepath.Join(inside, "real", "x"), nil)
	writeTestFile(t, filepath.Join(inside, "x"), nil)
	writeTestFile(t, filepath.Join(inside, "beside"), nil)
	symlink(t, filepath.Join(inside, "real", "deep"), filepath.Join(inside, "link"))
	symlink(t, "missing", filepath.Join(inside, "nowhere"))
	p := places{working: inside, temporary: inside, runner: inside}
	above := filepath.Join(inside, "real")
	if runtime.GOOS == "windows" {
		above = inside
	}
	separator := string(filepath.Separator)
	for arg, want := range map[string]string{
		"link/../x":                            filepath.Join(above, "x"),
		inside + separator + "link/../x":       filepath.Join(above, "x"),
		"link/../new":                          filepath.Join(above, "new"),
		"link/../beside":                       filepath.Join(above, "beside"),
		"link/../new/dir/":                     filepath.Join(above, "new", "dir"),
		"link/../new//./dir":                   filepath.Join(above, "new", "dir"),
		"new/dir/../../other":                  filepath.Join(inside, "other"),
		"link/":                                filepath.Join(inside, "real", "deep"),
		inside + separator + "new" + separator: filepath.Join(inside, "new"),
	} {
		if got, err := p.path(filepath.FromSlash(arg)); err != nil || got != want {
			t.Errorf("%s: %s, %v, want %s", arg, got, err, want)
		}
	}
	for _, arg := range []string{"nowhere/", "nowhere/new"} {
		if got, err := p.path(filepath.FromSlash(arg)); err == nil || !strings.HasSuffix(err.Error(), "is a link that leads nowhere") {
			t.Errorf("%s: %s, %v", arg, got, err)
		}
	}
}

// TestAnchored_Volumes_AsWindowsHasThem gives the volumes that VolumeName finds
// on Windows, so the rule is tested on every system.
func TestAnchored_Volumes_AsWindowsHasThem(t *testing.T) {
	for _, c := range []struct{ working, drive, path, volume, want string }{
		{"C:/checkout", "C:", "out", "", "C:/checkout/out"},
		{"C:/checkout", "C:", "../out", "", "C:/checkout/../out"},
		{"C:/checkout", "C:", "/out", "", "C:/out"},
		{"C:/checkout", "C:", "C:/out", "C:", "C:/out"},
		{"C:/checkout", "C:", "D:/out", "D:", "D:/out"},
		{"C:/checkout", "C:", "c:out", "c:", "C:/checkout/out"},
		{"C:/checkout", "C:", "D:out", "D:", "D:out"},
		{"//host/share/checkout", "//host/share", "/out", "", "//host/share/out"},
		{"//host/share/checkout", "//host/share", "//host/share", "//host/share", "//host/share"},
		{"//host/share/checkout", "//host/share", "//other/share/out", "//other/share", "//other/share/out"},
	} {
		got := anchored(filepath.FromSlash(c.working), filepath.FromSlash(c.drive), filepath.FromSlash(c.path), filepath.FromSlash(c.volume))
		if got != filepath.FromSlash(c.want) {
			t.Errorf("%s in %s: %s, want %s", c.path, c.working, got, c.want)
		}
	}
}

// TestResolve_AnotherDrive_Refused: anchored leaves such a path as it is.
func TestResolve_AnotherDrive_Refused(t *testing.T) {
	if got, err := resolve("D:out"); got != "" || err == nil || !strings.HasPrefix(err.Error(), "D:out is relative to the working directory of another drive") {
		t.Errorf("%q, %v", got, err)
	}
}

// TestForSystem_Windows_CleansFirst: Windows takes ".." out of a path before
// it follows a link, and the others after.
func TestForSystem_Windows_CleansFirst(t *testing.T) {
	path := filepath.FromSlash("a/link/../b")
	if got := forSystem("windows", path); got != filepath.FromSlash("a/b") {
		t.Errorf("on Windows: %s", got)
	}
	if got := forSystem("linux", path); got != path {
		t.Errorf("on Linux: %s", got)
	}
}

// TestResolve_NoDrive_Refused: nothing is above a drive that Windows does not
// have, so there is nothing more to resolve.
func TestResolve_NoDrive_Refused(t *testing.T) {
	realFollow, realStat := followLinks, lstat
	t.Cleanup(func() { followLinks, lstat = realFollow, realStat })
	followLinks = func(string) (string, error) { return "", fs.ErrNotExist }
	lstat = func(string) (fs.FileInfo, error) { return nil, fs.ErrNotExist }
	root := filepath.VolumeName(t.TempDir()) + string(filepath.Separator)
	if got, err := resolve(filepath.Join(root, "a", "b")); got != "" || err == nil || err.Error() != root+" does not exist" {
		t.Errorf("%q, %v", got, err)
	}
}
