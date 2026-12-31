// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

package releasetargets

import (
	"slices"
	"testing"
)

// TestAll_Targets_NamedAlikeInEveryChannel builds each name of a target from
// its system and architecture, in the words of the channel it is for.
func TestAll_Targets_NamedAlikeInEveryChannel(t *testing.T) {
	linux := func(cpu string) string {
		return "manylinux_2_17_" + cpu + ".manylinux2014_" + cpu + ".musllinux_1_1_" + cpu
	}
	want := []Target{
		{"linux", "amd64", "arcane-mcp-linux-amd64", "linux-x64", linux("x86_64"), "linux-x64"},
		{"linux", "arm64", "arcane-mcp-linux-arm64", "linux-arm64", linux("aarch64"), "linux-arm64"},
		{"darwin", "amd64", "arcane-mcp-darwin-amd64", "darwin-x64", "macosx_13_0_x86_64", "osx-x64"},
		{"darwin", "arm64", "arcane-mcp-darwin-arm64", "darwin-arm64", "macosx_13_0_arm64", "osx-arm64"},
		{"windows", "amd64", "arcane-mcp-windows-amd64.exe", "win32-x64", "win_amd64", "win-x64"},
		{"windows", "arm64", "arcane-mcp-windows-arm64.exe", "win32-arm64", "win_arm64", "win-arm64"},
	}
	got := All()
	if !slices.Equal(got, want) {
		t.Errorf("All() = %+v, want %+v", got, want)
	}
	got[0].Asset = "changed"
	if All()[0].Asset == "changed" {
		t.Error("a caller of All can change the table")
	}
}

func TestFor_System_ItsTargetOrNone(t *testing.T) {
	for _, want := range All() {
		if got, ok := For(want.GOOS, want.GOARCH); !ok || got != want {
			t.Errorf("For(%s, %s) = %+v, %v", want.GOOS, want.GOARCH, got, ok)
		}
	}
	for _, c := range [][2]string{{"linux", "riscv64"}, {"freebsd", "amd64"}, {"", ""}} {
		if got, ok := For(c[0], c[1]); ok || got != (Target{}) {
			t.Errorf("For(%s, %s) = %+v, %v, want none", c[0], c[1], got, ok)
		}
	}
}

func TestTarget_Executable_ExeOnWindowsOnly(t *testing.T) {
	for goos, want := range map[string]string{"linux": "arcane-mcp", "darwin": "arcane-mcp", "windows": "arcane-mcp.exe"} {
		if got := (Target{GOOS: goos}).Executable("arcane-mcp"); got != want {
			t.Errorf("%s: %q, want %q", goos, got, want)
		}
	}
}

func TestTarget_MinimumMacOS_OfTheWheelTag(t *testing.T) {
	for tag, want := range map[string]string{
		"macosx_13_0_arm64": "13.0", "macosx_10_15_x86_64": "10.15", "win_amd64": "", "manylinux_2_17_x86_64": "", "": "",
	} {
		if got := (Target{WheelTag: tag}).MinimumMacOS(); got != want {
			t.Errorf("%q: %q, want %q", tag, got, want)
		}
	}
}
