// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package release

import "testing"

// releaseInPython builds the four channels of a release from the stand-in
// assets of argv[1] under argv[2], the npm tarballs by hand (no Node is
// needed), and serves them in this process. verify(*wrong, args=...) runs
// verify_published.py against them with each (path, change) of wrong applied
// to what is served: change gives the (status, body) of the answer it takes.
const releaseInPython = `
import base64, hashlib, tarfile
import build_nuget, build_pypi, fake_registries, release_provenance, verify_published as v
assets, tmp = sys.argv[1:3]
version, scope = "1.2.3", "@jmrp.io/arcane-mcp"
wheels, packages, npm, bundles = (os.path.join(tmp, d) for d in ("pypi/wheels", "nuget/packages", "npm", "bundles"))
for module, out in ((build_pypi, "pypi"), (build_nuget, "nuget")):
    expect("build " + out, run(module, "--binaries", assets, "--version", version, "--out", os.path.join(tmp, out)), 0)

def tarball(files):
    out = io.BytesIO()
    with tarfile.open(fileobj=out, mode="w:gz") as tar:
        for name, data in files.items():
            info = tarfile.TarInfo("package/" + name)
            info.size = len(data)
            tar.addfile(info, io.BytesIO(data))
        tar.addfile(tarfile.TarInfo("package/empty"))
        folder = tarfile.TarInfo("package/lib")
        folder.type = tarfile.DIRTYPE
        tar.addfile(folder)
    return out.getvalue()

def content(name, directory=assets):
    with open(os.path.join(directory, name), "rb") as fh:
        return fh.read()

os.makedirs(npm)
os.makedirs(bundles)
def npm_files(key, asset):
    exe = "arcane-mcp" + (".exe" if key.startswith("win32") else "")
    return {"package.json": json.dumps({"name": f"{scope}-{key}", "version": version}).encode(),
            exe: content(asset), v.NOTICES: content(v.NOTICES)}
launcher = {"name": scope, "version": version, "optionalDependencies": {f"{scope}-{k}": version for k in v.NPM_ASSETS}}
tarballs = {"": {"package.json": json.dumps(launcher).encode()}}
tarballs.update(("-" + k, npm_files(k, a)) for k, a in v.NPM_ASSETS.items())
for key, files in tarballs.items():
    with open(os.path.join(npm, f"jmrp.io-arcane-mcp{key}-{version}.tgz"), "wb") as fh:
        fh.write(tarball(files))
for directory in (assets, bundles):
    with open(os.path.join(directory, "arcane-mcp.mcpb"), "wb") as fh:
        fh.write(b"bundle")
release_provenance.write(assets, [])

def sums(directory):
    path = os.path.join(tmp, os.path.basename(directory) + ".sha256")
    with open(path, "w") as fh:
        fh.writelines(f"{hashlib.sha256(content(n, directory)).hexdigest()}  {n}\n" for n in sorted(os.listdir(directory)))
    return path
handoffs = ["--npm-sha256", sums(npm), "--wheels-sha256", sums(wheels), "--packages-sha256", sums(packages), "--mcpb-dir", bundles]

class Registries(fake_registries.Registries):
    wrong = ()
    def route(self, base, path):
        answer = super().route(base, path)
        for part, change in self.wrong:
            if part in path:
                answer = change(*answer)
        return answer
registries = Registries(assets, npm, wheels, packages, sign_nuget=True)
server, base = fake_registries.serve(registries)
checksums = os.path.join(assets, "checksums.txt")
urls = [f"--{c}-url={base}/{c}" for c in ("release", "npm", "pypi", "nuget")]

def verify(*wrong, args=handoffs, only=None, **kw):
    registries.wrong = wrong
    skipped = [f"--skip-{c}" for c in ("release", "npm", "pypi", "nuget") if only and c != only]
    argv = [version, checksums, *urls, "--retry-budget", "0", *skipped, *args]
    return run(v, call=lambda: v.main(argv, **kw))

missing = lambda status, body: (404, b"")
other = lambda status, body: (status, b"other")

def archive(edit=None, info=None):
    """An answer whose archive is edited."""
    def change(status, body):
        path = os.path.join(tmp, "served")
        with open(path, "wb") as fh:
            fh.write(body)
        repack(path, edit, info)
        return status, content("served", tmp)
    return change

def elsewhere(info):
    """Puts the binary in a folder no installer runs it from."""
    if info.filename.endswith("/arcane-mcp.exe"):
        info.filename = "other/arcane-mcp.exe"

def document(change):
    """An answer whose JSON is changed in place."""
    def edited(status, body):
        doc = json.loads(body)
        change(doc)
        return status, json.dumps(doc).encode()
    return edited
`

// TestVerifyPublished_ServedWrong_EachReported serves a release with one
// thing wrong at a time and wants verify_published.py to fail naming it.
func TestVerifyPublished_ServedWrong_EachReported(t *testing.T) {
	runPython(t, releaseInPython+`
expect("faithful", verify(), 0, "arcane-mcp.mcpb (the build's bundle)", "every channel serves what the release signed")
# Without the publishers' digests and the bundles, less is held.
expect("no handoff", verify(args=[]), 0, "every channel serves what the release signed", "names the 7 files")
expect("skipped", verify(only="release"), 0, "npm: skipped", "pypi: skipped", "nuget: skipped")

for channel, path, change, *want in (
        ("release", "/release/arcane-mcp-linux-amd64", missing, "release arcane-mcp-linux-amd64: ", "HTTP 404 (still failing after 1 attempt(s))"),
        ("release", "/release/arcane-mcp.mcpb", missing, "release arcane-mcp.mcpb: ", "HTTP 404"),
        ("release", "/release/arcane-mcp.mcpb", other, "release arcane-mcp.mcpb: served sha256 "),
        ("release", "intoto.jsonl", missing, "release arcane-mcp.intoto.jsonl: ", "HTTP 404"),
        ("release", "intoto.jsonl", other, "release arcane-mcp.intoto.jsonl: ", "not JSON"),
        ("npm", "/npm/", missing, "npm @jmrp.io/arcane-mcp: ", "npm @jmrp.io/arcane-mcp-win32-arm64: "),
        ("npm", "/npm/", other, "npm @jmrp.io/arcane-mcp: Expecting value"),
        ("npm", "/npm/", document(lambda d: d.pop("dist")), "npm @jmrp.io/arcane-mcp: 'dist'", "npm @jmrp.io/arcane-mcp-linux-x64: 'dist'"),
        ("npm", "/npm/", document(lambda d: d["dist"].pop("integrity")), "npm lists no sha512 integrity for "),
        ("npm", "/npm/", document(lambda d: d["dist"].update(integrity="sha512-x")), ", npm lists sha512-x"),
        ("npm", "/npm/", document(lambda d: d.pop("optionalDependencies", 0)), "optionalDependencies {}, want the six platform packages at 1.2.3"),
        ("npm", "arcane-mcp-linux-x64-1.2.3.tgz", other, "npm @jmrp.io/arcane-mcp-linux-x64: ", "publish-npm validated "),
        ("npm", "arcane-mcp-linux-x64-1.2.3.tgz", lambda *a: (200, tarball({})), "carries no arcane-mcp binary", "npm linux-x64: ", "carries no THIRD_PARTY_NOTICES"),
        ("npm", "arcane-mcp-linux-x64-1.2.3.tgz", lambda *a: (200, tarball({"arcane-mcp": b"x", v.NOTICES: b"y"})),
         "npm linux-x64: ", "npm linux-x64 notices: ", "but the signed checksums.txt says THIRD_PARTY_NOTICES is"),
        ("npm", "arcane-mcp-linux-x64-1.2.3.tgz", lambda *a: (200, tarball({"bin/arcane-mcp": content("arcane-mcp-linux-amd64"), "bin/" + v.NOTICES: content(v.NOTICES)})),
         "carries no arcane-mcp binary", "carries no THIRD_PARTY_NOTICES"),
        ("pypi", "/json", missing, "pypi: ", "HTTP 404"),
        ("pypi", "/json", other, "pypi: Expecting value"),
        ("pypi", "/json", document(lambda d: d["urls"].pop()), "pypi: no wheel for arcane-mcp-"),
        ("pypi", "/json", document(lambda d: d["urls"].append({"packagetype": "bdist_wheel", "filename": "x-any.whl"})), "pypi x-any.whl: no release target has this platform tag"),
        ("pypi", "/json", document(lambda d: d["urls"][0].pop("url")), ": 'url'"),
        ("pypi", "/json", document(lambda d: d["urls"][0].update(digests={"sha256": "0"})), "PyPI lists sha256 0, the downloaded file is "),
        ("pypi", "win_arm64.whl", missing, "pypi jmrplens_arcane_mcp-1.2.3-py3-none-win_arm64.whl: "),
        ("pypi", "win_arm64.whl", other, "win_arm64.whl: File is not a zip file"),
        ("pypi", "win_arm64.whl", archive(without(".exe")), "carries no binary under jmrplens_arcane_mcp-1.2.3.data/scripts/", "publish-pypi validated "),
        ("pypi", "win_arm64.whl", archive(info=elsewhere), "carries no binary under jmrplens_arcane_mcp-1.2.3.data/scripts/"),
        ("pypi", "win_arm64.whl", archive(without(v.NOTICES)), "pypi arcane-mcp-windows-arm64.exe: ", "carries no THIRD_PARTY_NOTICES"),
        ("nuget", "index.json", missing, "nuget jmrplens-arcane-mcp: ", "HTTP 404"),
        ("nuget", "index.json", other, "nuget jmrplens-arcane-mcp: Expecting value"),
        ("nuget", "index.json", document(lambda d: d["versions"].clear()), "nuget jmrplens-arcane-mcp: 1.2.3 is not listed (after 1 attempt(s))"),
        ("nuget", "win-x64.1.2.3.nupkg", missing, "nuget jmrplens-arcane-mcp.win-x64: "),
        ("nuget", "win-x64.1.2.3.nupkg", other, "nuget jmrplens-arcane-mcp.win-x64: File is not a zip file"),
        ("nuget", "win-x64.1.2.3.nupkg", archive(without(".exe")), "carries no binary under tools/any/win-x64/", "publish-nuget validated "),
        ("nuget", "win-x64.1.2.3.nupkg", archive(info=elsewhere), "carries no binary under tools/any/win-x64/"),
        ("nuget", "jmrplens-arcane-mcp.1.2.3.nupkg", lambda status, body: (status, fake_registries.sign(body)), "cannot remove the repository signature: more than one .signature.p7s"),
):
    expect(f"{channel} {path}", verify((path, change), only=channel), 1, "\nFAILED (", *want)

# Not listed yet: NuGet is waited for by the clock, until its deadline.
class Clock:
    now, slept = 0.0, 0
    def __call__(self):
        return self.now
    def sleep(self, seconds):
        self.now += seconds
        self.slept += 1
def listed_after(waits, clock):
    return ("index.json", document(lambda d: clock.slept >= waits or d["versions"].clear()))
patient = ["--retry-budget", "60", "--retry-delay", "10", "--nuget-deadline", "40"]
clock = Clock()
expect("listed later", verify(listed_after(3, clock), args=patient, only="nuget", clock=clock, sleep=clock.sleep), 0,
       "1.2.3 not listed yet; retrying (attempt 4)", "lists 1.2.3")
clock = Clock()
expect("listed too late", verify(listed_after(5, clock), args=patient, only="nuget", clock=clock, sleep=clock.sleep), 1,
       "is not listed (after 5 attempt(s))", "Waits: 0 for GitHub, npm and PyPI; 4 for NuGet (2660s were left before the hard deadline)")

expect("version", run(v, call=lambda: v.main(["v1.2.3", checksums])), 1, "version must be X.Y.Z, got 'v1.2.3'")
short = os.path.join(tmp, "short.txt")
with open(checksums) as fh, open(short, "w") as out:
    out.writelines(line for line in fh if v.NOTICES not in line)
expect("checksums", run(v, call=lambda: v.main([version, short])), 1, "lacks ['THIRD_PARTY_NOTICES']")
fetched = []
v.fetch = lambda url, budget: fetched.append(url) or (_ for _ in ()).throw(v.FetchError(url, 1, OSError("offline")))
expect("the release's own URL", run(v, call=lambda: v.main([version, checksums])), 1, "offline (still failing after 1 attempt(s))")
equal("URLs", [u for u in fetched if u.endswith(("checksums.txt", "NOTICES", "index.json", "/json", "arcane-mcp/1.2.3"))],
      ["https://github.com/jmrplens/arcane-mcp/releases/download/v1.2.3/THIRD_PARTY_NOTICES", "https://registry.npmjs.org/@jmrp.io%2Farcane-mcp/1.2.3",
       "https://pypi.org/pypi/jmrplens-arcane-mcp/1.2.3/json", "https://api.nuget.org/v3-flatcontainer/jmrplens-arcane-mcp/index.json"])
verifier = v.Verifier(None, {}, None, None)
verifier.compare("pypi x", b"", "x", "here")
equal("an asset checksums.txt does not name", verifier.problems, ["pypi x: checksums.txt does not name x"])
server.shutdown()
server.server_close()
`, writeAssets(t, standIns(t)), t.TempDir())
}

// TestVerifyPublished_Unsigned_RefusesWhatNuGetNeverWrites gives unsigned()
// archives whose signature is not where NuGet puts it, or that are not whole.
func TestVerifyPublished_Unsigned_RefusesWhatNuGetNeverWrites(t *testing.T) {
	runPython(t, `
import fake_registries, verify_published as v
def packed(*names):
    out = io.BytesIO()
    with zipfile.ZipFile(out, "w") as zf:
        for name in names:
            zf.writestr(name, name)
    return out.getvalue()
def refused(blob):
    try:
        return v.unsigned(blob)
    except ValueError as exc:
        return str(exc)
plain, signature = packed("a.txt"), ".signature.p7s"
equal("signed", refused(fake_registries.sign(plain)), plain)
equal("not a package", refused(b"PK"), "no end-of-central-directory record")
equal("cut", refused(plain[:-1]), "no end-of-central-directory record")
equal("longer", refused(plain + b"x"), "bytes follow the end-of-central-directory record")
at = struct.unpack_from("<I", plain, len(plain) - 6)[0]
equal("directory", refused(plain[:at] + b"XXXX" + plain[at + 4:]), f"no central directory record at offset {at}")
equal("not last", refused(packed("a.txt", signature, "b.txt")), ".signature.p7s is not the last local entry")
import warnings
warnings.simplefilter("ignore")
equal("two", refused(packed("a.txt", signature, signature)), "more than one .signature.p7s")
`)
}

// TestVerifyPublished_ReadSums_TakesOnlyItsLines reads the two forms of a
// line of sha256sum, and passes over what is neither.
func TestVerifyPublished_ReadSums_TakesOnlyItsLines(t *testing.T) {
	runPython(t, `
import verify_published as v
path = os.path.join(sys.argv[1], "sums")
with open(path, "w") as fh:
    fh.write("\n" + "a" * 64 + "  text\n# a note\n" + "B" * 64 + " *binary\n" + "c" * 63 + "  short\n")
equal("sums", v.read_sums(path), {"text": "a" * 64, "binary": "b" * 64})
`, t.TempDir())
}

// TestFakeRegistries_Paths_ServeOnlyWhatTheyHold asks the stand-in registries
// for what they have and for what they do not, a path out of a directory
// included.
func TestFakeRegistries_Paths_ServeOnlyWhatTheyHold(t *testing.T) {
	runPython(t, releaseInPython+`
import urllib.error, urllib.request
def status(path):
    try:
        with urllib.request.urlopen(base + path, timeout=30) as answer:
            return answer.status
    except urllib.error.HTTPError as exc:
        exc.close()
        return exc.code
name = "jmrplens-arcane-mcp"
for path, want in (
        ("/release/checksums.txt", 200), ("/release/none", 404), ("/release/..%2Fpypi", 404), ("/release", 404), ("/release/a/b", 404),
        ("/npm/%40jmrp.io%2Farcane-mcp/1.2.3", 200), ("/npm/%40jmrp.io%2Farcane-mcp/9.9.9", 404), ("/npm/x", 404),
        ("/npm-tarballs/jmrp.io-arcane-mcp-1.2.3.tgz", 200), ("/npm-tarballs/x.tgz", 404),
        (f"/pypi/{name}/1.2.3/json", 200), (f"/pypi/{name}/9.9.9/json", 404), (f"/pypi/{name}/1.2.3/xml", 404), (f"/pypi/{name}/1.2.3", 404),
        ("/pypi-files/x.whl", 404), (f"/nuget/{name}/index.json", 200), ("/nuget/other/index.json", 404), (f"/nuget/{name}/other.json", 404),
        (f"/nuget/{name}/1.2.3/{name}.1.2.3.nupkg", 200), (f"/nuget/{name}/1.2.3/other.nupkg", 404), (f"/nuget/{name}/9.9.9/{name}.9.9.9.nupkg", 404),
        ("/nuget/a/b/c/d", 404), ("/", 404), ("/other", 404)):
    equal(path, status(path), want)
server.shutdown()
server.server_close()

# A channel with no directory serves nothing, and an unsigned one the file.
empty = fake_registries.Registries()
for path in ("release/checksums.txt", f"npm/{name}/1.2.3", "npm-tarballs/x.tgz", f"pypi/{name}/1.2.3/json", "pypi-files/x.whl", f"nuget/{name}/index.json"):
    equal("empty " + path, empty.route(base, path), (404, b"not found"))
plain = fake_registries.Registries(nuget=packages)
equal("unsigned", plain.route(base, f"nuget/{name}/1.2.3/{name}.1.2.3.nupkg"), (200, content(f"{name}.1.2.3.nupkg", packages)))

# What is not a package beside the packages is none.
for directory in (npm, packages):
    with open(os.path.join(directory, "notes.txt"), "w") as fh:
        fh.write("x")
beside = fake_registries.Registries(npm=npm, nuget=packages)
equal("npm packages", sorted(beside.npm), sorted(registries.npm))
equal("NuGet versions", beside.route(base, f"nuget/{name}/index.json"), (200, b'{"versions": ["1.2.3"]}'))
`, writeAssets(t, standIns(t)), t.TempDir())
}
