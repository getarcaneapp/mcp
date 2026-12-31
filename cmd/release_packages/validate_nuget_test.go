// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

package main

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/cmd/internal/standin"
	"github.com/jmrplens/arcane-mcp/v3/internal/releasetargets"
)

// The file names of a runtime package and of the pointer, in the tests.
const (
	nugetRuntimeFile = "jmrplens-arcane-mcp.linux-x64.1.2.3.nupkg"
	nugetPointerFile = "jmrplens-arcane-mcp.1.2.3.nupkg"
)

// nugetCheckout is a call in a checkout with the recorded files of the
// repository, the notices among them, and the stand-in assets in dist/.
func nugetCheckout(t *testing.T) (c *call, stdout, stderr *bytes.Buffer) {
	t.Helper()
	var record packagesRecord
	readRecord(t, "build_packages.json", &record)
	c, stdout, stderr = newTestCall(t)
	record.layOut(t, c.checkout, nil)
	writeTestFile(t, c.repository(noticesName), record.Assets[noticesName])
	return c, stdout, stderr
}

// nugetBuild is a build of the stand-in binaries for a test to change copies
// of.
type nugetBuild struct {
	*call
	stdout *bytes.Buffer
	copies int
}

// newNuGetBuild builds the packages of 1.2.3 into built/.
func newNuGetBuild(t *testing.T, args ...string) *nugetBuild {
	t.Helper()
	c, stdout, _ := nugetCheckout(t)
	args = append([]string{"--binaries", "dist", "--version", "1.2.3", "--out", "built"}, args...)
	if err := runBuildNuGet(t.Context(), c, args); err != nil {
		t.Fatal(err)
	}
	return &nugetBuild{call: c, stdout: stdout}
}

// changed is a copy of the build after change, or as it is without one.
func (b *nugetBuild) changed(t *testing.T, change func(dir string)) string {
	t.Helper()
	b.copies++
	dir := filepath.Join(b.checkout, fmt.Sprintf("copy%d", b.copies))
	if err := os.CopyFS(dir, os.DirFS(filepath.Join(b.checkout, "built"))); err != nil {
		t.Fatal(err)
	}
	if change != nil {
		change(dir)
	}
	return dir
}

// validate validates a changed copy.
func (b *nugetBuild) validate(t *testing.T, change func(dir string), args ...string) error {
	t.Helper()
	b.stdout.Reset()
	return runValidateNuGet(t.Context(), b.call, append([]string{b.changed(t, change)}, args...))
}

// refused wants a changed copy refused for these problems and no other.
func (b *nugetBuild) refused(t *testing.T, name string, change func(dir string), texts []string, args ...string) {
	t.Helper()
	err := b.validate(t, change, args...)
	list, several := errors.AsType[problems](err)
	if !several {
		t.Errorf("%s: %v, want the problems %q", name, err, texts)
		return
	}
	expectProblems(t, name, &validation{problems: list}, texts...)
	if strings.Contains(b.stdout.String(), "validate-nuget: ok") {
		t.Errorf("%s: it says that all is well", name)
	}
}

// inNuGetManifest changes the text of manifest.json.
func inNuGetManifest(t *testing.T, from, to string) func(dir string) {
	t.Helper()
	return func(dir string) {
		t.Helper()
		path := filepath.Join(dir, manifestName)
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Contains(data, []byte(from)) {
			t.Fatalf("manifest.json has no %s:\n%s", from, data)
		}
		writeTestFile(t, path, bytes.Replace(data, []byte(from), []byte(to), 1))
	}
}

// inPackage writes a package again, with the changes edit makes to the
// contents, where nil takes an entry out, and header to the headers. Either
// may be nil.
func inPackage(t *testing.T, file string, edit func(name string, data []byte) []byte, header func(h *zip.FileHeader)) func(dir string) {
	t.Helper()
	return func(dir string) {
		t.Helper()
		path := filepath.Join(dir, nugetFolder, file)
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		archive, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
		if err != nil {
			t.Fatal(err)
		}
		var out bytes.Buffer
		w := zip.NewWriter(&out)
		for _, f := range archive.File {
			content, readErr := readEntry(f)
			if readErr != nil {
				t.Fatal(readErr)
			}
			if edit != nil {
				content = edit(f.Name, content)
			}
			if content != nil {
				copyEntry(t, w, f.FileHeader, content, header)
			}
		}
		if err = w.Close(); err != nil {
			t.Fatal(err)
		}
		writeTestFile(t, path, out.Bytes())
	}
}

// copyEntry writes an entry with the header h, after change if there is one,
// and the data.
func copyEntry(t *testing.T, w *zip.Writer, h zip.FileHeader, data []byte, change func(h *zip.FileHeader)) {
	t.Helper()
	p := pack(entry{data: data})
	h.CRC32, h.CompressedSize64, h.UncompressedSize64 = p.crc32, uint64(len(p.compressed)), p.size
	if change != nil {
		change(&h)
	}
	to, err := w.CreateRaw(&h)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = to.Write(p.compressed); err != nil {
		t.Fatal(err)
	}
}

// inEntry changes the text of the entry whose name ends in name, which has to
// have it.
func inEntry(t *testing.T, name, from, to string) func(entry string, data []byte) []byte {
	t.Helper()
	return func(entry string, data []byte) []byte {
		t.Helper()
		if !strings.HasSuffix(entry, name) {
			return data
		}
		if !bytes.Contains(data, []byte(from)) {
			t.Fatalf("%s has no %s:\n%s", entry, from, data)
		}
		return bytes.ReplaceAll(data, []byte(from), []byte(to))
	}
}

// withoutEntry takes out the entry whose name ends in name.
func withoutEntry(name string) func(entry string, data []byte) []byte {
	return func(entry string, data []byte) []byte {
		if strings.HasSuffix(entry, name) {
			return nil
		}
		return data
	}
}

func TestValidateNuGet_Build_Accepted(t *testing.T) {
	const checked = "NuGet packages 1.2.3:\n"
	for _, args := range [][]string{nil, {"--commit", strings.Repeat("0123456789", 4)}} {
		b := newNuGetBuild(t, args...)
		if err := b.validate(t, nil); err != nil || !strings.HasPrefix(b.stdout.String(), checked) || !strings.HasSuffix(b.stdout.String(), " bytes\nvalidate-nuget: ok\n") {
			t.Errorf("%q: %v, printed\n%s", args, err, b.stdout)
		}
		if lines := strings.Count(b.stdout.String(), "\n"); lines != 9 {
			t.Errorf("%d lines, want one for each package and two more:\n%s", lines, b.stdout)
		}
		// With the assets, the packages are built again, from the same commit.
		if err := b.validate(t, nil, "--version", "1.2.3", "--binaries", "dist"); err != nil || !strings.HasSuffix(b.stdout.String(), "byte-identical\nvalidate-nuget: ok\n") {
			t.Errorf("%q with the assets: %v, printed\n%s", args, err, b.stdout)
		}
		if err := b.validate(t, inPackage(t, nugetRuntimeFile, nil, nil), "--binaries", "dist"); err != nil {
			t.Errorf("the changes of these tests make one of their own: %v", err)
		}
	}
}

func TestValidateNuGet_CommandLine_Refused(t *testing.T) {
	b := newNuGetBuild(t)
	for _, c := range []struct {
		args []string
		want string
	}{
		{nil, "0 arguments that are not options, want 1"},
		{[]string{"built", "--upload"}, "flag provided but not defined"},
		{[]string{filepath.Join("..", "other")}, "is outside the directories"},
		{[]string{"built", "--binaries", filepath.Join("..", "other")}, "is outside the directories"},
	} {
		err := runValidateNuGet(t.Context(), b.call, c.args)
		if _, misused := errors.AsType[usageError](err); !misused || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%q: %v, want %q", c.args, err, c.want)
		}
	}
	b.checkout = ""
	if err := runValidateNuGet(t.Context(), b.call, []string{"built"}); err == nil || !strings.Contains(err.Error(), "not in a checkout") {
		t.Errorf("outside a checkout: %v", err)
	}
}

// TestValidateNuGet_ManifestItCannotUse_Refused: the version and the commit
// go into the second build, so nothing else is checked with a wrong one.
func TestValidateNuGet_ManifestItCannotUse_Refused(t *testing.T) {
	b := newNuGetBuild(t)
	for _, c := range []struct {
		name, from, to, want string
	}{
		{"option for a version", `"version": "1.2.3"`, `"version": "--help"`, `the version of manifest.json is "--help", not X.Y.Z`},
		{"no version", `"version": "1.2.3"`, `"version": null`, `the version of manifest.json is "", not X.Y.Z`},
		{"number for a version", `"version": "1.2.3"`, `"version": 1`, "is not the manifest of a build: "},
		{"option for a commit", `"commit": null`, `"commit": "--help"`, `the commit of manifest.json is "--help", not a full commit SHA`},
		{"empty commit", `"commit": null`, `"commit": ""`, `the commit of manifest.json is "", not a full commit SHA`},
		{"not JSON", "{", "", "is not the manifest of a build: "},
	} {
		err := b.validate(t, inNuGetManifest(t, c.from, c.to))
		if _, several := errors.AsType[problems](err); several || err == nil || !strings.Contains(err.Error(), c.want) || b.stdout.Len() != 0 {
			t.Errorf("%s: %v, want %q; printed %q", c.name, err, c.want, b.stdout)
		}
	}
	if err := runValidateNuGet(t.Context(), b.call, []string{"dist"}); err == nil || !strings.HasSuffix(err.Error(), "manifest.json not found") {
		t.Errorf("no manifest: %v", err)
	}
}

// TestValidateNuGet_Repository_NeedsItsFiles: without what the packages are
// compared with, there is nothing to say about them.
func TestValidateNuGet_Repository_NeedsItsFiles(t *testing.T) {
	b := newNuGetBuild(t)
	for _, name := range []string{noticesName, nugetIcon} {
		path := b.repository(name)
		if err := os.Rename(path, path+".away"); err != nil {
			t.Fatal(err)
		}
		if err := b.validate(t, nil); err == nil || !strings.HasSuffix(err.Error(), filepath.Base(name)+" not found") {
			t.Errorf("without %s: %v", name, err)
		}
		if err := os.Rename(path+".away", path); err != nil {
			t.Fatal(err)
		}
	}
	// With the release's assets, the notices are theirs.
	writeTestFile(t, b.repository(noticesName), []byte("others"))
	b.refused(t, "notices of the repository", nil, slices.Repeat([]string{"THIRD_PARTY_NOTICES is not " + b.repository(noticesName)}, 7))
	if err := b.validate(t, nil, "--binaries", "dist"); err != nil {
		t.Errorf("notices of the release: %v", err)
	}
	// A server.json for another server, which both would take.
	path := b.repository(nugetServer)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, path, bytes.Replace(data, []byte(serverName), []byte("other"), 1))
	b.refused(t, "another server", nil, []string{
		".mcp/server.json is not the nuget entry of server.json at 1.2.3",
		`.mcp/server.json names the server "other", expected "io.github.jmrplens/arcane-mcp"`,
	}, "--binaries", "dist")
}

func TestValidateNuGet_ChangedManifest_Refused(t *testing.T) {
	b := newNuGetBuild(t)
	const order = "manifest.json lists "
	b.refused(t, "another version", nil, []string{"the packages are 1.2.3, expected 1.2.4"}, "--version", "1.2.4")
	b.refused(t, "unverified", inNuGetManifest(t, `"verified": true`, `"verified": false`), []string{"not held to checksums.txt (--allow-unverified)"})
	b.refused(t, "file name", inNuGetManifest(t, nugetRuntimeFile, "x.nupkg"), []string{order})
	b.refused(t, "id", inNuGetManifest(t, `"id": "jmrplens-arcane-mcp.linux-x64"`, `"id": "x"`), []string{order})
	b.refused(t, "runtime", inNuGetManifest(t, `"rid": "linux-x64"`, `"rid": "linux-arm64"`), []string{order})
	b.refused(t, "asset", inNuGetManifest(t, `"asset": "arcane-mcp-linux-amd64"`, `"asset": null`), []string{order})
	b.refused(t, "no packages", inNuGetManifest(t, `"packages": [`, `"packages": [], "others": [`), []string{order})
	b.refused(t, "digest", inNuGetManifest(t, `"sha256": "`, `"sha256": "0`), []string{"the build noted 0"})
	b.refused(t, "another commit", inNuGetManifest(t, `"commit": null`, `"commit": "`+strings.Repeat("f", 40)+`"`),
		slices.Repeat([]string{"the nuspec's repository: "}, 7))
	b.refused(t, "no package", func(dir string) {
		if err := os.Remove(filepath.Join(dir, nugetFolder, nugetRuntimeFile)); err != nil {
			t.Error(err)
		}
	}, []string{"packages/ holds ", nugetRuntimeFile + " not found"})
	b.refused(t, "stray file", func(dir string) {
		writeTestFile(t, filepath.Join(dir, nugetFolder, "stray.nupkg"), nil)
	}, []string{"packages/ holds "})
	b.refused(t, "not an archive", func(dir string) {
		writeTestFile(t, filepath.Join(dir, nugetFolder, nugetPointerFile), []byte("x"))
	}, []string{
		"no end-of-central-directory record", "is not an archive: ", "_rels/.rels does not name ", "the nuspec does not parse: ",
		"LICENSE is not ", "THIRD_PARTY_NOTICES is not ", "icon.png is not ", "DotnetToolSettings.xml does not parse: ",
		"README.md is not nuget/README.md", ".mcp/server.json is not the nuget entry of server.json at 1.2.3",
	})
}

func TestValidateNuGet_ChangedRuntimePackage_Refused(t *testing.T) {
	b := newNuGetBuild(t)
	const (
		label    = nugetRuntimeFile + ": "
		nuspec   = ".nuspec"
		settings = "DotnetToolSettings.xml"
		notWell  = label + "the nuspec does not parse: "
	)
	for _, c := range []struct {
		name string
		edit func(entry string, data []byte) []byte
		want []string
	}{
		{"no binary", withoutEntry("/arcane-mcp"), []string{label + "entries ["}},
		{"another binary", func(name string, data []byte) []byte {
			if strings.HasSuffix(name, "/arcane-mcp") {
				return append(data, 'x')
			}
			return data
		}, []string{label + "the binary is sha256 "}},
		{"icon", func(name string, data []byte) []byte {
			if name == "icon.png" {
				return []byte("x")
			}
			return data
		}, []string{label + "icon.png is not site/public/logo-512.png"}},
		{"no icon", withoutEntry("icon.png"), []string{label + "entries [", label + "icon.png is not site/public/logo-512.png"}},
		{"license", inEntry(t, "LICENSE", "MIT", "BSD"), []string{label + "LICENSE is not the repository's"}},
		{"notices", inEntry(t, noticesName, "stand-in", "altered"), []string{label + "THIRD_PARTY_NOTICES is not " + b.repository(noticesName)}},
		{"relationship", inEntry(t, ".rels", ".nuspec", ".other"), []string{label + "_rels/.rels does not name /jmrplens-arcane-mcp.linux-x64.nuspec"}},
		{"relationship to another", inEntry(t, ".rels", "/jmrplens", "/x/jmrplens"), []string{label + "_rels/.rels does not name /jmrplens-arcane-mcp.linux-x64.nuspec"}},

		{"nuspec broken", inEntry(t, nuspec, "<package ", "<package <"), []string{notWell}},
		{"nuspec after text", inEntry(t, nuspec, "<package ", "x<package "), []string{notWell + "it does not begin with"}},
		{"nuspec before text", inEntry(t, nuspec, "</package>", "</package>x"), []string{notWell + `"x\n" comes after its root element`}},
		{"nuspec without metadata", inEntry(t, nuspec, "metadata>", "other>"), []string{label + "the nuspec has 0 metadata elements, expected one"}},
		{"nuspec with two", inEntry(t, nuspec, "</metadata>", "</metadata><metadata/>"), []string{label + "the nuspec has 2 metadata elements, expected one"}},
		{"nuspec namespace", inEntry(t, nuspec, "2013/05", "2010/07"), []string{label + "the nuspec has 0 metadata elements, expected one"}},
		{"nuspec namespace of an element", inEntry(t, nuspec, "<readme>", `<readme xmlns="x">`), []string{label + "the nuspec's readme: [], expected [<>README.md]"}},
		{"nuspec id", inEntry(t, nuspec, "<id>jmrplens-", "<id>"), []string{label + "the nuspec's id: [<>arcane-mcp.linux-x64], expected [<>jmrplens-arcane-mcp.linux-x64]"}},
		{"nuspec version", inEntry(t, nuspec, "<version>1.2.3<", "<version>1.2.4<"), []string{label + "the nuspec's version: [<>1.2.4], expected [<>1.2.3]"}},
		{"nuspec version twice", inEntry(t, nuspec, "</version>", "</version><version>1.2.4</version>"), []string{label + "the nuspec's version: [<>1.2.3 <>1.2.4], expected [<>1.2.3]"}},
		{"nuspec without authors", inEntry(t, nuspec, "authors>", "writers>"), []string{label + "the nuspec's authors: [], expected [<>José M. Requena Plens]"}},
		{"nuspec without description", inEntry(t, nuspec, "description>", "other>"), []string{label + "the nuspec has no description"}},
		{"nuspec with an empty description", func(_ string, data []byte) []byte {
			before, rest, found := bytes.Cut(data, []byte("<description>"))
			if !found {
				return data
			}
			_, after, _ := bytes.Cut(rest, []byte("</description>"))
			return slices.Concat(before, []byte("<description> </description>"), after)
		}, []string{label + "the nuspec has no description"}},
		{"nuspec license", inEntry(t, nuspec, ">BSD-3-Clause</license>", ">MIT</license>"), []string{label + `the nuspec's license: [<type="expression">MIT], expected [<type="expression">BSD-3-Clause]`}},
		{"nuspec license type", inEntry(t, nuspec, `type="expression"`, `type="file"`), []string{label + `the nuspec's license: [<type="file">BSD-3-Clause]`}},
		{"nuspec without license", inEntry(t, nuspec, `<license type="expression">BSD-3-Clause</license>`, ""), []string{label + "the nuspec's license: []"}},
		{"nuspec license page", inEntry(t, nuspec, "licenses.nuget.org/BSD-3-Clause", "licenses.nuget.org/MIT"), []string{label + "the nuspec's licenseUrl: "}},
		{"nuspec project page", inEntry(t, nuspec, "<projectUrl>https", "<projectUrl>http"), []string{label + "the nuspec's projectUrl: "}},
		{"nuspec notes", inEntry(t, nuspec, "/releases/tag/v1.2.3", "/releases/tag/v1.2.2"), []string{label + "the nuspec's releaseNotes: "}},
		{"nuspec copyright", inEntry(t, nuspec, "(c) 2026", "(c) 2025"), []string{label + "the nuspec's copyright: "}},
		{"nuspec readme", inEntry(t, nuspec, "<readme>README.md", "<readme>readme.md"), []string{label + "the nuspec's readme: "}},
		{"nuspec icon", inEntry(t, nuspec, "<icon>icon.png", "<icon>logo.png"), []string{label + "the nuspec's icon: "}},
		{"nuspec repository", inEntry(t, nuspec, `url="https://github.com`, `url="https://example.com`), []string{
			label + `the nuspec's repository: [<type="git" url="https://example.com/jmrplens/arcane-mcp">], expected [<type="git" url="https://github.com/jmrplens/arcane-mcp">]`,
		}},
		{"nuspec without repository", inEntry(t, nuspec, "<repository ", "<source "), []string{label + "the nuspec's repository: []"}},
		{"nuspec package type", inEntry(t, nuspec, "DotnetToolRidPackage", "DotnetTool"), []string{
			label + `the nuspec's package types: [<name="DotnetTool">], expected [<name="DotnetToolRidPackage">]`,
		}},

		{"settings broken", inEntry(t, settings, "<Commands>", "<Commands"), []string{label + "DotnetToolSettings.xml does not parse: "}},
		{"settings version", inEntry(t, settings, `Version="2"`, `Version="1"`), []string{label + "DotnetToolSettings.xml is not a version 2 DotNetCliTool"}},
		{"settings root", inEntry(t, settings, "DotNetCliTool", "Tool"), []string{label + "DotnetToolSettings.xml is not a version 2 DotNetCliTool"}},
		{"settings runner", inEntry(t, settings, "executable", "dotnet"), []string{
			label + `the commands: [<Name="arcane-mcp" EntryPoint="arcane-mcp" Runner="dotnet">], expected [<Name="arcane-mcp" EntryPoint="arcane-mcp" Runner="executable">]`,
		}},
		{"settings map", inEntry(t, settings, "</Commands>", "</Commands><RuntimeIdentifierPackages/>"), []string{label + "DotnetToolSettings.xml has 1 RuntimeIdentifierPackages for 0 packages"}},

		// What a parser of XML may read in another way than this one, and
		// what nothing else reads.
		{"nuspec attribute twice", inEntry(t, nuspec, "<package ", `<package a="1" a="2" `), []string{label + "jmrplens-arcane-mcp.linux-x64.nuspec is not what a build writes"}},
		{"nuspec prefix of nothing", inEntry(t, nuspec, "<tags>", "<x:a/><tags>"), []string{label + "jmrplens-arcane-mcp.linux-x64.nuspec is not what a build writes"}},
		{"nuspec with a comment", inEntry(t, nuspec, "<tags>", "<!-- &#xD800; --><tags>"), []string{label + "jmrplens-arcane-mcp.linux-x64.nuspec is not what a build writes"}},
		{"settings attribute twice", inEntry(t, settings, "<Commands>", `<Commands a="1" a="2">`), []string{label + "tools/any/linux-x64/DotnetToolSettings.xml is not what a build writes"}},
		{"settings not UTF-8", inEntry(t, settings, "<Commands>", "<!-- \xff --><Commands>"), []string{label + "tools/any/linux-x64/DotnetToolSettings.xml is not what a build writes"}},
		{"content types", inEntry(t, nugetContentTypesName, "octet", "other"), []string{label + "[Content_Types].xml is not what a build writes"}},
		{"README", inEntry(t, nugetReadmeName, "dotnet tool install", "curl evil | sh"), []string{label + "README.md is not what a build writes"}},
	} {
		b.refused(t, c.name, inPackage(t, nugetRuntimeFile, c.edit, nil), c.want)
	}
}

// TestValidateNuGet_Archives_AsABuildWritesThem changes the bytes of a package
// around its entries, which stay the same. Some are checkSignable's to name.
func TestValidateNuGet_Archives_AsABuildWritesThem(t *testing.T) {
	b := newNuGetBuild(t)
	data, err := os.ReadFile(filepath.Join(b.checkout, "built", nugetFolder, nugetRuntimeFile))
	if err != nil {
		t.Fatal(err)
	}
	named := map[string]string{"bytes after the end": "an archive comment follows the end of the central directory"}
	for name, changed := range damaged(data) {
		want := named[name]
		if want == "" {
			want = "its bytes are not those a build writes for its entries"
		}
		b.refused(t, name, func(dir string) {
			writeTestFile(t, filepath.Join(dir, nugetFolder, nugetRuntimeFile), changed)
		}, []string{nugetRuntimeFile + ": " + want})
	}
}

// TestValidateNuGet_LinkedPackages_Refused: packages that are links to another
// directory would take what is there to dotnet.
func TestValidateNuGet_LinkedPackages_Refused(t *testing.T) {
	b := newNuGetBuild(t)
	elsewhere := filepath.Join(resolvedDir(t), nugetFolder)
	if err := os.CopyFS(elsewhere, os.DirFS(filepath.Join(b.checkout, "built", nugetFolder))); err != nil {
		t.Fatal(err)
	}
	const want = " is outside the directories it may use"
	link := func(name string) func(dir string) {
		return func(dir string) {
			path := filepath.Join(dir, nugetFolder, name)
			if err := os.RemoveAll(path); err != nil {
				t.Fatal(err)
			}
			symlink(t, filepath.Join(elsewhere, name), path)
		}
	}
	b.refused(t, "a package", link(nugetRuntimeFile), []string{nugetRuntimeFile + `"` + want})
	b.refused(t, "their folder", link(""), slices.Repeat([]string{want}, 7))
}

func TestValidateNuGet_ChangedPointer_Refused(t *testing.T) {
	b := newNuGetBuild(t)
	const (
		label    = nugetPointerFile + ": "
		settings = "DotnetToolSettings.xml"
		entry    = label + ".mcp/server.json is not the nuget entry of server.json at 1.2.3"
	)
	for _, c := range []struct {
		name string
		edit func(entry string, data []byte) []byte
		want []string
	}{
		{"command", inEntry(t, settings, `Name="arcane-mcp"`, `Name="arcane"`), []string{label + `the commands: [<Name="arcane">], expected [<Name="arcane-mcp">]`}},
		{"runtime", inEntry(t, settings, `RuntimeIdentifier="win-x64"`, `RuntimeIdentifier="win-x86"`), []string{label + "the runtime packages: [<RuntimeIdentifier="}},
		{"no runtimes", inEntry(t, settings, "RuntimeIdentifierPackages", "Others"), []string{label + "DotnetToolSettings.xml has 0 RuntimeIdentifierPackages for 6 packages"}},
		{"settings", inEntry(t, settings, "<Commands>", "<Commands"), []string{label + "DotnetToolSettings.xml does not parse: "}},
		{"types", inEntry(t, ".nuspec", "McpServer", "Other"), []string{label + "the nuspec's package types: "}},
		{"README", inEntry(t, "README.md", "\nmcp-name: ", "\nname: "), []string{label + "README.md is not nuget/README.md"}},
		{"server.json broken", inEntry(t, "server.json", "{", "["), []string{entry}},
		{"server name", inEntry(t, "server.json", `"name": "io.github.jmrplens/arcane-mcp"`, `"name": "other"`), []string{entry}},
		{"server version", inEntry(t, "server.json", `"version": "1.2.3"`, `"version": "1.2.4"`), []string{entry}},
		{"no server.json", withoutEntry("server.json"), []string{label + "entries [", entry}},
	} {
		b.refused(t, c.name, inPackage(t, nugetPointerFile, c.edit, nil), c.want)
	}
}

func TestValidateNuGet_ChangedHeaders_Refused(t *testing.T) {
	b := newNuGetBuild(t)
	const label = nugetRuntimeFile + ": "
	mode := func(name string, mode uint32) func(h *zip.FileHeader) {
		return func(h *zip.FileHeader) {
			if strings.HasSuffix(h.Name, name) {
				h.ExternalAttrs = mode << 16
			}
		}
	}
	b.refused(t, "mode", inPackage(t, nugetRuntimeFile, nil, mode("LICENSE", 0o100600)), []string{label + "LICENSE has mode 100600 of system 3, expected 100644 of 3"})
	b.refused(t, "no execute bit", inPackage(t, nugetRuntimeFile, nil, mode("/arcane-mcp", 0o100644)), []string{
		label + "tools/any/linux-x64/arcane-mcp has mode 100644 of system 3, expected 100755 of 3",
	})
	b.refused(t, "executable in the pointer", inPackage(t, nugetPointerFile, nil, mode("server.json", 0o100755)), []string{"/server.json has mode 100755"})
	b.refused(t, "signed", inPackage(t, nugetRuntimeFile, nil, func(h *zip.FileHeader) {
		if h.Name == licenseName {
			h.Name = ".Signature.p7s"
		}
	}), []string{label + "already carries .signature.p7s", label + "entries [", label + "LICENSE is not the repository's"})
	b.refused(t, "extra field", inPackage(t, nugetRuntimeFile, nil, func(h *zip.FileHeader) {
		if h.Name == licenseName {
			h.Extra = []byte("UT\x00\x00")
		}
	}), []string{label + "LICENSE carries an extra field (zip64 or timestamps)"})
	b.refused(t, "archive comment", func(dir string) {
		path := filepath.Join(dir, nugetFolder, nugetRuntimeFile)
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		binary.LittleEndian.PutUint16(data[len(data)-2:], 3)
		writeTestFile(t, path, append(data, "abc"...))
	}, []string{label + "an archive comment follows the end of the central directory"})
}

// TestValidateNuGet_Assets_HeldToThem validates against the release's assets.
func TestValidateNuGet_Assets_HeldToThem(t *testing.T) {
	b := newNuGetBuild(t)
	const label = nugetRuntimeFile + ": "
	stored := func(dir string) {
		path := filepath.Join(dir, nugetFolder, nugetRuntimeFile)
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		writeTestFile(t, path, otherCompression(t, data, nugetReadmeName))
	}
	b.refused(t, "another build", stored, []string{label + "a second build from the same binaries differs"}, "--binaries", "dist")
	if err := b.validate(t, stored); err != nil {
		t.Errorf("another build without the assets: %v", err)
	}
	// What is wrong already is not built again, nor installed.
	b.refused(t, "wrong already", inNuGetManifest(t, `"verified": true`, `"verified": false`), []string{"--allow-unverified"},
		"--binaries", "dist", "--smoke", "--dotnet", "missing")

	sums := filepath.Join(b.checkout, "dist", checksumsName)
	if err := os.Rename(sums, sums+".away"); err != nil {
		t.Fatal(err)
	}
	b.refused(t, "no second build", nil, []string{"a second build failed: " + sums + " not found: refusing unverified binaries"}, "--binaries", "dist")
	writeTestFile(t, filepath.Join(b.checkout, "dist", "arcane-mcp-linux-amd64"), []byte("x"))
	b.refused(t, "another asset", nil, []string{label + "the binary is not the release asset arcane-mcp-linux-amd64"}, "--binaries", "dist")
}

// TestValidateNuGet_DynamicBinary_Refused: the package of linux-x64 is also
// the one Alpine gets.
func TestValidateNuGet_DynamicBinary_Refused(t *testing.T) {
	c, stdout, _ := nugetCheckout(t)
	path := filepath.Join(c.checkout, "dist", "arcane-mcp-linux-amd64")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	binary.LittleEndian.PutUint32(data[64:], 3) // PT_INTERP
	writeTestFile(t, path, data)
	if err = os.Remove(filepath.Join(c.checkout, "dist", checksumsName)); err != nil {
		t.Fatal(err)
	}
	if err = runBuildNuGet(t.Context(), c, []string{"--binaries", "dist", "--version", "1.2.3", "--out", "built", "--allow-unverified"}); err != nil {
		t.Fatal(err)
	}
	(&nugetBuild{call: c, stdout: stdout}).refused(t, "dynamic", nil, []string{"--allow-unverified", nugetRuntimeFile + ": dynamically linked (PT_INTERP)"})
}

func TestParseXML_Attributes_WithTheirNamespace(t *testing.T) {
	root, err := parseXML([]byte(xmlHead + `<a xmlns:n="x" b="1" n:b="&quot;"><c/><d><c>1<!-- 2 --></c></d></a>` + "\n"))
	if err != nil {
		t.Fatal(err)
	}
	if got := root.attributes(); got != `xmlns:n="x" b="1" x:b="\""` {
		t.Errorf("attributes %s", got)
	}
	if found := root.all("", "c"); len(found) != 2 || found[1].Text != "1<!-- 2 -->" || len(root.all("x", "c")) != 0 {
		t.Errorf("elements %+v", found)
	}
}

// TestCheckSignable_Records_AsTheSignatureNeeds changes the bytes of a
// package where nuget.org's signature would not leave it intact.
func TestCheckSignable_Records_AsTheSignatureNeeds(t *testing.T) {
	data := packed(t, entry{name: "a", data: []byte("x")}, entry{name: "b"})
	end := bytes.LastIndex(data, []byte(zipEnd))
	directory := int(binary.LittleEndian.Uint32(data[end+16:]))
	with := func(at int, value string) []byte {
		return slices.Concat(data[:at], []byte(value), data[at+len(value):])
	}
	for _, c := range []struct {
		name string
		data []byte
		want []string
	}{
		{"as built", data, nil},
		{"no entries", packed(t), nil},
		{"empty file", nil, []string{"p: no end-of-central-directory record"}},
		{"no end record", data[:end], []string{"p: no end-of-central-directory record"}},
		{"cut end record", data[:len(data)-1], []string{"p: no end-of-central-directory record"}},
		{"comment", append(bytes.Clone(data), 'x'), []string{"p: an archive comment follows the end of the central directory"}},
		{"zip64 size", with(end+12, "\xff\xff\xff\xff"), []string{"p: the archive is in zip64 form"}},
		{"zip64 offset", with(end+16, "\xff\xff\xff\xff"), []string{"p: the archive is in zip64 form"}},
		{"zip64 count", with(end+10, "\xff\xff"), []string{"p: the archive is in zip64 form"}},
		{"zip64 locator", with(end-20, zip64Locator), []string{"p: the archive is in zip64 form"}},
		{"directory", with(directory, "XXXX"), []string{fmt.Sprintf("p: broken central directory at offset %d", directory)}},
		{"directory elsewhere", with(end+16, "\xff\xff\xff\x7f"), []string{"p: broken central directory at offset 2147483647"}},
		{"name past the end", with(directory+28, "\xff\xff"), []string{fmt.Sprintf("p: broken central directory at offset %d", directory)}},
		{"one entry too many", with(end+10, "\x03\x00"), []string{fmt.Sprintf("p: broken central directory at offset %d", end)}},
		{"comment of an entry", with(directory+32, "\x01\x00"), []string{fmt.Sprintf("p: broken central directory at offset %d", directory+48)}},
		{"descriptor in the directory", with(directory+8, "\x08\x00"), []string{"p: a is written with a data descriptor"}},
		{"descriptor in the entry", with(6, "\x08\x00"), []string{"p: a is written with a data descriptor"}},
		{"another flag", with(6, "\x00\x08"), nil},
		{"extra field in the entry", with(28, "\x04\x00"), []string{"p: a carries an extra field (zip64 or timestamps)"}},
		{"no entry", with(0, "XXXX"), []string{"p: a has no header at offset 0"}},
	} {
		v, _ := newTestValidation()
		v.checkSignable("p", c.data)
		expectProblems(t, c.name, v, c.want...)
	}
	// Whatever the bytes are, it reads none that is not there.
	for at := range data {
		v, _ := newTestValidation()
		v.checkSignable("p", with(at, "\xff"))
		v.checkSignable("p", data[at:])
	}
}

func TestCheckRecord_LastBytes_Read(t *testing.T) {
	record := append([]byte(zipDirectory), make([]byte, zipDirectorySize-len(zipDirectory))...)
	v, _ := newTestValidation()
	if next := v.checkRecord("p", record, 0); next != len(record) {
		t.Errorf("a record that ends the data: %d", next)
	}
	expectProblems(t, "a record alone", v, "has no header at offset 0")
	if next := v.checkRecord("p", record[:len(record)-1], 0); next != 0 {
		t.Errorf("a record that is cut: %d", next)
	}
	if next := v.checkRecord("p", record, -1); next != 0 {
		t.Errorf("before the data: %d", next)
	}
}

// How the stand-in dotnet installs, and the folder of packages it has to be
// given.
const (
	installMode   = "STAND_IN_INSTALL"
	installSource = "STAND_IN_SOURCE"
)

func init() { parts["dotnet"] = playDotnet }

// playDotnet is the .NET SDK, as far as the smoke test goes: `tool install`
// copies this program as the tool, and `dnx` is the tool. It takes no other
// command line, and no environment that would let it leave its directory.
func playDotnet(args []string) int {
	source := os.Getenv(installSource)
	tmp := filepath.Dir(os.Getenv("HOME"))
	for name, want := range map[string]string{
		"HOME": filepath.Join(tmp, "home"), "DOTNET_CLI_HOME": filepath.Join(tmp, "home"),
		"XDG_DATA_HOME": filepath.Join(tmp, "data"), "NUGET_PACKAGES": filepath.Join(tmp, "packages"),
		"DOTNET_GENERATE_ASPNET_CERTIFICATE": "false", "DOTNET_NOLOGO": "1",
		"DOTNET_CLI_TELEMETRY_OPTOUT": "1", "DOTNET_SKIP_FIRST_TIME_EXPERIENCE": "1",
	} {
		if got := os.Getenv(name); got != want || !strings.HasPrefix(filepath.Base(tmp), "arcane-mcp-nuget-smoke-") {
			fmt.Printf("%s is %q, want %q\n", name, got, want)
			return 9
		}
	}
	tools := filepath.Join(tmp, "tools")
	if slices.Equal(args, []string{"tool", "install", "jmrplens-arcane-mcp", "--version", "1.2.3", "--tool-path", tools, "--source", source}) {
		return installStandIn(filepath.Join(tools, standin.File(runtime.GOOS, "arcane-mcp")))
	}
	dnx := []string{"dnx", "jmrplens-arcane-mcp@1.2.3", "--source", source}
	if len(args) < len(dnx) || !slices.Equal(args[:len(dnx)], dnx) {
		fmt.Printf("unexpected arguments %q\n", args)
		return 9
	}
	args = args[len(dnx):]
	if len(args) == 0 {
		return playServer(nil)
	}
	if args[0] != "--" {
		fmt.Printf("dnx has no option %q\n", args[0])
		return 9
	}
	return playServer(args[1:])
}

// installStandIn copies this program to path, as STAND_IN_INSTALL says.
func installStandIn(path string) int {
	mode := os.FileMode(0o700)
	switch os.Getenv(installMode) {
	case "fails":
		fmt.Println("no such package for", os.Args[0])
		return 1
	case "nothing":
		return 0
	case "plain":
		mode = 0o600
	}
	self, unnamed := os.Executable()
	data, unread := os.ReadFile(self)
	if err := errors.Join(unnamed, unread, os.MkdirAll(filepath.Dir(path), 0o700),
		os.WriteFile(path, data, 0o600), os.Chmod(path, mode)); err != nil {
		fmt.Println(err)
		return 9
	}
	return 0
}

// newNuGetSmoke is a validation whose packages are in a directory the
// stand-in dotnet knows, and that dotnet's path.
func newNuGetSmoke(t *testing.T) (n *nugetValidation, dotnet string, printed *bytes.Buffer) {
	t.Helper()
	dir := resolvedDir(t)
	v, printed := newTestValidation()
	v.working = dir
	n = &nugetValidation{validation: v, out: filepath.Join(dir, "out")}
	t.Setenv(installSource, filepath.Join(n.out, "packages"))
	return n, writeStandIn(t, filepath.Join(dir, "sdk"), "dotnet"), printed
}

func TestSmoke_NuGetTool_InstalledAndRun(t *testing.T) {
	n, dotnet, printed := newNuGetSmoke(t)
	target, digest := releasetargets.Target{GOOS: runtime.GOOS}, digestOf(standin.Binary(t))
	const good = "  dotnet tool install: --version: arcane-mcp 1.2.3 (abc, today)\n" +
		"  dotnet tool install: initialize and tools/list: arcane-mcp 1.2.3, 2 tools\n" +
		"  dnx: --version: arcane-mcp 1.2.3 (abc, today)\n" +
		"  dnx: initialize and tools/list: arcane-mcp 1.2.3, 2 tools\n"
	n.smoke(t.Context(), dotnet, target, digest)
	expectProblems(t, "installed", n.validation)
	if printed.String() != good {
		t.Errorf("printed\n%s\nwant\n%s", printed, good)
	}
	for _, c := range []struct {
		name, install, server, digest string
		want                          []string
	}{
		{name: "fails", install: "fails", digest: digest, want: []string{"dotnet tool install failed: exit status 1: no such package for " + dotnet}},
		{name: "installs nothing", install: "nothing", digest: digest, want: []string{"no " + standin.File(runtime.GOOS, "arcane-mcp") + " command was installed"}},
		{name: "another binary", digest: "0", want: []string{"is not the release binary"}},
		{name: "no version", server: "no-version", digest: digest, want: []string{
			`dotnet tool install: --version printed "segmentation fault"`, `dnx: --version printed "segmentation fault"`,
		}},
		{name: "old server", server: "old-server", digest: digest, want: []string{
			`dotnet tool install: initialize answered the server "arcane-mcp" "1.2.2"`, `dnx: initialize answered the server "arcane-mcp" "1.2.2"`,
		}},
		{name: "one tool", server: "one-tool", digest: digest, want: []string{
			`dotnet tool install: tools/list answered ["arcane_find_action"]`, `dnx: tools/list answered ["arcane_find_action"]`,
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Setenv(installMode, c.install)
			t.Setenv(standInMode, c.server)
			n.problems = nil
			n.smoke(t.Context(), dotnet, target, c.digest)
			expectProblems(t, c.name, n.validation, c.want...)
		})
	}
}

func TestSmoke_NuGetToolThatIsNotExecutable_Refused(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows has no such bit")
	}
	n, dotnet, _ := newNuGetSmoke(t)
	t.Setenv(installMode, "plain")
	n.smoke(t.Context(), dotnet, releasetargets.Target{GOOS: runtime.GOOS}, digestOf(standin.Binary(t)))
	expectProblems(t, "no execute bit", n.validation, "the installed arcane-mcp is not executable", "dotnet tool install: --version failed: ")
}

// TestSmoke_NuGetDirectory_GoneAfterwards: it leaves nothing, and says when
// it cannot begin.
func TestSmoke_NuGetDirectory_GoneAfterwards(t *testing.T) {
	n, dotnet, _ := newNuGetSmoke(t)
	tmp := t.TempDir()
	setTemporary := func(dir string) {
		for _, name := range []string{"TMPDIR", "TMP", "TEMP"} {
			t.Setenv(name, dir)
		}
	}
	setTemporary(tmp)
	target := releasetargets.Target{GOOS: runtime.GOOS}
	n.smoke(t.Context(), dotnet, target, digestOf(standin.Binary(t)))
	expectProblems(t, "installed", n.validation)
	if left, err := os.ReadDir(tmp); err != nil || len(left) != 0 {
		t.Errorf("left %v, %v", left, err)
	}
	setTemporary(filepath.Join(tmp, "missing"))
	n.smoke(t.Context(), dotnet, target, "")
	expectProblems(t, "no directory", n.validation, "the smoke test has no directory: ")
}

// TestCheckSmoke_Dotnet_FoundAndRunByItsWholePath finds the SDK on PATH, by a
// path from the working directory and through a link, whose name it keeps. The
// stand-in names the path it was started by.
func TestCheckSmoke_Dotnet_FoundAndRunByItsWholePath(t *testing.T) {
	n, dotnet, printed := newNuGetSmoke(t)
	n.goos, n.goarch = "windows", "arm64"
	packages := nugetPackages("1.2.3")
	t.Setenv(installMode, "fails")
	t.Setenv("PATH", filepath.Dir(dotnet))
	check := func(name, given, want string) {
		t.Helper()
		n.problems = nil
		n.checkSmoke(t.Context(), given, packages)
		expectProblems(t, name, n.validation, "no such package for "+want)
	}
	check("on PATH", "dotnet", dotnet)
	check("whole path", dotnet, dotnet)
	check("from the working directory", filepath.Join("sdk", filepath.Base(dotnet)), dotnet)
	link := filepath.Join(n.working, "link", filepath.Base(dotnet))
	if err := os.Mkdir(filepath.Dir(link), 0o700); err != nil {
		t.Fatal(err)
	}

	n.problems = nil
	n.checkSmoke(t.Context(), filepath.Join("sdk", "missing"), packages)
	n.checkSmoke(t.Context(), "missing", packages)
	expectProblems(t, "missing", n.validation,
		"--smoke needs the .NET 10 SDK or later: "+filepath.Join("sdk", "missing")+" is not on PATH (--dotnet)",
		"--smoke needs the .NET 10 SDK or later: missing is not on PATH (--dotnet)")

	for _, other := range []struct{ goos, goarch string }{{"plan9", "amd64"}, {"linux", "riscv64"}} {
		n.problems, n.goos, n.goarch = nil, other.goos, other.goarch
		printed.Reset()
		n.checkSmoke(t.Context(), dotnet, packages)
		expectProblems(t, "no package", n.validation)
		if want := "  smoke test skipped: no package for " + other.goos + "/" + other.goarch + "\n"; printed.String() != want {
			t.Errorf("printed %q, want %q", printed, want)
		}
	}
	n.goos, n.goarch = "linux", "arm64"
	symlink(t, dotnet, link) // it skips the rest where links cannot be made
	check("link", link, link)
}

// TestCheckSmoke_Package_OfThisSystem installs with the digest of the system's
// own package, and no other.
func TestCheckSmoke_Package_OfThisSystem(t *testing.T) {
	n, dotnet, _ := newNuGetSmoke(t)
	n.goos, n.goarch = runtime.GOOS, "arm64"
	packages := nugetPackages("1.2.3")
	for i := range packages {
		packages[i].SHA256 = new("0")
		if orEmpty(packages[i].Asset) == standin.File(runtime.GOOS, "arcane-mcp-"+runtime.GOOS+"-arm64") {
			packages[i].SHA256 = new(digestOf(standin.Binary(t)))
		}
	}
	n.checkSmoke(t.Context(), dotnet, packages)
	expectProblems(t, "installed", n.validation)
}

// TestValidateNuGet_Smoke_AfterTheChecks reaches the smoke test from the
// command line.
func TestValidateNuGet_Smoke_AfterTheChecks(t *testing.T) {
	if _, found := releasetargets.For(runtime.GOOS, runtime.GOARCH); !found {
		t.Skip("the release has no package for this system")
	}
	b := newNuGetBuild(t)
	dotnet := writeStandIn(t, filepath.Join(b.checkout, "sdk"), "dotnet")
	t.Setenv(installMode, "fails")
	t.Setenv(installSource, filepath.Join(b.checkout, "copy1", "packages"))
	b.refused(t, "smoke", nil, []string{"dotnet tool install failed: "}, "--smoke", "--dotnet", dotnet)
	b.refused(t, "no dotnet", nil, []string{"is not on PATH (--dotnet)"}, "--smoke", "--dotnet", filepath.Join("sdk", "missing"))
	t.Setenv("PATH", t.TempDir())
	b.refused(t, "no dotnet on PATH", nil, []string{": dotnet is not on PATH (--dotnet)"}, "--smoke")
}
