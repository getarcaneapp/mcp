// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

package release

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// shellRun is one run of a shell script against stand-ins.
type shellRun struct {
	output string
	code   int
	log    string // what the stand-ins appended to $STUB_LOG
}

// runShell runs a script in dir with the stand-ins first on PATH, so it calls
// no docker, registry or network of the machine's, and with nothing else of
// the environment but the tools' own directories and env.
func runShell(t *testing.T, stubs map[string]string, env []string, dir, script string, args ...string) shellRun {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the stand-ins are shell scripts")
	}
	for _, tool := range []string{"bash", "jq"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skip(tool + " is not on PATH")
		}
	}
	bin := t.TempDir()
	writeExecutables(t, bin, stubs)
	log := filepath.Join(bin, "calls.log")
	cmd := exec.CommandContext(t.Context(), "bash", append([]string{script}, args...)...)
	cmd.Dir = dir
	cmd.Env = []string{"PATH=" + bin + string(os.PathListSeparator) + os.Getenv("PATH"), "HOME=" + os.Getenv("HOME"), "TMPDIR=" + t.TempDir(), "STUB_LOG=" + log}
	for _, name := range []string{"GOCACHE", "GOMODCACHE", "GOPATH", "GOTOOLCHAIN", "GOFLAGS"} {
		if v := os.Getenv(name); v != "" {
			cmd.Env = append(cmd.Env, name+"="+v)
		}
	}
	cmd.Env = append(cmd.Env, env...)
	out, err := cmd.CombinedOutput()
	if cmd.ProcessState == nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(log)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return shellRun{output: string(out), code: cmd.ProcessState.ExitCode(), log: string(b)}
}

// check holds a run to its exit status and to texts of its output.
func (r shellRun) check(t *testing.T, code int, texts ...string) {
	t.Helper()
	if r.code != code {
		t.Errorf("exit %d, want %d", r.code, code)
	}
	for _, text := range texts {
		if !strings.Contains(r.output, text) {
			t.Errorf("the output lacks %q", text)
		}
	}
	if t.Failed() {
		t.Logf("output:\n%s\ncalls:\n%s", r.output, r.log)
	}
}

// TestPublishNPM_StandInRegistry_PublishesWhatIsMissing runs publish-npm.sh
// with a stand-in npm: every package in the manifest's order, a version the
// registry already has skipped, and nothing published in a dry run or from a
// directory that is not the version's.
func TestPublishNPM_StandInRegistry_PublishesWhatIsMissing(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node is not on PATH")
	}
	script := absolute(t, filepath.Join(root, "scripts", "publish-npm.sh"))
	npm := map[string]string{"npm": `#!/bin/sh
echo "npm $*" >>"$STUB_LOG"
[ "$1 $2" != "view p2@1.2.3" ] || echo 1.2.3
`}
	built := func(packages int, version string) string {
		dir := t.TempDir()
		files := map[string]string{}
		var list []string
		for i := range packages {
			list = append(list, fmt.Sprintf(`{"dir":"p%d"}`, i))
			files[fmt.Sprintf("p%d/package.json", i)] = fmt.Sprintf(`{"name":"p%d","version":%q}`, i, version)
		}
		files["manifest.json"] = `{"version":"1.2.3","packages":[` + strings.Join(list, ",") + `]}`
		writeExecutables(t, dir, files)
		return dir
	}
	complete := built(7, "1.2.3")
	for _, tt := range []struct {
		name string
		dir  string
		args []string
		code int
		out  string
		logs []string
	}{
		{"publishes", complete, []string{"1.2.3", "--tag", "latest", "--provenance"}, 0, "p2@1.2.3 is already published; skipped", []string{
			"npm view p0@1.2.3 version", "npm publish " + complete + "/p0 --access public --ignore-scripts --tag latest --provenance",
			"npm view p1@1.2.3 version", "npm publish " + complete + "/p1 --access public --ignore-scripts --tag latest --provenance", "npm view p2@1.2.3 version",
		}},
		{"no tag", complete, []string{"1.2.3"}, 0, "npm: 7 packages at 1.2.3", []string{"npm view p0@1.2.3 version", "npm publish " + complete + "/p0 --access public --ignore-scripts"}},
		{"dry run", complete, []string{"1.2.3", "--dry-run"}, 0, "dry run: p6@1.2.3", []string{"npm pack --dry-run --ignore-scripts " + complete + "/p0"}},
		{"tag without a name", complete, []string{"1.2.3", "--tag", "--dry-run"}, 2, "--tag needs a dist-tag", nil},
		{"unknown option", complete, []string{"1.2.3", "--force"}, 2, "unknown option: --force", nil},
		{"nothing built", t.TempDir(), []string{"1.2.3"}, 1, "manifest.json not found: run scripts/build-npm.mjs first", nil},
		{"another version", complete, []string{"1.2.4"}, 1, "holds version 1.2.3, not 1.2.4", nil},
		{"six packages", built(6, "1.2.3"), []string{"1.2.3"}, 1, "lists 6 packages, not 7", nil},
		{"a package of another version", built(7, "1.2.4"), []string{"1.2.3"}, 1, "ERROR: p0 in ", nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			run := runShell(t, npm, nil, tt.dir, script, append([]string{tt.dir}, tt.args...)...)
			run.check(t, tt.code, tt.out)
			if !strings.HasPrefix(run.log, strings.Join(tt.logs, "\n")) || (len(tt.logs) == 0) != (run.log == "") {
				t.Errorf("npm ran\n%swant first\n%s", run.log, strings.Join(tt.logs, "\n"))
			}
			if calls := strings.Count(run.log, "\n"); tt.code == 0 && calls != 13 && calls != 7 {
				t.Errorf("npm ran %d times, want 7 views and 6 publications, or 7 packs", calls)
			}
		})
	}
}

// checkUploadCredentials reads what each child of upload-pypi.sh was given:
// no credential as an argument, the job's request token in the signer's
// environment alone and the upload token in the uploader's.
func checkUploadCredentials(t *testing.T, log string) {
	t.Helper()
	for line := range strings.Lines(log) {
		args, rest, _ := strings.Cut(line, " | ")
		signer, uploader := strings.HasPrefix(args, "pypi_attestations sign"), strings.HasPrefix(args, "twine upload")
		if strings.Contains(args, "secret") || strings.Contains(args, "jwt") || strings.Contains(rest, "stray") {
			t.Errorf("a credential is an argument, or the stray token is kept: %s", line)
		}
		if !strings.HasPrefix(args, "curl") && (strings.Contains(rest, "request-secret") != signer || strings.Contains(rest, "upload-secret") != uploader) {
			t.Errorf("the wrong child holds a credential: %s", line)
		}
	}
}

// checkUploadCalls holds an upload to its requests: the job's token for the
// audience PyPI gave, asked at url, then that token minted, then the wheels
// and their attestations sent.
func checkUploadCalls(t *testing.T, log, url string) {
	t.Helper()
	separator := "?"
	if strings.Contains(url, "?") {
		separator = "&"
	}
	for _, want := range []string{
		url + separator + `audience=pypi | sent header = "Authorization: bearer request-secret"`, `| sent {"token": "job.jwt"}`,
		"--skip-existing --attestations --repository-url https://upload.pypi.org/legacy/ ", "f.whl.publish.attestation |",
	} {
		if !strings.Contains(log, want) {
			t.Errorf("the calls lack %q:\n%s", want, log)
		}
	}
}

// uploadCase is one run of upload-pypi.sh: the URL of the job's identity (none
// in a dry run), what is added to the environment and to the arguments, and
// how it ends.
type uploadCase struct {
	name     string
	url      string
	env      []string
	args     []string
	code     int
	out      []string
	uploaded bool
}

// check runs the script on six wheels and holds its end, and what each child
// was given, to the case.
func (c uploadCase) check(t *testing.T, stubs map[string]string, script string) {
	t.Helper()
	dir := t.TempDir()
	wheels := map[string]string{}
	for tag := range strings.FieldsSeq("a b c d e f") {
		wheels["jmrplens_arcane_mcp-1.2.3-py3-none-"+tag+".whl"] = "wheel"
	}
	writeExecutables(t, dir, wheels)
	env := append([]string{"PYPI_TOKEN=stray"}, c.env...)
	if c.url != "" {
		env = append(env, "ACTIONS_ID_TOKEN_REQUEST_URL="+c.url, "ACTIONS_ID_TOKEN_REQUEST_TOKEN=request-secret")
	}
	run := runShell(t, stubs, env, dir, script, append([]string{dir, "1.2.3"}, c.args...)...)
	run.check(t, c.code, c.out...)
	if uploaded := strings.Contains(run.log, "twine upload"); uploaded != c.uploaded {
		t.Errorf("uploaded %v, want %v:\n%s", uploaded, c.uploaded, run.log)
	}
	checkUploadCredentials(t, run.log)
	if c.uploaded {
		checkUploadCalls(t, run.log, c.url)
	}
}

// TestUploadPyPI_StandInServices_MintsMasksAndUploads runs upload-pypi.sh to
// its end with stand-ins for the hash-pinned tools and for curl. What PyPI or
// the job's identity answers wrong stops it before the upload, and no
// credential is ever an argument or reaches a child that does not need it.
func TestUploadPyPI_StandInServices_MintsMasksAndUploads(t *testing.T) {
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 is not on PATH")
	}
	script := absolute(t, filepath.Join(root, "scripts", "upload-pypi.sh"))
	const tool = `#!/bin/sh
shift
echo "$* | request=$ACTIONS_ID_TOKEN_REQUEST_TOKEN password=$TWINE_PASSWORD api=$PYPI_TOKEN" >>"$STUB_LOG"
if [ "$1 $2" = "pypi_attestations sign" ] && [ -z "$UNSIGNED" ]; then
  shift 2
  for wheel; do echo signed >"$wheel.publish.attestation"; done
fi
`
	stubs := map[string]string{
		"tool": tool,
		"python3": `#!/bin/sh
[ "$1 $2" = "-m venv" ] || exec "` + python + `" "$@"
mkdir -p "$3/bin" && cp "$(dirname "$0")/tool" "$3/bin/python"
`,
		"curl": `#!/bin/sh
sent=""
case "$*" in *--config*|*@-*) sent=$(cat) ;; esac
echo "curl $* | sent $sent" >>"$STUB_LOG"
# Not as defaults inside the expansions: shells differ on a brace in one.
audience='{"audience":"pypi"}' identity='{"value":"job.jwt"}' minted='{"token":"upload-secret"}'
case "$*" in
  *oidc/audience*) printf '%s' "${AUDIENCE:-$audience}" ;;
  *identity.invalid*) printf '%s' "${IDENTITY:-$identity}" ;;
  *mint-token*) printf '%s' "${MINTED:-$minted}"; exit "${MINT_STATUS:-0}" ;;
esac
`,
	}
	for _, tt := range []uploadCase{
		{"uploaded", "https://identity.invalid/t?v=1", []string{"GITHUB_ACTIONS=true"}, nil, 0, []string{"::add-mask::job.jwt\n", "::add-mask::upload-secret\n", "uploaded version 1.2.3, each wheel"}, true},
		{"outside Actions", "https://identity.invalid/t", nil, nil, 0, []string{"uploaded version 1.2.3"}, true},
		{"dry run", "", nil, []string{"--dry-run"}, 0, []string{"dry run complete: 6 wheels checked"}, false},
		{"unsigned", "https://identity.invalid/t", []string{"UNSIGNED=1"}, nil, 1, []string{"pypi-attestations wrote no "}, false},
		{"bad audience", "https://identity.invalid/t", []string{`AUDIENCE={"audience":"a b"}`}, nil, 1, []string{"answered a b, which is not an audience"}, false},
		{"audience is no JSON", "https://identity.invalid/t", []string{"AUDIENCE=<html>"}, nil, 1, []string{"ERROR: the answer is not JSON: "}, false},
		{"bad job token", "https://identity.invalid/t", []string{`IDENTITY={"value":"a\"b"}`}, nil, 1, []string{"the job's OIDC token is not a JWT"}, false},
		{"no job token", "https://identity.invalid/t", []string{"IDENTITY=[]"}, nil, 1, []string{"ERROR: the answer carries no value"}, false},
		{"refused", "https://identity.invalid/t", []string{`MINTED={"message":"no","errors":[{"code":"invalid-publisher","description":"unknown"}]}`, "MINT_STATUS=22"}, nil, 1, []string{"ERROR: no: invalid-publisher: unknown"}, false},
	} {
		t.Run(tt.name, func(t *testing.T) { tt.check(t, stubs, script) })
	}
	run := runShell(t, stubs, nil, t.TempDir(), script, "--install-only")
	run.check(t, 0, "the hash-pinned tools install and start; nothing was checked")
	if !strings.Contains(run.log, "twine --version") || !strings.Contains(run.log, "pypi_attestations --version") || strings.Contains(run.log, "curl") {
		t.Errorf("--install-only ran:\n%s", run.log)
	}
}

// TestSmokeTestImage_StandInDocker_EachCheckRefuses runs smoke-test-image.sh
// with a stand-in docker and curl: the image as it should be passes, and each
// thing wrong with it is said, with its containers removed all the same.
func TestSmokeTestImage_StandInDocker_EachCheckRefuses(t *testing.T) {
	b, err := os.ReadFile(filepath.Join(root, "scripts", "smoke-test-image.sh"))
	if err != nil {
		t.Fatal(err)
	}
	// The script holds the image's texts to those beside it.
	tree := t.TempDir()
	writeExecutables(t, tree, map[string]string{"scripts/smoke-test-image.sh": string(b), "LICENSE": "license\n", "THIRD_PARTY_NOTICES": "notices\n"})
	stubs := map[string]string{
		"docker": `#!/bin/sh
echo "docker $*" >>"$STUB_LOG"
version=1.2.3
[ "$WRONG" != server ] || version=1.2.2
case "$*" in
  "run -i "*)
    cat >/dev/null
    [ "$WRONG" != stdio ] || { echo "no session" >&2; exit 1; }
    echo '{"id":1,"result":{"serverInfo":{"name":"arcane-mcp","version":"'$version'"}}}'
    [ "$WRONG" = tools ] || more=',{"name":"arcane_execute_action"}'
    echo '{"id":2,"result":{"tools":[{"name":"arcane_find_action"}'$more']}}' ;;
  *" --version")
    [ "$WRONG" != start ] || { echo "exec format error"; exit 1; }
    [ "$WRONG" != version ] || version=1x2.3
    echo "arcane-mcp $version (abc, today)" | sed 's/1.2.2/1.2.3/' ;;
  *image.version*) [ "$WRONG" = label ] || echo 1.2.3 ;;
  *server.name*) [ "$WRONG" = name ] || echo io.github.jmrplens/arcane-mcp ;;
  *Config.User*) case "$WRONG" in user=*) echo "${WRONG#user=}" ;; *) echo 65532 ;; esac ;;
  "cp "*/arcane-mcp" "*binary) if [ "$WRONG" = build ]; then echo; else echo "-X internal/version.Version=1.2.3 -s"; fi >"$3" ;;
  "cp "*LICENSE*) [ "$WRONG" != no-license ] || exit 1; if [ "$WRONG" = license ]; then echo; else echo license; fi >"$3" ;;
  "cp "*NOTICES*) [ "$WRONG" != no-notices ] || exit 1; if [ "$WRONG" = notices ]; then echo; else echo notices; fi >"$3" ;;
  "port "*) echo 127.0.0.1:4567 ;;
  "logs "*) echo "the container's log" ;;
  "exec "*--ready) [ "$WRONG" = ready ] || exit 1 ;;
  "exec "*--probe) [ "$WRONG" != probe ] || exit 1 ;;
  *Healthcheck*) if [ "$WRONG" = healthcheck ]; then echo null; else echo '["CMD","/usr/local/bin/arcane-mcp","--probe"]'; fi ;;
  "run "*" --probe")
    [ "$WRONG" != stdio-probe ] || exit 1
    if [ "$WRONG" = stdio-answer ]; then echo ok; else echo "stdio mode: nothing to probe"; fi ;;
esac
exit 0
`,
		"curl": `#!/bin/sh
echo "curl $*" >>"$STUB_LOG"
case "$*" in
  */healthz) [ "$WRONG" = health ] || echo ok ;;
  *http://127.0.0.1:4567/mcp*)
    [ "$WRONG" != post ] || exit 22
    [ "$WRONG" != http ] || { echo 'data: {"id":1,"result":{"serverInfo":{"name":"other","version":"1.2.3"}}}'; exit 0; }
    echo "event: message"
    echo 'data: {"id":1,"result":{"serverInfo":{"name":"arcane-mcp","version":"1.2.3"}}}' ;;
esac
`,
		"sleep": "#!/bin/sh\nexit 0\n",
	}
	script := filepath.Join(tree, "scripts", "smoke-test-image.sh")
	for wrong, want := range map[string]string{
		"start": "img (linux/amd64) did not start: exec format error", "version": "--version printed 'arcane-mcp 1x2.3 (abc, today)', expected 'arcane-mcp 1.2.3 (<commit>, <date>)'",
		"label": "label org.opencontainers.image.version is ''", "name": "label io.modelcontextprotocol.server.name is ''",
		"user=": "img runs as root ('')", "user=root": "img runs as root ('root')", "user=0": "img runs as root ('0')",
		"user=root:root": "img runs as root ('root:root')", "user=0:0": "img runs as root ('0:0')",
		"no-license": "img has no /usr/share/licenses/arcane-mcp/LICENSE", "no-notices": "img has no /usr/share/licenses/arcane-mcp/THIRD_PARTY_NOTICES",
		"build": "does not record -X ...version.Version=1.2.3", "license": "LICENSE is not this repository's", "notices": "THIRD_PARTY_NOTICES is not this repository's",
		"stdio": "no session\nFAIL: img (linux/amd64): stdio session failed", "server": "stdio initialize answered 'arcane-mcp 1.2.2'", "tools": "stdio tools/list answered 'arcane_find_action'",
		"health": "the container's log\nFAIL: img (linux/amd64): /healthz answered ''", "http": "HTTP initialize answered 'other 1.2.3'", "post": "POST /mcp failed",
		"probe": "--probe failed against the HTTP listener", "ready": "--probe --ready succeeded with no Arcane to reach", "healthcheck": "the HEALTHCHECK is not arcane-mcp --probe",
		"stdio-probe": "--probe failed in a stdio container", "stdio-answer": "--probe in stdio answered 'ok'",
	} {
		t.Run(wrong, func(t *testing.T) {
			run := runShell(t, stubs, []string{"WRONG=" + wrong}, tree, script, "1.2.3", "img=linux/amd64")
			run.check(t, 1, "==> img on linux/amd64\n", want, "1 image(s) failed the smoke test")
			lines := strings.Split(strings.TrimSpace(run.log), "\n")
			if last := lines[len(lines)-1]; strings.Contains(run.log, "--name") && !strings.HasPrefix(last, "docker rm -f arcane-mcp-smoke-") {
				t.Errorf("the containers were not removed; the last call is %q", last)
			}
		})
	}
	run := runShell(t, stubs, nil, tree, script, "1.2.3", "img=linux/amd64", "arm=linux/arm64")
	run.check(t, 0, "==> arm on linux/arm64\n", "Every image runs, reports 1.2.3, speaks MCP over stdio and HTTP and carries its licenses")
	runShell(t, stubs, nil, tree, script, "1.2.3").check(t, 2, "name at least one <image>=<platform> pair")
	runShell(t, stubs, nil, tree, script).check(t, 1, "Usage: ")
	for _, pair := range []string{"img", "=linux/amd64", "img="} {
		runShell(t, stubs, nil, tree, script, "1.2.3", pair).check(t, 2, "ERROR: '"+pair+"' is not <image>=<platform>")
	}
}

// TestCoverageConditions_StandInGobco_MeasuresOrRefuses runs
// coverage-conditions.sh on a small module with a stand-in gobco that shows
// the directory it is given: the files the build leaves out are gone from it,
// constraints beyond the platform are blanked, and a run that measured
// nothing is refused.
func TestCoverageConditions_StandInGobco_MeasuresOrRefuses(t *testing.T) {
	script := absolute(t, filepath.Join(root, "scripts", "coverage-conditions.sh"))
	module := t.TempDir()
	writeExecutables(t, module, map[string]string{
		"go.mod":                "module example.org/m\n\ngo 1.24\n",
		"plain/a.go":            "package plain\n",
		"plain/a_test.go":       "package plain\n",
		"none/a.go":             "package none\n",
		"staged/a.go":           "package staged\n",
		"staged/a_test.go":      "package staged_test\n",
		"staged/export_test.go": "package staged\n",
		"staged/tagged.go":      "//go:build e2e && (linux || darwin)\n\npackage staged\n", // where the test runs
		"staged/linux.go":       "//go:build linux || !linux\n\npackage staged\n",
	})
	gobco := map[string]string{"gobco": `#!/bin/sh
echo "gobco $*" >>"$STUB_LOG"
echo "$PWD:" *.go
[ ! -f tagged.go ] || echo "tagged.go opens with '$(head -n 1 tagged.go)'"
echo "Condition coverage: ${FIGURE:-3/4}"
[ -z "$HELD" ] || echo 'a.go:1:2: condition "x" was 3 times true but never false'
exit "${STATUS:-0}"
`}
	for _, tt := range []struct {
		name string
		env  []string
		args []string
		code int
		out  []string
		log  string
	}{
		{"as it is", nil, []string{"./plain"}, 0, []string{filepath.Join(module, "plain") + ": a.go a_test.go\n", "Condition coverage: 3/4"}, "gobco \n"},
		{"flags and tag", []string{"GOBCO_TEST_FLAGS=-timeout=30m -short"}, []string{"./plain", "e2e"}, 0, nil, "gobco -test=-tags=e2e -test=-timeout=30m -test=-short\n"},
		{"staged", nil, []string{"./staged"}, 0, []string{
			"measuring ./staged in a staged copy of the module without tagged.go (not built here, not measured); export_test.go built as non-test files\n",
			"/staged: a.go a_test.go export_gobco.go linux.go\n",
		}, "gobco \n"},
		{"staged under the tag", nil, []string{"./staged", "e2e"}, 0, []string{"staged copy of the module; constraint lines blanked in tagged.go; ", "tagged.go opens with ''"}, "gobco -test=-tags=e2e\n"},
		{"gate holds", []string{"GOBCO_GATE=all"}, []string{"./plain"}, 0, []string{"every condition of ./plain was evaluated both ways"}, "gobco \n"},
		{"gate fails", []string{"GOBCO_GATE=all", "HELD=1"}, []string{"./plain"}, 3, []string{"1 condition(s) of ./plain were not evaluated both ways:\n  a.go:1:2: condition \"x\" was"}, "gobco \n"},
		{"unknown gate", []string{"GOBCO_GATE=some"}, []string{"./plain"}, 2, []string{"GOBCO_GATE=some is not 'all'"}, ""},
		{"nothing measured", []string{"FIGURE=0/0"}, []string{"./plain"}, 1, []string{"measured no condition of ./plain"}, "gobco \n"},
		{"gobco fails", []string{"STATUS=2"}, []string{"./plain"}, 2, []string{"gobco exited 2 on ./plain, so any figure above is not a measurement"}, "gobco \n"},
		{"no tests", nil, []string{"./none"}, 1, []string{"./none has no test files under build tags (none)"}, ""},
		{"no package", nil, []string{"./absent"}, 1, []string{"go cannot load ./absent under build tags (none)"}, ""},
		{"no argument", nil, nil, 1, []string{"usage: coverage-conditions.sh <package> [tags]"}, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			run := runShell(t, gobco, tt.env, module, script, tt.args...)
			run.check(t, tt.code, tt.out...)
			if run.log != tt.log {
				t.Errorf("gobco ran %q, want %q", run.log, tt.log)
			}
		})
	}
}

// TestE2ECoverReport_CounterFiles_Totalled runs a small program built with
// -cover and wants e2e-cover-report.sh to give its figure, in the job summary
// too, and to say when a run left no counters.
func TestE2ECoverReport_CounterFiles_Totalled(t *testing.T) {
	script := absolute(t, filepath.Join(root, "scripts", "e2e-cover-report.sh"))
	module, counters := t.TempDir(), t.TempDir()
	runShell(t, nil, nil, module, script, counters).check(t, 0, "e2e cover: no counter files in "+counters)
	runShell(t, nil, nil, module, script).check(t, 1, "usage: scripts/e2e-cover-report.sh <GOCOVERDIR> [profile]")

	writeExecutables(t, module, map[string]string{
		"go.mod":  "module example.org/m\n\ngo 1.24\n",
		"main.go": "package main\n\nimport \"os\"\n\nfunc main() {\n\tif len(os.Args) > 5 {\n\t\tprintln(\"many\")\n\t}\n}\n",
	})
	for _, args := range [][]string{{"go", "build", "-cover", "-o", "m", "."}, {filepath.Join(module, "m")}} {
		cmd := exec.CommandContext(t.Context(), args[0], args[1:]...)
		cmd.Dir = module
		cmd.Env = append(os.Environ(), "GOCOVERDIR="+counters)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v: %v\n%s", args, err, out)
		}
	}
	summary, profile := filepath.Join(module, "summary"), filepath.Join(module, "profile")
	line := "e2e cover: the arcane-mcp binary's statements run by this e2e run: 50.0% (reported, no floor; profile "
	runShell(t, nil, nil, module, script, counters).check(t, 0, line+filepath.Join(counters, "e2e.cover.out")+")")
	runShell(t, nil, []string{"GITHUB_STEP_SUMMARY=" + summary}, module, script, counters, profile).check(t, 0, line+profile+")")
	if b, err := os.ReadFile(summary); err != nil || string(b) != line+profile+")\n" {
		t.Errorf("the summary is %q, %v", b, err)
	}
}

// checkTargetCalls holds a run of target.sh to what docker was asked: the
// containers made in the run named up alone, and removed in down alone.
func checkTargetCalls(t *testing.T, name, log string) {
	t.Helper()
	made := strings.Contains(log, "docker run -d --name me-arcane --network me-net") && strings.Contains(log, "-p 127.0.0.1:16000:3552")
	removed := strings.Contains(log, "docker rm -f -v me-docker\n") && strings.Contains(log, "docker volume rm me-arcane-builds\n") && strings.Contains(log, "docker network rm me-net\n")
	if name == "up" && (!made || !strings.Contains(log, "-v /dev/null:/etc/ssl/certs/ca-certificates.crt:ro")) || name == "exists" && made || (name == "down") != removed {
		t.Errorf("made %v, removed %v:\n%s", made, removed, log)
	}
}

// checkTargetFile reads the target file up wrote.
func checkTargetFile(t *testing.T, target string) {
	t.Helper()
	var got map[string]any
	readJSON(t, target, &got)
	info, err := os.Stat(target)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 || got["arcaneVersion"] != "v9.9.9" || got["baseUrl"] != "http://127.0.0.1:16000" || got["environmentId"] != "0" {
		t.Errorf("the target file is %v (%v)", got, info.Mode())
	}
}

// TestModelEvalTarget_StandInDocker_UpDownStatus runs the model evaluation's
// target.sh with a stand-in docker and curl: it makes its own containers
// only, says which wait ran out, and takes away what it made.
func TestModelEvalTarget_StandInDocker_UpDownStatus(t *testing.T) {
	script := absolute(t, filepath.Join(root, "test", "modeleval", "scripts", "target.sh"))
	stubs := map[string]string{
		"docker": `#!/bin/sh
echo "docker $*" >>"$STUB_LOG"
case "$*" in
  "inspect "*) [ -n "$EXISTS" ] ;;
  *" inspect "*) [ -n "$EXISTS" ] ;;
  "exec "*) [ "$WRONG" != docker ] ;;
  "logs "*) echo "the container's log" ;;
  "ps "*) echo "me-arcane	Up" ;;
esac
`,
		"curl": `#!/bin/sh
case "$*" in
  */api/health) [ "$WRONG" != health ] ;;
  */api/auth/login) [ "$WRONG" = login ] || echo '{"data":{"token":"t"}}' ;;
  */containers) [ "$WRONG" != listing ] ;;
  */api/app/version) [ "$WRONG" = version ] || echo '{"currentVersion":"v9.9.9"}' ;;
esac
`,
		"sleep": "#!/bin/sh\nexit 0\n",
	}
	target := filepath.Join(t.TempDir(), "new", "target.json")
	file := "MODELEVAL_TARGET_FILE=" + target
	for _, tt := range []struct {
		name string
		env  []string
		args []string
		code int
		out  string
	}{
		{"up", []string{"MODELEVAL_CA_BUNDLE=/dev/null"}, []string{"up"}, 0, "target.sh: Arcane v9.9.9 at http://127.0.0.1:16000, managing me-docker, ready after "},
		{"status", nil, []string{"status"}, 0, "me-arcane\tUp\ntarget file: " + target},
		{"down", []string{"EXISTS=1"}, []string{"down"}, 0, "target.sh: removed the me-* target"},
		{"down again", nil, []string{"down"}, 0, "target.sh: removed the me-* target"},
		{"status after", nil, []string{"status"}, 0, "me-arcane\tUp\nno target file"},
		{"exists", []string{"EXISTS=1"}, []string{"up"}, 1, "me-docker or me-arcane already exists; run '"},
		{"no version", []string{"WRONG=version", "ARCANE_IMAGE=example.org/arcane:v7"}, []string{"up"}, 0, "target.sh: Arcane v7 at "},
		{"no daemon", []string{"WRONG=docker"}, []string{"up"}, 1, "me-docker never answered docker info"},
		{"not healthy", []string{"WRONG=health"}, []string{"up"}, 1, "Arcane never became healthy at http://127.0.0.1:16000\nthe container's log"},
		{"no login", []string{"WRONG=login"}, []string{"up"}, 1, "could not log in to "},
		{"no listing", []string{"WRONG=listing"}, []string{"up"}, 1, "never listed the containers of environment 0"},
		{"port", []string{"MODELEVAL_TARGET_PORT=8080"}, []string{"up"}, 2, "MODELEVAL_TARGET_PORT=8080 is outside the reserved range"},
		{"no command", nil, nil, 2, "up|down|status"},
	} {
		// In this order: down takes away what up wrote.
		t.Run(tt.name, func(t *testing.T) {
			run := runShell(t, stubs, append(tt.env, file), t.TempDir(), script, tt.args...)
			run.check(t, tt.code, tt.out)
			checkTargetCalls(t, tt.name, run.log)
			if tt.name == "up" {
				checkTargetFile(t, target)
			}
		})
	}
}
