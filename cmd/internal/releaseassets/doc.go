// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

// Package releaseassets reads what a release publishes: its checksums.txt,
// and the binaries that list names. It follows the package of the same name in
// jmrplens/gitlab-mcp-server.
//
// [ReadChecksums] and [ParseChecksums] refuse a list with a line they do not
// understand, since a file it was about would go unchecked.
//
// [Identify] reads a whole binary with debug/elf, debug/macho or debug/pe and
// says what it is for: a 64-bit little-endian file for Linux, macOS or
// Windows, on amd64 or arm64. It also says the two facts the package tags
// promise. A Linux binary is static, or [Binary.Dynamic] names the program
// header that says it is not: the wheels are tagged for glibc and for musl,
// and only a static binary runs on both. [Binary.MinimumMacOS] is the oldest
// macOS a macOS binary says it runs on, which the tag of its wheel repeats.
//
// gitlab-mcp-server's binaries are dynamic and need glibc, so its own release
// check demands an interpreter. That is the opposite of the rule here.
package releaseassets
