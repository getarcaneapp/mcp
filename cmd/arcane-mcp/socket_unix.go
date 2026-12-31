// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

//go:build !windows

package main

import "syscall"

// umask sets the umask of the process and returns the one it had.
var umask = syscall.Umask
