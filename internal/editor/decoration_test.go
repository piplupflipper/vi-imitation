package editor

import (
	"strings"
	"testing"
	"time"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/internal/buffer"
	"github.com/piplupflipper/vi-imitation/internal/ui"
)

// decoEditor は、イベントループを動かさずに、構文の色の層の作り直しを試すためのエディタである。
// 層を作り終えた知らせは、テストが e.decoDone から受け取って decorationsBuilt に渡す。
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

// built は、作り終えた層を 1 つ受け取る。
func built(t *testing.T, e *Editor) decoBuilt {
	t.Helper()
	select {
	case r := <-e.decoDone:
		return r
	case <-time.After(5 * time.Second):
		t.Fatal("層が作り終わらない")
		return decoBuilt{}
	}
}

// noBuild は、作っている層が無いことを確かめる。
func noBuild(t *testing.T, e *Editor, bs *bufferState) {
	t.Helper()
	if len(bs.decoBuilds) > 0 {
		t.Fatal("層を作っている")
	}
	select {
	case r := <-e.decoDone:
		t.Fatalf("余分な層が届いた: %+v", r.src)
	case <-time.After(20 * time.Millisecond):
	}
}

// isSource は、r が一覧 decs から作った層かを返す。
func isSource(r decoBuilt, decs []ext.Decoration) bool {
	return len(r.src.decs) == len(decs) && &r.src.decs[0] == &decs[0]
}

func (e *Editor) setDecos(extID string, decs []ext.Decoration) {
	e.setDecorations(extID, ext.DecorationSetParams{Buffer: 1, Version: ext.Version(e.bufs[0].buf.Version()), Decorations: decs})
}

// buildDecorations は、src の一覧から層を作り、bufferState と同じく拡張機能の ID の順に並べた表を返す。
func buildDecorations(src []decoSource, lines int) *ui.Decorations {
	view, _, _ := buildViews(src, lines)
	return view
}

// buildViews は、src の一覧から層を作り、bufferState と同じく並べた、インサートモードでない窓の表とインサートモードの窓の表と、
// インサートモードの窓の表を使うか（decoView、decoInsert、decoSplit）を返す。
func buildViews(src []decoSource, lines int) (view, insert *ui.Decorations, split bool) {
	bs := &bufferState{decoLayers: map[string]*ui.DecoLayer{}}
	for _, s := range src {
		bs.decoLayers[s.ext] = buildDecoLayer(s, lines)
		bs.decoHide = markHide(bs.decoHide, s.ext, s.hide)
	}
	bs.composeDecorations()
	return bs.decoView, bs.decoInsert, bs.decoSplit
}

// decoTheme は、colorRows で見分ける色の表である。
var decoTheme = ui.Theme{ui.StyleKeyword: {Fg: ui.Indexed(3)}, ui.StyleString: {Fg: ui.Indexed(4)}}

// colorRows は、表 d でテキスト text を描いたときの各行の文字の色を、keyword の色は k、string の色は s、色の無い文字は . にして返す。
func colorRows(text *buffer.Buffer, d *ui.Decorations) []string {
	r := &ui.Renderer{Width: 30, Height: text.LineCount() + 2, Theme: decoTheme}
	s := r.Render(&ui.Frame{Text: text, Decorations: d})
	out := make([]string, text.LineCount())
	for n := range out {
		var sb strings.Builder
		for c := range len(text.Line(n)) {
			fg := s.Grid.At(n, c).Attr.Fg
			ch := byte('.')
			if fg == ui.Indexed(3) {
				ch = 'k'
			} else if fg == ui.Indexed(4) {
				ch = 's'
			}
			sb.WriteByte(ch)
		}
		out[n] = sb.String()
	}
	return out
}

// 一覧が届くと、層はイベントループの外で作られ、作り終えたものを受け取って描画に使う（#74）。
// 作っている間に届いた同じ拡張機能の一覧は、作り終えた後にもう一度作って反映する。その間は、作り終えた層で描く。
func TestDecorationsRebuiltOffLoop(t *testing.T) {
	e, bs := decoEditor(t)
	a, b, c := decoList(0), decoList(1), decoList(2)
	e.setDecos("x", a)
	if bs.decoView != nil || bs.decoBuilds["x"] == nil {
		t.Fatal("一覧が届いた時点で層を作ったか、作り始めない")
	}
	e.setDecos("x", b) // 作っている間に届いた。もう 1 つは作り始めない
	e.setDecos("x", c)
	r := built(t, e)
	if !isSource(r, a) {
		t.Fatalf("作った元 = %+v", r.src)
	}
	e.decorationsBuilt(r)
	// a の層は今の一覧（c）のものではないが、前の層（無し）より新しいので描画に使い、c で作り直す。
	if bs.decoLayers["x"] != r.layer || bs.decoView == nil || bs.decoBuilds["x"] == nil {
		t.Fatalf("途中の層を使わないか、作り直さない（layers=%v, builds=%v）", bs.decoLayers, bs.decoBuilds)
	}
	r = built(t, e)
	if !isSource(r, c) {
		t.Fatalf("作り直した元 = %+v", r.src)
	}
	e.decorationsBuilt(r)
	if bs.decoLayers["x"] != r.layer {
		t.Fatal("作り直した層を使わない")
	}
	noBuild(t, e, bs)
}

// receiveAll は、作っている n 個の層を受け取り、届いた順に decorationsBuilt に渡す。
func receiveAll(t *testing.T, e *Editor, n int) []decoBuilt {
	t.Helper()
	rs := make([]decoBuilt, n)
	for i := range rs {
		rs[i] = built(t, e)
		e.decorationsBuilt(rs[i])
	}
	return rs
}

// 色を消した拡張機能の一覧から作った層と、読み込み直す前のバッファの層は、作り終えても描画に使わない。
func TestDecorationsStaleBuildDropped(t *testing.T) {
	t.Run("一覧が空になった", func(t *testing.T) {
		e, bs := decoEditor(t)
		e.setDecos("x", decoList(0))
		e.setDecos("x", nil)
		if bs.decoView != nil {
			t.Fatal("一覧が空になっても色が残る")
		}
		e.decorationsBuilt(built(t, e))
		if bs.decoView != nil || len(bs.decoLayers) > 0 {
			t.Fatal("消した一覧の層を使った")
		}
		noBuild(t, e, bs)
	})
	t.Run("一部の拡張機能が消えた", func(t *testing.T) {
		e, bs := decoEditor(t)
		e.setDecos("x", decoList(0))
		y := decoList(1)
		e.setDecos("y", y) // 拡張機能ごとに作るので、x の層と並んで作る
		e.clearExtension("x")
		var used decoBuilt
		for _, r := range receiveAll(t, e, 2) {
			if isSource(r, y) {
				used = r
			}
		}
		if _, ok := bs.decoLayers["x"]; ok {
			t.Fatal("消した拡張機能の層を使った")
		}
		if bs.decoLayers["y"] != used.layer || bs.decoView == nil {
			t.Fatal("残った拡張機能の層を使わない")
		}
		noBuild(t, e, bs)
	})
	// 消した後に同じ拡張機能が一覧を送り直しても、消す前の一覧から作った層は使わない（PR #78 のレビューの必須 1）。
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
			e.setDecos("x", a) // a の層を作り始める
			tt.clear(e)        // 色を消す
			e.setDecos("x", b) // 消したので、b の層を作り始める
			var used decoBuilt
			for _, r := range receiveAll(t, e, 2) {
				if isSource(r, b) {
					used = r
				}
			}
			if bs.decoLayers["x"] != used.layer || used.layer == nil {
				t.Fatal("消す前の一覧の層を使ったか、送り直した一覧の層を使わない")
			}
			noBuild(t, e, bs)
		})
	}
	t.Run("読み込み直した", func(t *testing.T) {
		e, bs := decoEditor(t)
		old := decoList(0)
		e.setDecos("x", old)
		// replaceBuffer と同じく、バッファを替えて一覧を捨てた後に、新しい一覧が届く。
		bs.buf = buffer.New("d\n")
		bs.clearDecorations()
		e.setDecos("x", decoList(0))
		for _, r := range receiveAll(t, e, 2) {
			if isSource(r, old) && bs.decoLayers["x"] == r.layer {
				t.Fatal("読み込み直す前の層を使った")
			}
		}
		if bs.decoView == nil {
			t.Fatal("読み込み直した後の層を使わない")
		}
	})
}

// applyChange は、bs のバッファに編集 eds を当て、commitChange と同じく履歴に覚えて色の層をずらす（拡張機能を持たない decoEditor のため）。
func applyChange(t *testing.T, bs *bufferState, eds ...buffer.Edit) {
	t.Helper()
	ch, err := bs.buf.Apply(buffer.Transaction{BaseVersion: bs.buf.Version(), Edits: eds})
	if err != nil {
		t.Fatal(err)
	}
	bs.history = append(bs.history, ch)
	bs.shiftAllDecorations(ch)
}

// lineStart は、line 行目の行頭の位置である。
func lineStart(line int) buffer.Position { return buffer.Position{Line: line} }

// 層は一覧の版の位置で作り、作っている間の編集と、一覧の版の後の編集でずらしてから使う。
// 覚えている編集の範囲より古い一覧は捨て、前の層で描き続ける。
//
// req: FR-383
func TestDecorationsShiftedToCurrentVersion(t *testing.T) {
	t.Run("作っている間の編集", func(t *testing.T) {
		e, bs := decoEditor(t)
		e.setDecos("x", decoList(1)) // b の行
		applyChange(t, bs, buffer.Edit{Range: buffer.Range{Start: lineStart(0), End: lineStart(1)}})
		e.decorationsBuilt(built(t, e))
		if got, want := colorRows(bs.buf, bs.decoView), []string{"k", "."}; strings.Join(got, "|") != strings.Join(want, "|") {
			t.Errorf("色 = %q, want %q", got, want)
		}
	})
	t.Run("古い版の一覧", func(t *testing.T) {
		e, bs := decoEditor(t)
		v := bs.buf.Version()
		applyChange(t, bs, buffer.Edit{Range: buffer.Range{Start: lineStart(0), End: lineStart(0)}, Text: "new\n"})
		e.setDecorations("x", ext.DecorationSetParams{Buffer: 1, Version: ext.Version(v), Decorations: decoList(2)}) // c の行
		e.decorationsBuilt(built(t, e))
		if got, want := colorRows(bs.buf, bs.decoView), []string{"...", ".", ".", "k"}; strings.Join(got, "|") != strings.Join(want, "|") {
			t.Errorf("色 = %q, want %q", got, want)
		}
	})
	t.Run("覚えている範囲より古い一覧", func(t *testing.T) {
		e, bs := decoEditor(t)
		v := bs.buf.Version()
		for range maxHistory + 1 {
			applyChange(t, bs, buffer.Edit{Range: buffer.Range{Start: lineStart(0), End: lineStart(0)}, Text: "x"})
		}
		bs.history = bs.history[len(bs.history)-maxHistory:]
		e.setDecorations("x", ext.DecorationSetParams{Buffer: 1, Version: ext.Version(v), Decorations: decoList(2)})
		if _, ok := bs.decorations["x"]; ok {
			t.Error("ずらせない一覧を持った")
		}
		noBuild(t, e, bs)
	})
}

// 範囲の色は、編集の直後の描画から、仮想テキストと隠した範囲と同じく編集に合わせてずれる（#529）。
// markdown の見出しの上の行を dd で消すと、見出しの色は見出しと一緒に上の行へ移る（前は、拡張機能が描き直すまで前の行に残った）。
//
// req: FR-383
func TestDecorationsShiftWithEdit(t *testing.T) {
	h := start(t, Config{})
	h.keys("iabc<CR># head<CR>x<Esc>")
	h.settle()
	var bs *bufferState
	h.e.do(func() {
		bs = h.cur().bufferState
		h.e.setDecorations("x", ext.DecorationSetParams{Buffer: bs.id, Version: ext.Version(bs.buf.Version()), Decorations: []ext.Decoration{
			{Range: ext.Range{Start: ext.Position{Line: 1}, End: ext.Position{Line: 1, Byte: 6}}, Style: ui.StyleKeyword},
			{Range: ext.Range{Start: ext.Position{Line: 2}, End: ext.Position{Line: 2, Byte: 1}}, Style: ui.StyleString},
		}})
	})
	h.eventually("層を受け取る", func() bool { return bs.decoView != nil && len(bs.decoBuilds) == 0 })
	rows := func() (out string) {
		h.e.do(func() { out = strings.Join(colorRows(bs.buf, bs.decoView), "|") })
		return out
	}
	if got, want := rows(), "...|kkkkkk|s"; got != want {
		t.Fatalf("色 = %q, want %q", got, want)
	}
	h.keys("ggdd")
	h.settle()
	if got, want := rows(), "kkkkkk|s"; got != want {
		t.Errorf("dd の後の色 = %q, want %q", got, want)
	}
	// 見出しの文字の前に打った文字には色を付けず、後ろの色は打った分だけ右へ動く。
	h.keys("0iZZ<Esc>")
	h.settle()
	if got, want := rows(), "..kkkkkk|s"; got != want {
		t.Errorf("前に打った後の色 = %q, want %q", got, want)
	}
	h.keys("u")
	h.settle()
	if got, want := rows(), "kkkkkk|s"; got != want {
		t.Errorf("u の後の色 = %q, want %q", got, want)
	}
}

// 実際のキーの編集の後の範囲の色は、範囲を 1 つずつ素直にずらしたもの（Neovim 0.12.5 の extmark と同じ）になる（PR #542 のレビューの必須 1〜3）。
//
// req: FR-383
func TestDecorationsShiftKeys(t *testing.T) {
	tests := []struct {
		name         string
		text, before string // before は一覧を置く前に打つキー
		decs         []ext.Decoration
		keys         string
		want         string
	}{
		{
			// cl で打った語のアンドゥ。接した編集を並べ直すと X が範囲に入った。
			name: "cl のアンドゥ", text: "abcX def", before: "0fXclYZ<Esc>",
			decs: []ext.Decoration{{Range: ext.Range{End: ext.Position{Byte: 5}}, Style: ui.StyleKeyword}},
			keys: "u", want: "kkk.....",
		},
		{
			// 行をまたぐ範囲の始まりの行を消した後、行頭に打った文字は範囲の外。
			name: "始まりの行を消して打つ", text: "/* a\nb */\nc",
			decs: []ext.Decoration{{Range: ext.Range{End: ext.Position{Line: 1, Byte: 4}}, Style: ui.StyleKeyword}},
			keys: "ggddiZ<Esc>", want: ".kkkk|.",
		},
		{
			// 3 行を 3 行のテキストで置き換える（:1,3! の形）。間の行の範囲は消えた位置にあるので残らない。
			name: "3 行の置き換え", text: "\nfunc main() {\n",
			decs: []ext.Decoration{{Range: ext.Range{Start: ext.Position{Line: 1}, End: ext.Position{Line: 1, Byte: 4}}, Style: ui.StyleKeyword}},
			keys: ":1,3!printf 'a\\nzzzzzzzzzz\\nb\\n'<CR>", want: ".|..........|.",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := writeFiles(t, map[string]string{"a.txt": tt.text + "\n"})
			h := start(t, Config{WorkDir: dir}, "a.txt")
			h.keys(tt.before)
			h.settle()
			var bs *bufferState
			h.e.do(func() {
				bs = h.cur().bufferState
				h.e.setDecorations("x", ext.DecorationSetParams{Buffer: bs.id, Version: ext.Version(bs.buf.Version()), Decorations: tt.decs})
			})
			h.eventually("層を受け取る", func() bool { return bs.decoView != nil && len(bs.decoBuilds) == 0 })
			h.keys(tt.keys)
			// :1,3! の外部のコマンドは別の goroutine で動き、終わってから本文を置き換える（shell.go）。settle はキーの処理だけを待つので、
			// 外部のコマンドの終わりも待つ（#546。CI で、置き換える前の本文の色を比べて落ちた）。
			h.settle()
			h.waitShell()
			var got string
			h.e.do(func() { got = strings.Join(colorRows(bs.buf, bs.decoView), "|") })
			if got != tt.want {
				t.Errorf("色 = %q, want %q", got, tt.want)
			}
		})
	}
}

// インサートモードの窓では描かない一覧（FR-382）も、インサートモードの間の編集でずれ、指定の無い一覧と同じ位置に並ぶ。
// 抜けた最初の描画で、送り直しを待たずに、ずれた位置で描く。
//
// req: FR-383, FR-382
func TestDecorationsShiftHiddenInInsert(t *testing.T) {
	h := start(t, Config{})
	h.keys("iabc<CR>def<Esc>")
	h.settle()
	var bs *bufferState
	set := func(extID string, hide bool, b int, style string) {
		h.e.do(func() {
			bs = h.cur().bufferState
			h.e.setDecorations(extID, ext.DecorationSetParams{
				Buffer: bs.id, Version: ext.Version(bs.buf.Version()), HideModes: hideIn(hide),
				Decorations: []ext.Decoration{{Range: ext.Range{Start: ext.Position{Line: 1, Byte: b}, End: ext.Position{Line: 1, Byte: b + 1}}, Style: style}},
			})
		})
	}
	set("md", true, 0, ui.StyleKeyword)
	set("ts", false, 2, ui.StyleString)
	h.eventually("2 つの層を受け取る", func() bool { return len(bs.decoLayers) == 2 && len(bs.decoBuilds) == 0 })
	rows := func(insert bool) (out string) {
		h.e.do(func() { out = strings.Join(colorRows(bs.buf, bs.shownDecorations(insert)), "|") })
		return out
	}
	if got, want := rows(false), "...|k.s"; got != want {
		t.Fatalf("色 = %q, want %q", got, want)
	}
	h.keys("ggOxy<CR>z")
	h.settle()
	if got, want := rows(true), "..|.|...|..s"; got != want {
		t.Errorf("インサートモードの窓の色 = %q, want %q", got, want)
	}
	h.keys("<Esc>")
	h.settle()
	if got, want := rows(false), "..|.|...|k.s"; got != want {
		t.Errorf("抜けた後の色 = %q, want %q", got, want)
	}
}

// イベントループは、作り終えた層を受け取って描く。
//
// req: FR-35
func TestDecorationsDrawnAfterBuild(t *testing.T) {
	h := start(t, Config{})
	h.keys("iab<CR>cd<Esc>")
	h.settle()
	var bs *bufferState
	h.e.do(func() {
		bs = h.cur().bufferState
		h.e.setDecorations("x", ext.DecorationSetParams{Buffer: bs.id, Version: ext.Version(bs.buf.Version()), Decorations: decoList(1)})
	})
	h.eventually("層を受け取る", func() bool { return bs.decoView != nil && len(bs.decoBuilds) == 0 })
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
