package editor

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/piplupflipper/vi-imitation/internal/config"
	"github.com/piplupflipper/vi-imitation/internal/exthost"
	"github.com/piplupflipper/vi-imitation/internal/extmgr"
	"github.com/piplupflipper/vi-imitation/internal/ui"
)

// 本体が読んだ後に宣言ファイルが変わった拡張機能を、古い宣言のまま起動しないこと（FR-524。基本設計 5.6）を、
// 宣言ファイルを実際に書き換えて確かめる。起動するプロセスは gatedExt で数える。

// 宣言ファイルの中身である。本体が読むのは declLoaded で、declChanged はコマンドを足したものである。
const (
	declLoaded   = `{"id": "fake", "command": "./x", "activation": [{"on": "command", "id": "fake.a"}], "contributes": {"commands": [{"id": "fake.a"}]}}`
	declChanged  = `{"id": "fake", "command": "./x", "activation": [{"on": "command", "id": "fake.a"}], "contributes": {"commands": [{"id": "fake.a"}, {"id": "fake.b"}]}}`
	declComments = "// 説明を足した\n" + declLoaded + "\n"
)

// 知らせの文である。
const (
	refusedFake    = "拡張機能 fake は、宣言ファイルが変わったので起動しませんでした。使うには、本体の起動し直しが要ります"
	needsStartFake = "拡張機能 fake は、宣言ファイルが変わったので、本体の起動し直しが要ります"
	declReport     = "f: 宣言ファイルが変わったので、本体を起動し直すと反映する"
	pendingReport  = "f: 更新した。前の :ext sync の結果をまだ反映していないので、本体を起動し直すと反映する"
)

// writeDeclaration は、拡張機能のディレクトリ dir の宣言ファイルを src にする。
func writeDeclaration(t *testing.T, dir, src string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, config.ManifestFileName), []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
}

// declare は、拡張機能の定義 spec を、dir に置いた中身が src の宣言ファイルを、本体が読んだものにする。
func declare(t *testing.T, spec *exthost.Spec, dir, src string) {
	t.Helper()
	writeDeclaration(t, dir, src)
	m, _, err := config.LoadManifest(filepath.Join(dir, config.ManifestFileName))
	if err != nil {
		t.Fatal(err)
	}
	spec.Dir, spec.Declared = dir, &m
}

// declaredExt は、宣言ファイルを置いたディレクトリ extDir/f から読んだことにした、gatedExt の fake を使うエディタである。
type declaredExt struct {
	*harness
	g      *gatedExt
	extDir string
}

func startDeclared(t *testing.T, host exthost.Config) *declaredExt {
	t.Helper()
	specs := fakeSpecs(t)
	d := &declaredExt{g: gate(t, &specs[0]), extDir: t.TempDir()}
	declare(t, &specs[0], filepath.Join(d.extDir, "f"), declLoaded)
	d.harness = start(t, Config{Extensions: specs, Host: host})
	return d
}

// write は、fake の宣言ファイルを src に入れ替える。
func (d *declaredExt) write(src string) {
	d.t.Helper()
	writeDeclaration(d.t, filepath.Join(d.extDir, "f"), src)
}

// finish は、fake を更新した :ext sync の終わりを、取得の goroutine と同じ形の結果で処理し、内訳を 1 行にして返す。
// before は、この :ext sync の前の宣言ファイルで、空なら読めなかったことにする。
func (d *declaredExt) finish(before string) (report string) {
	d.t.Helper()
	res := extSyncResult{
		extDir: d.extDir, before: map[string][]byte{}, after: readManifests(d.extDir), changed: changedManifests(d.e.cfg.Extensions),
		outcomes: []extmgr.Outcome{{Name: "f", Action: extmgr.ActionUpdated, ID: "fake", Commit: "c"}},
	}
	if before != "" {
		res.before["f"], res.outcomes[0].PreviousID = []byte(before), "fake"
	}
	d.e.do(func() {
		d.e.extSyncFinished(res)
		report = strings.ReplaceAll(popupText(d.e), "\n", "")
		d.e.closeFloat(true)
		if msg := d.messageInLoop().Text; strings.Contains(msg, "本体を起動し直すと反映します") != (report != "") {
			d.t.Errorf("メッセージ = %q、内訳 = %q", msg, report)
		}
	})
	return report
}

// wantState は、fake の状態が st になり、起動したプロセスが starts 個であることを確かめる。
func (d *declaredExt) wantState(st exthost.State, starts int) {
	d.t.Helper()
	d.eventually("fake の状態 "+st.String(), func() bool { return d.state("fake") == st })
	d.settle()
	if got := d.state("fake"); got != st {
		d.t.Errorf("状態 = %v, want %v", got, st)
	}
	if n := len(d.g.pids()); n != starts {
		d.t.Errorf("起動したプロセス = %d 個, want %d 個", n, starts)
	}
}

// refusals は、起動しなかった知らせを出した回数を返す。
func (d *declaredExt) refusals() (n int) {
	d.e.do(func() {
		for _, m := range d.e.msgHistory {
			if m.Text == refusedFake {
				n++
			}
		}
	})
	return n
}

// 別の server の :ext sync が宣言ファイルを変えた後に、この server の :ext sync が実行ファイルだけを変えても、
// 動いているプロセスを止めず、本体の起動し直しを求める。:ext restart も、プロセスを止めずに断る。
//
// req: FR-524, FR-505
func TestManifestChangedByOtherServer(t *testing.T) {
	d := startDeclared(t, exthost.Config{})
	d.runFake()
	d.write(declChanged)
	if got := d.finish(declChanged); !strings.HasSuffix(got, pendingReport) {
		t.Errorf("内訳 = %q, want %q", got, pendingReport)
	}
	d.wantState(exthost.StateRunning, 1)
	d.keys(":ext restart fake<CR>")
	d.waitText(needsStartFake)
	d.wantState(exthost.StateRunning, 1)
	d.runFake()
}

// 宣言ファイルが変わった後に異常終了した拡張機能は、自動で起動し直さず、そのことを知らせる。
//
// req: FR-524
func TestManifestChangedThenCrash(t *testing.T) {
	d := startDeclared(t, exthost.Config{RestartDelay: time.Millisecond})
	d.runFake()
	d.write(declChanged)
	if err := syscall.Kill(d.g.pids()[0], syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	d.waitText(refusedFake)
	d.wantState(exthost.StateDisabled, 1)
}

// 宣言ファイルが変わった後に、未起動の拡張機能の起動の契機が成り立っても、起動しない。知らせるのは 1 回だけである。
// 宣言ファイルが、本体が読んだ内容に戻れば、:ext restart で起動できる。
//
// req: FR-524
func TestManifestChangedThenActivated(t *testing.T) {
	d := startDeclared(t, exthost.Config{})
	d.write(declChanged)
	for range 3 {
		d.keys(":fake.echo x<CR>")
		d.settle()
		d.wantState(exthost.StateDisabled, 0)
	}
	if n := d.refusals(); n != 1 {
		t.Errorf("起動しなかった知らせ = %d 回, want 1 回", n)
	}
	d.keys(":ext restart fake<CR>")
	d.waitText(needsStartFake)
	d.write(declLoaded)
	d.keys(":ext restart fake<CR>")
	d.waitText(restartedFake)
	d.wantState(exthost.StateRunning, 1)
}

// 入っていた宣言ファイルを読めないまま、宣言ファイルの変わる版へ更新した後に、実行ファイルだけを更新しても、起動し直さない。
//
// req: FR-524
func TestManifestChangedFromUnreadable(t *testing.T) {
	d := startDeclared(t, exthost.Config{})
	d.runFake()
	d.write(declChanged)
	if got, want := d.finish(""), declReport+"（それまでは前の版が動く）"; !strings.HasSuffix(got, want) {
		t.Errorf("1 回目の内訳 = %q, want %q", got, want)
	}
	if got := d.finish(declChanged); !strings.HasSuffix(got, pendingReport) {
		t.Errorf("2 回目の内訳 = %q, want %q", got, pendingReport)
	}
	d.wantState(exthost.StateRunning, 1)
}

// :ext sync の実行中に、先に入れ替わった未起動の拡張機能の契機が成り立っても、起動しない。内訳は、使えないことを書く。
//
// req: FR-524
func TestManifestChangedDuringSync(t *testing.T) {
	d := startDeclared(t, exthost.Config{})
	d.e.do(func() { d.e.extManage.sync = &extSyncJob{cancel: func() {}} })
	d.write(declChanged)
	d.keys(":fake.echo x<CR>")
	d.wantState(exthost.StateDisabled, 0)
	if got, want := d.finish(declLoaded), declReport+"（それまでは使えない）"; !strings.HasSuffix(got, want) {
		t.Errorf("内訳 = %q, want %q", got, want)
	}
	d.wantState(exthost.StateDisabled, 0)
}

// 宣言ファイルの違いがコメントと空白だけの更新は、宣言ファイルの変わらない更新と同じく、新しい実行ファイルを起動できるようにする。
//
// req: FR-524
func TestManifestCommentsChanged(t *testing.T) {
	d := startDeclared(t, exthost.Config{})
	d.runFake()
	d.write(declComments)
	if got := d.finish(declLoaded); got != "" {
		t.Errorf("内訳 = %q, want 無し", got)
	}
	d.wantState(exthost.StateNotStarted, 1)
	d.e.do(func() { d.setMessageInLoop(ui.Message{}) })
	d.runFake()
	d.wantState(exthost.StateRunning, 2)
}
