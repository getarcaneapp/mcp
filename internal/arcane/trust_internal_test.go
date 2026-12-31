// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

package arcane

import (
	"crypto/x509"
	"errors"
	"io"
	"net/http"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/testutil/tlsfixture"
)

// TestRootsWith_StartsFromTheSystems: the roots the server uses are this
// system's own and the file's certificates, so an Arcane with a public
// certificate stays trusted.
func TestRootsWith_StartsFromTheSystems(t *testing.T) {
	c := tlsfixture.New(t, tlsfixture.Options{})
	want, err := x509.SystemCertPool()
	if err != nil {
		t.Fatalf("this system's roots: %v", err)
	}
	if want.Equal(x509.NewCertPool()) {
		t.Skip("this system has no roots to keep")
	}
	want.AppendCertsFromPEM(c.PEM())
	got, err := RootsWith(c.PEM())
	if err != nil || !got.Equal(want) {
		t.Errorf("RootsWith (%v): want the system's roots and the file's certificate", err)
	}
}

// TestRootsWith_AddsToTheSystems: the file's certificates are added to the
// system's, which stay trusted; when the system's cannot be read, the
// file's are trusted alone.
func TestRootsWith_AddsToTheSystems(t *testing.T) {
	system, own := tlsfixture.New(t, tlsfixture.Options{}), tlsfixture.New(t, tlsfixture.Options{})
	hello := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "{}") })
	reaches := func(roots *x509.CertPool, c *tlsfixture.Cert) bool {
		t.Helper()
		client, err := New(Options{BaseURL: tlsfixture.NewServer(t, c, hello).URL, APIKey: "k", Trust: Trust{Roots: roots}})
		if err != nil {
			t.Fatal(err)
		}
		return client.JSON(t.Context(), Request{Path: "/x"}, nil) == nil
	}
	readable := func() (*x509.CertPool, error) {
		p := x509.NewCertPool()
		p.AppendCertsFromPEM(system.PEM())
		return p, nil
	}
	unreadable := func() (*x509.CertPool, error) { return nil, errors.New("no system roots") }

	both, err := rootsWith(readable, own.PEM())
	if err != nil || !reaches(both, system) || !reaches(both, own) {
		t.Errorf("with the system's roots (%v): want both certificates trusted", err)
	}
	alone, err := rootsWith(unreadable, own.PEM())
	if err != nil || reaches(alone, system) || !reaches(alone, own) {
		t.Errorf("without the system's roots (%v): want the file's certificate alone trusted", err)
	}
}
