// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

package main

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/jmrplens/arcane-mcp/v3/cmd/internal/fileheader"
	"github.com/jmrplens/arcane-mcp/v3/internal/releasetargets"
)

// The names of the PyPI distribution. The name arcane-mcp on PyPI belongs to
// another project, so the distribution is packageName. The command and the
// Python module keep the plain name.
const (
	wheelName   = "jmrplens_arcane_mcp" // packageName as file names have it
	wheelModule = "arcane_mcp"
	wheelsDir   = "wheels" // in the output directory: what is uploaded, and nothing else
	pypiReadme  = "pypi/README.md"
)

// moduleHeader opens both Python modules of a wheel, as every source file of
// the repository opens.
const moduleHeader = "# " + fileheader.CopyrightStatement + "\n# " + fileheader.LicenseStatement + "\n\n"

// moduleInit is the wheel's arcane_mcp/__init__.py, with %s for the version.
const moduleInit = moduleHeader + `"""The arcane-mcp binary this wheel installed.

The binary is the ` + "`arcane-mcp`" + ` command itself (the wheel puts it on the
environment's scripts path); this module only adds ` + "`python -m arcane_mcp`" + `
and find_binary() for programmatic use.
"""

import os
import subprocess
import sys
import sysconfig

__version__ = "%s"

_BINARY = "arcane-mcp.exe" if os.name == "nt" else "arcane-mcp"


def find_binary():
    """Return the path of the installed arcane-mcp binary."""
    candidates = [
        sysconfig.get_path("scripts"),
        os.path.dirname(sys.executable),
    ]
    user = sysconfig.get_preferred_scheme("user") if hasattr(sysconfig, "get_preferred_scheme") else None
    if user:
        candidates.append(sysconfig.get_path("scripts", user))
    for directory in candidates:
        if directory:
            path = os.path.join(directory, _BINARY)
            if os.path.isfile(path):
                return path
    raise FileNotFoundError("the arcane-mcp binary is not installed next to " + sys.executable)


def main():
    """Run the binary with this process's arguments, stdio and environment."""
    path = find_binary()
    argv = [path] + sys.argv[1:]
    if os.name == "nt":
        try:
            raise SystemExit(subprocess.call(argv))
        except KeyboardInterrupt:
            raise SystemExit(130) from None
    os.execv(path, argv)
`

// moduleMain is the wheel's arcane_mcp/__main__.py.
const moduleMain = moduleHeader + `from arcane_mcp import main

main()
`

// entryPoints is the wheel's entry_points.txt: one console script, named
// after the distribution. `uvx jmrplens-arcane-mcp` and the runtimeHint of
// the MCP Registry look for a command of that name. One named arcane-mcp
// would take the place of the binary.
const entryPoints = "[console_scripts]\n" + packageName + " = " + wheelModule + ":main\n"

// metadataHeaders are the headers of the wheel's METADATA, with %s for the
// version. The license is written as core metadata 2.4 has it (PEP 639): an
// expression and the files. PyPI refuses the old License field and the
// License :: classifiers beside them.
const metadataHeaders = `Metadata-Version: 2.4
Name: ` + packageName + `
Version: %s
Summary: MCP server for Arcane (Docker management): every Arcane capability as Model Context Protocol tools
Author-email: José M. Requena Plens <mail@jmrp.eu>
License-Expression: BSD-3-Clause
License-File: ` + licenseName + `
License-File: ` + noticesName + `
Keywords: mcp,model-context-protocol,arcane,docker,compose,mcp-server
Project-URL: Homepage, ` + docsURL + `
Project-URL: Documentation, ` + docsURL + `
Project-URL: Repository, ` + repositoryURL + `
Project-URL: Changelog, ` + repositoryURL + `/releases
Project-URL: Issues, ` + repositoryURL + `/issues
Project-URL: Security, ` + repositoryURL + `/security/policy
Classifier: Development Status :: 4 - Beta
Classifier: Environment :: Console
Classifier: Intended Audience :: Developers
Classifier: Intended Audience :: System Administrators
Classifier: Operating System :: MacOS
Classifier: Operating System :: Microsoft :: Windows
Classifier: Operating System :: POSIX :: Linux
Classifier: Programming Language :: Go
Classifier: Topic :: System :: Systems Administration
Requires-Python: >=3.9
Description-Content-Type: text/markdown

`

// wheelsManifest is what a build writes about the wheels in manifest.json.
type wheelsManifest struct {
	Version  string      `json:"version"`
	Verified bool        `json:"verified"` // the binaries were held to checksums.txt
	Wheels   []wheelNote `json:"wheels"`
}

// wheelNote is one wheel of the manifest.
type wheelNote struct {
	File   string `json:"file"`
	Tag    string `json:"tag"`
	Asset  string `json:"asset"`
	SHA256 string `json:"sha256"` // of the binary
}

// wheelFile is the file name of a target's wheel.
func wheelFile(version string, target releasetargets.Target) string {
	return fmt.Sprintf("%s-%s-py3-none-%s.whl", wheelName, version, target.WheelTag)
}

// wheelPaths are the directories in a wheel that have the version in their
// name.
//
// An installer has to put what is in .data/scripts on the scripts path of the
// environment, with the execute bit set. So the arcane-mcp command is the
// release binary, and no Python runs between a client and the server.
func wheelPaths(version string) (distInfo, scripts string) {
	return wheelName + "-" + version + ".dist-info/", wheelName + "-" + version + ".data/scripts/"
}

// wheelTags is the wheel's WHEEL, with a line for each tag of the target.
func wheelTags(target releasetargets.Target) string {
	var text strings.Builder
	text.WriteString("Wheel-Version: 1.0\nGenerator: " + commandName + " " + toolName + "\nRoot-Is-Purelib: false\n")
	for tag := range strings.SplitSeq(target.WheelTag, ".") {
		text.WriteString("Tag: py3-none-" + tag + "\n")
	}
	return text.String()
}

// recordLine is the line of an entry in RECORD: its name, its SHA-256 and its
// size.
func recordLine(name string, data []byte) string {
	sum := sha256.Sum256(data)
	return fmt.Sprintf("%s,sha256=%s,%d\n", name, base64.RawURLEncoding.EncodeToString(sum[:]), len(data))
}

// wheelEntries are the entries of the wheel of one binary. RECORD is the last
// one, and names itself without a digest.
func wheelEntries(version, readme string, files releaseFiles, binary releaseBinary) []entry {
	distInfo, scripts := wheelPaths(version)
	entries := []entry{
		{name: wheelModule + "/__init__.py", data: fmt.Appendf(nil, moduleInit, version)},
		{name: wheelModule + "/__main__.py", data: []byte(moduleMain)},
		{name: scripts + binary.Executable(commandName), data: binary.data, executable: true},
		{name: distInfo + "METADATA", data: append(fmt.Appendf(nil, metadataHeaders, version), readme...)},
		{name: distInfo + "WHEEL", data: []byte(wheelTags(binary.Target))},
		{name: distInfo + "entry_points.txt", data: []byte(entryPoints)},
		{name: distInfo + "licenses/" + licenseName, data: files.license},
		{name: distInfo + "licenses/" + noticesName, data: files.notices},
	}
	var record strings.Builder
	for _, e := range entries {
		record.WriteString(recordLine(e.name, e.data))
	}
	record.WriteString(distInfo + "RECORD,,\n")
	return append(entries, entry{name: distInfo + "RECORD", data: []byte(record.String())})
}

// wheels builds the six wheels and their manifest in the output directory.
// Everything is read and checked before that directory is emptied.
func (b build) wheels() (wheelsManifest, error) {
	readme, err := b.readDescription(pypiReadme)
	if err != nil {
		return wheelsManifest{}, err
	}
	files, err := b.read()
	if err != nil {
		return wheelsManifest{}, err
	}
	dir, err := b.emptyOutput(wheelsDir)
	if err != nil {
		return wheelsManifest{}, err
	}
	manifest := wheelsManifest{Version: b.version, Verified: files.verified}
	for _, binary := range files.binaries {
		name := wheelFile(b.version, binary.Target)
		err = writePackage(filepath.Join(dir, name), wheelEntries(b.version, readme, files, binary))
		if err != nil {
			return wheelsManifest{}, err
		}
		manifest.Wheels = append(manifest.Wheels, wheelNote{File: name, Tag: binary.WheelTag, Asset: binary.Asset, SHA256: binary.sha256})
	}
	return manifest, b.writeManifest(manifest)
}

// runBuildPyPI builds the PyPI distribution from the release's binaries: one
// wheel for each, as ruff, uv and ziglang ship theirs.
func runBuildPyPI(_ context.Context, c *call, args []string) error {
	b, err := c.newBuild(newFlags(), args, "dist/pypi")
	if err != nil {
		return err
	}
	manifest, err := b.wheels()
	if err != nil {
		return err
	}
	c.printf("PyPI wheels %s in %s:\n", b.version, filepath.Join(b.out, wheelsDir))
	for _, wheel := range manifest.Wheels {
		c.printf("  %s\n", wheel.File)
	}
	return nil
}
