package ex

import (
	"strings"
	"testing"

	"github.com/piplupflipper/vi-imitation/internal/buffer"
)

// 行の範囲は、閉じた範囲の端まで広げる。:g の cmd の中と、:0r では広げない。外部のコマンドの出力も、広げた範囲に入れる。
// 3〜5 行目を閉じた 8 行のバッファで確かめる。":2,3-1d"、":g" の "+1"、引数の回数（:d 1 など）のほかは、2026-12-23 に Neovim 0.12.5 と
// 同じ規則であることを確かめた（違いは docs/vim-differences.md）。
//
// req: FR-469
func TestClosedFoldRange(t *testing.T) {
	for _, tc := range []struct {
		line int // カーソルの行（1 から数える）
		cmd  string
		want string
	}{
		{3, "d", "1 2 6 7 8"},
		{1, "4d", "1 2 6 7 8"},
		{1, "2,3d", "1 6 7 8"},
		{1, "5,6d", "1 2 7 8"},
		{3, ".,.+1d", "1 2 7 8"},
		{3, ".,.+2d", "1 2 8"},
		{1, "3;+1d", "1 2 7 8"},
		{1, "2,3-1d", "1 3 4 5 6 7 8"},
		{3, "d 1", "1 2 6 7 8"},
		{3, "d 2", "1 2 7 8"},
		{1, "2d 2", "1 6 7 8"},
		{3, "s/$/x/", "1 2 3x 4x 5x 6 7 8"},
		{3, "s/$/x/ 2", "1 2 3x 4x 5x 6x 7 8"},
		{3, "/[4-7]/d", "1 2 3 4 5 7 8"}, // 閉じた範囲の行からの検索は、範囲の外から探す
		{3, "?[1-5]?d", "1 3 4 5 6 7 8"},
		{1, "/4/d", "1 2 6 7 8"},
		{1, "g/4/d", "1 2 3 5 6 7 8"},
		{1, "g/3/.,.+1d", "1 2 5 6 7 8"},
		{3, ".!x", "1 2 o 6 7 8"},
		{3, "r !x", "1 2 3 4 5 o 6 7 8"},
	} {
		b := buffer.New("1\n2\n3\n4\n5\n6\n7\n8\n")
		var pending int
		st := &State{ClosedFold: func(line int, chs []buffer.Change) (int, int, bool) {
			pending = len(chs)
			return 2, 4, line >= 2 && line <= 4
		}}
		res, err := Execute(b, st, tc.line-1, tc.cmd)
		if err != nil {
			t.Errorf(":%s = %v", tc.cmd, err)
			continue
		}
		if res.Shell != nil {
			if _, err := res.Shell.Finish(b, st, tc.line-1, []byte("o\n"), 0); err != nil {
				t.Errorf(":%s = %v", tc.cmd, err)
			}
		}
		var got []string
		for l := range b.LineCount() {
			got = append(got, b.Line(l))
		}
		if g := strings.Join(got, " "); g != tc.want {
			t.Errorf("%d 行目で :%s = %s, want %s", tc.line, tc.cmd, g, tc.want)
		}
		if pending != 0 {
			t.Errorf(":%s: 変更の前に %d 個の変更を渡した", tc.cmd, pending)
		}
	}

	// 1 行目からの範囲を閉じていても、:0r は範囲の前に入れ、アンドゥの後のカーソルを 1 行目にする。
	b := buffer.New("1\n2\n3\n")
	st := &State{ClosedFold: func(line int, _ []buffer.Change) (int, int, bool) { return 0, 1, line <= 1 }}
	res, err := Execute(b, st, 0, "0r !x")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := res.Shell.Finish(b, st, 0, []byte("o\n"), 0); err != nil {
		t.Fatal(err)
	}
	if got := b.Text(); got != "o\n1\n2\n3" {
		t.Errorf(":0r !x = %q", got)
	}
	if _, ok := b.Undo(); !ok {
		t.Fatal(":0r !x を取り消せない")
	}
	if u := b.LastUndo(); !u.HasCursor || u.Cursor.Line != 0 {
		t.Errorf(":0r !x のアンドゥのカーソル = %+v, want 0 行目", u)
	}

	// :g の cmd の中では、結果を使わないので、閉じた範囲を引かない。引くたびに、それまでの変更の数に比例した時間がかかる。
	b = buffer.New("1\n2\n3\n4\n5\n6\n")
	asked := 0
	st = &State{ClosedFold: func(line int, chs []buffer.Change) (int, int, bool) {
		if len(chs) > 0 {
			asked++
		}
		return line, line, false
	}}
	if _, err := Execute(b, st, 0, "g/[1-4]/.,/[56]/+1-1s/$/x/"); err != nil {
		t.Fatal(err)
	}
	if asked != 0 {
		t.Errorf(":g の cmd の中で、閉じた範囲を %d 回引いた", asked)
	}

	// 2 つ目のコマンドの範囲を引くときは、1 つ目が適用した変更を渡す。
	b = buffer.New("1\n2\n3\n4\n")
	var seen []int
	st = &State{ClosedFold: func(line int, chs []buffer.Change) (int, int, bool) {
		seen = append(seen, len(chs))
		return line, line, false
	}}
	if _, err := Execute(b, st, 0, "d|d"); err != nil {
		t.Fatal(err)
	}
	if n := len(seen); n == 0 || seen[0] != 0 || seen[n-1] != 1 {
		t.Errorf(":d|d が渡した変更の数 = %v, want 0 で始まり 1 で終わる", seen)
	}
}
