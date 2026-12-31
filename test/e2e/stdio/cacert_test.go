// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

//go:build stdioe2e

package stdioe2e

import (
	"strings"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/testutil/tlsfixture"
	"github.com/jmrplens/arcane-mcp/v3/test/e2e/harness"
)

// overTLS is the configuration of a server whose Arcane is f served over
// TLS with cert, plus one variable.
func overTLS(t *testing.T, f *harness.FakeArcane, cert *tlsfixture.Cert, key, value string) harness.ServerConfig {
	t.Helper()
	return harness.ServerConfig{
		ArcaneURL: tlsfixture.NewServer(t, cert, f.Config.Handler).URL,
		APIKey:    testKey, Extra: map[string]string{key: value},
	}
}

// TestCACert_PrivateCA: with the CA of Arcane's certificate in
// ARCANE_CA_CERT a call reaches Arcane, with a key and with a login, and
// without it the call fails and names the setting.
func TestCACert_PrivateCA(t *testing.T) {
	ca := tlsfixture.New(t, tlsfixture.Options{CA: true})
	cert := tlsfixture.New(t, tlsfixture.Options{Issuer: ca})
	file := tlsfixture.File(t, ca.PEM())

	f := fake(t)
	withKey := overTLS(t, f, cert, "ARCANE_CA_CERT", file)
	withLogin := withKey
	withLogin.APIKey, withLogin.Username, withLogin.Password = "", f.Username, f.Password
	for name, cfg := range map[string]harness.ServerConfig{"key": withKey, "login": withLogin} {
		if res := call(t, connect(t, cfg).Caller, "container.list", nil, false); res.IsError {
			t.Errorf("%s: container.list: %+v", name, res)
		}
	}
	if f.Logins() != 1 {
		t.Errorf("%d logins, want 1", f.Logins())
	}

	unused := fake(t)
	res := call(t, connect(t, overTLS(t, unused, cert, "ARCANE_MCP_LOG_LEVEL", "info")).Caller, "container.list", nil, false)
	if !res.IsError || !strings.Contains(res.Text, "ARCANE_CA_CERT") {
		t.Errorf("without the CA: %+v", res)
	}
	if got := unused.Requests(); len(got) != 0 {
		t.Errorf("requests reached an Arcane whose certificate is not trusted: %+v", got)
	}
}

// TestCACert_Refused: the binary does not start on a file it cannot use, or
// on the two settings together.
func TestCACert_Refused(t *testing.T) {
	cert := tlsfixture.New(t, tlsfixture.Options{})
	good := tlsfixture.File(t, cert.PEM())
	for _, tc := range []struct {
		name, file string
		args       []string
		want       string
	}{
		{"no such file", good + ".missing", nil, "cannot be read"},
		{"a private key", tlsfixture.File(t, cert.KeyPEM(t)), nil, "it holds a private key"},
		{"no certificate", tlsfixture.File(t, []byte("hello\n")), nil, "it has no certificate in PEM form"},
		{"with verification off", good, []string{"--skip-tls-verify"}, "ARCANE_CA_CERT and ARCANE_SKIP_TLS_VERIFY cannot be used together"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := harness.ServerConfig{ArcaneURL: "https://arcane.lan", APIKey: testKey, Extra: map[string]string{"ARCANE_CA_CERT": tc.file}}
			stdout, stderr, code := runOnce(t, t.TempDir(), cfg, tc.args...)
			if code != 2 || stdout != "" || !strings.Contains(stderr, tc.want) {
				t.Errorf("code %d, stdout %q, want 2 and %q; stderr:\n%s", code, stdout, tc.want, stderr)
			}
		})
	}
}
