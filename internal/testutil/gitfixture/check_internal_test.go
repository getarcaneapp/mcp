// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

package gitfixture

import (
	"errors"
	"fmt"
	"testing"
)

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
	check(r, errors.New("disk full"))
	if r.fatal != "gitfixture: disk full" {
		t.Errorf("an error ended the test with %q", r.fatal)
	}
}
