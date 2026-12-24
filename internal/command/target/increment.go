package target

import (
	"cmp"
	"fmt"
	"iter"
	"math/big"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// 増減の対象（FR-477〜FR-480）を行の中から選び、増減した後のテキストを作る処理。
//
// 候補を探す処理は対象の種類ごとの関数（incFinder）に、候補から 1 つを選ぶ処理は FindIncrement に分ける。
// 種類（時刻、曜日など）を足すときは、incFinder を 1 つ書いて FindIncrement の finders に足す。選ぶ規則は種類によらない。

// IncRange は、行の中で、増減の対象を探す範囲である。
type IncRange struct {
	// Line は、行のテキストの全体である。範囲の外の文字は、語と日付の境界の判定にだけ使う。
	Line string
	// From と To は、対象を探す範囲（半開区間）のバイトの位置である。対象は、全体がこの中にあるものだけである。
	From, To int
	// Cursor は、カーソルのバイトの位置である。カーソルの位置で選ばないとき（ビジュアルモード）は負にする。
	// 負なら、範囲の最初の対象を選び、日付は日を増減する。
	Cursor int
}

// IncTarget は、増減の対象の候補 1 つである。
type IncTarget struct {
	// Start と End は、行の中の対象の範囲（半開区間）のバイトの位置である。数値の負の符号を含む。
	Start, End int
	// add は、対象を n だけ増減した後のテキストと、その中で変えた部分（数値と語では全体、日付では年、月、日のどれか）の終わりの位置を返す。
	// 増減できなければ（日付の年が 4 桁に収まらない）、ok が false である。
	add func(n int64) (text string, focus int, ok bool)
}

// Add は、対象を n だけ増減した後のテキスト（対象の全体を置き換えるもの）と、その中で変えた部分の終わりのバイトの位置を返す。
// 増減できなければ、ok が false である。
func (t IncTarget) Add(n int64) (text string, focus int, ok bool) { return t.add(n) }

// incFinder は、範囲 r の中の 1 つの種類の候補を、始まりの位置の順に、同じ始まりなら長いものから順に返す。
type incFinder func(r IncRange) iter.Seq[IncTarget]

// FindIncrement は、範囲 r の中から、増減の対象を 1 つ選ぶ。words は、切り替える語の組である（nil なら語を対象にしない）。
//
// カーソルを含む候補があればそれを、無ければカーソルより右で始まる候補のうち最も左のものを選ぶ。カーソルより左だけにある候補は選ばない。
// 複数が残れば、始まりが左のもの、始まりも同じなら長いものを選ぶ。種類の間に優先順位は無い。
//
// req: FR-477
func FindIncrement(r IncRange, words *IncWords) (IncTarget, bool) {
	if r.From >= r.To {
		return IncTarget{}, false
	}
	finders := []incFinder{findNumbers, findDates}
	if words != nil {
		finders = append(finders, words.find)
	}
	var best IncTarget
	found := false
	for _, find := range finders {
		for t := range find(r) {
			if t.End <= r.Cursor {
				continue
			}
			// 候補は始まりの順に届くので、カーソルを含むものがあれば、右で始まるものより先に届く。最初の 1 つがその種類で最もよい候補である。
			if !found || compareInc(t, best) < 0 {
				best, found = t, true
			}
			break
		}
	}
	return best, found
}

// compareInc は、カーソルより左で終わらない 2 つの候補のうち、a を先に選ぶなら負を返す（FindIncrement の規則）。
// カーソルを含む候補はどれも、カーソルより右で始まる候補より始まりが左にあるので、始まりと長さだけを比べればよい。
func compareInc(a, b IncTarget) int {
	return cmp.Or(cmp.Compare(a.Start, b.Start), cmp.Compare(b.End, a.End))
}

// isDigit は、c が ASCII の数字かを返す。
func isDigit(c byte) bool { return '0' <= c && c <= '9' }

// incWordRune は、r が文字、数字、_ のどれか（語の一部になる文字）かを返す。文字には、日本語などの Unicode の文字と結合文字を含める。
func incWordRune(r rune) bool {
	return r == '_' || unicode.IsLetter(r) || unicode.IsNumber(r) || unicode.IsMark(r)
}

// wordBefore は、行 line の位置 i の直前の文字が、文字、数字、_ のどれかかを返す。行の先頭なら false である。
func wordBefore(line string, i int) bool {
	r, size := utf8.DecodeLastRuneInString(line[:i])
	return size > 0 && incWordRune(r)
}

// wordAfter は、行 line の位置 i から始まる文字が、文字、数字、_ のどれかかを返す。行末なら false である。
func wordAfter(line string, i int) bool {
	r, size := utf8.DecodeRuneInString(line[i:])
	return size > 0 && incWordRune(r)
}

// digitsIn は、c が基数 base の数字かを返す。base は 2、8、10、16 のどれかである。
func digitsIn(c byte, base int) bool {
	switch {
	case isDigit(c):
		return int(c-'0') < base
	case base == 16:
		return 'a' <= c && c <= 'f' || 'A' <= c && c <= 'F'
	}
	return false
}

// numberBase は、数字の並びの始まりである text が、0x、0b、0o（大文字を含む）と、その基数の数字で始まるなら、その基数を返す。
// そうでなければ 10 を返す。
func numberBase(text string) int {
	if len(text) < 3 || text[0] != '0' {
		return 10
	}
	base := 0
	switch text[1] {
	case 'x', 'X':
		base = 16
	case 'b', 'B':
		base = 2
	case 'o', 'O':
		base = 8
	default:
		return 10
	}
	if !digitsIn(text[2], base) {
		return 10
	}
	return base
}

// findNumbers は、数値の候補を返す。範囲を左から読み、数字の並びごとに 1 つの候補にする。
//
//   - 0x、0b、0o で始まる並びは、その基数の数字が続くところまでを 1 つの数値とする。前の - は符号と読まない
//   - それ以外の並びは 10 進の数値とする。直前の - は、その前の文字が文字、数字、_ でないときだけ負の符号と読み、候補に含める
//
// どちらの並びも、範囲の中の日付と重なるものは候補にしない。前に符号と読める - のある日付（ -2026-12-31）で、年を負の数値として
// 減らさないためである。
//
// 候補を決めるのに、範囲の外の文字は見ない。範囲が数値の途中で始まるか終わるなら、範囲の中の数字だけを数値とし、範囲が - で始まるなら
// 負の符号と読む（Vim 9.1 のビジュアルモードの CTRL-A と同じ）。
//
// 符号の無い 10 進の数値の直前に - を書いても、負の符号と読み戻せない所（unsignedAt）では、結果を 0 で止める。
//
// Vim 9.1 は、カーソルから左へ 16 進の数字を読み戻して 0x を探すので、1920x1089 の 1089 の上の CTRL-A を、0x1089 と読んで
// 1920x108a にする。ここでは左から読むので、数字の続きの途中の 0 からは 0x を読まない（1920x1090 になる）。
//
// req: FR-477
func findNumbers(r IncRange) iter.Seq[IncTarget] {
	return func(yield func(IncTarget) bool) {
		text := r.Line[r.From:r.To]
		date := nextDate(r, r.From) - r.From // 読んでいる所か、その右にある最初の日付の始まり
		for i := 0; i < len(text); {
			if !isDigit(text[i]) {
				i++
				continue
			}
			start, base := i, numberBase(text[i:])
			if base != 10 {
				i += 2
			}
			for i < len(text) && digitsIn(text[i], base) {
				i++
			}
			if date < i { // 数字の並びは日付の始まりより左で終わらないので、重なっている
				i = max(i, date+dateLen)
				date = nextDate(r, r.From+i) - r.From
				continue
			}
			unsigned := unsignedAt(r.Line, r.From+start)
			if base == 10 && start > 0 && text[start-1] == '-' && !wordBefore(text, start-1) {
				start--
				unsigned = false
			}
			lit := text[start:i]
			t := IncTarget{Start: r.From + start, End: r.From + i, add: func(n int64) (string, int, bool) {
				s := ""
				if base == 10 {
					s = addDecimal(lit, n, unsigned)
				} else {
					s = addPrefixed(lit, base, n)
				}
				return s, len(s), true
			}}
			if !yield(t) {
				return
			}
		}
	}
}

// unsignedAt は、行 line の位置 i から始まる数字の直前が、文字、数字、_ か、符号と読まない -（その前が文字、数字、_ のもの）かを返す。
// そこに - を書くと port-1 や item--1 になり、元の数値の続きとして増減できない。範囲の外の文字でも見る（書いた後に読むのは行の全体である）。
func unsignedAt(line string, i int) bool {
	return wordBefore(line, i) || i > 0 && line[i-1] == '-' && wordBefore(line, i-1)
}

// addDecimal は、10 進の数値の表記 lit（負の符号を含みうる）に n を足した表記を返す。桁数の上限は無い。
// unsigned なら、0 より小さくはしない（0 で止める）。
// 先頭が 0 の数値（007）は、桁数を保つ。0 そのものは 1 桁なので、保つ桁数も 1 である。
func addDecimal(lit string, n int64, unsigned bool) string {
	digits := strings.TrimPrefix(lit, "-")
	v := new(big.Int)
	v.SetString(lit, 10) // 数字だけなので失敗しない
	v.Add(v, big.NewInt(n))
	sign := ""
	switch {
	case v.Sign() >= 0:
	case unsigned:
		v.SetInt64(0)
	default:
		sign = "-"
		v.Neg(v)
	}
	s := v.String()
	if digits[0] == '0' {
		s = padZero(s, len(digits))
	}
	return sign + s
}

// addPrefixed は、0x、0b、0o の付いた数値の表記 lit に n を足した表記を返す。桁数を保ち、0 より小さくはしない（0 で止める）。
// 16 進の英字は、表記の最後の英字（無ければ 0x の x）が大文字なら大文字に、そうでなければ小文字にする（Vim 9.1 と同じ）。
func addPrefixed(lit string, base int, n int64) string {
	v := new(big.Int)
	v.SetString(lit[2:], base) // その基数の数字だけなので失敗しない
	v.Add(v, big.NewInt(n))
	if v.Sign() < 0 {
		v.SetInt64(0)
	}
	s := v.Text(base)
	last := strings.LastIndexFunc(lit, unicode.IsLetter)
	if unicode.IsUpper(rune(lit[last])) {
		s = strings.ToUpper(s)
	}
	return lit[:2] + padZero(s, len(lit)-2)
}

// padZero は、s の前に 0 を足して、width 文字以上にする。
func padZero(s string, width int) string {
	return strings.Repeat("0", max(width-len(s), 0)) + s
}

// dateLen は、日付の表記（YYYY-MM-DD）の長さである。
const dateLen = len("2006-01-02")

// findDates は、日付（YYYY-MM-DD と YYYY/MM/DD）の候補を返す。
//
// 実在する日付（年は 0001〜9999）だけを候補にする。区切りは 2 か所とも同じ文字で、前後に数字が隣り合うものは候補にしない。
// 前後の数字は、範囲の外の文字でも見る。
//
// 増減するのは、カーソルのある部分（年、月、日）である。区切りの上では、その右の部分にする（カーソルの下に無ければ右を選ぶ、という
// 対象の選び方に合わせた）。カーソルが日付の手前にあるときと、カーソルの位置で選ばないとき（IncRange.Cursor が負）は、日を増減する。
//
// req: FR-479
func findDates(r IncRange) iter.Seq[IncTarget] {
	return func(yield func(IncTarget) bool) {
		// 後ろに数字が続かないので、重なる日付は無い。
		for i := nextDate(r, r.From); i < r.To; i = nextDate(r, i+dateLen) {
			y, m, d, _ := parseDate(r.Line[i : i+dateLen])
			sep, part := r.Line[i+4], partDay
			switch at := r.Cursor - i; {
			case at < 0 || at >= 7:
			case at >= 4:
				part = partMonth
			default:
				part = partYear
			}
			t := IncTarget{Start: i, End: i + dateLen, add: func(n int64) (string, int, bool) {
				ny, nm, nd, inRange := addDate(y, m, d, part, n)
				if !inRange {
					return "", 0, false
				}
				return fmt.Sprintf("%04d%c%02d%c%02d", ny, sep, nm, sep, nd), part.end(), true
			}}
			if !yield(t) {
				return
			}
		}
	}
}

// nextDate は、範囲 r の中の、行の位置 i か、その右で始まる最初の日付（findDates の規則）の始まりを返す。無ければ r.To を返す。
func nextDate(r IncRange, i int) int {
	for ; i+dateLen <= r.To; i++ {
		if _, _, _, ok := parseDate(r.Line[i : i+dateLen]); ok && !digitBefore(r.Line, i) && !digitAfter(r.Line, i+dateLen) {
			return i
		}
	}
	return r.To
}

// digitBefore は、行 line の位置 i の直前の文字が数字かを返す。
func digitBefore(line string, i int) bool {
	r, _ := utf8.DecodeLastRuneInString(line[:i])
	return unicode.IsDigit(r)
}

// digitAfter は、行 line の位置 i から始まる文字が数字かを返す。
func digitAfter(line string, i int) bool {
	r, _ := utf8.DecodeRuneInString(line[i:])
	return unicode.IsDigit(r)
}

// datePart は、日付の中の部分である。
type datePart int

const (
	partYear datePart = iota
	partMonth
	partDay
)

// end は、日付の表記の中の、部分の終わりの位置を返す。
func (p datePart) end() int {
	switch p {
	case partYear:
		return 4
	case partMonth:
		return 7
	case partDay:
	}
	return dateLen
}

// parseDate は、長さが dateLen の s が実在する日付なら、年、月、日を返す。
func parseDate(s string) (y, m, d int, ok bool) {
	if s[4] != '-' && s[4] != '/' || s[7] != s[4] {
		return 0, 0, 0, false
	}
	num := func(s string) int {
		n := 0
		for i := range len(s) {
			if !isDigit(s[i]) {
				return 0 // 年、月、日のどれも 0 は実在しないので、下の検査で落ちる
			}
			n = n*10 + int(s[i]-'0')
		}
		return n
	}
	y, m, d = num(s[:4]), num(s[5:7]), num(s[8:])
	return y, m, d, y >= 1 && 1 <= m && m <= 12 && 1 <= d && d <= daysIn(y, m)
}

// daysIn は、y 年 m 月の日数を返す。
func daysIn(y, m int) int { return time.Date(y, time.Month(m)+1, 0, 0, 0, 0, 0, time.UTC).Day() }

// maxDateStep は、日付の増減の量の上限である。0001 年から 9999 年までの日数（約 365 万）より大きい量は、どの部分でも必ず年の範囲を外れる。
const maxDateStep = 4_000_000

// addDate は、日付の部分 part を n だけ増減した日付を返す。日の増減は、月と年をまたぐ。
// 月と年の増減で、その月に無い日になるときは、月の最後の日にする。年が 0001〜9999 に収まらなければ、ok が false である。
func addDate(y, m, d int, part datePart, n int64) (ny, nm, nd int, ok bool) {
	if n > maxDateStep || n < -maxDateStep {
		return 0, 0, 0, false
	}
	switch part {
	case partDay:
		t := time.Date(y, time.Month(m), d+int(n), 0, 0, 0, 0, time.UTC)
		ny, nm, nd = t.Year(), int(t.Month()), t.Day()
	case partMonth, partYear:
		months := y*12 + m - 1
		if part == partYear {
			months += int(n) * 12
		} else {
			months += int(n)
		}
		if months < 12 {
			return 0, 0, 0, false
		}
		ny, nm = months/12, months%12+1
		nd = min(d, daysIn(ny, nm))
	}
	return ny, nm, nd, 1 <= ny && ny <= 9999
}

// IncWords は、増減で切り替える語の組（設定の increment.words。FR-478）を、行の中から探せる形にしたものである。
// 作った後は変わらないので、複数の State で共有してよい。
type IncWords struct {
	// byFirst は、行に現れる表記を、最初のバイトで引く表である。同じバイトの中は、長いものから順に並べる。
	byFirst map[byte][]incWord
}

// incWord は、行に現れたら切り替える表記 1 つである。
type incWord struct {
	text  string
	group []string
	index int
	// form は、置き換える語に当てる、大文字と小文字の形である。nil なら、設定の表記のまま入れる。
	form func(string) string
}

// titleCase は、最初の文字だけを大文字に、残りを小文字にする。
func titleCase(s string) string {
	_, size := utf8.DecodeRuneInString(s)
	return strings.ToUpper(s[:size]) + strings.ToLower(s[size:])
}

// NewIncWords は、語の組 groups から IncWords を作る。各組は 2 つ以上の空でない語で、組の中で重ならず、改行を含まないものとする
// （internal/config が確かめる）。
//
// 行に現れる表記は、設定の表記そのものと、それをすべて大文字、すべて小文字、最初だけ大文字にしたものである。
// 設定の表記に完全に一致するものを、どの組にあっても優先する。同じ表記が複数あれば、先に書いた組を使う。
func NewIncWords(groups [][]string) *IncWords {
	w := &IncWords{byFirst: map[byte][]incWord{}}
	seen := map[string]bool{}
	add := func(e incWord) {
		if e.text == "" || seen[e.text] {
			return
		}
		seen[e.text] = true
		w.byFirst[e.text[0]] = append(w.byFirst[e.text[0]], e)
	}
	forms := []func(string) string{nil, strings.ToUpper, strings.ToLower, titleCase}
	each := func(forms []func(string) string) {
		for _, g := range groups {
			for i, s := range g {
				for _, f := range forms {
					e := incWord{text: s, group: g, index: i, form: f}
					if f != nil {
						e.text = f(s)
					}
					add(e)
				}
			}
		}
	}
	each(forms[:1])
	each(forms[1:])
	for _, es := range w.byFirst {
		slices.SortStableFunc(es, func(a, b incWord) int { return cmp.Compare(len(b.text), len(a.text)) })
	}
	return w
}

// find は、語の候補を返す（incFinder）。
//
// 語の端の文字が、文字、数字、_ のとき、その外側に隣り合う文字も文字、数字、_ なら、候補にしない（is_true の true）。
// 隣り合う文字は、範囲の外の文字でも見る。
//
// req: FR-478
func (w *IncWords) find(r IncRange) iter.Seq[IncTarget] {
	return func(yield func(IncTarget) bool) {
		if len(w.byFirst) == 0 {
			return
		}
		for i := r.From; i < r.To; i++ {
			for _, e := range w.byFirst[r.Line[i]] {
				end := i + len(e.text)
				if !strings.HasPrefix(r.Line[i:r.To], e.text) ||
					wordAfter(e.text, 0) && wordBefore(r.Line, i) || wordBefore(e.text, len(e.text)) && wordAfter(r.Line, end) {
					continue
				}
				t := IncTarget{Start: i, End: end, add: func(n int64) (string, int, bool) {
					s := e.step(n)
					return s, len(s), true
				}}
				if !yield(t) {
					return
				}
			}
		}
	}
}

// step は、語を組の中で n だけ進めた語（負なら戻した語）を返す。組の終わりの次は先頭に戻る。
func (e incWord) step(n int64) string {
	size := int64(len(e.group))
	i := (int64(e.index) + n%size + size) % size
	s := e.group[i]
	if e.form != nil {
		s = e.form(s)
	}
	return s
}
