// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

package toolutil

import (
	"crypto/sha256"
	"encoding/base64"
	"regexp"
	"strings"
)

// hostKeyName is the argument that holds the public host key of an SFTP
// server (s3_destination.create and update, Arcane v3.6.0). By its name it
// would count as a credential, but it is none, and the user compares it with
// the server's own.
const hostKeyName = "hostKey"

// hostKeyStart is how a public key in the SSH wire format starts (RFC 4253,
// section 6.6): the length of its type's name in four bytes, the name
// (ssh-rsa, ecdsa-sha2-nistp256, sk-ssh-ed25519@openssh.com), and the first
// byte of the next length, which is 0 for any part under 16 MiB.
var hostKeyStart = regexp.MustCompile(`^\x00\x00\x00([\x01-\x40])([A-Za-z0-9@.-]+)\x00`)

// hostKeyFingerprint shows a host key as its type and its SHA-256
// fingerprint, which ssh-keygen -lf prints for the server's own key file: an
// RSA key alone is longer than a question shows. Arcane takes the key from a
// known_hosts or authorized_keys line (golang.org/x/crypto/ssh), where it is
// one field among a host, options and a comment, so it is "" unless one
// field, and no second, is a key: the fingerprint is never that of another
// key than the one Arcane gets.
func hostKeyFingerprint(s string) string {
	shown := ""
	for field := range strings.FieldsSeq(s) {
		blob, err := base64.StdEncoding.DecodeString(field)
		if err != nil {
			continue
		}
		start := hostKeyStart.FindSubmatch(blob)
		if len(start) != 3 || int(start[1][0]) != len(start[2]) {
			continue
		}
		if shown != "" {
			return ""
		}
		sum := sha256.Sum256(blob)
		shown = "(" + string(start[2]) + " SHA256:" + base64.RawStdEncoding.EncodeToString(sum[:]) + ")"
	}
	return shown
}
