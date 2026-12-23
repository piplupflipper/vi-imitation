package editor

import (
	"cmp"
	"slices"
	"strings"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/internal/editcmd"
	"github.com/piplupflipper/vi-imitation/internal/input"
	"github.com/piplupflipper/vi-imitation/internal/ui"
)

// 接頭辞で絞らないキーの一覧（:keys）を、用途ごとの見出しで分けて出す（FR-463。基本設計 7.2）。
// 行の中身（keyRow）と、接頭辞で絞った一覧は help.go にある。

// keyGroup は、見出し 1 つと、その下に出すキーである。
type keyGroup struct {
	title string
	// entries は、1 行にまとめるキーの組の並びである。組のキーは、同じ操作を同じモードで行う（keyMergeKey）。
	entries [][]keyRow
}

// keySection は、見出しの大きな並びである。
type keySection int

const (
	// keySectionPurpose は、本体の操作の用途の分類（input.PurposeNames）である。設定の keymap に操作の ID で書いた割り当ても、
	// 操作の分類が分かるので、ここに入れる。
	keySectionPurpose keySection = iota
	// keySectionOther は、分類の無い本体の操作である。無いことを input の TestPurposes が確かめるが、あっても一覧から落とさない。
	keySectionOther
	// keySectionUser は、設定の keymap のうち、右辺をキーの列か Ex コマンドで書いたものである。
	keySectionUser
	// keySectionExtension は、拡張機能のキーである。見出しは拡張機能ごとに分ける。
	keySectionExtension
	// keySectionList は、接頭辞で絞ったキーの一覧を出すキー（g? など）である。
	keySectionList
	// keySectionOverridden は、設定の keymap が、どのモードでも上書きしたキーである。右辺が元と同じ働きの書き方（"Y": "y$"）の
	// こともあるので、見出しには「効かない」と書かない。
	keySectionOverridden
)

// keyPlace は、行を出す場所である。前の項目から順に比べる。
type keyPlace struct {
	section keySection
	// purpose は用途の分類の番号、extension は拡張機能の ID である。当たらない行では 0 と空である。
	purpose   int
	extension string
	// order は見出しの中の並びの番号、sub は同じ操作の中の並びの番号（ノーマルモードの d、dd、ビジュアルモードだけの x の順）である。
	order, sub int
}

func (p keyPlace) compare(q keyPlace) int {
	return cmp.Or(cmp.Compare(p.section, q.section), cmp.Compare(p.purpose, q.purpose), cmp.Compare(p.extension, q.extension),
		cmp.Compare(p.order, q.order), cmp.Compare(p.sub, q.sub))
}

// title は、場所 p の見出しである。
func (p keyPlace) title() string {
	switch p.section {
	case keySectionPurpose:
		return input.PurposeNames()[p.purpose]
	case keySectionUser:
		return "設定の keymap"
	case keySectionExtension:
		return "拡張機能 " + p.extension
	case keySectionList:
		return "キーの一覧を出すキー"
	case keySectionOverridden:
		return "設定の keymap が優先するキー"
	case keySectionOther:
	}
	return "その他"
}

// keyPurpose は、行 r の操作の、用途の分類と、その中の並びの番号を返す。本体の操作でなければ ok は false である。
func keyPurpose(r keyRow) (purpose, order int, ok bool) {
	switch {
	case len(r.Keys) == 0:
		return input.PurposeOf(r.Label) // Parser が先に読むキー
	case r.Ref.CommandLine():
		id, _ := input.CommandLineAction(r.Ref.ID)
		return input.PurposeOf(id)
	case r.Ref.Builtin(), r.Ref.Provider():
		return input.PurposeOf(r.Ref.ID)
	}
	return 0, 0, false
}

// groupKeyRows は、キーの一覧の行 rows（collectKeyRows の順）を、用途ごとの見出しに分ける。どの行も、どれか 1 つの組に入る。
//
// 用途の分類の中は input.PurposeOf の順、ほかの見出しの中は rows の順（拡張機能なら宣言ファイルに書いた順）に並べ、同じ操作の行は隣に置く。
// 同じ操作を同じモードで行う行（h と <Left>、guu と gugu）は 1 つの組にまとめる。出どころと説明文の違う行はまとめない。
// 設定の keymap が上書きした行は、一部のモードだけの上書きでも、ほかの行とまとめない。<CR> は設定の keymap を通すので（selectKeyRow）、
// 上書きした先がキーごとに違うと、組の最初のキーでは、選んだキーと違う動きになるためである。
// 設定の keymap の項目を通って元の操作になる行（keyRow.Via）も、項目がキーごとに違うのでまとめない。
//
// req: FR-463
func groupKeyRows(rows []keyRow) []keyGroup {
	first := map[editcmd.Ref]int{} // 操作の最初の行の番号
	for i, r := range rows {
		if _, ok := first[r.Ref]; !ok {
			first[r.Ref] = i
		}
	}
	place := func(r keyRow) keyPlace {
		p := keyPlace{section: keySectionOther}
		purpose, order, ok := keyPurpose(r)
		switch {
		case ok:
			p.section, p.purpose, p.order = keySectionPurpose, purpose, order
		case strings.HasPrefix(r.Ref.ID, input.KeyListPrefix):
			p.section = keySectionList
		case r.Source == sourceUser:
			p.section = keySectionUser
		case r.Source == sourceExtension:
			p.section, p.extension, p.order = keySectionExtension, r.Extension, first[r.Ref]
		}
		if r.Modes&input.MapNormal == 0 {
			p.sub = 2
		}
		if r.Line {
			p.sub++
		}
		if r.fullyOverridden() {
			p.section = keySectionOverridden
		}
		return p
	}
	type placed struct {
		place keyPlace
		row   keyRow
	}
	ps := make([]placed, len(rows))
	for i, r := range rows {
		ps[i] = placed{place(r), r}
	}
	slices.SortStableFunc(ps, func(a, b placed) int { return a.place.compare(b.place) })

	var groups []keyGroup
	var merged map[keyMergeKey]int // 今の見出しの中の、組の番号
	for _, p := range ps {
		if title := p.place.title(); len(groups) == 0 || groups[len(groups)-1].title != title {
			groups, merged = append(groups, keyGroup{title: title}), map[keyMergeKey]int{}
		}
		g := &groups[len(groups)-1]
		if p.row.Overridden == 0 && len(p.row.Via) == 0 && len(p.row.Keys) > 0 {
			k := mergeKeyOf(p.row)
			if i, ok := merged[k]; ok {
				g.entries[i] = append(g.entries[i], p.row)
				continue
			}
			merged[k] = len(g.entries)
		}
		g.entries = append(g.entries, []keyRow{p.row})
	}
	return groups
}

// keyMergeKey は、1 行にまとめられる行（同じ操作を同じモードで行い、同じ説明の行）で等しくなる値である。設定の keymap が関わらない行だけを比べる。
// dd と d は Kind と Ref が同じなので、Line も比べる。設定の keymap の右辺のキーの列は、Description に入っている。
type keyMergeKey struct {
	kind              input.BindingKind
	ref               editcmd.Ref
	line, commandLine bool
	modes             input.MapMode
	source            keySource
	description       string
}

func mergeKeyOf(r keyRow) keyMergeKey {
	return keyMergeKey{r.Kind, r.Ref, r.Line, r.CommandLine, r.Modes, r.Source, r.Description}
}

// keyLineIndent は、見出しの下の行の字下げである。
const keyLineIndent = "  "

// groupedKeyLines は、見出しに分けたキーの一覧を、列数 width に収まる行にする。
// at は、行ごとの、<CR> で実行するキーの行（まとめた組では最初のキー。どれも同じ操作である）で、見出しと空の行では nil である。
// headings は、見出しの行の番号である。
//
// 見出しの前には空の行を置き、段落のモーション（} と {）で見出しから見出しへ移れるようにする。
// 見出しの下の行は、キー、モード、説明の順で、列は見出しごとにそろえる。まとめたキーは空白で区切る（空白のキーの表記は <Space> なので紛れない）。
// 出どころは、拡張機能なら見出しに出るので、列にせず、用途の分類の中の設定の行と、効かないキーの拡張機能の行だけ説明の後に書く。
// 幅に収まらない説明は折り返し、続きの行は説明の列にそろえる。続きの行の at は、最初の行と同じである。
//
// req: FR-463
func groupedKeyLines(groups []keyGroup, width, tabStop int) (lines []string, at []*keyRow, headings []int) {
	add := func(l string, r *keyRow) { lines, at = append(lines, l), append(at, r) }
	for i, g := range groups {
		if i > 0 {
			add("", nil)
		}
		headings = append(headings, len(lines))
		add(g.title, nil)
		labels, modes := make([]string, len(g.entries)), make([]string, len(g.entries))
		lw, mw := 0, 0
		for j, rs := range g.entries {
			var ls []string
			for _, r := range rs {
				ls = append(ls, r.Label)
			}
			labels[j], modes[j] = strings.Join(ls, " "), rs[0].modeColumn()
			lw, mw = max(lw, ui.StringWidth(labels[j], tabStop)), max(mw, len(modes[j]))
		}
		pad := func(s string, w int) string { return s + strings.Repeat(" ", max(w-ui.StringWidth(s, tabStop), 0)) }
		indent := len(keyLineIndent) + lw + 2 + mw + 2
		for j, rs := range g.entries {
			desc := rs[0].describe()
			switch {
			case rs[0].fullyOverridden():
				// 設定が優先することは見出しに書いてあるので、行ごとの印（describe）は付けない。
				desc = rs[0].Description
				if rs[0].Source == sourceExtension {
					desc += "（拡張機能 " + rs[0].Extension + "）"
				}
			case rs[0].Source == sourceUser && g.title != (keyPlace{section: keySectionUser}).title():
				desc += "（設定）"
			}
			head := keyLineIndent + pad(labels[j], lw) + "  " + pad(modes[j], mw) + "  "
			for _, l := range wrapPhrases(desc, max(width-indent, 20), tabStop) {
				add(head+l, &rs[0])
				head = strings.Repeat(" ", indent)
			}
		}
	}
	return lines, at, headings
}

// wrapPhrases は、s を、列数 width に収まる行に折り返す。切る位置は、lineWrap.wordBreak の折り返し（FR-385。欧文の単語の途中で切らず、
// 句読点と閉じ括弧を行の頭に置かない）と同じである。空白の位置でだけ切る ui.WrapText は、空白の少ない日本語の文を
// 「HEAD」だけの行のような短い行に切ることがあるので使わない。空の s は 1 行にする。
//
// 最後の行が minLastLine 列より短く（「く」だけなど）なるときは、行の数が増えない範囲で幅を狭め、前の行の文字を最後の行へ送る。
func wrapPhrases(s string, width, tabStop int) []string {
	out := breakPhrases(s, width, tabStop)
	last := func(ls []string) int { return ui.StringWidth(ls[len(ls)-1], tabStop) }
	for w := width - 1; len(out) > 1 && last(out) < minLastLine && w > 0; w-- {
		ls := breakPhrases(s, w, tabStop)
		if len(ls) > len(out) {
			break
		}
		if last(ls) > last(out) {
			out = ls
		}
	}
	return out
}

// minLastLine は、折り返した説明の最後の行に置きたい列数（全角の 4 文字）である。
const minLastLine = 8

// breakPhrases は、wrapPhrases の、最後の行の長さを見ずに幅 width で切る形である。
func breakPhrases(s string, width, tabStop int) []string {
	w := (&ui.Renderer{Width: width}).WrapLines(ui.LineLayout{TabStop: tabStop, WordBreak: true})
	var out []string
	from := 0
	for k := 1; k < w.Rows(0, s); k++ {
		to := w.ByteAt(0, s, k*w.Width()) // 見た目の行の左の端の列は、どの行でも k × 幅である（ui.WrapLines）
		out = append(out, strings.TrimRight(s[from:to], " "))
		from = to
	}
	return append(out, strings.TrimRight(s[from:], " "))
}

// headingReveal は、見出しの前の空の行へ下がったときに、その下に見せる行数（見出しと、キーの 2 行）である。
const headingReveal = 3

// revealHeading は、見出しで分けたキーの一覧 f で、キーを処理した後に呼ぶ。カーソルが下へ動いて見出しの前の空の行に着き（}、j）、
// 見出しが窓の下に隠れるなら、見えるところまで表示領域を送る。} は空の行に止まるので、送らないと、どの見出しへ来たのかが見えないためである。
//
// 着いた行が窓の外なら、その行を窓の最初の行にする。窓の中か、すぐ下なら、headingReveal 行が見えるだけ送る。
// 設定の scroll.margin が headingReveal 以上なら、描画が余白を残すので何もしない。
// scroll.margin をこの窓だけ大きくしないのは、<C-e> と zt（internal/command）が設定の値で位置を決め、描画の余白と食い違うためである。
//
// req: FR-463
func (e *Editor) revealHeading(f *floatState) {
	line, from := f.bs.state.Cursor().Line, f.groupedLine
	f.groupedLine = line
	vp := f.bs.state.Viewport
	if line <= from || f.bs.buf.Line(line) != "" || e.margins().Rows >= headingReveal || vp == nil {
		return
	}
	top, rows := vp.Top(), vp.Rows()
	if line+headingReveal < top+rows {
		return
	}
	if line > top+rows {
		top = line
	} else {
		top = line + headingReveal + 1 - rows
	}
	// 窓が低くても、カーソルの行は窓に残す。
	vp.SetView(max(min(top, line, f.bs.buf.LineCount()-rows), 0), 0, line)
}

// headingDecorations は、行 headings の全体に付ける、見出しの色の範囲を返す。
func headingDecorations(lines []string, headings []int) []ext.Decoration {
	out := make([]ext.Decoration, len(headings))
	for i, n := range headings {
		out[i] = ext.Decoration{
			Range: ext.Range{Start: ext.Position{Line: n}, End: ext.Position{Line: n, Byte: len(lines[n])}},
			Style: ui.StyleHelpHeading,
		}
	}
	return out
}
