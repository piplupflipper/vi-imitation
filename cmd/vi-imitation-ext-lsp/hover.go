package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/ext/server"
)

// ホバー（本体の操作 hover）を処理する（基本設計 6.3 の「ホバーに足す情報」。FR-30、FR-515、FR-516）。
//
// 言語サーバーの説明（textDocument/hover）の後に、定義の場所と、対象が定数、変数、フィールドなら定義の行を足す。
// 対象がクラスなら、公開メソッドの型と公開フィールドの定義の行を足す（hovermembers.go）。
// 足す情報は、textDocument/definition と、定義のファイルの textDocument/documentSymbol から作る。

// hoverExtraTimeout は、ホバーに足す情報を待つ時間の上限である（仮。#1050）。過ぎたら、そろった分だけを出す。
const hoverExtraTimeout = 300 * time.Millisecond

// maxDefinitionLines は、ホバーに出す定義の行（コメントの行を除く）の数の上限である（FR-515）。
const maxDefinitionLines = 10

// hover は、本体の操作 hover を処理する（基本設計 5.5、6.3）。
// カーソル位置で textDocument/hover と textDocument/definition を並べて送り、受け付けたことだけを ok で応答する。
// 結果の本文は popup/show で、問い合わせた版の番号とカーソル位置と一緒に、1 回だけ送る。
// 待つ間にカーソルが動いたか編集されたときは、本体が版の番号と位置を比べて捨てる。
//
// sync が true（マクロとドットリピートの再生中）なら、popup/show を送り終えてから応答する（FR-19）。
// 本体は応答を待つ間に popup/show を出し、再生の続きのキーを解釈したら消す（基本設計 6.7）。
// このため、再生の途中のホバーは、記録したときと同じく次のキーで消え、再生の後に残らない（#210、#224）。
// 結果を得られなければ ok を false にして、再生を止める。
//
// req: FR-30, FR-94, FR-19
func (x *extension) hover(ctx context.Context, _ *server.Buffer, p *ext.ProviderInvokeParams, reply func(ext.ProviderInvokeResult, error)) {
	r, err := x.sendFor(p, "ホバー", lspHover,
		func(c *serverCapabilities) bool { return provides(c.HoverProvider) }, positionParams(p.Cursor))
	if err != nil {
		reply(ext.ProviderInvokeResult{OK: false}, nil)
		return
	}
	// 定義は足す情報なので、送れなくても知らせず、ログに書くだけにする。対応しない言語サーバーでは、ログにも書かない。
	def, err := r.c.send(p.Buffer, p.Version, lspDefinition, locDefinition.has, positionParams(p.Cursor))
	switch {
	case err == nil:
		def.sent = r.c.versions()
	case !errors.Is(err, errUnsupported):
		x.logf("hover: %s: %v", lspDefinition, err)
	}
	cursor := p.Cursor
	if p.Sync {
		go func() {
			// ハンドラーの ctx のまま使うと、このハンドラーが戻る前に定義の情報がそろったとき、コメントの記号を本体に問い合わせられず
			// （commentMarks）、コメントの行が抜ける（#1129）。
			sctx, cancel := x.offLoop(ctx)
			defer cancel()
			reply(ext.ProviderInvokeResult{OK: x.showHover(sctx, r, def, cursor)}, nil)
		}()
		return
	}
	reply(ext.ProviderInvokeResult{OK: true}, nil)
	go func() {
		ctx, cancel := x.background()
		defer cancel()
		x.showHover(ctx, r, def, cursor)
	}()
}

// showHover は、textDocument/hover の応答 r と、足す情報（textDocument/definition の応答 def から作る。nil なら足さない）を待ち、
// 1 つの本文にして popup/show で出す。どちらの情報も無ければそのことを知らせる。
// r の応答を得られなければ知らせて false を返す。足す情報を得られないことは、ログに書くだけで知らせない。
//
// 足す情報は、r の応答が届いてから集める。定義のファイルを一時的に開くと、言語サーバーが計算中の r を取りやめることがあるためである
// （ty 0.0.39 は、文書を開くか閉じると、計算中の textDocument/hover を ContentModified で終える。2026-12-29 に確認）。
// 足す情報を待つのは、r の応答が届いてから hoverExtra までである。
//
// req: FR-515
func (x *extension) showHover(ctx context.Context, r, def *request, cursor ext.Position) bool {
	b, err := waitHoverBody(ctx, r)
	if err != nil {
		if def != nil {
			_ = def.future.Cancel()
		}
		x.logf("%s: %v", lspHover, err)
		x.showMessage(ext.MessageError, fmt.Sprintf("ホバーの情報を得られない: %v", err))
		return false
	}
	if def != nil {
		ectx, cancel := context.WithTimeout(ctx, x.hoverExtra)
		defer cancel()
		x.addDefinition(ectx, r, def, hoverWord(r, cursor), &b)
	}
	if b.text == "" {
		x.showMessage(ext.MessageInfo, "ホバーの情報が無い")
		return true
	}
	popup := ext.PopupShowParams{Buffer: r.buffer, Version: r.version, Position: cursor, Text: b.text, Format: ext.PopupFormat(b.format)}
	if err := x.srv.ShowPopup(popup); err != nil {
		x.logf("popup/show: %v", err)
	}
	return true
}

// addDefinition は、textDocument/definition の応答 def から、カーソルの位置の識別子 word の定義の情報を集め、本文 b の後ろに足す。
//
// 言語サーバーの説明から関数だと確かに言えるとき（declaresFunction）は、定義の場所だけを足す。
// 関数に足すのは定義の場所だけなので、定義のファイルを言語サーバーへ開かずに済ませる。
// 関数の多くは標準ライブラリなどの大きなファイルにあり、開くたびに言語サーバーが調べ直して、説明が遅れるためである
// （pyright 1.1.410 の builtins.pyi。2026-12-29 に確認）。
//
// req: FR-515
func (x *extension) addDefinition(ctx context.Context, r, def *request, word string, b *hoverBody) {
	d := x.hoverDefinition(ctx, def, declaresFunction(firstCode(b.text), word))
	if d == nil {
		return
	}
	text := b.text
	switch {
	case d.isVariable(word, text):
		b.add(r.languageID, d.definitionLines(text))
	case len(d.members) > 0:
		b.add(r.languageID, memberLines(d.members, text, word))
	}
	b.add("", []string{d.where})
}

// hoverBody は、ホバーの本文と形式（plaintext か markdown）である。
type hoverBody struct {
	text, format string
}

// waitHoverBody は、textDocument/hover の応答を待ち、本文にする。説明が空か空白だけなら、空の本文を返す。
func waitHoverBody(ctx context.Context, r *request) (hoverBody, error) {
	var res *hoverResult
	if err := r.wait(ctx, &res); err != nil || res == nil {
		return hoverBody{}, err
	}
	text, format := hoverText(res.Contents)
	if strings.TrimSpace(text) == "" {
		return hoverBody{}, nil
	}
	return hoverBody{text: text, format: format}, nil
}

// hoverWord は、問い合わせた文書の、カーソルの位置 cursor の識別子を返す。
func hoverWord(r *request, cursor ext.Position) string {
	if cursor.Line >= len(r.lines) {
		return ""
	}
	return wordAt(r.lines[cursor.Line], cursor.Byte)
}

// add は、区切りの行 "---" を挟んで、行 ls を本文の後ろに足す。本文が空なら、区切りを置かずに plaintext の本文にする。
//
// 本文が markdown なら、ls を languageID の囲みに入れる。パスの _ やコードの * を、本体が書式やエスケープとして読まないようにするためである。
// 囲みの行は、本体が窓に出すときに除く（internal/ui の MarkdownText）。
func (b *hoverBody) add(languageID string, ls []string) {
	if len(ls) == 0 {
		return
	}
	text := strings.Join(ls, "\n")
	if b.text == "" {
		b.text, b.format = text, string(ext.PopupPlainText)
		return
	}
	if b.format == string(ext.PopupMarkdown) {
		fence := strings.Repeat("`", max(3, longestRun(text, '`')+1))
		text = fence + languageID + "\n" + text + "\n" + fence
	}
	b.text = strings.TrimRight(b.text, "\n") + "\n---\n" + text
}

// longestRun は、s の中で文字 c が続く長さの最大を返す。
func longestRun(s string, c byte) int {
	n, longest := 0, 0
	for i := range len(s) {
		if s[i] != c {
			n = 0
			continue
		}
		n++
		longest = max(longest, n)
	}
	return longest
}

// hoverDefinition は、ホバーの対象の定義について集めた情報である。
type hoverDefinition struct {
	// where は、定義の場所（"パス:行"。行は 1 から数える）である。
	where string
	// doc は、定義のファイルの文書である。得られなければ nil で、下の項目も使わない。
	doc *heldDoc
	// name は、定義の名前の範囲である。Location を返す言語サーバーでは、その範囲を使う。
	name lspRange
	// whole は、定義の全体の範囲である。分からなければ nil である。
	whole *lspRange
	// listed は、定義のファイルのシンボルの一覧を得られたことを、symbol は、その中の、名前が定義の位置にあるシンボルを表す。
	// 一覧に無ければ nil である。
	listed bool
	symbol *documentSymbol
	// comment は、設定 comment.string のコメントの記号の、前と後ろである。分からなければどちらも空である。
	comment [2]string
	// members は、定義がクラスなら、ホバーに出すメンバーである（hovermembers.go）。
	members []member
}

// hoverDefinition は、textDocument/definition の応答 r を待ち、最初の定義について情報を集める。
// 得られなければ nil を、一部だけを得られたらその分だけを返す。ctx が終わったら、そろった分で戻る。
// whereOnly が true なら、定義のファイルを読まずに、定義の場所だけを返す。
//
// req: FR-515
func (x *extension) hoverDefinition(ctx context.Context, r *request, whereOnly bool) *hoverDefinition {
	var raw json.RawMessage
	err := r.wait(ctx, &raw)
	var locs []location
	if err == nil {
		locs, err = parseLocations(raw)
	}
	if err != nil {
		x.logf("hover: %s: %v", lspDefinition, err)
		return nil
	}
	for _, l := range locs {
		uri, pos, ok := l.target()
		if !ok {
			continue
		}
		path, ok := uriToPath(uri)
		if !ok {
			continue
		}
		d := &hoverDefinition{where: fmt.Sprintf("%s:%d", workPath(path), pos.Line+1), name: l.nameRange(), whole: l.definition()}
		if whereOnly {
			return d
		}
		if err := x.readDefinition(ctx, r, path, d); err != nil {
			x.logf("hover: %s: %v", path, err)
		}
		return d
	}
	return nil
}

// workPath は、パス path を、作業ディレクトリの中なら相対パスにして返す。外なら path のまま返す。
// 一覧の shortPath と違い、言語サーバーの根からの相対にはしない。根が作業ディレクトリと違うときに、パスをそのまま開けるようにするためである。
func workPath(path string) string {
	wd, err := os.Getwd()
	if err != nil {
		return path
	}
	if rel, err := filepath.Rel(wd, path); err == nil && filepath.IsLocal(rel) {
		return rel
	}
	return path
}

// readDefinition は、定義のファイル path の文書とシンボルの一覧から、d の where のほかの項目を入れる。
// 文書を開いていなければ、問い合わせる間だけ言語サーバーへ開く（client.hold）。
//
// r を送った後に文書が編集されていれば、定義の位置がどの版のものかが分からないので、何も入れずに誤りを返す。
func (x *extension) readDefinition(ctx context.Context, r *request, path string, d *hoverDefinition) error {
	h, err := r.c.hold(r.proc, path, r.languageID)
	if err != nil {
		return err
	}
	defer h.release()
	if h.temp == nil {
		if v, ok := r.sent[h.buffer]; !ok || v != h.version {
			return errDocChanged
		}
	}
	d.doc = h
	q, err := h.send(lspDocumentSymbol, func(c *serverCapabilities) bool { return provides(c.DocumentSymbolProvider) },
		documentSymbolParams{TextDocument: textDocumentIdentifier{URI: h.uri}})
	if errors.Is(err, errUnsupported) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("%s: %w", lspDocumentSymbol, err)
	}
	var syms []documentSymbol
	if err = q.wait(ctx, &syms); err != nil {
		return fmt.Errorf("%s: %w", lspDocumentSymbol, err)
	}
	// 応答が null なら、一覧を得られなかったとみなす（vtsls 0.3.0 は、開いていない文書に null を返す）。
	d.listed = syms != nil
	d.symbol = symbolAt(syms, d.name.Start)
	d.comment, err = x.commentMarks(ctx, r, h)
	if d.symbol != nil && classKinds[d.symbol.Kind] {
		var merr error
		d.members, merr = collectMembers(ctx, h, d.symbol.Children, d.comment, r.languageID == "python")
		err = errors.Join(err, merr)
	}
	return err
}

// commentMarks は、文書 h のコメントの記号の前と後ろを、本体の設定 comment.string から得る。
// 開いているバッファならその値を、開いていないファイルなら、拡張子が同じときだけ、問い合わせたバッファの値を使う。
// 拡張子が違えば、ファイルの種類が違いうるので、空を返す。
func (x *extension) commentMarks(ctx context.Context, r *request, h *heldDoc) (marks [2]string, err error) {
	id := h.buffer
	if h.temp != nil {
		if e := filepath.Ext(h.path); e == "" || e != filepath.Ext(r.path) {
			return marks, nil
		}
		id = r.buffer
	}
	const name = "comment.string"
	res, err := x.srv.GetOptions(ctx, ext.OptionGetParams{Buffer: id, Names: []string{name}})
	if err != nil {
		return marks, fmt.Errorf("%s: %w", ext.MethodOptionGet, err)
	}
	var cs string
	if err := json.Unmarshal(res.Values[name], &cs); err != nil {
		return marks, fmt.Errorf("%s: %s: %w", ext.MethodOptionGet, name, err)
	}
	left, right, _ := strings.Cut(cs, "%s")
	return [2]string{strings.TrimSpace(left), strings.TrimSpace(right)}, nil
}

// symbolAt は、シンボルの木から、名前の範囲が位置 p を含む、いちばん深いシンボルを返す。無ければ nil である。
// 名前の範囲の無い SymbolInformation は、範囲の始まりの行が p と同じものを選ぶ。
func symbolAt(syms []documentSymbol, p lspPosition) *documentSymbol {
	var found *documentSymbol
	for i := range syms {
		s := &syms[i]
		switch {
		case s.SelectionRange != nil && s.SelectionRange.contains(p),
			s.SelectionRange == nil && s.Location != nil && s.Location.Range != nil && s.Location.Range.Start.Line == p.Line:
			found = s
		}
		if c := symbolAt(s.Children, p); c != nil {
			found = c
		}
	}
	return found
}

// contains は、範囲 r が位置 p を含むかを返す。空の範囲は、始まりの位置だけを含む。
func (r *lspRange) contains(p lspPosition) bool {
	if p == r.Start {
		return true
	}
	less := func(a, b lspPosition) bool { return a.Line < b.Line || (a.Line == b.Line && a.Character < b.Character) }
	return less(r.Start, p) && less(p, r.End)
}

// 定数、変数、フィールドとして扱う SymbolKind である（LSP 3.17）。
// 文字列から null までは、変数を値の種類で返す言語サーバー（lua-language-server 3.18.2）のために含める。
var variableKinds = map[int]bool{
	7: true, 8: true, 13: true, 14: true, // property、field、variable、constant
	15: true, 16: true, 17: true, 18: true, 19: true, 20: true, 21: true, // string、number、boolean、array、object、key、null
	22: true, // enumMember
}

// isVariable は、定義が、定数、変数、フィールドのものかを返す。word はカーソルの位置の識別子、text は言語サーバーの説明である。
//
// 定義のファイルのシンボルの一覧にあれば、その種類で決める。
// 一覧に無いときは、ローカル変数、引数、インスタンス変数か（ty 0.0.39 と gopls 0.25.0 は、これらを一覧に入れない）、
// 関数の中で定義した関数やクラスである。言語サーバーの説明の最初のコードが、名前を関数か型として宣言していなければ変数とみなす。
// 定義の位置にカーソルの識別子が無いとき（モジュールなど）と、一覧か説明を得られなかったときは、見分けられないので false を返す。
//
// req: FR-515
func (d *hoverDefinition) isVariable(word, text string) bool {
	switch {
	case d.doc == nil || !d.listed:
		return false
	case d.symbol != nil:
		return variableKinds[d.symbol.Kind]
	}
	code := firstCode(text)
	return word != "" && code != "" && d.nameText() == word && !declaresCallable(code, word) && !declaresType(code, word)
}

// nameText は、定義の名前の範囲の先頭にある、"." でつないだ識別子の、最後の識別子を返す（"self.owner" なら "owner"）。
func (d *hoverDefinition) nameText() string {
	rg := d.doc.lines.rangeFromLSP(d.name, d.doc.enc)
	line := d.doc.lines[rg.Start.Line]
	if rg.End.Line == rg.Start.Line {
		line = line[:rg.End.Byte]
	}
	s := line[rg.Start.Byte:]
	if i := strings.IndexFunc(s, func(r rune) bool { return r != '_' && r != '.' && !unicode.IsLetter(r) && !unicode.IsDigit(r) }); i >= 0 {
		s = s[:i]
	}
	return s[strings.LastIndex(s, ".")+1:]
}

// firstCode は、Markdown の本文 text の最初の囲みの中身を返す。囲みが無ければ text を返す。
func firstCode(text string) string {
	_, rest, ok := strings.Cut("\n"+text, "\n```")
	if !ok {
		return text
	}
	_, rest, _ = strings.Cut(rest, "\n")
	code, _, _ := strings.Cut(rest, "\n```")
	return code
}

// declaresFunction は、言語サーバーの説明のコード code から、name が関数だと確かに言えるかを返す。
//
// 行の先頭に関数の種類の表示（pyright と vtsls の "(function)"、"(method)"）か宣言の語（gopls の "func"、vtsls の "function"）があり、
// 名前の直後に引数か型の引数の括弧があるときだけ true を返す。
// ty 0.0.39 の "def total(x: int) -> int" は、同じ名前の別の変数に関数を入れたときの説明と区別できないので、false にする。
// pyright 1.1.410 の "(constant) def HANDLER(int) -> int" は、Callable の変数である（2026-12-29 に確認）。
func declaresFunction(code, name string) bool {
	return name != "" &&
		regexp.MustCompile(`(?m)^(\((function|method)\)|(\(alias\) )?function|func)[^\n]*[^\pL\pN_]`+regexp.QuoteMeta(name)+`[(<\[]`).MatchString(code)
}

// variableLabel は、言語サーバーが変数の説明の前に付ける種類の表示である（pyright の "(variable) def hook(int) -> int"）。
var variableLabel = regexp.MustCompile(`^\s*\((variable|constant|parameter|property|field)\) `)

// declaresCallable は、言語サーバーの説明のコード code が、name を関数の形（名前の直後に引数の括弧がある）で宣言しているかを返す。
// 関数の型の変数も当てはまりうるので、シンボルの一覧に無い名前を、変数と言えないものとして扱うのに使う。
// Go の "var rows []int" と "var hook func(x int) int" は、名前の直後が空白なので当てはまらない。
func declaresCallable(code, name string) bool {
	return name != "" && !variableLabel.MatchString(code) &&
		regexp.MustCompile(`(^|[^\pL\pN_])`+regexp.QuoteMeta(name)+`(\[[^\n]*\]|<[^\n]*>)?\(`).MatchString(code)
}

// declaresType は、言語サーバーの説明のコード code が、name を型かモジュールとして宣言している（同じ行の名前の前に宣言の語がある）かを返す。
func declaresType(code, name string) bool {
	return name != "" &&
		regexp.MustCompile(`\b(class|struct|interface|enum|trait|type|new|constructor|module|package|namespace)\b[^\n(]*[^\pL\pN_]`+
			regexp.QuoteMeta(name)+`([^\pL\pN_]|$)`).MatchString(code)
}

// definitionLines は、定義の行を、直前に続くコメントの行を付けて返す。行末のコメントも、行の全体を使うので入る。
//
// 行の範囲は、定義の全体の範囲（シンボルの範囲か、textDocument/definition の範囲）で決め、分からなければ名前のある行だけにする。
// コメントを除いて maxDefinitionLines 行を超えたら、残りの代わりに "…" の行を置く。
// 字下げは、どの行にも共通する分を除く。
// 直前のコメントの全体が言語サーバーの説明 text に既にあれば（describes）、コメントの行を付けない。
//
// req: FR-515
func (d *hoverDefinition) definitionLines(text string) []string {
	rg := d.name
	switch {
	case d.symbol != nil && d.symbol.Range != nil:
		rg = *d.symbol.Range
	case d.whole != nil:
		rg = *d.whole
	}
	at, comment := d.doc.lines.rangeFromLSP(rg, d.doc.enc), d.comment
	if top := commentTop(d.doc.lines, at.Start.Line, comment); describes(text, d.doc.lines[top:at.Start.Line], comment) {
		comment = [2]string{}
	}
	return definitionLines(d.doc.lines, at, comment)
}

// commentTop は、行 first の直前に続くコメントの行（comment の記号で囲む行）の最初の行を返す。無ければ first を返す。
func commentTop(ls lines, first int, comment [2]string) int {
	for first > 0 && isComment(ls[first-1], comment) {
		first--
	}
	return first
}

// describes は、コメントの行 ls の中身（記号 marks を除いたもの）の全体が、言語サーバーの説明 text に既にあるかを返す。
//
// 空白と改行の違いは無視するが、説明の中の、行の始まりから行の終わりまでの並びと等しいときだけ、あるとみなす。
// 行の途中の一致で、短いコメント（"棚"）を、別の文（"棚の数を返す。"）の一部とみなさないためである。
// 言語サーバーは、Markdown の説明の記号をエスケープして返す（my\_value、&nbsp;）ので、解いたものとも比べる。
// 中身が空なら false を返す。
//
// req: FR-515
func describes(text string, ls []string, marks [2]string) bool {
	squash := func(s string) string { return strings.Join(strings.Fields(s), "") }
	var want strings.Builder
	for _, l := range ls {
		l = strings.TrimSpace(l)
		want.WriteString(squash(strings.TrimSuffix(strings.TrimPrefix(l, marks[0]), marks[1])))
	}
	if want.Len() == 0 {
		return false
	}
	for _, t := range []string{text, html.UnescapeString(markdownEscape.ReplaceAllString(text, "$1"))} {
		have := strings.Split(t, "\n")
		for i := range have {
			rest := want.String()
			for _, l := range have[i:] {
				var ok bool
				if rest, ok = strings.CutPrefix(rest, squash(l)); !ok {
					break
				}
				if rest == "" {
					return true
				}
			}
		}
	}
	return false
}

// markdownEscape は、Markdown のバックスラッシュのエスケープ（ASCII の記号の前のもの）である。
var markdownEscape = regexp.MustCompile("\\\\([!-/:-@\\[-`{-~])")

// definitionLines は、ls のうち範囲 rg のある行と、直前に続くコメントの行（comment の記号で囲む行）を返す（hoverDefinition.definitionLines の doc）。
func definitionLines(ls lines, rg ext.Range, comment [2]string) []string {
	first, last := rg.Start.Line, rg.End.Line
	if last > first && rg.End.Byte == 0 {
		last--
	}
	var out []string
	for _, l := range ls[commentTop(ls, first, comment):min(last+1, first+maxDefinitionLines)] {
		out = append(out, strings.TrimRight(l, " \t\r"))
	}
	out = dedent(out)
	if last+1 > first+maxDefinitionLines {
		out = append(out, "…")
	}
	return out
}

// isComment は、行 line の全体が、記号 marks（前と後ろ）のコメントかを返す。前の記号が空なら false を返す。
func isComment(line string, marks [2]string) bool {
	line = strings.TrimSpace(line)
	return marks[0] != "" && len(line) >= len(marks[0])+len(marks[1]) &&
		strings.HasPrefix(line, marks[0]) && strings.HasSuffix(line, marks[1])
}

// dedent は、空の行を除くすべての行に共通する、先頭の空白を除く。
func dedent(ls []string) []string {
	common, seen := "", false
	for _, l := range ls {
		if l == "" {
			continue
		}
		indent := l[:len(l)-len(strings.TrimLeft(l, " \t"))]
		if !seen {
			common, seen = indent, true
			continue
		}
		for !strings.HasPrefix(indent, common) {
			common = common[:len(common)-1]
		}
	}
	for i, l := range ls {
		ls[i] = strings.TrimPrefix(l, common)
	}
	return ls
}
