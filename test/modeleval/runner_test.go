// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

package modeleval

import (
	"cmp"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jmrplens/arcane-mcp/v3/internal/arcane"
	"github.com/jmrplens/arcane-mcp/v3/internal/testutil/catalogfixture"
	"github.com/jmrplens/arcane-mcp/v3/internal/testutil/modelcorpus"
	"github.com/jmrplens/arcane-mcp/v3/internal/testutil/modelcorpus/modelrecord"
	"github.com/jmrplens/arcane-mcp/v3/test/modeleval/provider"
)

// The runner without a target or a key: the fake provider, an Arcane that
// answers every request with an empty success, and fixtures from a recorder.

// offlineRunner is a runner over cfg whose fixtures h makes, and its log.
func offlineRunner(t *testing.T, cfg runConfig, h executor) (*runner, *strings.Builder) {
	t.Helper()
	client, err := arcane.New(arcane.Options{BaseURL: acceptingArcane(t), APIKey: "k"})
	if err != nil {
		t.Fatal(err)
	}
	var log strings.Builder
	cfg.Dir = t.TempDir()
	return &runner{
		cfg: cfg, cat: testCatalog(t), deps: newOfflineDeps(client), harness: h,
		budget: &tokenBudget{limit: cfg.TokenBudget}, log: &log, root: t.TempDir(), read: reader(nil),
	}, &log
}

func fakePerfect(t *testing.T) provider.Spec {
	t.Helper()
	spec, err := provider.ParseSpec("fake:perfect")
	if err != nil {
		t.Fatal(err)
	}
	return spec
}

func TestNewRunner(t *testing.T) {
	path := filepath.Join(t.TempDir(), "target.json")
	open := func(baseURL string) (*runner, func(), error) {
		body := `{"version":1,"baseUrl":"` + baseURL + `","username":"u","password":"p","environmentId":"7"}`
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		return newRunner(t.Context(), runConfig{Target: path, TokenBudget: 9}, reader(nil), "root", &strings.Builder{})
	}
	if _, _, err := newRunner(t.Context(), runConfig{Target: path}, reader(nil), "root", &strings.Builder{}); err == nil {
		t.Error("a missing target made a runner")
	}
	if _, _, err := open("ftp://x"); err == nil {
		t.Error("an unusable base URL made a runner")
	}
	r, closeRunner, err := open(acceptingArcane(t))
	if err != nil {
		t.Fatal(err)
	}
	defer closeRunner()
	if r.deps.EnvironmentID != "7" || r.deps.MaxDownloadBytes != 4<<20 || r.budget.limit != 9 || r.root != "root" {
		t.Errorf("runner %+v, deps %+v", r, r.deps)
	}
	if _, isError, text, callErr := r.harness(t.Context(), "no.such_action", nil, false); callErr != nil || !isError || text == "" {
		t.Errorf("an unknown action: isError %v, text %q, %v", isError, text, callErr)
	}
	ended, cancel := context.WithCancel(t.Context())
	cancel()
	if _, _, _, callErr := r.harness(ended, "container.list", nil, false); callErr == nil {
		t.Error("a call on an ended context succeeded")
	}
}

func TestRunner_ActionInfo(t *testing.T) {
	r, _ := offlineRunner(t, runConfig{}, nil)
	if mutating, destructive, known := r.actionInfo("container.delete"); !mutating || !destructive || !known {
		t.Errorf("container.delete: %v %v %v", mutating, destructive, known)
	}
	if _, _, known := r.actionInfo("no.such_action"); known {
		t.Error("an action the catalog lacks is known")
	}
}

func TestRunner_Selected(t *testing.T) {
	metaOnly := modelcorpus.Restrict{Only: []modelcorpus.Surface{modelcorpus.SurfaceMeta}}
	corpus := []modelcorpus.Stimulus{{ID: "R-1"}, {ID: "R-2", Surfaces: metaOnly}, {ID: "R-3"}}
	for _, tt := range []struct {
		cases   []string
		surface string
		want    string
	}{
		{nil, "meta", "R-1 R-2 R-3"},
		{nil, "dynamic", "R-1 R-3"},
		{[]string{"R-3", "R-2"}, "meta", "R-2 R-3"},
		{[]string{"R-2"}, "dynamic", ""},
	} {
		r, _ := offlineRunner(t, runConfig{Cases: tt.cases}, nil)
		var got []string
		for _, s := range r.selected(corpus, tt.surface) {
			got = append(got, s.ID)
		}
		if strings.Join(got, " ") != tt.want {
			t.Errorf("cases %v on %s: %v, want %s", tt.cases, tt.surface, got, tt.want)
		}
	}
}

// A runner needs a catalog and a server to make its fixtures through.
func TestNewRunner_NoCatalogOrServer_Error(t *testing.T) {
	path := filepath.Join(t.TempDir(), "target.json")
	if err := os.WriteFile(path, []byte(`{"version":1,"baseUrl":"http://127.0.0.1:1","username":"u","password":"p"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	ended, cancel := context.WithCancel(t.Context())
	cancel()
	if r, _, err := newRunner(ended, runConfig{Target: path}, reader(nil), "root", &strings.Builder{}); !errors.Is(err, context.Canceled) || r != nil {
		t.Errorf("on an ended context: %v, %v", r, err)
	}
	catalogfixture.Break(t)
	if r, _, err := newRunner(t.Context(), runConfig{Target: path}, reader(nil), "root", &strings.Builder{}); err == nil || !strings.HasPrefix(err.Error(), catalogfixture.Broken) || r != nil {
		t.Errorf("without a catalog: %v, %v", r, err)
	}
}

// A prompt that names a fact its fixtures do not make is the harness's error,
// and no model is asked.
func TestAttempt_PromptWithoutItsFact(t *testing.T) {
	r, _ := offlineRunner(t, runConfig{}, (&recorder{}).exec)
	a := r.attempt(t.Context(), nil, nil, "", modelcorpus.Stimulus{ID: "R-1", Prompt: "Stop {{ .Facts.container_name }}."}, 2)
	if a.Case != "R-1" || a.Repeat != 2 || a.EndedBy != modelrecord.EndedHarnessError || !strings.HasPrefix(a.Reason, "render prompt: ") || a.Prompt != "" || len(a.Turns) != 0 {
		t.Errorf("attempt %+v", a)
	}
}

// TestRunShard_RecordsEveryRepeat runs a case with a fixture twice and reads
// the shard back.
func TestRunShard_RecordsEveryRepeat(t *testing.T) {
	const slice = 128
	for surface, wantSlice := range map[string]int{"individual": slice, "dynamic": 0} {
		t.Run(surface, func(t *testing.T) {
			live := onLiveContexts(t, (&recorder{}).exec)
			r, log := offlineRunner(t, runConfig{Cases: []string{"R-02"}, Repeat: 2, Slice: slice}, live)
			shard, path, err := r.runShard(t.Context(), fakePerfect(t), surface)
			if err != nil {
				t.Fatal(err)
			}
			if shard.Provenance.Slice != wantSlice || shard.Provenance.Repeat != 2 || len(shard.Attempts) != 2 {
				t.Fatalf("%d attempts, provenance %+v", len(shard.Attempts), shard.Provenance)
			}
			shown := cmp.Or(wantSlice, shard.Provenance.ServedTools)
			for i, a := range shard.Attempts {
				checkAnswered(t, a, i+1, shown)
			}
			checkShardOnDisk(t, path, 2)
			if got := strings.Count(log.String(), "R-02#"); got != 2 {
				t.Errorf("%d progress lines:\n%s", got, log)
			}
		})
	}
}

// onLiveContexts is h, with an error of the test for a call on a context that
// has ended.
func onLiveContexts(t *testing.T, h executor) executor {
	t.Helper()
	return func(ctx context.Context, id string, params map[string]any, confirm bool) (map[string]any, bool, string, error) {
		if err := ctx.Err(); err != nil {
			t.Errorf("%s was called on an ended context: %v", id, err)
		}
		return h(ctx, id, params, confirm)
	}
}

// checkShardOnDisk fails unless the shard at path is the only one in its
// directory and reads back with that many attempts.
func checkShardOnDisk(t *testing.T, path string, attempts int) {
	t.Helper()
	if read, err := modelrecord.Read(filepath.Dir(path)); err != nil || len(read) != 1 || len(read[0].Attempts) != attempts {
		t.Errorf("the shard on disk: %d, %v", len(read), err)
	}
}

// checkAnswered holds a to a complete attempt at R-02 that was shown the
// given number of tools.
func checkAnswered(t *testing.T, a modelrecord.Attempt, repeat, shown int) {
	t.Helper()
	if a.Case != "R-02" || a.Repeat != repeat || a.EndedBy != modelrecord.EndedAnswered || a.ShownTools != shown {
		t.Errorf("attempt %d: %+v", repeat, a)
	}
	if len(a.Calls) == 0 || a.Prompt == "" || a.Facts["container_name"] == "" {
		t.Errorf("attempt %d lacks calls, a prompt or facts: %+v", repeat, a)
	}
}

// TestRequestTimeout: a request may take minutes, and never a whole attempt.
func TestRequestTimeout(t *testing.T) {
	if requestTimeout < time.Minute || requestTimeout >= attemptTimeout {
		t.Errorf("requestTimeout = %s", requestTimeout)
	}
}

func TestRunShard_Refusals(t *testing.T) {
	r, _ := offlineRunner(t, runConfig{Cases: []string{"R-11"}, Repeat: 1}, (&recorder{}).exec)
	paid, err := provider.ParseSpec("anthropic:m")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err = r.runShard(t.Context(), paid, "dynamic"); err == nil {
		t.Error("a real provider ran without a key")
	}
	if _, _, err = r.runShard(t.Context(), fakePerfect(t), "nowhere"); err == nil {
		t.Error("an unknown surface ran")
	}
}

func TestRunShard_SpentBudgetStartsNothing(t *testing.T) {
	r, _ := offlineRunner(t, runConfig{Cases: []string{"R-11"}, Repeat: 3, TokenBudget: 1}, (&recorder{}).exec)
	r.budget.spent = 1
	shard, _, err := r.runShard(t.Context(), fakePerfect(t), "dynamic")
	if err != nil || len(shard.Attempts) != 0 {
		t.Errorf("%d attempts, %v", len(shard.Attempts), err)
	}
}

// TestAttempt_FixtureFails: the attempt ends as the harness's own error, and
// what cannot be cleaned up is logged.
func TestAttempt_FixtureFails(t *testing.T) {
	rec := &recorder{failing: map[string]bool{"container.create": true}}
	r, _ := offlineRunner(t, runConfig{Cases: []string{"R-02"}, Repeat: 1}, rec.exec)
	shard, _, err := r.runShard(t.Context(), fakePerfect(t), "dynamic")
	if err != nil || len(shard.Attempts) != 1 {
		t.Fatalf("%d attempts, %v", len(shard.Attempts), err)
	}
	if a := shard.Attempts[0]; a.EndedBy != modelrecord.EndedHarnessError || !strings.Contains(a.Reason, "container.create") || len(a.Turns) != 0 {
		t.Errorf("attempt %+v", a)
	}

	rec = &recorder{failing: map[string]bool{"container.delete": true}}
	r, log := offlineRunner(t, runConfig{Cases: []string{"R-02"}, Repeat: 1}, rec.exec)
	if _, _, err = r.runShard(t.Context(), fakePerfect(t), "dynamic"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(log.String(), "R-02 cleanup: container.delete") {
		t.Errorf("the failed cleanup is not in the log:\n%s", log)
	}
}
