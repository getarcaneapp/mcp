// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

package release

import (
	"encoding/base64"
	"net/url"
	"regexp"
	"strings"
	"testing"
)

// formerDocs is where the documentation was up to v3.2.0, and formerBase the
// path its links started with. Neither is whole here, so that this file does
// not have them.
const (
	formerDocs = "docs.jmrp.io" + formerBase
	formerBase = "/" + "arcane-mcp/"
)

// formerAddress is any of the project's former addresses. The base is one
// where a link starts: elsewhere it is part of a file's path.
var formerAddress = regexp.MustCompile(regexp.QuoteMeta(formerRepository) + "|" +
	regexp.QuoteMeta(strings.TrimSuffix(formerDocs, "/")) + "|(?:^|[\\s\"'`(|=}])" + regexp.QuoteMeta(formerBase))

// formerUse is a use of a former address that stays. The expressions write
// OLD where the repository's goes and DOCS where the documentation's does, so
// that this file does not have them.
type formerUse struct {
	files string // which files may have it; empty for all
	form  string // what is on the line; empty for the whole file
	why   string

	inFile, onLine *regexp.Regexp
}

// formerUses is short on purpose: GitHub redirects the repository's former
// address, so a link left behind works and nobody notices it. An entry that no file needs
// any longer fails the test too.
var formerUses = compileFormerUses([]formerUse{
	{form: `github\.com/OLD/v3(?:[^.\w]|\.svg|$)`, why: "the Go module path, which v3 keeps"},
	{files: `^cmd/release_packages/paths\.go$`, form: `module github\.com/OLD/`, why: "the start of the module line of any major version"},
	{files: `^scripts/sonar-fork\.sh$`, form: `github\.com/OLD\(/v\[0-9\]\+\)`, why: "the module path in a coverage profile"},

	// Until the first release from the new address, which brings new names.
	{form: `(?:ghcr|docker)\.io[/-]OLD`, why: "the image"},
	{form: `(?:hub\.docker\.com/r|img\.shields\.io/docker/(?:v|pulls))/OLD`, why: "the image's page on Docker Hub"},
	{files: `^docker/README\.md$`, form: `OLD:(?:latest|X\.Y\.Z)`, why: "the image, by its short name on Docker Hub"},
	{files: `^\.github/workflows/publish-image\.yml$`, form: `^ +repository: OLD$`, why: "the image on Docker Hub"},
	{files: `^scripts/update-server-json-sha\.sh$`, form: `^IMAGE_PATH="OLD"$`, why: "the image"},
	{files: `^test/release/registry_test\.go$`, form: `(?:docker\.io\)|<registry>)/OLD`, why: "the image"},
	{files: `^cmd/audit_package_names/main_test\.go$`, form: `(?:quay\.io|localhost:5000)/OLD`, why: "the image's name in other registries"},
	{form: `io\.github\.OLD`, why: "the name in the MCP Registry"},

	// Names that other sites gave.
	{form: `mcpservers\.org/servers/OLD`, why: "the address of a listing"},
	{form: `manifests/j/OLD`, why: "the path of the winget package"},

	// The versions up to v3.2.0 carry the former address for good.
	{
		files: `^(?:docker/README\.md|site/src/content/docs/(?:es/)?(?:operations/security|development/release|install/(?:mcpb|nuget|pypi))\.md)$`,
		form:  "(?:--repo|-R|--signer-workflow) OLD|identity \"https://github\\.com/OLD/\\.github/workflows/[a-z-]+\\.yml@refs/tags/vX\\.Y\\.Z\"|`OLD`",
		why:   "how to verify those versions",
	},
	{files: `^site/src/content/docs/(?:es/)?changelog\.md$`, form: "`OLD`", why: "the entry that says it moved"},
	{files: `^scripts/update-homebrew-tap\.sh$`, form: `\|OLD\)/releases/download/`, why: "the tap's formula, until a release from the new address replaces it"},
	{files: `^test/release/homebrew_test\.go$`, form: `former, present = "https://github\.com/OLD/releases/"`, why: "the test of that"},
	{files: `^test/release/readme_test\.go$`, why: "the test of the commands that verify a release"},

	{files: `^site/(?:README\.md|src/lib/(?:structured-data(?:\.test)?|built-site\.test)\.mjs)$`, form: `github\.com/OLD#software`, why: "the software's identifier, which the maintainer's own document says too"},
	{files: `^site/(?:README\.md|src/lib/structured-data(?:\.test)?\.mjs)$`, form: `DOCS#software`, why: "the software's former identifier, which no page may have"},

	// Records of what was.
	{files: `^cmd/release_packages/(?:testdata/(?:build_packages\.json|README\.md)|record_test\.go)$`, why: "the packages of v3.1.0"},
	{files: `^(?:test/e2e/coverage-record\.json|site/src/content/docs/(?:es/)?testing/e2e-coverage\.md)$`, why: "the run on record, which names the repository it ran in"},
})

func compileFormerUses(uses []formerUse) []formerUse {
	compile := func(expression string) *regexp.Regexp {
		return regexp.MustCompile(strings.NewReplacer(
			"OLD", regexp.QuoteMeta(formerRepository), "DOCS", regexp.QuoteMeta(formerDocs),
		).Replace(expression))
	}
	for i := range uses {
		uses[i].inFile, uses[i].onLine = compile(uses[i].files), compile(uses[i].form)
	}
	return uses
}

var (
	// plainAddress undoes what hides the address in a link, a badge of
	// shields.io or a regular expression.
	plainAddress = strings.NewReplacer("%2F", "/", "%2f", "/", "arcane--mcp", "arcane-mcp", `\.`, ".", `\/`, "/")
	// base64Run is what may be the base64 of an install button.
	base64Run = regexp.MustCompile(`[A-Za-z0-9+/_%-]{40,}(?:=|%3D)*`)
)

// readings are the line as it is read, and each base64 text in it.
func readings(line string) []string {
	out := []string{plainAddress.Replace(line)}
	for _, run := range base64Run.FindAllString(line, -1) {
		if plain, err := url.PathUnescape(run); err == nil {
			run = plain
		}
		run = strings.NewReplacer("-", "+", "_", "/").Replace(strings.TrimRight(run, "="))
		if decoded, err := base64.RawStdEncoding.DecodeString(run); err == nil {
			out = append(out, plainAddress.Replace(string(decoded)))
		}
	}
	return out
}

// formerAddresses are the lines of text, by number, with a former address in a
// use that may not stay. It counts in used each use that may.
func formerAddresses(path, text string, uses []formerUse, used []int) (lines []int) {
	for i, line := range strings.Split(text, "\n") {
		left := false
		for _, reading := range readings(line) {
			for u, use := range uses {
				if !formerAddress.MatchString(reading) {
					break
				}
				if !use.inFile.MatchString(path) || !use.onLine.MatchString(reading) {
					continue
				}
				used[u]++
				if use.form == "" {
					reading = ""
				}
				reading = use.onLine.ReplaceAllString(reading, " ")
			}
			left = left || formerAddress.MatchString(reading)
		}
		if left {
			lines = append(lines, i+1)
		}
	}
	return lines
}

func TestFormerAddresses(t *testing.T) {
	button := `{"command":"docker","args":["run","` + "ghcr.io/" + formerRepository + `:latest"]}`
	link := `{"url":"https://github.com/` + formerRepository + `/releases/latest"}`
	escaped := strings.ReplaceAll(formerRepository, "/", "%2F")
	for _, tt := range []struct {
		name, path, line string
		left             bool
	}{
		{"a link", "README.md", "https://github.com/" + formerRepository + "/issues", true},
		{"a link to a tag", "README.md", "https://github.com/" + formerRepository + "/v3.2.0/LICENSE", true},
		{"a condition", ".github/workflows/x.yml", "if: github.repository == '" + formerRepository + "'", true},
		{"an expression", "x.go", `^https://github\.com/` + formerRepository + "/releases/", true},
		{"percent-encoded", "README.md", "https://img.shields.io/x?url=" + escaped, true},
		{"in a badge", "README.md", "badge/github-" + strings.ReplaceAll(escaped, "-", "--") + "-blue", true},
		{"in base64", "README.md", "config=" + base64.StdEncoding.EncodeToString([]byte(link)), true},
		{"in base64 of a URL", "README.md", "config=" + url.QueryEscape(base64.StdEncoding.EncodeToString([]byte(link+" "))), true},
		{"beside a use that stays", "README.md", "ghcr.io/" + formerRepository + " of github.com/" + formerRepository, true},
		{"a signer in a workflow", ".github/workflows/x.yml", "--signer-workflow " + formerRepository + "/x", true},
		{"the module", "x.go", `"github.com/` + formerRepository + `/v3/internal/x"`, false},
		{"the module at the end", "go.mod", "module github.com/" + formerRepository + "/v3", false},
		{"the image", "README.md", "docker run ghcr.io/" + formerRepository + ":latest", false},
		{"the image in a button", "README.md", "config=" + base64.StdEncoding.EncodeToString([]byte(button)), false},
		{"the image in a badge", "README.md", "badge/ghcr.io-" + strings.ReplaceAll(escaped, "-", "--") + "-2496ED", false},
		{"a signer in a page", "docker/README.md", "--signer-workflow " + formerRepository + "/x", false},
		{"a record", "test/e2e/coverage-record.json", formerRepository, false},
		{"another project", "README.md", "jmrplens/gitlab-mcp-server", false},
		{"the documentation", "README.md", "[docs](https://" + formerDocs + "faq/)", true},
		{"the documentation without a slash", "README.md", "at " + strings.TrimSuffix(formerDocs, "/") + ".", true},
		{"the documentation in an expression", "x.mjs", `/^https:\/\/docs\.jmrp\.io\` + strings.TrimSuffix(formerBase, "/") + `\/x$/`, true},
		{"another site of that domain", "README.md", "https://docs.jmrp.io/gitlab-mcp-server/", false},
		{"the software's identifier", "site/README.md", "https://" + formerDocs + "#software", false},
		{"a link of a page", "site/src/content/docs/faq.md", "[a](" + formerBase + "faq/)", true},
		{"a link of a component", "site/src/data/home/en.ts", `href: "` + formerBase + `faq/"`, true},
		{"a link after a variable", "x.mjs", "`${ORIGIN}" + formerBase + "faq/`", true},
		{"a file's path", "Dockerfile", "/etc" + formerBase + "x cmd" + formerBase, false},
	} {
		if got := formerAddresses(tt.path, "\n"+tt.line, formerUses, make([]int, len(formerUses))); (len(got) == 1 && got[0] == 2) != tt.left || len(got) > 1 {
			t.Errorf("%s: lines %v of %q", tt.name, got, tt.line)
		}
	}
}

// TestRepository_FormerAddress_OnlyWhereItStays reads every text file git
// tracks.
func TestRepository_FormerAddress_OnlyWhereItStays(t *testing.T) {
	used := make([]int, len(formerUses))
	for _, path := range trackedFiles(t) {
		for _, line := range formerAddresses(path, string(trackedText(t, path)), formerUses, used) {
			t.Errorf("%s:%d has a former address of the project: the repository is %s, the documentation is at https://getarcaneapp.github.io/mcp/ and its links start with /mcp/. If the use has to stay, add it to formerUses with its reason", path, line, presentRepository)
		}
	}
	for u, use := range formerUses {
		if used[u] == 0 {
			t.Errorf("formerUses: nothing needs %q in files %q any longer: delete it", use.form, use.files)
		}
	}
}

// TestGoReleaser_Repository_IsThePresentOne: it has the owner and the name
// apart, where a search for the address does not find them.
func TestGoReleaser_Repository_IsThePresentOne(t *testing.T) {
	var cfg struct {
		Release struct {
			GitHub struct {
				Owner string `yaml:"owner"`
				Name  string `yaml:"name"`
			} `yaml:"github"`
		} `yaml:"release"`
	}
	load(t, ".goreleaser.yml", &cfg)
	if got := cfg.Release.GitHub.Owner + "/" + cfg.Release.GitHub.Name; got != presentRepository {
		t.Errorf("GoReleaser publishes to %s, want %s", got, presentRepository)
	}
}
