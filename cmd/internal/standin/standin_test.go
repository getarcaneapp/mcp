// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

package standin

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// started marks a process a test started, which has to be a stand-in: one
// that ran the tests instead would start others without end.
const started = "STANDIN_TEST_STARTED"

func TestMain(m *testing.M) {
	Main(map[string]Part{"tool": func(args []string) int {
		fmt.Printf("%q", args)
		return 3
	}})
	if os.Getenv(started) != "" {
		fmt.Println("no part")
		os.Exit(125)
	}
	os.Exit(m.Run())
}

// run starts the program at path and returns what it printed and its status.
func run(t *testing.T, path string, args ...string) (out string, status int) {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), path, args...)
	cmd.Env = append(os.Environ(), started+"=1")
	printed, err := cmd.Output()
	if exited, ok := errors.AsType[*exec.ExitError](err); ok {
		return string(printed), exited.ExitCode()
	}
	if err != nil {
		t.Fatal(err)
	}
	return string(printed), 0
}

func TestWrite_Copy_PlaysThePartItIsNamedAfter(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "made", "for it")
	tool := filepath.Join(dir, File(runtime.GOOS, "tool"))
	if got := Write(t, tool); got != tool {
		t.Errorf("Write gave %q, want %q", got, tool)
	}
	if out, status := run(t, tool, "a b", "-c"); out != `["a b" "-c"]` || status != 3 {
		t.Errorf("tool printed %q and exited %d", out, status)
	}
	other := Write(t, filepath.Join(dir, File(runtime.GOOS, "other")))
	if out, status := run(t, other); strings.TrimSpace(out) != "no part" || status != 125 {
		t.Errorf("a name without a part printed %q and exited %d", out, status)
	}
	if data, err := os.ReadFile(tool); err != nil || !bytes.Equal(data, Binary(t)) {
		t.Errorf("the stand-in is not the test binary (%v)", err)
	}
}

func TestMain_Name_DecidesThePart(t *testing.T) {
	realExecutable, realExit := executable, exit
	t.Cleanup(func() { executable, exit = realExecutable, realExit })
	for path, want := range map[string]int{
		filepath.Join("x", "tool"): 7, filepath.Join("x", "tool.exe"): 7, filepath.Join("tool", "x"): -1, "": -1,
	} {
		status := -1
		executable, exit = func() (string, error) { return path, nil }, func(code int) { status = code }
		Main(map[string]Part{"tool": func([]string) int { return 7 }})
		if status != want {
			t.Errorf("%q: exited %d, want %d", path, status, want)
		}
	}
}

func TestFile_Name_ExeOnWindowsOnly(t *testing.T) {
	for goos, want := range map[string]string{"linux": "uv", "darwin": "uv", "windows": "uv.exe"} {
		if got := File(goos, "uv"); got != want {
			t.Errorf("%s: %q, want %q", goos, got, want)
		}
	}
}

// failed is a testing.TB that keeps what Fatal was given.
type failed struct {
	testing.TB
	said string
}

func (*failed) Helper() {}

func (f *failed) Fatal(args ...any) {
	f.said = fmt.Sprint(args...)
	runtime.Goexit()
}

// fatal is what call gives to Fatal, or "" when it returns.
func fatal(call func(tb testing.TB)) string {
	tb := &failed{}
	done := make(chan struct{})
	go func() {
		defer close(done)
		call(tb)
	}()
	<-done
	return tb.said
}

func TestWrite_NotWritten_EndsTheTest(t *testing.T) {
	file := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if said := fatal(func(tb testing.TB) { tb.Helper(); Write(tb, filepath.Join(file, "tool")) }); !strings.Contains(said, file) {
		t.Errorf("below a file: %q", said)
	}
	realExecutable := executable
	t.Cleanup(func() { executable = realExecutable })
	executable = func() (string, error) { return "", errors.New("no name") }
	if said := fatal(func(tb testing.TB) { tb.Helper(); Binary(tb) }); !strings.Contains(said, "no name") {
		t.Errorf("no name: %q", said)
	}
	// The binary goes between the reading of its content and of its mode.
	names := []string{file, file + "-gone"}
	executable = func() (string, error) {
		name := names[0]
		names = names[1:]
		return name, nil
	}
	if said := fatal(func(tb testing.TB) { tb.Helper(); Write(tb, file+"-copy") }); !strings.Contains(said, "file-gone") {
		t.Errorf("no mode: %q", said)
	}
}
