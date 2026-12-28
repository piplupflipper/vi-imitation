package main

import (
	"embed"
	"fmt"
	"strings"
	"unsafe"

	sitter "github.com/tree-sitter/go-tree-sitter"
	sittergo "github.com/tree-sitter/tree-sitter-go/bindings/go"
	sitterjson "github.com/tree-sitter/tree-sitter-json/bindings/go"
)

// queryFS は、各文法の公式のハイライトのクエリ（highlights.scm）と、このリポジトリで書いたテキストオブジェクトのクエリ（textobjects.scm）と
// 折りたたみのクエリ（folds.scm。foldquery.go）である。
//
//go:embed queries/*/*.scm
var queryFS embed.FS

// languageSpec は、1 つの言語の文法とクエリの組と、それを使うファイルの種類である。
type languageSpec struct {
	// name は、言語の名前である。誤りの文言に使う。
	name string
	// fileTypes は、この言語の文法とクエリを使うファイルの種類の一覧で、buffer/open の fileType と、宣言ファイルの filetype の契機の pattern である。
	// 1 つの言語を複数の種類に使える（JSON の文法を "json" と "jsonc" に使う）。1 つの種類は 1 つの言語にだけ書く。
	fileTypes []string
	// language は、文法の TSLanguage へのポインターを返す。
	language func() unsafe.Pointer
	// query は、queryFS の中のハイライトのクエリのパスである。
	query string
	// objects は、queryFS の中のテキストオブジェクトのクエリ（引数）のパスである。空なら、この言語は引数のテキストオブジェクトを持たない。
	// 構文のまとまり（an、in）はクエリを使わない（block.go）ので、空でも使える。
	objects string
}

// languages は、同梱する言語の一覧である。
// 同梱する言語を足すときは、ここと宣言ファイル（manifest.json）の activation と queries/ の下のクエリを足す。
// 同梱しない言語は、利用者の設定に並べたパーサ（FR-142。settings.go）で足す。
// JSON は、引数に当たる構文を持たないので、テキストオブジェクトのクエリを持たない（構文のまとまりの an と in は使える）。
// JSON の文法（tree-sitter-json）は、コメントを文法に含み（extras）、ハイライトのクエリはコメントにも色を付けるので、"jsonc" にも使う。
// 末尾のカンマは文法に無く、構文木に誤りのノードができるが、パーサーが立ち直るので、後ろの要素にも色が付く（TestDecorationsJSONC）。
var languages = []languageSpec{
	{name: "go", fileTypes: []string{"go"}, language: sittergo.Language, query: "queries/go/highlights.scm", objects: "queries/go/textobjects.scm"},
	{name: "json", fileTypes: []string{"json", "jsonc"}, language: sitterjson.Language, query: "queries/json/highlights.scm"},
}

// language は、1 つの言語の解析の道具をまとめたものである。
// 構文木はバッファごとに持つが、パーサーとクエリは同じ言語のバッファで共有する。ファイルの種類が違っても、言語が同じなら共有する。
// parser は同時に 1 つの解析にしか使えないので、解析の goroutine（highlighter.work）からだけ使う。
// テキストオブジェクトの問い合わせは、別のパーサー（textObjects.parsers）を使う。
// クエリは作った後に変えず、使うたびに QueryCursor を作るので、query は解析の goroutine が、objects は問い合わせの goroutine が使う。
type language struct {
	name    string
	grammar *sitter.Language
	parser  *sitter.Parser
	query   *sitter.Query
	// styles は、クエリのキャプチャの番号から、色の種類への対応である。
	// 色を付けないキャプチャは noStyle、外側の色を消すキャプチャは clearStyle である。
	styles []styleID
	// precedence は、query の複数のパターンが同じ範囲に当たったときに採る順である。同梱の言語は precedenceFirst である。
	precedence precedence
	// objects は、テキストオブジェクトのクエリである。持たない言語では nil である。
	objects *sitter.Query
	// objectCaptures は、objects のキャプチャの番号から、対象と部分への対応である。
	objectCaptures []objectCapture
	// folds は、折りたたみのクエリである（foldquery.go）。持たない言語では nil である。範囲を求める goroutine（folder.work）が使う。
	folds *foldQuery
}

// precedence は、ハイライトのクエリの複数のパターンが同じ範囲に当たったときに、どのパターンを採るかである（FR-402）。
// パターンの先と後は、queries を並べた順につないだ全体の中の順で、継いだファイルも区別しない。
type precedence uint8

const (
	// precedenceFirst は、先に書いたパターンを採る（既定。tree-sitter-highlight と同じ）。
	precedenceFirst precedence = iota
	// precedenceLast は、後に書いたパターンを採る。
	// tree-sitter-c のように、(identifier) @variable を先に、細かいパターンを後に書くクエリに使う。
	precedenceLast
)

// precedenceNames は、設定の precedence に書ける名前から、優先の順への対応である。
var precedenceNames = map[string]precedence{"first": precedenceFirst, "last": precedenceLast}

// prefers は、同じ範囲に当たったパターン a を、採ってあるパターン b の代わりに採るかを返す。同じパターンなら採り直さない。
func (p precedence) prefers(a, b uint) bool {
	if p == precedenceLast {
		return a > b
	}
	return a < b
}

// newLanguage は、spec の文法でパーサーを作り、ハイライトとテキストオブジェクトのクエリを解釈する。
func newLanguage(spec languageSpec) (*language, error) {
	src, err := queryFS.ReadFile(spec.query)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", spec.name, err)
	}
	l, err := newGrammarLanguage(spec.name, spec.language(), spec.query, src)
	if err != nil || spec.objects == "" {
		return l, err
	}
	src, err = queryFS.ReadFile(spec.objects)
	if err != nil {
		l.close()
		return nil, fmt.Errorf("%s: %w", spec.name, err)
	}
	objects, qerr := sitter.NewQuery(l.grammar, string(src))
	if qerr != nil {
		l.close()
		return nil, fmt.Errorf("%s: %s: %s", spec.name, spec.objects, qerr.Error())
	}
	l.objects = objects
	for _, n := range objects.CaptureNames() {
		l.objectCaptures = append(l.objectCaptures, parseObjectCapture(n))
	}
	return l, nil
}

// newGrammarLanguage は、TSLanguage へのポインター grammar でパーサーを作り、ハイライトのクエリ highlights を解釈した言語を返す。
// テキストオブジェクトのクエリは持たず、優先の順は precedenceFirst である。queryName は誤りの文言に使うクエリの名前である。
// 文法の ABI の版がこの tree-sitter の受け付ける範囲（13 から 15）に無ければ、パーサーに文法を設定できずに誤りを返す。
// 同梱の言語（newLanguage）と、利用者の手元でビルドしたパーサ（FR-142）の両方が使う。
func newGrammarLanguage(name string, grammar unsafe.Pointer, queryName string, highlights []byte) (*language, error) {
	lang := sitter.NewLanguage(grammar)
	parser := sitter.NewParser()
	if err := parser.SetLanguage(lang); err != nil {
		parser.Close()
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	query, qerr := sitter.NewQuery(lang, string(highlights))
	if qerr != nil {
		parser.Close()
		return nil, fmt.Errorf("%s: %s: %s", name, queryName, qerr.Error())
	}
	names := query.CaptureNames()
	styles := make([]styleID, len(names))
	for i, n := range names {
		styles[i] = styleFor(n)
	}
	return &language{name: name, grammar: lang, parser: parser, query: query, styles: styles}, nil
}

// close は、パーサーとクエリの C のメモリを解放する。
func (l *language) close() {
	if l.objects != nil {
		l.objects.Close()
	}
	if l.folds != nil {
		l.folds.query.Close()
	}
	l.query.Close()
	l.parser.Close()
}

// styleID は、decoration/set で送る色の種類（基本設計 6.1 の表）の番号である。
// 全文の 1 バイトごとに色を記録するので、名前の文字列ではなく 1 バイトの番号で持つ。
type styleID uint8

// noStyle は、色を付けないことを表す。キャプチャの色が noStyle なら、その範囲には外側のキャプチャの色が残る。
const noStyle styleID = 0

// clearStyle は、キャプチャの範囲の外側のキャプチャの色を消し、本文の色にすることを表す（FR-405）。
// キャプチャの色（language.styles と capture.style）にだけ使い、paint は noStyle にして返すので、decoration/set では送らない。
// 名前を持たない（styleNames に無い）。
const clearStyle styleID = 0xff

// styleNames は、styleID から色の種類の名前への対応である。0 番は noStyle で、名前は空である。
var styleNames = []string{"", "comment", "keyword", "string", "number", "constant", "function", "type", "variable", "operator", "punctuation", "tag", "attribute", "label"}

// String は、色の種類の名前を返す。clearStyle には使えない。
func (s styleID) String() string { return styleNames[s] }

// styleByName は、色の種類の名前から styleID を引く。
func styleByName(name string) (styleID, bool) {
	for i, n := range styleNames {
		if i > 0 && n == name {
			return styleID(i), true
		}
	}
	return noStyle, false
}

// captureAliases は、6.1 の表に同じ名前が無いキャプチャ名のうち、表の名前に写すものである。
var captureAliases = map[string]string{
	// 文字列の中のエスケープ（"\n" の \n）は、文字列のリテラルの一部として色を付ける。
	"escape": "string",
	// nvim-treesitter の書き方の、タグの属性の名前とタグの区切りの記号（FR-330）。
	// ドットを除いて "tag" に写すと、属性の名前と <、> がタグの名前の色になる。
	// 属性の名前は Neovim と同じく属性の色に、区切りの記号は、iceberg の nvim で色が無い（下の捕捉の色で描かれる）ので括弧の色に写す。
	"tag.attribute": "attribute",
	"tag.delimiter": "punctuation",
	// 公開されているパーサのクエリが使う、表に無い名前（FR-403）。
	// 写し先は、iceberg の nvim で同じ色になる種類にした（#626、#630）。"storageclass" だけは、nvim に定義が無いので、後継の名前 "keyword.modifier" に合わせた。
	// "constructor" は写さない。tree-sitter-rust は #[derive(Debug)] の Debug にも付けるので、写すと外側の "attribute" の色が消える。
	"boolean":      "constant",
	"conditional":  "keyword",
	"repeat":       "keyword",
	"preproc":      "keyword", // Lua の 1 行目の #!
	"include":      "keyword", // Makefile の include
	"exception":    "keyword", // Makefile の $(error …)、$(warning …)、$(info …) の関数の名前
	"storageclass": "keyword", // SQL の TEMPORARY など
	"float":        "number",
	"method":       "function",
	"parameter":    "variable",
	"field":        "variable",
	"property":     "variable",
	"delimiter":    "punctuation",
}

// clearCaptures は、外側のキャプチャの色を消すキャプチャ名である（FR-405）。
// "embedded" は文字列の中に埋め込んだ式（bash の ${name} と $(cmd)、JavaScript の ${…}、Python の f 文字列の {…}）に、
// "none" は文字列の中の展開（Dockerfile の ${name}）に付く。
var clearCaptures = map[string]bool{"embedded": true, "none": true}

// styleFor は、ハイライトのクエリのキャプチャ名を、6.1 の表の色の種類の名前に写す。
//
// キャプチャ名は "function.method" のようにドットで細分されている（tree-sitter の慣習）。
// 名前そのものが表か captureAliases か clearCaptures にあればそれで決め、無ければ最後のドットから後ろを除いて探し直す。
// "function.method" と "function.builtin" は "function" に、"constant.builtin" は "constant" に、"string.special.key" は "string" になる。
// JSX のタグの名前（"tag"）と属性の名前（"attribute"）は、それぞれの色の種類に写す（FR-330）。
// ラベル（"label"）も、その名前の色の種類に写す（FR-404）。
// clearCaptures の名前は clearStyle を返し、その範囲の外側の色を消す（FR-405）。
// どこまで除いても見つからない名前（"constructor"、"spell" など）は noStyle を返し、その範囲には色を付けない（外側の色が残る）。
//
// req: FR-330, FR-403, FR-404
func styleFor(capture string) styleID {
	name := capture
	for {
		if alias, ok := captureAliases[name]; ok {
			name = alias
		}
		if id, ok := styleByName(name); ok {
			return id
		}
		if clearCaptures[name] {
			return clearStyle
		}
		i := strings.LastIndexByte(name, '.')
		if i < 0 {
			return noStyle
		}
		name = name[:i]
	}
}
