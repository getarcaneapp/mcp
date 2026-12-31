// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"hash/crc32"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// This file holds a build of this command to the record of what the Python
// scripts did: checkRecord for a subcommand, sharedOutcomes for the runs that
// end in another way on purpose in both channels.

// outcome is how a run ends now that did not end so with the script. Such a
// run is refused, and leaves the output directory as it was.
type outcome struct {
	exit   int
	stderr string // without the name of the command, <base> for the directory of the tree
}

// comparison is one subcommand and the differences it may have.
type comparison struct {
	command string // build-pypi or build-nuget
	run     func(ctx context.Context, c *call, args []string) error
	// changed are the runs, by name, that end in another way than the script's.
	changed map[string]outcome
	// adapt changes the recorded texts of an archive, by the entry's name, to
	// what the build writes now. Nil when they have to be the same.
	adapt func(texts map[string]string)
	// skip says which runs are not compared. Nil compares all.
	skip func(run recordedRun) bool
}

// check runs every recorded case of the subcommand and compares the exit
// status, the messages and each file: of an archive, every field of every
// entry.
func (c comparison) check(t *testing.T) {
	t.Helper()
	var record packagesRecord
	readRecord(t, "build_packages.json", &record)
	unused := maps.Clone(c.changed)
	compared := 0
	for _, run := range record.Runs {
		if run.Command != c.command || c.skip != nil && c.skip(run) {
			continue
		}
		compared++
		delete(unused, run.Name)
		t.Run(run.Name, func(t *testing.T) { c.checkRun(t, &record, run) })
	}
	if compared == 0 || len(unused) != 0 {
		t.Errorf("%d runs compared, and no run has the names %q", compared, slices.Sorted(maps.Keys(unused)))
	}
}

// checkRun compares one run.
func (c comparison) checkRun(t *testing.T, record *packagesRecord, run recordedRun) {
	t.Helper()
	base, err := resolve(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(base, "root")
	record.layOut(t, root, run.Changes)
	writeTestFile(t, filepath.Join(root, "go.mod"), []byte(moduleLine+"v3\n"))
	before := outputs(t, root)

	found, err := findPlaces(root, root, root)
	if err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	cl := &call{places: found, stdout: &stdout, stderr: &stderr}
	exit := cl.report(subcommand{name: c.command}, c.run(t.Context(), cl, run.Args))

	want := outcome{exit: run.Exit}
	if _, message, found := strings.Cut(run.Stderr, ": "); found {
		want.stderr = strings.TrimSuffix(message, "\n")
	}
	changed, isChanged := c.changed[run.Name]
	if isChanged {
		want, run.Stdout = changed, ""
	}
	message := strings.TrimSuffix(strings.TrimPrefix(stderr.String(), toolName+" "+c.command+": "), "\n")
	if exit != want.exit || plain(message, base) != plain(want.stderr, base) {
		t.Errorf("exited %d with\n %s\nwant %d with\n %s", exit, message, want.exit, want.stderr)
	}
	if got := plain(stdout.String(), base); got != plain(run.Stdout, base) {
		t.Errorf("printed\n%s\nwant\n%s", got, run.Stdout)
	}
	after := outputs(t, root)
	if want.exit != 0 {
		if !maps.EqualFunc(before, after, bytes.Equal) {
			t.Errorf("a refused run changed the output directory: %q", slices.Sorted(maps.Keys(after)))
		}
		return
	}
	if got, want := slices.Sorted(maps.Keys(after)), slices.Sorted(maps.Keys(run.Files)); !slices.Equal(got, want) {
		t.Fatalf("files %q, want %q", got, want)
	}
	for path, file := range run.Files {
		if file.Archive == "" {
			c.checkText(t, record, path, after[path], file.SHA256)
			continue
		}
		c.checkArchive(t, record, path, after[path], record.Archives[file.Archive])
	}
}

// plain is a message without what is no difference: the directory of the
// tree, the quotes of Python and of Go, and the separators of Windows.
func plain(text, base string) string {
	text = strings.ReplaceAll(text, `\\`, `\`)
	return strings.NewReplacer(base, "<base>", `\`, "/", "'", `"`).Replace(text)
}

// checkText compares a file that is not an archive.
func (c comparison) checkText(t *testing.T, record *packagesRecord, name string, got []byte, digest string) {
	t.Helper()
	if digestOf(got) != digest {
		t.Errorf("%s is\n%s\nwant\n%s", name, got, record.Texts[digest])
	}
}

// checkArchive compares every field of every entry.
func (c comparison) checkArchive(t *testing.T, record *packagesRecord, name string, data []byte, recorded []recordedEntry) {
	t.Helper()
	got, contents, err := readEntries(data)
	if err != nil {
		t.Errorf("%s: %v", name, err)
		return
	}
	want, texts := c.expected(record, recorded)
	if len(got) != len(want) {
		t.Errorf("%s has %d entries, want %d", name, len(got), len(want))
		return
	}
	for i := range want {
		if got[i] == want[i] {
			continue
		}
		t.Errorf("%s: entry %d is\n %+v\nwant\n %+v", name, i, got[i], want[i])
		if text, isText := texts[want[i].Name]; isText {
			t.Errorf("its text is\n%s\nwant\n%s", contents[got[i].SHA256], text)
		}
	}
}

// expected is what the entries of an archive have to be now, and their texts.
func (c comparison) expected(record *packagesRecord, recorded []recordedEntry) (want []recordedEntry, texts map[string]string) {
	texts = map[string]string{}
	for _, e := range recorded {
		if text, isText := record.Texts[e.SHA256]; isText {
			texts[e.Name] = text
		}
	}
	if c.adapt != nil {
		c.adapt(texts)
	}
	want = slices.Clone(recorded)
	for i, e := range want {
		if text, isText := texts[e.Name]; isText {
			data := []byte(text)
			want[i].CRC32, want[i].Size, want[i].SHA256 = fmt.Sprintf("0x%08x", crc32.ChecksumIEEE(data)), uint64(len(data)), digestOf(data)
		}
	}
	return want, texts
}

// sharedOutcomes are the recorded runs that end in another way than with the
// scripts, on purpose, in both channels. readme is the README's path.
//
// checksums.txt is read strictly: a line that is not one of GoReleaser's is a
// refusal, where the scripts passed over it or read it all the same. A file
// that is missing or cannot be read gets a message, where they ended with a
// traceback. A version that is none is a command line it cannot use, and the
// advice about a path outside is one that can be followed.
func sharedOutcomes(readme string) map[string]outcome {
	const (
		sums   = "<base>/root/dist/checksums.txt:"
		arm64  = "25ab24c46e7dc6a5e4361f0da7c86b4cbbcb8875e9c919fa6a294b716ba67d7f" // of the stand-in
		notOne = " is not a SHA-256, two spaces and a file name"

		outside = `"../other" is outside the directories it may use: <base>/root. Copy what it names into one of them`
	)
	outcomes := map[string]outcome{
		"binaries outside":                  {2, outside},
		"output outside":                    {2, outside},
		"no README":                         {1, "<base>/root/" + readme + " not found"},
		"README not UTF-8":                  {1, readme + " is not UTF-8"},
		"no LICENSE":                        {1, "<base>/root/LICENSE not found"},
		"output is a file":                  {1, "<base>/root/out is not a directory"},
		"no --binaries":                     {2, "--binaries and --version are required"},
		"no --version":                      {2, "--binaries and --version are required"},
		"unknown option":                    {2, "flag provided but not defined: -upload"},
		"checksums.txt with other lines":    {1, sums + `1: ""` + notOne},
		"checksums.txt in binary mode":      {1, sums + `5: "` + arm64 + " *arcane-mcp-linux-arm64\"" + notOne},
		"checksums.txt with one space":      {1, sums + `5: "` + arm64 + " arcane-mcp-linux-arm64\"" + notOne},
		"checksums.txt with uppercase":      {1, sums + `5: "` + strings.ToUpper(arm64) + "  arcane-mcp-linux-arm64\"" + notOne},
		"checksums.txt with an asset twice": {1, sums + "6: arcane-mcp-linux-arm64 is listed twice"},
	}
	for _, version := range []string{"1.2", "v1.2.3", "1.2.3-rc.1", "01.2.3", "1.2.3\n", ""} {
		outcomes[fmt.Sprintf("version %q", version)] = outcome{2, fmt.Sprintf("--version must be X.Y.Z, got %q", version)}
	}
	return outcomes
}

// contentOf finds the content of a recorded entry by its digest: a text, a
// file of the repository or a stand-in asset.
func (r *packagesRecord) contentOf(t *testing.T, digest string) []byte {
	t.Helper()
	if text, found := r.Texts[digest]; found {
		return []byte(text)
	}
	for _, files := range []map[string][]byte{r.Assets, r.Repository} {
		for _, data := range files {
			if digestOf(data) == digest {
				return data
			}
		}
	}
	t.Fatalf("no content has the digest %s", digest)
	return nil
}

// recordedBuild is a build made of the steps both channels share. In place of
// the packages it makes the recorded ones again, from their contents, with
// the writer of this command.
func recordedBuild(t *testing.T, record *packagesRecord, command string) func(context.Context, *call, []string) error {
	t.Helper()
	channel, folder := "pypi", "wheels"
	if command == "build-nuget" {
		channel, folder = "nuget", "packages"
	}
	return func(_ context.Context, c *call, args []string) error {
		set := newFlags()
		if channel == "nuget" {
			set.String("commit", "", "")
		}
		b, err := c.newBuild(set, args, "dist/"+channel)
		if err != nil {
			return err
		}
		if _, err = b.readDescription(channel + "/README.md"); err != nil {
			return err
		}
		files, err := b.read()
		if err != nil {
			return err
		}
		dir, err := b.emptyOutput(folder)
		if err != nil {
			return err
		}
		if dir != filepath.Join(b.out, folder) {
			t.Errorf("the packages go to %s", dir)
		}
		verified := fmt.Sprintf(`"verified": %t`, files.verified)
		at := slices.IndexFunc(record.Runs, func(r recordedRun) bool {
			return r.Command == command && slices.Equal(r.Args, args) && r.Exit == 0 &&
				strings.Contains(record.Texts[r.Files["out/"+manifestName].SHA256], verified)
		})
		c.printf("%s", strings.ReplaceAll(record.Runs[at].Stdout, "<base>/root/out", b.out))
		return record.replay(t, b, record.Runs[at].Files)
	}
}

// replay writes the recorded files of a run with the writers of b.
func (r *packagesRecord) replay(t *testing.T, b build, files map[string]recordedFile) error {
	t.Helper()
	for path, file := range files {
		if file.Archive == "" {
			if err := b.writeManifest(json.RawMessage(r.contentOf(t, file.SHA256))); err != nil {
				return err
			}
			continue
		}
		var entries []entry
		for _, e := range r.Archives[file.Archive] {
			entries = append(entries, entry{name: e.Name, data: r.contentOf(t, e.SHA256), executable: strings.HasPrefix(e.Attributes, "0x81ed")})
		}
		if err := writePackage(filepath.Join(filepath.Dir(b.out), filepath.FromSlash(path)), entries); err != nil {
			return err
		}
	}
	return nil
}

// TestSharedSteps_Record_SameAsTheScripts holds the steps both builds share,
// and the writer of the packages, to every recorded run.
func TestSharedSteps_Record_SameAsTheScripts(t *testing.T) {
	var record packagesRecord
	readRecord(t, "build_packages.json", &record)
	for _, c := range []struct{ command, readme string }{{"build-pypi", "pypi/README.md"}, {"build-nuget", "nuget/README.md"}} {
		t.Run(c.command, func(t *testing.T) {
			comparison{
				command: c.command, run: recordedBuild(t, &record, c.command), changed: sharedOutcomes(c.readme),
				// Runs that turn on what one channel alone reads or writes.
				skip: func(run recordedRun) bool { return !isShared(run.Name) },
			}.check(t)
		})
	}
}

// isShared says whether a recorded run turns on the steps both builds share.
func isShared(name string) bool {
	for _, own := range []string{"commit", "no copyright", "copyright", "no icon", "no server.json", "server.json"} {
		if strings.HasPrefix(name, own) {
			return false
		}
	}
	return !slices.Contains([]string{"README with CRLF", "README with CR", "README that ends in the line"}, name)
}

// TestExpected_Adapt_ChangesTheTextAlone: what a build may write in another
// way is named by its text, and the other fields stay those of the record.
func TestExpected_Adapt_ChangesTheTextAlone(t *testing.T) {
	record := &packagesRecord{Texts: map[string]string{digestOf([]byte("old")): "old"}}
	recorded := []recordedEntry{{Name: "a", Date: 33, SHA256: digestOf([]byte("old"))}, {Name: "b", Size: 7, SHA256: "of a binary"}}
	want := []recordedEntry{{Name: "a", Date: 33, CRC32: "0x352441c2", Size: 3, SHA256: digestOf([]byte("abc"))}, recorded[1]}
	got, texts := comparison{adapt: func(texts map[string]string) { texts["a"] = "abc" }}.expected(record, recorded)
	if !slices.Equal(got, want) || !maps.Equal(texts, map[string]string{"a": "abc"}) {
		t.Errorf("%+v with %q, want %+v", got, texts, want)
	}
}
