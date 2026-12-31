// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

package arcane

import (
	"net"
	"syscall"
	"testing"
)

// TestDestinationPolicy_Transport_KeepAlive: its connections probe a silent
// peer after 30 idle seconds, as http.DefaultTransport's do (a net.Dialer
// that names no time waits 15).
func TestDestinationPolicy_Transport_KeepAlive(t *testing.T) {
	ln, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	conn, err := policy(t, "loopback").Transport().DialContext(t.Context(), "tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	tcp, ok := conn.(*net.TCPConn)
	if !ok {
		t.Fatalf("the transport dialed a %T", conn)
	}
	raw, err := tcp.SyscallConn()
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
		t.Fatalf("keep-alive probes start after %d seconds, want 30", idle)
	}
}
