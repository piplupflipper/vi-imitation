package server

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"strconv"
	"sync"
	"time"

	"github.com/piplupflipper/vi-imitation/internal/editor"
	"github.com/piplupflipper/vi-imitation/internal/mux"
)

// herdr app の中で、中央のポップアップの部品の client を前もって起動して待たせる（ウォームスタンバイ。#459。FR-332、FR-333）。
//
// #452 の作りでは、中央のポップアップを開くたびに、mod に依頼を書き、mod が気づき、hc run で窓の端末を起動し、その中で部品の client が
// 起動して server に繋ぐのを順に待つ。2026-11-27 のオーナーの記録では、mod に頼んでから部品の client が繋ぐまでが 380〜920 ms だった。
// このため server は、mod が popup_show（既に動いている端末を窓に出す。mux.HerdrAppShowOp）を知っていれば、
// 部品の ID の無い部品の client を、画面に出さない端末（mux.PopupStandby の StartTerminal。herdr.* のラベルを付けない hc run）の中で 1 つ起動し、
// server に繋がせて待たせる。中央のポップアップを開くときは、待たせた client に部品を繋いでから（editor.Editor.AttachComponent）、
// mod にその端末を窓に出させる（mux.PopupStandby の ShowPopupTerminal）。新しい端末と client の起動を待たない。使ったら、次の 1 つを裏で起動する。
//
// 待たせる client は、部品の ID の代わりに、server が振った待ちの番号（standbyViewBase 以上。editor の部品の ID と重ならない）を
// -popup で渡して起動する。server は、Hello の View がこの番号の部品の client を、部品に繋がずに持っておく（herdrStandby.offer）。
//
// 待たせた client が無い、使えない（繋いでいない、接続が切れた、端末の番地が分からない）ときは、#452 の手順（mod が hc run する）に戻る。
// mod が popup_show を知らない（古い mod）ときは、待たせる client を起動しない。
// 待たせた client と端末は、server が終わるとき（Serve の終わりと Close）、herdr app の外になったとき（server の環境で mux.Detect が
// herdr app でない）、mod が無いか popup_show を知らないと分かったときに片付ける。tmux と CLI の herdr の中では作らない（withMux）。

// standbyViewBase は、待たせる部品の client に渡す待ちの番号の始まりである。editor の部品の ID（1 から数える連番）とは重ならない。
const standbyViewBase = uint64(1) << 62

// standbyConnectWait は、待たせる client の端末を起動してから、client が server に繋ぐのを待つ上限である（仮）。
// 過ぎたら、その端末を終わらせ、standbyRetry の間は起動し直さない。
const standbyConnectWait = 10 * time.Second

// standbyRetry は、待たせる client を起動できなかったとき（hc run の誤り、繋がない、繋いですぐ切れた）に、起動し直さない間である（仮）。
// 起動できない環境で、開くたびに hc run を重ねないためである。
const standbyRetry = time.Minute

// standbyQuickGone は、待たせた client が繋いでからこの間に切れたら、起動できなかったものとして standbyRetry の間は起動し直さない長さである（仮）。
const standbyQuickGone = 2 * time.Second

// standbyKillTimeout は、待たせた client の端末を hc kill で終わらせるのを待つ上限である。
const standbyKillTimeout = 2 * time.Second

// standby は、待たせる部品の client の 1 つである。
type standby struct {
	// token は、待ちの番号（Hello の View）である。
	token uint64
	// term は、client の動く端末の番地である。hc run が戻るまで空である。
	term string
	// launched は、起動を始めた時刻、connected は、client が繋いだ時刻である（繋ぐまではゼロ）。
	launched, connected time.Time
	// conn は、繋いだ client の接続である。繋ぐまでは nil である。
	conn *clientTerm
	// connectedCh は、client が繋いだら閉じる（start が繋ぐのを待つのをやめる）。
	connectedCh chan struct{}
	// stop は、待つ間の入力を読む goroutine（watch）を止める。done は、その goroutine が終わったら閉じる。
	stop, done chan struct{}
	// gone は、待つ間に client の入力が閉じた（client が終わった）ことを表す。watch が書き、done の後に読む。
	gone bool
}

// herdrStandby は、待たせる部品の client を持つ。待たせるのは高々 1 つである。メソッドは並行に呼んでよい。
type herdrStandby struct {
	// launch は、待ちの番号 token の部品の client を、画面に出さない端末で起動し、端末の番地を返す（Server.launchStandby）。
	launch func(ctx context.Context, token uint64) (string, error)
	// kill は、端末 term を終わらせる（mux.Mux.ClosePane）。
	kill func(ctx context.Context, term string) error
	// ctx は、起動に渡す ctx の元を返す（Server.muxContext。server の終わりで hc run を打ち切る）。
	ctx func() context.Context
	// usable は、待たせてよい環境（server の環境が herdr app の中）かを返す。
	usable func() bool
	log    *slog.Logger
	// trace は、調べるための記録を書く関数である（Server.trace）。nil なら書かない。
	trace func(event string, kv ...any)
	// onPanic は、起動と待つ間の入力を読む goroutine の panic で呼ぶ関数である（recoverPanic）。
	onPanic func()

	// wg は、起動と待つ間の入力を読む goroutine である。wait で待つ。
	wg sync.WaitGroup
	// quit は、close で閉じる（start が繋ぐのを待つのをやめる）。newHerdrStandby で作る。
	quit     chan struct{}
	quitOnce sync.Once

	mu sync.Mutex
	// enabled は、mod が popup_show を知っていると分かっていることを表す。
	enabled bool
	// closed は、server が終わったことを表す。以後は起動しない。
	closed bool
	// seq は、待ちの番号の連番である。
	seq uint64
	// cur は、起動中か待たせている client である。無ければ nil である。
	cur *standby
	// retryAt は、起動し直してよくなる時刻である。
	retryAt time.Time
}

// termOf は、sb の端末の番地を返す。番地は start が h.mu を持って書くので、h.mu を持たずに読む箇所はこれで読む。
func (h *herdrStandby) termOf(sb *standby) string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return sb.term
}

// tracef は、h.trace があれば記録を書く。
func (h *herdrStandby) tracef(event string, kv ...any) {
	if h.trace != nil {
		h.trace(event, kv...)
	}
}

// setEnabled は、mod が popup_show を知っているか（on）を覚える。知っていれば、待たせる client が無いときに起動する。
// 知らなければ（mod が無い、古い）、待たせている client と端末を片付ける。
//
// req: FR-332, FR-333
func (h *herdrStandby) setEnabled(on bool) {
	h.mu.Lock()
	h.enabled = on
	var drop *standby
	if !on {
		drop, h.cur = h.cur, nil
	} else {
		h.ensureLocked()
	}
	h.mu.Unlock()
	if drop != nil {
		h.tracef("standby_drop", "token", drop.token, "terminal", h.termOf(drop), "reason", "disabled")
		h.discard(drop)
	}
}

// used は、待たせた client を使った後（使えなかった後を含む）に呼び、次の 1 つを起動する。
//
// req: FR-332
func (h *herdrStandby) used() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.ensureLocked()
}

// ensureLocked は、待たせてよく、待たせる client が無く、起動し直してよければ、別の goroutine で起動を始める。h.mu を持って呼ぶ。
// herdr app の外になっていれば（usable が false）、起動しない。
func (h *herdrStandby) ensureLocked() {
	if h.closed || !h.enabled || h.cur != nil || time.Now().Before(h.retryAt) {
		return
	}
	if h.usable != nil && !h.usable() {
		return
	}
	h.seq++
	sb := &standby{token: standbyViewBase + h.seq, launched: time.Now(), connectedCh: make(chan struct{})}
	h.cur = sb
	h.wg.Add(1)
	go h.start(sb)
}

// start は、sb の client を起動する。起動できなければ standbyRetry の間は起動し直さない。
// 起動が戻る前に sb を手放していれば（server の終わり、mod が無い）、起動した端末を終わらせる。
// 繋ぐのを standbyConnectWait まで待ち、繋がなければ端末を終わらせる。
func (h *herdrStandby) start(sb *standby) {
	defer h.wg.Done()
	defer recoverPanic(h.onPanic)
	ctx, cancel := context.WithTimeout(h.ctx(), standbyConnectWait)
	term, err := h.launch(ctx, sb.token)
	cancel()
	h.tracef("standby_launch", "token", sb.token, "terminal", term, "err", err, "ms", msSince(sb.launched))
	h.mu.Lock()
	if err != nil {
		if h.cur == sb {
			h.cur = nil
			h.retryAt = time.Now().Add(standbyRetry)
		}
		h.mu.Unlock()
		h.log.Info("herdr app のポップアップの部品の client を前もって起動できない", "err", err)
		return
	}
	sb.term = term
	if h.cur != sb {
		h.mu.Unlock()
		h.killTerm(term)
		return
	}
	h.mu.Unlock()
	timer := time.NewTimer(standbyConnectWait)
	defer timer.Stop()
	select {
	case <-timer.C:
	case <-sb.connectedCh:
		return
	case <-h.quit:
		return
	case <-h.ctx().Done():
		return
	}
	h.mu.Lock()
	late := h.cur == sb && sb.conn == nil
	if late {
		h.cur = nil
		h.retryAt = time.Now().Add(standbyRetry)
	}
	h.mu.Unlock()
	if late {
		h.tracef("standby_drop", "token", sb.token, "terminal", term, "reason", "no connection")
		h.killTerm(term)
	}
}

// offer は、部品の client の接続 t の Hello の View が待ちの番号（standbyViewBase 以上）なら、その client を待たせて true を返す。
// 待ちの番号でなければ、何もせずに false を返す（呼び出し側が部品に繋ぐ）。
// 待ちの番号でも、起動中の client の番号でなければ（手放した後に繋いだ、server が終わった）、t を終わらせて true を返す。
//
// req: FR-332
func (h *herdrStandby) offer(view uint64, t *clientTerm) bool {
	if view < standbyViewBase {
		return false
	}
	h.mu.Lock()
	sb := h.cur
	if h.closed || sb == nil || sb.token != view || sb.conn != nil {
		h.mu.Unlock()
		h.tracef("standby_reject", "token", view)
		t.end("")
		return true
	}
	sb.conn = t
	sb.connected = time.Now()
	close(sb.connectedCh)
	// 繋いだときの桁と行は、待つ間の入力を読む goroutine が書き替える前に読む。
	cols, rows := t.width, t.height
	h.watchLocked(sb)
	term := sb.term
	h.mu.Unlock()
	h.tracef("standby_ready", "token", sb.token, "terminal", term, "cols", cols, "rows", rows, "ms", msSince(sb.launched))
	return true
}

// watchLocked は、待たせる間の sb の client の入力を読む goroutine を始める。h.mu を持って呼ぶ。
// 画面に出ていない端末なのでキーは届かないが、届いたら捨てる。大きさの変化は覚え、部品に繋ぐときの大きさにする。
// 入力が閉じたら（client が終わった）、sb を手放して端末を終わらせ、次の 1 つを起動する。
func (h *herdrStandby) watchLocked(sb *standby) {
	sb.stop, sb.done = make(chan struct{}), make(chan struct{})
	h.wg.Add(1)
	go func() {
		defer h.wg.Done()
		defer close(sb.done)
		defer recoverPanic(h.onPanic)
		for {
			select {
			case <-sb.stop:
				return
			case ev, ok := <-sb.conn.Input():
				if !ok {
					sb.gone = true
					h.gone(sb)
					return
				}
				if ev.Resize && ev.Width > 0 && ev.Height > 0 {
					sb.conn.width, sb.conn.height = ev.Width, ev.Height
				}
			}
		}
	}()
}

// gone は、待たせた sb の client が終わったときに呼ぶ。まだ sb を持っていれば手放して端末を終わらせ、次の 1 つを起動する。
// 繋いでから standbyQuickGone の間に終わったなら、起動できなかったものとして standbyRetry の間は起動し直さない。
func (h *herdrStandby) gone(sb *standby) {
	h.mu.Lock()
	if h.cur != sb {
		h.mu.Unlock()
		return
	}
	h.cur = nil
	if time.Since(sb.connected) < standbyQuickGone {
		h.retryAt = time.Now().Add(standbyRetry)
	}
	h.ensureLocked()
	term := sb.term
	h.mu.Unlock()
	h.tracef("standby_drop", "token", sb.token, "terminal", term, "reason", "client gone")
	// 番地がまだ分からない（hc run が戻る前に終わった）なら、start が、手放した sb の端末として終わらせる。
	h.killTerm(term)
}

// take は、待たせている client を手放して返す。繋いでいない、端末の番地が分からない、client が終わった、herdr app の外になったときは nil を返す
// （呼び出し側は #452 の手順に戻る）。返した client は、使った後に used を、部品に繋がなかったら put を、窓を出せなかったら discard を呼ぶ。
//
// req: FR-332
func (h *herdrStandby) take() *standby {
	h.mu.Lock()
	sb := h.cur
	if sb == nil || sb.conn == nil || sb.term == "" || h.closed {
		h.mu.Unlock()
		return nil
	}
	if h.usable != nil && !h.usable() {
		// herdr app の外になった。待たせた client を片付ける。
		h.cur = nil
		h.mu.Unlock()
		h.tracef("standby_drop", "token", sb.token, "terminal", sb.term, "reason", "not in herdr app")
		h.discard(sb)
		return nil
	}
	h.cur = nil
	h.mu.Unlock()
	close(sb.stop)
	<-sb.done
	if sb.gone {
		// 手放す間際に client が終わった（watch は、手放した sb の端末を終わらせない）。
		h.tracef("standby_drop", "token", sb.token, "terminal", sb.term, "reason", "client gone")
		h.discard(sb)
		return nil
	}
	return sb
}

// put は、take で手放したが部品に繋がなかった sb を、また待たせる。既に別の client を待たせているか、待たせてよくなければ片付ける。
func (h *herdrStandby) put(sb *standby) {
	h.mu.Lock()
	if h.closed || !h.enabled || h.cur != nil {
		h.mu.Unlock()
		h.discard(sb)
		return
	}
	h.cur = sb
	h.watchLocked(sb)
	h.mu.Unlock()
}

// discard は、sb の client に終わりの知らせを送って接続を閉じ、端末を hc kill で終わらせる。
// client は終わりの知らせで終わり、hc run --rm の端末も消えるが、client が固まっていても端末を残さないために hc kill もする。
func (h *herdrStandby) discard(sb *standby) {
	if sb.conn != nil {
		sb.conn.end("")
	}
	// 番地がまだ分からない（hc run が戻る前）なら、start が、手放した sb の端末として終わらせる。
	if term := h.termOf(sb); term != "" {
		h.killTerm(term)
	}
}

// killTerm は、端末 term を standbyKillTimeout の期限で終わらせる。server の終わりの後でも呼べるように、取り消さない ctx で呼ぶ。
func (h *herdrStandby) killTerm(term string) {
	if term == "" || h.kill == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), standbyKillTimeout)
	defer cancel()
	if err := h.kill(ctx, term); err != nil {
		h.log.Info("前もって起動した部品の client の端末を終わらせられない", "terminal", term, "err", err)
	}
}

// close は、以後は起動せず、待たせている client と端末を片付け、起動と待つ間の goroutine が終わるのを待つ。2 回目からは片付けるものが無い。
// 起動の途中の hc run は、h.ctx の終わり（Server.Close の muxStop）で打ち切られる。打ち切られる前に端末ができていれば、
// start がその端末を終わらせる。
//
// req: FR-333
func (h *herdrStandby) close() {
	h.mu.Lock()
	h.closed = true
	sb := h.cur
	h.cur = nil
	h.mu.Unlock()
	h.quitOnce.Do(func() {
		if h.quit != nil {
			close(h.quit)
		}
	})
	if sb != nil {
		h.tracef("standby_drop", "token", sb.token, "terminal", h.termOf(sb), "reason", "server closed")
		h.discard(sb)
	}
}

// wait は、起動と待つ間の goroutine が終わるのを待つ。close の後に呼ぶ。
func (h *herdrStandby) wait() { h.wg.Wait() }

// msSince は、t からの経過をミリ秒で返す（調べるための記録に書く）。
func msSince(t time.Time) int64 { return time.Since(t).Milliseconds() }

// errShowOutdated は、mod が popup_show を知らなかった（古い mod に入れ替えた）ことを表す。mux.ErrHerdrAppModOutdated を包まない
// （openPopupRetry の herdrPopups.fail で、popup を知っている mod まで「開けない」と覚え直さないため）。
var errShowOutdated = errors.New("server: the herdr app mod does not know " + mux.HerdrAppShowOp)

// newHerdrStandby は、server s の、端末多重化ソフトの層 m（herdr app）で待たせる client を作る。
// hc は m（作ったときに PATH から決めた絶対パス）で呼び、呼ぶたびに環境を引き直さない（mux.Detect の lookPath と同じ考え方）。
func (s *Server) newHerdrStandby(m mux.PopupStandby) *herdrStandby {
	return &herdrStandby{
		launch:  func(ctx context.Context, token uint64) (string, error) { return s.launchStandby(ctx, m, token) },
		kill:    m.ClosePane,
		ctx:     s.muxContext,
		usable:  func() bool { return mux.Detect(os.Getenv).Kind() == mux.KindHerdrApp },
		log:     s.log,
		trace:   s.trace,
		onPanic: s.onPanic,
		quit:    make(chan struct{}),
	}
}

// launchStandby は、待ちの番号 token の部品の client（本体の実行ファイルに -popup <token> -connect <ソケット>）を、
// 画面に出さない端末で起動し、端末の番地を返す（herdrStandby.launch）。端末にはラベル mux.HerdrAppStandbyLabel=<server のプロセスの ID> を付ける。
//
// req: FR-332
func (s *Server) launchStandby(ctx context.Context, m mux.PopupStandby, token uint64) (string, error) {
	_, cmd, err := s.componentCommand(ComponentFlagPopup, token, "")
	if err != nil {
		return "", err
	}
	term, err := m.StartTerminal(ctx, cmd, map[string]string{mux.HerdrAppStandbyLabel: strconv.Itoa(os.Getpid())})
	if err == nil {
		s.appPopup.standbyTerms.Store(token, term)
	}
	return term, err
}

// openWarmPopup は、herdr app の中で、待たせている部品の client で、部品 view の中央のポップアップ po を開く（FR-332）。
// 待たせた client を取り、部品に繋いでから（画面に出ていない端末に描き始める）、mod にその端末を窓に出させる。
// 部品の client の起動と接続を待たないので、#452 の手順より早く窓に中身が出る。
//
// done が false なら、待たせた client が無いか使えなかったので、呼び出し側は #452 の手順（mod が hc run する）で開く。
// true なら、err が開いた結果である。窓を出せなければ（窓が既に開いている、mod が無い）、client を部品から外して片付けてから誤りを返し、
// 部品は窓が出なかったものとして editor が画面の中に描く。窓を開いている途中に利用者が閉じたら（mux.ErrPopupClosed。#468）、
// client を外さずに片付けて部品を閉じさせ、誤りも返さない。使ったら（使えなかったときも）次の 1 つを起動する。
//
// req: FR-332
func (s *Server) openWarmPopup(m mux.PopupStandby, po mux.PopupOptions, view uint64) (done bool, err error) {
	start := time.Now()
	sb := s.appPopup.standby.take()
	if sb == nil {
		s.trace("warm_none", "view", view)
		s.appPopup.standby.used()
		return false, nil
	}
	s.trace("warm_take", "view", view, "token", sb.token, "terminal", sb.term, "ms", msSince(start))
	if aerr := s.ed.AttachComponent(sb.conn, editor.ComponentInfo{View: view}); aerr != nil {
		s.trace("warm_attach", "view", view, "terminal", sb.term, "err", aerr)
		if errors.Is(aerr, editor.ErrUnknownView) {
			// 部品が先に閉じた（続けて打った <Leader>e など）。待たせた client は次に使う。
			s.appPopup.standby.put(sb)
			return true, nil
		}
		s.appPopup.standby.discard(sb)
		return true, aerr
	}
	// 繋いだときの桁と行は、窓に出る前の（待つ間に知らされた最後の）大きさである。窓に出た後の大きさは component_size の行に出る（#473）。
	s.trace("warm_attached", "view", view, "terminal", sb.term, "cols", sb.conn.width, "rows", sb.conn.height, "ms", msSince(start))
	outdated := false
	err = s.openPopupRetry(m, po, view, func(ctx context.Context, po mux.PopupOptions) error {
		serr := m.ShowPopupTerminal(ctx, po, sb.term)
		if errors.Is(serr, mux.ErrHerdrAppModOutdated) {
			outdated = true
			return errShowOutdated
		}
		return serr
	})
	s.trace("warm_opened", "view", view, "terminal", sb.term, "err", err, "ms", msSince(start))
	if err == nil {
		s.appPopup.standby.used()
		return true, nil
	}
	if errors.Is(err, mux.ErrPopupClosed) {
		// 窓を出してから印を付け終えるまでに、利用者が窓を閉じた（#468）。開き直さない。client を部品から外さずに終わらせるので、
		// 窓を開いた後に閉じたときと同じく、部品は client の終わりで閉じる（外すと、部品が残って #452 の手順の窓や画面の中に出る）。
		// 誤りも返さない（返すと、editor が部品を画面の中に描く）。
		s.appPopup.standby.discard(sb)
		s.appPopup.standby.used()
		return true, nil
	}
	// 窓を出せなかった。部品を閉じずに client を外し（editor.Editor.DetachComponent）、client と端末を片付ける。
	_ = s.ed.DetachComponent(sb.conn)
	s.appPopup.standby.discard(sb)
	if outdated {
		// popup_show を知らない mod に入れ替わった。以後は待たせず、#452 の手順で開く。
		s.appPopup.standby.setEnabled(false)
		return false, nil
	}
	s.appPopup.standby.used()
	if errors.Is(err, mux.ErrPopupBusy) || errors.Is(err, mux.ErrHerdrAppNoReply) || errors.Is(err, mux.ErrHerdrAppSlow) ||
		s.muxContext().Err() != nil {
		// #452 の手順でも同じく開けない。
		return true, err
	}
	// 窓に出す端末が無くなっていたなど。#452 の手順で開き直す。
	s.log.Info("前もって起動した部品の client を窓に出せないので、新しく起動する", "view", view, "err", err)
	return false, nil
}
