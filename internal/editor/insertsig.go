package editor

import (
	"unicode"
	"unicode/utf8"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/internal/complete"
	"github.com/piplupflipper/vi-imitation/internal/exthost"
	"github.com/piplupflipper/vi-imitation/internal/option"
	"github.com/piplupflipper/vi-imitation/internal/ui"
)

// インサートモードで、カーソルのある関数の呼び出しのシグネチャを窓に出す（FR-428、FR-435。基本設計 6.3 の 2/2 の「シグネチャの表示」）。
//
// 問い合わせの先は、カーソルのあるバッファのファイルの種類で ext.OpSignatureHelp を名乗った提供者の signatureHelp/request である。
// 補完（insertcomplete.go）と同じく、キーの処理の後（insertSignatureAfterKey）に、カーソルの行の中身かカーソルが変わっていれば決める。
//
//   - 窓を出していないときは、利用者のキーで中身が変わり、カーソルの前が語の文字でも空白でもない文字（( や , など）なら、
//     その文字を添えて character で問い合わせる。言語サーバーへ送るかは拡張機能が triggerCharacters で決める（FR-433）
//   - インサートモードに入ったときも、カーソルの前が語の文字でも空白でもない文字なら character で問い合わせる（blink.cmp の
//     show_on_insert_on_trigger_character）
//   - 窓を出している間は、中身かカーソルが変わるたびに retrigger で問い合わせ直す。別の行へ移ったとき（<CR>、矢印）も閉じずに
//     問い直し、答えが空なら閉じる。カーソルの位置へ打ち足した文字があれば添える
//   - 窓を出す前の問い合わせの答えを待っている間に中身かカーソルが変わったら、窓を出している間と同じく retrigger で問い合わせ直す
//     （print(" と速く打っても、" の character で窓を出す機会を失わない）
//   - 答えが ok の偽で、送った後に中身が変わっていたら、同じ契機で問い合わせ直す（拡張機能の写しの版が違ったときの ok の偽と
//     見分けられないため）
//   - 問い合わせは答えを待たずにキーの処理を続け、次を送るときと窓を閉じるときに、答えを待っている前の問い合わせを取り消す（$/cancel）。
//     答えを待つ問い合わせは、いつも 1 つまでである。答えの JSON は、応答を受け取った goroutine で読む（exthost.SendOptions.Into）
//   - 最後に送った問い合わせの答えだけを使う。送った後に中身が変わっていても出す（シグネチャは位置の小さい違いで変わらず、捨てると
//     打ち続ける間に一度も出ないため）。カーソルの行が替わった後に届いた答えは捨てる
//   - 答えが空（ok が偽か label が空。関数の呼び出しの外へ出た、言語サーバーがシグネチャを持たない）、答えが誤り（拡張機能か
//     言語サーバーが落ちた）、答えが ext.SignatureHelpResult.Validate を通らないときは、窓を閉じる
//   - インサートモードを抜けたとき、別のバッファへ移ったとき、問い合わせを受けない場面（再生中、completion.signature か
//     completion.enabled が偽、提供者が無いなど。signatureActive）になったときは、窓を閉じ、答えを待っている問い合わせを取り消す
//
// 窓を出すキーは割り当てない（blink.cmp の preset の enter の <C-k> は、同梱の設定の例の割り当てと重なるため）。キーを読まないので、
// マクロとドットリピートの記録と、インサートモードのキーの割り当てに影響しない。再生中は問い合わせず、再生の前の窓は閉じる。
//
// 窓の状態は client ごとに持つ（viewFields.isig）。窓の置き場所は internal/ui が描くときに決める（ui.drawSignature）。

// editorInsertSig は、シグネチャの問い合わせの状態のうち、本体の全体で 1 つだけ持つものである（Editor.insertSig）。
// client ごとの状態（窓と、答えを待っている問い合わせ）は、insertSignature が持つ。
// 読み書きするのはイベントループの goroutine だけである。
type editorInsertSig struct {
	// seq は、シグネチャの問い合わせ（signatureHelp/request）に最後に振った番号で、エディタ全体で 1 つの数を増やす（insertsig.go）。
	// sent は、送れた問い合わせの数である（テストが、再生と設定で問い合わせないことを確かめるのに読む）。
	seq, sent uint64
}

// insertSignature は、1 つの client のシグネチャの窓の状態である（viewFields.isig）。
type insertSignature struct {
	// bs は、窓が見ているバッファである。line と lineVersion は、見ているカーソルの行と、それを覚えたときの版である。
	// ほかの編集で行がずれても、同じ行を追う（shiftLine）。
	bs          *bufView
	line        int
	lineVersion uint64
	// text と at は、最後に見たカーソルの行の中身とカーソル（バイトの位置）である。
	text string
	at   int
	// pending は、答えを待っている問い合わせの番号（0 なら無い）で、cancel はそれを取り消す関数である。
	pending uint64
	cancel  func()
	// shown は、窓に出しているシグネチャである。nil なら出していない。
	shown *ext.SignatureHelpResult
}

// insertSigTag は、signatureHelp/request の exthost.SendOptions.Tag である。
type insertSigTag struct {
	c       *clientView
	s       *insertSignature
	seq     uint64
	line    int
	version uint64
	trig    ext.SignatureHelpTrigger
}

// close は、窓を閉じ、答えを待っている問い合わせを取り消す。
func (s *insertSignature) close() {
	s.dropPending()
	s.shown = nil
}

// dropPending は、答えを待っている問い合わせを取り消す。
func (s *insertSignature) dropPending() {
	if s.cancel != nil {
		s.cancel()
	}
	s.pending, s.cancel = 0, nil
}

// signatureProvider は、bs のファイルの種類で ext.OpSignatureHelp を名乗った提供者を返す。
func (e *Editor) signatureProvider(bs *bufferState) (string, bool) {
	return e.host.Provider(ext.OpSignatureHelp, bs.fileType())
}

// signatureActive は、対象の client のカーソルのあるバッファ bs で、シグネチャを問い合わせて出すかを返す（FR-428、FR-435）。
// 補完の問い合わせを受ける場面（insertQueryTarget。インサートモードで、再生中でなく、completion.enabled が真、など）で、
// completion.signature が真で、シグネチャの提供者があるときである。
func (e session) signatureActive(bs *bufView) bool {
	if !e.insertQueryTarget(bs) || !e.options.Get(option.CompletionSignature).Bool() {
		return false
	}
	_, ok := e.signatureProvider(bs.bufferState)
	return ok
}

// insertSignatureAfterKey は、対象の client のキーの処理の後に、カーソルの行の中身かカーソルが変わっていれば、シグネチャを
// 問い合わせるか閉じる（FR-428。パッケージの上の節）。問い合わせを受けない場面なら、窓を閉じて状態を捨てる。
// インサートモードに入ったキーの後は、カーソルの前が語の文字でも空白でもない文字なら character で問い合わせる。別のバッファへ移った
// キーの後は、そのときの中身を最後に見た中身として覚えるだけで問い合わせない。
//
// req: FR-428, FR-435
func (e session) insertSignatureAfterKey() {
	bs := e.keyView()
	s := e.isig
	if !e.signatureActive(bs) {
		if s != nil {
			s.close()
			e.isig = nil
		}
		return
	}
	cur := bs.state.Cursor()
	text := bs.buf.Line(cur.Line)
	version := bs.buf.Version()
	var r rune
	if cur.Byte > 0 {
		r, _ = utf8.DecodeLastRuneInString(text[:cur.Byte])
	}
	trigger := cur.Byte > 0 && !ext.IsCompletionWordRune(r) && !unicode.IsSpace(r)
	if s == nil || s.bs != bs {
		entered := s == nil
		if s != nil {
			s.close()
		}
		s = &insertSignature{bs: bs, line: cur.Line, lineVersion: version, text: text, at: cur.Byte}
		e.isig = s
		if entered && trigger {
			// インサートモードに入ったとき、カーソルの前が語の文字でも空白でもない文字（f( の後の <Esc>a、ci(、foo(a, の行の A）なら、
			// その文字で問い合わせる。言語サーバーへ送るかは拡張機能が triggerCharacters で決める（blink.cmp の既定の
			// signature.trigger.show_on_insert_on_trigger_character。#689 のレビューの裁定要 2 へのオーケストレータの決め）。
			e.requestSignature(s, bs, ext.SignatureHelpTrigger{Kind: ext.SignatureHelpTriggerCharacter, Character: string(r)})
		}
		return
	}
	moved := false
	if l, ok := shiftLine(bs.bufferState, s.line, s.lineVersion); !ok || l != cur.Line {
		// 別の行へ移った（<CR> で改行した、矢印で移った）。窓を出しているか答えを待っていれば、閉じずに下で retrigger で問い直す
		// （引数を 1 行に 1 つずつ書く呼び出し。blink.cmp も CursorMovedI で問い直し、答えが空なら閉じる。#689 のレビューの裁定要 1 への
		// オーケストレータの決め）。
		moved = true
	}
	s.line, s.lineVersion = cur.Line, version
	if !moved && text == s.text && cur.Byte == s.at {
		return
	}
	changed := !moved && text != s.text
	typed := changed && complete.TypedAfter(s.text, s.at, text, cur.Byte)
	s.text, s.at = text, cur.Byte
	if s.shown != nil || s.pending != 0 {
		// 窓を出している間か、窓を出す前の問い合わせ（( などの後）の答えを待っている間に変わった。retrigger で問い合わせ直す。
		// 答えを待っている間に打った文字で character を送り直すと、言語サーバーの triggerCharacters に無い文字（引用符など）の
		// 問い合わせになり、拡張機能が言語サーバーへ送らずに無いと答えるので、print(" と速く打つと窓が出ない。
		// 待っている問い合わせの契機の文字で送り直すと、fmt.Printf( と速く打ったときに . の契機のまま ( を打った位置を問い合わせ、
		// 拡張機能が . を言語サーバーの triggerCharacters に無いとして無いと答える。
		trig := ext.SignatureHelpTrigger{Kind: ext.SignatureHelpRetrigger}
		if typed {
			trig.Character = string(r)
		}
		e.requestSignature(s, bs, trig)
		return
	}
	if changed && trigger {
		e.requestSignature(s, bs, ext.SignatureHelpTrigger{Kind: ext.SignatureHelpTriggerCharacter, Character: string(r)})
	}
}

// requestSignature は、bs のカーソルの位置のシグネチャを、契機 trig で提供者へ問い合わせる（FR-428）。答えを待っている前の問い合わせは
// 取り消す。問い合わせの番号は、エディタ全体で 1 つの数を増やしたものにする（補完の completion/request と同じく、同じ拡張機能へ送る
// 問い合わせの間で重ならない）。送れなければ（拡張機能が落ちた）窓を閉じる。
//
// req: FR-428
func (e session) requestSignature(s *insertSignature, bs *bufView, trig ext.SignatureHelpTrigger) {
	s.dropPending()
	extID, ok := e.signatureProvider(bs.bufferState)
	if !ok {
		s.close()
		return
	}
	cur := bs.state.Cursor()
	version := bs.buf.Version()
	e.insertSig.seq++
	seq := e.insertSig.seq
	p := ext.SignatureHelpParams{Buffer: bs.id, Version: ext.Version(version), Position: toExtPos(cur), Seq: seq, Trigger: trig}
	tag := insertSigTag{c: e.view, s: s, seq: seq, line: cur.Line, version: version, trig: trig}
	q, err := e.host.Send(extID, ext.MethodSignatureHelpRequest, p, exthost.SendOptions{Tag: tag, Into: &ext.SignatureHelpResult{}})
	if err != nil {
		e.log.Warn("signatureHelp/request を送れない", "extension", extID, "err", err)
		s.close()
		return
	}
	s.pending, s.cancel = seq, q.Cancel
	e.insertSig.sent++
}

// insertSignatureAnswered は、signatureHelp/request の答え r を、問い合わせた client の窓（t.s）に当てる（FR-428）。
// その client の窓がもう別のものか、最後に送った問い合わせの答えでなければ捨てる（取り消した問い合わせの答えが後から届いても出さない）。
// カーソルの行が替わった後に届いた答えも捨てる。答えが空、誤り、検査を通らない答えなら窓を閉じる。
//
// req: FR-428
func (e session) insertSignatureAnswered(t insertSigTag, r *exthost.QueryResult) {
	s := e.isig
	if s != t.s || s.pending != t.seq {
		return
	}
	s.pending, s.cancel = 0, nil
	bs := s.bs
	if !e.signatureActive(bs) {
		s.close()
		return
	}
	cur := bs.state.Cursor()
	if l, ok := shiftLine(bs.bufferState, t.line, t.version); !ok || l != cur.Line {
		return
	}
	res, _ := r.Value().(*ext.SignatureHelpResult)
	switch {
	case r.Err == nil && res != nil && !res.OK && bs.buf.Version() != t.version:
		// 拡張機能の写しが問い合わせの版と違った（ext/server の口が ok を偽で答える）かもしれない。起動中の拡張機能へは
		// 稼働してから送る（exthost.Host.Send）ので、起動を待つ間か稼働した直後に打った文字が、問い合わせより先に届きうる。言語サーバーがシグネチャを持たないときの ok の偽と
		// 見分けられないので、送った後に中身が変わっていれば、今の中身で同じ契機のまま問い合わせ直す。窓は閉じない。
		e.requestSignature(s, bs, t.trig)
	case r.Err != nil:
		if !isCancelled(r.Err) {
			e.log.Warn("signatureHelp/request が失敗した", "extension", r.Extension, "err", r.Err)
		}
		s.shown = nil
	case res == nil || !res.OK || res.Label == "":
		s.shown = nil
	default:
		if err := res.Validate(); err != nil {
			e.log.Warn("signatureHelp/request の答えを捨てた", "extension", r.Extension, "err", err)
			s.shown = nil
			return
		}
		v := *res
		s.shown = &v
	}
}

// uiSignature は、対象の client のシグネチャの窓の描画の入力を作る。出さなければ nil である。
func (e session) uiSignature() *ui.Signature {
	s := e.isig
	bs := e.keyView()
	if s == nil || s.shown == nil || s.bs != bs || !e.signatureActive(bs) {
		return nil
	}
	if l, ok := shiftLine(bs.bufferState, s.line, s.lineVersion); !ok || l != bs.state.Cursor().Line {
		return nil
	}
	res := s.shown
	sig := &ui.Signature{Label: res.Label, Count: res.Count, Index: res.Index}
	if a := res.Active; a != nil {
		sig.Active, sig.ActiveStart, sig.ActiveEnd = true, a.Start, a.End
	}
	return sig
}
