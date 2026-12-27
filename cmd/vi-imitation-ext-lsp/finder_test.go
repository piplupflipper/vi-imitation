package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/ext/listtext"
)

// TestReferencesFinder は、参照の一覧が、候補が 2 つ以上ならファインダーで開き（10 件を超えても全部を項目にする）、
// 入力の行の中身で絞り込み、選んだ項目の場所へ、ポップアップを閉じてから移ることを確かめる。
// 項目は「根からのパス:行:列: 行の中身」で、プレビューとファイルのアイコンのためのパスを持つ。
//
// req: FR-418
func TestReferencesFinder(t *testing.T) {
	h := startHost(t, hostOptions{maxRestarts: -1})
	var lines []string
	for i := range 11 {
		lines = append(lines, fmt.Sprintf("a%d := TARGET", i))
	}
	h.open(1, "a.go", strings.Join(lines, "\n"))
	h.diagnosticsAt(1, 1)
	h.open(2, "sub_b.go", "  use(TARGET)  ")
	h.diagnosticsAt(2, 1)

	if res := h.command(1, ext.OpReferences, pos(0, 0), false); !res.OK || res.Open != nil {
		t.Fatalf("references = %+v", res)
	}
	v := receive(t, h.views, "popup/open")
	if !v.open || v.c.Kind != ext.ViewFinder || !v.c.Preview || v.c.Text != "" {
		t.Fatalf("popup/open = %+v, want a finder", v)
	}
	if len(v.c.Items) != 12 {
		t.Fatalf("items = %d, want 12", len(v.c.Items))
	}
	if !strings.HasPrefix(v.c.Title, "参照  12/12") {
		t.Errorf("title = %q", v.c.Title)
	}
	first, last := v.c.Items[0], v.c.Items[11]
	if first.Label != "a.go:1:7: a0 := TARGET" {
		t.Errorf("first label = %q", first.Label)
	}
	if last.Label != "sub_b.go:1:7: use(TARGET)" {
		t.Errorf("last label = %q", last.Label)
	}
	if first.Preview == nil || first.Preview.Buffer == nil || *first.Preview.Buffer != 1 || first.Preview.Line == nil || *first.Preview.Line != 0 {
		t.Errorf("first preview = %+v", first.Preview)
	}
	if first.File == nil || !strings.HasSuffix(first.File.Path, "/a.go") {
		t.Errorf("first file = %+v", first.File)
	}
	if len(h.choices) != 0 {
		t.Error("references asked with choice/ask")
	}

	// 入力の行で絞り込む。語は順に現れる文字で一致し、一致した文字に色を付ける。見出しは絞り込んだ後の数を出す。
	h.notify(ext.MethodInputChange, ext.InputChangeParams{View: v.view, Text: "sub", Seq: 3})
	u := receive(t, h.views, "view/update")
	if u.view != v.view || u.seq != 3 || u.c.Text != "sub" || len(u.c.Items) != 1 || u.c.Items[0].ID != "11" {
		t.Fatalf("view/update = %+v, want only sub_b.go", u)
	}
	if !strings.HasPrefix(u.c.Title, "参照  1/12") {
		t.Errorf("title = %q", u.c.Title)
	}
	if hl := u.c.Items[0].Highlights; len(hl) != 1 || hl[0] != (ext.ViewSpan{Start: 0, End: 3, Style: matchStyle}) {
		t.Errorf("highlights = %+v", hl)
	}
	// "a10" は、a の後に 1 と 0 が順に現れる行（1 行目の ":1:" と "a0"、10 行目の ":10:"、11 行目の ":11:" と "a10"）に一致する。
	h.notify(ext.MethodInputChange, ext.InputChangeParams{View: v.view, Text: "a10", Seq: 4})
	u = receive(t, h.views, "view/update")
	var ids []string
	for _, it := range u.c.Items {
		ids = append(ids, it.ID)
	}
	if fmt.Sprint(ids) != "[0 9 10]" {
		t.Errorf("a10: items = %v, want [0 9 10]", ids)
	}

	// 選ぶと、ポップアップを閉じてから、その場所へ移る。
	h.notify(ext.MethodViewSelect, ext.ViewSelectParams{View: v.view, Item: "10", Input: "a10"})
	if c := receive(t, h.closes, "view/close"); c != v.view {
		t.Errorf("view/close = %d, want %d", c, v.view)
	}
	o := receive(t, h.opens, "editor/open")
	if o.Buffer == nil || *o.Buffer != 1 || o.Position == nil || *o.Position != pos(10, 7) || !o.Focus {
		t.Errorf("editor/open = %+v, want buffer 1 at 11:8", o)
	}

	// 一覧が空のときの <CR>（項目の ID が空）は、閉じるだけで移らない。
	if res := h.command(1, ext.OpReferences, pos(0, 0), false); !res.OK {
		t.Fatalf("references = %+v", res)
	}
	v = receive(t, h.views, "popup/open")
	h.notify(ext.MethodViewSelect, ext.ViewSelectParams{View: v.view, Item: ""})
	receive(t, h.closes, "view/close")
	// 閉じた後の知らせは捨てる。
	h.notify(ext.MethodInputChange, ext.InputChangeParams{View: v.view, Text: "x", Seq: 9})
	h.notify(ext.MethodViewClosed, ext.ViewClosedParams{View: v.view})
	if res := h.command(1, ext.OpHover, pos(0, 0), false); !res.OK {
		t.Fatalf("hover = %+v", res)
	}
	receive(t, h.popups, "popup/show")
	if len(h.opens) != 0 || len(h.views) != 0 {
		t.Errorf("moved or updated after closing: opens %d, views %d", len(h.opens), len(h.views))
	}
}

// TestReferencesSingle は、参照の候補が 1 つなら一覧を出さずにその場所へ移り、無ければ今までどおり知らせることを確かめる。
//
// req: FR-419
func TestReferencesSingle(t *testing.T) {
	h := startHost(t, hostOptions{maxRestarts: -1})
	h.open(1, "a.go", "x\none TARGET")
	h.diagnosticsAt(1, 1)
	if res := h.command(1, ext.OpReferences, pos(0, 0), false); !res.OK || res.Open != nil {
		t.Fatalf("references = %+v", res)
	}
	o := receive(t, h.opens, "editor/open")
	if o.Buffer == nil || *o.Buffer != 1 || o.Position == nil || *o.Position != pos(1, 4) || !o.Focus {
		t.Errorf("editor/open = %+v, want buffer 1 at 2:5", o)
	}
	if len(h.views) != 0 || len(h.choices) != 0 {
		t.Errorf("opened a list for one candidate: views %d, choices %d", len(h.views), len(h.choices))
	}

	h.change(1, ext.Edit{Range: ext.Range{Start: pos(1, 4), End: pos(1, 10)}, Text: "x"})
	if res := h.command(1, ext.OpReferences, pos(0, 0), false); !res.OK {
		t.Fatalf("references = %+v", res)
	}
	if m := receive(t, h.msgs, "message/show"); m.Text != "参照が見つからない" || m.Level != ext.MessageInfo {
		t.Errorf("message/show = %+v", m)
	}
}

// TestWorkspaceSymbolsFinder は、ワークスペースのシンボルの一覧の項目が「パス:行:列: 親.名前 (種類)」で、
// 根の下のファイルは根からの相対パス、根の外のファイルは頭を省いた "…/親のディレクトリ/ファイル" になることを確かめる。
// 根の外の項目を選ぶと、そのファイルの絶対パスで開く。
//
// req: FR-418
func TestWorkspaceSymbolsFinder(t *testing.T) {
	outside := filepath.Join(t.TempDir(), "lib", "fmt", "print.go")
	if err := os.MkdirAll(filepath.Dir(outside), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(outside, []byte("package fmt\n\nvar Println = 1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	h := startHost(t, hostOptions{args: []string{"-defpath", outside}, maxRestarts: -1})
	h.open(1, "a.go", "x := Println")
	h.diagnosticsAt(1, 1)

	if res := h.command(1, ext.OpWorkspaceSymbols, pos(0, 6), false); !res.OK {
		t.Fatalf("workspaceSymbols = %+v", res)
	}
	v := receive(t, h.views, "popup/open")
	var labels []string
	for _, it := range v.c.Items {
		labels = append(labels, it.Label)
	}
	want := []string{"a.go:1:6: pkg.Println (variable)", "…/fmt/print.go:3:5: pkg.Println (variable)"}
	if fmt.Sprint(labels) != fmt.Sprint(want) {
		t.Fatalf("labels = %q, want %q", labels, want)
	}
	if !strings.HasPrefix(v.c.Title, `シンボル "Println"  2/2`) {
		t.Errorf("title = %q", v.c.Title)
	}
	if f := v.c.Items[1].File; f == nil || f.Path != outside {
		t.Errorf("file = %+v, want %s", f, outside)
	}
	h.notify(ext.MethodViewSelect, ext.ViewSelectParams{View: v.view, Item: "1"})
	receive(t, h.closes, "view/close")
	if o := receive(t, h.opens, "editor/open"); o.Path != outside || o.Position == nil || *o.Position != pos(2, 4) {
		t.Errorf("editor/open = %+v, want %s at 3:5", o, outside)
	}
}

// TestListPath は、一覧の項目のパスの形（根の下は相対パス、根の外は頭を省く）を確かめる。
func TestListPath(t *testing.T) {
	c := &client{root: "/w/proj"}
	for _, tc := range []struct{ path, want string }{
		{"/w/proj/a.go", "a.go"},
		{"/w/proj/internal/x/b.go", "internal/x/b.go"},
		{"/usr/lib/go/src/fmt/print.go", "…/fmt/print.go"},
		{"/w/proj2/c.go", "…/proj2/c.go"},
		{"/a.go", "/a.go"},
		{"/d/a.go", "/d/a.go"},
		{"", ""},
	} {
		if got := c.listPath(tc.path); got != tc.want {
			t.Errorf("listPath(%q) = %q, want %q", tc.path, got, tc.want)
		}
	}
}

// TestMatchLabel は、入力の語の一致（順に現れる文字、smart case、すべての語）と、色を付ける範囲を確かめる。
//
// req: FR-418
func TestMatchLabel(t *testing.T) {
	for _, tc := range []struct {
		label, query string
		ok           bool
		spans        [][2]int
	}{
		{"a.go:1:2: foo", "", true, nil},
		{"a.go:1:2: foo", "fo", true, [][2]int{{10, 12}}},
		{"a.go:1:2: Foo", "foo", true, [][2]int{{10, 13}}},
		{"a.go:1:2: foo", "Foo", false, nil},
		{"a.go:1:2: foo", "ag f", true, [][2]int{{0, 1}, {2, 3}, {10, 11}}},
		{"a.go:1:2: foo", "foo bar", false, nil},
		{"日本.go:3:1: x", "本x", true, [][2]int{{3, 6}, {15, 16}}},
	} {
		spans, ok := matchLabel(tc.label, listtext.ParseQuery(tc.query))
		if ok != tc.ok {
			t.Errorf("%q %q: ok = %v", tc.label, tc.query, ok)
			continue
		}
		var got [][2]int
		for _, s := range spans {
			got = append(got, [2]int{s.Start, s.End})
		}
		if fmt.Sprint(got) != fmt.Sprint(tc.spans) {
			t.Errorf("%q %q: spans = %v, want %v", tc.label, tc.query, got, tc.spans)
		}
	}
}

// TestListLimit は、絞り込んだ後の項目が上限を超えれば、上限までを送り、見出しに全部の数を出すことを確かめる。
func TestListLimit(t *testing.T) {
	x := &extension{}
	res := listResult{title: "参照"}
	for i := range listLimit + 5 {
		res.targets = append(res.targets, target{label: fmt.Sprintf("a.go:%d", i+1)})
	}
	p := &listPicker{x: x, title: res.title, targets: res.targets}
	for _, tg := range res.targets {
		p.labels = append(p.labels, tg.label)
	}
	c := p.component("")
	if len(c.Items) != listLimit || c.Title != fmt.Sprintf("参照  %d/%d", listLimit+5, listLimit+5) {
		t.Errorf("items = %d, title = %q", len(c.Items), c.Title)
	}
}
