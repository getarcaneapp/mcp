// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

package domaindocs_test

import (
	"errors"
	"io/fs"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/domaindocs"
)

// errUnlisted is what an unlistable file system answers.
var errUnlisted = errors.New("cannot list")

// unlistable is a file system whose files cannot be listed.
type unlistable struct{ fs.FS }

func (unlistable) Glob(string) ([]string, error) { return nil, errUnlisted }

// Overviews that cannot be listed give that error, not one per domain whose
// file seems to be missing.
func TestLoadOverviews_Unlistable(t *testing.T) {
	got, err := domaindocs.Load(unlistable{}, realCatalog(t))
	if got != nil || !errors.Is(err, errUnlisted) || err.Error() != "list domain overviews: cannot list" {
		t.Errorf("Load = %d overviews, %v", len(got), err)
	}
}
