// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

package release

import "testing"

// TestFakeRegistries_Paths_ServeOnlyWhatTheyHold asks the stand-in registries
// for what they have and for what they do not, a path out of a directory
// included. The packages are the smallest each registry can list.
func TestFakeRegistries_Paths_ServeOnlyWhatTheyHold(t *testing.T) {
	runPython(t, `
import tarfile, urllib.error, urllib.request, zipfile
import fake_registries
assets, tmp = sys.argv[1:3]
name, scoped = "jmrplens-arcane-mcp", "@jmrp.io/arcane-mcp"
npm, wheels, packages = (os.path.join(tmp, d) for d in ("npm", "wheels", "packages"))
for directory in (npm, wheels, packages):
    os.mkdir(directory)
for package in (scoped, scoped + "-linux-x64"):
    document = json.dumps({"name": package, "version": "1.2.3"}).encode()
    with tarfile.open(os.path.join(npm, package[1:].replace("/", "-") + "-1.2.3.tgz"), "w:gz") as tar:
        info = tarfile.TarInfo("package/package.json")
        info.size = len(document)
        tar.addfile(info, io.BytesIO(document))
wheel = "jmrplens_arcane_mcp-1.2.3-py3-none-win_arm64.whl"
with open(os.path.join(wheels, wheel), "wb") as fh:
    fh.write(b"a wheel")
for package in (name, name + ".win-x64"):
    with zipfile.ZipFile(os.path.join(packages, package + ".1.2.3.nupkg"), "w") as zf:
        zf.writestr("a.txt", "a")

def content(directory, file):
    with open(os.path.join(directory, file), "rb") as fh:
        return fh.read()

registries = fake_registries.Registries(assets, npm, wheels, packages, sign_nuget=True)
server, base = fake_registries.serve(registries)
def status(path):
    try:
        with urllib.request.urlopen(base + path, timeout=30) as answer:
            return answer.status
    except urllib.error.HTTPError as exc:
        exc.close()
        return exc.code
for path, want in (
        ("/release/checksums.txt", 200), ("/release/none", 404), ("/release/..%2Fpypi", 404), ("/release", 404), ("/release/a/b", 404),
        ("/npm/%40jmrp.io%2Farcane-mcp/1.2.3", 200), ("/npm/%40jmrp.io%2Farcane-mcp/9.9.9", 404), ("/npm/x", 404),
        ("/npm-tarballs/jmrp.io-arcane-mcp-1.2.3.tgz", 200), ("/npm-tarballs/x.tgz", 404),
        (f"/pypi/{name}/1.2.3/json", 200), (f"/pypi/{name}/9.9.9/json", 404), (f"/pypi/{name}/1.2.3/xml", 404), (f"/pypi/{name}/1.2.3", 404),
        ("/pypi-files/" + wheel, 200), ("/pypi-files/x.whl", 404),
        (f"/nuget/{name}/index.json", 200), ("/nuget/other/index.json", 404), (f"/nuget/{name}/other.json", 404),
        (f"/nuget/{name}/1.2.3/{name}.1.2.3.nupkg", 200), (f"/nuget/{name}/1.2.3/other.nupkg", 404), (f"/nuget/{name}/9.9.9/{name}.9.9.9.nupkg", 404),
        ("/nuget/a/b/c/d", 404), ("/", 404), ("/other", 404)):
    equal(path, status(path), want)
server.shutdown()
server.server_close()

# nuget.org's signature: one entry more, the last, and the rest as it was.
pointer = f"nuget/{name}/1.2.3/{name}.1.2.3.nupkg"
with zipfile.ZipFile(io.BytesIO(registries.route(base, pointer)[1])) as zf:
    equal("signed", zf.namelist(), ["a.txt", ".signature.p7s"])

# A channel with no directory serves nothing, and an unsigned one the file.
empty = fake_registries.Registries()
for path in ("release/checksums.txt", f"npm/{name}/1.2.3", "npm-tarballs/x.tgz", f"pypi/{name}/1.2.3/json", "pypi-files/x.whl", f"nuget/{name}/index.json"):
    equal("empty " + path, empty.route(base, path), (404, b"not found"))
plain = fake_registries.Registries(nuget=packages)
equal("unsigned", plain.route(base, pointer), (200, content(packages, f"{name}.1.2.3.nupkg")))

# What is not a package beside the packages is none.
for directory in (npm, packages):
    with open(os.path.join(directory, "notes.txt"), "w") as fh:
        fh.write("x")
beside = fake_registries.Registries(npm=npm, nuget=packages)
equal("npm packages", sorted(beside.npm), [(scoped, "1.2.3"), (scoped + "-linux-x64", "1.2.3")])
equal("NuGet versions", beside.route(base, f"nuget/{name}/index.json"), (200, b'{"versions": ["1.2.3"]}'))
`, writeAssets(t, standIns(t)), t.TempDir())
}
