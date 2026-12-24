package main

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// lintTexts は、text の違反を「行番号 検出した文字列」の形で返す。
func lintTexts(text string, rules bool) []string {
	var got []string
	for _, f := range lint(text, rules) {
		got = append(got, fmt.Sprintf("%d %s", f.line, f.text))
	}
	return got
}

// 行番号の参照と禁止する語を、行と、検出した文字列で報告する。
func TestLintDetects(t *testing.T) {
	tests := []struct {
		name string
		text string
		want []string
	}{
		{"パスと行番号", "一行目\ninternal/editor/events.go:120 で断る。", []string{"2 internal/editor/events.go:120"}},
		{"リンクの行番号", "[断る処理](../internal/editor/events.go#L120)で断る。", []string{"1 #L120"}},
		{"外来語", "整形の道具を起動する。", []string{"1 「道具」"}},
		{"効くの活用", "ここでは効かないが、効けば効く。", []string{"1 「効か」", "1 「効け」", "1 「効く」"}},
		{"擬人化", "本体は知らない名前を覚えて、server と名乗る。", []string{"1 「知らな」", "1 「名乗る」", "1 「覚え」"}},
		{"多義語", "写しを写す（裁定）。", []string{"1 「写し」", "1 「写す」", "1 「裁定」"}},
		{"ダッシュ", "ペイン — 画面の区画。", []string{"1 「—」"}},
		{"表のセルの中のダッシュ", "| a | — 無し | 値 ―― |", []string{"1 「—」", "1 「――」"}},
		{"中黒", "右・左", []string{"1 「・」"}},
		{"空虚な強調", "非常に重要である。", []string{"1 「非常に」", "1 「重要」"}},
		{"例外を主語にした文", "例外は `J` である。例外は `K` である。", []string{"1 「例外は」", "1 「例外は」"}},
		{"総括", "まとめると、次のとおりである。", []string{"1 「まとめると」"}},
		{"経緯", "#12 で足した。最初の版は無い。今までどおり動く。現時点で動く。", []string{
			"1 「最初の版は」", "1 「現時点」", "1 「今までどおり」", "1 「#12 で足し」",
		}},
		{"閉じない鉤括弧とバッククォート", "「効く と ` 効く", []string{"1 「効く」", "1 「効く」"}},
		{"コードブロックの後", "```go\n効く\n```\n効く", []string{"4 「効く」"}},
		{"同じ行で閉じるバッククォート 3 つ", "```a```\n効く", []string{"2 「効く」"}},
		{"生成する範囲の後", "<!-- generated:x:begin -->\n効く\n<!-- generated:x:end -->\n効く", []string{"4 「効く」"}},
		{"良い例の行", "- 良い例: 効く", []string{"1 「効く」"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := lintTexts(tt.text, false)
			slices.Sort(got)
			want := slices.Sorted(slices.Values(tt.want))
			if !slices.Equal(got, want) {
				t.Errorf("lint(%q) = %q, want %q", tt.text, got, want)
			}
		})
	}
}

// コード、引用、悪い例、URL、生成する範囲と、禁止する語を含む別の語は検出しない。
func TestLintIgnores(t *testing.T) {
	tests := []struct{ name, text string }{
		{"コードブロック", "```text\nmain.go:12 効く\n```"},
		{"波線のコードブロック", "~~~\n効く\n```\n効く\n~~~"},
		{"長い囲みのコードブロック", "````\n```\n効く\n```\n````"},
		{"箇条書きの中のコードブロック", "- 手順\n  ```sh\n  効く\n  ```"},
		{"インラインのコード", "`config.jsonc:2:19: 効く` と出す。"},
		{"バッククォートを含むコード", "`` a ` 効く `` と書く。"},
		{"引用", "「効く」と「外の「中の」効く」を出す。"},
		{"悪い例", "- 悪い例: 効く（main.go:12）"},
		{"入れ子の悪い例", "  - 悪い例: 効く"},
		{"URL", "https://example.com/a/blob/v1.0.0/main.go#L12 と <https://example.com/b.go:12> を見る。"},
		{"生成する範囲", "<!-- generated:x:begin -->\n効く main.go:12\n<!-- generated:x:end -->"},
		{"有効と無効", "有効か無効かを返す。効果がある。"},
		{"写の付く別の語", "描写し、転写する。写真を出す。"},
		{"文の途中の例外は", "捕まえた例外は、止まった行に出す。"},
		{"重要度", "重要度の順に並べる。"},
		{"動詞のまとめると", "文字をまとめるとき、1 つにまとめると短い。"},
		{"値の無いセル", "| a | — | — |\n| — | b |"},
		{"知らせる", "結果を知らせる。"},
		{"時刻とポート", "12:30 に localhost:8080 へ接続する。"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := lintTexts(tt.text, false); len(got) > 0 {
				t.Errorf("lint(%q) = %q, want none", tt.text, got)
			}
		})
	}
}

// 規約の文書だけは、表の 1 列目と括弧の中に、禁止する語を並べてよい。
func TestLintRulesDoc(t *testing.T) {
	text := "| 裁定 | 仕様の決定 | 決定 |\n擬人化しない（知らない、覚える）。\n表の外では効く。\n| 語 | 裁定 |"
	if got, want := lintTexts(text, true), []string{"3 「効く」", "4 「裁定」"}; !slices.Equal(got, want) {
		t.Errorf("rules: got %q, want %q", got, want)
	}
	if got, want := lintTexts(text, false), []string{"1 「裁定」", "2 「知らな」", "2 「覚え」", "3 「効く」", "4 「裁定」"}; !slices.Equal(got, want) {
		t.Errorf("other: got %q, want %q", got, want)
	}
}

// 違反のある文書では、すべての違反のファイル、行、検出した文字列をエラーに含める。
func TestRunReportsViolations(t *testing.T) {
	dir := t.TempDir()
	for name, text := range map[string]string{
		"ok.md":  "本体は、値を保持する。\n",
		"bad.md": "# 見出し\n\n本体は、値を覚える。\n\nmain.go:12 で保持する。\n",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := run([]string{"-root", dir, "ok.md"}, io.Discard); err != nil {
		t.Errorf("ok.md: %v", err)
	}
	err := run([]string{"-root", dir, "ok.md", "bad.md"}, io.Discard)
	if err == nil {
		t.Fatal("違反のある文書で成功した")
	}
	for _, want := range []string{"2 件", "bad.md:3: 「覚え」: ", "bad.md:5: main.go:12: "} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("エラーに %q が無い: %v", want, err)
		}
	}
	if err := run([]string{"-root", dir, "none.md"}, io.Discard); err == nil {
		t.Error("無い文書で成功した")
	}
}

// 検査の対象の文書はすべてあり、違反が無い。
func TestTargets(t *testing.T) {
	if err := run([]string{"-root", filepath.Join("..", "..")}, io.Discard); err != nil {
		t.Error(err)
	}
}
