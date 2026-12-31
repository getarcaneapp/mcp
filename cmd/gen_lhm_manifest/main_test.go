// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/arcane-mcp/v3/cmd/internal/served"
	"github.com/jmrplens/arcane-mcp/v3/internal/testutil/faultfixture"
)

// committed reads the repository's manifest.
func committed(t *testing.T) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "..", manifestFile))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestRun_Repository_IsCurrent(t *testing.T) {
	var out bytes.Buffer
	if err := run(context.Background(), filepath.Join("..", ".."), true, &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "is current (2 tools,") {
		t.Errorf("output %q", out.String())
	}
}

func TestRun_StaleArrays_RewrittenThenCurrent(t *testing.T) {
	var m map[string]any
	if err := json.Unmarshal(committed(t), &m); err != nil {
		t.Fatal(err)
	}
	m["tools"] = []any{}
	stale, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if writeErr := os.WriteFile(filepath.Join(dir, manifestFile), stale, 0o600); writeErr != nil {
		t.Fatal(writeErr)
	}
	var out bytes.Buffer
	if checkErr := run(context.Background(), dir, true, &out); checkErr == nil || !strings.Contains(checkErr.Error(), "stale") {
		t.Fatalf("a stale manifest passed the check: %v", checkErr)
	}
	if writeErr := run(context.Background(), dir, false, &out); writeErr != nil {
		t.Fatal(writeErr)
	}
	got, err := os.ReadFile(filepath.Join(dir, manifestFile))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, committed(t)) {
		t.Error("regenerating a stale copy does not give the committed manifest")
	}
}

func TestGenerate_BadManifests_Refused(t *testing.T) {
	good := string(committed(t))
	cases := map[string]struct{ doc, want string }{
		"unknown field":  {strings.Replace(good, `"identifier"`, `"slug"`, 1), "unknown field"},
		"trailing value": {good + "{}", "content after"},
		"no version":     {`{"identifier":"x","name":"y","version":" "}`, "lacks version"},
		"stale size":     {strings.Replace(good, "actions in", "things in", 1), "catalog's size"},
		"not json":       {"[", "parse"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			if _, _, err := generate(context.Background(), []byte(c.doc)); err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("err %v, want %q", err, c.want)
			}
		})
	}
}

func TestRun_BadManifest_NothingWritten(t *testing.T) {
	dir := t.TempDir()
	bad := []byte(`{"identifier":"x","name":"y"}`)
	if err := os.WriteFile(filepath.Join(dir, manifestFile), bad, 0o600); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := run(context.Background(), dir, false, &out); err == nil || !strings.Contains(err.Error(), "lacks version") {
		t.Fatalf("run = %v", err)
	}
	got, err := os.ReadFile(filepath.Join(dir, manifestFile))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, bad) || out.Len() != 0 {
		t.Errorf("a refused manifest was rewritten to %q, output %q", got, out.String())
	}
}

func TestGenerate_CancelledContext_ReportsTheConnection(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, err := generate(ctx, committed(t)); err == nil || !strings.HasPrefix(err.Error(), "dynamic: ") {
		t.Fatalf("generate on a cancelled context = %v", err)
	}
}

// The lists are written by name, whatever order the server gives them in,
// in place of what the manifest said before.
func TestSetSurface_SortedByName_ReplacesTheOldLists(t *testing.T) {
	m := manifest{Tools: []tool{{Name: "old"}}, Prompts: []prompt{{Name: "old"}}, Resources: []resource{{Name: "old"}}}
	m.setSurface(served.Listing{
		Tools:     []*mcp.Tool{{Name: "b"}, {Name: "a", Title: "A", Description: "first"}},
		Prompts:   []*mcp.Prompt{{Name: "d"}, {Name: "c", Title: "C", Description: "first"}},
		Resources: []*mcp.Resource{{Name: "f", URI: "x://f"}, {Name: "e", URI: "x://e", Title: "E", Description: "first", MIMEType: "text/plain"}},
	})
	got, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	want := `"tools":[{"name":"a","title":"A","description":"first"},{"name":"b"}],` +
		`"prompts":[{"name":"c","title":"C","description":"first"},{"name":"d"}],` +
		`"resources":[{"uri":"x://e","name":"e","title":"E","description":"first","mimeType":"text/plain"},{"uri":"x://f","name":"f"}]}`
	if !strings.HasSuffix(string(got), want) {
		t.Errorf("manifest %s\nwant suffix %s", got, want)
	}
}

func TestCLI_CatalogThatDoesNotBuild_ExitsOne(t *testing.T) {
	faultfixture.Catalog(t)
	var stdout, stderr bytes.Buffer
	if code := cli([]string{"-check", "-root", filepath.Join("..", "..")}, &stdout, &stderr); code != 1 || !strings.Contains(stderr.String(), faultfixture.CatalogError) || stdout.Len() != 0 {
		t.Errorf("exit %d, stdout %q, stderr %q", code, stdout.String(), stderr.String())
	}
}

// TestMain_PassesTheExitCodeOn reaches main through the exit seam.
func TestMain_PassesTheExitCodeOn(t *testing.T) {
	code, args := -1, os.Args
	osExit = func(c int) { code = c }
	os.Args = []string{"gen_lhm_manifest", "-root", t.TempDir()}
	t.Cleanup(func() { osExit, os.Args = os.Exit, args })
	main()
	if code != 1 {
		t.Errorf("a root without the manifest: exit %d, want 1", code)
	}
}

func TestCLI_Flags_ExitCodes(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := cli([]string{"-h"}, &stdout, &stderr); code != 0 {
		t.Errorf("-h exited %d", code)
	}
	if code := cli([]string{"-bogus"}, &stdout, &stderr); code != 2 {
		t.Errorf("an unknown flag exited %d", code)
	}
	if code := cli([]string{"-root", t.TempDir()}, &stdout, &stderr); code != 1 || !strings.Contains(stderr.String(), manifestFile) {
		t.Errorf("a root without the manifest exited %d: %s", code, stderr.String())
	}
	if code := cli([]string{"-check", "-root", filepath.Join("..", "..")}, &stdout, &stderr); code != 0 {
		t.Errorf("the repository's manifest: exit %d, %s", code, stderr.String())
	}
}
