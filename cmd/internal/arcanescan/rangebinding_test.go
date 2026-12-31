// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

package arcanescan

import (
	"go/ast"
	"go/parser"
	"go/token"
	"testing"
)

// rangeIn parses a function whose only top-level statement is a range
// over xs with value p and body body, and returns the range and the
// identifier p in the body's call use(p), where rangeBinding is asked.
func rangeIn(t *testing.T, body string) (*ast.RangeStmt, *ast.Ident) {
	t.Helper()
	src := "package x\n\nfunc f() {\n\tfor _, p := range xs {\n" + body + "\n\t}\n}\n"
	f, err := parser.ParseFile(token.NewFileSet(), "x.go", src, 0)
	if err != nil {
		t.Fatalf("%v\n%s", err, src)
	}
	var rs *ast.RangeStmt
	var at *ast.Ident
	ast.Inspect(f, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.RangeStmt:
			if rs == nil {
				rs = x
			}
		case *ast.CallExpr:
			if fn, isIdent := x.Fun.(*ast.Ident); isIdent && fn.Name == "use" {
				at, _ = x.Args[0].(*ast.Ident)
			}
		}
		return true
	})
	if rs == nil || at == nil {
		t.Fatalf("no use(p) in %s", body)
	}
	return rs, at
}

// What hides the range variable p at use(p), and what may change it:
// Go's scopes, read by position.
func TestRangeBinding_GoScopes(t *testing.T) {
	cases := map[string]struct {
		body          string
		shadow, write bool
	}{
		"nothing":                         {`use(p)`, false, false},
		"a := before":                     {`p := "x"; use(p)`, true, false},
		"a := after":                      {`use(p); p := "x"; _ = p`, false, false},
		"a := of another name":            {`q := "x"; _ = q; use(p)`, false, false},
		"a var before":                    {`var p = "x"; use(p)`, true, false},
		"a := in an if block":             {`if true { p := "x"; _ = p }; use(p)`, false, false},
		"a := in an if holding the call":  {`if p := "x"; true { use(p) }`, true, false},
		"a := in a for":                   {`for i := 0; i < 1; i++ { p := 1; _ = p }; use(p)`, false, false},
		"a := in a case":                  {`switch { case true: p := 1; _ = p }; use(p)`, false, false},
		"a := in another case":            {`switch { case true: p := 1; _ = p; case false: use(p) }`, false, false},
		"a := in the case of the call":    {`switch { case true: p := 1; use(p) }`, true, false},
		"another select clause":           {`select { case p := <-ch: _ = p; default: use(p) }`, false, false},
		"the select clause of the call":   {`select { case p := <-ch: use(p) }`, true, false},
		"a type switch":                   {`switch p := any(p).(type) { case string: _ = p }; use(p)`, false, false},
		"a select variable":               {`select { case p := <-ch: _ = p }; use(p)`, false, false},
		"an inner range":                  {`for _, p := range ys { _ = p }; use(p)`, false, false},
		"an inner range holding the call": {`for p := range ys { use(p) }`, true, false},
		"an inner range of another name":  {`for _, q := range ys { _ = q; use(p) }`, false, false},
		"an inner range that assigns it":  {`for p = range ys { }; use(p)`, false, true},
		"a literal's named result":        {`f := func() (p string) { return }; _ = f; use(p)`, false, false},
		"a literal holding the call":      {`func() { use(p) }()`, false, false},
		"a literal's parameter":           {`func(p string) { use(p) }("x")`, true, false},
		"an assignment":                   {`p = "y"; use(p)`, false, true},
		"an assignment in a literal":      {`f := func() { p = "y" }; f(); use(p)`, false, true},
		"an increment":                    {`p++; use(p)`, false, true},
		"an increment of another name":    {`i := 0; i++; use(p)`, false, false},
		"its address":                     {`ptr := &p; _ = ptr; use(p)`, false, true},
		"another address":                 {`q := 1; ptr := &q; _ = ptr; use(p)`, false, false},
		"another unary":                   {`_ = -p; use(p)`, false, false},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			rs, at := rangeIn(t, tc.body)
			shadow, write := rangeBinding(rs.Body, "p", at.Pos())
			if shadow != tc.shadow || write != tc.write {
				t.Errorf("shadow=%v write=%v, want shadow=%v write=%v", shadow, write, tc.shadow, tc.write)
			}
		})
	}
}

// A declaration hides the range's variable from the end of its statement
// on, where Go starts the new variable's scope: not one character before.
func TestRangeBinding_FromTheEndOfTheDeclaration(t *testing.T) {
	rs, _ := rangeIn(t, `p := "x"; use(p)`)
	end := rs.Body.List[0].End()
	for at, want := range map[token.Pos]bool{end - 1: false, end: true} {
		if shadow, _ := rangeBinding(rs.Body, "p", at); shadow != want {
			t.Errorf("%d from the end: shadow = %v, want %v", at-end, shadow, want)
		}
	}
}

// A node holds its first character and its last, and nothing around them.
func TestHolds_FirstToLastCharacter(t *testing.T) {
	rs, _ := rangeIn(t, `use(p)`)
	for pos, want := range map[token.Pos]bool{
		rs.Pos() - 1: false,
		rs.Pos():     true,
		rs.End() - 1: true,
		rs.End():     false,
	} {
		if got := holds(rs, pos); got != want {
			t.Errorf("a range from %d to %d holds %d: %v, want %v", rs.Pos(), rs.End(), pos, got, want)
		}
	}
}

// A name is declared from its declaration on, itself included, to the end
// of the block that holds it.
func TestDeclaredIn_FromTheDeclarationToTheEndOfItsBlock(t *testing.T) {
	rs, _ := rangeIn(t, `use(p); q := 1; _ = q`)
	q := rs.Body.List[1]
	for pos, want := range map[token.Pos]bool{
		q.Pos() - 1:       false,
		q.Pos():           true,
		rs.Body.End() - 1: true,
		rs.Body.End():     false,
	} {
		if got := declaredIn(rs, "q", pos); got != want {
			t.Errorf("q, declared at %d in a block that ends at %d, read at %d: %v, want %v", q.Pos(), rs.Body.End(), pos, got, want)
		}
	}
}

// inRange holds inside the range's body only, and not under a
// declaration that hides the variable.
func TestScope_InRange(t *testing.T) {
	src := "package x\n\nfunc f() {\n\tuse(p)\n\tfor _, p := range xs {\n\t\tuse(p)\n\t\tp := 1\n\t\tuse(p)\n\t}\n\tuse(p)\n}\n"
	f, err := parser.ParseFile(token.NewFileSet(), "x.go", src, 0)
	if err != nil {
		t.Fatal(err)
	}
	var rs *ast.RangeStmt
	var uses []*ast.Ident
	ast.Inspect(f, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.RangeStmt:
			rs = x
		case *ast.CallExpr:
			if id, ok := x.Args[0].(*ast.Ident); ok {
				uses = append(uses, id)
			}
		}
		return true
	})
	sc := &scope{boundBy: map[string]*ast.RangeStmt{"p": rs}}
	for i, want := range []bool{false, true, false, false} {
		if got := sc.inRange(uses[i]); got != want {
			t.Errorf("use %d: inRange = %v, want %v", i, got, want)
		}
	}
}
