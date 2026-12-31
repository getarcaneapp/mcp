// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

package main

import (
	"errors"
	"fmt"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// The statuses gremlins v0.8.0 gives a mutant.
// scripts/coverage-mutants-hand.py answers KILLED, LIVED and NOT VIABLE too;
// its NOT APPLIED and SKIPPED, and an answer it never gave, are no verdict.
const (
	killed     = "KILLED"
	lived      = "LIVED"
	notCovered = "NOT COVERED"
	timedOut   = "TIMED OUT"
	notViable  = "NOT VIABLE"
	errored    = "ERRORED"
	ignored    = "SKIPPED"
	noVerdict  = "NO VERDICT"
)

// condition is one that no test evaluated both ways.
type condition struct {
	At   string `json:"at"` // file:line:col, the file relative to the module
	Text string `json:"condition"`
	// Never is the outcome no test gave it: true, false or both.
	Never string `json:"never"`
}

// conditions is what gobco measured of a package: the outcomes seen, of the
// two each condition has.
type conditions struct {
	Seen    int         `json:"seen"`
	Total   int         `json:"total"`
	Missing []condition `json:"missing"`
}

var (
	conditionTotal = regexp.MustCompile(`(?m)^Condition coverage: (\d+)/(\d+)$`)
	conditionLine  = regexp.MustCompile(`(?m)^(\S+\.go:\d+:\d+): condition (".*") was (?:never (evaluated)|.* but never (true|false))$`)
	mutantLine     = regexp.MustCompile(`(?m)^ *(KILLED|LIVED|NOT COVERED|TIMED OUT|NOT VIABLE|ERRORED|SKIPPED) ([A-Z_]+) at (\S+?\.go:\d+:\d+)(?: .*)?$`)
	verdictLine    = regexp.MustCompile(`(?m)^(KILLED|LIVED|NOT VIABLE|NOT APPLIED|SKIPPED) ([A-Z_]+) (\S+?\.go:\d+:\d+)(?:  (.*))?$`)
)

// readConditions reads the output of scripts/coverage-conditions.sh.
func readConditions(pkg, output string) (*conditions, error) {
	total := conditionTotal.FindStringSubmatch(output)
	if total == nil {
		return nil, errors.New("gobco gave no figure")
	}
	seen, errSeen := strconv.Atoi(total[1])
	all, errAll := strconv.Atoi(total[2])
	if err := errors.Join(errSeen, errAll); err != nil {
		return nil, fmt.Errorf("gobco's figure: %w", err)
	}
	out := &conditions{Seen: seen, Total: all, Missing: []condition{}}
	missing := 0
	for _, m := range conditionLine.FindAllStringSubmatch(output, -1) {
		text, err := strconv.Unquote(m[2])
		if err != nil {
			return nil, fmt.Errorf("the condition at %s: %w", m[1], err)
		}
		c := condition{At: path.Join(pkg, m[1]), Text: text, Never: m[4]}
		missing++
		if m[3] != "" {
			c.Never = "both"
			missing++
		}
		out.Missing = append(out.Missing, c)
	}
	if missing != all-seen {
		return nil, fmt.Errorf("gobco counts %d outcomes never seen and lists %d", all-seen, missing)
	}
	return out, nil
}

// mutant is one mutant and its status.
type mutant struct {
	File    string // relative to the package
	At      string // file:line:col, the file relative to the package
	Mutator string
	Status  string
}

// key tells a mutant from the others of its package.
func (m mutant) key() string { return m.Mutator + " " + m.At }

// readMutants reads the report of scripts/coverage-mutants.sh, which must
// hold the mutants the plan counted in each file.
func readMutants(report string, planned map[string]int) ([]mutant, error) {
	var out []mutant
	found := map[string]int{}
	for _, m := range mutantLine.FindAllStringSubmatch(report, -1) {
		file, _, _ := strings.Cut(m[3], ":")
		out = append(out, mutant{File: file, At: m[3], Mutator: m[2], Status: m[1]})
		found[file]++
	}
	for _, file := range sortedKeys(planned) {
		if found[file] != planned[file] {
			return nil, fmt.Errorf("gremlins reported %d mutants of %s, which has %d", found[file], file, planned[file])
		}
		delete(found, file)
	}
	if extra := sortedKeys(found); len(extra) > 0 {
		return nil, fmt.Errorf("gremlins reported mutants of files not asked for: %s", strings.Join(extra, " "))
	}
	return out, nil
}

// verdict is what a run by hand said of a mutant.
type verdict struct{ status, note string }

// readVerdicts reads the output of scripts/coverage-mutants-hand.py.
func readVerdicts(output string) map[string]verdict {
	out := map[string]verdict{}
	for _, m := range verdictLine.FindAllStringSubmatch(output, -1) {
		out[mutant{At: m[3], Mutator: m[2]}.key()] = verdict{m[1], m[4]}
	}
	return out
}

// survivor is a mutant no test was seen to detect.
type survivor struct {
	At       string `json:"at"` // file:line:col, the file relative to the module
	Mutator  string `json:"mutator"`
	Gremlins string `json:"gremlins"` // its status in gremlins' report
	Status   string `json:"status"`   // its status after the run by hand
}

// mutants is what became of the mutants of some files.
type mutants struct {
	Total        int        `json:"total"`
	Killed       int        `json:"killed"`
	KilledByHand int        `json:"killed_by_hand"`
	TimedOut     int        `json:"timed_out"`
	NotViable    int        `json:"not_viable"`
	Survivors    []survivor `json:"survivors"` // LIVED when run by hand
	// Unconfirmed are the mutants the run by hand gave no verdict on, each
	// an error of its part.
	Unconfirmed []survivor `json:"unconfirmed,omitempty"`
}

// judge puts gremlins' report and the hand run's verdicts together. rerun
// are the statuses the hand run was given. A mutant of those without a
// verdict of its own is unconfirmed, and an error.
func judge(pkg string, list []mutant, rerun []string, verdicts map[string]verdict) (*mutants, error) {
	out := &mutants{Total: len(list), Survivors: []survivor{}}
	var problems []error
	for _, m := range list {
		if !slices.Contains(rerun, m.Status) {
			switch m.Status {
			case killed:
				out.Killed++
			case timedOut:
				out.TimedOut++
			default:
				out.NotViable++
			}
			continue
		}
		v, ok := verdicts[m.key()]
		if !ok {
			v.status = noVerdict
		}
		left := survivor{At: path.Join(pkg, m.At), Mutator: m.Mutator, Gremlins: m.Status, Status: v.status}
		switch v.status {
		case killed:
			out.KilledByHand++
		case notViable:
			out.NotViable++
		case lived:
			out.Survivors = append(out.Survivors, left)
		default:
			out.Unconfirmed = append(out.Unconfirmed, left)
			problems = append(problems, fmt.Errorf("the run by hand of %s at %s: %s", m.Mutator, m.At, strings.TrimSpace(v.status+" "+v.note)))
		}
	}
	return out, errors.Join(problems...)
}
