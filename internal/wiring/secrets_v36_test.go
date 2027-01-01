// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

package wiring_test

import (
	"context"
	"encoding/json"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/config"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

// sftpHostKey is a server's public key: shown, since the person compares it
// with the server's own.
const sftpHostKey = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIE"

// v36SecretCalls are the calls of Arcane v3.6.0's remote destinations that
// carry a password, a private key or a Google sign-in, and what of each call
// the preview and the question show.
var v36SecretCalls = []struct {
	name, id string
	args     map[string]any
	asks     bool
	shows    []string
}{
	{"an SFTP password", "s3_destination.create", map[string]any{
		"name": "nas", "type": "sftp", "endpoint": "nas.example.com", "accessKeyId": "backup", "secretAccessKey": leakToken, "hostKey": sftpHostKey,
	}, false, []string{"sftp", "nas.example.com", "backup", sftpHostKey}},
	{"an SFTP private key", "s3_destination.test_configuration", map[string]any{
		"name": "nas", "type": "sftp", "endpoint": "nas.example.com", "accessKeyId": "backup",
		"secretAccessKey": "-----BEGIN OPENSSH PRIVATE KEY-----\n" + leakKey + "\n-----END OPENSSH PRIVATE KEY-----\n",
	}, false, []string{"sftp", "nas.example.com"}},
	{"a new host key", "s3_destination.update", map[string]any{
		"id": "d1", "hostKey": sftpHostKey, "secretAccessKey": leakToken,
	}, true, []string{"d1", sftpHostKey}},
	{"a Google credential", "s3_destination.update", map[string]any{
		"id": "d1", "secretAccessKey": `{"refreshToken":"` + leakToken + `"}`,
	}, true, []string{"d1"}},
	{"a Google sign-in", "s3_destination.authorize", map[string]any{
		"accessKeyId": "client.apps.googleusercontent.com", "secretAccessKey": leakToken, "deviceCode": leakKey,
	}, false, []string{"client.apps.googleusercontent.com"}},
}

// TestSecrets_V36Inputs: the safe-mode preview and the confirmation question
// hide the password, private key, device code and Google credential of a
// remote destination, and show the server, its host key and the client ID.
func TestSecrets_V36Inputs(t *testing.T) {
	cat := catalog(t)
	srv, calls := fakeArcane(t)
	for _, tc := range v36SecretCalls {
		t.Run(tc.name, func(t *testing.T) {
			spec := specOf(t, cat, tc.id)
			if got := spec.DestructiveFor(tc.args); got != tc.asks {
				t.Fatalf("destructive = %v, want %v", got, tc.asks)
			}
			before := len(*calls)
			res := toolutil.Dispatch(context.Background(), deps(t, srv.URL), toolutil.Policy{SafeMode: true}, toolutil.Call{Spec: spec, Args: maps.Clone(tc.args), Confirm: true})
			raw, err := json.Marshal(res)
			if err != nil {
				t.Fatal(err)
			}
			hidesSecrets(t, "preview", string(raw))
			showsAll(t, "preview", string(raw), tc.shows)
			if tc.asks {
				question := declinedQuestion(t, cat, deps(t, srv.URL), config.SurfaceDynamic, tc.id, tc.args)
				hidesSecrets(t, "question", question)
				showsAll(t, "question", question, tc.shows)
			}
			checkNoneReached(t, "a preview or a declined call", (*calls)[before:])
		})
	}
}

// showsAll: text, a preview or a question, holds every one of wants.
func showsAll(t *testing.T, what, text string, wants []string) {
	t.Helper()
	for _, want := range wants {
		if !strings.Contains(text, want) {
			t.Errorf("the %s lacks %q: %s", what, want, text)
		}
	}
}

// googleSignIn is Arcane's side of a Google Drive sign-in, which no test can
// finish against Google: the first call gets the codes, one with the device
// code "pending" the same code back, any other one the credential, and an
// unknown client Google's refusal. The answers are not wrapped in data
// (backend/internal/destination/handler.go authorize at v3.6.0).
func googleSignIn(t *testing.T) (srv *httptest.Server, bodies *[]string) {
	t.Helper()
	var seen []string
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, err := io.ReadAll(r.Body)
		if err != nil || r.Method != http.MethodPost || r.URL.Path != "/api/backups/s3/authorize" {
			t.Errorf("unexpected request %s %s (%v)", r.Method, r.URL.Path, err)
		}
		seen = append(seen, string(raw))
		var body map[string]string
		if unmarshalErr := json.Unmarshal(raw, &body); unmarshalErr != nil {
			t.Errorf("the body %s: %v", raw, unmarshalErr)
		}
		w.Header().Set("Content-Type", "application/json")
		switch {
		case body["accessKeyId"] != "client":
			w.Header().Set("Content-Type", "application/problem+json")
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"title":"Bad Request","status":400,"detail":"failed to start the Google Drive sign-in: oauth2: \"invalid_client\""}`))
		case body["deviceCode"] == "":
			_, _ = w.Write([]byte(`{"deviceCode":"pending","userCode":"ABCD-EFGH","verificationUrl":"https://www.google.com/device"}`))
		case body["deviceCode"] == "pending":
			_, _ = w.Write([]byte(`{"deviceCode":"pending"}`))
		default:
			_, _ = w.Write([]byte(`{"secretAccessKey":"{\"refreshToken\":\"made-up\"}"}`))
		}
	}))
	t.Cleanup(srv.Close)
	return srv, &seen
}

// TestAuthorize_Answers: s3_destination.authorize gives the model all it
// needs to go on, the codes, the pending device code and, unlike every other
// answer of the domain, the credential itself, which only s3_destination.
// create can store. It asks for no confirmation, and Google's refusal is
// shown.
func TestAuthorize_Answers(t *testing.T) {
	spec := specOf(t, catalog(t), "s3_destination.authorize")
	srv, bodies := googleSignIn(t)
	for _, tc := range []struct {
		name  string
		args  map[string]any
		want  map[string]any
		fails string
	}{
		{
			"started",
			map[string]any{"accessKeyId": "client", "secretAccessKey": "s"},
			map[string]any{"deviceCode": "pending", "userCode": "ABCD-EFGH", "verificationUrl": "https://www.google.com/device"},
			"",
		},
		{
			"not finished yet",
			map[string]any{"accessKeyId": "client", "secretAccessKey": "s", "deviceCode": "pending"},
			map[string]any{"deviceCode": "pending"},
			"",
		},
		{
			"finished",
			map[string]any{"accessKeyId": "client", "secretAccessKey": "s", "deviceCode": "done"},
			map[string]any{"secretAccessKey": `{"refreshToken":"made-up"}`},
			"",
		},
		{"refused", map[string]any{"accessKeyId": "other", "secretAccessKey": "s"}, nil, "failed to start the Google Drive sign-in"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			res := toolutil.Dispatch(context.Background(), deps(t, srv.URL), toolutil.Policy{}, toolutil.Call{Spec: spec, Args: maps.Clone(tc.args)})
			raw, err := json.Marshal(res)
			if err != nil {
				t.Fatal(err)
			}
			if res.IsError != (tc.fails != "") || !strings.Contains(string(raw), tc.fails) {
				t.Fatalf("the answer = %s, want an error with %q", raw, tc.fails)
			}
			if tc.fails == "" {
				checkAnswer(t, res.StructuredContent, tc.want)
			}
			var sent map[string]any
			if unmarshalErr := json.Unmarshal([]byte((*bodies)[len(*bodies)-1]), &sent); unmarshalErr != nil || !maps.Equal(sent, tc.args) {
				t.Errorf("Arcane got %v (%v), want %v", sent, unmarshalErr, tc.args)
			}
		})
	}
	before := len(*bodies)
	res := toolutil.Dispatch(context.Background(), deps(t, srv.URL), toolutil.Policy{}, toolutil.Call{Spec: spec, Args: map[string]any{"accessKeyId": "client", "secretAccessKey": ""}})
	if !res.IsError || len(*bodies) != before {
		t.Errorf("an empty client secret: error %v and %d requests, want a refusal before Arcane is asked", res.IsError, len(*bodies)-before)
	}
}

// checkAnswer: the structured answer holds want, and none of the other
// fields of a sign-in.
func checkAnswer(t *testing.T, structured any, want map[string]any) {
	t.Helper()
	raw, err := json.Marshal(structured)
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if unmarshalErr := json.Unmarshal(raw, &got); unmarshalErr != nil {
		t.Fatalf("the structured answer %s: %v", raw, unmarshalErr)
	}
	for _, field := range []string{"deviceCode", "userCode", "verificationUrl", "secretAccessKey"} {
		if got[field] != want[field] {
			t.Errorf("%s = %v, want %v in %s", field, got[field], want[field], raw)
		}
	}
}

// TestSecrets_V36Outputs: the answer of a test, of usage, delete and sync has
// no field for a secret, and authorize's has. The reads, create and update
// share the type of the request, whose secretAccessKey Arcane leaves out
// (ToDTO, checked live).
func TestSecrets_V36Outputs(t *testing.T) {
	cat := catalog(t)
	for id, want := range map[string]bool{
		"s3_destination.test": false, "s3_destination.test_configuration": false, "s3_destination.usage": false,
		"s3_destination.delete": false, "s3_destination.sync": false, "s3_destination.authorize": true,
	} {
		names := map[string]bool{}
		propertyNames(specOf(t, cat, id).OutputSchema, names)
		if len(names) == 0 {
			t.Errorf("%s has no output schema to check", id)
		}
		if names["secretAccessKey"] != want {
			t.Errorf("%s answers with secretAccessKey: %v, want %v", id, names["secretAccessKey"], want)
		}
	}
}
