// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

package config

import (
	"flag"
	"strings"
	"testing"
)

// TestValidHeaderName_EveryByte takes the letters, the digits and the 15
// symbols of an RFC 9110 token, wherever they stand, and no other byte.
func TestValidHeaderName_EveryByte(t *testing.T) {
	for i := range 256 {
		c := byte(i)
		letter := (c|0x20) >= 'a' && (c|0x20) <= 'z'
		digit := c >= '0' && c <= '9'
		want := letter || digit || strings.IndexByte("!#$%&'*+-.^_`|~", c) >= 0
		for _, name := range []string{string([]byte{c}), string([]byte{'X', c, 'Y'})} {
			if got := validHeaderName(name); got != want {
				t.Errorf("validHeaderName(%q) = %v, want %v", name, got, want)
			}
		}
	}
	if validHeaderName("X-F\u00f3rwarded") {
		t.Error("a letter outside ASCII is taken")
	}
}

func TestFlagVariable_UsageShapes(t *testing.T) {
	tests := []struct {
		usage string
		want  string
	}{
		{"listen address (ARCANE_MCP_HTTP_ADDR)", "ARCANE_MCP_HTTP_ADDR"},
		{"(ARCANE_URL)", "ARCANE_URL"},
		{"an unclosed (ARCANE_URL", ""},
		{"no variable", ""},
		{"closed only)", ""},
	}
	for _, tt := range tests {
		t.Run(tt.usage, func(t *testing.T) {
			if got := flagVariable(&flag.Flag{Usage: tt.usage}); got != tt.want {
				t.Errorf("flagVariable(%q) = %q, want %q", tt.usage, got, tt.want)
			}
		})
	}
}
