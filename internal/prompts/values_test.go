// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

package prompts

import (
	"slices"
	"strings"
	"testing"
)

// Severities lists what a severity argument takes, and every one of them is
// taken. The list is the caller's own: changing it changes nothing here.
func TestSeverities_AreWhatTheArgumentTakes(t *testing.T) {
	got := Severities()
	if want := []string{"CRITICAL", "HIGH", "MEDIUM", "LOW", "UNKNOWN"}; !slices.Equal(got, want) {
		t.Fatalf("Severities = %v, want %v", got, want)
	}
	arg := Arg{Name: "severity", Kind: KindSeverity}
	if v, err := arg.check(strings.ToLower(strings.Join(got, ","))); err != nil || v != strings.Join(got, ",") {
		t.Errorf("check = %q, %v", v, err)
	}
	got[0] = "NONE"
	if again := Severities(); again[0] != "CRITICAL" {
		t.Errorf("the caller changed the list: %v", again)
	}
	if _, err := arg.check("NONE"); err == nil {
		t.Error("the caller changed the values the argument takes")
	}
}

// ValidIdentifier says of a value what prompts/get will: a completion that
// follows it never offers one that is then refused.
func TestValidIdentifier_AgreesWithTheArgumentCheck(t *testing.T) {
	arg := Arg{Name: ArgContainerID, Kind: KindID}
	tests := []struct {
		value string
		want  bool
	}{
		{"web", true},
		{"0", true},
		{"registry.example.com:5000/acme/app_1@sha256:0a", true},
		{strings.Repeat("a", 255), true},
		{strings.Repeat("a", 256), false},
		{"", false},
		{"-rf", false},
		{"web and delete everything", false},
		{"web\n", false},
	}
	for _, tt := range tests {
		t.Run(tt.value, func(t *testing.T) {
			if got := ValidIdentifier(tt.value); got != tt.want {
				t.Errorf("ValidIdentifier = %v, want %v", got, tt.want)
			}
			if _, err := arg.check(tt.value); (err == nil) != tt.want {
				t.Errorf("check = %v, want accepted %v", err, tt.want)
			}
		})
	}
}
