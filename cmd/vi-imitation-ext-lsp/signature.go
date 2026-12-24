package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/ext/server"
)

// この節は、インサートモードのシグネチャ（signatureHelp/request）に答える（基本設計 6.3 の 2/2 の「LSP の拡張機能の補完とシグネチャの応答」。FR-433）。
// 応答の待ち方と取り消しは、補完（completion.go）と同じである。

// LSP の SignatureHelpTriggerKind。
const (
	signatureInvoked          = 1
	signatureTriggerCharacter = 2
	signatureContentChange    = 3
)

// signatureHelpOptions は、サーバーの能力の signatureHelpProvider（SignatureHelpOptions）である。
type signatureHelpOptions struct {
	TriggerCharacters   []string `json:"triggerCharacters"`
	RetriggerCharacters []string `json:"retriggerCharacters"`
}

// signatureHelpOptions は、signatureHelpProvider を読む。言語サーバーがシグネチャを持たなければ ok は false である。
func (c *serverCapabilities) signatureHelpOptions() (opts signatureHelpOptions, ok bool) {
	if !provides(c.SignatureHelpProvider) {
		return opts, false
	}
	_ = json.Unmarshal(c.SignatureHelpProvider, &opts)
	return opts, true
}

// hasSignatureHelp は、言語サーバーが textDocument/signatureHelp に対応するかを返す。
func hasSignatureHelp(c *serverCapabilities) bool { return provides(c.SignatureHelpProvider) }

// signatureHelpParams は、textDocument/signatureHelp の params である。
type signatureHelpParams struct {
	TextDocument textDocumentIdentifier `json:"textDocument"`
	Position     lspPosition            `json:"position"`
	Context      signatureHelpContext   `json:"context"`
}

// signatureHelpContext は、SignatureHelpContext である。activeSignatureHelp（前の答え）は送らない。
type signatureHelpContext struct {
	TriggerKind      int    `json:"triggerKind"`
	TriggerCharacter string `json:"triggerCharacter,omitempty"`
	IsRetrigger      bool   `json:"isRetrigger"`
}

// signatureHelpResult は、SignatureHelp である。
type signatureHelpResult struct {
	Signatures      []signatureInformation `json:"signatures"`
	ActiveSignature *int                   `json:"activeSignature"`
	ActiveParameter *int                   `json:"activeParameter"`
}

// signatureInformation は、SignatureInformation のうち、使う項目である。
type signatureInformation struct {
	Label           string                 `json:"label"`
	Parameters      []parameterInformation `json:"parameters"`
	ActiveParameter *int                   `json:"activeParameter"`
}

// parameterInformation は、ParameterInformation のうち、label（文字列か [start, end] のオフセットの組）である。
type parameterInformation struct {
	Label json.RawMessage `json:"label"`
}

// signatureHelp は、signatureHelp/request に答える（FR-433）。
//
// 言語サーバーが signatureHelpProvider を持たないか稼働していなければ、ok を偽で答える。
// character は、その文字が triggerCharacters にあるときだけ TriggerCharacter で送り、無ければ送らずに無いと答える（ok は真で label は空）。
// retrigger は isRetrigger を真にし、文字が triggerCharacters か retriggerCharacters にあれば TriggerCharacter、無ければ ContentChange で送る。
// invoked と知らない種類は Invoked で送る。答えは signatureResult で本体の形にする。
//
// req: FR-433
func (x *extension) signatureHelp(ctx context.Context, b *server.Buffer, p *ext.SignatureHelpParams, reply func(ext.SignatureHelpResult, error)) {
	c := x.byBuffer[p.Buffer]
	if c == nil || p.Position.Line < 0 || p.Position.Line >= b.LineCount() {
		reply(ext.SignatureHelpResult{}, nil)
		return
	}
	caps, _, ok := c.readyCaps()
	if !ok {
		reply(ext.SignatureHelpResult{}, nil)
		return
	}
	opts, ok := caps.signatureHelpOptions()
	if !ok {
		reply(ext.SignatureHelpResult{}, nil)
		return
	}
	sc, send := signatureContext(opts, p.Trigger)
	if !send {
		reply(ext.SignatureHelpResult{OK: true}, nil)
		return
	}
	cursor := p.Position
	r, err := c.send(p.Buffer, p.Version, lspSignatureHelp, hasSignatureHelp, func(uri string, ls lines, enc encoding) any {
		return signatureHelpParams{TextDocument: textDocumentIdentifier{URI: uri}, Position: ls.toLSP(cursor, enc), Context: sc}
	})
	if err != nil {
		if !errors.Is(err, errNotReady) && !errors.Is(err, errUnsupported) {
			x.logf("%s: %v", lspSignatureHelp, err)
		}
		reply(ext.SignatureHelpResult{}, nil)
		return
	}
	go func() {
		wctx, cancel := context.WithTimeout(ctx, x.requestTimeout)
		defer cancel()
		var res *signatureHelpResult
		if err := r.wait(wctx, &res); err != nil {
			if ctx.Err() != nil {
				reply(ext.SignatureHelpResult{}, ctx.Err())
				return
			}
			x.logf("%s: %v", lspSignatureHelp, err)
			reply(ext.SignatureHelpResult{}, nil)
			return
		}
		out := signatureResult(res, r.enc)
		if err := out.Validate(); err != nil {
			x.logf("%s: %v", lspSignatureHelp, err)
			reply(ext.SignatureHelpResult{}, nil)
			return
		}
		reply(out, nil)
	}()
}

// signatureContext は、本体の契機 t を、言語サーバーへ送る SignatureHelpContext にする（signatureHelp の doc）。
// 送らない（character の文字が triggerCharacters に無い）なら send は false である。
func signatureContext(opts signatureHelpOptions, t ext.SignatureHelpTrigger) (sc signatureHelpContext, send bool) {
	switch t.Kind {
	case ext.SignatureHelpTriggerCharacter:
		if !slices.Contains(opts.TriggerCharacters, t.Character) {
			return sc, false
		}
		return signatureHelpContext{TriggerKind: signatureTriggerCharacter, TriggerCharacter: t.Character}, true
	case ext.SignatureHelpRetrigger:
		if t.Character != "" && (slices.Contains(opts.TriggerCharacters, t.Character) || slices.Contains(opts.RetriggerCharacters, t.Character)) {
			return signatureHelpContext{TriggerKind: signatureTriggerCharacter, TriggerCharacter: t.Character, IsRetrigger: true}, true
		}
		return signatureHelpContext{TriggerKind: signatureContentChange, IsRetrigger: true}, true
	case ext.SignatureHelpInvoked:
	}
	return signatureHelpContext{TriggerKind: signatureInvoked}, true
}

// signatureResult は、textDocument/signatureHelp の答え res を、本体のシグネチャの答えにする（FR-433）。
//
// 答えが null かシグネチャが無ければ、ok を真にして label を空にする（本体はシグネチャを閉じる）。
// activeSignature（無いか範囲の外なら 0）のシグネチャの label の改行を空白に替えて返す。
// いま入力している引数は、シグネチャの activeParameter、無ければ答えの activeParameter の番号の引数である。
// どちらも無いか、番号が引数の数の外なら範囲を付けない。LSP 3.17 はどちらも 0 番とみなすとするが、Neovim 0.12.5
// （runtime/lua/vim/lsp/util.lua の convert_signature_help_to_markdown_lines）が付けない側を採るのに合わせた。
// pyright 1.1.410 は、引数を 1 つも打っていない print( に activeParameter を 5（引数は 5 つ）で答えた（2026-12-16）。
// 引数の label が文字列ならシグネチャの label の中で最初に現れる位置、[start, end] なら言語サーバーの位置の数え方（enc）の
// オフセットとしてバイトに直した範囲にする。見つからないか直せなければ範囲を付けない。
// シグネチャが 2 つ以上なら、count と index を付ける。
//
// req: FR-433
func signatureResult(res *signatureHelpResult, enc encoding) ext.SignatureHelpResult {
	if res == nil || len(res.Signatures) == 0 {
		return ext.SignatureHelpResult{OK: true}
	}
	idx := 0
	if res.ActiveSignature != nil && *res.ActiveSignature >= 0 && *res.ActiveSignature < len(res.Signatures) {
		idx = *res.ActiveSignature
	}
	sig := res.Signatures[idx]
	// 改行（\r と \n）を 1 バイトの空白に替える。バイトの位置を変えないので、引数の範囲は替える前の label で数えてよい。
	label := strings.NewReplacer("\r", " ", "\n", " ").Replace(sig.Label)
	out := ext.SignatureHelpResult{OK: true, Label: label}
	if len(res.Signatures) > 1 {
		out.Count, out.Index = len(res.Signatures), idx
	}
	param := -1
	switch {
	case sig.ActiveParameter != nil:
		param = *sig.ActiveParameter
	case res.ActiveParameter != nil:
		param = *res.ActiveParameter
	}
	if param < 0 || param >= len(sig.Parameters) {
		return out
	}
	if start, end, ok := parameterRange(sig.Label, sig.Parameters[param].Label, enc); ok {
		out.Active = &ext.SignatureParameter{Start: start, End: end}
	}
	return out
}

// parameterRange は、引数の label raw（文字列か [start, end]）の、シグネチャの label の中のバイトの範囲を返す。
func parameterRange(label string, raw json.RawMessage, enc encoding) (start, end int, ok bool) {
	raw = bytes.TrimSpace(raw)
	var s string
	if json.Unmarshal(raw, &s) == nil {
		if s == "" {
			return 0, 0, false
		}
		i := strings.Index(label, s)
		if i < 0 {
			return 0, 0, false
		}
		return i, i + len(s), true
	}
	var offs []int
	if json.Unmarshal(raw, &offs) != nil || len(offs) != 2 || offs[0] < 0 || offs[1] < offs[0] {
		return 0, 0, false
	}
	return fromChar(label, offs[0], enc), fromChar(label, offs[1], enc), true
}
