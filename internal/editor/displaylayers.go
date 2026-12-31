package editor

import (
	"maps"
	"slices"
)

// layerView は、拡張機能ごとの層 L を並べた、バッファの全体の表 V（ui.VirtualTexts、ui.Conceals、ui.NoWraps）の、
// displayLayers が使うメソッドである。
type layerView[L, V any] interface {
	*V
	// SetLayers は、表の並びを layers にする。
	SetLayers(layers []L)
	// Changed は、層の中身が変わったことを知らせ、表が覚えた形を捨てさせる。
	Changed()
	// Empty は、表に描くものが 1 つも無いかを返す。
	Empty() bool
}

// displayLayers は、拡張機能ごとの層を持ち、それを並べた表で描く種類（仮想テキスト、隠した範囲、折り返さない塊）の、
// 1 つのバッファの状態である。ゼロ値は、一覧の無い状態である。
// 層のずらし方と、いつずらすかは種類で違うので、種類ごとの shiftAll* が決め、ずらした後に changed を呼ぶ。
//
// 表は、描くものが無ければ nil にする。描くものの無いバッファの描画と数え方が、表の無いときと同じ道を通るようにするためである。
type displayLayers[L, V any, P layerView[L, V]] struct {
	// layers は、拡張機能ごとの層（位置は今の版のもの）である。
	layers map[string]L
	// view は、layers を並べた描画の表である。描くものが無ければ nil である。
	view P
	// hide は、インサートモードの窓では描かない（hideModes に insert を書いた）一覧を送った拡張機能の ID である。
	// insert は、それを除いて並べた、インサートモードの窓の表である（hidemode.go。FR-382）。hide が空なら使わない。
	hide   map[string]bool
	insert P
}

// put は、拡張機能 extID の層を l にする。hideInsert は、インサートモードの窓では描かない一覧かである。
func (d *displayLayers[L, V, P]) put(extID string, l L, hideInsert bool) {
	d.hide = markHide(d.hide, extID, hideInsert)
	if d.layers == nil {
		d.layers = map[string]L{}
	}
	d.layers[extID] = l
	d.compose()
}

// remove は、拡張機能 extID の層を消す。消すものが無ければ何もしない。
func (d *displayLayers[L, V, P]) remove(extID string) {
	if _, ok := d.layers[extID]; !ok {
		return
	}
	delete(d.layers, extID)
	delete(d.hide, extID)
	d.compose()
}

// clear は、すべての拡張機能の層を消す。
func (d *displayLayers[L, V, P]) clear() { *d = displayLayers[L, V, P]{} }

// compose は、拡張機能ごとの層を、拡張機能の ID の順に並べて view にする。同じ位置のものは ID の順、同じ拡張機能の中では一覧の順に
// 描く（composeDecorations と同じ並べ方）。インサートモードの窓では描かない一覧（hide）があれば、それを除いた並びを insert にする。
// 2 つの表は同じ層を指すので、編集でずらすのは 1 回で済む。
func (d *displayLayers[L, V, P]) compose() {
	layers := make([]L, 0, len(d.layers))
	var shown []L
	for _, id := range slices.Sorted(maps.Keys(d.layers)) {
		layers = append(layers, d.layers[id])
		if !d.hide[id] {
			shown = append(shown, d.layers[id])
		}
	}
	d.view = arrange(d.view, layers)
	if len(d.hide) > 0 {
		d.insert = arrange(d.insert, shown)
	} else {
		d.insert = nil
	}
}

// arrange は、表 v（nil なら新しく作る）の並びを layers にして返す。描くものが無ければ nil を返す。
func arrange[L, V any, P layerView[L, V]](v P, layers []L) P {
	if v == nil {
		v = new(V)
	}
	v.SetLayers(layers)
	if v.Empty() {
		return nil
	}
	return v
}

// changed は、層をずらした後に、2 つの表が覚えた形を捨てさせる。
func (d *displayLayers[L, V, P]) changed() {
	if d.view != nil {
		d.view.Changed()
	}
	if d.insert != nil {
		d.insert.Changed()
	}
}

// shown は、インサートモードの窓（insert が true）か、そうでない窓に描く表を返す。無ければ nil である。
func (d *displayLayers[L, V, P]) shown(insert bool) P {
	if insert && len(d.hide) > 0 {
		return d.insert
	}
	return d.view
}
