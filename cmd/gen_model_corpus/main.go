// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

// Command gen_model_corpus publishes the model evaluation corpus
// (internal/testutil/modelcorpus) as a ledger: test/modeleval/corpus.md,
// case by case, and a summary block in the model evaluation page of the
// site, in English and Spanish. It also checks every action the corpus
// names against the catalog this tree builds.
//
// Read the ledger as breadth, never as coverage: it says which actions a
// model is asked to reach, and nothing about how well any model reaches
// them. That is cmd/gen_model_results.
//
//	go run ./cmd/gen_model_corpus          # write
//	go run ./cmd/gen_model_corpus -check   # exit 1 when anything is stale
//
// It is one of the sanctioned readers of the corpus key: what it publishes
// is about the key, and it produces no stimulus.
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/jmrplens/arcane-mcp/v3/internal/tools"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/actioncatalog"
	"github.com/jmrplens/arcane-mcp/v3/internal/treefile"
)

// Where the ledger and the pages are, relative to the repository root.
const (
	ledgerPath = "test/modeleval/corpus.md"
	pageEN     = "site/src/content/docs/testing/model-evaluation.md"
	pageES     = "site/src/content/docs/es/testing/model-evaluation.md"
	blockBegin = "<!-- gen_model_corpus:begin -->"
	blockEnd   = "<!-- gen_model_corpus:end -->"
	ledgerURL  = "https://github.com/jmrplens/arcane-mcp/blob/main/test/modeleval/corpus.md"
	regenerate = "make gen-model-corpus"
)

// osExit is a seam over os.Exit, so a test can observe the exit code main
// passes on without ending the test process.
var osExit = os.Exit

func main() {
	osExit(runMain(os.Args[1:], os.Stdout, os.Stderr))
}

// runMain parses the command line and writes or checks the ledger and the
// pages. It returns 2 for a usage error, 1 when something is stale or could
// not be read or written, and 0 otherwise.
func runMain(args []string, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("gen_model_corpus", flag.ContinueOnError)
	flags.SetOutput(stderr)
	check := flags.Bool("check", false, "report a stale ledger or page block instead of writing")
	root := flags.String("root", ".", "repository root")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if err := run(*root, *check, stdout); err != nil {
		_, _ = fmt.Fprintln(stderr, "gen_model_corpus:", err)
		return 1
	}
	return 0
}

// errStale is returned by a check that found a difference.
var errStale = errors.New("stale")

// readBreadth builds the catalog and checks the corpus against it.
func readBreadth() (*breadth, error) {
	cat, err := tools.BuildCatalog(actioncatalog.Options{})
	if err != nil {
		return nil, err
	}
	return newBreadth(cat)
}

// run checks the corpus against the catalog, and writes or checks the ledger
// and the two page blocks.
func run(root string, check bool, out io.Writer) error {
	b, err := readBreadth()
	if err != nil {
		return err
	}
	files := map[string]func(string) (string, error){
		ledgerPath: func(string) (string, error) { return b.ledger(), nil },
		pageEN: func(old string) (string, error) {
			return replaceBlock(old, b.summary(english))
		},
		pageES: func(old string) (string, error) {
			return replaceBlock(old, b.summary(spanish))
		},
	}
	var stale []string
	for _, rel := range []string{ledgerPath, pageEN, pageES} {
		changed, syncErr := syncFile(root, rel, files[rel], check, out)
		if syncErr != nil {
			return syncErr
		}
		if changed && check {
			stale = append(stale, rel)
		}
	}
	if len(stale) > 0 {
		return fmt.Errorf("%w: %s; run %s", errStale, strings.Join(stale, ", "), regenerate)
	}
	_, _ = fmt.Fprintf(out, "gen_model_corpus: %d cases, %d steps, %d of %d actions, %d of %d domains\n",
		b.cases, b.steps, len(b.actions), b.catalogActions, len(b.domains), b.catalogDomains)
	return nil
}

// syncFile renders the file at rel (under root) from its current content
// and, unless check is set, writes it when it changed. It reports whether
// it changed. Only the ledger may be missing.
func syncFile(root, rel string, render func(string) (string, error), check bool, out io.Writer) (bool, error) {
	old, err := treefile.Read(root, rel)
	if err != nil && (rel != ledgerPath || !errors.Is(err, os.ErrNotExist)) {
		return false, fmt.Errorf("read %s: %w", rel, err)
	}
	updated, err := render(string(old))
	if err != nil {
		return false, fmt.Errorf("%s: %w", rel, err)
	}
	if updated == string(old) {
		return false, nil
	}
	if check {
		return true, nil
	}
	if err = treefile.Write(root, rel, []byte(updated)); err != nil {
		return false, fmt.Errorf("write %s: %w", rel, err)
	}
	_, _ = fmt.Fprintf(out, "gen_model_corpus: wrote %s\n", rel)
	return true, nil
}

// replaceBlock replaces what lies between two markers. Without the first
// marker nothing is left to hold the second.
func replaceBlock(text, body string) (string, error) {
	before, rest, _ := strings.Cut(text, blockBegin)
	_, after, ok := strings.Cut(rest, blockEnd)
	if !ok {
		return "", fmt.Errorf("the markers %s and %s are missing or out of order", blockBegin, blockEnd)
	}
	return before + blockBegin + "\n" + strings.TrimRight(body, "\n") + "\n" + blockEnd + after, nil
}
