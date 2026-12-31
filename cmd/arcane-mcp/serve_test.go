// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/jmrplens/arcane-mcp/v3/internal/arcane"
	"github.com/jmrplens/arcane-mcp/v3/internal/config"
	"github.com/jmrplens/arcane-mcp/v3/internal/wiring"
)

// TestRealMain_HTTPS_ServesTheCertificate: with a certificate and key the
// listener speaks TLS with them, and the startup line says so.
func TestRealMain_HTTPS_ServesTheCertificate(t *testing.T) {
	certFile, keyFile := writeTestCert(t, t.TempDir(), "mcp.example.com")
	pemData, err := os.ReadFile(certFile)
	if err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	roots.AppendCertsFromPEM(pemData)
	isolate(t, map[string]string{"ARCANE_URL": newFakeArcane(t).srv.URL})
	var logs syncBuffer
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan int, 1)
	go func() {
		done <- realMain(ctx, []string{"--http", "127.0.0.1:0", "--http-tls-cert", certFile, "--http-tls-key", keyFile}, io.Discard, &logs, nil)
	}()
	line := regexp.MustCompile(`serving Streamable HTTP" addr=(127\.0\.0\.1:\d+) network=tcp tls=true `)
	var addr string
	waitUntil(t, func() bool {
		if m := line.FindStringSubmatch(logs.String()); m != nil {
			addr = m[1]
		}
		return addr != ""
	})
	client := &http.Client{Transport: &http.Transport{
		DisableKeepAlives: true,
		TLSClientConfig:   &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: roots, ServerName: "mcp.example.com"},
	}}
	if code := statusOf(t, client, "https://"+addr+"/healthz"); code != http.StatusOK {
		t.Errorf("/healthz over TLS: %d", code)
	}
	cancel()
	if code := exitCode(t, done); code != 0 {
		t.Fatalf("exit %d:\n%s", code, logs.String())
	}
}

// TestServeHTTP_RefusesBeforeItListens: what cannot be served is an error
// that names the setting at fault, and nothing is bound.
func TestServeHTTP_RefusesBeforeItListens(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing.pem")
	base := func(change func(*config.Config)) *config.Config {
		cfg := &config.Config{ArcaneURL: "http://arcane", HTTPAddr: filepath.Join(t.TempDir(), "never.sock")}
		change(cfg)
		return cfg
	}
	for _, tt := range []struct {
		name string
		cfg  *config.Config
		want string
	}{
		{"a certificate gone since the configuration loaded", base(func(c *config.Config) { c.HTTPTLSCert, c.HTTPTLSKey = missing, missing }), "serve HTTP: TLS certificate: stat certificate: "},
		{"an unknown authentication mode", base(func(c *config.Config) { c.HTTPAuth = "bogus" }), `serve HTTP: unknown HTTP authentication mode "bogus"`},
		{"networks endpoint mode cannot read", base(func(c *config.Config) { c.HTTPEndpoint, c.HTTPArcaneNetworks = true, []string{"nonsense"} }), "serve HTTP: endpoint mode: "},
	} {
		t.Run(tt.name, func(t *testing.T) {
			err := serveHTTP(t.Context(), tt.cfg, nil, wiring.Options{})
			if err == nil || !strings.HasPrefix(err.Error(), tt.want) {
				t.Fatalf("err = %v, want %q", err, tt.want)
			}
			if _, err = os.Lstat(tt.cfg.HTTPAddr); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("it listened: %v", err)
			}
		})
	}
}

// localListener is a TCP listener on loopback.
func localListener(t *testing.T) net.Listener {
	t.Helper()
	ln, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	return ln
}

// TestServeUntilDone_ABrokenListenerIsAFailure: a server whose listener
// breaks says so, while it serves and while it drains.
func TestServeUntilDone_ABrokenListenerIsAFailure(t *testing.T) {
	for _, draining := range []bool{false, true} {
		name := "while it serves"
		if draining {
			name = "while it drains"
		}
		t.Run(name, func(t *testing.T) {
			ln := localListener(t)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			breakIt := func() { _ = ln.Close() }
			marked := 0
			stop := httpStop{drain: time.Hour, markNotReady: func() { marked++; breakIt() }, grace: time.Hour}
			if draining {
				cancel()
			} else {
				breakIt()
			}
			err := serveUntilDone(ctx, newHTTPServer(http.NotFoundHandler()), ln, stop)
			if !errors.Is(err, net.ErrClosed) || !strings.HasPrefix(err.Error(), "serve HTTP: ") {
				t.Errorf("err = %v, want the listener's", err)
			}
			if (marked == 1) != draining {
				t.Errorf("marked not ready %d times", marked)
			}
		})
	}
}

// TestServeUntilDone_ARequestThatOutlivesTheGrace: a stopped server waits
// for a request in flight for its grace and no longer, and says that it left
// it.
func TestServeUntilDone_ARequestThatOutlivesTheGrace(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	srv := newHTTPServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		close(entered)
		<-release
	}))
	t.Cleanup(func() { _ = srv.Close() })
	defer close(release)
	ln := localListener(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- serveUntilDone(ctx, srv, ln, httpStop{markNotReady: func() { t.Error("drained without a delay") }, grace: 20 * time.Millisecond})
	}()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://"+ln.Addr().String(), http.NoBody)
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		if resp, doErr := http.DefaultClient.Do(req); doErr == nil {
			_ = resp.Body.Close()
		}
	}()
	<-entered
	cancel()
	select {
	case err = <-done:
		if !errors.Is(err, context.DeadlineExceeded) || !strings.HasPrefix(err.Error(), "shut down HTTP server: ") {
			t.Fatalf("err = %v", err)
		}
	case <-time.After(startupWait):
		t.Fatal("the request held the server past its grace")
	}
}

// TestKeyServers_Build_Refusals: no server is built for an instance that is
// not configured, nor in endpoint mode for a key whose check pinned no
// address.
func TestKeyServers_Build_Refusals(t *testing.T) {
	endpoint := endpointConfig("loopback")
	parts, err := newEndpointParts(endpoint, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		name string
		ks   *keyServers
		want string
	}{
		{"an instance that is not configured", &keyServers{cfg: &config.Config{}, byName: map[string]config.Instance{"home": {Name: "home"}}}, `no Arcane instance "http://lab"`},
		{"a key without a pinned address", &keyServers{cfg: endpoint, ep: parts}, "no recent key check pinned an address for this key: retry, and it is checked again"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			srv, buildErr := tt.ks.build("http://lab", "k")
			if srv != nil || buildErr == nil || buildErr.Error() != tt.want {
				t.Fatalf("build = %v, %v, want %q", srv, buildErr, tt.want)
			}
		})
	}
}

// addrless is a connection to something with no IP address.
type addrless struct{ net.Conn }

func (addrless) RemoteAddr() net.Addr { return &net.UnixAddr{Name: "@", Net: "unix"} }

// TestKeyCheck_AnAnswerFromNoAddress_RefusesTheKey: in endpoint mode a key
// is accepted only with the address that answered for it, since its server
// dials that address alone (D56).
func TestKeyCheck_AnAnswerFromNoAddress_RefusesTheKey(t *testing.T) {
	instance := newClientArcane(t, "k", "v3.5.0")
	for _, tt := range []struct {
		name string
		wrap func(net.Conn) net.Conn
		want string
	}{
		{"an address", func(c net.Conn) net.Conn { return c }, ""},
		{"none", func(c net.Conn) net.Conn { return addrless{c} }, "GET /api/auth/me answered from no address that can be pinned"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			tr := arcane.Trust{}.Transport()
			tr.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
				c, err := (&net.Dialer{}).DialContext(ctx, network, addr)
				if err != nil {
					return nil, err
				}
				return tt.wrap(c), nil
			}
			t.Cleanup(tr.CloseIdleConnections)
			pins := newPinStore(time.Hour)
			err := keyVerifier(endpointConfig("loopback"), tr, pins)(t.Context(), instance.srv.URL, "k")
			got := ""
			if err != nil {
				got = err.Error()
			}
			addr, pinned := pins.get(instance.srv.URL, "k")
			if got != tt.want || pinned != (tt.want == "") || (pinned && addr != netip.MustParseAddr("127.0.0.1")) {
				t.Fatalf("err = %q, pinned %v (%v)", got, pinned, addr)
			}
		})
	}
}
