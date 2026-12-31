// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

package releaseassets

import (
	"bytes"
	"debug/elf"
	"debug/macho"
	"debug/pe"
	"encoding/binary"
	"errors"
	"fmt"
)

// Binary is what a release binary says about itself.
type Binary struct {
	// GOOS and GOARCH are the target its headers name.
	GOOS, GOARCH string
	// Dynamic is why a Linux binary is not static, "PT_INTERP" or
	// "PT_DYNAMIC", and "" for a static one.
	Dynamic string
	// MinimumMacOS is the oldest macOS a macOS binary says it runs on, as
	// "13.0", and "" when it says none.
	MinimumMacOS string
}

// The architecture each format's machine number is for.
var (
	elfArches   = map[elf.Machine]string{elf.EM_X86_64: "amd64", elf.EM_AARCH64: "arm64"}
	machOArches = map[macho.Cpu]string{macho.CpuAmd64: "amd64", macho.CpuArm64: "arm64"}
	peArches    = map[uint16]string{pe.IMAGE_FILE_MACHINE_AMD64: "amd64", pe.IMAGE_FILE_MACHINE_ARM64: "arm64"}
)

// machOMagic opens a 64-bit little-endian Mach-O file.
var machOMagic = binary.LittleEndian.AppendUint32(nil, macho.Magic64)

// Identify reads a whole release binary. Its errors complete a sentence that
// begins with the binary: "is not an ELF, 64-bit Mach-O or PE file".
//
// The first bytes choose the format, and the reader of the standard library
// for it refuses a file whose headers are cut short or do not agree. A
// readable file for another machine is refused with the machine's number.
func Identify(data []byte) (Binary, error) {
	switch {
	case bytes.HasPrefix(data, []byte(elf.ELFMAG)):
		return identifyELF(data)
	case bytes.HasPrefix(data, machOMagic):
		return identifyMachO(data)
	case bytes.HasPrefix(data, []byte("MZ")):
		return identifyPE(data)
	default:
		return Binary{}, errors.New("is not an ELF, 64-bit Mach-O or PE file")
	}
}

// identifyELF reads a Linux binary.
func identifyELF(data []byte) (Binary, error) {
	f, err := elf.NewFile(bytes.NewReader(data))
	if err != nil {
		return Binary{}, fmt.Errorf("is not a well-formed ELF file: %w", err)
	}
	if f.Class != elf.ELFCLASS64 || f.Data != elf.ELFDATA2LSB {
		return Binary{}, errors.New("is not a little-endian 64-bit ELF file")
	}
	arch, known := elfArches[f.Machine]
	if !known {
		return Binary{}, fmt.Errorf("is for the ELF machine %#x, which the release does not build", uint16(f.Machine))
	}
	return Binary{GOOS: "linux", GOARCH: arch, Dynamic: dynamicHeader(f)}, nil
}

// dynamicHeader names the first program header that a static binary does not
// have, or "". The kernel starts a file with PT_INTERP through the loader it
// names, which a system with another libc lacks; PT_DYNAMIC is what the loader
// reads.
func dynamicHeader(f *elf.File) string {
	for _, p := range f.Progs {
		if p.Type == elf.PT_INTERP || p.Type == elf.PT_DYNAMIC {
			return p.Type.String()
		}
	}
	return ""
}

// identifyMachO reads a macOS binary of one architecture.
func identifyMachO(data []byte) (Binary, error) {
	f, err := macho.NewFile(bytes.NewReader(data))
	if err != nil {
		return Binary{}, fmt.Errorf("is not a well-formed Mach-O file: %w", err)
	}
	arch, known := machOArches[f.Cpu]
	if !known {
		return Binary{}, fmt.Errorf("is for the Mach-O CPU %#x, which the release does not build", uint32(f.Cpu))
	}
	return Binary{GOOS: "darwin", GOARCH: arch, MinimumMacOS: minimumMacOS(f)}, nil
}

// The load commands that say which system a Mach-O file needs, which
// debug/macho gives as bytes. LC_BUILD_VERSION has a platform before the
// version, and LC_VERSION_MIN_MACOSX is the older form, for macOS alone.
const (
	lcVersionMinMacOSX = 0x24
	lcBuildVersion     = 0x32
	platformMacOS      = 1
)

// minimumMacOS is the oldest macOS the first load command about it names.
func minimumMacOS(f *macho.File) string {
	for _, load := range f.Loads {
		raw := load.Raw()
		words := make([]uint32, len(raw)/4)
		for i := range words {
			words[i] = f.ByteOrder.Uint32(raw[4*i:])
		}
		// Every load command has at least its number and its size.
		switch {
		case words[0] == lcVersionMinMacOSX && len(words) > 2:
			return macOSVersion(words[2])
		case words[0] == lcBuildVersion && len(words) > 3 && words[2] == platformMacOS:
			return macOSVersion(words[3])
		}
	}
	return ""
}

// macOSVersion writes a version of a load command: the major number in the
// high half, then the minor and the patch in a byte each. The patch is left
// out, as the tag of a wheel has none.
func macOSVersion(v uint32) string { return fmt.Sprintf("%d.%d", v>>16, v>>8&0xff) }

// identifyPE reads a Windows binary.
func identifyPE(data []byte) (Binary, error) {
	f, err := pe.NewFile(bytes.NewReader(data))
	if err != nil {
		return Binary{}, fmt.Errorf("is not a well-formed PE file: %w", err)
	}
	arch, known := peArches[f.Machine]
	if !known {
		return Binary{}, fmt.Errorf("is for the PE machine %#x, which the release does not build", f.Machine)
	}
	return Binary{GOOS: "windows", GOARCH: arch}, nil
}
