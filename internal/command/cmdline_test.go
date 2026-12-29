package command

import (
	"errors"
	"reflect"
	"slices"
	"testing"

	"github.com/piplupflipper/vi-imitation/internal/command/ex"
)

// コマンドラインモードは、入力中の文字列を CommandLine で見せ、<CR> で ex.Execute に渡す。
// :w のようなエディタの動作は Result.Actions で返る。
//
// req: FR-01
func TestCommandLine(t *testing.T) {
	s := setup(t, "|abc")
	feedKeys(s, ":wq foo<BS>")
	if s.Mode() != ModeCommandLine || s.CommandLine() != "wq fo" {
		t.Fatalf("mode = %v, line = %q", s.Mode(), s.CommandLine())
	}
	rs := feedKeys(s, "<CR>")
	want := []ex.Action{{Kind: ex.ActionWrite, File: "fo"}, {Kind: ex.ActionQuit}}
	if got := rs[0].Actions; !reflect.DeepEqual(got, want) {
		t.Errorf("Actions = %+v", got)
	}
	if s.Mode() != ModeNormal || s.CommandLine() != "" {
		t.Errorf("mode = %v, line = %q", s.Mode(), s.CommandLine())
	}
}

// <C-w> は前の単語を、<C-u> はすべてを消す。空の行で打ってもコマンドラインを抜けず、続けて打てる。
// 検索の入力でも同じである。期待値は、2026-12-29 に手元の Vim 9.1 で getcmdline() と getcmdtype() を取って確かめた。
//
// req: FR-527
func TestCommandLineDeleteKeys(t *testing.T) {
	for _, tt := range []struct {
		keys string
		typ  rune
		want string
	}{
		{":rename foo<C-w>", ':', "rename "},
		{":rename foo<C-w>bar", ':', "rename bar"},
		{":rename foo<C-u>", ':', ""},
		{":rename 顧客の一覧<C-w><C-w>", ':', "rename 顧客"},
		{":rename 名前<C-w>", ':', "rename "},
		{":s/a b/c d/<C-w><C-w><C-w>", ':', "s/a b/"},
		{`/foo\ bar<C-w>`, '/', `foo\ `},
		{`/foo\ bar<C-w><C-w>`, '/', "foo"},
		{"?foo bar<C-u>", '?', ""},
		{":<C-w>", ':', ""},
		{":<C-u>", ':', ""},
		{"/<C-w>", '/', ""},
		{"?<C-u>", '?', ""},
		{":foo<C-u><C-w><C-u>x", ':', "x"},
		// ビジュアルモードと回数の付いた : が入れた範囲も消す。
		{"v:s<C-w>", ':', "'<,'>"},
		{"v:s<C-w><C-w>", ':', ""},
		{"2:<C-u>", ':', ""},
	} {
		s := setup(t, "|abc\ndef")
		feedKeys(s, tt.keys)
		if s.Mode() != ModeCommandLine || s.CommandLineType() != tt.typ || s.CommandLine() != tt.want {
			t.Errorf("%s: mode = %v, type = %q, line = %q, want %q", tt.keys, s.Mode(), s.CommandLineType(), s.CommandLine(), tt.want)
		}
	}
}

// <C-w> と <C-u> はマクロに記録され、再生では、再生した時点の行を同じ規則で消す。
//
// req: FR-527
func TestCommandLineDeleteKeysMacro(t *testing.T) {
	s := setup(t, "|abc abc\nabc abc\nabc abc")
	feedKeys(s, "qa:foo<C-u>s/abc/x y<C-w>z/<CR>q")
	if got, want := s.buf.Text(), "x z abc\nabc abc\nabc abc"; got != want {
		t.Fatalf("記録の後 = %q, want %q", got, want)
	}
	feedKeys(s, "j@aj@@")
	if got, want := s.buf.Text(), "x z abc\nx z abc\nx z abc"; got != want {
		t.Errorf("再生の後 = %q, want %q", got, want)
	}
}

// 囲みの関数名、文字列、タグの入力欄でも、<C-w> は前の単語を、<C-u> はすべてを消す。空の入力欄で打っても取り消さない。
//
// req: FR-527
func TestSurroundInputDeleteKeys(t *testing.T) {
	for _, tt := range []struct{ keys, want string }{
		{"saiwffoo bar<C-u>baz<CR>", "baz(abc)"},
		{"saiwfa.b<C-w>c<CR>", "a.c(abc)"},
		{"saiwf<C-w><C-u>baz<CR>", "baz(abc)"},
		{"saiwia b<C-w>c<CR>x<C-u><C-u>d<CR>", "a cabcd"},
		{"saiwtdiv open<C-w><C-w>p<CR>", "<p>abc</p>"},
	} {
		s := setup(t, "|abc")
		feedKeys(s, tt.keys)
		if got := s.buf.Text(); got != tt.want || s.Mode() != ModeNormal {
			t.Errorf("%s = %q（mode = %v）, want %q", tt.keys, got, s.Mode(), tt.want)
		}
	}
}

// <C-w> と <C-u> の後の <Up> は、消した後の行で始まる履歴をたどる。<C-u> で空にした行は、<Esc> で履歴に積まない。
//
// req: FR-527, FR-447
func TestCommandLineDeleteKeysHistory(t *testing.T) {
	s := setup(t, "|abc")
	addHistory(t, s, ':', "echo 1", "eval 2", "echo 3")
	for _, tt := range []struct{ keys, want string }{
		{":echo x<C-w><Up>", "echo 3"},
		{":echo x<C-w><Up><Up>", "echo 1"},
		{":zzz<C-u><Up><Up>", "eval 2"},
		// 呼び出した行を消した後は、今たどっている位置から、消した後の行で探す。
		{":ec<Up><C-w><Up>", "echo 1"},
		{":ec<Up><C-u><Up>", "eval 2"},
	} {
		if got := lineAfter(s, tt.keys); got != tt.want {
			t.Errorf("%s = %q, want %q", tt.keys, got, tt.want)
		}
		feedKeys(s, "<C-u><Esc>")
	}
	if got, want := histTexts(s, ':'), []string{"echo 1", "eval 2", "echo 3"}; !slices.Equal(got, want) {
		t.Errorf("履歴 = %q, want %q", got, want)
	}
}

// 行の編集を呼び出し側が持つ場合は、確定した文字列を ExecuteCommandLine に渡す。
// Ex の誤りは Err で返り、:d が消した行はレジスターに入る。
//
// req: FR-01, FR-04
func TestExecuteCommandLine(t *testing.T) {
	s := setup(t, "|a\nb\nc")
	feedKeys(s, "x")
	var exErr *ex.Error
	if r := s.ExecuteCommandLine("q"); !errors.As(r.Err, &exErr) || exErr.Code != ex.CodeNoWrite {
		t.Errorf("q: err = %v", r.Err)
	}
	r := s.ExecuteCommandLine("2,3d x")
	if r.Err != nil || len(r.Changes) != 1 {
		t.Fatalf("2,3d: %+v", r)
	}
	if reg, _ := s.registers.Get('x'); reg.Text != "b\nc" || !reg.Linewise {
		t.Errorf("x = %+v", reg)
	}
	if got := s.Cursor().String(); got != "0:0" {
		t.Errorf("cursor = %s", got)
	}
}

// 範囲の ";" で移したカーソルは、誤りで終わっても残り、列は元のバイトの位置を行に収めて保つ（Vim 9.1 と同じ、issue #57）。
//
// req: FR-01
func TestCommandLineSemicolonCursor(t *testing.T) {
	s := setup(t, "  aaaa\n  bbbbbbb\n  ccc|cccc\n  dd\ne")
	if r := s.ExecuteCommandLine("2;9d"); r.Err == nil {
		t.Fatal("2;9d: want E16")
	}
	if got := s.Cursor().String(); got != "1:5" {
		t.Errorf("2;9d: cursor = %s, want 1:5", got)
	}
	if r := s.ExecuteCommandLine("4;/zzz/d"); r.Err == nil {
		t.Fatal("4;/zzz/d: want E486")
	}
	if got := s.Cursor().String(); got != "3:3" {
		t.Errorf("4;/zzz/d: cursor = %s, want 3:3", got)
	}
}

// ビジュアルモードの : は、選択した行の範囲 '<,'> を入力した状態で始まり、その範囲に働く。
//
// req: FR-01
func TestVisualCommandLine(t *testing.T) {
	s := setup(t, "a\n|b\nc\nd")
	feedKeys(s, "vj:")
	if s.CommandLine() != "'<,'>" {
		t.Fatalf("line = %q", s.CommandLine())
	}
	feedKeys(s, "s/$/!/<CR>")
	if got := s.buf.Text(); got != "a\nb!\nc!\nd" {
		t.Errorf("text = %q", got)
	}
}

// ノーマルモードの回数を付けた : は、カーソルの行から回数の行の範囲を入力した状態で始まる。ビジュアルモードでは回数を使わない。
// 期待値は、2026-12-29 に Vim 9.1 の getcmdline() で確かめた。
//
// req: FR-01
func TestCountedCommandLine(t *testing.T) {
	for _, tt := range []struct{ keys, want string }{
		{":", ""},
		{"0:", ""},
		{"1:", "."},
		{"3:", ".,.+2"},
		{"99:", ".,.+98"},
		{`3"a:`, ".,.+2"},
		{`2"a3:`, ".,.+5"},
		{"vj3:", "'<,'>"},
	} {
		s := setup(t, "a\n|b\nc\nd\ne")
		feedKeys(s, tt.keys)
		if s.Mode() != ModeCommandLine || s.CommandLine() != tt.want {
			t.Errorf("%s: モード %v、コマンドライン %q, want %q", tt.keys, s.Mode(), s.CommandLine(), tt.want)
		}
	}
	s := setup(t, "a\n|b\nc\nd\ne")
	feedKeys(s, "3:d<CR>")
	if got := s.buf.Text(); got != "a\ne" {
		t.Errorf("3:d の後の本文 = %q", got)
	}
}

// ビジュアルモードの選択は Selection で読める。o で端を入れ替える。
//
// req: FR-01
func TestSelection(t *testing.T) {
	s := setup(t, "ab|c\ndef")
	if _, _, _, ok := s.Selection(); ok {
		t.Error("ノーマルモードで選択がある")
	}
	feedKeys(s, "vjh")
	start, end, linewise, ok := s.Selection()
	if !ok || start != pos(0, 2) || end != pos(1, 1) || linewise {
		t.Errorf("Selection = %v %v %v %v", start, end, linewise, ok)
	}
	feedKeys(s, "oV")
	start, end, linewise, _ = s.Selection()
	if start != pos(0, 2) || end != pos(1, 1) || !linewise || s.Cursor() != pos(0, 2) {
		t.Errorf("Selection = %v %v %v, cursor %v", start, end, linewise, s.Cursor())
	}
}

// 逆順の範囲の :3,1d は確認を求め（Result.Confirm）、y の答えで続きを実行する。n なら何もしない。
//
// req: FR-08
func TestCommandLineConfirm(t *testing.T) {
	s := setup(t, "|a\nb\nc\nd")
	r := s.ExecuteCommandLine("3,1d")
	if r.Confirm == nil || r.Confirm.Prompt == "" {
		t.Fatalf("3,1d: Confirm = %+v, err = %v", r.Confirm, r.Err)
	}
	if got := s.buf.Text(); got != "a\nb\nc\nd" {
		t.Fatalf("確認の前に消した: %q", got)
	}
	if no := s.Confirm(r.Confirm, false); no.Err != nil || len(no.Changes) != 0 {
		t.Errorf("n: %+v", no)
	}
	r = s.ExecuteCommandLine("3,1d")
	r = s.Confirm(r.Confirm, true)
	if r.Err != nil || len(r.Changes) != 1 {
		t.Fatalf("y: %+v", r)
	}
	if got := s.buf.Text(); got != "d" {
		t.Errorf("text = %q", got)
	}
	if reg, _ := s.registers.Get(0); reg.Text != "a\nb\nc" {
		t.Errorf("\" = %+v", reg)
	}
}
