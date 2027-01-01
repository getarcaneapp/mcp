// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

package toolutil_test

import (
	"encoding/base64"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

// Public host keys made for this test, and what ssh-keygen -lf printed for
// each.
const (
	rsaHostKey     = "AAAAB3NzaC1yc2EAAAADAQABAAABgQCRWEXoM8Hiino7Pb+6bUTEBwU62vvBgXqDu4o7NfVqZc03fzRVnS+brZH2JXy1DNOHZyAxyT70Fcb3yJxagaVDj5gaEcNi00h15odE+37FqMhbEb8Vz97PEXXUgwCme+f2NZKUT2ofSBtozaFqdPjYbGGxhPHJk92DY7NYyDxTypxr/KQdndNq7fI0uiTgSgaocXMi09vRkNccAjdZ9Q84kkVISeXKKgkbRWplycHLtEq8hJ+UWobTcTuVy1ctMKHhrkrAe9gL9oep0Tt+HKWytEvOR7q5c6Sw+VZpt5Rkyr2f4aUdEovmyIz80dPxeLmW4L92gIjz3+N9BwaCO7XH3zn+8xM+IhAMeLfydgCNv7vQef+Sr4RrJQfAPQbB5jtf2q4dZqsSiIxduYC5OwEhlFmk+T+trQy6JwYQVYU2TtKgvZw2pnAYXzi/3OxvfMeDxUM+NUeH48FJLXAN1zzpoDGaIuMkQqDAUuwWS5miAAUzoWiCv0fn9o9WEl8aUv8="
	rsaShown       = "(ssh-rsa SHA256:RSOh9s3h8EnnJKK9o2AL/+tttpCg+jIAVqavfmGHwgo)"
	ecdsaHostKey   = "AAAAE2VjZHNhLXNoYTItbmlzdHAyNTYAAAAIbmlzdHAyNTYAAABBBPVvRorCzUShs8nqAOokFtRpW1pbfRponPS1mTFbitQW5NiycR34/6vPwzQoBJK3X2ozaVna3NEcUftcsCJZswg="
	ecdsaShown     = "(ecdsa-sha2-nistp256 SHA256:VGjd92xYzRzThaoLqGJLSl+sogTB2dUbkA4CRjuIZQg)"
	ed25519HostKey = "AAAAC3NzaC1lZDI1NTE5AAAAIMf5rVaumuJ+zVa0bCZOid1n4EdXd8Gr47j95+dyE2nS"
	ed25519Shown   = "(ssh-ed25519 SHA256:Y/SqUgewsUX8AecQPzEHOUikNvv4DtB5x1gI2qkdelk)"
)

// The question shows a host key as the fingerprint ssh-keygen prints, whole
// for every type, and never the fingerprint of a key other than the one
// Arcane takes from the line: a value with two keys, or with none, is shown
// as any other text.
func TestDispatch_Elicitation_HostKeyFingerprint(t *testing.T) {
	// A blob that names a longer type than it holds.
	wrongLength := base64.StdEncoding.EncodeToString([]byte("\x00\x00\x00\x0cssh-ed25519\x00\x00\x00\x20key"))
	tests := []struct{ name, value, want string }{
		{"rsa", "ssh-rsa " + rsaHostKey, rsaShown},
		{"ecdsa", "ecdsa-sha2-nistp256 " + ecdsaHostKey, ecdsaShown},
		{"ed25519", "ssh-ed25519 " + ed25519HostKey, ed25519Shown},
		{"a line of a .pub file", "ssh-ed25519 " + ed25519HostKey + " root@nas\n", ed25519Shown},
		{"a line of ssh-keyscan", "nas.example.com ssh-rsa " + rsaHostKey, rsaShown},
		{"the type the key names, not the one beside it", "ssh-rsa " + ed25519HostKey, ed25519Shown},
		{"two keys", "ssh-ed25519 " + ed25519HostKey + "\nssh-rsa " + rsaHostKey, "(633 bytes)"},
		{"one key twice", "ssh-ed25519 " + ed25519HostKey + " " + ed25519HostKey, `"ssh-ed25519 ` + ed25519HostKey + `..."`},
		{"another length", "ssh-ed25519 " + wrongLength, `"ssh-ed25519 ` + wrongLength + `"`},
		{"no key", "not a key", `"not a key"`},
		{"base64 of something else", "ssh-rsa bm90IGEga2V5", `"ssh-rsa bm90IGEga2V5"`},
		{"cleared", "", `""`},
		{"a private key by mistake", "-----BEGIN PRIVATE KEY-----\n" + strings.Repeat("QUJD", 60) + "\n-----END PRIVATE KEY-----\n", "(295 bytes)"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := questionFor(t, map[string]any{"projectId": "p", "hostKey": tt.value})
			if want := `, hostKey=` + tt.want + "?"; !strings.Contains(got, want) {
				t.Errorf("question = %q, want %q", got, want)
			}
		})
	}
}

// Only the argument hostKey is a host key: under another name the same text
// is shown as it was.
func TestDispatch_Elicitation_FingerprintOfHostKeyOnly(t *testing.T) {
	got := questionFor(t, map[string]any{"projectId": "p", "label": "ssh-rsa " + rsaHostKey})
	if !strings.Contains(got, "label=(552 bytes)?") {
		t.Errorf("question = %q, want the label as its size", got)
	}
}

// questionFor is the question a call with args asks.
func questionFor(t *testing.T, args map[string]any) string {
	t.Helper()
	var runs atomic.Int32
	spec := destructiveSpec(&runs)
	spec.InputSchema = map[string]any{"type": "object", "required": []any{"projectId"}, "properties": map[string]any{}}
	res := toolutil.Dispatch(t.Context(), &toolutil.Deps{}, toolutil.Policy{}, toolutil.Call{Spec: spec, Args: args, Request: mrtrRequest(nil, "")})
	q, ok := res.InputRequests["arcane_confirm"].(*mcp.ElicitParams)
	if !ok {
		t.Fatalf("no question: %+v", res)
	}
	return q.Message
}
