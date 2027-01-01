// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

//go:build e2e

package suite

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jmrplens/arcane-mcp/v3/test/e2e/harness"
)

// This file holds the project scenarios of Arcane v3: projects
// directories, labeled URLs, export and import with volume data, transfers
// between environments and Compose jobs. Resources are named
// mcpe2e-project-<run>-<surface>-<label>.

// pv3Name names a resource of this file's scenarios.
func pv3Name(t *T, label string) string {
	return fmt.Sprintf("mcpe2e-project-%s-%s-%s", runID, t.Surface[:3], label)
}

// pv3EnvID is the ID of an environment of manager a.
func pv3EnvID(t *T, role string) string {
	t.Helper()
	mgr, err := estate.Manager(harness.ManagerA)
	if err != nil {
		t.Fatal(err)
	}
	id, err := mgr.EnvironmentID(role)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

// pv3RoomyAgent enrolls an agent environment of this test's own, its
// Arcane agent running in the estate's primary daemon with its data
// directory and its temporary directory (where uploads are staged,
// os.TempDir()/arcane-uploads) on tmpfs mounts, and returns its ID. Arcane stages a project archive
// only while a reserve of 5% of the disk it writes to (at least 1 GiB) stays
// free (pkg/projects.FreeSpaceBudget): the estate's managers and agents
// write to the host's disk, whose reserve the shared host is often below,
// while this agent's reserve is 1 GiB of tmpfs mounts that are nearly empty. Its
// projects directory is on the tmpfs too, so its projects must not
// bind-mount their files. The agent shares the daemon's network namespace
// to reach manager a by its compose name, and manages the shared daemon, as
// every estate environment but the Swarm one does. Everything is removed
// when t ends, the agent image too when the daemon did not have it. It
// returns "" when pulling the image was excused (pv3Pull): the test ends.
func pv3RoomyAgent(t *testing.T) string {
	t.Helper()
	return pv3Agent(t, newT(t, "dynamic", Options{Env: Local}), "agent", "")
}

// pv3Agent enrolls the agent of pv3RoomyAgent, named after label, managing
// the daemon at dockerHost (the estate's primary daemon when empty).
func pv3Agent(t *testing.T, h *T, label, dockerHost string) string {
	t.Helper()
	const repo = "ghcr.io/getarcaneapp/agent"
	if !pv3Pull(t, h, "", repo, estate.ArcaneVersion, true) {
		return ""
	}
	name := fmt.Sprintf("mcpe2e-project-%s-%s", runID, label)
	env := h.Call("environment.create", map[string]any{"name": name}, false)
	envID := Str(env.Data, "id")
	if env.IsError || envID == "" {
		t.Fatalf("environment.create: %s", env.Text)
	}
	h.Cleanup("environment.delete", map[string]any{"environmentId": envID})
	snip := h.Call("environment.deployment_snippets", map[string]any{"environmentId": envID}, false)
	token := Str(snip.Data, "enrollmentToken")
	if snip.IsError || token == "" {
		t.Fatalf("environment.deployment_snippets: %s", snip.Text)
	}
	agentEnv := []any{
		"ARCANE_AGENT=true", "ARCANE_AGENT_TOKEN=" + token, "ARCANE_MANAGER_API_URL=http://arcane-a:3552",
		"ARCANE_ANALYTICS_ENABLED=false", "ARCANE_UPDATE_CHECK_ENABLED=false",
	}
	binds := []any{"/var/run/docker.sock:/var/run/docker.sock"}
	if dockerHost != "" {
		agentEnv, binds = append(agentEnv, "DOCKER_HOST="+dockerHost), []any{}
	}
	ctr := h.Call("container.create", map[string]any{
		"name":   name,
		"image":  repo + ":" + estate.ArcaneVersion,
		"env":    agentEnv,
		"labels": map[string]any{"arcane-mcp-e2e": runID},
		"hostConfig": map[string]any{
			"networkMode": "host",
			"binds":       binds,
			"mounts": []any{
				map[string]any{"type": "tmpfs", "source": "", "target": "/app/data"},
				map[string]any{"type": "tmpfs", "source": "", "target": "/tmp"},
			},
		},
	}, false)
	ctrID := Str(ctr.Data, "id")
	if ctr.IsError || ctrID == "" {
		t.Fatalf("container.create (agent): %s", ctr.Text)
	}
	h.Cleanup("container.delete", map[string]any{"containerId": ctrID, "force": true, "volumes": true})
	deadline := time.Now().Add(90 * time.Second)
	for {
		got := h.Call("environment.get", map[string]any{"environmentId": envID}, false)
		if !got.IsError && Str(got.Data, "status") == "online" && Str(got.Data, "connected") == "true" {
			return envID
		}
		if time.Now().After(deadline) {
			logs := h.Call("container.logs", map[string]any{"containerId": ctrID, "tail": "30"}, false)
			t.Fatalf("the tmpfs agent did not come online: %s\nagent logs: %s", got.Text, logs.Text)
		}
		time.Sleep(time.Second)
	}
}

// pv3On returns args with environmentId set to envID.
func pv3On(envID string, args map[string]any) map[string]any {
	args["environmentId"] = envID
	return args
}

// pv3Create creates a project on envID and registers its destruction.
func pv3Create(t *T, envID, name, compose, env string) string {
	t.Helper()
	created := t.Must("project.create", pv3On(envID, map[string]any{
		"project":  projJSON(t, map[string]any{"name": name, "composeContent": compose, "envContent": env}),
		"manifest": projJSON(t, map[string]any{"fileChanges": []any{}}),
	}))
	id := Str(created, "id")
	if id == "" || Str(created, "name") != name {
		t.Fatalf("project.create on %s = %v", envID, created)
	}
	t.Cleanup("project.destroy", pv3On(envID, map[string]any{"projectId": id, "removeFiles": true, "removeVolumes": true}))
	return id
}

// pv3WaitLogs waits until the logs of a project of envID hold marker.
func pv3WaitLogs(t *T, envID, id, marker string) {
	t.Helper()
	t.Eventually(60*time.Second, "project logs "+marker, func() bool {
		got := t.Must("project.logs", pv3On(envID, map[string]any{"projectId": id, "tail": "50", "seconds": 1}))
		return strings.Contains(Str(got, "lines"), marker)
	})
}

// pv3WaitActivity waits until an activity of envID ends and returns it.
func pv3WaitActivity(t *T, envID, activityID string, timeout time.Duration) map[string]any {
	t.Helper()
	var last map[string]any
	t.Eventually(timeout, "activity "+activityID+" to finish", func() bool {
		last = t.Must("activity.get", map[string]any{"environmentId": envID, "activityId": activityID})
		switch Str(last, "activity.status") {
		case "queued", "running":
			return false
		}
		return true
	})
	return last
}

// pv3VolumeCompose is a project whose service keeps a marker in a named
// volume: the first start writes MARK from the .env into it, and every start
// logs what the volume holds. Its x-arcane block carries a labeled URL and a
// plain one (Arcane v3.2.0, #4931).
func pv3VolumeCompose() string {
	return `services:
  app:
    image: busybox:1.37
    environment:
      MARK: "${MARK}"
    command: ["sh", "-c", "[ -f /data/marker ] || echo $$MARK > /data/marker; echo seen-$$(cat /data/marker); trap 'exit 0' TERM; while true; do sleep 1; done"]
    volumes:
      - store:/data
    labels:
      arcane-mcp-e2e: "` + runID + `"
volumes:
  store: {}
x-arcane:
  urls:
    - url: https://shop.example.com
      label: Shop
    - https://admin.example.com
`
}

// TestProjectV3_DirectoriesAndURLs reads the projects directories of the
// local environment (both views answer the same list) and the labeled URLs
// of a project.
func TestProjectV3_DirectoriesAndURLs(t *testing.T) {
	EachSurface(t, func(t *T) {
		name := pv3Name(t, "urls")
		created := projCreate(t, name, pv3VolumeCompose(), "MARK=m\n", nil, nil)
		dirs := t.Must("project.directories", map[string]any{"view": "projects"})
		var primary map[string]any
		for _, d := range Items(dirs) {
			if Str(d, "primary") == "true" {
				primary = d
			}
		}
		if primary == nil || Str(primary, "enabled") != "true" || Str(primary, "exists") != "true" ||
			!strings.HasPrefix(Str(created, "path"), Str(primary, "containerPath")+"/") {
			t.Fatalf("project.directories = %v, project path %s", dirs, Str(created, "path"))
		}
		// notMounted (since Arcane v3.2.1, a directory on none of the Arcane
		// container's mounts) is not asserted: the manager runs outside the
		// daemon it manages, so it takes any Arcane container it finds there,
		// such as another scenario's throwaway manager, for its own and keeps
		// that one's mounts until it restarts.
		if settings := t.Must("project.directories", map[string]any{"view": "settings"}); FindItem(Items(settings), "containerPath", Str(primary, "containerPath")) == nil {
			t.Fatalf("project.directories view=settings = %v", settings)
		}
		got := t.Must("project.get", map[string]any{"projectId": Str(created, "id")})
		urls := projItems(got, "urls")
		if len(urls) != 2 || Str(urls[0], "url") != "https://shop.example.com" || Str(urls[0], "label") != "Shop" ||
			Str(urls[1], "url") != "https://admin.example.com" || Str(urls[1], "label") != "" {
			t.Fatalf("project.get urls = %v", got["urls"])
		}
	})
}

// TestProjectV3_Archives runs the archive actions on a tmpfs agent of its
// own (pv3RoomyAgent): export and import with volume data, and a transfer
// that lands.
func TestProjectV3_Archives(t *testing.T) {
	envID := pv3RoomyAgent(t)
	if envID == "" {
		return
	}
	t.Run("export_import", func(t *testing.T) {
		EachSurface(t, func(t *T) { pv3ExportImport(t, envID) })
	})
	t.Run("transfer", func(t *testing.T) {
		EachSurface(t, func(t *T) { pv3TransferLands(t, envID) })
	})
}

// pv3ExportImport exports a running project with the data of its named
// volume (stopping it for the copy) and imports the bundle as a new
// project, whose volume holds the original data.
func pv3ExportImport(t *T, envID string) {
	name := pv3Name(t, "exp")
	id := pv3Create(t, envID, name, pv3VolumeCompose(), "MARK=orig-"+name+"\n")
	if up := t.Must("project.deploy", pv3On(envID, map[string]any{"action": "up", "projectId": id})); Str(up, "status") != "completed" {
		t.Fatalf("project.deploy up = %v", up)
	}
	pv3WaitLogs(t, envID, id, "seen-orig-"+name)

	opts := t.Must("project.export_options", pv3On(envID, map[string]any{"projectId": id}))
	store := FindItem(projItems(opts, "volumes"), "key", "store")
	if store == nil || Str(store, "included") != "true" || Str(store, "kind") != "named" || Str(opts, "running") != "true" {
		t.Fatalf("project.export_options = %v", opts)
	}

	session := t.Must("project.export", pv3On(envID, map[string]any{"projectId": id, "volumes": []any{"store"}, "stopProject": true}))
	uploadID := Str(session, "id")
	if uploadID == "" || Str(session, "kind") != "project-archive" || Str(session, "complete") != "true" {
		t.Fatalf("project.export = %v", session)
	}
	// stopProject starts the project again after the copy.
	t.Eventually(60*time.Second, "the exported project to run again", func() bool {
		return Str(t.Must("project.runtime", pv3On(envID, map[string]any{"projectId": id})), "status") == "running"
	})

	copyName := pv3Name(t, "imp")
	imported := t.Must("project.import", pv3On(envID, map[string]any{"uploadId": uploadID, "name": copyName}))
	copyID := Str(imported, "id")
	if copyID == "" || copyID == id || Str(imported, "name") != copyName || Str(imported, "status") != "stopped" {
		t.Fatalf("project.import = %v", imported)
	}
	t.Cleanup("project.destroy", pv3On(envID, map[string]any{"projectId": copyID, "removeFiles": true, "removeVolumes": true}))
	// The bundle carried the files: the compose content came along.
	if c := t.Must("project.compose", pv3On(envID, map[string]any{"projectId": copyID})); !strings.Contains(Str(c, "composeContent"), "seen-") {
		t.Fatalf("imported project.compose = %v", c)
	}
	// A new MARK would be written into an empty volume: the copy still
	// logs the original one, so the volume data was restored.
	t.MustConfirm("project.update", pv3On(envID, map[string]any{"projectId": copyID, "envContent": "MARK=new-" + name + "\n"}))
	if up := t.Must("project.deploy", pv3On(envID, map[string]any{"action": "up", "projectId": copyID})); Str(up, "status") != "completed" {
		t.Fatalf("project.deploy up of the import = %v", up)
	}
	pv3WaitLogs(t, envID, copyID, "seen-orig-"+name)
	// The session was consumed.
	t.MustFail("project.import", pv3On(envID, map[string]any{"uploadId": uploadID, "name": copyName + "-again"}), false)

	// The import restored the volume through a volume helper container that
	// stays up for volumeHelperIdleTimeout minutes. Since Arcane v3.4.0
	// (#5378) project.destroy stops it first, so the volume goes with the
	// project: before, compose skipped it as in use and it stayed.
	vol := copyName + "_store"
	if FindItem(Items(t.Must("volume.list", pv3On(envID, map[string]any{"search": copyName}))), "name", vol) == nil {
		t.Fatalf("volume.list misses the restored volume %s before the destroy", vol)
	}
	t.MustConfirm("project.destroy", pv3On(envID, map[string]any{"projectId": copyID, "removeFiles": true, "removeVolumes": true}))
	if v := FindItem(Items(t.Must("volume.list", pv3On(envID, map[string]any{"search": copyName}))), "name", vol); v != nil {
		t.Fatalf("the restored volume %s outlived project.destroy with removeVolumes: %v", vol, v)
	}
}

// pv3TransferLands copies a project to its own environment under another
// name (a target may be the source environment) and finds the copy there,
// the source kept.
func pv3TransferLands(t *T, envID string) {
	name := pv3Name(t, "tsrc")
	compose := "services:\n  app:\n    image: busybox:1.37\n    command: [\"sleep\", \"3600\"]\n    labels:\n      arcane-mcp-e2e: \"" + runID + "\"\n"
	id := pv3Create(t, envID, name, compose, "")
	target := pv3Name(t, "tdst")
	req := pv3On(envID, map[string]any{"projectId": id, "targetEnvironmentId": envID, "name": target, "mode": "copy"})
	if pre := t.Must("project.transfer_preflight", req); Str(pre, "allowed") != "true" {
		t.Fatalf("project.transfer_preflight to the same environment = %v", pre)
	}
	started := t.Must("project.transfer", req)
	actID := Str(started, "activityId")
	if actID == "" {
		t.Fatalf("project.transfer = %v", started)
	}
	if done := pv3WaitActivity(t, envID, actID, 3*time.Minute); Str(done, "activity.status") != "success" {
		t.Fatalf("transfer activity %s ended %s: %v", actID, Str(done, "activity.status"), done)
	}
	copied := FindItem(Items(t.Must("project.list", pv3On(envID, map[string]any{"name": target}))), "name", target)
	if copied == nil {
		t.Fatalf("project.list misses the transferred %s", target)
	}
	t.Cleanup("project.destroy", pv3On(envID, map[string]any{"projectId": Str(copied, "id"), "removeFiles": true, "removeVolumes": true}))
	if c := t.Must("project.compose", pv3On(envID, map[string]any{"projectId": Str(copied, "id")})); !strings.Contains(Str(c, "composeContent"), "sleep") {
		t.Fatalf("project.compose of the copy = %v", c)
	}
	if got := t.Must("project.get", pv3On(envID, map[string]any{"projectId": id})); Str(got, "name") != name {
		t.Fatalf("project.get of the source after the copy = %v", got)
	}
}

// TestProjectV3_Transfer prepares a copy of a project from the local
// environment to the Swarm environment (another daemon): the preflight finds
// the project's external volume missing there, transfer_resource_create
// creates it, and the preflight then allows the copy. A volume rather
// than a network: Arcane copies a network's IPAM subnets, and the Swarm
// daemon already uses the pool the local daemon hands out.
func TestProjectV3_Transfer(t *testing.T) {
	EachSurface(t, func(t *T) {
		swarmID := pv3EnvID(t, harness.RoleSwarm)
		volName := pv3Name(t, "vol")
		t.Must("volume.create", map[string]any{"name": volName, "labels": map[string]any{"arcane-mcp-e2e": runID}})
		t.Cleanup("volume.delete", map[string]any{"volumeName": volName, "force": true})

		name := pv3Name(t, "src")
		compose := `services:
  app:
    image: busybox:1.37
    command: ["sleep", "3600"]
    volumes:
      - shared:/shared
    labels:
      arcane-mcp-e2e: "` + runID + `"
volumes:
  shared:
    external: true
    name: ` + volName + `
`
		id := Str(projCreate(t, name, compose, "", nil, nil), "id")
		target := pv3Name(t, "dst")
		req := map[string]any{"projectId": id, "targetEnvironmentId": swarmID, "name": target, "mode": "copy"}

		pre := t.Must("project.transfer_preflight", req)
		missing := FindItem(projItems(pre, "checks"), "resource", volName)
		if Str(pre, "allowed") != "false" || Str(pre, "projectName") != name || missing == nil || Str(missing, "severity") != "error" {
			t.Fatalf("project.transfer_preflight = %v", pre)
		}
		// A blocked transfer is refused, and a move needs confirm.
		if msg := t.MustFail("project.transfer", req, false); !strings.Contains(msg, volName) {
			t.Fatalf("project.transfer while blocked = %q", msg)
		}
		move := map[string]any{"projectId": id, "targetEnvironmentId": swarmID, "name": target, "mode": "move"}
		if msg := t.MustFail("project.transfer", move, false); !strings.Contains(msg, "destructive when") {
			t.Fatalf("project.transfer mode=move without confirm = %q", msg)
		}

		res := t.Must("project.transfer_resource_create", map[string]any{"projectId": id, "targetEnvironmentId": swarmID, "kind": "volume", "name": volName})
		if !strings.Contains(Str(res, "message"), volName) {
			t.Fatalf("project.transfer_resource_create = %v", res)
		}
		t.Cleanup("volume.delete", map[string]any{"environmentId": swarmID, "volumeName": volName, "force": true})
		if msg := t.MustFail("project.transfer_resource_create", map[string]any{"projectId": id, "targetEnvironmentId": swarmID, "kind": "volume", "name": "mcpe2e-project-not-in-compose"}, false); !strings.Contains(msg, "no external volume") {
			t.Fatalf("project.transfer_resource_create for a volume the project lacks = %q", msg)
		}
		if pre = t.Must("project.transfer_preflight", req); Str(pre, "allowed") != "true" {
			t.Fatalf("project.transfer_preflight after creating the volume = %v", pre)
		}
		// A second create finds the volume there: a conflict, nothing replaced.
		if msg := t.MustFail("project.transfer_resource_create", map[string]any{"projectId": id, "targetEnvironmentId": swarmID, "kind": "volume", "name": volName}, false); !strings.Contains(msg, "already exists") {
			t.Fatalf("project.transfer_resource_create twice = %q", msg)
		}

		// The copy itself runs in TestProjectV3_Archives: staging its archive
		// here would meet the estate host's free-space reserve.
	})
}

// pv3ImageID is the ID of the image tagged repo:tag on envID (the caller's
// own environment when empty), or "" when the daemon lacks it.
func pv3ImageID(h *T, envID, repo, tag string) string {
	h.Helper()
	args := map[string]any{"search": repo, "limit": 100}
	if envID != "" {
		args["environmentId"] = envID
	}
	res := h.Call("image.list", args, false)
	if res.IsError {
		h.Fatalf("image.list %s: %s", repo, res.Text)
	}
	for _, it := range Items(res.Data) {
		tags, _ := it["repoTags"].([]any)
		for _, x := range tags {
			if s, _ := x.(string); s == repo+":"+tag || s == "docker.io/library/"+repo+":"+tag {
				return Str(it, "id")
			}
		}
	}
	return ""
}

// pv3Pull pulls repo:tag on envID (the caller's own environment when
// empty). With own, an image the daemon did not have before is deleted
// when t ends (without force, so an image another container uses stays).
// A pull that fails reaching a registry outside the estate (Docker Hub's
// rate limit, a name lookup: corePatchNetErr) returns false after a line on
// stderr, and the caller ends its test, as TestCore_ImagePatch excuses its
// mirror; on CI, whose record is canonical, it is retried once after 30
// seconds and then fails. Any other failure fails the test. Each pull
// first retries the failures that clear by themselves (pullImage: a rate
// limit with its retry-after, a dropped connection). One of those that is
// still there after pullImage's retries, or that pullImage would not wait
// for (Docker Hub's quota, a long retry-after), fails at once on CI: a
// second pass would only repeat them (up to eight tries and about five
// minutes of waiting per fixture pull). An estate image the daemon holds
// (estateHas) is not pulled at all: pv3Pull returns true at once.
func pv3Pull(t *testing.T, h *T, envID, repo, tag string, own bool) bool {
	t.Helper()
	if estateHas(h, envID, repo, tag) {
		return true
	}
	had := own && pv3ImageID(h, envID, repo, tag) != ""
	args := map[string]any{"imageName": repo, "tag": tag}
	if envID != "" {
		args["environmentId"] = envID
	}
	if !pv3PullReached(t, h, repo, tag, args) {
		return false
	}
	if own && !had {
		if id := pv3ImageID(h, envID, repo, tag); id != "" {
			del := map[string]any{"imageId": id}
			if envID != "" {
				del["environmentId"] = envID
			}
			h.Cleanup("image.delete", del)
		}
	}
	return true
}

// pv3PullReached pulls repo:tag with the image.pull arguments args and reports
// whether the registry was reached. On CI it tries twice, and a registry out
// of reach fails t; elsewhere it is excused. Any other failure fails t.
func pv3PullReached(t *testing.T, h *T, repo, tag string, args map[string]any) bool {
	t.Helper()
	onCI := os.Getenv("GITHUB_ACTIONS") == "true"
	for attempt := 1; ; attempt++ {
		res := pullImage(h, args)
		if !res.IsError && Str(res.Data, "status") == "completed" {
			return true
		}
		switch {
		case !corePatchNetErr.MatchString(res.Text):
			t.Fatalf("image.pull %s:%s: %s", repo, tag, res.Text)
		case onCI && attempt < 2 && !pullTransient.MatchString(res.Text):
			t.Logf("image.pull %s:%s could not reach the registry, retrying: %s", repo, tag, res.Text)
			time.Sleep(30 * time.Second)
		case onCI:
			t.Fatalf("image.pull %s:%s could not reach the registry on CI after %d attempts: %s", repo, tag, attempt, res.Text)
		default:
			fmt.Fprintf(os.Stderr, "e2e: %s: excused, image.pull %s:%s could not reach the registry: %s\n", t.Name(), repo, tag, res.Text)
			return false
		}
	}
}

// pv3JobsDaemon is the image of pv3JobsAgent's daemon: Docker 29.10 serves
// API 1.57, the first with Compose jobs.
const pv3JobsDaemon = "29.10-dind"

// pv3JobsAgent runs a Docker daemon of its own with the jobs extension
// enabled (dockerd --extension-enable org.mobyproject.jobs.v0) inside the
// estate's primary daemon, enrolls an agent for it (pv3Agent) and returns
// the agent's environment ID, or "" when a pull was excused (pv3Pull). The
// estate's Docker 28 daemons predate jobs. The daemon image is deleted when
// t ends if the estate's daemon did not have it.
func pv3JobsAgent(t *testing.T) string {
	t.Helper()
	h := newT(t, "dynamic", Options{Env: Local})
	if !pv3Pull(t, h, "", "docker", pv3JobsDaemon, true) {
		return ""
	}
	port := hostPorts.Take(1)
	created := h.Call("container.create", map[string]any{
		"name":       fmt.Sprintf("mcpe2e-project-%s-jobsd", runID),
		"image":      "docker:" + pv3JobsDaemon,
		"privileged": true,
		"env":        []any{"DOCKER_TLS_CERTDIR="},
		"cmd": []any{
			"--host=unix:///var/run/docker.sock", "--host=tcp://0.0.0.0:2375", "--tls=false",
			"--extension-enable", "org.mobyproject.jobs.v0",
			"--bip=10.233.0.1/24", "--default-address-pool", "base=10.234.0.0/16,size=24",
		},
		"ports": map[string]any{"2375": strconv.Itoa(port)},
		// The estate's trust store, so that pulls work behind a
		// TLS-intercepting proxy as they do on the estate's daemons.
		"hostConfig": map[string]any{"binds": []any{corePatchCA + ":" + corePatchCA + ":ro"}},
		"labels":     map[string]any{"arcane-mcp-e2e": runID},
	}, false)
	id := Str(created.Data, "id")
	if created.IsError || id == "" {
		t.Fatalf("container.create (jobs daemon): %s", created.Text)
	}
	h.Cleanup("container.delete", map[string]any{"containerId": id, "force": true, "volumes": true})
	deadline := time.Now().Add(90 * time.Second)
	for {
		res := h.Call("container.exec", map[string]any{"containerId": id, "command": "docker info --format '{{.ServerVersion}}'"}, false)
		if !res.IsError && Str(res.Data, "exitCode") == "0" && Str(res.Data, "output") != "" {
			break
		}
		if time.Now().After(deadline) {
			logs := h.Call("container.logs", map[string]any{"containerId": id, "tail": "30"}, false)
			t.Fatalf("the jobs daemon did not start: %s\nlogs: %s", res.Text, logs.Text)
		}
		time.Sleep(time.Second)
	}
	return pv3Agent(t, h, "jobs", fmt.Sprintf("tcp://127.0.0.1:%d", port))
}

// TestProjectV3_Jobs reads a Compose job of a project (project.compose
// lists jobs, project.get does not). Running it needs an engine with the
// jobs extension (Docker API 1.57 started with --extension-enable
// org.mobyproject.jobs.v0), which the estate's Docker 28 daemons are not, so
// project.job_run is refused there with a validation error
// (TestProjectV3_JobRun runs one on a daemon of its own).
func TestProjectV3_Jobs(t *testing.T) {
	EachSurface(t, func(t *T) {
		name := pv3Name(t, "jobs")
		compose := `services:
  app:
    image: busybox:1.37
    command: ["sleep", "3600"]
jobs:
  backup:
    image: busybox:1.37
    command: ["echo", "backup-done"]
    pull_policy: missing
    triggers:
      manual: true
`
		id := Str(projCreate(t, name, compose, "", nil, nil), "id")
		got := t.Must("project.compose", map[string]any{"projectId": id})
		job := FindItem(projItems(got, "jobs"), "name", "backup")
		// pullPolicy since Arcane v3.6.0 (#6113).
		if job == nil || Str(job, "manualAllowed") != "true" || Str(job, "pullPolicy") != "missing" {
			t.Fatalf("project.compose jobs = %v", got["jobs"])
		}
		if msg := t.MustFail("project.job_run", map[string]any{"projectId": id, "jobName": "backup"}, false); !strings.Contains(msg, "jobs are not supported") {
			t.Fatalf("project.job_run on Docker 28 = %q", msg)
		}

		// Arcane v3.2.0 skips the compose-spec schema when it validates a
		// new compose file (#5019) but not when it loads one: a job without
		// triggers is accepted, and the project then fails to deploy until
		// project.update fixes the file. Since Arcane v3.5.1 (#5977) it can
		// be destroyed as it is (TestProjectV3_DestroyBroken destroys a
		// deployed one).
		badName := pv3Name(t, "badjob")
		bad := Str(projCreate(t, badName, "services:\n  app:\n    image: busybox:1.37\n"+pv3BadJob, "", nil, nil), "id")
		if msg := t.MustFail("project.deploy", map[string]any{"projectId": bad, "action": "up"}, false); !strings.Contains(msg, "missing property 'triggers'") {
			t.Fatalf("project.deploy of a schema-invalid project = %q", msg)
		}
		t.MustConfirm("project.destroy", map[string]any{"projectId": bad, "removeFiles": true})
		t.MustFail("project.get", map[string]any{"projectId": bad}, false)
	})
}

// pv3BadJob is a compose fragment that project.create and project.update
// accept and that Arcane cannot load: a job without triggers.
const pv3BadJob = "jobs:\n  backup:\n    image: busybox:1.37\n"

// pv3TwoVolumes is a compose file that declares and mounts the volume data
// and, with old, the volume old.
func pv3TwoVolumes(old bool) string {
	mounts, volumes := "      - data:/data\n", "volumes:\n  data:\n"
	if old {
		mounts += "      - old:/old\n"
		volumes += "  old:\n"
	}
	return "services:\n  app:\n    image: busybox:1.37\n    command: [\"sleep\", \"3600\"]\n    stop_signal: SIGKILL\n    volumes:\n" + mounts + volumes
}

// pv3DroppedVolume creates and deploys a project with the volumes data and
// old, then takes old out of its compose file and deploys again: old is left
// on the host, labeled with the project's name and used by no container.
func pv3DroppedVolume(t *T, label string) (id, data, old string) {
	t.Helper()
	pullTestImage(t)
	name := pv3Name(t, label)
	data, old = name+"_data", name+"_old"
	t.Cleanup("volume.delete", map[string]any{"volumeName": old, "force": true})
	t.Cleanup("volume.delete", map[string]any{"volumeName": data, "force": true})
	id = Str(projCreate(t, name, pv3TwoVolumes(true), "", nil, nil), "id")
	t.Must("project.deploy", map[string]any{"projectId": id, "action": "up"})
	t.MustConfirm("project.update", map[string]any{"projectId": id, "composeContent": pv3TwoVolumes(false)})
	t.Must("project.deploy", map[string]any{"projectId": id, "action": "up"})
	pv3WantVolumes(t, "after the second deploy", map[string]bool{data: true, old: true})
	return id, data, old
}

// pv3WantVolumes checks which of the named volumes are on the host.
func pv3WantVolumes(t *T, when string, want map[string]bool) {
	t.Helper()
	for name, there := range want {
		if got := FindItem(Items(t.Must("volume.list", map[string]any{"search": name, "limit": 100})), "name", name) != nil; got != there {
			t.Fatalf("volume %s %s: on the host %v, want %v", name, when, got, there)
		}
	}
}

// pv3Containers is the number of containers, running or stopped, whose name
// starts with the project's.
func pv3Containers(t *T, project string) int {
	t.Helper()
	return len(Items(t.Must("container.list", map[string]any{"search": project + "-", "limit": 100})))
}

// TestProjectV3_DestroyVolumes: since Arcane v3.5.1 project.destroy with
// removeVolumes removes the volumes the compose file declares, and one it no
// longer declares stays (an older Arcane removed every volume labeled with
// the project).
func TestProjectV3_DestroyVolumes(t *testing.T) {
	EachSurface(t, func(t *T) {
		id, data, old := pv3DroppedVolume(t, "dropvol")
		t.MustConfirm("project.destroy", map[string]any{"projectId": id, "removeFiles": true, "removeVolumes": true})
		pv3WantVolumes(t, "after project.destroy", map[string]bool{data: false, old: true})
		t.MustConfirm("volume.delete", map[string]any{"volumeName": old})
	})
}

// TestProjectV3_DestroyBroken destroys a deployed project whose compose file
// no longer loads (Arcane v3.5.1, #5977): Arcane finds its containers by
// their Compose labels, refuses with 409 while a volume of that name is used
// by none of them, and otherwise takes down the containers and, with
// removeVolumes, every volume of the project they mount.
func TestProjectV3_DestroyBroken(t *testing.T) {
	EachSurface(t, func(t *T) {
		id, data, old := pv3DroppedVolume(t, "broken")
		name := pv3Name(t, "broken")
		t.MustConfirm("project.update", map[string]any{"projectId": id, "composeContent": pv3TwoVolumes(false) + pv3BadJob})
		if msg := t.MustFail("project.lifecycle", map[string]any{"projectId": id, "action": "down"}, true); !strings.Contains(msg, "failed to load compose project") {
			t.Fatalf("project.lifecycle down of a project whose file does not load = %q", msg)
		}
		destroy := map[string]any{"projectId": id, "removeFiles": true, "removeVolumes": true}
		msg := t.MustFail("project.destroy", destroy, true)
		if statusOf(msg) != 409 || !strings.Contains(msg, "no container of this project uses volume "+old) {
			t.Fatalf("project.destroy with an unused volume of the project's name = %q, want 409", msg)
		}
		if n := pv3Containers(t, name); n != 1 {
			t.Fatalf("a refused project.destroy left %d containers, want 1", n)
		}
		t.MustConfirm("volume.delete", map[string]any{"volumeName": old})
		t.MustConfirm("project.destroy", destroy)
		if n := pv3Containers(t, name); n != 0 {
			t.Fatalf("project.destroy left %d containers", n)
		}
		pv3WantVolumes(t, "after project.destroy", map[string]bool{data: false, old: false})
		t.MustFail("project.get", map[string]any{"projectId": id}, false)
	})
}

// TestProjectV3_DestroyBrokenMountedVolume: with a compose file that does not
// load there is no list of declared volumes to keep to, so removeVolumes also
// deletes one that the file no longer declares while a container mounts it.
func TestProjectV3_DestroyBrokenMountedVolume(t *testing.T) {
	EachSurface(t, func(t *T) {
		pullTestImage(t)
		name := pv3Name(t, "brokenvol")
		data, old := name+"_data", name+"_old"
		t.Cleanup("volume.delete", map[string]any{"volumeName": old, "force": true})
		t.Cleanup("volume.delete", map[string]any{"volumeName": data, "force": true})
		id := Str(projCreate(t, name, pv3TwoVolumes(true), "", nil, nil), "id")
		t.Must("project.deploy", map[string]any{"projectId": id, "action": "up"})
		t.MustConfirm("project.update", map[string]any{"projectId": id, "composeContent": pv3TwoVolumes(false) + pv3BadJob})
		pv3WantVolumes(t, "before project.destroy", map[string]bool{data: true, old: true})
		t.MustConfirm("project.destroy", map[string]any{"projectId": id, "removeFiles": true, "removeVolumes": true})
		if n := pv3Containers(t, name); n != 0 {
			t.Fatalf("project.destroy left %d containers", n)
		}
		pv3WantVolumes(t, "after project.destroy", map[string]bool{data: false, old: false})
	})
}

// TestProjectV3_JobRun runs a Compose job on a daemon with the jobs
// extension (pv3JobsAgent): the job's container runs its command once and
// the call answers when it is done.
func TestProjectV3_JobRun(t *testing.T) {
	envID := pv3JobsAgent(t)
	// The jobs daemon starts empty: busybox comes from Docker Hub once, and
	// goes with the daemon.
	if envID == "" || !pv3Pull(t, newT(t, "dynamic", Options{Env: Local}), envID, "busybox", "1.37", false) {
		return
	}
	EachSurface(t, func(t *T) {
		marker := "job-done-" + t.Surface
		compose := "services:\n  app:\n    image: busybox:1.37\n    command: [\"sleep\", \"3600\"]\njobs:\n  backup:\n    image: busybox:1.37\n    command: [\"echo\", \"" + marker + "\"]\n    triggers:\n      manual: true\n"
		id := pv3Create(t, envID, pv3Name(t, "jobrun"), compose, "")
		res := t.MustResult("project.job_run", pv3On(envID, map[string]any{"projectId": id, "jobName": "backup"}), false)
		if Str(res.Data, "status") != "completed" {
			t.Fatalf("project.job_run = %s", res.Text)
		}
		// The job's own output is in the run's activity.
		act := t.Must("activity.get", pv3On(envID, map[string]any{"activityId": Str(res.Data, "activityId")}))
		if !strings.Contains(coreRaw(act), marker) {
			t.Fatalf("activity of the job run lacks %q: %.3000s", marker, coreRaw(act))
		}
	})
}
