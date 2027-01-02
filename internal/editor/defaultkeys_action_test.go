package editor

import (
	"slices"
	"strings"
	"testing"

	"github.com/piplupflipper/vi-imitation/internal/editcmd"
	"github.com/piplupflipper/vi-imitation/internal/input"
)

// parseKeys は、キーマップ km で、キーの列 keys（Vim の表記）を解釈した結果を返す。
func parseKeys(km *input.Keymap, keys string) []editcmd.Result {
	p := input.NewParser(km)
	var out []editcmd.Result
	for _, k := range editcmd.MustParseKeys(keys) {
		out = append(out, p.Feed(k)...)
	}
	return out
}

// 設定の keymap の右辺の操作の ID を、モードに合わせて操作の表の登録にする。使えない ID とモードと左辺は誤りにする。
//
// req: FR-126
func TestUserBinding(t *testing.T) {
	k := editcmd.MustParseKeys
	for _, tt := range []struct {
		mode input.MapMode
		keys string
		id   string
		kind input.BindingKind
		ext  string
	}{
		{input.MapNormal, "<C-a>", "line-start", input.BindMotion, ""},
		{input.MapVisual, "<C-a>", "line-start", input.BindMotion, ""},
		{input.MapNormal, "Q", "find-forward", input.BindMotion, ""},
		{input.MapNormal, "Q", "delete", input.BindOperator, ""},
		{input.MapVisual, "Q", "inner-word", input.BindTextObject, ""},
		{input.MapNormal, "Q", "put-after", input.BindAction, ""},
		// オペレーターの g~ と操作の ~ は別の ID である（#257 のレビューの必須 1）。
		{input.MapNormal, "Q", "toggle-case", input.BindOperator, ""},
		{input.MapVisual, "Q", "toggle-case", input.BindOperator, ""},
		{input.MapNormal, "Q", "toggle-case-char", input.BindAction, ""},
		{input.MapNormal, "Q", "hover", input.BindAction, input.ProviderExtension},
		{input.MapVisual, "Q", "format", input.BindOperator, input.ProviderExtension},
		{input.MapInsert, "<C-a>", "insert.line-start", input.BindAction, ""},
		{input.MapInsert, "<C-k>", "insert.delete-to-line-end", input.BindAction, ""},
		{input.MapInsert, "<C-w>", "insert.delete-prev-word", input.BindAction, ""},
		{input.MapInsert, "<C-u>", "insert.delete-to-line-start", input.BindAction, ""},
		// 既定のキーの無い本体の操作（FR-130）。
		{input.MapNormal, "Q", "select-all", input.BindAction, ""},
		{input.MapVisual, "Q", "select-all", input.BindAction, ""},
	} {
		b, err := input.UserBinding(Operations(), tt.mode, k(tt.keys), tt.id)
		if err != nil {
			t.Errorf("UserBinding(%s, %s, %s): %v", input.ModeName(tt.mode), tt.keys, tt.id, err)
			continue
		}
		if b.Kind != tt.kind || b.Modes != tt.mode || b.Ref.ID != tt.id || b.Ref.Extension != tt.ext || !b.User || b.Description == "" ||
			editcmd.KeysString(b.Keys) != tt.keys {
			t.Errorf("UserBinding(%s, %s, %s) = %+v", input.ModeName(tt.mode), tt.keys, tt.id, b)
		}
	}
	if b, _ := input.UserBinding(Operations(), input.MapNormal, k("Q"), "find-forward"); b.Args != editcmd.OneChar() {
		t.Errorf("find-forward の Args = %+v", b.Args)
	}
	if b, _ := input.UserBinding(Operations(), input.MapNormal, k("Q"), "insert"); b.NextMode != editcmd.ModeInsert {
		t.Errorf("insert の NextMode = %v", b.NextMode)
	}
	// rename は、既定のキー <leader>ln と同じ、コマンドラインに :rename と現在の名前を入れて止まる操作になる（FR-520）。
	def, ok := input.DefaultKeymap(Operations()).Lookup(input.MapNormal, k("<Space>ln"))
	if b, err := input.UserBinding(Operations(), input.MapNormal, k("<F2>"), "rename"); err != nil || !ok || !b.User || !b.Ref.CommandLine() ||
		b.Ref != def.Ref || b.NextMode != def.NextMode || b.Description != def.Description {
		t.Errorf("rename = %+v, %v, want the same action as %+v", b, err, def)
	}
	for _, tt := range []struct {
		mode     input.MapMode
		keys, id string
		want     string
	}{
		{input.MapNormal, "Q", "no-such-action", "未知の操作の ID"},
		{input.MapNormal, "Q", "keys.:g", "未知の操作の ID"},
		{input.MapNormal, "Q", "insert.left", "normal モードでは使えない"},
		{input.MapInsert, "<C-a>", "line-start", "insert モードでは使えない"},
		{input.MapNormal, "Q", "inner-word", "normal モードでは使えない"},
		{input.MapVisual, "Q", "visual-swap-no", "未知の操作の ID"},
		{input.MapInsert, "jk", "insert.left", "1 つのキー"},
		{input.MapInsert, "a", "insert.left", "操作を割り当てられない"},
		{input.MapInsert, "<Esc>", "insert.left", "操作を割り当てられない"},
		{input.MapNormal, "1", "left", "先に読まれる"},
		{input.MapOperatorPending, "Q", "left", "割り当てられないモード"},
	} {
		if _, err := input.UserBinding(Operations(), tt.mode, k(tt.keys), tt.id); err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("UserBinding(%s, %s, %s): err = %v, want %q", input.ModeName(tt.mode), tt.keys, tt.id, err, tt.want)
		}
	}
}

// 操作を割り当てた登録は、同じモードの同じキーの列の既定の登録に勝つ。他のモードの既定の登録は残る。
//
// req: FR-126
func TestOverride(t *testing.T) {
	km := input.DefaultKeymap(Operations())
	k := editcmd.MustParseKeys
	b, err := input.UserBinding(Operations(), input.MapNormal, k("w"), "word-end")
	if err != nil {
		t.Fatal(err)
	}
	if err = km.Override(b); err != nil {
		t.Fatal(err)
	}
	got := parseKeys(km, "w")
	if len(got) != 1 || got[0].Command.Target.Ref.ID != "word-end" {
		t.Errorf("上書きした w = %+v", got)
	}
	// オペレーターの後とビジュアルモードの w は、既定のまま残る。
	if got := parseKeys(km, "dw"); len(got) != 1 || got[0].Command.Target.Ref.ID != "word-next" {
		t.Errorf("dw = %+v", got)
	}
	if vb, ok := km.Lookup(input.MapVisual, k("w")); !ok || vb.Ref.ID != "word-next" || vb.User {
		t.Errorf("ビジュアルモードの w = %+v, %v", vb, ok)
	}
	ov := km.Overridden()
	if len(ov) != 1 || ov[0].Ref.ID != "word-next" || ov[0].Modes != input.MapNormal {
		t.Errorf("Overridden = %+v", ov)
	}

	// インサートモードの <BS> を別の操作にする。
	b, err = input.UserBinding(Operations(), input.MapInsert, k("<BS>"), "insert.delete-char")
	if err != nil {
		t.Fatal(err)
	}
	if err = km.Override(b); err != nil {
		t.Fatal(err)
	}
	if ref, ok := input.NewParser(km).InsertAction(editcmd.Special(editcmd.CodeBackspace)); !ok || ref.ID != "insert.delete-char" {
		t.Errorf("InsertAction(<BS>) = %+v, %v", ref, ok)
	}

	// 規則に反する登録は、既定の登録を取り除かない。
	if km.Override(input.Binding{Kind: input.BindMotion, Modes: input.MapNormal, Keys: k("1"), Ref: editcmd.Ref{ID: "left"}}) == nil {
		t.Error("Override(1) = nil")
	}
	if km.Override(input.Binding{Kind: input.BindAction, Modes: input.MapInsert, Keys: k("<Left>x"), Ref: editcmd.Ref{ID: "insert.right"}}) == nil {
		t.Error("Override(<Left>x) = nil")
	}
	if _, ok := km.Lookup(input.MapInsert, k("<Left>")); !ok {
		t.Error("誤りの Override が <Left> を取り除いた")
	}
}

// インサートモードの既定のキーは、#257 の表のとおりの操作を引く。文字、<CR>、<Tab>、<Esc> と、割り当ての無い修飾キーは引かない。
//
// req: FR-127
func TestInsertAction(t *testing.T) {
	p := input.NewParser(input.DefaultKeymap(Operations()))
	for keys, id := range map[string]string{
		"<Left>": "insert.left", "<Right>": "insert.right", "<Up>": "insert.up", "<Down>": "insert.down",
		"<Home>": "insert.line-start", "<End>": "insert.line-end", "<PageUp>": "insert.page-up", "<PageDown>": "insert.page-down",
		"<BS>": "insert.delete-prev-char", "<Del>": "insert.delete-char",
	} {
		ref, ok := p.InsertAction(editcmd.MustParseKeys(keys)[0])
		if !ok || ref != (editcmd.Ref{ID: id}) {
			t.Errorf("InsertAction(%s) = %+v, %v, want %s", keys, ref, ok, id)
		}
	}
	for _, keys := range []string{"a", "<CR>", "<Tab>", "<Esc>", "<C-a>", "<C-k>", "<S-Left>", "<Insert>"} {
		k := editcmd.MustParseKeys(keys)[0]
		if ref, ok := p.InsertAction(k); ok {
			t.Errorf("InsertAction(%s) = %+v", keys, ref)
		}
	}
	// 既定のキーの無い insert.delete-to-line-end も、ID の一覧にある。
	found := false
	for _, a := range input.Actions(Operations()) {
		if a.ID == "insert.delete-to-line-end" {
			found = a.Modes == input.MapInsert && a.Kind == input.BindAction
		}
	}
	if !found {
		t.Error("Actions に insert.delete-to-line-end が無い")
	}
}

// 操作の ID は一意である。同じ ID の行は、同じ操作を複数のキーに載せたもの（0 と <Home> の line-start、d とビジュアルモードの x の delete）
// だけで、種類、文字の引数、実行の後のモード、提供者へ振り分けるかが一致する。本体の操作と提供者へ振り分ける操作の ID も重ならない。
// 例外は、ノーマルモードでは対象を取らず、ビジュアルモードでは選んだ範囲を取る操作（debug.evaluate と debug.watch。#814）で、
// 種類の違う 2 つの行のモードが重ならないので、UserBinding はモードで 1 つに決められる。
//
// req: FR-126
func TestActionIDUnique(t *testing.T) {
	// perMode は、モードごとに種類の違う ID である。
	perMode := map[string]bool{"debug.evaluate": true, "debug.watch": true}
	type attr struct {
		kind input.BindingKind
		args editcmd.CharArgs
		next editcmd.Mode
		ext  string
	}
	seen := map[string]attr{}
	rows := map[string][]string{} // ID から、既定のキーへ
	km, errs := input.DefaultKeymapLeader(Operations(), editcmd.MustParseKeys("<C-g>"))
	if len(errs) > 0 {
		t.Fatal(errs)
	}
	for _, b := range km.Bindings() {
		id := b.Ref.ID
		rows[id] = append(rows[id], strings.ReplaceAll(editcmd.KeysString(b.Keys), "<C-g>", "<Leader>"))
		if perMode[id] {
			continue
		}
		a := attr{kind: b.Kind, args: b.Args, next: b.NextMode, ext: b.Ref.Extension}
		if old, ok := seen[id]; ok && old != a {
			t.Errorf("ID %s のキーが別の操作を指している: %+v と %+v", id, old, a)
		}
		seen[id] = a
	}
	for id := range perMode {
		for mode, want := range map[input.MapMode]input.BindingKind{input.MapNormal: input.BindAction, input.MapVisual: input.BindOperator} {
			b, err := input.UserBinding(Operations(), mode, editcmd.MustParseKeys("<F2>"), id)
			if err != nil || b.Kind != want || b.Modes != mode {
				t.Errorf("UserBinding(%s, %s) = %+v, %v", input.ModeName(mode), id, b, err)
			}
		}
	}

	// 複数のキーを持ってよい ID と、そのキーの全部。同じ種類の別の操作が同じ ID を使うと
	// （P の ID を put-after に、インサートモードの <Del> の ID を delete-char にするなど）、ここに無い ID が 2 つのキーを持つので失敗する
	// （PR #258 の再レビューの推奨 1）。同じ操作を別のキーにも載せるときは、ここに足す。
	multi := map[string][]string{
		"left": {"h", "<Left>"}, "down": {"j", "<Down>"}, "up": {"k", "<Up>"}, "right": {"l", "<Right>"},
		"line-start": {"0", "<Home>"}, "line-end": {"$", "<End>"},
		"delete": {"d", "x"}, "toggle-case": {"g~", "~"}, "lowercase": {"gu", "u"}, "uppercase": {"gU", "U"},
		"change-lines": {"C", "S"}, "redo": {"U", "<C-r>"},
		"inner-paren": {"i(", "i)"}, "a-paren": {"a(", "a)"}, "inner-bracket": {"i[", "i]"}, "a-bracket": {"a[", "a]"},
		"inner-brace": {"i{", "i}", "iB"}, "a-brace": {"a{", "a}", "aB"},
		"hover": {"<Leader>lh", "K"}, "definition": {"<Leader>lD", "<C-]>"},
		// gc と gcc は、ビジュアルモードとノーマルモードの <C-_> と <C-/> にも載せる（FR-169）。
		"comment": {"gc", "<C-_>", "<C-/>"}, "comment-line": {"gcc", "<C-_>", "<C-/>"},
		// <C-f> と <C-b> は、Vim と Neovim と同じく <PageDown> と <PageUp> と同じ操作である（FR-173）。
		"page-down": {"<PageDown>", "<C-f>"}, "page-up": {"<PageUp>", "<C-b>"},
		// 4 回目のクリックは、矩形のビジュアルモードが無いので 1 回目と同じ操作である（FR-183）。
		"mouse.click": {"<LeftMouse>", "<4-LeftMouse>"},
		// ノーマルモードの操作と、ビジュアルモードのオペレーターである（perMode）。
		"debug.evaluate": {"<Leader>dh", "<Leader>dh"}, "debug.watch": {"<Leader>dw", "<Leader>dw"},
	}
	for id, keys := range rows {
		want, ok := multi[id]
		switch {
		case ok && !slices.Equal(keys, want):
			t.Errorf("ID %s のキー = %q, want %q", id, keys, want)
		case !ok && len(keys) > 1:
			t.Errorf("ID %s が %d 個のキー（%q）にある。同じ操作を別のキーにも載せるなら multi に足す", id, len(keys), keys)
		}
	}
	for id := range multi {
		if _, ok := rows[id]; !ok {
			t.Errorf("multi の ID %s が表に無い", id)
		}
	}

	ids := map[string]input.MapMode{}
	for _, a := range input.Actions(Operations()) {
		if old, ok := ids[a.ID]; ok && (!perMode[a.ID] || old&a.Modes != 0) {
			t.Errorf("Actions に ID %s が 2 件ある", a.ID)
		}
		ids[a.ID] |= a.Modes
	}
}
