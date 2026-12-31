// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

package wiring_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/arcane-mcp/v3/internal/arcane"
	"github.com/jmrplens/arcane-mcp/v3/internal/config"
	"github.com/jmrplens/arcane-mcp/v3/internal/surfacecall"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/actioncatalog"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/dynamic"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
	"github.com/jmrplens/arcane-mcp/v3/internal/wiring"
)

func catalog(t *testing.T) *actioncatalog.Catalog {
	t.Helper()
	cat, err := wiring.BuildCatalog(wiring.Options{})
	if err != nil {
		t.Fatalf("BuildCatalog: %v", err)
	}
	return cat
}

// fakeArcane answers container list and delete like Arcane does.
func fakeArcane(t *testing.T) (srv *httptest.Server, calls *[]string) {
	t.Helper()
	var seen []string
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = append(seen, r.Method+" "+r.URL.Path)
		if r.Header.Get("X-API-Key") != "k" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/agents/0/containers":
			_, _ = w.Write([]byte(`{"success":true,"data":[{"id":"c1","names":["web"]}],"pagination":{"totalItems":1,"currentPage":1,"totalPages":1}}`))
		case r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, "/api/agents/0/containers/"):
			_, _ = w.Write([]byte(`{"success":true,"data":{"message":"deleted"}}`))
		case r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, "/api/agents/0/podman/pods/"):
			_, _ = w.Write([]byte(`{"success":true,"data":{"message":"Pod ` + r.URL.Query().Get("action") + ` completed"}}`))
		case r.Method == http.MethodPatch && r.URL.Path == "/api/settings":
			_, _ = w.Write([]byte(`{"settings":[{"key":"apnsEnabled","value":"true","type":"boolean","default":"false","source":"db","scope":"manager","envName":"ARCANE_APNS_ENABLED","locked":false,"sensitive":false}],"runtime":{},"readOnly":false}`))
		default:
			w.Header().Set("Content-Type", "application/problem+json")
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"title":"Not Found","status":404,"detail":"no such route"}`))
		}
	}))
	t.Cleanup(srv.Close)
	return srv, &seen
}

func deps(t *testing.T, url string) *toolutil.Deps {
	t.Helper()
	c, err := arcane.New(arcane.Options{BaseURL: url, APIKey: "k"})
	if err != nil {
		t.Fatal(err)
	}
	return &toolutil.Deps{Client: c, EnvironmentID: "0", MaxDownloadBytes: 1 << 20}
}

func listTools(t *testing.T, cs *mcp.ClientSession) []*mcp.Tool {
	t.Helper()
	var out []*mcp.Tool
	for tool, err := range cs.Tools(context.Background(), nil) {
		if err != nil {
			t.Fatalf("list tools: %v", err)
		}
		out = append(out, tool)
	}
	return out
}

func TestNewServer_ToolCounts_PerSurface(t *testing.T) {
	cat := catalog(t)
	srv, _ := fakeArcane(t)
	want := map[string]int{
		config.SurfaceDynamic:    2,
		config.SurfaceMeta:       len(cat.Domains()),
		config.SurfaceIndividual: cat.Len(),
	}
	for _, surface := range surfacecall.Surfaces {
		t.Run(surface, func(t *testing.T) {
			c, err := surfacecall.Connect(context.Background(), surface, cat, deps(t, srv.URL), toolutil.Policy{})
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = c.Close() }()
			got := listTools(t, c.Session)
			if len(got) != want[surface] {
				t.Fatalf("%s registers %d tools, want %d", surface, len(got), want[surface])
			}
			for _, tool := range got {
				if len(tool.Name) > 64 {
					t.Errorf("tool name %q exceeds 64 characters", tool.Name)
				}
			}
		})
	}
}

func TestNewServer_EveryActionReachable_OnEverySurface(t *testing.T) {
	cat := catalog(t)
	srv, _ := fakeArcane(t)
	ctx := context.Background()

	meta, err := surfacecall.Connect(ctx, config.SurfaceMeta, cat, deps(t, srv.URL), toolutil.Policy{})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = meta.Close() }()
	enums := map[string]map[string]bool{}
	for _, tool := range listTools(t, meta.Session) {
		raw, merr := json.Marshal(tool.InputSchema)
		if merr != nil {
			t.Fatal(merr)
		}
		var sch struct {
			Properties struct {
				Action struct {
					Enum []string `json:"enum"`
				} `json:"action"`
			} `json:"properties"`
		}
		_ = json.Unmarshal(raw, &sch)
		set := map[string]bool{}
		for _, a := range sch.Properties.Action.Enum {
			set[a] = true
		}
		enums[tool.Name] = set
	}

	ind, err := surfacecall.Connect(ctx, config.SurfaceIndividual, cat, deps(t, srv.URL), toolutil.Policy{})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ind.Close() }()
	individual := map[string]bool{}
	for _, tool := range listTools(t, ind.Session) {
		individual[tool.Name] = true
	}

	for _, s := range cat.Actions() {
		if !enums[actioncatalog.MetaToolName(s.Domain)][s.Action] {
			t.Errorf("%s not reachable on the meta surface", s.ID)
		}
		if !individual[actioncatalog.IndividualToolName(s.ID)] {
			t.Errorf("%s not reachable on the individual surface", s.ID)
		}
		if got, ok := cat.Lookup(s.ID); !ok || got != s {
			t.Errorf("%s not resolvable by dynamic execute", s.ID)
		}
	}
}

func TestCall_SameResult_OnEverySurface(t *testing.T) {
	cat := catalog(t)
	srv, _ := fakeArcane(t)
	for _, surface := range surfacecall.Surfaces {
		t.Run(surface, func(t *testing.T) {
			res := callOn(t, surface, cat, deps(t, srv.URL), toolutil.Policy{}, actionCall{id: "container.list", args: map[string]any{"limit": 5}})
			if res.IsError {
				t.Fatalf("unexpected error: %s", res.Text)
			}
			items, _ := res.Data["items"].([]any)
			if len(items) != 1 {
				t.Fatalf("items = %v", res.Data)
			}
			if _, ok := res.Data["pagination"]; !ok {
				t.Fatalf("pagination missing: %v", res.Data)
			}
		})
	}
}

func TestCall_Destructive_RequiresConfirm_OnEverySurface(t *testing.T) {
	cat := catalog(t)
	srv, calls := fakeArcane(t)
	for _, surface := range surfacecall.Surfaces {
		t.Run(surface, onSurface{surface: surface, cat: cat, url: srv.URL, calls: calls}.deleteNeedsConfirm)
	}
}

// onSurface is a test's run on one surface: the catalog it serves under
// policy, the Arcane behind it and the requests that Arcane has seen.
type onSurface struct {
	surface string
	cat     *actioncatalog.Catalog
	policy  toolutil.Policy
	url     string
	calls   *[]string
}

// deleteNeedsConfirm deletes a container without confirm, which is refused
// before Arcane is asked, and then with it.
func (s onSurface) deleteNeedsConfirm(t *testing.T) {
	c, err := surfacecall.Connect(context.Background(), s.surface, s.cat, deps(t, s.url), s.policy)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close() }()
	before := len(*s.calls)
	res, err := c.Call(context.Background(), "container.delete", map[string]any{"containerId": "c1"}, false)
	if err != nil {
		t.Fatal(err)
	}
	if !res.IsError || !strings.Contains(res.Text, "confirm") {
		t.Fatalf("want a confirmation refusal, got %+v", res.Text)
	}
	if len(*s.calls) != before {
		t.Fatal("an unconfirmed destructive call reached Arcane")
	}
	res, err = c.Call(context.Background(), "container.delete", map[string]any{"containerId": "c1"}, true)
	if err != nil {
		t.Fatal(err)
	}
	if res.IsError {
		t.Fatalf("confirmed delete failed: %s", res.Text)
	}
}

// A conditionally destructive action (podman_pod.lifecycle: only kill
// destroys) behaves the same on every surface: a harmless call runs without
// confirm, a destructive one is refused without it and runs with it.
func TestCall_DestructiveWhen_SameOnEverySurface(t *testing.T) {
	cat := catalog(t)
	srv, calls := fakeArcane(t)
	for _, surface := range surfacecall.Surfaces {
		t.Run(surface, onSurface{surface: surface, cat: cat, url: srv.URL, calls: calls}.onlyKillNeedsConfirm)
	}
	// What each surface declares stays static: a hint must not under-promise.
	spec, _ := cat.Lookup("podman_pod.lifecycle")
	if !spec.Destructive || !spec.Mutating || spec.DestructiveWhenText() != "action is kill" {
		t.Fatalf("podman_pod.lifecycle declaration = %+v", spec)
	}
}

// onlyKillNeedsConfirm stops a pod without confirm, and kills it without,
// which is refused before Arcane is asked, and then with it.
func (s onSurface) onlyKillNeedsConfirm(t *testing.T) {
	c, err := surfacecall.Connect(context.Background(), s.surface, s.cat, deps(t, s.url), s.policy)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close() }()
	res, err := c.Call(context.Background(), "podman_pod.lifecycle", map[string]any{"podId": "p1", "action": "stop"}, false)
	if err != nil || res.IsError || !strings.Contains(res.Text, "Pod stop completed") {
		t.Fatalf("stop without confirm: err=%v %+v", err, res)
	}
	before := len(*s.calls)
	res, err = c.Call(context.Background(), "podman_pod.lifecycle", map[string]any{"podId": "p1", "action": "kill"}, false)
	if err != nil || !res.IsError || !strings.Contains(res.Text, "destructive when action is kill") {
		t.Fatalf("kill without confirm: err=%v %+v", err, res)
	}
	if len(*s.calls) != before {
		t.Fatal("an unconfirmed kill reached Arcane")
	}
	res, err = c.Call(context.Background(), "podman_pod.lifecycle", map[string]any{"podId": "p1", "action": "kill"}, true)
	if err != nil || res.IsError {
		t.Fatalf("kill with confirm: err=%v %+v", err, res)
	}
}

// settings.update asks for confirmation only when its body turns mobile push
// off (apnsEnabled "false", which deletes every user's devices and the push
// outbox, D10), the same way on every surface: turning
// it on runs without confirm, turning it off is refused with the same text
// naming the condition and the note without reaching Arcane, and runs with
// confirm.
func TestCall_SettingsPushOff_SameOnEverySurface(t *testing.T) {
	cat := catalog(t)
	srv, calls := fakeArcane(t)
	spec, _ := cat.Lookup("settings.update")
	note := spec.ConfirmNoteFor(map[string]any{"body": map[string]any{"apnsEnabled": "false"}})
	if !strings.Contains(note, "deletes every registered device of every user") {
		t.Fatalf("settings.update confirmation note = %q", note)
	}
	var refusals []string
	for _, surface := range surfacecall.Surfaces {
		t.Run(surface, func(t *testing.T) {
			s := onSurface{surface: surface, cat: cat, url: srv.URL, calls: calls}
			refusals = append(refusals, s.refusedPushOff(t, note))
			s.confirmedPushOff(t)
		})
	}
	if len(refusals) == 3 && textsDiffer(refusals) {
		t.Fatalf("the refusal differs between surfaces: %q", refusals)
	}
}

// refusedPushOff turns mobile push on, which runs without confirm, then off,
// which is refused with note before Arcane is asked, and returns the
// refusal.
func (s onSurface) refusedPushOff(t *testing.T, note string) string {
	t.Helper()
	res := callOn(t, s.surface, s.cat, deps(t, s.url), s.policy, actionCall{id: "settings.update", args: map[string]any{"body": map[string]any{"apnsEnabled": "true"}}})
	if res.IsError {
		t.Fatalf("push on without confirm: %s", res.Text)
	}
	before := len(*s.calls)
	res = callOn(t, s.surface, s.cat, deps(t, s.url), s.policy, actionCall{id: "settings.update", args: map[string]any{"body": map[string]any{"apnsEnabled": "false"}}})
	if !res.IsError || !strings.Contains(res.Text, "body.apnsEnabled is false") || !strings.Contains(res.Text, note) {
		t.Fatalf("push off without confirm: %+v", res.Text)
	}
	if len(*s.calls) != before {
		t.Fatal("an unconfirmed push off reached Arcane")
	}
	return res.Text
}

// confirmedPushOff turns mobile push off with confirm, which is sent.
func (s onSurface) confirmedPushOff(t *testing.T) {
	t.Helper()
	res := callOn(t, s.surface, s.cat, deps(t, s.url), s.policy, actionCall{id: "settings.update", args: map[string]any{"body": map[string]any{"apnsEnabled": "false"}}, confirm: true})
	if res.IsError {
		t.Fatalf("push off with confirm: %s", res.Text)
	}
	if got := (*s.calls)[len(*s.calls)-1]; got != "PATCH /api/settings" {
		t.Fatalf("confirmed push off sent %s", got)
	}
}

// textsDiffer tells whether one of texts, an answer for each surface, is not
// the first one's.
func textsDiffer(texts []string) bool {
	return slices.ContainsFunc(texts, func(text string) bool { return text != texts[0] })
}

// container.lifecycle's stop asks when what Arcane answers says that a .kube
// unit runs the container (D10), the same way on
// every surface: refused with one text after two reads, run with confirm and
// no read, and run without confirm on an ordinary container.
func TestCall_KubeUnitContainerStop_SameOnEverySurface(t *testing.T) {
	cat := catalog(t)
	srv, calls := kubeUnitArcane(t)
	var refusals, failures []string
	for _, surface := range surfacecall.Surfaces {
		t.Run(surface, func(t *testing.T) {
			s := onSurface{surface: surface, cat: cat, url: srv.URL, calls: calls}
			s.stop(t, containerStop{"web", false, false, []string{"GET /api/agents/0/containers/web", "POST /api/agents/0/containers/web"}})
			refusals = append(refusals, s.stop(t, containerStop{"kube", false, true, []string{"GET /api/agents/0/containers/kube", "GET /api/agents/0/podman/quadlets"}}))
			s.stop(t, containerStop{"kube", true, false, []string{"POST /api/agents/0/containers/kube"}})
			// A read the credential is refused for fails the call with
			// the usual hint, and asks nothing.
			failures = append(failures, s.stop(t, containerStop{"denied", false, true, []string{"GET /api/agents/0/containers/denied"}}))
		})
	}
	if len(refusals) != 3 || refusals[0] != refusals[1] || refusals[1] != refusals[2] || !strings.Contains(refusals[0], `the systemd unit "app.service" of the quadlet "app.kube"`) {
		t.Fatalf("refusals = %q", refusals)
	}
	if len(failures) != 3 || failures[0] != failures[1] || failures[1] != failures[2] ||
		!strings.Contains(failures[0], "the action was not sent") || !strings.Contains(failures[0], "Check ARCANE_API_KEY") || strings.Contains(failures[0], "confirm: true") {
		t.Fatalf("failures = %q", failures)
	}
}

// kubeUnitArcane answers for a container of its own (web), one that a .kube
// unit runs (kube) and one the credential may not read (denied).
func kubeUnitArcane(t *testing.T) (srv *httptest.Server, calls *[]string) {
	t.Helper()
	var seen []string
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = append(seen, r.Method+" "+r.URL.Path)
		w.Header().Set("Content-Type", "application/json")
		answers := map[string]string{
			"GET /api/agents/0/containers/web":   `{"success":true,"data":{"id":"c1","name":"web","labels":{}}}`,
			"GET /api/agents/0/containers/kube":  `{"success":true,"data":{"id":"c2","name":"kube","labels":{"PODMAN_SYSTEMD_UNIT":"app.service"}}}`,
			"GET /api/agents/0/podman/quadlets":  `{"success":true,"data":[{"name":"app.kube","type":"kube","unitName":"app.service"}]}`,
			"POST /api/agents/0/containers/web":  `{"success":true,"data":{"success":true,"message":"done"}}`,
			"POST /api/agents/0/containers/kube": `{"success":true,"data":{"success":true,"message":"done"}}`,
		}
		if r.URL.Path == "/api/agents/0/containers/denied" {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"title":"Unauthorized","status":401,"detail":"Unauthorized"}`))
			return
		}
		_, _ = w.Write([]byte(answers[r.Method+" "+r.URL.Path]))
	}))
	t.Cleanup(srv.Close)
	return srv, &seen
}

// containerStop is a container.lifecycle call that stops container, whether
// it is refused and the requests it makes.
type containerStop struct {
	container string
	confirm   bool
	refused   bool
	calls     []string
}

// stop makes the call, compares its outcome and its requests and returns its
// text.
func (s onSurface) stop(t *testing.T, step containerStop) string {
	t.Helper()
	*s.calls = nil
	res := callOn(t, s.surface, s.cat, deps(t, s.url), s.policy, actionCall{id: "container.lifecycle", args: map[string]any{"containerId": step.container, "action": "stop"}, confirm: step.confirm})
	if res.IsError != step.refused || !slices.Equal(*s.calls, step.calls) {
		t.Fatalf("%+v: refused = %v, calls = %q: %s", step, res.IsError, *s.calls, res.Text)
	}
	return res.Text
}

// container.get hides the values Arcane marks in secretEnvKeys (D20) and
// returns them when asked to, in the structured value and in the text, the
// same way on every surface, and the result still fits the output schema of
// its tool. A marker copied into container.edit is refused before any
// request.
func TestCall_ContainerSecretEnv_SameOnEverySurface(t *testing.T) {
	const (
		value  = "planted-secret-value"
		marker = "TOKEN=" + toolutil.HiddenSecretValue
	)
	cat := catalog(t)
	var calls []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls = append(calls, r.Method+" "+r.URL.RequestURI())
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"success":true,"data":{"id":"c1","name":"web","config":{"env":["A=1","TOKEN=` + value + `"]},"secretEnvKeys":["TOKEN"]}}`))
	}))
	t.Cleanup(srv.Close)
	for _, surface := range surfacecall.Surfaces {
		t.Run(surface, func(t *testing.T) {
			calls = nil
			hidden := callOn(t, surface, cat, deps(t, srv.URL), toolutil.Policy{}, actionCall{id: "container.get", args: map[string]any{"containerId": "web"}})
			shown := callOn(t, surface, cat, deps(t, srv.URL), toolutil.Policy{}, actionCall{id: "container.get", args: map[string]any{"containerId": "web", "includeSecretValues": true}})
			if want := []string{"GET /api/agents/0/containers/web", "GET /api/agents/0/containers/web"}; !slices.Equal(calls, want) {
				t.Errorf("sent %q, want %q", calls, want)
			}
			checkSecretEnv(t, hidden, marker, true)
			checkSecretEnv(t, shown, "TOKEN="+value, false)
			if raw, err := json.Marshal(hidden.Data); err != nil || strings.Contains(string(raw)+hidden.Text, value) {
				t.Errorf("the value shows (%v): %s", err, hidden.Text)
			}
			calls = nil
			copied := callOn(t, surface, cat, deps(t, srv.URL), toolutil.Policy{}, actionCall{id: "container.edit", args: map[string]any{"containerId": "web", "environment": []any{marker}}, confirm: true})
			if !copied.IsError || !strings.Contains(copied.Text, "environment holds a marker") || len(calls) != 0 {
				t.Errorf("a copied marker sent %q: %s", calls, copied.Text)
			}
		})
	}
}

// checkSecretEnv checks a container.get result: its secret variable reads as
// entry in the structured value and in the text, the note about hidden values
// is there only when wantNote, and the output schema refused no part of it.
func checkSecretEnv(t *testing.T, res *surfacecall.Result, entry string, wantNote bool) {
	t.Helper()
	cfg, _ := res.Data["config"].(map[string]any)
	if env, _ := cfg["env"].([]any); !slices.Equal(env, []any{"A=1", entry}) || !strings.Contains(res.Text, entry) {
		t.Errorf("env = %v, want %s, also in the text: %s", env, entry, res.Text)
	}
	if _, has := res.Data["secretEnvNote"]; has != wantNote || strings.Contains(res.Text, toolutil.ConformNoteHeading) {
		t.Errorf("secretEnvNote present = %v, want %v, and no part refused by the output schema: %s", has, wantNote, res.Text)
	}
}

// updater.run's confirmation note (opted-out containers are updated too
// unless automatic=true) reads the same on every surface: in the refusal of
// an unconfirmed call and in the safe-mode preview, and never when
// automatic=true or for a dry run.
func TestCall_ConfirmNote_SameOnEverySurface(t *testing.T) {
	cat := catalog(t)
	srv, calls := fakeArcane(t)
	spec, _ := cat.Lookup("updater.run")
	note := spec.ConfirmNote.Text
	if note == "" || !strings.Contains(note, "automatic=true") {
		t.Fatalf("updater.run confirmation note = %q", note)
	}
	checkNotesNameIncludeMode(t, cat)
	tests := []struct {
		name     string
		policy   toolutil.Policy
		args     map[string]any
		confirm  bool
		wantNote bool
	}{
		{"refusal without automatic", toolutil.Policy{}, map[string]any{}, false, true},
		{"refusal with automatic=false", toolutil.Policy{}, map[string]any{"automatic": false}, false, true},
		{"refusal with automatic=true", toolutil.Policy{}, map[string]any{"automatic": true}, false, false},
		{"safe-mode preview without automatic", toolutil.Policy{SafeMode: true}, map[string]any{}, true, true},
		{"safe-mode preview with automatic=true", toolutil.Policy{SafeMode: true}, map[string]any{"automatic": true}, true, false},
		{"safe-mode preview of a dry run", toolutil.Policy{SafeMode: true}, map[string]any{"dryRun": true}, false, false},
	}
	for _, tt := range tests {
		var texts []string
		for _, surface := range surfacecall.Surfaces {
			t.Run(tt.name+"/"+surface, func(t *testing.T) {
				res := callOn(t, surface, cat, deps(t, srv.URL), tt.policy, actionCall{id: "updater.run", args: tt.args, confirm: tt.confirm})
				if shown := showsNote(res, note, tt.policy.SafeMode); shown != tt.wantNote {
					t.Fatalf("note shown=%v, want %v: %s", shown, tt.wantNote, res.Text)
				}
				texts = append(texts, res.Text)
			})
		}
		if !tt.policy.SafeMode && textsDiffer(texts) {
			t.Fatalf("%s: the refusal differs between surfaces: %q", tt.name, texts)
		}
	}
	if len(*calls) != 0 {
		t.Fatalf("a refused or previewed updater.run reached Arcane: %v", *calls)
	}
}

// checkNotesNameIncludeMode: a manual run also updates the containers include
// mode leaves out (Arcane v3.2.0 updater/service.go:1812), and so does a
// manual single-container update: both confirmation notes say so.
func checkNotesNameIncludeMode(t *testing.T, cat *actioncatalog.Catalog) {
	t.Helper()
	for _, id := range []string{"updater.run", "updater.container_update"} {
		s, _ := cat.Lookup(id)
		if s.ConfirmNote == nil || !strings.Contains(s.ConfirmNote.Text, "autoUpdateMode setting is include") || !strings.Contains(s.ConfirmNote.Text, "not included") {
			t.Errorf("%s confirmation note does not name include mode: %+v", id, s.ConfirmNote)
		}
	}
}

// showsNote tells whether res shows note. A safe-mode preview is an error
// result whose text names the note on its own line (D59).
func showsNote(res *surfacecall.Result, note string, preview bool) bool {
	if preview {
		return res.IsError && strings.Contains(res.Text, "**NOT EXECUTED.**") && strings.Contains(res.Text, "- **Confirmation note**: "+note+"\n")
	}
	return strings.Contains(res.Text, note)
}

// actionCall is the call callOn makes: an action with its arguments, and
// whether it is confirmed.
type actionCall struct {
	id      string
	args    map[string]any
	confirm bool
}

// callOn makes one call on a fresh connection to surface.
func callOn(t *testing.T, surface string, cat *actioncatalog.Catalog, d *toolutil.Deps, policy toolutil.Policy, call actionCall) *surfacecall.Result {
	t.Helper()
	c, err := surfacecall.Connect(context.Background(), surface, cat, d, policy)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close() }()
	res, err := c.Call(context.Background(), call.id, call.args, call.confirm)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func TestCall_SafeMode_PreviewsMutation(t *testing.T) {
	cat := catalog(t)
	srv, calls := fakeArcane(t)
	c, err := surfacecall.Connect(context.Background(), config.SurfaceDynamic, cat, deps(t, srv.URL), toolutil.Policy{SafeMode: true})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close() }()
	res, err := c.Call(context.Background(), "container.delete", map[string]any{"containerId": "c1"}, true)
	if err != nil {
		t.Fatal(err)
	}
	if !res.IsError || res.Data != nil || !strings.Contains(res.Text, "**NOT EXECUTED.**") || !strings.Contains(res.Text, "- **Request**: `DELETE /api/agents/0/containers/c1`") {
		t.Fatalf("preview = %+v", res)
	}
	if len(*calls) != 0 {
		t.Fatalf("safe mode reached Arcane: %v", *calls)
	}
}

func TestCall_InvalidParams_ExplainsSchema(t *testing.T) {
	cat := catalog(t)
	srv, _ := fakeArcane(t)
	c, err := surfacecall.Connect(context.Background(), config.SurfaceMeta, cat, deps(t, srv.URL), toolutil.Policy{})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close() }()
	res, err := c.Call(context.Background(), "container.get", map[string]any{"bogus": 1}, false)
	if err != nil {
		t.Fatal(err)
	}
	if !res.IsError || !strings.Contains(res.Text, "Required: containerId") {
		t.Fatalf("want a schema hint, got %q", res.Text)
	}
}

func TestReadResource_Manifest(t *testing.T) {
	cat := catalog(t)
	srv, _ := fakeArcane(t)
	c, err := surfacecall.Connect(context.Background(), config.SurfaceMeta, cat, deps(t, srv.URL), toolutil.Policy{})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close() }()
	res, err := c.Session.ReadResource(context.Background(), &mcp.ReadResourceParams{URI: "arcane://tools/container.delete"})
	if err != nil {
		t.Fatal(err)
	}
	var d map[string]any
	if err = json.Unmarshal([]byte(res.Contents[0].Text), &d); err != nil {
		t.Fatal(err)
	}
	if d["tool"] != "arcane_container" || d["destructive"] != true || d["route"] != "DELETE /api/agents/{id}/containers/{containerId}" {
		t.Fatalf("manifest detail = %v", d)
	}
}

// instanceAt is a toolutil.InstanceVersion that reports one version.
type instanceAt string

func (v instanceAt) ArcaneVersion(context.Context, time.Duration) arcane.Version {
	return arcane.ParseVersion(string(v))
}

// An action newer than the instance (D49) is refused the same way on every
// surface without reaching Arcane; on an instance whose version is unknown
// it is sent, and Arcane's 404 gets the same sentence as a hint; an action
// at the floor is never affected.
func TestCall_Since_SameOnEverySurface(t *testing.T) {
	cat := catalog(t)
	spec, _ := cat.Lookup("podman.status")
	if spec.Since != "v3.0.1" {
		t.Fatalf("podman.status Since = %q", spec.Since)
	}
	tests := []sinceCase{
		{
			"older release: refused", "v3.0.0", "podman.status", true,
			`action "podman.status" is not available: podman.status exists since Arcane v3.0.1, and instance "prod" runs v3.0.0. Nothing was sent to Arcane. Upgrade Arcane to use it.`, false,
		},
		{
			"unknown version: 404 with the hint", "", "podman.status", true,
			"Hint: podman.status exists since Arcane v3.0.1, and instance \"prod\" runs an unknown version. If it is older, the route does not exist there.", true,
		},
		{"older release, action at the floor: runs", "v3.0.0", "container.list", false, "web", true},
		{
			"another major, 404: the major hint (D42)", "v2.17.3", "volume.list", true,
			"\nHint: this arcane-mcp drives Arcane 3.x (its catalog is " + toolutil.CatalogVersion.String() + "), and instance \"prod\" runs v2.17.3. Most routes moved between the two major releases, so the route itself is likely missing there, not the resource.", true,
		},
	}
	for _, tt := range tests {
		var texts []string
		for _, surface := range surfacecall.Surfaces {
			t.Run(tt.name+"/"+surface, func(t *testing.T) {
				texts = append(texts, tt.answer(t, cat, surface))
			})
		}
		if tt.wantError && textsDiffer(texts) {
			t.Fatalf("%s: the text differs between surfaces: %q", tt.name, texts)
		}
	}
}

// sinceCase is an action called on an instance of one version, and what
// comes of it.
type sinceCase struct {
	name, version, action string
	wantError             bool
	want                  string
	wantArcane            bool
}

// answer makes the call on surface, compares its outcome and whether it
// reached Arcane, and returns its text.
func (tt sinceCase) answer(t *testing.T, cat *actioncatalog.Catalog, surface string) string {
	t.Helper()
	srv, calls := fakeArcane(t)
	d := deps(t, srv.URL)
	d.Version, d.Instance = instanceAt(tt.version), "prod"
	res := callOn(t, surface, cat, d, toolutil.Policy{}, actionCall{id: tt.action, args: map[string]any{}})
	if res.IsError != tt.wantError || !strings.Contains(res.Text, tt.want) {
		t.Fatalf("IsError=%v %q, want %v containing %q", res.IsError, res.Text, tt.wantError, tt.want)
	}
	if (len(*calls) > 0) != tt.wantArcane {
		t.Fatalf("Arcane calls %v, want any=%v", *calls, tt.wantArcane)
	}
	return res.Text
}

// No served description, usage or parameter description offers Arcane's
// comma-separated environment list, which this server refuses on every
// surface: Arcane v3.3.0 describes the events' environmentId filters as
// "environment ID (comma-separated)" (listEvents, getEventStats,
// deleteEvents), which the event overlay replaces.
func TestCatalog_NoCommaEnvironmentListOffered(t *testing.T) {
	cat := catalog(t)
	offers := func(text string) bool {
		lower := strings.ToLower(text)
		return strings.Contains(lower, "comma-separated environment list") ||
			commaEnvironmentIDs.MatchString(lower)
	}
	for _, s := range cat.Actions() {
		for _, text := range []string{s.Description, s.Usage} {
			if offers(text) {
				t.Errorf("%s offers a comma-separated environment list: %q", s.ID, text)
			}
		}
		props, _ := s.InputSchema["properties"].(map[string]any)
		for name, p := range props {
			desc, _ := p.(map[string]any)["description"].(string)
			if offers(desc) || name == "environmentId" && strings.Contains(strings.ToLower(desc), "comma-separated") {
				t.Errorf("%s: parameter %s offers a comma-separated environment list: %q", s.ID, name, desc)
			}
		}
	}
}

// commaEnvironmentIDs matches Arcane's wording of an environment list
// ("environment ID (comma-separated)", "environment IDs (comma-separated)").
var commaEnvironmentIDs = regexp.MustCompile(`environment ids?\W*\(comma-separated`)

// The pattern catches Arcane's v3.3.0 wordings and leaves the catalog's own
// refusal text alone.
func TestCommaEnvironmentIDs_Pattern(t *testing.T) {
	for text, want := range map[string]bool{
		"filter by environment id (comma-separated)":                                   true,
		"only delete events of these environment ids (comma-separated), empty deletes": true,
		"a list is refused before the call: call once per environment.":                false,
		"filter by environment type (comma-separated: http,agent)":                     false,
	} {
		if got := commaEnvironmentIDs.MatchString(text); got != want {
			t.Errorf("%q: match %v, want %v", text, got, want)
		}
	}
}

// A top-level key a surface does not take is refused, never dropped: an
// environmentId beside the meta tool's params once ran a confirmed prune
// on the default environment. Nothing reaches Arcane on any surface.
func TestCall_UnknownTopLevelKey_RefusedOnEverySurface(t *testing.T) {
	cat := catalog(t)
	srv, calls := fakeArcane(t)
	cases := []struct {
		surface, tool string
		args          map[string]any
		want          string
	}{
		{config.SurfaceDynamic, dynamic.ExecuteToolName, map[string]any{"action": "system.prune_all", "params": map[string]any{}, "environmentId": "B", "confirm": true}, "environmentId"},
		{config.SurfaceMeta, actioncatalog.MetaToolName("system"), map[string]any{"action": "prune_all", "environmentId": "B", "confirm": true}, `"environmentId" is not one of them: nothing was done. The action's parameters go inside params, as {"action": "prune_all", "params": {"environmentId": ...}}`},
		{config.SurfaceMeta, actioncatalog.MetaToolName("system"), map[string]any{"action": "prune_all", "params": map[string]any{}, "zeta": 1, "alpha": 2, "confirm": true}, `"alpha", "zeta" are not among them`},
		{config.SurfaceIndividual, actioncatalog.IndividualToolName("system.prune_all"), map[string]any{"environmentID": "B", "confirm": true}, "environmentID"},
	}
	for _, tc := range cases {
		t.Run(tc.surface+"/"+tc.want[:8], func(t *testing.T) {
			c, err := surfacecall.Connect(context.Background(), tc.surface, cat, deps(t, srv.URL), toolutil.Policy{})
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = c.Close() }()
			res, err := c.Session.CallTool(context.Background(), &mcp.CallToolParams{Name: tc.tool, Arguments: tc.args})
			text := refusalText(t, res, err)
			if !strings.Contains(text, tc.want) {
				t.Errorf("refusal %q does not name %q", text, tc.want)
			}
		})
	}
	if len(*calls) != 0 {
		t.Fatalf("a refused call reached Arcane: %v", *calls)
	}
}

// refusalText is the text of a refused tools/call: the protocol error's, or
// the tool error's. A call that was accepted fails the test.
func refusalText(t *testing.T, res *mcp.CallToolResult, err error) string {
	t.Helper()
	if err != nil {
		return err.Error()
	}
	if !res.IsError {
		t.Fatalf("accepted: %+v", res)
	}
	var text strings.Builder
	for _, ct := range res.Content {
		if tx, ok := ct.(*mcp.TextContent); ok {
			text.WriteString(tx.Text)
		}
	}
	return text.String()
}
