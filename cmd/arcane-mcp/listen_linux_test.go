// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

package main

import (
	"os"
	"runtime"
	"syscall"
	"testing"
)

// nobody is a user that owns none of the test's files.
const nobody = 65534

// TestListenHTTP_AnotherUsersStaleSocket: a stale socket in a directory of
// another user stays, and the error says that it could not be removed. Only
// root can play the other user. TestListenHTTP_UnixSocketFailures has the case
// for everyone else, with a read-only directory.
func TestListenHTTP_AnotherUsersStaleSocket(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("only root can change its file system user")
	}
	dir := shortDir(t)
	path := staleSocket(t, dir)
	for file, mode := range map[string]os.FileMode{dir: 0o755, path: 0o777} {
		if err := os.Chmod(file, mode); err != nil {
			t.Fatal(err)
		}
	}
	asFileSystemUser(t, nobody, func() {
		assertNotServed(t.Context(), t, path, "removing the stale unix socket ")
	})
	if _, err := os.Lstat(path); err != nil {
		t.Errorf("the socket is gone: %v", err)
	}
}

// asFileSystemUser runs f with uid as the user the kernel checks file access
// for. Linux keeps it per thread, so no other test sees it.
func asFileSystemUser(t *testing.T, uid int, f func()) {
	t.Helper()
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := syscall.Setfsuid(uid); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := syscall.Setfsuid(0); err != nil {
			t.Error(err)
		}
	}()
	f()
}
