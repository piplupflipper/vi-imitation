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

// 禁止する語は、並べた形をすべて検出し、似た別の形を検出しない。
func TestBannedWordForms(t *testing.T) {
	tests := []struct {
		name   string
		detect []string // 文の中に置くと、その文字列のまま検出する形
		ignore []string // 文の中に置いても検出しない形
	}{
		{"道具", []string{"道具"}, []string{"ツール"}},
		{"効く", []string{"効か", "効き", "効く", "効け", "効こ", "効い"}, []string{"有効か", "無効か", "有効く", "効果", "効率"}},
		{"知る", []string{"知って", "知らな", "知らず", "知らぬ"}, []string{"知らせる", "知らせない", "知りたい", "知る", "知れば", "通知"}},
		{"名乗る", []string{"名乗ら", "名乗り", "名乗る", "名乗れ", "名乗ろ", "名乗っ"}, []string{"名前"}},
		{"視界", []string{"視界"}, []string{"視覚"}},
		{"覚える", []string{"覚え"}, []string{"視覚", "感覚"}},
		{"写す", []string{"写さ", "写し", "写す", "写せ", "写そ"}, []string{"描写し", "複写し", "転写し", "描写する", "写真"}},
		{"裁定", []string{"裁定"}, []string{"決定"}},
		{"最初の版", []string{"最初の版は", "最初の版で", "最初の版に"}, []string{"最初の版、", "最初のバージョンは"}},
		{"現時点", []string{"現時点"}, []string{"時点"}},
		{"中黒", []string{"・"}, []string{"、"}},
		{"ダッシュ", []string{"—", "―", "——"}, []string{"-", "–", "ー"}},
		{"予告", []string{"この節では"}, []string{"この節は", "この節で決める"}},
		{"強調", []string{"重要", "不可欠", "非常に", "包括的"}, []string{"重要度", "非常時"}},
		{"今までどおり", []string{"今までどおり", "今まで通り"}, []string{"今までの"}},
		{"issue で足した", []string{"#12 で足し"}, []string{"#12 を足し", "（#12）で足し"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for _, w := range tt.detect {
				if got, want := lintTexts("値の"+w+"の値", false), []string{"1 「" + w + "」"}; !slices.Equal(got, want) {
					t.Errorf("%q: got %q, want %q", w, got, want)
				}
			}
			for _, w := range tt.ignore {
				if got := lintTexts("値の"+w+"の値", false); len(got) > 0 {
					t.Errorf("%q: got %q, want none", w, got)
				}
			}
		})
	}
}

// 「例外は」と「#n で、」は、文の始まりにあるときだけ検出する。
func TestSentenceStart(t *testing.T) {
	for _, w := range []string{"例外は", "#12 で、"} {
		want := []string{"1 「" + w + "」"}
		for _, before := range []string{"", "- ", "  * ", "1. ", "> ", "| ", "| a | ", "開く。", "開く。 ", "開く（"} {
			if got := lintTexts(before+w+"値を返す", false); !slices.Equal(got, want) {
				t.Errorf("%q の後の %q: got %q, want %q", before, w, got, want)
			}
		}
		for _, before := range []string{"捕まえた", "開く、"} {
			if got := lintTexts(before+w+"値を返す", false); len(got) > 0 {
				t.Errorf("%q の後の %q: got %q, want none", before, w, got)
			}
		}
	}
	if got, want := lintTexts("PR #12 で、値を足した。", false), []string{"1 「#12 で、」"}; !slices.Equal(got, want) {
		t.Errorf("PR の番号: got %q, want %q", got, want)
	}
	if got := lintTexts("値を返す（#12）。", false); len(got) > 0 {
		t.Errorf("文末の番号: got %q, want none", got)
	}
}

// 行番号の参照は、地の文では形だけで検出し、バッククォートの中では、コードの全体が参照のときだけ検出する。
func TestLineRefs(t *testing.T) {
	refs := []string{"main.go:12", "main.go:12:3", "main.go:L12", "../internal/editor/events.go:120", "docs/usage.md:3", "Makefile:12", "config.jsonc:2:19"}
	for _, ref := range refs {
		want := []string{"1 " + ref}
		for _, text := range []string{ref + " で断る。", "処理は `" + ref + "` で断る。", "処理は `` " + ref + " `` で断る。"} {
			if got := lintTexts(text, false); !slices.Equal(got, want) {
				t.Errorf("%q: got %q, want %q", text, got, want)
			}
		}
	}

	for _, text := range []string{
		// 2026-12-24 の時点で文書にある、出力と panic の記録の引用
		"`config.jsonc:1:3: filetype はバッファを開くときに決まる設定なので、設定ファイルには書けない`",
		"`config.jsonc:1:31: lineNumber.minWidth は 1 から 20 の整数にする: 0`",
		"`config.jsonc:2:19: fixendofline は true か false にする`",
		"`…/runtime/panic.go:860`",
		"`/work/panic/main.go:5`",
		// ほかの文字を含むコードと、引用と、参照でない形
		"`go run main.go:12`",
		"「`main.go:12`」の形",
		"example.com:8080",
		"`example.com:8080`",
		"ssh://h.example.sh:22/x",
		"localhost:8080",
		"12:30",
		"v1.2:3",
		"main.go: 3 個",
		"`main.go` の 12 行目",
	} {
		if got := lintTexts(text+" を見る。", false); len(got) > 0 {
			t.Errorf("%q: got %q, want none", text, got)
		}
	}
}

// 閉じ忘れたコードブロックと生成する範囲は、始まりの行を報告する。
func TestLintUnclosed(t *testing.T) {
	tests := []struct {
		text string
		want []string
	}{
		{"効く\n```go\n効く\n", []string{"1 「効く」", "2 ```"}},
		{"```go\na\n```\n\n````\n```\n", []string{"5 ````"}},
		{"<!-- generated:x:begin -->\n```\n効く\n", []string{"1 generated の印"}},
		{"```\n効く\n```", nil},
	}
	for _, tt := range tests {
		if got := lintTexts(tt.text, false); !slices.Equal(got, tt.want) {
			t.Errorf("lint(%q) = %q, want %q", tt.text, got, tt.want)
		}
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
		{"コードを挟んだ文字", "知`x`って、裁「x」定する。"},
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

// 規約の文書だけは、表の 1 列目と、書かない語を定める文の括弧の中に、禁止する語を並べてよい。
func TestLintRulesDoc(t *testing.T) {
	for _, text := range []string{"強調を書かない（重要、非常に）。", "比喩（視界に入る）で書かない。"} {
		if got := lintTexts(text, true); len(got) > 0 {
			t.Errorf("lint(%q) = %q, want none", text, got)
		}
	}
	if got, want := lintTexts("値を保持する（起動の後は設定が効く）。", true), []string{"1 「効く」"}; !slices.Equal(got, want) {
		t.Errorf("語の列挙でない括弧: got %q, want %q", got, want)
	}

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
	// 違反が 1 件でも失敗する。絶対パスは -root によらずに開く。
	one := filepath.Join(dir, "one.md")
	if err := os.WriteFile(one, []byte("設定が効く。\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := run([]string{one}, io.Discard); err == nil || !strings.Contains(err.Error(), "one.md:1: 「効く」: ") {
		t.Errorf("one.md: %v", err)
	}
	if err := run([]string{"-root", dir, "none.md"}, io.Discard); err == nil {
		t.Error("無い文書で成功した")
	}
}

// writeDocs は、一時のディレクトリに、scanned と excluded と files のファイルを、違反を 1 件ずつ入れて作り、ディレクトリを返す。
// 拡張子の無い項目は、ディレクトリとして作る。
func writeDocs(t *testing.T, files ...string) string {
	t.Helper()
	root := t.TempDir()
	for _, file := range slices.Concat(scanned, excluded, files) {
		path := filepath.Join(root, file)
		if filepath.Ext(file) == "" {
			if err := os.MkdirAll(path, 0o700); err != nil {
				t.Fatal(err)
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("設定が効く。\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

// 走査するディレクトリに足した Markdown は、一覧を変えなくても検査の対象になる。
func TestTargetsFindNewDocs(t *testing.T) {
	added := []string{"docs/new.md", "docs/a/b/new.md", ".claude/skills/new/SKILL.md"}
	ignored := []string{"other.md", "cmd/x/licenses/LICENSE.md", "docs/new.txt"}
	var skipped []string // 検査しない文書と、検査しないディレクトリの下の文書
	for _, file := range excluded {
		if filepath.Ext(file) == "" {
			file += "/new.md"
		}
		skipped = append(skipped, file)
	}
	root := writeDocs(t, slices.Concat(added, ignored, skipped)...)

	got, err := targets(root)
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(got)
	want := slices.Sorted(slices.Values(append([]string{"AGENTS.md", "CLAUDE.md", "README.md"}, added...)))
	if !slices.Equal(got, want) {
		t.Errorf("targets = %q, want %q", got, want)
	}

	err = run([]string{"-root", root}, io.Discard)
	if err == nil {
		t.Fatal("足した文書の違反を検出しなかった")
	}
	for _, file := range want {
		if !strings.Contains(err.Error(), "\n"+file+":1: 「効く」: ") {
			t.Errorf("エラーに %s の違反が無い: %v", file, err)
		}
	}
	// 検査しない文書も、引数で指定すれば検査する。
	for _, file := range skipped {
		if err := run([]string{"-root", root, file}, io.Discard); err == nil || !strings.Contains(err.Error(), "\n"+file+":1: 「効く」: ") {
			t.Errorf("引数で指定した %s を検査しなかった: %v", file, err)
		}
	}
}

// 検査しない文書とディレクトリか、走査する文書とディレクトリが無ければ、一覧が古いので失敗する。
func TestTargetsStaleList(t *testing.T) {
	for _, file := range slices.Concat(excluded, scanned) {
		root := writeDocs(t)
		if err := os.RemoveAll(filepath.Join(root, file)); err != nil {
			t.Fatal(err)
		}
		if _, err := targets(root); err == nil {
			t.Errorf("%s が無いのに成功した", file)
		}
	}
}

// リポジトリの文書には、検査しない文書がすべてあり、ほかの文書に違反が無い。
func TestRepositoryDocs(t *testing.T) {
	if err := run([]string{"-root", filepath.Join("..", "..")}, io.Discard); err != nil {
		t.Error(err)
	}
}
