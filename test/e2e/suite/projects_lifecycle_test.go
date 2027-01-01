// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

//go:build e2e

package suite

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/arcane-mcp/v3/internal/surfacecall"
)

// projCompose is a one-service project whose log line proves both the env
// file and the compose content reached the containers.
func projCompose(marker string) string {
	return `services:
  web:
    image: busybox:1.37
    command: ["sh", "-c", "echo ` + marker + `-${GREETING}; cat /data/hello.txt; trap 'exit 0' TERM; while true; do sleep 1; done"]
    volumes:
      - ./data:/data:ro
    labels:
      arcane-mcp-e2e: "` + runID + `"
`
}

// projJSON encodes a value as the JSON string a multipart part carries.
func projJSON(t *T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// projCreate creates a project with compose, env and a data/hello.txt file
// and registers its destruction.
func projCreate(t *T, name, compose, env string, tags []string, files map[string]string) map[string]any {
	t.Helper()
	changes := []any{}
	uploads := []any{}
	for path, content := range files {
		changes = append(changes, map[string]any{"operation": "create_file", "relativePath": path, "uploadIndex": len(uploads)})
		uploads = append(uploads, map[string]any{"filename": path[strings.LastIndex(path, "/")+1:], "content": content})
	}
	project := map[string]any{"name": name, "composeContent": compose, "envContent": env}
	if len(tags) > 0 {
		project["tags"] = tags
	}
	params := map[string]any{
		"project":  projJSON(t, project),
		"manifest": projJSON(t, map[string]any{"fileChanges": changes}),
	}
	if len(uploads) > 0 {
		params["files"] = uploads
	}
	created := t.Must("project.create", params)
	id := Str(created, "id")
	if id == "" || Str(created, "name") != name {
		t.Fatalf("project.create = %v", created)
	}
	t.Cleanup("project.destroy", map[string]any{"projectId": id, "removeFiles": true, "removeVolumes": true})
	return created
}

// projTagNames lists the names in a tags array.
func projTagNames(v any) []string {
	var out []string
	list, _ := v.([]any)
	for _, x := range list {
		switch tg := x.(type) {
		case string:
			out = append(out, tg)
		case map[string]any:
			out = append(out, Str(tg, "name"))
		}
	}
	return out
}

// projBlob returns the first embedded resource's content of a result.
func projBlob(res *surfacecall.Result) string {
	for _, c := range res.Raw.Content {
		if r, ok := c.(*mcp.EmbeddedResource); ok && r.Resource != nil {
			if r.Resource.Blob != nil {
				return string(r.Resource.Blob)
			}
			return r.Resource.Text
		}
	}
	if v, ok := res.Data["content"].(string); ok {
		return v
	}
	return ""
}

// projItems returns data[field] as a slice of objects.
func projItems(data map[string]any, field string) []map[string]any {
	return Items(map[string]any{"items": data[field]})
}

func projHas(list []string, s string) bool {
	return slices.Contains(list, s)
}

// TestProjects_Lifecycle drives a Compose project through its whole life on
// the local environment and on a direct agent.
func TestProjects_Lifecycle(t *testing.T) {
	for _, env := range []Env{Local, Agent} {
		t.Run(env.Role, func(t *testing.T) {
			EachSurfaceWith(t, Options{Env: env}, func(t *T) {
				projLifecycle(t, env)
			})
		})
	}
}

// TestProjects_ComposeFields reads back the two compose fields that Arcane
// v2.17.1's compose-go (v2.16.2) added to the six project responses: a
// service's umask (an integer, octal in the file) and a service network's
// use_service_name_alias. The output schema needs no override for them
// (compose-go marshals both as plain JSON); the validator mode checks that.
func TestProjects_ComposeFields(t *testing.T) {
	EachSurface(t, func(t *T) {
		name := t.Name("proj-fields")
		compose := `services:
  web:
    image: busybox:1.37
    umask: "0022"
    networks:
      default:
        use_service_name_alias: false
    labels:
      arcane-mcp-e2e: "` + runID + `"
`
		id := Str(projCreate(t, name, compose, "", nil, nil), "id")
		// project.get leaves services out (for a project that is not running);
		// project.compose always parses the file. Arcane's services list
		// carries no name field: this project has one service.
		got := t.Must("project.compose", map[string]any{"projectId": id})
		svcs := projItems(got, "services")
		if len(svcs) != 1 || Str(svcs[0], "umask") != "18" || Str(svcs[0], "networks.default.use_service_name_alias") != "false" {
			t.Fatalf("project.compose services = %v", got["services"])
		}
	})
}

func projLifecycle(t *T, env Env) {
	pullTestImage(t)
	name := t.Name("proj-" + env.Role)
	tag := "e2e-" + runID + "-" + t.Surface[:3]
	created := projCreate(t, name, projCompose("hello-"+name), "GREETING=world\n", []string{tag},
		map[string]string{"data/hello.txt": "file-" + name + "\n"})
	id := Str(created, "id")
	if names := projTagNames(created["tags"]); !projHas(names, tag) {
		t.Fatalf("project.create tags = %v, want %s", names, tag)
	}

	projLifecycleReads(t, id, name, tag)

	projLifecycleWorkspace(t, id, name)

	up := t.Must("project.deploy", map[string]any{"action": "up", "projectId": id})
	if Str(up, "status") != "completed" {
		t.Fatalf("project.deploy up = %v", up)
	}
	// forceRecreate (like recreateVolumes and removeOrphans) recreates or
	// removes containers: refused without confirm, done with it.
	if msg := t.MustFail("project.deploy", map[string]any{"action": "up", "projectId": id, "forceRecreate": true}, false); !strings.Contains(msg, "destructive when") {
		t.Fatalf("project.deploy up forceRecreate without confirm = %q", msg)
	}
	if up = t.MustConfirm("project.deploy", map[string]any{"action": "up", "projectId": id, "forceRecreate": true}); Str(up, "status") != "completed" {
		t.Fatalf("project.deploy up forceRecreate = %v", up)
	}
	rt := t.Must("project.runtime", map[string]any{"projectId": id})
	if Str(rt, "status") != "running" || Str(rt, "runningCount") != "1" {
		t.Fatalf("project.runtime after up = %v", rt)
	}
	projWaitLogs(t, id, "hello-"+name+"-world", "updated-"+name)

	projLifecycleUpdate(t, id, name)

	projLifecycleTags(t, id, tag)

	// down, archive, unarchive.
	t.MustConfirm("project.lifecycle", map[string]any{"action": "down", "projectId": id})
	rt = t.Must("project.runtime", map[string]any{"projectId": id})
	if Str(rt, "runningCount") != "0" {
		t.Fatalf("project.runtime after down = %v", rt)
	}
	projLifecycleArchive(t, id, name)

	t.MustConfirm("project.destroy", map[string]any{"projectId": id, "removeFiles": true, "removeVolumes": true})
	t.MustFail("project.get", map[string]any{"projectId": id}, false)
}

// projLifecycleReads reads the new, stopped project through every read that
// shows it: get, list, counts, tags, references and compose.
func projLifecycleReads(t *T, id, name, tag string) {
	got := t.Must("project.get", map[string]any{"projectId": id})
	if Str(got, "name") != name || Str(got, "serviceCount") != "1" || Str(got, "status") != "stopped" {
		t.Fatalf("project.get = %v", got)
	}
	list := t.Must("project.list", map[string]any{"search": name})
	if FindItem(Items(list), "id", id) == nil {
		t.Fatalf("project.list does not show %s: %v", name, list)
	}
	counts := t.Must("project.counts", nil)
	if n, _ := counts["totalProjects"].(float64); n < 1 {
		t.Fatalf("project.counts = %v", counts)
	}
	if tags := t.Must("project.tags", nil); FindItem(Items(tags), "name", tag) == nil {
		t.Fatalf("project.tags misses %s: %v", tag, tags)
	}
	if refs := t.Must("project.references", nil); FindItem(Items(refs), "id", id) == nil {
		t.Fatalf("project.references misses %s: %v", id, refs)
	}
	compose := t.Must("project.compose", map[string]any{"projectId": id})
	if !strings.Contains(Str(compose, "composeContent"), "hello-"+name) || Str(compose, "envContent") != "GREETING=world\n" {
		t.Fatalf("project.compose = %v", compose)
	}
}

// projLifecycleArchive archives the project, which takes it out of the default
// list, and unarchives it.
func projLifecycleArchive(t *T, id, name string) {
	t.Must("project.lifecycle", map[string]any{"action": "archive", "projectId": id})
	if list := t.Must("project.list", map[string]any{"search": name}); FindItem(Items(list), "id", id) != nil {
		t.Fatalf("archived project still in the default list: %v", list)
	}
	if list := t.Must("project.list", map[string]any{"search": name, "archived": "true"}); FindItem(Items(list), "id", id) == nil {
		t.Fatalf("archived project missing from archived=true: %v", list)
	}
	t.Must("project.lifecycle", map[string]any{"action": "unarchive", "projectId": id})
	if got := t.Must("project.get", map[string]any{"projectId": id}); Str(got, "isArchived") != "false" {
		t.Fatalf("project.get after unarchive = %v", got)
	}
}

// projLifecycleWorkspace browses the workspace one folder at a time (Arcane
// v3 lists a folder per call, with no file tree revision), reads and
// downloads the uploaded file, then edits it against its baseline and adds
// another one in a single manifest. A stale baseline is a conflict.
func projLifecycleWorkspace(t *T, id, name string) {
	root := t.Must("project.workspace_get", map[string]any{"projectId": id})
	if dir := FindItem(projItems(root, "files"), "relativePath", "data"); dir == nil || Str(dir, "isDirectory") != "true" {
		t.Fatalf("project.workspace_get (top level) = %v", root)
	}
	data := t.Must("project.workspace_get", map[string]any{"projectId": id, "path": "data"})
	if FindItem(projItems(data, "files"), "relativePath", "data/hello.txt") == nil {
		t.Fatalf("project.workspace_get path=data = %v", data)
	}
	original := "file-" + name + "\n"
	file := t.Must("project.workspace_file_get", map[string]any{"projectId": id, "relativePath": "data/hello.txt"})
	if Str(file, "content") != original {
		t.Fatalf("project.workspace_file_get = %v", file)
	}
	// Arcane serves the file as application/octet-stream, so it arrives as
	// an embedded blob next to the metadata.
	dlRes := t.MustResult("project.workspace_file_download", map[string]any{"projectId": id, "relativePath": "data/hello.txt"}, false)
	if Str(dlRes.Data, "filename") != "hello.txt" || projBlob(dlRes) != original {
		t.Fatalf("project.workspace_file_download = %v (blob %q)", dlRes.Text, projBlob(dlRes))
	}
	update := func(baseline string) map[string]any {
		return map[string]any{
			"projectId": id,
			"manifest": projJSON(t, map[string]any{
				"fileChanges": []any{
					map[string]any{"operation": "update_file", "relativePath": "data/hello.txt", "uploadIndex": 0, "baselineIndex": 2},
					map[string]any{"operation": "create_file", "relativePath": "data/extra.txt", "uploadIndex": 1},
				},
			}),
			"files": []any{
				map[string]any{"filename": "hello.txt", "content": "updated-" + name + "\n"},
				map[string]any{"filename": "extra.txt", "content": "extra\n"},
				map[string]any{"filename": "baseline.txt", "content": baseline},
			},
		}
	}
	// A baseline that is not the file's content is a concurrent edit: the
	// whole manifest is refused and rolled back.
	if msg := t.MustFail("project.workspace_update", update("someone else's draft\n"), true); !strings.Contains(strings.ToLower(msg), "conflict") && !strings.Contains(strings.ToLower(msg), "changed") {
		t.Fatalf("project.workspace_update with a stale baseline = %q", msg)
	}
	if data = t.Must("project.workspace_get", map[string]any{"projectId": id, "path": "data"}); FindItem(projItems(data, "files"), "relativePath", "data/extra.txt") != nil {
		t.Fatalf("a refused workspace update left data/extra.txt: %v", data)
	}
	upd := t.MustConfirm("project.workspace_update", update(original))
	if !strings.Contains(Str(upd, "message"), "updated") {
		t.Fatalf("project.workspace_update = %v", upd)
	}
	if data = t.Must("project.workspace_get", map[string]any{"projectId": id, "path": "data"}); FindItem(projItems(data, "files"), "relativePath", "data/extra.txt") == nil {
		t.Fatalf("workspace after update = %v", data)
	}
	if file = t.Must("project.workspace_file_get", map[string]any{"projectId": id, "relativePath": "data/hello.txt"}); Str(file, "content") != "updated-"+name+"\n" {
		t.Fatalf("workspace file after update = %v", file)
	}
}

// projLifecycleUpdate gives the running project new compose content and env,
// applied by redeploy, then restarts, pulls and updates its service.
func projLifecycleUpdate(t *T, id, name string) {
	updated := t.MustConfirm("project.update", map[string]any{
		"projectId":      id,
		"composeContent": projCompose("changed-" + name),
		"envContent":     "GREETING=again\n",
	})
	if Str(updated, "envContent") != "GREETING=again\n" {
		t.Fatalf("project.update = %v", updated)
	}
	compose := t.Must("project.compose", map[string]any{"projectId": id})
	if !strings.Contains(Str(compose, "composeContent"), "changed-"+name) || Str(compose, "envContent") != "GREETING=again\n" {
		t.Fatalf("project.compose after update = %v", compose)
	}
	rd := t.MustConfirm("project.deploy", map[string]any{"action": "redeploy", "projectId": id, "pullPolicy": "never"})
	if Str(rd, "status") != "completed" {
		t.Fatalf("project.deploy redeploy = %v", rd)
	}
	projWaitLogs(t, id, "changed-"+name+"-again")

	t.Must("project.lifecycle", map[string]any{"action": "restart", "projectId": id, "services": []any{"web"}})
	pl := t.Must("project.deploy", map[string]any{"action": "pull", "projectId": id})
	if Str(pl, "status") != "completed" {
		t.Fatalf("project.deploy pull = %v", pl)
	}
	if updates := t.Must("project.updates", map[string]any{"projectId": id}); Str(updates, "id") != id {
		t.Fatalf("project.updates = %v", updates)
	}
	// busybox:1.37 was just pulled, so the check finds it current.
	chk := t.Must("updater.project_check", map[string]any{"projectId": id})
	if Str(chk, "hasUpdate") != "false" || Str(chk, "imageRefs") != `["busybox:1.37"]` {
		t.Fatalf("updater.project_check = %v", chk)
	}
	us := t.MustConfirm("project.lifecycle", map[string]any{"action": "updateservices", "projectId": id, "services": []any{"web"}})
	if !strings.Contains(Str(us, "message"), "updated") {
		t.Fatalf("project.lifecycle updateservices = %v", us)
	}
}

// projLifecycleTags attaches a second tag, then detaches the first.
func projLifecycleTags(t *T, id, tag string) {
	tag2 := tag + "-b"
	tu := t.Must("project.tags_update", map[string]any{"projectId": id, "name": tag2, "attached": true, "color": "blue"})
	if names := projTagNames(tu["tags"]); !projHas(names, tag2) {
		t.Fatalf("project.tags_update = %v", tu)
	}
	got := t.Must("project.get", map[string]any{"projectId": id})
	if names := projTagNames(got["tags"]); !projHas(names, tag) || !projHas(names, tag2) {
		t.Fatalf("project tags after attach = %v", names)
	}
	t.Must("project.tags_update", map[string]any{"projectId": id, "name": tag, "attached": false})
	got = t.Must("project.get", map[string]any{"projectId": id})
	if names := projTagNames(got["tags"]); projHas(names, tag) || !projHas(names, tag2) {
		t.Fatalf("project tags after detach = %v", names)
	}
	if list := t.Must("project.list", map[string]any{"tags": tag2}); FindItem(Items(list), "id", id) == nil {
		t.Fatalf("project.list tags=%s misses the project: %v", tag2, list)
	}
}

// projWaitLogs waits until the project's logs contain every marker.
func projWaitLogs(t *T, id string, markers ...string) {
	t.Helper()
	var last map[string]any
	t.Eventually(45*time.Second, "project logs "+strings.Join(markers, ", "), func() bool {
		last = t.Must("project.logs", map[string]any{"projectId": id, "tail": "50", "seconds": 1})
		lines := Str(last, "lines")
		for _, m := range markers {
			if !strings.Contains(lines, m) {
				return false
			}
		}
		return true
	})
}

// projOneShot is a compose file with the service web, which keeps running and
// has the extra keys web, and the service once, which ends at once with code.
func projOneShot(code, web string) string {
	return "services:\n  web:\n    image: busybox:1.37\n    command: [\"sleep\", \"3600\"]\n    stop_signal: SIGKILL\n" + web +
		"  once:\n    image: busybox:1.37\n    command: [\"sh\", \"-c\", \"exit " + code + "\"]\n"
}

// Arcane looks at the containers half a second after it started them, and
// again only while one is starting, so a service may end after its only look.
// With projAfterOnce web starts once the other service has ended, and with
// projChecked web is starting until its first check, 30 seconds later.
const (
	projAfterOnce = "    depends_on:\n      once:\n        condition: service_completed_successfully\n"
	projChecked   = "    healthcheck:\n      test: [\"CMD\", \"true\"]\n"
)

// projOwnJSON is a compose file that is never deployed, whose service typed
// has every field that compose-go writes to JSON in a form of its own and not
// as Arcane's document declares it (internal/openapi output_overrides.go).
const projOwnJSON = `services:
  typed:
    image: busybox:1.37
    mem_limit: 64m
    stop_grace_period: 90s
    healthcheck:
      test: ["CMD", "true"]
      interval: 30s
    configs:
      - {source: conf, target: /conf.txt, mode: 0440}
    secrets:
      - {source: pass, target: pass, mode: 0400}
    ulimits:
      nproc: 65535
      nofile: {soft: 20000, hard: 40000}
    extra_hosts:
      - "db.test:10.0.0.9"
      - "six.test:::1"
    blkio_config:
      device_read_bps:
        - {path: /dev/sda, rate: 1mb}
    build:
      context: .
      ssh: [default, "key=/run/agent.sock"]
      extra_hosts: ["ci.test:10.0.0.8"]
      secrets:
        - {source: pass, mode: 0400}
      ulimits:
        nproc: 100
        nofile: {soft: 200, hard: 400}
configs:
  conf: {content: hello}
secrets:
  pass: {file: ./pass.txt}
`

// projOwnJSONWant is what Arcane sends for the service typed, by the path of
// each field in its config.
var projOwnJSONWant = map[string]string{
	"mem_limit":            "67108864",
	"stop_grace_period":    "1m30s",
	"healthcheck.interval": "30s",
	"configs":              `[{"mode":"0440","source":"conf","target":"/conf.txt"}]`,
	"secrets":              `[{"mode":"0400","source":"pass","target":"pass"}]`,
	"ulimits":              `{"nofile":{"hard":40000,"soft":20000},"nproc":65535}`,
	"extra_hosts":          `["db.test=10.0.0.9","six.test=::1"]`,
	"blkio_config":         `{"device_read_bps":[{"Path":"/dev/sda","Rate":"1048576"}],"weight":0}`,
	"build.ssh":            `["default","key=/run/agent.sock"]`,
	"build.extra_hosts":    `["ci.test=10.0.0.8"]`,
	"build.secrets":        `[{"mode":"0400","source":"pass"}]`,
	"build.ulimits":        `{"nofile":{"hard":400,"soft":200},"nproc":100}`,
}

// projCheckOwnJSON gives the project the compose file projOwnJSON and checks
// that the structured result of each action that returns its services has the
// values Arcane sends: a field the output schema does not take is null there.
func projCheckOwnJSON(t *T, id string) {
	t.Helper()
	updated := t.MustConfirm("project.update", map[string]any{"projectId": id, "composeContent": projOwnJSON})
	runtime := t.Must("project.runtime", map[string]any{"projectId": id})
	compose := t.Must("project.compose", map[string]any{"projectId": id})
	for from, services := range map[string][]map[string]any{
		"project.update":  projItems(updated, "services"),
		"project.compose": projItems(compose, "services"),
		"project.runtime": projItems(runtime, "runtimeServices"),
	} {
		if len(services) != 1 {
			t.Errorf("%s has %d services, want typed alone: %v", from, len(services), services)
			continue
		}
		cfg := services[0]
		if from == "project.runtime" {
			cfg, _ = cfg["serviceConfig"].(map[string]any)
		}
		for path, want := range projOwnJSONWant {
			if got := Str(cfg, path); got != want {
				t.Errorf("%s: %s = %s, want %s", from, path, got, want)
			}
		}
	}
}

// projOneShotStatus checks the status of a project of projOneShot whose
// service once has ended: one of its two services counts as running.
func projOneShotStatus(t *T, id, want string) {
	t.Helper()
	for action, p := range map[string]map[string]any{
		"project.runtime": t.Must("project.runtime", map[string]any{"projectId": id}),
		"project.get":     t.Must("project.get", map[string]any{"projectId": id}),
		"project.list":    FindItem(Items(t.Must("project.list", map[string]any{"status": want, "limit": -1})), "id", id),
	} {
		if Str(p, "status") != want || Str(p, "runningCount") != "1" || Str(p, "serviceCount") != "2" {
			t.Fatalf("%s of a project with a service that ended = %v, want %s with 1 of 2 services running", action, p, want)
		}
	}
}

// TestProjects_OneShot deploys a project with a service that ends by itself.
// Since Arcane v3.5.1 (#5943) exit code 0 is a success, which an older one
// reported as a failed deploy. Since v3.6.0 (#6102) the project then counts as
// running when another service waits for that one to end, and still as
// partially running when none does, as every such project did before. Another
// code still fails the deploy. Before the project exists on
// Docker, its compose file has the values that compose-go writes in a form of
// its own, durations among them, which the output schemas must take.
func TestProjects_OneShot(t *testing.T) {
	EachSurface(t, func(t *T) {
		pullTestImage(t)
		id := Str(projCreate(t, t.Name("proj-oneshot"), projOneShot("0", projAfterOnce), "", nil, nil), "id")
		projCheckOwnJSON(t, id)
		t.MustConfirm("project.update", map[string]any{"projectId": id, "composeContent": projOneShot("0", projAfterOnce)})
		for _, step := range []struct {
			action  string
			confirm bool
		}{{"up", false}, {"redeploy", true}} {
			res := t.MustResult("project.deploy", map[string]any{"projectId": id, "action": step.action}, step.confirm)
			if Str(res.Data, "status") != "completed" {
				t.Fatalf("project.deploy %s with a service that exits 0 = %s", step.action, res.Text)
			}
			projOneShotStatus(t, id, "running")
		}
		t.MustConfirm("project.update", map[string]any{"projectId": id, "composeContent": projOneShot("0", projChecked)})
		t.Must("project.deploy", map[string]any{"projectId": id, "action": "up"})
		projOneShotStatus(t, id, "partially running")
		// The label makes a new container of web, which is starting again.
		t.MustConfirm("project.update", map[string]any{"projectId": id, "composeContent": projOneShot("3", projChecked+"    labels: [\"again\"]\n")})
		if msg := t.MustFail("project.deploy", map[string]any{"projectId": id, "action": "up"}, false); !strings.Contains(msg, "-once-1 exited (3)") {
			t.Fatalf("project.deploy with a service that exits 3 = %s", msg)
		}
	})
}

// TestProjects_BuildKitOnPodman: Podman has no BuildKit, so since Arcane
// v3.5.1 (#5981) a Dockerfile that needs it is refused with a message that
// says so, while a plain one builds.
func TestProjects_BuildKitOnPodman(t *testing.T) {
	EachSurfaceWith(t, Options{Env: Podman}, func(t *T) {
		pullTestImage(t)
		name := t.Name("proj-podbuild")
		image := "localhost/" + name + "-img:e2e"
		compose := "services:\n  plain:\n    build: ./plain\n    image: " + image + "\n  kit:\n    build: ./kit\n    image: " + image + "-kit\n"
		id := Str(projCreate(t, name, compose, "", nil, map[string]string{
			"plain/Dockerfile": "FROM docker.io/library/busybox:1.37\nRUN echo " + name + " > /built.txt\n",
			"kit/Dockerfile":   "FROM docker.io/library/busybox:1.37\nRUN --mount=type=cache,target=/c echo " + name + " > /built.txt\n",
		}), "id")
		t.Cleanup("image.delete", map[string]any{"imageId": image, "force": true})
		if msg := t.MustFail("project.build", map[string]any{"projectId": id, "services": []any{"kit"}, "load": true}, false); !strings.Contains(msg, "this Dockerfile needs BuildKit, which Podman does not provide") {
			t.Fatalf("project.build of a BuildKit Dockerfile on Podman = %s", msg)
		}
		if res := t.Must("project.build", map[string]any{"projectId": id, "services": []any{"plain"}, "load": true}); Str(res, "status") != "completed" {
			t.Fatalf("project.build on Podman = %v", res)
		}
		if FindItem(Items(t.Must("image.list", map[string]any{"search": name + "-img"})), "repoTags", image) == nil {
			t.Fatalf("built image %s not listed on Podman", image)
		}
	})
}

// TestProjects_Build builds a project's image from a Dockerfile in its
// workspace.
func TestProjects_Build(t *testing.T) {
	EachSurface(t, func(t *T) {
		pullTestImage(t)
		name := t.Name("proj-build")
		image := name + "-img:e2e"
		compose := "services:\n  built:\n    build: ./ctx\n    image: " + image + "\n    pull_policy: build\n"
		created := projCreate(t, name, compose, "", nil, map[string]string{
			"ctx/Dockerfile": "FROM busybox:1.37\nRUN echo built-" + name + " > /built.txt\n",
		})
		id := Str(created, "id")
		t.Cleanup("image.delete", map[string]any{"imageId": image, "force": true})
		if got := t.Must("project.get", map[string]any{"projectId": id}); Str(got, "hasBuildDirective") != "true" {
			t.Fatalf("project.get hasBuildDirective = %v", got)
		}
		res := t.Must("project.build", map[string]any{"projectId": id, "services": []any{"built"}, "load": true})
		if Str(res, "status") != "completed" {
			t.Fatalf("project.build = %v", res)
		}
		imgs := t.Must("image.list", map[string]any{"search": name + "-img"})
		if FindItem(Items(imgs), "repoTags", image) == nil {
			t.Fatalf("built image %s not listed: %v", image, imgs)
		}
	})
}
