// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

package tlsfixture

import (
	"bytes"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// trust is a certificate pool that holds only c.
func trust(t *testing.T, c *Cert) *x509.CertPool {
	t.Helper()
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(c.PEM()) {
		t.Fatal("PEM holds no certificate")
	}
	return pool
}

// get asks a server that presents c for its page, as a client that trusts
// only roots and expects serverName ("" for the address it dials).
func get(t *testing.T, c *Cert, roots *x509.CertPool, serverName string) (string, error) {
	t.Helper()
	srv := NewServer(t, c, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "hello")
	}))
	transport := &http.Transport{TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: roots, ServerName: serverName}}
	defer transport.CloseIdleConnections()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, srv.URL, http.NoBody)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := (&http.Client{Transport: transport}).Do(req)
	if err != nil {
		return "", err
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(resp.Body)
	return string(body), err
}

// Each certificate is accepted or refused by a real client for the reason
// its options say.
func TestNewServer_ClientAcceptsOrRefuses(t *testing.T) {
	ca := New(t, Options{CA: true})
	self := New(t, Options{})
	named := New(t, Options{Issuer: ca, Name: "arcane.example.com"})
	tests := []struct {
		name       string
		cert       *Cert
		trusts     *Cert
		serverName string
		refused    func(error) bool // nil when the client accepts
	}{
		{"self-signed and trusted", self, self, "", nil},
		{"self-signed, for localhost too", self, self, "localhost", nil},
		{"signed by a trusted CA", New(t, Options{Issuer: ca}), ca, "", nil},
		{"for another name, asked by it", named, ca, "arcane.example.com", nil},
		{"for another name, asked by address", named, ca, "", is[x509.HostnameError]},
		{"signed by a CA nobody trusts", New(t, Options{Issuer: ca}), self, "", is[x509.UnknownAuthorityError]},
		{"expired", New(t, Options{Issuer: ca, Expired: true}), ca, "", expired},
		{"a CA as a server", ca, ca, "", is[x509.HostnameError]},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			body, err := get(t, tt.cert, trust(t, tt.trusts), tt.serverName)
			if tt.refused == nil {
				if err != nil || body != "hello" {
					t.Errorf("answer %q, %v", body, err)
				}
				return
			}
			if err == nil || !tt.refused(err) {
				t.Errorf("answer %q, error %v, want another refusal", body, err)
			}
		})
	}
}

// is reports whether err is an E.
func is[E error](err error) bool {
	_, ok := errors.AsType[E](err)
	return ok
}

// expired reports whether err refuses a certificate past its validity.
func expired(err error) bool {
	invalid, ok := errors.AsType[x509.CertificateInvalidError](err)
	return ok && invalid.Reason == x509.Expired
}

// Every certificate was already valid yesterday, so a client whose clock
// runs late accepts it, and an expired one is a certificate that was good
// until it ended.
func TestNew_ValidSinceTheDayBeforeYesterday(t *testing.T) {
	for name, opts := range map[string]Options{"valid": {}, "expired": {Expired: true}} {
		t.Run(name, func(t *testing.T) {
			c := New(t, opts)
			for _, ago := range []time.Duration{47 * time.Hour, 2 * time.Hour} {
				if _, err := c.cert.Verify(x509.VerifyOptions{Roots: trust(t, c), CurrentTime: time.Now().Add(-ago)}); err != nil {
					t.Errorf("%v ago: %v", ago, err)
				}
			}
			if _, err := c.cert.Verify(x509.VerifyOptions{Roots: trust(t, c), CurrentTime: time.Now().Add(-49 * time.Hour)}); !expired(err) {
				t.Errorf("before its validity: %v, want a refusal", err)
			}
		})
	}
}

// The PEM forms are a pair that crypto/tls loads, and File keeps what it is
// given.
func TestPEM_LoadsAsAKeyPair(t *testing.T) {
	c := New(t, Options{})
	pair, err := tls.X509KeyPair(c.PEM(), c.KeyPEM(t))
	if err != nil {
		t.Fatal(err)
	}
	if len(pair.Certificate) != 1 || !bytes.Equal(pair.Certificate[0], c.cert.Raw) {
		t.Error("the pair holds another certificate")
	}
	path := File(t, c.PEM())
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !filepath.IsAbs(path) || !bytes.Equal(data, c.PEM()) {
		t.Errorf("%s holds %q", path, data)
	}
}

// Two certificates never share a serial number or a subject.
func TestNew_EachIsItsOwn(t *testing.T) {
	a, b := New(t, Options{}), New(t, Options{})
	if a.cert.SerialNumber.Cmp(b.cert.SerialNumber) == 0 || a.cert.Subject.String() == b.cert.Subject.String() {
		t.Errorf("both are %s, serial %s", a.cert.Subject, a.cert.SerialNumber)
	}
	if !strings.HasPrefix(a.cert.Subject.CommonName, "tlsfixture ") {
		t.Errorf("subject = %s", a.cert.Subject)
	}
}

// recorder is a testing.TB that keeps what ended the test instead of ending
// it.
type recorder struct {
	testing.TB
	fatal string
}

func (r *recorder) Helper() {}

func (r *recorder) Fatalf(format string, args ...any) { r.fatal = fmt.Sprintf(format, args...) }

// An error of the fixture's own ends the test that uses it, under the
// fixture's name; no error does nothing.
func TestCheck(t *testing.T) {
	r := &recorder{TB: t}
	check(r, nil)
	if r.fatal != "" {
		t.Errorf("no error ended the test: %q", r.fatal)
	}
	check(r, errors.New("no entropy"))
	if r.fatal != "tlsfixture: no entropy" {
		t.Errorf("an error ended the test with %q", r.fatal)
	}
}
