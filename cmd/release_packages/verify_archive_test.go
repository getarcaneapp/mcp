// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

package main

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"encoding/binary"
	"errors"
	"maps"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// added is an archive with stored entries after its own, whose bytes stay as
// they are, and its comment.
func added(t *testing.T, data []byte, names ...string) []byte {
	t.Helper()
	archive, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	w := zip.NewWriter(&out)
	for _, f := range archive.File {
		if err = w.Copy(f); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range names {
		content, createErr := w.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Store, Extra: []byte("extra"), Comment: "comment"})
		if createErr != nil {
			t.Fatal(createErr)
		}
		if _, err = content.Write([]byte("a signature")); err != nil {
			t.Fatal(err)
		}
	}
	if err = errors.Join(w.SetComment(archive.Comment), w.Close()); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

// signed is a package as nuget.org serves it: with its signature after the
// last entry.
func signed(t *testing.T, data []byte) []byte { t.Helper(); return added(t, data, signatureName) }

func TestUnsigned_Package_AsItWasBefore(t *testing.T) {
	plain := packed(t, entry{name: "a.txt", data: []byte("a")}, entry{name: "tools/b", data: bytes.Repeat([]byte("b"), 5000), executable: true})
	commented := bytes.Clone(plain[:len(plain)-2])
	commented = append(append(commented, 18, 0), "an archive comment"...)
	// The record of a file without a name is as short as one can be.
	unnamed := packed(t, entry{data: []byte("a")})
	for name, data := range map[string][]byte{"plain": plain, "commented": commented, "empty": packed(t), "unnamed": unnamed} {
		served := signed(t, data)
		if bytes.Equal(served, data) || !strings.Contains(string(served), signatureName) {
			t.Fatalf("%s: it was not signed", name)
		}
		if got, err := unsigned(served); err != nil || !bytes.Equal(got, data) {
			t.Errorf("%s: %d bytes and %v, want the %d of before", name, len(got), err, len(data))
		}
		if got, err := unsigned(data); err != nil || !bytes.Equal(got, data) {
			t.Errorf("%s: without a signature: %d bytes and %v", name, len(got), err)
		}
	}
	// The record may be anywhere in the directory.
	served := signed(t, packed(t, entry{name: "a.txt", data: []byte("a")}))
	start := int(binary.LittleEndian.Uint32(served[len(served)-6:]))
	first := bytes.LastIndex(served, []byte(directoryRecord)) // where the signature's record begins
	moved := slices.Concat(served[:start], served[first:len(served)-endRecordSize], served[start:first], served[len(served)-endRecordSize:])
	if got, err := unsigned(moved); err != nil || !bytes.Equal(got, packed(t, entry{name: "a.txt", data: []byte("a")})) {
		t.Errorf("its record first: %v", err)
	}
}

// TestUnsigned_WhatNuGetNeverWrites_Refused has archives whose signature is not
// where NuGet puts it, or that are not whole.
func TestUnsigned_WhatNuGetNeverWrites_Refused(t *testing.T) {
	plain := packed(t, entry{name: "a.txt", data: []byte("a")})
	served := signed(t, plain)
	order := binary.LittleEndian
	start := int(order.Uint32(plain[len(plain)-6:]))
	// edit is a copy of data with a number added to one of its end record.
	edit := func(data []byte, offset int, add uint32) []byte {
		data = bytes.Clone(data)
		at := data[len(data)-endRecordSize+offset:]
		order.PutUint32(at, order.Uint32(at)+add)
		return data
	}
	broken := bytes.Clone(plain)
	copy(broken[start:], "XXXX")
	long := bytes.Clone(plain)
	order.PutUint16(long[start+28:], 60000) // the length of the name
	inDirectory := bytes.Clone(served)
	order.PutUint32(inDirectory[bytes.LastIndex(served, []byte(directoryRecord))+42:], order.Uint32(served[len(served)-6:]))
	short := slices.Concat(plain[:start+40], plain[len(plain)-endRecordSize:])
	gap := slices.Concat(plain[:len(plain)-endRecordSize], []byte("hidden"), plain[len(plain)-endRecordSize:])
	for _, c := range []struct {
		name string
		data []byte
		want string
	}{
		{"not a package", []byte("PK"), "no end-of-central-directory record"},
		{"cut", plain[:len(plain)-1], "no end-of-central-directory record"},
		{"longer", append(bytes.Clone(plain), 'x'), "bytes follow the end-of-central-directory record"},
		{"another record", broken, "no central directory record at offset " + strconv.Itoa(start)},
		{"a record cut short", short, "no central directory record at offset " + strconv.Itoa(start)},
		{"a record less", edit(plain, 10, 1), "no central directory record at offset "},
		{"a record more", edit(served, 10, 0xffffffff), "the central directory is not the size its end record says"},
		{"a longer name", long, "the central directory is not the size its end record says"},
		{"a larger directory", edit(served, 12, 1), "the central directory is not the size its end record says"},
		{"bytes after the directory", gap, "the central directory is not the size its end record says"},
		{"a directory further on", edit(plain, 16, 1), "no central directory record at offset "},
		{"a directory past the end", edit(plain, 16, 1<<20), "no central directory record at offset "},
		{"not the last", added(t, plain, signatureName, "b.txt"), ".signature.p7s is not the last local entry"},
		{"two", added(t, plain, signatureName, signatureName), "more than one .signature.p7s"},
		{"two and nothing else", added(t, packed(t), signatureName, signatureName), "more than one .signature.p7s"},
		{"the first and not the last", added(t, packed(t), signatureName, "b.txt"), ".signature.p7s is not the last local entry"},
		{"an entry in the directory", inDirectory, ".signature.p7s names an entry in the directory"},
	} {
		if got, err := unsigned(c.data); err == nil || !strings.HasPrefix(err.Error(), c.want) || got != nil {
			t.Errorf("%s: %d bytes and %v, want %s", c.name, len(got), err, c.want)
		}
	}
}

func TestUnpack_Archives_TheirFiles(t *testing.T) {
	want := map[string][]byte{"package/a": []byte("aa"), "package/lib/b": []byte("bbb")}
	same := func(name string, got map[string][]byte, err error) {
		t.Helper()
		if err != nil || !maps.EqualFunc(got, want, bytes.Equal) {
			t.Errorf("%s: %q, %v", name, got, err)
		}
	}
	// A tarball holds its headers and its padding to the limit too.
	packedTar := tarball(t, map[string][]byte{"a": []byte("aa"), "lib/b": []byte("bbb")})
	got, err := unpackTar(packedTar, 1<<20)
	same("tarball", got, err)
	packedZip := packed(t, entry{name: "package/a", data: []byte("aa")}, entry{name: "package/lib/b", data: []byte("bbb")})
	got, err = unpackZip(packedZip, 5)
	same("zip", got, err)
	if _, err = unpackZip(packedZip, 4); !errors.Is(err, errTooLarge) {
		t.Errorf("a zip over the limit: %v", err)
	}
	if _, err = unpackTar(packedTar, 1000); !errors.Is(err, errTooLarge) {
		t.Errorf("a tarball over the limit: %v", err)
	}
	// The limit is reached inside a file.
	if _, err = unpackTar(tarball(t, map[string][]byte{"a": bytes.Repeat([]byte("a"), 1<<16)}), 1<<15); !errors.Is(err, errTooLarge) || !strings.HasPrefix(err.Error(), "reading package/a: ") {
		t.Errorf("a file over the limit: %v", err)
	}
}

// tarOf is a gzipped tarball of entries without content.
func tarOf(t *testing.T, headers ...*tar.Header) []byte {
	t.Helper()
	var out bytes.Buffer
	zippedTar := gzip.NewWriter(&out)
	archive := tar.NewWriter(zippedTar)
	for _, header := range headers {
		if err := archive.WriteHeader(header); err != nil {
			t.Fatal(err)
		}
	}
	if err := errors.Join(archive.Close(), zippedTar.Close()); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func TestUnpack_Broken_Refused(t *testing.T) {
	a := &tar.Header{Name: "package/a"}
	contiguous := &tar.Header{Name: "package/a", Typeflag: tar.TypeCont}
	link := &tar.Header{Name: "package/b", Typeflag: tar.TypeSymlink, Linkname: "a"}
	var notTar bytes.Buffer
	zippedText := gzip.NewWriter(&notTar)
	_, writeErr := zippedText.Write(bytes.Repeat([]byte("x"), 2000))
	if err := errors.Join(writeErr, zippedText.Close()); err != nil {
		t.Fatal(err)
	}
	plain := packed(t, entry{name: "a", data: []byte("aaaa")})
	directory := bytes.LastIndex(plain, []byte(directoryRecord))
	sum, method := bytes.Clone(plain), bytes.Clone(plain)
	sum[directory+16]++
	method[directory+10] = 99
	for _, c := range []struct {
		name   string
		unpack unpacker
		data   []byte
		want   string
	}{
		{"not gzip", unpackTar, []byte("x"), "it is not a gzipped tarball: "},
		{"not a tarball", unpackTar, notTar.Bytes(), "reading the tarball: "},
		{"a tarball with a name twice", unpackTar, tarOf(t, a, a), "it has package/a twice"},
		// npm unpacks a contiguous file as any other.
		{"a tarball with a contiguous file", unpackTar, tarOf(t, a, contiguous), "package/a is neither a file nor a directory"},
		{"a tarball with a link", unpackTar, tarOf(t, a, link), "package/b is neither a file nor a directory"},
		{"not a zip", unpackZip, []byte("x"), "it is not a zip archive: "},
		{"a zip with a name twice", unpackZip, added(t, plain, "a"), "it has a twice"},
		{"another checksum", unpackZip, sum, "reading a: zip: checksum error"},
		{"another method", unpackZip, method, "opening a: zip: unsupported compression algorithm"},
	} {
		if files, err := c.unpack(c.data, 1<<20); err == nil || !strings.HasPrefix(err.Error(), c.want) || files != nil {
			t.Errorf("%s: %q and %v, want %s", c.name, files, err, c.want)
		}
	}
}
