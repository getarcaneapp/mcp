// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"debug/buildinfo"
	"debug/macho"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/testutil/gitfixture"
)

const fixtureGoreleaser = `version: 2
project_name: fix
builds:
  - id: fix
    main: .
    binary: fix
    env: [CGO_ENABLED=0]
    flags: [-trimpath]
    ldflags:
      - -s -w
      - -X main.version={{ .Version }}
      - -X main.commit={{ .ShortCommit }}
      - -X main.date={{ .CommitDate }}
    mod_timestamp: "{{ .CommitTimestamp }}"
    goos: [linux, darwin, windows]
    goarch: [amd64, arm64]
`

const fixtureMain = `package main

import "fmt"

var version, commit, date = "dev", "none", "unknown"

func main() { fmt.Println(version, commit, date) }
`

// fixtureTree is a git repository holding a tiny Go program and a
// .goreleaser.yml shaped like the release's, committed at a fixed date.
func fixtureTree(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not on PATH")
	}
	gitfixture.Isolate(t)
	dir := t.TempDir()
	files := map[string]string{
		"go.mod":          "module example.com/fix\n\ngo 1.24\n",
		"main.go":         fixtureMain,
		".goreleaser.yml": fixtureGoreleaser,
		".gitignore":      "dist/\n",
	}
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	env := append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com", "GIT_COMMITTER_NAME=t",
		"GIT_COMMITTER_EMAIL=t@example.com", "GIT_AUTHOR_DATE=2026-10-01T10:00:00+02:00", "GIT_COMMITTER_DATE=2026-10-01T10:00:00+02:00")
	for _, args := range [][]string{{"init", "-q"}, {"add", "-A"}, {"commit", "-q", "-m", "fixture"}} {
		cmd := exec.CommandContext(t.Context(), "git", append([]string{"-C", dir}, args...)...)
		cmd.Env = env
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	return dir
}

// publishFixture builds the fixture as a release would, with plain go build
// lines written out here (independently of the command's recipe reading),
// assembles the universal binary with its slices in the order given, and
// writes checksums.txt.
func publishFixture(t *testing.T, src string, order []string) string {
	t.Helper()
	short, err := gitOutput(t.Context(), src, "show", "--format=%h", "--quiet", "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	return publishFixtureAs(t, src, order, short)
}

// publishFixtureAs is publishFixture with the abbreviated commit the
// release stamps given.
func publishFixtureAs(t *testing.T, src string, order []string, short string) string {
	t.Helper()
	ldflags := "-s -w -X main.version=1.2.3 -X main.commit=" + short + " -X main.date=2026-10-01T08:00:00Z"
	pub := t.TempDir()
	darwin := map[string][]byte{}
	var sums bytes.Buffer
	for _, goos := range []string{"linux", "darwin", "windows"} {
		for _, goarch := range []string{"amd64", "arm64"} {
			name := "fix-" + goos + "-" + goarch
			if goos == "windows" {
				name += ".exe"
			}
			cmd := exec.CommandContext(t.Context(), "go", "build", "-trimpath", "-ldflags="+ldflags, "-o", filepath.Join(pub, name), ".")
			cmd.Dir = src
			level := map[string]string{"amd64": "GOAMD64=v1", "arm64": "GOARM64=v8.0"}[goarch]
			cmd.Env = append(os.Environ(), "CGO_ENABLED=0", "GOOS="+goos, "GOARCH="+goarch, level, "GOFLAGS=")
			if out, buildErr := cmd.CombinedOutput(); buildErr != nil {
				t.Fatalf("go build %s: %v\n%s", name, buildErr, out)
			}
			data, readErr := os.ReadFile(filepath.Join(pub, name))
			if readErr != nil {
				t.Fatal(readErr)
			}
			if goos == "darwin" {
				darwin[goarch] = data
			}
			sum := sha256.Sum256(data)
			fmt.Fprintf(&sums, "%s  %s\n", hex.EncodeToString(sum[:]), name)
		}
	}
	fat, err := assembleFat(order, darwin)
	if err != nil {
		t.Fatal(err)
	}
	if writeErr := os.WriteFile(filepath.Join(pub, "fix-darwin-universal"), fat, 0o600); writeErr != nil {
		t.Fatal(writeErr)
	}
	sum := sha256.Sum256(fat)
	fmt.Fprintf(&sums, "%s  fix-darwin-universal\n", hex.EncodeToString(sum[:]))
	if writeErr := os.WriteFile(filepath.Join(pub, "checksums.txt"), sums.Bytes(), 0o600); writeErr != nil {
		t.Fatal(writeErr)
	}
	return pub
}

func run(t *testing.T, args ...string) (stdout, stderr string, code int) {
	t.Helper()
	var out, errOut bytes.Buffer
	code = realMain(context.Background(), args, &out, &errOut)
	return out.String(), errOut.String(), code
}

// TestReproduce_FixtureTree rebuilds a fixture release and finds every
// binary, the universal one assembled in the published slice order; then a
// checksum that differs, an untracked file and a tag of another version are
// each reported.
func TestReproduce_FixtureTree(t *testing.T) {
	if testing.Short() {
		t.Skip("cross-compiles a fixture for six targets")
	}
	src := fixtureTree(t)
	pub := publishFixture(t, src, []string{"arm64", "amd64"})

	out, errOut, code := run(t, "-src", src, "-published", pub, "-tag", "v1.2.3")
	if code != 0 || !strings.Contains(out, "all 7 binaries reproduced byte for byte") || strings.Count(out, "  ok    ") != 7 {
		t.Fatalf("exit %d\n%s%s", code, out, errOut)
	}
	// -out keeps the rebuilt binaries.
	kept := t.TempDir()
	if _, e, c := run(t, "-src", src, "-published", pub, "-tag", "v1.2.3", "-out", kept); c != 0 {
		t.Fatalf("with -out: exit %d\n%s", c, e)
	}
	if entries, readErr := os.ReadDir(kept); readErr != nil || len(entries) != 6 {
		t.Errorf("-out holds %d files (%v), want the six rebuilt binaries", len(entries), readErr)
	}

	if o, _, c := run(t, "-src", src, "-published", pub, "-tag", "v1.2.4"); c != 1 || strings.Count(o, "DIFF") != 7 {
		t.Errorf("another version: exit %d\n%s", c, o)
	}

	checkTamperedChecksum(t, src, pub)

	if writeErr := os.WriteFile(filepath.Join(src, "notes.txt"), []byte("x"), 0o600); writeErr != nil {
		t.Fatal(writeErr)
	}
	if _, e, c := run(t, "-src", src, "-published", pub, "-tag", "v1.2.3"); c != 1 || !strings.Contains(e, "vcs.modified=true") {
		t.Errorf("an untracked file: exit %d\n%s", c, e)
	}
}

func TestRealMain_Arguments(t *testing.T) {
	gitfixture.OwnRepository(t)
	for _, args := range [][]string{nil, {"-published", "x"}, {"-published", "x", "-tag", "1.2.3"}, {"-tag", "v1.2.3"}, {"-published", "x", "-tag", "v1.2.3", "extra"}, {"-nope"}} {
		if _, _, code := run(t, args...); code != 2 {
			t.Errorf("%q: exit %d, want 2", args, code)
		}
	}
	if _, _, code := run(t, "-h"); code != 0 {
		t.Errorf("-h: exit %d", code)
	}
	if _, errOut, code := run(t, "-src", t.TempDir(), "-published", t.TempDir(), "-tag", "v1.2.3"); code != 1 || !strings.Contains(errOut, "git status") {
		t.Errorf("a source that is not a git checkout: exit %d\n%s", code, errOut)
	}
}

func TestReadRecipe_RefusesWhatItCannotReproduce(t *testing.T) {
	for _, c := range []struct {
		name, config, want string
	}{
		{"two builds", "builds:\n  - id: a\n  - id: b\n", "declares 2 builds"},
		{"hooks", "builds:\n  - id: a\n    main: .\n    binary: a\n    goos: [linux]\n    goarch: [amd64]\n    hooks: {pre: x}\n", `sets "hooks"`},
		{"overrides", "builds:\n  - id: a\n    main: .\n    binary: a\n    goos: [linux]\n    goarch: [amd64]\n    goamd64: [v3]\n", `sets "goamd64"`},
		{"no targets", "builds:\n  - id: a\n    main: .\n    binary: a\n", "needs main, binary, goos and goarch"},
		{"not YAML", "builds: [", "yaml"},
		{"a build that is no mapping", "builds: [x]", "the build: yaml: "},
		{"a key of another type", "builds:\n  - main: {a: b}\n", "the build: yaml: "},
		{"a key it does not know beside one of another type", "builds:\n  - hooks: {}\n    flags: {a: b}\n", `sets "hooks"`},
	} {
		path := filepath.Join(t.TempDir(), ".goreleaser.yml")
		if err := os.WriteFile(path, []byte(c.config), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, readErr := readRecipe(path); readErr == nil || !strings.Contains(readErr.Error(), c.want) {
			t.Errorf("%s: %v, want %q", c.name, readErr, c.want)
		}
	}
	if _, err := readRecipe(filepath.Join(t.TempDir(), "missing.yml")); err == nil {
		t.Error("a missing configuration was read")
	}
}

func TestRenderLdflags_OnlyTheStampFields(t *testing.T) {
	rc := recipe{Ldflags: []string{"-s -w", "-X a.V={{ .Version }}", "-X a.C={{.ShortCommit}}", "-X a.D={{ .CommitDate }}"}}
	got, err := rc.renderLdflags(stamp{"1.2.3", "abc1234", "2026-10-01T08:00:00Z"})
	if err != nil || got != "-s -w -X a.V=1.2.3 -X a.C=abc1234 -X a.D=2026-10-01T08:00:00Z" {
		t.Errorf("rendered %q, %v", got, err)
	}
	rc.Ldflags = append(rc.Ldflags, "-X a.T={{ .Date }}")
	if _, renderErr := rc.renderLdflags(stamp{}); renderErr == nil || !strings.Contains(renderErr.Error(), ".Date") {
		t.Errorf("an unknown field: %v", renderErr)
	}
}

// The release's own configuration is one this command reproduces, with the
// asset names the binaries archive's name_template writes.
func TestReleaseConfiguration_IsReproducible(t *testing.T) {
	rc, err := readRecipe(filepath.Join("..", "..", ".goreleaser.yml"))
	if err != nil {
		t.Fatal(err)
	}
	if _, renderErr := rc.renderLdflags(stamp{"0.1.0", "abc1234", "2026-11-01T00:00:00Z"}); renderErr != nil {
		t.Fatal(renderErr)
	}
	var names []string
	for _, tg := range rc.targets() {
		names = append(names, tg.asset(rc.Binary))
	}
	want := "arcane-mcp-linux-amd64 arcane-mcp-linux-arm64 arcane-mcp-darwin-amd64 arcane-mcp-darwin-arm64 arcane-mcp-windows-amd64.exe arcane-mcp-windows-arm64.exe"
	if strings.Join(names, " ") != want {
		t.Errorf("asset names %v", names)
	}
	cfg, err := os.ReadFile(filepath.Join("..", "..", ".goreleaser.yml"))
	if err != nil {
		t.Fatal(err)
	}
	// asset() follows this template; a change to it must change asset() too.
	if !strings.Contains(string(cfg), `{{ .Binary }}-{{ .Os }}-{{ if eq .Arch "all" }}universal{{ else }}{{ .Arch }}{{ end }}`) {
		t.Error("the binaries archive's name_template changed: update target.asset and the universal name")
	}
}

func TestFat_OrderAndRefusals(t *testing.T) {
	header := func(words ...uint32) []byte {
		var b []byte
		for _, w := range words {
			b = binary.BigEndian.AppendUint32(b, w)
		}
		return b
	}
	for _, c := range []struct {
		name string
		data []byte
	}{
		{"no slice", header(macho.MagicFat, 0)},
		{"five slices", header(macho.MagicFat, 5)},
		{"truncated", header(macho.MagicFat, 2, uint32(macho.CpuAmd64))},
		{"another cpu", header(macho.MagicFat, 1, uint32(macho.Cpu386), 0, 0, 0, 0)},
	} {
		if _, err := fatOrder(c.data); err == nil {
			t.Errorf("%s: read", c.name)
		}
	}
	if order, err := fatOrder(header(macho.MagicFat, 2, uint32(macho.CpuArm64), 0, 0, 0, 0, uint32(macho.CpuAmd64), 0, 0, 0, 0)); err != nil || strings.Join(order, ",") != "arm64,amd64" {
		t.Errorf("order %v, %v", order, err)
	}
	if _, err := fatOrder([]byte("not a fat binary")); err == nil {
		t.Error("read a fat header from text")
	}
	if _, err := assembleFat([]string{"amd64"}, map[string][]byte{}); err == nil || !strings.Contains(err.Error(), "darwin/amd64") {
		t.Errorf("a missing slice: %v", err)
	}
	if _, err := assembleFat([]string{"amd64"}, map[string][]byte{"amd64": []byte("not mach-o")}); err == nil {
		t.Error("assembled a non-Mach-O slice")
	}
}

// A value that does not fit in a header word is an error, the first one said,
// and no word is written for it.
func TestWords_OnlyWhatFitsIn32Bits(t *testing.T) {
	var ok words
	ok.add(0, 1<<32-1)
	if want := []byte{0, 0, 0, 0, 0xff, 0xff, 0xff, 0xff}; ok.err != nil || !bytes.Equal(ok.out, want) {
		t.Errorf("words %x, %v, want %x", ok.out, ok.err, want)
	}
	for _, c := range []struct {
		values []int64
		says   string
	}{
		{[]int64{1 << 32, 7}, "4294967296 does not fit"},
		{[]int64{-1, 1 << 32, 7}, "-1 does not fit"},
	} {
		var w words
		w.add(c.values...)
		if w.err == nil || !strings.Contains(w.err.Error(), c.says) || !bytes.Equal(w.out, []byte{0, 0, 0, 7}) {
			t.Errorf("add(%v) wrote %x, %v, want only the 7 and %q", c.values, w.out, w.err, c.says)
		}
	}
}

// The programs are looked up on PATH before they are run, and one that is not
// there is reported as the lookup's failure.
func TestPrograms_NotOnPath_LookupFails(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	if _, err := gitOutput(t.Context(), t.TempDir(), "--version"); err == nil || !strings.HasPrefix(err.Error(), "find git: ") {
		t.Errorf("git: %v", err)
	}
	if _, err := (recipe{Binary: "fix"}).build(t.Context(), t.TempDir(), t.TempDir(), target{"linux", "amd64"}, ""); err == nil || !strings.HasPrefix(err.Error(), "find go: ") {
		t.Errorf("go: %v", err)
	}
}

// commitAll commits every change of dir, so the tree is clean again.
func commitAll(t *testing.T, dir string) {
	t.Helper()
	env := append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com")
	for _, args := range [][]string{{"add", "-A"}, {"commit", "-q", "-m", "change"}} {
		cmd := exec.CommandContext(t.Context(), "git", append([]string{"-C", dir}, args...)...)
		cmd.Env = env
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
}

// TestReproduce_FailuresAreReported: each step that cannot go on stops the
// run with a message, not a comparison.
func TestReproduce_FailuresAreReported(t *testing.T) {
	if testing.Short() {
		t.Skip("cross-compiles a fixture")
	}
	src := fixtureTree(t)
	pub := publishFixture(t, src, []string{"amd64", "arm64"})
	edit := func(t *testing.T, name, body string) string {
		t.Helper()
		dir := fixtureTree(t)
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		commitAll(t, dir)
		return dir
	}
	emptyPub := t.TempDir()
	notFat := t.TempDir()
	sumsData, err := os.ReadFile(filepath.Join(pub, "checksums.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if writeErr := os.WriteFile(filepath.Join(notFat, "checksums.txt"), sumsData, 0o600); writeErr != nil {
		t.Fatal(writeErr)
	}
	if writeErr := os.WriteFile(filepath.Join(notFat, "fix-darwin-universal"), []byte("thin"), 0o600); writeErr != nil {
		t.Fatal(writeErr)
	}
	badSums := t.TempDir()
	if writeErr := os.WriteFile(filepath.Join(badSums, "checksums.txt"), []byte("not a line\n"), 0o600); writeErr != nil {
		t.Fatal(writeErr)
	}
	noUniversal := t.TempDir()
	if writeErr := os.WriteFile(filepath.Join(noUniversal, "checksums.txt"), sumsData, 0o600); writeErr != nil {
		t.Fatal(writeErr)
	}
	for _, c := range []struct {
		name, src, pub, want string
	}{
		{"no configuration", edit(t, ".goreleaser.yml", ""), pub, "declares 0 builds"},
		{"unknown template", edit(t, ".goreleaser.yml", strings.Replace(fixtureGoreleaser, "{{ .Version }}", "{{ .Tag }}", 1)), pub, ".Tag"},
		{"a build that fails", edit(t, "main.go", "package main\n\nfunc main() { undefined() }\n"), pub, "go build for linux/amd64"},
		{"no checksums", src, emptyPub, "the published checksums"},
		{"malformed checksums", src, badSums, "not '<sha256>  <asset name>'"},
		{"no universal binary", src, noUniversal, "the published universal binary"},
		{"universal not fat", src, notFat, "not a universal Mach-O binary"},
	} {
		t.Run(c.name, func(t *testing.T) {
			_, errOut, code := run(t, "-src", c.src, "-published", c.pub, "-tag", "v1.2.3", "-out", t.TempDir())
			if code != 1 || !strings.Contains(errOut, c.want) {
				t.Errorf("exit %d, want 1 and %q:\n%s", code, c.want, errOut)
			}
		})
	}
}

func TestSameToolchain(t *testing.T) {
	if testing.Short() {
		t.Skip("builds a fixture")
	}
	src := fixtureTree(t)
	out := filepath.Join(t.TempDir(), "fix")
	cmd := exec.CommandContext(t.Context(), "go", "build", "-o", out, ".")
	cmd.Dir = src
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, b)
	}
	data, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	info, err := buildinfo.Read(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	// The same binary with another Go version recorded, the same length.
	other := []byte(info.GoVersion)
	other[len(other)-1] ^= 1
	patched := bytes.ReplaceAll(data, []byte(info.GoVersion), other)
	dir := t.TempDir()
	for name, b := range map[string][]byte{"same": data, "other": patched, "text": []byte("text")} {
		if writeErr := os.WriteFile(filepath.Join(dir, name), b, 0o600); writeErr != nil {
			t.Fatal(writeErr)
		}
	}
	if e := sameToolchain(data, dir, "same"); e != nil {
		t.Errorf("the same toolchain: %v", e)
	}
	if e := sameToolchain(data, dir, "other"); e == nil || !strings.Contains(e.Error(), "other was built with "+string(other)) {
		t.Errorf("another toolchain: %v", e)
	}
	if e := sameToolchain(data, dir, "missing"); e != nil {
		t.Errorf("a missing published file is left to the comparison: %v", e)
	}
	if e := sameToolchain([]byte("text"), dir, "text"); e != nil {
		t.Errorf("a file that is not a Go binary is left to the comparison: %v", e)
	}
}

func TestReport_AndCompare(t *testing.T) {
	if (report{}).ok() {
		t.Error("a report with no outcome passed")
	}
	o := compare(map[string]string{}, "x", []byte("x"))
	if o.want != "(not in checksums.txt)" {
		t.Errorf("an asset checksums.txt does not name: %+v", o)
	}
	r := report{header: "h", outcomes: []outcome{o}}
	if r.ok() || !strings.Contains(r.String(), "DIFF  x: rebuilt") {
		t.Errorf("report %q", r.String())
	}
}

func TestReadRecipe_MissingFields(t *testing.T) {
	for _, body := range []string{
		"builds:\n  - id: a\n    binary: a\n    goos: [linux]\n    goarch: [amd64]\n",
		"builds:\n  - id: a\n    main: .\n    goos: [linux]\n    goarch: [amd64]\n",
		"builds:\n  - id: a\n    main: .\n    binary: a\n    goarch: [amd64]\n",
		"builds:\n  - id: a\n    main: .\n    binary: a\n    goos: [linux]\n",
		"builds:\n  - id: a\n    main: [not, a, string]\n    binary: a\n    goos: [linux]\n    goarch: [amd64]\n",
	} {
		path := filepath.Join(t.TempDir(), ".goreleaser.yml")
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := readRecipe(path); err == nil {
			t.Errorf("%q was read", body)
		}
	}
	if (recipe{}).goEnv(target{"linux", "riscv64"}) == nil {
		t.Error("no environment for a target without a level")
	}
}

// checkFatHeaderWords holds the words of a universal header of two slices to
// want, all but the two subtypes.
func checkFatHeaderWords(t *testing.T, word func(int) uint32, want []uint32) {
	t.Helper()
	for i, w := range want {
		if i == 3 || i == 8 {
			continue // subtypes: whatever the toolchain writes, checked by the caller
		}
		if word(i) != w {
			t.Errorf("header word %d = %d, want %d", i, word(i), w)
		}
	}
}

// TestAssembleFat_Layout holds the universal binary to the layout GoReleaser
// writes, independently of assembleFat: the header words, each slice at the
// next multiple of 2^14 (a slice whose end falls exactly on one included),
// zeros between. The slices are the fixture's darwin builds, the first padded
// with zeros (still a valid Mach-O header) to end on a 2^14 boundary.
func TestAssembleFat_Layout(t *testing.T) {
	if testing.Short() {
		t.Skip("builds a fixture")
	}
	src := fixtureTree(t)
	thins := map[string][]byte{}
	for _, arch := range []string{"amd64", "arm64"} {
		out := filepath.Join(t.TempDir(), "fix")
		cmd := exec.CommandContext(t.Context(), "go", "build", "-o", out, ".")
		cmd.Dir = src
		cmd.Env = append(os.Environ(), "CGO_ENABLED=0", "GOOS=darwin", "GOARCH="+arch, "GOFLAGS=")
		if b, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v\n%s", err, b)
		}
		data, err := os.ReadFile(out)
		if err != nil {
			t.Fatal(err)
		}
		thins[arch] = data
	}
	// 2^14 + len(arm64) a multiple of 2^14: the next slice starts right there.
	arm := thins["arm64"]
	thins["arm64"] = append(arm, make([]byte, (fatAlignment-len(arm)%fatAlignment)%fatAlignment)...)
	fat, err := assembleFat([]string{"arm64", "amd64"}, thins)
	if err != nil {
		t.Fatal(err)
	}
	word := func(i int) uint32 { return binary.BigEndian.Uint32(fat[4*i:]) }
	first, second := 1<<14, 1<<14+len(thins["arm64"])
	want := []uint32{
		macho.MagicFat, 2,
		uint32(macho.CpuArm64), 0, uint32(first), uint32(len(thins["arm64"])), 14,
		uint32(macho.CpuAmd64), 3, uint32(second), uint32(len(thins["amd64"])), 14,
	}
	checkFatHeaderWords(t, word, want)
	for i, arch := range []string{"arm64", "amd64"} {
		f, parseErr := macho.NewFile(bytes.NewReader(thins[arch]))
		if parseErr != nil {
			t.Fatal(parseErr)
		}
		if word(3+5*i) != f.SubCpu {
			t.Errorf("slice %d subtype %d, the binary says %d", i, word(3+5*i), f.SubCpu)
		}
	}
	if !bytes.Equal(fat[first:first+len(thins["arm64"])], thins["arm64"]) || !bytes.Equal(fat[second:], thins["amd64"]) {
		t.Error("a slice is not where the header says")
	}
	if !bytes.Equal(fat[48:first], make([]byte, first-48)) {
		t.Error("the gap after the header is not zeros")
	}
}

// fatHeader is a universal header that announces n slices and describes cpus,
// with zeros for their other words.
func fatHeader(n uint32, cpus ...macho.Cpu) []byte {
	b := binary.BigEndian.AppendUint32(nil, macho.MagicFat)
	b = binary.BigEndian.AppendUint32(b, n)
	for _, c := range cpus {
		for _, w := range []uint32{uint32(c), 0, 0, 0, 0} {
			b = binary.BigEndian.AppendUint32(b, w)
		}
	}
	return b
}

// checkFatOrderRefuses holds fatOrder to refusing data, which what describes,
// with an error that says want.
func checkFatOrderRefuses(t *testing.T, what string, data []byte, want string) {
	t.Helper()
	if _, err := fatOrder(data); err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("%s: %v", what, err)
	}
}

func TestFatOrder_Bounds(t *testing.T) {
	if order, err := fatOrder(fatHeader(1, macho.CpuAmd64)); err != nil || len(order) != 1 {
		t.Errorf("one slice, exactly as long as its header: %v %v", order, err)
	}
	if order, err := fatOrder(fatHeader(4, macho.CpuAmd64, macho.CpuArm64, macho.CpuAmd64, macho.CpuArm64)); err != nil || len(order) != 4 {
		t.Errorf("four slices: %v %v", order, err)
	}
	// Two slices announced, one and a word written: 32 bytes, short of 48.
	partial := append(fatHeader(2, macho.CpuAmd64), binary.BigEndian.AppendUint32(nil, uint32(macho.CpuArm64))...)
	checkFatOrderRefuses(t, "a header shorter than its slices", partial, "a universal header of 2 slices")
	checkFatOrderRefuses(t, "no slice", fatHeader(0), "a universal header of 0 slices")
	for _, short := range [][]byte{nil, {0xca, 0xfe, 0xba}, {0xca, 0xfe, 0xba, 0xbe}} {
		checkFatOrderRefuses(t, hex.EncodeToString(short), short, "not a universal Mach-O binary")
	}
	if err := sameToolchain([]byte("text"), filepath.Dir(os.Args[0]), filepath.Base(os.Args[0])); err != nil {
		t.Errorf("a rebuilt file that is not a Go binary is left to the comparison: %v", err)
	}
	if _, err := readChecksums(writeTemp(t, strings.Repeat("a", 64)+"  ok\nbad\n")); err == nil || !strings.Contains(err.Error(), "checksums.txt:2:") {
		t.Errorf("the line of a malformed entry: %v", err)
	}
}

func writeTemp(t *testing.T, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "checksums.txt")
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

// checkTamperedChecksum names another digest for one binary: that one, and
// only that one, differs.
func checkTamperedChecksum(t *testing.T, src, pub string) {
	t.Helper()
	sums := filepath.Join(pub, "checksums.txt")
	original, err := os.ReadFile(sums)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(string(original), "\n")
	for i, l := range lines {
		if strings.HasSuffix(l, "  fix-linux-arm64") {
			lines[i] = strings.Repeat("0", 64) + "  fix-linux-arm64"
		}
	}
	if writeErr := os.WriteFile(sums, []byte(strings.Join(lines, "\n")), 0o600); writeErr != nil {
		t.Fatal(writeErr)
	}
	if o, _, c := run(t, "-src", src, "-published", pub, "-tag", "v1.2.3"); c != 1 || !strings.Contains(o, "DIFF  fix-linux-arm64") || strings.Count(o, "DIFF") != 1 {
		t.Errorf("a checksum that differs: exit %d\n%s", c, o)
	}
	if writeErr := os.WriteFile(sums, original, 0o600); writeErr != nil {
		t.Fatal(writeErr)
	}
}

// TestReproduce_AbbreviationFromTheRelease: the clone that built a release
// may have abbreviated the commit to more characters than this clone's %h
// (git adds one at every quadrupling of the object count); the length is
// found from the release. A stamp shorter than git ever writes, or of
// another commit, reproduces nothing.
func TestReproduce_AbbreviationFromTheRelease(t *testing.T) {
	if testing.Short() {
		t.Skip("cross-compiles a fixture for six targets")
	}
	src := fixtureTree(t)
	full, err := gitOutput(t.Context(), src, "rev-parse", "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range []int{9, maxShort} {
		pub := publishFixtureAs(t, src, []string{"amd64", "arm64"}, full[:n])
		out, errOut, code := run(t, "-src", src, "-published", pub, "-tag", "v1.2.3")
		if code != 0 || !strings.Contains(out, "rebuilt v1.2.3 ("+full[:n]+",") || !strings.Contains(out, "all 7 binaries reproduced") {
			t.Errorf("a %d-character stamp: exit %d\n%s%s", n, code, out, errOut)
		}
	}
	for name, stamped := range map[string]string{"six characters": full[:6], "another commit": "deadbeef0"} {
		pub := publishFixtureAs(t, src, []string{"amd64", "arm64"}, stamped)
		out, _, code := run(t, "-src", src, "-published", pub, "-tag", "v1.2.3")
		if code != 1 || !strings.Contains(out, "no abbreviation of "+full+" from 7 to 16 characters reproduces fix-linux-amd64") || strings.Count(out, "DIFF") != 7 {
			t.Errorf("%s: exit %d\n%s", name, code, out)
		}
	}
	if _, _, _, abbrErr := (recipe{}).abbreviate(t.Context(), src, t.TempDir(), target{"linux", "amd64"}, "not-a-commit", &stamp{}, nil); abbrErr == nil {
		t.Error("abbreviated something that is not a commit id")
	}
}

// A configuration that stamps no abbreviated commit is tried once: another
// length cannot change its bytes.
func TestReproduce_NoCommitStamp_TriedOnce(t *testing.T) {
	if testing.Short() {
		t.Skip("cross-compiles a fixture for six targets")
	}
	src := fixtureTree(t)
	pub := publishFixture(t, src, []string{"amd64", "arm64"})
	if err := os.WriteFile(filepath.Join(src, ".goreleaser.yml"), []byte(strings.Replace(fixtureGoreleaser, "      - -X main.commit={{ .ShortCommit }}\n", "", 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	commitAll(t, src)
	out := t.TempDir()
	stdout, errOut, code := run(t, "-src", src, "-published", pub, "-tag", "v1.2.3", "-out", out)
	if code != 1 || !strings.Contains(stdout, "no abbreviation of") {
		t.Errorf("exit %d\n%s%s", code, stdout, errOut)
	}
}

// The lengths tried: git's shortest first, each longer one once, and the
// shortest again to go on with. One is enough when none is stamped.
func TestShortLengths(t *testing.T) {
	if got, want := (recipe{Ldflags: []string{"-s", "-X main.c={{ .ShortCommit }}"}}).shortLengths(), []int{7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 7}; !slices.Equal(got, want) {
		t.Errorf("stamped: %v, want %v", got, want)
	}
	if got := (recipe{Ldflags: []string{"-X main.v={{ .Version }}"}}).shortLengths(); !slices.Equal(got, []int{7}) {
		t.Errorf("not stamped: %v, want only 7", got)
	}
}

// A source directory git does not know has no commit to stamp.
func TestCommitStamp_NotARepository(t *testing.T) {
	_, _, err := commitStamp(t.Context(), t.TempDir(), "v1.2.3")
	if err == nil || !strings.Contains(err.Error(), "git show --quiet") {
		t.Fatalf("commitStamp outside a repository = %v", err)
	}
}

// unstamped is the fixture's configuration for these targets and without
// the abbreviated commit, so that one build of the first target is enough.
func unstamped(t *testing.T, goos, goarch string) string {
	t.Helper()
	config := fixtureGoreleaser
	for old, repl := range map[string]string{
		"      - -X main.commit={{ .ShortCommit }}\n": "",
		"goos: [linux, darwin, windows]":              "goos: " + goos,
		"goarch: [amd64, arm64]":                      "goarch: " + goarch,
	} {
		if !strings.Contains(config, old) {
			t.Fatalf("the fixture configuration has no %q", old)
		}
		config = strings.Replace(config, old, repl, 1)
	}
	return config
}

// write writes files into dir.
func write(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

// oneSum is a checksums.txt that names nothing the fixture builds.
var oneSum = strings.Repeat("0", 64) + "  other\n"

// Past the first target: one that does not build, a universal binary with a
// slice no target gives, and a release of another toolchain each stop the
// run.
func TestReproduce_LaterFailuresAreReported(t *testing.T) {
	if testing.Short() {
		t.Skip("builds a fixture")
	}
	for _, c := range []struct {
		name, goos, goarch, want string
		files                    map[string]string
		published                func(t *testing.T, src, pub string)
	}{
		{
			name: "the second target does not build", goos: "[linux]", goarch: "[amd64, arm64]", want: "go build for linux/arm64: ",
			files: map[string]string{"x_arm64.go": "package main\n\nvar _ = undefined\n"},
		},
		{
			name: "a slice that is not rebuilt", goos: "[linux]", goarch: "[amd64]", want: "a darwin/arm64 slice, which was not rebuilt",
			published: func(t *testing.T, _, pub string) {
				t.Helper()
				write(t, pub, map[string]string{"fix-darwin-universal": string(fatHeader(1, macho.CpuArm64))})
			},
		},
		{
			name: "another toolchain", goos: "[linux]", goarch: "[amd64]", want: "the published fix-linux-amd64 was built with ",
			published: func(t *testing.T, src, pub string) {
				t.Helper()
				data, err := (recipe{Main: ".", Binary: "fix"}).build(t.Context(), src, pub, target{"linux", "amd64"}, "")
				if err != nil {
					t.Fatal(err)
				}
				info, err := buildinfo.Read(bytes.NewReader(data))
				if err != nil {
					t.Fatal(err)
				}
				other := []byte(info.GoVersion)
				other[len(other)-1] ^= 1
				write(t, pub, map[string]string{"fix-linux-amd64": strings.ReplaceAll(string(data), info.GoVersion, string(other))})
			},
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			src, pub := fixtureTree(t), t.TempDir()
			write(t, src, c.files)
			write(t, src, map[string]string{".goreleaser.yml": unstamped(t, c.goos, c.goarch)})
			commitAll(t, src)
			write(t, pub, map[string]string{"checksums.txt": oneSum})
			if c.published != nil {
				c.published(t, src, pub)
			}
			out, errOut, code := run(t, "-src", src, "-published", pub, "-tag", "v1.2.3")
			if code != 1 || !strings.Contains(errOut, c.want) || out != "" {
				t.Errorf("exit %d, want 1 and %q:\n%s%s", code, c.want, out, errOut)
			}
		})
	}
}

// Without -out the binaries go to a temporary directory, and a system
// without one is told so.
func TestReproduce_NoTemporaryDirectory(t *testing.T) {
	src, pub := fixtureTree(t), t.TempDir()
	write(t, pub, map[string]string{"checksums.txt": oneSum})
	missing := filepath.Join(t.TempDir(), "missing")
	for _, name := range []string{"TMPDIR", "TMP", "TEMP"} { // Windows reads the last two
		t.Setenv(name, missing)
	}
	if _, errOut, code := run(t, "-src", src, "-published", pub, "-tag", "v1.2.3"); code != 1 || !strings.HasPrefix(errOut, toolName+": a directory for the rebuilt binaries: ") {
		t.Errorf("exit %d\n%s", code, errOut)
	}
}

// A repository without a commit is clean when it ignores everything it
// holds, and has nothing to stamp.
func TestReproduce_RepositoryWithoutCommits(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not on PATH")
	}
	gitfixture.Isolate(t)
	src, pub := t.TempDir(), t.TempDir()
	if _, err := gitOutput(t.Context(), src, "init", "-q"); err != nil {
		t.Fatal(err)
	}
	write(t, src, map[string]string{".goreleaser.yml": fixtureGoreleaser, ".gitignore": "*\n"})
	write(t, pub, map[string]string{"checksums.txt": oneSum})
	if _, errOut, code := run(t, "-src", src, "-published", pub, "-tag", "v1.2.3"); code != 1 || !strings.HasPrefix(errOut, toolName+": git show --quiet") {
		t.Errorf("exit %d\n%s", code, errOut)
	}
}

// The commit date is stamped in UTC, and a zone no clock has is refused
// rather than stamped.
func TestCommitStamp_CommitDate(t *testing.T) {
	src := fixtureTree(t)
	full, st, err := commitStamp(t.Context(), src, "v1.2.3")
	if want := (stamp{Version: "1.2.3", CommitDate: "2026-10-01T08:00:00Z"}); err != nil || st != want || !fullCommit.MatchString(full) {
		t.Errorf("commitStamp = %q, %+v, %v, want %+v", full, st, err, want)
	}
	tree, err := gitOutput(t.Context(), src, "rev-parse", "HEAD^{tree}")
	if err != nil {
		t.Fatal(err)
	}
	object := filepath.Join(t.TempDir(), "commit")
	who := "t <t@example.com> 1790000000 +9900\n"
	write(t, filepath.Dir(object), map[string]string{"commit": "tree " + tree + "\nauthor " + who + "committer " + who + "\nodd zone\n"})
	id, err := gitOutput(t.Context(), src, "hash-object", "-t", "commit", "-w", "--literally", object)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = gitOutput(t.Context(), src, "update-ref", "HEAD", id); err != nil {
		t.Fatal(err)
	}
	if _, _, err = commitStamp(t.Context(), src, "v1.2.3"); err == nil || !strings.HasPrefix(err.Error(), `commit date "`) || !strings.Contains(err.Error(), "+99:00") {
		t.Errorf("a zone of 99 hours: %v", err)
	}
}

// build says what it cannot do: find where the output goes, or read what the
// go command should have written.
func TestBuild_Failures(t *testing.T) {
	src := fixtureTree(t)
	printed := recipe{Main: ".", Binary: "fix", Flags: []string{"-n"}} // go build prints its commands and builds nothing
	if _, err := printed.build(t.Context(), src, t.TempDir(), target{"linux", "amd64"}, ""); err == nil || !strings.HasPrefix(err.Error(), "the rebuilt fix-linux-amd64: ") {
		t.Errorf("nothing built: %v", err)
	}
	here := t.TempDir()
	t.Chdir(here)
	if err := os.Remove(here); err != nil {
		t.Skipf("this system keeps the working directory: %v", err)
	}
	if _, err := os.Getwd(); err == nil {
		t.Skip("this system still names a directory that is gone")
	}
	if _, err := printed.build(t.Context(), src, "out", target{"linux", "amd64"}, ""); err == nil || !strings.HasPrefix(err.Error(), "the output path: ") {
		t.Errorf("from a directory that is gone: %v", err)
	}
}

// TestMain_PassesTheExitCodeOn reaches main through the exit seam.
func TestMain_PassesTheExitCodeOn(t *testing.T) {
	code, args := -1, os.Args
	osExit = func(c int) { code = c }
	os.Args = []string{"reproduce_release"}
	t.Cleanup(func() { osExit, os.Args = os.Exit, args })
	main()
	if code != 2 {
		t.Errorf("no arguments: exit %d, want 2", code)
	}
}
