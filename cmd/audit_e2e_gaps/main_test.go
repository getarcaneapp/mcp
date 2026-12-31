// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/cmd/audit_e2e_coverage/ledger"
	"github.com/jmrplens/arcane-mcp/v3/internal/surfacecall"
	"github.com/jmrplens/arcane-mcp/v3/internal/testutil/catalogfixture"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/actioncatalog"
)

// writeLedger writes a ledger in which every action except skip succeeded
// on every surface, and partial succeeded on the dynamic surface only.
func writeLedger(t *testing.T, dir string, skip []string, partial string) string {
	t.Helper()
	cat, err := tools.BuildCatalog(actioncatalog.Options{})
	if err != nil {
		t.Fatal(err)
	}
	skipped := map[string]bool{}
	for _, id := range skip {
		skipped[id] = true
	}
	v1 := map[string]map[string]entry{} // the version 1 ledger
	for _, s := range cat.Actions() {
		switch {
		case skipped[s.ID]:
		case s.ID == partial:
			v1[s.ID] = map[string]entry{"dynamic": {Calls: 1, Successes: 1}, "meta": {Calls: 1}}
		default:
			v1[s.ID] = map[string]entry{}
			for _, surface := range surfacecall.Surfaces {
				v1[s.ID][surface] = entry{Calls: 1, Successes: 1}
			}
		}
	}
	raw, err := json.Marshal(v1)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "ledger.json")
	if err = os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// entry is one cell of a version 1 ledger.
type entry struct {
	Calls     int `json:"calls"`
	Successes int `json:"successes"`
}

func writeFile(t *testing.T, dir, name, content string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestRealMain_Outcomes(t *testing.T) {
	dir := t.TempDir()
	full := writeLedger(t, dir, nil, "")
	gappy := writeLedger(t, t.TempDir(), []string{"container.delete", "image.tag"}, "volume.list")
	badJSON := writeFile(t, dir, "bad.json", "{")
	cat, err := tools.BuildCatalog(actioncatalog.Options{})
	if err != nil {
		t.Fatal(err)
	}
	n := cat.Len()
	tests := []struct {
		name     string
		args     []string
		wantCode int
		wantOut  []string
		wantErr  string
	}{
		{
			"everything covered",
			[]string{"-ledger", full, "-untested", filepath.Join(dir, "absent.yaml")},
			0,
			[]string{fmt.Sprintf("e2e coverage: %d/%d actions", n, n)},
			"",
		},
		{
			"covered but listed",
			[]string{"-ledger", full, "-untested", writeFile(t, dir, "u1.yaml", "untested:\n  - {id: container.list, reason: r}\n")},
			0,
			[]string{"note: container.list is covered but still listed as untested"},
			"",
		},
		{
			"gaps",
			[]string{"-ledger", gappy, "-untested", writeFile(t, dir, "u2.yaml", "untested:\n  - {id: image.tag, reason: needs a registry}\n")},
			1,
			[]string{"1 partial, 1 untestable (listed), 1 not exercised", "  partial: volume.list", "  missing: container.delete"},
			"2 actions lack live coverage",
		},
		{
			"gaps listed",
			[]string{"-list", "-ledger", gappy, "-untested", writeFile(t, dir, "u3.yaml", "untested:\n  - {id: image.tag, reason: needs a registry}\n")},
			1,
			[]string{"container.delete", "not exercised", "only on dynamic", "untested: needs a registry", "covered"},
			"lack live coverage",
		},
		{"missing ledger", []string{"-ledger", filepath.Join(dir, "nope.json")}, 1, nil, "read ledger (run make test-e2e first)"},
		{"bad ledger", []string{"-ledger", badJSON}, 1, nil, "decode ledger"},
		{"bad untested yaml", []string{"-ledger", full, "-untested", writeFile(t, dir, "bad.yaml", "untested: [")}, 1, nil, "decode "},
		{"unknown untested action", []string{"-ledger", full, "-untested", writeFile(t, dir, "u4.yaml", "untested:\n  - {id: ghost.get, reason: r}\n")}, 1, nil, `names "ghost.get", which is not a catalog action`},
		{"untested without reason", []string{"-ledger", full, "-untested", writeFile(t, dir, "u5.yaml", "untested:\n  - {id: image.tag, reason: ' '}\n")}, 1, nil, `"image.tag" has no reason`},
		{"bad flag", []string{"-nope"}, 2, nil, "flag provided but not defined"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var out, errb bytes.Buffer
			if code := realMain(tt.args, &out, &errb); code != tt.wantCode {
				t.Fatalf("code = %d, want %d\nstdout:%s\nstderr:%s", code, tt.wantCode, out.String(), errb.String())
			}
			checkStdoutHolds(t, out.String(), tt.wantOut)
			if tt.wantErr != "" && !strings.Contains(errb.String(), tt.wantErr) {
				t.Errorf("stderr = %q, want %q", errb.String(), tt.wantErr)
			}
		})
	}
}

// checkStdoutHolds reports each of wants that stdout does not hold.
func checkStdoutHolds(t *testing.T, stdout string, wants []string) {
	t.Helper()
	for _, w := range wants {
		if !strings.Contains(stdout, w) {
			t.Errorf("stdout lacks %q:\n%s", w, stdout)
		}
	}
}

func TestRealMain_Allow_AcceptsUnreachableActionsAndRejectsUnknownOnes(t *testing.T) {
	dir := t.TempDir()
	ledgerPath := dir + "/ledger.json"
	if err := os.WriteFile(ledgerPath, []byte(`{}`), 0o600); err != nil {
		t.Fatal(err)
	}
	var out, errOut strings.Builder
	if code := realMain([]string{"-ledger", ledgerPath, "-untested", dir + "/none.yaml", "-allow", "template.download, container.list"}, &out, &errOut); code != 1 {
		t.Fatalf("an empty ledger must still fail; code = %d", code)
	}
	if !strings.Contains(out.String(), "2 untestable") {
		t.Fatalf("allowed actions not counted as untestable: %s", out.String())
	}
	out.Reset()
	errOut.Reset()
	if code := realMain([]string{"-ledger", ledgerPath, "-allow", "nope.nope"}, &out, &errOut); code != 1 || !strings.Contains(errOut.String(), "not a catalog action") {
		t.Fatalf("unknown -allow entry: code=%d stderr=%s", code, errOut.String())
	}
}

// An action both listed and allowed keeps the reason it is listed with.
func TestRealMain_AllowListedAction_KeepsItsReason(t *testing.T) {
	dir := t.TempDir()
	listed := writeFile(t, dir, "untested.yaml", "untested:\n  - {id: image.tag, reason: needs a registry}\n")
	var out, errOut strings.Builder
	if code := realMain([]string{"-list", "-ledger", writeFile(t, dir, "ledger.json", "{}"), "-untested", listed, "-allow", "image.tag,container.list"}, &out, &errOut); code != 1 {
		t.Fatalf("an empty ledger must still fail; code = %d", code)
	}
	checkStdoutHolds(t, out.String(), []string{"untested: needs a registry", "untested: not reachable from this environment (-allow)", "2 untestable"})
}

func TestRealMain_Version2Ledger_ReadsSuccessesPerSurface(t *testing.T) {
	cat, err := tools.BuildCatalog(actioncatalog.Options{})
	if err != nil {
		t.Fatal(err)
	}
	l := ledger.New()
	for _, s := range cat.Actions() {
		for _, surface := range surfacecall.Surfaces {
			if s.ID == "container.delete" && surface == "meta" {
				l.Call("TestX/meta", s.ID, surface, ledger.KindMustFail, false, "refused")
				continue
			}
			l.Call("TestX/"+surface, s.ID, surface, ledger.KindMust, true, "")
		}
	}
	path := writeFile(t, t.TempDir(), "ledger.json", string(l.Encode()))
	var out, errOut strings.Builder
	if code := realMain([]string{"-ledger", path, "-untested", path + ".none"}, &out, &errOut); code != 1 {
		t.Fatalf("code = %d\n%s%s", code, out.String(), errOut.String())
	}
	if !strings.Contains(out.String(), "1 partial") || !strings.Contains(out.String(), "partial: container.delete") {
		t.Fatalf("v2 ledger misread:\n%s", out.String())
	}
}

// Without a catalog there is nothing to hold the ledger to: the command says
// why it does not build and reports no coverage.
func TestRealMain_CatalogDoesNotBuild_ExitsOne(t *testing.T) {
	path := writeFile(t, t.TempDir(), "ledger.json", "{}")
	catalogfixture.Break(t)
	var out, errOut strings.Builder
	if code := realMain([]string{"-ledger", path}, &out, &errOut); code != 1 || !strings.HasPrefix(errOut.String(), "audit_e2e_gaps: "+catalogfixture.Broken) || out.Len() != 0 {
		t.Errorf("code = %d, stdout %q, stderr %q", code, out.String(), errOut.String())
	}
}

// main hands the process arguments after its own name to realMain, and its
// status to the exit seam.
func TestMain_UnknownFlag_ExitsTwo(t *testing.T) {
	args, exit := os.Args, osExit
	t.Cleanup(func() { os.Args, osExit = args, exit })
	got := -1
	os.Args = []string{"audit_e2e_gaps", "-nope"}
	osExit = func(code int) { got = code }
	main()
	if got != 2 {
		t.Errorf("exit %d, want 2", got)
	}
}
