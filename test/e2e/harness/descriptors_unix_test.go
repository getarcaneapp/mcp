// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

//go:build !windows

package harness

import (
	"errors"
	"net/http"
	"strings"
	"syscall"
	"testing"
)

// withoutDescriptors runs f while the process may open no file or socket.
func withoutDescriptors(t *testing.T, f func()) {
	t.Helper()
	// The net package learns what the host can do from its first socket, and
	// keeps the answer: let it ask before the limit.
	if _, err := FreeAddr(t.Context()); err != nil {
		t.Fatal(err)
	}
	var limit syscall.Rlimit
	if err := syscall.Getrlimit(syscall.RLIMIT_NOFILE, &limit); err != nil {
		t.Fatal(err)
	}
	none := limit
	none.Cur = 0
	if err := syscall.Setrlimit(syscall.RLIMIT_NOFILE, &none); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := syscall.Setrlimit(syscall.RLIMIT_NOFILE, &limit); err != nil {
			t.Fatal(err)
		}
	}()
	f()
}

// A host with no socket to give fails the start of whatever listens, which
// starts no process.
func TestStart_NoSocket_Error(t *testing.T) {
	errs := map[string]error{}
	withoutDescriptors(t, func() {
		_, errs["StartHTTP"] = StartHTTP(t.Context(), "arcane-mcp", ".", ServerConfig{})
		_, errs["StartHTTPS"] = StartHTTPS(t.Context(), "arcane-mcp", ".", ServerConfig{}, "", "", http.DefaultClient)
		_, errs["StartXFFProxy"] = StartXFFProxy("http://127.0.0.1:1")
	})
	for name, want := range map[string]string{"StartHTTP": "find a free port: ", "StartHTTPS": "find a free port: ", "StartXFFProxy": "xff proxy: "} {
		if err := errs[name]; !errors.Is(err, syscall.EMFILE) || !strings.HasPrefix(err.Error(), want) {
			t.Errorf("%s = %v, want %q and EMFILE", name, err, want)
		}
	}
}
