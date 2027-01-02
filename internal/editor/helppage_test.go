package editor

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/piplupflipper/vi-imitation/docs"
	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/internal/buffer"
	"github.com/piplupflipper/vi-imitation/internal/command"
	"github.com/piplupflipper/vi-imitation/internal/exthost"
	"github.com/piplupflipper/vi-imitation/internal/input"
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
			if w.Kind == ext.HelpKindSection {
				continue // 語の説明でなく節を開く（TestListedHelpPage）
			}
			p, ok := h.e.here().helpPage(w.Word)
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
						if to, ok := h.e.here().pageOf(ref); (k.md == nil || ref != helpRef{}) && (!ok || ref.word != "" && len(to.entries) == 0) {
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
関連       U  .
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
		"<C-a>": `
<C-a>                                   キー（ノーマル）
カーソルか右側の数値か日付を増やす（true と false などの
語は次の語にする）

補足       対象を 1（5<C-a> なら 5）だけ増やす
           続けて打つか . で、同じ対象をさらに増やす
           ビジュアルモードでは、選んだ各行の最初の対象
           を同じ量だけ増やす
操作の ID  increment-at-cursor
関連       <C-x>
詳しく     数値、日付、語の増減` + rule + `<C-a>                                 キー（ビジュアル）
選んだ各行の最初の数値か日付を増やす（true と false など
の語は次の語にする）

補足       対象を 1（5<C-a> なら 5）だけ増やす
           続けて打つか . で、同じ対象をさらに増やす
           ビジュアルモードでは、選んだ各行の最初の対象
           を同じ量だけ増やす
操作の ID  increment-lines
関連       <C-x>  g<C-a>  g<C-x>
詳しく     数値、日付、語の増減`,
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
関連       U  .
詳しく     アンドゥの履歴とカーソルの位置を残す
           操作の ID`,
	} {
		h.e.do(func() {
			p, ok := h.e.here().helpPage(word)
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

// ノーマルモードとビジュアルモードで種類の違う操作（debug.evaluate と debug.watch）の ID は、ヘルプの語の一覧に 1 つだけ並び、
// 説明の画面に両方のモードを出す。
//
// req: FR-456
func TestHelpOperationModes(t *testing.T) {
	h := start(t, Config{Extensions: standardManifests(t)})
	h.e.do(func() {
		for _, word := range []string{"debug.evaluate", "debug.watch"} {
			n := 0
			for _, w := range h.e.helpWordList() {
				if w.Word == word {
					n++
				}
			}
			if n != 1 {
				t.Errorf("%s が一覧に %d 件ある", word, n)
			}
			p, ok := h.e.here().helpPage(word)
			if !ok {
				t.Errorf("%s: 説明が無い", word)
				continue
			}
			if text := pageText(p, 56); strings.Count(text, "操作の ID（") != 1 || !strings.Contains(text, "normal、visual") {
				t.Errorf(":help %s:\n%s", word, text)
			}
		}
	})
}

// 設定が割り当てたキーは、設定の側を先に出し、元の説明に、設定が優先することを書く。右辺がキーの列の設定と、操作の ID の設定の両方で確かめる。
//
// req: FR-459
func TestHelpPageOverridden(t *testing.T) {
	h := start(t, Config{
		Keymap:        map[string]map[string]string{"normal": {"c": "x", "<Leader>w": ":w<CR>", "s": "cl"}},
		KeymapActions: map[string]map[string]string{"normal": {"yy": "undo"}, "visual": {"u": "yank"}},
	})
	const dead = "設定の keymap が優先"
	for _, tt := range []struct {
		word string
		// want は、説明ごとの 1 行の説明と、設定が優先することを書いてあるかである。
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
			for _, en := range h.e.here().helpEntries(tt.word) {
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

// fieldText は、説明 h の欄 label の中身を、記号を外して 1 行につないだものを返す。欄が無ければ空である。
func fieldText(h helpEntry, label string) string {
	var out []string
	for _, f := range h.fields {
		if f.label == label {
			for _, t := range f.text {
				out = append(out, helpPlain(t))
			}
			for _, it := range f.items {
				out = append(out, it.text)
			}
		}
	}
	return strings.Join(out, " ")
}

// キーの補足と「詳しく」は、キーの表記でなく、実際に効く操作のものである。設定が別の操作を割り当てたキーに、元の操作の補足を付けない。
// 同じ操作を割り当て直したキーと、別のキーに割り当てた操作には、その操作の補足を付ける。効かなくなった既定の側には、元の補足を付ける。
//
// req: FR-459
func TestHelpKeyNotes(t *testing.T) {
	const (
		down, up   = "その数の見た目の行だけ下へ", "その数の見た目の行だけ上へ"
		obtain     = "カーソルの差分を、相手の内容で置き換える"
		hover, def = "識別子の説明をポップアップで出す", "定義へ移動する"
		diffs      = "2 つのファイルを見比べる"
	)
	action := func(lhs, id string) Config {
		return Config{KeymapActions: map[string]map[string]string{"normal": {lhs: id}}}
	}
	for _, tt := range []struct {
		name, word string
		cfg        Config
		// live と dead は、効く説明（設定）と、効かなくなった既定の説明の補足が含む文である。空なら、補足が無い。
		live, dead string
		// more は、効く説明の「詳しく」に並んではいけない節である。
		more string
	}{
		{"逆の操作", "gj", action("gj", "display-up"), up, down, ""},
		{"同じ操作", "gj", action("gj", "display-down"), down, down, ""},
		{"別のキー", "X", action("X", "display-down"), down, "", ""},
		{"キーの列", "gj", Config{Keymap: map[string]map[string]string{"normal": {"gj": "x"}}}, "", down, "長い行の折り返し"},
		{"do に操作", "do", action("do", "undo"), "", obtain, diffs},
		{"do にキーの列", "do", Config{Keymap: map[string]map[string]string{"normal": {"do": "x"}}}, "", obtain, diffs},
		{"K に操作", "K", action("K", "definition"), def, hover, ""},
		{"既定のまま", "gj", Config{}, down, "", ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			h := start(t, tt.cfg)
			h.e.do(func() {
				es := slices.DeleteFunc(h.e.here().helpEntries(tt.word), func(en helpEntry) bool { return !strings.HasPrefix(en.kind, "キー（") })
				check := func(what string, en helpEntry, want string) {
					if got := fieldText(en, "補足"); want == "" && got != "" || !strings.Contains(got, want) {
						t.Errorf("%s（%s）の補足 = %q, want %q", what, en.desc, got, want)
					}
				}
				check("効く説明", es[0], tt.live)
				if es[0].warning != "" {
					t.Errorf("効く説明に知らせがある: %q", es[0].warning)
				}
				if got := fieldText(es[0], "詳しく"); tt.more != "" && strings.Contains(got, tt.more) {
					t.Errorf("効く説明の「詳しく」 = %q", got)
				}
				last := es[len(es)-1]
				if tt.dead != "" {
					check("既定の説明", last, tt.dead)
					// 同じ操作の割り当て直しでは、打つと元と同じ操作になるので、効かないと書かず、設定を通ることを書く。
					same := tt.live == tt.dead
					via := slices.ContainsFunc(es, func(en helpEntry) bool {
						return fieldText(en, "設定") == "keymap の "+tt.word+" を通って、この操作になる"
					})
					if same && (last.warning != "" || !via) || !same && (!strings.HasSuffix(last.warning, "設定の keymap が優先") || via) {
						t.Errorf("既定の説明の知らせ = %q、設定を通る説明 = %v", last.warning, via)
					}
				}
			})
		})
	}
}

// 表を引く前に読むキー（q、@、.、"、do、dp、回数、<Esc>）を設定が割り当てたら、既定の説明に、設定が優先することを、優先するモードだけ書く。
// 効くかは、実際に打って確かめる。キーの一覧（:keys）の印も同じになる。
//
// req: FR-459, FR-90
func TestHelpParserKeysOverridden(t *testing.T) {
	keys := func(mode, lhs, rhs string) Config {
		return Config{Keymap: map[string]map[string]string{mode: {lhs: rhs}}}
	}
	action := func(lhs, id string) Config {
		return Config{KeymapActions: map[string]map[string]string{"normal": {lhs: id}}}
	}
	const n, v = input.MapNormal, input.MapVisual
	for _, tt := range []struct {
		name string
		cfg  Config
		// word は引く語、dead は、既定の働きが効かないモードである。
		word string
		dead input.MapMode
		// typed を打った後のテキストが want になる。既定の働きが効くかどうかで変わる列にする。
		typed, want string
	}{
		{"q", keys("normal", "q", "x"), "q", n, "q", "bc def"},
		{"q は設定なしで効く", Config{}, "q", 0, "qaxq@a", "c def"},
		{"qa だけ", keys("normal", "qa", "x"), "q", 0, "qbxq@b", "c def"},
		{"@", keys("normal", "@", "x"), "@", n, "@", "bc def"},
		{".", keys("normal", ".", "dw"), ".", n, "x.", "def"},
		{`" をノーマルモードで`, keys("normal", `"`, "x"), `"`, n, `"`, "bc def"},
		{`" をノーマルモードで、ビジュアルモードは効く`, keys("normal", `"`, "x"), `"`, n, `v"_d`, "bc def"},
		{`" をビジュアルモードで`, keys("visual", `"`, "d"), `"`, v, `v"`, "bc def"},
		{`" をビジュアルモードで、ノーマルモードは効く`, keys("visual", `"`, "d"), `"`, v, `"_x`, "bc def"},
		{"do", keys("normal", "do", "x"), "do", n, "do", "bc def"},
		{"do の設定で dp は効く", keys("normal", "do", "x"), "dp", 0, "dp", "abc def"},
		{"dp", keys("normal", "dp", "x"), "dp", n, "dp", "bc def"},
		{"d の設定で do", keys("normal", "d", "x"), "do", n, "d", "bc def"},
		{"do に操作", action("do", "delete-char"), "do", n, "do", "bc def"},
		{"d に別の操作", action("d", "delete-char"), "dp", n, "d", "bc def"},
		{"d に同じ操作", action("d", "delete"), "do", 0, "do", "abc def"},
		{"別のキーに delete", action("X", "delete"), "do", 0, "do", "abc def"},
		{"1 だけ", keys("normal", "1", "x"), "2", 0, "2x", "c def"},
		{"<Esc> は設定なしで効く", Config{}, "<Esc>", 0, "iy<Esc>vl<Esc>x", "ybc def"},
		{"<Esc> をインサートモードで", keys("insert", "<Esc>", "y"), "<Esc>", input.MapInsert, "i<Esc>", "yabc def"},
		{"<Esc> をビジュアルモードで", keys("visual", "<Esc>", "d"), "<Esc>", v, "v<Esc>", "bc def"},
		{"jk に <Esc>", keys("insert", "jk", "<Esc>"), "<Esc>", 0, "iy<Esc>x", "abc def"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			dir := writeFiles(t, map[string]string{"a.txt": "abc def\n"})
			tt.cfg.WorkDir = dir
			h := start(t, tt.cfg, "a.txt")
			h.keys(tt.typed)
			h.settle()
			if got := h.text(); got != tt.want {
				t.Errorf("%s を打った後 = %q, want %q（message %q）", tt.typed, got, tt.want, h.message())
			}
			h.e.do(func() {
				var row keyRow
				for _, r := range h.e.keyRows("", nil) {
					if len(r.Keys) == 0 && (helpArgCut(r.Label) == tt.word || r.Label == "{回数}" && tt.word == "2") {
						row = r
					}
				}
				if row.Label == "" || row.Overridden != tt.dead {
					t.Errorf("一覧の行 = %+v, want overridden %v", row, tt.dead)
				}
				want := ""
				switch {
				case tt.dead != 0 && tt.dead == row.Modes:
					want = "設定の keymap が優先"
				case tt.dead != 0:
					want = modeLetters(tt.dead) + " では設定の keymap が優先"
				}
				i := slices.IndexFunc(h.e.here().helpEntries(tt.word), func(en helpEntry) bool { return en.desc == row.Description })
				if i < 0 {
					t.Fatalf(":help %s に既定の説明が無い", tt.word)
				}
				if got := h.e.here().helpEntries(tt.word)[i].warning; got != want {
					t.Errorf(":help %s の知らせ = %q, want %q", tt.word, got, want)
				}
			})
		})
	}
}

// 設定の右辺が、元の操作に何かを足した列か、同じ働きの別の書き方なら、打つと元の説明のとおりにも動く。「効かない」とは書かず、
// キーの一覧の印と同じ文にする（PR #780 の 3 回目のレビューの必須 1）。右辺が空の項目は「何もしない」と出す（同じく推奨 1）。
//
// req: FR-459, FR-90
func TestHelpOverriddenNote(t *testing.T) {
	h := start(t, Config{Keymap: map[string]map[string]string{
		"normal": {"Y": "y$", "D": "d$", "n": "nzz", "c": "x", "q": ""},
		"visual": {">": ">gv"},
	}})
	const all = "設定の keymap が優先"
	for _, tt := range []struct {
		word string
		// user は設定の側、builtin は元の側の 1 行の説明、note は元の側の知らせである。
		user, builtin, note string
	}{
		{"Y", "y$ と打つのと同じ", "行の末尾までヤンクする（y$）", all},
		{"D", "d$ と打つのと同じ", "行の末尾まで消す（d$）", all},
		{"n", "nzz と打つのと同じ", "直前の検索を同じ向きに繰り返す", "n では" + all},
		{">", ">gv と打つのと同じ", "選んだ行を右へずらす（選択は残す）", all},
		{"ciw", "", "消して入力する。対象は iw（単語）", all},
		{"q", "何もしない", "マクロの記録を始める（記録中の q で終える）", all},
	} {
		h.e.do(func() {
			p, ok := h.e.here().helpPage(tt.word)
			if !ok {
				t.Fatalf(":help %s が無い", tt.word)
			}
			text := pageText(p, 76)
			if strings.Contains(text, "効かない") {
				t.Errorf(":help %s に「効かない」がある:\n%s", tt.word, text)
			}
			lines := strings.Split(text, "\n")
			for i := range lines {
				lines[i] = strings.TrimSpace(lines[i])
			}
			user, builtin := slices.Index(lines, tt.user), slices.Index(lines, tt.builtin)
			if tt.user != "" && (user < 0 || user > builtin) || builtin < 0 || lines[builtin+1] != tt.note {
				t.Errorf(":help %s, want %q、%q、%q:\n%s", tt.word, tt.user, tt.builtin, tt.note, text)
			}
			if tt.user == "" {
				return // 組み合わせのキーは、一覧に行が無い
			}
			var listed []string
			for _, r := range h.e.keyRows("", nil) {
				if r.Label == tt.word || len(r.Keys) == 0 && helpArgCut(r.Label) == tt.word {
					listed = append(listed, r.describe())
				}
			}
			if !slices.Contains(listed, tt.builtin+"（"+tt.note+"）") {
				t.Errorf(":keys の %s = %q に、%q の印が無い", tt.word, listed, tt.note)
			}
			if tt.word == "q" && !slices.Contains(listed, "何もしない") {
				t.Errorf(":keys の q = %q", listed)
			}
		})
	}
}

// 設定が手前のキーを割り当てていても、打つと元と同じ操作になるキーには、設定が優先すると書かない（PR #780 の再レビューの必須 1）。
// 設定のある本体と無い本体で同じキーを打ち、結果が同じかどうかが、ヘルプとキーの一覧の判定と一致することを確かめる。
//
// req: FR-459, FR-90
func TestHelpKeyEffects(t *testing.T) {
	keys := func(lhs, rhs string) Config {
		return Config{Keymap: map[string]map[string]string{"normal": {lhs: rhs}}}
	}
	visual := func(lhs, rhs string) Config {
		return Config{Keymap: map[string]map[string]string{"visual": {lhs: rhs}}}
	}
	action := func(lhs, id string) Config {
		return Config{KeymapActions: map[string]map[string]string{"normal": {lhs: id}}}
	}
	const n, v = input.MapNormal, input.MapVisual
	type result struct {
		text, message string
		cursor        buffer.Position
		mode          command.Mode
	}
	typed := func(t *testing.T, cfg Config, ks string) (*harness, result) {
		cfg.WorkDir = writeFiles(t, map[string]string{"a.txt": "abc def ghi\nsecond line\nthird line\n"})
		h := start(t, cfg, "a.txt")
		h.keys("w" + ks)
		h.settle()
		r := result{text: h.text(), message: h.message()}
		h.e.do(func() { r.cursor, r.mode = h.cur().state.Cursor(), h.cur().state.Mode() })
		return h, r
	}
	for _, tt := range []struct {
		name string
		cfg  Config
		word string
		// typed は打つ列、mode は打つモード、works は、元と同じ操作になるかである。
		typed string
		mode  input.MapMode
		works bool
		// via は、「設定」の欄の初めである。空なら、設定の項目を通らない。
		via string
	}{
		{`d を "_d に`, keys("d", `"_d`), "dd", "dd", n, true, `keymap の d（"_d と打つのと同じ）`},
		{`d を "_d に`, keys("d", `"_d`), "diw", "diw", n, true, `keymap の d（"_d と打つのと同じ）`},
		{`d を "_d に`, keys("d", `"_d`), "dw", "dw", n, true, `keymap の d（"_d と打つのと同じ）`},
		{`d を "_d に`, keys("d", `"_d`), "dfg", "dfg", n, true, `keymap の d（"_d と打つのと同じ）`},
		{`d を "_d に`, keys("d", `"_d`), "d", "d$", n, true, `ノーマルモードでは、keymap の d（"_d と打つのと同じ）`},
		{`d を "_d に`, keys("d", `"_d`), "do", "do", n, true, `keymap の d（"_d と打つのと同じ）`},
		{`d を "_d に`, keys("d", `"_d`), "dp", "dp", n, true, `keymap の d（"_d と打つのと同じ）`},
		{`c を "_c に`, keys("c", `"_c`), "cc", "cc", n, true, `keymap の c（"_c と打つのと同じ）`},
		{`c を "_c に`, keys("c", `"_c`), "ciw", "ciw", n, true, `keymap の c（"_c と打つのと同じ）`},
		{`x を "_x に`, keys("x", `"_x`), "x", "x", n, true, `keymap の x（"_x と打つのと同じ）`},
		{`dd を "_dd に`, keys("dd", `"_dd`), "dd", "dd", n, true, `keymap の dd（"_dd と打つのと同じ）`},
		{`dd を "_dd に`, keys("dd", `"_dd`), "dw", "dw", n, true, ""},
		{"s を s に", keys("s", "s"), "sa", `saiw"`, n, true, "ノーマルモードでは、keymap の s（s と打つのと同じ）"},
		{`ビジュアルモードの d を "_d に`, visual("d", `"_d`), "d", "vld", v, true, `ビジュアルモードでは、keymap の d（"_d と打つのと同じ）`},
		{"d に同じ操作", action("d", "delete"), "dd", "dd", n, true, "keymap の d を通って"},
		{"s に操作", action("s", "undo"), "sa", `saiw"`, n, true, ""},

		{"d を x に", keys("d", "x"), "dd", "dd", n, false, ""},
		{"d を x に", keys("d", "x"), "do", "do", n, false, ""},
		{`d を "_dd に`, keys("d", `"_dd`), "dd", "dd", n, false, ""},
		{`d を "_dd に`, keys("d", `"_dd`), "diw", "diw", n, false, ""},
		{"c を d に", keys("c", "d"), "cc", "cc", n, false, ""},
		{"c を d に", keys("c", "d"), "ciw", "ciw", n, false, ""},
		{"s を cl に", keys("s", "cl"), "sa", `saiw"`, n, false, ""},
		{"d に別の操作", action("d", "undo"), "dd", "dd", n, false, ""},
		{"d に別の操作", action("d", "undo"), "diw", "diw", n, false, ""},
		{"ビジュアルモードの d を y に", visual("d", "y"), "d", "vld", v, false, ""},
	} {
		t.Run(tt.name+"/"+tt.word, func(t *testing.T) {
			_, want := typed(t, Config{}, tt.typed)
			h, got := typed(t, tt.cfg, tt.typed)
			if same := got == want; same != tt.works {
				t.Errorf("%s を打った結果 = %+v、設定なしでは %+v、同じになるはず = %v", tt.typed, got, want, tt.works)
			}
			h.e.do(func() {
				listed := false
				for _, r := range h.e.keyRows("", nil) {
					if r.Label != tt.word || r.Source != sourceBuiltin || r.Modes&tt.mode == 0 {
						continue
					}
					listed = true
					if works := r.Overridden&tt.mode == 0; works != tt.works {
						t.Errorf("一覧の行 %q、効くはず = %v", r.describe(), tt.works)
					}
					if got := len(r.Via) > 0; got != (tt.via != "") {
						t.Errorf("一覧の行 %q、設定を通るはず = %v", r.describe(), tt.via != "")
					}
				}
				entries := slices.DeleteFunc(h.e.here().helpEntries(tt.word), func(en helpEntry) bool {
					return !strings.HasPrefix(en.kind, "キー") || strings.Contains(fieldText(en, "出どころ"), "設定の keymap") ||
						listed && !strings.Contains(en.kind, modeNames(tt.mode, false))
				})
				if len(entries) != 1 {
					t.Fatalf(":help %s の既定の説明 = %+v", tt.word, entries)
				}
				if works := entries[0].warning == ""; works != tt.works {
					t.Errorf(":help %s の知らせ = %q、効くはず = %v", tt.word, entries[0].warning, tt.works)
				}
				if got := fieldText(entries[0], "設定"); !strings.HasPrefix(got, tt.via) || (got == "") != (tt.via == "") {
					t.Errorf(":help %s の「設定」 = %q, want %q", tt.word, got, tt.via)
				}
			})
		})
	}
}

// docs/usage.md の「Ex コマンドの一覧」の 1 行は、1 つの働きだけを書く。向きや働きの違うコマンドを 1 行にまとめると、
// どちらを引いても同じ説明が出て、その語が何かが分からない。
//
// req: FR-459
func TestHelpCommandRows(t *testing.T) {
	h := start(t, Config{Extensions: standardManifests(t)})
	// synonyms は、働きが同じで、1 行にまとめてよいコマンドの組である。
	synonyms := map[string]bool{"bNext bprevious": true, "buffers ls": true, "stop suspend": true, "wqall xall": true}
	h.e.do(func() {
		s := h.e.helpSource()
		shared := map[string][]string{}
		for _, c := range s.commands {
			row, ok := s.commandRows[":"+c.Name]
			if !ok {
				row, ok = s.commandRows[":"+c.Short]
			}
			if ok {
				shared[row.cell] = append(shared[row.cell], c.Name)
			}
		}
		for cell, names := range shared {
			slices.Sort(names)
			if len(names) > 1 && !synonyms[strings.Join(names, " ")] {
				t.Errorf("表の行 %q を、%v が共有している", cell, names)
			}
		}
		for word, want := range map[string]string{
			":bnext":     "番号の順に次のバッファのタブへ移る",
			":bprevious": "番号の順に前のバッファのタブへ移る",
			":bN":        "番号の順に前のバッファのタブへ移る",
			":global":    ":[範囲]g/パターン/コマンド で、パターンに一致する行ごとにコマンドを実行する",
			":vglobal":   ":[範囲]v/パターン/コマンド で、パターンに一致しない行ごとにコマンドを実行する",
			":write":     "バッファを書き出す",
			":w":         "バッファを書き出す",
		} {
			if es := h.e.here().helpEntries(word); len(es) != 1 || helpPlain(es[0].desc) != want {
				t.Errorf(":help %s = %+v, want %q", word, es, want)
			}
		}
	})
}

// 「関連」は、綴りの一部や一覧の並びが近いだけの語を出さない。候補の無い語には欄を出さない。
func TestHelpRelated(t *testing.T) {
	h := start(t, Config{Extensions: standardManifests(t)})
	h.e.do(func() {
		for word, want := range map[string]string{
			"S": "c C", "gU": "gUU gu g~", "G": "gg", "}": "{", "gj": "gk", "gk": "gj", "<Space>lS": "<Space>ls",
			"<Space>la": "", ":": "/", "%": "", "r": "", "dd": "d c y p P D X :delete", ">": "<", "w": "W b e",
			"u": "U .", "<C-o>": "<C-i> <C-^> :jumps", "an": "in aa ia",
		} {
			if got := fieldText(h.e.here().helpEntries(word)[0], "関連"); got != want {
				t.Errorf(":help %s の関連 = %q, want %q", word, got, want)
			}
		}
	})
}

// キーとしてしか読めない語は、登録が無ければ、文書の無関係な記号へ着地させずに E149 にする。2 文字以上の語は、今までどおり文書からも引く。
// < のキーは、画面では <lt> でなく < と出す。
func TestHelpKeyWords(t *testing.T) {
	h := start(t, Config{Extensions: standardManifests(t)})
	for _, tt := range []struct{ word, title string }{
		{"L", ""},
		{"H", ""},
		{"M", ""},
		{"R", ""},
		{"<leader>zz", ""},
		{"<A-F9>", ""},
		// 操作の表に無いが、決まった場面で働くキー。
		{"<C-@>", "インサートモードの補完"},
		{"<C-g>", "打つたびの検索"},
		{"<c-T>", "打つたびの検索"},
		{"<C-h>", "操作の ID"},
		{"lsp", "LSP"},
		{"git", "標準の拡張機能"},
		{"dap", "dap"},
		{"3", "{回数}"},
		{"<", "<"},
		{"<lt>", "<"},
		{"<Esc>", "<Esc>"},
		{"<esc>", "<Esc>"},
	} {
		h.e.do(func() {
			err := h.e.here().openHelp(tt.word)
			if tt.title == "" {
				if want := "E149: " + tt.word + " のヘルプがありません（割り当てのあるキーの一覧に無いキーです）"; err == nil || err.Error() != want {
					t.Errorf(":help %s: %v, want %q", tt.word, err, want)
				}
				return
			}
			if err != nil || h.floatInLoop().title != "ヘルプ: "+tt.title {
				t.Errorf(":help %s: %v, title %q, want %q", tt.word, err, h.floatInLoop().title, tt.title)
			}
		})
	}
	h.e.do(func() {
		// 働きのあるキーと、キーとは読めない 1 文字には、「無いキー」と書かない。
		// gt は、割り当てが無いのに、文書の注記へ着くと、割り当てがあるように読める（PR #780 の 3 回目のレビューの推奨 2）。
		for _, w := range []string{"<C-c>", "式", "あ", "gt", "gT"} {
			if err := h.e.here().openHelp(w); err == nil || err.Error() != "E149: "+w+" のヘルプがありません" {
				t.Errorf(":help %s: %v", w, err)
			}
		}
		// 節の中の、キーを書いた行にカーソルを置く。
		if err := h.e.here().openHelp("<C-g>"); err != nil {
			t.Fatal(err)
		}
		if l := h.cur().buf.Line(h.cur().state.Cursor().Line); !strings.Contains(l, "<C-g>") {
			t.Errorf(":help <C-g> の行 = %q", l)
		}
		p, _ := h.e.here().helpPage("<")
		if text := pageText(p, 76); strings.Contains(text, "<lt>") || !strings.HasPrefix(text, "<  ") {
			t.Errorf(":help <:\n%s", text)
		}
	})
}

// 窓の下の案内は、幅に収まるだけ出し、閉じるキーを最後まで残す。
func TestHelpFooter(t *testing.T) {
	for width, want := range map[int]string{
		76: " <CR> 開く  <Tab> 次のリンク  <C-o> 戻る  q 閉じる ",
		51: " <CR> 開く  <Tab> 次のリンク  <C-o> 戻る  q 閉じる ",
		50: " <CR> 開く  <C-o> 戻る  q 閉じる ",
		33: " <CR> 開く  <C-o> 戻る  q 閉じる ",
		32: " <C-o> 戻る  q 閉じる ",
		22: " <C-o> 戻る  q 閉じる ",
		21: " q 閉じる ",
		5:  " q 閉じる ",
	} {
		if got := helpFooter(width); got != want {
			t.Errorf("helpFooter(%d) = %q (%d 列), want %q", width, got, ui.StringWidth(got, 8), want)
		}
	}
}

// 節の印の綴りを誤ると、印として読まれずに「詳しく」が黙って消えるので、似た綴りのコメントがどれも印として読めることを確かめる。
func TestHelpWordMarkSpelling(t *testing.T) {
	like := regexp.MustCompile(`(?i)<!--.*help.?words?`)
	ok := regexp.MustCompile(`^` + regexp.QuoteMeta(helpWordsMark) + `\S.* -->$`)
	n := 0
	fence := false
	for i, l := range strings.Split(docs.Usage(), "\n") {
		if strings.HasPrefix(l, "```") {
			fence = !fence
		}
		if fence || !like.MatchString(l) {
			continue
		}
		n++
		if !ok.MatchString(l) {
			t.Errorf("%d 行目の印 %q は %q の形でない", i+1, l, helpWordsMark+"語 -->")
		}
	}
	if n == 0 {
		t.Error("印が 1 つも無い")
	}
	for _, bad := range []string{"<!-- help-word: dd -->", "<!--help-words: dd -->", "<!-- help_words: dd -->", "<!-- help-words:dd -->", "<!-- help-words: dd-->", "  <!-- help-words: dd -->"} {
		if !like.MatchString(bad) || ok.MatchString(bad) {
			t.Errorf("誤った印 %q に気づかない", bad)
		}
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
		if n := strings.Count(docs.Usage(), helpWordsMark); n == 0 || len(s.marks) < n {
			t.Errorf("marks = %d, words = %d", n, len(s.marks))
		}
		ids := map[string]bool{">>": true, "<<": true}
		for _, x := range h.e.cfg.Extensions {
			ids[x.Manifest.ID] = true
		}
		for _, key := range []string{"za", "zc", "zo", "zC", "zO", "zM", "zR"} {
			if got := fieldText(h.e.here().helpEntries(key)[0], "詳しく"); !slices.Contains(strings.Fields(got), "折りたたみ") {
				t.Errorf(":help %s の「詳しく」= %q", key, got)
			}
		}
		words := h.e.listHelpWords()
		for m := range s.marks {
			prefix, wild := strings.CutSuffix(m, "*")
			ok := ids[m] || !wild && len(h.e.here().helpEntries(m)) > 0
			for _, w := range words {
				ok = ok || wild && strings.HasPrefix(w.Word, prefix)
			}
			// 操作の表に無いキー（<C-g>）は、印を付けた節の中に書いてあること。
			if from, to := s.usage.section(s.marks[m][0]); !ok && h.e.keyWord(m) {
				ok = h.e.normalizeHelpKey(m) == m && h.e.helpKeyLine(s.usage, m, from, to) >= 0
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
				if _, ok := h.e.here().helpPage(w); !ok && w != "" && !h.e.keyWord(w) {
					t.Errorf("%d 行目の %q を引けない", i+1, w)
				}
			}
		}
		for i := range d.headings {
			if p, ok := h.e.here().helpPage(d.title(i)); !ok || p.doc != nil && !strings.Contains(p.title, d.title(i)) {
				t.Errorf("節 %q を引けない（%+v）", d.title(i), p)
			}
		}
		if p, ok := h.e.here().helpPage("zzzz"); ok {
			t.Errorf("zzzz = %+v", p)
		}
	})
}

// helpAt は、ヘルプの窓の見出し、カーソル、窓の番号を返す。
func (h *harness) helpAt() (title string, c buffer.Position, id uint64) {
	h.settle()
	h.e.do(func() {
		if f := h.floatInLoop(); f != nil && f.help != nil {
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
	// 回数を付けると、その回数だけ移る。足りなければ端で止まる（リンクは回り込む）。ヘルプは閉じず、元のタブも動かない。
	h.keys("q:help dd<CR>")
	_, _, id = h.helpAt()
	col := func(n int) buffer.Position { return at(4, related+3*n) }
	for _, tt := range []struct {
		keys, title string
		cursor      buffer.Position
	}{
		{"3<Tab>", "dd", col(2)},
		{"2<Tab>", "dd", col(4)},
		{"3<S-Tab>", "dd", col(1)},
		{"9<Tab>", "dd", col(1)}, // リンクは 9 個
		{"900<Tab>", "dd", col(1)},
		{"<CR>:help u<CR>:help x<CR>", "x", at(0, 0)},
		{"2<C-o>", "c", at(0, 0)},
		{"2<C-i>", "x", at(0, 0)},
		{"3<C-o>", "dd", col(1)},
		{"9<C-i>", "x", at(0, 0)},
		{"9<C-o>", "dd", col(1)},
		{"2<C-o>", "dd", col(1)},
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
		{"本体に埋め込んだ文書", "/debugging.md<CR>", "デバッグの案内", ""},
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
			h.e.here().syncHelp()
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
	// 語の説明では、カーソルの下にあった関連の語か節へ戻る。折り返しで行が変わっても同じ項目である。
	for _, back := range []struct{ keys, item string }{{"<S-Tab>", "長い行の折り返し"}, {"<S-Tab><S-Tab>", "lineWrap.wordBreak"}} {
		resize(50)
		h.keys(":help lineWrap.enabled<CR>" + back.keys + "<CR>")
		h.settle()
		resize(100)
		h.keys("<C-o>")
		h.settle()
		h.e.do(func() {
			f := h.floatInLoop()
			c := f.bs.state.Cursor()
			if k, ok := f.help.lines[c.Line].linkAt(c.Byte); !ok || f.help.lines[c.Line].text[k.start:k.end] != back.item {
				t.Errorf("<C-o> after a resize: cursor %v on %+v, want %s", c, k, back.item)
			}
		})
	}
	h.keys(":help dd<CR>2<S-Tab>")
	h.settle()
	for _, w := range []int{40, 100} {
		resize(w)
		h.e.do(func() {
			f := h.floatInLoop()
			c := f.bs.state.Cursor()
			if k, ok := f.help.lines[c.Line].linkAt(c.Byte); !ok || k.ref.word != ":delete" {
				t.Errorf("width %d: cursor %v on %+v", w, c, k)
			}
		})
	}
}

// ヘルプの中の移動にするのは、<Tab>、<S-Tab>、<C-o>、<C-i> そのものを打ったときだけである。設定がこれらのキーに別の操作を割り当てていても
// 移動にし、設定で「次のタブへ」などを割り当てた別のキー（gt）は、ヘルプの外と同じに働く（PR #780 の再レビューの必須 2）。
//
// req: FR-460
func TestHelpNavigationKeymap(t *testing.T) {
	keys := func(m map[string]string) Config { return Config{Keymap: map[string]map[string]string{"normal": m}} }
	actions := func(m map[string]string) Config {
		return Config{KeymapActions: map[string]map[string]string{"normal": m}}
	}
	remapped := keys(map[string]string{"<Tab>": "gt", "<S-Tab>": "G", "<C-o>": "G", "<C-i>": "G", "g<Tab>": "j", "w": "3j"})
	for _, tt := range []struct {
		name string
		cfg  Config
		keys string
		// title は、打った後のヘルプの題である。空なら、ヘルプは閉じて、text のタブにいる。
		title, text string
		line, link  int // カーソルの行と、その行の中のリンクの番号（-1 なら見ない）
	}{
		{"設定なし", Config{}, ":help dd<CR>2<Tab>", "dd", "", 4, 1},
		{"移動のキーをキーの列に", remapped, ":help dd<CR><Tab>", "dd", "", 4, 0},
		{"移動のキーをキーの列に、回数", remapped, ":help dd<CR>3<Tab>", "dd", "", 4, 2},
		{"移動のキーをキーの列に、前へ", remapped, ":help dd<CR>3<Tab>2<S-Tab>", "dd", "", 4, 0},
		{"移動のキーをキーの列に、戻る", remapped, ":help dd<CR>:help u<CR><C-o>", "dd", "", 0, -1},
		{"移動のキーをキーの列に、進む", remapped, ":help dd<CR>:help u<CR>:help x<CR>2<C-o>2<C-i>", "x", "", 0, -1},
		{"設定の左辺の途中の <Tab>", remapped, ":help dd<CR>g<Tab>", "dd", "", 1, -1},
		{"回数の後の割り当て", keys(map[string]string{"w": "j"}), ":help dd<CR>3w", "dd", "", 3, -1},
		{"回数の後の 0 の割り当ては使わない", keys(map[string]string{"0": "gg"}), ":help dd<CR>10j", "dd", "", 5, -1},
		{"移動のキーに操作", actions(map[string]string{"<Tab>": "tab-prev", "<C-o>": "tab-next"}), ":help dd<CR><Tab>:help u<CR><C-o>", "dd", "", 4, 0},
		{"gt に次のタブへ", actions(map[string]string{"gt": "tab-next"}), ":help dd<CR>gt", "", "two", 0, -1},
		{"gt に次のタブへ、回数", actions(map[string]string{"gt": "tab-next"}), ":help dd<CR>2gt", "", "three", 0, -1},
		{"gT に前のタブへ", actions(map[string]string{"gT": "tab-prev"}), ":help dd<CR>gT", "", "three", 0, -1},
		{"gt を <Tab> に", keys(map[string]string{"gt": "<Tab>"}), ":help dd<CR>gt", "", "two", 0, -1},
		{"gt を 2<Tab> に", keys(map[string]string{"gt": "2<Tab>"}), ":help dd<CR>gt", "", "three", 0, -1},
		{"回数の後のほかのキー", Config{}, ":help dd<CR>3j", "dd", "", 3, -1},
		{"0 は行頭", Config{}, ":help dd<CR><Tab>0", "dd", "", 4, -1},
		{"回数の後の <Esc> は回数を捨てる", Config{}, ":help dd<CR>3<Esc><Tab>", "dd", "", 4, 0},
		{"回数の後の q は閉じない", Config{}, ":help dd<CR>3q<Esc>", "dd", "", 0, -1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			tt.cfg.WorkDir = writeFiles(t, map[string]string{"1.txt": "one\n", "2.txt": "two\n", "3.txt": "three\n"})
			h := start(t, tt.cfg, "1.txt", "2.txt", "3.txt")
			h.keys(":buffer 1<CR>")
			h.settle()
			if got := h.text(); got != "one" {
				t.Fatalf("初めのタブ = %q（message %q）", got, h.message())
			}
			h.keys(tt.keys)
			title, c, _ := h.helpAt()
			if title != tt.title || title == "" && h.text() != tt.text {
				t.Fatalf("%s の後: ヘルプ %q、テキスト %q、want %q %q（message %q）", tt.keys, title, h.text(), tt.title, tt.text, h.message())
			}
			if title == "" {
				return
			}
			want := buffer.Position{Line: tt.line, Byte: c.Byte}
			if tt.link >= 0 {
				h.e.do(func() { want.Byte = h.floatInLoop().help.lines[tt.line].links[tt.link].start })
			}
			if c != want {
				t.Errorf("%s の後のカーソル = %v, want %v", tt.keys, c, want)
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
	// 回数を付けた移動と、回数の後のほかのキー。
	h.keys("<Esc>qb:help dd<CR>3<Tab>2<S-Tab><CR>3jq")
	title, c, _ := h.helpAt()
	if title != "d" || c.Line != 3 {
		t.Fatalf("recording with counts: %q %v (message %q)", title, c, h.message())
	}
	h.keys("<Esc>@b")
	if again, d, _ := h.helpAt(); again != title || d != c {
		t.Errorf("@b: %q %v, want %q %v (message %q)", again, d, title, c, h.message())
	}
}

// 1 行の説明を繰り返すだけの補足は出さない。説明に無いことを書いた文は残す。
func TestHelpNoteRepeats(t *testing.T) {
	h := start(t, Config{Extensions: standardManifests(t)})
	h.e.do(func() {
		for word, want := range map[string]string{
			"<Space>dX": "", "]V": "",
			"<S-Tab>":   "最初の前は最後へ回る 2<S-Tab> は 2 つ前",
			"<Space>la": "コードアクション（標準の LSP の拡張機能はまだ引き受けない）",
			"gj":        "回数があれば、その数の見た目の行だけ下へ",
		} {
			if got := fieldText(h.e.here().helpEntries(word)[0], "補足"); got != want {
				t.Errorf(":help %s の補足 = %q, want %q", word, got, want)
			}
		}
	})
}

// 説明の文は、括弧と ` の外の 。 で分け、見出しへの案内だけの括弧を除く。
func TestHelpSentences(t *testing.T) {
	got := helpSentences("`a。b` を出すか（[節](#節)）。既定は `x`（はい。Vim と同じ）。[他](#他)を見る。")
	want := []string{"`a。b` を出すか", "既定は `x`（はい。Vim と同じ）", "[他](#他)を見る"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("helpSentences = %q, want %q", got, want)
	}
}

// 設定が元の操作のままのキーを割り当てたときの、キーの判定（初めの 1 回だけ）と、判定した後の :keys の行を作る時間。
func BenchmarkKeyEffects(b *testing.B) {
	e, err := New(newFakeTerm(), Config{Keymap: map[string]map[string]string{"normal": {"d": `"_d`, "c": `"_c`, "s": "cl"}, "visual": {"p": `"_dP`}}})
	if err != nil {
		b.Fatal(err)
	}
	b.Run("判定", func(b *testing.B) {
		for b.Loop() {
			e.effects = nil
			e.keyEffects()
		}
	})
	b.Run("使い回し", func(b *testing.B) {
		for b.Loop() {
			e.keyRows("", nil)
		}
	})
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
		p, _ := e.here().helpPage(words[i%len(words)])
		p.layout(76)
	}
}
