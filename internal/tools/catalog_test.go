// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

package tools_test

import (
	"strings"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/inventory"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/actioncatalog"
)

func TestBuildCatalog_FullSurface_EveryInventoryActionPresent(t *testing.T) {
	cat, err := tools.BuildCatalog(actioncatalog.Options{})
	if err != nil {
		t.Fatalf("BuildCatalog: %v", err)
	}
	inv, err := inventory.Load()
	if err != nil {
		t.Fatalf("inventory: %v", err)
	}
	want := map[string]bool{}
	for _, m := range inv.Mappings {
		want[m.ID()] = true
	}
	for id := range inv.ExtraActions() {
		want[id] = true
	}
	for id := range want {
		if _, ok := cat.Lookup(id); !ok {
			t.Errorf("inventory action %s missing from the catalog", id)
		}
	}
	if cat.Len() != len(want) {
		t.Errorf("catalog has %d actions, inventory declares %d", cat.Len(), len(want))
	}
	for _, s := range cat.Actions() {
		if _, err = s.Resolved(); err != nil {
			t.Errorf("%s: %v", s.ID, err)
		}
	}
}

func TestBuildCatalog_ReadOnly_NoMutatingAction(t *testing.T) {
	cat, err := tools.BuildCatalog(actioncatalog.Options{ReadOnly: true})
	if err != nil {
		t.Fatalf("BuildCatalog: %v", err)
	}
	for _, s := range cat.Actions() {
		if s.Mutating {
			t.Errorf("%s is mutating but survived read-only mode", s.ID)
		}
	}
	if _, ok := cat.Withheld("container.delete"); !ok {
		t.Error("container.delete should be reported as withheld in read-only mode")
	}
}

func TestBuildCatalog_Exclude_ByDomainAndTool(t *testing.T) {
	cat, err := tools.BuildCatalog(actioncatalog.Options{Exclude: []string{"swarm_node", "arcane_container_delete", "image.prune"}})
	if err != nil {
		t.Fatalf("BuildCatalog: %v", err)
	}
	for _, id := range []string{"swarm_node.list", "container.delete", "image.prune"} {
		if _, ok := cat.Lookup(id); ok {
			t.Errorf("%s should be excluded", id)
		}
	}
	if _, ok := cat.Lookup("container.list"); !ok {
		t.Error("container.list should survive")
	}
}

// The only pair excluded together is container.exec_command with
// container.exec, and the other action of a pair is always one of the
// catalog: a name nothing matches would switch the rule off in silence.
func TestAllSpecs_ExcludedWith_Resolves(t *testing.T) {
	cat, err := tools.BuildCatalog(actioncatalog.Options{})
	if err != nil {
		t.Fatalf("BuildCatalog: %v", err)
	}
	var pairs []string
	for _, s := range cat.Actions() {
		if s.ExcludedWith == "" {
			continue
		}
		pairs = append(pairs, s.ID+" with "+s.ExcludedWith)
		if other, ok := cat.Lookup(s.ExcludedWith); !ok || other.ID != s.ExcludedWith || other.ID == s.ID {
			t.Errorf("%s is excluded with %q, which is not another action's ID", s.ID, s.ExcludedWith)
		}
	}
	if got := strings.Join(pairs, ", "); got != "container.exec_command with container.exec" {
		t.Errorf("excluded together: %s", got)
	}
}

func TestAllSpecs_RelatedActions_Resolve(t *testing.T) {
	cat, err := tools.BuildCatalog(actioncatalog.Options{})
	if err != nil {
		t.Fatalf("BuildCatalog: %v", err)
	}
	for _, s := range cat.Actions() {
		for _, r := range s.RelatedActions {
			if _, ok := cat.Lookup(r); !ok || r == s.ID {
				t.Errorf("%s relates to %q, which is not another catalog action", s.ID, r)
			}
		}
		if s.Title == "" || s.Description == "" {
			t.Errorf("%s lacks a title or description", s.ID)
		}
	}
}
