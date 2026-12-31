// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

// Package catalogfixture gives the tests of the commands that build the
// action catalog a catalog that does not build, as a hand-written text that
// breaks the help rules (D59) leaves it: what a command then says, and the
// status it exits with, is what its author sees.
package catalogfixture

import (
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

// parameter is a parameter no action takes, so the text Break gives it
// reaches no input schema.
const parameter = "noActionTakesThis"

// Broken is how the error of every catalog built after Break starts.
const Broken = "CommonParamDescriptions[" + parameter + "] "

// Break makes every catalog built until the test ends an error that starts
// with Broken. It is not safe in a test that runs in parallel with others.
func Break(tb testing.TB) {
	tb.Helper()
	toolutil.CommonParamDescriptions[parameter] = "Short"
	tb.Cleanup(func() { delete(toolutil.CommonParamDescriptions, parameter) })
}
