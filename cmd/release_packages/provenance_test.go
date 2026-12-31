// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

package main

import (
	"encoding/base64"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const (
	// aStatement is a statement about files, for its list of them.
	aStatement = `{"_type":"https://in-toto.io/Statement/v1","predicateType":"https://slsa.dev/provenance/v1","predicate":{},"subject":`
	digestA    = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	digestB    = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	aboutA     = aStatement + `[{"name":"a","digest":{"sha256":"` + digestA + `"}}]}`
	aboutB     = aStatement + `[{"name":"b","digest":{"sha256":"` + digestB + `","sha1":"x"}}]}`
	// realBundles is where test/release keeps a bundle GitHub made.
	realBundles = "../../test/release/testdata/provenance"
)

// inBundle is a statement in a Sigstore bundle, as actions/attest writes one.
func inBundle(statement string) string {
	return `{"mediaType":"application/vnd.dev.sigstore.bundle.v0.3+json","dsseEnvelope":{"payloadType":"application/vnd.in-toto+json","payload":"` +
		base64.StdEncoding.EncodeToString([]byte(statement)) + `","signatures":[]}}`
}

// A provenanceCase is a provenance and the subjects in it, or the start of the
// refusal.
type provenanceCase struct {
	name, text string
	want       []provenanceSubject
	refusal    string
}

// provenanceCases are read by this command and by scripts/release_provenance.py.
func provenanceCases(t *testing.T) []provenanceCase {
	t.Helper()
	bundle, err := os.ReadFile(filepath.Join(realBundles, "github_provenance_demo-0.0.12-py3-none-any-bundle.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	const (
		notJSON     = "line 1: not JSON of a statement, or a bundle whose DSSE payload is not base64 of that: "
		notSLSA     = "line 1: not an in-toto v1 statement of SLSA provenance v1"
		notAList    = "line 1: the statement's subject is not a list"
		notASubject = "line 1: a subject is not {name, digest: {sha256}}"
	)
	a, b := provenanceSubject{"a", digestA}, provenanceSubject{"b", digestB}
	return []provenanceCase{
		{"a statement", aboutA, []provenanceSubject{a}, ""},
		{"two lines, a bundle and empty ones", "\n" + aboutA + "\n \n" + inBundle(aboutB) + "\n", []provenanceSubject{a, b}, ""},
		{"the same twice", aboutA + "\n" + aboutA, []provenanceSubject{a, a}, ""},
		{"no subject", aStatement + "[]}", nil, ""},
		{"nothing", "", nil, ""},
		{"a real bundle", string(bundle), []provenanceSubject{{
			"github_provenance_demo-0.0.12-py3-none-any.whl", "ae57936def59bc4c75edd3a837d89bcefc6d3a5e31d55a6fa7a71624f92c3c3b",
		}}, ""},
		{"not JSON", "{", nil, notJSON},
		{"not an object", `"x"`, nil, notJSON},
		{"null", "null", nil, notSLSA},
		{"the second line", aboutA + "\nx", nil, "line 2: not JSON"},
		{"a payload that is not base64", `{"dsseEnvelope":{"payload":"%%%"}}`, nil, notJSON},
		{"a payload that is not a text", `{"dsseEnvelope":{"payload":7}}`, nil, notJSON},
		{"no payload", `{"dsseEnvelope":{}}`, nil, notJSON},
		{"no envelope", strings.Replace(aboutA, "{", `{"dsseEnvelope":null,`, 1), nil, notJSON},
		{"a payload that is not JSON", inBundle("x"), nil, notJSON},
		{"another type", strings.Replace(aboutA, "Statement/v1", "Statement/v0.1", 1), nil, notSLSA},
		{"another predicate", strings.Replace(aboutA, "slsa.dev", "example.com", 1), nil, notSLSA},
		{"other letters", strings.Replace(aboutA, "_type", "_TYPE", 1), nil, notSLSA},
		{"subject missing", strings.Replace(aboutA, "subject", "object", 1), nil, notAList},
		{"subject null", aStatement + "null}", nil, notAList},
		{"subject not a list", aStatement + `{"name":"x"}}`, nil, notJSON},
		{"a subject that is a text", aStatement + `["x"]}`, nil, notJSON},
		{"a name that is a number", strings.Replace(aboutA, `"a"`, "7", 1), nil, notJSON},
		{"no name", strings.Replace(aboutA, `"name"`, `"file"`, 1), nil, notASubject},
		{"no digest", aStatement + `[{"name":"a"}]}`, nil, notASubject},
		{"another digest", strings.Replace(aboutA, "sha256", "sha512", 1), nil, notASubject},
	}
}

func TestProvenanceSubjects_Lines_Read(t *testing.T) {
	for _, c := range provenanceCases(t) {
		got, err := provenanceSubjects([]byte(c.text))
		if !slices.Equal(got, c.want) || (err == nil) != (c.refusal == "") || err != nil && !strings.HasPrefix(err.Error(), c.refusal) {
			t.Errorf("%s: %q and %v, want %q and %q", c.name, got, err, c.want, c.refusal)
		}
	}
}

// TestProvenanceSubjects_Script_SameAnswers gives the same provenances to
// scripts/release_provenance.py, which writes the asset and checks it before
// the release is published: both read the same subjects, or refuse.
func TestProvenanceSubjects_Script_SameAnswers(t *testing.T) {
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 is not on PATH")
	}
	cases := provenanceCases(t)
	texts := make([]string, 0, len(cases))
	for _, c := range cases {
		texts = append(texts, c.text)
	}
	const code = `
import json, sys
sys.path.insert(0, "../../scripts")
import release_provenance as p
def read(text):
    try:
        return [[name, digest] for digest, name in p.named_subjects(text)]
    except ValueError:
        return None
print(json.dumps([read(text) for text in json.load(sys.stdin)]))
`
	cmd := exec.CommandContext(t.Context(), python, "-c", code)
	cmd.Env = append(os.Environ(), "PYTHONDONTWRITEBYTECODE=1")
	cmd.Stdin = strings.NewReader(string(asJSON(t, texts)))
	out, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	var answers [][][2]string
	if err = json.Unmarshal(out, &answers); err != nil || len(answers) != len(cases) {
		t.Fatalf("%v in %s", err, out)
	}
	for i, c := range cases {
		var subjects []provenanceSubject
		for _, s := range answers[i] {
			subjects = append(subjects, provenanceSubject{s[0], s[1]})
		}
		if (answers[i] == nil) != (c.refusal != "") || !slices.Equal(subjects, c.want) {
			t.Errorf("%s: the script reads %q, want %q (refusal %q)", c.name, answers[i], c.want, c.refusal)
		}
	}
}

func TestSubjectProblems_NamedAndShipped_Compared(t *testing.T) {
	a, b, c := provenanceSubject{"a", digestA}, provenanceSubject{"b", digestB}, provenanceSubject{"c", digestA}
	other := provenanceSubject{"a", digestB}
	const (
		ships = " ships but no statement names it with that digest"
		names = ", which the release does not ship"
	)
	for _, test := range []struct {
		name           string
		named, shipped []provenanceSubject
		want           []string
	}{
		{"the same in another order", []provenanceSubject{b, a}, []provenanceSubject{a, b}, nil},
		{"none", nil, nil, nil},
		{"two missing", nil, []provenanceSubject{b, a}, []string{"a (" + digestA + ")" + ships, "b (" + digestB + ")" + ships}},
		{"two more", []provenanceSubject{c, a, b}, []provenanceSubject{b}, []string{"a statement names a (" + digestA + ")" + names, "a statement names c (" + digestA + ")" + names}},
		{"another digest", []provenanceSubject{other}, []provenanceSubject{a}, []string{"a (" + digestA + ")" + ships, "a statement names a (" + digestB + ")" + names}},
		{"twice", []provenanceSubject{a, b, a}, []provenanceSubject{a, b}, []string{"a subject is named twice"}},
	} {
		if got := subjectProblems(test.named, test.shipped); !slices.Equal(got, test.want) {
			t.Errorf("%s: %q, want %q", test.name, got, test.want)
		}
	}
}

func TestCheckAttested_Provenance_OursAndAboutTheWheel(t *testing.T) {
	wheel := provenanceSubject{"a.whl", digestA}
	statement := func(kind, predicate, subjects string) []byte {
		return []byte(`{"_type":"` + kind + `","predicateType":"` + predicate + `","subject":[` + subjects + `],"predicate":null}`)
	}
	const (
		aboutIt = `{"name":"a.whl","digest":{"sha256":"` + digestA + `"}}`
		none    = "its provenance has no "
	)
	good := statement(statementType, pypiPredicateType, aboutIt)
	by := func(kind, repository, workflow, environment string) pypiPublisher {
		return pypiPublisher{Kind: kind, Repository: repository, Workflow: workflow, Environment: environment}
	}
	for _, c := range []struct {
		name     string
		document []byte
		want     string
	}{
		{"ours", attestedBy(t, ourPublisher, good), ""},
		{"ours after another", attestedBy(t, ourPublisher, statement(statementType, slsaPredicate, aboutIt), good), ""},
		{"another kind", attestedBy(t, by("GitLab", "jmrplens/arcane-mcp", "release.yml", "release"), good), none},
		{"another repository", attestedBy(t, by("GitHub", "x/arcane-mcp", "release.yml", "release"), good), none},
		{"another workflow", attestedBy(t, by("GitHub", "jmrplens/arcane-mcp", "ci.yml", "release"), good), none},
		{"another environment", attestedBy(t, by("GitHub", "jmrplens/arcane-mcp", "release.yml", ""), good), none},
		{"another type", attestedBy(t, ourPublisher, statement("x", pypiPredicateType, aboutIt)), none},
		{"another predicate", attestedBy(t, ourPublisher, statement(statementType, slsaPredicate, aboutIt)), none},
		{"another file", attestedBy(t, ourPublisher, statement(statementType, pypiPredicateType, strings.Replace(aboutIt, "a.whl", "b.whl", 1))), none},
		{"another digest", attestedBy(t, ourPublisher, statement(statementType, pypiPredicateType, strings.Replace(aboutIt, digestA, digestB, 1))), none},
		{"more than the file", attestedBy(t, ourPublisher, statement(statementType, pypiPredicateType, aboutIt+","+aboutIt)), none},
		{"about nothing", attestedBy(t, ourPublisher, statement(statementType, pypiPredicateType, "")), none},
		{"no statement", attestedBy(t, ourPublisher), none},
		{"not JSON", []byte("x"), "its provenance cannot be read: "},
		{"another version", []byte(`{"version":2,"attestation_bundles":[]}`), "its provenance has the version 2, not 1"},
		{"a statement that is not JSON", attestedBy(t, ourPublisher, []byte("x")), "a statement of its provenance cannot be read: "},
		{"a statement without files", attestedBy(t, ourPublisher, []byte("{}")), "a statement of its provenance cannot be read: the statement's subject is not a list"},
	} {
		err := checkAttested(c.document, wheel)
		if (err == nil) != (c.want == "") || err != nil && !strings.HasPrefix(err.Error(), c.want) {
			t.Errorf("%s: %v, want %q", c.name, err, c.want)
		}
	}
	err := checkAttested(attestedBy(t, by("GitHub", "x/y", "z.yml", ""), good), wheel)
	const said = `"https://in-toto.io/Statement/v1" of "https://docs.pypi.org/attestations/publish/v1" about [{"a.whl" "` + digestA + `"}]`
	if want := none + said + ` from GitHub jmrplens/arcane-mcp release.yml (environment "release"); it has [GitHub x/y z.yml (environment ""): ` + said + "]"; err == nil || err.Error() != want {
		t.Errorf("%v\nwant\n%s", err, want)
	}
}
