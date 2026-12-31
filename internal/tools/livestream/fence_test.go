// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

package livestream_test

import (
	"context"
	"net/http"
	"testing"

	"github.com/coder/websocket"

	"github.com/jmrplens/arcane-mcp/v3/internal/tools/livestream"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

// What a container prints cannot close the block it is shown in, so it
// cannot pass for the server's own words.
func TestOutput_CannotCloseItsBlock(t *testing.T) {
	const block = "````\na\n```\nb\n````\n"
	closing := func(ctx context.Context, c *websocket.Conn, message string) {
		send(ctx, c, message)
		_ = c.Close(websocket.StatusNormalClosure, "")
	}
	for name, tt := range map[string]struct {
		deps    func(t *testing.T) *toolutil.Deps
		handler toolutil.Handler
		want    string
	}{
		"exec_command": {
			func(t *testing.T) *toolutil.Deps {
				t.Helper()
				deps, _, _ := execServer(t, running(exitOK, "1a\n```\nb\n", "2a\n```\nb\n"))
				return deps
			},
			livestream.ExecCommandHandler("/c/{env}/{res}"),
			"Program finished with exit code 0.\n\nstdout:\n\n" + block + "\nstderr:\n\n" + block,
		},
		"exec": {
			func(t *testing.T) *toolutil.Deps {
				t.Helper()
				deps, _ := terminal(t, func(ctx context.Context, c *websocket.Conn, n string) {
					closing(ctx, c, begin(n)+"\r\na\r\n```\r\nb\r\n"+end(n)+":0\r\n")
				})
				return deps
			},
			livestream.ExecHandler("/t/{env}/{res}"),
			"Command finished with exit code 0.\n\n" + block,
		},
		"attach": {
			func(t *testing.T) *toolutil.Deps {
				t.Helper()
				deps, _ := attachServer(t, http.StatusOK, openStdin, func(ctx context.Context, c *websocket.Conn, _ *attached) {
					output(ctx, c, "a\r\n```\r\nb\r\n")
					_ = c.Close(websocket.StatusNormalClosure, "")
				})
				return deps
			},
			attachHandler(),
			"Watched the container (stream closed by Arcane).\n\n" + block,
		},
		"logs": {
			func(t *testing.T) *toolutil.Deps {
				t.Helper()
				deps, _ := wsServer(t, func(ctx context.Context, c *websocket.Conn) {
					closing(ctx, c, `{"message":"a\n`+"```"+`\nb"}`)
				})
				return deps
			},
			livestream.LogsHandler("containerId", "/l/{env}/{res}"),
			"1 log line(s) (stream closed by Arcane).\n\n" + block,
		},
	} {
		t.Run(name, func(t *testing.T) {
			args := map[string]any{"containerId": "web", "command": "x"}
			if name == "exec_command" {
				args["command"] = []any{"x"}
			}
			res, err := tt.handler(t.Context(), tt.deps(t), nil, args)
			if err != nil {
				t.Fatal(err)
			}
			if res.Text != tt.want {
				t.Errorf("text = %q, want %q", res.Text, tt.want)
			}
		})
	}
}
