package ui

import (
	"regexp"
	"strings"
)

// Markdown の表（GitHub の表の拡張）を表示の行にする処理（FR-458）。
//
// 幅に収まる表は、列を表示幅でそろえ、見出しの行の下に線を引く。
//
//	キー  説明
//	────  ──────────
//	dd    行を消す
//
// 収まらない表は、行ごとに、最初の列と、2 列字下げした残りの列に組み替える。最初の行に、見出しを " / " でつないで出す。
// 残りの列が 2 つ以上あれば、列ごとに見出しを添える。空のセルは出さない。
//
//	キー / モード / 説明
//	dd
//	  モード: ノーマル
//	  説明: 行を消す
//
// 最初の列が折り返すときは、続きの行を 4 列字下げする。字下げの無い次の行の始まりとも、2 列の残りの列とも見分けられる。
// 最初の行の見出しも同じである。
//
//	bold、italic、underline、
//	    undercurl
//	  飾り
//
// 揃えの指定（:---:）は読むだけで、どの列も左に寄せる。

const (
	// markdownColumnGap は、列をそろえた表の、列の間の空白である。
	markdownColumnGap = "  "
	// markdownCellIndent は、組み替えた表の、残りの列の字下げの列数である（仮）。
	markdownCellIndent = 2
	// markdownKeyHang は、組み替えた表の、見出しと最初の列の、折り返した続きの行の字下げの列数である（仮）。
	markdownKeyHang = 4
)

// markdownDelimiter は、表の見出しの行の下の、区切りの行（|---|:--|）である。
var markdownDelimiter = regexp.MustCompile(`^\|? *:?-+:? *(\| *:?-+:? *)*\|?$`)

// tableLines は、段落の行 lines が表で始まれば、表の行の数を返す（始まらなければ 0）。
// 表は、見出しの行、同じ数の列の区切りの行、| を含む行の並びである。| を含まない行は、GitHub と違い、表の後の段落とする。
func tableLines(lines []string) int {
	if len(lines) < 2 || !strings.Contains(lines[0], "|") || !strings.Contains(lines[1], "|") || !markdownDelimiter.MatchString(lines[1]) {
		return 0
	}
	cols := len(splitCells(lines[1], false))
	if len(splitCells(lines[0], false)) != cols && len(splitCells(lines[0], true)) != cols {
		return 0
	}
	n := 2
	for n < len(lines) && strings.Contains(lines[n], "|") {
		n++
	}
	return n
}

// splitCells は、表の行 s をセルに分ける。\| は | に替え、セルを分けない。skipCode なら、コードの中の | でもセルを分けない。
func splitCells(s string, skipCode bool) []string {
	s = strings.TrimPrefix(strings.TrimSpace(s), "|")
	var last map[int]int
	if skipCode {
		last = lastBackticks(s)
	}
	var out []string
	var b strings.Builder
	cell := func() {
		out = append(out, strings.TrimSpace(b.String()))
		b.Reset()
	}
	for i := 0; i < len(s); {
		n := 1
		switch {
		case strings.HasPrefix(s[i:], `\|`):
			i++
		case s[i] == '\\' && i+1 < len(s):
			n = 2
		case s[i] == '`' && skipCode:
			n = codeSpan(s, i, last)
			b.WriteString(strings.ReplaceAll(s[i:i+n], `\|`, "|"))
			i += n
			continue
		case s[i] == '|':
			cell()
			i++
			if i == len(s) {
				return out
			}
			continue
		}
		b.WriteString(s[i : i+n])
		i += n
	}
	cell()
	return out
}

// tableCells は、表の行 s を cols 個までのセルに分ける。セルの足りない行は、足りないまま返す（空のセルで埋めると、列の多い表に
// 短い行が並ぶ本文で、セルの数が長さの 2 乗で増える。#768）。
// GitHub はコードの中の | でもセルを分ける（書くなら \| とする）が、| をそのまま書いた行も読めるように、GitHub の分け方で数が
// 合わなければ、コードの中の | で分けない分け方を試す。それでも多ければ、本文を落とさないように、余ったセルを最後のセルにつなげる。
func tableCells(s string, cols int) []string {
	cells := splitCells(s, false)
	if len(cells) > cols {
		cells = splitCells(s, true)
	}
	if len(cells) > cols {
		cells = append(cells[:cols-1:cols-1], strings.Join(cells[cols-1:], " | "))
	}
	return cells
}

// table は、表の行 lines（見出しの行、区切りの行、残りの行）を足す。para は、同じ並びの文書の行である。
func (f *markdownFormatter) table(containers []int, lines []string, para []markdownPiece) {
	widths := make([]int, len(splitCells(lines[1], false)))
	rows := make([][]richText, len(lines))
	for i, l := range lines {
		if i == 1 {
			continue
		}
		cells := tableCells(l, len(widths))
		if i == 0 {
			rows[i] = make([]richText, len(widths)) // stackedTable が、どの列の見出しも引けるようにする
		} else {
			rows[i] = make([]richText, len(cells))
		}
		for j, c := range cells {
			t := parseInline(c)
			if i == 0 {
				t = t.styled(StyleHelpTableHead)
			}
			rows[i][j] = t
			widths[j] = max(widths[j], StringWidth(t.text, DefaultTabStop))
		}
	}
	total := len(markdownColumnGap) * (len(widths) - 1)
	rows[1] = make([]richText, len(widths))
	for j, w := range widths {
		total += w
		rows[1][j].text = strings.Repeat(markdownRuleRune, w)
	}
	if total > f.room(containers) {
		f.stackedTable(containers, rows, para)
		return
	}
	for i, row := range rows {
		var b richBuilder
		for j, t := range row {
			b.add(t)
			if j < len(row)-1 {
				b.plain(strings.Repeat(" ", widths[j]-StringWidth(t.text, DefaultTabStop)) + markdownColumnGap)
			}
		}
		f.emit(containers, para[i].line, 0, b.done(), false)
	}
}

// stackedTable は、幅に収まらない表 rows を、行ごとに、最初の列と、字下げした残りの列に組み替えて足す。
func (f *markdownFormatter) stackedTable(containers []int, rows [][]richText, para []markdownPiece) {
	var heads richBuilder
	for _, t := range rows[0] {
		if t.text == "" {
			continue
		}
		if heads.size() > 0 {
			heads.plain(" / ")
		}
		heads.add(t)
	}
	if heads.size() > 0 {
		f.emitHanging(containers, para[0].line, 0, markdownKeyHang, heads.done(), true)
	}
	for i, row := range rows[2:] {
		source := para[i+2].line
		for j, t := range row {
			if t.text == "" {
				continue
			}
			if j == 0 {
				f.emitHanging(containers, source, 0, markdownKeyHang, t, true)
				continue
			}
			if head := rows[0][j]; len(rows[0]) > 2 && head.text != "" {
				var b richBuilder
				b.add(head)
				b.plain(": ")
				b.add(t)
				t = b.done()
			}
			f.emit(containers, source, markdownCellIndent, t, true)
		}
	}
}
