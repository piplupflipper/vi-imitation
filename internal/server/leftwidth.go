package server

import (
	"context"
	"maps"
	"sync"
	"time"

	"github.com/piplupflipper/vi-imitation/internal/editor"
	"github.com/piplupflipper/vi-imitation/internal/mux"
)

// leftWidthWait は、見比べの版のペインを開き直すときに、前の版のペインの編集の client が終わるのを待つ上限である（仮。#735）。
// 拡張機能は前の版を閉じた（buffer/dispose）直後に次の版で diff/start を送るので、前の版の client の接続が閉じる前に分割が始まりうる。
// 閉じる直前の幅は、その client が終わったときに決める（leftWidths.leave）ので、終わるのを待つ。tmux の層の閉じかけの待ち
// （internal/mux の leftCloseWait）と同じ 500 ms にした。
const leftWidthWait = 500 * time.Millisecond

// leftWidths は、herdr app の中で、見比べの版のペイン（左に開く SplitOptions.Transient のペイン。diff/start）を開き直すときに戻す幅を
// 覚える（#735。FR-450）。
//
// herdr app は、閉じたペインの幅を左隣（変更ファイルの木など）へ渡すことがあり、版を開き直すたびにファイルのペインを半分に割るので、
// ファイルのペインが狭まり続けた（2026-12-21 のオーナーの記録で、割り直した後のファイルのペインが 84、94、45 桁）。
// どのペインへ渡すかの規則は分かっていない。
// そこで、版のペインが閉じる直前の、版とファイルのペインの桁を覚え、次にファイルのペインの左に版を開くときに、mod に割った後の 2 つのペインを
// その桁へ合わせさせる（mux.SplitOptions.Restore。mod の fitRestore）。利用者が版を開いている間に手で境目を動かした幅は、閉じる直前の幅に
// 入るので残る。
//
// 桁は、server に繋いだ client（編集の client と、pane/open の部品の client）が Hello と端末の大きさの変化で知らせる端末の幅である
// （client の端末は herdr app のペインの端末なので、mod が hc で読む桁と同じである）。hc を呼ばずに済み、版のペインが閉じるまでの時間を延ばさない。
// 版のペインの client が終わるときを閉じる直前とみなし、そのときの版とファイルのペインの client の幅と、ほかの client（木など）の幅を決める
// （freezeLocked）。ほかの client の幅は、mod が、閉じた版の幅をどのペインが受け取ったかを確かめるのに使う（mux.SplitRestore.Others）。
// 拡張機能が版を閉じたとき（server が版の client を終わらせる。ふつうの経路）は、server が終わらせ始めた時点（ending）の幅をそのまま使う。
// ペインが閉じて幅がファイルのペインや木へ渡るのは、client が終わって端末が終わった後なので、この時点の幅は版が閉じる前の幅である。
// 利用者が herdr app で版のペインを直接閉じた（client が端末の終わりで切れた。leave だけが来る）ときは、閉じた版の幅を受け取ったファイルの
// ペインや木の幅の知らせが、版の client の終わりより先に届くことがある。このときだけ、終わる前の leftWidthRecent の内に、今の版を開いた
// 後で広がった client は、広がる前の幅を覚える。同じ間に版の client 自身の幅も変わっていれば、利用者が境目を動かしたとみて戻さない
// （PR #739 のレビューの必須 1 と 3 回目のレビューの必須 1 へのオーケストレータの規則）。
// 版を開く分割が終わってから leftWidthRecent の内に版が閉じたときは、どちらの経路でも、知らせ（分割と mod の合わせの途中の桁）を使わず、
// 幅を戻す分割ならその結果の桁を覚え、戻さなかった分割なら覚えない（opened。PR #739 の再レビューの必須 1）。
//
// 覚えた幅は server のプロセスの中だけに持つ。server を起動し直したら忘れ、次に版を閉じるまでは今までどおり半分に割る。
// ポップアップの中の client（Hello.InPopup）の Pane は下のペインを指すので、数えない。
type leftWidths struct {
	mu sync.Mutex
	// clients は、繋いでいる client ごとの、ペインの識別子と端末の幅（桁。知らなければ 0）である。
	clients map[editor.ClientID]paneCols
	// memos は、版を開いた元のペイン（ファイルのペイン）ごとの、開いた版のペインと、閉じる直前の幅である。
	memos map[string]*leftWidthMemo
	// changed は、client が終わるたびに閉じて作り直す（take が、版の client が終わるのを待つ）。
	changed chan struct{}
	// now は、今の時刻を返す。テストは差し替える。
	now func() time.Time
}

// leftWidthRecent は、版の client が終わる前のこの長さの内に広がった client の幅を、閉じた版の幅を受け取った後の幅とみて、
// 広がる前の幅を覚える長さである（仮。#735）。利用者が版のペインを直接閉じたとき、herdr app がペインを閉じてから隣の端末の大きさを
// 変え、その知らせが届くまでと、版の client が端末の終わりで切れるまでの差を見込んだ。
const leftWidthRecent = time.Second

// paneCols は、client のペインと端末の幅である。prev と at は、幅が最後に変わる前の幅と、変わった時刻である（変わっていなければ 0 と零値）。
type paneCols struct {
	pane string
	cols int
	prev int
	at   time.Time
}

// recent は、c の幅が、時刻 now の前の leftWidthRecent の内に、時刻 since より後で変わったかを返す。
func (c paneCols) recent(now, since time.Time) bool {
	return c.prev > 0 && c.at.After(since) && now.Sub(c.at) < leftWidthRecent
}

// settled は、c の幅のうち、版の client が server の外で終わった（利用者が版のペインを直接閉じた）時刻 now に、版が閉じる前の幅を返す。
// 今の版を開く分割が終わった時刻 since より後で、now の前の leftWidthRecent の内に広がっていれば、広がる前の幅である（閉じた版の幅を
// 受け取った広がり）。since より前の広がり（前の回に閉じた版の幅を受け取った広がり）は戻さない（PR #739 の 3 回目のレビューの必須 1）。
func (c paneCols) settled(now, since time.Time) int {
	if c.recent(now, since) && c.cols > c.prev {
		return c.prev
	}
	return c.cols
}

// leftWidthMemo は、leftWidths が元のペインごとに覚える値である。
type leftWidthMemo struct {
	// version は、元のペインの左に開いた版のペインの識別子（herdr app の端末の番地）である。
	version string
	// closed は、版のペインの client が終わり、newCols と fromCols を決めたことを表す。
	closed bool
	// newCols と fromCols は、版のペインの client が終わったときの、版とファイルのペインの client の幅である。
	newCols, fromCols int
	// others は、版のペインの client が終わったときの、ほかの client のペインごとの幅である。
	others map[string]int
	// openedAt は、版を開く分割が終わった時刻である（opened）。result は、幅を戻す分割（Restore 付き）の結果の、版とファイルのペインの桁で、
	// 幅を戻さなかった分割（初めての分割など）では nil である。
	openedAt time.Time
	result   *splitResult
}

// splitResult は、幅を戻す分割の結果の、版とファイルのペインの桁である（#735。PR #739 の再レビューの必須 1）。
type splitResult struct {
	newCols, fromCols int
}

func newLeftWidths() *leftWidths {
	return &leftWidths{clients: map[editor.ClientID]paneCols{}, memos: map[string]*leftWidthMemo{}, changed: make(chan struct{}), now: time.Now}
}

// join は、client id（ペイン pane、端末の幅 cols。知らなければ 0）が繋いだことを覚える。pane が空なら覚えない。
func (w *leftWidths) join(id editor.ClientID, pane string, cols int) {
	if w == nil || pane == "" {
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	w.clients[id] = paneCols{pane: pane, cols: max(cols, 0)}
}

// resize は、client id の端末の幅が cols に変わったことを覚える（変わる前の幅と時刻も覚える）。
func (w *leftWidths) resize(id editor.ClientID, cols int) {
	if w == nil || cols <= 0 {
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if c, ok := w.clients[id]; ok && c.cols != cols {
		c.prev, c.at, c.cols = c.cols, w.now(), cols
		w.clients[id] = c
	}
}

// ending は、server が client id を終わらせ始めたことを覚える（拡張機能の buffer/dispose などで版の client を終わらせる、ふつうの経路。
// clientTerm.Exit と end）。そのペインが覚えた版のペインなら、この時点の幅で閉じる直前の幅を決め（freezeLocked の byServer）、その後に
// 届く大きさの知らせでは覚え直さない。server が終わらせるとき、版のペインが閉じて幅が渡るのは client が終わって端末が終わった後なので、
// この時点の幅は版が閉じる前の幅である（PR #739 の 3 回目のレビューの必須 1 へのオーケストレータの規則 1）。2 回目からは何もしない。
//
// req: FR-450
func (w *leftWidths) ending(id editor.ClientID) {
	if w == nil {
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if _, ok := w.clients[id]; !ok {
		return
	}
	if w.freezeLocked(id, true) {
		close(w.changed)
		w.changed = make(chan struct{})
	}
}

// leave は、client id が終わったことを覚える。そのペインが覚えた版のペインで、まだ閉じる直前の幅を決めていなければ（server の外で
// 版の client が終わった。利用者が版のペインを直接閉じた）、ここで決める（freezeLocked）。
// そのペインがファイルのペインで、同じペインのほかの client が無ければ、そのペインに覚えた値を捨てる。2 回目からは何もしない。
//
// req: FR-450
func (w *leftWidths) leave(id editor.ClientID) {
	if w == nil {
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	c, ok := w.clients[id]
	if !ok {
		return
	}
	w.freezeLocked(id, false)
	delete(w.clients, id)
	if !w.paneLiveLocked(c.pane) {
		delete(w.memos, c.pane)
	}
	close(w.changed)
	w.changed = make(chan struct{})
}

// freezeLocked は、client id のペインが覚えた版のペインなら、版とファイルのペインの幅と、ほかの client のペインの幅を、閉じる直前の幅に
// 決め、決めたら true を返す。ファイルのペインの幅を知らなければ（ファイルのペインの client が先に終わった）、覚えた値を捨てる。
// w.mu を持って呼ぶ。
//
// 幅の選び方は次のとおりである。
//   - 版を開く分割が終わってから leftWidthRecent の内に閉じたら、知らせ（分割と mod の合わせの途中の桁）を使わず、幅を戻す分割ならその
//     結果の桁にし、戻さなかった分割なら覚えない（PR #739 の再レビューの必須 1。オーケストレータの規則 3）
//   - byServer（server が版の client を終わらせ始めた。ending）なら、今の幅をそのまま使う（規則 1）
//   - server の外で終わったなら、閉じた版の幅を受け取った後の幅を避けるため、ファイルのペインとほかの client は paneCols.settled の幅にする。
//     ただし、同じ leftWidthRecent の内に版の client 自身の幅が変わっていれば（利用者が境目を動かした。版のペインを直接閉じるときは、
//     版の端末は大きさを変えずに終わる）、今の幅をそのまま使う（規則 2）
func (w *leftWidths) freezeLocked(id editor.ClientID, byServer bool) bool {
	c := w.clients[id]
	now := w.now()
	frozen := false
	for from, m := range w.memos {
		if m.closed || m.version != c.pane {
			continue
		}
		plain := byServer || c.recent(now, time.Time{})
		pick := func(o paneCols) int {
			if plain {
				return o.cols
			}
			return o.settled(now, m.openedAt)
		}
		n, f := c.cols, w.colsLocked(from, id, pick)
		if now.Sub(m.openedAt) < leftWidthRecent {
			// 版を開く分割が終わってから leftWidthRecent の内に版が閉じた。この間に届く大きさの知らせは、分割と mod の合わせの途中の桁
			// （半分に割った直後の桁など）でありうるので使わない。幅を戻す分割なら、その結果の桁を覚え、戻さなかった分割（初めての
			// 分割など）なら覚えない（次は今までどおり半分に割る。オーケストレータの規則）。
			if m.result == nil {
				delete(w.memos, from)
				continue
			}
			n, f = m.result.newCols, m.result.fromCols
		}
		if n <= 0 || f <= 0 {
			delete(w.memos, from)
			continue
		}
		m.closed, m.newCols, m.fromCols = true, n, f
		m.others = map[string]int{}
		for oid, o := range w.clients {
			if oid == id || o.pane == c.pane || o.pane == from || o.cols <= 0 {
				continue
			}
			m.others[o.pane] = pick(o)
		}
		frozen = true
	}
	return frozen
}

// colsLocked は、ペイン pane の client（except を除く）の幅を pick で選んで返す。無いか知らなければ 0 を返す。w.mu を持って呼ぶ。
func (w *leftWidths) colsLocked(pane string, except editor.ClientID, pick func(paneCols) int) int {
	for id, c := range w.clients {
		if id != except && c.pane == pane && c.cols > 0 {
			return pick(c)
		}
	}
	return 0
}

// paneLiveLocked は、ペイン pane の編集の client が繋いでいるかを返す。w.mu を持って呼ぶ。
func (w *leftWidths) paneLiveLocked(pane string) bool {
	for _, c := range w.clients {
		if c.pane == pane {
			return true
		}
	}
	return false
}

// opened は、ペイン from の左に版のペイン version を開く分割が終わったことを覚える（前に覚えた値は置き換える）。version が空なら、
// 覚えた値を捨てる。result は、幅を戻す分割の結果の版とファイルのペインの桁で、戻さなかった分割では nil である。
// 分割が終わってから leftWidthRecent の内に版が閉じたら、client の大きさの知らせでなく result を閉じる直前の幅にする（leave。
// PR #739 の再レビューの必須 1。開き直してすぐ版が閉じると、mod の合わせで広がる前の半分の桁を覚え、ファイルのペインが狭まり続けた）。
//
// req: FR-450
func (w *leftWidths) opened(from, version string, result *splitResult) {
	if w == nil || from == "" {
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if version == "" {
		delete(w.memos, from)
		return
	}
	w.memos[from] = &leftWidthMemo{version: version, openedAt: w.now(), result: result}
}

// resized は、拡張機能の pane/resize が、ペイン（識別子ごとの桁 cols）の幅を変え終えたことを覚える（#736。FR-451）。
//
//   - そのペインの client の幅を cols にし、「広がる前の幅」（paneCols の prev と at）を消す。動かした後の幅は利用者の頼んだ幅で、
//     閉じた版の幅を受け取った広がりではないので、この後に利用者が版を直接閉じても、広がる前の幅へ戻さない
//   - 版が開いている覚えた値（closed でない）で、版かファイルのペインを動かしたなら、分割の結果（result）を動かした後の桁に置き換える。
//     版を開く分割が終わってから leftWidthRecent の内に版が閉じたときも、動かす前の分割の結果へは戻さない
//   - 版が閉じている覚えた値で、ファイルのペインかほかのペイン（others）を動かしたなら、覚えた値を捨てる。閉じる直前の幅は動かす前の並びの
//     ものなので、次に版を開くときは今までどおり半分に割る（版とファイルが同じ幅になる。拡張機能が頼んだ並びを崩さない）
//
// req: FR-451
func (w *leftWidths) resized(cols map[string]int) {
	if w == nil || len(cols) == 0 {
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	for id, c := range w.clients {
		if n := cols[c.pane]; n > 0 {
			c.cols, c.prev, c.at = n, 0, time.Time{}
			w.clients[id] = c
		}
	}
	plain := func(c paneCols) int { return c.cols }
	for from, m := range w.memos {
		touched := cols[from] > 0 || cols[m.version] > 0
		for p := range m.others {
			touched = touched || cols[p] > 0
		}
		switch {
		case !touched:
		case m.closed:
			delete(w.memos, from)
		default:
			n, f := cols[m.version], cols[from]
			if n <= 0 {
				n = w.colsLocked(m.version, 0, plain)
			}
			if f <= 0 {
				f = w.colsLocked(from, 0, plain)
			}
			if n > 0 && f > 0 {
				m.result = &splitResult{newCols: n, fromCols: f}
			}
		}
	}
}

// take は、ペイン from の左に版を開き直すときに戻す幅を返す。why は、記録に書く、戻すかどうかの理由である。
// 戻す幅が無ければ（前に開いていない、閉じる直前の幅を知らない）、零値と、"none" か "unknown" を返す。
// 前の版のペインの client がまだ繋いでいれば、wait まで終わるのを待ち（ctx が終わればやめる）、終わらなければ零値と "open" を返す。
// 前の版のペインの client が繋いでおらず、終わったことも知らない（client が繋ぐ前に終わったなど）ときは、待たずに "unknown" を返す。
// 戻す幅があれば、それ（ほかの client のペインの閉じる直前の幅 Others を含む）と "restore" を返す。覚えた値は消さない
// （次の版を開いたら opened が置き換える）。
//
// req: FR-450
func (w *leftWidths) take(ctx context.Context, from string, wait time.Duration) (mux.SplitRestore, string) {
	if w == nil || from == "" {
		return mux.SplitRestore{}, "none"
	}
	timer := time.NewTimer(wait)
	defer timer.Stop()
	for {
		w.mu.Lock()
		m, ok := w.memos[from]
		if !ok {
			w.mu.Unlock()
			return mux.SplitRestore{}, "none"
		}
		if m.closed {
			r := mux.SplitRestore{New: m.newCols, Target: m.fromCols, Gone: m.version, Others: maps.Clone(m.others)}
			w.mu.Unlock()
			return r, "restore"
		}
		if !w.paneLiveLocked(m.version) {
			w.mu.Unlock()
			return mux.SplitRestore{}, "unknown"
		}
		changed := w.changed
		w.mu.Unlock()
		select {
		case <-changed:
		case <-timer.C:
			return mux.SplitRestore{}, "open"
		case <-ctx.Done():
			return mux.SplitRestore{}, "open"
		}
	}
}
