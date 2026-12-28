package editor

import (
	"strings"
	"testing"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/internal/exthost"
)

// 拡張機能が読める 1 件の上限を超えるバッファは拡張機能へ送らない（基本設計 5.3。#385）。
// 本体は、送らないことをバッファごとに 1 回だけ警告で知らせ、拡張機能の操作は送っていないことを伝えて失敗させる。
// 64 MiB を超えるファイルを作らないように、上限（exthost.Config.MaxBufferMessageBytes）を小さくして試す。

// largeLimit は、このファイルのテストで使う、拡張機能へ送る 1 件の上限のバイト数である。
const largeLimit = 4096

// tooLargeWarning は、大きすぎて送らないことの警告に含まれる文言である。
const tooLargeWarning = "は大きすぎる（拡張機能へ送る 1 件の上限 4096 バイト を超える）ので、拡張機能へ送りません"

// countMessages は、メッセージの履歴のうち substr を含むものの数を返す。
func countMessages(h *harness, substr string) int {
	n := 0
	h.e.do(func() {
		for _, m := range h.e.msgHistory {
			if strings.Contains(m.Text, substr) {
				n++
			}
		}
	})
	return n
}

// 上限を超えるファイルを開くと 1 回だけ警告し、拡張機能のバッファを使う操作は理由を伝えて失敗し、
// バッファを使わない操作は動く。拡張機能は無効にならない。
// 編集で上限に収まると全文を送り、もう一度超えても 2 回目の警告は出さない。
//
// req: FR-345, FR-346
func TestLargeBufferWithheld(t *testing.T) {
	big := strings.Repeat("0123456789\n", 2*largeLimit/11)
	dir := writeFiles(t, map[string]string{"big.txt": big})
	h := start(t, Config{WorkDir: dir, Extensions: fakeSpecs(t), Host: exthost.Config{MaxBufferMessageBytes: largeLimit}}, "big.txt")
	h.eventually("開いたときの警告", func() bool { return strings.Contains(h.messageInLoop().Text, "big.txt "+tooLargeWarning) })

	// バッファを使うコマンドは、大きすぎて送っていないことを伝えて失敗する。テキストは変えない。
	h.keys(`\d`)
	h.settle()
	if msg := h.message(); !strings.Contains(msg, "拡張機能 fake の fake.dump は使えません: "+tooLargeReason) {
		t.Errorf(`\d: message = %q`, msg)
	}
	// バッファを使わないコマンドは実行する（拡張機能は無効になっていない）。
	h.keys(`\s`)
	h.eventually(`\s の結果`, func() bool { return strings.HasPrefix(h.messageInLoop().Text, "mode=normal") })

	// 上限に収まるまで消すと、全文を送り直す。
	h.keys("ggdG")
	h.settle()
	h.keys(`\d`)
	h.eventually("送り直した複製", func() bool { return h.messageInLoop().Text == `v1:""` })
	// 戻して上限を超えても、2 回目の警告は出さない。
	h.keys("u")
	h.settle()
	h.keys(`\d`)
	h.settle()
	if msg := h.message(); !strings.Contains(msg, tooLargeReason) {
		t.Errorf(`u の後の \d: message = %q`, msg)
	}
	if n := countMessages(h, tooLargeWarning); n != 1 {
		t.Errorf("警告の数 = %d, want 1", n)
	}
	h.e.do(func() {
		if st, _ := h.e.host.State("fake"); st != exthost.StateRunning {
			t.Errorf("拡張機能 fake の状態 = %v, want running", st)
		}
	})
}

// 名前の無い空のバッファを使い直して別のファイルを開いたとき（replaceBuffer）は、使い直す前に警告していても、開いたファイルで警告し直す。
//
// req: FR-346
func TestLargeBufferWarnAfterReuse(t *testing.T) {
	dir := writeFiles(t, map[string]string{"big.txt": strings.Repeat("0123456789\n", 2*largeLimit/11)})
	h := start(t, Config{WorkDir: dir, Extensions: fakeSpecs(t), Host: exthost.Config{MaxBufferMessageBytes: largeLimit}})
	// 名前の無いバッファで上限を超えて警告させ、u で空の変更の無いバッファへ戻す。
	setLinewiseRegister(h, 'a', strings.Repeat("x", largeLimit))
	h.keys(`"aP`)
	h.settle()
	if n := countMessages(h, "[No Name] "+tooLargeWarning); n != 1 {
		t.Fatalf("名前の無いバッファの警告の数 = %d, want 1", n)
	}
	h.keys("u")
	h.settle()
	h.keys(":e big.txt<CR>")
	h.settle()
	h.e.do(func() {
		if len(h.e.bufs) != 1 {
			t.Errorf("バッファの数 = %d, want 1（名前の無いバッファを使い直す）", len(h.e.bufs))
		}
	})
	if n := countMessages(h, "big.txt "+tooLargeWarning); n != 1 {
		t.Errorf("使い直したバッファで開いた big.txt の警告の数 = %d, want 1", n)
	}
}

// 名前の無いバッファに長い名前を付けて書く（:w）と、buffer/open が上限を超えて送らなくなる。
// そのとき、送っていた間の表示のデータを消し、警告する（notifyBufferAttrs）。
//
// req: FR-346
func TestLargeBufferLongPath(t *testing.T) {
	dir := t.TempDir()
	h := start(t, Config{WorkDir: dir, Extensions: fakeSpecs(t), Host: exthost.Config{MaxBufferMessageBytes: largeLimit}})
	// パスが無ければ上限に収まり、長いパスを足すと超える大きさにする（buffer/open の包みの見積もりは 512 バイト）。
	setLinewiseRegister(h, 'b', strings.Repeat("x", largeLimit-512-100))
	h.keys(`"bP`)
	h.settle()
	rng := ext.Range{End: ext.Position{Byte: 3}}
	h.e.do(func() {
		bs := h.cur()
		if h.e.host.Withheld(bs.id) {
			t.Fatal("名前を付ける前から送っていない")
		}
		v := ext.Version(bs.buf.Version())
		h.e.setDecorations("x", ext.DecorationSetParams{Buffer: bs.id, Version: v, Decorations: []ext.Decoration{{Range: rng, Style: "keyword"}}})
		h.e.setDiagnostics("x", ext.DiagnosticSetParams{Buffer: bs.id, Version: v, Diagnostics: []ext.Diagnostic{{Range: rng, Message: "m"}}})
	})
	h.eventually("色と診断", func() bool { return h.cur().decoView != nil && len(h.cur().diagnostics) == 1 })

	name := strings.Repeat("n", 200) + ".txt"
	h.keys(":w " + name + "<CR>")
	h.settle()
	h.e.do(func() {
		bs := h.cur()
		if got := h.e.host.WithheldReason(bs.id); got != exthost.WithheldTooLarge {
			t.Fatalf("長い名前を付けた後の WithheldReason = %v, want WithheldTooLarge", got)
		}
		if len(bs.decorations) != 0 || bs.decoView != nil || len(bs.diagnostics) != 0 {
			t.Errorf("送らなくなった後も表示のデータが残る: decorations=%v diagnostics=%v", bs.decorations, bs.diagnostics)
		}
	})
	if n := countMessages(h, name+" "+tooLargeWarning); n != 1 {
		t.Errorf("長い名前を付けた後の警告の数 = %d, want 1", n)
	}
}

// 開いた後に編集で上限を超えたときも 1 回だけ警告する。
//
// req: FR-346
func TestLargeBufferWarnOnGrowth(t *testing.T) {
	dir := writeFiles(t, map[string]string{"a.txt": "abc\n"})
	h := start(t, Config{WorkDir: dir, Extensions: fakeSpecs(t), Host: exthost.Config{MaxBufferMessageBytes: largeLimit}}, "a.txt")
	h.keys(`\d`)
	h.eventually("送っている間の複製", func() bool { return h.messageInLoop().Text == `v0:"abc"` })
	if n := countMessages(h, tooLargeWarning); n != 0 {
		t.Fatalf("上限に収まるバッファで警告した: %d", n)
	}
	setLinewiseRegister(h, 'a', strings.Repeat("x", largeLimit))
	h.keys(`"ap`)
	h.settle()
	if msg := h.message(); !strings.Contains(msg, "a.txt "+tooLargeWarning) {
		t.Fatalf(`"ap: message = %q`, msg)
	}
	h.keys(`u"ap`)
	h.settle()
	if n := countMessages(h, tooLargeWarning); n != 1 {
		t.Errorf("警告の数 = %d, want 1", n)
	}
}
