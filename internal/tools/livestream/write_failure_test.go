// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

package livestream_test

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/coder/websocket"

	"github.com/jmrplens/arcane-mcp/v3/internal/arcane"
	"github.com/jmrplens/arcane-mcp/v3/internal/testutil/netfixture"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/livestream"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

// halfDeaf is a transport whose WebSocket connections take the given number
// of writes (one per frame) and fail every later one, while what the server
// sends still arrives.
type halfDeaf struct{ writes int }

func (h halfDeaf) RoundTrip(r *http.Request) (*http.Response, error) {
	resp, err := http.DefaultTransport.RoundTrip(r)
	if err != nil {
		return nil, err
	}
	if conn, ok := resp.Body.(io.ReadWriteCloser); ok && resp.StatusCode == http.StatusSwitchingProtocols {
		resp.Body = &halfDeafConn{ReadWriteCloser: conn, left: h.writes}
	}
	return resp, nil
}

type halfDeafConn struct {
	io.ReadWriteCloser
	left int
}

func (c *halfDeafConn) Write(p []byte) (int, error) {
	if c.left == 0 {
		return 0, netfixture.ErrPlantedWrite
	}
	c.left--
	n, err := c.ReadWriteCloser.Write(p)
	return n, err
}

// throughHalfDeaf gives deps a client of the same Arcane whose WebSockets
// take only so many writes.
func throughHalfDeaf(t *testing.T, base string, writes int) *toolutil.Deps {
	t.Helper()
	c, err := arcane.New(arcane.Options{BaseURL: base, APIKey: "k", HTTPClient: &http.Client{Transport: halfDeaf{writes}}})
	if err != nil {
		t.Fatal(err)
	}
	return &toolutil.Deps{Client: c, EnvironmentID: "0"}
}

// TestAttachHandler_InputNotSent_NormalEnd: the session ends normally but
// the input never left, so the call fails rather than say it was sent.
func TestAttachHandler_InputNotSent_NormalEnd(t *testing.T) {
	deps, _ := attachServer(t, http.StatusOK, openStdin, func(ctx context.Context, c *websocket.Conn, _ *attached) {
		output(ctx, c, "bye\n")
		_ = c.Close(websocket.StatusNormalClosure, "")
	})
	deps = throughHalfDeaf(t, strings.TrimSuffix(deps.Client.BaseURL(), "/api"), 0)
	res, err := attachHandler()(t.Context(), deps, nil, map[string]any{"containerId": "c", "input": "stop\n"})
	if res != nil || !errors.Is(err, netfixture.ErrPlantedWrite) || !strings.HasPrefix(err.Error(), "send input to the container: ") {
		t.Fatalf("res = %v, err = %v", res, err)
	}
}

// TestExecHandler_CommandNotSent: the shell started, and the command could
// not be written to it.
func TestExecHandler_CommandNotSent(t *testing.T) {
	deps, _ := terminal(t, func(ctx context.Context, c *websocket.Conn, n string) {
		send(ctx, c, begin(n)+"\n")
		waitClose(ctx, c)
	})
	deps = throughHalfDeaf(t, strings.TrimSuffix(deps.Client.BaseURL(), "/api"), 1)
	res, err := livestream.ExecHandler("/t/{env}/{res}")(t.Context(), deps, nil, map[string]any{"containerId": "c", "command": "ls"})
	if res != nil || !errors.Is(err, netfixture.ErrPlantedWrite) || !strings.HasPrefix(err.Error(), "send command: ") {
		t.Fatalf("res = %v, err = %v", res, err)
	}
}
