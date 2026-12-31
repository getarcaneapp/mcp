// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

package release

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/releasetargets"
)

// nugetRIDs are the six runtime identifiers, in push order.
var nugetRIDs = []string{"linux-x64", "linux-arm64", "osx-x64", "osx-arm64", "win-x64", "win-arm64"}

// nugetID is the pointer package's id, owner-prefixed like the PyPI
// distribution (the unprefixed ids were unclaimed, so anyone could register
// them first); the runtime packages are nugetID.<rid>, the command arcane-mcp.
const nugetID = "jmrplens-arcane-mcp"

// nugetPlatforms is what build-nuget builds: (release asset, runtime identifier).
func nugetPlatforms() [][2]string {
	targets := releasetargets.All()
	out := make([][2]string, 0, len(targets))
	for _, target := range targets {
		out = append(out, [2]string{target.Asset, target.RID})
	}
	return out
}

func TestNuGetReadme_Text_CarriesTheMCPNameLine(t *testing.T) {
	b, err := os.ReadFile(filepath.Join(root, "nuget", "README.md"))
	if err != nil {
		t.Fatal(err)
	}
	// The registry fetches this version's README from nuget.org and looks for
	// the line, followed by a boundary.
	if !regexp.MustCompile(`(?m)^` + regexp.QuoteMeta(mcpNameLine) + `$`).Match(b) {
		t.Errorf("nuget/README.md lacks the line %q", mcpNameLine)
	}
	// The ids carry the owner prefix, as the PyPI distribution does; the
	// command keeps the unprefixed name.
	for _, want := range []string{"dnx jmrplens-arcane-mcp", "dotnet tool install -g jmrplens-arcane-mcp"} {
		if !strings.Contains(string(b), want) {
			t.Errorf("nuget/README.md does not show `%s` (server.json's runtimeHint runs the first)", want)
		}
	}
}

func TestNuGetPlatforms_Targets_SameAsNPMWithTheirRIDs(t *testing.T) {
	var assets, rids []string
	for _, p := range nugetPlatforms() {
		assets = append(assets, p[0])
		rids = append(rids, p[1])
		goos := map[string]string{"linux": "linux", "osx": "darwin", "win": "windows"}[strings.Split(p[1], "-")[0]]
		goarch := map[string]string{"x64": "amd64", "arm64": "arm64"}[strings.Split(p[1], "-")[1]]
		want := "arcane-mcp-" + goos + "-" + goarch
		if goos == "windows" {
			want += ".exe"
		}
		if p[0] != want {
			t.Errorf("%s carries %s, want %s", p[1], p[0], want)
		}
	}
	var pypiAssets []string
	for _, p := range pypiPlatforms() {
		pypiAssets = append(pypiAssets, p[0])
	}
	if !slices.Equal(rids, nugetRIDs) || !slices.Equal(assets, pypiAssets) {
		t.Errorf("build-nuget builds %v for %v; want %v, the npm and PyPI targets", rids, assets, nugetRIDs)
	}
}

// checkNuGetDigestsOutput holds publish-nuget.yml to handing its caller the
// digests of the packages it validated.
func checkNuGetDigestsOutput(t *testing.T) {
	t.Helper()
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
	load(t, ".github/workflows/publish-nuget.yml", &outputs)
	if outputs.On.WorkflowCall.Outputs["packages_sha256"].Value != "${{ jobs.nuget.outputs.packages_sha256 }}" ||
		outputs.Jobs["nuget"].Outputs["packages_sha256"] != "${{ steps.digests.outputs.sha256 }}" {
		t.Errorf("publish-nuget.yml must output packages_sha256 from the digests step: %+v", outputs)
	}
}

func TestPublishNuGet_Workflow_BuildsValidatesAndNeverPushes(t *testing.T) {
	var call callable
	load(t, ".github/workflows/publish-nuget.yml", &call)
	if len(call.On.WorkflowCall.Inputs) != len(channelInputs) || len(call.On.WorkflowCall.Secrets) != 0 {
		t.Errorf("inputs %v secrets %v: the contract inputs and no secret", call.On.WorkflowCall.Inputs, call.On.WorkflowCall.Secrets)
	}
	checkInputTypes(t, call)
	var wf workflow
	load(t, ".github/workflows/publish-nuget.yml", &wf)
	if len(wf.Jobs) != 1 {
		t.Fatalf("jobs %v, want the one build job", wf.Jobs)
	}
	job := wf.Jobs["nuget"]
	if len(job.Permissions) != 1 || job.Permissions["contents"] != "read" {
		t.Errorf("permissions %v, want contents: read only (the push is release.yml's)", job.Permissions)
	}
	found := map[string]bool{}
	for _, s := range job.Steps {
		checkNuGetBuildStep(t, s, found)
	}
	for _, want := range []string{"verified", "sdk", "minimum sdk", "built", "validated", "validated with the minimum sdk", "digests", "handed on"} {
		if !found[want] {
			t.Errorf("publish-nuget: step %q missing or wrong (signature checked outside a rehearsal, both SDKs held to their SHA-512s, built into dist/nuget at the checked-out commit, validated with --smoke against the assets with each SDK, the validated packages' digests recorded as an output, handed on as nuget-packages)", want)
		}
	}
	checkNuGetDigestsOutput(t)
	var release workflow
	load(t, ".github/workflows/release.yml", &release)
	if wf.Env["COSIGN_VERSION"] != release.Env["COSIGN_VERSION"] {
		t.Errorf("COSIGN_VERSION %q, release.yml %q", wf.Env["COSIGN_VERSION"], release.Env["COSIGN_VERSION"])
	}
	// One SDK everywhere: the validation, the push and `make nuget`.
	up := release.Jobs["upload-nuget"].Env
	mk, err := os.ReadFile(filepath.Join(root, "mk", "release.mk"))
	if err != nil {
		t.Fatal(err)
	}
	checkNuGetSDK(t, wf.Env["DOTNET_SDK_VERSION"], wf.Env["DOTNET_SDK_SHA512"], wf.Env["DOTNET_MIN_SDK_VERSION"], wf.Env["DOTNET_MIN_SDK_SHA512"])
	if up["DOTNET_SDK_VERSION"] != wf.Env["DOTNET_SDK_VERSION"] || up["DOTNET_SDK_SHA512"] != wf.Env["DOTNET_SDK_SHA512"] ||
		!regexp.MustCompile(`(?m)^DOTNET_SDK_VERSION\s*:=\s*`+regexp.QuoteMeta(wf.Env["DOTNET_SDK_VERSION"])+`$`).Match(mk) {
		t.Errorf("the .NET SDK differs between publish-nuget.yml (%s), release.yml's upload-nuget (%s) and mk/release.mk", wf.Env["DOTNET_SDK_VERSION"], up["DOTNET_SDK_VERSION"])
	}
}

// nugetToolFramework is the N of releasetargets.ToolFramework, net<N>.0.
func nugetToolFramework(t *testing.T) int {
	t.Helper()
	tfm := regexp.MustCompile(`^net(\d+)\.0$`).FindStringSubmatch(releasetargets.ToolFramework)
	if tfm == nil {
		t.Fatalf("releasetargets.ToolFramework is %q, want net<N>.0", releasetargets.ToolFramework)
	}
	f, err := strconv.Atoi(tfm[1])
	if err != nil {
		t.Fatal(err)
	}
	return f
}

// checkNuGetSDK checks that publish-nuget pins two exact .NET SDKs with
// their SHA-512s: the newest, which must install the tool's framework
// (releasetargets.ToolFramework; an SDK installs tools of its own .NET
// version and older), and the minimum, of exactly that .NET version, so
// that the smoke test proves the oldest SDK the install pages promise
// (TestNuGetDocs_MinimumSDK_IsTheToolFramework) and a framework bump fails
// it rather than dropping those users.
func checkNuGetSDK(t *testing.T, version, sha512, minVersion, minSHA512 string) {
	t.Helper()
	f := nugetToolFramework(t)
	major := func(name, v, sum string) int {
		sdk := regexp.MustCompile(`^(\d+)\.0\.\d+$`).FindStringSubmatch(v)
		if sdk == nil || !regexp.MustCompile(`^[0-9a-f]{128}$`).MatchString(sum) {
			t.Errorf("%s %q, SHA-512 %q: an exact .NET SDK and its SHA-512", name, v, sum)
			return -1
		}
		n, _ := strconv.Atoi(sdk[1]) // digits, by the pattern
		return n
	}
	if s := major("DOTNET_SDK_VERSION", version, sha512); s >= 0 && s < f {
		t.Errorf("DOTNET_SDK_VERSION %q cannot install a net%d.0 tool", version, f)
	}
	if m := major("DOTNET_MIN_SDK_VERSION", minVersion, minSHA512); m >= 0 && m != f {
		t.Errorf("DOTNET_MIN_SDK_VERSION %q: the minimum SDK must be of the tool's .NET version, %d", minVersion, f)
	}
}

// TestNuGetDocs_MinimumSDK_IsTheToolFramework holds every page that tells a
// user which .NET SDK the tool needs to releasetargets.ToolFramework: an SDK
// older than the framework cannot install the tool, and a newer minimum
// would be a promise publish-nuget's minimum-SDK smoke test does not check.
func TestNuGetDocs_MinimumSDK_IsTheToolFramework(t *testing.T) {
	f := nugetToolFramework(t)
	promise := regexp.MustCompile(`\.NET (\d+)\+ SDK|\.NET (\d+) SDK or later|SDK de \.NET (\d+) o posterior`)
	for _, name := range []string{
		"README.md", "nuget/README.md", "llms.txt", "llms-install.md", "cmd/release_packages/validate_nuget.go",
		"site/src/content/docs/install/nuget.md", "site/src/content/docs/install/overview.md",
		"site/src/content/docs/development/release.md",
		"site/src/content/docs/es/install/nuget.md", "site/src/content/docs/es/install/overview.md",
		"site/src/content/docs/es/development/release.md",
	} {
		b, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(name)))
		if err != nil {
			t.Fatal(err)
		}
		found := promise.FindAllSubmatch(b, -1)
		if len(found) == 0 {
			t.Errorf("%s names no minimum .NET SDK (\".NET N+ SDK\", \".NET N SDK or later\", \"SDK de .NET N o posterior\")", name)
		}
		for _, m := range found {
			n := string(m[1]) + string(m[2]) + string(m[3]) // one group matched
			if n != strconv.Itoa(f) {
				t.Errorf("%s: %q, but the tool targets net%d.0", name, m[0], f)
			}
		}
	}
}

// checkNuGetBuildStep checks one step of publish-nuget's job and records in
// found which of the expected steps it is.
func checkNuGetBuildStep(t *testing.T, s step, found map[string]bool) {
	t.Helper()
	checkNuGetSDKStep(s, found)
	switch {
	case strings.Contains(s.Run, "cosign verify-blob"):
		found["verified"] = s.If == "${{ !inputs.rehearsal }}" && strings.Contains(s.Run, "release.yml@refs/tags/${RELEASE_TAG}")
	case runsTool(s, "build-nuget"):
		found["built"] = strings.Contains(s.Run, "--out dist/nuget") && strings.Contains(s.Run, `--commit "$(git rev-parse HEAD)"`)
	case strings.Contains(s.Run, "sha256sum -- *.nupkg"):
		found["digests"] = s.ID == "digests" && s.WorkingDirectory == "dist/nuget/packages" && strings.Contains(s.Run, `"$GITHUB_OUTPUT"`) &&
			found["validated"] && found["validated with the minimum sdk"]
	case strings.HasPrefix(s.Uses, "actions/upload-artifact@"):
		found["handed on"] = s.With["name"] == "nuget-packages" && s.With["path"] == "dist/nuget/packages/"
	}
	if strings.HasPrefix(s.Uses, "NuGet/login@") || strings.Contains(s.Run, "--api-key") {
		t.Errorf("step %q logs in or pushes; only release.yml's upload-nuget may", s.Name)
	}
}

// checkNuGetSDKStep records in found the steps that install each of
// publish-nuget's two SDKs, held to its SHA-512 and exported as its root,
// and the steps that validate the built packages with --smoke through it.
func checkNuGetSDKStep(s step, found map[string]bool) {
	for _, sdk := range []struct{ installed, validated, env, archive, root string }{
		{"sdk", "validated", "DOTNET_SDK", "dotnet-sdk.tar.gz", "DOTNET_ROOT=$RUNNER_TEMP/dotnet"},
		{"minimum sdk", "validated with the minimum sdk", "DOTNET_MIN_SDK", "dotnet-min-sdk.tar.gz", "DOTNET_MIN_ROOT=$RUNNER_TEMP/dotnet-min"},
	} {
		root, _, _ := strings.Cut(sdk.root, "=")
		switch {
		case strings.Contains(s.Run, "dotnet-sdk-${"+sdk.env+"_VERSION}-linux-x64.tar.gz"):
			found[sdk.installed] = strings.Contains(s.Run, `echo "${`+sdk.env+`_SHA512}  `+sdk.archive+`" | sha512sum -c -`) &&
				strings.Contains(s.Run, `echo "`+sdk.root+`" >> "$GITHUB_ENV"`)
		case runsTool(s, "validate-nuget") && strings.Contains(s.Run, `--dotnet "$`+root+`/dotnet"`):
			found[sdk.validated] = strings.Contains(s.Run, "--smoke") && strings.Contains(s.Run, "--binaries dist/assets") && found["built"]
		}
	}
}

func TestReleaseWorkflow_NuGet_AfterPublishAndBeforeTheRegistry(t *testing.T) {
	checkBuildAndUploadHooks(t, "nuget")
}

// checkBuildAndUploadHooks checks the two release.yml jobs of a channel
// whose upload has to be top-level (PyPI, NuGet): the build hook calls
// publish-<channel>.yml after publish with the contract inputs and read
// access only, and the registry waits for both, accepting a skipped upload
// in a rehearsal only.
func checkBuildAndUploadHooks(t *testing.T, channel string) {
	t.Helper()
	var release workflow
	load(t, ".github/workflows/release.yml", &release)
	build, upload := "publish-"+channel, "upload-"+channel
	hook := release.Jobs[build]
	if hook.Uses != "./.github/workflows/"+build+".yml" || !slices.Contains(hook.Needs, "publish") || !strings.Contains(hook.If, `"skipped"`) {
		t.Errorf("release.yml %s: uses %q needs %v if %q", build, hook.Uses, hook.Needs, hook.If)
	}
	if len(hook.Permissions) != 1 || hook.Permissions["contents"] != "read" {
		t.Errorf("%s permissions %v, want contents: read only", build, hook.Permissions)
	}
	for name := range channelInputs {
		if hook.With[name] == "" {
			t.Errorf("%s is not given %s", build, name)
		}
	}
	registry := release.Jobs["publish-registry"]
	for _, need := range []string{build, upload} {
		if !slices.Contains(registry.Needs, need) || !strings.Contains(registry.If, "needs."+need+".result == 'success'") {
			t.Errorf("the registry fetches the %s version: publish-registry must wait for %s", channel, need)
		}
	}
	if !strings.Contains(registry.If, "(needs."+upload+".result == 'success' || (github.event_name == 'workflow_dispatch' && needs."+upload+".result == 'skipped'))") {
		t.Errorf("publish-registry must accept a skipped %s in a rehearsal, and only there", upload)
	}
}

// The push: on a tag push only, in the environment the trusted publishing
// policy names, with the OIDC identity and the attestation store, running
// only pinned actions and the pinned SDK on the validated packages, runtime
// packages before the pointer.
func TestReleaseWorkflow_UploadNuGet_TrustedPublishingOnly(t *testing.T) {
	var release workflow
	load(t, ".github/workflows/release.yml", &release)
	up := release.Jobs["upload-nuget"]
	if !slices.Contains(up.Needs, "publish-nuget") || up.If != "${{ github.event_name == 'push' && needs.publish-nuget.result == 'success' }}" {
		t.Errorf("upload-nuget needs %v if %q: after publish-nuget, never in a rehearsal", up.Needs, up.If)
	}
	if up.Environment != "release" || len(up.Permissions) != 2 || up.Permissions["id-token"] != "write" || up.Permissions["attestations"] != "write" {
		t.Errorf("upload-nuget environment %q permissions %v: release; id-token and attestations write only", up.Environment, up.Permissions)
	}
	// The push order is build-nuget's: its six runtime packages, then the
	// pointer that names them.
	var order []string
	for _, p := range nugetPlatforms() {
		order = append(order, nugetID+"."+p[1])
	}
	order = append(order, nugetID)
	found := checkUploadNuGetSteps(t, up.Steps, order)
	for _, want := range []string{"downloaded", "checked", "attested", "logged in", "pushed"} {
		if !found[want] {
			t.Errorf("upload-nuget: %q missing or wrong (download nuget-packages, hold them to publish-nuget's digests, attest, NuGet/login as jmrplens, push in build-nuget's order with --skip-duplicate and the key from the environment, in that order)", want)
		}
	}
}

// The wait for nuget.org's listing is verify-published's (a 40-minute
// deadline), which holds no identity and has the time it needs; the registry
// waits for it.
func TestReleaseWorkflow_VerifyPublished_WaitsForNuGetWithoutIdentity(t *testing.T) {
	var release workflow
	load(t, ".github/workflows/release.yml", &release)
	if _, ok := release.Jobs["verify-nuget-listed"]; ok {
		t.Error("verify-nuget-listed is back; verify-published waits for nuget.org's listing")
	}
	v := release.Jobs["verify-published"]
	if !slices.Contains(v.Needs, "upload-nuget") || len(v.Permissions) != 1 || v.Permissions["contents"] != "read" || v.Timeout < 45 {
		t.Errorf("verify-published: needs %v permissions %v timeout %d; after upload-nuget, contents: read only, time for the NuGet deadline", v.Needs, v.Permissions, v.Timeout)
	}
	var deadline bool
	for _, s := range v.Steps {
		deadline = deadline || (runsTool(s, "verify-published") && strings.Contains(s.Run, "--nuget-deadline 2400"))
	}
	if !deadline {
		t.Error("verify-published must give NuGet its 40-minute deadline")
	}
}

// checkUploadNuGetSteps walks upload-nuget's steps in order and records
// which expected step each is, each counting only after the ones before it;
// any other action is an error.
func checkUploadNuGetSteps(t *testing.T, steps []step, order []string) map[string]bool {
	t.Helper()
	found := map[string]bool{}
	for _, s := range steps {
		switch {
		case strings.HasPrefix(s.Uses, "actions/download-artifact@"):
			found["downloaded"] = s.With["name"] == "nuget-packages" && s.With["path"] == "dist/nuget"
		case strings.Contains(s.Run, "sha256sum --strict -c -"):
			found["checked"] = found["downloaded"] && s.WorkingDirectory == "dist/nuget" &&
				s.Env["PACKAGES_SHA256"] == "${{ needs.publish-nuget.outputs.packages_sha256 }}" &&
				strings.Contains(s.Run, `printf '%s\n' "$PACKAGES_SHA256" | sha256sum --strict -c -`) &&
				strings.Contains(s.Run, `test "$(find . -type f | wc -l)" -eq 7`)
		case strings.HasPrefix(s.Uses, "actions/attest-build-provenance@"):
			found["attested"] = found["checked"] && s.With["subject-path"] == "dist/nuget/*.nupkg"
		case strings.HasPrefix(s.Uses, "NuGet/login@"):
			found["logged in"] = found["attested"] && s.With["user"] == "jmrplens"
		case strings.Contains(s.Run, "nuget push"):
			// dotnet nuget push reads NUGET_API_KEY, so the key stays off the
			// command line.
			found["pushed"] = found["logged in"] && strings.Contains(s.Run, "--skip-duplicate") && !strings.Contains(s.Run, "--api-key") &&
				s.Env["NUGET_API_KEY"] == "${{ steps.login.outputs.NUGET_API_KEY }}" &&
				strings.Contains(s.Run, "for id in "+strings.Join(order, " ")+"; do")
		case strings.Contains(s.Run, "v3-flatcontainer"):
			t.Error("upload-nuget waits for the listing while holding the identity; verify-published does that")
		case s.Uses != "":
			t.Errorf("upload-nuget runs %s; it holds the publishing identity", s.Uses)
		}
	}
	return found
}
