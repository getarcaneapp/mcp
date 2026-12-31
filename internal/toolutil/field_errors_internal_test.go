// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

package toolutil

import "testing"

// splitFieldPath cuts a field path before its first separator. A path that
// starts with one names no field, so its head is empty.
func TestSplitFieldPath(t *testing.T) {
	for _, tt := range []struct{ path, head, tail string }{
		{"name", "name", ""},
		{"name.sub[0]", "name", ".sub[0]"},
		{"ports[0].host", "ports", "[0].host"},
		{"[0].host", "", "[0].host"},
		{".sub", "", ".sub"},
		{"", "", ""},
	} {
		if head, tail := splitFieldPath(tt.path); head != tt.head || tail != tt.tail {
			t.Errorf("splitFieldPath(%q) = %q, %q, want %q, %q", tt.path, head, tail, tt.head, tt.tail)
		}
	}
}
