package lang

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

func TestIsCzech(t *testing.T) {
	for _, c := range []struct {
		override, system string
		want             bool
	}{
		{"", "cs_CZ.UTF-8", true}, {"", "cs-CZ", true}, {"", "cs", true}, {"", "cs.UTF-8", true},
		{"", "en_US.UTF-8", false}, {"", "C.UTF-8", false}, {"", "csb_PL", false}, {"", "", false},
		{"en", "cs_CZ.UTF-8", false}, {"CS", "en-US", true}, {"xx", "cs-CZ", true},
	} {
		if got := isCzech(c.override, func() string { return c.system }); got != c.want {
			t.Errorf("%q %q: %v", c.override, c.system, got)
		}
	}
}

var verb = regexp.MustCompile(`%[-+# 0]*[\d.]*[a-zA-Z%]`)

func verbs(s string) []string {
	return slices.DeleteFunc(verb.FindAllString(s, -1), func(v string) bool { return v == "%%" })
}

// literal složí text z řetězců spojených znaménkem plus.
func literal(e ast.Expr) (string, bool) {
	switch e := e.(type) {
	case *ast.BasicLit:
		s, err := strconv.Unquote(e.Value)
		return s, err == nil && e.Kind == token.STRING
	case *ast.BinaryExpr:
		a, okA := literal(e.X)
		b, okB := literal(e.Y)
		return a + b, okA && okB
	}
	return "", false
}

func translation(e ast.Expr) (cs, en string, args []ast.Expr, ok bool) {
	call, isCall := e.(*ast.CallExpr)
	if !isCall || len(call.Args) != 2 {
		return "", "", nil, false
	}
	f, isSelector := call.Fun.(*ast.SelectorExpr)
	if !isSelector || f.Sel.Name != "T" && f.Sel.Name != "NewError" {
		return "", "", nil, false
	}
	if pkg, isIdent := f.X.(*ast.Ident); !isIdent || pkg.Name != "lang" {
		return "", "", nil, false
	}
	cs, okCS := literal(call.Args[0])
	en, okEN := literal(call.Args[1])
	return cs, en, call.Args, okCS && okEN
}

func isFormat(call *ast.CallExpr) bool {
	f, ok := call.Fun.(*ast.SelectorExpr)
	return ok && strings.HasSuffix(f.Sel.Name, "f")
}

// Každý český text musí mít anglické znění a obě musí mít stejné doplňované hodnoty,
// což u skládaných formátů go vet nepozná.
func TestTranslations(t *testing.T) {
	const root = "../.."
	if _, err := os.Stat(filepath.Join(root, "go.mod")); err != nil {
		t.Skip("chybí zdrojový kód")
	}
	const letters = "áčďéěíňóřšťúůýžÁČĎÉĚÍŇÓŘŠŤÚŮÝŽ"
	files := token.NewFileSet()
	count := 0
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return err
		}
		file, err := parser.ParseFile(files, path, nil, parser.SkipObjectResolution)
		if err != nil {
			return err
		}
		translated := map[ast.Expr]bool{}
		ast.Inspect(file, func(n ast.Node) bool {
			if e, isExpr := n.(ast.Expr); isExpr {
				if translated[e] {
					return false
				}
				if s, ok := literal(e); ok && strings.ContainsAny(s, letters) {
					t.Errorf("%s: text bez anglického znění: %.60q", files.Position(n.Pos()), s)
					return false
				}
				if cs, en, args, ok := translation(e); ok {
					count++
					translated[args[0]] = true
					if cs == en || en == "" || strings.ContainsAny(en, letters) {
						t.Errorf("%s: chybí překlad: %.60q", files.Position(n.Pos()), en)
					}
					if !slices.Equal(verbs(cs), verbs(en)) {
						t.Errorf("%s: jiné doplňované hodnoty: %q a %q", files.Position(n.Pos()), verbs(cs), verbs(en))
					}
				}
			}
			if call, isCall := n.(*ast.CallExpr); isCall {
				for i, arg := range call.Args {
					if cs, _, _, ok := translation(arg); ok && (len(verbs(cs)) > 0 || isFormat(call)) && len(verbs(cs)) != len(call.Args)-i-1 {
						t.Errorf("%s: %d hodnot pro %q", files.Position(n.Pos()), len(call.Args)-i-1, cs)
					}
				}
			}
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if count < 50 {
		t.Errorf("test našel jen %d přeložených textů", count)
	}
}
