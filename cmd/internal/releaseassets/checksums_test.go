// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

package releaseassets

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// digestOfABC is the SHA-256 of "abc", from the example of FIPS 180-2.
const digestOfABC = "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad"

func TestDigest_ABC_LowercaseHex(t *testing.T) {
	if got := Digest([]byte("abc")); got != digestOfABC {
		t.Errorf("%s, want %s", got, digestOfABC)
	}
}

func TestIsDigest_OnlyLowercaseSHA256(t *testing.T) {
	for s, want := range map[string]bool{
		digestOfABC:                               true,
		strings.Repeat("0123456789abcdef", 4):     true,
		digestOfABC[1:]:                           false,
		digestOfABC + "0":                         false,
		strings.ToUpper(digestOfABC):              false,
		"g" + digestOfABC[1:]:                     false,
		digestOfABC[:30] + "x" + digestOfABC[31:]: false,
		"": false,
	} {
		if got := IsDigest(s); got != want {
			t.Errorf("%q: %v", s, got)
		}
	}
}

// A name of a list goes into a path and into a URL.
func TestIsFileName_OnlyOneSegment(t *testing.T) {
	for _, name := range []string{
		"arcane-mcp-windows-amd64.exe", "THIRD_PARTY_NOTICES", "jmrp.io-arcane-mcp-1.2.3.tgz", "a+b", ".x", "...",
	} {
		if !IsFileName(name) {
			t.Errorf("%q is refused", name)
		}
	}
	for _, name := range []string{
		"", ".", "..", "../x", "a/b", `a\b`, "/a", "C:a", "a b", " a", "a\n", "a?b", "a#b", "a%2fb", "*a", "é", "a@b", "a\x00",
	} {
		if IsFileName(name) {
			t.Errorf("%q is taken", name)
		}
	}
}

func TestParseChecksums_List_NamesInItsOrder(t *testing.T) {
	other := strings.Repeat("0", 64)
	list := digestOfABC + "  zeta\n" + other + "  alpha.exe\n" + digestOfABC + "  Beta"
	want := Checksums{
		Names:   []string{"zeta", "alpha.exe", "Beta"},
		Digests: map[string]string{"zeta": digestOfABC, "alpha.exe": other, "Beta": digestOfABC},
	}
	for name, text := range map[string]string{"with a last newline": list + "\n", "without": list} {
		if got, err := ParseChecksums([]byte(text)); err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("%s: %v, %v", name, got, err)
		}
	}
}

// TestParseChecksums_OtherLines_Refused has the lines the Python scripts
// skipped, or read in another way: each now stops the run.
func TestParseChecksums_OtherLines_Refused(t *testing.T) {
	good := digestOfABC + "  a\n"
	for _, c := range []struct{ name, text, want string }{
		{"empty", "", `1: "" is not a SHA-256, two spaces and a file name`},
		{"blank line first", "\n" + good, `1: "" is not`},
		{"blank line last", good + "\n", `2: "" is not`},
		{"comment", good + "# x\n", `2: "# x" is not`},
		{"no separator", digestOfABC + "a\n", "1: "},
		{"one space", digestOfABC + " a\n", "1: "},
		{"three spaces", digestOfABC + "   a\n", "1: "},
		{"tab", digestOfABC + "\ta\n", "1: "},
		{"binary mode", digestOfABC + " *a\n", "1: "},
		{"CRLF", digestOfABC + "  a\r\n", "1: "},
		{"short digest", digestOfABC[1:] + "  a\n", "1: "},
		{"uppercase digest", strings.ToUpper(digestOfABC) + "  a\n", "1: "},
		{"no name", digestOfABC + "  \n", "1: "},
		{"path", digestOfABC + "  ../a\n", "1: "},
		{"twice", good + digestOfABC + "  b\n" + good, "3: a is listed twice"},
	} {
		t.Run(c.name, func(t *testing.T) {
			got, err := ParseChecksums([]byte(c.text))
			if err == nil || !strings.HasPrefix(err.Error(), c.want) {
				t.Errorf("%v, want an error that begins with %q", err, c.want)
			}
			if !reflect.DeepEqual(got, Checksums{}) {
				t.Errorf("refused, and gave %v", got)
			}
		})
	}
}

func TestReadChecksums_File_ReadOrNamed(t *testing.T) {
	path := filepath.Join(t.TempDir(), "checksums.txt")
	if _, err := ReadChecksums(path); !errors.Is(err, fs.ErrNotExist) || !strings.Contains(err.Error(), path) {
		t.Errorf("no file: %v", err)
	}
	for text, want := range map[string]string{digestOfABC + "  a\n": "", "x\n": path + `:1: "x" is not a SHA-256`} {
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		got, err := ReadChecksums(path)
		if want == "" && (err != nil || got.Digests["a"] != digestOfABC) {
			t.Errorf("a list: %v, %v", got, err)
		}
		if want != "" && (err == nil || !strings.HasPrefix(err.Error(), want) || got.Digests != nil) {
			t.Errorf("not a list: %v, %v, want %q", got, err, want)
		}
	}
}
