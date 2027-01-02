package editor

import (
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/internal/buffer"
	"github.com/piplupflipper/vi-imitation/internal/command"
	"github.com/piplupflipper/vi-imitation/internal/editcmd"
	"github.com/piplupflipper/vi-imitation/internal/exthost"
	"github.com/piplupflipper/vi-imitation/internal/rpc"
	"github.com/piplupflipper/vi-imitation/internal/ui"
)

// request は、拡張機能からのリクエストのイベントが共通に持つメソッドである。
type request interface {
	Done() <-chan struct{}
	ReplyError(err error) error
}

// closed は、リクエストが取り消されたか、拡張機能の接続が閉じたかを返す。
func closed(r request) bool {
	select {
	case <-r.Done():
		return true
	default:
		return false
	}
}

// invalidParams は、params の誤りを表す JSON-RPC のエラーを返す。
func invalidParams(format string, args ...any) error {
	return &rpc.Error{Code: rpc.CodeInvalidParams, Message: fmt.Sprintf(format, args...)}
}

// handleEvent は、exthost のイベントを 1 件処理する（基本設計 5.3）。
// リクエストは、取り消されていれば応答せずに捨てる（exthost.Event の doc）。
func (e *Editor) handleEvent(ev exthost.Event) {
	if r, ok := ev.(request); ok && closed(r) {
		return
	}
	defer e.typedBy(nil)() // 拡張機能が動かしている間は、利用者のキーの処理ではない（closedByUser）
	if extID := selectionResult(ev); extID != "" {
		defer e.settleClosed(extID)
	}
	switch ev := ev.(type) {
	case *exthost.QueryResult:
		if p := e.deferred; p != nil && ev.Tag == p.tag {
			c := p.client
			if c == nil || c.detached {
				c = e.op
			}
			e.withView(c, func(e session) { e.applyDeferred(p, ev) })
		} else if c := e.replayFor(ev.Tag); c != nil {
			e.replayAnswered(c, ev)
		} else if t, ok := ev.Tag.(windowWaitTag); ok {
			e.windowAnswered(t.w, ev) // 拡張機能が開く窓の待ち（windowwait.go。FR-461）
		} else if t, ok := ev.Tag.(completeTag); ok {
			e.consoleCompleted(t, ev) // 書き足すテキストと入力の行の組の補完（consolecomplete.go。FR-297）
		} else if t, ok := ev.Tag.(insertCompleteTag); ok {
			// インサートモードの補完（insertcomplete.go。FR-420）。問い合わせた client で当てる。
			if t.c.attached() {
				e.withView(t.c, func(e session) { e.insertCompleted(t, ev) })
			}
		} else if t, ok := ev.Tag.(insertResolveTag); ok {
			e.on(t.c).insertResolved(t, ev) // インサートモードの補完の候補の解決（insertcomplete.go。FR-425）
		} else if t, ok := ev.Tag.(breakpointTag); ok {
			e.breakpointApplied(t, ev) // ブレークポイントを足し、消す口の中継（breakpoint.go。FR-443）
		} else if t, ok := ev.Tag.(debugRunTag); ok {
			e.debugRunAnswered(t, ev) // 構成を渡すデバッグの開始の中継（debugstart.go。FR-532）
		} else if t, ok := ev.Tag.(insertSigTag); ok {
			// インサートモードのシグネチャ（insertsig.go。FR-428）。問い合わせた client で当てる。
			if t.c.attached() {
				e.withView(t.c, func(e session) { e.insertSignatureAnswered(t, ev) })
			}
		}
		// それ以外は、期限を超えたか取り消した問い合わせの結果なので捨てる（FR-17）。
	case *exthost.StateChange:
		e.stateChange(ev)
	case *exthost.RestartRefused:
		e.restartRefused(ev)
	case *exthost.EditRequest:
		e.editRequest(ev)
	case *exthost.MessageShow:
		e.withView(e.extView(ev.Extension), func(e session) {
			e.yieldPopupNotice(ev.Extension)
			e.showExtMessage(ui.Message{Text: ev.Params.Text, Level: messageLevel(ev.Params.Level)})
		})
	case exthost.DisplaySet:
		e.receiveDisplay(ev)
	case *exthost.PopupShow:
		e.showPopup(ev.Params)
	case *exthost.StatusLineSet:
		e.setStatusPart(ev.Extension, ev.Params)
	case *exthost.ProgressReport:
		e.reportProgress(ev.Extension, ev.Params)
	case *exthost.BandSet:
		e.setBand(ev.Extension, ev.Params)
	case *exthost.PopupOpenRequest:
		// 窓を待っている client があれば、そこに出し、残したキーを渡す（windowwait.go）。
		w := e.askedWindow(ev.Extension, ev.Params.WindowToken, &ev.Params.Component)
		c := e.windowClient(ev.Extension, w)
		e.withView(c, func(e session) { e.popupOpenRequest(ev, w) })
		e.settleWindow(c.windowWait)
	case *exthost.BufferCreateRequest:
		e.bufferCreateRequest(ev)
	case *exthost.BufferUpdateRequest:
		e.bufferUpdateRequest(ev)
	case *exthost.BufferDisposeRequest:
		e.bufferDisposeRequest(ev)
	case *exthost.DiffStartRequest:
		e.diffStartRequest(ev)
	case *exthost.PaneOpenRequest:
		e.extOpened(ev.Extension) // 選んだ後に取っておいたキーは、開いたペインか元の画面へ（inputask.go の startAskGap）
		w := e.askedWindow(ev.Extension, ev.Params.WindowToken, &ev.Params.Component)
		c := e.windowClient(ev.Extension, w)
		e.withView(c, func(e session) { e.paneOpenRequest(ev, w) })
		e.settleWindow(c.windowWait)
	case *exthost.EditorListRequest:
		e.withView(e.extView(ev.Extension), func(e session) { _ = ev.Reply(e.editorList(ev.Params.List)) })
	case *exthost.EditorExecuteRequest:
		e.editorExecuteRequest(ev)
	case *exthost.OptionSetRequest:
		e.optionSetRequest(ev)
	case *exthost.OptionGetRequest:
		e.optionGetRequest(ev)
	case *exthost.RegisterSetRequest:
		e.registerSetRequest(ev) // 拡張機能がレジスターへ入れる口（regset.go。FR-315）
	case *exthost.BreakpointEditRequest:
		e.breakpointEditRequest(ev) // ブレークポイントを足し、消す口（breakpoint.go。FR-443）
	case *exthost.DebugStartRequest:
		e.debugStartRequest(ev) // 構成を渡すデバッグの開始（debugstart.go。FR-532）
	case *exthost.PaneResizeRequest:
		e.paneResizeRequest(ev) // 開いているペインの幅を変える口（paneresize.go。FR-451）
	case *exthost.ViewUpdate:
		e.viewUpdate(ev)
	case *exthost.ViewClose:
		e.viewClose(ev)
	case *exthost.ViewAppend:
		e.viewAppend(ev)
	case *exthost.EditorStateRequest:
		_ = ev.Reply(e.editorState())
	case *exthost.EditorOpenRequest:
		e.extOpened(ev.Extension) // 選んだ後に取っておいたキーは、開いたファイルへ（inputask.go の startAskGap）
		e.withView(e.extView(ev.Extension), func(e session) { e.editorOpenRequest(ev) })
	case *exthost.BufferSaveRequest:
		e.bufferSaveRequest(ev)
	case *exthost.DiagnosticListRequest:
		_ = ev.Reply(e.diagnosticList(ev.Params))
	case *exthost.ChoiceAskRequest:
		e.enqueueQuestion(ev.Extension, &extQuestion{choice: ev})
	case *exthost.InputAskRequest:
		e.enqueueQuestion(ev.Extension, &extQuestion{input: ev, text: ev.Params.Default})
	default:
		e.log.Warn("未知のイベント", "type", fmt.Sprintf("%T", ev))
	}
}

// extView は、拡張機能 extID が後から届けるもの（editor/open、message/show、choice/ask）を出す client を返す。
// その拡張機能へ最後に問い合わせを始めた client で、その client が終わっていれば（または問い合わせていなければ）操作中の client である
// （PR #223 のレビューの裁定要 2 へのオーケストレータの決定。仮）。
func (e *Editor) extView(extID string) *clientView {
	if c := e.extClient[extID]; c != nil && !c.detached {
		return c
	}
	return e.op
}

func messageLevel(l ext.MessageLevel) ui.MessageLevel {
	switch l {
	case ext.MessageWarning:
		return ui.MessageWarning
	case ext.MessageError:
		return ui.MessageError
	case ext.MessageInfo:
	}
	return ui.MessageInfo
}

// stateChange は、拡張機能の状態の変化を処理する。異常で終わったら 1 行のメッセージで知らせ、表示のデータを消す（基本設計 8 章、6.7）。
// 止まった拡張機能が option/set で入れた設定の値も捨てる（clearExtOptions。FR-190、FR-191）。
// :ext restart による起動し直しの完了と、稼働中になる前の失敗は、コマンドを実行した client に知らせる（takeRestart）。
// 宣言ファイルが変わったので起動しなかったことは、無効になったときに 1 回だけ知らせる。無効の拡張機能は起動の契機で起動しないので、繰り返さない。
//
// req: FR-505, FR-524
func (e *Editor) stateChange(ev *exthost.StateChange) {
	asker := e.takeRestart(ev)
	e.clearProgressLater(ev)
	// 送った窓の中身を忘れ、次に稼働中になったら、すべての窓を送り直す（window.go。FR-235）。
	e.forgetWindows(ev.Extension)
	switch ev.State {
	case exthost.StateRestartWait, exthost.StateDisabled, exthost.StateNotStarted:
		e.clearExtOptions(ev.Extension)
	case exthost.StateStarting, exthost.StateRunning, exthost.StateStopping:
	}
	switch ev.State {
	case exthost.StateRestartWait, exthost.StateDisabled:
		e.clearExtension(ev.Extension)
		e.closeExtensionFloats(ev.Extension)
		if ev.State == exthost.StateDisabled && ev.Err == nil && e.extManage.stopped[ev.Extension] {
			// :ext sync が削除の後に止めた（exthost.Host.Disable）。
			// 異常ではないので知らせず、:ext sync の結果のメッセージを残す。
			delete(e.extManage.stopped, ev.Extension)
			break
		}
		text := e.stoppedText(ev)
		e.withView(asker, func(e session) { e.showError(errors.New(text)) })
	case exthost.StateNotStarted:
		// 起動した後に未起動へ戻るのは、:ext sync が入れ替えの後に止めたとき（exthost.Host.Reload）と、
		// :ext restart で起動し直すとき（exthost.Host.Restart）である。
		e.clearExtension(ev.Extension)
		// 並びに部品を置いた拡張機能は、起動の契機を待たずに起動し直し、部品を送り直させる（PR #239 のレビューの必須 1）。
		// activation の無い、部品だけを足す拡張機能は、Reload が契機で起動し直さないので、ここで起動しないと部品が消えたままになる。
		// Restart では、もう起動中か稼働中なので、ここでは何も起きない。
		e.restartStatusExtension(ev.Extension)
		e.closeExtensionFloats(ev.Extension)
	case exthost.StateRunning:
		if ev.ByRestart {
			e.withView(asker, func(e session) { e.showRestarted(ev.Extension) })
		}
		return
	case exthost.StateStarting, exthost.StateStopping:
		return
	}
	e.windowExtensionStopped(ev.Extension)
}

// editRequest は、buffer/edit を処理する。元にしたバージョン番号が現在と一致した場合だけ適用する（FR-15）。
//
// req: FR-15
func (e *Editor) editRequest(ev *exthost.EditRequest) {
	bs := e.findBuffer(ev.Params.Buffer)
	if bs == nil {
		_ = ev.ReplyError(invalidParams("unknown buffer %d", ev.Params.Buffer))
		return
	}
	if bs.buf.ReadOnly() {
		// 編集を禁止したバッファは、編集の無い（noLines と endOfLine だけの）要求も断る（FR-118。readOnlyError の doc）。
		// 画面に出さないバッファ（FR-109）なら、拡張機能はこの後も保存しないので、変更の無いまま残さずに閉じる。
		if bs.offscreen && bs.view.owner == nil && !bs.buf.Modified() {
			e.closeBufferState(bs)
		}
		_ = ev.ReplyError(readOnlyError())
		return
	}
	ch, err := e.applyExternal(bs, fromExtTx(ev.Params.Transaction))
	switch {
	case errors.Is(err, buffer.ErrVersionMismatch):
		_ = ev.Reply(ext.BufferEditResult{Applied: false, Version: ext.Version(bs.buf.Version())})
	case err != nil:
		_ = ev.ReplyError(invalidParams("%v", err))
	default:
		e.applyLineState(bs, ev.Params)
		_ = ev.Reply(ext.BufferEditResult{Applied: ch.Before != ch.After, Version: ext.Version(bs.buf.Version())})
	}
}

// applyLineState は、buffer/edit の noLines と endOfLine を、適用した後のバッファへ反映する（ext.BufferEditParams）。
// 外から書き換えたファイルを :e で読み直したのと同じ状態（reload）にするためのもので、変更としては扱わない。
// 拡張機能へ送る finalNewline が変われば、buffer/open で送り直させる。
func (e *Editor) applyLineState(bs *bufferState, p ext.BufferEditParams) {
	if p.NoLines == nil && p.EndOfLine == nil {
		return
	}
	if p.EndOfLine != nil {
		bs.buf.SetTrailingNewline(*p.EndOfLine)
	}
	switch {
	case p.NoLines == nil:
	case *p.NoLines:
		bs.buf.MarkNoLines()
	default:
		bs.buf.MarkHasLines()
	}
	e.syncFinalNewline(bs)
}

// applyExternal は、利用者の操作でない編集（buffer/edit、buffer/willSave）を、アンドゥの 1 単位として適用する。
// カーソルとビジュアルモードの選択の両端は、診断と同じ規則で編集に合わせてずらす。
// アンドゥの単位には、適用する前のカーソルを記録する（Vim で setline() の変更を u で取り消したときと同じ位置へ戻る）。
func (e *Editor) applyExternal(bs *bufferState, tx buffer.Transaction) (buffer.Change, error) {
	before := bs.view.state.Cursor()
	ch, err := bs.buf.Apply(tx)
	if err != nil {
		return ch, err
	}
	if len(tx.Edits) > 0 {
		bs.buf.SetUndoCursor(before)
	}
	bs.foreignEdit = ch.After // 本文の外でも、スニペットの入力位置の移動を終えない（snippetsession.go。FR-495）
	e.commitChange(bs, ch)
	// カーソルとビジュアルモードの選択の両端を、それぞれ編集に合わせてずらす（select-all の後に末尾の行を消しても、選択がバッファの外を指さない）。
	bs.view.state.ShiftPositions(func(p buffer.Position) (buffer.Position, bool) { return shiftKept(p, ch.Edits) })
	return ch, nil
}

// shiftKept は、shiftAll と同じく位置 p を編集の列 eds で順にずらし、p がどれかの編集の範囲の内側
// （範囲の始まりより後ろで、終わりより前）にあったかを一緒に返す（command.State.ShiftPositions の inside）。
func shiftKept(p buffer.Position, eds []buffer.Edit) (buffer.Position, bool) {
	inside := false
	for _, ed := range eds {
		if ed.Range.Start.Less(p) && p.Less(ed.Range.End) {
			inside = true
		}
		p = shiftPos(p, ed)
	}
	return p, inside
}

// popupMark は、拡張機能の操作を問い合わせた State と、その時点で State が解釈していたキーの数である。
type popupMark struct {
	state *command.State
	keys  uint64
}

// modeName は、command のモードを ext のモードの名前にする。
func modeName(m command.Mode) ext.Mode {
	switch m {
	case command.ModeInsert:
		return ext.ModeInsert
	case command.ModeVisual:
		return ext.ModeVisual
	case command.ModeVisualLine:
		return ext.ModeVisualLine
	case command.ModeCommandLine:
		return ext.ModeCommandLine
	case command.ModeNormal:
	}
	return ext.ModeNormal
}

// editorState は、editor/state の結果を作る（基本設計 6.7）。
func (e *Editor) editorState() ext.EditorStateResult {
	st := e.cur.state
	res := ext.EditorStateResult{
		Buffer: e.cur.id,
		Cursor: toExtPos(st.Cursor()),
		Mode:   modeName(st.Mode()),
	}
	if start, end, linewise, ok := st.Selection(); ok {
		if end.Less(start) {
			start, end = end, start
		}
		b := e.cur.buf
		if linewise {
			start.Byte = 0
			end.Byte = len(b.Line(end.Line))
		} else {
			// 終わりが行末の後（空の行を含む）なら、その行の改行まで含める。d が消す範囲と揃える（#89）。
			line := b.Line(end.Line)
			switch {
			case end.Byte < len(line):
				_, n := utf8.DecodeRuneInString(line[end.Byte:])
				end.Byte += n
			case end.Line+1 < b.LineCount():
				end = buffer.Position{Line: end.Line + 1}
			}
		}
		res.Selections = []ext.Range{toExtRange(buffer.Range{Start: start, End: end})}
	}
	for _, bs := range e.bufs {
		res.Buffers = append(res.Buffers, ext.BufferInfo{
			Buffer: bs.id, Path: bs.path, FileType: bs.fileType(),
			Version: ext.Version(bs.buf.Version()), Modified: bs.buf.Modified(),
			ReadOnly: bs.buf.ReadOnly(), ChangedOnDisk: bs.path != "" && writeConflict(bs) != nil,
		})
	}
	// diff/start で分割できるか（ext.EditorStateResult.CanSplit。#245）。カーソルのあるタブの client のペインで決める。
	c := e.view
	if o := e.tab().owner; o != nil {
		c = o
	}
	res.CanSplit = e.canSplit(c)
	res.WorkDir = e.workDir()
	return res
}

// editorOpenRequest は、editor/open を処理する。
// focus が false で、まだ開いていないファイルを開いたら、タブにせず、画面に出さないバッファにする（FR-109。offscreen.go）。
// tab（ext.EditorOpenParams.Tab）を付けたら、editorOpen がタブにするので、画面に出さないバッファにはならない（FR-394）。
//
// req: FR-109
func (e *Editor) editorOpenRequest(ev *exthost.EditorOpenRequest) {
	p := ev.Params
	fresh := p.Buffer == nil && !p.Focus && p.Path != "" && e.findPath(e.absPath(p.Path)) == nil
	bs, moved, err := e.editorOpen(p)
	if err != nil {
		_ = ev.ReplyError(err)
		return
	}
	if fresh && bs.owner == nil {
		bs.offscreen = true
	}
	// LeavePane は、ペインの部品の中のキーへの応答で、フォーカスを元の client のペインへ移す指定である（FR-413）。Peek では読まない。
	// Peek の写しのバッファはどのタブでもない（owner が nil）ので move も偽になるが、Peek の扱いを変えたときに備えて明示して外す
	// （TestPaneKeyLeavePanePeek）。
	e.focusAfterPane(ev.Extension, p.Focus && bs.owner == e.view, p.LeavePane && !p.Peek)
	e.noteReplayOpen(ev.Extension, bs, p.Focus)
	_ = ev.Reply(ext.EditorOpenResult{Buffer: bs.id, Version: ext.Version(bs.buf.Version()), Moved: moved})
}

// editorOpen は、editor/open の params に従い、ファイルかバッファを開き、カーソルを動かす（基本設計 6.7）。
// 既に開いているファイルなら、新しく開かずにそのバッファを使う。
// 開いたバッファは exthost.Host.OpenBuffer で稼働中の拡張機能すべてへ送るので、要求した拡張機能にも応答より先に届く。
//
// focus が false で tab（ext.EditorOpenParams.Tab）を付けたら、どのタブでもないバッファを、読み込んでいる client の
// カーソルのあるタブの右に足す（addTab。focus が true のときの enter と同じ場所）。カーソルのあるタブとフォーカスは替えない。
// 既にどれかの client のタブなら、タブを動かさない。command/execute の結果の Open（openFromCommand と doPendingOpens）も、ここを通る。
//
// req: FR-394
func (e *Editor) editorOpen(p ext.EditorOpenParams) (*bufView, bool, error) {
	bs, moved, _, err := e.openTarget(p)
	return bs, moved, err
}

// openTarget は、editorOpen の本体である。移る動作が別の client へ頼んだだけで戻ったか（enter の結果）も返す。
func (e *Editor) openTarget(p ext.EditorOpenParams) (bs *bufView, moved bool, out outcome, err error) {
	if err = p.Validate(); err != nil {
		return nil, false, outcome{}, invalidParams("%v", err)
	}
	if p.Peek {
		bs, err = e.peekOpen(p)
		return bs, false, outcome{}, err
	}
	prev, reused := e.cur, false
	if p.Buffer != nil {
		bs = e.findBuffer(*p.Buffer).viewOrNil()
		if bs == nil {
			return nil, false, outcome{}, invalidParams("unknown buffer %d", *p.Buffer)
		}
	} else {
		// 起動したときの名前の無い空のバッファから移るなら、:e と同じくその番号を使い直す（openFile の focus）。
		// 入力の途中のバッファからは移さないので、使い直さない。
		mode := e.cur.state.Mode()
		reuse := p.Focus && reusable(e.cur.bufferState) && mode != command.ModeInsert && mode != command.ModeCommandLine
		bs, err = e.openFile(p.Path, reuse)
		if err != nil {
			return nil, false, outcome{}, err
		}
		reused = reuse && bs == prev
	}
	if p.Tab && !p.Focus && bs.owner == nil {
		// 画面に出さないバッファ（FR-109）も、addTab が offscreen を下ろしてふつうのタブにする。
		e.addTab(bs)
	}
	// カーソルのあるバッファの中の移動は、ジャンプとして記録する（定義へ移動の後の <C-o> で戻れるように）。
	// 別のバッファへ移るときと、使い直したときは、openFile か enter が移る前の位置を記録するので、移った先のバッファの中の移動は記録しない。
	jump := prev == bs && !reused
	if p.Focus && e.cur != bs {
		mode := e.cur.state.Mode()
		inputting := mode == command.ModeCommandLine || (mode == command.ModeInsert && e.keyActions == 0)
		if inputting {
			// 外からの要求（拡張機能の editor/open）では、入力の途中のバッファからは移さない。開くことと、そのバッファのカーソルを動かすことだけを行う。
			// 利用者のキーで呼んだコマンドの結果の Open（keymap の Ex コマンドをインサートモードで呼んだとき。doPendingOpens と openFromCommand。FR-154）は、
			// :tab.new と同じく移り、インサートモードを移った先で続ける（switchTo。Vim 9.1 の <Cmd>buffer b.txt<CR> と同じ）。
			e.message = infoMessage(fmt.Sprintf("%s を開きました", displayName(bs.bufferState)))
		} else {
			out = e.enter(bs)
		}
	}
	return bs, e.moveCursor(bs, p, jump), out, nil
}

// bufferSaveRequest は、buffer/save を処理する。利用者の保存と同じ保存の流れを通る（基本設計 6.7）。
// 画面に出さないバッファ（FR-109）は、書き出せたら、応答の前に閉じる（closeOffscreen）。
// 止まっている拡張機能の整形を省いたことは、タブのバッファなら :w と同じく知らせ、画面に出さないバッファなら変えたファイルの一覧に添える。
//
// 誤りと警告は、操作中の client と、拡張機能が操作していた client（message/show と同じ extClient）の両方に出し、書き込んだ知らせと
// 整形を省いた知らせは、拡張機能が操作していた client に出す（messages.go の規則。#979）。
//
// req: FR-109, FR-506
func (e *Editor) bufferSaveRequest(ev *exthost.BufferSaveRequest) {
	bs := e.findBuffer(ev.Params.Buffer)
	if bs == nil {
		_ = ev.ReplyError(invalidParams("unknown buffer %d", ev.Params.Buffer))
		return
	}
	if v := ev.Params.Version; v != nil && uint64(*v) != bs.buf.Version() {
		_ = ev.Reply(ext.BufferSaveResult{Saved: false, Version: ext.Version(bs.buf.Version())})
		return
	}
	if bs.path == "" {
		_ = ev.ReplyError(invalidParams("buffer %d has no file name", bs.id))
		return
	}
	// 外で変わったファイルへは書き出さない。拡張機能の応答を待たせたまま利用者に問うと、問いの間に取っておくイベントが溜まるので、
	// 問わずに断り、利用者が決める（基本設計 6.7。refusedSave）。
	offscreen := bs.offscreen && bs.view.owner == nil
	err := writeConflict(bs)
	conflict := err
	if err == nil && offscreen && sameAsFile(bs) {
		// 画面に出さないバッファの中身がファイルと同じ（拡張機能が編集を元に戻した。LSP の名前の変更の取り消し）なら、
		// 書き出さずに閉じ、変えたファイルの一覧にも入れない。
		version := ext.Version(bs.buf.Version())
		e.closeBufferState(bs)
		_ = ev.Reply(ext.BufferSaveResult{Saved: true, Version: version})
		return
	}
	prev := e.message
	// 保存がディレクトリを作るか（FR-78）を、作る前に調べる（makeParentDir は path の親が無ければそれを作る）。
	var made string
	if _, serr := os.Stat(filepath.Dir(bs.path)); errors.Is(serr, fs.ErrNotExist) {
		made = filepath.Dir(bs.path)
	}
	var skipped []string
	if err == nil {
		var r saveResult
		r, err = e.saveBuffer(bs.view, bs.path, ev.Params.SkipHooks)
		skipped = r.skipped
	}
	asker := e.extClient[ev.Extension]
	if err != nil {
		text := func(e session, hint bool) ui.Message {
			t := err.Error()
			if conflict != nil {
				t = e.refusedSave(bs, conflict, hint)
			}
			if offscreen && slices.Contains(e.bufs, bs) {
				// 画面に出さないバッファは、変更を失わないように残す。利用者が見たことの無いバッファで :qa が E162 になるので、ここで知らせる。
				t += fmt.Sprintf("（タブの無いバッファ %d として残しました。:b %d で開けます）", bs.id, bs.id)
			}
			return ui.Message{Text: t, Level: ui.MessageError}
		}
		e.showBoth(asker, shownNotice{bs: bs}, func(e session) ui.Message { return text(e, false) })
		if conflict != nil && e.writesCurrent(bs) {
			// 上書きの案内は、操作中の client のメッセージの行だけに付ける。頼んだ client の行と、後から読む履歴には付けない。
			e.notice.msg, e.notice.plain = text(e.here(), true), e.message
			e.message = e.notice.msg
		}
	}
	version := ext.Version(bs.buf.Version())
	// 保存の前の処理（buffer/willSave）を待つ間に、利用者がタブにしたか閉じたかもしれないので、改めて確かめる。
	switch {
	case err != nil:
	case bs.offscreen && bs.view.owner == nil && slices.Contains(e.bufs, bs):
		// 書き込みの知らせは、変えたファイルの一覧（closeOffscreen）にまとめるので出さない。保存の前の処理の警告は残す。
		// ディレクトリを作った知らせ（FR-78）と、止まっている拡張機能の整形を省いた知らせ（FR-506）は、一覧に添え、履歴にも残す。
		if made != "" && e.message.Level == ui.MessageInfo || len(skipped) > 0 {
			e.noteMessage(withSkipped(e.message, skipped, 0))
		}
		if e.message.Level == ui.MessageInfo {
			e.message = prev
		}
		e.closeOffscreen(ev.Extension, bs, made, len(skipped) > 0)
	case e.otherAsker(asker) == nil:
		e.showSkipped(skipped, 0)
	default:
		m := withSkipped(e.message, skipped, 0)
		if e.message.Level != ui.MessageInfo {
			// 保存の前の処理の失敗などの警告は、両方の client に出す。
			e.showBoth(asker, shownNotice{bs: bs}, func(session) ui.Message { return m })
			if len(skipped) > 0 {
				e.skipNotice = skipNotice{msg: e.message, ids: skipped}
			}
			break
		}
		// 書き込んだ知らせは、頼んだ client だけに出す。操作中の client に bs の失敗が出ていれば、そこも書き込んだ知らせに替える。
		e.message = prev
		shown := func(e session) {
			if len(skipped) > 0 {
				e.skipNotice = skipNotice{msg: e.message, ids: skipped}
			}
		}
		if e.showsFailure(bs) {
			e.settleFailure(bs, func() ui.Message { return m })
			shown(e.here())
		}
		e.withView(asker, func(e session) {
			ok := e.showAsked(shownNotice{msg: m})
			if ok {
				shown(e)
			}
			if !ok || len(skipped) > 0 {
				e.noteMessage(m)
			}
		})
	}
	_ = ev.Reply(ext.BufferSaveResult{Saved: err == nil, Version: version})
}

// refusedSave は、外で変わったファイルのバッファ bs への拡張機能の保存を断った誤りの文を、読み込んでいる client に出す形で返す。
// conflict は writeConflict の誤りである。hint なら、! で上書きする案内を付け、そうでなければファイルの名前だけを書く。
func (e *Editor) refusedSave(bs *bufferState, conflict error, hint bool) string {
	switch {
	case errors.Is(conflict, errChangedOnDisk):
		text := fmt.Sprintf("警告: 読み込んだ後にファイル \"%s\" が変更されているので、拡張機能の保存を断りました", e.shortName(bs))
		if hint {
			text += " (:w! で上書きします)"
		}
		return text
	case hint:
		return conflict.Error()
	}
	return fmt.Sprintf("E13: ファイルが存在します: %s", e.shortName(bs))
}

// writesCurrent は、読み込んでいる client で :w! を打つと、バッファ bs を書くかを返す。bs がカーソルのあるタブのときである。
// フォーカスのあるポップアップが、別のファイルのバッファを出していれば、:w! はそれを書くので、偽を返す。
func (e *Editor) writesCurrent(bs *bufferState) bool {
	return e.cur.bufferOrNil() == bs || e.tab().bufferOrNil() == bs && e.cur.path == ""
}

// diagnosticList は、diagnostic/list の結果を作る。位置は編集に合わせてずらした、現在のバージョン番号の位置である。
func (e *Editor) diagnosticList(p ext.DiagnosticListParams) ext.DiagnosticListResult {
	res := ext.DiagnosticListResult{Entries: []ext.DiagnosticEntry{}}
	for _, bs := range e.bufs {
		if p.Buffer != nil && *p.Buffer != bs.id {
			continue
		}
		for _, id := range slices.Sorted(maps.Keys(bs.diagnostics)) {
			res.Entries = append(res.Entries, ext.DiagnosticEntry{
				Buffer: bs.id, Extension: id, Version: ext.Version(bs.buf.Version()), Diagnostics: bs.diagnostics[id],
			})
		}
	}
	return res
}

// activeChoice は、表示中の拡張機能の問い（choice/ask か input/ask）を返す。取り下げられた問い（Done が閉じた）は、
// 待たせている問いからも捨て、答えた問いと同じく choiceDone に数える。
// 表示中の問い（列の先頭）を取り下げたなら、そのことを知らせ、問いに向けて打ち続けるキーを捨て始める（noteWithdrawn）。
func (e *Editor) activeChoice() *extQuestion {
	n := len(e.extAsk.choices)
	var head *extQuestion
	e.extAsk.choices, head = dropWithdrawn(e.extAsk.choices, func(q *extQuestion) bool { return closed(q) })
	e.extAsk.choiceDone += n - len(e.extAsk.choices)
	if head != nil {
		e.noteWithdrawn(head)
	}
	if len(e.extAsk.choices) == 0 {
		return nil
	}
	return e.extAsk.choices[0]
}

// dropWithdrawn は、問いの列 qs から取り下げられた問い（gone が真）を除いた列と、除いた中に列の先頭があればその問いを返す。
// 問いの Done は、拡張機能の接続を読む goroutine が、イベントループの処理の途中でも閉じる。1 件の問いに gone を 2 回呼ぶと、
// その間に閉じた先頭の問いを、head に入れずに列から除く。知らせが出ず、続けて打ったキーがバッファを編集するので、1 回だけ呼ぶ（#1081）。
func dropWithdrawn(qs []*extQuestion, gone func(*extQuestion) bool) (rest []*extQuestion, head *extQuestion) {
	if len(qs) == 0 {
		return qs, nil
	}
	first := qs[0]
	rest = slices.DeleteFunc(qs, gone)
	if len(rest) == 0 || rest[0] != first {
		head = first
	}
	return rest, head
}

// endChoices は、一続きの問いを終え、何件目かの数と知らせを消す。問いを出していない間に、利用者のキーか貼り付けを
// 処理するときに呼ぶ（handleKey、handlePaste）。
//
// 待たせている問いが無くなった時点では終えない。opencode 1.19.4 は、並べて呼んだツールの権限の問いを、
// 前の問いの答えを受け取ってから次を送る（2026-11-16 に手元で確かめた）ので、次の問いが届くまでの間に待ちの列が空になる。
// 利用者が問いの他に何もしていなければ、届いた問いを同じ一続きの次の問いとして数え、前の問いへの答えを添える。
func (e *Editor) endChoices() {
	e.extAsk.choiceDone, e.extAsk.choiceNote, e.extAsk.choiceDropped = 0, "", 0
}

// choiceKey は、表示中の問いへのキーを処理する。選択肢の問いは 1〜9 で選び、<Esc> で取り消す。
// 1 行の入力の問いは inputKey が扱う。
// 答えを受け付けたことはメッセージの行に 1 行で出し、次の問いを出すときはその上の知らせの行にも出す（#151。answered）。
// 選択肢の問いの他のキーは、Vim 9.1 の confirm() の問いと同じく答えにせずに捨てるが、Vim と違って捨てた数を問いの上に出す
// （dropChoiceInput）。
func (e *Editor) choiceKey(k editcmd.Key) {
	q := e.extAsk.choices[0]
	if q.input != nil {
		e.inputKey(k)
		return
	}
	c := q.choice
	which := e.questionName()
	switch {
	case k == editcmd.Esc:
		_ = c.Reply(ext.ChoiceAskResult{Cancelled: true})
		e.answered(which + "を取り消しました")
	case k.Plain() && k.Rune >= '1' && k.Rune <= '9' && int(k.Rune-'1') < len(c.Params.Choices):
		ch := c.Params.Choices[k.Rune-'1']
		_ = c.Reply(ext.ChoiceAskResult{Selected: ch.ID})
		e.answered(fmt.Sprintf("%sに「%s」と答えました", which, strings.Join(strings.Fields(ch.Label), " ")))
		e.startAskGap(q.ext)
	default:
		e.dropChoiceInput()
	}
}

// questionName は、表示中の問いを答えの知らせで指す名前（"問い" か、一続きの問いなら "問い 2 "）を返す（#151）。
func (e *Editor) questionName() string {
	if e.extAsk.choiceDone > 0 || len(e.extAsk.choices) > 1 {
		return fmt.Sprintf("問い %d ", e.extAsk.choiceDone+1)
	}
	return "問い"
}

// answered は、表示中の問いに答えた（取り消した）後に、問いを列から外し、答えの知らせ ack をメッセージの行と、
// 次の問いの上の知らせの行に出す（#151）。
func (e *Editor) answered(ack string) {
	e.extAsk.choices = e.extAsk.choices[1:]
	e.extAsk.choiceDone++
	e.extAsk.choiceDropped = 0
	e.extAsk.choiceNote = ack
	e.message = infoMessage(ack)
}

// dropChoiceInput は、問いの答えにならないキーか貼り付けを捨てたことを数える。数は問いの上の知らせの行に出す（#151）。
// コマンドラインの入力（:delete<CR> など）を問いの間に打つと、何も起きずに捨てられたように見えるためである。
func (e *Editor) dropChoiceInput() {
	e.extAsk.choiceDropped++
}

// maxChoiceKeys は、choice/ask の選択肢を選べる番号のキーの数（1〜9）である。
const maxChoiceKeys = 9

// uiChoice は、表示中の問いを描画の入力にする。番号のキーで選べる最初の 9 つを選択肢として出し、残りは数だけを出す（#144）。
// 一続きの問いの 2 件目以降か、後に待たせている問いがあれば何件目かを出し、前の問いへの答え、待たせている問いの数、
// 捨てた入力の数を知らせの行に添える（#151）。
func (e *Editor) uiChoice() *ui.Choice {
	c := e.extAsk.choices[0].choice
	chs := c.Params.Choices
	n := min(len(chs), maxChoiceKeys)
	labels := make([]string, n)
	for i, ch := range chs[:n] {
		labels[i] = ch.Label
	}
	uc := &ui.Choice{Title: c.Params.Title, Labels: labels, Omitted: len(chs) - n}
	uc.Index = e.questionIndex()
	notes := e.questionNotes()
	if e.extAsk.choiceDropped > 0 {
		notes = append(notes, fmt.Sprintf("番号と <Esc> 以外の入力は捨てます（捨てた数: %d）", e.extAsk.choiceDropped))
	}
	uc.Note = strings.Join(notes, "\n")
	return uc
}

// questionIndex は、表示中の問いが一続きの問いの何件目か（1 から）を返す。一続きの問いの 2 件目以降でなく、
// 後に待たせている問いも無ければ 0（何件目かを出さない）である（#151）。
func (e *Editor) questionIndex() int {
	if e.extAsk.choiceDone > 0 || len(e.extAsk.choices) > 1 {
		return e.extAsk.choiceDone + 1
	}
	return 0
}

// questionNotes は、表示中の問いの上に出す知らせ（前の問いへの答えと、待たせている問いの数）の行を返す（#151）。
func (e *Editor) questionNotes() []string {
	var notes []string
	if e.extAsk.choiceNote != "" {
		notes = append(notes, e.extAsk.choiceNote)
	}
	if w := len(e.extAsk.choices) - 1; w > 0 {
		notes = append(notes, fmt.Sprintf("この後に %d 件の問いが待っています", w))
	}
	return notes
}
