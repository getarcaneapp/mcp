// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

package config

import (
	"errors"
	"io/fs"
	"testing"
)

// TestUnreadableCACert_NamesThePathOnce: an error of the file system, which
// has the path in it, does not repeat it, and any other is given as it is.
func TestUnreadableCACert_NamesThePathOnce(t *testing.T) {
	cause := errors.New("disk on fire")
	const want = "ARCANE_CA_CERT: ca.pem cannot be read: disk on fire"
	for _, err := range []error{cause, &fs.PathError{Op: "open", Path: "ca.pem", Err: cause}} {
		if got := unreadableCACert("ca.pem", err); got != want {
			t.Errorf("%T: %q, want %q", err, got, want)
		}
	}
}
