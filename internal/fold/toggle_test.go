package fold

import (
	"fmt"
	"strings"
	"testing"
)

// nvimCases は、24 行のバッファで無作為に開閉した後の見え方を、Neovim 0.12.5（foldmethod=manual、foldminlines=0）で取ったものである（2026-12-23）。
// "folds" の行は範囲（両端を含む行の番号。1 から数える）で、すべて開いた状態から始める。ほかの行は、カーソルの行、ビジュアルモードで
// 選んだ終わりの行（0 ならノーマルモード）、回数（0 なら省略）、キー、開閉した後の行（"." は開いた行、"#" は残る行、"-" は隠した行）、
// 誤り（範囲が無ければ E490）である。
const nvimCases = `
folds 2-4 1-4 11-12 9-12 5-12 14-15 16-17 20-23 18-23
21 22 0 zO ........................ ok
9 0 0 zM #---#-------.#-#-#-----. ok
7 0 4 zC #---#-------.#-#-#-----. ok
3 0 0 zO ....#-------.#-#-#-----. ok
14 0 4 zo ....#-------...#-#-----. ok
10 0 0 zc ....#-------...#-#-----. ok
17 0 0 za ....#-------.....#-----. ok
15 19 0 zc ....#-------.#-#-#-----. ok
18 0 0 zo ....#-------.#-#-..#---. ok
16 0 0 za ....#-------.#-....#---. ok
2 0 0 zR ........................ ok
19 0 4 zc .................#-----. ok
folds 5-7 9-11 4-11 3-12 15-16 13-16 1-19 21-23 20-24
18 22 3 zO ........................ ok
9 0 0 zR ........................ ok
1 0 0 zo ........................ ok
5 0 0 zM #------------------#---- ok
24 0 4 zc #------------------#---- ok
10 0 0 zO ...................#---- ok
22 0 0 zO ........................ ok
24 24 4 zC ...................#---- ok
13 0 0 zo ...................#---- ok
1 0 0 zM #------------------#---- ok
folds 7-9 5-9 11-13 3-13 18-19 17-19 15-22 2-24
9 0 0 za ......#--............... ok
23 23 3 zO ......#--............... ok
8 12 0 zc ..#----------........... ok
23 0 0 zM .#---------------------- ok
7 19 2 zo ..#----------.#-------.. ok
11 0 0 zM .#---------------------- ok
18 0 3 zc .#---------------------- ok
17 0 0 zo ..#----------.#-------.. ok
17 0 0 zR ........................ ok
5 0 4 za .#---------------------- ok
folds 2-5 8-9 1-10 18-19 15-20 13-20 21-23
6 0 0 zc #---------.............. ok
16 0 0 zR ........................ ok
22 0 0 za ....................#--. ok
15 16 3 zc ..............#-----#--. ok
21 0 0 zO ..............#-----.... ok
18 0 0 zc ............#-------.... ok
15 0 2 zo ........................ ok
21 0 0 za ....................#--. ok
24 0 0 za ....................#--. E490
folds 3-5 9-11 13-15 18-20 16-20 6-21 22-24
10 22 2 zc .....#---------------#-- ok
3 0 0 zo .....#---------------#-- ok
23 0 0 zo .....#---------------... ok
16 19 0 zo ........#--............. ok
1 0 0 zM ..#--#---------------#-- ok
10 24 0 zo ..#--...#--.#--#----.... ok
1 0 0 zM ..#--#---------------#-- ok
1 0 0 zc ..#--#---------------#-- E490
9 0 2 zo ..#--.......#--#----.#-- ok
17 0 0 zM ..#--#---------------#-- ok
17 0 0 za ..#--...#--.#--#----.#-- ok
`

const caseLines = 24

// mask は、lines 行の見え方を、nvimCases と同じ形で返す。
func mask(t *Table, lines int) string {
	var b strings.Builder
	for l := range lines {
		s, ok := t.ClosedAt(l)
		switch {
		case !ok:
			b.WriteByte('.')
		case s.Start == l:
			b.WriteByte('#')
		default:
			b.WriteByte('-')
		}
	}
	return b.String()
}

// runKey は、キー key を行 line（0 から数える）で実行する。to が 0 以上なら、line から to までを選んだビジュアルモードのキーである。
func runKey(t *Table, key string, line, to, count int) (found bool) {
	if to >= 0 {
		return t.Range(line, to, key[1] == 'o' || key[1] == 'O', key[1] == 'O' || key[1] == 'C')
	}
	switch key {
	case "za":
		return t.Toggle(line, count)
	case "zo":
		return t.Open(line, count)
	case "zc":
		return t.Close(line, count)
	case "zO":
		return t.OpenRecursive(line)
	case "zC":
		return t.CloseRecursive(line)
	case "zM":
		t.CloseAll()
	case "zR":
		t.OpenAll()
	}
	return true
}

// checkNvimCases は、nvimCases の形の cases を実行して比べ、実行したキーの数を返す。
func checkNvimCases(t *testing.T, cases string) int {
	t.Helper()
	var tb *Table
	var folds string
	n := 0
	for _, l := range strings.Split(strings.TrimSpace(cases), "\n") {
		if rest, ok := strings.CutPrefix(l, "folds"); ok {
			folds = rest
			var spans []Span
			for _, f := range strings.Fields(rest) {
				var s Span
				if _, err := fmt.Sscanf(f, "%d-%d", &s.Start, &s.End); err != nil {
					t.Fatal(err)
				}
				s.Start--
				spans = append(spans, s)
			}
			tb = &Table{}
			tb.Set("x", spans, caseLines)
			continue
		}
		var line, to, count int
		var key, want, e string
		if _, err := fmt.Sscan(l, &line, &to, &count, &key, &want, &e); err != nil {
			t.Fatal(err)
		}
		found := runKey(tb, key, line-1, to-1, count)
		if got := mask(tb, caseLines); got != want || found != (e == "ok") {
			t.Fatalf("folds%s\n%s\n got %s found=%v", folds, l, got, found)
		}
		n++
	}
	return n
}

// 開閉のキーの結果が Neovim 0.12.5 と同じになる。
//
// req: FR-467
func TestToggleVim(t *testing.T) {
	if n := checkNvimCases(t, nvimCases); n < 40 {
		t.Errorf("比べたキーが %d 個しか無い", n)
	}
}

// Reveal は、行を隠している範囲だけを開き、中のほかの範囲は閉じたままにする。
func TestReveal(t *testing.T) {
	tb := &Table{}
	tb.Set("x", []Span{{0, 20}, {2, 6}, {8, 14}, {9, 12}}, 24)
	tb.CloseAll()
	if !tb.Reveal(13) {
		t.Fatal("開かなかった")
	}
	if got, want := mask(tb, 20), "..#---...#--........"; got != want {
		t.Errorf("got %s, want %s", got, want)
	}
	if tb.Reveal(13) {
		t.Error("隠れていない行で開いた")
	}
}
