// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

package livestream

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/coder/websocket"

	"github.com/jmrplens/arcane-mcp/v3/internal/arcane"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

// ExecCommandInput is the input of container.exec_command.
type ExecCommandInput struct {
	EnvironmentID string   `json:"environmentId,omitempty" jsonschema:"Environment ID. Optional: defaults to the configured environment."`
	ContainerID   string   `json:"containerId" jsonschema:"Container ID or name."`
	Command       []string `json:"command" jsonschema:"The program and its arguments, one per item, run without a shell. At most 1 MiB in all."`
	Stdin         string   `json:"stdin,omitempty" jsonschema:"Text for the program's standard input, at most 1 MiB, which is closed after it. Omitted closes it at once."`
	User          string   `json:"user,omitempty" jsonschema:"User the program runs as inside the container (name, uid, name:group or uid:gid), as docker exec --user. Omitted runs as the container's own user."`
	Seconds       int      `json:"seconds,omitempty" jsonschema:"Longest time to wait for the program to end, in seconds. Defaults to 30, capped at 120. A program that takes longer is not stopped."`
}

const (
	// execStdinFrame is the size of one message of standard input, and
	// maxExecStdin bounds the input of one call, in bytes. Arcane queues 64
	// messages of input (types/container.go ContainerExecWindow) and reads
	// no acknowledgement of output while the queue is full. The 32 messages
	// of the longest input and the end after them always fit, so a program
	// that writes before it reads cannot block the call.
	execStdinFrame = 32 << 10
	maxExecStdin   = 1 << 20
	// maxExecRequest is the longest message Arcane reads (api/ws/exec.go
	// SetReadLimit), in bytes. It drops the connection for a longer one, and
	// the request is one message.
	maxExecRequest = 1 << 20

	// execStderr is the first byte of an output message of the standard
	// error. The standard output's is 1 (types/container.go).
	execStderr = 2

	execAck = `{"type":"ack"}`
	execEOF = `{"type":"eof"}`

	// Exit codes of a program that could not be started. A shell uses them
	// too, for a command of its own, so only an error beside one says so.
	exitNotExecutable = 126
	exitNotFound      = 127
)

// ExecCommandSchema is the input schema of container.exec_command:
// ExecCommandInput, with a command of at least one item and a bounded
// stdin.
func ExecCommandSchema() map[string]any {
	s := toolutil.SchemaFor[ExecCommandInput]()
	props := toolutil.SchemaProperties(s)
	command, _ := props["command"].(map[string]any)
	command["type"] = "array"
	command["minItems"] = 1
	stdin, _ := props["stdin"].(map[string]any)
	stdin["maxLength"] = maxExecStdin
	return s
}

// execRequest is the first message of the exec route (types/container.go
// ContainerExecRequest, Arcane v3.5.1). Without a TTY the standard error
// comes apart from the output.
type execRequest struct {
	Command []string `json:"command"`
	User    string   `json:"user,omitempty"`
	TTY     bool     `json:"tty"`
}

// execExit is the last message of the exec route: the exit code, and an
// error when Arcane could not start the program or follow it to its end
// (types/container.go ContainerExecResult).
type execExit struct {
	Type     string `json:"type"`
	ExitCode int    `json:"exitCode"`
	Error    string `json:"error"`
}

// ExecCommandHandler runs one program in a container over Arcane's exec
// route and returns its standard output, its standard error and its exit
// code.
//
// Arcane reads the request, then the standard input as binary messages and
// an eof. It sends the output as binary messages, whose first byte is the
// stream, and stops after 64 that were not acknowledged. The exit message
// ends the run (api/ws/exec.go, Arcane v3.5.1).
func ExecCommandHandler(pathTemplate string) toolutil.Handler {
	return func(ctx context.Context, deps *toolutil.Deps, _ *toolutil.ActionSpec, args map[string]any) (*toolutil.Result, error) {
		in, err := toolutil.DecodeArgs[ExecCommandInput](args)
		if err != nil {
			return nil, err
		}
		request, err := in.request()
		if err != nil {
			return nil, err
		}
		env, err := deps.Environment(in.EnvironmentID)
		if err != nil {
			return nil, err
		}
		window := execWindow(in.Seconds)
		cctx, cancel := context.WithTimeout(ctx, window)
		defer cancel()
		conn, err := deps.Client.DialWebSocket(cctx, expand(pathTemplate, env, in.ContainerID), nil, false)
		if err != nil {
			return nil, execRefused(err)
		}
		defer func() { _ = conn.CloseNow() }()
		return runProgram(ctx, cctx, conn, execSent{request, in.Stdin}, &execRun{limit: maxBytes(deps), window: window})
	}
}

// request is the first message of the call, or why it cannot be made.
func (in ExecCommandInput) request() (string, error) {
	if len(in.Command) == 0 || in.Command[0] == "" {
		return "", errors.New("command must name a program in its first item")
	}
	if len(in.Stdin) > maxExecStdin {
		return "", fmt.Errorf("stdin is %d bytes, more than the %d one call sends", len(in.Stdin), maxExecStdin)
	}
	request := toolutil.JSONText(execRequest{Command: in.Command, User: in.User}, "")
	if len(request) > maxExecRequest {
		return "", fmt.Errorf("command is %d bytes as JSON, more than the %d Arcane reads, so the program was not run: send long data in stdin", len(request), maxExecRequest)
	}
	return request, nil
}

// execSent is what a call sends: the request, then the standard input.
type execSent struct {
	request, stdin string
}

// runProgram runs the program of sent over conn, until cctx's deadline at
// the latest. A failure to send is reported after the read, which may carry
// Arcane's own reason, or the exit code of a program that ended without
// reading its input.
func runProgram(ctx, cctx context.Context, conn *websocket.Conn, sent execSent, run *execRun) (*toolutil.Result, error) {
	sendErr := sent.send(cctx, conn)
	exit, end := run.follow(ctx, cctx, conn)
	switch {
	case exit != nil:
		_ = conn.Close(websocket.StatusNormalClosure, "")
		reportExecEnd(ctx, int(run.written), false, "output")
		return run.ended(exit)
	case ctx.Err() != nil:
		return nil, fmt.Errorf("container exec_command: %w. The program may still run in the container", ctx.Err())
	case errors.Is(cctx.Err(), context.DeadlineExceeded):
		reportExecEnd(ctx, int(run.written), true, "output")
		return run.timedOut(), nil
	}
	return nil, run.broken(end, sendErr)
}

// agentTooOld is what the manager answers, with 502, for an agent without
// the exec route (internal/middleware/environment.go forward, Arcane
// v3.5.1).
const agentTooOld = "too old to run commands in containers"

// execRefused adds what to do to the refusal of an agent without the exec
// route. Any other error is returned as it is.
func execRefused(err error) error {
	ae, ok := errors.AsType[*arcane.APIError](err)
	if !ok || !strings.Contains(ae.Message, agentTooOld) {
		return err
	}
	return fmt.Errorf("%w The program did not run. Update the agent of this environment to Arcane v3.5.1 or later, or use container.exec, which works with an older agent", err)
}

// send sends the request, the standard input and its end.
func (s execSent) send(ctx context.Context, conn *websocket.Conn) error {
	err := conn.Write(ctx, websocket.MessageText, []byte(s.request))
	for stdin := []byte(s.stdin); err == nil && len(stdin) > 0; {
		n := min(len(stdin), execStdinFrame)
		err = conn.Write(ctx, websocket.MessageBinary, stdin[:n])
		stdin = stdin[n:]
	}
	if err == nil {
		err = conn.Write(ctx, websocket.MessageText, []byte(execEOF))
	}
	if err != nil {
		return fmt.Errorf("write to Arcane: %w", err)
	}
	return nil
}

// execRun is one run of a program: the first limit bytes of its two output
// streams together, how many it wrote, and how long the call waits.
type execRun struct {
	limit          int64
	window         time.Duration
	written        int64
	stdout, stderr strings.Builder
}

// follow reads the output, acknowledging each message, until the exit
// message or the end of the connection, whose error is nil after a normal
// close. Output over the limit is dropped but still read: a program whose
// output nobody reads would not end, and its exit code would be lost.
func (r *execRun) follow(ctx, cctx context.Context, conn *websocket.Conn) (*execExit, error) {
	rep := toolutil.ProgressFrom(ctx)
	for {
		typ, data, err := conn.Read(cctx)
		if err != nil {
			return nil, toolutil.StreamEnd(err)
		}
		if typ == websocket.MessageBinary {
			r.add(data)
			// The next read reports a connection that takes no more.
			_ = conn.Write(cctx, websocket.MessageText, []byte(execAck))
			rep.Update(ctx, float64(r.written), 0, fmt.Sprintf("program running: %d byte(s) of output", r.written))
			continue
		}
		// The other text messages acknowledge the input.
		var exit execExit
		if json.Unmarshal(data, &exit) == nil && exit.Type == "exit" {
			return &exit, nil
		}
	}
}

// add keeps the output of one message, as far as the limit goes.
func (r *execRun) add(message []byte) {
	if len(message) == 0 {
		return
	}
	stream, data := &r.stdout, message[1:]
	if message[0] == execStderr {
		stream = &r.stderr
	}
	room := max(r.limit-r.written, 0)
	size := int64(len(data))
	r.written += size
	stream.Write(data[:min(room, size)])
}

// ended is the answer to a call whose run ended with exit.
func (r *execRun) ended(exit *execExit) (*toolutil.Result, error) {
	if exit.Error != "" {
		return nil, r.failed(exit)
	}
	res := r.result(fmt.Sprintf("Program finished with exit code %d.", exit.ExitCode), "")
	res.Data["completed"] = true
	res.Data["exitCode"] = exit.ExitCode
	return res, nil
}

// timedOut is the answer to a call whose window closed first. Without a TTY
// Arcane only drops its connection to the program, which goes on
// (container/service.go TerminalSession.Close, seen live on v3.5.1).
func (r *execRun) timedOut() *toolutil.Result {
	return r.result("The program did not finish.",
		fmt.Sprintf("Timed out after %s. The output may be partial, and the program was not stopped: it may still run in the container (container.processes lists it).", r.window))
}

// result is the output so far, under header and with note when there is
// one.
func (r *execRun) result(header, note string) *toolutil.Result {
	if r.written > r.limit {
		note = strings.TrimSpace(fmt.Sprintf("The program wrote %d bytes, of which only the first %d are here (ARCANE_MCP_MAX_DOWNLOAD_BYTES). %s", r.written, r.limit, note))
	}
	stdout, stderr := execText(&r.stdout), execText(&r.stderr)
	data := map[string]any{"stdout": stdout, "stderr": stderr, "completed": false, "truncated": r.written > r.limit}
	text := header
	if note != "" {
		data["note"] = note
		text += " " + note
	}
	if r.written == 0 {
		text += " It wrote nothing."
	}
	return &toolutil.Result{Data: data, Text: text + "\n" + execBlock("stdout", stdout) + execBlock("stderr", stderr)}
}

// execText is what a program wrote to one stream: valid UTF-8 without
// terminal escapes.
func execText(b *strings.Builder) string {
	return StripANSI(strings.ToValidUTF8(b.String(), "\uFFFD"))
}

// execBlock is one stream of the answer's text, or nothing for an empty
// one.
func execBlock(name, s string) string {
	if s == "" {
		return ""
	}
	return "\n" + name + ":\n\n" + toolutil.Fenced("", s)
}

// failed describes a run that Arcane could not start or follow to its end.
// An error beside 126 or 127 is the container runtime's, for a program it
// could not start (container/service.go TerminalSession.Wait), and the two
// prefixes are of what StartExec does before that.
func (r *execRun) failed(exit *execExit) error {
	switch {
	case exit.ExitCode == exitNotExecutable, exit.ExitCode == exitNotFound:
		return fmt.Errorf("the program did not start (exit code %d): %s", exit.ExitCode, exit.Error)
	case strings.HasPrefix(exit.Error, "failed to connect to Docker: "), strings.HasPrefix(exit.Error, "failed to create exec: "):
		return fmt.Errorf("the program did not run: %s", exit.Error)
	}
	return r.unknownEnd(errors.New(exit.Error))
}

// broken describes a connection that ended without the exit message: end
// is how, nil for a normal close, and sendErr why the request or the input
// could not be sent, nil when it was.
func (r *execRun) broken(end, sendErr error) error {
	if agentClosed(end) {
		return fmt.Errorf("arcane could not run the program on this environment, so it did not run: "+
			"its agent could not be reached (environment.test checks it) or refused the call (%w)", end)
	}
	if end == nil {
		end = errors.New("arcane closed the connection without the exit code")
	}
	if sendErr != nil {
		end = fmt.Errorf("%w (sending the command and its input failed too: %w)", end, sendErr)
	}
	return r.unknownEnd(end)
}

// unknownEnd is the error of a run whose end Arcane did not tell.
func (r *execRun) unknownEnd(err error) error {
	return fmt.Errorf("the run did not end normally: %w. The program may have run, in part or whole, and may still run: check its effect before repeating the call%s",
		err, receivedNote("Written before that", execText(&r.stdout)+execText(&r.stderr)))
}
