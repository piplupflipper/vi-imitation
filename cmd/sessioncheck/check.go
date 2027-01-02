package main

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
)

// loaders は、対象の client を読み込む Editor のメソッドである。読み込んでいる client に依存する呼び出しに数えない。
// withView と eachView に渡す関数の中は、対象を読み込んだ後に動くので調べない。
var loaders = map[string]bool{"withView": true, "eachView": true, "useClient": true, "switchView": true}

// loadedFields は、読み込んでいる client を指す Editor のフィールドである。
var loadedFields = map[string]bool{"viewFields": true, "view": true}

// mix は、session のメソッドが、読み込んでいる client に依存する処理を使う 1 件である。
type mix struct {
	method string // session のメソッドの名前
	uses   string // 呼ぶ関数（Editor.handleResult の形）か、直に読む Editor のフィールド（Editor.cur の形）
}

// found は、検出した mix と、読み込んでいる client を読むところまでの呼び出しの道筋である。
type found struct {
	mix
	path string
}

// source は、型を付けた 1 つのパッケージである。
type source struct {
	files []*ast.File
	info  *types.Info
	pkg   *types.Package
}

// listed は、go list -json の出力のうち、型を付けるのに使う部分である。
type listed struct {
	ImportPath, Dir, Export string
	GoFiles                 []string
	ImportMap               map[string]string
	DepOnly                 bool
}

// load は、リポジトリのルート root のパッケージ pattern を、テストのファイルを除いて読み、型を付ける。
// import するパッケージの型は、go list -export がビルドキャッシュに置く情報から読む。
func load(root, pattern string) (*source, error) {
	cmd := exec.Command("go", "list", "-deps", "-export", "-json=ImportPath,Dir,Export,GoFiles,ImportMap,DepOnly", pattern) //nolint:gosec // 引数は、呼び出し側が固定したパッケージである
	cmd.Dir, cmd.Stderr = root, os.Stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("go list %s: %w", pattern, err)
	}
	all := map[string]*listed{}
	var target *listed
	for dec := json.NewDecoder(strings.NewReader(string(out))); ; {
		p := &listed{}
		if err := dec.Decode(p); errors.Is(err, io.EOF) {
			break
		} else if err != nil {
			return nil, err
		}
		all[p.ImportPath] = p
		if !p.DepOnly {
			target = p
		}
	}
	if target == nil {
		return nil, fmt.Errorf("パッケージ %s が無い", pattern)
	}
	fset := token.NewFileSet()
	var files []*ast.File
	for _, name := range target.GoFiles {
		f, err := parser.ParseFile(fset, filepath.Join(target.Dir, name), nil, parser.SkipObjectResolution)
		if err != nil {
			return nil, err
		}
		files = append(files, f)
	}
	imp := importer.ForCompiler(fset, "gc", func(path string) (io.ReadCloser, error) {
		p := all[cmp.Or(target.ImportMap[path], path)]
		if p == nil || p.Export == "" {
			return nil, fmt.Errorf("%s の型の情報が無い", path)
		}
		return os.Open(p.Export)
	})
	return typed(fset, target.ImportPath, files, imp)
}

// typed は、files を 1 つのパッケージ path として型を付ける。
func typed(fset *token.FileSet, path string, files []*ast.File, imp types.Importer) (*source, error) {
	info := &types.Info{Selections: map[*ast.SelectorExpr]*types.Selection{}, Uses: map[*ast.Ident]types.Object{}, Defs: map[*ast.Ident]types.Object{}}
	conf := types.Config{Importer: imp}
	pkg, err := conf.Check(path, fset, files, info)
	if err != nil {
		return nil, err
	}
	return &source{files: files, info: info, pkg: pkg}, nil
}

// funcUse は、1 つの関数の本体が使うものである。
type funcUse struct {
	calls []*types.Func // 呼ぶか、値として使う、同じパッケージの関数とメソッド。出てくる順で、重なりは無い
	reads []string      // 読み込んでいる client を通して直に読むもの（Editor.cur の形）
}

// check は、受け手が session のメソッドのうち、読み込んでいる client に依存する処理を使うものを、メソッドと使うものの名前の順に返す。
// 依存するのは、Editor の loadedFields を読む関数と、その関数を（何段でも）呼ぶ関数である。
// session のメソッドは、対象の client が呼び出し側で決まるので、その先へは辿らない。そのメソッド自身を別の件として調べる。
func check(src *source) []found {
	uses := map[*types.Func]*funcUse{}
	var sessions []*types.Func
	for _, f := range src.files {
		for _, d := range f.Decls {
			fd, ok := d.(*ast.FuncDecl)
			if !ok || fd.Body == nil {
				continue
			}
			fn, ok := src.info.Defs[fd.Name].(*types.Func)
			if !ok {
				continue
			}
			uses[fn] = src.usesOf(fd.Body)
			if recvName(fn) == "session" {
				sessions = append(sessions, fn)
			}
		}
	}
	paths := map[*types.Func]string{}
	var out []found
	for _, fn := range sessions {
		for _, r := range uses[fn].reads {
			out = append(out, found{mix{fn.Name(), r}, r})
		}
		for _, callee := range uses[fn].calls {
			if _, ok := paths[callee]; !ok {
				paths[callee] = pathToRead(uses, callee)
			}
			if p := paths[callee]; p != "" {
				out = append(out, found{mix{fn.Name(), funcName(callee)}, p})
			}
		}
	}
	slices.SortFunc(out, func(a, b found) int { return cmp.Or(cmp.Compare(a.method, b.method), cmp.Compare(a.uses, b.uses)) })
	return out
}

// usesOf は、関数の本体 body が使うものを返す。goroutine とタイマーに渡す関数の中も含む。後で動くときに読み込んでいる client は、
// session の対象とは限らないためである。
func (src *source) usesOf(body ast.Node) *funcUse {
	u := &funcUse{}
	skip := map[ast.Node]bool{}
	ast.Inspect(body, func(n ast.Node) bool {
		if skip[n] {
			return false
		}
		switch n := n.(type) {
		case *ast.CallExpr:
			if s, ok := n.Fun.(*ast.SelectorExpr); ok && src.isLoader(src.info.Uses[s.Sel]) {
				for _, a := range n.Args {
					if lit, ok := a.(*ast.FuncLit); ok {
						skip[lit] = true
					}
				}
			}
		case *ast.SelectorExpr:
			if src.readsLoaded(src.info.Selections[n]) && !slices.Contains(u.reads, "Editor."+n.Sel.Name) {
				u.reads = append(u.reads, "Editor."+n.Sel.Name)
			}
		case *ast.Ident:
			f, ok := src.info.Uses[n].(*types.Func)
			if ok && f.Pkg() == src.pkg && !src.isLoader(f) && recvName(f) != "session" && !slices.Contains(u.calls, f) {
				u.calls = append(u.calls, f)
			}
		}
		return true
	})
	return u
}

// readsLoaded は、選択子 s が、Editor の loadedFields を通るか、そのフィールドを指すかを返す。
// 埋め込みで昇格したフィールドとメソッド（Editor の変数 e の e.cur）も、途中の埋め込みのフィールドを通る。
func (src *source) readsLoaded(s *types.Selection) bool {
	if s == nil {
		return false
	}
	steps := s.Index()
	if s.Kind() != types.FieldVal {
		steps = steps[:len(steps)-1] // 最後はメソッドの番号である
	}
	t := s.Recv()
	for _, i := range steps {
		if p, ok := t.Underlying().(*types.Pointer); ok {
			t = p.Elem()
		}
		st, ok := t.Underlying().(*types.Struct)
		if !ok {
			return false
		}
		f := st.Field(i)
		if src.isNamed(t, "Editor") && loadedFields[f.Name()] {
			return true
		}
		t = f.Type()
	}
	return false
}

// isLoader は、o が loaders のメソッドかを返す。
func (src *source) isLoader(o types.Object) bool {
	f, ok := o.(*types.Func)
	return ok && f.Pkg() == src.pkg && recvName(f) == "Editor" && loaders[f.Name()]
}

// isNamed は、t が、調べているパッケージの型 name かを返す。
func (src *source) isNamed(t types.Type, name string) bool {
	n, ok := types.Unalias(t).(*types.Named)
	return ok && n.Obj().Pkg() == src.pkg && n.Obj().Name() == name
}

// pathToRead は、関数 from から、読み込んでいる client を読む関数までの、最も短い呼び出しの道筋を返す。届かなければ空である。
func pathToRead(uses map[*types.Func]*funcUse, from *types.Func) string {
	type step struct {
		fn   *types.Func
		path string
	}
	seen := map[*types.Func]bool{from: true}
	for queue := []step{{from, funcName(from)}}; len(queue) > 0; queue = queue[1:] {
		s := queue[0]
		u := uses[s.fn]
		if u == nil {
			continue // インターフェースのメソッドには本体が無い
		}
		if len(u.reads) > 0 {
			return s.path + " → " + u.reads[0]
		}
		for _, c := range u.calls {
			if !seen[c] {
				seen[c] = true
				queue = append(queue, step{c, s.path + " → " + funcName(c)})
			}
		}
	}
	return ""
}

// recvName は、メソッド f の受け手の型の名前を返す。関数なら空である。
func recvName(f *types.Func) string {
	r := f.Signature().Recv()
	if r == nil {
		return ""
	}
	t := types.Unalias(r.Type())
	if p, ok := t.(*types.Pointer); ok {
		t = types.Unalias(p.Elem())
	}
	if n, ok := t.(*types.Named); ok {
		return n.Obj().Name()
	}
	return ""
}

// funcName は、関数 f の名前を、メソッドなら受け手の型を付けて返す。
func funcName(f *types.Func) string {
	if r := recvName(f); r != "" {
		return r + "." + f.Name()
	}
	return f.Name()
}
