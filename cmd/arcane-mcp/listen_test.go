// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

package main

import (
	"context"
	"io"
	"math"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/jmrplens/arcane-mcp/v3/internal/config"
)

// shortDir is a temporary directory for a unix socket, whose path must fit
// in sun_path: 104 bytes on macOS, 108 on Linux and Windows. t.TempDir()
// does not (macOS's $TMPDIR is /var/folders/<..>/T/, and the directory
// carries the test's name), so the directory is made directly in /tmp, or in
// the system temporary directory on Windows (C:\Users\<user>\AppData\Local\Temp).
func shortDir(t *testing.T) string {
	t.Helper()
	parent := "/tmp"
	if runtime.GOOS == "windows" {
		parent = os.TempDir() //nolint:usetesting // t.TempDir() is too long for a socket path (see above)
	}
	dir, err := os.MkdirTemp(parent, "amcp") //nolint:usetesting // t.TempDir() is too long for a socket path (see above)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return dir
}

func TestListenHTTP_UnixSocket(t *testing.T) {
	path := filepath.Join(shortDir(t), "mcp.sock")
	cfg := &config.Config{HTTPAddr: path}
	cfg.HTTPSocketMode = 0o640
	ln, cleanup, err := listenHTTP(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Lstat(path)
	if err != nil || info.Mode()&os.ModeSocket == 0 {
		t.Fatalf("%v %v", info, err)
	}
	// Windows has no permission bits (the socket takes the directory's ACL).
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o640 {
		t.Fatalf("mode %v", info.Mode())
	}
	// A second server on the same path is refused: the first answers.
	hs := &http.Server{Handler: http.NotFoundHandler(), ReadHeaderTimeout: time.Second}
	go func() { _ = hs.Serve(ln) }()
	if _, _, err = listenHTTP(t.Context(), &config.Config{HTTPAddr: "unix:" + path}); err == nil || !strings.Contains(err.Error(), "already served") {
		t.Fatalf("a live socket: %v", err)
	}
	_ = ln.Close()
	cleanup()
	if _, err = os.Lstat(path); !os.IsNotExist(err) {
		t.Fatalf("the socket is left: %v", err)
	}
	cleanup()
}

func TestListenHTTP_StaleSocketReplacedOtherFilesKept(t *testing.T) {
	dir := shortDir(t)
	stale := filepath.Join(dir, "stale.sock")
	// A socket file nobody answers on: listen, then close without unlinking.
	l, err := (&net.ListenConfig{}).Listen(t.Context(), "unix", stale)
	if err != nil {
		t.Fatal(err)
	}
	if ul, ok := l.(*net.UnixListener); ok {
		ul.SetUnlinkOnClose(false)
	}
	_ = l.Close()
	cfg := &config.Config{HTTPAddr: stale}
	cfg.HTTPSocketMode = 0o660
	ln, cleanup, err := listenHTTP(t.Context(), cfg)
	if err != nil {
		t.Fatalf("a stale socket: %v", err)
	}
	_ = ln.Close()
	// The listener unlinked its own socket: cleanup leaves a file that is at
	// the path since, and removes a socket.
	if err = os.WriteFile(stale, []byte("keep me"), 0o600); err != nil {
		t.Fatal(err)
	}
	cleanup()
	if b, readErr := os.ReadFile(stale); readErr != nil || string(b) != "keep me" {
		t.Fatalf("cleanup touched a file that is no socket: %q %v", b, readErr)
	}
	if err = os.Remove(stale); err != nil {
		t.Fatal(err)
	}
	if l, err = (&net.ListenConfig{}).Listen(t.Context(), "unix", stale); err != nil {
		t.Fatal(err)
	}
	if ul, ok := l.(*net.UnixListener); ok {
		ul.SetUnlinkOnClose(false)
	}
	_ = l.Close()
	cleanup()
	if _, err = os.Lstat(stale); !os.IsNotExist(err) {
		t.Fatalf("cleanup left the socket: %v", err)
	}

	regular := filepath.Join(dir, "file")
	if err = os.WriteFile(regular, []byte("keep me"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err = listenHTTP(t.Context(), &config.Config{HTTPAddr: regular}); err == nil || !strings.Contains(err.Error(), "is not a socket") {
		t.Fatalf("a regular file: %v", err)
	}
	if b, _ := os.ReadFile(regular); string(b) != "keep me" {
		t.Fatal("the regular file was touched")
	}
	if _, _, err = listenHTTP(t.Context(), &config.Config{HTTPAddr: filepath.Join(dir, "missing", "x.sock")}); err == nil {
		t.Fatal("a socket in a directory that does not exist")
	}
	if _, _, err = listenHTTP(t.Context(), &config.Config{HTTPAddr: "127.0.0.1:-1"}); err == nil {
		t.Fatal("a bad TCP address")
	}
}

// staleSocket leaves a socket file nobody answers on in dir.
func staleSocket(t *testing.T, dir string) string {
	t.Helper()
	path := filepath.Join(dir, "stale.sock")
	l, err := (&net.ListenConfig{}).Listen(t.Context(), "unix", path)
	if err != nil {
		t.Fatal(err)
	}
	if ul, ok := l.(*net.UnixListener); ok {
		ul.SetUnlinkOnClose(false)
	}
	_ = l.Close()
	return path
}

// TestListenHTTP_UnixSocketFailures: a socket that cannot be put in place is
// an error that names it, and what is already there stays.
func TestListenHTTP_UnixSocketFailures(t *testing.T) {
	ended, end := context.WithCancel(context.Background())
	end()
	for _, tt := range []struct {
		name string
		ctx  context.Context
		path func(t *testing.T, dir string) string
		want string
		// kept is whether path names a file that must stay.
		kept bool
	}{
		{"below a file", t.Context(), socketBelowAFile, "unix socket ", false},
		{"stopped while it checks an old socket", ended, staleSocket, "exists and cannot be checked. Remove it if no server uses it: ", true},
		{"an old socket that cannot be removed", t.Context(), lockedStaleSocket, "removing the stale unix socket ", true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			path := tt.path(t, shortDir(t))
			assertNotServed(tt.ctx, t, path, tt.want)
			if _, err := os.Lstat(path); (err == nil) != tt.kept {
				t.Errorf("the file at the path: %v, want it kept %v", err, tt.kept)
			}
		})
	}
}

// assertNotServed checks that listenHTTP refuses the unix socket path with
// an error that holds want and the path.
func assertNotServed(ctx context.Context, t *testing.T, path, want string) {
	t.Helper()
	ln, _, err := listenHTTP(ctx, &config.Config{HTTPAddr: "unix:" + path, HTTPSocketMode: 0o600})
	if err == nil {
		_ = ln.Close()
		t.Fatal("it listened")
	}
	for _, part := range []string{"serve HTTP: ", want, strconv.Quote(path)} {
		if !strings.Contains(err.Error(), part) {
			t.Errorf("err = %v, want %q in it", err, part)
		}
	}
}

// socketBelowAFile is a path that cannot exist: its parent is a file.
func socketBelowAFile(t *testing.T, dir string) string {
	t.Helper()
	file := filepath.Join(dir, "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	return filepath.Join(file, "mcp.sock")
}

// lockedStaleSocket is a stale socket in a directory nothing can be removed
// from.
func lockedStaleSocket(t *testing.T, dir string) string {
	t.Helper()
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("a read-only directory stops neither root nor Windows from removing a file in it")
	}
	path := staleSocket(t, dir)
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	return path
}

// TestWithPrivateUmask: a file made inside is its owner's alone, one made
// after is not, and a system without a umask (Windows) runs the function all
// the same.
func TestWithPrivateUmask(t *testing.T) {
	create := func(t *testing.T, private bool) os.FileMode {
		t.Helper()
		path := filepath.Join(t.TempDir(), "file")
		var err error
		write := func() { err = os.WriteFile(path, nil, 0o644) }
		if private {
			withPrivateUmask(write)
		} else {
			write()
		}
		if err != nil {
			t.Fatal(err)
		}
		info, err := os.Stat(path)
		if err != nil {
			t.Fatalf("the function did not run: %v", err)
		}
		return info.Mode().Perm()
	}
	usual := create(t, false)
	if mode := create(t, true); runtime.GOOS != "windows" && mode != 0o600 {
		t.Errorf("mode %v inside, want 0600", mode)
	}
	if mode := create(t, false); mode != usual {
		t.Errorf("mode %v after, want %v as before", mode, usual)
	}
	system := umask
	t.Cleanup(func() { umask = system })
	umask = nil
	if mode := create(t, true); mode != usual {
		t.Errorf("mode %v without a umask, want %v", mode, usual)
	}
}

// TestListenHTTP_AbstractSocketRefused: a name in Linux's abstract namespace
// has no file, so it cannot be given ARCANE_MCP_HTTP_SOCKET_MODE and anyone
// on the host could use it. It does not stay bound either.
func TestListenHTTP_AbstractSocketRefused(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("only Linux has abstract sockets")
	}
	name := "@" + filepath.Base(shortDir(t))
	assertNotServed(t.Context(), t, name, "chmod ")
	ln, err := (&net.ListenConfig{}).Listen(t.Context(), "unix", name)
	if err != nil {
		t.Fatalf("the name is still bound: %v", err)
	}
	_ = ln.Close()
}

// TestIsConnRefused: only a refusal, with POSIX's number or Winsock's, says
// that nobody listens on a socket file.
func TestIsConnRefused(t *testing.T) {
	for _, tt := range []struct {
		err  error
		want bool
	}{
		{syscall.ECONNREFUSED, true},
		{syscall.Errno(10061), true},
		{syscall.EACCES, false},
		{context.DeadlineExceeded, false},
	} {
		if got := isConnRefused(&net.OpError{Op: "dial", Err: os.NewSyscallError("connect", tt.err)}); got != tt.want {
			t.Errorf("%v: %v, want %v", tt.err, got, tt.want)
		}
	}
}

func TestHealthHandler_PlainAndJSON(t *testing.T) {
	draining := make(chan struct{})
	cfg := &config.Config{
		Surface: "dynamic", APIKey: "arc_secret", HTTPToken: "tok_secret", Password: "pw_secret",
		Instances: []config.Instance{{Name: "home", URL: "https://nas.internal", APIKey: "arc_secret"}},
	}
	h := healthHandler(cfg, draining)
	get := func(url string, header map[string]string) (int, string, string) {
		t.Helper()
		req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, url, http.NoBody)
		for k, v := range header {
			req.Header.Set(k, v)
		}
		rec := httptest.NewRecorder()
		h(rec, req)
		return rec.Code, rec.Header().Get("Content-Type"), rec.Body.String()
	}
	for _, accept := range []string{"", "application/json, text/event-stream", "text/plain", "application/json;;"} {
		if code, _, body := get("/healthz", map[string]string{"Accept": accept}); code != http.StatusOK || body != "ok\n" {
			t.Fatalf("plain with Accept %q: %d %q", accept, code, body)
		}
	}
	digest := configDigest(cfg)
	for _, tc := range []struct {
		url    string
		header map[string]string
	}{{"/healthz?format=json", nil}, {"/healthz", map[string]string{"Accept": "application/json; charset=utf-8"}}} {
		code, ct, body := get(tc.url, tc.header)
		if code != http.StatusOK || ct != "application/json" || !strings.Contains(body, `"configDigest":"`+digest+`"`) || !strings.Contains(body, `"draining":false`) {
			t.Fatalf("json: %d %q %q", code, ct, body)
		}
		checkNamesNoSecret(t, body)
	}
	close(draining)
	if _, _, body := get("/healthz?format=json", nil); !strings.Contains(body, `"draining":true`) {
		t.Fatalf("draining: %q", body)
	}
	checkDigestFollowsSettings(t, cfg, digest)
}

// TestConfigDigest_SameAsTheLastRelease: replicas of two releases started with
// the same settings show one digest, so a rolling upgrade does not look like a
// change of configuration. The value is v3.0.0's. A new digested setting
// changes it, and then the changelog says so.
func TestConfigDigest_SameAsTheLastRelease(t *testing.T) {
	cfg := &config.Config{
		Surface: "dynamic", APIKey: "arc_secret", ReadOnly: true, Exclude: []string{"swarm", "a <b> & c"},
		Timeout: 30 * time.Second, HTTPRateLimitRPS: 2.5, HTTPSocketMode: 0o660,
		Instances: []config.Instance{{Name: "home", URL: "https://nas.internal"}},
	}
	if got, want := configDigest(cfg), "d9f3bb873ca3"; got != want {
		t.Errorf("digest %q, want %q", got, want)
	}
}

// checkNamesNoSecret holds a health answer to naming neither a secret nor the
// host of an instance.
func checkNamesNoSecret(t *testing.T, body string) {
	t.Helper()
	for _, secret := range []string{"secret", "nas.internal"} {
		if strings.Contains(body, secret) {
			t.Fatalf("the answer names %q: %s", secret, body)
		}
	}
}

// checkDigestFollowsSettings holds cfg's digest to its length and to change
// with the settings, not with the secrets.
func checkDigestFollowsSettings(t *testing.T, cfg *config.Config, digest string) {
	t.Helper()
	if len(digest) != 12 {
		t.Fatalf("digest %q", digest)
	}
	other := *cfg
	other.APIKey, other.HTTPToken, other.Password = "arc_other", "tok_other", "pw_other"
	if configDigest(&other) != digest {
		t.Fatal("the digest depends on a secret's value")
	}
	seen := map[string]string{digest: "nothing changed"}
	for name, change := range map[string]func(*config.Config){
		"read-only":       func(c *config.Config) { c.ReadOnly = true },
		"no icons":        func(c *config.Config) { c.DisableIcons = true },
		"a certificate":   func(c *config.Config) { c.HTTPTLSCert = "cert.pem" },
		"no token":        func(c *config.Config) { c.HTTPToken = "" },
		"one exclusion":   func(c *config.Config) { c.Exclude = []string{"swarm image"} },
		"two exclusions":  func(c *config.Config) { c.Exclude = []string{"swarm", "image"} },
		"a rate limit":    func(c *config.Config) { c.HTTPRateLimitRPS = 1 },
		"an infinite one": func(c *config.Config) { c.HTTPRateLimitRPS = math.Inf(1) },
	} {
		other = *cfg
		change(&other)
		got := configDigest(&other)
		if same, dup := seen[got]; dup || len(got) != 12 {
			t.Errorf("%s: digest %q, as with %s", name, got, same)
		}
		seen[got] = name
	}
}

// TestServeHTTP_DrainDelay: on cancel (SIGTERM) /readyz answers 503 for the
// delay while the server still serves, then the server stops.
func TestServeHTTP_DrainDelay(t *testing.T) {
	var status atomic.Int32
	status.Store(http.StatusOK)
	arcane, _ := fakeHealth(t, &status)
	path := filepath.Join(shortDir(t), "drain.sock")
	isolate(t, map[string]string{"ARCANE_URL": arcane.URL, "ARCANE_MCP_HTTP_DRAIN_DELAY": "600ms"})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan int, 1)
	go func() { done <- realMain(ctx, []string{"--http", path}, io.Discard, io.Discard, nil) }()
	client := &http.Client{Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", path)
	}}}
	readyz := func() int {
		resp, err := client.Get("http://x/readyz") //nolint:noctx // a test against a local socket
		if err != nil {
			return 0
		}
		_ = resp.Body.Close()
		return resp.StatusCode
	}
	deadline := time.Now().Add(startupWait)
	for readyz() != http.StatusOK {
		if time.Now().After(deadline) {
			t.Fatal("never ready")
		}
		time.Sleep(20 * time.Millisecond)
	}
	start := time.Now()
	cancel()
	time.Sleep(100 * time.Millisecond)
	if code := readyz(); code != http.StatusServiceUnavailable {
		t.Fatalf("draining /readyz: %d", code)
	}
	if code := <-done; code != 0 {
		t.Fatalf("exit %d", code)
	}
	if took := time.Since(start); took < 500*time.Millisecond {
		t.Fatalf("stopped after %s, before the drain delay", took)
	}
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Fatalf("the socket is left: %v", err)
	}
}
