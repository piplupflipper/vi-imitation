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
	}
	return w.Kind
}

// SearchFields は、絞り込みで探す文字列を、語、種類の表示、説明、別の言い方（Keywords の順）で返す。
func (w ListHelpWord) SearchFields() []string {
	return append([]string{w.Word, w.KindLabel(), w.Description}, w.Keywords...)
}

// 一致のよさ。小さいほどよい。
const (
	helpMatchWord      = iota // 語そのもの
	helpMatchWhole            // 大文字と小文字か、先頭の : だけが違う語、説明の文の 1 つ、別の言い方の 1 つの全体
	helpMatchPrefix           // それらの先頭
	helpMatchPart             // それらの途中か、種類
	helpMatchScattered        // 間に他の文字を挟んだ一致
	helpMatchNone
)

// MatchHelpWords は、入力 query に一致する語を、よく一致するものから順に返す。
//
// 入力は空白で区切った語の列で、すべてに一致した語だけを残す。大文字を含む入力の語は、大文字と小文字を区別する。
// 並びは、一致のよさ（語そのもの、全体、先頭、途中、間に他の文字を挟んだもの）の順で、同じなら words の順（本体が、よく使う語を
// 先に並べる）である。間に他の文字を挟んだ一致は、文字の範囲が入力の 2 倍までのもの（「行消す」と「行を消す」）に限り、
// ASCII だけの入力の語では説明を探さない。
// 入力が空白だけなら、すべての語を words の順に返す。
func MatchHelpWords(words []ListHelpWord, query string) []HelpWordMatch {
	terms := strings.Fields(query)
	type scored struct {
		HelpWordMatch
		score int
	}
	var found []scored
	for i, w := range words {
		m := scored{HelpWordMatch: HelpWordMatch{Index: i}}
		fields := w.SearchFields()
		ok := true
		for _, t := range terms {
			score, spans := matchHelpTerm(fields, t)
			if ok = score < helpMatchNone; !ok {
				break
			}
			m.score += score
			m.Spans = append(m.Spans, spans...)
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

// matchHelpTerm は、入力の語 term の、SearchFields の列 fields の中で最もよい一致と、その範囲を返す。
func matchHelpTerm(fields []string, term string) (best int, spans []HelpWordSpan) {
	best = helpMatchNone
	exact := strings.ContainsFunc(term, unicode.IsUpper)
	if fields[0] == term {
		return helpMatchWord, []HelpWordSpan{{End: len(term)}}
	}
	needle := helpRunes(term, !exact)
	for f, text := range fields {
		hay := helpRunes(text, !exact)
		score, from, to := helpMatchNone, 0, 0
		// 同じ文字列の中でも、文の先頭の一致を、途中の一致より優先する。
		for i := 0; i+len(needle) <= len(hay); i++ {
			if !slices.Equal(hay[i:i+len(needle)], needle) {
				continue
			}
			if s := helpMatchPlace(f, hay, i, i+len(needle)); s < score {
				score, from, to = s, i, i+len(needle)
			}
		}
		if score < best {
			best, spans = score, []HelpWordSpan{{Field: f, Start: helpOffset(text, from), End: helpOffset(text, to)}}
		}
	}
	if best < helpMatchNone || len(needle) < 2 {
		return best, spans
	}
	ascii := !strings.ContainsFunc(term, func(r rune) bool { return r >= utf8.RuneSelf })
	for f, text := range fields {
		if f == 2 && ascii {
			// 説明の中に並ぶキーの名前（zb、zt、zz）を、綴りを間違えた語（zzzz）に当てない。
			continue
		}
		if at := scatteredRunes(helpRunes(text, !exact), needle); at != nil {
			for _, i := range at {
				spans = append(spans, HelpWordSpan{Field: f, Start: helpOffset(text, i), End: helpOffset(text, i+1)})
			}
			return helpMatchScattered, spans
		}
	}
	return helpMatchNone, nil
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

// helpRunes は、s の文字の列を返す。fold なら小文字にする。文字の数は変わらない。
func helpRunes(s string, fold bool) []rune {
	rs := []rune(s)
	if fold {
		for i, r := range rs {
			rs[i] = unicode.ToLower(r)
		}
	}
	return rs
}

// helpOffset は、s の n 番目の文字のバイトの位置を返す。
func helpOffset(s string, n int) int {
	off := 0
	for range n {
		_, size := utf8.DecodeRuneInString(s[off:])
		off += size
	}
	return off
}
