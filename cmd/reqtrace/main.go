// Command reqtrace は、要件定義の ID とコードの注釈を突き合わせて、進捗の一覧を生成する。
//
// 使い方:
//
//	go run ./cmd/reqtrace          # docs/progress.md を生成する
//	go run ./cmd/reqtrace -check   # 生成済みの docs/progress.md が最新かを検査する
package main

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/piplupflipper/vi-imitation/internal/reqtrace"
)

func main() {
	if err := run(os.Args[1:], os.Stderr); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return
		}
		fmt.Fprintln(os.Stderr, "reqtrace:", err)
		os.Exit(1)
	}
}

func run(args []string, stderr io.Writer) error {
	flags := flag.NewFlagSet("reqtrace", flag.ContinueOnError)
	flags.SetOutput(stderr)
	root := flags.String("root", ".", "走査するリポジトリのルート")
	reqPath := flags.String("requirements", "docs/requirements.md",
		"要件定義の入口のファイル（root からの相対パス）。拡張子を除いた名前のディレクトリの *.md も読む")
	outPath := flags.String("out", "docs/progress.md", "出力するファイル（root からの相対パス）")
	check := flags.Bool("check", false, "ファイルを書き換えず、出力が最新でなければ失敗する")
	if err := flags.Parse(args); err != nil {
		return err
	}

	reqText, err := readRequirements(filepath.Join(*root, *reqPath))
	if err != nil {
		return err
	}

	reqs, err := reqtrace.ParseRequirements(bytes.NewReader(reqText))
	if err != nil {
		return err
	}
	if len(reqs) == 0 {
		return fmt.Errorf("%s に要件が 1 件も無い", *reqPath)
	}

	refs, err := reqtrace.Scan(*root)
	if err != nil {
		return err
	}

	report := reqtrace.Build(reqs, refs)
	if len(report.Unknown) > 0 {
		// 見つかった位置を全て 1 つのエラーにまとめて返す。
		errs := make([]error, len(report.Unknown))
		for i, ref := range report.Unknown {
			errs[i] = fmt.Errorf("%s:%d: 要件定義に無い ID: %s", ref.File, ref.Line, ref.ID)
		}
		return errors.Join(errs...)
	}

	// 出力するファイルからルートへ戻る相対パスを、リンクの先頭に付ける。
	prefix, err := filepath.Rel(filepath.Dir(*outPath), ".")
	if err != nil {
		return err
	}
	want := reqtrace.Render(report, filepath.ToSlash(prefix)+"/")

	out := filepath.Join(*root, *outPath)
	if *check {
		got, err := os.ReadFile(out)
		if err != nil {
			return fmt.Errorf("%w（make progress で生成する）", err)
		}
		if string(got) != want {
			return fmt.Errorf("%s が最新ではない（make progress で再生成する）", *outPath)
		}
		return nil
	}

	//nolint:gosec // リポジトリに置く文書なので、他の利用者も読める権限にする
	return os.WriteFile(out, []byte(want), 0o644)
}

// linkRE は、Markdown のリンクの先（"](" と ")" の間）である。
var linkRE = regexp.MustCompile(`\]\(([^)\s]*)\)`)

// readRequirements は、要件定義の入口のファイル file と、章と節ごとに分けたファイルの中身を、つないで返す。
// 分けたファイルは、file から拡張子を除いた名前のディレクトリ（docs/requirements.md なら docs/requirements/）の
// 直下の *.md で、名前の順に読む。要件の並びが章と節の順になるように、ファイルの名前は章と節の番号で始めてある。
// ディレクトリが無ければ、file だけを読む。
//
// 分けたファイルの中の相対のリンクは、入口のファイルのディレクトリから辿れる形に直す。
// 進捗の一覧が要件の文をそのまま載せ、一覧は入口のファイルと同じディレクトリに置くためである。
func readRequirements(file string) ([]byte, error) {
	dir := strings.TrimSuffix(file, filepath.Ext(file))
	parts, err := filepath.Glob(filepath.Join(dir, "*.md"))
	if err != nil {
		return nil, err
	}
	slices.Sort(parts)

	text, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}
	for _, p := range parts {
		data, err := os.ReadFile(p)
		if err != nil {
			return nil, err
		}
		// 末尾に改行の無いファイルの最後の行と、次のファイルの最初の行がつながらないようにする。
		text = append(text, '\n')
		text = append(text, rebaseLinks(data, dir, filepath.Base(p))...)
	}
	return text, nil
}

// rebaseLinks は、ディレクトリ dir の中のファイル name の中身 data の相対のリンクを、dir の親から辿れる形に直す。
// "../usage.md" は "usage.md" に、"other.md#a" は "<dir の名前>/other.md#a" に、"#a" は "<dir の名前>/name#a" になる。
// URL（"https:" など）と絶対パスは変えない。
// 先のファイルが無いものも変えない。要件の文が、Markdown の書き方の例として "](url)" を含むことがあるためである。
func rebaseLinks(data []byte, dir, name string) []byte {
	return linkRE.ReplaceAllFunc(data, func(m []byte) []byte {
		target := string(linkRE.FindSubmatch(m)[1])
		if target == "" || strings.Contains(target, ":") || strings.HasPrefix(target, "/") {
			return m
		}
		file, frag, hasFrag := strings.Cut(target, "#")
		if file == "" {
			file = name
		}
		if _, err := os.Stat(filepath.Join(dir, filepath.FromSlash(file))); err != nil {
			return m
		}
		out := path.Clean(path.Join(filepath.Base(dir), file))
		if hasFrag {
			out += "#" + frag
		}
		return []byte("](" + out + ")")
	})
}
