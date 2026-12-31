// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

package manifest_test

import (
	"context"
	"math"
	"strings"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/tools/actioncatalog"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

// An action whose example JSON cannot write (NaN) fails the read of its own
// detail, with the reason; the list, which has no example, is still served.
func TestDetail_ExampleJSONCannotWrite_FailsThatReadOnly(t *testing.T) {
	cat, err := actioncatalog.Build([]toolutil.ActionSpec{{
		ID: "x.get", Domain: "x", Action: "get", OperationID: "op-get", Title: "Get x", Description: "Get x",
		InputSchema: map[string]any{"type": "object"},
		Example:     map[string]any{"ratio": math.NaN()},
		Handler: func(context.Context, *toolutil.Deps, *toolutil.ActionSpec, map[string]any) (*toolutil.Result, error) {
			return &toolutil.Result{}, nil
		},
	}}, actioncatalog.Options{})
	if err != nil {
		t.Fatal(err)
	}
	cs := sessionOf(t, cat)
	if d, readErr := read(t, cs, "arcane://tools/x.get"); readErr == nil || !strings.Contains(readErr.Error(), "encode manifest: json: unsupported value: NaN") {
		t.Errorf("detail = %v, %v", d, readErr)
	}
	list, err := read(t, cs, "arcane://tools")
	if err != nil || list["count"] != 1.0 {
		t.Errorf("list = %v, %v", list, err)
	}
}
