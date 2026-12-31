// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

package main

import (
	"cmp"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
)

// toolName opens every message on standard error.
const toolName = "release_packages"

// subcommand is one of the things the command does.
type subcommand struct {
	name  string
	usage string // its arguments
	run   func(ctx context.Context, c *call, args []string) error
}

// subcommands are all of them, in the order a release runs them.
var subcommands = []subcommand{
	{"build-pypi", "--binaries DIR --version X.Y.Z [--out DIR] [--allow-unverified]", runBuildPyPI},
	{"validate-pypi", "DIR [--version X.Y.Z] [--binaries DIR] [--smoke]", runValidatePyPI},
	{"build-nuget", "--binaries DIR --version X.Y.Z [--commit SHA] [--out DIR] [--allow-unverified]", runBuildNuGet},
	{"validate-nuget", "DIR [--version X.Y.Z] [--binaries DIR] [--smoke] [--dotnet PATH]", runValidateNuGet},
	{"verify-published", "X.Y.Z CHECKSUMS [options]", runVerifyPublished},
}

// call is one run of a subcommand.
type call struct {
	places
	stdout, stderr io.Writer
}

// printf prints to standard output. Nothing useful can be done when that
// fails.
func (c *call) printf(format string, args ...any) { _, _ = fmt.Fprintf(c.stdout, format, args...) }

// usageError is a command line the run cannot use. The exit status is 2.
type usageError struct{ error }

// problems is everything a check found wrong. A validator names all of it
// before the one step that cannot be undone, and does not stop at the first.
type problems []string

// Error joins the problems.
func (p problems) Error() string { return strings.Join(p, "\n") }

// osExit is [os.Exit], for a test to see the status main ends with.
var osExit = os.Exit

func main() {
	osExit(run(context.Background(), os.Args[1:], os.Stdout, os.Stderr))
}

// run finds the directories of this process and runs the command line.
func run(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	working, lost := os.Getwd()
	found, err := findPlaces(working, os.TempDir(), os.Getenv("RUNNER_TEMP"))
	if err = cmp.Or(lost, err); err != nil {
		_, _ = fmt.Fprintf(stderr, "%s: %v\n", toolName, err)
		return 1
	}
	return dispatch(ctx, &call{places: found, stdout: stdout, stderr: stderr}, args)
}

// dispatch runs the subcommand args names and returns the exit status: 0, 1
// when it failed or found a problem, and 2 for a command line it cannot use.
func dispatch(ctx context.Context, c *call, args []string) int {
	if len(args) == 0 {
		_, _ = fmt.Fprint(c.stderr, usage())
		return 2
	}
	if args[0] == "-h" || args[0] == "--help" {
		c.printf("%s", usage())
		return 0
	}
	for _, sub := range subcommands {
		if sub.name == args[0] {
			return c.report(sub, sub.run(ctx, c, args[1:]))
		}
	}
	_, _ = fmt.Fprintf(c.stderr, "%s: no subcommand %q\n%s", toolName, args[0], usage())
	return 2
}

// usage lists the subcommands.
func usage() string {
	var out strings.Builder
	out.WriteString("usage:\n")
	for _, sub := range subcommands {
		fmt.Fprintf(&out, "  %s %s %s\n", toolName, sub.name, sub.usage)
	}
	return out.String()
}

// report writes how a subcommand ended and returns its exit status. A problem
// is one line, under the name of the subcommand.
func (c *call) report(sub subcommand, err error) int {
	if err == nil {
		return 0
	}
	if help, asked := errors.AsType[helpError](err); asked {
		c.printf("usage: %s %s %s\n%s", toolName, sub.name, sub.usage, help.flags)
		return 0
	}
	list, several := errors.AsType[problems](err)
	if !several {
		list = problems{err.Error()}
	}
	for _, problem := range list {
		_, _ = fmt.Fprintf(c.stderr, "%s %s: %s\n", toolName, sub.name, problem)
	}
	if _, misused := errors.AsType[usageError](err); misused {
		return 2
	}
	return 1
}

// helpError is the end of a run with -h, with the flags it has to print.
type helpError struct{ flags string }

// Error is not shown: report prints the usage.
func (helpError) Error() string { return "help was asked for" }

// newFlags is an empty set of flags for parse.
func newFlags() *flag.FlagSet {
	set := flag.NewFlagSet("", flag.ContinueOnError)
	set.SetOutput(io.Discard) // report prints the errors
	set.Usage = func() {}
	return set
}

// endOfFlags says whether the arguments set has just read end in the -- after
// which nothing is a flag. When -- is the value of a flag instead, that flag
// lacks one in what comes before it, and all of it is read again: the attempt
// may have set a flag given twice back to its first value.
func endOfFlags(set *flag.FlagSet, read []string) bool {
	last := len(read) - 1
	if last < 0 || read[last] != "--" {
		return false
	}
	if set.Parse(read[:last]) == nil {
		return true
	}
	_ = set.Parse(read) // it has just been read without an error
	return false
}

// parse reads the flags and want positional arguments of a subcommand, in any
// order, as the workflows give them. After -- everything is positional.
func parse(set *flag.FlagSet, args []string, want int) ([]string, error) {
	var positional []string
	for len(args) > 0 {
		if err := set.Parse(args); errors.Is(err, flag.ErrHelp) {
			var flags strings.Builder
			set.SetOutput(&flags)
			set.PrintDefaults()
			return nil, helpError{flags.String()}
		} else if err != nil {
			return nil, usageError{err}
		}
		rest := set.Args()
		read := args[:len(args)-len(rest)]
		if endOfFlags(set, read) {
			positional = append(positional, rest...)
			break
		}
		args = rest
		if len(args) > 0 {
			positional, args = append(positional, args[0]), args[1:]
		}
	}
	if len(positional) != want {
		return nil, usageError{fmt.Errorf("%d arguments that are not options, want %d: %q", len(positional), want, positional)}
	}
	return positional, nil
}
