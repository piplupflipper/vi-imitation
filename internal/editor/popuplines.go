package editor

import (
	"strings"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/internal/option"
	"github.com/piplupflipper/vi-imitation/internal/ui"
)

// この節は、部品の中身を、バッファの行と、行ごとの項目と、色を付ける範囲にする変換である。

// itemIcons は、一覧と木の項目のアイコンの決め方である（FR-152）。
type itemIcons struct {
	// lookup は、項目が指すファイル f（open は、木で子を開いたディレクトリであること）のアイコンの文字列と、その色の名前を返す。
	// アイコンが決まらなければ ok が false である。
	lookup func(f *ext.ViewFile, open bool) (text, style string, ok bool)
	// width は、アイコンの列の幅（表のアイコンの表示幅の最大。ui.Icons.Width）である。
	// どのアイコンも、この幅に足りない分を空白で埋めてから区切りの空白 1 つを置くので、表示の文字列はどの行でも同じ列から始まる。
	width int
	// column は、アイコンの列を置くことである。部品の項目のどれかがファイルを指すとき（floatState.iconColumn）に true にする。
	column bool
}

// itemIcons は、一覧と木の項目のアイコンの決め方を返す（FR-152）。設定の icons.show が false なら nil を返す。
// column は、アイコンの列を置くか（floatState.iconColumn）である。
// ファイルの種類は、バッファを開くときと同じ対応表（既定の対応に設定の fileTypes を重ねたもの）で、項目のパスから決める。
// 項目の指すファイルを開いたバッファの filetype（:set filetype= で変えたもの）は見ない（項目はパスだけを持つため）。
// 1 行目の shebang からの判定（FR-406）もしない。判定のために、一覧の項目の数だけファイルを読むことになるためである。
//
// req: FR-152
func (e *Editor) itemIcons(column bool) *itemIcons {
	if !e.options.Get(option.IconsShow).Bool() {
		return nil
	}
	return &itemIcons{
		lookup: func(f *ext.ViewFile, open bool) (string, string, bool) {
			ft := ""
			if !f.Dir {
				ft = e.fileTypeByName(f.Path)
			}
			name, icon, ok := e.icons.Lookup(ft, f.Dir, open)
			if !ok {
				return "", "", false
			}
			return icon.Text, ui.IconStyle(name), true
		},
		width:  e.icons.Width(),
		column: column,
	}
}

// iconColumnFor は、部品 f のアイコンの列を置くかを、新しい項目 items で決め直して返す。
// 一度でもファイルを指す項目が来た部品は、その後の項目にファイルを指すものが無くても列を置き続ける
// （ファインダーで絞り込んだ結果がファイルでないバッファのタブだけになっても、表示の文字列の列が動かないため。PR #305 のレビューの推奨 1）。
func (f *floatState) iconColumnFor(items []ext.ViewItem) bool {
	f.iconColumn = f.iconColumn || hasItemFile(items)
	return f.iconColumn
}

// hasItemFile は、items（木の子を含む）のどれかがファイルを指す（ext.ViewItem.File を持つ）かを返す。
func hasItemFile(items []ext.ViewItem) bool {
	for _, it := range items {
		if it.File != nil || hasItemFile(it.Children) {
			return true
		}
	}
	return false
}

// floatLines は、部品 c をバッファの中身にした行と、一覧と木の行ごとの項目と、色を付ける範囲を返す。
// 木は、開いた項目の子を 2 列ずつ字下げし、子を持つ項目の前に開閉の印（▸ と ▾）を置く。
//
// icons が nil でなく、その column が true なら、表示の文字列の前（木では開閉の印の後）にアイコンの列を置く（FR-152）。
// ファイルを指す項目（ext.ViewItem.File）にはアイコンを置き、アイコンの文字に icons が返す色の名前の色を付ける。
// アイコンの列は icons.width の幅と区切りの空白 1 つで、アイコンの表示幅が足りない分は空白で埋める。
// ファイルを指さない項目（ファイルでないバッファのタブなど）には、列の全部を空白で置く。
// どの行も表示の文字列が同じ列から始まる。項目の Highlights は、置いた列の分だけ後ろへずらす。
// column が false の部品（キー、コマンド、レジスターの一覧）には、何も置かない。
//
// req: FR-152
func floatLines(c ext.ViewComponent, expanded map[string]bool, icons *itemIcons) (lines []string, rows []floatRow, decs []ext.Decoration) {
	switch c.Kind {
	case ext.ViewText:
		if c.Format == ext.PopupMarkdown {
			lines, decs, _ = markdownLines(c.Text, c.Highlights)
			return lines, nil, decs
		}
		// 行は Vim と同じく数え、末尾の改行は 1 つだけを除く（"a\n\n" は "a" と空の行の 2 行）。view/append で書き足した中身を
		// 拡張機能の写し（TextLog）から開き直したときに、末尾の空の行まで同じ行にするためである（ext.SplitViewText）。
		text, _ := ext.SplitViewText(c.Text)
		return text, nil, c.Highlights
	case ext.ViewConsole:
		// 書き足すテキストと入力の行の組の出力の行（FR-274）。テキストと同じく数える。
		text, _ := ext.SplitViewText(c.Text)
		return text, nil, c.Highlights
	case ext.ViewInput:
		return []string{c.Text}, nil, nil
	case ext.ViewSwitcher:
		// 切り替えの部品は子ごとの中身を作る（switcher.go）ので、ここへは来ない。
		return []string{""}, nil, nil
	case ext.ViewList, ext.ViewTree, ext.ViewFinder:
	}
	if icons != nil && !icons.column {
		icons = nil
	}
	var walk func(items []ext.ViewItem, depth int)
	walk = func(items []ext.ViewItem, depth int) {
		for _, it := range items {
			prefix := ""
			if c.Kind == ext.ViewTree {
				mark := "  "
				if len(it.Children) > 0 || it.HasChildren {
					mark = "▸ "
					if expanded[it.ID] {
						mark = "▾ "
					}
				}
				prefix = strings.Repeat("  ", depth) + mark
			}
			line := len(lines)
			if icons != nil {
				text, style, ok := "", "", false
				if it.File != nil {
					// 開いたディレクトリのアイコンは、木で子を開いた項目にだけ使う。
					text, style, ok = icons.lookup(it.File, c.Kind == ext.ViewTree && expanded[it.ID])
				}
				if ok {
					decs = append(decs, ext.Decoration{
						Range: ext.Range{
							Start: ext.Position{Line: line, Byte: len(prefix)},
							End:   ext.Position{Line: line, Byte: len(prefix) + len(text)},
						},
						Style: style,
					})
				} else {
					text = ""
				}
				// アイコンの表示幅を測り、列の幅に足りない分と区切りの 1 列を空白で埋める。
				fill := max(icons.width-ui.StringWidth(text, ui.DefaultTabStop), 0) + 1
				prefix += text + strings.Repeat(" ", fill)
			}
			lines = append(lines, prefix+it.Label)
			rows = append(rows, floatRow{id: it.ID, parent: len(it.Children) > 0 || it.HasChildren, preview: it.Preview})
			for _, s := range it.Highlights {
				decs = append(decs, ext.Decoration{
					Range: ext.Range{
						Start: ext.Position{Line: line, Byte: len(prefix) + s.Start},
						End:   ext.Position{Line: line, Byte: len(prefix) + s.End},
					},
					Style: s.Style,
				})
			}
			if c.Kind == ext.ViewTree && expanded[it.ID] {
				walk(it.Children, depth+1)
			}
		}
	}
	walk(c.Items, 0)
	if len(lines) == 0 {
		lines = []string{""}
	}
	return lines, rows, decs
}

// markdownLines は、Markdown の本文 text からコードの囲みの行を除いた行（除く行の規則は ui.MarkdownText と同じ）と、
// 色を付ける範囲 decs を除いた後の行の位置へずらしたものを返す（ext.ViewComponent.Highlights の契約。PR #242 のレビューの必須 3）。
// ui.MarkdownText と違い、エスケープと文字参照は解かない。decs が元の本文のバイトの位置を指すので、文字を除くと色がずれる（#748）。
// 始まりか終わりが除いた行にある範囲は捨てる。
// from は、除いた後の行ごとの元の行の番号である（view/key の Cursor を元の行へ戻す。FR-412）。囲みの行しか無く、本体が空の行を
// 1 つ置いたときは、その行の値を -1（元の行が無い）にする。
func markdownLines(text string, decs []ext.Decoration) (lines []string, out []ext.Decoration, from []int) {
	src := strings.Split(strings.TrimRight(text, "\n"), "\n")
	to := make([]int, len(src)) // 元の行から、除いた後の行への対応。除いた行は -1
	for i, l := range src {
		t := strings.TrimLeft(l, " ")
		if len(l)-len(t) <= 3 && (strings.HasPrefix(t, "```") || strings.HasPrefix(t, "~~~")) {
			to[i] = -1
			continue
		}
		to[i] = len(lines)
		lines = append(lines, l)
		from = append(from, i)
	}
	if len(lines) == 0 {
		lines, from = []string{""}, []int{-1}
	}
	for _, d := range decs {
		s, e := d.Range.Start.Line, d.Range.End.Line
		if s < 0 || e < 0 || s >= len(src) || e >= len(src) || to[s] < 0 || to[e] < 0 {
			continue
		}
		d.Range.Start.Line, d.Range.End.Line = to[s], to[e]
		out = append(out, d)
	}
	return lines, out, from
}

// textLineMap は、テキストの部品 c のバッファの行ごとの、元の Text の行の番号を返す（view/key の Cursor。FR-412）。
// バッファの行と Text の行が同じ（Markdown でない）なら nil を返す。Markdown の部品は、コードの囲みの行を除くので対応が要る。
func textLineMap(c ext.ViewComponent) []int {
	if c.Kind != ext.ViewText || c.Format != ext.PopupMarkdown {
		return nil
	}
	_, _, from := markdownLines(c.Text, nil)
	return from
}

// textSourceLine は、テキストの部品の中身 f のバッファの行 line に当たる、元の Text の行の番号を返す（FR-412）。
// 当たる行が無い（Markdown の部品で本体が置いた空の行、Markdown の部品へ書き足した行）なら false を返す。
func (f *floatContent) textSourceLine(line int) (int, bool) {
	if f.textLines == nil {
		return line, true
	}
	if line < 0 || line >= len(f.textLines) || f.textLines[line] < 0 {
		return 0, false
	}
	return f.textLines[line], true
}

// floatBufferText は、部品の行 lines をバッファの中身にするテキスト（buffer.New に渡すもの）を返す。
// buffer.New は末尾の改行を 1 つ行に数えないので、最後の行が空の行（2 行以上のとき）なら改行を 1 つ足し、空の行を残す
// （テキストの部品の "a\n\n" を "a" と空の行の 2 行で出す。view/append。FR-272）。
func floatBufferText(lines []string) string {
	s := strings.Join(lines, "\n")
	if n := len(lines); n > 1 && lines[n-1] == "" {
		s += "\n"
	}
	return s
}
