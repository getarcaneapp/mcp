// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

package served

import (
	"context"
	"errors"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// deadTransport is a transport that cannot be opened.
type deadTransport struct{ err error }

func (d deadTransport) Connect(context.Context) (mcp.Connection, error) { return nil, d.err }

// oneOfEach is a server with one tool, resource, template and prompt, that
// refuses the listing method named, "" for none.
func oneOfEach(refused string) *mcp.Server {
	s := mcp.NewServer(&mcp.Implementation{Name: "fake", Version: "1"}, nil)
	s.AddTool(&mcp.Tool{Name: "tool", InputSchema: map[string]any{"type": "object"}}, nil)
	s.AddResource(&mcp.Resource{Name: "resource", URI: "x://resource"}, nil)
	s.AddResourceTemplate(&mcp.ResourceTemplate{Name: "template", URITemplate: "x://{id}"}, nil)
	s.AddPrompt(&mcp.Prompt{Name: "prompt"}, nil)
	s.AddReceivingMiddleware(func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			if method == refused {
				return nil, errors.New("not today")
			}
			return next(ctx, method, req)
		}
	})
	return s
}

// items is how many tools, resources, templates and prompts a listing holds.
func items(l Listing) [4]int {
	return [4]int{len(l.Tools), len(l.Resources), len(l.Templates), len(l.Prompts)}
}

// A listing holds what the server serves of each kind.
func TestListOver_OneOfEach(t *testing.T) {
	st, ct := mcp.NewInMemoryTransports()
	l, err := listOver(t.Context(), oneOfEach(""), st, ct)
	if err != nil || items(l) != [4]int{1, 1, 1, 1} {
		t.Errorf("listing %+v, %v, want one of each", l, err)
	}
}

// A listing the server refuses is an error that names its method, never a
// shorter listing.
func TestListOver_RefusedListing_NamesTheMethod(t *testing.T) {
	for refused, want := range map[string]string{
		"tools/list":               `tools/list: calling "tools/list": not today`,
		"resources/list":           `resources/list: calling "resources/list": not today`,
		"resources/templates/list": `resources/templates/list: calling "resources/templates/list": not today`,
		"prompts/list":             `prompts/list: calling "prompts/list": not today`,
	} {
		t.Run(refused, func(t *testing.T) {
			st, ct := mcp.NewInMemoryTransports()
			l, err := listOver(t.Context(), oneOfEach(refused), st, ct)
			if err == nil || err.Error() != want {
				t.Errorf("err = %v, want %s", err, want)
			}
			if items(l) != [4]int{} {
				t.Errorf("a partial listing came with the error: %+v", l)
			}
		})
	}
}

// A transport that cannot be opened is told by the side that failed.
func TestListOver_NoConnection(t *testing.T) {
	boom := errors.New("no wire")
	st, ct := mcp.NewInMemoryTransports()
	if _, err := listOver(t.Context(), oneOfEach(""), deadTransport{boom}, ct); !errors.Is(err, boom) || err.Error() != "connect: no wire" {
		t.Errorf("the server's end: %v", err)
	}
	if _, err := listOver(t.Context(), oneOfEach(""), st, deadTransport{boom}); !errors.Is(err, boom) || err.Error() != "client: no wire" {
		t.Errorf("the client's end: %v", err)
	}
}
