// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

// Command fetch_spec downloads the OpenAPI document of a running Arcane and
// vendors it as api/arcane.openapi.json, normalised so diffs show only real
// contract changes: keys sorted, servers rewritten to "/api". It also records
// the server's version in api/ARCANE_VERSION.
//
//	ARCANE_URL=http://localhost:3552 go run ./cmd/fetch_spec
//
// After fetching, run `go run ./cmd/gen_actions`: it fails on any new
// operation that api/actions.yaml does not name yet.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/jmrplens/arcane-mcp/v3/cmd/internal/genfile"
	"github.com/jmrplens/arcane-mcp/v3/internal/treefile"
)

// specFile is the vendored document, in the directory of -out.
const specFile = "arcane.openapi.json"

// osExit is a seam over os.Exit, so a test can observe the exit code main
// passes on without ending the test process.
var osExit = os.Exit

func main() {
	osExit(runMain(context.Background(), os.Args[1:], os.Stdout, os.Stderr))
}

// runMain parses the command line and vendors the document. It returns 2 for
// a usage error, 1 when the document was not vendored, and 0 otherwise.
func runMain(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("fetch_spec", flag.ContinueOnError)
	flags.SetOutput(stderr)
	base := flags.String("url", os.Getenv("ARCANE_URL"), "Arcane server URL")
	out := flags.String("out", "api", "directory to write into")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if err := run(ctx, stdout, *base, *out); err != nil {
		_, _ = fmt.Fprintln(stderr, "fetch_spec:", err)
		return 1
	}
	return 0
}

func run(ctx context.Context, w io.Writer, base, out string) error {
	if base == "" {
		return errors.New("set ARCANE_URL or -url")
	}
	base = strings.TrimSuffix(strings.TrimRight(base, "/"), "/api")
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	raw, err := get(ctx, base+"/api/openapi.json")
	if err != nil {
		return err
	}
	norm, err := normalize(raw)
	if err != nil {
		return err
	}
	if err = treefile.Write(out, specFile, norm); err != nil {
		return fmt.Errorf("write spec: %w", err)
	}

	vraw, err := get(ctx, base+"/api/version")
	if err != nil {
		return err
	}
	var v struct {
		Data struct {
			CurrentVersion string `json:"currentVersion"`
		} `json:"data"`
		CurrentVersion string `json:"currentVersion"`
	}
	if err = json.Unmarshal(vraw, &v); err != nil {
		return fmt.Errorf("decode version: %w", err)
	}
	version := v.Data.CurrentVersion
	if version == "" {
		version = v.CurrentVersion
	}
	if version == "" {
		return fmt.Errorf("version not found in %s", string(vraw))
	}
	if err = treefile.Write(out, "ARCANE_VERSION", []byte(version+"\n")); err != nil {
		return fmt.Errorf("write version: %w", err)
	}
	_, _ = fmt.Fprintf(w, "vendored Arcane %s spec (%d bytes)\n", version, len(norm))
	return nil
}

// normalize is the document raw as it is vendored: keys sorted, one space of
// indentation, servers rewritten, no newline at the end.
func normalize(raw []byte) ([]byte, error) {
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, fmt.Errorf("decode spec: %w", err)
	}
	if doc == nil {
		return nil, errors.New("decode spec: the document is null")
	}
	doc["servers"] = []any{map[string]any{"url": "/api"}}
	norm, err := genfile.JSON(specFile, doc, " ")
	return bytes.TrimSuffix(norm, []byte("\n")), err
}

func get(ctx context.Context, url string) ([]byte, error) {
	// The URL is the operator's own Arcane server, given on the command line.
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, http.NoBody)
	if err != nil {
		return nil, fmt.Errorf("build request: %w", err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("GET %s: %w", url, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GET %s: %s", url, resp.Status)
	}
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", url, err)
	}
	return raw, nil
}
