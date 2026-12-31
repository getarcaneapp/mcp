// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

package arcane

import "crypto/tls"

// unverifiedTLS is the TLS configuration of ARCANE_SKIP_TLS_VERIFY: it
// accepts any certificate, which is what the operator asked for, so no code
// can keep the setting and verify. It has a file of its own because the
// linters' exclusions (.golangci.yml, sonar-project.properties) name a file:
// nothing else belongs here.
func unverifiedTLS() *tls.Config {
	return &tls.Config{MinVersion: tls.VersionTLS12, InsecureSkipVerify: true}
}
