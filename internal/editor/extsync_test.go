package editor

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/piplupflipper/vi-imitation/internal/exthost"
	"github.com/piplupflipper/vi-imitation/internal/extmgr"
	"github.com/piplupflipper/vi-imitation/internal/ui"
)

// extSyncEnv は、:ext sync のテストの git と go の子プロセスに渡す環境変数を返す。
// ネットワークに出ず、利用者の Go のキャッシュと git の設定を使わない（internal/extmgr の package の doc の「テストの環境」と同じ）。
func extSyncEnv(t *testing.T) []string {
	t.Helper()
	root := t.TempDir()
	return []string{
		"GOCACHE=" + filepath.Join(root, "gocache"),
		"GOMODCACHE=" + filepath.Join(root, "gomodcache"),
		"GOPATH=" + filepath.Join(root, "gopath"),
		"GOFLAGS=-modcacherw",
		"GOENV=off",
		"GOPROXY=off",
		"GOTOOLCHAIN=local",
		"GOWORK=off",
		"CGO_ENABLED=0",
		"GIT_CONFIG_GLOBAL=" + os.DevNull,
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_AUTHOR_NAME=test",
		"GIT_AUTHOR_EMAIL=test@example.com",
		"GIT_COMMITTER_NAME=test",
		"GIT_COMMITTER_EMAIL=test@example.com",
	}
}

const extSyncCommand = "vi-imitation-ext-hello"

// extSyncManifest は、extSyncRepo の拡張機能の、版 v の宣言ファイルの中身を返す。
// v3 で宣言ファイルを変える（コマンドを足す）。v4 と v5 の宣言ファイルは v3 と同じで、実行ファイルだけが変わる。
func extSyncManifest(v string) string {
	cmds := `[{"id": "hello.run"}]`
	if v >= "v3" {
		cmds = `[{"id": "hello.run"}, {"id": "hello.more"}]`
	}
	return `{"id": "hello", "command": "./` + extSyncCommand + `",
  "activation": [{"on": "command", "id": "hello.run"}], "contributes": {"commands": ` + cmds + `}}
`
}

// extSyncRepo は、実行すると版の名前を出す拡張機能（ID は hello）の v1 から v5 のタグを持つ git のリポジトリを作り、パスを返す。
func extSyncRepo(t *testing.T, env []string) string {
	t.Helper()
	dir := t.TempDir()
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...) //nolint:gosec // G204: テストの取得元を作る git の引数はテストが組み立てたもの
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), env...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	git("init", "--quiet", "--initial-branch=main")
	for _, v := range []string{"v1", "v2", "v3", "v4", "v5"} {
		files := map[string]string{
			"go.mod":                "module example.com/hello\n\ngo 1.21\n",
			"main.go":               fmt.Sprintf("package main\n\nimport \"fmt\"\n\nfunc main() { fmt.Print(%q) }\n", v),
			extmgr.ManifestFileName: extSyncManifest(v),
		}
		for name, body := range files {
			if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		git("add", "-A")
		git("commit", "--quiet", "-m", v)
		git("tag", v)
	}
	return dir
}

// waitMessage は、メッセージの行が substr を含むまで待つ。ビルドがあるので、harness.eventually より長く待つ。
func (h *harness) waitMessage(substr string) {
	h.t.Helper()
	deadline := time.Now().Add(2 * time.Minute)
	for !strings.Contains(h.message(), substr) {
		if time.Now().After(deadline) {
			h.t.Fatalf("メッセージ %q を待ちきれない（message=%q）", substr, h.message())
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// :ext sync は、設定ファイルの extensions.install の拡張機能を取得してビルドし、拡張機能のディレクトリに入れ、
// ロックファイルに記録する。版を変えれば入れ替え、本体が使っている拡張機能を止めて次の契機で起動し直す。
// 設定から外せば削除し、本体が使っている拡張機能を止める。設定の書き損じでは削除しない。
//
// req: FR-102, FR-103, FR-121, FR-122
func TestExtSync(t *testing.T) {
	env := extSyncEnv(t)
	repo := extSyncRepo(t, env)
	confDir := t.TempDir()
	confPath := filepath.Join(confDir, "config.jsonc")
	lockPath := filepath.Join(confDir, extmgr.LockFileName)
	extDir := filepath.Join(t.TempDir(), "extensions")
	writeConfig := func(install string) {
		t.Helper()
		if err := os.WriteFile(confPath, []byte(`{"extensions": {"install": [`+install+`]}}`), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	entry := func(version string) string {
		return fmt.Sprintf(`{"name": "hello", "repo": %q, "version": %q}`, repo, version)
	}
	runs := func(want string) {
		t.Helper()
		out, err := exec.Command(filepath.Join(extDir, "hello", extSyncCommand)).Output() //nolint:gosec // G204: テストで入れた実行ファイル
		if err != nil || string(out) != want {
			t.Errorf("入れた実行ファイルの出力 = %q, %v; want %q", out, err, want)
		}
	}
	lockHas := func(want bool) {
		t.Helper()
		l, err := extmgr.ReadLock(lockPath)
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := l.Extensions["hello"]; ok != want {
			t.Errorf("ロックファイルの hello の記録 = %v, want %v（%+v）", ok, want, l.Extensions)
		}
	}

	// 本体が使っている拡張機能 hello は、入れるディレクトリの v1 の宣言ファイルを読んだものとして作る（実行ファイルはテストの偽の拡張機能）。
	spec := fakeSpecs(t)[0]
	declare(t, &spec, t.TempDir(), extSyncManifest("v1"))
	spec.Manifest.ID = "hello"
	spec.Dir = filepath.Join(extDir, "hello")
	h := start(t, Config{
		Extensions: []exthost.Spec{spec},
		ExtManager: ExtManagerConfig{ConfigPath: confPath, ExtensionDirs: []string{extDir}, Env: env},
	})

	writeConfig(entry("v1"))
	h.keys(":ext sync<CR>")
	h.waitMessage("拡張機能: 追加 1、更新 0、削除 0、変更なし 0、失敗 0。本体を起動し直すと反映します")
	runs("v1")
	lockHas(true)

	h.keys(":fake.upper<CR>")
	h.eventually("hello の起動", func() bool { return h.state("hello") == exthost.StateRunning })
	writeConfig(entry("v2"))
	h.keys(":ext sync<CR>")
	h.waitMessage("拡張機能: 追加 0、更新 1")
	runs("v2")
	h.eventually("入れ替えた hello を止めて未起動へ戻す", func() bool { return h.state("hello") == exthost.StateNotStarted })
	if msg := h.message(); strings.Contains(msg, "起動し直す") {
		t.Errorf("宣言ファイルが同じなのに起動し直しを求めた: %q", msg)
	}

	// 宣言ファイルが変わったら、前の版を止めずに動かし続け、起動し直しを求める。
	h.keys(":fake.upper<CR>")
	h.eventually("hello の起動", func() bool { return h.state("hello") == exthost.StateRunning })
	writeConfig(entry("v3"))
	h.keys(":ext sync<CR>")
	h.waitMessage("拡張機能: 追加 0、更新 1、削除 0、変更なし 0、失敗 0。本体を起動し直すと反映します")
	runs("v3")
	if st := h.state("hello"); st != exthost.StateRunning {
		t.Errorf("宣言ファイルが変わった hello の状態 = %v, want 稼働中のまま", st)
	}

	// 本体を起動し直さずに実行ファイルだけの更新を続けても、前の版を動かし続け、起動し直しを求める（#959）。:ext update でも同じである。
	for _, u := range []struct{ command, version, binary string }{{":ext sync", "v4", "v4"}, {":ext update", "main", "v5"}} {
		h.e.do(func() { h.e.closeFloat(true); h.setMessageInLoop(ui.Message{}) })
		writeConfig(entry(u.version))
		h.keys(u.command + "<CR>")
		h.waitMessage("拡張機能: 追加 0、更新 1、削除 0、変更なし 0、失敗 0")
		runs(u.binary)
		if msg := h.message(); !strings.Contains(msg, "本体を起動し直すと反映します") {
			t.Errorf("%s の後のメッセージ = %q; want 起動し直しを求める", u.command, msg)
		}
		if st := h.state("hello"); st != exthost.StateRunning {
			t.Errorf("%s の後の hello の状態 = %v, want 稼働中のまま", u.command, st)
		}
	}

	// 書き損じ（version が空）では、設定から外れても削除しない。
	writeConfig(fmt.Sprintf(`{"name": "hello", "repo": %q, "version": ""}`, repo))
	h.keys(":ext sync<CR>")
	h.waitMessage("拡張機能: 追加 0、更新 0、削除 0、変更なし 0、失敗 0")
	runs("v5")
	lockHas(true)
	h.e.do(func() {
		if f := h.floatInLoop(); f == nil || !strings.Contains(popupText(h.e), "削除しなかった") || !f.center {
			t.Errorf("ポップアップ = %q; want 削除しなかったことを画面の中央に知らせる", popupText(h.e))
		}
	})

	h.keys(":fake.upper<CR>")
	h.eventually("hello の起動", func() bool { return h.state("hello") == exthost.StateRunning })
	writeConfig("")
	h.keys(":ext sync<CR>")
	h.waitMessage("拡張機能: 追加 0、更新 0、削除 1")
	if _, err := os.Stat(filepath.Join(extDir, "hello")); !os.IsNotExist(err) {
		t.Errorf("削除した拡張機能のディレクトリが残っている: %v", err)
	}
	lockHas(false)
	h.eventually("削除した hello を止める", func() bool { return h.state("hello") == exthost.StateDisabled })
	if msg := h.message(); !strings.Contains(msg, "削除 1") {
		t.Errorf("止めたことで結果のメッセージを上書きした: %q", msg)
	}

	h.keys(":ext foo<CR>")
	h.settle()
	if msg := h.message(); !strings.Contains(msg, "E475") {
		t.Errorf(":ext foo のメッセージ = %q", msg)
	}
}

// 本体を起動し直さずに :ext sync を続けても、宣言ファイルか ID が変わったか、削除した拡張機能を、本体が読んだ古い宣言で起動し直さない。
// その後の更新のたびに、本体の起動し直しが要ることを知らせる。
//
// req: FR-121
func TestExtSyncOutdatedTwice(t *testing.T) {
	const (
		extDir       = "/ext"
		changed      = "f: 宣言ファイルが変わったので、本体を起動し直すと反映する（それまでは前の版が動く）"
		changedStop  = "f: 宣言ファイルが変わったので、本体を起動し直すと反映する（それまでは使えない）"
		stillPending = "f: 更新した。本体が起動した後に宣言ファイルが変わっているので、本体を起動し直すと反映する（それまでは前の版が動く）"
		stillRetired = "f: 更新した。前の :ext sync の結果をまだ反映していないので、本体を起動し直すと反映する（それまでは使えない）"
		restartHint  = "。本体を起動し直すと反映します"
	)
	// step は、1 回の :ext sync の結果である。before と after は、f の宣言ファイルの中身である。本体が読んだ中身は "1" である。
	type step struct {
		outcomes      []extmgr.Outcome
		before, after string
		report        string // 内訳の最後の文。空なら、f の起動し直しを求めない
	}
	f := func(a extmgr.Action, prev, id string) extmgr.Outcome {
		return extmgr.Outcome{Name: "f", Action: a, PreviousID: prev, ID: id, Commit: "c"}
	}
	updated := f(extmgr.ActionUpdated, "fake", "fake")
	one := func(o extmgr.Outcome) []extmgr.Outcome { return []extmgr.Outcome{o} }
	declChanged := step{one(updated), "1", "2", changed}
	for _, tt := range []struct {
		name  string
		steps []step
		want  exthost.State // すべての :ext sync の後の fake の状態
	}{
		{"実行ファイルだけの更新", []step{declChanged, {one(updated), "2", "2", stillPending}}, exthost.StateRunning},
		{"実行ファイルだけの更新を 2 回", []step{declChanged, {one(updated), "2", "2", stillPending}, {one(updated), "2", "2", stillPending}}, exthost.StateRunning},
		{"宣言ファイルをもう一度変える更新", []step{declChanged, {one(updated), "2", "3", changed}}, exthost.StateRunning},
		{"宣言ファイルが元に戻る更新", []step{declChanged, {one(updated), "2", "1", ""}, {one(updated), "1", "1", ""}}, exthost.StateNotStarted},
		{"別の拡張機能だけの更新", []step{declChanged, {
			[]extmgr.Outcome{f(extmgr.ActionUnchanged, "fake", "fake"), {Name: "g", Action: extmgr.ActionUpdated, PreviousID: "ftx", ID: "ftx", Commit: "c"}},
			"2", "2", "",
		}}, exthost.StateRunning},
		{"ID の変更の後の更新", []step{
			{one(f(extmgr.ActionUpdated, "fake", "other")), "1", "2", changedStop},
			{one(f(extmgr.ActionUpdated, "other", "other")), "2", "2", stillRetired},
			{one(f(extmgr.ActionUpdated, "other", "other")), "2", "3", changedStop},
		}, exthost.StateDisabled},
		{"ID が元に戻る更新", []step{
			{one(f(extmgr.ActionUpdated, "fake", "other")), "1", "2", changedStop},
			{one(f(extmgr.ActionUpdated, "other", "fake")), "2", "1", changedStop},
			{one(updated), "1", "3", changedStop},
		}, exthost.StateDisabled},
		{"削除して入れ直した後の更新", []step{
			{one(f(extmgr.ActionRemoved, "fake", "fake")), "1", "", ""},
			{one(f(extmgr.ActionInstalled, "", "fake")), "", "1", "f: 入れた。本体を起動し直すと使える"},
			{one(updated), "1", "1", stillRetired},
		}, exthost.StateDisabled},
		{"新しく追加した拡張機能の更新", []step{
			{one(extmgr.Outcome{Name: "n", Action: extmgr.ActionInstalled, ID: "new", Commit: "c"}), "1", "1", "n: 入れた。本体を起動し直すと使える"},
			{one(extmgr.Outcome{Name: "n", Action: extmgr.ActionUpdated, PreviousID: "new", ID: "new", Commit: "c"}), "1", "1", ""},
		}, exthost.StateRunning},
		{"宣言ファイルの変わらない更新だけ", []step{{one(updated), "1", "1", ""}}, exthost.StateNotStarted},
	} {
		t.Run(tt.name, func(t *testing.T) {
			specs := fakeSpecs(t)
			g := gate(t, &specs[0])
			specs[0].Dir, specs[1].Dir = extDir+"/f", extDir+"/g"
			h := start(t, Config{Extensions: specs})
			h.runFake()
			for i, s := range tt.steps {
				res := extSyncResult{extDir: extDir, outcomes: s.outcomes, before: map[string][]byte{}, after: map[string][]byte{}}
				if s.before != "" {
					res.before["f"] = []byte(s.before)
				}
				if s.after != "" {
					res.after["f"] = []byte(s.after)
					if s.after != "1" {
						res.changed = map[string]error{"fake": exthost.ErrManifestChanged}
					}
				}
				h.e.do(func() {
					h.e.extSyncFinished(res)
					text := strings.ReplaceAll(popupText(h.e), "\n", "") // 幅で折り返すので、改行を除いて比べる
					if s.report == "" && strings.Contains(text, "f: ") || !strings.HasSuffix(text, s.report) {
						t.Errorf("%d 回目の内訳 = %q, want %q", i+1, text, s.report)
					}
					if msg := h.messageInLoop().Text; strings.Contains(msg, restartHint) != (s.report != "") {
						t.Errorf("%d 回目のメッセージ = %q", i+1, msg)
					}
					h.e.closeFloat(true)
				})
			}
			h.eventually("fake の状態", func() bool { return h.state("fake") == tt.want })
			h.settle()
			if st := h.state("fake"); st != tt.want {
				t.Errorf("状態 = %v, want %v", st, tt.want)
			}
			if tt.want == exthost.StateRunning {
				h.runFake() // 前のプロセスが応答する
			}
			g.wantProcesses(1)
		})
	}
}

// 本体の起動し直しを求める内訳に、起動し直すまでの状態を添えるのは、確かなときだけにする。
// 「それまでは前の版が動く」は、そのプロセスが稼働中のとき、「それまでは使えない」は、プロセスが無いか止めている途中のときと、
// 本体が使っていないときに添え、起動中には添えない。
//
// req: FR-121, FR-524
func TestExtSyncUntilRestart(t *testing.T) {
	const (
		only  = "f: 宣言ファイルが変わったので、本体を起動し直すと反映する"
		runs  = only + "（それまでは前の版が動く）"
		stops = only + "（それまでは使えない）"
	)
	out := func(a extmgr.Action, prev, id string) extmgr.Outcome {
		return extmgr.Outcome{Name: "f", Action: a, PreviousID: prev, ID: id, Commit: "c"}
	}
	updated := out(extmgr.ActionUpdated, "fake", "fake")
	notRestored := extmgr.Outcome{Name: "f", Action: extmgr.ActionFailed, PreviousID: "fake", Err: errors.New("boom")}
	// sync は、結果が o の :ext sync の終わりを処理し、内訳を 1 行にして返す。
	// changed は、f の宣言ファイルの中身が、この :ext sync の前とも、本体が読んだ宣言とも違うかである。
	sync := func(h *harness, o extmgr.Outcome, changed bool) (text string) {
		res := extSyncResult{extDir: "/ext", outcomes: []extmgr.Outcome{o}, before: map[string][]byte{"f": []byte("1")}, after: map[string][]byte{"f": []byte("1")}}
		if changed {
			res.after["f"] = []byte("2")
			res.changed = map[string]error{"fake": exthost.ErrManifestChanged}
		}
		h.e.do(func() {
			h.e.extSyncFinished(res)
			text = strings.ReplaceAll(popupText(h.e), "\n", "")
			h.e.closeFloat(true)
		})
		return text
	}
	// 次の関数は、fake をそれぞれの状態にする。
	running := func(h *harness, _ *gatedExt) { h.runFake() }
	launch := func(h *harness) {
		h.t.Helper()
		if err := h.e.host.Start("fake"); err != nil {
			h.t.Fatal(err)
		}
	}
	starting := func(h *harness, g *gatedExt) { g.hold(holdStart); launch(h) }
	disabled := func(h *harness, g *gatedExt) { g.hold(failStart); launch(h) }
	waiting := func(h *harness, g *gatedExt) {
		h.runFake()
		if err := syscall.Kill(g.pids()[0], syscall.SIGKILL); err != nil {
			h.t.Fatal(err)
		}
	}
	stopping := func(h *harness, g *gatedExt) {
		h.runFake()
		g.hold(holdStop)
		sync(h, updated, false) // 宣言ファイルの変わらない更新で Reload する
	}
	once := exthost.Config{MaxFailures: 1}
	later := exthost.Config{RestartDelay: time.Hour, MaxRestartDelay: time.Hour}
	for _, tt := range []struct {
		name    string
		host    exthost.Config
		prepare func(*harness, *gatedExt) // nil なら未起動のままにする
		state   exthost.State             // prepare の後の fake の状態
		dir     string                    // 本体が使っている fake の宣言ファイルのディレクトリ
		outcome extmgr.Outcome
		changed bool
		want    string // 内訳の最後の文。空なら内訳を出さない
	}{
		{"稼働中", exthost.Config{}, running, exthost.StateRunning, "/ext/f", updated, true, runs},
		{"起動中", slowStop, starting, exthost.StateStarting, "/ext/f", updated, true, only},
		{"再起動待ち", later, waiting, exthost.StateRestartWait, "/ext/f", updated, true, stops},
		{"Reload で停止中", slowStop, stopping, exthost.StateStopping, "/ext/f", updated, true, stops},
		{"未起動", exthost.Config{}, nil, exthost.StateNotStarted, "/ext/f", updated, true, stops},
		{"失敗が続いて無効", once, disabled, exthost.StateDisabled, "/ext/f", updated, true, stops},
		{"ID の変更", exthost.Config{}, running, exthost.StateRunning, "/ext/f", out(extmgr.ActionUpdated, "fake", "other"), true, stops},
		{"別の server が ID を変えた後", exthost.Config{}, running, exthost.StateRunning, "/ext/f", out(extmgr.ActionUpdated, "other", "other"), true, runs},
		{"別の server が変えた ID が元に戻る", exthost.Config{}, running, exthost.StateRunning, "/ext/f", out(extmgr.ActionUpdated, "other", "fake"), true, runs},
		{"入っていた宣言ファイルを読めない", exthost.Config{}, running, exthost.StateRunning, "/ext/f", out(extmgr.ActionUpdated, "", "fake"), true, runs},
		{"本体が使っていない。同じ ID の同梱のほうが稼働中", exthost.Config{}, running, exthost.StateRunning, "/bundled/f", updated, true, stops},
		{"新しく追加した後の、宣言ファイルの変わる更新", exthost.Config{}, nil, exthost.StateNotStarted, "/ext/g", out(extmgr.ActionUpdated, "new", "new"), true, stops},
		{"新しく追加した後の、実行ファイルだけの更新", exthost.Config{}, nil, exthost.StateNotStarted, "/ext/g", out(extmgr.ActionUpdated, "new", "new"), false, ""},
		{"削除", exthost.Config{}, running, exthost.StateRunning, "/ext/f", out(extmgr.ActionRemoved, "fake", "fake"), false, ""},
		{"前の版を戻せない失敗", exthost.Config{}, running, exthost.StateRunning, "/ext/f", notRestored, false, "f: 失敗: boom"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			specs := fakeSpecs(t)
			g := gate(t, &specs[0])
			specs[0].Dir = tt.dir
			h := start(t, Config{Extensions: specs, Host: tt.host})
			t.Cleanup(func() { g.release(holdStop); g.release(holdStart) }) // エディタの終了より先に動く
			if tt.prepare != nil {
				tt.prepare(h, g)
			}
			h.eventually("fake の状態", func() bool { return h.state("fake") == tt.state })
			got := sync(h, tt.outcome, tt.changed)
			if !strings.HasSuffix(got, tt.want) || tt.want == "" && got != "" {
				t.Errorf("内訳 = %q, want 最後の文が %q", got, tt.want)
			}
		})
	}
}

// 拡張機能が :ext と同じ ID のコマンドを宣言していれば、本体の :ext を優先し、誤りを返す（New が起動時に知らせる）。
func TestExtCommandShadowed(t *testing.T) {
	cmds := map[string]string{"ext": "fake"}
	if err := addExtManagerCommand(cmds); err == nil || cmds["ext"] != extManagerExtension {
		t.Errorf("err = %v, 表 = %v", err, cmds)
	}
}
