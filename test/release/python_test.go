// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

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
import contextlib, importlib.util, io, json, os, shutil, struct, sys, zipfile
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
    if hasattr(module, "problems"):
        module.problems.clear()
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

def repack(path, edit=None, info=None):
    """Rewrites an archive: edit(name, data) gives an entry's new data, or
    None to leave it out, and info(ZipInfo) changes its header."""
    with zipfile.ZipFile(path) as zf:
        entries = [(i, zf.read(i.filename)) for i in zf.infolist()]
    with zipfile.ZipFile(path, "w") as zf:
        for i, data in entries:
            data = edit(i.filename, data) if edit else data
            if data is None:
                continue
            if info:
                info(i)
            zf.writestr(i, data, compress_type=zipfile.ZIP_DEFLATED, compresslevel=9)

def changed(name, old, new):
    """An edit that replaces old by new in the entries whose name ends in name."""
    def edit(entry, data):
        if not entry.endswith(name):
            return data
        assert old in data, f"{entry} has no {old!r}"
        return data.replace(old, new)
    return edit

def without(name):
    return lambda entry, data: None if entry.endswith(name) else data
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

// TestBuildScripts_WrongInputs_RefusedByName gives the PyPI, NuGet and winget
// builds what each has to refuse: a tree without checksums.txt, an asset it
// does not list or that is not there, a version that is not X.Y.Z, and a
// README or LICENSE without the line a registry looks for.
func TestBuildScripts_WrongInputs_RefusedByName(t *testing.T) {
	runPython(t, `
import build_nuget, build_pypi, build_winget
assets, tmp = sys.argv[1:3]
NOTICES, SUMS = "THIRD_PARTY_NOTICES", "checksums.txt"

def tree(name, source):
    path = os.path.join(tmp, name)
    shutil.copytree(source, path)
    return path

unlisted = tree("unlisted", assets)
with open(os.path.join(unlisted, SUMS)) as fh:
    kept = [line for line in fh if NOTICES not in line]
with open(os.path.join(unlisted, SUMS), "w") as fh:
    fh.writelines(["\n", "not a checksum\n", *kept])
absent = tree("absent", assets)
os.remove(os.path.join(absent, "arcane-mcp-linux-arm64"))
bare = tree("bare", assets)
os.remove(os.path.join(bare, SUMS))

# A root whose README names no MCP server and whose LICENSE no holder.
wrong = os.path.join(tmp, "root")
for channel in ("pypi", "nuget"):
    os.makedirs(os.path.join(wrong, channel))
    with open(os.path.join(wrong, channel, "README.md"), "w") as fh:
        fh.write("# No server\n")
with open(os.path.join(wrong, "LICENSE"), "w") as fh:
    fh.write("MIT\n")

out = os.path.join(tmp, "out")
for module, channel in ((build_pypi, "pypi"), (build_nuget, "nuget")):
    def build(binaries, version="1.2.3", *extra):
        return run(module, "--binaries", binaries, "--version", version, "--out", out, *extra)
    expect(channel + " version", build(assets, "1.2"), 1, "--version must be X.Y.Z, got '1.2'")
    expect(channel + " unlisted", build(unlisted), 1, NOTICES + " is not listed in " + os.path.join(unlisted, SUMS))
    expect(channel + " absent", build(absent), 1, os.path.join(absent, "arcane-mcp-linux-arm64") + " not found")
    expect(channel + " bare", build(bare), 1, "checksums.txt not found: refusing unverified binaries (--allow-unverified)")
    expect(channel + " unverified", build(bare, "1.2.3", "--allow-unverified"), 0, " in " + out)
    with open(os.path.join(out, "manifest.json")) as fh:
        equal(channel + " manifest", json.load(fh)["verified"], False)
    # The output directory is emptied first.
    stray = os.path.join(out, "stray")
    open(stray, "w").close()
    expect(channel + " verified", build(assets), 0)
    equal(channel + " stray", os.path.exists(stray), False)
    root, module.ROOT = module.ROOT, wrong
    expect(channel + " README", build(assets), 1, channel + "/README.md lacks the line 'mcp-name: io.github.jmrplens/arcane-mcp'")
    module.ROOT = root

root, build_nuget.ROOT = build_nuget.ROOT, wrong
expect("nuget LICENSE", run(build_nuget, call=build_nuget.copyright_line), 1, "LICENSE has no 'Copyright (c)' line")
build_nuget.ROOT = root
equal("nuget entry", run(build_nuget, call=lambda: build_nuget.mcp_server_json({"packages": []}, "1.2.3")),
      (1, "build_nuget: server.json must declare exactly one nuget package jmrplens-arcane-mcp"))
server = {"name": "n", "packages": [{"registryType": "nuget", "identifier": build_nuget.ID, "version": "0"}]}
equal("nuget entry with few fields", json.loads(build_nuget.mcp_server_json(server, "1.2.3")),
      {"name": "n", "version": "1.2.3", "packages": [{"registryType": "nuget", "identifier": build_nuget.ID, "version": "1.2.3"}]})

def winget(checksums, version="1.2.3"):
    return run(build_winget, "--checksums", checksums, "--version", version, "--out", out)
expect("winget version", winget(os.path.join(assets, SUMS), "v1.2.3"), 1, "--version must be X.Y.Z, got 'v1.2.3'")
shutil.rmtree(out)
expect("winget in a new output", winget(os.path.join(unlisted, SUMS)), 0, "jmrplens.arcane-mcp.installer.yaml")
open(os.path.join(out, "old"), "w").close()
expect("winget over an old output", winget(os.path.join(unlisted, SUMS)), 0, "jmrplens.arcane-mcp.installer.yaml")
equal("the old output is gone", os.listdir(out), ["manifests"])
root, build_winget.ROOT = build_winget.ROOT, wrong
expect("winget LICENSE", winget(os.path.join(assets, SUMS)), 1, "LICENSE has no Copyright line")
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
