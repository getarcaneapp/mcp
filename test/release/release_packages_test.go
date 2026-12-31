// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

package release

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"go.yaml.in/yaml/v3"
)

const (
	// compiledTool is where a job leaves the release tool it compiles.
	compiledTool = `"$RUNNER_TEMP/release_packages"`
	compileTool  = "go build -trimpath -o " + compiledTool + " ./cmd/release_packages"
)

// runsTool says whether a step runs a subcommand of the compiled release tool.
func runsTool(s step, subcommand string) bool {
	return strings.Contains(s.Run, compiledTool+" "+subcommand+" ")
}

// TestReleaseTool_Jobs_CompileItThemselves holds every job that uses
// cmd/release_packages to compiling it from its own checkout, before it
// downloads anything and without a cache: what the tool builds is uploaded,
// and what it says of the published files lets the announcements go out. The
// jobs hold no credential, so cmd/audit_workflow_pins, which refuses a cache
// where there is one, says nothing about them (D44).
//
// The three jobs are all there are. One that can upload or announce never
// runs the tool.
func TestReleaseTool_Jobs_CompileItThemselves(t *testing.T) {
	files, err := filepath.Glob(filepath.Join(root, ".github", "workflows", "*.yml"))
	if err != nil || len(files) == 0 {
		t.Fatalf("workflows: %v (%v)", files, err)
	}
	var using []string
	for _, file := range files {
		var wf struct {
			surroundings `yaml:",inline"`
			Jobs         map[string]toolJob `yaml:"jobs"`
		}
		load(t, filepath.Join(".github", "workflows", filepath.Base(file)), &wf)
		for name, job := range wf.Jobs {
			if job.usesTool() {
				using = append(using, filepath.Base(file)+" "+name)
				checkToolJob(t, name, job)
				for _, problem := range wf.problems() {
					t.Errorf("%s: its workflow %s", name, problem)
				}
			}
		}
	}
	slices.Sort(using)
	if want := []string{"publish-nuget.yml nuget", "publish-pypi.yml pypi", "release.yml verify-published"}; !slices.Equal(using, want) {
		t.Errorf("the release tool is used by %q, want %q", using, want)
	}
}

// surroundings are what a workflow or a job gives to all of its steps.
type surroundings struct {
	Env       map[string]string `yaml:"env"`
	Defaults  any               `yaml:"defaults"`
	Container any               `yaml:"container"`
}

// changesPrograms is a variable that says which program runs, or how Go
// compiles one: GOFLAGS, GO_EXTLINK_ENABLED, CGO_CFLAGS, PATH, BASH_ENV. The
// GORELEASER_VERSION of release.yml is none: Go has no name like it.
var changesPrograms = regexp.MustCompile(`(?i)^(GO[A-Z0-9]*|GO_.*|CGO_.*|PATH|BASH_ENV|ENV|LD_.*)$`)

// problems is what in the surroundings could change the tool as it is
// compiled, though its three steps are right.
func (s surroundings) problems() (problems []string) {
	for name := range s.Env {
		if changesPrograms.MatchString(name) {
			problems = append(problems, "sets "+name)
		}
	}
	if s.Defaults != nil {
		problems = append(problems, "has defaults for its steps")
	}
	if s.Container != nil {
		problems = append(problems, "runs in a container")
	}
	return problems
}

// toolJob is a job of any workflow, as far as its use of the tool goes.
type toolJob struct {
	surroundings `yaml:",inline"`
	Permissions  any    `yaml:"permissions"`
	Environment  any    `yaml:"environment"`
	Steps        []step `yaml:"steps"`
}

func (j toolJob) usesTool() bool {
	return slices.ContainsFunc(j.Steps, func(s step) bool { return strings.Contains(s.Run, "release_packages") })
}

// checkToolJob holds a job that uses the tool to a token that only reads, no
// environment, and toolProblems.
func checkToolJob(t *testing.T, name string, job toolJob) {
	t.Helper()
	permissions, _ := job.Permissions.(map[string]any)
	if len(permissions) != 1 || permissions["contents"] != "read" || job.Environment != nil {
		t.Errorf("%s: permissions %v, environment %v: contents: read alone, and no environment", name, job.Permissions, job.Environment)
	}
	for _, problem := range slices.Concat(job.problems(), toolProblems(job.Steps)) {
		t.Errorf("%s: %s", name, problem)
	}
}

// toolProblems is what is wrong with how a job gets the release tool: its
// first three steps are the checkout, Go without a cache and the build, and no
// other step puts a program in its place.
func toolProblems(steps []step) (problems []string) {
	if len(steps) < 4 {
		return []string{"it has no step after the checkout, Go and the build of the tool"}
	}
	checkout, toolchain, build := steps[0], steps[1], steps[2]
	if !strings.HasPrefix(checkout.Uses, "actions/checkout@") || checkout.If != "" ||
		len(checkout.With) != 1 || checkout.With["persist-credentials"] != "false" {
		problems = append(problems, "the first step is not a plain checkout of its own commit")
	}
	if !strings.HasPrefix(toolchain.Uses, "actions/setup-go@") || toolchain.If != "" ||
		len(toolchain.With) != 2 || toolchain.With["go-version-file"] != "go.mod" || toolchain.With["cache"] != "false" {
		problems = append(problems, "the second step is not setup-go with the Go of go.mod and cache: false")
	}
	if build.Run != compileTool || build.If != "" || build.Shell != "" || build.WorkingDirectory != "" || len(build.Env) != 0 {
		problems = append(problems, "the third step is not "+compileTool)
	}
	for _, s := range steps[3:] {
		if strings.HasPrefix(s.Uses, "actions/cache") || strings.HasPrefix(s.Uses, "actions/setup-") {
			problems = append(problems, "after the build it uses "+s.Uses)
		}
		if strings.Contains(strings.ReplaceAll(s.Run, compiledTool+" ", ""), "release_packages") {
			problems = append(problems, "the step "+s.Name+" does more with the tool than run it")
		}
	}
	return problems
}

// TestToolProblems_OtherWays_Refused gives toolProblems the ways a job must
// not get the tool.
func TestToolProblems_OtherWays_Refused(t *testing.T) {
	good := func() []step {
		return []step{
			{Uses: "actions/checkout@x", With: map[string]string{"persist-credentials": "false"}},
			{Uses: "actions/setup-go@x", With: map[string]string{"go-version-file": "go.mod", "cache": "false"}},
			{Run: compileTool},
			{Uses: "actions/download-artifact@x"},
			{Name: "use", Run: compiledTool + " build-pypi --out dist/pypi"},
		}
	}
	if problems := toolProblems(good()); len(problems) != 0 {
		t.Errorf("a good job: %q", problems)
	}
	for name, change := range map[string]func(steps []step) []step{
		"no use":             func(steps []step) []step { return steps[:3] },
		"another checkout":   func(steps []step) []step { steps[0].With["ref"] = "main"; return steps },
		"a cache":            func(steps []step) []step { steps[1].With["cache"] = "true"; return steps },
		"the default cache":  func(steps []step) []step { delete(steps[1].With, "cache"); return steps },
		"another Go":         func(steps []step) []step { steps[1].With["go-version-file"] = "go.work"; return steps },
		"built later":        func(steps []step) []step { steps[2], steps[3] = steps[3], steps[2]; return steps },
		"built sometimes":    func(steps []step) []step { steps[2].If = "always()"; return steps },
		"built another way":  func(steps []step) []step { steps[2].Env = map[string]string{"GOFLAGS": "-overlay=x"}; return steps },
		"another shell":      func(steps []step) []step { steps[2].Shell = "bash dist/x {0}"; return steps },
		"a cache by name":    func(steps []step) []step { steps[3].Uses = "actions/cache/restore@x"; return steps },
		"put in its place":   func(steps []step) []step { steps[4].Run = `cp dist/x "$RUNNER_TEMP/release_packages"`; return steps },
		"built in its place": func(steps []step) []step { steps[4].Run = "go run ./cmd/release_packages build-pypi"; return steps },
	} {
		if problems := toolProblems(change(good())); len(problems) == 0 {
			t.Errorf("%s: no problem", name)
		}
	}
}

// TestSurroundings_ChangeTheTool_Refused reads what stands around the steps,
// of a workflow and of a job, as YAML has it.
func TestSurroundings_ChangeTheTool_Refused(t *testing.T) {
	for text, want := range map[string]string{
		"": "",
		"env: {VERSION: '1', DOTNET_NOLOGO: '1', GORELEASER_VERSION: v2, ALGOL: x}": "",
		"env: {GO_EXTLINK_ENABLED: '1'}":                                            "sets GO_EXTLINK_ENABLED",
		"env: {GOFLAGS: -overlay=x}":                                                "sets GOFLAGS",
		"env: {GOTOOLCHAIN: go1.1}":                                                 "sets GOTOOLCHAIN",
		"env: {CGO_CFLAGS: x}":                                                      "sets CGO_CFLAGS",
		"env: {PATH: dist}":                                                         "sets PATH",
		"env: {Path: dist}":                                                         "sets Path",
		"env: {BASH_ENV: dist/x}":                                                   "sets BASH_ENV",
		"env: {LD_PRELOAD: dist/x}":                                                 "sets LD_PRELOAD",
		"defaults: {run: {shell: 'bash x {0}'}}":                                    "has defaults for its steps",
		"defaults: {run: {working-directory: x}}":                                   "has defaults for its steps",
		"container: golang":                                                         "runs in a container",
		"container: {image: golang, options: -v}":                                   "runs in a container",
	} {
		var workflow struct {
			surroundings `yaml:",inline"`
		}
		var job toolJob
		for _, to := range []any{&workflow, &job} {
			if err := yaml.Unmarshal([]byte(text), to); err != nil {
				t.Fatal(err)
			}
		}
		if got := strings.Join(workflow.problems(), ", "); got != want {
			t.Errorf("a workflow with %q: %q, want %q", text, got, want)
		}
		if got := strings.Join(job.problems(), ", "); got != want {
			t.Errorf("a job with %q: %q, want %q", text, got, want)
		}
	}
}

// fakeRelease is a release of stand-in assets, with every package built by
// the program that builds it in a release, and served by
// scripts/fake_registries.py.
type fakeRelease struct {
	tool, assets, packages string
	args                   []string // what points verify-published at it
	npm                    bool     // whether it has the npm packages
}

// output runs a program from the root of the repository, as the workflows do.
func output(t *testing.T, name string, args ...string) (string, error) {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), name, args...)
	cmd.Dir = root
	cmd.Env = append(os.Environ(), "PYTHONDONTWRITEBYTECODE=1", "npm_config_cache="+t.TempDir(), "npm_config_update_notifier=false")
	b, err := cmd.CombinedOutput()
	return string(b), err
}

// succeed is output of a program that must not fail.
func succeed(t *testing.T, name string, args ...string) {
	t.Helper()
	if out, err := output(t, name, args...); err != nil {
		t.Fatalf("%s %v: %v\n%s", name, args, err, out)
	}
}

// buildFakeRelease compiles the release tool, builds and validates the
// packages of every channel and serves them.
func buildFakeRelease(t *testing.T, python string) fakeRelease {
	t.Helper()
	version := versionFile(t)
	f := fakeRelease{tool: filepath.Join(t.TempDir(), "release_packages"), assets: writeAssets(t, standIns(t)), packages: t.TempDir()}
	if runtime.GOOS == "windows" {
		f.tool += ".exe"
	}
	succeed(t, "go", "build", "-o", f.tool, "./cmd/release_packages")
	// The provenance asset as a rehearsal writes it (unsigned statements of
	// the same subjects), served beside the assets as the release serves it.
	succeed(t, python, "scripts/release_provenance.py", "write", f.assets)
	wheels, nupkgs := filepath.Join(f.packages, "pypi", "wheels"), filepath.Join(f.packages, "nuget", "packages")
	for _, channel := range []string{"pypi", "nuget"} {
		out := filepath.Join(f.packages, channel)
		succeed(t, f.tool, "build-"+channel, "--binaries", f.assets, "--version", version, "--out", out)
		succeed(t, f.tool, "validate-"+channel, out, "--version", version, "--binaries", f.assets)
	}
	serve := []string{"scripts/fake_registries.py", "--release", f.assets, "--pypi", wheels, "--nuget", nupkgs, "--sign-nuget"}
	f.args = []string{"--retry-budget", "0", "--wheels-sha256", sumsFile(t, wheels), "--packages-sha256", sumsFile(t, nupkgs)}
	// Windows has no execute bits, so validate-npm.mjs refuses every
	// stand-in package there (see TestNPMScripts_StandInBinaries_BuildAndValidate);
	// the npm channel is then verified with --skip-npm, as on a host without
	// Node. The release packs and verifies on Linux.
	_, noNode := exec.LookPath("node")
	_, noNPM := exec.LookPath("npm")
	if f.npm = noNode == nil && noNPM == nil && runtime.GOOS != "windows"; f.npm {
		out := filepath.Join(f.packages, "npm")
		succeed(t, "node", "scripts/build-npm.mjs", "--binaries", f.assets, "--version", version, "--out", out)
		succeed(t, "node", "scripts/validate-npm.mjs", out, "--version", version)
		serve = append(serve, "--npm", filepath.Join(out, "tarballs"))
		f.args = append(f.args, "--npm-sha256", sumsFile(t, filepath.Join(out, "tarballs")))
	} else {
		f.args = append(f.args, "--skip-npm")
	}
	base := serveRelease(t, python, serve)
	for _, channel := range []string{"release", "npm", "pypi", "nuget"} {
		f.args = append(f.args, "--"+channel+"-url", base+"/"+channel)
	}
	return f
}

// serveRelease starts scripts/fake_registries.py and returns its address.
func serveRelease(t *testing.T, python string, args []string) string {
	t.Helper()
	server := exec.CommandContext(t.Context(), python, args...)
	server.Dir = root
	server.Env = append(os.Environ(), "PYTHONDONTWRITEBYTECODE=1")
	stdout, err := server.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	// When the test ends, the server gets an interrupt, so that Python exits
	// normally (and can write its coverage data). It is killed after 10 s, or
	// at once on Windows, which has no such signal.
	if runtime.GOOS != "windows" {
		server.Cancel = func() error { return server.Process.Signal(os.Interrupt) }
		server.WaitDelay = 10 * time.Second
	}
	if startErr := server.Start(); startErr != nil {
		t.Fatal(startErr)
	}
	t.Cleanup(func() { _ = server.Wait() })
	base, err := bufio.NewReader(stdout).ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(base)
}

// sumsFile writes the digests of the files in dir, as the job that validated
// them hands them on.
func sumsFile(t *testing.T, dir string) string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var sums strings.Builder
	for _, e := range entries {
		data, readErr := os.ReadFile(filepath.Join(dir, e.Name()))
		if readErr != nil {
			t.Fatal(readErr)
		}
		digest := sha256.Sum256(data)
		fmt.Fprintf(&sums, "%s  %s\n", hex.EncodeToString(digest[:]), e.Name())
	}
	path := filepath.Join(t.TempDir(), "handed.sha256")
	if writeErr := os.WriteFile(path, []byte(sums.String()), 0o600); writeErr != nil {
		t.Fatal(writeErr)
	}
	return path
}

// TestReleasePackages_FakeRegistries_EveryChannelHeld is a rehearsal's end:
// the compiled tool, the npm scripts and release_provenance.py build a release
// of stand-in binaries, and verify-published reads it back. A checksums.txt
// that names another binary is reported in every channel that ships it. What
// else verify-published refuses is tested in cmd/release_packages.
func TestReleasePackages_FakeRegistries_EveryChannelHeld(t *testing.T) {
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 is not on PATH")
	}
	f := buildFakeRelease(t, python)
	verify := func(checksums string) (string, error) {
		return output(t, f.tool, append([]string{"verify-published", versionFile(t), checksums}, f.args...)...)
	}
	checksums := filepath.Join(f.assets, "checksums.txt")
	out, err := verify(checksums)
	if err != nil || !strings.Contains(out, "every channel serves what the release signed") {
		t.Fatalf("a faithful release: %v\n%s", err, out)
	}
	for handed, want := range map[string]int{"publish-npm": 7, "publish-pypi": 6, "publish-nuget": 7} {
		if handed == "publish-npm" && !f.npm {
			want = 0
		}
		if got := strings.Count(out, " is the file "+handed+" validated"); got != want {
			t.Errorf("%d packages are the ones %s validated, want %d:\n%s", got, handed, want, out)
		}
	}

	data, err := os.ReadFile(checksums)
	if err != nil {
		t.Fatal(err)
	}
	other := regexp.MustCompile(`(?m)^[0-9a-f]{64}( {2}arcane-mcp-linux-arm64)$`).ReplaceAll(data, []byte(strings.Repeat("0", 64)+"$1"))
	swapped := filepath.Join(t.TempDir(), "checksums.txt")
	if writeErr := os.WriteFile(swapped, other, 0o600); writeErr != nil {
		t.Fatal(writeErr)
	}
	out, err = verify(swapped)
	if err == nil {
		t.Fatalf("a swapped binary passed:\n%s", out)
	}
	channels := []string{"release: ", "pypi linux-arm64: ", "nuget jmrplens-arcane-mcp.linux-arm64: "}
	if f.npm {
		channels = append(channels, "npm linux-arm64: ")
	}
	for _, channel := range channels {
		if !regexp.MustCompile(channel + `.*but the signed checksums\.txt says arcane-mcp-linux-arm64 is 0{64}`).MatchString(out) {
			t.Errorf("the swap is not reported for %q:\n%s", channel, out)
		}
	}
}
