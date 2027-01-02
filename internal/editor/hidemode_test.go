package editor

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/internal/buffer"
	"github.com/piplupflipper/vi-imitation/internal/ui"
)

// insertOnly は、インサートモードの窓では描かない一覧の hideModes である。
var insertOnly = []ext.Mode{ext.ModeInsert}

// hideIn は、hide なら insertOnly を、そうでなければ nil を返す。
func hideIn(hide bool) []ext.Mode {
	if hide {
		return insertOnly
	}
	return nil
}

// setConcealOf は、カーソルのあるバッファの今の版で、拡張機能 extID の隠す範囲を cs にする。hide なら、インサートモードの窓では使わない一覧にする。
func (h *harness) setConcealOf(extID string, hide bool, cs ...ext.Conceal) {
	h.e.do(func() {
		bs := h.cur()
		h.e.setConceals(extID, ext.ConcealSetParams{Buffer: bs.id, Version: ext.Version(bs.buf.Version()), Conceals: cs, HideModes: hideIn(hide)})
	})
}

// setVirtualOf は、カーソルのあるバッファの今の版で、拡張機能 extID の仮想テキストを vs にする。hide の意味は setConcealOf と同じである。
func (h *harness) setVirtualOf(extID string, hide bool, vs ...ext.VirtualText) {
	h.e.do(func() {
		bs := h.cur()
		h.e.setVirtualTexts(extID, ext.VirtualTextSetParams{Buffer: bs.id, Version: ext.Version(bs.buf.Version()), VirtualTexts: vs, HideModes: hideIn(hide)})
	})
}

// inlineText は、1 行目のバイト b の前に差し込む仮想テキスト s である。
func inlineText(b int, s string) ext.VirtualText {
	return ext.VirtualText{Position: ext.Position{Byte: b}, Placement: ext.VirtualTextInline, Chunks: []ext.VirtualTextChunk{{Text: s}}}
}

// インサートモードの窓では、hideModes に insert を書いた隠した範囲と仮想テキストを、拡張機能との往復を待たずに描かない。
// 書いていない拡張機能の一覧は、インサートモードでも描く（FR-373）。一覧は消さずに持って編集でずらすので、インサートモードを抜けた最初の描画で、
// 一覧を送り直さなくても、打った分だけずれた位置を隠す。
//
// req: FR-382
func TestHideInInsertScreen(t *testing.T) {
	h := start(t, Config{})
	h.keys("ix **b** [d](u) y<Esc>0")
	h.settle()
	// md は markdown の描画の拡張機能の役（** と ** を隠し、[ の前に @ を出す）。other は hideModes を書かない拡張機能（[ と ](u) を隠す）。
	h.setConcealOf("md", true, concealRange(0, 2, 4), concealRange(0, 5, 7))
	h.setVirtualOf("md", true, inlineText(8, "@"))
	h.setConcealOf("other", false, concealRange(0, 8, 9), concealRange(0, 10, 14))
	h.screenHas("ノーマルモード", "x b @d y")
	h.keys("i")
	h.screenHas("インサートモードに入った最初の描画", "x **b** d y")
	h.keys("AB")
	h.screenHas("打っている間", "ABx **b** d y")
	h.keys("<Esc>")
	h.screenHas("抜けた最初の描画（ずらした一覧）", "ABx b @d y")
	h.e.do(func() {
		bs := h.cur()
		if bs.conceals.layers["md"] == nil || bs.virtualTexts.layers["md"] == nil {
			t.Error("インサートモードの間に一覧を消した")
		}
	})
}

// hideModes の無い一覧の後に、hideModes に insert を書いた別の拡張機能の一覧が届いても、インサートモードの窓で消えるのは後の一覧だけで、
// 先の一覧は描き続ける。インサートモードの窓の表は、後の一覧の印を付けてから並べる（displayLayers.put）。
//
// req: FR-382
func TestHideInInsertAfterOther(t *testing.T) {
	h := start(t, Config{})
	h.keys("ix **b** [d](u) y<Esc>0")
	h.settle()
	h.setConcealOf("other", false, concealRange(0, 8, 9), concealRange(0, 10, 14))
	h.setConcealOf("md", true, concealRange(0, 2, 4), concealRange(0, 5, 7))
	h.screenHas("ノーマルモード", "x b d y")
	h.keys("i")
	h.screenHas("インサートモード", "x **b** d y")
}

// インサートモードの窓の仮想テキストの表（displayLayers の insert）も、インサートモードの間の編集でずらした後に覚えを捨てる。
// 2 つの拡張機能の仮想テキストが同じ行にあると、表はその行の合わせた描く形を覚える（ui.VirtualTexts の merged）ので、
// 捨てないと、打つ前の位置で描き続ける。
//
// req: FR-382
func TestHideInInsertVirtualShift(t *testing.T) {
	h := start(t, Config{})
	h.keys("iabc<Esc>0")
	h.settle()
	h.setVirtualOf("md", true, inlineText(0, "@"))
	h.setVirtualOf("p", false, inlineText(1, "["))
	h.setVirtualOf("q", false, inlineText(2, "]"))
	h.screenHas("ノーマルモード", "@a[b]c")
	h.keys("i")
	h.screenHas("インサートモード", "a[b]c")
	h.keys("ZZ")
	h.screenHas("インサートモードで打った後", "ZZa[b]c")
}

// インサートモードの State は、hideModes に insert を書いた隠した範囲を、カーソルの規則と移動（FR-370、FR-371）に使わない。
// <Esc> で抜けた後は、同じ一覧を使う。インサートモードを抜けた位置が隠した文字の上なら、カーソルは動かさず（FR-370）、
// a はその文字の後ろに入る（PR #534 のレビューが確かめた手順。<Esc> の後に zz を挟んでも同じ）。
//
// req: FR-382
func TestHideInInsertCursor(t *testing.T) {
	h := start(t, Config{})
	h.keys("itext<Esc>")
	h.settle()
	h.keys("A **c**")
	h.settle()
	// インサートモードの間も、拡張機能は打つたびに一覧を送り直す。
	h.setConcealOf("md", true, concealRange(0, 5, 7), concealRange(0, 8, 10))
	h.e.do(func() {
		if q := h.cur().state.Conceal; q.Active() {
			t.Error("インサートモードの State が、インサートモードで使わない一覧を使う")
		}
	})
	h.screenHas("インサートモードでは隠さない", "text **c**")
	h.keys("<Esc>")
	h.screenHas("抜けたら隠す", "text c")
	if got := h.cursor(); got != (buffer.Position{Line: 0, Byte: 9}) {
		t.Errorf("<Esc> の後のカーソル = %+v, want 0,9（隠した閉じの *。動かさない）", got)
	}
	h.keys("aX<Esc>")
	h.settle()
	h.e.do(func() {
		if got := h.cur().buf.Line(0); got != "text **c**X" {
			t.Errorf("aX = %q, want %q", got, "text **c**X")
		}
	})
	// <Esc> の後に zz を挟む。
	h.keys("A **d**")
	h.settle()
	h.setConcealOf("md", true, concealRange(0, 5, 7), concealRange(0, 8, 10), concealRange(0, 12, 14), concealRange(0, 15, 17))
	h.keys("<Esc>zzaY<Esc>")
	h.settle()
	h.e.do(func() {
		if got := h.cur().buf.Line(0); got != "text **c**X **d**Y" {
			t.Errorf("<Esc>zzaY = %q, want %q", got, "text **c**X **d**Y")
		}
	})
	// 抜けた後のモーションは、同じ一覧で隠した文字を飛ばす（w は ** に止まらず d に着く）。
	h.keys("0w")
	h.settle()
	if got := h.cursor(); got != (buffer.Position{Line: 0, Byte: 7}) {
		t.Errorf("0w = %+v, want 0,7（c）", got)
	}
}

// 範囲の色は、インサートモードの窓に、hideModes に insert を書いた一覧を除いた表を渡す。書いた一覧しか無ければ、色を付けない。
// 書いた一覧が無いバッファでは、インサートモードでも同じ表を使う（表を 2 つ作らない）。
//
// req: FR-382
func TestHideInInsertDecorations(t *testing.T) {
	h := start(t, Config{})
	h.keys("iab cd<Esc>")
	h.settle()
	var bs *bufferState
	set := func(extID string, hide bool, b int) {
		h.e.do(func() {
			bs = h.cur().bufferState
			h.e.setDecorations(extID, ext.DecorationSetParams{
				Buffer: bs.id, Version: ext.Version(bs.buf.Version()),
				Decorations: []ext.Decoration{{Range: ext.Range{Start: ext.Position{Byte: b}, End: ext.Position{Byte: b + 1}}, Style: "keyword"}},
				HideModes:   hideIn(hide),
			})
		})
	}
	frame := func() (f *ui.Frame) {
		h.e.do(func() { f = h.e.frame() })
		return f
	}
	// eventually は cond をイベントループの上で呼ぶ。
	built := func() bool { return bs.decoView != nil && len(bs.decoBuilds) == 0 }
	set("ts", false, 0)
	h.eventually("表を受け取る", built)
	h.keys("i")
	h.settle()
	if f := frame(); f.Decorations == nil || f.Decorations != bs.decoView {
		t.Error("書いた一覧の無いバッファで、インサートモードに同じ表を渡さない")
	}
	h.keys("<Esc>")
	h.settle()
	set("md", true, 3)
	h.eventually("2 つの表を受け取る", func() bool { return built() && bs.decoSplit })
	normal := frame().Decorations
	if normal != bs.decoView {
		t.Error("ノーマルモードに decoView を渡さない")
	}
	h.keys("i")
	h.settle()
	if ins := frame().Decorations; ins == nil || ins == normal || ins != bs.decoInsert {
		t.Errorf("インサートモードの表 = %p, want decoInsert（%p）", ins, bs.decoInsert)
	}
	h.keys("<Esc>")
	h.settle()
	h.e.do(func() { h.e.clearExtension("ts") })
	h.eventually("ts を消した表", func() bool { return built() && bs.decoView != normal })
	h.keys("i")
	h.settle()
	if ins := frame().Decorations; ins != nil {
		t.Errorf("書いた一覧しか無いインサートモードの表 = %v, want nil", ins)
	}
	h.keys("<Esc>")
	h.settle()
	if f := frame(); f.Decorations != bs.decoView {
		t.Error("抜けた後に decoView を渡さない")
	}
}

// インサートモードの窓の表（composeDecorations の decoInsert）は、hideModes に insert を書いた一覧の色を描かず、ほかの一覧の色は同じに描く。
//
// req: FR-382
func TestBuildDecorationViews(t *testing.T) {
	text := buffer.New("abcd\n")
	rng := func(s, e int) ext.Range { return ext.Range{Start: ext.Position{Byte: s}, End: ext.Position{Byte: e}} }
	theme := ui.Theme{ui.StyleString: {Fg: ui.Indexed(4)}, ui.StyleKeyword: {Fg: ui.Indexed(3)}}
	src := []decoSource{
		{ext: "md", decs: []ext.Decoration{{Range: rng(0, 2), Style: ui.StyleKeyword}}, hide: true},
		{ext: "ts", decs: []ext.Decoration{{Range: rng(1, 4), Style: ui.StyleString}}},
	}
	draw := func(d *ui.Decorations) [4]ui.Color {
		r := &ui.Renderer{Width: 10, Height: 3, Theme: theme}
		s := r.Render(&ui.Frame{Text: text, Decorations: d})
		var out [4]ui.Color
		for i := range out {
			out[i] = s.Grid.At(0, i).Attr.Fg
		}
		return out
	}
	view, ins, split := buildViews(src, text.LineCount())
	if !split {
		t.Fatal("split = false")
	}
	kw, str, none := ui.Indexed(3), ui.Indexed(4), ui.ColorDefault
	if got, want := draw(view), [4]ui.Color{kw, str, str, str}; got != want {
		t.Errorf("ノーマルモードの色 = %v, want %v", got, want)
	}
	if got, want := draw(ins), [4]ui.Color{none, str, str, str}; got != want {
		t.Errorf("インサートモードの色 = %v, want %v", got, want)
	}
	if _, ins, split := buildViews(src[1:], text.LineCount()); split || ins != nil {
		t.Error("描かない一覧が無いのに、インサートモードの表を作った")
	}
	if _, ins, split := buildViews(src[:1], text.LineCount()); !split || ins != nil {
		t.Error("描かない一覧だけのとき、インサートモードの表が nil でない")
	}
}

// モードは窓（client）ごとに見る。1 つの client がインサートモードでも、ほかの client の窓は描いたままにする。
// バッファをタブに持つ client は 1 つ（FR-62）なので、2 つの client はそれぞれのバッファを出す。
//
// req: FR-382
func TestHideInInsertPerClient(t *testing.T) {
	dir := writeFiles(t, map[string]string{"a.md": "a **x** a\n", "b.md": "b **y** b\n"})
	h := start(t, Config{WorkDir: dir}, "a.md")
	b := h.attach(ClientInfo{ID: 2, Files: []string{filepath.Join(dir, "b.md")}})
	h.settle()
	h.e.do(func() {
		for _, bs := range h.e.bufs {
			if bs.path == "" {
				continue
			}
			h.e.setConceals("md", ext.ConcealSetParams{
				Buffer: bs.id, Version: ext.Version(bs.buf.Version()),
				Conceals: []ext.Conceal{concealRange(0, 2, 4), concealRange(0, 5, 7)}, HideModes: insertOnly,
			})
		}
	})
	h.keys("<C-l>")
	b.keys("<C-l>")
	h.screenHas("client 1 のノーマルモード", "a x a")
	h.eventually("client 2 のノーマルモード", func() bool { return strings.Contains(b.term.screen(), "b y b") })
	h.keys("A")
	b.keys("<C-l>")
	h.screenHas("client 1 のインサートモード", "a **x** a")
	h.eventually("client 1 がインサートモードの間の client 2", func() bool { return strings.Contains(b.term.screen(), "b y b") })
	b.keys("A")
	h.eventually("client 2 のインサートモード", func() bool { return strings.Contains(b.term.screen(), "b **y** b") })
	h.keys("<Esc>")
	h.screenHas("client 1 が抜けた", "a x a")
	h.eventually("client 1 が抜けた後の client 2", func() bool { return strings.Contains(b.term.screen(), "b **y** b") })
}
