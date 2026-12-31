// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

// Package tlsfixture gives tests certificates of their own making and TLS
// servers that present them: self-signed, signed by a private CA, for
// another name or expired.
package tlsfixture

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"io"
	"log"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// Options says which certificate New makes. The zero value is a self-signed
// server certificate for 127.0.0.1 and localhost, valid now.
type Options struct {
	// Issuer signs the certificate; nil makes it self-signed.
	Issuer *Cert
	// CA makes a certificate authority instead of a server's certificate.
	CA bool
	// Name is the only name the certificate is for, instead of loopback's.
	Name string
	// Expired puts the end of its validity an hour ago.
	Expired bool
}

// Cert is a certificate and its key.
type Cert struct {
	cert *x509.Certificate
	key  *ecdsa.PrivateKey
}

// New makes the certificate opts describes.
func New(tb testing.TB, opts Options) *Cert {
	tb.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	check(tb, err)
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 120))
	check(tb, err)
	tmpl := &x509.Certificate{
		SerialNumber: serial, Subject: pkix.Name{CommonName: "tlsfixture " + serial.String()},
		NotBefore: time.Now().Add(-48 * time.Hour), NotAfter: time.Now().Add(24 * time.Hour),
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		DNSNames: []string{"localhost"}, IPAddresses: []net.IP{net.IPv4(127, 0, 0, 1)},
	}
	if opts.Name != "" {
		tmpl.DNSNames, tmpl.IPAddresses = []string{opts.Name}, nil
	}
	if opts.Expired {
		tmpl.NotAfter = time.Now().Add(-time.Hour)
	}
	if opts.CA {
		tmpl.DNSNames, tmpl.IPAddresses, tmpl.ExtKeyUsage = nil, nil, nil
		tmpl.KeyUsage, tmpl.IsCA, tmpl.BasicConstraintsValid = x509.KeyUsageCertSign, true, true
	}
	parent, signer := tmpl, key
	if opts.Issuer != nil {
		parent, signer = opts.Issuer.cert, opts.Issuer.key
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, parent, &key.PublicKey, signer)
	check(tb, err)
	cert, err := x509.ParseCertificate(der)
	check(tb, err)
	return &Cert{cert: cert, key: key}
}

// PEM is the certificate in PEM form.
func (c *Cert) PEM() []byte {
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: c.cert.Raw})
}

// KeyPEM is the private key in PEM form.
func (c *Cert) KeyPEM(tb testing.TB) []byte {
	tb.Helper()
	der, err := x509.MarshalPKCS8PrivateKey(c.key)
	check(tb, err)
	return pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})
}

// File writes data to a new file and returns its absolute path.
func File(tb testing.TB, data []byte) string {
	tb.Helper()
	path := filepath.Join(tb.TempDir(), "ca.pem")
	check(tb, os.WriteFile(path, data, 0o600))
	return path
}

// NewServer starts a TLS server that presents c; it is closed when the test
// ends. Its log is dropped: a client that refuses c is what tests want.
func NewServer(tb testing.TB, c *Cert, h http.Handler) *httptest.Server {
	tb.Helper()
	srv := httptest.NewUnstartedServer(h)
	srv.TLS = &tls.Config{
		MinVersion:   tls.VersionTLS12,
		Certificates: []tls.Certificate{{Certificate: [][]byte{c.cert.Raw}, PrivateKey: c.key}},
	}
	srv.Config.ErrorLog = log.New(io.Discard, "", 0)
	srv.StartTLS()
	tb.Cleanup(srv.Close)
	return srv
}

// check ends the test on an error of the fixture's own.
func check(tb testing.TB, err error) {
	tb.Helper()
	if err != nil {
		tb.Fatalf("tlsfixture: %v", err)
	}
}
