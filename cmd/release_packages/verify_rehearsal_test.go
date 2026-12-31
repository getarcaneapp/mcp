// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

package main

import (
	"bufio"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestVerifyPublished_FakeRegistries_Rehearsal is what a release rehearsal
// does: the packages of the run are read back from scripts/fake_registries.py.
// Another wheel in its directory fails.
func TestVerifyPublished_FakeRegistries_Rehearsal(t *testing.T) {
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 is not on PATH")
	}
	r := newPublishedRelease(t)
	for address, data := range r.answers {
		if name, found := strings.CutPrefix(address, onGitHub); found {
			writeTestFile(t, filepath.Join(r.working, "release", name), data)
		}
	}
	for path, data := range r.files {
		writeTestFile(t, filepath.Join(r.working, filepath.FromSlash(path)), data)
	}
	base := serveFakes(t, python, r.working)
	args := append([]string{"1.2.3", checksumsName, "--retry-budget", "0", "--release-url", base + "/release"}, strings.Fields(allHanded)...)
	for _, channel := range []string{"npm", "pypi", "nuget"} {
		args = append(args, "--"+channel+"-url", base+"/"+channel)
	}
	if err = runVerifyPublished(t.Context(), r.call, args); err != nil {
		t.Errorf("%v\n%s", err, r.printed)
	}
	// The six wheels have no statement of who uploaded them.
	r.says(t, "rehearsal", "who uploaded the wheels is not checked", "\n69 checks passed; every channel serves what the release signed.\n")

	writeTestFile(t, filepath.Join(r.working, "pypi", armWheel), packed(t, entry{name: "a"}))
	if err = runVerifyPublished(t.Context(), r.call, args); err == nil || !strings.Contains(err.Error(), "pypi win-arm64: "+armWheel+" is sha256 ") {
		t.Errorf("another wheel: %v", err)
	}
}

// serveFakes starts the stand-in registries over the packages in dir and
// returns their address. They end with the test.
func serveFakes(t *testing.T, python, dir string) string {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), python, filepath.Join("..", "..", "scripts", "fake_registries.py"), "--sign-nuget",
		"--release", filepath.Join(dir, "release"), "--npm", filepath.Join(dir, "npm"),
		"--pypi", filepath.Join(dir, "pypi"), "--nuget", filepath.Join(dir, "nuget"))
	cmd.Env = append(os.Environ(), "PYTHONDONTWRITEBYTECODE=1")
	cmd.Stderr = os.Stderr
	// An interrupt lets Python end by itself and write its coverage. Windows
	// has no such signal: it is ended at once there.
	cmd.Cancel = func() error {
		if cmd.Process.Signal(os.Interrupt) != nil {
			return cmd.Process.Kill()
		}
		return nil
	}
	cmd.WaitDelay = 10 * time.Second
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err = cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Wait() })
	line, err := bufio.NewReader(stdout).ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(line)
}
