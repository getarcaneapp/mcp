// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// samplePlan is one package in two parts and two in a third.
func samplePlan() plan {
	return plan{
		Mutants: true,
		Parts: []part{
			{ID: "001", Name: "internal/a (1 of 2)", Units: []unit{{Package: "internal/a", Mutants: map[string]int{"a.go": 3}}}},
			{ID: "002", Name: "internal/a (2 of 2)", Units: []unit{{Package: "internal/a", Conditions: true, Mutants: map[string]int{"b.go": 2, "c.go": 1}}}},
			{ID: "003", Name: "internal/b and 1 more", Units: []unit{{Package: "internal/b", Conditions: true}, {Package: "internal/c", Mutants: map[string]int{"c.go": 1}}}},
		},
		Skipped: []skipped{{"internal/a", "a_windows.go", "it is not built"}, {"internal/d", "", "it has no tests"}},
	}
}

// sampleParts is what the parts of samplePlan leave when all goes well.
func sampleParts() map[string]partResult {
	return map[string]partResult{
		"001": {ID: "001", Units: []result{{Package: "internal/a", Mutants: &mutants{
			Total: 3, Killed: 1, TimedOut: 1, Survivors: []survivor{{"internal/a/b.go:9:1", "INVERT_LOGICAL", lived, lived}},
		}}}},
		"002": {ID: "002", Units: []result{{
			Package:    "internal/a",
			Conditions: &conditions{Seen: 3, Total: 4, Missing: []condition{{"internal/a/a.go:1:2", "x | y", "true"}}},
			Mutants:    &mutants{Total: 3, KilledByHand: 1, NotViable: 1, Survivors: []survivor{{"internal/a/a.go:9:1", "INVERT_LOGICAL", notCovered, lived}}},
		}}},
		"003": {ID: "003", Units: []result{
			{Package: "internal/b", Conditions: &conditions{Seen: 2, Total: 2, Missing: []condition{}}},
			{Package: "internal/c", Mutants: &mutants{Total: 1, Killed: 1, Survivors: []survivor{}}},
		}},
	}
}

func TestMerge_JoinsThePartsByPackage(t *testing.T) {
	got := merge(samplePlan(), sampleParts())
	parts := sampleParts()
	want := report{
		Failed: []failure{},
		Packages: []packageReport{
			{Package: "internal/a", Conditions: parts["002"].Units[0].Conditions, Mutants: &mutants{
				Total: 6, Killed: 1, KilledByHand: 1, TimedOut: 1, NotViable: 1, Survivors: []survivor{
					{"internal/a/a.go:9:1", "INVERT_LOGICAL", notCovered, lived},
					{"internal/a/b.go:9:1", "INVERT_LOGICAL", lived, lived},
				},
			}},
			{Package: "internal/b", Conditions: parts["003"].Units[0].Conditions},
			{Package: "internal/c", Mutants: parts["003"].Units[1].Mutants},
		},
		Skipped: samplePlan().Skipped,
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v\nwant %+v", got, want)
	}
	if confirmed, unconfirmed := got.survivors(); got.missing() != 1 || confirmed != 2 || unconfirmed != 0 {
		t.Errorf("%d conditions, %d survivors and %d without a verdict", got.missing(), confirmed, unconfirmed)
	}
}

// TestMerge_Unconfirmed_JoinedByPlace: mutants without a verdict come from
// every part of a package, in order, as the survivors do.
func TestMerge_Unconfirmed_JoinedByPlace(t *testing.T) {
	first, second := survivor{"internal/a/a.go:1:1", "INVERT_LOGICAL", lived, noVerdict}, survivor{"internal/a/b.go:1:1", "INVERT_LOGICAL", lived, noVerdict}
	parts := sampleParts()
	parts["001"].Units[0].Mutants.Unconfirmed = []survivor{second}
	parts["002"].Units[0].Mutants.Unconfirmed = []survivor{first}
	got := merge(samplePlan(), parts)
	if left := got.Packages[0].Mutants.Unconfirmed; !reflect.DeepEqual(left, []survivor{first, second}) {
		t.Errorf("without a verdict: %+v", left)
	}
	if confirmed, unconfirmed := got.survivors(); confirmed != 2 || unconfirmed != 2 {
		t.Errorf("%d survivors and %d without a verdict, want 2 of each", confirmed, unconfirmed)
	}
}

// TestMerge_WhatNoPartMeasured_IsListed: whatever the cause, what the plan
// asked for and has no figure is a failure with its reason.
func TestMerge_WhatNoPartMeasured_IsListed(t *testing.T) {
	for _, tt := range []struct {
		name   string
		change func(map[string]partResult)
		want   []failure
	}{
		{"no result", func(p map[string]partResult) { delete(p, "002") }, []failure{
			{"002", "internal/a", "conditions", nil, "the part left no result"},
			{"002", "internal/a", "mutants", []string{"b.go", "c.go"}, "the part left no result"},
		}},
		{"cut before a package", func(p map[string]partResult) {
			p["003"] = partResult{ID: "003", Units: p["003"].Units[:1]}
		}, []failure{{"003", "internal/c", "mutants", []string{"c.go"}, "the part ended before it"}}},
		{"cut before its mutants", func(p map[string]partResult) { p["002"].Units[0].Mutants = nil }, []failure{
			{"002", "internal/a", "mutants", []string{"b.go", "c.go"}, "the part ended before it"},
		}},
		{"an error of one figure", func(p map[string]partResult) {
			p["002"].Units[0].Conditions = nil
			p["002"].Units[0].Errors = []string{"conditions: exit status 1: x"}
		}, []failure{{"002", "internal/a", "conditions", nil, "conditions: exit status 1: x"}}},
		{"a figure with an error", func(p map[string]partResult) {
			p["002"].Units[0].Errors = []string{"mutants: no verdict"}
		}, []failure{{"002", "internal/a", "mutants", []string{"b.go", "c.go"}, "mutants: no verdict"}}},
		{"two errors", func(p map[string]partResult) {
			p["002"].Units[0].Errors = []string{"mutants: x", "disk full"}
		}, []failure{
			{"002", "internal/a", "conditions", nil, "disk full"},
			{"002", "internal/a", "mutants", []string{"b.go", "c.go"}, "mutants: x; disk full"},
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			parts := sampleParts()
			tt.change(parts)
			got := merge(samplePlan(), parts)
			if !reflect.DeepEqual(got.Failed, tt.want) {
				t.Errorf("failed %+v, want %+v", got.Failed, tt.want)
			}
			if len(got.Packages) != 3 {
				t.Errorf("%d packages, want the three of the plan", len(got.Packages))
			}
		})
	}
}

func TestMarkdown(t *testing.T) {
	parts := sampleParts()
	parts["002"].Units[0].Errors = []string{"mutants: a|b\n<c>"}
	found := parts["002"].Units[0].Mutants
	found.Survivors, found.Unconfirmed = nil, found.Survivors
	got := merge(samplePlan(), parts).markdown(true)
	want := `## Conditions and mutants

3 packages. Conditions not evaluated both ways: 1. Surviving mutants: 1. Mutants without a verdict: 1.

### Not measured

The figures of a package marked incomplete are only those its parts could give: a mutant the run by hand gave no verdict on is under "No verdict", and what was not measured at all is in no figure.

| Part | Package | What | Files | Reason |
| --- | --- | --- | --- | --- |
| 002 | internal/a | mutants | b.go c.go | mutants: a\|b &lt;c> |

### Measured

| Package | Outcomes seen | Conditions left | Mutants | Killed | By hand | Timed out | Not viable | Survivors | No verdict |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| internal/a (**incomplete**) | 3 of 4 | 1 | 6 | 1 | 1 | 1 | 1 | 1 | 1 |
| internal/b | 2 of 2 | 0 | - | - | - | - | - | - | - |
| internal/c | - | - | 1 | 1 | 0 | 0 | 0 | 0 | 0 |

Left out:

- internal/a/a_windows.go: it is not built
- internal/d: it has no tests
`
	if got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
	clean := samplePlan()
	clean.Skipped = nil
	got = merge(clean, sampleParts()).markdown(false)
	for _, text := range []string{"Not measured", "incomplete", "Left out", "Surviving"} {
		if strings.Contains(got, text) {
			t.Errorf("a clean run of conditions says %q:\n%s", text, got)
		}
	}
}

// write puts a value into a file as JSON.
func write(t *testing.T, name string, value any) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(name), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := writeJSON(name, value); err != nil {
		t.Fatal(err)
	}
}

func TestReadParts_Refusals(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "one", resultFile), partResult{ID: "001"})
	write(t, filepath.Join(dir, "one", "other.json"), "not a part")
	if got, err := readParts(dir); err != nil || len(got) != 1 {
		t.Fatalf("got %v, %v", got, err)
	}
	if got, err := readParts(filepath.Join(dir, "gone")); err != nil || len(got) != 0 {
		t.Errorf("a directory that is not there: %v, %v", got, err)
	}
	if _, err := readParts(filepath.Join(dir, "one", resultFile)); err == nil {
		t.Error("a file in the directory's place holds no parts, and is no error")
	}
	// No system opens a name with a NUL, and that is not a missing directory.
	if got, err := readParts("a\x00b"); err == nil || !strings.HasPrefix(err.Error(), "read the parts: ") || got != nil {
		t.Errorf("a directory that cannot be opened: %v, %v", got, err)
	}
	write(t, filepath.Join(dir, "two", resultFile), partResult{ID: "001"})
	if _, err := readParts(dir); err == nil || !strings.Contains(err.Error(), `a second result of part "001"`) {
		t.Errorf("a part twice: %v", err)
	}
	write(t, filepath.Join(dir, "two", resultFile), "text")
	if _, err := readParts(dir); err == nil || !strings.Contains(err.Error(), "two/part.json: json:") {
		t.Errorf("a broken result: %v", err)
	}
	if err := os.Remove(filepath.Join(dir, "two", resultFile)); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("nowhere", filepath.Join(dir, "two", resultFile)); err != nil {
		t.Skipf("no symbolic link: %v", err)
	}
	if _, err := readParts(dir); err == nil || !strings.Contains(err.Error(), "read the parts: read: ") {
		t.Errorf("a result that cannot be read: %v", err)
	}
}

// command runs the command line.
func command(args ...string) (code int, stdout, stderr string) {
	var out, errOut bytes.Buffer
	code = realMain(context.Background(), args, &out, &errOut)
	return code, out.String(), errOut.String()
}

// sampleRun writes samplePlan and its parts as the workflow's artifacts and
// returns their directory and the arguments that merge them.
func sampleRun(t *testing.T) (dir string, args []string) {
	t.Helper()
	dir = t.TempDir()
	write(t, filepath.Join(dir, "plan.json"), samplePlan())
	for id, res := range sampleParts() {
		write(t, filepath.Join(dir, "parts", "conditions-part-"+id, resultFile), res)
	}
	return dir, []string{
		"merge", "-plan", filepath.Join(dir, "plan.json"), "-parts", filepath.Join(dir, "parts"), "-out", filepath.Join(dir, "out.json"),
	}
}

func TestRealMain_Merge_WritesTheReport(t *testing.T) {
	dir, args := sampleRun(t)
	code, stdout, stderr := command(append(args, "-commit", "abc")...)
	if code != 0 || !strings.Contains(stdout, "Surviving mutants: 2.") || stderr != "" {
		t.Fatalf("exit %d\n%s%s", code, stdout, stderr)
	}
	text, err := os.ReadFile(filepath.Join(dir, "out.json"))
	if err != nil {
		t.Fatal(err)
	}
	var r report
	if err = json.Unmarshal(text, &r); err != nil || r.Commit != "abc" || len(r.Packages) != 3 {
		t.Errorf("the report is %s, %v", text, err)
	}
}

func TestRealMain_Merge_Gate(t *testing.T) {
	dir, args := sampleRun(t)
	summary := filepath.Join(dir, "summary.md")
	if err := os.WriteFile(summary, []byte("before\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	code, stdout, _ := command(append(args, "-summary", summary, "-gate", "all")...)
	if code != 1 || stdout != "::error title=Condition gate::1 conditions were not evaluated both ways\n" {
		t.Errorf("exit %d, %q", code, stdout)
	}
	if text, err := os.ReadFile(summary); err != nil || !strings.HasPrefix(string(text), "before\n## Conditions and mutants\n") {
		t.Errorf("the summary is %s, %v", text, err)
	}
	whole := samplePlan()
	whole.Parts = whole.Parts[2:]
	write(t, filepath.Join(dir, "plan.json"), whole)
	if code, stdout, _ = command(append(args, "-summary", summary, "-gate", "all")...); code != 0 || stdout != "" {
		t.Errorf("every condition evaluated: exit %d, %q", code, stdout)
	}
}

func TestRealMain_Merge_MissingPart_Fails(t *testing.T) {
	dir, args := sampleRun(t)
	if err := os.RemoveAll(filepath.Join(dir, "parts", "conditions-part-001")); err != nil {
		t.Fatal(err)
	}
	code, stdout, _ := command(append(args, "-summary", filepath.Join(dir, "summary.md"))...)
	if code != 1 || stdout != "::error title=internal/a was not measured::the mutants of part 001: the part left no result\n" {
		t.Errorf("exit %d, %q", code, stdout)
	}
}

func TestRealMain_Merge_FilesThatCannotBeUsed(t *testing.T) {
	dir, args := sampleRun(t)
	summary := filepath.Join(dir, "summary.md")
	if err := os.WriteFile(summary, []byte("text"), 0o600); err != nil {
		t.Fatal(err)
	}
	for name, more := range map[string][]string{
		"a report that cannot be written":  {"-out", filepath.Join(dir, "no", "where")},
		"a summary that cannot be written": {"-summary", filepath.Join(dir, "no", "where")},
		"no plan":                          {"-plan", filepath.Join(dir, "gone")},
		"a plan that is none":              {"-plan", summary},
	} {
		if code, _, stderr := command(append(args, more...)...); code != 1 || !strings.HasPrefix(stderr, "conditions_matrix merge: ") {
			t.Errorf("%s: exit %d, %q", name, code, stderr)
		}
	}
	write(t, filepath.Join(dir, "parts", "x", resultFile), "text")
	if code, _, stderr := command(args...); code != 1 || !strings.Contains(stderr, "read the parts") {
		t.Errorf("a broken part: exit %d, %q", code, stderr)
	}
}

func TestRealMain_Usage(t *testing.T) {
	for _, tt := range []struct {
		args []string
		want string
	}{
		{nil, "name a command: plan, part or merge"},
		{[]string{"measure"}, "name a command"},
		{[]string{"plan", "-nope"}, "flag provided but not defined"},
		{[]string{"plan"}, "conditions_matrix plan: -out is required"},
		{[]string{"plan", "-out", "x", "y"}, `unexpected argument "y"`},
		{[]string{"part", "-plan", "x", "-out", "y"}, "-id is required"},
		{[]string{"merge", "-plan", "x"}, "-parts is required"},
		{[]string{"merge", "-plan", "x", "-parts", "y", "-out", "z", "-gate", "some"}, `-gate "some" is neither none nor all`},
	} {
		if code, _, stderr := command(tt.args...); code != 2 || !strings.Contains(stderr, tt.want) {
			t.Errorf("%q: exit %d, %q, want 2 and %q", tt.args, code, stderr, tt.want)
		}
	}
}

func TestRealMain_Plan(t *testing.T) {
	dir := module(t, map[string]string{
		"internal/a/a.go":      "package a\n\nfunc F(a, b int) bool { return a < b }\n",
		"internal/a/a_test.go": "package a\n",
		"internal/b/b.go":      "package b\n",
	})
	out, github := filepath.Join(dir, "plan.json"), filepath.Join(dir, "output")
	args := []string{"plan", "-dir", dir, "-packages", "./internal/...", "-mutants=true", "-out", out}
	code, stdout, stderr := command(append(args, "-github-output", github)...)
	want := "001  internal/a\n     internal/a: 2 mutants in 1 files and the conditions\nnot measured: internal/b: it has no tests\n1 parts\n"
	if code != 0 || stdout != want {
		t.Fatalf("exit %d, %q, %s", code, stdout, stderr)
	}
	if text, err := os.ReadFile(github); err != nil || string(text) != `matrix={"include":[{"id":"001","name":"internal/a"}]}`+"\n" {
		t.Errorf("the job's output is %q, %v", text, err)
	}
	if p, err := readPlan(out); err != nil || !p.Mutants || len(p.Parts) != 1 || p.Parts[0].Units[0].Mutants["a.go"] != 2 {
		t.Errorf("the plan reads back as %+v, %v", p, err)
	}
	if code, _, stderr = command(args...); code != 0 {
		t.Errorf("without a job's output: exit %d, %s", code, stderr)
	}
	for name, more := range map[string][]string{
		"no package":                      {"-packages", ""},
		"a plan that cannot be written":   {"-out", filepath.Join(dir, "no", "where")},
		"an output that cannot be opened": {"-github-output", filepath.Join(dir, "no", "where")},
	} {
		if code, _, stderr = command(append(args, more...)...); code != 1 || !strings.HasPrefix(stderr, "conditions_matrix plan: ") {
			t.Errorf("%s: exit %d, %q", name, code, stderr)
		}
	}
}

func TestRealMain_Part(t *testing.T) {
	dir := scripts(t, `echo 'Condition coverage: 2/2'`, `echo '      LIVED INVERT_LOGICAL at a.go:1:1' >"$MUTANT_REPORT"`,
		`import sys; print("LIVED INVERT_LOGICAL a.go:1:1" if sys.argv[-2:] == ["--jobs", "3"] else sys.argv)`)
	t.Setenv("MUTANT_WORKERS", "3")
	planFile, out := filepath.Join(dir, "plan.json"), filepath.Join(dir, "parts", "001")
	write(t, planFile, plan{Parts: []part{
		{ID: "001", Units: []unit{{Package: "internal/a", Conditions: true, Mutants: map[string]int{"a.go": 1}}}},
		{ID: "002", Units: []unit{{Package: "internal/a", Mutants: map[string]int{"a.go": 2}}}},
	}})
	args := []string{"part", "-dir", dir, "-plan", planFile, "-out", out, "-id"}
	if code, stdout, stderr := command(append(args, "001")...); code != 0 || !strings.Contains(stdout, "not detected: INVERT_LOGICAL internal/a/a.go:1:1 (LIVED)") {
		t.Errorf("exit %d\n%s%s", code, stdout, stderr)
	}
	if parts, err := readParts(dir); err != nil || len(parts["001"].Units) != 1 {
		t.Errorf("the part left %+v, %v", parts, err)
	}
	if code, stdout, stderr := command(append(args, "002")...); code != 1 || stderr != "" || !strings.Contains(stdout, "::error title=internal/a was not measured::mutants: gremlins reported 1 mutants of a.go, which has 2") {
		t.Errorf("a part not measured: exit %d\n%s%s", code, stdout, stderr)
	}
	for name, bad := range map[string][]string{
		`no part "9"`:               append(args, "9"),
		"read the plan":             append(args, "001", "-plan", out),
		"make the output directory": append(args, "001", "-out", planFile),
	} {
		if code, _, stderr := command(bad...); code != 1 || !strings.Contains(stderr, name) {
			t.Errorf("exit %d, %q, want %q", code, stderr, name)
		}
	}
}

// TestRealMain_Part_LosesItsDirectory: a part that can no longer keep its
// results stops with an error rather than going on.
func TestRealMain_Part_LosesItsDirectory(t *testing.T) {
	dir := scripts(t, `rm -r parts; echo 'Condition coverage: 2/2'`, "", "")
	planFile := filepath.Join(dir, "plan.json")
	write(t, planFile, plan{Parts: []part{{ID: "001", Units: []unit{{Package: "internal/a", Conditions: true}}}}})
	args := []string{"part", "-dir", dir, "-plan", planFile, "-id", "001", "-out"}
	if code, _, stderr := command(append(args, filepath.Join(dir, "parts"))...); code != 1 || !strings.Contains(stderr, "conditions_matrix part: write: ") {
		t.Errorf("exit %d, %q", code, stderr)
	}
	here := t.TempDir()
	t.Chdir(here)
	if err := os.Remove(here); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Getwd(); err == nil {
		t.Skip("this system still names a directory that is gone")
	}
	if code, _, stderr := command(append(args, "parts")...); code != 1 || !strings.Contains(stderr, "find the output directory: ") {
		t.Errorf("from a directory that is gone: exit %d, %q", code, stderr)
	}
}

func TestEncode_WhatJSONCannotHold(t *testing.T) {
	name := filepath.Join(t.TempDir(), "out.json")
	if err := writeJSON(name, make(chan int)); err == nil || !strings.HasPrefix(err.Error(), "encode: ") {
		t.Errorf("got %v", err)
	}
	if _, err := os.Stat(name); err == nil {
		t.Error("a file was written all the same")
	}
	write(t, name, map[string]int{"a": 1})
	if text, err := os.ReadFile(name); err != nil || string(text) != "{\n  \"a\": 1\n}\n" {
		t.Errorf("the file holds %q, %v", text, err)
	}
}

func TestAppendText_FullDisk(t *testing.T) {
	const full = "/dev/full" // Linux: every write to it fails
	if _, err := os.Stat(full); err != nil {
		t.Skip("no " + full)
	}
	if err := appendText(full, "text"); err == nil || !strings.HasPrefix(err.Error(), "append: ") {
		t.Errorf("got %v", err)
	}
}

func TestMain_PassesTheExitCodeOn(t *testing.T) {
	args, exit := os.Args, osExit
	defer func() { os.Args, osExit = args, exit }()
	code := -1
	osExit = func(c int) { code = c }
	os.Args = []string{toolName, "plan", "-packages", "x", "-out", filepath.Join(t.TempDir(), "plan.json")}
	main()
	if code != 1 {
		t.Errorf("exit %d, want 1", code)
	}
}
