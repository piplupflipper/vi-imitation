package editor

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/internal/buffer"
	"github.com/piplupflipper/vi-imitation/internal/exthost"
	"github.com/piplupflipper/vi-imitation/internal/option"
)

// 拡張機能が作るファイルでないバッファ（buffer/create、buffer/update、buffer/dispose）と、拡張機能から始める見比べ（diff/start）
// （基本設計 5.3、6.8、6.9。FR-64、FR-88、FR-99、FR-104）。
//
// git 連携の拡張機能（cmd/vi-imitation-ext-git）は、HEAD の版を buffer/create で編集を禁止したファイルでないバッファにし、
// diff/start でファイルのバッファと見比べさせる。
//
// buffer/create で作ったバッファは、どのタブにもせず、作った拡張機能（bufferState.creator）を覚える。
// その拡張機能だけが、buffer/update で中身を置き換え（編集を禁止していても置き換える）、buffer/dispose で閉じられる。
// 隠れたバッファを持たない（FR-64）ため、diff/start で見比べが始まらなかったとき（誤りで応答した、分割したペインの client が
// 期限までに繋がなかった、分割に失敗した）は、まだタブでない作ったバッファを閉じる（discardCreated）。
//
// diff/start で、片方のバッファだけがタブなら、:diffsplit と同じくそのタブの client のペインを分割し、ファイルを渡さずに
// 新しい編集の client を起動する。新しい client は、server のソケットを指定して繋ぎ（cmd/vi-imitation の -connect）、
// 環境変数 EnvSplit の印を Hello で知らせる。印が待ちと同じ client が繋いだら、名前の無い空のタブを作る代わりに、
// もう片方のバッファをタブにして（diffAdopt）、見比べを始める（diffAttached）。
//
// 前の diff/start で分割したペインの client が、利用者の開いたタブ（メモなど）を持っていて残っていれば、ペインを分割せずに、
// もう片方のバッファをその client のタブに足して見比べを始める（reusableDiffPane、diffReuse。FR-509）。

// EnvSplit は、server が見比べのために分割したペインで起動する編集の client の、待ちの印を入れる環境変数の名前である（仮）。
// client は Hello の Env でこの値を知らせ、attach がそれを取り出して、ClientInfo.Env から外す（外部のコマンドへ渡さない）。
const EnvSplit = "VI_IMITATION_SPLIT"

// takeSplitToken は、info.Env から EnvSplit の値を取り出して外し、その値を返す。無ければ空を返す。
func takeSplitToken(info *ClientInfo) string {
	token := ""
	info.Env = slices.DeleteFunc(slices.Clone(info.Env), func(kv string) bool {
		v, ok := strings.CutPrefix(kv, EnvSplit+"=")
		if ok {
			token = v
		}
		return ok
	})
	return token
}

// bufferCreateRequest は、buffer/create を処理する。ファイルでないバッファを作り、稼働中の拡張機能へ buffer/open を送ってから応答する。
// Writable が false なら（既定）、編集を禁止した状態で始める（FR-88）。
//
// req: FR-88
func (e *Editor) bufferCreateRequest(ev *exthost.BufferCreateRequest) {
	p := ev.Params
	b := buffer.New(p.Text)
	b.SetFixEndOfLine(e.fixEOL)
	b.SetReadOnly(!p.Writable)
	bs := e.newBuffer(b, "", p.FileType)
	bs.title = p.Title
	bs.creator = ev.Extension
	_ = ev.Reply(ext.BufferCreateResult{Buffer: bs.id, Version: ext.Version(b.Version())})
}

// createdBy は、番号 id のバッファが、拡張機能 extID が buffer/create で作ったものなら返す。そうでなければ誤りを返す。
func (e *Editor) createdBy(extID string, id ext.BufferID) (*bufferState, error) {
	bs := e.findBuffer(id)
	switch {
	case bs == nil:
		return nil, invalidParams("unknown buffer %d", id)
	case bs.creator != extID:
		return nil, invalidParams("buffer %d was not created by this extension", id)
	}
	return bs, nil
}

// bufferUpdateRequest は、buffer/update を処理する。作った拡張機能のバッファの中身を、読み直しと同じ入り口（reload）で置き換える。
// 編集を禁止していても置き換え（基本設計 4.6 の、本体が中身を正当に書き換える場合）、変わった行の差分を buffer/change で送る。
//
// Title と FileType（API 0.28.0。#449）があれば、名前とファイルの種類も差し替える。名前はタブの行、ステータス行、:ls に出る
// bufferState.title で、描き直しで新しい名前が出る。ファイルの種類は、利用者の :set filetype と同じ入り口（optionAccess.Set）で入れ、
// ファイルの種類ごとの設定を当て直し（FR-163）、拡張機能へ buffer/open を送り直す（FR-134。新しい種類の契機の拡張機能の起動と、
// 構文の色の付け直し）。ファイルの種類は中身を置き換えた後に入れ、送り直す buffer/open が新しい中身を持つようにする。
// Title か FileType があれば、別のファイルの版に替えたものとして、そのバッファの見比べを終える（PR #450 のレビューの必須 1）。
// Title があれば、アンドゥの履歴も捨てる（replaceBuffer。同じレビューの推奨 1）。
// どちらも無ければ今までどおりで、見比べの最中なら、中身を置き換えたことで差分を計算し直す（reload。バッファのバージョンが変わる）。
//
// req: FR-319
func (e *Editor) bufferUpdateRequest(ev *exthost.BufferUpdateRequest) {
	// 空の title は、exthost がイベントにする前に断る（ext.BufferUpdateParams.Validate）。
	bs, err := e.createdBy(ev.Extension, ev.Params.Buffer)
	if err != nil {
		_ = ev.ReplyError(err)
		return
	}
	retitle := ev.Params.Title != nil || ev.Params.FileType != nil
	if retitle {
		// 名前かファイルの種類を差し替えるのは、別のファイルの版に替えることである。見比べの相手（前のファイル）と見比べたまま残すと、
		// 相手の側の do で前のファイルに別のファイルの版が入るので、見比べを終える（PR #450 のレビューの必須 1）。
		// 拡張機能は、続けて diff/start を送って次のファイルと見比べる。中身だけの差し替えでは終えない（今までどおり差分を計算し直す）。
		e.endDiff(bs, "版を差し替えました")
	}
	cursor := bs.view.state.Cursor()
	if ev.Params.Title != nil {
		// 名前を替えたら、アンドゥの履歴を捨てる（u で前のファイルの中身に戻り、名前と中身が食い違わないため。PR #450 のレビューの推奨 1）。
		// 同じ番号のまま中身を置き換え、拡張機能へ buffer/close と buffer/open を送り直す（replaceBuffer）。
		b := buffer.New(ev.Params.Text)
		b.SetFixEndOfLine(e.fixEOL)
		b.SetReadOnly(bs.buf.ReadOnly())
		e.replaceBuffer(bs.view, b)
		bs.title = *ev.Params.Title
	} else {
		e.reload(bs.view, buffer.New(ev.Params.Text))
	}
	line := min(cursor.Line, bs.buf.LineCount()-1)
	bs.view.state.SetCursor(buffer.Position{Line: line, Byte: min(cursor.Byte, len(bs.buf.Line(line)))})
	if ft := ev.Params.FileType; ft != nil && *ft != bs.fileType() {
		d, _ := option.Lookup(option.FileType)
		if err := (optionAccess{e: e, bs: bs}).Set(d, option.StringValue(*ft)); err != nil {
			e.log.Error("buffer/update のファイルの種類を入れられない", "buffer", bs.id, "err", err)
		}
	}
	_ = ev.Reply(ext.BufferUpdateResult{Version: ext.Version(bs.buf.Version())})
}

// bufferDisposeRequest は、buffer/dispose を処理する。作った拡張機能のバッファを閉じる。タブならタブも閉じる（FR-64）。
//
// そのバッファが最後の client の最後のタブ（最後の窓）なら、閉じる前に名前の無い空のバッファをその client のタブにして移り、
// server と client を終わらせない（Vim の :bd で最後のバッファを消したときと同じ）。
// 拡張機能から本体を終わらせる経路を作らず、:q の E162 の確かめを通らずに未保存の変更を失わないためである
// （PR #382 の再レビューの必須。git 連携の拡張機能が、左のペインを閉じた後に右の比べる元の版を閉じた）。
// 最後の client でなければ、:q で最後のタブを閉じたのと同じくその client を終える（見比べのペインを閉じるのに使う）。
//
// req: FR-64
func (e *Editor) bufferDisposeRequest(ev *exthost.BufferDisposeRequest) {
	bs, err := e.createdBy(ev.Extension, ev.Params.Buffer)
	if err != nil {
		_ = ev.ReplyError(err)
		return
	}
	if o := bs.view.owner; o != nil && len(e.clients) == 1 && e.clients[0] == o && len(o.tabs) == 1 {
		e.withView(o, func(e session) { e.enter(e.newUnnamedBuffer("")) })
	}
	e.closeBufferState(bs)
	_ = ev.Reply()
}

// discardCreated は、bs が拡張機能 extID の buffer/create で作ったバッファで、まだどのタブでもなければ閉じる（FR-64）。
// nil か、他の拡張機能が作ったバッファなら何もしない（diff/start に他の拡張機能のバッファを渡しても、そのバッファは閉じない）。
//
// req: FR-64
func (e *Editor) discardCreated(bs *bufferState, extID string) {
	if bs != nil && extID != "" && bs.creator == extID && bs.view.owner == nil && slices.Contains(e.bufs, bs) {
		e.closeBufferState(bs)
	}
}

// diffStartRequest は、diff/start を処理する。始められなければ、まだタブでない作ったバッファを閉じ、画面に出せる日本語の誤りで応答する。
// Wait（#447）でペインを分割したときは、ここでは応答せず、分割が戻り、新しい client が繋いで見比べが始まってから応答する
// （diffPending.reply。始まらなければ誤りで応答する）。
//
// req: FR-99, FR-317
func (e *Editor) diffStartRequest(ev *exthost.DiffStartRequest) {
	var reply func(error)
	if ev.Params.Wait {
		reply = func(err error) {
			if err != nil {
				_ = ev.ReplyError(err)
				return
			}
			_ = ev.Reply(ext.DiffStartResult{Split: true})
		}
	}
	res, err := e.diffStart(ev.Extension, ev.Params, reply)
	if err != nil {
		e.discardCreated(e.findBuffer(ev.Params.A), ev.Extension)
		e.discardCreated(e.findBuffer(ev.Params.B), ev.Extension)
		_ = ev.ReplyError(err)
		return
	}
	if res.Split && reply != nil {
		return
	}
	_ = ev.Reply(res)
}

// errNoTab は、diff/start の 2 つのバッファのどちらもタブでないことを表す。
var errNoTab = errors.New("見比べる 2 つのバッファのどちらもタブではありません")

// diffStart は、diff/start の params の 2 つのバッファの見比べを始める（ext.DiffStartParams の doc の場合分け）。
//
// req: FR-99
// extID は diff/start を送った拡張機能で、待ちを捨てるときに閉じてよいのは、その拡張機能が作ったバッファだけである。
// reply は、分割するときに、見比べが始まった（nil）か始まらなかった（誤り）かを後から知らせる関数である（p.Wait。#447）。
// nil なら知らせない。分割しないとき（その場で始めた、誤り）は呼ばない。
func (e *Editor) diffStart(extID string, p ext.DiffStartParams, reply func(error)) (ext.DiffStartResult, error) {
	a, b := e.findBuffer(p.A), e.findBuffer(p.B)
	for i, bs := range []*bufferState{a, b} {
		id := []ext.BufferID{p.A, p.B}[i]
		if bs == nil {
			return ext.DiffStartResult{}, invalidParams("unknown buffer %d", id)
		}
		if bs.popup {
			return ext.DiffStartResult{}, invalidParams("buffer %d is a popup buffer", id)
		}
	}
	switch {
	case a.view.owner != nil && b.view.owner != nil:
		if a.view.owner == b.view.owner {
			return ext.DiffStartResult{}, fmt.Errorf("%s と %s は同じ client のタブです（見比べるには別の client のタブにしてください）", e.bufferName(a), e.bufferName(b))
		}
		e.startDiff(a.view, b.view)
		switch {
		case e.isDiffPane(a.view.owner, b.view.owner, true):
			e.showDiffTab(a.view)
		case e.isDiffPane(b.view.owner, a.view.owner, false):
			e.showDiffTab(b.view)
		}
		return ext.DiffStartResult{}, nil
	case a.view.owner == nil && b.view.owner == nil:
		return ext.DiffStartResult{}, errNoTab
	}
	from, other, swap := a, b, false
	if a.view.owner == nil {
		from, other, swap = b, a, true
	}
	c := from.view.owner
	if pane := e.reusableDiffPane(c, swap); pane != nil {
		e.diffReuse(pane, from.view, other.view, swap)
		return ext.DiffStartResult{}, nil
	}
	if err := e.splitForDiff(c, "", &diffPending{from: from, buf: other, swap: swap, ext: extID, reply: reply}); err != nil {
		return ext.DiffStartResult{}, err
	}
	text := fmt.Sprintf("%s を別のペインで開いて見比べます", e.bufferName(other))
	e.withView(c, func(e session) { e.showLaterMessage(infoMessage(text)) })
	return ext.DiffStartResult{Split: true}, nil
}

// isDiffPane は、c が、client o のペインを diff/start で分割して起動した client（clientView.origin）で、分割した側（left が真なら左、
// 偽なら右）が同じで、終わる途中でないかを返す。利用者が :tab.split と :diffsplit で起動した client は origin が nil なので、偽を返す。
func (e *Editor) isDiffPane(c, o *clientView, left bool) bool {
	return c.origin != nil && c.origin == o && c.originLeft == left && e.sendable(c)
}

// reusableDiffPane は、client o のタブとの見比べに、分割せずに使い回せるペインの client（isDiffPane）を返す。無ければ nil を返す。
// シェルの背面で止まっている client は、画面に出ていないので使い回さない。
// 見比べの組に入っているタブが 1 つでもある client も使い回さない。その見比べを裏に隠すと、右のペインで前のファイルへ戻ったときに、
// 左右のペインに別々の見比べの片側が出るためである。
// 2 つ以上あれば、最後に繋いだものを返す。
//
// req: FR-509
func (e *Editor) reusableDiffPane(o *clientView, left bool) *clientView {
	inDiff := func(bs *bufView) bool { s, _ := e.diffOf(bs.bufferState); return s != nil }
	for _, c := range slices.Backward(e.clients) {
		if e.isDiffPane(c, o, left) && c.suspendID == 0 && !slices.ContainsFunc(c.tabs, inDiff) {
			return c
		}
	}
	return nil
}

// diffReuse は、前の diff/start で分割したペインの client c（reusableDiffPane）に、どのタブでもないバッファ other をタブとして足し、
// タブ from との見比べを始める。swap は、other が見比べの左の側（diff.A）であることを表す。c が既に持っているタブは閉じず、中身も変えない。
// 端末多重化ソフトのフォーカスは動かさない。操作中の client は、分割したとき（diffAttached）と同じく from の client にし、
// キーを打つ前の editor/state がファイルのバッファを返すようにする。
//
// req: FR-509
func (e *Editor) diffReuse(c *clientView, from, other *bufView, swap bool) {
	e.withView(c, func(e session) { e.addTab(other) })
	if swap {
		e.startDiff(other, from)
	} else {
		e.startDiff(from, other)
	}
	e.showDiffTab(other)
	e.useClient(from.owner)
}

// showDiffTab は、見比べを始めたタブ bs を、その client のカーソルのあるタブにする。
// その client が入力の途中か、キーの処理を止めて待っているなら、続くキーが bs のコマンドにならないよう、タブを替えずに知らせるだけにする
// （showSent と同じ扱い）。届いてまだ処理していないキーがあるときも、そのキーは今のタブへ打たれたものなので替えない。
//
// req: FR-509
func (e *Editor) showDiffTab(bs *bufView) {
	c := bs.owner
	e.withView(c, func(e session) {
		switch {
		case e.tab() == bs:
		case e.viewIdle() && e.handOverBlocked() == "" && !e.keys.has(c):
			e.enter(bs)
		default:
			e.showLaterMessage(infoMessage(fmt.Sprintf("%s の見比べを始めました（入力の途中なのでタブは替えません）", e.bufferName(bs.bufferState))))
		}
	})
}

// diffPutBlocked は、タブ bs から見比べの相手 other へ差分を送る操作（diff-put。既定のキーは dp）を断るなら、画面に出す誤りを返す。
// 断るのは、bs の client が diff/start で分割して起動したもの（clientView.diffSplit。元の client が終わった後も含む）で、
// 利用者が開いた、見比べの組に入っていないタブ（メモなど。空でも保存済みでもよい）を持つときである。
// 拡張機能が buffer/create で作ったバッファ（bufferState.creator）のタブは、見比べを終えた前の版などで、利用者が文を打つ先ではないので数えない。
// showDiffTab がカーソルのあるタブを版へ替えるので、利用者がメモのつもりで打った文の中の dp が、相手のファイルを書き換えうるためである。
// 誤りは command.ErrFailed を包まないので、メッセージの行に出て、マクロの再生を止める。
//
// Vim の dp は、窓が開いているほかのバッファによらず差分を送る。
//
// req: FR-510
func (e *Editor) diffPutBlocked(bs, other *bufView) error {
	c := bs.owner
	if c == nil || !c.diffSplit {
		return nil
	}
	if !slices.ContainsFunc(c.tabs, func(t *bufView) bool { s, _ := e.diffOf(t.bufferState); return s == nil && t.creator == "" }) {
		return nil
	}
	// 名前は最後に置く。割ったペインは狭く、長い名前を先に書くと、代わりの操作が画面からはみ出す。
	return fmt.Errorf("ほかのタブがあるので差分を送りません（do で取り込めます: %s のペイン）", e.bufferName(other.bufferState))
}

// diffDropStale は、繋ぐ client の印 token が diff/start の待ちのもので、待っているバッファが既に閉じたか別の client のタブなら、
// 待ちを捨てる（dropPending が印を覚えるので、attach がその client を断る）。attach が client を足す前に呼び、
// 繋いでいる途中で待ちを捨てる経路でも、空のタブの client を残さない（#448 のレビューの推奨 3。#446）。
//
// req: FR-318
func (e *Editor) diffDropStale(token string) {
	p := e.diff.pending
	if p == nil || p.buf == nil || token == "" || token != p.token {
		return
	}
	if p.buf.view.owner != nil || !slices.Contains(e.bufs, p.buf) {
		e.dropPending(p)
	}
}

// diffAdopt は、繋ぐ client（読み込んでいる client）が、diff/start で分割したペインの client（印 token が待ちのものと同じ）なら、
// 待っているバッファをその client のタブにする。attach が startClient の前に呼ぶので、名前の無い空のタブは作られない。
func (e *Editor) diffAdopt(token string) {
	p := e.diff.pending
	if p == nil || p.buf == nil || token == "" || token != p.token {
		return
	}
	if p.buf.view.owner != nil || !slices.Contains(e.bufs, p.buf) {
		e.dropPending(p)
		return
	}
	e.enter(p.buf.view)
}
