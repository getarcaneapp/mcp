// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

//go:build !windows

package harness

import "os"

// exeSuffix ends the name of a program: nothing but on Windows.
const exeSuffix = ""

// executable reports whether the file may be run: it has an execute bit.
func executable(_ string, info os.FileInfo) bool { return info.Mode().Perm()&0o111 != 0 }
