package server

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/piplupflipper/vi-imitation/internal/editor"
	"github.com/piplupflipper/vi-imitation/internal/mux"
)

// resizePanes は、editor.Config.ResizePanes である（拡張機能の pane/resize。#736。FR-451）。
// server を起動した環境の端末多重化ソフトの層（mux.Resizer）で、panes のペイン（左から右へ隣り合う並び）の幅を変え、動かした後の各ペインの
// 桁数を返す。待つ上限はペインの分割と同じ（splitWait。tmux は 2 秒、herdr app は mod の結果を 40 秒）で、server の終わりで打ち切る。
//
// 端末多重化ソフトの外と herdr（CLI。mux.Resizer でない）と、resize を知らない古い herdr app の mod（mux.ErrHerdrAppModOutdated）は
// editor.ErrResizeUnsupported を、並んでいない・狙いが 1 桁に満たない（mux.ErrResizeLayout）は editor.ErrResizeLayout を包んだ誤りにする。
// herdr app の mod が入っていない（mux.ErrHerdrAppNoReply）などは、herdrHint の案内を足してそのまま返す。
//
// 動かし終えたら、herdr app の中では、見比べの版を開き直すときに戻す幅（leftWidths。#735）に、動かした後の幅を入れる（leftWidths.resized）。
// tmux の層は、左隣の幅の覚え（@vi_imitation_left）を層の中で覚え直す（mux.Tmux.ResizePanes）。
// herdr app の中では、調べるための記録に resize の行（ペインの端末の番地、指定、結果の桁、誤り、長さ、mod の diag）を書く。
// 書くのは桁数と端末の番地だけで、利用者の設定の値やパスは書かない。
//
// req: FR-451
func (s *Server) resizePanes(panes []editor.PaneResize) ([]int, error) {
	if !s.muxEnter() {
		return nil, errServerClosed
	}
	defer s.muxLeave()
	m := mux.Detect(os.Getenv)
	r, ok := m.(mux.Resizer)
	if m.Kind() == mux.KindNone || !ok {
		return nil, fmt.Errorf("%w (%s)", editor.ErrResizeUnsupported, m.Kind())
	}
	list := make([]mux.ResizePane, len(panes))
	for i, p := range panes {
		list[i] = mux.ResizePane{Pane: p.Pane, Cells: p.Cells, Percent: p.Percent}
	}
	// 処理中のペインの分割と、ほかの pane/resize の終わりを待ってから動かす（layoutMu。PR #743 のレビューの推奨 2）。
	// 動かしている間に頼まれた分割は、この終わりを待つ。待った分は、層の操作の期限（splitWait）に含めない。
	s.layoutMu.Lock()
	defer s.layoutMu.Unlock()
	ctx, cancel := context.WithTimeout(s.muxContext(), splitWait(m))
	defer cancel()
	var tm *mux.HerdrAppTiming
	if m.Kind() == mux.KindHerdrApp {
		tm = new(mux.HerdrAppTiming)
		ctx = mux.WithHerdrAppTiming(ctx, tm)
	}
	started := time.Now()
	cells, err := r.ResizePanes(ctx, list)
	if tm != nil {
		specs := make([]map[string]any, len(list))
		for i, p := range list {
			specs[i] = map[string]any{"terminal": p.Pane, "cells": p.Cells, "percent": p.Percent}
		}
		kv := append([]any{"panes", specs, "cells", cells, "err", err, "ms", time.Since(started).Milliseconds()}, timingKV(*tm)...)
		s.trace("resize", kv...)
	}
	switch {
	case err == nil:
	case errors.Is(err, mux.ErrHerdrAppModOutdated):
		return nil, fmt.Errorf("%w: %w", editor.ErrResizeUnsupported, herdrHint(err))
	case errors.Is(err, mux.ErrResizeLayout):
		return nil, fmt.Errorf("%w: %w", editor.ErrResizeLayout, err)
	default:
		return nil, herdrHint(err)
	}
	if s.leftWidths != nil && m.Kind() == mux.KindHerdrApp {
		cols := make(map[string]int, len(list))
		for i, p := range list {
			if i < len(cells) {
				cols[p.Pane] = cells[i]
			}
		}
		s.leftWidths.resized(cols)
	}
	return cells, nil
}
