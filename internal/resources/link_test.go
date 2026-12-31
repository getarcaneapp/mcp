// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

package resources_test

import (
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/resources"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

// Exactly the get actions with a one-object template are linked, each to
// its own template; list resources and fixed ones are not.
func TestLinkGetActions(t *testing.T) {
	specs, err := tools.AllSpecs()
	if err != nil {
		t.Fatal(err)
	}
	resources.LinkGetActions(specs)
	want := map[string]string{
		"environment.get": "arcane://environment/{environmentId}",
		"container.get":   "arcane://environment/{environmentId}/container/{containerId}",
		"project.get":     "arcane://environment/{environmentId}/project/{projectId}",
	}
	for i := range specs {
		s := &specs[i]
		uri, linked := want[s.ID]
		switch {
		case linked && (s.ResourceLink == nil || s.ResourceLink.URI != uri || s.ResourceLink.MIMEType != resources.JSONType || s.ResourceLink.Name == ""):
			t.Errorf("%s: link %+v, want %s", s.ID, s.ResourceLink, uri)
		case !linked && s.ResourceLink != nil:
			t.Errorf("%s is linked to %s", s.ID, s.ResourceLink.URI)
		}
	}
}

// Only a get action is linked: specs that name every data resource's action
// but as another verb get no link, template or not.
func TestLinkGetActions_OnlyGetActions(t *testing.T) {
	var specs []toolutil.ActionSpec
	for _, r := range resources.Data {
		specs = append(specs, toolutil.ActionSpec{ID: r.Action, Action: "inspect"})
	}
	resources.LinkGetActions(specs)
	for _, s := range specs {
		if s.ResourceLink != nil {
			t.Errorf("%s (not a get action) is linked to %s", s.ID, s.ResourceLink.URI)
		}
	}
}

// A get action is linked only by a template it serves with the URI's
// variables alone: a resource with no variable, or whose reads pass a fixed
// argument, says less than the object the call returned. A resource whose
// action is not among the specs links nothing.
func TestLinkGetActions_OnlyByATemplateWithoutFixedArguments(t *testing.T) {
	data := resources.Data
	t.Cleanup(func() { resources.Data = data })
	resources.Data = []resources.DataResource{
		{URI: "arcane://plain", Name: "plain", Action: "plain.get"},
		{URI: "arcane://fixed/{id}", Name: "fixed", Action: "fixed.get", Fixed: map[string]any{"all": true}},
		{URI: "arcane://absent/{id}", Name: "absent", Action: "absent.get"},
		{URI: "arcane://one/{id}", Name: "one", Title: "One", Action: "one.get"},
	}
	specs := []toolutil.ActionSpec{{ID: "plain.get", Action: "get"}, {ID: "fixed.get", Action: "get"}, {ID: "one.get", Action: "get"}}
	resources.LinkGetActions(specs)
	if specs[0].ResourceLink != nil || specs[1].ResourceLink != nil {
		t.Errorf("linked: plain %+v, fixed %+v", specs[0].ResourceLink, specs[1].ResourceLink)
	}
	want := toolutil.ResourceLinkTemplate{URI: "arcane://one/{id}", Name: "one", Title: "One", MIMEType: resources.JSONType}
	if got := specs[2].ResourceLink; got == nil || *got != want {
		t.Errorf("link = %+v, want %+v", got, want)
	}
}
