package main

import (
	"context"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/ext/server"
)

// 参照とシンボルの一覧のファインダー（FR-418。基本設計 6.3 の「参照とシンボルの一覧」）。
//
// 一覧は、ファジーファインダーの拡張機能と同じ部品（ext.ViewFinder）を中央のポップアップに出す。
// 候補は開いたときに決まっていて、入力の行に打った語で絞り込む。言語サーバーへは問い合わせ直さない。
// 本体からの知らせ（OnView）は ext/server のループの上で呼ばれるので、そこでは一覧を引いて goroutine を起こすだけにし、
// 絞り込みと、選んだ場所へ移る本体へのリクエストは、ループの外で行う（dev-cycle 2.2）。

// listLimit は、一覧に送る項目の数の上限である（ファジーファインダーの拡張機能の既定の limit と同じ。仮）。
// 絞り込んだ後の数が上限を超えれば、先頭から上限までを送り、見出しに絞り込んだ後の数を出す。
const listLimit = 300

// matchStyle は、一覧の、入力に一致した文字に付ける色の名前である（本体の ui.StyleFinderMatch）。
const matchStyle = "finder.match"

// listPicker は、開いた一覧のファインダー 1 つである。開いた後は変えない（view は開いた応答を受けたときに 1 度だけ書く）。
type listPicker struct {
	x       *extension
	title   string
	targets []target
	labels  []string
	view    ext.ViewID
}

// openList は、res の候補をファインダーで中央のポップアップに開く。開けたら true を返す。開けなければ理由を知らせる。
// 選ぶのを待つので、拡張機能の寿命の ctx で開く。ループの外で呼ぶ。
//
// req: FR-418
func (x *extension) openList(res listResult) bool {
	p := &listPicker{x: x, title: res.title, targets: res.targets, labels: make([]string, len(res.targets))}
	for i, t := range res.targets {
		label := t.label
		if i < len(res.labels) {
			label = res.labels[i]
		}
		p.labels[i] = cleanLabel(label)
	}
	_, err := x.srv.OpenPopupThen(x.ctx, ext.PopupOpenParams{Placement: ext.PopupCenter, Component: p.component("")}, func(id ext.ViewID) {
		// ループの上で、この ID の知らせ（onView）より先に呼ばれる。
		p.view = id
		x.listMu.Lock()
		x.lists[id] = p
		x.listMu.Unlock()
	})
	if err != nil {
		x.logf("popup/open: %v", err)
		x.showMessage(ext.MessageError, fmt.Sprintf("%sの一覧を開けない: %v", res.title, err))
		return false
	}
	return true
}

// onView は、本体からのポップアップの知らせを、その一覧へ渡す。ループの上で呼ばれるので、重い処理はしない。
// ext/server の OnView は 1 つしか登録できないので、この拡張機能でほかの部品を開くときは、その知らせもここから振り分ける。
func (x *extension) onView(_ context.Context, e *server.ViewEvent) {
	x.listMu.Lock()
	p := x.lists[e.View]
	if e.Kind == server.ViewClosed {
		delete(x.lists, e.View)
	}
	x.listMu.Unlock()
	if p == nil {
		return
	}
	switch e.Kind {
	case server.ViewInputChanged:
		// 本体は、最後に送った input/change より古い Seq の一覧を捨てるので、goroutine の終わる順が前後してもよい。
		go p.send(e.Item, e.Seq)
	case server.ViewSelected:
		// 再生中（view/selectSync）は、移り終えてから応答する（Defer。#676）。
		go p.choose(e.Item, e.Defer())
	case server.ViewClosed, server.ViewKey, server.ViewExpanded, server.ViewTabChanged, server.ViewChildSelected:
	}
}

// send は、入力 query で絞り込んだ一覧を、入力の番号 seq を付けて view/update で送る。
func (p *listPicker) send(query string, seq uint64) {
	if err := p.x.srv.UpdateView(ext.ViewUpdateParams{View: p.view, Seq: seq, Component: p.component(query)}); err != nil {
		p.x.logf("view/update: %v", err)
	}
}

// component は、入力 query で絞り込んだ一覧の部品である。項目の ID は targets の添字である。
// 並びは言語サーバーが返した順のままにし、ファイルと位置でも点数でも並べ替えない（main の choice/ask と同じ順）。
// gopls は参照の先頭に宣言を置き、残りはファイルの順にそろえない。並べ替えると宣言が先頭に来なくなる。
// 文書のシンボルは、木を深さ優先でたどった順である。
//
// req: FR-418
func (p *listPicker) component(query string) ext.ViewComponent {
	terms := parseQuery(query)
	var items []ext.ViewItem
	matched := 0
	for i, label := range p.labels {
		spans, ok := matchLabel(label, terms)
		if !ok {
			continue
		}
		matched++
		if len(items) >= listLimit {
			continue
		}
		t := p.targets[i]
		it := ext.ViewItem{ID: strconv.Itoa(i), Label: label, Highlights: spans, Preview: targetPreview(t.open)}
		if t.file != "" {
			it.File = &ext.ViewFile{Path: t.file}
		}
		items = append(items, it)
	}
	title := fmt.Sprintf("%s  %d/%d", p.title, matched, len(p.labels))
	return ext.ViewComponent{Kind: ext.ViewFinder, Title: title, Text: query, Items: items, Preview: true}
}

// targetPreview は、移動先 op を、プレビューに出すもの（op のバッファかファイルの、op の位置の行）にする。
func targetPreview(op ext.EditorOpenParams) *ext.ViewPreview {
	pv := &ext.ViewPreview{Buffer: op.Buffer}
	if op.Buffer == nil {
		pv.Path = op.Path
	}
	if op.Position != nil {
		line := op.Position.Line
		pv.Line = &line
	}
	return pv
}

// choose は、一覧で選ばれた項目 id の場所へ移る。ポップアップを閉じてから移る（移る前の位置をジャンプリストに残すのは本体の editor/open）。
// ループの外で呼ぶ。一覧が空のときの <CR>（id が空）は、ポップアップを閉じるだけにする。
// reply は、再生中の選択（view/selectSync）の応答の関数で、ほかでは nil である。移り終えてから（移れなかったときも）応答する。
// 本体は応答を受けてから再生の次のキーへ進む（#676）。
//
// req: FR-418
func (p *listPicker) choose(id string, reply server.ViewKeyReply) {
	if reply != nil {
		defer func() { _ = reply(ext.ViewKeyResult{}) }()
	}
	// 閉じる前に外し、閉じた後に届く知らせ（先打ちの入力）で view/update を送らないようにする。
	p.x.listMu.Lock()
	delete(p.x.lists, p.view)
	p.x.listMu.Unlock()
	_ = p.x.srv.CloseView(p.view)
	i, err := strconv.Atoi(id)
	if err != nil || i < 0 || i >= len(p.targets) {
		return
	}
	p.x.open(p.targets[i].open, p.title+"の項目へ移れない")
}

// listPath は、一覧の項目に出すパス path の形を返す。ワークスペースの根の下なら根からの相対パスにする。
// 根の外（標準ライブラリ、go.work の別のモジュールなど）なら、頭を省いて "…/親のディレクトリ/ファイル" にする。
// 絶対パスのままだと、中央のポップアップの幅で、パスの後ろの行と列が切れて見えなくなるためである（PR #672 のレビューの推奨 2）。
// 空なら空のままにする。
func (c *client) listPath(path string) string {
	if path == "" {
		return path
	}
	if c.root != "" && within(path, c.root) {
		if rel, err := filepath.Rel(c.root, path); err == nil {
			return rel
		}
	}
	return shortPath(path)
}

// shortPath は、絶対パス path の頭を省き、"…/親のディレクトリ/ファイル" にする。部品が 2 つ以下なら path のままにする。
func shortPath(path string) string {
	parts := strings.Split(filepath.ToSlash(filepath.Clean(path)), "/")
	if parts[0] == "" {
		parts = parts[1:]
	}
	if len(parts) <= 2 {
		return path
	}
	return "…/" + strings.Join(parts[len(parts)-2:], "/")
}

// cleanLabel は、項目の表示の文字列から、部品に入れられない改行を除き（\r と \n を空白にする）、不正な UTF-8 を置き換える。
func cleanLabel(s string) string {
	if !utf8.ValidString(s) {
		s = strings.ToValidUTF8(s, "�")
	}
	return strings.Map(func(r rune) rune {
		if r == '\n' || r == '\r' {
			return ' '
		}
		return r
	}, s)
}

// term は、入力の 1 つの語である。
type term struct {
	runes []rune
	// exact は、大文字と小文字を区別することを表す（語に大文字がある）。
	exact bool
}

// parseQuery は、入力 q を空白で区切った語の列にする（ファジーファインダーの拡張機能の parseQuery と同じ）。空白だけなら空である。
func parseQuery(q string) []term {
	var out []term
	for _, f := range strings.Fields(q) {
		t := term{runes: []rune(f)}
		for _, r := range t.runes {
			if unicode.IsUpper(r) {
				t.exact = true
				break
			}
		}
		if !t.exact {
			for i, r := range t.runes {
				t.runes[i] = unicode.ToLower(r)
			}
		}
		out = append(out, t)
	}
	return out
}

// matchLabel は、項目の表示 label が語の列 terms のすべてに一致するかを返し、一致したら一致した文字の範囲（label の中のバイトの位置）を返す。
// 語は、語の文字が label の中に順に（間に他の文字を挟んでよい）現れれば一致する。大文字の無い語は大文字と小文字を区別しない（smart case）。
// 語ごとに、label の先頭から最初に現れる文字を一致とする（git の拡張機能の差分の一覧と同じ）。
//
// req: FR-418
func matchLabel(label string, terms []term) ([]ext.ViewSpan, bool) {
	if len(terms) == 0 {
		return nil, true
	}
	hit := make([]bool, len(label))
	for _, t := range terms {
		k := 0
		for i, r := range label {
			if k == len(t.runes) {
				break
			}
			// label は cleanLabel で正しい UTF-8 にしてあるので、RuneLen は文字のバイトの長さである。
			size := utf8.RuneLen(r)
			if !t.exact {
				r = unicode.ToLower(r)
			}
			if r == t.runes[k] {
				for j := range size {
					hit[i+j] = true
				}
				k++
			}
		}
		if k < len(t.runes) {
			return nil, false
		}
	}
	var spans []ext.ViewSpan
	for i := 0; i < len(hit); {
		if !hit[i] {
			i++
			continue
		}
		j := i
		for j < len(hit) && hit[j] {
			j++
		}
		spans = append(spans, ext.ViewSpan{Start: i, End: j, Style: matchStyle})
		i = j
	}
	return spans, true
}
