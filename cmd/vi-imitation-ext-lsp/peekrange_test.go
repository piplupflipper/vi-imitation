package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/piplupflipper/vi-imitation/ext"
)

// peekText は、デコレーターの付いたクラスの定義を持つ文書である。定義の最後の行に、UTF-16 とバイトで長さの違う文字を置く。
const peekText = "import x\n@deco\nclass TARGET:\n    a = 1\n    日𝄞b = 2\n\nafter"

// 移動の操作の「ポップアップで見る」は、LocationLink の targetRange を本体の位置に変換して、editor/open の peekRange に付ける。
// 位置（カーソルの移動先）は、定義の名前のままである。範囲の終わりが次の行の先頭なら、その位置のまま渡す（行を除くのは本体）。
// 再生中（sync）の応答の open にも付ける。移る操作（peek でない）には付けない。
//
// req: FR-513
func TestPeekRange(t *testing.T) {
	invoke := func(h *host, op ext.Operation, args string, sync bool) *ext.EditorOpenParams {
		h.t.Helper()
		res := h.invoke(ext.ProviderInvokeParams{
			Operation: op, Buffer: 1, Version: h.vers[1], Cursor: pos(0, 0), Args: json.RawMessage(args), Sync: sync,
		})
		if !res.OK {
			h.t.Fatalf("%s: ok = false", op)
		}
		if sync {
			return res.Open
		}
		o := receive(h.t, h.opens, "editor/open")
		return &o
	}
	check := func(t *testing.T, what string, o *ext.EditorOpenParams, want *ext.Range) {
		t.Helper()
		if o == nil || o.Position == nil || *o.Position != pos(2, len("class ")) {
			t.Fatalf("%s: open = %+v, want the name of the class", what, o)
		}
		if (o.PeekRange == nil) != (want == nil) || (want != nil && *o.PeekRange != *want) {
			t.Errorf("%s: peekRange = %+v, want %+v", what, o.PeekRange, want)
		}
	}
	const peek = `{"peek":true}`
	for _, tt := range []struct {
		name string
		end  string
		want ext.Position
	}{
		// "    日𝄞b = 2" は、UTF-16 で 12、バイトで 16 である。
		{"行の終わり", `{"line":4,"character":12}`, pos(4, 16)},
		{"次の行の先頭", `{"line":5,"character":0}`, pos(5, 0)},
		{"ファイルの末尾の後", `{"line":99,"character":0}`, pos(6, len("after"))},
	} {
		t.Run(tt.name, func(t *testing.T) {
			h := startHost(t, hostOptions{maxRestarts: -1, args: []string{
				"-links", "-targetrange", `{"start":{"line":1,"character":0},"end":` + tt.end + `}`,
			}})
			h.open(1, "a.go", peekText)
			h.diagnosticsAt(1, 1)
			want := &ext.Range{Start: pos(1, 0), End: tt.want}
			for _, op := range []ext.Operation{ext.OpDefinition, ext.OpImplementation, ext.OpTypeDefinition} {
				check(t, string(op), invoke(h, op, peek, false), want)
			}
			check(t, "sync", invoke(h, ext.OpDefinition, peek, true), want)
			check(t, "移る操作", invoke(h, ext.OpDefinition, "", false), nil)
			check(t, "移る操作の sync", invoke(h, ext.OpDefinition, "", true), nil)
		})
	}
	// Location の範囲と、targetSelectionRange と等しい 1 行の targetRange（fakels の -links の既定）は、名前の部分だけのことがあるので渡さない。
	for name, args := range map[string][]string{"Location": nil, "名前だけの targetRange": {"-links"}} {
		t.Run(name, func(t *testing.T) {
			h := startHost(t, hostOptions{maxRestarts: -1, args: args})
			h.open(1, "a.go", peekText)
			h.diagnosticsAt(1, 1)
			check(t, "peek", invoke(h, ext.OpDefinition, peek, false), nil)
			check(t, "sync", invoke(h, ext.OpDefinition, peek, true), nil)
		})
	}
}

// 定義の全体の範囲は、LocationLink の targetRange から決める。targetSelectionRange と等しく 1 行に収まるものは、
// 名前の部分だけの範囲とみなして使わない。
//
// req: FR-513
func TestLocationDefinition(t *testing.T) {
	rg := func(sl, sc, el, ec int) *lspRange {
		return &lspRange{Start: lspPosition{Line: sl, Character: sc}, End: lspPosition{Line: el, Character: ec}}
	}
	for _, tt := range []struct {
		name        string
		target, sel *lspRange
		found       bool
	}{
		{"等しい 1 行（lua-language-server の definition、ty の仮引数）", rg(7, 15, 7, 18), rg(7, 15, 7, 18), false},
		{"等しい複数行（lua-language-server の typeDefinition、ty のモジュール）", rg(7, 6, 13, 3), rg(7, 6, 13, 3), true},
		{"等しくない 1 行（MAX = 100）", rg(3, 0, 3, 9), rg(3, 0, 3, 3), true},
		{"targetSelectionRange なし", rg(3, 0, 3, 9), nil, true},
		{"targetRange なし", nil, rg(3, 0, 3, 3), false},
	} {
		l := location{TargetURI: "file:///a", TargetRange: tt.target, TargetSelectionRange: tt.sel}
		switch got := l.definition(); {
		case !tt.found && got != nil:
			t.Errorf("%s: definition = %+v, want nil", tt.name, *got)
		case tt.found && (got == nil || *got != *tt.target):
			t.Errorf("%s: definition = %+v, want %+v", tt.name, got, *tt.target)
		}
	}
	if got := (&location{URI: "file:///a", Range: rg(3, 0, 5, 0)}).definition(); got != nil {
		t.Errorf("Location: definition = %+v, want nil", *got)
	}
}

// 問い合わせた文書と別の文書の定義の範囲は、送った後に編集されていれば使わない。どの版の範囲かが分からないためである。
// 開いていないファイルの範囲は、ファイルの行で変換する。読めないファイルの範囲は使わない。
//
// req: FR-513
func TestPeekRangeStale(t *testing.T) {
	dir := t.TempDir()
	closed := filepath.Join(dir, "closed.py")
	if err := os.WriteFile(closed, []byte("𝄞\nclass A:\n    日\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	doc := func(id ext.BufferID, path string, versions ...ext.Version) *document {
		d := &document{buffer: id, path: path, uri: pathToURI(path)}
		for _, v := range versions {
			d.history = append(d.history, snapshot{version: v, lines: lines{"", "class A:", "    日"}})
		}
		return d
	}
	c := &client{docs: map[ext.BufferID]*document{1: doc(1, "/m/a.py", 5), 2: doc(2, "/m/b.py", 7)}}
	r := &request{c: c, enc: encUTF16, buffer: 1, version: 5, path: "/m/a.py", lines: c.docs[1].current().lines, sent: c.versions()}
	def := &lspRange{Start: lspPosition{Line: 1}, End: lspPosition{Line: 2, Character: 5}}
	at := lspPosition{Line: 1, Character: 6}
	check := func(what, path string, want bool) {
		t.Helper()
		got := c.resolve(r, path, at, def).def
		if (got != nil) != want || (want && *got != ext.Range{Start: pos(1, 0), End: pos(2, 7)}) {
			t.Errorf("%s: def = %+v, want found %v", what, got, want)
		}
	}
	check("問い合わせた文書", "/m/a.py", true)
	check("別の文書", "/m/b.py", true)
	check("開いていないファイル", closed, true)
	check("読めないファイル", filepath.Join(dir, "missing.py"), false)

	// 応答が届く前に、別の文書が編集され、もう 1 つの文書が開かれた。
	c.docs[2] = doc(2, "/m/b.py", 7, 8)
	c.docs[3] = doc(3, "/m/c.py", 1)
	check("編集された別の文書", "/m/b.py", false)
	check("送った後に開いた文書", "/m/c.py", false)
	// 問い合わせた文書の編集は、付けた版の番号で本体が見分ける。
	c.docs[1] = doc(1, "/m/a.py", 5, 6)
	check("編集された問い合わせた文書", "/m/a.py", true)
	if v := c.resolve(r, "/m/a.py", at, def).open.Version; v == nil || *v != 5 {
		t.Errorf("version = %v, want 5", v)
	}
}
