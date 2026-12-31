// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

package modeleval

import (
	"context"
	"slices"
	"strings"
	"testing"
)

// A removal that answers any of the three not-found wordings is a resource
// already gone; anything else is a problem.
func TestNotFound_EachWording(t *testing.T) {
	for text, want := range map[string]bool{
		"Container Not Found":            true,
		"Error: No such image: x":        true,
		"arcane answered 404":            true,
		"conflict: the volume is in use": false,
		"":                               false,
	} {
		if got := notFound(text); got != want {
			t.Errorf("notFound(%q) = %v, want %v", text, got, want)
		}
	}
}

// The networks Docker makes for a Swarm are spared by name or by their
// swarm scope; a local network of another name is not.
func TestSwarmNetwork_ByNameOrScope(t *testing.T) {
	tests := []struct {
		item map[string]any
		want bool
	}{
		{map[string]any{"name": "ingress"}, true},
		{map[string]any{"name": "docker_gwbridge", "scope": "local"}, true},
		{map[string]any{"name": "me-ab12cd-overlay", "scope": "swarm"}, true},
		{map[string]any{"name": "me-ab12cd-net", "scope": "local"}, false},
	}
	for _, tt := range tests {
		if got := swarmNetwork(tt.item); got != tt.want {
			t.Errorf("swarmNetwork(%v) = %v, want %v", tt.item, got, tt.want)
		}
	}
}

// The image sweep deletes, by tag, what the run made or pulled and what
// was not there before it; a tag that predates the run and is neither stays.
// Without a snapshot only the run's own tags go.
func TestSweep_ImagesByTag(t *testing.T) {
	token := "ab12cd"
	item := map[string]any{"repoTags": []any{"kept:1", "me-" + token + "/old:1", pulledByCases + ":latest", "new:1"}}
	var deleted []string
	r := &recorder{lists: map[string][]any{imagesKey: {item}}}
	exec := func(ctx context.Context, id string, params map[string]any, confirm bool) (map[string]any, bool, string, error) {
		if id == "image.delete" {
			ref, _ := params["imageId"].(string)
			deleted = append(deleted, ref)
		}
		return r.exec(ctx, id, params, confirm)
	}
	before := map[string]map[string]bool{imagesKey: {"kept:1": true, "me-" + token + "/old:1": true, pulledByCases + ":latest": true}}
	if problems := sweep(context.Background(), exec, token, before); len(problems) != 0 {
		t.Fatalf("problems %v", problems)
	}
	if want := []string{"me-" + token + "/old:1", pulledByCases + ":latest", "new:1"}; !slices.Equal(deleted, want) {
		t.Errorf("deleted %v, want %v", deleted, want)
	}
	deleted = nil
	if problems := sweep(context.Background(), exec, token, nil); len(problems) != 0 {
		t.Fatalf("problems %v", problems)
	}
	if want := []string{"me-" + token + "/old:1", pulledByCases + ":latest"}; !slices.Equal(deleted, want) {
		t.Errorf("deleted without a snapshot %v, want %v", deleted, want)
	}
}

// An image tag that stays is a problem of the sweep, which goes on.
func TestSweep_ImageThatStays_IsReported(t *testing.T) {
	r := &recorder{
		lists:   map[string][]any{imagesKey: {map[string]any{"repoTags": []any{"me-t/a:1", "me-t/b:1"}}}},
		failing: map[string]bool{"image.delete": true},
	}
	problems := sweep(context.Background(), r.exec, "t", nil)
	if want := []string{"sweep image.delete me-t/a:1: image.delete failed", "sweep image.delete me-t/b:1: image.delete failed"}; !slices.Equal(problems, want) {
		t.Errorf("problems %q, want %q", problems, want)
	}
}

// A change of the build workspace that cannot be sent, whether its revision
// is not read or it is no JSON, is an error and changes nothing.
func TestBuildChange_NotSent_Error(t *testing.T) {
	unread := &recorder{failing: map[string]bool{"build.workspace_get": true}}
	if err := buildChangeMust(t.Context(), unread.exec, deleteFolder("x")); err == nil || !strings.Contains(err.Error(), "build.workspace_get") {
		t.Errorf("without a revision: %v", err)
	}
	r := &recorder{}
	if err := buildChangeMust(t.Context(), r.exec, map[string]any{"operation": func() {}}); err == nil || !strings.HasPrefix(err.Error(), "build workspace manifest: ") {
		t.Errorf("a change that is no JSON: %v", err)
	}
	if got := slices.Concat(unread.calls, r.calls); !slices.Equal(got, []string{"build.workspace_get", "build.workspace_get"}) {
		t.Errorf("called %v, want the revision read twice and nothing else", got)
	}
}

// An item is swept for what its JSON says: one that has none mentions nothing.
func TestMentions_ItemThatIsNoJSON(t *testing.T) {
	item := map[string]any{"name": "me-t-vol"}
	if !mentions(item, "me-t-") || mentions(item, "me-u-") {
		t.Error("an item is not matched by its text")
	}
	item["bad"] = func() {}
	if mentions(item, "") {
		t.Error("an item that does not encode mentions something")
	}
}

// A list that answers an error lists nothing, whatever data came with it.
func TestListItems_ErrorAnswerListsNothing(t *testing.T) {
	exec := func(context.Context, string, map[string]any, bool) (map[string]any, bool, string, error) {
		return map[string]any{"items": []any{map[string]any{"id": "x"}}}, true, "boom", nil
	}
	if got := listItems(context.Background(), exec, "network.list", nil); got != nil {
		t.Errorf("listItems of an error answer = %v, want nil", got)
	}
}
