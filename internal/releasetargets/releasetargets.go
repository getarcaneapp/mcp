// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

// Package releasetargets is the table of the six platforms a release builds a
// binary for, with the name each one has in every channel that ships it.
//
// cmd/release_packages builds and checks the PyPI and NuGet packages from it.
// test/release holds the tables of the other channels to it: the npm
// platform packages of scripts/build-npm.mjs, the release's assets and the
// Homebrew formula.
package releasetargets

import (
	"slices"
	"strings"
)

// ToolFramework is the target framework the pointer package of NuGet names
// its tool settings under, tools/<framework>/any/. The SDK reads it from that
// path, though nothing in the packages is .NET code: it is what makes .NET 10
// the oldest SDK that can run the tool.
const ToolFramework = "net10.0"

// Target is one platform.
type Target struct {
	// GOOS and GOARCH are what the binary is built for.
	GOOS, GOARCH string
	// Asset is the binary's name among the release's assets.
	Asset string
	// NPM is the suffix of the npm platform package: Node's platform and
	// architecture.
	NPM string
	// WheelTag is the platform tag of the PyPI wheel, a set of tags joined by
	// dots.
	//
	// The Linux binaries are static, so one wheel is right on glibc
	// (manylinux) and on musl (musllinux). The macOS tag names the oldest
	// macOS the binary says it runs on, which Go decides: when a new Go raises
	// it, validate-pypi and validate-nuget fail until this table says the
	// same.
	WheelTag string
	// RID is the .NET runtime identifier of the NuGet package. On Alpine,
	// linux-musl-x64 falls back to linux-x64.
	RID string
}

// all is the table, in the order every channel lists the platforms.
var all = []Target{
	{
		GOOS: "linux", GOARCH: "amd64", Asset: "arcane-mcp-linux-amd64", NPM: "linux-x64", RID: "linux-x64",
		WheelTag: "manylinux_2_17_x86_64.manylinux2014_x86_64.musllinux_1_1_x86_64",
	},
	{
		GOOS: "linux", GOARCH: "arm64", Asset: "arcane-mcp-linux-arm64", NPM: "linux-arm64", RID: "linux-arm64",
		WheelTag: "manylinux_2_17_aarch64.manylinux2014_aarch64.musllinux_1_1_aarch64",
	},
	{
		GOOS: "darwin", GOARCH: "amd64", Asset: "arcane-mcp-darwin-amd64", NPM: "darwin-x64", RID: "osx-x64",
		WheelTag: "macosx_13_0_x86_64",
	},
	{
		GOOS: "darwin", GOARCH: "arm64", Asset: "arcane-mcp-darwin-arm64", NPM: "darwin-arm64", RID: "osx-arm64",
		WheelTag: "macosx_13_0_arm64",
	},
	{
		GOOS: "windows", GOARCH: "amd64", Asset: "arcane-mcp-windows-amd64.exe", NPM: "win32-x64", RID: "win-x64",
		WheelTag: "win_amd64",
	},
	{
		GOOS: "windows", GOARCH: "arm64", Asset: "arcane-mcp-windows-arm64.exe", NPM: "win32-arm64", RID: "win-arm64",
		WheelTag: "win_arm64",
	},
}

// All returns the targets, in the order every channel lists them.
func All() []Target { return slices.Clone(all) }

// For returns the target of a system, and whether the release has one.
func For(goos, goarch string) (Target, bool) {
	for _, t := range all {
		if t.GOOS == goos && t.GOARCH == goarch {
			return t, true
		}
	}
	return Target{}, false
}

// Executable is the file name of the command name on the target's system.
func (t Target) Executable(name string) string {
	if t.GOOS == "windows" {
		return name + ".exe"
	}
	return name
}

// MinimumMacOS is the oldest macOS WheelTag names, as "13.0", or "" for a
// target of another system.
func (t Target) MinimumMacOS() string {
	version, found := strings.CutPrefix(t.WheelTag, "macosx_")
	if !found {
		return ""
	}
	major, rest, _ := strings.Cut(version, "_")
	minor, _, _ := strings.Cut(rest, "_")
	return major + "." + minor
}
