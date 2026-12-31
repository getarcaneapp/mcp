// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

package main

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"slices"
	"strconv"
	"strings"
)

// packageReport is what a run found out about one package. A figure that is
// missing is one the plan did not ask for, or one listed in Failed.
type packageReport struct {
	Package    string      `json:"package"`
	Conditions *conditions `json:"conditions,omitempty"`
	Mutants    *mutants    `json:"mutants,omitempty"`
}

// failure is what the plan asked of a part and the part did not measure.
type failure struct {
	Part    string   `json:"part"`
	Package string   `json:"package"`
	What    string   `json:"what"` // conditions or mutants
	Files   []string `json:"files,omitempty"`
	Reason  string   `json:"reason"`
}

// report is a whole run.
type report struct {
	Commit   string          `json:"commit,omitempty"`
	Failed   []failure       `json:"failed"`
	Packages []packageReport `json:"packages"`
	Skipped  []skipped       `json:"skipped"`
}

// readParts reads every part.json under dir, by part. A directory that is
// not there holds none: every part is then reported as not measured.
func readParts(dir string) (map[string]partResult, error) {
	// Windows gives a file in the directory's place the error of one that is
	// not there.
	if info, err := os.Stat(dir); err == nil && !info.IsDir() {
		return nil, fmt.Errorf("read the parts: %s is not a directory", dir)
	}
	out := map[string]partResult{}
	tree := os.DirFS(dir)
	err := fs.WalkDir(tree, ".", func(name string, d fs.DirEntry, err error) error {
		if name == "." && errors.Is(err, fs.ErrNotExist) {
			return fs.SkipAll
		}
		if err != nil || d.IsDir() || path.Base(name) != resultFile {
			return err
		}
		text, err := fs.ReadFile(tree, name)
		if err != nil {
			return fmt.Errorf("read: %w", err)
		}
		var res partResult
		if err = json.Unmarshal(text, &res); err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		if _, twice := out[res.ID]; twice {
			return fmt.Errorf("%s: a second result of part %q", name, res.ID)
		}
		out[res.ID] = res
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("read the parts: %w", err)
	}
	return out, nil
}

// merge holds the parts' results against the plan and joins them by package.
func merge(p plan, parts map[string]partResult) report {
	out := report{Failed: []failure{}, Packages: []packageReport{}, Skipped: append([]skipped{}, p.Skipped...)}
	byName := map[string]*packageReport{}
	for _, planned := range p.Parts {
		got, reported := parts[planned.ID]
		for _, u := range planned.Units {
			if byName[u.Package] == nil {
				byName[u.Package] = &packageReport{Package: u.Package}
			}
			r := result{Errors: []string{"the part ended before it"}}
			if !reported {
				r.Errors = []string{"the part left no result"}
			}
			if i := slices.IndexFunc(got.Units, func(r result) bool { return r.Package == u.Package }); i >= 0 {
				r = got.Units[i]
			}
			byName[u.Package].add(r)
			out.Failed = append(out.Failed, failures(planned.ID, u, r)...)
		}
	}
	for _, name := range sortedKeys(byName) {
		out.Packages = append(out.Packages, *byName[name])
	}
	return out
}

// failures is what a unit asked for and its result lacks, or has with an
// error.
func failures(id string, u unit, r result) []failure {
	var out []failure
	if u.Conditions {
		if why := r.reason("conditions", r.Conditions != nil); why != "" {
			out = append(out, failure{Part: id, Package: u.Package, What: "conditions", Reason: why})
		}
	}
	if len(u.Mutants) > 0 {
		if why := r.reason("mutants", r.Mutants != nil); why != "" {
			out = append(out, failure{Part: id, Package: u.Package, What: "mutants", Files: sortedKeys(u.Mutants), Reason: why})
		}
	}
	return out
}

// reason is why a figure (conditions or mutants) is missing or not whole, and
// empty when it was measured without an error.
func (r result) reason(kind string, measured bool) string {
	var said []string
	for _, e := range r.Errors {
		// An error that names the other figure is not about this one.
		about, _, _ := strings.Cut(e, ":")
		if about == kind || (about != "conditions" && about != "mutants") {
			said = append(said, e)
		}
	}
	if len(said) == 0 && !measured {
		said = []string{"the part ended before it"}
	}
	return strings.Join(said, "; ")
}

// add joins a part's result to its package's.
func (p *packageReport) add(r result) {
	if r.Conditions != nil {
		p.Conditions = r.Conditions // one part of a package measures them
	}
	if r.Mutants == nil {
		return
	}
	if p.Mutants == nil {
		p.Mutants = &mutants{Survivors: []survivor{}}
	}
	p.Mutants.Total += r.Mutants.Total
	p.Mutants.Killed += r.Mutants.Killed
	p.Mutants.KilledByHand += r.Mutants.KilledByHand
	p.Mutants.TimedOut += r.Mutants.TimedOut
	p.Mutants.NotViable += r.Mutants.NotViable
	byPlace := func(a, b survivor) int { return cmp.Compare(a.At, b.At) }
	p.Mutants.Survivors = append(p.Mutants.Survivors, r.Mutants.Survivors...)
	slices.SortStableFunc(p.Mutants.Survivors, byPlace)
	p.Mutants.Unconfirmed = append(p.Mutants.Unconfirmed, r.Mutants.Unconfirmed...)
	slices.SortStableFunc(p.Mutants.Unconfirmed, byPlace)
}

// missing counts the conditions never evaluated both ways.
func (r report) missing() int {
	n := 0
	for _, p := range r.Packages {
		if p.Conditions != nil {
			n += len(p.Conditions.Missing)
		}
	}
	return n
}

// survivors counts the mutants no test detects, and those the run by hand
// gave no verdict on.
func (r report) survivors() (confirmed, unconfirmed int) {
	for _, p := range r.Packages {
		if p.Mutants != nil {
			confirmed += len(p.Mutants.Survivors)
			unconfirmed += len(p.Mutants.Unconfirmed)
		}
	}
	return confirmed, unconfirmed
}

// markdown is the run as the job summary shows it: first what was not
// measured, then a row for each package.
func (r report) markdown(mutated bool) string {
	var b strings.Builder
	line := func(format string, args ...any) { _, _ = fmt.Fprintf(&b, format+"\n", args...) }
	line("## Conditions and mutants\n")
	text := fmt.Sprintf("%d packages. Conditions not evaluated both ways: %d.", len(r.Packages), r.missing())
	if mutated {
		confirmed, unconfirmed := r.survivors()
		text += fmt.Sprintf(" Surviving mutants: %d. Mutants without a verdict: %d.", confirmed, unconfirmed)
	}
	line("%s\n", text)
	if len(r.Failed) > 0 {
		line("### Not measured\n\nThe figures of a package marked incomplete are only those its parts could give: a mutant " +
			"the run by hand gave no verdict on is under \"No verdict\", and what was not measured at all is in no figure.\n")
		line("| Part | Package | What | Files | Reason |\n| --- | --- | --- | --- | --- |")
		for _, f := range r.Failed {
			line("| %s | %s | %s | %s | %s |", f.Part, f.Package, f.What, strings.Join(f.Files, " "), cell(f.Reason))
		}
		line("\n### Measured\n")
	}
	line("| Package | Outcomes seen | Conditions left | Mutants | Killed | By hand | Timed out | Not viable | Survivors | No verdict |")
	line("| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |")
	for _, p := range r.Packages {
		seen, left := "-", "-"
		if c := p.Conditions; c != nil {
			seen, left = fmt.Sprintf("%d of %d", c.Seen, c.Total), strconv.Itoa(len(c.Missing))
		}
		figures := "- | - | - | - | - | - | -"
		if m := p.Mutants; m != nil {
			figures = fmt.Sprintf("%d | %d | %d | %d | %d | %d | %d", m.Total, m.Killed, m.KilledByHand, m.TimedOut, m.NotViable, len(m.Survivors), len(m.Unconfirmed))
		}
		line("| %s%s | %s | %s | %s |", p.Package, r.mark(p.Package), seen, left, figures)
	}
	if len(r.Skipped) > 0 {
		line("\nLeft out:\n")
		for _, s := range r.Skipped {
			line("- %s: %s", s.what(), s.Reason)
		}
	}
	return b.String()
}

// mark says in a package's row that its figures are not whole.
func (r report) mark(pkg string) string {
	if slices.ContainsFunc(r.Failed, func(f failure) bool { return f.Package == pkg }) {
		return " (**incomplete**)"
	}
	return ""
}

// cell makes a text safe inside a table cell.
func cell(text string) string {
	return strings.NewReplacer("|", `\|`, "\r", "", "\n", " ", "<", "&lt;").Replace(text)
}
