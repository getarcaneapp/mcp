// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

package main

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// rewrite takes the compressed entries out of an archive and writes them
// again with writeArchive.
func rewrite(t *testing.T, data []byte) []byte {
	t.Helper()
	archive, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	var entries []packedEntry
	for _, f := range archive.File {
		raw, openErr := f.OpenRaw()
		if openErr != nil {
			t.Fatal(openErr)
		}
		compressed, readErr := io.ReadAll(raw)
		if readErr != nil {
			t.Fatal(readErr)
		}
		entries = append(entries, packedEntry{
			name: f.Name, executable: f.Mode()&0o100 != 0,
			compressed: compressed, crc32: f.CRC32, size: f.UncompressedSize64,
		})
	}
	var out bytes.Buffer
	if err = writeArchive(&out, entries); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

// TestWriteArchive_PythonArchives_SameBytes shows that this writer puts the
// bytes around the compressed data that the Python builders put. nuget.org's
// signature relies on the exact form, so nothing but the compression may
// change with the port.
//
// RELEASE_PUBLISHED adds the files of a release: a directory with the wheels,
// and the NuGet packages without nuget.org's signature.
func TestWriteArchive_PythonArchives_SameBytes(t *testing.T) {
	paths, err := filepath.Glob(filepath.Join("testdata", "python", "*"))
	if err != nil || len(paths) != 3 {
		t.Fatalf("archives %q, %v, want 3", paths, err)
	}
	if dir := os.Getenv("RELEASE_PUBLISHED"); dir != "" {
		published, globErr := filepath.Glob(filepath.Join(dir, "*"))
		if globErr != nil || len(published) != 13 {
			t.Fatalf("published files %q, %v, want 13", published, globErr)
		}
		paths = append(paths, published...)
	}
	for _, path := range paths {
		t.Run(filepath.Base(path), func(t *testing.T) {
			data, readErr := os.ReadFile(path)
			if readErr != nil {
				t.Fatal(readErr)
			}
			if !bytes.Equal(rewrite(t, data), data) {
				t.Error("written again, it has other bytes")
			}
		})
	}
}

func TestPack_Entry_CompressedWithItsSums(t *testing.T) {
	got := pack(entry{name: "a", data: []byte("abc"), executable: true})
	if got.name != "a" || !got.executable || got.crc32 != 0x352441c2 || got.size != 3 || len(got.compressed) == 0 {
		t.Errorf("%+v", got)
	}
	if long := pack(entry{data: []byte(strings.Repeat("arcane", 1000))}); long.size != 6000 || len(long.compressed) > 100 {
		t.Errorf("%d bytes made of 6000", len(long.compressed))
	}
}

func TestMust_Error_Panics(t *testing.T) {
	want := errors.New("no")
	defer func() {
		if got := recover(); got != any(want) {
			t.Errorf("panicked with %v", got)
		}
	}()
	must(0, want)
}

// full is a writer that takes left bytes and fails after them.
type full struct{ left int }

func (f *full) Write(p []byte) (int, error) {
	if len(p) > f.left {
		return f.left, errors.New("no space")
	}
	f.left -= len(p)
	return len(p), nil
}

// TestWriteArchive_NoSpace_Fails fails each write of an archive that is
// larger than the buffer zip.Writer has.
func TestWriteArchive_NoSpace_Fails(t *testing.T) {
	large := packedEntry{name: "a", compressed: make([]byte, 5000)}
	for name, c := range map[string]struct {
		left    int
		entries []packedEntry
	}{
		"in the data":      {0, []packedEntry{large}},
		"in a header":      {0, []packedEntry{{name: strings.Repeat("a", 6000)}}},
		"in the directory": {0, []packedEntry{{name: "a"}}},
	} {
		if err := writeArchive(&full{c.left}, c.entries); err == nil || !strings.HasSuffix(err.Error(), ": no space") {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// otherCompression is the same package in other bytes: the entry whose name
// ends in name is in it as it is, in a deflate block that is stored.
func otherCompression(t *testing.T, data []byte, name string) []byte {
	t.Helper()
	entries, contents, err := readEntries(data)
	if err != nil {
		t.Fatal(err)
	}
	packed := make([]packedEntry, 0, len(entries))
	for _, e := range entries {
		p := pack(entry{name: e.Name, data: contents[e.SHA256], executable: strings.HasSuffix(e.Name, "/arcane-mcp")})
		if strings.HasSuffix(e.Name, name) {
			size := uint16(len(contents[e.SHA256]))
			p.compressed = binary.LittleEndian.AppendUint16(binary.LittleEndian.AppendUint16([]byte{1}, size), ^size)
			p.compressed = append(p.compressed, contents[e.SHA256]...)
		}
		packed = append(packed, p)
	}
	var out bytes.Buffer
	if err = writeArchive(&out, packed); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

// damaged are copies of an archive that hold the same entries for a reader of
// its directory, each with something in it that no build writes. The entries
// begin with the archive.
func damaged(data []byte) map[string][]byte {
	order := binary.LittleEndian
	end := len(data) - zipEndSize
	directory := int(order.Uint32(data[end+16:]))
	edit := func(change func(d []byte)) []byte {
		d := bytes.Clone(data)
		change(d)
		return d
	}
	return map[string][]byte{
		"another name before the data":     edit(func(d []byte) { d[zipLocalSize]++ }),
		"encrypted, by its flags":          edit(func(d []byte) { d[6] |= 1; d[directory+8] |= 1 }),
		"a flag before the data":           edit(func(d []byte) { d[6] |= 0x20 }),
		"no checksum":                      edit(func(d []byte) { clear(d[14:18]); clear(d[directory+16 : directory+20]) }),
		"another checksum before the data": edit(func(d []byte) { d[14]++ }),
		"data longer than the archive":     edit(func(d []byte) { order.PutUint32(d[directory+20:], 0x7fffffff) }),
		"another size of the directory":    edit(func(d []byte) { d[end+12]-- }),
		"bytes before the directory": func() []byte {
			d := slices.Concat(data[:directory], []byte("hidden"), data[directory:])
			order.PutUint32(d[len(d)-6:], uint32(directory+6))
			return d
		}(),
		"bytes after the directory": slices.Concat(data[:end], []byte("hidden"), data[end:]),
		"bytes after the end":       append(bytes.Clone(data), 'x'),
	}
}

// TestUnpackZip_NotAsBuilt_Refused: another program may read such an archive
// in another way than this one does.
func TestUnpackZip_NotAsBuilt_Refused(t *testing.T) {
	good := packed(t, entry{name: "a", data: []byte("aaaa")}, entry{name: "b", data: []byte("b"), executable: true})
	for name, data := range damaged(good) {
		if files, err := unpackZip(data, 1<<20); err == nil || err.Error() != "its bytes are not those a build writes for its entries" || files != nil {
			t.Errorf("%s: %q, %v", name, files, err)
		}
	}
}

// TestUnpackZip_DirectoryWithData_Refused: archive/zip reads a directory that
// has compressed data and refuses to write one. A registry can serve anything,
// so that is a problem to report as any other.
func TestUnpackZip_DirectoryWithData_Refused(t *testing.T) {
	data := packed(t, entry{name: "a"})
	directory := binary.LittleEndian.Uint32(data[len(data)-zipEndSize+16:])
	data[zipLocalSize], data[directory+directoryRecordSize] = '/', '/'
	if files, err := unpackZip(data, 1<<20); !errors.Is(err, errForm) || files != nil {
		t.Errorf("%q, %v", files, err)
	}
}
