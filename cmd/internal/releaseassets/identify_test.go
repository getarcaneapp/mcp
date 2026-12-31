// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

package releaseassets

import (
	"debug/elf"
	"debug/macho"
	"debug/pe"
	"encoding/binary"
	"os"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/releasetargets"
)

// elfFile is a 64-bit little-endian Linux executable with a program header of
// each of the types.
func elfFile(machine elf.Machine, types ...elf.ProgType) []byte {
	le := binary.LittleEndian
	b := make([]byte, 64+56*len(types))
	copy(b, "\x7fELF\x02\x01\x01")
	le.PutUint16(b[16:], uint16(elf.ET_EXEC))
	le.PutUint16(b[18:], uint16(machine))
	le.PutUint32(b[20:], uint32(elf.EV_CURRENT))
	le.PutUint64(b[32:], 64) // where the program headers are
	le.PutUint16(b[54:], 56) // the size of one
	le.PutUint16(b[56:], uint16(len(types)))
	for i, typ := range types {
		le.PutUint32(b[64+56*i:], uint32(typ))
	}
	return b
}

// machOFile is a 64-bit little-endian macOS executable with the load commands.
func machOFile(cpu macho.Cpu, commands ...[]uint32) []byte {
	words := slices.Concat(commands...)
	header := []uint32{macho.Magic64, uint32(cpu), 0, uint32(macho.TypeExec), uint32(len(commands)), uint32(4 * len(words)), 0, 0}
	var b []byte
	for _, w := range append(header, words...) {
		b = binary.LittleEndian.AppendUint32(b, w)
	}
	return b
}

// peFile is the smallest file debug/pe reads.
func peFile(machine uint16) []byte {
	b := make([]byte, 128)
	copy(b, "MZ")
	binary.LittleEndian.PutUint32(b[0x3c:], 0x40)
	copy(b[0x40:], "PE\x00\x00")
	binary.LittleEndian.PutUint16(b[0x44:], machine)
	return b
}

// The load commands of the tests: one about the version of each form, and one
// about something else.
var (
	buildVersion = []uint32{0x32, 24, 1, 13 << 16, 14 << 16, 0}
	olderForm    = []uint32{0x24, 16, 10<<16 | 15<<8 | 7, 11 << 16}
	uuidCommand  = []uint32{0x1b, 24, 1, 2, 3, 4}
)

func TestIdentify_ReleaseBinaries_TargetAndPromises(t *testing.T) {
	for _, c := range []struct {
		name string
		data []byte
		want Binary
	}{
		{"static", elfFile(elf.EM_X86_64, elf.PT_LOAD, elf.PT_NOTE), Binary{GOOS: "linux", GOARCH: "amd64"}},
		{"static for arm64", elfFile(elf.EM_AARCH64, elf.PT_LOAD), Binary{GOOS: "linux", GOARCH: "arm64"}},
		{"without program headers", elfFile(elf.EM_X86_64), Binary{GOOS: "linux", GOARCH: "amd64"}},
		{"with an interpreter", elfFile(elf.EM_X86_64, elf.PT_LOAD, elf.PT_INTERP, elf.PT_DYNAMIC), Binary{GOOS: "linux", GOARCH: "amd64", Dynamic: "PT_INTERP"}},
		{"position-independent", elfFile(elf.EM_X86_64, elf.PT_DYNAMIC), Binary{GOOS: "linux", GOARCH: "amd64", Dynamic: "PT_DYNAMIC"}},
		{"macOS", machOFile(macho.CpuArm64, uuidCommand, buildVersion), Binary{GOOS: "darwin", GOARCH: "arm64", MinimumMacOS: "13.0"}},
		{"macOS, older form", machOFile(macho.CpuAmd64, olderForm), Binary{GOOS: "darwin", GOARCH: "amd64", MinimumMacOS: "10.15"}},
		{"macOS, both forms", machOFile(macho.CpuAmd64, olderForm, buildVersion), Binary{GOOS: "darwin", GOARCH: "amd64", MinimumMacOS: "10.15"}},
		{"macOS, no version", machOFile(macho.CpuAmd64, uuidCommand), Binary{GOOS: "darwin", GOARCH: "amd64"}},
		{"macOS, minor version", machOFile(macho.CpuArm64, []uint32{0x32, 16, 1, 13<<16 | 5<<8 | 1}), Binary{GOOS: "darwin", GOARCH: "arm64", MinimumMacOS: "13.5"}},
		{"another Apple system", machOFile(macho.CpuArm64, []uint32{0x32, 16, 2, 13 << 16}), Binary{GOOS: "darwin", GOARCH: "arm64"}},
		{"version cut short", machOFile(macho.CpuArm64, []uint32{0x32, 12, 1}), Binary{GOOS: "darwin", GOARCH: "arm64"}},
		{"older form cut short", machOFile(macho.CpuArm64, []uint32{0x24, 8}), Binary{GOOS: "darwin", GOARCH: "arm64"}},
		{"older form without the SDK", machOFile(macho.CpuArm64, []uint32{0x24, 12, 12 << 16}), Binary{GOOS: "darwin", GOARCH: "arm64", MinimumMacOS: "12.0"}},
		{"Windows", peFile(pe.IMAGE_FILE_MACHINE_AMD64), Binary{GOOS: "windows", GOARCH: "amd64"}},
		{"Windows for arm64", peFile(pe.IMAGE_FILE_MACHINE_ARM64), Binary{GOOS: "windows", GOARCH: "arm64"}},
	} {
		if got, err := Identify(c.data); err != nil || got != c.want {
			t.Errorf("%s: %+v, %v, want %+v", c.name, got, err, c.want)
		}
	}
}

func TestIdentify_OtherFiles_Refused(t *testing.T) {
	elf32, bigEndian := elfFile(elf.EM_X86_64), elfFile(elf.EM_X86_64)
	elf32[elf.EI_CLASS] = byte(elf.ELFCLASS32)
	bigEndian[elf.EI_DATA] = byte(elf.ELFDATA2MSB)
	binary.BigEndian.PutUint32(bigEndian[20:], 1)
	binary.BigEndian.PutUint64(bigEndian[32:], 64)
	clear(elf32[32:40]) // e_phoff here, and where a 32-bit file says it has sections
	notPE := peFile(pe.IMAGE_FILE_MACHINE_AMD64)
	copy(notPE[0x40:], "NE")
	mach := machOFile(macho.CpuArm64, buildVersion)
	const none = "is not an ELF, 64-bit Mach-O or PE file"
	for _, c := range []struct {
		name string
		data []byte
		want string
	}{
		{"nothing", nil, none},
		{"a script", []byte("#!/bin/sh\n"), none},
		{"32-bit Mach-O", append(binary.LittleEndian.AppendUint32(nil, macho.Magic32), mach[4:]...), none},
		{"universal Mach-O", append(binary.BigEndian.AppendUint32(nil, macho.MagicFat), mach[4:]...), none},
		{"ELF magic alone", []byte("\x7fELF"), "is not a well-formed ELF file: "},
		{"32-bit ELF", elf32, "is not a little-endian 64-bit ELF file"},
		{"big-endian ELF", bigEndian, "is not a little-endian 64-bit ELF file"},
		{"program headers cut short", elfFile(elf.EM_X86_64, elf.PT_LOAD, elf.PT_LOAD)[:64+56], "is not a well-formed ELF file: "},
		{"ELF for riscv64", elfFile(elf.EM_RISCV), "is for the ELF machine 0xf3, which the release does not build"},
		{"Mach-O magic alone", mach[:4], "is not a well-formed Mach-O file: "},
		{"load commands cut short", mach[:40], "is not a well-formed Mach-O file: "},
		{"load command of no size", machOFile(macho.CpuArm64, []uint32{0, 0}), "is not a well-formed Mach-O file: invalid command block size"},
		{"Mach-O for ppc64", machOFile(macho.CpuPpc64), "is for the Mach-O CPU 0x1000012, which the release does not build"},
		{"MZ alone", []byte("MZ"), "is not a well-formed PE file: "},
		{"DOS file", notPE, "is not a well-formed PE file: "},
		{"PE for 386", peFile(pe.IMAGE_FILE_MACHINE_I386), "is for the PE machine 0x14c, which the release does not build"},
	} {
		got, err := Identify(c.data)
		if err == nil || !strings.HasPrefix(err.Error(), c.want) {
			t.Errorf("%s: %v, want an error that begins with %q", c.name, err, c.want)
		}
		if got != (Binary{}) {
			t.Errorf("%s: refused, and gave %+v", c.name, got)
		}
	}
}

// TestIdentify_TheRunningTest reads a real binary: this test's own, which the
// linker wrote for the system it runs on.
func TestIdentify_TheRunningTest(t *testing.T) {
	if _, released := releasetargets.For(runtime.GOOS, runtime.GOARCH); !released {
		t.Skipf("the release has no binary for %s/%s", runtime.GOOS, runtime.GOARCH)
	}
	path, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	got, err := Identify(data)
	if err != nil || got.GOOS != runtime.GOOS || got.GOARCH != runtime.GOARCH {
		t.Errorf("%+v, %v", got, err)
	}
	if runtime.GOOS == "darwin" && !strings.Contains(got.MinimumMacOS, ".") {
		t.Errorf("no minimum macOS in a binary Go linked: %+v", got)
	}
}

// TestIdentify_PublishedBinaries reads the binaries of a release when
// RELEASE_ASSETS names the directory they are in, and holds each to the table.
func TestIdentify_PublishedBinaries(t *testing.T) {
	dir := os.Getenv("RELEASE_ASSETS")
	if dir == "" {
		t.Skip("RELEASE_ASSETS is not set")
	}
	assets, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = assets.Close() }()
	for _, target := range releasetargets.All() {
		data, readErr := assets.ReadFile(target.Asset)
		if readErr != nil {
			t.Fatal(readErr)
		}
		want := Binary{GOOS: target.GOOS, GOARCH: target.GOARCH, MinimumMacOS: target.MinimumMacOS()}
		if got, identifyErr := Identify(data); identifyErr != nil || got != want {
			t.Errorf("%s: %+v, %v, want %+v", target.Asset, got, identifyErr, want)
		}
	}
}
