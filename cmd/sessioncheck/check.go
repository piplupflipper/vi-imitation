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
// withView と eachView に渡す関数の中は、対象を読み込んだ後に動くので調べない。ただし、その中から goroutine かタイマーに渡すものは、
// 元の client へ戻った後に動くので調べる（source.deferred）。
var loaders = map[string]bool{"withView": true, "eachView": true, "useClient": true, "switchView": true}

// loadedFields は、読み込んでいる client（viewFields と view）か、操作中の client（op）を指す Editor のフィールドである。
// どちらも、session の対象の client とは限らない。
var loadedFields = map[string]bool{"viewFields": true, "view": true, "op": true}

// deferrers は、渡した関数を、呼び出しが戻った後に動かす関数の名前である。Editor のメソッドと、フィールドに入れた関数（afterFunc）を含む。
var deferrers = map[string]bool{"later": true, "afterFunc": true, "AfterFunc": true, "afterInLoop": true}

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
	info := &types.Info{
		Selections: map[*ast.SelectorExpr]*types.Selection{}, Uses: map[*ast.Ident]types.Object{}, Defs: map[*ast.Ident]types.Object{},
		Types: map[ast.Expr]types.TypeAndValue{},
	}
	conf := types.Config{Importer: imp}
	pkg, err := conf.Check(path, fset, files, info)
	if err != nil {
		return nil, err
	}
	return &source{files: files, info: info, pkg: pkg}, nil
}

// funcUse は、1 つの関数の本体が使うものである。calls、sessions、reads は、出てくる順に並び、重なりは無い（最初の位置だけを持つ）。
type funcUse struct {
	calls    []call // 呼ぶか、値として使う、同じパッケージの関数とメソッド。session のメソッドは sessions に分ける
	sessions []call // 同じく、session のメソッド
	reads    []read // 読み込んでいる client か操作中の client を、直に読むもの
	// loaded は、session のメソッドが、自分の対象の client を useClient で読み込む位置である。読み込まなければ token.NoPos。
	loaded token.Pos
}

// call は、関数 fn を、位置 pos で使うことを表す。
type call struct {
	fn  *types.Func
	pos token.Pos
}

// read は、name（Editor.cur の形）を、位置 pos で読むことを表す。
type read struct {
	name string
	pos  token.Pos
}

// uses は、パッケージの関数とメソッドごとに、本体が使うものを返す。
func (src *source) uses() map[*types.Func]*funcUse {
	out := map[*types.Func]*funcUse{}
	src.eachFunc(func(fn *types.Func, fd *ast.FuncDecl) { out[fn] = src.usesOf(fd) })
	return out
}

// eachFunc は、本体のある関数とメソッドごとに、f を呼ぶ。
func (src *source) eachFunc(f func(fn *types.Func, fd *ast.FuncDecl)) {
	for _, file := range src.files {
		for _, d := range file.Decls {
			if fd, ok := d.(*ast.FuncDecl); ok && fd.Body != nil {
				if fn, ok := src.info.Defs[fd.Name].(*types.Func); ok {
					f(fn, fd)
				}
			}
		}
	}
}

// check は、受け手が session のメソッドのうち、読み込んでいる client に依存する処理を使うものを、メソッドと使うものの名前の順に返す。
// 依存するのは、Editor の loadedFields を読む関数と、その関数を（何段でも）呼ぶ関数である。
// session のメソッドは、対象の client が呼び出し側で決まるので、その先へは辿らない。そのメソッド自身を別の件として調べる。
func check(src *source) []found {
	uses := src.uses()
	paths := map[*types.Func]string{}
	var out []found
	for fn, u := range uses {
		if recvName(fn) != "session" {
			continue
		}
		for _, r := range u.reads {
			out = append(out, found{mix{fn.Name(), r.name}, r.name})
		}
		for _, c := range u.calls {
			if _, ok := paths[c.fn]; !ok {
				paths[c.fn] = pathToRead(uses, c.fn)
			}
			if p := paths[c.fn]; p != "" {
				out = append(out, found{mix{fn.Name(), funcName(c.fn)}, p})
			}
		}
	}
	slices.SortFunc(out, func(a, b found) int { return cmp.Or(cmp.Compare(a.method, b.method), cmp.Compare(a.uses, b.uses)) })
	return out
}

// usesOf は、関数 fd の本体が使うものを返す。goroutine とタイマーに渡す関数の中も含む。後で動くときに読み込んでいる client は、
// session の対象とは限らないためである。
func (src *source) usesOf(fd *ast.FuncDecl) *funcUse {
	u := &funcUse{loaded: src.loadedFrom(fd)}
	inside := map[ast.Node]bool{} // 対象を読み込んだ後に動く関数
	onCalls := map[*ast.Ident]bool{}
	var visit func(n ast.Node) bool
	visit = func(n ast.Node) bool {
		if inside[n] {
			for _, later := range src.deferred(n) {
				ast.Inspect(later, visit)
			}
			return false
		}
		switch n := n.(type) {
		case *ast.CallExpr:
			if src.isLoader(src.callee(n)) {
				for _, a := range n.Args {
					if lit, ok := a.(*ast.FuncLit); ok {
						inside[lit] = true
					}
				}
				if len(n.Args) > 0 && src.info.Types[n.Args[0]].IsNil() {
					// withView(nil, …) は何も読み込まないので、渡した関数は、読み込んでいる client に働く。
					u.addRead("Editor."+src.callee(n).Name()+"(nil)", n.Pos())
				}
			}
		case *ast.SelectorExpr:
			if src.readsLoaded(src.info.Selections[n]) {
				u.addRead("Editor."+n.Sel.Name, n.Pos())
			}
			if src.isOn(n.X) {
				onCalls[n.Sel] = true // on の結果のメソッドは、checkOn が調べる
			}
		case *ast.Ident:
			f, ok := src.info.Uses[n].(*types.Func)
			if !ok || f.Pkg() != src.pkg || src.isLoader(f) {
				break
			}
			f = f.Origin() // 型引数を持つ型のメソッドは、使う側と宣言で別の値なので、宣言のものにそろえる
			switch {
			case recvName(f) != "session":
				u.calls = addCall(u.calls, f, n.Pos())
			case !onCalls[n]:
				u.sessions = addCall(u.sessions, f, n.Pos())
			}
		}
		return true
	}
	ast.Inspect(fd.Body, visit)
	return u
}

// addCall は、fn が list に無ければ、位置 pos と一緒に足す。
func addCall(list []call, fn *types.Func, pos token.Pos) []call {
	if slices.ContainsFunc(list, func(c call) bool { return c.fn == fn }) {
		return list
	}
	return append(list, call{fn, pos})
}

// addRead は、name が reads に無ければ、位置 pos と一緒に足す。
func (u *funcUse) addRead(name string, pos token.Pos) {
	if !slices.ContainsFunc(u.reads, func(r read) bool { return r.name == name }) {
		u.reads = append(u.reads, read{name, pos})
	}
}

// deferred は、関数 fn の中で、goroutine かタイマーに渡すか、チャネルで送る関数のうち、最も外側のものを返す。
func (src *source) deferred(fn ast.Node) []ast.Node {
	var out []ast.Node
	ast.Inspect(fn, func(n ast.Node) bool {
		var from []ast.Expr
		switch n := n.(type) {
		case *ast.GoStmt:
			from = append([]ast.Expr{n.Call.Fun}, n.Call.Args...)
		case *ast.SendStmt:
			from = []ast.Expr{n.Value}
		case *ast.CallExpr:
			if s, ok := n.Fun.(*ast.SelectorExpr); ok && deferrers[s.Sel.Name] {
				from = n.Args
			}
		}
		found := false
		for _, x := range from {
			if t := src.info.TypeOf(x); t != nil {
				if _, ok := t.Underlying().(*types.Signature); ok {
					out, found = append(out, x), true
				}
			}
		}
		return !found
	})
	return out
}

// loadedFrom は、session のメソッド fd が、本体の最も外側の文で、自分の対象の client を useClient で読み込む位置を返す。
// 引数は、受け手の view か、受け手の view だけを代入した変数である。ほかの関数と、読み込まないメソッドでは token.NoPos を返す。
func (src *source) loadedFrom(fd *ast.FuncDecl) token.Pos {
	if fd.Recv == nil || len(fd.Recv.List[0].Names) == 0 {
		return token.NoPos
	}
	recv := src.info.Defs[fd.Recv.List[0].Names[0]]
	if recv == nil || !src.isNamed(recv.Type(), "session") {
		return token.NoPos
	}
	isView := func(x ast.Expr) bool {
		s, ok := x.(*ast.SelectorExpr)
		if !ok || s.Sel.Name != "view" {
			return false
		}
		id, ok := s.X.(*ast.Ident)
		return ok && src.info.Uses[id] == recv
	}
	views := map[types.Object]bool{}
	for _, s := range fd.Body.List {
		switch s := s.(type) {
		case *ast.AssignStmt:
			if id, ok := s.Lhs[0].(*ast.Ident); ok && s.Tok == token.DEFINE && len(s.Lhs) == 1 && isView(s.Rhs[0]) {
				views[src.info.Defs[id]] = true
			}
		case *ast.ExprStmt:
			c, ok := s.X.(*ast.CallExpr)
			if !ok || !src.isLoader(src.callee(c)) || src.callee(c).Name() != "useClient" {
				continue
			}
			if id, ok := c.Args[0].(*ast.Ident); isView(c.Args[0]) || (ok && views[src.info.Uses[id]]) {
				return c.Pos()
			}
		}
	}
	return token.NoPos
}

// checkOn は、Editor.on が返した session を、対象の client を読み込まないまま、読み込んでいる client に依存する処理に使う箇所を返す。
// on は対象を読み込まないので、呼ぶ session のメソッドが、allowed にある処理を使っていても、そこでは対象がそろわない。
// 呼んだメソッドが、自分で対象を読み込む（funcUse.loaded）なら、その後で使うものは数えない。読み込んでいる client を返す here は除く。
// on の結果は、メソッドをその場で呼ぶことにだけ使える。変数に入れるか、関数に渡すと、呼ぶ先を調べられないので、それも返す。
func checkOn(src *source) []string {
	uses := src.uses()
	var out []string
	src.eachFunc(func(fn *types.Func, fd *ast.FuncDecl) {
		if funcName(fn) == "Editor.here" {
			return
		}
		called := map[ast.Expr]bool{}
		ast.Inspect(fd.Body, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.SelectorExpr:
				if !src.isOn(n.X) {
					break
				}
				called[n.X] = true
				m, ok := src.info.Uses[n.Sel].(*types.Func)
				if !ok {
					break // 対象の client のフィールド
				}
				if p := pathUnloaded(uses, m.Origin()); p != "" {
					out = append(out, fmt.Sprintf("%s が、on の対象の client を読み込まずに、読み込んでいる client に依存する処理を使う: %s", funcName(fn), p))
				}
			case *ast.CallExpr:
				if src.isOn(n) && !called[n] {
					out = append(out, funcName(fn)+" が、on の結果を、メソッドを呼ぶほかのことに使う: withView を使う")
				}
			}
			return true
		})
	})
	slices.Sort(out)
	return out
}

// pathUnloaded は、session のメソッド from から、対象の client を読み込む前に、読み込んでいる client を読むところまでの、
// 最も短い呼び出しの道筋を返す。届かなければ空である。check と違い、session のメソッドの先へも辿る。
func pathUnloaded(uses map[*types.Func]*funcUse, from *types.Func) string {
	if recvName(from) != "session" {
		return pathToRead(uses, from)
	}
	return walk(uses, from, func(u *funcUse, path string, next func(*types.Func)) string {
		before := func(pos token.Pos) bool { return u.loaded == token.NoPos || pos < u.loaded }
		for _, r := range u.reads {
			if before(r.pos) {
				return path + " → " + r.name
			}
		}
		for _, c := range u.calls {
			if before(c.pos) {
				if p := pathToRead(uses, c.fn); p != "" {
					return path + " → " + p
				}
			}
		}
		for _, c := range u.sessions {
			if before(c.pos) {
				next(c.fn)
			}
		}
		return ""
	})
}

// callee は、c が呼ぶメソッドか関数を返す。関数の値の呼び出しなら nil を返す。
func (src *source) callee(c *ast.CallExpr) *types.Func {
	var id *ast.Ident
	switch f := c.Fun.(type) {
	case *ast.Ident:
		id = f
	case *ast.SelectorExpr:
		id = f.Sel
	default:
		return nil
	}
	fn, _ := src.info.Uses[id].(*types.Func)
	return fn
}

// isOn は、x が Editor.on の呼び出しかを返す。
func (src *source) isOn(x ast.Expr) bool {
	c, ok := x.(*ast.CallExpr)
	if !ok {
		return false
	}
	f := src.callee(c)
	return f != nil && f.Pkg() == src.pkg && funcName(f) == "Editor.on"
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

// isLoader は、f が loaders のメソッドかを返す。
func (src *source) isLoader(f *types.Func) bool {
	return f != nil && f.Pkg() == src.pkg && recvName(f) == "Editor" && loaders[f.Name()]
}

// isNamed は、t が、調べているパッケージの型 name かを返す。
func (src *source) isNamed(t types.Type, name string) bool {
	n, ok := types.Unalias(t).(*types.Named)
	return ok && n.Obj().Pkg() == src.pkg && n.Obj().Name() == name
}

// pathToRead は、関数 from から、読み込んでいる client を読む関数までの、最も短い呼び出しの道筋を返す。届かなければ空である。
func pathToRead(uses map[*types.Func]*funcUse, from *types.Func) string {
	return walk(uses, from, func(u *funcUse, path string, next func(*types.Func)) string {
		if len(u.reads) > 0 {
			return path + " → " + u.reads[0].name
		}
		for _, c := range u.calls {
			next(c.fn)
		}
		return ""
	})
}

// walk は、関数 from から、呼び出しを近い順に辿る。visit は、関数が使うもの u と、そこまでの道筋 path を受け、続けて辿る関数を next に渡す。
// visit が空でない文字列を返したら、辿るのをやめてそれを返す。
func walk(uses map[*types.Func]*funcUse, from *types.Func, visit func(u *funcUse, path string, next func(*types.Func)) string) string {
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
		if p := visit(u, s.path, func(fn *types.Func) {
			if !seen[fn] {
				seen[fn] = true
				queue = append(queue, step{fn, s.path + " → " + funcName(fn)})
			}
		}); p != "" {
			return p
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
