package main

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/ext/server"
	"github.com/piplupflipper/vi-imitation/internal/rpc"
)

// この節は、インサートモードの補完（completion/request）と、候補の解決（completion/resolve）に答える
// （基本設計 6.3 の 2/2 の「LSP の拡張機能の補完とシグネチャの応答」。FR-430〜FR-432）。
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
// insertReplaceSupport を真と名乗るので、言語サーバーは textEdit に InsertReplaceEdit を返しうる。そのときは itemDefaults.editRange の
// { insert, replace } と同じく insert を使う（カーソルの後ろの語を消さない、blink.cmp の既定の側。#683）。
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

// isInsert は、span が InsertReplaceEdit か { insert, replace } の組の insert の範囲を返すかを返す。
func (r *lspEditRange) isInsert() bool { return r.Range == nil && r.Insert != nil }

// wordOnly は、s が語の文字（ext.IsCompletionWordRune）だけでできているかを返す。空なら真である。
func wordOnly(s string) bool {
	return strings.IndexFunc(s, func(r rune) bool { return !ext.IsCompletionWordRune(r) }) < 0
}

// keptItem は、答えた候補 1 つについて、解決のために覚えるものである。
type keptItem struct {
	// raw は、completionItem/resolve に送る候補である（resolveItem で、言語サーバーの答えの候補から解決に要る項目だけを残し、
	// 一覧の既定の data を補ったもの）。言語サーバーが解決を持たないときと、言語サーバーのプロセスが終わった後は nil である。
	raw json.RawMessage
	// detail と documentation は、一覧の候補の detail と documentation である（言語サーバーが解決を持たないときと、
	// 解決の答えに無いときに使う）。
	detail        string
	documentation json.RawMessage
	// hasEdits は、一覧の候補が追加の編集を持っていたか（本体へ送ったか）である。
	hasEdits bool
}

// completionAnswer は、completion/request に答えた一覧 1 つである。
type completionAnswer struct {
	seq uint64
	// c は、答えた client である。解決の時点でバッファを同期している client が違えば、解決しない。
	c *client
	// p は、答えた言語サーバーのプロセスである。解決の時点で稼働しているプロセスが違えば（再起動した）、言語サーバーへ送らない
	// （候補の data は前のプロセスの状態を指すため。staleResolve）。
	p *proc
	// stale は、p が終わった（completionStore.dropProc）か、押し出した答えの控え（anchorAnswers の doc）であることを表す。mu で守る。
	stale bool
	// resolveProvider は、答えた時点で言語サーバーが completionItem/resolve を持っていたかである。
	resolveProvider bool
	// languageID は、説明のコードの囲みの言語である。
	languageID string
	// items は、ID（添字の 10 進）から候補への表である。
	items []keptItem
}

// 解決のために覚える答えの数（仮）。
const (
	// maxAnswersPerAnchor は、1 つの起点（completionStore の doc）で覚える答えの数である。
	// 解決に要るのは利用者がいま見ている一覧の答えで、問い合わせ直しを数回挟んでも 4 個で足りる（PR #684 のオーケストレータの決め）。
	// vtsls の 1000 個の答えを 8 起点ぶん覚えた拡張機能の RSS は、8 個で約 39 MB、4 個で約 26 MB だった。
	maxAnswersPerAnchor = 4
	// maxEvictedPerAnchor は、1 つの起点で、押し出した答えの控え（evicted）を覚える数である。
	maxEvictedPerAnchor = 16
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
//
// バッファを閉じたときと同期する client から外したとき（forget）は、そのバッファの世代を進める。問い合わせのハンドラーが送る時点の世代を
// 控え、応答が届いた時点で世代が違えば覚えない（答えを待つ間にバッファを閉じたとき、閉じた後に届いた答えを残さない。PR #684 のレビュー）。
// 言語サーバーのプロセスが終わったとき（dropProc）は、そのプロセスの答えの、言語サーバーへ送り返す候補（keptItem.raw）を捨てる。
type completionStore struct {
	mu   sync.Mutex
	bufs map[ext.BufferID][]*anchorAnswers
	// gens は、バッファごとの世代である。forget のたびに 1 進める。閉じたバッファの分も残す（数は開いたバッファの数だけである）。
	gens map[ext.BufferID]uint64
}

// gen は、バッファ id の今の世代を返す。問い合わせのハンドラー（ループ）が、送る前に控える。
func (s *completionStore) gen(id ext.BufferID) uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.gens[id]
}

// anchorAnswers は、1 つの起点の答えである。answers は Seq の昇順である。
//
// evicted は、maxAnswersPerAnchor を超えて押し出した答えの控えで、Seq の昇順に maxEvictedPerAnchor 個まで持つ。
// 控えは、候補ごとに一覧の候補が追加の編集を持っていたか（keptItem.hasEdits）だけを残し、送り返す候補と説明を捨てたものである。
// 押し出した答えの候補の解決には、再起動の後と同じ規則（staleResolve）で答える。控えを持たずに ok を偽で答えると、
// 追加の編集の要らない候補と、一覧の候補の追加の編集を当てた候補でも、本体が「追加の編集を当てられなかった」を知らせるためである。
type anchorAnswers struct {
	at      ext.Position
	answers []*completionAnswer
	evicted []*completionAnswer
}

// evict は、答え a を、押し出した答えの控えにする。
func evict(a *completionAnswer) *completionAnswer {
	items := make([]keptItem, len(a.items))
	for i, it := range a.items {
		items[i] = keptItem{hasEdits: it.hasEdits}
	}
	return &completionAnswer{
		seq: a.seq, c: a.c, p: a.p, stale: true, resolveProvider: a.resolveProvider, languageID: a.languageID, items: items,
	}
}

// put は、バッファ id の起点 at の答え a を覚え、数の上限を超えた古いものを捨てる。
// バッファの世代が gen（問い合わせを送った時点の世代）でなければ、覚えずに false を返す。
func (s *completionStore) put(id ext.BufferID, gen uint64, at ext.Position, a *completionAnswer) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.gens[id] != gen {
		return false
	}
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
	if n := len(aa.answers) - maxAnswersPerAnchor; n > 0 {
		for _, old := range aa.answers[:n] {
			e := evict(old)
			k, _ := slices.BinarySearchFunc(aa.evicted, e.seq, func(x *completionAnswer, seq uint64) int { return cmp.Compare(x.seq, seq) })
			aa.evicted = slices.Insert(aa.evicted, k, e)
		}
		aa.answers = slices.Delete(aa.answers, 0, n)
		if len(aa.evicted) > maxEvictedPerAnchor {
			aa.evicted = slices.Delete(aa.evicted, 0, len(aa.evicted)-maxEvictedPerAnchor)
		}
	}
	return true
}

// lookup は、バッファ id の Seq が seq の答えの、ID が itemID の候補を返す。覚えていなければ ok は false である。
// stale は、答えた言語サーバーのプロセスが終わった（dropProc）か、押し出した答えの控えかである。
func (s *completionStore) lookup(id ext.BufferID, seq uint64, itemID string) (a *completionAnswer, it keptItem, stale, ok bool) {
	n, err := strconv.Atoi(itemID)
	if err != nil {
		return nil, keptItem{}, false, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, aa := range s.bufs[id] {
		for _, list := range [][]*completionAnswer{aa.answers, aa.evicted} {
			for _, a := range list {
				if a.seq == seq && n >= 0 && n < len(a.items) {
					return a, a.items[n], a.stale, true
				}
			}
		}
	}
	return nil, keptItem{}, false, false
}

// forget は、バッファ id の答えを捨て、世代を進める。バッファを閉じたときと、同期する client から外したときに呼ぶ。
func (s *completionStore) forget(id ext.BufferID) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.bufs, id)
	if s.gens == nil {
		s.gens = make(map[ext.BufferID]uint64)
	}
	s.gens[id]++
}

// dropProc は、言語サーバーのプロセス p が終わったときに、p の答えの、言語サーバーへ送り返す候補を捨てる（client.watch が呼ぶ）。
// 答えそのもの（一覧の説明と、追加の編集を持っていたか）は残し、解決には staleResolve で答える。
func (s *completionStore) dropProc(p *proc) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, anchors := range s.bufs {
		for _, aa := range anchors {
			for _, a := range aa.answers {
				if a.p != p || a.stale {
					continue
				}
				a.stale = true
				for i := range a.items {
					a.items[i].raw = nil
				}
			}
		}
	}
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
	caps, _, ok := c.readyCaps()
	if !ok {
		reply(ext.CompletionRequestResult{}, nil)
		return
	}
	opts, ok := caps.completionOptions()
	if !ok {
		reply(ext.CompletionRequestResult{}, nil)
		return
	}
	gen := x.completions.gen(p.Buffer)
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
		res, kept := completionResult(raw, r, cursor, opts.ResolveProvider, r.c.snippets(), x.logf)
		if slices.ContainsFunc(res.Items, func(it ext.CompletionItem) bool { return listsImport(it.Edits, cursor.Line) }) {
			// 自動の import を一覧の候補に入れる言語サーバーである（pyright。staleResolve）。
			r.c.listImports.Store(true)
		}
		// 答えを待つ間にバッファを閉じたか別の client へ移したなら、覚えない（completionStore の doc）。本体への答えは返す
		// （本体は閉じたバッファの答えを捨てる）。
		x.completions.put(r.buffer, gen, anchor, &completionAnswer{
			seq: seq, c: r.c, p: r.proc, resolveProvider: opts.ResolveProvider, languageID: r.languageID, items: kept,
		})
		reply(res, nil)
	}()
}

// listsImport は、一覧の候補の追加の編集 edits に、import の行の追加とみなせる編集があるかを返す。cursorLine はカーソルの行である。
//
// みなすのは、カーソルと別の行への、改行を含む文字列の挿入（範囲の幅が 0）だけである。rust-analyzer 0.3.3162 は、use の行は解決でだけ
// 返すが、参照にする & と、フィールドの関数を呼ぶ ( の挿入を一覧の候補に入れる。式が複数の行にわたると、その挿入はカーソルと別の行に
// なるので、行だけでは見分けられない（2026-12-25 に実物で確かめた）。
// 既にある import の行への名前の挿入（pyright の "Dict, "）は、当てはまらないとみなす。このとき staleResolve は、知らせを出す側に答える。
func listsImport(edits []ext.Edit, cursorLine int) bool {
	return slices.ContainsFunc(edits, func(e ext.Edit) bool {
		return e.Range.Start == e.Range.End && e.Range.Start.Line != cursorLine && strings.Contains(e.Text, "\n")
	})
}

// resolveAdds は、解決の答え res が、一覧の候補 it に無い追加の編集を持つかを返す。挿入する文字列で比べる
// （位置は、一覧と解決の間に打った文字でずれうる）。
func resolveAdds(it keptItem, res *lspCompletionItem) bool {
	var list lspCompletionItem
	_ = json.Unmarshal(it.raw, &list)
	listed, _ := parseTextEdits(list.AdditionalTextEdits)
	got, _ := parseTextEdits(res.AdditionalTextEdits)
	return slices.ContainsFunc(got, func(g textEdit) bool {
		return !slices.ContainsFunc(listed, func(l textEdit) bool { return l.NewText == g.NewText })
	})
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
//     空白かタブ文字を含む範囲の候補は捨てる（スニペットの候補は、本体が文字の数で消すので、含んでよい。vscode-json-language-server は、
//     "my key" のような文字列の全体を範囲にする）。InsertReplaceEdit の insert でない範囲は、カーソルより後ろの部分が語の文字だけなら
//     終わりをカーソルに切り詰める（カーソルの後ろの語を消さない。語の文字でない文字を含むなら範囲のまま。#683）
//   - スニペットの書式の候補は、snippets（client.snippets）が真なら ext.CompletionItem.Snippet を真にして渡し、偽なら捨てる。本文は、
//     読まずにそのまま渡す（読めない本文は、本体が確定のときに知らせる）
//   - 入れる文字列が空の候補（本体の形で表せない）は捨てる
//   - 打った語（範囲の始まりからカーソルまで）と filterText（無ければ label）を ext.MatchCompletion で照合し、合わない候補を捨てる
//   - sortText（無ければ label）の昇順に並べ（同じものは答えの順）、ext.MaxCompletionItems 個を超えたら先頭のそれだけを
//     「候補は途中まで」として答える
//   - 追加の編集（additionalTextEdits）は editFromLSP で問い合わせた版の位置にし、ext.SortCompletionEdits で並べ直す。
//     ext.ValidateCompletionEdits を通らなければ、edits を空にして editsDropped を立て、記録に書く
//
// req: FR-431, FR-496
func completionResult(
	raw json.RawMessage, r *request, cursor ext.Position, resolveProvider, snippets bool, logf func(string, ...any),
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
	var defaultInsert bool
	if len(defaults.EditRange) > 0 {
		var er lspEditRange
		if json.Unmarshal(defaults.EditRange, &er) == nil {
			if rg, ok := er.span(); ok {
				defaultRange, defaultInsert = &rg, er.isInsert()
			}
		}
	}
	wordStart := ext.CompletionWordStart(line, cursor.Byte)
	var dropped, badRange int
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
		snippet := format != nil && *format == insertTextFormatSnippet
		if snippet && !snippets {
			dropped++
			continue
		}
		start, end := wordStart, cursor.Byte
		text := it.InsertText
		if text == "" {
			text = it.Label
		}
		var span *lspRange
		insertRange := false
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
			span, text, insertRange = &rg, *te.NewText, te.isInsert()
		} else if defaultRange != nil {
			span, insertRange = defaultRange, defaultInsert
		}
		if span != nil {
			if span.Start.Line != cursor.Line || span.End.Line != cursor.Line {
				badRange++
				continue
			}
			start, end = fromChar(line, span.Start.Character, r.enc), fromChar(line, span.End.Character, r.enc)
		}
		if start > cursor.Byte || cursor.Byte > end || (!snippet && strings.ContainsAny(line[start:end], " \t")) || text == "" {
			badRange++
			continue
		}
		// カーソルの後ろの語を消さない（blink.cmp の既定の completion.keyword.range の prefix に近い形。#683 のレビューの裁定要 2 と
		// 再レビューの必須へのオーケストレータの決め）。InsertReplaceEdit なら insert の範囲（span）をそのまま使う。ふつうの範囲は、
		// カーソルより後ろの部分が語の文字だけ（gopls の語の途中の os.pa|getcwd）なら終わりをカーソルに切り詰め、語の文字でない文字を
		// 含む（pyright の辞書のキーの d["ke|"] の閉じの引用符）なら言語サーバーの範囲のまま使う（切ると引用符が二重になる）。
		if !insertRange && wordOnly(line[cursor.Byte:end]) {
			end = cursor.Byte
		}
		filter := it.FilterText
		if ok, _ := ext.MatchCompletion(line[start:cursor.Byte], cmp.Or(filter, it.Label)); !ok {
			continue
		}
		item := ext.CompletionItem{
			Label:   oneLine(it.Label),
			Filter:  filter,
			Snippet: snippet,
			Start:   start,
			End:     end,
			Kind:    completionKindName(it.Kind),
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
	if dropped > 0 || badRange > 0 {
		logf("%s: dropped %d snippet items and %d items whose range cannot be used", lspCompletion, dropped, badRange)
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
		kept[i] = keptItem{detail: cd.lsp.Detail, documentation: cd.lsp.Documentation, hasEdits: len(item.Edits) > 0}
		if resolveProvider {
			kept[i].raw = resolveItem(cd.raw, defaults.Data)
		}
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

// resolveDropFields は、completionItem/resolve へ送り返す候補から除く項目である（覚える答えを小さくするため。PR #684 のレビュー）。
// ほかの項目（label、data、additionalTextEdits、textEdit、kind、detail、labelDetails、sortText、filterText、insertText、documentation、
// 知らない項目）は残す。言語サーバーは送られた候補から解決の答えを作り、どの項目を使うかは言語サーバーによるためである。
// pyright 1.1.410 は、additionalTextEdits の無い候補を送られると label から自動の import を作り直し、typing_extensions の DefaultDict に
// from typing import DefaultDict を返した（2026-12-16 の PR #684 の再レビュー）。
// 除く項目は、実物で、除いても解決の答えが変わらないことを確かめたものだけである（2026-12-16。元の候補を送った答えと、項目を除いた候補を
// 送った答えを比べた。pyright 1.1.410 の defaultd と、import os のあるファイルの pri の候補 17 個、vtsls 0.3.0 の helperF と
// document.getEl の候補 62 個）。
//
//   - commitCharacters: vtsls の 62 個の答えがすべて同じだった（pyright の候補は持たない）
//   - command: vtsls の 62 個の答えは、送った候補をそのまま返す command の欄だけが無くなり、ほかの欄（detail、documentation、
//     additionalTextEdits を含む）は同じだった。この拡張機能は解決の答えの command を使わない（基本設計 6.3 の 2/2 の「確定と追加の編集」）
//
// documentation も大きいが、pyright は送られた documentation をそのまま答えに入れ、除くと答えの documentation が空になったので残す。
var resolveDropFields = []string{"command", "commitCharacters"}

// resolveItem は、候補 raw から resolveDropFields の項目を除き、data が無く一覧の既定の data があればそれを補った候補を返す
// （LSP 3.17 の itemDefaults の doc）。読めなければ raw をそのまま返す。
func resolveItem(raw, data json.RawMessage) json.RawMessage {
	var out map[string]json.RawMessage
	if json.Unmarshal(raw, &out) != nil {
		return raw
	}
	for _, k := range resolveDropFields {
		delete(out, k)
	}
	if _, ok := out["data"]; !ok && len(bytes.TrimSpace(data)) > 0 {
		out["data"] = data
	}
	b, err := json.Marshal(out)
	if err != nil {
		return raw
	}
	return b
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
// 答えた言語サーバーのプロセスが終わったか、稼働しているプロセスが替わった（再起動した）か、答えを maxAnswersPerAnchor を超えて
// 押し出した（控えだけが残る）なら、言語サーバーへ送らずに staleResolve で答える。解決の答えを待つ間にプロセスが終わったときも、
// staleResolve で答える。言語サーバーが解決を持たず、押し出した答えなら、説明を空にし、追加の編集を省く。
//
// req: FR-432
func (x *extension) completionResolve(
	ctx context.Context, _ *server.Buffer, p *ext.CompletionResolveParams, reply func(ext.CompletionResolveResult, error),
) {
	a, it, stale, ok := x.completions.lookup(p.Buffer, p.Seq, p.ID)
	c := x.byBuffer[p.Buffer]
	if !ok || c == nil || c != a.c {
		reply(ext.CompletionResolveResult{}, nil)
		return
	}
	if !a.resolveProvider {
		// 押し出した答えの控えは説明を捨ててあるので、説明は空になる。追加の編集は、本体が持つ一覧の候補のものから変わらない。
		text, format := resolveDocumentation(a.languageID, it.detail, it.documentation)
		reply(ext.CompletionResolveResult{OK: true, Documentation: text, Format: format}, nil)
		return
	}
	answerStale := func() { reply(staleResolve(a.languageID, it, c.listImports.Load(), c.resolveAddsEdits.Load()), nil) }
	_, cur, ready := c.readyCaps()
	if stale || !ready || cur != a.p || it.raw == nil {
		x.logf("%s: the language server process that answered seq %d has exited; not resolving", lspCompletionResolve, p.Seq)
		answerStale()
		return
	}
	r, err := c.send(p.Buffer, p.Version, lspCompletionResolve, hasCompletionResolve, func(string, lines, encoding) any { return it.raw })
	if err != nil {
		if !errors.Is(err, errNotReady) && !errors.Is(err, errUnsupported) {
			x.logf("%s: %v", lspCompletionResolve, err)
		}
		if errors.Is(err, errNotReady) || errors.Is(err, rpc.ErrClosed) {
			// readyCaps の後に、答えたプロセスが終わった。
			answerStale()
			return
		}
		reply(ext.CompletionResolveResult{}, nil)
		return
	}
	if r.proc != a.p {
		// readyCaps の後に再起動した。
		_ = r.future.Cancel()
		answerStale()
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
			if errors.Is(err, rpc.ErrClosed) {
				// 解決を待つ間に、答えたプロセスが終わった。
				answerStale()
				return
			}
			reply(ext.CompletionResolveResult{}, nil)
			return
		}
		if resolveAdds(it, res) {
			// 一覧に無い追加の編集を解決で足す言語サーバーである（vtsls、rust-analyzer）。
			r.c.resolveAddsEdits.Store(true)
		}
		reply(resolveResult(r, a.languageID, it, res, x.logf), nil)
	}()
}

// staleResolve は、答えた言語サーバーのプロセスが終わった後（再起動した後を含む）の候補 it の解決の答えを返す（PR #684 のレビュー）。
//
// 候補の data は前のプロセスの状態（vtsls の cacheId など）を指すので、新しいプロセスへ completionItem/resolve を送っても、
// 説明も追加の編集も無い答えが返る（2026-12-16 のレビューが vtsls 0.3.0 で確かめた）。そのまま ok を真で答えると、本体は import を入れずに
// 候補を確定し、知らせも出さない。そこで、次のとおりに答える。
//
//   - この言語サーバーが自動の import を一覧の候補に入れる言語サーバーで（lists）、解決で一覧に無い追加の編集を足したことが無い（!adds）:
//     ok を真にし、一覧の説明を付け、edits を省く。本体は一覧の候補の edits のまま入れ（ext.CompletionResolveResult.Edits の doc）、
//     知らせを出さない。pyright は自動の import を一覧に入れ、解決でも同じものしか返さないので、import の候補は一覧の edits で足り、
//     追加の編集の無い候補（def、print など）は追加の編集を要らない
//   - それ以外で、一覧の候補が追加の編集を持っていた（rust-analyzer の &sval）: ok を偽にする。本体は一覧の候補の edits を当てたうえで、
//     「追加の編集を当てられなかった」を知らせる（ext.CompletionResolveResult.OK の doc）
//   - それ以外（vtsls と rust-analyzer の自動の import は解決の答えにだけある）: ok を真にし、一覧の説明と、edits を空の配列、
//     editsDropped を真で答える。本体は、追加の編集を当てずに候補を入れ、同じ知らせを出す（ext.CompletionItem.EditsDropped の doc）
//
// 解決で追加の編集が足されたかを決められないときは、知らせを出す側に答える。追加の編集が本当は要らない候補でも知らせが出るが、
// import が足りないかもしれないと知らせずに入れるよりよい（FR-424）。
// lists と adds は、その client の言語サーバーについて、これまでの答えで見たこと（client.listImports、client.resolveAddsEdits）である。
// 自動の import の一部だけを一覧に入れ、残りを解決で返す言語サーバーは、解決で足すのを 1 度見るまで、最初の場合と見分けられない。
//
// req: FR-432
func staleResolve(languageID string, it keptItem, lists, adds bool) ext.CompletionResolveResult {
	eager := lists && !adds
	if !eager && it.hasEdits {
		return ext.CompletionResolveResult{}
	}
	text, format := resolveDocumentation(languageID, it.detail, it.documentation)
	out := ext.CompletionResolveResult{OK: true, Documentation: text, Format: format}
	if !eager {
		out.Edits, out.EditsDropped = ext.NoCompletionEdits(), true
	}
	return out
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

// dataImage は、中身を data: の URL に埋め込んだ Markdown の画像である。端末には出せず、本体は文字のまま出すので、説明から除く。
// vscode-html-language-server と vscode-css-language-server は、対応するブラウザーを表す画像（約 1 KB の base64）を多くの説明に入れ、
// 除かないと、20 行の説明の窓がそれで埋まる（#821）。
// 画像でない ![ や閉じていない ( から後ろの文を消さないように、名前は改行を、URL は空白と改行をまたがせない。
var dataImage = regexp.MustCompile(`!\[[^\]\n]*\]\(data:[^)\s]*\) ?`)

// resolveDocumentation は、候補の detail と documentation から説明の本文を作る（基本設計 6.3 の 2/2 の「LSP の拡張機能の補完とシグネチャの応答」。FR-432）。
//
// documentation は、文字列なら平文（LSP 3.17 の CompletionItem.documentation の文字列は平文）、MarkupContent なら kind の形式にする。
// detail があれば、documentation が平文なら全体を平文にして detail を先頭の行に置き、そうでなければ detail を languageID を言語にした
// コードの囲みにして先頭に置く。間は空行にする。どちらも無ければ空を返す。
// Markdown の、data: の URL の画像は除く（dataImage）。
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
			if docFormat == ext.PopupMarkdown {
				docText = dataImage.ReplaceAllString(docText, "")
			}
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
