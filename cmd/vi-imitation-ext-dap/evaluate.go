package main

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/ext/server"
	"github.com/piplupflipper/vi-imitation/internal/ui"
)

// この節は、止まっている間に式を評価して、値をカーソルの近くのポップアップに木で出す操作（debug.evaluate。FR-481、FR-482）である。
//
// 評価とポップアップは、1 回の操作ごとに 1 つの goroutine（valuePopup.run）が受け持つ。evaluate と variables の応答待ちは
// その goroutine で行うので、ext/server のメッセージを処理する goroutine も、続行とステップ実行の送信も、ペインの作り直し（pane.run）も
// 待たせない。木（varTree）はポップアップごとに持ち、ペインの区画の状態には触らない。
//
// 応答を待つ間に止まった状態が変わったら（続けた、フレームを選び直した）、値を出さない。開いた後に変わったら、ポップアップを閉じる
// （フォーカスを入れたポップアップの中からステップ実行したとき。フォーカスの無いポップアップは、次のキーで本体が閉じる）。

// evaluator は、評価を待っている操作と、開いている値のポップアップの一覧である。
type evaluator struct {
	d *debugger

	mu sync.Mutex
	// pending は、最後に頼まれた、まだポップアップを開いていない評価である。次の評価を頼まれたら取り消す（遅れて届いた前の値で、
	// 後から頼んだ値のポップアップを置き換えないため）。
	pending *valuePopup
	// open は、開いているポップアップの、部品の ID からの対応である。
	open map[ext.ViewID]*valuePopup
}

func newEvaluator(d *debugger) *evaluator {
	return &evaluator{d: d, open: map[ext.ViewID]*valuePopup{}}
}

// valuePopup は、1 回の評価と、その値のポップアップである。
type valuePopup struct {
	ev *evaluator
	// x は、評価するフレームを選んでいたセッションの写しである。
	x sessionSnap
	// expr は式、selected は、ビジュアルモードで選んだ式かである。
	expr     string
	selected bool
	// buffer と cursor は、操作を呼んだ位置である（moved）。
	buffer ext.BufferID
	cursor ext.Position
	// sync は、マクロかドットリピートの再生中かである。
	sync bool

	// ctx は、評価を取り消したか、ポップアップが閉じたら終わる。
	ctx    context.Context
	cancel context.CancelFunc

	mu     sync.Mutex
	events []popupEvent
	wake   chan struct{}

	// 以下は run の goroutine だけが触る。view は、開いたポップアップの部品の ID である。
	tree varTree
	root variable
	view ext.ViewID
}

// popupEvent は、値のポップアップに届いた知らせと、再生中のキー（view/keySync）の応答の関数（ほかでは nil）である。
type popupEvent struct {
	server.ViewEvent
	reply server.ViewKeyReply
}

// evaluate は、カーソルの位置か選んだ範囲の式を、今のセッションの選んでいるフレームで評価し、値をポップアップに出す
// （本体の操作 debug.evaluate）。式の取り出し方は expression にある。止まっていないとき、式が無いときは、request を送らずに知らせる
// （動いている間は evaluate を送らない。PR #423 の取り決め）。
// 受け付けたことだけを応答し、評価は別の goroutine で行う。再生中（sync）は、ポップアップを開くまで応答を遅らせ、評価に失敗したら
// 再生を止める（LSP の拡張機能の hover と同じ。FR-19）。
//
// req: FR-481, FR-482
func (d *debugger) evaluate(ctx context.Context, b *server.Buffer, p *ext.ProviderInvokeParams) (ext.ProviderInvokeResult, *waiter) {
	expr, err := expression(b, p)
	if errors.Is(err, errNoText) {
		return ext.ProviderInvokeResult{OK: false}, nil
	}
	if err != nil {
		return d.fail(err.Error())
	}
	ss, cur, _ := d.snapshot()
	x, found := current(ss, cur)
	switch {
	case !found:
		return d.fail("デバッグしていないので、式を評価できない")
	case !x.halted:
		return d.fail("動いている間は、式を評価できない（止まってから評価する）")
	case x.stopping:
		// 止まったばかりで、選んでいるフレームがまだ決まっていない。
		return d.fail("止まった位置を読んでいる途中なので、式を評価できない（もう一度打つ）")
	}
	v := &valuePopup{
		ev: d.eval, x: x, expr: expr, selected: p.Range != nil, buffer: p.Buffer, cursor: p.Cursor, sync: p.Sync, wake: make(chan struct{}, 1),
	}
	if p.Range != nil {
		v.cursor = p.Range.Start // 本体は、オペレーターの後のカーソルを範囲の始まりに置く
	}
	v.ctx, v.cancel = context.WithCancel(context.Background())
	d.eval.begin(v)
	if !p.Sync {
		go v.run(nil)
		return ok()
	}
	// 本体が待つのをやめた（<C-c>、期限）ら、評価をやめる。応答した後は、ctx が終わってもポップアップを保つ。
	stop := context.AfterFunc(ctx, v.cancel)
	w := newWaiter()
	go v.run(func(shown bool) {
		stop()
		w.resolve(ext.ProviderInvokeResult{OK: shown})
	})
	return ext.ProviderInvokeResult{}, w
}

// begin は、v を最後に頼まれた評価にし、まだ応答を待っている前の評価を取り消す。
func (ev *evaluator) begin(v *valuePopup) {
	ev.mu.Lock()
	defer ev.mu.Unlock()
	if ev.pending != nil {
		ev.pending.cancel()
	}
	ev.pending = v
}

// finish は、v を一覧から外して取り消し、開いていた部品の ID（開いていなければ 0）を返す。
func (ev *evaluator) finish(v *valuePopup) ext.ViewID {
	v.cancel()
	ev.mu.Lock()
	defer ev.mu.Unlock()
	if ev.pending == v {
		ev.pending = nil
	}
	for id, o := range ev.open {
		if o == v {
			delete(ev.open, id)
			return id
		}
	}
	return 0
}

// opened は、v が部品 id で開いたことを覚える。ext/server のループの上で、その部品の知らせより先に呼ばれる（server.OpenPopupThen）。
func (ev *evaluator) opened(v *valuePopup, id ext.ViewID) {
	ev.mu.Lock()
	defer ev.mu.Unlock()
	if ev.pending == v {
		ev.pending = nil
	}
	ev.open[id] = v
}

// onView は、部品の知らせ e が値のポップアップのものなら、その goroutine に渡して true を返す。ループの上で呼ばれるので待たない。
func (ev *evaluator) onView(e *server.ViewEvent) bool {
	ev.mu.Lock()
	defer ev.mu.Unlock()
	v := ev.open[e.View]
	if v == nil {
		return false
	}
	if e.Kind == server.ViewClosed {
		delete(ev.open, e.View)
		v.cancel()
		return true
	}
	v.mu.Lock()
	v.events = append(v.events, popupEvent{reply: e.Defer(), ViewEvent: *e})
	v.mu.Unlock()
	v.signal()
	return true
}

// genChanged は、どれかのセッションの止まった状態が変わったかもしれないことを、開いているポップアップに知らせる（stale を確かめさせる）。
// 待たない。debugger.mu を持ったまま呼んでよい（pane.markDirty から呼ぶ）。
func (ev *evaluator) genChanged() {
	ev.mu.Lock()
	defer ev.mu.Unlock()
	for _, v := range ev.open {
		v.signal()
	}
}

// stop は、評価とポップアップの処理をすべてやめる（拡張機能が終わるとき）。
func (ev *evaluator) stop() {
	ev.mu.Lock()
	defer ev.mu.Unlock()
	if ev.pending != nil {
		ev.pending.cancel()
	}
	for _, v := range ev.open {
		v.cancel()
	}
}

func (v *valuePopup) signal() {
	select {
	case v.wake <- struct{}{}:
	default:
	}
}

// stale は、評価を頼んだときの止まった状態が、もう今のものでないかを返す。
func (v *valuePopup) stale() bool { return v.x.s.gen.Load() != v.x.gen || v.x.s.ending.Load() }

// run は、式を評価してポップアップを開き、閉じるまで、利用者が開いた項目の子を読んで出す。
// shown が nil でなければ、ポップアップを開いたか、開かないと決まったときに 1 回呼ぶ。
func (v *valuePopup) run(shown func(bool)) {
	defer func() {
		if id := v.ev.finish(v); id != 0 {
			// 本体が閉じたのではない（止まった状態が変わったか、拡張機能が終わる）。
			_ = v.ev.d.srv.CloseView(id)
		}
		// 一覧から外した後は知らせが届かないので、処理しなかったキーの応答はここで終わる（応答しないと、本体の再生が期限まで待つ）。
		v.mu.Lock()
		defer v.mu.Unlock()
		for _, e := range v.events {
			if e.reply != nil {
				_ = e.reply(ext.ViewKeyResult{})
			}
		}
	}()
	isOpen := v.show()
	if shown != nil {
		shown(isOpen)
	}
	if !isOpen {
		return
	}
	for {
		if v.ctx.Err() != nil || v.stale() || !v.handleEvents() {
			return
		}
		select {
		case <-v.wake:
		case <-v.ctx.Done():
		}
	}
}

// evaluateContext は、エディタの側から評価する evaluate の context を返す。アダプターが supportsEvaluateForHovers を示せば hover、
// 示さなければ repl である（nvim-dap（コミット cfa2d58f4537aca6ca83e2de1a0d9f1491121264）の lua/dap/ui/widgets.lua の expression と同じ）。
func evaluateContext(s *session) string {
	if s.supports(func(c *capabilities) bool { return c.SupportsEvaluateForHovers }) {
		return "hover"
	}
	return "repl"
}

// show は、式を評価し、値のポップアップを開く。開いたかを返す。評価に失敗したら知らせる。
// 待つ間に、止まった状態が変わったか、次の評価を頼まれたら、何も知らせずにやめる（利用者が自分で次へ進んだため）。
func (v *valuePopup) show() bool {
	d := v.ev.d
	args := evaluateArguments{Expression: v.expr, Context: evaluateContext(v.x.s)}
	if v.x.hasFrame {
		f := v.x.frame
		args.FrameID = &f
	}
	ctx, cancel := context.WithTimeout(v.ctx, d.timeouts.request)
	defer cancel()
	var res evaluateResponse
	err := v.x.s.callGen(ctx, v.x.gen, "evaluate", args, &res)
	switch {
	case v.ctx.Err() != nil:
		return false
	case v.stale() || errors.Is(err, errStale):
		d.logf("evaluate %q: the stop changed before the response; dropped", v.expr)
		return false
	case err != nil:
		d.showError("式 " + shorten(v.expr, maxExprWidth) + " を評価できない: " + oneLine(strings.TrimSpace(adapterMessage(err))))
		return false
	}
	v.root = variable{
		Name: shorten(v.expr, maxExprWidth), Value: res.Result, Type: res.Type, EvaluateName: v.expr,
		VariablesReference: res.VariablesReference, IndexedVariables: res.IndexedVariables, NamedVariables: res.NamedVariables,
	}
	v.tree = varTree{expanded: map[string]bool{}, fullText: true, heldOnly: !isNamePath(v.expr), snap: v.x}
	v.tree.fresh(v.x)
	c, err := v.build()
	if err != nil || v.ctx.Err() != nil || v.moved(ctx) {
		return false
	}
	// 開くリクエストは途中で取り消さない（開いた部品の ID を受け取り、要らなければ run が閉じる）。
	octx, ocancel := d.pane.ctx()
	defer ocancel()
	opened, err := d.srv.OpenPopupThen(octx, ext.PopupOpenParams{Component: c, Placement: ext.PopupAtCursor}, func(id ext.ViewID) { v.ev.opened(v, id) })
	if err != nil {
		d.showError("値を出せない: " + err.Error())
		return false
	}
	v.view = opened.View
	return true
}

// moved は、評価を待つ間に、利用者が操作を呼んだ位置からカーソルを動かしたかを返す。動かしていれば、K のホバーと同じく、値は次のキーで
// 消えたものとして出さない。選んだ式では、本体がカーソルを範囲の始まりから寄せることがあるので、行だけを比べる。
// 再生中は、本体が応答を待っていてカーソルは動かない（editor/state は操作の前の位置を返す）ので、確かめない。
func (v *valuePopup) moved(ctx context.Context) bool {
	if v.sync {
		return false
	}
	st, err := v.ev.d.srv.EditorState(ctx)
	if err != nil {
		v.ev.d.logf("editor/state: %v", err)
		return false
	}
	return st.Buffer != v.buffer || st.Cursor.Line != v.cursor.Line || !v.selected && st.Cursor != v.cursor
}

// valueRootID は、値のポップアップの、式の項目の ID である。
const valueRootID = "value"

// build は、値の木を作る。式の項目は、子を持てば開いて出す。
func (v *valuePopup) build() (ext.ViewComponent, error) {
	v.tree.info = map[string]varInfo{valueRootID: {v: v.root}}
	item, err := v.ev.d.pane.variableItem(&v.tree, v.x, valueRootID, v.root, true)
	if err != nil {
		return ext.ViewComponent{}, err
	}
	return ext.ViewComponent{Kind: ext.ViewTree, Items: []ext.ViewItem{item}}, nil
}

// handleEvents は、届いた知らせを処理し、続けるかを返す。開いた項目の子は、読み終えたときにポップアップが閉じていれば送らず、
// 止まった状態が変わっていれば閉じる。子を読む間に開閉の知らせが届いていれば、それを当てて作り直してから送る（読む間に閉じ直した項目を、
// 開いた木で上書きして開かないため）。閉じた知らせでも木を送る。送った木と行き違いに閉じられた項目を、閉じた状態に戻すためである。
// K は、先に届いた開閉を木に当てた後に処理する（showFull）。
func (v *valuePopup) handleEvents() bool {
	var c ext.ViewComponent
	var shows []popupEvent
	defer func() {
		for _, e := range shows {
			v.showFull(e)
		}
	}()
	changed := false
	for {
		v.mu.Lock()
		events := v.events
		v.events = nil
		v.mu.Unlock()
		toggled := false
		for _, e := range events {
			switch {
			case e.Kind == server.ViewExpanded:
				v.tree.expanded[e.Item] = e.Expanded
				toggled = true
			case e.Kind == server.ViewKey && e.Key == keyShowValue:
				shows = append(shows, e)
			case e.reply != nil:
				_ = e.reply(ext.ViewKeyResult{})
			}
		}
		if !toggled {
			break
		}
		var err error
		c, err = v.build()
		if err != nil || v.ctx.Err() != nil || v.stale() {
			return false
		}
		changed = true
	}
	if !changed {
		return true
	}
	if err := v.ev.d.srv.UpdateView(ext.ViewUpdateParams{View: v.view, Component: c}); err != nil {
		v.ev.d.logf("view/update: %v", err)
	}
	return true
}

// showFull は、値のポップアップの中の K（知らせ e）で、カーソルの項目の値の全文を中央のポップアップに出す（pane.showValue）。
// 式が識別子を「.」と「?.」でつないだだけの形でなければ、式の項目も子の項目も、評価し直さずに、持っている値を出す（varTree.heldOnly）。
// 値を読むだけのキーで、items.push(1) のような式をもう一度実行しないためである。子の evaluateName には、元の式が入りうる。
// 本体のポップアップは 1 つなので、全文を開くと値のポップアップは閉じる。値を待つ間に値のポップアップが閉じたら、出さない。
//
// req: FR-501
func (v *valuePopup) showFull(e popupEvent) {
	ctx, cancel := context.WithTimeout(v.ctx, v.ev.d.timeouts.request)
	defer cancel()
	if ctx.Err() != nil || v.stale() {
		if e.reply != nil {
			_ = e.reply(ext.ViewKeyResult{})
		}
		return
	}
	v.ev.d.pane.showValue(ctx, &v.tree, e.Item, e.reply)
}

// この下は、1 行に出し切れない値の全文を、項目の下に折り返して出す処理である（varTree.fullText の木。値のポップアップだけが使う）。

const (
	// maxExprWidth は、式の項目と知らせに出す式の列数の上限である（仮）。利用者は自分で選んだ式を知っているので、値に場所を譲る。
	maxExprWidth = 40
	// valueRoom は、型を切ってでも値のために空ける列数の上限である（仮）。値がこれより短ければ、値の幅だけを空ける。
	valueRoom = 20
	// minTypeWidth と minValueWidth は、名前が長いときも残す、型と値の列数である（仮）。
	minTypeWidth  = 10
	minValueWidth = 10
	// textPage は、値の全文を一度に出す行の数である（仮）。残りは、開いたときに続きを出す more の項目にする。
	textPage = 1000
	// textID は、子を持つ変数の、値の全文の項目の ID の末尾である。
	textID = "\x1f!text"
)

// shorten は、s の改行を空白にし、width 列に収まらなければ、切って末尾に … を付ける。
func shorten(s string, width int) string {
	s = flatten(s)
	n := cutWidth(s, width)
	if n == len(s) {
		return s
	}
	return s[:cutWidth(s, width-1)] + "…"
}

// shortenHead は、shorten と違い、s が width 列に収まらなければ頭の側を切り、先頭に … を付ける。
func shortenHead(s string, width int) string {
	s = flatten(s)
	if cutWidth(s, width) == len(s) {
		return s
	}
	from := max(len(s)-8*width, 0) // 長い型の頭から 1 文字ずつ測らない
	for from < len(s) && (!utf8.RuneStart(s[from]) || ui.StringWidth(s[from:], 0) > width-1) {
		from++
	}
	return "…" + s[from:]
}

// cutWidth は、s の先頭から、表示幅が width 列に収まるバイト数を返す。1 文字も収まらなければ、最初の 1 文字を含める。
// 幅の無い文字が続いても 1 行が伸び続けないよう、バイト数にも上限を置く。
func cutWidth(s string, width int) int {
	for i, r := range s {
		next := i + len(string(r))
		if i > 0 && (next > 8*width || ui.StringWidth(s[:next], 0) > width) {
			return i
		}
	}
	return len(s)
}

// textWidth は、ID が id の項目の表示の文字列に使える列数である（カーソルの近くのポップアップの幅の上限から、木の字下げと開閉の印を引く）。
func textWidth(id string) int {
	depth := strings.Count(id, "\x1f")
	return max(ui.PopupTextWidth(0)-2*depth-2, minValueWidth)
}

// shortenType は、型の名前 s が width 列に収まらなければ、型の種類が分かる頭（typeHead）を残し、途中を … に切って、
// 末尾の側（パッケージとその中の名前）を残す。頭だけで場所が埋まるなら、末尾の側を捨てる。
func shortenType(s string, width int) string {
	s = flatten(s)
	if cutWidth(s, width) == len(s) {
		return s
	}
	head, rest := typeHead(s)
	if rest == "" {
		return shorten(head, width)
	}
	const minRest = 4 // … と 3 文字。これより狭ければ、残しても名前と読めない
	room := width - ui.StringWidth(head, 0)
	if room < minRest {
		return shorten(head+"…", width)
	}
	return head + shortenHead(rest, room)
}

// typeHead は、Go の型の書き方 s を、型の種類を表す頭と残りに分ける。頭は、*、[]、[4]、map[K]、chan の並びと、それに続く
// func(…)、struct {、interface { である。func の引数と map の鍵の型は、長ければ … にする。値の種類が違う型（関数と、その戻り値の型）を、
// 切った後も見分けられるようにするためである。当てはまる頭が無ければ、head は空である。
func typeHead(s string) (head, rest string) {
	// inner は、from から始まる括弧の中身と、閉じる括弧の後の位置を返す。閉じていなければ、位置は -1 である。
	inner := func(from int, opening, closing byte) (string, int) {
		depth := 1
		for i := from; i < len(s); i++ {
			switch s[i] {
			case opening:
				depth++
			case closing:
				if depth--; depth == 0 {
					return s[from:i], i + 1
				}
			}
		}
		return "", -1
	}
	elide := func(t string) string {
		if cutWidth(t, minTypeWidth) < len(t) {
			return "…"
		}
		return t
	}
	var b strings.Builder
	for {
		n := 0 // そのまま頭に移すバイト数
		switch {
		case strings.HasPrefix(s, "*"):
			n = 1
		case strings.HasPrefix(s, "["):
			if _, end := inner(1, '[', ']'); end > 0 {
				n = end
			}
		case strings.HasPrefix(s, "chan "), strings.HasPrefix(s, "chan<- "), strings.HasPrefix(s, "<-chan "):
			n = strings.Index(s, " ") + 1
		case strings.HasPrefix(s, "map["):
			if key, end := inner(len("map["), '[', ']'); end > 0 {
				b.WriteString("map[" + elide(key) + "]")
				s = s[end:]
				continue
			}
		case strings.HasPrefix(s, "func("):
			args, end := inner(len("func("), '(', ')')
			if end < 0 {
				break
			}
			b.WriteString("func(" + elide(args) + ")")
			if s = s[end:]; strings.HasPrefix(s, " ") {
				b.WriteString(" ")
				s = s[1:]
			}
			return b.String(), s
		case strings.HasPrefix(s, "struct {"), strings.HasPrefix(s, "interface {"):
			n = strings.Index(s, "{") + 1
			return b.String() + s[:n], s[n:]
		}
		if n == 0 {
			return b.String(), s
		}
		b.WriteString(s[:n])
		s = s[n:]
	}
}

// noValueNote は、型か名前を切った、値の無い項目に添える印である。値が窓の外に隠れているのではないことを示す。
const noValueNote = "（値が無い）"

// valueLabel は、変数 v の項目の表示の文字列と色を、textWidth に収めて作る。値の場所が足りなければ、まず型を切る（Delve は、名前付きの型を
// パッケージのパスまで含めて返す）。型は、種類が分かる頭と末尾の側を残す（shortenType）。値のある項目の名前は切らない。
// 値の無い項目が幅に収まらなければ、型を同じ形で切り、それでも収まらなければ名前の末尾の側も切って、noValueNote を幅の中に添える。
// 値を切ったか、値が改行を含むか、名前が長くて行が幅に収まらない（値が窓の外に出る）なら、long が true である。
//
// req: FR-481
func valueLabel(id string, v variable) (label string, hs []ext.ViewSpan, long bool) {
	head := v
	head.Value = ""
	width := textWidth(id)
	room := width - ui.StringWidth(flatten(v.Name)+": ", 0) // 型とその後ろに使える列数
	if v.Value == "" {
		full := flatten(v.Name)
		if v.Type != "" {
			full += ": " + flatten(v.Type)
		}
		if cutWidth(full, width) == len(full) {
			label, hs = variableLabel(head)
			return label, hs, false
		}
		rest := width - ui.StringWidth(noValueNote, 0)
		if v.Type != "" {
			head.Type = shortenType(v.Type, max(room-ui.StringWidth(noValueNote, 0), minTypeWidth))
			rest -= ui.StringWidth(": "+head.Type, 0)
		}
		head.Name = shorten(v.Name, rest)
		label, hs = variableLabel(head)
		hs = append(hs, ext.ViewSpan{Start: len(label), End: len(label) + len(noValueNote), Style: "comment"})
		return label + noValueNote, hs, false
	}
	const equal = " = "
	want := ui.StringWidth(shorten(v.Value, valueRoom), 0)
	head.Type = shortenType(v.Type, max(room-want-len(equal), minTypeWidth))
	label, hs = variableLabel(head)
	label += equal
	value := shorten(v.Value, max(width-ui.StringWidth(label, 0), minValueWidth))
	label += value
	return label, hs, value != v.Value || ui.StringWidth(label, 0) > width
}

// textItems は、値の全文 value の from バイト目からを、textWidth で折り返した行の項目にする。項目の ID は parent に始まりの位置を足したもの
// である。textPage 行を超える残りは、開いたときに続きを出す more の項目にする。
func (sv *varTree) textItems(parent, value string, from int) []ext.ViewItem {
	width := textWidth(parent + "\x1f")
	var items []ext.ViewItem
	for n := 0; from < len(value); n++ {
		if n >= textPage {
			id := parent + "\x1f!more" + strconv.Itoa(from)
			if !sv.open(id, false) {
				const label = "more: 値の続き"
				closed := false
				return append(items, ext.ViewItem{
					ID: id, Label: label, HasChildren: true, Expanded: &closed, Highlights: []ext.ViewSpan{{Start: 0, End: len(label), Style: "comment"}},
				})
			}
			n = 0
		}
		line, _, _ := strings.Cut(value[from:], "\n")
		cut := cutWidth(line, width)
		items = append(items, ext.ViewItem{ID: parent + "\x1f" + strconv.Itoa(from), Label: line[:cut]})
		from += cut
		if cut == len(line) {
			from++ // 改行
		}
	}
	return items
}

// fullValue は、値の全文を、項目に出せる形（改行を \n にそろえ、不正な UTF-8 を U+FFFD にしたもの）にする。
func fullValue(s string) string {
	return strings.ToValidUTF8(normalizeNewlines(s), "�")
}

// variableItem は、変数 v の項目を、ID を id にして作る。子を持つ変数は、開いていれば（利用者が開閉していなければ def）子も読む。
// 値の全文を出す木（sv.fullText）では、1 行に出し切れない値の全文を、子を持たない変数ならその子に、子を持つ変数なら
// 閉じた「値の全文」の項目に出す。
func (p *pane) variableItem(sv *varTree, x sessionSnap, id string, v variable, def bool) (ext.ViewItem, error) {
	label, hs := variableLabel(v)
	long := false
	if sv.fullText {
		v.Value = fullValue(v.Value)
		label, hs, long = valueLabel(id, v)
	}
	structured := v.VariablesReference > 0
	item := ext.ViewItem{ID: id, Label: label, Highlights: hs, HasChildren: structured || long}
	if !item.HasChildren {
		return item, nil
	}
	open := sv.open(id, def)
	item.Expanded = &open
	if !open {
		return item, nil
	}
	// own は、全文の行の項目を、元の変数の項目として覚える（その行の上の K も、変数の値の全文を出す）。
	own := func(items ...ext.ViewItem) []ext.ViewItem {
		for _, it := range items {
			sv.info[it.ID] = sv.info[id]
		}
		return items
	}
	if !structured {
		item.Children = own(sv.textItems(id, v.Value, 0)...)
		return item, nil
	}
	children, err := p.childItems(sv, x, id, v)
	if err != nil {
		return ext.ViewItem{}, err
	}
	if long {
		const label = "値の全文"
		textOpen := sv.open(id+textID, false)
		text := ext.ViewItem{
			ID: id + textID, Label: label, HasChildren: true, Expanded: &textOpen, Highlights: []ext.ViewSpan{{Start: 0, End: len(label), Style: "comment"}},
		}
		if textOpen {
			text.Children = own(sv.textItems(text.ID, v.Value, 0)...)
		}
		children = slices.Insert(children, 0, own(text)...)
	}
	item.Children = children
	return item, nil
}
