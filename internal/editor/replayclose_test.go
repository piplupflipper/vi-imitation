package editor

import (
	"cmp"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/ext/server"
	"github.com/piplupflipper/vi-imitation/internal/exthost"
)

// この節は、マクロの再生の待ちの間に、待ちを始めたポップアップかペインが閉じたときの、残りのキーの扱いを確かめる（FR-19。#1149）。

// runFakeSteps は、fakeSteps の拡張機能として動く。
//
// コマンド steps.do は、引数の空白で区切った操作を順に行ってから応答する。steps.arm は、引数の操作を、次のどれかで行うものとして覚える。
// popupKeys の zt（steps.key。再生中は view/keySync）、項目の選択（再生中は view/selectSync）、<Space>r（steps.run）である。
// テキストオブジェクトの iz（steps.line）は、行の中身の範囲を、hold の後に答える。
// 操作は次のとおりである。
//
//   - popup=<部品>、pane=<部品>: fakePopup の部品を、中央のポップアップか、分割したペインに出す
//   - center=<部品>: 部品を、項目を選ぶと本体が閉じる（CloseOnSelect）中央のポップアップに出す
//   - close: 最後に出した部品を閉じ、本体が処理するのを待つ
//   - open=<パス>: editor/open でファイルへ移る
//   - exec=<コマンド>、paste=<文字列>、message=<文>: 選んだ項目への応答として、editor/execute でコマンドを実行する、buffer/edit で
//     カーソルのあるバッファの先頭に入れる、message/show で知らせる
//   - hold: テストが fakeReleasePath のファイルを作るまで待つ
//   - fail、edit、result=<パス>: 失敗、編集、open を、応答で返す
func runFakeSteps() int {
	s := server.New()
	ctx := context.Background()
	var view, selection atomic.Uint64
	var armed atomic.Pointer[string]
	do := func(steps string) ext.CommandExecuteResult {
		res := ext.CommandExecuteResult{OK: true}
		for step := range strings.FieldsSeq(steps) {
			name, arg, _ := strings.Cut(step, "=")
			switch name {
			case "popup":
				if r, err := s.OpenPopup(ctx, fakePopup(arg)); err == nil {
					view.Store(uint64(r.View))
				}
			case "pane":
				if r, err := s.OpenPane(ctx, ext.PaneOpenParams{Component: fakePopup(arg).Component, Direction: ext.PaneDown, Size: 30}); err == nil {
					view.Store(uint64(r.View))
				}
			case "center":
				p := ext.PaneOpenParams{Component: fakePopup(arg).Component, Placement: ext.PaneCenter, Direction: ext.PaneDown, Size: 30, CloseOnSelect: true, Focus: true}
				if r, err := s.OpenPane(ctx, p); err == nil {
					view.Store(uint64(r.View))
				}
			case "close":
				_ = s.CloseView(ext.ViewID(view.Load()))
				_ = s.Settle(ctx)
			case "open":
				_, _ = s.OpenEditor(ctx, ext.EditorOpenParams{Path: arg, Focus: true})
			case "exec":
				_ = s.Execute(ctx, ext.EditorExecuteParams{Selection: selection.Load(), Command: arg})
			case "paste":
				if st, err := s.EditorState(ctx); err == nil {
					i := slices.IndexFunc(st.Buffers, func(b ext.BufferInfo) bool { return b.Buffer == st.Buffer })
					_, _ = s.Edit(ctx, ext.BufferEditParams{Buffer: st.Buffer, Transaction: ext.Transaction{BaseVersion: st.Buffers[i].Version, Edits: []ext.Edit{{Text: arg}}}})
				}
			case "message":
				_ = s.ShowMessage(ext.MessageInfo, arg)
			case "hold":
				_ = fakeWaitRelease(ctx, fakeReleasePath(os.Getppid(), "steps"))
			case "fail":
				res.OK = false
			case "edit":
				res.Transaction = &ext.Transaction{Edits: []ext.Edit{{Text: "Z"}}}
			case "result":
				res.Open = &ext.EditorOpenParams{Path: arg, Focus: true}
			}
		}
		return res
	}
	s.OnView(func(_ context.Context, e *server.ViewEvent) {
		if e.Kind != server.ViewKey && e.Kind != server.ViewSelected {
			return
		}
		selection.Store(e.Selection)
		if steps, reply := armed.Swap(nil), e.Defer(); steps != nil {
			go func() {
				do(*steps)
				if reply != nil {
					_ = reply(ext.ViewKeyResult{})
				}
			}()
		}
	})
	text := func(p *ext.CommandExecuteParams) string {
		var a struct{ Text string }
		_ = json.Unmarshal(p.Args, &a)
		return a.Text
	}
	s.CommandAsync("steps.do", func(_ context.Context, _ *server.Buffer, p *ext.CommandExecuteParams, reply func(ext.CommandExecuteResult, error)) {
		steps := text(p)
		go func() { reply(do(steps), nil) }()
	})
	s.CommandAsync("steps.run", func(_ context.Context, _ *server.Buffer, _ *ext.CommandExecuteParams, reply func(ext.CommandExecuteResult, error)) {
		steps := armed.Swap(nil)
		if steps == nil {
			reply(ext.CommandExecuteResult{OK: true}, nil)
			return
		}
		go func() { reply(do(*steps), nil) }()
	})
	s.Command("steps.arm", func(_ context.Context, _ *server.Buffer, p *ext.CommandExecuteParams) (ext.CommandExecuteResult, error) {
		steps := text(p)
		armed.Store(&steps)
		return ext.CommandExecuteResult{OK: true}, nil
	})
	s.TextObjectAsync("steps.line", func(_ context.Context, b *server.Buffer, p *ext.TextObjectResolveParams, reply func(ext.TextObjectResolveResult, error)) {
		r := ext.TextObjectResolveResult{OK: true, Version: p.Version, Range: lineRange(b, p.Cursor.Line)}
		go func() {
			do("hold")
			reply(r, nil)
		}()
	})
	if err := s.Run(ctx); err != nil {
		return 1
	}
	return 0
}

// fakeStepsSpec は、runFakeSteps の拡張機能（ID は steps）の定義を返す。
func fakeStepsSpec(t *testing.T) exthost.Spec {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	return exthost.Spec{Dir: t.TempDir(), Manifest: ext.Manifest{
		ID: "steps", Command: exe, Args: []string{fakeExtFlag, fakeSteps},
		Activation: []ext.Activation{
			{On: ext.ActivationCommand, ID: "steps.do"},
			{On: ext.ActivationCommand, ID: "steps.arm"},
			{On: ext.ActivationCommand, ID: "steps.run"},
			{On: ext.ActivationTextObject, ID: "steps.line"},
		},
		Contributes: ext.Contributes{
			Commands:    []ext.Contribution{{ID: "steps.do"}, {ID: "steps.arm"}, {ID: "steps.run", Keys: "<Space>r"}},
			TextObjects: []ext.Contribution{{ID: "steps.line", Keys: "iz"}},
			PopupKeys:   []ext.Contribution{{ID: "steps.key", Keys: "zt", Sync: true}},
		},
	}}
}

// releaseSteps は、fakeSteps の hold を進めさせる。
func releaseSteps(t *testing.T) {
	t.Helper()
	path := fakeReleasePath(os.Getpid(), "steps")
	t.Cleanup(func() { _ = os.Remove(path) })
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
}

// replayMoved は、カーソルのある画面が替わって再生を止めた知らせの、操作の名前より後である。
const replayMoved = "の結果を待つ間に、カーソルのある画面が替わったので、再生を止めました"

// 再生の待ちの間に、待ちを始めたポップアップが閉じたら、残りのキー（x）を、手で同じキーを打ったときと同じ画面で働かせる。
// 続けるのは、ポップアップの下のタブに戻ったときと、問い合わせた拡張機能が開いた窓かファイルに移ったときだけで、ほかは止める。
// コマンドの待ちと、Sync の popupKeys のキーの待ちのどちらでも同じである。
//
// req: FR-19
func TestReplayAfterPopupClosed(t *testing.T) {
	for _, tt := range []struct {
		name, steps string
		// other は、待つ間に、ほかの拡張機能か MCP が b.txt へ移ることを表す。
		other bool
		// command は、コマンドの応答でだけ起きることを表す。
		command bool
		// keys は、待った後の残りのキーである。空なら x である。
		keys string
		a, b string
		// window は、再生の後に出ているポップアップの中身の始まりである。空なら、ポップアップは出ていない。
		window string
		// notice は、再生を止めた知らせの、操作の名前より後である。
		notice string
	}{
		{name: "下のタブに戻る", steps: "close", a: "bc", b: "<none>"},
		{name: "同じ拡張機能が別の窓を開く", steps: "close popup=input", keys: "0x", a: "abc", b: "<none>", window: "ld"},
		{name: "同じ拡張機能が別のファイルを開く", steps: "close open=b.txt", a: "abc", b: "23"},
		{name: "ファイルを開くとポップアップも閉じる", steps: "open=b.txt", a: "abc", b: "23"},
		{name: "ほかの拡張機能が別のファイルへ移る", steps: "close hold", other: true, a: "abc", b: "123", notice: replayMoved},
		{name: "同じ拡張機能が開いた後に、ほかの拡張機能が別のファイルへ移る", steps: "close open=c.txt hold", other: true, a: "abc", b: "123", notice: replayMoved},
		{
			name: "ほかの拡張機能が別のファイルへ移った後に、同じ拡張機能が窓を開く", steps: "close hold popup=input", other: true, keys: "\x1bx",
			a: "abc", b: "123", window: "old", notice: replayMoved,
		},
		{name: "同じ拡張機能が別のファイルを開いてから、窓を開く", steps: "close open=b.txt popup=input", keys: "\x1bx", a: "abc", b: "23"},
		{name: "open を返す", steps: "close result=b.txt", command: true, a: "abc", b: "23"},
		{name: "編集を返す", steps: "close edit", command: true, a: "abc", b: "<none>", notice: replayMoved},
		{name: "失敗を返す", steps: "close fail", command: true, a: "abc", b: "<none>"},
	} {
		for _, by := range []string{"steps.do", "steps.key"} {
			if tt.command && by == "steps.key" {
				continue
			}
			t.Run(tt.name+"、"+by, func(t *testing.T) {
				dir := writeFiles(t, map[string]string{"a.txt": "abc\n", "b.txt": "123\n", "c.txt": "c\n"})
				h := start(t, Config{WorkDir: dir, Extensions: []exthost.Spec{fakeStepsSpec(t)}, ReplayTimeout: 30 * time.Second}, "a.txt")
				steps := tt.steps
				for _, name := range []string{"b.txt", "c.txt"} {
					steps = strings.ReplaceAll(steps, "="+name, "="+filepath.Join(dir, name))
				}
				macro := ":steps.do popup=list\r:steps.do " + steps + "\r"
				if by == "steps.key" {
					macro = ":steps.arm " + steps + "\r:steps.do popup=list\rzt"
				}
				h.setMacro(macro + cmp.Or(tt.keys, "x"))
				h.keys("@a")
				if tt.other {
					h.eventually("閉じた後の待ち", func() bool {
						return h.e.floatSeq > 0 && h.floatInLoop() == nil && h.e.replayPending() &&
							(!strings.Contains(tt.steps, "open=") || filepath.Base(h.cur().path) == "c.txt")
					})
					h.e.do(func() {
						if _, _, err := h.e.editorOpen(ext.EditorOpenParams{Path: filepath.Join(dir, "b.txt"), Focus: true}); err != nil {
							t.Error(err)
						}
					})
					releaseSteps(t)
				}
				h.waitReplayStopped(t)
				if a, b := h.bufferText("a.txt"), h.bufferText("b.txt"); a != tt.a || b != tt.b {
					t.Errorf("a.txt = %q, b.txt = %q, want %q, %q（message %q）", a, b, tt.a, tt.b, h.message())
				}
				var window string
				h.e.do(func() {
					if f := h.floatInLoop(); f != nil {
						window = f.bs.buf.Text()
					}
				})
				if window != tt.window {
					t.Errorf("ポップアップの中身 = %q, want %q", window, tt.window)
				}
				stopped := func() bool { return h.shownPrefix("拡張機能 steps の " + by + " " + replayMoved) }
				if tt.notice != "" {
					h.eventually("止めた知らせ", stopped) // 履歴に積むのは描くときなので、待つ
					return
				}
				h.settle()
				h.e.do(func() {
					if stopped() {
						t.Error("止めた知らせが出た")
					}
				})
			})
		}
	}
}

// ポップアップの下の名前の無い空のバッファを、ほかの拡張機能が別のファイルで使い回したら、同じバッファでも、別の画面とみなして止める。
//
// req: FR-19
func TestReplayAfterPopupClosedReusedBuffer(t *testing.T) {
	dir := writeFiles(t, map[string]string{"b.txt": "123\n"})
	h := start(t, Config{WorkDir: dir, Extensions: []exthost.Spec{fakeStepsSpec(t)}, ReplayTimeout: 30 * time.Second})
	h.setMacro(":steps.do popup=list\r:steps.do close hold\rx")
	h.keys("@a")
	h.eventually("閉じた後の待ち", func() bool { return h.e.floatSeq > 0 && h.floatInLoop() == nil && h.e.replayPending() })
	h.e.do(func() {
		before := h.cur()
		if _, _, err := h.e.editorOpen(ext.EditorOpenParams{Path: filepath.Join(dir, "b.txt"), Focus: true}); err != nil {
			t.Error(err)
		}
		if h.cur() != before {
			t.Error("名前の無い空のバッファを使い回さなかった（確かめたい場面にならない）")
		}
	})
	releaseSteps(t)
	h.waitReplayStopped(t)
	if got := h.bufferText("b.txt"); got != "123" {
		t.Errorf("b.txt = %q（変わらないはず。message %q）", got, h.message())
	}
	h.eventually("止めた知らせ", func() bool { return h.shownPrefix("拡張機能 steps の steps.do " + replayMoved) })
}

// ポップアップが閉じた後の待ちを <C-c> で止めたら、残りのキーを働かせず、中断を知らせる。
//
// req: FR-19
func TestReplayAfterPopupClosedInterrupt(t *testing.T) {
	dir := writeFiles(t, map[string]string{"a.txt": "abc\n"})
	h := start(t, Config{WorkDir: dir, Extensions: []exthost.Spec{fakeStepsSpec(t)}, ReplayTimeout: 30 * time.Second}, "a.txt")
	h.setMacro(":steps.do popup=list\r:steps.do close hold\rx")
	h.keys("@a")
	h.eventually("閉じた後の待ち", func() bool { return h.e.floatSeq > 0 && h.floatInLoop() == nil && h.e.replayPending() })
	h.keys("<C-c>")
	h.waitReplayStopped(t)
	releaseSteps(t)
	if got := h.bufferText("a.txt"); got != "abc" {
		t.Errorf("a.txt = %q（変わらないはず）", got)
	}
	h.eventually("中断の知らせ", func() bool { return h.messageInLoop().Text == "中断しました" })
}

// 分割したペインの中のコマンドで、待つ間にそのペインが閉じたら、再生を止めて知らせる。続きのキーの受け手が決まらないためである
// （Sync のキーと選択の待ちと同じ。TestPaneClosedDuringReplayWait）。
//
// req: FR-19, FR-115
func TestReplayAfterPaneClosedByCommand(t *testing.T) {
	dir := writeFiles(t, map[string]string{"a.txt": "abc\n"})
	var calls muxCalls
	cfg := Config{WorkDir: dir, Extensions: []exthost.Spec{fakeStepsSpec(t)}, ReplayTimeout: 30 * time.Second}
	calls.config(&cfg)
	h := start(t, cfg)
	peer := h.attach(ClientInfo{ID: 2, Pane: "%9", Files: []string{filepath.Join(dir, "a.txt")}})
	peer.keys(":steps.do pane=list<CR>")
	h.eventually("OpenPane", func() bool { _, ok := calls.last(true); return ok })
	call, _ := calls.last(true)
	comp := h.attachComponent(call.view, true)
	comp.waitScreen("first")
	h.setMacro(":steps.do close\rx")
	comp.keys("@a")
	h.waitReplayStopped(t)
	h.eventually("閉じたペイン", func() bool { return len(h.e.viewOf(h.clientOf(peer.term)).panes) == 0 })
	if got := h.bufferText("a.txt"); got != "abc" {
		t.Errorf("a.txt = %q（変わらないはず）", got)
	}
	h.eventually("止めた知らせ", func() bool {
		return h.shownPrefix("拡張機能 steps の処理を待つ間にペインが閉じたので、再生を止めました")
	})
}

// 標準のファイラを開け閉めして編集するマクロは、記録したときと同じ結果になり、回数を付けても、1 回の u で全体が戻る。
//
// req: FR-05, FR-07, FR-19, FR-105
func TestFilerToggleReplay(t *testing.T) {
	dir := replayFilerDir(t)
	cfg := Config{WorkDir: dir, Extensions: []exthost.Spec{buildStdExt(t, "vi-imitation-ext-filer")}, Options: noIcons, ReplayTimeout: 30 * time.Second}
	h := start(t, cfg, "a.txt")
	h.keys("qa<Space>e")
	h.eventually("ファイラ", func() bool { return h.floatInLoop() != nil })
	h.keys("<Space>e")
	h.eventually("閉じたファイラ", func() bool { return h.floatInLoop() == nil })
	h.keys("xq")
	h.settle()
	if got := h.bufferText("a.txt"); got != "ne\ntwo" {
		t.Fatalf("記録した後 = %q", got)
	}
	h.keys("u")
	h.setMacro("x e ex") // ファイラを開く前の変更も、同じアンドゥの単位にする
	for _, tt := range []struct{ keys, want string }{
		{"@a", "e\ntwo"}, {"u", "one\ntwo"}, {"j2@a", "one\n"}, {"u", "one\ntwo"},
	} {
		h.keys(tt.keys)
		h.waitReplayStopped(t)
		h.settle()
		if got := h.bufferText("a.txt"); got != tt.want {
			t.Errorf("%s の後 = %q, want %q（message %q）", tt.keys, got, tt.want, h.message())
		}
	}
}
