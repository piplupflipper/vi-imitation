package ext

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
)

// 補完の照合（FR-422）。大文字と小文字を区別せず、最初の文字が同じで、残りの文字が後ろに同じ順で現れれば合う。
// 先頭の、語の文字でない文字の同じ並びは除いて比べる（#686）。前方一致かどうかも返す。
func TestMatchCompletion(t *testing.T) {
	tests := []struct {
		typed, filter string
		match, prefix bool
	}{
		{"", "anything", true, true},
		{"", "", true, true},
		{"fmt", "fmt", true, true},
		{"fm", "fmt", true, true},
		{"FM", "fmt", true, true},
		{"fm", "FMT", true, true},
		{"prl", "Println", true, false},
		{"pn", "Println", true, false},
		{"pln", "Println", true, false},
		{"pln", "Printf", false, false},
		// 最初の文字が違えば合わない（途中に現れても合わない）。
		{"rint", "Println", false, false},
		{"l", "Println", false, false},
		// 順が違えば合わない。
		{"pnr", "Println", false, false},
		{"ptr", "Println", false, false},
		// 打った語が絞り込みの文字列より長ければ合わない。
		{"fmtx", "fmt", false, false},
		{"x", "", false, false},
		// 前方一致が途中で切れても、その先で残りが順に現れれば合う。
		{"prinln", "Println", true, false},
		{"stst", "strings.Struct", true, false},
		// 多バイト文字。
		{"あい", "あいうえお", true, true},
		{"あう", "あいうえお", true, false},
		{"いう", "あいうえお", false, false},
		{"変数", "変換した数", true, false},
		// 大文字と小文字は Unicode の簡単な畳み込みで比べる（É と é、ケルビンの記号 U+212A と k、Σ と σ と ς）。
		{"éc", "Éclair", true, true},
		{"ÉCL", "éclair", true, true},
		{"k", "Kelvin", true, true},
		{"K", "kelvin", true, true},
		{"σς", "ΣΣ", true, true},
		// 結合文字は前の文字と別の 1 文字として比べる（e と U+0301 の é は、1 文字の é と合わない）。
		{"é", "éclair", true, true},
		{"é", "éclair", false, false},
		{"ec", "éclair", true, false},
		// 記号と数字も 1 文字として比べる。
		{"_m", "__main__", true, false},
		{"__m", "__main__", true, true},
		{"m_", "my_func", true, false},
		{"a1", "arg_1", true, false},
		// 不正な UTF-8 のバイトは、どの文字とも（同じバイトとも）合わない。
		{"\xff", "\xfe", false, false},
		{"\xff", "�", false, false},
		{"\xff", "\xff", false, false},
		{"a\xff", "a\xffb", false, false},
		{"ab", "a\xffb", true, false},
		// 先頭の、語の文字でない文字の同じ並びは除いて比べる（#686）。vtsls の "document." の直後の候補は、
		// filterText が "." で始まる。"." の後ろの最初の文字が違えば合わない。
		{".bo", ".ATTRIBUTE_NODE", false, false},
		{".ch", ".match", false, false},
		{".bo", ".body", true, true},
		{".BO", ".body", true, true},
		{".bd", ".body", true, false},
		{".ch", ".charAt", true, true},
		{".cat", ".charAt", true, false},
		{".", ".body", true, true},
		{".", ".", true, true},
		// 並びが 2 文字以上でも、全部を除く。並びの続きが食い違えば、食い違った文字を最初の文字として比べる。
		{"?.na", "?.name", true, true},
		{"?.ae", "?.name", false, false},
		{".#p", ".#priv", true, true},
		{".p", ".#priv", false, false},
		{"..", ".body", false, false},
		// 引用符も語の文字でない（pyright の辞書のキー d["ke の "ke と "key"）。
		{`"ke`, `"key"`, true, true},
		{`"ky`, `"key"`, true, false},
		{`"e`, `"key"`, false, false},
		// 並びが絞り込みの文字列に無ければ、除かずに比べる（最初の文字が違うので合わない）。
		{".bo", "body", false, false},
		{"bo", ".body", false, false},
		// 語の文字（"_" を含む）は除かない。
		{"_x", "__x", true, false},
		{"_y", "__x", false, false},
	}
	for _, tt := range tests {
		match, prefix := MatchCompletion(tt.typed, tt.filter)
		if match != tt.match || prefix != tt.prefix {
			t.Errorf("MatchCompletion(%q, %q) = (%v, %v), want (%v, %v)", tt.typed, tt.filter, match, prefix, tt.match, tt.prefix)
		}
	}
}

// 補完の候補の検査。範囲はカーソルの行の中の文字の境目にあってカーソルを含み、空白とタブ文字を含まない。
func TestCompletionItemValidate(t *testing.T) {
	const line = "\tx := あい.b" // \t(0) x(1) ' '(2) :(3) =(4) ' '(5) あ(6-9) い(9-12) .(12) b(13)
	tests := []struct {
		name   string
		it     CompletionItem
		cursor int
		want   string
	}{
		{"カーソルの前の語", CompletionItem{Label: "bar", Start: 13, End: 14}, 14, ""},
		{"空の範囲", CompletionItem{Label: "x", Start: 14, End: 14}, 14, ""},
		{"カーソルの後ろまで", CompletionItem{Label: "bar", Start: 13, End: 14}, 13, ""},
		{"多バイト文字の境目", CompletionItem{Label: "あいう", Start: 6, End: 12}, 9, ""},
		{"補足と解決", CompletionItem{ID: "1", Label: "rand", LabelDetail: "()", Description: "math/rand", Kind: "module", Resolve: true, Start: 13, End: 14}, 14, ""},
		{"文字の途中", CompletionItem{Label: "x", Start: 7, End: 12}, 12, "文字の途中"},
		{"終わりが文字の途中", CompletionItem{Label: "x", Start: 6, End: 10}, 6, "文字の途中"},
		{"外", CompletionItem{Label: "x", Start: 13, End: 15}, 14, "外を指す"},
		{"負", CompletionItem{Label: "x", Start: -1, End: 0}, 0, "外を指す"},
		{"逆", CompletionItem{Label: "x", Start: 13, End: 12}, 13, "外を指す"},
		{"カーソルより後ろで始まる", CompletionItem{Label: "x", Start: 13, End: 14}, 12, "カーソル"},
		{"カーソルより前で終わる", CompletionItem{Label: "x", Start: 12, End: 13}, 14, "カーソル"},
		{"空白を含む", CompletionItem{Label: "x", Start: 5, End: 9}, 9, "空白"},
		{"タブ文字を含む", CompletionItem{Label: "x", Start: 0, End: 2}, 2, "空白"},
		{"スニペットは空白を含んでよい", CompletionItem{Label: "x", Snippet: true, Start: 0, End: 9}, 9, ""},
		{"名前の改行", CompletionItem{Label: "a\nb", Start: 14, End: 14}, 14, "label が改行"},
		{"補足の改行", CompletionItem{Label: "a", LabelDetail: "(\n)", Start: 14, End: 14}, 14, "labelDetail が改行"},
		{"補足の欄の改行", CompletionItem{Label: "a", Description: "x\r", Start: 14, End: 14}, 14, "description が改行"},
		{"種類の改行", CompletionItem{Label: "a", Kind: "f\r", Start: 14, End: 14}, 14, "kind が改行"},
		{"解決の ID が空", CompletionItem{Label: "a", Resolve: true, Start: 14, End: 14}, 14, "id が空"},
		{"空の名前", CompletionItem{Text: "a", Start: 14, End: 14}, 14, "label が空"},
		{"追加の編集", CompletionItem{Label: "a", Start: 13, End: 14, Edits: []Edit{ins(3, 13, "x"), ins(0, 0, "y")}}, 14, ""},
		{"追加の編集が置き換える範囲と重なる", CompletionItem{
			Label: "a", Start: 12, End: 14,
			Edits: []Edit{ins(3, 13, "x")},
		}, 14, "置き換える範囲と重なる"},
		{"追加の編集が昇順", CompletionItem{Label: "a", Start: 13, End: 14, Edits: []Edit{ins(0, 0, "y"), ins(1, 0, "x")}}, 14, "降順"},
	}
	for _, tt := range tests {
		err := tt.it.Validate(line, Position{Line: 3, Byte: tt.cursor})
		switch {
		case tt.want == "" && err != nil:
			t.Errorf("%s: %v", tt.name, err)
		case tt.want != "" && (err == nil || !strings.Contains(err.Error(), tt.want)):
			t.Errorf("%s: err = %v, want %q", tt.name, err, tt.want)
		}
	}
	// 入れる文字列は改行を含んでよい（本体がそのまま入れる）。
	if err := (&CompletionItem{Label: "f", Text: "f(\n)", Start: 14, End: 14}).Validate(line, Position{Line: 3, Byte: 14}); err != nil {
		t.Errorf("改行を含む入れる文字列: %v", err)
	}
}

// 入れる文字列は Text、空なら Label で、絞り込みの文字列は Filter、空なら Label である。
func TestCompletionItemDefaults(t *testing.T) {
	it := CompletionItem{Label: "a"}
	if it.Insert() != "a" || it.FilterText() != "a" {
		t.Errorf("Insert = %q, FilterText = %q", it.Insert(), it.FilterText())
	}
	it = CompletionItem{Label: "a", Text: "b", Filter: "c"}
	if it.Insert() != "b" || it.FilterText() != "c" {
		t.Errorf("Insert = %q, FilterText = %q", it.Insert(), it.FilterText())
	}
}

// 解決の答えの形式は、空か plaintext か markdown である。
func TestCompletionResolveResultValidate(t *testing.T) {
	for _, f := range []PopupFormat{"", PopupPlainText, PopupMarkdown} {
		if err := (&CompletionResolveResult{OK: true, Documentation: "d", Format: f}).Validate(); err != nil {
			t.Errorf("%q: %v", f, err)
		}
	}
	if err := (&CompletionResolveResult{OK: true, Documentation: "d", Format: "html"}).Validate(); err == nil {
		t.Error("html: err = nil")
	}
}

// ins は、行 line のバイト b への挿入の編集である。
func ins(line, b int, text string) Edit {
	p := Position{Line: line, Byte: b}
	return Edit{Range: Range{Start: p, End: p}, Text: text}
}

// rep は、[(l1, b1), (l2, b2)) を text で置き換える編集である。
func rep(l1, b1, l2, b2 int, text string) Edit {
	return Edit{Range: Range{Start: Position{Line: l1, Byte: b1}, End: Position{Line: l2, Byte: b2}}, Text: text}
}

// 追加の編集は、どれも同じ版の中身を指し、開始の位置の降順に並び、互いと置き換える範囲に重ならない（PR #680 のレビューの必須 1）。
func TestValidateCompletionEdits(t *testing.T) {
	replace := Range{Start: Position{Line: 2, Byte: 11}, End: Position{Line: 2, Byte: 14}}
	tests := []struct {
		name  string
		edits []Edit
		want  string
	}{
		{"無い", nil, ""},
		// レビューの例。版の中身は "package main" / 空行 / "func f() { ran }" で、空行を挟む 2 つの挿入。
		// どちらも版の中身の位置（1 行目の頭と 2 行目の頭）を指すので、降順（2 行目、1 行目）に並べる。
		{"空行を挟む 2 つの挿入（降順）", []Edit{ins(2, 0, "import \"b\"\n"), ins(1, 0, "import \"a\"\n")}, ""},
		{"空行を挟む 2 つの挿入（昇順）", []Edit{ins(1, 0, "import \"a\"\n"), ins(2, 0, "import \"b\"\n")}, "降順"},
		{"端で接する置き換え", []Edit{rep(1, 5, 1, 9, "x"), rep(1, 0, 1, 5, "y")}, ""},
		{"置き換えの端への挿入", []Edit{rep(1, 5, 1, 9, "x"), ins(1, 5, "y")}, ""},
		{"挿入の後ろの置き換え", []Edit{ins(1, 9, "y"), rep(1, 5, 1, 9, "x")}, ""},
		{"重なる置き換え", []Edit{rep(1, 5, 1, 9, "x"), rep(1, 0, 1, 6, "y")}, "重なる"},
		{"置き換えの内側への挿入", []Edit{ins(1, 6, "y"), rep(1, 5, 1, 9, "x")}, "重なる"},
		{"内に含む置き換え", []Edit{rep(1, 5, 1, 6, "x"), rep(1, 0, 1, 9, "y")}, "重なる"},
		{"同じ位置への 2 つの挿入", []Edit{ins(1, 0, "a"), ins(1, 0, "b")}, "重なる"},
		{"終わりが始まりより前", []Edit{rep(1, 5, 1, 2, "x")}, "終わりが始まりより前"},
		{"負の位置", []Edit{ins(-1, 0, "x")}, "負の位置"},
		{"置き換える範囲と重なる", []Edit{rep(2, 13, 2, 15, "x")}, "置き換える範囲"},
		{"置き換える範囲の内側への挿入", []Edit{ins(2, 12, "x")}, "置き換える範囲"},
		{"置き換える範囲の端への挿入", []Edit{ins(2, 14, "x"), ins(2, 11, "y")}, ""},
	}
	for _, tt := range tests {
		err := ValidateCompletionEdits(tt.edits, &replace)
		switch {
		case tt.want == "" && err != nil:
			t.Errorf("%s: %v", tt.name, err)
		case tt.want != "" && (err == nil || !strings.Contains(err.Error(), tt.want)):
			t.Errorf("%s: err = %v, want %q", tt.name, err, tt.want)
		}
	}
	// 同じ始まりの削除と挿入は、終わりの位置の降順（削除が先、挿入が後）だけを通す（PR #680 の再レビューの必須 1）。
	del, add := rep(1, 0, 1, 5, ""), ins(1, 0, "x")
	if err := ValidateCompletionEdits([]Edit{del, add}, nil); err != nil {
		t.Errorf("削除、挿入の順: %v", err)
	}
	if err := ValidateCompletionEdits([]Edit{add, del}, nil); err == nil || !strings.Contains(err.Error(), "終わりの位置の降順") {
		t.Errorf("挿入、削除の順: err = %v", err)
	}
	// 解決の答えは置き換える範囲を見ない。
	if err := ValidateCompletionEdits([]Edit{ins(2, 12, "x")}, nil); err != nil {
		t.Errorf("置き換える範囲なし: %v", err)
	}
}

// SortCompletionEdits は、開始の位置の降順、同じ始まりなら終わりの位置の降順に並べ、並べた列は入力の順に依らず検査を通る。
// 同じ位置への 2 つの挿入は、並べても弾く。
func TestSortCompletionEdits(t *testing.T) {
	del, add := rep(1, 0, 1, 5, ""), ins(1, 0, "x")
	far := ins(3, 2, "y")
	near := ins(0, 0, "import \"a\"\n")
	want := []Edit{far, del, add, near}
	for _, in := range [][]Edit{
		{del, add, far, near},
		{add, del, near, far},
		{near, add, far, del},
		{near, far, del, add},
	} {
		got := slices.Clone(in)
		SortCompletionEdits(got)
		if !slices.Equal(got, want) {
			t.Errorf("SortCompletionEdits(%v) = %v, want %v", in, got, want)
		}
		if err := ValidateCompletionEdits(got, nil); err != nil {
			t.Errorf("並べた後の %v: %v", got, err)
		}
	}
	// gopls の形: 同じ行の 2 つの挿入を昇順で返す。
	gopls := []Edit{ins(2, 7, "(\n\t\"crypto/rand\"\n\t"), ins(2, 12, "\n)")}
	SortCompletionEdits(gopls)
	if gopls[0].Range.Start.Byte != 12 || ValidateCompletionEdits(gopls, nil) != nil {
		t.Errorf("gopls の形: %v", gopls)
	}
	same := []Edit{ins(1, 0, "a"), ins(1, 0, "b")}
	SortCompletionEdits(same)
	if same[0].Text != "a" || ValidateCompletionEdits(same, nil) == nil {
		t.Errorf("同じ位置への 2 つの挿入: %v", same)
	}
	// 置き換える範囲が空なら、同じ位置への挿入は弾く（空の行の先頭の <C-@> と、ファイルの先頭への import）。
	empty := Range{}
	if err := ValidateCompletionEdits([]Edit{ins(0, 0, "import os\n")}, &empty); err == nil {
		t.Error("空の置き換える範囲と同じ位置への挿入: err = nil")
	}
}

// 解決の答えの edits は、欄を省いた（一覧の候補の編集のまま）と、空の配列（追加の編集なし）を区別し、JSON の往復で保つ（裁定）。
func TestCompletionResolveEditsOmittedOrEmpty(t *testing.T) {
	empty := []Edit{}
	roundTrip(t, CompletionResolveResult{OK: true}, `{"ok":true}`)
	roundTrip(t, CompletionResolveResult{OK: true, Edits: &empty}, `{"ok":true,"edits":[]}`)
	one := []Edit{ins(0, 0, "x")}
	roundTrip(t, CompletionResolveResult{OK: true, Edits: &one},
		`{"ok":true,"edits":[{"range":{"start":{"line":0,"byte":0},"end":{"line":0,"byte":0}},"text":"x"}]}`)
	for _, tt := range []struct {
		in        string
		nil, zero bool
	}{
		{`{"ok":true}`, true, false},
		{`{"ok":true,"edits":null}`, true, false},
		{`{"ok":true,"edits":[]}`, false, true},
	} {
		var r CompletionResolveResult
		if err := json.Unmarshal([]byte(tt.in), &r); err != nil {
			t.Fatal(err)
		}
		if (r.Edits == nil) != tt.nil || (r.Edits != nil && (len(*r.Edits) == 0) != tt.zero) {
			t.Errorf("%s: Edits = %v", tt.in, r.Edits)
		}
	}
	// NoCompletionEdits は空の配列に書く。nil のスライスへのポインタは null になり、省いたのと同じに読まれる（落とし穴）。
	roundTrip(t, CompletionResolveResult{OK: true, Edits: NoCompletionEdits(), EditsDropped: true}, `{"ok":true,"edits":[],"editsDropped":true}`)
	var nilEdits []Edit
	roundTripNull := CompletionResolveResult{OK: true, Edits: &nilEdits}
	if data, err := json.Marshal(roundTripNull); err != nil || string(data) != `{"ok":true,"edits":null}` {
		t.Errorf("nil のスライスへのポインタ: %s, %v", data, err)
	}
	roundTrip(t, CompletionItem{Label: "rand", Start: 0, End: 3, EditsDropped: true}, `{"label":"rand","start":0,"end":3,"editsDropped":true}`)
	bad := []Edit{ins(0, 0, "a"), ins(1, 0, "b")}
	if err := (&CompletionResolveResult{OK: true, Edits: &bad}).Validate(); err == nil || !strings.Contains(err.Error(), "降順") {
		t.Errorf("昇順の edits: err = %v", err)
	}
}

// 語の文字は、文字、10 進の数字、_ である。語の始まりは、カーソルの前の語の文字の続きの始まりである。
func TestCompletionWord(t *testing.T) {
	for _, r := range []rune{'a', 'Z', '_', '0', '9', 'あ', 'é', '٣'} {
		if !IsCompletionWordRune(r) {
			t.Errorf("IsCompletionWordRune(%q) = false", r)
		}
	}
	for _, r := range []rune{'.', '(', ' ', '\t', '-', '$', 'Ⅳ', '́'} {
		if IsCompletionWordRune(r) {
			t.Errorf("IsCompletionWordRune(%q) = true", r)
		}
	}
	for _, tt := range []struct {
		line   string
		cursor int
		want   int
	}{
		{"fmt.Pri", 7, 4},
		{"fmt.", 4, 4},
		{"x := あい", 11, 5},
		{"foo_bar1", 8, 0},
		{"foo bar", 5, 4},
		{"", 0, 0},
		{"a\xffb", 3, 2},
	} {
		if got := CompletionWordStart(tt.line, tt.cursor); got != tt.want {
			t.Errorf("CompletionWordStart(%q, %d) = %d, want %d", tt.line, tt.cursor, got, tt.want)
		}
	}
}

// 種類の名前の表は、LSP 3.17 の CompletionItemKind の 25 個の値の順で、綴りは lowerCamelCase である。
func TestCompletionKinds(t *testing.T) {
	if len(CompletionKinds) != 25 || CompletionKinds[0] != "text" || CompletionKinds[2] != "function" ||
		CompletionKinds[19] != "enumMember" || CompletionKinds[24] != "typeParameter" {
		t.Errorf("CompletionKinds = %v", CompletionKinds)
	}
}

// シグネチャの答えの検査。引数の範囲は名前の中の文字の境目を指し、番号は数の中にある。
func TestSignatureHelpResultValidate(t *testing.T) {
	const label = "f(あ int, b string)" // f(0) ((1) あ(2-5)
	tests := []struct {
		name string
		r    SignatureHelpResult
		want string
	}{
		{"引数なし", SignatureHelpResult{OK: true, Label: label}, ""},
		{"空", SignatureHelpResult{OK: true}, ""},
		{"引数", SignatureHelpResult{OK: true, Label: label, Active: &SignatureParameter{Start: 2, End: 9}}, ""},
		{"複数", SignatureHelpResult{OK: true, Label: label, Count: 3, Index: 2}, ""},
		{"改行", SignatureHelpResult{OK: true, Label: "f(\n)"}, "改行"},
		{"文字の途中", SignatureHelpResult{OK: true, Label: label, Active: &SignatureParameter{Start: 3, End: 9}}, "文字の途中"},
		{"外", SignatureHelpResult{OK: true, Label: label, Active: &SignatureParameter{Start: 2, End: 100}}, "外を指す"},
		{"逆", SignatureHelpResult{OK: true, Label: label, Active: &SignatureParameter{Start: 5, End: 2}}, "外を指す"},
		{"番号が数の外", SignatureHelpResult{OK: true, Label: label, Count: 2, Index: 2}, "index"},
		{"負の番号", SignatureHelpResult{OK: true, Label: label, Index: -1}, "index"},
		{"数を省いた番号", SignatureHelpResult{OK: true, Label: label, Index: 3}, "index"},
	}
	for _, tt := range tests {
		err := tt.r.Validate()
		switch {
		case tt.want == "" && err != nil:
			t.Errorf("%s: %v", tt.name, err)
		case tt.want != "" && (err == nil || !strings.Contains(err.Error(), tt.want)):
			t.Errorf("%s: err = %v, want %q", tt.name, err, tt.want)
		}
	}
}

// 補完とシグネチャの操作は、知っている操作だが、provider/invoke で呼ぶ操作ではない（コマンドラインの操作の名前に足さない）。
func TestOperationInvokable(t *testing.T) {
	for _, op := range []Operation{OpCompletion, OpSignatureHelp} {
		if !op.Known() || op.Invokable() {
			t.Errorf("%s: Known = %v, Invokable = %v, want true, false", op, op.Known(), op.Invokable())
		}
	}
	for _, op := range []Operation{OpHover, OpRename, OpDebugToggleUI} {
		if !op.Invokable() {
			t.Errorf("%s: Invokable = false", op)
		}
	}
	if Operation("nope").Invokable() {
		t.Error("未知の操作の Invokable = true")
	}
}

// 補完のメッセージの JSON の形（基本設計 5.3 の「#671 のインサートモードの補完のメッセージ」）。
func TestCompletionMessagesJSON(t *testing.T) {
	roundTrip(t, CompletionRequestParams{
		Buffer: 1, Version: 7, Position: Position{Line: 2, Byte: 5}, Seq: 3,
		Trigger: CompletionTrigger{Kind: CompletionTriggerCharacter, Character: "."},
	}, `{"buffer":1,"version":7,"position":{"line":2,"byte":5},"seq":3,"trigger":{"kind":"character","character":"."}}`)
	roundTrip(t, CompletionRequestResult{OK: true, Incomplete: true, Items: []CompletionItem{{
		ID: "4", Label: "rand", LabelDetail: "()", Description: "math/rand", Filter: "rand", Text: "rand", Start: 1, End: 4,
		Kind: "module", Resolve: true,
		Edits: []Edit{{Range: Range{Start: Position{Line: 1, Byte: 0}, End: Position{Line: 1, Byte: 0}}, Text: "import \"math/rand\"\n"}},
	}}}, `{"ok":true,"incomplete":true,"items":[{"id":"4","label":"rand","labelDetail":"()","description":"math/rand","filter":"rand",`+
		`"text":"rand","start":1,"end":4,"kind":"module","resolve":true,`+
		`"edits":[{"range":{"start":{"line":1,"byte":0},"end":{"line":1,"byte":0}},"text":"import \"math/rand\"\n"}]}]}`)
	roundTrip(t, CompletionRequestResult{}, `{"ok":false}`)
	roundTrip(t, CompletionItem{Label: "x", Start: 0, End: 0}, `{"label":"x","start":0,"end":0}`)
	roundTrip(t, CompletionResolveParams{Buffer: 1, Version: 8, Seq: 3, ID: "4"}, `{"buffer":1,"version":8,"seq":3,"id":"4"}`)
	roundTrip(t, CompletionResolveResult{OK: true, Documentation: "# rand", Format: PopupMarkdown},
		`{"ok":true,"documentation":"# rand","format":"markdown"}`)
	roundTrip(t, SignatureHelpParams{
		Buffer: 1, Version: 9, Position: Position{Line: 0, Byte: 12}, Seq: 1,
		Trigger: SignatureHelpTrigger{Kind: SignatureHelpRetrigger, Character: ","},
	}, `{"buffer":1,"version":9,"position":{"line":0,"byte":12},"seq":1,"trigger":{"kind":"retrigger","character":","}}`)
	roundTrip(t, SignatureHelpResult{OK: true, Label: "f(a, b)", Active: &SignatureParameter{Start: 5, End: 6}, Count: 2, Index: 1},
		`{"ok":true,"label":"f(a, b)","active":{"start":5,"end":6},"count":2,"index":1}`)
	roundTrip(t, SignatureHelpResult{OK: true}, `{"ok":true}`)
}

// BenchmarkMatchCompletion は、5000 個の候補を 1 回絞り込む時間を測る（基本設計 6.3 の 2/2 の「絞り込みとキーの応答」）。
// 候補の名前は、識別子に似た 8〜20 バイトの文字列である。
func BenchmarkMatchCompletion(b *testing.B) {
	words := []string{"get", "set", "new", "string", "buffer", "value", "handler", "request", "parse", "format", "Print", "read"}
	filters := make([]string, 5000)
	for i := range filters {
		filters[i] = fmt.Sprintf("%s%s%d", words[i%len(words)], words[(i/len(words))%len(words)], i)
	}
	for _, typed := range []string{"s", "str", "sv"} {
		b.Run(typed, func(b *testing.B) {
			for b.Loop() {
				n := 0
				for _, f := range filters {
					if ok, _ := MatchCompletion(typed, f); ok {
						n++
					}
				}
				if n == 0 {
					b.Fatal("no match")
				}
			}
		})
	}
}
