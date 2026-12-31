// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/jmrplens/arcane-mcp/v3/cmd/internal/releaseassets"
	"github.com/jmrplens/arcane-mcp/v3/internal/releasetargets"
)

// The names every channel shares.
const (
	commandName   = "arcane-mcp" // the binary, in every package
	packageName   = "jmrplens-arcane-mcp"
	serverName    = "io.github.jmrplens/arcane-mcp" // in the MCP Registry
	repositoryURL = "https://github.com/jmrplens/arcane-mcp"
	docsURL       = "https://docs.jmrp.io/arcane-mcp/"

	checksumsName = "checksums.txt"
	noticesName   = "THIRD_PARTY_NOTICES"
	licenseName   = "LICENSE"
	manifestName  = "manifest.json" // what a build writes about itself
)

// nameLine is the line the MCP Registry looks for in the description of a
// package, to know that its owner published the server.
const nameLine = "mcp-name: " + serverName

// releaseVersion is a release's version, X.Y.Z without leading zeros.
var releaseVersion = regexp.MustCompile(`^(0|[1-9]\d*)\.(0|[1-9]\d*)\.(0|[1-9]\d*)$`)

// build is what a build of one channel's packages is asked for. Its paths are
// resolved.
type build struct {
	places
	binaries        string // the directory of the release's assets
	version         string
	out             string // the output directory, emptied first
	allowUnverified bool   // go on without a checksums.txt
}

// newBuild reads the command line of a build. The packages go to defaultOut in
// the checkout unless --out names another directory. The flags that only one
// channel has are in set already.
func (c *call) newBuild(set *flag.FlagSet, args []string, defaultOut string) (build, error) {
	b := build{places: c.places}
	binaries := set.String("binaries", "", "directory with the release's assets and their checksums.txt")
	set.StringVar(&b.version, "version", "", "version of the release, X.Y.Z")
	out := set.String("out", "", "output directory, emptied first (default "+defaultOut+" in the checkout)")
	set.BoolVar(&b.allowUnverified, "allow-unverified", false, "build without a checksums.txt (never in CI)")
	if _, err := parse(set, args, 0); err != nil {
		return build{}, err
	}
	if *binaries == "" || !isSet(set, "version") {
		return build{}, usageError{errors.New("--binaries and --version are required")}
	}
	if err := c.inCheckout(); err != nil {
		return build{}, err
	}
	if *out == "" {
		*out = c.repository(defaultOut)
	}
	var err error
	if b.binaries, err = c.path(*binaries); err != nil {
		return build{}, err
	}
	if b.out, err = c.path(*out); err != nil {
		return build{}, err
	}
	if !releaseVersion.MatchString(b.version) {
		return build{}, usageError{fmt.Errorf("--version must be X.Y.Z, got %q", b.version)}
	}
	return b, nil
}

// isSet says whether the command line gave the flag, with any value.
func isSet(set *flag.FlagSet, name string) bool {
	given := false
	set.Visit(func(f *flag.Flag) {
		if f.Name == name {
			given = true
		}
	})
	return given
}

// releaseFiles is what both builds pack, read and checked before anything is
// written.
type releaseFiles struct {
	verified bool // held to checksums.txt
	license  []byte
	notices  []byte
	binaries []releaseBinary // in the order of releasetargets.All
}

// releaseBinary is the binary of one target.
type releaseBinary struct {
	releasetargets.Target
	data   []byte
	sha256 string
}

// read reads the license of the repository, and from the release's assets the
// notices and the six binaries.
func (b build) read() (releaseFiles, error) {
	assets, err := b.openAssets()
	if err != nil {
		return releaseFiles{}, err
	}
	files := releaseFiles{verified: assets.verified}
	if files.license, err = readFile(b.repository(licenseName)); err != nil {
		return releaseFiles{}, err
	}
	if files.notices, _, err = assets.read(noticesName); err != nil {
		return releaseFiles{}, err
	}
	for _, target := range releasetargets.All() {
		binary := releaseBinary{Target: target}
		if binary.data, binary.sha256, err = assets.read(target.Asset); err != nil {
			return releaseFiles{}, err
		}
		files.binaries = append(files.binaries, binary)
	}
	return files, nil
}

// releaseAssets is the directory of a release's assets, and what its
// checksums.txt says when it has one.
type releaseAssets struct {
	dir      string
	verified bool
	digests  map[string]string
}

// openAssets reads checksums.txt, the list cosign signs. --allow-unverified is
// for a directory without that list and for nothing else: with one that
// cannot be read, or that says otherwise, the build stops.
func (b build) openAssets() (releaseAssets, error) {
	path := filepath.Join(b.binaries, checksumsName)
	sums, err := releaseassets.ReadChecksums(path)
	if err == nil {
		return releaseAssets{dir: b.binaries, verified: true, digests: sums.Digests}, nil
	}
	if !errors.Is(err, fs.ErrNotExist) {
		return releaseAssets{}, err
	}
	if !b.allowUnverified {
		return releaseAssets{}, fmt.Errorf("%s not found: refusing unverified binaries (--allow-unverified)", path)
	}
	return releaseAssets{dir: b.binaries}, nil
}

// read reads an asset, held to checksums.txt, and its SHA-256.
func (a releaseAssets) read(name string) (data []byte, digest string, err error) {
	data, err = readFile(filepath.Join(a.dir, name))
	if err != nil {
		return nil, "", err
	}
	digest = releaseassets.Digest(data)
	if !a.verified {
		return data, digest, nil
	}
	want, listed := a.digests[name]
	if !listed {
		return nil, "", fmt.Errorf("%s is not listed in %s", name, filepath.Join(a.dir, checksumsName))
	}
	if digest != want {
		return nil, "", fmt.Errorf("%s is sha256 %s, checksums.txt says %s", name, digest, want)
	}
	return data, digest, nil
}

// readFile reads a whole file. An error names it.
func readFile(path string) ([]byte, error) {
	data, err := os.ReadFile(filepath.Clean(path))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("%s not found", path)
	}
	if err != nil {
		return nil, fmt.Errorf("reading a file: %w", err)
	}
	return data, nil
}

// lineEnds turns the line ends of Windows and of the old Mac into \n.
var lineEnds = strings.NewReplacer("\r\n", "\n", "\r", "\n")

// readText reads a text of the repository. A checkout on Windows can have it
// with other line ends, and the packages must be the same.
func (p places) readText(path string) (string, error) {
	data, err := readFile(p.repository(path))
	if err != nil {
		return "", err
	}
	if !utf8.Valid(data) {
		return "", fmt.Errorf("%s is not UTF-8", path)
	}
	return lineEnds.Replace(string(data)), nil
}

// readDescription reads the README a package is published with, which must
// have the line the MCP Registry looks for.
func (p places) readDescription(path string) (string, error) {
	text, err := p.readText(path)
	if err != nil {
		return "", err
	}
	if !slices.Contains(strings.Split(text, "\n"), nameLine) {
		return "", fmt.Errorf("%s lacks the line '%s' the MCP Registry looks for", path, nameLine)
	}
	return text, nil
}

// emptyOutput empties the output directory and makes folder in it, which is
// for the packages alone: the upload takes all that is there. It returns the
// folder's path. A directory that is not the output of a build is left as it
// is, whatever named it.
func (b build) emptyOutput(folder string) (string, error) {
	if info, err := os.Stat(b.out); err == nil && !info.IsDir() {
		return "", fmt.Errorf("%s is not a directory", b.out)
	}
	mine, err := isOutput(b.out, folder)
	if err != nil {
		return "", err
	}
	if !mine {
		return "", fmt.Errorf("%s has files that no build of these packages wrote: it is not emptied. Name another directory with --out, or empty it", b.out)
	}
	dir := filepath.Join(b.out, folder)
	if err = errors.Join(os.RemoveAll(b.out), os.MkdirAll(dir, 0o750)); err != nil {
		return "", fmt.Errorf("emptying the output directory: %w", err)
	}
	return dir, nil
}

// builtNames are the file names a build gives its packages, by the folder that
// has them.
var builtNames = map[string]string{
	wheelsDir:   wheelName + "-*.whl",
	nugetFolder: packageName + ".*.nupkg",
}

// onlyPackages says whether dir is a folder with nothing but packages of this
// project, by their names.
func onlyPackages(dir, folder string) bool {
	files, err := os.ReadDir(filepath.Join(dir, folder))
	return err == nil && !slices.ContainsFunc(files, func(f fs.DirEntry) bool {
		return !must(filepath.Match(builtNames[folder], f.Name()))
	})
}

// isOutput says whether dir is what a build leaves: nothing yet, the folder
// with packages alone when the build was stopped, or a manifest that lists the
// packages under the folder's name.
func isOutput(dir, folder string) (bool, error) {
	files, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return true, nil
	}
	if err != nil {
		return false, fmt.Errorf("reading the output directory: %w", err)
	}
	if len(files) == 0 || len(files) == 1 && onlyPackages(dir, folder) {
		return true, nil
	}
	// Without a manifest, or with one that is not JSON, it has neither key.
	data, _ := os.ReadFile(filepath.Clean(filepath.Join(dir, manifestName)))
	var manifest map[string]json.RawMessage
	_ = json.Unmarshal(data, &manifest)
	_, verified := manifest["verified"]
	_, listed := manifest[folder]
	return verified && listed, nil
}

// writePackage writes a wheel or a NuGet package.
func writePackage(path string, entries []entry) error {
	packed := make([]packedEntry, 0, len(entries))
	for _, e := range entries {
		packed = append(packed, pack(e))
	}
	var archive bytes.Buffer
	if err := writeArchive(&archive, packed); err != nil { // a name can be too long for an archive
		return fmt.Errorf("writing a package: %w", err)
	}
	if err := os.WriteFile(filepath.Clean(path), archive.Bytes(), 0o600); err != nil {
		return fmt.Errorf("writing a package: %w", err)
	}
	return nil
}

// writeManifest writes what a build says about itself, beside the folder of
// the packages and never in it.
func (b build) writeManifest(manifest any) error {
	data := must(json.MarshalIndent(manifest, "", "  "))
	if err := os.WriteFile(filepath.Join(b.out, manifestName), append(data, '\n'), 0o600); err != nil {
		return fmt.Errorf("writing the manifest: %w", err)
	}
	return nil
}
