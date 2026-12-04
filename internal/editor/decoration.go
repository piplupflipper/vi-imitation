package editor

import (
	"maps"
	"slices"
	"strings"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/internal/buffer"
	"github.com/piplupflipper/vi-imitation/internal/ui"
)

// 拡張機能の範囲の色（decoration/set。基本設計 6.1。FR-35、FR-230、FR-383）。
//
// 拡張機能とバッファの組ごとに、受け取った一覧（bufferState.decorations）と、それから作って今の版までずらした層（decoLayers。ui.DecoLayer）を持ち、
// 層を拡張機能の ID の順に並べた表（decoView。ui.Decorations）を描画に渡す。
//
//   - 一覧が届いたら、その拡張機能の層だけを、イベントループの外の goroutine で作る（startDecoBuild）。10 万行の JSON の一覧（80 万の範囲）で
//     作るのに数十 ms かかり、その間キー入力を処理できなかったためである（#74）。作り終えるまでは前の層で描く
//   - 層は一覧の版の位置で作り、作り終えたら、一覧の版から今までの編集でずらしてから使う（decorationsBuilt）。作っている間の編集は、
//     作り始めたときの記録（decoBuild）に足しておく
//   - 編集のたびに、どの層も、編集の範囲の行だけをずらし、後ろの行は行の番号を足す（commitChange の shiftAllDecorations）。前は位置をずらさずに
//     前の位置のまま描いたので、編集の直後の描画で、仮想テキストと隠した範囲（ずらしている）と範囲の色が食い違った（#529）
//   - 拡張機能が止まったとき（clearExtension）、空の一覧が届いたとき、バッファを拡張機能へ送らなくなったとき（clearWithheld）、
//     バッファを読み込み直したとき（replaceBuffer）は消す。作っている途中の層は、届いても使わない

// decorationSet は、1 つの拡張機能が 1 つのバッファに付けた構文の色の一覧である（decoration/set）。
type decorationSet struct {
	version     ext.Version
	decorations []ext.Decoration
	// shift は、decorations の行の番号から差し引く行数である。テキストの部品の先頭の行を捨てたとき（view/append。FR-272）に、
	// 一覧の全体を作り直さずに位置をずらすのに使う（viewappend.go）。差し引いて負になる範囲は、層を作るときに捨てるか切り詰める。
	// 拡張機能の decoration/set では 0 である。
	shift int
	// hideInsert は、インサートモードの窓では描かない一覧（hideModes に insert を書いた）かである（hidemode.go。FR-382）。
	hideInsert bool
}

// decoSource は、層を作る元にした、1 つの拡張機能の一覧である。
type decoSource struct {
	ext  string
	decs []ext.Decoration
	// shift と hide は、decorationSet.shift と hideInsert である。
	shift int
	hide  bool
}

// sameSource は、ds が src と同じ一覧（同じスライス）かを返す。一覧は受け取った後に変えないので、スライスの先頭の位置と長さで比べれば足りる。
func sameSource(ds decorationSet, src decoSource) bool {
	return ds.shift == src.shift && ds.hideInsert == src.hide && len(ds.decorations) == len(src.decs) &&
		(len(src.decs) == 0 || &ds.decorations[0] == &src.decs[0])
}

// decoBuild は、イベントループの外で作っている途中の層の記録である。
type decoBuild struct {
	// changes は、一覧の版から今までの変更ごとの編集である。作り終えた層を、これで今の版へずらす。
	changes [][]buffer.Edit
}

// decoBuilt は、イベントループの外で作り終えた層である。
type decoBuilt struct {
	bs *bufferState
	// buf と build は、作り始めたときの bs.buf と記録である。届いたときにまだ現在のものかを確かめる。
	buf   *buffer.Buffer
	build *decoBuild
	src   decoSource
	layer *ui.DecoLayer
}

// setDecorations は、decoration/set の一覧を、diagnostic/set と同じ規則で、バージョン番号に応じて持つか捨てる（displayEdits）。
// 持つ一覧は、その拡張機能の層をイベントループの外で作り直す（startDecoBuild）。空の一覧はその組の色を待たずに消す。
// 拡張機能へ送っていないバッファの一覧は捨てる（withheldBuffer）。
//
// req: FR-383
func (e *Editor) setDecorations(extID string, p ext.DecorationSetParams) {
	bs := e.findBuffer(p.Buffer)
	if bs == nil || e.withheldBuffer(p.Buffer) {
		return
	}
	if _, ok := bs.displayEdits(p.Version, len(p.Decorations) == 0); !ok {
		return
	}
	if len(p.Decorations) == 0 {
		bs.removeDecorations(extID)
		return
	}
	e.putDecorations(bs, extID, decorationSet{version: p.Version, decorations: p.Decorations, hideInsert: hidesInInsert(p.HideModes)})
}

// putDecorations は、拡張機能 extID の一覧を ds にし、層を作り直す。ds.version はバッファの今の版以下である。
func (e *Editor) putDecorations(bs *bufferState, extID string, ds decorationSet) {
	if bs.decorations == nil {
		bs.decorations = map[string]decorationSet{}
	}
	bs.decorations[extID] = ds
	e.startDecoBuild(bs, extID)
}

// removeDecorations は、拡張機能 extID の一覧と層を消す。作っている途中の層は、届いても使わない（decorationsBuilt）。
func (bs *bufferState) removeDecorations(extID string) {
	_, had := bs.decoLayers[extID]
	delete(bs.decorations, extID)
	delete(bs.decoLayers, extID)
	delete(bs.decoHide, extID)
	delete(bs.decoBuilds, extID)
	if had {
		bs.composeDecorations()
	}
}

// clearDecorations は、バッファ bs のすべての拡張機能の一覧と層を消す。
func (bs *bufferState) clearDecorations() {
	bs.decorations = map[string]decorationSet{}
	bs.decoLayers = nil
	bs.decoHide = nil
	bs.decoBuilds = nil
	bs.composeDecorations()
}

// startDecoBuild は、拡張機能 extID の一覧から層を作る goroutine を起こし、作り終えたら e.decoDone からイベントループへ渡す（decorationsBuilt）。
// 別の goroutine は、受け取った後に変えない一覧のスライスを読むだけで、バッファの状態には触らない（基本設計 2.1）。
// 1 つの拡張機能で同時に作るのは 1 つまでにし、作っている間に一覧が変わったら、作り終えた後にもう一度作る。
// 一覧の版が覚えている編集の範囲より古くなっていれば（作り始めるのを待つ間に 100 を超える変更があったとき）、作らない（前の層で描き続ける）。
func (e *Editor) startDecoBuild(bs *bufferState, extID string) {
	if _, ok := bs.decoBuilds[extID]; ok {
		return
	}
	ds := bs.decorations[extID]
	eds, ok := bs.editsSince(uint64(ds.version))
	if !ok {
		return
	}
	b := &decoBuild{}
	if len(eds) > 0 {
		b.changes = append(b.changes, eds)
	}
	if bs.decoBuilds == nil {
		bs.decoBuilds = map[string]*decoBuild{}
	}
	bs.decoBuilds[extID] = b
	r := decoBuilt{bs: bs, buf: bs.buf, build: b, src: decoSource{ext: extID, decs: ds.decorations, shift: ds.shift, hide: ds.hideInsert}}
	lines := bs.buf.LineCount() - lineDelta(eds)
	done, stop := e.decoDone, e.stop
	go func() {
		defer e.recoverPanic()
		r.layer = buildDecoLayer(r.src, lines)
		select {
		case done <- r:
		case <-stop:
		}
	}()
}

// lineDelta は、編集の列 eds で増えた行の数（減れば負）を返す。
func lineDelta(eds []buffer.Edit) int {
	d := 0
	for _, ed := range eds {
		d += strings.Count(ed.Text, "\n") - (ed.Range.End.Line - ed.Range.Start.Line)
	}
	return d
}

// decorationsBuilt は、別の goroutine で作り終えた層を受け取り、作っている間の編集でずらしてから描画に使う。
// 作り始めた後にその拡張機能の色を消したか（空の一覧、拡張機能の終了）、バッファを読み込み直したか、送らなくなったものは使わない。
// 作っている間に同じ拡張機能の一覧が届いていれば、作り終えた層で描きながら、届いた一覧で作り直す。一覧が届き続けても、色が古いまま止まらないようにするためである。
func (e *Editor) decorationsBuilt(r decoBuilt) {
	bs := r.bs
	id := r.src.ext
	if bs.decoBuilds[id] != r.build || r.buf != bs.buf {
		return
	}
	delete(bs.decoBuilds, id)
	for _, eds := range r.build.changes {
		r.layer.ApplyEdits(eds)
	}
	if bs.decoLayers == nil {
		bs.decoLayers = map[string]*ui.DecoLayer{}
	}
	bs.decoLayers[id] = r.layer
	bs.decoHide = markHide(bs.decoHide, id, r.src.hide)
	bs.composeDecorations()
	if ds, ok := bs.decorations[id]; ok && !sameSource(ds, r.src) {
		e.startDecoBuild(bs, id)
	}
}

// shiftAllDecorations は、バッファ bs のすべての拡張機能の層を、適用した変更 ch の編集に合わせてずらす。作っている途中の層の記録にも足す。
// 時間は、編集の範囲の始まりの行と終わりの行の範囲の数と、前の一覧の後に編集で中身の変わった行の数に比例し、一覧の大きさに比例しない
// （ui.DecoLayer.ApplyEdit）。層の無いバッファでは何もしない。
//
// req: FR-383
func (bs *bufferState) shiftAllDecorations(ch buffer.Change) {
	for _, b := range bs.decoBuilds {
		b.changes = append(b.changes, ch.Edits)
	}
	for _, l := range bs.decoLayers {
		l.ApplyEdits(ch.Edits)
	}
}

// composeDecorations は、拡張機能ごとの層を、拡張機能の ID の順に並べて decoView にする。重ねる順（ext.Decoration.Priority）の同じ範囲は、
// 後ろの層ほど上に描く。層が無ければ nil にする。
// インサートモードの窓では描かない層（decoHide）があれば、それを除いた並びを decoInsert にする（hidemode.go。FR-382）。
// 2 つの表は同じ層を指すので、編集でずらすのは 1 回で済む（shiftAllDecorations）。
func (bs *bufferState) composeDecorations() {
	if len(bs.decoLayers) == 0 {
		bs.decoView, bs.decoInsert, bs.decoSplit = nil, nil, false
		return
	}
	ids := slices.Sorted(maps.Keys(bs.decoLayers))
	layers := make([]*ui.DecoLayer, 0, len(ids))
	var shown []*ui.DecoLayer
	for _, id := range ids {
		layers = append(layers, bs.decoLayers[id])
		if !bs.decoHide[id] {
			shown = append(shown, bs.decoLayers[id])
		}
	}
	bs.decoView = ui.NewDecorationLayers(layers)
	bs.decoSplit = len(shown) < len(layers)
	bs.decoInsert = nil
	if bs.decoSplit && len(shown) > 0 {
		bs.decoInsert = ui.NewDecorationLayers(shown)
	}
}

// decoPriority は、範囲の重ねる順（ext.Decoration.Priority）を、描画に渡す値（ui.Highlight.Priority）にする。
// nil（省いた範囲と、0.29.0 までの拡張機能の範囲）は既定の値 ext.DefaultDecorationPriority にする。0 は 0 のまま（最も下）である。
//
// req: FR-352
func decoPriority(p *int) int {
	if p == nil {
		return ext.DefaultDecorationPriority
	}
	return *p
}

// buildDecoLayer は、一覧 s の、lines 行のテキストの層を作る。イベントループの外で呼ぶ。
// 範囲に直に付けた色（ext.Decoration.Attr。FR-230）は、名前の色の上に重ねる色（ui.Highlight.Attr）にする。
// 範囲の重ねる順（ext.Decoration.Priority。FR-352）は ui.Highlight.Priority にする。層は拡張機能の ID の順に並べる（composeDecorations）ので、
// 同じ重ねる順の範囲は、拡張機能の ID の順、同じ拡張機能の中では一覧の順に、後のものほど上に重なる。
// 表は 2 回なめる（ui.NewDecoLayerSeq）ので、色を読んだ結果は 1 回目に覚えて 2 回目にも使う。
//
// req: FR-230, FR-352
func buildDecoLayer(s decoSource, lines int) *ui.DecoLayer {
	attrs := map[*ext.TextAttr]*ui.Attr{}
	return ui.NewDecoLayerSeq(func(yield func(ui.Highlight) bool) {
		for _, d := range s.decs {
			if s.shift > 0 {
				if d.Range.End.Line < s.shift {
					continue
				}
				if d.Range.Start.Line < s.shift {
					d.Range.Start = ext.Position{Line: s.shift}
				}
				d.Range.Start.Line -= s.shift
				d.Range.End.Line -= s.shift
			}
			h := ui.Highlight{Range: fromExtRange(d.Range), Style: d.Style, Priority: decoPriority(d.Priority)}
			if d.Attr != nil {
				h.Attr = cachedAttr(attrs, d.Attr)
			}
			if !yield(h) {
				return
			}
		}
	}, lines)
}
