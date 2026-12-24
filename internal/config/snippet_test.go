package config

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/piplupflipper/vi-imitation/internal/snippet"
)

// snippets は、ファイルのパスとファイルの種類の列として読み、誤りのある項目を位置付きで知らせて除く。
//
// req: FR-492, FR-493
func TestParseSnippetSources(t *testing.T) {
	t.Setenv("HOME", "/home/u")
	cfg, errs := Parse("config.jsonc", []byte(`{"snippets": [
  { "path": "~/s/html.json", "fileTypes": ["html"] },
  { "path": "/s/html.json", "fileTypes": ["markdown", "mdx"], "requireAngleBracket": true, },
  { "path": "s/html.json", "fileTypes": ["html"] },
  { "fileTypes": ["html"] },
  { "path": "/s/a.json" },
  { "path": "/s/a.json", "fileTypes": [] },
  { "path": "/s/a.json", "fileTypes": ["html", ""] },
  { "path": "/s/a.json", "fileTypes": ["html"], "filetype": "x" },
  { "path": "/s/a.json", "fileTypes": ["html"], "requireAngleBracket": 1 },
  "/s/a.json"
]}`))
	want := []SnippetSource{
		{Path: "/home/u/s/html.json", FileTypes: []string{"html"}},
		{Path: "/s/html.json", FileTypes: []string{"markdown", "mdx"}, RequireAngleBracket: true},
	}
	if !reflect.DeepEqual(cfg.Snippets, want) {
		t.Errorf("Snippets = %+v", cfg.Snippets)
	}
	wantErrors(t, errs, []struct {
		line, col int
		msg       string
	}{
		{4, 13, "絶対パスか ~/ で始まるパス"},
		{5, 3, "path が無い"},
		{6, 3, "fileTypes が無い"},
		{7, 39, "fileTypes が空"},
		{8, 48, "名前が空"},
		{9, 49, "未知の項目 filetype"},
		{10, 72, "true か false"},
		{11, 3, "オブジェクトにする"},
	})
}

// スニペットの JSON ファイルを書いた順に読む。形の合わないものは位置付きの誤りにして除き、変数を使うものと prefix の無いものは
// 誤りにせずに除く。読めないファイルがあっても、残りのファイルは使う。
//
// req: FR-492
func TestLoadSnippets(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "a.json")
	src := `{
  // コメントと末尾のカンマを許す
  "z": { "prefix": "z", "body": "<z>$1</z>", "description": "Z" },
  "a": { "prefix": ["a", "", "aa"], "body": ["<a>", "\t$1", "</a>"], "description": ["one", "two"], "scope": "html" },
  "no body": { "prefix": "x" },
  "empty": { "prefix": "x", "body": [""] },
  "bad body": { "prefix": "x", "body": "${1" },
  "number": { "prefix": "x", "body": 1 },
  "not object": "x",
  "newline": { "prefix": "x\ny", "body": "x" },
  "variable": { "prefix": "x", "body": "$TM_FILENAME" },
  "no prefix": { "body": "x" },
}`
	if err := os.WriteFile(path, []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
	broken := filepath.Join(dir, "broken.json")
	if err := os.WriteFile(broken, []byte(`{"a": `), 0o600); err != nil {
		t.Fatal(err)
	}
	html := SnippetSource{Path: path, FileTypes: []string{"html"}}
	md := SnippetSource{Path: path, FileTypes: []string{"markdown"}, RequireAngleBracket: true}
	files, problems, skipped := LoadSnippets([]SnippetSource{
		{Path: filepath.Join(dir, "none.json"), FileTypes: []string{"html"}}, html, {Path: broken, FileTypes: []string{"html"}}, md,
	})
	if len(files) != 2 || !reflect.DeepEqual(files[0].Source, html) || !reflect.DeepEqual(files[1].Source, md) {
		t.Fatalf("files = %+v", files)
	}
	for _, f := range files {
		var got []string
		for _, sn := range f.Snippets {
			got = append(got, sn.Name+"/"+strings.Join(sn.Prefixes, ",")+"/"+sn.Description+"/"+sn.Body.Expand(snippet.Layout{}).Text)
		}
		if want := []string{"z/z/Z/<z></z>", "a/a,aa/one\ntwo/<a>\n\t\n</a>"}; !reflect.DeepEqual(got, want) {
			t.Errorf("Snippets = %q, want %q", got, want)
		}
	}
	// 2 つの項目が同じファイルを指していても、誤りは 1 回だけ知らせる。
	var first *Error
	if len(problems) == 0 || !errors.As(problems[0], &first) || !strings.Contains(first.Msg, "読めない") || first.Line != 0 {
		t.Fatalf("problems = %v", problems)
	}
	wantErrors(t, problems[1:], []struct {
		line, col int
		msg       string
	}{
		{5, 3, "body が無い"},
		{6, 37, "body が空"},
		{7, 40, "body を読めない"},
		{8, 38, "文字列か文字列の配列"},
		{9, 17, "オブジェクトにする"},
		{10, 26, "制御文字"},
		{1, 7, "JSONC として読めない"},
	})
	if len(skipped) != 2 || !strings.Contains(skipped[0].Error(), "変数 $TM_FILENAME") || !strings.Contains(skipped[1].Error(), "prefix が無い") {
		t.Errorf("skipped = %v", skipped)
	}
}
