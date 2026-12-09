package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/internal/rpc"
)

// 診断は、言語サーバーが送る push 型（textDocument/publishDiagnostics）と、拡張機能が問い合わせる pull 型
// （LSP 3.17 の textDocument/diagnostic）の 2 つの経路で受け取る（基本設計 6.3 の「診断」。FR-30、FR-398）。
//
// pull 型は、言語サーバーが diagnosticProvider を返したときだけ問い合わせる。TypeScript 7 の言語サーバー（tsc --lsp --stdio）は、
// 診断を pull 型でしか返さない（#597）。
// 問い合わせる契機は、文書を言語サーバーへ開いたとき（didOpen。起動と再起動の後の送り直しを含む）、変えたとき（didChange）、
// 言語サーバーが workspace/diagnostic/refresh を送ったときである。Neovim 0.12.5 の vim.lsp.diagnostic も、didOpen と didChange を送った後と、
// workspace/diagnostic/refresh を受けたときに問い合わせる（runtime/lua/vim/lsp/diagnostic.lua の _enable と on_refresh）。
// 間引き方はインレイヒント（inlay.go）と同じで、文書ごとに pullInterval の間隔を空け、応答を待っている問い合わせは 1 つまでにする。
// Neovim は新しい問い合わせの前に前の問い合わせを取り消すが、打鍵が続く間に取り消し続けて一度も出ないことがないように、取り消さずに待つ。
//
// 1 つの文書の診断は、push 型と pull 型の一覧を別に持ち、本体へは両方をつないだ一覧を diagnostic/set で送る。
// Neovim 0.12.5 が、push 型と pull 型の診断を別の名前空間に持ち、両方を出す（diagnostic.lua の get_namespace）のに合わせた。
// どちらかを捨てると、言語サーバーが種類の違う診断を 2 つの経路に分けて送るときに、片方が出なくなる。
// 本体の diagnostic/set は 1 つの版の番号しか持たないので、2 つの一覧は拡張機能の側で現在の版の位置にずらして持つ（diagState）。
// もう一方の一覧が空なら、受け取った一覧を受け取った版の番号のまま送る。push 型だけの言語サーバーでは、#597 より前と同じ送り方になる。

// pullInterval は、1 つの文書の textDocument/diagnostic を続けて送るときの間隔の下限である（仮。inlayInterval と同じ値）。
const pullInterval = 150 * time.Millisecond

// codeServerCancelled は、言語サーバーが問い合わせの計算をやめたことを表す LSP の ErrorCodes である（LSP 3.17）。
// textDocument/diagnostic では、data の retriggerRequest が false でなければ、問い合わせ直す。
const codeServerCancelled = -32802

// diagState は、1 つの文書について、言語サーバーから受け取った診断の一覧である（document.diag）。client.mu で守る。
// どちらの一覧も現在の版の位置を指し、文書の写しへ編集を適用するたびに、本体と同じ規則でずらす（shift）。
// 全文の置き換え（document.reset）では、ずらせないので捨てる。
type diagState struct {
	push []ext.Diagnostic
	pull []ext.Diagnostic
}

// shift は、2 つの一覧の位置を、編集の列 eds（逐次の数え方）でずらす。
func (s *diagState) shift(eds []ext.Edit) {
	s.push = shiftDiagnostics(s.push, eds)
	s.pull = shiftDiagnostics(s.pull, eds)
}

// shiftDiagnostics は、診断の範囲を編集の列 eds でずらした写しを返す。ds が空なら ds をそのまま返す。
func shiftDiagnostics(ds []ext.Diagnostic, eds []ext.Edit) []ext.Diagnostic {
	if len(ds) == 0 || len(eds) == 0 {
		return ds
	}
	out := make([]ext.Diagnostic, len(ds))
	for i, d := range ds {
		for _, e := range eds {
			d.Range = ext.Range{Start: shiftPosition(d.Range.Start, e), End: shiftPosition(d.Range.End, e)}
		}
		out[i] = d
	}
	return out
}

// shiftPosition は、位置 p を、編集 e の後のテキストの位置へずらす。
// 本体が持っている診断をずらす規則（基本設計 6.7 の「表示のデータ」。internal/editor の shiftPos）と同じにする。
// 拡張機能の側でずらした結果と、本体が古い版の一覧をずらした結果が食い違わないようにするためである。
//
// 編集の範囲より後ろの位置は、編集で増減した行数だけ動かし、編集の終わりと同じ行にあれば列のバイト数も動かす。
// 範囲の終わりと同じ位置は「後ろ」に数える。範囲と重なる位置は、編集の後のテキストの範囲の開始に寄せる。範囲より前の位置は動かさない。
func shiftPosition(p ext.Position, e ext.Edit) ext.Position {
	s, end := e.Range.Start, e.Range.End
	switch {
	case positionLess(p, s):
		return p
	case positionLess(p, end):
		return s
	}
	nl := strings.Count(e.Text, "\n")
	newEnd := ext.Position{Line: s.Line + nl}
	if nl == 0 {
		newEnd.Byte = s.Byte + len(e.Text)
	} else {
		newEnd.Byte = len(e.Text) - strings.LastIndex(e.Text, "\n") - 1
	}
	if p.Line == end.Line {
		return ext.Position{Line: newEnd.Line, Byte: newEnd.Byte + p.Byte - end.Byte}
	}
	return ext.Position{Line: p.Line + newEnd.Line - end.Line, Byte: p.Byte}
}

// positionLess は、a が b より前の位置かどうかを返す。
func positionLess(a, b ext.Position) bool {
	return a.Line < b.Line || (a.Line == b.Line && a.Byte < b.Byte)
}

// toDiagnostics は、LSP の診断の列を、版の行 ls の本体の位置の診断にする。空でも nil でない一覧を返す。
func toDiagnostics(ls lines, enc encoding, lds []lspDiagnostic) []ext.Diagnostic {
	diags := make([]ext.Diagnostic, 0, len(lds))
	for _, ld := range lds {
		diags = append(diags, ext.Diagnostic{
			Range:    ls.rangeFromLSP(ld.Range, enc),
			Severity: severity(ld.Severity),
			Message:  ld.Message,
			Source:   ld.Source,
			Code:     codeString(ld.Code),
		})
	}
	return diags
}

// setDocDiagnostics は、mu を持った状態で、文書 d の push 型（pull が false）か pull 型（pull が true）の一覧を、
// 版 v で計算した diags に置き換え、本体へ diagnostic/set で送る。
//
// もう一方の一覧が空なら、diags を版 v の番号のまま送る（本体が現在の版までずらす）。
// 空でなければ、diags を現在の版の位置にずらし、push 型、pull 型の順につないだ一覧を、現在の版の番号で送る。
// 版 v をもう覚えていなければ（v から現在の版までの編集をたどれなければ）、diags は持たない。
// このときもう一方の一覧が空でなければ、何も送らない（その後の編集が、次の診断を言語サーバーに計算させる）。
//
// req: FR-30, FR-398
func (c *client) setDocDiagnostics(d *document, v ext.Version, diags []ext.Diagnostic, pull bool) {
	own, other := &d.diag.push, d.diag.pull
	if pull {
		own, other = &d.diag.pull, d.diag.push
	}
	eds, ok := d.editsSince(v)
	*own = nil
	if ok {
		*own = shiftDiagnostics(diags, eds)
	}
	if len(other) == 0 {
		c.x.setDiagnostics(ext.DiagnosticSetParams{Buffer: d.buffer, Version: v, Diagnostics: diags})
		return
	}
	if !ok {
		c.logf("%s: diagnostics for %s at version %d: %v; dropped", c.name(), d.path, v, errNoSnapshot)
		return
	}
	merged := make([]ext.Diagnostic, 0, len(d.diag.push)+len(d.diag.pull))
	merged = append(merged, d.diag.push...)
	merged = append(merged, d.diag.pull...)
	c.x.setDiagnostics(ext.DiagnosticSetParams{Buffer: d.buffer, Version: d.current().version, Diagnostics: merged})
}

// clearDocDiagnostics は、mu を持った状態で、文書 d の 2 つの一覧を捨て、空の diagnostic/set を版 v で送る。
func (c *client) clearDocDiagnostics(d *document, v ext.Version) {
	d.diag = diagState{}
	c.x.setDiagnostics(ext.DiagnosticSetParams{Buffer: d.buffer, Version: v, Diagnostics: []ext.Diagnostic{}})
}

// diagnosticOptions は、diagnosticProvider（DiagnosticOptions）のうち、使う項目である（LSP 3.17）。
// interFileDependencies と workspaceDiagnostics は読まない。ほかのファイルの変更による診断の変化は、
// 言語サーバーが workspace/diagnostic/refresh で知らせるのを待つ（Neovim 0.12.5 も同じく、どちらも読まない）。
type diagnosticOptions struct {
	Identifier string `json:"identifier"`
}

// documentDiagnosticParams は、textDocument/diagnostic の params である（LSP 3.17）。
type documentDiagnosticParams struct {
	TextDocument     textDocumentIdentifier `json:"textDocument"`
	Identifier       string                 `json:"identifier,omitempty"`
	PreviousResultID string                 `json:"previousResultId,omitempty"`
}

// documentDiagnosticReport は、textDocument/diagnostic の結果（DocumentDiagnosticReport）のうち、使う項目である（LSP 3.17）。
// Kind は "full" か "unchanged" である。relatedDocuments（ほかの文書の診断）は、開いていない文書の push 型の診断と同じく捨てる。
type documentDiagnosticReport struct {
	Kind     string          `json:"kind"`
	ResultID string          `json:"resultId"`
	Items    []lspDiagnostic `json:"items"`
}

// 結果の種類（DocumentDiagnosticReportKind）。
const (
	reportFull      = "full"
	reportUnchanged = "unchanged"
)

// serverCancelledData は、ServerCancelled の誤りの data（DiagnosticServerCancellationData）である。
type serverCancelledData struct {
	RetriggerRequest *bool `json:"retriggerRequest"`
}

// pullState は、1 つの文書の pull 型の診断の問い合わせの状態である（document.pull）。client.mu で守る。
// 項目の意味は inlayState と同じで、resultID を足したものである。
type pullState struct {
	timer    *time.Timer
	timerGen uint64
	last     time.Time
	future   *rpc.Future
	dirty    bool
	seq      uint64
	// resultID は、最後に受け取った結果の resultId である。次の問い合わせの previousResultId に入れる。
	// 言語サーバーは、診断が変わっていなければ unchanged で答えるので、持っている pull 型の一覧をそのまま使う。
	resultID string
}

// supportsPull は、言語サーバー p が textDocument/diagnostic に対応するかどうかを返す。
// 動的な登録（client/registerCapability）には対応しないので、initialize の応答の diagnosticProvider だけで決める。
func supportsPull(p *proc) bool { return provides(p.caps.DiagnosticProvider) }

// pullIdentifier は、言語サーバー p の diagnosticProvider の identifier を返す。無ければ空である。
func pullIdentifier(p *proc) string {
	var o diagnosticOptions
	if raw := bytes.TrimSpace(p.caps.DiagnosticProvider); len(raw) > 0 && raw[0] == '{' {
		_ = json.Unmarshal(raw, &o)
	}
	return o.Identifier
}

// schedulePull は、mu を持った状態で、稼働中の言語サーバー p への文書 d の textDocument/diagnostic を予約する。
// 言語サーバーが対応しなければ何もしない。応答を待っている間なら、応答の後に問い合わせ直す印だけを付ける。
// 前の問い合わせから pullInterval が経っていればすぐに、経っていなければ経った時点で送る。
//
// req: FR-398
func (c *client) schedulePull(p *proc, d *document) {
	if !supportsPull(p) || !p.sync.OpenClose {
		return
	}
	st := &d.pull
	if st.future != nil {
		st.dirty = true
		return
	}
	if st.timer != nil {
		return
	}
	st.timerGen++
	gen := st.timerGen
	delay := max(c.pullInterval-time.Since(st.last), 0)
	st.timer = time.AfterFunc(delay, func() { c.firePull(d, gen) })
}

// firePull は、予約した時刻に、文書 d の textDocument/diagnostic を送る。タイマーの goroutine で動く。
// 予約を取り消した後に動き始めたタイマー、閉じた文書、稼働していない言語サーバーでは何もしない。
//
// req: FR-398
func (c *client) firePull(d *document, gen uint64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	st := &d.pull
	if st.timerGen != gen {
		return
	}
	st.timer = nil
	if c.docs[d.buffer] != d {
		return
	}
	p := c.readyProc()
	if p == nil || !supportsPull(p) || !p.sync.OpenClose {
		return
	}
	cur := d.current()
	f, err := p.conn.Go(lspDocumentDiagnostic, documentDiagnosticParams{
		TextDocument: textDocumentIdentifier{URI: d.uri}, Identifier: pullIdentifier(p), PreviousResultID: st.resultID,
	})
	st.last = time.Now()
	if err != nil {
		c.logf("%s: %s: %v", c.name(), lspDocumentDiagnostic, err)
		return
	}
	st.seq++
	st.future = f
	r := &request{c: c, future: f, enc: p.enc, buffer: d.buffer, version: cur.version, path: d.path, lines: cur.lines, finalNewline: d.finalNewline}
	go c.awaitPull(d, r, st.seq)
}

// awaitPull は、文書 d の問い合わせ r の応答を待ち、full の結果を、問い合わせた版の診断として setDocDiagnostics に渡す。
// unchanged の結果は、持っている pull 型の一覧（現在の版までずらしたもの）がそのまま正しいので、何も送らない。
// 送った後に問い合わせを取り消したか（seq が進んだ）、文書を閉じたら、捨てる。
// 待っている間に契機が来ていれば（dirty）、もう一度問い合わせる。
// ServerCancelled は、data の retriggerRequest が false でなければ問い合わせ直す（Neovim 0.12.5 の on_diagnostic と同じ）。
// 取り消し（RequestCancelled）と ContentModified は、ログに書かずに捨てる。
//
// req: FR-398
func (c *client) awaitPull(d *document, r *request, seq uint64) {
	ctx, cancel := c.x.background()
	defer cancel()
	var rep documentDiagnosticReport
	err := r.wait(ctx, &rep)

	c.mu.Lock()
	defer c.mu.Unlock()
	st := &d.pull
	if st.future != r.future {
		// resetPull が、この問い合わせを捨てた。
		return
	}
	st.future = nil
	live := c.docs[d.buffer] == d && st.seq == seq
	var rerr *rpc.Error
	switch {
	case err != nil && errors.As(err, &rerr) && rerr.Code == codeServerCancelled:
		var data serverCancelledData
		_ = json.Unmarshal(rerr.Data, &data)
		if data.RetriggerRequest == nil || *data.RetriggerRequest {
			st.dirty = true
		}
	case err != nil && errors.As(err, &rerr) && (rerr.Code == codeRequestCancelled || rerr.Code == codeContentModified):
	case err != nil:
		c.logf("%s: %s: %v", c.name(), lspDocumentDiagnostic, err)
	case !live:
	case rep.Kind == reportUnchanged:
		st.resultID = rep.ResultID
	default:
		// kind が full でない知らない値も、items を読んで full として扱う。
		diags := toDiagnostics(r.lines, r.enc, rep.Items)
		st.resultID = rep.ResultID
		c.setDocDiagnostics(d, r.version, diags, true)
		if d.diag.pull == nil && len(diags) > 0 {
			// 問い合わせた版を覚えていないので、一覧を持てなかった。次は unchanged で答えられないように、識別子を捨てる。
			st.resultID = ""
		}
	}
	if live && st.dirty {
		st.dirty = false
		if p := c.readyProc(); p != nil {
			c.schedulePull(p, d)
		}
	}
}

// resetPull は、mu を持った状態で、文書 d の予約と、応答を待っている問い合わせを取り消し（言語サーバーへ $/cancelRequest を送る）、
// 結果の識別子を捨てる。言語サーバーが終わったとき、文書を言語サーバーから外したときに呼ぶ。診断の一覧は消さない（呼ぶ側が決める）。
func (c *client) resetPull(d *document) {
	st := &d.pull
	if st.timer != nil {
		st.timer.Stop()
		st.timer = nil
	}
	st.timerGen++
	if st.future != nil {
		_ = st.future.Cancel()
		st.future = nil
	}
	st.dirty = false
	st.seq++
	st.resultID = ""
}

// refreshPull は、言語サーバーの workspace/diagnostic/refresh を受けて、この client のすべての文書の診断を問い合わせ直す。
// 接続の読み取りの goroutine から呼ぶ。予約するだけで待たない。
//
// req: FR-398
func (c *client) refreshPull() {
	c.mu.Lock()
	defer c.mu.Unlock()
	p := c.readyProc()
	if p == nil {
		return
	}
	for _, d := range c.docs {
		c.schedulePull(p, d)
	}
}
