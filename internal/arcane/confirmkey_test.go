// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package arcane_test

import (
	"encoding/hex"
	"strings"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/arcane"
)

// TestClient_ConfirmKey: the key is PBKDF2 of an API key Arcane generated and
// the server's URL, however the URL is spelled, and of nothing of the login,
// whose password a client that knows the API key could otherwise guess. The
// value was computed with Python's hashlib, so it also holds the iterations
// and what every replica has to agree on. One client only: under -race a
// derivation takes seconds.
func TestClient_ConfirmKey(t *testing.T) {
	c := mustClient(t, arcane.Options{
		BaseURL: "http://arcane.example.com/api/", APIKey: "arc_" + strings.Repeat("0123456789abcdef", 4), Username: "u", Password: "p",
	})
	const want = "3cb9af3814cc42e9e08c44d5cb5ee06f77673cc68bf2da864f26f50018507335"
	for range 2 {
		if got := hex.EncodeToString(c.ConfirmKey()); got != want {
			t.Fatalf("ConfirmKey = %s, want %s", got, want)
		}
	}
}

// TestClient_ConfirmKey_NotFromAWeakCredential: no key is derived from what a
// person may have chosen, a login or a static API key.
func TestClient_ConfirmKey_NotFromAWeakCredential(t *testing.T) {
	digits := strings.Repeat("0123456789abcdef", 4)
	for name, opts := range map[string]arcane.Options{
		"login":                {Username: "u", Password: "p"},
		"static key":           {APIKey: "arc_static"},
		"static key and login": {APIKey: "arc_static", Username: "u", Password: "p"},
		"not hexadecimal":      {APIKey: "arc_" + strings.Repeat("z", 64)},
		"too short":            {APIKey: "arc_" + digits[2:]},
		"too long":             {APIKey: "arc_" + digits + "00"},
		"no prefix":            {APIKey: digits},
	} {
		opts.BaseURL = "http://arcane.example.com"
		if key := mustClient(t, opts).ConfirmKey(); key != nil {
			t.Errorf("%s: ConfirmKey = %x, want none", name, key)
		}
	}
}

// TestClient_ProcessConfirmKey: the key is an HMAC under the process's key of
// the server's URL, however it is spelled, and of every part of the
// credential, each in its place. The value was computed with Python's hmac.
func TestClient_ProcessConfirmKey(t *testing.T) {
	process := []byte("a key of this process")
	key := func(opts arcane.Options) string {
		return hex.EncodeToString(mustClient(t, opts).ProcessConfirmKey(process))
	}
	base := arcane.Options{BaseURL: "http://arcane.example.com", APIKey: "static", Username: "u", Password: "p"}
	const want = "b63a63fb4baae8c512105c0a1f05c87aa0ccc57dc6b4df80d1d23c920cacdce4"
	if got := key(base); got != want {
		t.Fatalf("ProcessConfirmKey = %s, want %s", got, want)
	}
	spelled := base
	spelled.BaseURL += "/api/"
	if got := key(spelled); got != want {
		t.Errorf("the same server spelled another way has another key: %s", got)
	}
	if got := hex.EncodeToString(mustClient(t, base).ProcessConfirmKey([]byte("another process"))); got == want {
		t.Error("another process has the same key")
	}
	for name, change := range map[string]func(*arcane.Options){
		"server":   func(o *arcane.Options) { o.BaseURL = "http://other.example.com" },
		"API key":  func(o *arcane.Options) { o.APIKey = "other" },
		"username": func(o *arcane.Options) { o.Username = "v" },
		"password": func(o *arcane.Options) { o.Password = "q" },
		"swapped":  func(o *arcane.Options) { o.Username, o.Password = o.Password, o.Username },
	} {
		changed := base
		change(&changed)
		if key(changed) == want {
			t.Errorf("another %s has the same key", name)
		}
	}
}
