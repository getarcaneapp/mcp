// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

package main

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/arcane-mcp/v3/internal/arcane"
	"github.com/jmrplens/arcane-mcp/v3/internal/config"
	"github.com/jmrplens/arcane-mcp/v3/internal/testutil/tlsfixture"
	"github.com/jmrplens/arcane-mcp/v3/internal/wiring"
)

func init() { configKeys = append(configKeys, "ARCANE_CA_CERT") }

// The trust of a server without ARCANE_CA_CERT, and with
// ARCANE_SKIP_TLS_VERIFY.
var (
	systemTrust    arcane.Trust
	anyCertificate = arcane.Trust{SkipVerify: true}
)

// newTLSArcane is an Arcane served over TLS with cert: its version, its
// health, the key check, the container list and a container's log.
func newTLSArcane(t *testing.T, cert *tlsfixture.Cert) *httptest.Server {
	t.Helper()
	return tlsfixture.NewServer(t, cert, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case answerVersion(t, w, r):
		case strings.HasSuffix(r.URL.Path, "/logs"):
			c, err := websocket.Accept(w, r, nil)
			if err != nil {
				t.Errorf("Accept: %v", err)
				return
			}
			_ = c.Write(r.Context(), websocket.MessageText, []byte(`{"level":"stdout","message":"over wss","timestamp":"2026-01-01T00:00:00Z"}`))
			_ = c.Close(websocket.StatusNormalClosure, "")
		case r.URL.Path == "/api/auth/me":
			_, _ = io.WriteString(w, `{"success":true,"data":{"id":"u1"}}`)
		default:
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"success":true,"data":[{"id":"c1"}]}`)
		}
	}))
}

// useArcane runs a request and a WebSocket stream on cs.
func useArcane(t *testing.T, cs *mcp.ClientSession) {
	t.Helper()
	if res := callList(t, cs); res.IsError {
		t.Errorf("container.list: %+v", res.Content[0])
	}
	res, err := cs.CallTool(t.Context(), &mcp.CallToolParams{
		Name: "arcane_execute_action", Arguments: map[string]any{"action": "container.logs", "params": map[string]any{"containerId": "c1"}},
	})
	if err != nil {
		t.Fatalf("container.logs: %v", err)
	}
	if text, ok := res.Content[0].(*mcp.TextContent); res.IsError || !ok || !strings.Contains(text.Text, "over wss") {
		t.Errorf("container.logs: %+v", res.Content[0])
	}
}

// httpTrustModes are the HTTP modes that connect to Arcane, each with two
// instances: the server's configuration and what a client of each sends.
func httpTrustModes(home, lab string) map[string]struct {
	cfg     *config.Config
	clients []http.Header
} {
	instances := []config.Instance{{Name: "home", URL: home, APIKey: "home-op", EnvironmentID: "0"}, {Name: "lab", URL: lab, EnvironmentID: "0"}}
	token := &config.Config{Timeout: 5 * time.Second, Instances: instances}
	apikey := apikeyConfig("")
	apikey.Instances = []config.Instance{{Name: "home", URL: home, EnvironmentID: "0"}, {Name: "lab", URL: lab, EnvironmentID: "0"}}
	return map[string]struct {
		cfg     *config.Config
		clients []http.Header
	}{
		"token mode": {token, []http.Header{
			{wiring.InstanceHeader: {"home"}}, {wiring.InstanceHeader: {"lab"}, wiring.CallerHeader: {"arc_bob"}},
		}},
		"apikey mode": {apikey, []http.Header{
			{wiring.InstanceHeader: {"home"}, "Authorization": {"Bearer arc_alice"}}, {wiring.InstanceHeader: {"lab"}, "Authorization": {"Bearer arc_bob"}},
		}},
		"endpoint mode": {endpointConfig("loopback"), []http.Header{
			{wiring.InstanceHeader: {home}, wiring.CallerHeader: {"arc_alice"}}, {wiring.InstanceHeader: {lab}, wiring.CallerHeader: {"arc_bob"}},
		}},
	}
}

// TestHTTPHandler_CACert_EveryModeAndInstance: in every HTTP mode, with
// ARCANE_CA_CERT holding one Arcane's self-signed certificate and the CA of
// the other's, the key check, the calls, their streams and /readyz reach
// both; without it none does.
func TestHTTPHandler_CACert_EveryModeAndInstance(t *testing.T) {
	self, ca := tlsfixture.New(t, tlsfixture.Options{}), tlsfixture.New(t, tlsfixture.Options{CA: true})
	home, lab := newTLSArcane(t, self), newTLSArcane(t, tlsfixture.New(t, tlsfixture.Options{Issuer: ca}))
	roots, err := arcane.RootsWith(slices.Concat(self.PEM(), ca.PEM()))
	if err != nil {
		t.Fatal(err)
	}
	for name, mode := range httpTrustModes(home.URL, lab.URL) {
		t.Run(name, func(t *testing.T) {
			setLogger(t, io.Discard)
			mode.cfg.ArcaneRoots = roots
			srv := httpServer(t, mode.cfg, wiring.Options{})
			for _, h := range mode.clients {
				cs, connErr := connectHTTP(t, srv.URL, h)
				if connErr != nil {
					t.Fatalf("%v: %v", h, connErr)
				}
				useArcane(t, cs)
			}
			if code, body := getReady(t, srv.URL); code != http.StatusOK || !strings.HasPrefix(body, "ready\n") {
				t.Errorf("/readyz: %d %q", code, body)
			}
		})
		t.Run(name+", without the file", func(t *testing.T) {
			setLogger(t, io.Discard)
			mode.cfg.ArcaneRoots = nil
			checkArcaneUntrusted(t, mode.cfg, mode.clients[1], name == "token mode")
		})
	}
}

// checkArcaneUntrusted fails if a server with cfg lets client reach an Arcane
// whose certificate it does not trust, or says it is ready. Token mode does
// not check the client's key when it connects (lateKeyCheck), so its first
// call is what fails there.
func checkArcaneUntrusted(t *testing.T, cfg *config.Config, client http.Header, lateKeyCheck bool) {
	t.Helper()
	srv := httpServer(t, cfg, wiring.Options{})
	cs, connErr := connectHTTP(t, srv.URL, client)
	if connErr == nil && !callList(t, cs).IsError {
		t.Error("a call reached an Arcane whose certificate is not trusted")
	}
	if connErr == nil && !lateKeyCheck {
		t.Error("a key was accepted by an Arcane whose certificate is not trusted")
	}
	if code, body := getReady(t, srv.URL); !cfg.HTTPEndpoint && code != http.StatusServiceUnavailable {
		t.Errorf("/readyz: %d %q", code, body)
	}
}

// getReady asks the server at base for /readyz.
func getReady(t *testing.T, base string) (code int, body string) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, base+"/readyz", http.NoBody)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode, string(b)
}

// TestReadiness_Trust: the readiness check and the version read refuse a
// certificate the file does not cover, and say only that Arcane is
// unreachable to the probe.
func TestReadiness_Trust(t *testing.T) {
	good, other := tlsfixture.New(t, tlsfixture.Options{}), tlsfixture.New(t, tlsfixture.Options{})
	named := tlsfixture.New(t, tlsfixture.Options{Name: "arcane.example.com"})
	old := tlsfixture.New(t, tlsfixture.Options{Expired: true})
	roots, err := arcane.RootsWith(slices.Concat(good.PEM(), named.PEM(), old.PEM()))
	if err != nil {
		t.Fatal(err)
	}
	file := arcane.Trust{Roots: roots}
	for _, tc := range []struct {
		name  string
		cert  *tlsfixture.Cert
		trust arcane.Trust
		ready bool
	}{
		{"in the file", good, file, true},
		{"not in the file", other, file, false},
		{"for another name", named, file, false},
		{"expired", old, file, false},
		{"no file", good, systemTrust, false},
		{"verification skipped", other, anyCertificate, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var logs bytes.Buffer
			setLogger(t, &logs)
			rd := newReadiness(newTLSArcane(t, tc.cert).URL, tc.trust, make(chan struct{}))
			code, body := probe(t, rd)
			known := rd.version.get(t.Context()).ArcaneVersion != ""
			if tc.ready {
				if code != http.StatusOK || !known {
					t.Errorf("%d %q, version known %v", code, body, known)
				}
				return
			}
			checkProbeRefused(t, code, body, known, logs.String())
		})
	}
}

// checkProbeRefused fails unless the probe's answer says only that Arcane is
// unreachable, its version is not known and the log names the certificate.
func checkProbeRefused(t *testing.T, code int, body string, known bool, logs string) {
	t.Helper()
	if code != http.StatusServiceUnavailable || body != "not ready: arcane is unreachable\n" || known {
		t.Errorf("%d %q, version known %v", code, body, known)
	}
	if !strings.Contains(logs, "certificate") {
		t.Errorf("the log does not say why: %s", logs)
	}
}

// TestRealMain_Stdio_CACert: the setting from the environment to the calls
// of a stdio session and its version read, and what a server without it
// says instead.
func TestRealMain_Stdio_CACert(t *testing.T) {
	cert := tlsfixture.New(t, tlsfixture.Options{})
	srv := newTLSArcane(t, cert)
	for _, tc := range []struct {
		name, key, value string
		works            bool
		log              string
	}{
		{"with the file", "ARCANE_CA_CERT", tlsfixture.File(t, cert.PEM()), true, "Arcane version matches the catalog"},
		{"skipped", "ARCANE_SKIP_TLS_VERIFY", "true", true, "level=WARN msg=\"ARCANE_SKIP_TLS_VERIFY is on, which is discouraged"},
		{"neither", "ARCANE_MCP_LOG_LEVEL", "debug", false, "could not read Arcane's version"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			isolate(t, map[string]string{"ARCANE_URL": srv.URL, "ARCANE_API_KEY": "arc_0123456789abcdef", tc.key: tc.value})
			st, ct := mcp.NewInMemoryTransports()
			errb := &syncBuffer{}
			setLogger(t, errb) // realMain replaces it, and the test puts it back
			done := make(chan int, 1)
			go func() { done <- realMain(context.Background(), nil, io.Discard, errb, st) }()
			cs, err := mcp.NewClient(&mcp.Implementation{Name: "t", Version: "t"}, nil).Connect(t.Context(), ct, nil)
			if err != nil {
				t.Fatalf("Connect: %v", err)
			}
			if tc.works {
				useArcane(t, cs)
			} else if text, isErr := execute(t, cs, "container.list"); !isErr || !strings.Contains(text, "Have this server trust it (ARCANE_CA_CERT") {
				t.Errorf("container.list: %s", text)
			}
			waitForLog(t, errb, tc.log)
			_ = cs.Close()
			if code := <-done; code != 0 {
				t.Errorf("code = %d", code)
			}
		})
	}
}

// waitForLog returns once logs holds want.
func waitForLog(t *testing.T, logs *syncBuffer, want string) {
	t.Helper()
	for deadline := time.Now().Add(startupWait); !strings.Contains(logs.String(), want); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("the log has no %q:\n%s", want, logs.String())
		}
	}
}

// TestRealMain_CACertUnusable_ExitsTwo: the server does not start on a file
// it cannot use.
func TestRealMain_CACertUnusable_ExitsTwo(t *testing.T) {
	isolate(t, map[string]string{
		"ARCANE_URL": "https://arcane.lan", "ARCANE_API_KEY": "arc_0123456789abcdef",
		"ARCANE_CA_CERT": tlsfixture.File(t, tlsfixture.New(t, tlsfixture.Options{}).KeyPEM(t)),
	})
	var errb bytes.Buffer
	if code := realMain(context.Background(), nil, io.Discard, &errb, nil); code != 2 || !strings.Contains(errb.String(), "it holds a private key") {
		t.Errorf("code = %d, stderr %q", code, errb.String())
	}
}
