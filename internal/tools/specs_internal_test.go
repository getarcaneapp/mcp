// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

package tools

import (
	"slices"
	"strings"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/api"
	"github.com/jmrplens/arcane-mcp/v3/internal/openapi"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/actioncatalog"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

// A document openapi cannot parse gives its error and no action.
func TestSpecsOver_UnparsedDocument_ReturnsTheError(t *testing.T) {
	_, want := openapi.Parse([]byte("{"))
	if want == nil {
		t.Fatal("openapi parsed a truncated document")
	}
	specs, err := specsOver(openapi.Parse([]byte("{")))
	if err == nil || err.Error() != want.Error() || specs != nil {
		t.Errorf("specsOver = %d actions, %v, want none and %v", len(specs), err, want)
	}
}

// An action its package declares for another domain is refused by name; one
// of its own domain is not. Both get their operation of the document.
func TestCollectSpecs_ActionOfAnotherDomain_Refused(t *testing.T) {
	doc, err := openapi.Default(api.OpenAPI)
	if err != nil {
		t.Fatal(err)
	}
	specs, errs := collectSpecs(map[string][]toolutil.ActionSpec{
		"container": {
			{ID: "container.list", Domain: "container", OperationID: "list-containers"},
			{ID: "image.list", Domain: "image", OperationID: "list-images"},
		},
	}, doc)
	if len(errs) != 1 || errs[0].Error() != "image.list declared in package of domain container" {
		t.Errorf("errors = %v", errs)
	}
	if len(specs) != 2 {
		t.Fatalf("%d actions, want 2", len(specs))
	}
	for _, s := range specs {
		if s.Operation == nil || s.Operation.ID != s.OperationID || s.InputSchema == nil {
			t.Errorf("%s: operation %v, input schema %v", s.ID, s.Operation, s.InputSchema)
		}
	}
}

// Declarations that break a rule of the catalog stop it from being built: a
// server never starts with an action it cannot describe.
func TestBuildCatalog_InvalidDeclarations_ReturnsTheError(t *testing.T) {
	notes := generatedAccess.Notes
	t.Cleanup(func() { generatedAccess.Notes = notes })
	generatedAccess.Notes = append(slices.Clone(notes), accessNote{Action: "no_such.action", Note: "x"})

	cat, err := BuildCatalog(actioncatalog.Options{})
	if cat != nil || err == nil || !strings.Contains(err.Error(), "api/permission-notes.yaml has a note for no_such.action, which no domain declares") {
		t.Errorf("BuildCatalog = %v, %v", cat, err)
	}
}
