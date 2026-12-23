package editor

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/piplupflipper/vi-imitation/docs"
	"github.com/piplupflipper/vi-imitation/internal/buffer"
	"github.com/piplupflipper/vi-imitation/internal/exthost"
	"github.com/piplupflipper/vi-imitation/internal/ui"
)

// standardManifests は、標準の拡張機能の宣言を、起動しない（何もせずに終わる）拡張機能として返す。
func standardManifests(t *testing.T) []exthost.Spec {
	t.Helper()
	paths, err := filepath.Glob("../../cmd/*/manifest.json")
	if err != nil || len(paths) == 0 {
		t.Fatalf("manifests = %v, %v", paths, err)
	}
	specs := make([]exthost.Spec, len(paths))
	for i, p := range paths {
		data, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		m := &specs[i].Manifest
		if err := json.Unmarshal(data, m); err != nil {
			t.Fatalf("%s: %v", p, err)
		}
		m.Command, m.Activation = "/bin/true", nil
	}
	return specs
}

// pageText は、画面 p を幅 width の行にして、改行でつないだものを返す。
func pageText(p *helpPage, width int) string {
	text, _ := helpBuffer(p.layout(width))
	return text
}

// ヘルプの語の一覧のどの語も、説明の画面を作れる。1 行の説明は空でなく、行は幅に収まり、開ける語と節は、どれも開ける。
//
// req: FR-459, FR-460
func TestHelpPages(t *testing.T) {
	h := start(t, Config{Extensions: standardManifests(t)})
	h.e.do(func() {
		words := h.e.listHelpWords()
		if len(words) < 500 {
			t.Errorf("help words = %d", len(words))
		}
		for _, w := range words {
			p, ok := h.e.helpPage(w.Word)
			if !ok || len(p.entries) == 0 {
				t.Errorf("%s: 説明の画面が無い（%+v）", w.Word, p)
				continue
			}
			if w.Description == "" {
				t.Errorf("%s: 一覧の説明が空である", w.Word)
			}
			for _, en := range p.entries {
				if d := helpPlain(en.desc); d == "" || d == en.name || d == "本体のコマンド" || d == "設定の項目" || en.kind == "" {
					t.Errorf("%s: %s の説明 = %q（%q）", w.Word, en.name, d, en.kind)
				}
			}
			for _, width := range []int{36, 56, 76} {
				for i, l := range p.layout(width) {
					if n := ui.StringWidth(l.text, 8); n > width {
						t.Errorf("%s: 幅 %d の %d 行目が %d 列ある: %q", w.Word, width, i, n, l.text)
					}
					for _, k := range l.links {
						ref := k.ref
						if k.md != nil {
							var notice string
							if ref, notice = h.e.resolveHelpLink(usagePath, *k.md); notice != "" && k.md.Kind == ui.MarkdownLinkHeading {
								t.Errorf("%s: リンク %q: %s", w.Word, k.md.Target, notice)
							}
						}
						if to, ok := h.e.pageOf(ref); (k.md == nil || ref != helpRef{}) && (!ok || ref.word != "" && len(to.entries) == 0) {
							t.Errorf("%s: %q（%+v）を開けない", w.Word, l.text[k.start:k.end], ref)
						}
					}
				}
			}
		}
	})
}

// よく使う語の説明の画面。60 列の端末の、ポップアップの本文の幅（56 列）で固定する。
//
// req: FR-459, FR-456
func TestHelpPageText(t *testing.T) {
	h := start(t, Config{Extensions: standardManifests(t)})
	rule := "\n\n" + strings.Repeat("─", 56) + "\n\n"
	for word, want := range map[string]string{
		"dd": `
dd                                      キー（ノーマル）
行を消す

使い方     3dd のように回数を付けると、その行数が対象
関連       d  c  y  p  P  D  X  :delete
詳しく     レジスターと履歴`,
		"ciw": `
ciw                         キーの組み合わせ（ノーマル）
消して入力する。対象は iw（単語）

組み合わせ c   消して入力する
           iw  単語
関連       diw  yiw  guiw
詳しく     レジスターと履歴`,
		"u": `
u                                       キー（ノーマル）
アンドゥ

操作の ID  undo
関連       U  .  q  @
詳しく     アンドゥの履歴とカーソルの位置を残す` + rule + `u                                     キー（ビジュアル）
選択を小文字にする

別のキー   gu
操作の ID  lowercase
関連       U  gU  g~`,
		"A": `
A                           キー（ノーマル、ビジュアル）
行の末尾から入力する（ビジュアルモードでは選んだ行ごと）

操作の ID  append-line-end
関連       a  i  I  o  O
詳しく     選んだ行にまとめて入力する`,
		":w": `
:write                                          コマンド
バッファを書き出す

補足       :w ファイル は別のファイルへ書く
           :w! は既にあるファイルへも書く
           範囲はバッファの全体（:%w）だけを書ける
省略形     :w
関連       :wq  :xit  :wall  :buffer.saveWithoutFormat
詳しく     権限の足りないファイルの保存`,
		"lineWrap.enabled": `
lineWrap.enabled              設定（真偽、エディタ全体）
長い行を本文の幅で折り返して描くか

今の値     false
既定値     false
使い方     :option.toggle lineWrap.enabled で切り替える
           :set wrap、:set nowrap
設定の例   "lineWrap": { "enabled": true }
補足       既定は false（折り返さずに横にスクロールす
           る。Vim と Neovim の既定は折り返す）
           同梱の config.example.jsonc は true にしてい
           る
関連       lineWrap.wordBreak
詳しく     長い行の折り返し`,
		"undo": `
undo                                  設定の名前の始まり
undo. で始まる設定

設定       undo.persist  ファイルのアンドゥの履歴を、保
                         存するときに残し、次に開いたと
                         きに読み戻すか` + rule + `undo                                   操作の ID（操作）
アンドゥ

キー       u
使い方     設定の keymap.normal に書いて、好きなキーに割
           り当てる
設定の例   "<F5>": { "action": "undo" }
モード     normal
関連       U  .  q  @
詳しく     アンドゥの履歴とカーソルの位置を残す
           操作の ID`,
	} {
		h.e.do(func() {
			p, ok := h.e.helpPage(word)
			if !ok {
				t.Errorf("%s: 説明が無い", word)
				return
			}
			if got := strings.TrimRight(pageText(p, 56), "\n"); got != want[1:] {
				t.Errorf(":help %s:\n%s\nwant:\n%s", word, got, want[1:])
			}
		})
	}
}

// 設定が割り当てたキーは、実際に効く方を先に出し、効かない方にそのことを書く。右辺がキーの列の設定と、操作の ID の設定の両方で確かめる。
//
// req: FR-459
func TestHelpPageOverridden(t *testing.T) {
	h := start(t, Config{
		Keymap:        map[string]map[string]string{"normal": {"c": "x", "<Leader>w": ":w<CR>", "s": "cl"}},
		KeymapActions: map[string]map[string]string{"normal": {"yy": "undo"}, "visual": {"u": "yank"}},
	})
	const dead = "効かない"
	for _, tt := range []struct {
		word string
		// want は、説明ごとの 1 行の説明と、効かないことを書いてあるかである。
		want []string
	}{
		{"c", []string{"x と打つのと同じ", "消して入力する " + dead}},
		// ciw は、c の展開が先に効くので打てない。
		{"ciw", []string{"消して入力する。対象は iw（単語） " + dead}},
		{"diw", []string{"消す。対象は iw（単語）"}},
		{"yy", []string{"アンドゥ", "行をヤンクする " + dead}},
		{"yiw", []string{"ヤンクする。対象は iw（単語）"}},
		{"<leader>w", []string{":w<CR> と打つのと同じ"}},
		{"sa", []string{"対象を {文字} で囲む（sa{対象}{文字}） " + dead}},
		{"u", []string{"アンドゥ", "ヤンクする", "選択を小文字にする " + dead}},
	} {
		h.e.do(func() {
			var got []string
			for _, en := range h.e.helpEntries(tt.word) {
				if en.name == ":substitute" || strings.HasPrefix(en.name, ":") {
					continue
				}
				d := helpPlain(en.desc)
				if strings.Contains(en.warning, dead) {
					d += " " + dead
				}
				got = append(got, d)
			}
			if strings.Join(got, "\n") != strings.Join(tt.want, "\n") {
				t.Errorf(":help %s = %q, want %q", tt.word, got, tt.want)
			}
		})
	}
}

// 設定の今の値は、説明を作るたびに読む。バッファごとの設定では、ヘルプを開いたタブの値である。
//
// req: FR-459
func TestHelpPageOptionValue(t *testing.T) {
	dir := writeFiles(t, map[string]string{"a.go": "package a\n"})
	h := start(t, Config{WorkDir: dir}, "a.go")
	for _, tt := range []struct{ keys, want string }{
		{":help lineWrap.enabled<CR>", "今の値     false\n既定値     false\n"},
		{":option.toggle lineWrap.enabled<CR>:help lineWrap.enabled<CR>", "今の値     true\n既定値     false\n"},
		{":help filetype<CR>", "今の値     go\n"},
		{":help tab.width<CR>", "範囲       1 から 9999\n"},
	} {
		h.keys(tt.keys)
		h.settle()
		if got := h.text(); !strings.Contains(got, tt.want) {
			t.Errorf("%s lacks %q (message %q):\n%s", tt.keys, tt.want, h.message(), got)
		}
	}
}

// docs/usage.md の節の印（help-words）の語は、どれもヘルプの語か拡張機能の ID で、綴りを誤ると落ちる。
// 説明の表の中の見出しへのリンクは、どれも「詳しく」の節として引ける。
func TestHelpWordMarks(t *testing.T) {
	h := start(t, Config{Extensions: standardManifests(t)})
	h.e.do(func() {
		s := h.e.helpSource()
		if n := strings.Count(docs.Usage, helpWordsMark); n == 0 || len(s.marks) < n {
			t.Errorf("marks = %d, words = %d", n, len(s.marks))
		}
		ids := map[string]bool{">>": true, "<<": true}
		for _, x := range h.e.cfg.Extensions {
			ids[x.Manifest.ID] = true
		}
		words := h.e.listHelpWords()
		for m := range s.marks {
			prefix, wild := strings.CutSuffix(m, "*")
			ok := ids[m] || !wild && len(h.e.helpEntries(m)) > 0
			for _, w := range words {
				ok = ok || wild && strings.HasPrefix(w.Word, prefix)
			}
			if !ok {
				t.Errorf("節の印の語 %q は、ヘルプの語でない", m)
			}
		}
		for _, rows := range []map[string]helpRow{s.commandRows, s.optionRows, s.settingRows} {
			for name, r := range rows {
				for _, m := range mdLink.FindAllStringSubmatch(r.text, -1) {
					if strings.HasPrefix(m[2], "#") && len(s.sections("["+m[1]+"]("+m[2]+")")) == 0 {
						t.Errorf("%s の説明のリンク %s の節が無い", name, m[0])
					}
				}
			}
		}
	})
}

// 文書の中で ` で囲んだ語と、節の名前は、語の一覧に無くても引ける。
func TestHelpFallback(t *testing.T) {
	h := start(t, Config{Extensions: standardManifests(t)})
	h.e.do(func() {
		d := h.e.helpSource().usage
		for i, p := range d.parsed {
			for _, w := range p.spans {
				if _, ok := h.e.helpPage(w); !ok && w != "" {
					t.Errorf("%d 行目の %q を引けない", i+1, w)
				}
			}
		}
		for i := range d.headings {
			if p, ok := h.e.helpPage(d.title(i)); !ok || p.doc != nil && !strings.Contains(p.title, d.title(i)) {
				t.Errorf("節 %q を引けない（%+v）", d.title(i), p)
			}
		}
		if p, ok := h.e.helpPage("zzzz"); ok {
			t.Errorf("zzzz = %+v", p)
		}
	})
}

// helpAt は、ヘルプの窓の見出し、カーソル、窓の番号を返す。
func (h *harness) helpAt() (title string, c buffer.Position, id uint64) {
	h.settle()
	h.e.do(func() {
		if f := h.e.float; f != nil && f.help != nil {
			title, c, id = strings.TrimPrefix(f.title, "ヘルプ: "), f.bs.state.Cursor(), f.id
		}
	})
	return title, c, id
}

// ヘルプの中では、<CR> と <C-]> でカーソルの下の語とリンクを開き、<C-o> と <C-i> でカーソルの位置ごと行き来し、<Tab> と <S-Tab> で
// 次と前のリンクへ移る。どれも同じ窓の中身を差し替え、閉じた後のジャンプリストを変えない。
//
// req: FR-460
func TestHelpNavigation(t *testing.T) {
	dir := writeFiles(t, map[string]string{"a.txt": "one\ntwo\nthree\n"})
	h := start(t, Config{WorkDir: dir}, "a.txt")
	h.keys("Ggg")
	h.settle()
	jumps := func() (s string) {
		h.e.do(func() { s = h.e.jumpListText() })
		return s
	}
	before := jumps()
	h.keys(":help dd<CR>")
	_, _, id := h.helpAt()
	at := func(line, col int) buffer.Position { return buffer.Position{Line: line, Byte: col} }
	// 欄の名前は、列の幅は同じ 11 でも、バイトの数が違う。
	related, more := len("関連       "), len("詳しく     ")
	for _, tt := range []struct {
		keys, title string
		cursor      buffer.Position
	}{
		{"<Tab>", "dd", at(4, related)},
		{"<Tab><Tab>", "dd", at(4, related+6)},
		{"<S-Tab>", "dd", at(4, related+3)},
		{"<S-Tab><S-Tab>", "dd", at(5, more)}, // 先頭の前は、最後のリンク
		{"<Tab>", "dd", at(4, related)},
		{"<CR>", "d", at(0, 0)},
		{"<C-o>", "dd", at(4, related)},
		{"<C-i>", "d", at(0, 0)},
		{"<C-i>", "d", at(0, 0)}, // 次は無い
		{"<C-o>", "dd", at(4, related)},
		{"<S-Tab><C-]>", "レジスターと履歴", at(0, 0)},
		// 開いているヘルプの上の :help も、前に見ていたところとして残る。新しいところを開いたら、<C-i> の先は捨てる。
		{":help u<CR>", "u", at(0, 0)},
		{"<C-i>", "u", at(0, 0)},
		{"<C-o>", "レジスターと履歴", at(0, 0)},
		{"<C-o>", "dd", at(5, more)},
		{"<C-o>", "dd", at(5, more)}, // 前は無い
		{"0<CR>", "dd", at(5, 0)},    // リンクの無いところ
		{":help zzzz<CR>", "dd", at(5, 0)},
	} {
		h.keys(tt.keys)
		title, c, now := h.helpAt()
		if title != tt.title || c != tt.cursor || now != id {
			t.Fatalf("%s: %q %v (window %d), want %q %v (window %d); message %q\n%s", tt.keys, title, c, now, tt.title, tt.cursor, id, h.message(), h.text())
		}
	}
	h.keys("q")
	h.settle()
	if got := jumps(); got != before {
		t.Errorf("jumps after the help = %q, want %q", got, before)
	}
	h.keys("x")
	h.settle()
	if got := h.text(); got != "ne\ntwo\nthree" {
		t.Errorf("text after the help = %q", got)
	}
}

// 節の中のリンクは、同じ文書の見出し、埋め込んだほかの文書を開く。埋め込んでいない文書と URL は、場所をメッセージの行に出す。
// 節の中の ` で囲んだ語は、ヘルプの語なら説明を開く。
//
// req: FR-460
func TestHelpDocumentLinks(t *testing.T) {
	h := start(t, Config{})
	for _, tt := range []struct{ page, find, title, msg string }{
		{"設定ファイルの項目", "/操作の ID<CR>", "操作の ID", ""},
		{"本体に埋め込んだ文書（--docs）", "/debugging.md<CR>", "デバッグの案内", ""},
		{"打つたびの検索", "/differences<CR>", "", "本体に埋め込んでいない文書です。リポジトリの docs/vim-differences.md にあります"},
		{".editorconfig", "/EditorConfig<CR>", "", "https://editorconfig.org/ は、ヘルプの中では開けません"},
		{"字下げとタブの幅", "/tab.width<CR>", "tab.width", ""},
	} {
		h.keys(":help " + tt.page + "<CR>" + tt.find)
		start, _, _ := h.helpAt()
		h.keys("<CR>")
		title, _, _ := h.helpAt()
		if tt.title == "" {
			tt.title = start
		}
		if title != tt.title || !strings.HasPrefix(h.message(), tt.msg) {
			t.Errorf("%s: %q, message %q, want %q, %q", tt.page, title, h.message(), tt.title, tt.msg)
		}
	}
	// 折り返したリンクは、1 つのリンクとして <Tab> で飛ばす。
	md := "あ[" + strings.Repeat("長い文字列", 10) + "](#x)い[b](#y)"
	d := newHelpDoc("x.md", md)
	lines := (&helpPage{doc: d, to: 1}).layout(40)
	if stops := helpStops(lines); len(stops) != 2 || len(lines) < 3 {
		t.Errorf("stops = %v in %d lines", stops, len(lines))
	}
}

// :tabopen でタブへ広げたヘルプはふつうのバッファで、ヘルプの中の移動のキーは効かない（<CR> は次の行、<Tab> は次のタブへ移る）。
func TestHelpTabopen(t *testing.T) {
	dir := writeFiles(t, map[string]string{"a.txt": "one\n"})
	h := start(t, Config{WorkDir: dir}, "a.txt")
	h.keys(":help dd<CR><Tab>:tabopen<CR><CR>")
	h.settle()
	if got := h.text(); !strings.HasPrefix(got, "dd ") {
		t.Errorf("<CR> in the help tab: %q", got)
	}
	h.keys("<Tab>")
	h.settle()
	if got := h.text(); got != "one" {
		t.Errorf("<Tab> in the help tab: %q", got)
	}
}

// 端末多重化ソフトのポップアップの部品の client が描くヘルプは、その画面の幅で折り返し、開き直さずに中身を差し替える。
// 幅が替わっても、カーソルは同じリンクに残る。
//
// req: FR-460, FR-89
func TestHelpComponent(t *testing.T) {
	var calls muxCalls
	cfg := Config{}
	calls.config(&cfg)
	h := start(t, cfg)
	peer := h.attach(ClientInfo{ID: 2, Pane: "%9"})
	peer.keys(":help lineWrap.enabled<CR>")
	h.eventually("OpenPopup", func() bool { _, ok := calls.last(false); return ok })
	call, _ := calls.last(false)
	help := func() *helpState { return h.e.viewOf(h.clientOf(peer.term)).float.help }
	peer.keys("<S-Tab>")
	h.settle()
	comp := h.attachComponent(call.view, false)
	comp.waitScreen("ヘルプ: lineWrap.enabled")
	comp.waitScreen("<CR> 開く")
	h.eventually("部品の client の幅", func() bool { return help().width == helpMaxWidth })
	comp.keys("<CR>")
	comp.waitScreen("ヘルプ: 長い行の折り返し")
	comp.keys("<C-o>")
	comp.waitScreen("ヘルプ: lineWrap.enabled")
	h.settle()
	calls.mu.Lock()
	n := len(calls.popups)
	calls.mu.Unlock()
	if n != 1 || len(comp.term.exits()) != 0 {
		t.Errorf("popups opened = %d, exits = %v", n, comp.term.exits())
	}
	comp.keys("q")
	h.eventually("閉じる", func() bool { return h.e.viewOf(h.clientOf(peer.term)).float == nil })
}

// 端末の幅が変わると、ヘルプは新しい幅で折り返し直す。カーソルは、節では同じ内容の行に、語の説明では同じリンクに残る。
//
// req: FR-460
func TestHelpResize(t *testing.T) {
	h := start(t, Config{})
	resize := func(width int) {
		h.e.do(func() {
			h.e.setSize(width, 20)
			h.e.syncHelp()
		})
	}
	h.keys(":help 長い行の折り返し<CR>/構文の色<CR>")
	h.settle()
	for _, w := range []int{60, 100, 40} {
		resize(w)
		if got := h.cursorLine(); !strings.HasPrefix(got, "構文の色") {
			t.Errorf("width %d: cursor line %q", w, got)
		}
	}
	// 離れている間に幅が変わっても、節では同じ内容の行へ戻る。
	h.keys(":help dd<CR>")
	h.settle()
	resize(100)
	h.keys("<C-o>")
	h.settle()
	if got := h.cursorLine(); !strings.HasPrefix(got, "構文の色") {
		t.Errorf("<C-o> after a resize: cursor line %q", got)
	}
	h.keys(":help dd<CR><S-Tab><S-Tab>")
	h.settle()
	for _, w := range []int{40, 100} {
		resize(w)
		h.e.do(func() {
			f := h.e.float
			c := f.bs.state.Cursor()
			if k, ok := f.help.lines[c.Line].linkAt(c.Byte); !ok || k.ref.word != ":delete" {
				t.Errorf("width %d: cursor %v on %+v", w, c, k)
			}
		})
	}
}

// マクロの記録と再生でも、ヘルプの中の移動は打ったときと同じに働く。
//
// req: FR-460, FR-05
func TestHelpNavigationInMacro(t *testing.T) {
	h := start(t, Config{})
	h.keys("qa:help dd<CR><Tab><CR>:help u<CR><C-o>q")
	if title, _, _ := h.helpAt(); title != "d" {
		t.Fatalf("recording: %q (message %q)", title, h.message())
	}
	h.keys("<Esc>@a")
	if title, _, _ := h.helpAt(); title != "d" {
		t.Errorf("@a: %q (message %q)", title, h.message())
	}
}

// 説明の文は、括弧と ` の外の 。 で分け、見出しへの案内だけの括弧を除く。
func TestHelpSentences(t *testing.T) {
	got := helpSentences("`a。b` を出すか（[節](#節)）。既定は `x`（はい。Vim と同じ）。[他](#他)を見る。")
	want := []string{"`a。b` を出すか", "既定は `x`（はい。Vim と同じ）", "[他](#他)を見る"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("helpSentences = %q, want %q", got, want)
	}
}

// 1 語の説明と行を作る時間（一覧のプレビューは、カーソルの移動のたびに作る。FR-462）。
func BenchmarkHelpPage(b *testing.B) {
	e, err := New(newFakeTerm(), Config{})
	if err != nil {
		b.Fatal(err)
	}
	e.helpSource()
	words := []string{"dd", "ciw", ":w", "lineWrap.enabled", "undo", "<Space>l"}
	for i := 0; b.Loop(); i++ {
		p, _ := e.helpPage(words[i%len(words)])
		p.layout(76)
	}
}
