// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package release

import (
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// pathArguments maps each Python script that takes a path to its arguments,
// given as Python: V is a path the script may use and X the one it must
// refuse. There is one entry for each path a script takes.
const pathArguments = `
REFUSED = {
    "build_pypi": ["--binaries X --version 1.2.3 --out V", "--binaries V --version 1.2.3 --out X"],
    "build_nuget": ["--binaries X --version 1.2.3 --out V", "--binaries V --version 1.2.3 --out X"],
    "build_winget": ["--checksums X --version 1.2.3 --out V", "--checksums V --version 1.2.3 --out X"],
    "release_provenance": ["write X", "check X", "write V --bundle X", "write V --bundle V --bundle X"],
    "validate_pypi": ["X", "V --binaries X"],
    "validate_nuget": ["X", "V --binaries X"],
    "verify_published": ["1.2.3 X", "1.2.3 V --npm-sha256 X", "1.2.3 V --wheels-sha256 X",
                         "1.2.3 V --packages-sha256 X", "1.2.3 V --mcpb-dir X"],
    "fake_registries": ["--release X", "--npm X", "--pypi X", "--nuget X"],
    "coverage-mutants-hand": ["--pkg ./pkg --report X"],
}
`

// TestScriptArgs_AllowedPath_HeldToTheDirectories gives the check of a path
// each directory a script may use, each way of naming a path in one, and the
// paths next to them that it must refuse.
func TestScriptArgs_AllowedPath_HeldToTheDirectories(t *testing.T) {
	runPython(t, `
import script_args as s, tempfile
tmp = sys.argv[1]
names = ("checkout", "work", "temp", "runner")
for name in (*names, "other", *(name + "-2" for name in names)):
    os.makedirs(os.path.join(tmp, name, "in"))
checkout, work, temp, runner, other = (os.path.join(tmp, name) for name in (*names, "other"))
s.ROOT, tempfile.tempdir, os.environ["RUNNER_TEMP"] = checkout, temp, runner
os.chdir(work)

def allowed(path, call=s.allowed_path):
    got = []
    code, said = run(s, call=lambda: got.append(call(path)))
    return got[0] if (code, said) == (0, "") else (code, said)

def refused(path, *directories):
    return 2, (f"script_args: {path!r} is outside the directories it may use: {', '.join(directories)}. "
               "Run it from the directory that holds the path\n")

for name in names:
    directory = os.path.join(tmp, name)
    equal(name, allowed(directory), directory)
    equal("in " + name, allowed(os.path.join(directory, "in")), os.path.join(directory, "in"))
    equal("not made yet in " + name, allowed(os.path.join(directory, "new", "file")), os.path.join(directory, "new", "file"))
    # Its name opens with the directory's, and it is another one.
    beside = directory + "-2"
    equal("beside " + name, allowed(beside), refused(beside, checkout, work, temp, runner))
equal("relative", allowed("in"), os.path.join(work, "in"))
equal("the working directory", allowed("."), work)
equal("up and back", allowed(os.path.join("..", "temp", "in")), os.path.join(temp, "in"))
for path in (other, os.path.join("..", "other", "file"), os.path.join(temp, "..", "other"), "..", os.path.abspath(os.sep)):
    equal("outside " + path, allowed(path), refused(path, checkout, work, temp, runner))

# An option that is left out, or empty.
for path in (None, ""):
    equal(f"option {path!r}", allowed(path, s.optional_path), None)
equal("option", allowed("in", s.optional_path), os.path.join(work, "in"))
equal("option outside", allowed(other, s.optional_path), refused(other, checkout, work, temp, runner))

# Each directory once, and RUNNER_TEMP only where it is set.
for value in (None, ""):
    os.environ.pop("RUNNER_TEMP", None)
    if value is not None:
        os.environ["RUNNER_TEMP"] = value
    equal(f"RUNNER_TEMP {value!r}", allowed(runner), refused(runner, checkout, work, temp))
s.ROOT = work
equal("from the checkout", allowed(other), refused(other, work, temp))

# Links: where they lead is what counts, whichever name is given.
if os.name != "nt":
    os.symlink(other, os.path.join(work, "out"))
    os.symlink(temp, os.path.join(other, "back"))
    equal("a link out", allowed("out"), refused("out", work, temp))
    equal("through a link out", allowed("out/in"), refused("out/in", work, temp))
    equal("a link back", allowed(os.path.join(other, "back", "in")), os.path.join(temp, "in"))
    # As /tmp and TMPDIR on macOS.
    os.symlink(temp, os.path.join(tmp, "link"))
    tempfile.tempdir = os.path.join(tmp, "link")
    for directory in (temp, tempfile.tempdir):
        equal("temporary directory as " + directory, allowed(os.path.join(directory, "in")), os.path.join(temp, "in"))
    equal("a new line", allowed("in\nto"), (2, "script_args: " + repr(os.path.join(work, "in\nto")) + " has a control character\n"))

# From the root of the file system everything is below it.
os.chdir(os.sep)
equal("from the root", allowed(other), other)
equal("the root", allowed(os.sep), os.path.abspath(os.sep))
os.chdir(tmp)
`, t.TempDir())
}

// TestScriptArgs_Matched_WholeValueOrNone holds the patterns of a value that
// goes into a command or a path to matching all of it.
func TestScriptArgs_Matched_WholeValueOrNone(t *testing.T) {
	runPython(t, `
import script_args as s
for pattern, good, bad in (
        (s.VERSION, ("0.0.0", "1.2.3", "10.20.30"),
         ("", "1.2", "1.2.3.4", "v1.2.3", "1.2.3-rc.1", "01.2.3", "1.02.3", "1.2.03", "1.2.3\n", " 1.2.3", "1x2.3", "1.2x3", "1\u0661.2.3", "--out=1.2.3")),
        (s.COMMIT, ("0123456789" * 4, "abcdef" * 6 + "0000"),
         ("", "main", "0" * 39, "0" * 41, "0" * 40 + "\n", "A" * 40, "g" * 40, "--" + "0" * 40)),
        (s.ABSOLUTE, ("/", "/a b/\u00e9", "C:\\a", "d:/a", "\\\\server\\share"),
         ("", "a", "-a", "--a=/b", "C:a", "C/a", "CC:\\a", "1:\\a", "/a\n", "/\x00", "/\x1fa", "/a\x7f", " /a"))):
    for value in good:
        equal(f"{value!r}", s.matched(pattern, value), value)
    for value in bad:
        equal(f"{value!r}", s.matched(pattern, value), None)
for value in (None, 3, ["1.2.3"], b"1.2.3"):
    equal(f"{value!r}", s.matched(s.VERSION, value), None)

# A refusal goes to stderr, under the name of the script that was started.
sys.argv[0] = os.path.join("scripts", "build_pypi.py")
with contextlib.redirect_stderr(io.StringIO()) as err:
    equal("status", s.refusal("no"), 2)
equal("message", err.getvalue(), "build_pypi: no\n")
`)
}

// TestScriptArgs_EveryScript_RefusesAPathOutside gives each script a path
// outside for each one it takes, with good values for the others. The path is
// a directory of the test, never a real one such as the root: some scripts
// empty their output first, so the day a check is missing it must be lost.
func TestScriptArgs_EveryScript_RefusesAPathOutside(t *testing.T) {
	runPython(t, pathArguments+`
import tempfile
inside, outside = (os.path.join(sys.argv[1], name) for name in ("inside", "outside"))
os.mkdir(inside)
os.mkdir(outside)
tempfile.tempdir = os.environ["RUNNER_TEMP"] = inside
for script, calls in REFUSED.items():
    spec = importlib.util.spec_from_file_location(script, f"scripts/{script}.py")
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    for call in calls:
        argv = [{"X": outside, "V": inside}.get(word, word) for word in call.split()]
        code, said = run(module, *argv)
        equal(f"{script} {call}", (code, said), (2, (
            f"{script}: {outside!r} is outside the directories it may use: {os.path.realpath('.')}, {inside}. "
            "Run it from the directory that holds the path\n")))
equal("nothing was written", (os.listdir(inside), os.listdir(outside)), ([], []))
`, t.TempDir())
}

// TestScriptArgs_EveryScript_StartsFromAnotherDirectory starts each script
// from another directory, as make verify-published does: it has to find
// script_args.py, and to leave no __pycache__ beside it.
func TestScriptArgs_EveryScript_StartsFromAnotherDirectory(t *testing.T) {
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 is not on PATH")
	}
	scripts, err := filepath.Glob(filepath.Join(absolute(t, root), "scripts", "*.py"))
	if err != nil || len(scripts) == 0 {
		t.Fatalf("scripts: %v (%v)", scripts, err)
	}
	// Python writes here what it would write to a __pycache__.
	cache := t.TempDir()
	for _, script := range scripts {
		name := strings.TrimSuffix(filepath.Base(script), ".py")
		if name == "script_args" {
			continue
		}
		if !strings.Contains(pathArguments, `"`+name+`": [`) {
			t.Errorf("%s.py is not in pathArguments: list each path it takes", name)
		}
		cmd := exec.CommandContext(t.Context(), python, script, "--help")
		cmd.Dir = t.TempDir()
		cmd.Env = append(os.Environ(), "PYTHONPYCACHEPREFIX="+cache)
		if b, runErr := cmd.CombinedOutput(); runErr != nil || !strings.Contains(string(b), "usage: "+name+".py ") {
			t.Errorf("%s: %v\n%s", name, runErr, b)
		}
	}
	err = filepath.WalkDir(cache, func(path string, _ fs.DirEntry, walkErr error) error {
		if strings.HasPrefix(filepath.Base(path), "script_args.") {
			t.Errorf("a script left %s", filepath.Base(path))
		}
		return walkErr
	})
	if err != nil {
		t.Error(err)
	}
}
