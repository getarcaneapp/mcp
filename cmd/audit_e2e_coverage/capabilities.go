// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

package main

import (
	"context"
	"fmt"
	"go/ast"
	"go/token"
	"path/filepath"
	"slices"
	"strconv"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/arcane-mcp/v3/cmd/internal/served"
	"github.com/jmrplens/arcane-mcp/v3/internal/completions"
	"github.com/jmrplens/arcane-mcp/v3/internal/config"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/actioncatalog"
)

// The capability gate of -static: beside its actions, the server
// serves prompts, resources, resource templates and completions, and the
// live suite exercises each of them by name (test/e2e/suite
// capabilities_test.go keeps a table per kind and checks it against what
// the server lists). -static fails on a capability the server serves that
// no table of that file names (capabilityTables): a prompt by its name, a
// resource by its URI, a template by its URI template, a completion target as
// completions.Handler.Targets spells it ("prompt <name>: <argument>",
// "resource <template>: <variable>").

// capabilityInfo is what the server serves beside its tools, on the default
// surface and mode (read-only mode serves a subset).
type capabilityInfo struct {
	prompts, resources, templates, completions []string
}

// capabilityKinds names each kind in findings, with its list.
func (c capabilityInfo) kinds() []capabilityKind {
	return []capabilityKind{
		{"prompt", c.prompts},
		{"resource", c.resources},
		{"resource template", c.templates},
		{"completion target", c.completions},
	}
}

// capabilityKind is one kind of capability and the names served.
type capabilityKind struct {
	name  string
	names []string
}

// loadCapabilities lists the capabilities of a dynamic-surface server on cat,
// in memory, as a client sees them.
func loadCapabilities(ctx context.Context, cat *actioncatalog.Catalog) (capabilityInfo, error) {
	l, err := served.List(ctx, cat, config.SurfaceDynamic)
	if err != nil {
		return capabilityInfo{}, fmt.Errorf("capabilities: %w", err)
	}
	c := capabilityInfo{
		prompts:   namesOf(l.Prompts, func(p *mcp.Prompt) string { return p.Name }),
		resources: namesOf(l.Resources, func(r *mcp.Resource) string { return r.URI }),
		templates: namesOf(l.Templates, func(r *mcp.ResourceTemplate) string { return r.URITemplate }),
	}
	if h := completions.New(cat, nil, completions.Options{}); h != nil {
		c.completions = h.Targets()
	}
	return c, nil
}

// namesOf is the name of every item of a listing.
func namesOf[T any](items []T, name func(T) string) []string {
	out := make([]string, 0, len(items))
	for _, item := range items {
		out = append(out, name(item))
	}
	return out
}

// capabilityFile is the scenario file whose tables name the capabilities,
// and capabilityTables the package-level variables and constants there that
// hold them: a capability is named only by a string literal inside one of
// them, so a stray literal elsewhere in the suite names nothing.
const capabilityFile = "capabilities_test.go"

var capabilityTables = map[string]bool{
	"capPrompts": true, "capCompletions": true, "capTemplates": true,
	"capResources": true, "capGuides": true, "capManifest": true,
}

// suiteLiterals maps every string literal inside the capability tables of
// the suite's capabilityFile to where it is written (file:line).
func suiteLiterals(p *parsed) map[string][]string {
	out := map[string][]string{}
	for _, f := range p.files {
		if filepath.Base(p.fset.Position(f.Pos()).Filename) != capabilityFile {
			continue
		}
		for _, vs := range packageValues(f) {
			for i, name := range vs.Names {
				if capabilityTables[name.Name] && i < len(vs.Values) {
					tableLiterals(p.fset, vs.Values[i], out)
				}
			}
		}
	}
	return out
}

// packageValues returns the variables and constants f declares at package
// level, one specification each.
func packageValues(f *ast.File) []*ast.ValueSpec {
	var out []*ast.ValueSpec
	for _, decl := range f.Decls {
		gd, ok := decl.(*ast.GenDecl)
		if !ok {
			continue
		}
		for _, spec := range gd.Specs {
			if vs, isValue := spec.(*ast.ValueSpec); isValue {
				out = append(out, vs)
			}
		}
	}
	return out
}

// tableLiterals adds every string literal of a table's value to out.
func tableLiterals(fset *token.FileSet, value ast.Expr, out map[string][]string) {
	ast.Inspect(value, func(n ast.Node) bool {
		lit, ok := n.(*ast.BasicLit)
		if !ok || lit.Kind != token.STRING {
			return true
		}
		s, _ := strconv.Unquote(lit.Value) // the parser accepted the literal
		pos := fset.Position(lit.Pos())
		out[s] = append(out[s], fmt.Sprintf("%s:%d", filepath.Base(pos.Filename), pos.Line))
		return true
	})
}

// judgeCapabilities adds to r a finding for every capability in c that no
// table of capabilityFile, among the suite's files, names, and a note with
// the totals.
func judgeCapabilities(r *staticResult, files *parsed, c capabilityInfo) {
	lits := suiteLiterals(files)
	total, named := 0, 0
	for _, k := range c.kinds() {
		for _, name := range slices.Sorted(slices.Values(k.names)) {
			total++
			if len(lits[name]) > 0 {
				named++
				continue
			}
			r.Findings = append(r.Findings, fmt.Sprintf("capability-unnamed: %s %q is served but no table of test/e2e/suite/capabilities_test.go names it: add it to its table there and exercise it", k.name, name))
		}
	}
	r.Notes = append(r.Notes, fmt.Sprintf("capabilities: %d/%d named (%d prompts, %d resources, %d resource templates, %d completion targets)",
		named, total, len(c.prompts), len(c.resources), len(c.templates), len(c.completions)))
}

// staticCapabilities runs the capability gate for o on the suite's files r
// was scanned from: with what a server on the catalog serves, or with
// o.capabilities in tests; a test catalog that serves nothing has no
// capabilities to judge.
func (o options) staticCapabilities(ctx context.Context, r *staticResult, cat catalogInfo) error {
	c := o.capabilities
	if c == nil {
		if cat.built == nil {
			return nil
		}
		loaded, err := loadCapabilities(ctx, cat.built)
		if err != nil {
			return err
		}
		c = &loaded
	}
	judgeCapabilities(r, r.files, *c)
	return nil
}
