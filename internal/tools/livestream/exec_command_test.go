// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

package livestream_test

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/jmrplens/arcane-mcp/v3/internal/arcane"
	"github.com/jmrplens/arcane-mcp/v3/internal/testutil/netfixture"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/livestream"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

const (
	exitOK  = `{"type":"exit","exitCode":0}`
	ackText = `{"type":"ack"}`
)

// execCommand runs a program in container web, with more arguments when
// there are any.
func execCommand(ctx context.Context, deps *toolutil.Deps, more map[string]any) (*toolutil.Result, error) {
	args := map[string]any{"containerId": "web", "command": []any{"prog", "a b"}}
	maps.Copy(args, more)
	return livestream.ExecCommandHandler("/agents/{env}/ws/containers/{res}/exec")(ctx, deps, nil, args)
}

// started is what a call sent before the program's output: the request, how
// many messages of input, the largest of them, and the input.
type started struct {
	request string
	frames  int
	largest int
	stdin   string
}

// execServer is an Arcane that reads the request and the input to its end,
// and then runs serve.
func execServer(t *testing.T, serve func(ctx context.Context, c *websocket.Conn)) (*toolutil.Deps, *seen, <-chan started) {
	t.Helper()
	got := make(chan started, 4)
	deps, last := wsServer(t, func(ctx context.Context, c *websocket.Conn) {
		s, err := readStart(ctx, c)
		if err != nil {
			return
		}
		got <- s
		serve(ctx, c)
	})
	return deps, last, got
}

func readStart(ctx context.Context, c *websocket.Conn) (started, error) {
	_, request, err := c.Read(ctx)
	if err != nil {
		return started{}, err
	}
	s := started{request: strings.TrimSpace(string(request))}
	for {
		typ, data, readErr := c.Read(ctx)
		if readErr != nil {
			return s, readErr
		}
		if typ == websocket.MessageText {
			if string(data) != `{"type":"eof"}` {
				return s, fmt.Errorf("the input ended with %s", data)
			}
			return s, nil
		}
		s.frames++
		s.largest = max(s.largest, len(data))
		s.stdin += string(data)
	}
}

// writes sends an output message: "1" and the text for the standard output,
// "2" and the text for the standard error, "" for one without a stream.
func writes(ctx context.Context, c *websocket.Conn, output ...string) {
	for _, o := range output {
		message := []byte(o)
		if len(message) > 0 {
			message[0] -= '0'
		}
		_ = c.Write(ctx, websocket.MessageBinary, message)
	}
}

// running writes output, then sends the exit message.
func running(exit string, output ...string) func(context.Context, *websocket.Conn) {
	return func(ctx context.Context, c *websocket.Conn) {
		writes(ctx, c, output...)
		send(ctx, c, exit)
		_ = c.Close(websocket.StatusNormalClosure, "")
	}
}

func TestExecCommandSchema_Bounds(t *testing.T) {
	props := toolutil.SchemaProperties(livestream.ExecCommandSchema())
	command, _ := props["command"].(map[string]any)
	if command["type"] != "array" || command["minItems"] != 1 {
		t.Errorf("command = %v, want a list of at least one item", command)
	}
	stdin, _ := props["stdin"].(map[string]any)
	if stdin["maxLength"] != 1048576 {
		t.Errorf("stdin = %v, want at most 1 MiB", stdin)
	}
	for _, name := range []string{"environmentId", "containerId", "user", "seconds"} {
		if _, ok := props[name]; !ok {
			t.Errorf("the schema lacks %s", name)
		}
	}
}

func TestExecCommandHandler_StreamsApart(t *testing.T) {
	deps, last, got := execServer(t, running(`{"type":"exit","exitCode":3}`, "1out\n", "2warn\r\n", "1\x1b[31mred\x1b[0m\n", "2", "", "1\xff\n"))
	res, err := execCommand(t.Context(), deps, map[string]any{"user": "nobody", "stdin": "in"})
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]any{"stdout": "out\nred\n\uFFFD\n", "stderr": "warn\r\n", "completed": true, "exitCode": 3, "truncated": false}
	if !maps.Equal(res.Data, want) {
		t.Errorf("data = %v, want %v", res.Data, want)
	}
	fits(t, livestream.ExecCommandOutputSchema(), res.Data)
	if text := "Program finished with exit code 3.\n\nstdout:\n\n```\nout\nred\n\uFFFD\n```\n\nstderr:\n\n```\nwarn\r\n```\n"; res.Text != text {
		t.Errorf("text = %q, want %q", res.Text, text)
	}
	if path, q := last.get(); path != "/api/agents/0/ws/containers/web/exec" || len(q) != 0 {
		t.Errorf("request = %s %v", path, q)
	}
	if s := <-got; s != (started{request: `{"command":["prog","a b"],"user":"nobody","tty":false}`, frames: 1, largest: 2, stdin: "in"}) {
		t.Errorf("sent = %+v", s)
	}
}

func TestExecCommandHandler_NoOutput(t *testing.T) {
	deps, _, got := execServer(t, running(exitOK))
	res, err := execCommand(t.Context(), deps, nil)
	if err != nil {
		t.Fatal(err)
	}
	if want := map[string]any{"stdout": "", "stderr": "", "completed": true, "exitCode": 0, "truncated": false}; !maps.Equal(res.Data, want) {
		t.Errorf("data = %v, want %v", res.Data, want)
	}
	if res.Text != "Program finished with exit code 0. It wrote nothing.\n" {
		t.Errorf("text = %q", res.Text)
	}
	if s := <-got; s != (started{request: `{"command":["prog","a b"],"tty":false}`}) {
		t.Errorf("sent = %+v, want no input", s)
	}
}

// windowed writes n numbered lines and stops, as Arcane does, while 64 of
// them are not acknowledged.
func windowed(n int) func(context.Context, *websocket.Conn) {
	return func(ctx context.Context, c *websocket.Conn) {
		window := make(chan struct{}, 64)
		go func() {
			for {
				if _, data, err := c.Read(ctx); err != nil || string(data) != ackText {
					return
				}
				<-window
			}
		}()
		for i := range n {
			select {
			case window <- struct{}{}:
			case <-ctx.Done():
				return
			}
			writes(ctx, c, fmt.Sprintf("1%d\n", i))
		}
		send(ctx, c, exitOK)
		<-ctx.Done()
	}
}

func TestExecCommandHandler_AcknowledgesEveryMessage(t *testing.T) {
	deps, _, _ := execServer(t, windowed(200))
	res, err := execCommand(t.Context(), deps, map[string]any{"seconds": 10})
	if err != nil {
		t.Fatal(err)
	}
	out, _ := res.Data["stdout"].(string)
	if lines := strings.Fields(out); len(lines) != 200 || lines[199] != "199" || res.Data["completed"] != true {
		t.Errorf("%d lines, completed %v", len(lines), res.Data["completed"])
	}
}

// The longest input goes in 32 messages, so that Arcane's queue of 64 never
// fills, and Arcane acknowledges each.
func TestExecCommandHandler_LongInput(t *testing.T) {
	input := strings.Repeat("0123456789abcdef", 1<<16)
	deps, _, got := execServer(t, func(ctx context.Context, c *websocket.Conn) {
		send(ctx, c, slices.Repeat([]string{ackText}, 32)...)
		running(exitOK, "1done")(ctx, c)
	})
	res, err := execCommand(t.Context(), deps, map[string]any{"stdin": input})
	if err != nil {
		t.Fatal(err)
	}
	if res.Data["stdout"] != "done" || res.Data["completed"] != true {
		t.Errorf("data = %v", res.Data)
	}
	if s := <-got; s.frames != 32 || s.largest != 32768 || s.stdin != input {
		t.Errorf("sent %d messages of at most %d bytes, %d together", s.frames, s.largest, len(s.stdin))
	}
	if _, err = execCommand(t.Context(), deps, map[string]any{"stdin": input + "x"}); err == nil || err.Error() != "stdin is 1048577 bytes, more than the 1048576 one call sends" {
		t.Errorf("err = %v", err)
	}
}

// Arcane reads a request of 1 MiB and drops the connection for a longer
// one, which is therefore refused before anything is sent.
func TestExecCommandHandler_LongCommand(t *testing.T) {
	const around = len(`{"command":["prog",""],"tty":false}`)
	argument := strings.Repeat("a", 1<<20-around)
	sizes := make(chan int, 1)
	deps, last := wsServer(t, func(ctx context.Context, c *websocket.Conn) {
		c.SetReadLimit(1 << 20)
		_, request, err := c.Read(ctx)
		if err != nil {
			return
		}
		sizes <- len(request)
		running(exitOK)(ctx, c)
	})
	if _, err := execCommand(t.Context(), deps, map[string]any{"command": []any{"prog", argument}}); err != nil {
		t.Fatal(err)
	}
	if n := <-sizes; n != 1<<20 {
		t.Errorf("a request of %d bytes arrived", n)
	}
	last.set(httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/none", http.NoBody))
	_, err := execCommand(t.Context(), deps, map[string]any{"command": []any{"prog", argument + "a"}})
	if err == nil || err.Error() != "command is 1048577 bytes as JSON, more than the 1048576 Arcane reads, so the program was not run: send long data in stdin" {
		t.Errorf("err = %v", err)
	}
	if path, _ := last.get(); path != "/none" {
		t.Errorf("the refused call reached %s", path)
	}
}

func TestExecCommandHandler_OutputLimit(t *testing.T) {
	const note = "The program wrote 7 bytes, of which only the first 5 are here (ARCANE_MCP_MAX_DOWNLOAD_BYTES)."
	tests := []struct {
		name   string
		output []string
		note   string
	}{
		{"at the limit", []string{"1abc", "2de"}, ""},
		{"over it in one message", []string{"1abc", "2defg"}, note},
		{"over it and more", []string{"1abc", "2def", "1g"}, note},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			deps, _, _ := execServer(t, running(`{"type":"exit","exitCode":4}`, tt.output...))
			deps.MaxDownloadBytes = 5
			res, err := execCommand(t.Context(), deps, nil)
			if err != nil {
				t.Fatal(err)
			}
			want := map[string]any{"stdout": "abc", "stderr": "de", "completed": true, "exitCode": 4, "truncated": false}
			head := "Program finished with exit code 4."
			if tt.note != "" {
				want["note"], want["truncated"] = tt.note, true
				head += " " + tt.note
			}
			if !maps.Equal(res.Data, want) {
				t.Errorf("data = %v, want %v", res.Data, want)
			}
			if !strings.HasPrefix(res.Text, head+"\n\nstdout:\n") {
				t.Errorf("text = %q, want it to start with %q", res.Text, head)
			}
		})
	}
}

func TestExecCommandHandler_Timeout(t *testing.T) {
	const late = "Timed out after 1s. The output may be partial, and the program was not stopped: it may still run in the container (container.processes lists it)."
	deps, _, _ := execServer(t, func(ctx context.Context, c *websocket.Conn) {
		writes(ctx, c, "1tick\n")
		waitClose(ctx, c)
	})
	for name, tt := range map[string]struct {
		limit        int64
		stdout, note string
	}{
		"partial":         {0, "tick\n", late},
		"partial and cut": {2, "ti", "The program wrote 5 bytes, of which only the first 2 are here (ARCANE_MCP_MAX_DOWNLOAD_BYTES). " + late},
	} {
		t.Run(name, func(t *testing.T) {
			deps.MaxDownloadBytes = tt.limit
			ctx, n := withNotes()
			res, err := execCommand(ctx, deps, map[string]any{"seconds": 1})
			if err != nil {
				t.Fatal(err)
			}
			if want := map[string]any{"stdout": tt.stdout, "stderr": "", "completed": false, "truncated": tt.limit > 0, "note": tt.note}; !maps.Equal(res.Data, want) {
				t.Errorf("data = %v, want %v", res.Data, want)
			}
			fits(t, livestream.ExecCommandOutputSchema(), res.Data)
			if !strings.HasPrefix(res.Text, "The program did not finish. "+tt.note+"\n\nstdout:\n") {
				t.Errorf("text = %q", res.Text)
			}
			if got := n.messages(); !slices.Equal(got, []string{"program running: 5 byte(s) of output", "command timed out (5 byte(s) of output)"}) {
				t.Errorf("progress = %q", got)
			}
		})
	}
}

func TestExecCommandHandler_Progress(t *testing.T) {
	deps, _, _ := execServer(t, running(exitOK, "1ab", "2c"))
	ctx, n := withNotes()
	if _, err := execCommand(ctx, deps, nil); err != nil {
		t.Fatal(err)
	}
	if got := n.messages(); !slices.Equal(got, []string{"program running: 2 byte(s) of output", "program running: 3 byte(s) of output", "command finished (3 byte(s) of output)"}) {
		t.Errorf("progress = %q", got)
	}
}

// The caller leaves while the program runs.
func TestExecCommandHandler_CallerLeaves(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	deps, _, _ := execServer(t, func(serverCtx context.Context, c *websocket.Conn) {
		cancel()
		waitClose(serverCtx, c)
	})
	res, err := execCommand(ctx, deps, nil)
	if res != nil || !errors.Is(err, context.Canceled) || !strings.Contains(err.Error(), "may still run in the container") {
		t.Errorf("answered %v, %v", res, err)
	}
}

// exiting is a program that wrote to both streams and whose run Arcane
// ended with an error.
func exiting(code int, reason string) func(context.Context, *websocket.Conn) {
	return running(fmt.Sprintf(`{"type":"exit","exitCode":%d,"error":%q}`, code, reason), "1some\n", "2more\n")
}

func TestExecCommandHandler_Ends(t *testing.T) {
	const (
		mayHaveRun = ". The program may have run, in part or whole, and may still run: check its effect before repeating the call"
		wrote      = ". Written before that:\nsome\nmore"
	)
	tests := []struct {
		name  string
		serve func(context.Context, *websocket.Conn)
		want  string
	}{
		{"not found", exiting(127, "OCI runtime exec failed: nope"), "the program did not start (exit code 127): OCI runtime exec failed: nope"},
		{"not executable", exiting(126, "OCI runtime exec failed: /etc"), "the program did not start (exit code 126): OCI runtime exec failed: /etc"},
		{"no container", exiting(1, "failed to create exec: No such container: web"), "the program did not run: failed to create exec: No such container: web"},
		{"no Docker", exiting(1, "failed to connect to Docker: refused"), "the program did not run: failed to connect to Docker: refused"},
		{"not followed", exiting(1, "inspect exec 5: gone"), "the run did not end normally: inspect exec 5: gone" + mayHaveRun + wrote},
		{
			"agent refused", closing(websocket.StatusBadGateway, ""),
			"arcane could not run the program on this environment, so it did not run: its agent could not be reached (environment.test checks it) or refused the call " +
				"(stream closed with status 1014)",
		},
		{
			"no exit message", closing(websocket.StatusNormalClosure, "", `{"type":"exit","exitCode":"none"}`, `not json`, `{"type":"ack","exitCode":5}`),
			"the run did not end normally: arcane closed the connection without the exit code" + mayHaveRun,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			deps, _, _ := execServer(t, tt.serve)
			res, err := execCommand(t.Context(), deps, nil)
			if res != nil || err == nil || err.Error() != tt.want {
				t.Errorf("answered %+v, %q, want %q", res, err, tt.want)
			}
		})
	}
}

func TestExecCommandHandler_Refusals(t *testing.T) {
	noEnv := depsFor(t, "http://127.0.0.1:1")
	noEnv.EnvironmentID = ""
	for name, tt := range map[string]struct {
		deps *toolutil.Deps
		more map[string]any
		want string
	}{
		"bad args":       {noEnv, map[string]any{"command": 5}, "decode params"},
		"no command":     {noEnv, map[string]any{"command": []any{}}, "command must name a program in its first item"},
		"blank program":  {noEnv, map[string]any{"command": []any{"", "x"}}, "command must name a program in its first item"},
		"no environment": {noEnv, nil, "environmentId is required"},
		"unauthorized":   {unauthorized(t), nil, "401"},
		"no Arcane":      {depsFor(t, "http://127.0.0.1:1"), nil, "dial tcp 127.0.0.1:1"},
	} {
		t.Run(name, func(t *testing.T) {
			res, err := execCommand(t.Context(), tt.deps, tt.more)
			if res != nil || err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("answered %+v, %v, want the refusal %q", res, err, tt.want)
			}
		})
	}
}

// The manager refuses the exec route of an older agent before it opens the
// connection, so the program did not run. Another 502 gets no such advice.
func TestExecCommandHandler_AgentWithoutTheRoute(t *testing.T) {
	for message, tooOld := range map[string]bool{
		"This agent is too old to run commands in containers. Update the agent.": true,
		"This agent must be upgraded before you can use it":                      false,
	} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadGateway)
			_, _ = fmt.Fprintf(w, `{"success":false,"error":%q}`, message)
		}))
		t.Cleanup(srv.Close)
		_, err := execCommand(t.Context(), depsFor(t, srv.URL), nil)
		if arcane.StatusOf(err) != http.StatusBadGateway || !strings.Contains(err.Error(), message) {
			t.Fatalf("err = %v, want Arcane's 502", err)
		}
		advice := strings.HasSuffix(err.Error(), message+" The program did not run. Update the agent of this environment to Arcane v3.5.1 or later, or use container.exec, which works with an older agent")
		if advice != tooOld {
			t.Errorf("err = %v, advice %v, want %v", err, advice, tooOld)
		}
	}
}

// Each message of a call that cannot be sent: the request, the input and
// its end. Arcane's own end comes first, then why the sending failed.
func TestExecCommandHandler_NotSent(t *testing.T) {
	for writesLeft := range 3 {
		deps, _ := wsServer(t, func(_ context.Context, c *websocket.Conn) {
			_ = c.Close(websocket.StatusInternalError, "gone")
		})
		deps = throughHalfDeaf(t, strings.TrimSuffix(deps.Client.BaseURL(), "/api"), writesLeft)
		_, err := execCommand(t.Context(), deps, map[string]any{"stdin": "x"})
		if !errors.Is(err, netfixture.ErrPlantedWrite) || !strings.Contains(err.Error(), "gone (sending the command and its input failed too: ") {
			t.Errorf("after %d writes: err = %v", writesLeft, err)
		}
	}
}

// A program that ends without reading its input still ended: its exit code
// is the answer, although the input could not be sent.
func TestExecCommandHandler_InputNotRead(t *testing.T) {
	deps, _ := wsServer(t, func(ctx context.Context, c *websocket.Conn) {
		if _, _, err := c.Read(ctx); err == nil {
			send(ctx, c, `{"type":"exit","exitCode":9}`)
			waitClose(ctx, c)
		}
	})
	deps = throughHalfDeaf(t, strings.TrimSuffix(deps.Client.BaseURL(), "/api"), 1)
	res, err := execCommand(t.Context(), deps, map[string]any{"stdin": "x"})
	if err != nil || res.Data["exitCode"] != 9 {
		t.Errorf("answered %+v, %v", res, err)
	}
}

// A call closes the connection once the program ended, which Arcane waits
// for.
func TestExecCommandHandler_ClosesNormally(t *testing.T) {
	closed := make(chan websocket.StatusCode, 1)
	deps, _, _ := execServer(t, func(ctx context.Context, c *websocket.Conn) {
		send(ctx, c, exitOK)
		_, _, err := c.Read(ctx)
		closed <- websocket.CloseStatus(err)
	})
	if _, err := execCommand(t.Context(), deps, nil); err != nil {
		t.Fatal(err)
	}
	select {
	case code := <-closed:
		if code != websocket.StatusNormalClosure {
			t.Errorf("closed with %v", code)
		}
	case <-time.After(10 * time.Second):
		t.Error("the connection stayed open")
	}
}
