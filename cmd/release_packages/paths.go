// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

package main

import (
	"cmp"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
)

// places are the directories a run may use. The command reads, writes and
// empties the paths it is given, so a wrong one (a typing error, an unset
// variable) must not take it to the rest of the machine. scripts/script_args.py
// has the same rule for the Python scripts.
type places struct {
	checkout  string // of this repository, or "" outside one
	working   string
	temporary string
	runner    string // RUNNER_TEMP, or the temporary directory without it
}

// moduleLine is how go.mod of this repository begins, up to the major version.
const moduleLine = "module github.com/jmrplens/arcane-mcp/"

// findPlaces resolves the directories. The checkout is the nearest directory
// above working, itself included, that holds this module's go.mod.
func findPlaces(working, temporary, runner string) (places, error) {
	if runner == "" {
		runner = temporary
	}
	var found places
	for _, dir := range []struct {
		to   *string
		path string
	}{{&found.working, working}, {&found.temporary, temporary}, {&found.runner, runner}} {
		path, err := resolve(against(working, dir.path))
		if err != nil {
			return places{}, err
		}
		*dir.to = path
	}
	for dir := found.working; ; dir = filepath.Dir(dir) {
		mod, err := os.ReadFile(filepath.Clean(filepath.Join(dir, "go.mod")))
		if err == nil && strings.HasPrefix(string(mod), moduleLine) {
			found.checkout = dir
			return found, nil
		}
		if dir == filepath.Dir(dir) {
			return found, nil
		}
	}
}

// against makes path absolute, from the directory working. It says what the
// system would take path for.
func against(working, path string) string {
	return forSystem(runtime.GOOS, anchored(working, filepath.VolumeName(working), path, filepath.VolumeName(path)))
}

// anchored is path from the directory working. Both come with the volume they
// begin with: a drive or a share of Windows, and "" on every other system.
//
// On Windows \x is on the drive of the working directory, and C:x is in the
// working directory of drive C, which is working when that is on C. Of
// another drive only the system knows the directory: such a path is returned
// as it is, and resolve refuses it.
func anchored(working, drive, path, volume string) string {
	separator := string(filepath.Separator)
	rest := filepath.FromSlash(path[len(volume):])
	switch {
	case strings.HasPrefix(volume, separator): // a share, which has no working directory
		return path
	case strings.HasPrefix(rest, separator):
		return cmp.Or(volume, drive) + rest
	case volume == "" || strings.EqualFold(volume, drive):
		return working + separator + rest
	}
	return path
}

// forSystem takes ".." out of a path where the system does, before it follows
// a link. That is Windows. The others go up from where a link leads, so there
// the path stays as it is.
func forSystem(goos, path string) string {
	if goos == "windows" {
		return filepath.Clean(path)
	}
	return path
}

// repository is a path of the repository, from its root and with slashes.
func (p places) repository(path string) string {
	return filepath.Join(p.checkout, filepath.FromSlash(path))
}

// inCheckout refuses to go on outside a checkout of the repository, which the
// builds and the validators read.
func (p places) inCheckout() error {
	if p.checkout == "" {
		return usageError{fmt.Errorf("%s is not in a checkout of arcane-mcp: run it from one", p.working)}
	}
	return nil
}

// path is a path of the command line, made absolute and with its links
// resolved, or an error when it is not in one of the places. A relative path
// is relative to the working directory. Use what it returns and not the
// argument, whose links can change.
func (p places) path(arg string) (string, error) {
	if arg == "" {
		return "", usageError{errors.New("a path is empty")}
	}
	resolved, err := resolve(against(p.working, arg))
	if err != nil {
		return "", usageError{err}
	}
	var allowed []string
	for _, dir := range []string{p.checkout, p.working, p.temporary, p.runner} {
		if dir == "" || slices.Contains(allowed, dir) {
			continue
		}
		if within(resolved, dir) {
			return resolved, nil
		}
		allowed = append(allowed, dir)
	}
	return "", usageError{fmt.Errorf("%q is outside the directories it may use: %s. Copy what it names into one of them",
		arg, strings.Join(allowed, ", "))}
}

// optionalPath is path for an option that may be left out or empty.
func (p places) optionalPath(arg string) (string, error) {
	if arg == "" {
		return "", nil
	}
	return p.path(arg)
}

// within says whether path is dir or below it. Both are resolved.
func within(path, dir string) bool {
	separator := string(filepath.Separator)
	// The root of a file system ends in a separator already.
	return path == dir || strings.HasPrefix(path, strings.TrimSuffix(dir, separator)+separator)
}

// controlCharacter is what a path must not have: it could not be shown on one
// line.
var controlCharacter = regexp.MustCompile(`[\x00-\x1f\x7f]`)

// How resolve reads the file system, for its tests.
var (
	followLinks = filepath.EvalSymlinks
	lstat       = os.Lstat
)

// resolve follows the links of an absolute path. The end of the path may not
// exist yet: the output directory of a first run does not. A link that leads
// nowhere is refused, since what is written through it would be made where the
// link points.
func resolve(path string) (string, error) {
	if controlCharacter.MatchString(path) {
		return "", fmt.Errorf("%q has a control character", path)
	}
	if !filepath.IsAbs(path) {
		return "", fmt.Errorf("%s is relative to the working directory of another drive: name it from the root of that drive", path)
	}
	resolved, err := followLinks(path)
	if err == nil && controlCharacter.MatchString(resolved) {
		return "", fmt.Errorf("%s leads to %q, which has a control character", path, resolved)
	}
	if err == nil {
		return resolved, nil
	}
	if !errors.Is(err, fs.ErrNotExist) {
		return "", fmt.Errorf("following the links of %s: %w", path, err)
	}
	// Without the separators at its end, which would follow the link.
	above, last := filepath.Split(strings.TrimRight(path, string(filepath.Separator)))
	if last == "" { // a drive Windows does not have
		return "", fmt.Errorf("%s does not exist", path)
	}
	if _, err = lstat(above + last); err == nil { // filepath.Join would take out ".."
		return "", fmt.Errorf("%s is a link that leads nowhere", path)
	}
	parent, err := resolve(above)
	if err != nil {
		return "", err
	}
	return filepath.Join(parent, last), nil // the parent has no link: ".." is right
}
