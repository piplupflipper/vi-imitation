package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// 分けたファイルは名前の順に入口の後ろへつなぎ、相対のリンクは入口のディレクトリから辿れる形になる。
func TestReadRequirements(t *testing.T) {
	dir := t.TempDir()
	write := func(rel, text string) {
		t.Helper()
		p := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("req.md", "# 入口")
	write("req/02-b.md", "| FR-02 | [使い方](../usage.md)と[節](#a)と[外](https://example.com/x) |\n")
	write("req/01-a.md", "| FR-01 | [隣](02-b.md#b)と `](url)` |")
	write("req/note.txt", "| FR-99 | 読まない |\n")
	write("usage.md", "")

	got, err := readRequirements(filepath.Join(dir, "req.md"))
	if err != nil {
		t.Fatal(err)
	}
	want := strings.Join([]string{
		"# 入口",
		"| FR-01 | [隣](req/02-b.md#b)と `](url)` |",
		"| FR-02 | [使い方](usage.md)と[節](req/02-b.md#a)と[外](https://example.com/x) |",
		"",
	}, "\n")
	if string(got) != want {
		t.Errorf("readRequirements:\n got %q\nwant %q", got, want)
	}

	// ディレクトリが無ければ、入口だけを読む。
	write("single.md", "| FR-03 | x |\n")
	got, err = readRequirements(filepath.Join(dir, "single.md"))
	if err != nil || string(got) != "| FR-03 | x |\n" {
		t.Errorf("readRequirements(single) = %q, %v", got, err)
	}
}
