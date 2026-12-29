package editor

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/internal/command"
	"github.com/piplupflipper/vi-imitation/internal/exthost"
)

// 曖昧なキーの列の時間切れを、キーを受け取った時刻で決めること（#1119）のテスト。
// 時刻は fakeClock で進め、タイマーの時間切れは、イベントループへ知らせを直に送って起こす。実際の時間には依らない。

const gapTimeout = time.Hour

// gapHarness は、時計 clk で動くエディタと、キーを打つ client a である。
type gapHarness struct {
	*harness
	clk *fakeClock
	a   *clientView
	// fired は、最後に知らせを送ったタイマーの世代である（fire）。
	fired uint64
}

func startGap(t *testing.T, cfg Config, files ...string) *gapHarness {
	t.Helper()
	g := &gapHarness{clk: &fakeClock{t: time.Unix(1000, 0)}}
	cfg.Now, cfg.KeyTimeout = g.clk.now, gapTimeout
	g.harness = start(t, cfg, files...)
	g.e.do(func() { g.a = g.clients()[0] })
	return g
}

// ran は、送ったキーが列に届き、いま処理できるものをすべて処理し終えるまで待つ。
func (g *gapHarness) ran() {
	g.t.Helper()
	g.arrived()
	g.eventually("処理できるキー", func() bool { return !g.e.keys.any(g.e.keyAllowed) })
}

// fire は、a のタイマーが時間切れになったときと同じく、いまの世代の知らせを送り、その周回が終わるのを待つ。
// タイマーと同じく、1 つの世代の知らせは 1 回しか送らない。
func (g *gapHarness) fire() {
	g.t.Helper()
	var f keyFire
	g.e.do(func() { f = keyFire{c: g.a, gen: g.a.keyGen} })
	if f.gen != g.fired {
		g.fired = f.gen
		g.e.keyFireCh <- f
	}
	g.ran()
}

// step は、手順 s を行う。"~" は時間切れとちょうど同じ間、"-" は時間切れより 1 ns 短い間、"!" はタイマーの知らせだけ、
// "paste:" で始まるものは貼り付け、ほかはキーである。
func (g *gapHarness) step(s string) {
	g.t.Helper()
	switch {
	case s == "~":
		g.ran()
		g.clk.add(gapTimeout)
		// 1 つ確定した後の残りが、別の割り当ての途中になることがあるので、溜めた列が減る間は続ける。
		for last := -1; ; {
			var n int
			g.e.do(func() { n = len(g.e.viewOf(g.a).remap.pending) })
			g.fire()
			if n == 0 || n == last {
				return
			}
			last = n
		}
	case s == "-":
		g.ran()
		g.clk.add(gapTimeout - 1)
	case s == "!":
		g.arrived()
		g.fire()
	case strings.HasPrefix(s, "paste:"):
		g.paste(strings.TrimPrefix(s, "paste:"))
	default:
		g.keys(s)
	}
}

// state は、a のカーソルのあるバッファの本文とモードと、記録しているレジスターを返す。
func (g *gapHarness) state() (text string, mode command.Mode, rec rune) {
	g.t.Helper()
	g.e.do(func() {
		bs := g.e.viewOf(g.a).cur
		text, mode, rec = bs.buf.Text(), bs.state.Mode(), bs.state.Recording()
	})
	return text, mode, rec
}

// 間を空けて打ったキーは、別の client の問いの間に打って列で待っても、問いが無いときと同じく、続けて打ったものとして扱わない。
// 問いの始まりと終わりは "[" と "]" で書き、問いが無いときと、問いの取り下げで終えたときと、問いに答えて終えたときで、同じ結果になる。
//
// req: FR-41
func TestKeyGapWhileHeld(t *testing.T) {
	const (
		text = "abcdef\nghijkl\nmnopqr\nstuvwx"
		cut  = "bcdef\nghijkl\nmnopqr\nstuvwx" // x
		line = "ghijkl\nmnopqr\nstuvwx"        // xq（dd）
		rest = "stuvwx"                        // xqz（:1,3d）
	)
	long := map[string]map[string]string{
		"normal": {"xq": "dd", "xqz": ":1,3d<CR>"}, "visual": {"xq": "U"}, "insert": {"jk": "<Esc>"},
	}
	for _, tt := range []struct {
		seq, want string
		mode      command.Mode
		keymap    map[string]map[string]string
		rec       rune
	}{
		// 途中のキーが問いの間に時間切れになった。
		{seq: "x [ ~ ]", want: cut},
		{seq: "x [ ~ ] ~ q", want: cut},
		{seq: "x [ ~ q ]", want: cut},
		{seq: "x [ ~ q ~ ]", want: cut},
		{seq: "x [ ~ ] [ ~ q ]", want: cut},
		{seq: "x [ ] [ ~ q ]", want: cut},
		{seq: "x [ ~ q <C-c> ]", want: cut},
		{seq: "2 x [ ~ q ]", want: "cdef\nghijkl\nmnopqr\nstuvwx"},
		{seq: "v x [ ~ q ]", want: cut},
		{seq: "x q [ ~ z ]", want: line},
		{seq: "x q [ ~ ] ~ z", want: line},
		{seq: "i j [ ~ k x ]", want: "jkx" + text, mode: command.ModeInsert},
		{seq: "i j [ ~ paste:k ]", want: "jk" + text, mode: command.ModeInsert},
		// 問いの間に打ち、列で待つキーどうしの間が空いている。
		{seq: "[ x ~ q ]", want: cut},
		{seq: "[ x ~ q ~ ]", want: cut},
		{seq: "[ x ~ q ~ z ]", want: cut, rec: 'z'},
		{seq: "x [ q ~ z ]", want: line},
		{seq: "[ x q ~ z ]", want: line},
		{seq: "i [ j ~ k x ]", want: "jkx" + text, mode: command.ModeInsert},
		{seq: "[ i j ~ k x ]", want: "jkx" + text, mode: command.ModeInsert},
		// 時間切れの前に続けて打った。
		{seq: "x [ q ~ ]", want: line},
		{seq: "x [ q ]", want: line},
		{seq: "x [ - q ]", want: line},
		{seq: "x [ - q ! ]", want: line},
		{seq: "x [ - q - z ]", want: rest},
		{seq: "[ x - q - z ]", want: rest},
		{seq: "[ i j - k x ]", want: cut},
		// 組み込みのキーの途中は、時間切れの対象でないので、間が空いても続きである。
		{seq: "d [ ~ d ]", want: line},
		{seq: "[ d ~ d ]", want: line},
		{seq: "[ d ~ i ~ w ]", want: "\nghijkl\nmnopqr\nstuvwx"},
		{seq: "[ r ~ Z ]", want: "Zbcdef\nghijkl\nmnopqr\nstuvwx"},
		{seq: `[ " ~ a ~ x ]`, want: cut},
		{seq: "[ 2 ~ x ]", want: "cdef\nghijkl\nmnopqr\nstuvwx"},
		{seq: "[ G ~ g ~ g ~ x ]", want: cut},
		// 割り当ての途中で外れて列の先頭へ戻したキー（q）は、受け取った時刻を保つ。
		{seq: "[ x q j ]", want: "cdef\nghijkl\nmnopqr\nstuvwx", keymap: normalKeys("xqz", "dd", "qj", "x")},
		{seq: "[ x q - j ]", want: "cdef\nghijkl\nmnopqr\nstuvwx", keymap: normalKeys("xqz", "dd", "qj", "x")},
		{seq: "[ x q ~ j ]", want: cut, keymap: normalKeys("xqz", "dd", "qj", "x"), rec: 'j'},
	} {
		if tt.keymap == nil {
			tt.keymap = long
		}
		for _, end := range []string{"問い無し", "取り下げ", "答え"} {
			t.Run(tt.seq+"、"+end, func(t *testing.T) {
				t.Parallel()
				dir := writeFiles(t, map[string]string{"a.txt": text + "\n", "b.txt": "bb\n"})
				cfg := Config{WorkDir: dir, Keymap: tt.keymap}
				if end == "答え" {
					cfg.Extensions = fakeSpecs(t)
				}
				g := startGap(t, cfg, "a.txt")
				b := g.attach(ClientInfo{ID: 2, Files: []string{filepath.Join(dir, "b.txt")}})
				var gone chan struct{}
				for _, s := range strings.Fields(tt.seq) {
					switch {
					case s != "[" && s != "]":
						g.step(s)
						continue
					case end == "問い無し":
						continue
					case s == "[" && end == "答え":
						g.ran()
						b.keys(":fake.input<CR>")
					case s == "[":
						g.ran()
						ch := make(chan struct{})
						gone = ch
						g.e.do(func() {
							g.e.extClient["other"] = g.clientOf(b.term)
							g.e.enqueueQuestion("other", &extQuestion{
								input: &exthost.InputAskRequest{Params: ext.InputAskParams{Title: "名前: "}},
								done:  func() <-chan struct{} { return ch },
							})
						})
					case end == "答え":
						b.keys("<CR>")
					default:
						g.arrived()
						close(gone)
					}
					g.eventually("問いの "+s, func() bool { return g.asked() == (s == "[") })
				}
				g.step("~")
				if got, mode, rec := g.state(); got != tt.want || mode != tt.mode || rec != tt.rec {
					t.Errorf("本文 %q、モード %v、記録 %q, want %q、%v、%q", got, mode, rec, tt.want, tt.mode, tt.rec)
				}
				if got := g.bufferText("b.txt"); got != "bb" {
					t.Errorf("b.txt = %q", got)
				}
			})
		}
	}
}

// 自分の外部のコマンド、再生中の拡張機能、窓を待つ間に、間を空けて打ったキーも、続けて打ったものとして扱わない。
//
// req: FR-41
func TestKeyGapWhileWaiting(t *testing.T) {
	t.Run("外部のコマンド", func(t *testing.T) {
		dir := writeFiles(t, map[string]string{"a.txt": "one\n"})
		g := startGap(t, Config{WorkDir: dir, Keymap: normalKeys("xq", "dd")}, "a.txt")
		g.keys(":r !touch started; while [ ! -e go ]; do sleep 0.01; done; echo new<CR>")
		waitFile(t, filepath.Join(dir, "started"))
		for _, s := range []string{"x", "~", "q"} {
			g.step(s)
		}
		g.arrived()
		writeExternal(t, filepath.Join(dir, "go"), "")
		g.waitShell()
		g.step("~")
		if got, _, _ := g.state(); got != "one\new" {
			t.Errorf("本文 = %q", got)
		}
	})
	t.Run("再生中の拡張機能", func(t *testing.T) {
		dir := writeFiles(t, map[string]string{"a.txt": "a1\nb2\n"})
		g := startGap(t, Config{WorkDir: dir, Extensions: fakeSpecs(t), ReplayTimeout: time.Second, Keymap: normalKeys("xq", "dd")}, "a.txt")
		g.e.do(func() { g.cur().state.Registers().Set('a', command.Register{Text: "dih"}) }) // fake.hang（ih）は応答しない
		g.keys("@a")
		g.eventually("再生の待ち", func() bool { return g.e.replayPending() })
		for _, s := range []string{"x", "~", "q"} {
			g.step(s)
		}
		g.eventually("待ちの終わり", func() bool { return !g.e.replayPending() && g.e.keys.empty() })
		g.step("~")
		if got, _, _ := g.state(); got != "1\nb2" {
			t.Errorf("本文 = %q", got)
		}
	})
	t.Run("窓", func(t *testing.T) {
		g, gate := startGapWindow(t)
		g.keys(":help<CR>")
		g.eventually("窓の待ち", func() bool { return g.a.windowWait != nil })
		for _, s := range []string{"j", "~", "k"} {
			g.step(s)
		}
		g.arrived()
		gate.open("list")
		g.eventually("窓の入力", func() bool { s, ok := g.finderInput(g.a); return ok && s == "jk" })
	})
}

// startGapWindow は、門 list で一覧を開くファインダーを持ち、インサートモードの jk と、ノーマルモードの xq を割り当てたエディタを起動する。
func startGapWindow(t *testing.T) (*gapHarness, gates) {
	t.Helper()
	gate := gates{t: t, dir: t.TempDir()}
	return startGap(t, Config{
		WorkDir: writeFiles(t, map[string]string{"a.txt": "one\n"}), Extensions: helpFinderSpecs(t, helpFinderGate+gate.path("list")),
		StartSyncTimeout: time.Minute, Keymap: map[string]map[string]string{"normal": {"xq": "dd"}, "insert": {"jk": "<Esc>"}},
	}, "a.txt"), gate
}

// 完成した操作（h）と、より長い登録（hl）のどちらになるかを待つ列も、受け取った時刻で分ける。
// 割り当ての右辺から入ったキーは、右辺の途中で外部のコマンドを待っても、間を数えず、次のキーと続ける。
//
// req: FR-41
func TestKeyGapActions(t *testing.T) {
	for _, tt := range []struct{ keys, want string }{
		{"h ~ l", "abdef"},  // h と l。x を戻さない
		{"h - l", "abcdef"}, // hl（undo）
	} {
		dir := writeFiles(t, map[string]string{"a.txt": "abcdef\n", "b.txt": "bb\n"})
		g := startGap(t, Config{WorkDir: dir, KeymapActions: map[string]map[string]string{"normal": {"hl": "undo"}}}, "a.txt")
		b := g.attach(ClientInfo{ID: 2, Files: []string{filepath.Join(dir, "b.txt")}})
		g.keys("2lx")
		g.ran()
		gone := make(chan struct{})
		g.e.do(func() {
			g.e.extClient["other"] = g.clientOf(b.term)
			g.e.enqueueQuestion("other", &extQuestion{input: &exthost.InputAskRequest{}, done: func() <-chan struct{} { return gone }})
		})
		for _, s := range strings.Fields(tt.keys) {
			g.step(s)
		}
		g.arrived()
		close(gone)
		g.eventually("問いの終わり", func() bool { return !g.asked() })
		g.step("~")
		if got, _, _ := g.state(); got != tt.want {
			t.Errorf("%s: 本文 = %q, want %q", tt.keys, got, tt.want)
		}
	}

	dir := writeFiles(t, map[string]string{"a.txt": "one\n"})
	g := startGap(t, Config{
		WorkDir: dir, Keymap: normalKeys("Q", ":r !touch started; while [ ! -e go ]; do sleep 0.01; done; echo new<CR>h"),
		KeymapActions: map[string]map[string]string{"normal": {"hl": "undo"}},
	}, "a.txt")
	g.keys("Q")
	waitFile(t, filepath.Join(dir, "started"))
	g.clk.add(2 * gapTimeout)
	g.keys("l")
	g.arrived()
	writeExternal(t, filepath.Join(dir, "go"), "")
	g.waitShell()
	if got, _, _ := g.state(); got != "one" {
		t.Errorf("右辺の h の後の l: 本文 = %q, want %q（hl の undo）", got, "one")
	}
}

// 途中のキーと列のキーを捨てる場面では、覚えた時間切れも残さず、後から本文を編集しない。
//
// req: FR-41
func TestKeyGapDiscarded(t *testing.T) {
	check := func(t *testing.T, g *gapHarness, want string) {
		t.Helper()
		g.step("~")
		if got := g.bufferText("a.txt"); got != want {
			t.Errorf("a.txt = %q, want %q", got, want)
		}
		g.e.do(func() {
			if g.e.viewOf(g.a).remap.pendingKeys() {
				t.Error("途中のキーが残った")
			}
		})
	}
	t.Run("窓が出なかった", func(t *testing.T) {
		dir := writeFiles(t, map[string]string{"a.txt": "one\n"})
		g := startGap(t, Config{WorkDir: dir, Extensions: helpFinderSpecs(t, helpFinderRefuse), Keymap: normalKeys("xq", "dd")}, "a.txt")
		g.e.do(func() { g.e.withdrawWindow = time.Minute })
		g.keys(":help 置換<CR>x")
		g.step("~")
		g.keys("q")
		g.eventually("E149", func() bool { return g.a.windowWait == nil && g.a.withdrawn != nil })
		check(t, g, "one")
		g.keys("<Esc>x")
		check(t, g, "ne")
	})
	t.Run("窓を待つ間に出た問い", func(t *testing.T) {
		g, gate := startGapWindow(t)
		g.keys(":help<CR>")
		g.eventually("窓の待ち", func() bool { return g.a.windowWait != nil })
		g.step("x")
		g.step("~")
		g.keys("q")
		g.arrived()
		gone := make(chan struct{})
		g.e.do(func() {
			g.e.enqueueQuestion("other", &extQuestion{input: &exthost.InputAskRequest{}, done: func() <-chan struct{} { return gone }})
			if q := g.e.activeChoice(); q == nil || q.text != "" {
				t.Errorf("問いの中身 = %+v", q)
			}
		})
		g.step("~")
		close(gone)
		gate.open("list")
		g.eventually("窓の入力", func() bool { s, ok := g.finderInput(g.a); return ok && s == "" })
		check(t, g, "one")
	})
	t.Run("client の終わり", func(t *testing.T) {
		dir := writeFiles(t, map[string]string{"a.txt": "one\n", "b.txt": "two\n"})
		g := startGap(t, Config{WorkDir: dir, Keymap: normalKeys("xq", "dd")}, "a.txt")
		b := g.attach(ClientInfo{ID: 2, Files: []string{filepath.Join(dir, "b.txt")}})
		b.keys("x")
		g.ran()
		gone := make(chan struct{})
		var cb *clientView
		g.e.do(func() {
			cb = g.clientOf(b.term)
			g.e.asker = g.a
			g.e.extClient["other"] = g.a
			g.e.enqueueQuestion("other", &extQuestion{input: &exthost.InputAskRequest{}, done: func() <-chan struct{} { return gone }})
		})
		g.e.do(func() { cb.keyLate = cb.keyGen }) // B のタイマーが、A の問いの間に時間切れになった
		b.term.closeInput()
		g.eventually("B の終わり", func() bool { return len(g.clients()) == 1 })
		close(gone)
		g.eventually("問いの終わり", func() bool { return !g.asked() })
		check(t, g, "one")
	})
}

// partPlace は、部品を出す場所である。
type partPlace string

const (
	inPane     partPlace = "ペイン"
	inMuxPopup partPlace = "端末多重化ソフトのポップアップ"
	inScreen   partPlace = "画面の中のポップアップ"
)

// openPart は、cfg のエディタに a.txt（本文は partText）を開いた client a を繋ぎ、偽の拡張機能の部品 what を kind の場所に出す。
// 部品と、部品とタブへキーを送る関数を返す。
func openPart(t *testing.T, kind partPlace, what string, cfg Config) (g *gapHarness, f *floatState, part, tab func(string)) {
	t.Helper()
	var calls muxCalls
	cfg.WorkDir, cfg.Extensions = writeFiles(t, map[string]string{"a.txt": partText + "\n"}), fakeSpecs(t)
	if kind != inScreen {
		calls.config(&cfg)
	}
	g = startGap(t, cfg)
	peer := g.attach(ClientInfo{ID: 2, Pane: "%9", Files: []string{filepath.Join(cfg.WorkDir, "a.txt")}})
	g.e.do(func() { g.a = g.clientOf(peer.term) })
	tab = peer.keys
	if kind == inPane {
		tab(":fake.pane " + what + "<CR>")
	} else {
		tab(":fake.popup " + what + "<CR>")
	}
	g.eventually("部品", func() bool {
		v := g.e.viewOf(g.a)
		if f = v.float; kind == inPane && len(v.panes) > 0 {
			f = v.panes[0]
		}
		return f != nil
	})
	if kind == inScreen {
		g.waitPopupOpened(f.id)
		return g, f, tab, tab
	}
	g.eventually("端末多重化ソフトへの頼み", func() bool { _, ok := calls.last(kind == inPane); return ok })
	if kind == inPane {
		g.waitPaneOpened(f.id)
	} else {
		g.waitPopupOpened(f.id)
	}
	comp := g.attachComponent(f.id, kind == inPane)
	g.eventually("部品の client", func() bool { return f.remote != nil })
	return g, f, comp.keys, tab
}

const partText = "one\ntwo\nthree"

// 部品で打った途中のキーは、割り当て（xq）の途中でも、完成した操作と長い登録（j と jl）のどちらかを待つものでも、打った部品で確定する。
// 部品が先に閉じるか、別の部品に替わるか、フォーカスを失えば捨て、元のタブを編集しない（#1122）。
//
// p: で始まるものは部品で、t: で始まるものはタブで打つキーで、ほかは gapHarness.step の手順か、部品に起こすことである。
//
// req: FR-41, FR-68, FR-115
func TestPendingKeyPlace(t *testing.T) {
	acts := map[string]func(e *Editor, f *floatState){
		"拡張機能が閉じる": func(e *Editor, f *floatState) { e.closeAnyFloat(f, false) },
		"利用者が閉じる":  func(e *Editor, f *floatState) { e.closeAnyFloat(f, true) },
		"置き換わる": func(e *Editor, _ *floatState) {
			e.openFloat(&floatState{floatContent: &floatContent{kind: floatText, bs: e.newPopupBuffer("別", "o1\no2", "", true)}, scratch: true, center: true, focused: true})
		},
		"フォーカスを失う": func(e *Editor, _ *floatState) { e.unfocusFloat() },
	}
	const cut = "ne\ntwo\nthree" // x
	for _, tt := range []struct {
		steps string
		kinds []partPlace // 空なら、すべての場所
		tab   string      // タブの本文。空なら変わらない
		line  int         // 部品のカーソルの行
	}{
		{steps: "p:j ~", line: 1},
		{steps: "p:j ~ p:j ~", line: 2},
		{steps: "p:x ~"},
		{steps: "p:x 拡張機能が閉じる ~"},
		{steps: "p:x 利用者が閉じる ~"},
		{steps: "p:x 置き換わる ~"},
		{steps: "p:x 拡張機能が閉じる t:q"}, // xq（dd）にしない
		{steps: "p:x 利用者が閉じる t:x ~", tab: cut},
		{steps: "p:x 拡張機能が閉じる p:j ~", kinds: []partPlace{inPane, inMuxPopup}}, // 閉じた部品から遅れて届いたキー
		{steps: "p:x フォーカスを失う ~", kinds: []partPlace{inMuxPopup, inScreen}},
		{steps: "p:x フォーカスを失う t:q", kinds: []partPlace{inMuxPopup, inScreen}},
		// ペインの部品とタブの間を移っても、続けて打ったものとして扱わない。
		{steps: "p:x t:q", kinds: []partPlace{inPane}},
		{steps: "p:x t:x ~", kinds: []partPlace{inPane}, tab: cut},
		{steps: "t:x p:j ~", kinds: []partPlace{inPane}, tab: cut, line: 1},
		{steps: "p:j t:x ~", kinds: []partPlace{inPane}, tab: cut, line: 1},
		{steps: "t:x p:q", kinds: []partPlace{inPane}, tab: cut},
		{steps: "t:d p:j t:d ~", kinds: []partPlace{inPane}, tab: "two\nthree", line: 1},
	} {
		if tt.kinds == nil {
			tt.kinds = []partPlace{inPane, inMuxPopup, inScreen}
		}
		if tt.tab == "" {
			tt.tab = partText
		}
		for _, kind := range tt.kinds {
			t.Run(string(kind)+"、"+tt.steps, func(t *testing.T) {
				t.Parallel()
				g, f, part, tab := openPart(t, kind, "list", Config{
					Keymap: normalKeys("xq", "dd"), KeymapActions: map[string]map[string]string{"normal": {"jl": "undo"}},
				})
				bs := f.bs
				for _, s := range strings.Fields(tt.steps) {
					act := acts[s]
					switch {
					case act != nil:
						g.ran()
						g.e.do(func() { g.e.withView(g.a, func() { act(g.e, f) }) })
					case strings.HasPrefix(s, "p:"):
						part(s[2:])
					case strings.HasPrefix(s, "t:"):
						tab(s[2:])
					default:
						g.step(s)
					}
					g.ran()
				}
				if got := g.bufferText("a.txt"); got != tt.tab {
					t.Errorf("タブ = %q, want %q", got, tt.tab)
				}
				g.e.do(func() {
					if n := bs.state.Cursor().Line; n != tt.line {
						t.Errorf("部品のカーソルの行 = %d, want %d", n, tt.line)
					}
				})
			})
		}
	}
}

// キーを文字として受けるファインダーの入力の行でも、途中のキーは入力の行で確定する。
//
// req: FR-41, FR-106
func TestPendingKeyInFinder(t *testing.T) {
	for _, kind := range []partPlace{inMuxPopup, inScreen} {
		for steps, want := range map[string]string{
			"j ~":   "f:j",
			"j ~ k": "f:jk",
			"j k":   "f:", // <Esc> になる
		} {
			t.Run(string(kind)+"、"+steps, func(t *testing.T) {
				t.Parallel()
				g, f, part, _ := openPart(t, kind, "finder", Config{Keymap: map[string]map[string]string{"insert": {"jk": "<Esc>"}}})
				for _, s := range strings.Fields(steps) {
					if s == "~" {
						g.step(s)
					} else {
						part(s)
					}
					g.ran()
				}
				g.e.do(func() {
					if got := f.bs.buf.Text(); got != want {
						t.Errorf("入力 = %q, want %q", got, want)
					}
				})
				if got := g.bufferText("a.txt"); got != partText {
					t.Errorf("タブ = %q", got)
				}
			})
		}
	}
}
