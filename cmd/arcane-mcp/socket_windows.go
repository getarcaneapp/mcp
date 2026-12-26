// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build windows

package main

// umask is nil: Windows has no umask (see withPrivateUmask).
var umask func(mask int) int
