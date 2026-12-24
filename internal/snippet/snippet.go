// Package snippet は、スニペットの本文の書式（VS Code と LSP 3.17 のスニペットの構文）を読み、入れるテキストと入力位置の並びに展開する
// （FR-494。基本設計 6.3 の 2/2 の「#820 のスニペット」）。
//
// 扱うのは文字列だけで、本文がどこから来たか（スニペットの JSON ファイルか、言語サーバーの候補か）と、バッファと、入力位置の移動は知らない。
// JSON ファイルは internal/config が読み、バッファへ入れることと入力位置の移動は internal/editor が行う。
//
// 扱う書式は次のとおりである。
//
//   - $1、${1}: 入力位置
//   - ${1:既定の文字列}: 既定の文字列のある入力位置。既定の文字列の中に、別の入力位置を書ける
//   - ${1|a,b|}: 選択肢。先頭の値を既定の文字列にする
//   - $0、${0}、${0:既定の文字列}: 最後の入力位置。書かなければ、本文の終わりが最後の入力位置になる
//   - \$、\}、\\（選択肢の中ではさらに \, と \|）: エスケープ。ほかの文字の前の \ は、\ のまま残す
//
// 数字、文字、_、{ のどれも続かない $ は、ただの文字である（Markdown の $$ など）。
// 変数（$TM_FILENAME、${NAME:既定}）と変換（${1/正規表現/置き換え/}）は扱わず、ErrUnsupported を返す。
// ただし、言語サーバーの候補の本文（ParseServer）では、知らない名前の変数を、名前を入れて読む（ParseServer の doc）。
//
// 基本設計 2 章の土台の層にあり、このリポジトリの他のパッケージを import しない。
package snippet

import (
	"cmp"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode"
)

// ErrUnsupported は、本文が、扱わない書式（変数と変換）を使っていることである。Parse の誤りを errors.Is で見分ける。
var ErrUnsupported = errors.New("扱わない書式")

// maxDepth は、入力位置の入れ子の深さの上限である。maxText は、展開したテキストの大きさの上限（バイト）である。
// 同じ番号の入力位置は既定の文字列を写すので、短い本文でも、入れ子の写しを重ねると展開したテキストが指数で延びる。
const (
	maxDepth = 50
	maxText  = 1 << 20
	// maxNodes は、展開でたどる部分（文字列と入力位置）の数の上限である。文字を入れない写しの重なり（${1:$2$2}${2:$3$3}…）は、
	// テキストが延びないので maxText では止まらない。friendly-snippets の本文は、多くても数十個である。
	maxNodes = 1 << 16
	// maxDigits は、入力位置の番号の桁の数の上限である。
	maxDigits = 9
	// firstVariable は、知らない名前の変数の入力位置（ParseServer）に、現れた順に振る番号の最初である。
	// 本文に書ける番号（maxDigits 桁まで）のどれよりも大きいので、番号のある入力位置の後に並ぶ。
	firstVariable = 1_000_000_000
)

// knownVariables は、値の決まった変数の名前である。2026-12-24 に、microsoft/vscode の
// src/vs/editor/contrib/snippet/common/snippetVariableNames.ts の KnownSnippetVariableNames
// （コミット dd131e0a25ea0aba8eff7aeb305bde323beeed40）から写した。LSP 3.17 の「Snippet Syntax」と VS Code の文書が挙げる名前は、
// すべてこの表に入っている。
var knownVariables = func() map[string]bool {
	m := map[string]bool{}
	for _, n := range strings.Fields(`
		TM_SELECTED_TEXT TM_CURRENT_LINE TM_CURRENT_WORD TM_LINE_INDEX TM_LINE_NUMBER TM_FILENAME TM_FILENAME_BASE
		TM_DIRECTORY TM_DIRECTORY_BASE TM_FILEPATH
		CURRENT_YEAR CURRENT_YEAR_SHORT CURRENT_MONTH CURRENT_DATE CURRENT_HOUR CURRENT_MINUTE CURRENT_SECOND CURRENT_MILLISECOND
		CURRENT_DAY_NAME CURRENT_DAY_NAME_SHORT CURRENT_MONTH_NAME CURRENT_MONTH_NAME_SHORT CURRENT_SECONDS_UNIX
		CURRENT_MILLISECONDS_UNIX CURRENT_TIMEZONE_OFFSET CURRENT_TIMEZONE_NAME
		SELECTION CLIPBOARD CURSOR_INDEX CURSOR_NUMBER RELATIVE_FILEPATH WORKSPACE_NAME WORKSPACE_FOLDER
		BLOCK_COMMENT_START BLOCK_COMMENT_END LINE_COMMENT RANDOM RANDOM_HEX UUID`) {
		m[n] = true
	}
	return m
}()

// Snippet は、読んだ本文である。読んだ後は変わらない。
type Snippet struct {
	nodes []node
	// defaults は、番号から、その番号の既定の文字列（最初に既定を書いた所のもの）への対応である。
	defaults map[int][]node
}

// node は、本文の 1 つの部分である。stop が偽なら文字列 text、真なら番号 num の入力位置である。
type node struct {
	text string
	stop bool
	num  int
}

// Parse は、本文 body を読む。改行の "\r\n" と "\r" は "\n" にし、タブ文字のほかの制御文字は捨てる。
// 閉じていない ${、番号でも名前でもない ${、選択肢の | の後に } が無いもの、入れ子の深すぎるもの、展開すると大きすぎるものは誤りである。
// 誤りの位置は、整えた後の本文の先頭から数えた文字の番号（1 始まり）で書く。
//
// req: FR-494
func Parse(body string) (*Snippet, error) {
	return (&parser{src: normalize(body), sn: &Snippet{defaults: map[int][]node{}}}).parse()
}

// ParseServer は、Parse と同じく本文を読むが、知らない名前（knownVariables に無い名前）の変数を、LSP 3.17 の「Snippet Syntax」のとおり、
// 名前を入れて読む。言語サーバーの候補の本文に使う（FR-496）。vscode-css-language-server は、SCSS の引数のある mixin と関数の候補に、
// 引数の名前の $ をエスケープせずに foo(${1:$a}, ${2:$b}) を返す。
//
//   - 入力位置の既定の文字列の中にあるものは、名前（$a なら a）を文字として入れるだけで、入力位置にしない
//   - 入力位置の外にあるものは、名前を既定の文字列にした入力位置にする。番号のある入力位置の後、$0 の前に、現れた順に移る。
//     同じ名前の 2 か所目以降は、同じ番号の 2 か所目以降と同じく、文字だけを入れる
//   - ${a:既定} は、名前でなく既定の文字列を使う
//
// 値の決まった変数と、変換（${a/正規表現/置き換え/} を含む）は、Parse と同じく ErrUnsupported である。
//
// req: FR-496
func ParseServer(body string) (*Snippet, error) {
	return (&parser{src: normalize(body), sn: &Snippet{defaults: map[int][]node{}}, variables: map[string]int{}}).parse()
}

// parse は、本文の全体を読み、展開の大きさを確かめる。
func (p *parser) parse() (*Snippet, error) {
	nodes, err := p.sequence(0)
	if err != nil {
		return nil, err
	}
	for name, num := range p.variables {
		if _, ok := p.sn.defaults[num]; !ok {
			p.sn.defaults[num] = []node{{text: name}}
		}
	}
	p.sn.nodes = nodes
	if r := p.sn.render(); r.over {
		return nil, fmt.Errorf("展開すると大きすぎる（上限は %d バイト、入力位置と文字列を合わせて %d 個）", maxText, maxNodes)
	}
	return p.sn, nil
}

// normalize は、本文の改行をそろえ、タブ文字と改行のほかの制御文字を捨てる。
func normalize(s string) string {
	if strings.Contains(s, "\r") {
		s = strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\r", "\n")
	}
	return strings.Map(func(r rune) rune {
		if r != '\n' && r != '\t' && unicode.IsControl(r) {
			return -1
		}
		return r
	}, s)
}

// parser は、本文を先頭から読む。
type parser struct {
	src string
	at  int
	sn  *Snippet
	// variables は、入力位置にした変数の名前から番号への対応である。nil なら、知らない名前の変数も扱わない（Parse）。
	variables map[string]int
}

// errorAt は、バイトの位置 at の誤りを作る。
func (p *parser) errorAt(at int, format string, args ...any) error {
	return fmt.Errorf("本文の %d 文字目: %w", len([]rune(p.src[:at]))+1, fmt.Errorf(format, args...))
}

// sequence は、文字列と入力位置の並びを読む。depth が 0 なら本文の終わりまで、そうでなければ閉じの } の手前まで読む。
func (p *parser) sequence(depth int) ([]node, error) {
	var nodes []node
	var text strings.Builder
	flush := func() {
		if text.Len() > 0 {
			nodes = append(nodes, node{text: text.String()})
			text.Reset()
		}
	}
	for p.at < len(p.src) {
		c := p.src[p.at]
		switch {
		case c == '\\' && p.at+1 < len(p.src) && strings.IndexByte(`$}\`, p.src[p.at+1]) >= 0:
			text.WriteByte(p.src[p.at+1])
			p.at += 2
		case c == '}' && depth > 0:
			flush()
			return nodes, nil
		case c == '$':
			if ns, ok, err := p.variable(depth); err != nil {
				return nil, err
			} else if ok {
				flush()
				nodes = append(nodes, ns...)
				continue
			}
			n, ok, err := p.dollar(depth)
			if err != nil {
				return nil, err
			}
			if !ok {
				text.WriteByte('$')
				p.at++
				continue
			}
			flush()
			nodes = append(nodes, n)
		default:
			text.WriteByte(c)
			p.at++
		}
	}
	flush()
	return nodes, nil
}

// variable は、$ で始まる部分が知らない名前の変数なら読む（ParseServer の doc）。変数でないか、扱わない変数なら、読み進めずに ok を偽で返し、
// dollar に任せる。
func (p *parser) variable(depth int) (ns []node, ok bool, err error) {
	start := p.at
	rest, braced := strings.CutPrefix(p.src[start+1:], "{")
	if p.variables == nil || rest == "" || !isNameStart(rest[0]) {
		return nil, false, nil
	}
	name := name(rest)
	if knownVariables[name] {
		return nil, false, nil
	}
	p.at = len(p.src) - len(rest) + len(name)
	def, hasDefault := []node{{text: name}}, false
	if braced {
		if p.at >= len(p.src) {
			return nil, false, p.errorAt(start, "${ が閉じていない")
		}
		switch p.src[p.at] {
		case '}':
		case ':':
			if depth >= maxDepth {
				return nil, false, p.errorAt(start, "入力位置の入れ子が深すぎる")
			}
			p.at++
			hasDefault = true
			if def, err = p.sequence(depth + 1); err != nil {
				return nil, false, err
			}
			if p.at >= len(p.src) {
				return nil, false, p.errorAt(start, "${ が閉じていない")
			}
		case '/':
			return nil, false, p.errorAt(start, "%w（変数の変換）", ErrUnsupported)
		default:
			return nil, false, p.errorAt(p.at, "変数の名前の後に }、: のどれも無い")
		}
		p.at++ // 閉じの }
	}
	if depth > 0 {
		return def, true, nil
	}
	num, seen := p.variables[name]
	if !seen {
		num = firstVariable + len(p.variables)
		p.variables[name] = num
	}
	if _, dup := p.sn.defaults[num]; hasDefault && !dup {
		p.sn.defaults[num] = def
	}
	return []node{{stop: true, num: num}}, true, nil
}

// dollar は、$ で始まる部分を読む。ただの文字の $ なら、読み進めずに ok を偽で返す。
func (p *parser) dollar(depth int) (n node, ok bool, err error) {
	start := p.at
	rest := p.src[start+1:]
	switch {
	case rest == "":
		return node{}, false, nil
	case isDigit(rest[0]):
		p.at++
		n.stop = true
		n.num, err = p.number()
		return n, true, err
	case isNameStart(rest[0]):
		return node{}, false, p.errorAt(start, "%w（変数 $%s）", ErrUnsupported, name(rest))
	case rest[0] != '{':
		return node{}, false, nil
	}
	rest = rest[1:]
	switch {
	case rest != "" && isNameStart(rest[0]):
		return node{}, false, p.errorAt(start, "%w（変数 ${%s}）", ErrUnsupported, name(rest))
	case rest == "" || !isDigit(rest[0]):
		return node{}, false, p.errorAt(start, "${ の後に番号が無い")
	}
	p.at += 2
	num, err := p.number()
	if err != nil {
		return node{}, false, err
	}
	n = node{stop: true, num: num}
	if p.at >= len(p.src) {
		return node{}, false, p.errorAt(start, "${ が閉じていない")
	}
	var def []node
	hasDefault := true
	switch p.src[p.at] {
	case '}':
		hasDefault = false
	case ':':
		if depth >= maxDepth {
			return node{}, false, p.errorAt(start, "入力位置の入れ子が深すぎる")
		}
		p.at++
		if def, err = p.sequence(depth + 1); err != nil {
			return node{}, false, err
		}
		if p.at >= len(p.src) {
			return node{}, false, p.errorAt(start, "${ が閉じていない")
		}
	case '|':
		p.at++
		first, err := p.choices(start)
		if err != nil {
			return node{}, false, err
		}
		if first != "" {
			def = []node{{text: first}}
		}
	case '/':
		return node{}, false, p.errorAt(start, "%w（入力位置の変換）", ErrUnsupported)
	default:
		return node{}, false, p.errorAt(p.at, "番号の後に }、:、| のどれも無い")
	}
	p.at++ // 閉じの }
	if _, dup := p.sn.defaults[num]; hasDefault && !dup {
		p.sn.defaults[num] = def
	}
	return n, true, nil
}

// choices は、選択肢を閉じの | まで読み、先頭の値を返す。読み終わりは閉じの } である。start は ${ の位置である。
func (p *parser) choices(start int) (string, error) {
	var first strings.Builder
	in := true // 先頭の値を読んでいる間か
	for p.at < len(p.src) {
		c := p.src[p.at]
		switch {
		case c == '\\' && p.at+1 < len(p.src) && strings.IndexByte(`$}\,|`, p.src[p.at+1]) >= 0:
			p.at++
			c = p.src[p.at]
		case c == ',':
			in = false
		case c == '|':
			p.at++
			if p.at >= len(p.src) || p.src[p.at] != '}' {
				return "", p.errorAt(start, "選択肢の閉じの | の後に } が無い")
			}
			return first.String(), nil
		}
		if in {
			first.WriteByte(c)
		}
		p.at++
	}
	return "", p.errorAt(start, "選択肢が閉じていない")
}

// number は、入力位置の番号を読む。
func (p *parser) number() (int, error) {
	start, n := p.at, 0
	for p.at < len(p.src) && isDigit(p.src[p.at]) {
		if p.at-start >= maxDigits {
			return 0, p.errorAt(start, "入力位置の番号が大きすぎる")
		}
		n = n*10 + int(p.src[p.at]-'0')
		p.at++
	}
	return n, nil
}

func isDigit(c byte) bool { return c >= '0' && c <= '9' }

func isNameStart(c byte) bool { return c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' }

// name は、s の先頭の変数の名前を返す。
func name(s string) string {
	i := 0
	for i < len(s) && (isNameStart(s[i]) || isDigit(s[i])) {
		i++
	}
	return s[:i]
}

// Stop は、展開したテキストの中の 1 つの入力位置である。
type Stop struct {
	// Number は、本文に書いた番号である。本文に $0 が無いときに足した最後の入力位置は 0 である。
	// 知らない名前の変数の入力位置（ParseServer）には、本文に書けるどの番号よりも大きい番号を振る。
	Number int
	// Start と End は、既定の文字列の範囲 [Start, End) で、Expansion.Text のバイトの位置である。既定の文字列が無ければ同じ位置である。
	Start, End int
	// Parent は、この入力位置を既定の文字列の中に書いた入力位置の、Expansion.Stops の添字である。無ければ -1 である。
	Parent int
	// Order は、本文に現れる順（0 始まり）である。入れ子の入力位置は、それを含む入力位置の後になる。
	// 同じ位置に並んだ入力位置（$2$1）の、どちらが前かを見分けるのに使う。
	Order int
}

// Expansion は、展開したスニペットである。
type Expansion struct {
	// Text は、入れるテキストである。改行は "\n" である。
	Text string
	// Stops は、入力位置を移る順（番号の昇順で、0 は最後）に並べたものである。空にならず、最後の要素が最後の入力位置である。
	// 同じ番号の 2 か所目以降は、既定の文字列だけを入れ、ここには入れない。
	Stops []Stop
}

// Layout は、入れる場所の字下げである。零値は、タブ文字をそのまま残し、字下げを足さない。
type Layout struct {
	// Base は、確定した行の字下げの表示幅、Width は、字下げの 1 段の幅である。
	Base, Width int
	// Indent は、表示幅 w の字下げの文字列を作る。nil なら、2 行目以降にも字下げを足さず、行の先頭のタブ文字を残す。
	Indent func(w int) string
	// Tab は、行の先頭の字下げのほかのタブ文字（1 行目の先頭のものを含む）の代わりに入れる文字列である。空ならタブ文字のまま入れる。
	Tab string
}

// Expand は、本文を、字下げ l に合わせて展開する。
//
// 2 行目以降の行の先頭に、確定した行の字下げ（Layout.Base）を足す。行の先頭のタブ文字は、1 つを字下げの 1 段にする。
// 文字も入力位置も無い行には、字下げを足さない。
//
// req: FR-494
func (sn *Snippet) Expand(l Layout) Expansion {
	r := sn.render()
	x := Expansion{Text: string(r.text), Stops: r.stops}
	if !slices.ContainsFunc(x.Stops, func(s Stop) bool { return s.Number == 0 }) {
		// $0 が無ければ、本文の終わりを最後の入力位置にする（LSP 3.17 の「Tab stops」）。
		// 番号の最も大きい入力位置が既に本文の終わりにあり、既定の文字列が無ければ、同じ所へ移るだけなので足さない。
		last := -1
		for i, s := range x.Stops {
			if last < 0 || s.Number > x.Stops[last].Number {
				last = i
			}
		}
		if n := len(x.Text); last < 0 || x.Stops[last].Start != n {
			x.Stops = append(x.Stops, Stop{Start: n, End: n, Parent: -1})
		}
	}
	for i := range x.Stops {
		x.Stops[i].Order = i
	}
	x.layout(l)
	x.sort()
	return x
}

// sort は、入力位置を移る順に並べ直し、Parent を並べ直した後の添字にする。
func (x *Expansion) sort() {
	order := make([]int, len(x.Stops))
	for i := range order {
		order[i] = i
	}
	key := func(i int) int {
		if n := x.Stops[i].Number; n > 0 {
			return n
		}
		return int(^uint(0) >> 1)
	}
	slices.SortStableFunc(order, func(a, b int) int { return cmp.Compare(key(a), key(b)) })
	moved := make([]int, len(order))
	stops := make([]Stop, len(order))
	for to, from := range order {
		moved[from], stops[to] = to, x.Stops[from]
	}
	for i := range stops {
		if p := stops[i].Parent; p >= 0 {
			stops[i].Parent = moved[p]
		}
	}
	x.Stops = stops
}

// layout は、テキストの字下げとタブ文字を l に合わせて書き直し、入力位置をずらす。
func (x *Expansion) layout(l Layout) {
	src := x.Text
	if !strings.ContainsAny(src, "\n\t") {
		return
	}
	marks := map[int]bool{} // 入力位置の端のある位置
	for _, s := range x.Stops {
		marks[s.Start], marks[s.End] = true, true
	}
	moved := map[int]int{}
	var out strings.Builder
	tab := cmp.Or(l.Tab, "\t")
	put := func(from, to int) { // src[from:to] を写す
		for i := from; i < to; i++ {
			if marks[i] {
				moved[i] = out.Len()
			}
			if src[i] == '\t' {
				out.WriteString(tab)
			} else {
				out.WriteByte(src[i])
			}
		}
	}
	for start, first := 0, true; ; first = false {
		end := len(src)
		if i := strings.IndexByte(src[start:], '\n'); i >= 0 {
			end = start + i
		}
		body := start
		if !first && l.Indent != nil && (end > start || marks[start]) {
			// 行の先頭のタブ文字は、入力位置が間に無ければ、確定した行の字下げと合わせて 1 つの字下げにする。
			for body < end && src[body] == '\t' && !marks[body] {
				body++
			}
			out.WriteString(l.Indent(l.Base + (body-start)*l.Width))
		}
		put(body, end)
		if end == len(src) {
			if marks[end] {
				moved[end] = out.Len()
			}
			break
		}
		put(end, end+1)
		start = end + 1
	}
	x.Text = out.String()
	for i := range x.Stops {
		s := &x.Stops[i]
		s.Start, s.End = moved[s.Start], moved[s.End]
	}
}

// rendering は、本文を字下げを当てずに展開している途中である。
type rendering struct {
	sn    *Snippet
	text  []byte
	stops []Stop
	seen  map[int]bool
	// open は、既定の文字列を展開している途中の番号である（自分を含む既定の文字列で、終わらない展開にしない）。
	open map[int]bool
	// visited は、たどった部分の数である。over は、テキストが maxText を超えたか、visited が maxNodes を超えたことである。
	visited int
	over    bool
}

// render は、本文を展開する。入力位置は、本文に現れる順に並ぶ。
func (sn *Snippet) render() *rendering {
	r := &rendering{sn: sn, seen: map[int]bool{}, open: map[int]bool{}}
	r.nodes(sn.nodes, -1, true)
	return r
}

// nodes は、並び ns を展開する。parent は、この並びを既定の文字列に持つ入力位置の添字である。
// record が偽なら、文字列だけを入れ、入力位置を記録しない（同じ番号の 2 か所目以降の既定の文字列の中）。
func (r *rendering) nodes(ns []node, parent int, record bool) {
	for _, n := range ns {
		if r.visited++; r.visited > maxNodes {
			r.over = true
		}
		if r.over {
			return
		}
		if !n.stop {
			if len(r.text)+len(n.text) > maxText {
				r.over = true
				return
			}
			r.text = append(r.text, n.text...)
			continue
		}
		at := -1
		if record && !r.seen[n.num] {
			r.seen[n.num] = true
			at = len(r.stops)
			r.stops = append(r.stops, Stop{Number: n.num, Start: len(r.text), Parent: parent})
		}
		if !r.open[n.num] {
			r.open[n.num] = true
			r.nodes(r.sn.defaults[n.num], at, at >= 0)
			delete(r.open, n.num)
		}
		if at >= 0 {
			r.stops[at].End = len(r.text)
		}
	}
}
