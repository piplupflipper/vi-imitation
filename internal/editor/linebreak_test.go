package editor

import (
	"strings"
	"testing"

	"github.com/piplupflipper/vi-imitation/internal/option"
)

// lineBreakFile は、単語の切れ目での折り返し（FR-385）の確かめに使うファイルの中身である。
// 1 行目から 4 行目は、nvim 0.12.5 の突き合わせに使ったものと同じにした（41 列の見た目の行は、1 行目が 40 列と 41 列、3 行目が 40 列、39 列、11 列）。
func lineBreakFile() string {
	return strings.Join([]string{
		"The quick brown fox jumps over the lazy dog and keeps running far away from here.",
		"short",
		"Lorem ipsum dolor sit amet, consectetur adipiscing elit, sed do eiusmod tempor incididunt.",
		"last",
		"日本語の文章は文字ごとに切れます。行頭に句読点は置きません。「括弧」も同じです。",
	}, "\n") + "\n"
}

// 単語の切れ目で折り返したときの gj、gk、$、回数の付いた gj と gk の行き先と、マウスで押した位置を、nvim 0.12.5（--clean、41 列、:set linebreak）の
// 結果と比べる（本体に g0 と g$ は無い）。
// 期待値は、2026-12-04 に nvim --headless で :set columns=41 linebreak にして :normal でキーを打ち、nvim_win_get_cursor を読んだ値である
// （位置は 0 から数えた行とバイト）。見た目の行の後ろの隙間に望みの列が掛かると、その見た目の行の最後の文字（空白）に着く。
// 和文の行（5 行目）は、nvim が和文を空白まで 1 語にするので突き合わせず、本体の決め（文字ごとに切れ、禁則が効く）の値にした。
//
// req: FR-157, FR-385
func TestLineBreakDisplayMotion(t *testing.T) {
	dir := writeFiles(t, map[string]string{"a.txt": lineBreakFile()})
	term := newFakeTerm()
	term.w, term.h = 41, 14
	h := startTerm(t, term, Config{WorkDir: dir, Options: map[string]option.Value{
		option.LineWrapEnabled: option.BoolValue(true), option.LineWrapWordBreak: option.BoolValue(true),
		option.MouseEnabled: option.BoolValue(true),
	}}, "a.txt")
	h.settle()
	h.screenHas("単語の切れ目で折り返す", strings.Join([]string{
		"The quick brown fox jumps over the lazy",
		"dog and keeps running far away from here.",
		"short",
		"Lorem ipsum dolor sit amet, consectetur",
		"adipiscing elit, sed do eiusmod tempor",
		"incididunt.",
		"last",
		"日本語の文章は文字ごとに切れます。行頭に",
		"句読点は置きません。「括弧」も同じです。",
	}, "\n"))
	tests := []struct{ keys, pos string }{
		{"1Ggj", "0:40"},
		{"1G$gk", "0:39"},
		{"1G30lgj", "0:70"},
		{"1G38lgj", "0:78"},
		{"1Ggjgj", "1:0"},
		{"1G2gjgk", "0:40"},
		{"1G39lgjgk", "0:39"},
		{"3Ggj", "2:40"},
		{"3G35lgj", "2:75"},
		{"3G39lgj", "2:78"}, // 2 つ目の見た目の行は 39 列なので、望みの列 39 は隙間に掛かり、最後の空白に着く
		{"2Ggk", "0:40"},
		{"2G4lgk", "0:44"},
		{"4Ggk", "2:79"},
		{"3G$gj", "3:3"},
		{"1G$", "0:80"},
		{"1G38lgjgj", "1:4"},
		// 和文の行: 1 つ目の見た目の行は 40 列（「に」まで）、2 つ目の見た目の行は 40 列。
		{"5Ggj", "4:60"},
		{"5G$gk", "4:57"},
	}
	for _, tt := range tests {
		h.keys("<Esc>" + tt.keys)
		h.settle()
		if got := h.cursor().String(); got != tt.pos {
			t.Errorf("%s: カーソル = %s, want %s", tt.keys, got, tt.pos)
		}
	}
	// 隙間（3 行目の 2 つ目の見た目の行の 39 列目と 40 列目）を押すと、その見た目の行の最後の文字（空白）へ移る。
	// 画面の 0 行目はタブの行なので、3 行目の見た目の行は画面の 4 行目から描く。
	h.keys("<Esc>gg")
	h.settle()
	h.click(5, 40)
	if got := h.cursor().String(); got != "2:78" {
		t.Errorf("隙間を押した位置 = %s, want 2:78", got)
	}
	h.click(6, 3)
	if got := h.cursor().String(); got != "2:82" {
		t.Errorf("3 つ目の見た目の行を押した位置 = %s, want 2:82", got)
	}
	// :set nolinebreak で文字の切れ目に戻り、:set linebreak で単語の切れ目に戻る。
	h.keys("<Esc>:set nolinebreak<CR>")
	h.screenHas("文字の切れ目で折り返す", "The quick brown fox jumps over the lazy d\nog and keeps running far away from here.")
	h.keys("1Ggj")
	h.settle()
	if got := h.cursor().String(); got != "0:41" {
		t.Errorf("nolinebreak の gj = %s, want 0:41", got)
	}
	h.keys(":set linebreak<CR>")
	h.screenHas("単語の切れ目に戻す", "The quick brown fox jumps over the lazy\ndog and")
}
