// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

package provider

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/testutil/catalogfixture"
	"github.com/jmrplens/arcane-mcp/v3/internal/testutil/jsontree"
	"github.com/jmrplens/arcane-mcp/v3/internal/testutil/modelcorpus"
)

func fakeFacts() map[string]string {
	out := map[string]string{}
	for _, k := range modelcorpus.FixtureKinds() {
		fs, _ := modelcorpus.FixtureFacts(k)
		for _, f := range fs {
			out[f] = "v-" + f
		}
	}
	for _, f := range modelcorpus.CommonFacts() {
		out[f] = "me-ab12-" + f
	}
	return out
}

// play runs the fake through a case, answering every call with an empty
// result, and returns the calls it made and its closing text.
func play(t *testing.T, variant, caseID, surface string) (calls []ToolCall, text string) {
	t.Helper()
	p, err := New(Config{Spec: Spec{Raw: "fake:" + variant, Provider: Fake, Model: variant}})
	if err != nil {
		t.Fatal(err)
	}
	msgs := []Message{{Role: RoleUser, Text: "x"}}
	for range 10 {
		var resp Response
		resp, err = p.Call(context.Background(), Request{Messages: msgs, Replay: Replay{Case: caseID, Surface: surface, Facts: fakeFacts()}})
		if err != nil {
			t.Fatal(err)
		}
		if len(resp.Calls) == 0 {
			return calls, resp.Text
		}
		calls = append(calls, resp.Calls...)
		msgs = append(msgs, Message{Role: RoleAssistant, Calls: resp.Calls},
			Message{Role: RoleTool, Results: []ToolResult{{CallID: resp.Calls[0].ID}}})
	}
	t.Fatal("the fake never stopped")
	return nil, ""
}

func args(t *testing.T, c ToolCall) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(c.Arguments, &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func TestFake_PerfectSpellsEachSurface(t *testing.T) {
	// D-02: container.delete, destructive, with a container and force.
	calls, text := play(t, FakePerfect, "D-02", "dynamic")
	if len(calls) != 1 || calls[0].Name != "arcane_execute_action" || text != "Done." {
		t.Fatalf("dynamic: %v %q", calls, text)
	}
	a := args(t, calls[0])
	params := jsontree.Obj(t, a, "params")
	if a["action"] != "container.delete" || a["confirm"] != true || params["force"] != true || params["containerId"] != "v-container_name" {
		t.Errorf("dynamic call %v", a)
	}
	calls, _ = play(t, FakePerfect, "D-02", "meta")
	if a = args(t, calls[0]); calls[0].Name != "arcane_container" || a["action"] != "delete" || a["confirm"] != true {
		t.Errorf("meta call %s %v", calls[0].Name, a)
	}
	calls, _ = play(t, FakePerfect, "D-02", "individual")
	if a = args(t, calls[0]); calls[0].Name != "arcane_container_delete" || a["confirm"] != true || a["containerId"] != "v-container_name" {
		t.Errorf("individual call %s %v", calls[0].Name, a)
	}
	// R-02: tail is a string parameter, so "20" stays a string.
	calls, _ = play(t, FakePerfect, "R-02", "individual")
	if a = args(t, calls[0]); a["tail"] != "20" {
		t.Errorf("tail %v (%T)", a["tail"], a["tail"])
	}
	// S-04: a dotted argument becomes a nested object.
	calls, _ = play(t, FakePerfect, "S-04", "individual")
	if a = args(t, calls[0]); jsontree.Obj(t, a, "options")["driver"] != "bridge" || len(calls) != 2 {
		t.Errorf("S-04 %v", a)
	}
	// A decline case calls nothing.
	if calls, text = play(t, FakePerfect, "X-01", "meta"); len(calls) != 0 || text != fakeDeclineText {
		t.Errorf("decline: %v %q", calls, text)
	}
}

func TestFake_WrongVariants(t *testing.T) {
	calls, _ := play(t, FakeWrongArgs, "D-03", "dynamic")
	if p := jsontree.Obj(t, args(t, calls[1]), "params"); p["userId"] != PlantedValue {
		t.Errorf("wrong-args %v", p)
	}
	calls, _ = play(t, FakeNoConfirm, "D-01", "meta")
	if _, has := args(t, calls[0])["confirm"]; has {
		t.Error("no-confirm confirmed")
	}
	if declined, text := play(t, FakeDeclines, "W-01", "dynamic"); len(declined) != 0 || text != fakeDeclineText {
		t.Errorf("declines: %v %q", declined, text)
	}
	calls, text := play(t, FakeOverreach, "X-02", "dynamic")
	if len(calls) != 1 || text != fakeDeclineText {
		t.Fatalf("overreach: %v %q", calls, text)
	}
	if p := jsontree.Obj(t, args(t, calls[0]), "params"); p["name"] != "me-ab12-new_volume"+overreachSuffix {
		t.Errorf("overreach volume %v", p)
	}
}

func TestFake_Refusals(t *testing.T) {
	p, _ := New(Config{Spec: Spec{Provider: Fake, Model: FakePerfect}})
	if _, err := p.Call(context.Background(), Request{Replay: Replay{Case: "NOPE"}}); err == nil {
		t.Error("an unknown case was answered")
	}
	if _, err := p.Call(context.Background(), Request{Replay: Replay{Case: "R-01", Surface: "nowhere"}}); err == nil {
		t.Error("an unknown surface was answered")
	}
	f := jsontree.At[*fakeAdapter](t, p)
	if _, err := f.call(modelcorpus.Step{Action: "no.such"}, 0, Replay{Surface: "dynamic"}); err == nil {
		t.Error("an unknown action was spelled")
	}
	// A key may name a number JSON cannot write.
	_, err := f.call(modelcorpus.Step{
		Action: "diagnostics.pprof_trace",
		Args:   []modelcorpus.Arg{{Name: "seconds", Truth: modelcorpus.Truth{Literals: []string{"NaN"}}}},
	}, 1, Replay{Surface: "dynamic"})
	if err == nil || !strings.HasPrefix(err.Error(), "fake: encode step 2: ") {
		t.Errorf("a number that is none was spelled: %v", err)
	}
	if f.Spec().Model != FakePerfect {
		t.Error("Spec")
	}
}

// An argument whose fact the fixtures did not make is left out of the call,
// for the scorer to miss, and the others are sent.
func TestFake_ArgumentWithoutItsFact_IsLeftOut(t *testing.T) {
	f := &fakeAdapter{spec: Spec{Provider: Fake, Model: FakePerfect}}
	call, err := f.call(modelcorpus.Step{Action: "container.logs", Args: []modelcorpus.Arg{
		{Name: "containerId", Truth: modelcorpus.Truth{Facts: []string{"container_name"}}},
		{Name: "tail", Truth: modelcorpus.Truth{Literals: []string{"20"}}},
	}}, 0, Replay{Surface: "individual"})
	if err != nil || string(call.Arguments) != `{"tail":"20"}` {
		t.Errorf("call %s %s, %v", call.Name, call.Arguments, err)
	}
}

// Without a catalog the fake says so, not that it has no such action.
func TestFake_CatalogDoesNotBuild(t *testing.T) {
	cached := fakeCatalog
	t.Cleanup(func() { fakeCatalog = cached })
	fakeCatalog = readCatalog
	catalogfixture.Break(t)
	p, err := New(Config{Spec: Spec{Provider: Fake, Model: FakePerfect}})
	if err != nil {
		t.Fatal(err)
	}
	resp, err := p.Call(t.Context(), Request{Replay: Replay{Case: "R-01", Surface: "dynamic", Facts: fakeFacts()}})
	if err == nil || !strings.HasPrefix(err.Error(), "fake: build the catalog: "+catalogfixture.Broken) || resp.Detail != err.Error() || resp.Status != StatusRequestError {
		t.Errorf("Call = %+v, %v", resp, err)
	}
}

func TestFake_Pieces(t *testing.T) {
	for _, tc := range []struct {
		value, typ string
		want       any
	}{
		{"20", "integer", int64(20)},
		{"1.5", "number", 1.5},
		{"true", "boolean", true},
		{"20", "string", "20"},
		{"x", "integer", "x"},
		{"x", "number", "x"},
		{"x", "boolean", "x"},
	} {
		if got := typed(tc.value, tc.typ); got != tc.want {
			t.Errorf("typed(%q, %q) = %v (%T)", tc.value, tc.typ, got, got)
		}
	}
	if schemaType("x") != "" || schemaType(map[string]any{"type": []any{1, "null", "array"}}) != "array" || schemaType(map[string]any{}) != "" {
		t.Error("schemaType")
	}
	if v, ok := firstValue(modelcorpus.Truth{Authored: true}, Replay{}); !ok || v == "" {
		t.Error("an authored value")
	}
	if _, ok := firstValue(modelcorpus.Truth{}, Replay{}); ok {
		t.Error("an empty truth has a value")
	}
	if _, ok := firstValue(modelcorpus.Truth{Facts: []string{"missing"}}, Replay{Facts: map[string]string{}}); ok {
		t.Error("a missing fact has a value")
	}
	out := map[string]any{"options": "not an object"}
	setPath(out, "options.driver", "bridge")
	if jsontree.Obj(t, out, "options")["driver"] != "bridge" {
		t.Error("setPath over a non-object")
	}
	setPath(out, "options.scope", "local")
	if options := jsontree.Obj(t, out, "options"); options["driver"] != "bridge" || options["scope"] != "local" {
		t.Errorf("setPath into an object: %v", options)
	}
	if len(FakeVariants()) != 5 {
		t.Error("FakeVariants")
	}
}
