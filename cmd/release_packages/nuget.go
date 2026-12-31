// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/jmrplens/arcane-mcp/v3/internal/releasetargets"
)

// The NuGet distribution is a .NET tool whose command is a native executable,
// in the layout the .NET 10 SDK has for a tool with one binary per platform
// (tool settings version 2). The pointer, jmrplens-arcane-mcp, names one
// package per runtime identifier, and each of those six carries one release
// binary, which its settings run directly. `dotnet tool install` and dnx read
// the pointer, fetch the package for the host and run the binary: nothing in
// the packages is .NET code.
//
// A package is a zip with an OPC content-types part and a nuspec, so packing
// one needs no .NET SDK.
const (
	nugetFolder      = "packages" // of the output directory
	nugetReadme      = "nuget/README.md"
	nugetIcon        = "site/public/logo-512.png"
	nugetServer      = "server.json" // the repository's entry in the MCP Registry
	nugetAuthors     = "José M. Requena Plens"
	nuspecNamespace  = "http://schemas.microsoft.com/packaging/2013/05/nuspec.xsd"
	nugetLicensePage = "https://licenses.nuget.org/BSD-3-Clause"
)

// The names of the entries every package has, beside its nuspec, the license
// and the notices.
const (
	nugetContentTypesName = "[Content_Types].xml"
	nugetRelsName         = "_rels/.rels"
	nugetReadmeName       = "README.md"
	nugetIconName         = "icon.png"
)

// The entries of the pointer alone. The SDK reads the tool's target framework
// from the path of its settings, though nothing here targets one.
const (
	nugetPointerSettingsName = "tools/" + releasetargets.ToolFramework + "/any/DotnetToolSettings.xml"
	nugetServerName          = ".mcp/server.json" // nuget.org shows how to configure a client from it
)

// The package types: what the SDK and nuget.org take a package for.
var (
	nugetPointerTypes = []string{"DotnetTool", "McpServer"}
	nugetRuntimeTypes = []string{"DotnetToolRidPackage"}
)

// xmlHead opens every XML part.
const xmlHead = `<?xml version="1.0" encoding="utf-8"?>` + "\n"

// nugetContentTypes has a Default for every extension the packages hold, the
// empty one included (the binaries of Linux and macOS, LICENSE and the
// notices). NuGet does not read it, but an OPC container must be well formed.
const nugetContentTypes = xmlHead + `<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types">
  <Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml" />
  <Default Extension="nuspec" ContentType="application/octet" />
  <Default Extension="xml" ContentType="application/octet" />
  <Default Extension="json" ContentType="application/octet" />
  <Default Extension="md" ContentType="application/octet" />
  <Default Extension="png" ContentType="application/octet" />
  <Default Extension="exe" ContentType="application/octet" />
  <Default Extension="" ContentType="application/octet" />
</Types>
`

// nugetManifest is the manifest.json of a build. publish-nuget.yml reads it.
type nugetManifest struct {
	Version  string       `json:"version"`
	Commit   *string      `json:"commit"` // null when the build was not told one
	Verified bool         `json:"verified"`
	Packages []nugetEntry `json:"packages"` // in the order they are pushed
}

// nugetEntry is a package in the manifest. The pointer's runtime identifier,
// asset and digest are null.
type nugetEntry struct {
	File   string  `json:"file"`
	ID     string  `json:"id"`
	RID    *string `json:"rid"`
	Asset  *string `json:"asset"`
	SHA256 *string `json:"sha256"` // of the binary
}

// nugetPackages are the seven packages of a version, in the order they are
// pushed: the pointer last, so that what it names is there when it arrives.
// The digests are for the build to add.
func nugetPackages(version string) []nugetEntry {
	var packages []nugetEntry
	for _, target := range releasetargets.All() {
		id := packageName + "." + target.RID
		packages = append(packages, nugetEntry{
			File: id + "." + version + ".nupkg", ID: id, RID: new(target.RID), Asset: new(target.Asset),
		})
	}
	return append(packages, nugetEntry{File: packageName + "." + version + ".nupkg", ID: packageName})
}

// fullCommit is a commit's whole SHA-1.
var fullCommit = regexp.MustCompile(`^[0-9a-f]{40}$`)

// runBuildNuGet builds the seven packages.
func runBuildNuGet(_ context.Context, c *call, args []string) error {
	set := newFlags()
	commit := set.String("commit", "", "commit of the release, 40 hex digits, for every nuspec")
	b, err := c.newBuild(set, args, "dist/nuget")
	if err != nil {
		return err
	}
	if isSet(set, "commit") && !fullCommit.MatchString(*commit) {
		return usageError{fmt.Errorf("--commit must be a full commit SHA, got %q", *commit)}
	}
	manifest, err := b.buildNuGet(*commit)
	if err != nil {
		return err
	}
	c.printf("NuGet packages %s in %s (push order):\n", b.version, filepath.Join(b.out, nugetFolder))
	for _, p := range manifest.Packages {
		c.printf("  %s\n", p.File)
	}
	return nil
}

// buildNuGet writes the packages, and beside their folder the manifest, which
// it returns. The commit goes into every nuspec unless it is empty.
func (b build) buildNuGet(commit string) (nugetManifest, error) {
	files, err := b.nugetFiles(b.version)
	if err != nil {
		return nugetManifest{}, err
	}
	release, err := b.read()
	if err != nil {
		return nugetManifest{}, err
	}
	dir, err := b.emptyOutput(nugetFolder)
	if err != nil {
		return nugetManifest{}, err
	}
	packer := nugetPacker{version: b.version, commit: commit, files: files, license: release.license, notices: release.notices}
	manifest := nugetManifest{Version: b.version, Verified: release.verified, Packages: nugetPackages(b.version)}
	if commit != "" {
		manifest.Commit = &commit
	}
	contents := make([][]entry, 0, len(manifest.Packages))
	for i, binary := range release.binaries {
		manifest.Packages[i].SHA256 = new(binary.sha256)
		contents = append(contents, packer.runtime(binary))
	}
	contents = append(contents, packer.pointer())
	for i, p := range manifest.Packages {
		if writeErr := writePackage(filepath.Join(dir, p.File), contents[i]); writeErr != nil {
			return nugetManifest{}, writeErr
		}
	}
	return manifest, b.writeManifest(manifest)
}

// nugetFiles is what the packages take from the repository.
type nugetFiles struct {
	readme    string
	server    []byte // the pointer's .mcp/server.json
	icon      []byte
	copyright string // the line of LICENSE
}

// copyrightLine is the line of LICENSE that names the holder.
var copyrightLine = regexp.MustCompile(`(?m)^Copyright \(c\) .+$`)

// nugetFiles reads them. The version goes into server.json.
func (p places) nugetFiles(version string) (nugetFiles, error) {
	var files nugetFiles
	var err error
	if files.readme, err = p.readDescription(nugetReadme); err != nil {
		return nugetFiles{}, err
	}
	server, err := p.readText(nugetServer)
	if err != nil {
		return nugetFiles{}, err
	}
	if files.server, err = nugetServerJSON(server, version); err != nil {
		return nugetFiles{}, err
	}
	if files.icon, err = readFile(p.repository(nugetIcon)); err != nil {
		return nugetFiles{}, err
	}
	license, err := p.readText(licenseName)
	if err != nil {
		return nugetFiles{}, err
	}
	if files.copyright = copyrightLine.FindString(license); files.copyright == "" {
		return nugetFiles{}, errors.New("LICENSE has no 'Copyright (c)' line")
	}
	return files, nil
}

// nugetPacker makes the entries of the packages of one release.
type nugetPacker struct {
	version, commit  string
	files            nugetFiles
	license, notices []byte
}

// runtime is the package of one runtime identifier.
func (n nugetPacker) runtime(binary releaseBinary) []entry {
	id, name := packageName+"."+binary.RID, binary.Executable(commandName)
	description := "The " + binary.RID + " binary of the " + packageName + " .NET tool, selected by the " + packageName +
		" package on " + binary.RID + " hosts. Install or run " + packageName + " instead."
	return n.entries(id, n.nuspec(id, description, nugetRuntimeTypes), nugetRuntimeReadme(binary.RID),
		entry{name: nugetRuntimeDir(binary.Target) + "DotnetToolSettings.xml", data: nugetRuntimeSettings(name)},
		entry{name: nugetRuntimeDir(binary.Target) + name, data: binary.data, executable: true})
}

// nugetRuntimeDir is where a runtime package has its settings and its binary.
func nugetRuntimeDir(target releasetargets.Target) string { return "tools/any/" + target.RID + "/" }

// pointer is the package that names the other six, the one a person installs.
func (n nugetPacker) pointer() []entry {
	const description = "MCP server for Arcane (Docker management): every Arcane capability as Model Context Protocol tools. " +
		"A .NET tool whose command is the native " + commandName + " binary; run it with dnx " + packageName + "."
	return n.entries(packageName, n.nuspec(packageName, description, nugetPointerTypes), n.files.readme,
		entry{name: nugetPointerSettingsName, data: nugetPointerSettings()},
		entry{name: nugetServerName, data: n.files.server})
}

// entries are all the entries of a package, its own two after the nuspec. The
// license and the notices are plain files at the root: a nuspec names a
// license by an expression or by a file, and not by both.
func (n nugetPacker) entries(id string, nuspec []byte, readme string, own ...entry) []entry {
	entries := []entry{
		{name: nugetContentTypesName, data: []byte(nugetContentTypes)},
		{name: nugetRelsName, data: nugetRels(id)},
		{name: id + ".nuspec", data: nuspec},
	}
	return append(append(entries, own...),
		entry{name: nugetReadmeName, data: []byte(readme)},
		entry{name: nugetIconName, data: n.files.icon},
		entry{name: licenseName, data: n.license},
		entry{name: noticesName, data: n.notices})
}

// nugetRels is the part that names a package's nuspec.
func nugetRels(id string) []byte {
	return []byte(xmlHead + `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">
  <Relationship Type="http://schemas.microsoft.com/packaging/2010/07/manifest" Target="/` + id + `.nuspec" Id="R1" />
</Relationships>
`)
}

// xmlText escapes a text that goes between two tags.
var xmlText = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;").Replace

// nugetNotesURL is the page of a release's notes.
func nugetNotesURL(version string) string { return repositoryURL + "/releases/tag/v" + version }

// nugetRepository is the attributes of a nuspec's repository. nuget.org shows
// the commit beside the link to the source.
func nugetRepository(commit string) string {
	attributes := `type="git" url="` + repositoryURL + `"`
	if commit != "" {
		attributes += ` commit="` + commit + `"`
	}
	return attributes
}

// nuspec is the metadata of a package, which nuget.org checks and shows. It
// refuses a license expression without the deprecated licenseUrl of the
// expression's page (https://aka.ms/invalidNuGetLicenseUrl).
func (n nugetPacker) nuspec(id, description string, types []string) []byte {
	var packageTypes strings.Builder
	for _, t := range types {
		packageTypes.WriteString(`      <packageType name="` + t + `" />` + "\n")
	}
	return []byte(xmlHead + `<package xmlns="` + nuspecNamespace + `">
  <metadata>
    <id>` + id + `</id>
    <version>` + n.version + `</version>
    <authors>` + nugetAuthors + `</authors>
    <description>` + description + `</description>
    <license type="expression">BSD-3-Clause</license>
    <licenseUrl>` + nugetLicensePage + `</licenseUrl>
    <projectUrl>` + docsURL + `</projectUrl>
    <repository ` + nugetRepository(n.commit) + ` />
    <releaseNotes>` + nugetNotesURL(n.version) + `</releaseNotes>
    <copyright>` + xmlText(n.files.copyright) + `</copyright>
    <readme>` + nugetReadmeName + `</readme>
    <icon>` + nugetIconName + `</icon>
    <tags>mcp mcp-server model-context-protocol arcane docker compose dotnet-tool</tags>
    <packageTypes>
` + packageTypes.String() + `    </packageTypes>
  </metadata>
</package>
`)
}

// nugetPointerSettings names the command and, for each runtime identifier,
// the package that has it.
func nugetPointerSettings() []byte {
	var packages strings.Builder
	for _, target := range releasetargets.All() {
		packages.WriteString(`    <RuntimeIdentifierPackage RuntimeIdentifier="` + target.RID + `" Id="` + packageName + "." + target.RID + `" />` + "\n")
	}
	return []byte(xmlHead + `<DotNetCliTool Version="2">
  <Commands>
    <Command Name="` + commandName + `" />
  </Commands>
  <RuntimeIdentifierPackages>
` + packages.String() + `  </RuntimeIdentifierPackages>
</DotNetCliTool>
`)
}

// nugetRuntimeSettings runs the binary beside it as the command, without a
// .NET host in between.
func nugetRuntimeSettings(binary string) []byte {
	return []byte(xmlHead + `<DotNetCliTool Version="2">
  <Commands>
    <Command Name="` + commandName + `" EntryPoint="` + binary + `" Runner="executable" />
  </Commands>
</DotNetCliTool>
`)
}

// nugetRuntimeReadme sends the readers of a runtime package to the pointer.
func nugetRuntimeReadme(rid string) string {
	const text = "# {id} ({rid})\n\n" +
		"The `{rid}` executable of [{id}](https://www.nuget.org/packages/{id}), a Model Context Protocol server for Arcane. " +
		"The `{id}` tool package selects this package on `{rid}` hosts; run or install that one (the command is `{command}`):\n\n" +
		"```bash\ndnx {id}\ndotnet tool install -g {id}\n```\n\n" +
		"Documentation: {docs}\n"
	return strings.NewReplacer("{id}", packageName, "{rid}", rid, "{command}", commandName, "{docs}", docsURL).Replace(text)
}

// nugetServerJSON is the .mcp/server.json of the pointer: the repository's
// entry in the MCP Registry with this package alone, at the version that is
// being packed. The repository's file has the version of the last release.
func nugetServerJSON(text, version string) ([]byte, error) {
	valid := jsontext.Value(text)
	if err := valid.Format(); err != nil {
		return nil, fmt.Errorf("%s is not JSON: %w", nugetServer, err)
	}
	server := readObject(valid)
	var packages []jsontext.Value
	_ = json.Unmarshal(server.get("packages"), &packages) // what is not a list has none
	var entries []jsonObject
	for _, p := range packages {
		candidate := readObject(p)
		if string(candidate.get("registryType")) == `"nuget"` && string(candidate.get("identifier")) == `"`+packageName+`"` {
			entries = append(entries, candidate)
		}
	}
	if len(entries) != 1 {
		return nil, fmt.Errorf("%s must declare exactly one nuget package %s", nugetServer, packageName)
	}
	stamp := jsontext.Value(`"` + version + `"`)
	entry := entries[0].with("version", stamp).value()
	server = server.with("version", stamp).with("packages", jsontext.Value("["+string(entry)+"]"))
	var doc jsonObject
	for _, name := range []string{"$schema", "name", "title", "description", "version", "repository", "websiteUrl", "icons", "packages"} {
		if value := server.get(name); value != nil {
			doc = doc.with(name, value)
		}
	}
	return indentJSON(doc.value()), nil
}

// jsonObject is a JSON object that keeps the order of its members. No two
// have the same name, and their values are valid.
type jsonObject []jsonMember

// jsonMember is one name and its value.
type jsonMember struct {
	name  string
	value jsontext.Value
}

// readObject reads an object, which has to be valid. Another kind of value
// has no members.
func readObject(value jsontext.Value) jsonObject {
	in := jsontext.NewDecoder(bytes.NewReader(value))
	if must(in.ReadToken()).Kind() != jsontext.KindBeginObject {
		return nil
	}
	var o jsonObject
	for in.PeekKind() != jsontext.KindEndObject {
		name := must(in.ReadToken()).String()
		o = append(o, jsonMember{name, must(in.ReadValue()).Clone()})
	}
	return o
}

// get is the value of a member, or nil.
func (o jsonObject) get(name string) jsontext.Value {
	for _, m := range o {
		if m.name == name {
			return m.value
		}
	}
	return nil
}

// with is o with a member changed where it is, or added at the end.
func (o jsonObject) with(name string, value jsontext.Value) jsonObject {
	changed := slices.Clone(o)
	at := slices.IndexFunc(o, func(m jsonMember) bool { return m.name == name })
	if at < 0 {
		return append(changed, jsonMember{name, value})
	}
	changed[at].value = value
	return changed
}

// value writes the object.
func (o jsonObject) value() jsontext.Value {
	var out bytes.Buffer
	to := jsontext.NewEncoder(&out)
	must(to, to.WriteToken(jsontext.BeginObject))
	for _, m := range o {
		must(to, to.WriteToken(jsontext.String(m.name)))
		must(to, to.WriteValue(m.value))
	}
	must(to, to.WriteToken(jsontext.EndObject))
	return bytes.TrimSpace(out.Bytes())
}

// indentJSON writes a valid value with an indent of two spaces, a line end
// after it and no escape that JSON does not need.
func indentJSON(value jsontext.Value) []byte {
	var out bytes.Buffer
	in, to := jsontext.NewDecoder(bytes.NewReader(value)), jsontext.NewEncoder(&out, jsontext.WithIndent("  "))
	for in.PeekKind() != jsontext.KindInvalid { // the end
		token := must(in.ReadToken())
		if token.Kind() == jsontext.KindNumber {
			must(to, to.WriteValue(jsontext.Value(shortNumber(token.String()))))
			continue
		}
		must(to, to.WriteToken(token))
	}
	return out.Bytes()
}

// shortNumber is a number in its shortest form, with a point when it was
// written with a fraction or an exponent: as the packages up to v3.1.0 would
// have it. The registry entry has no number today.
func shortNumber(number string) string {
	if number == "-0" {
		return "0"
	}
	value, err := strconv.ParseFloat(number, 64)
	if err != nil || !strings.ContainsAny(number, ".eE") {
		return number // too large for a float, or an integer, which may have more digits
	}
	short := strconv.FormatFloat(value, 'f', -1, 64)
	if !strings.Contains(short, ".") {
		short += ".0"
	}
	return short
}
