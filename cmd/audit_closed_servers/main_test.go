// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCheck(t *testing.T) {
	tests := []struct {
		name string
		body string
		want []string // substrings, one per expected finding, in order
	}{
		{
			name: "URL after Close",
			body: `srv := httptest.NewServer(nil)
	srv.Close()
	_ = srv.URL`,
			want: []string{"x.go:6: srv.URL used after srv.Close() on line 5"},
		},
		{
			name: "URL copied before Close and used after",
			body: `srv := httptest.NewTLSServer(nil)
	u := srv.URL
	cfg := strings.TrimSpace(u)
	srv.Close()
	_ = cfg`,
			want: []string{"cfg (from srv.URL) used after srv.Close()"},
		},
		{
			name: "deferred Close is fine",
			body: `srv := httptest.NewServer(nil)
	defer srv.Close()
	_ = srv.URL`,
		},
		{
			name: "Close in a cleanup closure is fine",
			body: `srv := httptest.NewUnstartedServer(nil)
	t.Cleanup(func() { srv.Close() })
	_ = srv.URL`,
		},
		{
			name: "URL used only before Close",
			body: `srv := httptest.NewServer(nil)
	_ = srv.URL
	srv.Close()`,
		},
		{
			name: "a helper-built value with a URL counts",
			body: `f := newFake(t)
	_ = f.srv.URL
	f.srv.Close()
	_ = f.srv.URL`,
			want: []string{"f.srv.URL used after f.srv.Close()"},
		},
		{
			name: "a closed value without a URL is not a server",
			body: `r := open()
	r.Close()
	_ = r.Name`,
		},
		{
			name: "what a function built from the URL returns is not the URL",
			body: `srv := httptest.NewServer(nil)
	verify := checker(srv.URL)
	err := verify()
	srv.Close()
	_ = err`,
		},
		{
			name: "a value computed from the URL by a plain call is taken for the URL",
			body: `srv := httptest.NewServer(nil)
	cfg := config(srv.URL)
	srv.Close()
	_ = cfg`,
			want: []string{"cfg (from srv.URL)"},
		},
		{
			name: "a derived function given a variable built from the URL returns the URL",
			body: `srv := httptest.NewServer(nil)
	join := joiner(srv.URL)
	base := srv.URL + "/api"
	got := join(base)
	srv.Close()
	_ = got`,
			want: []string{"got (from srv.URL)"},
		},
		{
			name: "a derived function given the URL itself returns the URL",
			body: `srv := httptest.NewServer(nil)
	join := joiner(srv.URL)
	got := join(srv.URL)
	srv.Close()
	_ = got`,
			want: []string{"got (from srv.URL)"},
		},
		{
			name: "a derived function given only other values does not return the URL",
			body: `srv := httptest.NewServer(nil)
	join := joiner(srv.URL)
	got := join("/api", other.URL)
	srv.Close()
	_ = got`,
		},
		{
			name: "a URL beside a derived function's answer is still the URL",
			body: `srv := httptest.NewServer(nil)
	join := joiner(srv.URL)
	got := srv.URL + join("/api")
	srv.Close()
	_ = got`,
			want: []string{"got (from srv.URL)"},
		},
		{
			name: "only the first Close of a server counts",
			body: `srv := httptest.NewServer(nil)
	srv.Close()
	srv.Close()
	_ = srv.URL`,
			want: []string{"x.go:7: srv.URL used after srv.Close() on line 5"},
		},
		{
			name: "closing a server started from its own URL is no use of it",
			body: `srv := httptest.NewServer(nil)
	srv = restart(srv.URL)
	srv.Close()`,
		},
		{
			name: "findings of two servers come in source order",
			body: `a := httptest.NewServer(nil)
	b := httptest.NewServer(nil)
	b.Close()
	a.Close()
	_ = b.URL
	_ = a.URL`,
			want: []string{"x.go:8: b.URL used after b.Close() on line 6", "x.go:9: a.URL used after a.Close() on line 7"},
		},
		{
			// One use at one position, a finding per server: their order is
			// the names', not a map's.
			name: "a value built from several servers names each, in the names' order",
			body: `all := a.URL + b.URL + c.URL + d.URL + e.URL
	e.Close()
	c.Close()
	a.Close()
	d.Close()
	b.Close()
	_ = all`,
			want: []string{
				"all (from a.URL) used after a.Close() on line 7", "all (from b.URL) used after b.Close() on line 9",
				"all (from c.URL) used after c.Close() on line 6", "all (from d.URL) used after d.Close() on line 8",
				"all (from e.URL) used after e.Close() on line 5",
			},
		},
		{
			name: "another server's URL is not the closed one's",
			body: `srv := httptest.NewServer(nil)
	other := httptest.NewServer(nil)
	srv.Close()
	_ = other.URL`,
		},
		{
			name: "a closed helper-built value is judged by its own URL only",
			body: `f := newFake(t)
	f.srv.Close()
	_ = g.srv.URL`,
		},
		{
			name: "every name a multi-value assignment from the URL binds is derived",
			body: `srv := httptest.NewServer(nil)
	u, err := url.Parse(srv.URL)
	srv.Close()
	_, _ = u, err`,
			want: []string{"u (from srv.URL)", "err (from srv.URL)"},
		},
		{
			name: "a URL stored in a field is not followed",
			body: `srv := httptest.NewServer(nil)
	f.base = srv.URL
	var spare, other string
	srv.Close()
	_, _, _ = f.base, spare, other`,
		},
		{
			name: "a value built from the URL and other values is the URL",
			body: `srv := httptest.NewServer(nil)
	base := srv.URL
	a := join(srv.URL, other.URL)
	b := join(srv.URL, base)
	srv.Close()
	_, _ = a, b`,
			want: []string{"a (from srv.URL)", "b (from srv.URL)"},
		},
		{
			name: "a Close in a goroutine is not the function's own",
			body: `srv := httptest.NewServer(nil)
	go srv.Close()
	_ = srv.URL`,
		},
		{
			name: "statements that are not a server's Close",
			body: `srv := httptest.NewServer(nil)
	rec := httptest.NewRecorder()
	fake := t.fakes.NewServer(nil)
	alias := srv
	<-done
	cleanup()
	srv.Start()
	srv.Close(now)
	newServer().Close()
	servers[0].Close()
	servers[0].srv.Close()
	_, _, _ = rec, alias, fake
	_ = srv.URL`,
		},
		{
			name: "var declarations count too",
			body: `var srv = httptest.NewServer(nil)
	var u = srv.URL
	srv.Close()
	_ = u`,
			want: []string{"u (from srv.URL)"},
		},
		{
			name: "one finding per line",
			body: `srv := httptest.NewServer(nil)
	srv.Close()
	_, _ = srv.URL, srv.URL`,
			want: []string{"srv.URL used after"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			src := "package x\n\nfunc f(t T) {\n\t" + tt.body + "\n}\n"
			got, err := check("x.go", []byte(src))
			if err != nil {
				t.Fatal(err)
			}
			if len(got) != len(tt.want) {
				t.Fatalf("findings = %q, want %d", got, len(tt.want))
			}
			for i, w := range tt.want {
				if !strings.Contains(got[i], w) {
					t.Errorf("finding %d = %q, want it to contain %q", i, got[i], w)
				}
			}
		})
	}
}

func TestCheck_ParseError(t *testing.T) {
	if _, err := check("bad.go", []byte("package")); err == nil {
		t.Fatal("no error for a file that does not parse")
	}
}

func TestRun(t *testing.T) {
	write := func(t *testing.T, root, rel, src string) {
		t.Helper()
		p := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(src), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	bad := "package x\n\nfunc f() {\n\tsrv := httptest.NewServer(nil)\n\tsrv.Close()\n\t_ = srv.URL\n}\n"

	t.Run("clean", func(t *testing.T) {
		root := t.TempDir()
		write(t, root, "a/ok.go", "package a\n")
		// Skipped directories are not read, even with a finding in them.
		write(t, root, "testdata/bad.go", bad)
		write(t, root, "a/notes.txt", "not go")
		var out, errOut bytes.Buffer
		if code := run(root, &out, &errOut); code != 0 {
			t.Fatalf("code %d, stderr %q", code, errOut.String())
		}
		if !strings.Contains(out.String(), ": 1 Go files") {
			t.Fatalf("stdout %q", out.String())
		}
	})
	t.Run("finding", func(t *testing.T) {
		root := t.TempDir()
		write(t, root, "a/bad_test.go", bad)
		var out, errOut bytes.Buffer
		if code := run(root, &out, &errOut); code != 1 {
			t.Fatalf("code %d", code)
		}
		if !strings.Contains(errOut.String(), "a/bad_test.go:6: srv.URL used after srv.Close() on line 5") || !strings.Contains(errOut.String(), "1 use(s)") {
			t.Fatalf("stderr %q", errOut.String())
		}
	})
	t.Run("parse error", func(t *testing.T) {
		root := t.TempDir()
		write(t, root, "a/broken.go", "package")
		var out, errOut bytes.Buffer
		if code := run(root, &out, &errOut); code != 1 || !strings.Contains(errOut.String(), "audit_closed_servers:") {
			t.Fatalf("code %d, stderr %q", code, errOut.String())
		}
	})
	t.Run("missing root", func(t *testing.T) {
		var out, errOut bytes.Buffer
		if code := run(filepath.Join(t.TempDir(), "nope"), &out, &errOut); code != 1 {
			t.Fatalf("code %d", code)
		}
	})
}

// A Go file that cannot be read stops the audit and is named: what it holds
// is not known to be clean.
func TestRun_UnreadableFile_ExitsOne(t *testing.T) {
	root := t.TempDir()
	if err := os.Symlink("missing.go", filepath.Join(root, "dangling.go")); err != nil {
		t.Skipf("no symbolic links here: %v", err)
	}
	var out, errOut bytes.Buffer
	if code := run(root, &out, &errOut); code != 1 || out.Len() != 0 {
		t.Fatalf("code %d, stdout %q", code, out.String())
	}
	if got := errOut.String(); !strings.HasPrefix(got, "audit_closed_servers: walk ") || !strings.Contains(got, ": read "+filepath.Join(root, "dangling.go")+": ") {
		t.Errorf("stderr %q", got)
	}
}

func TestRunMain_Arguments(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "a.go"), []byte("package a\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		name                   string
		args                   []string
		code                   int
		wantStdout, wantStderr string
	}{
		{"a tree", []string{"-root", root}, 0, "audit_closed_servers: 1 Go files, no closed httptest server's URL in use\n", ""},
		{"help", []string{"-h"}, 0, "", "Usage of audit_closed_servers:"},
		{"an unknown flag", []string{"-nope"}, 2, "", "flag provided but not defined: -nope"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var out, errOut bytes.Buffer
			code := runMain(tt.args, &out, &errOut)
			if code != tt.code || out.String() != tt.wantStdout || !strings.HasPrefix(errOut.String(), tt.wantStderr) {
				t.Errorf("code %d, stdout %q, stderr %q, want %d, %q and %q", code, out.String(), errOut.String(), tt.code, tt.wantStdout, tt.wantStderr)
			}
		})
	}
}

// main hands the process arguments after its own name to runMain, and its
// status to the exit seam.
func TestMain_UnknownFlag_ExitsTwo(t *testing.T) {
	args, exit := os.Args, osExit
	t.Cleanup(func() { os.Args, osExit = args, exit })
	got := -1
	os.Args = []string{"audit_closed_servers", "-nope"}
	osExit = func(code int) { got = code }
	main()
	if got != 2 {
		t.Errorf("exit %d, want 2", got)
	}
}
