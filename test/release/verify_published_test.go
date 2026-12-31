// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

package release

import (
	"slices"
	"strings"
	"testing"
)

// verify-published reads every channel back with no write permission and no
// identity, after every publisher; everything that announces the version to
// a third party waits for it; a rehearsal runs the same command over its own
// packages from local stand-ins.
func TestReleaseWorkflow_VerifyPublished_GatesTheAnnouncements(t *testing.T) {
	var release workflow
	load(t, ".github/workflows/release.yml", &release)
	v := release.Jobs["verify-published"]
	for _, need := range []string{"publish", "publish-image", "publish-npm", "publish-pypi", "upload-pypi", "publish-nuget", "upload-nuget"} {
		if !slices.Contains(v.Needs, need) {
			t.Errorf("verify-published does not wait for %s", need)
		}
	}
	if len(v.Permissions) != 1 || v.Permissions["contents"] != "read" || v.Environment != "" {
		t.Errorf("verify-published permissions %v environment %q: contents: read only, no environment (no secret, no identity)", v.Permissions, v.Environment)
	}
	found := map[string]bool{}
	for _, s := range v.Steps {
		checkVerifyStep(s, found)
	}
	for _, want := range []string{"signature", "image", "channels", "rehearsal"} {
		if !found[want] {
			t.Errorf("verify-published: step %q missing or wrong", want)
		}
	}
	for _, job := range []string{"publish-registry", "publish-homebrew", "publish-winget"} {
		j := release.Jobs[job]
		if !slices.Contains(j.Needs, "verify-published") || !strings.Contains(j.If, "needs.verify-published.result == 'success'") {
			t.Errorf("%s announces the version and must wait for a successful verify-published: needs %v if %q", job, j.Needs, j.If)
		}
	}
}

// checkVerifyStep records which expected step of verify-published s is.
func checkVerifyStep(s step, found map[string]bool) {
	realRun := s.If == "github.event_name == 'push'"
	switch {
	case strings.Contains(s.Run, "cosign verify-blob") && strings.Contains(s.Run, "gh release download"):
		found["signature"] = realRun && strings.Contains(s.Run, "release.yml@refs/tags/${RELEASE_TAG}")
	case strings.Contains(s.Run, "cosign verify \"${GHCR_IMAGE}@${digest}\""):
		found["image"] = realRun && strings.Contains(s.Run, "publish-image.yml@refs/tags/${RELEASE_TAG}") && strings.Contains(s.Run, "--version")
	case runsTool(s, "verify-published") && strings.Contains(s.Run, "fake_registries.py"):
		found["rehearsal"] = s.If == "github.event_name == 'workflow_dispatch'" && strings.Contains(s.Run, "--sign-nuget") && strings.Contains(s.Run, "--wheels-sha256") &&
			strings.Contains(s.Run, "--npm-sha256") && strings.Contains(s.Run, `trap 'kill "$fake"' EXIT`)
	case runsTool(s, "verify-published"):
		found["channels"] = realRun && strings.Contains(s.Run, "published/checksums.txt") && strings.Contains(s.Run, "--wheels-sha256") &&
			strings.Contains(s.Run, "--npm-sha256") && strings.Contains(s.Run, "--hard-deadline") &&
			strings.Contains(s.Run, "--packages-sha256") && strings.Contains(s.Run, "--mcpb-dir")
	}
}

// publish-npm hands verify-published the digests of the tarballs it
// validated, as publish-pypi and publish-nuget do for theirs.
func TestPublishNPM_Workflow_HandsOnTheValidatedDigests(t *testing.T) {
	var outputs struct {
		On struct {
			WorkflowCall struct {
				Outputs map[string]struct {
					Value string `yaml:"value"`
				} `yaml:"outputs"`
			} `yaml:"workflow_call"`
		} `yaml:"on"`
		Jobs map[string]struct {
			Outputs map[string]string `yaml:"outputs"`
		} `yaml:"jobs"`
	}
	load(t, ".github/workflows/publish-npm.yml", &outputs)
	if outputs.On.WorkflowCall.Outputs["npm_sha256"].Value != "${{ jobs.npm.outputs.npm_sha256 }}" ||
		outputs.Jobs["npm"].Outputs["npm_sha256"] != "${{ steps.digests.outputs.sha256 }}" {
		t.Errorf("publish-npm.yml must output npm_sha256 from the digests step: %+v", outputs)
	}
	var wf workflow
	load(t, ".github/workflows/publish-npm.yml", &wf)
	validated := false
	for _, s := range wf.Jobs["npm"].Steps {
		if strings.Contains(s.Run, "validate-npm.mjs") {
			validated = true
		}
		if s.ID == "digests" && (!validated || s.WorkingDirectory != "dist/npm/tarballs" || !strings.Contains(s.Run, "sha256sum -- *.tgz")) {
			t.Error("the digests step must hash dist/npm/tarballs right after the validation")
		}
	}
	var release workflow
	load(t, ".github/workflows/release.yml", &release)
	if release.Jobs["verify-published"].Env["NPM_SHA256"] != "${{ needs.publish-npm.outputs.npm_sha256 }}" {
		t.Error("verify-published must receive publish-npm's npm_sha256")
	}
}
