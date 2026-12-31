// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

package release

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/releasetargets"
)

// TestReleaseTargets_Table_SameAsTheNPMBuilder holds the one Go table of the
// six platforms, which build-pypi, build-nuget and verify-published read, to
// the only other one: build-npm.mjs's, in its order.
func TestReleaseTargets_Table_SameAsTheNPMBuilder(t *testing.T) {
	npm, err := os.ReadFile(filepath.Join(root, "scripts", "build-npm.mjs"))
	if err != nil {
		t.Fatal(err)
	}
	var has, want [][2]string
	for _, m := range regexp.MustCompile(`\{ key: "([a-z0-9-]+)", .*asset: "([a-z0-9.-]+)"`).FindAllStringSubmatch(string(npm), -1) {
		has = append(has, [2]string{m[2], m[1]})
	}
	for _, target := range releasetargets.All() {
		want = append(want, [2]string{target.Asset, target.NPM})
	}
	if len(want) != 6 || !slices.Equal(has, want) {
		t.Errorf("build-npm.mjs has %q, internal/releasetargets %q", has, want)
	}
}
