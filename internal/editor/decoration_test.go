package editor

import (
	"testing"
	"time"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/internal/buffer"
	"github.com/piplupflipper/vi-imitation/internal/ui"
)

// decoEditor は、イベントループを動かさずに、構文の色の表の作り直しを試すためのエディタである。
// 表を作り終えた知らせは、テストが e.decoDone から受け取って decorationsBuilt に渡す。
func decoEditor(t *testing.T) (*Editor, *bufferState) {
	t.Helper()
	bs := &bufferState{id: 1, buf: buffer.New("a\nb\nc\n"), decorations: map[string]decorationSet{}}
	e := &Editor{bufs: []*bufferState{bs}, decoDone: make(chan decoBuilt), stop: make(chan struct{})}
	t.Cleanup(func() { close(e.stop) })
	return e, bs
}

func decoList(line int) []ext.Decoration {
	return []ext.Decoration{{Range: ext.Range{Start: ext.Position{Line: line}, End: ext.Position{Line: line, Byte: 1}}, Style: "keyword"}}
}

// built は、作り終えた表を 1 つ受け取る。
func built(t *testing.T, e *Editor) decoBuilt {
	t.Helper()
	select {
	case r := <-e.decoDone:
		return r
	case <-time.After(5 * time.Second):
		t.Fatal("表が作り終わらない")
		return decoBuilt{}
	}
}

// noBuild は、作っている表が無いことを確かめる。
func noBuild(t *testing.T, e *Editor, bs *bufferState) {
	t.Helper()
	if bs.decoBuilding {
		t.Fatal("表を作っている")
	}
	select {
	case r := <-e.decoDone:
		t.Fatalf("余分な表が届いた: %+v", r.src)
	case <-time.After(20 * time.Millisecond):
	}
}

func (e *Editor) setDecos(extID string, decs []ext.Decoration) {
	e.setDecorations(extID, ext.DecorationSetParams{Buffer: 1, Version: ext.Version(e.bufs[0].buf.Version()), Decorations: decs})
}

// 一覧が届くと、表はイベントループの外で作られ、作り終えたものを受け取って描画に使う（#74）。
// 作っている間に届いた一覧は、作り終えた後にもう一度作って反映する。その間は、届いた順に新しい方の表で描く。
func TestDecorationsRebuiltOffLoop(t *testing.T) {
	e, bs := decoEditor(t)
	a, b, c := decoList(0), decoList(1), decoList(2)
	e.setDecos("x", a)
	if bs.decoView != nil || !bs.decoBuilding {
		t.Fatal("一覧が届いた時点で表を作った")
	}
	e.setDecos("x", b) // 作っている間に届いた。もう 1 つは作り始めない
	e.setDecos("x", c)
	r := built(t, e)
	if !sameSources(r.src, []decoSource{{ext: "x", decs: a}}) {
		t.Fatalf("作った元 = %+v", r.src)
	}
	e.decorationsBuilt(r)
	// a の表は今の一覧（c）のものではないが、前の表（無し）より新しいので描画に使い、c で作り直す。
	if bs.decoView != r.view || !bs.decoBuilding {
		t.Fatalf("途中の表を使わないか、作り直さない（view=%p, building=%v）", bs.decoView, bs.decoBuilding)
	}
	r = built(t, e)
	if !sameSources(r.src, []decoSource{{ext: "x", decs: c}}) {
		t.Fatalf("作り直した元 = %+v", r.src)
	}
	e.decorationsBuilt(r)
	if bs.decoView != r.view {
		t.Fatal("作り直した表を使わない")
	}
	noBuild(t, e, bs)
}

// 色を消した拡張機能の一覧を含む表と、読み込み直す前のバッファの表は、作り終えても描画に使わない。
func TestDecorationsStaleBuildDropped(t *testing.T) {
	t.Run("一覧が空になった", func(t *testing.T) {
		e, bs := decoEditor(t)
		e.setDecos("x", decoList(0))
		e.setDecos("x", nil)
		if bs.decoView != nil {
			t.Fatal("一覧が空になっても色が残る")
		}
		e.decorationsBuilt(built(t, e))
		if bs.decoView != nil {
			t.Fatal("消した一覧の表を使った")
		}
		noBuild(t, e, bs)
	})
	t.Run("一部の拡張機能が消えた", func(t *testing.T) {
		e, bs := decoEditor(t)
		e.setDecos("x", decoList(0))
		y := decoList(1)
		e.setDecos("y", y)
		e.clearExtension("x")
		e.decorationsBuilt(built(t, e))
		if bs.decoView != nil {
			t.Fatal("消した拡張機能の表を使った")
		}
		r := built(t, e)
		if !sameSources(r.src, []decoSource{{ext: "y", decs: y}}) {
			t.Fatalf("作り直した元 = %+v", r.src)
		}
		e.decorationsBuilt(r)
		if bs.decoView != r.view {
			t.Fatal("作り直した表を使わない")
		}
	})
	// 消した後に同じ拡張機能が一覧を送り直しても、消す前の一覧から作った表は使わない（PR #78 のレビューの必須 1）。
	// tree-sitter の拡張機能が上限を超えて空の一覧を送り、次の編集で送り直したときと、拡張機能が再起動して送り直したときに起きる。
	resend := []struct {
		name  string
		clear func(e *Editor)
	}{
		{"空にしてから送り直した", func(e *Editor) { e.setDecos("x", nil) }},
		{"異常終了で消してから送り直した", func(e *Editor) { e.clearExtension("x") }},
	}
	for _, tt := range resend {
		t.Run(tt.name, func(t *testing.T) {
			e, bs := decoEditor(t)
			a, b := decoList(0), decoList(1)
			e.setDecos("x", a) // a の表を作り始める
			tt.clear(e)        // 色を消す
			e.setDecos("x", b) // 作っている途中なので、まだ作り始めない
			r := built(t, e)   // a の表が届く
			if !sameSources(r.src, []decoSource{{ext: "x", decs: a}}) {
				t.Fatalf("作った元 = %+v", r.src)
			}
			e.decorationsBuilt(r)
			if bs.decoView != nil {
				t.Fatal("消す前の一覧の表を使った")
			}
			r = built(t, e)
			if len(r.src) != 1 || &r.src[0].decs[0] != &b[0] {
				t.Fatalf("作り直した元 = %+v", r.src)
			}
			e.decorationsBuilt(r)
			if bs.decoView != r.view {
				t.Fatal("送り直した一覧の表を使わない")
			}
			noBuild(t, e, bs)
		})
	}
	t.Run("読み込み直した", func(t *testing.T) {
		e, bs := decoEditor(t)
		e.setDecos("x", decoList(0))
		// save.go の読み込み直しと同じく、バッファを替えて一覧を捨てた後に、新しい一覧が届く。
		bs.buf = buffer.New("d\n")
		bs.decorations = map[string]decorationSet{}
		bs.decoView = nil
		e.setDecos("x", decoList(0))
		e.decorationsBuilt(built(t, e))
		if bs.decoView != nil {
			t.Fatal("読み込み直す前の表を使った")
		}
		e.decorationsBuilt(built(t, e))
		if bs.decoView == nil {
			t.Fatal("読み込み直した後の表を使わない")
		}
	})
}

// イベントループは、作り終えた表を受け取って描く。
//
// req: FR-35
func TestDecorationsDrawnAfterBuild(t *testing.T) {
	h := start(t, Config{})
	h.keys("iab<CR>cd<Esc>")
	h.settle()
	var bs *bufferState
	h.e.do(func() {
		bs = h.e.cur
		h.e.setDecorations("x", ext.DecorationSetParams{Buffer: bs.id, Version: ext.Version(bs.buf.Version()), Decorations: decoList(1)})
	})
	h.eventually("表を受け取る", func() bool { return bs.decoView != nil && !bs.decoBuilding })
	var f *ui.Frame
	h.e.do(func() { f = h.e.frame() })
	if f.Decorations != bs.decoView {
		t.Error("描画に表を渡していない")
	}
}

// TestDecorationPriorityAcrossExtensions は、複数の拡張機能の範囲を、重ねる順（ext.Decoration.Priority。FR-352）の大きいものほど上に、
// 同じなら拡張機能の ID の順に後のものほど上に重ねることを確かめる。重ねる順を省いた範囲（0.29.0 までの拡張機能の範囲）は既定の値 100 で、
// 前と同じく拡張機能の ID の順に重なる。
//
// req: FR-352
func TestDecorationPriorityAcrossExtensions(t *testing.T) {
	text := buffer.New("#ffffff;\n")
	color := &ext.TextAttr{Fg: "#000000", Bg: "#ffffff"}
	rng := func(s, e int) ext.Range {
		return ext.Range{Start: ext.Position{Byte: s}, End: ext.Position{Byte: e}}
	}
	theme := ui.Theme{ui.StyleString: {Fg: ui.Indexed(4)}, ui.StyleKeyword: {Fg: ui.Indexed(3)}}
	draw := func(colorPriority *int) [3]ui.Attr {
		// 色コードの拡張機能（colorizer）は、ID の順では tree-sitter の拡張機能より前で、後の拡張機能（zz）より前である。
		src := []decoSource{
			{ext: "colorizer", decs: []ext.Decoration{{Range: rng(0, 7), Attr: color, Priority: colorPriority}}},
			{ext: "treesitter", decs: []ext.Decoration{{Range: rng(0, 8), Style: ui.StyleString}}},
			{ext: "zz", decs: []ext.Decoration{{Range: rng(1, 2), Style: ui.StyleKeyword, Priority: ext.DecorationPriority(ext.DefaultDecorationPriority)}}},
		}
		r := &ui.Renderer{Width: 20, Height: 3, Theme: theme}
		s := r.Render(&ui.Frame{Text: text, Decorations: buildDecorations(src, text.LineCount())})
		return [3]ui.Attr{s.Grid.At(0, 0).Attr, s.Grid.At(0, 1).Attr, s.Grid.At(0, 7).Attr}
	}
	colored := ui.Attr{Fg: ui.RGB(0, 0, 0), Bg: ui.RGB(255, 255, 255)}
	str := ui.Attr{Fg: ui.Indexed(4)}
	if got, want := draw(ext.DecorationPriority(150)), [3]ui.Attr{colored, colored, str}; got != want {
		t.Errorf("重ねる順 150 の色コード = %+v, want %+v", got, want)
	}
	// 重ねる順を省いた色コードは、前と同じく ID の順で tree-sitter と zz の色の下になり、文字の色が構文の色になる。
	under, kw := ui.Attr{Fg: ui.Indexed(4), Bg: ui.RGB(255, 255, 255)}, ui.Attr{Fg: ui.Indexed(3), Bg: ui.RGB(255, 255, 255)}
	if got, want := draw(nil), [3]ui.Attr{under, kw, str}; got != want {
		t.Errorf("重ねる順を省いた色コード = %+v, want %+v", got, want)
	}
}

// TestDecorationPriorityZeroAndOmitted は、重ねる順の 0 を省いたのと区別して最も下の値として扱い、省いた範囲を既定の 100 として扱うことを
// 確かめる（PR #511 のレビューの必須 1 と推奨 3）。どちらも、ID の順では後の拡張機能（zz）の範囲を、前の拡張機能（aa）の範囲の下に置く組である。
//
// req: FR-352
func TestDecorationPriorityZeroAndOmitted(t *testing.T) {
	text := buffer.New("abc\n")
	rng := ext.Range{End: ext.Position{Byte: 3}}
	theme := ui.Theme{ui.StyleString: {Fg: ui.Indexed(4)}, ui.StyleKeyword: {Fg: ui.Indexed(3)}}
	top := func(aa, zz *int) ui.Attr {
		src := []decoSource{
			{ext: "aa", decs: []ext.Decoration{{Range: rng, Style: ui.StyleString, Priority: aa}}},
			{ext: "zz", decs: []ext.Decoration{{Range: rng, Style: ui.StyleKeyword, Priority: zz}}},
		}
		r := &ui.Renderer{Width: 20, Height: 3, Theme: theme}
		s := r.Render(&ui.Frame{Text: text, Decorations: buildDecorations(src, text.LineCount())})
		return s.Grid.At(0, 0).Attr
	}
	str := ui.Attr{Fg: ui.Indexed(4)}
	if got := top(ext.DecorationPriority(1), ext.DecorationPriority(0)); got != str {
		t.Errorf("aa が 1、zz が 0 = %+v, want aa の色 %+v", got, str)
	}
	if got := top(nil, ext.DecorationPriority(50)); got != str {
		t.Errorf("aa が省いた値、zz が 50 = %+v, want aa の色 %+v", got, str)
	}
	if got, want := top(nil, ext.DecorationPriority(ext.DefaultDecorationPriority)), (ui.Attr{Fg: ui.Indexed(3)}); got != want {
		t.Errorf("aa が省いた値、zz が 100 = %+v, want zz の色 %+v", got, want)
	}
}
