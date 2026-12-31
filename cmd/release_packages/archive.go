// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

package main

import (
	"archive/zip"
	"bytes"
	"compress/flate"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"io/fs"
)

// entry is one file of a wheel or a NuGet package.
type entry struct {
	name       string
	data       []byte
	executable bool
}

// The mode of the entries. pip and the .NET SDK set the execute bits of the
// binary from it.
const (
	fileMode       fs.FileMode = 0o644
	executableMode fs.FileMode = 0o755
)

// mode is the entry's mode.
func (e entry) mode() fs.FileMode {
	if e.executable {
		return executableMode
	}
	return fileMode
}

// The time of every entry, as MS-DOS writes a date and a time: 1980-01-01
// 00:00:00, the first a zip can hold. The same files give the same archive
// whenever it is built.
const (
	zipDate = 1<<5 | 1
	zipTime = 0
)

// zipVersion is 2.0, the version of the format that has deflate: both the one
// that made an entry and the one it takes to read it.
const zipVersion = 20

// packedEntry is an entry as it goes into an archive.
type packedEntry struct {
	entry             // its data is not used
	compressed []byte // the data, deflated
	crc32      uint32 // of the data
	size       uint64 // of the data
}

// pack compresses an entry.
func pack(e entry) packedEntry {
	return packedEntry{entry: e, compressed: deflate(e.data), crc32: crc32.ChecksumIEEE(e.data), size: uint64(len(e.data))}
}

// deflate compresses data as much as compress/flate can. Writing to a buffer
// does not fail, and the level is one it knows.
func deflate(data []byte) []byte {
	var out bytes.Buffer
	w := must(flate.NewWriter(&out, flate.BestCompression))
	must(w.Write(data))
	must(w, w.Close())
	return out.Bytes()
}

// must is value, from a call that cannot fail with the arguments it has.
func must[T any](value T, err error) T {
	if err != nil {
		panic(err)
	}
	return value
}

// errForm is an archive that writeArchive does not make.
var errForm = errors.New("its bytes are not those a build writes for its entries")

// checkForm wants data to be the archive writeArchive makes of its entries,
// whatever compressed them. contents are the entries, unpacked.
//
// archive/zip reads the directory at the end of an archive and passes over
// what does not agree with it: another name, flag or checksum before the data
// of an entry, or bytes between two parts. An installer that reads the archive
// from its beginning would find another package.
func checkForm(data []byte, contents map[string][]byte) error {
	archive := must(zip.NewReader(bytes.NewReader(data), int64(len(data)))) // contents came from it
	entries := make([]packedEntry, 0, len(archive.File))
	end, all := uint64(0), uint64(len(data))
	for _, f := range archive.File {
		// Without anything in between, the data is after the entry's name. When
		// that is beyond the end, what writeArchive makes is longer than data.
		start := min(end+zipLocalSize+uint64(len(f.Name)), all)
		end = min(start+min(f.CompressedSize64, all), all)
		content := contents[f.Name]
		entries = append(entries, packedEntry{
			name: f.Name, executable: f.Mode() == executableMode,
			compressed: data[start:end], crc32: crc32.ChecksumIEEE(content), size: uint64(len(content)),
		})
	}
	var again bytes.Buffer
	// A directory with data can be read and not written.
	if err := writeArchive(&again, entries); err != nil || !bytes.Equal(again.Bytes(), data) {
		return errForm
	}
	return nil
}

// writeArchive writes the entries to out, in their order.
//
// Each is a regular file with its mode, made on Unix. The size and the CRC are
// in the header before the data and not in a data descriptor after it, there
// is no extra field and no comment. The packages need that: nuget.org adds its
// signature as one more entry, and without it the file is again, byte for
// byte, the one that was attested.
//
// The Python builders wrote the same bytes around the compressed data, which
// is the only part that differs: zlib made theirs.
func writeArchive(out io.Writer, entries []packedEntry) error {
	archive := zip.NewWriter(out)
	for _, e := range entries {
		header := &zip.FileHeader{
			Name:               e.name,
			CreatorVersion:     zipVersion,
			ReaderVersion:      zipVersion,
			Method:             zip.Deflate,
			ModifiedDate:       zipDate, //nolint:staticcheck // Modified writes an extra field
			ModifiedTime:       zipTime, //nolint:staticcheck // Modified writes an extra field
			CRC32:              e.crc32,
			CompressedSize64:   uint64(len(e.compressed)),
			UncompressedSize64: e.size,
		}
		header.SetMode(e.mode())
		w, err := archive.CreateRaw(header)
		if err == nil {
			_, err = w.Write(e.compressed)
		}
		if err != nil {
			return fmt.Errorf("writing %s: %w", e.name, err)
		}
	}
	if err := archive.Close(); err != nil {
		return fmt.Errorf("writing the directory of an archive: %w", err)
	}
	return nil
}
