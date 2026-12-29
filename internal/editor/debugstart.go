package editor

import (
	"errors"
	"fmt"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/internal/exthost"
	"github.com/piplupflipper/vi-imitation/internal/rpc"
)

// 拡張機能が構成を渡してデバッグを始めるリクエスト（ext の debugstart.go。基本設計 5.3 の「構成を渡すデバッグの開始のリクエスト」。FR-532）。
//
// 本体はデバッグの状態を持たず（基本設計 6.4）、確かめたリクエストを debug.continue の提供者へ debug/run で中継する。
// 中継は breakpoint/edit（breakpoint.go）と同じく Host.Send で送り、提供者の応答をイベントループで待たない。

// debugRunTag は、debug/run の問い合わせの Tag（exthost.SendOptions.Tag）である。
type debugRunTag struct {
	req *exthost.DebugStartRequest
	// ext は、送った提供者の ID である。
	ext string
	// client は、提供者が後から届けるものを出す client（呼んだ拡張機能へ最後に問い合わせた client）である。
	// prev は、送る前の提供者の届け先（Editor.extClient）で、無ければ nil である。始められなかったときに戻す。
	client, prev *clientView
	// pane は、提供者の問い（input/ask など）を出すペイン（呼んだ拡張機能の Editor.extPane）で、prevPane は、送る前の提供者のものである。
	// ペインが無ければ nil である。client と prev と同じく、始められなかったときに戻す。
	pane, prevPane *floatState
}

// debugStartRequest は、拡張機能の debug/start を処理する（ext.MethodDebugStart の doc）。
//
// 構成の形が違うか（ext.DebugStartParams.Check）、ファイルの種類で debug.continue の提供者が無ければ、
// 提供者へ送らずに OK を false にした結果と理由で答える。
//
// 提供者が後から届ける editor/open（止まった位置）、pane/open（デバッグのペイン）、message/show は、呼んだ拡張機能へ最後に
// 問い合わせた client（extView。部品の項目を選んだなら、部品を開いた client）に出す。
// provider/invoke を送るとき（query）と同じく、提供者の届け先（extClient）を替えて実現する。替えないと、利用者が別の client で
// 最後にデバッグの操作を呼んでいたときに、そちらの client のタブに開く。
//
// req: FR-532
func (e *Editor) debugStartRequest(ev *exthost.DebugStartRequest) {
	fail := func(reason string) { _ = ev.Reply(ext.DebugStartResult{OK: false, Reason: reason}) }
	if err := ev.Params.Check(); err != nil {
		fail(err.Error())
		return
	}
	id, ok := e.host.Provider(ext.OpDebugContinue, ev.Params.FileType)
	if !ok {
		fail(errNoProvider(ext.OpDebugContinue, ev.Params.FileType).Error())
		return
	}
	t := debugRunTag{
		req: ev, ext: id, client: e.extView(ev.Extension), prev: e.extClient[id],
		pane: e.extPane[ev.Extension], prevPane: e.extPane[id],
	}
	var res ext.DebugStartResult
	if _, err := e.host.Send(id, ext.MethodDebugRun, ev.Params, exthost.SendOptions{Tag: t, Into: &res}); err != nil {
		fail(fmt.Sprintf("拡張機能 %s へ送れない: %v", id, err))
		return
	}
	if t.client != nil {
		e.extClient[id] = t.client
		delete(e.extFromPane, id)
		e.notePane(id, t.pane)
	}
}

// debugRunAnswered は、debug/run の応答（か失敗）を受け、debug/start に答える。
// 始められなければ、提供者の届け先（extClient と extPane）を、その間に替わっていない限り元に戻す。別の client で動いている
// デバッグの止まった位置と問いが、断られた client とペインに出ないようにするためである。
// フォーカスを戻す印（extFromPane）は戻さない。利用者がキーを打つと下りる印で、一覧で選んだキーが既に下ろしているためである。
// 呼んだ拡張機能が取り消していれば、答えても届かない（害は無い）。
//
// req: FR-532
func (e *Editor) debugRunAnswered(t debugRunTag, qr *exthost.QueryResult) {
	res := ext.DebugStartResult{}
	var re *rpc.Error
	switch {
	case errors.As(qr.Err, &re) && re.Code == rpc.CodeMethodNotFound:
		// 0.56.0 までの ext/server で作った提供者。
		res.Reason = fmt.Sprintf("拡張機能 %s は構成を渡すデバッグの開始に対応していない", t.ext)
	case qr.Err != nil:
		res.Reason = fmt.Sprintf("拡張機能 %s: %v", t.ext, qr.Err)
	default:
		if r, ok := qr.Value().(*ext.DebugStartResult); ok {
			res.OK, res.Reason = r.OK, r.Reason
		}
		if !res.OK {
			if res.Reason == "" {
				res.Reason = "失敗した"
			}
			res.Reason = fmt.Sprintf("拡張機能 %s: %s", t.ext, res.Reason)
		}
	}
	if !res.OK && t.client != nil && e.extClient[t.ext] == t.client {
		if t.prev != nil && !t.prev.detached {
			e.extClient[t.ext] = t.prev
		} else {
			delete(e.extClient, t.ext)
		}
		if e.extPane[t.ext] == t.pane {
			e.notePane(t.ext, t.prevPane)
		}
	}
	_ = t.req.Reply(res)
}
