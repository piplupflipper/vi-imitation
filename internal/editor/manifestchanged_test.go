package editor

import (
	"context"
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
	refusedFake   = "拡張機能 fake は、宣言ファイルが変わったので起動しませんでした。使うには、本体の起動し直しが要ります"
	keptFake      = "拡張機能 fake は、宣言ファイルが変わったので起動し直しませんでした。反映するには、本体の起動し直しが要ります"
	unusableFake  = "拡張機能 fake の fake.echo は使えません: 宣言ファイルが変わったので起動しませんでした。使うには、本体の起動し直しが要ります"
	declReport    = "f: 宣言ファイルが変わったので、本体を起動し直すと反映する"
	pendingReport = "f: 更新した。本体が起動した後に宣言ファイルが変わっているので、本体を起動し直すと反映する"
	stillRuns     = "（それまでは前の版が動く）"
	stillStopped  = "（それまでは使えない）"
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
		extDir: d.extDir, before: map[string][]byte{}, after: readManifests(d.extDir), changed: changedManifests(d.t.Context(), d.e.cfg.Extensions),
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
	if got := d.finish(declChanged); !strings.HasSuffix(got, pendingReport+stillRuns) {
		t.Errorf("内訳 = %q, want %q", got, pendingReport+stillRuns)
	}
	d.wantState(exthost.StateRunning, 1)
	d.keys(":ext restart fake<CR>")
	d.waitText(keptFake)
	d.wantState(exthost.StateRunning, 1)
	d.e.do(func() {
		if err := d.e.restartingError(); err != nil {
			t.Errorf("断った後も、起動し直しの途中とみなした: %v", err)
		}
	})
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
// その後にコマンドを呼ぶと、誤りに理由と直し方を書き、実行ファイルだけの更新の内訳には、使えないことを書く。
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
	if msg := d.message(); msg != unusableFake {
		t.Errorf("無効の間の fake.echo: message = %q, want %q", msg, unusableFake)
	}
	if got := d.finish(declChanged); !strings.HasSuffix(got, pendingReport+stillStopped) {
		t.Errorf("内訳 = %q, want %q", got, pendingReport+stillStopped)
	}
	d.keys(":ext restart fake<CR>")
	d.waitText(refusedFake)
	d.write(declLoaded)
	d.keys(":ext restart fake<CR>")
	d.waitText(restartedFake)
	d.wantState(exthost.StateRunning, 1)
}

// 宣言ファイルを書き損じたときは、変わったことでなく、誤りの内容を知らせる。元の内容に戻せば、:ext restart で起動できる。
//
// req: FR-524, FR-505
func TestManifestInvalid(t *testing.T) {
	const why = "宣言ファイルに誤りがあるので起動しませんでした: f/manifest.json:1:"
	d := startDeclared(t, exthost.Config{})
	d.write(declLoaded[:40])
	d.keys(":fake.echo x<CR>")
	d.waitShownPrefix("拡張機能 fake は、" + why)
	d.settle()
	d.keys(":fake.echo x<CR>")
	d.settle()
	if msg, want := d.message(), "拡張機能 fake の fake.echo は使えません: "+why; !strings.HasPrefix(msg, want) {
		t.Errorf("無効の間の fake.echo: message = %q, want %q", msg, want)
	}
	d.wantState(exthost.StateDisabled, 0)
	d.write(declLoaded)
	d.keys(":ext restart fake<CR>")
	d.waitText(restartedFake)

	d.write(declLoaded[:40])
	d.keys(":ext restart fake<CR>")
	d.waitShownPrefix("拡張機能 fake は、宣言ファイルに誤りがあるので起動し直しませんでした: f/manifest.json:1:")
	d.wantState(exthost.StateRunning, 1)
}

// stick は、fake の宣言ファイルを、書き手のいない FIFO に替え、読み取りを戻らなくする。
// 返す関数は、宣言ファイルを declLoaded に戻し、FIFO を読んでいるものに declLoaded を渡す。
func (d *declaredExt) stick() (unstick func()) {
	d.t.Helper()
	path := filepath.Join(d.extDir, "f", config.ManifestFileName)
	fifo := filepath.Join(d.extDir, "fifo")
	if err := os.Remove(path); err != nil {
		d.t.Fatal(err)
	}
	if err := syscall.Mkfifo(path, 0o600); err != nil {
		d.t.Fatal(err)
	}
	return func() {
		d.t.Helper()
		if err := os.Rename(path, fifo); err != nil {
			d.t.Fatal(err)
		}
		d.write(declLoaded)
		// O_RDWR なら、読み手がいなくても待たされない。
		f, err := os.OpenFile(fifo, os.O_RDWR, 0)
		if err != nil {
			d.t.Fatal(err)
		}
		if _, err := f.WriteString(declLoaded); err != nil {
			d.t.Fatal(err)
		}
		_ = f.Close()
	}
}

// 宣言ファイルの読み取りが戻らない間も、:ext restart はキーの処理を止めない。応答の止まったファイルは FIFO で代える。
// 読み取りが戻るまでは、前のプロセスが動き続け、:ext sync は断り、2 回目の :ext restart は後の client に結果を知らせる。
// 実行した client が終わっていれば、操作中の client に知らせる。
//
// req: FR-505, FR-524
func TestExtRestartStuckManifest(t *testing.T) {
	d := startDeclared(t, exthost.Config{InitTimeout: time.Minute})
	b := d.attach(ClientInfo{ID: 2})
	d.runFake()
	unstick := d.stick()
	d.keys(":ext restart fake<CR>")
	d.waitText(restartingFake)
	d.keys("ihello<Esc>")
	d.settle()
	if got := d.text(); got != "hello" {
		t.Errorf("読み取りを待つ間の入力: text = %q", got)
	}
	d.keys(":ext sync<CR>")
	d.settle()
	if msg, want := d.message(), restartingFake+"。終わってから実行してください"; msg != want {
		t.Errorf("読み取りを待つ間の :ext sync: message = %q, want %q", msg, want)
	}
	b.keys(":ext restart fake<CR>")
	d.eventually("client 2 の受け付け", func() bool { return d.clientMessageInLoop(2) == restartingFake })
	d.wantState(exthost.StateRunning, 1)
	b.term.closeInput()
	d.eventually("client 2 の終わり", func() bool { return len(d.clients()) == 1 })
	d.keys("l")
	d.settle()
	unstick()
	d.waitText(restartedFake)
	d.wantState(exthost.StateRunning, 2)
}

// 宣言ファイルの読み取りが戻らない間に終わらせても、エディタは読み取りを待たずに終わる。
// :ext restart で止める前の確かめと、異常終了の後の起動の前の確かめのどちらでも同じである。
//
// req: FR-524
func TestQuitWithStuckManifest(t *testing.T) {
	for name, begin := range map[string]func(*declaredExt){
		":ext restart": func(d *declaredExt) { d.keys(":ext restart fake<CR>"); d.waitText(restartingFake) },
		"異常終了": func(d *declaredExt) {
			if err := syscall.Kill(d.g.pids()[0], syscall.SIGKILL); err != nil {
				d.t.Fatal(err)
			}
			d.eventually("起動し直しの始まり", func() bool { return d.state("fake") == exthost.StateStarting })
		},
	} {
		t.Run(name, func(t *testing.T) {
			d := startDeclared(t, exthost.Config{InitTimeout: time.Hour, RestartDelay: time.Millisecond})
			d.runFake()
			unstick := d.stick()
			begin(d)
			d.keys(":qa!<CR>")
			select {
			case err := <-d.done:
				d.done <- err // 後始末も受け取る
			case <-time.After(30 * time.Second):
				t.Error("読み取りが戻らないと、エディタが終わらない")
			}
			// 拡張機能を止める Close も戻らないと、server のプロセスが残る。ctx で打ち切られたら誤りになる。
			ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
			defer cancel()
			if err := d.e.Close(ctx); err != nil {
				t.Errorf("Close = %v", err)
			}
			unstick()
		})
	}
}

// 入っていた宣言ファイルを読めないまま、宣言ファイルの変わる版へ更新した後に、実行ファイルだけを更新しても、起動し直さない。
//
// req: FR-524
func TestManifestChangedFromUnreadable(t *testing.T) {
	d := startDeclared(t, exthost.Config{})
	d.runFake()
	d.write(declChanged)
	if got, want := d.finish(""), declReport+stillRuns; !strings.HasSuffix(got, want) {
		t.Errorf("1 回目の内訳 = %q, want %q", got, want)
	}
	if got := d.finish(declChanged); !strings.HasSuffix(got, pendingReport+stillRuns) {
		t.Errorf("2 回目の内訳 = %q, want %q", got, pendingReport+stillRuns)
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
	if got, want := d.finish(declLoaded), declReport+stillStopped; !strings.HasSuffix(got, want) {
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
