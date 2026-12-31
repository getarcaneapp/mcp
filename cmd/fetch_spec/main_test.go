// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/testutil/jsontree"
	"github.com/jmrplens/arcane-mcp/v3/internal/testutil/netfixture"
)

// fakeArcane serves /api/openapi.json and /api/version with the given
// bodies; an empty body answers 500.
func fakeArcane(t *testing.T, spec, version string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body string
		switch r.URL.Path {
		case "/api/openapi.json":
			body = spec
		case "/api/version":
			body = version
		}
		if body == "" {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(srv.Close)
	return srv
}

// truncatingArcane promises a longer spec than it sends, so reading the
// body fails after a 200.
func truncatingArcane(t *testing.T) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Length", "4096")
		_, _ = io.WriteString(w, `{"paths":`)
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

func TestRun_VendorsNormalisedSpecAndVersion(t *testing.T) {
	tests := []struct {
		name    string
		version string
		suffix  string
	}{
		{"enveloped version", `{"success":true,"data":{"currentVersion":"v2.16.1"}}`, "/api/"},
		{"bare version", `{"currentVersion":"v2.16.1"}`, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := fakeArcane(t, `{"openapi":"3.1.0","servers":[{"url":"http://x/api"}],"paths":{}}`, tt.version)
			out := t.TempDir()
			var w bytes.Buffer
			if err := run(context.Background(), &w, srv.URL+tt.suffix, out); err != nil {
				t.Fatalf("run: %v", err)
			}
			raw, err := os.ReadFile(filepath.Join(out, "arcane.openapi.json"))
			if err != nil {
				t.Fatal(err)
			}
			var doc map[string]any
			if err = json.Unmarshal(raw, &doc); err != nil {
				t.Fatal(err)
			}
			servers, _ := doc["servers"].([]any)
			if len(servers) != 1 || jsontree.Obj(t, servers[0])["url"] != "/api" {
				t.Fatalf("servers = %v", doc["servers"])
			}
			v, _ := os.ReadFile(filepath.Join(out, "ARCANE_VERSION"))
			if string(v) != "v2.16.1\n" {
				t.Fatalf("ARCANE_VERSION = %q", v)
			}
			if !strings.Contains(w.String(), "vendored Arcane v2.16.1 spec") {
				t.Fatalf("output = %q", w.String())
			}
		})
	}
}

// A run that fails exits 1: here -url, given empty, leaves nothing to ask.
func TestMain_FailedRun_ExitsOne(t *testing.T) {
	code, args := 0, os.Args
	osExit = func(c int) { code = c }
	os.Args = []string{"fetch_spec", "-url", "", "-out", t.TempDir()}
	t.Cleanup(func() { osExit, os.Args = os.Exit, args })
	main()
	if code != 1 {
		t.Errorf("exit %d, want 1", code)
	}
}

// The command line: the exit status and what is said on each stream. The
// address comes from ARCANE_URL when -url does not give one.
func TestRunMain_ExitStatusAndMessages(t *testing.T) {
	good := fakeArcane(t, `{"paths":{"/a<b":{}}}`, `{"currentVersion":"v1.2.3"}`).URL
	for _, tt := range []struct {
		name, env      string
		args           []string
		code           int
		stdout, stderr string
	}{
		{"help", "", []string{"-h"}, 0, "", "Arcane server URL"},
		{"an unknown flag", "", []string{"-nope"}, 2, "", "flag provided but not defined: -nope"},
		{"no address", "", nil, 1, "", "fetch_spec: set ARCANE_URL or -url\n"},
		{"the address of the environment", good, nil, 0, "vendored Arcane v1.2.3 spec (79 bytes)\n", ""},
		{"-url before the environment", "http://bad host", []string{"-url", good}, 0, "vendored Arcane v1.2.3 spec (79 bytes)\n", ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("ARCANE_URL", tt.env)
			out := t.TempDir()
			var stdout, stderr bytes.Buffer
			code := runMain(t.Context(), append([]string{"-out", out}, tt.args...), &stdout, &stderr)
			if code != tt.code || stdout.String() != tt.stdout || !strings.Contains(stderr.String(), tt.stderr) || (tt.stderr == "") != (stderr.Len() == 0) {
				t.Fatalf("exit %d, stdout %q, stderr %q", code, stdout.String(), stderr.String())
			}
			if tt.stdout == "" {
				return
			}
			// One space of indentation, sorted keys, HTML characters escaped.
			want := "{\n \"paths\": {\n  \"/a\\u003cb\": {}\n },\n \"servers\": [\n  {\n   \"url\": \"/api\"\n  }\n ]\n}"
			if got, err := os.ReadFile(filepath.Join(out, "arcane.openapi.json")); err != nil || string(got) != want {
				t.Errorf("vendored %q, %v, want %q", got, err, want)
			}
		})
	}
}

func TestRun_Failures(t *testing.T) {
	good := `{"paths":{}}`
	okVersion := `{"currentVersion":"v1"}`
	dead := netfixture.DeadEndpoint(t)
	tests := []struct {
		name string
		base func(t *testing.T) string
		out  func(t *testing.T) string
		want string
	}{
		{"no URL", func(*testing.T) string { return "" }, nil, "set ARCANE_URL or -url"},
		{"unreachable", func(*testing.T) string { return dead }, nil, "GET " + dead + "/api/openapi.json"},
		{"bad URL", func(*testing.T) string { return "http://bad host" }, nil, "build request"},
		{"spec error status", func(t *testing.T) string { t.Helper(); return fakeArcane(t, "", okVersion).URL }, nil, "500 Internal Server Error"},
		{"spec not JSON", func(t *testing.T) string { t.Helper(); return fakeArcane(t, "<html>", okVersion).URL }, nil, "decode spec"},
		{"spec null", func(t *testing.T) string { t.Helper(); return fakeArcane(t, "null", okVersion).URL }, nil, "decode spec: the document is null"},
		{"version error status", func(t *testing.T) string { t.Helper(); return fakeArcane(t, good, "").URL }, nil, "/api/version: 500"},
		{"version not JSON", func(t *testing.T) string { t.Helper(); return fakeArcane(t, good, "nope").URL }, nil, "decode version"},
		{"version missing", func(t *testing.T) string { t.Helper(); return fakeArcane(t, good, `{"data":{}}`).URL }, nil, "version not found"},
		{"spec cut short", func(t *testing.T) string { t.Helper(); return truncatingArcane(t) }, nil, "read "},
		{
			"unwritable spec", func(t *testing.T) string { t.Helper(); return fakeArcane(t, good, okVersion).URL },
			func(t *testing.T) string { t.Helper(); return filepath.Join(t.TempDir(), "missing-dir") }, "write spec",
		},
		{
			"unwritable version", func(t *testing.T) string { t.Helper(); return fakeArcane(t, good, okVersion).URL },
			func(t *testing.T) string {
				t.Helper()
				dir := t.TempDir()
				if err := os.Mkdir(filepath.Join(dir, "ARCANE_VERSION"), 0o700); err != nil {
					t.Fatal(err)
				}
				return dir
			}, "write version",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out := t.TempDir()
			if tt.out != nil {
				out = tt.out(t)
			}
			err := run(context.Background(), io.Discard, tt.base(t), out)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("err = %v, want containing %q", err, tt.want)
			}
		})
	}
}
