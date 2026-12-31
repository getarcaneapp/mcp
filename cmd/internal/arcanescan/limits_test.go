// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

package arcanescan

import (
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// extraFile is where scanExtra writes its source: what a refusal cites.
const extraFile = "backend/internal/extra/extra.go"

// extraSource is a file of package extra with the imports the cases below
// name; body is its declarations.
func extraSource(body string) string {
	return `package extra

import (
	"net/http"
	"slices"
	"strings"

	"example.com/external"
	"github.com/danielgtaylor/huma/v2"
	"github.com/labstack/echo/v5"

	"getarcane.dev/arcane/v3/internal/middleware"
	"getarcane.dev/arcane/v3/pkg/authz"
	"getarcane.dev/arcane/v3/pkg/handlerutil"
)

` + body
}

// inFunc is a function of package extra with body, and what the cases call
// by name as its parameters.
func inFunc(body string) string {
	return "func R(api huma.API, h *Handler, g *echo.Group, scheme, verb string) {\n" + body + "\n}\n"
}

// operationX is the operation x, GET /x, with nothing else.
const operationX = `huma.Operation{OperationID: "x", Method: "GET", Path: "/x"}`

// registers is a registration of the operation x, GET /x, with the fields
// given beside those three.
func registers(fields string) string {
	return `huma.Register(api, huma.Operation{OperationID: "x", Method: "GET", Path: "/x", ` + fields + `}, nil)`
}

// chain declares a local v0 that holds first and more, each a copy of the
// one before: first is a value the scan reaches from v11 and not from v12,
// one step past maxDepth.
func chain(first string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "v0 := %s\n", first)
	for i := 1; i <= maxDepth; i++ {
		fmt.Fprintf(&b, "v%d := v%d\n", i, i-1)
	}
	return b.String()
}

// authText is what an Auth asks for, in words.
func authText(a Auth) string {
	var words []string
	for word, is := range map[string]bool{"public": a.Public, "admin": a.Admin, "sudo": a.Sudo, "signed in": a.SignedIn} {
		if is {
			words = append(words, word)
		}
	}
	slices.Sort(words)
	for _, p := range a.Permissions {
		words = append(words, "permission "+p)
	}
	for _, o := range a.Other {
		words = append(words, "other "+o)
	}
	return strings.Join(words, ", ")
}

// Each registration whose group, table, operation or permission the scan
// cannot follow to its end is refused with what it could not read, never
// skipped.
func TestScan_UnreadableRegistrations_Refused(t *testing.T) {
	const badOperation = "cannot resolve the operation's id, method or path "
	cases := map[string]struct{ source, want string }{
		"a group from a recursive helper": {`func loop(g *echo.Group) (*echo.Group, error) { r, err := loop(g); return r, err }
` + inFunc(`sub, _ := loop(g)
	sub.GET("/x", nil)`), "Echo route GET /x on sub, which the scan cannot follow to a group"},
		"a group two fields deep":             {inFunc(`h.deps.Group.GET("/x", nil)`), "Echo route GET /x on h.deps.Group, which"},
		"a group from another module":         {inFunc("e, _ := external.New()\n\te.GET(\"/x\", nil)"), "Echo route GET /x on e, which"},
		"an Echo function that makes none":    {inFunc(`echo.Fork().GET("/x", nil)`), "Echo route GET /x on echo.Fork(), which"},
		"a Group call without a prefix":       {inFunc(`g.Group().GET("/x", nil)`), "Echo route GET /x on g.Group(), which"},
		"a range over what a function builds": {"func paths() []string { return external.Paths() }\n" + inFunc(`for _, p := range paths() { g.GET(p, nil) }`), "cannot resolve the path of an Echo route ({p})"},
		"a range over maps":                   {inFunc(`for _, m := range []map[string]string{{"path": "/x"}} { g.GET(m["path"], nil) }`), "cannot resolve the path of an Echo route ({?})"},
		"a field the element does not set":    {"type row struct{ name, path string }\n" + inFunc(`for _, r := range []row{{name: "/x"}} { g.GET(r.path, nil) }`), "cannot resolve the path of an Echo route ({path})"},
		"a table through too many names":      {"func routes() []middleware.EchoRoute { return nil }\n" + inFunc(chain("routes()")+"middleware.RegisterEchoRoutes(g, v12)"), "echo route table nested too deep"},
		"a table whose fields are one step further": {"func routes() []middleware.EchoRoute { return []middleware.EchoRoute{{Method: \"GET\", Path: \"/x\"}} }\n" +
			inFunc(chain("routes()")+"middleware.RegisterEchoRoutes(g, v11)"), "cannot resolve the method of an Echo table route ({?})"},
		"a table a parameter holds": {inFunc(`middleware.RegisterEchoRoutes(g, verb)`), "cannot read the Echo route table verb"},
		"a table of a list":         {inFunc(`middleware.RegisterEchoRoutes(g, tables[0])`), "cannot read the Echo route table tables[0]"},

		"an operation of a list":              {inFunc(`huma.Register(api, ops[0], nil)`), "cannot read the operation ops[0]"},
		"a builder with a named result":       {"func build() (op huma.Operation) { return }\n" + inFunc(`huma.Register(api, build(), nil)`), "build returns no single value"},
		"a builder with two results":          {"func build() (huma.Operation, error) { return huma.Operation{}, nil }\n" + inFunc(`huma.Register(api, build(), nil)`), "build returns no single value"},
		"a builder without a body":            {"func build() huma.Operation\n" + inFunc(`huma.Register(api, build(), nil)`), "cannot follow the call of getarcane.dev/arcane/v3/internal/extra.build that builds the operation"},
		"an unkeyed operation":                {inFunc(`huma.Register(api, huma.Operation{"x", "GET", "/x"}, nil)`), badOperation + `("" "" "")`},
		"an operation keyed by strings":       {inFunc(`huma.Register(api, huma.Operation{"OperationID": "x"}, nil)`), badOperation + `("" "" "")`},
		"a method a parameter holds":          {inFunc(`huma.Register(api, huma.Operation{OperationID: "x", Method: verb, Path: "/x"}, nil)`), badOperation + `("x" "{verb}" "/x")`},
		"a method that is no net/http's":      {inFunc(`huma.Register(api, huma.Operation{OperationID: "x", Method: http.StatusText, Path: "/x"}, nil)`), badOperation + `("x" "{StatusText}" "/x")`},
		"a path two fields deep":              {inFunc(`huma.Register(api, huma.Operation{OperationID: "x", Method: "GET", Path: h.deps.path}, nil)`), badOperation + `("x" "GET" "{path}")`},
		"a path of a list":                    {inFunc(`huma.Register(api, huma.Operation{OperationID: "x", Method: "GET", Path: paths[0]}, nil)`), badOperation + `("x" "GET" "{?}")`},
		"a path through too many names":       {inFunc(chain(`"/x"`) + `huma.Register(api, huma.Operation{OperationID: "x", Method: "GET", Path: v12}, nil)`), badOperation + `("x" "GET" "{?}")`},
		"an id of constants in a circle":      {"const a, b = b, a\n" + inFunc(`huma.Register(api, huma.Operation{OperationID: a, Method: "GET", Path: "/x"}, nil)`), badOperation + `("{a}" "GET" "/x")`},
		"a ToLower of two arguments":          {inFunc(`huma.Register(api, huma.Operation{OperationID: strings.ToLower("X", "Y"), Method: "GET", Path: "/x"}, nil)`), badOperation + `("{?}" "GET" "/x")`},
		"a group through too many names":      {inFunc(chain(`g.Group("/v")`) + `v12.GET("/x", nil)`), "Echo route GET /x on v12, which"},
		"an operation through too many names": {inFunc(chain(operationX) + `huma.Register(api, v12, nil)`), "operation nested too deep at"},
		"a Security through too many names":   {inFunc(chain(`[]map[string][]string{}`) + registers(`Security: v12`)), "cannot read the Security of operation x"},
		"a Hidden through too many names":     {inFunc(chain(`false`) + registers(`Hidden: v12`)), "operation x: cannot resolve its Hidden (v12)"},

		"a Hidden of arithmetic":          {inFunc(registers(`Hidden: 2-1 == 1`)), "operation x: cannot resolve its Hidden (2-1 == 1)"},
		"a local from another module":     {inFunc("op := external.Op()\n\thuma.Register(api, op, nil)"), "cannot follow the call of example.com/external.Op that builds the operation"},
		"an argument from another module": {"func same(op huma.Operation) huma.Operation { return op }\n" + inFunc(`huma.Register(api, same(external.Op()), nil)`), "cannot follow the call of example.com/external.Op that builds the operation"},

		"Metadata through too many names": {inFunc(chain(`map[string]any{}`) + registers(`Metadata: v11`)), "operation x: cannot read the Metadata v11"},
		"Metadata of an unknown name":     {inFunc(registers(`Metadata: nowhere`)), "operation x: cannot read the Metadata nowhere"},
		"Metadata two fields deep":        {inFunc(registers(`Metadata: h.deps.meta`)), "operation x: cannot read the Metadata h.deps.meta"},
		"Metadata of a field":             {inFunc(registers(`Metadata: h.meta`)), "operation x: cannot read the Metadata h.meta"},
		"Metadata a package does not set": {inFunc(registers(`Metadata: authz.NoSuch`)), "operation x: cannot read the Metadata authz.NoSuch"},
		"conditions nested too deep": {inFunc(registers(`Metadata: map[string]any{authz.MetaPermissionConditions: ` +
			strings.Repeat("slices.Concat(", maxDepth+1) + "authz.BackupConditions" + strings.Repeat(")", maxDepth+1) + `}`)), "operation x: conditional permissions nested too deep"},

		"a Security that calls itself":         {"func sec() []map[string][]string { return sec() }\n" + inFunc(registers(`Security: sec()`)), "cannot read the Security of operation x"},
		"a Security from another module":       {inFunc(registers(`Security: external.Sec()`)), "cannot read the Security of operation x"},
		"a Security with a named result":       {"func sec() (s []map[string][]string) { return }\n" + inFunc(registers(`Security: sec()`)), "cannot read the Security of operation x"},
		"a Security of a list":                 {inFunc(registers(`Security: secs[0]`)), "cannot read the Security of operation x"},
		"a Security alternative, no literal":   {inFunc(registers(`Security: []map[string][]string{bearer}`)), "cannot read the Security of operation x"},
		"a Security alternative without a key": {inFunc(registers(`Security: []map[string][]string{{"BearerAuth"}}`)), "cannot read the Security of operation x"},
		"a Security scheme a parameter holds":  {inFunc(registers(`Security: []map[string][]string{{scheme: {}}}`)), "cannot read the Security of operation x"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := scanExtra(t, extraSource(c.source))
			if err == nil || !strings.Contains(err.Error(), c.want) || !strings.Contains(err.Error(), extraFile+":") {
				t.Errorf("err = %v, want %q at %s", err, c.want, extraFile)
			}
		})
	}
}

// What an operation asks for, where its middlewares, its Security or the
// operation itself come through a helper, a constant or a value the scan
// can only name.
func TestScan_OperationsRead(t *testing.T) {
	const inherited = "" // no Security of its own: a credential of the API's, and no more
	cases := map[string]struct{ source, want string }{
		"Metadata one name less": {inFunc(chain(`map[string]any{}`) + registers(`Metadata: v10`)), inherited},
		"conditions one level less": {inFunc(registers(`Metadata: map[string]any{authz.MetaPermissionConditions: ` +
			strings.Repeat("slices.Concat(", maxDepth) + "authz.PermissionConditions{}" + strings.Repeat(")", maxDepth) + `}`)), inherited},
		"middlewares through too many names": {inFunc(chain(`middleware.RequireGlobalAdmin(api)`) + registers(`Middlewares: v12`)), "other nested too deep"},
		"middlewares one name less":          {inFunc(chain(`middleware.RequireGlobalAdmin(api)`) + registers(`Middlewares: v11`)), "admin"},
		"an operation one name less":         {inFunc(chain(operationX) + `huma.Register(api, v11, nil)`), inherited},
		"a Security one name less":           {inFunc(chain(`[]map[string][]string{}`) + registers(`Security: v11`)), "public"},
		"a Hidden one name less":             {inFunc(chain(`false`) + registers(`Hidden: v11`)), inherited},
		"middlewares of a list":              {inFunc(registers(`Middlewares: sets[0]`)), "other sets[0]"},
		"middlewares given to a helper": {"func with(op huma.Operation, ms huma.Middlewares) huma.Operation { op.Middlewares = ms; return op }\n" +
			inFunc(`huma.Register(api, with(huma.Operation{OperationID: "x", Method: "GET", Path: "/x"}, middleware.RequireGlobalAdmin(api)), nil)`), "admin"},
		"a middleware a helper adds to the operation's": {"func add(op huma.Operation) huma.Operation { op.Middlewares = append(op.Middlewares, middleware.RequireSudo(api)); return op }\n" +
			inFunc(`huma.Register(api, add(huma.Operation{OperationID: "x", Method: "GET", Path: "/x", Middlewares: middleware.RequireGlobalAdmin(api)}), nil)`), "admin, sudo"},
		"middlewares of the package":        {"var shared huma.Middlewares\n" + inFunc(registers(`Middlewares: shared`)), "other shared"},
		"middlewares two fields deep":       {inFunc(registers(`Middlewares: h.base.Middlewares`)), "other h.base.Middlewares"},
		"a method named append":             {inFunc(registers(`Middlewares: h.append()`)), "other append"},
		"an append of nothing more":         {inFunc(registers(`Middlewares: append(middleware.RequireSudo(api))`)), "sudo"},
		"RequirePermission, no permission":  {inFunc(registers(`Middlewares: middleware.RequirePermission(api)`)), "other RequirePermission"},
		"RequirePermission of the empty":    {inFunc(registers(`Middlewares: middleware.RequirePermission(api, "")`)), inherited},
		"RequirePermission of one":          {inFunc(registers(`Middlewares: middleware.RequirePermission(api, authz.PermLogs)`)), "permission things:logs"},
		"an empty Security given to helper": {"func with(op huma.Operation, s []map[string][]string) huma.Operation { op.Security = s; return op }\n" + inFunc(`huma.Register(api, with(huma.Operation{OperationID: "x", Method: "GET", Path: "/x"}, []map[string][]string{}), nil)`), "public"},
		"a field set before the operation": {inFunc(`op := huma.Operation{OperationID: "old", Method: "PUT", Path: "/old"}
	op.Middlewares = middleware.RequireGlobalAdmin(api)
	op = huma.Operation{OperationID: "x", Method: "GET", Path: "/x"}
	huma.Register(api, op, nil)
	op.Middlewares = middleware.RequireSudo(api)`), inherited},
		"a field set as the operation is replaced": {inFunc(`var op huma.Operation
	op.Path, op = "/old", ` + operationX + `
	huma.Register(api, op, nil)`), inherited},
		"a Register in parentheses": {inFunc(`(huma.Register)[I, O](api, huma.Operation{OperationID: "x", Method: "GET", Path: "/x", Middlewares: middleware.RequireSudo(api)}, nil)`), "sudo"},
		"a return in a returned function": {`func build() huma.Operation {
	return huma.Operation{OperationID: "x", Method: "GET", Path: "/x", Middlewares: huma.Middlewares{func() int { return 1 }}}
}
` + inFunc(`huma.Register(api, build(), nil)`), "other inline middleware at " + extraFile + ":18"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			res, err := scanExtra(t, extraSource(c.source))
			if err != nil {
				t.Fatalf("Scan: %v", err)
			}
			op, ok := byOperation(res)["x"]
			if !ok || op.Method != http.MethodGet || op.Path != "/x" || op.Hidden {
				t.Fatalf("operation x: %+v, %v", op, ok)
			}
			if got := authText(op.Auth); got != c.want {
				t.Errorf("x asks for %q, want %q", got, c.want)
			}
		})
	}
}

// A Hidden that compares a constant with a number is known.
func TestScan_HiddenOfANumber(t *testing.T) {
	for number, want := range map[string]bool{"3": true, "4": false} {
		res, err := scanExtra(t, extraSource("const level = 3\n"+inFunc(registers(`Hidden: level == `+number))))
		if err != nil {
			t.Fatalf("Scan: %v", err)
		}
		if got := byOperation(res)["x"].Hidden; got != want {
			t.Errorf("level == %s: hidden %v, want %v", number, got, want)
		}
	}
}

// The path of an Echo route and what it asks for, where its group, its
// middlewares or its path come through a helper, a range or a value the
// scan can only name.
func TestScan_EchoRoutesRead(t *testing.T) {
	const admin = "auth.WithAdminRequired().Add()"
	cases := map[string]struct{ source, route, want string }{
		"a group given to a helper": {"func same(g *echo.Group) (*echo.Group, error) { return g, nil }\n" + inFunc(`sub, _ := same(g.Group("/v"))
	sub.GET("/x", nil)`), "GET /v/x", "public"},
		"a group a helper makes of the one it replaces": {"func same(g *echo.Group) (*echo.Group, error) { return g, nil }\n" + inFunc(`sub, _ := same(g.Group("/v"))
	sub, _ = same(sub.Group("/w"))
	sub.GET("/x", nil)`), "GET /v/w/x", "public"},
		"a middleware given to a helper": {"func guard(g *echo.Group, m echo.MiddlewareFunc) (*echo.Group, error) { return g.Group(\"/v\", m), nil }\n" + inFunc(`sub, _ := guard(g, `+admin+`)
	sub.GET("/x", nil)`), "GET /v/x", "admin"},
		"a middleware through too many names":  {inFunc(chain(admin) + `g.GET("/x", nil, v12)`), "GET /x", "public, other nested too deep"},
		"a group one name less":                {inFunc(chain(`g.Group("/v")`) + `v11.GET("/x", nil)`), "GET /v/x", "public"},
		"a path one name less":                 {inFunc(chain(`"/x"`) + `g.GET(v11, nil)`), "GET /x", "public"},
		"a middleware one name less":           {inFunc(chain(admin) + `g.GET("/x", nil, v11)`), "GET /x", "admin"},
		"a middleware a literal makes":         {inFunc(`g.GET("/x", nil, func() echo.MiddlewareFunc { return nil }())`), "GET /x", "public, other ?"},
		"a permission":                         {inFunc(`g.GET("/x", nil, middleware.RequireEchoPermission(authz.PermLogs))`), "GET /x", "permission things:logs"},
		"RequireEchoPermission, two arguments": {inFunc(`g.GET("/x", nil, middleware.RequireEchoPermission("a", "b"))`), "GET /x", "public, other RequireEchoPermission"},
		"a Use on the group held before": {inFunc(`sub := g.Group("/old")
	sub.Use(` + admin + `)
	sub = g.Group("/new")
	sub.GET("/x", nil)`), "GET /new/x", "public"},
		"a Use that opens the assignment of the group": {inFunc(`sub := g.Group("/old")
	sub.Use(` + admin + `).n, sub = 1, g.Group("/new")
	sub.GET("/x", nil)`), "GET /new/x", "public"},
		"a Use that opens the assignment of a group of it": {inFunc(`sub := g.Group("/v")
	var inner *echo.Group
	sub.Use(` + admin + `).n, inner = 1, sub.Group("/w")
	inner.GET("/x", nil)`), "GET /v/w/x", "admin"},
		"a Use on a field": {inFunc(`sub := g.Group("/v")
	h.sub.Use(` + admin + `)
	sub.GET("/x", nil)`), "GET /v/x", "public"},
		"a range over a named slice type":  {"type list []string\nfunc paths() list { return list{\"/x\"} }\n" + inFunc(`for _, p := range paths() { g.GET(p, nil) }`), "GET /x", "public"},
		"the key of a range with a value":  {inFunc(`for i, p := range []string{"/a"} { g.GET("/x"+i, nil); _ = p }`), "GET /x{i}", "public"},
		"the API's group, its /api prefix": {inFunc(`g.Group("/api").GET("/x", nil)`), "GET /x", "public"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			res, err := scanExtra(t, extraSource(c.source))
			if err != nil {
				t.Fatalf("Scan: %v", err)
			}
			routes := byPath(res)
			r, ok := routes[c.route]
			if !ok || !strings.HasPrefix(r.Source, extraFile+":") {
				t.Fatalf("%s is not among the routes: %+v", c.route, routes)
			}
			if got := authText(r.Auth); got != c.want {
				t.Errorf("%s asks for %q, want %q", c.route, got, c.want)
			}
		})
	}
}

// A call that only resembles a registration is no route and no refusal: an
// Add or a Match of something else, a client given an address the scan does
// not know.
func TestScan_CallsThatRegisterNothing(t *testing.T) {
	for _, call := range []string{
		`h.seen.Add("GET", "/x")`,
		`h.seen.Match([]string{"GET"}, verb, nil)`,
		`h.seen.Match("/x", "/x")`,
		`h.client.GET(verb, nil)`,
	} {
		t.Run(call, func(t *testing.T) {
			res, err := scanExtra(t, extraSource(inFunc(call)))
			if err != nil {
				t.Fatalf("Scan: %v", err)
			}
			for _, r := range res.Routes {
				if strings.HasPrefix(r.Source, extraFile) {
					t.Errorf("a route: %+v", r)
				}
			}
		})
	}
}

// handlerutil.RegisterSecured gives an operation what
// DefaultOperationSecurity returns: without it, or with one that returns
// no single value, the operation is refused.
func TestScan_RegisterSecured_UnreadableDefault(t *testing.T) {
	const util = "backend/pkg/handlerutil/handlerutil.go"
	for name, source := range map[string]string{
		"none declared":  "package handlerutil\n",
		"a named result": "package handlerutil\n\nfunc DefaultOperationSecurity() (s []map[string][]string) { return }\n",
	} {
		t.Run(name, func(t *testing.T) {
			files := maps.Clone(v3Fixture)
			files[util] = source
			_, err := Scan(writeTree(t, files))
			if err == nil || !strings.Contains(err.Error(), "cannot read the Security of operation thing-secured") {
				t.Errorf("err = %v", err)
			}
		})
	}
}

// An API whose own Security asks for nothing leaves the operations that
// inherit it public. An assignment to the Security of anything but a local
// config is none of the API's.
func TestScan_InheritedSecurity_Public(t *testing.T) {
	files := maps.Clone(v3Fixture)
	files["backend/api/api.go"] = `package api

import "github.com/danielgtaylor/huma/v2"

func Config(h *Handler) {
	config := huma.DefaultConfig("Arcane", "1")
	config.Security = []map[string][]string{}
	h.config.Security = []map[string][]string{{"BearerAuth": {}}}
}
`
	files[extraFile] = extraSource(inFunc(registers("")))
	res, err := Scan(writeTree(t, files))
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	if op := byOperation(res)["x"]; !op.Auth.Public || op.Auth.Credentials != nil {
		t.Errorf("x inherits %+v, want public", op.Auth)
	}
}

// A method of the middleware package that takes the registrar's name is
// not the registrar: its routes are read.
func TestScan_MethodNamedAsTheRegistrar(t *testing.T) {
	files := maps.Clone(v3Fixture)
	files["backend/internal/middleware/own.go"] = `package middleware

import "github.com/labstack/echo/v5"

func (o Own) RegisterEchoRoutes(g *echo.Group) { g.GET("/own", nil) }
`
	res, err := Scan(writeTree(t, files))
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	if r := byPath(res)["GET /own"]; r.Source != "backend/internal/middleware/own.go:5" {
		t.Errorf("GET /own: %+v", r)
	}
}

// One method and path registered in two places is two routes, in the order
// of their files and lines, a line read as a number.
func TestScan_SameRouteTwice_OrderedBySource(t *testing.T) {
	files := maps.Clone(v3Fixture)
	files["backend/internal/a/a.go"] = "package a\n\nfunc R(g *echo.Group) {\n" + strings.Repeat("\tg.GET(\"/twice\", nil)\n", 7) + "}\n"
	files["backend/internal/b/b.go"] = "package b\n\nfunc R(g *echo.Group) { g.GET(\"/twice\", nil) }\n"
	res, err := Scan(writeTree(t, files))
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	var got []string
	for _, r := range res.Routes {
		if r.Path == "/twice" {
			got = append(got, r.Source)
		}
	}
	want := []string{"backend/internal/b/b.go:3"}
	for line := 10; line >= 4; line-- {
		want = slices.Insert(want, 0, fmt.Sprintf("backend/internal/a/a.go:%d", line))
	}
	if !slices.Equal(got, want) {
		t.Errorf("sources %v, want %v", got, want)
	}
}

// The sites and roles of declarations only a parser accepts, or that the
// scan can only half read: a function with an empty receiver is named by
// its name, a pkg/authz function of another pointer is no check, and a
// role constant without a value the scan knows is left out.
func TestScan_OddDeclarations(t *testing.T) {
	files := maps.Clone(v3Fixture)
	files["backend/pkg/authz/odd.go"] = `package authz

var BuiltInRoleOdd = compute()

func Describe(c *Catalog) bool { return true }
func CanSee(ps *PermissionSet) bool { return true }
`
	files[extraFile] = extraSource(`func () Odd(ps *authz.PermissionSet) bool { return ps.Allows("x", "") }
func Uses(c, ps any) { authz.Describe(c); authz.CanSee(ps) }
`)
	res, err := Scan(writeTree(t, files))
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	got := extraSites(res)
	if want := []string{`Odd ps.Allows("x", "")`, "Uses authz.CanSee(ps)"}; !slices.Equal(got, want) {
		t.Errorf("sites %q, want %q", got, want)
	}
	if want := map[string]string{"BuiltInRoleAdmin": "role_admin"}; !maps.Equal(res.RoleConstants, want) {
		t.Errorf("role constants %v, want %v", res.RoleConstants, want)
	}
}

// A check of the permissions its function was given as data is a site where
// it is, and the call of that function is none. A check of a permission the
// caller names is cited at the caller instead.
func TestScan_ChecksOfAParameter(t *testing.T) {
	const caller = "func Uses(ps *authz.PermissionSet, grants []Grant) { "
	cases := map[string]struct {
		source string
		want   []string
	}{
		"grants are data": {`type Grant struct{ Permission string }
func validate(ps *authz.PermissionSet, grants []Grant) {
	for _, g := range grants { ps.Allows(g.Permission, "") }
}
` + caller + "validate(ps, grants) }\n", []string{`validate ps.Allows(g.Permission, "")`}},
		"a permission is the caller's": {`func check(ps *authz.PermissionSet, perm string) { ps.Allows(perm, "") }
` + caller + "check(ps, authz.PermLogs) }\n", []string{"Uses check(ps, authz.PermLogs)"}},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			res, err := scanExtra(t, extraSource(c.source))
			if err != nil {
				t.Fatalf("Scan: %v", err)
			}
			if got := extraSites(res); !slices.Equal(got, c.want) {
				t.Errorf("sites %q, want %q", got, c.want)
			}
		})
	}
}

// A permission a helper takes from its parameter is followed through what
// wraps it, up to maxDepth steps: there the site is the helper's caller, and
// one step further it is the helper's own check.
func TestScan_ParameterFollowedToTheLimit(t *testing.T) {
	nest := func(before, after string) func(int) string {
		return func(n int) string {
			return "ps.Allows(" + strings.Repeat(before, n) + "perm" + strings.Repeat(after, n) + `, "")`
		}
	}
	for name, body := range map[string]func(int) string{
		"parentheses":      nest("(", ")"),
		"pointers":         nest("*", ""),
		"negations":        nest("!", ""),
		"fields":           nest("", ".F"),
		"elements":         nest("", "[0]"),
		"keyed literals":   nest("T{Other: 1, Permission: ", "}"),
		"unkeyed literals": nest("T{", "}"),
		"locals": func(n int) string {
			return chain("perm") + fmt.Sprintf("ps.Allows(v%d, %q)", n-1, "")
		},
		"ranges": func(n int) string {
			from := "perm"
			var b strings.Builder
			for i := range n {
				fmt.Fprintf(&b, "for _, r%d := range %s { ", i, from)
				from = fmt.Sprintf("r%d", i)
			}
			return b.String() + "ps.Allows(" + from + `, "")` + strings.Repeat(" }", n)
		},
	} {
		t.Run(name, func(t *testing.T) {
			for steps, site := range map[int]string{maxDepth: "Uses check(ps, authz.PermLogs)", maxDepth + 1: "check ps.Allows("} {
				res, err := scanExtra(t, extraSource("func check(ps *authz.PermissionSet, perm string) {\n"+body(steps)+"\n}\n"+
					"func Uses(ps *authz.PermissionSet) { check(ps, authz.PermLogs) }\n"))
				if err != nil {
					t.Fatalf("Scan: %v", err)
				}
				if got := extraSites(res); len(got) != 1 || !strings.HasPrefix(got[0], site) {
					t.Errorf("%d steps: sites %q, want one, %s", steps, got, site)
				}
			}
		})
	}
}

// extraSites are the sites of extraFile, each as its function and check.
func extraSites(res *Result) []string {
	var out []string
	for _, s := range res.Sites {
		if strings.HasPrefix(s.Source, extraFile) {
			out = append(out, s.Func+" "+s.Expr)
		}
	}
	return out
}

// A checkout is read by what is in it, not by its own name; a Go file no
// module holds is left alone, and one that does not parse is cited by its
// path in the checkout.
func TestScan_TheCheckoutsFiles(t *testing.T) {
	files := map[string]string{"tools/broken.go": "no Go at all\n"}
	for name, body := range v3Fixture {
		files["vendor/"+name] = body
	}
	files["vendor/tools/broken.go"] = files["tools/broken.go"]
	root := filepath.Join(writeTree(t, files), "vendor")
	res, err := Scan(root)
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	if _, ok := byOperation(res)["thing-secured"]; !ok {
		t.Errorf("nothing read of a checkout named vendor: %+v", res.Routes)
	}
	broken := filepath.Join(root, "backend", "broken.go")
	if err = os.WriteFile(broken, []byte("no Go at all\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err = Scan(root)
	if err == nil || !strings.HasPrefix(err.Error(), "arcanescan: backend/broken.go:1:1: expected 'package'") {
		t.Errorf("a file that does not parse: %v", err)
	}
	if err = os.Remove(broken); err != nil {
		t.Fatal(err)
	}
	if err = os.Symlink(filepath.Join(root, "nowhere.go"), broken); err != nil {
		t.Skipf("no symbolic link here: %v", err)
	}
	if _, err = Scan(root); !errors.Is(err, fs.ErrNotExist) || !strings.HasPrefix(err.Error(), "arcanescan: ") || !strings.Contains(err.Error(), "broken.go") {
		t.Errorf("a link that leads nowhere: %v", err)
	}
}
