// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

package release

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// checkMutantRun holds a run to its exit status and to what it prints; a
// text that opens with "!" is one it must not print.
func checkMutantRun(t *testing.T, run mutantRun, code int, texts ...string) {
	t.Helper()
	if run.code != code {
		t.Errorf("exit %d, want %d", run.code, code)
	}
	for _, text := range texts {
		unwanted, no := strings.CutPrefix(text, "!")
		if strings.Contains(run.output, unwanted) == no {
			t.Errorf("the output and %q do not agree", text)
		}
	}
	if t.Failed() {
		t.Log(run.output)
	}
}

// TestCoverageMutants_Settings_RefusedOrHeld: what would make every mutant
// read as killed or never run is refused before gremlins starts, and a budget
// or ceiling under the floor is raised to it.
func TestCoverageMutants_Settings_RefusedOrHeld(t *testing.T) {
	script := absolute(t, filepath.Join(root, "scripts", "coverage-mutants.sh"))
	for _, tt := range []struct {
		name  string
		env   []string
		args  []string
		code  int
		wants []string
	}{
		{"as set", []string{"TAGS=e2e"}, nil, 0, []string{"--tags e2e --exclude-files=/ ./pkg", "budget 300s, ceiling 3600s, 2 workers"}},
		{"under the floor", nil, []string{"1", "20", "3"}, 0, []string{"MUTANT_BUDGET=1s is under the 20s floor; using 20s", "MUTANT_DEADLINE_MAX=3s is under the 20s floor; using 20s"}},
		{"own exclusion", []string{"GREMLINS_FLAGS=--exclude-files=^b --dry-run"}, nil, 0, []string{"--exclude-files=^b --dry-run ./pkg", "!--exclude-files=/"}},
		{"short exclusion", []string{"GREMLINS_FLAGS=-E ^b"}, nil, 0, []string{"-E ^b ./pkg", "!--exclude-files=/"}},
		{"budget", nil, []string{"2h"}, 1, []string{"MUTANT_BUDGET=2h is not a number of seconds"}},
		{"workers", []string{"MUTANT_WORKERS=0"}, nil, 1, []string{"MUTANT_WORKERS=0 is not a positive whole number"}},
		{"block files", []string{"MUTANT_BLOCK_FILES=two"}, nil, 1, []string{"MUTANT_BLOCK_FILES=two is not a whole number"}},
		{"free space", []string{"MUTANT_MIN_FREE_GB=999999999"}, nil, 1, []string{"less than 999999999 GB free under "}},
		{"flag", []string{"GREMLINS_FLAGS=--tags=e2e"}, nil, 1, []string{"--tags=e2e changes what the baseline has to time"}},
		{"package", []string{"STUB_LIST_ERROR=no such package"}, nil, 1, []string{"go cannot load ./pkg under build tags (none): no such package"}},
		{"no tests", []string{"STUB_TESTS=0 0"}, nil, 1, []string{"./pkg has no test files under build tags (none)"}},
		{"failing tests", []string{"STUB_TEST=fails"}, nil, 1, []string{"./pkg does not pass its tests under -trimpath"}},
		{"package main", []string{"STUB_NAME=main"}, nil, 0, []string{"measuring a staged copy at pkg.mutants-main", "--exclude-files=/ ./pkg.mutants-main"}},
		{"gremlins fails", []string{"STUB_GREMLINS=7"}, nil, 7, nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			checkMutantRun(t, runMutants(t, "unlimited", "", tt.env, append([]string{"bash", script, "./pkg"}, tt.args...)...), tt.code, tt.wants...)
		})
	}
}

// TestCoverageMutants_Blocks_MeasureTheFilesAsked runs block mode by each way
// of choosing the files, and with each way a block can end.
func TestCoverageMutants_Blocks_MeasureTheFilesAsked(t *testing.T) {
	script := absolute(t, filepath.Join(root, "scripts", "coverage-mutants.sh"))
	const three = "STUB_FILES=a.go b.go c+d.go"
	for _, tt := range []struct {
		name  string
		env   []string
		setup string
		code  int
		wants []string
	}{
		{"two a block", []string{three, "MUTANT_BLOCK_FILES=2"}, "", 0, []string{
			"block 1/2: a.go b.go (", `--exclude-files=/ --exclude-files=^(c\+d\.go)$ ./pkg`,
			"block 2/2: c+d.go (", `--exclude-files=^(a\.go|b\.go)$ ./pkg`,
			"block 2 done (", "Block-mode summary for ./pkg (3 file(s) in 2 block(s)):", "Killed: 2, Lived: 0, Not covered: 0",
		}},
		// A leading zero is no octal number.
		{"08 a block", []string{three, "MUTANT_BLOCK_FILES=08"}, "", 0, []string{"block 1/1: a.go b.go c+d.go (", "!--exclude-files=^("}},
		{"files", []string{three, "FILES=pkg/b.go a.go"}, "", 0, []string{"block 1/1: b.go a.go (", `--exclude-files=^(c\+d\.go)$`}},
		{"unknown file", []string{three, "FILES=x.go"}, "", 1, []string{"FILES: x.go is not a non-test .go file of ./pkg"}},
		{"changed", []string{three, "CHANGED=HEAD"}, "touch pkg/b.go pkg/b_test.go pkg/x.go && mkdir pkg/in && touch pkg/in/a.go", 0, []string{
			"files of ./pkg changed against HEAD: b.go\n", "block 1/1: b.go (",
		}},
		{"changed against main", []string{three, "CHANGED=auto"}, "echo '// more' >> pkg/a.go", 0, []string{"changed against main: a.go\n"}},
		{"nothing changed", []string{three, "CHANGED=HEAD"}, "", 0, []string{"no file of ./pkg changed against HEAD; nothing to measure"}},
		{"no such ref", []string{three, "CHANGED=none"}, "", 1, []string{"CHANGED=none: no git ref none"}},
		{"no verdict", []string{three, "MUTANT_BLOCK_FILES=2", "STUB_GREMLINS=19"}, "", 19, []string{
			"block 1: no mutant reached a verdict (exit 19)", "block 2: no mutant reached a verdict (exit 19)", "Block-mode summary",
		}},
		{"a block fails", []string{three, "MUTANT_BLOCK_FILES=2", "STUB_GREMLINS=3"}, "", 3, []string{"block 1 exited 3", "!block 2/2", "Block-mode summary"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			setup := `git checkout -q -B main && git add -A && git commit -q -m base && eval "$1" && exec bash "$0" ./pkg`
			report := filepath.Join(t.TempDir(), "report.txt")
			env := append([]string{
				"MUTANT_REPORT=" + report, "GIT_AUTHOR_NAME=fixture", "GIT_AUTHOR_EMAIL=fixture@example.com",
				"GIT_COMMITTER_NAME=fixture", "GIT_COMMITTER_EMAIL=fixture@example.com",
			}, tt.env...)
			run := runMutants(t, "unlimited", "", env, "bash", "-c", setup, script, tt.setup)
			checkMutantRun(t, run, tt.code, tt.wants...)
			b, err := os.ReadFile(report)
			if summed := strings.Contains(run.output, "Block-mode summary"); summed != (err == nil && bytes.Contains(b, []byte("Block-mode summary"))) {
				t.Errorf("the summary was printed: %v; the report: %v\n%s", summed, err, b)
			}
			// The report carries the mutants of the blocks that ended well.
			blocks := strings.Count(run.output, " done (")
			if lines := bytes.Count(b, []byte("KILLED CONDITIONALS_NEGATION at a.go:3:1\n")); lines != blocks {
				t.Errorf("the report has %d mutants, want one of each of %d blocks\n%s", lines, blocks, b)
			}
		})
	}
}

// TestCoverageMutantsHand_Verdicts_OnePerMutant gives coverage-mutants-hand.py
// each form of report and each way a mutant's tests end.
func TestCoverageMutantsHand_Verdicts_OnePerMutant(t *testing.T) {
	script := absolute(t, filepath.Join(root, "scripts", "coverage-mutants-hand.py"))
	const lived = "LIVED INVERT_LOGICAL at a.go:1:1\n"
	for _, tt := range []struct {
		name   string
		report string
		env    []string
		args   []string
		code   int
		wants  []string
	}{
		{"text report", "  KILLED ARITHMETIC_BASE at a.go:9:9 in 1s\n" + lived + "NOT COVERED INVERT_NEGATIVES at pkg/a.go:2:3\nother line\n", nil, nil, 0, []string{
			"LIVED INVERT_LOGICAL a.go:1:1\n", "LIVED INVERT_NEGATIVES pkg/a.go:2:3\n", "!ARITHMETIC_BASE", "hand-run: lived 2\n",
		}},
		{
			"JSON report", `{"files":[{"file_name":"a.go","mutations":[{"status":"NOT_COVERED","line":4,"column":5,"type":"ARITHMETIC_BASE"},{"status":"KILLED","line":1,"column":1,"type":"INVERT_LOGICAL"},{}]},{}]}`,
			nil, nil, 0,
			[]string{"LIVED ARITHMETIC_BASE a.go:4:5\n", "hand-run: lived 1\n"},
		},
		{"list", " a.go:7:8:INCREMENT_DECREMENT \n[1]\n", nil, []string{"--jobs", "0"}, 0, []string{"LIVED INCREMENT_DECREMENT a.go:7:8\n", "hand-run: lived 1\n"}},
		{"JSON that is no report", "[1]", nil, nil, 0, []string{"no mutant with status ['LIVED', 'NOT COVERED'] in "}},
		{"other status", "TIMED OUT INVERT_LOGICAL at a.go:1:1\n" + lived, nil, []string{"--status", "timed out, "}, 0, []string{"hand-run: lived 1\n"}},
		{"killed", lived, []string{"STUB_TEST=fails"}, nil, 0, []string{"KILLED INVERT_LOGICAL a.go:1:1\n", "hand-run: killed 1\n"}},
		{"not viable", lived, []string{"STUB_TEST=does not build"}, nil, 0, []string{"NOT VIABLE INVERT_LOGICAL a.go:1:1\n", "hand-run: not viable 1\n"}},
		{"timed out", lived, []string{"STUB_TEST=hangs"}, []string{"--timeout", "1"}, 0, []string{"KILLED INVERT_LOGICAL a.go:1:1  timed out after 1s\n"}},
		{"not applied", lived, []string{"STUB_APPLY=3"}, nil, 0, []string{"NOT APPLIED INVERT_LOGICAL a.go:1:1  apply said so\n"}},
		{"application fails", lived, []string{"STUB_APPLY=1"}, nil, 0, []string{"SKIPPED INVERT_LOGICAL a.go:1:1  apply said so\n", "hand-run: skipped 1\n"}},
		{"no such file", "LIVED INVERT_LOGICAL at none.go:1:1\n", nil, nil, 0, []string{"SKIPPED INVERT_LOGICAL none.go:1:1  none.go\n"}},
		{"file outside", "LIVED INVERT_LOGICAL at ../a.go:1:1\nLIVED INVERT_LOGICAL at /etc/a.go:1:1\n", nil, nil, 0, []string{
			"SKIPPED INVERT_LOGICAL ../a.go:1:1  refusing file name '../a.go': absolute or with ..\n", "refusing file name '/etc/a.go'", "hand-run: skipped 2\n",
		}},
		{"package outside", lived, nil, []string{"--pkg", "../other"}, 2, []string{"--pkg ../other is not inside the module at "}},
		{"transport passes", lived, nil, []string{"--transport"}, 0, []string{"LIVED INVERT_LOGICAL a.go:1:1\n"}},
		{"transport kills", lived, []string{"STUB_TEST=stdio fails"}, []string{"--transport"}, 0, []string{"KILLED INVERT_LOGICAL a.go:1:1  by test/e2e/stdio\n"}},
		{"second transport kills", lived, []string{"STUB_TEST=http fails"}, []string{"--transport"}, 0, []string{"KILLED INVERT_LOGICAL a.go:1:1  by test/e2e/http\n"}},
		{"transport times out", lived, []string{"STUB_TEST=http hangs"}, []string{"--transport", "--timeout", "1"}, 0, []string{"  by test/e2e/http: timed out after 1s\n"}},
		{"transport does not build", lived, []string{"STUB_TEST=stdio does not build"}, []string{"--transport"}, 0, []string{"NOT VIABLE INVERT_LOGICAL a.go:1:1  test/e2e/stdio does not build\n"}},
		{"binary does not build", lived, []string{"STUB_BINARY=1"}, []string{"--transport"}, 0, []string{"NOT VIABLE INVERT_LOGICAL a.go:1:1  the binary does not build\n"}},
		{"binary hangs", lived, []string{"STUB_BINARY=hangs"}, []string{"--transport", "--timeout", "1"}, 0, []string{"NOT VIABLE INVERT_LOGICAL a.go:1:1  the binary's build timed out after 1s\n"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			report := filepath.Join(t.TempDir(), "report")
			if err := os.WriteFile(report, []byte(tt.report), 0o600); err != nil {
				t.Fatal(err)
			}
			run := runMutants(t, "unlimited", "", tt.env, append([]string{"python3", script, "--pkg", "./pkg", "--report", report}, tt.args...)...)
			checkMutantRun(t, run, tt.code, tt.wants...)
		})
	}
	t.Run("linked outside", func(t *testing.T) {
		// The copy leaves links out, so a name that is one is not found there.
		run := runMutants(t, "unlimited", "", nil, "bash", "-c", `ln -s /etc/hostname pkg/link.go && echo link.go:1:1:INVERT_LOGICAL > list && exec python3 "$0" --pkg ./pkg --report list`, script)
		checkMutantRun(t, run, 0, "SKIPPED INVERT_LOGICAL link.go:1:1  link.go\n")
	})
}

// TestCoverageMutantsHand_Internals_HeldToTheirWord runs the parts of
// coverage-mutants-hand.py no whole run reaches: a file that resolves outside
// the scratch copy, a system without the memory limit, and a run the user
// has interrupted.
func TestCoverageMutantsHand_Internals_HeldToTheirWord(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the mutants run in POSIX process groups")
	}
	runPython(t, `
spec = importlib.util.spec_from_file_location("hand", "scripts/coverage-mutants-hand.py")
hand = importlib.util.module_from_spec(spec)
spec.loader.exec_module(hand)
copy, outside = os.path.join(sys.argv[1], "copy"), os.path.join(sys.argv[1], "outside.go")
os.makedirs(os.path.join(copy, "pkg"))
open(outside, "w").close()
os.symlink(outside, os.path.join(copy, "pkg", "a.go"))
try:
    hand.source_path(copy, "pkg", "a.go")
    failures.append("a file outside the copy was accepted")
except ValueError as exc:
    equal("outside", str(exc), "refusing 'a.go': it resolves outside the scratch copy")
os.environ.pop("MUTANT_MEMORY_MAX", None)
platform, sys.platform = sys.platform, "darwin"
expect("darwin", run(hand, call=hand.hold_memory), 0, "no memory ceiling on darwin: MUTANT_MEMORY_MAX relies on Linux to enforce it")
sys.platform = platform
hand.RUNNING.add(2 ** 30)  # a group that has ended since
hand.kill_running()
equal("after an interrupt", hand.run_group(["false"], ".", 1), (1, ""))

# A worker that an interrupt stops before its first mutant takes none.
import types
last = hand.Run(types.SimpleNamespace(jobs=1), copy, "pkg", [], [("a.go", 1, 1, "NEGATION")])
last.stop.set()
last.worker(0)
equal("mutants left", (last.todo.qsize(), last.counts), (1, {}))
last.checker.shutdown()
shutil.rmtree(last.work)
`, t.TempDir())
}

// TestCoverageMutantsHand_Interrupted_LeavesNothing interrupts a run whose
// mutant's tests hang: they are killed, the mutant has no verdict, and the
// scratch copies go.
func TestCoverageMutantsHand_Interrupted_LeavesNothing(t *testing.T) {
	script := absolute(t, filepath.Join(root, "scripts", "coverage-mutants-hand.py"))
	tmp := t.TempDir()
	cmd, log := mutantCommand(t, "unlimited", "", []string{"STUB_TEST=hangs", "TMPDIR=" + tmp},
		"python3", script, "--pkg", "./pkg", "--report", "survivors.txt")
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	// The first call of go test is the one without a mutant.
	deadline := time.Now().Add(time.Minute)
	for {
		if b, err := os.ReadFile(log); err == nil && bytes.Count(b, []byte("go test")) == 2 {
			break
		}
		if time.Now().After(deadline) {
			_ = cmd.Process.Kill()
			t.Fatal("the mutant's tests never started")
		}
		time.Sleep(20 * time.Millisecond)
	}
	if err := cmd.Process.Signal(syscall.SIGINT); err != nil {
		t.Fatal(err)
	}
	_ = cmd.Wait()
	left, err := os.ReadDir(tmp)
	if err != nil {
		t.Fatal(err)
	}
	if code := cmd.ProcessState.ExitCode(); code != 130 || len(left) != 0 ||
		!strings.Contains(out.String(), "interrupted: stopping the tests in progress") || strings.Contains(out.String(), "INVERT_") || strings.Contains(out.String(), "hand-run:") {
		t.Errorf("exit %d, left %v:\n%s", code, left, out.String())
	}
}

// mutatorCase is one mutant to apply: the operator is at the ^ of body, and
// want is the body it leaves, if it is applied.
type mutatorCase struct {
	name, body string
	mutator    string
	want       string
	code       int
}

// check applies the mutant with the program built and holds the file and the
// exit status to the case; a file that is not mutated stays as it was.
func (c mutatorCase) check(t *testing.T, binary string) {
	t.Helper()
	const head = "package p\n\nfunc f(a, b, c int, x, y, z bool) int {\n"
	column := strings.Index(c.body, "^") + 2 // after a tab, counted from 1
	source := head + "\t" + strings.Replace(c.body, "^", "", 1) + "\n}\n"
	path := filepath.Join(t.TempDir(), "p.go")
	if err := os.WriteFile(path, []byte(source), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), binary, path, "4", strconv.Itoa(column), c.mutator)
	out, _ := cmd.CombinedOutput()
	want := source
	if c.code == 0 {
		want = head + "\t" + c.want + "\n}\n"
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if code := cmd.ProcessState.ExitCode(); code != c.code || string(got) != want || (code == 0) != (len(out) == 0) {
		t.Errorf("exit %d, want %d: %s\n%s", code, c.code, out, got)
	}
}

// TestCoverageMutantsHandApply_Mutators_EachOperator builds
// coverage-mutants-hand-apply.go and applies each mutator to an operator it
// replaces: the file is written with the parentheses the new precedence
// needs, and a position with no such operator, a bad argument and a file that
// is not Go are refused, each by its exit status.
func TestCoverageMutantsHandApply_Mutators_EachOperator(t *testing.T) {
	binary := filepath.Join(t.TempDir(), "apply")
	if runtime.GOOS == "windows" {
		binary += ".exe"
	}
	build := exec.CommandContext(t.Context(), "go", "build", "-o", binary, "coverage-mutants-hand-apply.go")
	build.Dir = filepath.Join(root, "scripts")
	if b, err := build.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, b)
	}
	for _, tt := range []mutatorCase{
		{"negation", "return g(a ^== b)", "CONDITIONALS_NEGATION", "return g(a != b)", 0},
		{"boundary", "return g(a ^< b)", "CONDITIONALS_BOUNDARY", "return g(a <= b)", 0},
		{"logical, with parentheses", "return g(x ^&& y && z)", "INVERT_LOGICAL", "return g((x || y) && z)", 0},
		{"second of two", "return g(x && y ^&& z)", "INVERT_LOGICAL", "return g(x && y || z)", 0},
		{"arithmetic", "return a ^+ b", "ARITHMETIC_BASE", "return a - b", 0},
		{"assignment", "a ^%= b", "ARITHMETIC_BASE", "a *= b", 0},
		{"unary", "return ^-a", "INVERT_NEGATIVES", "return +a", 0},
		{"increment", "a^++", "INCREMENT_DECREMENT", "a--", 0},
		{"another operator there", "return a ^+ b", "INVERT_LOGICAL", "", 3},
		{"no operator there", "^return a + b", "ARITHMETIC_BASE", "", 3},
		{"plain assignment", "a ^= b", "ARITHMETIC_BASE", "", 3},
		{"no such mutator", "return a ^+ b", "REMOVE_ALL", "", 1},
		{"not Go", "return ^+", "ARITHMETIC_BASE", "", 1},
	} {
		t.Run(tt.name, func(t *testing.T) { tt.check(t, binary) })
	}
	for name, args := range map[string][]string{
		"no arguments": nil, "no such file": {filepath.Join(t.TempDir(), "none.go"), "1", "1", "ARITHMETIC_BASE"},
		"line": {"p.go", "one", "1", "ARITHMETIC_BASE"}, "column": {"p.go", "1", "one", "ARITHMETIC_BASE"},
	} {
		cmd := exec.CommandContext(t.Context(), binary, args...)
		if out, _ := cmd.CombinedOutput(); cmd.ProcessState.ExitCode() != 1 || len(out) == 0 {
			t.Errorf("%s: exit %d: %s", name, cmd.ProcessState.ExitCode(), out)
		}
	}
}
