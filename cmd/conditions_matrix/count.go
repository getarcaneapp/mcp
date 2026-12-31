// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

package main

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
)

// source is what a Go file holds for the two tools.
type source struct {
	lines      int
	conditions bool // gobco has something to instrument
	mutants    int  // the mutants gremlins makes of it
}

// readSource parses a file and counts.
func readSource(dir fs.FS, name string) (source, error) {
	text, err := fs.ReadFile(dir, name)
	if err != nil {
		return source{}, fmt.Errorf("read a source file: %w", err)
	}
	file, err := parser.ParseFile(token.NewFileSet(), name, text, parser.SkipObjectResolution)
	if err != nil {
		return source{}, fmt.Errorf("parse a source file: %w", err)
	}
	s := source{lines: bytes.Count(text, []byte("\n"))}
	ast.Inspect(file, func(n ast.Node) bool {
		s.mutants += mutantsOf(n)
		return true
	})
	ast.Inspect(file, func(n ast.Node) bool {
		if decl, ok := n.(*ast.GenDecl); ok && decl.Tok == token.CONST {
			return false // gobco leaves constants alone
		}
		s.conditions = s.conditions || isCondition(n)
		return !s.conditions
	})
	return s, nil
}

// mutantsOf is how many mutants gremlins v0.8.0 makes of a node with the
// mutators scripts/coverage-mutants.sh runs: its default ones and
// INVERT_LOGICAL.
func mutantsOf(n ast.Node) int {
	switch n := n.(type) {
	case *ast.BinaryExpr:
		switch n.Op {
		case token.ADD, token.SUB, token.MUL, token.QUO, token.REM,
			token.EQL, token.NEQ, token.LAND, token.LOR:
			return 1
		case token.LSS, token.LEQ, token.GTR, token.GEQ:
			return 2 // the boundary and the negation
		}
	case *ast.UnaryExpr:
		if n.Op == token.ADD || n.Op == token.SUB {
			return 1
		}
	case *ast.IncDecStmt:
		return 1
	}
	return 0
}

// isCondition reports whether a node gives gobco v1.3.4 a condition.
func isCondition(n ast.Node) bool {
	switch n := n.(type) {
	case *ast.IfStmt:
		return true
	case *ast.ForStmt:
		return n.Cond != nil
	case *ast.CaseClause: // of a switch, on types or not; default has no list
		return len(n.List) > 0
	case *ast.UnaryExpr:
		return n.Op == token.NOT
	case *ast.BinaryExpr:
		return n.Op == token.LAND || n.Op == token.LOR || n.Op.Precedence() == token.EQL.Precedence()
	}
	return false
}
