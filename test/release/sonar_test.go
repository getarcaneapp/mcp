// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

package release

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

// makeRecipe returns the commands of a Makefile target's recipe, without the
// leading tab or the @ that silences make's echo.
func makeRecipe(t *testing.T, target string) []string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(root, "Makefile"))
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	in := false
	for line := range strings.SplitSeq(string(b), "\n") {
		switch {
		case strings.HasPrefix(line, target+":"):
			in = true
		case in && strings.HasPrefix(line, "\t"):
			out = append(out, strings.TrimPrefix(strings.TrimPrefix(line, "\t"), "@"))
		case in:
			return out
		}
	}
	return out
}

// sonarScanCondition is when the job that can ask for an OIDC token runs:
// only in this repository, and not on a pull request from a fork, which GitHub
// gives no such token.
const sonarScanCondition = "github.repository == 'jmrplens/arcane-mcp' && " +
	"(github.event_name != 'pull_request' || github.event.pull_request.head.repo.full_name == github.repository)"

// secretExpression matches an expression that reads the secrets context.
var secretExpression = regexp.MustCompile(`\$\{\{[^}]*\bsecrets\b`)

// sonarProblems says where a sonar.yml breaks its split: one job runs the
// repository's code with a read token alone, and the other, which exchanges
// the OIDC token for SonarCloud's, runs no code of the repository.
func sonarProblems(text string) []string {
	var wf workflow
	if err := yaml.Unmarshal([]byte(text), &wf); err != nil {
		return []string{err.Error()}
	}
	var problems []string
	hold := func(ok bool, format string, args ...any) {
		if !ok {
			problems = append(problems, fmt.Sprintf(format, args...))
		}
	}

	on := slices.Sorted(maps.Keys(wf.On))
	hold(slices.Equal(on, []string{"pull_request", "push"}), "it runs on %q", on)
	hold(fmt.Sprint(wf.Permissions) == "map[contents:read]", "its default permissions are %v", wf.Permissions)
	hold(!secretExpression.MatchString(text), "it reads a stored secret")
	ids := slices.Sorted(maps.Keys(wf.Jobs))
	hold(slices.Equal(ids, []string{"coverage", "sonarcloud"}), "its jobs are %q", ids)

	coverage, scan := wf.Jobs["coverage"], wf.Jobs["sonarcloud"]
	hold(maps.Equal(coverage.Permissions, map[string]string{"contents": "read"}),
		"the job that runs the tests has permissions %v", coverage.Permissions)
	hold(maps.Equal(scan.Permissions, map[string]string{"contents": "read", "id-token": "write"}),
		"the scan job has permissions %v", scan.Permissions)
	hold(slices.Equal(scan.Needs, []string{"coverage"}), "the scan job needs %q", scan.Needs)
	hold(scan.If == sonarScanCondition, "the scan job runs if %q", scan.If)

	// The scan job's steps, whole and in order: whatever is not on this list
	// (a local action, setup-node, a run block) could run repository code.
	var actions []string
	for i, s := range scan.Steps {
		hold(s.Run == "", "step %d of the scan job runs commands", i)
		name, _, _ := strings.Cut(s.Uses, "@")
		actions = append(actions, name)
	}
	if !slices.Equal(actions, []string{
		"actions/checkout", "actions/download-artifact",
		"SonarSource/sonarqube-auth-action", "SonarSource/sonarqube-scan-action",
	}) || len(coverage.Steps) == 0 {
		return append(problems, fmt.Sprintf("the scan job uses %q", actions))
	}

	// Both read the pull request's head commit, not its merge with main: a
	// fork's is scanned at it, and the coverage has to count the same lines.
	for id, checkout := range map[string]step{"coverage": coverage.Steps[0], "scan": scan.Steps[0]} {
		hold(checkout.With["ref"] == "${{ github.event.pull_request.head.sha || github.sha }}",
			"the %s job checks out %q", id, checkout.With["ref"])
	}

	auth, scanner := scan.Steps[2], scan.Steps[3]
	hold(auth.With["export-env"] == "false", "the token is exported to every later step")
	hold(auth.ID == "auth" && scanner.Env["SONAR_TOKEN"] == "${{ steps.auth.outputs.sonar-token }}",
		"the scan's token is %q, not the exchanged one", scanner.Env["SONAR_TOKEN"])

	upload, download := coverage.Steps[len(coverage.Steps)-1], scan.Steps[1]
	hold(strings.HasPrefix(upload.Uses, "actions/upload-artifact@") && upload.With["path"] == "coverage.out\nlcov.info\ncoverage-python.xml\n" &&
		upload.With["if-no-files-found"] == "error", "the coverage job does not end by uploading coverage.out, lcov.info and coverage-python.xml")
	hold(upload.With["name"] == download.With["name"], "it uploads %q and downloads %q", upload.With["name"], download.With["name"])
	dir := download.With["path"]
	hold(strings.HasPrefix(dir, "${{ runner.temp }}/"), "the artifact is unpacked in the checkout (%q)", dir)
	hold(scanner.With["args"] == "-Dsonar.go.coverage.reportPaths="+dir+"/coverage.out -Dsonar.javascript.lcov.reportPaths="+dir+"/lcov.info"+
		" -Dsonar.python.coverage.reportPaths="+dir+"/coverage-python.xml",
		"the scan does not read the downloaded coverage: %q", scanner.With["args"])
	return append(problems, pythonCoverageProblems(coverage.Steps)...)
}

// pythonCoverageProblems says where the steps of the coverage job do not get
// the coverage of the Python from the one run of the Go tests: a python3 with
// coverage.py from its hash-pinned lock comes first on PATH, that run names the
// configuration, and what each process wrote then becomes one report.
func pythonCoverageProblems(steps []step) []string {
	var problems []string
	runs := func(text string) (found []int) {
		for i, s := range steps {
			if strings.Contains(s.Run, text) {
				found = append(found, i)
			}
		}
		return found
	}
	install, tests, report := runs("pip install"), runs("go test"), runs("coverage xml")
	if len(install) != 1 || len(tests) != 1 || len(report) != 1 || install[0] > tests[0] || tests[0] > report[0] {
		return []string{fmt.Sprintf("steps %d install coverage.py, %d run the Go tests and %d write the Python report, want one of each in this order", install, tests, report)}
	}
	if !strings.Contains(steps[install[0]].Run, "pip install --require-hashes --only-binary :all: --disable-pip-version-check -r .github/requirements/python-coverage.txt\n") ||
		!strings.Contains(steps[install[0]].Run, `echo "$RUNNER_TEMP/python/bin" >> "$GITHUB_PATH"`) {
		problems = append(problems, "coverage.py does not come from its lock, first on PATH")
	}
	if got := steps[tests[0]].Env["COVERAGE_PROCESS_START"]; got != "${{ github.workspace }}/.coveragerc" {
		problems = append(problems, fmt.Sprintf("the Go tests measure the Python by %q", got))
	}
	if !strings.HasPrefix(steps[report[0]].Run, "coverage combine --quiet\ncoverage xml -o coverage-python.xml\n") {
		problems = append(problems, "the Python report is not made of every process's")
	}
	return problems
}

// sonarWorkflow returns the text of sonar.yml.
func sonarWorkflow(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(root, ".github", "workflows", "sonar.yml"))
	if err != nil {
		t.Fatal(err)
	}
	return strings.ReplaceAll(string(b), "\r\n", "\n")
}

func TestSonarWorkflow_TokenJob_RunsNoRepositoryCode(t *testing.T) {
	for _, problem := range sonarProblems(sonarWorkflow(t)) {
		t.Errorf("sonar.yml: %s", problem)
	}
}

// TestSonarProblems_EachRuleBroken_Named breaks sonar.yml one rule at a time.
func TestSonarProblems_EachRuleBroken_Named(t *testing.T) {
	text := sonarWorkflow(t)
	const (
		identity = "      id-token: write # the OIDC token SonarCloud exchanges for its own\n"
		auth     = "      - name: SonarCloud token\n"
		headRef  = "          ref: ${{ github.event.pull_request.head.sha || github.sha }}\n"
	)
	for _, tt := range []struct{ name, old, new, want string }{
		{"a trigger that gives forks a token", "  pull_request:\n", "  pull_request_target:\n", "it runs on"},
		{"a wider default", "permissions:\n  contents: read\n\njobs:", "permissions:\n  contents: read\n  id-token: write\n\njobs:", "its default permissions"},
		{"a stored secret", "${{ steps.auth.outputs.sonar-token }}", "${{ secrets.TOKEN }}", "reads a stored secret"},
		{"a third job", "jobs:\n", "jobs:\n  other:\n    permissions: {id-token: write}\n", "its jobs are"},
		{"the token beside the tests", "      contents: read\n    steps:", "      contents: read\n      id-token: write\n    steps:", "the job that runs the tests has permissions"},
		{"a wider scan job", identity, identity + "      pull-requests: write\n", "the scan job has permissions"},
		{"no OIDC token", identity, "", "the scan job has permissions"},
		{"a scan that does not wait", "    needs: [coverage]\n", "", "the scan job needs"},
		{"a scan of a fork", " && (github.event_name != 'pull_request' || github.event.pull_request.head.repo.full_name == github.repository)", "", "the scan job runs if"},
		{"a command beside the token", auth, "      - run: go run ./cmd/audit_dco\n" + auth, "step 2 of the scan job runs commands"},
		{"a local action beside the token", auth, "      - uses: ./.github/actions/x\n" + auth, "the scan job uses"},
		{"coverage of the merge", headRef + "          fetch-depth: 0\n", "          fetch-depth: 0\n", "the coverage job checks out"},
		{"a scan of the merge", headRef + "          # Full", "          # Full", "the scan job checks out"},
		{"an exported token", "export-env: false", "export-env: true", "exported to every later step"},
		{"a renamed exchange", "        id: auth\n", "        id: login\n", "not the exchanged one"},
		{"no coverage file", "if-no-files-found: error", "if-no-files-found: warn", "does not end by uploading"},
		{"another artifact", "          name: sonar-coverage\n          path: |\n", "          name: other\n          path: |\n", `it uploads "other"`},
		{"an artifact without the lcov report", "            coverage.out\n            lcov.info\n", "            coverage.out\n", "does not end by uploading"},
		{"an artifact without the Python report", "            lcov.info\n            coverage-python.xml\n", "            lcov.info\n", "does not end by uploading"},
		{"an artifact over the checkout", "          path: ${{ runner.temp }}/sonar-coverage\n", "          path: .\n", "unpacked in the checkout"},
		{"a scan without the coverage", "/sonar-coverage/coverage.out", "/coverage.out", "does not read the downloaded coverage"},
		{"a scan without the lcov report", "            -Dsonar.javascript.lcov.reportPaths=${{ runner.temp }}/sonar-coverage/lcov.info\n", "", "does not read the downloaded coverage"},
		{"a scan without the Python report", "            -Dsonar.python.coverage.reportPaths=${{ runner.temp }}/sonar-coverage/coverage-python.xml\n", "", "does not read the downloaded coverage"},
		{"a second run of the tests", "          coverage combine --quiet\n", "          go test ./test/release/\n          coverage combine --quiet\n", "want one of each in this order"},
		{"no coverage.py", " -m pip install ", " -m pip check ", "want one of each in this order"},
		{"a coverage.py nobody pinned", "--require-hashes ", "", "does not come from its lock"},
		{"a coverage.py the tests do not find", `          echo "$RUNNER_TEMP/python/bin" >> "$GITHUB_PATH"` + "\n", "", "first on PATH"},
		{"Python that nothing measures", "          COVERAGE_PROCESS_START: ${{ github.workspace }}/.coveragerc\n", "          OTHER: x\n", `the Go tests measure the Python by ""`},
		{"one process's report", "          coverage combine --quiet\n", "", "not made of every process's"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if n := strings.Count(text, tt.old); n != 1 {
				t.Fatalf("sonar.yml has %q %d times, want once", tt.old, n)
			}
			got := sonarProblems(strings.Replace(text, tt.old, tt.new, 1))
			if !strings.Contains(strings.Join(got, "\n"), tt.want) {
				t.Errorf("problems %q, want one saying %q", got, tt.want)
			}
		})
	}
}

// TestSonarWorkflow_CoverageIsMakeCover holds sonar.yml's written-out
// coverage steps to the Makefile's recipes: a copy nothing checked would let
// Sonar measure something make cover or make cover-js no longer does. Only the
// line of cover-js's gate is not in the copy: with it, one line of JavaScript
// that no test covers would leave the pull request without an analysis.
func TestSonarWorkflow_CoverageIsMakeCover(t *testing.T) {
	var wf workflow
	load(t, ".github/workflows/sonar.yml", &wf)
	for target, name := range map[string]string{
		"cover":    "Coverage (as make cover)",
		"cover-js": "JavaScript coverage (as make cover-js)",
	} {
		recipe := makeRecipe(t, target)
		if len(recipe) == 0 {
			t.Errorf("the Makefile has no %s recipe", target)
		}
		if target == "cover-js" {
			gate := slices.Index(recipe, `  $(COVER_JS_GATE) \`)
			if gate < 0 {
				t.Fatal("make cover-js has no line for its gate")
			}
			recipe = slices.Delete(recipe, gate, gate+1)
		}
		steps := wf.Jobs["coverage"].Steps
		i := slices.IndexFunc(steps, func(s step) bool { return s.Name == name })
		if i < 0 {
			t.Errorf("sonar.yml has no %q step", name)
			continue
		}
		if got := strings.Split(strings.TrimRight(steps[i].Run, "\n"), "\n"); !slices.Equal(got, recipe) {
			t.Errorf("sonar.yml's step %q runs\n%q\nbut make %s runs\n%q", name, got, target, recipe)
		}
	}
}

// TestCoverageRC_Settings_NamesFromTheRoot: with `source` for `source_dirs`,
// or without relative_files, the report gives names that SonarCloud finds only
// in a checkout at the same path, and the Python would read as not covered.
func TestCoverageRC_Settings_NamesFromTheRoot(t *testing.T) {
	b, err := os.ReadFile(filepath.Join(root, ".coveragerc"))
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for line := range strings.Lines(string(b)) {
		if line = strings.TrimSpace(line); line != "" && !strings.HasPrefix(line, "#") {
			got = append(got, line)
		}
	}
	if want := []string{
		"[run]", "branch = True", "parallel = True", "sigterm = True",
		"source_dirs = ${GITHUB_WORKSPACE}/scripts", "data_file = ${RUNNER_TEMP}/.coverage", "relative_files = True",
	}; !slices.Equal(got, want) {
		t.Errorf(".coveragerc sets %q, want %q", got, want)
	}
}

// TestCoverJS_Gate_HeldByCI: sonar.yml measures without the gate, so make
// cover-js has to have it, and ci.yml has to run that.
func TestCoverJS_Gate_HeldByCI(t *testing.T) {
	b, err := os.ReadFile(filepath.Join(root, "Makefile"))
	if err != nil {
		t.Fatal(err)
	}
	const gate = "\nCOVER_JS_GATE ?= --test-coverage-lines=100 --test-coverage-branches=100 --test-coverage-functions=100\n"
	if !strings.Contains(string(b), gate) {
		t.Error("the Makefile's COVER_JS_GATE does not ask for every line, branch and function")
	}
	var wf ciWorkflow
	load(t, ".github/workflows/ci.yml", &wf)
	if !slices.ContainsFunc(wf.Jobs["site"].Steps, func(s ciStep) bool { return s.Run == "make cover-js" && s.If == "" }) {
		t.Error("ci.yml's site job does not run make cover-js")
	}
}

// sonarSettings is every line of sonar-project.properties that sets something.
// What the analysis leaves out is a decision, with its reason in the file: a
// change there is made here too.
var sonarSettings = []string{
	"sonar.projectKey=jmrplens_arcane-mcp",
	"sonar.organization=jmrplens",
	"sonar.projectName=arcane-mcp",
	"sonar.sources=cmd,internal,site,npm,scripts,mcpb",
	"sonar.tests=cmd,internal,test,site,npm,scripts",
	"sonar.test.inclusions=**/*_test.go,test/**/*.go,test/**/*.sh,**/*.test.mjs",
	"sonar.exclusions=**/*_test.go,**/*.test.mjs,**/testdata/**",
	"sonar.python.version=3",
	"sonar.go.coverage.reportPaths=coverage.out",
	"sonar.javascript.lcov.reportPaths=lcov.info",
	"sonar.python.coverage.reportPaths=coverage-python.xml",
	"sonar.coverage.exclusions=internal/tools/**/zz_generated_*.go,cmd/gen_brand/rasterize.mjs,site/astro.config.mjs,site/src/content.config.ts," +
		"scripts/*.sh,mcpb/linux/launch.sh,scripts/coverage-mutants-hand-apply.go",
	"sonar.cpd.exclusions=internal/tools/**/zz_generated_*.go,site/src/data/home/es.ts,site/astro.config.mjs",
	"sonar.issue.ignore.multicriteria=a1,v1,v2,p1,p2",
	"sonar.issue.ignore.multicriteria.a1.ruleKey=go:S1313",
	"sonar.issue.ignore.multicriteria.a1.resourceKey=internal/arcane/address_ranges.go",
	"sonar.issue.ignore.multicriteria.v1.ruleKey=go:S4830",
	"sonar.issue.ignore.multicriteria.v1.resourceKey=internal/arcane/insecure.go",
	"sonar.issue.ignore.multicriteria.v2.ruleKey=go:S5527",
	"sonar.issue.ignore.multicriteria.v2.resourceKey=internal/arcane/insecure.go",
	"sonar.issue.ignore.multicriteria.p1.ruleKey=go:S4830",
	"sonar.issue.ignore.multicriteria.p1.resourceKey=cmd/arcane-mcp/probe_tls.go",
	"sonar.issue.ignore.multicriteria.p2.ruleKey=go:S5527",
	"sonar.issue.ignore.multicriteria.p2.resourceKey=cmd/arcane-mcp/probe_tls.go",
}

// sonarSettingProblems says where the text of a sonar-project.properties sets
// something else than sonarSettings.
func sonarSettingProblems(text string) []string {
	var problems, found []string
	for line := range strings.Lines(text) {
		line = strings.TrimRight(line, "\r\n")
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if !slices.Contains(sonarSettings, line) || slices.Contains(found, line) {
			problems = append(problems, "it sets "+line)
		}
		found = append(found, line)
	}
	for _, line := range sonarSettings {
		if !slices.Contains(found, line) {
			problems = append(problems, "it lacks "+line)
		}
	}
	return problems
}

func TestSonarProperties_Settings_AsDecided(t *testing.T) {
	b, err := os.ReadFile(filepath.Join(root, "sonar-project.properties"))
	if err != nil {
		t.Fatal(err)
	}
	for _, problem := range sonarSettingProblems(string(b)) {
		t.Errorf("sonar-project.properties: %s", problem)
	}
}

// TestSonarSettingProblems_EachRuleBroken_Named changes the settings one at a
// time, each time to analyze less.
func TestSonarSettingProblems_EachRuleBroken_Named(t *testing.T) {
	text := "# comment\n\n" + strings.Join(sonarSettings, "\r\n") + "\n"
	if got := sonarSettingProblems(text); got != nil {
		t.Fatalf("problems %q, want none", got)
	}
	for _, tt := range []struct{ name, old, new, want string }{
		{"no JavaScript", "\r\nsonar.sources=cmd,internal,site,npm,scripts", "\r\nsonar.sources=cmd,internal", "it lacks sonar.sources="},
		{"the JavaScript left out", ",**/testdata/**", ",**/testdata/**,site/**,npm/**", "it sets sonar.exclusions="},
		{"the scripts left out", ",**/testdata/**", ",**/testdata/**,scripts/**/*.py", "it sets sonar.exclusions="},
		{"Python without its coverage", "scripts/*.sh,", "scripts/*.sh,scripts/*.py,", "it sets sonar.coverage.exclusions="},
		{"no Python report", "sonar.python.coverage.reportPaths=coverage-python.xml\r\n", "", "it lacks sonar.python.coverage.reportPaths=coverage-python.xml"},
		{"the complexity of the tests left out", "multicriteria=a1", "multicriteria=t4,a1", "it sets sonar.issue.ignore.multicriteria=t4,a1,"},
		{"tests taken for code", ",**/*.test.mjs\r\nsonar.exclusions", "\r\nsonar.exclusions", "it sets sonar.test.inclusions="},
		{"code without its coverage", "site/src/content.config.ts", "site/src/content.config.ts,npm/arcane-mcp/cli.js", "it sets sonar.coverage.exclusions="},
		{"copies left out", ",site/src/data/home/es.ts", ",site/**", "it sets sonar.cpd.exclusions="},
		{"a rule left out", "multicriteria=a1,v1,v2,p1,p2", "multicriteria=a1,v1,v2,p1,p2,j1", "it sets sonar.issue.ignore.multicriteria=a1,v1,v2,p1,p2,j1"},
		{"a rule left out everywhere", "ruleKey=go:S1313", "ruleKey=*", "it sets sonar.issue.ignore.multicriteria.a1.ruleKey=*"},
		{"a setting nobody decided", "# comment\n", "sonar.issue.ignore.allfile=x\n", "it sets sonar.issue.ignore.allfile=x"},
		{"a setting given twice", "# comment\n", "sonar.projectName=arcane-mcp\n", "it sets sonar.projectName=arcane-mcp"},
		{"no lcov report", "sonar.javascript.lcov.reportPaths=lcov.info\r\n", "", "it lacks sonar.javascript.lcov.reportPaths=lcov.info"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if n := strings.Count(text, tt.old); n != 1 {
				t.Fatalf("the settings have %q %d times, want once", tt.old, n)
			}
			got := sonarSettingProblems(strings.Replace(text, tt.old, tt.new, 1))
			if !strings.Contains(strings.Join(got, "\n"), tt.want) {
				t.Errorf("problems %q, want one saying %q", got, tt.want)
			}
		})
	}
}

func TestMakeRecipe_StopsAtTheNextTarget(t *testing.T) {
	if got := makeRecipe(t, "cover"); len(got) != 2 || !strings.HasPrefix(got[0], "go test ./...") {
		t.Errorf("cover recipe %q", got)
	}
	if got := makeRecipe(t, "no-such-target"); got != nil {
		t.Errorf("a missing target gave %q", got)
	}
}
