package ext

import (
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// ヘルプの語の一覧の絞り込み（FR-461。#759）。
//
// 一覧を出すファインダーの拡張機能と、説明が見つからない語で一覧を開くかを決める本体が、同じ規則で絞り込むために共有する
// （規則が違うと、本体が開かせた一覧が空になる）。
//
// ファイルの絞り込み（ファインダーのあいまい一致）と違い、離れた文字を拾わない。説明は文なので、「保存」の 2 文字が離れて現れる
// 無関係な行が並ぶためである。

// HelpWordMatch は、入力に一致したヘルプの語 1 つである。
type HelpWordMatch struct {
	// Index は、渡した語の列の中の添字である。
	Index int
	// Spans は、一致した文字の範囲である。
	Spans []HelpWordSpan
	// Part は、入力の一部だけに一致したときの、その部分（「ファイル名を変更」の「変更」）である。入力の全体に一致したなら空である。
	// 一覧を出す側は、最初の語の Part が空でなければ、入力の一部だけで探したことを利用者に知らせる。
	Part string
}

// HelpWordSpan は、ヘルプの語の、一致した文字の範囲 1 つである。
type HelpWordSpan struct {
	// Field は、ListHelpWord.SearchFields の添字である。
	Field int
	// Start と End は、その文字列の中のバイトの位置である。
	Start, End int
}

// KindLabel は、語の種類（Kind）の表示である。知らない値は、そのまま返す。
func (w ListHelpWord) KindLabel() string {
	switch w.Kind {
	case HelpKindKey:
		return "キー"
	case HelpKindCommand:
		return "コマンド"
	case HelpKindOption:
		return "設定"
	case HelpKindAction:
		return "操作"
	case HelpKindOperation:
		return "拡張機能の操作"
	case HelpKindSection:
		return "節"
	}
	return w.Kind
}

// SearchFields は、絞り込みで探す文字列を、語、種類の表示、説明、別の言い方（Keywords の順）で返す。
func (w ListHelpWord) SearchFields() []string {
	return append([]string{w.Word, w.KindLabel(), w.Description}, w.Keywords...)
}

// 一致のよさ。小さいほどよい。語尾を外した形（helpStems）の一致は、helpMatchStem を足す。打ったとおりの全体と先頭の一致より後ろ、
// 途中の一致より前に、語尾を外した形の全体の一致が来る（「保存する」では、説明の途中に「保存する」のある設定より :write が先）。
const (
	helpMatchWord      = 0 // 語そのもの
	helpMatchWhole     = 2 // 大文字と小文字か、先頭の : だけが違う語、説明の文の 1 つ、別の言い方の 1 つの全体
	helpMatchPrefix    = 4 // それらの先頭
	helpMatchPart      = 6 // それらの途中か、種類
	helpMatchScattered = 8 // 間に他の文字を挟んだ一致
	helpMatchStem      = 3
	helpMatchNone      = 100
)

// MatchHelpWords は、入力 query に一致する語を、よく一致するものから順に返す。
//
// 入力は空白で区切った語の列で、すべてに一致した語だけを残す。大文字と小文字は区別しないが、語そのものと一致するものを先にする
// （Y では、Y のキーが y より先）。
// 並びは、一致のよさ（語そのもの、全体、先頭、途中、間に他の文字を挟んだもの）の順で、同じなら words の順（本体が、よく使う語を
// 先に並べる）である。間に他の文字を挟んだ一致は、文字の範囲が入力の 2 倍までのもの（「行消す」と「行を消す」）に限り、
// ASCII だけの入力の語では説明を探さない。文書の節は、名前だけで探し、全体が一致しても、ほかの語の途中の一致より後ろに置く。
//
// 日本語の動詞は、語尾を外した形でも探す（「保存する」と「保存したい」で「保存」、「行を消したい」で「行を消す」）。
// 助詞の「へ」と「に」は同じ文字とみなす（「定義に移動」で「定義へ移動」）。
//
// 1 つも一致しない文は、助詞で区切り（helpParts）、次の順に並べる。
//
//  1. 区切った部分のすべてに一致した語
//  2. 最後の部分（「変更を取り消す」の「取り消す」）だけに一致した語。何をするかは動詞が決めるので、「変更」に一致する c を、
//     「取り消す」に一致する u より前に出さない
//  3. 最後の部分を除いた残り（目的語）だけに一致した語（「単語を数える」で「単語」）。残りが 1 文字（行、字）なら、無関係な語が
//     並ぶので探さない
//
// 最後の部分が、止める、切り替えるという意味の一般の動詞（helpSwitchVerbs）なら、3 を 2 より先にする。「デバッグを止める」の目当ては、
// 止める物の名前が決めるためである。2 と 3 で足した語は、Part に、一致した部分を持つ。
//
// 入力が空白だけなら、すべての語を words の順に返す。
func MatchHelpWords(words []ListHelpWord, query string) []HelpWordMatch {
	terms := strings.Fields(query)
	found := matchHelpTerms(words, terms)
	if len(found) > 0 {
		return found
	}
	parts := helpParts(terms)
	if len(parts) == 0 {
		return nil
	}
	found = matchHelpTerms(words, parts)
	last := len(parts) - 1
	if last == 0 {
		return found
	}
	halves := [][]string{parts[last:], parts[:last]}
	if last == 1 && utf8.RuneCountInString(parts[0]) < 2 {
		halves = halves[:1]
	} else if helpVerbIn(parts[last], helpSwitchVerbs) {
		slices.Reverse(halves)
	}
	for _, half := range halves {
		for _, m := range matchHelpTerms(words, half) {
			if !slices.ContainsFunc(found, func(o HelpWordMatch) bool { return o.Index == m.Index }) {
				m.Part = strings.Join(half, " ")
				found = append(found, m)
			}
		}
	}
	return found
}

// helpParticles は、文を区切る助詞である（helpParts）。
const helpParticles = "をのにへでが"

// helpWeakVerbs は、何をするかを決めない動詞の、語尾を外した形である。「マクロを使いたい」は「マクロ」だけで探す。
var helpWeakVerbs = []string{"使う", "使", "使い", "する", "したい", "見る", "見", "やる", "やり", "行う", "行い"}

// helpSwitchVerbs は、止める、切り替えるという意味の一般の動詞の、語尾を外した形である。何を止めるかは、目的語が決める。
// 「オフにする」「無効にする」は、区切ると「オフ」「無効」になる。
var helpSwitchVerbs = []string{
	"止める", "止め", "停止", "中止", "やめる", "やめ", "終了", "終える", "終え", "終わる", "終わ", "切る", "切り", "切",
	"オフ", "オン", "無効", "有効", "切り替える", "切り替え", "切替", "解除",
}

// helpVerbIn は、部分 part か、その語尾を外した形が、verbs にあるかを返す。
func helpVerbIn(part string, verbs []string) bool {
	return slices.Contains(verbs, part) || slices.ContainsFunc(helpStems(part), func(s string) bool { return slices.Contains(verbs, s) })
}

// helpParts は、入力の語の列 terms を助詞で区切った部分を返す。やり方を尋ねる終わり（helpUnasked）は、区切る前に外し、
// 何をするかを決めない動詞（helpWeakVerbs）で終わるなら、それも除く。区切れる語が無ければ空である。
//
// ひらがな 1 文字が余るところでは区切らない（「下がる」の「が」は助詞でない）。
func helpParts(terms []string) []string {
	var parts []string
	split := false
	for _, t := range terms {
		rs := []rune(helpUnasked(t))
		from := 0
		stray := func(p []rune) bool { return len(p) == 0 || len(p) == 1 && unicode.Is(unicode.Hiragana, p[0]) }
		for i, r := range rs {
			if !strings.ContainsRune(helpParticles, r) || stray(rs[from:i]) || i+1 < len(rs) && stray(rs[i+1:]) {
				continue
			}
			parts, split = append(parts, string(rs[from:i])), true
			from = i + 1
		}
		if from < len(rs) {
			parts = append(parts, string(rs[from:]))
		}
	}
	if !split {
		return nil
	}
	if last := len(parts) - 1; last > 0 && helpVerbIn(parts[last], helpWeakVerbs) {
		parts = parts[:last]
	}
	return parts
}

// matchHelpTerms は、入力の語の列 terms のすべてに一致する語を、よく一致するものから順に返す。
func matchHelpTerms(words []ListHelpWord, terms []string) []HelpWordMatch {
	// forms は、入力の語ごとの、打ったとおりの形と、語尾を外した形である。
	var forms [][]string
	for _, t := range terms {
		forms = append(forms, append([]string{t}, helpStems(t)...))
	}
	type scored struct {
		HelpWordMatch
		score int
	}
	var found []scored
	for i, w := range words {
		m := scored{HelpWordMatch: HelpWordMatch{Index: i}}
		fields := w.SearchFields()
		hays := make([][]rune, len(fields))
		if len(forms) > 0 {
			for f, text := range fields {
				hays[f] = helpRunes(text)
			}
			if w.Kind == HelpKindSection {
				hays[2] = nil // 節の最初の文は、目的と関係の無い語に当たりやすい
			}
		}
		ok := true
		for _, t := range forms {
			score, field, at := matchHelpTerm(fields, hays, t)
			if ok = score < helpMatchNone; !ok {
				break
			}
			if w.Kind == HelpKindSection {
				score = max(score, helpMatchPart)
			}
			m.score += score
			m.Spans = append(m.Spans, helpSpans(fields[field], field, at)...)
		}
		if ok {
			found = append(found, m)
		}
	}
	slices.SortStableFunc(found, func(a, b scored) int { return a.score - b.score })
	out := make([]HelpWordMatch, len(found))
	for i, m := range found {
		out[i] = m.HelpWordMatch
	}
	return out
}

// matchHelpTerm は、入力の語の形 forms（最初が打ったとおりの形）の、文字列の列 fields（小文字にしたものが hays）の中で最もよい一致の、
// よさと、文字列の添字と、一致した文字の添字を返す。
func matchHelpTerm(fields []string, hays [][]rune, forms []string) (best, field int, at []int) {
	best = helpMatchNone
	needles := make([][]rune, len(forms))
	for n, form := range forms {
		needles[n] = helpRunes(form)
		if n == 0 && fields[0] == form {
			return helpMatchWord, 0, helpRange(0, len(needles[0]))
		}
		for f, hay := range hays {
			// 同じ文字列の中でも、文の先頭の一致を、途中の一致より優先する。
			for i := 0; i+len(needles[n]) <= len(hay); i++ {
				if !slices.Equal(hay[i:i+len(needles[n])], needles[n]) {
					continue
				}
				score := helpMatchPlace(f, hay, i, i+len(needles[n]))
				if n > 0 {
					score += helpMatchStem
				}
				if score < best {
					best, field, at = score, f, helpRange(i, i+len(needles[n]))
				}
			}
		}
	}
	if best < helpMatchNone {
		return best, field, at
	}
	for n, needle := range needles {
		if len(needle) < 2 || n > 0 && forms[n] == helpBareVerb(forms[0]) {
			// 辞書の形の最後の 1 文字を外した形（元に戻）は、短くなった分だけ離れた文字に当たりやすい（元の場所に戻る）。
			continue
		}
		ascii := !strings.ContainsFunc(forms[n], func(r rune) bool { return r >= utf8.RuneSelf })
		for f, hay := range hays {
			if f == 2 && ascii {
				// 説明の中に並ぶキーの名前（zb、zt、zz）を、綴りを間違えた語（zzzz）に当てない。
				continue
			}
			if at := scatteredRunes(hay, needle); at != nil {
				if n > 0 {
					return helpMatchScattered + helpMatchStem, f, at
				}
				return helpMatchScattered, f, at
			}
		}
	}
	return helpMatchNone, 0, nil
}

// helpMatchPlace は、SearchFields の field 番目の文字列 hay の [from, to) の一致のよさを返す。
func helpMatchPlace(field int, hay []rune, from, to int) int {
	switch field {
	case 0:
		if from == 1 && hay[0] == ':' {
			from = 0
		}
	case 1:
		return helpMatchPart
	case 2:
		// 説明は、モードごとの文を 。 でつないだもので、文の後にモードの文字を括弧で添えることがある。
		if from > 0 && hay[from-1] == '。' {
			from = 0
		}
		if from == 0 && to < len(hay) && (hay[to] == '（' || hay[to] == '。') {
			return helpMatchWhole
		}
	}
	switch {
	case from > 0:
		return helpMatchPart
	case to < len(hay):
		return helpMatchPrefix
	}
	return helpMatchWhole
}

// scatteredRunes は、hay の中に needle の文字が順に現れる位置のうち、範囲が最も狭いものを返す。範囲が needle の 2 倍を超えるなら nil を返す。
func scatteredRunes(hay, needle []rune) []int {
	var best []int
	width := 2*len(needle) + 1
	for i, r := range hay {
		if r != needle[0] {
			continue
		}
		at := []int{i}
		for j := i + 1; j < len(hay) && j-i+1 < width && len(at) < len(needle); j++ {
			if hay[j] == needle[len(at)] {
				at = append(at, j)
			}
		}
		if len(at) == len(needle) {
			best, width = at, at[len(at)-1]-i+1
		}
	}
	return best
}

// 語尾を外す規則（helpStems）の語尾。長いものから順に比べ、最初に合ったものだけを外す。
var (
	// helpAskTails は、やり方を尋ねる形（「保存する方法」「行を消すには」「閉じ方」）と、移る先に付ける「行く」の終わりである。
	helpAskTails = []string{"やり方", "方法", "仕方", "方", "には", "とき", "こと", "行く", "？", "?"}
	// helpSuruTails は、名詞に「する」を付けた動詞の活用である。打ち消し（保存しない）は、反対の操作（:write）に当たるので外さない。
	helpSuruTails = []string{"したいです", "しました", "したい", "します", "する", "した", "して", "しろ", "せよ"}
	// helpVerbTails は、ほかの動詞の活用である。打ち消し（閉じない）は、同じ理由で外さない。
	helpVerbTails = []string{"たいです", "ました", "たい", "ます", "って", "った", "んで", "んだ", "いて", "いた", "て", "た"}
)

// cutHelpTail は、s の終わりから、語尾 tails の最初に合ったものを外す。合うものが無ければ ok は false である。
func cutHelpTail(s string, tails []string) (rest string, ok bool) {
	for _, t := range tails {
		if rest, ok = strings.CutSuffix(s, t); ok {
			return rest, true
		}
	}
	return s, false
}

// helpUnasked は、入力の語 term から、やり方を尋ねる終わり（helpAskTails）と、その前の「の」を外したものを返す
// （「保存する方法」で「保存する」、「保存の方法」で「保存」）。
func helpUnasked(term string) string {
	for {
		rest, ok := cutHelpTail(term, helpAskTails)
		if rest = strings.TrimSuffix(rest, "の"); !ok || rest == "" {
			return term
		}
		term = rest
	}
}

// helpStems は、入力の語 term から、日本語の動詞の語尾を外した形を返す。もとの形は含めない。
//
//   - やり方を尋ねる終わりを外す（保存する方法 → 保存する。helpUnasked）
//   - 「する」の活用を外す（保存したい → 保存）
//   - ほかの動詞の活用を外し、送り仮名を 1 文字外した形も足す（行を消したい → 行を消し、行を消）
//   - 辞書の形の最後の 1 文字を外す（貼り付ける → 貼り付け）
//
// 1 文字になる形は、漢字だけを残す（消したい → 消）。
func helpStems(term string) []string {
	var out []string
	add := func(s string) {
		rs := []rune(s)
		if s != term && !slices.Contains(out, s) && (len(rs) > 1 || len(rs) == 1 && unicode.Is(unicode.Han, rs[0])) {
			out = append(out, s)
		}
	}
	base := helpUnasked(term)
	add(base)
	if rest, ok := cutHelpTail(base, helpSuruTails); ok {
		add(strings.TrimSuffix(rest, "を"))
	}
	if rest, ok := cutHelpTail(base, helpVerbTails); ok {
		add(rest)
		if r, size := utf8.DecodeLastRuneInString(rest); unicode.Is(unicode.Hiragana, r) {
			add(rest[:len(rest)-size])
		}
	}
	add(helpBareVerb(base))
	return out
}

// helpBareVerb は、辞書の形の動詞 s の最後の 1 文字を外した形を返す。動詞の終わりの文字でないか、残りが 1 文字なら、s をそのまま返す。
func helpBareVerb(s string) string {
	r, size := utf8.DecodeLastRuneInString(s)
	if rest := s[:len(s)-size]; strings.ContainsRune("うくぐすつぬぶむる", r) && utf8.RuneCountInString(rest) > 1 {
		return rest
	}
	return s
}

// helpRunes は、s を比べるための文字の列にする。大文字は小文字に、助詞の「へ」は「に」にする。文字の数は変わらない。
func helpRunes(s string) []rune {
	rs := []rune(s)
	for i, r := range rs {
		if rs[i] = unicode.ToLower(r); r == 'へ' {
			rs[i] = 'に'
		}
	}
	return rs
}

// helpRange は、from から to の手前までの整数の列を返す。
func helpRange(from, to int) []int {
	out := make([]int, 0, to-from)
	for i := from; i < to; i++ {
		out = append(out, i)
	}
	return out
}

// helpSpans は、SearchFields の field 番目の文字列 text の、文字の添字の列 at（昇順）を、続くものをまとめたバイトの範囲にする。
func helpSpans(text string, field int, at []int) []HelpWordSpan {
	var out []HelpWordSpan
	n, k := 0, 0
	for i, r := range text {
		if k == len(at) {
			break
		}
		if n == at[k] {
			end := min(i+utf8.RuneLen(r), len(text))
			if last := len(out) - 1; last >= 0 && out[last].End == i {
				out[last].End = end
			} else {
				out = append(out, HelpWordSpan{Field: field, Start: i, End: end})
			}
			k++
		}
		n++
	}
	return out
}
