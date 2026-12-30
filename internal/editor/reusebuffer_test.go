package editor

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/internal/buffer"
	"github.com/piplupflipper/vi-imitation/internal/command"
)

// この節は、名前の無い空のバッファを、待つ間に別のファイルで使い回したときに、使い回す前のバッファに向けた結果が、開いたファイルに
// 入らないことを確かめる（#1157）。

// reuseFor は、読み込んでいる client の名前の無い空のバッファを、拡張機能の editor/open と同じ処理で、ファイル path に使い回す。
// イベントループの goroutine で呼ぶ。
func (h *harness) reuseFor(t *testing.T, path string) {
	t.Helper()
	before := h.e.cur
	if _, _, err := h.e.editorOpen(ext.EditorOpenParams{Path: path, Focus: true}); err != nil {
		t.Error(err)
	}
	if h.e.cur != before {
		t.Error("バッファを使い回さなかった（確かめたい場面にならない）")
	}
}

// 外部のコマンドの実行中に、バッファが別のファイルに使い回されたら、出力と、残りのキー（マクロ、キーマップの右辺、使い回される前に
// 打ったキー）を捨てて知らせる。使い回された後に打ったキーは、開いたファイルで働く。
//
// req: FR-81
func TestShellBufferReused(t *testing.T) {
	t.Setenv("SHELL", "/bin/sh")
	const wait = "touch started; while [ ! -e go ]; do sleep 0.01; done; echo OUT"
	const text = "b1\nb2\nb3"
	for _, cmd := range []struct{ name, keys string }{
		{"読み込み", ":r !" + wait}, {"全体の置き換え", ":%!" + wait}, {"範囲の置き換え", ":1,1!" + wait}, {"端末を渡す実行", ":!true"},
	} {
		for _, by := range []string{"コマンドだけ", "先に打ったキー", "後に打ったキー", "マクロ", "キーマップ"} {
			t.Run(cmd.name+"、"+by, func(t *testing.T) {
				dir := writeFiles(t, map[string]string{"b.txt": text + "\n"})
				h := start(t, Config{WorkDir: dir, Keymap: map[string]map[string]string{"normal": {"Q": cmd.keys + "<CR>x"}}})
				p := h.attachHandover(dir)
				inClient := func(f func()) { h.e.do(func() { h.e.withView(h.e.findClient(2), f) }) }
				terminal := cmd.keys == ":!true"
				switch by {
				case "先に打ったキー":
					p.keys(cmd.keys + "<CR>x")
				case "マクロ":
					h.e.do(func() { h.e.shared.Registers().Set('a', command.Register{Text: cmd.keys + "\rx"}) })
					p.keys("@a")
				case "キーマップ":
					p.keys("Q")
				default:
					p.keys(cmd.keys + "<CR>")
				}
				var id uint64
				if terminal {
					id = p.job().ID
				} else {
					waitFile(t, filepath.Join(dir, "started"))
				}
				h.eventually("列に残ったキー", func() bool { return h.e.forwarded.Load() == h.sent })
				inClient(func() { h.reuseFor(t, filepath.Join(dir, "b.txt")) })
				want := text
				if by == "後に打ったキー" {
					p.keys("x")
					want = text[1:]
				}
				if terminal {
					p.reply(TerminalResult{ID: id})
				} else if err := os.WriteFile(filepath.Join(dir, "go"), nil, 0o600); err != nil {
					t.Fatal(err)
				}
				h.waitShell()
				var msg string
				inClient(func() { msg = h.e.message.Text })
				if got := h.bufferText("b.txt"); got != want {
					t.Errorf("b.txt = %q, want %q（message %q）", got, want, msg)
				}
				if by == "後に打ったキー" {
					return // 続きのキーが知らせを消す
				}
				wantMsg := "E319: 外部のコマンドの実行中に、バッファが別のファイルに替わったので、出力と続きのキーを捨てました"
				if terminal {
					wantMsg = strings.Replace(wantMsg, "出力と", "", 1)
					if by == "コマンドだけ" {
						wantMsg = "" // 捨てたものが無い
					}
				}
				if msg != wantMsg {
					t.Errorf("message = %q, want %q", msg, wantMsg)
				}
			})
		}
	}
}

// 使い回したバッファのバージョン番号は、使い回す前の番号の続きから数える。前の番号をもとにした buffer/edit は入れず、
// 前の番号の診断と、カーソルの移動は受け付けない。
//
// req: FR-15
func TestReusedBufferVersion(t *testing.T) {
	dir := writeFiles(t, map[string]string{"b.txt": "b1\nb2\n"})
	h := start(t, Config{WorkDir: dir})
	h.keys("ix<Esc>u") // 番号を進めてから、空の、変更の無いバッファに戻す
	h.settle()
	h.e.do(func() {
		bs := h.cur()
		old := bs.buf.Version()
		if old == 0 {
			t.Fatal("番号が進んでいない")
		}
		h.reuseFor(t, filepath.Join(dir, "b.txt"))
		if v := bs.buf.Version(); v <= old {
			t.Errorf("使い回した後の番号 = %d, want > %d", v, old)
		}
		for v := range old + 1 {
			tx := buffer.Transaction{BaseVersion: v, Edits: []buffer.Edit{{Text: "OLD"}}}
			if _, err := h.e.applyExternal(bs, tx); !errors.Is(err, buffer.ErrVersionMismatch) {
				t.Errorf("前の番号 %d の編集 = %v, want ErrVersionMismatch", v, err)
			}
			if h.e.setDiagnostics("x", ext.DiagnosticSetParams{Buffer: bs.id, Version: ext.Version(v), Diagnostics: []ext.Diagnostic{{Message: "m"}}}) {
				t.Errorf("前の番号 %d の診断を受け付けた", v)
			}
			ver := ext.Version(v)
			if h.e.moveCursor(bs, ext.EditorOpenParams{Position: &ext.Position{Line: 1}, Version: &ver}, false) {
				t.Errorf("前の番号 %d の位置へカーソルを動かした", v)
			}
		}
		if got := bs.buf.Text(); got != "b1\nb2" {
			t.Errorf("b.txt = %q", got)
		}
		if bs.buf.Modified() {
			t.Error("開いただけのバッファが、変更ありになった")
		}
	})
	// 開いた後の編集とアンドゥは、ふつうに働く。
	h.keys("xu")
	h.settle()
	if got := h.text(); got != "b1\nb2" {
		t.Errorf("x と u の後 = %q", got)
	}
}
