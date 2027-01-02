package editor

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/ext/server"
	"github.com/piplupflipper/vi-imitation/internal/buffer"
	"github.com/piplupflipper/vi-imitation/internal/command"
	"github.com/piplupflipper/vi-imitation/internal/exthost"
	"github.com/piplupflipper/vi-imitation/internal/option"
)

// fakeCand は、偽の補完の提供者（fakeCompletion）が返す候補である。imports は、追加の編集でファイルの先頭に入れる行である。
type fakeCand struct {
	label, detail, desc, text, kind string
	resolve                         bool
	imports                         string
	dropped                         bool
}

// fakeCands は、偽の補完の提供者の候補である。打った語（カーソルの前の語）に ext.MatchCompletion で合うものを返す。
// 解決のできる候補（my_ で始まるもの）の解決の答えは fakeResolve が決める。
var fakeCands = []fakeCand{
	{label: "foobar", kind: "variable"},
	{label: "fooqux", kind: "variable"},
	{label: "rand", desc: "math/rand", kind: "module", imports: "import \"math/rand\"\n"},
	{label: "rand", desc: "crypto/rand", kind: "module", imports: "import \"crypto/rand\"\n"},
	{label: "my_function", detail: "(x)", kind: "function", resolve: true},
	{label: "my_slow", kind: "function", resolve: true},
	{label: "my_addline", kind: "function", resolve: true},
	{label: "my_inside", kind: "function", resolve: true},
	{label: "my_badresolve", kind: "function", resolve: true},
	{label: "my_okfalse", kind: "function", resolve: true},
	{label: testEAcute + "clair", kind: "variable"},
	{label: "dropme", kind: "variable", dropped: true},
	{label: "zzimport", kind: "variable", imports: "import zz\n"},
	{label: "multi", text: "multi\nline", kind: "text"},
	{label: "ref_okfalse", kind: "function", resolve: true, imports: "import ref\n"},
}

// fakeResolveDelay は、my_function の解決の答えの遅れである（確定のときに答えを待つことになる。resolveTimeout より短い）。
const fakeResolveDelay = 60 * time.Millisecond

// registerFakeCompletion は、インサートモードの補完の提供者のハンドラーを登録する（completion/request と completion/resolve）。
//
//   - 打った語が big で始まれば、big0000 から big0999 の 1000 個を返す
//   - 打った語が dq で始まれば、説明の窓の試験の候補（docCands）を「候補は途中まで」として返す。d だけなら、docCands を入れずに
//     「候補は途中まで」として返す
//   - カーソルの前が "." なら、member を範囲の空な候補として返す。ほかの語の文字でない文字の後は 0 件を返す
//   - my_function の解決は fakeResolveDelay の後に、my_slow は 400 ms の後に、追加の編集（"from m import <名前>" の行）を答える
//   - my_addline の解決は、答える前にファイルの先頭へ "# added" の行を buffer/edit で足す（ほかの client が上に 1 行足したことの代役）
//   - my_inside の解決は、答える前にカーソルの行の 3 バイト目（打った語の内側）へ QQ を buffer/edit で入れる
//   - my_badresolve の解決は、検査を通らない答え（未知の形式）を返す
//   - my_okfalse と ref_okfalse の解決は、OK を偽で答える。ref_okfalse は、一覧の候補が追加の編集を持つ
func registerFakeCompletion(s *server.Server) {
	s.OnBufferOpen(func(context.Context, *server.BufferOpenEvent) {
		_ = s.ShowMessage(ext.MessageInfo, "compx open")
	})
	// 打った語が slo で始まれば、答えを slowDelay だけ遅らせる（答えを待っている間のキーを確かめるため。取り消されたら誤りで答える）。
	s.CompletionAsync(func(ctx context.Context, b *server.Buffer, p *ext.CompletionRequestParams, reply func(ext.CompletionRequestResult, error)) {
		res := fakeCompletionAnswer(b, p)
		before := b.Line(p.Position.Line)[:p.Position.Byte]
		if !strings.HasPrefix(before[strings.LastIndexAny(before, " \t.")+1:], "slo") {
			reply(res, nil)
			return
		}
		go func() {
			select {
			case <-time.After(slowDelay):
				reply(res, nil)
			case <-ctx.Done():
				reply(ext.CompletionRequestResult{}, ctx.Err())
			}
		}()
	})
	s.CompletionResolveAsync(fakeResolve(s))
	s.SignatureHelpAsync(fakeSignature(s)) // シグネチャ（insertsig_test.go）
}

// fakeCompletionAnswer は、偽の補完の提供者の completion/request の答えである（registerFakeCompletion の doc）。
func fakeCompletionAnswer(b *server.Buffer, p *ext.CompletionRequestParams) ext.CompletionRequestResult {
	{
		line := b.Line(p.Position.Line)
		cur := p.Position.Byte
		// 打った語は、空白か "." の後ろからカーソルまでにする（結合文字も語に含める。LSP の拡張機能は ext.CompletionWordStart を使う）。
		start := strings.LastIndexAny(line[:cur], " \t.") + 1
		word := line[start:cur]
		// gopls と同じく、語の途中の候補の範囲の終わりは、カーソルの後ろの語の文字の終わりまでにする（PR #684 のレビューの申し送り）。
		end := cur
		for end < len(line) && ext.IsCompletionWordRune(rune(line[end])) {
			end++
		}
		res := ext.CompletionRequestResult{OK: true}
		switch {
		case strings.Contains(line[:cur], "sn_"):
			res.Items = lspSnipAnswer(line, p.Position) // スニペットの書式の候補（lspsnippet_test.go）
			return res
		case strings.HasSuffix(line[:cur], `"ke`) && strings.HasPrefix(line[cur:], `"`):
			// pyright の辞書のキーと同じく、範囲は開きの引用符から閉じの引用符の後ろまでである（カーソルの後ろの " を <Del> で消す）。
			res.Items = []ext.CompletionItem{{Label: `"keyname"`, Start: cur - 3, End: cur + 1, Kind: "constant"}}
			return res
		case start > 0 && line[start-1] == '.':
			// vtsls と同じく、"." の直後の候補は、範囲が "." を含み、入れる文字列と絞り込みの文字列が "." で始まる（同 申し送り）。
			if ok, _ := ext.MatchCompletion("."+word, ".member"); ok {
				res.Items = []ext.CompletionItem{{Label: "member", Text: ".member", Filter: ".member", Start: start - 1, End: end, Kind: "field"}}
			}
			return res
		case strings.HasPrefix(word, "dq"):
			// 説明の窓の試験の候補（insertdoc_test.go の docCands）。gopls と同じく「候補は途中まで」と答え、打つたびに問い直させる。
			res.Incomplete = true
			for i, c := range docCands {
				if ok, _ := ext.MatchCompletion(word, c.label); ok {
					res.Items = append(res.Items, ext.CompletionItem{
						ID: fmt.Sprintf("d%d", i), Label: c.label, Start: start, End: end, Kind: "function", Resolve: c.resolve,
					})
				}
			}
			return res
		case strings.HasPrefix(word, "big"):
			for i := range 1000 {
				res.Items = append(res.Items, ext.CompletionItem{
					Label: fmt.Sprintf("big%04d", i), Start: start, End: cur, Kind: "variable", Description: "pkg/big",
				})
			}
			return res
		}
		// d だけの答えには、dq で始まる候補（docCands）を入れない。「候補はすべて」と答えると、本体は dq まで打っても問い合わせ直さず
		// （FR-422）、この答えが q のキーより先に届いたときだけ dq の候補が出なくなるので、「候補は途中まで」と答える（#962）。
		res.Incomplete = word == "d"
		for i, c := range fakeCands {
			if ok, _ := ext.MatchCompletion(word, c.label); !ok {
				continue
			}
			it := ext.CompletionItem{
				ID: fmt.Sprint(i), Label: c.label, LabelDetail: c.detail, Description: c.desc, Text: c.text, Start: start, End: end,
				Kind: c.kind, Resolve: c.resolve, EditsDropped: c.dropped,
			}
			if c.imports != "" {
				it.Edits = []ext.Edit{{Text: c.imports}}
			}
			res.Items = append(res.Items, it)
		}
		return res
	}
}

// fakeResolve は、偽の補完の提供者の completion/resolve のハンドラーである（registerFakeCompletion の doc）。
func fakeResolve(s *server.Server) server.AsyncCompletionResolveHandler {
	return func(ctx context.Context, b *server.Buffer, p *ext.CompletionResolveParams, reply func(ext.CompletionResolveResult, error)) {
		if strings.HasPrefix(p.ID, "d") {
			docResolve(ctx, p, reply)
			return
		}
		if strings.HasPrefix(p.ID, "s") {
			lspSnipResolve(s, b, p, reply)
			return
		}
		var i int
		_, _ = fmt.Sscan(p.ID, &i)
		if i < 0 || i >= len(fakeCands) {
			reply(ext.CompletionResolveResult{}, nil)
			return
		}
		name := fakeCands[i].label
		edits := []ext.Edit{{Text: "from m import " + name + "\n"}}
		res := ext.CompletionResolveResult{OK: true, Documentation: "doc of " + name, Edits: &edits}
		id, version := b.ID(), b.Version()
		var cursorLine int
		for l := range b.LineCount() {
			if strings.Contains(b.Line(l), "my_") {
				cursorLine = l
			}
		}
		go func() {
			edit := func(e ext.Edit) {
				_, _ = s.Edit(context.Background(), ext.BufferEditParams{Buffer: id, Transaction: ext.Transaction{BaseVersion: version, Edits: []ext.Edit{e}}})
			}
			switch name {
			case "my_function":
				time.Sleep(fakeResolveDelay)
			case "my_slow":
				time.Sleep(400 * time.Millisecond)
			case "my_addline":
				edit(ext.Edit{Text: "# added\n"})
			case "my_inside":
				p := ext.Position{Line: cursorLine, Byte: 3}
				edit(ext.Edit{Range: ext.Range{Start: p, End: p}, Text: "QQ"})
			case "my_badresolve":
				res.Format = "html"
			case "my_okfalse", "ref_okfalse":
				res = ext.CompletionResolveResult{}
			}
			reply(res, nil)
		}()
	}
}

// completionSpecs は、ファイルの種類 compft の補完とシグネチャの提供者 compx の定義を返す。
func completionSpecs(t *testing.T) []exthost.Spec {
	t.Helper()
	return completionSpecsOps(t, ext.OpCompletion, ext.OpSignatureHelp)
}

// completionSpecsOps は、ファイルの種類 compft の提供者 compx の定義を、provides を ops にして返す。
func completionSpecsOps(t *testing.T, ops ...ext.Operation) []exthost.Spec {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ms := []ext.Manifest{{
		ID: "compx", Command: exe, Args: []string{fakeExtFlag, fakeCompletion},
		Activation: []ext.Activation{{On: ext.ActivationFileType, Pattern: "compft"}},
		Provides:   ops,
	}}
	if _, err := ext.ValidateManifests(ms); err != nil {
		t.Fatal(err)
	}
	return []exthost.Spec{{Manifest: ms[0], Dir: t.TempDir()}}
}

// startInsertComplete は、80 列 24 行の偽の端末で、中身 text の a.compft を開いたエディタを起動する。cfg の WorkDir、Extensions、
// FileTypes は上書きする。
func startInsertComplete(t *testing.T, text string, cfg Config) *harness {
	t.Helper()
	term := newFakeTerm()
	term.w, term.h = 80, 24
	return startInsertCompleteTerm(t, term, text, cfg)
}

// startInsertCompleteTerm は、startInsertComplete の、偽の端末 term を使う形である。
func startInsertCompleteTerm(t *testing.T, term *fakeTerm, text string, cfg Config) *harness {
	t.Helper()
	dir := writeFiles(t, map[string]string{"a.compft": text})
	cfg.WorkDir, cfg.Extensions, cfg.FileTypes = dir, completionSpecs(t), map[string]string{".compft": "compft"}
	h := startTerm(t, term, cfg, "a.compft")
	// 拡張機能がバッファの写しを持つまでの問い合わせは OK が偽になるので、開いた知らせを待つ。
	h.waitSeen("compx open")
	return h
}

// imenuInfo は、インサートモードの補完の一覧と、カーソルの行の状態である。
type imenuInfo struct {
	items    string // 一覧の名前を , でつないだもの。出していなければ空
	details  string // 一覧の補足の欄を , でつないだもの
	selected int
	line     string
	cursor   int
	mode     command.Mode
}

// imenu は、読み込んでいる client のインサートモードの補完の一覧を返す。
func (h *harness) imenu() (mi imenuInfo) {
	h.settleInsert()
	h.e.do(func() { mi = imenuOf(h.e) })
	return mi
}

// imenuOf は、イベントループの goroutine で、インサートモードの補完の一覧を返す。
func imenuOf(e *Editor) imenuInfo {
	cur := e.cur.state.Cursor()
	mi := imenuInfo{line: e.cur.buf.Line(cur.Line), cursor: cur.Byte, mode: e.cur.state.Mode(), selected: -1}
	if m := e.here().uiInsertMenu(); m != nil {
		mi.items, mi.selected = strings.Join(m.Items, ","), m.Selected
		mi.details = strings.Join(m.Details, ",")
	}
	return mi
}

// waitIMenu は、インサートモードの補完の一覧の名前が items になるまで待つ。
func (h *harness) waitIMenu(items string) {
	h.t.Helper()
	h.settleInsert()
	h.eventually("補完の一覧 "+items, func() bool { return imenuOf(h.e).items == items })
}

// settleInsert は、キーの処理と、確定した候補の解決の待ちが終わるまで待つ。
func (h *harness) settleInsert() {
	h.t.Helper()
	h.settle()
	h.eventually("解決の待ち", func() bool {
		for _, c := range h.clients() {
			if c.resolveWait != nil {
				return false
			}
		}
		return h.e.keys.empty()
	})
	h.settle()
}

// completeSentCount は、送った completion/request の数を返す。
func (h *harness) completeSentCount() (n uint64) {
	h.e.do(func() { n = h.e.insertComplete.sent })
	return n
}

// 打つたびに提供者へ問い合わせ、候補をカーソルの行の下に出す（前もって選ばない。補足と種類も出す）。<Tab> と <C-n> で次の、
// <S-Tab> と <C-p> で前の候補を選び、<CR> は選んだ候補を入れて改行を入れない。入れた直後の中身では問い合わせない。
// 選んでいないときの <CR> は、一覧を閉じて改行を入れる（FR-420、FR-423）。
//
// req: FR-420, FR-423
func TestInsertCompleteSelect(t *testing.T) {
	h := startInsertComplete(t, "\n", Config{})
	h.keys("ifo")
	h.waitIMenu("foobar,fooqux")
	if mi := h.imenu(); mi.selected != -1 || mi.line != "fo" {
		t.Fatalf("出したとき: %+v", mi)
	}
	// 画面の 1 行目はタブの行、2 行目がカーソルの行である。
	if scr := h.term.screen(); !strings.Contains(scr, "foobar variable") || !strings.Contains(strings.Split(scr, "\n")[2], "foobar") {
		t.Errorf("一覧はカーソルの行の下に出す:\n%s", scr)
	}
	for _, tt := range []struct {
		keys string
		want int
	}{{"<Tab>", 0}, {"<C-n>", 1}, {"<Down>", -1}, {"<S-Tab>", 1}, {"<C-p>", 0}} {
		h.keys(tt.keys)
		if mi := h.imenu(); mi.selected != tt.want || mi.line != "fo" {
			t.Fatalf("%s の後: %+v, want selected %d", tt.keys, mi, tt.want)
		}
	}
	h.keys("<C-n><CR>")
	before := h.completeSentCount()
	if mi := h.imenu(); mi.line != "fooqux" || mi.cursor != 6 || mi.items != "" || mi.mode != command.ModeInsert {
		t.Fatalf("<CR> で入れた後: %+v", mi)
	}
	if n := h.completeSentCount(); n != before {
		t.Errorf("入れた直後の中身で問い合わせた: %d → %d", before, n)
	}
	// 選んでいないときの <CR> は、一覧を閉じて改行を入れる。
	h.keys(" fo")
	h.waitIMenu("foobar,fooqux")
	h.keys("<CR>")
	h.settleInsert()
	if got := h.text(); got != "fooqux fo\n" { // 改行を入れたので、空の 2 行目がある
		t.Errorf("選んでいない <CR> の後 = %q", got)
	}
}

// 一覧を出していないときの <C-n>、<C-p>、<C-e>、<C-y>、<Tab>、<CR> は、答えを待っている間も、利用者の割り当てを含む
// インサートモードのキーとして働く（FR-423）。一覧を出している間の <C-e> は一覧を閉じる。
//
// req: FR-423
func TestInsertCompleteKeysWithoutMenu(t *testing.T) {
	h := startInsertComplete(t, "abc\ndef\n", Config{KeymapActions: map[string]map[string]string{
		"insert": {"<C-e>": "insert.line-end", "<C-n>": "insert.down"},
	}})
	// slo で始まる語の答えは slowDelay だけ遅れるので、slo の直後に打つ <C-e> と <C-n> は、答えを待っている間のキーである。
	before := h.completeSentCount()
	h.keys("islo<C-e>")
	h.settleInsert()
	if c := h.cursor(); c.Line != 0 || c.Byte != len("sloabc") {
		t.Fatalf("答えを待つ間の <C-e> の後のカーソル = %+v（行末へ動くはず）", c)
	}
	h.keys("slo<C-n>")
	h.settleInsert()
	if c := h.cursor(); c.Line != 1 {
		t.Fatalf("答えを待つ間の <C-n> の後のカーソル = %+v（下の行へ移るはず）", c)
	}
	if n := h.completeSentCount(); n < before+2 {
		t.Fatalf("slo で問い合わせていない（試験の前提が崩れた）: %d → %d", before, n)
	}
	if got := h.text(); got != "sloabcslo\ndef" {
		t.Fatalf("答えを待つ間のキーの後 = %q", got)
	}
	h.keys("<Esc>A<Tab><C-y><CR>")
	h.settleInsert()
	if got := h.text(); got != "sloabcslo\ndef\t\n" {
		t.Fatalf("一覧の無い <Tab><C-y><CR> の後 = %q", got)
	}
	h.keys("fo")
	h.waitIMenu("foobar,fooqux")
	h.keys("<C-e>")
	if mi := h.imenu(); mi.items != "" || mi.line != "fo" {
		t.Errorf("一覧を出している間の <C-e> の後: %+v", mi)
	}
}

// Go のファイルで ran と打ち、<Tab><Tab> で 2 つ目の rand（補足 crypto/rand）を選んでから d<CR> と打つと、math/rand の rand に
// 替わらずに crypto/rand の候補が入り、crypto/rand の import が足される（FR-423 の例）。インサートモードを抜けた後の u 1 回で、
// 打った文字、入れた候補、追加の編集が一緒に戻る（FR-426）。
//
// req: FR-423, FR-424, FR-426
func TestInsertCompleteKeepSameCandidate(t *testing.T) {
	h := startInsertComplete(t, "package p\n\n", Config{})
	h.keys("jiran")
	h.waitIMenu("rand,rand")
	if mi := h.imenu(); mi.details != "math/rand,crypto/rand" {
		t.Fatalf("補足: %+v", mi)
	}
	h.keys("<Tab><Tab>d")
	if mi := h.imenu(); mi.items != "rand,rand" || mi.selected != 1 {
		t.Fatalf("d を打ち足した後: %+v", mi)
	}
	h.keys("<CR>")
	h.settleInsert()
	if got := h.text(); got != "import \"crypto/rand\"\npackage p\nrand" {
		t.Fatalf("確定の後 = %q", got)
	}
	if c := h.cursor(); c.Line != 2 || c.Byte != 4 {
		t.Errorf("カーソル = %+v", c)
	}
	h.keys("<Esc>u")
	h.settle()
	if got := h.text(); got != "package p\n" {
		t.Errorf("u の後 = %q", got)
	}
}

// 場面ごとの記録（基本設計 6.3 の 2/2 の「解決の待ち」の表）。解決を待ってから入れる候補 my_function を qaimy_fun<Tab><CR><Esc>q で
// 入れると、待ちの有無と、待つ間に <Esc> を打ったかに依らず、記録は imy_fun の後に <BS> 6 つと my_function<Esc> が並び、
// @a と . は my_function を入れる（追加の編集は記録しない）。<CR> の後に x を打てば記録の末尾に x が並ぶ。
// 待つ間にほかの編集が範囲の内側へ挿入したら、確定をやめ、記録からも候補の列を除く。
//
// req: FR-425, FR-426
func TestInsertCompleteRecordScenes(t *testing.T) {
	want := "imy_fun" + strings.Repeat("\b", 6) + "my_function\x1b"
	for _, tt := range []struct {
		name string
		// keys は、一覧が出た後に続けて送るキーで、after は、待ちが終わった後に送るキーである。
		keys, after, wantReg, wantLine string
	}{
		{"待った後に <Esc>", "<Tab><CR>", "<Esc>q", want, "my_function"},
		{"待つ間に <Esc>", "<Tab><CR><Esc>", "q", want, "my_function"},
		{"待つ間に x と <Esc>", "<Tab><CR>x<Esc>", "q", "imy_fun" + strings.Repeat("\b", 6) + "my_functionx\x1b", "my_functionx"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			h := startInsertComplete(t, "\n\n\n", Config{})
			h.keys("qaimy_fun")
			h.waitIMenu("my_function")
			h.keys(tt.keys)
			h.settleInsert()
			h.keys(tt.after)
			h.settleInsert()
			if got := h.regOf('a').Text; got != tt.wantReg {
				t.Fatalf("記録 = %q, want %q", got, tt.wantReg)
			}
			if got := h.text(); got != "from m import my_function\n"+tt.wantLine+"\n\n" {
				t.Fatalf("その場の結果 = %q", got)
			}
			before := h.completeSentCount()
			// 次の行で . を、その次の行で @a を打つ。
			h.keys("j.")
			h.settleInsert()
			h.keys("j@a")
			h.settleInsert()
			lines := strings.Split(h.text(), "\n")
			if len(lines) != 4 || lines[1] != tt.wantLine || lines[2] != tt.wantLine || lines[3] != tt.wantLine {
				t.Errorf(". と @a の後 = %q", lines)
			}
			if strings.Count(h.text(), "import") != 1 {
				t.Errorf("再生で追加の編集を当てた: %q", h.text())
			}
			if n := h.completeSentCount(); n != before {
				t.Errorf("再生で問い合わせた: %d → %d", before, n)
			}
		})
	}
	t.Run("待つ間に範囲の内側へ挿入", func(t *testing.T) {
		h := startInsertComplete(t, "\n", Config{})
		h.keys("qaimy_ins")
		h.waitIMenu("my_inside")
		h.keys("<Tab><CR>")
		h.settleInsert()
		if got := h.message(); got != "候補を求めた後に行が変わったので、候補を入れなかった" {
			t.Errorf("確定をやめた知らせ = %q", got)
		}
		h.keys("<Esc>q")
		h.settleInsert()
		if got := h.regOf('a').Text; got != "imy_ins\x1b" {
			t.Errorf("記録 = %q", got)
		}
		if got := h.text(); got != "my_QQins" {
			t.Errorf("その場の結果 = %q", got)
		}
		h.keys("o<Esc>@a")
		h.settleInsert()
		if got := h.text(); got != "my_QQins\nmy_ins" {
			t.Errorf("@a の後 = %q", got)
		}
	})
}

// 候補を選んだ後、ほかの編集がカーソルの行を変え、その後の最初のキーが確定のキーなら、解決を待つ間に変わったときと同じく、
// 改行を入れずに確定をやめて知らせ、記録にも残らない。次の <CR> は改行を入れる（#992）。
// 選んでいないときと、キーマップの展開の中で自分のキーが行を変えた後の <CR> は、改行を入れる。変わった後に先に別のキーを打ったときは、
// 選んだ候補が一覧に残らなければ（ここで使う提供者の候補は残らない）、続く <CR> は改行を入れる（FR-423）。
//
// req: FR-423, FR-424, FR-426
func TestInsertCompleteChangedBeforeAccept(t *testing.T) {
	const aborted = "候補を求めた後に行が変わったので、候補を入れなかった"
	at := func(line, b int) buffer.Position { return buffer.Position{Line: line, Byte: b} }
	inside := buffer.Edit{Range: buffer.Range{Start: at(1, 1), End: at(1, 1)}, Text: "QQ"}
	for _, tt := range []struct {
		name, typed, menu, sel string
		edit                   buffer.Edit
		keys                   string
		message, text, record  string
	}{
		{"<CR>", "fo", "foobar,fooqux", "<Tab>", inside, "<CR>", aborted, "top\nfQQo\nend", "fo"},
		{"<C-y>", "fo", "foobar,fooqux", "<Tab>", inside, "<C-y>", aborted, "top\nfQQo\nend", "fo"},
		{"2 回目の <CR>", "fo", "foobar,fooqux", "<Tab>", inside, "<CR><CR>", "", "top\nfQQo\n\nend", "fo\r"},
		{"解決のできる候補", "my_fun", "my_function", "<Tab>", inside, "<CR>", aborted, "top\nmQQy_fun\nend", "my_fun"},
		{"スニペットの候補", "sn_aro", "sn_around", "<Tab>", inside, "<CR>", aborted, "top\nsQQn_aro\nend", "sn_aro"},
		{"打った文字の書き換え", "fo", "foobar,fooqux", "<Tab>", buffer.Edit{Range: buffer.Range{Start: at(1, 1), End: at(1, 2)}, Text: "x"}, "<CR>", aborted, "top\nfx\nend", "fo"},
		{"行の削除", "fo", "foobar,fooqux", "<Tab>", buffer.Edit{Range: buffer.Range{Start: at(1, 0), End: at(2, 0)}}, "<CR>", aborted, "top\nend", "fo"},
		{"選んでいない", "fo", "foobar,fooqux", "", inside, "<CR>", "", "top\nfQQo\n\nend", "fo\r"},
		{"別のキーの後", "fo", "foobar,fooqux", "<Tab>", inside, "z<CR>", "", "top\nfQQoz\n\nend", "foz\r"},
		{"自分のキーで変えるキーマップ", "fo", "foobar,fooqux", "<Tab>", buffer.Edit{}, "<C-g>", "", "top\nfoz\n\nend", "foz\r"},
		{"ほかの編集の後のキーマップ", "fo", "foobar,fooqux", "<Tab>", inside, "<C-g>", "", "top\nfQQoz\n\nend", "foz\r"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			h := startInsertComplete(t, "top\n\nend\n", Config{Keymap: map[string]map[string]string{"insert": {"<C-g>": "z<CR>"}}})
			h.keys("jqai" + tt.typed)
			h.waitIMenu(tt.menu)
			h.keys(tt.sel)
			h.settleInsert()
			h.e.do(func() {
				if tt.edit == (buffer.Edit{}) {
					return
				}
				bs := h.cur()
				if _, err := h.e.applyExternal(bs.bufferState, buffer.Transaction{BaseVersion: bs.buf.Version(), Edits: []buffer.Edit{tt.edit}}); err != nil {
					t.Error(err)
				}
			})
			h.keys(tt.keys)
			h.settleInsert()
			if got := h.message(); got != tt.message {
				t.Errorf("知らせ = %q, want %q", got, tt.message)
			}
			if got := h.text(); got != tt.text {
				t.Errorf("本文 = %q, want %q", got, tt.text)
			}
			if mi := h.imenu(); mi.mode != command.ModeInsert {
				t.Errorf("モード = %v", mi.mode)
			}
			h.keys("<Esc>q")
			h.settle()
			if got, want := h.regOf('a').Text, "i"+tt.record+"\x1b"; got != want {
				t.Errorf("記録 = %q, want %q", got, want)
			}
		})
	}
}

// 解決を待つ間にほかの編集がファイルの先頭に 1 行足しても、候補と追加の編集は、ずらした位置に入る（FR-424、FR-425）。
// 追加の編集が画面の外（表示領域より上）に当たったら、メッセージの行に 1 行で知らせる（FR-436）。
//
// req: FR-424, FR-425, FR-436
func TestInsertCompleteShiftAndOffscreen(t *testing.T) {
	h := startInsertComplete(t, "one\n\n", Config{})
	h.keys("jimy_add")
	h.waitIMenu("my_addline")
	h.keys("<Tab><CR>")
	h.settleInsert()
	if got := h.text(); got != "# added\nfrom m import my_addline\none\nmy_addline" {
		t.Fatalf("確定の後 = %q", got)
	}
	if c := h.cursor(); c.Line != 3 || c.Byte != len("my_addline") {
		t.Errorf("カーソル = %+v", c)
	}
	if strings.Contains(h.message(), "候補の追加の編集:") {
		t.Errorf("表示領域の中なのに知らせた: %q", h.message())
	}

	text := strings.Repeat("line\n", 60)
	h = startInsertComplete(t, text, Config{})
	h.keys("50GA zzi")
	h.waitIMenu("zzimport")
	h.keys("<Tab><CR>")
	h.settleInsert()
	if got := h.message(); got != "候補の追加の編集: 1 行目に 1 行足した" {
		t.Errorf("画面の外の知らせ = %q", got)
	}
	if lines := strings.Split(h.text(), "\n"); lines[0] != "import zz" || lines[50] != "line zzimport" {
		t.Errorf("確定の後 = %q, %q", lines[0], lines[50])
	}
}

// 拡張機能が追加の編集を捨てた候補（editsDropped）と、解決の答えが検査を通らない候補を確定したら、追加の編集を当てられなかったことを、
// 解決の期限を過ぎたら、待たずに入れたことを知らせる。期限の後に届いた解決の答えは捨てる（FR-424、FR-425）。
//
// req: FR-424, FR-425
func TestInsertCompleteNotices(t *testing.T) {
	h := startInsertComplete(t, "\n", Config{})
	h.keys("idropm")
	h.waitIMenu("dropme")
	h.keys("<Tab><CR>")
	h.settleInsert()
	if got := h.message(); got != "候補の追加の編集（import など）を当てられなかった" {
		t.Errorf("editsDropped の知らせ = %q", got)
	}
	h.keys(" my_bad")
	h.waitIMenu("my_badresolve")
	h.keys("<Tab><CR>")
	h.settleInsert()
	if got := h.message(); got != "候補の追加の編集（import など）を当てられなかった" {
		t.Errorf("検査を通らない解決の知らせ = %q", got)
	}
	h.keys(" my_slo")
	h.waitIMenu("my_slow")
	h.keys("<Tab><CR>")
	h.settleInsert()
	if got := h.message(); got != "候補の追加の編集を待たずに入れた（import などが足りないことがある）" {
		t.Errorf("期限の知らせ = %q", got)
	}
	time.Sleep(500 * time.Millisecond)
	h.settle()
	if got := h.text(); got != "dropme my_badresolve my_slow" {
		t.Errorf("期限の後に届いた答えを当てた: %q", got)
	}
}

// x é（é は e と結合文字 U+0301）の é を éclair に置き換えた記録は <BS><BS>éclair で、再生しても前の空白は消えない（FR-426）。
//
// req: FR-426
func TestInsertCompleteCombiningRecord(t *testing.T) {
	h := startInsertComplete(t, "x \nx \n", Config{})
	h.keys("qaA" + testEAcute)
	h.waitIMenu(testEAcute + "clair")
	h.keys("<Tab><CR><Esc>q")
	h.settleInsert()
	if got, want := h.regOf('a').Text, "A"+testEAcute+"\b\b"+testEAcute+"clair\x1b"; got != want {
		t.Errorf("記録 = %q, want %q", got, want)
	}
	h.keys("j@a")
	h.settleInsert()
	if got, want := h.text(), "x "+testEAcute+"clair\nx "+testEAcute+"clair"; got != want {
		t.Errorf("@a の後 = %q, want %q", got, want)
	}
}

// 補完で入れた候補（解決を待つもの）を記録した、自分を呼ぶマクロ（qqA my_fun<Tab><CR><Esc>@qq の後の @q）は、再生で問い合わせず、
// 待ちもせず、入れ子の上限で止まる。大きな回数の再生は <C-c> で止まり、その後の打鍵では今までどおり問い合わせて一覧を出す。
//
// req: FR-421, FR-426
func TestInsertCompleteMacroLimitAndInterrupt(t *testing.T) {
	h := startInsertComplete(t, "\n", Config{})
	h.keys("qqA my_fun")
	h.waitIMenu("my_function")
	h.keys("<Tab><CR><Esc>@qq")
	h.settleInsert()
	before := h.completeSentCount()
	h.keys("@q")
	h.settleInsert()
	// 記録した 1 回と、@q から入れ子の上限（internal/command の maxPlayDepth の 100）までの再生の 100 回である。
	lines := strings.Split(h.text(), "\n")
	if got := strings.Count(lines[1], "my_function"); got != 101 {
		t.Fatalf("再帰の再生の後: %d 回", got)
	}
	if n := h.completeSentCount(); n != before {
		t.Errorf("再生で問い合わせた: %d → %d", before, n)
	}

	h.keys("qwA fo")
	h.waitIMenu("foobar,fooqux")
	h.keys("<Tab><CR><Esc>q")
	h.settleInsert()
	h.keys("999999999@w")
	deadline := time.Now().Add(10 * time.Second)
	for h.e.forwarded.Load() != h.sent || !h.e.keys.empty() {
		if time.Now().After(deadline) {
			t.Fatal("再生が始まらない")
		}
		time.Sleep(time.Millisecond)
	}
	h.keys("<C-c>")
	h.settleInsert()
	if mi := h.imenu(); mi.mode != command.ModeNormal || mi.items != "" {
		t.Fatalf("中断の後: %+v", mi)
	}
	h.keys("A fo")
	h.waitIMenu("foobar,fooqux")
}

// 出さない場面（FR-421）と設定（FR-429）。行ごとの同時の入力の間、completion.enabled が偽のバッファでは問い合わせず、
// <C-@> も元のキーとして働く。completion.auto が偽なら、打つたびには問い合わせず、<C-@> で始めた後は絞り込みと問い直しを続ける。
// 語の文字でも空白でもない文字の後は、その文字を添えて問い合わせる。
//
// req: FR-420, FR-421, FR-429
func TestInsertCompleteWhenAndSettings(t *testing.T) {
	h := startInsertComplete(t, "ab\ncd\n", Config{})
	h.keys("VjIfo")
	h.settleInsert()
	if n := h.completeSentCount(); n != 0 {
		t.Errorf("同時の入力の間に問い合わせた: %d", n)
	}
	h.keys("<Esc>ox.")
	h.waitIMenu("member")
	// completion.enabled は :set の Vim の名前の表に無いので、:option.set で切る（#683 のレビューの必須 1）。
	h.keys("<Esc>:option.set completion.enabled false<CR>")
	h.settleInsert()
	var enabled bool
	h.e.do(func() { enabled = h.cur().option(option.CompletionEnabled).Bool() })
	if enabled {
		t.Fatalf(":option.set の後も completion.enabled が真（%q）", h.message())
	}
	before := h.completeSentCount()
	h.keys("ofo")
	h.settleInsert()
	h.keys("<C-@>")
	h.settleInsert()
	if n := h.completeSentCount(); n != before {
		t.Errorf("completion.enabled が偽で問い合わせた: %d → %d", before, n)
	}
	if mi := h.imenu(); mi.items != "" {
		t.Errorf("completion.enabled が偽で一覧を出した: %+v", mi)
	}

	h = startInsertComplete(t, "\n", Config{Options: map[string]option.Value{option.CompletionAuto: option.BoolValue(false)}})
	h.keys("ifo")
	h.settleInsert()
	if n := h.completeSentCount(); n != 0 {
		t.Fatalf("completion.auto が偽で打つたびに問い合わせた: %d", n)
	}
	h.keys("<C-@>")
	h.waitIMenu("foobar,fooqux")
	h.keys("q")
	h.waitIMenu("fooqux")

	// :option.set で completion.auto を切っても同じく、打つたびには問い合わせない。
	h = startInsertComplete(t, "\n", Config{})
	h.keys(":option.set completion.auto false<CR>")
	h.settleInsert()
	h.keys("ifo")
	h.settleInsert()
	if n := h.completeSentCount(); n != 0 {
		t.Fatalf(":option.set の completion.auto が偽で打つたびに問い合わせた: %d", n)
	}
}

// 候補 1000 個の答えも一覧に出し、打ち足した文字で絞り込む（FR-422。答えの JSON は応答を受けた goroutine で読む）。
//
// req: FR-422
func TestInsertCompleteManyCandidates(t *testing.T) {
	h := startInsertComplete(t, "\n", Config{})
	h.keys("ibig")
	h.eventually("1000 個", func() bool { return strings.Count(imenuOf(h.e).items, ",") == 999 })
	h.keys("0999")
	h.waitIMenu("big0999")
}

// 実物の言語サーバーの形（PR #684 のレビューの申し送り）。vtsls の "." の直後の候補は範囲が "." を含み、入れる文字列が "." で始まる。
// gopls の語の途中の候補は、範囲の終わりがカーソルより後ろにあり、<Del> で消してから入れる（記録にも <Del> が入る）。
// 空の 1 行目で <C-@> で出した候補の解決の追加の編集は、置き換える範囲と同じ位置への挿入で重なるので当てず、知らせる。
// 解決が OK を偽で答えた候補も、解決の答えにだけある import が入らないので知らせる。
//
// req: FR-423, FR-424, FR-426
func TestInsertCompleteRealServerShapes(t *testing.T) {
	h := startInsertComplete(t, "x\nbar\n\n", Config{})
	h.keys("A.")
	h.waitIMenu("member")
	h.keys("me")
	h.waitIMenu("member")
	h.keys("<Tab><CR><Esc>")
	h.settleInsert()
	if got := strings.Split(h.text(), "\n")[0]; got != "x.member" {
		t.Errorf(". の後の候補 = %q", got)
	}

	h.keys("jqa0ifo")
	h.waitIMenu("foobar,fooqux")
	h.keys("<Tab><CR><Esc>q")
	h.settleInsert()
	if got := strings.Split(h.text(), "\n")[1]; got != "foobar" {
		t.Errorf("語の途中の候補 = %q", got)
	}
	if got, want := h.regOf('a').Text, "0ifo\b\b\x80kD\x80kD\x80kDfoobar\x1b"; got != want {
		t.Errorf("記録 = %q, want %q（<Del> はレジスターの中で \\x80kD）", got, want)
	}

	h = startInsertComplete(t, "\n", Config{})
	h.keys("i<C-@>")
	// 一覧の候補の追加の編集が空の範囲の位置への挿入（rand と zzimport）は、本体の検査（ext.CompletionItem.Validate）が捨てる。
	h.waitIMenu("foobar,fooqux,my_function,my_slow,my_addline,my_inside,my_badresolve,my_okfalse," + testEAcute + "clair,dropme,multi")
	h.keys("<Tab><Tab><Tab><CR>")
	h.settleInsert()
	if got := h.message(); got != "候補の追加の編集（import など）を当てられなかった" {
		t.Errorf("範囲と重なる追加の編集の知らせ = %q", got)
	}
	if got := h.text(); got != "my_function" {
		t.Errorf("重なった後の候補 = %q（%q）", got, h.text())
	}
	if strings.Contains(h.text(), "import") {
		t.Errorf("重なる追加の編集を当てた: %q", h.text())
	}

	h.keys(" my_okf")
	h.waitIMenu("my_okfalse")
	h.keys("<Tab><CR>")
	h.settleInsert()
	if got := h.message(); got != "候補の追加の編集（import など）を当てられなかった" {
		t.Errorf("解決が OK を偽で答えたときの知らせ = %q", got)
	}
}

// 一覧の候補が追加の編集を持ち、解決が OK を偽で答えたら、一覧の候補の追加の編集を当てたうえで、当てられなかったと知らせる。
// LSP の拡張機能は、解決の答えにだけある import が足りないかもしれない候補（rust-analyzer の & を持つ候補）に、この形で答える（#913）。
//
// req: FR-424
func TestInsertCompleteResolveFailedKeepsListEdits(t *testing.T) {
	h := startInsertComplete(t, "package p\n\n", Config{})
	h.keys("jiref")
	h.waitIMenu("ref_okfalse")
	h.keys("<Tab><CR>")
	h.settleInsert()
	if got := h.text(); got != "import ref\npackage p\nref_okfalse" {
		t.Errorf("確定の後 = %q", got)
	}
	if got := h.message(); got != "候補の追加の編集（import など）を当てられなかった" {
		t.Errorf("知らせ = %q", got)
	}
}

// 範囲がカーソルの後ろの閉じの引用符まである候補（pyright の辞書のキー）は、x = d["ke|"] で "keyname" を確定すると
// x = d["keyname"] になり、引用符は二重にならない。マクロとドットリピートの記録は、カーソルの前の "ke を消す <BS> 3 つと、
// 後ろの " を消す <Del> 1 つと、入れた文字列で、@a と . も同じ結果になる（#683 の再レビューの必須）。
//
// req: FR-424, FR-426
func TestInsertCompleteRangeAfterCursorRecord(t *testing.T) {
	h := startInsertComplete(t, "x = d[\"k\"]\nx = d[\"k\"]\nx = d[\"k\"]\n", Config{})
	h.keys("qa0fkae")
	h.waitIMenu(`"keyname"`)
	h.keys("<Tab><CR><Esc>q")
	h.settleInsert()
	if got := strings.Split(h.text(), "\n")[0]; got != `x = d["keyname"]` {
		t.Fatalf("確定の後 = %q", got)
	}
	if got, want := h.regOf('a').Text, "0fkae\b\b\b\x80kD\"keyname\"\x1b"; got != want {
		t.Errorf("記録 = %q, want %q", got, want)
	}
	h.keys("j@a")
	h.settleInsert()
	h.keys("j0fk.")
	h.settleInsert()
	for i, got := range strings.Split(h.text(), "\n") {
		if got != `x = d["keyname"]` {
			t.Errorf("%d 行目 = %q（@a と . の後）", i+1, got)
		}
	}
}

// 改行を含む候補は、改行をそのまま入れ、字下げを足さない（基本設計 6.3 の 2/2 の「確定と追加の編集」）。
//
// req: FR-424
func TestInsertCompleteNewline(t *testing.T) {
	h := startInsertComplete(t, "\n", Config{Options: map[string]option.Value{option.IndentAuto: option.BoolValue(true)}})
	h.keys("i\tmul")
	h.waitIMenu("multi")
	h.keys("<Tab><CR>")
	h.settleInsert()
	if got := h.text(); got != "\tmulti\nline" {
		t.Errorf("改行を含む候補の後 = %q", got)
	}
}
