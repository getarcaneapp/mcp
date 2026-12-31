// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

package harness

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"sync"
	"testing"
	"testing/synctest"
	"time"
)

// xffProxyTo is a proxy to an Arcane at rawURL that serves nothing yet. Made
// in a synctest bubble, all its clocks are the bubble's.
func xffProxyTo(t *testing.T, rawURL string) *XFFProxy {
	t.Helper()
	u, err := url.Parse(rawURL)
	if err != nil {
		t.Fatal(err)
	}
	return newXFFProxy(u)
}

// An Arcane that never answers a dial fails the request after 30 seconds.
// Here the dial waits for a name server that says nothing, which its timeout
// covers too.
func TestXFFProxy_DialTimeout(t *testing.T) {
	// The Go resolver makes the state it shares when it first needs a name
	// server: not in the bubble, or no lookup after this test could use it.
	// A name of the hosts file, such as localhost, needs none on Windows.
	noNetwork := func(context.Context, string, string) (net.Conn, error) { return nil, errors.New("no network") }
	_, _ = (&net.Resolver{PreferGo: true, Dial: noNetwork}).LookupHost(guard(t), "arcane.example.com")
	synctest.Test(t, func(t *testing.T) {
		release := make(chan struct{})
		defer close(release)
		original := net.DefaultResolver
		defer func() { net.DefaultResolver = original }()
		net.DefaultResolver = &net.Resolver{PreferGo: true, Dial: func(context.Context, string, string) (net.Conn, error) {
			<-release
			return nil, errors.New("no name server")
		}}
		ctx, cancel := context.WithTimeout(t.Context(), time.Hour)
		defer cancel()
		start := time.Now()
		conn, err := xffProxyTo(t, "http://arcane.example.com").tr.DialContext(ctx, "tcp", "arcane.example.com:80")
		if err == nil {
			_ = conn.Close()
		}
		var netErr net.Error
		if !errors.As(err, &netErr) || !netErr.Timeout() || time.Since(start) != 30*time.Second {
			t.Errorf("the dial ended with %v after %v, want a timeout after 30s", err, time.Since(start))
		}
	})
}

// pipeListener hands out the connections sent on it until it is closed.
type pipeListener chan net.Conn

func (l pipeListener) Accept() (net.Conn, error) {
	if c, ok := <-l; ok {
		return c, nil
	}
	return nil, net.ErrClosed
}

func (l pipeListener) Close() error {
	close(l)
	return nil
}

func (pipeListener) Addr() net.Addr { return &net.TCPAddr{} }

// A client that does not finish its request's headers is hung up on after
// 30 seconds.
func TestXFFProxy_ReadHeaderTimeout(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := xffProxyTo(t, "http://127.0.0.1:1")
		ln := make(pipeListener)
		go p.serve(ln)
		server, client := net.Pipe()
		defer func() { _ = client.Close() }()
		start := time.Now()
		if err := client.SetDeadline(start.Add(time.Hour)); err != nil {
			t.Fatal(err)
		}
		ln <- server
		if _, err := io.WriteString(client, "GET / HTTP/1.1\r\n"); err != nil {
			t.Fatal(err)
		}
		if _, err := client.Read(make([]byte, 1)); !errors.Is(err, io.EOF) || time.Since(start) != 30*time.Second {
			t.Errorf("the client reads %v after %v, want its connection closed after 30s", err, time.Since(start))
		}
		if err := p.Close(); err != nil {
			t.Error(err)
		}
	})
}

// flushRecorder counts the bytes of an answer written, and those of them
// that were flushed to the client.
type flushRecorder struct {
	http.ResponseWriter

	mu               sync.Mutex
	written, flushed int
}

func (r *flushRecorder) Write(b []byte) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.written += len(b)
	return len(b), nil
}

func (r *flushRecorder) Flush() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.flushed = r.written
}

// sent is how many bytes have reached the client.
func (r *flushRecorder) sent() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.flushed
}

// readFunc is an io.Reader of one function.
type readFunc func([]byte) (int, error)

func (f readFunc) Read(b []byte) (int, error) { return f(b) }

// Each part of an answer reaches the client before the proxy reads the next
// one, even of an answer whose length is known, which net/http's proxy would
// hold back. In the bubble no time passes between two reads, so a flush left
// to a timer would come too late.
func TestXFFProxy_FlushesEachPart(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const part = "a line\n"
		rec := &flushRecorder{ResponseWriter: httptest.NewRecorder()}
		reads := 0
		body := readFunc(func(b []byte) (int, error) {
			if got := rec.sent(); got != reads*len(part) {
				t.Errorf("%d bytes had reached the client before read %d, want %d", got, reads+1, reads*len(part))
			}
			if reads == 3 {
				return 0, io.EOF
			}
			reads++
			return copy(b, part), nil
		})
		p := xffProxyTo(t, "http://127.0.0.1:1")
		rp, ok := p.srv.Handler.(*httputil.ReverseProxy)
		if !ok {
			t.Fatalf("the proxy's handler is a %T", p.srv.Handler)
		}
		rp.Transport = roundTrip(func(*http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: http.StatusOK, ContentLength: int64(3 * len(part)), Body: io.NopCloser(body)}, nil
		})
		rp.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/api/logs", http.NoBody))
		if reads != 3 {
			t.Errorf("the proxy read %d parts, want 3", reads)
		}
	})
}
