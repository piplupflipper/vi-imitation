package editor

import (
	"flag"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/internal/buffer"
	"github.com/piplupflipper/vi-imitation/internal/exthost"
	"github.com/piplupflipper/vi-imitation/internal/option"
)

// eventuallyHelpList は、ヘルプの語の一覧が、入力 query で絞った中身になり、最初の行の語が first になるまで待つ。
func (h *harness) eventuallyHelpList(query, first string) {
	h.t.Helper()
	h.eventually("ヘルプの語の一覧 "+query, func() bool {
		text, _, title, ok := finderOf(h.e)
		return ok && strings.HasPrefix(title, "ヘルプ ") && h.floatInLoop().bs.buf.Text() == query && strings.HasPrefix(text, first+" ")
	})
}

// previewText は、出しているプレビューの中身を返す。
func (h *harness) previewText() (text string) {
	h.e.do(func() {
		if f := h.floatInLoop(); f != nil && f.preview.bs != nil {
			text = f.preview.bs.buf.Text()
		}
	})
	return text
}

// 語を付けない :help と、説明が見つからない語の :help は、ヘルプの語の一覧を開く。選ぶと、その語の説明を開く。
// 説明のある語、割り当ての無いキー、候補の無い語では開かない。
//
// req: FR-461, FR-462
func TestHelpOpensList(t *testing.T) {
	h := start(t, Config{Extensions: []exthost.Spec{buildFinder(t)}})
	h.keys(":help<CR>")
	h.eventuallyHelpList("", ":write")
	h.eventually("先頭の語の説明", func() bool { return h.floatInLoop().preview.title == "ヘルプ: :write" })
	if text := h.previewText(); !strings.Contains(text, "バッファを書き出す") || !strings.Contains(text, "関連 ") {
		t.Errorf("preview of :write:\n%s", text)
	}

	h.keys("行を消す")
	h.eventuallyHelpList("行を消す", "dd")
	h.eventually("絞った語の説明", func() bool { return h.floatInLoop().preview.title == "ヘルプ: dd" })
	h.keys("<CR>")
	h.eventually(":help dd", func() bool { return h.floatInLoop() != nil && h.floatInLoop().title == "ヘルプ: dd" })
	h.keys("<Esc>")
	h.settle()

	for _, tt := range []struct{ word, first string }{{"置換", ":substitute"}, {"保存", ":write"}, {"元に戻す", "u"}, {"wrte", ":write"}} {
		h.keys(":h " + tt.word + "<CR>")
		h.eventuallyHelpList(tt.word, tt.first)
		h.keys("<Esc>")
		h.settle()
	}
	for _, tt := range []struct{ word, title, message string }{
		{"dd", "ヘルプ: dd", ""},
		{"長い行の折り返し", "ヘルプ: 長い行の折り返し", ""},
		{"目次", "ヘルプ: 目次", ""},
		{"zzzz", "", "E149: zzzz のヘルプがありません"},
		{"L", "", "E149: L のヘルプがありません（割り当てのあるキーの一覧に無いキーです）"},
	} {
		h.keys(":help " + tt.word + "<CR>")
		h.settle()
		var title, message string
		h.e.do(func() {
			if h.floatInLoop() != nil {
				title = h.floatInLoop().title
			}
			message = h.messageInLoop().Text
		})
		if title != tt.title || message != tt.message {
			t.Errorf(":help %s: %q, message %q", tt.word, title, message)
		}
		if title != "" {
			h.keys("<Esc>")
			h.settle()
		}
	}
}

// 一覧を開けないとき（ファインダーが起動できない。結果を待たない設定でも）は、語を付けない :help は知らせて目次を出し、
// 語を付けた :help は、一覧の無いときと同じく、文書の節か E149 を出す。
//
// req: FR-461
func TestHelpListFallback(t *testing.T) {
	broken := exthost.Spec{Manifest: ext.Manifest{
		ID: "finder", Command: "/bin/false", Activation: []ext.Activation{{On: ext.ActivationCommand, ID: finderHelpCommand}},
		Contributes: ext.Contributes{Commands: []ext.Contribution{{ID: finderHelpCommand}}},
	}}
	for name, timeout := range map[string]time.Duration{"待つ": time.Second, "待たない": 0} {
		t.Run(name, func(t *testing.T) {
			h := start(t, Config{Extensions: []exthost.Spec{broken}, SyncTimeout: durationPtr(timeout), StartSyncTimeout: 5 * time.Second})
			h.keys(":help<CR>")
			h.eventually("目次", func() bool { return h.floatInLoop() != nil && h.floatInLoop().title == "ヘルプ: 目次" })
			// 拡張機能が異常終了した知らせが後から届けば、そちらが出る。
			if msg := h.message(); !strings.Contains(msg, "目次を出しました") && !strings.Contains(msg, "異常終了しました") {
				t.Errorf("message = %q", msg)
			}
			h.keys("<Esc>:help 保存<CR>")
			h.eventually("節", func() bool {
				return h.floatInLoop() != nil && h.floatInLoop().title == "ヘルプ: 権限の足りないファイルの保存"
			})
			h.keys("<Esc>:help 置換<CR>")
			// 失敗が続いた拡張機能を無効にした知らせが後から届くと、いまのメッセージは上書きされるので、履歴で待つ（#850）。
			h.waitShown("E149: 置換 のヘルプがありません")
		})
	}
}

// 目次は、文書の 2 段目と 3 段目の見出しを並べ、どれも <CR> で節を開き、<C-o> で目次の同じ行へ戻れる。
//
// req: FR-461, FR-460
func TestHelpContents(t *testing.T) {
	h := start(t, Config{})
	h.e.do(func() {
		p, _ := h.e.here().helpPage("")
		if len(p.contents) < 80 {
			t.Errorf("contents = %d", len(p.contents))
		}
		for _, c := range p.contents {
			if to, ok := h.e.here().pageOf(c.item.ref); !ok || to.doc == nil || !c.item.ref.whole && to.title != c.item.text {
				t.Errorf("%s: %v %+v", c.item.text, ok, to)
			}
		}
		for _, width := range []int{20, 40, 76} {
			for i, l := range p.layout(width) {
				if n := len([]rune(l.text)); n > width {
					t.Errorf("幅 %d の %d 行目: %q", width, i, l.text)
				}
			}
		}
	})
	h.keys(":help<CR><Tab><Tab><Tab>")
	title, at, _ := h.helpAt()
	if title != "目次" || at.Line == 0 {
		t.Fatalf(":help<Tab><Tab><Tab>: %q %v", title, at)
	}
	h.keys("<CR>")
	if title, _, _ := h.helpAt(); title == "目次" || title == "" {
		t.Errorf("<CR>: %q", title)
	}
	h.keys("<C-o>")
	if title, c, _ := h.helpAt(); title != "目次" || c != at {
		t.Errorf("<C-o>: %q %v, want %v", title, c, at)
	}
}

// 一覧は、使い始めに要る語、残りのキー（:keys の用途の順）、Ex コマンド、設定、操作の ID の順に並べる。並びと別の言い方の表の語は、
// どれも一覧にある。
//
// req: FR-461
func TestHelpListOrder(t *testing.T) {
	h := start(t, Config{Extensions: standardManifests(t)})
	h.e.do(func() {
		var words, kinds []string
		for i, w := range h.e.helpWordList() {
			words = append(words, w.Word)
			if i >= len(helpFirstWords) && (len(kinds) == 0 || kinds[len(kinds)-1] != w.Kind) {
				kinds = append(kinds, w.Kind)
			}
		}
		for i, w := range helpFirstWords {
			if words[i] != h.e.helpTableWord(w) {
				t.Errorf("%d 番目の語 = %q, want %q", i, words[i], w)
			}
		}
		if got := strings.Join(kinds, " "); got != "key command option action operation section" {
			t.Errorf("種類の順 = %q", got)
		}
		for w := range helpKeywords {
			if !slices.Contains(words, h.e.helpTableWord(w)) {
				t.Errorf("別の言い方の表の %q が一覧に無い", w)
			}
		}
		if h, j := slices.Index(words, "h"), slices.Index(words, "{回数}"); h < 0 || j < h {
			t.Errorf("h = %d, {回数} = %d", h, j)
		}
	})
}

// 目的を日本語で打つと、目当ての語が上の 3 つに出る。
//
// req: FR-461
func TestHelpPurposes(t *testing.T) {
	h := start(t, Config{Extensions: standardManifests(t)})
	h.e.do(func() {
		ws := h.e.helpWordList()
		for query, want := range map[string]string{
			"行を消す": "dd", "行を削除": "dd", "行をコピー": "yy", "コピー": "yy", "貼り付け": "p", "単語を消す": "diw", "文字を消す": "x",
			"保存": ":write", "終了": ":quit", "タブを閉じる": ":quit", "保存して閉じる": ":wq", "ファイルを開く": ":edit", "ファイルを探す": "<Space>ff",
			"置換": ":substitute", "検索": "/", "次の検索結果": "n", "検索の色を消す": ":nohlsearch", "全体を検索": "<Space>fg",
			"元に戻す": "u", "取り消す": "u", "やり直す": "<C-r>", "もう一度": ".",
			"折り返し": "lineWrap.enabled", "行番号": "lineNumber.show", "配色": "colorscheme", "インデント": ">",
			"定義へ移る": "<C-]>", "使っている場所": "<Space>lr", "名前を変える": "<Space>ln", "整形": "gq", "コメント": "gcc", "エラーの一覧": "<Space>le",
			"全選択": "<Space>a", "先頭へ移動": "gg", "行の最後": "$", "次のタブ": "<Tab>", "前の場所に戻る": "<C-o>", "画面を分割": ":tab.split",
			"括弧で囲む": "sa", "大文字": "gU", "キーの割り当て": ":keys", "ブレークポイント": "<Space>db", "差分": "<Space>gd", "マクロ": "q",
			// 動詞の活用
			"保存する": ":write", "保存したい": ":write", "保存する方法": ":write", "削除する": "dd", "コピーする": "yy", "コピーしたい": "yy",
			"貼り付ける": "p", "貼り付けたい": "p", "置換する": ":substitute", "終了する": ":quit", "終わりたい": ":quit", "選択する": "v",
			"分割する": ":tab.split", "行を消したい": "dd", "行を消すには": "dd", "元に戻したい": "u", "検索したい": "/", "閉じたい": ":quit",
			// ひらがなと、表記の揺れ
			"もどす": "u", "もとに戻す": "u", "ほぞん": ":write", "けす": "dd", "貼りつけ": "p", "張り付け": "p", "さがす": "/", "1 行消す": "dd",
			// ほかの言い方
			"繰り返し": ".", "行の結合": "J", "コメント解除": "gcc", "消去": "dd", "行を複製": "yy", "強制終了": ":quit", "すべて置換": ":substitute",
			"文字列を検索": "/", "リロード": ":edit", "再読み込み": ":edit", "定義元": "<C-]>", "関数を探す": "<Space>ls", "ステップ実行": "<Space>dn",
			"次のファイル": "<Tab>", "挿入モード": "i", "ファイルを検索": "<Space>ff", "空行": "o",
			// 英語。大文字と小文字は区別しない
			"save": ":write", "Save": ":write", "exit": ":quit", "close": ":quit", "copy": "yy", "Copy": "yy", "paste": "p", "cut": "dd",
			"replace": ":substitute", "undo": "u", "Undo": "u", "redo": "<C-r>", "search": "/", "find": "/",
			// 全体では一致しない文
			"マクロを使いたい": "q", "タブを移動": ":tabmove", "使っている場所を探す": "<Space>lr", "閉じ方": ":quit", "最後の行へ行く": "G",
			// 文書の節
			"言語サーバー": "言語を足し、言語サーバーを mise で入れる",
			// 抜けるキーは、操作の表に無い
			"ノーマルモードに戻る": "<Esc>", "入力をやめる": "<Esc>", "選択をやめる": "<Esc>", "挿入モードを抜ける": "<Esc>",
			// 動詞が決め手になる文と、やり方を尋ねる文
			"変更を取り消す": "u", "変更を元に戻す": "u", "操作を取り消す": "u", "タブを増やす": ":tab.new", "マウスを使いたい": "mouse.enabled",
			"保存の方法": ":write", "保存の仕方": ":write", "保存するには": ":write", "置換の方法": ":substitute", "削除の方法": "dd",
			// 助詞の「へ」と「に」
			"定義に移動": "<C-]>", "定義へ移動": "<C-]>", "エラーに移動": "<Space>lj", "変更箇所に移動": "]c",
			// 打ち消し
			"保存しない": ":quit", "折り返さない": "lineWrap.enabled",
			// 止める、切り替える
			"折り返しをやめる": "lineWrap.enabled", "折り返しを切る": "lineWrap.enabled", "折り返しをオフにする": "lineWrap.enabled",
			"デバッグを終了": "<Space>dt", "デバッグを止める": "<Space>dt", "補完を止める": "completion.enabled", "補完を無効にする": "completion.enabled",
			"マクロを止める": "q", "検索を解除": ":nohlsearch", "行番号を切り替える": "lineNumber.show",
			"変数の中身を見る": "<Space>du", "変数の値を見る": "<Space>dh", "式を評価する": "<Space>dh", "ウォッチ式に足す": "<Space>dw",
			// 折りたたみ。「開く」と「閉じる」だけでは、ファイルとタブの操作に着く
			"折りたたむ": "zc", "たたむ": "zc", "畳む": "zc", "関数を閉じる": "zc", "折りたたみを開く": "zo", "全部開く": "zR",
			"開く": ":edit", "閉じる": ":quit",
			// 基本の移動
			"前の行へ": "k", "次の行へ": "j", "コマンドの履歴": "コマンドラインと検索の入力の履歴",
		} {
			var top []string
			for _, m := range ext.MatchHelpWords(ws, query) {
				if top = append(top, ws[m.Index].Word); len(top) == 3 {
					break
				}
			}
			if !slices.Contains(top, want) {
				t.Errorf("%s: %q, want %q", query, top, want)
			}
		}
		// 節は、その名前で絞れば一覧に残るが、打つ前の一覧とほかの語の後ろに置く。
		for query, section := range map[string]string{"デバッグ": "DAP によるデバッグ", "履歴": "コマンドラインと検索の入力の履歴"} {
			ms := ext.MatchHelpWords(ws, query)
			i := slices.IndexFunc(ms, func(m ext.HelpWordMatch) bool { return ws[m.Index].Word == section })
			if i < 0 || ws[ms[0].Index].Kind == ext.HelpKindSection {
				t.Errorf("%s: %s は %d 番目で、先頭は %s", query, section, i, ws[ms[0].Index].Word)
			}
		}
		// 大文字のキーは、その大文字を打つと、小文字のキーより先に出る。
		for _, key := range []string{"Y", "D", "U", "y"} {
			if ms := ext.MatchHelpWords(ws, key); ws[ms[0].Index].Word != key {
				t.Errorf("%s: 先頭が %s", key, ws[ms[0].Index].Word)
			}
		}
	})
}

var updateHelpQueries = flag.Bool("update", false, "testdata/helpqueries.txt の先頭の候補を書き直す")

// 目的の語ごとの先頭の候補は、testdata/helpqueries.txt の表のとおりである。言い方の表や絞り込みの規則を直したときに、
// 直した語のほかの語の先頭が替わったことを、差分で見られるようにする。
//
// req: FR-461
func TestHelpQueries(t *testing.T) {
	const path = "testdata/helpqueries.txt"
	table, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	h := start(t, Config{Extensions: standardManifests(t)})
	var ws []ext.ListHelpWord
	h.e.do(func() { ws = h.e.helpWordList() })
	lines := strings.Split(strings.TrimSuffix(string(table), "\n"), "\n")
	seen := map[string]bool{}
	for i, l := range lines {
		if l == "" || strings.HasPrefix(l, "#") {
			continue
		}
		query, want, _ := strings.Cut(l, "\t")
		if seen[query] {
			t.Errorf("%s が 2 回ある", query)
		}
		seen[query] = true
		got := "-"
		if ms := ext.MatchHelpWords(ws, query); len(ms) > 0 {
			got = ws[ms[0].Index].Word
		}
		if got != want && !*updateHelpQueries {
			t.Errorf("%s: 先頭が %s, want %s", query, got, want)
		}
		lines[i] = query + "\t" + got
	}
	if *updateHelpQueries {
		if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil { //nolint:gosec // 書く先は定数のパスである
			t.Fatal(err)
		}
	}
}

// :help {語} は、節の名前と拡張機能の名前では節を、コマンドの名前の初めの部分では説明を直に開き、節の名前や本文の一部に含まれるだけの
// 語では一覧を開く。文書に `…` でそのまま書いてある語と、候補の無い語は、文書の中を探す。
//
// req: FR-461
func TestWantsHelpList(t *testing.T) {
	h := start(t, Config{Extensions: standardManifests(t)})
	h.e.do(func() {
		for word, want := range map[string]bool{
			"": true, "言語サーバー": true, "close": true, "find": true, "保存する": true, "Undo": true, "デバッグ": true, "copy": true, "設定": true,
			"ruff": false, ":history": false, ".git": false, "<Esc>": false,
			"配色": false, "長い行の折り返し": false, "lsp": false, "LSP": false, "git": false, "dap": false, "finder": false,
			"U": false, "u": false, "dd": false, "reg": false, "wrap": false, "目次": false, "registers.historySize": false, "L": false, "zzzz": false,
		} {
			if got := h.e.here().wantsHelpList(word); got != want {
				t.Errorf("%q: %v, want %v", word, got, want)
			}
		}
	})
}

// 設定の keymap が割り当てたキーは、一覧でも、実際に効く操作の説明と別の言い方で出る。打っても効かないキーには、その言い方では着かず、
// 説明で当たったときは、効かないことが説明に出る。
//
// req: FR-461
func TestHelpListRemapped(t *testing.T) {
	h := start(t, Config{
		Keymap: map[string]map[string]string{"normal": {"u": "dd", "s": "xi", ",w": ":w<CR>", "c": `"_c`}},
		KeymapActions: map[string]map[string]string{
			"normal": {"U": "undo", "X": "delete"},
			"visual": {",D": "delete-lines", ",o": "visual-swap"},
		},
	})
	h.e.do(func() {
		ws := h.e.helpWordList()
		got := map[string]ext.ListHelpWord{}
		for _, w := range ws {
			got[w.Word] = w
		}
		for word, want := range map[string]string{
			"u":  "→ dd（n、設定）。選択を小文字にする（v）",
			"U":  "アンドゥ（n、設定）。選択を大文字にする（v）",
			"X":  "消す（n、設定）",
			"XX": "行を消す（n、設定）",
			",w": "→ :w<CR>（n、設定）",
			"dd": "行を消す（n）",
			"c":  "消して入力する（nv）",
			",D": "選んだ行を消す（v、設定）",
			// 設定の s はノーマルモードだけなので、ビジュアルモードの sa は効く。sdb は、ノーマルモードだけの操作である。
			"sa":  "対象を {文字} で囲む（sa{対象}{文字}）（v）",
			"sdb": "最も近い囲みを消す（n）（設定の keymap が優先で、効かない）",
		} {
			if got[word].Description != want || got[word].Kind != ext.HelpKindKey {
				t.Errorf("%s = %+v, want %q", word, got[word], want)
			}
			if p, ok := h.e.here().listedHelpPage(word); !ok || len(p.entries) == 0 {
				t.Errorf("%s: 説明が無い", word)
			}
		}
		for query, want := range map[string]string{
			"元に戻す": "U", "括弧で囲む": "sa", "行を切り取る": "dd XX", "切り取り": "d X", "書き換える": "c cc ciw ci( ci\"",
			// D と o の言い方は、ノーマルモードの操作のものなので、ビジュアルモードの操作を割り当てたキーには付けない。
			"行末まで削除": "D", "新しい行": "o",
		} {
			var words []string
			for _, m := range ext.MatchHelpWords(ws, query) {
				words = append(words, ws[m.Index].Word)
			}
			if s := strings.Join(words, " "); s != want {
				t.Errorf("%s: %q, want %q", query, s, want)
			}
		}
	})
}

// 一覧のプレビューは、行が指す種類の説明を先頭に出す。選んで開いた説明と、そこから移って <C-o> で戻った説明も同じ並びである。
// :help で引いたときの並び（キー、設定、コマンド、操作）は変えない。
//
// req: FR-462
func TestListedHelpPage(t *testing.T) {
	h := start(t, Config{Extensions: standardManifests(t)})
	h.e.do(func() {
		for _, w := range h.e.helpWordList() {
			p, ok := h.e.here().listedHelpPage(w.Word)
			if !ok {
				t.Errorf("%s: 説明が無い", w.Word)
				continue
			}
			if w.Kind == ext.HelpKindSection {
				if p.doc == nil || p.title != w.Word {
					t.Errorf("%s: 節でなく %q が開く", w.Word, p.title)
				}
				continue
			}
			// キーの説明は、モードごとの説明を 。 でつないだものなので、画面の先頭の説明を含むことを見る。
			if desc := helpPlain(p.entries[0].desc); !strings.Contains(w.Description, desc) && w.Kind != ext.HelpKindKey {
				t.Errorf("%s: 一覧の説明 %q, 先頭の説明 %q", w.Word, w.Description, desc)
			}
		}
		if err := h.e.here().openListedHelp("undo", nil); err != nil {
			t.Fatal(err)
		}
	})
	first := func() string { return strings.SplitN(h.text(), "\n", 2)[0] }
	listed := first()
	if !strings.HasPrefix(listed, "undo ") || !strings.HasSuffix(listed, "操作の ID（操作）") {
		t.Errorf("一覧で選んだ undo の先頭 = %q", listed)
	}
	h.keys(":help dd<CR><C-o>")
	h.settle()
	if got := first(); got != listed {
		t.Errorf("<C-o> で戻った undo の先頭 = %q", got)
	}
	h.keys(":help undo<CR>")
	h.settle()
	if got := first(); strings.HasSuffix(got, "操作の ID（操作）") {
		t.Errorf(":help undo の先頭 = %q", got)
	}
}

// ヘルプの語のプレビューは、欄の幅に合わせて折り返し、端末の幅が変われば作り直す。本体に無い語では理由を出す。
//
// req: FR-462
func TestHelpPreview(t *testing.T) {
	h, ft := startPreview(t, t.TempDir(), 200, 30, nil)
	f := openPreviewFloat(h, ext.ViewFinder, []ext.ViewItem{
		{ID: "0", Label: "dd", Preview: &ext.ViewPreview{Help: "dd"}},
		{ID: "1", Label: "wrap", Preview: &ext.ViewPreview{Help: "lineWrap.enabled"}},
		{ID: "2", Label: "no", Preview: &ext.ViewPreview{Help: "nothing.here"}},
	})
	widest := func() (n int) {
		for l := range strings.Lines(h.previewText()) {
			n = max(n, len([]rune(l)))
		}
		return n
	}
	n := fireLast(h, ft, 0) + 1
	h.eventually("dd の説明", func() bool { return f.preview.title == "ヘルプ: dd" })
	if text := h.previewText(); !strings.Contains(text, "行を消す") {
		t.Errorf("preview of dd:\n%s", text)
	}
	h.eventually("説明の色", func() bool { return f.preview.bs.decoView != nil })

	h.e.do(func() { f.list.state.SetCursor(buffer.Position{Line: 1}) })
	n = fireLast(h, ft, n) + 1
	h.eventually("設定の説明", func() bool { return f.preview.title == "ヘルプ: lineWrap.enabled" })
	wide := widest()
	h.e.do(func() {
		d, _ := option.Lookup(option.PreviewWidthPercent)
		if err := h.e.options.Set(d, option.IntValue(30)); err != nil {
			t.Fatal(err)
		}
	})
	n = fireLast(h, ft, n) + 1
	h.eventually("狭い欄の説明", func() bool { return !f.preview.loading && strings.HasSuffix(f.preview.key, "#52") })
	if narrow := widest(); narrow >= wide || narrow > 52 {
		t.Errorf("幅 = %d（前は %d）", narrow, wide)
	}

	h.e.do(func() { f.list.state.SetCursor(buffer.Position{Line: 2}) })
	fireLast(h, ft, n)
	h.eventually("無い語", func() bool { return strings.Contains(f.preview.note, "nothing.here") })
}

// マクロの中の :help は、記録のときと同じく一覧を開き、続くキーを一覧の入力に渡し、選んだ語の説明を開いてから先へ進む。
//
// req: FR-461, FR-19
func TestHelpListInMacro(t *testing.T) {
	h := start(t, Config{Extensions: []exthost.Spec{buildFinder(t)}})
	h.keys("qa:help<CR>")
	h.eventuallyHelpList("", ":write")
	h.keys("元に戻す")
	h.eventuallyHelpList("元に戻す", "u")
	h.keys("<CR>")
	h.eventually(":help u", func() bool { return h.floatInLoop() != nil && h.floatInLoop().title == "ヘルプ: u" })
	h.keys("<Esc>ix<Esc>q")
	h.settle()
	h.keys("@a")
	h.settle()
	h.eventually("再生の後", func() bool { return h.floatInLoop() == nil && h.cur().buf.Text() == "xx" })
}

// 一覧の 1 件ごとのプレビューの中身（説明を引き、欄の幅の行にする）を作る時間。
func BenchmarkHelpPreview(b *testing.B) {
	e, err := New(newFakeTerm(), Config{})
	if err != nil {
		b.Fatal(err)
	}
	ws := e.helpWordList()
	for i := 0; b.Loop(); i++ {
		e.here().helpPreview(ws[i%len(ws)].Word, 106)
	}
}
