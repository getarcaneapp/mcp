// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

package outputfit

import (
	"errors"
	"fmt"
	"runtime"
	"testing"
)

// stopped is a testing.TB that keeps what ended the test and ends only the
// goroutine that runs it, as testing.T does.
type stopped struct {
	testing.TB
	fatal string
}

func (s *stopped) Helper() {}

func (s *stopped) Fatal(args ...any) {
	s.fatal = fmt.Sprint(args...)
	runtime.Goexit()
}

// A catalog that cannot be built ends the test with its error: no value is
// held to a schema nobody read.
func TestCheck_CatalogNotBuilt_EndsTheTest(t *testing.T) {
	value := map[string]any{"status": "accepted"}
	Check(t, "webhook.trigger", value) // reads the schemas
	errLoad = errors.New("no catalog")
	t.Cleanup(func() { errLoad = nil })

	s := &stopped{TB: t}
	done := make(chan struct{})
	returned := false
	go func() {
		defer close(done)
		Check(s, "webhook.trigger", value)
		returned = true
	}()
	<-done
	if s.fatal != "no catalog" || returned {
		t.Errorf("Check ended with %q, returned %v", s.fatal, returned)
	}
}
