// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

package genfile_test

import (
	"math"
	"strings"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/cmd/internal/genfile"
)

func TestText_WhatTheFileHolds(t *testing.T) {
	value := map[string]any{"b": "<&>", "a": []int{1}}
	for _, tt := range []struct {
		name string
		make func() ([]byte, error)
		want string
	}{
		{
			"JSON", func() ([]byte, error) { return genfile.JSON("a.json", value, " ") },
			"{\n \"a\": [\n  1\n ],\n \"b\": \"\\u003c\\u0026\\u003e\"\n}\n",
		},
		{
			"PlainJSON", func() ([]byte, error) { return genfile.PlainJSON("a.json", value, "  ") },
			"{\n  \"a\": [\n    1\n  ],\n  \"b\": \"<&>\"\n}\n",
		},
		{
			"Go", func() ([]byte, error) { return genfile.Go("a.go", []byte("package a\nvar  x=1\n")) },
			"package a\n\nvar x = 1\n",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got, err := tt.make()
			if err != nil || string(got) != tt.want {
				t.Errorf("%q, %v, want %q", got, err, tt.want)
			}
		})
	}
}

// What has no text gives an error that names the file, and nothing to write.
func TestText_WithoutOne_NamesTheFile(t *testing.T) {
	number := map[string]float64{"n": math.NaN()}
	for _, tt := range []struct {
		name string
		make func() ([]byte, error)
		want string
	}{
		{"JSON", func() ([]byte, error) { return genfile.JSON("a.json", number, " ") }, "encode a.json: json: "},
		{"PlainJSON", func() ([]byte, error) { return genfile.PlainJSON("b.json", number, " ") }, "encode b.json: json: "},
		{"Go", func() ([]byte, error) { return genfile.Go("a.go", []byte("package a\nvar = 1\n")) }, "format a.go: 2:5: "},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got, err := tt.make()
			if got != nil || err == nil || !strings.HasPrefix(err.Error(), tt.want) {
				t.Errorf("%q, %v, want nothing and %q", got, err, tt.want)
			}
		})
	}
}
