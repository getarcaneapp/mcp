// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

package main

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
)

// toolName is how every message this command prints names its source.
const toolName = "conditions_matrix"

// osExit is a seam over os.Exit, so a test can observe the exit code main
// passes on without ending the test process.
var osExit = os.Exit

func main() {
	osExit(realMain(context.Background(), os.Args[1:], os.Stdout, os.Stderr))
}

// errUsage is a command line that does not say what to do; what is wrong has
// been printed.
var errUsage = errors.New("usage")

// errIncomplete is a run that ended with something not measured, or held by
// the gate; what it is has been printed.
var errIncomplete = errors.New("incomplete")

// realMain runs one of the commands. It returns 2 for a usage error, 1 when
// something failed or was not measured, and 0 otherwise.
func realMain(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	commands := map[string]func(context.Context, []string, io.Writer, io.Writer) error{
		"plan": runPlan, "part": runPart, "merge": runMerge,
	}
	if len(args) == 0 || commands[args[0]] == nil {
		_, _ = fmt.Fprintf(stderr, "%s: name a command: plan, part or merge\n", toolName)
		return 2
	}
	err := commands[args[0]](ctx, args[1:], stdout, stderr)
	switch {
	case err == nil:
		return 0
	case errors.Is(err, errUsage):
		return 2
	case errors.Is(err, errIncomplete):
		return 1
	}
	_, _ = fmt.Fprintf(stderr, "%s %s: %v\n", toolName, args[0], err)
	return 1
}

// parse reads a command's flags; each one in required must have a value.
func parse(flags *flag.FlagSet, args []string, stderr io.Writer, required ...string) error {
	flags.SetOutput(stderr)
	if err := flags.Parse(args); err != nil {
		return errUsage
	}
	if flags.NArg() > 0 {
		_, _ = fmt.Fprintf(stderr, "%s: unexpected argument %q\n", flags.Name(), flags.Arg(0))
		return errUsage
	}
	for _, name := range required {
		if flags.Lookup(name).Value.String() == "" {
			_, _ = fmt.Fprintf(stderr, "%s: -%s is required\n", flags.Name(), name)
			return errUsage
		}
	}
	return nil
}

// runPlan writes the plan, and the matrix for the workflow.
func runPlan(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	flags := flag.NewFlagSet(toolName+" plan", flag.ContinueOnError)
	dir := flags.String("dir", ".", "the root of the repository")
	packages := flags.String("packages", "", "all, or the packages to measure (./internal/toolutil), separated by spaces")
	mutate := flags.Bool("mutants", false, "run mutants too")
	out := flags.String("out", "", "the file the plan is written to")
	githubOutput := flags.String("github-output", "", "a file to append matrix=<the parts, as a job's matrix> to")
	if err := parse(flags, args, stderr, "out"); err != nil {
		return err
	}
	p, err := planned(ctx, *dir, *packages, *mutate)
	if err != nil {
		return err
	}
	p.describe(stdout)
	err = writeJSON(*out, p)
	if err != nil || *githubOutput == "" {
		return err
	}
	return encode(p.matrix(), func(line []byte) error {
		return appendText(*githubOutput, "matrix="+string(line)+"\n")
	})
}

// runPart measures one part of a plan.
func runPart(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	flags := flag.NewFlagSet(toolName+" part", flag.ContinueOnError)
	dir := flags.String("dir", ".", "the root of the repository")
	planFile := flags.String("plan", "", "the plan")
	id := flags.String("id", "", "the part to measure")
	out := flags.String("out", "", "the directory for the raw reports and "+resultFile)
	if err := parse(flags, args, stderr, "plan", "id", "out"); err != nil {
		return err
	}
	p, err := readPlan(*planFile)
	if err != nil {
		return err
	}
	each, err := p.find(*id)
	if err != nil {
		return err
	}
	where, err := filepath.Abs(*out)
	if err != nil {
		return fmt.Errorf("find the output directory: %w", err)
	}
	madeErr := os.MkdirAll(where, 0o750)
	root, err := os.OpenRoot(where)
	if err = errors.Join(madeErr, err); err != nil {
		return fmt.Errorf("make the output directory: %w", err)
	}
	defer func() { _ = root.Close() }()
	m := measurer{run: runIn(*dir), out: root, path: where, jobs: cmp.Or(os.Getenv("MUTANT_WORKERS"), "2"), log: stdout}
	whole, err := m.measure(ctx, each)
	if err == nil && !whole {
		err = errIncomplete
	}
	return err
}

// runMerge joins the parts, and says what none of them measured.
func runMerge(_ context.Context, args []string, stdout, stderr io.Writer) error {
	flags := flag.NewFlagSet(toolName+" merge", flag.ContinueOnError)
	planFile := flags.String("plan", "", "the plan")
	parts := flags.String("parts", "", "the directory with every part's output")
	out := flags.String("out", "", "the file the merged report is written to")
	summary := flags.String("summary", "", "a file to append the table to, instead of printing it")
	gate := flags.String("gate", "none", "all fails when a condition was not evaluated both ways")
	commit := flags.String("commit", "", "the commit measured, for the report")
	if err := parse(flags, args, stderr, "plan", "parts", "out"); err != nil {
		return err
	}
	if *gate != "none" && *gate != "all" {
		_, _ = fmt.Fprintf(stderr, "%s: -gate %q is neither none nor all\n", flags.Name(), *gate)
		return errUsage
	}
	p, err := readPlan(*planFile)
	if err != nil {
		return err
	}
	results, err := readParts(*parts)
	if err != nil {
		return err
	}
	r := merge(p, results)
	r.Commit = *commit
	table := r.markdown(p.Mutants)
	err = writeJSON(*out, r)
	switch {
	case err != nil:
	case *summary == "":
		_, _ = io.WriteString(stdout, table)
	default:
		err = appendText(*summary, table)
	}
	verdict := r.conclude(*gate == "all", stdout)
	if err != nil {
		return err
	}
	return verdict
}

// conclude prints an error for the job for each thing not measured and, with
// the gate, for conditions not evaluated both ways, and is an error if there
// was one.
func (r report) conclude(gated bool, stdout io.Writer) error {
	for _, f := range r.Failed {
		_, _ = fmt.Fprintf(stdout, "::error title=%s was not measured::the %s of part %s: %s\n", f.Package, f.What, f.Part, oneLine(f.Reason))
	}
	held := gated && r.missing() > 0
	if held {
		_, _ = fmt.Fprintf(stdout, "::error title=Condition gate::%d conditions were not evaluated both ways\n", r.missing())
	}
	if held || len(r.Failed) > 0 {
		return errIncomplete
	}
	return nil
}

// encode passes a value to write as one line of JSON.
func encode(value any, write func(line []byte) error) error {
	line, err := json.Marshal(value)
	if err != nil {
		return fmt.Errorf("encode: %w", err)
	}
	if err = write(line); err != nil {
		return fmt.Errorf("write: %w", err)
	}
	return nil
}

// indented is a line of encode's as a file for people holds it.
func indented(line []byte) []byte {
	var b bytes.Buffer
	_ = json.Indent(&b, line, "", "  ") // it fails only on what is not JSON
	_ = b.WriteByte('\n')
	return b.Bytes()
}

// writeJSON writes a value to a file.
func writeJSON(name string, value any) error {
	return encode(value, func(line []byte) error { return os.WriteFile(name, indented(line), 0o600) })
}

// appendText adds text to a file, as GitHub Actions wants of its own.
func appendText(name, text string) error {
	f, err := os.OpenFile(filepath.Clean(name), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return fmt.Errorf("append: %w", err)
	}
	_, err = f.WriteString(text)
	if err = errors.Join(err, f.Close()); err != nil {
		return fmt.Errorf("append: %w", err)
	}
	return nil
}

// sortedKeys is a map's keys, in order.
func sortedKeys[V any](m map[string]V) []string {
	return slices.Sorted(maps.Keys(m))
}
