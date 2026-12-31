// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

package arcane_test

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/arcane"
	"github.com/jmrplens/arcane-mcp/v3/internal/testutil/tlsfixture"
)

// trusting is the trust of a server given data as its ARCANE_CA_CERT file.
func trusting(t *testing.T, data ...[]byte) arcane.Trust {
	t.Helper()
	roots, err := arcane.RootsWith(slices.Concat(data...))
	if err != nil {
		t.Fatalf("RootsWith: %v", err)
	}
	return arcane.Trust{Roots: roots}
}

// tlsArcane answers a login, an API request and a WebSocket stream.
func tlsArcane(t *testing.T) http.Handler {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/api/auth/login", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"success":true,"data":{"token":"t1","refreshToken":"r1"}}`)
	})
	mux.HandleFunc("/api/ws/stats", wsEcho(t))
	mux.HandleFunc("/api/x", func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, `{"success":true}`) })
	return mux
}

// Which certificates a server refused, by the type of the error: its text
// differs between platforms when the system's own verifier writes it.
func refusedByAnyone(err error) bool {
	_, ok := errors.AsType[*tls.CertificateVerificationError](err)
	return ok
}

func unknownAuthority(err error) bool {
	_, ok := errors.AsType[x509.UnknownAuthorityError](err)
	return ok && refusedByAnyone(err)
}

func wrongName(err error) bool {
	_, ok := errors.AsType[x509.HostnameError](err)
	return ok && refusedByAnyone(err)
}

func expired(err error) bool {
	e, ok := errors.AsType[x509.CertificateInvalidError](err)
	return ok && e.Reason == x509.Expired && refusedByAnyone(err)
}

func accepted(err error) bool { return err == nil }

// TestTrust_EveryConnection: which certificates each kind of connection to
// Arcane accepts: a request with the API key, one with a login (whose own
// request comes first), a WebSocket stream, and the transports of endpoint
// mode, free and pinned to an address.
func TestTrust_EveryConnection(t *testing.T) {
	ca := tlsfixture.New(t, tlsfixture.Options{CA: true})
	other := tlsfixture.New(t, tlsfixture.Options{CA: true})
	self := tlsfixture.New(t, tlsfixture.Options{})
	named := tlsfixture.New(t, tlsfixture.Options{Name: "arcane.example.com"})
	old := tlsfixture.New(t, tlsfixture.Options{Expired: true})
	for _, tc := range []struct {
		name   string
		serves *tlsfixture.Cert
		trust  arcane.Trust
		want   func(error) bool
	}{
		{"self-signed, in the file", self, trusting(t, self.PEM()), accepted},
		{"signed by the CA in the file", tlsfixture.New(t, tlsfixture.Options{Issuer: ca}), trusting(t, ca.PEM()), accepted},
		{"second certificate of the file", self, trusting(t, ca.PEM(), self.PEM()), accepted},
		{"not in the file", self, trusting(t, other.PEM()), unknownAuthority},
		{"signed by a CA that is not in the file", tlsfixture.New(t, tlsfixture.Options{Issuer: ca}), trusting(t, other.PEM()), unknownAuthority},
		{"in the file, for another name", named, trusting(t, named.PEM()), wrongName},
		{"signed by the CA in the file, for another name", tlsfixture.New(t, tlsfixture.Options{Issuer: ca, Name: "arcane.example.com"}), trusting(t, ca.PEM()), wrongName},
		{"in the file, expired", old, trusting(t, old.PEM()), expired},
		{"signed by the CA in the file, expired", tlsfixture.New(t, tlsfixture.Options{Issuer: ca, Expired: true}), trusting(t, ca.PEM()), expired},
		{"no file", self, arcane.Trust{}, refusedByAnyone},
		{"verification skipped", named, arcane.Trust{SkipVerify: true}, accepted},
		{"verification skipped wins", old, arcane.Trust{Roots: trusting(t, other.PEM()).Roots, SkipVerify: true}, accepted},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := tlsfixture.NewServer(t, tc.serves, tlsArcane(t))
			for kind, err := range connections(t, srv.URL, tc.trust) {
				if !tc.want(err) {
					t.Errorf("%s: err = %v", kind, err)
				}
			}
		})
	}
}

// connections opens every kind of connection to the Arcane at url with trust
// and returns how each one ended, by kind.
func connections(t *testing.T, url string, trust arcane.Trust) map[string]error {
	t.Helper()
	key := mustClient(t, arcane.Options{BaseURL: url, APIKey: "k", Trust: trust})
	login := mustClient(t, arcane.Options{BaseURL: url, Username: "u", Password: "p", Trust: trust})
	out := map[string]error{
		"API key":      doErr(key, arcane.Request{Path: "/x"}),
		"login":        doErr(login, arcane.Request{Path: "/x"}),
		"API key ws":   dialErr(key),
		"login and ws": dialErr(login),
	}
	if trust.SkipVerify {
		return out // endpoint mode cannot skip the verification
	}
	free, err := arcane.ParseNetworks([]string{"loopback"})
	if err != nil {
		t.Fatal(err)
	}
	policy := free.WithRoots(trust.Roots)
	for kind, tr := range map[string]*http.Transport{
		"endpoint mode": policy.Transport(), "endpoint mode, pinned": policy.PinnedTransport([]netip.Addr{netip.MustParseAddr("127.0.0.1")}),
	} {
		c := mustClient(t, arcane.Options{BaseURL: url, APIKey: "k", HTTPClient: &http.Client{Transport: tr}})
		out[kind], out[kind+", ws"] = doErr(c, arcane.Request{Path: "/x"}), dialErr(c)
	}
	return out
}

// dialErr opens and closes a WebSocket stream.
func dialErr(c *arcane.Client) error {
	conn, err := c.DialWebSocket(context.Background(), "/ws/stats", nil, false)
	if err == nil {
		_ = conn.CloseNow()
	}
	return err
}

// TestDestinationPolicy_WithRoots_IsACopy: the policy it is called on keeps
// the system's roots.
func TestDestinationPolicy_WithRoots_IsACopy(t *testing.T) {
	p, err := arcane.ParseNetworks([]string{"loopback"})
	if err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	if got := p.WithRoots(roots).Transport().TLSClientConfig; got == nil || got.RootCAs != roots {
		t.Errorf("TLS configuration = %+v, want the given roots", got)
	}
	if got := p.Transport().TLSClientConfig; got != nil && got.RootCAs != nil {
		t.Errorf("the original policy got the roots too: %+v", got)
	}
}

// TestTrust_Transport_TLS12AtLeast: naming certificates or skipping the
// verification never lowers the oldest TLS version.
func TestTrust_Transport_TLS12AtLeast(t *testing.T) {
	for name, trust := range map[string]arcane.Trust{"roots": {Roots: x509.NewCertPool()}, "skip": {SkipVerify: true}} {
		if got := trust.Transport().TLSClientConfig; got == nil || got.MinVersion != tls.VersionTLS12 {
			t.Errorf("%s: TLS configuration = %+v, want TLS 1.2 at least", name, got)
		}
	}
}

// TestRootsWith_Refused: a file that is not certificates and nothing else
// is refused with what is wrong with it, never quoting it.
func TestRootsWith_Refused(t *testing.T) {
	c := tlsfixture.New(t, tlsfixture.Options{})
	good, key := string(c.PEM()), string(c.KeyPEM(t))
	short := good[:len(good)/2]
	block := func(kind, body string) string {
		return "-----BEGIN " + kind + "-----\n" + body + "\n-----END " + kind + "-----\n"
	}
	for _, tc := range []struct{ name, data, want string }{
		{"empty", "", "no certificate in PEM form"},
		{"text", "ARCANE_URL=https://arcane.lan\n", "no certificate in PEM form"},
		{"DER", "\x30\x82\x01\x0a", "no certificate in PEM form"},
		{"key", key, "holds a private key"},
		{"certificate and key", good + key, "holds a private key"},
		{"damaged key", good + "-----BEGIN RSA PRIVATE KEY-----\n!!!", "holds a private key"},
		{"encrypted key", block("ENCRYPTED PRIVATE KEY", "AAAA"), "holds a private key"},
		{"public key after a certificate", good + block("PUBLIC KEY", "AAAA"), "PEM block 2 is not a certificate"},
		{"request", block("CERTIFICATE REQUEST", "AAAA"), "PEM block 1 is not a certificate"},
		{"not a certificate inside", good + block("CERTIFICATE", "AAAA"), "certificate 2 cannot be read"},
		{"cut short", short, "1 of its 1 PEM blocks cannot be read"},
		{"second one cut short", good + short, "1 of its 2 PEM blocks cannot be read"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pool, err := arcane.RootsWith([]byte(tc.data))
			if err == nil || pool != nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("RootsWith = %v, %v, want %q", pool, err, tc.want)
			}
			if strings.Contains(err.Error(), "arcane.lan") || strings.Contains(err.Error(), "AAAA") {
				t.Errorf("the error quotes the file: %v", err)
			}
		})
	}
}

// TestRootsWith_Accepted: the forms a certificate file really has.
func TestRootsWith_Accepted(t *testing.T) {
	good := string(tlsfixture.New(t, tlsfixture.Options{}).PEM())
	for name, data := range map[string]string{
		"comments":       "# Issuer: my CA\n" + good + "\n# another\n" + good,
		"Windows":        strings.ReplaceAll(good, "\n", "\r\n"),
		"byte order":     "\xef\xbb\xbf" + good,
		"no end of line": strings.TrimRight(good, "\n"),
	} {
		if _, err := arcane.RootsWith([]byte(data)); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}
