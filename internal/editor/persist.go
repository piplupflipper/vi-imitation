package editor

import (
	"crypto/sha256"
	"errors"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/piplupflipper/vi-imitation/internal/buffer"
	"github.com/piplupflipper/vi-imitation/internal/command"
	"github.com/piplupflipper/vi-imitation/internal/option"
	"github.com/piplupflipper/vi-imitation/internal/persist"
	"github.com/piplupflipper/vi-imitation/internal/ui"
)

// アンドゥの履歴とカーソルの位置と、コマンドラインと検索の入力の履歴を、エディタを終えた後も残す（FR-165、FR-166、FR-449。
// 基本設計 4.10）。
// 置き場は Config.StateDir で、ファイルの読み書きは internal/persist が、履歴のバイト列は internal/buffer が受け持つ。
// ここでは、いつ読み、いつ書くかと、どのバッファを残すかを決める。

// undoPersist は、アンドゥの履歴を残すか（設定の undo.persist。置き場が決まっているときだけ）を返す。
func (e *Editor) undoPersist() bool {
	return e.cfg.StateDir != "" && e.options.Get(option.UndoPersist).Bool()
}

// cursorRestore は、カーソルの位置を残すか（設定の cursor.restore。置き場が決まっているときだけ）を返す。
func (e *Editor) cursorRestore() bool {
	return e.cfg.StateDir != "" && e.options.Get(option.CursorRestore).Bool()
}

// persistable は、bs の履歴とカーソルの位置を残すかを返す。ファイルのバッファだけを残し、
// 名前の無いバッファ（標準入力から読んだバッファ。FR-158）、ファイルでないバッファ（:help、拡張機能の buffer/create）、
// ポップアップのバッファ（プレビューなど）は残さない。
func persistable(bs *bufferState) bool {
	return bs.path != "" && bs.title == "" && bs.creator == "" && !bs.role.forPart()
}

// restoreUndo は、開いたファイル path の中身 data で作ったバッファ b へ、残したアンドゥの履歴を読み戻す（FR-165）。
// 履歴を書いた後にファイルの中身が外で変わっていれば（ハッシュが違えば）、形式が違えば、履歴が中身に当てはまらなければ、読まずに捨てる。
// Vim 9.1 と同じく、捨てたことは知らせない（Vim は 'verbose' を付けたときだけ出す）。
//
// req: FR-165
func (e *Editor) restoreUndo(b *buffer.Buffer, path string, data []byte) {
	if !e.undoPersist() {
		return
	}
	history, err := persist.ReadUndo(e.cfg.StateDir, path, sha256.Sum256(data))
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			e.log.Info("アンドゥの履歴を読まない", "path", path, "err", err)
		}
		return
	}
	if err := b.RestoreHistory(history); err != nil {
		e.log.Info("アンドゥの履歴を読み戻せない", "path", path, "err", err)
	}
}

// saveUndo は、ファイルへ保存した bs のアンドゥの履歴を残す（FR-165）。保存したファイルの中身のハッシュと組にして書く。
// 履歴が無ければ、古い履歴のファイルを消す（Vim 9.1 と Neovim 0.12.5 と同じ）。
// 書けなければ、メッセージの行に添える文を返す（保存そのものは失敗にしない）。書けたか、残さないときは空を返す。
//
// req: FR-165
func (e *Editor) saveUndo(bs *bufferState) string {
	if !e.undoPersist() || !persistable(bs) {
		return ""
	}
	var err error
	if bs.buf.CanUndo() || bs.buf.CanRedo() {
		h := sha256.New()
		if _, err = bs.buf.WriteTo(h); err == nil {
			err = persist.WriteUndo(e.cfg.StateDir, bs.path, persist.Sum(h.Sum(nil)), bs.buf.MarshalHistory())
		}
	} else {
		err = persist.RemoveUndo(e.cfg.StateDir, bs.path)
	}
	if err != nil {
		e.log.Warn("アンドゥの履歴を残せない", "path", bs.path, "err", err)
		return "アンドゥの履歴を残せません: " + err.Error()
	}
	return ""
}

// historyPersist は、コマンドラインと検索の入力の履歴を残すか（設定の commandLine.historyPersist。置き場が決まっているときだけ）を
// 返す。
func (e *Editor) historyPersist() bool {
	return e.cfg.StateDir != "" && e.options.Get(option.CommandLineHistoryPersist).Bool()
}

// loadHistory は、状態のファイルに残したコマンドラインと検索の入力の履歴を、e.shared へ入れる（FR-449）。
// server の起動のときに、New が 1 回だけ呼ぶ。
// Vim 9.1 と Neovim 0.12.5 と同じく、起動のときだけ読み、動いている間にほかの server が残した履歴は読み直さない。
// 読めなくても起動は止めず、空の履歴で始める（ログに記録する）。
//
// req: FR-449
func (e *Editor) loadHistory() {
	if !e.historyPersist() {
		return
	}
	h, err := persist.LoadHistory(e.cfg.StateDir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		e.log.Info("入力の履歴を読めない", "err", err)
	}
	e.shared.SetHistories(fromPersistHistory(h.Cmd), fromPersistHistory(h.Search), e.options.Get(option.CommandLineHistorySize).Int())
}

// saveHistory は、server の入力の履歴（e.shared が持つもの）を、状態のファイルへ、ほかの server が残した履歴と合わせて残す
// （FR-449）。server を終えるとき（SaveState）に呼ぶ。
// Vim 9.1 と Neovim 0.12.5 と同じく、終えるときだけ書く（積むたびには書かない）。
// 書けなくても終えることは止めず、ログに記録する（端末を戻した後なので、メッセージの行には出せない）。
// 新しい版の本体が書いた項目（persist.ErrNewerItem）で書けないときは、ログの記録を Info にする。
//
// req: FR-449
func (e *Editor) saveHistory() {
	if !e.historyPersist() {
		return
	}
	n := e.options.Get(option.CommandLineHistorySize).Int()
	cmd, search := e.shared.Histories(n)
	h := persist.Histories{Cmd: toPersistHistory(cmd), Search: toPersistHistory(search)}
	err := persist.SaveHistory(e.cfg.StateDir, h, n)
	switch {
	case err == nil:
	case errors.Is(err, persist.ErrNewerItem):
		e.log.Info("新しい版の本体が書いた入力の履歴の項目なので、残さない", "err", err)
	default:
		e.log.Warn("入力の履歴を残せない", "err", err)
	}
}

// fromPersistHistory は、状態のファイルから読んだ履歴の行を、command.State の履歴の行にする。
func fromPersistHistory(l []persist.HistoryEntry) []command.HistoryEntry {
	out := make([]command.HistoryEntry, len(l))
	for i, x := range l {
		out[i] = command.HistoryEntry{Text: x.Text, Delim: x.Delim, Time: x.Time}
	}
	return out
}

// toPersistHistory は、command.State の履歴の行を、状態のファイルへ残す行にする。
func toPersistHistory(l []command.HistoryEntry) []persist.HistoryEntry {
	out := make([]persist.HistoryEntry, len(l))
	for i, x := range l {
		out[i] = persist.HistoryEntry{Text: x.Text, Delim: x.Delim, Time: x.Time}
	}
	return out
}

// cursorExcludedFileTypes は、カーソルの位置を戻さないファイルの種類である。Vim 9.1 の defaults.vim の BufReadPost の自動コマンドが
// 除くもの（'filetype' に commit を含むもの、xxd、gitrebase、tutor）と同じにした。
// コミットのメッセージは毎回違う中身なので、前の位置へ戻さない。
var cursorExcludedFileTypes = []string{"xxd", "gitrebase", "tutor"}

// restoreCursor は、開いたファイルのバッファ bs のカーソルを、前に閉じたときの位置へ置く（FR-166）。
// 動きは Vim 9.1 の defaults.vim の BufReadPost の自動コマンド（g`" で '" の印へ動く）と同じにする。
//
//   - 残した位置の行が今の行数を超えるときは、動かさない（1 行目のまま。defaults.vim の line("'\"") <= line("$") の条件）
//   - 列が行の長さを超えるときは、行の最後の文字へ寄せる（g`" と同じ）
//   - ファイルの種類が commit を含むもの（gitcommit）と cursorExcludedFileTypes では戻さない
//
// 起動の引数や拡張機能の editor/open で位置を指定して開くときは、呼び出し側がこの後にカーソルを置き直すので、指定した位置になる。
// ジャンプリストには記録しない（g`" と同じ）。位置へ置いたら true を返す。
//
// req: FR-166
func (e *Editor) restoreCursor(bs *bufView) bool {
	if !e.cursorRestore() || !persistable(bs.bufferState) {
		return false
	}
	ft := bs.fileType()
	if strings.Contains(ft, "commit") || slices.Contains(cursorExcludedFileTypes, ft) {
		return false
	}
	e.flushCursors() // 同じ周回で閉じたファイルを開き直すときも、閉じたときの位置を読む
	p, ok, err := persist.LoadCursor(e.cfg.StateDir, bs.path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		e.log.Info("カーソルの位置を読めない", "err", err)
	}
	if !ok || p.Line >= bs.buf.LineCount() {
		return false
	}
	bs.state.SetCursor(buffer.Position{Line: p.Line, Byte: p.Byte})
	return true
}

// closedCursors は、閉じたファイルのカーソルの位置のうち、まだ状態のファイルへ書いていないものである（keepCursor、flushCursors）。
type closedCursors struct {
	// c は、最後に閉じたときに読み込んでいた client である。書けなかった警告を、この client に出す。
	c *clientView
	// list は、閉じたのが新しい順の位置である（persist.SaveCursors に渡す順）。
	list []persist.Cursor
}

// cursorsOf は、bufs のうち、カーソルの位置を残すファイルのバッファの、今の位置を返す。設定で残さないときは空を返す。
// 画面に出さないバッファ（FR-109）は、利用者がカーソルを動かしていないので残さない。
func (e *Editor) cursorsOf(bufs ...*bufferState) []persist.Cursor {
	if !e.cursorRestore() {
		return nil
	}
	var cs []persist.Cursor
	for _, bs := range bufs {
		if !persistable(bs) || bs.offscreen {
			continue
		}
		c := bs.view.state.Cursor()
		cs = append(cs, persist.Cursor{Path: bs.path, Pos: persist.Position{Line: c.Line, Byte: c.Byte}})
	}
	return cs
}

// keepCursor は、閉じるファイルのバッファ bs のカーソルの位置を取っておく（FR-166）。書くのは flushCursors である。
// 複数のタブを閉じる操作（:qa、端末の切れた client の後始末）で、タブの数だけロックの待ちと書き換えを繰り返さないためである（#593）。
//
// req: FR-166
func (e *Editor) keepCursor(bs *bufferState) {
	if cs := e.cursorsOf(bs); len(cs) > 0 {
		e.closed.c = e.view
		e.closed.list = append(cs, e.closed.list...)
	}
}

// flushCursors は、取っておいたカーソルの位置（keepCursor）を、状態のファイルの 1 回の書き換えでまとめて残す（FR-166）。無ければ何もしない。
// イベントループの周回ごとに、終わる client を外す前と後に呼ぶ（reapAndSave）。:q などで終わる client に終わりを知らせる前と、
// Run が戻る前に書き終えるので、端末が戻ってすぐに同じファイルを開いても、閉じたときの位置を読める。
// 見比べで分割したペインの client は、元の client と一緒に外すときにタブを閉じるので（closeDerived）、終わりを知らせた後に書く。
//
// 書けなくても閉じることは止めず、ログに記録し、閉じた client が続いていれば、メッセージの行に警告を出す
// （最後のタブを閉じて client が終わるときは、警告は画面に残らない）。
//
// req: FR-166
func (e *Editor) flushCursors() {
	p := e.closed
	if len(p.list) == 0 {
		return
	}
	e.closed = closedCursors{}
	if err := e.writeCursors(p.list); err != nil && p.c != nil && p.c.attached() {
		e.withView(p.c, func(e session) {
			e.showLaterMessage(ui.Message{Text: "カーソルの位置を残せません: " + err.Error(), Level: ui.MessageWarning})
		})
	}
}

// writeCursors は、カーソルの位置 cs（新しい順）を、状態のファイルの 1 回の書き換えで残す。書けなければ、ログに記録して誤りを返す。
// 新しい版の本体が書いた項目（persist.ErrNewerItem）で書けないときは、利用者には直せないので、ログだけに残して nil を返す。
//
// req: FR-166
func (e *Editor) writeCursors(cs []persist.Cursor) error {
	err := persist.SaveCursors(e.cfg.StateDir, cs, time.Now())
	switch {
	case err == nil:
	case errors.Is(err, persist.ErrNewerItem):
		e.log.Info("新しい版の本体が書いたカーソルの位置の項目なので、残さない", "err", err)
		return nil
	default:
		e.log.Warn("カーソルの位置を残せない", "err", err)
	}
	return err
}

// SaveState は、server を終えるときに、開いていたファイルのカーソルの位置（FR-166）と、コマンドラインと検索の入力の履歴（FR-449）を、
// 状態のファイルへ残す。Run が戻った後に呼ぶ（イベントループと同時には触らない）。2 回目からは何もしない。
//
// 状態のファイルのロックを、最長 10 秒待つ。カーソルの位置で諦めたら、履歴では待たずに 1 回だけ試す（基本設計 4.10）。
// Close も初めに呼ぶが、Close に渡す期限をこの待ちで使わせないときは、期限を決める前に呼ぶ（#593）。
//
// req: FR-166, FR-449
func (e *Editor) SaveState() {
	if e.stateSaved {
		return
	}
	e.stateSaved = true
	// タブを閉じずに終わった（端末が無くなった、ctx が終わった）ときも、開いていたファイルの位置を残す。
	cs := append(e.cursorsOf(e.bufs...), e.closed.list...)
	_ = e.writeCursors(cs) // 誤りは writeCursors がログに記録する。端末を戻した後なので、画面には出せない
	e.saveHistory()
}
