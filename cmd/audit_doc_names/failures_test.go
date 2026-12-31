// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

package main

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/arcane-mcp/v3/internal/config"
	"github.com/jmrplens/arcane-mcp/v3/internal/prompts"
	"github.com/jmrplens/arcane-mcp/v3/internal/testutil/catalogfixture"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/actioncatalog"
)

// Whatever keeps a text from being read stops the audit with exit 1 and its
// name: an unread text must not pass for a clean one.
func TestCLI_UnreadInput_ExitsOneAndNamesIt(t *testing.T) {
	for _, tt := range []struct {
		name  string
		setup func(t *testing.T) (root string)
		want  string
	}{
		{"the catalog does not build", func(t *testing.T) string {
			t.Helper()
			catalogfixture.Break(t)
			return t.TempDir()
		}, "audit_doc_names: build catalog: " + catalogfixture.Broken},
		{"a prompt refuses its sample values", func(t *testing.T) string {
			t.Helper()
			servePrompts(t, prompts.Prompt{Name: "broken", Args: []prompts.Arg{{Name: "level", Kind: prompts.KindSeverity}, {Name: "level"}}})
			return t.TempDir()
		}, "audit_doc_names: prompt broken: argument level takes "},
		{"the root is no glob pattern", func(*testing.T) string { return "[" }, "audit_doc_names: glob README.md: syntax error in pattern"},
		{"a file where the site goes", func(t *testing.T) string {
			t.Helper()
			if runtime.GOOS == "windows" {
				t.Skip("Windows says a path below a file does not exist, as for a repository without a site")
			}
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "site"), nil, 0o600); err != nil {
				t.Fatal(err)
			}
			return dir
		}, "audit_doc_names: walk "},
		{"a document that is a directory", func(t *testing.T) string {
			t.Helper()
			dir := t.TempDir()
			if err := os.MkdirAll(filepath.Join(dir, "docs", "folder.md"), 0o750); err != nil {
				t.Fatal(err)
			}
			return dir
		}, "audit_doc_names: read "},
	} {
		t.Run(tt.name, func(t *testing.T) {
			root := tt.setup(t)
			var stdout, stderr bytes.Buffer
			if code := cli([]string{"-root", root}, &stdout, &stderr); code != 1 || stdout.Len() != 0 || !strings.HasPrefix(stderr.String(), tt.want) {
				t.Errorf("exit %d, stdout %q, stderr %q, want 1 and %q on stderr alone", code, stdout.String(), stderr.String(), tt.want)
			}
		})
	}
}

// servePrompts replaces the prompts the server has with ps until the test
// ends.
func servePrompts(t *testing.T, ps ...prompts.Prompt) {
	t.Helper()
	all := prompts.All
	t.Cleanup(func() { prompts.All = all })
	prompts.All = ps
}

// A name that opens a line of a prompt is checked, and found on that line.
func TestRun_UnknownNameAtTheStartOfAPromptLine_Reported(t *testing.T) {
	servePrompts(t, prompts.Prompt{Name: "p", Title: "T", Description: "D", Goal: "First.\ncontainer.restrat it."})
	var out bytes.Buffer
	n, err := run(t.TempDir(), &out)
	if err != nil {
		t.Fatal(err)
	}
	var want strings.Builder
	for _, surface := range []string{config.SurfaceDynamic, config.SurfaceMeta, config.SurfaceIndividual} {
		// The description, the title, a blank line, "First." and the name.
		want.WriteString("prompt p " + surface + `:5: unknown action ID "container.restrat"` + "\n")
	}
	if n != 3 || out.String() != want.String() {
		t.Errorf("%d findings:\n%swant:\n%s", n, out.String(), want.String())
	}
}

// Every message of every prompt is of a kind messageText reads.
func TestMessageText_EveryServedPrompt_IsRead(t *testing.T) {
	cat, err := tools.BuildCatalog(actioncatalog.Options{})
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range prompts.Served(cat) {
		given := map[string]string{}
		for _, a := range p.Args {
			given[a.Name] = "HIGH"
		}
		res, buildErr := p.Build(cat, prompts.Options{}, given)
		if buildErr != nil {
			t.Fatal(buildErr)
		}
		for i, m := range res.Messages {
			if messageText(m.Content) == "" {
				t.Errorf("prompt %s: message %d, a %T, is not read", p.Name, i, m.Content)
			}
		}
	}
	if got := messageText(&mcp.ImageContent{Data: []byte("x"), MIMEType: "image/png"}); got != "" {
		t.Errorf("an image has the text %q", got)
	}
}
