package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/piplupflipper/vi-imitation/internal/editor"
	"github.com/piplupflipper/vi-imitation/internal/mux"
)

// splitTimeout は、:diffsplit でペインを分割するときに、端末多重化ソフトの操作を待つ上限である（仮。FR-63 のフォーカスの移動と同じ値）。
const splitTimeout = 2 * time.Second

// splitPane は、editor.Config.SplitPane である（:diffsplit と diff/start。基本設計 6.8。FR-99。:tab.split。FR-410）。
// 端末多重化ソフトの層（server を起動した環境で判定する。基本設計 1.3）で from のペインを opts.Direction の向き（#437、#641）に分割し、
// そこで、この server のソケットを -connect で指定して繋ぐ編集の client（本体の実行ファイルに file を渡したもの。空なら渡さない）を、
// dir で起動する。新しい client には、環境変数 editor.EnvSplit で待ちの印 token を渡す。client は Hello の Env でそれを知らせ、
// イベントループがその client のタブと見比べを始める（:tab.split では、タブを引き取らせる）。
// フォーカスは opts.Focus なら新しいペインへ移し、そうでなければ from のペインに残す。
//
// #228 は環境変数 VI_IMITATION_SOCKET でソケットを渡していたが、#226 の後はこの環境変数のもとで起動した vi-imitation が
// 待つだけの client（FR-83）になり、ファイルを from の client のタブに開いて新しいペインに何も出さなかった（#245 で見つけた）。
// ソケットのパスの規則（基本設計 1.2）に頼らずに -connect で繋ぐので、from の client が別の window へ動いた後（FR-112）も、
// herdr のペインに HERDR_PANE_ID が入らないときも、この server に繋ぐ。
//
// herdr app の中で、見比べの版のペイン（opts.Transient）を左に開くときは、同じ from のペインの左に前に開いた版のペインが閉じる直前の、
// 版と from のペインの幅（leftWidths。#735）を mux.SplitOptions.Restore に入れ、mod に割った後の幅をそれに合わせさせる。
// 前の版のペインの client がまだ終わっていなければ、leftWidthWait まで待つ。開けたら、開いた版のペインと、幅を戻したならその結果の桁
// （restoreResult）を覚える。
// tmux と herdr（CLI）の中では、今までどおり Restore を入れない（tmux は層の中で左隣の幅を戻す）。
//
// req: FR-450
func (s *Server) splitPane(from, file, dir, token string, opts editor.SplitOptions) error {
	if !s.muxEnter() {
		return errServerClosed
	}
	defer s.muxLeave()
	sock, _ := s.sock.Load().(string)
	if sock == "" {
		return errors.New("server のソケットで待ち受けていない")
	}
	m := mux.Detect(os.Getenv)
	if m.Kind() == mux.KindNone {
		return mux.ErrUnsupported
	}
	exe, err := os.Executable()
	if err != nil {
		return fmt.Errorf("本体の実行ファイルのパスを得られない: %w", err)
	}
	args := []string{exe, "-connect", sock}
	if file != "" {
		args = append(args, "--", file)
	}
	// 拡張機能の pane/resize が境目を動かしている間は、その終わりを待ってから割る（#736。layoutMu）。
	s.layoutMu.RLock()
	defer s.layoutMu.RUnlock()
	ctx, cancel := context.WithTimeout(s.muxContext(), splitWait(m))
	defer cancel()
	ctx, done, tm := s.traceSplit(ctx, m, from)
	mopts := mux.SplitOptions{
		Target:    from,
		Direction: splitDirection(opts.Direction),
		Command:   mux.Command{Args: args, Env: map[string]string{editor.EnvSplit: token}, Dir: dir},
		Focus:     opts.Focus,
		Transient: opts.Transient,
	}
	// herdr app で見比べの版を左に開き直すなら、前の版のペインが閉じる直前の幅に戻させる（#735）。
	keep := s.leftWidths != nil && m.Kind() == mux.KindHerdrApp && opts.Transient && mopts.Direction == mux.Left
	var traced []any
	if keep {
		var why string
		mopts.Restore, why = s.leftWidths.take(ctx, from, leftWidthWait)
		traced = []any{"restore", why}
		if why == "restore" {
			// 狙った幅を記録に残す（mod が古く、結果の diag が無いときも、狙いが分かるように）。桁数と端末の番地だけで、利用者の設定やパスは書かない。
			traced = append(traced, "restore_new", mopts.Restore.New, "restore_from", mopts.Restore.Target, "restore_gone", mopts.Restore.Gone,
				"restore_others", mopts.Restore.Others)
		}
	}
	pane, err := m.SplitPane(ctx, mopts)
	done(err, traced...)
	if keep && (err == nil || errors.Is(err, mux.ErrFocusAfterSplit)) {
		var result *splitResult
		if mopts.Restore.New > 0 && mopts.Restore.Target > 0 {
			var diag json.RawMessage
			if tm != nil {
				diag = tm.Diag
			}
			result = restoreResult(diag, mopts.Restore)
		}
		s.leftWidths.opened(from, pane, result)
	}
	if errors.Is(err, mux.ErrFocusAfterSplit) {
		// ペインは開いて client も起動しているので、見比べ（とタブの引き取り）は続ける。フォーカスの位置だけが違う（PR #438 のレビューの推奨 2）。
		s.log.Warn("分割したペインを開いた後にフォーカスを移せない", "from", from, "err", err)
		return nil
	}
	return herdrHint(err)
}

// restoreResult は、幅を戻す分割（狙い r）が終わったときの、版とファイルのペインの桁を返す（#735。PR #739 の再レビューの必須 1）。
// mod が結果の diag に合わせた後の桁（why が done のときの f_end と n_est）を書いていればそれを、書いていなければ（古い mod、合わせを
// 諦めた、diag が読めない）狙いの桁を使う（オーケストレータの規則）。n_est は、mod が割った直後の桁と動かした桁から見積もった版の桁である。
//
// req: FR-450
func restoreResult(diag json.RawMessage, r mux.SplitRestore) *splitResult {
	res := &splitResult{newCols: r.New, fromCols: r.Target}
	var d struct {
		Why  string `json:"why"`
		FEnd int    `json:"f_end"`
		NEst int    `json:"n_est"`
	}
	if len(diag) == 0 || json.Unmarshal(diag, &d) != nil || d.Why != "done" {
		return res
	}
	if d.FEnd > 0 {
		res.fromCols = d.FEnd
	}
	if d.NEst > 0 {
		res.newCols = d.NEst
	}
	return res
}

// splitDirection は、editor の分割の向き d を、端末多重化ソフトの層の向きにする。
//
// req: FR-410
func splitDirection(d editor.SplitDirection) mux.Direction {
	switch d {
	case editor.SplitDown:
		return mux.Down
	case editor.SplitLeft:
		return mux.Left
	case editor.SplitRight:
	}
	return mux.Right
}

// herdrAppSplitWait は、herdr app の中でペインを分割するときに待つ上限である。テストは短くする。
var herdrAppSplitWait = mux.HerdrAppSplitWait

// splitWait は、端末多重化ソフトの層 m でペインを分割するときに待つ上限である。
// herdr app（#440）は、mod が依頼を探す間隔と、別のマシンの herdr app との往復を待つので herdrAppSplitWait にし、ほかは splitTimeout にする。
// herdr app の層は、mod が mux.HerdrAppWait の間に引き受けなければ、この期限より前に「mod が入っていない」の誤りを返す。
// 引き受けた後は、この期限まで結果（入れ替えとフォーカスの移し直しの後）を待つ（#448 のレビューの推奨 1）。
func splitWait(m mux.Mux) time.Duration {
	if m.Kind() == mux.KindHerdrApp {
		return herdrAppSplitWait
	}
	return splitTimeout
}
