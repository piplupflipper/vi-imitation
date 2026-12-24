// Command docslint は、文書が文章の規約（docs/conventions/writing-conventions.md）に従っているかを、機械で判定できる範囲で検査する。
//
// 使い方:
//
//	go run ./cmd/docslint                    # scanned の Markdown のうち、excluded のほかを検査する（make docs-lint）
//	go run ./cmd/docslint docs/usage/*.md    # 引数の文書だけを検査する。excluded の文書も指定できる
//
// 引数の相対パスは、-root のディレクトリから辿る。
//
// 検出するものは、行番号の参照（lineRefRE）と、規約が禁止する語（bannedWords）である。
// コードブロックと生成する範囲の閉じ忘れも報告する。閉じ忘れると、文書の残りを検査しないまま成功するためである。
// 1 件でもあれば、ファイル、行、検出した文字列、直し方を標準エラー出力に出し、終了コード 1 で終わる。
// ファイルを書き換えないので、cmd/reqtrace と cmd/docgen にある -check は無い。
//
// 次の箇所は検査しない。
//
//   - コードブロック
//   - バッククォートで囲んだコード。ただし、全体が「パス:行」か「パス:行:桁」の形のもの（codeRefRE）は、絶対パスのものを除いて、行番号の参照として検出する
//   - 鉤括弧で囲んだ引用
//   - 「悪い例:」で始まる箇条書きの行
//   - URL。ほかのリポジトリのファイルを行番号で指す URL を含む
//   - make docs が生成する範囲（generated の印の間）
//   - 規約の文書が、禁止する語を並べる箇所（ruleWordRE）
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// rulesDoc は、文章の規約の文書の、リポジトリのルートからの相対パスである。
const rulesDoc = "docs/conventions/writing-conventions.md"

// scanned は、引数が無いときに検査する Markdown のファイルと、Markdown を探すディレクトリの、リポジトリのルートからの相対パスである。
// cmd/ の下のライセンスの文書のように、リポジトリの説明でない Markdown があるので、ルートの全体は走査しない。
var scanned = []string{
	"AGENTS.md",
	"CLAUDE.md",
	"README.md",
	".claude/skills",
	"docs",
}

// excluded は、scanned の下にあって、検査しない文書とディレクトリの、リポジトリのルートからの相対パスである。
// ディレクトリを書くと、その下の文書をすべて検査しない。
// 文書かディレクトリが無くなったか名前が変わったら、targets がエラーを返す。
var excluded = []string{
	// 作業の記録なので、規約が、経緯を書いてよいと定めている。
	".claude/skills/dev-cycle/history.md",
	// make progress が、要件の表とコードの注釈から生成する。
	"docs/progress.md",
	// 使い方の文書の本文は、規約に合わせた書き直しが済んでいない（#561）。目次は、本文の見出しをそのまま載せる。
	// 本文を書き直したら、2 つとも消す。
	"docs/usage",
	"docs/usage.md",
}

// bannedWord は、規約が禁止する語の 1 つである。
type bannedWord struct {
	// re は、語に一致する正規表現である。丸括弧の組があれば、組に一致した部分を語として報告する。
	re *regexp.Regexp
	// fix は、直し方である。
	fix string
}

// sentenceStart は、文の始まり（行、箇条書きの項目、表のセル、括弧の中の始めと、句点の後）に一致する正規表現である。
const sentenceStart = `(?:^[\s>]*(?:[-*+]\s+|[0-9]+\.\s+)?|[。（|]\s*)`

// bannedWords は、規約が禁止する語のうち、前後の文を読まずに違反と判定できるものである。
// 「版」「口」「層」「打つ」のように、使ってよい用法のある語は入れない。
var bannedWords = []bannedWord{
	// 「外来語と技術語」
	{regexp.MustCompile(`道具`), "「ツール」と書く"},
	// 「関係の書き方」。「有効か」と「無効か」は除く。
	{regexp.MustCompile(`(?:^|[^有無])(効[かきくけこい])`), "何が何をどう変えるかを書く"},
	// 「機械の動作の書き方」。「知る」と「知れ」は、人を主語にした「知りたい」「知る方法」の用法があるので入れない。
	{regexp.MustCompile(`知って|知ら[なずぬ]`), "何を入力に取り、どの条件で何をするかを書く"},
	{regexp.MustCompile(`名乗[らりるれろっ]`), "宣言する、登録するなど、動作を表す動詞で書く"},
	{regexp.MustCompile(`視界`), "読み取る、検索する、表示するなど、動作を表す動詞で書く"},
	// 「多義語の言い換え」の表のうち、どの用法でも言い換える語。「描写」「複写」「転写」は除く。
	{regexp.MustCompile(`覚え`), "「保持する」か「記録する」と書く"},
	{regexp.MustCompile(`(?:^|[^描複転])(写[さしすせそ])`), "「コピーする」「複製」「抜粋」「対応付ける」など、用法に合う語で書く"},
	{regexp.MustCompile(`裁定`), "「決定」と書く"},
	{regexp.MustCompile(`最初の版[はでに]`), "現在の動作だけを書く"},
	// 「出典と日付と推測」
	{regexp.MustCompile(`現時点`), "絶対日付（YYYY-MM-DD）で書く"},
	// 「一文の形」。表のセルに 1 つだけ置いたダッシュは、値が無いことを表すので除く。
	{regexp.MustCompile(`[^\s|—―]\s*([—―]+)|([—―]+)\s*[^\s|—―]`), "読点か括弧を使うか、文を分ける"},
	{regexp.MustCompile(`・`), "読点で並べる"},
	// 「段落の組み立て」。「捕まえた例外は」のように文の途中にあるものは、デバッグの対象の例外を指すので除く。
	{regexp.MustCompile(sentenceStart + `(例外は)`), "例外になる対象を主語にする"},
	// 「中身の無い型」
	{regexp.MustCompile(`この節では|(まとめると)(?:、|$)`), "予告と総括を消し、内容を直接書く"},
	// 「重要度」は、診断の種類を表す語なので除く。
	{regexp.MustCompile(`(重要)(?:[^度]|$)|不可欠|非常に|包括的`), "強調の語を消し、守らないと何が起きるかを書く"},
	// 「改訂の織り込み」
	{regexp.MustCompile(`今まで(?:どおり|通り)`), "現在の動作を書く"},
	{regexp.MustCompile(`#[0-9]+ で足し|` + sentenceStart + `(?:PR )?(#[0-9]+ で、)`), "現在の動作を書き、issue の番号は文末の括弧に入れる"},
}

// lineRef は、「パス:行」と「パス:行:桁」の形の参照に一致する正規表現である。
// example.com:8080 のようなホスト名とポートに一致しないように、ファイルの拡張子を並べる。
const lineRef = `(?:[\w./-]*\.(?:go|mod|sum|md|jsonc?|ya?ml|toml|txt|golden|scm|svg|html|css|sh|vim|lua|py|m?js|tsx?|rs|c|h|cc|cpp)|[\w./-]*Makefile)` +
	`:L?[0-9]+(?::[0-9]+)?`

var (
	// lineRefRE は、行番号の参照（main.go:12、main.go:12:3、#L12）に一致する。
	lineRefRE = regexp.MustCompile(lineRef + `|#L[0-9]+`)
	// codeRefRE は、全体が行番号の参照であるコードに一致する。ほかの文字を含むコードは、コマンドの出力の引用として扱う。
	codeRefRE = regexp.MustCompile(`^(?:` + lineRef + `)$`)
)

func main() {
	if err := run(os.Args[1:], os.Stderr); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return
		}
		fmt.Fprintln(os.Stderr, "docslint:", err)
		os.Exit(1)
	}
}

func run(args []string, stderr io.Writer) error {
	flags := flag.NewFlagSet("docslint", flag.ContinueOnError)
	flags.SetOutput(stderr)
	root := flags.String("root", ".", "リポジトリのルート")
	if err := flags.Parse(args); err != nil {
		return err
	}
	files := flags.Args()
	if len(files) == 0 {
		var err error
		if files, err = targets(*root); err != nil {
			return err
		}
	}

	var found []string
	for _, file := range files {
		path := file
		if !filepath.IsAbs(path) {
			path = filepath.Join(*root, path)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		for _, f := range lint(string(data), filepath.ToSlash(filepath.Clean(file)) == rulesDoc) {
			found = append(found, fmt.Sprintf("%s:%d: %s: %s", file, f.line, f.text, f.fix))
		}
	}
	if len(found) > 0 {
		return fmt.Errorf("文章の規約に反する箇所が %d 件ある（直し方は %s の「文章の検査」にある）\n%s",
			len(found), rulesDoc, strings.Join(found, "\n"))
	}
	return nil
}

// targets は、引数が無いときに検査する文書の、root からの相対パスを返す。
// scanned の項目か excluded の項目が無ければ、一覧が古くなっているのでエラーを返す。
func targets(root string) ([]string, error) {
	var files []string
	skipped := map[string]bool{}
	for _, start := range scanned {
		err := filepath.WalkDir(filepath.Join(root, start), func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			rel, err := filepath.Rel(root, path)
			if err != nil {
				return err
			}
			rel = filepath.ToSlash(rel)
			if slices.Contains(excluded, rel) {
				skipped[rel] = true
				if d.IsDir() {
					return fs.SkipDir
				}
				return nil
			}
			if d.IsDir() || filepath.Ext(path) != ".md" {
				return nil
			}
			files = append(files, rel)
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	for _, file := range excluded {
		if !skipped[file] {
			return nil, fmt.Errorf("検査しない文書 %s が無い（cmd/docslint/main.go の excluded を直す）", file)
		}
	}
	return files, nil
}

// finding は、検出した 1 件である。
type finding struct {
	text string // 検出した語か、行番号の参照
	fix  string // 直し方
	line int    // 1 から始まる行番号
}

var (
	// fenceRE は、コードブロックの始まりの行に一致する。バッククォートの囲みは、同じ行に閉じるバッククォートがあればコードブロックでない。
	fenceRE = regexp.MustCompile("^[\\s>]*(?:[-*+]\\s+|[0-9]+\\.\\s+)?(`{3,}[^`]*|~{3,}.*)$")
	// generatedRE は、cmd/docgen が生成する範囲の、始まりと終わりの印の行に一致する。
	generatedRE = regexp.MustCompile(`^<!-- generated:[a-z-]+:(begin|end) -->$`)
	badRE       = regexp.MustCompile(`^\s*[-*+] 悪い例:`)
	urlRE       = regexp.MustCompile(`[A-Za-z][A-Za-z0-9+.-]*://[^\s()<>|、。「」（）\p{Han}\p{Hiragana}\p{Katakana}]+`)
	quoteRE     = regexp.MustCompile(`「[^「」]*」`)
	// ruleWordRE は、規約の文書が禁止する語を並べる箇所に一致する。
	// 表の行の 1 列目と、「〜しない（語、語）。」「〜を書かない（語、語）。」「〜（語、語）で書かない。」の括弧である。
	ruleWordRE = regexp.MustCompile(`^\|[^|]*\||(?:しない|書かない)（[^（）]*）。$|（[^（）]*）で書かない。$`)
)

// masked は、検査しない部分の代わりに置く文字である。前後の文字がつながって、別の語に一致することを防ぐ。
const masked = "\x00"

// lint は、文書 text の違反を行の順に返す。
// rules は、text が規約の文書かを表す。規約の文書では、禁止する語を並べる箇所を検査しない。
func lint(text string, rules bool) []finding {
	var found []finding
	fence := "" // 開いているコードブロックの囲みの文字の列。空ならコードブロックの外
	generated := false
	opened := 0 // 開いているコードブロックか生成する範囲の、始まりの行番号
	for i, line := range strings.Split(text, "\n") {
		if fence != "" {
			if closesFence(line, fence) {
				fence = ""
			}
			continue
		}
		if m := generatedRE.FindStringSubmatch(line); m != nil {
			generated = m[1] == "begin"
			opened = i + 1
			continue
		}
		if generated {
			continue
		}
		if m := fenceRE.FindStringSubmatch(line); m != nil {
			fence = m[1][:len(m[1])-len(strings.TrimLeft(m[1], m[1][:1]))]
			opened = i + 1
			continue
		}
		if badRE.MatchString(line) {
			continue
		}

		line = mask(line)
		if rules {
			line = ruleWordRE.ReplaceAllString(line, masked)
		}
		for _, ref := range lineRefRE.FindAllString(line, -1) {
			found = append(found, finding{line: i + 1, text: ref, fix: "行番号でなく、識別子（関数、型、定数の名前）で指す"})
		}
		for _, w := range bannedWords {
			for _, m := range w.re.FindAllStringSubmatch(line, -1) {
				found = append(found, finding{line: i + 1, text: "「" + matchedWord(m) + "」", fix: w.fix})
			}
		}
	}
	if fence != "" {
		found = append(found, finding{line: opened, text: fence, fix: "コードブロックを閉じる（閉じるまで検査しない）"})
	}
	if generated {
		found = append(found, finding{line: opened, text: "generated の印", fix: "終わりの印を置く（終わりの印まで検査しない）"})
	}
	return found
}

// matchedWord は、正規表現の一致 m から、報告する語を返す。
func matchedWord(m []string) string {
	for _, group := range m[1:] {
		if group != "" {
			return group
		}
	}
	return m[0]
}

// closesFence は、line が、囲みの文字の列 fence で始まったコードブロックの終わりの行かを返す。
func closesFence(line, fence string) bool {
	s := strings.Trim(line, " \t>")
	return len(s) >= len(fence) && strings.Trim(s, fence[:1]) == ""
}

// mask は、行 line の、検査しない部分（コード、URL、鉤括弧の引用）を masked に置き換えて返す。
// 鉤括弧とバッククォートは、同じ行で閉じるものだけを扱う。
func mask(line string) string {
	line = maskCode(line)
	line = urlRE.ReplaceAllString(line, masked)
	// 入れ子の鉤括弧を、内側から順に置き換える。
	for {
		next := quoteRE.ReplaceAllString(line, masked)
		if next == line {
			return line
		}
		line = next
	}
}

// maskCode は、行 line の、バッククォートで囲んだコードを masked に置き換えて返す。
// 全体が行番号の参照であるコードは、参照を検出できるように、中身を masked で挟んで残す。
// / で始まる絶対パスは、このリポジトリのファイルを指す書き方でなく、panic の記録などの引用なので残さない。
// コードは、始まりと同じ個数のバッククォートで閉じる。閉じていないバッククォートは、ただの文字として残す。
func maskCode(line string) string {
	var out strings.Builder
	for {
		start := strings.IndexByte(line, '`')
		if start < 0 {
			out.WriteString(line)
			return out.String()
		}
		n := backticks(line[start:])
		out.WriteString(line[:start])
		body := line[start+n:]
		if end := closingBackticks(body, n); end >= 0 {
			out.WriteString(masked)
			if code := strings.TrimSpace(body[:end]); codeRefRE.MatchString(code) && !strings.HasPrefix(code, "/") {
				out.WriteString(code + masked)
			}
			line = body[end+n:]
			continue
		}
		out.WriteString(line[start : start+n])
		line = body
	}
}

// closingBackticks は、s の中で、ちょうど n 個続くバッククォートの始まりの位置を返す。無ければ -1 を返す。
func closingBackticks(s string, n int) int {
	for i := 0; i < len(s); i++ {
		if s[i] != '`' {
			continue
		}
		run := backticks(s[i:])
		if run == n {
			return i
		}
		i += run - 1
	}
	return -1
}

// backticks は、s の先頭に続くバッククォートの個数を返す。
func backticks(s string) int {
	return len(s) - len(strings.TrimLeft(s, "`"))
}
