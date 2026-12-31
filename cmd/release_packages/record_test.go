// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

package main

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// The packages of PyPI and NuGet were built by scripts/build_pypi.py and
// scripts/build_nuget.py up to v3.1.0. testdata/build_packages.json is the
// record of what those scripts do with stand-in binaries, and
// testdata/published_packages.json of the 13 files they built for v3.1.0.
// This file reads both. testdata/README.md says how they were made.

// packagesRecord is testdata/build_packages.json.
type packagesRecord struct {
	RecordedFrom string            `json:"recorded_from"`
	Repository   map[string][]byte `json:"repository"` // the files a build reads from the repository
	Assets       map[string][]byte `json:"assets"`     // the stand-in release assets, without checksums.txt
	Runs         []recordedRun     `json:"runs"`
	// Archives are the entries of each archive the runs left, by the name
	// their file gives them: runs that build the same share one.
	Archives map[string][]recordedEntry `json:"archives"`
	// Texts are the contents of the entries and files that are text, by
	// SHA-256, so that a difference can be shown.
	Texts map[string]string `json:"texts"`
}

// recordedRun is one run of a script in a tree laid out for it.
type recordedRun struct {
	Name    string   `json:"name"`
	Command string   `json:"command"` // build-pypi or build-nuget
	Args    []string `json:"args"`
	Changes []change `json:"changes,omitempty"` // made to the tree before the run
	Exit    int      `json:"exit"`
	Stdout  string   `json:"stdout"`
	Stderr  string   `json:"stderr"` // of a traceback or a usage message, the last line
	// Traceback is set where the script had no message of its own.
	Traceback bool                    `json:"traceback,omitempty"`
	Files     map[string]recordedFile `json:"files"` // what is in out/ afterwards, or out itself
}

// change is one change of the tree a run starts from.
type change struct {
	Path   string `json:"path"`
	Remove bool   `json:"remove,omitempty"`
	Data   []byte `json:"data,omitempty"` // the file's new content
}

// recordedFile is one file a run left. An archive has no size and digest
// here: its compressed bytes are its writer's.
type recordedFile struct {
	Size    int    `json:"size,omitempty"`
	SHA256  string `json:"sha256,omitempty"`
	Archive string `json:"archive,omitempty"` // a key of Archives
}

// recordedEntry is one entry of an archive, with every field of its header
// but the size of its compressed data. The two headers of an entry agree in
// all of them: readEntries checks it.
type recordedEntry struct {
	Name          string `json:"name"`
	Attributes    string `json:"attributes"` // external: the mode is in the high half
	Date          uint16 `json:"date"`       // as MS-DOS writes one
	Time          uint16 `json:"time"`
	Flags         uint16 `json:"flags"`
	Method        uint16 `json:"method"`
	MadeBy        uint16 `json:"made_by"` // the system in the high byte
	VersionNeeded uint16 `json:"version_needed"`
	Extra         string `json:"extra"`
	Comment       string `json:"comment"`
	CRC32         string `json:"crc32"`
	Size          uint64 `json:"size"`
	SHA256        string `json:"sha256"`
}

// publishedRecord is testdata/published_packages.json.
type publishedRecord struct {
	RecordedFrom string          `json:"recorded_from"`
	Version      string          `json:"version"`
	Commit       string          `json:"commit"`
	Files        []publishedFile `json:"files"`
}

// publishedFile is one published file, a NuGet package without the signature
// nuget.org adds to it.
type publishedFile struct {
	Name    string          `json:"name"`
	Size    int             `json:"size"`
	SHA256  string          `json:"sha256"`
	Entries []recordedEntry `json:"entries"`
}

// presentNames writes the project's present names in place of those the
// packages of v3.1.0 have. The record itself keeps the former ones.
var presentNames = strings.NewReplacer(
	"https://github.com/jmrplens/arcane-mcp", "https://github.com/getarcaneapp/mcp",
	"https://docs.jmrp.io/arcane-mcp/", docsURL,
)

// readRecord reads testdata/build_packages.json into record, as the scripts
// would have made it with the names of presentNames.
func readRecord(t *testing.T, record *packagesRecord) {
	t.Helper()
	readTestdata(t, "build_packages.json", record)
	record.rename(presentNames)
}

// rename writes other names in the files the runs read and in the texts they
// left, and gives every size and digest that follows from them.
func (r *packagesRecord) rename(names *strings.Replacer) {
	now := map[string]string{} // each content by the digest the record has for it
	file := func(data []byte) []byte {
		text := names.Replace(string(data))
		now[digestOf(data)] = text
		return []byte(text)
	}
	for path, data := range r.Repository {
		r.Repository[path] = file(data)
	}
	for _, run := range r.Runs {
		for i, c := range run.Changes {
			run.Changes[i].Data = file(c.Data)
		}
	}
	// The RECORD of a wheel lists the digests of its other entries.
	var rows []string
	for _, text := range r.Texts {
		if renamed := names.Replace(text); renamed != text {
			rows = append(rows, wheelRow("", text), wheelRow("", renamed))
		}
	}
	listed := strings.NewReplacer(rows...)
	texts := map[string]string{}
	for digest, text := range r.Texts {
		text = listed.Replace(names.Replace(text))
		texts[digestOf([]byte(text))], now[digest] = text, text
	}
	r.Texts = texts
	for _, entries := range r.Archives {
		for i := range entries {
			if text, isText := now[entries[i].SHA256]; isText {
				entries[i].setContent([]byte(text))
			}
		}
	}
	for _, run := range r.Runs {
		for path, file := range run.Files {
			if text, isText := now[file.SHA256]; isText {
				file.Size, file.SHA256 = len(text), digestOf([]byte(text))
				run.Files[path] = file
			}
		}
	}
}

// setContent gives the entry the fields that follow from its content.
func (e *recordedEntry) setContent(data []byte) {
	e.CRC32, e.Size, e.SHA256 = fmt.Sprintf("0x%08x", crc32.ChecksumIEEE(data)), uint64(len(data)), digestOf(data)
}

// TestReadRecord_FormerNames_Replaced: the record has the former address, what
// the tests read has the present one, and every digest is still its text's.
func TestReadRecord_FormerNames_Replaced(t *testing.T) {
	const former = "https://github.com/jmrplens/arcane-mcp"
	count := func(record *packagesRecord) (texts int) {
		for digest, text := range record.Texts {
			if digestOf([]byte(text)) != digest {
				t.Errorf("the text listed as %s has another digest:\n%.200s", digest, text)
			}
			if strings.Contains(text, former) {
				texts++
			}
		}
		return texts
	}
	var recorded, read packagesRecord
	readTestdata(t, "build_packages.json", &recorded)
	readRecord(t, &read)
	if before, after := count(&recorded), count(&read); before == 0 || after != 0 || len(read.Texts) != len(recorded.Texts) {
		t.Errorf("%d of %d recorded texts have the former address, and %d of %d read", before, len(recorded.Texts), after, len(read.Texts))
	}
}

// readTestdata reads a file of testdata into record, as it is.
func readTestdata(t *testing.T, name string, record any) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(data, record); err != nil {
		t.Fatalf("%s: %v", name, err)
	}
}

// writeTestFile writes data to path and makes the directories it needs.
func writeTestFile(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
}

// digestOf is the SHA-256 of data, computed apart from the code under test.
func digestOf(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// layOut writes the tree a recorded run starts from into root: the
// repository's files, the assets in dist/ with the checksums.txt that lists
// them, and then the run's changes.
func (r *packagesRecord) layOut(t *testing.T, root string, changes []change) {
	t.Helper()
	for path, data := range r.Repository {
		writeTestFile(t, filepath.Join(root, filepath.FromSlash(path)), data)
	}
	for name, data := range r.Assets {
		writeTestFile(t, filepath.Join(root, "dist", name), data)
	}
	writeTestFile(t, filepath.Join(root, "dist", "checksums.txt"), []byte(r.checksums()))
	for _, c := range changes {
		path := filepath.Join(root, filepath.FromSlash(c.Path))
		if !c.Remove {
			writeTestFile(t, path, c.Data)
			continue
		}
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
	}
}

// checksums is the checksums.txt of the stand-in assets.
func (r *packagesRecord) checksums() string {
	var sums strings.Builder
	for _, name := range slices.Sorted(maps.Keys(r.Assets)) {
		fmt.Fprintf(&sums, "%s  %s\n", digestOf(r.Assets[name]), name)
	}
	return sums.String()
}

// outputs reads what a run left at root/out: each file's content by its path
// relative to root, with slashes.
func outputs(t *testing.T, root string) map[string][]byte {
	t.Helper()
	files := map[string][]byte{}
	err := filepath.WalkDir(filepath.Join(root, "out"), func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, path)
		files[filepath.ToSlash(rel)] = data
		return err
	})
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		t.Fatal(err)
	}
	return files
}

// readEntries reads the entries of an archive as the record keeps them, and
// their contents by SHA-256. It refuses an archive with a comment, one whose
// parts do not follow each other without a gap, and an entry whose local
// header does not say what the central directory does.
func readEntries(data []byte) ([]recordedEntry, map[string][]byte, error) {
	archive, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, nil, err
	}
	if archive.Comment != "" {
		return nil, nil, fmt.Errorf("the archive has the comment %q", archive.Comment)
	}
	entries := make([]recordedEntry, 0, len(archive.File))
	contents := map[string][]byte{}
	next := 0
	for _, f := range archive.File {
		if next, err = checkLocalHeader(data, next, f); err != nil {
			return nil, nil, fmt.Errorf("%s: %w", f.Name, err)
		}
		content, readErr := readEntry(f)
		if readErr != nil {
			return nil, nil, fmt.Errorf("%s: %w", f.Name, readErr)
		}
		digest := digestOf(content)
		contents[digest] = content
		entries = append(entries, recordedEntry{
			Name:       f.Name,
			Attributes: fmt.Sprintf("0x%08x", f.ExternalAttrs),
			Date:       f.ModifiedDate, Time: f.ModifiedTime,
			Flags: f.Flags, Method: f.Method, MadeBy: f.CreatorVersion, VersionNeeded: f.ReaderVersion,
			Extra: hex.EncodeToString(f.Extra), Comment: f.Comment,
			CRC32: fmt.Sprintf("0x%08x", f.CRC32), Size: f.UncompressedSize64, SHA256: digest,
		})
	}
	if at := int(binary.LittleEndian.Uint32(data[len(data)-6:])); at != next {
		return nil, nil, fmt.Errorf("the central directory is at %d, the last entry ends at %d", at, next)
	}
	return entries, contents, nil
}

// readEntry reads the content of one entry.
func readEntry(f *zip.File) ([]byte, error) {
	r, err := f.Open()
	if err != nil {
		return nil, err
	}
	content, err := io.ReadAll(r)
	return content, errors.Join(err, r.Close())
}

// checkLocalHeader holds the local header of f, which has to be at offset at,
// to the central directory's, and returns where the entry ends.
func checkLocalHeader(data []byte, at int, f *zip.File) (int, error) {
	local := binary.LittleEndian.AppendUint32(nil, 0x04034b50)
	for _, v := range []uint16{f.ReaderVersion, f.Flags, f.Method, f.ModifiedTime, f.ModifiedDate} {
		local = binary.LittleEndian.AppendUint16(local, v)
	}
	for _, v := range []uint32{f.CRC32, uint32(f.CompressedSize64), uint32(f.UncompressedSize64)} {
		local = binary.LittleEndian.AppendUint32(local, v)
	}
	local = binary.LittleEndian.AppendUint16(local, uint16(len(f.Name)))
	local = append(binary.LittleEndian.AppendUint16(local, uint16(len(f.Extra))), f.Name...)
	local = append(local, f.Extra...)
	if !bytes.HasPrefix(data[at:], local) {
		return 0, fmt.Errorf("the local header at %d does not say what the central directory does", at)
	}
	return at + len(local) + int(f.CompressedSize64), nil
}

// TestReadEntries_WrongArchives_Refused shows that the reader the comparisons
// rely on sees what they are for.
func TestReadEntries_WrongArchives_Refused(t *testing.T) {
	built := func(change func(w *zip.Writer, header *zip.FileHeader)) []byte {
		var out bytes.Buffer
		w := zip.NewWriter(&out)
		header := &zip.FileHeader{Name: "a", Method: zip.Store, CRC32: 0xe8b7be43, CompressedSize64: 1, UncompressedSize64: 1}
		change(w, header)
		entry, err := w.CreateRaw(header)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = entry.Write([]byte("a")); err != nil {
			t.Fatal(err)
		}
		if err = w.Close(); err != nil {
			t.Fatal(err)
		}
		return out.Bytes()
	}
	good := built(func(*zip.Writer, *zip.FileHeader) {})
	if entries, _, err := readEntries(good); err != nil || len(entries) != 1 || entries[0].Name != "a" {
		t.Errorf("a plain archive: %v, %v", entries, err)
	}
	flagged := bytes.Clone(good)
	flagged[6] = 8
	for _, c := range []struct {
		name string
		data []byte
		want string
	}{
		{"not an archive", []byte("x"), "not a valid zip file"},
		{"comment", built(func(w *zip.Writer, _ *zip.FileHeader) { _ = w.SetComment("x") }), "comment"},
		{"local header", flagged, "local header"},
		{"content", built(func(_ *zip.Writer, h *zip.FileHeader) { h.CRC32 = 1 }), "checksum"},
		{"bytes before", append([]byte("x"), good...), "local header"},
	} {
		if _, _, err := readEntries(c.data); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, want an error with %q", c.name, err, c.want)
		}
	}
}

// TestRecords_StandInAndPublished_Agree holds the two records to each other.
// The stand-in builds of 3.1.0 read the repository's files as they were at
// that tag, so all their entries but the binaries, the notices and the RECORD
// that lists them are the published ones: a build equal to the one record is
// equal to the other in everything the tool writes itself.
func TestRecords_StandInAndPublished_Agree(t *testing.T) {
	var record packagesRecord
	readTestdata(t, "build_packages.json", &record)
	var published publishedRecord
	readTestdata(t, "published_packages.json", &published)
	if len(published.Files) != 13 {
		t.Fatalf("%d published files, want six wheels and seven packages", len(published.Files))
	}
	standIns := record.archivesOf("release 3.1.0")
	for _, f := range published.Files {
		got := standIns[f.Name]
		if len(got) != len(f.Entries) {
			t.Errorf("%s: %d entries, published %d", f.Name, len(got), len(f.Entries))
			continue
		}
		for i, want := range f.Entries {
			if !ownContent(want.Name) {
				got[i].CRC32, got[i].Size, got[i].SHA256 = want.CRC32, want.Size, want.SHA256
			}
			if got[i] != want {
				t.Errorf("%s: entry %d is\n %+v, published\n %+v", f.Name, i, got[i], want)
			}
		}
	}
}

// archivesOf gives the entries of the archives that the runs of a name left,
// by file name.
func (r *packagesRecord) archivesOf(name string) map[string][]recordedEntry {
	archives := map[string][]recordedEntry{}
	for _, run := range r.Runs {
		if run.Name != name {
			continue
		}
		for path, f := range run.Files {
			archives[filepath.Base(path)] = slices.Clone(r.Archives[f.Archive])
		}
	}
	return archives
}

// ownContent says whether an entry's content is the same whatever the
// binaries and the notices are.
func ownContent(name string) bool {
	base := name[strings.LastIndex(name, "/")+1:]
	return !slices.Contains([]string{"arcane-mcp", "arcane-mcp.exe", "THIRD_PARTY_NOTICES", "RECORD"}, base)
}
