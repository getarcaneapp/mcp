// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

package release

import (
	"fmt"
	"go/scanner"
	"go/token"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// SonarCloud reads two comments as "report nothing on this line", whatever
// the rule: //NOSONAR, and golangci-lint's //nolint when it names gosec, names
// all or names no linter (CommentAnalysisUtils in SonarSource/sonar-go). Such
// a comment, written for one gosec rule, would therefore hide every Sonar
// finding of its line too. gosec's own comments, #nosec and //gosec:disable,
// hide nothing from SonarCloud, but they are the same exception out of sight
// of .golangci.yml. So the code is corrected, and an exception that has to
// stay is an entry of that file, with its path, its rule, the line it is for
// and its reason.

// linterComment matches golangci-lint's comment as SonarCloud does, without
// the comment marks. Its group is the list of linters, empty when it names
// none.
var linterComment = regexp.MustCompile(`^nolint(?::([a-z0-9_,-]+))?(?:\s.*)?$`)

// gosecComment matches gosec's own comments, without the comment marks: its
// tag at the start of any line, and its directive.
var gosecComment = regexp.MustCompile(`(?m)^\s*#nosec|^gosec:disable`)

// silences reports whether gosec or SonarCloud drops the findings of the line
// the comment is on.
func silences(comment string) bool {
	text := strings.TrimSpace(strings.TrimSuffix(comment[2:], "*/"))
	if strings.HasPrefix(strings.ToUpper(text), "NOSONAR") || gosecComment.MatchString(text) {
		return true
	}
	m := linterComment.FindStringSubmatch(text)
	if m == nil {
		return false
	}
	linters := strings.Split(m[1], ",")
	return m[1] == "" || slices.Contains(linters, "gosec") || slices.Contains(linters, "all")
}

// silencingComments lists the comments of a Go source that silence gosec or
// SonarCloud, as "line: comment".
func silencingComments(src []byte) []string {
	files := token.NewFileSet()
	file := files.AddFile("", files.Base(), len(src))
	var s scanner.Scanner
	s.Init(file, src, nil, scanner.ScanComments)
	var found []string
	for {
		pos, tok, text := s.Scan()
		if tok == token.EOF {
			return found
		}
		if tok == token.COMMENT && silences(text) {
			found = append(found, fmt.Sprintf("%d: %s", file.Line(pos), text))
		}
	}
}

func TestSilencingComments(t *testing.T) {
	for _, silent := range []string{
		"//nolint", "//nolint // why", "//nolint:gosec // G101: why", "//nolint:gosec,noctx // why",
		"//nolint:noctx,gosec", "//nolint:all", "// nolint:gosec", "/* nolint:gosec */", "//NOSONAR", "// nosonar why",
		"// #nosec", "//#nosec G304 -- why", "/* #nosec G101 */", "/* why\n #nosec */", "//gosec:disable G304 -- why",
	} {
		if got := silencingComments([]byte("package p\n\nvar x = 1 " + silent + "\n")); len(got) != 1 || got[0] != "3: "+silent {
			t.Errorf("%s: %q", silent, got)
		}
	}
	for _, src := range []string{
		"//nolint:noctx // why", "//nolint:errcheck,gosecond // why", "//nolintlint", "// about //nolint:gosec", "// see NOSONAR",
		"// about #nosec", "// see //gosec:disable",
		"const s = \"//nolint:gosec\"", "const s = `\n//NOSONAR\n// #nosec\n`",
	} {
		if got := silencingComments([]byte("package p\n\n" + src + "\n")); len(got) != 0 {
			t.Errorf("%s: %q", src, got)
		}
	}
}

func TestGoFiles_NoCommentSilencesGosecOrSonar(t *testing.T) {
	read := 0
	for _, path := range trackedFiles(t) {
		if !strings.HasSuffix(path, ".go") {
			continue
		}
		read++
		if found := silencingComments(trackedText(t, path)); len(found) > 0 {
			t.Errorf("%s: a comment that silences gosec, or every SonarCloud rule on its line: correct the code, or add an entry with its reason to .golangci.yml:\n  %s", path, strings.Join(found, "\n  "))
		}
	}
	if read == 0 {
		t.Fatal("no Go file was read")
	}
}
