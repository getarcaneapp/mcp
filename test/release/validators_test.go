// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package release

import (
	"runtime"
	"testing"
)

// builtByPython builds the channel's packages from the stand-in assets of
// argv[1] into argv[2]/built. case(name, tamper, texts...) then copies them,
// lets tamper(directory) change the copy, and wants the validator to refuse it
// saying texts; the packages as built have to pass.
const builtByPython = `
assets, tmp = sys.argv[1:3]
version = "1.2.3"
built = os.path.join(tmp, "built")
expect("build", run(build, "--binaries", assets, "--version", version, "--out", built), 0)
copies = 0

def fresh(tamper=None):
    global copies
    copies += 1
    copy = os.path.join(tmp, f"copy{copies}")
    shutil.copytree(built, copy)
    if tamper:
        tamper(copy)
    return copy

def case(name, tamper, *texts):
    expect(name, run(validate, fresh(tamper), "--version", version), 1, *texts)

def manifest(change):
    """A tamper that lets change(document) edit manifest.json."""
    def tamper(directory):
        path = os.path.join(directory, "manifest.json")
        with open(path) as fh:
            doc = json.load(fh)
        change(doc)
        with open(path, "w") as fh:
            json.dump(doc, fh)
    return tamper

def packed(*steps, **kw):
    """A tamper that repacks the archive under test, once a step."""
    def tamper(directory):
        for edit in steps or (None,):
            repack(os.path.join(directory, archive), edit, **kw)
    return tamper

def touched(info, **fields):
    for field, value in fields.items():
        setattr(info, field, value)

def not_executable(info):
    if info.filename.endswith("/arcane-mcp"):
        touched(info, external_attr=0o100644 << 16)
`

// TestValidatePyPI_TamperedWheels_EachRefused changes one thing at a time in
// the wheels build_pypi.py made and wants validate_pypi.py to name it.
func TestValidatePyPI_TamperedWheels_EachRefused(t *testing.T) {
	runPython(t, `
import build_pypi as build, validate_pypi as validate
`+builtByPython+`
# Without --binaries the notices are the repository's: the stand-in ones are
# put aside, as nothing here compares them but the case that does.
real_read = validate.read
validate.read = lambda path, mode="rb": real_read(
    os.path.join(assets, validate.NOTICES) if path == os.path.join(validate.ROOT, validate.NOTICES) else path, mode)
archive = os.path.join("wheels", "jmrplens_arcane_mcp-1.2.3-py3-none-" + build.PLATFORMS[0][1] + ".whl")
expect("as built", run(validate, fresh()), 0, "validate_pypi: ok")

expect("another version", run(validate, fresh(), "--version", "1.2.4"), 1, "the wheels are 1.2.3, expected 1.2.4")
case("unverified", manifest(lambda d: d.update(verified=False)), "not held to checksums.txt (--allow-unverified)")
case("five wheels", manifest(lambda d: d["wheels"].pop()), "manifest lists")
case("wrong asset", manifest(lambda d: d["wheels"][0].update(asset="other")), "manifest lists")
case("wrong digest", manifest(lambda d: d["wheels"][0].update(sha256="0")), "build_pypi.py recorded 0")
case("missing wheel", lambda d: os.remove(os.path.join(d, archive)), "wheels/ holds")
# The version goes into the command of the second build: nothing else is checked with a wrong one.
for wrong in ("--help", "1.2", None):
    equal(f"version {wrong!r}", run(validate, fresh(manifest(lambda d: d.update(version=wrong)))),
          (1, f"validate_pypi: the version of manifest.json is {wrong!r}, not X.Y.Z"))

case("mode", packed(info=lambda i: touched(i, external_attr=0o100600 << 16)), "has mode 100600", "expected 100644")
case("no execute bit", packed(info=not_executable), "/arcane-mcp has mode 100644", "expected 100755")
case("time", packed(info=lambda i: touched(i, date_time=(2026, 1, 1, 0, 0, 0))), "time (2026, 1, 1, 0, 0, 0)")
case("no binary", packed(without("/arcane-mcp")), "entries [", "RECORD lists")
case("binary", packed(lambda n, d: d + b"x" if n.endswith("/arcane-mcp") else d), "RECORD disagrees with", "the binary is sha256")
case("no metadata", packed(without("/METADATA")), "METADATA Name is None, expected 'jmrplens-arcane-mcp'")
case("RECORD with a hash", packed(changed("/RECORD", b"RECORD,,", b"RECORD,sha256=x,1")), "RECORD names itself with a hash")
case("purelib", packed(changed("/WHEEL", b"Purelib: false", b"Purelib: true")), "WHEEL must be version 1.0 and platlib")
case("tags", packed(changed("/WHEEL", b"manylinux2014_x86_64", b"manylinux2010_x86_64")), "WHEEL tags [")
case("no tag", packed(changed("/WHEEL", b"Tag: ", b"Label: ")), "WHEEL tags None")
case("entry point", packed(changed("/entry_points.txt", b"jmrplens-arcane-mcp =", b"arcane-mcp =")), "entry_points.txt is '[console_scripts]\\narcane-mcp =")
case("license", packed(changed("/licenses/LICENSE", b"MIT", b"BSD")), "licenses/LICENSE is not the repository's LICENSE")
case("notices", packed(changed("/licenses/THIRD_PARTY_NOTICES", b"stand-in", b"altered")), "licenses/THIRD_PARTY_NOTICES is not ")
case("module version", packed(changed("__init__.py", b'"1.2.3"', b'"1.2.4"')), "arcane_mcp.__version__ is not 1.2.3")
for name, old, new, *want in (
        ("metadata version", b"Metadata-Version: 2.4", b"Metadata-Version: 2.1", "METADATA Metadata-Version is '2.1', expected '2.4'"),
        ("legacy license", b"\nVersion:", b"\nLicense: MIT\nVersion:", "METADATA has the legacy License field"),
        ("license classifier", b"Environment :: Console", b"License :: OSI Approved :: MIT License", "METADATA has the classifier 'License :: OSI Approved"),
        ("license files", b"License-File: LICENSE\n", b"", "License-File ['THIRD_PARTY_NOTICES'], expected LICENSE and"),
        ("no license files", b"License-File: ", b"File: ", "License-File None"),
        ("issue tracker", b"Issues, https://github.com", b"Issues, https://example.com", "Project-URL Issues is 'https://example.com/"),
        ("no URLs", b"Project-URL: ", b"URL: ", "Project-URL Security is None"),
        ("no classifiers", b"Classifier: ", b"Class: ", "RECORD disagrees with"),
        ("description", b"\nmcp-name: ", b"\nname: ", "the description is not pypi/README.md", "the description lacks the line 'mcp-name: ")):
    case(name, packed(changed("/METADATA", old, new)), *want)

# A second build that fails, or that gives other bytes.
def rebuilt(*argv, **kw):
    out = argv[0][argv[0].index("--out") + 1]
    shutil.copytree(built, out, dirs_exist_ok=True)
    with open(os.path.join(out, archive), "ab") as fh:
        fh.write(b"x")
    return validate.subprocess.CompletedProcess(argv, 0, "", "")
real_run = validate.subprocess.run
args = (fresh(), "--binaries", assets)
validate.subprocess.run = rebuilt
expect("another build", run(validate, *args), 1, "a second build from the same binaries differs")
validate.subprocess.run = lambda *a, **kw: validate.subprocess.CompletedProcess(a, 1, "", " no disk ")
expect("no second build", run(validate, *args), 1, "validate_pypi: a second build failed: no disk")
validate.subprocess.run = real_run
with open(os.path.join(tmp, "another"), "w") as fh:
    fh.write("x")
path = os.path.join(built, archive)
entry = {"tag": build.PLATFORMS[0][1], "asset": os.path.join(tmp, "another"), "sha256": "0"}
expect("release asset", run(validate, call=lambda: [validate.check_wheel(path, version, entry, assets), sys.exit("; ".join(validate.problems))]),
       1, "the binary is not the release asset")

# twine: absent here or not, a stand-in passes or refuses, once it has the six
# wheels by their whole path, after the end of the options.
for status, want in ((0, "twine check --strict: passed"), (3, "validate_pypi: twine check --strict: bad wheel")):
    package = os.path.join(tmp, f"twine{status}")
    os.makedirs(os.path.join(package, "twine"))
    open(os.path.join(package, "twine", "__init__.py"), "w").close()
    with open(os.path.join(package, "twine", "__main__.py"), "w") as fh:
        fh.write("import os, sys\n"
                 "good = sys.argv[1:4] == ['check', '--strict', '--'] and [os.path.isabs(p) for p in sys.argv[4:]] == [True] * 6\n"
                 f"print('bad wheel' if good else sys.argv); raise SystemExit({status} if good else 9)\n")
    os.environ["PYTHONPATH"] = package
    sys.path.insert(0, package)
    importlib.invalidate_caches()
    expect(f"twine {status}", run(validate, fresh()), 1 if status else 0, want)
    sys.path.remove(package)
del os.environ["PYTHONPATH"]
validate.importlib.util.find_spec = lambda name: None
expect("no twine", run(validate, fresh()), 0, "twine is not installed here: twine check skipped")
validate.smoke = lambda out, version, entries: print("smoke test of", version, len(entries))
expect("smoke test asked for", run(validate, fresh(), "--smoke"), 0, "smoke test of 1.2.3 6")
`, writeAssets(t, standIns(t)), t.TempDir())
}

// TestValidatePyPI_BinaryFormats_EachRefused gives check_binary what is not
// the binary a tag names, and each form of one that is.
func TestValidatePyPI_BinaryFormats_EachRefused(t *testing.T) {
	runPython(t, `
import validate_pypi as v
LINUX, MAC, WINDOWS = "manylinux_2_17_x86_64.musllinux_1_1_x86_64", "macosx_13_0_arm64", "win_amd64"

def said(tag, data):
    v.problems.clear()
    v.check_binary("w", tag, bytes(data))
    return list(v.problems)

def elf(machine=0x3E, phnum=1, ptype=1):
    return struct.pack("<4s5B7xHH12xQ14xHH", b"\x7fELF", 2, 1, 1, 0, 0, 2, machine, 64, 56, phnum) + bytes(6) + struct.pack("<I52x", ptype)
equal("static", said(LINUX, elf()), [])
equal("no headers", said(LINUX, elf(phnum=0)), [])
equal("past the end", said(LINUX, elf(phnum=3)), ["w: truncated program headers"])
equal("32 bits", said(LINUX, b"\x7fELF\x01\x01" + bytes(90)), ["w: not a little-endian 64-bit ELF binary"])
equal("big endian", said(LINUX, b"\x7fELF\x02\x02" + bytes(90)), ["w: not a little-endian 64-bit ELF binary"])
equal("cut short", said(LINUX, b"\x7fELF"), ["w: the binary is truncated"])
equal("machine", said(LINUX, elf(0xB7)), [f"w: ELF machine 0xb7, the tag {LINUX} wants 0x3e"])
for ptype, name in ((3, "PT_INTERP"), (2, "PT_DYNAMIC")):
    equal(name, said(LINUX, elf(ptype=ptype)), [
        f"w: dynamically linked ({name}), but its wheel claims manylinux and musllinux; only a static binary runs on both"])

def macho(*commands, cpu=0x0100000C):
    return struct.pack("<4s3I4I", b"\xcf\xfa\xed\xfe", cpu, 0, 2, len(commands), 0, 0, 0) + b"".join(commands)
other = struct.pack("<II8x", 0x1, 16)
equal("LC_BUILD_VERSION", said(MAC, macho(other, struct.pack("<IIII", 0x32, 16, 1, 13 << 16))), [])
equal("LC_VERSION_MIN_MACOSX", said(MAC, macho(struct.pack("<IIII", 0x24, 16, 13 << 16, 0))), [])
no_minimum = [f"w: the binary declares macOS None as its minimum, the tag {MAC} claims 13.0; update build_pypi.py's PLATFORMS"]
equal("no minimum", said(MAC, macho(other)), no_minimum)
equal("command of no size", said(MAC, macho(bytes(16), other)), no_minimum)
equal("CPU", said(MAC, macho(struct.pack("<IIII", 0x32, 16, 1, 13 << 16), cpu=0x01000007)),
      [f"w: Mach-O CPU 0x1000007, the tag {MAC} wants 0x100000c"])
equal("minor version", said(MAC, macho(struct.pack("<IIII", 0x32, 16, 1, 13 << 16 | 5 << 8))),
      [f"w: the binary declares macOS (13, 5) as its minimum, the tag {MAC} claims 13.0; update build_pypi.py's PLATFORMS"])

def pe(machine, magic=b"PE\0\0"):
    return b"MZ" + bytes(58) + struct.pack("<I4sH", 64, magic, machine)
equal("PE", said(WINDOWS, pe(0x8664)), [])
equal("not PE", said(WINDOWS, b"ELF"), ["w: not a PE binary"])
equal("DOS", said(WINDOWS, pe(0x8664, b"NE\0\0")), ["w: MZ without a PE header"])
equal("PE machine", said(WINDOWS, pe(0xAA64)), ["w: PE machine 0xaa64, the tag win_amd64 wants 0x8664"])
`)
}

// TestValidateNuGet_TamperedPackages_EachRefused changes one thing at a time
// in the packages build_nuget.py made and wants validate_nuget.py to name it.
func TestValidateNuGet_TamperedPackages_EachRefused(t *testing.T) {
	runPython(t, `
import build_nuget as build, validate_nuget as validate
`+builtByPython+`
real_read = validate.read
validate.read = lambda path, mode="rb": real_read(
    os.path.join(assets, validate.NOTICES) if path == os.path.join(validate.ROOT, validate.NOTICES) else path, mode)
runtime = os.path.join("packages", "jmrplens-arcane-mcp.linux-x64.1.2.3.nupkg")
pointer = os.path.join("packages", "jmrplens-arcane-mcp.1.2.3.nupkg")
archive = runtime
expect("as built", run(validate, fresh()), 0, "validate_nuget: ok")

expect("another version", run(validate, fresh(), "--version", "1.2.4"), 1, "the packages are 1.2.3, expected 1.2.4")
case("unverified", manifest(lambda d: d.update(verified=False)), "not held to checksums.txt (--allow-unverified)")
case("pointer first", manifest(lambda d: d["packages"].reverse()), "in this order (runtime packages first)")
case("file name", manifest(lambda d: d["packages"][0].update(file="x.nupkg")), "manifest lists ['x.nupkg'")
case("wrong digest", manifest(lambda d: d["packages"][0].update(sha256="0")), "build_nuget.py recorded 0")
case("missing package", lambda d: os.remove(os.path.join(d, archive)), "packages/ holds")
# Both go into the command of the second build: nothing else is checked with a wrong one.
for field, wrong, kind in (("version", "--help", "X.Y.Z"), ("version", None, "X.Y.Z"),
                           ("commit", "--help", "a full commit SHA"), ("commit", "", "a full commit SHA")):
    equal(f"{field} {wrong!r}", run(validate, fresh(manifest(lambda d: d.update({field: wrong})))),
          (1, f"validate_nuget: the {field} of manifest.json is {wrong!r}, not {kind}"))

case("mode", packed(info=lambda i: touched(i, external_attr=0o100600 << 16)), "has mode 100600", "expected 100644")
case("no execute bit", packed(info=not_executable), "/arcane-mcp has mode 100644", "expected 100755")
case("signed", packed(lambda n, d: d, info=lambda i: i.filename == "LICENSE" and touched(i, filename=".signature.p7s")),
     "already carries .signature.p7s", "LICENSE is not the repository's")
case("extra field", packed(info=lambda i: touched(i, extra=b"UT\x00\x00")), "carries an extra field (zip64 or timestamps)")
case("no binary", packed(without("/arcane-mcp")), "entries [")
case("binary", packed(lambda n, d: d + b"x" if n.endswith("/arcane-mcp") else d), "the binary is sha256")
case("icon", packed(lambda n, d: b"x" if n == "icon.png" else d), "icon.png is not site/public/logo-512.png")
case("license", packed(changed("LICENSE", b"MIT", b"BSD")), "LICENSE is not the repository's")
case("notices", packed(changed("THIRD_PARTY_NOTICES", b"stand-in", b"altered")), "THIRD_PARTY_NOTICES is not ")
case("relationship", packed(changed(".rels", b".nuspec", b".other")), "_rels/.rels does not name /jmrplens-arcane-mcp.linux-x64.nuspec")
for name, old, new, want in (
        ("nuspec", b"<package ", b"<package <", "the nuspec does not parse: "),
        ("no metadata", b"metadata>", b"other>", "the nuspec has no metadata"),
        ("version", b"<version>1.2.3<", b"<version>1.2.4<", "nuspec <version> is '1.2.4', expected '1.2.3'"),
        ("no authors", b"authors>", b"writers>", "nuspec <authors> is None"),
        ("license", b">MIT</license>", b">BSD</license>", "nuspec license must be the MIT expression"),
        ("license type", b'type="expression"', b'type="file"', "nuspec license must be the MIT expression"),
        ("no license", b'<license type="expression">MIT</license>', b"", "nuspec license must be the MIT expression"),
        ("repository", b'url="https://github.com', b'url="https://example.com', "nuspec repository is not https://github.com/jmrplens/arcane-mcp"),
        ("no repository", b"<repository ", b"<source ", "nuspec repository is not https://github.com/jmrplens/arcane-mcp"),
        ("package type", b"DotnetToolRidPackage", b"DotnetTool", "package types ['DotnetTool'], expected ['DotnetToolRidPackage']")):
    case("nuspec " + name, packed(changed(".nuspec", old, new)), want)
for name, old, new, want in (
        ("broken", b"<Commands>", b"<Commands", "DotnetToolSettings.xml does not parse: "),
        ("version", b'Version="2"', b'Version="1"', "DotnetToolSettings.xml is not a version 2 DotNetCliTool"),
        ("root", b"DotNetCliTool", b"Tool", "DotnetToolSettings.xml is not a version 2 DotNetCliTool"),
        ("runner", b"executable", b"dotnet", "expected one command arcane-mcp running arcane-mcp directly"),
        ("map", b"</Commands>", b"</Commands><RuntimeIdentifierPackages/>", "expected one command arcane-mcp running arcane-mcp directly")):
    case("settings " + name, packed(changed("DotnetToolSettings.xml", old, new)), want)

archive = pointer
for name, entry, old, new, want in (
        ("command", "DotnetToolSettings.xml", b'Name="arcane-mcp"', b'Name="arcane"', "the pointer declares [('arcane', None, None)]"),
        ("runtimes", "DotnetToolSettings.xml", b'RuntimeIdentifier="win-x64"', b'RuntimeIdentifier="win-x86"', "RuntimeIdentifierPackages [("),
        ("settings", "DotnetToolSettings.xml", b"<Commands>", b"<Commands", "DotnetToolSettings.xml does not parse: "),
        ("README", "README.md", b"\nmcp-name: ", b"\nname: ", "README.md is not nuget/README.md"),
        ("mcp-name", "README.md", b"\nmcp-name: ", b"\nname: ", "README.md lacks the line 'mcp-name: io.github.jmrplens/arcane-mcp'"),
        ("JSON", ".mcp/server.json", b"{", b"[", ".mcp/server.json is not JSON: "),
        ("server name", ".mcp/server.json", b'"name": "io.github.jmrplens/arcane-mcp"', b'"name": "other"', "must name io.github.jmrplens/arcane-mcp with the one nuget package"),
        ("server version", ".mcp/server.json", b'"version": "1.2.3"', b'"version": "1.2.4"', "is not server.json's nuget entry at 1.2.3")):
    case("pointer " + name, packed(changed(entry, old, new)), want)
case("pointer without server.json", packed(without("server.json")), "must name io.github.jmrplens/arcane-mcp with the one nuget package")

# What nuget.org's signature would not leave intact, seen in the bytes.
def signable(data):
    validate.problems.clear()
    validate.check_signable("p", bytes(data))
    return list(validate.problems)
with open(os.path.join(built, runtime), "rb") as fh:
    data = fh.read()
end = data.rfind(b"PK\x05\x06")
directory = struct.unpack_from("<I", data, end + 16)[0]
def with_bytes(at, new):
    return data[:at] + new + data[at + len(new):]
equal("signable", signable(data), [])
equal("no end record", signable(data[:end]), ["p: no end-of-central-directory record"])
equal("cut end record", signable(data[:-1]), ["p: no end-of-central-directory record"])
for name, at, new in (("size", end + 12, b"\xff" * 4), ("count", end + 10, b"\xff\xff"), ("locator", end - 20, b"PK\x06\x07")):
    equal("zip64 " + name, signable(with_bytes(at, new)), ["p: the archive is in zip64 form"])
equal("directory", signable(with_bytes(directory, b"XXXX")), [f"p: broken central directory at offset {directory}"])
flagged = ["p: [Content_Types].xml is written with a data descriptor"]
equal("descriptor in the directory", signable(with_bytes(directory + 8, b"\x08\x00")), flagged)
equal("descriptor in the entry", signable(with_bytes(6, b"\x08\x00")), flagged)
equal("no local entry", signable(with_bytes(0, b"XXXX")), [])

# A second build that fails, or that gives other bytes, and the commit it is given.
seen = []
def rebuilt(argv, **kw):
    seen.append(argv[-2:])
    out = argv[argv.index("--out") + 1]
    shutil.copytree(built, out, dirs_exist_ok=True)
    with open(os.path.join(out, runtime), "ab") as fh:
        fh.write(b"x")
    return validate.subprocess.CompletedProcess(argv, 0, "", "")
real_run = validate.subprocess.run
args = (fresh(), "--binaries", assets)
validate.subprocess.run = rebuilt
expect("another build", run(validate, *args), 1, "a second build from the same binaries differs")
equal("no commit", seen[0][0], "--out")
run(validate, call=lambda: validate.check_reproducible(built, version, "c" * 40, assets, []))
equal("commit", seen[1], ["--commit", "c" * 40])
validate.subprocess.run = lambda *a, **kw: validate.subprocess.CompletedProcess(a, 1, "", " no disk ")
expect("no second build", run(validate, *args), 1, "validate_nuget: a second build failed: no disk")
validate.subprocess.run = real_run
with open(os.path.join(tmp, "another"), "w") as fh:
    fh.write("x")
entry = {"rid": "linux-x64", "id": build.ID + ".linux-x64", "asset": "arcane-mcp-linux-arm64", "sha256": "0"}
expect("release asset", run(validate, call=lambda: [
    validate.check_rid(os.path.join(built, runtime), version, None, entry, assets, os.path.join(assets, validate.NOTICES)),
    sys.exit("; ".join(validate.problems))]), 1, "the binary is not the release asset arcane-mcp-linux-arm64")
expect("no dotnet", run(validate, fresh(), "--smoke", "--dotnet", os.path.join(tmp, "dotnet")), 1,
       "--smoke needs the .NET 10 SDK or later: " + os.path.join(tmp, "dotnet") + " is not on PATH (--dotnet)")
`, writeAssets(t, standIns(t)), t.TempDir())
}

// fakeServer is Python that writes a stand-in arcane-mcp, a shell script that
// prints its version and answers an MCP client over stdio, as STAND_IN says.
const fakeServer = `
SERVER = """#!/bin/sh
version=1.2.3
[ "$STAND_IN" != old-server ] || version=1.2.2
if [ "$1" = --version ]; then
  if [ "$STAND_IN" = no-version ]; then echo "segmentation fault"; else echo "arcane-mcp 1.2.3 (abc, today)"; fi
  exit 0
fi
[ "$STAND_IN" != mute ] || exec sleep 60
tools='{"name":"arcane_find_action"},{"name":"arcane_execute_action"}'
[ "$STAND_IN" != one-tool ] || tools='{"name":"arcane_find_action"}'
echo "not a JSON line"
echo '{"method":"notifications/message"}'
while read -r line; do
  case "$line" in
    *'"id": 1'*) echo '{"id":1,"result":{"serverInfo":{"name":"arcane-mcp","version":"'"$version"'"}}}' ;;
    *'"id": 2'*) echo '{"id":2,"result":{"tools":['"$tools"']}}' ;;
  esac
done
"""
FAILURES = {"no-version": "printed 'segmentation fault'", "old-server": "'version': '1.2.2'",
            "one-tool": "tools/list answered ['arcane_find_action']"}

def executable(path, text, mode=0o755):
    os.makedirs(os.path.dirname(path), exist_ok=True)
    with open(path, "w") as fh:
        fh.write(text)
    os.chmod(path, mode)
    return path

def smoked(validate, out, entries, stand_in, *more):
    """What the smoke test prints, and the problems it finds."""
    os.environ["STAND_IN"] = stand_in
    code, said = run(validate, call=lambda: validate.smoke(out, "1.2.3", entries, *more))
    return len(validate.problems), said + "\n".join(validate.problems)
`

// TestValidatePyPI_Smoke_InstallsAndRunsTheHostWheel runs validate_pypi.py's
// smoke test on a wheel whose binary is a stand-in: once through a real
// virtual environment and pip, then with a stand-in pip for what a real one
// does not leave behind.
func TestValidatePyPI_Smoke_InstallsAndRunsTheHostWheel(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the stand-in server is a shell script")
	}
	runPython(t, `
import build_pypi as build, validate_pypi as validate
tmp = sys.argv[1]
`+fakeServer+`
os.makedirs(os.path.join(tmp, "wheels"))
tag = validate.host_tag()
if tag is None:
    print("every case held")
    sys.exit(0)
name = build.build_wheel(os.path.join(tmp, "wheels"), "1.2.3", "arcane-mcp", tag, SERVER.encode(), "readme", [])
entries = [{"file": name, "tag": tag, "sha256": validate.sha256(SERVER.encode())}]
ok = "initialize and tools/list from the venv: arcane-mcp 1.2.3, 2 tools"

# uv is a stand-in, or absent; sh and sleep stay reachable.
tools, bare = os.path.join(tmp, "tools"), os.path.join(tmp, "bare")
executable(os.path.join(tools, "uv"), """#!/bin/sh
[ "$1 $2 $3 $4" = "tool run --offline --from" ] || exit 9
[ "$STAND_IN" != old-uv ] || { echo "no such wheel" >&2; exit 2; }
echo "arcane-mcp 1.2.3 ($6)"
""")
os.makedirs(bare)
for tool in ("sh", "sleep"):
    os.symlink(shutil.which(tool), os.path.join(bare, tool))
path = os.environ["PATH"]
if importlib.util.find_spec("ensurepip"):
    os.environ["PATH"] = tools + os.pathsep + path
    expect("installed", smoked(validate, tmp, entries, ""), 0, "arcane-mcp --version: arcane-mcp 1.2.3 (abc, today)",
           "python -m arcane_mcp --version: arcane-mcp 1.2.3", "jmrplens-arcane-mcp: " + ok, "  arcane-mcp: " + ok,
           "uvx --offline --from <wheel> jmrplens-arcane-mcp --version: arcane-mcp 1.2.3 (jmrplens-arcane-mcp)")

# A virtual environment whose python installs what INSTALLED says.
def create(directory, with_pip):
    bindir = os.path.join(directory, "bin")
    server = os.path.join(tmp, "server")
    executable(server, SERVER)
    executable(os.path.join(bindir, "python"), f"""#!/bin/sh
if [ "$2" = arcane_mcp ]; then exec "{server}" "$3"; fi
case "$INSTALLED" in
  nothing) exit 0 ;;
  other) cp "{server}" "{bindir}/arcane-mcp" && echo "# changed" >> "{bindir}/arcane-mcp" ;;
  *) cp "{server}" "{bindir}/arcane-mcp" ;;
esac
[ "$INSTALLED" = no-bit ] || chmod 755 "{bindir}/arcane-mcp"
[ "$INSTALLED" = no-bit ] && chmod 644 "{bindir}/arcane-mcp"
[ "$INSTALLED" = no-launcher ] || cp "{server}" "{bindir}/jmrplens-arcane-mcp"
exit 0
""")
validate.venv.create = create
os.environ["PATH"] = tools + os.pathsep + path
for installed, want in (("nothing", "pip installed no arcane-mcp command"), ("no-launcher", "pip installed no jmrplens-arcane-mcp command")):
    os.environ["INSTALLED"] = installed
    expect("installed " + installed, smoked(validate, tmp, entries, ""), 1, want)
os.environ["INSTALLED"] = "other"
expect("installed other", smoked(validate, tmp, entries, ""), 1, "the installed arcane-mcp is not the release binary")
real_run = validate.subprocess.run
del os.environ["INSTALLED"]
for stand_in, want in FAILURES.items():
    code, said = smoked(validate, tmp, entries, stand_in)
    expect(stand_in, (1 if code else 0, said), 1, want)
expect("uv fails", smoked(validate, tmp, entries, "old-uv"), 2, "uvx --from <wheel> arcane-mcp --version printed '' (no such wheel)")
os.environ["PATH"] = os.pathsep.join([bare, "/bin", "/usr/bin"])
validate.shutil.which = lambda name: None
expect("no uv", smoked(validate, tmp, entries, ""), 0, "uv is not on PATH: uvx check skipped", ok)

# The wheel's file mode is held where the owner may run any file (root).
os.environ["INSTALLED"] = "no-bit"
ran = []
validate.subprocess.run = lambda argv, **kw: ran.append(argv) or (
    real_run(argv, **kw) if argv[1:3] == ["-m", "pip"] else validate.subprocess.CompletedProcess(argv, 0, "arcane-mcp 1.2.3 (", ""))
validate.exchange = lambda argv, env: {}
code, said = smoked(validate, tmp, entries, "")
expect("no execute bit", (1 if code else 0, said), 1, "without the execute bit", "initialize answered serverInfo {}")
equal("pip's arguments", ran[0][1:], ["-m", "pip", "install", "--quiet", "--no-index", "--no-deps", "--disable-pip-version-check",
                                      "--", os.path.join(tmp, "wheels", name)])

for machine, system, want in (("riscv64", "Linux", None), ("x86_64", "Plan9", None), ("aarch64", "Linux", build.PLATFORMS[1][1]),
                              ("AMD64", "Windows", "win_amd64"), ("arm64", "Darwin", "macosx_13_0_arm64")):
    validate.platform.machine, validate.platform.system = (lambda: machine), (lambda: system)
    equal(f"{system} {machine}", validate.host_tag(), want)
validate.platform.machine = lambda: "riscv64"
expect("no wheel for the host", smoked(validate, tmp, entries, ""), 0, "smoke test skipped: no wheel for Darwin riscv64")
`, t.TempDir())
}

// TestValidatePyPI_Exchange_EndsWithoutAnswers: a server that never answers
// is killed and reported, not waited for.
func TestValidatePyPI_Exchange_EndsWithoutAnswers(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the stand-in server is a shell script")
	}
	runPython(t, `
import validate_pypi as validate
`+fakeServer+`
server = executable(os.path.join(sys.argv[1], "server"), SERVER)
class Thread(validate.threading.Thread):
    def join(self, timeout=None):
        super().join(0.2 if timeout == 20 else timeout)
validate.threading.Thread = Thread
equal("answers", validate.exchange([server], dict(os.environ, STAND_IN="mute")), {})
equal("problems", validate.problems, ["no answer to initialize and tools/list within 20s"])
`, t.TempDir())
}

// TestValidateNuGet_Smoke_InstallsAndRunsTheTool runs validate_nuget.py's
// smoke test with a stand-in dotnet that installs and runs a stand-in binary.
func TestValidateNuGet_Smoke_InstallsAndRunsTheTool(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the stand-in server is a shell script")
	}
	runPython(t, `
import validate_nuget as validate, validate_pypi
tmp = sys.argv[1]
`+fakeServer+`
rid = validate.host_rid()
if rid is None:
    print("every case held")
    sys.exit(0)
server = executable(os.path.join(tmp, "server"), SERVER)
dotnet = executable(os.path.join(tmp, "dotnet"), f"""#!/bin/sh
if [ "$1" = dnx ]; then
  [ "$2 $3" = "jmrplens-arcane-mcp@1.2.3 --source" ] || exit 9
  shift 4
  [ "$1" != -- ] || shift
  exec "{server}" "$@"
fi
[ "$1 $2 $3 $4 $5 $6 $8" = "tool install jmrplens-arcane-mcp --version 1.2.3 --tool-path --source" ] || exit 9
case "$HOME" in *arcane-mcp-nuget-smoke-*) ;; *) exit 9 ;; esac
[ "$INSTALLED" != fails ] || {{ echo "no such package"; exit 1; }}
[ "$INSTALLED" != nothing ] || exit 0
mkdir -p "$7"
cp "{server}" "$7/arcane-mcp"
[ "$INSTALLED" != other ] || echo "# changed" >> "$7/arcane-mcp"
""")
entries = [{"rid": rid, "sha256": validate.sha256(SERVER.encode())}]
code, said = smoked(validate, tmp, entries, "", dotnet)
expect("installed", (code, said), 0)
for label in ("dotnet tool install", "dnx"):
    expect(label, (0, said), 0, f"{label}: --version: arcane-mcp 1.2.3 (abc, today)", f"{label}: initialize and tools/list: arcane-mcp 1.2.3, 2 tools")
for installed, want in (("fails", "dotnet tool install failed: no such package"), ("nothing", "dotnet tool install left no arcane-mcp command"),
                        ("other", "the installed arcane-mcp is not the release binary")):
    os.environ["INSTALLED"] = installed
    expect("installed " + installed, smoked(validate, tmp, entries, "", dotnet), 1, want)
del os.environ["INSTALLED"]
for stand_in, want in FAILURES.items():
    validate_pypi.problems.clear()
    expect(stand_in, smoked(validate, tmp, entries, stand_in, dotnet), 2, "dotnet tool install: ", "dnx: ", want)

# check_smoke finds the executable it is given; the bit is held for root too.
os.environ["STAND_IN"] = ""
expect("found", run(validate, call=lambda: validate.check_smoke(tmp, "1.2.3", entries, dotnet)), 0, "dnx: initialize and tools/list")
real_smoke = validate.smoke
validate.smoke = lambda out, version, entries, tool: print(tool)
# It is run by its whole path, under the name it was found by.
os.symlink(dotnet, os.path.join(tmp, "link"))
for given in (dotnet, os.path.relpath(dotnet), os.path.join(tmp, "link")):
    equal("found as " + given, run(validate, call=lambda: validate.check_smoke(tmp, "1.2.3", entries, given)), (0, os.path.abspath(given) + "\n"))
validate.smoke = real_smoke
validate.subprocess.run = lambda argv, **kw: executable(argv[7] + "/arcane-mcp", SERVER, 0o644) and validate.subprocess.CompletedProcess(argv, 0, "", "")
validate.problems.clear()
validate.install_tool(dotnet, "1.2.3", os.path.join(tmp, "plain"), tmp, {}, entries[0]["sha256"])
equal("no execute bit", validate.problems, ["the installed arcane-mcp is not executable"])

for machine, system, want in (("riscv64", "Linux", None), ("x86_64", "Plan9", None), ("aarch64", "Linux", "linux-arm64"),
                              ("AMD64", "Windows", "win-x64"), ("arm64", "Darwin", "osx-arm64")):
    validate.platform.machine, validate.platform.system = (lambda: machine), (lambda: system)
    equal(f"{system} {machine}", validate.host_rid(), want)
validate.platform.machine = lambda: "riscv64"
expect("no package for the host", smoked(validate, tmp, entries, "", dotnet), 0, "smoke test skipped: no package for Darwin riscv64")
`, t.TempDir())
}
