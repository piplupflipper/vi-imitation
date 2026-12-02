package command

import (
	"testing"

	"github.com/piplupflipper/vi-imitation/internal/buffer"
)

// visualReselectCases は、gv（直前のビジュアルモードの選択を選び直す）の結果を、Vim 9.1 と突き合わせたケースである（#371）。
//
// 期待値の形と入力の前のレジスターは vimCase と同じである。Vim は Ex モードでない起動（`vim -Nu NONE -n --not-a-term`）で、
// マーク '< と '> が前のケースから残らないようにケースごとに別のプロセスで動かし、setline() の後でアンドゥの履歴を消してから、
// keys を feedkeys(keys, "xt") で入力した。
// 同じ手順を Neovim 0.12.5（`nvim --clean -n --headless`）でも流し、バッファ、カーソル、レジスターを比べた（2026-12-02）。
// 違ったのは 9 件で、どれも Neovim の 'nostartofline' で gg、G、行単位の d の後の列が 0 にならないことによるもので、
// gv が選び直す範囲の違いではない。期待値は Vim に合わせた。
//
// 文字単位と行単位の選択、選択の向き、$ で行末まで選んだ選択、一度も選んでいないときの gv、ビジュアルモードの中の gv（入れ替え）、
// 回数（使わない）、行を足す編集（O、P、u）と消す編集（dd、dG、:1d、行をまたぐ d）、行をつなぐ J、行の中の編集（x、i、:s。列はずらさない）、
// ドットリピート、マクロを含む。
// gv の後の y は、FR-129 で Vim と違うカーソルになるので、visualYankDiffs に値を置いた。
// Vim で突き合わせたが表から除いたケースが 2 件ある。gv の後の d の . が行末の改行まで消すこと（vl<Esc>gvd.）は、
// gv を使わない vld. でも同じく Vim と違う（ビジュアルモードのドットリピートの範囲の扱い。gv とは別の食い違い）。
// ビジュアルモードの中の q（vl<Esc>jvqagvqd）は、このエディタではノーマルモードだけのキーである。
var visualReselectCases = []vimCase{
	{"ab|c\n\nde\nfg", "v<Esc>gvd", "ab\n\nde\nfg", "0:1", "v:c", "v:U", ":", ":", "v:A"},
	{"a|bcd\nefgh\nijkl", "vl<Esc>gvd", "ad\nefgh\nijkl", "0:1", "v:bc", "v:U", ":", ":", "v:A"},
	{"a|bcd\nefgh\nijkl", "vl<Esc>jgvd", "ad\nefgh\nijkl", "0:1", "v:bc", "v:U", ":", ":", "v:A"},
	{"a|bcd\nefgh\nijkl", "vj<Esc>Ggvd", "agh\nijkl", "0:1", "v:bcd\nef", "v:U", ":", ":", "v:A"},
	{"a|bcd\nefgh\nijkl", "Vj<Esc>Ggvd", "ijkl", "0:0", "V:abcd\nefgh\n", "v:U", ":", ":", "v:A"},
	{"a|bcd\nefgh\nijkl", "vl<Esc>gv<Esc>", "abcd\nefgh\nijkl", "0:2", "v:U", "v:U", ":", ":", "v:A"},
	{"a|bcd\nefgh\nijkl", "vl<Esc>gvy", "abcd\nefgh\nijkl", "0:1", "v:bc", "v:U", ":", ":", "v:A"},
	{"a|bcd\nefgh\nijkl", "jvl<Esc>kgv<Esc>", "abcd\nefgh\nijkl", "1:2", "v:U", "v:U", ":", ":", "v:A"},
	{"a|bcd\nefgh\nijkl", "lvh<Esc>gv<Esc>", "abcd\nefgh\nijkl", "0:1", "v:U", "v:U", ":", ":", "v:A"},
	{"a|bcd\nefgh\nijkl", "lvh<Esc>gvd", "ad\nefgh\nijkl", "0:1", "v:bc", "v:U", ":", ":", "v:A"},
	{"a|bcd\nefgh\nijkl", "gvd", "abcd\nefgh\nijkl", "0:1", "v:U", "v:U", ":", ":", "v:A"},
	{"a|bcd\nefgh\nijkl", "gvx", "acd\nefgh\nijkl", "0:1", "v:b", "v:U", ":", ":", "v:A"},
	{"a|bcd\nefgh\nijkl", "vj$<Esc>gvd", "aijkl", "0:1", "v:bcd\nefgh\n", "v:U", ":", ":", "v:A"},
	{"a|bcd\nefgh\nijkl", "vj$<Esc>gvjd", "a", "0:0", "v:bcd\nefgh\nijkl", "v:U", ":", ":", "v:A"},
	{"a|bcd\nefgh\nijkl", "vl<Esc>jVgvd", "ad\nefgh\nijkl", "0:1", "v:bc", "v:U", ":", ":", "v:A"},
	{"a|bcd\nefgh\nijkl", "vl<Esc>jVgvgvd", "abcd\nijkl", "1:0", "V:efgh\n", "v:U", ":", ":", "v:A"},
	{"a|bcd\nefgh\nijkl", "vl<Esc>jVgv<Esc>", "abcd\nefgh\nijkl", "0:2", "v:U", "v:U", ":", ":", "v:A"},
	{"a|bcd\nefgh\nijkl", "vl<Esc>jVgvgv<Esc>", "abcd\nefgh\nijkl", "1:2", "v:U", "v:U", ":", ":", "v:A"},
	{"a|bcd\nefgh\nijkl", "vl<Esc>jvlgvd", "ad\nefgh\nijkl", "0:1", "v:bc", "v:U", ":", ":", "v:A"},
	{"a|bcd\nefgh\nijkl", "vgvd", "acd\nefgh\nijkl", "0:1", "v:b", "v:U", ":", ":", "v:A"},
	{"a|bcd\nefgh\nijkl", "vld0gvd", "aefgh\nijkl", "0:1", "v:d\n", "v:U", ":", ":", "v:A"},
	{"a|bcd\nefgh\nijkl", "vlyjgvd", "ad\nefgh\nijkl", "0:1", "v:bc", "v:U", ":", ":", "v:A"},
	{"a|bcd\nefgh\nijkl", "jvl<Esc>ggOx<Esc>gvd", "x\nabcd\neh\nijkl", "2:1", "v:fg", "v:U", ":", ":", "v:A"},
	{"a|bcd\nefgh\nijkl", "jvl<Esc>ggddgvd", "eh\nijkl", "0:1", "v:fg", "v:U", ":", ":", "v:A"},
	{"a|bcd\nefgh\nijkl", "jvl<Esc>jddgvd", "abcd\neh", "1:1", "v:fg", "v:U", ":", ":", "v:A"},
	{"a|bcd\nefgh\nijkl", "jvl<Esc>ddgvd", "abcd\nil", "1:1", "v:jk", "v:U", ":", ":", "v:A"},
	{"a|bcd\nefgh\nijkl", "jVj<Esc>ddgvd", "abcd", "0:0", "V:efgh\n", "v:U", ":", ":", "v:A"},
	{"a|bcd\nefgh\nijkl", "jVj<Esc>Gddgvd", "abcd", "0:0", "V:efgh\n", "v:U", ":", ":", "v:A"},
	{"a|bcd\nefgh\nijkl", "jVj<Esc>jdGgvd", "abcd", "0:0", "V:efgh\n", "v:U", ":", ":", "v:A"},
	{"a|bcd\nefgh\nijkl", "jvl<Esc>0xgvd", "abcd\nf\nijkl", "1:0", "v:gh", "v:U", ":", ":", "v:A"},
	{"a|bcd\nefgh\nijkl", "jvl<Esc>0iXY<Esc>gvd", "abcd\nXfgh\nijkl", "1:1", "v:Ye", "v:U", ":", ":", "v:A"},
	{"a|bcd\nefgh\nijkl", "jlvl<Esc>$xgvd", "abcd\nefijkl", "1:2", "v:g\n", "v:U", ":", ":", "v:A"},
	{"a|bcd\nefgh\nijkl", "jlvl<Esc>kJgvd", "abcd ef\nijkl", "0:6", "v:gh", "v:U", ":", ":", "v:A"},
	{"a|bcd\nefgh\nijkl", "jvl<Esc>ugvd", "abcd\neh\nijkl", "1:1", "v:fg", "v:U", ":", ":", "v:A"},
	{"a|bcd\nefgh\nijkl", "vl<Esc>jgvdj.", "ad\neh\nijkl", "1:1", "v:fg", "v:U", ":", ":", "v:A"},
	{"a|bcd\nefgh\nijkl", "vl<Esc>qagvdqj@a", "aefgh\nijkl", "0:1", "v:d\n", "v:U", ":", ":", "v:gvd"},
	{"a|bcd\nefgh\nijkl", "vl<Esc>jqagvqd", "ad\nefgh\nijkl", "0:1", "v:bc", "v:U", ":", ":", "v:gv"},
	{"a|bcd\nefgh\nijkl", "ggvG$<Esc>jgvd", "", "0:0", "v:abcd\nefgh\nijkl", "v:U", ":", ":", "v:A"},
	{"a|bcd\nefgh\nijkl", "ggvG$ygvd", "", "0:0", "v:abcd\nefgh\nijkl", "v:U", ":", ":", "v:A"},
	{"a|bcd\nefgh\nijkl", "ggVG<Esc>gvd", "", "0:0", "V:abcd\nefgh\nijkl\n", "v:U", ":", ":", "v:A"},
	{"a|bcd\nefgh\nijkl", "Vj<Esc>2gvd", "ijkl", "0:0", "V:abcd\nefgh\n", "v:U", ":", ":", "v:A"},
	{"a|bcd\nefgh\nijkl", "vl<Esc>:s/b/XYZ/<CR>gvd", "aZcd\nefgh\nijkl", "0:1", "v:XY", "v:U", ":", ":", "v:A"},
	{"a|bcd\nefgh\nijkl", "vjl<Esc>ggdGiab<Esc>gvd", "a", "0:0", "v:b", "v:U", ":", ":", "v:A"},
	{"a|bcd\nefgh\nijkl", "Vj<Esc>ggdGiab<Esc>gvd", "", "0:0", "V:ab\n", "v:U", ":", ":", "v:A"},
	{"ab|cdef\nabcdef\nabcdef\nabcdef", "vjjdgvy", "abdef\nabcdef", "0:2", "v:def", "v:U", ":", ":", "v:A"},
	{"ab|cdef\nabcdef\nabcdef\nabcdef", "vjjdjgvy", "abdef\nabcdef", "0:2", "v:def", "v:U", ":", ":", "v:A"},
	{"ab|cdef\nabcdef\nabcdef\nabcdef\nxyz", "vjjdjgvd", "ab\nabcdef\nxyz", "0:1", "v:def", "v:U", ":", ":", "v:A"},
	{"a|bcd\nefgh\nijkl", "jvl<Esc>ggyyPgvd", "abcd\nabcd\neh\nijkl", "2:1", "v:fg", "v:U", ":", ":", "v:A"},
	{"a|bcd\nefgh\nijkl", "jvl<Esc>ggddugvd", "abcd\neh\nijkl", "1:1", "v:fg", "v:U", ":", ":", "v:A"},
	{"a|bcd\nefgh\nijkl", "jvl<Esc>:1d<CR>gvd", "eh\nijkl", "0:1", "v:fg", "v:U", ":", ":", "v:A"},
	{"a|bcd\nefgh\nijkl", "jVk<Esc>Ggv<Esc>", "abcd\nefgh\nijkl", "0:1", "v:U", "v:U", ":", ":", "v:A"},
	{"a|bcd\nefgh\nijkl", "jvk<Esc>Ggv<Esc>", "abcd\nefgh\nijkl", "0:1", "v:U", "v:U", ":", ":", "v:A"},
	{"a|bcd\nefgh\nijkl", "xvl<Esc>jgv<Esc>.", "ac\nefgh\nijkl", "0:1", "v:d", "v:U", ":", ":", "v:A"},
	{"a|bcd\nefgh\nijkl", "vl<Esc>jvgv<Esc>", "abcd\nefgh\nijkl", "0:2", "v:U", "v:U", ":", ":", "v:A"},
	{"a|bcd\nefgh\nijkl", "vj$<Esc>ggv<Esc>gvd", "bcd\nefgh\nijkl", "0:0", "v:a", "v:U", ":", ":", "v:A"},
	{"a|bcd\nefgh\nijkl", "vl<Esc>jVgvy", "abcd\nefgh\nijkl", "0:1", "v:bc", "v:U", ":", ":", "v:A"},
	{"a|bcd\nefgh\nijkl", "Vj<Esc>gv:s/^/X/<CR>", "Xabcd\nXefgh\nijkl", "1:0", "v:U", "v:U", ":", ":", "v:A"},
	{"a|bcd\nefgh\nijkl", "jvl<Esc>ggJgvd", "abcd eh\nijkl", "0:6", "v:fg", "v:U", ":", ":", "v:A"},
	{"a|bcd\nefgh\nijkl", "jvl<Esc>jkJgvd", "abcd\neh ijkl", "1:1", "v:fg", "v:U", ":", ":", "v:A"},
	{"a|bcd\nefgh\nijkl", "vl<Esc>3gvd", "ad\nefgh\nijkl", "0:1", "v:bc", "v:U", ":", ":", "v:A"},
}

// gv が、直前のビジュアルモードの選択を同じモードで選び直し、ビジュアルモードの中では今の選択と入れ替える。
// 選び直す範囲は、編集で行が増減したときに Vim 9.1 と同じくずれる。
//
// req: FR-341
func TestVimVisualReselect(t *testing.T) {
	runVimCases(t, visualReselectCases)
}

// 利用者の操作でない編集（拡張機能の buffer/edit）の後の ShiftPositions は、gv が選び直す範囲も同じずれで動かす。
//
// req: FR-341
func TestVisualReselectShiftPositions(t *testing.T) {
	s := setup(t, "a|bcd\nefgh")
	feedKeys(s, "vl<Esc>")
	// 先頭に 1 行足した編集に当たるずれ。
	tx := buffer.Transaction{BaseVersion: s.buf.Version(), Edits: []buffer.Edit{{Text: "x\n"}}}
	if _, err := s.buf.Apply(tx); err != nil {
		t.Fatal(err)
	}
	s.ShiftPositions(func(p buffer.Position) (buffer.Position, bool) {
		return buffer.Position{Line: p.Line + 1, Byte: p.Byte}, false
	})
	feedKeys(s, "gv")
	start, end, linewise, ok := s.Selection()
	if !ok || linewise || start.String() != "1:1" || end.String() != "1:2" {
		t.Errorf("selection = %s-%s linewise %v ok %v, want 1:1-1:2", start, end, linewise, ok)
	}
}
