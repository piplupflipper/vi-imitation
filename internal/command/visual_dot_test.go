package command

import "testing"

// visualDotCases は、ビジュアルモードのヤンクを挟んだドットリピートを、Vim 9.1 と突き合わせたケースである（#167）。
//
// 期待値の形と入力の前のレジスターは vimCase と同じである。ただし Vim は Ex モードでない起動
// （`vim -Nu NONE -i NONE -n --not-a-term -c 'source <script>'`）で動かし、ケースごとに setline() の後で
// keys を feedkeys(keys, "xt") で入力した。
//
// ヤンクは . の対象ではないので、. は直前の変更（vld、vlc）の範囲の大きさ（2 文字）に働く。
// ヤンクの範囲の大きさ（vllly の 4 文字、Vy の行単位）は使わない。
var visualDotCases = []vimCase{
	{"|abcdefghij", "vld0vllly0.", "efghij", "0:0", "v:cd", "v:cdef", ":", "v:cd", "v:A"},
	{"|abcdefghij", "vld0Vy.", "efghij", "0:0", "v:cd", "V:cdefghij\n", ":", "v:cd", "v:A"},
	{"|abcdefghij", "vlcX<Esc>0vllly0.", "Xdefghij", "0:0", "v:Xc", "v:Xcde", ":", "v:Xc", "v:A"},
	{"|abcdefghij", "vld0vllly0u0.", "cdefghij", "0:0", "v:ab", "v:cdef", ":", "v:ab", "v:A"},
}

// ビジュアルモードのヤンクの後の . は、直前の変更の範囲の大きさを使う。
//
// req: FR-06
func TestVimVisualDotAfterYank(t *testing.T) {
	runVimCases(t, visualDotCases)
}

// ビジュアルモードの c と C の後の . は、その c で選んだ範囲の大きさを使う。前のオペレーターの範囲の大きさは使わない。
// 入力を始めた c は、操作の終わりには . の対象にならず、インサートモードを抜けるときに、範囲の大きさと組で記録するためである。
// 期待値は、2027-01-02 に Vim 9.1 で取った（vim -Nu NONE -n -i NONE --not-a-term で、feedkeys(keys, "xt") を実行した）。
//
// req: FR-06
func TestVimVisualDotAfterChange(t *testing.T) {
	for _, tt := range []struct {
		text, keys, want string
		line, col        int
	}{
		{"abcdefghijklmn", "vldvllcX<Esc>l.", "XXijklmn", 0, 1},
		{"abcdefghijklmn", "vllldvlcX<Esc>l.", "XXijklmn", 0, 1},
		{"ab\ncd\nef\ngh\nij", "vldjVjcX<Esc>j.", "\nX\nX", 2, 0},
		{"ab\ncd\nef\ngh\nij", "VjdvcX<Esc>j.", "Xf\nXh\nij", 1, 0},
		{"ab\ncd\nef\ngh\nij", "vdjvjCX<Esc>j.", "b\nX\nX", 2, 0},
		{"ab cd ef gh", "vldwcwX<Esc>wvllcY<Esc>0.", "YYgh", 0, 0},
	} {
		s := setup(t, "|"+tt.text)
		feedKeys(s, tt.keys)
		if got := s.buf.Text(); got != tt.want || s.Cursor() != pos(tt.line, tt.col) {
			t.Errorf("%q の %s: text = %q, カーソル = %v, want %q, %d:%d", tt.text, tt.keys, got, s.Cursor(), tt.want, tt.line, tt.col)
		}
	}
}
