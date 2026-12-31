// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

package faultfixture_test

import (
	"strings"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/inventory"
	"github.com/jmrplens/arcane-mcp/v3/internal/testutil/faultfixture"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/actioncatalog"
)

// Each fault breaks what it names with the error it announces, and is gone
// once the test that asked for it ends.
func TestFaults_BreakUntilTheTestEnds(t *testing.T) {
	for _, tt := range []struct {
		name  string
		fault func(*testing.T)
		load  func() error
		want  string
	}{
		{"catalog", faultfixture.Catalog, func() error {
			_, err := tools.BuildCatalog(actioncatalog.Options{})
			return err
		}, faultfixture.CatalogError},
		{"inventory", faultfixture.Inventory, func() error {
			_, err := inventory.Load()
			return err
		}, faultfixture.InventoryError},
	} {
		t.Run(tt.name, func(t *testing.T) {
			tt.fault(t)
			if err := tt.load(); err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("with the fault: %v, want %q", err, tt.want)
			}
		})
		if err := tt.load(); err != nil {
			t.Errorf("%s: the fault outlives its test: %v", tt.name, err)
		}
	}
}
