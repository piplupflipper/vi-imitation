package server

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/internal/editor"
	"github.com/piplupflipper/vi-imitation/internal/mux"
	"github.com/piplupflipper/vi-imitation/internal/protocol"
)

// 部品の client（基本設計 1.2、1.3。FR-66、FR-67、FR-115）。
//
// server は、端末多重化ソフトの層（internal/mux。server を起動した環境で判定する）で中央のポップアップかペインを開き、
// その中で、この server のソケットに繋ぐ部品の client（本体の実行ファイルに -popup <部品の ID> か -pane <部品の ID> を渡したもの）を起動する。
// server のソケットは -connect <パス> で渡す（:diffsplit の splitPane と同じ）。
// 部品の client が Hello（protocol.KindPopup、KindPane）を送ったら、editor.Editor.AttachComponent で、その部品を開いた元の client に繋ぐ。

// ComponentFlagPopup と ComponentFlagPane は、部品の client を起動するときに本体の実行ファイルに渡すオプションの名前である（cmd/vi-imitation）。
const (
	ComponentFlagPopup = "-popup"
	ComponentFlagPane  = "-pane"
)

// popupWidth と popupHeight は、中央のポップアップの大きさ（端末全体に対する百分率）の既定である（仮。herdr の同梱のプラグインの既定と同じ）。
// プレビュー（FR-149）を出す部品では、本体が幅を editor.PopupOptions.Width で渡す（設定 preview.windowWidthPercent）。
const popupWidth, popupHeight = 80, 80

// popupBusyTimeout と popupBusyRetry は、ポップアップが既に開いていて開けない（mux.ErrPopupBusy）ときに、開き直すのを待つ上限と間隔である（仮）。
// 前の部品を閉じて部品の client に終わりを知らせた直後は、端末多重化ソフトのポップアップがまだ閉じていないことがある
// （ヘルプからキーの一覧へ続けて開いたときなど）。
const (
	popupBusyTimeout = 1500 * time.Millisecond
	popupBusyRetry   = 50 * time.Millisecond
)

// herdrAppPopupBusyTimeout は、herdr app の中で、mod の窓が既に開いていて開けないとき（mux.ErrPopupBusy）に、開き直すのを待つ上限である（仮。#452）。
// herdr app では、前の窓の中身（部品の client、コマンド）が終わってから、mod が次の探索（窓のある間は 0.5 秒ごと）で窓を外すまで busy が続き、
// 1 回の開き直しも mod の探索 1 回と、別のマシンへの hc の往復を待つ。popupBusyTimeout の 1.5 秒では 1 回程度しか開き直せないので延ばす
// （PR #453 のレビューの推奨 2）。
// テストが server を動かしたまま短くするので、atomic で持つ（値は time.Duration）。
var herdrAppPopupBusyTimeout = func() *atomic.Int64 {
	v := new(atomic.Int64)
	v.Store(int64(6 * time.Second))
	return v
}()

// popupStartedKeep は、herdrAppPopup.started に開き始めた時刻を覚えておく長さである。部品の client が繋ぐのを editor が待つ上限
// （editor.DefaultPopupAwaitTimeout）の 2 倍を過ぎたものは、繋がなかったとみなして消す。
const popupStartedKeep = 2 * editor.DefaultPopupAwaitTimeout

// popupBusyWait は、端末多重化ソフトの層 m で、ポップアップが既に開いていて開けないときに開き直すのを待つ上限である。
func popupBusyWait(m mux.Mux) time.Duration {
	if m.Kind() == mux.KindHerdrApp {
		return time.Duration(herdrAppPopupBusyTimeout.Load())
	}
	return popupBusyTimeout
}

// componentCommand は、部品 view を描く部品の client を起動するコマンドと、端末多重化ソフトの層を返す。
// flag は ComponentFlagPopup か ComponentFlagPane である。
func (s *Server) componentCommand(flag string, view uint64, dir string) (mux.Mux, mux.Command, error) {
	sock, _ := s.sock.Load().(string)
	if sock == "" {
		return nil, mux.Command{}, errors.New("server のソケットで待ち受けていない")
	}
	m := s.detectMux()
	if m.Kind() == mux.KindNone {
		return nil, mux.Command{}, mux.ErrUnsupported
	}
	exe, err := os.Executable()
	if err != nil {
		return nil, mux.Command{}, fmt.Errorf("本体の実行ファイルのパスを得られない: %w", err)
	}
	// server のソケットは -connect で渡す（diffsplit.go の splitPane と同じ。環境変数 VI_IMITATION_SOCKET で渡すと、
	// 部品の client の中で起動したものが待つだけの client になりうるため）。
	return m, mux.Command{
		Args: []string{exe, flag, strconv.FormatUint(view, 10), "-connect", sock},
		Dir:  dir,
	}, nil
}

// openPopup は、editor.Config.OpenPopup である（FR-67）。from のペインの上に、端末多重化ソフトの中央のポップアップを開き、
// その中で部品 view を描くポップアップの部品の client を起動する。
// ポップアップが既に開いていれば（mux.ErrPopupBusy）、popupBusyTimeout まで開き直す。
// 幅は opts.Width（プレビューを出す部品。FR-149）で、0 なら popupWidth である（popupOptions）。
// herdr app の中で、前もって起動して待たせた部品の client があれば、それを使う（openWarmPopup。#459）。
// 待たせた client があるのに server の環境が herdr app の外になっていたら、待たせた client を片付ける。
//
// req: FR-66, FR-67, FR-149, FR-332, FR-333
func (s *Server) openPopup(from string, view uint64, dir string, opts editor.PopupOptions) error {
	if !s.muxEnter() {
		return errServerClosed
	}
	defer s.muxLeave()
	m, cmd, err := s.componentCommand(ComponentFlagPopup, view, dir)
	if s.appPopup.standby != nil && (err != nil || m.Kind() != mux.KindHerdrApp) && mux.Detect(os.Getenv).Kind() != mux.KindHerdrApp {
		// server の環境が herdr app の外になった。待たせた部品の client と端末を片付ける（#459。FR-333）。
		s.appPopup.standby.setEnabled(false)
	}
	if err != nil {
		return err
	}
	po := popupOptions(from, opts)
	po.Command = cmd
	if s.appPopup.popups != nil {
		now := time.Now()
		// 部品の client が繋がなかった（窓や部品が先に閉じた）ものは消えないので、古いものを消す（PR #462 のレビューの推奨 1）。
		s.appPopup.started.Range(func(k, v any) bool {
			if now.Sub(v.(time.Time)) > popupStartedKeep {
				s.appPopup.started.Delete(k)
			}
			return true
		})
		s.appPopup.started.Store(view, now)
	}
	if ps, ok := m.(mux.PopupStandby); ok && s.appPopup.standby != nil {
		if done, werr := s.openWarmPopup(ps, po, view); done {
			s.appPopup.started.Delete(view)
			return werr
		}
	}
	err = s.openPopupRetry(m, po, view)
	if err != nil {
		s.appPopup.started.Delete(view)
	}
	return err
}

// shownPopup は、openPopupRetry が tmux の元のペインの上に開いたポップアップである。
type shownPopup struct {
	// view は、中の部品の ID である。:terminal.popup のコマンドなら 0 である。
	view uint64
	// m は、開いた層である。tmux の層は、自分が開いたポップアップだけを覚えて閉じる。
	m mux.Mux
}

// popupCloseWait は、closeComponentPopup がポップアップの閉じるのを待つ上限である（仮）。
const popupCloseWait = time.Second

// closeComponentPopup は、部品 view を描く部品の client のいる tmux のポップアップを、display-popup -C で閉じる。
//
// 部品の client が終わることで閉じる形では、部品の client が端末を読むのをやめてから、tmux がポップアップを閉じるまで（実測で 2〜3 ms）に
// 打ったキーが、どのプロセスにも届かずに消える（#1143）。先に閉じれば、部品の client は、閉じる時まで読み続けられる。
// tmux は、閉じるときに中のプロセスにシグナルを送るので、部品の client は、届いていたキーを送り終えて終わる。
//
// tmux のほか（herdr と herdr app）では何もしない。herdr の popup.close は、ほかのプラグインのポップアップも閉じうる。
//
// req: FR-67
func (s *Server) closeComponentPopup(view uint64) {
	if !s.muxEnter() {
		return
	}
	defer s.muxLeave()
	s.popupMu.Lock()
	defer s.popupMu.Unlock()
	for target, p := range s.shownPopups {
		if p.view != view {
			continue
		}
		delete(s.shownPopups, target)
		ctx, cancel := context.WithTimeout(s.muxContext(), popupCloseWait)
		defer cancel()
		if err := p.m.ClosePopup(ctx, target); err != nil {
			s.log.Warn("ポップアップを閉じられないので、部品の client を終わらせて閉じる", "view", view, "err", err)
		}
		return
	}
}

// openPopupOnce は、open でポップアップ po を 1 回開く。tmux なら、閉じる処理と重ならないように開き、開いたポップアップを覚える
// （closeComponentPopup）。
func (s *Server) openPopupOnce(ctx context.Context, m mux.Mux, po mux.PopupOptions, view uint64, open func(context.Context, mux.PopupOptions) error) error {
	if m.Kind() != mux.KindTmux {
		return open(ctx, po)
	}
	s.popupMu.Lock()
	defer s.popupMu.Unlock()
	if err := open(ctx, po); err != nil {
		return err
	}
	if s.shownPopups == nil {
		s.shownPopups = map[string]shownPopup{}
	}
	s.shownPopups[po.Target] = shownPopup{view: view, m: m}
	return nil
}

// openPopupRetry は、m で中央のポップアップ po を開く（open を渡したら、m.OpenPopup の代わりにそれで開く）。view は、中の部品の ID で、
// :terminal.popup のコマンドなら 0 である。ポップアップが既に開いていれば（mux.ErrPopupBusy）、popupBusyWait まで
// popupBusyRetry ごとに開き直す。部品の client（openPopup）と :terminal.popup（runPopup）が同じ扱いにするためにまとめた。
// 1 回に待つ上限は、ペインの分割と同じ（splitWait。herdr app では mod の結果を待つ。#452）で、server の終わりで打ち切る。
// herdr app の mod が無いか古くて開けなければ、次からは client の画面の中に描くように覚え直す（herdrPopups.fail）。
//
// req: FR-326
func (s *Server) openPopupRetry(m mux.Mux, po mux.PopupOptions, view uint64, open ...func(context.Context, mux.PopupOptions) error) error {
	openFn := m.OpenPopup
	if len(open) > 0 && open[0] != nil {
		openFn = open[0]
	}
	deadline := time.Now().Add(popupBusyWait(m))
	herdrApp := m.Kind() == mux.KindHerdrApp
	for {
		if herdrApp {
			// width と height は、mod に頼む窓の大きさの百分率である（#473）。
			s.trace("open", "target", po.Target, "argv", po.Command.Args, "width", po.Width, "height", po.Height)
		}
		started := time.Now()
		ctx, cancel := context.WithTimeout(s.muxContext(), splitWait(m))
		var tm mux.HerdrAppTiming
		var load *loadSample
		if herdrApp {
			ctx = mux.WithHerdrAppTiming(ctx, &tm)
			load = readLoad()
		}
		err := s.openPopupOnce(ctx, m, po, view, openFn)
		cancel()
		if herdrApp {
			// 各段の長さ（#465）。ms は頼んでから戻るまで、ほかは mux.HerdrAppTiming の段である（#459 の前と後で比べる）。
			// 頼み始めたときと戻った後の本体の動くマシンの負荷も添える（#585）。
			ms := time.Since(started).Milliseconds()
			kv := append([]any{"target", po.Target, "err", err, "ms", ms}, timingKV(tm)...)
			s.trace("opened", append(kv, loadKV(load, readLoad())...)...)
		}
		if !errors.Is(err, mux.ErrPopupBusy) || time.Now().After(deadline) {
			if err != nil && s.appPopup.popups != nil {
				s.appPopup.popups.fail(err)
			}
			return herdrHint(err)
		}
		time.Sleep(popupBusyRetry)
	}
}

// runPopup は、editor.Config.RunPopup である（FR-168。:terminal.popup）。from のペインの上に、端末多重化ソフトの中央のポップアップを開き、
// その中で argv を作業ディレクトリ dir で起動する。大きさは部品のポップアップと同じ規則（popupOptions）で、opts.Width が幅である。
// コマンドが 0 でない終了コードで終わったら、ポップアップを閉じずに残す（mux.PopupOptions.KeepOnFailure）。
// コマンドには from のペインを知らせる環境変数を足し（mux.InPane）、中で起動した vi-imitation が同じ window の server に繋ぐようにする。
// ポップアップが既に開いていれば（mux.ErrPopupBusy）、部品の client と同じく popupBusyTimeout まで開き直す。
// 端末多重化ソフトの外なら mux.ErrUnsupported を返す（editor は、client のペインを知らないときは呼ばない）。
// herdr app の中で opts.Relay があれば、窓の端末では argv の代わりに中継（RelayFlag）を動かし、中継が繋いだら opts.Relay に知らせる
// （#517。relay.go の serveRelay。FR-356）。0 でない終了コードで窓を残すのは中継が行う。
//
// req: FR-168, FR-356
func (s *Server) runPopup(from string, argv []string, dir string, opts editor.PopupOptions) error {
	if !s.muxEnter() {
		return errServerClosed
	}
	defer s.muxLeave()
	m := s.detectMux()
	if m.Kind() == mux.KindNone {
		return mux.ErrUnsupported
	}
	po := popupOptions(from, opts)
	po.KeepOnFailure = true
	pw, waits := m.(mux.PopupWaiter)
	if waits && opts.Relay != nil {
		// herdr app では、窓の端末で中継を動かし、打った client の端末の入力を中のコマンドへ届ける（#517。relay.go）。
		// 0 でない終了コードで窓を残すのは中継が行う（中継が閉じ方を出し、どちらの経路のキーでも閉じる）。
		id := s.relaySeq.Add(1)
		if args, err := s.relayCommand(id, argv); err == nil {
			argv = args
			po.KeepOnFailure = false
			s.relays.Store(id, opts.Relay)
			defer s.relays.Delete(id)
		} else {
			s.log.Warn("中継を起動できないので、窓でコマンドを直接動かす", "err", err)
		}
	}
	// ポップアップの中で起動した vi-imitation（EDITOR から呼ばれたものを含む）が、from のペインで起動したときと同じく、
	// 同じ window（タブ）の server に繋ぐように、from のペインを知らせる（mux.InPane。FR-59）。
	// EDITOR と VISUAL は -remote-tab の、GIT_EDITOR は -remote の vi-imitation にする（opts.Env。FR-343、FR-355）。
	// 中継を挟むときは、中継がこの環境をそのまま中のコマンドに引き継ぐ。
	po.Command = mux.InPane(m, from, mux.Command{Args: argv, Dir: dir, Env: envMap(opts.Env)})
	// -remote（と -remote-tab）の client が、このポップアップの下の client にファイルを見せたら、同じ層で閉じる（closeRunPopup。FR-342、FR-355）。
	s.runPopups.Store(from, m)
	if !waits {
		return s.openPopupRetry(m, po, 0)
	}
	defer s.runPopups.CompareAndDelete(from, m)
	// herdr app では、窓を開いた後も、窓のコマンドが終わるまで戻らない（editor.Config.RunPopupWaits）。
	// herdr app には窓の端末へキーボードを移す命令が無く、キーボードは元のペインに残るので、その間 editor は元の client のキーを編集に使わない
	// （PR #453 の再レビューの必須 2）。待てなくなったら（hc get が続けて失敗、server の終わり）、待つのをやめて戻る。
	var term string
	err := s.openPopupRetry(m, po, 0, func(ctx context.Context, po mux.PopupOptions) error {
		t, err := pw.OpenPopupTerminal(ctx, po)
		term = t
		return err
	})
	if err != nil || term == "" {
		return err
	}
	if opts.Opened != nil {
		// 窓が開いた。editor はここから、打った client のキーを捨て始める（PR #453 の再レビューの推奨 2）。
		close(opts.Opened)
	}
	werr := pw.WaitTerminal(s.muxContext(), term)
	s.trace("popup_done", "terminal", term, "err", werr)
	return nil
}

// envMap は、"名前=値" の列を、mux.Command.Env の形にする。空なら nil を返す。"=" の無い要素は読み飛ばす。
func envMap(env []string) map[string]string {
	if len(env) == 0 {
		return nil
	}
	m := make(map[string]string, len(env))
	for _, kv := range env {
		if k, v, ok := strings.Cut(kv, "="); ok && k != "" {
			m[k] = v
		}
	}
	return m
}

// closeRunPopup は、editor.Config.CloseRunPopup である（FR-342）。runPopup が from のペインの上に開いたポップアップがまだ開いていれば、
// 開いたときと同じ端末多重化ソフトの層の ClosePopup で閉じる。中のコマンドは終わる。
// runPopup が from に開いていなければ何もしない。tmux の層は、自分が開いたポップアップが既に閉じていれば何もしない。
// herdr の層は、開いているポップアップを、誰が開いたものかを問わず閉じる（mux.Mux.ClosePopup。herdr 0.9.0 の popup.close）。
// herdr app の層は、mod に頼み、from の端末から開いた窓を閉じさせる。
//
// req: FR-342
func (s *Server) closeRunPopup(from string) error {
	v, ok := s.runPopups.Load(from)
	if !ok {
		return nil
	}
	m, _ := v.(mux.Mux)
	if m == nil {
		return nil
	}
	if !s.muxEnter() {
		return errServerClosed
	}
	defer s.muxLeave()
	ctx, cancel := context.WithTimeout(s.muxContext(), splitWait(m))
	defer cancel()
	s.trace("popup_close", "target", from)
	return m.ClosePopup(ctx, from)
}

// popupScreenWidth は、editor.Config.PopupScreenWidth である（FR-149）。元のペイン from の上にポップアップを出す端末の列数を返す。
// 端末多重化ソフトの層が端末の幅を返せない（herdr。mux.ScreenWidther でない）か、端末多重化ソフトの外なら mux.ErrUnsupported を返す。
//
// req: FR-149
func (s *Server) popupScreenWidth(from string) (int, error) {
	if !s.muxEnter() {
		return 0, errServerClosed
	}
	defer s.muxLeave()
	m := s.detectMux()
	sw, ok := m.(mux.ScreenWidther)
	if m.Kind() == mux.KindNone || !ok {
		return 0, mux.ErrUnsupported
	}
	ctx, cancel := context.WithTimeout(context.Background(), splitTimeout)
	defer cancel()
	return sw.ScreenWidth(ctx, from)
}

// paneFocusEvents は、editor.Config.PaneFocusEvents である（#669。FR-417）。端末多重化ソフトが中のペインへフォーカスの通知を送る設定
// （tmux の focus-events）なら true を返す。設定は読むだけで変えない。読めない層（herdr、herdr app。mux.FocusEventer でない）、
// 端末多重化ソフトの外、読み損ねたときは false を返す。
//
// req: FR-417
func (s *Server) paneFocusEvents() bool {
	if !s.muxEnter() {
		return false
	}
	defer s.muxLeave()
	m := s.detectMux()
	fe, ok := m.(mux.FocusEventer)
	if m.Kind() == mux.KindNone || !ok {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), splitTimeout)
	defer cancel()
	on, err := fe.FocusEvents(ctx)
	if err != nil {
		s.log.Warn("tmux の focus-events を読めない", "err", err)
		return false
	}
	return on
}

// popupOptions は、元のペイン from に開く中央のポップアップの大きさを返す。幅は opts.Width で、0 なら既定の popupWidth である。
// 高さは popupHeight のままにする（#288 のオーナーの決めは幅だけ）。
//
// req: FR-149
func popupOptions(from string, opts editor.PopupOptions) mux.PopupOptions {
	w := popupWidth
	if opts.Width > 0 {
		w = min(opts.Width, 100)
	}
	return mux.PopupOptions{Target: from, Width: w, Height: popupHeight}
}

// openPane は、editor.Config.OpenPane である（FR-115）。from のペインを分割し、新しいペインで部品 view を描くペインの部品の client を起動する。
// from は、pane/open の Anchor（#584）があれば、そのバッファをタブに持つ client のペインで、opts.Keep はフォーカスを残す元の client のペインである。
// opts.Cells と opts.Whole（pane/open の Cells。#642）は、端末多重化ソフトの層へそのまま渡し、層が上限に収めて桁数か百分率で頼む。
//
// req: FR-66, FR-115, FR-411
func (s *Server) openPane(from string, view uint64, dir string, opts editor.PaneOptions) error {
	if !s.muxEnter() {
		return errServerClosed
	}
	defer s.muxLeave()
	m, cmd, err := s.componentCommand(ComponentFlagPane, view, dir)
	if err != nil {
		return err
	}
	// 拡張機能の pane/resize が境目を動かしている間は、その終わりを待ってから割る（#736。layoutMu）。
	s.layoutMu.RLock()
	defer s.layoutMu.RUnlock()
	ctx, cancel := context.WithTimeout(s.muxContext(), splitWait(m))
	defer cancel()
	ctx, done, _ := s.traceSplit(ctx, m, from)
	_, err = m.SplitPane(ctx, mux.SplitOptions{
		Target: from, Direction: paneDirection(opts.Direction), Size: opts.Size, Cells: opts.Cells, Whole: opts.Whole,
		Command: cmd, Focus: opts.Focus, Keep: opts.Keep,
	})
	done(err)
	if errors.Is(err, mux.ErrFocusAfterSplit) {
		// ペインは開いて部品の client も起動しているので、開けた扱いにする（中央のポップアップへ移さない）。
		// フォーカスの位置だけが Focus と違う（herdr の左は入れ替えの後に移し直す。:diffsplit と同じ扱い。#569）。
		s.log.Warn("pane/open のペインを開いた後にフォーカスを移せない", "from", from, "view", view, "err", err)
		return nil
	}
	return herdrHint(err)
}

// paneDirection は、pane/open の分割の向き d を、端末多重化ソフトの層の向きにする。
// ext.PaneLeft は mux.Left（#569。:diffsplit と diff/start の左と同じ開き方）、ext.PaneDown は mux.Down、それ以外（空と ext.PaneRight）は
// mux.Right である。知らない向きは ext.PaneOpenParams.Validate が断るので、ここへは来ない。
//
// req: FR-391
func paneDirection(d ext.PaneDirection) mux.Direction {
	switch d {
	case ext.PaneLeft:
		return mux.Left
	case ext.PaneDown:
		return mux.Down
	case ext.PaneRight:
	}
	return mux.Right
}

// traceSplit は、herdr app の中なら、mod への分割の依頼の各段の長さを ctx に書かせ（mux.WithHerdrAppTiming）、
// 戻り値の done で調べるための記録（split）に書く（#465）。herdr app の外なら ctx をそのまま返し、done は何もしない。
// 記録には、traceSplit を呼んだときと done を呼んだときの本体の動くマシンの負荷（/proc/loadavg）も添える（#585。loadKV）。
// done の extra は、行に足す名前と値の組である（見比べの版の幅を戻す狙い。#735）。
// 3 つ目の戻り値は、依頼の各段の長さと mod の材料（done の後に読む。herdr app の外では nil）である（幅を戻す分割の結果を読むため。#735）。
//
// req: FR-335
func (s *Server) traceSplit(ctx context.Context, m mux.Mux, from string) (context.Context, func(error, ...any), *mux.HerdrAppTiming) {
	if m.Kind() != mux.KindHerdrApp {
		return ctx, func(error, ...any) {}, nil
	}
	tm := new(mux.HerdrAppTiming)
	load := readLoad()
	started := time.Now()
	return mux.WithHerdrAppTiming(ctx, tm), func(err error, extra ...any) {
		kv := append([]any{"target", from, "err", err, "ms", time.Since(started).Milliseconds()}, timingKV(*tm)...)
		kv = append(kv, extra...)
		s.trace("split", append(kv, loadKV(load, readLoad())...)...)
	}, tm
}

// timingKV は、mod への依頼の各段の長さ tm を、調べるための記録の名前と値の組（ミリ秒）にする（#465）。
// events は結果を hc events で待てたか、watch_ms は待ち始めるまで、written_ms は依頼を書き終えるまで、claimed_ms は mod の引き受けを見るまで、
// replied_ms は結果を読むまでの長さで、どれも頼み始めてからである。
//
// req: FR-335
func timingKV(tm mux.HerdrAppTiming) []any {
	ms := func(d time.Duration) float64 { return float64(d.Microseconds()) / 1000 }
	kv := []any{
		"op", tm.Op, "events", tm.Events, "watch_ms", ms(tm.Watch), "written_ms", ms(tm.Written),
		"claimed_ms", ms(tm.Claimed), "replied_ms", ms(tm.Replied),
	}
	if tm.Terminal != "" {
		// popup_show で窓に出した端末の番地（component_size の行の terminal と突き合わせる。#473）。
		kv = append(kv, "terminal", tm.Terminal)
	}
	if len(tm.Diag) > 0 {
		// mod が窓を出したときに集めた、窓の大きさを決めるための材料（#473）。mod の記録はすぐ前半が消えるので、こちらにも残す。
		kv = append(kv, "diag", tm.Diag)
	}
	return kv
}

// herdrAppNoReplyHint は、herdr app の mod から結果が届かない誤り（mux.ErrHerdrAppNoReply）の前に書き足す案内である（herdrHint）。
// 調べるための記録（herdrPopups の問いの失敗）にも同じ案内を書く。
// 1 行のメッセージは画面の幅で切れるので、原因の候補の 3 つを先に置き、手順（mod の置き場所、layout.clone）は書かずに使い方の節の名前を
// 指す（PR #620 のレビュー。前の版は表示幅が 266 桁あり、全画面のペインでも節の名前の手前で切れた）。表示幅は 163 桁である。
const herdrAppNoReplyHint = "herdr app に vi-imitation の mod が入っていないか、表示中のレイアウトに mod のブロックが無いか、" +
	"herdr app が動いていません（使い方の「herdr app に mod を入れる」）"

// herdrHint は、herdr が同梱のプラグインを知らない（登録していない）ことを表す誤りに、登録の手順を書き足す（基本設計 1.3）。
// herdr app の mod から結果が届かない誤り（mux.ErrHerdrAppNoReply）には、mod の入れ方と、表示しているレイアウトに mod のブロックが
// あるかの確かめを書き足す（#440。FR-316）。mod は、ブロックがレイアウトに無いと動かない。herdr の版のレイアウトは起動のたびに
// 置き換わり、自動で置かれたブロックが消えることがある（#619。2026-12-13 にオーナーの herdr app で、mod が入っていて herdr app も
// 動いているのに、この誤りが出た）。複製したレイアウトに置く手順は使い方の節に任せ、案内は 1 行に収める。
// 他の誤りはそのまま返す。
//
// req: FR-316
func herdrHint(err error) error {
	if he, ok := errors.AsType[*mux.HerdrError](err); ok && he.Code == mux.HerdrPluginNotFound {
		return fmt.Errorf("%w（herdr のプラグインを登録してください: herdr plugin link <配布物>/herdr-plugin）", err)
	}
	if errors.Is(err, mux.ErrHerdrAppNoReply) {
		return fmt.Errorf("%s: %w", herdrAppNoReplyHint, err)
	}
	if errors.Is(err, mux.ErrHerdrAppModOutdated) {
		// mod が依頼の操作を知らない（#452 より前の mod）。
		return fmt.Errorf("herdr app の vi-imitation の mod が古いので、配布物の herdr-app-mod を入れ直してください: %w", err)
	}
	if errors.Is(err, mux.ErrHerdrAppSlow) {
		// mod は入っていて引き受けたが、herdr app の命令が期限までに終わらなかった（#448 のレビューの推奨 1）。
		return fmt.Errorf("herdr app の vi-imitation の mod が依頼（ペインの分割かポップアップ）を終えませんでした: %w", err)
	}
	return err
}

// newComponentTerm は、Hello が h の部品の client の接続の口と番号を作る。分割したペインの部品（KindPane。変更ファイルの木など）なら、
// その幅も覚えさせる（watchWidth）。見比べの版を開き直すときに、閉じた版の幅を受け取ったペインを mod が確かめるのに使う（#735。leftWidths）。
// 口の attach の前に呼ぶ。
//
// req: FR-450
func (s *Server) newComponentTerm(h protocol.Hello) (*clientTerm, editor.ClientID) {
	t := s.newTerm()
	id := editor.ClientID(s.nextID.Add(1))
	t.gone = make(chan struct{})
	if h.Kind == protocol.KindPane {
		s.watchWidth(t, id, h)
	} else {
		t.closeWindow = func() { s.closeComponentPopup(h.View) }
	}
	return t, id
}

// serveComponent は、部品の client の接続 conn を、Hello の View の部品を開いた元の client に繋ぐ（editor.Editor.AttachComponent）。
// 部品が無ければ（部品の client が繋ぐ前に閉じた）、理由の無い終わりの知らせで断る（部品の client は黙って終わり、
// 端末多重化ソフトのポップアップかペインが閉じる）。
//
// req: FR-67, FR-115
func (s *Server) serveComponent(a *acceptor, conn protocol.ServerConn, h protocol.Hello) {
	select {
	case <-a.done:
		s.reject(conn, "server が終わった")
		return
	default:
	}
	t, id := s.newComponentTerm(h)
	if s.appPopup.popups != nil && h.Kind == protocol.KindPopup {
		// herdr app の窓の中の部品の client の桁と行を、調べるための記録に書く（#473。窓の大きさと、中で描く桁と行を突き合わせるため）。
		// 待たせた client（#459）は、窓に出る前の大きさで繋ぎ、窓に出た後に大きさの変化を知らせる。view は Hello の View（待たせた client では待ちの番号）である。
		// terminal は、待たせた client の端末の番地で、opened の行の terminal と突き合わせられる（PR #474 の再レビューの推奨 2）。
		t.onResize = func(w, ht int) {
			term, _ := s.appPopup.standbyTerms.Load(h.View)
			s.trace("component_size", "view", h.View, "client", id, "terminal", term, "cols", w, "rows", ht)
		}
		if h.View >= standbyViewBase {
			end := t.onEnd
			t.onEnd = func() {
				end()
				s.appPopup.standbyTerms.Delete(h.View)
			}
		}
	}
	t.attach(id, conn, h)
	s.track(t)
	if s.appPopup.standby != nil && h.Kind == protocol.KindPopup && s.appPopup.standby.offer(h.View, t) {
		// herdr app の中で前もって起動した部品の client（#459）。部品に繋がずに待たせる。
		return
	}
	err := s.ed.AttachComponent(t, editor.ComponentInfo{View: h.View, Pane: h.Kind == protocol.KindPane, MuxPane: h.Pane, Shown: true})
	if s.appPopup.popups != nil {
		// 中央のポップアップを開き始めてから繋ぐまでの長さを、#459 の前と後で比べられるように書く。
		var ms any
		if v, ok := s.appPopup.started.LoadAndDelete(h.View); ok {
			ms = msSince(v.(time.Time))
		}
		s.trace("component", "view", h.View, "pane", h.Pane, "client", id, "cols", t.width, "rows", t.height, "err", err, "ms", ms)
	}
	if err != nil {
		s.log.Info("部品の client を断った", "kind", h.Kind, "view", h.View, "err", err)
		go func() {
			defer recoverPanic(s.onPanic)
			for range t.events { // 接続が閉じるまでに届くキーは、受け手が無いので捨てる
			}
		}()
		t.end("")
		return
	}
	s.log.Info("部品の client を繋いだ", "kind", h.Kind, "view", h.View)
}
