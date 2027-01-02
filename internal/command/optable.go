package command

import (
	"slices"

	"github.com/piplupflipper/vi-imitation/internal/editcmd"
)

// 操作の表の行に書く、よく使うモードと性質。
const (
	inNormal       = editcmd.MapNormal
	inNormalVisual = editcmd.MapNormal | editcmd.MapVisual
	inInsert       = editcmd.MapInsert
)

var (
	// keepsText は、本文を変えず、インサートモードへも移らない操作の性質である。編集を禁止したバッファでも実行する（基本設計 4.6）。
	keepsText = editcmd.Traits{Edits: editcmd.EditsNone}
	// editsText は、本文を変えうるか、インサートモードへ移る操作のうち、ドットリピートの対象にその場では記録しないものの性質である。
	editsText = editcmd.Traits{Edits: editcmd.EditsText}
	// editsRepeats は、本文を変え、ドットリピートで繰り返す操作の性質である。
	editsRepeats = editcmd.Traits{Edits: editcmd.EditsText, Repeats: true}
)

// operationRows は、このパッケージが実装を持つ操作の、宣言と実装の行を返す。NewOperations が検査して表にする。
func operationRows() []operation {
	return slices.Concat(editRows(), viewRows(), operatorRows(), insertRows())
}

// toLineEnd は、行末までの対象である（D、C、Y の d$、c$、y$）。
var toLineEnd = editcmd.Target{Kind: editcmd.TargetMotion, Ref: editcmd.Ref{ID: "line-end"}}

// wholeLine は、行単位の対象である（S、>、<、gcc の cc、>>、<<、gc_）。
var wholeLine = editcmd.Target{Kind: editcmd.TargetLine}

// editRows は、対象を取らない操作のうち、ノーマルモードのまま本文を変えるもの（とヤンク）の行である。
//
// req: FR-02
func editRows() []operation {
	const kind = editcmd.OpAction
	return []operation{
		{editcmd.Operation{
			ID: "toggle-case-char", Kind: kind, Modes: inNormal, Traits: editsRepeats,
			Description: "カーソルの文字の大文字と小文字を入れ替える",
		}, impl{action: actToggleCase}},
		{editcmd.Operation{
			ID: "delete-char", Kind: kind, Modes: inNormal, Traits: editsRepeats,
			Description: "カーソルの文字を消す",
		}, impl{action: actDeleteChar}},
		{editcmd.Operation{
			ID: "delete-char-before", Kind: kind, Modes: inNormal, Traits: editsRepeats,
			Description: "カーソルの前の文字を消す",
		}, impl{action: actDeleteCharBefore}},
		{editcmd.Operation{
			ID: "replace-char", Kind: kind, Modes: inNormal, Args: editcmd.OneChar(), Traits: editsRepeats,
			Description: "カーソルの文字を {文字} に置き換える",
		}, impl{action: actReplaceChar}},

		// 省略形のコマンド（actShorthand）。回数とレジスターは、置き換えたオペレーターへそのまま渡す。インサートモードへ移る C と S は
		// enterRows にある。Y の y$ は、D の d$ と同じく回数を y$ の回数として渡す（3Y は 3y$。FR-146）。
		// gcc は gc の行単位の対象に当たる（Neovim の gcc は gc_。3gcc は 3 行）。ドットリピートには省略形の値のまま記録する（FR-169）。
		// req: FR-76, FR-146, FR-169
		{editcmd.Operation{
			ID: "delete-to-line-end", Kind: kind, Modes: inNormal, Traits: editsRepeats,
			Description: "行の末尾まで消す（d$）",
		}, impl{action: actShorthand("delete", toLineEnd)}},
		{editcmd.Operation{
			ID: "yank-to-line-end", Kind: kind, Modes: inNormal, Traits: keepsText,
			Description: "行の末尾までヤンクする（y$）",
		}, impl{action: actShorthand("yank", toLineEnd)}},
		{editcmd.Operation{
			ID: "yank-line", Kind: kind, Modes: inNormal, Traits: keepsText,
			Description: "行をヤンクする（yy）",
		}, impl{action: actShorthand("yank", wholeLine)}},
		{editcmd.Operation{
			ID: "indent-line", Kind: kind, Modes: inNormal, Traits: editsRepeats,
			Description: "行を右へずらす（>>。回数は行数）",
		}, impl{action: actShorthand("indent", wholeLine)}},
		{editcmd.Operation{
			ID: "dedent-line", Kind: kind, Modes: inNormal, Traits: editsRepeats,
			Description: "行を左へずらす（<<。回数は行数）",
		}, impl{action: actShorthand("dedent", wholeLine)}},
		{editcmd.Operation{
			ID: "comment-line", Kind: kind, Modes: inNormal, Traits: editsRepeats,
			Description: "行のコメントを切り替える（gcc。回数は行数）",
		}, impl{action: actShorthand("comment", wholeLine)}},

		// 囲みを消す、替える（surround.go）。-auto は sdb と srb である（FR-485）。
		{editcmd.Operation{
			ID: "surround-delete", Kind: kind, Modes: inNormal, Args: editcmd.Surrounds(1), Traits: editsRepeats,
			Description: "{文字} の囲みを消す（sd{文字}）",
		}, impl{action: actSurroundDelete(false)}},
		{editcmd.Operation{
			ID: "surround-delete-auto", Kind: kind, Modes: inNormal, Traits: editsRepeats,
			Description: "最も近い囲みを消す",
		}, impl{action: actSurroundDelete(true)}},
		{editcmd.Operation{
			ID: "surround-replace", Kind: kind, Modes: inNormal, Args: editcmd.Surrounds(2), Traits: editsRepeats,
			Description: "囲みを替える（sr{前の文字}{後の文字}）",
		}, impl{action: actSurroundReplace(false)}},
		{editcmd.Operation{
			ID: "surround-replace-auto", Kind: kind, Modes: inNormal, Args: editcmd.Surrounds(1), Traits: editsRepeats,
			Description: "最も近い囲みを {文字} の囲みに替える（srb{文字}）",
		}, impl{action: actSurroundReplace(true)}},

		// gJ は、J と違い、空白を足さず消さずにつなぐ（FR-340）。
		{editcmd.Operation{
			ID: "join-lines", Kind: kind, Modes: inNormal, Traits: editsRepeats,
			Description: "行をつなげる",
		}, impl{action: actJoin(true)}},
		{editcmd.Operation{
			ID: "join-lines-keep-spaces", Kind: kind, Modes: inNormal, Traits: editsRepeats,
			Description: "空白を足さず消さずに行をつなげる（gJ）",
		}, impl{action: actJoin(false)}},

		// 数値、日付、語の増減（FR-477。increment.go）。
		{editcmd.Operation{
			ID: "increment-at-cursor", Kind: kind, Modes: inNormal, Traits: editsRepeats,
			Description: "カーソルか右側の数値か日付を増やす（true と false などの語は次の語にする）",
		}, impl{action: actIncrement(1)}},
		{editcmd.Operation{
			ID: "decrement-at-cursor", Kind: kind, Modes: inNormal, Traits: editsRepeats,
			Description: "カーソルか右側の数値か日付を減らす（true と false などの語は前の語にする）",
		}, impl{action: actIncrement(-1)}},

		// 貼り付けと、貼り付けの置き換え（FR-55）。置き換えは、直前の貼り付けだけを対象にするので、ドットリピートで繰り返さない。
		{editcmd.Operation{
			ID: "put-after", Kind: kind, Modes: inNormal, Traits: editsRepeats,
			Description: "カーソルの後に貼る",
		}, impl{action: actPut(true)}},
		{editcmd.Operation{
			ID: "put-before", Kind: kind, Modes: inNormal, Traits: editsRepeats,
			Description: "カーソルの前に貼る",
		}, impl{action: actPut(false)}},
		{editcmd.Operation{
			ID: "put-older", Kind: kind, Modes: inNormal, Traits: editsText,
			Description: "貼った直後に、履歴の古い項目に貼り直す",
		}, impl{action: actPutCycle(true)}},
		{editcmd.Operation{
			ID: "put-newer", Kind: kind, Modes: inNormal, Traits: editsText,
			Description: "貼った直後に、履歴の新しい項目に貼り直す",
		}, impl{action: actPutCycle(false)}},

		{editcmd.Operation{
			ID: "undo", Kind: kind, Modes: inNormal, Traits: editsText,
			Description: "アンドゥ",
		}, impl{action: actUndo(false)}},
		{editcmd.Operation{
			ID: "redo", Kind: kind, Modes: inNormal, Traits: editsText,
			Description: "リドゥ",
		}, impl{action: actUndo(true)}},
	}
}

// viewRows は、対象を取らない操作のうち、本文を変えずに、表示領域、折りたたみ、カーソル、タブなどを変えるものの行である。
//
// req: FR-02
func viewRows() []operation {
	const kind = editcmd.OpAction
	return []operation{
		// スクロールの操作（FR-173。scroll.go）。
		{editcmd.Operation{
			ID: "page-down", Kind: kind, Modes: inNormalVisual, Traits: keepsText,
			Description: "1 画面下へスクロールする",
		}, impl{action: actPage(true)}},

		// Ex コマンドの :suspend と :stop も、この操作を呼ぶ（ex.ActionOperation）。
		{editcmd.Operation{
			ID: "suspend", Kind: kind, Modes: inNormalVisual, Traits: keepsText,
			Description: "シェルの背面へ移す（シェルの fg で戻る）",
		}, impl{action: actSuspend}},
	}
}

// operatorRows は、オペレーターの行である。表に移していないオペレーターは operators にある。
//
// req: FR-02
func operatorRows() []operation {
	const kind = editcmd.OpOperator
	return []operation{
		{editcmd.Operation{
			ID: "delete", Kind: kind, Modes: inNormalVisual, Traits: editsRepeats,
			Description: "消す", LineDescription: "行を消す",
		}, impl{operator: opDelete}},
		{editcmd.Operation{
			ID: "surround-add", Kind: kind, Modes: inNormalVisual, Args: editcmd.SurroundsByCount(), Traits: editsRepeats,
			Description: "対象を {文字} で囲む（sa{対象}{文字}）", LineDescription: "行を、続けて打つ {文字} で囲む",
		}, impl{operator: opSurroundAdd}},
	}
}

// insertRows は、インサートモードの操作の行である。表に移していない操作は insertActions にある。
//
// req: FR-127
func insertRows() []operation {
	const kind = editcmd.OpAction
	return []operation{
		{editcmd.Operation{
			ID: "insert.delete-char", Kind: kind, Modes: inInsert, Traits: editsText,
			Description: "カーソルの文字を消す",
		}, impl{insert: insertTyped(editcmd.InsertDeleteChar)}},
		{editcmd.Operation{
			ID: "insert.delete-to-line-end", Kind: kind, Modes: inInsert, Traits: editsText,
			Description: "カーソルから行末まで消す（行末では次の行をつなげる）",
		}, impl{insert: insertTyped(editcmd.InsertDeleteToLineEnd)}},
	}
}
