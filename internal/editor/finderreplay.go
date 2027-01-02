package editor

import (
	"errors"
	"fmt"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/internal/command"
	"github.com/piplupflipper/vi-imitation/internal/editcmd"
	"github.com/piplupflipper/vi-imitation/internal/exthost"
	"github.com/piplupflipper/vi-imitation/internal/input"
	"github.com/piplupflipper/vi-imitation/internal/rpc"
)

// この節は、マクロとドットリピートの再生の中で、ファインダー、一覧、木の項目を <CR> か action が select の popupKeys のキーで選んだときの
// 待ちを持つ（FR-19、FR-105、FR-106。#676、#697）。一覧と木の項目は、打った入力で絞り込まないので、選んだ時点ですぐに
// view/selectSync を送る（selectFloat）。今の入力に答えた一覧を待つのは、ファインダーだけである。
//
// 再生は画面を描かずにキーを続けて解釈するので、待たないと、<CR> の後のキーが次のどちらかを追い越す。
//
//   - 今の入力に答えた一覧（view/update）。届く前の <CR> は、届いてから選ぶ（finderKey の pendingSelect）。その間に続くキーは
//     ファインダーの入力の行に入り、入力が変わって一覧が答えなくなるので、選ばれずにファインダーが開いたまま残った
//   - 選んだ項目への拡張機能の処理（editor/open など）。view/select は知らせなので、終わったことを本体は知らない。
//     続くキー（j）は、移る前の位置で働いた
//
// そこで、再生中の <CR> は再生を止め（command.ErrQueryPending）、Sync の popupKeys のキー（keysync.go）と同じ replayWait で待つ。
// 一覧が答えていれば、すぐに view/select の代わりに view/selectSync を送る。答えていなければ、答えた一覧が届いた時点
// （finderUpdate）で送る。拡張機能が候補を足し終えた（view/update の Loading が偽の）一覧なら、空でも空の項目で送り、
// 閉じるかどうかは記録のときと同じく拡張機能に任せる。
// 応答が届いたら、keyReplayAnswered が再生の残りをその時点のカーソルのあるバッファ（ふつうは、拡張機能が選んだ項目の処理の中で
// ファインダーを閉じた後の元のタブ）で続ける。待つ間にほかの拡張機能などが画面を替えていれば、止めて知らせる（replayStays。#1150）。
// 分割したペインの一覧と木では、選んだ項目への editor/open が端末多重化ソフトのフォーカスを元の client へ戻したら（replayWait.leftPane）
// 元のタブで続け、戻さなければ（ファイルを開けなかった、開くものでなかった）ペインで続ける。記録のときに続くキーを受けた先と同じである。
// 待つ前の入れ子の深さは、再生の残り（command.ReplaySegment.Depth）が持つので、続きもその深さで再生する。

//
// view/selectSync を知らない古い拡張機能（selectSyncSince より前）へは送らず、再生中でも view/select を送って待たずに続ける。
// 送って MethodNotFound を受けてから view/select を送り直すと、選んだ後に部品を閉じた知らせ（view/closed）が先に届き、
// 拡張機能は閉じた部品への選択を処理しない（PR #1100 のレビューの必須 1）。

// selectSyncSince は、view/selectSync（ext.MethodViewSelectSync）を足した拡張機能 API のバージョンである。
const selectSyncSince = "0.44.0"

// selectsSync は、拡張機能 id が view/selectSync に答えられるかを、拡張機能が前提にした API のバージョンで返す。
func (e *Editor) selectsSync(id string) bool {
	return !ext.VersionLess(e.host.APIVersion(id), selectSyncSince)
}

// startSelectReplay は、再生中にファインダーか一覧か木 f で項目を選んだときに、選んだ項目への拡張機能の処理を待つ replayWait を置き、
// command.ErrQueryPending を返す。view/selectSync はまだ送らない（sendSelectReplay が送る）。
// 送るまでの期限は再生の期限（Config.ReplayTimeout）で、超えたら再生を止めて知らせる。
//
// req: FR-19, FR-106
func (e session) startSelectReplay(f *floatState) error {
	c, ed := e.view, e.Editor // タイマーには、session でなく *Editor と client を持たせる（session の説明）
	e.tagSeq++
	w := &replayWait{
		tag: queryTag(e.tagSeq), bs: e.keyView(), ref: editcmd.Ref{Extension: f.ext, ID: ext.MethodViewSelectSync},
		key: true, float: f, selecting: true,
	}
	e.startReplayWait(w)
	timeout := e.replayTimeout()
	w.stopTimer = e.afterFunc(timeout, func() {
		ed.later(func() {
			if c.replay != w || w.q != nil {
				return
			}
			// 待つ間に打ったキーは、止めた後に開いたままのファインダーの入力の行へ入らないように捨てる（<C-c> で止めたときに、
			// <C-c> より前の先打ちを捨てるのと同じ）。
			ed.keys.drop(c)
			ed.finishSelectWait(c, w, fmt.Errorf("再生の途中で拡張機能 %s のファインダーの一覧を %s 待ったので、再生を止めました", f.ext, timeout))
		})
	})
	return command.ErrQueryPending
}

// selectWaitOf は、対象の client が、ファインダー f の <CR> の待ちで、まだ view/selectSync を送っていなければ、その待ちを返す。
func (e session) selectWaitOf(f *floatState) *replayWait {
	if c := e.view; c != nil {
		if w := c.replay; w != nil && w.selecting && w.float == f && w.params == nil {
			return w
		}
	}
	return nil
}

// sendSelectReplay は、待ち w の view/selectSync（params p）を送り、部品 f を閉じる（closeSelected。selectFloat の再生中の形）。
// 送れなければ再生を止める。選んだキーの処理の中（State がまだ止まっていない）なら、誤りを f.keyErr で State へ返す。
// 閉じた知らせ（view/closed）は view/selectSync の後に届く（exthost.Host.Send が送信の順を保つ）ので、拡張機能は選んだ項目を先に受ける。
// 拡張機能が view/selectSync を知らなければ（selectsSync）、view/select を送り、応答を待たずに再生を続ける。
//
// req: FR-19, FR-105, FR-106
func (e session) sendSelectReplay(w *replayWait, f *floatState, p ext.ViewSelectParams) {
	c := e.view
	if !e.selectsSync(f.ext) {
		if w.stopTimer != nil {
			w.stopTimer()
			w.stopTimer = nil
		}
		// 閉じる前に params を入れる。入れないと、選ぶ前に閉じたものとして止まる（selectClosed）。
		w.params, w.notified = &p, true
		e.notifyView(f, ext.MethodViewSelect, p)
		e.closeSelected(f)
		w.bs = f.base
		if !w.held {
			// 選んだキーの処理の中なので、待ちを置かずに次のキーへ進む。
			c.replay, f.keyErr = nil, nil
			return
		}
		e.replayAnswered(c, &exthost.QueryResult{Tag: w.tag})
		return
	}
	// 項目を選んだことに数える（notifyView と同じ）。続く editor/open のフォーカスの扱いに使う。
	e.noteViewClient(f, viewActSelect)
	q, err := e.host.Send(f.ext, ext.MethodViewSelectSync, p, exthost.SendOptions{Tag: w.tag, Timeout: max(e.cfg.ReplayTimeout, 0)})
	if w.stopTimer != nil {
		w.stopTimer()
		w.stopTimer = nil
	}
	w.params = &p
	if err == nil {
		w.q = q
	}
	e.closeSelected(f)
	// 続きは、応答が届いた時点のカーソルのあるバッファで再生する（keyReplayAnswered）。ファインダーは、ふつう拡張機能が選んだ項目の
	// 処理の中で閉じる（view/close）ので、replayAnswered がバッファが残っているかを見る先は、閉じても残るポップアップの下のバッファにする。
	w.bs = f.base
	if err == nil {
		return
	}
	if !w.held {
		c.replay = nil
		f.keyErr = errExtension(w.ref, err)
		return
	}
	e.finishSelectWait(c, w, errExtension(w.ref, err))
}

// finishSelectWait は、view/selectSync を送る前の待ち w を、誤り err で終える（期限、<C-c>、ファインダーが閉じた、送れなかった）。
// 再生はその位置で止まり、keyReplayAnswered が err を知らせる（<C-c> なら中断として）。w が c の待ちでなくなっていれば何もしない。
//
// 期限と <C-c> では、c を読み込まずに呼ぶ。c は、続きの処理（replayAnswered）が、画面の状態を読む前に読み込む。
func (e *Editor) finishSelectWait(c *clientView, w *replayWait, err error) {
	if c.replay != w || w.q != nil {
		return
	}
	w.drop()
	if f := w.float; f != nil {
		// 止めた後に一覧が届いても選ばない。
		f.pendingSelect = false
	}
	e.replayAnswered(c, &exthost.QueryResult{Tag: w.tag, Err: err})
}

// selectClosed は、ファインダー f が閉じたときに呼び、f の <CR> が答えた一覧を待っていた（view/selectSync を送る前の）なら、
// 再生を止めて知らせる（拡張機能が view/close で閉じた、拡張機能が終わった、など）。
func (e session) selectClosed(f *floatState) {
	w := e.selectWaitOf(f)
	if w == nil {
		return
	}
	// 閉じたので、続き（ここでは止めること）はカーソルのあるバッファで行う。
	w.bs = e.keyView()
	e.finishSelectWait(e.view, w, fmt.Errorf("拡張機能 %s のファインダーが、選ぶ前に閉じたので、再生を止めました", f.ext))
}

// selectedReplayRest は、待ち w の間に届いた editor/execute（キーとコマンドのファインダーで選んだもの。w.exec）を、
// 再生の残り w.rest の先頭に差し込んだ残りを返す（keyReplayAnswered が ContinueReplay に渡す）。
// 選んだものを再生の外で実行せず、再生の中で打ったキーとして、残りと同じ経路で解釈させる。このため、選んだものの中の
// 拡張機能のコマンド（別のファインダーを開く）は再生中の問い合わせとして待ち、選んだキーの中のマクロ（@b）は待つ前の入れ子の深さから
// 数えて上限で止まり、誤り（E492）は再生を止める（PR #694 の再レビューの必須 1、必須 2、推奨 1）。
//
//   - キー: キーの一覧の行のキーを、利用者のキーマップで展開した列（打ったときに State へ渡る列。selectKeyRow と同じ）
//   - コマンド: :Command<CR>（editorExecute と同じく、キーマップを通さない）
//   - ヘルプ: キーの列に当たらないので、ここで開き、残りはそのまま返す（続きは開いたヘルプで再生する。記録のときと同じ）
//
// 差し込む区切りの深さは、残りの最初の区切りの深さ（<CR> を再生していた深さ）である。
// ノーマルモードのキーでない行など、記録のときも実行しなかった行は、記録のときと同じく知らせて残りを続ける。
// キーの一覧に無い行は、再生を止める誤りを返す。
//
// req: FR-19, FR-107
func (e session) selectedReplayRest(w *replayWait) ([]command.ReplaySegment, error) {
	p := *w.exec
	var keys []editcmd.Key
	switch {
	case p.Help != "":
		var back []helpVisit
		if w.float != nil {
			back = w.float.helpBack
		}
		if err := e.openListedHelp(p.Help, back); err != nil {
			return nil, err
		}
		return w.rest, nil
	case p.Keys != "":
		r, err := e.keyRowOf(p.Keys)
		if err != nil {
			return nil, err
		}
		switch {
		case len(r.Keys) == 0:
			e.message = infoMessage(fmt.Sprintf("%s は操作の表に無いキー（回数、レジスター、マクロなど）なので、一覧からは実行できません", r.Label))
			return w.rest, nil
		case r.CommandLine || r.Modes&input.MapNormal == 0:
			e.message = infoMessage(fmt.Sprintf("%s はノーマルモードのキーではないので、一覧からは実行できません", r.Label))
			return w.rest, nil
		}
		// 選んだキーは、キーマップの展開を始めたモード（ノーマルモード）で、行のキーを続けて展開する。
		mode := e.mapMode()
		e.remap.reset()
		for _, k := range r.Keys {
			keys = append(keys, e.remap.feed(mode, k)...)
		}
		keys = append(keys, e.remap.flush()...)
	default:
		keys = append(keys, editcmd.Rune(':'))
		for _, r := range p.Command {
			keys = append(keys, editcmd.Rune(r))
		}
		keys = append(keys, editcmd.Special(editcmd.CodeEnter))
	}
	head := command.ReplaySegment{Keys: keys, Count: 1, Depth: replayDepth(w.rest)}
	return append([]command.ReplaySegment{head}, w.rest...), nil
}

// replayDepth は、再生の残り segs の最初のキーの区切りの深さを返す（区切りが無ければ 1）。command の segmentsDepth と同じ。
func replayDepth(segs []command.ReplaySegment) int {
	for _, s := range segs {
		if s.Dot == nil {
			return max(s.Depth, 1)
		}
	}
	return 1
}

// selectAnswerErr は、view/selectSync の待ち w への結果の誤り rerr を、利用者に知らせる誤りにする（keyReplayAnswered）。
// 送る前に止めた（finishSelectWait）誤りは、そのまま知らせる。selectSyncSince 以降の API を名乗る拡張機能が MethodNotFound で
// 答えたら、view/select を送り直して nil を返す（待たずに続ける）。選んだときに部品を閉じていれば、拡張機能は閉じた知らせを先に
// 受けていて、送り直した選択を処理しないので、送り直さずに誤りを返して再生を止める。
func (e *Editor) selectAnswerErr(w *replayWait, rerr error) error {
	var re *rpc.Error
	switch {
	case w.params == nil:
		return rerr
	case errors.As(rerr, &re) && re.Code == rpc.CodeMethodNotFound && (!w.float.closeOnSelect || w.float.pane):
		e.sendViewNotify(w.float, ext.MethodViewSelect, *w.params)
		return nil
	}
	return errExtension(w.ref, rerr)
}

// selectWaitFor は、対象の client の待ちが、拡張機能 extID への view/selectSync の応答の待ちかを返す。
// その拡張機能が、選んだ項目への処理として送る editor/execute は、待っている間でも受け付ける（editorExecuteRequest）。
func (e session) selectWaitFor(extID string) bool {
	c := e.view
	return c != nil && c.replay != nil && c.replay.selecting && c.replay.params != nil && c.replay.ref.Extension == extID
}
