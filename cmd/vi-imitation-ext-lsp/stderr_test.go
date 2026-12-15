package main

import (
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/piplupflipper/vi-imitation/ext"
)

// TestStderrTail は、標準エラー出力の末尾の行の覚え方（行の数と 1 行の長さの上限、"\r" の上書き、制御文字と不正な UTF-8 の扱い）を確かめる。
//
// req: FR-414
func TestStderrTail(t *testing.T) {
	long := strings.Repeat("x", stderrTailLineBytes+50)
	cut := strings.Repeat("a", stderrTailLineBytes-1) + "日本"
	tests := []struct {
		name   string
		writes []string
		want   []string
	}{
		{"空", nil, nil},
		{"空白だけの行は覚えない", []string{"\n  \n\t\n"}, nil},
		{"末尾の行だけを覚える", []string{numberedLines(1, stderrTailLines+5)}, strings.Fields(numberedLines(6, stderrTailLines+5))},
		{"改行で終わらない最後の行", []string{numberedLines(1, stderrTailLines) + "last"}, append(strings.Fields(numberedLines(2, stderrTailLines)), "last")},
		{"書き込みをまたぐ行", []string{"ab", "c\nd", "e"}, []string{"abc", "de"}},
		{"CRLF", []string{"one\r", "\ntwo\r\n"}, []string{"one", "two"}},
		{"\\r の上書きは最後の部分", []string{"10%\r50%\rdone\n"}, []string{"done"}},
		{"長い行は先頭だけ", []string{long + "\nnext\n"}, []string{strings.Repeat("x", stderrTailLineBytes) + "…", "next"}},
		{"切った位置が文字の途中", []string{cut + "\n"}, []string{strings.Repeat("a", stderrTailLineBytes-1) + "…"}},
		{"色の指定と制御文字", []string{"\x1b[31merror:\x1b[0m bad\x07 \x1b]0;title\x07value\x00\tx\n"}, []string{"error: bad value x"}},
		{"不正な UTF-8", []string{"a\xffb\xc3\n"}, []string{"a�b�"}},
		{"向きを変える文字", []string{"a" + string(rune(0x202e)) + "b" + string(rune(0x2066)) + "c\n"}, []string{"abc"}},
		{"C1 の制御文字", []string{"a\u009bb\n"}, []string{"ab"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var out strings.Builder
			tail := &stderrTail{out: &out}
			for _, w := range tc.writes {
				if n, err := tail.Write([]byte(w)); n != len(w) || err != nil {
					t.Fatalf("Write = %d, %v", n, err)
				}
			}
			if got := tail.tail(); !slices.Equal(got, tc.want) {
				t.Errorf("tail = %q, want %q", got, tc.want)
			}
			if got := out.String(); got != strings.Join(tc.writes, "") {
				t.Errorf("out = %q, want the input as is", got)
			}
		})
	}
}

// numberedLines は、from から to までの番号を 1 行ずつ書いた文字列を返す。
func numberedLines(from, to int) string {
	var sb strings.Builder
	for i := from; i <= to; i++ {
		sb.WriteString(strconv.Itoa(i) + "\n")
	}
	return sb.String()
}

// goRecovered は、Go（1.26.3）で recover した後に panic し直したプログラムの標準エラー出力の形である（パスは書き換えた）。
// スタックに runtime/panic.go の行が入る。
const goRecovered = `panic: first [recovered]
	panic: handler failed: first

goroutine 1 [running]:
main.run.func1()
	/work/rr/main.go:9 +0x66
panic({0x4ad2a0?, 0x57e400?})
	/usr/local/go/src/runtime/panic.go:860 +0x13a
main.run()
	/work/rr/main.go:13 +0x45
main.main()
	/work/rr/main.go:16 +0xf
`

// nodeExecFileSync は、node（26.1.0）で child_process.execFileSync が投げて終わったときの標準エラー出力の形である
// （パスは書き換えた）。スタックの後の例外のオブジェクトの表示に、error: [Circular *1], の行がある。
const nodeExecFileSync = `node:child_process:964
    throw err;
    ^

Error: Command failed: /bin/false
    at genericNodeError (node:internal/errors:983:15)
    at wrappedFn (node:internal/errors:537:14)
    at checkExecSyncError (node:child_process:891:11)
    at Object.execFileSync (node:child_process:927:15)
    at Object.<anonymous> (/work/exec.js:1:26) {
  status: 1,
  signal: null,
  output: [ null, <Buffer >, <Buffer > ],
  pid: 4242,
  stdout: <Buffer >,
  stderr: <Buffer >,
  error: [Circular *1]
}

Node.js v26.1.0
`

// TestPickStderrLines は、上限のメッセージに添える行の選び方（理由の行を 1 行目に置くか、末尾の 3 行か）を確かめる。
//
// req: FR-414
func TestPickStderrLines(t *testing.T) {
	var node []string
	node = append(node, "/srv/x.js:1", "Error: Cannot find module 'x'")
	for i := range 10 {
		node = append(node, "    at Module._resolveFilename (node:internal/modules/cjs/loader:"+strconv.Itoa(i)+")")
	}
	node = append(node, "", "Node.js v26.1.0")
	var panicOut []string
	panicOut = append(panicOut, "panic: boom", "")
	for i := range 4 {
		panicOut = append(panicOut, "main.f"+strconv.Itoa(i)+"()", "\t/src/main.go:"+strconv.Itoa(i)+" +0x1d")
	}
	tests := []struct {
		name   string
		output string
		want   []string
	}{
		{"node の例外", strings.Join(node, "\n") + "\n", []string{
			"Error: Cannot find module 'x'",
			"at Module._resolveFilename (node:internal/modules/cjs/loader:9)",
			"Node.js v26.1.0",
		}},
		{"Go の panic", strings.Join(panicOut, "\n") + "\n", []string{"panic: boom", "main.f3()", "/src/main.go:3 +0x1d"}},
		{"理由の行だけ", "gopls: unknown flag: -x\n", []string{"gopls: unknown flag: -x"}},
		{"Python の Traceback", "Traceback (most recent call last):\n  File \"a.py\", line 3, in <module>\n    main()\n" +
			"  File \"a.py\", line 2, in main\n    raise ValueError(\"bad\")\nValueError: bad\n", []string{
			"File \"a.py\", line 2, in main", "raise ValueError(\"bad\")", "ValueError: bad",
		}},
		{"Go の recover の後の panic", goRecovered, []string{"panic: first [recovered]", "main.main()", "/work/rr/main.go:16 +0xf"}},
		{"パスに語を含む Go のスタック", "panic: assignment to entry in nil map\n\ngoroutine 1 [running]:\nmain.f()\n\t/work/panic/main.go:5 +0x1d\n" +
			"main.g()\n\t/work/error/main.go:9 +0x1d\nmain.main()\n\t/work/panic-error/main.go:12 +0x1d\n", []string{
			"panic: assignment to entry in nil map", "main.main()", "/work/panic-error/main.go:12 +0x1d",
		}},
		{"node の execFileSync", nodeExecFileSync, []string{"Error: Command failed: /bin/false", "}", "Node.js v26.1.0"}},
		{"語を含むだけの行は当たらない", "fatal\npanic.go:1\nerrors happen\nnode:internal/errors:405\n1\n2\n", []string{"node:internal/errors:405", "1", "2"}},
		{"fatal error:", "fatal error: all goroutines are asleep - deadlock!\n\ngoroutine 1 [chan receive]:\nmain.main()\n\t/work/main.go:4 +0x2d\n", []string{
			"fatal error: all goroutines are asleep - deadlock!", "main.main()", "/work/main.go:4 +0x2d",
		}},
		{"理由の行が末尾の 2 行の中", "a\nb\nfatal: c\nd\n", []string{"b", "fatal: c", "d"}},
		{"大文字と小文字を区別しない", "EXCEPTION: here\n1\n2\n3\n", []string{"EXCEPTION: here", "2", "3"}},
		{"最初の理由の行", "error: first\nerror: second\n1\n2\n3\n", []string{"error: first", "2", "3"}},
		{"2 行だけ", "x\nError: y\n", []string{"x", "Error: y"}},
		{"理由の行が無い", "1\n2\n3\n4\n", []string{"2", "3", "4"}},
		{"理由の行が押し出された", "panic: gone\n" + numberedLines(1, stderrTailLines), strings.Fields(numberedLines(stderrTailLines-2, stderrTailLines))},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			tail := &stderrTail{}
			_, _ = tail.Write([]byte(tc.output))
			if got := pickStderrLines(tail.tail()); !slices.Equal(got, tc.want) {
				t.Errorf("picked = %q, want %q", got, tc.want)
			}
		})
	}
}

// TestStderrTailBounded は、改行の無い大きな出力と、多くの行の出力でも、覚える量が上限を超えないことを確かめる。
//
// req: FR-414
func TestStderrTailBounded(t *testing.T) {
	tail := &stderrTail{}
	chunk := []byte(strings.Repeat("y", 64*1024))
	for range 64 {
		_, _ = tail.Write(chunk)
	}
	if n := len(tail.cur); n > stderrTailLineBytes {
		t.Errorf("partial line holds %d bytes, want <= %d", n, stderrTailLineBytes)
	}
	for i := range 10000 {
		_, _ = tail.Write([]byte("line " + strconv.Itoa(i) + "\n"))
	}
	got := tail.tail()
	if len(got) != stderrTailLines {
		t.Fatalf("tail has %d lines, want %d", len(got), stderrTailLines)
	}
	for _, l := range got {
		if len(l) > stderrTailLineBytes+len("…") || !utf8.ValidString(l) {
			t.Errorf("line %q is too long or invalid", l)
		}
	}
	if got[len(got)-1] != "line 9999" {
		t.Errorf("last line = %q", got[len(got)-1])
	}
}

// TestServerCrashStderr は、再起動の回数の上限に達したメッセージに、最後に終了した回の標準エラー出力の末尾を添えること、
// 出力が無ければ今までの文言のままであることを確かめる。
//
// req: FR-414
func TestServerCrashStderr(t *testing.T) {
	const base = "言語サーバー fakels が終了した。再起動の回数の上限（0 回）に達したので、もう起動しない"
	t.Run("出力あり", func(t *testing.T) {
		h := startHost(t, hostOptions{maxRestarts: 0, args: []string{
			"-crash-stderr", `starting\nfatal: \x1b[31mbad\x1b[0m config\x07 \xff\n`,
		}})
		h.open(1, "a.go", "a")
		h.diagnosticsAt(1, 1)
		h.change(1, edit(0, 0, 0, 0, "CRASH "))
		m := receive(t, h.msgs, "message/show")
		want := base + "。標準エラー出力の末尾: starting / fatal: bad config �"
		if m.Level != ext.MessageError || m.Text != want {
			t.Errorf("message = %+v, want %q", m, want)
		}
	})
	t.Run("理由の行の後にスタック", func(t *testing.T) {
		h := startHost(t, hostOptions{maxRestarts: 0, args: []string{
			"-crash-stderr", `Error: Cannot find module 'x'\n` + strings.Repeat(`    at f (a.js:1)\n`, 10) + `\nNode.js v26.1.0\n`,
		}})
		h.open(1, "a.go", "a")
		h.diagnosticsAt(1, 1)
		h.change(1, edit(0, 0, 0, 0, "CRASH "))
		m := receive(t, h.msgs, "message/show")
		want := base + "。標準エラー出力の末尾: Error: Cannot find module 'x' / at f (a.js:1) / Node.js v26.1.0"
		if m.Text != want {
			t.Errorf("message = %q, want %q", m.Text, want)
		}
	})
	t.Run("大きな出力", func(t *testing.T) {
		discardStderr(t)
		h := startHost(t, hostOptions{maxRestarts: 0, args: []string{
			"-crash-stderr", strings.Repeat("z", 1000) + `\n`, "-crash-stderr-repeat", "2000",
		}})
		h.open(1, "a.go", "a")
		h.diagnosticsAt(1, 1)
		h.change(1, edit(0, 0, 0, 0, "CRASH "))
		m := receive(t, h.msgs, "message/show")
		line := strings.Repeat("z", stderrTailLineBytes) + "…"
		want := base + "。標準エラー出力の末尾: " + strings.Join([]string{line, line, line}, " / ")
		if m.Text != want {
			t.Errorf("message = %q, want %q", m.Text, want)
		}
	})
	t.Run("出力なし", func(t *testing.T) {
		h := startHost(t, hostOptions{maxRestarts: 0})
		h.open(1, "a.go", "a")
		h.diagnosticsAt(1, 1)
		// 稼働中は標準エラー出力を読む goroutine があり、終了を扱った後は無い（countStderrReaders が数えられていることも確かめる）。
		running := countStderrReaders()
		if running == 0 {
			t.Fatal("no goroutine copying stderr while the language server is running")
		}
		h.change(1, edit(0, 0, 0, 0, "CRASH "))
		if m := receive(t, h.msgs, "message/show"); m.Text != base {
			t.Errorf("message = %q, want %q", m.Text, base)
		}
		if n := countStderrReaders(); n >= running {
			t.Errorf("goroutines copying stderr: %d after the exit, %d before", n, running)
		}
	})
}

// discardStderr は、テストの間、言語サーバーの標準エラー出力を go test の出力へ流さないようにする。
// startHost より前に呼ぶ（Cleanup は後に登録したものから動くので、拡張機能を止めた後に戻す）。
func discardStderr(t *testing.T) {
	t.Helper()
	old := stderrOut
	stderrOut = io.Discard
	t.Cleanup(func() { stderrOut = old })
}

// TestServerCrashStderrLastRun は、再起動を挟んで上限に達したとき、上限のメッセージに添えるのが、最後に終了した回の
// 標準エラー出力の末尾だけであること（前の回の出力が混ざらないこと）を確かめる。
//
// req: FR-414
func TestServerCrashStderrLastRun(t *testing.T) {
	count := filepath.Join(t.TempDir(), "crashes")
	h := startHost(t, hostOptions{maxRestarts: 1, args: []string{"-crash-stderr", `run %n\n`, "-crash-count", count}})
	h.open(1, "a.go", "a")
	h.diagnosticsAt(1, 1)
	h.change(1, edit(0, 0, 0, 0, "CRASH "))
	v := h.vers[1]
	h.diagnosticsAt(1, v) // 終了で消した診断
	if m := receive(t, h.msgs, "message/show"); m.Level != ext.MessageWarning || strings.Contains(m.Text, "標準エラー出力") {
		t.Errorf("first exit: message = %+v", m)
	}
	h.diagnosticsAt(1, v) // 再起動した言語サーバーの診断
	h.change(1, edit(0, 0, 0, 0, "CRASH "))
	m := receive(t, h.msgs, "message/show")
	if !strings.HasSuffix(m.Text, "もう起動しない。標準エラー出力の末尾: run 2") {
		t.Errorf("second exit: message = %q, want only the output of the second run", m.Text)
	}
}

// TestServerStderrHeldByChild は、言語サーバーが起動した子のプロセスが標準エラー出力を持ち続けていても、
// 言語サーバーの終了から stderrWaitDelay ほどで終了を扱い、上限のメッセージに理由の行を添えることを確かめる。
// 標準エラー出力を読む goroutine が、終了の扱いの後に残らないことも確かめる。
//
// req: FR-414
func TestServerStderrHeldByChild(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses a shell script")
	}
	dir := t.TempDir()
	pidFile := filepath.Join(dir, "child.pid")
	script := filepath.Join(dir, "server.sh")
	body := "#!/bin/sh\nsleep 30 &\necho $! > " + strconv.Quote(pidFile) + "\necho 'error: no such option' >&2\nexit 2\n"
	if err := os.WriteFile(script, []byte(body), 0o700); err != nil { //nolint:gosec // テストの言語サーバーの代役のスクリプトである
		t.Fatal(err)
	}
	t.Cleanup(func() {
		b, err := os.ReadFile(pidFile)
		if err != nil {
			return
		}
		if pid, err := strconv.Atoi(strings.TrimSpace(string(b))); err == nil {
			if p, err := os.FindProcess(pid); err == nil {
				_ = p.Kill()
			}
		}
	})
	h := startHost(t, hostOptions{maxRestarts: 0, extra: map[string]any{"command": script}})
	before := countStderrReaders()
	start := time.Now()
	h.open(1, "a.go", "a")
	m := receive(t, h.msgs, "message/show")
	if !strings.HasSuffix(m.Text, "。標準エラー出力の末尾: error: no such option") {
		t.Errorf("message = %q", m.Text)
	}
	if d := time.Since(start); d > stderrWaitDelay+5*time.Second {
		t.Errorf("took %v", d)
	}
	deadline := time.Now().Add(5 * time.Second)
	for countStderrReaders() > before {
		if time.Now().After(deadline) {
			t.Fatalf("the goroutine copying stderr remains: %d > %d", countStderrReaders(), before)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// countStderrReaders は、exec.Cmd が子のプロセスの出力をコピーしている goroutine（stderrTail への書き込みを含む）の数を返す。
func countStderrReaders() int {
	buf := make([]byte, 1<<20)
	buf = buf[:runtime.Stack(buf, true)]
	n := 0
	for g := range strings.SplitSeq(string(buf), "\n\n") {
		if strings.Contains(g, "os/exec.(*Cmd).writerDescriptor") {
			n++
		}
	}
	return n
}
