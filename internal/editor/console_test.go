package editor

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/internal/buffer"
	"github.com/piplupflipper/vi-imitation/internal/command"
	"github.com/piplupflipper/vi-imitation/internal/editcmd"
	"github.com/piplupflipper/vi-imitation/internal/exthost"
	"github.com/piplupflipper/vi-imitation/internal/ui"
)

// consoleInfo は、書き足すテキストと入力の行の組の状態をテストで比べる形にしたものである。
type consoleInfo struct {
	input, output string
	cursor        int // 入力の行のカーソルのバイトの位置
	mode          command.Mode
	outLine       int // 出力のカーソルの行
	outFocus      bool
	history       []string
}

// consoleOf は、組 f の状態を返す。イベントループの goroutine で呼ぶ。
func consoleOf(f *floatState) consoleInfo {
	return consoleInfo{
		input: f.bs.buf.Text(), output: f.con.out.buf.Text(), cursor: f.bs.state.Cursor().Byte, mode: f.bs.state.Mode(),
		outLine: f.con.out.state.Cursor().Line, outFocus: f.con.outFocus, history: f.con.history,
	}
}

// console は、読み込んでいる client の中央のポップアップの組の状態を返す。組を出していなければ ok が false である。
func (h *harness) console() (ci consoleInfo, ok bool) {
	h.e.do(func() {
		if f := h.floatInLoop(); f != nil && f.kind == floatConsole {
			ci, ok = consoleOf(f), true
		}
	})
	return ci, ok
}

// consoleOutput は、読み込んでいる client の中央のポップアップの組の出力の中身を返す。イベントループの goroutine で呼ぶ
// （eventually の中で使う）。
func consoleOutput(e *Editor) string {
	if f := e.float; f != nil && f.kind == floatConsole {
		return f.con.out.buf.Text()
	}
	return ""
}

// waitSeen は、substr を含むメッセージがメッセージの履歴に入るまで待つ。組の送信の後は、入力の行を空にした input/change の知らせが
// view/select の知らせを上書きするので、いまのメッセージだけを見る waitMessage では待てない。
func (h *harness) waitSeen(substr string) {
	h.t.Helper()
	h.eventually(substr, func() bool {
		return slices.ContainsFunc(h.e.msgHistory, func(m ui.Message) bool { return strings.Contains(m.Text, substr) })
	})
}

// openConsole は、:fake.popup console で中央のポップアップに組を開き、開いたことの知らせが届くまで待つ。
func openConsole(t *testing.T, h *harness) {
	t.Helper()
	h.keys(":fake.popup console<CR>")
	h.eventually("組", func() bool { return h.floatInLoop() != nil && h.floatInLoop().kind == floatConsole })
	var view uint64
	h.e.do(func() { view = h.floatInLoop().id })
	h.waitPopupOpened(view)
}

// 書き足すテキストと入力の行の組は、開いたら入力の行のインサートモードで始める。<CR> で中身を view/select で知らせ、
// 空でない中身を履歴に積んで入力の行を空にし、モードを変えない。空の中身の <CR> も知らせる（履歴には積まない）。
// インサートモードの <Up> と <Down> で、送った中身と開くときに渡された履歴をたどる。
// インサートモードの <Esc> はノーマルモードへ戻るだけで閉じない。ノーマルモードの <CR> も送り、中央のポップアップはノーマルモードの <Esc> で閉じる。
//
// req: FR-274, FR-471
func TestConsoleSubmitAndHistory(t *testing.T) {
	h := start(t, Config{Extensions: fakeSpecs(t)})
	openConsole(t, h)
	first, _ := h.console()
	if first.mode != command.ModeInsert || first.input != "" || first.output != "welcome" || first.outFocus {
		t.Fatalf("開いたとき: %+v", first)
	}
	if fi, _ := h.float(); !fi.focused || !fi.center {
		t.Errorf("組のフォーカス: %+v", fi)
	}
	if scr := h.term.screen(); !strings.Contains(scr, "welcome") || !strings.Contains(scr, "> ") {
		t.Errorf("組の画面:\n%s", scr)
	}

	// 送った中身は拡張機能へ知らせ、拡張機能が出力へ書き足す。入力の行は空になり、インサートモードのまま続けて打てる。
	h.keys("say hi<CR>")
	h.waitSeen("kind=1 item=say hi key=")
	h.eventually("書き足した出力", func() bool { return consoleOutput(h.e) == "welcome\nhi" })
	if ci, _ := h.console(); ci.input != "" || ci.mode != command.ModeInsert || strings.Join(ci.history, ",") != "h1,say hi" {
		t.Errorf("送った後: %+v", ci)
	}

	// 空の中身も知らせるが、履歴には積まない。
	h.keys("<CR>")
	h.waitSeen("kind=1 item= key=")
	if ci, _ := h.console(); strings.Join(ci.history, ",") != "h1,say hi" {
		t.Errorf("空の送信の後の履歴: %q", ci.history)
	}

	// 送った中身と、開くときに渡された履歴（h1）をたどり、打った行へ戻る。
	h.keys("<Up>")
	h.settle()
	if ci, _ := h.console(); ci.input != "say hi" || ci.cursor != len("say hi") {
		t.Errorf("<Up>: %+v", ci)
	}
	h.keys("<Up>")
	h.settle()
	if ci, _ := h.console(); ci.input != "h1" {
		t.Errorf("<Up><Up>: %+v", ci)
	}
	h.keys("<Down><Down>ab")
	h.settle()
	if ci, _ := h.console(); ci.input != "ab" {
		t.Errorf("<Down> で打った行へ戻って打つ: %+v", ci)
	}

	// インサートモードの <Esc> は閉じない。ノーマルモードの <CR> も送る。
	h.keys("<Esc>")
	h.settle()
	if ci, ok := h.console(); !ok || ci.mode != command.ModeNormal {
		t.Fatalf("インサートモードの <Esc> の後: %+v %v", ci, ok)
	}
	h.keys("<CR>")
	h.waitSeen("kind=1 item=ab key=")
	if ci, _ := h.console(); ci.input != "" || ci.mode != command.ModeNormal {
		t.Errorf("ノーマルモードの <CR> の後: %+v", ci)
	}
	// 中央のポップアップは、ノーマルモードの <Esc> で閉じる。
	h.keys("<Esc>")
	h.waitSeen("kind=0 item= key=")
	if _, ok := h.console(); ok {
		t.Errorf("ノーマルモードの <Esc> で閉じない")
	}
}

// 出力に書き足している間も、入力の行の中身、カーソル、モードを変えない。出力のカーソルは最後の行にあれば末尾に追従する。
// 書き足しはアンドゥの履歴に積まない。
//
// req: FR-274, FR-272
func TestConsoleAppendWhileTyping(t *testing.T) {
	h := start(t, Config{Extensions: fakeSpecs(t)})
	openConsole(t, h)
	h.keys("abcd<Left><Left>")
	h.settle()
	h.e.do(func() {
		e := h.e
		f := e.float
		for i := range 50 {
			appendTo(e, f, fmt.Sprintf("out %d\n", i))
		}
		ci := consoleOf(f)
		if ci.input != "abcd" || ci.cursor != 2 || ci.mode != command.ModeInsert {
			t.Errorf("書き足しの後の入力の行: %+v", ci)
		}
		if n := f.con.out.buf.LineCount(); ci.outLine != n-1 || f.con.out.buf.Line(n-1) != "out 49" {
			t.Errorf("出力の末尾の追従: line %d of %d (%q)", ci.outLine, n, f.con.out.buf.Line(n-1))
		}
		if f.con.out.buf.CanUndo() {
			t.Errorf("書き足しがアンドゥの履歴に入った")
		}
		if e.cur != f.bs {
			t.Errorf("キーを受けるバッファが入力の行でない")
		}
	})
	// 書き足した後も、打った文字は入力の行のカーソルの位置に入る。
	h.keys("X")
	h.settle()
	if ci, _ := h.console(); ci.input != "abXcd" {
		t.Errorf("書き足しの後に打った: %+v", ci)
	}
}

// <C-w>w で出力へフォーカスを移すと、ノーマルモードの移動、検索、ヤンクで読み返せる。出力を最後の行より上へ動かしている間は
// 書き足しで追従せず、最後の行へ戻すとまた追従する。もう一度 <C-w>w で入力の行へ戻り、モードは離れたときのままである。
// 出力は編集を禁止している。
//
// req: FR-274
func TestConsoleOutputFocus(t *testing.T) {
	h := start(t, Config{Extensions: fakeSpecs(t)})
	openConsole(t, h)
	h.keys("say alpha<CR>say beta<CR>")
	h.eventually("書き足した出力", func() bool { return consoleOutput(h.e) == "welcome\nalpha\nbeta" })
	h.keys("<Esc><C-w>w")
	h.settle()
	var onOut bool
	h.e.do(func() { onOut = h.cur() == h.floatInLoop().con.out })
	if ci, _ := h.console(); !ci.outFocus || !onOut {
		t.Fatalf("<C-w>w で出力へ移らない: %+v %v", ci, onOut)
	}
	h.keys(`/alp<CR>"ayy`)
	h.settle()
	var yank string
	h.e.do(func() {
		r, _ := h.cur().state.Registers().Get('a')
		yank = r.Text
	})
	if yank != "alpha" {
		t.Errorf("出力の検索とヤンク: %q", yank)
	}
	h.keys("dd")
	h.settle()
	if msg := h.message(); !strings.Contains(msg, "E21") {
		t.Errorf("出力の編集: message %q", msg)
	}
	// 上の行を見ている間は追従しない。
	h.e.do(func() {
		f := h.floatInLoop()
		appendTo(h.e, f, "gamma\n")
		if c := f.con.out.state.Cursor(); c.Line != 1 {
			t.Errorf("上の行を見ている間に追従した: %v", c)
		}
	})
	h.keys("G")
	h.settle()
	h.e.do(func() {
		f := h.floatInLoop()
		appendTo(h.e, f, "delta\n")
		if c, n := f.con.out.state.Cursor(), f.con.out.buf.LineCount(); c.Line != n-1 {
			t.Errorf("最後の行へ戻した後に追従しない: %v of %d", c, n)
		}
	})
	if scr := h.term.screen(); !strings.Contains(scr, "[出力]") {
		t.Errorf("出力のステータス行:\n%s", scr)
	}
	h.keys("<C-w>w")
	h.settle()
	h.e.do(func() { onOut = h.cur() == h.floatInLoop().con.out })
	if ci, _ := h.console(); ci.outFocus || onOut || ci.mode != command.ModeNormal {
		t.Errorf("入力の行へ戻らない: %+v %v", ci, onOut)
	}
	// 出力のノーマルモードの <Esc> でも、中央のポップアップを閉じる。
	h.keys("<C-w>w<Esc>")
	h.waitSeen("kind=0 item= key=")
	var cur string
	h.e.do(func() { cur = h.e.bufferName(h.cur().bufferState) })
	if _, ok := h.console(); ok || cur == consoleOutputName {
		t.Errorf("出力の <Esc> の後: open=%v cur=%q", ok, cur)
	}
}

// 入力の行のインサートモードの <BS>、<Del>、<Left>、<Right> は、結合文字を前の文字と一緒に 1 文字として扱う（input/ask と同じ）。
// 全角文字も 1 文字として消す。<C-w> と <C-u> はインサートモードのものである。
//
// req: FR-274
func TestConsoleMultibyte(t *testing.T) {
	h := start(t, Config{Extensions: fakeSpecs(t)})
	openConsole(t, h)
	ga := "が" // 「か」と結合文字の濁点
	h.keys("あ" + ga + "い")
	h.settle()
	h.keys("<Left><Left>")
	h.settle()
	if ci, _ := h.console(); ci.cursor != len("あ") {
		t.Errorf("<Left> が結合文字の間で止まった: %+v", ci)
	}
	h.keys("<Right>")
	h.settle()
	if ci, _ := h.console(); ci.cursor != len("あ"+ga) {
		t.Errorf("<Right> が結合文字の間で止まった: %+v", ci)
	}
	h.keys("<BS>")
	h.settle()
	if ci, _ := h.console(); ci.input != "あい" || ci.cursor != len("あ") {
		t.Errorf("<BS> が結合文字だけを消した: %+v", ci)
	}
	h.keys(ga + "<Left><Del>")
	h.settle()
	if ci, _ := h.console(); ci.input != "あい" {
		t.Errorf("<Del> が結合文字だけを消した: %+v", ci)
	}
	h.keys("<End> foo bar<C-w>")
	h.settle()
	if ci, _ := h.console(); ci.input != "あい foo " {
		t.Errorf("<C-w>: %q", ci.input)
	}
	h.keys("<C-u>")
	h.settle()
	if ci, _ := h.console(); ci.input != "" {
		t.Errorf("<C-u>: %q", ci.input)
	}
	// 送った全角文字の中身は、そのまま知らせる。
	h.keys("say 全角" + ga + "<CR>")
	h.waitSeen("kind=1 item=say 全角" + ga)
	h.eventually("書き足した全角文字", func() bool { return strings.HasSuffix(consoleOutput(h.e), "全角"+ga) })
}

// 入力の行へ貼った改行と、行を増やす編集（行単位の p）で入った改行は空白にし、2 行目から後ろを捨てない（PR #415 のレビューの必須 1）。
//
// req: FR-274
func TestConsoleNewlines(t *testing.T) {
	h := start(t, Config{Extensions: fakeSpecs(t)})
	openConsole(t, h)
	h.keys("say ")
	h.paste("first line\nsecond\r\nthird\x01")
	h.settle()
	if ci, _ := h.console(); ci.input != "say first line second third" || ci.cursor != len(ci.input) || ci.mode != command.ModeInsert {
		t.Errorf("貼り付けの後: %+v", ci)
	}
	h.keys("<CR>")
	h.waitSeen("kind=1 item=say first line second third key=")
	// 行単位のヤンクを入力の行の行頭へ貼る（P）と、元の中身の前に空白でつなぐ。
	h.e.do(func() {
		_ = h.cur().state.Registers().Set('a', command.Register{Text: "x\ny", Linewise: true})
	})
	h.keys("abc<Esc>\"aP")
	h.settle()
	if ci, _ := h.console(); ci.input != "x y abc" {
		t.Errorf("行単位の P の後: %+v", ci)
	}
}

// openHistoryConsole は、履歴 hist を持つ組を、拡張機能を使わずに中央のポップアップに開き直す。入力の行のインサートモードで始まる。
func (h *harness) openHistoryConsole(hist ...string) {
	h.t.Helper()
	h.e.do(func() {
		if h.floatInLoop() != nil {
			h.e.closeFloat(false)
		}
		f := h.e.newComponentFloat(ext.ViewComponent{Kind: ext.ViewConsole, Text: "1\n2\n3", History: hist}, "")
		f.center, f.focused = true, true
		h.e.openFloat(f)
		h.e.startConsoleInsert(f)
	})
}

// 入力の行の履歴は、コマンドラインの履歴（internal/command の TestHistoryWalk）と同じ規則で、打った行で始まるものだけをたどる。
// インサートモードの <Up> と <Down>、ノーマルモードの <Up>、<Down>、k、j のどれでも同じで、たどってもモードを変えない。
// カーソルの位置では絞り込みを変えない。
//
// req: FR-471
func TestConsoleHistoryWalk(t *testing.T) {
	h := start(t, Config{})
	tests := []struct {
		keys string
		want string
		mode command.Mode
	}{
		{"ec<Up>", "echo 3", command.ModeInsert},
		{"ec<Up><Up>", "echo 1", command.ModeInsert},
		{"ec<Up><Up><Up>", "echo 1", command.ModeInsert}, // 最古で留まる
		{"ec<Up><Down>", "ec", command.ModeInsert},       // 最新の次は打った行
		{"ec<Down>", "ec", command.ModeInsert},           // 打った行では何もしない
		{"<Up><Up>", "eval 2", command.ModeInsert},
		{"zz<Up>", "zz", command.ModeInsert},
		{"echo<Left><Left><Up>", "echo 3", command.ModeInsert},
		// eval 2 を出してから ec に直し、<Up> は eval 2 より古いほうから ec で探す。<Down> は echo 3。
		{"ev<Up><C-u>ec<Up>", "echo 1", command.ModeInsert},
		{"ev<Up><C-u>ec<Up><Down>", "echo 3", command.ModeInsert},
		{"ev<Up><C-u>ec<Up><Down><Down>", "ec", command.ModeInsert},
		// 直した中身は、離れたら残さない。
		{"<Up>X<C-u><Up><Down>", "echo 3", command.ModeInsert},

		{"<Esc>k", "echo 3", command.ModeNormal},
		{"<Esc><Up><Up>", "eval 2", command.ModeNormal},
		{"ec<Esc>k", "echo 3", command.ModeNormal},
		{"ec<Esc>kk", "echo 1", command.ModeNormal},
		{"ec<Esc>kkk", "echo 1", command.ModeNormal},
		{"ec<Esc>kj", "ec", command.ModeNormal},
		{"ec<Esc>j", "ec", command.ModeNormal},
		{"ec<Esc><Up><Up><Down>", "echo 3", command.ModeNormal},
		{"ec<Esc>0k", "echo 3", command.ModeNormal},
		// たどる間にカーソルとモードだけを変えても、絞り込みを決め直さない。
		{"ec<Esc>k0k", "echo 1", command.ModeNormal},
		{"ec<Up><Esc>k", "echo 1", command.ModeNormal},
		{"ec<Esc>kA<Up>", "echo 1", command.ModeInsert},
		{"ev<Esc>kccec<Esc>k", "echo 1", command.ModeNormal},
		{"ec<Esc>ku", "ec", command.ModeNormal},
	}
	for _, tt := range tests {
		h.openHistoryConsole("echo 1", "eval 2", "echo 3")
		h.keys(tt.keys)
		h.settle()
		ci, _ := h.console()
		if ci.input != tt.want || ci.mode != tt.mode {
			t.Errorf("%s = %q（%v）, want %q（%v）", tt.keys, ci.input, ci.mode, tt.want, tt.mode)
		}
	}
	// カーソルは中身の末尾（ノーマルモードなら最後の文字の上）に置く。
	h.openHistoryConsole("xあ")
	h.keys("<Up>")
	h.settle()
	if ci, _ := h.console(); ci.cursor != len("xあ") {
		t.Errorf("インサートモードのカーソル = %d", ci.cursor)
	}
	h.openHistoryConsole("xあ")
	h.keys("<Esc>k")
	h.settle()
	if ci, _ := h.console(); ci.cursor != len("x") {
		t.Errorf("ノーマルモードのカーソル = %d", ci.cursor)
	}
}

// オペレーター、回数、レジスターの名前の後と、ビジュアルモードと、出力にフォーカスがあるときの k、j、<Up>、<Down> は、履歴をたどらない。
// 絞り込みに当たる履歴が前にも後にもある位置（ab 2）で打つので、どちらの向きにたどっても入力の行が変わる。
//
// req: FR-471
func TestConsoleHistoryOtherKeys(t *testing.T) {
	h := start(t, Config{})
	for _, keys := range []string{
		"dk", "dj", "d<Up>", "d<Down>", "3k", "3j", "2<Up>", "2<Down>", `"ak`, `"aj`, `"a<Up>`, `"a<Down>`,
		"vk", "vj", "v<Up>", "v<Down>", "Vk", "Vj", "rk", "<C-w>wk", "<C-w>w<Up>",
	} {
		h.openHistoryConsole("ab 1", "ab 2", "ab 3")
		h.keys("ab<Esc>kk")
		h.settle()
		if ci, _ := h.console(); ci.input != "ab 2" {
			t.Fatalf("%s の前の入力の行 = %q, want %q", keys, ci.input, "ab 2")
		}
		h.keys(keys)
		h.settle()
		ci, _ := h.console()
		want := "ab 2"
		if keys == "rk" {
			want = "ab k"
		}
		if ci.input != want {
			t.Errorf("%s の後の入力の行 = %q, want %q", keys, ci.input, want)
		}
		if ci.outFocus && ci.outLine != 1 {
			t.Errorf("%s の後の出力のカーソルの行 = %d, want 1", keys, ci.outLine)
		}
	}
}

// 設定の keymap で j と k に別の操作を割り当てていても、入力の行では打ったキーのまま届いて履歴をたどる。出力では割り当てた操作が働く。
// 右辺をキーの列で書いた割り当て（"k": "gk"）は、展開した後の g と k が届くので、たどらない。
//
// req: FR-471
func TestConsoleHistoryKeymap(t *testing.T) {
	h := start(t, Config{KeymapActions: map[string]map[string]string{
		"normal": {"j": "display-down", "k": "display-up", "<Down>": "display-down", "<Up>": "display-up"},
	}})
	for _, tt := range []struct{ keys, want string }{
		{"<Esc>k", "two"},
		{"<Esc>kk", "one"},
		{"<Esc>kkj", "two"},
		{"<Esc><Up><Up><Down>", "two"},
		{"o<Esc>kj", "o"},
	} {
		h.openHistoryConsole("one", "two")
		h.keys(tt.keys)
		h.settle()
		if ci, _ := h.console(); ci.input != tt.want {
			t.Errorf("%s = %q, want %q", tt.keys, ci.input, tt.want)
		}
	}
	h.keys("<C-w>wkk")
	h.settle()
	if ci, _ := h.console(); !ci.outFocus || ci.outLine != 0 || ci.input != "o" {
		t.Errorf("出力の k: %+v", ci)
	}

	h = start(t, Config{Keymap: map[string]map[string]string{"normal": {"j": "gj", "k": "gk"}}})
	h.openHistoryConsole("ab one", "ab two")
	h.keys("ab<Esc>k")
	h.settle()
	if ci, _ := h.console(); ci.input != "ab" || ci.mode != command.ModeNormal {
		t.Errorf("展開した k: %+v", ci)
	}
	// <Up> は展開しないので、たどれる。
	h.keys("<Up><Up>")
	h.settle()
	if ci, _ := h.console(); ci.input != "ab one" {
		t.Errorf("k を展開する設定の <Up><Up>: %+v", ci)
	}
	h.keys("j")
	h.settle()
	if ci, _ := h.console(); ci.input != "ab one" || ci.mode != command.ModeNormal {
		t.Errorf("展開した j: %+v", ci)
	}
}

// 送った中身は、同じ中身があれば最も新しい位置へ移す。送ったら、次は最も新しい履歴からたどり直す。
// 開くときに渡された履歴にも同じ規則を当てる（1 件ずつ積んだのと同じ並びになる）。
//
// req: FR-471
func TestConsoleHistoryPush(t *testing.T) {
	h := start(t, Config{})
	h.openHistoryConsole("a", "", "b", "a", "c")
	history := func() string {
		ci, _ := h.console()
		return strings.Join(ci.history, ",")
	}
	if got := history(); got != "b,a,c" {
		t.Fatalf("開いたときの履歴 = %q", got)
	}
	h.keys("<Up><Up><Up><CR>")
	h.settle()
	if got := history(); got != "a,c,b" {
		t.Errorf("古い履歴を送った後 = %q", got)
	}
	h.keys("<Up><Up>")
	h.settle()
	if ci, _ := h.console(); ci.input != "c" {
		t.Errorf("送った後の <Up><Up> = %q", ci.input)
	}

	var many, want []string
	for i := range 3 * ext.ConsoleHistoryMax {
		s := fmt.Sprint(i * i % 2503)
		if i%10 == 0 {
			s = ""
		}
		many = append(many, s)
		want = ext.AppendConsoleHistory(want, s)
	}
	if got := initialConsoleHistory(many); len(got) != ext.ConsoleHistoryMax || !slices.Equal(got, want) {
		t.Errorf("開くときの規則が、1 件ずつ積んだときと違う: %d 件と %d 件", len(got), len(want))
	}
}

// マクロに記録した履歴のキーは、ノーマルモードでもインサートモードでも、再生した時点の履歴をたどる。
//
// req: FR-471
func TestConsoleHistoryMacro(t *testing.T) {
	for _, macro := range []string{"k<CR>", "<Up><CR>", "i<Up><CR><Esc>"} {
		h := start(t, Config{})
		h.openHistoryConsole("a", "b")
		h.keys("<Esc>qq" + macro + "q")
		h.keys("inew<CR>a<CR><Esc>")
		h.settle()
		if ci, _ := h.console(); strings.Join(ci.history, ",") != "b,new,a" {
			t.Fatalf("%s: 再生の前の履歴 = %q", macro, ci.history)
		}
		// 記録したときの b ではなく、今の最も新しい a を送る（並びは変わらない）。次に k で 1 つ前を呼び出す。
		h.keys("@qkk")
		h.settle()
		if ci, _ := h.console(); strings.Join(ci.history, ",") != "b,new,a" || ci.input != "new" {
			t.Errorf("%s: 再生の後 = %+v", macro, ci)
		}
	}
}

// 拡張機能が contributes.popupKeys で宣言したキーは、履歴をたどるキーより先に引く。
//
// req: FR-471
func TestConsoleHistoryPopupKeys(t *testing.T) {
	h := start(t, Config{Extensions: fakeSpecs(t)})
	openConsole(t, h)
	h.e.do(func() {
		h.e.popupKeys["fake"] = append(h.e.popupKeys["fake"], popupKeyBinding{keys: []editcmd.Key{editcmd.Rune('k')}, id: "fake.k"})
	})
	h.keys("<Esc>k")
	h.waitSeen("key=fake.k")
	if ci, _ := h.console(); ci.input != "" {
		t.Errorf("popupKeys の k の後の入力の行 = %q", ci.input)
	}
	h.keys("<Up>")
	h.settle()
	if ci, _ := h.console(); ci.input != "h1" {
		t.Errorf("<Up> の後の入力の行 = %q", ci.input)
	}
}

// 補完の一覧を出している間の <Up> と <Down> は候補を選び、一覧を閉じた後は履歴をたどる。
//
// req: FR-471, FR-297
func TestConsoleHistoryWithMenu(t *testing.T) {
	h := startComplete(t)
	h.keys("al old<CR>al")
	h.waitMenu("alpha,alps")
	h.keys("<Up>")
	if mi := h.cmenu(); mi.input != "al" || mi.items == "" || mi.selected < 0 {
		t.Fatalf("一覧を出している間の <Up>: %+v", mi)
	}
	h.keys("<C-e><Up>")
	if mi := h.cmenu(); mi.input != "al old" || mi.items != "" {
		t.Errorf("一覧を閉じた後の <Up>: %+v", mi)
	}
	h.keys("<Down>")
	if mi := h.cmenu(); mi.input != "al" || mi.items != "" {
		t.Errorf("続く <Down>: %+v", mi)
	}
}

// 出力を上へ動かして読み返した後でも、入力の行で送ると出力を末尾へ戻して追従を続ける（PR #415 のレビューの裁定要 2）。
// 組の中では、書き出し（:w）とファイルを開く :e {ファイル} を断る（PR #415 のレビューの推奨 2）。
//
// req: FR-274
func TestConsoleSubmitFollowsAndRefusesFiles(t *testing.T) {
	h := start(t, Config{Extensions: fakeSpecs(t)})
	openConsole(t, h)
	h.keys("say a<CR>say b<CR>")
	h.eventually("書き足した出力", func() bool { return consoleOutput(h.e) == "welcome\na\nb" })
	h.keys("<Esc><C-w>wgg<C-w>wA")
	h.settle()
	h.keys("say c<CR>")
	h.eventually("書き足した出力", func() bool { return consoleOutput(h.e) == "welcome\na\nb\nc" })
	if ci, _ := h.console(); ci.outLine != 3 {
		t.Errorf("送った後に出力が末尾へ追従しない: %+v", ci)
	}
	h.keys("<Esc>:w! x.txt<CR>")
	h.settle()
	if msg := h.message(); msg != errConsoleWrite.Error() {
		t.Errorf(":w {ファイル}: message %q", msg)
	}
	h.keys(":e x.txt<CR>")
	h.settle()
	var name string
	h.e.do(func() { name = h.e.bufferName(h.cur().bufferState) })
	if msg := h.message(); msg != errConsoleEdit.Error() || name != consoleInputName {
		t.Errorf(":e {ファイル}: message %q, buffer %q", msg, name)
	}
	if _, ok := h.console(); !ok {
		t.Errorf(":e で組を閉じた")
	}
}

// view/update は出力と前置きだけを置き換え、入力の行の中身と履歴は読まない。部品の種類の違う view/update は捨てる。
// 開くときの履歴は、新しい方から上限の件数だけを持つ。
//
// req: FR-274
func TestConsoleUpdate(t *testing.T) {
	h := start(t, Config{})
	h.e.do(func() {
		e := h.e
		hist := make([]string, ext.ConsoleHistoryMax+3)
		for i := range hist {
			hist[i] = fmt.Sprint(i)
		}
		f := e.newComponentFloat(ext.ViewComponent{Kind: ext.ViewConsole, Text: "a\nb\n", Input: "typed", Prompt: "> ", History: hist}, "fake")
		f.center, f.focused = true, true
		e.openFloat(f)
		e.startConsoleInsert(f)
		if len(f.con.history) != ext.ConsoleHistoryMax || f.con.history[0] != "3" {
			t.Errorf("開いたときの履歴: %d 件, 最初 %q", len(f.con.history), f.con.history[0])
		}
		if ci := consoleOf(f); ci.output != "a\nb" || ci.outLine != 1 || ci.input != "typed" || ci.cursor != 5 || ci.mode != command.ModeInsert {
			t.Errorf("開いたとき: %+v", ci)
		}
		e.setFloatContent(f, ext.ViewComponent{Kind: ext.ViewConsole, Text: "x\ny\nz", Input: "ignored", Prompt: "$ ", History: []string{"q"}})
		if ci := consoleOf(f); ci.output != "x\ny\nz" || ci.outLine != 2 || ci.input != "typed" || len(ci.history) != ext.ConsoleHistoryMax || f.con.prompt != "$ " {
			t.Errorf("view/update の後: %+v prompt %q", ci, f.con.prompt)
		}
		// 上の行を見ていれば、行の番号を保つ。
		f.con.out.state.SetCursor(buffer.Position{Line: 0})
		e.setFloatContent(f, ext.ViewComponent{Kind: ext.ViewConsole, Text: "1\n2\n3\n4"})
		if c := f.con.out.state.Cursor(); c.Line != 0 {
			t.Errorf("上の行を見ていたときの view/update: %v", c)
		}
		// 部品の種類の違う view/update は捨てる。
		e.viewUpdate(&exthost.ViewUpdate{Extension: "fake", Params: ext.ViewUpdateParams{View: ext.ViewID(f.id), Component: ext.ViewComponent{Kind: ext.ViewText, Text: "t"}}})
		if got := f.con.out.buf.Text(); got != "1\n2\n3\n4" {
			t.Errorf("種類の違う view/update を当てた: %q", got)
		}
		e.closeFloat(false)
		if e.float != nil || slices.Contains(e.bufs, f.con.out.bufferState) || slices.Contains(e.bufs, f.bs.bufferState) {
			t.Errorf("閉じた後にバッファが残った")
		}
	})
}

// 分割したペインに出した組も、開いたら入力の行のインサートモードで始め、ペインで打ったキーで送れる。
// ペインの <Esc> は閉じない。毎秒数百行の出力が届いている間も、ペインで打った文字は入力の行に入る。
//
// req: FR-274
func TestConsolePane(t *testing.T) {
	var calls muxCalls
	cfg := Config{Extensions: fakeSpecs(t)}
	calls.config(&cfg)
	h := start(t, cfg)
	peer := h.attach(ClientInfo{ID: 2, Pane: "%9"})
	peer.keys(":fake.pane console<CR>")
	h.eventually("OpenPane", func() bool { _, ok := calls.last(true); return ok })
	call, _ := calls.last(true)
	h.waitPaneOpened(call.view)
	comp := h.attachComponent(call.view, true)
	comp.waitScreen("welcome")
	var pane *floatState
	h.e.do(func() { pane = h.e.viewOf(h.clientOf(peer.term)).panes[0] })
	paneConsole := func() (ci consoleInfo) {
		h.e.do(func() { ci = consoleOf(pane) })
		return ci
	}
	if ci := paneConsole(); ci.mode != command.ModeInsert {
		t.Fatalf("ペインの組のモード: %+v", ci)
	}
	comp.keys("say from pane<CR>")
	h.waitSeen("kind=1 item=say from pane key=")
	comp.waitScreen("from pane")

	// 出力を流している間に打つ。
	comp.keys("flood 400<CR>")
	h.waitSeen("kind=1 item=flood 400")
	comp.keys("typing while flooding")
	h.waitShown("flooded")
	h.settle()
	h.eventually("流した出力", func() bool { return strings.HasSuffix(pane.con.out.buf.Text(), "line 399") })
	if ci := paneConsole(); ci.input != "typing while flooding" || ci.mode != command.ModeInsert {
		t.Errorf("流している間に打った入力の行: %+v", ci)
	}
	comp.waitScreen("line 399")
	comp.keys("<Esc><Esc>")
	h.settle()
	var panes int
	h.e.do(func() { panes = len(h.e.viewOf(h.clientOf(peer.term)).panes) })
	if panes != 1 {
		t.Errorf("ペインの <Esc> で閉じた")
	}
	// ペインでも <C-w>w で出力へ移れ、ステータス行は出力のバッファのものになる。
	comp.keys("<C-w>w")
	h.settle()
	if ci := paneConsole(); !ci.outFocus {
		t.Errorf("ペインの <C-w>w: %+v", ci)
	}
	comp.waitScreen("[出力]")
	comp.keys("k")
	h.settle()
	if ci := paneConsole(); ci.outLine >= pane.con.out.buf.LineCount()-1 {
		t.Errorf("ペインの出力で k が効かない: %+v", ci)
	}
	// 入力の行に打ちかけの中身があっても、:q でペインを閉じられる（入力の行は未保存の変更に数えない）。
	comp.keys("<C-w>w:q<CR>")
	h.waitSeen(fmt.Sprintf("view %d kind=0 item= key=", call.view))
	h.e.do(func() { panes = len(h.e.viewOf(h.clientOf(peer.term)).panes) })
	if panes != 0 {
		t.Errorf(":q でペインを閉じない（message %q）", h.message())
	}
}
