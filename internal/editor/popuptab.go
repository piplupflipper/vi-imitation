package editor

import (
	"errors"
	"fmt"
	"slices"

	"github.com/piplupflipper/vi-imitation/internal/command/ex"
)

// この節は、ポップアップの Ex コマンドとキーの動作と、タブとの行き来（:popup と :tabopen。FR-70）である。

// restoreTab は、:popup で縮めたバッファ bs を、読み込んでいる client のタブの並びの at 番目（縮める前の位置。並びに収まる範囲）へ戻す。
// カーソルのあるタブは変えない。
// ポップアップの中では閉じた範囲もすべて見せている（stateFolds）ので、戻してカーソルの行が隠れるときは、見えるまで開く。
//
// req: FR-468
func (e *Editor) restoreTab(bs *bufView, at int) {
	c := e.view
	if slices.Contains(c.tabs, bs) || !slices.Contains(e.bufs, bs.bufferState) {
		return
	}
	c.tabs = slices.Insert(c.tabs, min(max(at, 0), len(c.tabs)), bs)
	bs.place, bs.part = atTab, viewPart{}
	bs.state.ShowCursorLine()
}

// floatAction は、ポップアップの Ex コマンドとキーの動作（ex.ActionPopup）を行う。bs は、コマンドを打ったバッファである。
//
// req: FR-68, FR-70
func (e *Editor) floatAction(bs *bufView, a ex.Action) (outcome, error) {
	switch a.Popup {
	case ex.PopupFocus:
		f := e.float
		switch {
		case f == nil:
			return outcome{}, errors.New("ポップアップがありません")
		case f.focused && f.kind == floatConsole:
			// 書き足すテキストと入力の行の組では、出力と入力の行の間でフォーカスを移す（FR-274）。
			e.toggleConsoleFocus(f)
		case f.focused && e.previewShown(f):
			// プレビューを出している窓では、一覧（入力の行）とプレビューの間でフォーカスを移す（FR-149）。
			if err := e.togglePreviewFocus(f); err != nil {
				return outcome{}, err
			}
		case f.focused && f.center:
			// 中央のポップアップは、開いている間はそれだけを操作する（FR-68）。
			return outcome{}, errors.New("中央のポップアップからは移れません（<Esc> で閉じます）")
		case f.focused:
			e.unfocusFloat()
		default:
			e.focusFloat()
		}
		return movedTo(e.cur), nil
	case ex.PopupShrink:
		if err := e.shrinkTab(bs); err != nil {
			return outcome{}, err
		}
		return movedTo(bs), nil
	case ex.PopupExpand:
		return e.expandFloat()
	}
	return outcome{}, fmt.Errorf("未知のポップアップの操作 %d", a.Popup)
}

// shrinkTab は、:popup で、カーソルのあるタブ bs をポップアップへ縮める（FR-70）。
// バッファの番号、内容、未保存の変更、カーソルは変えない。縮めたバッファは、この client のタブとして数えたまま（atShrunk）
// タブの並びから外し、残ったタブのうち裏のタブ（無ければ隣のタブ）へ移ってから、画面の中央にフォーカスを入れて出す。
// ポップアップを閉じたら、タブの並びへ戻す。タブが 1 つだけなら縮めない。
//
// req: FR-70
func (e *Editor) shrinkTab(bs *bufView) error {
	if f := e.float; f != nil && f.focused {
		return errors.New("ポップアップの中では :popup を使えません")
	}
	c := e.view
	i := slices.Index(c.tabs, bs)
	if i < 0 || bs != e.cur {
		return fmt.Errorf("内部の誤り: カーソルのあるバッファ %d がタブにありません", bs.id)
	}
	if len(c.tabs) == 1 {
		return errors.New("タブが 1 つだけなので、ポップアップへ縮められません")
	}
	var next *bufView
	switch {
	case e.alt != nil && e.alt != bs && e.alt.tabOwner() == c && slices.Contains(c.tabs, e.alt):
		next = e.alt
	case i+1 < len(c.tabs):
		next = c.tabs[i+1]
	default:
		next = c.tabs[i-1]
	}
	e.enter(next.bufferState)
	c.tabs = slices.Delete(c.tabs, i, i+1)
	bs.place = atShrunk
	f := &floatState{floatContent: &floatContent{kind: floatText, bs: bs}, title: e.bufferName(bs.bufferState), shrunk: true, tabIndex: i, center: true, focused: true}
	e.openFloat(f)
	return nil
}

// expandFloat は、:tabopen で、読み込んでいる client のポップアップのバッファをタブへ広げる（FR-70、FR-110）。
//
//   - :popup で縮めたタブ: タブの並びへ戻し、そのタブへ移る
//   - 「ポップアップで見る」の写し: 写しを閉じ、本物のファイルを開いて移動先の位置へ移る。本物が別の client のタブなら、
//     その client のペインへフォーカスを移す（FR-63。editorOpen と同じ）
//   - 本体と拡張機能のテキスト（ヘルプ、ホバー）: そのバッファを新しいタブにする。拡張機能のポップアップなら view/closed を送る
//
// 一覧、木、入力の行はタブにできないので断る。
//
// req: FR-70, FR-110
func (e *Editor) expandFloat() (outcome, error) {
	f := e.float
	if f == nil {
		return outcome{}, errors.New("ポップアップがありません")
	}
	if !f.kind.traits().expandable || f.sw != nil {
		return outcome{}, errors.New("一覧、木、入力の行、出力と入力の行の組、切り替えの部品のポップアップはタブへ広げられません")
	}
	switch {
	case f.peek != nil:
		target := *f.peek
		e.closeFloat(true)
		_, _, out, err := e.openTarget(target)
		if out.stop == stopNone {
			out.next = e.cur // 本物がポップアップの下のタブなら、openTarget は移らない
		}
		return out, err
	case f.shrunk:
		f.shrunk = false
		e.closeFloat(true)
		e.restoreTab(f.bs, f.tabIndex)
		return e.enter(f.bs.bufferState), nil
	}
	f.scratch = false
	e.closeFloat(true)
	f.bs.role = roleFile
	return e.enter(f.bs.bufferState), nil
}
