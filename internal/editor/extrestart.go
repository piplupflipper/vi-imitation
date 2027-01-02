package editor

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/piplupflipper/vi-imitation/internal/config"
	"github.com/piplupflipper/vi-imitation/internal/exthost"
)

// :ext restart（拡張機能の起動し直し。FR-505。基本設計 5.6 の「拡張機能の起動し直し」）。
//
// コマンドは exthost.Host.Restart を呼び出すだけで、宣言ファイルの確かめも、プロセスの終わりも起動も待たない。
// 起動し直しが済んだことと、稼働中になる前に異常で終わったことは、ByRestart が真の状態の変化（exthost.StateChange）で届き、
// コマンドを実行した client に知らせる（stateChange）。
// 宣言ファイルが変わっているか確かめられないので、動いている拡張機能を止めなかったことは、exthost.RestartRefused で届く（restartRefused）。
// ファイルの読み取りは応答しないことがあるので、このファイルの Editor のメソッドは、宣言ファイルを読まない。
//
// 起動し直しの途中かどうかは、実行した client の記録（Editor.extManage の restarts）の有無で決める。
// 途中の :ext sync は、前の宣言ファイルで新しい実行ファイルを起動しうるので断り（restartingError）、
// :ext sync の実行中の :ext restart も、入れ替えの途中の実行ファイルを起動しうるので断る。

// errExtSyncRunning は、:ext sync か :ext update の実行中に、:ext sync、:ext update、:ext restart を断る誤りである。
var errExtSyncRunning = errors.New(":ext sync の実行中です")

// restartExtension は、:ext restart の引数 args（空白で区切った語）の拡張機能を起動し直す。すぐに戻る。
// 誤りを返すときは、どの拡張機能も止めない。
//
// req: FR-505
func (e *Editor) restartExtension(args []string) error {
	switch len(args) {
	case 0:
		return errors.New("E471: 引数が必要です")
	case 1:
	default:
		return fmt.Errorf("E488: 余分な文字があります: %s", strings.Join(args[1:], " "))
	}
	id := args[0]
	switch {
	case !slices.Contains(e.extensionIDs(), id):
		return fmt.Errorf("E475: 無効な引数です: %s（この ID の拡張機能はありません）", id)
	case e.extManage.sync != nil:
		return errExtSyncRunning
	case e.extManage.outdated[id]:
		return fmt.Errorf("拡張機能 %s は、:ext sync の結果を反映するために、本体の起動し直しが要ります", id)
	}
	if err := e.host.Restart(id); err != nil {
		return fmt.Errorf("拡張機能 %s を起動し直せません: %w", id, err)
	}
	if e.extManage.restarts == nil {
		e.extManage.restarts = map[string]*clientView{}
	}
	// 状態の変化はイベントで届くので、Restart の後に記録しても、変化の処理より先になる。
	e.extManage.restarts[id] = e.view
	e.message = infoMessage(fmt.Sprintf("拡張機能 %s を起動し直しています", id))
	return nil
}

// restartingError は、起動し直しの途中の拡張機能があれば、:ext sync と :ext update を断る誤りを返す。無ければ nil を返す。
//
// req: FR-505
func (e *Editor) restartingError() error {
	if len(e.extManage.restarts) == 0 {
		return nil
	}
	return fmt.Errorf("拡張機能 %s を起動し直しています。終わってから実行してください", slices.Min(slices.Collect(maps.Keys(e.extManage.restarts))))
}

// extensionIDs は、本体が使っている拡張機能の ID を、名前の順に返す。
func (e *Editor) extensionIDs() []string {
	ids := make([]string, len(e.cfg.Extensions))
	for i, s := range e.cfg.Extensions {
		ids[i] = s.Manifest.ID
	}
	slices.Sort(ids)
	return ids
}

// takeRestart は、状態の変化 ev で :ext restart の記録が終わるなら記録を消し、ev を知らせる client を返す。
//
//   - ByRestart が真の、稼働中、再起動待ち、無効への変化（起動し直しの完了、稼働中になる前の失敗、宣言ファイルが変わったので起動しなかったこと）:
//     記録した client を返す
//   - ByRestart が偽の、未起動か無効への変化（Host.Reload か Host.Disable による取り消しなど）: 記録を消すだけにする
//
// 記録が無いか、記録した client が終わっているか、上のどちらでもなければ、操作中の client を返す。
//
// req: FR-505
func (e *Editor) takeRestart(ev *exthost.StateChange) *clientView {
	c := e.extManage.restarts[ev.Extension]
	switch ev.State {
	case exthost.StateRunning, exthost.StateRestartWait:
		if !ev.ByRestart {
			return e.op
		}
	case exthost.StateNotStarted:
		if ev.ByRestart {
			return e.op
		}
		c = nil
	case exthost.StateDisabled:
		if !ev.ByRestart {
			c = nil
		}
	case exthost.StateStarting, exthost.StateStopping:
		return e.op
	}
	delete(e.extManage.restarts, ev.Extension)
	return e.restartAsker(c)
}

// restartAsker は、:ext restart の結果を知らせる client を返す。記録した client の c が無いか終わっていれば、操作中の client にする。
func (e *Editor) restartAsker(c *clientView) *clientView {
	if c == nil || c.detached {
		return e.op
	}
	return c
}

// restartRefused は、:ext restart が、宣言ファイルを確かめた結果、動いている拡張機能を止めなかったことを、実行した client に知らせる。
//
// req: FR-505, FR-524
func (e *Editor) restartRefused(ev *exthost.RestartRefused) {
	c := e.restartAsker(e.extManage.restarts[ev.Extension])
	delete(e.extManage.restarts, ev.Extension)
	text := fmt.Sprintf("拡張機能 %s は、%s", ev.Extension, manifestRefusal(ev.Err, "起動し直しませんでした", "反映するには"))
	e.withView(c, func(e session) { e.showError(errors.New(text)) })
}

// manifestRefusal は、宣言ファイルを確かめた誤り err（checkManifest）のために拡張機能を起動しなかったか、止めなかったことの、理由と直し方の文を返す。
// done は、しなかったこと、purpose は、本体の起動し直しの目的である。
func manifestRefusal(err error, done, purpose string) string {
	var invalid *config.Error
	switch {
	case errors.As(err, &invalid):
		return fmt.Sprintf("宣言ファイルに誤りがあるので%s: %s", done, invalid)
	case errors.Is(err, exthost.ErrManifestChanged):
		return fmt.Sprintf("宣言ファイルが変わったので%s。%s、本体の起動し直しが要ります", done, purpose)
	}
	return fmt.Sprintf("宣言ファイルを確かめられないので%s: %v", done, err)
}

// notStartedText は、宣言ファイルが変わったか確かめられないので起動しなかった拡張機能の、理由と直し方の文を返す。
// 起動しなかったときの知らせ（stoppedText）と、後から操作を呼んだときの誤り（unavailableError）で同じ文を使う。
func notStartedText(err error) string {
	return manifestRefusal(err, "起動しませんでした", "使うには")
}

// stoppedText は、拡張機能が止まったか、起動しなかった状態の変化 ev（再起動待ちか無効）の知らせの文を返す。
//
// req: FR-524
func (e *Editor) stoppedText(ev *exthost.StateChange) string {
	var text string
	switch {
	case errors.Is(ev.Err, exthost.ErrManifestChanged), ev.State == exthost.StateRestartWait && errors.Is(ev.Err, exthost.ErrManifestCheck):
		// どちらも、本体が起動をやめたもので、拡張機能が終わったのではないので、「異常終了しました」とは書かない。
		return fmt.Sprintf("拡張機能 %s は、%s", ev.Extension, notStartedText(ev.Err))
	case ev.State == exthost.StateDisabled:
		text = e.disabledText(ev.Extension)
	default:
		text = fmt.Sprintf("拡張機能 %s が異常終了しました", ev.Extension)
	}
	if ev.Err != nil {
		text += ": " + ev.Err.Error()
	}
	return text
}

// disabledText は、失敗が続いて拡張機能 id を無効にした知らせの文を返す。戻し方を、異常の理由（呼び出し側が後に続ける）より前に書く。
//
// req: FR-505
func (e *Editor) disabledText(id string) string {
	how := fmt.Sprintf(":ext restart %s で起動し直せます", id)
	if e.extManage.outdated[id] {
		how = "本体の起動し直しが要ります"
	}
	return fmt.Sprintf("拡張機能 %s は失敗が続いたので無効にしました（%s）", id, how)
}

// checkManifest は、拡張機能 s の宣言ファイルが、本体が読んだときから変わっていないことを確かめる（exthost.Config.CheckManifest の doc のとおり）。
// 変わっていれば、exthost.ErrManifestChanged を包んだ誤りを返す。宣言ファイルとして誤っていれば、その内容（*config.Error）も包む。
// ファイルの読み取りを待つので、イベントループの上では呼ばない。別の goroutine から呼ぶので、エディタの状態を使わない。
func checkManifest(ctx context.Context, s *exthost.Spec) error {
	changed, err := config.ManifestChanged(ctx, s.Dir, s.Declared)
	switch {
	case !changed:
		return err
	case err != nil:
		return fmt.Errorf("%w: %w", exthost.ErrManifestChanged, err)
	}
	return exthost.ErrManifestChanged
}

// changedManifests は、specs のうち、宣言ファイルが本体の読んだときから変わったか、確かめられなかったものの、ID から理由への対応を返す。
// 1 つを確かめる時間の上限は、起動の前の確かめと同じ期限（既定）にする。
func changedManifests(ctx context.Context, specs []exthost.Spec) map[string]error {
	out := map[string]error{}
	for i := range specs {
		one, cancel := context.WithTimeout(ctx, exthost.DefaultInitTimeout)
		if err := checkManifest(one, &specs[i]); err != nil {
			out[specs[i].Manifest.ID] = err
		}
		cancel()
	}
	return out
}

// markOutdated は、:ext sync が Disable で止め、使うには本体の起動し直しが要る拡張機能として、id を記録する。
// 本体は宣言ファイルを読み直さないので、記録は server が終わるまで残す。
func (e *Editor) markOutdated(id string) {
	if e.extManage.outdated == nil {
		e.extManage.outdated = map[string]bool{}
	}
	e.extManage.outdated[id] = true
}
