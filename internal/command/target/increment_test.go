package target

import (
	"math/big"
	"math/rand/v2"
	"strings"
	"testing"
	"time"
)

// add は、行 line のカーソル cursor から選んだ対象を n だけ増減した行を返す。対象が無いか増減できなければ、ok が false である。
func add(line string, cursor int, words *IncWords, n int64) (string, bool) {
	t, ok := FindIncrement(IncRange{Line: line, To: len(line), Cursor: cursor}, words)
	if !ok {
		return line, false
	}
	text, _, ok := t.Add(n)
	if !ok {
		return line, false
	}
	return line[:t.Start] + text + line[t.End:], true
}

// 10 進、0x、0b、0o の数値を、桁数によらず正しく増減する。先頭が 0 の数値と、0x などは、桁数を保つ。
//
// req: FR-477
func TestIncrementArithmetic(t *testing.T) {
	rng := rand.New(rand.NewPCG(1, 813)) //nolint:gosec // テストの入力を作るだけで、暗号には使わない
	for range 5000 {
		base := []int{2, 8, 10, 16}[rng.IntN(4)]
		digits := make([]byte, 1+rng.IntN(30))
		for i := range digits {
			digits[i] = "0123456789abcdef"[rng.IntN(base)]
		}
		prefix := map[int]string{2: "0b", 8: "0o", 10: "", 16: "0x"}[base]
		neg := base == 10 && rng.IntN(2) == 0
		n := rng.Int64N(2_000_000_000) - 1_000_000_000
		v, _ := new(big.Int).SetString(string(digits), base)
		if neg {
			prefix = "-"
			v.Neg(v)
		}
		v.Add(v, big.NewInt(n))
		if base != 10 && v.Sign() < 0 {
			v.SetInt64(0)
		}
		want := new(big.Int).Abs(v).Text(base)
		if base != 10 || digits[0] == '0' {
			want = strings.Repeat("0", max(len(digits)-len(want), 0)) + want
		}
		switch {
		case base != 10:
			want = prefix + want
		case v.Sign() < 0:
			want = "-" + want
		}
		in := prefix + string(digits)
		if got, ok := add("a "+in+" b", 0, nil, n); !ok || got != "a "+want+" b" {
			t.Fatalf("%s + %d = %q %v, want %q", in, n, got, ok, want)
		}
	}
}

// 日付の日の増減は、暦のとおりに月と年をまたぐ。月と年の増減で無い日になれば、月の最後の日にする。
//
// req: FR-479
func TestIncrementDateArithmetic(t *testing.T) {
	const layout = "2006-01-02"
	rng := rand.New(rand.NewPCG(2, 813)) //nolint:gosec // テストの入力を作るだけで、暗号には使わない
	for range 5000 {
		day := time.Date(1+rng.IntN(9999), time.Month(1+rng.IntN(12)), 1+rng.IntN(28), 0, 0, 0, 0, time.UTC).AddDate(0, 0, rng.IntN(4))
		if day.Year() > 9999 {
			continue
		}
		in, n := day.Format(layout), rng.IntN(1200)-600
		check := func(cursor int, want time.Time) {
			t.Helper()
			got, ok := add(in, cursor, nil, int64(n))
			if inYears := want.Year() >= 1 && want.Year() <= 9999; ok != inYears || ok && got != want.Format(layout) {
				t.Fatalf("%s の %d 文字目 %+d = %s %v, want %s", in, cursor, n, got, ok, want.Format(layout))
			}
		}
		check(8, day.AddDate(0, 0, n))
		// 月の初めの日で数えてから、日をその月の日数に丸める。
		first := day.AddDate(0, 0, 1-day.Day())
		for cursor, m := range map[int]time.Time{5: first.AddDate(0, n, 0), 0: first.AddDate(n, 0, 0)} {
			check(cursor, m.AddDate(0, 0, min(day.Day(), m.AddDate(0, 1, -1).Day())-1))
		}
	}
}

// 長い行の終わりの近くの対象も、大きい回数も、長い数値も、行の長さに比例する手間で求まる。止まらずに終わることだけを確かめる。
//
// req: FR-477, FR-478
func TestIncrementLongLine(t *testing.T) {
	words := NewIncWords([][]string{{"true", "false"}, {"on", "off"}})
	const n = 1 << 20
	pad := strings.Repeat("is_true -x- ", n/12)
	if got, ok := add(pad+"true", 0, words, 999_999_999); !ok || got != pad+"false" {
		t.Errorf("長い行の終わりの語: ok = %v", ok)
	}
	nines := strings.Repeat("9", n/16)
	if got, ok := add(nines, 0, words, 1); !ok || got != "1"+strings.Repeat("0", n/16) {
		t.Errorf("長い数値: ok = %v", ok)
	}
}
