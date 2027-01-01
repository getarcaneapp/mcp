// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/arcane-mcp/v3/internal/testutil/catalogfixture"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/actioncatalog"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

func TestParseNumber(t *testing.T) {
	for in, want := range map[string]float64{
		"750": 750, "18 000": 18000, "18,000": 18000, "18.000": 18000, "1.5": 1.5, "1,8": 1.8,
		"18\u00a0000": 18000, "1 234 567": 1234567, "x": 0,
	} {
		if got := parseNumber(in); got != want {
			t.Errorf("parseNumber(%q) = %v, want %v", in, got, want)
		}
	}
}

func TestClaimsIn(t *testing.T) {
	body := strings.Join([]string{
		"| `dynamic` (default) | — | 2: `arcane_find_action`, `arcane_execute_action` | ~750 tokens | Any client |",
		"What each surface costs: dynamic **1.8 KB (~400 tokens)**, meta **66 KB (~15 k tokens)**, individual **490 KB (~102 k tokens)**.",
		"Lo que cuesta: dynamic **1,8 KB (~400 tokens)**, meta **66 KB (~18 000 tokens)**.",
		"- **`individual` (434 tools, unos 94 k tokens)** exceeds VS Code's limit.",
		"A client that sends 10 wrong tokens gets 429.",
		"The individual surface grows from 921 KB to 1.74 MB.",
		"Billing: 2 tokens per call, before any surface is named.",
	}, "\n")
	got := claimsIn("doc.md", body)
	var lines []string
	for _, c := range got {
		lines = append(lines, fmt.Sprintf("%d %s %s %g", c.Line, c.Surface, c.Unit, c.Value))
	}
	want := []string{
		"1 dynamic tokens 750",
		"2 dynamic tokens 400", "2 meta tokens 15000", "2 individual tokens 102000",
		"2 dynamic bytes 1800", "2 meta bytes 66000", "2 individual bytes 490000",
		"3 dynamic tokens 400", "3 meta tokens 18000", "3 dynamic bytes 1800", "3 meta bytes 66000",
		"4 individual tokens 94000",
	}
	if strings.Join(lines, "\n") != strings.Join(want, "\n") {
		t.Fatalf("claims:\n%s\nwant:\n%s", strings.Join(lines, "\n"), strings.Join(want, "\n"))
	}
	if mb := claimsIn("x.md", "dynamic costs 1.5 MB (~400 tokens)"); len(mb) != 2 || mb[1].Value != 1.5e6 {
		t.Fatalf("MB figure: %+v", mb)
	}
	if none := claimsIn("x.md", "5 KB (~400 tokens) of the dynamic surface"); len(none) != 0 {
		t.Fatalf("figures before any surface: %+v", none)
	}
}

// The page that gives each surface's size names its token figures instead of
// typing them, and its sizes are checked all the same, in both languages.
func TestClaimsIn_SizesBesideNamedTokenFigures(t *testing.T) {
	got := claimsIn("doc.md", "meta **175 KB (~%%tokens.meta%% tokens)**\nmeta grows from 121 KB\nmeta has %%tools.meta%% tools in 5 KB")
	if len(got) != 1 || got[0].Line != 1 || got[0].Unit != "bytes" || got[0].Value != 175000 {
		t.Errorf("claims: %+v, want the 175 KB of line 1 only", got)
	}
	for _, page := range []string{"tool-surfaces.md", "es/tool-surfaces.md"} {
		data, err := os.ReadFile(filepath.Join("..", "..", "site", "src", "content", "docs", filepath.FromSlash(page)))
		if err != nil {
			t.Fatal(err)
		}
		sizes := map[string]int{}
		for _, c := range claimsIn(page, string(data)) {
			if c.Unit == "bytes" {
				sizes[c.Surface]++
			}
		}
		for _, surface := range surfaces {
			if sizes[surface] == 0 {
				t.Errorf("%s: the size of the %s surface is not checked (found %v)", page, surface, sizes)
			}
		}
	}
}

// The page about output schemas gives each surface's tools/list without them
// and with them, in both languages, and each size is checked against its own
// measure. A row of anything else is not read.
func TestClaimsIn_ListSizes(t *testing.T) {
	got := claimsIn("doc.md", "| meta | 134 KB | 205 KB |\n| individual | 1,38 MB | 2.78 MB |\n| people | 1 KB | 2 KB |\n| meta | 134 KB | 55 tools |")
	want := []claim{
		{"doc.md", 1, "meta", unitBare, 134000, "134 KB"},
		{"doc.md", 1, "meta", unitWire, 205000, "205 KB"},
		{"doc.md", 2, "individual", unitBare, 1.38e6, "1,38 MB"},
		{"doc.md", 2, "individual", unitWire, 2.78e6, "2.78 MB"},
	}
	if !slices.Equal(got, want) {
		t.Errorf("claims:\n%+v\nwant\n%+v", got, want)
	}
	m := measurement{Tokens: 1, ModelBytes: 2, BareBytes: 134000, WireBytes: 205000}
	for _, c := range want[:2] {
		if measured, ok := verdict(c, m, 0); !ok || measured != c.Value {
			t.Errorf("%s: measured %g, ok %v", c.Unit, measured, ok)
		}
	}
	for _, page := range []string{"output-schemas.md", "../es/reference/output-schemas.md"} {
		data, err := os.ReadFile(filepath.Join("..", "..", "site", "src", "content", "docs", "reference", filepath.FromSlash(page)))
		if err != nil {
			t.Fatal(err)
		}
		if found := claimsIn(page, string(data)); len(found) != 2*len(surfaces) {
			t.Errorf("%s: %d sizes are checked, want two for each surface: %+v", page, len(found), found)
		}
	}
}

func TestRounding(t *testing.T) {
	for n, want := range map[int]string{379: "~400 tokens", 999: "~1000 tokens", 1000: "~1.0 k tokens", 1234: "~1.2 k tokens", 9999: "~10.0 k tokens", 10000: "~10 k tokens", 15389: "~15 k tokens"} {
		if got := roundTokens(n); got != want {
			t.Errorf("roundTokens(%d) = %q, want %q", n, got, want)
		}
	}
	for n, want := range map[int]string{1834: "1.8 KB", 9999: "10.0 KB", 10000: "10 KB", 65971: "66 KB"} {
		if got := roundBytes(n); got != want {
			t.Errorf("roundBytes(%d) = %q, want %q", n, got, want)
		}
	}
	m := measurement{Tokens: 1000, ModelBytes: 2000}
	if _, ok := verdict(claim{Unit: "tokens", Value: 1100}, m, 0.15); !ok {
		t.Error("10% off is within 15%")
	}
	if _, ok := verdict(claim{Unit: "tokens", Value: 1150}, m, 0.15); !ok {
		t.Error("exactly 15% off is within 15%")
	}
	if _, ok := verdict(claim{Unit: "bytes", Value: 3000}, m, 0.15); ok {
		t.Error("50% off passed")
	}
	if _, ok := verdict(claim{Unit: "tokens", Value: 1}, measurement{}, 0.15); ok {
		t.Error("a claim against no measurement passed")
	}
}

// docRoot is a repository root whose only document quotes the given line.
func docRoot(t *testing.T, line string) string {
	t.Helper()
	root := t.TempDir()
	dir := filepath.Join(root, "site", "src", "content", "docs", "reference", "tools")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	// The generated tool reference is skipped even when it quotes figures.
	if err := os.WriteFile(filepath.Join(dir, "x.md"), []byte("dynamic ~1 tokens\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "README.md"), []byte(line+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return root
}

// figures are measurements a test writes: measuring the real catalog takes
// seconds, minutes with the race detector on a loaded host.
var figures = map[string]measurement{
	"dynamic":    {Tokens: 400, ModelBytes: 1800},
	"meta":       {Tokens: 18000, ModelBytes: 66000},
	"individual": {Tokens: 300000, ModelBytes: 1200000},
}

// TestMeasureAll_FiguresAsThePagesWriteThem measures the real catalog once:
// a document quoting what the table says to write passes.
func TestMeasureAll_FiguresAsThePagesWriteThem(t *testing.T) {
	var table bytes.Buffer
	measured, err := measureAll(t.Context(), &table)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(table.String(), "| individual | 559 |") {
		t.Fatalf("table:\n%s", table.String())
	}
	dyn := measured["dynamic"]
	quoted := fmt.Sprintf("%s (%s)", roundBytes(dyn.ModelBytes), roundTokens(dyn.Tokens))
	if !strings.Contains(table.String(), "| "+quoted+" |") {
		t.Errorf("the table does not say to write %q:\n%s", quoted, table.String())
	}
	var out bytes.Buffer
	drift, err := checkDocuments(docRoot(t, "dynamic **"+quoted+"**"), measured, defaultTolerance, &out)
	if err != nil || drift != 0 || out.String() != "2 figure(s) checked, 0 out of tolerance\n" {
		t.Fatalf("fresh figures: drift %d, %v\n%s", drift, err, out.String())
	}
}

func TestCheckDocuments_StaleFigure(t *testing.T) {
	var out bytes.Buffer
	drift, err := checkDocuments(docRoot(t, "| `dynamic` | ~9 k tokens |"), figures, defaultTolerance, &out)
	want := "README.md:1: dynamic quotes \"9 k tokens\", measured 400 tokens (more than 15% apart)\n1 figure(s) checked, 1 out of tolerance\n"
	if err != nil || drift != 1 || out.String() != want {
		t.Fatalf("drift %d, %v\n%s\nwant\n%s", drift, err, out.String(), want)
	}
}

// A stale size fails the check also when its token figure is only named.
func TestCheckDocuments_StaleSizeBesideANamedTokenFigure(t *testing.T) {
	var out bytes.Buffer
	drift, err := checkDocuments(docRoot(t, "dynamic **99 KB (~%%tokens.dynamic%% tokens)**"), figures, defaultTolerance, &out)
	if err != nil || drift != 1 || !strings.Contains(out.String(), `README.md:1: dynamic quotes "99 KB"`) {
		t.Fatalf("drift %d, %v\n%s", drift, err, out.String())
	}
}

func TestCLI_ExitCodes(t *testing.T) {
	stale := docRoot(t, "meta ~1 tokens")
	if code := cli([]string{"-root", stale, "-check=false"}, io.Discard, io.Discard); code != 0 {
		t.Errorf("-check=false: exit %d, want 0", code)
	}
	if code := cli([]string{"-h"}, io.Discard, io.Discard); code != 0 {
		t.Errorf("-h: exit %d", code)
	}
	if code := cli([]string{"-nope"}, io.Discard, io.Discard); code != 2 {
		t.Errorf("bad flag: exit %d", code)
	}
	old, oldArgs := exit, os.Args
	t.Cleanup(func() { exit, os.Args = old, oldArgs })
	got := -1
	exit = func(c int) { got = c }
	os.Args = []string{"audit_tokens", "-root", stale}
	main()
	if got != 1 {
		t.Errorf("main, a stale figure: exit %d, want 1", got)
	}
}

func TestMeasure_Failures_NameTheSurface(t *testing.T) {
	cat, err := actioncatalog.Build(nil, actioncatalog.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = measure(context.Background(), cat, "carrier-pigeon"); err == nil || !strings.HasPrefix(err.Error(), "carrier-pigeon: ") {
		t.Errorf("unknown surface: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err = measure(ctx, cat, "meta"); err == nil || !strings.HasPrefix(err.Error(), "meta: client: ") {
		t.Errorf("cancelled context: %v", err)
	}
	if _, err = run(ctx, t.TempDir(), false, defaultTolerance, io.Discard); err == nil || !strings.Contains(err.Error(), "dynamic: client: ") {
		t.Errorf("run on a cancelled context: %v", err)
	}
}

// A document that cannot be read, or a root that is no pattern to look for
// them, stops the check.
func TestCheckDocuments_Unreadable_Error(t *testing.T) {
	root := docRoot(t, "nothing quoted")
	folder := filepath.Join(root, "docs", "folder.md")
	if err := os.MkdirAll(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	for dir, want := range map[string]string{
		root: "read " + folder + ": ",
		"[":  "glob README.md: syntax error in pattern",
	} {
		if _, err := checkDocuments(dir, figures, defaultTolerance, io.Discard); err == nil || !strings.HasPrefix(err.Error(), want) {
			t.Errorf("checkDocuments(%q) = %v, want an error starting with %q", dir, err, want)
		}
	}
}

// The model bytes count every tool's output schema, as gitlab-mcp-server
// counts the whole tool (D59): an individual tool whose output schema
// carries a long description weighs that much more.
func TestMeasure_CountsOutputSchemas(t *testing.T) {
	marker := strings.Repeat("y", 4000)
	cat, err := actioncatalog.Build([]toolutil.ActionSpec{{
		ID: "x.get", Domain: "x", Action: "get", OperationID: "op-get", Title: "Get x", Description: "Get x",
		InputSchema: map[string]any{"type": "object"},
		Handler: func(context.Context, *toolutil.Deps, *toolutil.ActionSpec, map[string]any) (*toolutil.Result, error) {
			return &toolutil.Result{}, nil
		},
		OutputSchema: toolutil.OutputObject(marker, nil),
	}}, actioncatalog.Options{})
	if err != nil {
		t.Fatal(err)
	}
	m, err := measure(context.Background(), cat, "individual")
	if err != nil {
		t.Fatal(err)
	}
	if m.Tools != 1 || m.ModelBytes < len(marker) {
		t.Fatalf("individual: %d tools, %d model bytes: the output schema is not counted", m.Tools, m.ModelBytes)
	}
}

// documents reads README.md, docs/*.md and every Markdown page of the site
// (.md and .mdx, the reference pages and their other directories included)
// but the generated tool reference; a site without pages is no error.
func TestCheckDocuments_ReadsEverySitePage(t *testing.T) {
	root := docRoot(t, "nothing quoted")
	pages := filepath.Join(root, "site", "src", "content", "docs")
	for name, body := range map[string]string{
		"faq.md":                  "meta ~1 tokens\n",
		"install/clients.mdx":     "individual ~2 tokens\n",
		"reference/schemas.md":    "dynamic ~3 tokens\n",
		"reference/guides/c.md":   "meta ~7 tokens\n",
		"install/tools/d.md":      "meta ~8 tokens\n",
		"reference/tools/a.md":    "dynamic ~4 tokens\n",
		"notes.txt":               "dynamic ~5 tokens\n",
		"es/reference/tools/b.md": "dynamic ~6 tokens\n",
	} {
		path := filepath.Join(pages, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	var out bytes.Buffer
	drift, err := checkDocuments(root, figures, defaultTolerance, &out)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`site/src/content/docs/faq.md:1: meta quotes "1 tokens"`,
		`site/src/content/docs/install/clients.mdx:1: individual quotes "2 tokens"`,
		`site/src/content/docs/reference/schemas.md:1: dynamic quotes "3 tokens"`,
		`site/src/content/docs/reference/guides/c.md:1: meta quotes "7 tokens"`,
		`site/src/content/docs/install/tools/d.md:1: meta quotes "8 tokens"`,
		"(more than 15% apart)",
		"\n5 figure(s) checked, 5 out of tolerance",
	} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("output lacks %q:\n%s", want, out.String())
		}
	}
	if drift != 5 {
		t.Errorf("drift %d, want 5:\n%s", drift, out.String())
	}
	if paths, docErr := documents(t.TempDir()); docErr != nil || len(paths) != 0 {
		t.Errorf("a root without a site: %v, %v", paths, docErr)
	}
}

// deadTransport is a transport that cannot be opened.
type deadTransport struct{ err error }

func (d deadTransport) Connect(context.Context) (mcp.Connection, error) { return nil, d.err }

// threeTools is a server that lists its three tools in pages of size, and
// refuses the page a cursor names when it is told to.
func threeTools(size int, refuseSecond bool) *mcp.Server {
	s := mcp.NewServer(&mcp.Implementation{Name: "fake", Version: "1"}, &mcp.ServerOptions{PageSize: size})
	for _, name := range []string{"a", "b", "c"} {
		s.AddTool(&mcp.Tool{Name: name, InputSchema: map[string]any{"type": "object"}}, nil)
	}
	s.AddReceivingMiddleware(func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			if list, ok := req.(*mcp.ListToolsRequest); ok && refuseSecond && list.Params.Cursor != "" {
				return nil, errors.New("not today")
			}
			return next(ctx, method, req)
		}
	})
	return s
}

// A server that pages its tools is read to the last page: every tool counts
// once, and the wire bytes are the sum of the pages.
func TestToolPages_ReadsEveryPage(t *testing.T) {
	for size, want := range map[int]int{1: 3, 2: 2, 3: 1} {
		t.Run(fmt.Sprint(size, " a page"), func(t *testing.T) {
			st, ct := mcp.NewInMemoryTransports()
			pages, err := toolPages(t.Context(), threeTools(size, false), st, ct)
			if err != nil || len(pages) != want {
				t.Fatalf("%d pages, %v, want %d", len(pages), err, want)
			}
			m, err := weigh(pages)
			if err != nil {
				t.Fatal(err)
			}
			wire := 0
			for _, page := range pages {
				data, encErr := json.Marshal(page)
				if encErr != nil {
					t.Fatal(encErr)
				}
				wire += len(data)
			}
			const tool = `{"name":"a","description":"","input_schema":{"type":"object"}}`
			const model = len(`[` + tool + `,` + tool + `,` + tool + `]`)
			if m.Tools != 3 || m.WireBytes != wire || m.ModelBytes != model {
				t.Errorf("measured %+v, want 3 tools, %d bytes on the wire and %d for the model", m, wire, model)
			}
		})
	}
}

// A listing that breaks off is an error, never the figure of a part of it.
func TestToolPages_Failures_NameTheStep(t *testing.T) {
	boom := errors.New("no wire")
	for _, tt := range []struct {
		name string
		ends func() (server, client mcp.Transport)
		want string
	}{
		{"the server's end", func() (server, client mcp.Transport) {
			_, ct := mcp.NewInMemoryTransports()
			return deadTransport{boom}, ct
		}, "connect: no wire"},
		{"the client's end", func() (server, client mcp.Transport) {
			st, _ := mcp.NewInMemoryTransports()
			return st, deadTransport{boom}
		}, "client: no wire"},
		{"the second page", func() (server, client mcp.Transport) {
			return mcp.NewInMemoryTransports()
		}, `tools/list: calling "tools/list": not today`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			st, ct := tt.ends()
			if pages, err := toolPages(t.Context(), threeTools(2, true), st, ct); err == nil || err.Error() != tt.want || pages != nil {
				t.Errorf("%d pages, %v, want %q", len(pages), err, tt.want)
			}
		})
	}
}

// A tool JSON cannot carry has no size.
func TestWeigh_NotJSON_Error(t *testing.T) {
	for name, tt := range map[string]struct {
		tool *mcp.Tool
		want string
	}{
		"its input schema": {&mcp.Tool{Name: "a", InputSchema: func() {}}, "encode the tool definitions: "},
		"its metadata":     {&mcp.Tool{Name: "a", Meta: mcp.Meta{"x": func() {}}}, "encode the tools/list result: "},
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := weigh([]*mcp.ListToolsResult{{Tools: []*mcp.Tool{tt.tool}}}); err == nil || !strings.HasPrefix(err.Error(), tt.want) {
				t.Errorf("err = %v, want it to start with %q", err, tt.want)
			}
		})
	}
}

// The bytes on the wire are what the server sends, which escapes no HTML,
// and those without output schemas are of the same answer with none declared.
func TestWeigh_WithoutOutputSchemas(t *testing.T) {
	list := func(output any) []*mcp.ListToolsResult {
		return []*mcp.ListToolsResult{{Tools: []*mcp.Tool{
			{Name: "a", Description: "a <b> & c", InputSchema: map[string]any{"type": "object"}, OutputSchema: output},
			{Name: "b", InputSchema: map[string]any{"type": "object"}},
		}}}
	}
	with, err := weigh(list(map[string]any{"type": "object", "description": "<x>"}))
	if err != nil {
		t.Fatal(err)
	}
	without, err := weigh(list(nil))
	if err != nil {
		t.Fatal(err)
	}
	const schema = `,"outputSchema":{"description":"<x>","type":"object"}`
	if without.BareBytes != without.WireBytes || with.BareBytes != without.WireBytes || with.WireBytes != without.WireBytes+len(schema) {
		t.Errorf("with %+v, without %+v", with, without)
	}
	plain := list(nil)
	plain[0].Tools[0].Description = "a (b) + c"
	if m, plainErr := weigh(plain); plainErr != nil || m.WireBytes != without.WireBytes {
		t.Errorf("a <b> & c is %d bytes on the wire, a (b) + c %d, %v", without.WireBytes, m.WireBytes, plainErr)
	}
}

// Without a catalog there is nothing to measure: exit 1, and the reason.
func TestCLI_CatalogDoesNotBuild_ExitsOne(t *testing.T) {
	catalogfixture.Break(t)
	want := "audit_tokens: build catalog: " + catalogfixture.Broken
	var stderr bytes.Buffer
	if code := cli([]string{"-root", t.TempDir()}, io.Discard, &stderr); code != 1 || !strings.HasPrefix(stderr.String(), want) {
		t.Errorf("exit %d, stderr %q, want 1 and %q", code, stderr.String(), want)
	}
}

// A file where the site's directory goes is an error, not a site without
// pages.
func TestDocuments_SiteIsAFile_Error(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows says a path below a file does not exist, as for a repository without a site")
	}
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "site"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	want := "walk " + filepath.Join(root, "site", "src", "content", "docs") + ": "
	if paths, err := documents(root); err == nil || !strings.HasPrefix(err.Error(), want) || paths != nil {
		t.Errorf("documents = %v, %v, want an error starting with %q", paths, err, want)
	}
}
