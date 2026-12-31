// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

package config_test

import (
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/arcane"
	"github.com/jmrplens/arcane-mcp/v3/internal/config"
	"github.com/jmrplens/arcane-mcp/v3/internal/testutil/tlsfixture"
)

func init() { configKeys = append(configKeys, "ARCANE_CA_CERT") }

// stdioEnv is a valid stdio configuration and more.
func stdioEnv(more ...string) map[string]string {
	env := map[string]string{"ARCANE_URL": "https://arcane.lan", "ARCANE_API_KEY": "arc_0123456789abcdef"}
	for i := 0; i < len(more); i += 2 {
		env[more[i]] = more[i+1]
	}
	return env
}

// reaches reports whether a client with trust gets an answer from an Arcane
// that presents c.
func reaches(t *testing.T, trust arcane.Trust, c *tlsfixture.Cert) bool {
	t.Helper()
	srv := tlsfixture.NewServer(t, c, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "{}") }))
	client, err := arcane.New(arcane.Options{BaseURL: srv.URL, APIKey: "k", Trust: trust})
	if err != nil {
		t.Fatal(err)
	}
	return client.JSON(t.Context(), arcane.Request{Path: "/x"}, nil) == nil
}

// TestLoad_CACert_Sources: the file is read wherever its path comes from,
// with the precedence of every setting, and never from a .env in the
// working directory.
func TestLoad_CACert_Sources(t *testing.T) {
	a, b := tlsfixture.New(t, tlsfixture.Options{}), tlsfixture.New(t, tlsfixture.Options{})
	fileA, fileB := tlsfixture.File(t, a.PEM()), tlsfixture.File(t, b.PEM())
	for _, tc := range []struct {
		name     string
		env      map[string]string
		home     string
		workdir  string
		args     []string
		want     string
		okA, okB bool
	}{
		{name: "unset", env: stdioEnv()},
		{name: "blank", env: stdioEnv("ARCANE_CA_CERT", "  ")},
		{name: "environment", env: stdioEnv("ARCANE_CA_CERT", fileA), want: fileA, okA: true},
		{name: "flag over the environment", env: stdioEnv("ARCANE_CA_CERT", fileA), args: []string{"--ca-cert", fileB}, want: fileB, okB: true},
		{name: "home file", env: stdioEnv(), home: "ARCANE_CA_CERT='" + fileA + "'\n", want: fileA, okA: true},
		{name: "environment over the home file", env: stdioEnv("ARCANE_CA_CERT", fileB), home: "ARCANE_CA_CERT='" + fileA + "'\n", want: fileB, okB: true},
		{name: "working directory's .env", env: stdioEnv(), workdir: "ARCANE_CA_CERT='" + fileA + "'\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			isolate(t, tc.env, tc.home)
			if tc.workdir != "" {
				if err := os.WriteFile(".env", []byte(tc.workdir), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			c, err := config.Load(tc.args)
			if err != nil {
				t.Fatal(err)
			}
			if c.CACert != tc.want || (c.ArcaneRoots == nil) != (tc.want == "") || len(c.Warnings) != 0 {
				t.Errorf("CACert %q, roots %v, warnings %q; want %q and no warning", c.CACert, c.ArcaneRoots != nil, c.Warnings, tc.want)
			}
			if gotA, gotB := reaches(t, c.Trust(), a), reaches(t, c.Trust(), b); gotA != tc.okA || gotB != tc.okB {
				t.Errorf("reaches a %v, b %v; want %v, %v", gotA, gotB, tc.okA, tc.okB)
			}
		})
	}
}

// TestLoad_CACert_Refused: a path that cannot be used stops the server with
// what is wrong, and a value that may hold a secret is not repeated.
func TestLoad_CACert_Refused(t *testing.T) {
	c := tlsfixture.New(t, tlsfixture.Options{})
	missing := filepath.Join(t.TempDir(), "missing.pem")
	empty, keyed := tlsfixture.File(t, nil), tlsfixture.File(t, slices.Concat(c.PEM(), c.KeyPEM(t)))
	for _, tc := range []struct {
		name, value string
		want        []string
		hidden      string
	}{
		{name: "missing", value: missing, want: []string{"ARCANE_CA_CERT: " + missing + " cannot be read: "}},
		{name: "a directory", value: t.TempDir(), want: []string{"ARCANE_CA_CERT: ", " cannot be read: "}},
		{name: "no certificate", value: empty, want: []string{"ARCANE_CA_CERT: " + empty + " cannot be used: it has no certificate"}},
		{name: "a private key", value: keyed, want: []string{"ARCANE_CA_CERT: " + keyed + " cannot be used: it holds a private key"}},
		{name: "the PEM text", value: string(c.KeyPEM(t)), want: []string{"ARCANE_CA_CERT is the path of a PEM file, not the text in it"}, hidden: "PRIVATE KEY-----"},
		{name: "a URL", value: "https://user:s3cret/ca.pem", want: []string{"ARCANE_CA_CERT: the file cannot be read: "}, hidden: "s3cret"},
		{name: "a key", value: "arc_s3cret", want: []string{"ARCANE_CA_CERT: the file cannot be read: "}, hidden: "s3cret"},
		{name: "userinfo", value: "u:s3cret@arcane.lan", want: []string{"ARCANE_CA_CERT: the file cannot be read: "}, hidden: "s3cret"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			isolate(t, stdioEnv("ARCANE_CA_CERT", tc.value, "ARCANE_MCP_TOOL_SURFACE", "nope"), "")
			got, err := config.Load(nil)
			if err == nil || got != nil {
				t.Fatalf("Load = %+v, %v, want a refusal", got, err)
			}
			// With every other problem, as each setting's is.
			for _, want := range append(tc.want, "tool surface") {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("err = %v, want %q", err, want)
				}
			}
			checkNotRepeated(t, err, tc.hidden)
		})
	}
}

// checkNotRepeated fails if err holds the secret of a value, if it has one.
func checkNotRepeated(t *testing.T, err error, secret string) {
	t.Helper()
	if secret != "" && strings.Contains(err.Error(), secret) {
		t.Errorf("the error repeats the value: %v", err)
	}
}

// TestLoad_CACertWithSkipTLSVerify_Refused: the two settings contradict each
// other, whichever way they are given; a switch that is off is no conflict.
func TestLoad_CACertWithSkipTLSVerify_Refused(t *testing.T) {
	file := tlsfixture.File(t, tlsfixture.New(t, tlsfixture.Options{}).PEM())
	const want = "ARCANE_CA_CERT and ARCANE_SKIP_TLS_VERIFY cannot be used together"
	for _, args := range [][]string{{"--skip-tls-verify"}, {"--http", "127.0.0.1:0", "--skip-tls-verify"}} {
		isolate(t, stdioEnv("ARCANE_CA_CERT", file), "")
		if _, err := config.Load(args); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("Load(%q) = %v, want %q", args, err, want)
		}
	}
	isolate(t, stdioEnv("ARCANE_CA_CERT", file, "ARCANE_SKIP_TLS_VERIFY", "false"), "")
	if _, err := config.Load(nil); err != nil {
		t.Errorf("with the switch off: %v", err)
	}
}

// TestLoad_TrustWarnings: a verification that is off and a path that depends
// on the working directory are said at startup, each on its own.
func TestLoad_TrustWarnings(t *testing.T) {
	pem := tlsfixture.New(t, tlsfixture.Options{}).PEM()
	for _, tc := range []struct{ name, key, value, want string }{
		{"skipped", "ARCANE_SKIP_TLS_VERIFY", "true", "ARCANE_SKIP_TLS_VERIFY is on, which is discouraged"},
		{"relative", "ARCANE_CA_CERT", "ca.pem", "ARCANE_CA_CERT is a relative path"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			isolate(t, stdioEnv(tc.key, tc.value), "")
			if err := os.WriteFile("ca.pem", pem, 0o600); err != nil {
				t.Fatal(err)
			}
			c, err := config.Load(nil)
			if err != nil {
				t.Fatal(err)
			}
			if len(c.Warnings) != 1 || !strings.HasPrefix(c.Warnings[0], tc.want) {
				t.Errorf("warnings = %q, want one that starts %q", c.Warnings, tc.want)
			}
			if trust := c.Trust(); trust.SkipVerify != (tc.name == "skipped") || (trust.Roots != nil) != (tc.name == "relative") {
				t.Errorf("trust = %+v", trust)
			}
		})
	}
}

// TestLoad_CACert_EndpointMode: the clients' own Arcane instances are
// checked against the file too.
func TestLoad_CACert_EndpointMode(t *testing.T) {
	c := tlsfixture.New(t, tlsfixture.Options{})
	isolate(t, map[string]string{"ARCANE_MCP_HTTP_ADDR": ":8080", "ARCANE_CA_CERT": tlsfixture.File(t, c.PEM())}, "")
	cfg, err := config.Load(nil)
	if err != nil || !cfg.HTTPEndpoint {
		t.Fatalf("Load = %+v, %v, want endpoint mode", cfg, err)
	}
	policy, err := cfg.NetworkPolicy()
	if err != nil {
		t.Fatal(err)
	}
	if got := policy.Transport().TLSClientConfig; got == nil || got.RootCAs != cfg.ArcaneRoots {
		t.Errorf("the endpoint's TLS configuration is %+v, want the file's certificates", got)
	}
}
