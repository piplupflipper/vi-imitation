package main

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"unicode"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/ext/listtext"
	"github.com/piplupflipper/vi-imitation/ext/server"
	"github.com/piplupflipper/vi-imitation/internal/ui"
)

// ファイルの更新履歴の一覧と、選んだコミットの版の見比べ（FR-442。基本設計 6.9）。
// 一覧、絞り込み、選んだ後の見比べ、前の版のバッファを閉じる処理は、差分の一覧（picker.go）と共有する。

// 一覧の行の桁の上限（表示幅の列）。超えた分は末尾を historyEllipsis にして切る（仮）。
const (
	historyAuthorWidth  = 20
	historySubjectWidth = 200
)

// historyEllipsis は、切った文字列の末尾に付ける印である。
const historyEllipsis = "…"

// historyPicker は、開いた更新履歴の一覧 1 つである。commits と labels は開いた後に変えない。
type historyPicker struct {
	x *extension
	// path は、一覧を開いたバッファのファイルの絶対パス（シンボリックリンクを解く前）である。選んだら、これを開いて見比べる。
	path    string
	hist    fileHistory
	commits []historyCommit
	labels  []string
}

func (p *historyPicker) size() int { return len(p.commits) }

func (p *historyPicker) open(i int) { p.x.openHistoryVersion(p.x.ctx, p.path, p.hist, p.commits[i]) }

// fileHistoryCommand は、git.fileHistory を受け付ける。カーソルのあるバッファのファイルを変えたコミットの一覧を、中央のポップアップの
// ファインダーに出す。git の実行と本体へのリクエストは時間がかかりうるので、別の goroutine で行う。
// マクロとドットリピートの再生中（params の sync）は、ポップアップを開いてから応答する（git.changes と同じ）。
//
// req: FR-442
func (x *extension) fileHistoryCommand(_ context.Context, b *server.Buffer, p *ext.CommandExecuteParams, reply func(ext.CommandExecuteResult, error)) {
	if hasArgs(p.Args) {
		_ = x.server.ShowMessage(ext.MessageWarning, cmdFileHistory+": 引数を取らない")
		reply(ext.CommandExecuteResult{OK: false}, nil)
		return
	}
	if b == nil {
		// 不正な UTF-8 を含むバッファと大きすぎるバッファは、本体が理由を知らせる（git.diffHead と同じ）。
		reply(ext.CommandExecuteResult{OK: false}, nil)
		return
	}
	path, id, token := b.Path(), b.ID(), p.WindowToken
	var once sync.Once
	answer := func(ok bool) { once.Do(func() { reply(ext.CommandExecuteResult{OK: ok}, nil) }) }
	go func() {
		// 一覧から開いた版のバッファ（左のペイン）なら、見比べている右のファイルの履歴にする。
		// 選んだ後も一覧を開き直して、続けて別のコミットを選べるようにするためである（git.changes も左のペインから開ける）。
		if path == "" {
			path = x.lastBaseFile(id)
		}
		if path == "" {
			_ = x.server.ShowMessage(ext.MessageWarning, "ファイルでないバッファは、更新履歴を出せません")
			answer(false)
			return
		}
		answer(x.openHistory(x.ctx, path, token))
	}()
	if !p.Sync {
		answer(true)
	}
}

// lastBaseFile は、バッファ id が前に一覧から開いた版のバッファなら、それと見比べているファイルの絶対パスを返す。そうでなければ空である。
func (x *extension) lastBaseFile(id ext.BufferID) string {
	x.openMu.Lock()
	defer x.openMu.Unlock()
	if x.lastBase == 0 || x.lastBase != id {
		return ""
	}
	return x.lastFile
}

// openHistory は、絶対パス path のファイルの更新履歴の一覧を、中央のポップアップのファインダーに出す。
// ポップアップを開いたら true を返す。開けない理由は message/show で知らせる。ループの外で呼ぶ。
//
// req: FR-442
func (x *extension) openHistory(ctx context.Context, path, token string) bool {
	st, err := x.server.EditorState(ctx)
	if err != nil {
		_ = x.server.ShowMessage(ext.MessageError, fmt.Sprintf("編集の状態を問い合わせられません: %s", remoteMessage(err)))
		return false
	}
	// 見比べには 2 つ目の編集の client が要る（基本設計 6.8）ので、一覧を出す前に断る（git.changes と同じ）。
	if !st.CanSplit {
		_ = x.server.ShowMessage(ext.MessageWarning, "端末多重化ソフト（tmux、herdr）の外ではコミットの版と見比べられません（見比べには 2 つ目の編集の client が要ります）")
		return false
	}
	h, err := readFileHistory(ctx, path)
	if err != nil {
		_ = x.server.ShowMessage(ext.MessageWarning, err.Error())
		return false
	}
	if len(h.Commits) == 0 {
		_ = x.server.ShowMessage(ext.MessageWarning, h.Name+" を変えたコミットがありません（git が追跡していないか、まだコミットしていないファイルです）")
		return false
	}
	p := &historyPicker{x: x, path: path, hist: h, commits: h.Commits, labels: historyLabels(h.Commits, h.Name)}
	return x.showPicker(ctx, p, "更新履歴の一覧", token)
}

// component は、入力 query で絞り込んだ更新履歴の一覧の部品である。行の全体（日付、ハッシュ、作者、件名）を絞り込みの対象にし、
// 新しい順のまま並べる。絞り込みは履歴の全体から行い、送る項目は pickerLimit までである。プレビューは付けない（FR-442）。
//
// req: FR-442
func (p *historyPicker) component(query string) ext.ViewComponent {
	terms := listtext.ParseQuery(query)
	var items []ext.ViewItem
	matched := 0
	for i, label := range p.labels {
		spans, ok := matchFrom(label, 0, terms)
		if !ok {
			continue
		}
		matched++
		if len(items) >= pickerLimit {
			continue
		}
		items = append(items, ext.ViewItem{ID: strconv.Itoa(i), Label: label, Highlights: spans})
	}
	title := fmt.Sprintf("git の履歴 %s  %d/%d", cleanText(p.hist.Name), matched, len(p.labels))
	return ext.ViewComponent{Kind: ext.ViewFinder, Title: title, Text: query, Items: items}
}

// historyLabels は、更新履歴の一覧の行を作る。行は「<日付> <短いハッシュ> <作者>  <件名>」で、短いハッシュと作者は、
// 一覧の中で一番長いものの表示幅にそろえる（作者は historyAuthorWidth まで）。作者と件名は cleanText で無害にし、長ければ切る。
// 名前を変える前のコミットと、ファイルを消したコミットは、末尾にそのことを足す。
//
// req: FR-442
func historyLabels(commits []historyCommit, name string) []string {
	authors := make([]string, len(commits))
	hashW, authorW := 0, 0
	for i, c := range commits {
		authors[i] = truncateWidth(cleanText(c.Author), historyAuthorWidth)
		hashW = max(hashW, len(c.Short))
		authorW = max(authorW, ui.StringWidth(authors[i], 1))
	}
	out := make([]string, len(commits))
	for i, c := range commits {
		var b strings.Builder
		b.WriteString(cleanText(c.Date))
		b.WriteByte(' ')
		b.WriteString(c.Short + strings.Repeat(" ", hashW-len(c.Short)))
		b.WriteByte(' ')
		b.WriteString(authors[i] + strings.Repeat(" ", authorW-ui.StringWidth(authors[i], 1)))
		b.WriteString("  ")
		b.WriteString(truncateWidth(cleanText(c.Subject), historySubjectWidth))
		switch {
		case c.Deleted:
			b.WriteString("（消したコミット）")
		case c.Path != name:
			b.WriteString("（" + cleanText(c.Path) + "）")
		}
		out[i] = b.String()
	}
	return out
}

// cleanText は、git がバイトのまま返した文字列（作者、件名、パス）を、部品の文字列に入れられる形にする。
// 不正な UTF-8 は U+FFFD に替え、タブと改行は空白に、その他の制御文字（端末のエスケープの ESC を含む）と、文字の並びの向きを変える
// 書式の文字（U+202A〜U+202E、U+2066〜U+2069）は U+FFFD に替える。部品の Label は改行を含められず（ext.ViewItem）、
// 制御文字はそのまま描くと端末を壊しうるので、本体に渡す前に替える。
func cleanText(s string) string {
	s = valid(s)
	return strings.Map(func(r rune) rune {
		switch {
		case r == '\t' || r == '\n' || r == '\r':
			return ' '
		case unicode.IsControl(r), r >= 0x202a && r <= 0x202e, r >= 0x2066 && r <= 0x2069:
			return '�'
		}
		return r
	}, s)
}

// truncateWidth は、s の表示幅が width を超えるなら、末尾を historyEllipsis にして width に収める。
func truncateWidth(s string, width int) string {
	if ui.StringWidth(s, 1) <= width {
		return s
	}
	limit := width - ui.StringWidth(historyEllipsis, 1)
	w := 0
	for i, r := range s {
		rw := ui.StringWidth(string(r), 1)
		if w+rw > limit {
			return s[:i] + historyEllipsis
		}
		w += rw
	}
	return s
}

// openHistoryVersion は、更新履歴の一覧で選んだコミット c の時点の版を、編集を禁止したファイルでないバッファにして左に、
// 今のファイル path を右に置いて見比べる（git.changes の openChange と同じ並びと、前の版のバッファの閉じ方）。
// 版は、そのコミットの時点のパス（名前を変える前のパス）で読む。そのコミットがファイルを消したなら、版が無いことを知らせる。
//
// req: FR-442
func (x *extension) openHistoryVersion(ctx context.Context, path string, h fileHistory, c historyCommit) {
	x.openMu.Lock()
	defer x.openMu.Unlock()
	if c.Deleted {
		_ = x.server.ShowMessage(ext.MessageWarning, fmt.Sprintf("%s は %s を消したコミットなので、その時点の版はありません", c.Short, cleanText(c.Path)))
		return
	}
	// 左の版のペインから選んだら、ファイルを開く前に版を閉じる。ファイルがどの client のタブでもないとき（右のペインで別のファイルに移って
	// 閉じた）に、ファイルが左のペインの client のタブになってペインが増えないためである（TestFileHistoryFromBasePaneInTmux）。
	x.disposeFocusedBase(ctx)
	cmp := comparison{root: h.Root, rev: c.Hash, label: c.Short}
	text, err := readBlob(ctx, cmp, c.Path)
	if err != nil {
		_ = x.server.ShowMessage(ext.MessageWarning, cleanText(err.Error()))
		return
	}
	x.openVersion(ctx, path, h.Name, c.Short+":"+valid(c.Path), text, c.Short)
}
