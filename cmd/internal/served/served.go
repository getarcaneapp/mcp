// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

// Package served lists what an arcane-mcp server serves on a tool surface,
// the way a client sees it, and estimates what its tools cost in a model's
// context. The generators and audits under cmd/ share it, so the llms
// references, the documentation site's figures, the token audit and the e2e
// capability gate count the same things.
package served

import (
	"context"
	"fmt"
	"iter"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/arcane-mcp/v3/internal/tools/actioncatalog"
	"github.com/jmrplens/arcane-mcp/v3/internal/wiring"
)

// Listing is what a server lists on one surface.
type Listing struct {
	Tools     []*mcp.Tool
	Resources []*mcp.Resource
	Templates []*mcp.ResourceTemplate
	Prompts   []*mcp.Prompt
}

// List lists the tools, resources, resource templates and prompts of a
// server on surface over cat, through an in-memory client.
func List(ctx context.Context, cat *actioncatalog.Catalog, surface string) (Listing, error) {
	server, err := wiring.NewServer(cat, nil, wiring.Options{Surface: surface})
	if err != nil {
		return Listing{}, fmt.Errorf("%s: server: %w", surface, err)
	}
	st, ct := mcp.NewInMemoryTransports()
	l, err := listOver(ctx, server, st, ct)
	if err != nil {
		return Listing{}, fmt.Errorf("%s: %w", surface, err)
	}
	return l, nil
}

// listOver connects server and a client over the two ends of a transport,
// and lists what the client sees.
func listOver(ctx context.Context, server *mcp.Server, serverEnd, clientEnd mcp.Transport) (Listing, error) {
	ss, err := server.Connect(ctx, serverEnd, nil)
	if err != nil {
		return Listing{}, fmt.Errorf("connect: %w", err)
	}
	defer func() { _ = ss.Close() }()
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "served", Version: "1"}, nil).Connect(ctx, clientEnd, nil)
	if err != nil {
		return Listing{}, fmt.Errorf("client: %w", err)
	}
	defer func() { _ = cs.Close() }()
	var l Listing
	if l.Tools, err = collect("tools/list", cs.Tools(ctx, nil)); err != nil {
		return Listing{}, err
	}
	if l.Resources, err = collect("resources/list", cs.Resources(ctx, nil)); err != nil {
		return Listing{}, err
	}
	if l.Templates, err = collect("resources/templates/list", cs.ResourceTemplates(ctx, nil)); err != nil {
		return Listing{}, err
	}
	if l.Prompts, err = collect("prompts/list", cs.Prompts(ctx, nil)); err != nil {
		return Listing{}, err
	}
	return l, nil
}

// collect is every item of the listing that method answers, or its error.
func collect[T any](method string, items iter.Seq2[T, error]) ([]T, error) {
	var out []T
	for item, err := range items {
		if err != nil {
			return nil, fmt.Errorf("%s: %w", method, err)
		}
		out = append(out, item)
	}
	return out, nil
}
