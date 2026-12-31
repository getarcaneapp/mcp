// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

package main

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jmrplens/arcane-mcp/v3/internal/releasetargets"
)

// packed is an archive of the entries, as a build writes one.
func packed(t *testing.T, entries ...entry) []byte {
	t.Helper()
	path := filepath.Join(t.TempDir(), "archive")
	if err := writePackage(path, entries); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestValidation_Problems_AreItsError(t *testing.T) {
	v, _ := newTestValidation()
	if err := v.err(); err != nil {
		t.Errorf("without a problem: %v", err)
	}
	v.problemf("%s is wrong", "it")
	v.problemf("so is that")
	if list, several := errors.AsType[problems](v.err()); !several || len(list) != 2 || list[0] != "it is wrong" {
		t.Errorf("%q", list)
	}
	if v.goos != runtime.GOOS || v.goarch != runtime.GOARCH || v.version != "1.2.3" {
		t.Errorf("%s/%s, %s", v.goos, v.goarch, v.version)
	}
}

func TestCheckFolder_Files_Exactly(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "wheels")
	writeTestFile(t, filepath.Join(dir, "a"), nil)
	writeTestFile(t, filepath.Join(dir, "b"), nil)
	v, _ := newTestValidation()
	want := []string{"b", "a"}
	v.checkFolder(dir, want)
	expectProblems(t, "the same", v)
	if want[0] != "b" {
		t.Error("the caller's list was sorted")
	}
	v.checkFolder(dir, []string{"a"})
	v.checkFolder(filepath.Join(dir, "none"), nil)
	expectProblems(t, "others", v, `wheels/ holds ["a" "b"], expected exactly ["a"]`, "the packages cannot be listed: ")
}

func TestReadArchive_Entries_HeldToTheBuild(t *testing.T) {
	good := packed(t, entry{name: "a", data: []byte("x")}, entry{name: "run", data: []byte("y"), executable: true})
	broken := bytes.Clone(good)
	binary.LittleEndian.PutUint32(broken[bytes.LastIndex(broken, []byte("PK\x01\x02"))+16:], 1) // the CRC of the last entry
	unreadable := bytes.Clone(good)
	binary.LittleEndian.PutUint16(unreadable[bytes.LastIndex(unreadable, []byte("PK\x01\x02"))+10:], 99) // its method
	// other is an archive of one entry with another byte in its record of the
	// central directory.
	other := func(offset int, value byte) []byte {
		data := packed(t, entry{name: "a"})
		data[bytes.LastIndex(data, []byte("PK\x01\x02"))+offset] = value
		return data
	}
	for _, c := range []struct {
		name       string
		data       []byte
		want       string
		executable string
		problems   []string
	}{
		{"good", good, "a run", "run", nil},
		{"another order", good, "run a", "run", []string{`label: entries ["a" "run"], expected ["run" "a"]`}},
		{"executable without need", good, "a run", "", []string{"label: run has mode 100755 of system 3, expected 100644 of 3"}},
		{"not executable", good, "a run", "a", []string{"label: a has mode 100644 of system 3, expected 100755 of 3", "label: run has mode 100755"}},
		{"made on Windows", other(5, 0), "a", "", []string{"label: a has mode 100644 of system 0"}},
		{"a date", other(14, 34), "a", "", []string{"label: a has the date 0x0022 and time 0x0000, expected 0x0021 and 0x0000 (1980-01-01)"}},
		{"a time", other(12, 1), "a", "", []string{"label: a has the date 0x0021 and time 0x0001"}},
		{"wrong checksum", broken, "a run", "run", []string{"label: run cannot be read: zip: checksum error"}},
		{"unknown compression", unreadable, "a run", "run", []string{"label: run cannot be read: opening it: zip: unsupported compression algorithm"}},
		{"not an archive", []byte("x"), "a", "", []string{"label: is not an archive: "}},
	} {
		v, _ := newTestValidation()
		contents := v.readArchive("label", c.data, strings.Fields(c.want), c.executable)
		expectProblems(t, c.name, v, c.problems...)
		if c.name == "good" && (len(contents) != 2 || string(contents["a"]) != "x" || string(contents["run"]) != "y") {
			t.Errorf("contents %q", contents)
		}
		if _, read := contents["run"]; read && strings.HasPrefix(c.name, "un") {
			t.Errorf("%s: it was read", c.name)
		}
	}
}

// binaryFor is the stand-in binary of a target, from the record.
func binaryFor(t *testing.T, record *packagesRecord, asset string) []byte {
	t.Helper()
	data, found := record.Assets[asset]
	if !found {
		t.Fatalf("the record has no %s", asset)
	}
	return bytes.Clone(data)
}

func TestCheckBinary_Target_HeldToIt(t *testing.T) {
	var record packagesRecord
	readRecord(t, "build_packages.json", &record)
	for _, target := range releasetargets.All() {
		v, _ := newTestValidation()
		v.checkBinary("label", target, binaryFor(t, &record, target.Asset))
		expectProblems(t, target.Asset, v)
	}
	linux, _ := releasetargets.For("linux", "amd64")
	mac, _ := releasetargets.For("darwin", "arm64")
	dynamic := binaryFor(t, &record, linux.Asset)
	binary.LittleEndian.PutUint32(dynamic[64:], 3) // PT_INTERP
	newer := binaryFor(t, &record, mac.Asset)
	binary.LittleEndian.PutUint32(newer[44:], 14<<16) // the minimum in LC_BUILD_VERSION
	for _, c := range []struct {
		name    string
		target  releasetargets.Target
		data    []byte
		problem string
	}{
		{"not a binary", linux, []byte("x"), "label: the binary is not "},
		{"another CPU", linux, binaryFor(t, &record, "arcane-mcp-linux-arm64"), "label: the binary is for linux/arm64, the package for linux/amd64"},
		{"another system", linux, binaryFor(t, &record, "arcane-mcp-windows-amd64.exe"), "label: the binary is for windows/amd64, the package for linux/amd64"},
		{"dynamic", linux, dynamic, "label: dynamically linked (PT_INTERP), but the package is for glibc and for musl; only a static binary runs on both"},
		{"newer macOS", mac, newer, `label: the binary says "14.0" is the oldest macOS it runs on, the tag macosx_13_0_arm64 says "13.0"`},
	} {
		v, _ := newTestValidation()
		v.checkBinary("label", c.target, c.data)
		expectProblems(t, c.name, v, c.problem)
	}
}

func TestCheckPackedBinary_Release_SameBytes(t *testing.T) {
	var record packagesRecord
	readRecord(t, "build_packages.json", &record)
	linux, _ := releasetargets.For("linux", "amd64")
	data, dir := binaryFor(t, &record, linux.Asset), t.TempDir()
	check := func(name string, data []byte, noted, binaries string, problems ...string) {
		t.Helper()
		v, _ := newTestValidation()
		v.checkPackedBinary("label", linux, data, noted, binaries)
		expectProblems(t, name, v, problems...)
	}
	check("noted", data, digestOf(data), "")
	check("noted otherwise", data, "0", "", "label: the binary is sha256 "+digestOf(data)+", the build noted 0")
	check("no asset", data, digestOf(data), dir, "label: "+filepath.Join(dir, linux.Asset)+" not found")
	writeTestFile(t, filepath.Join(dir, linux.Asset), data)
	check("the asset", data, digestOf(data), dir)
	writeTestFile(t, filepath.Join(dir, linux.Asset), []byte("x"))
	check("another asset", data, digestOf(data), dir, "label: the binary is not the release asset arcane-mcp-linux-amd64")
	check("no binary", []byte("x"), digestOf([]byte("x")), "", "label: the binary is not ")
}

func TestCheckSecondBuild_Packages_SameBytes(t *testing.T) {
	out := t.TempDir()
	writeTestFile(t, filepath.Join(out, "wheels", "a"), []byte("a"))
	writeTestFile(t, filepath.Join(out, "wheels", "b"), []byte("b"))
	var second string
	builds := func(b string) func(string) error {
		return func(dir string) error {
			second = dir
			writeTestFile(t, filepath.Join(dir, "wheels", "a"), []byte("a"))
			if b != "" {
				writeTestFile(t, filepath.Join(dir, "wheels", "b"), []byte(b))
			}
			return nil
		}
	}
	for _, c := range []struct {
		name    string
		again   func(string) error
		problem string
	}{
		{"the same", builds("b"), ""},
		{"another", builds("c"), "b: a second build from the same binaries differs"},
		{"one less", builds(""), "b: cannot be compared with a second build: "},
		{"none", func(string) error { return errors.New("no disk") }, "a second build failed: no disk"},
	} {
		v, printed := newTestValidation()
		v.checkSecondBuild(out, "wheels", []string{"a", "b"}, c.again)
		if c.problem != "" {
			expectProblems(t, c.name, v, c.problem)
			if printed.Len() != 0 {
				t.Errorf("%s: printed %q", c.name, printed)
			}
			continue
		}
		expectProblems(t, c.name, v)
		if printed.String() != "  a second build from the same binaries is byte-identical\n" {
			t.Errorf("%s: printed %q", c.name, printed)
		}
	}
	if _, err := os.Stat(second); second == "" || !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the second build is still at %s (%v)", second, err)
	}
}

func TestCheckSecondBuild_NoTemporaryDirectory_Named(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing")
	for _, name := range []string{"TMPDIR", "TMP", "TEMP"} {
		t.Setenv(name, missing)
	}
	v, _ := newTestValidation()
	v.checkSecondBuild(missing, "wheels", nil, func(string) error { t.Error("it was built"); return nil })
	expectProblems(t, "no directory", v, "a second build failed: ")
}

func TestCheckInstalled_Command_IsTheReleaseBinary(t *testing.T) {
	dir := t.TempDir()
	command := filepath.Join(dir, "arcane-mcp")
	check := func(name, path, digest string, found bool, problems ...string) {
		t.Helper()
		v, _ := newTestValidation()
		v.goos = "linux"
		if runtime.GOOS == "windows" {
			v.goos = "windows"
		}
		if got := v.checkInstalled(path, digest); got != found {
			t.Errorf("%s: a command to run: %t, want %t", name, got, found)
		}
		expectProblems(t, name, v, problems...)
	}
	check("none", command, "", false, "no arcane-mcp command was installed")
	check("a directory", dir, "", false, "no "+filepath.Base(dir)+" command was installed")
	writeTestFile(t, command, []byte("x"))
	if err := os.Chmod(command, 0o700); err != nil {
		t.Fatal(err)
	}
	check("the binary", command, digestOf([]byte("x")), true)
	check("a launcher", command, "", true)
	check("another binary", command, digestOf([]byte("y")), true, "the installed arcane-mcp is not the release binary")
	link := filepath.Join(dir, "link")
	symlink(t, command, link)
	check("a link", link, digestOf([]byte("x")), true)
	if runtime.GOOS != "windows" {
		if err := os.Chmod(command, 0o600); err != nil {
			t.Fatal(err)
		}
		check("not executable", command, digestOf([]byte("x")), true, "the installed arcane-mcp is not executable")
	}
}

func TestRunnable_Mode_ReadOutsideWindows(t *testing.T) {
	if !runnable("linux", 0o100) || runnable("linux", 0o611) || !runnable("windows", 0o600) {
		t.Error("the owner's execute bit decides, except on Windows")
	}
}

func TestOutput_Program_ItsOutputAndErrors(t *testing.T) {
	dir := t.TempDir()
	v, _ := newTestValidation()
	if got, err := v.output(t.Context(), []string{writeStandIn(t, dir, "program-that-prints"), "a", "b"}, nil); err != nil || got != "[a b]" {
		t.Errorf("%q, %v", got, err)
	}
	if got, err := v.output(t.Context(), []string{writeStandIn(t, dir, "program-that-refuses")}, nil); got != "half" || err == nil || err.Error() != "exit status 3: no disk" {
		t.Errorf("%q, %v", got, err)
	}
	if _, err := v.output(t.Context(), []string{filepath.Join(dir, "missing")}, nil); err == nil {
		t.Error("a program that is not there ran")
	}
	hangs := writeStandIn(t, dir, "program-that-hangs")
	v.limits.program = 200 * time.Millisecond
	if _, err := v.output(t.Context(), []string{hangs}, nil); err == nil || err.Error() != "still running after 200ms" {
		t.Errorf("a program that does not end: %v", err)
	}
}

// TestOutput_ProgramLeftBehind_JudgedByItsStatus: a program that ended well
// did so, though one that it started still has its output open.
func TestOutput_ProgramLeftBehind_JudgedByItsStatus(t *testing.T) {
	leaves := writeStandIn(t, t.TempDir(), "program-that-leaves")
	v, _ := newTestValidation()
	v.limits.pipes = 100 * time.Millisecond
	for want, args := range map[string][]string{"": {leaves}, "exit status 3": {leaves, "fails"}} {
		printed, err := v.output(t.Context(), args, nil)
		number, notOne := strconv.Atoi(printed)
		if notOne != nil {
			t.Fatalf("it printed %q, %v", printed, err)
		}
		t.Cleanup(func() { end(number) })
		if (err == nil) != (want == "") || err != nil && err.Error() != want {
			t.Errorf("%v, want %q", err, want)
		}
	}
}

// end ends a process this one did not start, and waits for that where the
// system can.
func end(number int) {
	if left, err := os.FindProcess(number); err == nil {
		_ = left.Kill()
		_, _ = left.Wait()
	}
}

func TestSaid_StandardError_ItsEnd(t *testing.T) {
	for given, want := range map[string]string{
		"": "", " \n": "", " x\n": ": x",
		"a" + strings.Repeat("b", 800): ": " + strings.Repeat("b", 800),
		strings.Repeat("b", 799):       ": " + strings.Repeat("b", 799),
	} {
		if got := said([]byte(given)); got != want {
			t.Errorf("%.20q: %.20q of %d bytes, want %d", given, got, len(got), len(want))
		}
	}
}

func TestCheckVersion_Command_PrintsThePackages(t *testing.T) {
	dir := t.TempDir()
	server, refuses := writeStandIn(t, dir, "arcane-mcp"), writeStandIn(t, dir, "program-that-refuses")
	v, printed := newTestValidation()
	if !v.checkVersion(t.Context(), "good", []string{server, "--version"}, nil) || printed.String() != "  good: arcane-mcp 1.2.3 (abc, today)\n" {
		t.Errorf("printed %q", printed)
	}
	if v.checkVersion(t.Context(), "bad", []string{server, "--version"}, []string{standInMode + "=no-version"}) {
		t.Error("another output is no version")
	}
	v.version = "1.2"
	if v.checkVersion(t.Context(), "another", []string{server, "--version"}, nil) || v.checkVersion(t.Context(), "refused", []string{refuses}, nil) {
		t.Error("neither is the version of the packages")
	}
	expectProblems(t, "versions", v, `bad printed "segmentation fault"`, `another printed "arcane-mcp 1.2.3 (abc, today)"`, "refused failed: exit status 3: no disk")
}
