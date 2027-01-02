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
	return slices.Concat(actionRows(), operatorRows(), insertRows())
}

// actionRows は、対象を取らない操作の行である。
//
// req: FR-02
func actionRows() []operation {
	const kind = editcmd.OpAction
	return []operation{
		// 文字の編集。
		{editcmd.Operation{
			ID: "replace-char", Kind: kind, Modes: inNormal, Args: editcmd.OneChar(), Traits: editsRepeats,
			Description: "カーソルの文字を {文字} に置き換える",
		}, impl{action: actReplaceChar}},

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
