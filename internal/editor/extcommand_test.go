package editor

import (
	"encoding/json"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/internal/editcmd"
	"github.com/piplupflipper/vi-imitation/internal/exthost"
	"github.com/piplupflipper/vi-imitation/internal/input"
)

// 拡張機能のコマンドは、コマンドラインから ID で呼べ、ID の後の文字列を command/execute の args の text で渡す。
// 返った編集は、ふだんのコマンドと同じく適用し、u で戻せる。知らない ID は E492 にする。
//
// req: FR-11
func TestExtCommandLine(t *testing.T) {
	dir := writeFiles(t, map[string]string{"a.txt": "abc\ndef\n"})
	h := start(t, Config{WorkDir: dir, Extensions: fakeSpecs(t)}, "a.txt")
	h.keys(":fake.echo こんにちは | \"世界\"<CR>")
	h.eventually("args の表示", func() bool { return h.e.message.Text == `args={"text":"こんにちは | \"世界\""}` })
	h.keys(":fake.echo<CR>")
	// 引数が無ければ args に text を入れない（表示は空か null）。
	h.eventually("args の無い表示", func() bool { return h.e.message.Text == "args=" || h.e.message.Text == "args=null" })
	h.keys(":fake.upper<CR>")
	h.settle()
	if got := h.text(); got != "ABC\ndef" {
		t.Errorf(":fake.upper: text = %q", got)
	}
	h.keys("u")
	h.settle()
	if got := h.text(); got != "abc\ndef" {
		t.Errorf("u: text = %q", got)
	}
	h.keys(":fake.nothing x<CR>")
	h.settle()
	if msg := h.message(); !strings.HasPrefix(msg, "E492") {
		t.Errorf("知らない ID: message = %q", msg)
	}

	// :w の後には置けない（E319）。置けば :w が拡張機能の編集の後の内容を書き出すためである。
	// Vim の :w|<誤りのコマンド> と同じく、誤りの前の :w は行う。拡張機能のコマンドは呼ばないので、書き出すのは元の内容である。
	h.keys(":w|fake.upper<CR>")
	h.settle()
	if got := h.text(); got != "abc\ndef" {
		t.Errorf(":w|fake.upper: text = %q", got)
	}
	if disk, err := os.ReadFile(filepath.Join(dir, "a.txt")); err != nil || string(disk) != "abc\ndef\n" {
		t.Errorf(":w|fake.upper: disk = %q, %v", disk, err)
	}
	// :s のようにバッファの中で済むコマンドの後には置け、両方の編集が u 1 回で戻る（Vim 9.1 の :s/a/X/|Dup y と同じ）。
	h.keys(":s/b/X/|fake.upper<CR>")
	h.settle()
	if got := h.text(); got != "AXC\ndef" {
		t.Errorf(":s|fake.upper: text = %q", got)
	}
	h.keys("u")
	h.settle()
	if got := h.text(); got != "abc\ndef" {
		t.Errorf(":s|fake.upper の後の u: text = %q", got)
	}

	// 拡張機能が無効なら、exthost の内部の文言ではなく、日本語の 1 行で知らせる。
	if err := h.e.host.Disable("fake"); err != nil {
		t.Fatal(err)
	}
	// 状態は exthost の側で先に変わり、その知らせ（StateChange）は後からイベントループへ届く。
	// 知らせの処理はメッセージを書き換えるので、host.State ではなく、イベントループが知らせを処理し終えたことを待ってからキーを送る（#212）。
	h.eventually("無効の知らせ", func() bool {
		return h.e.message.Text == "拡張機能 fake は失敗が続いたので無効にしました"
	})
	h.keys(":fake.echo x<CR>")
	h.settle()
	if want := "拡張機能 fake の fake.echo は使えません: 拡張機能が動いていません（無効か、異常終了の後の再起動の待ち）"; h.message() != want {
		t.Errorf("無効: message = %q, want %q", h.message(), want)
	}
}

// 2 つの拡張機能が同じ ID のコマンドを宣言していたら、先の拡張機能のものを呼び、設定の誤りとして返す。
func TestBuildExCommandsDuplicate(t *testing.T) {
	spec := func(id string, cmds ...string) exthost.Spec {
		var cs []ext.Contribution
		for _, c := range cmds {
			cs = append(cs, ext.Contribution{ID: c})
		}
		return exthost.Spec{Manifest: ext.Manifest{ID: id, Contributes: ext.Contributes{Commands: cs}}}
	}
	cmds, errs := buildExCommands([]exthost.Spec{spec("a", "x.run", "a.only"), spec("b", "x.run", "b.only")})
	want := map[string]string{"x.run": "a", "a.only": "a", "b.only": "b"}
	if !maps.Equal(cmds, want) {
		t.Errorf("cmds = %v, want %v", cmds, want)
	}
	if len(errs) != 1 || !strings.Contains(errs[0].Error(), "拡張機能 b のコマンド x.run は拡張機能 a のものと重なる") {
		t.Errorf("errs = %v", errs)
	}
}

// buildACP は、ACP の拡張機能と、そのテスト用のエージェント（cmd/vi-imitation-ext-acp/testdata/fakeagent）を
// 一時ディレクトリへビルドし、拡張機能の定義を返す。設定の agent.command にテスト用のエージェントを書く。
// question が空でなければ、設定の ask.prompt（acp.ask の定型文）に書く。
func buildACP(t *testing.T, question string) exthost.Spec {
	t.Helper()
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go が無い")
	}
	src := filepath.Join("..", "..", "cmd", "vi-imitation-ext-acp")
	dir := t.TempDir()
	agent := filepath.Join(dir, "fakeagent")
	for _, b := range []struct{ out, pkg string }{
		{filepath.Join(dir, "vi-imitation-ext-acp"), "./" + src},
		{agent, "./" + filepath.Join(src, "testdata", "fakeagent")},
	} {
		out, err := exec.Command("go", "build", "-o", b.out, b.pkg).CombinedOutput() //nolint:gosec // テストのために一時ディレクトリへビルドする
		if err != nil {
			t.Fatalf("build %s: %v\n%s", b.pkg, err, out)
		}
	}
	raw, err := os.ReadFile(filepath.Join(src, "manifest.json"))
	if err != nil {
		t.Fatal(err)
	}
	var m ext.Manifest
	if err = json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	conf := map[string]any{"agent": map[string]any{"command": agent}}
	if question != "" {
		conf["ask"] = map[string]any{"prompt": question}
	}
	settings, err := json.Marshal(conf)
	if err != nil {
		t.Fatal(err)
	}
	return exthost.Spec{Manifest: m, Dir: dir, Settings: settings}
}

// :acp.prompt の後の本文は、ACP の拡張機能を通ってテスト用のエージェントへプロンプトとして届き、
// エージェントの応答が返答のペイン（端末多重化ソフトの外なので、中央のポップアップ）に書き足される。
// 引数を取らない :acp.cancel に引数を付けると失敗を知らせる。
//
// req: FR-34, FR-111
func TestACPPromptFromCommandLine(t *testing.T) {
	spec := buildACP(t, "")
	dir := writeFiles(t, map[string]string{"a.txt": "abc\n"})
	h := start(t, Config{WorkDir: dir, Extensions: []exthost.Spec{spec}}, "a.txt")
	h.keys(`:acp.prompt {"op":"hello"}<CR>`)
	h.eventually("エージェントの応答", func() bool { return strings.Contains(consoleOutput(h.e), "[end_turn]") })
	ci, _ := h.console()
	for _, want := range []string{`> {"op":"hello"}`, "Hello, world.", "Bye."} {
		if !strings.Contains(ci.output, want) {
			t.Errorf("ペインに %q が無い:\n%s", want, ci.output)
		}
	}
	h.keys("<Esc><Esc>")
	h.eventually("ポップアップが閉じること", func() bool { return h.e.float == nil })
	h.keys(":acp.cancel now<CR>")
	h.eventually("引数の誤りの知らせ", func() bool { return h.e.message.Text == "acp.cancel: 引数を取らない" })
}

// ビジュアルモードの <Leader>k は、設定の定型文を入れた入力の行を出し、<CR> で、保存していない変更を含む選んだ範囲を
// エージェントに送る。<Esc> で取り消すと何も送らない。ノーマルモードの <Leader>k には割り当てない。
//
// req: FR-497, FR-498
func TestACPAskFromVisual(t *testing.T) {
	const question = `{"op":"echo"} 何をしている？`
	spec := buildACP(t, question)
	dir := writeFiles(t, map[string]string{"a.txt": "one\ntwo\nthree\n"})
	h := start(t, Config{WorkDir: dir, Extensions: []exthost.Spec{spec}}, "a.txt")
	asked := func() string {
		if q := h.e.activeChoice(); q != nil && q.input != nil {
			return q.input.Params.Title + q.text
		}
		return ""
	}
	h.e.do(func() {
		if _, ok := h.e.keymap.Lookup(input.MapNormal, editcmd.MustParseKeys("<Space>k")); ok {
			t.Error("ノーマルモードに <Space>k の割り当てがある")
		}
	})
	h.keys("ggcwONE<Esc>Vj<Space>k")
	h.eventually("質問の入力の行", func() bool { return asked() == "質問: "+question })
	h.keys("<Esc>")
	h.eventually("取り消し", func() bool { return asked() == "" })
	h.keys("<Esc>ggVj<Space>k")
	h.eventually("2 回目の入力の行", func() bool { return asked() == "質問: "+question })
	h.keys("<CR>")
	h.eventually("返答", func() bool { return strings.Contains(consoleOutput(h.e), "[end_turn]") })
	ci, _ := h.console()
	if !strings.HasPrefix(ci.output, "> "+question+"\n  a.txt:1-2\necho 1=") || !strings.Contains(ci.output, `ONE\ntwo\n`) {
		t.Errorf("ペインの中身 = %q", ci.output)
	}
	if strings.Contains(ci.output, "three") {
		t.Errorf("選んでいない行を送った: %q", ci.output)
	}
}
