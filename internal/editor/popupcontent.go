package editor

import (
	"slices"
	"strings"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/internal/buffer"
	"github.com/piplupflipper/vi-imitation/internal/exthost"
)

// この節は、部品とファインダーのポップアップの組み立てと、その中身の置き換えである。

// popupDecorationOwner は、ポップアップの部品の色を付ける範囲を、バッファの構文の色に入れるときの持ち主の名前である。
// 拡張機能の ID は空白を含まないので（ext.Manifest.Validate）、拡張機能の decoration/set と重ならない。
const popupDecorationOwner = " popup"

// newPopupBuffer は、部品のためのファイルでないバッファを作り、読み込んでいる client の、部品の表示を返す。
// text を中身にし、readOnly なら編集を禁止する（FR-88）。どのタブにもしない。部品のどこに出すかは、部品を開くときに決まる（placeViews）。
func (e *Editor) newPopupBuffer(title, text, fileType string, readOnly bool) *bufView {
	b := buffer.New(text)
	b.SetFixEndOfLine(e.fixEOL)
	b.SetReadOnly(readOnly)
	bs := e.addBuffer(b, "", fileType)
	bs.title, bs.role = title, roleComponent
	return e.newView(bs, e.view, atFloat)
}

// initExpanded は、木の項目の開閉の状態を m に入れる。ext.ViewItem.Expanded を書いた項目はそれに従い、
// 省いた項目は、前の状態 prev に同じ ID があればその状態を保ち、無ければ閉じる
// （view/update で送り直しても利用者が開閉した項目を保ち、拡張機能からも開ける。PR #242 のレビューの必須 2 と再レビューの推奨 1）。
func initExpanded(items []ext.ViewItem, prev, m map[string]bool) {
	for _, it := range items {
		switch {
		case it.Expanded != nil:
			m[it.ID] = *it.Expanded
		default:
			m[it.ID] = prev[it.ID]
		}
		initExpanded(it.Children, prev, m)
	}
}

// setFloatContent は、ポップアップ f のバッファの中身を部品 c にする。
// 一覧と木では、カーソルのあった項目の ID が c にもあればその行へカーソルを置き、無ければ行の番号を行数に収まる範囲で保つ。
// 木の開閉の状態は、前の木にあった ID の項目はそのまま保ち、新しい ID の項目は c の Expanded にする（PR #242 のレビューの必須 2）。
// テキストでは、カーソルが最後の行にあれば新しい中身の最後の行へ置く（末尾を追う）。
// 中身を替えるのは、編集の禁止の判定を通らない読み直しの入り口で行う（基本設計 4.6 の「ファイルでないバッファの中身の更新」）。
func (e *Editor) setFloatContent(f *floatState, c ext.ViewComponent) {
	if f.kind == floatConsole {
		e.setConsoleContent(f, c)
		return
	}
	f.hasPreview = c.HasPreview()
	if c.Kind == ext.ViewTree {
		f.tree = c.Items
		m := map[string]bool{}
		initExpanded(c.Items, f.expanded, m)
		f.expanded = m
	}
	e.drawFloatContent(f, c)
}

// drawFloatContent は、setFloatContent の、木の開閉の状態（f.expanded）を c から決め直さない形である。
// 利用者が木の項目を開閉した後に、今の開閉の状態で行を作り直すのに使う（selectFloat）。
// c の Expanded を読み直すと、前の view/update で拡張機能が書いた Expanded で、利用者の開閉を戻してしまうためである（#286 で見つかった）。
func (e *Editor) drawFloatContent(f *floatState, c ext.ViewComponent) {
	cursor := f.bs.state.Cursor()
	curID := ""
	if cursor.Line < len(f.rows) {
		curID = f.rows[cursor.Line].id
	}
	// テキストで、カーソルが最後の行にあれば（末尾を見ていれば）、書き足した後も最後の行へ置き、表示が末尾を追うようにする
	// （デバッグ対象の出力と ACP の返答のペイン。FR-108、FR-111。PR #248 のレビューの推奨 2）。
	// ext.ViewComponent.Tail なら、カーソルの位置に依らず最後の行へ置く（写しの付け替え。FR-272）。
	follow := f.kind == floatText && (cursor.Line >= f.bs.buf.LineCount()-1 || c.Tail)
	lines, rows, decs := floatLines(c, f.expanded, e.itemIcons(f.iconColumnFor(c.Items)))
	f.rows = rows
	e.reload(f.bs.bufferState, buffer.New(floatBufferText(lines)))
	line := min(cursor.Line, f.bs.buf.LineCount()-1)
	if follow {
		line = f.bs.buf.LineCount() - 1
	}
	if i := slices.IndexFunc(rows, func(r floatRow) bool { return r.id == curID }); curID != "" && i >= 0 {
		// 一覧と木では、カーソルのあった項目の行へカーソルを置く（行が増減しても同じ項目を指す）。
		line = i
	}
	if i := cursorRow(c, rows); i >= 0 {
		// 拡張機能がカーソルを置く項目を指定した（ext.ViewComponent.Cursor。ファイラの今のファイル、h の親）。
		line = i
	}
	f.bs.state.SetCursor(buffer.Position{Line: line, Byte: min(cursor.Byte, len(f.bs.buf.Line(line)))})
	if c.Kind == ext.ViewInput {
		f.input = c.Text
	}
	if c.Kind == ext.ViewText {
		f.textEOL = strings.HasSuffix(c.Text, "\n")
		f.textLines = textLineMap(c)
	}
	f.decsOwned, f.followHeld = false, false
	e.setPopupDecorations(f.bs.bufferState, decs)
}

// setPopupDecorations は、ポップアップのバッファ bs の色を付ける範囲を decs にする。
func (e *Editor) setPopupDecorations(bs *bufferState, decs []ext.Decoration) {
	e.receiveDisplay(&exthost.DecorationSet{
		Extension: popupDecorationOwner,
		Params:    ext.DecorationSetParams{Buffer: bs.id, Version: ext.Version(bs.buf.Version()), Decorations: decs},
	})
}

// newComponentFloat は、部品 c を中身にしたポップアップを作る。ext は持ち主の拡張機能の ID（本体の部品なら空）である。
// 開くのは呼び出し側が openFloat で行う。
func (e *Editor) newComponentFloat(c ext.ViewComponent, extID string) *floatState {
	f := &floatState{floatContent: &floatContent{itemState: itemState{hasPreview: c.HasPreview()}}, ext: extID, title: c.Title, scratch: true}
	switch c.Kind {
	case ext.ViewList:
		f.kind = floatList
	case ext.ViewTree:
		f.kind = floatTree
		f.expanded = map[string]bool{}
		initExpanded(c.Items, nil, f.expanded)
		f.tree = c.Items
	case ext.ViewInput:
		f.kind = floatInput
		f.input = c.Text
	case ext.ViewFinder:
		return e.newFinderFloat(c, extID)
	case ext.ViewConsole:
		return e.newConsoleFloat(c, extID)
	case ext.ViewSwitcher:
		return e.newSwitcherFloat(c, extID)
	case ext.ViewText:
		f.textEOL = strings.HasSuffix(c.Text, "\n")
		f.textLines = textLineMap(c)
	}
	lines, rows, decs := floatLines(c, f.expanded, e.itemIcons(f.iconColumnFor(c.Items)))
	f.rows = rows
	title := c.Title
	if title == "" {
		title = "[ポップアップ]"
	}
	f.bs = e.newPopupBuffer(title, floatBufferText(lines), "", f.kind != floatInput)
	if len(decs) > 0 {
		e.setPopupDecorations(f.bs.bufferState, decs)
	}
	if f.kind == floatInput {
		f.bs.state.SetCursor(buffer.Position{Byte: len(c.Text)})
	}
	if i := cursorRow(c, rows); i >= 0 {
		f.bs.state.SetCursor(buffer.Position{Line: i})
	}
	if c.Kind == ext.ViewText && c.Tail {
		// 末尾から見せて追従させて始める（写しから開き直した出力。FR-272、FR-273）。
		// req: FR-273
		f.bs.state.SetCursor(buffer.Position{Line: f.bs.buf.LineCount() - 1})
	}
	return f
}

// cursorRow は、一覧と木の部品 c の Cursor（ext.ViewComponent.Cursor）の項目の行の番号を rows から返す。
// 一覧と木でないか、Cursor が空か、その項目が rows に無い（閉じた木の項目の子にある）なら -1 を返す。
func cursorRow(c ext.ViewComponent, rows []floatRow) int {
	if c.Cursor == "" || (c.Kind != ext.ViewList && c.Kind != ext.ViewTree) {
		return -1
	}
	return slices.IndexFunc(rows, func(r floatRow) bool { return r.id == c.Cursor })
}

// finderBufferName は、ファインダーの入力の行と一覧のバッファの名前である（仮）。
const finderBufferName = "[ファインダー]"

// newFinderFloat は、ファインダーの部品 c（ext.ViewFinder）を中身にしたポップアップを作る（FR-106）。
// 入力の行のバッファ（bs。編集できる）と一覧のバッファ（list。編集を禁止したファイルでないバッファ）の 2 つを作る。
// キーを受けるのは入力の行で、一覧のカーソルは finderKey が動かす。置き場所は常に中央で、開いた時点でフォーカスを入れる（popupOpenRequest）。
func (e *Editor) newFinderFloat(c ext.ViewComponent, extID string) *floatState {
	ct := &floatContent{kind: floatFinder, itemState: itemState{hasPreview: c.HasPreview()}, lineState: lineState{input: c.Text}}
	f := &floatState{floatContent: ct, ext: extID, title: c.Title, scratch: true}
	// バッファの名前（ステータス行に出る）は、件数を含みうる見出しにせず、決まった名前にする（見出しは view/update で変わるため。
	// PR #249 のレビューの推奨 7）。
	f.bs = e.newPopupBuffer(finderBufferName, c.Text, "", false)
	f.bs.state.SetCursor(buffer.Position{Byte: len(c.Text)})
	f.list = e.newPopupBuffer(finderBufferName, "", "", true)
	e.setFinderList(f, c.Items, true)
	return f
}

// setFinderList は、ファインダー f の一覧を items にする。top なら一覧のカーソルを先頭の項目へ置き、
// そうでなければカーソルのあった項目の ID が items にもあればその行へ、無ければ行の番号を行数に収まる範囲で保つ。
func (e *Editor) setFinderList(f *floatState, items []ext.ViewItem, top bool) {
	curID := floatItem(f)
	line := f.list.state.Cursor().Line
	lines, rows, decs := floatLines(ext.ViewComponent{Kind: ext.ViewFinder, Items: items}, nil, e.itemIcons(f.iconColumnFor(items)))
	f.rows = rows
	e.reload(f.list.bufferState, buffer.New(strings.Join(lines, "\n")))
	switch {
	case top:
		line = 0
	case curID != "":
		if i := slices.IndexFunc(rows, func(r floatRow) bool { return r.id == curID }); i >= 0 {
			line = i
		}
	}
	f.list.state.SetCursor(buffer.Position{Line: min(line, max(len(rows)-1, 0))})
	e.setPopupDecorations(f.list.bufferState, decs)
}

// componentKind は、部品の種類を floatKind にする。
func componentKind(k ext.ViewKind) floatKind {
	switch k {
	case ext.ViewList:
		return floatList
	case ext.ViewTree:
		return floatTree
	case ext.ViewInput:
		return floatInput
	case ext.ViewFinder:
		return floatFinder
	case ext.ViewConsole:
		return floatConsole
	case ext.ViewText, ext.ViewSwitcher:
		// 切り替えの部品の種類は、選んでいる子の種類で持つ（switcher.go）。呼び出し側が切り替えの部品を先に分ける。
	}
	return floatText
}
