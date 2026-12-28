package main

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/piplupflipper/vi-imitation/ext"
)

// diagnosticsUntil は、diagnostic/set のうち、cond を満たすものが届くまで待つ。
func (h *host) diagnosticsUntil(what string, cond func(ext.DiagnosticSetParams) bool) ext.DiagnosticSetParams {
	h.t.Helper()
	deadline := time.After(testTimeout)
	for {
		select {
		case p := <-h.diags:
			if cond(p) {
				return p
			}
		case <-deadline:
			h.t.Fatalf("diagnostic/set: %s did not arrive", what)
			return ext.DiagnosticSetParams{}
		}
	}
}

// noDiagnostics は、d の間に diagnostic/set が届かないことを確かめる。
func (h *host) noDiagnostics(what string, d time.Duration) {
	h.t.Helper()
	select {
	case p := <-h.diags:
		h.t.Errorf("%s: diagnostic/set = %+v, want none", what, p)
	case <-time.After(d):
	}
}

// pullRequests は、fakels が受け取った textDocument/diagnostic の params を、受け取った順に返す。
func (h *host) pullRequests() []documentDiagnosticParams {
	var ps []documentDiagnosticParams
	for _, e := range h.readLog() {
		if e.Kind == lspDocumentDiagnostic {
			ps = append(ps, decode[documentDiagnosticParams](h.t, e.Value))
		}
	}
	return ps
}

// pullRequestsFor は、ログの行 es のうち、パスが name で終わる文書の textDocument/diagnostic の数を返す。
func pullRequestsFor(t *testing.T, es []logEntry, name string) int {
	n := 0
	for _, e := range es {
		if e.Kind == lspDocumentDiagnostic && strings.HasSuffix(decode[documentDiagnosticParams](t, e.Value).TextDocument.URI, "/"+name) {
			n++
		}
	}
	return n
}

// depWant は、全文 text の中の USE の出現の、fakels（-pull-inter）がほかの文書の BROKEN で付ける診断である。
func depWant(text string) []ext.Diagnostic {
	ds := []ext.Diagnostic{}
	for _, r := range wordRanges(text, "USE") {
		ds = append(ds, ext.Diagnostic{Range: r, Severity: ext.SeverityError, Message: "dep", Source: "fakels-pull"})
	}
	return ds
}

// pullWant は、全文 text の中の PULL の出現の、fakels（-pull）の世代 gen の診断である。
func pullWant(text, gen string) []ext.Diagnostic {
	ds := []ext.Diagnostic{}
	for _, r := range wordRanges(text, "PULL") {
		ds = append(ds, ext.Diagnostic{Range: r, Severity: ext.SeverityInfo, Message: "pull " + gen, Source: "fakels-pull"})
	}
	return ds
}

// pullText は、多バイト文字（3 バイトの「日」と、UTF-16 でサロゲートペアになる 4 バイトの「𝄞」）の後ろに PULL のある全文である。
const pullText = "x := 日本PULL\n\t𝄞PULL"

// TestPullDiagnostics は、言語サーバーが diagnosticProvider を返せば、文書を開いたときと変えたときに textDocument/diagnostic を問い合わせ、
// 結果の items を、問い合わせた版の番号の diagnostic/set で送ることを、UTF-16 と UTF-8 の位置の数え方で確かめる。
// 問い合わせには diagnosticProvider の identifier を付け、2 回目からは前の結果の resultId を previousResultId に付ける。
// initialize では、textDocument.diagnostic と workspace.diagnostics.refreshSupport を申し出る。
//
// req: FR-398
func TestPullDiagnostics(t *testing.T) {
	for _, enc := range []string{"utf-16", "utf-8"} {
		t.Run(enc, func(t *testing.T) {
			h := startHost(t, hostOptions{args: []string{"-pull", "-no-push", "-encoding", enc}, maxRestarts: -1})
			h.open(1, "a.go", pullText)
			got := h.diagnosticsAt(1, 1)
			if want := pullWant(pullText, "0"); !reflect.DeepEqual(got.Diagnostics, want) {
				t.Errorf("diagnostics = %+v, want %+v", got.Diagnostics, want)
			}
			ps := h.pullRequests()
			if len(ps) != 1 || ps[0].Identifier != "fake" || ps[0].PreviousResultID != "" || !strings.HasSuffix(ps[0].TextDocument.URI, "/a.go") {
				t.Errorf("textDocument/diagnostic params = %+v, want one with identifier fake and no previousResultId", ps)
			}

			// 1 行目の先頭に入れると、新しい版の番号で、ずれた位置の診断を送る。
			h.change(1, edit(0, 0, 0, 0, "ab"))
			got = h.diagnosticsAt(1, 2)
			if want := pullWant(h.texts[1], "0"); !reflect.DeepEqual(got.Diagnostics, want) {
				t.Errorf("diagnostics after the edit = %+v, want %+v", got.Diagnostics, want)
			}
			ps = h.pullRequests()
			if len(ps) != 2 || ps[1].PreviousResultID == "" {
				t.Errorf("textDocument/diagnostic params = %+v, want the second with previousResultId", ps)
			}

			e := h.waitLog("initialize", func(e logEntry) bool { return e.Kind == lspInitialize })
			var ip struct {
				Capabilities struct {
					Workspace struct {
						Diagnostics struct {
							RefreshSupport bool `json:"refreshSupport"`
						} `json:"diagnostics"`
					} `json:"workspace"`
					TextDocument struct {
						Diagnostic *struct {
							DynamicRegistration bool `json:"dynamicRegistration"`
						} `json:"diagnostic"`
					} `json:"textDocument"`
				} `json:"capabilities"`
			}
			if err := json.Unmarshal(e.Value, &ip); err != nil {
				t.Fatal(err)
			}
			if ip.Capabilities.TextDocument.Diagnostic == nil || !ip.Capabilities.Workspace.Diagnostics.RefreshSupport {
				t.Errorf("initialize capabilities = %s, want textDocument.diagnostic and workspace.diagnostics.refreshSupport", e.Value)
			}
		})
	}
}

// TestPullDiagnosticsNotProvided は、言語サーバーが diagnosticProvider を返さなければ textDocument/diagnostic を送らず、
// push 型の診断を今までどおり受け取った版の番号で送ることを確かめる。
//
// req: FR-30, FR-398
func TestPullDiagnosticsNotProvided(t *testing.T) {
	h := startHost(t, hostOptions{maxRestarts: -1})
	h.open(1, "a.go", "a ERR")
	checkDiagnostics(t, h.diagnosticsAt(1, 1), "a ERR")
	h.change(1, edit(0, 0, 0, 0, "WARN "))
	checkDiagnostics(t, h.diagnosticsAt(1, 2), h.texts[1])
	time.Sleep(3 * pullInterval)
	if ps := h.pullRequests(); len(ps) != 0 {
		t.Errorf("textDocument/diagnostic sent %d times, want 0", len(ps))
	}
}

// TestPullDiagnosticsUnchangedAndRefresh は、workspace/diagnostic/refresh を受けたら問い合わせ直すことと、
// 結果が unchanged なら diagnostic/set を送らず、full なら新しい一覧を送ることを確かめる。
//
// req: FR-398
func TestPullDiagnosticsUnchangedAndRefresh(t *testing.T) {
	h := startHost(t, hostOptions{args: []string{"-pull", "-no-push"}, maxRestarts: -1})
	path := h.open(1, "a.go", "PULL")
	if got := h.diagnosticsAt(1, 1); !reflect.DeepEqual(got.Diagnostics, pullWant("PULL", "0")) {
		t.Fatalf("diagnostics = %+v", got.Diagnostics)
	}
	save := func(v ext.Version) {
		t.Helper()
		if err := h.conn.Notify(ext.MethodBufferDidSave, ext.BufferDidSaveParams{Buffer: 1, Version: v, Path: path}); err != nil {
			t.Fatal(err)
		}
	}

	// 保存で fakels が refresh を送る。全文も世代も変わらないので、fakels は unchanged で答える。
	save(1)
	h.waitLog("diagnostic unchanged", func(e logEntry) bool { return e.Kind == "diagnostic unchanged" })
	h.noDiagnostics("unchanged", 3*pullInterval)
	if e := h.waitLog("refresh result", func(e logEntry) bool { return e.Kind == "diagnostic refresh result" }); string(e.Value) != "null" {
		t.Errorf("refresh result = %s, want null", e.Value)
	}

	// BUMP を含む文書を保存すると、fakels の世代が進み、refresh の後の問い合わせに新しい一覧で答える。
	h.change(1, edit(0, 0, 0, 0, "BUMP "))
	if got := h.diagnosticsAt(1, 2); !reflect.DeepEqual(got.Diagnostics, pullWant(h.texts[1], "0")) {
		t.Errorf("diagnostics at version 2 = %+v", got.Diagnostics)
	}
	save(2)
	got := h.diagnosticsAt(1, 2)
	if want := pullWant(h.texts[1], "1"); !reflect.DeepEqual(got.Diagnostics, want) {
		t.Errorf("diagnostics after the refresh = %+v, want %+v", got.Diagnostics, want)
	}
}

// TestPushAndPullDiagnostics は、同じ言語サーバーが push 型と pull 型の両方で診断を送るとき、両方をつないだ一覧を送ることを確かめる。
// pull 型の応答が届く前に利用者が編集を進めたら、古い版の結果を現在の版の位置へずらしてから、push 型の一覧（現在の版）とつなぐ。
//
// req: FR-398
func TestPushAndPullDiagnostics(t *testing.T) {
	h := startHost(t, hostOptions{args: []string{"-pull", "-pull-hold", "-pull-delay", "300ms"}, maxRestarts: -1})
	h.open(1, "a.go", "PULL ERR")
	// pull 型の応答が届く前は、push 型の一覧だけを、受け取った版の番号で送る。
	if got := h.diagnosticsAt(1, 1); len(got.Diagnostics) != 1 || got.Diagnostics[0].Severity != ext.SeverityError {
		t.Fatalf("push diagnostics = %+v", got.Diagnostics)
	}
	// 版 1 の問い合わせが fakels に届いてから編集する。問い合わせは別の goroutine が送るので、待たずに編集すると、
	// 送る前の問い合わせが編集の後の版 2 の 1 回にまとまり（schedulePull）、版 1 の結果をずらす場面にならない（#1032）。
	// fakels は、編集が届くまで版 1 の問い合わせに答えない（-pull-hold）。
	h.waitLog("first textDocument/diagnostic", func(logEntry) bool { return len(h.pullRequests()) >= 1 })
	h.change(1, edit(0, 0, 0, 0, "ab"))
	text := h.texts[1]
	errs := wordRanges(text, "ERR")
	both := func(p ext.DiagnosticSetParams) bool {
		return p.Buffer == 1 && p.Version == 2 && len(p.Diagnostics) == 2
	}
	got := h.diagnosticsUntil("push and pull at version 2", both)
	if got.Diagnostics[0].Range != errs[0] || got.Diagnostics[0].Message != "err" {
		t.Errorf("push diagnostic = %+v, want ERR at %+v", got.Diagnostics[0], errs[0])
	}
	if want := pullWant(text, "0"); !reflect.DeepEqual(got.Diagnostics[1:], want) {
		t.Errorf("pull diagnostic = %+v, want %+v", got.Diagnostics[1:], want)
	}
	// 1 回目の問い合わせは版 1 のもので、待っている間の編集の後に、もう一度問い合わせる。
	h.waitLog("second textDocument/diagnostic", func(logEntry) bool { return len(h.pullRequests()) >= 2 })

	// push 型の診断が変わっても、pull 型の一覧を残してつなぐ。
	h.change(1, edit(0, 0, 0, 2, ""))
	got = h.diagnosticsUntil("push and pull at version 3", func(p ext.DiagnosticSetParams) bool {
		return p.Buffer == 1 && p.Version == 3 && len(p.Diagnostics) == 2
	})
	want := []ext.Range{wordRanges("PULL ERR", "ERR")[0], wordRanges("PULL ERR", "PULL")[0]}
	if gotRanges := []ext.Range{got.Diagnostics[0].Range, got.Diagnostics[1].Range}; !slices.Equal(gotRanges, want) {
		t.Errorf("ranges at version 3 = %v, want %v", gotRanges, want)
	}
}

// TestPullDiagnosticsServerCancelled は、言語サーバーが ServerCancelled（retriggerRequest が true）で答えたら、問い合わせ直すことを確かめる。
//
// req: FR-398
func TestPullDiagnosticsServerCancelled(t *testing.T) {
	h := startHost(t, hostOptions{args: []string{"-pull", "-no-push", "-pull-cancel-first"}, maxRestarts: -1})
	h.open(1, "a.go", "PULL")
	if got := h.diagnosticsAt(1, 1); !reflect.DeepEqual(got.Diagnostics, pullWant("PULL", "0")) {
		t.Errorf("diagnostics = %+v", got.Diagnostics)
	}
	if n := len(h.pullRequests()); n != 2 {
		t.Errorf("textDocument/diagnostic sent %d times, want 2", n)
	}
}

// TestPullDiagnosticsCrashAndDetach は、言語サーバーが異常終了したら pull 型の診断を消し、再起動した言語サーバーに問い合わせ直すことと、
// 言語サーバーの無いファイルの種類に変えたら診断を消し、もう問い合わせないことを確かめる。
//
// req: FR-398
func TestPullDiagnosticsCrashAndDetach(t *testing.T) {
	h := startHost(t, hostOptions{args: []string{"-pull", "-no-push"}, maxRestarts: 1})
	path := h.open(1, "a.go", "PULL")
	h.diagnosticsAt(1, 1)

	h.change(1, edit(0, 0, 0, 0, "CRASH "))
	// 終わる前の言語サーバーが版 2 の問い合わせに答えることもありうるので、空の一覧まで読み飛ばす。
	h.diagnosticsUntil("cleared after the crash", func(p ext.DiagnosticSetParams) bool {
		return p.Buffer == 1 && p.Version == 2 && len(p.Diagnostics) == 0
	})
	receive(t, h.msgs, "message/show")
	got := h.diagnosticsUntil("pulled after the restart", func(p ext.DiagnosticSetParams) bool {
		return p.Buffer == 1 && p.Version == 2 && len(p.Diagnostics) > 0
	})
	if want := pullWant(h.texts[1], "0"); !reflect.DeepEqual(got.Diagnostics, want) {
		t.Errorf("diagnostics after the restart = %+v, want %+v", got.Diagnostics, want)
	}

	if err := h.conn.Notify(ext.MethodBufferOpen, ext.BufferOpenParams{Buffer: 1, Path: path, FileType: "text", Version: 2, Text: h.texts[1]}); err != nil {
		t.Fatal(err)
	}
	if got := h.diagnosticsAt(1, 2); len(got.Diagnostics) != 0 {
		t.Errorf("diagnostics after changing the file type = %+v, want cleared", got.Diagnostics)
	}
	n := len(h.pullRequests())
	h.noDiagnostics("detached", 3*pullInterval)
	if m := len(h.pullRequests()); m != n {
		t.Errorf("textDocument/diagnostic sent %d times after detaching, want none", m-n)
	}
}

// bufferVersion は、バッファ id の版 v の diagnostic/set を選ぶ条件である。
func bufferVersion(id ext.BufferID, v ext.Version) func(ext.DiagnosticSetParams) bool {
	return func(p ext.DiagnosticSetParams) bool { return p.Buffer == id && p.Version == v }
}

// TestPullInterFile は、interFileDependencies が true の言語サーバーでは、ある文書を変えたか保存した後に、
// 打鍵が止まってから interFileInterval が経った時点で、同じ client のほかの開いている文書を問い合わせ直すことを確かめる。
// 別の client（別の言語サーバー）の文書は問い合わせ直さない。
//
// req: FR-398
func TestPullInterFile(t *testing.T) {
	h := startHost(t, hostOptions{args: []string{"-pull", "-no-push", "-pull-inter"}, maxRestarts: -1, secondFileType: "gox"})
	h.open(1, "a.go", "USE")
	h.diagnosticsUntil("a.go opened", bufferVersion(1, 1))
	path := h.open(2, "b.go", "x")
	h.diagnosticsUntil("b.go opened", bufferVersion(2, 1))
	h.openAs(3, "c.gox", "gox", "USE")
	h.diagnosticsUntil("c.gox opened", bufferVersion(3, 1))

	start := time.Now()
	h.change(2, edit(0, 0, 0, 0, "BROKEN "))
	got := h.diagnosticsUntil("a.go after b.go changed", func(p ext.DiagnosticSetParams) bool {
		return p.Buffer == 1 && len(p.Diagnostics) > 0
	})
	if elapsed := time.Since(start); elapsed < interFileInterval {
		t.Errorf("a.go was pulled %v after the change, want at least %v", elapsed, interFileInterval)
	}
	if want := depWant("USE"); got.Version != 1 || !reflect.DeepEqual(got.Diagnostics, want) {
		t.Errorf("a.go diagnostics = %+v, want %+v at version 1", got, want)
	}
	if n := pullRequestsFor(t, readLogFile(h.secondLogPath()), "c.gox"); n != 1 {
		t.Errorf("c.gox (another client) pulled %d times, want 1", n)
	}

	// 保存でも、ほかの文書を問い合わせ直す。
	before := pullRequestsFor(t, h.readLog(), "a.go")
	if err := h.conn.Notify(ext.MethodBufferDidSave, ext.BufferDidSaveParams{Buffer: 2, Version: 2, Path: path}); err != nil {
		t.Fatal(err)
	}
	h.waitLog("a.go pulled after b.go saved", func(logEntry) bool { return pullRequestsFor(t, h.readLog(), "a.go") > before })
}

// TestPullInterFileNotDeclared は、interFileDependencies が無い言語サーバーでは、ほかの文書を変えても問い合わせ直さないことを確かめる。
//
// req: FR-398
func TestPullInterFileNotDeclared(t *testing.T) {
	h := startHost(t, hostOptions{args: []string{"-pull", "-no-push"}, maxRestarts: -1})
	h.open(1, "a.go", "USE")
	h.diagnosticsUntil("a.go opened", bufferVersion(1, 1))
	h.open(2, "b.go", "x")
	h.diagnosticsUntil("b.go opened", bufferVersion(2, 1))
	h.change(2, edit(0, 0, 0, 0, "BROKEN "))
	h.diagnosticsUntil("b.go changed", bufferVersion(2, 2))
	time.Sleep(interFileInterval + 300*time.Millisecond)
	if n := pullRequestsFor(t, h.readLog(), "a.go"); n != 1 {
		t.Errorf("a.go pulled %d times, want 1", n)
	}
}

// TestPullInterFileConcurrency は、ほかの文書の問い合わせ直しで、同時に応答を待つ問い合わせが interFileConcurrency 個を超えず、
// 開いているすべての文書に順に届くことを確かめる。
//
// req: FR-398
func TestPullInterFileConcurrency(t *testing.T) {
	h := startHost(t, hostOptions{args: []string{"-pull", "-no-push", "-pull-inter", "-pull-delay", "100ms"}, maxRestarts: -1})
	const others = 11
	for i := range others {
		h.open(ext.BufferID(i+1), fmt.Sprintf("u%02d.go", i), "USE")
	}
	h.open(50, "src.go", "x")
	opened := map[ext.BufferID]bool{}
	h.diagnosticsUntil("all opened", func(p ext.DiagnosticSetParams) bool {
		opened[p.Buffer] = true
		return len(opened) == others+1
	})
	mark := len(h.readLog())
	h.change(50, edit(0, 0, 0, 0, "BROKEN "))
	broken := map[ext.BufferID]bool{}
	h.diagnosticsUntil("all re-pulled", func(p ext.DiagnosticSetParams) bool {
		if p.Buffer != 50 && len(p.Diagnostics) > 0 {
			broken[p.Buffer] = true
		}
		return len(broken) == others
	})
	most := 0
	for _, e := range h.readLog()[mark:] {
		if e.Kind == "diagnostic inflight" {
			most = max(most, decode[int](t, e.Value))
		}
	}
	if most > interFileConcurrency || most == 0 {
		t.Errorf("at most %d requests waited at once, want 1 to %d", most, interFileConcurrency)
	}
}

// TestPullTimeout は、応答の期限が切れたら問い合わせ直すことと、続けて切れるのは maxPullTimeouts 回までにすることを確かめる。
//
// req: FR-398
func TestPullTimeout(t *testing.T) {
	t.Run("問い合わせ直して出る", func(t *testing.T) {
		h := startHost(t, hostOptions{
			args: []string{"-pull", "-no-push", "-pull-delay", "800ms", "-pull-delay-first"}, maxRestarts: -1, requestTimeout: 300 * time.Millisecond,
		})
		h.open(1, "a.go", "PULL")
		if got := h.diagnosticsAt(1, 1); !reflect.DeepEqual(got.Diagnostics, pullWant("PULL", "0")) {
			t.Errorf("diagnostics = %+v", got.Diagnostics)
		}
		if n := len(h.pullRequests()); n != 2 {
			t.Errorf("textDocument/diagnostic sent %d times, want 2", n)
		}
	})
	t.Run("上限で止める", func(t *testing.T) {
		h := startHost(t, hostOptions{
			args: []string{"-pull", "-no-push", "-pull-delay", "800ms"}, maxRestarts: -1, requestTimeout: 200 * time.Millisecond,
		})
		h.open(1, "a.go", "PULL")
		want := 1 + maxPullTimeouts
		h.waitLog("retries", func(logEntry) bool { return len(h.pullRequests()) >= want })
		time.Sleep(time.Second)
		if n := len(h.pullRequests()); n != want {
			t.Errorf("textDocument/diagnostic sent %d times, want %d", n, want)
		}
	})
}

// TestPullResetDiscardsUnchanged は、全文の置き換えの前に送った問い合わせへの unchanged の応答を捨て、
// 置き換えの後に問い合わせ直した新しい結果で一覧を送ることを確かめる。
//
// req: FR-398
func TestPullResetDiscardsUnchanged(t *testing.T) {
	h := startHost(t, hostOptions{args: []string{"-pull", "-no-push", "-pull-delay", "300ms"}, maxRestarts: -1})
	path := h.open(1, "a.go", "PULL")
	h.diagnosticsAt(1, 1)
	// 保存で fakels が refresh を送り、前の resultId を付けた問い合わせを待たせる（全文が同じなので unchanged で答える）。
	if err := h.conn.Notify(ext.MethodBufferDidSave, ext.BufferDidSaveParams{Buffer: 1, Version: 1, Path: path}); err != nil {
		t.Fatal(err)
	}
	h.waitLog("second request", func(logEntry) bool { return len(h.pullRequests()) >= 2 })
	// 待っている間に、同じ全文で送り直す（全文の置き換え）。
	if err := h.conn.Notify(ext.MethodBufferOpen, ext.BufferOpenParams{Buffer: 1, Path: path, FileType: "go", Version: 2, Text: "PULL"}); err != nil {
		t.Fatal(err)
	}
	got := h.diagnosticsAt(1, 2)
	if want := pullWant("PULL", "0"); !reflect.DeepEqual(got.Diagnostics, want) {
		t.Errorf("diagnostics after the replacement = %+v, want %+v", got.Diagnostics, want)
	}
	h.waitLog("unchanged to the stale request", func(e logEntry) bool { return e.Kind == "diagnostic unchanged" })
	ps := h.pullRequests()
	if last := ps[len(ps)-1]; last.PreviousResultID != "" {
		t.Errorf("request after the replacement has previousResultId %q, want none", last.PreviousResultID)
	}
}

// pullRequestsIn は、ログのファイル path の textDocument/diagnostic の params を、受け取った順に返す。
func pullRequestsIn(t *testing.T, path string) []documentDiagnosticParams {
	var ps []documentDiagnosticParams
	for _, e := range readLogFile(path) {
		if e.Kind == lspDocumentDiagnostic {
			ps = append(ps, decode[documentDiagnosticParams](t, e.Value))
		}
	}
	return ps
}

// TestPullReselect は、lsp.root --markers で文書を別の言語サーバーへ選び直したとき（take と adopt）、
// 前の言語サーバーで応答を待っていた問い合わせを取り消して捨て、前の resultId を持ち越さずに、移した先の言語サーバーへ問い合わせ、
// その結果で診断を出すことを確かめる。前の言語サーバーでの変更による、ほかの文書の問い合わせ直しの予約も持ち越さない。
//
// req: FR-398
func TestPullReselect(t *testing.T) {
	dir := t.TempDir()
	vtslsLog, tsgoLog := filepath.Join(dir, "vtsls.log"), filepath.Join(dir, "tsgo.log")
	ts := []string{"typescript"}
	h := startHost(t, hostOptions{maxRestarts: -1, servers: map[string]any{
		"vtsls": fakeServer(vtslsLog, ts, nil, "-pull", "-no-push", "-pull-inter", "-pull-delay", "1m", "-pull-source", "vtsls"),
		"tsgo": fakeServer(tsgoLog, ts, map[string]any{
			"command": "fakels-tsc", "commandSearch": "node",
			"when": map[string]any{"npm": map[string]any{"package": "typescript", "version": ">= 7.0.0-0"}},
		}, "-pull", "-no-push", "-pull-source", "tsgo"),
	}})
	h.touch("wt/.git", 0o600)
	h.write("wt/p/package.json", "{}")
	h.openAs(1, "wt/p/a.ts", "typescript", "PULL")
	h.openAs(2, "wt/p/b.ts", "typescript", "PULL")
	h.waitLogFile(vtslsLog, "vtsls pulled both", func(logEntry) bool { return len(pullRequestsIn(t, vtslsLog)) >= 2 })
	// b.ts を変えて、vtsls の client にほかの文書の問い合わせ直しを予約させる。
	h.change(2, edit(0, 0, 0, 0, "y"))

	h.write("wt/p/node_modules/typescript/package.json", `{"name": "typescript", "version": "7.0.2"}`)
	h.linkFakeLS("wt/p/node_modules/.bin/fakels-tsc")
	if res := h.runRoot(1, rootArgMarkers); !res.OK {
		t.Fatalf("lsp.root --markers = %+v", res)
	}
	receive(t, h.msgs, "message/show")
	// 2 つの言語サーバーは、診断の source（vtsls と tsgo）で見分ける。移す前に vtsls は一度も答えていない（取り消されるまで待たせる）ので、
	// source が vtsls の診断が届けば、前の client の遅れた応答が移した文書に届いたことになる。
	// 移すときの空の一覧（client.take）は、tsgo の結果より前に届く。a.ts と b.ts の tsgo の結果が届くまで読み、その順は問わない。
	texts := map[ext.BufferID]string{1: "PULL", 2: h.texts[2]}
	pulled := map[ext.BufferID]bool{}
	h.diagnosticsUntil("a.ts and b.ts pulled from tsgo", func(p ext.DiagnosticSetParams) bool {
		for _, d := range p.Diagnostics {
			if d.Source == "vtsls" {
				t.Errorf("buffer %d received a diagnostic from vtsls after moving: %+v", p.Buffer, p)
			}
		}
		if text, ok := texts[p.Buffer]; ok && len(p.Diagnostics) > 0 {
			want := pullWant(text, "0")
			for i := range want {
				want[i].Source = "tsgo"
			}
			if !reflect.DeepEqual(p.Diagnostics, want) {
				t.Errorf("buffer %d diagnostics = %+v, want %+v", p.Buffer, p.Diagnostics, want)
			}
			pulled[p.Buffer] = true
		}
		return len(pulled) == len(texts)
	})
	h.waitLogFile(vtslsLog, "cancel of the pending request", func(e logEntry) bool { return e.Kind == "diagnostic cancelled" })
	for _, p := range pullRequestsIn(t, tsgoLog) {
		if p.PreviousResultID != "" {
			t.Errorf("tsgo received previousResultId %q, want none", p.PreviousResultID)
		}
	}
	// vtsls は止まり、予約していた問い合わせ直しは送られない。遅れた vtsls の応答は、移した文書に届かない。
	n := len(pullRequestsIn(t, vtslsLog))
	h.noDiagnostics("after moving", interFileInterval+300*time.Millisecond)
	if m := len(pullRequestsIn(t, vtslsLog)); m != n {
		t.Errorf("vtsls received %d requests after moving, want none", m-n)
	}
}
