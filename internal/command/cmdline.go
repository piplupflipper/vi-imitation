package command

import (
	"errors"
	"strings"

	"github.com/piplupflipper/vi-imitation/internal/command/ex"
	"github.com/piplupflipper/vi-imitation/internal/command/target"
	"github.com/piplupflipper/vi-imitation/internal/editcmd"
)

// ErrShellPending は、マクロの再生の途中の :{range}! と :r ! が外部のコマンドの実行を求めた（Result.Shell）ので、
// 再生を止めたことを表す。誤りではない。残りのキーは ErrBufferSwitched と同じく Result.Remaining に入り、
// 呼び出し側は FinishShell で出力を入れた後に、カーソルのあるバッファの State の ContinueReplay へ渡して再生を続ける。
// 実行できなかった、中断したときは、残りを捨てる（Vim の再生が誤りで止まるのと同じ）。
var ErrShellPending = errors.New("command: replay waits for an external command")

// suspendsReplay は、err が再生を止めて残りを Result.Remaining に積む理由（バッファの移動、外部のコマンドの実行、
// 拡張機能の結果の待ち）かを返す。
func suspendsReplay(err error) bool {
	return errors.Is(err, ErrBufferSwitched) || errors.Is(err, ErrShellPending) || errors.Is(err, ErrQueryPending)
}

// CommandLine は、コマンドラインモードで入力中の文字列（先頭の ":" を除く）を返す。
func (s *State) CommandLine() string { return string(s.cmdline) }

// cmdlineKey は、コマンドラインモードのキーを 1 個処理する。
//
// 文字の追加、<BS>（空なら抜ける）、<C-w>（前の単語を消す）、<C-u>（すべて消す）、<CR>（実行）、<Esc>（取り消し）、
// <Up> と <Down>（入力の履歴をたどる。FR-447）だけを扱う最小の行の編集である。
// カーソルの移動は持たない（カーソルは常に行末にある）。
// <C-w> の単語の区切りは、Vim 9.1 のコマンドラインと同じである（target.CommandLineWordStart）。
// <C-w> と <C-u> は、空の行では何もしない。空の行の <BS> と違い、コマンドラインを抜けない（Vim 9.1 と同じ）。
// ここで行の編集を持つのは、マクロの再生（@a）で記録した :s/a/b/<CR> や :<Up><CR> のようなキーを、State の中だけで再生するためである。
// 入力の履歴も、同じ理由でこの State が持つ（cmdhistory.go）。
// 補完の候補の一覧を出している間の <Up> と <Down> は、呼び出し側（internal/editor の wildKey）が候補を選ぶのに使い、ここへは渡さない。
//
// <CR> と <Esc> で入力を終えた行は、入力の履歴に積む（pushHistory。FR-446）。空の行の <BS> で抜けたときは積まない。
//
// 検索（/ と ?）のパターンの入力も、同じ行の編集を使う。<CR> で検索を実行し、<Esc> と空の行の <BS> で、
// 入力を始めたモード（ノーマルモードかビジュアルモード）へ戻る（startSearch）。
// 検索のパターンの入力では、<C-g> と <C-t> で、打つたびの検索で出す一致を次と前の一致へ動かす（stepSearch。FR-153）。
//
// 囲みの関数名と文字列の入力（surroundinput.go）も、同じ行の編集を使う。入力の履歴には積まず、<Up> と <Down> は何もしない。
//
// req: FR-01, FR-446, FR-447, FR-488, FR-527
func (s *State) cmdlineKey(k editcmd.Key) {
	walk := k.Mod == 0 && (k.Code == editcmd.CodeUp || k.Code == editcmd.CodeDown)
	s.noteHistoryKey(!walk)
	switch {
	case s.surround != nil && walk:
	case s.surround != nil && k == editcmd.Special(editcmd.CodeEnter):
		line := string(s.cmdline)
		s.cmdline = s.cmdline[:0]
		s.finishSurround(line)
	case s.surround != nil && (k == editcmd.Esc || k == editcmd.Special(editcmd.CodeBackspace) && len(s.cmdline) == 0):
		s.cancelSurround()
	case s.search.pending != nil && k.Mod == editcmd.ModCtrl && k.Code == editcmd.CodeRune && (k.Rune == 'g' || k.Rune == 't'):
		s.stepSearch(k.Rune == 'g')
	case k == cmdlineDeleteWordKey:
		s.truncateCmdline(target.CommandLineWordStart(s.cmdline))
	case k == cmdlineDeleteAllKey:
		s.truncateCmdline(0)
	case k.Mod != 0:
	case walk:
		s.walkHistory(k.Code == editcmd.CodeUp)
	case k.Code == editcmd.CodeEsc:
		s.pushHistory(s.CommandLineType(), string(s.cmdline))
		if s.search.pending != nil {
			s.cancelSearch()
			return
		}
		s.mode = ModeNormal
		s.cmdline = s.cmdline[:0]
	case k.Code == editcmd.CodeEnter:
		line := string(s.cmdline)
		s.cmdline = s.cmdline[:0]
		// 実行する前に積む（Vim と同じ）。:e のように別のバッファへ移るコマンドでも、履歴は移った先の State と共有する（Shared）。
		s.pushHistory(s.CommandLineType(), line)
		if s.search.pending != nil {
			s.finishSearch(line)
			return
		}
		s.mode = ModeNormal
		s.runCommandLine(line)
	case k.Code == editcmd.CodeBackspace:
		if len(s.cmdline) == 0 {
			if s.search.pending != nil {
				s.cancelSearch()
				return
			}
			s.mode = ModeNormal
			return
		}
		s.truncateCmdline(len(s.cmdline) - 1)
	case k.Code == editcmd.CodeTab:
		s.cmdline = append(s.cmdline, '\t')
	case k.Code == editcmd.CodeRune:
		s.cmdline = append(s.cmdline, k.Rune)
	}
}

// cmdlineKey が読む、コマンドラインの文字を消すキー。
var (
	cmdlineDeleteWordKey = editcmd.Key{Code: editcmd.CodeRune, Rune: 'w', Mod: editcmd.ModCtrl}
	cmdlineDeleteAllKey  = editcmd.Key{Code: editcmd.CodeRune, Rune: 'u', Mod: editcmd.ModCtrl}
)

// truncateCmdline は、コマンドラインの先頭の n 文字を残し、後ろを消す（<BS>、<C-w>、<C-u>）。
// 検索のパターンが空になったら、<C-g> と <C-t> で動かした数を 0 に戻し、次に打つパターンを打ち始めた位置から探す
// （Vim 9.1 と Neovim 0.12.5 の /foo<C-g><C-u>bar<CR> は、最初の bar へ移る。<BS> で空にしたときも同じ）。
//
// req: FR-153, FR-527
func (s *State) truncateCmdline(n int) {
	s.cmdline = s.cmdline[:n]
	if n == 0 && s.search.pending != nil {
		s.search.pending.steps = 0
	}
}

// ExecuteCommandLine は、コマンドラインで確定した文字列 line を Ex コマンドとして実行し、ノーマルモードへ戻る（FR-08）。
// 行の編集を呼び出し側が持つ場合に、<CR> で確定した文字列を渡す口である。
// :w や :q のようなエディタの動作は Result.Actions で返す。:d が消した行はレジスターに入れる。
//
// req: FR-01
func (s *State) ExecuteCommandLine(line string) Result {
	s.begin(nil)
	if s.search.pending != nil {
		// 検索のパターンの入力の途中に Ex コマンドの実行を求められたら、検索を取り消してから実行する。
		s.cancelSearch()
	}
	if s.surround != nil {
		s.cancelSurround()
	}
	if s.mode.visual() {
		s.exitVisual()
	}
	s.mode = ModeNormal
	s.cmdline = s.cmdline[:0]
	s.runCommandLine(line)
	return s.take()
}

// applyExResult は、行 l の Ex コマンドの結果を、カーソルとレジスターと Result に反映する。
// 確認が要る結果（Result.Confirm）は、Result.Confirm へ渡す。
//
// カーソルを移す行が閉じた範囲の隠した行なら、残る行へ移し、範囲は開かない（:5、:/pat/、閉じた範囲の中を置き換えた :s など。
// Neovim 0.12.5 も開かない）。
//
// req: FR-468
func (s *State) applyExResult(l *ExLine, res ex.Result, err error) {
	defer s.settleFold(false)
	if res.Confirm != nil {
		s.res.Confirm = res.Confirm
	}
	if res.Jumped {
		// 実行する前のカーソルの位置を記録する（Vim の setpcmark は編集の前に働く）。
		// Ex コマンドの変更を Result に入れる前に記録するので、呼び出し側は記録した位置をその変更でずらす（:d が消した行の中の位置など）。
		s.markJump()
	}
	s.res.Changes = append(s.res.Changes, res.Changes...)
	if res.Notice.Text != "" {
		// :{range}! と :r ! の行の数と、シェルの終了コードの通知（FR-81）。
		s.res.Message = Message{Text: res.Notice.Text, Warning: res.Notice.Warning}
	}
	if res.Shell != nil {
		s.res.Shell = res.Shell
		s.shellWait = nil
		if s.playDepth > 0 {
			// 再生の途中なら、ErrBufferSwitched と同じく残りのキーを Result.Remaining に積んで止める。
			// 呼び出し側は、外部のコマンドが終わって出力を入れた後に ContinueReplay で続ける。
			// 出力と続きの変更を、止める前の再生の単位へつなぎ、ドットリピートの値などは止めたときのものを使うために控える（FinishShell）。
			s.shellWait = &shellSuspend{work: s.work, join: s.replayUnit()}
			s.fail(ErrShellPending)
		}
	}
	// 1 回の Ex コマンドの行の中の削除（:g/pat/d、:d|d）は、履歴の 1 件として扱う（基本設計 4.5）。
	// 最初に積んだ後の削除は、積む代わりに履歴の先頭を置き換える（Vim の無名のレジスターが最後に消した行を持つのと同じ）。
	for _, d := range res.Deletions {
		if s.writeRegister(d.Register, Register{Text: strings.Join(d.Lines, "\n"), Linewise: true}, true, l.pushed) {
			l.pushed = true
		}
	}
	// インサートモードで実行するのは、設定の keymap に書いた Ex コマンドだけである（keymapCommand。FR-154）。
	line := s.folds().Head(min(res.Cursor, s.lastLine()))
	switch res.Move {
	case ex.CursorFirstNonBlank:
		s.setCursorAfterEx(s.firstNonBlankPos(line))
	case ex.CursorLineStart:
		s.setCursorAfterEx(pos(line, 0))
	case ex.CursorKeepColumn:
		s.setCursorAfterEx(pos(line, s.cursor.Byte))
	case ex.CursorUnchanged:
		s.setCursorAfterEx(s.cursor)
	}
	if err != nil {
		s.fail(err)
		return
	}
	for _, a := range res.Actions {
		switch a.Kind {
		case ex.ActionExtCommand:
			// 拡張機能のコマンドは、呼び出し側へ返さずにここで問い合わせる。
			// キーから呼んだ拡張機能の操作と同じく、期限の扱い（FR-17、FR-18）と再生中の待ち（FR-19）を通すためである。
			s.runExtCommand(a)
		case ex.ActionOperation:
			if err := s.exOperation(a.Operation); err != nil {
				s.fail(err)
			}
		case ex.ActionWrite, ex.ActionQuit, ex.ActionEdit, ex.ActionCheckTime, ex.ActionBuffer, ex.ActionJump, ex.ActionJumpList,
			ex.ActionWriteAll, ex.ActionQuitAll, ex.ActionBufferDelete, ex.ActionRegisterList, ex.ActionTabMove, ex.ActionDiff,
			ex.ActionPopup, ex.ActionTabNew, ex.ActionTabSend, ex.ActionTabSplit, ex.ActionSuspend:
			s.res.Actions = append(s.res.Actions, a)
		}
	}
	if s.res.Err == nil && s.playDepth > 0 && len(s.res.Actions) > 0 && s.Navigator != nil {
		// マクロの再生の途中なら、動作（溜めた前の行のものを含む）をその場で行う（#172）。
		// 呼び出し側へ返して Feed の後に行うと、:e や :bn の後のキーが元のバッファで動く。
		// 別のバッファへ移ったら ErrBufferSwitched で止まり、行の残りと再生の残りは移った先のバッファで続く（runLine と playKeys）。
		acts := s.res.Actions
		s.res.Actions = nil
		if err := s.Navigator.RunActions(acts, l); err != nil {
			s.fail(err)
		}
	}
}

// FinishShell は、Result.Shell で求められた外部のコマンドの結果を受け取り、出力でバッファを変える（FR-81）。
// out と status は、コマンドの出力（標準出力と標準エラー出力を合わせたもの）と終了コードである。
// err が nil でなければ（起動できない、中断した、出力が上限を超えた）、バッファを変えずに err を失敗として返す。
// 変更はアンドゥの 1 単位で、カーソルと通知は ex.ShellRequest.Finish が Vim に合わせて決める。
//
// マクロの再生の途中で求めた（ErrShellPending）外部のコマンドなら、Vim の @a と同じく再生の全体を 1 回の u で戻せるように、
// 止める前の再生が作ったアンドゥの単位が履歴の末尾のままであれば、出力をそこへつなぐ（buffer.Buffer.JoinUndoGroup。ResumeReplay と同じ）。
// 続く ContinueReplay は、再生の残りの変更を同じ単位へつなぐ。
// 実行中に別の client の操作でドットリピートの値、直前の検索、直前の :s、直前の f、@@ のレジスターが替わっていても、
// 止めたときの値を使う（ResumeReplay と同じ）。
// 実行中にバッファが変わっていれば、ex.ShellRequest.Finish が出力を捨てて誤りを返すので、再生も止まる（ResumeReplay の ErrStale に当たる）。
//
// req: FR-07, FR-81
func (s *State) FinishShell(req *ex.ShellRequest, out []byte, status int, err error) Result {
	w := s.shellWait
	s.shellWait, s.shellJoin = nil, nil
	if w != nil {
		s.begin(w.work)
	} else {
		s.begin(nil)
	}
	if err != nil {
		s.fail(err)
		return s.take()
	}
	start := s.buf.UndoSeq()
	if w != nil && w.join.tip != 0 {
		if s.buf.JoinUndoGroup(w.join.tip) {
			start = w.join.start
		}
	} else {
		s.buf.BeginUndoGroup()
	}
	res, err := req.Finish(s.buf, &s.Ex, s.cursor.Line, out, status)
	s.buf.EndUndoGroup()
	s.applyExResult(newExLine(""), res, err) // 外部のコマンドは行の最後のコマンドなので、続きは無い
	if tip := s.buf.UndoTip(); w != nil && s.res.Err == nil && tip > start {
		s.shellJoin = &undoJoin{tip: tip, start: start}
	}
	return s.take()
}

// undoJoin は、止めた再生の続きの変更をつなぐアンドゥの単位である。
// tip はその単位の識別子（buffer.Buffer.UndoTip）、start は再生を始めたときに最後に付けていた識別子（State.playUndoStart）である。
// 再生が単位を作っていなければ、どちらも 0 である（replayUnit）。
type undoJoin struct {
	tip, start uint64
}

// shellSuspend は、再生の途中で外部のコマンドを待つために止めたときの控えである（applyExResult が作り、FinishShell が使う）。
type shellSuspend struct {
	// join は、止める前の再生が作ったアンドゥの単位である。単位を作っていなければ tip が 0 で、つながない。
	join undoJoin
	// work は、止めたときのドットリピートの値などである。再生の残り（ReplaySegment.work）と同じものを指す。
	work *repeatWork
}

// Confirm は、Result.Confirm で求められた確認への利用者の答えを受け取り、yes なら Ex コマンドの続きを実行する。
// no なら何もせずに空の Result を返す。
// 確認を求めた Feed などの後、バッファと State を変えずに呼ぶ（ex.Confirm.Accept の前提）。
// 続きがまた確認を求めたら、Result.Confirm に入る。続きの編集は、確認を求める前の編集とは別のアンドゥの単位になる。
//
// req: FR-08
func (s *State) Confirm(cf *ex.Confirm, yes bool) Result {
	s.begin(nil)
	if cf != nil && yes {
		s.runLine(&ExLine{Line: cf.Accept()})
	}
	return s.take()
}
