package command

import (
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/piplupflipper/vi-imitation/internal/buffer"
	"github.com/piplupflipper/vi-imitation/internal/command/target"
	"github.com/piplupflipper/vi-imitation/internal/editcmd"
)

// 囲みの操作（sa、sd、sr、sdb、srb と、テキストオブジェクトの is、as、ib、ab）は、vim-sandwich の既定の動作を写す
// （FR-73〜FR-75、FR-484〜FR-491、基本設計 4.8）。
// 振る舞いは、Neovim 0.12.5 に vim-sandwich（74cf93d58ccc567d8e2310a69860f1b93af19403）だけを読み込んで確かめた。
//
//   - (、[、{、< は、開きと閉じのどちらの文字で指定しても同じ組を指す。どちらで足しても空白は足さない（saiw( も saiw) も (foo)）
//   - f は関数の呼び出し、i は入力欄で受け取る 2 つの文字列、I は直前に i で入力した文字列である（surroundinput.go）
//   - t と T は HTML のタグである（surroundtag.go と、internal/command/target の tag.go）
//   - それ以外の文字は、同じ文字で前と後ろを囲む
//   - <CR> は囲みの文字に使えない（vim-sandwich は空の行の囲みとして扱うが、ここでは持たない）
//
// 囲みの種類を足すときに触る場所は、次の 6 つである。
//
//   - surroundTextOf: 足す文字列
//   - target.surroundFinderOf: カーソルを含む囲みの探し方。sdb、srb、ib、ab の対象にもするなら target.autoSurrounds にも足す
//   - edgePair: ビジュアルモードの sd と sr の対象。カーソルから探さずに、選択の両端の文字列を見る
//   - surroundPrompts: 入力欄で聞く問いの文（文字列を聞く種類だけ）
//   - finishSurround: 入力欄の文字列を、足す文字列にする前に読み替える処理（読み替える種類だけ）
//   - editcmd.SurroundAsks: 入力の解釈が、入力欄を先に出すために途中の値を返す文字（文字列を聞く種類だけ）
//
// 操作による対象の違い（sdt はタグの全体、srtt はタグの名前だけ）は、target.TagPart で渡す。sr では tagPart が決める。

// Surrounded は、囲みの操作が足した囲みと消した囲みの位置である（Result.Surrounded）。
// 呼び出し側（internal/editor）が、短い時間だけ色で示すのに使う（FR-489）。
type Surrounded struct {
	// Added は、足した（替えた後の）囲みの文字列の範囲である。
	Added []buffer.Range
	// Deleted は、消した囲みの文字列と、消した後のテキストでの位置である。行ごと消したものは入れない。
	Deleted []DeletedText
	// Version は、囲みを変えた後のバッファのバージョン番号で、Added と Deleted の位置はこのテキストを指す。
	Version uint64
	// Replayed は、マクロの再生の中の操作であるかである。
	Replayed bool
}

// DeletedText は、消した文字列と、消した後のテキストでの位置である。文字列は、行をまたぐ開始タグでは改行を含む。
type DeletedText struct {
	At   buffer.Position
	Text string
}

// surroundText は、足す囲み 1 つの、前と後ろの文字列である。
type surroundText struct {
	open, closing string
	// inline は、行単位の範囲でも、独立した行にせずに行の中に足すか（引用符）である。
	inline bool
}

// surroundTextOf は、囲みの指定 sp が足す文字列を返す（種類を足すときに触る場所の全部は、このファイルの先頭）。
//
// replace は、別の囲みを替えた後の囲みかである。タグの t は、替えた後では < と > を付けない（srtt は、< と > の間の名前だけを替える。
// タグでない囲みを替える sr(tp<CR> も、vim-sandwich と同じく p…p になる）。
//
// req: FR-490, FR-491
func surroundTextOf(sp editcmd.Surround, replace bool) surroundText {
	if sp.Entered {
		switch {
		case sp.Char == 'f':
			return surroundText{open: sp.Former + "(", closing: ")"}
		case sp.Char == 'T', sp.Char == 't' && !replace:
			return surroundText{open: "<" + sp.Former + ">", closing: "</" + sp.Latter + ">"}
		}
		return surroundText{open: sp.Former, closing: sp.Latter}
	}
	switch sp.Char {
	case '(', ')':
		return surroundText{open: "(", closing: ")"}
	case '[', ']':
		return surroundText{open: "[", closing: "]"}
	case '{', '}':
		return surroundText{open: "{", closing: "}"}
	case '<', '>':
		return surroundText{open: "<", closing: ">"}
	case '"', '\'', '`':
		return surroundText{open: string(sp.Char), closing: string(sp.Char), inline: true}
	}
	return surroundText{open: string(sp.Char), closing: string(sp.Char)}
}

// checkSurroundChar は、囲みの文字として使えるかを確かめる。
func checkSurroundChar(c rune) error {
	if c == 0 || c == '\n' {
		return failf("invalid surround character %q", c)
	}
	return nil
}

// opSurroundAdd は、sa{モーションかテキストオブジェクト}{文字} と、ビジュアルモードの sa{文字} である（FR-73、FR-484）。
// 範囲の前と後ろに囲みを足す。囲みの指定が複数あれば（2saiw([）、先のものを内側にして重ねる（FR-487）。
//
// 文字単位の範囲では、範囲の直前に開き、直後に閉じを足し、カーソルを囲んだテキストの最初の文字へ置く（saiw( の後のカーソルは単語の頭）。
// 行単位の範囲（saj(、saip( など）では、vim-sandwich と同じく、開きと閉じをそれぞれ独立した行として、範囲の前と後ろに足す。
// 開きの行には範囲の最初の行の字下げを、閉じの行には最後の行の字下げを付け、カーソルを最初の行の最初の空白でない文字へ置く。
// ただし引用符（"、'、`）は行にせず、最初の行の字下げの後と最後の行の末尾の空白の前に足す（saj" は "ab\ncd"）。
// 行として足した囲みの外側に引用符を足すときは、その行の先頭と末尾に足す。
//
// req: FR-73, FR-484, FR-487
func opSurroundAdd(s *State, cmd editcmd.Command, rg region, o opOptions) error {
	texts := make([]surroundText, len(cmd.Surrounds))
	for i, sp := range cmd.Surrounds {
		if err := checkSurroundChar(sp.Char); err != nil {
			return err
		}
		texts[i] = surroundTextOf(sp, false)
	}
	if len(texts) == 0 {
		return failf("no surround character")
	}
	if rg.linewise {
		return s.addSurroundLines(rg, texts)
	}
	r := rg.r
	if o.visual {
		r = s.withoutLastBreak(r, rg.endLine)
	}
	if r.End.Less(r.Start) {
		// 空の最後の行の iw は、終わりが前の行になることがある。閉じを開きより前に足さないように、空の範囲にする。
		r.End = r.Start
	}
	var open, closing string
	for _, t := range texts {
		open, closing = t.open+open, closing+t.closing
	}
	if open == "" && closing == "" {
		return failf("empty surround")
	}
	edits := []buffer.Edit{{Range: emptyRange(r.End), Text: closing}, {Range: emptyRange(r.Start), Text: open}}
	if err := s.apply(edits...); err != nil {
		return err
	}
	at := pos(r.Start.Line, r.Start.Byte+len(open))
	end := ShiftPosition(r.End, edits[1])
	s.noteSurrounds([]buffer.Range{{Start: r.Start, End: at}, {Start: end, End: pos(end.Line, end.Byte+len(closing))}}, nil)
	s.setCursorNormal(s.surroundCursor(at))
	return nil
}

// addSurroundLines は、行単位の範囲 rg に、囲み texts を先のものから順に足す（opSurroundAdd）。
//
// 行の中に足す文字列（引用符）と、独立した行に分けて組み立て、1 回で適用する。
func (s *State) addSurroundLines(rg region, texts []surroundText) error {
	l1, l2 := rg.r.Start.Line, rg.r.End.Line
	first, last := len(leadingBlank(s.line(l1))), len(strings.TrimRight(s.line(l2), " \t"))
	if l1 == l2 && last < first {
		first, last = 0, len(s.line(l2)) // 空白だけの 1 行は、行の全体を囲む
	}
	// inOpen と inClose は、範囲の行の中に足す文字列、above と below は、範囲の前と後ろに足す行である。
	var inOpen, inClose string
	var above, below []string
	for _, t := range texts {
		switch {
		case !t.inline:
			ind1, ind2 := leadingBlank(s.line(l1)), leadingBlank(s.line(l2))
			if len(above) > 0 {
				ind1, ind2 = leadingBlank(above[0]), leadingBlank(below[len(below)-1])
			}
			above, below = append([]string{ind1 + t.open}, above...), append(below, ind2+t.closing)
		case len(above) > 0:
			above[0], below[len(below)-1] = t.open+above[0], below[len(below)-1]+t.closing
		default:
			inOpen, inClose = t.open+inOpen, inClose+t.closing
		}
	}
	edits := []buffer.Edit{
		{Range: emptyRange(pos(l2, last)), Text: inClose},
		{Range: emptyRange(pos(l1, first)), Text: inOpen},
	}
	if n := len(above); n > 0 {
		edits = []buffer.Edit{
			{Range: emptyRange(s.lineEnd(l2)), Text: "\n" + strings.Join(below, "\n")},
			edits[0], edits[1],
			{Range: emptyRange(pos(l1, 0)), Text: strings.Join(above, "\n") + "\n"},
		}
	}
	// アンドゥの後のカーソルは、vim-sandwich と同じく最初の行の最初の空白でない文字へ戻す。
	s.markUndoCursor(s.surroundCursor(pos(l1, 0)))
	if err := s.apply(edits...); err != nil {
		return err
	}
	var added []buffer.Range
	lines := func(from int, text []string) {
		for i, t := range text {
			added = append(added, buffer.Range{Start: pos(from+i, len(leadingBlank(t))), End: pos(from+i, len(t))})
		}
	}
	lines(l1, above)
	l1, l2 = l1+len(above), l2+len(above)
	if inOpen != "" || inClose != "" {
		if l1 == l2 {
			last += len(inOpen)
		}
		added = append(added, buffer.Range{Start: pos(l1, first), End: pos(l1, first+len(inOpen))},
			buffer.Range{Start: pos(l2, last), End: pos(l2, last+len(inClose))})
	}
	lines(l2+1, below)
	s.noteSurrounds(added, nil)
	if inOpen != "" {
		s.setCursorNormal(pos(l1, first+len(inOpen)))
		return nil
	}
	s.setCursorNormal(s.surroundCursor(pos(l1, 0)))
	return nil
}

// leadingBlank は、行の先頭の空白とタブを返す。
func leadingBlank(line string) string { return line[:len(line)-len(strings.TrimLeft(line, " \t"))] }

// withoutLastBreak は、選択から作った範囲 r の終わりが行末の改行なら、改行を除いて返す。囲みは、改行の前に足し、改行の前から探す。
// last は、選択の最後の行（region.endLine）である。空の最後の行まで選んだ範囲も行の先頭で終わるので、それと見分けるのに使う。
// 選択でない範囲では 0 にする。
func (s *State) withoutLastBreak(r buffer.Range, last int) buffer.Range {
	if r.End.Byte == 0 && r.End.Line > max(r.Start.Line, last) {
		r.End = s.lineEnd(r.End.Line - 1)
	}
	return r
}

// surroundCursor は、囲んでいるテキストの頭 p に置くカーソルの位置を返す。p の前が字下げだけなら、行の最初の空白でない文字にする
// （vim-sandwich と同じ。"( foo )" の sd( で f）。
func (s *State) surroundCursor(p buffer.Position) buffer.Position {
	line := s.line(p.Line)
	if n := len(leadingBlank(line)); n < len(line) && p.Byte < n {
		p.Byte = n
	}
	return p
}

// noteSurrounds は、足した囲みの範囲 added と、消した囲み deleted を結果に入れる（Result.Surrounded）。
//
// req: FR-489
func (s *State) noteSurrounds(added []buffer.Range, deleted []DeletedText) {
	s.res.Surrounded = &Surrounded{Added: added, Deleted: deleted, Version: s.buf.Version(), Replayed: s.playDepth > 0}
}

// findSurround は、ノーマルモードの sd、sr、sdb、srb が対象にする囲みを返す。part は、タグの囲みで対象にする部分である。
func (s *State) findSurround(cmd editcmd.Command, auto bool, part target.TagPart) (target.SurroundPair, error) {
	n := max(cmd.Count, 1)
	if auto {
		p, ok := target.FindNearestSurround(s.buf, s.cursor, part, n)
		if !ok {
			return p, failf("no surround around the cursor")
		}
		return p, nil
	}
	if len(cmd.Surrounds) == 0 {
		return target.SurroundPair{}, failf("no surround character")
	}
	sp := cmd.Surrounds[0]
	if err := checkSurroundChar(sp.Char); err != nil {
		return target.SurroundPair{}, err
	}
	p, ok := target.FindSurround(s.buf, s.cursor, sp, part, n)
	if !ok {
		return p, failf("surround %q not found", sp.Char)
	}
	return p, nil
}

// actSurroundDelete は、sd{文字}（FR-74）と、auto が true なら sdb（FR-485）である。カーソルを含む、内側から回数番目の囲みを消す
// （vim-sandwich と同じく、2sd( は内側から 2 番目の丸括弧）。sdb では、最も近い（短い）ものから数える。
// カーソルは、消した開きの位置（囲んでいたテキストの頭）へ移る。その前が字下げだけなら、行の最初の空白でない文字へ移る。
// 囲みが見つからなければ、何も変えずに失敗する。消したテキストはレジスターに入れない。
// タグの囲みでは、消して空白だけになった開始タグの行と終了タグの行を、行ごと消す（FR-491）。
//
// req: FR-74, FR-485, FR-491
func actSurroundDelete(auto bool) actionFunc {
	return func(s *State, cmd editcmd.Command) error {
		p, err := s.findSurround(cmd, auto, target.TagWhole)
		if err != nil {
			return err
		}
		s.openSurround(p)
		// アンドゥの後のカーソルは、Vim と同じく変更の始まり（開きの位置）へ戻す。
		s.markUndoCursor(p.Open.Start)
		defer s.clearUndoCursor()
		gone, err := s.deleteSurround(p, p.DropLines)
		if err != nil {
			return err
		}
		s.noteSurrounds(nil, slices.Concat(gone.open, gone.closing))
		s.setCursorNormal(s.surroundCursor(s.clampPos(gone.inner.Start)))
		return nil
	}
}

// actSurroundReplace は、sr{前の文字}{後の文字}（FR-75）と、auto が true なら srb{後の文字}（FR-485）である。
// カーソルを含む、内側から回数番目の前の文字の囲み（srb では最も近い囲み）を、後の文字の囲みに替える。
// カーソルは、新しい開きの直後（囲んでいるテキストの頭）へ移る。開きが行末にあれば、次の行の最初の空白でない文字へ移る。
// タグの名前だけを替えたとき（srtt。tagPart）は、名前の直後である。
//
// req: FR-75, FR-485, FR-491
func actSurroundReplace(auto bool) actionFunc {
	return func(s *State, cmd editcmd.Command) error {
		if len(cmd.Surrounds) == 0 {
			return failf("no surround character")
		}
		next := cmd.Surrounds[len(cmd.Surrounds)-1]
		if err := checkSurroundChar(next.Char); err != nil {
			return err
		}
		p, err := s.findSurround(cmd, auto, tagPart(cmd, auto, next))
		if err != nil {
			return err
		}
		s.openSurround(p)
		s.markUndoCursor(p.Open.Start)
		defer s.clearUndoCursor()
		now, err := s.replaceSurround(p, surroundTextOf(next, true))
		if err != nil {
			return err
		}
		s.noteSurrounds([]buffer.Range{now.open, now.closing}, nil)
		s.setCursorNormal(s.surroundCursor(s.afterOpen(now.open.End)))
		return nil
	}
}

// openSurround は、sd と sr が変える開きと閉じの文字の行を隠している閉じた範囲を開く。閉じた関数の上の sd{ は、残る行の { と隠れた } を消す。
//
// req: FR-469
func (s *State) openSurround(p target.SurroundPair) {
	t := s.folds()
	for _, r := range []buffer.Range{p.Open, p.Close} {
		for l := r.Start.Line; l <= r.End.Line; l++ {
			t.Reveal(l)
		}
	}
}

// replacedSurround は、replaceSurround が替えた囲みである。範囲と位置は、替えた後のテキストのものである。
type replacedSurround struct {
	// open と closing は、入れた文字列の範囲（消したなら空の範囲）である。
	open, closing buffer.Range
	// wasOpen と wasClosing は、消した文字列である。
	wasOpen, wasClosing DeletedText
	// edits は、適用した編集である。前に求めた位置を、替えた後の位置へずらすのに使う（shiftThrough）。
	edits []buffer.Edit
}

// replaceSurround は、囲み p の開きと閉じを t の文字列に替える。t が空なら消す。
func (s *State) replaceSurround(p target.SurroundPair, t surroundText) (replacedSurround, error) {
	var r replacedSurround
	open, err := s.buf.Slice(p.Open)
	if err != nil {
		return r, err
	}
	closing, err := s.buf.Slice(p.Close)
	if err != nil {
		return r, err
	}
	r.edits = []buffer.Edit{{Range: p.Close, Text: t.closing}, {Range: p.Open, Text: t.open}}
	if err := s.apply(r.edits...); err != nil {
		return r, err
	}
	from, to := p.Open.Start, ShiftPosition(p.Close.Start, r.edits[1])
	r.open = buffer.Range{Start: from, End: pos(from.Line, from.Byte+len(t.open))}
	r.closing = buffer.Range{Start: to, End: pos(to.Line, to.Byte+len(t.closing))}
	r.wasOpen, r.wasClosing = DeletedText{At: from, Text: open}, DeletedText{At: to, Text: closing}
	return r, nil
}

// deletedSurround は、deleteSurround が消した囲みである。範囲と位置は、消した後のテキストのものである。
type deletedSurround struct {
	// inner は、囲んでいたテキストの範囲である。
	inner buffer.Range
	// open と closing は、消した文字列である。行ごと消したものは、示す位置が無いので空にする。
	open, closing []DeletedText
	// edits は、適用した編集である（replacedSurround.edits と同じ）。
	edits []buffer.Edit
}

// deleteSurround は、囲み p の開きと閉じを消す。dropLines なら、消して空白だけになった開きの行と閉じの行を、行ごと消す。
//
// req: FR-484, FR-491
func (s *State) deleteSurround(p target.SurroundPair, dropLines bool) (deletedSurround, error) {
	gone, err := s.replaceSurround(p, surroundText{})
	if err != nil {
		return deletedSurround{}, err
	}
	d := deletedSurround{inner: buffer.Range{Start: gone.open.Start, End: gone.closing.Start}, edits: gone.edits}
	// 閉じの行から先に消す。開きと閉じが同じ行なら、行は 1 つだけである。
	first, last := d.inner.Start.Line, d.inner.End.Line
	dropFirst := dropLines && first != last && blank(s.line(first))
	dropLast := dropLines && blank(s.line(last))
	drop := func(l int) (buffer.Edit, error) {
		ed := s.dropLineEdit(l)
		d.edits = append(d.edits, ed)
		return ed, s.apply(ed)
	}
	if dropLast {
		if _, err := drop(last); err != nil {
			return d, err
		}
		d.inner.End = d.inner.Start
		if last > first {
			d.inner.End = s.lineEnd(last - 1)
		}
	} else {
		d.closing = []DeletedText{gone.wasClosing}
	}
	if dropFirst {
		ed, err := drop(first)
		if err != nil {
			return d, err
		}
		for i := range d.closing {
			d.closing[i].At = ShiftPosition(d.closing[i].At, ed)
		}
		d.inner.Start.Byte = 0
		d.inner.End.Line = max(d.inner.End.Line-1, first)
	} else if !dropLast || first != last {
		d.open = []DeletedText{gone.wasOpen}
	}
	return d, nil
}

// shiftThrough は、位置 p を、編集の列 edits の後の位置へずらす。
func shiftThrough(p buffer.Position, edits []buffer.Edit) buffer.Position {
	for _, ed := range edits {
		p = ShiftPosition(p, ed)
	}
	return p
}

// afterOpen は、開きのすぐ後の位置 p が行末なら、次の行の先頭（囲んでいるテキストの頭）を返す。
func (s *State) afterOpen(p buffer.Position) buffer.Position {
	if p.Byte >= len(s.line(p.Line)) && p.Line < s.lastLine() {
		return pos(p.Line+1, 0)
	}
	return p
}

// opSurroundDeleteEdges は、ビジュアルモードの sd である（FR-484）。選択の両端にある囲みを、回数の数だけ外側から順に消す。
// 途中で両端が囲みでなくなったら、そこで止める。1 つも消せなければ失敗する。
//
// 行単位の選択では、囲みを消して空白だけになった開きの行と閉じの行を、行ごと消す（vim-sandwich と同じ。{ と } だけの行を Vjjsd で消す）。
// ただし引用符では消さない。
//
// カーソルは、選択の始まり（その前が字下げだけなら、行の最初の空白でない文字）へ移る。
//
// req: FR-484
func opSurroundDeleteEdges(s *State, _ editcmd.Command, rg region, o opOptions) error {
	r := s.withoutLastBreak(rg.r, rg.endLine)
	at := r.Start
	if rg.linewise {
		s.markUndoCursor(s.surroundCursor(at)) // addSurroundLines と同じ
	}
	var opens, closings []DeletedText // 消した囲み。外側から順に並べる
	shift := func(edits []buffer.Edit) {
		for _, ds := range [][]DeletedText{opens, closings} {
			for i := range ds {
				ds[i].At = shiftThrough(ds[i].At, edits)
			}
		}
	}
	for i := range max(o.times, 1) {
		p, ok := s.matchEdges(r, rg.linewise)
		if !ok {
			if i == 0 {
				return failf("no surround at both ends of the selection")
			}
			break
		}
		gone, err := s.deleteSurround(p.SurroundPair, p.DropLines || rg.linewise && !p.inline)
		if err != nil {
			return err
		}
		shift(gone.edits)
		opens, closings, r = append(opens, gone.open...), append(closings, gone.closing...), gone.inner
		if len(gone.open) == 0 {
			at.Byte = 0 // 選択の始まりの行を、行ごと消した
		}
	}
	// 同じ位置で消した閉じは、内側のものが先に並んでいた。
	slices.Reverse(closings)
	s.noteSurrounds(nil, slices.Concat(opens, closings))
	s.setCursorNormal(s.surroundCursor(s.clampPos(at)))
	return nil
}

// dropLineEdit は、行 l を消す編集を返す。最後の行なら前の改行ごと、1 行だけなら中身だけを消す。
func (s *State) dropLineEdit(l int) buffer.Edit {
	switch {
	case l < s.lastLine():
		return buffer.Edit{Range: buffer.Range{Start: pos(l, 0), End: pos(l+1, 0)}}
	case l > 0:
		return buffer.Edit{Range: buffer.Range{Start: s.lineEnd(l - 1), End: s.lineEnd(l)}}
	}
	return buffer.Edit{Range: buffer.Range{Start: pos(l, 0), End: s.lineEnd(l)}}
}

// opSurroundReplaceEdges は、ビジュアルモードの sr{文字} である（FR-484）。選択の両端にある囲みを、文字の囲みに替える。
// 回数を付けると、囲みの文字を回数だけ聞き、外側の囲みから順に替える（FR-487）。途中で両端が囲みでなくなったら、残りの文字は使わない。
// 1 つも替えられなければ失敗する。
//
// 行単位の選択でも、囲みの文字があった位置で替える。カーソルは、最後に替えた囲みの中のテキストの頭へ移る。
//
// req: FR-484, FR-487
func opSurroundReplaceEdges(s *State, cmd editcmd.Command, rg region, _ opOptions) error {
	for _, sp := range cmd.Surrounds {
		if err := checkSurroundChar(sp.Char); err != nil {
			return err
		}
	}
	r := s.withoutLastBreak(rg.r, rg.endLine)
	at := r.Start
	var all []buffer.Range
	for i, sp := range cmd.Surrounds {
		p, ok := s.matchEdges(r, rg.linewise)
		if !ok {
			if i == 0 {
				return failf("no surround at both ends of the selection")
			}
			break
		}
		pair := p.SurroundPair
		if p.name != nil && sp.Char == 't' {
			pair = *p.name // タグの名前だけを替える（tagPart と同じ）
		}
		now, err := s.replaceSurround(pair, surroundTextOf(sp, true))
		if err != nil {
			return err
		}
		// 前に替えた外側の閉じは、内側の囲みの長さが変わった分だけ動く。
		for j, r := range all {
			from := shiftThrough(r.Start, now.edits)
			all[j] = buffer.Range{Start: from, End: pos(from.Line, from.Byte+r.End.Byte-r.Start.Byte)}
		}
		all = append(all, now.open, now.closing)
		at = s.afterOpen(now.open.End)
		// 次の囲みは、囲みの中から探す。名前だけを替えたタグでも、中は開始タグの > の後から終了タグの < の前までである。
		inner := buffer.Range{Start: shiftThrough(p.Open.End, now.edits), End: shiftThrough(p.Close.Start, now.edits)}
		r = s.withoutLastBreak(buffer.Range{Start: s.afterOpen(inner.Start), End: inner.End}, 0)
	}
	s.noteSurrounds(all, nil)
	s.setCursorNormal(s.surroundCursor(at))
	return nil
}

// edgeSurround は、範囲の両端にある囲みである。inline は、引用符の囲みか（surroundText.inline と同じ）である。
// name は、タグの囲みなら、開始タグと終了タグの名前だけの範囲である。
type edgeSurround struct {
	target.SurroundPair
	inline bool
	name   *target.SurroundPair
}

// matchEdges は、範囲 r の両端にある囲みを返す。両端がどちらも囲みでなく、どちらかが空白なら、両端の空白を飛ばしてもう一度確かめる
// （vim-sandwich の skip_space）。
func (s *State) matchEdges(r buffer.Range, linewise bool) (edgeSurround, bool) {
	if p, ok := s.edgePair(r, linewise); ok {
		return p, true
	}
	if !r.Start.Less(r.End) {
		return edgeSurround{}, false
	}
	first, last := s.line(r.Start.Line), s.line(r.End.Line)[:r.End.Byte]
	r.Start.Byte += len(leadingBlank(first[r.Start.Byte:]))
	switch n := len(strings.TrimRight(last, " \t")); {
	case n > 0 || r.End.Line == r.Start.Line:
		r.End.Byte = n
	case last != "":
		r.End = s.lineEnd(r.End.Line - 1) // 最後の行が空白だけなら、前の行の終わりを見る
	}
	return s.edgePair(r, linewise)
}

// edgePair は、範囲 r の始まりと終わりがちょうど囲みになっていれば、その囲みを返す。
// 囲みは、関数の呼び出し、タグ、(…)、[…]、{…}、<…>、引用符、空白の続き、同じ文字の組の順に確かめる（vim-sandwich の既定のレシピの順）。
// 括弧は、両端の文字だけを見て、対応しているかは確かめない（vim-sandwich と同じ）。
// ただし、両端が別々のタグ（<p>a</p><p>b</p>）なら、その < と > を <…> とみなさない。vim-sandwich は p>a</p><p>b</p にするが、
// どちらのタグも壊れるので合わせていない。
//
// req: FR-484, FR-491
func (s *State) edgePair(r buffer.Range, linewise bool) (edgeSurround, bool) {
	if !r.Start.Less(r.End) {
		return edgeSurround{}, false
	}
	first, last := s.line(r.Start.Line)[r.Start.Byte:], s.line(r.End.Line)[:r.End.Byte]
	pair := func(open, closing int, inline bool) (edgeSurround, bool) {
		p := target.SurroundPair{
			Open:  buffer.Range{Start: r.Start, End: pos(r.Start.Line, r.Start.Byte+open)},
			Close: buffer.Range{Start: pos(r.End.Line, r.End.Byte-closing), End: r.End},
		}
		return edgeSurround{SurroundPair: p, inline: inline}, p.Close.Start.Byte >= 0 && !p.Close.Start.Less(p.Open.End)
	}
	if n, ok := s.callEdge(r); ok {
		return pair(n, 1, false)
	}
	if strings.HasPrefix(first, "<") {
		if whole, name, ok := target.TagSurroundAt(s.buf, r); ok {
			return edgeSurround{SurroundPair: whole, name: &name}, true
		}
	}
	for _, c := range "([{<\"'`" {
		t := surroundTextOf(editcmd.Surround{Char: c}, false)
		if strings.HasPrefix(first, t.open) && strings.HasSuffix(last, t.closing) && (c != '<' || !target.TagsAtEdges(s.buf, r)) {
			return pair(len(t.open), len(t.closing), t.inline)
		}
	}
	open, closing := len(leadingBlank(first)), len(last)-len(strings.TrimRight(last, " \t"))
	if whole := s.line(r.End.Line); open > 0 && closing > 0 && leadingBlank(whole[r.End.Byte:]) == "" {
		if p, ok := pair(open, closing, false); ok {
			return p, true
		}
	}
	head, n := utf8.DecodeRuneInString(first)
	if n == 0 || linewise && (head == ' ' || head == '\t') || !strings.HasSuffix(last, first[:n]) {
		return edgeSurround{}, false
	}
	return pair(n, n, false)
}

// callEdge は、範囲 r がちょうど関数の呼び出し 1 つ（名前から対応する ) まで）なら、名前と ( の長さを返す。
// 引数の無い呼び出しは、vim-sandwich と同じく囲みとして扱わない。
func (s *State) callEdge(r buffer.Range) (int, bool) {
	p, ok := target.FindSurround(s.buf, r.Start, editcmd.Surround{Char: 'f'}, target.TagWhole, 1)
	if !ok || p.Outer() != r || p.Open.End == p.Close.Start {
		return 0, false
	}
	return p.Open.End.Byte - p.Open.Start.Byte, true
}

// surroundOperators は、ビジュアルモードの囲みのオペレーターの ID である。
var surroundOperators = map[string]bool{"surround-add": true, "surround-delete-edges": true, "surround-replace-edges": true}

// surroundObjects は、囲みのテキストオブジェクトの ID と、その種類である。
var surroundObjects = map[string]struct{ around, auto bool }{
	"inner-surround": {}, "a-surround": {around: true}, "inner-surround-auto": {auto: true}, "a-surround-auto": {around: true, auto: true},
}

// visualSurround は、ビジュアルモードの囲みのテキストオブジェクト（is、as、ib、ab）である。
// 今の選択より外へ広がる囲みを選び、選択をその範囲に置き換えて、文字単位のビジュアルモードにする。カーソルは選択の終わりへ移る。
// 見つからなければ、選択を変えずに失敗する。
//
// req: FR-486
func (s *State) visualSurround(cmd editcmd.Command) error {
	kind := surroundObjects[cmd.Target.Ref.ID]
	rg := s.visualRegion()
	sel := rg.r
	if rg.linewise && !kind.around && sel.End.Line < s.lastLine() {
		// 行単位の選択は、最後の行の改行まで選んでいる。is と ib が、同じ行に改行を足しただけの範囲を選び直さないようにする。
		sel.End = pos(sel.End.Line+1, 0)
	}
	r, ok := target.SurroundObject(s.buf, target.SurroundQuery{
		At: s.clampPos(s.cursor), Surround: cmd.Target.Surround, Auto: kind.auto, Around: kind.around, Count: cmd.Count, Selection: &sel,
	})
	if !ok {
		return failf("no surround around the selection")
	}
	s.mode = ModeVisual
	s.visual.anchor = r.Start
	// 終わりが改行なら、行末の後に置いて改行も選ぶ（visualCursor と同じ位置）。
	s.cursor = s.inclusiveEnd(target.Span{Start: r.Start, End: r.End, Kind: target.Exclusive})
	s.updateWant()
	return nil
}
