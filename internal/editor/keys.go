package editor

import (
	"encoding/base64"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/piplupflipper/vi-imitation/internal/command"
	"github.com/piplupflipper/vi-imitation/internal/editcmd"
	"github.com/piplupflipper/vi-imitation/internal/ui"
)

// interruptLimit は、<C-c> を受け取ってから、列で順番を待つ上限（仮）である。過ぎたら、<C-c> より前のキーを捨てる（handleKeys）。
const interruptLimit = 200 * time.Millisecond

// keyInput は、端末から届いた入力 1 件である。paste が空でなければ貼り付けで、key は読まない。
type keyInput struct {
	// c は、入力を受けた client である。
	c     *clientView
	key   editcmd.Key
	paste string
	// mouseRow と mouseCol は、key がマウスの出来事のときの、受けた端末の画面の位置である（FR-185。mouse.go）。
	mouseRow, mouseCol int
	// comp は、入力を受けた部品の client である（component.go）。nil なら c の端末で受けた。
	// 部品の client で受けた入力は、元の client c の操作として扱う（基本設計 1.2）。
	comp *component
	// at は、本体が client からキーを受け取った（列へ積んだ）時刻（Config.Now）である。プレビュー付きの一覧のキーの集計が
	// キーの間隔（listkeystats.go）と、続けて打ったキーかの判定（settleBefore）に使う。貼り付けと、本体が作ったキーでは零値である。
	at time.Time
	// putBack は、キーマップの割り当ての途中で外れて、列の先頭へ戻した入力かである（keyQueue.putBack）。
	putBack bool
	// passed は、待つ間に列に残っている入力のうち、カーソルのある画面が替わる前に受け取ったものかである（waitscreen.go）。
	passed bool
}

// keyQueue は、端末から読んだキーと貼り付けの列である。読む goroutine が積み、イベントループが取り出す。
// 上限を持たないのは、イベントループが長い操作の途中でも、読む goroutine が <C-c> を読めるようにするためである。
type keyQueue struct {
	mu    sync.Mutex
	items []keyInput
	// front は、items と同じ配列の、items のすぐ前にある、取り出した後の空きである。長さが空きの数を表す。
	// 列へ戻す入力（putBack）を、列の残りを複製せずに置くために使う。items を別の配列に作り直すと（append で伸びたときを含む）、
	// items のすぐ前でなくなる。このため、front は frontRoom で確かめてから使い、items だけを書き換える関数は front に触れなくてよい。
	front []keyInput
	// intr は、列に <C-c> があるかもしれないことを表す。偽なら無い。<C-c> が無い間、キーのたびに列を調べないために使う。
	intr bool
	// closing は、閉じかけの部品の client の入力を元の client のものにしている間の状態である（closinginput.go）。
	closing []*closingInput
	// ready は、列が空でないことを知らせる。容量 1 で、取り出した後も残っていれば知らせ直す。
	ready chan struct{}
}

func newKeyQueue() *keyQueue { return &keyQueue{ready: make(chan struct{}, 1)} }

func (q *keyQueue) push(in keyInput) {
	q.mu.Lock()
	q.add(in)
	q.mu.Unlock()
	signal(q.ready)
}

// putBack は、取り出した入力 in を、列の先頭へ戻す。戻した入力は、まだ処理していない入力として、ほかの入力と同じく扱う
// （keyAllowed で待たせ、<C-c> で捨てる）。受け取った時刻（at）は変えない。
func (q *keyQueue) putBack(in ...keyInput) {
	in = slices.Clone(in)
	for i := range in {
		in[i].putBack = true
	}
	q.pushFront(in...)
}

// pushFront は、取り出した入力 in を、戻した印（keyInput.putBack）を変えずに、列の先頭へ置く。
//
// 戻す入力は先に取り出したものなので、ふつうは items の前に空きがあり、列の長さに依らない手間で戻せる。
// 空きが足りないのは、取り出した後に読む goroutine が積んで、items が別の配列へ移ったときだけである。
func (q *keyQueue) pushFront(in ...keyInput) {
	n := len(in)
	if n == 0 {
		return
	}
	q.mu.Lock()
	if room := q.frontRoom(); room >= n {
		q.items = q.front[room-n : room+len(q.items)]
		copy(q.items, in)
		q.front = q.front[:room-n]
	} else {
		q.items = slices.Concat(in, q.items)
	}
	for _, x := range in {
		if x.interrupts() {
			q.intr = true
			x.c.intr.Store(true)
		}
	}
	q.mu.Unlock()
	signal(q.ready)
}

// frontRoom は、items のすぐ前にある空きの数を返す。front が items のすぐ前でなくなっていれば 0 である。q.mu を持って呼ぶ。
func (q *keyQueue) frontRoom() int {
	n := len(q.front)
	if len(q.items) == 0 || cap(q.front) <= n || &q.front[:n+1][n] != &q.items[0] {
		return 0
	}
	return n
}

// remove は、items の i 番目を取り除く。後ろをずらさずに、前の i 個を 1 つ後ろへずらし、先頭の 1 個を空き（front）にする。
// 取り出すのはほとんどが先頭（i が 0）なので、列の長さに依らない手間で済む。q.mu を持って呼ぶ。
func (q *keyQueue) remove(i int) {
	room := q.frontRoom()
	if room == 0 {
		q.front = q.items[:0]
	}
	copy(q.items[1:i+1], q.items[:i])
	q.items[0] = keyInput{} // 取り出した入力の client を、配列に残さない
	q.front, q.items = q.front[:room+1], q.items[1:]
	if len(q.items) == 0 {
		q.items, q.front = q.front[:0], nil // 空になったら、配列を初めから使い直す
	}
}

// putBackKeys は、client c の、列へ戻した入力（putBack）の先頭から、続くキーを返す。貼り付けか、戻していない入力の手前で止める。
func (q *keyQueue) putBackKeys(c *clientView) []editcmd.Key {
	q.mu.Lock()
	defer q.mu.Unlock()
	var out []editcmd.Key
	for _, x := range q.items {
		if x.c != c {
			continue
		}
		if !x.putBack || x.paste != "" {
			break
		}
		out = append(out, x.key)
	}
	return out
}

// pushInterrupt は、受けた client の中断の印（clientView.intr）を立て、中断のキー in を積む。2 つを錠の中で行うので、
// 印が立ったのを見てから dropThrough を呼べば、in はもう列にある。
// 後始末をするかの判定では、印を錠の外から読まずに interrupted で読む（#294）。
func (q *keyQueue) pushInterrupt(in keyInput) {
	q.mu.Lock()
	in.c.intr.Store(true)
	q.add(in)
	q.mu.Unlock()
	signal(q.ready)
}

// interrupts は、入力が中断のキー（<C-c>）かを返す。
func (in keyInput) interrupts() bool { return in.paste == "" && in.key == interruptKey }

// syncInterrupt は、client c の中断の印を、列に c の <C-c> があるかにそろえる。
// 列に <C-c> が 2 つあるときに、1 つ目の後始末で下ろした印を立て直し、2 つ目が、間のキーで始めた処理を止められるようにする。
//
// 印がそろわなくなるのは、<C-c> を取り出したとき（pop）だけなので、取り出した入力を処理する前に呼ぶ（handleInput、popupHeldKey）。
// 積むときは pushInterrupt と pushFront が、捨てるときは discard がそろえる。
func (q *keyQueue) syncInterrupt(c *clientView) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.syncLocked(c)
}

// syncLocked は、syncInterrupt の中身である。q.mu を持って呼ぶ。
func (q *keyQueue) syncLocked(c *clientView) {
	has, other := false, false
	if q.intr {
		for _, x := range q.items {
			if x.interrupts() {
				has, other = has || x.c == c, other || x.c != c
			}
		}
		q.intr = has || other
	}
	c.intr.Store(has)
}

// discard は、列から drop が true を返す入力（i は列の中の番号）を捨て、捨てたものがあったかを返す。q.mu を持って呼ぶ。
// 列から入力を捨てる関数は、必ずこれを通す。<C-c> を捨てたら、その client の中断の印を、残った列にそろえる。
// 印だけが残ると、次の問い合わせが、利用者の打っていない <C-c> で中断する（#1152）。
func (q *keyQueue) discard(drop func(i int, in keyInput) bool) bool {
	var lost []*clientView
	kept := q.items[:0:0]
	for i, x := range q.items {
		switch {
		case !drop(i, x):
			kept = append(kept, x)
		case x.interrupts() && !slices.Contains(lost, x.c):
			lost = append(lost, x.c)
		}
	}
	if len(kept) == len(q.items) {
		return false
	}
	q.items = kept
	for _, c := range lost {
		q.syncLocked(c)
	}
	return true
}

// dropStale は、時刻 now に、受け取ってから limit 以上たった <C-c> が列にあれば、それを打った client の、その <C-c> より前の入力を捨てる。
// <C-c> は捨てない。時刻の無い（本体が作った）<C-c> は数えない。
func (q *keyQueue) dropStale(now time.Time, limit time.Duration) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if !q.intr {
		return
	}
	var stale []*clientView
	drop := make(map[int]bool)
	for i, x := range slices.Backward(q.items) {
		switch {
		case x.interrupts():
			if !x.at.IsZero() && now.Sub(x.at) >= limit && !slices.Contains(stale, x.c) {
				stale = append(stale, x.c)
			}
		case slices.Contains(stale, x.c):
			drop[i] = true
		}
	}
	if len(drop) > 0 {
		q.discard(func(i int, _ keyInput) bool { return drop[i] })
	}
}

// interrupted は、client c の中断の印（c.intr）が立っているかを、列の錠の中で読む。
//
// 再生は、印を錠の外から読んで止まる。その時点の読む goroutine は、pushInterrupt の錠の中で印だけを立て、<C-c> をまだ
// 置いていないことがある。そのまま後始末をすると、<C-c> までを捨て損ね、残った <C-c> を後で <Esc> として処理して
// 「中断しました」を消す（#294）。錠の中で読めば、pushInterrupt が終わるのを待つので、<C-c> は列にある。
func (q *keyQueue) interrupted(c *clientView) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	return c.intr.Load()
}

// popFor は、列の中で allowed が true を返す client の最初の入力を取り出す。
// 取り出した後も列に入力が残っていれば、ready で知らせ直す。
func (q *keyQueue) popFor(allowed func(*clientView) bool) (keyInput, bool) {
	return q.pop(func(k keyInput) bool { return allowed(k.c) })
}

// pop は、列の中で match が true を返す最初の入力を取り出す。知らせ直しは popFor と同じである。
func (q *keyQueue) pop(match func(keyInput) bool) (keyInput, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	for i, k := range q.items {
		if !match(k) {
			continue
		}
		q.remove(i)
		if len(q.items) > 0 {
			signal(q.ready)
		}
		return k, true
	}
	return keyInput{}, false
}

// empty は、列に、取っておいているもの（closingInput）も含めて、入力が無いかを返す。
func (q *keyQueue) empty() bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	return len(q.items) == 0 && !slices.ContainsFunc(q.closing, func(cl *closingInput) bool { return len(cl.kept) > 0 })
}

// any は、列に allowed が true を返す client の入力があるかを返す。
func (q *keyQueue) any(allowed func(*clientView) bool) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	return slices.ContainsFunc(q.items, func(k keyInput) bool { return allowed(k.c) })
}

// has は、列に、取っておいているもの（closingInput）も含めて、client c の入力があるかを返す。
func (q *keyQueue) has(c *clientView) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	return slices.ContainsFunc(q.items, func(k keyInput) bool { return k.c == c }) ||
		slices.ContainsFunc(q.closing, func(cl *closingInput) bool { return cl.c == c && len(cl.kept) > 0 })
}

// drop は、列から client c の入力をすべて捨てる。
func (q *keyQueue) drop(c *clientView) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.discard(func(_ int, k keyInput) bool { return k.c == c })
	for _, cl := range q.closing {
		if cl.c == c {
			cl.kept = nil // <C-c> は取っておかない（add）ので、中断の印には関わらない
		}
	}
}

// dropThrough は、列の中の client c の入力のうち、先頭から k までのキー（k を含む）と、その間の貼り付けを捨てる。
// c の k が無ければ何もしない。他の client の入力は残す。
// 中断（<C-c>）の後に、中断の前に先打ちしたキーを実行しないために使う（Vim と同じ）。
func (q *keyQueue) dropThrough(k editcmd.Key, c *clientView) {
	q.mu.Lock()
	defer q.mu.Unlock()
	end := -1
	for i, x := range q.items {
		if x.c == c && x.paste == "" && x.key == k {
			end = i
			break
		}
	}
	q.discard(func(i int, x keyInput) bool { return i <= end && x.c == c })
}

// handleKeys は、列からキーを 1 個取り出して処理する。残りがあれば ready が知らせ直すので、次の周回で処理する。
// 1 個ずつにするのは、キーの間に届いた拡張機能のイベントも、届いた順に近く処理するためである。
// 外部のコマンドの実行中は、それを打った client のキーを列に残して終わってから処理し、問いの間は、問いを出した client のキーだけを処理する（keyAllowed）。
// <C-c> による外部のコマンドの中断は intrCh で受ける（shell.go）。
//
// 重い操作のキーが溜まっていて、<C-c> を受け取ってから interruptLimit が過ぎても順番が来なければ、<C-c> より前のキーを捨てる。
// 溜まったキーをすべて処理するまで、<C-c> が効かないのを防ぐ。1 つのキーの処理の途中では止めない。
func (e *Editor) handleKeys() {
	e.syncAsker()
	e.keys.dropStale(e.cfg.Now(), interruptLimit)
	e.escapeWindowWait()
	if in, ok := e.keys.popFor(e.keyAllowed); ok {
		e.handleInput(in)
	}
}

// handleInput は、列から取り出した入力 in を、受けた端末の部品かタブで処理する。
func (e *Editor) handleInput(in keyInput) {
	if in.c.detached {
		return
	}
	if in.comp == nil && in.c.popupHold != 0 {
		// :terminal.popup の窓（herdr app）が開いている間は、このペインのキーを編集に使わない（terminalpopup.go）。
		e.popupHeldKey(in)
		return
	}
	if e.settleBefore(in) {
		return
	}
	e.keys.syncInterrupt(in.c) // in が <C-c> なら、ここで印を下ろす
	in.c.keyAt = in.at
	// 利用者がどれかの client でキーを打ったら、ペインで選んだ後のフォーカスを戻す印を下ろす（focusAfterPane。PR #248 の再レビューの必須）。
	// ペインの部品の client のキーで選んだときは、このキーの処理の中で立て直す。
	clear(e.extFromPane)
	e.useClient(in.c)
	e.input = in
	defer e.typedBy(in.c)()
	// プレビュー付きの一覧のカーソルを動かしたキーを数える（listkeystats.go。#491）。
	if f, row := e.here().listKeyTarget(in); f != nil {
		defer e.noteListKey(f, row, in)
	}
	// この client の前の選択への editor/execute は、次のキーを打った時点で無効にする（list.go の revokeExecute）。
	// 部品の client（端末多重化ソフトのポップアップとペイン）で打ったキーも、元の client（in.c）のキーとして数える。
	e.revokeExecute(in.c)
	if in.comp == nil {
		// この client の端末でキーを受けたので、フォーカスはこの client のペインに戻っている（cursorhold.go の leaveFocus）。
		in.c.focusAway = false
	}
	if in.paste == "" && in.key.IsMouse() {
		// マウスの出来事の位置を、キーマップと操作の表を通った後の操作が解けるように覚える（mouse.go）。
		e.noteMouse(in.c, in.comp, in.key, in.mouseRow, in.mouseCol)
	}
	if in.comp != nil {
		e.componentInput(in)
		return
	}
	if in.paste != "" {
		e.handlePaste(in.paste)
	} else {
		e.handleKey(in.key)
	}
	e.afterKey()
}

// settleInterrupt は、client c のキーか、待ちの後の続き（replayAnswered、shellFinished）を処理し終えたときに、
// 処理の間に届いた c の <C-c> の後始末をする。
//
//   - 処理が c の待ち（外部のコマンド、再生中の拡張機能の応答、補完の候補、窓）を始めていれば、その待ちを中断する。
//     知らせ（intrCh）を Run が先に取っていても、ここで中断する。後始末は、待ちの終わりに任せる
//   - <C-c> が処理を止めていれば（interruptUsed）、印を下ろし、<C-c> までの先打ちを捨てる。捨てないと、残った <C-c> を
//     後で <Esc> として処理して「中断しました」を消す（#202、#1161）
//   - 止めるものが無ければ、<C-c> までのキーを列に残し、打った順に処理する。<C-c> だけを捨てると、途中のキー（d）やモードが残り、
//     続くキーが違う操作になる（#1160）
//
// 印は、その client の <C-c> が列にある間だけ立てておく（syncInterrupt）。
//
// 同じ間に別の client の <C-c> も届いていれば、その client の待ちも、ここで中断する。戻るときは、c を操作中の client にしておく。
//
// req: FR-19, FR-81
func (e *Editor) settleInterrupt(c *clientView) {
	used := e.interruptUsed
	e.interruptUsed = false
	if !e.keys.interrupted(c) {
		return
	}
	e.interruptShell()
	e.interruptReplay()
	e.interruptCompletion()
	e.interruptWindowWait()
	if e.op != c && c.attached() {
		// 別の client の待ちを中断すると、その client が操作中になる。呼び出し元の続き（ペインの部品から元のタブへ戻す leavePane など）は
		// c の状態を読み書きするので、c に戻す。
		e.useClient(c)
	}
	if e.view == c && e.suspension() != nil {
		return
	}
	if used {
		e.takeInterrupt(c)
		return
	}
	e.keys.syncInterrupt(c)
}

// takeInterrupt は、client c の <C-c> の印が立っていれば、列の <C-c> までの先打ちを捨て、印を下ろして、true を返す。
// 列に次の <C-c> が残っていれば、印は立てたままにする。
func (e *Editor) takeInterrupt(c *clientView) bool {
	if !e.keys.interrupted(c) {
		return false
	}
	e.keys.dropThrough(interruptKey, c)
	return true
}

// editorKeyOutcome は、直前のキーの処理が残した、記録した外での変更の問いを出すかを決める印である（Editor.keyOutcome）。
// 本体の全体で 1 つだけ持つ。afterKey が読み、キーの処理の終わりに 2 つとも下ろす。
// 読み書きするのはイベントループの goroutine だけである。
type editorKeyOutcome struct {
	// extRan は、直前のキーの処理で拡張機能のコマンド（command/execute）を実行したかである。
	// 実行した後は、記録した外での変更の問いを出してよい時点である（afterKey）。
	extRan bool
	// fromCmdline は、直前に処理した利用者のキーを、コマンドラインモードで打ったかである（handleKey）。
	fromCmdline bool
}

// afterKey は、キーの処理の後に、中断の後始末と、曖昧なキーの列の時間切れの準備をする。
func (e *Editor) afterKey() {
	e.afterFloatKey()
	// スニペットの入力位置の移動は、インサートモードを抜けたか、本文の外へ動くか編集したら終える（snippetsession.go。FR-495）。
	e.cur.settleSnippets()
	// インサートモードの補完は、カーソルの行の中身が変わっていれば候補を問い合わせる（insertcomplete.go。FR-420）。
	e.here().insertCompleteAfterKey()
	// シグネチャの窓も、カーソルの行の中身かカーソルが変わっていれば問い合わせるか閉じる（insertsig.go。FR-428）。
	e.here().insertSignatureAfterKey()
	e.noteConsoleMove(e.float) // 折り返した出力の最後の行の中を読んでいるかを決め直す（consolewrap.go。FR-503）
	e.resumeFollow(e.float)    // ビジュアルモードかキーの列を抜けたら、末尾への追従に戻す（viewappend.go。FR-272）
	e.settleInterrupt(e.op)
	if e.quit {
		// 最後のタブを閉じた client は、この後に外す（reapClients）。
		e.stopKeyTimer()
		e.stopHold(e.op)
		e.keyOutcome.extRan, e.keyOutcome.fromCmdline = false, false
		return
	}
	if e.remap.pendingKeys() || e.cur.state.Pending() {
		e.armKeyTimer()
	} else {
		e.stopKeyTimer()
	}
	// キーを打ったので、カーソルが止まった契機を待ち直す（cursorhold.go。FR-171）。
	// ペインの部品の client のキー（paneInput の途中）では待ち直さず、元の client のタイマーを止める（利用者はペインを見ている）。
	if e.activePane.part != nil {
		e.stopHold(e.view)
	} else {
		e.armHold()
	}
	if e.keyOutcome.extRan {
		// コマンドラインから実行した拡張機能のコマンドの後は、記録した外での変更の問いを出してよい時点である（askNotice）。
		// ノーマルモードのキーに割り当てたコマンドの後は出さない。続けて打つ l や o を答えに取らないためである（PR #149 の再レビュー）。
		// 出さなかった問い、打ちかけのキーや先読みのキーがあって出せなかった問いは、記録したまま次の安全な時点へ回る。
		e.keyOutcome.extRan = false
		if e.keyOutcome.fromCmdline {
			e.askNotice()
		}
	}
	e.keyOutcome.fromCmdline = false
}

// armKeyTimer は、操作中の client の、曖昧なキーの列を確定させるタイマーを掛け直す。
// 時間が来たら、keyFireCh でイベントループへ知らせる（client ごとに、他の client のキーで止まらないように持つ）。
// 列を受けた部品とバッファも覚える（flushKeys）。
func (e *Editor) armKeyTimer() {
	c := e.op
	if c.keyTimer != nil {
		c.keyTimer.Stop()
	}
	c.keyGen++
	c.keyOn, c.keyState = e.focusedFloat(), e.cur.state
	f := keyFire{c: c, gen: c.keyGen}
	stop := e.stop
	c.keyTimer = time.AfterFunc(e.keyTimeout(), func() {
		defer e.recoverPanic()
		select {
		case e.keyFireCh <- f:
		case <-stop:
		}
	})
}

// stopKeyTimer は、操作中の client のタイマーを止める。止める前に送り始めた知らせは、世代が違うので捨てる。
func (e *Editor) stopKeyTimer() {
	c := e.op
	if c.keyTimer != nil {
		c.keyTimer.Stop()
	}
	c.keyGen++
	c.keyOn, c.keyState = nil, nil
}

// handleKey は、利用者のキーを 1 個処理する。
func (e *Editor) handleKey(k editcmd.Key) {
	if k == interruptKey {
		k = editcmd.Esc // 中断の印は、handleInput がそろえた
	}
	if e.dismissIntro() {
		// :intro の案内を出していれば、このキーは案内を消すだけで、コマンドとしては使わない（intro.go。FR-207）。
		return
	}
	if k.IsMouse() && e.questionOpen() {
		// 問いと一覧の窓を出している間のマウスの出来事（ホイールなど）は、答えにも一覧の操作にもせずに捨てる（FR-184）。
		// 答えにすると、問いの間にホイールを回しただけで y でない答え（n）になるためである。
		return
	}
	e.dismissFloat(k)
	if e.confirming.ex != nil {
		// 答えは、問いを出したバッファの State へ渡す。問いの間は拡張機能のイベントを取っておくので、そのバッファと範囲は変わっていない。
		// 待つだけの client がファイルを開いて、画面が替わっていれば、答えが y でも実行しない（resumeLine と同じ）。
		cf, at := e.confirming.ex, e.confirming.at
		e.confirming.ex, e.confirming.at = nil, linePlace{}
		e.message = noMessage
		why := e.whyLeft(at)
		if k != editcmd.Rune('y') {
			why = "範囲を入れ替えなかったので"
		}
		_ = e.handleResult(at.bs, at.bs.state.Confirm(cf, why == "")) // 失敗は handleResult が知らせる
		if why != "" {
			e.message = warnMessage(why + "、実行していません: " + cf.Refused())
		}
		return
	}
	if e.confirming.prompt != nil {
		e.promptKey(k)
		return
	}
	if e.activeChoice() != nil {
		e.choiceKey(k)
		return
	}
	if e.discardAfterWithdrawn(k) {
		// 拡張機能が取り下げた問いに向けて打ち続けたキーは、編集のコマンドにしない（inputask.go。PR #411 のレビューの必須 1）。
		return
	}
	e.endChoices()
	if e.regList != nil {
		e.message = noMessage
		e.regListKey(k)
		return
	}
	if e.hitEnter() && (k == editcmd.Special(editcmd.CodeEnter) || k == editcmd.Rune(' ')) {
		// Vim の hit-enter の問いと同じく、<CR> と <Space> はメッセージを消すだけで、コマンドとしては使わない。
		// 他のキーは、メッセージを消してからコマンドとして使う。
		e.message = noMessage
		return
	}
	e.message = noMessage
	// 利用者がコマンドラインで打ったキー（:acp.prompt ...<CR> の <CR>）かを覚える。afterKey が、拡張機能のコマンドの後に
	// 記録した問いを出してよいかを決めるのに使う。キーマップの展開で入ったコマンドラインは、利用者のキーがノーマルモードなので数えない。
	e.keyOutcome.fromCmdline = e.cur.state.Mode() == command.ModeCommandLine
	if e.here().helpTyped(k) {
		e.feedMapped([]remapKey{{key: k}})
		return
	}
	e.remap.push(e.typedInput(k))
	e.feedPending(false)
}

// typedInput は、処理しているキー k の入力を返す。キーを入力の列へ戻すとき（feedPending）に、受けた client と部品を保つために使う。
func (e *Editor) typedInput(k editcmd.Key) keyInput {
	in := e.input
	if in.c != e.op {
		in = keyInput{c: e.op}
	}
	in.key, in.paste = k, ""
	return in
}

// feedPending は、remapper に溜まっているキーの先頭を 1 回だけ確定させ、command.State へ渡して実行する。
// 続くキーを待つなら、何もしない。timeout なら、登録の途中でも待たずに確定させる（時間切れ）。
//
// 確定しなかった残りのキーは、先頭を渡す前に、入力の列の先頭へ戻す（keyQueue.putBack）。残りを受ける相手は、先頭のキーを実行するまで
// 決まらない。オペレーターの続き、別のモードのキー、確認の問いへの答え、開いた一覧のキーになりうるし、外部のコマンドの終わりを
// 待つこともある。列へ戻せば、handleKeys が、続けて打ったほかのキーと同じ判定（keyAllowed と handleKey）で相手を決める。
// 残りのキーの結果は、割り当ての途中で外れなかったときに、続けて打った結果と同じになる（#1027）。
//
// State が、完成した操作（w）と、より長い登録（キーの一覧の wb?）のどちらになるかを待っていて、溜まっているキーと、列へ戻してあるキーでは
// 長い方に進めないなら、先に操作を確定させ、溜まっているキーは列から読み直す。確定させないと、State はキーの列の途中のままで、
// 続くキーの割り当てを引けない。
//
// req: FR-41
func (e *Editor) feedPending(timeout bool) {
	if e.remap.settles(e.cur.state, e.keys.putBackKeys(e.op), false) {
		e.keys.putBack(e.remap.take()...)
		e.settleState(nil)
		return
	}
	keys, ok := e.remap.next(e.mapMode(), e.countPending(), timeout)
	if !ok {
		return
	}
	e.keys.putBack(e.remap.take()...)
	e.feedMapped(keys)
}

// settleState は、State が待っている曖昧なキーの列を確定させて実行し、展開の残りのキー rest を続けて渡してよいかを返す（keepFeeding）。
func (e *Editor) settleState(rest []remapKey) bool {
	err := e.handleResult(e.cur, e.cur.state.Flush()) // 失敗は handleResult が知らせる
	return e.keepFeeding(err == nil, rest)
}

// questionOpen は、続くキーが、問い（確認の問い、本体の問い、拡張機能の問い）かレジスターの一覧の窓への入力になるかを返す（handleKey）。
func (e *Editor) questionOpen() bool {
	return e.asking() || e.activeChoice() != nil || e.regList != nil
}

// feedRow は、一覧で選んだ行のキー keys を、打ったときと同じく利用者のキーマップを通し、この中で最後まで実行する（selectKeyRow）。
// マクロの再生の途中でも選ぶので、残りのキーを入力の列へ戻して後で実行することはできない。続くキーは無いので、待たずに確定させる。
// 失敗したか、残りのキーを受ける相手が State でなくなったら、残りを捨てる。
func (e *Editor) feedRow(keys []editcmd.Key) {
	typed := e.remap.take() // 利用者が打ちかけたキーは、行のキーの続きではない
	defer func() { e.remap.pending = typed }()
	for _, k := range keys {
		e.remap.push(e.typedInput(k))
	}
	for ok := true; ok && e.remap.pendingKeys(); ok = ok && e.suspension() == nil && !e.questionOpen() {
		if e.remap.settles(e.cur.state, nil, true) {
			ok = e.settleState(nil)
			continue
		}
		next, _ := e.remap.next(e.mapMode(), e.countPending(), true)
		ok = e.feedMapped(next)
	}
}

// feedMapped は、キーマップを通した後のキーの列を、1 個ずつ command.State へ渡し、すべて渡せたかを返す。
// キーが失敗したら、列の残りを捨てる。利用者が続けて打ったキーは入力の列にあるので、捨てない（Vim の flush_buffers(FLUSH_MINIMAL) と同じ）。
// 途中のキーで外部のコマンド（:{range}! と :r !）を始めたか、再生中の拡張機能の結果を待ち始めたら、残りのキーを待ちに持たせ、
// 終わった後に、再び展開せずに続ける（Vim はコマンドが終わってから展開の残りを実行する）。
// キーマップの展開から入ったキー（remapKey.mapped）は、そのことを State へ知らせる（command.State.SetKeyMapped。FR-446）。
//
// req: FR-446
func (e *Editor) feedMapped(keys []remapKey) bool {
	defer e.typedBy(e.view)() // 時間切れで確定させたキーと、待ちの後の続きも、利用者のキーである
	for i, k := range keys {
		if e.dismissIntro() {
			// 展開の途中の :intro の案内は、展開の次のキーで消し、そのキーは使わない（Neovim の plain_vgetc が先行入力から読むのと同じ。intro.go）。
			continue
		}
		if i > 0 && e.cur.state.Settles(untagKeys(keys[i:]), false) && !e.settleState(keys[i:]) {
			// 展開の前のキー（hx の h）が、より長い登録（キーの一覧の ha?）を待っていて、続くキーでは進めない。まとめて解釈させると、
			// 失敗した h の後の x を実行してしまう。
			return false
		}
		// キーで別のバッファへ移っても、知らせた State の印を戻す。
		st := e.cur.state
		st.SetKeyMapped(k.mapped)
		ok := e.feedKey(k.key)
		st.SetKeyMapped(false)
		if !e.keepFeeding(ok, keys[i+1:]) {
			return false
		}
	}
	return true
}

// keepFeeding は、キーか操作を State へ渡した後に、展開の残りのキー rest を続けて渡してよいかを返す。ok は、操作が成り立ったかである。
// 待ちを始めたら、rest を待ちに持たせて false を返す。
func (e *Editor) keepFeeding(ok bool, rest []remapKey) bool {
	if h := e.suspension(); h != nil {
		h.mapped = slices.Concat(h.mapped, rest)
		return false
	}
	return ok
}

// handlePaste は、端末から貼り付けたテキストを、カーソルのあるバッファへ入れる（#114）。
// 貼り付けはキーマップを通さない（Vim と同じ）。キーマップの接頭辞を待っていれば、時間切れと同じく先に確定させて実行する。
// 確認の問いと choice/ask の問いを出している間の貼り付けは、答えにせずに捨てる。choice/ask の問いでは、捨てたことを数えて出す（#151）。
// input/ask の問いを出している間は、入力の中身に入れる（inputPaste。FR-275）。
func (e *Editor) handlePaste(text string) {
	// :intro の案内は消すが、貼り付けたテキストは捨てずに入れる（intro.go。FR-207）。
	e.dismissIntro()
	e.dismissFloat(editcmd.Key{})
	if e.asking() {
		return
	}
	if q := e.activeChoice(); q != nil {
		if q.input != nil {
			// 1 行の入力の問いには、貼り付けたテキストを入れる（FR-275）。
			e.inputPaste(text)
			return
		}
		e.dropChoiceInput()
		return
	}
	if w := e.op.withdrawn; w != nil && w.input && !time.Now().After(w.until) && w.discards(e.input) {
		// 取り下げた入力の問いか、出なかった窓に向けた貼り付けも、編集にしない（discardAfterWithdrawn）。キーと同じく、捨てるたびに
		// 知らせを出し直す。後から出た別の知らせ（拡張機能の異常終了など）を上書きするのは、捨てている理由が見えるようにするためである。
		e.message = warnMessage(w.notice)
		return
	}
	e.endChoices()
	if e.regList != nil {
		// レジスターの一覧の窓を出している間の貼り付けは、一覧の操作にならないので捨てる。
		return
	}
	e.message = noMessage
	if pending := e.remap.pendingKeys(); pending || e.cur.state.Settles(nil, true) {
		// 確定させたキーが問いを出したり、外部のコマンドを始めたりすると、貼り付けを受ける相手が変わる。貼り付けを列の先頭へ戻し、
		// 待っているキーか操作を 1 つ確定させてから読み直す（feedPending と同じ考え方）。
		in := e.typedInput(editcmd.Key{})
		in.paste = text
		e.keys.putBack(in)
		if pending {
			e.feedPending(true)
		} else {
			e.settleState(nil)
		}
		return
	}
	bs := e.cur
	// 書き足すテキストと入力の行の組の入力の行へは、改行を空白にして入れる（console.go の consoleInputText。FR-274）。
	text = e.consolePaste(bs, text)
	e.here().snippetPaste(bs)
	_ = e.handleResult(bs, bs.state.Paste(text)) // 失敗は handleResult が知らせる
}

// settleBefore は、曖昧なキーの列が残っていて、列から取り出した入力 in がその続きでなければ、in を列の先頭へ戻し、
// 曖昧な列を時間切れとして確定させて true を返す。続きでないのは、次のどれかのときである。
//
//   - 同じ client の前のキーから、時間切れ（keyTimeout）以上の間を空けて受け取った（#1119）
//   - 曖昧な列を確定する部品かタブと、違う所で受けた（#1122）
//   - 曖昧な列を捨てる（pendingPlace が placeGone を返す）
//
// 間は、受け取った時刻で数える。問いや外部のコマンドの間に打って列で待ったキーは、間を空けて打っても続けて取り出すので、
// 処理した時刻から数えるタイマー（armKeyTimer）では、続けて打ったキーと見分けられない。
// 貼り付けと本体が作ったキー（at が零値）と、その次のキーでは、間を数えない。
//
// req: FR-41
func (e *Editor) settleBefore(in keyInput) bool {
	c := in.c
	if !e.keysAmbiguous(c) {
		return false
	}
	late := !in.at.IsZero() && !c.keyAt.IsZero() && in.at.Sub(c.keyAt) >= e.keyTimeout()
	place, on := e.pendingPlace(c)
	if !late && place != placeGone && e.inputFloat(in) == on {
		return false
	}
	e.keys.pushFront(in)
	e.useClient(c)
	e.flushKeys()
	return true
}

// flushLate は、時間切れになった（clientView.keyLate）曖昧なキーの列を、時間切れとして確定させる。イベントループの周回の終わりに呼ぶ。
//
// キーを処理できない client（keyAllowed）の列は、処理できるようになるまで残す（#1119）。
// 次のキーが列にあれば、続けて打ったキーかを、そのキーを取り出すときに時刻で決める（settleBefore）。タイマーは処理した時刻から数えるので、
// 時間切れの前に受け取ったキーが、まだ列にあることがある。
// 後のキーでタイマーを掛け直すか止めると、世代が変わり、覚えた時間切れは無効になる。
//
// req: FR-41
func (e *Editor) flushLate() {
	for _, c := range slices.Clone(e.clients) {
		if c.keyLate == 0 || c.keyLate != c.keyGen {
			continue
		}
		e.syncAsker() // 取り下げられた問いと、前の client の確定で出た問いを反映する
		if c.detached || !e.keyAllowed(c) || e.keys.has(c) {
			continue
		}
		c.keyLate = 0
		e.useClient(c)
		e.flushKeys()
	}
}

// settlePlace は、曖昧なキーの列を確定する先の種類である。
type settlePlace int

const (
	// placeHere は、いまキーを受けるバッファ（タブか、フォーカスのあるポップアップ）で確定することを表す。
	placeHere settlePlace = iota
	// placePane は、ペインの部品へ移って確定することを表す。
	placePane
	// placeGone は、列を捨てることを表す。
	placeGone
)

// keysAmbiguous は、client c に、時間切れで確定する曖昧なキーの列（割り当ての途中か、完成した操作と長い登録のどちらかを待つもの）が
// 残っているかを返す。d の後のように、時間切れの対象でない途中のキーだけなら偽である。
func (e *Editor) keysAmbiguous(c *clientView) bool {
	return e.viewOf(c).remap.pendingKeys() || c.keyState != nil && c.keyState.Settles(nil, true)
}

// pendingPlace は、client c の曖昧なキーの列を確定する先と、続きのキーを受ける部品（タブなら nil）を返す。
//
// 列は、打った先で確定する。打った先は、キーを受けた部品（clientView.keyOn。タブなら nil）と、バッファの State（keyState）の組である。
// どちらかが今と違えば、捨てる（placeGone）。今キーを受けるバッファで確定すると、利用者が見て打ったのでない本文を編集するためである（#1122）。
// 次のときが、これに当たる。
//
//   - 部品が閉じたか、別の部品に替わったか、フォーカスを失った。切り替えの部品の子が替わった
//   - 別のタブへ移ったか、打ったタブが閉じた
//   - 同じ番号のバッファが、別のファイルか版の中身になった（replaceBuffer は State を作り直す）
//
// 外での変更の読み直し、整形、名前の変更、折りたたみの更新は、State を作り直さないので、捨てない。
//
// 次の 2 つでは、打った先と違っても、出た窓で確定する。続けて打った文字の一部だけが窓に入るのを避けるためである。
//
//   - タブで打った後に、フォーカスのあるポップアップが出た
//   - 部品が、その中で頼んだ窓に替わって閉じた（floatState.current。componentInput も同じ窓へキーを渡す）
//
// ただし、打った先の State が待っている操作（j と jl の割り当てがあるときの j）は、窓へ移せないので捨てる。
func (e *Editor) pendingPlace(c *clientView) (settlePlace, *floatState) {
	v := e.viewOf(c)
	now := v.focusedFloat()
	same := v.cur != nil && v.cur.state == c.keyState
	movable := c.keyState == nil || !c.keyState.Settles(nil, true)
	if c.keyOn == nil {
		if same || now != nil && movable {
			return placeHere, now
		}
		return placeGone, now
	}
	switch on := c.keyOn.current(); {
	case on == now && (same || on != c.keyOn && movable):
		return placeHere, on
	case on != now && on.pane && slices.Contains(v.panes, on) && e.partBuffer(on).state == c.keyState:
		return placePane, on
	default:
		return placeGone, on
	}
}

// flushKeys は、曖昧なキーの列を、時間切れとして、打った先で確定させて実行するか、捨てる（pendingPlace）。
func (e *Editor) flushKeys() {
	c := e.op
	switch place, on := e.pendingPlace(c); place {
	case placeHere:
	case placePane:
		if !e.keysAmbiguous(c) {
			// d や 2 の後など、確定するものが無い。タイマーを掛け直すと、時間切れのたびにペインへ移ることになる。
			e.stopKeyTimer()
			return
		}
		e.enterPane(on)
		defer e.leavePane()
	case placeGone:
		if e.keysAmbiguous(c) {
			e.remap.reset()
			if c.keyState != nil {
				c.keyState.DropPending() // 途中のキーの前に打った回数とレジスターも捨てる
			}
		}
		e.afterKey()
		return
	}
	if e.remap.ctrlWPending() {
		// 溜めている間は閉じなかったカーソルの近くのポップアップを、確定する結果で閉じるかを決める（dismissFloat）。
		// 展開は複製で試し、溜めた列を変えない。
		probe := *e.remap
		e.dismissFloatBefore(probe.flushTagged(), probe.ctrlWPending())
	}
	e.feedPending(true)
	// 列へ戻した残りのキー（ys の s）も時間切れの前に打ったので、残りだけで長い登録が完成するなら、State は待たせておく。
	if rest := e.keys.putBackKeys(e.op); e.suspension() == nil && (len(rest) == 0 || e.cur.state.Settles(rest, true)) {
		e.settleState(nil)
	}
	e.afterKey()
}

// feedKey は、キーを 1 個 command.State へ渡し、結果を処理する。操作が失敗したら false を返す。
// マクロの記録はこの Feed が行うので、コマンドラインのキーも記録される。
// コマンドラインの補完のキー（<Tab> など。wildKey）は State へ渡さず、補った文字を記録に入れる（cmdcomplete.go の wildSetWord）。
func (e *Editor) feedKey(k editcmd.Key) bool {
	e.dropGhosts()
	if e.here().wildKey(k) {
		// コマンドラインの補完のキー（cmdcomplete.go。FR-195）。State へは渡さない。
		return true
	}
	bs := e.cur
	if e.noRecord {
		return e.handleResult(bs, bs.state.FeedUnrecorded(k)) == nil
	}
	return e.handleResult(bs, bs.state.Feed(k)) == nil
}

// mapMode は、利用者のキーマップを引くモードを返す。
// ノーマルモードとビジュアルモードでは、コマンドの最初のキーでだけ引く。回数とレジスター（3、"a）の後は引き（#634）、
// オペレーターの後と、キーの列か文字の引数の途中（d、g、f の後など）では引かない。
func (v *viewFields) mapMode() mapMode {
	st := v.cur.state
	first, _ := st.AwaitsCommand()
	switch st.Mode() {
	case command.ModeNormal:
		if first {
			return mapNormal
		}
	case command.ModeVisual, command.ModeVisualLine:
		if first {
			return mapVisual
		}
	case command.ModeInsert:
		return mapInsert
	case command.ModeCommandLine:
		return mapCommandLine
	}
	return mapNone
}

// countPending は、ノーマルモードかビジュアルモードで、回数の数字を読んでいる途中かを返す。続く 0 は、回数の続きである。
// フォーカスのあるポップアップが、State に渡さずに預かっている回数（ヘルプの helpKey と、切り替えの部品の popupKey）も数える。
func (e *Editor) countPending() bool {
	switch st := e.cur.state; st.Mode() {
	case command.ModeNormal, command.ModeVisual, command.ModeVisualLine:
		_, counting := st.AwaitsCommand()
		f := e.float
		return counting || f != nil && f.focused && len(f.count) > 0
	case command.ModeInsert, command.ModeCommandLine:
	}
	return false
}

// handleResult は、command.State の結果を処理し、操作の失敗（無ければ nil）を返す。
// 変更を exthost へ送り（FR-16）、表示のデータをずらし、Ex コマンドの動作を行い、失敗を知らせる。
//
// マクロの再生の途中でカーソルのあるバッファが移った（command.ErrBufferSwitched）なら、
// 再生の残りを、移った先のバッファで続ける（Vim と同じく、マクロのキーはカーソルのあるバッファへ入る）。
func (e *Editor) handleResult(bs *bufView, res command.Result) error {
	// State を呼んだ入り口によらず、結果を扱い終えた時点で、履歴の先頭が変わっていればホストのクリップボードへ送る（基本設計 4.5）。
	// 動作（:e など）でバッファを切り替えても、レジスターは全ての State で 1 つなので（command.Shared）、扱い終えた後のカーソルのあるバッファのものを読む。
	defer e.syncClipboard()
	// 再生の途中の :e が bs の State を作り直したなら、res は捨てた State のもので、変更は捨てたバッファのものである。
	// 作り直す前の変更は RunActions が送り終えているので、ここでは送らない（送ると、作り直したバッファの番号で複製がずれる）。
	replaced := bs.replacedInReplay
	bs.replacedInReplay = false
	if !replaced {
		for _, ch := range res.Changes {
			e.commitChange(bs.bufferState, ch)
		}
		// ヤンクした範囲に一時的な色を付ける（FR-140）。足した囲みと消した囲みも、一時的に色で示す（FR-489）。
		e.flashYank(bs.bufferState, res.Yanked)
		e.flashSurround(bs.bufferState, res.Surrounded)
	}
	// 再生の途中で拡張機能の結果を待つために止めた。誤りではないので知らせない（残りは replayAnswered が続ける）。
	queryPending := errors.Is(res.Err, command.ErrQueryPending)
	if queryPending {
		if err := e.holdReplay(res); err != nil {
			res.Err = err
			queryPending = false
			e.endReplay(bs, res.Remaining, err)
		}
	} else {
		e.trackDeferred(bs.bufferState, res.Deferred)
		e.dropOrphanReplay()
	}
	if res.Message.Text != "" {
		// 検索したパターンと、検索の折り返しの警告。後に続く動作と失敗の知らせで上書きされる。
		// 検索の一致の件数（FR-167）は、パターンと同じ行の右に寄せて出す。
		level := ui.MessageInfo
		if res.Message.Warning {
			level = ui.MessageWarning
		}
		e.message = ui.Message{Text: res.Message.Text, Level: level, Right: res.Message.Count}
	}
	// 再生の途中の動作が、行とマクロの残りを続けない形で済んだ（lineStop）。動作は成り立ったので、実行しなかった残りがあるときだけ知らせ、
	// 残りが無ければ成功として扱う。
	var stopped *lineStoppedError
	if errors.As(res.Err, &stopped) && !stopped.left && !res.Unplayed {
		res.Err = nil
	}
	switched := errors.Is(res.Err, command.ErrBufferSwitched)
	// 再生の途中の外部のコマンドで再生を止めた。誤りではないので知らせない（残りは shellFinished が続ける）。
	shellPending := errors.Is(res.Err, command.ErrShellPending)
	// 動作を求めた行は、そこで止まっている。動作がすべて成り立ったら、行の残り（:w|q の q）を、この結果を扱い終えた後に続ける。
	// マクロの再生が誤りで止まったときは、止まる前のキーの操作が溜めた動作と、操作の失敗の両方がある。動作を先に行い、失敗は後に知らせる。
	next, actionsDone := e.runActions(bs, res.Actions, res.Line)
	actionFailed := !actionsDone
	switch {
	case res.Confirm != nil && !actionFailed:
		// Err は確認を求めた E493 なので知らせず、問いを出す（render）。
		e.confirming.ex, e.confirming.at = res.Confirm, e.linePlace(bs)
	case res.Err != nil && !switched && !shellPending && !queryPending && !actionFailed:
		e.reportError(res.Err)
	}
	// 再生の途中なら、外部のコマンドに再生の残りを持たせ、終わった後に続ける。
	var shellRest []command.ReplaySegment
	if shellPending {
		shellRest = res.Remaining
	}
	switch {
	case res.Shell != nil && !actionFailed:
		// :{range}! と :r ! の外部のコマンドを、イベントループを止めずに動かす（FR-81。shell.go）。
		if err := e.startShell(bs, res.Shell, shellRest); err != nil {
			e.showError(err)
			e.endReplay(bs, shellRest, err)
		}
	case shellPending:
		e.endReplay(bs, shellRest, command.ErrFailed) // 左の動作の失敗は、runActions が知らせた
	}
	e.doPendingOpens()
	if switched {
		next = e.switchedTo(res.Err)
	}
	if switched && len(res.Remaining) > 0 {
		if next == bs && !replaced {
			e.endReplay(bs, res.Remaining, command.ErrFailed) // 移った先が無いので、続けられない
			return nil
		}
		return e.handleResult(next, next.state.ContinueReplay(res.Remaining))
	}
	if switched {
		res.Err = nil
	}
	if res.Line != nil && res.Err == nil && !actionFailed {
		return e.continueLine(next, res.Line)
	}
	return res.Err
}

// endReplay は、バッファ bs の State が止めた再生の残り rest を、続けられない理由 err でその場で終える（command.State.AbortReplay）。
// 続きのキーは捨て、. の対象を再生した値（@a）にする（FR-57）。止めた再生の残りは、待ちに持たせるか、続けるか、これで終えるかの
// どれかにする。捨てるだけでは、. の対象が再生の前の変更のままになる。理由は、呼び出し側が知らせる。
//
// req: FR-57
func (e *Editor) endReplay(bs *bufView, rest []command.ReplaySegment, err error) {
	if len(rest) > 0 {
		_ = bs.state.AbortReplay(rest, err)
	}
}

// MaxClipboardEncoded は、ホストのクリップボードへ送るテキストを base64 にした後の大きさの上限（バイト）である（仮。基本設計 4.5）。
// 元のテキストでおよそ 750,000 バイトに当たる。tmux 3.4 が base64 で 1 MiB を超える OSC 52 を黙って捨てた実測（PR #170 のレビュー）による。
// イベントループは、client へ送り終えるのを待たない（internal/server の clientTerm.SetClipboard）。client は端末へ書き終わるまで画面を描けないので、この上限はその時間も抑える。
const MaxClipboardEncoded = 1_000_000

// syncClipboard は、カーソルのあるバッファのレジスターの履歴の先頭が、前に判定したときから変わっていれば、
// その内容を Terminal.SetClipboard でホストのクリップボードへ送る（FR-56、基本設計 4.5）。
// 変わったかは command.Registers.Pushes の値を clipPushes と比べて判定する。1 回の結果の中で何度変わっても、送るのは最後の先頭だけである。
// 行単位のテキストは、Vim と同じく最後に改行を付けて送る。
// 上限を超えた無名のレジスターに置いただけでは Pushes が変わらないので送らない。
// base64 にした大きさが MaxClipboardEncoded を超えるテキストは送らず、送らなかったことをメッセージの行に出す。
// Config.NoClipboard なら送らない（判定した値だけ進める）。
//
// 切り替えの前のバッファの State に保留した拡張機能の結果が書き込んだレジスターは、カーソルのあるバッファの履歴ではないので送らない。
//
// req: FR-56
func (e *Editor) syncClipboard() {
	if e.cur == nil {
		return
	}
	regs := e.cur.state.Registers()
	n := regs.Pushes()
	if n <= e.clipPushes {
		return
	}
	e.clipPushes = n
	if e.cfg.NoClipboard {
		return
	}
	reg, ok := regs.Head()
	if !ok {
		return
	}
	text := reg.Text
	if reg.Linewise {
		text += "\n"
	}
	if n := base64.StdEncoding.EncodedLen(len(text)); n > MaxClipboardEncoded {
		e.message = ui.Message{
			// 要点を先頭に置き、80 桁の端末でも切れない長さにする。
			Text:  fmt.Sprintf("クリップボードへ送りませんでした: 大きすぎます（%d バイト）", len(text)),
			Level: ui.MessageWarning,
		}
		return
	}
	if err := e.term.SetClipboard(text); err != nil {
		e.log.Error("クリップボードへ送れない", "err", err)
	}
}

// reportError は、操作の失敗を知らせる。
// Vim がビープを鳴らすだけの失敗（command.ErrFailed）は知らせない。
// 期限 0 の結果の破棄（command.ErrStale）は、どの操作の結果かを知る applyDeferred が showDiscarded で知らせるので、ここでは知らせない。
func (e *Editor) reportError(err error) {
	var stopped *lineStoppedError
	switch {
	case errors.As(err, &stopped):
		e.tellStopped(stopped) // 動作は成り立ったので、誤りではなく警告として出す
	case errors.Is(err, command.ErrFailed), errors.Is(err, command.ErrStale):
		e.log.Debug("操作の失敗", "err", err)
	case errors.Is(err, command.ErrInterrupted):
		e.message = infoMessage("中断しました")
	default:
		e.showError(err)
	}
}
