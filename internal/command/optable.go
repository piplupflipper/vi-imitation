package command

import (
	"slices"
	"unicode"

	"github.com/piplupflipper/vi-imitation/internal/command/ex"
	"github.com/piplupflipper/vi-imitation/internal/command/target"
	"github.com/piplupflipper/vi-imitation/internal/editcmd"
)

// 操作の表の行に書く、よく使うモードと性質。
const (
	inNormal       = editcmd.MapNormal
	inVisual       = editcmd.MapVisual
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

// operationRows は、本体の操作の、宣言と実装の行を返す。NewOperations が検査して表にする。
// 行の順は、操作の ID の一覧（internal/input の Actions、docs/usage/）に出す順である。
func operationRows() []operation {
	motions, textObjects := targetRows()
	return slices.Concat(motions, operatorRows(), textObjects, editRows(), enterRows(), viewRows(), mouseRows(), insertRows())
}

// targetRows は、モーションとテキストオブジェクトの行を返す。宣言と実装は、internal/command/target が持つ。
//
// req: FR-02, FR-03
func targetRows() (motions, textObjects []operation) {
	for _, m := range target.Motions() {
		motions = append(motions, operation{m.Operation, impl{motion: m.Func}})
	}
	for _, o := range target.TextObjects() {
		textObjects = append(textObjects, operation{o.Operation, impl{textObject: o.Func}})
	}
	return motions, textObjects
}

// toLineEnd は、行末までの対象である（D、C、Y の d$、c$、y$）。
var toLineEnd = editcmd.Target{Kind: editcmd.TargetMotion, Ref: editcmd.Ref{ID: "line-end"}}

// wholeLine は、行単位の対象である（S、>、<、gcc の cc、>>、<<、gc_）。
var wholeLine = editcmd.Target{Kind: editcmd.TargetLine}

// editRows は、対象を取らない操作のうち、カーソルの位置か行を編集するもの（とヤンク）の行である。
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
			ID: "put-after", Kind: kind, Modes: inNormal, Traits: editsRepeats,
			Description: "カーソルの後に貼る",
		}, impl{action: actPut(true)}},
		{editcmd.Operation{
			ID: "put-before", Kind: kind, Modes: inNormal, Traits: editsRepeats,
			Description: "カーソルの前に貼る",
		}, impl{action: actPut(false)}},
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

		// 省略形のコマンド（actShorthand）。回数とレジスターは、置き換えたオペレーターへそのまま渡す。
		// Y の y$ は、D の d$ と同じく回数を y$ の回数として渡す（3Y は 3y$。FR-146）。
		// req: FR-76, FR-146
		{editcmd.Operation{
			ID: "delete-to-line-end", Kind: kind, Modes: inNormal, Traits: editsRepeats,
			Description: "行の末尾まで消す（d$）",
		}, impl{action: actShorthand("delete", toLineEnd)}},
		{editcmd.Operation{
			ID: "change-to-line-end", Kind: kind, Modes: inNormal, NextMode: editcmd.ModeInsert, Traits: editsText,
			Description: "行の末尾まで消して入力する（c$）",
		}, impl{action: actShorthand("change", toLineEnd)}},
		{editcmd.Operation{
			ID: "substitute-line", Kind: kind, Modes: inNormal, NextMode: editcmd.ModeInsert, Traits: editsText,
			Description: "行を消して入力する（cc）",
		}, impl{action: actShorthand("change", wholeLine)}},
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

		// 囲みを消す、替える（surround.go）。-auto は sdb と srb である（FR-485）。
		{editcmd.Operation{
			ID: "surround-delete", Kind: kind, Modes: inNormal, Args: editcmd.Surrounds(1), Traits: editsRepeats,
			Description: "{文字} の囲みを消す（sd{文字}）",
		}, impl{action: actSurroundDelete(false)}},
		{editcmd.Operation{
			ID: "surround-replace", Kind: kind, Modes: inNormal, Args: editcmd.Surrounds(2), Traits: editsRepeats,
			Description: "囲みを替える（sr{前の文字}{後の文字}）",
		}, impl{action: actSurroundReplace(false)}},
		{editcmd.Operation{
			ID: "surround-delete-auto", Kind: kind, Modes: inNormal, Traits: editsRepeats,
			Description: "最も近い囲みを消す",
		}, impl{action: actSurroundDelete(true)}},
		{editcmd.Operation{
			ID: "surround-replace-auto", Kind: kind, Modes: inNormal, Args: editcmd.Surrounds(1), Traits: editsRepeats,
			Description: "最も近い囲みを {文字} の囲みに替える（srb{文字}）",
		}, impl{action: actSurroundReplace(true)}},

		// gcc は gc の行単位の対象に当たる（Neovim の gcc は gc_。3gcc は 3 行）。ドットリピートには省略形の値のまま記録する（FR-169）。
		// req: FR-169
		{editcmd.Operation{
			ID: "comment-line", Kind: kind, Modes: inNormal, Traits: editsRepeats,
			Description: "行のコメントを切り替える（gcc。回数は行数）",
		}, impl{action: actShorthand("comment", wholeLine)}},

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
	}
}

// enterRows は、対象を取らない操作のうち、インサートモードへ移るもの（C と S を除く）、アンドゥとリドゥ、コマンドラインへ移るもの、
// ビジュアルモードへ移るか選択を変えるものの行である。
// インサートモードへ移る操作は、インサートモードを抜けた時点でドットリピートに記録するので、Repeats を偽にする。
//
// req: FR-02
func enterRows() []operation {
	const kind, toInsert = editcmd.OpAction, editcmd.ModeInsert
	return []operation{
		{editcmd.Operation{
			ID: "open-below", Kind: kind, Modes: inNormal, NextMode: toInsert, Traits: editsText,
			Description: "下に行を足して入力する",
		}, impl{action: actOpen(true)}},
		{editcmd.Operation{
			ID: "open-above", Kind: kind, Modes: inNormal, NextMode: toInsert, Traits: editsText,
			Description: "上に行を足して入力する",
		}, impl{action: actOpen(false)}},
		{editcmd.Operation{
			ID: "insert", Kind: kind, Modes: inNormal, NextMode: toInsert, Traits: editsText,
			Description: "カーソルの前から入力する",
		}, impl{action: actInsert(false)}},
		{editcmd.Operation{
			ID: "append", Kind: kind, Modes: inNormal, NextMode: toInsert, Traits: editsText,
			Description: "カーソルの後から入力する",
		}, impl{action: actInsert(true)}},
		// I と A は、ビジュアルモードでは選んだ行ごとに同じ位置から同時に入力する（FR-141）。
		{editcmd.Operation{
			ID: "insert-line-start", Kind: kind, Modes: inNormalVisual, NextMode: toInsert, Traits: editsText,
			Description: "行の最初の空白でない文字の前から入力する（ビジュアルモードでは選んだ行ごと）",
		}, impl{action: actInsertLines(atFirstNonBlank)}},
		{editcmd.Operation{
			ID: "append-line-end", Kind: kind, Modes: inNormalVisual, NextMode: toInsert, Traits: editsText,
			Description: "行の末尾から入力する（ビジュアルモードでは選んだ行ごと）",
		}, impl{action: actInsertLines(atLineEnd)}},

		{editcmd.Operation{
			ID: "undo", Kind: kind, Modes: inNormal, Traits: editcmd.Traits{Edits: editcmd.EditsText, Fold: editcmd.FoldOpen},
			Description: "アンドゥ",
		}, impl{action: actUndo(false)}},
		{editcmd.Operation{
			ID: "redo", Kind: kind, Modes: inNormal, Traits: editcmd.Traits{Edits: editcmd.EditsText, Fold: editcmd.FoldOpen},
			Description: "リドゥ",
		}, impl{action: actUndo(true)}},

		{editcmd.Operation{
			ID: "command-line", Kind: kind, Modes: inNormalVisual, NextMode: editcmd.ModeCommandLine, Traits: keepsText,
			Description: "コマンドラインに入る",
		}, impl{action: actCommandLine}},

		{editcmd.Operation{
			ID: "visual", Kind: kind, Modes: inNormalVisual, Traits: keepsText,
			Description: "文字単位のビジュアルモード",
		}, impl{action: actVisual(ModeVisual)}},
		{editcmd.Operation{
			ID: "visual-line", Kind: kind, Modes: inNormalVisual, Traits: keepsText,
			Description: "行単位のビジュアルモード",
		}, impl{action: actVisual(ModeVisualLine)}},
		{editcmd.Operation{
			ID: "visual-swap", Kind: kind, Modes: inVisual, Traits: keepsText,
			Description: "選択の反対の端へ移る",
		}, impl{action: actVisualSwap}},
		{editcmd.Operation{
			ID: "visual-reselect", Kind: kind, Modes: inNormalVisual, Traits: keepsText,
			Description: "直前のビジュアルモードの選択を選び直す（ビジュアルモードでは今の選択と入れ替える）",
		}, impl{action: actVisualReselect}},
		{editcmd.Operation{
			ID: "select-all", Kind: kind, Modes: inNormalVisual, Traits: keepsText,
			Description: "カーソルを動かさずにバッファの全体を選ぶ",
		}, impl{action: actSelectAll}},
	}
}

// viewRows は、対象を取らない操作のうち、表示領域、折りたたみ、タブ、見比べ、検索のパターンなどを扱うものの行である。
// 本文を変えるのは、貼り付けの置き換えと、見比べの do だけである。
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
		{editcmd.Operation{
			ID: "page-up", Kind: kind, Modes: inNormalVisual, Traits: keepsText,
			Description: "1 画面上へスクロールする",
		}, impl{action: actPage(false)}},
		{editcmd.Operation{
			ID: "half-page-down", Kind: kind, Modes: inNormalVisual, Traits: keepsText,
			Description: "半画面（回数があれば回数の行）下へスクロールし、カーソルも同じ行数動かす",
		}, impl{action: actHalfPage(true)}},
		{editcmd.Operation{
			ID: "half-page-up", Kind: kind, Modes: inNormalVisual, Traits: keepsText,
			Description: "半画面（回数があれば回数の行）上へスクロールし、カーソルも同じ行数動かす",
		}, impl{action: actHalfPage(false)}},
		{editcmd.Operation{
			ID: "scroll-line-down", Kind: kind, Modes: inNormalVisual, Traits: keepsText,
			Description: "表示領域を 1 行（回数の行）下へスクロールする",
		}, impl{action: actScrollLine(true)}},
		{editcmd.Operation{
			ID: "scroll-line-up", Kind: kind, Modes: inNormalVisual, Traits: keepsText,
			Description: "表示領域を 1 行（回数の行）上へスクロールする",
		}, impl{action: actScrollLine(false)}},
		{editcmd.Operation{
			ID: "scroll-cursor-top", Kind: kind, Modes: inNormalVisual, Traits: keepsText,
			Description: "カーソルの行（回数があればその行）を画面の上の端に置く",
		}, impl{action: actScrollCursor(scrollCursorTop, false)}},
		{editcmd.Operation{
			ID: "scroll-cursor-top-first-nonblank", Kind: kind, Modes: inNormalVisual, Traits: keepsText,
			Description: "zt の後に、行の最初の空白でない文字へ移る",
		}, impl{action: actScrollCursor(scrollCursorTop, true)}},
		{editcmd.Operation{
			ID: "scroll-cursor-center", Kind: kind, Modes: inNormalVisual, Traits: keepsText,
			Description: "カーソルの行（回数があればその行）を画面の中ほどに置く",
		}, impl{action: actScrollCursor(scrollCursorCenter, false)}},
		{editcmd.Operation{
			ID: "scroll-cursor-center-first-nonblank", Kind: kind, Modes: inNormalVisual, Traits: keepsText,
			Description: "zz の後に、行の最初の空白でない文字へ移る",
		}, impl{action: actScrollCursor(scrollCursorCenter, true)}},
		{editcmd.Operation{
			ID: "scroll-cursor-bottom", Kind: kind, Modes: inNormalVisual, Traits: keepsText,
			Description: "カーソルの行（回数があればその行）を画面の下の端に置く",
		}, impl{action: actScrollCursor(scrollCursorBottom, false)}},
		{editcmd.Operation{
			ID: "scroll-cursor-bottom-first-nonblank", Kind: kind, Modes: inNormalVisual, Traits: keepsText,
			Description: "zb の後に、行の最初の空白でない文字へ移る",
		}, impl{action: actScrollCursor(scrollCursorBottom, true)}},

		// 折りたたみの開閉（FR-467。fold.go）。見え方とカーソルだけを変える。
		{editcmd.Operation{
			ID: "fold-toggle", Kind: kind, Modes: inNormalVisual, Traits: keepsText,
			Description: "折りたたみを開閉する（閉じていれば zo、開いていれば zc）",
		}, impl{action: actFold(foldToggle)}},
		{editcmd.Operation{
			ID: "fold-close", Kind: kind, Modes: inNormalVisual, Traits: keepsText,
			Description: "折りたたみを 1 段（回数の段）閉じる",
		}, impl{action: actFold(foldClose)}},
		{editcmd.Operation{
			ID: "fold-open", Kind: kind, Modes: inNormalVisual, Traits: keepsText,
			Description: "折りたたみを 1 段（回数の段）開く",
		}, impl{action: actFold(foldOpen)}},
		{editcmd.Operation{
			ID: "fold-close-recursive", Kind: kind, Modes: inNormalVisual, Traits: keepsText,
			Description: "カーソルの行を含む折りたたみをすべて閉じる",
		}, impl{action: actFold(foldCloseRecurse)}},
		{editcmd.Operation{
			ID: "fold-open-recursive", Kind: kind, Modes: inNormalVisual, Traits: keepsText,
			Description: "カーソルの行の折りたたみを、中のものも含めてすべて開く",
		}, impl{action: actFold(foldOpenRecurse)}},
		{editcmd.Operation{
			ID: "fold-close-all", Kind: kind, Modes: inNormalVisual, Traits: keepsText,
			Description: "バッファの折りたたみをすべて閉じる",
		}, impl{action: actFoldAll(true)}},
		{editcmd.Operation{
			ID: "fold-open-all", Kind: kind, Modes: inNormalVisual, Traits: keepsText,
			Description: "バッファの折りたたみをすべて開く",
		}, impl{action: actFoldAll(false)}},

		// タブ、バッファ、ポップアップ、ジャンプリスト。
		{editcmd.Operation{
			ID: "popup-focus", Kind: kind, Modes: inNormal, Traits: keepsText,
			Description: "ポップアップへフォーカスを入れる、元のタブへ戻る",
		}, impl{action: actPopupFocus}},
		{editcmd.Operation{
			ID: "jump-older", Kind: kind, Modes: inNormal, Traits: editcmd.Traits{Edits: editcmd.EditsNone, Fold: editcmd.FoldOpen},
			Description: "ジャンプリストを戻る",
		}, impl{action: actJump(-1)}},
		{editcmd.Operation{
			ID: "jump-newer", Kind: kind, Modes: inNormal, Traits: editcmd.Traits{Edits: editcmd.EditsNone, Fold: editcmd.FoldOpen},
			Description: "ジャンプリストを進む",
		}, impl{action: actJump(1)}},
		{editcmd.Operation{
			ID: "alternate-buffer", Kind: kind, Modes: inNormal, Traits: keepsText,
			Description: "裏のタブへ移る",
		}, impl{action: actAlternate}},
		{editcmd.Operation{
			ID: "tab-next", Kind: kind, Modes: inNormal, Traits: keepsText,
			Description: "次のタブへ移る",
		}, impl{action: actTab(1)}},
		{editcmd.Operation{
			ID: "tab-prev", Kind: kind, Modes: inNormal, Traits: keepsText,
			Description: "前のタブへ移る",
		}, impl{action: actTab(-1)}},

		// Ex コマンドの :suspend と :stop も、この操作を呼ぶ（ex.ActionOperation）。
		{editcmd.Operation{
			ID: "suspend", Kind: kind, Modes: inNormalVisual, Traits: keepsText,
			Description: "シェルの背面へ移す（シェルの fg で戻る）",
		}, impl{action: actSuspend}},

		// 貼り付けの置き換え（FR-55）。直前の貼り付けだけを対象にするので、ドットリピートで繰り返さない。
		{editcmd.Operation{
			ID: "put-older", Kind: kind, Modes: inNormal, Traits: editsText,
			Description: "貼った直後に、履歴の古い項目に貼り直す",
		}, impl{action: actPutCycle(true)}},
		{editcmd.Operation{
			ID: "put-newer", Kind: kind, Modes: inNormal, Traits: editsText,
			Description: "貼った直後に、履歴の新しい項目に貼り直す",
		}, impl{action: actPutCycle(false)}},

		// 見比べ（基本設計 6.8）。do と dp は、Parser が d の後の o と p から直接作るので、利用者に見せない（Internal）。
		// dp はこのバッファでなく相手のバッファを変える。相手が編集を禁止していれば、呼び出し側が断る。
		{editcmd.Operation{ID: "diff-obtain", Kind: kind, Modes: inNormal, Traits: editsText, Internal: true}, impl{action: actDiff(ex.DiffObtain)}},
		{editcmd.Operation{ID: "diff-put", Kind: kind, Modes: inNormal, Traits: keepsText, Internal: true}, impl{action: actDiff(ex.DiffPut)}},
		{editcmd.Operation{
			ID: "diff-next", Kind: kind, Modes: inNormal, Traits: keepsText,
			Description: "見比べで、次の差分へ",
		}, impl{action: actDiff(ex.DiffNext)}},
		{editcmd.Operation{
			ID: "diff-prev", Kind: kind, Modes: inNormal, Traits: keepsText,
			Description: "見比べで、前の差分へ",
		}, impl{action: actDiff(ex.DiffPrev)}},
		{editcmd.Operation{
			ID: "diff-fold-unchanged", Kind: kind, Modes: inNormal, Traits: keepsText,
			Description: "見比べで、変更の無い行をまとめて閉じる、開く",
		}, impl{action: actDiff(ex.DiffFoldUnchanged)}},

		// * と # は、移らずに検索のパターンと向きを決める（FR-139。search.go）。
		{editcmd.Operation{
			ID: "search-word-forward", Kind: kind, Modes: inNormalVisual, Traits: keepsText,
			Description: "カーソルの単語を前方への検索のパターンにする（移らない）",
		}, impl{action: actSearchWord(false)}},
		{editcmd.Operation{
			ID: "search-word-backward", Kind: kind, Modes: inNormalVisual, Traits: keepsText,
			Description: "カーソルの単語を後方への検索のパターンにする（移らない）",
		}, impl{action: actSearchWord(true)}},
	}
}

// mouseRows は、マウスの出来事の操作の行である（FR-181〜FR-184。mouse.go）。
// ノーマルモード、ビジュアルモード、インサートモードで同じ操作なので、ID に insert. は付けない。
// どれもテキストを変えないので、編集を禁止したバッファでも使え、ドットリピートに記録しない。
// オペレーターの後のマウスの出来事は、割り当てられるモードに無いので誤りになる（Neovim の d<LeftMouse> はマウスの位置までを対象にするが、
// 本体は写していない）。
//
// req: FR-181, FR-182, FR-183
func mouseRows() []operation {
	const kind, modes = editcmd.OpAction, inNormalVisual | inInsert
	return []operation{
		{editcmd.Operation{
			ID: "mouse.click", Kind: kind, Modes: modes, Traits: keepsText,
			Description: "マウスの位置へ移る（タブの行ならそのタブへ、スクロールバーの印ならその行へ移り、つまみならドラッグを始める）",
		}, mouseImpl((*State).mouseClick)},
		{editcmd.Operation{
			ID: "mouse.drag", Kind: kind, Modes: modes, Traits: keepsText,
			Description: "ボタンを押した位置からマウスの位置までを選ぶ（スクロールバーのつまみなら表示領域を動かす）",
		}, mouseImpl((*State).mouseDrag)},
		{editcmd.Operation{
			ID: "mouse.release", Kind: kind, Modes: modes, Traits: keepsText,
			Description: "ドラッグを終える（つまみの上の印を動かさずに離したら、その行へ移る）",
		}, mouseImpl((*State).mouseRelease)},
		{editcmd.Operation{
			ID: "mouse.select-word", Kind: kind, Modes: modes, Traits: keepsText,
			Description: "マウスの位置の単語を選ぶ",
		}, mouseImpl(func(s *State) error { return s.mouseSelect(false) })},
		{editcmd.Operation{
			ID: "mouse.select-line", Kind: kind, Modes: modes, Traits: keepsText,
			Description: "マウスの位置の行を選ぶ",
		}, mouseImpl(func(s *State) error { return s.mouseSelect(true) })},
		{editcmd.Operation{
			ID: "mouse.scroll-down", Kind: kind, Modes: modes, Traits: keepsText,
			Description: "表示領域を mouse.scrollLines の行だけ下へ送る",
		}, mouseImpl(func(s *State) error { return s.mouseScroll(true) })},
		{editcmd.Operation{
			ID: "mouse.scroll-up", Kind: kind, Modes: modes, Traits: keepsText,
			Description: "表示領域を mouse.scrollLines の行だけ上へ送る",
		}, mouseImpl(func(s *State) error { return s.mouseScroll(false) })},
		{editcmd.Operation{
			ID: "mouse.scroll-right", Kind: kind, Modes: modes, Traits: keepsText,
			Description: "行を折り返さないとき、表示領域を mouse.scrollColumns の列だけ右へ送る（折り返すときは、拡張機能が指定した折り返さない塊の行の上でその塊を送る）",
		}, mouseImpl(func(s *State) error { return s.mouseScrollHorizontal(true) })},
		{editcmd.Operation{
			ID: "mouse.scroll-left", Kind: kind, Modes: modes, Traits: keepsText,
			Description: "行を折り返さないとき、表示領域を mouse.scrollColumns の列だけ左へ送る（折り返すときは、拡張機能が指定した折り返さない塊の行の上でその塊を送る）",
		}, mouseImpl(func(s *State) error { return s.mouseScrollHorizontal(false) })},
	}
}

// operatorRows は、オペレーターの行である。Modes が inVisual の行は、ビジュアルモードの選択だけに働く。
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
			ID: "change", Kind: kind, Modes: inNormalVisual, NextMode: editcmd.ModeInsert, Traits: editsText,
			Description: "消して入力する", LineDescription: "行を消して入力する",
		}, impl{operator: opChange}},
		{editcmd.Operation{
			ID: "yank", Kind: kind, Modes: inNormalVisual, Traits: keepsText,
			Description: "ヤンクする", LineDescription: "行をヤンクする",
		}, impl{operator: opYank}},
		{editcmd.Operation{
			ID: "toggle-case", Kind: kind, Modes: inNormalVisual, Traits: editsRepeats,
			Description: "大文字と小文字を入れ替える", LineDescription: "行の大文字と小文字を入れ替える",
		}, impl{operator: opCase(toggleCase)}},
		{editcmd.Operation{
			ID: "lowercase", Kind: kind, Modes: inNormalVisual, Traits: editsRepeats,
			Description: "小文字にする", LineDescription: "行を小文字にする",
		}, impl{operator: opCase(unicode.ToLower)}},
		{editcmd.Operation{
			ID: "uppercase", Kind: kind, Modes: inNormalVisual, Traits: editsRepeats,
			Description: "大文字にする", LineDescription: "行を大文字にする",
		}, impl{operator: opCase(unicode.ToUpper)}},
		{editcmd.Operation{
			ID: "comment", Kind: kind, Modes: inNormalVisual, Traits: editsRepeats,
			Description: "行のコメントを切り替える", LineDescription: "行のコメントを切り替える",
		}, impl{operator: opComment, lines: true}},

		// 囲みの操作（surround.go）。-edges は、選択の両端にある囲みを対象にする（FR-484）。
		{editcmd.Operation{
			ID: "surround-add", Kind: kind, Modes: inNormalVisual, Args: editcmd.SurroundsByCount(), Traits: editsRepeats,
			Description: "対象を {文字} で囲む（sa{対象}{文字}）", LineDescription: "行を、続けて打つ {文字} で囲む",
		}, impl{operator: opSurroundAdd}},
		{editcmd.Operation{
			ID: "surround-delete-edges", Kind: kind, Modes: inVisual, Traits: editsRepeats,
			Description: "選択の両端の囲みを消す",
		}, impl{operator: opSurroundDeleteEdges}},
		{editcmd.Operation{
			ID: "surround-replace-edges", Kind: kind, Modes: inVisual, Args: editcmd.SurroundsByCount(), Traits: editsRepeats,
			Description: "選択の両端の囲みを {文字} の囲みに替える（sr{文字}）",
		}, impl{operator: opSurroundReplaceEdges}},

		{editcmd.Operation{
			ID: "indent", Kind: kind, Modes: inVisual, Traits: editsRepeats,
			Description: "選んだ行を右へずらす（選択は残す）",
		}, impl{operator: opShift(1), lines: true}},
		{editcmd.Operation{
			ID: "dedent", Kind: kind, Modes: inVisual, Traits: editsRepeats,
			Description: "選んだ行を左へずらす（選択は残す）",
		}, impl{operator: opShift(-1), lines: true}},

		// D、C（S）、Y は、選択を行単位にしてから d、c、y として働く（visualOperator）。
		{editcmd.Operation{
			ID: "delete-lines", Kind: kind, Modes: inVisual, Traits: editsRepeats,
			Description: "選んだ行を消す",
		}, impl{linewise: "delete"}},
		{editcmd.Operation{
			ID: "change-lines", Kind: kind, Modes: inVisual, NextMode: editcmd.ModeInsert, Traits: editsText,
			Description: "選んだ行を消して入力する",
		}, impl{linewise: "change"}},
		{editcmd.Operation{
			ID: "yank-lines", Kind: kind, Modes: inVisual, Traits: keepsText,
			Description: "選んだ行をヤンクする",
		}, impl{linewise: "yank"}},

		// J と gJ（FR-340。action.go の opJoin）。
		{editcmd.Operation{
			ID: "join", Kind: kind, Modes: inVisual, Traits: editsRepeats,
			Description: "選んだ行をつなげる（1 行なら次の行と）",
		}, impl{operator: opJoin(true), lines: true}},
		{editcmd.Operation{
			ID: "join-keep-spaces", Kind: kind, Modes: inVisual, Traits: editsRepeats,
			Description: "選んだ行を、空白を足さず消さずにつなげる（1 行なら次の行と）",
		}, impl{operator: opJoin(false), lines: true}},

		// <C-a>、<C-x> と g<C-a>、g<C-x>（FR-480。increment.go）。
		{editcmd.Operation{
			ID: "increment-lines", Kind: kind, Modes: inVisual, Traits: editsRepeats,
			Description: "選んだ各行の最初の数値か日付を増やす（true と false などの語は次の語にする）",
		}, impl{operator: opIncrement(1, false)}},
		{editcmd.Operation{
			ID: "decrement-lines", Kind: kind, Modes: inVisual, Traits: editsRepeats,
			Description: "選んだ各行の最初の数値か日付を減らす（true と false などの語は前の語にする）",
		}, impl{operator: opIncrement(-1, false)}},
		{editcmd.Operation{
			ID: "increment-sequence", Kind: kind, Modes: inVisual, Traits: editsRepeats,
			Description: "選んだ各行の最初の数値か日付を、行ごとに量を増やしながら増やす（連番を作る）",
		}, impl{operator: opIncrement(1, true)}},
		{editcmd.Operation{
			ID: "decrement-sequence", Kind: kind, Modes: inVisual, Traits: editsRepeats,
			Description: "選んだ各行の最初の数値か日付を、行ごとに量を増やしながら減らす（逆順の連番を作る）",
		}, impl{operator: opIncrement(-1, true)}},
	}
}

// insertRows は、インサートモードのカーソルの移動と削除の操作の行である（FR-127）。
// ID には接頭辞 insert. を付け、ノーマルモードのモーションの ID と分ける（$ と <End> は止まる位置が違うため。#257 の決定）。
// 文字の入力、<CR>、<Tab>、<Esc> は、1 文字の入力の速さに触れないために、操作にしない（要件定義 8.1。State.insertKey）。
//
// req: FR-127, FR-128
func insertRows() []operation {
	const kind = editcmd.OpAction
	return []operation{
		{editcmd.Operation{
			ID: "insert.left", Kind: kind, Modes: inInsert, Traits: keepsText,
			Description: "左へ",
		}, impl{insert: insertMoves(editcmd.CodeLeft)}},
		{editcmd.Operation{
			ID: "insert.right", Kind: kind, Modes: inInsert, Traits: keepsText,
			Description: "右へ",
		}, impl{insert: insertMoves(editcmd.CodeRight)}},
		{editcmd.Operation{
			ID: "insert.up", Kind: kind, Modes: inInsert, Traits: keepsText,
			Description: "上の行へ",
		}, impl{insert: insertMoves(editcmd.CodeUp)}},
		{editcmd.Operation{
			ID: "insert.down", Kind: kind, Modes: inInsert, Traits: keepsText,
			Description: "下の行へ",
		}, impl{insert: insertMoves(editcmd.CodeDown)}},
		{editcmd.Operation{
			ID: "insert.line-start", Kind: kind, Modes: inInsert, Traits: keepsText,
			Description: "行の先頭へ",
		}, impl{insert: insertMoves(editcmd.CodeHome)}},
		{editcmd.Operation{
			ID: "insert.line-end", Kind: kind, Modes: inInsert, Traits: keepsText,
			Description: "行末の位置へ",
		}, impl{insert: insertMoves(editcmd.CodeEnd)}},
		{editcmd.Operation{
			ID: "insert.page-up", Kind: kind, Modes: inInsert, Traits: keepsText,
			Description: "1 画面上へスクロールする",
		}, impl{insert: insertMoves(editcmd.CodePageUp)}},
		{editcmd.Operation{
			ID: "insert.page-down", Kind: kind, Modes: inInsert, Traits: keepsText,
			Description: "1 画面下へスクロールする",
		}, impl{insert: insertMoves(editcmd.CodePageDown)}},
		{editcmd.Operation{
			ID: "insert.delete-prev-char", Kind: kind, Modes: inInsert, Traits: editsText,
			Description: "前の文字を消す",
		}, impl{insert: insertTyped(editcmd.InsertDeletePrev)}},
		{editcmd.Operation{
			ID: "insert.delete-char", Kind: kind, Modes: inInsert, Traits: editsText,
			Description: "カーソルの文字を消す",
		}, impl{insert: insertTyped(editcmd.InsertDeleteChar)}},
		{editcmd.Operation{
			ID: "insert.delete-to-line-end", Kind: kind, Modes: inInsert, Traits: editsText,
			Description: "カーソルから行末まで消す（行末では次の行をつなげる）",
		}, impl{insert: insertTyped(editcmd.InsertDeleteToLineEnd)}},
		{editcmd.Operation{
			ID: "insert.delete-prev-word", Kind: kind, Modes: inInsert, Traits: editsText,
			Description: "前の単語を消す（行の先頭では前の行とつなげる）",
		}, impl{insert: insertTyped(editcmd.InsertDeletePrevWord)}},
		{editcmd.Operation{
			ID: "insert.delete-to-line-start", Kind: kind, Modes: inInsert, Traits: editsText,
			Description: "カーソルから行の先頭まで消す",
		}, impl{insert: insertTyped(editcmd.InsertDeleteToLineStart)}},
	}
}
