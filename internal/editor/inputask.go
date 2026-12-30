package editor

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/internal/buffer"
	"github.com/piplupflipper/vi-imitation/internal/command/target"
	"github.com/piplupflipper/vi-imitation/internal/editcmd"
	"github.com/piplupflipper/vi-imitation/internal/exthost"
	"github.com/piplupflipper/vi-imitation/internal/ui"
)

// 拡張機能の問いの列（Editor.extAsk の choices）と、1 行の入力を聞く問い（input/ask。基本設計 1.4 の「1 行の入力を聞くリクエスト」。FR-275）。
//
// choice/ask と input/ask は 1 本の列に届いた順に並べ、先頭の 1 つだけを、問いを出した client（asker）に出す。
// 問いを頼んだキーがペインの部品の client から来たなら、そのペインの画面に出す（questionPane）。
// 問いの間は、問いを出した client のキーと貼り付けをすべて問いへの答えにし、キーマップを通さず、command.State へも渡さない。
// このため答えのキーは、マクロにもドットリピートにも記録されない（choice/ask と同じ）。
// 他の client のキーは、確認の問いと同じく答えるまで待たせる（keyAllowed）。
// 問いを出した拡張機能が再起動するか問いを取り消したら、その問いの Done が閉じるので、列から外して取り下げる（activeChoice）。
// 取り下げたことはメッセージの行に知らせ、問いに向けて打ち続けたキーを編集のコマンドにしない（noteWithdrawn）。
// 利用者の応答を待つので、キー入力ごとの問い合わせの期限（FR-17）は当てない（応答の期限は exthost が持たない）。

// editorExtAsk は、拡張機能の問い（choice/ask と input/ask）の状態のうち、本体の全体で 1 つだけ持つものである（Editor.extAsk）。
// 問いを出している client は、本体の確認の問い（Editor.confirm と Editor.prompt）と共用の Editor.asker が、
// 取り下げの後にキーを捨てている途中の状態は、client ごとの clientView.withdrawn が持つ。
// 2 つのチャネル（gone と gapEnd）は New が作り、後から替えない。チャネルへ送るのは別の goroutine（watchQuestion と、startAskGap の
// タイマー）で、受けるのはイベントループである。ほかのフィールドを読み書きするのは、イベントループの goroutine だけである。
type editorExtAsk struct {
	// choices は、拡張機能の問い（choice/ask と input/ask。FR-275）の 1 本の列である。先頭の 1 つだけを出し、残りは届いた順に待たせる。
	choices []*extQuestion
	// choiceDone は、続けて届いた問い（choices が空になるまでの一続き）のうち、答えたか取り下げられた問いの数である。
	// 表示中の問いが何件目か（choiceDone+1）を出すのに使い、choices が空になったら 0 に戻す（#151）。
	choiceDone int
	// choiceNote は、表示中の問いの上に出す知らせ（前の問いへの答え、捨てたキーの数）である。空なら出さない（#151）。
	choiceNote string
	// choiceDropped は、表示中の問いに対して、答えにならずに捨てたキーと貼り付けの数である。答えるたびに 0 に戻す（#151）。
	choiceDropped int
	// gone は、拡張機能の問いの Done が閉じたことを、イベントループへ知らせる（watchQuestion。容量は 1）。
	// 拡張機能が問いを取り下げた時点で、問いを画面から消して知らせるために使う（PR #411 の再レビューの推奨 2）。
	gone chan struct{}
	// withdrawWindow は、テストが替える、問いの取り下げの後と、窓が出なかった後にキーを捨てる間（clientView.withdrawn）である。
	// 0 なら withdrawnDiscardWindow を使う。
	withdrawWindow time.Duration
	// gap は、拡張機能の問いに答えた後、次の問いが届くのを待って、利用者のキーを列に取っておいている間の状態である。
	// nil なら取っておいていない（keyAllowed。#420）。
	gap *askGap
	// gapWindow は、テストが替える、問いに答えた後にキーを取っておく間である。0 なら askGapDefault を使う。
	gapWindow time.Duration
	// gapEnd は、取っておく間が過ぎたことを、イベントループへ知らせる（endAskGap。容量は 1）。
	gapEnd chan *askGap
}

// extQuestion は、拡張機能の問いの列の 1 件である。choice と input のどちらか一方だけを持つ。
type extQuestion struct {
	choice *exthost.ChoiceAskRequest
	input  *exthost.InputAskRequest
	// text は、input/ask の入力の今の中身である。初めは params の default である。
	text string
	// cursor は、input/ask の入力のカーソルのバイトの位置である（0 から len(text)）。初めは中身の末尾である。
	cursor int
	// pane は、問いを頼んだキーが来たペインの部品である。nil なら問いを出した client の画面に出す（questionPane）。
	pane *floatState
	// typed は、利用者がこの入力の問いにキーか貼り付けを 1 つでも打ったかである。取り下げの後のキーを捨てるかを決めるのに使う
	// （noteWithdrawn）。
	typed bool
	// ext は、問いを出した拡張機能である（startAskGap）。
	ext string
	// done は、テストが替える、Done の中身である。nil ならリクエストの Done を使う。確かめの途中で閉じる問いを作るのに使う。
	done func() <-chan struct{}
}

// Done は、問いのリクエストが取り消されたか、拡張機能の接続が閉じたか、応答した後に閉じるチャネルを返す（request）。
func (q *extQuestion) Done() <-chan struct{} {
	if q.done != nil {
		return q.done()
	}
	if q.input != nil {
		return q.input.Done()
	}
	return q.choice.Done()
}

// ReplyError は、拡張機能へ失敗の応答を返す（request）。
func (q *extQuestion) ReplyError(err error) error {
	if q.input != nil {
		return q.input.ReplyError(err)
	}
	return q.choice.ReplyError(err)
}

// cancel は、問いを取り消したことを拡張機能へ返す。拡張機能が先に取り下げていれば届かない。
func (q *extQuestion) cancel() {
	if q.input != nil {
		_ = q.input.Reply(ext.InputAskResult{Cancelled: true})
		return
	}
	_ = q.choice.Reply(ext.ChoiceAskResult{Cancelled: true})
}

// title は、問いの文である。
func (q *extQuestion) title() string {
	if q.input != nil {
		return q.input.Params.Title
	}
	return q.choice.Params.Title
}

// enqueueQuestion は、拡張機能 extID から届いた問い q を列の末尾に足す。
// 問いを出していなければ、問いはその拡張機能へ問い合わせを始めた client に出す（基本設計 1.2。extView）。
// その問い合わせがペインの部品の client のキーから始まったなら、そのペインを覚えておき、ペインの画面に出す（questionPane）。
//
// 入力の行を開くと宣言したコマンドの問いなら、コマンドを実行した client に出し、待つ間に残したキーを答えにする（windowinput.go。FR-529）。
func (e *Editor) enqueueQuestion(extID string, q *extQuestion) {
	w := e.askedQuestion(extID, q)
	if e.refuseQuestion(w, q) {
		return
	}
	// 前の問いが取り下げられた直後は、asker がその問いの client のまま残っている（syncAsker はまだ呼ばれていない）ので、決め直す。
	// 2 回確かめると、その間に取り下げられた問いの client へ q を出すので、1 回だけ確かめる（PR #1108）。
	first := e.activeChoice() == nil
	if first && !e.asking() {
		e.asker = e.extView(extID)
		if w != nil {
			e.asker = w.c
		}
		asker := e.asker
		e.passOthers(asker)
		if asker != nil && !asker.attached() {
			q.cancel()
			return
		}
		e.asker = asker
	}
	mine := w != nil && w.c == e.asker && w.c.windowWait == w
	if g := e.extAsk.gap; first && !mine && (g == nil || g.ext != extID) {
		// 窓を待つ間に打ったキーを、この問いの答えにしない（windowwait.go）。前の問いに答えた後に取っておいたキーは、この問いに渡す。
		e.dropKeysForQuestion(e.asker)
	}
	q.cursor = len(q.text)
	q.pane = e.extPane[extID]
	q.ext = extID
	if c := cmp.Or(e.asker, e.op); c != nil {
		c.withdrawn = nil // 問いを出す client のキーは、この問いの答えになる
	}
	e.extAsk.choices = append(e.extAsk.choices, q)
	// 前の問いに答えた後に取っておいたキーは、この問いの入力にする（startAskGap。#420）。
	e.stopAskGap()
	if w != nil {
		e.questionOpened(w, q)
	}
	go e.watchQuestion(q)
}

// watchQuestion は、問い q の Done が閉じたら（答えたか、拡張機能が取り下げたか、接続が閉じた）、イベントループを起こす。
// 起こされたイベントループは activeChoice で取り下げに気づき、知らせてから描き直す。キーを待たずに問いを画面から消すためである
// （PR #411 の再レビューの推奨 2）。答えた問いで起こしても、activeChoice は何もしない。
func (e *Editor) watchQuestion(q *extQuestion) {
	defer e.recoverPanic()
	select {
	case <-q.Done():
		select {
		case e.extAsk.gone <- struct{}{}:
		default: // 既に知らせてある
		}
	case <-e.finished:
	}
}

// notePane は、拡張機能 extID へのいまの問い合わせか知らせが、ペインの部品 p（nil なら、ペインの部品の client のキーでない）から
// 始まったことを覚える。端末多重化ソフトのペインに描く部品（remote）でなければ覚えない（その部品は元の client の画面の中にあるため）。
func (e *Editor) notePane(extID string, p *floatState) {
	if p != nil && p.pane && p.remote != nil {
		e.extPane[extID] = p
		return
	}
	delete(e.extPane, extID)
}

// questionPane は、表示中の問いを出すペインの部品を返す。問いを頼んだペインが無いか、閉じたか、その部品の client が終わっていれば、
// nil（問いを出した client の画面に出す）を返す。イベントループの goroutine で呼ぶ。
// オーナーの nvim の vim.fn.input の問いが、利用者がいまいる画面（窓）の下に出るのに合わせた（PR #411 のレビューの裁定要 1）。
func (e *Editor) questionPane() *floatState {
	q := e.activeChoice()
	if q == nil || q.pane == nil || q.pane.remote == nil {
		return nil
	}
	c := e.asker
	if c == nil {
		c = e.op
	}
	if c == nil || !slices.Contains(e.viewOf(c).panes, q.pane) {
		return nil
	}
	return q.pane
}

// withdrawnQuestion は、拡張機能が取り下げた問いの後に捨てるキーの扱いである（noteWithdrawn）。問いを出していた client に置き
// （clientView.withdrawn）、その client のキーだけを捨てる。
// 拡張機能の窓を待つのを、何も出せずに終えた後のキーも、同じ扱いで捨てる（windowwait.go の dropForWindow）。
type withdrawnQuestion struct {
	// input は、取り下げた問いが 1 行の入力の問いか（窓を待っていたか）である。真なら <Esc> か <CR> までのキーを、
	// 偽（選択肢の問い）なら答えになるキー（番号と <Esc>）を 1 つだけ捨てる。
	input bool
	// window は、窓を待っていたときの、窓を頼んだ拡張機能である。問いなら空である。その窓が後から開いたら、捨てるのをやめる（windowOpened）。
	window string
	// wait は、窓を待っていたときの待ちである。問いなら nil である。窓に向けたキーだけを捨て、ほかの部品の client のキーは捨てない
	// （discards）。
	wait *windowWait
	// from は、閉じた部品の client で打ったキーを捨てたときの、その部品である（dropClosedInput）。ほかでは nil である。
	// 続けて打ったキーのうち、元の client の端末で受けたものだけを捨てる（discards）。
	from *floatState
	// until は、キーを捨てる期限である。取り下げの時点から withdrawnDiscardWindow の後で、それより後に処理するキーは捨てない。
	until time.Time
	// notice は、取り下げの知らせである。キーを捨てるたびにメッセージの行に出し直す（拡張機能の異常終了の知らせなど、
	// 後から届いたメッセージに上書きされていても、キーを捨てている理由が見えるようにするため）。
	notice string
	// done は、<Esc> か <CR> を捨てて、捨てるのを終えたときの知らせである。
	done string
}

// withdrawnDiscardWindow は、拡張機能が問いを取り下げた後に、問いに向けて打ち続けたキーとみなして捨てる間である（仮）。
// 打ち続けている途中の取り下げだけを守り、取り下げから時間が経った後のふつうの操作（dd、@a）は捨てない
// （PR #411 の再レビューの推奨 1 へのオーケストレータの決め）。
const withdrawnDiscardWindow = time.Second

// noteWithdrawn は、表示中の問い q を拡張機能が取り下げた（Done が閉じた）ことを、問いを出していた client に知らせる（activeChoice から呼ぶ）。
// 待たせている問いが無く、入力の問いなら利用者がそこへ何かを打っていれば（選択肢の問いならいつでも）、問いを出していた client が
// 取り下げから withdrawnDiscardWindow の間に打つキーを捨てる（discardAfterWithdrawn）。
// 入力の問いに式やパスを続けて打っている途中で取り下げられると、残りの文字がノーマルモードのコマンドになってバッファを
// 書き換えるためである（PR #411 のレビューの必須 1）。
//
// req: FR-275
func (e *Editor) noteWithdrawn(q *extQuestion) {
	title := strings.TrimSpace(q.title())
	c := cmp.Or(e.asker, e.op, e.view)
	// 描画は client を順に読み込む間にも activeChoice を呼ぶので、読み込んでいる client が問いを出した client とは限らない（PR #1108）。
	v := e.viewOf(c)
	if len(e.extAsk.choices) > 0 || (q.input != nil && !q.typed) {
		v.message = warnMessage(fmt.Sprintf("問い「%s」は拡張機能が取り下げました", title))
		return
	}
	what := "直後に打った番号か <Esc> は捨てます"
	if q.input != nil {
		what = "直後に打ったキーは、<Esc> か <CR> まで捨てます"
	}
	notice := fmt.Sprintf("問い「%s」は拡張機能が取り下げました（%s）", title, what)
	if c != nil {
		e.discardKeys(c, &withdrawnQuestion{input: q.input != nil, notice: notice, done: "取り下げた問いに向けて打ったキーを捨てました"})
	}
	v.message = warnMessage(notice)
}

// discardKeys は、client c が withdrawnDiscardWindow の間に打つキーを、w のとおりに捨て始める（discardAfterWithdrawn）。
func (e *Editor) discardKeys(c *clientView, w *withdrawnQuestion) {
	window := withdrawnDiscardWindow
	if e.extAsk.withdrawWindow > 0 {
		window = e.extAsk.withdrawWindow
	}
	w.until = time.Now().Add(window)
	c.withdrawn = w
}

// discardAfterWithdrawn は、取り下げた問いか、出なかった窓に向けて打ったキー k を捨てるかを決め、捨てるなら true を返す（handleKey から呼ぶ）。
// 操作中の client が捨てている途中なら、捨て始めてから withdrawnDiscardWindow の間に処理する、マウスでないキーだけを捨てる。
// 入力の問いと窓なら <Esc> か <CR> まで（そのキーも含めて）、選択肢の問いなら答えになるキー（1〜9 と <Esc>）を 1 つだけ捨てる。
// 選択肢の問いの後にほかのキーが来たら、捨てるのをやめてそのキーを処理する。マウスの出来事は処理し、捨てるのは続ける。
func (e *Editor) discardAfterWithdrawn(k editcmd.Key) bool {
	c := e.op
	w := c.withdrawn
	if w == nil {
		return false
	}
	if time.Now().After(w.until) {
		c.withdrawn = nil
		return false
	}
	if k.IsMouse() || !w.discards(e.input) {
		return false
	}
	if !w.input {
		c.withdrawn = nil
		return k == editcmd.Esc || (k.Plain() && k.Rune >= '1' && k.Rune <= '9')
	}
	if k == editcmd.Esc || k == editcmd.Special(editcmd.CodeEnter) {
		c.withdrawn = nil
		e.message = infoMessage(w.done)
		return true
	}
	e.message = warnMessage(w.notice)
	return true
}

// discards は、処理している入力 in が、捨てる対象の端末で受けたものかを返す。
func (w *withdrawnQuestion) discards(in keyInput) bool {
	if w.from != nil {
		return in.comp == nil
	}
	return w.wait == nil || w.wait.dest(in) != destStay
}

// askGap は、拡張機能の問いに答えた直後か、拡張機能の一覧と木の項目を選んだ直後の、次の問いを待つ間である（startAskGap）。
type askGap struct {
	// c は、答えた（選んだ）client である。この client のキーだけを取っておき、外れたら取っておくのをやめる（keyAllowed）。
	c *clientView
	// ext は、答えた問いを出した（選んだ項目の部品を開いた）拡張機能である。この拡張機能がファイルかペインを開いたら
	// （editor/open、pane/open）、次は問いでないので、間を終えて取っておいたキーを処理する（extOpened）。
	ext string
	// timer は、取っておく間が過ぎたことを gapEnd へ送るタイマーである。間の途中で次の問いが届いたら止める。
	timer *time.Timer
}

// askGapDefault は、拡張機能の問いに答えた後に、次の問いを待ってキーを取っておく間である（仮。#420）。
// 拡張機能が答えを受け取ってから次の問いを出すまでの往復（PR #422 のレビューで、画面に出るまでを含めて 4 ms 未満）に
// 十分な余裕を持たせた。取っておくのは答えの時点で列にキーが残っていたとき（先打ちと貼り付け）だけなので、
// 手で打つキーはこの間に遅れない。
const askGapDefault = 300 * time.Millisecond

// startAskGap は、拡張機能 extID の問いに答えた（取り消しでない）か、extID の一覧と木の項目を選んだ（view/select を送った）
// キーの処理の中で呼ぶ。待たせている問いが無く、操作中の client のまだ処理していないキーか貼り付けが列に残っていれば（先打ち、
// 括弧付きでない複数行の貼り付け、tmux send-keys）、次の問いが届くか askGapDefault が過ぎるまで、その client のキーと貼り付けを
// 処理せずに列に取っておく（keyAllowed）。
// 拡張機能は前の問いの答え（選んだ項目）を受け取ってから次の問いを送る（DAP の拡張機能の構成の一覧と inputs、
// opencode の権限の問い）ので、その往復の間に処理したキーは、次の問いへのつもりで打ったキーでも、ノーマルモードのコマンドとして
// バッファを書き換える（PR #418 のレビューの推奨 1、PR #422 のレビューの推奨 2）。
// 次の問いが届いたら、取っておいたキーをその問いの入力にする（enqueueQuestion）。extID がファイルかペインを開いたら（extOpened）、
// 間が過ぎたら（endAskGap）、取っておいたキーをふつうのキーとして順に処理する。問いが 1 つだけだったときと、ファイラで選んだ
// ときに、選んだ直後に始めた編集を捨てないためである。
// 列が空なら（手で 1 つずつ打つキー）、取っておかない。手で打つキーの間隔は往復より長く、次の問いが先に届くので、
// 遅らせる理由が無いためである（PR #422 のレビューの裁定要 1 への決め）。
// ほかの client のキーは取っておかない（同じく推奨 1）。
//
// req: FR-308
func (e *Editor) startAskGap(extID string) {
	if len(e.extAsk.choices) > 0 {
		return // 次の問いを待たせているので、そのまま出す
	}
	e.stopAskGap()
	c := e.op
	if c == nil || !e.keys.has(c) {
		return
	}
	window := askGapDefault
	if e.extAsk.gapWindow > 0 {
		window = e.extAsk.gapWindow
	}
	g := &askGap{c: c, ext: extID}
	stop := e.stop
	g.timer = time.AfterFunc(window, func() {
		defer e.recoverPanic()
		select {
		case e.extAsk.gapEnd <- g:
		case <-stop:
		}
	})
	e.extAsk.gap = g
}

// endAskGap は、取っておく間 g が過ぎたときに（gapEnd）、取っておくのをやめ、取っておいたキーの処理を始める。
// 既に次の問いが届いて終えた間なら、何もしない。
//
// req: FR-308
func (e *Editor) endAskGap(g *askGap) {
	if e.extAsk.gap != g {
		return
	}
	e.stopAskGap()
}

// extOpened は、拡張機能 extID がファイルかペインを開くリクエスト（editor/open、pane/open）を送ってきたときに呼ぶ。
// 取っておいている間がその拡張機能のものなら、次は問いでないので間を終え、取っておいたキーをふつうのキーとして処理する。
// ファイラで選んだ直後に打ったキーを、開いたファイルへ間を待たずに渡すためである。
//
// req: FR-308
func (e *Editor) extOpened(extID string) {
	if g := e.extAsk.gap; g != nil && g.ext == extID {
		e.stopAskGap()
	}
}

// stopAskGap は、取っておく間を終え、列に残したキーがあればイベントループに処理させる。間でなければ何もしない。
// 取っておいている間の keyAllowed は偽を返すので、popFor は列のキーを取り出さず、知らせ直しもしない。ここで知らせ直す。
func (e *Editor) stopAskGap() {
	g := e.extAsk.gap
	if g == nil {
		return
	}
	g.timer.Stop()
	e.extAsk.gap = nil
	if !e.keys.empty() {
		signal(e.keys.ready)
	}
}

// inputKey は、表示中の 1 行の入力の問いへのキーを処理する（FR-275）。
//
// 文字はカーソルの位置に入れ、<Tab> はタブ文字として入れる（補完はしない）。ここまでと <BS> は : のコマンドラインと同じである。
// <BS> と <Del> は、カーソルの前と後の 1 文字を、結合文字ごと消す（Vim 9.1 のコマンドラインの既定と同じ）。
// <C-w> はカーソルの前の単語を、<C-u> はカーソルの前のすべてを消す（インサートモードのものに合わせた）。
// <C-w> の単語の区切りは、インサートモードの <C-w>（insert.delete-prev-word）と同じく、ノーマルモードの b と同じ区切りにする。: とは全角空白の扱いが違う。
// <Left>、<Right> で 1 文字ずつ、<Home>、<End> で中身の先頭と末尾へカーソルを動かす（既定値の途中を直すため。PR #411 の裁定要 2）。
// 中身が空でも <BS> で取り消さない（: と違う。空の答えを返せるようにするため。基本設計 1.4）。
// <CR> で中身を確定し、<Esc> と <C-c>（handleKey が <Esc> に替える）で取り消す。
// ほかの修飾キー付きのキーと特殊キーは、何もしない（捨てた数は出さない）。
//
// req: FR-275
func (e *Editor) inputKey(k editcmd.Key) {
	q := e.extAsk.choices[0]
	q.typed = true
	switch {
	case k == editcmd.Esc:
		_ = q.input.Reply(ext.InputAskResult{Cancelled: true})
		e.answered(e.questionName() + "を取り消しました")
	case k == editcmd.Special(editcmd.CodeEnter):
		_ = q.input.Reply(ext.InputAskResult{Value: q.text})
		if q.text == "" {
			e.answered(e.questionName() + "に空の文字列で答えました")
		} else {
			e.answered(fmt.Sprintf("%sに「%s」と答えました", e.questionName(), q.text))
		}
		e.startAskGap(q.ext)
	case k == editcmd.Special(editcmd.CodeBackspace):
		q.deleteTo(prevCharStart(q.text, q.cursor))
	case k == editcmd.Special(editcmd.CodeDelete):
		q.deleteTo(nextCharEnd(q.text, q.cursor))
	case k == editcmd.Key{Code: editcmd.CodeRune, Rune: 'w', Mod: editcmd.ModCtrl}:
		q.deleteTo(prevWordStart(q.text[:q.cursor]))
	case k == editcmd.Key{Code: editcmd.CodeRune, Rune: 'u', Mod: editcmd.ModCtrl}:
		q.deleteTo(0)
	case k == editcmd.Special(editcmd.CodeLeft):
		q.cursor = prevCharStart(q.text, q.cursor)
	case k == editcmd.Special(editcmd.CodeRight):
		q.cursor = nextCharEnd(q.text, q.cursor)
	case k == editcmd.Special(editcmd.CodeHome):
		q.cursor = 0
	case k == editcmd.Special(editcmd.CodeEnd):
		q.cursor = len(q.text)
	case k == editcmd.Special(editcmd.CodeTab):
		q.insert("\t")
	case k.Plain():
		q.insert(string(k.Rune))
	}
}

// insert は、入力のカーソルの位置に s を入れ、カーソルを s の後へ動かす。
func (q *extQuestion) insert(s string) {
	q.text = q.text[:q.cursor] + s + q.text[q.cursor:]
	q.cursor += len(s)
}

// deleteTo は、入力のカーソルと at の間を消し、カーソルを消した範囲の始まりに置く。
func (q *extQuestion) deleteTo(at int) {
	from, to := min(at, q.cursor), max(at, q.cursor)
	q.text = q.text[:from] + q.text[to:]
	q.cursor = from
}

// isComposing は、r が前の文字に重ねて描く結合文字かを返す（Vim の utf_iscomposing に当たる。一般カテゴリーの Mn、Mc、Me）。
func isComposing(r rune) bool {
	return unicode.In(r, unicode.Mn, unicode.Mc, unicode.Me)
}

// prevCharStart は、text の at の前の 1 文字（後に続く結合文字を含む）の始まりのバイトの位置を返す。先頭なら 0 を返す。
func prevCharStart(text string, at int) int {
	for at > 0 {
		r, size := utf8.DecodeLastRuneInString(text[:at])
		at -= size
		if !isComposing(r) {
			break
		}
	}
	return at
}

// nextCharEnd は、text の at からの 1 文字（後に続く結合文字を含む）の終わりのバイトの位置を返す。末尾なら at のまま返す。
func nextCharEnd(text string, at int) int {
	if at >= len(text) {
		return at
	}
	_, size := utf8.DecodeRuneInString(text[at:])
	at += size
	for at < len(text) {
		r, size := utf8.DecodeRuneInString(text[at:])
		if !isComposing(r) {
			break
		}
		at += size
	}
	return at
}

// inputPaste は、表示中の 1 行の入力の問いへ、端末から貼り付けたテキストをカーソルの位置に入れる（FR-275）。
// 改行は空白にし、タブ文字の他の制御文字は捨てる（答えを 1 行に保つため。: の貼り付けと同じく制御文字は入れない）。
func (e *Editor) inputPaste(text string) {
	q := e.extAsk.choices[0]
	q.typed = true
	var b strings.Builder
	for _, r := range strings.ReplaceAll(text, "\r\n", "\n") {
		switch {
		case r == '\n' || r == '\r':
			b.WriteByte(' ')
		case r == '\t':
			b.WriteRune(r)
		case unicode.IsControl(r):
		default:
			b.WriteRune(r)
		}
	}
	q.insert(b.String())
}

// prevWordStart は、1 行の text の末尾にカーソルを置いて <C-w> を打ったときに消し始める位置（バイトの位置）を返す。
// インサートモードの <C-w>（command.State の prevWordStart）と同じく、ノーマルモードの b（word-prev）で戻る位置で、
// カーソルの前の空白を飛ばし、その前の単語の先頭まで戻る。
func prevWordStart(text string) int {
	if text == "" {
		return 0
	}
	f, ok := target.LookupMotion("word-prev")
	if !ok {
		return 0
	}
	// b はカーソルを文字の上に置くので、末尾に空白を 1 つ足してその上から戻る（空白は b が飛ばすので、戻る位置は変わらない）。
	c := buffer.Position{Byte: len(text)}
	res, err := f(buffer.New(text+" "), target.Request{Cursor: c, Count: 1})
	if err != nil || res.Pos.Line != 0 || res.Pos.Byte > len(text) {
		return 0
	}
	return res.Pos.Byte
}

// uiInput は、表示中の 1 行の入力の問いを描画の入力にする。何件目かと、前の問いへの答えと待たせている問いの数の知らせは、
// 選択肢の問い（uiChoice）と同じく添える（#151）。
func (e *Editor) uiInput() *ui.Input {
	q := e.extAsk.choices[0]
	return &ui.Input{
		Prompt: q.input.Params.Title,
		Text:   q.text,
		Cursor: q.cursor,
		Index:  e.questionIndex(),
		Note:   strings.Join(e.questionNotes(), "\n"),
	}
}
