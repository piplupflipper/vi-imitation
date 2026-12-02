package exthost

import (
	"encoding/json"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/internal/buffer"
)

// 拡張機能が読める 1 件の上限を超えるバッファを、拡張機能へ送らない取り決め（基本設計 5.3。#385）を確かめる。
// 64 MiB を超えるバッファを作らないように、上限を fakeSmallLimit に下げた拡張機能（modeSmallLimit）と、
// 同じ値の Config.MaxBufferMessageBytes の Host で試す。

// smallLimitSpec は、上限を fakeSmallLimit に下げた拡張機能 x の定義である。
func smallLimitSpec(t *testing.T) Spec {
	t.Helper()
	return fakeSpec(t, "x", modeSmallLimit, "")
}

// 前提: 拡張機能が読めない大きさの buffer/open を送ると、拡張機能は起動し直すたびに同じ全文で終わり、無効になる（#385 の再現）。
// Host の上限を拡張機能の上限より大きくして、直す前の振る舞いを再現する。
func TestLargeBufferDisablesExtensionWhenSent(t *testing.T) {
	hs := newHarness(t, []Spec{smallLimitSpec(t)}, func(c *Config) { c.MaxBufferMessageBytes = 16 * fakeSmallLimit }, true)
	if err := hs.h.OpenBuffer(BufferSnapshot{ID: 1, Text: strings.Repeat("0123456789\n", 2*fakeSmallLimit/11)}); err != nil {
		t.Fatal(err)
	}
	hs.h.Activate(ext.ActivationTextObject, "x.obj")
	hs.waitState("x", StateDisabled)
	hs.waitLog("exceeds limit")
}

// 上限を超える buffer/open を送らないので、64 MiB を超えるファイルを開いても拡張機能は無効にならない（#385 の受入条件）。
// 開いたとき、稼働中になったとき、再起動した後の送り直しのどれでも送らない。
//
// req: FR-345
func TestLargeBufferNotSent(t *testing.T) {
	hs := newHarness(t, []Spec{smallLimitSpec(t)}, func(c *Config) { c.MaxBufferMessageBytes = fakeSmallLimit }, true)
	from := hs.mark()

	big := strings.Repeat("0123456789\n", 2*fakeSmallLimit/11)
	// 起動の前に開いた大きなバッファは、稼働中になっても送らない。
	if err := hs.h.OpenBuffer(BufferSnapshot{ID: 2, Text: big}); err != nil {
		t.Fatal(err)
	}
	hs.h.Activate(ext.ActivationTextObject, "x.obj")
	hs.waitState("x", StateRunning)
	// 稼働中の拡張機能へも、大きなバッファの buffer/open は送らない。
	if err := hs.h.OpenBuffer(BufferSnapshot{ID: 3, Text: big}); err != nil {
		t.Fatal(err)
	}
	if err := hs.h.OpenBuffer(BufferSnapshot{ID: 1, Text: "abc"}); err != nil {
		t.Fatal(err)
	}
	for id, want := range map[ext.BufferID]WithheldReason{1: NotWithheld, 2: WithheldTooLarge, 3: WithheldTooLarge, 9: NotWithheld} {
		if got := hs.h.WithheldReason(id); got != want {
			t.Errorf("WithheldReason(%d) = %v, want %v", id, got, want)
		}
	}
	s := hs.fakeState()
	if want := map[ext.BufferID]fakeBuffer{1: {Text: "abc"}}; !mapsEqual(s.Buffers, want) {
		t.Fatalf("extension buffers = %v, want %v", s.Buffers, want)
	}

	// 送っていた拡張機能を終わらせて再起動させても、大きなバッファは送り直さない。
	if _, err := hs.h.Send("x", methodExit, nil, SendOptions{}); err != nil {
		t.Fatal(err)
	}
	hs.waitState("x", StateRestartWait)
	hs.waitState("x", StateRunning)
	s = hs.fakeState()
	if want := map[ext.BufferID]fakeBuffer{1: {Text: "abc"}}; !mapsEqual(s.Buffers, want) {
		t.Fatalf("extension buffers after restart = %v, want %v", s.Buffers, want)
	}
	// 失敗は test/exit で終わらせた 1 回だけで、無効にならない。
	want := []State{StateStarting, StateRunning, StateRestartWait, StateStarting, StateRunning}
	if got := hs.statesSince(from, "x"); !slices.Equal(got, want) {
		t.Fatalf("states = %v, want %v", got, want)
	}
	if strings.Contains(hs.log.String(), "exceeds limit") {
		t.Fatalf("extension read a message over its limit:\n%s", hs.log.String())
	}
}

// mapsEqual は、拡張機能の複製の一覧が同じかを返す。
func mapsEqual(a, b map[ext.BufferID]fakeBuffer) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if w, ok := b[k]; !ok || w != v {
			return false
		}
	}
	return true
}

// 開いた後に編集で上限を超えたら buffer/close、上限に収まったら buffer/open で全文を送る。
// 差分の buffer/change が上限を超える変更は、上限に収まる全文を buffer/open で送る。
// 送っていない間のパスと finalNewline の変更、保存は送らず、長いパスで上限を超えたら buffer/close を送る。
//
// req: FR-345
func TestLargeBufferTransitions(t *testing.T) {
	spec := smallLimitSpec(t)
	spec.Manifest.SaveHook = true
	hs := newHarness(t, []Spec{spec}, func(c *Config) { c.MaxBufferMessageBytes = fakeSmallLimit }, true)
	hs.h.Activate(ext.ActivationTextObject, "x.obj")
	hs.waitState("x", StateRunning)

	pos := func(l, by int) buffer.Position { return buffer.Position{Line: l, Byte: by} }
	ins := func(at buffer.Position, text string) buffer.Edit {
		return buffer.Edit{Range: buffer.Range{Start: at, End: at}, Text: text}
	}
	b := buffer.New("abc")
	apply := func(edits ...buffer.Edit) {
		t.Helper()
		c, err := b.Apply(buffer.Transaction{BaseVersion: b.Version(), Edits: edits})
		if err != nil {
			t.Fatal(err)
		}
		if err := hs.h.ChangeBuffer(1, c); err != nil {
			t.Fatal(err)
		}
	}
	undo := func() {
		t.Helper()
		c, ok := b.Undo()
		if !ok {
			t.Fatal("Undo failed")
		}
		if err := hs.h.ChangeBuffer(1, c); err != nil {
			t.Fatal(err)
		}
	}
	if err := hs.h.OpenBuffer(snapshot(1, "", b)); err != nil {
		t.Fatal(err)
	}
	half := strings.Repeat("x", fakeSmallLimit*5/8)
	apply(ins(pos(0, 3), half)) // v1: 上限に収まる → 差分
	apply(ins(pos(0, 0), half)) // v2: 上限を超えた → close
	if got := hs.h.WithheldReason(1); got != WithheldTooLarge {
		t.Fatalf("WithheldReason after growing = %v, want WithheldTooLarge", got)
	}
	apply(ins(pos(0, 0), "y")) // v3: 超えたまま → 送らない
	// 送っていない間の、パスと finalNewline の変更、保存は送らない。
	if err := hs.h.UpdateBuffer(1, "/w/a.txt", "text"); err != nil {
		t.Fatal(err)
	}
	if err := hs.h.SetFinalNewline(1, false); err != nil {
		t.Fatal(err)
	}
	if err := hs.h.DidSave(ext.BufferDidSaveParams{Buffer: 1, Version: ext.Version(b.Version()), Path: "/w/a.txt"}); err != nil {
		t.Fatal(err)
	}
	undo() // v4: "y" を消す。まだ超えている → 送らない
	undo() // v5: 2 つ目の half を消した → 上限に収まった → 全文
	// v6: 上限を超える貼り付けを同じトランザクションで消して "!" を足す。前後とも収まるが、差分が上限を超えるので全文。
	big := strings.Repeat("z", fakeSmallLimit)
	apply(ins(pos(0, 0), big), buffer.Edit{Range: buffer.Range{Start: pos(0, 0), End: pos(0, len(big))}}, ins(pos(0, 0), "!"))
	apply(ins(pos(0, 0), "?")) // v7: 小さな変更 → 差分

	// 上限の近くのバッファは、長いパスで buffer/open が上限を超えたら close、短いパスに戻したら全文を送る。
	near := strings.Repeat("n", fakeSmallLimit-openMessageOverhead-40)
	if err := hs.h.OpenBuffer(BufferSnapshot{ID: 4, Text: near}); err != nil {
		t.Fatal(err)
	}
	if err := hs.h.UpdateBuffer(4, "/"+strings.Repeat("p", 100), ""); err != nil {
		t.Fatal(err)
	}
	if err := hs.h.UpdateBuffer(4, "/q", ""); err != nil {
		t.Fatal(err)
	}

	s := hs.fakeState()
	if got, want := s.Buffers[1], (fakeBuffer{Version: ext.Version(b.Version()), Text: b.Text()}); got != want {
		t.Fatalf("replica of buffer 1 = %d bytes at v%d, want %d bytes at v%d", len(got.Text), got.Version, len(want.Text), want.Version)
	}
	if fn := s.FinalNewline[1]; fn == nil || *fn {
		t.Errorf("finalNewline = %v, want false (changed while withheld)", fn)
	}
	wantMsgs := []string{
		"open:1:0", "change:1:0->1", "close:1", "open:1:5", "open:1:6", "change:1:6->7",
		"open:4:0", "close:4", "open:4:0",
	}
	if msgs := bufferMessages(s.Log); !slices.Equal(msgs, wantMsgs) {
		t.Fatalf("buffer messages = %v, want %v", msgs, wantMsgs)
	}
	if st := hs.statesSince(0, "x"); slices.Contains(st, StateRestartWait) || slices.Contains(st, StateDisabled) {
		t.Fatalf("extension failed: states %v\n%s", st, hs.log.String())
	}
}

// 上限を超えるバッファへの buffer/resync（buffer/close と行き違ったもの）には応じない。
//
// req: FR-345
func TestLargeBufferIgnoresResync(t *testing.T) {
	hs := newHarness(t, []Spec{smallLimitSpec(t)}, func(c *Config) { c.MaxBufferMessageBytes = fakeSmallLimit }, true)
	if err := hs.h.OpenBuffer(BufferSnapshot{ID: 3, Text: strings.Repeat("a", fakeSmallLimit)}); err != nil {
		t.Fatal(err)
	}
	hs.h.Activate(ext.ActivationTextObject, "x.obj")
	hs.waitState("x", StateRunning)
	e, r := runOf(hs.h, "x")
	hs.h.resync(e, r, ext.BufferResyncParams{Buffer: 3})
	if s := hs.fakeState(); len(s.Buffers) != 0 || len(bufferMessages(s.Log)) != 0 {
		t.Fatalf("extension state after resync of withheld buffer: %v %v", s.Buffers, s.Log)
	}
}

// jsonEscapedLen は、正しい UTF-8 の文字列で json.Marshal の結果の長さ（引用符を除く）と一致する。
func TestJSONEscapedLen(t *testing.T) {
	cases := []string{
		"", "abc", "\"\\/", "\b\f\n\r\t", "<>&", "\x00\x01\x1f\x7f", "é日本🙂",
		// U+2028 と U+2029 は 16 進で逃がした 6 バイトになる。前後の U+2027 と U+202A は 3 バイトのまま。
		"\xe2\x80\xa8\xe2\x80\xa9", "a\xe2\x80\xa8b\xe2\x80\xa9c", "\xe2\x80\xa7\xe2\x80\xaa",
	}
	var all strings.Builder
	for c := range 0x80 {
		all.WriteByte(byte(c))
	}
	cases = append(cases, all.String())
	rng := rand.New(rand.NewPCG(385, 1)) //nolint:gosec // 再現できる無作為の文字列が要る。暗号の用途ではない。
	runes := []rune{'a', '"', '\\', '\n', '\t', 0, 0x1f, '<', '&', 'é', '日', 0x2028, 0x2029, 0x1f642, 0xfffd}
	for range 200 {
		var sb strings.Builder
		for range rng.IntN(20) {
			sb.WriteRune(runes[rng.IntN(len(runes))])
		}
		cases = append(cases, sb.String())
	}
	for _, s := range cases {
		raw, err := json.Marshal(s)
		if err != nil {
			t.Fatal(err)
		}
		if got, want := jsonEscapedLen(s), len(raw)-2; got != want {
			t.Errorf("jsonEscapedLen(%q) = %d, want %d (%s)", s, got, want, raw)
		}
	}
}

// 無作為の編集とアンドゥの各段階で、写しの textStats は、全文から数え直したものと一致する。
// 編集のたびに触った行だけを数え直す（applyEditsCounting）ので、数え漏れがあれば上限の判断がずれる。
func TestTextStatsRandomEdits(t *testing.T) {
	hs := newHarness(t, nil, nil, false)
	rng := rand.New(rand.NewPCG(385, 2)) //nolint:gosec // 再現できる無作為の編集が要る。暗号の用途ではない。
	texts := []string{"", "a", "é", "\n", "日本\n", "\"<&>\"", "\t\\", "\xe2\x80\xa8", "\xff", "\n\xfe\n"}
	b := buffer.New("héllo\nwörld")
	if err := hs.h.OpenBuffer(snapshot(1, "", b)); err != nil {
		t.Fatal(err)
	}
	randPos := func() buffer.Position {
		l := rng.IntN(b.LineCount())
		return buffer.Position{Line: l, Byte: rng.IntN(len(b.Line(l)) + 1)}
	}
	// 不正なバイトの文字列（texts の最後の 2 つ）はまれにし、写しの全体が正しい UTF-8 の間の 1 行の中の編集（inLineDelta）を多く通す。
	pickText := func() string {
		if rng.IntN(10) == 0 {
			return texts[len(texts)-2+rng.IntN(2)]
		}
		return texts[rng.IntN(len(texts)-2)]
	}
	validSteps := 0
	for step := range 2000 {
		var c buffer.Change
		if rng.IntN(5) == 0 && b.CanUndo() {
			var ok bool
			if c, ok = b.Undo(); !ok {
				t.Fatal("Undo failed")
			}
		} else {
			var edits []buffer.Edit
			for range 1 + rng.IntN(3) {
				s, e := randPos(), randPos()
				if rng.IntN(2) == 0 {
					// 半分は 1 行の中の編集にする。
					e = buffer.Position{Line: s.Line, Byte: rng.IntN(len(b.Line(s.Line)) + 1)}
				}
				if e.Line < s.Line || (e.Line == s.Line && e.Byte < s.Byte) {
					s, e = e, s
				}
				edits = append(edits, buffer.Edit{Range: buffer.Range{Start: s, End: e}, Text: pickText()})
			}
			var err error
			// 位置が文字の途中を指すなどで本体が受け付けない編集は飛ばす。2 つ目以降の位置は前のテキストで選ぶので、外れることもある。
			if c, err = b.Apply(buffer.Transaction{BaseVersion: b.Version(), Edits: edits}); err != nil {
				continue
			}
		}
		if err := hs.h.ChangeBuffer(1, c); err != nil {
			t.Fatalf("step %d: %v", step, err)
		}
		hs.h.mu.Lock()
		d := hs.h.docs[1]
		got, want := d.textStats, measure(strings.Split(strings.Join(d.lines, "\n"), "\n"))
		hs.h.mu.Unlock()
		if got != want {
			t.Fatalf("step %d: textStats = %+v, want %+v (text %q)", step, got, want, b.Text())
		}
		if want.jsonBytes != jsonEscapedLen(b.Text()) {
			t.Fatalf("step %d: jsonBytes = %d, want %d", step, want.jsonBytes, jsonEscapedLen(b.Text()))
		}
		if text := b.Text(); utf8.ValidString(text) {
			// 正しい UTF-8 の間は、json.Marshal の実物と比べる。
			validSteps++
			raw, err := json.Marshal(text)
			if err != nil {
				t.Fatal(err)
			}
			if got.jsonBytes != len(raw)-2 {
				t.Fatalf("step %d: jsonBytes = %d, json.Marshal = %d", step, got.jsonBytes, len(raw)-2)
			}
		}
	}
	if validSteps < 200 {
		t.Fatalf("正しい UTF-8 の段階が %d しかない。inLineDelta を十分に通していない", validSteps)
	}
}
