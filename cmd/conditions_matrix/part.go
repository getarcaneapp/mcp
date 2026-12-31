// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
)

// resultFile is the name of a part's result in its output directory.
const resultFile = "part.json"

// noVerdictExit is how scripts/coverage-mutants.sh ends when gremlins ran and
// the tests judged none of its mutants.
const noVerdictExit = 19

// result is what a part found out about one of its units. A figure that is
// missing was not measured, and Errors says why.
type result struct {
	Package    string      `json:"package"`
	Conditions *conditions `json:"conditions,omitempty"`
	Mutants    *mutants    `json:"mutants,omitempty"`
	Errors     []string    `json:"errors,omitempty"`
}

// partResult is the content of part.json.
type partResult struct {
	ID    string   `json:"id"`
	Units []result `json:"units"`
}

// tool is one of the three scripts a part runs.
type tool int

const (
	conditionsTool tool = iota
	mutantsTool
	handTool
)

// command builds a tool's command. The program, found on PATH, and the script
// are fixed; the arguments are the plan's.
func (t tool) command(ctx context.Context, args []string) (*exec.Cmd, error) {
	program, script := "bash", "scripts/coverage-conditions.sh"
	switch t {
	case mutantsTool:
		script = "scripts/coverage-mutants.sh"
	case handTool:
		program, script = "python3", "scripts/coverage-mutants-hand.py"
	}
	bin, err := exec.LookPath(program)
	if err != nil {
		return nil, fmt.Errorf("find %s: %w", program, err)
	}
	cmd := exec.CommandContext(ctx, bin, script)
	cmd.Args = append(cmd.Args, args...)
	return cmd, nil
}

// runner runs a tool with env added, copies what it prints to log and
// returns its exit status. A test gives one of its own.
type runner func(ctx context.Context, t tool, env, args []string, log io.Writer) (int, error)

// runIn is the runner that runs the scripts of the repository at dir.
func runIn(dir string) runner {
	return func(ctx context.Context, t tool, env, args []string, log io.Writer) (int, error) {
		cmd, err := t.command(ctx, args)
		if err != nil {
			return 0, err
		}
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), env...)
		cmd.Stdout, cmd.Stderr = log, log
		err = cmd.Run()
		if exit, ok := errors.AsType[*exec.ExitError](err); ok && exit.Exited() {
			return exit.ExitCode(), nil
		}
		if err != nil {
			return 0, fmt.Errorf("run %s: %w", filepath.Base(cmd.Args[1]), err)
		}
		return 0, nil
	}
}

// measurer runs one part.
type measurer struct {
	run  runner
	out  *os.Root // where the raw reports and part.json go
	path string   // out's absolute path, for the scripts
	jobs string   // mutants run at once by hand
	log  io.Writer
}

// measure measures every unit of a part, whatever happens to the others, and
// reports whether all of it was measured.
func (m measurer) measure(ctx context.Context, p part) (bool, error) {
	res := partResult{ID: p.ID, Units: []result{}}
	if err := m.save(res); err != nil {
		return false, err
	}
	whole := true
	for _, u := range p.Units {
		res.Units = append(res.Units, result{Package: u.Package})
		r := &res.Units[len(res.Units)-1]
		steps := []struct {
			wanted bool
			run    func(context.Context, unit, *result) error
		}{{u.Conditions, m.conditions}, {len(u.Mutants) > 0, m.mutants}}
		for _, step := range steps {
			if !step.wanted {
				continue
			}
			if err := step.run(ctx, u, r); err != nil {
				whole = false
				r.Errors = append(r.Errors, err.Error())
				_, _ = fmt.Fprintf(m.log, "::error title=%s was not measured::%s\n", u.Package, oneLine(err.Error()))
			}
			// After every step: a part cut short keeps what it had.
			if err := m.save(res); err != nil {
				return false, err
			}
		}
	}
	return whole, nil
}

// oneLine escapes a text for a workflow command.
func oneLine(text string) string {
	return strings.NewReplacer("%", "%25", "\r", "%0D", "\n", "%0A").Replace(text)
}

// save writes part.json.
func (m measurer) save(res partResult) error {
	return encode(res, func(line []byte) error { return m.out.WriteFile(resultFile, indented(line), 0o600) })
}

// tool runs one tool on a package, inside a group of the job's log, keeps
// its output as <package>.<kind>.txt and returns it with the exit status.
func (m measurer) tool(ctx context.Context, t tool, u unit, kind string, env, args []string) (output string, status int, err error) {
	_, _ = fmt.Fprintf(m.log, "::group::%s of %s\n", kind, u.Package)
	defer func() { _, _ = fmt.Fprintln(m.log, "::endgroup::") }()
	var text bytes.Buffer
	status, err = m.run(ctx, t, env, args, io.MultiWriter(m.log, &text))
	if saveErr := m.out.WriteFile(reportName(u, kind), text.Bytes(), 0o600); saveErr != nil {
		err = errors.Join(err, fmt.Errorf("keep the output: %w", saveErr))
	}
	return text.String(), status, err
}

// reportName is the file a tool's output on a package is kept in.
func reportName(u unit, kind string) string {
	return strings.ReplaceAll(u.Package, "/", "-") + "." + kind + ".txt"
}

// conditions measures a unit's conditions.
func (m measurer) conditions(ctx context.Context, u unit, r *result) error {
	output, status, err := m.tool(ctx, conditionsTool, u, "conditions", nil, []string{"./" + u.Package})
	if err != nil {
		return fmt.Errorf("conditions: %w", err)
	}
	if status != 0 {
		return fmt.Errorf("conditions: exit status %d: %s", status, lastLine(output))
	}
	if r.Conditions, err = readConditions(u.Package, output); err != nil {
		return fmt.Errorf("conditions: %w", err)
	}
	for _, c := range r.Conditions.Missing {
		_, _ = fmt.Fprintf(m.log, "never %s: %s: %s\n", c.Never, c.At, c.Text)
	}
	return nil
}

// mutants mutates a unit's files and runs again, by hand, every mutant
// gremlins did not see detected.
func (m measurer) mutants(ctx context.Context, u unit, r *result) error {
	const kind = "mutants"
	report := filepath.Join(m.path, reportName(u, "report"))
	env := []string{"FILES=" + strings.Join(sortedKeys(u.Mutants), " "), "MUTANT_REPORT=" + report}
	output, status, err := m.tool(ctx, mutantsTool, u, kind, env, []string{"./" + u.Package})
	if err != nil {
		return fmt.Errorf("mutants: %w", err)
	}
	// Every mutant timed out, was not viable or ended in an error: no
	// verdict at all is no proof that the tests detect any, so all of them
	// are run by hand.
	rerun := []string{lived, notCovered, errored, ignored}
	switch status {
	case 0:
	case noVerdictExit:
		rerun = append(rerun, timedOut, notViable)
	default:
		return fmt.Errorf("mutants: exit status %d: %s", status, lastLine(output))
	}
	text, err := m.out.ReadFile(filepath.Base(report))
	if err != nil {
		return fmt.Errorf("mutants: read the report: %w", err)
	}
	list, err := readMutants(string(text), u.Mutants)
	if err != nil {
		return fmt.Errorf("mutants: %w", err)
	}
	verdicts, handErr := m.byHand(ctx, u, report, list, rerun)
	r.Mutants, err = judge(u.Package, list, rerun, verdicts)
	for _, s := range slices.Concat(r.Mutants.Survivors, r.Mutants.Unconfirmed) {
		_, _ = fmt.Fprintf(m.log, "not detected: %s %s (%s)\n", s.Mutator, s.At, s.Status)
	}
	if err = errors.Join(handErr, err); err != nil {
		return fmt.Errorf("mutants: %w", err)
	}
	return nil
}

// byHand runs the mutants with one of the rerun statuses by hand, if any.
func (m measurer) byHand(ctx context.Context, u unit, report string, list []mutant, rerun []string) (map[string]verdict, error) {
	if !slices.ContainsFunc(list, func(each mutant) bool { return slices.Contains(rerun, each.Status) }) {
		return map[string]verdict{}, nil
	}
	args := []string{"--pkg", "./" + u.Package, "--report", report, "--status", strings.Join(rerun, ","), "--jobs", m.jobs}
	if u.Transport {
		args = append(args, "--transport")
	}
	output, status, err := m.tool(ctx, handTool, u, "hand", nil, args)
	if err == nil && status != 0 {
		err = fmt.Errorf("the run by hand: exit status %d: %s", status, lastLine(output))
	}
	return readVerdicts(output), err
}

// lastLine is the last line of an output that says something.
func lastLine(output string) string {
	lines := strings.Split(strings.TrimSpace(output), "\n")
	return strings.TrimSpace(lines[len(lines)-1])
}

// readPlan reads a plan written by the plan command.
func readPlan(name string) (plan, error) {
	var p plan
	text, err := os.ReadFile(filepath.Clean(name))
	if err != nil {
		return p, fmt.Errorf("read the plan: %w", err)
	}
	if err = json.Unmarshal(text, &p); err != nil {
		return p, fmt.Errorf("read the plan: %w", err)
	}
	return p, nil
}

// find returns the part with an ID.
func (p plan) find(id string) (part, error) {
	i := slices.IndexFunc(p.Parts, func(each part) bool { return each.ID == id })
	if i < 0 {
		return part{}, fmt.Errorf("the plan has no part %q", id)
	}
	return p.Parts[i], nil
}
