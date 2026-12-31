// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

package config

// cacert.go is ARCANE_CA_CERT: the certificates trusted for Arcane besides
// the system's, and how it stands to ARCANE_SKIP_TLS_VERIFY.

import (
	"crypto/x509"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/jmrplens/arcane-mcp/v3/internal/arcane"
)

// caCertVariable names the setting, for its readers and messages.
const caCertVariable = "ARCANE_CA_CERT"

// TrustConfig is the part of Config about Arcane's TLS certificate.
type TrustConfig struct {
	// CACert is the path of a PEM file with certificates to trust for
	// Arcane besides the system's roots (ARCANE_CA_CERT).
	CACert string
	// SkipTLSVerify accepts any certificate (ARCANE_SKIP_TLS_VERIFY).
	SkipTLSVerify bool
	// ArcaneRoots are the system's roots and CACert's certificates, nil
	// without CACert. Load reads the file, once: what it checked is what
	// every connection uses.
	ArcaneRoots *x509.CertPool

	// caCertProblem is why Load could not use CACert, for Validate.
	caCertProblem string
}

// Trust is which certificates every connection to Arcane accepts.
func (c *TrustConfig) Trust() arcane.Trust {
	return arcane.Trust{Roots: c.ArcaneRoots, SkipVerify: c.SkipTLSVerify}
}

// bindTrustFlags adds the flags of TrustConfig to flags.
func bindTrustFlags(flags *flag.FlagSet, c *TrustConfig) {
	flags.StringVar(&c.CACert, "ca-cert", c.CACert, "PEM file with certificates to trust for Arcane besides the system's ("+caCertVariable+")")
	flags.BoolVar(&c.SkipTLSVerify, "skip-tls-verify", c.SkipTLSVerify, "discouraged: skip TLS verification, use --ca-cert instead (ARCANE_SKIP_TLS_VERIFY)")
}

// readCACert fills ArcaneRoots from CACert, or caCertProblem.
func (c *TrustConfig) readCACert() {
	if c.CACert == "" {
		return
	}
	data, err := os.ReadFile(filepath.Clean(c.CACert))
	if err != nil {
		c.caCertProblem = unreadableCACert(c.CACert, err)
		return
	}
	if c.ArcaneRoots, err = arcane.RootsWith(data); err != nil {
		c.caCertProblem = fmt.Sprintf("%s: %s cannot be used: %v", caCertVariable, c.CACert, err)
	}
}

// unreadableCACert is what Validate says of a path that cannot be read. The
// path is left out when the value may be something else, given to the wrong
// setting: the text of a PEM file, a URL or a key.
func unreadableCACert(path string, err error) string {
	if strings.Contains(path, "-----BEGIN") {
		return caCertVariable + " is the path of a PEM file, not the text in it (not quoted: it may hold a private key)"
	}
	if perr, ok := errors.AsType[*fs.PathError](err); ok {
		err = perr.Err // without the path
	}
	if HasAPIKey(path) || hasURLSign(path) || startsAsURL.MatchString(path) {
		return fmt.Sprintf("%s: the file cannot be read: %v (its path is not quoted: it may hold a password or a key)", caCertVariable, err)
	}
	return fmt.Sprintf("%s: %s cannot be read: %v", caCertVariable, path, err)
}

// validateTrust checks TrustConfig. The two settings contradict each other,
// and either one winning in silence would be wrong: a certificate named and
// never checked, or a verification that was turned off and still refuses.
func (c *TrustConfig) validateTrust() []error {
	var errs []error
	if c.caCertProblem != "" {
		errs = append(errs, errors.New(c.caCertProblem))
	}
	if c.CACert != "" && c.SkipTLSVerify {
		errs = append(errs, errors.New(caCertVariable+" and ARCANE_SKIP_TLS_VERIFY cannot be used together: the first says which certificates to trust, the second accepts any. Unset ARCANE_SKIP_TLS_VERIFY"))
	}
	return errs
}

// trustWarnings are the startup warnings about TrustConfig.
func (c *TrustConfig) trustWarnings() []string {
	var out []string
	if c.SkipTLSVerify {
		out = append(out, "ARCANE_SKIP_TLS_VERIFY is on, which is discouraged: Arcane's certificate is not checked, so anyone on the network path can pose as Arcane and read the API key. Set "+caCertVariable+" instead, to a PEM file with Arcane's self-signed certificate or its CA's")
	}
	if c.CACert != "" && !filepath.IsAbs(c.CACert) {
		out = append(out, caCertVariable+" is a relative path, so the file it names depends on the working directory, which an MCP client sets to the project it has open: give it an absolute path")
	}
	return out
}
