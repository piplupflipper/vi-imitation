package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/piplupflipper/vi-imitation/ext"
	userconfig "github.com/piplupflipper/vi-imitation/internal/config"
	"github.com/piplupflipper/vi-imitation/internal/rpc"
	"github.com/piplupflipper/vi-imitation/internal/ui"
)

const testTimeout = 5 * time.Second

// host は、本体の役である。届いた decoration/set、virtualText/set、message/show を記録する。
type host struct {
	t    testing.TB
	x    *extension
	conn *rpc.Conn

	mu       sync.Mutex
	decos    []ext.DecorationSetParams
	virts    []ext.VirtualTextSetParams
	conceals []ext.ConcealSetParams
	msgs     []ext.MessageShowParams
	progress []ext.ProgressReportParams
	seq      uint64
}

// connect は、実物の文法（EnvTestGrammar。無ければテストを飛ばす）を使う新しい拡張機能を io.Pipe の上で動かし、
// 今の拡張機能 API の版と settings で initialize を済ませた本体の役を返す。
func connect(t testing.TB, settings string) *host {
	t.Helper()
	env, src := realGrammar(t)
	testGrammars(t)
	return connectWith(t, ext.APIVersion, settings, func(x *extension) {
		x.grammarEnv = env
		x.grammarSourceOverride = &src
	})
}

// connectWith は、新しい拡張機能を setup で整えてから io.Pipe の上で動かし、apiVersion と settings で initialize を済ませた本体の役を返す。
func connectWith(t testing.TB, apiVersion, settings string, setup func(*extension)) *host {
	t.Helper()
	x := newExtension()
	if setup != nil {
		setup(x)
	}
	h := &host{t: t, x: x}
	hostR, extW := io.Pipe()
	extR, hostW := io.Pipe()
	served := make(chan error, 1)
	go func() { served <- x.srv.Serve(context.Background(), extR, extW) }()
	h.conn = rpc.NewConn(hostR, hostW, rpc.HandlerFuncs{
		Notification: func(_ context.Context, n *rpc.Notification) {
			h.mu.Lock()
			defer h.mu.Unlock()
			switch n.Method {
			case ext.MethodDecorationSet:
				var p ext.DecorationSetParams
				if err := json.Unmarshal(n.Params, &p); err != nil {
					t.Errorf("decoration/set: %v", err)
				}
				h.decos = append(h.decos, p)
			case ext.MethodVirtualTextSet:
				var p ext.VirtualTextSetParams
				if err := json.Unmarshal(n.Params, &p); err != nil {
					t.Errorf("virtualText/set: %v", err)
				}
				h.virts = append(h.virts, p)
			case ext.MethodConcealSet:
				var p ext.ConcealSetParams
				if err := json.Unmarshal(n.Params, &p); err != nil {
					t.Errorf("conceal/set: %v", err)
				}
				if err := p.Validate(); err != nil {
					t.Errorf("conceal/set: %v", err)
				}
				h.conceals = append(h.conceals, p)
			case ext.MethodMessageShow:
				var p ext.MessageShowParams
				_ = json.Unmarshal(n.Params, &p)
				h.msgs = append(h.msgs, p)
			case ext.MethodProgressReport:
				var p ext.ProgressReportParams
				_ = json.Unmarshal(n.Params, &p)
				h.progress = append(h.progress, p)
			}
		},
	})
	t.Cleanup(func() {
		_ = h.conn.Close()
		select {
		case err := <-served:
			if err != nil {
				t.Errorf("Serve = %v, want nil", err)
			}
		case <-time.After(testTimeout):
			t.Error("Serve did not return after the host closed")
		}
		x.close()
	})
	params := ext.InitializeParams{APIVersion: apiVersion}
	if settings != "" {
		params.Settings = json.RawMessage(settings)
	}
	var res ext.InitializeResult
	if err := h.call(ext.MethodInitialize, params, &res); err != nil {
		t.Fatalf("initialize: %v", err)
	}
	return h
}

func (h *host) call(method string, params, result any) error {
	ctx, cancel := context.WithTimeout(context.Background(), testTimeout)
	defer cancel()
	return h.conn.Call(ctx, method, params, result)
}

// notify は、通知を送り、拡張機能がそれを処理し、結果を送り終えるまで待つ（sync）。
func (h *host) notify(method string, params any) {
	h.t.Helper()
	if err := h.conn.Notify(method, params); err != nil {
		h.t.Fatalf("%s: %v", method, err)
	}
	h.sync()
}

// sync は、拡張機能が受け取った通知を処理し終え、解析の goroutine が結果を送り終え、本体の役がそれを記録し終えるまで待つ。
// ping の応答が届けば前の通知の処理は終わっている。その後に解析の goroutine が手を空けるのを待ち、もう一度 ping を送る。
// 解析の goroutine が書いた通知は、後の ping の応答より前に書かれ、rpc.Conn は届いた順に 1 件ずつハンドラーを呼ぶので、記録も終わっている。
func (h *host) sync() {
	h.t.Helper()
	if err := h.call(ext.MethodPing, nil, nil); err != nil {
		h.t.Fatalf("ping: %v", err)
	}
	deadline := time.Now().Add(testTimeout)
	for !h.x.idle() {
		if time.Now().After(deadline) {
			h.t.Fatal("解析の goroutine が送り終えない")
		}
		time.Sleep(100 * time.Microsecond)
	}
	if err := h.call(ext.MethodPing, nil, nil); err != nil {
		h.t.Fatalf("ping: %v", err)
	}
}

// open は、バージョン番号 1 の buffer/open を送る。
func (h *host) open(id ext.BufferID, fileType, text string) {
	h.t.Helper()
	h.notify(ext.MethodBufferOpen, ext.BufferOpenParams{Buffer: id, FileType: fileType, Version: 1, Text: text})
}

// window は、窓 "client/1" がバッファ 1 を、モード mode で、80 列 40 行で出していることを知らせる。
func (h *host) window(mode ext.Mode) {
	h.t.Helper()
	h.seq++
	h.notify(ext.MethodWindowChange, ext.WindowChangeParams{
		Window: "client/1", Buffer: 1, Top: 0, Bottom: 40, Rows: 40, Columns: 80, Mode: mode, Seq: h.seq,
	})
}

// counts は、届いた decoration/set と virtualText/set の数を返す。
func (h *host) counts() (int, int) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.decos), len(h.virts)
}

// last は、最後に届いた decoration/set と virtualText/set を返す。
func (h *host) last() (ext.DecorationSetParams, ext.VirtualTextSetParams) {
	h.t.Helper()
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.decos) == 0 || len(h.virts) == 0 {
		h.t.Fatal("decoration/set か virtualText/set が届いていない")
	}
	return h.decos[len(h.decos)-1], h.virts[len(h.virts)-1]
}

// TestOpenAndChange は、markdown のバッファを開くと描き、編集のたびに新しいバージョン番号で描き直し、ほかの種類のバッファは描かないことを確かめる。
//
// req: FR-357, FR-358
func TestOpenAndChange(t *testing.T) {
	h := connect(t, "")
	h.open(2, "go", "# not markdown")
	if d, v := h.counts(); d != 0 || v != 0 {
		t.Fatalf("go のバッファに送った: %d, %d", d, v)
	}
	h.open(1, "markdown", "# 見出し\n\n- 項目")
	decs, virts := h.last()
	if decs.Version != 1 || virts.Version != 1 || len(decs.Decorations) == 0 || len(virts.VirtualTexts) == 0 {
		t.Fatalf("開いたときの一覧: %+v %+v", decs, virts)
	}
	h.notify(ext.MethodBufferChange, ext.BufferChangeParams{Buffer: 1, FromVersion: 1, ToVersion: 2, Edits: []ext.Edit{
		{Range: ext.Range{Start: ext.Position{Line: 2, Byte: 0}, End: ext.Position{Line: 2, Byte: 0}}, Text: "## "},
	}})
	decs, virts = h.last()
	if decs.Version != 2 || virts.Version != 2 {
		t.Fatalf("編集の後のバージョン番号 = %d, %d, want 2", decs.Version, virts.Version)
	}
	// "## - 項目" は 2 つ目の見出しになる。
	heads := 0
	for _, v := range virts.VirtualTexts {
		if strings.Contains(v.Chunks[0].Text, "󰲣") {
			heads++
		}
	}
	if heads != 1 {
		t.Errorf("編集で足した見出しのアイコンの数 = %d, want 1: %+v", heads, virts.VirtualTexts)
	}
	// 種類が markdown でなくなったら、描いたものを消す。
	h.notify(ext.MethodBufferOpen, ext.BufferOpenParams{Buffer: 1, FileType: "text", Version: 3, Text: "# a"})
	decs, virts = h.last()
	if decs.Version != 3 || len(decs.Decorations) != 0 || len(virts.VirtualTexts) != 0 {
		t.Errorf("種類が変わった後の一覧: %+v %+v", decs, virts)
	}
}

// TestStyleAPIVersion は、本体の拡張機能 API が 0.33.0 以降なら本体の色の名前で、より古ければ直の色で色を付けることと、
// #548 より前の色の設定（colors）の知らせが、本体の版で変わることを確かめる（initialize の apiVersion からの切り替え）。
//
// req: FR-384
func TestStyleAPIVersion(t *testing.T) {
	for _, tt := range []struct {
		api   string
		named bool
		msg   string
	}{
		{"0.32.0", false, "0.33.0 以降"},
		{ext.APIVersion, true, "本体の設定の colors に markdown.heading1"},
	} {
		h := connectAt(t, tt.api, `{"colors": {"heading1": {"fg": "#ffffff"}}}`)
		h.open(1, "markdown", "# 見出し")
		decs, virts := h.last()
		if len(decs.Decorations) == 0 || len(virts.VirtualTexts) == 0 {
			t.Fatalf("%s: 一覧が空: %+v %+v", tt.api, decs, virts)
		}
		d := decs.Decorations[0]
		c := virts.VirtualTexts[0].Chunks[0]
		if tt.named {
			if d.Style != ui.StyleMarkdownHeading1 || d.Attr != nil || c.Style != ui.StyleMarkdownHeading1 || c.Attr != nil {
				t.Errorf("%s: 見出しの色 = %+v、アイコン = %+v, want 名前だけ", tt.api, d, c)
			}
		} else {
			want := legacyColors[colorHeading1]
			if d.Style != "" || d.Attr == nil || *d.Attr != want || c.Style != "" || c.Attr == nil || *c.Attr != want {
				t.Errorf("%s: 見出しの色 = %+v、アイコン = %+v, want 直の色 %+v", tt.api, d, c, want)
			}
		}
		h.mu.Lock()
		msgs := h.msgs
		h.mu.Unlock()
		if len(msgs) != 1 || !strings.Contains(msgs[0].Text, "extensions.settings.markdown.colors") || !strings.Contains(msgs[0].Text, tt.msg) {
			t.Errorf("%s: 知らせ = %+v, want %q を含む", tt.api, msgs, tt.msg)
		}
	}
}

// TestParseOffLoop は、解析と描画を、ext/server のメッセージを処理する goroutine の外で行うことを確かめる。
// 解析の goroutine の処理を止めている間も、ping に答え、編集を受け取り続ける。止めを外すと、最後の編集の後の全文で描く。
// 窓はインサートモードにしておく（拡張機能 API 0.32.0 以降の本体では、インサートモードの間も打つたびに解析する。#528）。
//
// req: FR-358
func TestParseOffLoop(t *testing.T) {
	env, src := realGrammar(t)
	testGrammars(t)
	release := make(chan struct{})
	var once sync.Once
	h := connectWith(t, ext.APIVersion, "", func(x *extension) {
		x.grammarEnv = env
		x.grammarSourceOverride = &src
		x.processHook = func() { <-release }
	})
	defer once.Do(func() { close(release) })
	if err := h.conn.Notify(ext.MethodBufferOpen, ext.BufferOpenParams{Buffer: 1, FileType: "markdown", Version: 1, Text: "a"}); err != nil {
		t.Fatal(err)
	}
	if err := h.conn.Notify(ext.MethodWindowChange, ext.WindowChangeParams{
		Window: "client/1", Buffer: 1, Bottom: 40, Rows: 40, Columns: 80, Mode: ext.ModeInsert, Seq: 1,
	}); err != nil {
		t.Fatal(err)
	}
	for v := ext.Version(1); v < 20; v++ {
		if err := h.conn.Notify(ext.MethodBufferChange, ext.BufferChangeParams{Buffer: 1, FromVersion: v, ToVersion: v + 1, Edits: []ext.Edit{
			{Range: ext.Range{Start: ext.Position{Line: 0, Byte: 0}, End: ext.Position{Line: 0, Byte: 0}}, Text: "#"},
		}}); err != nil {
			t.Fatal(err)
		}
		if err := h.call(ext.MethodPing, nil, nil); err != nil {
			t.Fatalf("解析の goroutine を止めている間に ping に答えない: %v", err)
		}
	}
	if d, v := h.counts(); d != 0 || v != 0 {
		t.Fatalf("止めている間に送った: %d, %d", d, v)
	}
	once.Do(func() { close(release) })
	h.sync()
	if decs, _ := h.last(); decs.Version != 20 {
		t.Errorf("止めを外した後の一覧のバージョン番号 = %d, want 20", decs.Version)
	}
}

// TestTooLarge は、上限（maxBytes、maxLineBytes）を超えるバッファを描かずに素のまま見せ、バッファごとに 1 回だけ知らせることと、
// 編集で上限に収まったら描くことを確かめる。
//
// req: FR-377
func TestTooLarge(t *testing.T) {
	h := connect(t, `{"maxLineBytes": 10, "maxBytes": 100}`)
	h.open(1, "markdown", "# 0123456789")
	h.notify(ext.MethodBufferChange, ext.BufferChangeParams{Buffer: 1, FromVersion: 1, ToVersion: 2, Edits: []ext.Edit{
		{Range: ext.Range{Start: ext.Position{Line: 0, Byte: 2}, End: ext.Position{Line: 0, Byte: 3}}, Text: "a"},
	}})
	h.open(2, "markdown", strings.Repeat("- a\n", 30))
	h.open(3, "markdown", "# ok")
	h.mu.Lock()
	var texts []string
	for _, m := range h.msgs {
		texts = append(texts, m.Text)
	}
	drawn := map[ext.BufferID]bool{}
	for _, d := range h.decos {
		drawn[d.Buffer] = drawn[d.Buffer] || len(d.Decorations) > 0
	}
	h.mu.Unlock()
	if len(texts) != 2 || !strings.Contains(texts[0], "maxLineBytes") || !strings.Contains(texts[1], "maxBytes") {
		t.Errorf("知らせ = %q, want バッファ 1 と 2 に 1 回ずつ", texts)
	}
	if drawn[1] || drawn[2] || !drawn[3] {
		t.Errorf("描いたバッファ = %v, want 3 だけ", drawn)
	}
	// 行を短くすると描く。
	h.notify(ext.MethodBufferChange, ext.BufferChangeParams{Buffer: 1, FromVersion: 2, ToVersion: 3, Edits: []ext.Edit{
		{Range: ext.Range{Start: ext.Position{Line: 0, Byte: 4}, End: ext.Position{Line: 0, Byte: 12}}},
	}})
	if decs, _ := h.last(); decs.Buffer != 1 || len(decs.Decorations) == 0 {
		t.Errorf("上限に収まった後の一覧: %+v", decs)
	}
}

// connectAt は、connect と同じく実物の文法を使う拡張機能を、拡張機能 API の版 apiVersion の本体の役と繋ぐ。
func connectAt(t testing.TB, apiVersion, settings string) *host {
	t.Helper()
	env, src := realGrammar(t)
	testGrammars(t)
	return connectWith(t, apiVersion, settings, func(x *extension) {
		x.grammarEnv = env
		x.grammarSourceOverride = &src
	})
}

// TestInsertModeHide は、一覧ごとにインサートモードの窓で描かないと指定できる本体（拡張機能 API 0.32.0 以降）では、
// 3 つの一覧に hideModes の insert を付けて送り、窓がインサートモードに入っても抜けても送り直さず、
// インサートモードの間も編集のたびに解析し直して送ることを確かめる。
//
// req: FR-361
func TestInsertModeHide(t *testing.T) {
	h := connect(t, "")
	h.open(1, "markdown", "# 見出し **b**")
	h.window(ext.ModeNormal)
	marked := func(what string) {
		t.Helper()
		decs, virts := h.last()
		c := h.lastConceals()
		for _, ms := range [][]ext.Mode{decs.HideModes, virts.HideModes, c.HideModes} {
			if !slices.Equal(ms, []ext.Mode{ext.ModeInsert}) {
				t.Errorf("%s: hideModes = %v, want [insert]", what, ms)
			}
		}
		if len(decs.Decorations) == 0 || len(virts.VirtualTexts) == 0 || len(c.Conceals) == 0 {
			t.Errorf("%s: 空の一覧を送った: %+v %+v %+v", what, decs, virts, c)
		}
	}
	marked("開いたとき")
	d0, v0 := h.counts()
	h.window(ext.ModeInsert)
	if d, v := h.counts(); d != d0 || v != v0 {
		t.Fatalf("インサートモードに入っただけで送った: %d, %d", d-d0, v-v0)
	}
	h.notify(ext.MethodBufferChange, ext.BufferChangeParams{Buffer: 1, FromVersion: 1, ToVersion: 2, Edits: []ext.Edit{
		{Range: ext.Range{Start: ext.Position{Line: 0, Byte: 1}, End: ext.Position{Line: 0, Byte: 1}}, Text: "#"},
	}})
	decs, virts := h.last()
	if d, _ := h.counts(); d != d0+1 || decs.Version != 2 || virts.Version != 2 || h.lastConceals().Version != 2 {
		t.Fatalf("インサートモードの間の編集で送らない: %d 回、版 %d", d-d0, decs.Version)
	}
	marked("インサートモードの間の編集")
	if !strings.Contains(virts.VirtualTexts[0].Chunks[0].Text, "󰲣") {
		t.Errorf("インサートモードの間の編集（## にした）が描画に入っていない: %+v", virts.VirtualTexts)
	}
	d1, v1 := h.counts()
	h.window(ext.ModeNormal)
	if d, v := h.counts(); d != d1 || v != v1 {
		t.Errorf("インサートモードを抜けただけで送った: %d, %d", d-d1, v-v1)
	}
}

// connectDefer は、connect と同じく実物の文法を使う拡張機能を、インサートモードの間の計算をまとめるしきい値 slow と、
// 打鍵が止まったとみなす間 quiet で繋ぐ。
func connectDefer(t *testing.T, slow, quiet time.Duration) *host {
	t.Helper()
	env, src := realGrammar(t)
	testGrammars(t)
	return connectWith(t, ext.APIVersion, "", func(x *extension) {
		x.grammarEnv = env
		x.grammarSourceOverride = &src
		x.slowCost, x.typingQuiet = slow, quiet
	})
}

// typeAt は、バッファ 1 の 0 行目の 1 バイト目に text を挿入する、版 from から from+1 への buffer/change を送る。
func (h *host) typeAt(from ext.Version, text string) {
	h.t.Helper()
	at := ext.Position{Line: 0, Byte: 1}
	h.notify(ext.MethodBufferChange, ext.BufferChangeParams{Buffer: 1, FromVersion: from, ToVersion: from + 1, Edits: []ext.Edit{
		{Range: ext.Range{Start: at, End: at}, Text: text},
	}})
}

// TestInsertModeDefer は、直前の 2 回の増分の解析と描画がしきい値以上の文書では、インサートモードの間の編集の解析と描画を遅らせ、
// インサートモードを抜けたときに、遅らせた編集をまとめた 1 回の描画を送ることを確かめる（FR-386）。
// しきい値を 1 ns にして、どの文書も遅い文書として扱わせ、打鍵が止まったとみなす間は、テストの間に来ないほど長くする。
// 2 回測るまでは遅い文書とみなさないことと、遅らせた計算の無いときにインサートモードを抜けても送らないことも見る。
//
// req: FR-386
func TestInsertModeDefer(t *testing.T) {
	h := connectDefer(t, time.Nanosecond, time.Hour)
	h.open(1, "markdown", "# 見出し **b**")
	h.window(ext.ModeInsert)
	// 全文からの解析は数えないので、初めの 2 回のインサートモードの間の編集は、これまでどおり打つたびに送る。
	for v := ext.Version(1); v <= 2; v++ {
		d0, _ := h.counts()
		h.typeAt(v, "#")
		if d, _ := h.counts(); d != d0+1 {
			t.Fatalf("測る前の %d 回目の編集で送った数 = %d, want 1", v, d-d0)
		}
	}
	d0, v0 := h.counts()
	h.typeAt(3, "x")
	h.typeAt(4, "y")
	if d, v := h.counts(); d != d0 || v != v0 {
		t.Fatalf("遅い文書のインサートモードの間の編集で送った: %d, %d", d-d0, v-v0)
	}
	h.window(ext.ModeNormal)
	decs, virts := h.last()
	if d, _ := h.counts(); d != d0+1 || decs.Version != 5 || virts.Version != 5 || h.lastConceals().Version != 5 {
		t.Fatalf("インサートモードを抜けたときに送った数 = %d、版 %d, want 1、5", d-d0, decs.Version)
	}
	// "#yx## 見出し" は見出しでなくなる。
	for _, v := range virts.VirtualTexts {
		if strings.Contains(v.Chunks[0].Text, "󰲣") {
			t.Errorf("遅らせた編集が描画に入っていない: %+v", virts.VirtualTexts)
		}
	}
	// 遅らせた計算が無ければ、インサートモードに入っても抜けても送らない。
	d1, v1 := h.counts()
	h.window(ext.ModeInsert)
	h.window(ext.ModeNormal)
	if d, v := h.counts(); d != d1 || v != v1 {
		t.Errorf("遅らせた計算が無いのに、インサートモードの出入りで送った: %d, %d", d-d1, v-v1)
	}
	// ノーマルモードの編集は遅らせない。
	h.typeAt(5, "z")
	if d, _ := h.counts(); d != d1+1 {
		t.Errorf("ノーマルモードの編集で送った数 = %d, want 1", d-d1)
	}
}

// TestInsertModeDeferQuiet は、遅らせた計算を、インサートモードのまま、最後の編集から打鍵が止まったとみなす間が過ぎたら行うことを確かめる（FR-386）。
//
// req: FR-386
func TestInsertModeDeferQuiet(t *testing.T) {
	h := connectDefer(t, time.Nanosecond, 200*time.Millisecond)
	h.open(1, "markdown", "# 見出し **b**")
	h.window(ext.ModeInsert)
	h.typeAt(1, "#")
	h.typeAt(2, "#")
	d0, _ := h.counts()
	start := time.Now()
	h.typeAt(3, "x")
	h.typeAt(4, "y")
	if d, _ := h.counts(); d != d0 && time.Since(start) < 200*time.Millisecond {
		t.Fatalf("打鍵が止まる前に送った: %d", d-d0)
	}
	deadline := time.Now().Add(testTimeout)
	for {
		if d, _ := h.counts(); d > d0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("打鍵が止まっても送らない")
		}
		time.Sleep(10 * time.Millisecond)
	}
	h.sync()
	if decs, _ := h.last(); decs.Version != 5 {
		t.Errorf("打鍵が止まった後の一覧の版 = %d, want 5", decs.Version)
	}
	if d, _ := h.counts(); d != d0+1 {
		t.Errorf("打鍵が止まった後に送った数 = %d, want 1", d-d0)
	}
}

// TestInsertMode は、一覧ごとにインサートモードの窓で描かないと指定できない本体（拡張機能 API 0.32.0 より前）では、
// バッファを出している窓がインサートモードの間は描いたものを消し、抜けたら描き直すことと、インサートモードの間の編集では送らないことを確かめる。
//
// req: FR-361
func TestInsertMode(t *testing.T) {
	h := connectAt(t, "0.31.0", "")
	h.open(1, "markdown", "# 見出し")
	h.window(ext.ModeNormal)
	d0, v0 := h.counts()
	h.window(ext.ModeInsert)
	decs, virts := h.last()
	if len(decs.Decorations) != 0 || len(virts.VirtualTexts) != 0 {
		t.Fatalf("インサートモードで消さない: %+v %+v", decs, virts)
	}
	d1, v1 := h.counts()
	if d1 != d0+1 || v1 != v0+1 {
		t.Fatalf("インサートモードに入ったときに送った数 = %d, %d, want 1, 1", d1-d0, v1-v0)
	}
	h.notify(ext.MethodBufferChange, ext.BufferChangeParams{Buffer: 1, FromVersion: 1, ToVersion: 2, Edits: []ext.Edit{
		{Range: ext.Range{Start: ext.Position{Line: 0, Byte: 1}, End: ext.Position{Line: 0, Byte: 1}}, Text: "#"},
	}})
	if d, v := h.counts(); d != d1 || v != v1 {
		t.Fatalf("インサートモードの間の編集で送った")
	}
	h.window(ext.ModeNormal)
	decs, virts = h.last()
	if decs.Version != 2 || len(decs.Decorations) == 0 || len(virts.VirtualTexts) == 0 {
		t.Fatalf("ノーマルモードに戻っても描かない: %+v %+v", decs, virts)
	}
	if !strings.Contains(virts.VirtualTexts[0].Chunks[0].Text, "󰲣") {
		t.Errorf("インサートモードの間の編集（## にした）が描画に入っていない: %+v", virts.VirtualTexts)
	}
	if decs.HideModes != nil || virts.HideModes != nil {
		t.Errorf("古い本体に hideModes を付けた: %v %v", decs.HideModes, virts.HideModes)
	}
	// カーソルが動いただけの知らせでは描き直さない。
	d2, v2 := h.counts()
	h.seq++
	h.notify(ext.MethodWindowChange, ext.WindowChangeParams{
		Window: "client/1", Buffer: 1, Top: 0, Bottom: 40, Rows: 40, Columns: 80, Mode: ext.ModeNormal, Seq: h.seq,
		Cursor: ext.Position{Line: 0, Byte: 3},
	})
	if d, v := h.counts(); d != d2 || v != v2 {
		t.Errorf("カーソルが動いただけで描き直した")
	}
}

// TestTwoWindows は、古い本体（拡張機能 API 0.32.0 より前）では、同じバッファを 2 つの窓が出していて、片方だけがインサートモードのときは
// 描かないことと、窓が閉じたら描き直すことを確かめる。新しい本体では、片方がインサートモードでも描いたまま送る
// （インサートモードの窓でだけ本体が描かない）。
//
// req: FR-366
func TestTwoWindows(t *testing.T) {
	for _, tt := range []struct {
		api  string
		hide bool
	}{{"0.31.0", false}, {ext.APIVersion, true}} {
		h := connectAt(t, tt.api, "")
		h.open(1, "markdown", "# 見出し")
		h.window(ext.ModeNormal)
		h.seq++
		h.notify(ext.MethodWindowChange, ext.WindowChangeParams{Window: "client/2", Buffer: 1, Bottom: 10, Rows: 10, Columns: 40, Mode: ext.ModeInsert, Seq: h.seq})
		if decs, _ := h.last(); (len(decs.Decorations) != 0) != tt.hide {
			t.Fatalf("API %s: 片方の窓がインサートモードのときに描いた = %v, want %v", tt.api, len(decs.Decorations) != 0, tt.hide)
		}
		h.seq++
		h.notify(ext.MethodWindowChange, ext.WindowChangeParams{Window: "client/2", Closed: true, Seq: h.seq})
		if decs, _ := h.last(); len(decs.Decorations) == 0 {
			t.Fatalf("API %s: インサートモードの窓が閉じても描かない", tt.api)
		}
	}
}

// TestScrollRange は、窓に見えている行の範囲の周りだけを描き、スクロールして描いた範囲の端に近づいたら描き直すことを確かめる。
//
// req: FR-360
func TestScrollRange(t *testing.T) {
	h := connect(t, "")
	var b strings.Builder
	for i := range 2000 {
		if i > 0 {
			b.WriteString("\n")
		}
		b.WriteString("- 項目")
	}
	h.open(1, "markdown", b.String())
	scroll := func(top int) {
		h.seq++
		h.notify(ext.MethodWindowChange, ext.WindowChangeParams{Window: "client/1", Buffer: 1, Top: top, Bottom: top + 40, Rows: 40, Columns: 80, Mode: ext.ModeNormal, Seq: h.seq})
	}
	lines := func() (lo, hi int) {
		_, virts := h.last()
		lo, hi = 1<<30, -1
		for _, v := range virts.VirtualTexts {
			lo, hi = min(lo, v.Position.Line), max(hi, v.Position.Line)
		}
		return lo, hi
	}
	scroll(1000)
	lo, hi := lines()
	if lo > 1000-rangeMargin || hi < 1040+rangeMargin-1 || hi-lo > 1000 {
		t.Fatalf("描いた行 = %d〜%d, want 窓の 1000〜1039 の上と下に %d 行以上", lo, hi, rangeMargin)
	}
	_, n := h.counts()
	scroll(1010)
	if _, m := h.counts(); m != n {
		t.Errorf("描いた範囲の中のスクロールで描き直した")
	}
	scroll(1500)
	if lo, hi := lines(); lo > 1500 || hi < 1539 {
		t.Errorf("スクロールした後に描いた行 = %d〜%d, want 1500〜1539 を含む", lo, hi)
	}
}

// TestToggle は、コマンド markdown.render.toggle で描画を切り替えることと、設定の enabled が false なら描かずに始めることを確かめる。
//
// req: FR-362, FR-365
func TestToggle(t *testing.T) {
	for _, tt := range []struct {
		settings string
		first    bool
	}{{"", true}, {`{"enabled": false}`, false}} {
		h := connect(t, tt.settings)
		h.open(1, "markdown", "# 見出し")
		drawn := func() bool {
			h.mu.Lock()
			defer h.mu.Unlock()
			return len(h.decos) > 0 && len(h.decos[len(h.decos)-1].Decorations) > 0
		}
		for i, want := range []bool{tt.first, !tt.first, tt.first} {
			if i > 0 {
				var res ext.CommandExecuteResult
				if err := h.call(ext.MethodCommandExecute, ext.CommandExecuteParams{ID: toggleCommand, Buffer: 1, Version: 1}, &res); err != nil || !res.OK {
					t.Fatalf("command/execute: %v %+v", err, res)
				}
				h.sync()
			}
			if got := drawn(); got != want {
				t.Errorf("設定 %q の %d 回目: 描いた = %v, want %v", tt.settings, i, got, want)
			}
		}
	}
}

// TestSettingsProblems は、設定の誤りを最初の buffer/open で 1 回だけ知らせ、誤りの無い項目は使うことを確かめる。
//
// req: FR-365
func TestSettingsProblems(t *testing.T) {
	h := connect(t, `{"bullet": {"icons": ["●●"]}, "dash": {"icon": "━━"}, "quote": {"icon": "┃"}, "colors": {"dash": {"fg": "#ff0000"}}}`)
	h.open(1, "markdown", "- a")
	h.open(2, "markdown", "- b")
	h.mu.Lock()
	msgs := h.msgs
	h.mu.Unlock()
	if len(msgs) != 1 || !strings.Contains(msgs[0].Text, "bullet.icons") || !strings.Contains(msgs[0].Text, "ほか 2 件") {
		t.Errorf("知らせ = %+v", msgs)
	}
	if h.x.cfg.quoteIcon != "┃" {
		t.Errorf("誤りの無い項目を使わない: %q", h.x.cfg.quoteIcon)
	}
}

// lastConceals は、最後に届いた conceal/set を返す。届いていなければ失敗にする。
func (h *host) lastConceals() ext.ConcealSetParams {
	h.t.Helper()
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.conceals) == 0 {
		h.t.Fatal("conceal/set が届いていない")
	}
	return h.conceals[len(h.conceals)-1]
}

// TestConcealLifecycle は、隠す範囲の一覧を、描くたびに装飾と同じバージョン番号で送り、インサートモードの間（古い本体のとき）と、
// 描画を切り替えで止めている間と、大きさの上限を超えたバッファでは空にすることを確かめる。
// 新しい本体（拡張機能 API 0.32.0 以降）では、インサートモードの間も空にしない（TestInsertModeHide）。
//
// req: FR-378, FR-381
func TestConcealLifecycle(t *testing.T) {
	h := connectAt(t, "0.31.0", `{"maxLineBytes": 40}`)
	h.open(1, "markdown", "a **b** [c](http://d)")
	h.window(ext.ModeNormal)
	hidden := func() string {
		t.Helper()
		c := h.lastConceals()
		decs, _ := h.last()
		if c.Version != decs.Version {
			t.Errorf("conceal/set の版 %d が decoration/set の版 %d と違う", c.Version, decs.Version)
		}
		var b strings.Builder
		for _, r := range c.Conceals {
			fmt.Fprintf(&b, "%d:%d-%d ", r.Range.Start.Line, r.Range.Start.Byte, r.Range.End.Byte)
		}
		return strings.TrimSpace(b.String())
	}
	const all = "0:2-3 0:3-4 0:5-6 0:6-7 0:8-9 0:10-11 0:11-12 0:12-20 0:20-21"
	if got := hidden(); got != all {
		t.Fatalf("隠す範囲 = %q, want %q", got, all)
	}
	h.window(ext.ModeInsert)
	if got := hidden(); got != "" {
		t.Errorf("インサートモードで隠す範囲 = %q, want 空", got)
	}
	h.window(ext.ModeNormal)
	if got := hidden(); got != all {
		t.Errorf("ノーマルモードに戻った後の隠す範囲 = %q, want %q", got, all)
	}
	var res ext.CommandExecuteResult
	if err := h.call(ext.MethodCommandExecute, ext.CommandExecuteParams{ID: toggleCommand, Buffer: 1, Version: 1}, &res); err != nil || !res.OK {
		t.Fatalf("command/execute: %v %+v", err, res)
	}
	h.sync()
	if got := hidden(); got != "" {
		t.Errorf("描画を止めた後の隠す範囲 = %q, want 空", got)
	}
	if err := h.call(ext.MethodCommandExecute, ext.CommandExecuteParams{ID: toggleCommand, Buffer: 1, Version: 1}, &res); err != nil || !res.OK {
		t.Fatalf("command/execute: %v %+v", err, res)
	}
	h.sync()
	// 行を上限より長くすると、隠す範囲も消す。
	h.notify(ext.MethodBufferChange, ext.BufferChangeParams{Buffer: 1, FromVersion: 1, ToVersion: 2, Edits: []ext.Edit{
		{Range: ext.Range{Start: ext.Position{Line: 0, Byte: 0}, End: ext.Position{Line: 0, Byte: 0}}, Text: strings.Repeat("x", 30)},
	}})
	if got := hidden(); got != "" {
		t.Errorf("上限を超えた後の隠す範囲 = %q, want 空", got)
	}
}

// TestConcealOldHost は、範囲を隠せない本体（拡張機能 API 0.31.0 より前）には conceal/set を送らず、
// リンクのアイコンも出さずに、段階 1 と同じく色と飾りだけで描くことを確かめる。
//
// req: FR-381
func TestConcealOldHost(t *testing.T) {
	env, src := realGrammar(t)
	testGrammars(t)
	h := connectWith(t, "0.30.0", "", func(x *extension) {
		x.grammarEnv = env
		x.grammarSourceOverride = &src
	})
	h.open(1, "markdown", "# a **b** [c](http://d)")
	h.window(ext.ModeNormal)
	decs, virts := h.last()
	if len(decs.Decorations) == 0 {
		t.Fatal("描かない")
	}
	for _, v := range virts.VirtualTexts {
		if v.Placement == ext.VirtualTextInline {
			t.Errorf("古い本体にアイコンを出した: %+v", v)
		}
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.conceals) != 0 {
		t.Errorf("古い本体に conceal/set を送った: %+v", h.conceals)
	}
}

// TestOldHost は、拡張機能 API が古い本体には送らず、1 回だけ知らせることを確かめる。
func TestOldHost(t *testing.T) {
	// 古い本体では文法を用意しないので、実物の文法は要らない。
	h := connectWith(t, "0.18.0", "", nil)
	h.open(1, "markdown", "# a")
	h.open(2, "markdown", "# b")
	if d, v := h.counts(); d != 0 || v != 0 {
		t.Errorf("古い本体に送った: %d, %d", d, v)
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.msgs) != 1 {
		t.Errorf("知らせ = %+v", h.msgs)
	}
}

// TestConfigExample は、設定の例（config.example.jsonc）の extensions.settings.markdown を誤り無く読めることを確かめる。
//
// req: FR-365
func TestConfigExample(t *testing.T) {
	data, err := os.ReadFile("../../config.example.jsonc")
	if err != nil {
		t.Fatal(err)
	}
	ucfg, errs := userconfig.Parse("config.example.jsonc", data)
	if len(errs) != 0 {
		t.Fatalf("設定の例の誤り: %v", errs)
	}
	raw, ok := ucfg.ExtensionSettings["markdown"]
	if !ok {
		t.Fatal("設定の例に extensions.settings.markdown が無い")
	}
	if _, problems := parseSettings(raw, true); len(problems) > 0 {
		t.Errorf("設定の例の誤り: %v", problems)
	}
}
