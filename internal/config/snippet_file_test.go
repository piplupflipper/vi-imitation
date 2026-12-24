//go:build unix

package config

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

// 普通のファイルでない path、大きすぎるファイル、入れ子の深すぎるファイルは、読まずに誤りとして知らせ、残りのファイルは使う。
// symlink は、先が普通のファイルなら読む。
//
// req: FR-492
func TestLoadSnippetsUnusualFiles(t *testing.T) {
	dir := t.TempDir()
	write := func(name, text string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	const ok = `{"a": {"prefix": "a", "body": "A"}}`
	good := write("good.json", ok)
	link := filepath.Join(dir, "link.json")
	fifo := filepath.Join(dir, "fifo.json")
	fifoLink := filepath.Join(dir, "fifolink.json")
	for _, err := range []error{os.Symlink(good, link), syscall.Mkfifo(fifo, 0o600), os.Symlink(fifo, fifoLink)} {
		if err != nil {
			t.Fatal(err)
		}
	}
	for _, tt := range []struct {
		name, path string
		line, col  int
		msg        string // 空なら読める
	}{
		{"symlink", link, 0, 0, ""},
		{"名前付きパイプ", fifo, 0, 0, "普通のファイルでない"},
		{"名前付きパイプへの symlink", fifoLink, 0, 0, "普通のファイルでない"},
		{"デバイス", os.DevNull, 0, 0, "普通のファイルでない"},
		{"ディレクトリ", dir, 0, 0, "普通のファイルでない"},
		{"上限ちょうど", write("max.json", ok+strings.Repeat(" ", maxSnippetFile-len(ok))), 0, 0, ""},
		{"上限を超える", write("big.json", ok+"\n"+strings.Repeat(" ", maxSnippetFile)), 2, maxSnippetFile - len(ok), "大きすぎる"},
		{"300 万個の括弧", write("deep.json", strings.Repeat("[", 3_000_000)), 1, maxSnippetFile + 1, "大きすぎる"},
		{"上限の大きさの括弧", write("deep2.json", "{\n"+strings.Repeat("[", maxSnippetFile-2)), 2, maxSnippetNest, "深すぎる"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			files, problems, _ := LoadSnippets([]SnippetSource{
				{Path: tt.path, FileTypes: []string{"x"}}, {Path: good, FileTypes: []string{"y"}},
			})
			if n := len(files); n == 0 || files[n-1].Source.Path != good {
				t.Fatalf("残りのファイルを使っていない: %+v", files)
			}
			if tt.msg == "" {
				if len(files) != 2 || len(problems) != 0 {
					t.Errorf("読めない: %v", problems)
				}
				return
			}
			var e *Error
			if len(files) != 1 || len(problems) != 1 || !errors.As(problems[0], &e) || !strings.Contains(e.Msg, tt.msg) ||
				e.Line != tt.line || e.Column != tt.col {
				t.Errorf("problems = %v, want %d:%d に %q", problems, tt.line, tt.col, tt.msg)
			}
		})
	}
}

// 入れ子の深さは、文字列とコメントの中の括弧を数えない。
//
// req: FR-492
func TestTooDeep(t *testing.T) {
	for _, tt := range []struct {
		src  string
		want int
	}{
		{`[[1]]`, -1},
		{`[[[1]]]`, 2},
		{`[[],[],{"a":1}]`, -1},
		{`["[[[", "\"[[[", "\\", []]`, -1},
		{"[ // [[[\n [ /* [[[ */ ] ]", -1},
		{"[ /*/ [[[ */ [ [", 15},
		{`["`, -1},
		{`["\`, -1},
		{`[ /* [[[`, -1},
		{`[ // [[[`, -1},
		{"[ // x\n[[", 8},
	} {
		if got := tooDeep([]byte(tt.src), 2); got != tt.want {
			t.Errorf("tooDeep(%q) = %d, want %d", tt.src, got, tt.want)
		}
	}
}
