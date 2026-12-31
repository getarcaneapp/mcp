// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

package main

import (
	"bytes"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// newTestValidation is a validation of the version 1.2.3 with short limits,
// and what it prints.
func newTestValidation() (*validation, *bytes.Buffer) {
	var printed bytes.Buffer
	v := (&call{stdout: &printed, stderr: &printed}).newValidation("1.2.3")
	return v, &printed
}

// expectProblems holds the problems of v to the texts, one each, in order.
func expectProblems(t *testing.T, name string, v *validation, texts ...string) {
	t.Helper()
	same := len(v.problems) == len(texts)
	for i := 0; same && i < len(texts); i++ {
		same = strings.Contains(v.problems[i], texts[i])
	}
	if !same {
		t.Errorf("%s: problems %q, want %q", name, v.problems, texts)
	}
}

func TestNewValidation_Limits_AsTheScriptsHadThem(t *testing.T) {
	v, _ := newTestValidation()
	if want := (limits{program: 10 * time.Minute, answers: 20 * time.Second, ending: 10 * time.Second, pipes: 3 * time.Second}); v.limits != want {
		t.Errorf("limits %+v, want %+v", v.limits, want)
	}
}

func TestCheckSession_Server_HeldToItsAnswers(t *testing.T) {
	server := writeStandIn(t, t.TempDir(), "arcane-mcp")
	for _, c := range []struct {
		mode    string
		change  func(l *limits)
		problem string
	}{
		{mode: ""},
		{mode: "old-server", problem: `server: initialize answered the server "arcane-mcp" "1.2.2", expected "arcane-mcp" "1.2.3"`},
		{mode: "one-tool", problem: `server: tools/list answered ["arcane_find_action"], expected ["arcane_execute_action" "arcane_find_action"]`},
		{
			mode: "mute", change: func(l *limits) { l.answers = 300 * time.Millisecond },
			problem: "server: no answer to initialize and tools/list within 300ms",
		},
		{mode: "dead", problem: "server: the server ended without an answer to initialize and tools/list: none to the request 1: no such library"},
		{
			mode: "lingers", change: func(l *limits) { l.ending = 300 * time.Millisecond },
			problem: "server: the server was still running 300ms after its input ended",
		},
	} {
		t.Run("mode "+c.mode, func(t *testing.T) {
			v, printed := newTestValidation()
			if c.change != nil {
				c.change(&v.limits)
			}
			begun := time.Now()
			v.checkSession(t.Context(), "server", []string{server}, []string{standInMode + "=" + c.mode})
			if took := time.Since(begun); took > 15*time.Second {
				t.Errorf("it took %s: the server was waited for", took)
			}
			if c.problem != "" {
				expectProblems(t, "session", v, c.problem)
				return
			}
			expectProblems(t, "session", v)
			if want := "  server: initialize and tools/list: arcane-mcp 1.2.3, 2 tools\n"; printed.String() != want {
				t.Errorf("printed %q, want %q", printed, want)
			}
		})
	}
	v, _ := newTestValidation()
	missing := filepath.Join(t.TempDir(), "missing")
	v.checkSession(t.Context(), "missing", []string{missing}, nil)
	expectProblems(t, "missing", v, "missing: the server did not start: ")
}

// TestCheckSession_AnotherServer_Refused: a server with the right version and
// another name is not this one.
func TestCheckSession_AnotherServer_Refused(t *testing.T) {
	a := newAnswers()
	if _, err := a.Write([]byte(`{"id":1,"result":{"serverInfo":{"name":"other","version":"1.2.3"}}}` + "\n" + `{"id":2,"result":{}}`)); err != nil {
		t.Fatal(err)
	}
	got, err := a.session()
	if err != nil {
		t.Fatal(err)
	}
	v, printed := newTestValidation()
	v.judge("server", got)
	expectProblems(t, "another name", v, `initialize answered the server "other" "1.2.3"`)
	if printed.Len() != 0 {
		t.Errorf("printed %q", printed)
	}
}

// TestAnswers_NamesInAnotherCase_NotRead: what a client would not see in an
// answer is not in it.
func TestAnswers_NamesInAnotherCase_NotRead(t *testing.T) {
	a := newAnswers()
	_, _ = a.Write([]byte(`{"id":1,"result":{"SERVERINFO":{"name":"n"}}}` + "\n" + `{"id":2,"result":{"Tools":[{"name":"a"}]}}` + "\n"))
	if got, err := a.session(); err != nil || got.initialize.ServerInfo.Name != "" || got.list.Tools != nil {
		t.Errorf("%+v, %v", got, err)
	}
}

// TestAnswers_Output_InAnyPieces gives the output of a server in pieces of
// each size.
func TestAnswers_Output_InAnyPieces(t *testing.T) {
	output := `welcome
3
{"id":7,"result":{}}
{"id":"1","result":{"serverInfo":{"name":"text"}}}
{"id":2,"method":"ping"}
{"ID":1,"result":{"serverInfo":{"name":"in capitals"}}}
{"id":2,"result":{"tools":[{"name":"b"},{"name":"a"}]}}
{"id":2,"result":{"tools":[]}}

{"id":1,"result":{"serverInfo":{"name":"n","version":"v"}}}`
	for size := 1; size <= len(output); size++ {
		a := newAnswers()
		for piece := range slices.Chunk([]byte(output), size) {
			if n, err := a.Write(piece); n != len(piece) || err != nil {
				t.Fatalf("Write took %d of %d bytes: %v", n, len(piece), err)
			}
		}
		select {
		case <-a.complete:
			t.Fatalf("pieces of %d: complete before the last line ended", size)
		default:
		}
		got, err := a.session()
		if err != nil || got.initialize.ServerInfo.Name != "n" || got.initialize.ServerInfo.Version != "v" || len(got.list.Tools) != 2 {
			t.Errorf("pieces of %d: %+v, %v", size, got, err)
		}
		<-a.complete
	}
}

func TestAnswers_Session_WithoutBoth(t *testing.T) {
	for output, want := range map[string]string{
		"":                     "none to the request 1",
		`{"id":2,"result":{}}`: "none to the request 1",
		`{"id":1,"result":{}}`: "none to the request 2",
		`{"id":1,"error":{}}` + "\n" + `{"id":2,"result":{}}`: "the answer to the request 1: ",
		`{"id":1,"result":{}}` + "\n" + `{"id":2,"result":3}`: "the answer to the request 2: ",
		// The names of JSON-RPC are in one case.
		`{"ID":1,"result":{}}` + "\n" + `{"id":2,"result":{}}`: "none to the request 1",
		`{"id":1,"Result":{}}` + "\n" + `{"id":2,"result":{}}`: "the answer to the request 1: ",
	} {
		a := newAnswers()
		_, _ = a.Write([]byte(output))
		if got, err := a.session(); err == nil || !strings.HasPrefix(err.Error(), want) || got.list.Tools != nil {
			t.Errorf("%q: %+v, %v, want an error that begins with %q", output, got, err, want)
		}
	}
}
