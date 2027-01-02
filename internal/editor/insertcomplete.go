package editor

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/internal/buffer"
	"github.com/piplupflipper/vi-imitation/internal/command"
	"github.com/piplupflipper/vi-imitation/internal/complete"
	"github.com/piplupflipper/vi-imitation/internal/editcmd"
	"github.com/piplupflipper/vi-imitation/internal/exthost"
	"github.com/piplupflipper/vi-imitation/internal/option"
	"github.com/piplupflipper/vi-imitation/internal/rpc"
	"github.com/piplupflipper/vi-imitation/internal/snippet"
	"github.com/piplupflipper/vi-imitation/internal/ui"
)

// インサートモードの補完（FR-420〜FR-426、FR-429、FR-436。基本設計 6.3 の 2/2 の「インサートモードの補完」）。
//
// 補完の状態と規則（問い合わせるか閉じるか、答えの当て方と捨て方、絞り込み、選んだ候補を保つこと、キーの振り分け、候補を入れる
// キーの列）は internal/complete にあり、ここは入力の先（バッファのカーソルの行）と問い合わせの先（カーソルのあるバッファの
// ファイルの種類で ext.OpCompletion を名乗った提供者の completion/request）を当てる。書き足すテキストと入力の行の組の補完
// （consolecomplete.go。FR-297）と同じ規則を使い、違う点（基本設計 6.3 の「補完の処理の分担」）は insertCompleteOptions と、
// このファイルの部品で分ける。
//
// 補完の状態は client ごとに持つ（viewFields.icomp。コマンドラインの補完の wild と同じ）。
//
//   - 問い合わせ: キーの処理の後（insertCompleteAfterKey）に、カーソルの行の中身かカーソルが変わっていれば complete.State.AfterKey で
//     決め、問い合わせを exthost.Host.Send で送って待たない。答えの JSON は、応答を受け取った goroutine で読む（exthost.SendOptions.Into）
//   - キー: バッファの KeyHook（popupStateKey）の先頭で読む（insertCompleteKey）。一覧を出していないときは、<C-@> と、選んだ後にほかの編集で
//     一覧が消えたときの確定のキー（changedBeforeAccept）のほかは扱わない
//   - 確定: 候補の置き換える範囲と追加の編集を、候補を求めた版から今までの編集でずらして確かめてから入れる（acceptInsertCompletion）
//   - 解決: 選んだ時点で completion/resolve を送り（resolveSelected）、答えの届く前に確定したら 100 ms まで待つ（resolveWait）
//
// マクロとドットリピートには、補完のキーを記録せず、候補を入れたキーを入れた文字列のキーの列として記録する
// （command.State.SubstituteKey）。再生では問い合わせず、一覧を出さず、記録した文字列を入れる。

// insertCompleteOptions は、バッファのインサートモードの補完の規則である（基本設計 6.3 の「補完の処理の分担」のバッファの列）。
// 答えを待つ間の <C-e> は元のキーとして働かせ、一覧を出している間の <C-@> は説明のキー、答えを当てたときは打った語で絞り込み、
// 照合は ext.MatchCompletion（絞り込みの文字列）、同じ候補の判定は名前、補足、入れる文字列である。
var insertCompleteOptions = complete.Options{
	DocKey:         true,
	FilterOnAnswer: true,
	Match: func(it *complete.Item, typed string) (ok, prefix bool) {
		return ext.MatchCompletion(typed, it.FilterText())
	},
	Same: func(a, b *complete.Item) bool {
		return a.Label == b.Label && a.LabelDetail == b.LabelDetail && a.Description == b.Description && a.InsertText() == b.InsertText()
	},
}

// resolveTimeout は、解決のできる候補を解決の答えが届く前に確定したときに、答えを待つ上限である（仮。FR-425。blink.cmp の
// completion.accept.resolve_timeout_ms の既定と同じ）。
const resolveTimeout = 100 * time.Millisecond

// editorInsertComplete は、インサートモードの補完の状態のうち、本体の全体で 1 つだけ持つものである（Editor.insertComplete）。
// client ごとの状態（一覧、覚えた解決、説明の窓）は、insertCompletion が持つ。
// 読み書きするのはイベントループの goroutine だけである。スニペットのファイルを読む goroutine は、表を使い始める関数を inspect で送り、
// イベントループに実行させる（loadSnippets）。
type editorInsertComplete struct {
	// seq は、インサートモードの補完の問い合わせ（completion/request）に最後に振った番号である。エディタ全体で 1 つの数を増やし、
	// 同じ拡張機能へ送る問い合わせの間で重ならないようにする（insertcomplete.go。#679）。sent は、送れた問い合わせの数である
	// （テストが、再生で問い合わせないことを確かめるのに読む）。
	seq, sent uint64
	// snippets は、ファイルの種類ごとの、補完の候補に出すスニペットの表である（snippet.go。FR-492）。読み終わるまでは nil である。
	snippets map[string]*snippetTable
	// resolveSent は、送れた候補の解決（completion/resolve）の数である（テストが、選ぶ候補を替え続けたときに読む）。
	// docSeq は、補完の候補の説明の窓の本文に最後に振った番号である（insertdoc.go の setInsertDoc。ui.CompletionDoc.ID）。
	resolveSent, docSeq uint64
}

// insertCompletion は、1 つの client のインサートモードの補完の状態である（viewFields.icomp）。
type insertCompletion struct {
	comp complete.State
	// bs は、補完を受けているバッファである。line と lineVersion は、comp が見ているカーソルの行と、それを覚えたときの版である。
	// ほかの編集で行がずれても、同じ行を追う（trackLine）。
	bs          *bufView
	line        int
	lineVersion uint64
	// ans は、comp に当てている答えである（Apply した答え。Item.Index は ans.items の添字）。
	ans *insertAnswer
	// snips は、comp に出しているスニペットの候補（complete.Item.Local。Item.Index は snips.entries の添字）の表である（FR-492）。
	// localOn は、スニペットの候補を出してよいことである。completion.auto が偽なら、<C-@> で始めた補完の間だけ真にする。
	snips   *snippetTable
	localOn bool
	// resolves は、ans の候補の解決（completion/resolve）の問い合わせと答えである。答えを替えたら捨てる。
	resolves map[resolveKey]*resolveEntry
	// waiting は、確定した候補の解決の答えを待っている間である（resolveWait）。
	waiting bool
	// keyed は、最後に補完を決め直した（insertCompleteAfterKey）後に、インサートモードのキーを受けたことである。キーマップの展開の途中で、
	// 自分のキーが行を変えたかもしれないことを表す（changedBeforeAccept）。
	keyed bool
	// doc は、選んでいる候補の説明の窓の状態である（insertdoc.go。FR-427）。
	doc insertDoc
}

// insertAnswer は、completion/request の答えである。
type insertAnswer struct {
	ext string
	// seq は、問い合わせの番号（エディタ全体で 1 つの数を増やしたもの。#679）、version は問い合わせた版、line は問い合わせたカーソルの行である。
	seq     uint64
	version uint64
	line    int
	// text と at は、答えを求めたカーソルの行の中身とカーソルである。
	text string
	at   int
	// items は、検査を通した候補である。
	items []ext.CompletionItem
}

// resolveKey は、解決の答えを覚える鍵（候補を受け取った問い合わせの番号と、候補の ID）である（#679）。
type resolveKey struct {
	seq uint64
	id  string
}

// resolveEntry は、1 つの候補の解決の問い合わせと答えである。
type resolveEntry struct {
	q *exthost.Query
	// version は、解決を送った版である（答えの追加の編集はこの版の位置を指す）。
	version uint64
	// done は、答えが届いたことである。ok は、答えを使えること（OK が真で検査を通った）、invalid は答えが検査を通らなかったことである。
	// failed は、答えが OK を偽で返したか、取り消しでない誤りだったことである（拡張機能が覚えていない Seq、言語サーバーの誤りの応答など。
	// PR #684 のレビューの申し送り）。
	done, ok, invalid, failed bool
	res                       ext.CompletionResolveResult
}

// insertCompleteTag は、completion/request の exthost.SendOptions.Tag である。
type insertCompleteTag struct {
	c       *clientView
	ic      *insertCompletion
	local   uint64
	seq     uint64
	version uint64
	line    int
}

// insertResolveTag は、completion/resolve の exthost.SendOptions.Tag である。
type insertResolveTag struct {
	c     *clientView
	ic    *insertCompletion
	key   resolveKey
	entry *resolveEntry
}

// resolveWait は、解決のできる候補を解決の答えが届く前に確定したときの、答えの待ちである（FR-425）。
// 待つ間、その client のキーと貼り付けを列に残し（keyAllowed）、キーマップの展開の残りを heldInput に止める（suspension）。
// 答えが届くか期限が過ぎたら、候補を入れてから、止めていた入力を続ける（finishResolveWait）。
type resolveWait struct {
	heldInput
	ic    *insertCompletion
	bs    *bufView
	plan  acceptPlan
	timer *time.Timer
}

// acceptPlan は、確定する候補と、それを入れるキーの列である。
type acceptPlan struct {
	ans  *insertAnswer
	item ext.CompletionItem
	pick complete.Pick
	// ins は、入れる文字列（制御文字を捨てたもの）である。record と keys は complete.ReplaceKeys の列である。
	ins          string
	record, keys []editcmd.Key
	// snip は、スニペットの候補（ext.CompletionItem.Snippet）の、本文を展開した変更である。ほかの候補では nil である。
	// nil でなければ、ins は展開したテキスト、record は待ってから入れるときだけ作る command.SnippetKeys の列で、keys は使わない。
	snip *snippetPlan
}

// completionProvider は、bs のファイルの種類で ext.OpCompletion を名乗った提供者を返す。
func (e *Editor) completionProvider(bs *bufferState) (string, bool) {
	return e.host.Provider(ext.OpCompletion, bs.fileType())
}

// insertCompleteActive は、対象の client のカーソルのあるバッファ bs で、インサートモードの補完を受けるかを返す（FR-420、FR-421、FR-429）。
// その client のタブのバッファで、インサートモードで、マクロとドットリピートの再生中でなく、行ごとの同時の入力の間でなく、
// 編集を禁止しておらず、拡張機能へ送っていて、completion.enabled が真で、補完の提供者かスニペット（FR-492）があり、
// フォーカスのあるポップアップが無いときである。
func (e session) insertCompleteActive(bs *bufView) bool {
	if !e.insertQueryTarget(bs) {
		return false
	}
	if e.snippetTable(bs.bufferState) != nil {
		return true
	}
	_, ok := e.completionProvider(bs.bufferState)
	return ok
}

// insertQueryTarget は、対象の client のカーソルのあるバッファ bs が、インサートモードの補完とシグネチャ（insertsig.go）の
// 問い合わせを受ける場面かを返す（FR-421、FR-429）。提供者の有無は見ない。insertCompleteActive の doc の条件のうち、提供者のほかの全部である。
func (e session) insertQueryTarget(bs *bufView) bool {
	if bs == nil || bs != e.keyView() || bs.popup || bs.tabOwner() != e.view || (e.float != nil && e.float.focused) {
		return false
	}
	st := bs.state
	if st.Mode() != command.ModeInsert || st.Replaying() || st.InsertingAtSites() || bs.buf.ReadOnly() || e.host.Withheld(bs.id) {
		return false
	}
	return bs.option(option.CompletionEnabled).Bool()
}

// insertState は、対象の client の補完の状態を、バッファ bs のものとして返す。無いか別のバッファのものなら作り直す。
func (e session) insertState(bs *bufView) *insertCompletion {
	ic := e.icomp
	if ic != nil && ic.bs == bs {
		return ic
	}
	if ic != nil {
		ic.close()
	}
	cur := bs.state.Cursor()
	ic = &insertCompletion{bs: bs, line: cur.Line, lineVersion: bs.buf.Version()}
	opts, ed := insertCompleteOptions, e.Editor // opts は状態と一緒に残るので、session を持たせない
	opts.Local = func(text string, at int, invoked bool) []complete.Item {
		ic.snips = ed.snippetTable(bs.bufferState)
		if ic.snips == nil || !ic.localOn {
			return nil
		}
		return ic.snips.match(text, at, invoked)
	}
	ic.comp = complete.New(opts, bs.buf.Line(cur.Line), cur.Byte)
	e.icomp = ic
	return ic
}

// close は、一覧と説明の窓を閉じ、答えを待っている問い合わせと解決を取り消す。
func (ic *insertCompletion) close() {
	ic.comp.Close()
	ic.dropResolves()
	ic.doc.reset()
}

// dropResolves は、覚えた解決を捨て、答えを待っている解決を取り消す。
func (ic *insertCompletion) dropResolves() {
	for _, r := range ic.resolves {
		if r.q != nil && !r.done {
			r.q.Cancel()
		}
	}
	ic.resolves = nil
}

// trackLine は、ic が見ている行を、覚えた版から今までの編集でずらし、カーソルの行と同じかを返す。
// 同じなら、ずらした行と今の版を覚え直す。ずらせない（覚えている変更より古い）か、行が消されたときは false である。
func (ic *insertCompletion) trackLine(bs *bufView) bool {
	cur := bs.state.Cursor()
	l, ok := shiftLine(bs.bufferState, ic.line, ic.lineVersion)
	if !ok || l != cur.Line {
		return false
	}
	ic.line, ic.lineVersion = l, bs.buf.Version()
	return true
}

// shiftLine は、版 version の行 line を、今までの編集でずらした行を返す。ずらせないか、行の先頭が編集の範囲の内側にあった
// （行が消されたか、前の行とつながれた）なら false である。
func shiftLine(bs *bufferState, line int, version uint64) (int, bool) {
	eds, ok := bs.editsSince(version)
	if !ok {
		return 0, false
	}
	p, inside := shiftKept(buffer.Position{Line: line}, eds)
	return p.Line, !inside
}

// insertCompleteAfterKey は、対象の client のキーの処理の後に、カーソルの行の中身かカーソルが変わっていれば補完を決め直す
// （FR-420、FR-422）。補完を受けていなければ一覧を閉じる。カーソルが別の行へ移ったら、一覧を閉じて、その行の中身を最後に見た中身として
// 覚える（その行では次のキーまで問い合わせない。PR #681 のレビューの推奨 3）。
// completion.auto が偽なら、<C-@> で始めた補完の続き（一覧を出しているか、答えを待っている）のときだけ問い合わせ直す。
//
// req: FR-420, FR-421, FR-422, FR-429
func (e session) insertCompleteAfterKey() {
	bs := e.keyView()
	active := e.insertCompleteActive(bs)
	ic := e.icomp
	if ic == nil && !active {
		return
	}
	if ic != nil && ic.waiting {
		return
	}
	ic = e.insertState(bs)
	ic.keyed = false
	cur := bs.state.Cursor()
	text := bs.buf.Line(cur.Line)
	if !ic.trackLine(bs) {
		ic.close()
		ic.comp.Reset(text, cur.Byte)
		ic.line, ic.lineVersion = cur.Line, bs.buf.Version()
		return
	}
	open := ic.comp.Open()
	ic.localOn = e.options.Get(option.CompletionAuto).Bool() || open
	next, trig := ic.comp.AfterKey(text, cur.Byte, active)
	switch next {
	case complete.FollowRequest:
		if ic.localOn {
			e.requestInsertCompletion(ic, bs, trig)
		} else {
			ic.comp.DropPending()
		}
	case complete.FollowClosed:
		ic.dropResolves()
	case complete.FollowNone, complete.FollowFiltered:
	}
	e.resolveSelected(ic)
}

// requestInsertCompletion は、bs のカーソルの行の今の中身とカーソルで、提供者へ completion/request を問い合わせる（FR-420）。
// 答えを待っている前の問い合わせは取り消す（$/cancel）。問い合わせの番号は、エディタ全体で 1 つの数を増やしたものにし、同じ拡張機能へ送る
// 問い合わせの間で重ならないようにする（#679）。
//
// req: FR-420
func (e session) requestInsertCompletion(ic *insertCompletion, bs *bufView, trig complete.Trigger) {
	extID, ok := e.completionProvider(bs.bufferState)
	if !ok {
		ic.comp.DropPending()
		return
	}
	cur := bs.state.Cursor()
	text := bs.buf.Line(cur.Line)
	c := e.view
	ic.comp.Request(text, cur.Byte, func(local uint64) (func(), bool) {
		e.insertComplete.seq++
		seq := e.insertComplete.seq
		version := bs.buf.Version()
		p := ext.CompletionRequestParams{
			Buffer: bs.id, Version: ext.Version(version), Position: toExtPos(cur), Seq: seq, Trigger: extTrigger(trig),
		}
		tag := insertCompleteTag{c: c, ic: ic, local: local, seq: seq, version: version, line: cur.Line}
		q, err := e.host.Send(extID, ext.MethodCompletionRequest, p, exthost.SendOptions{Tag: tag, Into: &ext.CompletionRequestResult{}})
		if err != nil {
			e.log.Warn("completion/request を送れない", "extension", extID, "err", err)
			return nil, false
		}
		e.insertComplete.sent++
		return q.Cancel, true
	})
}

// extTrigger は、complete の契機を拡張機能 API の契機にする。
func extTrigger(t complete.Trigger) ext.CompletionTrigger {
	switch t.Kind {
	case complete.TriggerCharacter:
		return ext.CompletionTrigger{Kind: ext.CompletionTriggerCharacter, Character: string(t.Char)}
	case complete.TriggerIncomplete:
		return ext.CompletionTrigger{Kind: ext.CompletionTriggerIncomplete}
	case complete.TriggerInvoked:
	}
	return ext.CompletionTrigger{Kind: ext.CompletionInvoked}
}

// insertCompleted は、completion/request の答え r を、問い合わせた client の補完（t.ic）に当てる（FR-420、FR-422）。
// その client の補完がもう別のものか、最後に送った問い合わせの答えでなければ捨てる。失敗した答え（誤り、OK が false）なら一覧を閉じる。
// 送った後にカーソルの行の中身かカーソルが変わっていれば捨てる（変わるたびに次を送っているので、その答えを待つ）。
// ext.CompletionItem.Validate を通らない候補はログに残して捨てる。ext.MaxCompletionItems 個を超える答えは先頭だけを使い、
// 「候補は途中まで」として扱う。
//
// req: FR-420, FR-422
func (e session) insertCompleted(t insertCompleteTag, r *exthost.QueryResult) {
	ic := e.icomp
	if ic != t.ic || ic.waiting || !ic.comp.Settle(t.local) {
		return
	}
	res, _ := r.Value().(*ext.CompletionRequestResult)
	bs := ic.bs
	if res == nil || !res.OK || !e.insertCompleteActive(bs) {
		if r.Err != nil && !isCancelled(r.Err) {
			e.log.Warn("completion/request が失敗した", "extension", r.Extension, "err", r.Err)
		}
		if e.insertCompleteActive(bs) {
			ic.comp.DropAnswer() // スニペットの候補があれば、それだけを出し続ける（FR-492）
		}
		if !ic.comp.Open() || !e.insertCompleteActive(bs) {
			ic.close()
			return
		}
		ic.ans = nil
		e.resolveSelected(ic)
		return
	}
	cur := bs.state.Cursor()
	text := bs.buf.Line(cur.Line)
	if l, ok := shiftLine(bs.bufferState, t.line, t.version); !ok || l != cur.Line || !ic.comp.Asked(text, cur.Byte) {
		return
	}
	pos := ext.Position{Line: t.line, Byte: cur.Byte}
	ans := &insertAnswer{ext: r.Extension, seq: t.seq, version: t.version, line: t.line, text: text, at: cur.Byte}
	incomplete := res.Incomplete
	items := make([]complete.Item, 0, min(len(res.Items), ext.MaxCompletionItems))
	for _, it := range res.Items {
		if len(ans.items) == ext.MaxCompletionItems {
			incomplete = true
			break
		}
		if err := it.Validate(text, pos); err != nil {
			e.log.Warn("completion/request の候補を捨てた", "extension", r.Extension, "label", it.Label, "err", err)
			continue
		}
		items = append(items, complete.Item{
			Label: it.Label, LabelDetail: it.LabelDetail, Description: it.Description, Filter: it.Filter, Text: it.Text,
			Start: it.Start, End: it.End, Kind: it.Kind, Index: len(ans.items),
		})
		ans.items = append(ans.items, it)
	}
	if ic.ans == nil || ic.ans.seq != ans.seq {
		ic.dropResolves()
	}
	ic.ans = ans
	ic.comp.Apply(text, cur.Byte, items, incomplete)
	e.resolveSelected(ic)
}

// isCancelled は、問い合わせを取り消した（次の問い合わせを送った、一覧を閉じた）ことによる誤り（取り消した ctx の誤りか、拡張機能の
// RequestCancelled の応答）かを返す。記録しない。
func isCancelled(err error) bool {
	var re *rpc.Error
	return errors.Is(err, context.Canceled) || (errors.As(err, &re) && re.Code == codeRequestCancelled)
}

// codeRequestCancelled は、取り消した問い合わせへの拡張機能の応答の誤りの番号（LSP と同じ -32800）である（ext/server の completion.go）。
const codeRequestCancelled = -32800

// insertMenuShown は、対象の client で、バッファ bs の補完の一覧を出しているかを返す。
func (e session) insertMenuShown(ic *insertCompletion, bs *bufView) bool {
	if ic == nil || ic.bs != bs || ic.waiting || !e.insertCompleteActive(bs) {
		return false
	}
	cur := bs.state.Cursor()
	return ic.trackLine(bs) && ic.comp.Shown(bs.buf.Line(cur.Line), cur.Byte)
}

// insertCompleteKey は、バッファ bs の KeyHook（popupStateKey）の先頭で、インサートモードのキー k を補完の操作として扱えれば扱い、
// true を返す（FR-423）。キーの振り分けは complete.State.Key である。一覧を出していないときは、<C-@>（<C-Space>）のほかは扱わず、
// 答えを待っている間の <C-e> も元のキーとして働く。マクロとドットリピートの再生中は扱わない（記録に補完のキーが残っていないため）。
// 扱ったキーはマクロの記録から外し、候補を入れたキーは入れた文字列のキーの列に置き換える（acceptInsertCompletion）。
// 一覧を出している間の <C-@> は説明の窓を出すか閉じ、説明の窓を出している間の <C-f> と <C-b> は説明を送る（insertdoc.go。FR-427）。
// 候補を選んだ後にほかの編集で行が変わり、一覧を出さなくなっていたら、確定のキーは、改行などにせずに確定をやめる（changedBeforeAccept）。
//
// req: FR-420, FR-423, FR-424, FR-426, FR-427
func (e session) insertCompleteKey(bs *bufView, k editcmd.Key) bool {
	st := bs.state
	if st.Replaying() || !e.insertCompleteActive(bs) {
		return false
	}
	ic := e.insertState(bs)
	if ic.waiting {
		return false
	}
	menu := e.insertMenuShown(ic, bs)
	changed := !menu && ic.changedBeforeAccept(k)
	ic.keyed = true
	if changed {
		// insertCandidate が確定をやめるときと同じく、キーを消費し、記録から外して知らせる。
		st.SubstituteKey(nil, nil)
		ic.close()
		e.setCompletionNotice(noticeAborted, "")
		cur := st.Cursor()
		ic.comp.Seen(bs.buf.Line(cur.Line), cur.Byte)
		return true
	}
	if menu && e.insertDocKey(ic, k) {
		// 説明の窓を出している間の <C-f> と <C-b>（FR-427）。
		st.SubstituteKey(nil, nil)
		return true
	}
	switch ic.comp.Key(k, menu) {
	case complete.ActionPass:
		if menu && !ic.comp.Open() {
			// 選んでいないときの <CR> で一覧を閉じた。<CR> は元のキーとして改行を入れる。
			ic.dropResolves()
		}
		return false
	case complete.ActionAccept:
		e.acceptInsertCompletion(ic, bs)
		return true
	case complete.ActionRequest:
		// 既定の文字列を選んだ状態なら、打った文字と同じく、消してから求める（FR-494。候補が既定の文字列の前に入らないように）。
		bs.clearSnippetText()
		cur := st.Cursor()
		if !ic.trackLine(bs) {
			ic.close()
			ic.comp.Reset(bs.buf.Line(cur.Line), cur.Byte)
			ic.line, ic.lineVersion = cur.Line, bs.buf.Version()
		}
		if e.snippetTable(bs.bufferState) != nil {
			ic.localOn = true
			ic.comp.Invoke(bs.buf.Line(cur.Line), cur.Byte)
		}
		e.requestInsertCompletion(ic, bs, complete.Trigger{Kind: complete.TriggerInvoked})
	case complete.ActionHandled:
		if ic.comp.Open() {
			e.resolveSelected(ic)
		} else {
			ic.dropResolves()
		}
	case complete.ActionDoc:
		// 一覧を出している間の <C-@> は、説明の窓を出すか閉じる（FR-427）。
		e.toggleInsertDoc(ic)
	}
	st.SubstituteKey(nil, nil)
	return true
}

// changedBeforeAccept は、一覧を出していないときのキー k が、候補を選んだ後に、利用者のキーでない編集（ほかの client か拡張機能）で
// カーソルの行が変わってから届いた、確定のキーかを返す。利用者は選んだ候補を入れるつもりで打っているので、改行などにすると、意図しない
// 編集になる（FR-424、#992）。
//
// 自分のキーで行が変われば、キーの処理の後の insertCompleteAfterKey が、選んだ候補を今の中身に合わせるか、一覧を閉じる。
// このため、候補を選んだままなのに一覧を出していないのは、その後に自分のキーのほかで行が変わったときか、キーマップの展開の途中で
// 自分のキーが変えたときである。後のものは keyed で除く。
//
// カーソルの行が変わっていなくても、描画を挟まずに maxHistory（100 個）を超える変更が別の行に入ると、trackLine が行を追えず、
// 一覧を出していない扱いになるので、真を返す。描画を挟めば、insertMenuShown が版を覚え直すので、一覧は残り、ここは偽になる。
// このときも、提供者の候補は、答えを求めた版からの変更が maxHistory を超えていれば、insertCandidate の手順 2 が確定をやめる。
func (ic *insertCompletion) changedBeforeAccept(k editcmd.Key) bool {
	_, selected := ic.comp.Selected()
	return selected && !ic.keyed && complete.IsAcceptKey(k)
}

// resolveSelected は、選んでいる候補が解決のできる候補（Resolve が真）で、まだ解決を送っていなければ completion/resolve を送る
// （基本設計 6.3 の 2/2 の「説明の表示」。答えは説明の窓と、確定のときの追加の編集に使う。FR-425、FR-427）。
// 選んでいる候補のほかの、答えを待っている解決は取り消して忘れる。選ぶ候補を替え続けても（<Tab> を押し続ける）答えを待つ解決は
// 1 つまでで、取り消した解決の答えが後から届いても使わない（insertResolved）。答えの届いた解決は、一覧を閉じるか答えが替わるまで覚え、
// 同じ候補を選び直しても送り直さない。最後に、説明の窓を決め直す（syncInsertDoc）。
//
// req: FR-425, FR-427
func (e session) resolveSelected(ic *insertCompletion) {
	defer e.syncInsertDoc(e.view, ic)
	var key resolveKey
	want := false
	if it, ok := ic.comp.Selected(); ok && !it.Local && ic.ans != nil && it.Index < len(ic.ans.items) {
		if item := ic.ans.items[it.Index]; item.Resolve {
			key, want = resolveKey{seq: ic.ans.seq, id: item.ID}, true
		}
	}
	for k, r := range ic.resolves {
		if r.done || (want && k == key) {
			continue
		}
		if r.q != nil {
			r.q.Cancel()
		}
		delete(ic.resolves, k)
	}
	if !want {
		return
	}
	if _, ok := ic.resolves[key]; ok {
		return
	}
	e.sendResolve(ic, key)
}

// sendResolve は、候補 key の completion/resolve を送り、問い合わせを覚える。送れなければ、答えを使えないものとして覚える。
func (e session) sendResolve(ic *insertCompletion, key resolveKey) *resolveEntry {
	bs := ic.bs
	entry := &resolveEntry{version: bs.buf.Version()}
	if ic.resolves == nil {
		ic.resolves = map[resolveKey]*resolveEntry{}
	}
	ic.resolves[key] = entry
	p := ext.CompletionResolveParams{Buffer: bs.id, Version: ext.Version(entry.version), Seq: key.seq, ID: key.id}
	tag := insertResolveTag{c: e.view, ic: ic, key: key, entry: entry}
	q, err := e.host.Send(ic.ans.ext, ext.MethodCompletionResolve, p, exthost.SendOptions{Tag: tag, Into: &ext.CompletionResolveResult{}})
	if err != nil {
		e.log.Warn("completion/resolve を送れない", "extension", ic.ans.ext, "err", err)
		entry.done, entry.failed = true, true
		return entry
	}
	entry.q = q
	e.insertComplete.resolveSent++
	return entry
}

// insertResolved は、completion/resolve の答え r を、問い合わせた候補に覚える（FR-425）。覚えた解決がもう捨てたものなら捨てる。
// 問い合わせた client（t.c）の session で呼ぶ。client が外れた後に届いた答えでも呼ぶ。
// 確定した候補の答えを待っていれば、候補を入れる（finishResolveWait）。答えが ext.CompletionResolveResult.Validate を通らなければ、
// OK が偽の答えと同じに扱い、その候補の確定では「追加の編集を当てられなかった」を知らせる（#679）。
// 確定を待っていなければ、説明の窓を決め直す（選んでいる候補の答えなら出す。syncInsertDoc）。
//
// req: FR-425, FR-427
func (e session) insertResolved(t insertResolveTag, r *exthost.QueryResult) {
	if t.ic.resolves[t.key] != t.entry || t.entry.done {
		return
	}
	entry := t.entry
	entry.done = true
	if res, ok := r.Value().(*ext.CompletionResolveResult); ok && res.OK {
		if err := res.Validate(); err != nil {
			e.log.Warn("completion/resolve の答えを捨てた", "extension", r.Extension, "err", err)
			entry.invalid = true
		} else {
			entry.ok, entry.res = true, *res
		}
	} else if r.Err == nil || !isCancelled(r.Err) {
		entry.failed = true
		if r.Err != nil {
			e.log.Warn("completion/resolve が失敗した", "extension", r.Extension, "err", r.Err)
		}
	}
	if w := e.view.resolveWait; w != nil && w.ic == t.ic && w.plan.ans.seq == t.key.seq && w.plan.item.ID == t.key.id {
		e.finishResolveWait(w, false)
		return
	}
	if e.view.attached() {
		e.syncInsertDoc(e.view, t.ic) // 選んでいる候補の答えなら、説明の窓に出す（FR-427）
	}
}

// acceptInsertCompletion は、補完の一覧で選んでいる候補を確定する（FR-424〜FR-426）。確定のキー（<CR>、<C-y>）の KeyHook の中で呼ぶ。
// 解決のできる候補で、解決の答えがまだ届いていなければ、記録だけを入れた文字列のキーの列に置き換え（SubstituteKey(record, nil)）、
// 答えを待ってから入れる（startResolveWait）。そうでなければ、この KeyHook の中で入れる（insertCandidate）。
// 設定のスニペットの候補（FR-492）なら、本文を展開して入れ、入力位置の移動を始める（insertSnippet）。
// 提供者のスニペットの候補（FR-496）は、ほかの提供者の候補と同じ経路で入れる。本文を読めなければ、何も入れずに理由を知らせる。
//
// req: FR-424, FR-425, FR-426, FR-494, FR-496
func (e session) acceptInsertCompletion(ic *insertCompletion, bs *bufView) {
	ans := ic.ans
	ic.doc.reset()
	p := ic.comp.Accept()
	if p.Item.Local {
		e.insertSnippet(bs, ic.snips.entries[p.Item.Index].sn.Body, p.Start, p.End)
		ic.dropResolves()
		now := bs.state.Cursor()
		ic.comp.Seen(bs.buf.Line(now.Line), now.Byte)
		ic.line, ic.lineVersion = now.Line, bs.buf.Version()
		return
	}
	item := ans.items[p.Item.Index]
	plan := acceptPlan{ans: ans, item: item, pick: p}
	if item.Snippet {
		body, err := snippet.ParseServer(item.Insert())
		if err != nil {
			bs.state.SubstituteKey(nil, nil)
			ic.dropResolves()
			e.message = warnMessage("候補のスニペットを読めないので、候補を入れなかった: " + err.Error())
			e.noteMessage(e.message)
			return
		}
		plan.snip = planSnippet(bs.state, body, p.Text, p.Start, p.At, p.End)
		plan.ins = plan.snip.Text
	} else {
		plan.ins = completionInsertText(item.Insert())
		plan.record, plan.keys = complete.ReplaceKeys(p.Text, p.Start, p.At, p.End, plan.ins, complete.Units{})
	}
	key := resolveKey{seq: ans.seq, id: item.ID}
	entry := ic.resolves[key]
	if item.Resolve && (entry == nil || !entry.done) {
		if plan.snip != nil {
			plan.record = command.SnippetKeys(plan.snip.edit)
		}
		bs.state.SubstituteKey(plan.record, nil)
		if entry == nil {
			entry = e.sendResolve(ic, key)
		}
		// 待つ候補の解決のほかは取り消す。
		for k, r := range ic.resolves {
			if k != key && r.q != nil && !r.done {
				r.q.Cancel()
			}
		}
		if entry.done {
			// 送れなかった。待たずに入れる。
			e.insertCandidate(bs, plan, entry, true, false)
			ic.dropResolves()
			return
		}
		e.startResolveWait(ic, bs, plan)
		return
	}
	e.insertCandidate(bs, plan, entry, true, false)
	ic.dropResolves()
}

// completionInsertText は、候補の入れる文字列から、改行とタブ文字の他の制御文字を捨てる（基本設計 6.3 の「補完の処理の分担」）。
func completionInsertText(s string) string {
	if strings.IndexFunc(s, func(r rune) bool { return r != '\n' && r != '\t' && unicode.IsControl(r) }) < 0 {
		return s
	}
	return strings.Map(func(r rune) rune {
		if r != '\n' && r != '\t' && unicode.IsControl(r) {
			return -1
		}
		return r
	}, s)
}

// startResolveWait は、確定した候補の解決の答えを、resolveTimeout まで待ち始める（FR-425）。
func (e session) startResolveWait(ic *insertCompletion, bs *bufView, plan acceptPlan) {
	ed, c, stop := e.Editor, e.view, e.stop
	w := &resolveWait{ic: ic, bs: bs, plan: plan}
	ic.waiting = true
	c.resolveWait = w
	w.timer = time.AfterFunc(resolveTimeout, func() {
		defer ed.recoverPanic()
		select {
		case ed.inspect <- func() { ed.on(c).finishResolveWait(w, true) }:
		case <-stop:
		}
	})
}

// finishResolveWait は、対象の client の、解決の待ち w を終え、候補を入れてから、列に残していたキーと止めていた入力を続ける（FR-425）。
// timedOut なら、期限を過ぎたので、解決の答えを待たずに一覧の候補のまま入れ、後から届く答えは捨てる。
// 待つ間に client が外れたか、バッファかモードが替わっていれば、確定をやめる。
//
// req: FR-425, FR-426
func (e session) finishResolveWait(w *resolveWait, timedOut bool) {
	c := e.view
	if c.resolveWait != w {
		return
	}
	c.resolveWait = nil
	w.timer.Stop()
	w.ic.waiting = false
	if !e.keys.empty() {
		signal(e.keys.ready)
	}
	if c.detached {
		return
	}
	e.useClient(c)
	key := resolveKey{seq: w.plan.ans.seq, id: w.plan.item.ID}
	entry := w.ic.resolves[key]
	if timedOut {
		entry = nil
	}
	w.ic.dropResolves()
	bs := w.bs
	switch {
	case e.icomp != w.ic || e.keyView() != bs || bs.state.Mode() != command.ModeInsert:
		if e.keyView() == bs {
			// 別のバッファへ移っていれば、マクロの記録はそこで続いているので、確定のキーを置き換えた列を残す。
			bs.state.DropRecordedTail(w.plan.record)
		}
		e.setCompletionNotice(noticeAborted, "")
	default:
		e.insertCandidate(bs, w.plan, entry, false, timedOut)
	}
	e.resumeInput(w.heldInput)
}

// 1 回の確定で出す知らせ（基本設計 6.3 の 2/2 の「1 回の確定で出す知らせ」）。
type completionNoticeKind int

const (
	// noticeAborted は、候補を求めた後に行が変わったので確定をやめたことである（順 1）。
	noticeAborted completionNoticeKind = 1 << iota
	// noticeDropped は、追加の編集を当てられなかったことである（順 2）。
	noticeDropped
	// noticeTimedOut は、解決の期限を過ぎて、解決の答えを待たずに入れたことである（順 3）。
	noticeTimedOut
	// noticeOffscreen は、画面の外に追加の編集を当てたことである（順 4。FR-436）。
	noticeOffscreen
)

// completionNotice は、知らせの組 kinds を、利用者が次に手を打つ要るものを先にして「。」でつないだ 1 行にする。
// 確定をやめたときは、ほかの知らせを出さない。2 と 3 が重なったら 2 だけを出す。offscreen は順 4 の本文である。
func completionNotice(kinds completionNoticeKind, offscreen string) string {
	if kinds&noticeAborted != 0 {
		return "候補を求めた後に行が変わったので、候補を入れなかった"
	}
	var parts []string
	switch {
	case kinds&noticeDropped != 0:
		parts = append(parts, "候補の追加の編集（import など）を当てられなかった")
	case kinds&noticeTimedOut != 0:
		parts = append(parts, "候補の追加の編集を待たずに入れた（import などが足りないことがある）")
	}
	if kinds&noticeOffscreen != 0 && offscreen != "" {
		parts = append(parts, offscreen)
	}
	return strings.Join(parts, "。")
}

// insertCandidate は、確定した候補 plan を入れ、追加の編集を当てる（FR-424。基本設計 6.3 の 2/2 の「確定と追加の編集」の手順）。
// entry は候補の解決（nil なら使わない）、inFeed は確定のキーの KeyHook の中か（偽なら解決を待った後）、timedOut は解決の期限を過ぎたかである。
//
//  1. 候補の版から今までの編集で、置き換える範囲の行をずらす
//  2. 範囲が編集の内側にあった、行がカーソルの行でない、行の今の中身が答えを求めた中身に自分の打ち足しだけを足したものでない、
//     版が古すぎる、のどれかなら確定をやめる（何も入れず、確定のキーを記録から外す）
//  3. 追加の編集を、その版（解決の答えなら解決の版）から今までの編集でずらす。ずらせない、内側にあった、置き換える範囲かほかの
//     追加の編集と重なる、バッファの外を指す、のどれかなら 1 つも当てない
//  4. 候補を入れる（KeyHook の中なら SubstituteKey、待った後なら記録せずに InsertKeysUnrecorded。スニペットの候補なら
//     SubstituteSnippet と InsertSnippetUnrecorded）
//  5. 追加の編集を、候補の挿入の分だけ直にずらす
//  6. 追加の編集を、今の入力のアンドゥのグループに足す（ApplyInInsert）。カーソルをずらす
//  7. スニペットの候補なら、入力位置の移動を始める（startSnippet）
//
// req: FR-424, FR-425, FR-426, FR-436, FR-496
func (e session) insertCandidate(bs *bufView, plan acceptPlan, entry *resolveEntry, inFeed, timedOut bool) {
	st := bs.state
	ic := e.icomp
	cur := st.Cursor()
	start, end, ok := e.candidateRange(bs.bufferState, plan, cur)
	if !ok {
		if inFeed {
			st.SubstituteKey(nil, nil)
		} else {
			st.DropRecordedTail(plan.record)
		}
		e.setCompletionNotice(noticeAborted, "")
		ic.comp.Seen(bs.buf.Line(cur.Line), cur.Byte)
		return
	}
	var kinds completionNoticeKind
	if timedOut {
		kinds |= noticeTimedOut
	}
	edits, version, dropped := plan.item.Edits, plan.ans.version, plan.item.EditsDropped
	if entry != nil && entry.done {
		switch {
		case entry.invalid:
			edits, dropped = nil, true
		case entry.failed:
			// 解決が OK を偽で答えた。一覧の候補の追加の編集は当てるが、解決の答えにだけある import（vtsls）が入らないので知らせる。
			dropped = true
		case entry.ok && entry.res.Edits != nil:
			edits, version, dropped = *entry.res.Edits, entry.version, entry.res.EditsDropped
		case entry.ok:
			dropped = dropped || entry.res.EditsDropped
		}
	}
	replace := buffer.Range{Start: buffer.Position{Line: cur.Line, Byte: start}, End: buffer.Position{Line: cur.Line, Byte: end}}
	shifted, ok := shiftCompletionEdits(bs.bufferState, edits, version, replace)
	if !ok {
		shifted, dropped = nil, true
	}
	if dropped {
		kinds |= noticeDropped
	}
	base, before := replace.Start, bs.buf.Version()
	switch { // 待った後の失敗は、handleResult が知らせる
	case inFeed && plan.snip != nil:
		st.SubstituteSnippet(plan.snip.edit)
	case inFeed:
		st.SubstituteKey(plan.record, plan.keys)
	case plan.snip != nil:
		_ = e.handleResult(bs, st.InsertSnippetUnrecorded(plan.snip.edit))
	default:
		_ = e.handleResult(bs, st.InsertKeysUnrecorded(plan.keys))
	}
	snip := plan.snip
	if snip != nil && !snip.placed(bs, base, before) {
		snip = nil
	}
	offscreen := ""
	if len(shifted) > 0 {
		repl := buffer.Edit{Range: replace, Text: plan.ins}
		for i := range shifted {
			shifted[i].Range.Start = shiftPos(shifted[i].Range.Start, repl)
			shifted[i].Range.End = shiftPos(shifted[i].Range.End, repl)
		}
		offscreen = e.offscreenEdits(shifted)
		ch, applied, err := st.ApplyInInsert(shifted)
		switch {
		case err != nil || !applied:
			if err != nil {
				e.log.Warn("候補の追加の編集を当てられない", "err", err)
			}
			kinds |= noticeDropped
		default:
			bs.foreignEdit = ch.After // import の行などは、スニペットの本文の外の利用者の編集に数えない（FR-495）
			if snip != nil {
				// 追加の編集は本文の外だけを変えるので、本文の始まりだけをずらし、カーソルは最初の入力位置に置き直す。本文の端への挿入
				// （名前の前に足す & など）を、本文や選んだ文字列に含めない。
				base = shiftAll(base, ch.Edits)
				st.ShiftPositions(func(buffer.Position) (buffer.Position, bool) { return snip.at(base, snip.Stops[0].Start), false })
			} else {
				st.ShiftPositions(func(p buffer.Position) (buffer.Position, bool) { return shiftKept(p, ch.Edits) })
			}
			if !inFeed {
				e.syncChanges(bs.bufferState, st.PendingChanges())
			}
			if offscreen != "" {
				kinds |= noticeOffscreen
			}
		}
	}
	if snip != nil {
		bs.startSnippet(snip, base) // 位置は、追加の編集も当てた後の版のものである
	}
	e.setCompletionNotice(kinds, offscreen)
	now := st.Cursor()
	ic.comp.Seen(bs.buf.Line(now.Line), now.Byte)
	ic.line, ic.lineVersion = now.Line, bs.buf.Version()
}

// setCompletionNotice は、知らせの組 kinds をメッセージの行に出す。順 1〜3 を含むなら注意の、順 4 だけなら情報の重要度で出す。
func (e session) setCompletionNotice(kinds completionNoticeKind, offscreen string) {
	text := completionNotice(kinds, offscreen)
	switch {
	case text == "":
		return
	case kinds&(noticeAborted|noticeDropped|noticeTimedOut) != 0:
		e.message = warnMessage(text)
	default:
		e.message = infoMessage(text)
	}
	// 解決を待つ間に打った <Esc> などがすぐに消すので、:messages で読み返せるよう履歴にも残す。
	e.noteMessage(e.message)
}

// candidateRange は、確定する候補 plan の置き換える範囲を、今の中身の上の範囲 [start, end)（カーソルの行の中のバイトの位置）にする
// （insertCandidate の手順 1 と 2）。ずらせないか、ほかの編集で範囲が変わったなら ok が false である。
func (e *Editor) candidateRange(bs *bufferState, plan acceptPlan, cur buffer.Position) (start, end int, ok bool) {
	ans := plan.ans
	eds, ok := bs.editsSince(ans.version)
	if !ok {
		return 0, 0, false
	}
	s, in1 := shiftKept(buffer.Position{Line: ans.line, Byte: plan.item.Start}, eds)
	t, in2 := shiftKept(buffer.Position{Line: ans.line, Byte: plan.item.End}, eds)
	if in1 || in2 || s.Line != cur.Line || t.Line != cur.Line {
		return 0, 0, false
	}
	text := bs.buf.Line(cur.Line)
	same := text == ans.text && cur.Byte == ans.at
	if !same && !complete.TypedAfter(ans.text, ans.at, text, cur.Byte) {
		return 0, 0, false
	}
	if text != plan.pick.Text {
		return 0, 0, false // 待つ間に、打ち足した文字が書き換わった。消す文字の数は、確定のキーを打ったときの中身で数えている
	}
	start, end = plan.item.Start, plan.item.End
	if end >= ans.at {
		end += cur.Byte - ans.at
	}
	end = min(max(end, cur.Byte), len(text))
	if start > cur.Byte || plan.pick.Start != start || plan.pick.End != end || plan.pick.At != cur.Byte {
		return 0, 0, false
	}
	return start, end, true
}

// shiftCompletionEdits は、版 version の位置を指す追加の編集 edits を、今までの編集でずらして buffer の編集にする（insertCandidate の手順 3）。
// ずらせない、位置が編集の範囲の内側にあった、ずらした編集が置き換える範囲 replace かほかの追加の編集と重なる（ext.ValidateCompletionEdits）、
// バッファの外を指す、のどれかなら ok が false である（1 つも当てない）。edits が空なら ok は真である。
func shiftCompletionEdits(bs *bufferState, edits []ext.Edit, version uint64, replace buffer.Range) ([]buffer.Edit, bool) {
	if len(edits) == 0 {
		return nil, true
	}
	eds, ok := bs.editsSince(version)
	if !ok {
		return nil, false
	}
	moved := make([]ext.Edit, len(edits))
	for i, ed := range edits {
		s, in1 := shiftKept(fromExtPos(ed.Range.Start), eds)
		t, in2 := shiftKept(fromExtPos(ed.Range.End), eds)
		if in1 || in2 || !inBuffer(bs.buf, s) || !inBuffer(bs.buf, t) {
			return nil, false
		}
		moved[i] = ext.Edit{Range: ext.Range{Start: toExtPos(s), End: toExtPos(t)}, Text: ed.Text}
	}
	r := ext.Range{Start: toExtPos(replace.Start), End: toExtPos(replace.End)}
	if err := ext.ValidateCompletionEdits(moved, &r); err != nil {
		return nil, false
	}
	out := make([]buffer.Edit, len(moved))
	for i, ed := range moved {
		out[i] = buffer.Edit{Range: buffer.Range{Start: fromExtPos(ed.Range.Start), End: fromExtPos(ed.Range.End)}, Text: ed.Text}
	}
	return out, true
}

// inBuffer は、位置 p がバッファ b の中（行の数の中で、行の長さまで）かを返す。
func inBuffer(b *buffer.Buffer, p buffer.Position) bool {
	return p.Line >= 0 && p.Line < b.LineCount() && p.Byte >= 0 && p.Byte <= len(b.Line(p.Line))
}

// offscreenEdits は、当てる追加の編集 edits（降順に並んだもの）のうち、対象の client の表示領域（直前に描いた、見えている
// 最初の行から最後の行まで）の外に当たったものがあれば、知らせの本文（「3 行目に 1 行足した」の形。複数なら最初の行と、足し引きした
// 行の数の合計）を返す。表示領域の中だけなら空である（FR-436）。
//
// req: FR-436
func (e session) offscreenEdits(edits []buffer.Edit) string {
	if e.renderer == nil {
		return ""
	}
	top, bot := e.renderer.Top(), e.renderer.Botline()
	folds := e.shownFolds(e.tab().bufferState) // 閉じた範囲の隠した行も、見えていないものとして数える（FR-465）
	first, delta, outside := -1, 0, false
	for _, ed := range edits {
		l := ed.Range.Start.Line
		if l < top || l >= bot || folds.Head(l) != l {
			outside = true
		}
		if first < 0 || l < first {
			first = l
		}
		delta += strings.Count(ed.Text, "\n") - (ed.Range.End.Line - ed.Range.Start.Line)
	}
	if !outside {
		return ""
	}
	switch {
	case delta > 0:
		return fmt.Sprintf("候補の追加の編集: %d 行目に %d 行足した", first+1, delta)
	case delta < 0:
		return fmt.Sprintf("候補の追加の編集: %d 行目から %d 行消した", first+1, -delta)
	}
	return fmt.Sprintf("候補の追加の編集: %d 行目を書き換えた", first+1)
}

// insertMenuMaxItemWidth は、インサートモードの補完の一覧の名前の欄（名前とすぐ後ろの補足）の幅の上限である（仮）。
// 100 列の画面で、40 列の名前、1 列の空白、30 列までの補足（ui の fitDetailMax）、種類が 1 行に収まる値にした。
// blink.cmp の既定（コミット 78336bc の lua/blink/cmp/config/completion/menu.lua）は、名前の欄（label と label_detail）が 60 列、
// 補足の欄（label_description）が 30 列までだが、100 列の画面に種類の欄まで収めるため、名前の欄を狭くした。
const insertMenuMaxItemWidth = 40

// uiInsertMenu は、対象の client のインサートモードの補完の一覧の描画の入力を作る。出していなければ nil である。
func (e session) uiInsertMenu() *ui.CompletionMenu {
	ic := e.icomp
	bs := e.keyView()
	if !e.insertMenuShown(ic, bs) {
		return nil
	}
	cm := ic.comp.Menu()
	m := &ui.CompletionMenu{
		ID:        uint64(e.view.info.ID)<<40 | cm.ID,
		Selected:  cm.Selected,
		Start:     cm.Start,
		MaxHeight: e.options.Get(option.CompletionMenuHeight).Int(),
		Match:     cm.Typed,
		// 長い名前（gopls の rand.Int(rand io.Reader, max *big.Int) (n *big.Int, err error) など）で補足と種類の欄が消えないよう、
		// 名前の欄の幅に上限を置く（#683 のレビューの裁定要 1 へのオーケストレータの決め）。
		MaxItemWidth: insertMenuMaxItemWidth,
	}
	if first := cm.Items[0]; first.Local && len(first.FilterText()) > len(first.Label) {
		m.Match = strings.TrimPrefix(m.Match, "<") // < から打ったスニペットの名前は、< を除いて出している（FR-493）
	}
	hasKind, hasDetail, hasLabelDetail := false, false, false
	for _, it := range cm.Items {
		m.Items = append(m.Items, it.Label)
		m.LabelDetails = append(m.LabelDetails, it.LabelDetail)
		m.Details = append(m.Details, it.Description)
		m.Kinds = append(m.Kinds, it.Kind)
		hasKind = hasKind || it.Kind != ""
		hasDetail = hasDetail || it.Description != ""
		hasLabelDetail = hasLabelDetail || it.LabelDetail != ""
	}
	if !hasKind {
		m.Kinds = nil
	}
	if !hasDetail {
		m.Details = nil
	}
	if !hasLabelDetail {
		m.LabelDetails = nil
	}
	return m
}
