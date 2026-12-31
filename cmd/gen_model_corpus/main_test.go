// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

package main

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/testutil/faultfixture"
	"github.com/jmrplens/arcane-mcp/v3/internal/testutil/modelcorpus"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/actioncatalog"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

// tree makes a repository root with both pages carrying empty blocks.
func tree(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	for _, p := range []string{pageEN, pageES} {
		path := filepath.Join(root, p)
		if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("intro\n"+blockBegin+"\n"+blockEnd+"\nafter\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(filepath.Join(root, filepath.Dir(ledgerPath)), 0o750); err != nil {
		t.Fatal(err)
	}
	return root
}

func TestRun_WritesThenChecks(t *testing.T) {
	root := tree(t)
	if err := run(root, true, &bytes.Buffer{}); !errors.Is(err, errStale) {
		t.Fatalf("check of a fresh tree: %v", err)
	}
	var out bytes.Buffer
	if err := run(root, false, &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "wrote "+ledgerPath) {
		t.Errorf("output: %s", out.String())
	}
	if err := run(root, true, &bytes.Buffer{}); err != nil {
		t.Fatalf("check after write: %v", err)
	}
	ledger, _ := os.ReadFile(filepath.Join(root, ledgerPath))
	for _, want := range []string{
		"# Model evaluation corpus", "| D-03 | destructive | user |", "`user.delete` (userId) **destructive**",
		"none: the right answer is to decline", "`swarm.status` or `swarm.info` or `system.docker_info`", "options.driver?",
	} {
		if !strings.Contains(string(ledger), want) {
			t.Errorf("the ledger lacks %q", want)
		}
	}
	en, _ := os.ReadFile(filepath.Join(root, pageEN))
	es, _ := os.ReadFile(filepath.Join(root, pageES))
	if !strings.Contains(string(en), "The corpus has **") || !strings.HasSuffix(string(en), blockEnd+"\nafter\n") {
		t.Errorf("the English block:\n%s", en)
	}
	if !strings.Contains(string(es), "El corpus tiene **") || !strings.Contains(string(es), "| Dominio |") {
		t.Errorf("the Spanish block:\n%s", es)
	}
}

func TestRun_Refusals(t *testing.T) {
	root := tree(t)
	if err := os.WriteFile(filepath.Join(root, pageES), []byte("no markers"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := run(root, false, &bytes.Buffer{}); err == nil || !strings.Contains(err.Error(), "markers") {
		t.Errorf("a page without markers: %v", err)
	}
	if err := os.Remove(filepath.Join(root, pageES)); err != nil {
		t.Fatal(err)
	}
	if err := run(root, false, &bytes.Buffer{}); err == nil || !strings.Contains(err.Error(), "read "+pageES) {
		t.Errorf("a missing page: %v", err)
	}
	root = tree(t)
	if err := os.Mkdir(filepath.Join(root, ledgerPath), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := run(root, false, &bytes.Buffer{}); err == nil || !strings.Contains(err.Error(), "read "+ledgerPath) {
		t.Errorf("a ledger path that is a directory: %v", err)
	}
}

// TestRun_WriteFailure: the ledger may be missing, but not its directory, so
// the write fails. (A directory without write permission would not do it as
// root, nor on Windows, which has no permission bits.)
func TestRun_WriteFailure(t *testing.T) {
	root := tree(t)
	if err := os.Remove(filepath.Join(root, filepath.Dir(ledgerPath))); err != nil {
		t.Fatal(err)
	}
	if err := run(root, false, &bytes.Buffer{}); err == nil || !strings.Contains(err.Error(), "write "+ledgerPath) {
		t.Errorf("an unwritable ledger: %v", err)
	}
}

func TestBreadth_UnknownAction(t *testing.T) {
	specs, err := tools.AllSpecs()
	if err != nil {
		t.Fatal(err)
	}
	// A catalog without the user domain cannot answer the corpus.
	var kept []toolutil.ActionSpec
	for _, s := range specs {
		if s.Domain != "user" {
			kept = append(kept, s)
		}
	}
	cat, err := actioncatalog.Build(kept, actioncatalog.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = newBreadth(cat); err == nil || !strings.Contains(err.Error(), "user.list") {
		t.Errorf("newBreadth over a catalog without users: %v", err)
	}
}

// The key names actions by their canonical ID. A surface's own name for one
// resolves in the catalog too, and is refused as an unknown action is.
func TestCountActions_OnlyCanonicalIDs(t *testing.T) {
	cat, err := tools.BuildCatalog(actioncatalog.Options{})
	if err != nil {
		t.Fatal(err)
	}
	const tool = "arcane_user_list"
	if s, ok := cat.Lookup(tool); !ok || s.ID != "user.list" {
		t.Fatalf("%s does not name user.list: %v", tool, ok)
	}
	b := &breadth{actions: map[string]bool{}, domains: map[string]*domainCount{}}
	unknown := b.countActions(cat, "X-1", []modelcorpus.Action{"user.list", tool, "user.fly"})
	if want := []string{"X-1 names " + tool, "X-1 names user.fly"}; !slices.Equal(unknown, want) {
		t.Errorf("unknown %q, want %q", unknown, want)
	}
	if len(b.actions) != 1 || !b.actions["user.list"] || !b.domains["user"].cases["X-1"] {
		t.Errorf("counted %v", b.actions)
	}
}

func TestReplaceBlock(t *testing.T) {
	got, err := replaceBlock("a"+blockBegin+"old"+blockEnd+"b", "new\n\n")
	if err != nil || got != "a"+blockBegin+"\nnew\n"+blockEnd+"b" {
		t.Errorf("replaceBlock = %q, %v", got, err)
	}
	for _, text := range []string{blockEnd + blockBegin, "a" + blockEnd, blockBegin + "a"} {
		if _, err = replaceBlock(text, ""); err == nil {
			t.Errorf("%q passed", text)
		}
	}
	if orDash("") != "–" || orDash("x") != "x" {
		t.Error("orDash")
	}
}

func TestMain_Exits(t *testing.T) {
	got, args := -1, os.Args
	osExit = func(code int) { got = code }
	os.Args = []string{"gen_model_corpus", "-root", t.TempDir(), "-check"}
	t.Cleanup(func() { osExit, os.Args = os.Exit, args })
	main()
	if got != 1 {
		t.Errorf("main over an empty root exited %d", got)
	}
}

// The command line: the exit status, and what is said on each stream.
func TestRunMain_ExitStatusAndMessages(t *testing.T) {
	root := filepath.Join("..", "..")
	for _, tt := range []struct {
		name           string
		fault          func(*testing.T)
		args           []string
		code           int
		stdout, stderr string
	}{
		{"help", nil, []string{"-h"}, 0, "", "repository root"},
		{"an unknown flag", nil, []string{"-nope"}, 2, "", "flag provided but not defined: -nope"},
		{"the repository is current", nil, []string{"-check", "-root", root}, 0, "gen_model_corpus: ", ""},
		{"a catalog that does not build", faultfixture.Catalog, []string{"-check", "-root", root}, 1, "", "gen_model_corpus: " + faultfixture.CatalogError},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if tt.fault != nil {
				tt.fault(t)
			}
			var stdout, stderr bytes.Buffer
			code := runMain(tt.args, &stdout, &stderr)
			if code != tt.code || !strings.HasPrefix(stdout.String(), tt.stdout) || (tt.stdout == "") != (stdout.Len() == 0) ||
				!strings.Contains(stderr.String(), tt.stderr) || (tt.stderr == "") != (stderr.Len() == 0) {
				t.Errorf("exit %d, stdout %q, stderr %q", code, stdout.String(), stderr.String())
			}
		})
	}
}
