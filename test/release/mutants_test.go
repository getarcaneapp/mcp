// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

package release

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/testutil/gitfixture"
)

// gibibyte in kibibytes, the unit of ulimit -v.
const gibibyte = 1 << 20

// The stand-ins for go and gremlins answer what the two scripts ask of them
// and log the address space each call may use. The STUB_ variables change an
// answer: the package go list names, how go test ends (STUB_TEST, for every
// package or for the transport module it names), what the binary's build and
// the mutant's application give, and gremlins' exit status. The run by hand
// tests a copy without a mutant first, in a directory named clean: STUB_CLEAN
// is what STUB_TEST is for the others. STUB_INTERRUPT_AT is the call of go
// test that interrupts the script and waits, with its process in STUB_PID.
const (
	stubGo = `#!/usr/bin/env bash
printf 'go %s\t%s\n' "$1" "$(ulimit -Sv)" >>"$STUB_LOG"
tests=${STUB_TEST:-} binary=${STUB_BINARY:-0}
if [[ "$PWD" == */clean ]]; then tests=${STUB_CLEAN:-} binary=0; fi
case "$1 $2" in
"env GOROOT") echo /nowhere ;;
"list -m") echo "$STUB_MODULE" ;;
"list -e") printf '%s\n%s/pkg\n%s\n%s\n%s\n' "${STUB_NAME:-pkg}" "$STUB_MODULE" "${STUB_TESTS:-1 0}" "${STUB_FILES:-a.go}" "${STUB_LIST_ERROR:-}" ;;
"build -o") printf '#!/bin/sh\necho "apply said so" >&2\nexit %s\n' "${STUB_APPLY:-0}" >"$3" && chmod +x "$3" ;;
"build -trimpath") if [[ "$binary" == hangs ]]; then exec sleep 60; fi; exit "$binary" ;;
"test "*)
  if [ "$(grep -c '^go test' "$STUB_LOG")" = "${STUB_INTERRUPT_AT:-}" ]; then
    echo $$ >"$STUB_PID" && kill -INT "$PPID" && exec sleep 60
  fi
  sleep 0.05
  case "$tests:$*" in
  fails:* | "stdio fails:"*stdioe2e* | "http fails:"*httpe2e*) exit 1 ;;
  "does not build:"* | "stdio does not build:"*stdioe2e*) echo "FAIL pkg [build failed]"; exit 1 ;;
  hangs:* | "http hangs:"*httpe2e*) exec sleep 60 ;;
  esac
  ;;
esac
`
	stubGremlins = `#!/usr/bin/env bash
printf 'gremlins\t%s\n' "$(ulimit -Sv)" >>"$STUB_LOG"
echo "stand-in gremlins $*"
echo "      KILLED CONDITIONALS_NEGATION at a.go:3:1"
exit "${STUB_GREMLINS:-0}"
`
)

// mutantRun is one run of a mutation script against the stand-ins.
type mutantRun struct {
	output string
	ok     bool
	code   int                 // the exit status
	calls  map[string][]string // the limits each command ran under, in order
	n      int
}

// mutantCommand prepares the run of a mutation script in a small module, by
// command, with env added and under the soft address-space limit inherited
// (in KiB, or "unlimited"), and returns the file the stand-ins log to too.
// kernel, if not empty, is what uname answers.
func mutantCommand(t *testing.T, inherited, kernel string, env []string, command ...string) (cmd *exec.Cmd, log string) {
	t.Helper()
	if runtime.GOOS != "linux" {
		t.Skip("the scripts set the ceiling on Linux alone")
	}
	for _, tool := range []string{"bash", "python3", "git", "tar"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skip(tool + " is not on PATH")
		}
	}
	gitfixture.Isolate(t)
	bin, module := t.TempDir(), t.TempDir()
	log = filepath.Join(bin, "calls.log")
	files := map[string]string{
		filepath.Join(bin, "go"):               stubGo,
		filepath.Join(bin, "gremlins"):         stubGremlins,
		filepath.Join(module, "go.mod"):        "module example.org/m\n",
		filepath.Join(module, "pkg", "a.go"):   "package pkg\n",
		filepath.Join(module, "survivors.txt"): "LIVED CONDITIONALS_NEGATION at a.go:1:1\nERRORED CONDITIONALS_NEGATION at a.go:2:1\nSKIPPED CONDITIONALS_NEGATION at a.go:3:1\n",
	}
	if kernel != "" {
		files[filepath.Join(bin, "uname")] = "#!/bin/sh\necho " + kernel + "\n"
	}
	if err := os.Mkdir(filepath.Join(module, "pkg"), 0o750); err != nil {
		t.Fatal(err)
	}
	for name, content := range files {
		if err := os.WriteFile(name, []byte(content), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	gitIn(t, module, "init", "-q")
	args := append([]string{"-c", `ulimit -Sv "$1" && shift && exec "$@"`, "limited", inherited}, command...)
	cmd = exec.CommandContext(t.Context(), "bash", args...)
	cmd.Dir = module
	cmd.Env = slices.DeleteFunc(os.Environ(), func(v string) bool {
		name, _, _ := strings.Cut(v, "=")
		return strings.HasPrefix(name, "MUTANT_") || slices.Contains([]string{"GREMLINS_FLAGS", "TAGS", "FILES", "CHANGED"}, name)
	})
	cmd.Env = append(cmd.Env, "PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"),
		"STUB_LOG="+log, "STUB_MODULE="+module, "MUTANT_MIN_FREE_GB=0")
	cmd.Env = append(cmd.Env, env...)
	return cmd, log
}

// runMutants runs mutantCommand's command to its end.
func runMutants(t *testing.T, inherited, kernel string, env []string, command ...string) mutantRun {
	t.Helper()
	cmd, log := mutantCommand(t, inherited, kernel, env, command...)
	out, err := cmd.CombinedOutput()
	run := mutantRun{output: string(out), ok: err == nil, code: cmd.ProcessState.ExitCode(), calls: map[string][]string{}}
	b, err := os.ReadFile(log)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	for line := range strings.Lines(string(b)) {
		name, limit, _ := strings.Cut(strings.TrimSpace(line), "\t")
		run.calls[name] = append(run.calls[name], limit)
		run.n++
	}
	return run
}

// mutationScripts are the commands that run mutants, the stand-in that runs
// one under each, and how often it runs for one mutant.
func mutationScripts(t *testing.T) map[string]struct {
	command []string
	mutant  string
	runs    int
} {
	t.Helper()
	scripts, err := filepath.Abs(filepath.Join(root, "scripts"))
	if err != nil {
		t.Fatal(err)
	}
	type script = struct {
		command []string
		mutant  string
		runs    int
	}
	return map[string]script{
		"whole package": {[]string{"bash", filepath.Join(scripts, "coverage-mutants.sh"), "./pkg"}, "gremlins", 1},
		"block mode":    {[]string{"env", "FILES=a.go", "bash", filepath.Join(scripts, "coverage-mutants.sh"), "./pkg"}, "gremlins", 1},
		"by hand":       {[]string{"python3", filepath.Join(scripts, "coverage-mutants-hand.py"), "--pkg", "./pkg", "--report", "survivors.txt"}, "go test", 2},
	}
}

// TestCoverageMutantsHand_FailingSuite_Refused: a package whose tests fail
// without any mutant would show every mutant KILLED, so none is run.
func TestCoverageMutantsHand_FailingSuite_Refused(t *testing.T) {
	command := mutationScripts(t)["by hand"].command
	for clean, tt := range map[string]struct {
		args   []string
		runs   int
		reason string
	}{
		"fails":       {nil, 1, "the tests of ./pkg fail"},
		"hangs":       {[]string{"--timeout", "1"}, 1, "the tests of ./pkg do not end in 1s"},
		"stdio fails": {[]string{"--transport"}, 2, "the transport modules fail (by test/e2e/stdio)"},
	} {
		run := runMutants(t, "unlimited", "", []string{"STUB_CLEAN=" + clean}, append(slices.Clone(command), tt.args...)...)
		// Its last line is the one a part of conditions.yml reports.
		last := "\nwithout any mutant " + tt.reason + ", so every mutant would read KILLED; refusing to run them\n"
		if run.code != 1 || len(run.calls["go test"]) != tt.runs || !strings.HasSuffix(run.output, last) || strings.Contains(run.output, "KILLED CONDITIONALS_NEGATION") {
			t.Errorf("%s: exit status %d after %d runs of the tests:\n%s", clean, run.code, len(run.calls["go test"]), run.output)
		}
	}
}

// TestCoverageMutantsHand_Interrupted_LeavesNoTestRunning interrupts the
// script while the tests run, first without a mutant and then on one: they
// run in a session of their own, so only the script can end them.
func TestCoverageMutantsHand_Interrupted_LeavesNoTestRunning(t *testing.T) {
	// A process started in the background may have inherited an interrupt it
	// ignores.
	command := append([]string{"env", "--default-signal=INT"}, mutationScripts(t)["by hand"].command...)
	for at, during := range []string{"the run without a mutant", "a mutant"} {
		t.Run(during, func(t *testing.T) {
			pidFile := filepath.Join(t.TempDir(), "pid")
			run := runMutants(t, "unlimited", "", []string{"STUB_INTERRUPT_AT=" + strconv.Itoa(at+1), "STUB_PID=" + pidFile}, command...)
			if run.ok || len(run.calls["go test"]) != at+1 || !strings.Contains(run.output, "interrupted: ") {
				t.Fatalf("passed %v after %d runs of the tests:\n%s", run.ok, len(run.calls["go test"]), run.output)
			}
			pid, err := os.ReadFile(pidFile)
			if err != nil {
				t.Fatal(err)
			}
			// kill -0 fails when there is no such process.
			if exec.CommandContext(t.Context(), "bash", "-c", `kill -0 "$1"`, "alive", strings.TrimSpace(string(pid))).Run() == nil {
				t.Errorf("the tests still run as process %s", pid)
			}
		})
	}
}

// TestCoverageMutantsHand_ErroredMutant_IsRun: the statuses that are no
// verdict are read from gremlins' text report like the others.
func TestCoverageMutantsHand_ErroredMutant_IsRun(t *testing.T) {
	script := mutationScripts(t)["by hand"]
	for status, at := range map[string]string{"ERRORED": "a.go:2:1", "SKIPPED": "a.go:3:1"} {
		run := runMutants(t, "unlimited", "", nil, append(slices.Clone(script.command), "--status", status)...)
		if !run.ok || !strings.Contains(run.output, "LIVED CONDITIONALS_NEGATION "+at+"\n") || !strings.Contains(run.output, "hand-run: lived 1\n") {
			t.Errorf("%s: passed %v:\n%s", status, run.ok, run.output)
		}
	}
}

// TestCoverageMutants_Memory_HeldToTheCeiling runs each way of running
// mutants: one that allocates without end must fail its test before it takes
// the memory of the machine, which its deadline does not prevent. A tighter
// limit the run inherited is never raised.
func TestCoverageMutants_Memory_HeldToTheCeiling(t *testing.T) {
	for name, script := range mutationScripts(t) {
		for _, tt := range []struct {
			name, inherited string
			env             []string
			want            string
		}{
			{name: "default", inherited: "unlimited", want: strconv.Itoa(8 * gibibyte)},
			{name: "set", inherited: "unlimited", env: []string{"MUTANT_MEMORY_MAX=5"}, want: strconv.Itoa(5 * gibibyte)},
			{name: "none", inherited: "unlimited", env: []string{"MUTANT_MEMORY_MAX=0"}, want: "unlimited"},
			{name: "looser inherited", inherited: strconv.Itoa(16 * gibibyte), want: strconv.Itoa(8 * gibibyte)},
			{name: "tighter inherited", inherited: strconv.Itoa(6 * gibibyte), want: strconv.Itoa(6 * gibibyte)},
		} {
			t.Run(name+"/"+tt.name, func(t *testing.T) {
				run := runMutants(t, tt.inherited, "", tt.env, script.command...)
				if !run.ok {
					t.Fatalf("the run failed:\n%s", run.output)
				}
				// By hand, the first run is the one without a mutant.
				want := slices.Repeat([]string{tt.want}, script.runs)
				if got := run.calls[script.mutant]; !slices.Equal(got, want) {
					t.Errorf("mutants ran under %q, want %q\n%s", got, want, run.output)
				}
				checkBaselineLimit(t, script.mutant, run, tt.inherited)
			})
		}
	}
}

// checkBaselineLimit holds the baseline of gremlins, the only runner of mutants
// that has one, to the caller's limit: it runs no mutant.
func checkBaselineLimit(t *testing.T, mutant string, run mutantRun, inherited string) {
	t.Helper()
	capped := func(limit string) bool { return limit != inherited }
	if mutant == "gremlins" && slices.ContainsFunc(run.calls["go test"], capped) {
		t.Errorf("the baseline ran under %q, want %q", run.calls["go test"], inherited)
	}
}

// TestCoverageMutants_MemoryValue_Refused: a value the shell would read as
// another number, or not at all, stops the run before any go command.
func TestCoverageMutants_MemoryValue_Refused(t *testing.T) {
	scripts := mutationScripts(t)
	for _, name := range []string{"whole package", "by hand"} {
		for _, value := range []string{"8G", "1.5", "-1", "08", "00", "1048577", "99999999999999999999"} {
			t.Run(name+"/"+value, func(t *testing.T) {
				run := runMutants(t, "unlimited", "", []string{"MUTANT_MEMORY_MAX=" + value}, scripts[name].command...)
				if run.ok || run.n != 0 || !strings.Contains(run.output, "MUTANT_MEMORY_MAX="+value+" is not") {
					t.Errorf("passed %v after %d calls:\n%s", run.ok, run.n, run.output)
				}
			})
		}
	}
}

// TestCoverageMutants_AnotherKernel_SaysThereIsNoCeiling: elsewhere the limit
// may be accepted and never enforced, so the run does not claim one.
func TestCoverageMutants_AnotherKernel_SaysThereIsNoCeiling(t *testing.T) {
	run := runMutants(t, "unlimited", "Darwin", nil, mutationScripts(t)["whole package"].command...)
	if got := run.calls["gremlins"]; !run.ok || len(got) != 1 || got[0] != "unlimited" || !strings.Contains(run.output, "no memory ceiling on Darwin") {
		t.Errorf("passed %v, limits %q:\n%s", run.ok, got, run.output)
	}
}
