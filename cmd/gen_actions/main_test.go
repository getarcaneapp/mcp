// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

package main

import (
	"bytes"
	"go/format"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/api"
	"github.com/jmrplens/arcane-mcp/v3/cmd/internal/fileheader"
	"github.com/jmrplens/arcane-mcp/v3/internal/inventory"
	"github.com/jmrplens/arcane-mcp/v3/internal/openapi"
	"github.com/jmrplens/arcane-mcp/v3/internal/testutil/faultfixture"
)

func TestRun_RepositoryIsCurrent(t *testing.T) {
	if err := run(filepath.Join("..", ".."), true); err != nil {
		t.Fatalf("generated files are stale: %v", err)
	}
}

func TestRun_WriteThenCheck_Current(t *testing.T) {
	root := t.TempDir()
	if err := run(root, true); err == nil || !strings.Contains(err.Error(), "stale generated files") {
		t.Fatalf("check on an empty tree = %v, want stale", err)
	}
	if err := run(root, false); err != nil {
		t.Fatalf("write: %v", err)
	}
	for _, f := range []string{"zz_generated_domains.go", "container/zz_generated_actions.go", "container/actions.go", "container/doc.go"} {
		if _, err := os.Stat(filepath.Join(root, toolsDir, f)); err != nil {
			t.Errorf("%s not written: %v", f, err)
		}
	}
	doc, _ := os.ReadFile(filepath.Join(root, toolsDir, "swarmservice", "doc.go"))
	if !strings.HasPrefix(string(doc), fileheader.Go+"// Package swarmservice holds the catalog actions of Arcane's swarm_service domain") {
		t.Errorf("doc.go = %q", doc)
	}
	if err := run(root, true); err != nil {
		t.Fatalf("check after write: %v", err)
	}

	// Hand-owned files survive a regeneration untouched.
	overlay := filepath.Join(root, toolsDir, "container", "actions.go")
	if err := os.WriteFile(overlay, []byte("package container // edited\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := run(root, false); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(overlay); string(got) != "package container // edited\n" {
		t.Fatalf("overlay overwritten: %q", got)
	}

	// Stale and missing files are named.
	gen := filepath.Join(root, toolsDir, "volume", "zz_generated_actions.go")
	if err := os.WriteFile(gen, []byte("stale"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(root, toolsDir, "image", "doc.go")); err != nil {
		t.Fatal(err)
	}
	err := run(root, true)
	if err == nil || !strings.Contains(err.Error(), filepath.Join(toolsDir, "volume", "zz_generated_actions.go")) ||
		!strings.Contains(err.Error(), filepath.Join(toolsDir, "image", "doc.go")+" (missing)") {
		t.Fatalf("check = %v", err)
	}
}

// TestMain_PassesTheExitCodeOn reaches main through the exit seam.
func TestMain_PassesTheExitCodeOn(t *testing.T) {
	code, args := -1, os.Args
	osExit = func(c int) { code = c }
	os.Args = []string{"gen_actions", "-check", "-root", t.TempDir()}
	t.Cleanup(func() { osExit, os.Args = os.Exit, args })
	main()
	if code != 1 {
		t.Errorf("-check over an empty root: exit %d, want 1", code)
	}
}

// TestRealMain_ExitStatusAndMessage: 0 when the files are current, 1 with the
// reason when they are not or the inventory does not load, 2 for bad usage.
func TestRealMain_ExitStatusAndMessage(t *testing.T) {
	var stderr bytes.Buffer
	if code := realMain([]string{"-check", "-root", filepath.Join("..", "..")}, &stderr); code != 0 || stderr.Len() != 0 {
		t.Errorf("the repository: exit %d, %q", code, stderr.String())
	}
	if code := realMain([]string{"-nope"}, &stderr); code != 2 || !strings.Contains(stderr.String(), "-nope") {
		t.Errorf("an unknown flag: exit %d, %q", code, stderr.String())
	}
	faultfixture.Inventory(t)
	stderr.Reset()
	if code := realMain([]string{"-root", t.TempDir()}, &stderr); code != 1 || !strings.HasPrefix(stderr.String(), "gen_actions: "+faultfixture.InventoryError) {
		t.Errorf("an actions.yaml that does not parse: exit %d, %q", code, stderr.String())
	}
}

// A domain or an action whose name makes no Go identifier stops the
// generator, naming it. A bad domain name stops it before it writes.
func TestRun_NamesThatMakeNoGo_Refused(t *testing.T) {
	actions := string(api.Actions)
	for _, tt := range []struct {
		name, old, renamed, want string
		written                  bool
	}{
		{"domain", "domain: activity,", "domain: activity log,", "format domain index: ", false},
		{"action", "domain: volume, action: list}", "domain: volume, action: list all}", "volume: format: ", true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			renamed := strings.ReplaceAll(actions, tt.old, tt.renamed)
			if renamed == actions {
				t.Fatalf("api/actions.yaml has no %q: name another entry", tt.old)
			}
			faultfixture.Actions(t, renamed)
			root := t.TempDir()
			if err := run(root, false); err == nil || !strings.HasPrefix(err.Error(), tt.want) {
				t.Errorf("run = %v, want %q", err, tt.want)
			}
			if _, err := os.Stat(filepath.Join(root, toolsDir)); (err == nil) != tt.written {
				t.Errorf("packages written: %v, want %v", err == nil, tt.written)
			}
		})
	}
}

// The scaffold of a new domain is as gofmt writes it, so a new package
// passes the formatter without an edit.
func TestRenderOverlayScaffold_IsGofmtClean(t *testing.T) {
	src := renderOverlayScaffold("swarmservice", "swarm_service")
	formatted, err := format.Source(src)
	if err != nil || !bytes.Equal(src, formatted) {
		t.Errorf("gofmt changes the scaffold (%v):\n%s", err, src)
	}
	if !bytes.Contains(src, []byte("\npackage swarmservice\n")) || bytes.Count(src, []byte("the swarm_service domain")) != 2 {
		t.Errorf("the scaffold does not name its package and domain:\n%s", src)
	}
}

// TestRun_EveryWrittenFile_OpensWithTheFileHeader holds every Go file the
// generator writes, generated or scaffolded for a new domain, to the
// copyright and license header cmd/audit_file_headers judges, above the
// "Code generated" line and the package doc comment.
func TestRun_EveryWrittenFile_OpensWithTheFileHeader(t *testing.T) {
	root := t.TempDir()
	if err := run(root, false); err != nil {
		t.Fatalf("write: %v", err)
	}
	for _, f := range []string{"zz_generated_domains.go", "container/zz_generated_actions.go", "container/actions.go", "container/doc.go"} {
		got, err := os.ReadFile(filepath.Join(root, toolsDir, f))
		if err != nil {
			t.Fatal(err)
		}
		if !strings.HasPrefix(string(got), fileheader.Go) {
			t.Errorf("%s opens with %q, want the file header", f, got[:min(len(got), 80)])
		}
	}
}

func TestRun_UnwritableRoot_ReturnsError(t *testing.T) {
	root := t.TempDir()
	// internal/tools is a file, so no package directory can be created.
	if err := os.MkdirAll(filepath.Join(root, "internal"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, toolsDir), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := run(root, false); err == nil || !strings.Contains(err.Error(), "create ") {
		t.Fatalf("err = %v", err)
	}
	// A directory where the generated file should be cannot be written.
	root = t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, toolsDir, "activity", "zz_generated_actions.go"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := run(root, false); err == nil || !strings.Contains(err.Error(), "write ") {
		t.Fatalf("err = %v", err)
	}
}

func TestRun_UnwritableScaffold_ReturnsError(t *testing.T) {
	root := t.TempDir()
	for _, name := range []string{"actions.go", "doc.go"} {
		// A dangling symlink makes Stat report "not exist" while the write
		// fails because its target directory is missing.
		dir := filepath.Join(root, toolsDir, "activity")
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		_ = os.Remove(filepath.Join(dir, name))
		if err := os.Symlink(filepath.Join(root, "missing", "x.go"), filepath.Join(dir, name)); err != nil {
			t.Skipf("symlinks unavailable: %v", err)
		}
	}
	// The message names the file in the platform's own separators.
	if err := run(root, false); err == nil || !strings.Contains(err.Error(), "write "+filepath.Join(toolsDir, "activity")+string(filepath.Separator)) {
		t.Fatalf("err = %v", err)
	}
}

func TestFromOperation_Classification(t *testing.T) {
	tr, fa := true, false
	tests := []struct {
		name                              string
		method, action                    string
		mapping                           inventory.Mapping
		mutating, destructive, idempotent bool
	}{
		{"get", http.MethodGet, "list", inventory.Mapping{}, false, false, true},
		{"post", http.MethodPost, "create", inventory.Mapping{}, true, false, false},
		{"put", http.MethodPut, "update", inventory.Mapping{}, true, false, true},
		{"delete", http.MethodDelete, "delete", inventory.Mapping{}, true, true, true},
		{"destructive verb", http.MethodPost, "image_prune", inventory.Mapping{}, true, true, false},
		{"read-only post", http.MethodPost, "search", inventory.Mapping{Mutating: &fa}, false, false, true},
		{"destructive override off", http.MethodDelete, "logout", inventory.Mapping{Destructive: &fa}, true, false, true},
		{"destructive implies mutating", http.MethodGet, "reveal", inventory.Mapping{Destructive: &tr}, true, true, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := tt.mapping
			m.Domain, m.Action = "x", tt.action
			d := fromOperation(&openapi.Operation{ID: "op", Method: tt.method, Path: "/p", Summary: "Sum"}, m)
			if d.Mutating != tt.mutating || d.Destructive != tt.destructive || d.Idempotent != tt.idempotent {
				t.Fatalf("decl = %+v", d)
			}
			if d.Title != "Sum" || d.Description != "Sum" || d.ID != "x."+tt.action {
				t.Fatalf("text = %+v", d)
			}
		})
	}
}

func TestHelpers(t *testing.T) {
	if got := constName("logs__download"); got != "ActionLogsDownload" {
		t.Errorf("constName = %q", got)
	}
	if got := firstNonEmpty(" ", "", " b "); got != "b" {
		t.Errorf("firstNonEmpty = %q", got)
	}
	if got := firstNonEmpty(); got != "" {
		t.Errorf("firstNonEmpty() = %q", got)
	}
}
