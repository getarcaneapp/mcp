// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

package estate

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/jmrplens/arcane-mcp/v3/internal/testutil/netfixture"
)

// envelopeRoute is a method of Client that reads an answer, the request it
// sends, how it names an answer it cannot use, and an answer whose envelope is
// right but lacks what the method is for ("" when it needs nothing).
type envelopeRoute struct {
	name    string
	call    func(ctx context.Context, c *Client) (any, error)
	zero    any
	request string
	prefix  string
	lacking string
	lacks   string
}

var envelopeRoutes = []envelopeRoute{
	{
		"Login", func(ctx context.Context, c *Client) (any, error) { return c.Login(ctx, "arcane", "pw") },
		LoginResult{},
		"POST /auth/login", "login: ", `{"status":"mfa_required"}`, `no token in answer (status "mfa_required")`,
	},
	{
		"CreateMyAPIKey", func(ctx context.Context, c *Client) (any, error) { return c.CreateMyAPIKey(ctx, "n", "") },
		CreatedAPIKey{},
		"POST /auth/me/apikeys", "create api key: ", `{"id":"i"}`, "answer has no id or key",
	},
	{
		"CreateEnvironment", func(ctx context.Context, c *Client) (any, error) { return c.CreateEnvironment(ctx, "edge") },
		Environment{},
		"POST /agents", `create environment "edge": `, `{"name":"edge"}`, "answer has no id",
	},
	{
		"CreateEnrollmentToken", func(ctx context.Context, c *Client) (any, error) { return c.CreateEnrollmentToken(ctx, "e/1") }, "",
		"POST /agents/e%2F1/deployment", "deployment snippets of environment e/1: ", `{"dockerRun":"docker run"}`, "answer has no enrollment token",
	},
	{
		"ListEnvironments", func(ctx context.Context, c *Client) (any, error) { return c.ListEnvironments(ctx) }, []Environment(nil),
		"GET /agents?limit=1000", "list environments: ", "", "",
	},
	{
		"GetEnvironment", func(ctx context.Context, c *Client) (any, error) { return c.GetEnvironment(ctx, "e/1") },
		Environment{},
		"GET /agents/e%2F1", "get environment e/1: ", "", "",
	},
	{
		"ContainersReachable", func(ctx context.Context, c *Client) (any, error) { return nil, c.ContainersReachable(ctx, "e/1") }, nil,
		"GET /agents/e%2F1/containers?limit=1", "list containers in environment e/1: ", "", "",
	},
}

// Every method gives back a refusal of Arcane as an APIError of its own
// request, and says what it was doing when the answer is not the one it
// needs. None gives a value with its error.
func TestClient_Methods_RefusalsAndUnusableAnswers(t *testing.T) {
	for _, r := range envelopeRoutes {
		t.Run(r.name, func(t *testing.T) {
			_, refused := newRecorder(t, http.StatusConflict, `{"title":"Conflict","detail":"not now"}`)
			checkClientError(t, r, refused, r.request+": http 409: not now")
			_, failed := newRecorder(t, http.StatusOK, `{"success":false}`)
			checkClientError(t, r, failed, r.prefix+"response has success=false")
			if r.lacking != "" {
				_, lacking := newRecorder(t, http.StatusOK, `{"success":true,"data":`+r.lacking+`}`)
				checkClientError(t, r, lacking, r.prefix+r.lacks)
			}
		})
	}
}

// checkClientError checks that r's method on c fails with the text want and
// gives nothing else.
func checkClientError(t *testing.T, r envelopeRoute, c *Client, want string) {
	t.Helper()
	got, err := r.call(t.Context(), c)
	if err == nil || err.Error() != want {
		t.Errorf("err = %v, want %q", err, want)
	}
	if fmt.Sprint(got) != fmt.Sprint(r.zero) {
		t.Errorf("a value came with the error: %+v", got)
	}
}

func TestClient_Version_Failures(t *testing.T) {
	for _, tt := range []struct {
		name   string
		status int
		body   string
		want   string
	}{
		{"refused", http.StatusNotFound, `{"title":"Not Found"}`, "GET /app/version: http 404: Not Found"},
		{"not JSON", http.StatusOK, "<html>", "decode app version: invalid character '<' looking for beginning of value"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			_, c := newRecorder(t, tt.status, tt.body)
			if got, err := c.Version(t.Context()); err == nil || err.Error() != tt.want || got != "" {
				t.Errorf("Version = %q, %v, want %q", got, err, tt.want)
			}
		})
	}
}

// A request that never gets a whole answer names its method and path, and
// the step that failed.
func TestClient_Do_NoAnswer(t *testing.T) {
	cut := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Length", "100")
		_, _ = io.WriteString(w, `{"success":`)
	}))
	t.Cleanup(cut.Close)
	for _, tt := range []struct {
		name string
		base string
		in   any
		want string
	}{
		{"a body JSON cannot carry", cut.URL, func() {}, "encode POST /x: json: unsupported type: func()"},
		{"a base that is no URL", "http://[", nil, "build POST /x: "},
		{"nobody listens", netfixture.DeadEndpoint(t), nil, "POST /x: "},
		{"an answer cut short", cut.URL, nil, "read POST /x: unexpected EOF"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			data, err := (&Client{BaseURL: tt.base}).do(t.Context(), http.MethodPost, "/x", tt.in)
			if err == nil || !strings.HasPrefix(err.Error(), tt.want) || data != nil {
				t.Errorf("do = %q, %v, want an error starting with %q", data, err, tt.want)
			}
		})
	}
}

// Load says which file it could not use.
func TestLoad_Failures_NameTheFile(t *testing.T) {
	dir := t.TempDir()
	if _, err := Load(filepath.Join(dir, "none.json")); !errors.Is(err, fs.ErrNotExist) || !strings.HasPrefix(err.Error(), "read estate: ") {
		t.Errorf("a missing file: %v", err)
	}
	path := filepath.Join(dir, "old.json")
	if err := os.WriteFile(path, []byte(`{"version":0,"managers":{}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if e, err := Load(path); err == nil || !strings.HasPrefix(err.Error(), path+": estate schema version 0, want 1") || e != nil {
		t.Errorf("an old file: %v, %v", e, err)
	}
}

// A secret file that cannot be put in its place leaves no copy of its
// content behind, and what was at the path stays.
func TestSave_CannotReplace_LeavesNothingBehind(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "none", "estate.json")
	if err := validEstate().Save(missing); !errors.Is(err, fs.ErrNotExist) || !strings.HasPrefix(err.Error(), "create temp file: ") {
		t.Errorf("no directory: %v", err)
	}

	dir := t.TempDir()
	taken := filepath.Join(dir, "estate.json")
	if err := os.MkdirAll(filepath.Join(taken, "inside"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := validEstate().Save(taken); err == nil || !strings.HasPrefix(err.Error(), "rename temp file: ") {
		t.Errorf("a directory at the path: %v", err)
	}
	checkOnlyEntry(t, dir, "estate.json")
}

// A write that fails keeps the file that was there and removes its own.
func TestWriteSecretFile_WriteFails_KeepsTheOldFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "secret")
	if err := os.WriteFile(path, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	full := errors.New("disk full")
	err := writeSecretFile(path, io.MultiReader(strings.NewReader("ne"), iotest.ErrReader(full)))
	if !errors.Is(err, full) || err.Error() != "write temp file: disk full" {
		t.Errorf("err = %v", err)
	}
	if data, readErr := os.ReadFile(path); readErr != nil || string(data) != "old" {
		t.Errorf("the file holds %q, %v, want what it held", data, readErr)
	}
	checkOnlyEntry(t, dir, "secret")
}

// checkOnlyEntry checks that dir holds name and nothing else.
func checkOnlyEntry(t *testing.T, dir, name string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 || entries[0].Name() != name {
		t.Errorf("%s holds %v, %v, want only %s", dir, entries, err, name)
	}
}

// refusing is the fake Arcane with one request, "METHOD /path", answered 409.
func refusing(t *testing.T, request string) string {
	t.Helper()
	fake := newFakeArcane()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method+" "+strings.TrimPrefix(r.URL.Path, "/api") == request {
			writeJSON(w, http.StatusConflict, map[string]any{"title": "Conflict"})
			return
		}
		fake.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

// A step of the registration that Arcane refuses stops it, with the manager
// and the request named, and gives no half of an estate.
func TestRegister_RefusedStep_NamesManagerAndRequest(t *testing.T) {
	for request, want := range map[string]string{
		"GET /app/version":              "manager a: GET /app/version: http 409: Conflict",
		"POST /auth/me/apikeys":         "manager a: POST /auth/me/apikeys: http 409: Conflict",
		"GET /agents":                   "manager a: GET /agents?limit=1000: http 409: Conflict",
		"POST /agents":                  "manager a: POST /agents: http 409: Conflict",
		"POST /agents/env-1/deployment": "manager a: POST /agents/env-1/deployment: http 409: Conflict",
	} {
		t.Run(request, func(t *testing.T) {
			e, tokens, err := Register(t.Context(), RegisterOptions{
				Managers: []ManagerTarget{{Name: ManagerA, BaseURL: refusing(t, request), Legs: DefaultAgentLegs}},
				Username: DefaultAdminUsername, Password: DefaultAdminPassword, APIKeyName: "e2e",
			})
			if err == nil || err.Error() != want || e != nil || tokens != nil {
				t.Errorf("Register = %v, %v, %v, want %q", e, tokens, err, want)
			}
		})
	}
}

// Options that cannot give a usable estate are refused.
func TestRegister_UnusableOptions(t *testing.T) {
	if e, tokens, err := Register(t.Context(), RegisterOptions{}); err == nil || err.Error() != "estate has no managers" || e != nil || tokens != nil {
		t.Errorf("no managers: %v, %v, %v", e, tokens, err)
	}
	srv := httptest.NewServer(newFakeArcane())
	t.Cleanup(srv.Close)
	_, _, err := Register(t.Context(), RegisterOptions{
		Managers: []ManagerTarget{{Name: ManagerA, BaseURL: srv.URL, Legs: []AgentLeg{
			{Role: RoleAgent, Name: "one", EnvVar: "SAME"}, {Role: RoleEdge, Name: "two", EnvVar: "SAME"},
		}}},
		Username: DefaultAdminUsername, Password: DefaultAdminPassword, APIKeyName: "e2e",
	})
	if err == nil || err.Error() != "agent token variable SAME used by two legs" {
		t.Errorf("one variable for two legs: %v", err)
	}
}

// localOnly is the estate of a manager at url with its own environment alone.
func localOnly(url string) *Estate {
	return &Estate{Version: SchemaVersion, Managers: map[string]Manager{
		ManagerA: {BaseURL: url, APIKey: "arc_test", Environments: map[string]string{RoleLocal: LocalEnvironmentID}},
	}}
}

// Settings Arcane refuses stop Await: the scans of the suite need them.
func TestAwait_SettingsRefused_NamesTheEnvironment(t *testing.T) {
	const want = "manager a: local environment: PATCH /agents/0/settings: http 409: Conflict"
	err := Await(t.Context(), localOnly(refusing(t, "PATCH /agents/0/settings")), AwaitOptions{Settings: Settings(false)})
	if err == nil || err.Error() != want {
		t.Errorf("Await = %v, want %q", err, want)
	}
}

// An environment that is online but whose daemon does not answer is not
// ready.
func TestEnvironmentReady_DaemonDoesNotAnswer(t *testing.T) {
	c := &Client{BaseURL: refusing(t, "GET /agents/0/containers"), APIKey: "arc_test"}
	ready, transport, err := environmentReady(t.Context(), c, LocalEnvironmentID)
	if ready || transport != "" || err == nil || err.Error() != "GET /agents/0/containers?limit=1: http 409: Conflict" {
		t.Errorf("environmentReady = %v, %q, %v", ready, transport, err)
	}
}

// A manager that does not answer may still come up: only a refused key ends
// the wait.
func TestEnvironmentReady_NobodyListens_IsRetried(t *testing.T) {
	ready, _, err := environmentReady(t.Context(), &Client{BaseURL: netfixture.DeadEndpoint(t)}, LocalEnvironmentID)
	if _, final := errors.AsType[permanentError](err); ready || err == nil || final {
		t.Errorf("environmentReady = %v, %v, want an error that is not final", ready, err)
	}
}

// A problem document may have a detail and no title.
func TestParseAPIError_DetailAlone(t *testing.T) {
	err := ParseAPIError("GET", "/x", http.StatusConflict, []byte(`{"detail":"in use"}`))
	if want := (APIError{Method: "GET", Path: "/x", Status: http.StatusConflict, Detail: "in use"}); *err != want || err.Error() != "GET /x: http 409: in use" {
		t.Errorf("ParseAPIError = %+v (%v), want %+v", *err, err, want)
	}
}

// An agent that reports an empty transport is ready, and nothing is said of
// how it connects.
func TestEnvironmentReady_NoTransportNamed(t *testing.T) {
	fake := newFakeArcane()
	yes, none := true, ""
	fake.envs["e"] = &Environment{ID: "e", Status: "online", Connected: &yes, AgentTransport: &none}
	srv := httptest.NewServer(fake)
	t.Cleanup(srv.Close)
	ready, transport, err := environmentReady(t.Context(), &Client{BaseURL: srv.URL, APIKey: fake.key}, "e")
	if !ready || transport != "" || err != nil {
		t.Errorf("environmentReady = %v, %q, %v, want it ready", ready, transport, err)
	}
}

// Permanent changes what Until does with an error, not what the error is.
func TestPermanent_KeepsTheError(t *testing.T) {
	err := Permanent(fmt.Errorf("listing: %w", fs.ErrPermission))
	if !errors.Is(err, fs.ErrPermission) || err.Error() != "listing: "+fs.ErrPermission.Error() {
		t.Errorf("Permanent = %v", err)
	}
}
