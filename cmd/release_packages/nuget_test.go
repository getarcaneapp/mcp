// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

package main

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/google/jsonschema-go/jsonschema"

	"github.com/jmrplens/arcane-mcp/v3/internal/releasetargets"
)

// ownNuspecLicense writes the license of this repository in the recorded
// nuspecs: up to v3.2.0 it was MIT. Nothing else of a package may differ from
// the script's.
func ownNuspecLicense(texts map[string]string) {
	license := strings.NewReplacer(
		`<license type="expression">MIT</license>`, `<license type="expression">BSD-3-Clause</license>`,
		"<licenseUrl>https://licenses.nuget.org/MIT</licenseUrl>", "<licenseUrl>https://licenses.nuget.org/BSD-3-Clause</licenseUrl>",
	)
	for name, text := range texts {
		if strings.HasSuffix(name, ".nuspec") {
			texts[name] = license.Replace(text)
		}
	}
}

// TestBuildNuGet_Record_SameAsTheScript holds the build to what
// scripts/build_nuget.py did, but for the license.
func TestBuildNuGet_Record_SameAsTheScript(t *testing.T) {
	changed := sharedOutcomes(nugetReadme)
	// The script ended with a traceback.
	maps.Copy(changed, map[string]outcome{
		"no icon":              {1, "<base>/root/site/public/logo-512.png not found"},
		"no server.json":       {1, "<base>/root/server.json not found"},
		"server.json not JSON": {1, "server.json is not JSON: jsontext: unexpected EOF after offset 1"},
	})
	// The commit is part of the command line, as the version is.
	for _, commit := range []string{"main", strings.Repeat("0", 39), strings.Repeat("0", 41), strings.Repeat("A", 40), ""} {
		changed[fmt.Sprintf("commit %q", commit)] = outcome{2, fmt.Sprintf("--commit must be a full commit SHA, got %q", commit)}
	}
	comparison{command: "build-nuget", run: runBuildNuGet, changed: changed, adapt: ownNuspecLicense}.check(t)
}

// TestNuGetPackages_Names_RuntimesFirst holds the ids, which nobody may
// change after a release, and the order of the push.
func TestNuGetPackages_Names_RuntimesFirst(t *testing.T) {
	var got []string
	for _, p := range nugetPackages("1.2.3") {
		got = append(got, fmt.Sprint(p.File, " ", p.ID, " ", orEmpty(p.RID), " ", orEmpty(p.Asset), orEmpty(p.SHA256)))
	}
	if want := []string{
		"jmrplens-arcane-mcp.linux-x64.1.2.3.nupkg jmrplens-arcane-mcp.linux-x64 linux-x64 arcane-mcp-linux-amd64",
		"jmrplens-arcane-mcp.linux-arm64.1.2.3.nupkg jmrplens-arcane-mcp.linux-arm64 linux-arm64 arcane-mcp-linux-arm64",
		"jmrplens-arcane-mcp.osx-x64.1.2.3.nupkg jmrplens-arcane-mcp.osx-x64 osx-x64 arcane-mcp-darwin-amd64",
		"jmrplens-arcane-mcp.osx-arm64.1.2.3.nupkg jmrplens-arcane-mcp.osx-arm64 osx-arm64 arcane-mcp-darwin-arm64",
		"jmrplens-arcane-mcp.win-x64.1.2.3.nupkg jmrplens-arcane-mcp.win-x64 win-x64 arcane-mcp-windows-amd64.exe",
		"jmrplens-arcane-mcp.win-arm64.1.2.3.nupkg jmrplens-arcane-mcp.win-arm64 win-arm64 arcane-mcp-windows-arm64.exe",
		"jmrplens-arcane-mcp.1.2.3.nupkg jmrplens-arcane-mcp  ",
	}; !slices.Equal(got, want) {
		t.Errorf("packages\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if releasetargets.ToolFramework != "net10.0" || nugetPointerSettingsName != "tools/net10.0/any/DotnetToolSettings.xml" {
		t.Errorf("the pointer's settings are at %s", nugetPointerSettingsName)
	}
}

// TestNuGetFiles_Repository_ValidForTheRegistry reads this repository's own
// files, and holds the server.json of the pointer to the registry's schema.
func TestNuGetFiles_Repository_ValidForTheRegistry(t *testing.T) {
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	files, err := places{checkout: root}.nugetFiles("1.2.3")
	if err != nil {
		t.Fatal(err)
	}
	if files.copyright != "Copyright (c) 2026, José M. Requena Plens" || !strings.Contains(files.readme, "dnx "+packageName+"\n") || len(files.icon) == 0 {
		t.Errorf("copyright %q, an icon of %d bytes, README\n%s", files.copyright, len(files.icon), files.readme)
	}
	data, err := os.ReadFile(filepath.Join(root, "test", "release", "testdata", "server.schema.2025-12-11.json"))
	if err != nil {
		t.Fatal(err)
	}
	var schema jsonschema.Schema
	var server any
	if err = json.Unmarshal(data, &schema); err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(files.server, &server); err != nil {
		t.Fatal(err)
	}
	resolved, err := schema.Resolve(nil)
	if err != nil {
		t.Fatal(err)
	}
	if err = resolved.Validate(server); err != nil {
		t.Errorf("%v:\n%s", err, files.server)
	}
}

// TestBuildNuGet_PackageThatCannotBeWritten_Named: a version of 300 digits
// makes a file name no file system takes.
func TestBuildNuGet_PackageThatCannotBeWritten_Named(t *testing.T) {
	c, stdout, _ := nugetCheckout(t)
	err := runBuildNuGet(t.Context(), c, []string{"--binaries", "dist", "--version", "1.2." + strings.Repeat("3", 300)})
	if err == nil || !strings.HasPrefix(err.Error(), "writing a package: ") || stdout.Len() != 0 {
		t.Errorf("%v, printed %q", err, stdout)
	}
}

func TestNuGetServerJSON_OtherShapes_Refused(t *testing.T) {
	const (
		notOne = "server.json must declare exactly one nuget package jmrplens-arcane-mcp"
		entry  = `{"registryType":"nuget","identifier":"jmrplens-arcane-mcp"}`
	)
	for text, want := range map[string]string{
		"":                             "server.json is not JSON: ",
		"{} x":                         "server.json is not JSON: ",
		`{"name":"a","name":"b"}`:      "server.json is not JSON: ",
		"3":                            notOne,
		"[" + entry + "]":              notOne,
		`{"packages":3}`:               notOne,
		`{"packages":` + entry + `}`:   notOne,
		`{"packages":[3,"a",null,[]]}`: notOne,
		`{"packages":[{"registryType":"nuget","identifier":"arcane-mcp"}]}`:          notOne,
		`{"packages":[{"registryType":"npm","identifier":"jmrplens-arcane-mcp"}]}`:   notOne,
		`{"packages":[{"RegistryType":"nuget","identifier":"jmrplens-arcane-mcp"}]}`: notOne,
	} {
		if got, err := nugetServerJSON(text, "1.2.3"); err == nil || !strings.HasPrefix(err.Error(), want) {
			t.Errorf("%s: %s, %v, want %q", text, got, err, want)
		}
	}
	const want = "{\n  \"version\": \"1.2.3\",\n  \"packages\": [\n    {\n      \"registryType\": \"nuget\",\n      \"identifier\": \"jmrplens-arcane-mcp\",\n      \"version\": \"1.2.3\"\n    }\n  ]\n}\n"
	if got, err := nugetServerJSON(`{"packages":[3,`+entry+`],"other":1}`, "1.2.3"); err != nil || string(got) != want {
		t.Errorf("%s, %v, want\n%s", got, err, want)
	}
}

// TestJSONObject_With_LeavesTheFirst: a change makes another object.
func TestJSONObject_With_LeavesTheFirst(t *testing.T) {
	o := readObject([]byte(`{"a":1,"b":2}`))
	if got := string(o.with("a", []byte("3")).with("c", []byte("4")).value()); got != `{"a":3,"b":2,"c":4}` {
		t.Errorf("changed: %s", got)
	}
	if got := string(o.value()); got != `{"a":1,"b":2}` {
		t.Errorf("the first: %s", got)
	}
}

func TestShortNumber_Forms(t *testing.T) {
	for number, want := range map[string]string{
		"0": "0", "-0": "0", "-0.0": "-0.0", "7": "7", "12345678901234567890": "12345678901234567890",
		"1.50": "1.5", "1.250": "1.25", "1e5": "100000.0", "1E5": "100000.0", "25e-1": "2.5", "1e999": "1e999",
	} {
		if got := shortNumber(number); got != want {
			t.Errorf("%s: %s, want %s", number, got, want)
		}
	}
}
