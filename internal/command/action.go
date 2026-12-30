package command

import (
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/piplupflipper/vi-imitation/internal/buffer"
	"github.com/piplupflipper/vi-imitation/internal/command/ex"
	"github.com/piplupflipper/vi-imitation/internal/command/target"
	"github.com/piplupflipper/vi-imitation/internal/editcmd"
)

// actionFunc は、本体の対象を取らない操作 1 つの実装である。
type actionFunc func(s *State, cmd editcmd.Command) error

// actions は、本体の対象を取らない操作の表である。キーは input の表の ID である。
//
// req: FR-02
var actions map[string]actionFunc

// repeatableActions は、ドットリピートで繰り返す操作である。
// インサートモードへ移る操作（i、a、o など）は、インサートモードを抜けた時点で記録するので、ここには入れない。
var repeatableActions = map[string]bool{
	"delete-char":        true,
	"delete-char-before": true,
	"replace-char":       true,
	"toggle-case-char":   true,
	"join-lines":         true,
	"put-after":          true,
	"put-before":         true,
	"delete-to-line-end": true,
	"indent-line":        true,
	"dedent-line":        true,
	"surround-delete":    true,
	"surround-replace":   true,
	"comment-line":       true,

	"surround-delete-auto":  true,
	"surround-replace-auto": true,

	"join-lines-keep-spaces": true,

	"increment-at-cursor": true,
	"decrement-at-cursor": true,
}

func init() {
	// actions の関数は State のメソッドを通して actions を参照しうるので、初期化の循環を避けて init で作る。
	actions = map[string]actionFunc{
		"delete-char":        actDeleteChar,
		"delete-char-before": actDeleteCharBefore,
		"replace-char":       actReplaceChar,
		"delete-to-line-end": actShorthand("delete", editcmd.Target{Kind: editcmd.TargetMotion, Ref: editcmd.Ref{ID: "line-end"}}),
		"change-to-line-end": actShorthand("change", editcmd.Target{Kind: editcmd.TargetMotion, Ref: editcmd.Ref{ID: "line-end"}}),
		"substitute-line":    actShorthand("change", editcmd.Target{Kind: editcmd.TargetLine}),
		"indent-line":        actShorthand("indent", editcmd.Target{Kind: editcmd.TargetLine}),
		"dedent-line":        actShorthand("dedent", editcmd.Target{Kind: editcmd.TargetLine}),
		// gcc は gc の行単位の対象に当たる（Neovim の gcc は gc_。3gcc は 3 行）。ドットリピートには省略形の値のまま記録する。
		// req: FR-169
		"comment-line": actShorthand("comment", editcmd.Target{Kind: editcmd.TargetLine}),
		// 囲みを消す、替える（surround.go）。-auto は sdb と srb である（FR-485）。
		"surround-delete":       actSurroundDelete(false),
		"surround-delete-auto":  actSurroundDelete(true),
		"surround-replace":      actSurroundReplace(false),
		"surround-replace-auto": actSurroundReplace(true),

		"yank-line": actShorthand("yank", editcmd.Target{Kind: editcmd.TargetLine}),
		// Y の y$ は、D の d$ と同じく回数を y$ の回数として渡す（3Y は 3y$）。
		// req: FR-146
		"yank-to-line-end":  actShorthand("yank", editcmd.Target{Kind: editcmd.TargetMotion, Ref: editcmd.Ref{ID: "line-end"}}),
		"toggle-case-char":  actToggleCase,
		"join-lines":        actJoin(true),
		"put-after":         actPut(true),
		"put-before":        actPut(false),
		"put-older":         actPutCycle(true),
		"put-newer":         actPutCycle(false),
		"open-below":        actOpen(true),
		"open-above":        actOpen(false),
		"insert":            actInsert,
		"append":            actInsert,
		"insert-line-start": actInsert,
		"append-line-end":   actInsert,
		"undo":              actUndo(false),
		"redo":              actUndo(true),
		"command-line":      actCommandLine,
		"visual":            actVisual(ModeVisual),
		"visual-line":       actVisual(ModeVisualLine),
		"visual-swap":       actVisualSwap,
		"visual-reselect":   actVisualReselect,
		"select-all":        actSelectAll,
		"page-down":         actPage(true),
		"page-up":           actPage(false),
		// スクロールの操作（FR-173。scroll.go）。
		"half-page-down":                      actHalfPage(true),
		"half-page-up":                        actHalfPage(false),
		"scroll-line-down":                    actScrollLine(true),
		"scroll-line-up":                      actScrollLine(false),
		"scroll-cursor-top":                   actScrollCursor(scrollCursorTop, false),
		"scroll-cursor-top-first-nonblank":    actScrollCursor(scrollCursorTop, true),
		"scroll-cursor-center":                actScrollCursor(scrollCursorCenter, false),
		"scroll-cursor-center-first-nonblank": actScrollCursor(scrollCursorCenter, true),
		"scroll-cursor-bottom":                actScrollCursor(scrollCursorBottom, false),
		"scroll-cursor-bottom-first-nonblank": actScrollCursor(scrollCursorBottom, true),
		// 折りたたみの開閉（FR-467。fold.go）。
		"fold-toggle":          actFold(foldToggle),
		"fold-close":           actFold(foldClose),
		"fold-open":            actFold(foldOpen),
		"fold-close-recursive": actFold(foldCloseRecurse),
		"fold-open-recursive":  actFold(foldOpenRecurse),
		"fold-close-all":       actFoldAll(true),
		"fold-open-all":        actFoldAll(false),

		"jump-older":       actJump(-1),
		"jump-newer":       actJump(1),
		"alternate-buffer": actAlternate,
		"tab-next":         actTab(1),
		"tab-prev":         actTab(-1),
		"diff-next":        actDiff(ex.DiffNext),
		"diff-prev":        actDiff(ex.DiffPrev),
		"diff-obtain":      actDiff(ex.DiffObtain),
		"diff-put":         actDiff(ex.DiffPut),

		"diff-fold-unchanged": actDiff(ex.DiffFoldUnchanged),

		"popup-focus": actPopupFocus,
		"suspend":     actSuspend,
		// * と # は、移らずに検索のパターンと向きを決める（FR-139。search.go）。
		"search-word-forward":  actSearchWord(false),
		"search-word-backward": actSearchWord(true),

		// gJ（FR-340）。J（join-lines）と違い、空白を足さず消さずにつなぐ。
		"join-lines-keep-spaces": actJoin(false),
		// 数値、日付、語の増減（FR-477。increment.go）。
		"increment-at-cursor": actIncrement(1),
		"decrement-at-cursor": actIncrement(-1),
	}
	// マウスの出来事の操作（FR-181〜FR-183。mouse.go）。インサートモードでも同じ ID で引く（insertActions）。
	for id := range mouseActions {
		actions[id] = actMouse(id)
		insertActions[id] = insertMouse(id)
		keepsTextActions[id] = true
	}
}

// actPopupFocus は、<C-w>w で、カーソルの近くのポップアップへフォーカスを入れる（入っていれば元のタブへ戻す。FR-68）。
// ポップアップを持つのは呼び出し側なので、Navigator に頼む。フォーカスを移すとキーを受けるバッファが替わるので、
// マクロの再生の途中なら、残りのキーは移った先のバッファで続く（:b と同じ。command.ErrBufferSwitched）。
func actPopupFocus(s *State, _ editcmd.Command) error {
	return s.navigate(ex.Action{Kind: ex.ActionPopup, Popup: ex.PopupFocus})
}

// actSuspend は、<C-z> で、シェルの背面へ移す動作を Result.Actions で返す（:suspend と同じ）。
// ビジュアルモードでは、ノーマルモードに戻してから移す。回数は使わない。
//
// req: FR-453
func actSuspend(s *State, _ editcmd.Command) error {
	if s.mode.visual() {
		s.exitVisual()
	}
	s.res.Actions = append(s.res.Actions, ex.Action{Kind: ex.ActionSuspend})
	return nil
}

// action は、対象を取らない操作を実行する。拡張機能の操作なら問い合わせる（FR-12）。
func (s *State) action(cmd editcmd.Command) error {
	if !cmd.Action.Builtin() {
		return s.extAction(cmd)
	}
	f, ok := actions[cmd.Action.ID]
	if !ok {
		return failf("unknown action %q", cmd.Action.ID)
	}
	return f(s, cmd)
}

// extAction は、拡張機能の操作を問い合わせ、返った編集を適用する。
func (s *State) extAction(cmd editcmd.Command) error {
	if s.Extensions == nil {
		return ErrNoExtensions
	}
	tx, err := s.Extensions.Action(cmd.Action, s.buf, ActionQuery{
		Cursor: s.cursor, Count: cmd.Count, CountGiven: cmd.CountGiven, Char: cmd.Char, Register: cmd.Register,
	}, s.queryInfo())
	if err != nil {
		return err
	}
	if err := s.applyAction(tx); err != nil {
		return err
	}
	if cmd.Mode == editcmd.ModeInsert {
		s.cursor = s.clampPos(s.cursor)
		s.startInsert(cmd, 1)
		return nil
	}
	s.setCursorNormal(s.cursor)
	return nil
}

// applyAction は、拡張機能の操作（extAction、extCommand）が返した編集を適用する。編集が無ければ何もしない。
// 編集が、カーソルのある閉じた範囲の一部だけを変えるなら、適用する前に範囲を開く（見えていない行だけが変わった結果にしない）。
// ほかの閉じた範囲は開かない。どこを変えるかは拡張機能が決めるもので、利用者が指した範囲ではないためである。
//
// req: FR-469
func (s *State) applyAction(tx buffer.Transaction) error {
	if len(tx.Edits) == 0 {
		return nil
	}
	if s.editsCursorFold(tx.Edits) {
		s.openCursorFold()
	}
	return s.applyTx(tx)
}

// actShorthand は、省略形のコマンドである。D は d$、C は c$、S は cc、Y は yy、ノーマルモードの > と < は >> と << に当たる
// （Vim の nv_optrans()。> と < は FR-76）。
// 回数とレジスターをそのまま渡し、本体のオペレーター op と対象 tg の組として実行する。
// 3D は d3$（カーソルから行末までと、続く 2 行）、3S は 3cc、3> は 3>> である。
//
// ドットリピートには、D、>、< は省略形の値のまま記録する（回数を付けた . は、記録した値の回数を置き換える）。
// C、S は、インサートモードを抜けた時点で、置き換えた後の c の値を記録する。どちらも繰り返す内容は Vim と同じである。
// Y はヤンクなので記録しない。
//
// req: FR-02, FR-76
func actShorthand(op string, tg editcmd.Target) actionFunc {
	return func(s *State, cmd editcmd.Command) error {
		oc := cmd
		oc.Kind = editcmd.KindOperator
		oc.Action = editcmd.Ref{}
		oc.Operator = editcmd.Ref{ID: op}
		oc.Target = tg
		return s.operator(oc)
	}
}

// actDeleteChar は、x である。カーソルから回数の文字を消す。行末を越えては消さない。空の行では何もしない。
func actDeleteChar(s *State, cmd editcmd.Command) error {
	if err := checkRegister(cmd.Register); err != nil {
		return err
	}
	line := s.line(s.cursor.Line)
	if line == "" {
		return nil
	}
	s.openCursorFold()
	end, _ := advanceChars(line, s.cursor.Byte, max(cmd.Count, 1))
	return s.deleteInLine(cmd, s.cursor.Byte, end)
}

// actDeleteCharBefore は、X である。カーソルの前の回数の文字を消す。行の先頭では失敗する。
func actDeleteCharBefore(s *State, cmd editcmd.Command) error {
	if err := checkRegister(cmd.Register); err != nil {
		return err
	}
	if s.cursor.Byte == 0 {
		return failf("at the start of the line")
	}
	s.openCursorFold()
	line := s.line(s.cursor.Line)
	start := s.cursor.Byte
	for range max(cmd.Count, 1) {
		if start == 0 {
			break
		}
		start = prevChar(line, start)
	}
	// X は dh に当たり、Vim はカーソルを範囲の始まりへ移してから消す。アンドゥの後のカーソルもそこへ戻る。
	s.markUndoCursor(pos(s.cursor.Line, start))
	defer s.clearUndoCursor()
	return s.deleteInLine(cmd, start, s.cursor.Byte)
}

// deleteInLine は、カーソルの行の [from, to) を消してレジスターに入れる。
func (s *State) deleteInLine(cmd editcmd.Command, from, to int) error {
	l := s.cursor.Line
	rg := region{r: buffer.Range{Start: pos(l, from), End: pos(l, to)}}
	reg, edit, err := s.cut(rg)
	if err != nil {
		return err
	}
	if err := s.apply(edit); err != nil {
		return err
	}
	s.writeRegister(cmd.Register, reg, true, false)
	s.setCursorNormal(pos(l, from))
	return nil
}

// actReplaceChar は、r である。カーソルから回数の文字を、指定した文字に置き換える。
// 行に残りの文字が回数より少なければ失敗する。r<CR> は、回数の文字をまとめて 1 つの改行に置き換える。
func actReplaceChar(s *State, cmd editcmd.Command) error {
	n := max(cmd.Count, 1)
	l := s.cursor.Line
	line := s.line(l)
	end, moved := advanceChars(line, s.cursor.Byte, n)
	if moved < n {
		return failf("not enough characters")
	}
	s.openCursorFold()
	rng := buffer.Range{Start: s.cursor, End: pos(l, end)}
	if cmd.Char == '\n' {
		if err := s.apply(buffer.Edit{Range: rng, Text: "\n"}); err != nil {
			return err
		}
		s.setCursorNormal(pos(l+1, 0))
		return nil
	}
	ch := string(cmd.Char)
	if err := s.apply(buffer.Edit{Range: rng, Text: strings.Repeat(ch, n)}); err != nil {
		return err
	}
	s.setCursorNormal(pos(l, s.cursor.Byte+(n-1)*len(ch)))
	return nil
}

// actToggleCase は、~ である（'tildeop' がオフ）。カーソルから回数の文字の大文字と小文字を入れ替え、その後ろへ進む。
func actToggleCase(s *State, cmd editcmd.Command) error {
	l := s.cursor.Line
	line := s.line(l)
	if line == "" {
		return nil
	}
	s.openCursorFold()
	end, _ := advanceChars(line, s.cursor.Byte, max(cmd.Count, 1))
	if err := s.apply(caseEdits(s.cursor, line[s.cursor.Byte:end], toggleCase)...); err != nil {
		return err
	}
	s.setCursorNormal(pos(l, end))
	return nil
}

// actJoin は、J（spaces が true）と gJ である。カーソルの行から回数の行（2 未満は 2）を 1 行につなぐ（State.join）。
//
// req: FR-340
func actJoin(spaces bool) actionFunc {
	return func(s *State, cmd editcmd.Command) error {
		return s.join(s.cursor.Line, cmd.Count, spaces)
	}
}

// opJoin は、ビジュアルモードの J（spaces が true）と gJ である。選んだ行を 1 行につなぐ（State.join）。
// 選んだのが 1 行なら、次の行とつなぐ（Vim の v_J と v_gJ。2026-12-02 に Vim 9.1 と Neovim 0.12.5 で確かめた）。
// 回数は使わない（Vim と同じく Vj3J は 2 行をつなぐ）。ドットリピートは、ほかのビジュアルモードのオペレーターと同じく、
// カーソルから同じ大きさの範囲（同じ数の行）をつなぐ。. の前の回数も使わない（Vim の VjjJj2. は 3 行をつなぐ）。
//
// 選んだ行は、文字単位の選択が行末の改行まで選んでいても、選択の終わりの行までにする（region.endLine。Vim の vj$J は 2 行をつなぐ）。
// join と join-keep-spaces はビジュアルモードだけのオペレーターで、設定の keymap でもほかのモードには割り当てられない
// （input.UserBinding が断る）ので、範囲はいつもビジュアルモードの選択（とそのドットリピート）から作ったものである。
//
// req: FR-340
func opJoin(spaces bool) operatorFunc {
	return func(s *State, _ editcmd.Command, rg region, _ opOptions) error {
		first := rg.r.Start.Line
		return s.join(first, rg.endLine-first+1, spaces)
	}
}

// join は、行 l から n 行（2 未満は 2）を 1 行につなぐ。行が足りなければ、ある分だけつなぐ。
// l が最後の行なら失敗する。addSpaces が false なら、gJ として、空白を足さずにつなぎ、次の行の先頭の空白も消さない。
//
// addSpaces が true のときのつなぐ規則は Vim の do_join() に合わせる。次の行の先頭の空白を消し、間にスペースを 1 つ入れる。
// ただし、次の行が空か ')' で始まる場合、それまでにつないだテキストが空の場合、前の行がタブで終わる場合は入れない。
// 前の行がスペースで終わる場合はスペースを足さない。'joinspaces' がオンなので、'.'、'?'、'!' の後には 2 つ入れる。
// カーソルは、最後につないだ箇所（入れたスペースの始まり。gJ では最後につないだ行の中身の始まり）へ移る。
//
// 編集は、つなぐ箇所ごとに、前の行の行末から次の行の先頭の空白の後ろまでを入れるスペースで置き換えるものにし、行の中身は置き換えない。
// 行の全体を 1 つの編集で置き換えると、行の中の拡張機能の仮想テキスト、診断、印の位置が、ずらすときに範囲の端へ寄るためである
// （PR #378 のレビューの推奨 1）。編集は前から順に適用するので、どの箇所も、それまでにつないだ 1 行の行末と、その次の行の間になる。
//
// つなぐ行は、閉じた範囲があっても隠した行を 1 行ずつ数える（閉じた行の J は、残る行と隠れた次の行をつなぐ。Neovim 0.12.5 と同じ）。
// つなぐ行のある閉じた範囲は、先に開く。Neovim は閉じたままにするので、何をつないだかが見えない。
//
// req: FR-340, FR-469
func (s *State) join(l, n int, addSpaces bool) error {
	if l >= s.lastLine() {
		return failf("cannot join the last line")
	}
	joins := min(max(n, 2)-1, s.lastLine()-l)
	if t := s.folds(); t.Folded() {
		for i := range joins + 1 {
			t.Reveal(l + i)
		}
	}
	first := s.line(l)
	joined := len(first) // それまでにつないだ 1 行の長さ
	end1, end2 := lastTwo(first)
	col := 0
	eds := make([]buffer.Edit, 0, joins)
	for i := 1; i <= joins; i++ {
		raw := s.line(l + i)
		next := raw
		if addSpaces {
			next = strings.TrimLeft(raw, " \t")
		}
		spaces := 0
		if addSpaces && next != "" && next[0] != ')' && joined != 0 && end1 != '\t' {
			if end1 == ' ' {
				end1 = end2
			} else {
				spaces++
			}
			if end1 == '.' || end1 == '?' || end1 == '!' {
				spaces++
			}
		}
		col = joined
		eds = append(eds, buffer.Edit{
			Range: buffer.Range{Start: pos(l, joined), End: pos(l+1, len(raw)-len(next))},
			Text:  strings.Repeat(" ", spaces),
		})
		joined += spaces + len(next)
		end1, end2 = 0, 0
		if next != "" {
			end1, end2 = lastTwo(next)
		}
	}
	if err := s.apply(eds...); err != nil {
		return err
	}
	s.setCursorNormal(pos(l, col))
	return nil
}

// lastTwo は、文字列の最後の文字と、その前の文字を返す。無ければ 0 を返す。
func lastTwo(str string) (last, before rune) {
	r1, n1 := utf8.DecodeLastRuneInString(str)
	if n1 == 0 {
		return 0, 0
	}
	r2, n2 := utf8.DecodeLastRuneInString(str[:len(str)-n1])
	if n2 == 0 {
		return r1, 0
	}
	return r1, r2
}

// maxPutBytes は、p と P と、回数つきの挿入で一度に入れるテキストの上限である。
// 999999999p のような入力でメモリを使い切らないための仮の値である。
const maxPutBytes = 64 << 20

// actPut は、p（after が true）と P である。
//
// 文字単位のテキストは、カーソルの文字の後（P は前）に回数だけ続けて入れる。
// カーソルは、入れたテキストが 1 行なら最後の文字へ、複数の行にわたれば始まりへ移る。
// 行単位のテキストは、カーソルの行の下（P は上）に入れ、入れた最初の行の最初の空白でない文字へ移る。
// 名前を省略すれば履歴の先頭（上限を超えた無名のレジスターがあればそれ）を、名前を指定すればそのレジスターを入れる。
// 貼り付けは履歴の順を変えない（基本設計 4.5）。
// レジスターが空なら失敗する。_ は何もしない。
// 入れたら、直後の <C-p> と <C-n> で置き換えられるように記録する（notePut。FR-55）。
//
// req: FR-51
func actPut(after bool) actionFunc {
	return func(s *State, cmd editcmd.Command) error {
		if cmd.Register == '_' {
			return nil
		}
		reg, ok := s.registers.Get(cmd.Register)
		if !ok {
			return checkRegister(cmd.Register)
		}
		if reg.empty() {
			return failf("register %q is empty", cmd.Register)
		}
		before := s.cursor
		rg, put, err := s.putText(reg, after, max(cmd.Count, 1))
		if err != nil || !put {
			return err
		}
		s.notePut(cmd.Register, reg, after, max(cmd.Count, 1), before, rg)
		return nil
	}
}

// putText は、p（after が true）と P と同じく、reg のテキストを n 回続けてカーソルの位置に入れ、カーソルを動かす（actPut の doc）。
// 入れた範囲を返す。空のテキストが入ったレジスターは、何も入れずに put を false で返す。
//
// 閉じた範囲の行では、行単位のテキストを範囲の後（P は前）に入れ、範囲は閉じたままにする（Neovim 0.12.5 と同じ）。
// 文字単位のテキストは、範囲を開いてから、カーソルの文字の後（前）に入れる。
//
// req: FR-469
func (s *State) putText(reg Register, after bool, n int) (rg buffer.Range, put bool, err error) {
	if reg.Text == "" && !reg.Linewise {
		// 空のテキストが入ったレジスター（空の行の C の後など）は、Vim と同じく何も入れず、カーソルも動かさない。
		return buffer.Range{}, false, nil
	}
	if err := checkPutSize(reg, n); err != nil {
		return buffer.Range{}, false, err
	}
	unit := reg.Text
	if reg.Linewise {
		unit += "\n"
	}
	text := strings.Repeat(unit, n)
	l := s.cursor.Line
	if reg.Linewise {
		text = strings.TrimSuffix(text, "\n")
		if after {
			l = s.belowFold(l)
			defer s.clearUndoCursor()
			at := s.lineEnd(l)
			if err := s.apply(buffer.Edit{Range: emptyRange(at), Text: "\n" + text}); err != nil {
				return buffer.Range{}, false, err
			}
			s.setCursorNormal(s.firstNonBlankPos(l + 1))
			return buffer.Range{Start: at, End: textEnd(at, "\n"+text)}, true, nil
		}
		at := pos(l, 0)
		if err := s.apply(buffer.Edit{Range: emptyRange(at), Text: text + "\n"}); err != nil {
			return buffer.Range{}, false, err
		}
		s.setCursorNormal(s.firstNonBlankPos(l))
		return buffer.Range{Start: at, End: textEnd(at, text+"\n")}, true, nil
	}
	s.openCursorFold()
	at := s.cursor
	if after {
		at.Byte = nextChar(s.line(l), at.Byte)
	}
	if err := s.apply(buffer.Edit{Range: emptyRange(at), Text: text}); err != nil {
		return buffer.Range{}, false, err
	}
	rg = buffer.Range{Start: at, End: textEnd(at, text)}
	if strings.Contains(text, "\n") {
		s.setCursorNormal(at)
		return rg, true, nil
	}
	s.setCursorNormal(pos(l, at.Byte+lastCharStart(text)))
	return rg, true, nil
}

// checkPutSize は、reg のテキストを n 回続けて入れると maxPutBytes を超えるなら失敗を返す（putText）。
func checkPutSize(reg Register, n int) error {
	size := len(reg.Text)
	if reg.Linewise {
		size++
	}
	if size*n > maxPutBytes {
		return failf("text too large")
	}
	return nil
}

// textEnd は、start の位置に text を入れたときの、入れたテキストの終わりの位置を返す。
func textEnd(start buffer.Position, text string) buffer.Position {
	if i := strings.LastIndexByte(text, '\n'); i >= 0 {
		return pos(start.Line+strings.Count(text, "\n"), len(text)-i-1)
	}
	return pos(start.Line, start.Byte+len(text))
}

// emptyRange は、p の位置の空の範囲（挿入の位置）を返す。
func emptyRange(p buffer.Position) buffer.Range { return buffer.Range{Start: p, End: p} }

// actOpen は、o（below が true）と O である。下か上に空の行を開いてインサートモードへ移る。
// 設定 indent.auto が true なら、開いた行にカーソルの行の字下げを入れる。何も入力せずに抜けると、字下げを消す（FR-162）。
// 閉じた範囲の行では、範囲の後（O は前）に行を開き、範囲は閉じたままにする。o の字下げは、範囲の最後の行のものである
// （どれも Neovim 0.12.5 と同じ）。
//
// req: FR-162, FR-469
func actOpen(below bool) actionFunc {
	return func(s *State, cmd editcmd.Command) error {
		l := s.cursor.Line
		if below {
			l = s.belowFold(l)
			defer s.clearUndoCursor()
		}
		// 設定 indent.auto が true なら、開いた行に、カーソルの行（O では下へずれる行）の字下げを写す（FR-162。Vim の open_line）。
		indent := ""
		c := s.indentConfig()
		if c.auto {
			indent = c.makeIndent(s.lineIndent(l))
		}
		if below {
			if err := s.apply(buffer.Edit{Range: emptyRange(s.lineEnd(l)), Text: "\n" + indent}); err != nil {
				return err
			}
			s.cursor = pos(l+1, len(indent))
		} else {
			if err := s.apply(buffer.Edit{Range: emptyRange(pos(l, 0)), Text: indent + "\n"}); err != nil {
				return err
			}
			s.cursor = pos(l, len(indent))
		}
		s.updateWant()
		s.beginInsert(cmd, max(cmd.Count, 1), []buffer.Position{s.cursor}, c.auto)
		return nil
	}
}

// linePlacements は、行ごとに入力の位置を置く操作（I と A）の、行の中の位置の決め方である（FR-141）。
// キーは input の表の ID、値は行のテキストから入力を始めるバイトの位置を返す関数である。
// I は行の最初の空白でない文字の前（空白だけの行と空の行では行末）、A は行末である。
var linePlacements = map[string]func(line string) int{
	"insert-line-start": func(line string) int { return len(line) - len(strings.TrimLeft(line, " \t")) },
	"append-line-end":   func(line string) int { return len(line) },
}

// actInsert は、i、a、I、A である。入力の位置を置いてインサートモードへ移る。
// i と a は、カーソルの前と後の 1 つの位置である。
//
// I と A は、行の範囲（insertLines）の各行に、linePlacements の決め方で位置を 1 つずつ置き（lineSites）、
// すべての位置に同時に入力する（startInsertAt）。ノーマルモードでは範囲がカーソルの行だけなので、位置は 1 つで普段のインサートモードになる。
// ビジュアルモードでは選んだ行のすべてに置く。文字単位と行単位で同じ規則で、モードでは分けない。
//
// req: FR-141
func actInsert(s *State, cmd editcmd.Command) error {
	first, last, size := s.insertLines()
	place, perLine := linePlacements[cmd.Action.ID]
	if !perLine {
		if cmd.Action.ID == "append" {
			s.cursor.Byte = nextChar(s.line(s.cursor.Line), s.cursor.Byte)
		}
		s.startInsert(cmd, max(cmd.Count, 1))
		return nil
	}
	s.startInsertAt(cmd, max(cmd.Count, 1), s.lineSites(first, last, place))
	if s.repeatLines.lines == 0 { // . の中では、もう入力を終えて、繰り返した大きさを記録している
		s.insert.lines = size
	}
	return nil
}

// insertLines は、インサートモードへ移る操作が入力の位置を置く行の範囲と、. のために記録するその大きさを返す（FR-141）。
//
//   - ビジュアルモードなら、選んだ行である（文字単位と行単位で同じ）。ビジュアルモードを抜け、選択をマーク '< と '> に残す
//   - ドットリピートの中（repeatLines の lines が 0 でない）なら、カーソルの行から記録した数の行である。バッファの最後の行で止める。
//     Vim 9.1 の矩形選択の I の後の . と同じく、マーク '< と '> は変えない
//   - それ以外は、カーソルの行だけである
//
// 行単位の選択の大きさは、オペレーターの . と同じく見えている行で数え、繰り返す先では閉じた範囲の全体まで広げる（regionFromExtent）。
//
// req: FR-141, FR-469
func (s *State) insertLines() (first, last int, size visualExtent) {
	if start, end, linewise, ok := s.Selection(); ok {
		s.exitVisual()
		size = visualExtent{linewise: linewise, lines: end.Line - start.Line + 1}
		if linewise {
			size.lines = s.visibleLines(start.Line, end.Line)
		}
		return start.Line, end.Line, size
	}
	size = s.repeatLines
	if size.linewise {
		rg := s.regionFromExtent(size)
		return rg.r.Start.Line, rg.endLine, size
	}
	first, size.lines = s.cursor.Line, max(size.lines, 1)
	return first, min(first+size.lines-1, s.lastLine()), size
}

// actUndo は、u（redo が false）と <C-r> である。回数の単位を取り消すかやり直す（FR-07）。
// 1 つも取り消せなければ失敗する。
//
// カーソルは、Vim の u_undoredo() と同じ規則で、最後に取り消した（やり直した）単位から決める（undoCursor）。
//
// req: FR-07
func actUndo(redo bool) actionFunc {
	return func(s *State, cmd editcmd.Command) error {
		done := 0
		for range max(cmd.Count, 1) {
			var (
				ch buffer.Change
				ok bool
			)
			if redo {
				ch, ok = s.buf.Redo()
			} else {
				ch, ok = s.buf.Undo()
			}
			if !ok {
				break
			}
			s.res.Changes = append(s.res.Changes, ch)
			s.cursor = s.undoCursor(s.buf.LastUndo())
			done++
		}
		if done == 0 {
			if redo {
				return failf("already at newest change")
			}
			return failf("already at oldest change")
		}
		// 再生の中の u と <C-r> の後の変更は、その前の単位へつながない（Vim 9.1 と同じ。replayundo.go の replayUnit）。
		s.playUndoStart = s.buf.UndoSeq()
		s.setCursorNormal(s.cursor)
		return nil
	}
}

// undoCursor は、アンドゥとリドゥの後のカーソルの位置を、Vim 9.1 の u_undoredo() と同じ規則で決める。
//
// 単位に記録した変更の前のカーソル（u.Cursor。Vim の uh_cursor）の行が、変わった行の範囲か、その前後の 1 行にあれば、その位置へ戻す。
// そうでなければ、変わった行の範囲の最初の行へ移る。ただし、その行が記録したカーソルの次の行なら、記録したカーソルの行へ移る
// （o の取り消しで、o を打った行へ戻る）。
// 移った行が記録したカーソルの行なら記録した列へ、そうでなければ最初の空白でない文字へ移る。
// 移った行がバッファの外なら、最後の行の最初の空白でない文字へ移る（最後の行を消す変更のリドゥ。記録した列は使わない。
// Vim 9.1 で `:3d` と `dd` のリドゥを確かめた。#86）。
//
// 記録したカーソルは、変更を始めたときのカーソルである。Vim と同じく、オペレーターでは範囲の始まり、
// dd や cc では最初の空白でない文字へ動かした後の位置を記録する（markUndoCursor）。
func (s *State) undoCursor(u buffer.UndoInfo) buffer.Position {
	cur := s.cursor
	if u.HasCursor && u.Cursor.Line >= u.Top-1 && u.Cursor.Line <= u.Top+u.Lines {
		cur = u.Cursor
	} else {
		cur.Line = u.Top
	}
	if u.HasCursor && u.Cursor.Line+1 == cur.Line && cur.Line > 0 {
		cur.Line--
	}
	if cur.Line > s.lastLine() {
		return s.firstNonBlankPos(s.lastLine())
	}
	if u.HasCursor && u.Cursor.Line == cur.Line {
		return s.clampPos(pos(cur.Line, u.Cursor.Byte))
	}
	return s.firstNonBlankPos(cur.Line)
}

// actCommandLine は、: である。コマンドラインモードへ移る。
// ビジュアルモードからは、選択を抜けて、選択した行の範囲 '<,'> を入力した状態で始める（Vim と同じ）。回数は使わない。
// ノーマルモードの回数は、カーソルの行からの行数の範囲にして入力した状態で始める。3: は .,.+2、1: は . である（Vim 9.1 と同じ。#634）。
// 範囲を取らないコマンドを続けて打つと、範囲の誤り（E481）になる。
func actCommandLine(s *State, c editcmd.Command) error {
	s.cmdline = s.cmdline[:0]
	switch {
	case s.mode.visual():
		s.exitVisual()
		s.cmdline = append(s.cmdline, []rune("'<,'>")...)
	case c.CountGiven && c.Count > 1:
		s.cmdline = append(s.cmdline, []rune(fmt.Sprintf(".,.+%d", c.Count-1))...)
	case c.CountGiven:
		s.cmdline = append(s.cmdline, '.')
	}
	s.mode = ModeCommandLine
	s.beginHistory()
	return nil
}

// startCommandLine は、コマンドラインモードへ移り、操作 ref の文字列（editcmd.Ref.CommandLineText。先頭の : を除く）を入力した状態で止まる
// （editcmd.CommandLineExtension の操作。<leader>ln の :rename ）。
// 続けて打った文字を足して <CR> で実行し、<Esc> で何も実行せずに戻る。
// 文字列の後にカーソルの位置の識別子を入れる操作では、target.IdentifierAt の識別子を足す。識別子の上に無ければ何も足さない。
// 識別子はバッファの行から決め、言語サーバーには問い合わせない（打鍵の応答を待たせないため。#726）。
// 回数は使わない。ビジュアルモードから呼ばれたら、選択を抜けてから入る（範囲は入れない。既定のキーはノーマルモードだけにある）。
// マクロの記録は、打ったキー（<leader>ln と、続けて打った文字）を記録し、再生ではキーから同じ割り当てを引き直す。
// このため、再生で入る識別子は、再生の時点のカーソルの位置のものである。
// CommandLineCheck が誤りを返せば、コマンドラインへ入らずにその誤りを返す（提供者の無いバッファの <leader>ln）。
//
// req: FR-95, FR-520
func (s *State) startCommandLine(ref editcmd.Ref) error {
	if s.CommandLineCheck != nil {
		if err := s.CommandLineCheck(ref.ID); err != nil {
			return err
		}
	}
	if s.mode.visual() {
		s.exitVisual()
	}
	text, identifier := ref.CommandLineText()
	if identifier {
		text += target.IdentifierAt(s.buf, s.cursor)
	}
	s.cmdline = append(s.cmdline[:0], []rune(text)...)
	s.mode = ModeCommandLine
	s.beginHistory()
	return nil
}
