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
	"fmt"
	"io"
)

// An unpacker gives the files of an archive by name. It refuses one that
// unpacks to more than limit bytes, and one that has a name twice: installers
// do not agree on which of the two they take.
type unpacker func(data []byte, limit int64) (map[string][]byte, error)

// errTwice is a name that an archive has more than once.
func errTwice(name string) error { return fmt.Errorf("it has %s twice", name) }

// unpackTar is the unpacker of an npm tarball, which has files and may have
// directories. Another kind of entry is refused: npm makes a file of some, and
// one would take the place of a file this read.
func unpackTar(data []byte, limit int64) (map[string][]byte, error) {
	unzipped, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("it is not a gzipped tarball: %w", err)
	}
	files := map[string][]byte{}
	for archive := tar.NewReader(&bounded{from: unzipped, left: limit}); ; {
		header, nextErr := archive.Next()
		if errors.Is(nextErr, io.EOF) {
			return files, nil
		}
		if nextErr != nil {
			return nil, fmt.Errorf("reading the tarball: %w", nextErr)
		}
		if header.Typeflag == tar.TypeDir {
			continue
		}
		if header.Typeflag != tar.TypeReg {
			return nil, fmt.Errorf("%s is neither a file nor a directory", header.Name)
		}
		if _, twice := files[header.Name]; twice {
			return nil, errTwice(header.Name)
		}
		if files[header.Name], err = io.ReadAll(archive); err != nil {
			return nil, fmt.Errorf("reading %s: %w", header.Name, err)
		}
	}
}

// unpackZip is the unpacker of a wheel and of a NuGet package without its
// signature. It refuses one that is not written as a build writes it.
func unpackZip(data []byte, limit int64) (map[string][]byte, error) {
	archive, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, fmt.Errorf("it is not a zip archive: %w", err)
	}
	files := map[string][]byte{}
	all := &bounded{left: limit} // the entries, one after another
	for _, f := range archive.File {
		if _, twice := files[f.Name]; twice {
			return nil, errTwice(f.Name)
		}
		content, openErr := f.Open()
		if openErr != nil {
			return nil, fmt.Errorf("opening %s: %w", f.Name, openErr)
		}
		all.from = content
		files[f.Name], err = io.ReadAll(all)
		_ = content.Close() // it was only read
		if err != nil {
			return nil, fmt.Errorf("reading %s: %w", f.Name, err)
		}
	}
	if formErr := checkForm(data, files); formErr != nil {
		return nil, formErr
	}
	return files, nil
}

// signatureName is the entry nuget.org adds to a package.
const signatureName = ".signature.p7s"

// The records of a zip archive that unsigned reads: how each begins, and its
// size without the name and the other fields of any length.
const (
	directoryRecord     = "PK\x01\x02"
	directoryRecordSize = 46
	endRecord           = "PK\x05\x06"
	endRecordSize       = 22
)

// zipRecord is a record of an archive's directory.
type zipRecord struct {
	name  string
	at    int    // where it is
	size  uint32 // of the record
	entry uint32 // where the entry it is about is
}

// unsigned is a served package as it was before nuget.org signed it. NuGet
// adds the signature as an entry after the last one, and its record to the
// directory, and defines the unsigned package as what is left without both.
// A package without a signature comes back as it is.
func unsigned(data []byte) ([]byte, error) {
	order := binary.LittleEndian
	end := bytes.LastIndex(data, []byte(endRecord))
	if end < 0 || end+endRecordSize > len(data) {
		return nil, errors.New("no end-of-central-directory record")
	}
	if end+endRecordSize+int(order.Uint16(data[end+20:])) != len(data) {
		return nil, errors.New("bytes follow the end-of-central-directory record")
	}
	count, size, start := order.Uint16(data[end+10:]), order.Uint32(data[end+12:]), order.Uint32(data[end+16:])
	records, err := readDirectory(data[:end], start, size, count)
	if err != nil {
		return nil, err
	}
	found, err := findSignature(records)
	if err != nil {
		return nil, err
	}
	if found < 0 {
		return data, nil
	}
	signature := records[found]
	if signature.entry >= start {
		return nil, errors.New(signatureName + " names an entry in the directory")
	}
	out := bytes.Clone(data[:signature.entry])
	out = append(out, data[start:signature.at]...)
	out = append(out, data[signature.at+int(signature.size):end]...)
	tail := bytes.Clone(data[end:]) // the end record, and the archive's comment
	order.PutUint16(tail[8:], order.Uint16(tail[8:])-1)
	order.PutUint16(tail[10:], count-1)
	order.PutUint32(tail[12:], size-signature.size)
	order.PutUint32(tail[16:], signature.entry)
	return append(out, tail...), nil
}

// readDirectory reads the records of the directory, which has to end where
// data does: whatever were between it and the end record would be lost
// without a word.
func readDirectory(data []byte, start, size uint32, count uint16) ([]zipRecord, error) {
	var records []zipRecord
	at := int(start)
	for range count {
		if at+directoryRecordSize > len(data) || !bytes.HasPrefix(data[at:], []byte(directoryRecord)) {
			return nil, fmt.Errorf("no central directory record at offset %d", at)
		}
		rest, order := data[at:], binary.LittleEndian
		name := order.Uint16(rest[28:])
		record := zipRecord{
			name:  string(rest[directoryRecordSize:min(len(rest), directoryRecordSize+int(name))]),
			at:    at,
			size:  directoryRecordSize + uint32(name) + uint32(order.Uint16(rest[30:])) + uint32(order.Uint16(rest[32:])),
			entry: order.Uint32(rest[42:]),
		}
		records = append(records, record)
		at += int(record.size)
	}
	if at != len(data) || at != int(start)+int(size) {
		return nil, errors.New("the central directory is not the size its end record says")
	}
	return records, nil
}

// findSignature is the index of the signature's record, which is about the last
// entry of the archive, or -1 when there is none.
func findSignature(records []zipRecord) (int, error) {
	found := -1
	var last uint32
	for i, record := range records {
		last = max(last, record.entry)
		if record.name != signatureName {
			continue
		}
		if found >= 0 {
			return 0, errors.New("more than one " + signatureName)
		}
		found = i
	}
	if found >= 0 && records[found].entry != last {
		return 0, errors.New(signatureName + " is not the last local entry")
	}
	return found, nil
}
