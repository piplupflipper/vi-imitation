package editor

import (
	"strings"
	"time"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/internal/editcmd"
	"github.com/piplupflipper/vi-imitation/internal/option"
	"github.com/piplupflipper/vi-imitation/internal/ui"
)

// インサートモードの補完の一覧で選んでいる候補の説明の窓（FR-427、FR-434。基本設計 6.3 の 2/2 の「説明の表示」）。
//
// 説明は、候補の解決（completion/resolve）の答えの Documentation である。解決は、選んだ時点で送り（resolveSelected）、答えは
// 一覧を閉じるか答えが替わるまで覚えて（insertCompletion.resolves）、確定のときの解決の待ち（FR-425）と同じ答えを使い回す。
// 選ぶ候補を替えたら、答えを待っている前の候補の解決を取り消すので、<Tab> を押し続けても、答えを待つ解決は 1 つまでで、
// 取り消した解決の答えは、後から届いても捨てる（insertResolved が、覚えている問い合わせと突き合わせる）。
//
//   - 窓を出していないときに候補を選んだら、completion.documentationDelayMs の後に出す（completion.documentation が偽なら出さない）
//   - 窓を出している間に選ぶ候補を替えたら、待たずに替える。新しい候補の答えが届くまでは前の説明を出したままにする
//   - 説明の無い候補（解決ができないか、答えの説明が空か、解決が失敗した）を選んだら、窓を閉じた扱いにする（closeNoDoc）。
//     次に説明のある候補を選んだら、窓を出していないときと同じく、遅れの後に出す（completion.documentation が偽なら出さない）
//   - 一覧を出している間の <C-@> は、窓を出していれば閉じ、出していなければ待たずに、説明の先頭から出す（blink.cmp の preset の
//     enter の <C-space> の show_documentation と hide_documentation）。<C-@> で出した窓は、説明のある候補を選び替えている間は
//     出し続ける。閉じた後も、次に選ぶ候補を替えたら、上の規則で出す
//   - 窓を出している間の <C-f> と <C-b> は、説明を docScrollLines 行ずつ送る。出していないときは元のキーとして働く
//
// 窓の状態は client ごとの補完の状態（insertCompletion.doc）に持つ。窓の置き場所は internal/ui が描くときに決める（ui.drawInsertDoc）。

// docScrollLines は、説明の窓を出している間の <C-f> と <C-b> で送る行の数である（blink.cmp の scroll_documentation_down と
// scroll_documentation_up の既定の count の 4。コミット 78336bc の lua/blink/cmp/init.lua を読んで確かめた）。
const docScrollLines = 4

// docScrollKeys は、説明の窓を出している間に説明を送るキー（下へ、上へ）である。
var docScrollKeys = editcmd.MustParseKeys("<C-f><C-b>")

// insertDoc は、1 つの client の、補完の候補の説明の窓の状態である（insertCompletion.doc）。
type insertDoc struct {
	// sel は、窓が追っている選んだ候補で、hasSel が偽なら何も選んでいない。
	sel    docKey
	hasSel bool
	// on は、窓を出すことである（選んでから completion.documentationDelayMs が経ったか、<C-@> で出した）。
	// 出す本文（shown）が無ければ、描かない。
	on bool
	// stop と gen は、出すまでの遅れのタイマーを止める関数と、タイマーの世代である（止めた後に届いた知らせを捨てる）。
	stop func() bool
	gen  uint64
	// shown は、窓に出す本文である。nil なら出す本文が無い。scroll は、窓の最初の行に出す折り返した行の番号である。
	shown  *ui.CompletionDoc
	scroll int
}

// docKey は、選んだ候補を見分ける鍵（名前、補足、入れる文字列。選んだ候補を保つ「同じ候補」の判定 insertCompleteOptions.Same と同じ）
// である。「候補は途中まで」の問い直し（gopls は打つたびに問い直す）で答えが替わっても、同じ候補を選んだままなら、選び替えたとして
// 扱わない（<C-@> で閉じた窓が、打ち足すたびに遅れの後に出直さないため）。
type docKey struct {
	label, labelDetail, description, text string
}

// stopTimer は、出すまでの遅れのタイマーを止める。
func (d *insertDoc) stopTimer() {
	if d.stop != nil {
		d.stop()
		d.stop = nil
	}
	d.gen++
}

// reset は、窓を閉じ、選んだ候補を忘れる。
func (d *insertDoc) reset() {
	d.stopTimer()
	d.hasSel, d.on, d.shown, d.scroll = false, false, nil, 0
}

// syncInsertDoc は、client c の補完 ic の、選んでいる候補と覚えた解決の答えから、説明の窓の状態を決め直す（FR-427、FR-434）。
// 選んでいる候補が替わり、窓を出していなければ、出すまでの遅れのタイマーを掛ける。候補を選んでいないか一覧を閉じたら、窓を閉じる。
// resolveSelected と insertResolved が、選ぶ候補か解決の答えが変わるたびに呼ぶ。
//
// req: FR-427, FR-434
func (e *Editor) syncInsertDoc(c *clientView, ic *insertCompletion) {
	d := &ic.doc
	it, ok := ic.comp.Selected()
	if !ok || ic.waiting || !ic.comp.Open() || (!it.Local && (ic.ans == nil || it.Index >= len(ic.ans.items))) {
		d.reset()
		return
	}
	key := docKey{label: it.Label, labelDetail: it.LabelDetail, description: it.Description, text: it.InsertText()}
	if !d.hasSel || d.sel != key {
		d.sel, d.hasSel = key, true
		if !d.on {
			d.stopTimer()
			e.armInsertDoc(c, ic)
		}
	}
	if it.Local {
		// スニペットは、説明と、既定の文字列を入れた本文を出す（FR-492）。解決を求めない。
		en := &ic.snips.entries[it.Index]
		text := strings.TrimSuffix(en.text, "\n")
		if en.sn.Description != "" {
			text = en.sn.Description + "\n\n" + text
		}
		e.setInsertDoc(d, &ui.CompletionDoc{Text: text})
		return
	}
	item := ic.ans.items[it.Index]
	if !item.Resolve {
		d.closeNoDoc()
		return
	}
	entry := ic.resolves[resolveKey{seq: ic.ans.seq, id: item.ID}]
	switch {
	case entry == nil || !entry.done:
		// 答えを待っている。前の説明を出したままにする。
	case entry.ok && entry.res.Documentation != "":
		e.setInsertDoc(d, &ui.CompletionDoc{Text: entry.res.Documentation, Markdown: entry.res.Format == ext.PopupMarkdown})
	default:
		d.closeNoDoc()
	}
}

// closeNoDoc は、説明の無い候補を選んだときに、窓を閉じた扱いにする（#687 のレビューの裁定要へのオーケストレータの決め）。
// <C-@> で出していた窓も閉じ、次に説明のある候補を選んだら、自動の設定（completion.documentation と
// completion.documentationDelayMs）に従って出す。blink.cmp も、説明の無い候補で窓を閉じ（docs.close）、次に選んだ候補では
// 窓が開いていないので auto_show の遅れのタイマーを掛ける（コミット 78336bc の lua/blink/cmp/completion/windows/documentation.lua の
// show_item と auto_show_item を読んで確かめた）。
func (d *insertDoc) closeNoDoc() {
	d.stopTimer()
	d.on, d.shown, d.scroll = false, nil, 0
}

// setInsertDoc は、窓に出す本文を doc にする。本文が前と同じなら、送った位置を保つ。替われば、新しい ID を振り、最初の行から出す。
func (e *Editor) setInsertDoc(d *insertDoc, doc *ui.CompletionDoc) {
	switch {
	case doc == nil:
		d.shown, d.scroll = nil, 0
	case d.shown != nil && d.shown.Text == doc.Text && d.shown.Markdown == doc.Markdown:
	default:
		e.insertComplete.docSeq++
		doc.ID = e.insertComplete.docSeq
		d.shown, d.scroll = doc, 0
	}
}

// armInsertDoc は、client c の補完 ic で、候補を選んでから completion.documentationDelayMs の後に説明の窓を出すタイマーを掛ける。
// completion.documentation が偽なら掛けない。遅れが 0 なら、すぐに出す。
//
// req: FR-434
func (e *Editor) armInsertDoc(c *clientView, ic *insertCompletion) {
	if !e.options.Get(option.CompletionDocumentation).Bool() {
		return
	}
	d := &ic.doc
	delay := time.Duration(e.options.Get(option.CompletionDocumentationDelayMs).Int()) * time.Millisecond
	if delay <= 0 {
		d.on = true
		return
	}
	gen, stop := d.gen, e.stop
	d.stop = e.afterFunc(delay, func() {
		select {
		case e.inspect <- func() { e.insertDocDue(c, ic, gen) }:
		case <-stop:
		}
	})
}

// insertDocDue は、説明の窓を出すまでの遅れが過ぎたときに、イベントループで呼ぶ。止めた後のタイマーの知らせ（世代が違う）は捨てる。
func (e *Editor) insertDocDue(c *clientView, ic *insertCompletion, gen uint64) {
	d := &ic.doc
	if c.detached || d.gen != gen || !d.hasSel {
		return
	}
	d.stop = nil
	d.on = true
}

// insertDocShown は、client の補完 ic の説明の窓を、直前の描画で置いたかを返す。置いたなら、窓の本文の行数と折り返した行の数も返す。
func (e session) insertDocShown(ic *insertCompletion) (height, total int, ok bool) {
	d := &ic.doc
	if !d.on || d.shown == nil || e.renderer == nil {
		return 0, 0, false
	}
	id, height, total, ok := e.renderer.CompletionDocView()
	if !ok || id != d.shown.ID {
		return 0, 0, false
	}
	return height, total, true
}

// insertDocKey は、一覧を出している間のキー k が、説明の窓を送るキー（<C-f>、<C-b>）で、窓を出していれば、説明を
// docScrollLines 行送って true を返す（FR-427）。窓を出していなければ false を返し、キーは元のキーとして働く。
//
// req: FR-427
func (e session) insertDocKey(ic *insertCompletion, k editcmd.Key) bool {
	step := 0
	switch k {
	case docScrollKeys[0]:
		step = docScrollLines
	case docScrollKeys[1]:
		step = -docScrollLines
	default:
		return false
	}
	height, total, ok := e.insertDocShown(ic)
	if !ok {
		return false
	}
	d := &ic.doc
	d.scroll = max(min(d.scroll+step, total-height), 0)
	return true
}

// toggleInsertDoc は、一覧を出している間の <C-@> で、説明の窓を出していれば閉じ、出していなければ待たずに出す（FR-427）。
// completion.documentation が偽でも出せる。
//
// req: FR-427
func (e session) toggleInsertDoc(ic *insertCompletion) {
	d := &ic.doc
	if _, _, shown := e.insertDocShown(ic); shown {
		d.stopTimer()
		d.on = false
		return
	}
	if _, ok := ic.comp.Selected(); !ok {
		return
	}
	d.stopTimer()
	d.on, d.scroll = true, 0 // 出し直した窓は、説明の先頭から出す
}

// uiInsertDoc は、対象の client の、補完の候補の説明の窓の描画の入力を作る。出さなければ nil である。
func (e session) uiInsertDoc() *ui.CompletionDoc {
	ic := e.icomp
	if ic == nil || !ic.doc.on || ic.doc.shown == nil || !e.insertMenuShown(ic, e.keyView()) {
		return nil
	}
	doc := *ic.doc.shown
	doc.Scroll = ic.doc.scroll
	return &doc
}
