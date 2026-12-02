package exthost

import (
	"strings"
	"testing"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/internal/buffer"
)

// 写しの更新の手間を測る（#385 のレビューの推奨 1）。
// 編集のたびに触った行を数え直すので、1 行がとても長いバッファで 1 キーごとの時間が延びないかを見る。
// 拡張機能は起動しない（写しの更新と、送る相手のいない broadcast だけを測る）。

// benchHost は、拡張機能を持たない Host を作る。
func benchHost(b *testing.B) *Host {
	b.Helper()
	h, err := New(nil, Config{})
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { _ = h.Close() })
	return h
}

// benchInsertDelete は、text のバッファの line 行目の先頭に 1 文字を入れて消す ChangeBuffer の 2 回を、1 回の繰り返しとして測る。
func benchInsertDelete(b *testing.B, text string, line int) {
	h := benchHost(b)
	buf := buffer.New(text)
	if err := h.OpenBuffer(BufferSnapshot{ID: 1, Version: buf.Version(), Text: buf.Text()}); err != nil {
		b.Fatal(err)
	}
	at := buffer.Position{Line: line}
	ins := buffer.Transaction{Edits: []buffer.Edit{{Range: buffer.Range{Start: at, End: at}, Text: "x"}}}
	del := buffer.Transaction{Edits: []buffer.Edit{{Range: buffer.Range{Start: at, End: buffer.Position{Line: line, Byte: 1}}}}}
	b.ResetTimer()
	for b.Loop() {
		for _, tx := range []buffer.Transaction{ins, del} {
			tx.BaseVersion = buf.Version()
			c, err := buf.Apply(tx)
			if err != nil {
				b.Fatal(err)
			}
			if err := h.ChangeBuffer(ext.BufferID(1), c); err != nil {
				b.Fatal(err)
			}
		}
	}
}

// 2,000 行の Go のファイルの中ほどの行での 1 文字の挿入と削除。
func BenchmarkChangeBufferSmallFile(b *testing.B) {
	benchInsertDelete(b, strings.Repeat("\tfmt.Println(\"hello\", x, y) // comment <a>\n", 2000), 1000)
}

// 10 MB の 1 行（minify した JSON のようなもの）での 1 文字の挿入と削除。
func BenchmarkChangeBufferLongLine(b *testing.B) {
	benchInsertDelete(b, strings.Repeat(`{"k":"v","n":1},`, 10<<20/16), 0)
}

// 10 万行、約 10 MB のバッファを開く。
func BenchmarkOpenBuffer(b *testing.B) {
	text := strings.Repeat(strings.Repeat("a", 99)+"\n", 100000)
	h := benchHost(b)
	b.ResetTimer()
	id := ext.BufferID(0)
	for b.Loop() {
		id++
		if err := h.OpenBuffer(BufferSnapshot{ID: id, Text: text}); err != nil {
			b.Fatal(err)
		}
		b.StopTimer()
		if err := h.CloseBuffer(id); err != nil {
			b.Fatal(err)
		}
		b.StartTimer()
	}
}
