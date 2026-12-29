package command

import "github.com/piplupflipper/vi-imitation/internal/buffer"

// この節は、マクロの再生が部品（拡張機能のポップアップとペイン）を経由して元のバッファへ戻ったときに、戻った後の変更を、部品へ移る前の
// 変更と同じアンドゥの単位へつなぐ控えを持つ（FR-07、FR-19。#698）。
//
// 再生は、部品へ移るたびと、部品のキーの応答（view/keySync、view/selectSync）を待つたびに止まり、続きは別の State の ContinueReplay が
// 行う。止めた操作を実行し直す待ち（ResumeReplay の Deferred）と違い、続ける State が止めた State と同じとは限らないので、
// 控えは再生の残り（ReplaySegment.undo）が運ぶ。つなぐ手段は、ほかの待ちと同じ buffer.Buffer.JoinUndoGroup である。
//
// 部品でない別のバッファ（タブ）で続けたら、控えを捨てる。Vim 9.1 は、マクロの途中で :bn と :bp を打って戻った後の変更を、
// 別のアンドゥの単位にする（2026-12-29 に確認）。

// replayUndo は、いちばん外側の 1 回の再生が、最後に止まったタブのバッファに作ったアンドゥの単位の控えである。
// 再生の始まり（play）で作り、その再生の残りの区切りのすべてが同じものを指す。
type replayUndo struct {
	// buf は、単位を作ったバッファである。nil なら控えは無い。
	buf *buffer.Buffer
	// join は、つなぐ単位である。
	join undoJoin
}

// segmentsUndo は、再生の残り segs が運ぶ控えを返す。無ければ空の控えを作る。
// 呼び出し側（internal/editor の selectedReplayRest）が先頭に足した区切りは控えを持たないので、持っている最初のものを返す。
func segmentsUndo(segs []ReplaySegment) *replayUndo {
	for _, seg := range segs {
		if seg.undo != nil {
			return seg.undo
		}
	}
	return &replayUndo{}
}

// inComponent は、この State のバッファが部品のものかを返す（State.Component）。
func (s *State) inComponent() bool { return s.Component != nil && s.Component() }

// beginContinuedGroup は、再生の続き（ContinueReplay）の変更をまとめるアンドゥのグループを開き、playUndoStart を決める。
// 控え（playUndo）がこのバッファのもので、その単位が履歴の末尾のままなら、そこへつなぐ。部品でない別のバッファなら、控えを捨てる。
//
// req: FR-07
func (s *State) beginContinuedGroup() {
	u := s.playUndo
	if u.buf == s.buf {
		// つなげなくても（部品にいる間に拡張機能がこのバッファを変えた）、JoinUndoGroup は新しいグループを開く。
		if s.buf.JoinUndoGroup(u.join.tip) {
			s.playUndoStart = u.join.start
			return
		}
	} else {
		if !s.inComponent() {
			*u = replayUndo{}
		}
		s.buf.BeginUndoGroup()
	}
	s.playUndoStart = s.buf.UndoSeq()
}

// replayUnit は、アンドゥの履歴の末尾の単位を、いちばん外側の再生が作っていれば、それをつなぐ単位として返す。作っていなければ 0 を返す。
// 再生が u で前の変更を取り消した後の末尾は、再生より前の変更の単位なので返さない。返すと、続きの変更が、再生より前の変更と
// 1 つの単位になり、1 回の u で両方が戻る。
// u と <C-r> は playUndoStart を進める（actUndo）ので、再生が作った単位でも、その後に u か <C-r> を打っていれば返さない。
func (s *State) replayUnit() undoJoin {
	if tip := s.buf.UndoTip(); tip > s.playUndoStart {
		return undoJoin{tip: tip, start: s.playUndoStart}
	}
	return undoJoin{}
}

// noteReplayUndo は、いちばん外側の再生（play、ContinueReplay、ResumeReplay）が、続きのある理由で止まった（suspendsReplay）ときに、
// その再生がこのバッファに作った単位を控える。部品のバッファでは、元のタブの控えを残すために何もしない。
func (s *State) noteReplayUndo() {
	if s.playDepth > 0 || !suspendsReplay(s.res.Err) || s.inComponent() {
		return
	}
	*s.playUndo = replayUndo{}
	if j := s.replayUnit(); j.tip != 0 {
		*s.playUndo = replayUndo{buf: s.buf, join: j}
	}
}
