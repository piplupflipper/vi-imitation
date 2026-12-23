package editor

import (
	"fmt"
	"path"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/piplupflipper/vi-imitation/internal/buffer"
	"github.com/piplupflipper/vi-imitation/internal/editcmd"
	"github.com/piplupflipper/vi-imitation/internal/ui"
)

// ヘルプの窓（:help）と、窓の中の移動（#757。FR-89、FR-460。基本設計 7.2）。
//
// ヘルプは、テキストのバッファの部品（編集を禁止したファイルでないバッファ。FR-88）を、画面の中央のポップアップに出したものである（#236）。
// 窓に出すのは 1 画面（helpPage）で、リンクを開くと、窓を開き直さずにバッファの中身を差し替える（showHelp）。端末多重化ソフトの
// ポップアップの中の部品の client（component.go）も同じバッファを描くので、同じ窓のまま中身が替わる。
// 見ていたところの並び（helpState の back と fwd）は窓が持ち、ジャンプリストには足さない。窓を閉じると捨てる。
//
// :tabopen でタブへ広げると、出していた 1 画面を中身に持つふつうのバッファになる。窓の中のキー（helpKey）は効かない。

// helpHints は、ヘルプの窓の下に出す、使えるキーである。並べる順で、drop の小さいものほど先に、幅が足りないときに省く。
var helpHints = []struct {
	text string
	drop int
}{{"<CR> 開く", 2}, {"<Tab> 次のリンク", 1}, {"<C-o> 戻る", 3}, {"q 閉じる", 4}}

// helpFooter は、ヘルプの窓の下に出す案内を、幅 width に収まるだけ並べて返す。閉じるキーは最後まで残す。
// 枠線と文字がくっつかないように、両端に空白を置く。
func helpFooter(width int) string {
	for least := 1; ; least++ {
		var hints []string
		for _, h := range helpHints {
			if h.drop >= least {
				hints = append(hints, h.text)
			}
		}
		if s := " " + strings.Join(hints, "  ") + " "; len(hints) <= 1 || ui.StringWidth(s, 8) <= width {
			return s
		}
	}
}

// helpState は、ヘルプの窓が出しているものである（floatState.help）。
type helpState struct {
	page *helpPage
	// lines は、バッファに入れた行である。width は、その行を作った幅である。
	lines []helpLine
	width int
	// back と fwd は、前に見ていたところと、<C-o> で戻る前に見ていたところである。どちらも、近いものほど後ろに置く。
	back, fwd []helpVisit
}

// helpVisit は、見ていたところ 1 つである。
type helpVisit struct {
	ref helpRef
	// cursor と top は、離れたときのカーソルと、窓の最初の行である。width の幅で作った行の位置で、幅が変わっていれば、
	// 代わりに place で戻る。
	cursor buffer.Position
	top    int
	width  int
	place  helpPlace
}

// helpPlace は、画面の中のカーソルの位置を、行の幅に依らずに表したものである。
type helpPlace struct {
	// stop は、カーソルの下にある、開けるもの（helpStops）の番号である。無ければ -1 である。
	stop int
	// source は、カーソルの行の、元の文書の行（helpLine.source）である。語の説明では 0 である。
	source int
}

// helpPlaceOf は、画面の行 lines の中のカーソル c の位置を返す。
func helpPlaceOf(lines []helpLine, c buffer.Position) helpPlace {
	p := helpPlace{stop: -1}
	if c.Line >= len(lines) {
		return p
	}
	p.source = lines[c.Line].source
	if _, ok := lines[c.Line].linkAt(c.Byte); ok {
		// カーソルの下のリンク（折り返した続きなら、その初めの行のリンク）は、始まりがカーソルより後でない最後のものである。
		stops := helpStops(lines)
		p.stop = len(stops) - 1
		if i := slices.IndexFunc(stops, c.Less); i >= 0 {
			p.stop = i - 1
		}
	}
	return p
}

// in は、位置 p に当たる、別の幅で作った同じ画面の行 lines の中の位置を返す。折り返しの位置が替わっても、開けるものの数と順は替わらない。
func (p helpPlace) in(lines []helpLine) buffer.Position {
	if stops := helpStops(lines); p.stop >= 0 && p.stop < len(stops) {
		return stops[p.stop]
	}
	return buffer.Position{Line: helpLineOf(lines, p.source)}
}

// openHelp は、:help の引数 word の説明を出す。word が空なら、目次（contentsPage）を出す。
// 見つからなければ E149 を返す（Vim と同じ番号）。語の一覧を開く語（wantsHelpList）では、一覧を開けなかったときだけ呼ばれる。
//
// req: FR-89
func (e *Editor) openHelp(word string) error {
	word = strings.TrimSpace(word)
	p, ok := e.helpPage(word)
	switch {
	case ok:
		e.showHelp(p)
		return nil
	case e.unboundKey(word):
		return fmt.Errorf("E149: %s のヘルプがありません（割り当てのあるキーの一覧に無いキーです）", word)
	}
	return fmt.Errorf("E149: %s のヘルプがありません", word)
}

// unboundKey は、説明の無い語 word が、割り当ての無いキー（L、<leader>zz）だと言えるかを返す。
// 式 のような ASCII でない 1 文字は、キーの列として書いたとは読めないので除く。<Esc> のように、操作の表に無くても決まった場面で
// 働くキーもあるので、docs/usage.md に書いてある <…> のキーも除く。
func (e *Editor) unboundKey(word string) bool {
	if !e.keyWord(word) {
		return false
	}
	if utf8.RuneCountInString(word) == 1 {
		return word[0] < utf8.RuneSelf
	}
	d := e.helpSource().usage
	return e.helpKeyLine(d, word, 0, len(d.lines)) < 0
}

// helpKeyLine は、文書 d の行 from から to の手前までの、キー word を ` で囲んで書いた最初の行を返す。無ければ -1 である。
func (e *Editor) helpKeyLine(d *helpDoc, word string, from, to int) int {
	label := e.normalizeHelpKey(word)
	i := slices.IndexFunc(d.parsed[from:to], func(l helpMDLine) bool {
		return slices.ContainsFunc(l.spans, func(s string) bool { return strings.HasPrefix(s, "<") && e.normalizeHelpKey(s) == label })
	})
	if i < 0 {
		return -1
	}
	return from + i
}

// keyWord は、語 word が、キーとしてしか読めない語（1 文字の L か、<F5>、<leader>zz のように <…> で始まるもの）かを返す。
// 登録の無いこれらの語を文書から探すと、無関係な記号の説明（アイコンの設定の例の "L"）に当たる。2 文字以上の語（lsp、gt）は、
// キーの列とも読めるが、拡張機能や節の名前のことがあるので、文書から探す。
func (e *Editor) keyWord(word string) bool {
	switch {
	case utf8.RuneCountInString(word) == 1:
		return true
	case strings.ContainsAny(word, " 　"):
		return false // 節の名前（<Leader> と leader）
	}
	// 読めない <…>（<パス>）は、< の文字から始まる列として読まれる。
	label := e.normalizeHelpKey(word)
	return strings.HasPrefix(word, "<") && strings.HasPrefix(label, "<") && !strings.HasPrefix(label, "<lt>")
}

// helpPage は、語 word の 1 画面を作る。窓には触らない。word が空か「目次」なら目次である。次の順に探し、無ければ false を返す。
//
//  1. ヘルプの語（helpEntries）: 語の説明
//  2. 文書の節の印の語（helpWordsMark。dap、>>）と、節の名前: その節。印の語がキー（操作の表に無いが、決まった場面で働く <C-g>）なら、
//     節の中の、そのキーを書いた行。キーとしてしか読めない語（keyWord）は、印の語に無ければ、節の名前と 3 を探さない
//  3. 文書の中の語（helpDoc.find）: 語のある節の、その行。語で始まるヘルプの語（:help reg）が見つかれば、その語の説明
//
// req: FR-459
func (e *Editor) helpPage(word string) (*helpPage, bool) {
	s := e.helpSource()
	if word == "" || word == helpContentsWord {
		return e.contentsPage(), true
	}
	if es := e.helpEntries(word); len(es) > 0 {
		return &helpPage{ref: helpRef{word: word}, title: es[0].name, entries: es}, true
	}
	key := e.keyWord(word)
	mark := word
	if key {
		mark = e.normalizeHelpKey(word)
	}
	if is := s.marks[mark]; len(is) > 0 {
		line := s.usage.headings[is[0]].Line
		if from, to := s.usage.section(is[0]); key {
			line = max(line, e.helpKeyLine(s.usage, word, from, to))
		}
		return e.pageOf(helpRef{doc: usagePath, line: line})
	}
	if key {
		return nil, false
	}
	if i, ok := s.usage.headingNamed(word); ok {
		return e.pageOf(helpRef{doc: usagePath, line: s.usage.headings[i].Line})
	}
	line, name, ok := s.usage.find(word)
	if !ok {
		return nil, false
	}
	if es := e.helpEntries(name); name != "" && len(es) > 0 {
		return &helpPage{ref: helpRef{word: name}, title: es[0].name, entries: es}, true
	}
	return e.pageOf(helpRef{doc: usagePath, line: line})
}

// pageOf は、行き先 ref の 1 画面を作る。
func (e *Editor) pageOf(ref helpRef) (*helpPage, bool) {
	switch {
	case ref.contents:
		return e.contentsPage(), true
	case ref.listed:
		return e.listedHelpPage(ref.word)
	case ref.word != "":
		return e.helpPage(ref.word)
	}
	d, ok := e.helpSource().doc(ref.doc)
	if !ok {
		return nil, false
	}
	i := d.heading(ref.line)
	if ref.whole || i < 0 {
		title := d.path
		if len(d.headings) > 0 {
			title = d.title(0)
		}
		return &helpPage{ref: ref, title: title, doc: d, to: len(d.lines)}, true
	}
	from, to := d.section(i)
	return &helpPage{ref: ref, title: d.title(i), doc: d, from: from, to: to}, true
}

// helpFloat は、読み込んでいる client がフォーカスを入れて出しているヘルプの窓を返す。無ければ nil である。
func (e *Editor) helpFloat() *floatState {
	if f := e.float; f != nil && f.help != nil && f.focused && e.cur == f.bs {
		return f
	}
	return nil
}

// showHelp は、画面 p を出す。ヘルプの窓を出していれば、その窓の中身を差し替え、見ていたところを戻れるように残す。
//
// req: FR-88, FR-460
func (e *Editor) showHelp(p *helpPage) {
	f := e.helpFloat()
	if f == nil {
		f = &floatState{floatContent: &floatContent{kind: floatText}, scratch: true, center: true, focused: true, closeOnQ: true, help: &helpState{}}
		f.bs = e.newPopupBuffer(helpTitle, "", "", true)
		e.openFloat(f)
	} else {
		f.help.back = append(f.help.back, e.helpVisit(f))
		f.help.fwd = nil
	}
	e.setHelpPage(f, p)
}

// helpVisit は、窓 f で今見ているところを返す。
func (e *Editor) helpVisit(f *floatState) helpVisit {
	c := f.bs.state.Cursor()
	return helpVisit{
		ref: f.help.page.ref, cursor: c, top: e.helpViewport(f).Top(), width: f.help.width, place: helpPlaceOf(f.help.lines, c),
	}
}

// helpViewport は、窓 f の縦のスクロールの口である。
func (e *Editor) helpViewport(f *floatState) floatViewport {
	return floatViewport{f: f, r: e.renderer, ct: f.floatContent}
}

// helpWidth は、窓 f の本文の列数である。部品の client が描く窓では、その画面の幅で決める。
func (e *Editor) helpWidth(f *floatState) int {
	if c := f.remote; c != nil && c.r.Width > 0 {
		return max(min(c.r.Width-2, helpMaxWidth), 1)
	}
	return ui.PopupTextWidth(e.renderer.Width)
}

// setHelpPage は、窓 f の中身を画面 p にし、カーソルを、節の中の行を指す画面ではその行へ、ほかでは先頭へ置く。
func (e *Editor) setHelpPage(f *floatState, p *helpPage) {
	f.help.page = p
	f.title = "ヘルプ: " + p.title
	e.layoutHelp(f)
	line := 0
	if p.doc != nil {
		line = helpLineOf(f.help.lines, p.ref.line)
	}
	e.helpViewport(f).SetView(0, 0, -1)
	f.bs.state.SetCursor(buffer.Position{Line: line})
}

// layoutHelp は、窓 f の画面を今の幅の行にし、バッファに入れる。
func (e *Editor) layoutHelp(f *floatState) {
	h := f.help
	h.width = e.helpWidth(f)
	h.lines = h.page.layout(h.width)
	text, decs := helpBuffer(h.lines)
	e.reload(f.bs, buffer.New(text))
	e.setPopupDecorations(f.bs, decs)
}

// helpLineOf は、元の文書の行 source の内容が始まる、画面の行を返す。表示から外した行なら、その後の最初の行である。
func helpLineOf(lines []helpLine, source int) int {
	if i := slices.IndexFunc(lines, func(l helpLine) bool { return l.source >= source }); i >= 0 {
		return i
	}
	return max(len(lines)-1, 0)
}

// syncHelp は、読み込んでいる client のヘルプの窓の幅が変わっていれば（端末の大きさが変わった、端末多重化ソフトのポップアップが
// 開いた）、中身を新しい幅で作り直す。カーソルは、同じリンクか、同じ内容の行に置き直す。描く前に呼ぶ。
func (e *Editor) syncHelp() {
	f := e.float
	if f == nil || f.help == nil || f.help.width == e.helpWidth(f) {
		return
	}
	place := helpPlaceOf(f.help.lines, f.bs.state.Cursor())
	e.layoutHelp(f)
	f.bs.state.SetCursor(place.in(f.help.lines))
}

// helpStops は、画面の行の中の、開けるものの始まりの位置を、上から順に返す。折り返したリンクの続きは含めない。
func helpStops(lines []helpLine) []buffer.Position {
	var out []buffer.Position
	for i, l := range lines {
		for _, k := range l.links {
			if !k.cont {
				out = append(out, buffer.Position{Line: i, Byte: k.start})
			}
		}
	}
	return out
}

// ヘルプの窓の中のキー。
var (
	helpOpenKeys    = editcmd.MustParseKeys("<CR><C-]>")
	helpBackKey     = editcmd.MustParseKeys("<C-o>")[0]
	helpForwardKey  = editcmd.MustParseKeys("<C-i>")[0]
	helpNextLinkKey = editcmd.MustParseKeys("<Tab>")[0]
	helpPrevLinkKey = editcmd.MustParseKeys("<S-Tab>")[0]
)

// helpMoveKey は、k が、ヘルプの中の移動のキー（<Tab>、<S-Tab>、<C-o>、<C-i>）かを返す。
func helpMoveKey(k editcmd.Key) bool {
	return k == helpBackKey || k == helpForwardKey || k == helpNextLinkKey || k == helpPrevLinkKey
}

// helpTyped は、利用者が打ったキー k を、設定の keymap で展開せずにヘルプの窓へ渡すかを返す（handleKey）。
// ヘルプの中の移動のキーは、設定が別の操作を割り当てていても、ヘルプの中では移動にするためである。
// 設定の左辺の途中（g<Tab> の g の後）と、State がキーの列の途中のときは渡さない。
//
// req: FR-460
func (e *Editor) helpTyped(k editcmd.Key) bool {
	return helpMoveKey(k) && e.helpFloat() != nil && !e.remap.pendingKeys() && (e.helpCounting() || e.mapMode() == mapNormal)
}

// helpCounting は、ヘルプの窓が、移動のキーの前の回数を預かっているか（helpKey）を返す。
func (e *Editor) helpCounting() bool {
	f := e.helpFloat()
	return f != nil && len(f.count) > 0
}

// helpKey は、ヘルプの窓 f のノーマルモードのキー k を、次のとおりに扱い、扱ったら true を返す（floatKey）。
//
//   - <CR>、<C-]>: カーソルの下のリンクか語を開く（followHelp）
//   - <C-o>、<C-i>: 前に見ていたところ、次に見ていたところへ移る。<C-i> は、<Tab> と区別して送る端末でだけ届く
//   - <Tab>、<S-Tab>: 次、前のリンクか語へ移る。端では反対の端へ回る
//   - 回数の数字: 預かる。続くキーが移動のキー（<C-o>、<C-i>、<Tab>、<S-Tab>）なら、その数だけ移る。ほかのキーなら、
//     預かった数字を 2 つ目の戻り値で返し、State が今までどおり回数として読む
//
// 移動のキーと回数は、利用者が打ったものだけを扱う。設定の keymap が別のキー（gt）を <Tab> に展開したときは、State に渡し、
// ヘルプの外と同じ動き（次のタブへ移る）にする。
//
// req: FR-460
func (e *Editor) helpKey(f *floatState, k editcmd.Key) (bool, []editcmd.Key) {
	typed := !f.bs.state.KeyMapped()
	if typed && isCountKey(k, len(f.count) > 0) {
		f.count = append(f.count, k)
		return true, nil
	}
	held, n := f.count, popupKeyCount(f.count)
	f.count = nil
	switch {
	case typed && k == helpBackKey:
		e.travelHelp(f, -n)
	case typed && k == helpForwardKey:
		e.travelHelp(f, n)
	case typed && k == helpNextLinkKey:
		e.moveHelpLink(f, n)
	case typed && k == helpPrevLinkKey:
		e.moveHelpLink(f, -n)
	case len(held) == 0 && slices.Contains(helpOpenKeys, k):
		e.followHelp(f)
	default:
		return false, held
	}
	return true, nil
}

// moveHelpLink は、窓 f のカーソルを、n 個先（負なら前）のリンクか語へ移す。端では反対の端へ回る。
func (e *Editor) moveHelpLink(f *floatState, n int) {
	stops := helpStops(f.help.lines)
	if len(stops) == 0 {
		e.message = infoMessage("この画面にリンクはありません")
		return
	}
	c := f.bs.state.Cursor()
	// at は、カーソルより後の最初のリンクである。1 つ先は at、1 つ前は、カーソルより前の最後のリンクである。
	at := slices.IndexFunc(stops, c.Less)
	if at < 0 {
		at = len(stops)
	}
	if n > 0 {
		at += n - 1
	} else {
		if at > 0 && stops[at-1] == c {
			at--
		}
		at += n
	}
	f.bs.state.SetCursor(stops[(at%len(stops)+len(stops))%len(stops)])
}

// travelHelp は、窓 f で、次に見ていたところへ n 回進む（負なら、前に見ていたところへ戻る）。足りなければ、端まで移って知らせる。
func (e *Editor) travelHelp(f *floatState, n int) {
	from, to, none := &f.help.fwd, &f.help.back, "次に見ていたところはありません"
	if n < 0 {
		from, to, none, n = &f.help.back, &f.help.fwd, "前に見ていたところはありません", -n
	}
	for range min(n, len(*from)+1) {
		e.revisitHelp(f, from, to, none)
	}
}

// revisitHelp は、並び from の最も近いところへ移り、今見ているところを並び to に足す。無ければ none をメッセージの行に出す。
func (e *Editor) revisitHelp(f *floatState, from, to *[]helpVisit, none string) {
	if len(*from) == 0 {
		e.message = infoMessage(none)
		return
	}
	v := (*from)[len(*from)-1]
	*from = (*from)[:len(*from)-1]
	*to = append(*to, e.helpVisit(f))
	p, ok := e.pageOf(v.ref)
	if !ok {
		return // 開けたところなので、起きない
	}
	e.setHelpPage(f, p)
	if v.width == f.help.width {
		e.helpViewport(f).SetView(v.top, 0, -1)
		f.bs.state.SetCursor(v.cursor)
		return
	}
	f.bs.state.SetCursor(v.place.in(f.help.lines))
}

// followHelp は、窓 f のカーソルの下のリンクを開く。リンクの無いところでは、カーソルの下の ` で囲んだ語が、
// ヘルプの語と一致すれば、その説明を開く。どちらでもなければ知らせる。
//
// req: FR-460
func (e *Editor) followHelp(f *floatState) {
	c := f.bs.state.Cursor()
	if c.Line >= len(f.help.lines) {
		return
	}
	l := f.help.lines[c.Line]
	k, ok := l.linkAt(c.Byte)
	if !ok {
		if w := l.codeAt(c.Byte); w != "" {
			if es := e.helpEntries(w); len(es) > 0 {
				e.showHelp(&helpPage{ref: helpRef{word: w}, title: es[0].name, entries: es})
				return
			}
		}
		e.message = infoMessage("カーソルの下に、開けるリンクがありません（<Tab> で次のリンクへ移る）")
		return
	}
	ref := k.ref
	if k.md != nil {
		base := usagePath
		if d := f.help.page.doc; d != nil {
			base = d.path
		}
		var notice string
		if ref, notice = e.resolveHelpLink(base, *k.md); notice != "" {
			e.message = infoMessage(notice)
			return
		}
	}
	if p, ok := e.pageOf(ref); ok {
		e.showHelp(p)
	}
}

// resolveHelpLink は、文書 base の中のリンク l の行き先を返す。ヘルプで開けないものは、場所を知らせる文を notice に返す。
func (e *Editor) resolveHelpLink(base string, l ui.MarkdownLink) (ref helpRef, notice string) {
	p := base
	switch l.Kind {
	case ui.MarkdownLinkURL:
		return helpRef{}, l.Target + " は、ヘルプの中では開けません"
	case ui.MarkdownLinkDocument:
		p = linkedPath(base, l.Path)
	case ui.MarkdownLinkHeading:
	}
	d, ok := e.helpSource().doc(p)
	if !ok {
		return helpRef{}, "本体に埋め込んでいない文書です。リポジトリの " + path.Join("docs", p) + " にあります"
	}
	if l.Fragment == "" {
		return helpRef{doc: p, whole: true}, ""
	}
	line, ok := d.anchor(l.Fragment)
	if !ok {
		return helpRef{}, fmt.Sprintf("%s に、見出し #%s がありません", p, l.Fragment)
	}
	return helpRef{doc: p, line: line}, ""
}
