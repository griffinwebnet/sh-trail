package main

import (
	"go/ast"
	"go/parser"
	"go/token"
	"strings"
)

// checkGo verifies that every HTTP server in a Go tree serves through
// httpmw.Wrap, and that the trail is initialised somewhere.
//
// Analysis is AST-based and therefore exact for the shapes it recognises: an
// http.Server composite literal, and the ListenAndServe / ListenAndServeTLS
// convenience functions. Those are the only two ways a net/http server gets a
// root handler.
func checkGo(root string) ([]finding, error) {
	var out []finding
	fset := token.NewFileSet()

	sawInit := false
	sawServer := false

	err := walk(root, map[string]bool{".go": true}, func(path string) error {
		file, err := parser.ParseFile(fset, path, nil, parser.SkipObjectResolution)
		if err != nil {
			// A file that does not parse is the compiler's problem, not ours.
			return nil
		}
		// Generated code and tests are not where coverage rots.
		if strings.HasSuffix(path, "_test.go") || isGenerated(file) {
			return nil
		}

		wrapped := wrappedIdents(file)

		ast.Inspect(file, func(n ast.Node) bool {
			switch node := n.(type) {
			case *ast.CallExpr:
				name := callName(node)
				switch {
				case name == "trail.Init":
					sawInit = true

				case name == "http.ListenAndServe" && len(node.Args) >= 2:
					sawServer = true
					if !handlerIsWrapped(node.Args[1], wrapped) {
						out = append(out, finding{
							File: path, Line: fset.Position(node.Pos()).Line,
							Rule:   ruleUnwrappedRoute,
							Detail: "http.ListenAndServe handler does not pass through httpmw.Wrap, these routes produce no trail",
						})
					}

				case name == "http.ListenAndServeTLS" && len(node.Args) >= 4:
					sawServer = true
					if !handlerIsWrapped(node.Args[3], wrapped) {
						out = append(out, finding{
							File: path, Line: fset.Position(node.Pos()).Line,
							Rule:   ruleUnwrappedRoute,
							Detail: "http.ListenAndServeTLS handler does not pass through httpmw.Wrap, these routes produce no trail",
						})
					}
				}

			case *ast.CompositeLit:
				if !isHTTPServerLit(node) {
					return true
				}
				sawServer = true
				for _, elt := range node.Elts {
					kv, ok := elt.(*ast.KeyValueExpr)
					if !ok {
						continue
					}
					if id, ok := kv.Key.(*ast.Ident); !ok || id.Name != "Handler" {
						continue
					}
					if !handlerIsWrapped(kv.Value, wrapped) {
						out = append(out, finding{
							File: path, Line: fset.Position(kv.Pos()).Line,
							Rule:   ruleUnwrappedRoute,
							Detail: "http.Server Handler does not pass through httpmw.Wrap, every route it serves produces no trail",
						})
					}
				}
			}
			return true
		})
		return nil
	})
	if err != nil {
		return nil, err
	}

	// Only meaningful if the tree actually contains a server; a library has no
	// business calling Init.
	if sawServer && !sawInit {
		out = append(out, finding{
			File: root, Line: 1, Rule: ruleUninitialized,
			Detail: "no trail.Init call found, records have nowhere to go",
		})
	}
	return out, nil
}

// wrappedIdents collects variables assigned from an httpmw.Wrap call, so
// `h := httpmw.Wrap(mux)` followed by `&http.Server{Handler: h}` is recognised
// rather than reported.
func wrappedIdents(file *ast.File) map[string]bool {
	out := map[string]bool{}

	record := func(lhs []ast.Expr, rhs []ast.Expr) {
		for i, r := range rhs {
			if i >= len(lhs) || !containsWrap(r) {
				continue
			}
			if id, ok := lhs[i].(*ast.Ident); ok {
				out[id.Name] = true
			}
		}
	}

	ast.Inspect(file, func(n ast.Node) bool {
		switch node := n.(type) {
		case *ast.AssignStmt:
			record(node.Lhs, node.Rhs)
		case *ast.ValueSpec:
			lhs := make([]ast.Expr, 0, len(node.Names))
			for _, name := range node.Names {
				lhs = append(lhs, name)
			}
			record(lhs, node.Values)
		}
		return true
	})
	return out
}

func handlerIsWrapped(e ast.Expr, wrapped map[string]bool) bool {
	if containsWrap(e) {
		return true
	}
	if id, ok := e.(*ast.Ident); ok {
		return wrapped[id.Name]
	}
	return false
}

// containsWrap reports whether the expression involves httpmw.Wrap anywhere,
// so nesting it inside other middleware still counts.
func containsWrap(e ast.Expr) bool {
	found := false
	ast.Inspect(e, func(n ast.Node) bool {
		if call, ok := n.(*ast.CallExpr); ok {
			name := callName(call)
			if name == "httpmw.Wrap" || strings.HasSuffix(name, ".Wrap") {
				found = true
				return false
			}
		}
		return true
	})
	return found
}

func isHTTPServerLit(lit *ast.CompositeLit) bool {
	sel, ok := lit.Type.(*ast.SelectorExpr)
	if !ok {
		return false
	}
	pkg, ok := sel.X.(*ast.Ident)
	return ok && pkg.Name == "http" && sel.Sel.Name == "Server"
}

// callName renders pkg.Fn for a qualified call, or the bare name otherwise.
func callName(call *ast.CallExpr) string {
	switch fn := call.Fun.(type) {
	case *ast.Ident:
		return fn.Name
	case *ast.SelectorExpr:
		if id, ok := fn.X.(*ast.Ident); ok {
			return id.Name + "." + fn.Sel.Name
		}
		return fn.Sel.Name
	}
	return ""
}

func isGenerated(file *ast.File) bool {
	for _, group := range file.Comments {
		for _, c := range group.List {
			if strings.HasPrefix(c.Text, "// Code generated ") &&
				strings.HasSuffix(c.Text, " DO NOT EDIT.") {
				return true
			}
		}
	}
	return false
}
