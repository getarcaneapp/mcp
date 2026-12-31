// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

package main

import (
	"bytes"
	"cmp"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"slices"
	"strings"
)

// This file reads the two kinds of provenance a release has: the SLSA
// statements about its files, an asset of the release, and the statement PyPI
// keeps about each wheel (PEP 740). It checks what they say and not who signed
// them: release.yml verifies the signatures with gh attestation verify, and
// PyPI verifies those of a wheel when it is uploaded.

// provenanceName is the asset with the statements about the release's files.
// scripts/release_provenance.py writes it, and reads it as this file does: a
// test holds the two to the same answers.
const provenanceName = "arcane-mcp.intoto.jsonl"

// The kinds of statement.
const (
	statementType     = "https://in-toto.io/Statement/v1"
	slsaPredicate     = "https://slsa.dev/provenance/v1"
	pypiPredicateType = "https://docs.pypi.org/attestations/publish/v1"
)

// provenanceSubject is a file a statement is about.
type provenanceSubject struct{ name, digest string }

// inTotoStatement is a statement, as far as it is read here.
type inTotoStatement struct {
	Type          string `json:"_type"`
	PredicateType string `json:"predicateType"`
	Subject       []struct {
		Name   *string `json:"name"`
		Digest struct {
			SHA256 *string `json:"sha256"`
		} `json:"digest"`
	} `json:"subject"`
}

// about are the files the statement is about, each with a name and a digest.
func (s inTotoStatement) about() ([]provenanceSubject, error) {
	if s.Subject == nil {
		return nil, errors.New("the statement's subject is not a list")
	}
	subjects := make([]provenanceSubject, 0, len(s.Subject))
	for _, subject := range s.Subject {
		if subject.Name == nil || subject.Digest.SHA256 == nil {
			return nil, errors.New("a subject is not {name, digest: {sha256}}")
		}
		subjects = append(subjects, provenanceSubject{*subject.Name, *subject.Digest.SHA256})
	}
	return subjects, nil
}

// provenanceSubjects are the files all the lines of the release's provenance
// are about. A line is a statement, or a Sigstore bundle whose DSSE envelope
// has one. An empty line is passed over.
func provenanceSubjects(text []byte) ([]provenanceSubject, error) {
	var all []provenanceSubject
	for i, line := range bytes.Split(text, []byte("\n")) {
		if len(bytes.TrimSpace(line)) == 0 {
			continue
		}
		statement, err := readStatement(line)
		if err != nil {
			return nil, fmt.Errorf("line %d: not JSON of a statement, or a bundle whose DSSE payload is not base64 of that: %w", i+1, err)
		}
		if statement.Type != statementType || statement.PredicateType != slsaPredicate {
			return nil, fmt.Errorf("line %d: not an in-toto v1 statement of SLSA provenance v1", i+1)
		}
		subjects, err := statement.about()
		if err != nil {
			return nil, fmt.Errorf("line %d: %w", i+1, err)
		}
		all = append(all, subjects...)
	}
	return all, nil
}

// readStatement reads the statement of one line.
func readStatement(line []byte) (inTotoStatement, error) {
	var bundle struct {
		Envelope jsontext.Value `json:"dsseEnvelope"`
	}
	if err := json.Unmarshal(line, &bundle); err != nil {
		return inTotoStatement{}, err //nolint:wrapcheck // the caller says what it is about
	}
	if bundle.Envelope != nil {
		var envelope struct {
			Payload []byte `json:"payload"`
		}
		if err := json.Unmarshal(bundle.Envelope, &envelope); err != nil {
			return inTotoStatement{}, err //nolint:wrapcheck // the caller says what it is about
		}
		line = envelope.Payload
	}
	var statement inTotoStatement
	err := json.Unmarshal(line, &statement)
	return statement, err //nolint:wrapcheck // the caller says what it is about
}

// subjectProblems is what differs between the files a provenance names and
// those the release ships.
func subjectProblems(named, shipped []provenanceSubject) []string {
	inOrder := func(a, b provenanceSubject) int {
		return cmp.Or(cmp.Compare(a.name, b.name), cmp.Compare(a.digest, b.digest))
	}
	named, shipped = slices.SortedFunc(slices.Values(named), inOrder), slices.SortedFunc(slices.Values(shipped), inOrder)
	var found []string
	for _, s := range shipped {
		if !slices.Contains(named, s) {
			found = append(found, fmt.Sprintf("%s (%s) ships but no statement names it with that digest", s.name, s.digest))
		}
	}
	once := slices.Compact(slices.Clone(named))
	for _, s := range once {
		if !slices.Contains(shipped, s) {
			found = append(found, fmt.Sprintf("a statement names %s (%s), which the release does not ship", s.name, s.digest))
		}
	}
	if len(once) != len(named) {
		found = append(found, "a subject is named twice")
	}
	return found
}

// pypiPublisher is who PyPI says uploaded a file, by a trusted publisher.
type pypiPublisher struct {
	Kind        string `json:"kind"`
	Repository  string `json:"repository"`
	Workflow    string `json:"workflow"`
	Environment string `json:"environment"`
}

// String is the publisher for a message.
func (p pypiPublisher) String() string {
	return fmt.Sprintf("%s %s %s (environment %q)", p.Kind, p.Repository, p.Workflow, p.Environment)
}

// ourPublisher is the job upload-pypi of release.yml.
var ourPublisher = pypiPublisher{Kind: "GitHub", Repository: "jmrplens/arcane-mcp", Workflow: "release.yml", Environment: "release"}

// checkAttested wants one of the statements in what PyPI's integrity API
// serves for a wheel to be from our publisher, and about that wheel alone.
func checkAttested(document []byte, wheel provenanceSubject) error {
	var provenance struct {
		Version int `json:"version"`
		Bundles []struct {
			Publisher    pypiPublisher `json:"publisher"`
			Attestations []struct {
				Envelope struct {
					Statement []byte `json:"statement"`
				} `json:"envelope"`
			} `json:"attestations"`
		} `json:"attestation_bundles"`
	}
	if err := json.Unmarshal(document, &provenance); err != nil {
		return fmt.Errorf("its provenance cannot be read: %w", err)
	}
	if provenance.Version != 1 {
		return fmt.Errorf("its provenance has the version %d, not 1", provenance.Version)
	}
	upload := describe(statementType, pypiPredicateType, []provenanceSubject{wheel})
	var others []string
	for _, bundle := range provenance.Bundles {
		for _, attestation := range bundle.Attestations {
			said, err := readAttestation(attestation.Envelope.Statement)
			if err != nil {
				return fmt.Errorf("a statement of its provenance cannot be read: %w", err)
			}
			if bundle.Publisher == ourPublisher && said == upload {
				return nil
			}
			others = append(others, bundle.Publisher.String()+": "+said)
		}
	}
	return fmt.Errorf("its provenance has no %s from %s; it has [%s]", upload, ourPublisher, strings.Join(others, "; "))
}

// readAttestation says what the statement of an attestation is and which files
// it is about, all of them.
func readAttestation(data []byte) (string, error) {
	var statement inTotoStatement
	if err := json.Unmarshal(data, &statement); err != nil {
		return "", err //nolint:wrapcheck // the caller says what it is about
	}
	subjects, err := statement.about()
	return describe(statement.Type, statement.PredicateType, subjects), err
}

// describe is a statement in one line: its kind, and each file as it would be
// quoted, so that two that differ never read the same.
func describe(kind, predicate string, subjects []provenanceSubject) string {
	return fmt.Sprintf("%q of %q about %q", kind, predicate, subjects)
}
