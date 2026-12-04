package command

import (
	"fmt"
	"math/rand/v2"
	"regexp"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/piplupflipper/vi-imitation/internal/buffer"
	"github.com/piplupflipper/vi-imitation/internal/editcmd"
)

// linkConceal は、行の中の markdown のリンク [text](url) の [ と ](url) を隠す、試験用の Conceal である（markdown の描画の拡張機能が
// 隠す範囲と同じ形）。バッファのテキストから毎回求めるので、編集の後も今のテキストの範囲を返す。
type linkConceal struct{}

var linkPattern = regexp.MustCompile(`\[[^\]]*\]\([^)]*\)`)

func (linkConceal) Active() bool { return true }

// boldPattern は、強調 **text** である。linkConceal は前後の ** も隠す。
var boldPattern = regexp.MustCompile(`\*\*[^*]+\*\*`)

// codePattern は、インラインのコード `text` である。linkConceal は前後の ` も隠す。
var codePattern = regexp.MustCompile("`[^`]+`")

func (linkConceal) Hidden(_ int, line string, b int) bool {
	for _, m := range boldPattern.FindAllStringIndex(line, -1) {
		if b >= m[0] && b < m[0]+2 || b >= m[1]-2 && b < m[1] {
			return true
		}
	}
	for _, m := range codePattern.FindAllStringIndex(line, -1) {
		if b == m[0] || b == m[1]-1 {
			return true
		}
	}
	for _, m := range linkPattern.FindAllStringIndex(line, -1) {
		bracket := m[0] + strings.IndexByte(line[m[0]:m[1]], ']')
		if b == m[0] || b >= bracket && b < m[1] {
			return true
		}
	}
	return false
}

// setupConceal は、setup と同じ State に linkConceal を差し込む。
func setupConceal(t *testing.T, text string) *State {
	t.Helper()
	s := setup(t, text)
	s.Conceal = linkConceal{}
	return s
}

// ノーマルモードの w、e、b、h、l は、回数の 1 回ずつ、着地点が隠した文字なら同じ動作を繰り返す（オーナーの nvim の markdown/motions.lua と同じ）。
// [hoge](fuga/piyo.html) の [ と ](fuga/piyo.html) を隠した行で、w は hoge に 1 回だけ止まる（Neovim 0.12.5 の素の w は 9 回止まる）。
//
// req: FR-371
func TestConcealWordMotions(t *testing.T) {
	const text = "x [hoge](fuga/piyo.html) y"
	tests := []struct {
		name  string
		start int
		keys  []string
		want  []int
	}{
		{"w", 0, []string{"w"}, []int{3}},
		{"w を続けて", 0, []string{"w", "w"}, []int{3, 25}},
		{"回数の 1 回ずつ飛ばす", 0, []string{"2w"}, []int{25}},
		// W はリンクの全体を 1 語にするので、隠した [ に着いた後、次の y へ進む。
		{"W", 0, []string{"W"}, []int{25}},
		{"e", 0, []string{"e"}, []int{6}},
		{"e を続けて", 0, []string{"e", "e"}, []int{6, 25}},
		{"b", 25, []string{"b"}, []int{3}},
		{"B", 25, []string{"B"}, []int{0}},
		{"l", 6, []string{"l"}, []int{24}},
		{"h", 24, []string{"h"}, []int{6}},
		{"h で [ を飛ばす", 3, []string{"h"}, []int{1}},
	}
	for _, tt := range tests {
		s := setupConceal(t, text)
		s.SetCursor(pos(0, tt.start))
		for i, k := range tt.keys {
			feedKeys(s, k)
			if got := s.Cursor().Byte; got != tt.want[i] {
				t.Errorf("%s: %s の後 = %d, want %d", tt.name, k, got, tt.want[i])
			}
		}
	}
	// 隠していない State では、今までどおり隠した文字にも止まる。
	s := setup(t, text)
	feedKeys(s, "w")
	if got := s.Cursor().Byte; got != 2 {
		t.Errorf("隠さない w = %d, want 2", got)
	}
}

// 隠した文字から出られない l（行の最後の見える文字の後ろがすべて隠れている）は、Vim の行末の l と同じく失敗し、カーソルを動かさない。
//
// req: FR-371
func TestConcealRightAtEnd(t *testing.T) {
	s := setupConceal(t, "tail[](u)")
	s.SetCursor(pos(0, 3))
	res := feedKeys(s, "l")
	if res[0].Err == nil || s.Cursor().Byte != 3 {
		t.Errorf("l = %v, cursor %d, want a failure at 3", res[0].Err, s.Cursor().Byte)
	}
	// 隠した文字の後に見える文字があれば移る。
	s = setupConceal(t, "tail[x](u)z")
	s.SetCursor(pos(0, 3))
	feedKeys(s, "l")
	if got := s.Cursor().Byte; got != 5 {
		t.Errorf("l = %d, want 5（x）", got)
	}
}

// オペレーターの後の移動は、隠した文字も本文の文字として数える（dw は hoge だけを消す）。オペレーターの後のカーソルが隠した文字の上なら、
// 後ろの見える文字へ移す（Neovim 0.12.5 は隠した ] の上に残す。PR #526 の再レビューの必須 1）。
//
// req: FR-372, FR-370
func TestConcealOperator(t *testing.T) {
	s := setupConceal(t, "x [hoge](url) y")
	s.SetCursor(pos(0, 3))
	feedKeys(s, "dw")
	if got := s.buf.Line(0); got != "x [](url) y" {
		t.Errorf("dw = %q", got)
	}
	if got := s.Cursor().Byte; got != 9 {
		t.Errorf("dw の後のカーソル = %d, want 9（隠した ](url) の後ろの空白）", got)
	}
	s = setupConceal(t, "x [hoge](url) y")
	s.SetCursor(pos(0, 3))
	feedKeys(s, "cwab<Esc>")
	if got := s.buf.Line(0); got != "x [ab](url) y" {
		t.Errorf("cw = %q", got)
	}
	if got := s.Cursor().Byte; got != 4 {
		t.Errorf("cw の後のカーソル = %d, want 4（b）", got)
	}
}

// j と k で隠した文字に着いたら、後ろの見える文字へ移し、望みの列は保つ。$ で行末の文字が隠れていれば、前の見える文字へ移す。
// 0 と ^ で行頭の文字が隠れていれば、後ろの見える文字へ移す。
//
// req: FR-370
func TestConcealVertical(t *testing.T) {
	s := setupConceal(t, "abcdefghijk\n[a](bcdefghi) z\nabcdefghijk")
	s.SetCursor(pos(0, 6))
	feedKeys(s, "j")
	if got := s.Cursor(); got != pos(1, 13) {
		t.Errorf("j = %v, want 1:13（隠した URL の後ろの空白）", got)
	}
	feedKeys(s, "j")
	if got := s.Cursor(); got != pos(2, 6) {
		t.Errorf("j j = %v, want 2:6（望みの列を保つ）", got)
	}
	feedKeys(s, "k0")
	if got := s.Cursor(); got != pos(1, 1) {
		t.Errorf("0 = %v, want 1:1", got)
	}
	s = setupConceal(t, "tail[x](u)")
	feedKeys(s, "$")
	if got := s.Cursor(); got != pos(0, 5) {
		t.Errorf("$ = %v, want 0:5（x）", got)
	}
	s = setupConceal(t, "tail[](u)")
	feedKeys(s, "$")
	if got := s.Cursor(); got != pos(0, 3) {
		t.Errorf("$ = %v, want 0:3（l）", got)
	}
}

// 検索で隠した文字に着いたら、向きによらず後ろの見える文字へ移す（一致の始まりが隠れていても、一致の中の見える文字に置く）。
//
// req: FR-370
func TestConcealSearch(t *testing.T) {
	s := setupConceal(t, "abc [hoge](fuga) def [hoge](x)")
	feedKeys(s, "/\\[ho<CR>")
	if got := s.Cursor().Byte; got != 5 {
		t.Errorf("/ = %d, want 5（h）", got)
	}
	feedKeys(s, "n")
	if got := s.Cursor().Byte; got != 22 {
		t.Errorf("n = %d, want 22", got)
	}
	feedKeys(s, "N")
	if got := s.Cursor().Byte; got != 5 {
		t.Errorf("N = %d, want 5", got)
	}
	feedKeys(s, "/fuga<CR>")
	if got := s.Cursor().Byte; got != 16 {
		t.Errorf("/fuga = %d, want 16（隠した URL の後ろの空白）", got)
	}
}

// ビジュアルモードでも、選択の動く側の端（カーソル）を隠した文字の上に置かない。
//
// req: FR-370, FR-371
func TestConcealVisual(t *testing.T) {
	s := setupConceal(t, "x [hoge](url) y")
	feedKeys(s, "vw")
	if got := s.Cursor().Byte; got != 3 {
		t.Errorf("vw = %d, want 3", got)
	}
	feedKeys(s, "e")
	if got := s.Cursor().Byte; got != 6 {
		t.Errorf("vwe = %d, want 6", got)
	}
	feedKeys(s, "l")
	if got := s.Cursor().Byte; got != 13 {
		t.Errorf("vwel = %d, want 13", got)
	}
	feedKeys(s, "d")
	if got := s.buf.Line(0); got != "y" {
		t.Errorf("vweld = %q, want %q", got, "y")
	}
}

// インサートモードでは移さない。隠した文字の位置にもカーソルを置け、<Esc> で抜けた位置が隠した文字の上でも移さない。
//
// req: FR-373, FR-370
func TestConcealInsert(t *testing.T) {
	s := setupConceal(t, "x [hoge](url) y")
	s.SetCursor(pos(0, 6))
	feedKeys(s, "a")
	if got := s.Cursor().Byte; got != 7 {
		t.Errorf("a = %d, want 7（隠した ] の前）", got)
	}
	feedKeys(s, "<Right>")
	if got := s.Cursor().Byte; got != 8 {
		t.Errorf("a<Right> = %d, want 8", got)
	}
	feedKeys(s, "<Esc>")
	if got := s.Cursor().Byte; got != 7 {
		t.Errorf("<Esc> = %d, want 7（隠した ] のまま）", got)
	}
}

// 編集のコマンド（x、オペレーター、r、~、.、p、J、u）の後にカーソルが隠した文字の上にあれば、後ろの見える文字（無ければ前）へ移すので、
// 次のキーは画面に描いたカーソルの文字に働く（PR #526 の再レビューの必須 1。Neovim 0.12.5 は隠した文字の上に残し、次の x が見えない文字を消す）。
//
// req: FR-370
func TestConcealAfterEdit(t *testing.T) {
	tests := []struct {
		name  string
		text  string
		at    int
		keys  string
		want  string
		wantB int
	}{
		{"x の後の .", "これは**強調**と`コード`の行", 19, "x.", "これは**強調**`ード`の行", 20},
		{"dw の後の x", "x [hoge](fuga/piyo.html) y", 3, "dwx", "x [](fuga/piyo.html)y", 20},
		{"x の後の rQ", "x [hoge](fuga) y", 6, "xrQ", "x [hog](fuga)Qy", 13},
		{"~ で隠した * に着く", "ab**cd**", 1, "~", "aB**cd**", 4},
		{"u で隠した ] に着く", "x [hoge](url) y", 7, "xu", "x [hoge](url) y", 13},
		{"u の後の <C-r>", "x [hoge](url) y", 7, "xu<C-r>", "x [hoge(url) y", 7},
		{"p で隠した ] に着く", "x [hoge(url) y", 6, "p", "x [hoge](url) y", 13},
		{"J で隠した ) に着く", "[a](u\n) z", 0, "J", "[a](u) z", 6},
	}
	for _, tt := range tests {
		s := setupConceal(t, tt.text)
		if _, err := s.Registers().Yank(0, Register{Text: "]"}); err != nil {
			t.Fatal(err)
		}
		s.SetCursor(pos(0, tt.at))
		feedKeys(s, tt.keys)
		if got := s.buf.Line(0); got != tt.want {
			t.Errorf("%s: %q, want %q", tt.name, got, tt.want)
		}
		if got := s.Cursor(); got != pos(0, tt.wantB) {
			t.Errorf("%s: カーソル = %v, want 0:%d", tt.name, got, tt.wantB)
		}
	}
}

// モーションでなく隠した文字の上に残ったカーソル（インサートモードを抜けた位置に、拡張機能の一覧が後から届いた位置）は、次のキーの前に
// 動かさず、コマンドはその実際の位置に働く（PR #526 のレビューの必須 1 と推奨 2）。期待値は、2026-12-04 に Neovim 0.12.5 の
// nvim --clean で extmark の conceal を同じ位置に置き（conceallevel=3、concealcursor=nvic）、同じキーを打った結果である。
// そこからのモーションは、着地点が隠した文字なら見える文字へ移す（Neovim は h が隠した * の 11、b が 11 に止まる）。
//
// req: FR-370, FR-371
func TestConcealLeftOnHidden(t *testing.T) {
	const bold = "text **bold**\nnext line here"
	tests := []struct {
		text  string
		at    int
		keys  string
		want  string
		wantB int
	}{
		{bold, 12, "x", "text **bold*", 11},
		{bold, 12, "aX<Esc>", "text **bold**X", 13},
		{bold, 12, "iZ<Esc>", "text **bold*Z*", 12},
		{bold, 12, "AY<Esc>", "text **bold**Y", 13},
		{bold, 12, "p", "text **bold**P", 13},
		{"see [doc](url)", 13, "aW<Esc>", "see [doc](url)W", 14},
		{"a **bold** more", 8, "aX<Esc>", "a **bold*X* more", 9},
		{"a **bold** more", 8, "x", "a **bold* more", 8},
	}
	for _, tt := range tests {
		s := setupConceal(t, tt.text)
		if _, err := s.Registers().Yank(0, Register{Text: "P"}); err != nil {
			t.Fatal(err)
		}
		s.SetCursor(pos(0, tt.at))
		feedKeys(s, tt.keys)
		if got := s.buf.Line(0); got != tt.want {
			t.Errorf("%q の %d で %s = %q, want %q", tt.text, tt.at, tt.keys, got, tt.want)
		}
		if got := s.Cursor(); got != pos(0, tt.wantB) {
			t.Errorf("%q の %d で %s の後のカーソル = %v, want 0:%d", tt.text, tt.at, tt.keys, got, tt.wantB)
		}
	}
	for _, tt := range []struct {
		key  string
		want buffer.Position
	}{
		{"h", pos(0, 10)}, // 隠した * を繰り返して飛ばし、d
		{"l", pos(0, 12)}, // 後ろに文字が無いので失敗し、動かない
		{"w", pos(1, 0)},
		{"b", pos(0, 7)}, // 隠した ** を飛ばして bold
		{"j", pos(1, 12)},
	} {
		s := setupConceal(t, bold)
		s.SetCursor(pos(0, 12))
		feedKeys(s, tt.key)
		if got := s.Cursor(); got != tt.want {
			t.Errorf("隠した * から %s = %v, want %v", tt.key, got, tt.want)
		}
	}
	// k で隠した文字に着いたら、後ろに見える文字が無いので前の d へ移し、望みの列は保つ。
	s := setupConceal(t, bold)
	s.SetCursor(pos(1, 12))
	feedKeys(s, "k")
	if got := s.Cursor(); got != pos(0, 10) {
		t.Errorf("k = %v, want 0:10", got)
	}
	feedKeys(s, "j")
	if got := s.Cursor(); got != pos(1, 12) {
		t.Errorf("k j = %v, want 1:12（望みの列を保つ）", got)
	}
}

// lateConceal は、on が true になるまで何も隠さない linkConceal である。拡張機能の一覧が後から届く場面を作る。
type lateConceal struct{ on *bool }

func (c lateConceal) Active() bool { return *c.on }

func (c lateConceal) Hidden(n int, line string, b int) bool {
	return *c.on && linkConceal{}.Hidden(n, line, b)
}

// setupLateConceal は、setup と同じ State に、まだ何も隠さない lateConceal を差し込む。返す関数は、一覧が届いたことにする
// （隠し始めて ConcealChanged を呼ぶ）。
func setupLateConceal(t *testing.T, text string) (*State, func()) {
	t.Helper()
	s := setup(t, text)
	on := new(bool)
	s.Conceal = lateConceal{on: on}
	return s, func() {
		*on = true
		s.ConcealChanged()
	}
}

// 一覧が後から届いたとき、カーソルが隠した文字の上にあれば、後ろの見える文字（無ければ前）へ移し、次のキーは画面に描いたカーソルの文字に働く
// （#532。PR #531 のレビューで、開いてすぐの x、:9998 の後の x、dd と u の後の x が、隠した [ や * を消した）。
// 望みの列は保つ。
//
// req: FR-374
func TestConcealArrivesLater(t *testing.T) {
	tests := []struct {
		name  string
		text  string
		keys  string // 一覧が届く前のキー
		after string // 一覧が届いた後のキー
		want  string
		wantB int // 一覧が届いた直後のカーソルのバイト
	}{
		{"開いてすぐ", "[doc](url) z\nnext", "gg0", "x", "[oc](url) z", 1},
		{":N で行頭がリンクの行へ", "a\nb\n[doc](url) z", ":3<CR>", "x", "[oc](url) z", 1},
		{"G", "a\n[doc](url) z", "G", "x", "[oc](url) z", 1},
		{"dd と u の後", "**強調**の行\nnext", "ggddu", "x", "**調**の行", 2},
		{"行末の隠した *（後ろに見える文字が無ければ前へ）", "text **bold**", "$", "x", "text **bol**", 10},
		{"見える文字の上なら移さない", "x [doc](url) z", "0", "x", " [doc](url) z", 0},
	}
	for _, tt := range tests {
		s, arrive := setupLateConceal(t, tt.text)
		feedKeys(s, tt.keys)
		arrive()
		if got := s.Cursor().Byte; got != tt.wantB {
			t.Errorf("%s: 一覧が届いた後のカーソル = %d, want %d", tt.name, got, tt.wantB)
		}
		feedKeys(s, tt.after)
		if got := s.buf.Line(s.Cursor().Line); got != tt.want {
			t.Errorf("%s: %s = %q, want %q", tt.name, tt.after, got, tt.want)
		}
	}

	// j で一覧の届いていない行へ移った後は、移しても望みの列を保つ。
	s, arrive := setupLateConceal(t, "abcdef\n[doc](url) z\nabcdefghijklmn")
	feedKeys(s, "gg0llllj")
	if got := s.Cursor(); got != pos(1, 4) {
		t.Fatalf("j = %v, want 1:4（まだ隠していない ]）", got)
	}
	arrive()
	if got := s.Cursor(); got != pos(1, 10) {
		t.Errorf("j の後に届く = %v, want 1:10（隠した ](url) の後ろの空白）", got)
	}
	feedKeys(s, "j")
	if got := s.Cursor(); got != pos(2, 4) {
		t.Errorf("届いた後の j = %v, want 2:4（望みの列 4 を保つ）", got)
	}
}

// インサートモードを抜けてから、カーソルが動くかバッファが変わるまでの間に届いた一覧では、隠した文字の上のカーソルを動かさない。
// 行末で **bold** を打って <Esc> を押し、a で続きを打つと、強調の後ろに入る（PR #526 のレビューの必須 1 の再現。Neovim 0.12.5 と同じ）。
// カーソルを動かさないコマンド（yl、zz、: と <Esc>）、回数、レジスターの名前を挟んでも動かさない（PR #534 のレビューの必須 1。
// 1 万行のファイルで <Esc> の後に zz か :w を挟むと、a が強調の内側に入った）。
// カーソルが動いた後（h、j と k で戻る、0 と $ で戻る。<C-o> は internal/editor の TestConcealArrivesLaterEditor）、バッファが変わった後（u、.）に届いた一覧では移す。
//
// req: FR-374, FR-370
func TestConcealArrivesAfterInsert(t *testing.T) {
	tests := []struct {
		name  string
		text  string
		keys  string // 一覧が届く前のキー
		after string // 一覧が届いた後のキー
		want  string
		wantB int // 一覧が届いた直後のカーソルのバイト
	}{
		{"<Esc> の後の a", "text", "A **bold**<Esc>", "aX<Esc>", "text **bold**X", 12},
		{"<Esc> の後の x", "text", "A **bold**<Esc>", "x", "text **bold*", 12},
		{"<Esc> の後の i", "text", "A **bold**<Esc>", "iZ<Esc>", "text **bold*Z*", 12},
		{"リンクの ) の後の a", "see", "A [doc](url)<Esc>", "aW<Esc>", "see [doc](url)W", 13},
		{"閉じの * の後の a", "a * more", "0lli**bold*<Esc>", "aX<Esc>", "a **bold*X* more", 8},
		{"回数の途中", "text", "A **bold**<Esc>2", "x", "text **bold*", 12},
		{"レジスターの名前の途中", "text", "A **bold**<Esc>\"a", "x", "text **bold*", 12},
		{"yl を挟む", "text", "A **bold**<Esc>yl", "aX<Esc>", "text **bold**X", 12},
		{"zz を挟む", "text", "A **bold**<Esc>zz", "aX<Esc>", "text **bold**X", 12},
		{": と <Esc> を挟む", "text", "A **bold**<Esc>:<Esc>", "aX<Esc>", "text **bold**X", 12},
		{"<Esc> の後に動いた", "text", "A **bold**<Esc>h", "x", "text **bol**", 10},
		{"j と k で戻った", "text\nnext line", "ggA **bold**<Esc>jk", "x", "text **bol**", 10},
		{"0 と $ で戻った", "text", "A **bold**<Esc>0$", "x", "text **bol**", 10},
		{"u の後", "text", "A **bold**<Esc>u", "x", "tex", 3},
		{". の後", "text", "A **b**<Esc>.", "x", "text **b** ****", 13},
	}
	for _, tt := range tests {
		s, arrive := setupLateConceal(t, tt.text)
		feedKeys(s, tt.keys)
		arrive()
		if got := s.Cursor().Byte; got != tt.wantB {
			t.Errorf("%s: 一覧が届いた後のカーソル = %d, want %d", tt.name, got, tt.wantB)
		}
		feedKeys(s, tt.after)
		if got := s.buf.Line(s.Cursor().Line); got != tt.want {
			t.Errorf("%s: %s = %q, want %q", tt.name, tt.after, got, tt.want)
		}
	}

	// feed を通らずにカーソルが動いた（呼び出し側の SetCursor）後に届いた一覧では移す（PR #534 のレビューの推奨 1）。
	s, arrive := setupLateConceal(t, "text")
	feedKeys(s, "A **bold**<Esc>")
	s.SetCursor(pos(0, 5))
	arrive()
	if got := s.Cursor().Byte; got != 7 {
		t.Errorf("SetCursor の後に届く = %d, want 7（b）", got)
	}

	// タブを移るなどでインサートモードを抜けたとき（SuspendMode）も、<Esc> と同じく抜けた位置を動かさない（PR #534 のレビューの推奨 2）。
	s, arrive = setupLateConceal(t, "text")
	feedKeys(s, "A **bold**")
	s.SuspendMode()
	arrive()
	if got := s.Cursor().Byte; got != 12 {
		t.Errorf("SuspendMode の後に届く = %d, want 12（動かさない）", got)
	}
}

// 一覧がコマンドラインモードの間か、キーの列の途中（回数、オペレーターの待ち）に届いたら、ノーマルモードかビジュアルモードへ戻ったときか、
// 次のキーを解釈する前に移す（PR #534 のレビューの必須 2。:9998<CR> の直後に : を打ち、<Esc> の後の x が隠した [ を消した）。
//
// req: FR-374
func TestConcealArrivesPending(t *testing.T) {
	tests := []struct {
		name  string
		keys  string // 一覧が届く前のキー
		after string // 一覧が届いた後のキー
		wantB int    // after の前の 1 つ目のキーの後のカーソル（-1 なら見ない）
		first string
		want  string
	}{
		{": の間に届き <Esc> で戻る", ":2<CR>:", "x", 1, "<Esc>", "[oc](url) z"},
		{"回数の途中に届く", ":2<CR>2", "x", -1, "", "[c](url) z"},
		{"オペレーターの待ちに届く", ":2<CR>d", "l", -1, "", "[oc](url) z"},
	}
	for _, tt := range tests {
		s, arrive := setupLateConceal(t, "a\n[doc](url) z")
		feedKeys(s, tt.keys)
		arrive()
		if got := s.Cursor().Byte; got != 0 {
			t.Errorf("%s: 届いた直後のカーソル = %d, want 0（まだ移さない）", tt.name, got)
		}
		if tt.first != "" {
			feedKeys(s, tt.first)
			if got := s.Cursor().Byte; got != tt.wantB {
				t.Errorf("%s: %s の後のカーソル = %d, want %d", tt.name, tt.first, got, tt.wantB)
			}
		}
		feedKeys(s, tt.after)
		if got := s.buf.Line(1); got != tt.want {
			t.Errorf("%s: %s = %q, want %q", tt.name, tt.after, got, tt.want)
		}
	}
}

// ビジュアルモードの選択の途中に一覧が届いたら、選択の動く側の端（カーソル）を後ろの見える文字へ移し、選択の始まり（anchor）も、
// 隠した文字の上なら、選択が画面に見える範囲と編集される範囲がそろう向き（前の端なら後ろ、後ろの端なら前）の見える文字へ移す。
// 続く d は、画面に見える選択の範囲を消す（PR #534 のレビューの必須 2。:9998<CR> の直後の v の後の d が、隠した [ まで消した）。
//
// req: FR-374
func TestConcealArrivesInVisual(t *testing.T) {
	tests := []struct {
		name       string
		text       string
		keys       string
		wantCursor int
		wantAnchor int
		want       string
	}{
		{"動く側の端が隠れる", "x [hoge](url) y", "0lvf(", 13, 1, "xy"},
		{"v の直後（両端が隠した [）", "[doc](url) z", "0v", 1, 1, "[oc](url) z"},
		{"選択の始まりが後ろの端", "[doc](url) z", "0f)v0", 1, 3, "[](url) z"},
	}
	for _, tt := range tests {
		s, arrive := setupLateConceal(t, tt.text)
		feedKeys(s, tt.keys)
		arrive()
		if got := s.Cursor().Byte; got != tt.wantCursor {
			t.Errorf("%s: 一覧が届いた後の選択の端 = %d, want %d", tt.name, got, tt.wantCursor)
		}
		if got := s.visual.anchor.Byte; got != tt.wantAnchor {
			t.Errorf("%s: 一覧が届いた後の選択の始まり = %d, want %d", tt.name, got, tt.wantAnchor)
		}
		feedKeys(s, "d")
		if got := s.buf.Line(0); got != tt.want {
			t.Errorf("%s: d = %q, want %q", tt.name, got, tt.want)
		}
	}
}

// 検索で一覧の届いていない行の隠れる文字に着いた後に一覧が届いて移したときも、検索のモーションの後に移したときと同じく、移す前の位置
// （一致の始まり）から次の検索をする。移した先から N を打つと、同じ一致に戻って、また同じ見える文字へ移されて進まない。
//
// req: FR-374, FR-370
func TestConcealArrivesAfterSearch(t *testing.T) {
	s, arrive := setupLateConceal(t, "abc [hoge](fuga) def [hoge](fuga) g")
	feedKeys(s, "/fuga<CR>")
	if got := s.Cursor().Byte; got != 11 {
		t.Fatalf("/fuga = %d, want 11", got)
	}
	arrive()
	if got := s.Cursor().Byte; got != 16 {
		t.Errorf("一覧が届いた後 = %d, want 16（隠した URL の後ろの空白）", got)
	}
	feedKeys(s, "N")
	if got := s.Cursor().Byte; got != 33 {
		t.Errorf("N = %d, want 33（前の一致が無いので末尾の一致へ回り、その後ろの空白）", got)
	}
	feedKeys(s, "n")
	if got := s.Cursor().Byte; got != 16 {
		t.Errorf("N n = %d, want 16", got)
	}
}

// 一覧が届く前に選んで抜けた選択を、届いた後に gv で選び直すと、抜けたときには見えていて今は隠した文字の上にある端を、
// 選択の中で一覧が届いたとき（TestConcealArrivesInVisual）と同じ見える文字へ移す。続く d は画面に見える選択だけを消す
// （#536。PR #534 の再レビューの推奨 1。:9998<CR> の直後の v、<Esc> の後の gv、d が、隠した [ も消した）。
//
// req: FR-374
func TestConcealArrivesBeforeReselect(t *testing.T) {
	tests := []struct {
		name       string
		keys       string // 一覧が届く前のキー
		after      string // 一覧が届いた後のキー（d の前まで）
		wantCursor int
		wantAnchor int
		want       string
	}{
		{"v、<Esc> の後の gv", ":2<CR>v<Esc>", "gv", 1, 1, "[oc](url) z"},
		{"選択の始まりが後ろの端", ":2<CR>f)v0<Esc>", "gv", 1, 3, "[](url) z"},
		{"gv の後の o", ":2<CR>v<Esc>", "gvo", 1, 1, "[oc](url) z"},
		{"gv の後の l", ":2<CR>v<Esc>", "gvl", 2, 1, "[c](url) z"},
		{"ビジュアルモードの中の gv（今の選択と入れ替える）", ":2<CR>v<Esc>", "$vgv", 1, 1, "[oc](url) z"},
		{"行単位", ":2<CR>V<Esc>", "gv", 1, 1, "a"},
	}
	for _, tt := range tests {
		s, arrive := setupLateConceal(t, "a\n[doc](url) z")
		feedKeys(s, tt.keys)
		arrive()
		feedKeys(s, tt.after)
		if got := s.Cursor().Byte; got != tt.wantCursor {
			t.Errorf("%s: %s の後のカーソル = %d, want %d", tt.name, tt.after, got, tt.wantCursor)
		}
		if got := s.visual.anchor.Byte; got != tt.wantAnchor {
			t.Errorf("%s: %s の後の選択の始まり = %d, want %d", tt.name, tt.after, got, tt.wantAnchor)
		}
		feedKeys(s, "d")
		if got := s.buf.Line(min(1, s.buf.LineCount()-1)); got != tt.want {
			t.Errorf("%s: %sd = %q, want %q", tt.name, tt.after, got, tt.want)
		}
	}

	// 抜けたときにもう隠していた端（va[ で選んだ [）は移さず、選んだときと同じ範囲を選び直す（gv の d は va[ の d と同じ）。
	var direct string
	for i, keys := range []string{"va[d", "va[<Esc>gvd"} {
		s := setupConceal(t, "x [doc](url) y")
		s.SetCursor(pos(0, 3))
		feedKeys(s, keys)
		got := s.buf.Line(0)
		if i == 0 {
			direct = got
		} else if got != direct {
			t.Errorf("%s = %q, want %q（va[d と同じ）", keys, got, direct)
		}
	}
}

// gv で選び直す範囲の全体が後から隠れた（内側に見える文字が無い）ときは、両端を別々に移して交差させず、選択を 1 文字にする。
// その文字は、選び直したカーソルが隠した文字の上にあるときに一覧が届いて移る先（後ろの見える文字）である
// （PR #553 のレビューの必須 1。描画を切った間に ]( を選び、入れてから gvd を打つと、前後の e と空白を両方とも消して x [hogy になった）。
// 範囲に見える文字が 1 つでも残るときは、これまでどおり両端をそれぞれ見える文字へ移す。
//
// req: FR-374
func TestConcealReselectAllHidden(t *testing.T) {
	const text = "x [hoge](fuga/piyo.html) y"
	tests := []struct {
		name       string
		keys       string // 一覧が届く前のキー（描画を切った間に選ぶのと同じ）
		wantCursor int
		wantAnchor int
		want       string
	}{
		{"]( を選ぶ", "f]vl<Esc>", 24, 24, "x [hoge](fuga/piyo.html)y"},
		{"]( を逆向きに選ぶ", "f(vh<Esc>", 24, 24, "x [hoge](fuga/piyo.html)y"},
		{"vi( で URL を選ぶ", "f(vi(<Esc>", 24, 24, "x [hoge](fuga/piyo.html)y"},
		{"見える e が残る（当たらない）", "fevl<Esc>", 6, 6, "x [hog](fuga/piyo.html) y"},
		{"見える文字を挟む（当たらない）", "f[vf]<Esc>", 6, 3, "x [](fuga/piyo.html) y"},
		{"行単位（1 文字にせず、端の列だけを行の中で移す）", "f]Vl<Esc>", 6, 24, ""},
	}
	for _, tt := range tests {
		s, arrive := setupLateConceal(t, text)
		feedKeys(s, tt.keys)
		arrive()
		feedKeys(s, "gv")
		if got := s.Cursor().Byte; got != tt.wantCursor {
			t.Errorf("%s: gv の後のカーソル = %d, want %d", tt.name, got, tt.wantCursor)
		}
		if got := s.visual.anchor.Byte; got != tt.wantAnchor {
			t.Errorf("%s: gv の後の選択の始まり = %d, want %d", tt.name, got, tt.wantAnchor)
		}
		feedKeys(s, "d")
		if got := s.buf.Line(0); got != tt.want {
			t.Errorf("%s: gvd = %q, want %q", tt.name, got, tt.want)
		}
	}
}

// gv が移す端は選択の内側へだけ移し、行をまたぐ選択では、次の行と前の行の文字と、選択の中の改行の位置も選択の中として探す。
// 行末まで隠れた連なりから始まって改行をまたぐ選択で、始まりを選択の外の前の見える文字へ移さない
// （PR #553 の再レビューの必須 1。[doc](url) の f]v$ の後の gvd が、選択の外の c も消した）。
//
// req: FR-374
func TestConcealReselectAcrossLines(t *testing.T) {
	const text = "本文**bold**\n[doc](url)\na [l](u) b [m](v) c"
	tests := []struct {
		name string
		keys string // 一覧が届く前のキー（描画を切った間に選ぶのと同じ）
		want string // gvd の後のバッファ
	}{
		{"f]v$（](url) と改行。改行だけを消す）", "jf]v$<Esc>", "本文**bold**\n[doc](url)a [l](u) b [m](v) c"},
		{"f]vj（](url)、改行、次の行の頭。改行から見える l までを消す）", "jf]vj<Esc>", "本文**bold**\n[doc](url)](u) b [m](v) c"},
		{"$hvj（閉じの **、改行、次の行の頭。改行から見える c までを消す）", "$hvj<Esc>", "本文**bold**](url)\na [l](u) b [m](v) c"},
	}
	for _, tt := range tests {
		s, arrive := setupLateConceal(t, text)
		feedKeys(s, tt.keys)
		arrive()
		feedKeys(s, "gvd")
		if got := s.buf.Text(); got != tt.want {
			t.Errorf("%s: gvd = %q, want %q", tt.name, got, tt.want)
		}
	}
}

// 行単位の選択の gv は、選ぶ行の集まりを変えない。端の列だけをその行の中の見える文字へ移す
// （PR #553 の 3 回目のレビューの必須。行頭の隠れた [ にある終わりの端を前の行の改行へ移し、0Vj の後の gvd が 1 行だけを消した）。
//
// req: FR-374
func TestConcealReselectLinewise(t *testing.T) {
	const text = "x\n[a](b) one\n[c](d) two\n[e](f) three\nlast"
	tests := []struct {
		name  string
		keys  string // 一覧が届く前のキー
		after string // 一覧が届いた後のキー
		want  string
	}{
		{"0Vj の gvd", "j0Vj<Esc>", "gvd", "x\n[e](f) three\nlast"},
		{"0V2j の gvd", "j0V2j<Esc>", "gvd", "x\nlast"},
		{"0Vk の gvd", "jj0Vk<Esc>", "gvd", "x\n[e](f) three\nlast"},
		{"0Vj の gvy（ggP で見る）", "j0Vj<Esc>", "gvyggP", "[a](b) one\n[c](d) two\nx\n[a](b) one\n[c](d) two\n[e](f) three\nlast"},
		{"0Vj の gv>", "j0Vj<Esc>", "gv>", "x\n\t[a](b) one\n\t[c](d) two\n[e](f) three\nlast"},
		{"0Vj の gv<Esc> の後の :'<,'>d", "j0Vj<Esc>", "gv<Esc>:'<lt>,'>d<CR>", "x\n[e](f) three\nlast"},
	}
	for _, tt := range tests {
		s, arrive := setupLateConceal(t, text)
		feedKeys(s, tt.keys)
		arrive()
		feedKeys(s, tt.after)
		if got := s.buf.Text(); got != tt.want {
			t.Errorf("%s: %q, want %q", tt.name, got, tt.want)
		}
	}
}

// gv の性質を、隠した範囲のある文書の無作為な選択で確かめる（PR #553 の 3 回目のレビューが go test -overlay で流した確かめ）。
// 一覧が届く前に選んで抜け、届いた後に gv で選び直した選択が、文字単位なら次を満たす。
//   - (a) 元の選択の範囲の中に収まる（元の選択に見える位置が 1 つも無い場合を除く）
//   - (b) 元の選択の中の見える位置を全部含む
//   - (c) 両端が見える位置の上にある（行のすべての文字が隠れた行を除く）
//   - (d) 行の外や文字の途中を指さない
//
// 見える位置は、隠していない文字と、選択の中の改行の位置（行末の後）である（visibleWithin）。行単位なら、選ぶ行の集まりが元と同じである。
//
// req: FR-374
func TestConcealReselectRandom(t *testing.T) {
	pieces := []string{"**b**", "`c`", "[l](u)", "本", "文", "x", "y", " ", "**強調**", "[](v)"}
	r := rand.New(rand.NewPCG(536, 553)) //nolint:gosec // テストの入力を作るだけで、暗号には使わない
	for iter := range 3000 {
		var lines []string
		for range 1 + r.IntN(4) {
			var b strings.Builder
			for range r.IntN(5) {
				b.WriteString(pieces[r.IntN(len(pieces))])
			}
			lines = append(lines, b.String())
		}
		text := strings.Join(lines, "\n")
		s, arrive := setupLateConceal(t, text)
		posAt := func() buffer.Position {
			n := r.IntN(len(lines))
			var cands []int
			for b := 0; b < len(lines[n]); b = nextChar(lines[n], b) {
				cands = append(cands, b)
			}
			cands = append(cands, len(lines[n]))
			return pos(n, cands[r.IntN(len(cands))])
		}
		a, h := posAt(), posAt()
		linewise := r.IntN(4) == 0
		if linewise {
			s.mode = ModeVisualLine
		} else {
			s.mode = ModeVisual
		}
		s.parser.SetVisual(true)
		s.visual.anchor, s.visual.head, s.cursor = a, h, h
		start, end, _, _ := s.Selection()
		feedKeys(s, "<Esc>")
		arrive()
		feedKeys(s, "gv")
		ns, ne, lw, ok := s.Selection()
		where := func() string {
			return fmt.Sprintf("#%d %q anchor=%v head=%v linewise=%v → %v..%v", iter, text, a, h, linewise, ns, ne)
		}
		if !ok || lw != linewise {
			t.Fatalf("%s: gv がビジュアルモードに入らない", where())
		}
		if linewise {
			if ns.Line != start.Line || ne.Line != end.Line {
				t.Errorf("%s: 行が %d..%d から変わった", where(), start.Line, end.Line)
			}
			continue
		}
		for _, p := range []buffer.Position{ns, ne} {
			line := s.line(p.Line)
			if p.Byte > len(line) || p.Byte < len(line) && !utf8.RuneStart(line[p.Byte]) {
				t.Errorf("%s: (d) %v が行の外か文字の途中", where(), p)
			}
		}
		var visible []buffer.Position
	scan:
		for p := start; !end.Less(p); {
			if !s.hidden(p) {
				visible = append(visible, p)
			}
			line := s.line(p.Line)
			switch {
			case p.Byte < len(line):
				p.Byte = nextChar(line, p.Byte)
			case p.Line < s.lastLine():
				p = pos(p.Line+1, 0)
			default:
				break scan
			}
		}
		if len(visible) == 0 {
			if ns != ne {
				t.Errorf("%s: 見える位置の無い選択が 1 文字にならない", where())
			}
			continue
		}
		if ns.Less(start) || end.Less(ne) {
			t.Errorf("%s: (a) 元の選択 %v..%v の外へ出た", where(), start, end)
		}
		if visible[0].Less(ns) || ne.Less(visible[len(visible)-1]) {
			t.Errorf("%s: (b) 見える位置 %v..%v を含まない", where(), visible[0], visible[len(visible)-1])
		}
		if s.hidden(ns) || s.hidden(ne) {
			t.Errorf("%s: (c) 端が隠した文字の上", where())
		}
	}
}

// マクロの再生が外部のコマンドを待って止まった間に一覧が届いたら、ノーマルモードのカーソルを見える文字へ移し、続き（ContinueReplay）の
// x は見える文字に働く。記録のときに一覧が届いてから x を打ったのと同じ結果になる（#536 の 2 件目の確かめ）。
// 待つ間に一覧が届かなければ、続きの x は隠れていない [ を消す（再生の間は画面を描かないので、窓の外の行の一覧は届かない。
// docs/vim-differences.md）。
// このテストは、#536 の前からの動き（ConcealChanged と ContinueReplay）を記録するもので、#536 の直し（concealReselect）を外しても通る。
//
// req: FR-374
func TestConcealArrivesDuringReplay(t *testing.T) {
	for _, tt := range []struct {
		name   string
		arrive bool
		want   string
	}{
		{"待つ間に届く", true, "[oc](url) z"},
		{"待つ間に届かない", false, "doc](url) z"},
	} {
		s, arrive := setupLateConceal(t, "a\n[doc](url) z")
		s.registers.named[0] = Register{Text: ":2\r:.!cat\rx", keys: editcmd.MustParseKeys(":2<CR>:.!cat<CR>x"), filled: true}
		res := feedKeys(s, "@a")
		last := res[len(res)-1]
		if last.Shell == nil {
			t.Fatalf("%s: 再生が外部のコマンドを求めない", tt.name)
		}
		if fin := s.FinishShell(last.Shell, []byte("[doc](url) z\n"), 0, nil); fin.Err != nil {
			t.Fatalf("%s: FinishShell: %v", tt.name, fin.Err)
		}
		if tt.arrive {
			arrive()
		}
		if r := s.ContinueReplay(last.Remaining); r.Err != nil {
			t.Fatalf("%s: ContinueReplay: %v", tt.name, r.Err)
		}
		if got := s.buf.Line(1); got != tt.want {
			t.Errorf("%s: @a = %q, want %q", tt.name, got, tt.want)
		}
	}
}
