// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

// Command release_packages builds the PyPI and NuGet packages of a release
// from its binaries, checks them before they are uploaded, and reads the
// release back from every channel afterwards:
//
//	go run ./cmd/release_packages build-pypi --binaries dist/assets --version X.Y.Z
//	go run ./cmd/release_packages validate-pypi dist/pypi --binaries dist/assets --smoke
//	go run ./cmd/release_packages build-nuget --binaries dist/assets --version X.Y.Z --commit SHA
//	go run ./cmd/release_packages validate-nuget dist/nuget --binaries dist/assets --smoke
//	go run ./cmd/release_packages verify-published X.Y.Z checksums.txt
//
// Run it in a checkout of the repository: the packages take their README, the
// license and the icon from it, and a validator compares with them. A path on
// the command line has to be in the checkout, the working directory or a
// temporary directory. Only the dotnet of --dotnet may be anywhere.
//
// # The same files every time
//
// A build of the same binaries from the same checkout gives the same bytes:
// the entries have a fixed order, time and mode. The compression is that of
// compress/flate, which another version of Go may do differently, so the
// version of Go in go.mod is part of what makes a package. So is the --commit
// of build-nuget, which every nuspec names.
//
// Up to v3.1.0 Python scripts did this work. testdata holds a record of what
// they built, and the tests hold the builds of this command to it.
//
// # What it may import
//
// The standard library and this module, and nothing else: its output is what
// the release's signatures are about. A test holds it to that.
//
// The structure follows the command of the same name in
// jmrplens/gitlab-mcp-server.
package main
