// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

package main

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net"
	"os"
	"syscall"
	"time"

	"github.com/jmrplens/arcane-mcp/v3/internal/config"
)

// staleSocketDial bounds the check that a socket left on disk is not served.
const staleSocketDial = 200 * time.Millisecond

// listenHTTP binds the HTTP listener: TCP for host:port, a unix socket for a
// path (ARCANE_MCP_HTTP_ADDR containing '/', or '\' on Windows, or starting
// with unix:). The second value removes the socket file, and is a no-op for
// TCP; the caller runs it once the server has stopped.
func listenHTTP(ctx context.Context, cfg *config.Config) (net.Listener, func(), error) {
	path, unix := config.IsUnixSocket(cfg.HTTPAddr)
	if !unix {
		ln, err := (&net.ListenConfig{}).Listen(ctx, "tcp", cfg.HTTPAddr)
		if err != nil {
			return nil, nil, fmt.Errorf("serve HTTP: %w", err)
		}
		return ln, func() { /* a TCP listener leaves no file behind */ }, nil
	}
	return listenUnix(ctx, path, cfg.HTTPSocketMode)
}

// listenUnix binds a unix socket at path with mode. A file already at path
// is replaced only when it is a socket nobody answers on (a stale one from a
// run that did not clean up); anything else (a regular file, a live server)
// stops the server rather than being removed. The socket is created with a
// umask that leaves no one but its owner access, then given mode, so there is
// no moment where it is wider than asked.
func listenUnix(ctx context.Context, path string, mode os.FileMode) (net.Listener, func(), error) {
	if err := clearStaleSocket(ctx, path); err != nil {
		return nil, nil, err
	}
	var ln net.Listener
	var err error
	withPrivateUmask(func() { ln, err = (&net.ListenConfig{}).Listen(ctx, "unix", path) })
	if err != nil {
		return nil, nil, fmt.Errorf("serve HTTP: unix socket %q: %w", path, err)
	}
	// The listener removes its file on Close, as net does with a socket it
	// created; the cleanup below covers a file left all the same.
	if err = os.Chmod(path, mode); err != nil {
		_ = ln.Close()
		return nil, nil, fmt.Errorf("serve HTTP: unix socket %q: %w", path, err)
	}
	cleanup := func() {
		if info, statErr := os.Lstat(path); statErr == nil && info.Mode()&fs.ModeSocket != 0 {
			_ = os.Remove(path)
		}
	}
	return ln, cleanup, nil
}

// withPrivateUmask runs f with a umask that gives files it creates no group
// or other permission. The umask is process-wide; this runs once, at startup,
// before anything else creates files. Windows has no umask, and a unix socket
// there takes the directory's permissions.
func withPrivateUmask(f func()) {
	if umask != nil {
		defer umask(umask(0o177))
	}
	f()
}

// clearStaleSocket removes a socket at path that no server answers on.
func clearStaleSocket(ctx context.Context, path string) error {
	info, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("serve HTTP: unix socket %q: %w", path, err)
	}
	if info.Mode()&fs.ModeSocket == 0 {
		return fmt.Errorf("serve HTTP: %q exists and is not a socket, refusing to replace it", path)
	}
	conn, err := (&net.Dialer{Timeout: staleSocketDial}).DialContext(ctx, "unix", path)
	if err == nil {
		_ = conn.Close()
		return fmt.Errorf("serve HTTP: unix socket %q is already served by another process", path)
	}
	if !isConnRefused(err) {
		return fmt.Errorf("serve HTTP: unix socket %q exists and cannot be checked. Remove it if no server uses it: %w", path, err)
	}
	if err = os.Remove(path); err != nil {
		return fmt.Errorf("serve HTTP: removing the stale unix socket %q: %w", path, err)
	}
	slog.Warn("removed a stale unix socket left by an earlier run", "path", path)
	return nil
}

// wsaeConnRefused is WSAECONNREFUSED, what Winsock returns for a socket file
// nobody listens on: on Windows syscall.ECONNREFUSED is a different, invented
// number. No other system has an error of this number.
const wsaeConnRefused = 10061

// isConnRefused reports whether a dial failed because nobody listens.
func isConnRefused(err error) bool {
	return errors.Is(err, syscall.ECONNREFUSED) || errors.Is(err, syscall.Errno(wsaeConnRefused))
}
