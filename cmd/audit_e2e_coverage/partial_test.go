// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

package main

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/cmd/audit_e2e_coverage/ledger"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

// TestMain_UnknownFlag_ExitsWithTheUsageStatus: main hands the status of
// realMain to the process.
func TestMain_UnknownFlag_ExitsWithTheUsageStatus(t *testing.T) {
	savedArgs, savedExit := os.Args, osExit
	t.Cleanup(func() { os.Args, osExit = savedArgs, savedExit })
	os.Args = []string{"audit_e2e_coverage", "-no-such-flag"}
	got := -1
	osExit = func(code int) { got = code }
	main()
	if got != exitUsage {
		t.Errorf("main() exit = %d, want %d", got, exitUsage)
	}
}

// TestUnit_RealMain_CatalogNotBuilt: a catalog that does not build (here,
// a default description its own rules refuse) ends the command with the
// reason, before it reads or prints anything.
func TestUnit_RealMain_CatalogNotBuilt(t *testing.T) {
	const name = "zzCoverageProbe"
	toolutil.CommonParamDescriptions[name] = "short"
	t.Cleanup(func() { delete(toolutil.CommonParamDescriptions, name) })
	var stdout, stderr bytes.Buffer
	code := realMain(t.Context(), []string{"-root", t.TempDir(), "-list"}, &stdout, &stderr)
	if code != exitUsage || !strings.HasPrefix(stderr.String(), "audit_e2e_coverage: ") || !strings.Contains(stderr.String(), "CommonParamDescriptions["+name+"]") {
		t.Errorf("exit %d, stderr %q", code, stderr.String())
	}
	if stdout.Len() != 0 {
		t.Errorf("stdout %q", stdout.String())
	}
}

// TestUnit_SameHost_BadAPIAddress: with no host to compare, no artifact URL
// is on it, whatever it is.
func TestUnit_SameHost_BadAPIAddress(t *testing.T) {
	err := adoptOptions{api: "http://[bad"}.sameHost("http://[bad")
	if err == nil || !strings.HasPrefix(err.Error(), `the API address "http://[bad": `) {
		t.Errorf("err = %v", err)
	}
}

// TestUnit_Run_RecordLacksCells: a record committed before a surface was
// measured holds no cell for it: the check refuses it by surface, before it
// judges any status, the list and the page leave it out, and the summary
// does not count it.
func TestUnit_Run_RecordLacksCells(t *testing.T) {
	rec, decl := foldedRecord(t)
	before := rec.Summary
	rec.Actions["alpha.delete"].Surfaces["meta"] = nil
	rec.Actions["beta.broken"].Surfaces["dynamic"] = nil
	classify(rec, decl)
	if got := rec.Actions["alpha.delete"].Status; got != statusPartial {
		t.Errorf("alpha.delete is %s", got)
	}
	if got, want := rec.Summary.Surfaces["meta"][stateCleanupOnly], before.Surfaces["meta"][stateCleanupOnly]-1; got != want {
		t.Errorf("%d meta cells are cleanup only, want %d", got, want)
	}
	if got, want := rec.Summary.Surfaces["dynamic"][stateErrorOnly], before.Surfaces["dynamic"][stateErrorOnly]-1; got != want {
		t.Errorf("%d dynamic cells are error only, want %d", got, want)
	}
	if rec.Summary.Levels != before.Levels {
		t.Errorf("levels %+v, want %+v", rec.Summary.Levels, before.Levels)
	}

	f := newFixture(t, nil)
	writeTestFile(t, filepath.Join(f.root, recordRelPath), string(encodeRecord(rec)))
	code, out, errOut := f.run(t, func(o *options) { o.checkRecord, o.list = true, true })
	if code != exitFindings || errOut != "" {
		t.Fatalf("exit %d, stderr %q", code, errOut)
	}
	lines := strings.Split(out, "\n")
	for i := range lines {
		lines[i] = strings.Join(strings.Fields(lines[i]), " ")
	}
	for _, want := range []string{
		"record-shape: alpha.delete has no meta cell",
		"record-shape: beta.broken has no dynamic cell",
		"alpha.delete partial dyn=call_only ind=not_called TestAlpha",
		"beta.broken untested met=not_called ind=not_called TestAlpha",
		"alpha.nope absent from the record TestAlpha",
	} {
		if !slices.Contains(lines, want) {
			t.Errorf("the output lacks %q:\n%s", want, strings.Join(lines, "\n"))
		}
	}
	if strings.Contains(out, "coverage-gap") {
		t.Errorf("a status is judged on missing cells:\n%s", out)
	}

	page := string(renderPage(pageLocales[0], rec, *testdataCatalog()))
	if want := "\n| `alpha.delete` | partial | `dynamic`: call only<br>`individual`: not called | "; !strings.Contains(page, want) {
		t.Errorf("the page lacks %q:\n%s", want, page)
	}
}

// TestUnit_CheckRecord_EnvironmentOfAnUnknownAction: a declaration of an
// action the record does not hold is not told as unused: another finding
// names it.
func TestUnit_CheckRecord_EnvironmentOfAnUnknownAction(t *testing.T) {
	rec, _ := foldedRecord(t)
	var v verdict
	checkEnvironmentUnused(&v, rec, newDeclarations(nil, []environmentSkip{
		{Action: "omega.gone", ErrorContains: "x", Reason: "r"},
		{Action: "alpha.list", ErrorContains: "x", Reason: "r"},
	}))
	if want := []string{"environment-unused: alpha.list is declared unreachable on some hosts, and succeeded everywhere in the recorded run"}; !slices.Equal(v.Notes, want) || len(v.Findings) != 0 {
		t.Errorf("notes %q, findings %q, want %q", v.Notes, v.Findings, want)
	}
}

// TestUnit_EnvironmentFor_NoErrorText: a declaration that names no error
// excuses none, rather than every one.
func TestUnit_EnvironmentFor_NoErrorText(t *testing.T) {
	decl := newDeclarations(nil, []environmentSkip{{Action: "gamma.get", Reason: "r"}})
	if e, ok := decl.environmentFor("gamma.get", &cell{State: stateErrorOnly, Error: "boom"}, nil); ok {
		t.Errorf("excused by %+v", e)
	}
}

// TestUnit_Fold_DirtyOnce: one run from a working tree with changes makes
// the whole record dirty, whichever run it was.
func TestUnit_Fold_DirtyOnce(t *testing.T) {
	for name, dirty := range map[string][2]bool{"the first": {true, false}, "the last": {false, true}, "neither": {}} {
		runs := make([]ledger.Run, 0, len(dirty))
		for _, d := range dirty {
			runs = append(runs, ledger.Run{ID: "r", Started: "2026-10-15T10:00:00Z", Finished: "2026-10-15T10:10:00Z", Dirty: d})
		}
		info, err := runOf(runs)
		if err != nil {
			t.Fatal(err)
		}
		if want := dirty[0] || dirty[1]; info.Dirty != want {
			t.Errorf("%s dirty: %v, want %v", name, info.Dirty, want)
		}
	}
}

// TestUnit_Fold_SubtestsAndEmptyEntries: two subtests of one test are that
// test once, and a ledger entry without a call is a surface not called.
func TestUnit_Fold_SubtestsAndEmptyEntries(t *testing.T) {
	l := runLedger()
	for _, test := range []string{"TestDelta/one", "TestDelta/two", "TestAlpha/one"} {
		l.Call(test, "beta.list", "dynamic", ledger.KindMust, true, "")
	}
	l.Actions["beta.list"]["meta"] = &ledger.Entry{}
	rec, _, err := fold(l, *testdataCatalog(), foldOptions{})
	if err != nil {
		t.Fatal(err)
	}
	cells := rec.Actions["beta.list"].Surfaces
	if c := cells["dynamic"]; c.State != stateCallOnly || !slices.Equal(c.Tests, []string{"TestAlpha", "TestDelta"}) {
		t.Errorf("dynamic = %+v", c)
	}
	if c := cells["meta"]; c.State != stateNotCalled || c.Tests != nil {
		t.Errorf("meta = %+v", c)
	}
}

// TestUnit_ScanSuite_EmptyReceiver: a declaration with an empty receiver,
// which parses though it does not build, is read under its own name: what
// it calls counts, and it is no test go test would run.
func TestUnit_ScanSuite_EmptyReceiver(t *testing.T) {
	dir := t.TempDir()
	writeTestFile(t, filepath.Join(dir, "a_test.go"), "package suite\n\nfunc () TestOdd(tt *T) { tt.Call(\"alpha.list\", nil, false) }\n")
	res, err := scanSuite(dir, *fakeCatalog("alpha.list"), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := res.References["alpha.list"]; !slices.Equal(got, []string{"a_test.go:3"}) || len(res.TestFuncs) != 0 {
		t.Errorf("alpha.list is named at %v, by the tests %v", got, res.TestFuncs)
	}
}

// TestUnit_Run_MissingPage: a page that is not there is as stale as one
// that differs.
func TestUnit_Run_MissingPage(t *testing.T) {
	f := newFixture(t, mostlyCoveredLedger())
	if code, out, errOut := f.run(t, func(o *options) { o.record = true }); code != exitOK {
		t.Fatalf("record: exit %d\n%s%s", code, out, errOut)
	}
	if err := os.Remove(pageLocales[0].file(f.root)); err != nil {
		t.Fatal(err)
	}
	code, out, errOut := f.run(t, func(o *options) { o.checkPage = true })
	want := "page-stale: " + pageLocales[0].path + " does not match the record: make gen-e2e-coverage-page\n"
	if code != exitFindings || out != want || errOut != "" {
		t.Errorf("exit %d, stdout %q, stderr %q, want %q", code, out, errOut, want)
	}
}
