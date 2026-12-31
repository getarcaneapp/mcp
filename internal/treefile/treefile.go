// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

// Package treefile reads and writes the files of a directory tree for the
// repository's own commands: the sources, documents and records they check
// or generate, each named by its path below the root the command was given.
//
// Both functions go through os.Root, so a name that climbs out of the tree,
// or a symbolic link in it that points outside, is an error and not another
// file.
package treefile

import (
	"fmt"
	"os"
)

// newFileMode is the mode of a file Write creates. Git records only the
// execute bit, so a checkout gives a committed file the mode of the others
// whatever it was written with, and nothing else reads it before that.
const newFileMode = 0o600

// Read returns the content of the file name below dir. An error for a
// missing directory or file matches fs.ErrNotExist.
func Read(dir, name string) ([]byte, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, fmt.Errorf("the directory of %s: %w", name, err)
	}
	defer func() { _ = root.Close() }()
	data, err := root.ReadFile(name)
	if err != nil {
		return nil, fmt.Errorf("in %s: %w", dir, err)
	}
	return data, nil
}

// Write replaces the content of the file name below dir. A file that exists
// keeps its mode, and a new one is its owner's alone. The directories must
// exist.
func Write(dir, name string, data []byte) error {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return fmt.Errorf("the directory of %s: %w", name, err)
	}
	defer func() { _ = root.Close() }()
	if err = root.WriteFile(name, data, newFileMode); err != nil {
		return fmt.Errorf("in %s: %w", dir, err)
	}
	return nil
}
