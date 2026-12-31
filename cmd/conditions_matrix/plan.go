// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

package main

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

const (
	// linesPerPart is the code one part mutates of packages whose tests are
	// quick; a file is never split, so a part may hold more.
	linesPerPart = 800
	// packageLines is what a package costs a part before its first mutant,
	// in lines: its baselines and a build cache of its own.
	packageLines = 100
	// conditionsLines is what a package costs a part that measures only
	// conditions, one run of its tests.
	conditionsLines = 20
	// maxParts keeps a run, with its first and last jobs, under 200 jobs.
	maxParts = 190
	// generatedPrefix names the files cmd/gen_actions writes, which are
	// judged on the generator and never mutated.
	generatedPrefix = "zz_generated_"
	// everyPackage is the value of -packages for the whole repository.
	everyPackage = "all"
	// suiteTags are the build tags of the suites the tools do not run, named
	// only to find what is behind them.
	suiteTags = "e2e,stdioe2e,httpe2e"
	// constrained says why the tools, which run without build tags and on
	// one system, do not reach a file.
	constrained = "behind a build tag, or for another system"
)

// slowSuites is how many lines a part takes of a package whose tests are
// slow, because every mutant runs them. The tests took, on 2026-12-26 and on
// a shared machine: over 100 s for 150 lines, 50 to 100 s for 250, and 15 to
// 50 s for 400.
var slowSuites = map[string]int{
	"cmd/reproduce_release":  150,
	"internal/wiring":        250,
	"cmd/arcane-mcp":         250,
	"cmd/audit_tokens":       250,
	"cmd/audit_e2e_coverage": 400,
	"cmd/gen_site_stats":     400,
	"cmd/gen_model_results":  400,
	"cmd/audit_e2e_gaps":     400,
	"cmd/audit_doc_names":    400,
	"cmd/gen_llms":           400,
	"cmd/release_packages":   400,
	"internal/resources":     400,
	"internal/tools":         400,
	"internal/tools/backup":  400,
	"internal/tools/user":    400,
}

// transportSuites are the packages with code that only the transport modules
// run: a mutant their own tests leave alive is tried against those too.
var transportSuites = []string{"cmd/arcane-mcp", "test/e2e/harness"}

// unit is what a part measures of one package.
type unit struct {
	Package    string         `json:"package"`           // relative to the module: internal/toolutil
	Conditions bool           `json:"conditions"`        // measure the package's conditions
	Mutants    map[string]int `json:"mutants,omitempty"` // the files to mutate, and the mutants each has
	Transport  bool           `json:"transport,omitempty"`
}

// part is one job of the matrix.
type part struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Units []unit `json:"units"`
	cost  int
}

// skipped is a package the plan leaves out, or one file of a package, and
// why.
type skipped struct {
	Package string `json:"package"`
	File    string `json:"file,omitempty"`
	Reason  string `json:"reason"`
}

// what names the package or the file.
func (s skipped) what() string { return path.Join(s.Package, s.File) }

// plan is every part, and what no part measures.
type plan struct {
	Mutants bool      `json:"mutants"`
	Parts   []part    `json:"parts"`
	Skipped []skipped `json:"skipped,omitempty"`
}

// goPackage is a package as go list describes it, with its files counted.
type goPackage struct {
	Dir            string
	ImportPath     string
	GoFiles        []string
	TestGoFiles    []string
	XTestGoFiles   []string
	IgnoredGoFiles []string // left out by their build constraints
	Module         struct{ Path string }

	name    string // relative to the module
	sources map[string]source
}

// packagePattern is a package or a pattern of this module as an input may
// write it. It cannot start with a dash, so it is never read as a flag.
var packagePattern = regexp.MustCompile(`^\./[A-Za-z0-9_./-]+$`)

// patterns turns the -packages value into what go list is given.
func patterns(value string) ([]string, error) {
	words := strings.Fields(value)
	if len(words) == 0 {
		return nil, errors.New("no package named: write all, or packages as ./path/to/pkg")
	}
	if slices.Equal(words, []string{everyPackage}) {
		return []string{"./cmd/...", "./internal/...", "./test/..."}, nil
	}
	for _, word := range words {
		if !packagePattern.MatchString(word) {
			return nil, fmt.Errorf("refusing package %q: write it as ./path/to/pkg, or all on its own", word)
		}
	}
	return words, nil
}

// listPackages asks the go command for the packages and counts their files.
// A package whose every file is behind a build tag is in the list too, with
// all its files ignored: go list does not mention it unless it is given the
// tag.
func listPackages(ctx context.Context, dir string, wanted []string) ([]goPackage, error) {
	var pkgs []goPackage
	known := map[string]bool{}
	for _, tags := range []string{"", suiteTags} {
		listed, err := goList(ctx, dir, tags, wanted)
		if err != nil {
			return nil, err
		}
		for _, p := range listed {
			if known[p.ImportPath] {
				continue
			}
			known[p.ImportPath] = true
			if tags != "" {
				p.IgnoredGoFiles = slices.Concat(p.GoFiles, p.TestGoFiles, p.XTestGoFiles, p.IgnoredGoFiles)
				p.GoFiles, p.TestGoFiles, p.XTestGoFiles = nil, nil, nil
			}
			pkgs = append(pkgs, p)
		}
	}
	return pkgs, nil
}

// goList runs go list with build tags, if any, and counts what it lists.
func goList(ctx context.Context, dir, tags string, wanted []string) ([]goPackage, error) {
	goBin, err := exec.LookPath("go")
	if err != nil {
		return nil, fmt.Errorf("find go: %w", err)
	}
	cmd := exec.CommandContext(ctx, goBin, "list", "-json=Dir,ImportPath,GoFiles,TestGoFiles,XTestGoFiles,IgnoredGoFiles,Module")
	cmd.Args = append(append(cmd.Args, "-tags="+tags), wanted...)
	cmd.Dir = dir
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("go list: %w: %s", err, strings.TrimSpace(stderr.String()))
	}
	var pkgs []goPackage
	for dec := json.NewDecoder(bytes.NewReader(out)); dec.More(); {
		var p goPackage
		if readErr := errors.Join(dec.Decode(&p), p.count()); readErr != nil {
			return nil, readErr
		}
		pkgs = append(pkgs, p)
	}
	return pkgs, nil
}

// count reads the package's files.
func (p *goPackage) count() error {
	p.name = strings.TrimPrefix(strings.TrimPrefix(p.ImportPath, p.Module.Path), "/")
	p.sources = make(map[string]source, len(p.GoFiles))
	for _, name := range p.GoFiles {
		s, err := readSource(os.DirFS(p.Dir), name)
		if err != nil {
			return fmt.Errorf("%s: %w", p.name, err)
		}
		p.sources[name] = s
	}
	return nil
}

// tested reports whether the package has code and tests, the least either
// tool needs, and what it lacks otherwise.
func (p *goPackage) tested() (lacks string) {
	ignored := p.ignoredCode()
	switch {
	case len(p.GoFiles) == 0 && len(ignored) > 0:
		return "all its code is " + constrained
	case len(p.GoFiles) == 0:
		return "it has no code outside its tests"
	case len(p.TestGoFiles)+len(p.XTestGoFiles) > 0:
		return ""
	case len(p.IgnoredGoFiles) > len(ignored):
		return "all its tests are " + constrained
	}
	return "it has no tests"
}

// ignoredCode is the files outside the tests that are not built here.
func (p *goPackage) ignoredCode() []string {
	return slices.DeleteFunc(slices.Clone(p.IgnoredGoFiles), func(name string) bool {
		return strings.HasSuffix(name, "_test.go")
	})
}

// unit is all there is to measure of the package.
func (p *goPackage) unit(mutants bool) unit {
	u := unit{Package: p.name, Transport: mutants && slices.Contains(transportSuites, p.name)}
	for name, s := range p.sources {
		u.Conditions = u.Conditions || s.conditions
		if mutants && s.mutants > 0 && !strings.HasPrefix(name, generatedPrefix) {
			if u.Mutants == nil {
				u.Mutants = map[string]int{}
			}
			u.Mutants[name] = s.mutants
		}
	}
	return u
}

// cost is what mutating a file costs a part, in lines of a quick package.
func (p *goPackage) cost(file string) int {
	limit := linesPerPart
	if slow, ok := slowSuites[p.name]; ok {
		limit = slow
	}
	return p.sources[file].lines * linesPerPart / limit
}

// makePlan shares the packages out. named are the packages asked for one by
// one: a package among them that cannot be measured is an error, where one a
// pattern matched is skipped with its reason.
func makePlan(pkgs []goPackage, named []string, mutants bool) (plan, error) {
	out := plan{Mutants: mutants}
	var small []part
	slices.SortFunc(pkgs, func(a, b goPackage) int { return cmp.Compare(a.name, b.name) })
	pkgs = slices.CompactFunc(pkgs, func(a, b goPackage) bool { return a.name == b.name })
	for i := range pkgs {
		pieces, left, err := pkgs[i].share(named, mutants)
		if err != nil {
			return plan{}, err
		}
		out.Skipped = append(out.Skipped, left...)
		if len(pieces) == 1 {
			small = append(small, pieces[0])
			continue
		}
		out.Parts = append(out.Parts, pieces...)
	}
	out.Parts = append(out.Parts, group(small)...)
	if len(out.Parts) == 0 {
		return plan{}, errors.New("nothing to measure in the packages named")
	}
	if len(out.Parts) > maxParts {
		return plan{}, fmt.Errorf("%d parts, over the %d one run may have: raise linesPerPart or slowSuites, or name fewer packages", len(out.Parts), maxParts)
	}
	for i := range out.Parts {
		out.Parts[i].ID = fmt.Sprintf("%03d", i+1)
	}
	return out, nil
}

// share is the package's own part of a plan: the pieces that measure it, and
// what of it is left out. It is an error for a package among named to lack
// what the tools need.
func (p *goPackage) share(named []string, mutants bool) (pieces []part, left []skipped, err error) {
	if lacks := p.tested(); lacks != "" {
		if slices.Contains(named, p.name) {
			return nil, nil, fmt.Errorf("%s cannot be measured: %s", p.name, lacks)
		}
		return nil, []skipped{{Package: p.name, Reason: lacks}}, nil
	}
	for _, name := range p.ignoredCode() {
		left = append(left, skipped{p.name, name, "it is " + constrained})
	}
	u := p.unit(mutants)
	if !u.Conditions && len(u.Mutants) == 0 {
		return nil, append(left, skipped{Package: p.name, Reason: "it has nothing to measure"}), nil
	}
	return p.split(u), left, nil
}

// split cuts a unit into parts of about linesPerPart, each with some of its
// files; the lightest one measures the conditions too. A unit small enough
// comes back whole, as one part with no name.
func (p *goPackage) split(u unit) []part {
	if len(u.Mutants) == 0 {
		return []part{{Units: []unit{u}, cost: conditionsLines}}
	}
	files := make([]string, 0, len(u.Mutants))
	total := 0
	for name := range u.Mutants {
		files = append(files, name)
		total += p.cost(name)
	}
	count := min((total+linesPerPart-1)/linesPerPart, len(files))
	if count <= 1 {
		return []part{{Units: []unit{u}, cost: packageLines + total}}
	}
	// The heaviest file first, each to the lightest part so far.
	slices.SortFunc(files, func(a, b string) int {
		return cmp.Or(cmp.Compare(p.cost(b), p.cost(a)), cmp.Compare(a, b))
	})
	parts := make([]part, count)
	for i := range parts {
		parts[i].Name = fmt.Sprintf("%s (%d of %d)", u.Package, i+1, count)
		parts[i].Units = []unit{{Package: u.Package, Mutants: map[string]int{}, Transport: u.Transport}}
	}
	lightest := func() *part {
		return &parts[slices.IndexFunc(parts, func(a part) bool {
			return !slices.ContainsFunc(parts, func(b part) bool { return b.cost < a.cost })
		})]
	}
	for _, name := range files {
		to := lightest()
		to.Units[0].Mutants[name] = u.Mutants[name]
		to.cost += p.cost(name)
	}
	lightest().Units[0].Conditions = u.Conditions
	return parts
}

// group puts small packages together, each in the first part with room.
func group(small []part) []part {
	var parts []part
	for _, s := range small {
		i := slices.IndexFunc(parts, func(p part) bool { return p.cost+s.cost <= linesPerPart })
		if i < 0 {
			parts = append(parts, s)
			continue
		}
		parts[i].Units = append(parts[i].Units, s.Units...)
		parts[i].cost += s.cost
	}
	for i := range parts {
		parts[i].Name = parts[i].Units[0].Package
		if more := len(parts[i].Units) - 1; more > 0 {
			parts[i].Name += fmt.Sprintf(" and %d more", more)
		}
	}
	return parts
}

// matrix is the plan as the strategy of a GitHub Actions job takes it: the
// parts' IDs and names.
func (p plan) matrix() map[string][]map[string]string {
	include := make([]map[string]string, 0, len(p.Parts))
	for _, each := range p.Parts {
		include = append(include, map[string]string{"id": each.ID, "name": each.Name})
	}
	return map[string][]map[string]string{"include": include}
}

// describe prints the plan for a person.
func (p plan) describe(w io.Writer) {
	for _, each := range p.Parts {
		var what []string
		for _, u := range each.Units {
			mutants := 0
			for _, n := range u.Mutants {
				mutants += n
			}
			text := fmt.Sprintf("%s: %d mutants in %d files", u.Package, mutants, len(u.Mutants))
			if u.Conditions {
				text += " and the conditions"
			}
			what = append(what, text)
		}
		_, _ = fmt.Fprintf(w, "%s  %s\n     %s\n", each.ID, each.Name, strings.Join(what, "\n     "))
	}
	for _, s := range p.Skipped {
		_, _ = fmt.Fprintf(w, "not measured: %s: %s\n", s.what(), s.Reason)
	}
	_, _ = fmt.Fprintf(w, "%d parts\n", len(p.Parts))
}

// planned computes the plan of a -packages value in a repository.
func planned(ctx context.Context, dir, packages string, mutants bool) (plan, error) {
	wanted, err := patterns(packages)
	if err != nil {
		return plan{}, err
	}
	pkgs, err := listPackages(ctx, dir, wanted)
	if err != nil {
		return plan{}, err
	}
	var named []string
	for _, each := range wanted {
		if !strings.Contains(each, "...") {
			named = append(named, filepath.ToSlash(filepath.Clean(each)))
		}
	}
	return makePlan(pkgs, named, mutants)
}
