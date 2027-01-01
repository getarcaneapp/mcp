// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

package gitops_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/api"
	"github.com/jmrplens/arcane-mcp/v3/internal/arcane"
	"github.com/jmrplens/arcane-mcp/v3/internal/openapi"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/gitops"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

const (
	readSync   = "GET /api/agents/0/gitops/syncs/s1"
	changeSync = "PATCH /api/agents/0/gitops/syncs/s1"
)

// updateAgainst calls gitops.update on the sync s1 of an Arcane that answers
// its read with status and body, and returns the text of the result, whether
// it is an error and the requests Arcane got.
func updateAgainst(t *testing.T, status int, body string, args map[string]any, confirm bool) (text string, refused bool, seen []string) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = append(seen, r.Method+" "+r.URL.RequestURI())
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodGet {
			w.WriteHeader(status)
			_, _ = w.Write([]byte(body))
			return
		}
		_, _ = w.Write([]byte(`{"success":true,"data":{"id":"s1"}}`))
	}))
	defer srv.Close()
	c, err := arcane.New(arcane.Options{BaseURL: srv.URL, APIKey: "k"})
	if err != nil {
		t.Fatal(err)
	}
	s := spec(t, gitops.ActionUpdate)
	doc, err := openapi.Default(api.OpenAPI)
	if err != nil {
		t.Fatal(err)
	}
	op, ok := doc.Operation(s.OperationID)
	if !ok {
		t.Fatalf("no operation %s", s.OperationID)
	}
	s.Operation, s.InputSchema = op, op.InputSchema()
	res := toolutil.Dispatch(t.Context(), &toolutil.Deps{Client: c, EnvironmentID: "0"}, toolutil.Policy{}, toolutil.Call{Spec: s, Args: args, Confirm: confirm})
	raw, err := json.Marshal(res.Content[0])
	if err != nil {
		t.Fatal(err)
	}
	var content struct{ Text string }
	if err = json.Unmarshal(raw, &content); err != nil {
		t.Fatal(err)
	}
	return content.Text, res.IsError, seen
}

// Turning autoSync on runs a sync at once (Arcane v3.6.0 UpdateSync), so on
// a discovery sync with discoverPrune on it can delete projects at once: only
// that call asks, after reading the sync, and says what it found.
func TestUpdate_AutoSyncOfAPruningSyncAsks(t *testing.T) {
	const (
		pruning = `{"success":true,"data":{"id":"s1","name":"web stacks","autoSync":false,"discoverPrune":true}}`
		found   = `The discovery sync "web stacks" has discoverPrune on and autoSync off.`
		unsure  = "This server could not tell whether the sync has discoverPrune on and autoSync off: "
		does    = "Turning autoSync on runs the sync at once, and a run with discoverPrune on deletes the project, with its containers and files"
	)
	on := map[string]any{"syncId": "s1", "autoSync": true}
	with := func(key string, v any) map[string]any {
		return map[string]any{"syncId": "s1", "autoSync": true, key: v}
	}
	for _, c := range []struct {
		name    string
		status  int
		body    string
		args    map[string]any
		confirm bool
		want    []string // of the refusal, nil when the call runs
		seen    []string
	}{
		{"pruning, off", 200, pruning, on, false, []string{"gitops.update is destructive in this call", found, does}, []string{readSync}},
		{"with other fields", 200, pruning, with("syncInterval", 1440), false, []string{found, does}, []string{readSync}},
		{"confirmed", 200, pruning, on, true, nil, []string{changeSync}},
		{"already on", 200, strings.Replace(pruning, `"autoSync":false`, `"autoSync":true`, 1), on, false, nil, []string{readSync, changeSync}},
		{"not pruning", 200, strings.Replace(pruning, `"discoverPrune":true`, `"discoverPrune":false`, 1), on, false, nil, []string{readSync, changeSync}},
		{"an Arcane older than v3.6.0", 200, `{"success":true,"data":{"id":"s1","name":"web","autoSync":false}}`, on, false, nil, []string{readSync, changeSync}},
		{"pruning turned off in the call", 200, pruning, with("discoverPrune", false), false, nil, []string{changeSync}},
		{"pruning turned on in the call", 200, pruning, with("discoverPrune", true), false, []string{"is destructive when discoverPrune is true"}, nil},
		{"autoSync off", 200, pruning, map[string]any{"syncId": "s1", "autoSync": false}, false, nil, []string{changeSync}},
		{"no autoSync", 200, pruning, map[string]any{"syncId": "s1", "branch": "next"}, false, nil, []string{changeSync}},
		{"no permission to read", 403, `{"detail":"no"}`, on, false, []string{"may be destructive in this call", unsure + "reading it needs gitops:read (Arcane answered 403).", does}, []string{readSync}},
		{"a read that fails", 500, `{"detail":"Failed to retrieve GitOps sync"}`, on, false, []string{"may be destructive in this call", unsure + "reading it failed (Arcane answered 500).", does}, []string{readSync}},
		{"an answer without the sync", 200, `{}`, on, false, []string{"may be destructive in this call", unsure + "Arcane's answer was incomplete.", does}, []string{readSync}},
		{"no such sync", 404, `{"detail":"sync not found"}`, on, false, nil, []string{readSync, changeSync}},
		{"a credential refused", 401, `{"detail":"no"}`, on, false, []string{"the action was not sent, because reading Arcane"}, []string{readSync}},
		{"no syncId", 200, pruning, map[string]any{"autoSync": true}, false, []string{"syncId"}, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			text, refused, seen := updateAgainst(t, c.status, c.body, c.args, c.confirm)
			if refused != (c.want != nil) || !slices.Equal(seen, c.seen) {
				t.Errorf("refused %v after %v, want %v after %v: %s", refused, seen, c.want != nil, c.seen, text)
			}
			for _, w := range c.want {
				if !strings.Contains(text, w) {
					t.Errorf("the refusal lacks %q: %s", w, text)
				}
			}
		})
	}
}

// A call that cannot be built is not asked about: it fails by itself.
func TestUpdate_AutoSyncCheckWithoutARequest(t *testing.T) {
	s := spec(t, gitops.ActionUpdate)
	f, err := s.ConfirmCheck.Read(t.Context(), &toolutil.Deps{}, s, map[string]any{"autoSync": true})
	if f != (toolutil.Finding{}) || err != nil {
		t.Errorf("Read without an operation = %+v, %v, want nothing", f, err)
	}
}
