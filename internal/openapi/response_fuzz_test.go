// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

package openapi_test

import (
	"bytes"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/openapi"
)

// FuzzOutputSchema parses arbitrary documents and checks every derived
// output schema: none, or an object root that encodes, accepts an empty
// object, refers only to $defs entries it carries, keeps no property with
// writeOnly on its own keys, has no top-level member (a wrapped items or
// value, or a member the property rule kept) that is writeOnly as served
// (on its own keys, through a $defs reference or in its allOf), and is
// derived the same by a second Parse. The seeds are
// FuzzParse's plus the envelope shapes.
func FuzzOutputSchema(f *testing.F) {
	for _, seed := range parseSeeds(f) {
		f.Add(seed)
	}
	for _, body := range []string{
		`{"type":"object","properties":{"success":{"type":"boolean"},"data":{"type":["array","null"],"items":{"$ref":"#/components/schemas/T"}},"pagination":{"type":"object"}}}`,
		`{"type":"object","properties":{"success":{"type":"boolean"},"data":{"$ref":"#/components/schemas/T"}}}`,
		`{"type":"string"}`,
		`{"type":"array","writeOnly":true,"items":{"type":"string"}}`,
		`{"type":"integer","writeOnly":true}`,
		`{"type":"object","properties":{"success":{"type":"boolean"},"data":{"type":"array","writeOnly":true,"items":{"$ref":"#/components/schemas/T"}}}}`,
	} {
		f.Add([]byte(`{"paths":{"/a":{"get":{"operationId":"a","responses":{"200":{"content":{"application/json":{"schema":` + body +
			`}}}}}}},"components":{"schemas":{"T":{"type":"object","required":["x"],"properties":{"x":{"oneOf":[{"type":"string"},{"$ref":"#/components/schemas/T"}]}}}}}}`))
	}
	f.Fuzz(func(t *testing.T, doc []byte) {
		s, err := openapi.Parse(doc)
		if err != nil {
			return
		}
		again, err := openapi.Parse(doc)
		if err != nil {
			t.Fatalf("a second Parse failed: %v", err)
		}
		sv := readServed(doc)
		for _, op := range s.Operations() {
			other, _ := again.Operation(op.ID)
			checkOutput(t, op, other, sv)
		}
	})
}

// checkOutput checks one operation's output schema (see FuzzOutputSchema).
func checkOutput(t *testing.T, op, again *openapi.Operation, sv served) {
	t.Helper()
	out := op.OutputSchema()
	if !reflect.DeepEqual(out, again.OutputSchema()) {
		t.Fatalf("%s: a second Parse derives another output schema", op.ID)
	}
	if out == nil {
		return
	}
	if out["type"] != "object" {
		t.Fatalf("%s: root type %v", op.ID, out["type"])
	}
	if _, err := json.Marshal(out); err != nil {
		t.Fatalf("%s: does not encode: %v", op.ID, err)
	}
	if v := openapi.Check(out, map[string]any{}); len(v) != 0 {
		t.Fatalf("%s: an empty object violates: %v", op.ID, v)
	}
	defs, _ := out["$defs"].(map[string]any)
	walk(out, "", func(key string, v any) {
		ref, ok := v.(string)
		if key != "$ref" || !ok {
			return
		}
		if name, local := strings.CutPrefix(ref, "#/$defs/"); local {
			if _, found := defs[name]; !found {
				t.Fatalf("%s: %s has no $defs entry", op.ID, ref)
			}
		}
	})
	if name, found := ownMarkedProperty("writeOnly", out); found {
		t.Fatalf("%s: output keeps the writeOnly property %q", op.ID, name)
	}
	checkTopMembers(t, op.ID, out, sv)
}

// checkTopMembers checks that no top-level output property (one per shape:
// the root, or each anyOf branch of several responses) is writeOnly as
// served (markedBy). The items or value that carries a whole array or
// scalar response is the value's root, which names no property, so the
// keyword there would mark the response itself as one Arcane never
// returns; a member the property rule kept (no writeOnly on its own keys)
// is one Arcane returns, so a keyword that reaches it through a reference
// would say otherwise.
func checkTopMembers(t *testing.T, id string, out map[string]any, sv served) {
	t.Helper()
	defs, _ := out["$defs"].(map[string]any)
	shapes := []any{out}
	if branches, ok := out["anyOf"].([]any); ok {
		shapes = append(shapes, branches...)
	}
	for _, shape := range shapes {
		props, _ := asObject(shape)["properties"].(map[string]any)
		for name, ps := range props {
			if markedBy("writeOnly", ps, defs, sv.ownDefs) {
				t.Fatalf("%s: the output member %q is writeOnly as served", id, name)
			}
		}
	}
}

func asObject(v any) map[string]any {
	m, _ := v.(map[string]any)
	return m
}

// FuzzCheck runs Check and Conform on arbitrary schemas and values: they
// never panic, Conform never modifies its input, and what Conform returns
// has no violation left whenever the schema admits null below its root and
// an object at it (as every relaxed output schema does).
func FuzzCheck(f *testing.F) {
	for _, tc := range checkCases {
		f.Add([]byte(tc.schema), []byte(tc.value))
	}
	f.Fuzz(func(t *testing.T, schemaJSON, valueJSON []byte) {
		var schema map[string]any
		var value any
		if json.Unmarshal(schemaJSON, &schema) != nil || json.Unmarshal(valueJSON, &value) != nil {
			return
		}
		before, err := json.Marshal(value)
		if err != nil {
			t.Fatalf("a decoded value does not encode: %v", err)
		}
		_ = openapi.Check(schema, value)
		fixed, _ := openapi.Conform(schema, value)
		after, err := json.Marshal(value)
		if err != nil || !bytes.Equal(after, before) {
			t.Fatalf("Conform modified its input (%v)", err)
		}
		if _, isObject := value.(map[string]any); !isObject || !nullable(schema) {
			return
		}
		if len(openapi.Check(schema, map[string]any{})) > 0 {
			return
		}
		if v := openapi.Check(schema, fixed); len(v) != 0 {
			t.Fatalf("the conformed value still violates %s: %v", schemaJSON, v)
		}
	})
}

// nullable reports a schema in which null fits every subschema below the
// root: the shape relaxed output schemas have. It is conservative: any
// keyword it does not know makes it false.
func nullable(schema map[string]any) bool {
	for k, x := range schema {
		if k != "type" && !keywordAdmitsNull(k, x) {
			return false
		}
	}
	return true
}

// nullFits reports whether null fits a schema below the root and every
// subschema under it.
func nullFits(v any) bool {
	schema, isMap := v.(map[string]any)
	if !isMap {
		return false // a boolean schema may be false
	}
	typ, typed := schema["type"]
	return nullable(schema) && (!typed || admitsNull(typ))
}

// keywordAdmitsNull reports whether null fits every subschema of a keyword
// other than type.
func keywordAdmitsNull(keyword string, value any) bool {
	switch keyword {
	case "properties", "$defs":
		schemas, _ := value.(map[string]any)
		for _, s := range schemas {
			if !nullFits(s) {
				return false
			}
		}
		return true
	case "items", "additionalProperties":
		return nullFits(value)
	case "description", "title":
		return true
	default:
		return false
	}
}

func admitsNull(t any) bool {
	switch x := t.(type) {
	case string:
		return x == "null"
	case []any:
		for _, s := range x {
			if s == "null" {
				return true
			}
		}
	}
	return false
}
