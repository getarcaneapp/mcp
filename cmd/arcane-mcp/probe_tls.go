// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

package main

import "crypto/tls"

// ownListenerTLS is how --probe speaks TLS to its own server, over loopback
// or a unix socket (D32): without verifying the certificate. The probe says
// whether the server answers, and a certificate that is expired, names only
// the public host, has no subject alternative name or was just replaced on
// disk makes no difference to that. The request carries no credential.
//
// This file holds nothing else: .golangci.yml and sonar-project.properties
// name it to accept this one setting.
func ownListenerTLS() *tls.Config {
	return &tls.Config{InsecureSkipVerify: true, MinVersion: tls.VersionTLS12}
}
