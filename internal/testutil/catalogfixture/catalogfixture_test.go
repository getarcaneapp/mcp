// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

package catalogfixture_test

import (
	"strings"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/testutil/catalogfixture"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/actioncatalog"
)

// No catalog builds while the test that called Break runs, and the next one
// builds again.
func TestBreak_LastsUntilTheTestEnds(t *testing.T) {
	t.Run("broken", func(t *testing.T) {
		catalogfixture.Break(t)
		if _, err := tools.BuildCatalog(actioncatalog.Options{}); err == nil || !strings.HasPrefix(err.Error(), catalogfixture.Broken) {
			t.Errorf("BuildCatalog: %v, want an error starting with %q", err, catalogfixture.Broken)
		}
	})
	if _, err := tools.BuildCatalog(actioncatalog.Options{}); err != nil {
		t.Errorf("after the test: %v", err)
	}
}
