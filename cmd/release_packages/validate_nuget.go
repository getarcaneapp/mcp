// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json/v2"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/jmrplens/arcane-mcp/v3/internal/releasetargets"
)

// nugetValidation is a validation of the NuGet packages: what a build wrote,
// and what it has to agree with. A version that is on nuget.org can be hidden
// and never replaced, so all of this runs before the push.
type nugetValidation struct {
	*validation
	out      string // the output directory of the build
	binaries string // the directory of the release's assets, or ""
	commit   string // the one manifest.json records, or ""

	files            nugetFiles
	license, notices []byte
	noticesPath      string
}

// runValidateNuGet checks the packages in the output directory of a build.
func runValidateNuGet(ctx context.Context, c *call, args []string) error {
	set := newFlags()
	version := set.String("version", "", "the version the packages have to be")
	binaries := set.String("binaries", "", "the release's assets the packages were built from: compare with them, and build again")
	smoke := set.Bool("smoke", false, "install the tool and run it through dnx (.NET 10 SDK or later)")
	dotnet := set.String("dotnet", "dotnet", "the dotnet executable for --smoke")
	args, err := parse(set, args, 1)
	if err != nil {
		return err
	}
	n, manifest, err := c.openNuGet(args[0], *binaries)
	if err != nil {
		return err
	}
	n.checkOffline(manifest, *version)
	if *smoke && len(n.problems) == 0 {
		n.checkSmoke(ctx, *dotnet, manifest.Packages)
	}
	if len(n.problems) == 0 {
		c.printf("validate-nuget: ok\n")
	}
	return n.err()
}

// openNuGet reads the manifest of a build in the directory out, and what its
// packages are compared with. Without all of it there is nothing to check.
func (c *call) openNuGet(out, binaries string) (*nugetValidation, nugetManifest, error) {
	refused := func(err error) (*nugetValidation, nugetManifest, error) { return nil, nugetManifest{}, err }
	if err := c.inCheckout(); err != nil {
		return refused(err)
	}
	n := &nugetValidation{}
	var err error
	if n.out, err = c.path(out); err != nil {
		return refused(err)
	}
	if n.binaries, err = c.optionalPath(binaries); err != nil {
		return refused(err)
	}
	manifest, err := readNuGetManifest(filepath.Join(n.out, manifestName))
	if err != nil {
		return refused(err)
	}
	n.validation = c.newValidation(manifest.Version)
	n.commit = orEmpty(manifest.Commit)
	err = n.readExpected()
	return n, manifest, err
}

// readNuGetManifest reads what the build wrote about itself. Its version and
// commit go into the second build, so nothing is checked with a wrong one.
func readNuGetManifest(path string) (nugetManifest, error) {
	data, err := readFile(path)
	if err != nil {
		return nugetManifest{}, err
	}
	var manifest nugetManifest
	if err = json.Unmarshal(data, &manifest); err != nil {
		return nugetManifest{}, fmt.Errorf("%s is not the manifest of a build: %w", path, err)
	}
	if !releaseVersion.MatchString(manifest.Version) {
		return nugetManifest{}, fmt.Errorf("the version of manifest.json is %q, not X.Y.Z", manifest.Version)
	}
	if manifest.Commit != nil && !fullCommit.MatchString(*manifest.Commit) {
		return nugetManifest{}, fmt.Errorf("the commit of manifest.json is %q, not a full commit SHA", *manifest.Commit)
	}
	return manifest, nil
}

// readExpected reads what the packages took from the repository, and the
// notices: the release's, or without its assets the repository's.
func (n *nugetValidation) readExpected() error {
	n.noticesPath = n.repository(noticesName)
	if n.binaries != "" {
		n.noticesPath = filepath.Join(n.binaries, noticesName)
	}
	var err error
	if n.files, err = n.nugetFiles(n.version); err != nil {
		return err
	}
	var errNotices error
	n.license, err = readFile(n.repository(licenseName))
	n.notices, errNotices = readFile(n.noticesPath)
	return errors.Join(err, errNotices)
}

// checkOffline is every check that starts no program. The second build is the
// longest one, and says nothing more once something is wrong.
func (n *nugetValidation) checkOffline(manifest nugetManifest, version string) {
	n.printf("NuGet packages %s:\n", n.version)
	for i, p := range n.checkManifest(manifest, version) {
		n.checkPackage(i, p)
	}
	if n.binaries == "" || len(n.problems) != 0 {
		return
	}
	var files []string
	for _, p := range manifest.Packages {
		files = append(files, p.File)
	}
	n.checkSecondBuild(n.out, nugetFolder, files, func(out string) error {
		_, err := build{places: n.places, binaries: n.binaries, version: n.version, out: out}.buildNuGet(n.commit)
		return err
	})
}

// checkManifest holds the manifest to the version that was asked for, if any,
// and to the seven packages, and their folder to exactly those. It returns
// the packages, or none when they are not the ones expected.
func (n *nugetValidation) checkManifest(manifest nugetManifest, version string) []nugetEntry {
	if version != "" && version != n.version {
		n.problemf("the packages are %s, expected %s", n.version, version)
	}
	if !manifest.Verified {
		n.problemf("the packages were built from binaries not held to checksums.txt (--allow-unverified)")
	}
	want := nugetPackages(n.version)
	files := make([]string, 0, len(want))
	for _, p := range want {
		files = append(files, p.File)
	}
	n.checkFolder(filepath.Join(n.out, nugetFolder), files)
	listed := make([]string, 0, len(manifest.Packages))
	for _, p := range manifest.Packages {
		listed = append(listed, p.File)
	}
	same := func(got, want nugetEntry) bool { // the digest is held to the binary
		return got.File == want.File && got.ID == want.ID && orEmpty(got.RID) == orEmpty(want.RID) && orEmpty(got.Asset) == orEmpty(want.Asset)
	}
	if !slices.EqualFunc(manifest.Packages, want, same) {
		n.problemf("manifest.json lists %q, expected %q in this order (runtime packages first), each with its id, rid and asset", listed, files)
		return nil
	}
	return manifest.Packages
}

// orEmpty is a text that may be null, which is then "".
func orEmpty(text *string) string {
	if text == nil {
		return ""
	}
	return *text
}

// checkPackage checks one package, the one at the place i in the manifest:
// the six of releasetargets.All, and then the pointer.
func (n *nugetValidation) checkPackage(i int, p nugetEntry) {
	_, data, err := n.readPackage(filepath.Join(n.out, nugetFolder, p.File))
	if err != nil {
		n.problemf("%v", err)
		return
	}
	before := len(n.problems)
	n.checkSignable(p.File, data)
	built := nugetPacker{version: n.version, commit: n.commit, files: n.files, license: n.license, notices: n.notices}
	var contents map[string][]byte
	var want []entry
	if targets := releasetargets.All(); i < len(targets) {
		contents = n.checkRuntime(p, targets[i], data)
		// The binary has been held to its digest.
		packed := contents[nugetRuntimeDir(targets[i])+targets[i].Executable(commandName)]
		want = built.runtime(releaseBinary{Target: targets[i], data: packed})
	} else {
		contents, want = n.checkPointer(p, data), built.pointer()
	}
	if len(n.problems) == before {
		n.checkAsBuilt(p.File, data, contents, want)
	}
	n.printf("  %s  %d bytes\n", p.File, len(data))
}

// checkRuntime checks the package of one runtime identifier, and returns its
// entries.
func (n *nugetValidation) checkRuntime(p nugetEntry, target releasetargets.Target, data []byte) map[string][]byte {
	name := target.Executable(commandName)
	settings, binaryName := nugetRuntimeDir(target)+"DotnetToolSettings.xml", nugetRuntimeDir(target)+name
	contents := n.checkContents(p, data, nugetRuntimeTypes, []string{settings, binaryName}, binaryName)
	command := `Name="` + commandName + `" EntryPoint="` + name + `" Runner="executable"`
	n.checkSettings(p.File, contents[settings], command, nil)
	if packed, found := contents[binaryName]; found { // else it has been reported
		n.checkPackedBinary(p.File, target, packed, orEmpty(p.SHA256), n.binaries)
	}
	return contents
}

// checkPointer checks the package that names the other six, and returns its
// entries.
func (n *nugetValidation) checkPointer(p nugetEntry, data []byte) map[string][]byte {
	contents := n.checkContents(p, data, nugetPointerTypes, []string{nugetPointerSettingsName, nugetServerName}, "")
	var packages []string
	for _, target := range releasetargets.All() {
		packages = append(packages, `RuntimeIdentifier="`+target.RID+`" Id="`+packageName+"."+target.RID+`"`)
	}
	n.checkSettings(p.File, contents[nugetPointerSettingsName], `Name="`+commandName+`"`, packages)
	// The repository's README has the line the MCP Registry looks for:
	// readDescription has seen to it.
	if string(contents[nugetReadmeName]) != n.files.readme {
		n.problemf("%s: %s is not %s", p.File, nugetReadmeName, nugetReadme)
	}
	if !bytes.Equal(contents[nugetServerName], n.files.server) {
		n.problemf("%s: %s is not the nuget entry of %s at %s", p.File, nugetServerName, nugetServer, n.version)
	}
	if name := string(readObject(n.files.server).get("name")); name != `"`+serverName+`"` {
		n.problemf("%s: %s names the server %s, expected %q", p.File, nugetServerName, name, serverName)
	}
	return contents
}

// checkContents holds the entries of a package to those the build gives it,
// its own two after the nuspec, and checks the ones every package has.
func (n *nugetValidation) checkContents(p nugetEntry, data []byte, types, own []string, executable string) map[string][]byte {
	nuspec := p.ID + ".nuspec"
	names := slices.Concat([]string{nugetContentTypesName, nugetRelsName, nuspec}, own,
		[]string{nugetReadmeName, nugetIconName, licenseName, noticesName})
	contents := n.readArchive(p.File, data, names, executable)
	if !bytes.Contains(contents[nugetRelsName], []byte(`"/`+nuspec+`"`)) {
		n.problemf("%s: %s does not name /%s", p.File, nugetRelsName, nuspec)
	}
	n.checkNuspec(p, contents[nuspec], types)
	for _, same := range []struct {
		name string
		want []byte
		of   string
	}{
		{licenseName, n.license, "the repository's"},
		{noticesName, n.notices, n.noticesPath},
		{nugetIconName, n.files.icon, nugetIcon},
	} {
		if got, found := contents[same.name]; !found || !bytes.Equal(got, same.want) {
			n.problemf("%s: %s is not %s", p.File, same.name, same.of)
		}
	}
	return contents
}

// checkNuspec holds a nuspec to the metadata the build writes: its elements
// in the namespace of a nuspec, with their attributes and their texts.
func (n *nugetValidation) checkNuspec(p nugetEntry, data []byte, types []string) {
	root, err := parseXML(data)
	if err != nil {
		n.problemf("%s: the nuspec does not parse: %v", p.File, err)
		return
	}
	metadata := root.all(nuspecNamespace, "metadata")
	if len(metadata) != 1 {
		n.problemf("%s: the nuspec has %d metadata elements, expected one", p.File, len(metadata))
		return
	}
	for _, want := range []struct{ name, attributes, text string }{
		{"id", "", p.ID},
		{"version", "", n.version},
		{"authors", "", nugetAuthors},
		{"license", `type="expression"`, "BSD-3-Clause"},
		{"licenseUrl", "", nugetLicensePage},
		{"projectUrl", "", docsURL},
		{"repository", nugetRepository(n.commit), ""},
		{"releaseNotes", "", nugetNotesURL(n.version)},
		{"copyright", "", xmlText(n.files.copyright)},
		{"readme", "", nugetReadmeName},
		{"icon", "", nugetIconName},
	} {
		n.checkElements(p.File+": the nuspec's "+want.name, metadata[0].all(nuspecNamespace, want.name), describeXML(want.attributes, want.text))
	}
	described := metadata[0].all(nuspecNamespace, "description")
	if len(described) != 1 || strings.TrimSpace(described[0].Text) == "" {
		n.problemf("%s: the nuspec has no description", p.File)
	}
	var wantTypes []string
	for _, t := range types {
		wantTypes = append(wantTypes, describeXML(`name="`+t+`"`, ""))
	}
	n.checkElements(p.File+": the nuspec's package types", metadata[0].all(nuspecNamespace, "packageType"), wantTypes...)
}

// checkSettings holds a DotnetToolSettings.xml to one command, with these
// attributes, and to the packages it names.
func (n *nugetValidation) checkSettings(label string, data []byte, command string, packages []string) {
	root, err := parseXML(data)
	if err != nil {
		n.problemf("%s: DotnetToolSettings.xml does not parse: %v", label, err)
		return
	}
	if root.XMLName != (xml.Name{Local: "DotNetCliTool"}) || root.attributes() != `Version="2"` {
		n.problemf("%s: DotnetToolSettings.xml is not a version 2 DotNetCliTool", label)
		return
	}
	n.checkElements(label+": the commands", root.all("", "Command"), describeXML(command, ""))
	lists := root.all("", "RuntimeIdentifierPackages")
	if (len(lists) == 0) != (len(packages) == 0) {
		n.problemf("%s: DotnetToolSettings.xml has %d RuntimeIdentifierPackages for %d packages", label, len(lists), len(packages))
	}
	want := make([]string, 0, len(packages))
	for _, p := range packages {
		want = append(want, describeXML(p, ""))
	}
	n.checkElements(label+": the runtime packages", root.all("", "RuntimeIdentifierPackage"), want...)
}

// checkElements holds elements to their descriptions, in the same order.
func (n *nugetValidation) checkElements(label string, elements []xmlElement, want ...string) {
	got := make([]string, 0, len(elements))
	for _, e := range elements {
		got = append(got, describeXML(e.attributes(), e.Text))
	}
	if !slices.Equal(got, want) {
		n.problemf("%s: %s, expected %s", label, got, want)
	}
}

// xmlElement is any element of a document.
type xmlElement struct {
	XMLName    xml.Name
	Attributes []xml.Attr   `xml:",any,attr"`
	Text       string       `xml:",innerxml"` // with the elements and the escapes in it
	Children   []xmlElement `xml:",any"`
}

// xmlLimit is how much of a document parseXML reads. The longest that the
// build writes has less than 2 kB; what is cut here does not parse.
const xmlLimit = 1_000_000

// parseXML reads a document that begins as the build writes one, and has
// nothing after its root: the decoder alone passes over what is around it.
func parseXML(data []byte) (xmlElement, error) {
	if !bytes.HasPrefix(data, []byte(xmlHead+"<")) {
		return xmlElement{}, errors.New("it does not begin with the XML declaration and an element")
	}
	in := xml.NewDecoder(io.LimitReader(bytes.NewReader(data), xmlLimit))
	var root xmlElement
	if err := in.Decode(&root); err != nil {
		return xmlElement{}, fmt.Errorf("reading XML: %w", err)
	}
	if rest := data[in.InputOffset():]; len(bytes.TrimSpace(rest)) != 0 {
		return xmlElement{}, fmt.Errorf("%q comes after its root element", rest)
	}
	return root, nil
}

// all are the elements of a name in a namespace, at any depth below e.
func (e xmlElement) all(namespace, name string) []xmlElement {
	var found []xmlElement
	for _, child := range e.Children {
		if child.XMLName == (xml.Name{Space: namespace, Local: name}) {
			found = append(found, child)
		}
		found = append(found, child.all(namespace, name)...)
	}
	return found
}

// attributes are those of an element, in their order and as they are written.
func (e xmlElement) attributes() string {
	var all []string
	for _, a := range e.Attributes {
		name := strings.TrimPrefix(a.Name.Space+":"+a.Name.Local, ":")
		all = append(all, name+"="+strconv.Quote(a.Value))
	}
	return strings.Join(all, " ")
}

// describeXML is an element for a message and to compare it.
func describeXML(attributes, text string) string { return "<" + attributes + ">" + text }

// The records of a zip that checkSignable reads, by their first four bytes,
// and the size each has without its name, extra field and comment.
const (
	zipLocal, zipLocalSize         = "PK\x03\x04", 30
	zipDirectory, zipDirectorySize = "PK\x01\x02", 46
	zipEnd, zipEndSize             = "PK\x05\x06", 22
	zip64Locator, zip64LocatorSize = "PK\x06\x07", 20
)

// The largest numbers of a zip's fields: they say that the real one is in a
// zip64 record.
const (
	zipMax16 = 0xffff
	zipMax32 = 0xffffffff
)

// zipDescriptor is the flag of an entry whose size and CRC come after it.
const zipDescriptor = 0x8

// nugetSignature is the entry nuget.org adds to a package.
const nugetSignature = ".signature.p7s"

// checkSignable refuses an archive that nuget.org's signature would not leave
// intact. The signature is one more entry, stored, and its record in the
// directory: whoever verifies a package takes both out again and has to get
// the bytes the release attested.
//
// It reads the records itself, because archive/zip understands every form and
// does not say which one it met. checkForm refuses all of these too, without
// saying which one it is.
func (v *validation) checkSignable(label string, data []byte) {
	end := bytes.LastIndex(data, []byte(zipEnd))
	if end < 0 || end+zipEndSize > len(data) {
		v.problemf("%s: no end-of-central-directory record", label)
		return
	}
	if end+zipEndSize != len(data) {
		v.problemf("%s: an archive comment follows the end of the central directory", label)
	}
	le := binary.LittleEndian
	count, size, offset := le.Uint16(data[end+10:]), le.Uint32(data[end+12:]), le.Uint32(data[end+16:])
	if hasRecord(data, end-zip64LocatorSize, zip64Locator, zip64LocatorSize) || count == zipMax16 || size == zipMax32 || offset == zipMax32 {
		v.problemf("%s: the archive is in zip64 form", label)
		return
	}
	at := int(offset)
	for range count {
		next := v.checkRecord(label, data, at)
		if next == 0 {
			v.problemf("%s: broken central directory at offset %d", label, at)
			return
		}
		at = next
	}
}

// hasRecord says whether data has a record of this kind at an offset, whole
// but for what follows its fixed part.
func hasRecord(data []byte, at int, kind string, size int) bool {
	return at >= 0 && at+size <= len(data) && string(data[at:at+len(kind)]) == kind
}

// checkRecord holds one record of the central directory, and the header of
// the entry it is about, to checkSignable's rules. It returns the offset of
// the next record, or 0 when there is none at this one.
func (v *validation) checkRecord(label string, data []byte, at int) int {
	if !hasRecord(data, at, zipDirectory, zipDirectorySize) {
		return 0
	}
	le := binary.LittleEndian
	flags, local := le.Uint16(data[at+8:]), int(le.Uint32(data[at+42:]))
	nameSize, extraSize, commentSize := int(le.Uint16(data[at+28:])), int(le.Uint16(data[at+30:])), int(le.Uint16(data[at+32:]))
	next := at + zipDirectorySize + nameSize + extraSize + commentSize
	if next > len(data) {
		return 0
	}
	name := string(data[at+zipDirectorySize:][:nameSize])
	if hasRecord(data, local, zipLocal, zipLocalSize) {
		flags |= le.Uint16(data[local+6:])
		extraSize += int(le.Uint16(data[local+28:]))
	} else {
		v.problemf("%s: %s has no header at offset %d", label, name, local)
	}
	if flags&zipDescriptor != 0 {
		v.problemf("%s: %s is written with a data descriptor", label, name)
	}
	if extraSize != 0 {
		v.problemf("%s: %s carries an extra field (zip64 or timestamps)", label, name)
	}
	if strings.EqualFold(name, nugetSignature) {
		v.problemf("%s: already carries %s", label, nugetSignature)
	}
	return next
}

// checkSmoke runs the smoke test with the dotnet that was asked for, by its
// whole path. An SDK can be anywhere, so the path is not held to the places
// this command may use, and its links are left alone: a program from a snap
// goes by the name of its link.
func (n *nugetValidation) checkSmoke(ctx context.Context, dotnet string, packages []nugetEntry) {
	name := dotnet
	if filepath.Base(name) != name { // a path, and not a name to look for
		name = against(n.working, name)
	}
	found, err := exec.LookPath(name)
	if err != nil {
		n.problemf("--smoke needs the .NET 10 SDK or later: %s is not on PATH (--dotnet)", dotnet)
		return
	}
	at := slices.IndexFunc(releasetargets.All(), func(t releasetargets.Target) bool { return t.GOOS == n.goos && t.GOARCH == n.goarch })
	if at < 0 {
		n.printf("  smoke test skipped: no package for %s/%s\n", n.goos, n.goarch)
		return
	}
	n.smoke(ctx, found, releasetargets.All()[at], orEmpty(packages[at].SHA256))
}

// smoke installs the tool from the packages and runs what was installed, and
// then has dnx do both. digest is that of the release's binary for target.
func (n *nugetValidation) smoke(ctx context.Context, dotnet string, target releasetargets.Target, digest string) {
	tmp, err := os.MkdirTemp("", "arcane-mcp-nuget-smoke-")
	if err != nil {
		n.problemf("the smoke test has no directory: %v", err)
		return
	}
	defer func() { _ = os.RemoveAll(tmp) }()
	env := nugetSmokeEnv(tmp)
	// --source replaces every feed: what is installed is these packages, and
	// never what nuget.org has.
	source, tools := filepath.Join(n.out, nugetFolder), filepath.Join(tmp, "tools")
	printed, err := n.output(ctx, []string{
		dotnet, "tool", "install", packageName, "--version", n.version, "--tool-path", tools, "--source", source,
	}, env)
	if err != nil { // dotnet says why on standard output
		n.problemf("dotnet tool install failed: %v%s", err, said([]byte(printed)))
		return
	}
	command := filepath.Join(tools, target.Executable(commandName))
	if !n.checkInstalled(command, digest) {
		return
	}
	n.checkCommand(ctx, "dotnet tool install", []string{command}, nil, env)
	// What `dnx` runs. Its options end at --.
	n.checkCommand(ctx, "dnx", []string{dotnet, "dnx", packageName + "@" + n.version, "--source", source}, []string{"--"}, env)
}

// nugetSmokeEnv keeps a smoke test inside tmp: NuGet has its package cache,
// its settings under the home, and a marker under XDG_DATA_HOME, and
// DOTNET_CLI_HOME moves none of these.
func nugetSmokeEnv(tmp string) []string {
	home := filepath.Join(tmp, "home")
	return []string{
		"HOME=" + home, "DOTNET_CLI_HOME=" + home,
		"XDG_DATA_HOME=" + filepath.Join(tmp, "data"),
		"NUGET_PACKAGES=" + filepath.Join(tmp, "packages"),
		"DOTNET_NOLOGO=1", "DOTNET_CLI_TELEMETRY_OPTOUT=1", "DOTNET_SKIP_FIRST_TIME_EXPERIENCE=1",
		"DOTNET_GENERATE_ASPNET_CERTIFICATE=false",
	}
}

// checkCommand runs a command for its version, with extra before the option,
// and then as an MCP client does.
func (n *nugetValidation) checkCommand(ctx context.Context, label string, argv, extra, env []string) {
	if n.checkVersion(ctx, label+": --version", slices.Concat(argv, extra, []string{"--version"}), env) {
		n.checkSession(ctx, label, argv, env)
	}
}
