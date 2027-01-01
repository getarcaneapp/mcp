// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

package gitops_test

import (
	"strings"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/tools/gitops"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

func spec(t *testing.T, id string) *toolutil.ActionSpec {
	t.Helper()
	for _, s := range gitops.Specs() {
		if s.ID == id {
			return &s
		}
	}
	t.Fatalf("%s not declared", id)
	return nil
}

// gitops.create adopts and rewrites an existing project when projectId is
// sent (Arcane v3.2.0 insertSyncRecord and the first run), and a discovery
// sync with discoverPrune deletes projects in later runs (v3.6.0, #6103).
// Only then does a call need confirmation, with the note naming both. For an
// update only the second can happen.
func TestCreateAndUpdate_DestructiveWhen(t *testing.T) {
	const adopts, prunes = "writes the repository's files over that project's", "deletes that project's containers and its files, or its Swarm stack, without asking again"
	for _, tc := range []struct {
		id    string
		args  map[string]any
		notes []string
	}{
		{gitops.ActionCreate, map[string]any{"name": "web", "repositoryId": "r", "branch": "main", "composePath": "compose.yaml"}, nil},
		{gitops.ActionCreate, map[string]any{"name": "web", "repositoryId": "r", "branch": "main", "projectId": "p"}, []string{adopts, prunes}},
		{gitops.ActionCreate, map[string]any{"name": "web", "repositoryId": "r", "branch": "main", "projectId": nil}, []string{adopts, prunes}},
		{gitops.ActionCreate, map[string]any{"name": "web", "repositoryId": "r", "branch": "main", "mode": "discover"}, nil},
		{gitops.ActionCreate, map[string]any{"name": "web", "repositoryId": "r", "branch": "main", "mode": "discover", "discoverPrune": false}, nil},
		{gitops.ActionCreate, map[string]any{"name": "web", "repositoryId": "r", "branch": "main", "mode": "discover", "discoverPrune": true}, []string{adopts, prunes}},
		{gitops.ActionUpdate, map[string]any{"syncId": "s"}, nil},
		{gitops.ActionUpdate, map[string]any{"syncId": "s", "branch": "next", "repositoryId": "r"}, nil},
		{gitops.ActionUpdate, map[string]any{"syncId": "s", "discoverPrune": false}, nil},
		{gitops.ActionUpdate, map[string]any{"syncId": "s", "discoverPrune": true}, []string{prunes, "Moving or renaming the directory counts as that", "Volumes stay"}},
	} {
		s := spec(t, tc.id)
		if got := s.DestructiveFor(tc.args); got != (tc.notes != nil) {
			t.Errorf("%s DestructiveFor(%v) = %v, want %v", tc.id, tc.args, got, !got)
		}
		note := s.ConfirmNoteFor(tc.args)
		if (note != "") != (tc.notes != nil) {
			t.Errorf("%s ConfirmNoteFor(%v) = %q, want a note: %v", tc.id, tc.args, note, tc.notes != nil)
		}
		for _, want := range tc.notes {
			if !strings.Contains(note, want) {
				t.Errorf("%s ConfirmNoteFor(%v) = %q, want %q", tc.id, tc.args, note, want)
			}
		}
	}
}

// TestTexts_V360 holds the texts to Arcane v3.6.0: discovery syncs (#6103),
// as TestGitOps_V360 of the e2e suite runs them, runs that outlive their call
// (#6054) and ARCANE_GIT_COMMIT (#6046).
func TestTexts_V360(t *testing.T) {
	const (
		prune   = "Moving or renaming the directory is the same as deleting it"
		only    = "Only for a discovery sync (400 for another), which needs Arcane v3.6.0 or later"
		outlive = "Since Arcane v3.6.0 the run goes on when its call is cut or times out, where an older Arcane stops it: read gitops.status before calling again."
	)
	for _, c := range []struct {
		id, param string // param "" is the usage
		want      []string
	}{
		{gitops.ActionList, "", []string{"discoverSyncs", "its id in parentSyncId", "backupDirectory or discoverPath"}},
		{gitops.ActionList, "mode", []string{"discover (since Arcane v3.6.0)"}},
		{gitops.ActionList, "parentSyncId", []string{"An Arcane older than v3.6.0 ignores it"}},
		{gitops.ActionGet, "", []string{"discoverPath, discoverInclude, discoverExclude, discoverPrune", "parentSyncId"}},
		{gitops.ActionStatus, "", []string{"A discovery sync has no drift"}},
		{gitops.ActionCreate, "", []string{"podman-compose.yaml", "with - for each /", "whose projects stay unless discoverPrune is true", "Two directories that give the same project name fail the whole run", "that project is left as it is", "${ARCANE_GIT_COMMIT}", "look for the sync with gitops.list before creating it again"}},
		{gitops.ActionCreate, "mode", []string{"discover (Arcane v3.6.0 or later)"}},
		{gitops.ActionCreate, "composePath", []string{"refused in discover mode"}},
		{gitops.ActionCreate, "projectId", []string{"Refused in discover mode"}},
		{gitops.ActionCreate, "projectName", []string{"Refused in discover mode"}},
		{gitops.ActionCreate, "discoverPath", []string{"removes nothing, when the branch has no such directory", only}},
		{gitops.ActionCreate, "discoverInclude", []string{".dockerignore", only}},
		{gitops.ActionCreate, "discoverExclude", []string{"keeps its project, whatever discoverPrune says", only}},
		{gitops.ActionCreate, "discoverPrune", []string{prune, "keeps the project", "Named volumes stay in every case", "needs confirm=true, and projects:delete in the whole environment", "another branch or repositoryId the sync was moved to", "A new url on the same repository (`git_repository.update`) is not such a move", only}},
		{gitops.ActionCreate, "", []string{"or after the sync when the compose file is in discoverPath itself", "envContent, syncDirectory, pullImageAfterSync, redeployAfterSync, redeployPolicy"}},
		{gitops.ActionImport, "", []string{"A discovery sync cannot be imported", "the import goes on when its call is cut"}},
		{gitops.ActionUpdate, "", []string{"rejects every update with 400", "discoverPrune true needs confirmation", "on a discovery sync that already has it on does not ask", "and so does autoSync true on a discovery sync with discoverPrune on and autoSync off"}},
		{gitops.ActionUpdate, "autoSync", []string{"that run deletes the projects whose compose file is gone, so turning it on then needs confirm=true"}},
		{gitops.ActionUpdate, "discoverPath", []string{"outside a new path loses its sync and keeps its project", only}},
		{gitops.ActionUpdate, "discoverInclude", []string{"replaces the stored one", only}},
		{gitops.ActionUpdate, "discoverExclude", []string{"replaces the stored one", only}},
		{gitops.ActionUpdate, "discoverPrune", []string{prune, "Turning it on deletes nothing of the stacks earlier runs let go", only}},
		{gitops.ActionDelete, "", []string{"leaves the syncs it made", "Add its directory to discoverExclude"}},
		{gitops.ActionDelete, "removeStack", []string{"Leave it out for a discovery sync", "answers 500 and deletes nothing"}},
		{gitops.ActionSync, "", []string{"Discovered 3 stack(s): 1 created, 1 synced, 1 unchanged, 0 removed, 0 skipped", "though the others were synced", "that gitops.status shows, for a discovery sync on each sync it made", outlive}},
		{gitops.ActionSync, "changedFilesOnly", []string{"each of its stacks is judged by its own files"}},
		{gitops.ActionBackupPreview, "syncId", []string{"A deploy or discovery sync is refused with 400"}},
		{gitops.ActionBackupResolveConflict, "", []string{outlive}},
	} {
		s := spec(t, c.id)
		text := s.Usage
		if c.param != "" {
			text = s.ParamNotes[c.param].Description
		}
		for _, w := range c.want {
			if !strings.Contains(text, w) {
				t.Errorf("%s %s lacks %q: %s", c.id, c.param, w, text)
			}
		}
	}
	// What is asked before a run says a discovery run can delete projects.
	if note := spec(t, gitops.ActionSync).ConfirmNoteFor(map[string]any{"syncId": "s"}); !strings.Contains(note, "discoverPrune on it deletes the project, with its containers and files") {
		t.Errorf("gitops.sync ConfirmNoteFor = %q, want it to name discoverPrune", note)
	}
}

// gitops.delete is always destructive, and names the Swarm stack it removes
// only when removeStack is true.
func TestDelete_ConfirmNote_OnlyWithRemoveStack(t *testing.T) {
	s := spec(t, gitops.ActionDelete)
	for _, tc := range []struct {
		args map[string]any
		want bool
	}{
		{map[string]any{"syncId": "s", "removeStack": true}, true},
		{map[string]any{"syncId": "s", "removeStack": false}, false},
		{map[string]any{"syncId": "s"}, false},
	} {
		if !s.DestructiveFor(tc.args) {
			t.Errorf("DestructiveFor(%v) = false, want true", tc.args)
		}
		note := s.ConfirmNoteFor(tc.args)
		if strings.Contains(note, "removes the Swarm stack") != tc.want {
			t.Errorf("ConfirmNoteFor(%v) = %q, want the note: %v", tc.args, note, tc.want)
		}
	}
}

// gitops.sync and gitops.backup_resolve_conflict say what they overwrite on
// every call.
func TestSyncAndResolve_ConfirmNotes(t *testing.T) {
	for id, want := range map[string]string{
		gitops.ActionSync:                  "a backup run pushes a commit",
		gitops.ActionBackupResolveConflict: "use_repository writes the repository's files over the project's",
	} {
		if note := spec(t, id).ConfirmNoteFor(map[string]any{"syncId": "s", "strategy": "use_arcane"}); !strings.Contains(note, want) {
			t.Errorf("%s ConfirmNoteFor = %q, want %q", id, note, want)
		}
	}
}

// Arcane v3.2.1 refuses a disabled repository on create, sync and resolve
// (#5172) and stores explicit zero limits and backupOnSave false on create
// (#5168): the texts say so and no longer describe the v3.2.0 behavior.
func TestTexts_V321(t *testing.T) {
	for id, want := range map[string]string{
		gitops.ActionCreate:                "refused with 400 repository is disabled",
		gitops.ActionSync:                  "refused with 400 repository is disabled",
		gitops.ActionBackupResolveConflict: "A disabled repository is refused with 400",
	} {
		if u := spec(t, id).Usage; !strings.Contains(u, want) {
			t.Errorf("%s usage misses %q: %s", id, want, u)
		}
	}
	// Only a deploy sync whose last run succeeded skips an unchanged branch
	// (sync.Unchanged), and resolve needs gitops:read plus the mode's
	// permissions (authz.GitOpsBackupResolveConditions).
	for id, want := range map[string]string{
		gitops.ActionSync:                  "A scheduled run of a deploy or discovery sync is skipped",
		gitops.ActionBackupResolveConflict: "Needs gitops:read, plus gitops:backup on a backup sync, or gitops:bidirectional and gitops:sync on a bidirectional one.",
	} {
		if u := spec(t, id).Usage; !strings.Contains(u, want) {
			t.Errorf("%s usage misses %q: %s", id, want, u)
		}
	}
	if u := spec(t, gitops.ActionSync).Usage; !strings.Contains(u, "gitSyncTimeout") || strings.Contains(u, "5 minutes") {
		t.Errorf("gitops.sync usage does not name gitSyncTimeout: %s", u)
	}
	checkNoV320Texts(t)
}

// checkNoV320Texts checks that no text of the domain describes the v3.2.0
// behavior.
func checkNoV320Texts(t *testing.T) {
	t.Helper()
	for _, s := range gitops.Specs() {
		texts := []string{s.Usage}
		for _, p := range s.ParamNotes {
			texts = append(texts, p.Description)
		}
		for _, text := range texts {
			for _, stale := range []string{"still used", "column default", "v3.2.0 stores"} {
				if strings.Contains(text, stale) {
					t.Errorf("%s keeps the v3.2.0 text %q: %s", s.ID, stale, text)
				}
			}
		}
	}
}

// TestTexts_RedeployPolicy: Arcane v3.3.0 resolveRedeployPolicy (#5202)
// offers the policy on create, import and update, and the run's
// confirmation says what each value does.
func TestTexts_RedeployPolicy(t *testing.T) {
	for _, c := range []struct{ id, param string }{
		{gitops.ActionCreate, "redeployPolicy"},
		{gitops.ActionImport, "body[].redeployPolicy"},
		{gitops.ActionUpdate, "redeployPolicy"},
	} {
		n := spec(t, c.id).ParamNotes[c.param].Description
		for _, want := range []string{"Since Arcane v3.3.0", "running (the default)", "always redeploys it even when stopped"} {
			if !strings.Contains(n, want) {
				t.Errorf("%s %s note lacks %q: %s", c.id, c.param, want, n)
			}
		}
	}
	if n := spec(t, gitops.ActionUpdate).ParamNotes["redeployPolicy"].Description; !strings.Contains(n, "Left out it keeps its value") {
		t.Errorf("gitops.update redeployPolicy note does not say it is kept: %s", n)
	}
	if note := spec(t, gitops.ActionSync).ConfirmNoteFor(map[string]any{"syncId": "s"}); !strings.Contains(note, "with never not at all") {
		t.Errorf("gitops.sync note does not say never skips the redeploy: %s", note)
	}
}

// TestTexts_V341 holds the texts to Arcane v3.4.1: an always policy redeploys
// an unchanged sync, changedFilesOnly skips one, and drift is recorded
// (#5389), a chosen override goes with syncDirectory (#5350), a commit
// message (#5444), and a saved gitSyncMax setting overrides every sync's own
// limit (#5458).
func TestTexts_V341(t *testing.T) {
	for _, c := range []struct {
		id, param string // param "" is the usage
		want      []string
	}{
		{gitops.ActionSync, "", []string{"always also redeploys when nothing changed on a run by this action or a webhook (by job.run only on the local environment)", "this call skips only with changedFilesOnly", "answers skipped true"}},
		{gitops.ActionSync, "changedFilesOnly", []string{"No managed files changed", "whatever redeployPolicy says", "newest 32", "Ignored by backup and bidirectional syncs"}},
		{gitops.ActionStatus, "", []string{"in_sync, configuration, runtime, both, or unknown", "checkDrift=true checks it now", "nothing is corrected by itself", "With redeployPolicy never only the files are compared", "the .env at the project's root left out"}},
		{gitops.ActionStatus, "checkDrift", []string{"now", "what the last check found", "Ignored on a backup or discovery sync"}},
		{gitops.ActionGet, "", []string{"the sync limits in force", "commitMessage", "drift"}},
		{gitops.ActionList, "", []string{"carries drift"}},
		{gitops.ActionCreate, "commitMessage", []string{"at most 200 characters", "{project} and {user}", "On a remote environment that user is always agent", "A deploy or discovery sync refuses a value with 400"}},
		{gitops.ActionUpdate, "commitMessage", []string{"An empty string goes back to that default"}},
	} {
		s := spec(t, c.id)
		text := s.Usage
		if c.param != "" {
			text = s.ParamNotes[c.param].Description
		}
		for _, w := range c.want {
			if !strings.Contains(text, w) {
				t.Errorf("%s %s lacks %q: %s", c.id, c.param, w, text)
			}
		}
	}
	checkSavedLimitNotes(t)
	for _, id := range []string{gitops.ActionCreate, gitops.ActionUpdate} {
		if n := spec(t, id).ParamNotes["composeOverridePath"].Description; !strings.Contains(n, "takes the place of the standard override files") || strings.Contains(n, "Refused with syncDirectory") {
			t.Errorf("%s composeOverridePath note is not v3.4.1's: %s", id, n)
		}
	}
}

// checkSavedLimitNotes checks that the note of every limit of a sync says a
// saved setting overrides it.
func checkSavedLimitNotes(t *testing.T) {
	t.Helper()
	for _, c := range []struct{ id, prefix string }{{gitops.ActionCreate, ""}, {gitops.ActionUpdate, ""}, {gitops.ActionImport, "body[]."}} {
		notes := spec(t, c.id).ParamNotes
		for _, p := range []string{"maxSyncFiles", "maxSyncTotalSize", "maxSyncBinarySize"} {
			if n := notes[c.prefix+p].Description; !strings.Contains(n, "since Arcane v3.4.0 a saved setting, even one at its default, applies to every") {
				t.Errorf("%s %s note does not say a saved setting wins: %s", c.id, p, n)
			}
		}
	}
}

// TestTexts_V350 holds the texts to Arcane v3.5.0: a variable deleted from
// the project's .env leaves the sync too (#5837), with a 409 when the
// variables change during the run, and a directory sync refuses an archived
// project as the others do (#5643).
func TestTexts_V350(t *testing.T) {
	for _, c := range []struct {
		id, param string // param "" is the usage
		want      []string
	}{
		{gitops.ActionCreate, "envContent", []string{"Since Arcane v3.5.0", "deleted from the project's .env stays deleted", "where an older Arcane writes it back", "`project.update` takes it out of the sync at once, and after an edit of the file outside Arcane the next run does"}},
		{gitops.ActionUpdate, "envContent", []string{"deleted from the project's .env stays deleted"}},
		{gitops.ActionSync, "", []string{"archived project fails (project.lifecycle unarchive first)", "an Arcane older than v3.5.0 still writes one whose sync has syncDirectory", "when the sync's envContent changed during the run"}},
	} {
		s := spec(t, c.id)
		text := s.Usage
		if c.param != "" {
			text = s.ParamNotes[c.param].Description
		}
		for _, w := range c.want {
			if !strings.Contains(text, w) {
				t.Errorf("%s %s lacks %q: %s", c.id, c.param, w, text)
			}
		}
	}
}

// TestTexts_ArcaneV351 holds the texts to Arcane v3.5.1: a bidirectional run
// pulls the repository's .env, which the preview does not show (#5994), and a
// listed path the project lost leaves the repository (#5996).
func TestTexts_ArcaneV351(t *testing.T) {
	const (
		pulled = "pulls the repository's changes into the project, the .env of backupDirectory too since Arcane v3.5.1 (a key the project sets itself keeps its value), then commits the project's"
		lost   = "When the project loses a listed path later, the next run removes it from the repository (a backup sync of an Arcane older than v3.5.1 fails instead)"
	)
	for _, c := range []struct{ id, param, want string }{
		{gitops.ActionCreate, "", pulled},
		{gitops.ActionSync, "", pulled},
		{gitops.ActionBackupPreview, "", "A new or changed .env in the repository, which the next bidirectional run pulls since Arcane v3.5.1, is not shown"},
		{gitops.ActionCreate, "backupPaths", lost},
		{gitops.ActionUpdate, "backupPaths", lost},
	} {
		s := spec(t, c.id)
		text := s.Usage
		if c.param != "" {
			text = s.ParamNotes[c.param].Description
		}
		if !strings.Contains(text, c.want) {
			t.Errorf("%s %s lacks %q: %s", c.id, c.param, c.want, text)
		}
	}
}

// TestTexts_AlwaysUnchanged: which runs redeploy an unchanged always sync
// (Arcane v3.4.1, gitops/children/sync/service.go). An agent records job.run
// as a remote run, which redeploys nothing unchanged: only the local
// environment's job.run does.
func TestTexts_AlwaysUnchanged(t *testing.T) {
	for _, c := range []struct{ id, param string }{
		{gitops.ActionCreate, "redeployPolicy"},
		{gitops.ActionImport, "body[].redeployPolicy"},
		{gitops.ActionUpdate, "redeployPolicy"},
	} {
		n := spec(t, c.id).ParamNotes[c.param].Description
		for _, want := range []string{
			"also redeploys a deploy sync when the files did not change, on every run by `gitops.sync` or a webhook, and by `job.run` on the local environment only",
			"nor does `job.run` on a remote environment: both are skipped while the branch has not moved",
		} {
			if !strings.Contains(n, want) {
				t.Errorf("%s %s note lacks %q: %s", c.id, c.param, want, n)
			}
		}
	}
}

// TestStatus_NextSteps_RuntimeDrift: a drifted project is deployed, a
// drifted stack, which has no project to deploy, is synced again.
func TestStatus_NextSteps_RuntimeDrift(t *testing.T) {
	var project, stack bool
	for _, step := range spec(t, gitops.ActionStatus).NextSteps {
		project = project || strings.Contains(step, "runtime on a project, `project.deploy`")
		stack = stack || strings.Contains(step, "runtime on a swarm_stack sync, `gitops.sync`") && !strings.Contains(step, "project.deploy")
	}
	if !project || !stack {
		t.Errorf("gitops.status next steps name the repair of a project: %v, of a stack: %v", project, stack)
	}
}

// TestServedText_D47: every text the overlay writes is printable ASCII
// without a semicolon.
func TestServedText_D47(t *testing.T) {
	for _, s := range gitops.Specs() {
		texts := append([]string{s.Usage, s.NoNextSteps}, s.NextSteps...)
		for _, n := range s.ParamNotes {
			texts = append(texts, n.Description)
		}
		if s.ConfirmNote != nil {
			texts = append(texts, s.ConfirmNote.Text)
		}
		for _, text := range texts {
			if i := strings.IndexFunc(text, func(r rune) bool { return r < 0x20 || r > 0x7e || r == ';' }); i >= 0 {
				t.Errorf("%s has %q outside D47 text in %q", s.ID, text[i:i+1], text)
			}
		}
	}
}
