// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

//go:build e2e

package suite

import (
	"strings"
	"testing"
)

// TestProjects_Variables manages a global variable scoped to the local
// environment, proves a project resolves it, then syncs and deletes it.
func TestProjects_Variables(t *testing.T) {
	EachSurface(t, projVariables)
}

// projVariables is TestProjects_Variables on one surface.
func projVariables(t *T) {
	key := strings.ToUpper(strings.ReplaceAll(t.Name("var"), "-", "_"))
	created := t.Must("variable.create", map[string]any{
		"key": key, "value": "first", "environmentIds": []any{"0"},
	})
	id := Str(created, "variable.id")
	if id == "" || Str(created, "variable.key") != key {
		t.Fatalf("variable.create = %v", created)
	}
	vrDrop(t, id)

	list := t.Must("variable.list", nil)
	v := FindItem(Items(list), "id", id)
	if v == nil || Str(v, "value") != "first" || Str(v, "environmentIds") != `["0"]` {
		t.Fatalf("variable.list = %v", list)
	}

	// A value replaces a stored one no action reads back once secret,
	// so variable.update with value asks for confirmation.
	upd := t.MustConfirm("variable.update", map[string]any{"id": id, "value": "second", "isSecret": true})
	if Str(upd, "variable.isSecret") != "true" {
		t.Fatalf("variable.update = %v", upd)
	}
	v = FindItem(Items(t.Must("variable.list", nil)), "id", id)
	if v == nil || Str(v, "isSecret") != "true" {
		t.Fatalf("variable after update = %v", v)
	}

	// A project on the local environment interpolates the variable.
	pullTestImage(t)
	name := t.Name("proj-var")
	compose := "services:\n  web:\n    image: busybox:1.37\n    command: [\"sh\", \"-c\", \"echo var-${" + key + ":-unset}; trap 'exit 0' TERM; while true; do sleep 1; done\"]\n"
	proj := projCreate(t, name, compose, "", nil, nil)
	pid := Str(proj, "id")
	t.Must("project.deploy", map[string]any{"action": "up", "projectId": pid})
	t.Cleanup("project.lifecycle", map[string]any{"action": "down", "projectId": pid})
	projWaitLogs(t, pid, "var-second")

	// Other scenarios may register unreachable environments, so only the
	// estate's local environment is asserted.
	synced := t.Must("variable.sync", nil)
	if st := FindItem(Items(synced), "environmentId", "0"); st == nil || Str(st, "status") != "synced" {
		t.Fatalf("variable.sync = %v", synced)
	}
	status := t.Must("variable.sync_status", nil)
	if st := FindItem(Items(status), "environmentId", "0"); st == nil || Str(st, "status") != "synced" {
		t.Fatalf("variable.sync_status = %v", status)
	}

	t.MustConfirm("variable.delete", map[string]any{"id": id})
	if FindItem(Items(t.Must("variable.list", nil)), "id", id) != nil {
		t.Fatalf("variable %s still listed after delete", id)
	}
}

// projCommitCompose is a project whose container carries, in a label, the
// commit Arcane says it was deployed from.
const projCommitCompose = "services:\n  web:\n    image: busybox:1.37\n    labels:\n      e2e.commit: \"${ARCANE_GIT_COMMIT:-none}\"\n" +
	"    command: [\"sh\", \"-c\", \"trap 'exit 0' TERM; while true; do sleep 1; done\"]\n"

// TestProjects_GitCommitVariable reads ${ARCANE_GIT_COMMIT} (Arcane v3.6.0)
// in the label of a project of a Git sync, on manager b: the full hash of the
// commit synced, the same on a plain deploy, the next one after a new commit,
// and the value of a global variable of that key once there is one. A project
// of no sync does not get it.
func TestProjects_GitCommitVariable(t *testing.T) {
	g := projGitServer(t)
	EachSurfaceWith(t, Options{Env: BLocal}, func(t *T) { projGitCommit(t, g) })
}

// projGitCommit is TestProjects_GitCommitVariable on one surface.
func projGitCommit(t *T, g *projGit) {
	const key = "ARCANE_GIT_COMMIT"
	pullTestImage(t)
	branch := "commit-" + t.Surface
	projPushCompose(t, g, "git checkout -qb "+branch+" origin/main", branch)
	repo := projRepoCreate(t, g, "commit-repo")
	name := t.Name("commit")
	gitopsDownAndDestroy(t, name+"-p")
	created := t.Must("gitops.create", map[string]any{
		"name": name, "repositoryId": Str(repo, "id"), "branch": branch, "composePath": "stack/compose.yaml",
		"projectName": name + "-p", "autoSync": false,
	})
	syncID, pid := Str(created, "id"), Str(created, "projectId")
	if syncID == "" || pid == "" || Str(created, "lastSyncStatus") != "success" {
		t.Fatalf("gitops.create = %v", created)
	}
	t.Cleanup("gitops.delete", map[string]any{"syncId": syncID})
	deployed := func() string {
		t.Helper()
		t.MustConfirm("project.deploy", map[string]any{"action": "redeploy", "projectId": pid})
		return projCommitLabel(t, pid)
	}
	first := Str(t.Must("gitops.get", map[string]any{"syncId": syncID}), "lastSyncCommit")
	if got := deployed(); len(first) != 40 || got != first {
		t.Fatalf("%s in a project of a Git sync = %q, want the commit synced, %q", key, got, first)
	}

	projPushCompose(t, g, "git checkout -q "+branch+"; echo next > stack/NEXT; git add -A", branch)
	t.MustConfirm("gitops.sync", map[string]any{"syncId": syncID})
	second := Str(t.Must("gitops.get", map[string]any{"syncId": syncID}), "lastSyncCommit")
	if got := deployed(); second == first || got != second {
		t.Fatalf("%s after a new commit = %q, want %q (before it %q)", key, got, second, first)
	}

	// Another project does not get it, and a variable of the key wins.
	plain := Str(projCreate(t, t.Name("commit-plain"), projCommitCompose, "", nil, nil), "id")
	t.Cleanup("project.lifecycle", map[string]any{"action": "down", "projectId": plain})
	t.Must("project.deploy", map[string]any{"action": "up", "projectId": plain})
	if got := projCommitLabel(t, plain); got != "none" {
		t.Fatalf("%s in a project of no sync = %q, want it unset", key, got)
	}
	if listed := FindItem(Items(t.Must("variable.list", nil)), "key", key); listed != nil {
		t.Fatalf("variable.list shows %v, which nobody defined", listed)
	}
	own := Str(t.Must("variable.create", map[string]any{"key": key, "value": "own-value", "environmentIds": []any{"0"}}), "variable.id")
	vrDrop(t, own)
	if got := deployed(); got != "own-value" {
		t.Fatalf("%s with a global variable of that key = %q, want the variable's value", key, got)
	}
	t.MustConfirm("variable.delete", map[string]any{"id": own})
}

// projPushCompose commits projCommitCompose to branch of the Git server,
// after prepare. The server runs on manager a's daemon, so it is reached
// there and not through t.
func projPushCompose(t *T, g *projGit, prepare, branch string) {
	t.Helper()
	quoted := "'" + strings.ReplaceAll(projCommitCompose, "'", "'\\''") + "'"
	out := t.platformMust("container.exec", map[string]any{
		"environmentId": "0", "containerId": g.ContainerID,
		"command": "set -e; d=$(mktemp -d); git clone -q /srv/git/repo.git $d; cd $d; " + prepare +
			"; printf '%s' " + quoted + " > stack/compose.yaml; git add -A; git commit -qm commit; git push -q origin " + branch + "; echo pushed",
	})
	if !strings.Contains(Str(out, "output"), "pushed") {
		t.Fatalf("git push to %s: %v", branch, out)
	}
}

// projCommitLabel is the label e2e.commit of project pid's container web.
func projCommitLabel(t *T, pid string) string {
	t.Helper()
	web := FindItem(projItems(t.Must("project.runtime", map[string]any{"projectId": pid}), "runtimeServices"), "name", "web")
	if web == nil {
		t.Fatalf("project %s runs no service web", pid)
	}
	labels, _ := t.Must("container.get", map[string]any{"containerId": Str(web, "containerId")})["labels"].(map[string]any)
	got, _ := labels["e2e.commit"].(string)
	return got
}
