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
// go-tree-sitter v0.25.0 の Parser.ParseWithOptions は、ParseOptions を大域の表に登録したまま外さない
// （tree-sitter の拡張機能の TestRepeatedParsesKeepHeap の doc）。PR #557 の最初の形は解析のたびに進み具合の関数を渡していて、
// 関数が閉じ込めた document が残り、1.5 MB の Markdown を 200 回開いて閉じると拡張機能の RSS が 578 MB になった（PR #557 の再レビュー）。
//
// req: FR-387
func TestRepeatedParsesKeepHeap(t *testing.T) {
	text := largeMarkdown(1000)
	const n = 200
	limit := int64(20 * len(text)) // 残すと n 倍（200 倍）以上増える
	for _, mode := range []string{"reopen", "edit"} {
		h := connect(t, "")
		h.open(1, "markdown", text)
		h.window(ext.ModeNormal)
		before := heapAlloc()
		for i := range n {
			switch mode {
			case "reopen":
				id := ext.BufferID(i + 2)
				h.open(id, "markdown", text)
				h.notify(ext.MethodBufferClose, ext.BufferCloseParams{Buffer: id})
			case "edit":
				v := ext.Version(i + 1)
				// 1 行目の見出しの後ろに文字を足す。
				e := ext.Edit{Range: ext.Range{Start: ext.Position{Line: 0, Byte: 3}, End: ext.Position{Line: 0, Byte: 3}}, Text: "x"}
				h.notify(ext.MethodBufferChange, ext.BufferChangeParams{Buffer: 1, FromVersion: v, ToVersion: v + 1, Edits: []ext.Edit{e}})
			}
			// 本体の役が記録した一覧は、拡張機能のヒープではないので捨てる。
			h.mu.Lock()
			h.decos, h.virts, h.conceals = nil, nil, nil
			h.mu.Unlock()
		}
		grown := int64(heapAlloc()) - int64(before) //nolint:gosec // ヒープの大きさは int64 に収まる
		t.Logf("%s: heap grew by %d bytes after %d parses of a %d-byte text", mode, grown, n, len(text))
		if grown > limit {
			t.Errorf("%s: heap grew by %d bytes after %d parses of a %d-byte text, want at most %d", mode, grown, n, len(text), limit)
		}
	}
}
