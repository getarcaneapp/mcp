// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

package main

// process_test.go runs main itself, on a standard input, output and error of
// the test's own.

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

// startMain runs main with args and stdin (nil: an empty file) and returns
// the files it writes to and its exit code, sent once main returns.
func startMain(t *testing.T, stdin *os.File, args ...string) (stdout, stderr string, exit <-chan int) {
	t.Helper()
	dir := t.TempDir()
	create := func(name string) *os.File {
		f, err := os.Create(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = f.Close() })
		return f
	}
	if stdin == nil {
		stdin = create("stdin")
	}
	out, errOut := create("stdout"), create("stderr")

	savedArgs, savedExit, savedLog := os.Args, osExit, slog.Default()
	savedIn, savedOut, savedErr := os.Stdin, os.Stdout, os.Stderr
	t.Cleanup(func() {
		os.Args, osExit = savedArgs, savedExit
		os.Stdin, os.Stdout, os.Stderr = savedIn, savedOut, savedErr
		slog.SetDefault(savedLog)
	})
	done := make(chan int, 1)
	os.Args = append([]string{"arcane-mcp"}, args...)
	osExit = func(code int) { done <- code }
	os.Stdin, os.Stdout, os.Stderr = stdin, out, errOut
	go main()
	return out.Name(), errOut.Name(), done
}

// exitCode waits for main's exit code.
func exitCode(t *testing.T, exit <-chan int) int {
	t.Helper()
	select {
	case code := <-exit:
		return code
	case <-time.After(startupWait):
		t.Fatal("main did not end")
		return -1
	}
}

// stdioEnv isolates the test with a stdio server's configuration for the
// Arcane at url.
func stdioEnv(t *testing.T, url string) {
	t.Helper()
	isolate(t, map[string]string{"ARCANE_URL": url, "ARCANE_API_KEY": "k"})
}

// connectClient connects a client to a server over ct and closes it with the
// test.
func connectClient(t *testing.T, ct mcp.Transport) {
	t.Helper()
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "t", Version: "t"}, nil).Connect(t.Context(), ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cs.Close() })
}

// assertStops checks that main exits 0; logs is what it wrote to stderr.
func assertStops(t *testing.T, exit <-chan int, logs func() string) {
	t.Helper()
	if code := exitCode(t, exit); code != 0 {
		t.Fatalf("exit %d:\n%s", code, logs())
	}
}

// contentOf is the content of a file main wrote to.
func contentOf(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// TestMain_ExitStatusAndStreams: main hands the status to the process, and
// writes what was asked for to stdout and what went wrong to stderr.
func TestMain_ExitStatusAndStreams(t *testing.T) {
	for _, tt := range []struct {
		arg, stdout, stderr string
		code                int
	}{
		{"--version", "arcane-mcp ", "", 0},
		{"--no-such-flag", "", "no-such-flag", 2},
	} {
		t.Run(tt.arg, func(t *testing.T) {
			isolate(t, nil)
			stdout, stderr, exit := startMain(t, nil, tt.arg)
			if code := exitCode(t, exit); code != tt.code {
				t.Errorf("exit %d, want %d", code, tt.code)
			}
			for _, s := range []struct{ stream, got, want string }{
				{"stdout", contentOf(t, stdout), tt.stdout}, {"stderr", contentOf(t, stderr), tt.stderr},
			} {
				if !strings.Contains(s.got, s.want) || (s.got == "") != (s.want == "") {
					t.Errorf("%s = %q, want %q in it", s.stream, s.got, s.want)
				}
			}
		})
	}
}

// TestMain_Stdio_AnswersOnStdout: `arcane-mcp < requests` answers each
// request on stdout, one line each and nothing else, and exits 0 at the end
// of stdin.
func TestMain_Stdio_AnswersOnStdout(t *testing.T) {
	stdioEnv(t, newFakeArcane(t).srv.URL)
	requests := filepath.Join(t.TempDir(), "requests")
	if err := os.WriteFile(requests, []byte(eofInit+"\n"+eofNotified+"\n"+eofList+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	stdin, err := os.Open(requests)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = stdin.Close() })
	stdout, stderr, exit := startMain(t, stdin)
	assertStops(t, exit, func() string { return contentOf(t, stderr) })
	lines := strings.Split(strings.TrimSpace(contentOf(t, stdout)), "\n")
	if len(lines) != 2 || !strings.HasPrefix(lines[0], `{"jsonrpc":"2.0","id":1,"result":`) ||
		!strings.HasPrefix(lines[1], `{"jsonrpc":"2.0","id":2,"result":`) || !strings.Contains(lines[1], "c1") {
		t.Fatalf("stdout:\n%s", strings.Join(lines, "\n"))
	}
}

// TestMain_Stdio_UnreadableStdin_ExitsOne: a stdin that cannot be read (here
// a directory, `arcane-mcp < /`) is a failure, unlike one that ends.
func TestMain_Stdio_UnreadableStdin_ExitsOne(t *testing.T) {
	stdioEnv(t, newFakeArcane(t).srv.URL)
	dir, err := os.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = dir.Close() })
	stdout, stderr, exit := startMain(t, dir)
	if code := exitCode(t, exit); code != 1 {
		t.Errorf("exit %d, want 1", code)
	}
	if logs := contentOf(t, stderr); !strings.Contains(logs, `level=ERROR msg="arcane-mcp stopped" error="serve stdio: `) {
		t.Errorf("stderr:\n%s", logs)
	}
	if out := contentOf(t, stdout); out != "" {
		t.Errorf("stdout = %q", out)
	}
}

// TestMain_HTTP_SIGTERM_StopsAndExitsZero: the signal an orchestrator sends
// ends the server with status 0 and takes its socket away.
func TestMain_HTTP_SIGTERM_StopsAndExitsZero(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows has no POSIX signals: a process there can only be killed")
	}
	isolate(t, map[string]string{"ARCANE_URL": newFakeArcane(t).srv.URL})
	path := filepath.Join(shortDir(t), "term.sock")
	_, stderr, exit := startMain(t, nil, "--http", path)
	client := &http.Client{Transport: &http.Transport{DisableKeepAlives: true, DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", path)
	}}}
	// Only once the server answers is main sure to catch the signal, which
	// would end the test process otherwise.
	waitUntil(t, func() bool { return statusOf(t, client, "http://arcane-mcp/healthz") == http.StatusOK })
	self, err := os.FindProcess(os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	if err = self.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	assertStops(t, exit, func() string { return contentOf(t, stderr) })
	if _, err = os.Lstat(path); !os.IsNotExist(err) {
		t.Errorf("the socket is left: %v", err)
	}
}

// waitUntil polls cond until it holds, for at most startupWait.
func waitUntil(t *testing.T, cond func() bool) {
	t.Helper()
	for deadline := time.Now().Add(startupWait); !cond(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("it never happened")
		}
	}
}

// statusOf is the status url answers, 0 when nothing does.
func statusOf(t *testing.T, client *http.Client, url string) int {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, url, http.NoBody)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := client.Do(req)
	if err != nil {
		return 0
	}
	_ = resp.Body.Close()
	return resp.StatusCode
}

// TestRealMain_UnusableCatalog_ExitsOne: declarations that break their own
// rules stop the server, naming the one at fault.
func TestRealMain_UnusableCatalog_ExitsOne(t *testing.T) {
	const name = "notAParameter"
	toolutil.CommonParamDescriptions[name] = "short"
	t.Cleanup(func() { delete(toolutil.CommonParamDescriptions, name) })
	stdioEnv(t, "http://arcane")
	var errb syncBuffer
	if code := realMain(t.Context(), nil, io.Discard, &errb, nil); code != 1 {
		t.Errorf("exit %d, want 1", code)
	}
	if logs := errb.String(); !strings.Contains(logs, "CommonParamDescriptions["+name+"]") || strings.Contains(logs, "catalog built") {
		t.Errorf("stderr:\n%s", logs)
	}
}

// TestRealMain_Stdio_SignalWhileIdle_ExitsZero: a signal is how a server is
// stopped, so with nothing in flight it is no failure.
func TestRealMain_Stdio_SignalWhileIdle_ExitsZero(t *testing.T) {
	stdioEnv(t, newFakeArcane(t).srv.URL)
	st, ct := mcp.NewInMemoryTransports()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var errb syncBuffer
	done := make(chan int, 1)
	go func() { done <- realMain(ctx, nil, io.Discard, &errb, st) }()
	connectClient(t, ct)
	cancel()
	assertStops(t, done, errb.String)
	if logs := errb.String(); strings.Contains(logs, "level=ERROR") {
		t.Errorf("stderr:\n%s", logs)
	}
}

// slowToClose is a transport whose connection takes delay to close.
type slowToClose struct {
	mcp.Transport
	delay time.Duration
}

func (s slowToClose) Connect(ctx context.Context) (mcp.Connection, error) {
	c, err := s.Transport.Connect(ctx)
	return slowConnection{c, s.delay}, err
}

type slowConnection struct {
	mcp.Connection
	delay time.Duration
}

func (c slowConnection) Close() error {
	time.Sleep(c.delay)
	return c.Connection.Close()
}

// TestServeStdio_SessionEndsWithinTheGrace: a signaled server leaves as soon
// as its session has ended, without waiting for the rest of the grace.
func TestServeStdio_SessionEndsWithinTheGrace(t *testing.T) {
	st, ct := mcp.NewInMemoryTransports()
	server := mcp.NewServer(&mcp.Implementation{Name: "t", Version: "t"}, nil)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- serveStdio(ctx, server, slowToClose{st, 50 * time.Millisecond}, time.Hour) }()
	connectClient(t, ct)
	cancel()
	select {
	case err := <-done:
		// The SDK's own error, not the one for a call left in flight.
		if !errors.Is(err, context.Canceled) || strings.Contains(err.Error(), "in flight") {
			t.Fatalf("serveStdio = %v, want the cancellation alone", err)
		}
	case <-time.After(startupWait):
		t.Fatal("serveStdio waited for its whole grace")
	}
}
