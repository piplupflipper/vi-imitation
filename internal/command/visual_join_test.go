package command

import "testing"

// visualJoinCases は、ビジュアルモードの J と gJ（選んだ行をつなぐ）と、ノーマルモードの gJ の結果を、
// Vim 9.1 と突き合わせたケースである（#384）。
//
// 期待値の形と入力の前のレジスターは vimCase と同じである。Vim は Ex モードでない起動（`vim -Nu NONE -n --not-a-term`）で、
// ケースごとに setline() の後でアンドゥの履歴を消してから、keys を feedkeys(keys, "xt") で入力した。
// 同じ手順を Neovim 0.12.5（`nvim --clean -n --headless`。'joinspaces' はオンにした）でも流し、バッファ、カーソル、レジスターが
// Vim と同じになることを確かめた（2026-12-02）。違ったのは、G の後の列が Neovim の 'nostartofline' で 0 にならない 3 件
// （GvJ、GvgJ、GgJ。どれも最後の行で失敗するケース）だけで、つなぐ動きの違いではない。
//
// 文字単位（v）と行単位（V）の選択、選択の向き、1 行だけの選択（次の行とつなぐ）、$ で行末まで選んだ選択、
// 最後の行での失敗、回数（使わない）、先頭の空白と ')' と '.' と空の行、アンドゥとリドゥ、ドットリピート（. の前の回数を含む）、
// マクロを含む。このエディタには矩形のビジュアルモードが無いので、矩形の選択のケースは無い。
var visualJoinCases = []vimCase{
	{"a|b\ncd\nef\ngh", "VJ", "ab cd\nef\ngh", "0:2", "v:U", "v:U", ":", ":", "v:A"},
	{"a|b\ncd\nef\ngh", "vJ", "ab cd\nef\ngh", "0:2", "v:U", "v:U", ":", ":", "v:A"},
	{"a|b\ncd\nef\ngh", "VjJ", "ab cd\nef\ngh", "0:2", "v:U", "v:U", ":", ":", "v:A"},
	{"a|b\ncd\nef\ngh", "vjJ", "ab cd\nef\ngh", "0:2", "v:U", "v:U", ":", ":", "v:A"},
	{"a|b\ncd\nef\ngh", "VjjJ", "ab cd ef\ngh", "0:5", "v:U", "v:U", ":", ":", "v:A"},
	{"a|b\ncd\nef\ngh", "jjVkkJ", "ab cd ef\ngh", "0:5", "v:U", "v:U", ":", ":", "v:A"},
	{"a|b\ncd\nef\ngh", "jjvkJ", "ab\ncd ef\ngh", "1:2", "v:U", "v:U", ":", ":", "v:A"},
	{"a|b\ncd\nef\ngh", "Vj3J", "ab cd\nef\ngh", "0:2", "v:U", "v:U", ":", ":", "v:A"},
	{"a|b\ncd\nef\ngh", "VGJ", "ab cd ef gh", "0:8", "v:U", "v:U", ":", ":", "v:A"},
	{"a|b\ncd\nef\ngh", "vj$J", "ab cd\nef\ngh", "0:2", "v:U", "v:U", ":", ":", "v:A"},
	{"a|b\ncd\nef\ngh", "VjJu", "ab\ncd\nef\ngh", "0:0", "v:U", "v:U", ":", ":", "v:A"},
	{"a|b\ncd\nef\ngh", "jjVkJu", "ab\ncd\nef\ngh", "1:1", "v:U", "v:U", ":", ":", "v:A"},
	{"a|b\ncd\nef\ngh", "jjvkJu", "ab\ncd\nef\ngh", "1:1", "v:U", "v:U", ":", ":", "v:A"},
	{"a|b\ncd\nef\ngh", "VjJu<C-r>", "ab cd\nef\ngh", "0:0", "v:U", "v:U", ":", ":", "v:A"},
	{"a|b\ncd\nef\ngh", "VjJ.", "ab cd ef\ngh", "0:5", "v:U", "v:U", ":", ":", "v:A"},
	{"a|b\ncd\nef\ngh", "VjJj.", "ab cd\nef gh", "1:2", "v:U", "v:U", ":", ":", "v:A"},
	{"a|b\ncd\nef\ngh", "VjjJ.", "ab cd ef gh", "0:8", "v:U", "v:U", ":", ":", "v:A"},
	{"a\nb|c\nd\ne\nf\ng\nh", "VjjJj.", "a\nbc d e\nf g h", "2:3", "v:U", "v:U", ":", ":", "v:A"},
	{"a\nb|c\nd\ne\nf\ng\nh", "VjJ3.", "a\nbc d e\nf\ng\nh", "1:4", "v:U", "v:U", ":", ":", "v:A"},
	{"a\nb|c\nd\ne\nf\ng\nh", "VJj.", "a\nbc d\ne f\ng\nh", "2:1", "v:U", "v:U", ":", ":", "v:A"},
	{"a\nb|c\nd\ne\nf\ng\nh", "vjJ..", "a\nbc d e f\ng\nh", "1:6", "v:U", "v:U", ":", ":", "v:A"},
	{"a\nb|c\nd\ne\nf\ng\nh", "VjjJj2.", "a\nbc d e\nf g h", "2:3", "v:U", "v:U", ":", ":", "v:A"},
	{"a\nb|c\nd\ne\nf\ng\nh", "VjjgJj2.", "a\nbcde\nfgh", "2:2", "v:U", "v:U", ":", ":", "v:A"},
	{"a\nb|c\nd\ne\nf\ng\nh", "Vjj5J", "a\nbc d e\nf\ng\nh", "1:4", "v:U", "v:U", ":", ":", "v:A"},
	{"a\nb|c\nd\ne\nf\ng\nh", "jjjVkkJu<C-r>", "a\nbc\nd e f\ng\nh", "2:1", "v:U", "v:U", ":", ":", "v:A"},
	{"a|b\ncd\nef\ngh", "GVJ", "ab\ncd\nef\ngh", "3:0", "v:U", "v:U", ":", ":", "v:A"},
	{"a|b\ncd\nef\ngh", "GvJ", "ab\ncd\nef\ngh", "3:0", "v:U", "v:U", ":", ":", "v:A"},
	{"a|b\ncd\nef\ngh", "GVkJ", "ab\ncd\nef gh", "2:2", "v:U", "v:U", ":", ":", "v:A"},
	{"a|b", "VJ", "ab", "0:0", "v:U", "v:U", ":", ":", "v:A"},
	{"  ab|c\n  de\n\tfg.\n)h\n  \nij", "VGJ", "  abc de fg.)h ij", "0:14", "v:U", "v:U", ":", ":", "v:A"},
	{"  ab|c\n  de\n\tfg.\n)h\n  \nij", "VjjJ", "  abc de fg.\n)h\n  \nij", "0:8", "v:U", "v:U", ":", ":", "v:A"},
	{"  ab|c\n  de\n\tfg.\n)h\n  \nij", "jjVjJ", "  abc\n  de\n\tfg.)h\n  \nij", "2:4", "v:U", "v:U", ":", ":", "v:A"},
	{"  ab|c\n  de\n\tfg.\n)h\n  \nij", "jjjjVjJ", "  abc\n  de\n\tfg.\n)h\n  ij", "4:2", "v:U", "v:U", ":", ":", "v:A"},
	{"  ab|c\n  de\n\tfg.\n)h\n  \nij", "VGgJ", "  abc  de\tfg.)h  ij", "0:17", "v:U", "v:U", ":", ":", "v:A"},
	{"  ab|c\n  de\n\tfg.\n)h\n  \nij", "VjjgJ", "  abc  de\tfg.\n)h\n  \nij", "0:9", "v:U", "v:U", ":", ":", "v:A"},
	{"  ab|c\n  de\n\tfg.\n)h\n  \nij", "VjgJu", "  abc\n  de\n\tfg.\n)h\n  \nij", "0:0", "v:U", "v:U", ":", ":", "v:A"},
	{"  ab|c\n  de\n\tfg.\n)h\n  \nij", "VjgJj.", "  abc  de\n\tfg.)h\n  \nij", "1:4", "v:U", "v:U", ":", ":", "v:A"},
	{"  ab|c\n  de\n\tfg.\n)h\n  \nij", "VgJ", "  abc  de\n\tfg.\n)h\n  \nij", "0:5", "v:U", "v:U", ":", ":", "v:A"},
	{"  ab|c\n  de\n\tfg.\n)h\n  \nij", "vgJ", "  abc  de\n\tfg.\n)h\n  \nij", "0:5", "v:U", "v:U", ":", ":", "v:A"},
	{"  ab|c\n  de\n\tfg.\n)h\n  \nij", "GvgJ", "  abc\n  de\n\tfg.\n)h\n  \nij", "5:0", "v:U", "v:U", ":", ":", "v:A"},
	{"  ab|c\n  de\n\tfg.\n)h\n  \nij", "gJ", "  abc  de\n\tfg.\n)h\n  \nij", "0:5", "v:U", "v:U", ":", ":", "v:A"},
	{"  ab|c\n  de\n\tfg.\n)h\n  \nij", "3gJ", "  abc  de\tfg.\n)h\n  \nij", "0:9", "v:U", "v:U", ":", ":", "v:A"},
	{"  ab|c\n  de\n\tfg.\n)h\n  \nij", "9gJ", "  abc  de\tfg.)h  ij", "0:17", "v:U", "v:U", ":", ":", "v:A"},
	{"  ab|c\n  de\n\tfg.\n)h\n  \nij", "gJ.", "  abc  de\tfg.\n)h\n  \nij", "0:9", "v:U", "v:U", ":", ":", "v:A"},
	{"  ab|c\n  de\n\tfg.\n)h\n  \nij", "gJu", "  abc\n  de\n\tfg.\n)h\n  \nij", "0:4", "v:U", "v:U", ":", ":", "v:A"},
	{"  ab|c\n  de\n\tfg.\n)h\n  \nij", "2gJj3.", "  abc  de\n\tfg.)h  \nij", "1:6", "v:U", "v:U", ":", ":", "v:A"},
	{"  ab|c\n  de\n\tfg.\n)h\n  \nij", "GgJ", "  abc\n  de\n\tfg.\n)h\n  \nij", "5:0", "v:U", "v:U", ":", ":", "v:A"},
	{"  ab|c\n  de\n\tfg.\n)h\n  \nij", "VjJjgJ", "  abc de\n\tfg.)h\n  \nij", "1:4", "v:U", "v:U", ":", ":", "v:A"},
	{"  ab|c\n  de\n\tfg.\n)h\n  \nij", "VjgJ.", "  abc  de\tfg.\n)h\n  \nij", "0:9", "v:U", "v:U", ":", ":", "v:A"},
	{"a|b\n\ncd\n", "VGJ", "ab cd", "0:4", "v:U", "v:U", ":", ":", "v:A"},
	{"a|b\n\ncd\n", "VGgJ", "abcd", "0:3", "v:U", "v:U", ":", ":", "v:A"},
	{"a|b\ncd\n", "vGJ", "ab cd", "0:4", "v:U", "v:U", ":", ":", "v:A"},
	{"a|b\ncd\n", "vGgJ", "abcd", "0:3", "v:U", "v:U", ":", ":", "v:A"},
	{"a|b\n\ncd\nef", "vjjJ", "ab cd\nef", "0:2", "v:U", "v:U", ":", ":", "v:A"},
	{"a|b\ncd\nef", "vj$Jj.", "ab cd\nef", "1:1", "v:U", "v:U", ":", ":", "v:A"},
	{"a|b\ncd\nef\ngh\nij", "vj$Jj.", "ab cd\nef gh\nij", "1:2", "v:U", "v:U", ":", ":", "v:A"},
	{"|\n\na", "VjJ", "\na", "0:0", "v:U", "v:U", ":", ":", "v:A"},
	{"|\n\na", "VjgJ", "\na", "0:0", "v:U", "v:U", ":", ":", "v:A"},
	{"a|b\ncd\nef\ngh", "qaVjJqj@a", "ab cd\nef gh", "1:2", "v:U", "v:U", ":", ":", "v:VjJ"},
	{"a|b\ncd\nef\ngh", "VjJjvJ", "ab cd\nef gh", "1:2", "v:U", "v:U", ":", ":", "v:A"},
}

// ビジュアルモードの J と gJ が選んだ行をつなぎ、ノーマルモードの gJ が空白を足さずにつなぐ。
// バッファ、カーソル、アンドゥの後のカーソル、ドットリピートが Vim 9.1 と Neovim 0.12.5 と一致する。
//
// req: FR-340
func TestVimVisualJoin(t *testing.T) {
	runVimCases(t, visualJoinCases)
}
