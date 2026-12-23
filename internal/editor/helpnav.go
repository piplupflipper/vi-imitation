package editor

import (
	"fmt"
	"path"
	"slices"
	"strings"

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

// helpFooter は、ヘルプの窓の下に出す、使えるキーである。枠線と文字がくっつかないように、両端に空白を置く。
const helpFooter = " <CR> 開く  <Tab> 次のリンク  <C-o> 戻る  q 閉じる "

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
	// cursor と top は、離れたときのカーソルと、窓の最初の行である。width の幅で作った行の位置で、幅が変わっていれば使わず、
	// 節では、カーソルの行の元の文書の行 source に当たる行へ戻る。
	cursor buffer.Position
	top    int
	width  int
	source int
}

// openHelp は、:help の引数 word の説明を出す。word が空なら、文書（docs/usage.md）の先頭を出す。
// 見つからなければ E149 を返す（Vim と同じ番号）。
//
// req: FR-89
func (e *Editor) openHelp(word string) error {
	word = strings.TrimSpace(word)
	p, ok := e.helpPage(word)
	if !ok {
		return fmt.Errorf("E149: %s のヘルプがありません", word)
	}
	e.showHelp(p)
	return nil
}

// helpPage は、語 word の 1 画面を作る。窓には触らない。次の順に探し、無ければ false を返す。
//
//  1. ヘルプの語（helpEntries）: 語の説明
//  2. 文書の節の印の語（helpWordsMark。dap、>>）と、節の名前: その節
//  3. 文書の中の語（helpDoc.find）: 語のある節の、その行。語で始まるヘルプの語（:help reg）が見つかれば、その語の説明
//
// req: FR-459
func (e *Editor) helpPage(word string) (*helpPage, bool) {
	s := e.helpSource()
	if word == "" {
		return e.pageOf(helpRef{doc: usagePath, whole: true})
	}
	if es := e.helpEntries(word); len(es) > 0 {
		return &helpPage{ref: helpRef{word: word}, title: es[0].name, entries: es}, true
	}
	if is := s.marks[word]; len(is) > 0 {
		return e.pageOf(helpRef{doc: usagePath, line: s.usage.headings[is[0]].Line})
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
	if ref.word != "" {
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
	v := helpVisit{ref: f.help.page.ref, cursor: f.bs.state.Cursor(), top: e.helpViewport(f).Top(), width: f.help.width}
	if v.cursor.Line < len(f.help.lines) {
		v.source = f.help.lines[v.cursor.Line].source
	}
	return v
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
	old, c := f.help.lines, f.bs.state.Cursor()
	e.layoutHelp(f)
	to := buffer.Position{}
	if at := slices.Index(helpStops(old), c); at >= 0 {
		// 折り返しの位置が替わっても、開けるものの数と順は替わらない。
		if stops := helpStops(f.help.lines); at < len(stops) {
			to = stops[at]
		}
	} else if f.help.page.doc != nil && c.Line < len(old) {
		to.Line = helpLineOf(f.help.lines, old[c.Line].source)
	}
	f.bs.state.SetCursor(to)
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

// helpKey は、ヘルプの窓 f のノーマルモードのキー k を、次のとおりに扱い、扱ったら true を返す（floatKey）。
//
//   - <CR>、<C-]>: カーソルの下のリンクか語を開く（followHelp）
//   - <C-o>、<C-i>: 前に見ていたところ、次に見ていたところへ移る。<C-i> は、<Tab> と区別して送る端末でだけ届く
//   - <Tab>、<S-Tab>: 次、前のリンクか語へ移る。端では反対の端へ回る
//
// req: FR-460
func (e *Editor) helpKey(f *floatState, k editcmd.Key) bool {
	h := f.help
	switch {
	case slices.Contains(helpOpenKeys, k):
		e.followHelp(f)
	case k == helpBackKey:
		e.revisitHelp(f, &h.back, &h.fwd, "前に見ていたところはありません")
	case k == helpForwardKey:
		e.revisitHelp(f, &h.fwd, &h.back, "次に見ていたところはありません")
	case k == helpNextLinkKey, k == helpPrevLinkKey:
		stops := helpStops(h.lines)
		if len(stops) == 0 {
			e.message = infoMessage("この画面にリンクはありません")
			return true
		}
		c := f.bs.state.Cursor()
		// at は、カーソルより後の最初のリンクである。
		at := slices.IndexFunc(stops, c.Less)
		if at < 0 {
			at = len(stops)
		}
		if k == helpPrevLinkKey {
			at--
			if at >= 0 && stops[at] == c {
				at--
			}
		}
		f.bs.state.SetCursor(stops[(at+len(stops))%len(stops)])
	default:
		return false
	}
	return true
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
	switch {
	case v.width == f.help.width:
		e.helpViewport(f).SetView(v.top, 0, -1)
		f.bs.state.SetCursor(v.cursor)
	case p.doc != nil:
		f.bs.state.SetCursor(buffer.Position{Line: helpLineOf(f.help.lines, v.source)})
	}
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
