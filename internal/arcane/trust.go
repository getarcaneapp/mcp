// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

package arcane

// trust.go is the one place that decides which TLS certificates are accepted
// from Arcane: every connection to it, whoever opens it, starts from
// Trust.Transport.

import (
	"bytes"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"net/http"
)

// Trust is which TLS certificates the server accepts from Arcane. The zero
// value trusts the system's roots.
type Trust struct {
	// Roots, when set, are the roots trusted in place of the system's
	// (RootsWith returns the system's and more).
	Roots *x509.CertPool
	// SkipVerify accepts any certificate, and wins over Roots.
	SkipVerify bool
}

// Transport returns a new transport with http.DefaultTransport's settings
// that accepts the certificates t trusts.
func (t Trust) Transport() *http.Transport {
	tr := defaultTransport()
	switch {
	case t.SkipVerify:
		tr.TLSClientConfig = unverifiedTLS()
	case t.Roots != nil:
		tr.TLSClientConfig = &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: t.Roots}
	}
	return tr
}

// RootsWith returns the system's roots and the certificates in data, which
// is PEM. A certificate is trusted as it stands, so Arcane's own self-signed
// one works as well as a CA's. It refuses data that holds a private key, no
// certificate, or a block that is anything else or damaged: skipping one, as
// x509.CertPool.AppendCertsFromPEM does, would show only as a refused
// connection.
func RootsWith(data []byte) (*x509.CertPool, error) {
	return rootsWith(x509.SystemCertPool, data)
}

// rootsWith is RootsWith with the reader of the system's roots. When those
// cannot be read, only the certificates in data are trusted.
func rootsWith(system func() (*x509.CertPool, error), data []byte) (*x509.CertPool, error) {
	certs, err := certificatesIn(data)
	if err != nil {
		return nil, err
	}
	pool, err := system()
	if err != nil {
		pool = x509.NewCertPool()
	}
	for _, c := range certs {
		pool.AddCert(c)
	}
	return pool, nil
}

// utf8BOM is what some Windows editors write before the text of a file; a
// PEM block is recognized only at the start of a line.
var utf8BOM = []byte("\xef\xbb\xbf")

// certificatesIn returns the certificates in data (see RootsWith).
func certificatesIn(data []byte) ([]*x509.Certificate, error) {
	// In the text rather than block by block, so that a damaged key counts.
	if bytes.Contains(data, []byte("PRIVATE KEY-----")) {
		return nil, errors.New("it holds a private key, which this setting never needs: give a file with certificates only")
	}
	var certs []*x509.Certificate
	rest := bytes.TrimPrefix(data, utf8BOM)
	for {
		var block *pem.Block
		if block, rest = pem.Decode(rest); block == nil {
			break
		}
		n := len(certs) + 1
		if block.Type != "CERTIFICATE" {
			return nil, fmt.Errorf("its PEM block %d is not a certificate (BEGIN CERTIFICATE)", n)
		}
		c, err := x509.ParseCertificate(block.Bytes)
		if err != nil {
			return nil, fmt.Errorf("its certificate %d cannot be read: %w", n, err)
		}
		certs = append(certs, c)
	}
	// pem.Decode passes over a block it cannot read.
	switch begun := bytes.Count(data, []byte("-----BEGIN ")); {
	case begun > len(certs):
		return nil, fmt.Errorf("%d of its %d PEM blocks cannot be read: the file is damaged or cut short", begun-len(certs), begun)
	case len(certs) == 0:
		return nil, errors.New("it has no certificate in PEM form (text that starts with -----BEGIN CERTIFICATE-----)")
	}
	return certs, nil
}
