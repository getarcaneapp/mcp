// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

// Package standin lets a test binary play the programs that the code under
// test starts: python, dotnet, uv or the server itself. A shell script cannot
// do it on Windows, which does not start one as a program.
//
// The stand-in is a copy of the test binary under the program's name. TestMain
// calls [Main] first with the parts the package has, and the copy plays the
// one it is named after instead of running the tests. A part that has to
// behave in several ways reads which one from an environment variable the test
// sets.
//
// The idea is that of the package of the same name in
// jmrplens/gitlab-mcp-server. Only tests import it.
package standin

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Part plays a program: it gets the arguments the program was started with
// and returns its exit status.
type Part func(args []string) int

// The process around the stand-in, for the tests of this package.
var (
	executable = os.Executable
	exit       = os.Exit
)

// Main plays the part this process is named after and exits with its status.
// It returns when there is none, as in the test binary itself.
func Main(parts map[string]Part) {
	self, _ := executable() // no path names no part
	if play, found := parts[strings.TrimSuffix(filepath.Base(self), ".exe")]; found {
		exit(play(os.Args[1:]))
	}
}

// File is the file name of a program on the system goos: Windows starts one
// by its .exe.
func File(goos, name string) string {
	if goos == "windows" {
		return name + ".exe"
	}
	return name
}

// Write copies the running test binary, with its mode, to path, whose
// directory it makes, and returns path. The caller names it with [File].
func Write(tb testing.TB, path string) string {
	tb.Helper()
	data := Binary(tb)
	self, _ := executable() // Binary has just read it
	info, err := os.Stat(self)
	if err != nil {
		tb.Fatal(err)
	}
	if err = errors.Join(
		os.MkdirAll(filepath.Dir(path), 0o750),
		os.WriteFile(path, data, 0o600),
		os.Chmod(path, info.Mode()),
	); err != nil {
		tb.Fatal(err)
	}
	return path
}

// Binary is the content of a stand-in: the running test binary.
func Binary(tb testing.TB) []byte {
	tb.Helper()
	self, unnamed := executable()
	data, err := os.ReadFile(filepath.Clean(self))
	if err != nil {
		tb.Fatal(errors.Join(unnamed, err))
	}
	return data
}
