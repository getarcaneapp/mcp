// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// newTestCall is a call in a checkout made for the test, and its output.
func newTestCall(t *testing.T) (c *call, stdout, stderr *bytes.Buffer) {
	t.Helper()
	root := t.TempDir()
	writeTestFile(t, filepath.Join(root, "go.mod"), []byte(moduleLine+"v3\n"))
	found, err := findPlaces(root, root, "")
	if err != nil {
		t.Fatal(err)
	}
	stdout, stderr = &bytes.Buffer{}, &bytes.Buffer{}
	return &call{places: found, stdout: stdout, stderr: stderr}, stdout, stderr
}

func TestMain_Status_FromTheCommandLine(t *testing.T) {
	realExit, realArgs := osExit, os.Args
	t.Cleanup(func() { osExit, os.Args = realExit, realArgs })
	status := -1
	osExit = func(code int) { status = code }
	os.Args = []string{toolName, "-h"}
	main()
	if status != 0 {
		t.Errorf("exited %d", status)
	}
}

func TestRun_DirectoryItCannotUse_Refused(t *testing.T) {
	t.Setenv("RUNNER_TEMP", "a\x01b")
	var stdout, stderr bytes.Buffer
	if status := run(t.Context(), []string{"-h"}, &stdout, &stderr); status != 1 || !strings.HasSuffix(stderr.String(), "has a control character\n") {
		t.Errorf("exited %d with %q", status, &stderr)
	}
}

func TestDispatch_CommandLine_StatusAndMessage(t *testing.T) {
	registered := subcommands
	t.Cleanup(func() { subcommands = registered })
	var got []string
	end := func(err error) func(context.Context, *call, []string) error {
		return func(_ context.Context, _ *call, args []string) error { got = args; return err }
	}
	subcommands = []subcommand{
		{"good", "DIR", end(nil)},
		{"bad", "", end(errors.New("broken"))},
		{"worse", "", end(problems{"one", "two"})},
		{"misused", "", end(usageError{errors.New("no such flag")})},
		{"helpful", "DIR", end(helpError{"  -x\tthe flag\n"})},
	}
	const usage = "usage:\n  release_packages good DIR\n  release_packages bad \n  release_packages worse \n  release_packages misused \n  release_packages helpful DIR\n"
	for _, c := range []struct {
		args           []string
		status         int
		stdout, stderr string
	}{
		{nil, 2, "", usage},
		{[]string{"-h"}, 0, usage, ""},
		{[]string{"--help"}, 0, usage, ""},
		{[]string{"other"}, 2, "", "release_packages: no subcommand \"other\"\n" + usage},
		{[]string{"good", "a", "-b"}, 0, "", ""},
		{[]string{"bad"}, 1, "", "release_packages bad: broken\n"},
		{[]string{"worse"}, 1, "", "release_packages worse: one\nrelease_packages worse: two\n"},
		{[]string{"misused"}, 2, "", "release_packages misused: no such flag\n"},
		{[]string{"helpful"}, 0, "usage: release_packages helpful DIR\n  -x\tthe flag\n", ""},
	} {
		cl, stdout, stderr := newTestCall(t)
		got = nil
		if status := dispatch(t.Context(), cl, c.args); status != c.status || stdout.String() != c.stdout || stderr.String() != c.stderr {
			t.Errorf("%q: exited %d with %q and %q, want %d with %q and %q", c.args, status, stdout, stderr, c.status, c.stdout, c.stderr)
		}
		if len(c.args) > 1 && !slices.Equal(got, c.args[1:]) {
			t.Errorf("%q: the subcommand got %q", c.args, got)
		}
	}
}

func TestSubcommands_All_InTheUsage(t *testing.T) {
	var names []string
	for _, sub := range subcommands {
		names = append(names, sub.name)
	}
	if want := []string{"build-pypi", "validate-pypi", "build-nuget", "validate-nuget", "verify-published"}; !slices.Equal(names, want) {
		t.Errorf("subcommands %q, want %q", names, want)
	}
	if err := (problems{"a", "b"}).Error(); err != "a\nb" {
		t.Errorf("problems read %q", err)
	}
	if err := (helpError{}).Error(); err != "help was asked for" {
		t.Errorf("help reads %q", err)
	}
}

func TestParse_FlagsAndArguments_InAnyOrder(t *testing.T) {
	for _, c := range []struct {
		args       string
		positional string
		x          string
		on         bool
		err        string
	}{
		{args: "", positional: ""},
		{args: "a -x 1 b --on", positional: "a b", x: "1", on: true},
		{args: "-x 1 a b", positional: "a b", x: "1"},
		{args: "a b --x=1", positional: "a b", x: "1"},
		{args: "a -- -x -on", positional: "a -x -on"},
		{args: "-on -- a -x", positional: "a -x", on: true},
		{args: "a - b", positional: "a - b"},
		// The value of a flag may be --, and then more flags may follow.
		{args: "-x -- a -on", positional: "a", x: "--", on: true},
		{args: "-x=-- a -on", positional: "a", x: "--", on: true},
		{args: "-x first -x -- a -on", positional: "a", x: "--", on: true},
		{args: "a -x -- b -- -on", positional: "a b -on", x: "--"},
		{args: "-x -x -- a -on", positional: "a -on", x: "-x"},
		{args: "a", err: `1 arguments that are not options, want 2: ["a"]`},
		{args: "a b c", err: `3 arguments that are not options, want 2: ["a" "b" "c"]`},
		{args: "a b -y", err: "flag provided but not defined: -y"},
		{args: "a b -x", err: "flag needs an argument: -x"},
	} {
		set := newFlags()
		x, on := set.String("x", "", "a value"), set.Bool("on", false, "a switch")
		want := strings.Fields(c.positional)
		number := len(want)
		if c.err != "" {
			number = 2
		}
		got, err := parse(set, strings.Fields(c.args), number)
		if c.err != "" {
			if _, misused := errors.AsType[usageError](err); !misused || err.Error() != c.err {
				t.Errorf("%q: %v, want the usage error %s", c.args, err, c.err)
			}
			continue
		}
		if err != nil || !slices.Equal(got, want) || *x != c.x || *on != c.on {
			t.Errorf("%q: %q, x %q, on %t, %v", c.args, got, *x, *on, err)
		}
	}
	set := newFlags()
	set.String("x", "", "a value")
	_, err := parse(set, []string{"a", "-h"}, 1)
	if help, asked := errors.AsType[helpError](err); !asked || !strings.Contains(help.flags, "-x string\n") || !strings.Contains(help.flags, "a value") {
		t.Errorf("-h: %v", err)
	}
}

func TestNewFlags_Usage_IsSilent(t *testing.T) {
	set := newFlags()
	set.Usage() // report prints the usage, once
	if err := set.Parse([]string{"-x"}); err == nil {
		t.Error("an unknown flag was taken")
	}
}

// TestImports_StandardLibraryAndThisModuleAlone: what this command writes is
// uploaded to be installed by others, so nothing else takes part in it.
func TestImports_StandardLibraryAndThisModuleAlone(t *testing.T) {
	const module = "github.com/jmrplens/arcane-mcp/v3/"
	out, err := exec.CommandContext(t.Context(), "go", "list", "-deps",
		"-f", "{{if not .Standard}}{{.ImportPath}}{{end}}", ".").Output()
	if err != nil {
		t.Fatal(err)
	}
	packages := strings.Fields(string(out))
	for _, path := range packages {
		if !strings.HasPrefix(path, module) {
			t.Errorf("it imports %s", path)
		}
	}
	if !slices.Contains(packages, module+"cmd/internal/releaseassets") {
		t.Errorf("packages %q", packages)
	}
}
