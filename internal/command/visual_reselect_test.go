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
// 回数（使わない）、Vim でもマークがずれない編集（マークの行より後ろの dd と J、行の中の x、i、:s、u など）、ドットリピート、マクロを含む。
// マークの行やそれより前の行を足す、消す、つなぐ、変える編集の後の gv は、マークを編集でずらさないので Vim と違う。
// それらのケースは TestVisualReselectAfterLineEdit に、この実装の結果と Vim の結果を並べて置いた。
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
	{"a|bcd\nefgh\nijkl", "jvl<Esc>jddgvd", "abcd\neh", "1:1", "v:fg", "v:U", ":", ":", "v:A"},
	{"a|bcd\nefgh\nijkl", "jvl<Esc>ddgvd", "abcd\nil", "1:1", "v:jk", "v:U", ":", ":", "v:A"},
	{"a|bcd\nefgh\nijkl", "jVj<Esc>ddgvd", "abcd", "0:0", "V:efgh\n", "v:U", ":", ":", "v:A"},
	{"a|bcd\nefgh\nijkl", "jVj<Esc>Gddgvd", "abcd", "0:0", "V:efgh\n", "v:U", ":", ":", "v:A"},
	{"a|bcd\nefgh\nijkl", "jVj<Esc>jdGgvd", "abcd", "0:0", "V:efgh\n", "v:U", ":", ":", "v:A"},
	{"a|bcd\nefgh\nijkl", "jvl<Esc>0xgvd", "abcd\nf\nijkl", "1:0", "v:gh", "v:U", ":", ":", "v:A"},
	{"a|bcd\nefgh\nijkl", "jvl<Esc>0iXY<Esc>gvd", "abcd\nXfgh\nijkl", "1:1", "v:Ye", "v:U", ":", ":", "v:A"},
	{"a|bcd\nefgh\nijkl", "jlvl<Esc>$xgvd", "abcd\nefijkl", "1:2", "v:g\n", "v:U", ":", ":", "v:A"},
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
	{"a|bcd\nefgh\nijkl", "jvl<Esc>ggddugvd", "abcd\neh\nijkl", "1:1", "v:fg", "v:U", ":", ":", "v:A"},
	{"a|bcd\nefgh\nijkl", "jVk<Esc>Ggv<Esc>", "abcd\nefgh\nijkl", "0:1", "v:U", "v:U", ":", ":", "v:A"},
	{"a|bcd\nefgh\nijkl", "jvk<Esc>Ggv<Esc>", "abcd\nefgh\nijkl", "0:1", "v:U", "v:U", ":", ":", "v:A"},
	{"a|bcd\nefgh\nijkl", "xvl<Esc>jgv<Esc>.", "ac\nefgh\nijkl", "0:1", "v:d", "v:U", ":", ":", "v:A"},
	{"a|bcd\nefgh\nijkl", "vl<Esc>jvgv<Esc>", "abcd\nefgh\nijkl", "0:2", "v:U", "v:U", ":", ":", "v:A"},
	{"a|bcd\nefgh\nijkl", "vj$<Esc>ggv<Esc>gvd", "bcd\nefgh\nijkl", "0:0", "v:a", "v:U", ":", ":", "v:A"},
	{"a|bcd\nefgh\nijkl", "vl<Esc>jVgvy", "abcd\nefgh\nijkl", "0:1", "v:bc", "v:U", ":", ":", "v:A"},
	{"a|bcd\nefgh\nijkl", "Vj<Esc>gv:s/^/X/<CR>", "Xabcd\nXefgh\nijkl", "1:0", "v:U", "v:U", ":", ":", "v:A"},
	{"a|bcd\nefgh\nijkl", "jvl<Esc>jkJgvd", "abcd\neh ijkl", "1:1", "v:fg", "v:U", ":", ":", "v:A"},
	{"a|bcd\nefgh\nijkl", "vl<Esc>3gvd", "ad\nefgh\nijkl", "0:1", "v:bc", "v:U", ":", ":", "v:A"},
}

// gv が、直前のビジュアルモードの選択を同じモードで選び直し、ビジュアルモードの中では今の選択と入れ替える。
// 選び直す範囲は、マーク '< と '>（Ex のアドレスの '<,'> と同じ位置）である。
//
// req: FR-341
func TestVimVisualReselect(t *testing.T) {
	runVimCases(t, visualReselectCases)
}

// マークの行やそれより前の行を足す、消す、つなぐ、変える編集の後と、アンドゥの後の gv は、マーク '< と '> を編集でずらさないので
// Vim 9.1 と違う（docs/vim-differences.md。PR #504 のレビューで、ずらす形を取り下げた）。gv はマークの行と列をそのまま選び、
// 行がバッファの外を指していれば最後の行に丸める。
// want は、この実装の結果である。Vim の結果は vim にある（2026-12-02 に Vim 9.1 で確かめた）。
//
// req: FR-341
func TestVisualReselectAfterLineEdit(t *testing.T) {
	tests := []struct{ text, keys, want, vim string }{
		{"a|bcd\nefgh\nijkl", "jvl<Esc>ggOx<Esc>gvd", "x\nad\nefgh\nijkl", "x\nabcd\neh\nijkl"},
		{"a|bcd\nefgh\nijkl", "jvl<Esc>ggddgvd", "efgh\nil", "eh\nijkl"},
		{"a|bcd\nefgh\nijkl", "jvl<Esc>ggJgvd", "abcd efgh\nil", "abcd eh\nijkl"},
		{"|abcd\nefgh\nijkl", "vl<Esc>xjvl<Esc>ugvd", "abcd\neh\nijkl", "cd\nefgh\nijkl"},
		// マークの行そのものを消す、変える、前の行へつなぐ編集の後（PR #504 の再レビューの推奨 1）。
		{"|abcd\nefgh\nijkl\nmnop", "Vj<Esc>:'<lt>,'>d<CR>gvd", "", "mnop"},
		{"|abcd\nefgh\nijkl\nmnop", "vjcX<Esc>gvd", "jkl\nmnop", "fgh\nijkl\nmnop"},
		{"|abcd\nefgh\nijkl", "jlvl<Esc>kJgvd", "abcd efgh\nil", "abcd eh\nijkl"},
		// 最後の行の dd の後。Vim は '< がバッファの外なので gv が失敗する。この実装は最後の行に丸めて選ぶ（再レビューの推奨 2）。
		{"|abcd\nefgh", "Gvl<Esc>ddgvd", "cd", "abcd"},
		// ビジュアルモードの J の後（#384）。Vim は J でつないだ行のマークを前の行へずらすので、gv はつないだ 1 行を選ぶ。
		// この実装はマークの行をそのまま選ぶので、つないだ行の次の行まで選ぶ。
		{"|abcd\nefgh\nijkl\nmnop", "VjJgvd", "mnop", "ijkl\nmnop"},
		{"|abcd\nefgh\nijkl\nmnop", "jVjJgvd", "abcd", "abcd\nmnop"},
	}
	for _, tt := range tests {
		t.Run(tt.text+"/"+tt.keys, func(t *testing.T) {
			s := setup(t, tt.text)
			feedKeys(s, tt.keys)
			if got := s.buf.Text(); got != tt.want {
				t.Errorf("text = %q, want %q（Vim 9.1 は %q）", got, tt.want, tt.vim)
			}
		})
	}
}

// markRangeCases は、編集の後の Ex のアドレスの '<,'> が Vim 9.1 と同じ行を指すことの、Vim と突き合わせたケースである
// （PR #504 のレビューの必須 2 と 3。main でも同じ結果で、マークを編集でずらす形にしたときに壊れた）。
// 取り方は visualReselectCases と同じで、Neovim 0.12.5 とも一致した（2026-12-02）。
var markRangeCases = []vimCase{
	// dd で消した行を u で戻した後（必須 2）。
	{"|abcd\nefgh\nijkl\nmnop", "jVj<Esc>ggjddu:'<lt>,'>d<CR>", "abcd\nmnop", "1:0", "V:efgh\nijkl\n", "v:U", ":", ":", "v:A"},
	// 行を分ける編集（インサートモードの <CR>、文字単位の複数行の P）の後（必須 3）。
	{"|abcd\nefgh", "llvl<Esc>0a<CR><Esc>:'<lt>,'>d<CR>", "bcd\nefgh", "0:0", "V:a\n", "v:U", ":", ":", "v:A"},
	{"|abcd\nefgh\nijkl", "jlvl<Esc>0i<CR><Esc>:'<lt>,'>d<CR>", "abcd\nefgh\nijkl", "1:0", "V:\n", "v:U", ":", ":", "v:A"},
	{"|abcd\nefgh\nijkl\nmnop", "vjy<Esc>ggjvl<Esc>0P:'<lt>,'>d<CR>", "abcd\neefgh\nijkl\nmnop", "1:0", "V:abcd\n", "v:U", ":", ":", "v:A"},
}

// 編集の後の '<,'> が、Vim 9.1 と同じ行を指す（gv を足したときに変えていない）。
//
// req: FR-341
func TestVimMarkRangeAfterEdit(t *testing.T) {
	runVimCases(t, markRangeCases)
}

// 範囲を置き換えるフィルター（:'<,'>!sort -r）の後も、'<,'> は同じ 3 行を指し、gv も同じ行を選ぶ（PR #504 のレビューの必須 1）。
// Vim 9.1 と Neovim 0.12.5 は Xijkl、Xefgh、Xabcd、mnop になる（2026-12-02 に確かめた）。
//
// req: FR-341
func TestMarkRangeAfterFilter(t *testing.T) {
	s := setup(t, "|abcd\nefgh\nijkl\nmnop")
	feedKeys(s, "Vjj<Esc>")
	if res := runShellLine(s, "'<,'>!sort -r"); res.Err != nil {
		t.Fatal(res.Err)
	}
	feedKeys(s, ":'<lt>,'>s/^/X/<CR>")
	if got, want := s.buf.Text(), "Xijkl\nXefgh\nXabcd\nmnop"; got != want {
		t.Errorf("text = %q, want %q", got, want)
	}
	feedKeys(s, "gv")
	if start, end, linewise, ok := s.Selection(); !ok || !linewise || start.Line != 0 || end.Line != 2 {
		t.Errorf("selection = %s-%s linewise %v ok %v, want lines 0-2", start, end, linewise, ok)
	}
}

// 利用者の操作でない編集（拡張機能の buffer/edit、整形）の後の ShiftPositions は、マーク '< と '> を動かさない。
// 全体を同じ内容で置き換える編集の後も、'<,'> と gv は同じ行を指す（PR #504 のレビューの必須 1。main と同じ）。
//
// req: FR-341
func TestVisualReselectShiftPositions(t *testing.T) {
	s := setup(t, "|abcd\nefgh\nijkl\nmnop")
	feedKeys(s, "jVj<Esc>")
	all := buffer.Range{End: buffer.Position{Line: 3, Byte: 4}}
	tx := buffer.Transaction{BaseVersion: s.buf.Version(), Edits: []buffer.Edit{{Range: all, Text: "abcd\nefgh\nijkl\nmnop"}}}
	if _, err := s.buf.Apply(tx); err != nil {
		t.Fatal(err)
	}
	// editor の shiftKept と同じく、置き換えた範囲の内側の位置は範囲の始まりへ寄せる。
	s.ShiftPositions(func(p buffer.Position) (buffer.Position, bool) {
		if all.Start.Less(p) && p.Less(all.End) {
			return all.Start, true
		}
		return p, false
	})
	ls, _ := s.mark('<')
	le, _ := s.mark('>')
	if ls != 1 || le != 2 {
		t.Errorf("marks = %d, %d, want 1, 2", ls, le)
	}
	feedKeys(s, "gv")
	start, end, linewise, ok := s.Selection()
	if !ok || !linewise || start.Line != 1 || end.Line != 2 {
		t.Errorf("selection = %s-%s linewise %v ok %v, want lines 1-2", start, end, linewise, ok)
	}
}
