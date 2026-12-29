package target

// CommandLineWordStart は、コマンドラインの文字の列 line の末尾にカーソルを置いて <C-w> を打ったときに消し始める位置
// （line の添字）を返す。line が空なら 0 を返す。
//
// Vim 9.1（パッチ 1-16）の src/ex_getln.c の cmdline_erase_chars() の、Ctrl_W の部分に相当する。
// 末尾の ASCII の空白（Vim の vim_isspace()）を飛ばし、その前の文字と同じ分類（classOf）が続く先頭まで戻る。
// 結合文字は、前の文字と合わせて 1 文字とする。
//
// ノーマルモードの b（word-prev）で戻る位置とは、全角空白（U+3000）などの ASCII でない空白の扱いが違う。
// b は空白として飛ばしてその前の単語の先頭まで戻るが、こちらは空白の並びを 1 つの単語として扱い、その先頭で止まる。
//
// req: FR-527
func CommandLineWordStart(line []rune) int {
	at := len(line)
	for at > 0 && isASCIISpace(line[prevRuneCell(line, at)]) {
		at = prevRuneCell(line, at)
	}
	if at == 0 {
		return 0
	}
	class := classOf(line[prevRuneCell(line, at)], false)
	for at > 0 && classOf(line[prevRuneCell(line, at)], false) == class {
		at = prevRuneCell(line, at)
	}
	return at
}

// prevRuneCell は、line の at の前の 1 文字（後に続く結合文字を含む）の先頭の添字を返す。at は 1 以上である。
func prevRuneCell(line []rune, at int) int {
	at--
	for at > 0 && isComposing(line[at]) {
		at--
	}
	return at
}

// isASCIISpace は、ASCII の空白（空白、タブ、改行、垂直タブ、改ページ、復帰）かを返す（Vim の vim_isspace()）。
func isASCIISpace(r rune) bool {
	return r == ' ' || '\t' <= r && r <= '\r'
}
