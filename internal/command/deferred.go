package command

import (
	"errors"

	"github.com/piplupflipper/vi-imitation/internal/buffer"
	"github.com/piplupflipper/vi-imitation/internal/command/ex"
	"github.com/piplupflipper/vi-imitation/internal/command/target"
	"github.com/piplupflipper/vi-imitation/internal/editcmd"
	"github.com/piplupflipper/vi-imitation/internal/pattern"
)

// ErrStale は、保留した操作（Deferred）を適用しようとしたが、問い合わせたときからバッファかカーソルかモードが変わっていたので、
// 破棄したことを表す（FR-18）。
var ErrStale = errors.New("command: deferred result is stale")

// Deferred は、拡張機能が結果を保留した（ErrDeferred）操作である（FR-18）。
// 実行しようとした値と、問い合わせたときのバージョン番号とカーソルを持つ。
type Deferred struct {
	// Command は、実行しようとした編集コマンドの値である。
	Command editcmd.Command
	// Version は、問い合わせたときのバッファのバージョン番号である。
	Version uint64
	// Cursor は、問い合わせたとき（値を実行する前）のカーソルである。
	Cursor buffer.Position

	// mode と anchor と head は、値を実行する前のモードとビジュアルモードの選択の両端である。
	// ビジュアルモードのオペレーターは、選択を抜けてから問い合わせるので、適用のときに選択を戻す。
	mode         Mode
	anchor, head buffer.Position
	want         int
	// exCommand は、コマンドラインから呼んだ拡張機能のコマンドを保留したときの動作である。このとき Command は使わない。
	exCommand *ex.Action
	// replay は、再生中の問い合わせの結果を待つために止めた（ErrQueryPending）ときの、続けるための控えである（ResumeReplay）。
	replay *replaySnapshot
}

// replaySnapshot は、再生を止めたときの控えである（suspendQuery が作り、ResumeReplay が使う）。
type replaySnapshot struct {
	// join は、止める前の再生が作ったアンドゥの単位である。単位を作っていなければ tip が 0 で、つながない。
	join undoJoin
	// repeat は、止めたときのドットリピートの値などである。
	repeat repeatState
}

// repeatState は、client の間で引き継ぐ状態（TakeOverShared）のうち、レジスターを除いたものである。
// 再生を止めている間に別の client の操作で替わっても、再生の続きは止めたときの値で続ける（ResumeReplay、FinishShell、RestoreRepeat）。
// レジスターは、client の間で共有するもの（FR-58）として引き継いだ値のまま使う。
type repeatState struct {
	lastPattern    pattern.Pattern
	searchBackward bool
	cleared        *ex.ClearedHighlight
	lastSubstitute *ex.Substitution
	lastFind       target.Find
	dot            *editcmd.Command
	lastChange     *editcmd.Command
	dotVisual      visualExtent
	dotLines       dotLines
	lastPlayed     rune
	lastSurrounds  lastSurrounds
}

// repeatState は、s の repeatState を返す。
func (s *State) repeatState() repeatState {
	return repeatState{
		lastPattern: s.Ex.LastPattern, searchBackward: s.searchBackward, cleared: s.Ex.ClearedHighlight, lastSubstitute: s.Ex.LastSubstitute,
		lastFind: s.lastFind, dot: s.dot, lastChange: s.lastChange, dotVisual: s.dotVisual, dotLines: s.dotLines,
		lastPlayed: s.lastPlayed, lastSurrounds: s.lastSurrounds,
	}
}

// setRepeatState は、r を s に戻す。
func (s *State) setRepeatState(r repeatState) {
	s.Ex.LastPattern, s.searchBackward, s.Ex.LastSubstitute = r.lastPattern, r.searchBackward, r.lastSubstitute
	s.Ex.ClearedHighlight = r.cleared
	s.lastFind, s.dot, s.lastChange, s.dotVisual, s.lastPlayed = r.lastFind, r.dot, r.lastChange, r.dotVisual, r.lastPlayed
	s.dotLines, s.lastSurrounds = r.dotLines, r.lastSurrounds
}

// HeldRepeat は、再生を止めたときの、ドットリピートの値、直前の検索、直前の :s、直前の f、@@ のレジスターなどの控えである
// （State.HoldRepeat が作り、State.RestoreRepeat が使う）。レジスターは含まない。
type HeldRepeat struct{ repeat repeatState }

// HoldRepeat は、再生を止めた（ErrQueryPending）直後の値の控えを返す。
//
// 残りを続ける State は、止めた State と同じとは限らず、待つ間に別の client の値を引き継いで（TakeOverShared）いることがあるので、
// 呼び出し側（internal/editor）が、続けるか止める前に RestoreRepeat で戻す。
// 操作を実行し直す State には、ResumeReplay が Deferred の控えを戻す。その操作が別の State（待つ間に開いたポップアップ）へ移って
// 続くことがあるので、呼び出し側は、このときも移る先の State に戻す。
//
// req: FR-19
func (s *State) HoldRepeat() HeldRepeat { return HeldRepeat{repeat: s.repeatState()} }

// RestoreRepeat は、HoldRepeat の控え h をこの State に戻す（HoldRepeat の doc）。
//
// req: FR-19
func (s *State) RestoreRepeat(h HeldRepeat) { s.setRepeatState(h.repeat) }

// ApplyDeferred は、保留した操作 d を、届いた結果で実行し直す（FR-18、基本設計 5.4 の「期限が 0」）。
//
// 適用するのは、バッファのバージョン番号、カーソル、モードが、問い合わせたときと同じ場合だけである。
// 違えば何もせずに ErrStale を Result.Err で返す（結果を破棄する）。
// ビジュアルモードのオペレーターは、問い合わせの後にノーマルモードへ戻っているので、ノーマルモードであることを確かめ、選択を戻してから実行する。
//
// 実行は Feed と同じ経路を通るので、ドットリピートへの記録、オペレーターの後のカーソル、インサートモードへの移行も同じになる。
// ext は、この実行の間だけ State.Extensions の代わりに使う問い合わせ先で、保留した問い合わせには届いた結果を返す。
// 他の問い合わせ（拡張機能のテキストオブジェクトと拡張機能のオペレーターの組で、後の方）は、ふだんの実装へ回してよい。
// ext がまた ErrDeferred を返した場合は、新しい Deferred が Result に入る。
//
// req: FR-18
func (s *State) ApplyDeferred(d Deferred, ext Extensions) Result {
	s.res = Result{}
	if !s.deferredReady(d) {
		s.fail(ErrStale)
		return s.take()
	}
	saved := s.Extensions
	s.Extensions = ext
	defer func() { s.Extensions = saved }()
	s.rerunDeferred(d)
	return s.take()
}

// DetachShared は、この State が指す Shared を使い捨ての複製に差し替え、元の Shared へ戻す関数を返す。
// 戻すまでの間、この State でのレジスターやドットリピートの対象への書き込みは、ほかの State から見えず、戻すと捨てる。
//
// カーソルの無いバッファに、保留した操作の結果が後から届いたときに、呼び出し側（internal/editor）が ApplyDeferred の前後で使う。
// 利用者は別のバッファで操作を続けているので、消した文字列をレジスターの履歴の先頭に積むと、続けて打つ p が貼る文字列が替わる。
//
// req: FR-18, FR-51
func (s *State) DetachShared() (restore func()) {
	saved := s.Shared
	s.Shared = saved.clone()
	return func() { s.Shared = saved }
}

// deferredReady は、保留した操作 d を実行し直せるか（バッファのバージョン番号、カーソル、モードが保留したときと同じか）を返す。
func (s *State) deferredReady(d Deferred) bool {
	if s.buf.Version() != d.Version || s.cursor != d.Cursor {
		return false
	}
	switch {
	case d.visualOperator():
		// ビジュアルモードのオペレーターは、問い合わせる前に選択を抜けている。
		return s.mode == ModeNormal
	case d.mode.visual():
		return s.mode == d.mode && s.visual.anchor == d.anchor && s.visual.head == d.head
	case d.mode == ModeInsert:
		// インサートモードで保留するのは、keymap の Ex コマンド（FR-154）で呼んだ拡張機能のコマンドだけである。
		return s.mode == ModeInsert
	default:
		return s.mode == ModeNormal
	}
}

// visualOperator は、d がビジュアルモードのオペレーターであるかを返す。
func (d Deferred) visualOperator() bool {
	return d.mode.visual() && d.Command.Kind == editcmd.KindOperator
}

// rerunDeferred は、保留した操作 d を、State.Extensions で実行し直す。deferredReady を確かめてから呼ぶ。
// ビジュアルモードのオペレーターは、選択を戻してから実行する。
func (s *State) rerunDeferred(d Deferred) {
	if d.visualOperator() {
		s.mode = d.mode
		s.visual.anchor, s.visual.head = d.anchor, d.head
		s.want = d.want
		s.parser.SetVisual(true)
	}
	if d.exCommand != nil {
		s.runExtCommand(*d.exCommand)
	} else {
		s.run(d.Command)
	}
}
