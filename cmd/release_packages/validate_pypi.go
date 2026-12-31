// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

package main

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/jmrplens/arcane-mcp/v3/internal/releasetargets"
)

// wheelsValidation is one run of validate-pypi.
type wheelsValidation struct {
	*validation
	out      string // the output directory of the build
	binaries string // the directory of the release's assets, or ""
	manifest wheelsManifest
	noted    map[string]string // the digest of each wheel's binary in the manifest, by file name
	// What the wheels have to carry.
	readme           string
	license, notices []byte
	// The command that starts a Python 3, nil when there is none.
	python []string
}

// runValidatePyPI checks the wheels of build-pypi before they are uploaded: a
// file name PyPI has seen can never be used again, even after a deletion.
//
// The second build, twine and the smoke test each run only when nothing was
// wrong before.
func runValidatePyPI(ctx context.Context, c *call, args []string) error {
	set := newFlags()
	version := set.String("version", "", "version the wheels have to be, X.Y.Z")
	binaries := set.String("binaries", "", "directory with the release's assets the wheels were built from")
	smoke := set.Bool("smoke", false, "install the wheel for this system into a virtual environment and run it")
	positional, err := parse(set, args, 1)
	if err != nil {
		return err
	}
	v, err := c.newWheelsValidation(positional[0], *binaries)
	if err != nil {
		return err
	}
	if isSet(set, "version") && *version != v.version {
		v.problemf("the wheels are %s, expected %q", v.version, *version)
	}
	v.checkManifest()
	c.printf("PyPI wheels %s:\n", v.version)
	wheels := v.checkWheels()
	if v.binaries != "" && len(v.problems) == 0 {
		v.checkSecondBuild(v.out, wheelsDir, v.files(), v.buildAgain)
	}
	if len(v.problems) == 0 {
		v.python = v.findPython(ctx)
		v.twineCheck(ctx, wheels)
	}
	if *smoke && len(v.problems) == 0 {
		v.smoke(ctx, wheels)
	}
	err = v.err()
	if err == nil {
		c.printf("validate-pypi: ok\n")
	}
	return err
}

// newWheelsValidation reads the manifest in the directory out, and what the
// wheels are held to.
func (c *call) newWheelsValidation(out, binaries string) (*wheelsValidation, error) {
	if err := c.inCheckout(); err != nil {
		return nil, err
	}
	v := &wheelsValidation{noted: map[string]string{}}
	var err error
	if v.out, err = c.path(out); err != nil {
		return nil, err
	}
	if v.binaries, err = c.optionalPath(binaries); err != nil {
		return nil, err
	}
	data, err := readFile(filepath.Join(v.out, manifestName))
	if err != nil {
		return nil, err
	}
	if err = json.Unmarshal(data, &v.manifest); err != nil {
		return nil, fmt.Errorf("%s is not the manifest of a build: %w", manifestName, err)
	}
	// The version goes into paths and into the second build.
	if !releaseVersion.MatchString(v.manifest.Version) {
		return nil, fmt.Errorf("the version of %s is %q, not X.Y.Z", manifestName, v.manifest.Version)
	}
	v.validation = c.newValidation(v.manifest.Version)
	for _, wheel := range v.manifest.Wheels {
		v.noted[wheel.File] = wheel.SHA256
	}
	err = v.readTexts()
	return v, err
}

// readTexts reads the texts every wheel carries: the notices of the release,
// or without --binaries those of the repository.
func (v *wheelsValidation) readTexts() (err error) {
	if v.readme, err = v.readDescription(pypiReadme); err != nil {
		return err
	}
	if v.license, err = readFile(v.repository(licenseName)); err != nil {
		return err
	}
	notices := v.repository(noticesName)
	if v.binaries != "" {
		notices = filepath.Join(v.binaries, noticesName)
	}
	v.notices, err = readFile(notices)
	return err
}

// files are the names of the wheels of the version, one for each target.
func (v *wheelsValidation) files() []string {
	var files []string
	for _, target := range releasetargets.All() {
		files = append(files, wheelFile(v.version, target))
	}
	return files
}

// buildAgain builds the wheels a second time, into out.
func (v *wheelsValidation) buildAgain(out string) error {
	_, err := build{places: v.places, binaries: v.binaries, version: v.version, out: out}.wheels()
	return err
}

// checkManifest holds the manifest to the wheels of the version, in order.
func (v *wheelsValidation) checkManifest() {
	if !v.manifest.Verified {
		v.problemf("the wheels were built from binaries that were not held to checksums.txt (--allow-unverified)")
	}
	var want, got []wheelNote
	for _, target := range releasetargets.All() {
		want = append(want, wheelNote{File: wheelFile(v.version, target), Tag: target.WheelTag, Asset: target.Asset})
	}
	for _, wheel := range v.manifest.Wheels {
		wheel.SHA256 = "" // checkPackedBinary holds the binary to it
		got = append(got, wheel)
	}
	if !slices.Equal(got, want) {
		v.problemf("%s lists %+v, expected %+v", manifestName, got, want)
	}
}

// checkWheels checks the folder and each wheel of the version, and returns
// the paths of the wheels in the order of releasetargets.All. No name from
// the manifest is opened.
func (v *wheelsValidation) checkWheels() []string {
	v.checkFolder(filepath.Join(v.out, wheelsDir), v.files())
	var paths []string
	for _, target := range releasetargets.All() {
		name := wheelFile(v.version, target)
		path, data, err := v.readPackage(filepath.Join(v.out, wheelsDir, name))
		if err != nil {
			v.problemf("%s: %v", name, err)
			continue
		}
		v.checkWheel(name, target, data)
		v.printf("  %s  %d bytes\n", name, len(data))
		paths = append(paths, path)
	}
	return paths
}

// checkWheel checks one wheel.
func (v *wheelsValidation) checkWheel(label string, target releasetargets.Target, data []byte) {
	before := len(v.problems)
	distInfo, scripts := wheelPaths(v.version)
	script := scripts + target.Executable(commandName)
	names := []string{
		"arcane_mcp/__init__.py", "arcane_mcp/__main__.py", script,
		distInfo + "METADATA", distInfo + "WHEEL", distInfo + "entry_points.txt",
		distInfo + "licenses/LICENSE", distInfo + "licenses/THIRD_PARTY_NOTICES", distInfo + "RECORD",
	}
	contents := v.readArchive(label, data, names, script)
	if contents == nil {
		return
	}
	v.checkRecord(label, names, contents)
	v.checkTags(label, target, string(contents[distInfo+"WHEEL"]))
	v.checkMetadata(label, string(contents[distInfo+"METADATA"]))
	// One console script, and never one named like the binary, whose place it
	// would take.
	const wantEntryPoints = "[console_scripts]\njmrplens-arcane-mcp = arcane_mcp:main\n"
	if got := string(contents[distInfo+"entry_points.txt"]); got != wantEntryPoints {
		v.problemf("%s: entry_points.txt is %q, expected %q", label, got, wantEntryPoints)
	}
	if !bytes.Equal(contents[distInfo+"licenses/LICENSE"], v.license) {
		v.problemf("%s: licenses/LICENSE is not the repository's", label)
	}
	if !bytes.Equal(contents[distInfo+"licenses/THIRD_PARTY_NOTICES"], v.notices) {
		v.problemf("%s: licenses/THIRD_PARTY_NOTICES is not the release's", label)
	}
	if !bytes.Contains(contents["arcane_mcp/__init__.py"], fmt.Appendf(nil, "\n__version__ = %q\n", v.version)) {
		v.problemf("%s: arcane_mcp.__version__ is not %s", label, v.version)
	}
	if binary, found := contents[script]; found {
		v.checkPackedBinary(label, target, binary, v.noted[label], v.binaries)
	}
	if len(v.problems) == before {
		v.checkAsBuilt(label, data, contents, v.texts(target, contents[script]))
	}
}

// texts are the entries of a wheel as a build writes them, but for WHEEL,
// which names the program that wrote it, and RECORD, which has its digest.
// checkTags and checkRecord hold those two.
func (v *wheelsValidation) texts(target releasetargets.Target, binary []byte) []entry {
	distInfo, _ := wheelPaths(v.version)
	entries := wheelEntries(v.version, v.readme, releaseFiles{license: v.license, notices: v.notices}, releaseBinary{Target: target, data: binary})
	return slices.DeleteFunc(entries, func(e entry) bool { return e.name == distInfo+"WHEEL" || e.name == distInfo+"RECORD" })
}

// checkRecord holds RECORD, the last of names, to the entries: a line for
// each with its digest and size, in their order, and its own without them.
func (v *wheelsValidation) checkRecord(label string, names []string, contents map[string][]byte) {
	record := names[len(names)-1]
	var want []string
	for _, name := range names[:len(names)-1] {
		if data, found := contents[name]; found {
			want = append(want, recordLine(name, data))
		}
	}
	want = append(want, record+",,\n")
	got := slices.Collect(strings.Lines(string(contents[record])))
	before := len(v.problems)
	for _, line := range want {
		if !slices.Contains(got, line) {
			v.problemf("%s: RECORD lacks the line %q", label, line)
		}
	}
	for _, line := range got {
		if !slices.Contains(want, line) {
			v.problemf("%s: RECORD has the line %q, which is no entry's", label, line)
		}
	}
	if len(v.problems) == before && !slices.Equal(got, want) {
		v.problemf("%s: RECORD does not list each entry once and in their order", label)
	}
}

// headerLine is one header of METADATA or WHEEL. Its value neither begins nor
// ends in a space, which an installer takes off.
var headerLine = regexp.MustCompile(`^([A-Za-z0-9-]+): ([^\x00-\x20\x7f]|[^\x00-\x20\x7f][^\x00-\x1f\x7f]*[^\x00-\x20\x7f])$`)

// readHeaders reads the headers of METADATA or WHEEL, by their name in lower
// case, and the text after the first empty line.
//
// An installer reads these files as an email: the case of a name does not
// count, a line that begins with a space goes on with the one before, and a
// carriage return ends a line. A build writes neither of the last two, so
// they are refused, and no header can hide in them.
func readHeaders(text string) (headers map[string][]string, body string, err error) {
	if !utf8.ValidString(text) {
		return nil, "", errors.New("it is not UTF-8")
	}
	head, body, _ := strings.Cut(text, "\n\n")
	headers = map[string][]string{}
	for line := range strings.SplitSeq(strings.TrimSuffix(head, "\n"), "\n") {
		header := headerLine.FindStringSubmatch(line)
		if header == nil {
			return nil, "", fmt.Errorf("the line %q is not a header", line)
		}
		name := strings.ToLower(header[1])
		headers[name] = append(headers[name], header[2])
	}
	return headers, body, nil
}

// checkHeader wants a header of file once, with one value.
func (v *wheelsValidation) checkHeader(label, file string, headers map[string][]string, name, want string) {
	if got := headers[strings.ToLower(name)]; !slices.Equal(got, []string{want}) {
		v.problemf("%s: %s %s is %q, expected %q", label, file, name, got, want)
	}
}

// checkTags holds WHEEL to the tags of the file name, with a line for each.
func (v *wheelsValidation) checkTags(label string, target releasetargets.Target, text string) {
	headers, _, err := readHeaders(text)
	if err != nil {
		v.problemf("%s: WHEEL: %v", label, err)
		return
	}
	v.checkHeader(label, "WHEEL", headers, "Wheel-Version", "1.0")
	v.checkHeader(label, "WHEEL", headers, "Root-Is-Purelib", "false")
	var want []string
	for tag := range strings.SplitSeq(target.WheelTag, ".") {
		want = append(want, "py3-none-"+tag)
	}
	if got := headers["tag"]; !slices.Equal(got, want) {
		v.problemf("%s: WHEEL has the tags %q, the file name says %q", label, got, want)
	}
}

// requiredMetadata are the headers METADATA must have, beside the version.
var requiredMetadata = [][2]string{
	{"Metadata-Version", "2.4"},
	{"Name", "jmrplens-arcane-mcp"},
	{"License-Expression", "BSD-3-Clause"},
	{"Description-Content-Type", "text/markdown"},
	{"Requires-Python", ">=3.9"},
}

// requiredURLs are the project's pages METADATA must name.
var requiredURLs = [][2]string{
	{"Issues", "https://github.com/jmrplens/arcane-mcp/issues"},
	{"Security", "https://github.com/jmrplens/arcane-mcp/security/policy"},
	{"Repository", "https://github.com/jmrplens/arcane-mcp"},
}

// checkMetadata holds METADATA to core metadata 2.4, to this project, and to
// the description in the repository.
func (v *wheelsValidation) checkMetadata(label, text string) {
	headers, description, err := readHeaders(text)
	if err != nil {
		v.problemf("%s: METADATA: %v", label, err)
		return
	}
	v.checkHeader(label, "METADATA", headers, "Version", v.version)
	for _, required := range requiredMetadata {
		v.checkHeader(label, "METADATA", headers, required[0], required[1])
	}
	if len(headers["license"]) != 0 {
		v.problemf("%s: METADATA has the old License field, which PyPI refuses beside License-Expression", label)
	}
	for _, classifier := range headers["classifier"] {
		if strings.HasPrefix(classifier, "License ::") {
			v.problemf("%s: METADATA has the classifier %q beside License-Expression", label, classifier)
		}
	}
	if got, want := headers["license-file"], []string{"LICENSE", "THIRD_PARTY_NOTICES"}; !slices.Equal(got, want) {
		v.problemf("%s: METADATA License-File is %q, expected %q", label, got, want)
	}
	v.checkProjectURLs(label, headers["project-url"])
	if description != v.readme {
		v.problemf("%s: the description is not %s", label, pypiReadme)
	}
	if !slices.Contains(strings.Split(description, "\n"), nameLine) {
		v.problemf("%s: the description lacks the line '%s'", label, nameLine)
	}
}

// checkProjectURLs holds the Project-URL headers, each "<label>, <url>", to
// the pages of the project. PyPI takes one with other spaces around the comma.
func (v *wheelsValidation) checkProjectURLs(label string, values []string) {
	urls := map[string][]string{}
	for _, value := range values {
		name, url, _ := strings.Cut(value, ",")
		name = strings.TrimSpace(name)
		urls[name] = append(urls[name], strings.TrimSpace(url))
	}
	for _, required := range requiredURLs {
		if got := urls[required[0]]; !slices.Equal(got, []string{required[1]}) {
			v.problemf("%s: METADATA Project-URL %s is %q, expected %q", label, required[0], got, required[1])
		}
	}
}

// pythonCommands are the commands that may start a Python 3 on a system, in
// the order they are tried. The installer of python.org for Windows has no
// python3.exe: it has python.exe and the launcher py.exe.
func pythonCommands(goos string) [][]string {
	commands := [][]string{{"python3"}, {"python"}}
	if goos == "windows" {
		commands = append(commands, []string{"py", "-3"})
	}
	return commands
}

// findPython is the first command that is a Python 3, or nil. It asks for the
// version, because the python3 of a Windows without Python opens the Store.
func (v *wheelsValidation) findPython(ctx context.Context) []string {
	for _, command := range pythonCommands(v.goos) {
		printed, err := v.output(ctx, append(slices.Clone(command), "--version"), nil)
		if err == nil && strings.HasPrefix(printed, "Python 3.") {
			return command
		}
	}
	return nil
}

// succeeds runs a program that has to end well. When it does not, all it said
// is a problem: twine and venv say what is wrong on standard output.
func (v *wheelsValidation) succeeds(ctx context.Context, what string, argv []string) bool {
	printed, err := v.output(ctx, argv, nil)
	if err != nil {
		v.problemf("%s failed: %v\n%s", what, err, strings.TrimSpace(printed))
		return false
	}
	return true
}

// findTwine is a program that prints whether its Python has twine.
const findTwine = "import importlib.util; print(importlib.util.find_spec('twine') is not None)"

// twineCheck runs `twine check --strict`, which reads the metadata as PyPI
// does. Without twine it says so: scripts/upload-pypi.sh runs the same check
// with the pinned one before it uploads.
func (v *wheelsValidation) twineCheck(ctx context.Context, wheels []string) {
	const skipped = "twine check skipped (scripts/upload-pypi.sh runs its own)"
	if v.python == nil {
		v.printf("  there is no Python 3 here: %s\n", skipped)
		return
	}
	found, err := v.output(ctx, slices.Concat(v.python, []string{"-c", findTwine}), nil)
	if err != nil {
		v.problemf("looking for twine failed: %v", err)
		return
	}
	if strings.TrimSpace(found) != "True" {
		v.printf("  twine is not installed here: %s\n", skipped)
		return
	}
	if v.succeeds(ctx, "twine check --strict", slices.Concat(v.python, []string{"-m", "twine", "check", "--strict", "--"}, wheels)) {
		v.printf("  twine check --strict: passed\n")
	}
}

// smoke installs the wheel for this system into a new virtual environment,
// without an index, and runs what it installed. wheels are all six.
func (v *wheelsValidation) smoke(ctx context.Context, wheels []string) {
	target, found := releasetargets.For(v.goos, v.goarch)
	if !found {
		v.printf("  smoke test skipped: no wheel for %s/%s\n", v.goos, v.goarch)
		return
	}
	if v.python == nil {
		v.problemf("--smoke needs a Python 3, and none of %q is one", pythonCommands(v.goos))
		return
	}
	tmp, err := os.MkdirTemp("", "arcane-mcp-pypi-smoke-")
	if err != nil {
		v.problemf("the smoke test has no directory: %v", err)
		return
	}
	defer func() { _ = os.RemoveAll(tmp) }()
	wheel := wheels[slices.Index(releasetargets.All(), target)]
	bin, installed := v.install(ctx, filepath.Join(tmp, "venv"), wheel)
	if installed && v.runInstalled(ctx, bin, v.noted[wheelFile(v.version, target)]) {
		v.uvx(ctx, wheel, tmp)
	}
}

// install makes a virtual environment and installs the wheel into it. bin is
// the directory of the environment's commands.
func (v *wheelsValidation) install(ctx context.Context, venv, wheel string) (bin string, installed bool) {
	bin = filepath.Join(venv, "bin")
	if v.goos == "windows" {
		bin = filepath.Join(venv, "Scripts")
	}
	installed = v.succeeds(ctx, "making a virtual environment", slices.Concat(v.python, []string{"-m", "venv", venv})) &&
		v.succeeds(ctx, "pip install", []string{
			v.command(bin, "python"), "-m", "pip", "install", "--quiet", "--no-index", "--no-deps",
			"--disable-pip-version-check", "--", wheel,
		})
	return bin, installed
}

// command is the path of a command in the directory bin.
func (v *wheelsValidation) command(bin, name string) string {
	return filepath.Join(bin, releasetargets.Target{GOOS: v.goos}.Executable(name))
}

// runInstalled checks both commands pip has to install and runs them, and
// says whether they are there. A client may start either one, so each has to
// hold an MCP session: that --version works does not show that the launcher
// hands its input and output on. digest is the release binary's.
func (v *wheelsValidation) runInstalled(ctx context.Context, bin, digest string) bool {
	command, launcher := v.command(bin, commandName), v.command(bin, packageName)
	if !v.checkInstalled(command, digest) || !v.checkInstalled(launcher, "") {
		return false
	}
	v.checkVersion(ctx, commandName+" --version", []string{command, "--version"}, nil)
	v.checkVersion(ctx, packageName+" --version", []string{launcher, "--version"}, nil)
	v.checkVersion(ctx, "python -m arcane_mcp --version", []string{v.command(bin, "python"), "-m", wheelModule, "--version"}, nil)
	v.checkSession(ctx, commandName, []string{command}, nil)
	v.checkSession(ctx, packageName, []string{launcher}, nil)
	return true
}

// uvx runs the wheel offline in both ways the documentation shows: the binary
// by its own name, and the console script named after the distribution.
func (v *wheelsValidation) uvx(ctx context.Context, wheel, tmp string) {
	uv, err := exec.LookPath("uv")
	if err != nil {
		v.printf("  uv is not on PATH: uvx check skipped\n")
		return
	}
	env := []string{
		"UV_CACHE_DIR=" + filepath.Join(tmp, "uv-cache"), "UV_TOOL_DIR=" + filepath.Join(tmp, "uv-tools"),
		"UV_PYTHON_DOWNLOADS=never", "UV_NO_CONFIG=1",
	}
	for _, name := range []string{commandName, packageName} {
		v.checkVersion(ctx, "uvx --offline --from <wheel> "+name+" --version",
			[]string{uv, "tool", "run", "--offline", "--from", wheel, name, "--version"}, env)
	}
}
