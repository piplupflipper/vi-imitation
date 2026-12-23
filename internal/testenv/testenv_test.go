package testenv

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

const (
	// root は、このパッケージのテストから見たリポジトリのルートである。
	root   = "../.."
	module = "github.com/piplupflipper/vi-imitation"
)

// pkg は、リポジトリの 1 つのディレクトリのソースから読んだものである。
type pkg struct {
	imports     []string // テストでないファイルの import
	testImports []string // テストのファイルの import
	hasTest     bool
	buildsMain  bool // テストのファイルに、本体のパッケージ（cmd/vi-imitation）を指す文字列がある
	callsRun    bool // TestMain が testenv.Run を呼ぶ
}

// 本体か server を動かせるテストのパッケージは、TestMain で Run を呼ぶ。
// 動かせるとみなすのは、internal/editor を（間接にでも）import するものと、本体のパッケージを go build するものである。
// 落ちたら、そのパッケージの TestMain で、m.Run の代わりに testenv.Run を呼ぶ。
func TestPackagesUseRun(t *testing.T) {
	pkgs := loadPackages(t)
	var need []string
	for name, p := range pkgs {
		runs := p.buildsMain || reaches(pkgs, append(p.testImports, name), module+"/internal/editor")
		if !p.hasTest || !runs {
			continue
		}
		need = append(need, name)
		if !p.callsRun {
			t.Errorf("%s: 本体か server を動かせるのに、TestMain が testenv.Run を呼んでいない。テストが利用者の state.json に書きうる", name)
		}
	}
	// 読み方の誤りで対象が空になっても気づけるように、必ず対象になるものを確かめる。
	for _, want := range []string{"cmd/vi-imitation", "cmd/vi-imitation-ext-git", "internal/editor", "internal/server"} {
		if !slices.Contains(need, module+"/"+want) {
			t.Errorf("%s が対象に入っていない（対象: %v）", want, need)
		}
	}
}

// reaches は、from のどれかから、テストでないファイルの import をたどって target に届くかを返す。
func reaches(pkgs map[string]*pkg, from []string, target string) bool {
	seen := map[string]bool{}
	for len(from) > 0 {
		name := from[len(from)-1]
		from = from[:len(from)-1]
		if name == target {
			return true
		}
		if p := pkgs[name]; p != nil && !seen[name] {
			seen[name] = true
			from = append(from, p.imports...)
		}
	}
	return false
}

// loadPackages は、リポジトリのすべてのパッケージを、import のパスをキーにして返す。
// go list でなくソースを直接読むのは、go test のキャッシュが、読んだファイルの変更を見て無効になるようにするためである。
func loadPackages(t *testing.T) map[string]*pkg {
	t.Helper()
	pkgs := map[string]*pkg{}
	fset := token.NewFileSet()
	err := filepath.WalkDir(root, func(file string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if n := d.Name(); file != root && (strings.HasPrefix(n, ".") || n == "testdata" || n == "bin" || n == "dist") {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(file, ".go") {
			return nil
		}
		rel, err := filepath.Rel(root, filepath.Dir(file))
		if err != nil {
			return err
		}
		name := path.Join(module, filepath.ToSlash(rel))
		p := pkgs[name]
		if p == nil {
			p = &pkg{}
			pkgs[name] = p
		}
		isTest := strings.HasSuffix(file, "_test.go")
		mode := parser.ImportsOnly
		if isTest {
			mode = parser.SkipObjectResolution
		}
		f, err := parser.ParseFile(fset, file, nil, mode)
		if err != nil {
			return err
		}
		for _, im := range f.Imports {
			s, err := strconv.Unquote(im.Path.Value)
			if err != nil {
				return err
			}
			if isTest {
				p.testImports = append(p.testImports, s)
			} else {
				p.imports = append(p.imports, s)
			}
		}
		if isTest {
			p.hasTest = true
			p.scanTest(f, rel)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return pkgs
}

// scanTest は、テストのファイル f から、buildsMain と callsRun を読む。dir は、f のディレクトリのリポジトリのルートからのパスである。
func (p *pkg) scanTest(f *ast.File, dir string) {
	ast.Inspect(f, func(n ast.Node) bool {
		if lit, ok := n.(*ast.BasicLit); ok && lit.Kind == token.STRING {
			s, err := strconv.Unquote(lit.Value)
			if err == nil && strings.HasPrefix(s, ".") && path.Join(filepath.ToSlash(dir), s) == "cmd/vi-imitation" {
				p.buildsMain = true
			}
		}
		fn, ok := n.(*ast.FuncDecl)
		if !ok || fn.Name.Name != "TestMain" || fn.Recv != nil {
			return true
		}
		ast.Inspect(fn, func(n ast.Node) bool {
			if sel, ok := n.(*ast.SelectorExpr); ok && sel.Sel.Name == "Run" {
				if x, ok := sel.X.(*ast.Ident); ok && x.Name == "testenv" {
					p.callsRun = true
				}
			}
			return true
		})
		return true
	})
}

// isolate は、XDG の 3 つの置き場を渡したディレクトリの下へ向け、go と mise の場所は、差し替える前の場所に固定する。
// 利用者が既に決めている値は変えない。
func TestIsolate(t *testing.T) {
	old := stateHome
	t.Cleanup(func() { stateHome = old })
	t.Setenv("HOME", "/home/u")
	t.Setenv("XDG_CONFIG_HOME", "/x/config")
	t.Setenv("XDG_DATA_HOME", "")
	t.Setenv("XDG_STATE_HOME", "rel")
	t.Setenv("GOENV", "off")
	t.Setenv("MISE_CONFIG_DIR", "")
	t.Setenv("MISE_DATA_DIR", "")
	t.Setenv("MISE_STATE_DIR", "")

	dir := t.TempDir()
	if err := isolate(dir); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{
		"XDG_CONFIG_HOME": filepath.Join(dir, ".config"),
		"XDG_DATA_HOME":   filepath.Join(dir, "share"),
		"XDG_STATE_HOME":  filepath.Join(dir, "state"),
		"GOENV":           "off",
		"MISE_CONFIG_DIR": "/x/config/mise",
		"MISE_DATA_DIR":   "/home/u/.local/share/mise",
		"MISE_STATE_DIR":  "/home/u/.local/state/mise",
	} {
		if got := os.Getenv(name); got != want {
			t.Errorf("%s = %q, want %q", name, got, want)
		}
	}
	if got, want := StateHome(), filepath.Join(dir, "state"); got != want {
		t.Errorf("StateHome() = %q, want %q", got, want)
	}
}
