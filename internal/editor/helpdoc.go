package editor

import (
	"path"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/piplupflipper/vi-imitation/docs"
	"github.com/piplupflipper/vi-imitation/internal/ui"
)

// ヘルプが読む文書（本体に埋め込んだ docs の文書）の、節と表と語の引き方（#757。基本設計 7.2）。
//
// 語の説明（helpword.go）は、docs/usage.md から次の 3 つを材料にする。
//
//   - 表の行（「Ex コマンドの一覧」「設定の名前の一覧」「設定ファイルの項目」）の説明の列。コマンドと設定の説明と補足になる
//   - 節の印（helpWordsMark）。その節がどの語を扱うかを、文書の側に書いたもの。語の説明の「詳しく」になる
//   - `…` と見出し。語の一覧に無い語（:help >>、文書の節の名前）を、その語のある節へ案内する（helpDoc.find）

// usagePath は、:help の文書（docs/usage.md）の、docs/ からの相対パスである。
const usagePath = "usage.md"

// helpWordsMark は、節の印の行の始まりである。見出しのすぐ後（空行は挟んでよい）に、次の 1 行を書く。
//
//	<!-- help-words: jump-older jump-newer :jumps dap mouse.* -->
//
// 語は空白で区切り、操作の ID、: で始まるコマンド、設定の名前、キー、拡張機能の ID を書く。末尾の * は、その前の部分で始まる語の全部を表す。
// 1 行の HTML のコメントなので、GitHub にも、ヘルプの表示（ui.FormatMarkdown）にも、--docs にも出ない。
// 語がどれも引けるものであることは、テスト（TestHelpWordMarks）が確かめる。
const helpWordsMark = "<!-- help-words: " //nolint:gosec // G101 は名前の "pW" を pw と読む。文書の印で、資格情報ではない

// 操作の ID の一覧の印（docs/usage.md。internal/input の TestActionIDDoc が同じ印で表を照合する）。
// 一覧の行は操作の表から作れるので、文書から語を引くときの候補にしない（helpDoc.find）。
const (
	actionIDsBegin = "<!-- action-ids:begin -->"
	actionIDsEnd   = "<!-- action-ids:end -->"
)

// 語の説明の材料にする表のある節の見出し（docs/usage.md）。
const (
	commandsSection = "Ex コマンドの一覧"
	optionsSection  = "設定の名前の一覧"
	settingsSection = "設定ファイルの項目"
)

// helpDoc は、ヘルプで開ける文書 1 つである。作った後は、anchors のほかは変えない。
type helpDoc struct {
	// path は、docs/ からの相対パスである。文書の中の、ほかの文書へのリンクを解く基準にする。
	path     string
	lines    []string
	headings []docs.Heading
	// anchorLines は、見出しを指すリンクの # より後の部分から、見出しの行を引く表である。文書の全体の整形（ui.FormatMarkdown）から作り、
	// 時間がかかるので、リンクを初めてたどるときに 1 回だけ作る（anchor）。
	anchorLines map[string]int
	// parsed は、行ごとの語である（find）。語を探す文書（usage.md）だけが持つ。
	parsed []helpMDLine
}

// newHelpDoc は、文書 text の見出しを読む。
func newHelpDoc(p, text string) *helpDoc {
	text = strings.TrimRight(text, "\n")
	return &helpDoc{path: p, lines: strings.Split(text, "\n"), headings: docs.Headings(text)}
}

// heading は、行 line を含む最も内側の節の見出しの添字を返す。見出しより前の行なら -1 である。
func (d *helpDoc) heading(line int) int {
	i, ok := slices.BinarySearchFunc(d.headings, line, func(h docs.Heading, l int) int { return h.Line - l })
	if ok {
		return i
	}
	return i - 1
}

// section は、見出し i の節の行の範囲 [from, to) を返す。節は、同じかより上の段の次の見出しの手前まで（下の段の節を含む）である。
func (d *helpDoc) section(i int) (from, to int) {
	from, to = d.headings[i].Line, len(d.lines)
	for _, n := range d.headings[i+1:] {
		if n.Level <= d.headings[i].Level {
			return from, n.Line
		}
	}
	return from, to
}

// own は、見出し i の節のうち、次の見出しの手前までの行の範囲 [from, to) を返す（下の段の節を含まない）。
func (d *helpDoc) own(i int) (from, to int) {
	if i+1 < len(d.headings) {
		return d.headings[i].Line, d.headings[i+1].Line
	}
	return d.headings[i].Line, len(d.lines)
}

// title は、見出し i の文字列を、記号（`）を外して返す。
func (d *helpDoc) title(i int) string { return strings.ReplaceAll(d.headings[i].Title, "`", "") }

// headingNamed は、文字列が name の見出しの添字を返す。` と、英字の大文字と小文字は区別しない（:help lsp で「LSP」の節）。
func (d *helpDoc) headingNamed(name string) (int, bool) {
	name = strings.ReplaceAll(strings.TrimSpace(strings.TrimLeft(name, "#")), "`", "")
	for _, eq := range []func(a, b string) bool{func(a, b string) bool { return a == b }, strings.EqualFold} {
		for i := range d.headings {
			if eq(d.title(i), name) {
				return i, true
			}
		}
	}
	return 0, false
}

// anchor は、見出しを指すリンクの # より後の部分 fragment から、見出しの行を返す。
func (d *helpDoc) anchor(fragment string) (int, bool) {
	if d.anchorLines == nil {
		d.anchorLines = map[string]int{}
		// 番号の付く見出し（同じ文字列の 2 つ目）は文書の全体で数えるので、節でなく全体を整形する。幅は見出しに関わらない。
		for _, h := range ui.FormatMarkdown(strings.Join(d.lines, "\n"), 1000).Headings {
			d.anchorLines[h.Anchor] = h.Source
		}
	}
	l, ok := d.anchorLines[fragment]
	return l, ok
}

// rows は、見出しが title の節の表の行を、最初の列と最後の列に分けて返す。表の見出しと区切りの行は、最初の列に `…` が無いので入らない。
func (d *helpDoc) rows(title string) []helpRow {
	i, ok := d.headingNamed(title)
	if !ok {
		return nil
	}
	return d.tableRows(i)
}

// helpRow は、文書の表の 1 行である。names は最初の列の `…`、cell は最初の列、text は最後の列（どちらも Markdown）である。
type helpRow struct {
	names      []string
	cell, text string
}

// tableRows は、見出し i の節（下の段の節を含まない）の表の行を返す。
func (d *helpDoc) tableRows(i int) []helpRow {
	var out []helpRow
	from, to := d.own(i)
	for _, l := range d.lines[from:to] {
		if r, ok := parseHelpRow(l); ok {
			out = append(out, r)
		}
	}
	return out
}

// parseHelpRow は、表の行 l を読む。最初の列に `…` が無ければ false を返す。
func parseHelpRow(l string) (helpRow, bool) {
	body, ok := strings.CutPrefix(l, "| ")
	if !ok {
		return helpRow{}, false
	}
	cells := strings.Split(strings.TrimSuffix(body, " |"), " | ")
	names := codeSpans(cells[0])
	return helpRow{names: names, cell: cells[0], text: strings.TrimSpace(cells[len(cells)-1])}, len(names) > 0 && len(cells) > 1
}

// marks は、節の印（helpWordsMark）の語から、見出しの添字を、文書の順に引く表を返す。
func (d *helpDoc) marks() map[string][]int {
	out := map[string][]int{}
	for i := range d.headings {
		from, to := d.own(i)
		for _, l := range d.lines[from:to] {
			rest, ok := strings.CutPrefix(l, helpWordsMark)
			if !ok {
				continue
			}
			for _, w := range strings.Fields(strings.TrimSuffix(rest, "-->")) {
				out[w] = append(out[w], i)
			}
		}
	}
	return out
}

// helpMDLine は、文書の 1 行を、語を探すために読んだものである。
type helpMDLine struct {
	// spans は行の `…` の中身、defs はそのうち定義の行（見出し、表の最初の列、「- `…`: 」の箇条書き）の名前である。
	spans, defs []string
	heading     bool
}

// parse は、語を探す（find）ために、文書の行を 1 回だけ読む。
// コードの区画の中の行と、操作の ID の一覧と、節の印の行は、`…` の候補にしない。
func (d *helpDoc) parse() {
	d.parsed = make([]helpMDLine, len(d.lines))
	inCode, inIDs := false, false
	for i, l := range d.lines {
		switch {
		case strings.HasPrefix(l, "```"):
			inCode = !inCode
			continue
		case l == actionIDsBegin, l == actionIDsEnd:
			inIDs = l == actionIDsBegin
			continue
		case inCode, inIDs, strings.HasPrefix(l, helpWordsMark):
			continue
		}
		p := helpMDLine{spans: codeSpans(l), heading: strings.HasPrefix(l, "#")}
		switch {
		case p.heading:
			p.defs = p.spans
		case strings.HasPrefix(l, "|"):
			if cell, _, ok := strings.Cut(l[1:], " |"); ok && namesOnly(cell) {
				p.defs = codeSpans(cell)
			}
		case len(p.spans) > 0 && strings.HasPrefix(l, "- `"+p.spans[0]+"`:"):
			// 定義の箇条書きは「- `語`: 説明」の形に限る。注記の箇条書き（- `sa` の前の回数は…）は定義として扱わない（#233）。
			p.defs = p.spans[:1]
		}
		d.parsed[i] = p
	}
}

// find は、語の一覧に無い語 word のある行を、文書から探す。最初に当たった段の、最初の行を返す。
// 語の一覧の名前の前方一致（:help reg で :registers）に当たれば、行の代わりにその名前を返す。
//
//  1. 定義の行（見出し、表の最初の列、「- `…`: 」で始まる箇条書き）の `…` が、word か :word と一致する行。
//     word の後に空白が続く形（`:acp.prompt <プロンプト>`）も一致とみなす
//  2. `…` が 1 と同じく一致する行
//  3. 設定の例の JSON のキー（"word"）を含む行。点で区切った名前は、最後の部分（"historySize"）でも探す
//  4. 定義の行の `…` のうち、word か :word で始まるもの
//  5. 語が 2 文字以上なら、語を含む見出し
//
// 語の一部だけを含む本文の行には当てない（PR #230 のレビュー）。
func (d *helpDoc) find(word string) (line int, name string, ok bool) {
	forms := []string{word}
	if !strings.HasPrefix(word, ":") {
		forms = append(forms, ":"+word)
	}
	exact := func(span, f string) bool { return span == f || strings.HasPrefix(span, f+" ") }
	search := func(pick func(helpMDLine) []string, match func(string, string) bool) (int, string, bool) {
		for _, f := range forms {
			for i, p := range d.parsed {
				if j := slices.IndexFunc(pick(p), func(s string) bool { return match(s, f) }); j >= 0 {
					return i, pick(p)[j], true
				}
			}
		}
		return 0, "", false
	}
	defs := func(p helpMDLine) []string { return p.defs }
	spans := func(p helpMDLine) []string { return p.spans }
	for _, pick := range []func(helpMDLine) []string{defs, spans} {
		if i, _, ok := search(pick, exact); ok {
			return i, "", true
		}
	}
	keys := []string{`"` + word + `"`}
	if j := strings.LastIndexByte(word, '.'); j >= 0 && j+1 < len(word) {
		keys = append(keys, `"`+word[j+1:]+`"`)
	}
	for _, k := range keys {
		if i := slices.IndexFunc(d.lines, func(l string) bool { return strings.Contains(l, k) }); i >= 0 {
			return i, "", true
		}
	}
	if i, name, ok := search(defs, strings.HasPrefix); ok {
		return i, name, true
	}
	if utf8.RuneCountInString(word) >= 2 {
		for _, h := range d.headings {
			if strings.Contains(h.Title, word) {
				return h.Line, "", true
			}
		}
	}
	return 0, "", false
}

// doc は、本体に埋め込んだ文書（usage.md、agent/ の文書、debugging.md）を、docs/ からの相対パスで引く。無ければ false を返す。
func (s *helpSource) doc(p string) (*helpDoc, bool) {
	if d, ok := s.docs[p]; ok {
		return d, true
	}
	for _, t := range docs.Topics() {
		if t.File == p {
			d := newHelpDoc(p, t.Text)
			s.docs[p] = d
			return d, true
		}
	}
	return nil, false
}

// linkedPath は、文書 from の中のリンクのパス p を、docs/ からの相対パスにする。
func linkedPath(from, p string) string { return path.Join(path.Dir(from), p) }
