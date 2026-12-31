// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

package harness

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"fmt"
	"maps"
	"math/big"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/arcane-mcp/v3/internal/surfacecall"
)

// What the live HTTP mode scenarios need beyond the launcher: the
// binary itself, to start a server per mode with settings of its own; a TLS
// listener, which StartHTTP (plain HTTP health checks) cannot wait for; and
// a client session with a transport and retry policy of the test's choice.

// Binary is the arcane-mcp binary the launcher starts.
func (l *Launcher) Binary() string { return l.bin }

// Workdir is the launcher's temporary directory, a working directory with
// no .env for the processes a scenario starts itself.
func (l *Launcher) Workdir() string { return l.dir }

// SelfSigned writes a self-signed certificate for 127.0.0.1 and localhost
// and its key into dir, and returns their paths and a pool that trusts it.
func SelfSigned(dir string) (certFile, keyFile string, pool *x509.CertPool, err error) {
	seed := make([]byte, ed25519.SeedSize)
	_, _ = rand.Read(seed) // never fails
	key := ed25519.NewKeyFromSeed(seed)
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(time.Now().UnixNano()), Subject: pkix.Name{CommonName: "arcane-mcp-e2e"},
		DNSNames: []string{"localhost"}, IPAddresses: []net.IP{net.IPv4(127, 0, 0, 1)},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(24 * time.Hour),
	}
	der, certErr := x509.CreateCertificate(rand.Reader, tmpl, tmpl, key.Public(), key)
	keyDER, keyErr := x509.MarshalPKCS8PrivateKey(key)
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER})
	certFile, keyFile = filepath.Join(dir, "cert.pem"), filepath.Join(dir, "key.pem")
	err = errors.Join(certErr, keyErr, os.WriteFile(certFile, certPEM, 0o600), os.WriteFile(keyFile, keyPEM, 0o600))
	if err != nil {
		return "", "", nil, fmt.Errorf("self-signed certificate: %w", err)
	}
	pool = x509.NewCertPool()
	pool.AppendCertsFromPEM(certPEM)
	return certFile, keyFile, pool, nil
}

// TLSClient is an HTTP client that trusts pool, TLS 1.2 at least.
func TLSClient(pool *x509.CertPool) *http.Client {
	return &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}}}
}

// StartHTTPS starts bin serving HTTPS on a free loopback port with the
// certificate and key (ARCANE_MCP_HTTP_ADDR, ARCANE_MCP_HTTP_TLS_CERT and
// _KEY are set on cfg) and waits until /healthz answers over TLS through
// client.
func StartHTTPS(ctx context.Context, bin, workdir string, cfg ServerConfig, certFile, keyFile string, client *http.Client) (*Process, error) {
	addr, err := FreeAddr(ctx)
	if err != nil {
		return nil, err
	}
	extra := map[string]string{"ARCANE_MCP_HTTP_ADDR": addr, "ARCANE_MCP_HTTP_TLS_CERT": certFile, "ARCANE_MCP_HTTP_TLS_KEY": keyFile}
	maps.Copy(extra, cfg.Extra)
	cfg.Extra = extra
	cmd := exec.Command(bin) //nolint:noctx // the binary under test, stopped by Process.Stop
	cmd.Dir = workdir
	cmd.Env = cfg.Environ()
	p := &Process{URL: "https://" + addr + "/mcp", Base: "https://" + addr, cmd: cmd, stderr: &SyncBuffer{}, done: make(chan struct{})}
	cmd.Stderr = p.stderr
	cmd.Stdout = p.stderr
	PrepareForTermination(cmd)
	DieWithParent(cmd)
	if err = cmd.Start(); err != nil {
		return nil, fmt.Errorf("start arcane-mcp: %w", err)
	}
	go func() {
		p.err = cmd.Wait()
		close(p.done)
	}()
	if healthErr := awaitHealthy(ctx, p, client); healthErr != nil {
		return nil, healthErr
	}
	return p, nil
}

// awaitHealthy polls p's /healthz through client until it answers 200, the
// process exits or ctx ends.
func awaitHealthy(ctx context.Context, p *Process, client *http.Client) error {
	for {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, p.Base+"/healthz", http.NoBody)
		if err != nil {
			_ = p.Stop(time.Second)
			return fmt.Errorf("healthz request: %w", err)
		}
		if resp, doErr := client.Do(req); doErr == nil {
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return nil
			}
		}
		select {
		case <-p.done:
			return fmt.Errorf("arcane-mcp exited before serving (%w); stderr:\n%s", p.err, p.Stderr())
		case <-ctx.Done():
			_ = p.Stop(time.Second)
			return fmt.Errorf("arcane-mcp not healthy on %s: %w; stderr:\n%s", p.Base, ctx.Err(), p.Stderr())
		case <-time.After(50 * time.Millisecond):
		}
	}
}

// HTTPSession configures ConnectHTTPSession.
type HTTPSession struct {
	// Header is sent on every request (credentials, X-Arcane-URL).
	Header http.Header
	// Base is the transport under the headers; nil is
	// http.DefaultTransport (a TLS transport for an HTTPS server).
	Base http.RoundTripper
	// MaxRetries is the SDK transport's; -1 never retries (a stateless
	// server answers 405 to the GET stream the SDK would otherwise retry).
	MaxRetries int
}

// ConnectHTTPSession opens an SDK client session on p for surface with s's
// transport. Close it with the RemoteCaller's Close.
func ConnectHTTPSession(ctx context.Context, p *Process, surface string, s HTTPSession) (*RemoteCaller, error) {
	base := s.Base
	if base == nil {
		base = http.DefaultTransport
	}
	transport := &mcp.StreamableClientTransport{
		Endpoint: p.URL, HTTPClient: &http.Client{Transport: headerTransport{header: s.Header, next: base}}, MaxRetries: s.MaxRetries,
	}
	cs, err := mcp.NewClient(clientImpl(), nil).Connect(ctx, transport, nil)
	if err != nil {
		return nil, fmt.Errorf("connect over HTTP: %w; stderr:\n%s", err, p.Stderr())
	}
	return &RemoteCaller{
		Caller: &surfacecall.Caller{Surface: surface, Session: cs},
		stderr: p.stderr,
		close: func() error {
			if closeErr := cs.Close(); closeErr != nil {
				return fmt.Errorf("close HTTP session: %w", closeErr)
			}
			return nil
		},
	}, nil
}
