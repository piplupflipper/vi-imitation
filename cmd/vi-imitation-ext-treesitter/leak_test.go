package main

import (
	"runtime"
	"testing"

	"github.com/piplupflipper/vi-imitation/ext"
)

// heapAlloc は、GC の後の Go のヒープの使用量を返す。
func heapAlloc() uint64 {
	runtime.GC()
	runtime.GC()
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	return m.HeapAlloc
}

// TestRepeatedParsesKeepHeap は、バッファを 200 回開いて閉じても、同じバッファを 200 回編集しても（解析 200 回）、
// Go のヒープが全文の大きさの数倍より増えないことを確かめる。
//
// go-tree-sitter v0.25.0 の Parser.ParseWithOptions は、ParseOptions を大域の表（go-pointer の store）に登録したまま外さない
// （parser.go の pointer.Save(options) に対する Unref が無い）。PR #557 の最初の形は、解析の途中で止めるために
// 進み具合の関数を解析のたびに渡していて、関数が閉じ込めた全文が解析のたびに残り、200 回で 151 MB 増えた（PR #557 の再レビュー）。
// いまは止める手段に取り消しの印（Parser.SetCancellationFlag）を使い、ParseOptions を渡さない（document.parse）。
//
// req: FR-387
func TestRepeatedParsesKeepHeap(t *testing.T) {
	text := largeJSON(2000)
	const n = 200
	limit := int64(20 * len(text)) // 残すと n 倍（200 倍）以上増える
	for _, mode := range []string{"reopen", "edit"} {
		conn, got, _, _ := connectWithProgress(t, func(*highlighter) {}, nil)
		if err := conn.Notify(ext.MethodBufferOpen, ext.BufferOpenParams{Buffer: 1, Version: 1, FileType: "json", Text: text}); err != nil {
			t.Fatal(err)
		}
		receive(t, got)
		before := heapAlloc()
		for i := range n {
			switch mode {
			case "reopen":
				id := ext.BufferID(i + 2)
				if err := conn.Notify(ext.MethodBufferOpen, ext.BufferOpenParams{Buffer: id, Version: 1, FileType: "json", Text: text}); err != nil {
					t.Fatal(err)
				}
				receive(t, got)
				if err := conn.Notify(ext.MethodBufferClose, ext.BufferCloseParams{Buffer: id}); err != nil {
					t.Fatal(err)
				}
			case "edit":
				v := ext.Version(i + 1)
				// 1 行目の "[" の後ろに空白を足す。何回足しても JSON の構文は変わらない。
				e := ext.Edit{Range: ext.Range{Start: ext.Position{Line: 0, Byte: 1}, End: ext.Position{Line: 0, Byte: 1}}, Text: " "}
				if err := conn.Notify(ext.MethodBufferChange, ext.BufferChangeParams{Buffer: 1, FromVersion: v, ToVersion: v + 1, Edits: []ext.Edit{e}}); err != nil {
					t.Fatal(err)
				}
				receive(t, got)
			}
		}
		grown := int64(heapAlloc()) - int64(before) //nolint:gosec // ヒープの大きさは int64 に収まる
		t.Logf("%s: heap grew by %d bytes after %d parses of a %d-byte text", mode, grown, n, len(text))
		if grown > limit {
			t.Errorf("%s: heap grew by %d bytes after %d parses of a %d-byte text, want at most %d", mode, grown, n, len(text), limit)
		}
	}
}
