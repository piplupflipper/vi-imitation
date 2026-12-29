package editor

import (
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
// コマンドは exthost.Host.Restart を呼び出すだけで、プロセスの終わりも起動も待たない。
// 起動し直しが済んだことと、稼働中になる前に異常で終わったことは、ByRestart が真の状態の変化（exthost.StateChange）で届き、
// コマンドを実行した client に知らせる（stateChange）。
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
	}
	// 動いているプロセスを止めた後では、起動できずに失うので、止める前に確かめる。
	if err := e.needsRestart(id); err != nil {
		return err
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
//   - ByRestart が真の、稼働中か再起動待ちへの変化（起動し直しの完了か、稼働中になる前の失敗）: 記録した client を返す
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
	case exthost.StateNotStarted, exthost.StateDisabled:
		if ev.ByRestart {
			return e.op
		}
		c = nil
	case exthost.StateStarting, exthost.StateStopping:
		return e.op
	}
	delete(e.extManage.restarts, ev.Extension)
	if c == nil || c.detached {
		return e.op
	}
	return c
}

// stoppedText は、拡張機能が止まったか、起動しなかった状態の変化 ev（再起動待ちか無効）の知らせの文を返す。
//
// req: FR-524
func (e *Editor) stoppedText(ev *exthost.StateChange) string {
	var text string
	switch {
	case errors.Is(ev.Err, exthost.ErrManifestChanged):
		return fmt.Sprintf("拡張機能 %s は、宣言ファイルが変わったので起動しませんでした。使うには、本体の起動し直しが要ります", ev.Extension)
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
	if e.needsRestart(id) != nil {
		how = "本体の起動し直しが要ります"
	}
	return fmt.Sprintf("拡張機能 %s は失敗が続いたので無効にしました（%s）", id, how)
}

// needsRestart は、使うために本体の起動し直しが要る拡張機能 id について、:ext restart を断る誤りを返す。要らなければ nil を返す。
// 起動し直しが要るのは、:ext sync の後に Disable で止めたもの（markOutdated）と、宣言ファイルが変わったもの（manifestChanged）である。
// 宣言ファイルは呼ぶたびに読むので、別の server の :ext sync による変更も見つける。
//
// req: FR-505, FR-524
func (e *Editor) needsRestart(id string) error {
	if e.extManage.outdated[id] {
		return fmt.Errorf("拡張機能 %s は、:ext sync の結果を反映するために、本体の起動し直しが要ります", id)
	}
	for i := range e.cfg.Extensions {
		if s := &e.cfg.Extensions[i]; s.Manifest.ID == id && manifestChanged(s) {
			return fmt.Errorf("拡張機能 %s は、宣言ファイルが変わったので、本体の起動し直しが要ります", id)
		}
	}
	return nil
}

// manifestChanged は、拡張機能 s の宣言ファイルが、本体が読んだときから変わったかを返す（config.ManifestChanged）。
// exthost.Config.ManifestChanged に渡し、別の goroutine からも呼ぶので、エディタの状態を使わない。
func manifestChanged(s *exthost.Spec) bool {
	return config.ManifestChanged(s.Dir, s.Declared)
}

// changedManifests は、specs のうち、宣言ファイルが本体の読んだときから変わったものの ID の集合を返す。
func changedManifests(specs []exthost.Spec) map[string]bool {
	out := map[string]bool{}
	for i := range specs {
		if manifestChanged(&specs[i]) {
			out[specs[i].Manifest.ID] = true
		}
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
