#!/usr/bin/env bash
# Copyright (c) 2026 José M. Requena Plens
# SPDX-License-Identifier: BSD-3-Clause

# sonar-fork.sh finds and checks what sonar-fork.yml may analyse: the pull
# request from a fork behind the workflow run that started it (D44).
#
# Usage:
#   scripts/sonar-fork.sh check <directory to write the coverage in>
#   scripts/sonar-fork.sh confirm <pull request's number>
#
# It runs from main. Everything the fork controls is data here: its branch
# name, its tree, and the artifact, which its own workflow run wrote.
#
# `check` runs before the approval, in a job whose token only reads:
#
#   1. The pull request is the open one into main whose head is the run's
#      commit, branch and repository, as GitHub's API tells it. With none (the
#      branch moved on, or the pull request is closed or goes elsewhere) there
#      is nothing to analyse: the script succeeds and sets no output. The same
#      when an open pull request from this repository has that commit:
#      SonarCloud's check belongs to the commit, and a fork that copies one
#      must not replace the result sonar.yml gave it.
#   2. The environment sonar-forks waits for the maintainer's approval, and only
#      main can enter it. GitHub creates an environment that a job names and
#      nobody set up, without protection, and the analysis would then start by
#      itself: docs/repository-settings.md has the commands that create it.
#   3. The tree of that commit holds no symbolic link and no submodule: the
#      scanner would follow a link out of the tree.
#   4. The artifact sonar-coverage of the run holds a Go coverage profile of
#      this module, coverage.out, an lcov report of the JavaScript of site/,
#      npm/ and scripts/, lcov.info, and coverage.py's XML report of the Python
#      of scripts/, coverage-python.xml, and in each every line is one of its
#      format. The three members are read by name, and no archive path is ever
#      written. The scanner reads the files in the job with the token, so all
#      are held to the same.
#
# Any other answer fails. Only then does it write the three files, the job's
# summary, which is what the maintainer reads before approving, and, to
# GITHUB_OUTPUT, `number` and `sha`.
#
# `confirm` runs after the approval, which can come up to 30 days later. It
# asks for the pull request again, by the rules of step 1, and fails unless it
# is still the approved one: closed since, moved on to another commit, or with
# a commit that a pull request from this repository has too, it is refused.
#
# Environment: GH_TOKEN (contents, actions and pull-requests: read), and what
# the runner sets: GITHUB_REPOSITORY, GITHUB_EVENT_PATH, GITHUB_OUTPUT and
# GITHUB_STEP_SUMMARY.
set -euo pipefail

# PR #10's artifact was 14 MB and its profile 150 MB. The lcov report was 52 KB
# when it was added, and the one of the Python 84 KB.
max_archive=67108864
max_profile=536870912
max_lcov=8388608
max_python=8388608

fail() {
  local reason=$1
  echo "::error::$reason"
  exit 1
}

# take writes at most limit bytes of a command's output to a file, and fails
# when there is more or the command does.
take() {
  local limit=$1 file=$2 what=$3 status=0
  shift 3
  "$@" | head -c "$((limit + 1))" > "$file" || status=$?
  (($(wc -c < "$file") <= limit)) || fail "$what is larger than $limit bytes"
  ((status == 0)) || fail "$what cannot be read"
}

# nothing ends a run that has nothing to analyse: in success before the
# approval, as a refusal after it.
nothing() {
  local reason=$1
  [[ "$mode" == check ]] || fail "$reason The approval is refused."
  echo "::notice::$reason"
  exit 0
}

mode=${1:-}
[[ "$mode" =~ ^(check|confirm)$ && -n "${2:-}" ]] ||
  fail "usage: sonar-fork.sh check <directory to write the coverage in> | confirm <pull request's number>"
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
repo="repos/$GITHUB_REPOSITORY"

run=$(jq -r '.workflow_run.id' "$GITHUB_EVENT_PATH")
sha=$(jq -r '.workflow_run.head_sha' "$GITHUB_EVENT_PATH")
fork=$(jq -r '.workflow_run.head_repository.id' "$GITHUB_EVENT_PATH")
[[ "$run" =~ ^[0-9]+$ && "$sha" =~ ^[0-9a-f]{40}$ && "$fork" =~ ^[0-9]+$ ]] ||
  fail "the event names no workflow run of a fork's commit"

# The branch name is compared inside jq and goes nowhere else.
gh api --paginate "$repo/pulls?state=open&per_page=100" > "$work/pulls.json"
number=$(jq -r --slurpfile event "$GITHUB_EVENT_PATH" '
  $event[0].workflow_run as $run | .[]
  | select(.base.ref == "main" and .head.sha == $run.head_sha and .head.ref == $run.head_branch and .head.repo.id == $run.head_repository.id)
  | .number' "$work/pulls.json")
[[ -n "$number" ]] || nothing "No open pull request into main has this head: nothing to analyse."
[[ "$number" =~ ^[1-9][0-9]*$ ]] || fail "more than one pull request has this head"

# sonar.yml analyses a pull request from a branch of this repository, into any
# branch. Another fork's with this commit is no reason to stop: anyone could
# copy a commit to keep it from being analysed.
own=$(jq -r --arg sha "$sha" '.[] | select(.head.sha == $sha and .head.repo.id == .base.repo.id) | .number' "$work/pulls.json")
[[ -z "$own" ]] || nothing "A pull request from this repository has this commit too, and SonarCloud's check belongs to the commit: not analysed again."

if [[ "$mode" == confirm ]]; then
  [[ "$number" == "$2" ]] || fail "the approval was for another pull request"
  echo "Pull request #$number is open and still at $sha."
  exit 0
fi

# Before anything of the fork's is read, and in the job before the one that
# waits: without the protection that one would start by itself.
unprotected="the environment sonar-forks does not wait for the maintainer's approval, or a branch other than main can enter it: docs/repository-settings.md has the commands that set it up"
environment="$repo/environments/sonar-forks"
gh api "$environment" > "$work/environment.json" || fail "$unprotected"
gh api "$environment/deployment-branch-policies" > "$work/branches.json" || fail "$unprotected"
# By name: the repository belongs to an organization, which cannot review.
jq -e --arg maintainer jmrplens --slurpfile branches "$work/branches.json" '
  [.protection_rules[] | select(.type == "required_reviewers") | .reviewers[].reviewer.login] == [$maintainer]
  and .deployment_branch_policy.custom_branch_policies == true
  and [$branches[0].branch_policies[] | [.type, .name]] == [["branch", "main"]]
' "$work/environment.json" > /dev/null || fail "$unprotected"

# A commit names its tree by content: what is read here is what is scanned.
gh api "$repo/git/trees/$sha?recursive=1" > "$work/tree.json"
links=$(jq -r 'if .truncated == false then [.tree[] | select(.mode == "120000" or .mode == "160000")] | length else "unknown" end' "$work/tree.json")
[[ "$links" == 0 ]] || fail "symbolic links or submodules in the tree ($links): not analysed"

# A run that was started again has one artifact per attempt: the newest.
gh api "$repo/actions/runs/$run/artifacts?name=sonar-coverage&per_page=100" > "$work/artifacts.json"
artifact=$(jq -r '[.artifacts[] | select(.name == "sonar-coverage" and .expired == false) | .id] | max' "$work/artifacts.json")
[[ "$artifact" =~ ^[0-9]+$ ]] || fail "the run has no sonar-coverage artifact"
take "$max_archive" "$work/coverage.zip" "the artifact" gh api "$repo/actions/artifacts/$artifact/zip"
take "$max_profile" "$work/coverage.out" "the coverage in the artifact" unzip -p "$work/coverage.zip" coverage.out
# A branch from before sonar.yml wrote these two has none, and needs main's.
take "$max_lcov" "$work/lcov.info" "the JavaScript coverage in the artifact (none, if the branch needs an update from main)" unzip -p "$work/coverage.zip" lcov.info
take "$max_python" "$work/coverage-python.xml" "the Python coverage in the artifact (none, if the branch needs an update from main)" unzip -p "$work/coverage.zip" coverage-python.xml

# Every line is counted, so that no early exit of a pipe can pass for "none".
export LC_ALL=C
header='mode: (set|count|atomic)'
segment='[A-Za-z0-9_][A-Za-z0-9_.-]*'
block="github\.com/jmrplens/arcane-mcp(/v[0-9]+)?/(cmd|internal)(/$segment)*/$segment\.go"
block+=':[0-9]{1,9}\.[0-9]{1,9},[0-9]{1,9}\.[0-9]{1,9} [0-9]{1,9} [0-9]{1,10}'
first=$(head -n 1 "$work/coverage.out" | grep -acxE "$header" || true)
[[ "$first" == 1 ]] || fail "the coverage is not a Go coverage profile"
others=$(tail -n +2 "$work/coverage.out" | grep -acvxE "$block" || true)
[[ "$others" == 0 ]] || fail "the coverage has lines that are not coverage of this module"

# What node --test writes: a source file, then its functions, branches and
# lines with their counts. A name can be that of a dynamic route of the site,
# [...path].md.ts. The scanner reads no function's name.
n='[0-9]{1,9}'
name='([A-Za-z0-9_]|\[(\.\.\.)?[A-Za-z0-9_]+\])[A-Za-z0-9_.-]*'
record="TN:|SF:(site|npm|scripts)(/$name)*/$name\.(js|mjs|ts)|end_of_record"
record+="|(FN|FNDA):$n,[ -~]{1,200}|DA:$n,$n|BRDA:$n,$n,$n,$n|(FNF|FNH|BRF|BRH|LF|LH):$n"
first=$(head -n 1 "$work/lcov.info" | grep -acxE 'TN:' || true)
last=$(tail -n 1 "$work/lcov.info" | grep -acxE 'end_of_record' || true)
[[ "$first$last" == 11 ]] || fail "the JavaScript coverage is not an lcov report"
others=$(grep -acvxE "$record" "$work/lcov.info" || true)
[[ "$others" == 0 ]] || fail "the JavaScript coverage has lines that are not coverage of this repository"

# What coverage.py writes, one element a line. No DOCTYPE and so no entity, no
# text, and an empty <source>: a directory there would be where the scanner
# looks for the files.
rate='[01](\.[0-9]{1,6})?'
condition="branch=\"true\" condition-coverage=\"$n% \\($n/$n\\)\"( missing-branches=\"(exit|$n)(,(exit|$n))*\")?"
record='<coverage( [a-z-]{1,20}="[0-9.]{1,15}")+>|<!-- (Generated by coverage\.py:|Based on) https://[A-Za-z0-9./_-]{1,120} -->'
record+='|<source></source>|<methods/>|</?(sources|packages|classes|lines)>|</(package|class)>'
record+="|<package name=\"[A-Za-z0-9_.-]{1,200}\" line-rate=\"$rate\" branch-rate=\"$rate\" complexity=\"0\">"
record+="|<class name=\"$segment\\.py\" filename=\"scripts(/$segment)*/$segment\\.py\" complexity=\"0\" line-rate=\"$rate\" branch-rate=\"$rate\">"
record+="|<line number=\"$n\" hits=\"$n\"( $condition)?/>"
first=$(head -n 1 "$work/coverage-python.xml" | grep -acxE '<\?xml version="1\.0" \?>' || true)
last=$(tail -n 1 "$work/coverage-python.xml" | grep -acxE '</coverage>' || true)
[[ "$first$last" == 11 ]] || fail "the Python coverage is not a report of coverage.py"
others=$(sed '1d;$d' "$work/coverage-python.xml" | grep -acvxE "[[:blank:]]*($record)" || true)
[[ "$others" == 0 ]] || fail "the Python coverage has lines that are not coverage of this repository"

mkdir -p "$2"
mv "$work/coverage.out" "$work/lcov.info" "$work/coverage-python.xml" "$2"

# What the maintainer approves. A number and a commit, both checked above: nothing
# the fork wrote, such as the title, enters the text.
url="https://github.com/$GITHUB_REPOSITORY"
cat >> "$GITHUB_STEP_SUMMARY" << EOF
### SonarCloud waits for an approval: pull request #$number

- Pull request: [#$number]($url/pull/$number)
- Head commit: [\`$sha\`]($url/pull/$number/commits/$sha)
- Everything it changes, at that commit: [main...${sha:0:12}]($url/compare/main...$sha)

Approving \`sonar-forks\` analyses this commit and no other. SonarCloud's analysers then read the fork's files in a job that can prove this repository's identity: approve only a change you have read. An approval is refused once the pull request is closed or has another head commit. Unanswered, the run fails after 30 days.
EOF
printf 'number=%s\nsha=%s\n' "$number" "$sha" >> "$GITHUB_OUTPUT"
echo "Pull request #$number at $sha: to be analysed once approved."
