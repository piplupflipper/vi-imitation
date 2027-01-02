package editor

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/piplupflipper/vi-imitation/internal/buffer"
	"github.com/piplupflipper/vi-imitation/internal/config"
	"github.com/piplupflipper/vi-imitation/internal/exthost"
	"github.com/piplupflipper/vi-imitation/internal/extmgr"
	"github.com/piplupflipper/vi-imitation/internal/ui"
)

// :ext（拡張機能の管理。基本設計 5.6、要件定義 4.13）。
//
// コマンドラインの :ext sync と :ext update は、設定ファイルの extensions.install に並べた拡張機能を、
// イベントループの外の goroutine で internal/extmgr の Sync に渡して取得、ビルド、入れ替え、削除する。
// :ext update は、ロックファイルの記録を使わずに版を解決し直す（extmgr.Options.Update。ブランチの版を最新にする）。
// :ext restart は、拡張機能を 1 つ起動し直す（extrestart.go）。
//
// :ext は本体のコマンドだが、ex パッケージの表には置かず、拡張機能のコマンド（ex.State.ExtCommand）と同じ口から呼ぶ。
// コマンドラインの表（exCommands）に、拡張機能の ID の代わりに extManagerExtension を入れ、extQuery.Action が受け取る。
// 引数を行末まで取ること、範囲と ! を取らないことは、拡張機能のコマンドと同じである。
//
// 終わった後の扱いは次のとおりにする（仮）。宣言ファイルを読み直して反映することはしない。
//
//   - 更新したもの（extmgr.ActionUpdated）が本体の使っている拡張機能なら、exthost.Host.Reload で止め、新しい実行ファイルを起動し直す
//     （開いているバッファのファイルの種類で起動するものはすぐに、それ以外は次の起動の契機で）。
//     今の宣言ファイルが、本体が読んだ宣言と違うとき（キー、コマンド、起動の契機）は Reload せず、稼働中なら前の版を動かし続け、
//     本体を起動し直すまで反映しない。比べる相手は、この :ext sync の前のファイルではなく、本体が読んだ宣言なので、
//     前の :ext sync と、別の server の :ext sync が変えたものも見つける（checkManifest）。
//     ID が変わったときは前の ID の拡張機能を止め、本体を起動し直すまで新しい版は使えない
//   - 新しく入れたもの（extmgr.ActionInstalled）は、本体を起動し直すと使える
//   - 削除したもの（extmgr.ActionRemoved）が本体の使っている拡張機能なら、exthost.Host.Disable で止める
//
// 宣言ファイルが変わった拡張機能は、どの契機でも、異常の後の再起動でも、exthost が起動しない（exthost.ErrManifestChanged）。
// Disable で止めたものは、markOutdated で記録する。どちらも、:ext restart では起動し直さない（extrestart.go）。
// 起動し直しが要るものがあれば、結果の知らせにその旨を書く。
// 起動したままの差し替え（exthost と、キーマップとコマンドラインの表を作り直すこと）は、段階 3 の範囲では持たない。

// extManagerExtension は、コマンドラインの表（exCommands）で :ext に入れる拡張機能の ID の代わりの値である。
// 空白を含むので、宣言ファイルの拡張機能の ID（空白を含めない。ext.Manifest.Validate）と重ならない。
const extManagerExtension = " extmgr"

// extCommandName は、:ext のコマンドの名前である。
const extCommandName = "ext"

// :ext の最初の引数である。
const (
	extArgSync    = "sync"
	extArgUpdate  = "update"
	extArgRestart = "restart"
)

// ExtManagerConfig は、:ext sync の設定である（基本設計 5.6）。ゼロ値は、本体の既定の置き場所を使う。
type ExtManagerConfig struct {
	// ConfigPath は、extensions.install を読む設定ファイルのパスである。ロックファイルはその隣に置く（FR-103）。
	// 空なら config.DefaultPath を使う。
	ConfigPath string
	// ExtensionDirs は、拡張機能を探すディレクトリ（config.ExtensionDirs の結果）である。
	// 1 つ目に拡張機能を入れ、2 つ目以降を同梱の拡張機能として、隠すかを調べる（extmgr.Options.BundledDirs）。
	// nil なら config.ExtensionDirs に本体の実行ファイルのパスを渡して決める。
	ExtensionDirs []string
	// Git、Go、Env は、extmgr.Options の同じ名前の項目にそのまま渡す。テストが、利用者の Go のキャッシュと git の設定を使わないために入れる。
	Git, Go string
	Env     []string
}

// editorExtManage は、:ext による拡張機能の管理の状態である（Editor.extManage）。本体の全体で 1 つだけ持つ。
// 読み書きするのはイベントループの goroutine だけである。:ext sync の goroutine は、進み具合と結果を扱う関数を inspect で送り、
// イベントループに実行させる（startExtSync）。
// 表は、最初に書き込むときに作る（stopExtension、restartExtension、markOutdated）。
type editorExtManage struct {
	// sync は、実行中の :ext sync である。無ければ nil。進み具合と結果は inspect で届く。
	sync *extSyncJob
	// stopped は、:ext sync が削除の後に Disable で止めた拡張機能の ID である。無効になった知らせを異常として出さない（stateChange）。
	stopped map[string]bool
	// restarts は、:ext restart の起動し直しの途中の拡張機能の ID から、コマンドを実行した client への表である（extrestart.go。FR-505）。
	restarts map[string]*clientView
	// outdated は、:ext sync が Disable で止め、使うには本体の起動し直しが要る拡張機能の ID である（markOutdated）。
	// 宣言ファイルが変わった拡張機能は、記録せずに、要るときに今のファイルと比べる（checkManifest）。
	outdated map[string]bool
}

// extSyncJob は、実行中の :ext sync である。イベントループの goroutine だけが触る。
type extSyncJob struct {
	cancel context.CancelFunc
	// client は、コマンドを実行した client である。進み具合と結果を出す（messages.go の otherAsker）。
	client *clientView
}

// extSyncResult は、:ext sync の goroutine からイベントループへ渡す結果である。
type extSyncResult struct {
	extDir   string
	outcomes []extmgr.Outcome
	err      error
	// configErrs は、設定ファイルを読んだときの誤りである。
	configErrs []error
	// keepUnlisted は、設定の誤りのために削除をしなかったことである。
	keepUnlisted bool
	// before は、Sync の前に extDir にあった拡張機能の名前から宣言ファイルの中身への対応である。
	before map[string][]byte
	// after は、Sync の後の同じ対応である。
	after map[string][]byte
	// changed は、本体が使っている拡張機能のうち、Sync の後の宣言ファイルが、本体が読んだ宣言と違うか、確かめられなかったものの、
	// ID から理由への対応である（changedManifests）。
	changed map[string]error
}

// addExtManagerCommand は、コマンドラインの表に :ext を足す。拡張機能が同じ ID のコマンドを宣言していれば、本体の :ext を優先し、誤りを返す。
func addExtManagerCommand(cmds map[string]string) error {
	prev, ok := cmds[extCommandName]
	cmds[extCommandName] = extManagerExtension
	if ok {
		return fmt.Errorf("拡張機能 %s のコマンド %s は本体の :%s と重なるので、コマンドラインからは呼べない", prev, extCommandName, extCommandName)
	}
	return nil
}

// extManagerAction は、コマンドラインの :ext の引数 text を実行する。
// 時間のかかる処理は別の goroutine で始めるだけで、すぐに戻る。
//
// req: FR-102
func (e *Editor) extManagerAction(text string) error {
	if args := strings.Fields(text); len(args) > 0 && args[0] == extArgRestart {
		return e.restartExtension(args[1:])
	}
	switch strings.TrimSpace(text) {
	case extArgSync:
		return e.startExtSync(false)
	case extArgUpdate:
		return e.startExtSync(true)
	}
	return fmt.Errorf("E475: 無効な引数です: %s（:ext sync、:ext update、:ext restart <ID> のどれか）", text)
}

// extManagerTx は、extQuery.Action が :ext に返す、編集の無いトランザクションである。
func extManagerTx(b *buffer.Buffer) buffer.Transaction {
	return buffer.Transaction{BaseVersion: b.Version()}
}

// extPaths は、ExtManagerConfig から、設定ファイルのパスと拡張機能を探すディレクトリを決める。
func (e *Editor) extPaths() (configPath string, dirs []string, err error) {
	mc := e.cfg.ExtManager
	configPath = mc.ConfigPath
	if configPath == "" {
		if configPath, err = config.DefaultPath(); err != nil {
			return "", nil, fmt.Errorf("設定ファイルの場所を決められません: %w", err)
		}
	}
	dirs = mc.ExtensionDirs
	if dirs == nil {
		exe, xerr := os.Executable()
		if xerr != nil {
			exe = ""
		}
		dirs = config.ExtensionDirs(exe)
	}
	if len(dirs) == 0 || dirs[0] == "" {
		return "", nil, errors.New("拡張機能を入れるディレクトリを決められません（XDG_DATA_HOME と HOME が無い）")
	}
	return configPath, dirs, nil
}

// startExtSync は、:ext sync（update が true なら :ext update）を別の goroutine で始める。
// 進み具合はメッセージの行に出し、終わったら extSyncFinished が結果を知らせる。
// Run が戻ったら取り消す（git と go の子プロセスは extmgr がプロセスグループごと終わらせる）。
// ほかの :ext sync の実行中と、:ext restart の起動し直しの途中なら、何も取得せずに誤りを返す。
func (e *Editor) startExtSync(update bool) error {
	if e.extManage.sync != nil {
		return errExtSyncRunning
	}
	if err := e.restartingError(); err != nil {
		return err
	}
	configPath, dirs, err := e.extPaths()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(context.Background())
	e.extManage.sync = &extSyncJob{cancel: cancel, client: e.view}
	e.message = infoMessage("拡張機能を取得しています（:ext sync）")
	mc := e.cfg.ExtManager
	used := e.cfg.Extensions // New の後は変えないので、goroutine で読んでよい
	stop := e.stop
	post := func(f func()) bool {
		select {
		case e.inspect <- f:
			return true
		case <-stop:
			return false
		}
	}
	go func() {
		defer e.recoverPanic()
		defer cancel()
		res := extSyncResult{extDir: dirs[0]}
		cfg, errs := config.Load(configPath)
		res.configErrs = errs
		res.keepUnlisted = !cfg.ExtensionInstallValid
		specs := make([]extmgr.Spec, len(cfg.ExtensionInstall))
		for i, x := range cfg.ExtensionInstall {
			specs[i] = extmgr.Spec(x)
		}
		res.before = readManifests(dirs[0])
		opts := extmgr.Options{
			ExtensionsDir: dirs[0],
			LockPath:      filepath.Join(filepath.Dir(configPath), extmgr.LockFileName),
			Update:        update,
			KeepUnlisted:  res.keepUnlisted,
			BundledDirs:   dirs[1:],
			Git:           mc.Git,
			Go:            mc.Go,
			Env:           mc.Env,
			Progress: func(ev extmgr.Event) {
				if text := extSyncProgress(ev); text != "" {
					post(func() {
						if job := e.extManage.sync; job != nil {
							e.showSyncProgress(job.client, infoMessage(text))
						}
					})
				}
			},
		}
		res.outcomes, res.err = extmgr.Sync(ctx, specs, opts)
		res.after = readManifests(dirs[0])
		res.changed = changedManifests(ctx, used)
		post(func() { e.extSyncFinished(res) })
	}()
	if stop != nil {
		go func() {
			defer e.recoverPanic()
			select {
			case <-stop:
				cancel()
			case <-ctx.Done():
			}
		}()
	}
	return nil
}

// showSyncProgress は、進み具合 m を、コマンドを実行した client asker のメッセージの行に出す。出せなければ捨てる（showAsked）。
// 履歴に残すと、拡張機能の数が多いときに、ほかの誤りが履歴の上限から押し出される。結果は後で必ず知らせる。
func (e *Editor) showSyncProgress(asker *clientView, m ui.Message) {
	if c := e.otherAsker(asker); c != nil {
		e.withView(c, func(e session) { e.showAsked(shownNotice{msg: m}) })
		return
	}
	e.message = m
}

// extSyncProgress は、進み具合 ev をメッセージの行の文にする。出さないものは空を返す。
func extSyncProgress(ev extmgr.Event) string {
	switch ev.Phase {
	case extmgr.PhaseFetch, extmgr.PhaseBuild, extmgr.PhaseInstall, extmgr.PhaseRemove:
		return fmt.Sprintf("[%d/%d] %s: %s", ev.Index, ev.Total, ev.Name, ev.Phase)
	case extmgr.PhaseDone:
		return fmt.Sprintf("[%d/%d] %s: %s", ev.Index, ev.Total, ev.Name, ev.Outcome.Action)
	case extmgr.PhaseWarning:
	}
	return ""
}

// readManifests は、dir の直下の拡張機能のディレクトリの名前から、宣言ファイルの中身への対応を返す。読めないものは入れない。
func readManifests(dir string) map[string][]byte {
	out := map[string][]byte{}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return out
	}
	for _, de := range entries {
		if data, err := os.ReadFile(filepath.Join(dir, de.Name(), config.ManifestFileName)); err == nil {
			out[de.Name()] = data
		}
	}
	return out
}

// usedSpec は、本体が使っている拡張機能のうち、ID が id で、宣言ファイルのディレクトリが dir のものがあるかを返す。
func (e *Editor) usedSpec(id, dir string) bool {
	if id == "" {
		return false
	}
	for _, s := range e.cfg.Extensions {
		if s.Manifest.ID == id && filepath.Clean(s.Dir) == filepath.Clean(dir) {
			return true
		}
	}
	return false
}

// usedIn は、本体が使っている拡張機能のうち、宣言ファイルのディレクトリが dir のものの ID を返す。無ければ空を返す。
// ID が変わった後の更新では、結果の ID が、本体が使っている前の ID と違うので、ディレクトリで探す。
func (e *Editor) usedIn(dir string) string {
	for _, s := range e.cfg.Extensions {
		if filepath.Clean(s.Dir) == filepath.Clean(dir) {
			return s.Manifest.ID
		}
	}
	return ""
}

// untilRestart は、すぐに反映しない更新の知らせに添える、本体を起動し直すまでの状態の文を返す。
// used は、更新したディレクトリの拡張機能を本体が使っているときの ID で、使っていなければ空である（usedIn）。
// 本体が使っているものは、宣言ファイルが本体の読んだ宣言と違うか、Disable で止めた後に呼ぶ。
//
//   - 前の版が動く: プロセスが稼働中である。宣言ファイルが変わった後には起動しないので、変わる前の版のプロセスである
//   - 使えない: 本体がこの拡張機能を使っていないか、プロセスが無いか、止めている途中である。次に起動しようとしても起動しない
//
// 起動中は、宣言ファイルを確かめる前か後かをここでは決められず、どちらになるかが確かでないので、空を返す。
//
// req: FR-524
func (e *Editor) untilRestart(used string) string {
	const unusable = "（それまでは使えない）"
	if used == "" {
		return unusable
	}
	switch st, _ := e.host.State(used); st {
	case exthost.StateRunning:
		return "（それまでは前の版が動く）"
	case exthost.StateStarting:
		return ""
	case exthost.StateNotStarted, exthost.StateStopping, exthost.StateRestartWait, exthost.StateDisabled:
	}
	return unusable
}

// extSyncFinished は、:ext sync の結果を知らせ（showSyncResult）、入れ替えた拡張機能と削除した拡張機能を止める。
//
// req: FR-102, FR-103, FR-121, FR-122
func (e *Editor) extSyncFinished(res extSyncResult) {
	var asker *clientView
	if job := e.extManage.sync; job != nil {
		asker = job.client
	}
	e.extManage.sync = nil
	var report []string
	for _, ce := range res.configErrs {
		report = append(report, "設定ファイル: "+ce.Error())
	}
	if res.keepUnlisted {
		report = append(report, "設定ファイルの extensions.install に誤りがあるので、設定から外した拡張機能を削除しなかった")
	}
	counts := map[extmgr.Action]int{}
	restart := false
	for _, o := range res.outcomes {
		counts[o.Action]++
		dir := filepath.Join(res.extDir, o.Name)
		switch o.Action {
		case extmgr.ActionUpdated:
			used := e.usedIn(dir)
			rewritten := o.ID != o.PreviousID || !bytes.Equal(res.before[o.Name], res.after[o.Name])
			if used != "" && o.PreviousID == used && o.ID != used {
				e.retireExtension(used)
			}
			// 宣言ファイルが変わったら（command のパスが変わりうる）、Reload しても exthost は起動せず、動いている前の版を失うだけなので、
			// 前の版のプロセスを動かし続け、起動し直しを求める（PR #220 のレビューの推奨 3）。
			// 本体が使っているものは、この :ext sync の前のファイルでなく、本体が読んだ宣言と比べて決める（#959、#970）。
			changed, outdated := res.changed[used], e.extManage.outdated[used]
			why := ""
			switch {
			case used != "" && changed == nil && !outdated:
				e.stopExtension(used, e.host.Reload)
			case changed != nil && !errors.Is(changed, exthost.ErrManifestChanged):
				why = "更新した。" + manifestRefusal(changed, "まだ反映していない", "")
			case rewritten:
				why = "宣言ファイルが変わったので、本体を起動し直すと反映する"
			case outdated:
				why = "更新した。前の :ext sync の結果をまだ反映していないので、本体を起動し直すと反映する"
			case used != "":
				why = "更新した。本体が起動した後に宣言ファイルが変わっているので、本体を起動し直すと反映する"
			}
			if why != "" {
				restart = true
				report = append(report, fmt.Sprintf("%s: %s%s", o.Name, why, e.untilRestart(used)))
			}
		case extmgr.ActionInstalled:
			restart = true
			report = append(report, fmt.Sprintf("%s: 入れた。本体を起動し直すと使える", o.Name))
		case extmgr.ActionRemoved:
			if e.usedSpec(o.ID, dir) {
				e.retireExtension(o.ID)
			}
		case extmgr.ActionFailed:
			if o.Commit == "" && e.usedSpec(o.PreviousID, dir) {
				// 入れ替えの途中で前の版を戻せず、拡張機能のディレクトリから無くなった。
				e.retireExtension(o.PreviousID)
			}
			report = append(report, fmt.Sprintf("%s: 失敗: %v", o.Name, o.Err))
		case extmgr.ActionKept:
			report = append(report, fmt.Sprintf("%s: 手で置いたものなので削除しなかった", o.Name))
		case extmgr.ActionUnchanged:
		}
		if o.Warning != nil {
			report = append(report, fmt.Sprintf("%s: %v", o.Name, o.Warning))
		}
	}

	level := ui.MessageInfo
	var summary string
	switch {
	case res.err != nil && len(res.outcomes) == 0:
		level = ui.MessageError
		summary = "拡張機能の取得に失敗しました: " + res.err.Error()
	default:
		summary = fmt.Sprintf("拡張機能: 追加 %d、更新 %d、削除 %d、変更なし %d、失敗 %d",
			counts[extmgr.ActionInstalled], counts[extmgr.ActionUpdated], counts[extmgr.ActionRemoved],
			counts[extmgr.ActionUnchanged], counts[extmgr.ActionFailed])
		switch {
		case res.err != nil:
			level = ui.MessageError
			report = append(report, "誤り: "+res.err.Error())
			summary += "（誤りあり）"
		case counts[extmgr.ActionFailed] > 0:
			level = ui.MessageError
		case len(report) > 0:
			level = ui.MessageWarning
		}
		if restart {
			summary += "。本体を起動し直すと反映します"
		}
	}
	e.showSyncResult(asker, ui.Message{Text: summary, Level: level}, report)
	e.log.Info("ext sync finished", "summary", summary, "details", strings.Join(report, "; "))
}

// showSyncResult は、:ext sync の結果 m と内訳 report を知らせる。asker は、コマンドを実行した client である。
//
// m が誤りなら、操作中の client と asker の両方のメッセージの行に、誤りでなければ asker のメッセージの行に出す（messages.go の規則）。
// 内訳のポップアップは asker に出す。asker が操作中の client でなく、今は知らせが見えないか、フォーカスのあるポップアップを
// 出していれば、asker の入力の途中のものを壊さないように、ポップアップを出さずに、内訳を履歴に残す。
func (e *Editor) showSyncResult(asker *clientView, m ui.Message, report []string) {
	show := func(session) ui.Message { return m }
	if m.Level == ui.MessageError {
		e.showBoth(asker, shownNotice{}, show)
	} else {
		e.tellAsker(asker, show)
	}
	note := func() {
		for _, r := range report {
			e.noteMessage(ui.Message{Text: r, Level: m.Level})
		}
	}
	if m.Level == ui.MessageError {
		// 本体の誤りは、:messages で読み直せるように履歴に残す（messages.go。#229 のレビューの推奨 6）。内訳も 1 行ずつ残す。
		note()
	}
	if len(report) == 0 || e.cur == nil {
		return
	}
	// 1 行に収まらない内訳（失敗の理由、警告、起動し直しの要るもの）は、画面の中央のポップアップに出す。
	// #179 の裁定の ACP と DAP の出力と同じ扱い（オーケストレータの仮の決定）で、端末多重化ソフトの中ではペインに出すが、
	// ペインを開く口がまだ無いので、中でも外の規則（client の画面の中央）で出す。
	// 段階 3 のポップアップの部品（#236）では、中央のポップアップにフォーカスを入れて出し、<Esc> で閉じる。
	open := func(e session) { e.openTextFloat(":ext sync", m.Text+"\n\n"+strings.Join(report, "\n"), true) }
	c := e.otherAsker(asker)
	if c == nil {
		open(e.here())
		return
	}
	e.withView(c, func(e session) {
		switch {
		case !e.hidesNotice() && !e.inFocusedPopup():
			open(e)
		case m.Level != ui.MessageError:
			note()
		}
	})
}

// retireExtension は、本体を起動し直すまで使えなくなった拡張機能 id を、exthost.Host.Disable で止め、:ext restart を断るように記録する。
func (e *Editor) retireExtension(id string) {
	e.markOutdated(id)
	e.stopExtension(id, e.host.Disable)
}

// stopExtension は、拡張機能 id を stop（exthost.Host.Reload か Disable）で止める。誤りはログに記録するだけにする。
// 止めた ID を extManage.stopped に記録し、無効になった知らせを異常として出さないようにする。
func (e *Editor) stopExtension(id string, stop func(string) error) {
	if e.extManage.stopped == nil {
		e.extManage.stopped = map[string]bool{}
	}
	e.extManage.stopped[id] = true
	if err := stop(id); err != nil && !errors.Is(err, exthost.ErrClosed) {
		e.log.Warn("拡張機能を止められない", "extension", id, "err", err)
	}
}
