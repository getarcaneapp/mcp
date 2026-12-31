// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/jmrplens/arcane-mcp/v3/cmd/internal/standin"
)

// parts are the programs this test binary plays when it is copied under their
// name. A test file that needs another one adds it in its init function.
//
// The tests that write a stand-in do not run in parallel: on Linux, a program
// that another goroutine starts while the copy is being written holds the copy
// open, and it cannot be started.
var parts = map[string]standin.Part{
	"arcane-mcp":           playServer,
	"jmrplens-arcane-mcp":  playServer,
	"program-that-prints":  func(args []string) int { fmt.Print(args); return 0 },
	"program-that-hangs":   func([]string) int { time.Sleep(time.Minute); return 0 },
	"program-that-refuses": func([]string) int { fmt.Print("half"); fmt.Fprint(os.Stderr, " no disk \n"); return 3 },
	"program-that-leaves":  playLeaver,
}

// playLeaver ends well and leaves a program behind that has its output open,
// as a build server or a cache does. It prints the number of its process. With
// arguments it is that program, and with "fails" it ends badly.
func playLeaver(args []string) int {
	if len(args) > 0 && args[0] == "stay" {
		time.Sleep(time.Minute)
		return 0
	}
	self, err := os.Executable()
	if err != nil {
		return 9
	}
	left := exec.CommandContext(context.Background(), self, "stay")
	left.Stdout, left.Stderr = os.Stdout, os.Stderr
	if err = left.Start(); err != nil {
		return 9
	}
	fmt.Print(left.Process.Pid)
	if len(args) > 0 {
		return 3
	}
	return 0
}

func TestMain(m *testing.M) {
	standin.Main(parts)
	os.Exit(m.Run())
}

// writeStandIn writes the stand-in of a program into dir and returns its path.
func writeStandIn(t *testing.T, dir, name string) string {
	t.Helper()
	return standin.Write(t, filepath.Join(dir, standin.File(runtime.GOOS, name)))
}

// standInMode is the variable that says how the server behaves.
const standInMode = "STAND_IN"

// playServer is a release binary, 1.2.3: it prints its version, and answers an
// MCP client on standard input and output until its input ends. Lines that are
// no answer come first, as from `dotnet dnx`.
//
// What STAND_IN makes it do instead has the name of what is wrong with it.
func playServer(args []string) int {
	mode := os.Getenv(standInMode)
	if len(args) > 0 && args[0] == "--version" {
		if mode == "no-version" {
			fmt.Println("segmentation fault")
		} else {
			fmt.Println("arcane-mcp 1.2.3 (abc, today)")
		}
		return 0
	}
	if mode == "dead" {
		fmt.Fprintln(os.Stderr, "no such library")
		return 1
	}
	fmt.Println("not a JSON line")
	fmt.Println(`{"method":"notifications/message"}`)
	fmt.Println(`{"id":3,"result":{}}`)
	version, tools := "1.2.3", `{"name":"arcane_find_action"},{"name":"arcane_execute_action"}`
	switch mode {
	case "old-server":
		version = "1.2.2"
	case "one-tool":
		tools = `{"name":"arcane_find_action"}`
	}
	answers := map[string]string{
		"1": `{"id":1,"result":{"serverInfo":{"name":"arcane-mcp","version":"` + version + `"}}}` + "\n",
		"2": `{"id":2,"result":{"tools":[` + tools + `]}}` + "\n",
	}
	for in := bufio.NewScanner(os.Stdin); in.Scan(); {
		var request struct {
			ID json.RawMessage `json:"id"`
		}
		if err := json.Unmarshal(in.Bytes(), &request); err != nil {
			return 1
		}
		if mode != "mute" {
			fmt.Print(answers[string(request.ID)])
		}
	}
	if mode == "lingers" {
		time.Sleep(time.Minute)
	}
	return 0
}
