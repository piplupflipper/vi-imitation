package editor

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/ext/server"
	"github.com/piplupflipper/vi-imitation/internal/command"
	"github.com/piplupflipper/vi-imitation/internal/complete"
	"github.com/piplupflipper/vi-imitation/internal/editcmd"
)

// 結合文字と絵文字の試験の文字列。整形で見えない文字（U+0301、U+FE0F、U+200D）がそのまま書かれないよう、符号位置から作る。
var (
	// testEAcute は、e と U+0301（結合文字）の 2 符号位置の é である。
	testEAcute = "e" + string(rune(0x301))
	// testHeart は、U+2764 と U+FE0F（異体字セレクター。結合文字）である。
	testHeart = string([]rune{0x2764, 0xfe0f})
	// testFamily2 と testFamily3 は、ZWJ（U+200D）で 2 人と 3 人をつないだ絵文字の並びである。
	testFamily2 = string([]rune{0x1F468, 0x200d, 0x1F469})
	testFamily3 = testFamily2 + string([]rune{0x200d, 0x1F467})
)

// fakeCompleteWords は、fakeComplete が返す候補の語と種類である。
var fakeCompleteWords = []struct{ word, kind string }{
	{"alpha", "variable"},
	{"alps", "function"},
	{"beta", "variable"},
	{"あいう", "variable"},
	{"あかい", "module"},
	// 結合文字を含む語（e と U+0301、U+2764 と U+FE0F）と、ZWJ でつないだ絵文字の語（PR #428 の再レビューの必須）。
	{testEAcute + "clair", "variable"},
	{testHeart + "ok", "variable"},
	{testFamily3, "variable"},
}

// fakeComplete は、偽の拡張機能の console/complete の答えである（FR-297）。カーソルの前の語（空白、"."、"(" の後ろから
// カーソルまで）で始まる fakeCompleteWords を、その語を置き換える範囲の候補にして返す。問い合わせを受けたことを
// "complete seq=<番号> text=<中身> cursor=<位置>" と出す。中身に応じて次のとおり答える。
//
//   - fail を含む: OK を false にする
//   - none を含む: 候補を 0 件にする
//   - slow を含む: slowDelay の後に答える（その前に取り消されたら誤りで答える）
//   - hang を含む: 取り消されるまで答えない
//   - watch を含む: 取り消されるまで答えず、取り消されたら "complete cancelled text=<中身>" と出す
func fakeComplete(ctx context.Context, s *server.Server, p *ext.ConsoleCompleteParams, reply func(ext.ConsoleCompleteResult, error)) {
	_ = s.ShowMessage(ext.MessageInfo, fmt.Sprintf("complete seq=%d text=%s cursor=%d", p.Seq, p.Text, p.Cursor))
	before := p.Text[:min(max(p.Cursor, 0), len(p.Text))]
	start := strings.LastIndexAny(before, " .(") + 1
	res := ext.ConsoleCompleteResult{OK: !strings.Contains(p.Text, "fail")}
	if res.OK && !strings.Contains(p.Text, "none") {
		for _, w := range fakeCompleteWords {
			if strings.HasPrefix(w.word, before[start:]) {
				res.Items = append(res.Items, ext.ConsoleCompletionItem{Label: w.word, Start: start, End: p.Cursor, Kind: w.kind})
			}
		}
	}
	switch {
	case strings.Contains(p.Text, "hang"):
		go func() {
			<-ctx.Done()
			reply(ext.ConsoleCompleteResult{}, ctx.Err())
		}()
	case strings.Contains(p.Text, "watch"):
		text := p.Text
		go func() {
			<-ctx.Done()
			_ = s.ShowMessage(ext.MessageInfo, "complete cancelled text="+text)
			reply(ext.ConsoleCompleteResult{}, ctx.Err())
		}()
	case strings.Contains(p.Text, "slow"):
		go func() {
			select {
			case <-time.After(slowDelay):
				reply(res, nil)
			case <-ctx.Done():
				reply(ext.ConsoleCompleteResult{}, ctx.Err())
			}
		}()
	default:
		reply(res, nil)
	}
}

// startComplete は、80 列 24 行の偽の端末でエディタを起動し、:fake.popup kind で補完を引き受ける組（complete）を中央に開く。
func startComplete(t *testing.T) *harness {
	t.Helper()
	term := newFakeTerm()
	term.w, term.h = 80, 24
	h := startTerm(t, term, Config{Extensions: fakeSpecs(t)})
	h.keys(":fake.popup complete<CR>")
	h.eventually("組", func() bool { return h.floatInLoop() != nil && h.floatInLoop().kind == floatConsole })
	var view uint64
	h.e.do(func() { view = h.floatInLoop().id })
	h.waitPopupOpened(view)
	return h
}

// menuInfo は、組の補完の一覧をテストで比べる形にしたものである。
type menuInfo struct {
	items    string // 一覧の項目を , でつないだもの。出していなければ空
	selected int
	input    string
	cursor   int
	mode     command.Mode
}

// completeMenuOf は、組 f の補完の一覧と入力の行の状態を返す。イベントループの goroutine で呼ぶ。
// 分割したペインの部品はキーの間はフォーカスを外しているので、描くとき（paneComponentFrame）と同じくフォーカスを入れて決める。
func completeMenuOf(e *Editor, f *floatState) menuInfo {
	focused := f.focused
	f.focused = true
	defer func() { f.focused = focused }()
	mi := menuInfo{input: f.bs.buf.Line(0), cursor: f.bs.state.Cursor().Byte, mode: f.bs.state.Mode(), selected: -1}
	if m := e.uiConsoleMenu(f); m != nil {
		mi.items, mi.selected = strings.Join(m.Items, ","), m.Selected
	}
	return mi
}

// cmenu は、読み込んでいる client の中央のポップアップの組の補完の一覧を返す。
func (h *harness) cmenu() (mi menuInfo) {
	h.settle()
	h.e.do(func() {
		if f := h.floatInLoop(); f != nil && f.con != nil {
			mi = completeMenuOf(h.e, f)
		}
	})
	return mi
}

// waitMenu は、中央のポップアップの組の補完の一覧の項目が items になるまで待つ。
func (h *harness) waitMenu(items string) {
	h.t.Helper()
	h.settle()
	h.eventually("補完の一覧 "+items, func() bool {
		f := h.floatInLoop()
		return f != nil && f.con != nil && completeMenuOf(h.e, f).items == items
	})
}

// 打つたびに拡張機能へ問い合わせ、返った候補を一覧に出す（前もって選ばない。種類も出す）。<C-n>、<Tab>、<Down> で次の、
// <C-p>、<S-Tab>、<Up> で前の候補を選び、端の先は選んでいない状態へ戻る。<CR> は選んだ候補を入れ、送らない。
// 入れた後は一覧を出さず、次の <CR> で中身を送る。選んでいないときの <CR> は、一覧を閉じて中身を送る。
//
// req: FR-297
func TestConsoleCompleteSelect(t *testing.T) {
	h := startComplete(t)
	h.keys("al")
	h.waitMenu("alpha,alps")
	if mi := h.cmenu(); mi.selected != -1 || mi.input != "al" {
		t.Errorf("出したとき: %+v", mi)
	}
	if scr := h.term.screen(); !strings.Contains(scr, "alpha variable") || !strings.Contains(scr, "alps  function") {
		t.Errorf("一覧の画面:\n%s", scr)
	}
	for _, tt := range []struct {
		keys string
		want int
	}{
		{"<C-n>", 0}, {"<Tab>", 1}, {"<Down>", -1}, {"<C-n>", 0}, {"<C-p>", -1}, {"<S-Tab>", 1}, {"<Up>", 0},
	} {
		h.keys(tt.keys)
		if mi := h.cmenu(); mi.selected != tt.want || mi.input != "al" {
			t.Fatalf("%s の後: %+v, want selected %d", tt.keys, mi, tt.want)
		}
	}
	h.keys("<CR>")
	if mi := h.cmenu(); mi.input != "alpha" || mi.cursor != len("alpha") || mi.items != "" || mi.mode != command.ModeInsert {
		t.Fatalf("<CR> で入れた後: %+v", mi)
	}
	if h.seen("kind=1 item=") {
		t.Fatal("候補を入れた <CR> で送った")
	}
	h.keys("<CR>")
	h.waitSeen("kind=1 item=alpha")

	// 選んでいないときの <CR> は、一覧を閉じて送る。
	h.keys("be")
	h.waitMenu("beta")
	h.keys("<CR>")
	h.waitSeen("kind=1 item=be key=")
	if mi := h.cmenu(); mi.input != "" || mi.items != "" {
		t.Errorf("送った後: %+v", mi)
	}
}

// 候補は、カーソルの前の語の一部（置き換える範囲）だけを置き換え、カーソルの後ろの文字を残す。カーソルだけを動かすと一覧を閉じ、
// 補完のキー（一覧を出していないときの <C-@>）で問い合わせ直す。<C-y> も選んだ候補を入れ、<C-e> は一覧を閉じる。
// 多バイト文字の語も、文字の境目で置き換える。カーソルの前が空白なら問い合わせない。
//
// req: FR-297
func TestConsoleCompleteRange(t *testing.T) {
	h := startComplete(t)
	h.keys("x.alZZ")
	h.settle()
	h.keys("<Left><Left>")
	if mi := h.cmenu(); mi.items != "" || mi.cursor != len("x.al") {
		t.Fatalf("カーソルを動かした後: %+v", mi)
	}
	// 端末の Ctrl-Space は <C-@> として届く（PR #428 のレビューの必須 1）。
	h.keys("<C-@>")
	h.waitSeen("complete seq=")
	h.waitMenu("alpha,alps")
	h.keys("<Tab><Tab><C-y>")
	if mi := h.cmenu(); mi.input != "x.alpsZZ" || mi.cursor != len("x.alps") || mi.items != "" {
		t.Fatalf("<C-y> で入れた後: %+v", mi)
	}

	// <C-e> で閉じる。閉じた後の補完のキーでは問い合わせ直す。
	h.keys("<End><C-u>(")
	var all []string
	for _, w := range fakeCompleteWords {
		all = append(all, w.word)
	}
	h.waitMenu(strings.Join(all, ","))
	h.keys("<C-e>")
	if mi := h.cmenu(); mi.items != "" || mi.input != "(" {
		t.Fatalf("<C-e> の後: %+v", mi)
	}

	// 多バイト文字。打ち足した文字で、次の答えを待たずに前の候補を絞り込む。
	h.keys("あ")
	h.waitMenu("あいう,あかい")
	h.keys("<C-n><C-n><CR>")
	if mi := h.cmenu(); mi.input != "(あかい" || mi.cursor != len("(あかい") {
		t.Fatalf("多バイト文字の候補を入れた後: %+v", mi)
	}

	// カーソルの前が空白なら問い合わせず、一覧を閉じる。
	h.keys(" ")
	if mi := h.cmenu(); mi.items != "" {
		t.Errorf("空白の後: %+v", mi)
	}
}

// 候補が 0 件の答え、OK が false の答えでは一覧を出さず、<CR> は送る。
//
// req: FR-297
func TestConsoleCompleteEmpty(t *testing.T) {
	h := startComplete(t)
	for _, text := range []string{"zz", "none", "fail a"} {
		h.keys(text)
		h.waitSeen("complete seq=")
		h.waitShown(fmt.Sprintf("complete seq=%d text=%s cursor=%d", h.completeSeq(), text, len(text)))
		if mi := h.cmenu(); mi.items != "" {
			t.Errorf("%s: %+v", text, mi)
		}
		h.keys("<CR>")
		h.waitSeen("kind=1 item=" + text + " key=")
	}
}

// completeSeq は、中央のポップアップの組の、最後に送った補完の問い合わせの番号を返す。
func (h *harness) completeSeq() (seq uint64) {
	h.settle()
	h.e.do(func() { seq = h.floatInLoop().con.comp.Seq() })
	return seq
}

// 遅い答えを待つ間もキーの処理を続ける。答えの前に入力の行の中身が変わった（打ち足した）なら、その答えを捨て、
// 次の問い合わせの答えを出す。答えの前に消して空白で終わる中身にしたら、問い合わせを取り消し、遅れて届く答えも出さない。
// 答えの前に <CR> で送れば、送った中身で一覧を出さない。
//
// req: FR-297
func TestConsoleCompleteSlow(t *testing.T) {
	h := startComplete(t)
	h.keys("slow a")
	h.waitSeen("text=slow a cursor=6")
	first := h.completeSeq()
	h.keys("lph")
	h.settle()
	if mi := h.cmenu(); mi.input != "slow alph" {
		t.Fatalf("待つ間のキー: %+v", mi)
	}
	h.waitMenu("alpha")
	if seq := h.completeSeq(); seq != first+3 {
		t.Errorf("問い合わせの番号 = %d, want %d", seq, first+3)
	}

	// 答えの前に消す。
	h.keys("<C-u>slow al")
	h.waitSeen("text=slow al cursor=7")
	h.keys("<BS><BS>")
	time.Sleep(2 * slowDelay)
	if mi := h.cmenu(); mi.items != "" || mi.input != "slow " {
		t.Errorf("消した後に届いた答え: %+v", mi)
	}

	// 答えの前に送る。
	h.keys("<C-u>slow be<CR>")
	h.waitSeen("kind=1 item=slow be key=")
	time.Sleep(2 * slowDelay)
	if mi := h.cmenu(); mi.items != "" || mi.input != "" {
		t.Errorf("送った後に届いた答え: %+v", mi)
	}

	// 答えない問い合わせを待つ間も打てて、閉じると取り消す。
	h.keys("hang a")
	h.waitSeen("text=hang a cursor=6")
	h.keys("<Esc><Esc>")
	h.eventually("閉じる", func() bool { return h.floatInLoop() == nil })
}

// 一覧を出したままの <Esc> は、一覧を閉じてノーマルモードへ戻る。入力の行の中身は変えず、インサートモードに入り直しても出さない。
//
// req: FR-297
func TestConsoleCompleteEsc(t *testing.T) {
	h := startComplete(t)
	h.keys("al")
	h.waitMenu("alpha,alps")
	h.keys("<C-n><Esc>")
	if mi := h.cmenu(); mi.items != "" || mi.input != "al" || mi.mode != command.ModeNormal {
		t.Fatalf("<Esc> の後: %+v", mi)
	}
	h.keys("a")
	if mi := h.cmenu(); mi.items != "" || mi.mode != command.ModeInsert {
		t.Fatalf("入り直した後: %+v", mi)
	}
	if scr := h.term.screen(); strings.Contains(scr, "alps") {
		t.Errorf("入り直した後の画面:\n%s", scr)
	}
}

// マクロとドットリピートは、補完で入れた候補を入れた文字列として記録し、再生では問い合わせずにその文字列を入れる。
// 一覧で選ぶキーと閉じるキーは記録しない（PR #428 のレビューの裁定要 1 と推奨 1）。
//
// req: FR-297
func TestConsoleCompleteReplay(t *testing.T) {
	h := startComplete(t)
	h.keys("<Esc>qqA")
	h.keys("al")
	h.waitMenu("alpha,alps")
	h.keys("<C-n><Tab><C-p><CR><Esc>q")
	h.settle()
	if mi := h.cmenu(); mi.input != "alpha" {
		t.Fatalf("記録した後: %+v", mi)
	}
	before := h.completeSeq()
	h.keys(".")
	h.settle()
	if mi := h.cmenu(); mi.input != "alphaalpha" || mi.mode != command.ModeNormal {
		t.Fatalf(". の後: %+v", mi)
	}
	h.keys("@q")
	h.settle()
	if mi := h.cmenu(); mi.input != "alphaalphaalpha" || mi.mode != command.ModeNormal {
		t.Fatalf("再生の後: %+v", mi)
	}
	if seq := h.completeSeq(); seq != before {
		t.Errorf("再生で問い合わせた: %d → %d", before, seq)
	}
	if h.seen("kind=1 item=") {
		t.Error("再生で送った")
	}
}

// 結合文字、全角文字、絵文字の語を補完で置き換えたマクロの再生は、記録したときと同じ範囲を消す。記録する <BS> は、再生で
// 組の入力の行が消す単位（結合文字を前の文字と一緒にした 1 文字）で数える（PR #428 の再レビューの必須）。
//
// req: FR-297
func TestConsoleCompleteReplayCombining(t *testing.T) {
	for _, tt := range []struct {
		name, typed, want string
		// bs は、記録する <BS> の数（打った語を、結合文字を前の文字と一緒にした 1 文字ずつ数えたもの）である。
		// ZWJ（U+200D）は結合文字でないので、ZWJ でつないだ 2 人の絵文字は 3 文字に数える。
		bs int
	}{
		{"結合文字", testEAcute, testEAcute + "clair", 1},
		{"全角文字", "あ", "あいう", 1},
		{"異体字セレクター", testHeart, testHeart + "ok", 1},
		{"ZWJ の絵文字", testFamily2, testFamily3, 3},
	} {
		t.Run(tt.name, func(t *testing.T) {
			h := startComplete(t)
			h.keys("<Esc>qqA")
			h.keys("x " + tt.typed)
			h.settle()
			h.eventually("一覧", func() bool {
				f := h.floatInLoop()
				return f != nil && strings.HasPrefix(completeMenuOf(h.e, f).items, tt.want)
			})
			h.keys("<C-n><CR><Esc>q")
			once := "x " + tt.want
			if mi := h.cmenu(); mi.input != once {
				t.Fatalf("記録した後: %q, want %q", mi.input, once)
			}
			// 記録は、<C-n> を外し、<CR> を <BS> と入れた文字列に置き換えたものである（<BS> は "\x08"、<Esc> は "\x1b"）。
			if got, want := h.regOf('q').Text, "Ax "+tt.typed+strings.Repeat("\x08", tt.bs)+tt.want+"\x1b"; got != want {
				t.Errorf("記録 = %q, want %q", got, want)
			}
			h.keys("@q")
			h.settle()
			if mi := h.cmenu(); mi.input != once+once {
				t.Errorf("再生の後: %q, want %q", mi.input, once+once)
			}
		})
	}
}

// 組の入力の行の記録の単位（consoleCompleteUnits）の complete.ReplaceKeys は、範囲の始まりが 1 文字の途中（結合文字の前）なら、
// その文字の始まりまで消してから消しすぎた分を入れ直す。その場で解釈する列（符号位置の単位）と、記録する列（結合文字を前の文字と
// 一緒にした単位）が同じ中身を作る。
//
// req: FR-297
func TestReplaceKeys(t *testing.T) {
	replaceKeys := func(text string, start, at, end int, ins string) (record, keys []editcmd.Key) {
		return complete.ReplaceKeys(text, start, at, end, ins, consoleCompleteUnits)
	}
	text := "x" + testEAcute
	record, keys := replaceKeys(text, 2, len(text), len(text), "Z")
	if got, want := editcmd.KeysString(record), "<BS>eZ"; got != want {
		t.Errorf("record = %q, want %q", got, want)
	}
	if got, want := editcmd.KeysString(keys), "<BS><BS>eZ"; got != want {
		t.Errorf("keys = %q, want %q", got, want)
	}
	// カーソルの後ろの 1 文字の途中で終わる範囲は、その文字の終わりまで消す。
	record, keys = replaceKeys("a"+testEAcute+"b", 1, 1, 2, "")
	if got, want := editcmd.KeysString(record), "<Del>"; got != want {
		t.Errorf("後ろの record = %q, want %q", got, want)
	}
	if got, want := editcmd.KeysString(keys), "<Del><Del>"; got != want {
		t.Errorf("後ろの keys = %q, want %q", got, want)
	}
}

// 候補を選んだまま 1 文字打ち足し、同じ候補が残っていれば、答えの前でも後でも選んだままで、<CR> はその候補を入れる
// （blink.cmp と同じ。PR #428 のレビューの必須 2）。
//
// req: FR-297
func TestConsoleCompleteKeepSelection(t *testing.T) {
	for _, wait := range []bool{false, true} {
		t.Run(fmt.Sprintf("答えを待つ=%v", wait), func(t *testing.T) {
			h := startComplete(t)
			h.keys("slow al")
			h.waitMenu("alpha,alps")
			h.keys("<C-n>p")
			if mi := h.cmenu(); mi.items != "alpha,alps" || mi.selected != 0 {
				t.Fatalf("打ち足した直後: %+v", mi)
			}
			if wait {
				seq := h.completeSeq()
				h.waitShown(fmt.Sprintf("complete seq=%d text=slow alp cursor=8", seq))
				h.eventually("答え", func() bool { return h.floatInLoop().con.comp.Pending() == 0 })
				if mi := h.cmenu(); mi.items != "alpha,alps" || mi.selected != 0 {
					t.Fatalf("答えの後: %+v", mi)
				}
			}
			h.keys("<CR>")
			if mi := h.cmenu(); mi.input != "slow alpha" {
				t.Fatalf("<CR> の後: %+v", mi)
			}
			if h.seen("kind=1 item=") {
				t.Error("送った")
			}
		})
	}
}

// 答えを待つ間の <C-e> は、問い合わせを取り消し、後から一覧を出さない（PR #428 のレビューの推奨 2）。
// 一覧が無いときの <Tab> と <C-n> は補完で扱わず（blink.cmp の fallback）、<Tab> はタブ文字として入る（推奨 3）。
//
// req: FR-297
func TestConsoleCompleteNoMenuKeys(t *testing.T) {
	h := startComplete(t)
	h.keys("slow al<C-e>")
	time.Sleep(2 * slowDelay)
	if mi := h.cmenu(); mi.items != "" || mi.input != "slow al" {
		t.Fatalf("<C-e> の後: %+v", mi)
	}
	seq := h.completeSeq()
	h.keys("<C-n><Tab>")
	h.settle()
	if mi := h.cmenu(); mi.input != "slow al\t" {
		t.Errorf("一覧の無い <C-n><Tab>: %+v", mi)
	}
	if h.completeSeq() != seq {
		t.Error("一覧の無い <C-n><Tab> で問い合わせた")
	}
}

// 補完を引き受けない組（今までの組）は問い合わせず、<Tab> はタブ文字として入る。
//
// req: FR-274, FR-297
func TestConsoleNoComplete(t *testing.T) {
	h := start(t, Config{Extensions: fakeSpecs(t)})
	openConsole(t, h)
	h.keys("al<Tab>")
	h.settle()
	if ci, _ := h.console(); ci.input != "al\t" {
		t.Errorf("入力の行 = %q", ci.input)
	}
	if h.seen("complete seq=") {
		t.Error("補完を引き受けない組で問い合わせた")
	}
}

// 切り替えの部品の子の組でも補完する。問い合わせには子の ID を付ける。一覧を出したまま見出しの行を押して区画を替えると、
// 一覧を閉じてインサートモードを終え、戻っても出さない。
//
// req: FR-297, FR-301
func TestConsoleCompleteSwitcher(t *testing.T) {
	h := startSwitcher(t)
	openSwitcher(t, h, "cswitcher")
	h.keys("R")
	h.settle()
	h.keys("ial")
	h.waitMenu("alpha,alps")
	var child string
	h.e.do(func() { child = h.floatInLoop().child })
	if child != "repl" {
		t.Fatalf("子 = %q", child)
	}
	row, col := -1, -1
	for i, l := range strings.Split(h.term.screen(), "\n") {
		if j := strings.Index(l, " List [L] "); j >= 0 {
			row, col = i, len([]rune(l[:j]))+2
		}
	}
	if row < 0 {
		t.Fatalf("見出しの行が無い:\n%s", h.term.screen())
	}
	h.click(row, col)
	if si, _ := h.switcher(); si.sel != "list" || si.mode != command.ModeNormal {
		t.Fatalf("見出しを押した後: %+v", si)
	}
	h.keys("R")
	h.settle()
	h.keys("A")
	if mi := h.cmenu(); mi.items != "" || mi.input != "al" || mi.mode != command.ModeInsert {
		t.Fatalf("戻った後: %+v", mi)
	}
}

// 分割したペイン（40 桁、8 行）の組でも、ペインで打ったキーで問い合わせ、一覧をペインの画面の中に描く。
//
// req: FR-297
func TestConsoleCompletePane(t *testing.T) {
	var calls muxCalls
	cfg := Config{Extensions: fakeSpecs(t)}
	calls.config(&cfg)
	h := start(t, cfg)
	h.e.do(func() { h.clients()[0].info = ClientInfo{ID: 1, Pane: "%1"} })
	h.keys(":fake.pane complete<CR>")
	h.eventually("OpenPane", func() bool { _, ok := calls.last(true); return ok })
	call, _ := calls.last(true)
	h.waitPaneOpened(call.view)
	term := &exitTerm{fakeTerm: newFakeTerm()}
	term.w, term.h = 40, 8
	h.peers = append(h.peers, term.fakeTerm)
	if err := h.e.AttachComponent(term, ComponentInfo{View: call.view, Pane: true, MuxPane: "%p1"}); err != nil {
		t.Fatal(err)
	}
	comp := &compPeer{h: h, term: term}
	comp.waitScreen("> ")
	comp.keys("x.")
	comp.waitScreen("あかい")
	rows := strings.Split(term.screen(), "\n")
	if len(rows) != 8 {
		t.Fatalf("ペインの画面の行数 = %d", len(rows))
	}
	for i, r := range rows {
		if w := len([]rune(r)); w > 40 {
			t.Errorf("行 %d が 40 桁を超える: %q", i, r)
		}
	}
	if !strings.Contains(rows[5], "> x.") {
		t.Errorf("入力の行:\n%s", term.screen())
	}
	comp.keys("<C-n><C-n><CR>")
	h.settle()
	var mi menuInfo
	h.e.do(func() { mi = completeMenuOf(h.e, h.e.panes[0]) })
	if mi.input != "x.alps" || mi.items != "" {
		t.Errorf("ペインで入れた後: %+v", mi)
	}
}

// completePending は、中央のポップアップの組の、答えを待っている補完の問い合わせの番号（待っていなければ 0）を返す。
func (h *harness) completePending() (seq uint64) {
	h.settle()
	h.e.do(func() { seq = h.floatInLoop().con.comp.Pending() })
	return seq
}

// allCompleteWords は、fakeCompleteWords のすべての語を , でつないだもの（"(" の後の一覧）である。
func allCompleteWords() string {
	var all []string
	for _, w := range fakeCompleteWords {
		all = append(all, w.word)
	}
	return strings.Join(all, ",")
}

// 答えを待つ間に打ち足した文字では、次の答えを待たずに、前の答えの候補を、置き換える範囲の始まりからカーソルまでの文字で
// 始まるもの（大文字と小文字を区別しない）に絞り込んで出す。絞り込んで候補が無くなれば一覧を出さない。
//
// req: FR-297
func TestConsoleCompleteNarrowWhilePending(t *testing.T) {
	h := startComplete(t)
	h.keys("slow (")
	h.waitMenu(allCompleteWords())
	h.keys("AL")
	if mi := h.cmenu(); mi.items != "alpha,alps" || mi.input != "slow (AL" {
		t.Fatalf("打ち足した直後: %+v", mi)
	}
	// 偽の拡張機能は大文字の AL で始まる語を返さないので、答えが届いていれば一覧は空になっている。
	if h.completePending() == 0 {
		t.Fatal("打ち足した直後に答えが届いていた（試験の前提が崩れた）")
	}
	h.keys("Z")
	if mi := h.cmenu(); mi.items != "" || mi.input != "slow (ALZ" {
		t.Fatalf("候補の無い文字を打ち足した後: %+v", mi)
	}
	h.keys("<BS>")
	if mi := h.cmenu(); mi.items != "alpha,alps" {
		t.Fatalf("消して戻した後: %+v", mi)
	}
	h.eventually("答え", func() bool { return h.floatInLoop().con.comp.Pending() == 0 })
	if mi := h.cmenu(); mi.items != "" {
		t.Errorf("答えの後: %+v", mi)
	}
}

// 選んでいた候補は、絞り込んで添字が変わっても、同じ候補を選んだままにする。絞り込んで外れた候補を選んでいたなら、
// 選んでいない状態に戻し、答えが届いても選び直さない。<CR> は一覧を閉じて中身を送る（PR #428 のレビューの必須 2）。
//
// req: FR-297
func TestConsoleCompleteKeepSelectionMoves(t *testing.T) {
	h := startComplete(t)
	h.keys("slow (")
	h.waitMenu(allCompleteWords())
	h.keys("<C-n><C-n><C-n>")
	if mi := h.cmenu(); mi.selected != 2 {
		t.Fatalf("beta を選んだ: %+v", mi)
	}
	h.keys("b")
	if mi := h.cmenu(); mi.items != "beta" || mi.selected != 0 {
		t.Fatalf("b を打ち足した直後: %+v", mi)
	}
	h.eventually("答え", func() bool { return h.floatInLoop().con.comp.Pending() == 0 })
	if mi := h.cmenu(); mi.items != "beta" || mi.selected != 0 {
		t.Fatalf("答えの後: %+v", mi)
	}
	h.keys("<C-u>slow (")
	h.waitMenu(allCompleteWords())
	h.keys("<C-n><C-n><C-n>a")
	if mi := h.cmenu(); mi.items != "alpha,alps" || mi.selected != -1 {
		t.Fatalf("外れる文字を打ち足した直後: %+v", mi)
	}
	h.eventually("答え", func() bool { return h.floatInLoop().con.comp.Pending() == 0 })
	if mi := h.cmenu(); mi.items != "alpha,alps" || mi.selected != -1 {
		t.Fatalf("答えの後: %+v", mi)
	}
	h.keys("<CR>")
	h.waitSeen("kind=1 item=slow (a key=")
}

// マクロの記録は、補完のキー（一覧を閉じる <C-e>、問い合わせる <C-@>、選ぶ <C-n>、<Tab>、<C-p>、答えを待つ間の <C-e>）を外し、
// 候補を入れた <CR> を、打った語を消す <BS> と入れた文字列に置き換える。答えを待つ間の <C-e> の後は、遅れて答えが届いても
// 一覧を出さない。
//
// req: FR-297
func TestConsoleCompleteRecord(t *testing.T) {
	h := startComplete(t)
	h.keys("<Esc>qqA")
	h.keys("al")
	h.waitMenu("alpha,alps")
	h.keys("<C-e>")
	if mi := h.cmenu(); mi.items != "" {
		t.Fatalf("<C-e> の後: %+v", mi)
	}
	h.keys("<C-@>")
	h.waitMenu("alpha,alps")
	h.keys("<C-n><Tab><C-p><CR>")
	h.keys(" slow b<C-e>")
	time.Sleep(2 * slowDelay)
	if mi := h.cmenu(); mi.items != "" || mi.input != "alpha slow b" {
		t.Fatalf("答えを待つ間の <C-e> の後: %+v", mi)
	}
	h.keys("<Esc>q")
	h.settle()
	if got, want := h.regOf('q').Text, "Aal\x08\x08alpha slow b\x1b"; got != want {
		t.Errorf("記録 = %q, want %q", got, want)
	}
}

// 補完で入れた候補を記録した、自分を呼ぶマクロ（qqA al<C-n><CR><Esc>@qq の後の @q）は、再生で問い合わせず、入れ子の上限で止まる。
// 大きな回数の再生は <C-c> で止まり、その後の打鍵では今までどおり問い合わせて一覧を出す。
//
// req: FR-297
func TestConsoleCompleteMacroLimitAndInterrupt(t *testing.T) {
	h := startComplete(t)
	h.keys("<Esc>qqA al")
	h.waitMenu("alpha,alps")
	h.keys("<C-n><CR><Esc>@qq")
	h.settle()
	if mi := h.cmenu(); mi.input != " alpha" {
		t.Fatalf("記録した後: %+v", mi)
	}
	before := h.completeSeq()
	h.keys("@q")
	h.settle()
	// 記録した 1 回と、@q から入れ子の上限（internal/command の maxPlayDepth の 100）までの再生の 100 回である。
	if mi := h.cmenu(); mi.input != strings.Repeat(" alpha", 101) || mi.mode != command.ModeNormal {
		t.Fatalf("再帰の再生の後: %d 回, mode %v", strings.Count(mi.input, "alpha"), mi.mode)
	}
	if seq := h.completeSeq(); seq != before {
		t.Errorf("再生で問い合わせた: %d → %d", before, seq)
	}

	h.keys("qwA al")
	h.waitMenu("alpha,alps")
	h.keys("<C-n><CR><Esc>q")
	h.settle()
	h.keys("999999999@w")
	deadline := time.Now().Add(10 * time.Second)
	for h.e.forwarded.Load() != h.sent || !h.e.keys.empty() {
		if time.Now().After(deadline) {
			t.Fatal("再生が始まらない")
		}
		time.Sleep(time.Millisecond)
	}
	h.keys("<C-c>")
	// 組は中身の変化を拡張機能へ知らせ、偽の拡張機能の知らせがメッセージとその履歴を埋めるので、「中断しました」は見ない。
	// 999999999 回の再生は、止まらなければ settle の期限（10 秒）に収まらない。
	h.settle()
	if mi := h.cmenu(); mi.mode != command.ModeNormal || mi.items != "" {
		t.Fatalf("中断の後: mode %v, items %q", mi.mode, mi.items)
	}
	h.keys("A be")
	h.waitMenu("beta")
}
