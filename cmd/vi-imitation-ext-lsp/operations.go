package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/ext/server"
)

// 段階 3 で足した本体の操作（基本設計 5.5）のうち、参照の一覧、シンボルの一覧、名前の変更を処理する。
// 一覧は、ファジーファインダーの部品で選ばせ、選んだ項目へ editor/open で移る（FR-418。finder.go）。候補が 1 つなら一覧を出さずに移る（FR-419）。

// documentRangeFormattingParams は、textDocument/rangeFormatting の params である（LSP 3.17）。
type documentRangeFormattingParams struct {
	TextDocument textDocumentIdentifier `json:"textDocument"`
	Range        lspRange               `json:"range"`
	Options      formattingOptions      `json:"options"`
}

// referenceParams は、textDocument/references の params である。宣言も含める。
type referenceParams struct {
	TextDocument textDocumentIdentifier `json:"textDocument"`
	Position     lspPosition            `json:"position"`
	Context      struct {
		IncludeDeclaration bool `json:"includeDeclaration"`
	} `json:"context"`
}

// documentSymbolParams は、textDocument/documentSymbol の params である。
type documentSymbolParams struct {
	TextDocument textDocumentIdentifier `json:"textDocument"`
}

// documentSymbol は、textDocument/documentSymbol の結果の DocumentSymbol と SymbolInformation を 1 つの型で読む。
// DocumentSymbol は range、selectionRange、children を、SymbolInformation は location を持つ（LSP 3.17）。
type documentSymbol struct {
	Name string `json:"name"`
	Kind int    `json:"kind"`
	// Range は、定義の全体の範囲である。名前の部分だけを入れる言語サーバーもある（pyright 1.1.410 の変数）。
	Range          *lspRange        `json:"range"`
	SelectionRange *lspRange        `json:"selectionRange"`
	Children       []documentSymbol `json:"children"`
	Location       *struct {
		URI   string    `json:"uri"`
		Range *lspRange `json:"range"`
	} `json:"location"`
	ContainerName string `json:"containerName"`
}

// workspaceSymbolParams は、workspace/symbol の params である。
type workspaceSymbolParams struct {
	Query string `json:"query"`
}

// renameParams は、textDocument/rename の params である。
type renameParams struct {
	TextDocument textDocumentIdentifier `json:"textDocument"`
	Position     lspPosition            `json:"position"`
	NewName      string                 `json:"newName"`
}

// workspaceEdit は、WorkspaceEdit のうち、文書の編集（changes と documentChanges の TextDocumentEdit）を読む。
// ファイルの作成、名前の変更、削除（documentChanges の kind のあるもの）は読まず、hasResourceOps で知らせる。
type workspaceEdit struct {
	Changes         map[string][]textEdit `json:"changes"`
	DocumentChanges []json.RawMessage     `json:"documentChanges"`
}

// textDocumentEdit は、TextDocumentEdit である。
type textDocumentEdit struct {
	Kind         string                          `json:"kind"`
	TextDocument versionedTextDocumentIdentifier `json:"textDocument"`
	Edits        []textEdit                      `json:"edits"`
}

// fileEdits は、workspaceEdit を、URI ごとの編集にまとめる。ファイルの作成などの操作を含めば resourceOps は true である。
func (w *workspaceEdit) fileEdits() (edits map[string][]textEdit, resourceOps bool, err error) {
	edits = map[string][]textEdit{}
	for uri, es := range w.Changes {
		edits[uri] = append(edits[uri], es...)
	}
	for _, raw := range w.DocumentChanges {
		var e textDocumentEdit
		if err := json.Unmarshal(raw, &e); err != nil {
			return nil, false, err
		}
		if e.Kind != "" {
			resourceOps = true
			continue
		}
		edits[e.TextDocument.URI] = append(edits[e.TextDocument.URI], e.Edits...)
	}
	return edits, resourceOps, nil
}

// symbolKindNames は、SymbolKind の名前である（LSP 3.17 の 1 から 26）。
var symbolKindNames = []string{
	"", "file", "module", "namespace", "package", "class", "method", "property", "field", "constructor",
	"enum", "interface", "function", "variable", "constant", "string", "number", "boolean", "array",
	"object", "key", "null", "enumMember", "struct", "event", "operator", "typeParameter",
}

func symbolKindName(k int) string {
	if k > 0 && k < len(symbolKindNames) {
		return symbolKindNames[k]
	}
	return fmt.Sprint(k)
}

// listResult は、一覧の操作の結果である。
type listResult struct {
	// title は、ファインダーの見出しである。none は、候補が無いときの知らせである。
	title, none string
	targets     []target
	// labels は、ファインダーの項目の表示である（targets と同じ添字）。絞り込みもこの文字列で行う。
	labels []string
}

// runList は、一覧の操作の結果を collect で集め、ファインダーで選ばせ、選んだ候補へ移る（基本設計 5.5、6.3）。
// 集めるのに失敗したら、failText に理由を付けて知らせる。
// 候補が無ければ none を知らせ、1 つなら一覧を出さずにその候補へ移り（FR-419）、2 つ以上ならファインダーを開く（FR-418）。
//
// sync が false なら、受け付けたことだけを ok で応答し、集めて選ばせるのは後から行う。API 0.58.0 からの本体は、false で頼まない。
// sync が true なら、集め終えてから応答する（FR-19）。本体は、再生中でなくても、窓が出るまでに打ったキーをファインダーへ渡すために、
// 一覧の操作を true で頼む（FR-530）。
// 候補が 1 つなら、その候補への移動を応答の open で返す。候補が無ければ、そのことを知らせて ok を false にし、再生を止める。
// 2 つ以上なら、ファインダーを開いてから ok で応答する。本体は応答を待つ間に popup/open を処理してポップアップへフォーカスを移し、
// 再生の残りのキー（記録したときにファインダーへ打った絞り込みの文字と <CR>）をポップアップへ渡す（ファジーファインダーの拡張機能と同じ。#246）。
// 開けなければ ok を false にする。
//
// req: FR-418, FR-419, FR-19
func (x *extension) runList(ctx context.Context, p *ext.ProviderInvokeParams, reply func(ext.ProviderInvokeResult, error), method, failText string,
	collect func(ctx context.Context) (listResult, error),
) {
	token := p.WindowToken // p は、ハンドラーが戻るまでの間だけ読める
	if p.Sync {
		go func() {
			wctx, cancel := context.WithTimeout(ctx, x.requestTimeout)
			defer cancel()
			res, err := collect(wctx)
			if err != nil {
				x.logf("%s: %v", method, err)
				x.showMessage(ext.MessageError, fmt.Sprintf("%s: %v", failText, err))
				reply(ext.ProviderInvokeResult{OK: false}, nil)
				return
			}
			switch len(res.targets) {
			case 0:
				x.showMessage(ext.MessageInfo, res.none)
				reply(ext.ProviderInvokeResult{OK: false}, nil)
			case 1:
				open := res.targets[0].open
				reply(ext.ProviderInvokeResult{OK: true, Open: &open}, nil)
			default:
				reply(ext.ProviderInvokeResult{OK: x.openList(res, token)}, nil)
			}
		}()
		return
	}
	reply(ext.ProviderInvokeResult{OK: true}, nil)
	go func() {
		ctx, cancel := x.background()
		defer cancel()
		res, err := collect(ctx)
		if err != nil {
			x.logf("%s: %v", method, err)
			x.showMessage(ext.MessageError, fmt.Sprintf("%s: %v", failText, err))
			return
		}
		switch len(res.targets) {
		case 0:
			x.showMessage(ext.MessageInfo, res.none)
		case 1:
			x.open(res.targets[0].open, res.title+"の項目へ移れない")
		default:
			x.openList(res, token)
		}
	}()
}

// references は、本体の操作 references を処理する（基本設計 5.5）。
// カーソル位置で textDocument/references を送り、受け付けたことだけを ok で応答する。
// 結果の場所をファインダーで選ばせ、選んだ場所へ移る。項目は「根からのパス:行:列: 行の中身」である。
// 候補が 1 つなら一覧を出さずに移る。再生中（sync）の扱いは runList にある。
//
// req: FR-94, FR-19, FR-418, FR-419
func (x *extension) references(ctx context.Context, _ *server.Buffer, p *ext.ProviderInvokeParams, reply func(ext.ProviderInvokeResult, error)) {
	cursor := p.Cursor
	r, err := x.sendFor(p, "参照の一覧", lspReferences,
		func(c *serverCapabilities) bool { return provides(c.ReferencesProvider) },
		func(uri string, ls lines, enc encoding) any {
			rp := referenceParams{TextDocument: textDocumentIdentifier{URI: uri}, Position: ls.toLSP(cursor, enc)}
			rp.Context.IncludeDeclaration = true
			return rp
		})
	if err != nil {
		reply(ext.ProviderInvokeResult{OK: false}, nil)
		return
	}
	x.runList(ctx, p, reply, lspReferences, "参照の一覧を得られない", func(ctx context.Context) (listResult, error) {
		targets, err := x.locationTargets(ctx, r)
		if err != nil {
			return listResult{}, err
		}
		labels := make([]string, len(targets))
		for i, t := range targets {
			labels[i] = r.c.listPath(t.file) + t.where
			if len(t.lines) > 0 {
				labels[i] += ": " + strings.TrimSpace(t.lines[0])
			}
		}
		return listResult{title: "参照", none: "参照が見つからない", targets: targets, labels: labels}, nil
	})
}

// documentSymbols は、本体の操作 documentSymbols を処理する（基本設計 5.5）。
// textDocument/documentSymbol の結果（DocumentSymbol の木か SymbolInformation の列）を、
// 「親.名前 (種類) 行」の列にしてファインダーで選ばせ、選んだシンボルへ移る。候補が 1 つなら一覧を出さずに移る。
// 再生中（sync）の扱いは runList にある。
//
// req: FR-94, FR-19, FR-418, FR-419
func (x *extension) documentSymbols(ctx context.Context, _ *server.Buffer, p *ext.ProviderInvokeParams, reply func(ext.ProviderInvokeResult, error)) {
	r, err := x.sendFor(p, "シンボルの一覧", lspDocumentSymbol,
		func(c *serverCapabilities) bool { return provides(c.DocumentSymbolProvider) },
		func(uri string, _ lines, _ encoding) any {
			return documentSymbolParams{TextDocument: textDocumentIdentifier{URI: uri}}
		})
	if err != nil {
		reply(ext.ProviderInvokeResult{OK: false}, nil)
		return
	}
	x.runList(ctx, p, reply, lspDocumentSymbol, "シンボルの一覧を得られない", func(ctx context.Context) (listResult, error) {
		var syms []documentSymbol
		if err := r.wait(ctx, &syms); err != nil {
			return listResult{}, err
		}
		return listResult{title: "シンボル", none: "シンボルが無い", targets: symbolTargets(r, syms)}, nil
	})
}

// symbolTargets は、documentSymbol の列を、問い合わせた文書の中の移動の候補にする。木は深さ優先で平らにする。
func symbolTargets(r *request, syms []documentSymbol) []target {
	var out []target
	var walk func(prefix string, ss []documentSymbol)
	walk = func(prefix string, ss []documentSymbol) {
		for _, s := range ss {
			var start *lspPosition
			switch {
			case s.SelectionRange != nil:
				start = &s.SelectionRange.Start
			case s.Location != nil && s.Location.Range != nil:
				start = &s.Location.Range.Start
			}
			name := prefix + s.Name
			if prefix == "" && s.ContainerName != "" {
				name = s.ContainerName + "." + s.Name
			}
			if start != nil {
				at, _ := r.lines.fromLSP(*start, r.enc)
				id, v := r.buffer, r.version
				out = append(out, target{
					open:  ext.EditorOpenParams{Buffer: &id, Version: &v, Position: &at, Focus: true},
					label: fmt.Sprintf("%s (%s) %d", name, symbolKindName(s.Kind), at.Line+1),
					file:  r.path, where: fmt.Sprintf(":%d:%d", at.Line+1, at.Byte+1),
				})
			}
			walk(name+".", s.Children)
		}
	}
	walk("", syms)
	return out
}

// workspaceSymbols は、本体の操作 workspaceSymbols を処理する（基本設計 5.5）。
// 問い合わせの文字列は、コマンドラインの引数（:workspaceSymbols 名前）か、無ければカーソルの位置の単語にする。
// workspace/symbol の結果を「パス:行:列: 親.名前 (種類)」の列（workspaceSymbolLabel）にしてファインダーで選ばせ、選んだシンボルへ移る。
// 候補が 1 つなら一覧を出さずに移る。再生中（sync）の扱いは runList にある。
//
// ファインダーの入力の行は、言語サーバーへ問い合わせ直さず、最初の問い合わせの結果を絞り込むだけにする（#670 の決め）。
// 入力のたびに問い合わせ直すと、結果の並びと件数が言語サーバーの探し方（gopls と pyright で違う）で変わり、
// 参照と文書のシンボルの一覧と絞り込み方がそろわないためである。
//
// req: FR-94, FR-19, FR-418, FR-419
func (x *extension) workspaceSymbols(ctx context.Context, b *server.Buffer, p *ext.ProviderInvokeParams, reply func(ext.ProviderInvokeResult, error)) {
	query := strings.TrimSpace(providerArgs(p).Text)
	if query == "" && b != nil {
		query = wordAt(b.Line(p.Cursor.Line), p.Cursor.Byte)
	}
	r, err := x.sendFor(p, "ワークスペースのシンボルの一覧", lspWorkspaceSymbol,
		func(c *serverCapabilities) bool { return provides(c.WorkspaceSymbolProvider) },
		func(string, lines, encoding) any { return workspaceSymbolParams{Query: query} })
	if err != nil {
		reply(ext.ProviderInvokeResult{OK: false}, nil)
		return
	}
	x.runList(ctx, p, reply, lspWorkspaceSymbol, "シンボルの一覧を得られない", func(ctx context.Context) (listResult, error) {
		var syms []documentSymbol
		if err := r.wait(ctx, &syms); err != nil {
			return listResult{}, err
		}
		var targets []target
		var labels []string
		for _, s := range syms {
			if s.Location == nil {
				continue
			}
			path, ok := uriToPath(s.Location.URI)
			if !ok {
				continue
			}
			var pos lspPosition
			if s.Location.Range != nil {
				pos = s.Location.Range.Start
			}
			t := r.c.resolve(r, path, pos, nil)
			name := s.Name
			if s.ContainerName != "" {
				name = s.ContainerName + "." + name
			}
			labels = append(labels, workspaceSymbolLabel(r.c.listPath(t.file), t.where, name, s.Kind))
			t.label = fmt.Sprintf("%s (%s) %s", name, symbolKindName(s.Kind), t.label)
			targets = append(targets, t)
		}
		return listResult{
			title: fmt.Sprintf("シンボル %q", query), none: fmt.Sprintf("シンボル %q が見つからない", query), targets: targets, labels: labels,
		}, nil
	})
}

// workspaceSymbolLabel は、ワークスペースのシンボルの一覧の項目の表示「パス:行:列: 親.名前 (種類)」を作る。
// path は listPath で縮めたパス、where は ":行:列" である。
// 位置を名前の前に置き（参照の一覧と、ファジーファインダーの検索の結果と同じ形）、長い名前でも行と列がポップアップの幅で切れないようにする。
func workspaceSymbolLabel(path, where, name string, kind int) string {
	return fmt.Sprintf("%s%s: %s (%s)", path, where, name, symbolKindName(kind))
}

// wordAt は、line のバイト位置 at にある識別子（文字、数字、_ の並び）を返す。無ければ空である。
func wordAt(line string, at int) string {
	isWord := func(r rune) bool { return r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r) }
	if at > len(line) {
		at = len(line)
	}
	start := at
	for start > 0 {
		r, n := utf8.DecodeLastRuneInString(line[:start])
		if !isWord(r) {
			break
		}
		start -= n
	}
	end := at
	for end < len(line) {
		r, n := utf8.DecodeRuneInString(line[end:])
		if !isWord(r) {
			break
		}
		end += n
	}
	return line[start:end]
}

// rename は、本体の操作 rename を処理する（基本設計 5.5）。
// 新しい名前はコマンドラインの引数（:rename 新しい名前）で受け取る。本体の既定のキー <leader>ln と、利用者が設定の keymap で
// 操作 rename を割り当てたキーは、コマンドラインに :rename と現在の名前を入れて止まる（#659、#726）。
// :rename を引数なしで打ったときは、引数の渡し方を知らせて失敗する。
//
// 新しい名前がカーソルの位置の識別子と同じなら、言語サーバーへ問い合わせず、何も変えていないことを知らせて成功にする（<leader>ln の後に
// そのまま <CR> を打ったとき）。同じ名前を問い合わせると、gopls v0.25.0 は誤り（old and new names are the same）を返し、pyright は中身の
// 変わらない編集を参照の全部に返すので、開いていないファイルまで開いて書き出すことになる（2026-12-29 に確かめた）。
//
// textDocument/rename の WorkspaceEdit を、文書ごとのトランザクションにして buffer/edit で適用する。
// 編集が、この拡張機能が同期していないファイル（本体で開いていないファイル）に及ぶときは、そのファイルを editor/open（focus が false）で
// 本体の画面に出さないバッファとして開いてから編集し、buffer/save で書き出させる（FR-109。基本設計 4.4、6.3）。
// 本体は書き出した後にそのバッファを閉じ、変えたファイルの一覧をメッセージの行に出す。
//
// 名前の変更は、全部のファイルを変えるか、何も変えないかにする（rename.go。一部のファイルだけを変えると、コードが壊れたまま残るため）。
// 編集を始める前に、対象のファイルをすべて開き、編集できるか（開けない、編集の禁止、外で変更された）を確かめ、
// 1 つでもだめなら何も変えずに、理由のファイルを知らせる。確かめた後の適用の途中で断られたら、それまでに変えたバッファを元に戻す。
// ファイルの作成などを含むときも、何も適用せずに知らせる。
//
// sync が true（マクロとドットリピートの再生中）なら、結果がそろってから応答し、問い合わせたバッファの編集を応答の transaction で返す
// （基本設計 6 章の冒頭。後から buffer/edit で届けると、再生の次の操作でバージョン番号が進んだ後に届いて破棄される）。
// 他のバッファの編集は、応答の前に buffer/edit で適用する（本体は応答を待つ間も buffer/edit を処理する）。途中で断られたら元に戻して、
// 問い合わせたバッファも変えずに応答する。
// 結果を得られないか適用できなければ、ok を false にして再生を止める。
//
// req: FR-94, FR-19, FR-109, FR-520
func (x *extension) rename(ctx context.Context, b *server.Buffer, p *ext.ProviderInvokeParams, reply func(ext.ProviderInvokeResult, error)) {
	newName := strings.TrimSpace(providerArgs(p).Text)
	if newName == "" {
		x.showMessage(ext.MessageWarning, "新しい名前を :rename 新しい名前 で渡す")
		reply(ext.ProviderInvokeResult{OK: false}, nil)
		return
	}
	if b != nil && wordAt(b.Line(p.Cursor.Line), p.Cursor.Byte) == newName {
		x.showMessage(ext.MessageInfo, fmt.Sprintf("名前が %s のままなので、何も変えていない", newName))
		reply(ext.ProviderInvokeResult{OK: true}, nil)
		return
	}
	cursor := p.Cursor
	r, err := x.sendFor(p, "名前の変更", lspRename,
		func(c *serverCapabilities) bool { return provides(c.RenameProvider) },
		func(uri string, ls lines, enc encoding) any {
			return renameParams{TextDocument: textDocumentIdentifier{URI: uri}, Position: ls.toLSP(cursor, enc), NewName: newName}
		})
	if err != nil {
		reply(ext.ProviderInvokeResult{OK: false}, nil)
		return
	}
	if p.Sync {
		go func() {
			plan, ok := x.renameResult(ctx, r)
			if !ok {
				reply(ext.ProviderInvokeResult{OK: false}, nil)
				return
			}
			// 問い合わせたバッファの編集は応答で返し、他のバッファの編集は応答の前に適用する。
			var own *ext.Transaction
			rest := plan.targets[:0:0]
			for _, t := range plan.targets {
				if t.params.Buffer == r.buffer && own == nil {
					tx := t.params.Transaction
					own = &tx
					continue
				}
				rest = append(rest, t)
			}
			bctx, cancel := x.background()
			defer cancel()
			restPlan := &renamePlan{targets: rest, opened: plan.opened, root: plan.root}
			if !x.applyRename(bctx, restPlan) {
				reply(ext.ProviderInvokeResult{OK: false}, nil)
				return
			}
			reply(ext.ProviderInvokeResult{OK: true, Transaction: own}, nil)
			if len(plan.targets) > 0 {
				x.finishRename(bctx, restPlan, len(plan.targets), newName)
			}
		}()
		return
	}
	reply(ext.ProviderInvokeResult{OK: true}, nil)
	go func() {
		ctx, cancel := x.background()
		defer cancel()
		plan, ok := x.renameResult(ctx, r)
		if ok && len(plan.targets) > 0 && x.applyRename(ctx, plan) {
			x.finishRename(ctx, plan, len(plan.targets), newName)
		}
	}()
}

// renameEdits は、WorkspaceEdit を、同期している文書ごとの名前の変更の対象（buffer/edit の params と、編集の前の行）にする。
// 同期していないファイルの編集は、パスごとに unopened に入れて返す（呼び出し側が本体に開かせる。openForRename）。
// ファイルでない URI か、ファイルの作成などを含めば誤りを返す。
func (c *client) renameEdits(w *workspaceEdit, enc encoding) ([]renameTarget, map[string][]textEdit, error) {
	byURI, resourceOps, err := w.fileEdits()
	if err != nil {
		return nil, nil, err
	}
	if resourceOps {
		return nil, nil, errors.New("ファイルの作成、名前の変更、削除を含む")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	var out []renameTarget
	unopened := map[string][]textEdit{}
	for _, uri := range slices.Sorted(maps.Keys(byURI)) {
		path, ok := uriToPath(uri)
		if !ok {
			return nil, nil, fmt.Errorf("ファイルでない URI を含む: %s", uri)
		}
		d := c.docByPath(path)
		if d == nil {
			unopened[path] = append(unopened[path], byURI[uri]...)
			continue
		}
		cur := d.current()
		t := formattingTransaction(cur.lines, d.finalNewline, cur.version, byURI[uri], enc)
		if t != nil {
			out = append(out, renameTarget{
				params: ext.BufferEditParams{Buffer: d.buffer, Transaction: *t}, path: d.path, before: cur.lines,
			})
		}
	}
	return out, unopened, nil
}
