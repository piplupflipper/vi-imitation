package command

import (
	"errors"
	"slices"
	"testing"

	"github.com/piplupflipper/vi-imitation/internal/editcmd"
	"github.com/piplupflipper/vi-imitation/internal/input"
)

// newStartCommandLineState は、既定のキー（<Space>ln が :rename と現在の名前を入れて止まる）に加えて、
// ノーマルモードの <C-d> と <C-u>（既定の half-page-down と half-page-up を置き換える）に、コマンドラインに "dup.line " を入れて止まる操作と、
// "dup.line " とカーソルの位置の識別子を入れて止まる操作（editcmd.CommandLineExtension）を割り当てた State を返す。
// :dup.line は fakeExt の拡張機能のコマンドである（newExtCommandState）。
func newStartCommandLineState(t *testing.T, text string) (*State, *fakeExt) {
	t.Helper()
	km := extKeymap(t)
	for keys, id := range map[string]string{"<C-d>": "dup.line ", "<C-u>": "dup.line " + editcmd.CommandLineIdentifier} {
		err := km.Override(input.Binding{
			Kind: input.BindAction, Modes: input.MapNormal, Keys: editcmd.MustParseKeys(keys),
			Ref: editcmd.Ref{ID: id, Extension: editcmd.CommandLineExtension}, NextMode: editcmd.ModeCommandLine,
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	ext := &fakeExt{}
	s := newExtCommandState(t, text, ext)
	s.parser = input.NewParser(km)
	return s, ext
}

// 既定のキー <leader>ln は、提供者を呼ばずに、コマンドラインに "rename " と現在の名前を入れて止まる。
// <Esc> で何も実行せずにノーマルモードへ戻り、ドットリピートの記録は前のままである。
//
// req: FR-95, FR-520
func TestStartCommandLineRename(t *testing.T) {
	s, ext := newStartCommandLineState(t, "abc\ndef")
	feedKeys(s, "x<Space>ln")
	if s.Mode() != ModeCommandLine || s.CommandLine() != "rename bc" || s.CommandLineType() != ':' {
		t.Fatalf("<Space>ln: mode = %v, cmdline = %q", s.Mode(), s.CommandLine())
	}
	feedKeys(s, "foo<Esc>")
	if s.Mode() != ModeNormal || s.CommandLine() != "" || s.buf.Text() != "bc\ndef" || len(ext.calls) != 0 {
		t.Fatalf("<Esc>: mode = %v, cmdline = %q, text = %q, calls = %q", s.Mode(), s.CommandLine(), s.buf.Text(), ext.calls)
	}
	// . は <Space>ln の前の x を繰り返す。
	feedKeys(s, ".")
	if got := s.buf.Text(); got != "c\ndef" {
		t.Errorf(".: text = %q", got)
	}
}

// 現在の名前は、カーソルの位置の識別子（target.IdentifierAt）である。カーソルが識別子の上に無ければ "rename " だけを入れる。
//
// req: FR-520
func TestStartCommandLineIdentifier(t *testing.T) {
	for _, tt := range []struct{ text, keys, want string }{
		{"foo_bar(baz)", "", "rename foo_bar"},
		{"foo_bar(baz)", "fr", "rename foo_bar"},
		{"foo_bar(baz)", "f(", "rename "},
		{"foo_bar(baz)", "$", "rename "},
		{"  foo", "", "rename "},
		{"  foo", "$", "rename foo"},
		{"x.名前 = 1", "f名", "rename 名前"},
		{"func test顧客の一覧() {", "f顧", "rename test顧客の一覧"},
		{"", "", "rename "},
	} {
		s, _ := newStartCommandLineState(t, tt.text)
		feedKeys(s, tt.keys+"<Space>ln")
		if s.Mode() != ModeCommandLine || s.CommandLine() != tt.want {
			t.Errorf("%q で %s<Space>ln: mode = %v, cmdline = %q, want %q", tt.text, tt.keys, s.Mode(), s.CommandLine(), tt.want)
		}
	}
}

// 現在の名前を入れたコマンドラインでも、行の編集、入力の履歴、マクロは、: で打った行と同じに働く。
// <BS> は末尾から 1 文字ずつ消し、<Up> は入っている行で始まる履歴をたどる。<Esc> で終えた行も履歴に積む。
// マクロは打ったキーを記録し、再生では、再生の時点のカーソルの位置の識別子が入る。
//
// req: FR-520
func TestStartCommandLineIdentifierEdit(t *testing.T) {
	s, ext := newStartCommandLineState(t, "foo\nbar")
	feedKeys(s, "<Space>ln<BS>x<Esc>")
	if s.Mode() != ModeNormal || s.CommandLine() != "" || s.buf.Text() != "foo\nbar" {
		t.Fatalf("<Esc>: mode = %v, cmdline = %q, text = %q", s.Mode(), s.CommandLine(), s.buf.Text())
	}
	feedKeys(s, ":rename foo2<Esc>:rename other<Esc><Space>ln<Up>")
	if got := s.CommandLine(); got != "rename foo2" {
		t.Errorf("<Space>ln<Up> = %q, want %q", got, "rename foo2")
	}
	feedKeys(s, "<Down>")
	if got := s.CommandLine(); got != "rename foo" {
		t.Errorf("<Space>ln<Up><Down> = %q, want %q", got, "rename foo")
	}
	feedKeys(s, "<BS><BS><BS><Up><Up>")
	if got := s.CommandLine(); got != "rename foo2" {
		t.Errorf("名前を消した後の <Up><Up> = %q, want %q", got, "rename foo2")
	}
	feedKeys(s, "<Esc>")

	feedKeys(s, "qa<C-u>2<CR>qG@a")
	if want := []string{"action dup.line foo2", "action dup.line bar2"}; !slices.Equal(ext.calls, want) || s.Mode() != ModeNormal {
		t.Errorf("qa<C-u>2<CR>qG@a: calls = %q, want %q, mode = %v", ext.calls, want, s.Mode())
	}
}

// CommandLineCheck が誤りを返せば、コマンドラインへ入らずに、その誤りを操作の失敗にする（提供者の無いバッファの <leader>ln）。
//
// req: FR-95
func TestStartCommandLineCheck(t *testing.T) {
	s, _ := newStartCommandLineState(t, "abc")
	var got []string
	s.CommandLineCheck = func(text string) error {
		got = append(got, text)
		return errors.New("rename の提供者がありません")
	}
	r := feedKeys(s, "<Space>ln")
	if err := r[len(r)-1].Err; err == nil || err.Error() != "rename の提供者がありません" {
		t.Errorf("err = %v", err)
	}
	if s.Mode() != ModeNormal || s.CommandLine() != "" || !slices.Equal(got, []string{"rename <identifier>"}) {
		t.Errorf("mode = %v, cmdline = %q, checked = %q", s.Mode(), s.CommandLine(), got)
	}
	// : で打ったコマンドラインは確かめない。
	feedKeys(s, ":")
	if s.Mode() != ModeCommandLine || len(got) != 1 {
		t.Errorf(":: mode = %v, checked = %q", s.Mode(), got)
	}
}

// コマンドラインに入れた文字列に、続けて打った文字を足して <CR> で実行する（: で打ったときと同じ口）。
// 実行した Ex コマンドはドットリピートに記録しない。マクロには打ったキーを記録し、再生でも同じく実行する。
//
// req: FR-95
func TestStartCommandLineExecute(t *testing.T) {
	s, ext := newStartCommandLineState(t, "ab\ncd")
	for _, r := range feedKeys(s, "<C-d>x<CR>") {
		if r.Err != nil {
			t.Fatalf("err = %v", r.Err)
		}
	}
	if got := s.buf.Text(); got != "ab\nab\ncd" || !slices.Equal(ext.calls, []string{"action dup.line x"}) || s.Mode() != ModeNormal {
		t.Fatalf("<C-d>x<CR>: text = %q, calls = %q, mode = %v", s.buf.Text(), ext.calls, s.Mode())
	}
	// . は <C-d> を繰り返さない（記録が無いので何もしない）。
	feedKeys(s, ".")
	if len(ext.calls) != 1 {
		t.Errorf(".: calls = %q", ext.calls)
	}

	s, ext = newStartCommandLineState(t, "ab\ncd")
	feedKeys(s, "qa<C-d>x<CR>qj@a")
	if got := s.buf.Text(); got != "ab\nab\nab\ncd" || len(ext.calls) != 2 || s.Mode() != ModeNormal {
		t.Errorf("@a: text = %q, calls = %q, mode = %v", got, ext.calls, s.Mode())
	}
}
