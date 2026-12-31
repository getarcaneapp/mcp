// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

package main

import (
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/cmd/internal/fileheader"
	"github.com/jmrplens/arcane-mcp/v3/internal/releasetargets"
)

// ownTexts writes in the texts of a recorded wheel what differs now: WHEEL
// names the program that made it, METADATA and the header of both modules name
// the license, which was MIT up to v3.2.0, and RECORD has the digests of them
// all. Nothing else of a wheel may differ from the script's.
func ownTexts(texts map[string]string) {
	changes := []struct{ suffix, theirs, ours string }{
		{".dist-info/WHEEL", "Generator: arcane-mcp scripts/build_pypi.py\n", "Generator: arcane-mcp release_packages\n"},
		{".dist-info/METADATA", "\nLicense-Expression: MIT\n", "\nLicense-Expression: BSD-3-Clause\n"},
		{".py", "\n# SPDX-License-Identifier: MIT\n", "\n# " + fileheader.LicenseStatement + "\n"},
	}
	var rows []string
	for name, before := range texts {
		for _, change := range changes {
			if strings.HasSuffix(name, change.suffix) {
				texts[name] = strings.Replace(before, change.theirs, change.ours, 1)
				rows = append(rows, wheelRow(name, before), wheelRow(name, texts[name]))
			}
		}
	}
	for name, text := range texts {
		if strings.HasSuffix(name, ".dist-info/RECORD") {
			texts[name] = strings.NewReplacer(rows...).Replace(text)
		}
	}
}

// wheelRow is the line of a wheel's RECORD for the entry name.
func wheelRow(name, text string) string {
	sum := sha256.Sum256([]byte(text))
	return fmt.Sprintf("%s,sha256=%s,%d\n", name, strings.TrimRight(base64.URLEncoding.EncodeToString(sum[:]), "="), len(text))
}

func TestBuildPyPI_Record_SameAsTheScript(t *testing.T) {
	comparison{command: "build-pypi", run: runBuildPyPI, changed: sharedOutcomes(pypiReadme), adapt: ownTexts}.check(t)
}

// TestBuildPyPI_WheelThatCannotBeWritten_Refused: with these versions the
// names of the wheels are longer than a file system takes, and the names in
// them longer than a zip archive takes.
func TestBuildPyPI_WheelThatCannotBeWritten_Refused(t *testing.T) {
	c, stdout, _ := newTestCall(t)
	var record packagesRecord
	readRecord(t, &record)
	record.layOut(t, c.checkout, nil)
	for digits, reason := range map[int]string{300: "", 1 << 16: ": zip: FileHeader.Name too long"} {
		err := runBuildPyPI(t.Context(), c, []string{"--binaries", "dist", "--out", "out", "--version", "1.2." + strings.Repeat("3", digits)})
		if err == nil || !strings.HasPrefix(err.Error(), "writing a package: ") || !strings.HasSuffix(err.Error(), reason) || stdout.Len() != 0 {
			t.Errorf("%d digits: %.200v, printed %.200q", digits, err, stdout)
		}
	}
}

// TestWheelEntries_Modules_OpenWithTheFileHeader: no gate reads the wheels,
// and they publish both modules as source.
func TestWheelEntries_Modules_OpenWithTheFileHeader(t *testing.T) {
	header := strings.ReplaceAll(fileheader.Go, "// ", "# ")
	entries := wheelEntries("1.2.3", "", releaseFiles{}, releaseBinary{})
	for _, e := range entries[:2] {
		if !strings.HasPrefix(string(e.data), header) || !strings.HasSuffix(e.name, ".py") {
			t.Errorf("%s opens with %.120q, want %q", e.name, e.data, header)
		}
	}
}

// TestWheelEntries_Names_OfTheProject: arcane-mcp on PyPI is another project,
// so the distribution and its console script have the owner's prefix, and the
// binary keeps the plain name.
func TestWheelEntries_Names_OfTheProject(t *testing.T) {
	for _, target := range releasetargets.All() {
		if got, want := wheelFile("1.2.3", target), "jmrplens_arcane_mcp-1.2.3-py3-none-"+target.WheelTag+".whl"; got != want {
			t.Errorf("the wheel is %s, want %s", got, want)
		}
		contents := map[string]string{}
		for _, e := range wheelEntries("1.2.3", "", releaseFiles{}, releaseBinary{Target: target, data: []byte("the binary")}) {
			contents[e.name] = string(e.data)
			if e.executable != (string(e.data) == "the binary") {
				t.Errorf("%s: executable %t", e.name, e.executable)
			}
		}
		script := "arcane-mcp"
		if target.GOOS == "windows" {
			script += ".exe"
		}
		const distInfo = "jmrplens_arcane_mcp-1.2.3.dist-info/"
		if contents["jmrplens_arcane_mcp-1.2.3.data/scripts/"+script] != "the binary" ||
			!strings.Contains(contents[distInfo+"METADATA"], "\nName: jmrplens-arcane-mcp\n") ||
			contents[distInfo+"entry_points.txt"] != "[console_scripts]\njmrplens-arcane-mcp = arcane_mcp:main\n" {
			t.Errorf("%s: %q", target.Asset, contents)
		}
	}
}

// TestBuildPyPI_Paths_InsideOnly gives each path the command takes a
// directory it may not use, and the default output one it may.
func TestBuildPyPI_Paths_InsideOnly(t *testing.T) {
	c, stdout, _ := newTestCall(t)
	var record packagesRecord
	readRecord(t, &record)
	record.layOut(t, c.checkout, nil)
	outside := resolvedDir(t)
	for _, args := range [][]string{{"--binaries", outside, "--out", "out"}, {"--binaries", "dist", "--out", outside}} {
		err := runBuildPyPI(t.Context(), c, append(args, "--version", "1.2.3"))
		if err == nil || !strings.Contains(err.Error(), "is outside the directories it may use") {
			t.Errorf("%q: %v", args, err)
		}
	}
	if err := runBuildPyPI(t.Context(), c, []string{"--binaries", "dist", "--version", "1.2.3"}); err != nil {
		t.Fatal(err)
	}
	wheels := c.repository("dist/pypi/wheels")
	if !strings.HasPrefix(stdout.String(), "PyPI wheels 1.2.3 in "+wheels+":\n  jmrplens_arcane_mcp-1.2.3-") {
		t.Errorf("printed %q", stdout)
	}
	if found, err := filepath.Glob(filepath.Join(wheels, "*.whl")); err != nil || len(found) != 6 {
		t.Errorf("%s has %q (%v)", wheels, found, err)
	}
}
