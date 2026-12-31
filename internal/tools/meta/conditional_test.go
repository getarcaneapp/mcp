// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

package meta_test

import (
	"strings"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/tools/meta"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

// An action only some of whose calls destroy is marked with the arguments
// that do, not as destructive outright.
func TestDescription_ConditionallyDestructive_NamesTheCondition(t *testing.T) {
	stop := action("w.lifecycle", "Stop or start a widget", flags{mutating: true, destructive: true}, "action")
	stop.DestructiveWhen = []toolutil.DestructiveCondition{{Param: "action", Values: []any{"kill"}}}
	got := meta.Description("w", []*toolutil.ActionSpec{stop, action("w.delete", "Delete", flags{mutating: true, destructive: true})})
	_, lines, _ := strings.Cut(got, "\n")
	want := "- lifecycle: Stop or start a widget (action) [destructive when " + stop.DestructiveWhenText() + "]\n" +
		"- delete: Delete [destructive]"
	if lines != want || !strings.Contains(stop.DestructiveWhenText(), "kill") {
		t.Errorf("actions =\n%s\nwant\n%s", lines, want)
	}
}
