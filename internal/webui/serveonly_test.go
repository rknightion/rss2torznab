package webui

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"strconv"
	"strings"
	"testing"
)

// The interface serves HTTP and must never send a request: only internal/tracker talks to the site.
// Its use of net/http is an allow-list of server-side names, and it may not import another way out.
func TestInterfaceOnlyServesHTTP(t *testing.T) {
	served := map[string]bool{
		"Cookie": true, "Error": true, "FileServerFS": true, "Handler": true, "HandlerFunc": true, "MaxBytesReader": true,
		"NewCrossOriginProtection": true, "NewServeMux": true, "Request": true, "ResponseWriter": true,
		"SameSiteStrictMode": true, "SetCookie": true,
	}
	ents, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	checked := 0
	for _, e := range ents {
		if !strings.HasSuffix(e.Name(), ".go") || strings.HasSuffix(e.Name(), "_test.go") {
			continue
		}
		checked++
		fset := token.NewFileSet()
		f, err := parser.ParseFile(fset, e.Name(), nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, imp := range f.Imports {
			path, _ := strconv.Unquote(imp.Path.Value)
			switch {
			case path == "net/http":
				if imp.Name != nil {
					t.Errorf("%s: net/http must be imported under its own name", fset.Position(imp.Pos()))
				}
			case path == "net" || strings.HasPrefix(path, "net/") && path != "net/url", path == "os/exec", path == "syscall", path == "unsafe",
				strings.HasSuffix(path, "/internal/tracker"), strings.HasPrefix(path, "golang.org/x/net"):
				t.Errorf("%s: imports %s", fset.Position(imp.Pos()), path)
			}
		}
		ast.Inspect(f, func(n ast.Node) bool {
			sel, ok := n.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			if x, ok := sel.X.(*ast.Ident); ok && x.Name == "http" && !served[sel.Sel.Name] && !strings.HasPrefix(sel.Sel.Name, "Status") {
				t.Errorf("%s: uses http.%s, which is not on the serving list", fset.Position(sel.Pos()), sel.Sel.Name)
			}
			return true
		})
	}
	if checked == 0 {
		t.Fatal("no files checked")
	}
}
