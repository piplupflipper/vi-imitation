package config

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/tailscale/hujson"

	"github.com/piplupflipper/vi-imitation/internal/snippet"
)

// SnippetSource は、設定の snippets の 1 項目で、スニペットの JSON ファイルと、それを使うファイルの種類である（基本設計 7 章。FR-492）。
type SnippetSource struct {
	// Path は、スニペットの JSON ファイルの絶対パスである（"~" はホームのディレクトリに展開してある）。
	Path string
	// FileTypes は、このファイルのスニペットを候補に出すファイルの種類の名前である。空にならない。
	FileTypes []string
	// RequireAngleBracket は、本文が < で始まるスニペットを、< から打ったときだけ候補に出すかである（FR-493）。
	// 真なら、本文が < で始まらないスニペットは候補に出さない。
	RequireAngleBracket bool
}

// SnippetFile は、LoadSnippets が読んだ、設定の 1 項目のスニペットである。
type SnippetFile struct {
	Source SnippetSource
	// Snippets は、候補に出せるスニペットを、ファイルに書いた順に並べたものである。同じファイルを指す項目の間で共有するので、書き換えない。
	Snippets []Snippet
}

// Snippet は、スニペットの JSON ファイルの 1 つのスニペットである。
type Snippet struct {
	// Name は、ファイルに書いた名前である。
	Name string
	// Prefixes は、打つ名前（prefix）である。空にならず、空の文字列と、改行などの制御文字を含まない。
	Prefixes []string
	// Description は、説明である。無ければ空である。
	Description string
	// Body は、読んだ本文である。
	Body *snippet.Snippet
}

// snippets は、設定の snippets の値を読む。誤りのある項目は知らせて除く。ファイルは読まない（LoadSnippets）。
//
// req: FR-492
func (s *source) snippets(v *hujson.Value) []SnippetSource {
	const path = "snippets"
	arr, ok := s.array(v, path)
	if !ok {
		return nil
	}
	var out []SnippetSource
	for i := range arr.Elements {
		if src, ok := s.snippetSource(&arr.Elements[i], path+" の項目"); ok {
			out = append(out, src)
		}
	}
	return out
}

// snippetSource は、snippets の 1 項目を読む。
func (s *source) snippetSource(el *hujson.Value, path string) (src SnippetSource, ok bool) {
	obj, ok := s.object(el, path)
	if !ok {
		return src, false
	}
	bad := len(s.problems)
	hasPath, hasTypes := false, false
	for _, m := range s.members(obj, path) {
		switch m.name {
		case "path":
			hasPath = true
			if p, ok := s.str(m.value, path+"の path"); ok {
				abs, problem := snippetPath(p)
				if problem != "" {
					s.report(m.value.StartOffset, "%sの path %q: %s", path, p, problem)
				}
				src.Path = abs
			}
		case "fileTypes":
			hasTypes = true
			src.FileTypes = s.snippetFileTypes(m.value, path+"の fileTypes")
		case "requireAngleBracket":
			src.RequireAngleBracket, _ = s.boolean(m.value, path+"の requireAngleBracket")
		default:
			s.report(m.nameOff, "%sに未知の項目 %s がある", path, m.name)
		}
	}
	if !hasPath {
		s.report(el.StartOffset, "%sに path が無い", path)
	}
	if !hasTypes {
		s.report(el.StartOffset, "%sに fileTypes が無い", path)
	}
	return src, len(s.problems) == bad
}

// snippetFileTypes は、fileTypes の値（ファイルの種類の名前の空でない配列）を読む。
func (s *source) snippetFileTypes(v *hujson.Value, path string) []string {
	arr, ok := s.array(v, path)
	if !ok {
		return nil
	}
	if len(arr.Elements) == 0 {
		s.report(v.StartOffset, "%s が空", path)
	}
	var out []string
	for i := range arr.Elements {
		el := &arr.Elements[i]
		ft, ok := s.str(el, path+" の要素")
		if ok && ft == "" {
			s.report(el.StartOffset, "%s にファイルの種類の名前が空の要素がある", path)
		}
		out = append(out, ft)
	}
	return out
}

// snippetPath は、path の値 p を絶対パスにする。使えなければ、理由を problem に入れて返す。
func snippetPath(p string) (abs, problem string) {
	if !filepath.IsAbs(p) && !strings.HasPrefix(p, "~") {
		return "", "絶対パスか ~/ で始まるパスにする"
	}
	return readOnlyPath(p)
}

// LoadSnippets は、設定の snippets の各項目のファイルを読む（FR-492）。返す列は srcs と同じ順で、読めないファイルの項目は除いてある。
// 同じファイルを複数の項目が指していれば、1 回だけ読む。
//
// ファイルは、VS Code のスニペットの形式（名前から { "prefix", "body", "description" } への対応の JSON。コメントと末尾のカンマを許す）で、
// prefix、body、description は文字列か文字列の配列（body と description の配列は 1 行ずつ）である。ほかの項目は読み飛ばす。
//
// 普通のファイルでないもの、大きすぎるもの（maxSnippetFile）、入れ子の深すぎるもの（maxSnippetNest）は、読めないファイルとして扱う。
//
// problems は、読めないファイルと、形の合わないスニペットの誤りで、位置を持つ *Error である。形の合わないスニペットだけを除き、残りは使う。
// skipped は、形は正しいが候補に出せないスニペットで、本文が変数か変換を使うもの（snippet.ErrUnsupported）と、prefix の無いもの
// （VS Code では一覧からだけ選ぶもの）である。呼び出し側は、problems を設定の誤りとして知らせ、skipped はログにだけ書く。
//
// ファイルを読むので、起動の画面を描く前に呼ばない（NFR-05）。設定の値だけを読み、本体の状態に触らないので、別の goroutine で呼んでよい。
//
// req: FR-492
func LoadSnippets(srcs []SnippetSource) (files []SnippetFile, problems, skipped []error) {
	read := map[string][]Snippet{}
	for _, src := range srcs {
		sns, done := read[src.Path]
		if !done {
			var errs, skips []error
			sns, errs, skips = readSnippets(src.Path)
			read[src.Path] = sns
			problems = append(problems, errs...)
			skipped = append(skipped, skips...)
		}
		if len(sns) > 0 {
			files = append(files, SnippetFile{Source: src, Snippets: sns})
		}
	}
	return files, problems, skipped
}

// readSnippets は、path のスニペットの JSON ファイルを読む（LoadSnippets）。
func readSnippets(path string) (sns []Snippet, problems, skipped []error) {
	data, err := readSnippetFile(path)
	if err != nil {
		return nil, []error{&Error{Path: path, Msg: "スニペットのファイルを読めない: " + err.Error()}}, nil
	}
	return parseSnippets(path, data)
}

// スニペットの JSON ファイルの上限。利用者が外から入手したファイルなので、読み終わらないものと、server を落とすものを断る。
const (
	// maxSnippetFile は、ファイルの大きさの上限（バイト）である。friendly-snippets の最も大きいファイルは約 270 KB である。
	maxSnippetFile = 1 << 20
	// maxSnippetNest は、オブジェクトと配列の入れ子の深さの上限である。hujson は入れ子の分だけ再帰し、深すぎると異常終了する。
	// スニペットの形は 3 段（全体、スニペット、body の配列）である。
	maxSnippetNest = 100
)

// readSnippetFile は、path の普通のファイル（symlink なら、たどった先）を、上限より 1 バイト多くまで読む。
// ほかの種類（名前付きパイプ、デバイス、ディレクトリ）は、開かずに誤りにする。名前付きパイプは、書き手が来るまで読み終わらない。
func readSnippetFile(path string) ([]byte, error) {
	st, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() {
		return nil, errors.New("普通のファイルでない")
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }() // 読むだけなので、閉じる誤りは結果に関わらない
	return io.ReadAll(io.LimitReader(f, maxSnippetFile+1))
}

// tooDeep は、JSONC の data の、入れ子の深さが limit を超える最初の括弧の位置を返す。超えなければ -1 である。
// 文字列とコメントの中の括弧は数えない。JSONC として正しくない data では、hujson が誤りにする所より前だけが意味を持つ。
func tooDeep(data []byte, limit int) int {
	depth := 0
	for i := 0; i < len(data); i++ {
		switch rest := data[i:]; {
		case data[i] == '"':
			for i++; i < len(data) && data[i] != '"'; i++ {
				if data[i] == '\\' {
					i++
				}
			}
		case bytes.HasPrefix(rest, []byte("//")):
			n := bytes.IndexByte(rest, '\n')
			if n < 0 {
				return -1
			}
			i += n
		case bytes.HasPrefix(rest, []byte("/*")):
			n := bytes.Index(rest[2:], []byte("*/"))
			if n < 0 {
				return -1
			}
			i += n + 3
		case data[i] == '[' || data[i] == '{':
			if depth++; depth > limit {
				return i
			}
		case data[i] == ']' || data[i] == '}':
			depth--
		}
	}
	return -1
}

// parseSnippets は、data をスニペットの JSON ファイルとして読む（LoadSnippets）。
// 大きすぎるか、入れ子の深すぎる data は、超えた位置の誤りにして、解釈しない。
func parseSnippets(path string, data []byte) (sns []Snippet, problems, skipped []error) {
	s := newSource(path, data)
	if len(data) > maxSnippetFile {
		return nil, []error{s.at(maxSnippetFile, "スニペットのファイルが大きすぎる（上限は %d バイト）", maxSnippetFile)}, nil
	}
	if off := tooDeep(s.data, maxSnippetNest); off >= 0 {
		return nil, []error{s.at(off, "スニペットのファイルの入れ子が深すぎる（上限は %d 段）", maxSnippetNest)}, nil
	}
	if s.onlyExtra() {
		return nil, nil, nil
	}
	root, err := hujson.Parse(s.data)
	if err != nil {
		return nil, []error{s.syntaxError(err)}, nil
	}
	obj, ok := root.Value.(*hujson.Object)
	if !ok {
		s.report(root.StartOffset, "スニペットのファイルの最上位はオブジェクトにする")
		return nil, s.problems, nil
	}
	for _, m := range s.members(obj, "") {
		sn, skip := s.snippet(m)
		switch {
		case skip != nil:
			skipped = append(skipped, skip)
		case sn != nil:
			sns = append(sns, *sn)
		}
	}
	return sns, s.problems, skipped
}

// snippet は、スニペットの JSON ファイルの 1 つの項目を読む。形が合わなければ誤りを記録して nil を返す。
// 形は正しいが候補に出せなければ、その理由を skip で返す。
func (s *source) snippet(m member) (sn *Snippet, skip error) {
	label := "スニペット " + m.name
	obj, ok := s.object(m.value, label)
	if !ok {
		return nil, nil
	}
	bad := len(s.problems)
	sn = &Snippet{Name: m.name}
	body, bodyOff := "", -1
	for _, f := range s.members(obj, label) {
		switch f.name {
		case "prefix":
			for _, p := range s.lines(f.value, label+" の prefix") {
				if strings.ContainsFunc(p, isControl) {
					s.report(f.value.StartOffset, "%s の prefix %q は制御文字を含む", label, p)
				}
				if p != "" {
					sn.Prefixes = append(sn.Prefixes, p)
				}
			}
		case "body":
			body, bodyOff = strings.Join(s.lines(f.value, label+" の body"), "\n"), f.value.StartOffset
		case "description":
			sn.Description = strings.Join(s.lines(f.value, label+" の description"), "\n")
		}
	}
	switch {
	case len(s.problems) != bad:
		return nil, nil
	case bodyOff < 0:
		s.report(m.nameOff, "%s に body が無い", label)
		return nil, nil
	case body == "":
		s.report(bodyOff, "%s の body が空", label)
		return nil, nil
	}
	b, err := snippet.Parse(body)
	switch {
	case errors.Is(err, snippet.ErrUnsupported):
		return nil, s.at(bodyOff, "%s は使えない: %v", label, err)
	case err != nil:
		s.report(bodyOff, "%s の body を読めない: %v", label, err)
		return nil, nil
	case len(sn.Prefixes) == 0:
		return nil, s.at(m.nameOff, "%s は prefix が無いので候補に出さない", label)
	}
	sn.Body = b
	return sn, nil
}

// isControl は、r が制御文字かを返す。
func isControl(r rune) bool { return r < 0x20 || r == 0x7f }

// lines は、文字列か文字列の配列の値 v を、文字列の並びにして返す。ほかの値なら誤りを記録する。
func (s *source) lines(v *hujson.Value, path string) []string {
	arr, ok := v.Value.(*hujson.Array)
	if !ok {
		if l, isLit := v.Value.(hujson.Literal); isLit && l.Kind() == '"' {
			return []string{l.String()}
		}
		s.report(v.StartOffset, "%s は文字列か文字列の配列にする", path)
		return nil
	}
	out := make([]string, 0, len(arr.Elements))
	for i := range arr.Elements {
		if str, ok := s.str(&arr.Elements[i], path+" の要素"); ok {
			out = append(out, str)
		}
	}
	return out
}
