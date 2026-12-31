// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

package netfixture

import (
	"errors"
	"io"
	"net"
	"testing"
)

// queue is a net.Listener that hands out its connections and then says it
// is closed.
type queue struct {
	net.Listener
	conns []net.Conn
}

func (q *queue) Accept() (net.Conn, error) {
	if len(q.conns) == 0 {
		return nil, net.ErrClosed
	}
	c := q.conns[0]
	q.conns = q.conns[1:]
	return c, nil
}

// A dead listener closes a connection of any kind, not only a TCP one, and
// passes on the end of the listener it wraps.
func TestListener_Dead_ClosesAnyConnection(t *testing.T) {
	server, client := net.Pipe()
	l := &listener{Listener: &queue{conns: []net.Conn{server}}}
	l.dead.Store(true)
	c, err := l.Accept()
	if c != nil || !errors.Is(err, net.ErrClosed) {
		t.Fatalf("Accept = %v, %v, want the end of the listener", c, err)
	}
	if _, err = client.Read(make([]byte, 1)); !errors.Is(err, io.EOF) {
		t.Errorf("the client reads %v, want its connection closed", err)
	}
}
