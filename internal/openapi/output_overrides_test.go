// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

package openapi

import (
	"encoding/json"
	"fmt"
	"reflect"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/api"
)

func vendored(t *testing.T) *Spec {
	t.Helper()
	s, err := Parse(api.OpenAPI)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// TestOutputOverrides_StillNeeded fails when Arcane's document stops
// declaring an overridden schema with the one type its row starts with (it
// was fixed, or the component was renamed): the row is then unnecessary, or
// no longer applies, and must be removed or updated.
func TestOutputOverrides_StillNeeded(t *testing.T) {
	s := vendored(t)
	for _, o := range outputOverrides {
		if got := o.target(s.components)["type"]; got != o.Types[0] {
			t.Errorf("%s.%s is declared %v now, not %v; the override (%s) may no longer be needed", o.Component, o.Property, got, o.Types[0], o.Reason)
		}
	}
}

// TestOutputOverrides_OwnForms holds each form that compose-go writes, and
// the declared one, to the output schemas of the actions that return
// services, and checks that a value of another type is still a misfit.
func TestOutputOverrides_OwnForms(t *testing.T) {
	s := vendored(t)
	const (
		config = `{"configs":[{"mode":%s}]}`
		secret = `{"secrets":[{"mode":%s}],"build":{"secrets":[{"mode":%[1]s}]}}`
		limit  = `{"ulimits":{"nofile":%s},"build":{"ulimits":{"nofile":%[1]s}},"pre_start":[{"ulimits":{"nofile":%[1]s}}]}`
		hosts  = `{"extra_hosts":%s,"build":{"extra_hosts":%[1]s},"pre_start":[{"extra_hosts":%[1]s}]}`
		key    = `{"build":{"ssh":[%s]}}`
		rate   = `{"blkio_config":{"device_read_bps":[{"Path":"/dev/sda","Rate":%s}],"device_write_iops":[{"Rate":%[1]s}]}}`
	)
	for _, tc := range []struct {
		name, service, value string
		// misfits is how many places of a service the value does not fit.
		misfits int
	}{
		{"mode of a config, octal text", config, `"0440"`, 0},
		{"mode of a config, number", config, `288`, 0},
		{"mode of a config, boolean", config, `true`, 1},
		{"mode of a secret, octal text", secret, `"0400"`, 0},
		{"mode of a secret, number", secret, `256`, 0},
		{"mode of a secret, boolean", secret, `true`, 2},
		{"one limit", limit, `65535`, 0},
		{"two limits", limit, `{"soft":20000,"hard":40000}`, 0},
		{"a limit as text", limit, `"65535"`, 3},
		{"a soft limit as text", limit, `{"soft":"20000"}`, 3},
		{"hosts as a list", hosts, `["db.test=10.0.0.9"]`, 0},
		{"hosts as a map", hosts, `{"db.test":["10.0.0.9"]}`, 0},
		{"hosts as text", hosts, `"db.test=10.0.0.9"`, 3},
		{"hosts as a list of numbers", hosts, `[1]`, 3},
		{"hosts as a map of texts", hosts, `{"db.test":"10.0.0.9"}`, 3},
		{"ssh key as text", key, `"key=/run/agent.sock"`, 0},
		{"ssh key as an object", key, `{"id":"key","path":"/run/agent.sock"}`, 0},
		{"ssh key as a number", key, `1`, 1},
		{"device rate as text", rate, `"1048576"`, 0},
		{"device rate as a number", rate, `1048576`, 0},
		{"device rate as a boolean", rate, `true`, 2},
	} {
		service := json.RawMessage(fmt.Sprintf(tc.service, tc.value))
		value := map[string]any{
			"services":        []any{service},
			"runtimeServices": []any{map[string]any{"serviceConfig": service}},
		}
		for _, id := range []string{"get-project-compose", "get-project-runtime", "update-project"} {
			op, _ := s.Operation(id)
			if v := Check(op.OutputSchema(), value); len(v) != 2*tc.misfits {
				t.Errorf("%s, %s: %d misfits, want %d in each of the two places of a service: %v", tc.name, id, len(v), tc.misfits, v)
			}
		}
	}
}

// TestOutputOverrides_LeaveTheDocument: the overrides are made in copies, so
// the components the input schemas are derived from keep the declared types.
func TestOutputOverrides_LeaveTheDocument(t *testing.T) {
	s := vendored(t)
	for _, o := range outputOverrides {
		if got := o.target(s.inputComponents()); got["type"] != o.Types[0] || got["items"] != nil {
			t.Errorf("%s.%s is %v for an input, want the %v of the document", o.Component, o.Property, got, o.Types[0])
		}
		if got := o.target(s.outputComponents()); !reflect.DeepEqual(got["type"], o.Types) {
			t.Errorf("%s.%s has the types %v in an output, want %v", o.Component, o.Property, got["type"], o.Types)
		}
	}
}

// TestOutputOverrides_AcceptWhatArcaneSends replays the live divergence on
// the four actions it was seen in: a string byte size or duration fits their
// output schemas, a boolean still does not, and the input side keeps
// "integer".
func TestOutputOverrides_AcceptWhatArcaneSends(t *testing.T) {
	s := vendored(t)
	service := func(v any) map[string]any {
		return map[string]any{
			"mem_limit": v, "mem_reservation": v, "mem_swappiness": v, "memswap_limit": v, "shm_size": v,
			"stop_grace_period": v,
			"healthcheck":       map[string]any{"interval": v, "timeout": v, "start_period": v, "start_interval": v},
			"build":             map[string]any{"shm_size": v},
			"deploy": map[string]any{
				"resources":       map[string]any{"limits": map[string]any{"memory": v}},
				"update_config":   map[string]any{"delay": v, "monitor": v},
				"rollback_config": map[string]any{"delay": v, "monitor": v},
				"restart_policy":  map[string]any{"delay": v, "window": v},
			},
		}
	}
	values := func(v any) map[string]any {
		return map[string]any{
			"services":        []any{service(v)},
			"runtimeServices": []any{map[string]any{"serviceConfig": service(v)}},
		}
	}
	for _, id := range []string{"get-project-compose", "get-project-runtime", "update-project", "get-project-updates"} {
		t.Run(id, func(t *testing.T) {
			op, ok := s.Operation(id)
			if !ok || op.OutputSchema() == nil {
				t.Fatalf("%s: no output schema", id)
			}
			out := op.OutputSchema()
			if v := Check(out, values("512m")); len(v) != 0 {
				t.Errorf("string byte sizes violate: %v", v)
			}
			if v := Check(out, values(json512())); len(v) != 0 {
				t.Errorf("integer byte sizes violate: %v", v)
			}
			// One violation for each of the 18 fields, in both places a
			// service is: a field the schema does not know would give none.
			if v := Check(out, values(true)); len(v) != 2*18 {
				t.Errorf("%d violations for a boolean in every widened field, want %d: %v", len(v), 2*18, v)
			}
		})
	}
	comp, _ := s.Component("ServiceConfig")
	props, _ := comp["properties"].(map[string]any)
	memLimit, _ := props["mem_limit"].(map[string]any)
	if got := fmt.Sprint(memLimit["type"]); got != "integer" {
		t.Errorf("the document's component changed: mem_limit type %s", got)
	}
}

func json512() any { return 536870912 }

// TestOutputOverrides_ComponentsOfOtherShapes: a document whose components
// have an overridden name and another shape is served as it is written, and
// the properties that are there are widened, as is a component that is
// overridden itself. The format goes with the other constraints an output
// schema drops.
func TestOutputOverrides_ComponentsOfOtherShapes(t *testing.T) {
	s, err := Parse([]byte(`{
	  "paths": {"/x": {"get": {"operationId": "x", "responses": {"200": {"content": {"application/json": {"schema": {
	    "type": "object", "properties": {
	      "hook": {"$ref": "#/components/schemas/PreStartHook"},
	      "key": {"$ref": "#/components/schemas/SSHKey"},
	      "limit": {"$ref": "#/components/schemas/UlimitsConfig"},
	      "build": {"$ref": "#/components/schemas/BuildConfig"},
	      "service": {"$ref": "#/components/schemas/ServiceConfig"}}}}}}}}}},
	  "components": {"schemas": {
	    "PreStartHook": {"type": "string"},
	    "SSHKey": true,
	    "UlimitsConfig": {"type": "object", "properties": {"soft": {"type": "integer"}}, "additionalProperties": false},
	    "BuildConfig": {"type": "object", "properties": {"extra_hosts": {"type": "object"}}},
	    "ServiceConfig": {"type": "object", "properties": {
	      "image": {"type": "string"}, "mem_limit": {"type": "integer", "format": "int64"}, "shm_size": true}}
	  }}
	}`))
	if err != nil {
		t.Fatal(err)
	}
	op, _ := s.Operation("x")
	defs, err := json.Marshal(op.OutputSchema()["$defs"])
	if err != nil {
		t.Fatal(err)
	}
	want := `{"BuildConfig":{"properties":{"extra_hosts":{"items":{"type":["string","null"]},"type":["object","array","null"]}},"type":["object","null"]},` +
		`"PreStartHook":{"type":["string","null"]},"SSHKey":{},` +
		`"ServiceConfig":{"properties":{"image":{"type":["string","null"]},` +
		`"mem_limit":{"type":["integer","string","null"]},"shm_size":true},"type":["object","null"]},` +
		`"UlimitsConfig":{"properties":{"soft":{"type":["integer","null"]}},"type":["object","integer","null"]}}`
	if string(defs) != want {
		t.Fatalf("$defs\n%s\nwant\n%s", defs, want)
	}
}

// The multi-environment members of an entity that is also a request body are
// readOnly since Arcane v3.5.1, so the input leaves them out as it does any
// field the server owns.
func TestInputSchema_MultiEnvironmentMembers_AreNoInput(t *testing.T) {
	s := vendored(t)
	op, ok := s.Operation("update-job-schedules")
	if !ok {
		t.Fatal("no update-job-schedules")
	}
	props, _ := op.InputSchema()["properties"].(map[string]any)
	for _, gone := range []string{"environments", "failedEnvironments"} {
		if _, has := props[gone]; has {
			t.Errorf("update-job-schedules offers %s", gone)
		}
	}
	if _, has := props["eventCleanupInterval"]; !has {
		t.Errorf("update-job-schedules lost eventCleanupInterval: %v", props)
	}
}
