package editor

import (
	"github.com/piplupflipper/vi-imitation/internal/command"
	"github.com/piplupflipper/vi-imitation/internal/ui"
)

// この節は、ポップアップの描画の入力（ui.Float）の組み立てである。

// floatFrame は、ポップアップ f の描画の入力を作る。
func (e *Editor) floatFrame(f *floatState) *ui.Float {
	st := f.bs.state
	view := &ui.Content{
		Text:        f.bs.buf,
		LineLayout:  e.lineLayout(f.bs, false),
		Margins:     e.marginsFor(st),
		Cursor:      st.Cursor(),
		Decorations: f.bs.decoView,
		Diagnostics: f.bs.uiDiagnostics(),
		Signs:       f.bs.uiSigns(),
		Wrap:        f.wrap,
	}
	if f.focused {
		view.Mode = uiMode(st.Mode())
		view.OperatorPending = st.Mode() == command.ModeNormal && st.Pending()
		if start, end, linewise, ok := st.Selection(); ok {
			view.Selection = ui.Selection{Active: true, Start: start, End: end, Linewise: linewise}
		}
	}
	fl := &ui.Float{
		ID: f.id, View: view, Title: f.title, Center: f.center, Focused: f.focused,
		CursorLine: f.kind == floatList || f.kind == floatTree,
		Wide:       f.kind == floatInput || f.kind == floatFinder,
		Switcher:   f.uiSwitcher(),
	}
	if f.help != nil {
		// 画面を差し替えるたびに窓の幅が変わらないように、上限の幅にする。
		fl.Wide, fl.Footer = true, helpFooter(f.help.width)
	}
	if f.kind == floatFinder {
		fl.List = &ui.Content{Text: f.list.buf, LineLayout: e.lineLayout(f.list, false), Cursor: f.list.state.Cursor(), Decorations: f.list.decoView}
		fl.ListCount = len(f.rows)
	}
	if f.kind == floatConsole {
		fl.Console = e.uiConsole(f)
		return fl
	}
	if e.previewShown(f) {
		// 出すかは previewShown で決め、ui は決めた窓の中を幅の規則で分ける。端末多重化ソフトのポップアップ（Fill）は、
		// 出すときに preview.windowWidthPercent % の幅で開いたので、その全体の幅も境目を超える。
		fl.Preview, fl.PreviewRule = e.uiPreview(f), e.previewRule()
		if fl.Preview.View != nil {
			// プレビューの中身は本文と同じバッファの表示なので、本文と同じ設定で折り返す（FR-156。#300 の決め）。
			fl.Preview.View.Wrap = e.lineWrap()
		}
	}
	return fl
}
