// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

package main

import (
	"bytes"
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"slices"
	"sync"
	"time"
)

// serverEnv is what the server of a smoke test is configured with: an Arcane
// that is not there, since a name under .invalid never resolves (RFC 2606),
// and a key that opens nothing.
var serverEnv = []string{"ARCANE_URL=https://arcane.invalid:3552", "ARCANE_API_KEY=smoke-test"}

// serverTools are the tools the server has as it is installed, sorted.
var serverTools = []string{"arcane_execute_action", "arcane_find_action"}

// requests are what an MCP client sends first: initialize, with id 1, and
// tools/list, with id 2.
const requests = `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"release-packages","version":"0"}}}
{"jsonrpc":"2.0","method":"notifications/initialized"}
{"jsonrpc":"2.0","id":2,"method":"tools/list"}
`

// checkSession starts the server as an MCP client does and holds its answers
// to the version of the packages and to the tools it has by default.
func (v *validation) checkSession(ctx context.Context, label string, argv, env []string) {
	got, err := v.exchange(ctx, argv, append(slices.Clone(env), serverEnv...))
	if err != nil {
		v.problemf("%s: %v", label, err)
		return
	}
	v.judge(label, got)
}

// judge holds what a server answered to what the release binary answers.
func (v *validation) judge(label string, got session) {
	info := got.initialize.ServerInfo
	if info.Name != commandName || info.Version != v.version {
		v.problemf("%s: initialize answered the server %q %q, expected %q %q", label, info.Name, info.Version, commandName, v.version)
		return
	}
	names := make([]string, 0, len(serverTools))
	for _, tool := range got.list.Tools {
		names = append(names, tool.Name)
	}
	slices.Sort(names)
	if !slices.Equal(names, serverTools) {
		v.problemf("%s: tools/list answered %q, expected %q", label, names, serverTools)
		return
	}
	v.printf("  %s: initialize and tools/list: %s %s, %d tools\n", label, info.Name, info.Version, len(names))
}

// session is what a server answered.
type session struct {
	initialize struct {
		ServerInfo struct {
			Name    string `json:"name"`
			Version string `json:"version"`
		} `json:"serverInfo"`
	}
	list struct {
		Tools []struct {
			Name string `json:"name"`
		} `json:"tools"`
	}
}

// exchange starts a server, sends both requests and returns the answers. The
// server's input stays open until both are here, because its end is what tells
// a server on standard input and output to stop. Then it has to end by itself.
func (v *validation) exchange(ctx context.Context, argv, env []string) (session, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	cmd := v.start(ctx, argv, env)
	answers := newAnswers()
	var stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = answers, &stderr
	stdin, noPipe := cmd.StdinPipe()
	if err := errors.Join(noPipe, cmd.Start()); err != nil {
		return session{}, fmt.Errorf("the server did not start: %w", err)
	}
	ended := make(chan struct{})
	go func() {
		defer close(ended)
		_ = cmd.Wait() // how a server that has answered ends is not judged
	}()
	// A server that has ended already takes nothing, and has no answers.
	_, _ = io.WriteString(stdin, requests)

	late := wait(answers.complete, ended, v.limits.answers)
	_ = stdin.Close()
	var hung bool
	if !late {
		hung = wait(ended, nil, v.limits.ending)
	}
	cancel()
	<-ended // its output is whole, and nothing writes to stderr any more
	got, err := answers.session()
	switch {
	case late:
		return session{}, fmt.Errorf("no answer to initialize and tools/list within %s%s", v.limits.answers, said(stderr.Bytes()))
	case err != nil:
		return session{}, fmt.Errorf("the server ended without an answer to initialize and tools/list: %w%s", err, said(stderr.Bytes()))
	case hung:
		return session{}, fmt.Errorf("the server was still running %s after its input ended", v.limits.ending)
	}
	return got, nil
}

// wait waits for one of two events and says whether the limit came first.
func wait(event, other <-chan struct{}, limit time.Duration) (late bool) {
	timer := time.NewTimer(limit)
	defer timer.Stop()
	select {
	case <-event:
	case <-other:
	case <-timer.C:
		return true
	}
	return false
}

// answers takes a server's standard output and keeps the answers to both
// requests. A line that is not a JSON-RPC message, and a message that is not
// an answer, are passed over: `dotnet dnx` prints its own on the first run.
type answers struct {
	complete chan struct{} // closed when both are here

	mu   sync.Mutex
	line []byte // the last one, not ended yet
	byID map[string]jsontext.Value
}

// newAnswers has no answer yet.
func newAnswers() *answers {
	return &answers{complete: make(chan struct{}), byID: map[string]jsontext.Value{}}
}

// Write takes the next part of the output.
func (a *answers) Write(output []byte) (int, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.line = append(a.line, output...)
	for {
		line, rest, ended := bytes.Cut(a.line, []byte("\n"))
		if !ended {
			return len(output), nil
		}
		a.line = rest
		a.keep(line)
	}
}

// keep keeps a line that is the first answer to a request. A server numbers
// its own requests, which have a method, as it likes.
func (a *answers) keep(line []byte) {
	var message struct {
		ID     jsontext.Value `json:"id"`
		Method jsontext.Value `json:"method"`
		Result jsontext.Value `json:"result"`
	}
	if json.Unmarshal(line, &message) != nil || message.Method != nil {
		return
	}
	id := string(message.ID)
	if _, answered := a.byID[id]; answered || id != "1" && id != "2" {
		return
	}
	a.byID[id] = message.Result
	if len(a.byID) == 2 {
		close(a.complete)
	}
}

// session reads both answers once the server has ended. Its last line may
// have no end.
func (a *answers) session() (session, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.keep(a.line)
	var got session
	for _, answer := range []struct {
		id string
		to any
	}{{"1", &got.initialize}, {"2", &got.list}} {
		result, answered := a.byID[answer.id]
		if !answered {
			return session{}, fmt.Errorf("none to the request %s", answer.id)
		}
		if err := json.Unmarshal(result, answer.to); err != nil {
			return session{}, fmt.Errorf("the answer to the request %s: %w", answer.id, err)
		}
	}
	return got, nil
}
