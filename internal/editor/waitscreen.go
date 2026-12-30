package editor

import (
	"slices"

	"github.com/piplupflipper/vi-imitation/internal/buffer"
)

// 外部のコマンドの実行（shellJob）と、再生中の拡張機能の問い合わせ（replayWait）の間に、カーソルのある画面が替わったときの扱い
// （#1149、#1150、#1158。基本設計 4.9、5.4）。
//
// 待つ間に、拡張機能、MCP、別の client が、画面かバッファを替えることがある。替わっていれば、待ちを始めた画面に向けた残り（マクロ、
// キーマップの右辺、待つ間に打ったキー）を続けると、利用者の意図しない本文を書き換えるので、残りを止め、先に打ったキーを捨てる。
//
// 先に打ったキーのうち捨てるのは、画面が替わる前に受け取ったものだけである。替わった後のキーは、新しい画面を見て打ったものである。
// ただし、:! で端末をコマンドに渡している間は、エディタの画面が端末に出ていないので、替わった後のキーも捨てる（shellJob.unseen）。
//
// 替わった時点は、イベントループの周回の始めに、前の周回の画面と比べて記録する（noteWaits）。タブ、窓、本文、バッファの開閉を変える処理は
// どれもイベントループの上で動くので、個々の処理に記録を足さなくても漏れない。
//
// 残りを続けるかは、待ちが終わった時点の画面で決める（shellMoved、replayMoved）。待つ間に替わっても、終わるまでに戻っていれば続ける。

// waitScreen は、待ちを始めたときの、読み込んでいる client のカーソルのある画面である。
type waitScreen struct {
	// home は、カーソルのあるタブ（ポップアップかペインの中で始めたなら、その下のタブ）、homePath は、そのファイルのパスである。
	// 名前の無い空のバッファは、別のファイルを開くときに使い回すので、パスも比べる（stays）。
	home     *bufferState
	homePath string
	// from は、フォーカスのあったポップアップかペインである。無ければ nil。comp は、そこで打った部品の client である（typedComp）。
	from *floatState
	comp *component
	// since は、そのときの Editor.floatSeq である。これより番号の大きい窓は、待つ間に開いた。
	since uint64
	// anyCursor は、待ちを始めたバッファのカーソルが動いても、残りを続けてよいことを表す（:r ! と :{範囲}!。終わったときに、カーソルの位置を
	// 自分で決める）。見比べ（:diffsplit）では、相手の側を動かすだけで、待っている側のカーソルも動く。
	anyCursor bool
	// start と seen は、待ちを始めたときと、最後に見たときの画面の状態である（noteWait）。まだ見ていなければ nil である。
	start, seen *screenState
}

// screenState は、替わったかを比べる、画面と、待ちを始めたバッファの状態である。
type screenState struct {
	shownScreen
	waitedBuffer
}

// shownScreen は、利用者に見えている画面である。cur と path は、カーソルのあるバッファと、そのファイルのパス、float は、フォーカスのある
// ポップアップである。
type shownScreen struct {
	cur   *bufferState
	path  string
	float *floatState
}

// waitedBuffer は、待ちを始めたバッファの状態である。open は、開いているか、version と cursor は、バージョン番号とカーソルである。
// カーソルの位置を問わない待ち（waitScreen.anyCursor）では、cursor は零値である。
type waitedBuffer struct {
	open    bool
	version uint64
	cursor  buffer.Position
}

// waitScreen は、読み込んでいる client の、今のカーソルのある画面を返す。
func (e *Editor) waitScreen() waitScreen {
	s := waitScreen{home: e.tab(), comp: e.typedComp(), since: e.floatSeq}
	s.homePath = s.home.path
	if f := e.float; f != nil && f.focused {
		s.from = f
	}
	return s
}

// fromPane は、分割したペインの中で始めた待ちかを返す。
func (s *waitScreen) fromPane() bool { return s.from != nil && s.from.pane }

// changed は、待ちを始めたバッファの本文かカーソルが、始めたときから変わったかを返す。バッファが閉じていれば false である。
func (s *waitScreen) changed(now screenState) bool {
	return s.start != nil && now.open && (now.version != s.start.version || now.cursor != s.start.cursor)
}

// screenOf は、バッファ bs で始めた待ち s について、client c の今の画面と、bs の状態を返す。
func (e *Editor) screenOf(c *clientView, bs *bufferState, s *waitScreen) screenState {
	v := e.viewOf(c)
	now := screenState{shownScreen{cur: v.cur}, waitedBuffer{open: slices.Contains(e.bufs, bs)}}
	if v.cur != nil {
		now.path = v.cur.path
	}
	if v.float != nil && v.float.focused {
		now.float = v.float
	}
	if now.open {
		now.version = bs.buf.Version()
		if !s.anyCursor {
			now.cursor = bs.state.Cursor()
		}
	}
	return now
}

// waitTarget は、待つ間に、待ちの相手（問い合わせた拡張機能）が移った先である。続きをそこで働かせてよい。外部のコマンドの待ちには無い。
type waitTarget struct {
	// ext は拡張機能の ID、opened は、その拡張機能が editor/open で最後に移ったタブである。
	ext    string
	opened *bufferState
}

// stays は、待ち s の後の残りを、client c のカーソルのある画面で続けてよいかを返す。
// よいのは、手で同じキーを打ったときと同じ画面に残りのキーが入るとき、つまり次のどれかのときである。
//
//   - 待ちを始めたポップアップかタブのままか、ポップアップが閉じて、その下のタブに戻った
//   - 待ちの相手 to が、待つ間に開いた窓かファイルに移った
//
// ほかの拡張機能や MCP が画面を替えていたら、残りのキーが、利用者の意図しない本文を書き換える。待ちの相手が開いた窓でも、
// 残りのキーが窓を閉じると下のタブに入るので、窓の下のタブも確かめる。
//
// req: FR-19, FR-81
func (e *Editor) stays(c *clientView, s *waitScreen, to waitTarget) bool {
	expects := func(bs *bufferState) bool {
		return bs == s.home && bs.path == s.homePath || to.opened != nil && bs == to.opened
	}
	v := e.viewOf(c)
	if expects(v.cur) {
		return true
	}
	f := v.float
	return f != nil && f.focused && (f == s.from || to.ext != "" && f.ext == to.ext && f.id > s.since) && expects(f.base)
}

// noteWaits は、待っている client の画面が前の周回から替わっていれば、列にあるキーに、画面が替わる前に受け取った印を付ける。
// Run が周回の始めに呼ぶ。待ちの終わりを扱う処理も、始めに呼ぶ。
//
// req: FR-19, FR-81
func (e *Editor) noteWaits() {
	if job := e.shell; job != nil && job.save == nil && job.home != nil {
		if job.reclaimed {
			// 利用者が、待つだけの client のタブを編集している。画面は見えていて、キーは処理しているので、端末を返すまでは比べない。
			job.seen, job.unseen = nil, false
		} else if e.noteWait(job.client, job.bs, &job.waitScreen, func() bool { return e.shellMoved(job) }) {
			job.unseen = job.terminal
		}
	}
	for _, c := range e.clients {
		if w := c.replay; w != nil && w.held {
			e.noteWait(c, w.bs, &w.waitScreen, func() bool { return e.replayMoved(w) })
		}
	}
}

// noteWait は、バッファ bs で始めた client c の待ち s について、noteWaits の処理をする。moved は、残りを続けられない画面に替わったかを返す。
//
// 印を付けるのは、利用者に見えているものが替わったときだけである。カーソルのある画面が別のファイルに替わった後は、裏の bs が変わっても、
// 利用者はその画面を見て打っている。裏の変化は、残りを続けるか（moved）の判断だけに使う。
// 続けられる替わり方（ポップアップが閉じて下のタブに戻った、待ちの相手が移った）でも、印を付けない。印を付ける替わり方なら true を返す。
func (e *Editor) noteWait(c *clientView, bs *bufferState, s *waitScreen, moved func() bool) bool {
	if c.detached {
		return false
	}
	now := e.screenOf(c, bs, s)
	if s.start == nil {
		s.start = &now
	}
	seen := s.seen
	s.seen = &now
	if seen == nil || *seen == now {
		return false
	}
	// 分割したペインは、元のタブとは別に出ているので、開いていれば見えている。
	shown := now.cur == bs || s.fromPane()
	if now.shownScreen == seen.shownScreen && !shown || !moved() {
		return false
	}
	e.keys.markPassed(inputSource{c, s.comp})
	return true
}

// settleTyped は、client c の待ち s が終わったときに呼び、残りを止めるなら（moved）、画面が替わる前に受け取ったキーを捨てて、
// 捨てたものがあったかを返す。unseen なら、替わった後に受け取ったキーも捨てる。
// ほかの部品の client（別のペイン）で受けたものは、画面が替わっても、受けた部品が処理するので残す（inputSource）。
//
// 続けるときも、印は外さなくてよい。残ったキーが次の待ちまで残っても、その待ちの間に画面が替わる前に受け取ったものだからである。
func (e *Editor) settleTyped(c *clientView, s *waitScreen, moved, unseen bool) bool {
	src := inputSource{c, s.comp}
	return moved && e.keys.dropDest(func(k keyInput) bool { return (k.passed || unseen) && src.has(k) })
}

// markPassed は、列の中と、取っておいているもの（closingInput）の中の、画面 src で受けた入力に、画面が替わる前に受け取った印を付ける。
func (q *keyQueue) markPassed(src inputSource) {
	q.mu.Lock()
	defer q.mu.Unlock()
	mark := func(items []keyInput) {
		for i, k := range items {
			if src.has(k) {
				items[i].passed = true
			}
		}
	}
	mark(q.items)
	for _, cl := range q.closing {
		mark(cl.kept)
	}
}
