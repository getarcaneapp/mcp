// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

package wiring_test

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/arcane-mcp/v3/internal/config"
	"github.com/jmrplens/arcane-mcp/v3/internal/surfacecall"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/actioncatalog"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
	"github.com/jmrplens/arcane-mcp/v3/internal/wiring"
)

const (
	execAction        = "container.exec"
	execCommandAction = "container.exec_command"
	excludedReason    = "excluded by the server configuration (ARCANE_MCP_EXCLUDE_TOOLS)"
)

// Whoever excludes container.exec wants no commands run in containers, so
// container.exec_command goes with it on the three surfaces, and the refusal
// says why. Excluding container.exec_command leaves container.exec.
func TestNewServer_ExcludingExec_RemovesExecCommand(t *testing.T) {
	withExec := excludedReason + ", which excludes container.exec, and this action can do the same"
	tests := []execExclusion{
		{"by its ID", execAction, map[string]string{execAction: excludedReason, execCommandAction: withExec}},
		{"by its tool name", "arcane_container_exec", map[string]string{execAction: excludedReason, execCommandAction: withExec}},
		{"the new action only", execCommandAction, map[string]string{execCommandAction: excludedReason}},
	}
	for _, tt := range tests {
		for _, surface := range surfacecall.Surfaces {
			t.Run(tt.name+"/"+surface, func(t *testing.T) { tt.check(t, surface) })
		}
	}
}

// execExclusion is one entry of ARCANE_MCP_EXCLUDE_TOOLS and the reason each
// withheld exec action is refused with.
type execExclusion struct {
	name    string
	exclude string
	reasons map[string]string
}

func (tt execExclusion) check(t *testing.T, surface string) {
	t.Helper()
	srv, _ := fakeArcane(t)
	cat, err := wiring.BuildCatalog(wiring.Options{Catalog: actioncatalog.Options{Exclude: []string{tt.exclude}}})
	if err != nil {
		t.Fatal(err)
	}
	c, err := surfacecall.Connect(t.Context(), surface, cat, deps(t, srv.URL), toolutil.Policy{SafeMode: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	params := map[string]map[string]any{
		execAction:        {"containerId": "web", "command": "true"},
		execCommandAction: {"containerId": "web", "command": []any{"true"}},
	}
	for id, args := range params {
		reason, withheld := tt.reasons[id]
		switch {
		case !withheld:
			// Safe mode answers with what the call would do.
			if res, callErr := c.Call(t.Context(), id, args, false); callErr != nil || !strings.Contains(res.Text, "Safe mode preview") {
				t.Errorf("%s is served, but its call answered %+v, %v", id, res, callErr)
			}
		case surface == config.SurfaceIndividual:
			checkNoTool(t, c, id, args, reason)
		default:
			res, callErr := c.Call(t.Context(), id, args, false)
			if want := `action "` + id + `" is not available: ` + reason; callErr != nil || !res.IsError || res.Text != want {
				t.Errorf("%s answered %+v, %v, want the refusal %q", id, res, callErr, want)
			}
		}
	}
}

// checkNoTool checks that a withheld action has no tool on the individual
// surface, and that the action's own resource gives the reason.
func checkNoTool(t *testing.T, c *surfacecall.Caller, id string, args map[string]any, reason string) {
	t.Helper()
	list, err := c.Session.ListTools(t.Context(), &mcp.ListToolsParams{})
	if err != nil {
		t.Fatal(err)
	}
	if slices.ContainsFunc(list.Tools, func(tool *mcp.Tool) bool { return tool.Name == actioncatalog.IndividualToolName(id) }) {
		t.Errorf("%s is listed", id)
	}
	if _, err = c.Call(t.Context(), id, args, false); err == nil || !strings.Contains(err.Error(), "unknown tool") {
		t.Errorf("%s answered %v, want the unknown-tool error", id, err)
	}
	res, err := c.Session.ReadResource(t.Context(), &mcp.ReadResourceParams{URI: "arcane://tools/" + id})
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]string
	if err = json.Unmarshal([]byte(res.Contents[0].Text), &got); err != nil || got["withheld"] != reason {
		t.Errorf("the resource of %s reads %v, %v, want the reason %q", id, got, err, reason)
	}
}
