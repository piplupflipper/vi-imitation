package main

import (
	"io"
	"os"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"
)

// stderrTailLines は、言語サーバーの標準エラー出力のうち、末尾から覚えておく行の数である。
// node の例外や Go の panic は、理由の行の後にスタックが続くので、理由の行（isReasonLine）が残るように多めに持つ。値は仮。
const stderrTailLines = 40

// stderrDetailLines は、再起動の回数の上限に達したメッセージに添える行の数である（stderrDetail）。値は仮。
const stderrDetailLines = 3

// stderrTailLineBytes は、言語サーバーの標準エラー出力の 1 行のうち、覚えておく先頭のバイト数である。
// 超えた分は捨て、行の終わりに "…" を付ける。改行の無い大きな出力でも、覚える量はこの値と行の数の積を超えない。値は仮。
const stderrTailLineBytes = 200

// stderrOut は、言語サーバーの標準エラー出力をそのまま流す先である。拡張機能の標準エラー出力で、本体が記録（--log）に書く。
// テストが大きな出力を go test の出力へ流さないように差し替える。
var stderrOut io.Writer = os.Stderr

// stderrWaitDelay は、言語サーバーのプロセスが終了してから、標準エラー出力のパイプが閉じるのを待つ時間の上限である。
// 言語サーバーが起動した子のプロセスが標準エラー出力を持ち続けていても、この時間でパイプを閉じ、読み取りの goroutine を終わらせる
// （exec.Cmd の WaitDelay）。値は仮。
const stderrWaitDelay = 500 * time.Millisecond

// stderrTail は、言語サーバーの標準エラー出力の末尾の行を覚える io.Writer である（FR-414）。
// 覚えるのは、空でない最後の stderrTailLines 行で、1 行は先頭の stderrTailLineBytes バイトまでにする。
// 進み具合の表示のように "\r" で行の頭へ戻って上書きする出力は、最後に上書きした部分だけを 1 行として扱う。
//
// 受け取った出力は、覚えるのと別に、そのまま out へ流す。out への書き込みの誤りは無視して、読み取りを続ける
// （io.MultiWriter のように誤りで読み取りを止めると、言語サーバーが標準エラー出力への書き込みで止まりうるため）。
//
// Write は exec.Cmd が標準エラー出力を読む goroutine から呼び、tail は言語サーバーの監視の goroutine が Wait の後に呼ぶ。
// Wait は読み取りの goroutine が終わるのを待つので並行には呼ばれないが、守りとして mu で守る。
type stderrTail struct {
	out io.Writer

	mu    sync.Mutex
	lines []string
	// cur は、まだ改行の来ていない行の、覚えている先頭の部分である。over は、cur に入りきらずに捨てた分があることを表す。
	cur  []byte
	over bool
	// cr は、直前のバイトが "\r" だったことを表す。次のバイトが改行でなければ、cur を捨てて行の頭から覚え直す。
	cr bool
}

func (t *stderrTail) Write(p []byte) (int, error) {
	if t.out != nil {
		_, _ = t.out.Write(p)
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	for _, b := range p {
		switch {
		case b == '\n':
			t.cr = false
			t.endLine()
			continue
		case b == '\r':
			t.cr = true
			continue
		case t.cr:
			t.cr = false
			t.cur, t.over = t.cur[:0], false
		}
		if len(t.cur) >= stderrTailLineBytes {
			t.over = true
			continue
		}
		t.cur = append(t.cur, b)
	}
	return len(p), nil
}

// endLine は、t.mu を持った状態で、覚えている途中の行を 1 行として閉じる。中身が空白だけの行は覚えない。
func (t *stderrTail) endLine() {
	s := cleanStderrLine(t.cur, t.over)
	t.cur, t.over = t.cur[:0], false
	if s == "" {
		return
	}
	t.lines = append(t.lines, s)
	if len(t.lines) > stderrTailLines {
		t.lines = t.lines[len(t.lines)-stderrTailLines:]
	}
}

// tail は、覚えている末尾の行を、古い順に返す。改行で終わっていない最後の行も含める。
func (t *stderrTail) tail() []string {
	t.mu.Lock()
	defer t.mu.Unlock()
	out := append([]string(nil), t.lines...)
	if s := cleanStderrLine(t.cur, t.over); s != "" {
		out = append(out, s)
	}
	return out[max(len(out)-stderrTailLines, 0):]
}

// cleanStderrLine は、標準エラー出力の 1 行を、メッセージの行に出せる文字列にする。
// 端末の制御の列（ESC [ で始まる色の指定など）を除き、不正な UTF-8 を U+FFFD に替え、ほかの制御文字を除き（タブは空白にする）、
// 前後の空白を除く。over が true なら、行の終わりに "…" を付ける。
// 1 行の上限で切った位置が UTF-8 の文字の途中なら、切れた文字を U+FFFD にせずに捨てる。
func cleanStderrLine(b []byte, over bool) string {
	if over {
		// 末尾の切れた文字（3 バイト以内）を捨てる。
		for i := 0; i < utf8.UTFMax-1 && len(b) > 0; i++ {
			if r, n := utf8.DecodeLastRune(b); r != utf8.RuneError || n > 1 {
				break
			}
			b = b[:len(b)-1]
		}
	}
	var sb strings.Builder
	for i := 0; i < len(b); {
		if b[i] == 0x1b {
			i = skipEscape(b, i)
			continue
		}
		r, n := utf8.DecodeRune(b[i:])
		i += n
		switch {
		case r == utf8.RuneError && n == 1:
			sb.WriteRune(utf8.RuneError)
		case r == '\t':
			sb.WriteByte(' ')
		case unicode.IsControl(r), isBidiControl(r):
		default:
			sb.WriteRune(r)
		}
	}
	s := strings.TrimSpace(sb.String())
	if s != "" && over {
		s += "…"
	}
	return s
}

// skipEscape は、b[i] の ESC で始まる端末の制御の列を読み飛ばした位置を返す。
// CSI（ESC [ … 終わりの文字 0x40〜0x7e）と OSC（ESC ] … BEL か ESC \）を読み飛ばし、それ以外は ESC と次の 1 バイトを捨てる。
func skipEscape(b []byte, i int) int {
	i++
	if i >= len(b) {
		return i
	}
	switch b[i] {
	case '[':
		for i++; i < len(b); i++ {
			if b[i] >= 0x40 && b[i] <= 0x7e {
				return i + 1
			}
		}
		return i
	case ']':
		for i++; i < len(b); i++ {
			if b[i] == 0x07 {
				return i + 1
			}
			if b[i] == 0x1b && i+1 < len(b) && b[i+1] == '\\' {
				return i + 2
			}
		}
		return i
	}
	return i + 1
}

// isBidiControl は、r が文字の並びの向きを変える制御の文字（U+202A〜U+202E、U+2066〜U+2069）かを返す。
// メッセージの行の後ろの文字の並びが入れ替わって見えないように除く。
func isBidiControl(r rune) bool {
	return (r >= 0x202a && r <= 0x202e) || (r >= 0x2066 && r <= 0x2069)
}

// stderrDetail は、再起動の回数の上限に達したメッセージに添える、言語サーバーの標準エラー出力の末尾である（FR-414）。
// lines は覚えている末尾の行（stderrTail.tail）で、そこから pickStderrLines で選んだ行を " / " で繋いで 1 行にする
// （メッセージの行は 1 行で出すため）。出力が無ければ空である。
func stderrDetail(lines []string) string {
	picked := pickStderrLines(lines)
	if len(picked) == 0 {
		return ""
	}
	return "。標準エラー出力の末尾: " + strings.Join(picked, " / ")
}

// pickStderrLines は、覚えている末尾の行 lines から、メッセージに添える行を選ぶ。
// 理由の行（isReasonLine）のうち最初のものが、末尾の stderrDetailLines-1 行より前にあれば、それを 1 行目に置き、
// 続けて末尾の stderrDetailLines-1 行を置く（node の例外の `Error: …` の後の `at …`、Go の `panic: …` の後のスタック）。
// 最初のものを選ぶのは、例外の後に続く表示（node の例外のオブジェクトの `error: [Circular *1],` など）より、最初に書かれた理由を出すためである。
// 理由の行が無いか、末尾の stderrDetailLines-1 行に含まれるなら、末尾の stderrDetailLines 行（行が少なければその行だけ）を置く。
// 理由の行が覚えている行より前に押し出されていれば、選べない。
func pickStderrLines(lines []string) []string {
	rest := stderrDetailLines - 1
	tail := lines[max(len(lines)-stderrDetailLines, 0):]
	for i := range lines {
		if !isReasonLine(lines[i]) {
			continue
		}
		if i >= len(lines)-rest {
			return tail
		}
		return append([]string{lines[i]}, lines[len(lines)-rest:]...)
	}
	return tail
}

// reasonWords は、理由の行（isReasonLine）が含む語である。大文字と小文字を区別しない。
var reasonWords = []string{"error", "panic", "fatal", "exception"}

// isReasonLine は、標準エラー出力の行が、終了の理由を書いた行らしいかを返す。
// reasonWords のどれかの直後に ":" が続く部分を持てば理由の行とする（`Error:`、`TypeError:`、`panic:`、`fatal error:`、`ValueError:`）。
// 語を含むだけの行は当たらない。スタックの行のファイルの位置（Go の `…/runtime/panic.go:860`）やパス（`/work/panic/main.go:5`）、
// node の `node:internal/errors:405` は、語の直後が ":" でないので外れる。
// 言語や言語サーバーで分けず、語と ":" の並びだけで決める。
func isReasonLine(s string) bool {
	s = strings.ToLower(s)
	for _, w := range reasonWords {
		for rest := s; ; {
			i := strings.Index(rest, w)
			if i < 0 {
				break
			}
			rest = rest[i+len(w):]
			if strings.HasPrefix(rest, ":") {
				return true
			}
		}
	}
	return false
}
