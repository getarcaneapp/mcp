// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

// Package netfixture gives tests network endpoints that fail on purpose
// without giving their port back.
//
// A test that closes an httptest server to get an unreachable URL hands the
// port back to the kernel at once: a parallel test, or another package's
// test binary under `make cover`, can be given the same port and answer the
// request that was meant to fail. DeadEndpoint and Server.Stop keep the port
// bound for the whole test and close every connection before reading from
// it, so the request fails the same way every time. cmd/audit_closed_servers
// refuses the old pattern.
package netfixture

import (
	"bufio"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/coder/websocket"
)

// DeadEndpoint returns the base URL (http://127.0.0.1:port) of a loopback
// port that accepts connections and closes each one before reading it: a
// Server stopped before its first request. The port stays bound until the
// test ends.
func DeadEndpoint(tb testing.TB) string {
	tb.Helper()
	srv := NewServer(tb, http.NotFoundHandler())
	srv.Stop()
	return srv.URL
}

// Server is an httptest server that can be stopped without giving its port
// back: after Stop, every connection is closed before it is read, as on a
// DeadEndpoint, while URL stays valid.
type Server struct {
	*httptest.Server
	l *listener
}

// NewServer starts a Server for h; it is closed when the test ends.
func NewServer(tb testing.TB, h http.Handler) *Server {
	tb.Helper()
	srv := httptest.NewUnstartedServer(h)
	l := &listener{Listener: srv.Listener}
	srv.Listener = l
	srv.Start()
	tb.Cleanup(srv.Close)
	return &Server{Server: srv, l: l}
}

// Stop makes the server unreachable: its open connections are closed and
// every later one is closed before it is read. The port stays bound.
func (s *Server) Stop() {
	s.l.dead.Store(true)
	s.CloseClientConnections()
}

// ErrPlantedWrite is the error every write of a FailingWebSocket returns.
var ErrPlantedWrite = errors.New("netfixture: planted write failure")

// FailingWebSocket is an http.RoundTripper that accepts every WebSocket
// handshake (coder/websocket's own server side answers it) and hands the
// client a connection whose writes fail with ErrPlantedWrite and whose reads
// end at once: coder/websocket uses a 101 answer's body as the connection, so
// the first frame a handler writes after dialing fails, every time and
// without a server. A request that is no handshake gets that server side's
// refusal. Each request is sent on Requests when it is not nil.
type FailingWebSocket struct {
	Requests chan<- *http.Request
}

// RoundTrip answers r with an accepted upgrade.
func (f FailingWebSocket) RoundTrip(r *http.Request) (*http.Response, error) {
	if f.Requests != nil {
		f.Requests <- r
	}
	answer := upgradeRecorder{httptest.NewRecorder()}
	conn, err := websocket.Accept(answer, r, nil)
	resp := answer.Result()
	resp.Request = r
	if err == nil {
		_ = conn.CloseNow() // only its handshake was wanted
		resp.Body = failingConn{}
	}
	return resp, nil
}

// upgradeRecorder records the answer to a handshake, and gives the server
// side that wrote it a connection nobody is on.
type upgradeRecorder struct{ *httptest.ResponseRecorder }

// Hijack implements http.Hijacker.
func (upgradeRecorder) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	server, client := net.Pipe()
	_ = client.Close()
	return server, bufio.NewReadWriter(bufio.NewReader(server), bufio.NewWriter(server)), nil
}

// failingConn is the connection of a FailingWebSocket upgrade.
type failingConn struct{}

func (failingConn) Read([]byte) (int, error)  { return 0, io.EOF }
func (failingConn) Write([]byte) (int, error) { return 0, ErrPlantedWrite }
func (failingConn) Close() error              { return nil }

// listener closes each connection it accepts while dead, instead of
// returning it.
type listener struct {
	net.Listener
	dead atomic.Bool
}

// Accept returns the next connection, or closes it and waits for another
// while the listener is dead.
func (l *listener) Accept() (net.Conn, error) {
	for {
		c, err := l.Listener.Accept()
		if err != nil || !l.dead.Load() {
			return c, err //nolint:wrapcheck // http.Server inspects Accept errors by type (net.Error, net.ErrClosed)
		}
		if tc, ok := c.(*net.TCPConn); ok {
			// Reset rather than a clean close, so the client sees the
			// connection fail rather than an empty answer.
			_ = tc.SetLinger(0)
		}
		_ = c.Close()
	}
}
