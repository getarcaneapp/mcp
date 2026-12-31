// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

//go:build windows

package harness

import (
	"os"
	"path/filepath"
	"strings"
)

// exeSuffix ends the name of a program.
const exeSuffix = ".exe"

// executable reports whether the file at path may be run: Windows keeps no
// execute bits, so by its name.
func executable(path string, _ os.FileInfo) bool {
	return strings.EqualFold(filepath.Ext(path), exeSuffix)
}
