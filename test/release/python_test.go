// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

package release

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// pythonPrelude opens each piece of Python the tests run: it finds the
// scripts, calls one's main() with arguments, and gathers what a case did not
// say, so that one run lists every failure.
const pythonPrelude = `
import contextlib, importlib.util, io, json, os, shutil, sys
sys.path.insert(0, "scripts")
# The directories of a test as the scripts name them: macOS has links in the
# path of its temporary directory, Windows a short name.
sys.argv[1:] = map(os.path.realpath, sys.argv[1:])
failures = []

def run(module, *argv, call=None):
    """The exit status of module.main() with argv (or of call), 0 when it
    returns none, and everything it printed or exited with."""
    out = io.StringIO()
    sys.argv = [module.__name__, *argv]
    with contextlib.redirect_stdout(out), contextlib.redirect_stderr(out):
        try:
            code = (call or module.main)() or 0
        except SystemExit as exc:
            code = exc.code or 0
    said = out.getvalue()
    if isinstance(code, str):
        code, said = 1, said + code
    return code, said

def expect(case, result, code, *texts):
    got, said = result
    if got != code:
        failures.append(f"{case}: exit {got}, want {code}: {said}")
    for text in texts:
        if text not in said:
            failures.append(f"{case}: does not say {text!r}: {said}")

def equal(case, got, want):
    if got != want:
        failures.append(f"{case}: {got!r}, want {want!r}")
`

// runPython runs code after pythonPrelude, from the repository's root, and
// fails the test with every failure the code gathered. The test is skipped
// where there is no python3.
func runPython(t *testing.T, code string, args ...string) {
	t.Helper()
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 is not on PATH")
	}
	cmd := exec.CommandContext(t.Context(), python, append([]string{"-c", pythonPrelude + code + `
print("\n".join(failures) or "every case held")
sys.exit(1 if failures else 0)
`}, args...)...)
	cmd.Dir = root
	cmd.Env = append(os.Environ(), "PYTHONDONTWRITEBYTECODE=1", "PYTHONIOENCODING=utf-8")
	if b, runErr := cmd.CombinedOutput(); runErr != nil || !strings.HasSuffix(strings.TrimSpace(string(b)), "every case held") {
		t.Errorf("%v\n%s", runErr, b)
	}
}

// absolute returns path, made absolute: the code runs in another directory.
func absolute(t *testing.T, path string) string {
	t.Helper()
	abs, err := filepath.Abs(path)
	if err != nil {
		t.Fatal(err)
	}
	return abs
}

// TestBuildWinget_WrongInputs_RefusedByName gives the winget build a version
// that is not X.Y.Z and a LICENSE without a holder, a checksums.txt with lines
// that are no checksums, and an output directory that is new or holds an old
// output.
func TestBuildWinget_WrongInputs_RefusedByName(t *testing.T) {
	runPython(t, `
import build_winget
assets, tmp = sys.argv[1:3]
good, odd, out = os.path.join(assets, "checksums.txt"), os.path.join(tmp, "checksums.txt"), os.path.join(tmp, "out")
with open(good) as fh, open(odd, "w") as copy:
    copy.writelines(["\n", "not a checksum\n", *(line for line in fh if "THIRD_PARTY_NOTICES" not in line)])
# A root whose LICENSE names no holder.
wrong = os.path.join(tmp, "root")
os.makedirs(wrong)
with open(os.path.join(wrong, "LICENSE"), "w") as fh:
    fh.write("MIT\n")

def winget(checksums, version="1.2.3"):
    return run(build_winget, "--checksums", checksums, "--version", version, "--out", out)
expect("version", winget(good, "v1.2.3"), 1, "--version must be X.Y.Z, got 'v1.2.3'")
expect("a new output", winget(odd), 0, "jmrplens.arcane-mcp.installer.yaml")
open(os.path.join(out, "old"), "w").close()
expect("over an old output", winget(odd), 0, "jmrplens.arcane-mcp.installer.yaml")
equal("the old output is gone", os.listdir(out), ["manifests"])
root, build_winget.ROOT = build_winget.ROOT, wrong
expect("LICENSE", winget(good), 1, "LICENSE has no Copyright line")
build_winget.ROOT = root
`, writeAssets(t, standIns(t)), t.TempDir())
}

// TestReleaseProvenance_Edges_Reported: an empty line is no entry, and a
// file two statements name is.
func TestReleaseProvenance_Edges_Reported(t *testing.T) {
	runPython(t, `
import release_provenance as p
tmp = sys.argv[1]
sums = "0" * 64 + "  a.txt"
with open(os.path.join(tmp, "checksums.txt"), "w") as fh:
    fh.write("\n" + sums + "\n\n")
pairs = [("0" * 64, "a.txt")]
equal("checksums.txt", p.read_checksums(tmp), pairs)
line = json.dumps(p.statement(pairs))
equal("empty lines", p.named_subjects("\n" + line + "\n \n"), pairs)
equal("twice", p.subject_problems(p.named_subjects(line + "\n" + line), pairs), ["a subject is named twice"])
for spacing in (" ", "   ", "\t"):
    with open(os.path.join(tmp, "checksums.txt"), "w") as fh:
        fh.write(sums.replace("  ", spacing) + "\n")
    expect(f"spacing {spacing!r}", run(p, call=lambda: p.main(["check", tmp])), 1, "checksums.txt:1: not '<sha256>  <name>'")
`, t.TempDir())
}
