// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

package arcane

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
)

// VersionPath is Arcane's public version route (catalog action
// server.version, operation getVersion), under APIPrefix. It needs no
// credential, and none is sent to it.
const VersionPath = "/version"

// maxVersionBody bounds how much of the version answer is read.
const maxVersionBody = 64 << 10

// Version is the release an Arcane instance reports, such as v2.17.0. The
// zero value is an unknown version: a development build ("next", a commit),
// an answer that names no release, or a version that could not be read.
// Unknown is a normal state, never an error: every comparison with an
// unknown version is false.
type Version struct {
	// Major, Minor and Patch are the release numbers; zero when unknown.
	Major, Minor, Patch int
	// Pre is the prerelease part without its '-' ("next.1" in
	// v2.4.0-next.1), empty for a release.
	Pre   string
	raw   string
	known bool
}

// ParseVersion reads an Arcane version string: "v2.17.0", "2.17.0",
// "2.17" (patch 0), with an optional prerelease ("-next.1") and build
// metadata ("+abc", ignored). Anything else is kept as an unknown version
// whose String is the trimmed input: "next", a commit hash, "", and
// v0.0.0, which Arcane reports when it was built without a version.
func ParseVersion(s string) Version {
	raw := strings.TrimSpace(s)
	v := Version{raw: raw}
	core := strings.TrimPrefix(strings.TrimPrefix(raw, "v"), "V")
	core, _, _ = strings.Cut(core, "+")
	core, pre, isPre := strings.Cut(core, "-")
	if isPre && pre == "" {
		return Version{raw: raw}
	}
	v.Pre = pre
	parts := strings.Split(core, ".")
	if len(parts) < 2 || len(parts) > 3 {
		return Version{raw: raw}
	}
	nums := [3]int{}
	for i, p := range parts {
		// Atoi takes a sign too, but '+' and '-' have been cut off above.
		n, err := strconv.Atoi(p)
		if err != nil {
			return Version{raw: raw}
		}
		nums[i] = n
	}
	if nums == [3]int{} {
		return Version{raw: raw}
	}
	v.Major, v.Minor, v.Patch, v.known = nums[0], nums[1], nums[2], true
	return v
}

// Known reports whether v names a release (or a prerelease of one).
func (v Version) Known() bool { return v.known }

// String is the version as it was reported, trimmed; "" when nothing was.
func (v Version) String() string { return v.raw }

// AtLeast reports whether v is the release major.minor.patch or a later
// one. An unknown version is never at least anything, and a prerelease
// comes before its release (v2.17.0-next.1 is not at least 2.17.0, but is
// at least 2.16.9), so a handler that branches on a feature takes the path
// that works on older Arcane when in doubt.
func (v Version) AtLeast(major, minor, patch int) bool {
	if !v.known {
		return false
	}
	order := cmp.Or(cmp.Compare(v.Major, major), cmp.Compare(v.Minor, minor), cmp.Compare(v.Patch, patch))
	return order > 0 || (order == 0 && v.Pre == "")
}

// SameMinor reports whether v and o are both known and share major.minor:
// the releases between which Arcane's API is expected not to move.
func (v Version) SameMinor(o Version) bool {
	return v.known && o.known && v.Major == o.Major && v.Minor == o.Minor
}

// MajorMinor is "v<major>.<minor>", or "" when v is unknown.
func (v Version) MajorMinor() string {
	if !v.known {
		return ""
	}
	return fmt.Sprintf("v%d.%d", v.Major, v.Minor)
}

// ReadVersion asks the Arcane server at baseURL (a trailing /api is
// accepted) for its version, on Arcane's public version route and without
// any credential: hc should be a client that adds none. The error names
// what failed; a version that is read but names no release is returned as
// an unknown Version with a nil error.
func ReadVersion(ctx context.Context, hc *http.Client, baseURL, userAgent string) (Version, error) {
	req, err := PublicRequest(ctx, baseURL, VersionPath, userAgent)
	if err != nil {
		return Version{}, fmt.Errorf("arcane version: %w", err)
	}
	req.Header.Set("Accept", "application/json")
	resp, err := hc.Do(req)
	if err != nil {
		return Version{}, fmt.Errorf("arcane version: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxVersionBody))
	if err != nil {
		return Version{}, fmt.Errorf("arcane version: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return Version{}, fmt.Errorf("arcane version: answered %d", resp.StatusCode)
	}
	var out struct {
		CurrentVersion *string `json:"currentVersion"`
	}
	if err = json.Unmarshal(body, &out); err != nil {
		return Version{}, fmt.Errorf("arcane version: %w", err)
	}
	if out.CurrentVersion == nil {
		return Version{}, errors.New("arcane version: the answer has no currentVersion")
	}
	return ParseVersion(*out.CurrentVersion), nil
}
