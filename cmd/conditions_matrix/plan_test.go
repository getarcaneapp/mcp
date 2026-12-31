// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

package main

import (
	"bytes"
	"context"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
)

func TestReadSource_CountsWhatTheToolsTake(t *testing.T) {
	for _, tt := range []struct {
		name, code string
		mutants    int
		conditions bool
	}{
		{"nothing", `func f() {}`, 0, false},
		{"equality", `var x = 1 == 2`, 1, true},
		{"inequality", `var x = 1 != 2`, 1, true},
		{"order", `var x = 1 < 2`, 2, true},
		{"logical", `func f(a, b bool) bool { return a && b || a }`, 2, true},
		{"negated", `func f(a bool) bool { return !a }`, 0, true},
		{"arithmetic", `func f(a int) int { return a+1-2*3/4%5 }`, 5, false},
		{"bitwise", `func f(a int) int { return a&1 | 2 }`, 0, false},
		{"unary minus", `func f(a int) int { return -a }`, 1, false},
		{"unary plus", `func f(a int) int { return +a }`, 1, false},
		{"address and complement", `func f(a int) (*int, int) { return &a, ^a }`, 0, false},
		{"increment", `func f(a int) { a++; a-- }`, 2, false},
		{"assignment", `func f(a int) { a += 1 }`, 0, false},
		{"if", `func f(a bool) { if a { return } }`, 0, true},
		{"for with a condition", `func f(a bool) { for a { return } }`, 0, true},
		{"for without one", `func f() { for { return } }`, 0, false},
		{"switch", `func f(a int) { switch a { default: case 1: } }`, 0, true},
		{"switch with a default alone", `func f(a int) { switch a { default: } }`, 0, false},
		{"switch on types", `func f(a any) { switch a.(type) { case int: } }`, 0, true},
		{"select", `func f(a chan int) { select { case <-a: } }`, 0, false},
		{"constants are mutated and hold no condition", `const x = 1 == 2`, 1, false},
		{"after a constant", "const x = 1\nvar y = 1 == 2", 1, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got, err := readSource(fstest.MapFS{"a.go": {Data: []byte("package p\n" + tt.code + "\n")}}, "a.go")
			if err != nil {
				t.Fatal(err)
			}
			want := source{lines: 2 + strings.Count(tt.code, "\n"), conditions: tt.conditions, mutants: tt.mutants}
			if got != want {
				t.Errorf("got %+v, want %+v", got, want)
			}
		})
	}
}

func TestReadSource_Unreadable(t *testing.T) {
	files := fstest.MapFS{"broken.go": {Data: []byte("package")}}
	for name, want := range map[string]string{"broken.go": "parse a source file", "gone.go": "read a source file"} {
		if _, err := readSource(files, name); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, want an error with %q", name, err, want)
		}
	}
}

func TestPatterns(t *testing.T) {
	for _, tt := range []struct {
		value string
		want  []string
		err   string
	}{
		{"all", []string{"./cmd/...", "./internal/...", "./test/..."}, ""},
		{" ./internal/a \n./internal/tools/... ", []string{"./internal/a", "./internal/tools/..."}, ""},
		{"  ", nil, "no package named"},
		{"all ./internal/a", nil, `refusing package "all"`},
		{"-exec=x", nil, `refusing package "-exec=x"`},
		{"./a;id", nil, `refusing package "./a;id"`},
		{"internal/a", nil, `refusing package "internal/a"`},
	} {
		got, err := patterns(tt.value)
		if !slices.Equal(got, tt.want) || (err == nil) != (tt.err == "") || (err != nil && !strings.Contains(err.Error(), tt.err)) {
			t.Errorf("patterns(%q) = %q, %v; want %q, %q", tt.value, got, err, tt.want, tt.err)
		}
	}
}

// pkg is a tested package with files of the lines given, each with as many
// mutants as it has tens of lines, and conditions.
func pkg(name string, files map[string]int) goPackage {
	p := goPackage{name: name, TestGoFiles: []string{"a_test.go"}, sources: map[string]source{}}
	for file, lines := range files {
		p.GoFiles = append(p.GoFiles, file)
		p.sources[file] = source{lines: lines, conditions: true, mutants: lines / 10}
	}
	return p
}

func mustPlan(t *testing.T, pkgs []goPackage, mutants bool) plan {
	t.Helper()
	p, err := makePlan(pkgs, nil, mutants)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// shares is the lines each part mutates, by the part's name.
func shares(p plan, lines map[string]int) map[string]int {
	out := map[string]int{}
	for _, each := range p.Parts {
		for _, u := range each.Units {
			for file := range u.Mutants {
				out[each.Name] += lines[file]
			}
		}
	}
	return out
}

func TestMakePlan_LargePackage_SplitByFiles(t *testing.T) {
	lines := map[string]int{"a.go": 700, "b.go": 500, "c.go": 400, "d.go": 300, "e.go": 200, "f.go": 10}
	p := mustPlan(t, []goPackage{pkg("internal/large", lines)}, true)
	want := map[string]int{"internal/large (1 of 3)": 710, "internal/large (2 of 3)": 700, "internal/large (3 of 3)": 700}
	if got := shares(p, lines); !maps.Equal(got, want) {
		t.Errorf("the parts mutate %v lines, want %v", got, want)
	}
	conditions := 0
	for i, each := range p.Parts {
		if each.ID != fmt.Sprintf("%03d", i+1) {
			t.Errorf("part %d has the ID %q", i, each.ID)
		}
		if each.Units[0].Conditions {
			conditions++
		}
	}
	if conditions != 1 {
		t.Errorf("%d parts measure the conditions, want one", conditions)
	}
}

func TestMakePlan_LightestPart_MeasuresTheConditions(t *testing.T) {
	p := mustPlan(t, []goPackage{pkg("internal/large", map[string]int{"a.go": 900, "b.go": 100})}, true)
	if len(p.Parts) != 2 || p.Parts[0].Units[0].Conditions || !p.Parts[1].Units[0].Conditions {
		t.Errorf("the plan is %+v", p.Parts)
	}
}

func TestMakePlan_OneFileOverTheLimit_IsOnePart(t *testing.T) {
	p := mustPlan(t, []goPackage{pkg("internal/large", map[string]int{"a.go": 5000})}, true)
	if len(p.Parts) != 1 || p.Parts[0].Name != "internal/large" || !p.Parts[0].Units[0].Conditions {
		t.Errorf("the plan is %+v", p.Parts)
	}
}

func TestMakePlan_SlowSuite_TakesFewerLines(t *testing.T) {
	files := map[string]int{"a.go": 250, "b.go": 250, "c.go": 250, "d.go": 50}
	for name, want := range map[string]int{"internal/quick": 1, "internal/wiring": 4} {
		if p := mustPlan(t, []goPackage{pkg(name, files)}, true); len(p.Parts) != want {
			t.Errorf("%s is %d parts, want %d", name, len(p.Parts), want)
		}
	}
}

func TestMakePlan_SmallPackages_ShareAPart(t *testing.T) {
	p := mustPlan(t, []goPackage{
		pkg("internal/c", map[string]int{"c.go": 100}),
		pkg("internal/a", map[string]int{"a.go": 300}),
		pkg("internal/b", map[string]int{"b.go": 500}),
		pkg("internal/d", map[string]int{"d.go": 100}),
		pkg("internal/a", map[string]int{"a.go": 300}), // named twice
	}, true)
	// 400, 600, 200 and 200 lines, with what each package costs.
	var got []string
	for _, each := range p.Parts {
		names := []string{each.Name + ":"}
		for _, u := range each.Units {
			names = append(names, u.Package)
		}
		got = append(got, strings.Join(names, " "))
	}
	want := []string{
		"internal/a and 2 more: internal/a internal/c internal/d",
		"internal/b: internal/b",
	}
	if !slices.Equal(got, want) {
		t.Errorf("the parts are %q, want %q", got, want)
	}
}

func TestMakePlan_ConditionsOnly_ManyPackagesAPart(t *testing.T) {
	var pkgs []goPackage
	for i := range 41 {
		pkgs = append(pkgs, pkg(fmt.Sprintf("internal/p%02d", i), map[string]int{"a.go": 4000}))
	}
	p := mustPlan(t, pkgs, false)
	if len(p.Parts) != 2 || len(p.Parts[0].Units) != 40 {
		t.Fatalf("%d parts, the first of %d packages", len(p.Parts), len(p.Parts[0].Units))
	}
	if u := p.Parts[0].Units[0]; !u.Conditions || u.Mutants != nil {
		t.Errorf("a unit is %+v, want the conditions alone", u)
	}
}

func TestMakePlan_GeneratedFiles_NeverMutated(t *testing.T) {
	one := pkg("internal/one", map[string]int{"a.go": 10, "zz_generated_a.go": 5000})
	p := mustPlan(t, []goPackage{one}, true)
	if got := p.Parts[0].Units[0].Mutants; len(p.Parts) != 1 || !maps.Equal(got, map[string]int{"a.go": 1}) {
		t.Errorf("the plan mutates %v", got)
	}
}

func TestMakePlan_LeftOut_WithItsReason(t *testing.T) {
	untested := pkg("internal/untested", map[string]int{"a.go": 10})
	untested.TestGoFiles = nil
	both := pkg("internal/both", map[string]int{"a.go": 10})
	both.XTestGoFiles = []string{"b_test.go"}
	external := pkg("internal/external", map[string]int{"a.go": 10})
	external.TestGoFiles, external.XTestGoFiles = nil, []string{"a_test.go"}
	onlyTests := pkg("test/only", nil)
	plain := pkg("internal/plain", map[string]int{"a.go": 0})
	plain.sources["a.go"] = source{}
	noConditions := pkg("internal/mutants", map[string]int{"a.go": 10})
	noConditions.sources["a.go"] = source{lines: 10, mutants: 1}
	otherSystem := pkg("internal/system", map[string]int{"a.go": 10})
	otherSystem.IgnoredGoFiles = []string{"a_windows.go", "a_windows_test.go"}
	tagged := pkg("test/tagged", map[string]int{"doc.go": 10})
	tagged.TestGoFiles, tagged.IgnoredGoFiles = nil, []string{"a_test.go"}
	untestedSystem := pkg("internal/untested2", map[string]int{"a.go": 10})
	untestedSystem.TestGoFiles, untestedSystem.IgnoredGoFiles = nil, []string{"a_windows.go"}
	foreign := pkg("internal/foreign", nil)
	foreign.IgnoredGoFiles = []string{"a_windows.go"}
	taggedTests := pkg("test/suite", nil)
	taggedTests.TestGoFiles, taggedTests.IgnoredGoFiles = nil, []string{"a_test.go"}
	pkgs := []goPackage{untested, both, external, onlyTests, plain, noConditions, otherSystem, tagged, untestedSystem, foreign, taggedTests}

	p := mustPlan(t, pkgs, true)
	want := []skipped{
		{"internal/foreign", "", "all its code is behind a build tag, or for another system"},
		{"internal/plain", "", "it has nothing to measure"},
		{"internal/system", "a_windows.go", "it is behind a build tag, or for another system"},
		{"internal/untested", "", "it has no tests"},
		{"internal/untested2", "", "it has no tests"},
		{"test/only", "", "it has no code outside its tests"},
		{"test/suite", "", "it has no code outside its tests"},
		{"test/tagged", "", "all its tests are behind a build tag, or for another system"},
	}
	if !slices.Equal(p.Skipped, want) {
		t.Errorf("left out %q, want %q", p.Skipped, want)
	}
	if len(p.Parts) != 1 || len(p.Parts[0].Units) != 4 || p.Parts[0].Units[2].Conditions {
		t.Errorf("the plan is %+v", p.Parts)
	}
	var text bytes.Buffer
	p.describe(&text)
	for _, want := range []string{
		"internal/external: 1 mutants in 1 files and the conditions\n     internal/mutants: 1 mutants in 1 files\n",
		"\nnot measured: internal/system/a_windows.go: it is behind a build tag, or for another system\n",
	} {
		if !strings.Contains(text.String(), want) {
			t.Errorf("the plan reads %q, want it to hold %q", text.String(), want)
		}
	}
	if _, err := makePlan(pkgs, []string{"internal/untested"}, true); err == nil || !strings.Contains(err.Error(), "internal/untested cannot be measured: it has no tests") {
		t.Errorf("a package named without tests: %v", err)
	}
}

func TestMakePlan_NothingOrTooMuch_Refused(t *testing.T) {
	if _, err := makePlan(nil, nil, true); err == nil || !strings.Contains(err.Error(), "nothing to measure") {
		t.Errorf("no package: %v", err)
	}
	files := map[string]int{}
	for i := range maxParts {
		files[fmt.Sprintf("f%03d.go", i)] = linesPerPart
	}
	if p := mustPlan(t, []goPackage{pkg("internal/huge", files)}, true); len(p.Parts) != maxParts {
		t.Errorf("%d parts, want %d", len(p.Parts), maxParts)
	}
	files["last.go"] = linesPerPart
	if _, err := makePlan([]goPackage{pkg("internal/huge", files)}, nil, true); err == nil || !strings.Contains(err.Error(), "191 parts, over the 190") {
		t.Errorf("a part too many: %v", err)
	}
}

func TestMakePlan_TransportSuites(t *testing.T) {
	files := map[string]int{"a.go": 10}
	for name, want := range map[string]bool{"test/e2e/harness": true, "internal/one": false} {
		if got := mustPlan(t, []goPackage{pkg(name, files)}, true).Parts[0].Units[0].Transport; got != want {
			t.Errorf("%s: transport %v, want %v", name, got, want)
		}
	}
	if mustPlan(t, []goPackage{pkg("test/e2e/harness", files)}, false).Parts[0].Units[0].Transport {
		t.Error("conditions alone need no transport module")
	}
}

// module writes a module with the files given and returns its directory.
func module(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	files["go.mod"] = "module example.org/m\n\ngo 1.27\n"
	for name, text := range files {
		full := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(full), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestPlanned_ReadsTheModule(t *testing.T) {
	dir := module(t, map[string]string{
		"internal/a/a.go":      "package a\n\nfunc F(a, b int) bool { return a == b }\n",
		"internal/a/a_test.go": "package a\n",
		"internal/b/b.go":      "package b\n",
	})
	p, err := planned(context.Background(), dir, "./internal/...", true)
	if err != nil {
		t.Fatal(err)
	}
	want := []unit{{Package: "internal/a", Conditions: true, Mutants: map[string]int{"a.go": 1}}}
	if got := p.Parts[0].Units; !reflect.DeepEqual(got, want) {
		t.Errorf("the plan is %+v", got)
	}
	for packages, want := range map[string]string{
		"./internal/b/": "internal/b cannot be measured",
		"./internal/c":  "go list",
		"x":             "refusing package",
	} {
		if _, err = planned(context.Background(), dir, packages, true); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, want an error with %q", packages, err, want)
		}
	}
}

func TestListPackages_BrokenFile_IsAnError(t *testing.T) {
	// go list reads a file as far as its imports, so it lists this one.
	dir := module(t, map[string]string{"a/a.go": "package a\n\nfunc {\n"})
	if _, err := listPackages(context.Background(), dir, []string{"./a"}); err == nil || !strings.Contains(err.Error(), "a: parse a source file") {
		t.Errorf("a file that does not parse: %v", err)
	}
}

// TestListPackages_BuildTags: what no build of the tools reaches is in the
// list, as ignored files, also when it is a whole package.
func TestListPackages_BuildTags(t *testing.T) {
	const tagged = "//go:build e2e\n\npackage a\n"
	dir := module(t, map[string]string{
		"a/a.go": "package a\n", "a/a_test.go": "package a\n", "a/b.go": tagged, "a/b_test.go": tagged,
		"b/a.go": tagged, "b/a_test.go": tagged, "b/b_test.go": tagged + "\nvar x = 1\n", "b/c.go": "//go:build never\n\npackage a\n",
	})
	pkgs, err := listPackages(context.Background(), dir, []string{"./..."})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, p := range pkgs {
		slices.Sort(p.IgnoredGoFiles)
		got = append(got, fmt.Sprintf("%s %v %v %v %v", p.name, p.GoFiles, p.TestGoFiles, p.XTestGoFiles, p.IgnoredGoFiles))
	}
	want := []string{"a [a.go] [a_test.go] [] [b.go b_test.go]", "b [] [] [] [a.go a_test.go b_test.go c.go]"}
	if !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

// repository is the root of this repository.
const repository = "../.."

// goFiles is every Go file of the trees all measures, testdata aside.
func goFiles(t *testing.T) []string {
	t.Helper()
	var out []string
	tree := os.DirFS(repository)
	for _, top := range []string{"cmd", "internal", "test"} {
		err := fs.WalkDir(tree, top, func(name string, d fs.DirEntry, err error) error {
			switch {
			case err != nil:
				return err
			case d.IsDir() && d.Name() == "testdata":
				return fs.SkipDir
			case !d.IsDir() && path.Ext(name) == ".go":
				out = append(out, name)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	slices.Sort(out)
	return out
}

// TestListPackages_WholeRepository_EveryFile: no Go file goes unmentioned,
// whatever its build constraint; a new build tag has to join suiteTags.
func TestListPackages_WholeRepository_EveryFile(t *testing.T) {
	wanted, err := patterns(everyPackage)
	if err != nil {
		t.Fatal(err)
	}
	pkgs, err := listPackages(context.Background(), repository, wanted)
	if err != nil {
		t.Fatal(err)
	}
	listed := map[string]bool{}
	for i := range pkgs {
		p := &pkgs[i]
		for _, name := range slices.Concat(p.GoFiles, p.TestGoFiles, p.XTestGoFiles, p.IgnoredGoFiles) {
			listed[path.Join(p.name, name)] = true
		}
	}
	for _, name := range goFiles(t) {
		if !listed[name] {
			t.Errorf("%s is in no package of the list", name)
		}
	}
}

// TestPlanned_WholeRepository holds the real plan to what the workflow needs:
// under 200 jobs, and every file with something to mutate in one part.
func TestPlanned_WholeRepository(t *testing.T) {
	ctx := context.Background()
	p, err := planned(ctx, repository, everyPackage, true)
	if err != nil {
		t.Fatal(err)
	}
	wanted, err := patterns(everyPackage)
	if err != nil {
		t.Fatal(err)
	}
	pkgs, err := listPackages(ctx, repository, wanted)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, each := range p.Parts {
		for _, u := range each.Units {
			got = append(got, work(u)...)
		}
	}
	var want []string
	names := map[string]bool{}
	for i := range pkgs {
		names[pkgs[i].name] = true
		if pkgs[i].tested() == "" {
			want = append(want, work(pkgs[i].unit(true))...)
		}
	}
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("the parts do %d pieces of work, want each of %d once", len(got), len(want))
	}
	for _, name := range append(sortedKeys(slowSuites), transportSuites...) {
		if !names[name] {
			t.Errorf("no package %s: correct slowSuites or transportSuites", name)
		}
	}
}

// work is what a unit asks for, one text for each piece.
func work(u unit) []string {
	var out []string
	if u.Conditions {
		out = append(out, "the conditions of "+u.Package)
	}
	for file := range u.Mutants {
		out = append(out, "the mutants of "+u.Package+"/"+file)
	}
	return out
}

// TestPlanned_WeeklyRun_IsOnePart: the scheduled run is one measuring job.
func TestPlanned_WeeklyRun_IsOnePart(t *testing.T) {
	text, err := os.ReadFile(filepath.Join(repository, ".github", "workflows", "conditions.yml"))
	if err != nil {
		t.Fatal(err)
	}
	list := regexp.MustCompile(`inputs\.packages \|\| '([^']+)'`).FindSubmatch(text)
	if list == nil {
		t.Fatal("conditions.yml has no list for the scheduled run")
	}
	p, err := planned(context.Background(), repository, string(list[1]), false)
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Parts) != 1 || len(p.Skipped) != 0 {
		t.Errorf("%d parts, %d packages left out", len(p.Parts), len(p.Skipped))
	}
}
