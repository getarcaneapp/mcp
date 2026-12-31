// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

package surfacecall

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/arcane-mcp/v3/internal/config"
)

// errPlanted is what the transports of these tests fail with.
var errPlanted = errors.New("planted failure")

// brokenTransport cannot connect.
type brokenTransport struct{}

func (brokenTransport) Connect(context.Context) (mcp.Connection, error) { return nil, errPlanted }

// stuckTransport connects as Transport does, and its connection fails to
// close, after closing.
type stuckTransport struct{ mcp.Transport }

func (s stuckTransport) Connect(ctx context.Context) (mcp.Connection, error) {
	conn, err := s.Transport.Connect(ctx)
	return stuckConnection{conn}, err
}

type stuckConnection struct{ mcp.Connection }

func (s stuckConnection) Close() error {
	_ = s.Connection.Close()
	return errPlanted
}

// structuredServer serves container.list on the individual surface, and
// answers with content as its structured content.
func structuredServer(content any) *mcp.Server {
	server := mcp.NewServer(&mcp.Implementation{Name: "t", Version: "t"}, nil)
	server.AddTool(&mcp.Tool{Name: "arcane_container_list", InputSchema: map[string]any{"type": "object"}},
		func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return &mcp.CallToolResult{
				Content: []mcp.Content{
					&mcp.TextContent{Text: "one"},
					&mcp.ImageContent{Data: []byte("x"), MIMEType: "image/png"},
					&mcp.TextContent{Text: "two"},
				},
				StructuredContent: content,
			}, nil
		})
	return server
}

// Each side that cannot connect is named, with its cause, and no caller is
// returned.
func TestConnect_BrokenTransport_NamesTheSide(t *testing.T) {
	st, ct := mcp.NewInMemoryTransports()
	tests := []struct {
		name           string
		server, client mcp.Transport
		want           string
	}{
		{"server", brokenTransport{}, ct, "server connect: "},
		{"client", st, brokenTransport{}, "client connect: "},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c, err := connect(t.Context(), config.SurfaceMeta, structuredServer(nil), tt.server, tt.client)
			if c != nil || !errors.Is(err, errPlanted) || !strings.HasPrefix(err.Error(), tt.want) {
				t.Errorf("connect = %v, %v, want an error that starts with %q", c, err, tt.want)
			}
		})
	}
}

// Close reports a session that did not close cleanly.
func TestClose_ConnectionFailsToClose_ReturnsTheError(t *testing.T) {
	st, ct := mcp.NewInMemoryTransports()
	c, err := connect(t.Context(), config.SurfaceMeta, structuredServer(nil), st, stuckTransport{ct})
	if err != nil {
		t.Fatal(err)
	}
	if err = c.Close(); !errors.Is(err, errPlanted) || !strings.HasPrefix(err.Error(), "close client session: ") {
		t.Errorf("Close = %v", err)
	}
}

// The text of a result is that of its text parts, and its data the
// structured object. A result without one has no data, and structured
// content of any other kind is refused rather than dropped.
func TestCall_StructuredContent(t *testing.T) {
	tests := []struct {
		name    string
		content any
		want    any
		wantErr string
	}{
		{"object", map[string]any{"count": 2}, 2.0, ""},
		{"none", nil, nil, ""},
		{"array", []any{1}, nil, "decode structured content: json: cannot unmarshal array into Go value of type map[string]interface {}"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			st, ct := mcp.NewInMemoryTransports()
			c, err := connect(t.Context(), config.SurfaceIndividual, structuredServer(tt.content), st, ct)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = c.Close() }()
			res, err := c.Call(t.Context(), "container.list", nil, false)
			if tt.wantErr != "" {
				if res != nil || err == nil || err.Error() != tt.wantErr {
					t.Errorf("Call = %v, %v, want %q", res, err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if res.Text != "one\ntwo" || res.Data["count"] != tt.want || (res.Data == nil) != (tt.want == nil) {
				t.Errorf("text %q, data %v", res.Text, res.Data)
			}
		})
	}
}
