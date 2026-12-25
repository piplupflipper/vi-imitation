package editor

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/internal/command"
	"github.com/piplupflipper/vi-imitation/internal/exthost"
	"github.com/piplupflipper/vi-imitation/internal/ui"
)

// 止まっている拡張機能の保存の前の整形を省いた知らせ（FR-506）のテストである。
//
// 整形を引き受ける拡張機能は、fakeProvider の lspx を fmta と fmtb の名前で使う（整形の動きは registerFakeProvider の BufferWillSave）。

// saveFormatterSpecs は、ファイルの種類 provft の保存の前の整形を引き受ける拡張機能 fmta と fmtb の定義と、fmta の gatedExt を返す。
func saveFormatterSpecs(t *testing.T) ([]exthost.Spec, *gatedExt) {
	t.Helper()
	specs := []exthost.Spec{providerSpecs(t)[0], providerSpecs(t)[0]}
	for i, id := range []string{"fmta", "fmtb"} {
		m := &specs[i].Manifest
		m.ID, m.SaveHook, m.Provides = id, true, []ext.Operation{ext.OpFormat}
	}
	return specs, gate(t, &specs[0])
}

// startSaveFormatters は、specs の拡張機能で files のうち open を開いたエディタを動かし、待つ拡張機能 wait が稼働中になるまで待つ。
func startSaveFormatters(t *testing.T, cfg Config, g *gatedExt, files map[string]string, wait []string, open ...string) *harness {
	t.Helper()
	cfg.WorkDir = writeFiles(t, files)
	cfg.FileTypes = map[string]string{".provft": "provft", ".otherft": "otherft"}
	h := start(t, cfg, open...)
	t.Cleanup(func() { g.release(holdStop); g.release(holdStart) })
	for _, id := range wait {
		h.waitState(id, exthost.StateRunning)
	}
	return h
}

// waitState は、拡張機能 id が状態 want になるまで待つ。
// 再起動待ちなら、異常終了の知らせが出るまで待つ。先に :w を打つと、後から届いた異常終了の知らせが、:w の知らせを上書きしうるためである。
func (h *harness) waitState(id string, want exthost.State) {
	h.t.Helper()
	h.eventually(id+" が "+want.String(), func() bool { return h.state(id) == want })
	if want == exthost.StateRestartWait {
		h.waitShownPrefix("拡張機能 " + id + " が異常終了しました: ")
	}
}

// crash は、最後に起動した g のプロセスを止める。
func (g *gatedExt) crash() {
	g.t.Helper()
	pids := g.pids()
	if err := syscall.Kill(pids[len(pids)-1], syscall.SIGKILL); err != nil {
		g.t.Fatal(err)
	}
}

// never は、テストの間に再起動させない再起動の待ち時間である。
var never = exthost.Config{RestartDelay: time.Hour, MaxRestartDelay: time.Hour, ShutdownTimeout: 30 * time.Second, InitTimeout: 30 * time.Second}

// skippedText は、fmta の整形を省いて path を書き出した知らせの文である。
func skippedText(path string) string {
	return `拡張機能 fmta が稼働していないので整形を省き、"` + path + `" を書き込みました`
}

// 保存の前の整形を引き受ける拡張機能が止まっている間の :w は、待たずに整形をせずに書き出し、省いたことを、書き込んだ知らせと同じ 1 行の警告で知らせる。
// 止まっている状態（再起動待ち、無効、停止中、起動し直しの起動中）のどれでも同じである。稼働中に戻った後の :w は、整形して、省いた知らせを出さない。
//
// req: FR-506
func TestSaveSkippedStates(t *testing.T) {
	disabled := never
	disabled.MaxFailures = 1
	restart := func(h *harness, g *gatedExt) {
		g.hold(holdStop)
		g.hold(holdStart)
		h.keys(":ext restart fmta<CR>")
		h.waitState("fmta", exthost.StateStopping)
	}
	for _, tt := range []struct {
		name string
		host exthost.Config
		stop func(h *harness, g *gatedExt)
		want exthost.State
	}{
		{"再起動待ち", never, func(_ *harness, g *gatedExt) { g.crash() }, exthost.StateRestartWait},
		{
			"無効", disabled,
			func(h *harness, g *gatedExt) {
				g.crash()
				h.waitShownPrefix("拡張機能 fmta は失敗が続いたので無効にしました")
			}, exthost.StateDisabled,
		},
		{"停止中", never, restart, exthost.StateStopping},
		{"起動し直しの起動中", never, func(h *harness, g *gatedExt) { restart(h, g); g.release(holdStop) }, exthost.StateStarting},
		{
			"自動の再起動の起動中",
			exthost.Config{RestartDelay: time.Millisecond, InitTimeout: 30 * time.Second},
			func(h *harness, g *gatedExt) {
				g.hold(holdStart)
				g.crash()
				h.waitShownPrefix("拡張機能 fmta が異常終了しました: ")
			}, exthost.StateStarting,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			specs, g := saveFormatterSpecs(t)
			h := startSaveFormatters(t, Config{Extensions: specs[:1], Host: tt.host}, g, map[string]string{"a.provft": "fmt\n"}, []string{"fmta"}, "a.provft")
			path := filepath.Join(h.e.cfg.WorkDir, "a.provft")
			tt.stop(h, g)
			h.waitState("fmta", tt.want)
			h.settle()
			h.keys("Ax<Esc>:w<CR>")
			h.settle()
			var m ui.Message
			h.e.do(func() { m = h.e.message })
			if want := (ui.Message{Text: skippedText(path), Level: ui.MessageWarning}); m != want {
				t.Errorf("message = %+v, want %+v", m, want)
			}
			if b, err := os.ReadFile(path); err != nil || string(b) != "fmtx\n" {
				t.Errorf("ファイル = %q, %v", b, err)
			}
			if st := h.state("fmta"); st != tt.want {
				t.Errorf(":w の後の状態 = %v, want %v", st, tt.want)
			}

			g.release(holdStop)
			g.release(holdStart)
			if tt.want == exthost.StateRestartWait || tt.want == exthost.StateDisabled {
				h.keys(":ext restart fmta<CR>")
				h.settle()
			}
			h.waitState("fmta", exthost.StateRunning)
			// 起動し直しが済んだ知らせ（takeRestart が記録を消す変化で出る）の後に :w を打つ。
			h.eventually("済んだ知らせ", func() bool { return len(h.e.extRestarts) == 0 })
			h.keys(":w<CR>")
			h.settle()
			if got, want := h.message(), writtenText(path, ""); got != want {
				t.Errorf("稼働中に戻った後の :w: message = %q, want %q", got, want)
			}
			if b, err := os.ReadFile(path); err != nil || string(b) != "FMTx\n" {
				t.Errorf("稼働中に戻った後のファイル = %q, %v", b, err)
			}
		})
	}
}

// 起動し直しの間の :w で整形を省いた知らせが出ている間に起動し直しが済んだら、省いたことを、済んだ知らせにまとめる。
// 省いた知らせが次のキーで消えた後なら、済んだ知らせだけを出す。
//
// req: FR-506
func TestSaveSkippedRestarted(t *testing.T) {
	specs, g := saveFormatterSpecs(t)
	h := startSaveFormatters(t, Config{Extensions: specs[:1], Host: never}, g, map[string]string{"a.provft": "abc\n"}, []string{"fmta"}, "a.provft")
	for _, tt := range []struct{ keys, want string }{
		{":w<CR>", "拡張機能 fmta を起動し直しました（起動し直す前の保存では、整形を省きました）"},
		{":w<CR>:e<CR>", "拡張機能 fmta を起動し直しました"},
	} {
		g.hold(holdStop)
		h.keys(":ext restart fmta<CR>")
		h.waitState("fmta", exthost.StateStopping)
		h.keys(tt.keys)
		h.settle()
		g.release(holdStop)
		h.waitText(tt.want)
	}
}

// 止まっていても整形を省いたことにならない :w では、書き込んだ知らせだけを出す。
//
// req: FR-506
func TestSaveSkippedSilent(t *testing.T) {
	for _, tt := range []struct {
		name string
		file string // 開くファイル。空なら a.provft
		text string // 開くファイルの中身
		// spec は、止める拡張機能 fmta の定義を変える。
		spec func(s *exthost.Spec)
		// other は、fmtb も動かすかどうかである。
		other bool
		save  string // 空なら :w
	}{
		{name: "ファイルの種類を引き受けない", file: "a.otherft", text: "fmt\n"},
		{name: "その種類の保存の前の整形を設定でやめている", text: "fmt\n", spec: func(s *exthost.Spec) { s.SaveHookOff = []string{"provft"} }},
		{name: "すべての種類の保存の前の整形を設定でやめている", text: "fmt\n", spec: func(s *exthost.Spec) { s.SaveHookOff = []string{"*"} }},
		{name: "保存の前の処理を受けない", text: "fmt\n", spec: func(s *exthost.Spec) { s.Manifest.SaveHook = false }},
		{name: "整形の提供者でない", text: "fmt\n", spec: func(s *exthost.Spec) { s.Manifest.Provides = []ext.Operation{ext.OpHover} }},
		{name: "ほかの拡張機能が整形した", text: "fmt\n", other: true},
		{name: "ほかの拡張機能が整形し、変更が無かった", text: "clean\n", other: true},
		{name: "整形せずに保存するコマンド", text: "fmt\n", save: ":buffer.saveWithoutFormat<CR>"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			specs, g := saveFormatterSpecs(t)
			if tt.spec != nil {
				tt.spec(&specs[0])
			}
			wait := []string{"fmta"}
			if tt.other {
				wait = append(wait, "fmtb")
			} else {
				specs = specs[:1]
			}
			file := tt.file
			if file == "" {
				file = "a.provft"
			}
			// fmta を起動して止めるために、いつも provft のファイルを先に開く。
			h := startSaveFormatters(t, Config{Extensions: specs, Host: never}, g, map[string]string{"a.provft": tt.text, "a.otherft": tt.text}, wait, "a.provft")
			g.crash()
			h.waitState("fmta", exthost.StateRestartWait)
			h.keys(":e " + file + "<CR>")
			if tt.save == "" {
				tt.save = ":w<CR>"
			}
			h.keys(tt.save)
			h.settle()
			if got, want := h.message(), writtenText(filepath.Join(h.e.cfg.WorkDir, file), ""); got != want {
				t.Errorf("message = %q, want %q", got, want)
			}
		})
	}
}

// 編集を禁止したバッファの :w、最初の起動の途中の :w、本体が止めた（取得をやめた）拡張機能しか無いときの :w も、書き込んだ知らせだけを出す。
//
// req: FR-506
func TestSaveSkippedNotStopped(t *testing.T) {
	files := map[string]string{"a.provft": "fmt\n"}
	check := func(t *testing.T, h *harness) {
		t.Helper()
		h.keys(":w<CR>")
		h.settle()
		if got, want := h.message(), writtenText(filepath.Join(h.e.cfg.WorkDir, "a.provft"), ""); got != want {
			t.Errorf("message = %q, want %q", got, want)
		}
	}
	t.Run("編集の禁止", func(t *testing.T) {
		specs, g := saveFormatterSpecs(t)
		h := startSaveFormatters(t, Config{Extensions: specs[:1], Host: never, ReadOnlyArgs: true}, g, files, []string{"fmta"}, "a.provft")
		g.crash()
		h.waitState("fmta", exthost.StateRestartWait)
		check(t, h)
	})
	t.Run("最初の起動の途中", func(t *testing.T) {
		specs, g := saveFormatterSpecs(t)
		g.hold(holdStart)
		h := startSaveFormatters(t, Config{Extensions: specs[:1], Host: never}, g, files, nil, "a.provft")
		h.waitState("fmta", exthost.StateStarting)
		check(t, h)
	})
	t.Run("本体が止めた", func(t *testing.T) {
		specs, g := saveFormatterSpecs(t)
		h := startSaveFormatters(t, Config{Extensions: specs[:1], Host: never}, g, files, []string{"fmta"}, "a.provft")
		h.e.do(func() { h.e.retireExtension("fmta") })
		h.waitState("fmta", exthost.StateDisabled)
		check(t, h)
	})
}

// 稼働中のほかの拡張機能が整形しなかった（編集も、整形したことも答えない）なら、止まっている拡張機能の整形を省いたことを知らせる。
// 止まっている拡張機能が 2 つなら、宣言ファイルを読んだ順に並べて 1 つの知らせにする。
//
// req: FR-506
func TestSaveSkippedOthers(t *testing.T) {
	specs, g := saveFormatterSpecs(t)
	gb := gate(t, &specs[1])
	h := startSaveFormatters(t, Config{Extensions: specs, Host: never}, g, map[string]string{"a.provft": "abc\n"}, []string{"fmta", "fmtb"}, "a.provft")
	path := filepath.Join(h.e.cfg.WorkDir, "a.provft")
	g.crash()
	h.waitState("fmta", exthost.StateRestartWait)
	h.keys(":w<CR>")
	h.settle()
	if got, want := h.message(), skippedText(path); got != want {
		t.Errorf("fmta だけ: message = %q, want %q", got, want)
	}
	gb.crash()
	h.waitState("fmtb", exthost.StateRestartWait)
	h.keys(":w<CR>")
	h.settle()
	if got, want := h.message(), strings.Replace(skippedText(path), "fmta", "fmta、fmtb", 1); got != want {
		t.Errorf("両方: message = %q, want %q", got, want)
	}
}

// 標準の整形ツールの拡張機能は、変更の無い整形も整形したと答えるので、止まっているほかの拡張機能の整形を省いたことを知らせない。
// 整形ツールが失敗して整形できなかったときは、知らせる。
//
// req: FR-506
func TestSaveSkippedStandardFormatter(t *testing.T) {
	bin := t.TempDir()
	cat := formatterScript(t, bin, "same", "cat")
	broken := formatterScript(t, bin, "broken", "cat >/dev/null; exit 2")
	specs, g := saveFormatterSpecs(t)
	specs[1] = formatterSpec(t, []map[string]any{
		{"command": cat, "fileTypes": []string{"provft"}},
		{"command": broken, "fileTypes": []string{"otherft"}},
	})
	specs[0].Manifest.Activation = append(specs[0].Manifest.Activation, ext.Activation{On: ext.ActivationFileType, Pattern: "otherft"})
	h := startSaveFormatters(t, Config{Extensions: specs, Host: never}, g, map[string]string{"a.provft": "abc\n", "b.otherft": "abc\n"},
		[]string{"fmta", "formatter"}, "a.provft")
	g.crash()
	h.waitState("fmta", exthost.StateRestartWait)
	h.settle()
	h.keys(":w<CR>")
	h.settle()
	if got, want := h.message(), writtenText(filepath.Join(h.e.cfg.WorkDir, "a.provft"), ""); got != want {
		t.Errorf("変更の無い整形: message = %q, want %q", got, want)
	}
	var m ui.Message
	h.e.do(func() {
		bs, err := h.e.openFile(filepath.Join(h.e.cfg.WorkDir, "b.otherft"), true)
		if err != nil {
			t.Error(err)
			return
		}
		if err := h.e.save(bs, bs.path, false); err != nil {
			t.Error(err)
		}
		m = h.e.message // 整形ツールの失敗の知らせは、この後に出る
	})
	if want := skippedText(filepath.Join(h.e.cfg.WorkDir, "b.otherft")); m.Text != want {
		t.Errorf("失敗した整形: message = %q, want %q", m.Text, want)
	}
}

// :wa は、整形を省いたバッファの数を 1 つの知らせにまとめる。書き出したのが 1 つなら、:w と同じ知らせにする。
// 名前の無いバッファの誤りで終わるときは、誤りを出し、省いたことを :messages の履歴に残す。
//
// req: FR-506
func TestSaveSkippedAll(t *testing.T) {
	specs, g := saveFormatterSpecs(t)
	h := startSaveFormatters(t, Config{Extensions: specs[:1], Host: never}, g,
		map[string]string{"a.provft": "a\n", "b.provft": "b\n", "c.otherft": "c\n"}, []string{"fmta"}, "a.provft", "b.provft", "c.otherft")
	g.crash()
	h.waitState("fmta", exthost.StateRestartWait)
	modify := func(names ...string) {
		for _, n := range names {
			h.keys(":e " + n + "<CR>Ax<Esc>")
		}
	}
	modify("a.provft", "b.provft", "c.otherft")
	h.keys(":wa<CR>")
	h.settle()
	last := writtenText(filepath.Join(h.e.cfg.WorkDir, "c.otherft"), "")
	if got, want := h.message(), "拡張機能 fmta が稼働していないので 2 個のバッファの整形を省き、"+last; got != want {
		t.Errorf(":wa: message = %q, want %q", got, want)
	}
	modify("a.provft")
	h.keys(":wa<CR>")
	h.settle()
	if got, want := h.message(), skippedText(filepath.Join(h.e.cfg.WorkDir, "a.provft")); got != want {
		t.Errorf("1 つだけの :wa: message = %q, want %q", got, want)
	}
	modify("a.provft")
	h.keys(":tab.new<CR>ix<Esc>:wa<CR>")
	h.settle()
	if got := h.message(); !strings.HasPrefix(got, "E141") {
		t.Errorf("誤りで終わる :wa: message = %q", got)
	}
	h.waitShown("拡張機能 fmta が稼働していないので 1 個のバッファの整形を省きました")
}

// マクロの再生中の :w も、同じ知らせを出す。知らせは誤りではないので、再生は次のキーへ進む。
//
// req: FR-506
func TestSaveSkippedReplay(t *testing.T) {
	specs, g := saveFormatterSpecs(t)
	h := startSaveFormatters(t, Config{Extensions: specs[:1], Host: never}, g, map[string]string{"a.provft": "fmt\n"}, []string{"fmta"}, "a.provft")
	path := filepath.Join(h.e.cfg.WorkDir, "a.provft")
	g.crash()
	h.waitState("fmta", exthost.StateRestartWait)
	h.e.do(func() { h.e.cur.state.Registers().Set('q', command.Register{Text: "Ax\x1b:w\rAy\x1b"}) })
	h.keys("@q")
	h.settle()
	if got, want := h.message(), skippedText(path); got != want {
		t.Errorf("message = %q, want %q", got, want)
	}
	if b, err := os.ReadFile(path); err != nil || string(b) != "fmtx\n" || h.text() != "fmtxy" {
		t.Errorf("ファイル = %q, %v, text = %q", b, err, h.text())
	}
}

// 権限を上げて書いた後の知らせにも、整形を省いたことを足す。
//
// req: FR-506
func TestSaveSkippedElevated(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root は権限の不足にならない")
	}
	specs, g := saveFormatterSpecs(t)
	h := startSaveFormatters(t, Config{Extensions: specs[:1], Host: never, ElevateCommand: []string{"/fake/doas"}}, g,
		map[string]string{"a.txt": "a\n", "ro/b.provft": "fmt\n"}, nil, "a.txt")
	dir := h.e.cfg.WorkDir
	path := filepath.Join(dir, "ro", "b.provft")
	setMode(t, path, 0o400)
	setMode(t, filepath.Dir(path), 0o500)
	t.Cleanup(func() { _ = os.Chmod(filepath.Dir(path), 0o700) }) //nolint:gosec // 一時ディレクトリを消せるように書き込みを戻すだけである
	b := h.attachHandover(dir, path)
	h.waitState("fmta", exthost.StateRunning)
	g.crash()
	h.waitState("fmta", exthost.StateRestartWait)
	b.keys("Ax<Esc>:w<CR>")
	h.eventually("権限を上げる問い", func() bool { return h.e.prompt != nil })
	b.keys("y")
	j := b.job()
	b.reply(TerminalResult{ID: j.ID})
	h.eventually("権限を上げた保存の終わり", func() bool { return h.e.shell == nil })
	want := skippedText(path) + "（/fake/doas で書き込みました）"
	h.eventually(want, func() bool { return h.e.viewOf(h.e.findClient(2)).message.Text == want })
}

// ほかの警告（期限を超えた整形、アンドゥの履歴を残せなかったことなど）があれば、警告を先に残して、整形を省いたことを後ろに足す。
//
// req: FR-506
func TestWithSkipped(t *testing.T) {
	info, warn := infoMessage(`"a" を書き込みました`), warnMessage("警告")
	for _, tt := range []struct {
		m    ui.Message
		ids  []string
		n    int
		want ui.Message
	}{
		{info, nil, 0, info},
		{info, nil, 2, info},
		{warn, []string{"x"}, 0, warnMessage("警告。拡張機能 x が稼働していないので整形を省きました")},
		{warn, []string{"x", "y"}, 2, warnMessage("警告。拡張機能 x、y が稼働していないので 2 個のバッファの整形を省きました")},
		{ui.Message{}, nil, 0, ui.Message{}},
	} {
		if got := withSkipped(tt.m, slices.Clone(tt.ids), tt.n); got != tt.want {
			t.Errorf("withSkipped(%+v, %q, %d) = %+v, want %+v", tt.m, tt.ids, tt.n, got, tt.want)
		}
	}
}
