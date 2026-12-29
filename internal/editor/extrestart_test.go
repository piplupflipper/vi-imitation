package editor

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/internal/command"
	"github.com/piplupflipper/vi-imitation/internal/exthost"
	"github.com/piplupflipper/vi-imitation/internal/extmgr"
	"github.com/piplupflipper/vi-imitation/internal/ui"
)

// fakeHoldStopEnv は、テスト用の拡張機能が、shutdown を受け取った後に終わるのを待つ間だけあるファイルのパスを渡す環境変数である。
const fakeHoldStopEnv = "FAKE_HOLD_STOP"

// gatedExt は、起動するたびにプロセス ID を記録し、起動と終了の時点をテストがファイルで決める、テスト用の拡張機能である。
// 待ちをファイルで決めるので、起動し直しの途中の状態を、時間の見積もりに頼らずに作れる。
type gatedExt struct {
	t   *testing.T
	dir string
}

// gatedExt の、ある間だけ動きを変えるファイルの名前である。
const (
	holdStart = "hold-start" // 起動したプロセスが、本体と通信を始めずに待つ
	holdStop  = "hold-stop"  // shutdown を受け取ったプロセスが、終わらずに待つ
	failStart = "fail"       // 起動したプロセスが、すぐに異常で終わる
)

// gate は、拡張機能の定義 spec の起動のコマンドを包み、gatedExt にする。
func gate(t *testing.T, spec *exthost.Spec) *gatedExt {
	t.Helper()
	g := &gatedExt{t: t, dir: t.TempDir()}
	script := fmt.Sprintf(`D='%s'
echo $$ >> "$D/pids"
if [ -e "$D/%s" ]; then echo "fake failure" >&2; exit 3; fi
while [ -e "$D/%s" ]; do sleep 0.01; done
%s="$D/%s" exec "$0" "$@"`, g.dir, failStart, holdStart, fakeHoldStopEnv, holdStop)
	m := &spec.Manifest
	m.Args = append([]string{"-c", script, m.Command}, m.Args...)
	m.Command = "/bin/sh"
	return g
}

func (g *gatedExt) hold(name string) {
	g.t.Helper()
	if err := os.WriteFile(filepath.Join(g.dir, name), nil, 0o600); err != nil {
		g.t.Fatal(err)
	}
}

func (g *gatedExt) release(name string) {
	g.t.Helper()
	if err := os.Remove(filepath.Join(g.dir, name)); err != nil && !errors.Is(err, os.ErrNotExist) {
		g.t.Fatal(err)
	}
}

// pids は、これまでに起動したプロセスの ID を、起動した順に返す。
func (g *gatedExt) pids() []int {
	data, _ := os.ReadFile(filepath.Join(g.dir, "pids"))
	var out []int
	for _, f := range strings.Fields(string(data)) {
		if pid, err := strconv.Atoi(f); err == nil {
			out = append(out, pid)
		}
	}
	return out
}

// wantProcesses は、起動したプロセスが n 個で、最後のもののほかは残っていないことを確かめる。
func (g *gatedExt) wantProcesses(n int) {
	g.t.Helper()
	pids := g.pids()
	if len(pids) != n {
		g.t.Errorf("起動したプロセス = %v, want %d 個", pids, n)
		return
	}
	for _, pid := range pids[:n-1] {
		if err := syscall.Kill(pid, 0); !errors.Is(err, syscall.ESRCH) {
			g.t.Errorf("前のプロセス %d が残っている（%v）", pid, err)
		}
	}
}

// 起動し直しの知らせの文である。
const (
	restartingFake = "拡張機能 fake を起動し直しています"
	restartedFake  = "拡張機能 fake を起動し直しました"
)

// slowStop は、テストが終了を待たせる間に本体がシグナルを送らず、起動を待たせる間に異常とみなさない期限である。
var slowStop = exthost.Config{ShutdownTimeout: 30 * time.Second, InitTimeout: 30 * time.Second}

// startGated は、fakeSpecs の fake を gatedExt にし、a.txt を開いたエディタを動かす。
func startGated(t *testing.T, cfg Config, text string) (*harness, *gatedExt) {
	t.Helper()
	specs := fakeSpecs(t)
	g := gate(t, &specs[0])
	cfg.Extensions = specs
	cfg.WorkDir = writeFiles(t, map[string]string{"a.txt": text})
	h := start(t, cfg, "a.txt")
	t.Cleanup(func() { g.release(holdStop); g.release(holdStart) }) // エディタの終了より先に動く
	return h, g
}

// runFake は、fake を起動の契機（コマンド）で起動し、稼働中になるまで待つ。
func (h *harness) runFake() {
	h.t.Helper()
	h.keys(":fake.echo x<CR>")
	h.eventually("fake の起動", func() bool { return h.messageInLoop().Text == `args={"text":"x"}` })
}

func (h *harness) waitText(want string) {
	h.t.Helper()
	h.eventually(want, func() bool { return h.messageInLoop().Text == want })
}

// 動いている拡張機能の :ext restart は、前のプロセスを止めてから次を起動し、前のプロセスの表示とポップアップを消し、
// 受け付けたことと済んだことを知らせる。待っている間もキーを処理し、新しいプロセスには開いているバッファを送り直す。
//
// req: FR-505
func TestExtRestartRunning(t *testing.T) {
	h, g := startGated(t, Config{Host: slowStop}, "abc\n")
	h.keys(":fake.popup list<CR>")
	h.eventually("ポップアップ", func() bool { return h.floatInLoop() != nil })
	var view uint64
	h.e.do(func() { view = h.floatInLoop().id })
	h.waitPopupOpened(view) // 後から届くと、下で待つ restartingFake を上書きする
	h.e.do(func() {
		// カーソルはポップアップの中なので、a.txt のバッファ（最初のもの）を指して置く。
		a := h.e.bufs[0]
		if !h.e.setDiagnostics("fake", ext.DiagnosticSetParams{
			Buffer: a.id, Version: ext.Version(a.buf.Version()), Diagnostics: []ext.Diagnostic{{Message: "old"}},
		}) {
			t.Error("診断を置けない")
		}
	})
	g.hold(holdStop)
	h.keys(":ext restart fake<CR>")
	h.waitText(restartingFake)
	h.eventually("停止中", func() bool { return h.state("fake") == exthost.StateStopping })
	g.wantProcesses(1)
	g.release(holdStop)
	h.waitText(restartedFake)
	g.wantProcesses(2)
	h.e.do(func() {
		if h.floatInLoop() != nil {
			t.Error("前のプロセスのポップアップが残っている")
		}
		if d := h.e.bufs[0].diagnostics["fake"]; len(d) != 0 {
			t.Errorf("前のプロセスの診断が残っている: %v", d)
		}
		if len(h.e.extManage.restarts) != 0 {
			t.Errorf("記録が残っている: %v", h.e.extManage.restarts)
		}
	})
	h.keys(`\b`)
	h.eventually("バッファの送り直し", func() bool { return strings.HasPrefix(h.messageInLoop().Text, "bufs: open 1 a.txt") })

	// 空白が重なっても読む。止めている間もキーを処理する。
	g.hold(holdStop)
	h.keys(":ext   restart   fake  <CR>x")
	h.settle()
	if got := h.text(); got != "bc" {
		t.Errorf("止めている間の x: text = %q", got)
	}
	g.release(holdStop)
	h.waitText(restartedFake)
	g.wantProcesses(3)
}

// 失敗が続いて無効になった拡張機能は、知らせの案内のとおりの :ext restart で動くようになる。
//
// req: FR-505
func TestExtRestartDisabled(t *testing.T) {
	h, g := startGated(t, Config{Host: exthost.Config{MaxFailures: 2, RestartDelay: time.Millisecond}}, "abc\n")
	g.hold(failStart)
	h.keys(":fake.upper<CR>")
	h.waitShownPrefix("拡張機能 fake は失敗が続いたので無効にしました（:ext restart fake で起動し直せます）: ")
	h.keys(":fake.echo x<CR>")
	h.settle()
	if msg := h.message(); !strings.Contains(msg, "拡張機能が動いていません") {
		t.Errorf("無効の間の fake.echo: message = %q", msg)
	}
	g.release(failStart)
	h.keys(":ext restart fake<CR>")
	h.waitText(restartedFake)
	h.keys(":fake.upper<CR>")
	h.eventually("起動し直した後の fake.upper", func() bool { return h.cur().buf.Text() == "ABC" })
	g.wantProcesses(3)

	// 失敗の回数は 0 に戻っているので、次の失敗の 1 回目では無効にならず、異常終了として知らせる。
	h.e.do(func() { h.e.msgHistory = nil })
	g.hold(failStart)
	h.keys(":ext restart fake<CR>")
	h.waitShownPrefix("拡張機能 fake が異常終了しました: ")
}

// waitShownPrefix は、prefix で始まるメッセージがメッセージの履歴に入るまで待つ。
func (h *harness) waitShownPrefix(prefix string) {
	h.t.Helper()
	h.eventually(prefix, func() bool {
		return slices.ContainsFunc(h.e.msgHistory, func(m ui.Message) bool { return strings.HasPrefix(m.Text, prefix) })
	})
}

// まだ起動していない拡張機能と、再起動の待ちの拡張機能の :ext restart は、起動の契機も待ち時間も待たずに起動する。
//
// req: FR-505
func TestExtRestartNotRunning(t *testing.T) {
	h, g := startGated(t, Config{Host: exthost.Config{RestartDelay: time.Hour, MaxRestartDelay: time.Hour}}, "abc\n")
	h.keys(":ext restart fake<CR>")
	h.waitText(restartedFake)
	g.wantProcesses(1)
	g.hold(failStart)
	h.keys(":ext restart fake<CR>")
	h.waitShownPrefix("拡張機能 fake が異常終了しました: ")
	if st := h.state("fake"); st != exthost.StateRestartWait {
		t.Fatalf("状態 = %v, want 再起動待ち", st)
	}
	h.e.do(func() {
		if err := h.e.restartingError(); err != nil {
			t.Errorf("失敗を知らせた後も、起動し直しの途中とみなした: %v", err)
		}
	})
	g.release(failStart)
	h.keys(":ext restart fake<CR>")
	h.waitText(restartedFake)
	g.wantProcesses(3)
}

// 設計の表にある誤りでは、どの拡張機能も止めない。
//
// req: FR-505
func TestExtRestartErrors(t *testing.T) {
	h, g := startGated(t, Config{}, "abc\n")
	h.runFake()
	check := func(args, want string) {
		t.Helper()
		h.keys(":ext " + args + "<CR>")
		h.settle()
		if msg := h.message(); msg != want {
			t.Errorf(":ext %s: message = %q, want %q", args, msg, want)
		}
		if st := h.state("fake"); st != exthost.StateRunning {
			t.Errorf(":ext %s: 状態 = %v, want 稼働中", args, st)
		}
		h.e.do(func() {
			if len(h.e.extManage.restarts) != 0 {
				t.Errorf(":ext %s: 記録 = %v", args, h.e.extManage.restarts)
			}
		})
	}
	check("restart", "E471: 引数が必要です")
	check("restart fake slow", "E488: 余分な文字があります: slow")
	check("restart nope", "E475: 無効な引数です: nope（この ID の拡張機能はありません）")
	check("foo", "E475: 無効な引数です: foo（:ext sync、:ext update、:ext restart <ID> のどれか）")
	check("restarts fake", "E475: 無効な引数です: restarts fake（:ext sync、:ext update、:ext restart <ID> のどれか）")

	h.e.do(func() { h.e.extManage.sync = &extSyncJob{cancel: func() {}} })
	check("restart fake", ":ext sync の実行中です")
	h.e.do(func() { h.e.extManage.sync = nil })

	h.e.do(func() { h.e.markOutdated("fake") })
	check("restart fake", "拡張機能 fake は、:ext sync の結果を反映するために、本体の起動し直しが要ります")
	g.wantProcesses(1)
}

// :ext sync の結果を反映するために本体の起動し直しが要る拡張機能は、:ext restart を断る。
// 実行ファイルだけの更新と、本体が使っていない同じ ID の拡張機能の更新では断らない。
// 宣言ファイルが変わったときに断ることは、TestManifestChangedByOtherServer が確かめる。
//
// req: FR-505
func TestExtRestartAfterSync(t *testing.T) {
	const extDir = "/ext"
	outcome := func(a extmgr.Action, prev, id, commit string) extmgr.Outcome {
		return extmgr.Outcome{Name: "f", Action: a, PreviousID: prev, ID: id, Commit: commit}
	}
	for _, tt := range []struct {
		name    string
		outcome extmgr.Outcome
		dir     string // 本体が使っている fake の宣言ファイルのディレクトリ
		changed bool   // 宣言ファイルの中身が変わったか
		refused bool
	}{
		{"ID の変更", outcome(extmgr.ActionUpdated, "fake", "other", "c"), "/ext/f", true, true},
		{"削除", outcome(extmgr.ActionRemoved, "fake", "fake", ""), "/ext/f", false, true},
		{"前のバージョンを戻せない失敗", outcome(extmgr.ActionFailed, "fake", "fake", ""), "/ext/f", false, true},
		{"入れ替えの前の失敗", outcome(extmgr.ActionFailed, "fake", "fake", "c"), "/ext/f", false, false},
		{"実行ファイルだけの更新", outcome(extmgr.ActionUpdated, "fake", "fake", "c"), "/ext/f", false, false},
		{"使っていないほうの更新", outcome(extmgr.ActionUpdated, "fake", "fake", "c"), "/bundled/f", true, false},
		{"使っていないほうの削除", outcome(extmgr.ActionRemoved, "fake", "fake", ""), "/bundled/f", false, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			specs := fakeSpecs(t)
			specs[0].Dir = tt.dir
			h := start(t, Config{Extensions: specs})
			res := extSyncResult{extDir: extDir, outcomes: []extmgr.Outcome{tt.outcome}, before: map[string][]byte{"f": []byte("1")}, after: map[string][]byte{"f": []byte("1")}}
			if tt.changed {
				res.after["f"] = []byte("2")
			}
			h.e.do(func() { h.e.extSyncFinished(res); h.e.closeFloat(true) })
			h.keys(":ext restart fake<CR>")
			want := restartedFake
			if tt.refused {
				want = "拡張機能 fake は、:ext sync の結果を反映するために、本体の起動し直しが要ります"
			}
			h.waitText(want)
		})
	}
}

// 無効にした知らせには、起動し直す手順を、異常の理由より前に書く。:ext sync の結果のために本体の起動し直しが要る拡張機能では、
// :ext restart を断るので、本体の起動し直しが要ることを書く。
//
// req: FR-505
func TestExtDisabledNotice(t *testing.T) {
	h, g := startGated(t, Config{Host: exthost.Config{MaxFailures: 1}}, "abc\n")
	g.hold(failStart)
	h.keys(":fake.upper<CR>")
	h.waitShownPrefix("拡張機能 fake は失敗が続いたので無効にしました（:ext restart fake で起動し直せます）: ")
	g.release(failStart)
	h.keys(":ext restart fake<CR>")
	h.waitText(restartedFake)
	h.e.do(func() { h.e.markOutdated("fake") })
	if err := syscall.Kill(g.pids()[1], syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	h.waitShownPrefix("拡張機能 fake は失敗が続いたので無効にしました（本体の起動し直しが要ります）: ")
}

// 起動し直しの途中の :ext sync と :ext update は、何も取得せずに誤りにする。済んだ後の :ext sync は動く。
//
// req: FR-505
func TestExtRestartBlocksSync(t *testing.T) {
	conf := filepath.Join(t.TempDir(), "config.jsonc")
	h, g := startGated(t, Config{
		Host:       slowStop,
		ExtManager: ExtManagerConfig{ConfigPath: conf, ExtensionDirs: []string{filepath.Join(t.TempDir(), "extensions")}, Env: extSyncEnv(t)},
	}, "abc\n")
	h.runFake()
	refused := func(when string) {
		t.Helper()
		for _, args := range []string{"sync", "update"} {
			h.keys(":ext " + args + "<CR>")
			h.settle()
			if msg, want := h.message(), restartingFake+"。終わってから実行してください"; msg != want {
				t.Errorf("%sの :ext %s: message = %q, want %q", when, args, msg, want)
			}
			h.e.do(func() {
				if h.e.extManage.sync != nil {
					t.Errorf("%sの :ext %s が取得を始めた", when, args)
				}
			})
		}
	}
	g.hold(holdStop)
	g.hold(holdStart)
	h.keys(":ext restart fake<CR>")
	h.waitText(restartingFake)
	refused("止めている間")
	g.release(holdStop)
	h.eventually("2 つ目のプロセス", func() bool { return len(g.pids()) == 2 })
	refused("起動している間")
	g.release(holdStart)
	h.waitText(restartedFake)
	h.keys(":ext sync<CR>")
	h.waitMessage("拡張機能: 追加 0、更新 0、削除 0、変更なし 0、失敗 0")
}

// 止めている間の provides の操作は、次の候補の拡張機能が引き受け、候補が無ければ誤りになる。済んだ後は元の拡張機能へ戻る。
//
// req: FR-505
func TestExtRestartProviders(t *testing.T) {
	specs := providerSpecs(t)
	g := gate(t, &specs[0])
	dir := writeFiles(t, map[string]string{"a.provft": "abc\n"})
	h := start(t, Config{WorkDir: dir, Extensions: specs, FileTypes: map[string]string{".provft": "provft"}, Host: slowStop}, "a.provft")
	t.Cleanup(func() { g.release(holdStop) })
	hover := func(id string) string { return id + " hover cursor=0:0 range=- args= withheld=false" }
	h.keys(":hover<CR>")
	h.waitText(hover("lspx"))
	g.hold(holdStop)
	h.keys(":ext restart lspx<CR>")
	h.waitText("拡張機能 lspx を起動し直しています")
	h.keys(":hover<CR>")
	h.waitText(hover("dapx"))
	h.keys(":format<CR>")
	h.waitText("format の提供者がありません（ファイルの種類 provft）")
	g.release(holdStop)
	h.waitText("拡張機能 lspx を起動し直しました")
	h.keys(":hover<CR>")
	h.waitText(hover("lspx"))
}

// 起動し直しの間の :w は、待たずに、その拡張機能の保存の前の処理を省いて書き出す。済んだ後の :w では処理が戻る。
//
// req: FR-505
func TestExtRestartWrite(t *testing.T) {
	h, g := startGated(t, Config{Host: slowStop}, "fmt\n")
	path := filepath.Join(h.e.cfg.WorkDir, "a.txt")
	h.runFake()
	write := func(when, want string) {
		t.Helper()
		h.keys(":w<CR>")
		h.settle()
		if b, err := os.ReadFile(path); err != nil || string(b) != want {
			t.Errorf("%sの :w: %q, %v; want %q", when, b, err, want)
		}
	}
	g.hold(holdStop)
	g.hold(holdStart)
	h.keys(":ext restart fake<CR>")
	h.waitText(restartingFake)
	h.keys("Aa<Esc>")
	write("止めている間", "fmta\n")
	g.release(holdStop)
	h.eventually("2 つ目のプロセス", func() bool { return len(g.pids()) == 2 })
	h.keys("Ab<Esc>")
	write("起動している間", "fmtab\n")
	g.release(holdStart)
	h.waitText(restartedFake)
	write("済んだ後", "FMTab\n")
}

// マクロの再生は、起動し直しの終わりを待たずに次のキーへ進む。止めている間に同じ拡張機能のコマンドが続くと、そこで止まる。
// 未起動から起動し直したときの続くコマンドは、起動を待つ。:ext restart の誤りも再生を止める。
//
// req: FR-505
func TestExtRestartReplay(t *testing.T) {
	h, g := startGated(t, Config{Host: slowStop}, "abc\n")
	play := func(keys string) {
		t.Helper()
		h.e.do(func() { h.cur().state.Registers().Set('q', command.Register{Text: keys}) })
		h.keys("@q")
		h.settle()
	}
	play(":ext restart fake\r:fake.upper\rA!\x1b")
	if got := h.text(); got != "ABC!" {
		t.Errorf("未起動からの再生: text = %q, message = %q", got, h.message())
	}
	h.eventually("起動", func() bool { return len(h.e.extManage.restarts) == 0 })

	g.hold(holdStop)
	play(":ext restart fake\rA1\x1b")
	if got := h.text(); got != "ABC!1" {
		t.Errorf("待たずに進む再生: text = %q", got)
	}
	h.eventually("停止中", func() bool { return h.state("fake") == exthost.StateStopping })
	play(":ext restart fake\r:fake.echo x\rA2\x1b")
	if got, msg := h.text(), h.message(); got != "ABC!1" || !strings.HasPrefix(msg, "拡張機能 fake の fake.echo は使えません") {
		t.Errorf("止めている間のコマンドで止まる再生: text = %q, message = %q", got, msg)
	}
	play(":ext restart nope\rA3\x1b")
	if got, msg := h.text(), h.message(); got != "ABC!1" || !strings.HasPrefix(msg, "E475") {
		t.Errorf("誤りで止まる再生: text = %q, message = %q", got, msg)
	}
	g.release(holdStop)
	h.waitText(restartedFake)
	g.wantProcesses(2)
}

// 完了の知らせは、:ext restart を実行した client に出す。その client が先に終わっていれば、操作中の client に出す。
//
// req: FR-505
func TestExtRestartClients(t *testing.T) {
	h, g := startGated(t, Config{Host: slowStop}, "abc\n")
	b := h.attach(ClientInfo{ID: 2})
	h.runFake()
	first := func() string { return h.e.viewOf(h.clients()[0]).message.Text }

	g.hold(holdStop)
	b.keys(":ext restart fake<CR>")
	h.eventually("client 2 の受け付け", func() bool { return h.clientMessageInLoop(2) == restartingFake })
	h.keys("l") // 操作中の client を 1 にする
	h.settle()
	g.release(holdStop)
	h.eventually("client 2 の完了", func() bool { return h.clientMessageInLoop(2) == restartedFake })
	h.e.do(func() {
		if msg := first(); msg != "" {
			t.Errorf("実行していない client のメッセージ = %q", msg)
		}
	})

	g.hold(holdStop)
	b.keys(":ext restart fake<CR>")
	h.eventually("2 回目の受け付け", func() bool { return h.clientMessageInLoop(2) == restartingFake })
	b.term.closeInput()
	h.eventually("client 2 の終わり", func() bool { return len(h.clients()) == 1 })
	h.keys("l")
	h.settle()
	h.e.do(func() {
		if h.e.restartingError() == nil {
			t.Error("client が終わったことで、起動し直しの途中の記録を消した")
		}
	})
	g.release(holdStop)
	h.eventually("client 1 の完了", func() bool { return first() == restartedFake })
}

// 実行した client の記録は、起動し直しの完了か、稼働中になる前の失敗を知らせた後と、Reload か Disable が取り消したときに消す。
// 稼働中になった後の異常終了と、自動の再起動の完了では、実行した client に知らせない。
//
// req: FR-505
func TestExtRestartRecord(t *testing.T) {
	h := start(t, Config{Extensions: fakeSpecs(t)})
	h.attach(ClientInfo{ID: 2})
	h.keys("l") // 操作中の client を 1 にする
	h.settle()
	crash := errors.New("boom")
	for _, tt := range []struct {
		name string
		ev   exthost.StateChange
		// asked と op は、実行した client 2 と、操作中の client 1 のメッセージである。
		asked, op string
		kept      bool
	}{
		{"止める", exthost.StateChange{State: exthost.StateStopping}, "", "", true},
		{"起動し直すための未起動", exthost.StateChange{State: exthost.StateNotStarted, ByRestart: true}, "", "", true},
		{"起動", exthost.StateChange{State: exthost.StateStarting, ByRestart: true}, "", "", true},
		{"完了", exthost.StateChange{State: exthost.StateRunning, ByRestart: true}, restartedFake, "", false},
		{"失敗", exthost.StateChange{State: exthost.StateRestartWait, ByRestart: true, Err: crash}, "拡張機能 fake が異常終了しました: boom", "", false},
		{"自動の再起動の完了", exthost.StateChange{State: exthost.StateRunning}, "", "", true},
		{"前のプロセスの異常終了", exthost.StateChange{State: exthost.StateRestartWait, Err: crash}, "", "拡張機能 fake が異常終了しました: boom", true},
		{"Reload の取り消し", exthost.StateChange{State: exthost.StateNotStarted}, "", "", false},
		{
			"無効",
			exthost.StateChange{State: exthost.StateDisabled, Err: crash},
			"",
			"拡張機能 fake は失敗が続いたので無効にしました（:ext restart fake で起動し直せます）: boom", false,
		},
		{"宣言ファイルの変更", exthost.StateChange{State: exthost.StateDisabled, ByRestart: true, Err: exthost.ErrManifestChanged}, refusedFake, "", false},
		{
			"宣言ファイルを確かめられない",
			exthost.StateChange{State: exthost.StateRestartWait, ByRestart: true, Err: fmt.Errorf("%w: %w", exthost.ErrManifestCheck, crash)},
			"拡張機能 fake は、宣言ファイルを確かめられないので起動しませんでした: exthost: cannot check the manifest: boom", "", false,
		},
	} {
		h.e.do(func() {
			for _, c := range h.clients() {
				h.e.viewOf(c).message = ui.Message{}
			}
			h.e.extManage.restarts = map[string]*clientView{"fake": h.e.findClient(2)}
			tt.ev.Extension = "fake"
			h.e.stateChange(&tt.ev)
			if got := h.clientMessageInLoop(2); got != tt.asked {
				t.Errorf("%s: 実行した client のメッセージ = %q, want %q", tt.name, got, tt.asked)
			}
			if got := h.e.viewOf(h.clients()[0]).message.Text; got != tt.op {
				t.Errorf("%s: 操作中の client のメッセージ = %q, want %q", tt.name, got, tt.op)
			}
			if _, kept := h.e.extManage.restarts["fake"]; kept != tt.kept {
				t.Errorf("%s: 記録が残る = %v, want %v", tt.name, kept, tt.kept)
			}
			h.e.extManage.restarts = nil
		})
	}
}

// :ext restart の後の引数は、本体が使っている拡張機能の ID を、状態によらず名前の順に補う。置き換えるのは ID だけである。
//
// req: FR-505, FR-195
func TestExtRestartComplete(t *testing.T) {
	h := start(t, Config{Extensions: fakeSpecs(t)})
	for _, tt := range []struct{ keys, line, menu string }{
		{":ext r<Tab>", "ext restart", ""},
		{":ext restart <Tab>", "ext restart fake", "[fake] ftx slow"},
		{":ext restart <Tab><Tab>", "ext restart ftx", "fake [ftx] slow"},
		{":ext restart <Tab><C-e>", "ext restart ", ""},
		{":ext  restart  f<Tab>", "ext  restart  fake", "[fake] ftx"},
		{":ext restart s<Tab>", "ext restart slow", ""},
		{":ext restart x<Tab>", "ext restart x", ""},
		{":ext restart slow <Tab>", "ext restart slow ", ""},
		{":ext sync <Tab>", "ext sync ", ""},
	} {
		h.keys(tt.keys)
		h.waitCmdline(tt.keys, tt.line, tt.menu)
		h.keys("<Esc>")
	}
}

// 並びに部品を置いた拡張機能を :ext restart で起動し直しても、プロセスは 1 つで、部品は新しいプロセスが送り直したものになる。
//
// req: FR-505
func TestExtRestartStatusPart(t *testing.T) {
	spec := buildStatusScript(t)
	spec.Manifest.Command = filepath.Join(spec.Dir, spec.Manifest.Command)
	spec.Manifest.Args = []string{filepath.Join(spec.Dir, "st.go")}
	g := gate(t, &spec)
	h := start(t, Config{
		Extensions: []exthost.Spec{spec},
		StatusLine: &ui.StatusLine{Left: []string{ui.StatusPartMode, "st.review"}, Right: []string{"st.mem"}},
	})
	h.eventually("RSS", func() bool { return strings.Contains(h.statusRow(), " RSS ") })
	h.keys(":st.review before<CR>")
	h.eventually("レビューの状態", func() bool { return strings.Contains(h.statusRow(), " before ") })
	h.keys(":ext restart st<CR>")
	h.waitText("拡張機能 st を起動し直しました")
	h.eventually("起動し直した後の RSS", func() bool {
		row := h.statusRow()
		return strings.Contains(row, " RSS ") && !strings.Contains(row, " before ")
	})
	g.wantProcesses(2)
}
