package input

// purposes は、接頭辞で絞らないキーの一覧（:keys。FR-463）を分ける、本体の操作の用途の分類である。分類も ids も、一覧に出す順に並べる。
//
// ids は、操作の表（editcmd.Table）の操作の ID、提供者へ振り分ける操作の表（providerKeys、previewKeys、viewChildKeys）の行の id と、
// Parser が先に読むキー（parserKeys）の Keys である。本体の操作は、どれか 1 つの分類にちょうど 1 回書く。
// 操作を足して、ここに ID を書き忘れると、internal/editor の TestPurposes が失敗する（一覧からは消えず、「その他」に出る）。
//
// 操作の宣言の項目にせずに別の表にしたのは、一覧の並びが操作の表の並び（モーション、オペレーターなどの種類ごと）と違うためである。
// ids は、よく使うものを先にし、対になる操作（w と b、p と P）を隣に置く。
var purposes = []struct {
	name string
	ids  []string
}{
	{"移動", []string{
		"left", "down", "up", "right", "display-down", "display-up",
		"word-next", "word-prev", "word-end", "bigword-next", "bigword-prev", "bigword-end",
		"line-start", "line-first-nonblank", "line-end", "file-start", "file-end",
		"find-forward", "find-backward", "till-forward", "till-backward", "find-repeat", "find-repeat-reverse",
		"paragraph-next", "paragraph-prev", "match-pair",
	}},
	{"検索", []string{
		"search-forward", "search-backward", "search-next", "search-prev", "search-word-forward", "search-word-backward",
	}},
	{"画面のスクロール", []string{
		"half-page-down", "half-page-up", "page-down", "page-up", "scroll-line-down", "scroll-line-up",
		"scroll-cursor-center", "scroll-cursor-top", "scroll-cursor-bottom",
		"scroll-cursor-center-first-nonblank", "scroll-cursor-top-first-nonblank", "scroll-cursor-bottom-first-nonblank",
	}},
	{"折りたたみ", []string{
		"fold-toggle", "fold-close", "fold-open", "fold-close-recursive", "fold-open-recursive", "fold-close-all", "fold-open-all",
	}},
	{"入力を始める", []string{
		"insert", "append", "insert-line-start", "append-line-end", "open-below", "open-above", "<Esc>",
	}},
	{"編集", []string{
		"delete-char", "delete-char-before", "replace-char",
		"delete", "delete-to-line-end", "delete-lines",
		"change", "change-to-line-end", "substitute-line", "change-lines",
		"join-lines", "join", "join-lines-keep-spaces", "join-keep-spaces",
		"indent-line", "dedent-line", "indent", "dedent",
		"comment", "comment-line",
		"toggle-case-char", "toggle-case", "lowercase", "uppercase",
		"increment-at-cursor", "decrement-at-cursor", "increment-lines", "decrement-lines", "increment-sequence", "decrement-sequence",
		"surround-add", "surround-delete", "surround-delete-auto", "surround-delete-edges",
		"surround-replace", "surround-replace-auto", "surround-replace-edges",
	}},
	{"ヤンクと貼り付け", []string{
		"yank", "yank-to-line-end", "yank-line", "yank-lines", "put-after", "put-before", "put-older", "put-newer", `"{レジスター}`,
	}},
	{"選択とテキストオブジェクト", []string{
		"visual", "visual-line", "visual-reselect", "select-all", "visual-swap",
		"inner-word", "a-word", "inner-bigword", "a-bigword", "inner-paragraph", "a-paragraph",
		"inner-double-quote", "a-double-quote", "inner-single-quote", "a-single-quote",
		"inner-paren", "a-paren", "inner-bracket", "a-bracket", "inner-brace", "a-brace",
		"inner-surround-auto", "a-surround-auto", "inner-surround", "a-surround", "commented-lines",
	}},
	{"アンドゥ、繰り返し、マクロ", []string{
		"undo", "redo", ".", "{回数}", "q{レジスター}", "@{レジスター}",
	}},
	{"タブとジャンプ", []string{
		"tab-next", "tab-prev", "alternate-buffer", "jump-older", "jump-newer",
	}},
	{"差分の見比べ", []string{
		"diff-next", "diff-prev", "do", "dp", "diff-fold-unchanged",
	}},
	{"コマンドラインとシェル", []string{
		"command-line", "suspend",
	}},
	{"ポップアップとペイン", []string{
		"popup-focus",
		PreviewPrefix + "page-down", PreviewPrefix + "page-up", PreviewPrefix + "down", PreviewPrefix + "up",
		ViewChildPrefix + "next", ViewChildPrefix + "prev", ViewChildPrefix + "first", ViewChildPrefix + "last",
	}},
	{"LSP", []string{
		"hover", "definition", ProviderPeekPrefix + "definition", "references",
		"implementation", ProviderPeekPrefix + "implementation", "typeDefinition", ProviderPeekPrefix + "typeDefinition",
		"rename", "codeAction", "format", "documentSymbols", "workspaceSymbols",
		ProviderDiagnosticNext, ProviderDiagnosticPrev, ProviderDiagnosticList, ProviderDiagnosticListAll,
	}},
	{"デバッグ", []string{
		"breakpoint.toggle", "breakpoint.conditional", "breakpoint.clear",
		"debug.continue", "debug.runLast", "debug.stepOver", "debug.stepIn", "debug.stepOut",
		"debug.evaluate", "debug.watch",
		"debug.pause", "debug.restart", "debug.terminate", "debug.toggleUI",
	}},
	{"インサートモードの移動と削除", []string{
		"insert.left", "insert.down", "insert.up", "insert.right", "insert.line-start", "insert.line-end", "insert.page-down", "insert.page-up",
		"insert.delete-prev-char", "insert.delete-char", "insert.delete-prev-word", "insert.delete-to-line-start", "insert.delete-to-line-end",
	}},
	{"マウス", []string{
		"mouse.click", "mouse.drag", "mouse.release", "mouse.select-word", "mouse.select-line",
		"mouse.scroll-down", "mouse.scroll-up", "mouse.scroll-right", "mouse.scroll-left",
	}},
}

// purposePlace は、操作の、分類の番号（purposes の添字）と、その中の並びの番号である。
type purposePlace struct{ purpose, order int }

// purposePlaces は、purposes を ID から引く表である。
var purposePlaces = func() map[string]purposePlace {
	m := map[string]purposePlace{}
	for i, p := range purposes {
		for j, id := range p.ids {
			m[id] = purposePlace{i, j}
		}
	}
	return m
}()

// PurposeNames は、用途の分類の名前（キーの一覧の見出し。FR-463）を、一覧に出す順に返す。
func PurposeNames() []string {
	out := make([]string, len(purposes))
	for i, p := range purposes {
		out[i] = p.name
	}
	return out
}

// PurposeIDs は、用途の分類に書いた ID の全部を、一覧に出す順に返す。internal/editor のテストが、操作の表と照合する。
func PurposeIDs() []string {
	var out []string
	for _, p := range purposes {
		out = append(out, p.ids...)
	}
	return out
}

// PurposeOf は、本体の操作 id（Parser が先に読むキーでは KeyHelp.Keys）の、分類の番号（PurposeNames の添字）と、
// 分類の中で一覧に出す順の番号を返す。拡張機能の操作など、分類の無いものでは ok が false である。
func PurposeOf(id string) (purpose, order int, ok bool) {
	p, ok := purposePlaces[id]
	return p.purpose, p.order, ok
}
