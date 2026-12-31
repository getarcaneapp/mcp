// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

package main

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/jmrplens/arcane-mcp/v3/cmd/internal/releaseassets"
	"github.com/jmrplens/arcane-mcp/v3/internal/releasetargets"
)

// validation is one run of a validator. It gathers every problem, since what
// is uploaded next can never be replaced.
type validation struct {
	*call
	version  string // the version the packages say they are
	problems problems
	limits   limits
	// The system of the packages a smoke test installs.
	goos, goarch string
}

// limits are how long the programs of a smoke test may take.
type limits struct {
	program time.Duration // any program, from start to end
	answers time.Duration // the server, to answer both requests
	ending  time.Duration // the server, to end after its input does
	pipes   time.Duration // a program's output to end after the program does
}

// newValidation starts a validation of packages of this system.
func (c *call) newValidation(version string) *validation {
	return &validation{
		call: c, version: version, goos: runtime.GOOS, goarch: runtime.GOARCH,
		limits: limits{program: 10 * time.Minute, answers: 20 * time.Second, ending: 10 * time.Second, pipes: 3 * time.Second},
	}
}

// problemf notes something wrong.
func (v *validation) problemf(format string, args ...any) {
	v.problems = append(v.problems, fmt.Sprintf(format, args...))
}

// err is every problem, or nil without any.
func (v *validation) err() error {
	if len(v.problems) == 0 {
		return nil
	}
	return v.problems
}

// checkFolder holds a folder to exactly the files it should have: whatever
// else is in it would be uploaded too.
func (v *validation) checkFolder(dir string, want []string) {
	files, err := os.ReadDir(dir)
	if err != nil {
		v.problemf("the packages cannot be listed: %v", err)
		return
	}
	names := make([]string, 0, len(files))
	for _, f := range files {
		names = append(names, f.Name())
	}
	want = slices.Sorted(slices.Values(want))
	if !slices.Equal(names, want) {
		v.problemf("%s/ holds %q, expected exactly %q", filepath.Base(dir), names, want)
	}
}

// readArchive reads the entries of a wheel or a NuGet package by name, held
// to the names it should have, in that order, and to the modes and the time
// the build gives them. Only the one called executable may be run.
func (v *validation) readArchive(label string, data []byte, want []string, executable string) map[string][]byte {
	archive, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		v.problemf("%s: is not an archive: %v", label, err)
		return nil
	}
	names := make([]string, 0, len(archive.File))
	contents := map[string][]byte{}
	for _, f := range archive.File {
		names = append(names, f.Name)
		v.checkHeader(label, f, entry{name: f.Name, executable: f.Name == executable})
		content, readErr := readZipped(f)
		if readErr != nil {
			v.problemf("%s: %s cannot be read: %v", label, f.Name, readErr)
			continue
		}
		contents[f.Name] = content
	}
	if !slices.Equal(names, want) {
		v.problemf("%s: entries %q, expected %q", label, names, want)
	}
	return contents
}

// The system that made an entry, and the type of a regular file in its mode.
// An installer reads the execute bits only from such an entry.
const (
	madeOnUnix  = 3
	regularFile = 0o100000
)

// checkHeader holds the mode and the time of an entry to those of the build.
func (v *validation) checkHeader(label string, f *zip.File, want entry) {
	mode, wantMode := f.ExternalAttrs>>16, regularFile|uint32(want.mode())
	if f.CreatorVersion>>8 != madeOnUnix || mode != wantMode {
		v.problemf("%s: %s has mode %o of system %d, expected %o of %d", label, f.Name, mode, f.CreatorVersion>>8, wantMode, madeOnUnix)
	}
	if f.ModifiedDate != zipDate || f.ModifiedTime != zipTime {
		v.problemf("%s: %s has the date %#04x and time %#04x, expected %#04x and %#04x (1980-01-01)", label, f.Name, f.ModifiedDate, f.ModifiedTime, zipDate, zipTime)
	}
}

// readZipped reads one entry, whose checksum has to be right.
func readZipped(f *zip.File) ([]byte, error) {
	r, err := f.Open()
	if err != nil {
		return nil, fmt.Errorf("opening it: %w", err)
	}
	content, err := io.ReadAll(r)
	return content, errors.Join(err, r.Close())
}

// readPackage reads a package and returns its path without links. The path goes
// to twine, pip, uv or dotnet: a link must not lead them out of the
// directories the run may use.
func (v *validation) readPackage(name string) (path string, data []byte, err error) {
	if path, err = v.path(name); err != nil {
		return "", nil, err
	}
	data, err = readFile(path)
	return path, data, err
}

// checkAsBuilt is the last check of a package, for one in which the others
// found nothing. They say what is wrong, and this one sees what they pass
// over: want are the entries as a build writes them, and data has to be an
// archive as a build writes it.
func (v *validation) checkAsBuilt(label string, data []byte, contents map[string][]byte, want []entry) {
	for _, e := range want {
		if !bytes.Equal(contents[e.name], e.data) {
			v.problemf("%s: %s is not what a build writes", label, e.name)
		}
	}
	if err := checkForm(data, contents); err != nil {
		v.problemf("%s: %v", label, err)
	}
}

// checkPackedBinary holds the binary of a package to the digest the build
// noted, to the release's asset when binaries names their directory, and to
// its target.
func (v *validation) checkPackedBinary(label string, target releasetargets.Target, data []byte, noted, binaries string) {
	digest := releaseassets.Digest(data)
	if digest != noted {
		v.problemf("%s: the binary is sha256 %s, the build noted %s", label, digest, noted)
	}
	if binaries != "" {
		asset, err := readFile(filepath.Join(binaries, target.Asset))
		if err != nil {
			v.problemf("%s: %v", label, err)
		} else if !bytes.Equal(asset, data) {
			v.problemf("%s: the binary is not the release asset %s", label, target.Asset)
		}
	}
	v.checkBinary(label, target, data)
}

// checkBinary holds a binary to what its target promises: the system and the
// CPU, on Linux a static file, and on macOS the oldest version in the wheel's
// tag.
func (v *validation) checkBinary(label string, target releasetargets.Target, data []byte) {
	binary, err := releaseassets.Identify(data)
	if err != nil {
		v.problemf("%s: the binary %v", label, err)
		return
	}
	if binary.GOOS != target.GOOS || binary.GOARCH != target.GOARCH {
		v.problemf("%s: the binary is for %s/%s, the package for %s/%s", label, binary.GOOS, binary.GOARCH, target.GOOS, target.GOARCH)
		return
	}
	if binary.Dynamic != "" {
		v.problemf("%s: dynamically linked (%s), but the package is for glibc and for musl; only a static binary runs on both", label, binary.Dynamic)
	}
	if binary.MinimumMacOS != target.MinimumMacOS() {
		v.problemf("%s: the binary says %q is the oldest macOS it runs on, the tag %s says %q; update internal/releasetargets",
			label, binary.MinimumMacOS, target.WheelTag, target.MinimumMacOS())
	}
}

// checkSecondBuild builds the packages again and wants the same bytes. folder
// is the folder of the packages in the output directory out, and files their
// names.
func (v *validation) checkSecondBuild(out, folder string, files []string, again func(out string) error) {
	second, err := os.MkdirTemp("", "arcane-mcp-again-")
	if err == nil {
		defer func() { _ = os.RemoveAll(second) }()
		err = again(second)
	}
	if err != nil {
		v.problemf("a second build failed: %v", err)
		return
	}
	before := len(v.problems)
	for _, name := range files {
		a, errA := readFile(filepath.Join(out, folder, name))
		b, errB := readFile(filepath.Join(second, folder, name))
		if err = errors.Join(errA, errB); err != nil {
			v.problemf("%s: cannot be compared with a second build: %v", name, err)
		} else if !bytes.Equal(a, b) {
			v.problemf("%s: a second build from the same binaries differs", name)
		}
	}
	if len(v.problems) == before {
		v.printf("  a second build from the same binaries is byte-identical\n")
	}
}

// checkInstalled holds the command an installer left at path to the release
// binary: a link is followed, as NuGet leaves one. It says whether there is a
// command to run.
func (v *validation) checkInstalled(path, digest string) bool {
	name := filepath.Base(path)
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		v.problemf("no %s command was installed", name)
		return false
	}
	if !runnable(v.goos, info.Mode()) {
		v.problemf("the installed %s is not executable", name)
	}
	if digest == "" { // a launcher, which is not the binary
		return true
	}
	// What cannot be read has the digest of nothing.
	data, _ := readFile(path)
	if releaseassets.Digest(data) != digest {
		v.problemf("the installed %s is not the release binary", name)
	}
	return true
}

// runnable says whether the owner may run a file: Windows has no such bit.
func runnable(goos string, mode fs.FileMode) bool { return goos == "windows" || mode&0o100 != 0 }

// start prepares a program with env added to this process's environment. It
// is ended with ctx, and its output is not waited for longer than the limit
// when something it started keeps that open.
func (v *validation) start(ctx context.Context, argv, env []string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	cmd.Env = append(os.Environ(), env...)
	cmd.WaitDelay = v.limits.pipes
	return cmd
}

// output runs a program without input and returns what it printed. An error
// has the end of what it said on standard error. The program is judged by its
// own status: dotnet, for one, may leave a server behind that keeps the output
// open.
func (v *validation) output(ctx context.Context, argv, env []string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, v.limits.program)
	defer cancel()
	cmd := v.start(ctx, argv, env)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	if errors.Is(err, exec.ErrWaitDelay) { // only after the status 0
		err = nil
	}
	if ctx.Err() != nil {
		err = fmt.Errorf("still running after %s", v.limits.program)
	}
	if err != nil {
		err = fmt.Errorf("%w%s", err, said(stderr.Bytes()))
	}
	return stdout.String(), err
}

// said is the end of a program's standard error for a message, or "".
func said(stderr []byte) string {
	text := strings.TrimSpace(string(stderr[max(0, len(stderr)-800):]))
	if text == "" {
		return ""
	}
	return ": " + text
}

// checkVersion runs a command that has to print the version of the packages,
// as the release binary does. It says whether it did.
func (v *validation) checkVersion(ctx context.Context, label string, argv, env []string) bool {
	printed, err := v.output(ctx, argv, env)
	printed = strings.TrimSpace(printed)
	if err != nil {
		v.problemf("%s failed: %v", label, err)
		return false
	}
	if !strings.HasPrefix(printed, commandName+" "+v.version+" (") {
		v.problemf("%s printed %q", label, printed)
		return false
	}
	v.printf("  %s: %s\n", label, printed)
	return true
}
