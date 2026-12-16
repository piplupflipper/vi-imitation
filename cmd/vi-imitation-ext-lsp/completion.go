package main

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/ext/server"
)

// この節は、インサートモードの補完（completion/request）と、候補の解決（completion/resolve）に答える
// （基本設計 6.3 の 2/2 の「LSP の拡張機能の側」。FR-430〜FR-432）。
//
// どのハンドラーも、ext/server のメッセージを処理する goroutine の上では言語サーバーへ送るだけにし、応答は別の goroutine で待つ
// （非同期のハンドラー。6 章の冒頭の取り決め）。本体の $/cancel で ctx が取り消されたら、request.wait が言語サーバーへ
// $/cancelRequest を送り、ctx.Err() で答える（ext/server が RequestCancelled の誤りにする）。

// LSP の CompletionTriggerKind。
const (
	completionInvoked                = 1
	completionTriggerCharacter       = 2
	completionTriggerForIncompletion = 3
)

// insertTextFormatSnippet は、LSP の InsertTextFormat の Snippet である。
const insertTextFormatSnippet = 2

// completionParams は、textDocument/completion の params である。
type completionParams struct {
	TextDocument textDocumentIdentifier `json:"textDocument"`
	Position     lspPosition            `json:"position"`
	Context      completionContext      `json:"context"`
}

// completionContext は、CompletionContext である。
type completionContext struct {
	TriggerKind      int    `json:"triggerKind"`
	TriggerCharacter string `json:"triggerCharacter,omitempty"`
}

// completionOptions は、サーバーの能力の completionProvider（CompletionOptions）のうち、使う項目である。
type completionOptions struct {
	TriggerCharacters []string `json:"triggerCharacters"`
	ResolveProvider   bool     `json:"resolveProvider"`
}

// completionOptions は、completionProvider を読む。言語サーバーが補完を持たなければ ok は false である。
func (c *serverCapabilities) completionOptions() (opts completionOptions, ok bool) {
	if !provides(c.CompletionProvider) {
		return opts, false
	}
	_ = json.Unmarshal(c.CompletionProvider, &opts)
	return opts, true
}

// completionItemDefaults は、CompletionList.itemDefaults のうち、申し出た項目（editRange、insertTextFormat、data）である。
type completionItemDefaults struct {
	EditRange        json.RawMessage `json:"editRange"`
	InsertTextFormat *int            `json:"insertTextFormat"`
	Data             json.RawMessage `json:"data"`
}

// completionList は、CompletionList である。候補は、解決のときに言語サーバーへそのまま返すので、JSON のまま持つ。
type completionList struct {
	IsIncomplete bool                    `json:"isIncomplete"`
	ItemDefaults *completionItemDefaults `json:"itemDefaults"`
	Items        []json.RawMessage       `json:"items"`
}

// lspCompletionItem は、CompletionItem のうち、使う項目である。
// AdditionalTextEdits は、解決の答えの「欄が無い」と「[]」を区別するため、JSON のまま読む（ext.CompletionResolveResult の Edits の doc）。
type lspCompletionItem struct {
	Label        string `json:"label"`
	LabelDetails *struct {
		Detail      string `json:"detail"`
		Description string `json:"description"`
	} `json:"labelDetails"`
	Kind                int             `json:"kind"`
	Detail              string          `json:"detail"`
	Documentation       json.RawMessage `json:"documentation"`
	SortText            string          `json:"sortText"`
	FilterText          string          `json:"filterText"`
	InsertText          string          `json:"insertText"`
	InsertTextFormat    *int            `json:"insertTextFormat"`
	TextEdit            json.RawMessage `json:"textEdit"`
	AdditionalTextEdits json.RawMessage `json:"additionalTextEdits"`
}

// lspEditRange は、TextEdit と InsertReplaceEdit（textEdit）、Range と { insert, replace } の組（itemDefaults.editRange）を 1 つの型で読む。
type lspEditRange struct {
	Range  *lspRange `json:"range"`
	Insert *lspRange `json:"insert"`
	// Start と End は、Range の形（itemDefaults.editRange）のときの範囲である。
	Start   *lspPosition `json:"start"`
	End     *lspPosition `json:"end"`
	NewText *string      `json:"newText"`
}

// span は、置き換える範囲を返す。TextEdit なら range、InsertReplaceEdit と { insert, replace } なら insert、Range なら自身である。
// 無ければ ok は false である。
//
// insertReplaceSupport を偽と名乗るので、言語サーバーは textEdit に InsertReplaceEdit を返さないはずだが、返されたら
// itemDefaults.editRange の { insert, replace } と同じく insert を使う（カーソルの後ろの語を消さない、blink.cmp と Neovim の既定の側）。
func (r *lspEditRange) span() (lspRange, bool) {
	switch {
	case r.Range != nil:
		return *r.Range, true
	case r.Insert != nil:
		return *r.Insert, true
	case r.Start != nil && r.End != nil:
		return lspRange{Start: *r.Start, End: *r.End}, true
	}
	return lspRange{}, false
}

// keptItem は、答えた候補 1 つについて、解決のために覚えるものである。
type keptItem struct {
	// raw は、completionItem/resolve に送る候補である（言語サーバーの答えの候補に、一覧の既定の data を補ったもの）。
	raw json.RawMessage
	// detail と documentation は、一覧の候補の detail と documentation である（言語サーバーが解決を持たないときに使う）。
	detail        string
	documentation json.RawMessage
}

// completionAnswer は、completion/request に答えた一覧 1 つである。
type completionAnswer struct {
	seq uint64
	// c は、答えた client である。解決の時点でバッファを同期している client が違えば、解決しない。
	c *client
	// languageID は、説明のコードの囲みの言語である。
	languageID string
	// items は、ID（添字の 10 進）から候補への表である。
	items []keptItem
}

// 解決のために覚える答えの数（仮）。
const (
	// maxAnswersPerAnchor は、1 つの起点（completionStore の doc）で覚える答えの数である。
	maxAnswersPerAnchor = 8
	// maxAnchors は、1 つのバッファで覚える起点の数である。
	maxAnchors = 8
)

// completionStore は、答えた一覧を、解決（completion/resolve）のために覚える。
//
// 一覧は、バッファごとに、問い合わせたカーソルの前の語の始まりの位置（起点。行とバイトの位置）で分けて持ち、起点ごとに Seq の大きい
// 直近の maxAnswersPerAnchor 個を、起点はバッファごとに最後に答えを足した順で直近の maxAnchors 個を持つ。
// 起点で分けるのは、2 つの client が同じバッファの別の所で打つとき、互いの答えを押し出さないためである（PR #680 のレビュー）。
// 本体は、途中までの答えの後は次の答えが届くまで前の答えの候補を出し続けるが、それは同じ語を打ち続ける間（同じ起点）である。
// 語の外へ出て新しい語を打ち始めれば、起点が変わり、前の起点の答えは本体ももう使わない。
//
// 問い合わせのハンドラー（ループ）が起点を決め、答えを足すのは応答を待つ goroutine、引くのは解決のハンドラー（ループ）なので、mu で守る。
type completionStore struct {
	mu   sync.Mutex
	bufs map[ext.BufferID][]*anchorAnswers
}

// anchorAnswers は、1 つの起点の答えである。answers は Seq の昇順である。
type anchorAnswers struct {
	at      ext.Position
	answers []*completionAnswer
}

// put は、バッファ id の起点 at の答え a を覚え、数の上限を超えた古いものを捨てる。
func (s *completionStore) put(id ext.BufferID, at ext.Position, a *completionAnswer) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.bufs == nil {
		s.bufs = make(map[ext.BufferID][]*anchorAnswers)
	}
	anchors := s.bufs[id]
	i := slices.IndexFunc(anchors, func(x *anchorAnswers) bool { return x.at == at })
	var aa *anchorAnswers
	if i >= 0 {
		aa = anchors[i]
		anchors = slices.Delete(anchors, i, i+1)
	} else {
		aa = &anchorAnswers{at: at}
	}
	// 最後に足した起点を末尾に置く。
	anchors = append(anchors, aa)
	if len(anchors) > maxAnchors {
		anchors = slices.Delete(anchors, 0, len(anchors)-maxAnchors)
	}
	s.bufs[id] = anchors
	// 応答は送った順に届くとは限らないので、Seq の順に差し込む。
	j, _ := slices.BinarySearchFunc(aa.answers, a.seq, func(x *completionAnswer, seq uint64) int { return cmp.Compare(x.seq, seq) })
	aa.answers = slices.Insert(aa.answers, j, a)
	if len(aa.answers) > maxAnswersPerAnchor {
		aa.answers = slices.Delete(aa.answers, 0, len(aa.answers)-maxAnswersPerAnchor)
	}
}

// lookup は、バッファ id の Seq が seq の答えの、ID が itemID の候補を返す。覚えていなければ ok は false である。
func (s *completionStore) lookup(id ext.BufferID, seq uint64, itemID string) (*completionAnswer, keptItem, bool) {
	n, err := strconv.Atoi(itemID)
	if err != nil {
		return nil, keptItem{}, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, aa := range s.bufs[id] {
		for _, a := range aa.answers {
			if a.seq == seq && n >= 0 && n < len(a.items) {
				return a, a.items[n], true
			}
		}
	}
	return nil, keptItem{}, false
}

// forget は、バッファ id の答えを捨てる。バッファを閉じたときと、同期する client から外したときに呼ぶ。
func (s *completionStore) forget(id ext.BufferID) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.bufs, id)
}

// hasCompletion は、言語サーバーが textDocument/completion に対応するかを返す。
func hasCompletion(c *serverCapabilities) bool { return provides(c.CompletionProvider) }

// hasCompletionResolve は、言語サーバーが completionItem/resolve に対応するかを返す。
func hasCompletionResolve(c *serverCapabilities) bool {
	opts, ok := c.completionOptions()
	return ok && opts.ResolveProvider
}

// completion は、completion/request に答える（FR-430、FR-431）。
//
// 言語サーバーが補完を持たないか稼働していなければ、ok を偽で答える。
// 契機が文字（character）で、その文字が言語サーバーの triggerCharacters に無ければ、言語サーバーへ送らずに候補 0 件で答える。
// 契機は、invoked（と知らない種類）を Invoked、character を TriggerCharacter、incomplete を TriggerForIncompleteCompletions で送る。
// 答えは completionResult で本体の候補の形にし、解決のために覚える。
//
// req: FR-430
func (x *extension) completion(ctx context.Context, b *server.Buffer, p *ext.CompletionRequestParams, reply func(ext.CompletionRequestResult, error)) {
	c := x.byBuffer[p.Buffer]
	if c == nil || p.Position.Line < 0 || p.Position.Line >= b.LineCount() {
		reply(ext.CompletionRequestResult{}, nil)
		return
	}
	line := b.Line(p.Position.Line)
	if p.Position.Byte < 0 || p.Position.Byte > len(line) {
		reply(ext.CompletionRequestResult{}, nil)
		return
	}
	caps, ok := c.readyCaps()
	if !ok {
		reply(ext.CompletionRequestResult{}, nil)
		return
	}
	opts, ok := caps.completionOptions()
	if !ok {
		reply(ext.CompletionRequestResult{}, nil)
		return
	}
	cc := completionContext{TriggerKind: completionInvoked}
	switch p.Trigger.Kind {
	case ext.CompletionTriggerCharacter:
		if !slices.Contains(opts.TriggerCharacters, p.Trigger.Character) {
			reply(ext.CompletionRequestResult{OK: true}, nil)
			return
		}
		cc = completionContext{TriggerKind: completionTriggerCharacter, TriggerCharacter: p.Trigger.Character}
	case ext.CompletionTriggerIncomplete:
		cc = completionContext{TriggerKind: completionTriggerForIncompletion}
	case ext.CompletionInvoked:
	}
	cursor := p.Position
	r, err := c.send(p.Buffer, p.Version, lspCompletion, hasCompletion, func(uri string, ls lines, enc encoding) any {
		return completionParams{TextDocument: textDocumentIdentifier{URI: uri}, Position: ls.toLSP(cursor, enc), Context: cc}
	})
	if err != nil {
		if !errors.Is(err, errNotReady) && !errors.Is(err, errUnsupported) {
			x.logf("%s: %v", lspCompletion, err)
		}
		reply(ext.CompletionRequestResult{}, nil)
		return
	}
	anchor := ext.Position{Line: cursor.Line, Byte: ext.CompletionWordStart(line, cursor.Byte)}
	seq := p.Seq
	go func() {
		wctx, cancel := context.WithTimeout(ctx, x.requestTimeout)
		defer cancel()
		var raw json.RawMessage
		if err := r.wait(wctx, &raw); err != nil {
			if ctx.Err() != nil {
				reply(ext.CompletionRequestResult{}, ctx.Err())
				return
			}
			x.logf("%s: %v", lspCompletion, err)
			reply(ext.CompletionRequestResult{}, nil)
			return
		}
		res, kept := completionResult(raw, r, cursor, opts.ResolveProvider, x.logf)
		x.completions.put(r.buffer, anchor, &completionAnswer{seq: seq, c: r.c, languageID: r.languageID, items: kept})
		reply(res, nil)
	}()
}

// completionCandidate は、答える前に絞り込んで並べる候補 1 つである。
type completionCandidate struct {
	item    ext.CompletionItem
	lsp     lspCompletionItem
	raw     json.RawMessage
	sortKey string
}

// completionResult は、textDocument/completion の答え raw（CompletionItem[]、CompletionList、null）を、問い合わせ r のカーソル cursor の
// 候補の答えにする（FR-431）。解決のために覚える候補（答えの候補と同じ添字）も返す。
//
//   - 入れる文字列は textEdit.newText、無ければ insertText、それも無ければ label。置き換える範囲は textEdit の範囲、無ければ一覧の既定の
//     editRange、それも無ければカーソルの前の語（ext.CompletionWordStart）の始まりからカーソルまで（lspEditRange.span）
//   - 範囲は、問い合わせた版の行（r.lines）で UTF-16 などの文字の位置からバイトの位置に直す（fromChar。サロゲートペアの間は文字の先頭へ、
//     行末より後ろは行末へ寄せる）。始まりと終わりがカーソルの行に無い（行をまたぐか別の行の）範囲、カーソルを含まない範囲、
//     空白かタブ文字を含む範囲の候補は捨てる
//   - スニペットの書式の候補と、入れる文字列が空の候補（本体の形で表せない）は捨てる
//   - 打った語（範囲の始まりからカーソルまで）と filterText（無ければ label）を ext.MatchCompletion で照合し、合わない候補を捨てる
//   - sortText（無ければ label）の昇順に並べ（同じものは答えの順）、ext.MaxCompletionItems 個を超えたら先頭のそれだけを
//     「候補は途中まで」として答える
//   - 追加の編集（additionalTextEdits）は editFromLSP で問い合わせた版の位置にし、ext.SortCompletionEdits で並べ直す。
//     ext.ValidateCompletionEdits を通らなければ、edits を空にして editsDropped を立て、記録に書く
//
// req: FR-431
func completionResult(
	raw json.RawMessage, r *request, cursor ext.Position, resolveProvider bool, logf func(string, ...any),
) (ext.CompletionRequestResult, []keptItem) {
	res := ext.CompletionRequestResult{OK: true}
	list, err := parseCompletionList(raw)
	if err != nil {
		logf("%s: invalid result: %v", lspCompletion, err)
		return ext.CompletionRequestResult{}, nil
	}
	res.Incomplete = list.IsIncomplete
	if cursor.Line < 0 || cursor.Line >= len(r.lines) || cursor.Byte < 0 || cursor.Byte > len(r.lines[cursor.Line]) {
		return res, nil
	}
	line := r.lines[cursor.Line]
	defaults := list.ItemDefaults
	if defaults == nil {
		defaults = &completionItemDefaults{}
	}
	var defaultRange *lspRange
	if len(defaults.EditRange) > 0 {
		var er lspEditRange
		if json.Unmarshal(defaults.EditRange, &er) == nil {
			if rg, ok := er.span(); ok {
				defaultRange = &rg
			}
		}
	}
	wordStart := ext.CompletionWordStart(line, cursor.Byte)
	var snippets, badRange int
	cands := make([]completionCandidate, 0, len(list.Items))
	for _, itemRaw := range list.Items {
		var it lspCompletionItem
		if err := json.Unmarshal(itemRaw, &it); err != nil || it.Label == "" {
			continue
		}
		format := it.InsertTextFormat
		if format == nil {
			format = defaults.InsertTextFormat
		}
		if format != nil && *format == insertTextFormatSnippet {
			snippets++
			continue
		}
		start, end := wordStart, cursor.Byte
		text := it.InsertText
		if text == "" {
			text = it.Label
		}
		var span *lspRange
		if len(it.TextEdit) > 0 && string(it.TextEdit) != "null" {
			var te lspEditRange
			if json.Unmarshal(it.TextEdit, &te) != nil {
				badRange++
				continue
			}
			rg, ok := te.span()
			if !ok || te.NewText == nil {
				badRange++
				continue
			}
			span, text = &rg, *te.NewText
		} else if defaultRange != nil {
			span = defaultRange
		}
		if span != nil {
			if span.Start.Line != cursor.Line || span.End.Line != cursor.Line {
				badRange++
				continue
			}
			start, end = fromChar(line, span.Start.Character, r.enc), fromChar(line, span.End.Character, r.enc)
		}
		if start > cursor.Byte || cursor.Byte > end || strings.ContainsAny(line[start:end], " \t") || text == "" {
			badRange++
			continue
		}
		filter := it.FilterText
		if ok, _ := ext.MatchCompletion(line[start:cursor.Byte], cmp.Or(filter, it.Label)); !ok {
			continue
		}
		item := ext.CompletionItem{
			Label:  oneLine(it.Label),
			Filter: filter,
			Start:  start,
			End:    end,
			Kind:   completionKindName(it.Kind),
		}
		if text != item.Label {
			item.Text = text
		}
		if it.LabelDetails != nil {
			item.LabelDetail = oneLine(it.LabelDetails.Detail)
			item.Description = oneLine(it.LabelDetails.Description)
		} else {
			item.Description = shortDetail(it.Detail)
		}
		item.Resolve = resolveProvider || it.Detail != "" || hasContent(it.Documentation)
		cands = append(cands, completionCandidate{item: item, lsp: it, raw: itemRaw, sortKey: cmp.Or(it.SortText, it.Label)})
	}
	if snippets > 0 || badRange > 0 {
		logf("%s: dropped %d snippet items and %d items whose range cannot be used", lspCompletion, snippets, badRange)
	}
	slices.SortStableFunc(cands, func(a, b completionCandidate) int { return strings.Compare(a.sortKey, b.sortKey) })
	if len(cands) > ext.MaxCompletionItems {
		cands = cands[:ext.MaxCompletionItems]
		res.Incomplete = true
	}
	res.Items = make([]ext.CompletionItem, len(cands))
	kept := make([]keptItem, len(cands))
	for i := range cands {
		cd := &cands[i]
		item := cd.item
		item.ID = strconv.Itoa(i)
		if edits, present := parseTextEdits(cd.lsp.AdditionalTextEdits); present && len(edits) > 0 {
			replace := item.Replace(cursor.Line)
			eds := completionEdits(r, edits)
			if err := ext.ValidateCompletionEdits(eds, &replace); err != nil {
				logf("%s: dropped the additional edits of %q: %v", lspCompletion, item.Label, err)
				item.EditsDropped = true
			} else {
				item.Edits = eds
			}
		}
		res.Items[i] = item
		kept[i] = keptItem{raw: withDefaultData(cd.raw, defaults.Data), detail: cd.lsp.Detail, documentation: cd.lsp.Documentation}
	}
	return res, kept
}

// parseCompletionList は、textDocument/completion の答え（CompletionItem[]、CompletionList、null）を読む。
func parseCompletionList(raw json.RawMessage) (completionList, error) {
	raw = bytes.TrimSpace(raw)
	var list completionList
	switch {
	case len(raw) == 0 || string(raw) == "null":
		return list, nil
	case raw[0] == '[':
		err := json.Unmarshal(raw, &list.Items)
		return list, err
	}
	err := json.Unmarshal(raw, &list)
	return list, err
}

// parseTextEdits は、additionalTextEdits を読む。欄が無いか null なら present は false である。読めなければ空の列にする。
func parseTextEdits(raw json.RawMessage) (edits []textEdit, present bool) {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || string(raw) == "null" {
		return nil, false
	}
	_ = json.Unmarshal(raw, &edits)
	return edits, true
}

// completionEdits は、問い合わせ r の版の LSP の追加の編集を、同じ版の位置の本体の編集にし、ext.SortCompletionEdits の順に並べる。
func completionEdits(r *request, edits []textEdit) []ext.Edit {
	out := make([]ext.Edit, 0, len(edits))
	for _, te := range edits {
		if e, ok := editFromLSP(r.lines, r.finalNewline, te, r.enc); ok {
			out = append(out, e)
		}
	}
	ext.SortCompletionEdits(out)
	return out
}

// withDefaultData は、候補 raw に data が無く、一覧の既定の data があれば、それを補った候補を返す（LSP 3.17 の itemDefaults の doc）。
func withDefaultData(raw, data json.RawMessage) json.RawMessage {
	if len(bytes.TrimSpace(data)) == 0 {
		return raw
	}
	var m map[string]json.RawMessage
	if json.Unmarshal(raw, &m) != nil {
		return raw
	}
	if _, ok := m["data"]; ok {
		return raw
	}
	m["data"] = data
	out, err := json.Marshal(m)
	if err != nil {
		return raw
	}
	return out
}

// hasContent は、JSON の値が、省略、null、空の文字列でないかを返す。
func hasContent(raw json.RawMessage) bool {
	s := string(bytes.TrimSpace(raw))
	return s != "" && s != "null" && s != `""`
}

// oneLine は、s の改行（\r\n、\n、\r）を空白に替える。
func oneLine(s string) string {
	if !strings.ContainsAny(s, "\r\n") {
		return s
	}
	return strings.NewReplacer("\r\n", " ", "\n", " ", "\r", " ").Replace(s)
}

// maxDetailRunes は、labelDetails の無い候補の detail を補足の欄に出すときの文字の数の上限である（仮）。
const maxDetailRunes = 40

// shortDetail は、detail の最初の行を、maxDetailRunes 文字まで（超えたら最後を … にして）にする。
// 文字の数は符号位置で数える（表示の幅は本体が一覧を描くときに測る）。
func shortDetail(detail string) string {
	first, _, _ := strings.Cut(strings.TrimSpace(detail), "\n")
	first = strings.TrimSpace(strings.TrimSuffix(first, "\r"))
	if utf8.RuneCountInString(first) <= maxDetailRunes {
		return first
	}
	rs := []rune(first)
	return string(rs[:maxDetailRunes-1]) + "…"
}

// completionKindName は、LSP の CompletionItemKind の値を、本体の種類の名前（ext.CompletionKinds）にする。知らない値は空にする。
func completionKindName(k int) string {
	if k >= 1 && k <= len(ext.CompletionKinds) {
		return ext.CompletionKinds[k-1]
	}
	return ""
}

// completionResolve は、completion/resolve に答える（FR-432）。
//
// 覚えた答えに params の Seq と ID の候補が無いか、答えた client がもうそのバッファを同期していなければ、ok を偽で答える。
// 言語サーバーが completionItem/resolve を持てば、覚えた候補を送り、その答えの detail、documentation、additionalTextEdits を使う
// （答えに detail か documentation が無ければ一覧の候補のものを使う）。持たなければ、一覧の候補の detail と documentation で説明を作り、
// 追加の編集は省く（本体は一覧の候補の edits を使う）。
// 解決の答えの additionalTextEdits は、欄が無いか null なら edits を省き、[] なら ext.NoCompletionEdits() にし、
// 編集があれば解決の版（params の Version）の位置にする。ext.ValidateCompletionEdits を通らなければ、空の配列にして editsDropped を立てる。
// 解決の答えの textEdit と insertText は本体へ送らない（ext.CompletionResolveResult の doc）。
//
// req: FR-432
func (x *extension) completionResolve(
	ctx context.Context, _ *server.Buffer, p *ext.CompletionResolveParams, reply func(ext.CompletionResolveResult, error),
) {
	a, it, ok := x.completions.lookup(p.Buffer, p.Seq, p.ID)
	c := x.byBuffer[p.Buffer]
	if !ok || c == nil || c != a.c {
		reply(ext.CompletionResolveResult{}, nil)
		return
	}
	caps, ok := c.readyCaps()
	if !ok {
		reply(ext.CompletionResolveResult{}, nil)
		return
	}
	if !hasCompletionResolve(&caps) {
		text, format := resolveDocumentation(a.languageID, it.detail, it.documentation)
		reply(ext.CompletionResolveResult{OK: true, Documentation: text, Format: format}, nil)
		return
	}
	r, err := c.send(p.Buffer, p.Version, lspCompletionResolve, hasCompletionResolve, func(string, lines, encoding) any { return it.raw })
	if err != nil {
		if !errors.Is(err, errNotReady) && !errors.Is(err, errUnsupported) {
			x.logf("%s: %v", lspCompletionResolve, err)
		}
		reply(ext.CompletionResolveResult{}, nil)
		return
	}
	go func() {
		wctx, cancel := context.WithTimeout(ctx, x.requestTimeout)
		defer cancel()
		var res *lspCompletionItem
		if err := r.wait(wctx, &res); err != nil || res == nil {
			if ctx.Err() != nil {
				reply(ext.CompletionResolveResult{}, ctx.Err())
				return
			}
			if err != nil {
				x.logf("%s: %v", lspCompletionResolve, err)
			}
			reply(ext.CompletionResolveResult{}, nil)
			return
		}
		reply(resolveResult(r, a.languageID, it, res, x.logf), nil)
	}()
}

// resolveResult は、completionItem/resolve の答え res を、解決の答えにする（completionResolve の doc）。
//
// req: FR-432
func resolveResult(r *request, languageID string, it keptItem, res *lspCompletionItem, logf func(string, ...any)) ext.CompletionResolveResult {
	detail := cmp.Or(res.Detail, it.detail)
	doc := res.Documentation
	if !hasContent(doc) {
		doc = it.documentation
	}
	text, format := resolveDocumentation(languageID, detail, doc)
	out := ext.CompletionResolveResult{OK: true, Documentation: text, Format: format}
	edits, present := parseTextEdits(res.AdditionalTextEdits)
	if !present {
		return out
	}
	eds := completionEdits(r, edits)
	if err := ext.ValidateCompletionEdits(eds, nil); err != nil {
		logf("%s: dropped the additional edits of %q: %v", lspCompletionResolve, res.Label, err)
		out.Edits, out.EditsDropped = ext.NoCompletionEdits(), true
		return out
	}
	out.Edits = &eds
	return out
}

// resolveDocumentation は、候補の detail と documentation から説明の本文を作る（基本設計 6.3 の 2/2 の「LSP の拡張機能の側」。FR-432）。
//
// documentation は、文字列なら平文（LSP 3.17 の CompletionItem.documentation の文字列は平文）、MarkupContent なら kind の形式にする。
// detail があれば、documentation が平文なら全体を平文にして detail を先頭の行に置き、そうでなければ detail を languageID を言語にした
// コードの囲みにして先頭に置く。間は空行にする。どちらも無ければ空を返す。
func resolveDocumentation(languageID, detail string, documentation json.RawMessage) (string, ext.PopupFormat) {
	var docText string
	docFormat := ext.PopupMarkdown
	if hasContent(documentation) {
		var s string
		if json.Unmarshal(documentation, &s) == nil {
			docText, docFormat = s, ext.PopupPlainText
		} else {
			t, f := hoverText(documentation)
			docText, docFormat = t, ext.PopupFormat(f)
		}
	}
	docText = strings.TrimSpace(docText)
	detail = strings.TrimSpace(detail)
	switch {
	case detail == "" && docText == "":
		return "", ""
	case detail == "":
		return docText, docFormat
	case docFormat == ext.PopupPlainText:
		return strings.TrimSpace(detail + "\n\n" + docText), ext.PopupPlainText
	}
	text := "```" + languageID + "\n" + detail + "\n```"
	if docText != "" {
		text += "\n\n" + docText
	}
	return text, ext.PopupMarkdown
}
