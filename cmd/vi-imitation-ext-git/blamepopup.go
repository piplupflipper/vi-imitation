package main

import (
	"context"
	"strings"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/ext/server"
)

// uncommittedText は、まだコミットしていない行の blame のポップアップの本文である。
const uncommittedText = "まだコミットしていない行です"

// blameDateLayout は、ポップアップに出す作者の日時の書式である（作者の時間帯の絶対日時）。
const blameDateLayout = "2006-01-02 15:04 -0700"

// blameLineCommand は、git.blameLine を受け付ける。カーソル行を最後に変えたコミットを、カーソルの近くのポップアップ（popup/show）に出す。
// git の実行は時間がかかりうるので、別の goroutine で行い、受け付けたことだけを応答する（git.diffHead と同じ）。
// 誤りは message/show で知らせる。
//
// マクロとドットリピートの再生中（params の sync）も、受け付けたことだけを応答する（git.diffHead と同じ）。
// バッファのテキストもカーソルも変えないので、再生の結果は変わらない。ポップアップが再生の次のキーの後に届いたら、本体は出さない
// （ext.PopupShowParams）。
//
// req: FR-441
func (x *extension) blameLineCommand(_ context.Context, b *server.Buffer, p *ext.CommandExecuteParams) (ext.CommandExecuteResult, error) {
	if hasArgs(p.Args) {
		_ = x.server.ShowMessage(ext.MessageWarning, cmdBlameLine+": 引数を取らない")
		return ext.CommandExecuteResult{OK: false}, nil
	}
	if b == nil {
		// 不正な UTF-8 を含むバッファと大きすぎるバッファは、本体が理由を知らせる（diffHead と同じ）。
		return ext.CommandExecuteResult{OK: false}, nil
	}
	if b.Path() == "" {
		_ = x.server.ShowMessage(ext.MessageWarning, "ファイルでないバッファは、blame できません")
		return ext.CommandExecuteResult{OK: false}, nil
	}
	// ファイルへ書き出したときの全文にする。Text は末尾の改行を含まないので、付くなら足す（blameLine の doc）。
	contents := b.Text()
	if b.FinalNewline() {
		contents += "\n"
	}
	popup := ext.PopupShowParams{Buffer: b.ID(), Version: b.Version(), Position: p.Cursor, Format: ext.PopupPlainText}
	go x.showBlame(x.ctx, b.Path(), contents, popup)
	return ext.CommandExecuteResult{OK: true}, nil
}

// showBlame は、path の popup.Position の行を blame し、結果を popup の本文にして popup/show で出す。ループの外の goroutine で呼ぶ。
func (x *extension) showBlame(ctx context.Context, path, contents string, popup ext.PopupShowParams) {
	b, err := blameLine(ctx, path, contents, popup.Position.Line)
	if err != nil {
		_ = x.server.ShowMessage(ext.MessageWarning, err.Error())
		return
	}
	var c commitInfo
	if !b.Uncommitted() {
		if c, err = readCommit(ctx, b.Dir, b.Commit); err != nil {
			_ = x.server.ShowMessage(ext.MessageWarning, err.Error())
			return
		}
	}
	popup.Text = blameText(b, c)
	_ = x.server.ShowPopup(popup)
}

// blameText は、blame のポップアップの本文を作る。1 行目に短いハッシュ、作者、作者の日時を並べ、空の行を挟んでコミットメッセージの全文を置く。
// まだコミットしていない行は、そのことだけを出す。
//
// 作者とメッセージの不正な UTF-8 は U+FFFD に替える（本体と拡張機能のメッセージは JSON で、不正なバイトを表せない。基本設計 5.3）。
// 制御文字は替えない。ポップアップはバッファなので、本体が ^[ のように描く。
//
// req: FR-441
func blameText(b lineBlame, c commitInfo) string {
	if b.Uncommitted() {
		return uncommittedText
	}
	head := valid(c.Short) + "  " + valid(b.Author) + "  " + b.AuthorTime.Format(blameDateLayout)
	if c.Message == "" {
		return head
	}
	return head + "\n\n" + valid(c.Message)
}

// valid は、s の不正な UTF-8 を U+FFFD に替える。
func valid(s string) string {
	return strings.ToValidUTF8(s, "�")
}
