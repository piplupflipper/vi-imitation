package editor

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/internal/option"
	"github.com/piplupflipper/vi-imitation/internal/ui"
)

// docCand は、説明の窓の試験の候補（打った語が dq で始まるときに、偽の補完の提供者が返す）である。
type docCand struct {
	label   string
	resolve bool
}

// docCands は、説明の窓の試験の候補である。解決の答えは docResolve が決める。
//
//   - dqfast: すぐに説明を答える
//   - dqslow: docSlowDelay の後に説明を答える（言語サーバーが遅い）。取り消されたら誤りで答える
//   - dqhang: 取り消されるまで答えない（言語サーバーが止まった）
//   - dqnone: 解決のできない候補（gopls のように言語サーバーが解決を持たず、一覧の候補に説明も無い）
//   - dqfail: 解決が誤りで答える（言語サーバーが落ちた）
//   - dqempty: 解決できるが説明が空
//   - dqlong: 長い Markdown の説明（コードの囲みと、多バイトの文字を含む）
var docCands = []docCand{
	{"dqfast", true}, {"dqslow", true}, {"dqhang", true}, {"dqnone", false}, {"dqfail", true}, {"dqempty", true}, {"dqlong", true},
}

// docCandNames は、docCands の名前を , でつないだもの（一覧の並び）である。
const docCandNames = "dqfast,dqslow,dqhang,dqnone,dqfail,dqempty,dqlong"

// docSlowDelay は、dqslow の解決の答えの遅れである。
const docSlowDelay = 300 * time.Millisecond

// dqlongDoc は、dqlong の説明の本文である（LSP の拡張機能と同じく、detail をコードの囲みにして先頭に置いた Markdown）。
// 説明の行の _ は、言語サーバーと同じくエスケープする（#748）。
var dqlongDoc = func() string {
	var b strings.Builder
	b.WriteString("```go\nfunc dqlong(x int) string\n```\n\n")
	for i := range 40 {
		fmt.Fprintf(&b, "説明の%02d行目。my\\_valueの説明が続く。\n", i)
	}
	return b.String()
}()

// docResolve は、説明の窓の試験の候補（ID が d で始まる）の completion/resolve に答える（docCands の doc）。
func docResolve(ctx context.Context, p *ext.CompletionResolveParams, reply func(ext.CompletionResolveResult, error)) {
	var i int
	_, _ = fmt.Sscanf(p.ID, "d%d", &i)
	if i < 0 || i >= len(docCands) {
		reply(ext.CompletionResolveResult{}, nil)
		return
	}
	name := docCands[i].label
	res := ext.CompletionResolveResult{OK: true, Documentation: name + " の説明", Format: ext.PopupPlainText}
	switch name {
	case "dqslow", "dqhang":
		wait := docSlowDelay
		if name == "dqhang" {
			wait = 10 * time.Second
		}
		go func() {
			select {
			case <-time.After(wait):
				reply(res, nil)
			case <-ctx.Done():
				reply(ext.CompletionResolveResult{}, ctx.Err())
			}
		}()
		return
	case "dqfail":
		reply(ext.CompletionResolveResult{}, errors.New("language server exited"))
		return
	case "dqempty":
		res.Documentation = ""
	case "dqlong":
		res.Documentation, res.Format = dqlongDoc, ext.PopupMarkdown
	}
	reply(res, nil)
}

// idoc は、読み込んでいる client の説明の窓の描画の入力を返す（出していなければ nil）。
func (h *harness) idoc() (d *ui.CompletionDoc) {
	h.settleInsert()
	h.e.do(func() { d = h.e.here().uiInsertDoc() })
	return d
}

// idocText は、読み込んでいる client の説明の窓の本文を返す（出していなければ空）。
func (h *harness) idocText() string {
	if d := h.idoc(); d != nil {
		return d.Text
	}
	return ""
}

// waitIDoc は、説明の窓の本文が text（空なら出していない）になるまで待つ。
func (h *harness) waitIDoc(text string) {
	h.t.Helper()
	h.settleInsert()
	h.eventually("説明の窓 "+text, func() bool {
		d := h.e.here().uiInsertDoc()
		return (d == nil && text == "") || (d != nil && d.Text == text)
	})
}

// pendingResolves は、読み込んでいる client の、答えを待っている解決の数を返す。
func (h *harness) pendingResolves() (n int) {
	h.e.do(func() {
		if ic := h.e.icomp; ic != nil {
			for _, r := range ic.resolves {
				if !r.done {
					n++
				}
			}
		}
	})
	return n
}

// waitScreen は、偽の端末の画面が cond を満たすまで待つ。待ちきれなければ、最後の画面を出して失敗する。
func (h *harness) waitScreen(what string, cond func(scr string) bool) {
	h.t.Helper()
	h.settleInsert()
	deadline := time.Now().Add(10 * time.Second)
	for !cond(h.term.screen()) {
		if time.Now().After(deadline) {
			h.t.Fatalf("待ちきれない: %s\n%s", what, h.term.screen())
		}
		time.Sleep(time.Millisecond)
	}
}

// resolveSentCount は、送った completion/resolve の数を返す。
func (h *harness) resolveSentCount() (n uint64) {
	h.e.do(func() { n = h.e.insertComplete.resolveSent })
	return n
}

// 候補を選んでから completion.documentationDelayMs が経ったら、その候補の説明を一覧の右の窓に出す。窓を出している間に選ぶ候補を
// 替えたら、待たずに、新しい候補の答えが届くまで前の説明を出したままにし、届いたら替える。説明の無い候補（解決ができない、
// 解決が失敗した、説明が空）では出さない。Markdown の説明は、コードの囲みの行を除き、エスケープを解いて出す（#748）。
// 一覧を閉じたら閉じる（FR-427、FR-434）。
//
// req: FR-427, FR-434
func TestInsertDocAutoShow(t *testing.T) {
	h := startInsertComplete(t, "\n", Config{})
	var def int
	h.e.do(func() { def = h.e.options.Get(option.CompletionDocumentationDelayMs).Int() })
	if def != 200 {
		t.Fatalf("completion.documentationDelayMs の既定 = %d", def)
	}
	h.keys(":option.set completion.documentationDelayMs 1000<CR>idq")
	h.waitIMenu(docCandNames)
	h.keys("<Tab>")
	start := time.Now()
	if d := h.idoc(); d != nil && time.Since(start) < 900*time.Millisecond {
		t.Fatalf("遅れの前に出した: %q", d.Text)
	}
	h.waitIDoc("dqfast の説明")
	if e := time.Since(start); e < 900*time.Millisecond {
		t.Errorf("遅れ %v で出した", e)
	}
	// 1 行目はタブの行、2 行目がカーソルの行、3 行目が一覧の最初の行である。
	h.waitScreen("一覧の右の説明", func(scr string) bool {
		return strings.HasPrefix(strings.Split(scr, "\n")[2], "dqfast  function  dqfast の説明")
	})

	// 窓を出している間に替えたら、待たずに、答えが届くまで前の説明を出したままにする。
	h.keys("<Tab>")
	if got := h.idocText(); got != "dqfast の説明" {
		t.Errorf("dqslow の答えを待つ間の窓 = %q", got)
	}
	h.waitIDoc("dqslow の説明")
	// 解決ができない候補、解決が失敗した候補、説明が空の候補では出さない。
	for _, k := range []string{"<Tab><Tab>", "<Tab>", "<Tab>"} {
		h.keys(k)
		h.waitIDoc("")
	}
	h.keys("<Tab>")
	h.waitIDoc(dqlongDoc)
	h.waitScreen("Markdown の説明", func(scr string) bool {
		return strings.Contains(scr, "func dqlong(x int) string") && !strings.Contains(scr, "```") && strings.Contains(scr, "説明の00行目。my_valueの説明")
	})
	// 選んでいない状態へ戻ったら閉じる。
	h.keys("<Tab>")
	h.waitIDoc("")
	h.keys("<Esc>")
	if d := h.idoc(); d != nil {
		t.Errorf("一覧を閉じた後も出した: %q", d.Text)
	}
}

// 選ぶ候補を速く替え続けても（<Tab> を押し続ける）、答えを待つ解決は 1 つまでで、答えの届いた解決は送り直さない。
// 言語サーバーが遅い（dqslow）か止まった（dqhang）候補の解決は、選ぶ候補を替えたら取り消し、その答えは後から窓に出ない。
// 答えの届いた候補を確定するときは、同じ答えを使い、解決を送り直さず待たない（FR-425、FR-427）。
//
// req: FR-425, FR-427
func TestInsertDocRapidSelect(t *testing.T) {
	h := startInsertComplete(t, "\n", Config{Options: map[string]option.Value{option.CompletionDocumentationDelayMs: option.IntValue(0)}})
	h.keys("idq")
	h.waitIMenu(docCandNames)
	before := h.resolveSentCount()
	const cycles = 5
	for i := range cycles * 8 { // 7 個の候補と、選んでいない状態
		h.keys("<Tab>")
		if n := h.pendingResolves(); n > 1 {
			t.Fatalf("%d 回目の <Tab> の後に答えを待つ解決が %d 個", i+1, n)
		}
	}
	// 解決は、解決のできる 6 個の候補を選ぶたびに多くて 1 回である（答えの届いた候補は送り直さない）。
	if n := h.resolveSentCount() - before; n > 6*cycles {
		t.Errorf("送った解決 = %d、want <= %d", n, 6*cycles)
	}
	// dqfast の答えが届いた後に、離れて選び直しても送り直さない。
	h.keys("<Tab>")
	h.waitIDoc("dqfast の説明")
	sent := h.resolveSentCount()
	h.keys("<S-Tab><Tab>")
	h.waitIDoc("dqfast の説明")
	if n := h.resolveSentCount(); n != sent {
		t.Errorf("答えの届いた候補を選び直して解決を送った: %d → %d", sent, n)
	}
	// dqslow を選んですぐ dqfast へ戻ると、dqslow の解決は取り消し、その答えは後から窓に出ない。
	h.keys("<Tab><S-Tab>")
	h.waitIDoc("dqfast の説明")
	time.Sleep(docSlowDelay + 200*time.Millisecond)
	if got := h.idocText(); got != "dqfast の説明" {
		t.Errorf("取り消した解決の答えが出た: %q", got)
	}
	if strings.Contains(h.term.screen(), "dqslow の説明") {
		t.Errorf("取り消した解決の答えを描いた:\n%s", h.term.screen())
	}
	// dqhang を選んでから離れると、待っている解決は残らない。
	h.keys("<Tab><Tab><S-Tab><S-Tab>")
	h.waitIDoc("dqfast の説明")
	if n := h.pendingResolves(); n != 0 {
		t.Errorf("離れた後に答えを待つ解決 = %d", n)
	}
	sent = h.resolveSentCount()
	h.keys("<CR>")
	h.settleInsert()
	if got := h.text(); got != "dqfast" {
		t.Fatalf("確定の後 = %q", got)
	}
	if n := h.resolveSentCount(); n != sent {
		t.Errorf("答えの届いた候補の確定で解決を送り直した: %d → %d", sent, n)
	}
	if got := h.message(); got != "" {
		t.Errorf("確定の知らせ = %q", got)
	}
}

// 一覧を出している間の <C-@> は、説明の窓を出していれば閉じ、出していなければ待たずに出す（completion.documentation が偽でも出せる）。
// 窓を出している間の <C-f> と <C-b> は説明を 4 行ずつ送り、出していないときは利用者の割り当てのとおりに働く。
// 補完のキーはマクロに記録しない（FR-427、FR-434）。
//
// req: FR-427, FR-434
func TestInsertDocKeys(t *testing.T) {
	h := startInsertComplete(t, "\n", Config{
		Options:       map[string]option.Value{option.CompletionDocumentation: option.BoolValue(false)},
		KeymapActions: map[string]map[string]string{"insert": {"<C-f>": "insert.right", "<C-b>": "insert.left"}},
	})
	h.keys("qaidql")
	h.waitIMenu("dqlong,dqslow,dqfail") // 前方一致の dqlong を先に出す
	h.keys("<Tab>")
	time.Sleep(300 * time.Millisecond)
	if d := h.idoc(); d != nil {
		t.Fatalf("completion.documentation が偽で自動で出した: %q", d.Text)
	}
	h.keys("<C-@>")
	h.waitIDoc(dqlongDoc)
	for _, tt := range []struct {
		keys string
		want int
	}{{"<C-f>", 4}, {"<C-f><C-f>", 12}, {"<C-b>", 8}, {"<C-f><C-f><C-f><C-f><C-f><C-f><C-f><C-f><C-f><C-f>", -1}, {"<C-b><C-b><C-b><C-b><C-b><C-b><C-b><C-b><C-b><C-b><C-b><C-b>", 0}} {
		h.keys(tt.keys)
		d := h.idoc()
		if d == nil {
			t.Fatalf("%s の後に窓を閉じた", tt.keys)
		}
		var height, total int
		h.e.do(func() { height, total, _ = h.e.here().insertDocShown(h.e.icomp) })
		want := tt.want
		if want < 0 {
			want = total - height
		}
		if d.Scroll != want {
			t.Errorf("%s の後の位置 = %d, want %d（窓 %d 行、本文 %d 行）", tt.keys, d.Scroll, want, height, total)
		}
	}
	h.keys("<C-f>")
	// 囲みの行を除いた本文は、func dqlong の行、空行、説明の00行目… なので、4 行送ると説明の02行目から出す。
	h.waitScreen("4 行送った窓", func(scr string) bool {
		return strings.Contains(scr, "説明の02行目") && !strings.Contains(scr, "説明の01行目") && !strings.Contains(scr, "func dqlong")
	})
	if mi := h.imenu(); mi.line != "dql" || mi.cursor != 3 || mi.items != "dqlong,dqslow,dqfail" {
		t.Fatalf("窓を送る間にバッファかカーソルが変わった: %+v", mi)
	}
	h.keys("<C-@>")
	h.waitIDoc("")
	// 窓を閉じた後の <C-f> と <C-b> は、利用者の割り当て（右へ、左へ）として働く。左へ動くと一覧も閉じる。
	h.keys("<C-b>")
	if mi := h.imenu(); mi.cursor != 2 || mi.items != "" {
		t.Errorf("窓を閉じた後の <C-b>: %+v", mi)
	}
	h.keys("<Esc>q")
	h.settleInsert()
	// <Tab>、<C-@>、窓を送った <C-f> と <C-b> は記録せず、窓を閉じた後の <C-b>（\x02）は記録する。
	if got := h.regOf('a').Text; got != "idql\x02\x1b" {
		t.Errorf("記録 = %q", got)
	}
}

// <C-@> で閉じた窓は、「候補は途中まで」の問い直しで答えが替わっても、同じ候補を選んだままなら出し直さない。
// 打ち足しの間も、同じ候補の説明は送った位置を保つ（FR-427）。
//
// req: FR-427
func TestInsertDocSameCandidateAcrossAnswers(t *testing.T) {
	h := startInsertComplete(t, "\n", Config{Options: map[string]option.Value{option.CompletionDocumentationDelayMs: option.IntValue(0)}})
	h.keys("idql")
	h.waitIMenu("dqlong,dqslow,dqfail")
	h.keys("<Tab>")
	h.waitIDoc(dqlongDoc)
	h.keys("<C-f>")
	before := h.completeSentCount()
	h.keys("o")
	h.waitIMenu("dqlong,dqslow")
	if n := h.completeSentCount(); n == before {
		t.Fatal("打ち足しで問い直していない（試験の前提が崩れた）")
	}
	h.waitIDoc(dqlongDoc)
	if d := h.idoc(); d == nil || d.Scroll != docScrollLines {
		t.Errorf("問い直した後の窓 = %+v", d)
	}
	h.keys("<C-@>")
	h.waitIDoc("")
	h.keys("n")
	h.waitIMenu("dqlong")
	time.Sleep(100 * time.Millisecond)
	if d := h.idoc(); d != nil {
		t.Errorf("閉じた窓が問い直しの後に出直した")
	}
}

// 答えが次のキーより先に届いても、「候補は途中まで」の答えなら、打ち足した文字に合う候補が 1 つも無くなった後も問い合わせ直し、
// 新しい候補を出す（FR-422）。1 文字ごとに答えを待つので、説明の窓の試験の候補が、キーと答えの順序に依らずに出ることも確かめる（#962）。
//
// req: FR-422
func TestInsertCompleteIncompleteAnswerBeforeNextKey(t *testing.T) {
	h := startInsertComplete(t, "\n", Config{})
	for _, tt := range []struct{ keys, want string }{
		{"id", "dropme"}, // dq の候補を含まない答え
		{"q", docCandNames},
		{"o", "dqslow,dqnone,dqlong"},
	} {
		h.keys(tt.keys)
		h.waitIMenu(tt.want)
		h.eventually(tt.keys+" の答え", func() bool { return h.e.icomp.comp.Pending() == 0 })
	}
}

// 説明の無い候補を選んだら、窓を閉じた扱いにする。次に説明のある候補を選んだら、completion.documentationDelayMs を待ってから出し、
// completion.documentation が偽なら自動では出さない。<C-@> で出した窓も、説明の無い候補で閉じた後は自動の設定に戻る（blink.cmp と同じ）。
// <C-@> で出し直した窓は、説明の先頭から出す（#687 のレビュー。gopls の fa → <Tab><Tab> → <S-Tab> で false → <Tab> の再現）。
//
// req: FR-427, FR-434
func TestInsertDocClosedByNoDoc(t *testing.T) {
	// dqo に合う候補は dqslow、dqnone（説明が無い）、dqlong の順である。
	h := startInsertComplete(t, "\n", Config{Options: map[string]option.Value{option.CompletionDocumentationDelayMs: option.IntValue(600)}})
	h.keys("idqo")
	h.waitIMenu("dqslow,dqnone,dqlong")
	h.keys("<Tab>")
	h.waitIDoc("dqslow の説明")
	h.keys("<Tab>")
	h.waitIDoc("")
	h.keys("<Tab>")
	start := time.Now()
	if d := h.idoc(); d != nil && time.Since(start) < 500*time.Millisecond {
		t.Fatalf("説明の無い候補の後に、遅れを待たずに出した: %.20q", d.Text)
	}
	h.waitIDoc(dqlongDoc)

	// completion.documentation が偽なら、<C-@> で出した窓も、説明の無い候補で閉じた後は自動では出さない。
	h = startInsertComplete(t, "\n", Config{Options: map[string]option.Value{
		option.CompletionDocumentation: option.BoolValue(false), option.CompletionDocumentationDelayMs: option.IntValue(0),
	}})
	h.keys("idqo")
	h.waitIMenu("dqslow,dqnone,dqlong")
	h.keys("<Tab><C-@>")
	h.waitIDoc("dqslow の説明")
	h.keys("<Tab>") // dqnone
	h.waitIDoc("")
	h.keys("<Tab>") // dqlong
	time.Sleep(300 * time.Millisecond)
	if d := h.idoc(); d != nil {
		t.Fatalf("completion.documentation が偽なのに、説明の無い候補の後に出した: %.20q", d.Text)
	}
	// <C-@> で出し、送ってから閉じて出し直すと、説明の先頭から出す。
	h.keys("<C-@>")
	h.waitIDoc(dqlongDoc)
	h.keys("<C-f><C-@>")
	h.waitIDoc("")
	h.keys("<C-@>")
	h.waitIDoc(dqlongDoc)
	if d := h.idoc(); d == nil || d.Scroll != 0 {
		t.Errorf("出し直した窓の位置 = %+v", d)
	}
}

// 説明の窓は client ごとに持ち、選んだ client の画面にだけ出す。フォーカスを失った client でも、遅れの後に出す。
// ほかの client がキーを打っている間に遅れが過ぎても、選んだ client の窓に出す（FR-427）。
//
// req: FR-427
func TestInsertDocClients(t *testing.T) {
	h := startInsertComplete(t, "\n", Config{})
	var dir string
	h.e.do(func() { dir = filepath.Dir(h.cur().path) })
	bpath := filepath.Join(dir, "b.compft")
	if err := os.WriteFile(bpath, []byte("\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	b := h.attach(ClientInfo{ID: 2, Files: []string{bpath}})
	h.eventually("b.compft の写し", func() bool {
		n := 0
		for _, m := range h.e.msgHistory {
			if strings.Contains(m.Text, "compx open") {
				n++
			}
		}
		return n >= 2
	})
	focusEvent(h.term, false)
	h.waitUnfocused(h.term, true)

	h.keys("idq")
	h.waitScreen("A の一覧", func(scr string) bool { return strings.Contains(scr, "dqlong") })
	// A で選んだ直後に B で打つ。A の遅れは B のキーの処理の間に過ぎる。
	h.keys("<Tab>")
	b.keys("idqs")
	h.waitScreen("A の説明", func(scr string) bool { return strings.Contains(scr, "dqfast の説明") })
	b.keys("<Tab>")
	h.settleInsert()
	deadline := time.Now().Add(10 * time.Second)
	for !strings.Contains(b.term.screen(), "dqslow の説明") {
		if time.Now().After(deadline) {
			t.Fatalf("B の説明が出ない:\n%s", b.term.screen())
		}
		time.Sleep(time.Millisecond)
	}
	if scr := h.term.screen(); strings.Contains(scr, "dqslow の説明") || !strings.Contains(scr, "dqfast の説明") {
		t.Errorf("A の画面:\n%s", scr)
	}
	if scr := b.term.screen(); strings.Contains(scr, "dqfast の説明") {
		t.Errorf("B の画面に A の説明を出した:\n%s", scr)
	}
	// A が閉じても B の窓は出たまま。
	h.keys("<Esc>")
	h.waitScreen("A の窓を閉じた", func(scr string) bool { return !strings.Contains(scr, "dqfast の説明") })
	h.settleInsert()
	if scr := b.term.screen(); !strings.Contains(scr, "dqslow の説明") {
		t.Errorf("A の <Esc> で B の窓を閉じた:\n%s", scr)
	}
}
