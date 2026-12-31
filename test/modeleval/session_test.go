// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

package modeleval

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/arcane-mcp/v3/internal/testutil/modelcorpus/modelrecord"
	"github.com/jmrplens/arcane-mcp/v3/test/modeleval/provider"
)

// deadTransport is a transport that cannot be opened.
type deadTransport struct{ err error }

func (d deadTransport) Connect(context.Context) (mcp.Connection, error) { return nil, d.err }

// containerTool is the tool of the container domain on the meta surface.
const containerTool = "arcane_container"

// listing is a server whose tools/list answers answer, whatever it serves.
func listing(answer func() (*mcp.ListToolsResult, error)) *mcp.Server {
	s := mcp.NewServer(&mcp.Implementation{Name: "fake", Version: "1"}, &mcp.ServerOptions{Capabilities: &mcp.ServerCapabilities{Tools: &mcp.ToolCapabilities{}}})
	s.AddReceivingMiddleware(func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			if method == "tools/list" {
				return answer()
			}
			return next(ctx, method, req)
		}
	})
	return s
}

// A session that cannot read every tool the server lists does not open: a
// model shown a part of them would be measured on that part.
func TestConnect_Failures_NameTheStep(t *testing.T) {
	boom := errors.New("no wire")
	st, ct := mcp.NewInMemoryTransports()
	for _, tt := range []struct {
		name       string
		server     *mcp.Server
		dead       string
		wantPrefix string
	}{
		{"the server's end", listing(nil), "server", "modeleval: server connect: no wire"},
		{"the client's end", listing(nil), "client", "modeleval: client connect: no wire"},
		{"the list", listing(func() (*mcp.ListToolsResult, error) { return nil, errors.New("not today") }), "", `modeleval: list tools: calling "tools/list": not today`},
		{"a tool without a name", listing(func() (*mcp.ListToolsResult, error) {
			return &mcp.ListToolsResult{Tools: []*mcp.Tool{{Name: " ", InputSchema: map[string]any{"type": "object"}}}}, nil
		}), "", "a tool with no name"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			serverEnd, clientEnd := mcp.Transport(st), mcp.Transport(ct)
			switch tt.dead {
			case "server":
				serverEnd = deadTransport{boom}
			case "client":
				clientEnd = deadTransport{boom}
			default:
				serverEnd, clientEnd = mcp.NewInMemoryTransports()
			}
			s, err := connect(t.Context(), tt.server, "meta", testCatalog(t), serverEnd, clientEnd)
			if err == nil || !strings.HasPrefix(err.Error(), tt.wantPrefix) || s != nil {
				t.Errorf("connect = %v, %v, want %q", s, err, tt.wantPrefix)
			}
		})
	}
}

// A tool whose schema is no JSON is refused with its name.
func TestSession_Add_SchemaThatIsNoJSON(t *testing.T) {
	s := &session{served: map[string]bool{}}
	err := s.add(&mcp.Tool{Name: "odd", InputSchema: func() {}})
	if err == nil || !strings.HasPrefix(err.Error(), "modeleval: encode the schema of odd: ") || len(s.tools) != 0 || s.served["odd"] {
		t.Errorf("add = %v, session %+v", err, s)
	}
}

// answering is a session with a server that serves the container tool and
// answers it with res.
func answering(t *testing.T, res *mcp.CallToolResult) *session {
	t.Helper()
	server := mcp.NewServer(&mcp.Implementation{Name: "fake", Version: "1"}, nil)
	server.AddTool(&mcp.Tool{Name: containerTool, InputSchema: map[string]any{"type": "object"}}, func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		return res, nil
	})
	st, ct := mcp.NewInMemoryTransports()
	s, err := connect(t.Context(), server, "meta", testCatalog(t), st, ct)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.close)
	return s
}

// What a model reads of an answer: its texts, a line for each attached
// resource, and a sentence when there is neither. The record keeps the result
// up to its limit.
func TestSession_Dispatch_WhatTheModelReads(t *testing.T) {
	// {"x":"..."} is 8 bytes around its text.
	atLimit := map[string]any{"x": strings.Repeat("a", modelrecord.MaxResult-8)}
	over := map[string]any{"x": strings.Repeat("a", modelrecord.MaxResult-7)}
	for _, tt := range []struct {
		name     string
		res      *mcp.CallToolResult
		wantText string
		wantLine string
		wantLen  int
	}{
		{"nothing", &mcp.CallToolResult{}, "The server answered with no text.", "", 0},
		{"blanks", &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: " \n"}}}, "The server answered with no text.", " \n", 0},
		{"a text, an image and a guide", &mcp.CallToolResult{Content: []mcp.Content{
			&mcp.TextContent{Text: "Read this."},
			&mcp.ImageContent{Data: []byte("x"), MIMEType: "image/png"},
			&mcp.EmbeddedResource{Resource: &mcp.ResourceContents{URI: "arcane://guides/a", MIMEType: "text/markdown", Text: "# A"}},
		}}, "Read this.\n[embedded resource arcane://guides/a, text/markdown]", "Read this.\n[embedded resource arcane://guides/a, text/markdown]", 0},
		{"a result at the limit", &mcp.CallToolResult{StructuredContent: atLimit, Content: []mcp.Content{&mcp.TextContent{Text: "x"}}}, "x", "x", modelrecord.MaxResult},
		{"a result over the limit", &mcp.CallToolResult{StructuredContent: over, Content: []mcp.Content{&mcp.TextContent{Text: "x"}}}, "x", "x", 0},
	} {
		t.Run(tt.name, func(t *testing.T) {
			line, res := answering(t, tt.res).dispatch(t.Context(), 3, provider.ToolCall{ID: "c", Name: containerTool, Arguments: raw(t, map[string]any{"action": "list"})})
			if line.Outcome != modelrecord.OutcomeOK || line.Turn != 3 || res.IsError || res.CallID != "c" {
				t.Errorf("line %+v, result %+v", line, res)
			}
			if res.Content != tt.wantText || line.Text != tt.wantLine || len(line.Result) != tt.wantLen {
				t.Errorf("the model reads %q, the record %q and %d bytes; want %q, %q and %d", res.Content, line.Text, len(line.Result), tt.wantText, tt.wantLine, tt.wantLen)
			}
		})
	}
}

// A resource without contents, which no answer off the wire has, is no text.
func TestResultText_ResourceWithoutContents(t *testing.T) {
	if got := resultText(&mcp.CallToolResult{Content: []mcp.Content{&mcp.EmbeddedResource{}, &mcp.TextContent{Text: "x"}}}); got != "x" {
		t.Errorf("resultText = %q", got)
	}
}

// A call of a tool the server has that is never answered (the attempt's time
// ran out) did not fail because the model named no tool.
func TestSession_Dispatch_NeverAnswered_IsNoUnknownTool(t *testing.T) {
	s := answering(t, &mcp.CallToolResult{})
	ended, cancel := context.WithCancel(t.Context())
	cancel()
	line, res := s.dispatch(ended, 1, provider.ToolCall{ID: "a", Name: containerTool, Arguments: json.RawMessage(`{"action":"list"}`)})
	if line.Outcome != modelrecord.OutcomeUpstreamError || line.Action != "container.list" || !res.IsError || !strings.Contains(res.Content, context.Canceled.Error()) || line.Text != res.Content {
		t.Errorf("line %+v, result %+v", line, res)
	}
}
