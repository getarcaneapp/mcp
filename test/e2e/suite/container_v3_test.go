// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

//go:build e2e

package suite

import (
	"fmt"
	"maps"
	"strings"
	"testing"
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/jmrplens/arcane-mcp/v3/internal/arcane"
	"github.com/jmrplens/arcane-mcp/v3/internal/surfacecall"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

// Scenarios of the container domain for what Arcane v3.2.0 added or changed:
// the terminal's user and auto shell (#4936), Swarm task hostnames (#5012),
// the include mode of auto-update (#4947), and the arguments that make
// container.lifecycle and container.delete need confirmation.

// ctrName is a resource name of this domain's v3 scenarios, unique to the
// run and surface: mcpe2e-container-<run>-<surface>-<label>.
func ctrName(t *T, label string) string {
	return fmt.Sprintf("mcpe2e-container-%s-%s-%s", runID, t.Surface[:3], label)
}

// ctrStart creates and starts a long-running busybox container named name
// (busybox pulled by the caller) with extra create arguments, and returns
// its ID. It is deleted by its name at the end of the scenario, since a
// redeploy and an edit give it another ID.
func ctrStart(t *T, name string, extra map[string]any) string {
	t.Helper()
	params := map[string]any{
		"name":   name,
		"image":  testImage,
		"cmd":    []any{"sh", "-c", "trap 'exit 0' TERM; echo ready-" + name + "; while true; do sleep 1; done"},
		"labels": map[string]any{"arcane-mcp-e2e": runID},
	}
	maps.Copy(params, extra)
	created := t.Must("container.create", params)
	id := Str(created, "id")
	if id == "" {
		t.Fatalf("container.create returned no id: %v", created)
	}
	t.Cleanup("container.delete", map[string]any{"containerId": name, "force": true, "volumes": true})
	coreWaitState(t, id, "running")
	return id
}

// TestContainerV3_StopReadsFirst: a stop or restart without confirm reads
// the container first, to know whether a .kube unit runs it. On a Docker host
// a systemd unit label changes nothing (Arcane answers that Podman was not
// detected). A caller that may stop a container may read it: Arcane v3.4.2
// stores a grant of containers:stop with the permissions its catalog says it
// requires (containers:read and containers:list, activities:read and
// activities:list), so the read that a 403 would turn into a question
// (unit tests only) succeeds, and such a key stops and restarts the
// container without being asked.
func TestContainerV3_StopReadsFirst(t *testing.T) {
	EachSurface(t, func(t *T) {
		pullTestImage(t)
		labels := map[string]any{"arcane-mcp-e2e": runID, "PODMAN_SYSTEMD_UNIT": "web.service"}
		labeled := ctrStart(t, ctrName(t, "unitlabel"), map[string]any{"labels": labels})
		t.Must("container.lifecycle", map[string]any{"containerId": labeled, "action": "restart"})
		coreWaitState(t, labeled, "running")
		t.Must("container.lifecycle", map[string]any{"containerId": labeled, "action": "stop"})
		coreWaitState(t, labeled, "exited")

		id := ctrStart(t, ctrName(t, "stoponly"), nil)
		env := t.EnvID()
		key := akCreate(t, map[string]any{"name": akName(t, "stoponly"), "permissions": []any{
			akGrant("containers:stop", env), akGrant("containers:restart", env),
		}})
		akWantGrants(t, "a key granted containers:stop and containers:restart", key, "activities:list@"+env, "activities:read@"+env,
			"containers:list@"+env, "containers:read@"+env, "containers:restart@"+env, "containers:stop@"+env)
		as := identityAs(t, arcane.Options{APIKey: Str(key, "key")})
		as.Must("container.lifecycle", map[string]any{"containerId": id, "action": "restart"})
		coreWaitState(t, id, "running")
		as.Must("container.lifecycle", map[string]any{"containerId": id, "action": "stop"})
		coreWaitState(t, id, "exited")
	})
}

// TestContainerV3_ExecKillDelete runs commands through the terminal as
// another user and with the auto shell, then checks which calls of
// container.lifecycle and container.delete need confirm: kill does, stop
// does not, and delete names the volumes it removes when volumes=true. The
// backup policies of the named volume go with it, those of the anonymous one
// stay.
func TestContainerV3_ExecKillDelete(t *testing.T) {
	EachSurface(t, ctrExecKillDelete)
}

// ctrExecKillDelete is TestContainerV3_ExecKillDelete on one surface.
func ctrExecKillDelete(t *T) {
	pullTestImage(t)
	name := ctrName(t, "exec")
	vol := ctrName(t, "exec-vol")
	t.Cleanup("volume.delete", map[string]any{"volumeName": vol, "force": true})
	id := ctrStart(t, name, map[string]any{"volumes": []any{vol + ":/data"}, "hostConfig": map[string]any{
		"mounts": []any{map[string]any{"type": "volume", "source": "", "target": "/anon"}},
	}})

	// user: busybox's nobody is uid 65534.
	if out := t.Must("container.exec", map[string]any{"containerId": id, "command": "id -u", "user": "nobody"}); Str(out, "output") != "65534" || Str(out, "exitCode") != "0" {
		t.Fatalf("container.exec as nobody = %v", out)
	}
	if out := t.Must("container.exec", map[string]any{"containerId": id, "command": "id -u"}); Str(out, "output") != "0" {
		t.Fatalf("container.exec as the container's user = %v", out)
	}
	// The shell's own command line: /bin/sh by default, and sh after
	// auto, which runs /bin/sh -c '... exec bash || exec sh' (busybox
	// has no bash). $$ is the shell's PID even in a subshell.
	probe := "tr '\\0' ' ' < /proc/$$/cmdline"
	if out := t.Must("container.exec", map[string]any{"containerId": id, "command": probe}); strings.TrimSpace(Str(out, "output")) != "/bin/sh" {
		t.Fatalf("default shell command line = %q", Str(out, "output"))
	}
	if out := t.Must("container.exec", map[string]any{"containerId": id, "command": probe, "shell": "auto"}); strings.TrimSpace(Str(out, "output")) != "sh" {
		t.Fatalf("auto shell command line = %q", Str(out, "output"))
	}

	// kill is destructive, the other lifecycle actions are not on a
	// container that no .kube unit runs.
	msg := t.MustFail("container.lifecycle", map[string]any{"containerId": id, "action": "kill"}, false)
	if !strings.Contains(msg, "destructive when") || !strings.Contains(msg, "kill") {
		t.Fatalf("unconfirmed kill refusal = %q", msg)
	}
	if s := coreState(t, id); s != "running" {
		t.Fatalf("the refused kill changed the container: state %q", s)
	}
	t.MustConfirm("container.lifecycle", map[string]any{"containerId": id, "action": "kill", "signal": "SIGKILL"})
	coreWaitState(t, id, "exited")
	t.Must("container.lifecycle", map[string]any{"containerId": id, "action": "start"})
	coreWaitState(t, id, "running")
	t.Must("container.lifecycle", map[string]any{"containerId": id, "action": "stop"})
	coreWaitState(t, id, "exited")

	// delete with volumes=true: the refusal carries the note on named
	// volumes, and the confirmed call removes the volume too.
	msg = t.MustFail("container.delete", map[string]any{"containerId": id, "volumes": true}, false)
	if !strings.Contains(msg, "named volumes") {
		t.Fatalf("unconfirmed delete with volumes has no note on named volumes: %q", msg)
	}
	if !strings.Contains(msg, "backup policies") {
		t.Fatalf("unconfirmed delete with volumes does not name the backup policies: %q", msg)
	}
	if msg = t.MustFail("container.delete", map[string]any{"containerId": id}, false); strings.Contains(msg, "named volumes") {
		t.Fatalf("unconfirmed plain delete names volumes: %q", msg)
	}
	ctrDeleteWithPolicies(t, id, vol)
}

// ctrDeleteWithPolicies gives the named volume vol of container id and its
// anonymous volume on /anon a disabled backup policy each, deletes the
// container with volumes=true and checks that both volumes go. The policy of
// the named one goes with it. That of the anonymous one, which Docker removes
// together with the container, stays, and is cleared here.
func ctrDeleteWithPolicies(t *T, id, vol string) {
	t.Helper()
	var anon string
	got := t.Must("container.get", map[string]any{"containerId": id})
	for _, m := range platformList(got, "mounts") {
		if Str(m, "destination") == "/anon" {
			anon = Str(m, "name")
		}
	}
	if anon == "" {
		t.Fatalf("container.get shows no anonymous volume on /anon: %s", coreJSON(got))
	}
	policies := func(volume string) int {
		return len(platformList(t.Must("volume_backup.policy_get", map[string]any{"volumeName": volume}), "policies"))
	}
	for _, v := range []string{vol, anon} {
		platformCleanup(t, "volume_backup.policy_update", map[string]any{"volumeName": v, "policies": []any{}})
		t.Must("volume_backup.policy_update", map[string]any{"volumeName": v, "policies": []any{vbPolicy(nil)}})
		if n := policies(v); n != 1 {
			t.Fatalf("volume %s has %d backup policies before the delete, want 1", v, n)
		}
	}
	t.MustConfirm("container.delete", map[string]any{"containerId": id, "volumes": true})
	t.MustFail("container.get", map[string]any{"containerId": id}, false)
	for _, v := range []string{vol, anon} {
		t.Eventually(30*time.Second, "volume "+v+" to be removed with its container", func() bool {
			return FindItem(Items(t.Must("volume.list", map[string]any{"search": v, "limit": 100})), "name", v) == nil
		})
	}
	if n := policies(vol); n != 0 {
		t.Fatalf("the named volume %s left %d backup policies, want none", vol, n)
	}
	if n := policies(anon); n != 1 {
		t.Fatalf("the anonymous volume %s left %d backup policies, want its one", anon, n)
	}
	t.Must("volume_backup.policy_update", map[string]any{"volumeName": anon, "policies": []any{}})
	if n := policies(anon); n != 0 {
		t.Fatalf("clearing the policies of the deleted volume %s left %d", anon, n)
	}
}

// TestContainerV3_AutoUpdateInclude switches the environment's auto-update
// mode to include (restored afterwards) and checks that
// container.set_auto_update now lists a container to enable it, and that
// it refuses a container whose updater label decides.
func TestContainerV3_AutoUpdateInclude(t *testing.T) {
	EachSurface(t, func(t *T) {
		pullTestImage(t)
		name := ctrName(t, "au")
		id := ctrStart(t, name, nil)
		labeledName := ctrName(t, "au-label")
		lid := ctrStart(t, labeledName, map[string]any{"labels": map[string]any{"arcane-mcp-e2e": runID, "com.getarcaneapp.arcane.updater": "false"}})
		t.T.Cleanup(func() { coreDropAutoUpdateExclusion(t, name) })

		// The label decides in either mode.
		if msg := t.MustFail("container.set_auto_update", map[string]any{"containerId": lid, "enabled": true}, false); !strings.Contains(msg, "label") {
			t.Fatalf("set_auto_update on a label-controlled container = %q", msg)
		}

		coreWithSetting(t, "autoUpdateMode", "include")
		got := t.Must("container.get", map[string]any{"containerId": id})
		if got["autoUpdateInclude"] != true || got["autoUpdateEnabled"] == true {
			t.Fatalf("container.get in include mode before listing: autoUpdateInclude=%v autoUpdateEnabled=%v", got["autoUpdateInclude"], got["autoUpdateEnabled"])
		}
		t.Must("container.set_auto_update", map[string]any{"containerId": id, "enabled": true})
		if v, _ := coreSetting(t, "autoUpdateExcludedContainers"); !strings.Contains(v, name) {
			t.Fatalf("include mode: autoUpdateExcludedContainers = %q after enabling %s", v, name)
		}
		if got = t.Must("container.get", map[string]any{"containerId": id}); got["autoUpdateEnabled"] != true {
			t.Fatalf("include mode: autoUpdateEnabled = %v after enabling", got["autoUpdateEnabled"])
		}
		t.Must("container.set_auto_update", map[string]any{"containerId": id, "enabled": false})
		if v, _ := coreSetting(t, "autoUpdateExcludedContainers"); strings.Contains(v, name) {
			t.Fatalf("include mode: autoUpdateExcludedContainers = %q after disabling %s", v, name)
		}
	})
}

// TestContainerV3_SwarmTaskHostnames runs a Swarm service whose tasks get a
// hostname of their own on the Swarm environment, and maps its task's
// container, a standalone container and an unknown ID with
// container.swarm_task_hostnames.
func TestContainerV3_SwarmTaskHostnames(t *testing.T) {
	EachSurfaceWith(t, Options{Env: Swarm}, func(t *T) {
		swarmPull(t, "busybox", "1.37")
		svcName := ctrName(t, "svc")
		hostname := ctrName(t, "host")
		created := t.Must("swarm_service.create", map[string]any{"spec": map[string]any{
			"Name":   svcName,
			"Labels": map[string]any{"arcane-mcp-e2e": runID},
			"TaskTemplate": map[string]any{
				"ContainerSpec": map[string]any{
					"Image":           swarmBusybox,
					"Hostname":        hostname,
					"Command":         []any{"sh", "-c", "trap 'exit 0' TERM; while true; do sleep 1; done"},
					"StopGracePeriod": 2_000_000_000,
				},
			},
			"Mode": map[string]any{"Replicated": map[string]any{"Replicas": 1}},
		}})
		svcID := Str(created, "id")
		if svcID == "" {
			t.Fatalf("swarm_service.create = %v", created)
		}
		t.Cleanup("swarm_service.delete", map[string]any{"serviceId": svcID})
		swarmWaitService(t, svcID, 1)

		var taskCtr string
		t.Eventually(60*time.Second, "the task container of "+svcName, func() bool {
			list := t.Must("container.list", map[string]any{"label": "com.docker.swarm.service.name=" + svcName, "status": "running", "limit": 10})
			if items := Items(list); len(items) == 1 {
				taskCtr = Str(items[0], "id")
			}
			return taskCtr != ""
		})
		standalone := ctrStart(t, ctrName(t, "plain"), nil)
		unknown := ctrName(t, "missing")

		got := t.Must("container.swarm_task_hostnames", map[string]any{"containerIds": []any{taskCtr, standalone, unknown, taskCtr}})
		if v, ok := got[taskCtr]; !ok || v != hostname {
			t.Fatalf("hostname of the task container = %v (present %v), want %q: %v", v, ok, hostname, got)
		}
		if v, ok := got[standalone]; !ok || v != "" {
			t.Fatalf("hostname of a standalone container = %v (present %v), want an empty string: %v", v, ok, got)
		}
		if _, ok := got[unknown]; ok {
			t.Fatalf("an unknown ID is in the answer: %v", got)
		}
	})
}

// TestContainerV3_ExecCommand runs programs without a shell on the manager
// and through an agent, and on a Podman host the two runs that end otherwise
// there. The route came with Arcane v3.5.1 (#6017).
func TestContainerV3_ExecCommand(t *testing.T) {
	for _, env := range []Env{Local, Agent} {
		t.Run(env.Role, func(t *testing.T) {
			EachSurfaceWith(t, Options{Env: env}, func(t *T) {
				pullTestImage(t)
				id := ctrStart(t, ctrName(t, "program"), nil)
				ctrProgramAnswers(t, id)
				ctrProgramLongOutput(t, id)
				ctrProgramRefused(t, id)
				ctrProgramGoesOn(t, id)
			})
		})
	}
	t.Run(Podman.Role, func(t *testing.T) {
		EachSurfaceWith(t, Options{Env: Podman}, func(t *T) {
			pullTestImage(t)
			ctrProgramPodman(t, ctrStart(t, ctrName(t, "program"), nil))
		})
	})
}

// ctrRun calls container.exec_command on container id and fails unless the
// program finished with its whole output.
func ctrRun(t *T, id string, extra map[string]any, command ...any) map[string]any {
	t.Helper()
	params := map[string]any{"containerId": id, "command": command}
	maps.Copy(params, extra)
	out := t.Must("container.exec_command", params)
	if Str(out, "completed") != "true" || Str(out, "truncated") != "false" || out["note"] != nil {
		t.Fatalf("container.exec_command %v = %.600s, want a finished run", command, coreJSON(out))
	}
	return out
}

// ctrWantRun fails unless the run out gave stdout, stderr and code.
func ctrWantRun(t *T, what string, out map[string]any, stdout, stderr, code string) {
	t.Helper()
	if Str(out, "stdout") != stdout || Str(out, "stderr") != stderr || Str(out, "exitCode") != code {
		t.Fatalf("%s = %.600s, want stdout %q, stderr %q and exitCode %s", what, coreJSON(out), stdout, stderr, code)
	}
}

// ctrProgramAnswers: each argument reaches the program as given, the two
// streams come apart, any exit code is an answer, the standard input is read
// to its end, and user is the user that runs it.
func ctrProgramAnswers(t *T, id string) {
	t.Helper()
	ctrWantRun(t, "echo without a shell", ctrRun(t, id, nil, "echo", "$HOME *", "a  b"), "$HOME * a  b\n", "", "0")
	ctrWantRun(t, "both streams and exit 3", ctrRun(t, id, nil, "sh", "-c", "echo out; echo err >&2; exit 3"), "out\n", "err\n", "3")
	ctrWantRun(t, "a silent program", ctrRun(t, id, nil, "false"), "", "", "1")
	ctrWantRun(t, "stdin through sort", ctrRun(t, id, map[string]any{"stdin": "pear\napple\n"}, "sort"), "apple\npear\n", "", "0")
	ctrWantRun(t, "no stdin", ctrRun(t, id, nil, "wc", "-c"), "0\n", "", "0")
	// 200000 bytes go in seven messages.
	ctrWantRun(t, "a long stdin", ctrRun(t, id, map[string]any{"stdin": strings.Repeat("x", 200000)}, "wc", "-c"), "200000\n", "", "0")
	ctrWantRun(t, "id as nobody", ctrRun(t, id, map[string]any{"user": "nobody"}, "id", "-u"), "65534\n", "", "0")
	ctrWantRun(t, "id as the container's user", ctrRun(t, id, nil, "id", "-u"), "0\n", "", "0")
	// A block of its own in the output cannot end the one it is shown in.
	fenced := t.MustResult("container.exec_command", map[string]any{"containerId": id, "command": []any{"printf", "a\n```\nb\n```\n"}}, false)
	sysWant(t, "output with a code fence", fenced.Text, "stdout:\n\n````\na\n```\nb\n```\n````\n")
}

// ctrProgramLongOutput: Arcane stops sending after 64 messages nobody
// acknowledged, so a program that writes 150 times apart shows that they are.
// Output beyond the server's limit is left out, and the exit code still
// comes.
func ctrProgramLongOutput(t *T, id string) {
	t.Helper()
	var want strings.Builder
	for i := 1; i <= 150; i++ {
		fmt.Fprintf(&want, "line %d\n", i)
	}
	ctrWantRun(t, "150 lines apart", ctrRun(t, id, map[string]any{"seconds": 60}, "sh", "-c",
		"i=1; while [ $i -le 150 ]; do echo line $i; i=$((i+1)); usleep 10000; done"), want.String(), "", "0")

	out := ctrWithLimit(t, 1<<20).Must("container.exec_command", map[string]any{
		"containerId": id, "seconds": 60, "command": []any{"sh", "-c", `head -c 6291456 /dev/zero | tr "\0" x; exit 5`},
	})
	if Str(out, "completed") != "true" || Str(out, "truncated") != "true" || Str(out, "exitCode") != "5" {
		t.Fatalf("6 MiB of output: completed %q, truncated %q, exitCode %q", Str(out, "completed"), Str(out, "truncated"), Str(out, "exitCode"))
	}
	if n := len(Str(out, "stdout")); n != 1<<20 {
		t.Fatalf("6 MiB of output came as %d bytes, want the limit, %d", n, 1<<20)
	}
	sysWant(t, "the note of a cut output", Str(out, "note"), "ARCANE_MCP_MAX_DOWNLOAD_BYTES")
}

// ctrWithLimit is t on a server of its own whose
// ARCANE_MCP_MAX_DOWNLOAD_BYTES is limit. The suite's 8 MiB does not serve
// to go over it: the result holds the output twice, as text and as
// structured content, and the suite's client takes messages of up to 16 MiB.
func ctrWithLimit(t *T, limit int64) *T {
	t.Helper()
	mgr, err := estate.Manager(t.env.Manager)
	if err != nil {
		t.Fatal(err)
	}
	limited := *t
	if launcher != nil {
		cfg := serverConfig(mgr, t.envID, t.Surface, Options{Env: t.env})
		cfg.MaxDownloadBytes = limit
		rc := remoteCaller(t.ctx, t.T, cfg)
		limited.caller, limited.audit = rc.Caller, rc.Audit()
		return &limited
	}
	client, err := arcane.New(arcane.Options{BaseURL: mgr.BaseURL, APIKey: mgr.APIKey, Username: mgr.Username, Password: mgr.Password, Timeout: 120 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	var policy toolutil.Policy
	limited.audit = inProcAudit(&policy)
	limited.caller, err = surfacecall.Connect(t.ctx, t.Surface, catalog, &toolutil.Deps{Client: client, EnvironmentID: t.envID, MaxDownloadBytes: limit}, policy)
	if err != nil {
		t.Fatal(err)
	}
	t.T.Cleanup(func() { _ = limited.caller.Close() })
	return &limited
}

// ctrProgramRefused: a program that cannot start is an error with its exit
// code, and so is an unknown container or user, which run nothing.
func ctrProgramRefused(t *T, id string) {
	t.Helper()
	fail := func(want []string, extra map[string]any, command ...any) {
		t.Helper()
		params := map[string]any{"containerId": id, "command": command}
		maps.Copy(params, extra)
		sysWant(t, fmt.Sprintf("container.exec_command %v %v", command, extra), t.MustFail("container.exec_command", params, false), want...)
	}
	fail([]string{"the program did not start (exit code 127)", "executable file not found"}, nil, "no-such-program")
	fail([]string{"the program did not start (exit code 126)", "permission denied"}, nil, "/etc")
	fail([]string{"the program did not run", "no such container"}, map[string]any{"containerId": ctrName(t, "missing")}, "true")
	fail([]string{"the program did not run", "no-such-user"}, map[string]any{"user": "no-such-user"}, "true")
	fail([]string{"command must name a program"}, nil, "")
	fail([]string{"so the program was not run: send long data in stdin"}, nil, "true", strings.Repeat("x", 1<<20))
	long := map[string]any{"containerId": id, "command": []any{"cat"}, "stdin": strings.Repeat("y", 1<<20+1)}
	msg := t.MustFail("container.exec_command", long, false)
	sysWant(t, "a stdin over its bound", msg, "/properties/stdin: the value does not fit maxLength 1048576 (not shown")
	if strings.Contains(msg, "yyy") {
		t.Fatalf("the refusal of a long stdin repeats it, in %d bytes", len(msg))
	}
}

// ctrProgramGoesOn: at the time limit the call gives what came and no exit
// code, and the program goes on in the container.
func ctrProgramGoesOn(t *T, id string) {
	t.Helper()
	out := t.Must("container.exec_command", map[string]any{"containerId": id, "seconds": 3, "command": []any{"sh", "-c", "echo started; exec sleep 4321"}})
	if Str(out, "completed") != "false" || out["exitCode"] != nil || Str(out, "stdout") != "started\n" {
		t.Fatalf("a program over the time limit = %s", coreJSON(out))
	}
	sysWant(t, "the note of a run cut short", Str(out, "note"), "timed out", "container.processes")
	if procs := t.Must("container.processes", map[string]any{"containerId": id}); !strings.Contains(coreJSON(procs["processes"]), "sleep 4321") {
		t.Fatalf("container.processes after the time limit = %s, want the program still there", coreJSON(procs))
	}
}

// ctrProgramPodman: Podman answers a program that cannot start with a
// finished run, the reason on the standard error.
func ctrProgramPodman(t *T, id string) {
	t.Helper()
	ctrWantRun(t, "both streams and exit 3 on Podman", ctrRun(t, id, nil, "sh", "-c", "echo out; echo err >&2; exit 3"), "out\n", "err\n", "3")
	ctrWantRun(t, "stdin on Podman", ctrRun(t, id, map[string]any{"stdin": "pear\napple\n"}, "sort"), "apple\npear\n", "", "0")
	for command, code := range map[string]string{"no-such-program": "127", "/etc": "126"} {
		out := ctrRun(t, id, nil, command)
		if Str(out, "exitCode") != code || Str(out, "stdout") != "" || !strings.Contains(Str(out, "stderr"), command) {
			t.Fatalf("container.exec_command %s on Podman = %s, want exitCode %s and the reason in stderr", command, coreJSON(out), code)
		}
	}
}

// TestContainerV3_ExecCommandNoShell builds an image that holds one program
// and no shell: container.exec cannot run anything in its container and
// container.exec_command can.
func TestContainerV3_ExecCommandNoShell(t *testing.T) {
	EachSurface(t, func(t *T) {
		pullTestImage(t)
		ref := ctrName(t, "noshell") + ":v1"
		t.Cleanup("image.delete", map[string]any{"imageId": ref, "force": true})
		built := t.Must("image.build", map[string]any{
			"contextDir": imageBuildContext, "tags": []any{ref}, "labels": map[string]any{"arcane-mcp-e2e": runID},
			"dockerfileInline": "FROM scratch\nCOPY --from=" + testImage + " /lib /lib\nCOPY --from=" + testImage + " /lib /lib64\n" +
				"COPY --from=" + testImage + " /bin/busybox /busybox\n",
		})
		if Str(built, "status") != "completed" {
			t.Fatalf("image.build = %s", coreJSON(built))
		}
		id := ctrStart(t, ctrName(t, "noshell"), map[string]any{"image": ref, "cmd": []any{"/busybox", "sleep", "600"}})
		ctrWantRun(t, "a program of an image without a shell", ctrRun(t, id, nil, "/busybox", "echo", "no shell"), "no shell\n", "", "0")
		sysWant(t, "container.exec in an image without a shell", t.MustFail("container.exec", map[string]any{"containerId": id, "command": "echo no shell"}, false),
			"the shell ended before the command completed", "/bin/sh: no such file or directory")
	})
}

// TestContainerV3_StaticAddress: a redeploy and an edit keep the static
// address of a container (Arcane v3.5.1, #5979), and an edit that lists the
// network without it drops it.
func TestContainerV3_StaticAddress(t *testing.T) {
	for _, env := range []Env{Local, Agent} {
		t.Run(env.Role, func(t *testing.T) {
			EachSurfaceWith(t, Options{Env: env}, ctrStaticAddress)
		})
	}
}

// ctrStaticAddress is TestContainerV3_StaticAddress on one environment.
func ctrStaticAddress(t *T) {
	pullTestImage(t)
	network, name := ctrName(t, "static-net"), ctrName(t, "static")
	netID, _, prefix := netCreateSubnet(t, network, map[string]any{"arcane-mcp-e2e": runID})
	t.Cleanup("network.delete", map[string]any{"networkId": netID})
	id := ctrStart(t, name, map[string]any{"networkingConfig": map[string]any{
		"endpointsConfig": map[string]any{network: map[string]any{"ipv4Address": prefix + "77"}},
	}})
	address := func(what string) string {
		coreWaitState(t, name, "running")
		got := t.Must("container.get", map[string]any{"containerId": name})
		if what != "" && Str(got, "id") == id {
			t.Fatalf("%s did not recreate the container %s", what, id)
		}
		id = Str(got, "id")
		return Str(got, "networkSettings.networks."+network+".ipAddress")
	}
	if ip := address(""); ip != prefix+"77" {
		t.Fatalf("container.create gave %q, want %s77", ip, prefix)
	}
	t.MustConfirm("container.redeploy", map[string]any{"containerId": id})
	if ip := address("container.redeploy"); ip != prefix+"77" {
		t.Fatalf("container.redeploy gave %q, want the static %s77", ip, prefix)
	}
	t.MustConfirm("container.edit", map[string]any{"containerId": id, "labels": map[string]any{"arcane-mcp-e2e": runID, "edited": "yes"}})
	if ip := address("container.edit"); ip != prefix+"77" {
		t.Fatalf("container.edit gave %q, want the static %s77", ip, prefix)
	}
	t.MustConfirm("container.edit", map[string]any{"containerId": id, "networkingConfig": map[string]any{
		"endpointsConfig": map[string]any{network: map[string]any{"aliases": []any{"web"}}},
	}})
	if ip := address("container.edit"); ip == prefix+"77" || !strings.HasPrefix(ip, prefix) {
		t.Fatalf("container.edit without the address gave %q, want another of %s0/24", ip, prefix)
	}
}

// TestContainerV3_GenerateCompose reads the Compose file generated for a
// container with a volume, a network with a static address, limits and a
// security option (Arcane v3.5.1, #5980, and #6031 for the last one).
// container.create has no input for security options, so a Compose project
// makes the container.
func TestContainerV3_GenerateCompose(t *testing.T) {
	EachSurface(t, ctrGenerateCompose)
}

// ctrGenerateCompose is TestContainerV3_GenerateCompose on one surface.
func ctrGenerateCompose(t *T) {
	pullTestImage(t)
	name, network, volume := ctrName(t, "source"), ctrName(t, "compose-net"), ctrName(t, "compose-vol")
	netID, _, prefix := netCreateSubnet(t, network, map[string]any{"arcane-mcp-e2e": runID})
	t.Cleanup("network.delete", map[string]any{"networkId": netID})
	project := projCreate(t, ctrName(t, "compose"), `services:
  web:
    image: `+testImage+`
    container_name: `+name+`
    command: ["sh", "-c", "trap 'exit 0' TERM; while true; do sleep 1; done"]
    restart: on-failure:2
    mem_limit: 64m
    cap_drop: [NET_RAW]
    security_opt: ["no-new-privileges:true"]
    environment:
      PRICE: "5$$"
    networks:
      net:
        ipv4_address: `+prefix+`88
    volumes: ["data:/data"]
networks:
  net:
    name: `+network+`
    external: true
volumes:
  data:
    name: `+volume+`
`, "", nil, nil)
	if up := t.Must("project.deploy", map[string]any{"action": "up", "projectId": Str(project, "id")}); Str(up, "status") != "completed" {
		t.Fatalf("project.deploy = %s", coreJSON(up))
	}
	got := t.Must("container.generate_compose", map[string]any{"containerIds": []any{name}})
	var file map[string]any
	if err := yaml.Unmarshal([]byte(Str(got, "composeContent")), &file); err != nil {
		t.Fatalf("the generated Compose file does not parse: %v\n%s", err, coreJSON(got))
	}
	// A container of a project keeps the name of its service.
	const service = "services.web"
	for path, want := range map[string]string{
		service + ".image":                                 testImage,
		service + ".restart":                               "on-failure:2",
		service + ".mem_limit":                             "67108864",
		service + ".environment.PRICE":                     "5$$",
		service + ".environment.PATH":                      "",
		service + ".networks." + network + ".ipv4_address": prefix + "88",
		"networks." + network + ".external":                "true",
		"networks." + network + ".name":                    network,
		"volumes." + volume + ".external":                  "true",
		"volumes." + volume + ".name":                      volume,
	} {
		if v := Str(file, path); v != want {
			t.Errorf("%s = %q, want %q", path, v, want)
		}
	}
	for path, want := range map[string]string{
		service + ".security_opt": "no-new-privileges", service + ".cap_drop": "NET_RAW", service + ".volumes": volume,
	} {
		if v := Str(file, path); !strings.Contains(v, want) {
			t.Errorf("%s = %s, want %s in it", path, v, want)
		}
	}
	if t.Failed() {
		t.Logf("generated:\n%s", Str(got, "composeContent"))
	}
}
