package api

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// goSource finds a file of the Go sources that the tests run with, or skips the test.
func goSource(t *testing.T, rel string) string {
	t.Helper()
	roots := []string{os.Getenv("GOROOT")}
	if out, err := exec.Command("go", "env", "GOROOT").Output(); err == nil {
		roots = append(roots, strings.TrimSpace(string(out)))
	}
	for _, root := range roots {
		if root == "" {
			continue
		}
		if p := filepath.Join(root, "src", rel); fileExists(p) {
			return p
		}
	}
	t.Skipf("the Go sources of %s are not installed", rel)
	return ""
}

// httpStatuses reads the names of the status constants of net/http, which a call site names (StatusGone),
// from the standard library itself.
func httpStatuses(t *testing.T) map[string]int {
	t.Helper()
	f, err := parser.ParseFile(token.NewFileSet(), goSource(t, filepath.Join("net", "http", "status.go")), nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]int{}
	ast.Inspect(f, func(n ast.Node) bool {
		if vs, ok := n.(*ast.ValueSpec); ok && len(vs.Names) == 1 && len(vs.Values) == 1 {
			if lit, ok := vs.Values[0].(*ast.BasicLit); ok && lit.Kind == token.INT {
				if n, err := strconv.Atoi(lit.Value); err == nil {
					out[vs.Names[0].Name] = n
				}
			}
		}
		return true
	})
	if out["StatusGone"] != 410 {
		t.Fatalf("the status constants were not read: %v", out)
	}
	return out
}

// errorSite is a place in the sources that says an error is made with a code, and perhaps with a status.
type errorSite struct {
	where  string
	code   string
	status int // 0 when the site does not give one that can be read from it
}

// errorSites finds the places where the server makes an answer with a code of its own: a call of Errorf
// in the API, the problems that the proxy writes, a Problem or the error of a job that is spelled out and
// the statuses and codes that are assigned together.
func errorSites(t *testing.T, fset *token.FileSet, files map[string]*ast.File, statuses map[string]int, engine map[string]string) []errorSite {
	t.Helper()
	var sites []errorSite
	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		if name == "internal/api/errors_table.go" {
			continue
		}
		f := files[name]
		pkg := f.Name.Name
		status := func(e ast.Expr) int {
			switch v := e.(type) {
			case *ast.BasicLit:
				if n, err := strconv.Atoi(v.Value); err == nil && v.Kind == token.INT {
					return n
				}
			case *ast.SelectorExpr:
				if x, ok := v.X.(*ast.Ident); ok && x.Name == "http" {
					return statuses[v.Sel.Name]
				}
			}
			return 0
		}
		code := func(e ast.Expr) (string, bool) {
			switch v := e.(type) {
			case *ast.BasicLit:
				if v.Kind == token.STRING {
					s, err := strconv.Unquote(v.Value)
					return s, err == nil
				}
			case *ast.SelectorExpr:
				if x, ok := v.X.(*ast.Ident); ok && x.Name == "browser" {
					c, ok := engine[v.Sel.Name]
					return c, ok
				}
			case *ast.Ident:
				if pkg == "browser" {
					c, ok := engine[v.Name]
					return c, ok
				}
			}
			return "", false
		}
		add := func(n ast.Node, codeExpr, statusExpr ast.Expr) {
			c, ok := code(codeExpr)
			if !ok {
				return
			}
			s := 0
			if statusExpr != nil {
				s = status(statusExpr)
			}
			pos := fset.Position(n.Pos())
			sites = append(sites, errorSite{where: name + ":" + strconv.Itoa(pos.Line), code: c, status: s})
		}
		ast.Inspect(f, func(n ast.Node) bool {
			switch v := n.(type) {
			case *ast.CallExpr:
				id, ok := v.Fun.(*ast.Ident)
				if !ok {
					return true
				}
				switch {
				case pkg == "api" && id.Name == "Errorf" && len(v.Args) >= 2:
					add(v, v.Args[1], v.Args[0])
				case id.Name == "writeProblem" && len(v.Args) == 5:
					add(v, v.Args[2], v.Args[1])
				}
			case *ast.CompositeLit:
				var typ string
				switch tv := v.Type.(type) {
				case *ast.Ident:
					typ = tv.Name
				case *ast.SelectorExpr:
					typ = tv.Sel.Name
				}
				if typ != "Problem" && typ != "ErrorInfo" && typ != "storeError" {
					return true
				}
				var codeExpr, statusExpr ast.Expr
				for _, el := range v.Elts {
					kv, ok := el.(*ast.KeyValueExpr)
					if !ok {
						continue
					}
					switch key, _ := kv.Key.(*ast.Ident); {
					case key != nil && (key.Name == "Code" || key.Name == "code"):
						codeExpr = kv.Value
					case key != nil && key.Name == "Status":
						statusExpr = kv.Value
					}
				}
				if codeExpr != nil {
					add(v, codeExpr, statusExpr)
				}
			case *ast.AssignStmt:
				if len(v.Lhs) != len(v.Rhs) || len(v.Lhs) < 2 {
					return true
				}
				var codeExpr, statusExpr ast.Expr
				for i, l := range v.Lhs {
					if sel, ok := l.(*ast.SelectorExpr); ok {
						switch sel.Sel.Name {
						case "Code":
							codeExpr = v.Rhs[i]
						case "Status":
							statusExpr = v.Rhs[i]
						}
					}
				}
				if codeExpr != nil && statusExpr != nil {
					add(v, codeExpr, statusExpr)
				}
			}
			return true
		})
	}
	return sites
}

// Every place that makes an error with a code of its own uses a code of the table, and the status that
// the table gives it. A sequence of steps that fails is the one exception, and it does not name a status:
// it answers with the status of the step.
func TestTheErrorsThatAreMadeAgreeWithTheTable(t *testing.T) {
	fset, files := sourceFiles(t)
	sites := errorSites(t, fset, files, httpStatuses(t), engineCodes(t, files))
	if len(sites) < 100 {
		t.Fatalf("only %d sites were found", len(sites))
	}
	for _, s := range sites {
		e, ok := errorsByCode[s.code]
		switch {
		case !ok:
			t.Errorf("%s: the code %q is not in the error table", s.where, s.code)
		case s.status != 0 && s.status != e.Status:
			t.Errorf("%s: %s is sent with %d, and the table says %d", s.where, s.code, s.status, e.Status)
		}
	}
}

// A row that nothing in the sources can produce is a code of the past.
func TestEveryCodeOfTheTableIsMadeSomewhere(t *testing.T) {
	_, files := sourceFiles(t)
	literals := map[string]bool{}
	for name, f := range files {
		if name == "internal/api/errors_table.go" {
			continue
		}
		ast.Inspect(f, func(n ast.Node) bool {
			if lit, ok := n.(*ast.BasicLit); ok && lit.Kind == token.STRING {
				if s, err := strconv.Unquote(lit.Value); err == nil {
					literals[s] = true
				}
			}
			return true
		})
	}
	for _, e := range errorTable {
		if !literals[e.Code] {
			t.Errorf("%s: nothing in the sources makes it", e.Code)
		}
	}
}
