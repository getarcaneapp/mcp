// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"
)

const conditionsOutput = `ok  	example.org/m/internal/a	0.1s

Condition coverage: 5/10
a.go:3:5: condition "a == \"x\"" was once true but never false
a.go:4:5: condition "b" was 12 times false but never true
a.go:5:5: condition "c" was never evaluated
a.go:6:5: condition "d" was once false but never true
`

func TestReadConditions(t *testing.T) {
	got, err := readConditions("internal/a", conditionsOutput)
	if err != nil {
		t.Fatal(err)
	}
	want := &conditions{Seen: 5, Total: 10, Missing: []condition{
		{At: "internal/a/a.go:3:5", Text: `a == "x"`, Never: "false"},
		{At: "internal/a/a.go:4:5", Text: "b", Never: "true"},
		{At: "internal/a/a.go:5:5", Text: "c", Never: "both"},
		{At: "internal/a/a.go:6:5", Text: "d", Never: "true"},
	}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, want %+v", got, want)
	}
	for name, tt := range map[string]struct{ output, want string }{
		"no figure":         {"FAIL\n", "gave no figure"},
		"a line is missing": {strings.Replace(conditionsOutput, `condition "b"`, `ondition "b"`, 1), "counts 5 outcomes never seen and lists 4"},
		"a number too long": {"Condition coverage: 99999999999999999999/1\n", "gobco's figure"},
		"a text broken off": {"Condition coverage: 1/2\n" + `a.go:3:5: condition "\q" was once true but never false`, "the condition at a.go:3:5"},
	} {
		if _, err = readConditions("internal/a", tt.output); err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("%s: %v, want an error with %q", name, err, tt.want)
		}
	}
}

const mutantsReport = `      KILLED CONDITIONALS_NEGATION at a.go:3:5 [internal/a/a.go:F:CONDITIONALS_NEGATION#1]
       LIVED CONDITIONALS_BOUNDARY at a.go:3:5 [internal/a/a.go:F:CONDITIONALS_BOUNDARY#1]
 NOT COVERED ARITHMETIC_BASE at a.go:9:5 [internal/a/a.go:var x:ARITHMETIC_BASE#1]
   TIMED OUT INCREMENT_DECREMENT at b.go:3:5
  NOT VIABLE ARITHMETIC_BASE at b.go:4:5
     ERRORED INVERT_LOGICAL at b.go:5:5

Block-mode summary for ./internal/a (2 file(s) in 1 block(s)):
Killed: 1, Lived: 1, Not covered: 1
`

var mutantsPlanned = map[string]int{"a.go": 3, "b.go": 3}

func TestReadMutants_HeldToThePlan(t *testing.T) {
	got, err := readMutants(mutantsReport, mutantsPlanned)
	if err != nil {
		t.Fatal(err)
	}
	if want := (mutant{File: "a.go", At: "a.go:3:5", Mutator: "CONDITIONALS_BOUNDARY", Status: lived}); len(got) != 6 || got[1] != want {
		t.Errorf("got %+v", got)
	}
	for name, tt := range map[string]struct {
		planned map[string]int
		want    string
	}{
		"a mutant is missing": {map[string]int{"a.go": 4, "b.go": 3}, "reported 3 mutants of a.go, which has 4"},
		"a file is missing":   {map[string]int{"a.go": 3, "b.go": 3, "c.go": 1}, "reported 0 mutants of c.go, which has 1"},
		"a file too many":     {map[string]int{"a.go": 3}, "files not asked for: b.go"},
	} {
		if _, err = readMutants(mutantsReport, tt.planned); err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("%s: %v, want an error with %q", name, err, tt.want)
		}
	}
}

const handOutput = `KILLED CONDITIONALS_BOUNDARY a.go:3:5
LIVED ARITHMETIC_BASE a.go:9:5
KILLED INVERT_LOGICAL b.go:5:5  timed out after 600s
hand-run: killed 2, lived 1
`

// fakeTools answers for the three scripts.
type fakeTools struct {
	conditions, mutants, report, hand string
	exit                              map[tool]int
	fail                              map[tool]error
	calls                             []string
}

func (f *fakeTools) run(_ context.Context, t tool, env, args []string, log io.Writer) (int, error) {
	output := map[tool]string{conditionsTool: f.conditions, mutantsTool: f.mutants, handTool: f.hand}[t]
	call := strings.Join(args, " ")
	for _, each := range env {
		name, value, _ := strings.Cut(each, "=")
		if name == "MUTANT_REPORT" && f.report != "" {
			if err := os.WriteFile(value, []byte(f.report), 0o600); err != nil {
				return 0, err
			}
		}
		if name == "FILES" {
			call = each + " " + call
		}
	}
	f.calls = append(f.calls, call)
	_, err := io.WriteString(log, output)
	return f.exit[t], errors.Join(err, f.fail[t])
}

// measured runs one unit with fake tools and returns its result, what the
// job printed and the output directory.
func measured(t *testing.T, tools *fakeTools, u unit) (r result, whole bool, log, dir string) {
	t.Helper()
	dir = t.TempDir()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()
	var out bytes.Buffer
	whole, err = measurer{run: tools.run, out: root, path: dir, jobs: "2", log: &out}.measure(context.Background(), part{ID: "007", Units: []unit{u}})
	if err != nil {
		t.Fatal(err)
	}
	text, err := os.ReadFile(filepath.Join(dir, resultFile))
	if err != nil {
		t.Fatal(err)
	}
	var res partResult
	if err = json.Unmarshal(text, &res); err != nil {
		t.Fatal(err)
	}
	if res.ID != "007" || len(res.Units) != 1 {
		t.Fatalf("the result is %s", text)
	}
	return res.Units[0], whole, out.String(), dir
}

func goodTools() *fakeTools {
	return &fakeTools{conditions: conditionsOutput, mutants: "gremlins ran\n", report: mutantsReport, hand: handOutput, exit: map[tool]int{}, fail: map[tool]error{}}
}

var wholeUnit = unit{Package: "internal/a", Conditions: true, Mutants: mutantsPlanned}

func TestMeasure_ReportsConfirmedSurvivors(t *testing.T) {
	tools := goodTools()
	r, whole, log, dir := measured(t, tools, wholeUnit)
	if !whole || len(r.Errors) != 0 || r.Conditions == nil || len(r.Conditions.Missing) != 4 {
		t.Fatalf("whole %v, result %+v\n%s", whole, r, log)
	}
	want := &mutants{Total: 6, Killed: 1, KilledByHand: 2, TimedOut: 1, NotViable: 1, Survivors: []survivor{
		{At: "internal/a/a.go:9:5", Mutator: "ARITHMETIC_BASE", Gremlins: notCovered, Status: lived},
	}}
	if !reflect.DeepEqual(r.Mutants, want) {
		t.Errorf("mutants %+v, want %+v", r.Mutants, want)
	}
	report := filepath.Join(dir, "internal-a.report.txt")
	calls := []string{
		"./internal/a",
		"FILES=a.go b.go ./internal/a",
		"--pkg ./internal/a --report " + report + " --status LIVED,NOT COVERED,ERRORED,SKIPPED --jobs 2",
	}
	if !slices.Equal(tools.calls, calls) {
		t.Errorf("ran %q, want %q", tools.calls, calls)
	}
	for name, content := range map[string]string{"conditions": conditionsOutput, "mutants": "gremlins ran\n", "hand": handOutput} {
		if got, err := os.ReadFile(filepath.Join(dir, "internal-a."+name+".txt")); err != nil || string(got) != content {
			t.Errorf("the raw output of %s is %q, %v", name, got, err)
		}
	}
	for _, line := range []string{
		"::group::conditions of internal/a\n", "::endgroup::\n",
		"never both: internal/a/a.go:5:5: c\n",
		"not detected: ARITHMETIC_BASE internal/a/a.go:9:5 (LIVED)\n",
	} {
		if !strings.Contains(log, line) {
			t.Errorf("the log lacks %q:\n%s", line, log)
		}
	}
}

func TestMeasure_OnlyWhatThePlanAsks(t *testing.T) {
	tools := goodTools()
	if r, whole, _, _ := measured(t, tools, unit{Package: "internal/a", Conditions: true}); !whole || r.Mutants != nil || len(tools.calls) != 1 {
		t.Errorf("conditions alone: %+v after %q", r, tools.calls)
	}
	tools = goodTools()
	if r, whole, _, _ := measured(t, tools, unit{Package: "internal/a", Mutants: mutantsPlanned}); !whole || r.Conditions != nil || len(tools.calls) != 2 {
		t.Errorf("mutants alone: %+v after %q", r, tools.calls)
	}
}

func TestMeasure_NothingToRunByHand(t *testing.T) {
	tools := goodTools()
	tools.report = "      KILLED CONDITIONALS_NEGATION at a.go:3:5\n"
	r, whole, log, _ := measured(t, tools, unit{Package: "internal/a", Mutants: map[string]int{"a.go": 1}})
	if !whole || r.Mutants.Killed != 1 || len(r.Mutants.Survivors) != 0 || len(tools.calls) != 1 {
		t.Errorf("result %+v after %q\n%s", r.Mutants, tools.calls, log)
	}
}

func TestMeasure_Transport_IsPassedOn(t *testing.T) {
	tools := goodTools()
	u := wholeUnit
	u.Transport = true
	measured(t, tools, u)
	if last := tools.calls[len(tools.calls)-1]; !strings.HasSuffix(last, " --jobs 2 --transport") {
		t.Errorf("the hand run got %q", last)
	}
}

// TestMeasure_NoVerdictAtAll_RunsEveryMutantByHand: gremlins ends with 19
// when each mutant timed out or was not viable, which proves nothing.
func TestMeasure_NoVerdictAtAll_RunsEveryMutantByHand(t *testing.T) {
	tools := goodTools()
	tools.exit[mutantsTool] = noVerdictExit
	tools.report = "   TIMED OUT INCREMENT_DECREMENT at b.go:3:5\n  NOT VIABLE ARITHMETIC_BASE at b.go:4:5\n"
	tools.hand = "LIVED INCREMENT_DECREMENT b.go:3:5\nNOT VIABLE ARITHMETIC_BASE b.go:4:5\n"
	r, whole, log, _ := measured(t, tools, unit{Package: "internal/a", Mutants: map[string]int{"b.go": 2}})
	want := &mutants{Total: 2, NotViable: 1, Survivors: []survivor{
		{At: "internal/a/b.go:3:5", Mutator: "INCREMENT_DECREMENT", Gremlins: timedOut, Status: lived},
	}}
	if !whole || !reflect.DeepEqual(r.Mutants, want) {
		t.Errorf("mutants %+v, want %+v\n%s", r.Mutants, want, log)
	}
	if last := tools.calls[len(tools.calls)-1]; !strings.Contains(last, "--status LIVED,NOT COVERED,ERRORED,SKIPPED,TIMED OUT,NOT VIABLE ") {
		t.Errorf("the hand run got %q", last)
	}
}

// TestMeasure_NotMeasured_IsAnError: nothing that went wrong reads as a
// clean figure.
func TestMeasure_NotMeasured_IsAnError(t *testing.T) {
	for _, tt := range []struct {
		name   string
		change func(*fakeTools)
		want   string
	}{
		{"gobco fails", func(f *fakeTools) { f.exit[conditionsTool], f.conditions = 1, "x\nthe tests fail\n\n" }, "conditions: exit status 1: the tests fail"},
		{"gobco cannot start", func(f *fakeTools) { f.fail[conditionsTool] = errors.New("no bash") }, "conditions: no bash"},
		{"gobco gives nothing", func(f *fakeTools) { f.conditions = "" }, "conditions: gobco gave no figure"},
		{"gremlins fails", func(f *fakeTools) { f.exit[mutantsTool] = 1 }, "mutants: exit status 1: gremlins ran"},
		{"gremlins cannot start", func(f *fakeTools) { f.fail[mutantsTool] = errors.New("no bash") }, "mutants: no bash"},
		{"gremlins leaves no report", func(f *fakeTools) { f.report = "" }, "mutants: read the report"},
		{"the report is short", func(f *fakeTools) { f.report = "\n" }, "mutants: gremlins reported 0 mutants of a.go"},
		{"the hand run fails", func(f *fakeTools) { f.exit[handTool] = 1 }, "mutants: the run by hand: exit status 1: hand-run"},
		{"the hand run cannot start", func(f *fakeTools) { f.fail[handTool] = errors.New("no python") }, "mutants: no python"},
		{"a mutant has no verdict", func(f *fakeTools) { f.hand = "KILLED CONDITIONALS_BOUNDARY a.go:3:5\nKILLED INVERT_LOGICAL b.go:5:5\n" }, "mutants: the run by hand of ARITHMETIC_BASE at a.go:9:5: NO VERDICT"},
		{"a mutant is not applied", func(f *fakeTools) {
			f.hand = strings.Replace(handOutput, "LIVED ARITHMETIC_BASE a.go:9:5", "NOT APPLIED ARITHMETIC_BASE a.go:9:5  no node", 1)
		}, "mutants: the run by hand of ARITHMETIC_BASE at a.go:9:5: NOT APPLIED no node"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			tools := goodTools()
			tt.change(tools)
			r, whole, log, _ := measured(t, tools, wholeUnit)
			if whole || len(r.Errors) != 1 || !strings.Contains(r.Errors[0], tt.want) {
				t.Errorf("whole %v, errors %q, want one with %q", whole, r.Errors, tt.want)
			}
			if !strings.Contains(log, "::error title=internal/a was not measured::") {
				t.Errorf("the job shows no error:\n%s", log)
			}
		})
	}
}

// TestMeasure_UnconfirmedMutant_IsNoSurvivor keeps a mutant without a verdict
// in sight, with what the hand run answered, and apart from the survivors.
func TestMeasure_UnconfirmedMutant_IsNoSurvivor(t *testing.T) {
	tools := goodTools()
	tools.hand = "NOT APPLIED ARITHMETIC_BASE a.go:9:5  no node\nLIVED INVERT_LOGICAL b.go:5:5\n"
	r, _, log, _ := measured(t, tools, wholeUnit)
	want := &mutants{
		Total: 6, Killed: 1, TimedOut: 1, NotViable: 1,
		Survivors: []survivor{{At: "internal/a/b.go:5:5", Mutator: "INVERT_LOGICAL", Gremlins: errored, Status: lived}},
		Unconfirmed: []survivor{
			{At: "internal/a/a.go:3:5", Mutator: "CONDITIONALS_BOUNDARY", Gremlins: lived, Status: noVerdict},
			{At: "internal/a/a.go:9:5", Mutator: "ARITHMETIC_BASE", Gremlins: notCovered, Status: "NOT APPLIED"},
		},
	}
	if !reflect.DeepEqual(r.Mutants, want) {
		t.Errorf("mutants %+v, want %+v", r.Mutants, want)
	}
	if line := "not detected: CONDITIONALS_BOUNDARY internal/a/a.go:3:5 (NO VERDICT)\n"; !strings.Contains(log, line) {
		t.Errorf("the log lacks %q:\n%s", line, log)
	}
}

// TestMeasure_AnUnwritableDirectory_StopsThePart: a result that cannot be
// kept is no result.
func TestMeasure_AnUnwritableDirectory_StopsThePart(t *testing.T) {
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err = root.Close(); err != nil {
		t.Fatal(err)
	}
	tools := goodTools()
	_, err = measurer{run: tools.run, out: root, log: io.Discard}.measure(context.Background(), part{Units: []unit{wholeUnit}})
	if err == nil || !strings.Contains(err.Error(), "write: ") || len(tools.calls) != 0 {
		t.Errorf("error %v after %d tools", err, len(tools.calls))
	}
	_, _, err = measurer{run: tools.run, out: root, log: io.Discard}.tool(context.Background(), conditionsTool, wholeUnit, "conditions", nil, nil)
	if err == nil || !strings.Contains(err.Error(), "keep the output") {
		t.Errorf("a raw output that cannot be kept: %v", err)
	}
}

func TestOneLine_StaysInsideTheCommand(t *testing.T) {
	if got := oneLine("a%b\r\nc"); got != "a%25b%0D%0Ac" {
		t.Errorf("got %q", got)
	}
}

// scripts writes stand-ins for the three scripts and returns the directory
// they are run from.
func scripts(t *testing.T, conditions, mutants, hand string) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the scripts run on Linux")
	}
	for _, name := range []string{"bash", "python3"} {
		if _, err := exec.LookPath(name); err != nil {
			t.Skip(name + " is not on PATH")
		}
	}
	return module(t, map[string]string{
		"scripts/coverage-conditions.sh":   conditions,
		"scripts/coverage-mutants.sh":      mutants,
		"scripts/coverage-mutants-hand.py": hand,
	})
}

func TestRunIn_RunsEachScript(t *testing.T) {
	dir := scripts(t, `echo "conditions $1 $GIVEN"; echo err >&2; exit 3`, `kill -9 $$`, `import sys; print("hand", *sys.argv[1:])`)
	run := runIn(dir)
	for _, tt := range []struct {
		tool   tool
		args   []string
		output string
		status int
		fails  string
	}{
		{conditionsTool, []string{"./a"}, "conditions ./a yes\nerr\n", 3, ""},
		{handTool, []string{"--x", "a b"}, "hand --x a b\n", 0, ""},
		{mutantsTool, nil, "", 0, "run coverage-mutants.sh: signal: killed"},
	} {
		var log bytes.Buffer
		status, err := run(context.Background(), tt.tool, []string{"GIVEN=yes"}, tt.args, &log)
		if status != tt.status || log.String() != tt.output || (err == nil) != (tt.fails == "") || (err != nil && err.Error() != tt.fails) {
			t.Errorf("tool %d: status %d, output %q, error %v", tt.tool, status, log.String(), err)
		}
	}
}

// TestPrograms_NotOnPath: a runner without a program says which one.
func TestPrograms_NotOnPath(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	for tool, want := range map[tool]string{conditionsTool: "find bash: ", mutantsTool: "find bash: ", handTool: "find python3: "} {
		if status, err := runIn(".")(context.Background(), tool, nil, nil, io.Discard); status != 0 || !errors.Is(err, exec.ErrNotFound) || !strings.HasPrefix(err.Error(), want) {
			t.Errorf("tool %d: status %d, %v", tool, status, err)
		}
	}
	if _, err := goList(context.Background(), ".", "", nil); !errors.Is(err, exec.ErrNotFound) || !strings.HasPrefix(err.Error(), "find go: ") {
		t.Errorf("go list: %v", err)
	}
}
