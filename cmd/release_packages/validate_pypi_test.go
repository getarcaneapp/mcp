// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

package main

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/cmd/internal/standin"
	"github.com/jmrplens/arcane-mcp/v3/internal/releasetargets"
)

func init() {
	parts["python3"], parts["python"], parts["py"], parts["uv"] = playPython, playPython, playLauncher, playUV
}

// standInPython is the variable that says how the stand-in Python behaves.
const standInPython = "STAND_IN_PYTHON"

// pipArgs and twineArgs are what the validator has to start Python with,
// before the wheels.
const (
	pipArgs   = "-m pip install --quiet --no-index --no-deps --disable-pip-version-check --"
	twineArgs = "-m twine check --strict --"
)

// playPython is a Python 3 with or without twine, and the one of a virtual
// environment it made. A command line that is not one of the validator's is
// refused, and STAND_IN_PYTHON names what goes wrong.
func playPython(args []string) int {
	mode, line := os.Getenv(standInPython), strings.Join(args, " ")
	wheels, isTwine := strings.CutPrefix(line, twineArgs+" ")
	switch {
	case line == "--version":
		fmt.Println(map[bool]string{true: "Python 2.7.18", false: "Python 3.14.7"}[mode == "old"])
	case line == "-c "+findTwine:
		return playFindTwine(mode)
	case isTwine:
		return playTwine(mode, wheels)
	case len(args) == 3 && strings.HasPrefix(line, "-m venv "):
		return playVenv(mode, args[2])
	case strings.HasPrefix(line, pipArgs+" "):
		return playPip(mode, args[8:])
	case line == "-m arcane_mcp --version":
		return playServer([]string{"--version"})
	default:
		fmt.Fprintf(os.Stderr, "not expected: %q", args)
		return 9
	}
	return 0
}

// playLauncher is the py.exe of Windows, which starts a Python 3 for -3.
func playLauncher(args []string) int {
	if args[0] != "-3" {
		return 9
	}
	return playPython(args[1:])
}

// playFindTwine says whether there is a twine.
func playFindTwine(mode string) int {
	if mode == "broken" {
		fmt.Fprint(os.Stderr, "no importlib")
		return 1
	}
	fmt.Println(map[bool]string{true: "True", false: "False"}[strings.HasPrefix(mode, "twine")])
	return 0
}

// playTwine takes the six wheels, each by its whole path.
func playTwine(mode, wheels string) int {
	names := strings.SplitAfter(wheels, ".whl")
	for _, name := range names[:len(names)-1] {
		if _, err := os.Stat(strings.TrimSpace(name)); err != nil || !filepath.IsAbs(strings.TrimSpace(name)) {
			return 9
		}
	}
	if len(names) != 7 || mode == "twine refuses" {
		fmt.Printf("bad wheel, %d arguments\n", len(names)-1)
		return 3
	}
	return 0
}

// playVenv makes a virtual environment as both systems have it.
func playVenv(mode, dir string) int {
	if mode == "no venv" {
		fmt.Println("ensurepip is not available")
		return 1
	}
	return copySelf(filepath.Join(dir, "bin", "python"), filepath.Join(dir, "Scripts", "python.exe"))
}

// playPip installs both commands beside the Python of the environment.
func playPip(mode string, wheels []string) int {
	if len(wheels) != 1 || !strings.HasSuffix(wheels[0], ".whl") || mode == "pip fails" {
		fmt.Fprintf(os.Stderr, "no %d wheels", len(wheels))
		return 1
	}
	self, err := os.Executable()
	if err != nil {
		return 9
	}
	command := filepath.Join(filepath.Dir(self), "arcane-mcp"+filepath.Ext(self))
	launcher := filepath.Join(filepath.Dir(self), "jmrplens-arcane-mcp"+filepath.Ext(self))
	switch mode {
	case "no command":
		return copySelf(launcher)
	case "no launcher":
		return copySelf(command)
	default:
		return copySelf(command, launcher)
	}
}

// copySelf writes this program under other names.
func copySelf(paths ...string) int {
	self, err := os.Executable()
	if err != nil {
		return 9
	}
	data, err := os.ReadFile(self)
	if err != nil {
		return 9
	}
	for _, path := range paths {
		if err = errors.Join(os.MkdirAll(filepath.Dir(path), 0o700), os.WriteFile(path, data, 0o700)); err != nil {
			return 9
		}
	}
	return 0
}

// playUV runs a command of a wheel, which is there, without the network and
// with directories of its own.
func playUV(args []string) int {
	for name, want := range map[string]string{"UV_CACHE_DIR": "uv-cache", "UV_TOOL_DIR": "uv-tools", "UV_PYTHON_DOWNLOADS": "never", "UV_NO_CONFIG": "1"} {
		if filepath.Base(os.Getenv(name)) != want {
			fmt.Fprintf(os.Stderr, "%s is %q", name, os.Getenv(name))
			return 9
		}
	}
	if len(args) != 7 || strings.Join(args[:4], " ") != "tool run --offline --from" || !strings.HasSuffix(args[4], ".whl") || args[6] != "--version" {
		fmt.Fprintf(os.Stderr, "not expected: %q", args)
		return 9
	}
	if os.Getenv(standInMode) == "old uv" {
		fmt.Fprint(os.Stderr, "no such wheel")
		return 2
	}
	fmt.Printf("arcane-mcp 1.2.3 (%s)\n", args[5])
	return 0
}

// toolPath makes PATH a directory with only the stand-ins of names.
func toolPath(t *testing.T, names ...string) {
	t.Helper()
	dir := t.TempDir()
	for _, name := range names {
		writeStandIn(t, dir, name)
	}
	t.Setenv("PATH", dir)
}

// wheelTree is a checkout with the stand-in assets in dist and the wheels
// 1.2.3 built from them in out.
type wheelTree struct {
	*call
	stdout *bytes.Buffer
	record packagesRecord
	built  map[string][]byte // the files in out, by their path from the checkout
}

// newWheelTree builds the wheels, with the changes made to the assets first.
// No program is on PATH, Python included.
func newWheelTree(t *testing.T, changes map[string][]byte) *wheelTree {
	t.Helper()
	toolPath(t)
	tree := &wheelTree{}
	tree.call, tree.stdout, _ = newTestCall(t)
	readRecord(t, "build_packages.json", &tree.record)
	maps.Copy(tree.record.Assets, changes)
	tree.record.layOut(t, tree.checkout, []change{{Path: "THIRD_PARTY_NOTICES", Data: tree.record.Assets["THIRD_PARTY_NOTICES"]}})
	if err := runBuildPyPI(t.Context(), tree.call, []string{"--binaries", "dist", "--version", "1.2.3", "--out", "out"}); err != nil {
		t.Fatal(err)
	}
	tree.built = outputs(t, tree.checkout)
	return tree
}

// linuxWheel is the wheel the tests change.
const linuxWheel = "out/wheels/jmrplens_arcane_mcp-1.2.3-py3-none-manylinux_2_17_x86_64.manylinux2014_x86_64.musllinux_1_1_x86_64.whl"

// validate writes the wheels as they were built, lets tamper change them, and
// validates them.
func (tree *wheelTree) validate(t *testing.T, tamper func(t *testing.T, tree *wheelTree), args ...string) error {
	t.Helper()
	if err := os.RemoveAll(filepath.Join(tree.checkout, "out")); err != nil {
		t.Fatal(err)
	}
	for path, data := range tree.built {
		writeTestFile(t, tree.repository(path), data)
	}
	if tamper != nil {
		tamper(t, tree)
	}
	tree.stdout.Reset()
	return runValidatePyPI(t.Context(), tree.call, append([]string{"out"}, args...))
}

// expectRefusal holds an error to the problems it has to name, one each, in
// order.
func expectRefusal(t *testing.T, name string, err error, texts ...string) {
	t.Helper()
	list, several := errors.AsType[problems](err)
	if err != nil && !several {
		list = problems{err.Error()}
	}
	expectProblems(t, name, &validation{problems: list}, texts...)
}

// inManifest replaces a text in the manifest.
func inManifest(from, to string) func(*testing.T, *wheelTree) {
	return func(t *testing.T, tree *wheelTree) {
		t.Helper()
		data := tree.built["out/manifest.json"]
		if !bytes.Contains(data, []byte(from)) {
			t.Fatalf("the manifest has no %q", from)
		}
		writeTestFile(t, tree.repository("out/manifest.json"), bytes.Replace(data, []byte(from), []byte(to), 1))
	}
}

// repacked writes the wheel again with its entries changed. RECORD is left as
// it was.
func repacked(edit func(t *testing.T, entries []entry) []entry) func(*testing.T, *wheelTree) {
	return func(t *testing.T, tree *wheelTree) {
		t.Helper()
		data := tree.built[linuxWheel]
		archive, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
		if err != nil {
			t.Fatal(err)
		}
		var entries []entry
		for _, f := range archive.File {
			content, readErr := readEntry(f)
			if readErr != nil {
				t.Fatal(readErr)
			}
			entries = append(entries, entry{name: f.Name, data: content, executable: f.Mode()&0o100 != 0})
		}
		writeTestFile(t, tree.repository(linuxWheel), packed(t, edit(t, entries)...))
	}
}

// indexOf finds the entry whose name ends in name.
func indexOf(t *testing.T, entries []entry, name string) int {
	t.Helper()
	at := slices.IndexFunc(entries, func(e entry) bool { return strings.HasSuffix(e.name, name) })
	if at < 0 {
		t.Fatalf("the wheel has no %s", name)
	}
	return at
}

// replaced replaces a text in an entry, and lists the entry's new digest in
// RECORD, so that nothing but the check of that text can see it.
func replaced(name, from, to string) func(*testing.T, *wheelTree) {
	return repacked(func(t *testing.T, entries []entry) []entry {
		t.Helper()
		e, record := &entries[indexOf(t, entries, name)], &entries[len(entries)-1]
		if !bytes.Contains(e.data, []byte(from)) {
			t.Fatalf("%s has no %q", e.name, from)
		}
		before := recordLine(e.name, e.data)
		e.data = bytes.ReplaceAll(e.data, []byte(from), []byte(to))
		if e != record {
			record.data = bytes.Replace(record.data, []byte(before), []byte(recordLine(e.name, e.data)), 1)
		}
		return entries
	})
}

// without leaves an entry out.
func without(name string) func(*testing.T, *wheelTree) {
	return repacked(func(t *testing.T, entries []entry) []entry {
		t.Helper()
		at := indexOf(t, entries, name)
		return slices.Delete(entries, at, at+1)
	})
}

// TestValidatePyPI_TamperedWheels_EachRefused changes one thing at a time in
// the output of a build and wants it named, and nothing else.
func TestValidatePyPI_TamperedWheels_EachRefused(t *testing.T) {
	tree := newWheelTree(t, nil)
	if err := tree.validate(t, nil); err != nil {
		t.Fatalf("as built: %v", err)
	}
	if got := tree.stdout.String(); !strings.HasPrefix(got, "PyPI wheels 1.2.3:\n  jmrplens_arcane_mcp-1.2.3-") ||
		!strings.Contains(got, fmt.Sprintf("%s  %d bytes\n", filepath.Base(linuxWheel), len(tree.built[linuxWheel]))) ||
		!strings.HasSuffix(got, "\nvalidate-pypi: ok\n") || strings.Contains(got, "second build") {
		t.Errorf("printed %q", got)
	}
	notHeader := func(file, line string) string { return file + `: the line "` + line + `" is not a header` }
	linuxDigest := digestOf(tree.record.Assets["arcane-mcp-linux-amd64"])
	for _, c := range []struct {
		name   string
		tamper func(*testing.T, *wheelTree)
		wants  []string
	}{
		{"unverified", inManifest(`"verified": true`, `"verified": false`), []string{"not held to checksums.txt (--allow-unverified)"}},
		{"verified in another case", inManifest(`"verified": true`, `"verified": false, "Verified": true`), []string{"not held to checksums.txt (--allow-unverified)"}},
		{"verified left out", inManifest(`"verified": true,`, ""), []string{"not held to checksums.txt (--allow-unverified)"}},
		{"another asset", inManifest("arcane-mcp-linux-amd64", "other"), []string{"manifest.json lists [{File:"}},
		{"another tag", inManifest(`"tag": "manylinux`, `"tag": "linux`), []string{"manifest.json lists [{File:"}},
		{"another file", inManifest(`"file": "jmrplens`, `"file": "../jmrplens`), []string{"manifest.json lists [{File:../", "the build noted "}},
		{"another digest", inManifest(linuxDigest, "0"), []string{"the binary is sha256 " + linuxDigest + ", the build noted 0"}},
		{"no wheel noted", inManifest(`"wheels"`, `"others"`), append([]string{"manifest.json lists [], expected [{"}, slices.Repeat([]string{"the build noted "}, 6)...)},
		{"missing wheel", func(t *testing.T, tree *wheelTree) {
			t.Helper()
			if err := os.Remove(tree.repository(linuxWheel)); err != nil {
				t.Fatal(err)
			}
		}, []string{"wheels/ holds [", filepath.Base(linuxWheel) + " not found"}},
		{"stray file", func(t *testing.T, tree *wheelTree) {
			t.Helper()
			writeTestFile(t, tree.repository("out/wheels/stray.txt"), nil)
		}, []string{"wheels/ holds ["}},
		{"not a wheel", func(t *testing.T, tree *wheelTree) {
			t.Helper()
			writeTestFile(t, tree.repository(linuxWheel), []byte("x"))
		}, []string{"is not an archive: "}},

		{"another mode", repacked(func(t *testing.T, entries []entry) []entry {
			t.Helper()
			entries[indexOf(t, entries, "/WHEEL")].executable = true
			return entries
		}), []string{"dist-info/WHEEL has mode 100755 of system 3, expected 100644"}},
		{"no execute bit", repacked(func(t *testing.T, entries []entry) []entry {
			t.Helper()
			entries[indexOf(t, entries, "/arcane-mcp")].executable = false
			return entries
		}), []string{"/arcane-mcp has mode 100644 of system 3, expected 100755"}},
		{"another time", func(t *testing.T, tree *wheelTree) {
			t.Helper()
			data := bytes.Clone(tree.built[linuxWheel])
			data[bytes.LastIndex(data, []byte("PK\x01\x02"))+14]++
			writeTestFile(t, tree.repository(linuxWheel), data)
		}, []string{"RECORD has the date 0x0022"}},
		{"one more entry", repacked(func(_ *testing.T, entries []entry) []entry {
			return append(entries, entry{name: "extra"})
		}), []string{`"extra"], expected [`}},
		{"no binary", without("/arcane-mcp"), []string{"entries [", `/arcane-mcp,sha256=`}},
		{"no METADATA", without("/METADATA"), []string{"entries [", "/METADATA,sha256=", notHeader("METADATA", "")}},
		{"no WHEEL", without("/WHEEL"), []string{"entries [", "/WHEEL,sha256=", notHeader("WHEEL", "")}},
		{"another binary", replaced("/arcane-mcp", "\x7fELF", "\x7fELFx"), []string{"the binary is sha256 ", "the binary is "}},

		{"RECORD with its own digest", replaced("/RECORD", "RECORD,,", "RECORD,sha256=x,1"), []string{`RECORD lacks the line "jmrplens_arcane_mcp-1.2.3.dist-info/RECORD,,\n"`, `RECORD,sha256=x,1\n", which is no entry's`}},
		{"RECORD with another size", replaced("/RECORD", "WHEEL,sha256=", "WHEEL,sha512="), []string{"RECORD lacks the line ", "RECORD has the line "}},
		{"RECORD with a line more", replaced("/RECORD", "arcane_mcp/__init__.py", "x,,\narcane_mcp/__init__.py"), []string{`RECORD has the line "x,,\n"`}},
		{"RECORD with a line twice", replaced("/RECORD", "jmrplens_arcane_mcp-1.2.3.dist-info/RECORD,,\n", strings.Repeat("jmrplens_arcane_mcp-1.2.3.dist-info/RECORD,,\n", 2)), []string{"RECORD does not list each entry once and in their order"}},
		{"RECORD with no end", replaced("/RECORD", "RECORD,,\n", "RECORD,,"), []string{"RECORD lacks the line ", "RECORD has the line "}},

		{"purelib", replaced("/WHEEL", "Purelib: false", "Purelib: true"), []string{`WHEEL Root-Is-Purelib is ["true"], expected "false"`}},
		{"wheel version", replaced("/WHEEL", "Wheel-Version: 1.0", "Wheel-Version: 1.1"), []string{`WHEEL Wheel-Version is ["1.1"], expected "1.0"`}},
		{"tags", replaced("/WHEEL", "manylinux2014_x86_64", "manylinux2010_x86_64"), []string{`WHEEL has the tags ["py3-none-manylinux_2_17_x86_64" "py3-none-manylinux2010_x86_64"`}},
		{"no tag", replaced("/WHEEL", "Tag: ", "Label: "), []string{"WHEEL has the tags [], the file name says ["}},
		{"entry point", replaced("/entry_points.txt", "jmrplens-arcane-mcp =", "arcane-mcp ="), []string{`entry_points.txt is "[console_scripts]\narcane-mcp =`}},
		{"license", replaced("/licenses/LICENSE", "MIT", "BSD"), []string{"licenses/LICENSE is not the repository's"}},
		{"notices", replaced("/licenses/THIRD_PARTY_NOTICES", "stand-in", "altered"), []string{"licenses/THIRD_PARTY_NOTICES is not the release's"}},
		{"module version", replaced("/__init__.py", `"1.2.3"`, `"1.2.4"`), []string{"arcane_mcp.__version__ is not 1.2.3"}},
		{"module text", replaced("/__init__.py", `"""The arcane`, "\"\"\"\xffThe arcane"), []string{"arcane_mcp/__init__.py is not what a build writes"}},
		{"module to run", replaced("/__main__.py", "main()", "main() "), []string{"arcane_mcp/__main__.py is not what a build writes"}},
		{"summary", replaced("/METADATA", "Summary: MCP", "Summary: An MCP"), []string{"dist-info/METADATA is not what a build writes"}},
		{"METADATA not UTF-8", replaced("/METADATA", "Summary: MCP", "Summary: \xffMCP"), []string{"METADATA: it is not UTF-8"}},
		{"WHEEL not UTF-8", replaced("/WHEEL", "Generator: ", "Generator: \xff"), []string{"WHEEL: it is not UTF-8"}},

		{"name", replaced("/METADATA", "\nName: jmrplens-", "\nName: "), []string{`METADATA Name is ["arcane-mcp"], expected "jmrplens-arcane-mcp"`}},
		{"version", replaced("/METADATA", "\nVersion: 1.2.3\n", "\nVersion: 1.2.30\n"), []string{`METADATA Version is ["1.2.30"], expected "1.2.3"`}},
		{"version twice", replaced("/METADATA", "\nVersion: 1.2.3\n", "\nVersion: 1.2.3\nversion: 1.2.4\n"), []string{`METADATA Version is ["1.2.3" "1.2.4"], expected "1.2.3"`}},
		{"metadata version", replaced("/METADATA", "Metadata-Version: 2.4", "Metadata-Version: 2.1"), []string{`METADATA Metadata-Version is ["2.1"], expected "2.4"`}},
		{"license expression", replaced("/METADATA", "License-Expression: BSD-3-Clause", "License-Expression: BSD-3-Clause OR MIT"), []string{`METADATA License-Expression is ["BSD-3-Clause OR MIT"], expected "BSD-3-Clause"`}},
		{"Python", replaced("/METADATA", "Requires-Python: >=3.9", "Requires-Python: >=3"), []string{`METADATA Requires-Python is [">=3"], expected ">=3.9"`}},
		{"description type", replaced("/METADATA", "text/markdown", "text/plain"), []string{`METADATA Description-Content-Type is ["text/plain"], expected "text/markdown"`}},
		{"old license", replaced("/METADATA", "\nVersion:", "\nLicense: MIT\nVersion:"), []string{"METADATA has the old License field"}},
		{"old license in lower case", replaced("/METADATA", "\nVersion:", "\nlicense: MIT\nVersion:"), []string{"METADATA has the old License field"}},
		{"old license on two lines", replaced("/METADATA", "\nVersion:", "\nLicense:\n MIT\nVersion:"), []string{notHeader("METADATA", "License:")}},
		{"a header of two lines", replaced("/METADATA", "License-Expression: BSD-3-Clause\n", "License-Expression: BSD-3-Clause\n OR MIT\n"), []string{notHeader("METADATA", " OR MIT")}},
		{"a header after a carriage return", replaced("/METADATA", "Name: ", "Summary: x\rLicense: MIT\nName: "), []string{notHeader("METADATA", `Summary: x\rLicense: MIT`)}},
		{"license classifier", replaced("/METADATA", "Environment :: Console", "License :: OSI Approved :: MIT License"), []string{`METADATA has the classifier "License :: OSI Approved :: MIT License"`}},
		{"license classifier after two spaces", replaced("/METADATA", "Classifier: Environment", "Classifier:  License :: x\nClassifier: Environment"), []string{notHeader("METADATA", "Classifier:  License :: x")}},
		{"a space after a header", replaced("/METADATA", "Classifier: Environment :: Console", "Classifier: Environment :: Console "), []string{notHeader("METADATA", "Classifier: Environment :: Console ")}},
		{"license files", replaced("/METADATA", "License-File: LICENSE\n", ""), []string{`METADATA License-File is ["THIRD_PARTY_NOTICES"], expected ["LICENSE" "THIRD_PARTY_NOTICES"]`}},
		{"issue tracker", replaced("/METADATA", "Issues, https://github.com", "Issues, https://example.com"), []string{`METADATA Project-URL Issues is ["https://example.com/`}},
		{"an issue tracker more", replaced("/METADATA", "Project-URL: Issues, ", "Project-URL: Issues, x\nProject-URL: Issues, "), []string{`METADATA Project-URL Issues is ["x" "https://github.com/`}},
		{"an issue tracker without a space", replaced("/METADATA", "Project-URL: Issues, ", "Project-URL: Issues,x\nProject-URL: Issues, "), []string{`METADATA Project-URL Issues is ["x" "https://github.com/`}},
		{"an issue tracker with a space more", replaced("/METADATA", "Project-URL: Issues, ", "Project-URL: Issues , x\nProject-URL: Issues, "), []string{`METADATA Project-URL Issues is ["x" "https://github.com/`}},
		{"no URLs", replaced("/METADATA", "Project-URL: ", "URL: "), []string{"METADATA Project-URL Issues is []", "METADATA Project-URL Security is []", "METADATA Project-URL Repository is []"}},
		{"description", replaced("/METADATA", "\n# ", "\n## "), []string{"the description is not pypi/README.md"}},
		{"description without the line", replaced("/METADATA", "\nmcp-name: ", "\nname: "), []string{"the description is not pypi/README.md", "the description lacks the line 'mcp-name: io.github.jmrplens/arcane-mcp'"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			expectRefusal(t, c.name, tree.validate(t, c.tamper), c.wants...)
			if strings.Contains(tree.stdout.String(), "ok") || strings.Contains(tree.stdout.String(), "twine") {
				t.Errorf("printed %q", tree.stdout)
			}
		})
	}
}

// TestValidatePyPI_Archives_AsABuildWritesThem changes the bytes of a wheel
// around its entries, which stay the same.
func TestValidatePyPI_Archives_AsABuildWritesThem(t *testing.T) {
	tree := newWheelTree(t, nil)
	for name, data := range damaged(tree.built[linuxWheel]) {
		expectRefusal(t, name, tree.validate(t, func(t *testing.T, tree *wheelTree) {
			t.Helper()
			writeTestFile(t, tree.repository(linuxWheel), data)
		}), filepath.Base(linuxWheel)+": its bytes are not those a build writes for its entries")
	}
	// The wheels up to v3.1.0 name the script that made them.
	expectRefusal(t, "another generator", tree.validate(t, replaced("/WHEEL", "arcane-mcp release_packages", "arcane-mcp scripts/build_pypi.py")))
}

// TestValidatePyPI_CommandLine_HeldToIt has the refusals that stop at once,
// and the version that was asked for.
func TestValidatePyPI_CommandLine_HeldToIt(t *testing.T) {
	tree := newWheelTree(t, nil)
	outside := resolvedDir(t)
	version := func(value string) func(*testing.T, *wheelTree) {
		return inManifest(`"version": "1.2.3"`, `"version": `+value)
	}
	gone := func(path string) func(*testing.T, *wheelTree) {
		return func(t *testing.T, tree *wheelTree) {
			t.Helper()
			if err := os.Remove(tree.repository(path)); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				tree.record.layOut(t, tree.checkout, []change{{Path: "THIRD_PARTY_NOTICES", Data: tree.record.Assets["THIRD_PARTY_NOTICES"]}})
			})
		}
	}
	for _, c := range []struct {
		name   string
		tamper func(*testing.T, *wheelTree)
		args   []string
		want   string
	}{
		{"the version", nil, []string{"--version", "1.2.3"}, ""},
		{"another version", nil, []string{"--version", "1.2.4"}, `the wheels are 1.2.3, expected "1.2.4"`},
		{"an empty version", nil, []string{"--version", ""}, `the wheels are 1.2.3, expected ""`},
		{"an option as the version", version(`"--help"`), nil, `the version of manifest.json is "--help", not X.Y.Z`},
		{"half a version", version(`"1.2"`), nil, `the version of manifest.json is "1.2", not X.Y.Z`},
		{"no version", version("null"), nil, `the version of manifest.json is "", not X.Y.Z`},
		{"a number as the version", version("3"), nil, "manifest.json is not the manifest of a build: "},
		{"no manifest", gone("out/manifest.json"), nil, "manifest.json not found"},
		{"no README", gone("pypi/README.md"), nil, "README.md not found"},
		{"no license", gone("LICENSE"), nil, "LICENSE not found"},
		{"no notices", gone("THIRD_PARTY_NOTICES"), nil, "THIRD_PARTY_NOTICES not found"},
		{"the release's notices", gone("dist/THIRD_PARTY_NOTICES"), []string{"--binaries", "dist"}, filepath.Join("dist", "THIRD_PARTY_NOTICES") + " not found"},
		{"another argument", nil, []string{"more"}, "2 arguments that are not options, want 1"},
		{"binaries outside", nil, []string{"--binaries", outside}, "is outside the directories it may use"},
	} {
		t.Run(c.name, func(t *testing.T) {
			var wants []string
			if c.want != "" {
				wants = []string{c.want}
			}
			expectRefusal(t, c.name, tree.validate(t, c.tamper, c.args...), wants...)
		})
	}
	expectRefusal(t, "wheels outside", runValidatePyPI(t.Context(), tree.call, []string{outside}), "is outside the directories it may use")
	tree.checkout = ""
	expectRefusal(t, "no checkout", runValidatePyPI(t.Context(), tree.call, []string{"out"}), "is not in a checkout of arcane-mcp")
}

// TestValidatePyPI_LinkedWheel_Refused: a wheel that is a link to another
// directory would take what is there to twine and to pip.
func TestValidatePyPI_LinkedWheel_Refused(t *testing.T) {
	tree := newWheelTree(t, nil)
	err := tree.validate(t, func(t *testing.T, tree *wheelTree) {
		t.Helper()
		elsewhere := filepath.Join(resolvedDir(t), "a.whl")
		writeTestFile(t, elsewhere, tree.built[linuxWheel])
		if err := os.Remove(tree.repository(linuxWheel)); err != nil {
			t.Fatal(err)
		}
		symlink(t, elsewhere, tree.repository(linuxWheel))
	})
	expectRefusal(t, "a link", err, "is outside the directories it may use")
}

// TestValidatePyPI_Binaries_HeldToThem compares the wheels with the release's
// assets, and with a second build from them.
func TestValidatePyPI_Binaries_HeldToThem(t *testing.T) {
	tree := newWheelTree(t, nil)
	const second = "  a second build from the same binaries is byte-identical\n"
	expectRefusal(t, "as built", tree.validate(t, nil, "--binaries", "dist"))
	if got := tree.stdout.String(); strings.Count(got, second) != 1 {
		t.Errorf("printed %q", got)
	}
	expectRefusal(t, "another build", tree.validate(t, func(t *testing.T, tree *wheelTree) {
		t.Helper()
		writeTestFile(t, tree.repository(linuxWheel), otherCompression(t, tree.built[linuxWheel], "/WHEEL"))
	}, "--binaries", "dist"), "a second build from the same binaries differs")

	asset, sums := tree.repository("dist/arcane-mcp-linux-amd64"), tree.repository("dist/checksums.txt")
	writeTestFile(t, asset, []byte("x"))
	expectRefusal(t, "another asset", tree.validate(t, nil, "--binaries", "dist"), "the binary is not the release asset arcane-mcp-linux-amd64")
	writeTestFile(t, asset, tree.record.Assets["arcane-mcp-linux-amd64"])
	if err := os.Remove(sums); err != nil {
		t.Fatal(err)
	}
	expectRefusal(t, "no second build", tree.validate(t, nil, "--binaries", "dist"),
		"a second build failed: "+sums+" not found: refusing unverified binaries (--allow-unverified)")
	if strings.Contains(tree.stdout.String(), "twine") {
		t.Errorf("twine was asked all the same: %q", tree.stdout)
	}
}

// TestValidatePyPI_BinaryOfAnotherTarget_Refused builds the wheels from
// binaries that checksums.txt lists and that are wrong for their tags.
func TestValidatePyPI_BinaryOfAnotherTarget_Refused(t *testing.T) {
	var record packagesRecord
	readRecord(t, "build_packages.json", &record)
	dynamic := binaryFor(t, &record, "arcane-mcp-linux-amd64")
	binary.LittleEndian.PutUint32(dynamic[64:], 3) // PT_INTERP
	newer := binaryFor(t, &record, "arcane-mcp-darwin-arm64")
	binary.LittleEndian.PutUint32(newer[44:], 99<<16) // the minimum in LC_BUILD_VERSION
	for _, c := range []struct {
		name, asset string
		data        []byte
		want        string
	}{
		{"dynamic", "arcane-mcp-linux-amd64", dynamic, "dynamically linked (PT_INTERP)"},
		{"another Linux CPU", "arcane-mcp-linux-arm64", record.Assets["arcane-mcp-linux-amd64"], "the binary is for linux/amd64, the package for linux/arm64"},
		{"a newer macOS", "arcane-mcp-darwin-arm64", newer, `the binary says "99.0" is the oldest macOS`},
		{"another Windows CPU", "arcane-mcp-windows-arm64.exe", record.Assets["arcane-mcp-windows-amd64.exe"], "the binary is for windows/amd64, the package for windows/arm64"},
		{"a script", "arcane-mcp-darwin-amd64", []byte("#!/bin/sh\n"), "the binary is not an ELF, 64-bit Mach-O or PE file"},
	} {
		t.Run(c.name, func(t *testing.T) {
			tree := newWheelTree(t, map[string][]byte{c.asset: c.data})
			expectRefusal(t, c.name, tree.validate(t, nil, "--binaries", "dist"), c.want)
		})
	}
}

// TestValidatePyPI_Twine_AskedWhenThere runs the check of twine with each
// answer. The smoke test runs only after a good one.
func TestValidatePyPI_Twine_AskedWhenThere(t *testing.T) {
	tree := newWheelTree(t, nil)
	const ran = "smoke test skipped: no wheel for "
	for _, c := range []struct {
		tool, mode, printed, problem string
	}{
		{"python3", "twine", "  twine check --strict: passed\n", ""},
		{"python", "twine", "  twine check --strict: passed\n", ""},
		{"python3", "", "  twine is not installed here: twine check skipped (scripts/upload-pypi.sh runs its own)\n", ""},
		{"python3", "old", "  there is no Python 3 here: twine check skipped (scripts/upload-pypi.sh runs its own)\n", ""},
		{"uv", "", "  there is no Python 3 here: twine check skipped", ""},
		{"python3", "broken", "", "looking for twine failed: exit status 1: no importlib"},
		{"python3", "twine refuses", "", "twine check --strict failed: exit status 3\nbad wheel, 6 arguments"},
	} {
		t.Run(c.tool+" "+c.mode, func(t *testing.T) {
			toolPath(t, c.tool)
			t.Setenv(standInPython, c.mode)
			var wants []string
			if c.problem != "" {
				wants = []string{c.problem}
			}
			expectRefusal(t, c.mode, tree.validate(t, nil), wants...)
			if got := tree.stdout.String(); !strings.Contains(got, c.printed) || c.printed == "" && strings.Contains(got, "twine") {
				t.Errorf("printed %q, want %q", got, c.printed)
			}
			if strings.Contains(tree.stdout.String(), ran) {
				t.Error("a smoke test ran that nobody asked for")
			}
		})
	}
}

// TestValidatePyPI_Smoke_OnlyWhenAskedAndGood: with --smoke the wheel of this
// system is installed, after everything else has passed.
func TestValidatePyPI_Smoke_OnlyWhenAskedAndGood(t *testing.T) {
	if _, found := releasetargets.For(runtime.GOOS, runtime.GOARCH); !found {
		t.Skip("the release has no binary for this system")
	}
	tree := newWheelTree(t, nil)
	toolPath(t, "python3")
	t.Setenv(standInPython, "no venv")
	expectRefusal(t, "not asked for", tree.validate(t, nil))
	const wanted = "making a virtual environment failed: exit status 1\nensurepip is not available"
	expectRefusal(t, "asked for", tree.validate(t, nil, "--smoke"), wanted)
	expectRefusal(t, "wrong wheels", tree.validate(t, nil, "--smoke", "--version", "1.2.4"), "the wheels are 1.2.3, expected")
	toolPath(t)
	expectRefusal(t, "no Python", tree.validate(t, nil, "--smoke"), "--smoke needs a Python 3, and none of [[")
}

// smokeTest is a validation of six wheels whose commands are stand-ins. It
// is of the system goos on amd64.
func smokeTest(t *testing.T, goos string) (v *wheelsValidation, printed *bytes.Buffer, wheels []string) {
	t.Helper()
	plain, printed := newTestValidation()
	plain.goos, plain.goarch = goos, "amd64"
	v = &wheelsValidation{validation: plain, noted: map[string]string{}}
	target, _ := releasetargets.For(goos, "amd64")
	v.noted[wheelFile("1.2.3", target)] = digestOf(standin.Binary(t))
	for _, name := range v.files() {
		wheels = append(wheels, filepath.Join(t.TempDir(), name))
	}
	return v, printed, wheels
}

// TestSmoke_StandInTools_EveryCommandRuns runs the smoke test with a stand-in
// Python and uv, for the layout of an environment on each system.
func TestSmoke_StandInTools_EveryCommandRuns(t *testing.T) {
	for _, goos := range []string{"linux", "windows"} {
		if goos != runtime.GOOS && runtime.GOOS == "windows" {
			continue // Windows starts no program without .exe
		}
		t.Run(goos, func(t *testing.T) {
			toolPath(t, "python3", "uv")
			tmp := t.TempDir()
			for _, name := range []string{"TMPDIR", "TMP", "TEMP"} {
				t.Setenv(name, tmp)
			}
			v, printed, wheels := smokeTest(t, goos)
			v.python = v.findPython(t.Context())
			v.smoke(t.Context(), wheels)
			expectProblems(t, goos, v.validation)
			const want = `  arcane-mcp --version: arcane-mcp 1.2.3 (abc, today)
  jmrplens-arcane-mcp --version: arcane-mcp 1.2.3 (abc, today)
  python -m arcane_mcp --version: arcane-mcp 1.2.3 (abc, today)
  arcane-mcp: initialize and tools/list: arcane-mcp 1.2.3, 2 tools
  jmrplens-arcane-mcp: initialize and tools/list: arcane-mcp 1.2.3, 2 tools
  uvx --offline --from <wheel> arcane-mcp --version: arcane-mcp 1.2.3 (arcane-mcp)
  uvx --offline --from <wheel> jmrplens-arcane-mcp --version: arcane-mcp 1.2.3 (jmrplens-arcane-mcp)
`
			if printed.String() != want {
				t.Errorf("printed\n%s\nwant\n%s", printed, want)
			}
			if left, err := os.ReadDir(tmp); err != nil || len(left) != 0 {
				t.Errorf("the environment is still there: %v, %v", left, err)
			}
		})
	}
}

// TestSmoke_WhatGoesWrong_Named has each step of the smoke test fail.
func TestSmoke_WhatGoesWrong_Named(t *testing.T) {
	versions := func(problem string) []string { return slices.Repeat([]string{problem}, 3) }
	for _, c := range []struct {
		python, server string
		problems       []string
	}{
		{"no venv", "", []string{"making a virtual environment failed: exit status 1\nensurepip is not available"}},
		{"pip fails", "", []string{"pip install failed: exit status 1: no 1 wheels"}},
		{"no command", "", []string{"no arcane-mcp"}},
		{"no launcher", "", []string{"no jmrplens-arcane-mcp"}},
		{"", "no-version", versions(`--version printed "segmentation fault"`)},
		{"", "old-server", []string{`arcane-mcp: initialize answered the server "arcane-mcp" "1.2.2"`, `jmrplens-arcane-mcp: initialize answered the server "arcane-mcp" "1.2.2"`}},
		{"", "one-tool", []string{`arcane-mcp: tools/list answered ["arcane_find_action"]`, `jmrplens-arcane-mcp: tools/list answered ["arcane_find_action"]`}},
		{"", "old uv", []string{"uvx --offline --from <wheel> arcane-mcp --version failed: exit status 2: no such wheel", "uvx --offline --from <wheel> jmrplens-arcane-mcp --version failed: "}},
	} {
		t.Run(c.python+c.server, func(t *testing.T) {
			toolPath(t, "python3", "uv")
			t.Setenv(standInPython, c.python)
			t.Setenv(standInMode, c.server)
			v, printed, wheels := smokeTest(t, map[bool]string{true: "windows", false: "linux"}[runtime.GOOS == "windows"])
			v.python = []string{"python3"}
			v.smoke(t.Context(), wheels)
			expectProblems(t, c.python+c.server, v.validation, c.problems...)
			if c.python != "" && printed.Len() != 0 {
				t.Errorf("it went on: %q", printed)
			}
		})
	}
}

// TestSmoke_Installed_IsTheReleaseBinary: a command that works and is not the
// binary the build noted is refused.
func TestSmoke_Installed_IsTheReleaseBinary(t *testing.T) {
	toolPath(t, "python3")
	v, printed, wheels := smokeTest(t, map[bool]string{true: "windows", false: "linux"}[runtime.GOOS == "windows"])
	for name := range v.noted {
		v.noted[name] = "0"
	}
	v.python = []string{"python3"}
	v.smoke(t.Context(), wheels)
	expectProblems(t, "another digest", v.validation, "is not the release binary")
	if !strings.HasSuffix(printed.String(), "  uv is not on PATH: uvx check skipped\n") {
		t.Errorf("printed %q", printed)
	}
}

// TestSmoke_WheelOfThisSystem_Chosen: each system gets its own wheel, and one
// without a wheel gets none.
func TestSmoke_WheelOfThisSystem_Chosen(t *testing.T) {
	toolPath(t, "python3")
	t.Setenv(standInPython, "pip fails")
	v, printed, wheels := smokeTest(t, runtime.GOOS)
	v.goarch = "riscv64"
	v.smoke(t.Context(), wheels)
	expectProblems(t, "riscv64", v.validation)
	if want := "  smoke test skipped: no wheel for " + runtime.GOOS + "/riscv64\n"; printed.String() != want {
		t.Errorf("printed %q, want %q", printed, want)
	}
	missing := filepath.Join(t.TempDir(), "missing")
	for _, name := range []string{"TMPDIR", "TMP", "TEMP"} {
		t.Setenv(name, missing)
	}
	v.goarch, v.python = "amd64", []string{"python3"}
	if _, found := releasetargets.For(v.goos, v.goarch); !found {
		t.Skip("the release has no binary for this system")
	}
	v.smoke(t.Context(), wheels)
	expectProblems(t, "no temporary directory", v.validation, "the smoke test has no directory: ")
}

// TestFindPython_Commands_FirstThatIsOne: Windows has a third command, which
// takes the version it has to start.
func TestFindPython_Commands_FirstThatIsOne(t *testing.T) {
	v, _, _ := smokeTest(t, "linux")
	for _, c := range []struct {
		goos, tools, want string
	}{
		{"linux", "python3 python py", "python3"},
		{"linux", "python py", "python"},
		{"linux", "py", ""},
		{"windows", "python py", "python"},
		{"windows", "py", "py -3"},
		{"windows", "", ""},
	} {
		toolPath(t, strings.Fields(c.tools)...)
		v.goos = c.goos
		if got := v.findPython(t.Context()); strings.Join(got, " ") != c.want {
			t.Errorf("%s with %q: %q, want %q", c.goos, c.tools, got, c.want)
		}
	}
}

// TestSmoke_RealPip_InstallsTheWheel builds the wheel of this system with a
// stand-in server in it, and lets the Python on PATH install it: pip has to
// find the wheel right for the system, set the execute bit and write the
// launcher, and the module has to find the binary.
func TestSmoke_RealPip_InstallsTheWheel(t *testing.T) {
	target, found := releasetargets.For(runtime.GOOS, runtime.GOARCH)
	if !found {
		t.Skip("the release has no binary for this system")
	}
	v, printed, wheels := smokeTest(t, runtime.GOOS)
	v.goarch = runtime.GOARCH
	v.python = v.findPython(t.Context())
	if v.python == nil {
		t.Skip("there is no Python 3 on PATH")
	}
	if _, err := v.output(t.Context(), append(slices.Clone(v.python), "-c", "import ensurepip, venv"), nil); err != nil {
		t.Skipf("this Python makes no virtual environment: %v", err)
	}
	server := standin.Binary(t)
	v.noted[wheelFile("1.2.3", target)] = digestOf(server)
	wheel := wheels[slices.Index(releasetargets.All(), target)]
	files := releaseFiles{license: []byte("license"), notices: []byte("notices")}
	if err := writePackage(wheel, wheelEntries("1.2.3", "readme\n", files, releaseBinary{Target: target, data: server})); err != nil {
		t.Fatal(err)
	}
	tools := t.TempDir()
	writeStandIn(t, tools, "uv")
	t.Setenv("PATH", tools+string(filepath.ListSeparator)+os.Getenv("PATH"))
	v.smoke(t.Context(), wheels)
	expectProblems(t, "real pip", v.validation)
	if got := printed.String(); strings.Count(got, "\n") != 7 || !strings.Contains(got, "  python -m arcane_mcp --version: arcane-mcp 1.2.3 (abc, today)\n") {
		t.Errorf("printed %q", got)
	}
}
