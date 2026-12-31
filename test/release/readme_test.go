// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

package release

import (
	"regexp"
	"slices"
	"strings"
	"testing"
)

// attestationCommand is one `gh attestation verify` command in prose: from
// its name to the end of the line, over the lines a backslash continues, or
// to the backquote that closes a span of code.
var attestationCommand = regexp.MustCompile("gh attestation verify(?:\\\\\n|[^\n`])*")

// The repository's address, and the one it had up to v3.2.0, which the
// signatures of those versions name for good.
const (
	presentRepository = "getarcaneapp/mcp"
	formerRepository  = "jmrplens/arcane-mcp"
)

// attestationRepository is the repository a command asks for.
var attestationRepository = regexp.MustCompile(`(?:--repo|-R)[ =](\S+)`)

// wrongAttestations are the commands of text that verify an attestation of
// this repository and do not do it well, each with the reason:
//
//   - one that does not name the workflow that signed it accepts what any
//     workflow of the repository attests;
//   - one whose signer is not in the repository it asks for accepts nothing;
//   - GitHub's store has nothing under the former address since the move, so
//     a command with it reads a bundle.
func wrongAttestations(text string) (wrong []string) {
	for _, command := range attestationCommand.FindAllString(text, -1) {
		if !strings.Contains(command, formerRepository) && !strings.Contains(command, presentRepository) {
			continue
		}
		signedIn := func(repository string) bool {
			return slices.ContainsFunc([]string{"release.yml", "publish-image.yml"}, func(workflow string) bool {
				path := repository + "/.github/workflows/" + workflow
				return strings.Contains(command, "--signer-workflow "+path) ||
					strings.Contains(command, `--cert-identity "https://github.com/`+path+"@refs/tags/")
			})
		}
		asked := ""
		if m := attestationRepository.FindStringSubmatch(command); len(m) == 2 {
			asked = m[1]
		}
		switch {
		case !signedIn(formerRepository) && !signedIn(presentRepository):
			wrong = append(wrong, command+": it does not name the workflow that signs: add --signer-workflow")
		case asked != "" && !signedIn(asked):
			wrong = append(wrong, command+": the signer is not in the repository it asks for")
		case asked == formerRepository && !strings.Contains(command, "--bundle"):
			wrong = append(wrong, command+": GitHub's store answers 404 for the former address: add --bundle or --bundle-from-oci")
		}
	}
	return wrong
}

func TestWrongAttestations(t *testing.T) {
	const (
		signer   = "--signer-workflow getarcaneapp/mcp/.github/workflows/"
		identity = `--cert-identity "https://github.com/getarcaneapp/mcp/.github/workflows/`
		former   = "--signer-workflow jmrplens/arcane-mcp/.github/workflows/"

		unsigned = "does not name the workflow that signs"
		another  = "not in the repository it asks for"
		offline  = "answers 404 for the former address"
	)
	for _, tt := range []struct{ name, text, want string }{
		{"only the repository", "gh attestation verify f --repo getarcaneapp/mcp\n", unsigned},
		{"only the former repository", "gh attestation verify f --bundle b --repo jmrplens/arcane-mcp\n", unsigned},
		{"only the image", "gh attestation verify oci://ghcr.io/jmrplens/arcane-mcp:1 --owner jmrplens\n", unsigned},
		{"signer on the next line", "gh attestation verify f -R getarcaneapp/mcp \\\n  " + signer + "release.yml\n", ""},
		{"identity at the tag", "gh attestation verify f -R getarcaneapp/mcp " + identity + "publish-image.yml@refs/tags/v1\"\n", ""},
		{"a workflow that signs no release", "gh attestation verify f -R getarcaneapp/mcp " + signer + "scorecard.yml\n", unsigned},
		{"signer of the command below", "gh attestation verify f -R getarcaneapp/mcp\ncosign x " + signer + "release.yml\n", unsigned},
		{"signer outside the code span", "`gh attestation verify f -R getarcaneapp/mcp`, or " + signer + "release.yml", unsigned},
		{"the command's name alone", "(`gh attestation verify` on that path) getarcaneapp/mcp", ""},
		{"former signer, present repository", "gh attestation verify f --bundle b --repo getarcaneapp/mcp " + former + "release.yml\n", another},
		{"present signer, former repository", "gh attestation verify f --bundle b --repo jmrplens/arcane-mcp " + signer + "release.yml\n", another},
		{"former repository from the store", "gh attestation verify f --repo jmrplens/arcane-mcp " + former + "release.yml\n", offline},
		{"former repository from a bundle", "gh attestation verify f --bundle b --repo jmrplens/arcane-mcp " + former + "release.yml\n", ""},
		{"former repository from the registry", "gh attestation verify oci://i --bundle-from-oci --repo jmrplens/arcane-mcp " + former + "publish-image.yml\n", ""},
		{"former owner", "gh attestation verify f --owner jmrplens " + former + "release.yml\n", ""},
		{"another project", "gh attestation verify f --repo cli/cli\n", ""},
	} {
		got := strings.Join(wrongAttestations(tt.text), "\n")
		if (got == "") != (tt.want == "") || !strings.Contains(got, tt.want) {
			t.Errorf("%s: wrongAttestations = %q, want %q", tt.name, got, tt.want)
		}
	}
}

// TestDocs_AttestationCommands_NameTheSigner reads every Markdown page git
// tracks and the release notes' footer. scorecard.yml runs an image that only
// a tag names in a job with an OIDC identity of this repository, and
// cmd/audit_workflow_pins/policy.go accepts it because the documented commands
// refuse that identity.
func TestDocs_AttestationCommands_NameTheSigner(t *testing.T) {
	commands := 0
	for _, path := range trackedFiles(t) {
		if path != ".goreleaser.yml" && !strings.HasSuffix(path, ".md") && !strings.HasSuffix(path, ".mdx") {
			continue
		}
		text := strings.ReplaceAll(string(trackedText(t, path)), "\r\n", "\n")
		commands += strings.Count(text, "gh attestation verify")
		for _, wrong := range wrongAttestations(text) {
			t.Errorf("%s: %s", path, wrong)
		}
	}
	if commands < 10 {
		t.Fatalf("only %d commands were read: the list of tracked files is not the repository's", commands)
	}
}

// TestReadme_ArcaneVersions holds the two Arcane versions the README names to
// the ones the site shows, which make check-site-stats counts: the release
// the catalog is built from and the one of the last recorded e2e run. The
// counts beside them are cmd/audit_doc_names'.
func TestReadme_ArcaneVersions(t *testing.T) {
	var stats struct {
		Arcane string `json:"arcane"`
		E2E    struct {
			Arcane string `json:"arcane"`
		} `json:"e2e"`
	}
	readJSON(t, "site/src/data/stats.json", &stats)
	named := regexp.MustCompile(`\b(in|against) Arcane (v\d+\.\d+\.\d+)`).FindAllStringSubmatch(string(trackedText(t, "README.md")), -1)
	got := make([]string, len(named))
	for i, m := range named {
		got[i] = m[1] + " " + m[2]
	}
	if want := []string{"in " + stats.Arcane, "against " + stats.E2E.Arcane}; !slices.Equal(got, want) {
		t.Errorf("README.md names Arcane %q, want %q", got, want)
	}
}
