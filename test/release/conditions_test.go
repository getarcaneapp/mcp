// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package release

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

// conditionsStep is a step of conditions.yml, with what could hide its
// failure.
type conditionsStep struct {
	step            `yaml:",inline"`
	ContinueOnError any    `yaml:"continue-on-error"`
	Shell           string `yaml:"shell"`
}

// conditionsCommands are the steps of conditions.yml that do its work, by
// job: the whole script of each, so that its exit status is the command's,
// and what it is given.
var conditionsCommands = map[string]struct {
	name, run string
	env       map[string]string
}{
	"plan": {
		"Split the packages into parts",
		`go run ./cmd/conditions_matrix plan -packages "$PACKAGES" -mutants="$MUTANTS" -out plan.json -github-output "$GITHUB_OUTPUT"`,
		map[string]string{"MUTANTS": "${{ inputs.mutants || false }}"},
	},
	"measure": {
		"Measure",
		`echo "::remove-matcher owner=go::"
go run ./cmd/conditions_matrix part -plan "$RUNNER_TEMP/plan/plan.json" -id "$PART" -out "$RUNNER_TEMP/part"`,
		map[string]string{"PART": "${{ matrix.id }}"},
	},
	"merge": {
		"Merge the parts",
		`go run ./cmd/conditions_matrix merge -plan "$RUNNER_TEMP/plan/plan.json" -parts "$RUNNER_TEMP/parts" \
  -out "$RUNNER_TEMP/conditions.json" -summary "$GITHUB_STEP_SUMMARY" -gate "$GATE" -commit "$GITHUB_SHA"`,
		map[string]string{"GATE": "${{ inputs.gate || 'none' }}"},
	},
}

// conditionsProblems says where a conditions.yml could measure less than it
// says, let a failure read as clean, or give a value it was handed a meaning
// of its own.
func conditionsProblems(text string) []string {
	var wf struct {
		Permissions map[string]string `yaml:"permissions"`
		Defaults    any               `yaml:"defaults"`
		Jobs        map[string]struct {
			Needs           any               `yaml:"needs"`
			If              string            `yaml:"if"`
			Permissions     map[string]string `yaml:"permissions"`
			ContinueOnError any               `yaml:"continue-on-error"`
			Defaults        any               `yaml:"defaults"`
			Strategy        struct {
				FailFast any    `yaml:"fail-fast"`
				Matrix   string `yaml:"matrix"`
			} `yaml:"strategy"`
			Steps []conditionsStep `yaml:"steps"`
		} `yaml:"jobs"`
	}
	if err := yaml.Unmarshal([]byte(text), &wf); err != nil {
		return []string{err.Error()}
	}
	var problems []string
	hold := func(ok bool, format string, args ...any) {
		if !ok {
			problems = append(problems, fmt.Sprintf(format, args...))
		}
	}
	hold(maps.Equal(wf.Permissions, map[string]string{"contents": "read"}), "its permissions are %v", wf.Permissions)
	hold(!secretExpression.MatchString(text), "it reads a stored secret")
	ids := slices.Sorted(maps.Keys(wf.Jobs))
	hold(slices.Equal(ids, []string{"measure", "merge", "plan"}), "its jobs are %q", ids)

	hold(wf.Defaults == nil, "it sets a shell of its own")

	uploads, downloads := map[string]step{}, map[string]step{}
	for id, job := range wf.Jobs {
		hold(job.Permissions == nil, "the job %s has permissions of its own", id)
		hold(job.ContinueOnError == nil, "the job %s hides its failure", id)
		hold(job.Defaults == nil, "the job %s sets a shell of its own", id)
		var work step
		work, uploads[id], downloads[id] = holdConditionsSteps(hold, id, job.Steps)
		want := conditionsCommands[id]
		hold(strings.TrimSpace(work.Run) == want.run, "the job %s runs %q", id, work.Run)
		for name, value := range want.env {
			hold(work.Env[name] == value, "the job %s has %s as %q", id, name, work.Env[name])
		}
	}
	plan, measure, merge := wf.Jobs["plan"], wf.Jobs["measure"], wf.Jobs["merge"]
	hold(plan.If == "" && measure.If == "", "the plan runs if %q and the parts if %q", plan.If, measure.If)
	hold(uploads["measure"].With["name"] == "conditions-part-${{ matrix.id }}", "a part's artifact is %q", uploads["measure"].With["name"])
	partsFrom := downloads["merge"].With
	hold(partsFrom["pattern"] == "conditions-part-*" && partsFrom["path"] == "${{ runner.temp }}/parts",
		"the merge reads the artifacts %q into %q", partsFrom["pattern"], partsFrom["path"])
	hold(measure.Strategy.Matrix == "${{ fromJSON(needs.plan.outputs.matrix) }}", "the matrix is %q", measure.Strategy.Matrix)
	hold(measure.Strategy.FailFast == false, "a part that fails stops the others")
	hold(uploads["measure"].If == "always()", "a part that fails keeps its reports to itself")
	hold(uploads["merge"].If == "always()", "a merge that fails keeps its report to itself")
	hold(merge.If == "always() && needs.plan.result == 'success'", "the merge runs if %q", merge.If)
	hold(fmt.Sprint(merge.Needs) == "[plan measure]", "the merge needs %v", merge.Needs)
	return problems
}

// holdConditionsSteps holds every step of a job to what lets its failure
// show, and finds the step that does the job's work, the one that uploads its
// artifact and the one that downloads the parts, each empty if there is none.
func holdConditionsSteps(hold func(ok bool, format string, args ...any), id string, steps []conditionsStep) (work, upload, download step) {
	for _, s := range steps {
		hold(s.ContinueOnError == nil, "a step of the job %s hides its failure", id)
		hold(s.Shell == "", "a step of the job %s sets a shell of its own", id)
		hold(!strings.Contains(s.Run, "${{"), "a script of the job %s holds an expression", id)
		if s.Name == conditionsCommands[id].name {
			work = s.step
		}
		if s.With["pattern"] != "" {
			download = s.step
		}
		if strings.HasPrefix(s.Uses, "actions/upload-artifact@") {
			upload = s.step
			hold(s.With["if-no-files-found"] == "error", "the job %s may upload nothing", id)
			hold(s.With["overwrite"] == "true", "the job %s cannot run again", id)
			continue
		}
		hold(s.If == "", "a step of the job %s runs only if %q", id, s.If)
	}
	return work, upload, download
}

// TestConditionsWorkflow_NothingUnmeasuredReadsAsClean holds conditions.yml
// to what makes a missing figure visible: every part runs whatever the
// others do, leaves what it has, the merge always follows and reads them
// all, and the status of each command is its job's.
func TestConditionsWorkflow_NothingUnmeasuredReadsAsClean(t *testing.T) {
	b, err := os.ReadFile(filepath.Join(root, ".github", "workflows", "conditions.yml"))
	if err != nil {
		t.Fatal(err)
	}
	text := string(b)
	for _, problem := range conditionsProblems(text) {
		t.Error(problem)
	}
	const measureStep, mergeStep = "      - name: Measure\n", "      - name: Merge the parts\n"
	for _, tt := range []struct{ name, from, to, want string }{
		{"a token that writes", "contents: read", "contents: write", "its permissions are"},
		{"an input in a script", `-packages "$PACKAGES"`, `-packages "${{ inputs.packages }}"`, "holds an expression"},
		{"one failure stops all", "fail-fast: false", "fail-fast: true", "stops the others"},
		{"no merge after a failure", "if: always() && needs", "if: needs", "the merge runs if"},
		{"no reports after a failure", "        if: always()\n", "", "keeps its report"},
		{"an empty artifact", "if-no-files-found: error", "if-no-files-found: ignore", "may upload nothing"},
		{"a second attempt", "overwrite: true", "overwrite: false", "cannot run again"},
		{"a merge that may fail", mergeStep, mergeStep + "        continue-on-error: true\n", "a step of the job merge hides"},
		{"a part that may fail", measureStep, measureStep + "        continue-on-error: true\n", "a step of the job measure hides"},
		{"a job that may fail", "    needs: plan\n", "    needs: plan\n    continue-on-error: true\n", "the job measure hides"},
		{"a merge's status thrown away", `-commit "$GITHUB_SHA"`, `-commit "$GITHUB_SHA" || true`, "the job merge runs"},
		{"a part's status thrown away", `-out "$RUNNER_TEMP/part"`, `-out "$RUNNER_TEMP/part" || true`, "the job measure runs"},
		{"a shell that goes on", measureStep, measureStep + "        shell: bash {0}\n", "a step of the job measure sets a shell"},
		{"a job's shell", "    needs: plan\n", "    needs: plan\n    defaults:\n      run:\n        shell: bash {0}\n", "the job measure sets a shell"},
		{"everyone's shell", "permissions:\n", "defaults:\n  run:\n    shell: bash {0}\npermissions:\n", "it sets a shell"},
		{"no gate", ` -gate "$GATE"`, "", "the job merge runs"},
		{"a fixed gate", "GATE: ${{ inputs.gate || 'none' }}", "GATE: none", "has GATE as"},
		{"no mutants whatever is asked", "MUTANTS: ${{ inputs.mutants || false }}", "MUTANTS: false", "has MUTANTS as"},
		{"another part measured", "PART: ${{ matrix.id }}", `PART: "001"`, "has PART as"},
		{"some of the parts merged", "pattern: conditions-part-*", "pattern: conditions-part-00*", "the merge reads the artifacts"},
		{"a part under another name", "name: conditions-part-${{ matrix.id }}", "name: part-${{ matrix.id }}", "a part's artifact is"},
		{"a merge left out", mergeStep, mergeStep + "        if: success()\n", "a step of the job merge runs only if"},
		{"no plan", "    name: Plan\n", "    name: Plan\n    if: false\n", "the plan runs if"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			changed := strings.ReplaceAll(text, tt.from, tt.to)
			if changed == text {
				t.Fatalf("conditions.yml does not hold %q", tt.from)
			}
			if got := strings.Join(conditionsProblems(changed), "; "); !strings.Contains(got, tt.want) {
				t.Errorf("problems = %q, want one with %q", got, tt.want)
			}
		})
	}
}
