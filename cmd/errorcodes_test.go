// SPDX-License-Identifier: MIT

package cmd

import (
	"go/ast"
	"go/parser"
	"go/token"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/otfabric/adsctl/internal/errs"
)

// TestErrorCodesDocumented compares the table "Error codes" of docs/exitcodes.md
// with the code: every pair of a kind and a code that the code has is a row,
// and every row is a pair that the code has.
func TestErrorCodesDocumented(t *testing.T) {
	kinds := map[string]errs.Kind{
		"Findings": errs.Findings, "Usage": errs.Usage, "InvalidInput": errs.InvalidInput, "Transport": errs.Transport, "Timeout": errs.Timeout,
		"Protocol": errs.Protocol, "Unsupported": errs.Unsupported, "Permission": errs.Permission, "Partial": errs.Partial,
		"Internal": errs.Internal, "Interrupted": errs.Interrupted,
	}
	inCode := map[string]bool{} // "code kind"
	// A kind and then a text, as arguments, values of an assignment or fields.
	named := func(e ast.Expr) string { // of errs
		if kv, ok := e.(*ast.KeyValueExpr); ok {
			e = kv.Value
		}
		switch k := e.(type) {
		case *ast.Ident:
			return k.Name
		case *ast.SelectorExpr:
			if x, ok := k.X.(*ast.Ident); ok && x.Name == "errs" {
				return k.Sel.Name
			}
		}
		return ""
	}
	text := func(e ast.Expr) (string, bool) {
		if kv, ok := e.(*ast.KeyValueExpr); ok {
			e = kv.Value
		}
		if named(e) == "ResultUnavailable" {
			return errs.ResultUnavailable, true
		}
		lit, ok := e.(*ast.BasicLit)
		if !ok || lit.Kind != token.STRING {
			return "", false
		}
		s, err := strconv.Unquote(lit.Value)
		return s, err == nil
	}
	pairs := func(list []ast.Expr) {
		for i := 0; i+1 < len(list); i++ {
			kind, isKind := kinds[named(list[i])]
			if code, ok := text(list[i+1]); isKind && ok {
				inCode[code+" "+string(kind)] = true
			}
		}
	}
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	files = append(files, filepath.Join("..", "internal", "errs", "errs.go"))
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(token.NewFileSet(), name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(f, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.CallExpr:
				pairs(n.Args)
			case *ast.AssignStmt:
				pairs(n.Rhs)
			case *ast.CompositeLit:
				pairs(n.Elts)
			}
			return true
		})
	}
	if len(inCode) < 40 {
		t.Fatalf("only %d codes found in the code", len(inCode))
	}

	data, err := os.ReadFile("../docs/exitcodes.md")
	if err != nil {
		t.Fatal(err)
	}
	_, table, found := strings.Cut(string(data), "\n## Error codes\n")
	if !found {
		t.Fatal("docs/exitcodes.md has no section Error codes")
	}
	table, _, _ = strings.Cut(table, "\n## ")
	inTable := map[string]bool{}
	for _, m := range regexp.MustCompile("(?m)^\\| `([a-z_]+)` \\| `([a-z_]+)` \\|").FindAllStringSubmatch(table, -1) {
		inTable[m[1]+" "+m[2]] = true
	}
	for _, pair := range slices.Sorted(maps.Keys(inCode)) {
		if !inTable[pair] {
			t.Errorf("docs/exitcodes.md has no row for the code and kind %q", pair)
		}
	}
	for pair := range inTable {
		if !inCode[pair] {
			t.Errorf("docs/exitcodes.md has a row for %q, which the code does not have", pair)
		}
	}
}
