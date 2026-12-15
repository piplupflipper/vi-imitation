package command

import (
	"errors"
	"slices"
	"testing"

	"github.com/piplupflipper/vi-imitation/internal/editcmd"
	"github.com/piplupflipper/vi-imitation/internal/input"
)

// newStartCommandLineState は、既定のキー（<Space>ln が :rename を入れて止まる）に加えて、
// ノーマルモードの <C-d>（既定の half-page-down を置き換える）に、コマンドラインに "dup.line " を入れて止まる操作（editcmd.CommandLineExtension）を割り当てた State を返す。
// :dup.line は fakeExt の拡張機能のコマンドである（newExtCommandState）。
func newStartCommandLineState(t *testing.T, text string) (*State, *fakeExt) {
	t.Helper()
	km := extKeymap(t)
	err := km.Override(input.Binding{
		Kind: input.BindAction, Modes: input.MapNormal, Keys: editcmd.MustParseKeys("<C-d>"),
		Ref: editcmd.Ref{ID: "dup.line ", Extension: editcmd.CommandLineExtension}, NextMode: editcmd.ModeCommandLine,
	})
	if err != nil {
		t.Fatal(err)
	}
	ext := &fakeExt{}
	s := newExtCommandState(t, text, ext)
	s.parser = input.NewParser(km)
	return s, ext
}

// 既定のキー <leader>ln は、操作 rename を呼ばずに、コマンドラインに "rename " を入れて止まる。
// <Esc> で何も実行せずにノーマルモードへ戻り、ドットリピートの記録は前のままである。
//
// req: FR-95
func TestStartCommandLineRename(t *testing.T) {
	s, ext := newStartCommandLineState(t, "abc\ndef")
	feedKeys(s, "x<Space>ln")
	if s.Mode() != ModeCommandLine || s.CommandLine() != "rename " || s.CommandLineType() != ':' {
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
	if s.Mode() != ModeNormal || s.CommandLine() != "" || !slices.Equal(got, []string{"rename "}) {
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
