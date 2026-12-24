package editor

import (
	"time"

	"github.com/piplupflipper/vi-imitation/internal/buffer"
	"github.com/piplupflipper/vi-imitation/internal/command"
	"github.com/piplupflipper/vi-imitation/internal/option"
	"github.com/piplupflipper/vi-imitation/internal/ui"
)

// 決まった時間が過ぎたら消える色付け（基本設計 6.7 の「一時的な色付け」。FR-140）。
//
// 色付けは、1 つのバッファの範囲の一覧と色の名前の組で、本体の全体で 1 つだけ持つ（Editor.flash）。
// 新しく付けると、どのバッファのものでも前の色付けを外す（nvim 0.12.5 の vim.hl.on_yank が、タイマーと消す関数をエディタの全体で
// 1 つだけ持ち、前のヤンクの色を消してから付けるのと同じ。PR #287 のレビューの推奨 2）。
// 使う側（ヤンクした範囲の色の flashYank と、囲みの操作の flashSurround）は addFlash で付けるだけで、消すのはこのファイルの中の規則による。
//
// 囲みの操作（FR-489）では、足した囲みは範囲の色で、消した囲みは、消した位置に差し込む仮想テキストで見せる。
// 編集は先に終えているので、見せている間に打ったキーは、消した後のテキストに働く。
//
//   - 時間が過ぎたら消す。時間の待ちはイベントループの外のタイマー（Editor.afterFunc）で行い、時間が来たら inspect で
//     イベントループに戻して外す（基本設計 2.1。編集の状態はイベントループの goroutine だけが触る）。外した後は、
//     inspect の後の描き直し（Run の renderIdle）で画面から消える
//   - バッファが変わったら描かない。付けたときのバッファとバージョン番号を覚えておき、描くとき（flashHighlights）に今のものと
//     違えば一覧に入れない。バージョン番号は、本体の編集、拡張機能の編集、アンドゥ、リドゥ、読み直しのたびに進む（基本設計 4.2）ので、
//     変更の経路ごとに消す処理は無い。位置をずらして残すことはしない
//   - 新しく付けたら、前の色付けを外してそのタイマーを止める
//   - 仮想テキストを含むもの（消した囲み）は、次のキーを受けたら外す（dropGhosts）。仮想テキストは画面の列をずらすので、
//     続けて打ったキーの結果を、ずれた画面で見せないためである。vim-sandwich も、次のキーで表示をやめる

// flash は、決まった時間が過ぎたら消える色付けである。
type flash struct {
	// bs は、色を付けるバッファである。描くのは、このバッファをタブに出している画面だけである。
	bs *bufferState
	// buf と version は、色付けの範囲が指すテキストのバッファとバージョン番号である。今のものと違えば描かない。
	buf     *buffer.Buffer
	version uint64
	// ranges は、色を付ける範囲の一覧である。
	ranges []ui.Highlight
	// ghosts は、消した文字列を、消した位置に見せる仮想テキストである。無ければ nil である。
	ghosts *ui.VirtualLayer
	// stop は、時間が来たら外すタイマーを止める。
	stop func() bool
}

// startTimer は、Editor.afterFunc の既定で、time.AfterFunc を掛ける。f の panic でも端末を戻す（recoverPanic）。
func (e *Editor) startTimer(d time.Duration, f func()) func() bool {
	return time.AfterFunc(d, func() {
		defer e.recoverPanic()
		f()
	}).Stop
}

// addFlash は、bs のバッファの範囲 ranges に、d の間だけ色を付ける（決まった時間が過ぎたら消える色付けの口）。
// ghosts が nil でなければ、その仮想テキストも、同じ間だけ見せる。
// 範囲と仮想テキストの位置は、バージョン番号 version のテキストを指す。今のバージョン番号と違えば、付けても描かない。
// 一時的な色付けは本体の全体で 1 つだけなので、前の色付けがあれば（別のバッファのものでも）外してから付ける。
// d が 0 以下なら何もしない（前の色付けも外さない）。
// 時間の待ちはイベントループの外で行い、時間が来たらイベントループに戻して外す（基本設計 2.1）。
//
// req: FR-140, FR-489
func (e *Editor) addFlash(bs *bufferState, version uint64, ranges []ui.Highlight, ghosts *ui.VirtualLayer, d time.Duration) {
	if d <= 0 {
		return
	}
	if e.flash != nil {
		e.flash.stop()
	}
	fl := &flash{bs: bs, buf: bs.buf, version: version, ranges: ranges, ghosts: ghosts}
	stop := e.stop
	fl.stop = e.afterFunc(d, func() {
		select {
		case e.inspect <- func() { e.removeFlash(fl) }:
		case <-stop:
		}
	})
	e.flash = fl
}

// removeFlash は、色付け fl を外す。既に外していれば（新しい色付けに置き換えた後に、止める前のタイマーが来た）何もしない。
//
// req: FR-140
func (e *Editor) removeFlash(fl *flash) {
	if e.flash == fl {
		e.flash = nil
	}
}

// shownFlash は、一時的な色付けが bs のもので、付けたときから bs のバッファが変わっていなければ、それを返す。無ければ nil である。
func (e *Editor) shownFlash(bs *bufferState) *flash {
	fl := e.flash
	if fl == nil || fl.bs != bs || fl.buf != bs.buf || fl.version != bs.buf.Version() {
		return nil
	}
	return fl
}

// flashHighlights は、bs に描く一時的な色付け（shownFlash）の範囲を返す（ui.Frame.Highlights）。無ければ nil である。
//
// req: FR-140
func (e *Editor) flashHighlights(bs *bufferState) []ui.Highlight {
	if fl := e.shownFlash(bs); fl != nil {
		return fl.ranges
	}
	return nil
}

// flashGhosts は、bs に描く仮想テキスト virt に、一時的な色付け（shownFlash）の仮想テキストを足して返す（ui.LineLayout.Virtual）。
//
// req: FR-489
func (e *Editor) flashGhosts(bs *bufferState, virt *ui.VirtualTexts) *ui.VirtualTexts {
	if fl := e.shownFlash(bs); fl != nil {
		return virt.With(fl.ghosts)
	}
	return virt
}

// dropGhosts は、一時的な色付けが仮想テキストを含むなら外す。キーを処理する前に呼ぶ（feedKey）。
//
// req: FR-489
func (e *Editor) dropGhosts() {
	if fl := e.flash; fl != nil && fl.ghosts != nil {
		fl.stop()
		e.flash = nil
	}
}

// flashYank は、本体の y でヤンクした範囲 y に、設定 yank.highlightMs のミリ秒の間だけ色の名前 yank の色を付ける（FR-140）。
// 設定が 0 なら付けない。マクロの再生とドットリピートの中のヤンク（y.Replayed）には付けない（nvim 0.12.5 の vim.hl.on_yank の
// on_macro の既定と同じ）。設定は付けるたびに今の値を読む（基本設計 7.3 の「エディタ全体」の行の規則）。
//
// req: FR-140
func (e *Editor) flashYank(bs *bufferState, y *command.Yanked) {
	if y == nil || y.Replayed {
		return
	}
	ms := e.options.Get(option.YankHighlightMs).Int()
	e.addFlash(bs, y.Version, []ui.Highlight{{Range: y.Range, Style: ui.StyleYank}}, nil, time.Duration(ms)*time.Millisecond)
}

// flashSurround は、囲みの操作が足した囲みに色の名前 surround.add の色を付け、消した囲みを色の名前 surround.delete の文字列として
// 消した位置に見せる（FR-489）。どちらも、設定 surround.highlightMs のミリ秒の間だけである。設定が 0 なら何もしない。
// マクロの再生の中の操作（su.Replayed）では見せない（vim-sandwich が、マクロの実行中（reg_executing()）に見せないのと同じ）。
// ドットリピートでは見せる。
//
// req: FR-489
func (e *Editor) flashSurround(bs *bufferState, su *command.Surrounded) {
	if su == nil || su.Replayed {
		return
	}
	var ranges []ui.Highlight
	for _, r := range su.Added {
		ranges = append(ranges, ui.Highlight{Range: r, Style: ui.StyleSurroundAdd})
	}
	var ghosts *ui.VirtualLayer
	if len(su.Deleted) > 0 {
		vts := make([]ui.VirtualText, len(su.Deleted))
		for i, d := range su.Deleted {
			vts[i] = ui.VirtualText{Position: d.At, Placement: ui.VirtualInline, Chunks: []ui.VirtualChunk{{Text: d.Text, Style: ui.StyleSurroundDelete}}}
		}
		ghosts = ui.NewVirtualLayer(vts, bs.buf.LineCount())
	}
	ms := e.options.Get(option.SurroundHighlightMs).Int()
	e.addFlash(bs, su.Version, ranges, ghosts, time.Duration(ms)*time.Millisecond)
}
