package api

import (
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/newfoundcodes/surfmonkey/internal/browser"
	"github.com/newfoundcodes/surfmonkey/internal/config"
)

// The error table is the one place where a code is defined. These tests hold everything else to it: the
// code of the engine, the code that makes the answers, the catalogue the server serves in three shapes,
// the files that are committed from it and the pages of the documentation that name a code.
// repoFile is a path in the repository, from the directory of this package.
func repoFile(parts ...string) string {
	return filepath.Join(append([]string{"..", ".."}, parts...)...)
}

func fileExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

// sourceFiles parses the Go files of the server, without its tests.
func sourceFiles(t *testing.T) (*token.FileSet, map[string]*ast.File) {
	t.Helper()
	fset := token.NewFileSet()
	files := map[string]*ast.File{}
	for _, dir := range []string{"internal", "cmd"} {
		err := filepath.WalkDir(repoFile(dir), func(p string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
				return err
			}
			f, err := parser.ParseFile(fset, p, nil, 0)
			if err != nil {
				return err
			}
			rel, _ := filepath.Rel(repoFile(), p)
			files[filepath.ToSlash(rel)] = f
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if len(files) < 100 {
		t.Fatalf("only %d source files were found", len(files))
	}
	return fset, files
}

// engineCodes returns the Code constants of the browser package: name to code.
func engineCodes(t *testing.T, files map[string]*ast.File) map[string]string {
	t.Helper()
	out := map[string]string{}
	for name, f := range files {
		if !strings.HasPrefix(name, "internal/browser/") {
			continue
		}
		ast.Inspect(f, func(n ast.Node) bool {
			vs, ok := n.(*ast.ValueSpec)
			if !ok || len(vs.Names) != 1 || len(vs.Values) != 1 || !strings.HasPrefix(vs.Names[0].Name, "Code") {
				return true
			}
			if lit, ok := vs.Values[0].(*ast.BasicLit); ok && lit.Kind == token.STRING {
				out[vs.Names[0].Name], _ = strconv.Unquote(lit.Value)
			}
			return true
		})
	}
	if len(out) < 10 {
		t.Fatalf("the codes of the engine were not found: %v", out)
	}
	return out
}

func TestTheErrorTableIsWellFormed(t *testing.T) {
	codeRE := regexp.MustCompile(`^[a-z][a-z0-9]*(_[a-z0-9]+)*$`)
	seen := map[string]bool{}
	for _, e := range errorTable {
		if !codeRE.MatchString(e.Code) {
			t.Errorf("%q is not a code in lower snake case", e.Code)
		}
		if seen[e.Code] {
			t.Errorf("%s: defined twice", e.Code)
		}
		seen[e.Code] = true
		if e.Status < 400 || e.Status > 599 || (http.StatusText(e.Status) == "" && e.Status != 499) {
			t.Errorf("%s: %d is not an error status", e.Code, e.Status)
		}
		switch e.Retry {
		case retryNo, retryYes, retryMaybe, retryLater:
		default:
			t.Errorf("%s: retry advice %q is none of no, yes, maybe and later", e.Code, e.Retry)
		}
		for what, text := range map[string]string{"description": e.Description, "action": e.Action} {
			if text == "" || !strings.HasSuffix(text, ".") {
				t.Errorf("%s: the %s is empty or does not end with a full stop: %q", e.Code, what, text)
			}
		}
		if !strings.HasPrefix(e.Runbook, "/") || strings.Contains(e.Runbook, "://") {
			t.Errorf("%s: the runbook %q is not a path of the documentation", e.Code, e.Runbook)
		}
	}
	if len(errorsByCode) != len(errorTable) {
		t.Errorf("the index has %d codes, the table %d", len(errorsByCode), len(errorTable))
	}
}

// Every code of the engine has one status, and the engine and the table agree on it.
func TestEveryEngineCodeIsInTheTableWithItsStatus(t *testing.T) {
	_, files := sourceFiles(t)
	for name, code := range engineCodes(t, files) {
		e, ok := errorsByCode[code]
		if !ok {
			t.Errorf("browser.%s (%s) is not in the error table", name, code)
			continue
		}
		if got := (&browser.Error{Code: code}).HTTPStatus(); got != e.Status {
			t.Errorf("browser.%s (%s): the engine answers %d, the table says %d", name, code, got, e.Status)
		}
	}
}

// The catalogue is the same wherever it is served or kept: the endpoint, the OpenAPI document, the
// reference bundle that the documentation is generated from and the two files that are committed.
func TestTheCatalogueIsTheSameEverywhere(t *testing.T) {
	cfg := config.Default()
	cfg.DataDir = t.TempDir()
	cfg.Jobs.Enabled = false
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	eng, err := browser.New(browser.Options{Browser: cfg.Browser, Limits: cfg.Limits, Sessions: cfg.Sessions, Logger: quiet})
	if err != nil {
		t.Fatal(err)
	}
	srv, err := New(Options{Config: cfg, Engine: eng, Logger: quiet})
	if err != nil {
		t.Fatal(err)
	}
	shutDownAtEnd(t, srv)
	want := errorCatalogue()
	if len(want) != len(errorTable) {
		t.Fatalf("the catalogue has %d codes, the table %d", len(want), len(errorTable))
	}
	check := func(where string, got []ErrorCodeInfo) {
		t.Helper()
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s: the catalogue differs from the table (%d codes against %d); regenerate with make openapi", where, len(got), len(want))
		}
	}

	rec := do(t, srv.Handler(), "GET", "/api/v1/reference/error-codes", "", nil)
	var served ErrorCodesResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &served); err != nil {
		t.Fatal(err)
	}
	check("GET /api/v1/reference/error-codes", served.Codes)
	check("the reference bundle", srv.Reference().ErrorCodes)

	var spec map[string]json.RawMessage
	if err := json.Unmarshal(srv.SpecJSON(), &spec); err != nil {
		t.Fatal(err)
	}
	var inSpec []ErrorCodeInfo
	if err := json.Unmarshal(spec["x-surfmonkey-error-codes"], &inSpec); err != nil {
		t.Fatalf("x-surfmonkey-error-codes: %v", err)
	}
	check("x-surfmonkey-error-codes of the OpenAPI document", inSpec)

	for _, c := range []struct {
		file, what string
		pick       func([]byte) ([]ErrorCodeInfo, error)
	}{
		{"openapi.json", "x-surfmonkey-error-codes of docs/public/openapi.json", func(b []byte) ([]ErrorCodeInfo, error) {
			var doc map[string]json.RawMessage
			if err := json.Unmarshal(b, &doc); err != nil {
				return nil, err
			}
			var codes []ErrorCodeInfo
			return codes, json.Unmarshal(doc["x-surfmonkey-error-codes"], &codes)
		}},
		{"reference.json", "errorCodes of docs/public/reference.json", func(b []byte) ([]ErrorCodeInfo, error) {
			var doc struct {
				ErrorCodes []ErrorCodeInfo `json:"errorCodes"`
			}
			return doc.ErrorCodes, json.Unmarshal(b, &doc)
		}},
	} {
		data, err := os.ReadFile(repoFile("docs", "public", c.file))
		if err != nil {
			t.Logf("%s is not in this checkout", c.file)
			continue
		}
		codes, err := c.pick(data)
		if err != nil {
			t.Fatalf("%s: %v", c.what, err)
		}
		check(c.what, codes)
	}
}
