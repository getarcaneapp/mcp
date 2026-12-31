// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

//go:build e2e

package suite

import (
	"fmt"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/jmrplens/arcane-mcp/v3/internal/surfacecall"
)

// templateHostDown matches Arcane's error for a template download whose
// compose file the template host did not serve: a 5xx, a failed request
// (connection, timeout) or a failed name lookup (Arcane v3.2.1,
// internal/template/service.go FetchRaw and pkg/httpx/safe_remote.go). The same
// pattern narrows the host-dependent declaration in
// cmd/audit_e2e_coverage/declarations.go.
var templateHostDown = regexp.MustCompile(`failed to fetch compose content from \S+: (HTTP status 5\d\d for URL|failed to fetch |Remote URL is not allowed: lookup )`)

// projTemplateRegistryURL is Arcane's public community registry, read from
// its GitHub source (byte-identical to https://registry.getarcane.app/
// registry.json, which answered GitHub Actions runners 502). Arcane refuses
// registry and template URLs that resolve to private addresses
// (httpx.ValidateSafeRemoteURL), so a registry served from inside the estate
// cannot be used.
const projTemplateRegistryURL = "https://raw.githubusercontent.com/getarcaneapp/templates/main/registry.json"

// projHostUnserved matches the errors Arcane gives when the host of a
// registry or template did not serve a file for a moment: a 429 or 5xx, a
// failed or interrupted request or a failed name lookup (internal/template:
// FetchRaw, fetchRegistryTemplates and pkg/httpx/safe_remote.go), and
// template.registry_fetch's 502, which names no cause. A refused address or
// a 404 names itself everywhere but in that 502.
var projHostUnserved = regexp.MustCompile(`502 Bad Gateway: Failed to fetch registry|(HTTP|unexpected) status (429|5\d\d)\b|` +
	`failed to fetch https://|request failed: |read body: |failed to read response body from |Remote URL is not allowed: lookup `)

// projWhenServed runs try until its host serves it. GitHub's runners share
// their addresses, and raw.githubusercontent.com turns them away for moments
// at a time (seen in CI on 2026-12-27), which is no failure of the system
// under test. try returns the error Arcane gave, "" for none: one that
// projHostUnserved matches is tried again with a pull's waits (pullBackoff)
// and noted like a pull's retry. Any other, and an outage that outlasts the
// waits, is returned for the scenario to judge.
func projWhenServed(t *T, what string, try func() string) string {
	t.Helper()
	for n := 0; ; n++ {
		text := try()
		if !projHostUnserved.MatchString(text) || n == len(pullBackoff) {
			return text
		}
		wait := pullBackoff[n]
		pullNoteRetry(fmt.Sprintf("e2e: %s: the host did not serve %s (try %d), trying again in %s: %s", t.T.Name(), what, n+1, wait, text))
		select {
		case <-time.After(wait):
		case <-t.ctx.Done():
			return text
		}
	}
}

// projAttempt is t.Attempt through projWhenServed.
func projAttempt(t *T, id string, params map[string]any, confirm bool) (res *surfacecall.Result) {
	t.Helper()
	projWhenServed(t, id, func() string {
		if res = t.Attempt(id, params, confirm); res.IsError {
			return res.Text
		}
		return ""
	})
	return res
}

// projMust is t.Must through projWhenServed.
func projMust(t *T, id string, params map[string]any) map[string]any {
	t.Helper()
	res := projAttempt(t, id, params, false)
	if res.IsError {
		t.Fatalf("%s(%v) failed: %s", id, params, res.Text)
	}
	return res.Data
}

// projMustFail is t.MustFail through projWhenServed, for a call that asks the
// registry's host before it refuses.
func projMustFail(t *T, id string, params map[string]any, confirm bool) string {
	t.Helper()
	return projWhenServed(t, id, func() string { return t.MustFail(id, params, confirm) })
}

// projRegistryLoaded lists the templates, which makes Arcane load the
// enabled registries and keep them until one changes, and checks that
// registry regID was served (its lastFetchError is empty).
func projRegistryLoaded(t *T, regID string) {
	t.Helper()
	text := projWhenServed(t, "the templates of registry "+regID, func() string {
		t.Must("template.list_all", nil)
		return Str(FindItem(Items(t.Must("template.registry_list", nil)), "id", regID), "lastFetchError")
	})
	if text != "" {
		t.Fatalf("Arcane did not load registry %s: %s", regID, text)
	}
}

// TestProjects_Templates covers custom templates, the default templates and
// template registries, including downloading a remote template.
func TestProjects_Templates(t *testing.T) {
	EachSurface(t, func(t *T) {
		projTemplateDefaults(t)
		projTemplateCRUD(t)
		regID := projTemplateRegistry(t)
		projTemplateDownload(t, regID)

		t.MustConfirm("template.registry_delete", map[string]any{"id": regID})
		if regs := t.Must("template.registry_list", nil); FindItem(Items(regs), "id", regID) != nil {
			t.Fatalf("registry %s still listed after delete", regID)
		}
	})
}

// projTemplateDefaults changes the default templates and restores them.
func projTemplateDefaults(t *T) {
	def := t.Must("template.default_get", nil)
	origCompose, origEnv := Str(def, "composeTemplate"), Str(def, "envTemplate")
	if origCompose == "" {
		t.Fatalf("template.default_get = %v", def)
	}
	t.Cleanup("template.default_save", map[string]any{"composeContent": origCompose, "envContent": origEnv})
	marker := "# " + t.Name("default") + "\n"
	t.MustConfirm("template.default_save", map[string]any{"composeContent": marker + origCompose, "envContent": origEnv + marker})
	def = t.Must("template.default_get", nil)
	if !strings.HasPrefix(Str(def, "composeTemplate"), marker) || !strings.HasSuffix(Str(def, "envTemplate"), marker) {
		t.Fatalf("template.default_get after save = %v", def)
	}
	t.MustConfirm("template.default_save", map[string]any{"composeContent": origCompose, "envContent": origEnv})
}

// projTemplateCRUD creates, reads, lists, updates and deletes a custom
// template.
func projTemplateCRUD(t *T) {
	name := t.Name("tpl")
	content := "services:\n  web:\n    image: busybox:1.37\n    environment:\n      - GREETING=${GREETING}\n"
	created := t.Must("template.create", map[string]any{
		"name": name, "description": "e2e template", "content": content, "envContent": "GREETING=hi\n",
	})
	id := Str(created, "id")
	if id == "" || Str(created, "name") != name {
		t.Fatalf("template.create = %v", created)
	}
	t.Cleanup("template.delete", map[string]any{"id": id})
	got := t.Must("template.get", map[string]any{"id": id})
	if Str(got, "content") != content || Str(got, "isCustom") != "true" {
		t.Fatalf("template.get = %v", got)
	}
	tc := t.Must("template.content", map[string]any{"id": id})
	if Str(tc, "content") != content || !strings.Contains(Str(tc, "envVariables"), "GREETING") || !strings.Contains(Str(tc, "services"), "web") {
		t.Fatalf("template.content = %v", tc)
	}
	if list := t.Must("template.list", map[string]any{"search": name}); FindItem(Items(list), "id", id) == nil {
		t.Fatalf("template.list misses %s: %v", name, list)
	}
	if all := t.Must("template.list_all", nil); FindItem(Items(all), "id", id) == nil {
		t.Fatalf("template.list_all misses %s", name)
	}
	// Sending content or envContent replaces stored text, so the update
	// needs confirm (DestructiveWhen, Arcane v3.2.1 partial update).
	t.MustConfirm("template.update", map[string]any{
		"id": id, "name": name, "description": "e2e template updated", "content": content, "envContent": "GREETING=bye\n",
	})
	got = t.Must("template.get", map[string]any{"id": id})
	if Str(got, "description") != "e2e template updated" || Str(got, "envContent") != "GREETING=bye\n" {
		t.Fatalf("template.get after update = %v", got)
	}
	t.MustConfirm("template.delete", map[string]any{"id": id})
	t.MustFail("template.get", map[string]any{"id": id}, false)
}

// projTemplateRegistry fetches the community registry, adds it, updates it,
// and returns its ID.
func projTemplateRegistry(t *T) string {
	fetched := projMust(t, "template.registry_fetch", map[string]any{"url": projTemplateRegistryURL})
	remote := projItems(fetched, "templates")
	if Str(fetched, "name") == "" || len(remote) == 0 {
		t.Fatalf("template.registry_fetch = %v", fetched)
	}
	regName := t.Name("registry")
	reg := t.Must("template.registry_create", map[string]any{
		"name": regName, "description": "e2e registry", "url": projTemplateRegistryURL, "enabled": true,
	})
	regID := Str(reg, "id")
	if regID == "" {
		t.Fatalf("template.registry_create = %v", reg)
	}
	t.Cleanup("template.registry_delete", map[string]any{"id": regID})
	if regs := t.Must("template.registry_list", nil); FindItem(Items(regs), "id", regID) == nil {
		t.Fatalf("template.registry_list misses %s: %v", regID, regs)
	}
	t.Must("template.registry_update", map[string]any{
		"id": regID, "name": regName, "description": "e2e registry updated", "url": projTemplateRegistryURL, "enabled": true,
	})
	r := FindItem(Items(t.Must("template.registry_list", nil)), "id", regID)
	if r == nil || Str(r, "description") != "e2e registry updated" {
		t.Fatalf("registry after update = %v", r)
	}
	projRegistryLoaded(t, regID)
	return regID
}

// projTemplateDownload finds a remote template of registry regID and
// downloads it.
func projTemplateDownload(t *T, regID string) {
	var remoteID string
	for _, tpl := range Items(t.Must("template.list_all", nil)) {
		if Str(tpl, "registryId") == regID && Str(tpl, "isRemote") == "true" {
			remoteID = Str(tpl, "id")
			break
		}
	}
	if remoteID == "" {
		t.Fatalf("template.list_all shows no template of registry %s", regID)
	}
	// The compose file lives on registry.getarcane.app, which fails to
	// answer now and then (GitHub's runners got 502 on 2026-10-24). A 5xx,
	// a failed connection or a failed name lookup is that service, not the
	// action, so only the download half is skipped then; anything else (a
	// 404 for a wrong reference, a refused address) fails the scenario.
	// A download overwrites an earlier local copy, so every call needs
	// confirm.
	if res := projAttempt(t, "template.download", map[string]any{"id": remoteID}, true); res.IsError && templateHostDown.MatchString(res.Text) {
		t.Logf("template.download skipped: the template host failed to answer: %s", res.Text)
	} else {
		if res.IsError {
			t.Fatalf("template.download: %s", res.Text)
		}
		dl := res.Data
		localID := Str(dl, "id")
		if localID == "" || localID == remoteID || Str(dl, "isRemote") == "true" || Str(dl, "content") == "" {
			t.Fatalf("template.download = %v", dl)
		}
		t.Cleanup("template.delete", map[string]any{"id": localID})
		if got := t.Must("template.get", map[string]any{"id": localID}); Str(got, "content") != Str(dl, "content") {
			t.Fatalf("downloaded template = %v", got)
		}
		t.MustConfirm("template.delete", map[string]any{"id": localID})
	}
}
