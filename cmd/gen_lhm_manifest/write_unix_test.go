// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

//go:build unix

package main

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

// A manifest that can be read but not written back is named, and nothing is
// said to be written. The manifest here is a named pipe that gives its
// content once and is a directory by the time the reader has it: a file
// without write permission would not fail for root.
func TestCLI_ManifestThatCannotBeWritten_ExitsOne(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, manifestFile)
	if err := syscall.Mkfifo(path, 0o600); err != nil {
		t.Fatal(err)
	}
	served := make(chan error, 1)
	content := committed(t)
	go func() {
		pipe, err := os.OpenFile(path, os.O_WRONLY, 0) // returns once cli reads the manifest
		if err != nil {
			served <- err
			return
		}
		swapped := errors.Join(os.Remove(path), os.Mkdir(path, 0o700))
		_, err = pipe.Write(content)
		served <- errors.Join(swapped, err, pipe.Close())
	}()
	var stdout, stderr bytes.Buffer
	code := cli([]string{"-root", root}, &stdout, &stderr)
	if err := <-served; err != nil {
		t.Fatalf("serve the manifest: %v", err)
	}
	if code != 1 || !strings.HasPrefix(stderr.String(), "gen_lhm_manifest: write "+manifestFile+": ") || stdout.Len() != 0 {
		t.Errorf("exit %d, stdout %q, stderr %q", code, stdout.String(), stderr.String())
	}
}
