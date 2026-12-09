package main

import (
	"encoding/json"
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
	h := startHost(t, hostOptions{args: []string{"-pull", "-pull-delay", "300ms"}, maxRestarts: -1})
	h.open(1, "a.go", "PULL ERR")
	// pull 型の応答が届く前は、push 型の一覧だけを、受け取った版の番号で送る。
	if got := h.diagnosticsAt(1, 1); len(got.Diagnostics) != 1 || got.Diagnostics[0].Severity != ext.SeverityError {
		t.Fatalf("push diagnostics = %+v", got.Diagnostics)
	}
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
