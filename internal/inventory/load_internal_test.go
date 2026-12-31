// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

package inventory

import (
	"slices"
	"strings"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/api"
	"github.com/jmrplens/arcane-mcp/v3/internal/openapi"
)

// replaced gives an embedded file other content until the test ends.
func replaced(t *testing.T, file *[]byte, content string) {
	t.Helper()
	old := *file
	t.Cleanup(func() { *file = old })
	*file = []byte(content)
}

// Load returns no inventory when one of the embedded files is broken, and
// names the file.
func TestLoad_BrokenFile_ReturnsTheError(t *testing.T) {
	tests := []struct {
		name string
		file *[]byte
		want string
	}{
		{"actions.yaml", &api.Actions, "inventory: actions.yaml: "},
		{"extra-routes.yaml", &api.ExtraRoutes, "inventory: extra-routes.yaml: "},
		{"coverage-allowlist.yaml", &api.CoverageAllowlist, "inventory: coverage-allowlist.yaml: "},
		{"since.yaml", &api.Since, "inventory: since.yaml: "},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			replaced(t, tt.file, "[")
			inv, err := Load()
			if inv != nil || err == nil || !strings.HasPrefix(err.Error(), tt.want) {
				t.Errorf("Load = %v, %v, want an error that starts with %q", inv, err, tt.want)
			}
		})
	}
}

// A document openapi cannot parse gives its error and no inventory.
func TestLoadOver_UnparsedDocument_ReturnsTheError(t *testing.T) {
	_, want := openapi.Parse([]byte("{"))
	if want == nil {
		t.Fatal("openapi parsed a truncated document")
	}
	inv, err := loadOver(openapi.Parse([]byte("{")))
	if inv != nil || err == nil || err.Error() != want.Error() {
		t.Errorf("loadOver = %v, %v, want none and %v", inv, err, want)
	}
}

// A since.yaml that lists no route yet is an empty history: every route is
// new in the release being vendored.
func TestParseSince_NoRoutes_SyncFillsThem(t *testing.T) {
	s, err := ParseSince([]byte("floor: v3.0.0\n"))
	if err != nil {
		t.Fatal(err)
	}
	added, removed := s.Sync(map[string]bool{"list-b": true, "list-a": true}, "v3.1.0")
	if !slices.Equal(added, []string{"list-a", "list-b"}) || len(removed) != 0 {
		t.Errorf("Sync added %v and removed %v", added, removed)
	}
	if got := s.Of("list-a"); got != "v3.1.0" {
		t.Errorf("list-a appeared in %q, want v3.1.0", got)
	}
}
