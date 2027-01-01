// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

//go:build e2e

package suite

import (
	"context"
	"encoding/base64"
	"maps"
	"path"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jmrplens/arcane-mcp/v3/internal/arcane"
)

// TestGitOps_V360 covers what Arcane v3.6.0 changed for GitOps: the mode
// discover, which makes a sync and a project of every compose file it finds
// (#6103, backend/internal/gitops/discover.go), what such a run removes with
// and without discoverPrune, ARCANE_GIT_COMMIT (#6046) and a run that goes on
// after its call was cut (#6054). Every scenario has a branch of its own, and
// the directories in it are named after the surface: a project is named after
// its directory.
func TestGitOps_V360(t *testing.T) {
	g := projGitServer(t)
	for _, s := range []struct {
		name string
		fn   func(*T, *projGit)
	}{
		{"discover", gitopsDiscover},
		{"discover_refused", gitopsDiscoverRefused},
		{"no_prune", func(t *T, g *projGit) { gitopsDiscoverRemovals(t, g, false) }},
		{"prune", func(t *T, g *projGit) { gitopsDiscoverRemovals(t, g, true) }},
		{"prune_auto", gitopsPruneAuto},
		{"prune_url", gitopsPruneURL},
		{"root", gitopsDiscoverRoot},
		{"collision", gitopsDiscoverCollision},
		{"parent_deleted", gitopsDiscoverParentDeleted},
		{"permission", gitopsDiscoverPermission},
		{"webhook", gitopsDiscoverWebhook},
		{"git_commit", gitopsCommitVariable},
		{"cut_call", gitopsCutCall},
	} {
		t.Run(s.name, func(t *testing.T) {
			EachSurface(t, func(t *T) { s.fn(t, g) })
		})
	}
	t.Run("swarm_stack", func(t *testing.T) {
		EachSurfaceWith(t, Options{Env: Swarm}, func(t *T) { gitopsDiscoverStacks(t, g) })
	})
}

// gdCompose is the compose file of a discovered stack: a service with a
// named volume, that ends at once when it is stopped, and with the commit it
// was deployed from in a label.
const gdCompose = `services:
  app:
    image: busybox:1.37
    command: ["sh", "-c", "trap 'exit 0' TERM; while true; do sleep 1; done"]
    labels:
      e2e.commit: "commit-${ARCANE_GIT_COMMIT}"
    volumes:
      - data:/data
volumes:
  data: {}
`

// gdWrite is the shell command that writes content to file in the clone.
func gdWrite(file, content string) string {
	return "mkdir -p " + path.Dir(file) + "; echo " + base64.StdEncoding.EncodeToString([]byte(content)) + " | base64 -d > " + file
}

// gdRoot is the directory of the repository the discovery syncs scan.
const gdRoot = "apps"

// gdFixture is a discovery sync of a scenario, on a branch of its own with
// its stacks under gdRoot.
type gdFixture struct {
	g                    *projGit
	name, branch, repoID string
	id                   string
}

// gdNew pushes a branch with a compose file at each of files, paths under
// gdRoot, and returns the fixture, without its sync. The projects named
// projects are destroyed when the scenario ends.
func gdNew(t *T, g *projGit, label string, files, projects []string) *gdFixture {
	t.Helper()
	d := &gdFixture{g: g, name: t.Name(label), branch: "v360-" + label + "-" + t.Surface}
	gitopsBranch(t, g, d.branch)
	d.write(t, files...)
	for _, p := range projects {
		gitopsDownAndDestroy(t, p)
	}
	d.repoID = Str(projRepoCreate(t, g, label+"-repo"), "id")
	return d
}

// commit pushes a commit that runs script in gdRoot of the clone.
func (d *gdFixture) commit(t *T, script string) {
	t.Helper()
	gitopsCommit(t, d.g, d.branch, "mkdir -p "+gdRoot+"; cd "+gdRoot+"; "+script+"; cd $d")
}

// write commits a compose file at each of files, paths under gdRoot.
func (d *gdFixture) write(t *T, files ...string) {
	t.Helper()
	cmds := make([]string, 0, len(files))
	for _, f := range files {
		cmds = append(cmds, gdWrite(f, gdCompose))
	}
	d.commit(t, strings.Join(cmds, "; "))
}

// params are the arguments of the gitops.create of d with extra added.
func (d *gdFixture) params(extra map[string]any) map[string]any {
	p := map[string]any{
		"name": d.name, "repositoryId": d.repoID, "branch": d.branch, "mode": "discover", "discoverPath": gdRoot, "autoSync": false,
	}
	maps.Copy(p, extra)
	return p
}

// create creates the sync of d and removes every sync of its repository when
// the scenario ends.
func (d *gdFixture) create(t *T, extra map[string]any) map[string]any {
	t.Helper()
	params, call := d.params(extra), t.Must
	if params["discoverPrune"] == true {
		call = t.MustConfirm
	}
	created := call("gitops.create", params)
	d.id = Str(created, "id")
	t.T.Cleanup(func() {
		for range 2 { // the discovery sync, then the children it left
			for _, s := range Items(t.Call("gitops.list", map[string]any{"repositoryId": d.repoID, "limit": -1}, false).Data) {
				t.Call("gitops.delete", map[string]any{"syncId": Str(s, "id")}, true)
			}
		}
	})
	if d.id == "" || Str(created, "mode") != "discover" || Str(created, "projectId") != "" || Str(created, "parentSyncId") != "" {
		t.Fatalf("gitops.create discover = %v", created)
	}
	return created
}

// children are the syncs the discovery sync of d made, by the name of
// their project.
func (d *gdFixture) children(t *T) map[string]map[string]any {
	t.Helper()
	out := map[string]map[string]any{}
	for _, c := range Items(t.Must("gitops.list", map[string]any{"parentSyncId": d.id, "limit": -1})) {
		if Str(c, "parentSyncId") != d.id || Str(c, "mode") != "deploy" || Str(c, "autoSync") != "false" {
			t.Fatalf("gitops.list parentSyncId=%s has %v", d.id, c)
		}
		out[Str(c, "projectName")] = c
	}
	return out
}

// wantChildren checks that the projects of the children are want.
func (d *gdFixture) wantChildren(t *T, when string, want ...string) map[string]map[string]any {
	t.Helper()
	got := d.children(t)
	names := slices.Sorted(maps.Keys(got))
	slices.Sort(want)
	if !slices.Equal(names, want) {
		t.Fatalf("the stacks %s = %v, want %v", when, names, want)
	}
	return got
}

// run runs the sync of d, whose answer must be want.
func (d *gdFixture) run(t *T, when, want string) {
	t.Helper()
	if res := t.MustConfirm("gitops.sync", map[string]any{"syncId": d.id}); Str(res, "success") != "true" || Str(res, "message") != want {
		t.Fatalf("gitops.sync %s = %v, want %q", when, res, want)
	}
}

// update changes the sync of d, which leaves it pending until its next run.
func (d *gdFixture) update(t *T, fields map[string]any) {
	t.Helper()
	fields["syncId"] = d.id
	if upd := t.Must("gitops.update", fields); Str(upd, "lastSyncStatus") != "pending" {
		t.Fatalf("gitops.update(%v) = %v, want it pending", fields, upd)
	}
}

// gitopsDiscover: which compose files become stacks, how they are named,
// what a second run does, and which settings run the sync by themselves.
func gitopsDiscover(t *T, g *projGit) {
	pullTestImage(t)
	one, two, out := t.Name("gd-one"), t.Name("gd-two"), t.Name("gd-out")
	d := gdNew(t, g, "gd", []string{
		one + "/compose.yaml", one + "/deeper/compose.yaml", two + "/sub/docker-compose.yml", out + "/compose.yaml", ".hidden/compose.yaml",
	}, []string{one, two + "-sub", out})
	created := d.create(t, map[string]any{"discoverExclude": []any{out}})
	if Str(created, "lastSyncStatus") != "success" || Str(created, "discoverPath") != gdRoot || Str(created, "discoverExclude") != `["`+out+`"]` {
		t.Fatalf("gitops.create discover = %v", created)
	}
	kids := d.wantChildren(t, "after the creation", one, two+"-sub")
	if Str(kids[one], "name") != d.name+"/"+one || Str(kids[one], "composePath") != gdRoot+"/"+one+"/compose.yaml" ||
		Str(kids[two+"-sub"], "name") != d.name+"/"+two+"/sub" || Str(kids[one], "lastSyncStatus") != "success" || Str(kids[one], "projectId") == "" {
		t.Fatalf("the stacks of the discovery sync = %v", kids)
	}
	list := t.MustResult("gitops.list", map[string]any{"search": d.name}, false)
	if Str(list.Data, "counts.discoverSyncs") != "1" || Str(list.Data, "counts.deploySyncs") != "2" || Str(list.Data, "counts.totalSyncs") != "3" {
		t.Fatalf("gitops.list counts = %v", list.Data["counts"])
	}
	if l := Items(t.Must("gitops.list", map[string]any{"search": d.name, "mode": "discover"})); len(l) != 1 || Str(l[0], "id") != d.id {
		t.Fatalf("gitops.list mode=discover = %v", l)
	}
	d.run(t, "again", "Discovered 2 stack(s): 0 created, 0 synced, 2 unchanged, 0 removed, 0 skipped")
	gitopsDiscoverOnly(t, d, Str(kids[one], "id"))

	// A change waits for the next run, but turning autoSync on starts one. A
	// day between runs keeps the schedule out of the scenario.
	d.update(t, map[string]any{"discoverExclude": []any{}, "redeployPolicy": "always"})
	d.wantChildren(t, "after an update that ran nothing", one, two+"-sub")
	d.update(t, map[string]any{"autoSync": true, "syncInterval": 1440, "envContent": "GD=1"})
	t.Eventually(90*time.Second, "the run that autoSync starts", func() bool { return len(d.children(t)) == 3 })
	t.Eventually(60*time.Second, "the settings of the parent on every stack", func() bool {
		return Str(t.Must("gitops.status", map[string]any{"syncId": d.id}), "lastSyncStatus") == "success"
	})
	for name, k := range d.wantChildren(t, "after the run", one, two+"-sub", out) {
		if Str(k, "redeployPolicy") != "always" || Str(k, "envContent") != "GD=1" {
			t.Fatalf("stack %s does not have its parent's settings: %v", name, k)
		}
	}
	gitopsChildDeleted(t, d, out)
}

// gitopsDiscoverOnly: what the discovery sync d does not have or do itself,
// and what child, the sync of one of its stacks, refuses.
func gitopsDiscoverOnly(t *T, d *gdFixture, child string) {
	t.Helper()
	// The drift is each stack's, the discovery sync has none.
	if st := t.Must("gitops.status", map[string]any{"syncId": d.id, "checkDrift": true}); Str(st, "mode") != "discover" || st["drift"] != nil {
		t.Fatalf("gitops.status checkDrift of a discovery sync = %v", st)
	}
	gitopsAwaitDrift(t, "", child, "in_sync")
	msg := t.MustFail("gitops.update", map[string]any{"syncId": child, "branch": "main"}, false)
	if statusOf(msg) != 400 || !strings.Contains(msg, "a discovered sync takes its settings from its discovery sync; change them there") {
		t.Fatalf("gitops.update of a discovered sync = %s", msg)
	}
	if msg = t.MustFail("gitops.backup_preview", map[string]any{"syncId": d.id}, false); statusOf(msg) != 400 || !strings.Contains(msg, "sync does not back up to Git") {
		t.Fatalf("gitops.backup_preview of a discovery sync = %s", msg)
	}
}

// gitopsChildDeleted deletes the sync of one discovered stack alone: the
// next run makes another, which does not take the project left behind.
func gitopsChildDeleted(t *T, d *gdFixture, name string) {
	child := Str(d.children(t)[name], "id")
	pid := Str(projFindProject(t, name), "id")
	t.MustConfirm("gitops.delete", map[string]any{"syncId": child})
	d.wantTaken(t, "after the sync of one stack was deleted", name)
	if p := projFindProject(t, name); Str(p, "id") != pid || Str(p, "gitOpsManagedBy") != "" {
		t.Fatalf("project %s after its sync was deleted = %v, was %s", name, p, pid)
	}
}

// wantTaken runs the sync of d, which must fail for the stack name alone:
// a project it did not make has that name.
func (d *gdFixture) wantTaken(t *T, when, name string) {
	t.Helper()
	msg := t.MustFail("gitops.sync", map[string]any{"syncId": d.id}, true)
	taken := `cannot create project "` + name + `": a project or directory with that name already exists; refusing to create a duplicate`
	if statusOf(msg) != 500 || !strings.Contains(msg, "Failed to perform GitOps sync: "+d.name+"/"+name+": ") || !strings.HasSuffix(strings.TrimSpace(msg), taken) {
		t.Fatalf("gitops.sync %s = %s, want 500 %q", when, msg, taken)
	}
	for n, k := range d.children(t) {
		status, project := "success", true
		if n == name {
			status, project = "failed", false
		}
		if Str(k, "lastSyncStatus") != status || (Str(k, "projectId") != "") != project {
			t.Fatalf("stack %s %s = %v, want %s", n, when, k, status)
		}
	}
	if st := t.Must("gitops.status", map[string]any{"syncId": d.id}); Str(st, "lastSyncStatus") != "failed" || !strings.Contains(Str(st, "lastSyncError"), taken) {
		t.Fatalf("gitops.status %s = %v", when, st)
	}
}

// gitopsDiscoverRefused: the options Arcane refuses together, and the
// question discoverPrune asks.
func gitopsDiscoverRefused(t *T, g *projGit) {
	d := gdNew(t, g, "gdr", []string{t.Name("gdr-one") + "/compose.yaml"}, []string{t.Name("gdr-one"), t.Name("gdr-dep")})
	const (
		options = `discovery options require mode "discover"`
		single  = "a discovery sync cannot be tied to one project or compose file"
	)
	for _, r := range []struct {
		extra map[string]any
		want  string
	}{
		{map[string]any{"mode": "deploy", "composePath": "stack/compose.yaml"}, options},
		{map[string]any{"composePath": "stack/compose.yaml"}, single},
		{map[string]any{"composeOverridePath": "stack/prod.yaml"}, single},
		{map[string]any{"projectName": "x"}, single},
		{map[string]any{"discoverPath": "/abs"}, "invalid discovery path: "},
		{map[string]any{"discoverPath": "../up"}, "invalid discovery path: "},
		{map[string]any{"discoverInclude": []any{"[a"}}, "invalid discovery pattern: "},
		{map[string]any{"backupPaths": []any{"a"}}, `backup options require mode "backup" or "bidirectional"`},
	} {
		if msg := t.MustFail("gitops.create", d.params(r.extra), false); statusOf(msg) != 400 || !strings.Contains(msg, "Failed to create GitOps sync: ") || !strings.Contains(msg, r.want) {
			t.Fatalf("gitops.create(%v) = %s, want 400 %q", r.extra, msg, r.want)
		}
	}
	if msg := t.MustFail("gitops.create", d.params(map[string]any{"projectId": projUUID()}), true); statusOf(msg) != 400 || !strings.Contains(msg, single) {
		t.Fatalf("gitops.create discover with projectId = %s", msg)
	}
	d.wantsConfirm(t, "gitops.create", d.params(map[string]any{"discoverPrune": true}))
	if l := Items(t.Must("gitops.list", map[string]any{"repositoryId": d.repoID})); len(l) != 0 {
		t.Fatalf("the refused creations left syncs: %v", l)
	}

	d.create(t, nil)
	d.wantsConfirm(t, "gitops.update", map[string]any{"syncId": d.id, "discoverPrune": true})
	if got := t.Must("gitops.get", map[string]any{"syncId": d.id}); Str(got, "discoverPrune") == "true" {
		t.Fatalf("the refused gitops.update turned discoverPrune on: %v", got)
	}
	if msg := t.MustFail("gitops.update", map[string]any{"syncId": d.id, "composePath": "stack/compose.yaml"}, false); statusOf(msg) != 400 || !strings.Contains(msg, single) {
		t.Fatalf("gitops.update composePath of a discovery sync = %s", msg)
	}
	dep := t.Must("gitops.create", map[string]any{
		"name": t.Name("gdr-dep"), "repositoryId": d.repoID, "branch": "main", "composePath": "stack/compose.yaml", "autoSync": false,
	})
	if msg := t.MustFail("gitops.update", map[string]any{"syncId": Str(dep, "id"), "discoverPath": "x"}, false); statusOf(msg) != 400 || !strings.Contains(msg, options) {
		t.Fatalf("gitops.update discoverPath of a deploy sync = %s", msg)
	}
}

// wantsConfirm checks that a call with discoverPrune is refused without
// confirm, with the note that says what later runs delete.
func (d *gdFixture) wantsConfirm(t *T, id string, params map[string]any) {
	t.Helper()
	msg := t.MustFail(id, params, false)
	for _, want := range []string{"discoverPrune is true", "deletes that project's containers and its files", "without asking again"} {
		if !strings.Contains(msg, want) {
			t.Fatalf("%s without confirm = %s, want %q", id, msg, want)
		}
	}
}

// gdProject is a project of gitopsDiscoverRemovals, with its directory on
// the daemon.
type gdProject struct{ name, id, dir string }

// wantLeft checks what a run left of a project whose sync it removed: all
// of it, only no longer managed from Git, or neither record nor files.
func (p gdProject) wantLeft(t *T, when string, pruned bool) {
	t.Helper()
	if !pruned {
		if got := t.Must("project.get", map[string]any{"projectId": p.id}); Str(got, "name") != p.name || Str(got, "gitOpsManagedBy") != "" {
			t.Fatalf("project %s %s = %v, want it kept and no longer managed", p.name, when, got)
		}
	} else {
		mustFailWithStatus(t, "project.get", map[string]any{"projectId": p.id}, false, 404)
	}
	code, out := pbRunOnce(t, p.name+"-ls", map[string]any{"binds": []any{pbProjectsRoot + ":" + pbProjectsRoot + ":ro"}},
		"test -d "+path.Dir(p.dir)+" || exit 9; test -e "+p.dir+" && echo present || echo absent")
	if want := map[bool]string{false: "present", true: "absent"}[pruned]; code != "0" || !strings.Contains(out, want) {
		t.Fatalf("the files of project %s %s: exit %s: %s, want them %s", p.name, when, code, out, want)
	}
}

// gdFind is the project name, whose ID is id.
func gdFind(t *T, name, id string) gdProject {
	t.Helper()
	dir := Str(t.Must("project.get", map[string]any{"projectId": id}), "path")
	if !strings.HasPrefix(dir, pbProjectsRoot+"/") || path.Base(dir) != name {
		t.Fatalf("project.get %s path = %q, want %s under %s", id, dir, name, pbProjectsRoot)
	}
	return gdProject{name, id, dir}
}

// wantDeployed checks what is left of a project that was running: its
// container, unless it was pruned, and its volume in any case.
func (p gdProject) wantDeployed(t *T, when string, pruned bool) {
	t.Helper()
	p.wantLeft(t, when, pruned)
	got := t.Call("container.get", map[string]any{"containerId": p.name + "-app-1"}, false)
	if pruned != got.IsError || !pruned && Str(got.Data, "state.running") != "true" {
		t.Fatalf("the container of project %s %s = %s", p.name, when, got.Text)
	}
	t.Must("volume.get", map[string]any{"volumeName": p.name + "_data"})
}

// gitopsDiscoverRemovals takes stacks away from a discovery sync in every
// way there is, with discoverPrune as prune says. Only a compose file that is
// gone from its directory deletes a project, and moving the directory is
// that too.
func gitopsDiscoverRemovals(t *T, g *projGit, prune bool) {
	pullTestImage(t)
	label := map[bool]string{false: "gdk", true: "gdp"}[prune]
	del, mov, moved := t.Name(label+"-del"), t.Name(label+"-mov"), t.Name(label+"-moved")
	ren, low, exc := t.Name(label+"-ren"), t.Name(label+"-low"), t.Name(label+"-exc")
	for _, v := range []string{del, mov, moved} {
		platformCleanup(t, "volume.delete", map[string]any{"volumeName": v + "_data", "force": true})
	}
	d := gdNew(t, g, label, []string{
		del + "/compose.yaml", mov + "/compose.yaml", ren + "/compose.yaml", low + "/in/compose.yaml", exc + "/compose.yaml",
	}, []string{del, mov, moved, ren, low, low + "-in", exc})
	d.create(t, map[string]any{"discoverPrune": prune})
	project := map[string]gdProject{}
	for name, k := range d.wantChildren(t, "after the creation", del, mov, ren, low+"-in", exc) {
		project[name] = gdFind(t, name, Str(k, "projectId"))
	}
	for _, name := range []string{del, mov} {
		t.Must("project.deploy", map[string]any{"action": "up", "projectId": project[name].id})
	}

	d.commit(t, "git rm -q "+del+"/compose.yaml")
	d.run(t, "after a compose file was deleted", "Discovered 4 stack(s): 0 created, 0 synced, 4 unchanged, 1 removed, 0 skipped")
	project[del].wantDeployed(t, "after its compose file was deleted", prune)

	d.commit(t, "git mv "+mov+" "+moved)
	d.run(t, "after a directory was moved", "Discovered 4 stack(s): 1 created, 1 synced, 3 unchanged, 1 removed, 0 skipped")
	project[mov].wantDeployed(t, "after its directory was moved", prune)
	if p := projFindProject(t, moved); p == nil || Str(p, "status") == "running" {
		t.Fatalf("the project of the new directory = %v, want one that is not started", p)
	}

	d.commit(t, "git mv "+ren+"/compose.yaml "+ren+"/docker-compose.yml")
	d.run(t, "after a compose file was renamed", "Discovered 4 stack(s): 0 created, 1 synced, 3 unchanged, 0 removed, 0 skipped")
	k := d.wantChildren(t, "after a compose file was renamed", moved, ren, low+"-in", exc)[ren]
	if Str(k, "projectId") != project[ren].id || Str(k, "composePath") != gdRoot+"/"+ren+"/docker-compose.yml" {
		t.Fatalf("the renamed stack = %v, want project %s kept", k, project[ren].id)
	}

	d.write(t, low+"/compose.yaml")
	d.run(t, "after a compose file in a parent directory", "Discovered 4 stack(s): 1 created, 1 synced, 3 unchanged, 1 removed, 0 skipped")
	project[low+"-in"].wantLeft(t, "after a compose file above it", false)

	d.update(t, map[string]any{"discoverExclude": []any{exc}})
	d.run(t, "after a stack was excluded", "Discovered 3 stack(s): 0 created, 0 synced, 3 unchanged, 1 removed, 0 skipped")
	project[exc].wantLeft(t, "after it was excluded", false)

	if prune {
		gitopsPruneSource(t, d, project[ren], moved, low)
		return
	}
	gitopsPruneLater(t, d, project[del])
}

// gitopsPruneSource goes on with a pruning sync: another branch that lacks a
// stack leaves its project, a scanned directory that is gone stops the run,
// and one without any compose file deletes every project.
func gitopsPruneSource(t *T, d *gdFixture, ren gdProject, moved, low string) {
	next := d.branch + "-next"
	gitopsPush(t, d.g, "git checkout -qb "+next+" origin/"+d.branch+"; git rm -qr "+gdRoot+"/"+ren.name+"; git commit -qm next; git push -q origin "+next)
	d.update(t, map[string]any{"branch": next})
	d.branch = next
	d.run(t, "after a change of branch", "Discovered 2 stack(s): 0 created, 2 synced, 0 unchanged, 1 removed, 0 skipped")
	ren.wantLeft(t, "after a change to a branch without it", false)
	kids := d.wantChildren(t, "on the other branch", moved, low)
	left := []gdProject{gdFind(t, moved, Str(kids[moved], "projectId")), gdFind(t, low, Str(kids[low], "projectId"))}

	gitopsPush(t, d.g, "git checkout -q "+next+"; git rm -qr "+gdRoot+"; git commit -qm none; git push -q origin "+next)
	msg := t.MustFail("gitops.sync", map[string]any{"syncId": d.id}, true)
	if statusOf(msg) != 500 || !strings.Contains(msg, `failed to scan "/`+gdRoot+`" for compose files`) {
		t.Fatalf("gitops.sync without the scanned directory = %s", msg)
	}
	d.wantChildren(t, "without the scanned directory", moved, low)

	d.commit(t, "echo empty > README.md")
	d.run(t, "without any compose file", "Discovered 0 stack(s): 0 created, 0 synced, 0 unchanged, 2 removed, 0 skipped")
	for _, p := range left {
		p.wantLeft(t, "without any compose file", true)
	}
}

// gitopsPruneLater goes on with a sync that did not prune: turning it on
// deletes nothing of a stack an earlier run let go, and a compose file that
// comes back does not take its old project.
func gitopsPruneLater(t *T, d *gdFixture, del gdProject) {
	if upd := t.MustConfirm("gitops.update", map[string]any{"syncId": d.id, "discoverPrune": true}); Str(upd, "discoverPrune") != "true" {
		t.Fatalf("gitops.update discoverPrune = %v", upd)
	}
	d.run(t, "after discoverPrune was turned on", "Discovered 3 stack(s): 0 created, 0 synced, 3 unchanged, 0 removed, 0 skipped")
	del.wantDeployed(t, "after discoverPrune was turned on", false)

	d.write(t, del.name+"/compose.yaml")
	d.wantTaken(t, "after a compose file came back", del.name)
	del.wantDeployed(t, "after its compose file came back", false)
}

// gitopsPruneAuto: turning autoSync on runs the sync at once, so on a
// pruning one it asks first, and its run deletes the project whose compose
// file is gone.
func gitopsPruneAuto(t *T, g *projGit) {
	pullTestImage(t)
	one, two := t.Name("gda-one"), t.Name("gda-two")
	d := gdNew(t, g, "gda", []string{one + "/compose.yaml", two + "/compose.yaml"}, []string{one, two})
	d.create(t, map[string]any{"discoverPrune": true})
	gone := gdFind(t, one, Str(d.wantChildren(t, "after the creation", one, two)[one], "projectId"))
	d.commit(t, "git rm -qr "+one)

	// A day between runs keeps the schedule out of the scenario.
	on := map[string]any{"syncId": d.id, "autoSync": true, "syncInterval": 1440}
	msg := t.MustFail("gitops.update", on, false)
	for _, want := range []string{`The discovery sync "` + d.name + `" has discoverPrune on and autoSync off.`, "Turning autoSync on runs the sync at once", "confirm"} {
		if !strings.Contains(msg, want) {
			t.Fatalf("gitops.update autoSync of a pruning sync without confirm = %s, want %q", msg, want)
		}
	}
	if got := t.Must("gitops.get", map[string]any{"syncId": d.id}); Str(got, "autoSync") != "false" || Str(got, "syncInterval") == "1440" {
		t.Fatalf("the refused gitops.update changed the sync: %v", got)
	}
	// Another setting of the same sync asks nothing and runs nothing.
	t.Must("gitops.update", map[string]any{"syncId": d.id, "syncInterval": 1440})
	gone.wantManaged(t, "after an update that ran nothing", d.wantChildren(t, "after an update that ran nothing", one, two)[one])

	t.MustConfirm("gitops.update", on)
	t.Eventually(90*time.Second, "the run that autoSync starts", func() bool { return len(d.children(t)) == 1 })
	gone.wantLeft(t, "after the run that autoSync started", true)
	// It is on now, so the same call starts no run and asks nothing.
	t.Must("gitops.update", on)
}

// wantManaged checks that the project is still the one of the sync child.
func (p gdProject) wantManaged(t *T, when string, child map[string]any) {
	t.Helper()
	if got := t.Must("project.get", map[string]any{"projectId": p.id}); Str(got, "name") != p.name || Str(got, "gitOpsManagedBy") != Str(child, "id") {
		t.Fatalf("project %s %s = %v, want it managed by %s", p.name, when, got, Str(child, "id"))
	}
}

// gitopsPruneURL: the repository at another url is the same repository for a
// pruning sync, so its next run deletes every project the new address lacks.
// The change asks first and says so.
func gitopsPruneURL(t *T, g *projGit) {
	pullTestImage(t)
	one, two := t.Name("gdu-one"), t.Name("gdu-two")
	d := gdNew(t, g, "gdu", []string{one + "/compose.yaml", two + "/compose.yaml"}, []string{one, two})
	other := "gdu-" + t.Surface + ".git"
	gitopsPush(t, g, "git init -q --bare /srv/git/"+other+"; git checkout -qb "+d.branch+"-other origin/main; mkdir "+gdRoot+"; echo none > "+gdRoot+
		"/README.md; git add -A; git commit -qm other; git push -q /srv/git/"+other+" HEAD:"+d.branch)
	d.create(t, map[string]any{"discoverPrune": true})
	kids := d.wantChildren(t, "after the creation", one, two)
	projects := []gdProject{gdFind(t, one, Str(kids[one], "projectId")), gdFind(t, two, Str(kids[two], "projectId"))}

	// The url alone asks, before Arcane asks for the token again.
	moved := map[string]any{"id": d.repoID, "url": g.Base + "/" + other}
	msg := t.MustFail("git_repository.update", moved, false)
	if statusOf(msg) == 400 || !strings.Contains(msg, "confirm") || !strings.Contains(msg, "deletes the projects, with their containers and files, whose compose file is not there") {
		t.Fatalf("git_repository.update of the url without confirm = %s", msg)
	}
	if r := gitrepoGet(t, d.repoID); Str(r, "url") != g.URL {
		t.Fatalf("the refused git_repository.update changed the url: %v", r)
	}
	moved["token"] = projGitToken
	t.MustConfirm("git_repository.update", moved)
	for _, p := range projects {
		p.wantManaged(t, "before the run on the new url", kids[p.name])
	}
	d.run(t, "on the new url", "Discovered 0 stack(s): 0 created, 0 synced, 0 unchanged, 2 removed, 0 skipped")
	for _, p := range projects {
		p.wantLeft(t, "after the run on the new url", true)
	}
}

// gitopsDiscoverRoot: a compose file in discoverPath itself is the only
// stack, named after the sync, and takes the sync's own settings.
func gitopsDiscoverRoot(t *T, g *projGit) {
	pullTestImage(t)
	d := gdNew(t, g, "gdo", []string{"compose.yaml", "below/compose.yaml"}, nil)
	gitopsDownAndDestroy(t, d.name)
	d.create(t, map[string]any{"syncDirectory": true, "pullImageAfterSync": true, "redeployAfterSync": true})
	child := d.wantChildren(t, "with a compose file in discoverPath", d.name)[d.name]
	if Str(child, "name") != d.name || Str(child, "composePath") != gdRoot+"/compose.yaml" ||
		Str(child, "syncDirectory") != "true" || Str(child, "pullImageAfterSync") != "true" || Str(child, "redeployAfterSync") != "true" {
		t.Fatalf("the stack of a compose file in discoverPath = %v", child)
	}
}

// gitopsDiscoverCollision: two directories that give one project name stop
// the whole run, a directory that already has a project only its own stack.
func gitopsDiscoverCollision(t *T, g *projGit) {
	pullTestImage(t)
	a, taken, good := t.Name("gdc-a"), t.Name("gdc-taken"), t.Name("gdc-good")
	d := gdNew(t, g, "gdc", []string{a + "/b/compose.yaml", a + "-b/compose.yaml", good + "/compose.yaml"}, []string{a + "-b", good})
	created := d.create(t, nil)
	if Str(created, "lastSyncStatus") != "failed" || !strings.Contains(Str(created, "lastSyncError"), `map to the same project name "`+a+`-b"`) {
		t.Fatalf("gitops.create with two directories of one name = %v", created)
	}
	d.wantChildren(t, "of a run that stopped at the names")
	if msg := t.MustFail("gitops.sync", map[string]any{"syncId": d.id}, true); statusOf(msg) != 500 || !strings.Contains(msg, "map to the same project name") {
		t.Fatalf("gitops.sync with two directories of one name = %s", msg)
	}

	pid := Str(projCreate(t, taken, gitopsCompose("mine"), "", nil, nil), "id")
	d.commit(t, "git rm -qr "+a+"; "+gdWrite(taken+"/compose.yaml", gdCompose))
	d.wantTaken(t, "with a taken directory", taken)
	d.wantChildren(t, "of a run with a taken directory", a+"-b", good, taken)
	if c := gitopsProjectCompose(t, pid); !strings.Contains(c, "mine") {
		t.Fatalf("the run wrote over project %s: %q", taken, c)
	}

	// Another name for the project in the way lets the stack in.
	gitopsDestroyProject(t, taken)
	t.MustConfirm("project.update", map[string]any{"projectId": pid, "name": taken + "-old"})
	d.run(t, "once the directory is free", "Discovered 3 stack(s): 0 created, 1 synced, 2 unchanged, 0 removed, 0 skipped")
	if p := Str(d.children(t)[taken], "projectId"); p == "" || p == pid {
		t.Fatalf("the project of stack %s = %q, want a new one", taken, p)
	}
}

// gitopsDiscoverParentDeleted: deleting the discovery sync leaves its stacks
// as deploy syncs of their own.
func gitopsDiscoverParentDeleted(t *T, g *projGit) {
	pullTestImage(t)
	one := t.Name("gdx-one")
	d := gdNew(t, g, "gdx", []string{one + "/compose.yaml"}, []string{one})
	d.create(t, nil)
	child := d.wantChildren(t, "after the creation", one)[one]
	args := map[string]any{"syncId": Str(child, "id")}
	t.MustConfirm("gitops.delete", map[string]any{"syncId": d.id})
	got := t.Must("gitops.get", args)
	if Str(got, "parentSyncId") != "" || Str(got, "mode") != "deploy" || Str(got, "autoSync") != "false" || Str(got, "projectId") != Str(child, "projectId") {
		t.Fatalf("the stack of a deleted discovery sync = %v", got)
	}
	if p := t.Must("project.get", map[string]any{"projectId": Str(child, "projectId")}); Str(p, "gitOpsManagedBy") != Str(child, "id") {
		t.Fatalf("the project of a deleted discovery sync = %v", p)
	}
	t.Must("gitops.update", map[string]any{"syncId": Str(child, "id"), "syncInterval": 90})
	if res := t.MustConfirm("gitops.sync", args); Str(res, "success") != "true" {
		t.Fatalf("gitops.sync of a stack without its parent = %v", res)
	}
}

// gitopsDiscoverPermission: discoverPrune needs projects:delete in the
// whole environment, and so does what a pruning sync reads from.
func gitopsDiscoverPermission(t *T, g *projGit) {
	pullTestImage(t)
	one := t.Name("gdq-one")
	d := gdNew(t, g, "gdq", []string{one + "/compose.yaml"}, []string{one})
	key := akCreate(t, map[string]any{"name": t.Name("gdq-key"), "permissions": []any{
		akGrant("gitops:list", "0"), akGrant("gitops:read", "0"), akGrant("gitops:create", "0"), akGrant("gitops:update", "0"),
	}})
	as := identityAs(t, arcane.Options{APIKey: Str(key, "key")})
	refused := func(id string, params map[string]any, confirm bool) {
		t.Helper()
		if msg := as.MustFail(id, params, confirm); statusOf(msg) != 403 || !strings.Contains(msg, "projects:delete") {
			t.Fatalf("%s(%v) without projects:delete = %s", id, params, msg)
		}
	}
	refused("gitops.create", d.params(map[string]any{"discoverPrune": true}), true)
	d.create(t, nil)
	as.Must("gitops.update", map[string]any{"syncId": d.id, "branch": d.branch})
	refused("gitops.update", map[string]any{"syncId": d.id, "discoverPrune": true}, true)
	t.MustConfirm("gitops.update", map[string]any{"syncId": d.id, "discoverPrune": true})
	for field, v := range map[string]string{"branch": "main", "repositoryId": d.repoID, "targetType": "project"} {
		refused("gitops.update", map[string]any{"syncId": d.id, field: v}, false)
	}
	as.Must("gitops.update", map[string]any{"syncId": d.id, "syncInterval": 90})
}

// gitopsDiscoverWebhook: a webhook of every sync of a repository runs the
// discovery sync, which runs its stacks, and one that names a stack runs it.
func gitopsDiscoverWebhook(t *T, g *projGit) {
	pullTestImage(t)
	one, two := t.Name("gdw-one"), t.Name("gdw-two")
	d := gdNew(t, g, "gdw", []string{one + "/compose.yaml", two + "/compose.yaml"}, []string{one, two})
	d.create(t, nil)
	kids := d.wantChildren(t, "after the creation", one, two)
	name := t.Name("gdw")
	id, tok := whCreateMany(t, map[string]any{"name": name, "targetType": "gitops", "targetMode": "repository", "repositoryId": d.repoID})
	log := whRun(t, "0", id, name, tok, "success", "1 succeeded, 0 failed, 0 skipped")
	whWantLog(t, log, d.id+": succeeded")
	child := Str(kids[one], "id")
	t.Must("webhook.update", map[string]any{"webhookId": id, "targetMode": "selected", "targetId": child})
	whWantLog(t, whRun(t, "0", id, name, tok, "success", "1 succeeded, 0 failed, 0 skipped"), child+": succeeded")
}

// gitopsCommitVariable: ARCANE_GIT_COMMIT in the compose file of a project
// deployed from Git is the commit it was synced from.
func gitopsCommitVariable(t *T, g *projGit) {
	pullTestImage(t)
	branch := "v360-commit-" + t.Surface
	gitopsBranch(t, g, branch)
	gitopsCommit(t, g, branch, gdWrite("stack/compose.yaml", gdCompose))
	repo := projRepoCreate(t, g, "gcv-repo")
	name := t.Name("gcv")
	gitopsDownAndDestroy(t, name)
	created := t.Must("gitops.create", map[string]any{
		"name": name, "repositoryId": Str(repo, "id"), "branch": branch, "composePath": "stack/compose.yaml", "autoSync": false, "redeployPolicy": "always",
	})
	syncID, pid := Str(created, "id"), Str(created, "projectId")
	t.Cleanup("gitops.delete", map[string]any{"syncId": syncID})
	label := func(ctr string) string {
		t.Helper()
		labels, _ := t.Must("container.get", map[string]any{"containerId": ctr})["labels"].(map[string]any)
		return Str(map[string]any{"v": labels["e2e.commit"]}, "v")
	}
	first := Str(created, "lastSyncCommit")
	if got := label(name + "-app-1"); len(first) != 40 || got != "commit-"+first {
		t.Fatalf("the label of the first run = %q, want commit-%s", got, first)
	}
	gitopsCommit(t, g, branch, "echo x > stack/x.txt")
	t.MustConfirm("gitops.sync", map[string]any{"syncId": syncID})
	second := Str(t.Must("gitops.get", map[string]any{"syncId": syncID}), "lastSyncCommit")
	if got := label(name + "-app-1"); second == first || got != "commit-"+second {
		t.Fatalf("the label of the second run = %q, want commit-%s", got, second)
	}
	t.MustConfirm("project.deploy", map[string]any{"action": "up", "projectId": pid, "forceRecreate": true})
	if got := label(name + "-app-1"); got != "commit-"+second {
		t.Fatalf("the label after project.deploy = %q, want commit-%s", got, second)
	}
	// A variable of that name in the sync wins.
	t.Must("gitops.update", map[string]any{"syncId": syncID, "envContent": "ARCANE_GIT_COMMIT=mine"})
	t.MustConfirm("gitops.sync", map[string]any{"syncId": syncID})
	if got := label(name + "-app-1"); got != "commit-mine" {
		t.Fatalf("the label with a variable of the sync = %q, want commit-mine", got)
	}

	// A project that Git does not manage has none.
	own := t.Name("gcv-own")
	ownID := Str(projCreate(t, own, gdCompose, "", nil, nil), "id")
	t.Must("project.deploy", map[string]any{"action": "up", "projectId": ownID})
	if got := label(own + "-app-1"); got != "commit-" {
		t.Fatalf("the label of a project without a sync = %q, want commit-", got)
	}
}

// gitopsCutCall cuts the call of a sync while its deploy waits for a
// service to be healthy: the run goes on and starts the other one.
func gitopsCutCall(t *T, g *projGit) {
	pullTestImage(t)
	branch := "v360-cut-" + t.Surface
	gitopsBranch(t, g, branch)
	const loop = "    image: busybox:1.37\n    command: [\"sh\", \"-c\", \"trap 'exit 0' TERM; while true; do sleep 1; done\"]\n"
	gitopsCommit(t, g, branch, gdWrite("stack/compose.yaml", "services:\n  slow:\n"+loop+
		"    healthcheck:\n      test: [\"CMD\", \"true\"]\n      interval: 12s\n  app:\n"+loop+
		"    depends_on:\n      slow:\n        condition: service_healthy\n"))
	repo := projRepoCreate(t, g, "gct-repo")
	name := t.Name("gct")
	gitopsDownAndDestroy(t, name)
	created := t.Must("gitops.create", map[string]any{
		"name": name, "repositoryId": Str(repo, "id"), "branch": branch, "composePath": "stack/compose.yaml", "autoSync": false,
	})
	syncID, pid := Str(created, "id"), Str(created, "projectId")
	t.Cleanup("gitops.delete", map[string]any{"syncId": syncID})
	t.Must("gitops.update", map[string]any{"syncId": syncID, "redeployPolicy": "always"})

	ctx, cancel := context.WithTimeout(t.Ctx(), 5*time.Second)
	defer cancel()
	res, err := t.caller.Call(ctx, "gitops.sync", map[string]any{"syncId": syncID}, true)
	if err == nil {
		t.Fatalf("gitops.sync answered before its call was cut: %s", res.Text)
	}
	if rt := t.Must("project.runtime", map[string]any{"projectId": pid}); Str(FindItem(projItems(rt, "runtimeServices"), "name", "app"), "status") == "running" {
		t.Fatalf("the deploy had ended when the call was cut: %v", rt)
	}
	t.Eventually(60*time.Second, "the run of the cut call to end", func() bool {
		return Str(t.Must("gitops.status", map[string]any{"syncId": syncID}), "lastSyncStatus") == "success"
	})
	if _, status := gitopsAppContainer(t, pid); status != "running" {
		t.Fatalf("the run of the cut call left app %s, want running", status)
	}
}

// gitopsDiscoverStacks is a discovery sync that deploys Swarm stacks.
func gitopsDiscoverStacks(t *T, g *projGit) {
	swarmPull(t, "busybox", "1.37")
	t.Cleanup("environment.sync", nil)
	one, two := t.Name("gds-one"), t.Name("gds-two")
	for _, s := range []string{one, two} {
		t.T.Cleanup(func() {
			t.Call("swarm_stack.delete", map[string]any{"name": s}, true)
			t.Eventually(60*time.Second, "stack "+s+" to go", func() bool { return !gdStackUp(t, s) })
			// The stack's last container can hold its volume a little longer.
			t.Eventually(60*time.Second, "the volume of stack "+s+" to go", func() bool {
				t.Call("volume.delete", map[string]any{"volumeName": s + "_data", "force": true}, true)
				return t.Call("volume.get", map[string]any{"volumeName": s + "_data"}, false).IsError
			})
		})
	}
	d := gdNew(t, g, "gds", []string{one + "/compose.yaml", two + "/compose.yaml"}, nil)
	t.Must("environment.sync", nil)
	d.create(t, map[string]any{"targetType": "swarm_stack", "discoverPrune": true})
	kids := d.wantChildren(t, "after the creation", one, two)
	for _, s := range []string{one, two} {
		if Str(kids[s], "targetType") != "swarm_stack" || !gdStackUp(t, s) {
			t.Fatalf("stack %s of the discovery sync = %v", s, kids[s])
		}
	}
	// A stack gets no ARCANE_GIT_COMMIT.
	svc := FindItem(Items(t.Must("swarm_service.list", map[string]any{"search": one})), "name", one+"_app")
	if text := t.MustResult("swarm_service.get", map[string]any{"serviceId": Str(svc, "id")}, false).Text; !strings.Contains(text, `"e2e.commit": "commit-"`) {
		t.Fatalf("the label of the stack is not empty of a commit: %s", text)
	}
	t.Eventually(60*time.Second, "the volume of the second stack", func() bool {
		return !t.Call("volume.get", map[string]any{"volumeName": two + "_data"}, false).IsError
	})
	d.commit(t, "git rm -q "+two+"/compose.yaml")
	d.run(t, "after a compose file was deleted", "Discovered 1 stack(s): 0 created, 0 synced, 1 unchanged, 1 removed, 0 skipped")
	t.Eventually(60*time.Second, "the pruned stack to go", func() bool { return !gdStackUp(t, two) })
	t.Must("volume.get", map[string]any{"volumeName": two + "_data"})
	d.wantChildren(t, "after one was pruned", one)

	// A discovery sync has no stack of its own to remove: Arcane fails, and
	// deletes nothing.
	parent := map[string]any{"syncId": d.id, "removeStack": true}
	if msg := t.MustFail("gitops.delete", parent, true); statusOf(msg) != 500 || !strings.Contains(msg, "Failed to delete GitOps sync") {
		t.Fatalf("gitops.delete removeStack of a discovery sync = %s", msg)
	}
	d.wantChildren(t, "after the delete that failed", one)

	// A stack whose own sync was deleted is not taken back.
	t.MustConfirm("gitops.delete", map[string]any{"syncId": Str(kids[one], "id")})
	if msg := t.MustFail("gitops.sync", map[string]any{"syncId": d.id}, true); statusOf(msg) != 500 || !strings.Contains(msg, `a swarm stack named "`+one+`" already exists; refusing to replace it`) {
		t.Fatalf("gitops.sync after the sync of a stack was deleted = %s", msg)
	}
	t.MustConfirm("gitops.delete", map[string]any{"syncId": d.id})
	if !gdStackUp(t, one) {
		t.Fatalf("stack %s went with its discovery sync", one)
	}
}

// gdStackUp reports whether the Swarm stack exists.
func gdStackUp(t *T, name string) bool {
	t.Helper()
	return !t.Call("swarm_stack.get", map[string]any{"name": name}, false).IsError
}
