package editor

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"sort"
	"strings"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/internal/buffer"
	"github.com/piplupflipper/vi-imitation/internal/command"
	"github.com/piplupflipper/vi-imitation/internal/exthost"
	"github.com/piplupflipper/vi-imitation/internal/ui"
)

var noMessage = ui.Message{}

func infoMessage(text string) ui.Message { return ui.Message{Text: text, Level: ui.MessageInfo} }

func warnMessage(text string) ui.Message { return ui.Message{Text: text, Level: ui.MessageWarning} }

// syncChanges は、changes のうち、まだ exthost へ知らせていないものを知らせる（FR-16）。
func (e *Editor) syncChanges(bs *bufferState, changes []buffer.Change) {
	for _, ch := range changes {
		e.commitChange(bs, ch)
	}
}

// commitChange は、バッファに適用した変更 ch を、exthost へ差分で送り（FR-16）、診断と印をずらし、履歴に覚える。
// 既に知らせた変更（ch.After がバージョン番号の記録 sent 以下）は何もしない。
// マクロの再生の途中で問い合わせる前に送った変更が、Feed の結果にもう一度入っているためである。
//
// req: FR-16
func (e *Editor) commitChange(bs *bufferState, ch buffer.Change) {
	if ch.After <= bs.sent || ch.Before == ch.After {
		return
	}
	if err := e.host.ChangeBuffer(bs.id, ch); err != nil {
		e.log.Error("buffer/change を送れない", "buffer", bs.id, "err", err)
	}
	bs.sent = ch.After
	e.syncFinalNewline(bs)
	if e.host.Withheld(bs.id) {
		// 不正な UTF-8 が入るか、大きすぎて、拡張機能へ送らなくなった（基本設計 5.3）。
		// 拡張機能は新しい一覧を送ってこないので、古い表示のデータを消す。
		e.clearWithheld(bs)
		e.warnTooLarge(bs)
	}
	for i := range displayKinds {
		displayKinds[i].shift(bs, ch)
	}
	e.shiftJumps(bs, ch)
	bs.shiftSnippets(ch)
	bs.history = append(bs.history, ch)
	if n := len(bs.history); n > maxHistory {
		bs.history = append([]buffer.Change(nil), bs.history[n-maxHistory:]...)
	}
}

// editsSince は、バージョン番号 v から現在までの編集を、適用した順に返す。
// v が覚えている変更の範囲より古いか、現在より新しければ ok が false である。
func (bs *bufferState) editsSince(v uint64) (eds []buffer.Edit, ok bool) {
	chs, ok := bs.changesSince(v)
	for _, c := range chs {
		eds = append(eds, c.Edits...)
	}
	return eds, ok
}

// changesSince は、editsSince の編集を、適用した変更の並びのまま返す。返したスライスは書き換えない。
func (bs *bufferState) changesSince(v uint64) (chs []buffer.Change, ok bool) {
	cur := bs.buf.Version()
	switch {
	case v == cur:
		return nil, true
	case v > cur:
		return nil, false
	}
	for i, ch := range bs.history {
		if ch.Before == v {
			return bs.history[i:], true
		}
	}
	return nil, false
}

// shiftPos は、位置 p を、編集 ed の後のテキストの位置へずらす（基本設計 6.7 の表示のデータ。command.ShiftPosition）。
func shiftPos(p buffer.Position, ed buffer.Edit) buffer.Position { return command.ShiftPosition(p, ed) }

// shiftAll は、位置 p を編集の列 eds で順にずらす。
func shiftAll(p buffer.Position, eds []buffer.Edit) buffer.Position {
	for _, ed := range eds {
		p = shiftPos(p, ed)
	}
	return p
}

func shiftExtRange(r ext.Range, eds []buffer.Edit) ext.Range {
	return ext.Range{Start: toExtPos(shiftAll(fromExtPos(r.Start), eds)), End: toExtPos(shiftAll(fromExtPos(r.End), eds))}
}

// shiftDiagnostics は、診断の範囲を編集の列でずらした写しを返す。
func shiftDiagnostics(ds []ext.Diagnostic, eds []buffer.Edit) []ext.Diagnostic {
	out := make([]ext.Diagnostic, len(ds))
	for i, d := range ds {
		d.Range = shiftExtRange(d.Range, eds)
		out[i] = d
	}
	return out
}

// shiftSigns は、行の印を編集の列でずらした写しを返す。印は行の先頭の位置として扱う。
func shiftSigns(ss []ext.Sign, eds []buffer.Edit) []ext.Sign {
	out := make([]ext.Sign, len(ss))
	for i, s := range ss {
		s.Line = shiftAll(buffer.Position{Line: s.Line}, eds).Line
		out[i] = s
	}
	return out
}

// shiftAllDiagnostics は、バッファ bs のすべての拡張機能の診断を、適用した変更 ch の編集に合わせてずらす。
func (bs *bufferState) shiftAllDiagnostics(ch buffer.Change) {
	for id, ds := range bs.diagnostics {
		bs.diagnostics[id] = shiftDiagnostics(ds, ch.Edits)
	}
}

// removeDiagnostics は、拡張機能 extID の診断を消す。
func (bs *bufferState) removeDiagnostics(extID string) { delete(bs.diagnostics, extID) }

// clearDiagnostics は、バッファ bs のすべての診断を消す。
func (bs *bufferState) clearDiagnostics() { clear(bs.diagnostics) }

// shiftAllSigns は、バッファ bs のすべての拡張機能の行の印を、適用した変更 ch の編集に合わせてずらす。
func (bs *bufferState) shiftAllSigns(ch buffer.Change) {
	for id, ss := range bs.signs {
		bs.signs[id] = shiftSigns(ss, ch.Edits)
	}
}

// removeSigns は、拡張機能 extID の行の印を消す。
func (bs *bufferState) removeSigns(extID string) { delete(bs.signs, extID) }

// clearSigns は、バッファ bs のすべての行の印を消す。
func (bs *bufferState) clearSigns() { clear(bs.signs) }

// tooLargeReason は、大きすぎて拡張機能へ送っていないバッファで、拡張機能の操作が使えない理由の文言である（errWithheld）。
const tooLargeReason = "このバッファは大きすぎるので、拡張機能へ送っていません"

// warnTooLarge は、バッファ bs が大きすぎて拡張機能へ送らないこと（exthost.WithheldTooLarge。#385）を、
// バッファごとに 1 回だけ警告で知らせ、メッセージの履歴に残す（FR-346）。
// 構文の色付け、LSP、整形、git の差分の印などが黙って働かないと、利用者は拡張機能の不具合と区別できないためである。
// 送っているバッファと、不正な UTF-8 のために送っていないバッファでは何もしない。
// 開いたとき（initState）、編集で上限を超えたとき（commitChange）、パスが変わったとき（notifyBufferAttrs）に呼ぶ。
// 上限を下回って送り直した後にもう一度超えても、2 回目は知らせない。
//
// req: FR-346
func (e *Editor) warnTooLarge(bs *bufferState) {
	if bs.toldTooLarge || e.host == nil || e.host.WithheldReason(bs.id) != exthost.WithheldTooLarge {
		return
	}
	bs.toldTooLarge = true
	limit := cmp.Or(e.cfg.Host.MaxBufferMessageBytes, exthost.DefaultMaxBufferMessageBytes)
	m := warnMessage(fmt.Sprintf("警告: %s は大きすぎる（拡張機能へ送る 1 件の上限 %s を超える）ので、拡張機能へ送りません。"+
		"このバッファでは拡張機能の機能（構文の色付け、LSP、整形、git など）が働きません", e.shortName(bs), formatBytes(limit)))
	e.noteMessage(m)
	// 起動の引数の最初のファイルでは、まだカーソルのあるバッファが無い（newBuffer が e.cur を決める前に initState を呼ぶ）。
	if e.cur == nil || !e.keepsHitEnter() {
		e.message = m
	}
}

// formatBytes は、バイト数 n を、MiB で割り切れれば "64 MiB" の形に、そうでなければ "4096 バイト" の形にする。
func formatBytes(n int) string {
	if n >= 1<<20 && n%(1<<20) == 0 {
		return fmt.Sprintf("%d MiB", n>>20)
	}
	return fmt.Sprintf("%d バイト", n)
}

// clearWithheld は、拡張機能へ送っていないバッファ bs（不正な UTF-8 を含むもの、大きすぎるもの。基本設計 5.3）の、
// すべての拡張機能の色と診断と印を消す。
// 送らない間は拡張機能から新しい一覧が届かず、古い一覧が残ると、本文と合わなくなっていく（編集でずらしても、拡張機能が付け直す色や診断は来ない）。
func (e *Editor) clearWithheld(bs *bufferState) {
	for _, k := range displayKindsEdgeLast {
		k.clear(bs)
	}
}

// withheldBuffer は、id のバッファを拡張機能へ送っていない（不正な UTF-8 を含む）かを返す。
// 送っていない間に届いた表示のデータは、送る前の版か、buffer/close と行き違ったものなので捨てる（基本設計 5.3）。
// 拡張機能を持たない Editor（表示のデータだけを試すテスト）では host が nil なので、送っていないものは無い。
func (e *Editor) withheldBuffer(id ext.BufferID) bool {
	return e.host != nil && e.host.Withheld(id)
}

// displayEdits は、拡張機能から届いた表示のデータ（診断、印）の一覧を持つかを、バージョン番号 v で決める（基本設計 6.7 の表）。
// 持つなら、v から現在までの編集（ずらしに使う）と true を返す。
//
// 現在より新しい v は、空の一覧でも捨てる（拡張機能の誤り）。
// 空の一覧（empty が true）は、v が覚えている編集の範囲より古くても受け付け、編集は返さない。
// 空の一覧はずらす位置を持たないので、どの版から計算しても結果は同じだからである。
// 捨てると、拡張機能は空の一覧を送り直さないので、古い一覧が残り続ける
// （#267。:set filetype=text の直後にマクロで 100 を超える編集が続くと、LSP の拡張機能が送る空の診断が古い版になった）。
// 空でない一覧は、覚えている編集の範囲より古ければ捨てる（editsSince）。
//
// req: FR-30
func (bs *bufferState) displayEdits(v ext.Version, empty bool) ([]buffer.Edit, bool) {
	if uint64(v) > bs.buf.Version() {
		return nil, false
	}
	if empty {
		return nil, true
	}
	return bs.editsSince(uint64(v))
}

// setDiagnostics は、diagnostic/set の一覧を、バージョン番号に応じてずらすか捨てて持つ（displayEdits、基本設計 6.7 の表）。
// 空の一覧はその組の一覧を消す。持ったかを返す。拡張機能へ送っていないバッファの一覧は捨てる（withheldBuffer）。
//
// req: FR-30
func (e *Editor) setDiagnostics(extID string, p ext.DiagnosticSetParams) bool {
	bs := e.findBuffer(p.Buffer)
	if bs == nil || e.withheldBuffer(p.Buffer) {
		return false
	}
	eds, ok := bs.displayEdits(p.Version, len(p.Diagnostics) == 0)
	if !ok {
		return false
	}
	if len(p.Diagnostics) == 0 {
		delete(bs.diagnostics, extID)
		return true
	}
	bs.diagnostics[extID] = shiftDiagnostics(p.Diagnostics, eds)
	return true
}

// setSigns は、sign/set の一覧を、diagnostic/set と同じ規則で持つ（displayEdits）。
func (e *Editor) setSigns(extID string, p ext.SignSetParams) bool {
	bs := e.findBuffer(p.Buffer)
	if bs == nil || e.withheldBuffer(p.Buffer) {
		return false
	}
	eds, ok := bs.displayEdits(p.Version, len(p.Signs) == 0)
	if !ok {
		return false
	}
	if len(p.Signs) == 0 {
		delete(bs.signs, extID)
		return true
	}
	bs.signs[extID] = shiftSigns(p.Signs, eds)
	return true
}

// clearExtension は、異常で終わった拡張機能の表示のデータを、すべてのバッファから消す（基本設計 6.7）。
// ステータス行の部品の中身と、窓の上端の帯（window.go。FR-237）も消す。進み具合は、状態の変化を取っておいたかで消す時が違うので、呼び出し側（stateChange）が消す。
func (e *Editor) clearExtension(extID string) {
	e.clearStatusParts(extID)
	e.clearBands(extID)
	for _, bs := range e.bufs {
		for _, k := range displayKindsEdgeLast {
			k.remove(bs, extID)
		}
	}
}

// severityRank は、診断の重要度の順位である。大きいほど重い。
var severityRank = map[ext.DiagnosticSeverity]int{
	ext.SeverityError: 4, ext.SeverityWarning: 3, ext.SeverityInfo: 2, ext.SeverityHint: 1,
}

// cursorDiagnostic は、カーソルの行の診断の本文を、メッセージの行に出す形で返す。無ければ ok が false である。
//
// 診断の本文（diagnostic/set の message）は、下線と印だけでは読めないので、カーソルをその行へ動かしたときに
// メッセージの行へ出す（Vim の ALE や Neovim の vim.diagnostic.open_float に当たる表示。名前は仮。#132）。
// 行に複数の診断があれば、カーソルの位置を範囲に含むものを先に、その中で重いものを選ぶ。
// 行に掛かるかは、ポップアップ（FR-171）と同じ diagnosticSpanOf で決める（行の先頭で終わる範囲は、終わりの行に掛からない）。
// 本文は "E gopls: 本文" の形で、先頭の文字は印の列の表記と同じ重要度の頭文字である。
//
// req: FR-30
func (bs *bufferState) cursorDiagnostic(cur ext.Position) (ui.Message, bool) {
	var best *ext.Diagnostic
	bestKey := [2]int{}
	for _, id := range slices.Sorted(maps.Keys(bs.diagnostics)) {
		for i := range bs.diagnostics[id] {
			d := &bs.diagnostics[id][i]
			span := diagnosticSpanOf(d.Range)
			s, e := span.r.Start, span.r.End
			if cur.Line < span.first || cur.Line > span.last {
				continue
			}
			covers := 0
			afterStart := cur.Line > s.Line || cur.Byte >= s.Byte
			beforeEnd := cur.Line < e.Line || cur.Byte < e.Byte || (s == e && cur.Byte == e.Byte)
			if afterStart && beforeEnd {
				covers = 1
			}
			key := [2]int{covers, severityRank[d.Severity]}
			if best == nil || key[0] > bestKey[0] || (key[0] == bestKey[0] && key[1] > bestKey[1]) {
				best, bestKey = d, key
			}
		}
	}
	if best == nil {
		return ui.Message{}, false
	}
	// 本文の空白の並び（改行と、続く行の頭のタブを含む）は、空白 1 つに詰めて 1 行にする。gopls の型検査の診断は
	// "not enough arguments in call to f\n\thave ()\n\twant (int)" のように改行を含み、そのまま出すと
	// メッセージの行が上へ広がり、カーソルを動かすたびにステータス行とカーソルの行を覆う（PR #134 のレビュー）。
	text := strings.Join(strings.Fields(best.Message), " ")
	if best.Source != "" {
		text = best.Source + ": " + text
	}
	sev := strings.ToUpper(string(best.Severity))
	if sev != "" {
		text = sev[:1] + " " + text
	}
	level := ui.MessageInfo
	if severityRank[best.Severity] >= severityRank[ext.SeverityWarning] {
		// error も警告の色にする。カーソルを動かすたびに出る表示なので、操作の失敗（赤の背景）と見分ける。
		level = ui.MessageWarning
	}
	return ui.Message{Text: text, Level: level}, true
}

// uiSigns は、バッファの行の印を描画の形にする。1 つの行の印の優先順位は ui が決める。
func (bs *bufferState) uiSigns() []ui.Sign {
	var out []ui.Sign
	for _, id := range slices.Sorted(maps.Keys(bs.signs)) {
		for _, s := range bs.signs[id] {
			out = append(out, ui.Sign{Line: s.Line, Kind: ui.SignKind(s.Kind)})
		}
	}
	return out
}

// uiDiagnostics は、バッファの診断を描画の形にする。
func (bs *bufferState) uiDiagnostics() []ui.Diagnostic {
	var out []ui.Diagnostic
	ids := make([]string, 0, len(bs.diagnostics))
	for id := range bs.diagnostics {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		for _, d := range bs.diagnostics[id] {
			out = append(out, ui.Diagnostic{Range: fromExtRange(d.Range), Severity: ui.Severity(d.Severity)})
		}
	}
	return out
}
