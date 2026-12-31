// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

//go:build unix

package main

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

// A page the catalog no longer has that cannot be removed is named. Here
// another process removes it first, after the directory was listed: the page
// written before it is a named pipe, and its text is more than a pipe holds,
// so the write waits for this test's reader, which removes the page and only
// then reads.
func TestSyncDir_PageThatCannotBeRemoved(t *testing.T) {
	dir := t.TempDir()
	pipe, gone := filepath.Join(dir, "a.md"), filepath.Join(dir, "gone.md")
	if err := errors.Join(syscall.Mkfifo(pipe, 0o600), os.WriteFile(gone, nil, 0o600)); err != nil {
		t.Fatal(err)
	}
	text := bytes.Repeat([]byte("page\n"), 1<<20)
	read := make(chan error, 1)
	go func() {
		r, err := os.Open(pipe) // returns once syncDir opens the page to write it
		if err != nil {
			read <- err
			return
		}
		removed := os.Remove(gone)
		n, err := io.Copy(io.Discard, r)
		if n != int64(len(text)) {
			err = errors.Join(err, io.ErrUnexpectedEOF)
		}
		read <- errors.Join(removed, err, r.Close())
	}()
	_, err := syncDir(dir, map[string][]byte{"a.md": text}, false)
	if readErr := <-read; readErr != nil {
		t.Fatalf("read the page: %v", readErr)
	}
	if !errors.Is(err, os.ErrNotExist) || !strings.HasPrefix(err.Error(), "remove "+gone+": ") {
		t.Errorf("err = %v, want the removal's", err)
	}
}
