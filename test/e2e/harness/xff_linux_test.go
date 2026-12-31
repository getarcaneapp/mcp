// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

//go:build linux

package harness

import (
	"net/http"
	"strings"
	"syscall"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/testutil/netfixture"
)

// The proxy's connection to Arcane asks whether the other side is still
// there after 30 seconds of silence, so a quiet stream whose Arcane died
// ends. Linux tells what the socket was set to.
func TestXFFProxy_KeepAlive(t *testing.T) {
	backend := netfixture.NewServer(t, http.NotFoundHandler())
	conn, err := xffProxyTo(t, backend.URL).tr.DialContext(guard(t), "tcp", strings.TrimPrefix(backend.URL, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	socket, ok := conn.(syscall.Conn)
	if !ok {
		t.Fatalf("the connection is a %T", conn)
	}
	raw, err := socket.SyscallConn()
	if err != nil {
		t.Fatal(err)
	}
	var idle int
	var optErr error
	if err = raw.Control(func(fd uintptr) {
		idle, optErr = syscall.GetsockoptInt(int(fd), syscall.IPPROTO_TCP, syscall.TCP_KEEPIDLE)
	}); err != nil || optErr != nil {
		t.Fatal(err, optErr)
	}
	if idle != 30 {
		t.Errorf("the first keep-alive probe goes out after %d seconds, want 30", idle)
	}
}
