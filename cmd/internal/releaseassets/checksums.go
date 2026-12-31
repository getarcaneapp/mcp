// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

package releaseassets

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// Checksums is what a list of SHA-256 digests says: checksums.txt, or the
// digests one job hands to another in the same form.
type Checksums struct {
	// Names are the files, in the order of the list.
	Names []string
	// Digests are their SHA-256 digests in lowercase hex, by name.
	Digests map[string]string
}

// Digest is the SHA-256 of data in lowercase hex, as sha256sum writes it.
func Digest(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// IsDigest says whether s is a SHA-256 in lowercase hex.
func IsDigest(s string) bool {
	return len(s) == 2*sha256.Size && strings.Trim(s, "0123456789abcdef") == ""
}

// fileName matches the names a release gives its files.
var fileName = regexp.MustCompile(`^[A-Za-z0-9._+-]+$`)

// IsFileName says whether name is one segment of a path or a URL, made of the
// characters the release's files have. A name from a list goes into both, so
// it must not lead to another directory or another address.
func IsFileName(name string) bool {
	return fileName.MatchString(name) && name != "." && name != ".."
}

// ReadChecksums reads the list at path, as [ParseChecksums] does.
func ReadChecksums(path string) (Checksums, error) {
	data, err := os.ReadFile(filepath.Clean(path))
	if err != nil {
		return Checksums{}, fmt.Errorf("reading the digests: %w", err)
	}
	sums, err := ParseChecksums(data)
	if err != nil {
		return Checksums{}, fmt.Errorf("%s:%w", path, err)
	}
	return sums, nil
}

// ParseChecksums reads a list as GoReleaser and sha256sum write one: on each
// line a digest, two spaces and a file name ([IsFileName]). A line that is
// anything else is refused by its number, and so is a name listed twice: both
// leave a doubt about what a file is compared with. An empty list is refused
// for its first line.
func ParseChecksums(data []byte) (Checksums, error) {
	sums := Checksums{Digests: map[string]string{}}
	for i, line := range strings.Split(strings.TrimSuffix(string(data), "\n"), "\n") {
		digest, name, found := strings.Cut(line, "  ")
		if !found || !IsDigest(digest) || !IsFileName(name) {
			return Checksums{}, fmt.Errorf("%d: %q is not a SHA-256, two spaces and a file name", i+1, line)
		}
		if _, listed := sums.Digests[name]; listed {
			return Checksums{}, fmt.Errorf("%d: %s is listed twice", i+1, name)
		}
		sums.Digests[name] = digest
		sums.Names = append(sums.Names, name)
	}
	return sums, nil
}
