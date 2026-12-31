// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

// Package faultfixture breaks the data the repository's commands are built
// from, for tests of what a command says and leaves when it cannot go on.
// Each function changes a package variable and restores it when the test
// ends, so a test that calls one does not run in parallel with another.
package faultfixture

import (
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/api"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

// parameter is the common parameter Catalog describes with nothing.
const parameter = "faultFixture"

// CatalogError is in the error of every catalog built after Catalog, and
// InventoryError in the one of every inventory loaded after Inventory.
const (
	CatalogError   = "CommonParamDescriptions[" + parameter + "] "
	InventoryError = "inventory: actions.yaml: "
)

// Catalog makes every catalog built until the test ends fail, with a common
// parameter description that says nothing.
func Catalog(t *testing.T) {
	t.Helper()
	toolutil.CommonParamDescriptions[parameter] = ""
	t.Cleanup(func() { delete(toolutil.CommonParamDescriptions, parameter) })
}

// Inventory makes every inventory loaded until the test ends fail, with an
// api/actions.yaml that is not YAML.
func Inventory(t *testing.T) {
	t.Helper()
	Actions(t, "[")
}

// Actions makes text the content of api/actions.yaml until the test ends.
func Actions(t *testing.T, text string) {
	t.Helper()
	kept := api.Actions
	api.Actions = []byte(text)
	t.Cleanup(func() { api.Actions = kept })
}
