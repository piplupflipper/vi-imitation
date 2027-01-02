package editor

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/internal/buffer"
	"github.com/piplupflipper/vi-imitation/internal/command"
	"github.com/piplupflipper/vi-imitation/internal/editcmd"
	"github.com/piplupflipper/vi-imitation/internal/exthost"
	"github.com/piplupflipper/vi-imitation/internal/input"
	"github.com/piplupflipper/vi-imitation/internal/ui"
)

// ヘルプの語の一覧（#759。FR-461、FR-462。基本設計 7.2）。
//
// 語を付けない :help と、説明が見つからない語の :help は、ヘルプの語の一覧を開く。一覧はファジーファインダーの拡張機能の
// finder.help で、本体はそのコマンドを、利用者が :finder.help {語} と打ったのと同じ経路で呼ぶ。拡張機能が無いか、呼べなければ、
// 目次（docs/usage.md の見出しの一覧）を出す。
//
// 一覧の並び（sortHelpWords）と別の言い方（helpKeywords）は本体が持ち、editor/list の help で渡す。絞り込みの規則
// （ext.MatchHelpWords）は、一覧を開くかを決める本体と、一覧を出す拡張機能で共有する。

// finderHelpCommand は、ヘルプの語の一覧を開く拡張機能のコマンドである。
const finderHelpCommand = "finder.help"

// helpContentsWord は、目次を開く語である。
const helpContentsWord = "目次"

// helpListAction は、ref が :help で、引数の語 q.Text が一覧を開くもの（wantsHelpList）なら、一覧を頼み、done を true にして返す。
// 窓が出るまでのキーの扱いは windowwait.go、一覧を開けなかったときに代わりに出すものは helpwait.go が受け持つ。頼めなければ done を false で返す。呼び出し側は、
// 語の説明か目次を出す（helpAction）。
//
// 再生中は、ほかの拡張機能のコマンドと同じ再生の待ち（replaywait.go）を使い、残りのキーを一覧の入力へ渡す。一覧を開けなければ、
// 結果を受けて実行し直したここが done を false で返す。<C-c> で待ちを止めたときは、目次も出さない。
//
// req: FR-461
func (x *extQuery) helpListAction(ref editcmd.Ref, b *buffer.Buffer, q command.ActionQuery, info command.QueryInfo) (tx buffer.Transaction, done bool, err error) {
	if ref.Extension != helpExtension || !slices.Contains(helpCommandNames, ref.ID) {
		return tx, false, nil
	}
	word := strings.TrimSpace(q.Text)
	owner, ok := x.e.exCommands[finderHelpCommand]
	if !ok || !x.e.here().wantsHelpList(word) {
		return tx, false, nil
	}
	if !info.Replaying {
		if err = x.e.here().startHelpWait(x.bs, b, owner, word, q.Cursor); err != nil {
			x.e.here().noteHelpListFailed(word, err)
			return tx, false, nil
		}
		return buffer.Transaction{BaseVersion: b.Version()}, true, nil
	}
	p := ext.CommandExecuteParams{
		Buffer: x.bs.id, Version: ext.Version(b.Version()), ID: finderHelpCommand,
		Cursor: toExtPos(q.Cursor), Args: commandArgs(command.ActionQuery{Text: word}), Sync: true,
	}
	back := x.e.here().helpTrail()
	tx, err = x.invokeResult(editcmd.Ref{ID: finderHelpCommand, Extension: owner}, ext.MethodCommandExecute, p, b, q, info)
	switch {
	case errors.Is(err, command.ErrQueryPending):
		x.e.view.replay.help, x.e.view.replay.helpBack = true, back
		return tx, true, err
	case errors.Is(err, command.ErrBufferSwitched), errors.Is(err, context.Canceled):
		return tx, true, err
	case err == nil:
		err = errors.New("拡張機能が一覧を開きませんでした")
	}
	x.e.here().noteHelpListFailed(word, err)
	return buffer.Transaction{}, false, nil
}

// noteHelpListFailed は、語 word の一覧を開けなかった理由 err をログに書き、代わりに目次を出すなら、そのことをメッセージの行で知らせる。
func (e session) noteHelpListFailed(word string, err error) {
	e.log.Warn("ヘルプの語の一覧を開けない", "word", word, "err", err)
	if word == "" {
		e.message = ui.Message{Text: "語の一覧（" + finderHelpCommand + "）を開けないので、目次を出しました", Level: ui.MessageWarning}
	}
}

// wantsHelpList は、:help の語 word で一覧を開くかを返す。
//
//   - 空なら開く
//   - 語の説明を出せる語（コマンドの名前の初めの部分の reg を含む）、節の印の語、節の名前なら、それを出すので開かない。
//     キーとしてしか読めない語（keyWord）は、割り当てが無いことを知らせるので開かない
//   - 文書に `…` でそのまま書いてある語（ruff、.git）は、文書のその行を出すので開かない。似た綴りの語の一覧より確かなためである。
//     ただし、目的の言い方（helpKeywords）にある語（close、copy）では、一覧を開く
//   - 残りは、その語で絞り込んで候補があれば開く。見出しや本文の一部に含まれるだけの語（close、「保存」に対する
//     「権限の足りないファイルの保存」）では、無関係な節を開くより、一覧から選べるほうがよい。節も一覧に並ぶ
//   - 候補が無ければ開かない。文書の中に書いてある語（registers.historySize）は、その節を開く
func (e session) wantsHelpList(word string) bool {
	if word == "" {
		return true
	}
	if word == helpContentsWord || e.keyWord(word) || e.helpNamed(word) {
		return false
	}
	if p, ok := e.helpPage(word); ok && len(p.entries) > 0 {
		return false
	}
	ws := e.helpWordList()
	listed := slices.ContainsFunc(ws, func(w ext.ListHelpWord) bool {
		return slices.ContainsFunc(w.Keywords, func(k string) bool { return strings.EqualFold(k, word) })
	})
	if !listed && slices.ContainsFunc(e.helpSource().usage.parsed, func(l helpMDLine) bool { return slices.Contains(l.spans, word) }) {
		return false
	}
	return len(ext.MatchHelpWords(ws, word)) > 0
}

// helpNamed は、語 word が、直に開く節を持つ名前（節の印の語、節の名前、文書に説明のある拡張機能の ID）であるかを返す。
func (e session) helpNamed(word string) bool {
	s := e.helpSource()
	if _, ok := s.usage.headingNamed(word); ok || len(s.marks[word]) > 0 {
		return true
	}
	if !slices.ContainsFunc(e.cfg.Extensions, func(x exthost.Spec) bool { return x.Manifest.ID == word }) {
		return false
	}
	_, ok := e.helpPage(word)
	return ok
}

// helpSections は、docs/usage.md の節を、ヘルプの語の一覧の項目にして返す。語は節の名前、説明は節の最初の文である。
//
// req: FR-461
func (s *helpSource) helpSections() []ext.ListHelpWord {
	d := s.usage
	var out []ext.ListHelpWord
	for i, h := range d.headings {
		if h.Level < 2 {
			continue
		}
		desc := "使い方の文書の節"
		if ss := helpSentences(d.lead(i)); len(ss) > 0 {
			desc = helpPlain(ss[0])
		}
		out = append(out, ext.ListHelpWord{Word: d.title(i), Kind: ext.HelpKindSection, Description: desc, Keywords: helpKeywords[d.title(i)]})
	}
	return out
}

// lead は、見出し i の節の、下の段の節より前にある、最初の地の文の行を返す。表、箇条書き、コードの囲みは除く。無ければ空である。
func (d *helpDoc) lead(i int) string {
	from, to := d.own(i)
	inCode := false
	for _, l := range d.lines[from+1 : to] {
		switch {
		case strings.HasPrefix(l, "```"):
			inCode = !inCode
		case inCode, l == "", strings.ContainsAny(l[:1], "<|-"):
		default:
			return l
		}
	}
	return ""
}

// helpWordList は、ヘルプの語の一覧（listHelpWords）を返す。語は起動した後に変わらないので、最初に求めたものを使い回す。
func (e *Editor) helpWordList() []ext.ListHelpWord {
	if e.help.words == nil {
		e.help.words = e.listHelpWords()
	}
	return e.help.words
}

// listedHelpPage は、ヘルプの語の一覧で選んだ語 word の 1 画面を作る。helpPage と同じ説明を、一覧の行が指す種類の説明を先頭にして並べる。
// 一覧で操作の ID を選んだとき（undo）に、同じ名前の設定やコマンドの説明が先に出て、一覧の説明と食い違うことが無いようにする。
//
// req: FR-462
func (e session) listedHelpPage(word string) (*helpPage, bool) {
	p, ok := e.helpPage(word)
	if !ok || len(p.entries) < 2 {
		return p, ok
	}
	ws := e.helpWordList()
	i := slices.IndexFunc(ws, func(w ext.ListHelpWord) bool { return w.Word == word })
	if i >= 0 && (ws[i].Kind == ext.HelpKindAction || ws[i].Kind == ext.HelpKindOperation) {
		// 操作の説明は、最後に並ぶ（helpEntries）。
		n := len(p.entries) - 1
		p.entries = append([]helpEntry{p.entries[n]}, p.entries[:n]...)
		p.title = p.entries[0].name
		p.ref.listed = true
	}
	return p, true
}

// openListedHelp は、ヘルプの語の一覧で選んだ語 word の説明を出す。見つからなければ openHelp と同じ誤りを返す。
// back は、一覧をヘルプの中から開いたときの、見ていたところの並びで、<C-o> で戻れるようにする。
//
// req: FR-460
func (e session) openListedHelp(word string, back []helpVisit) error {
	p, ok := e.listedHelpPage(word)
	if !ok {
		return e.openHelp(word)
	}
	e.showHelp(p)
	if f := e.helpFloat(); f != nil && len(f.help.back) == 0 {
		f.help.back = back
	}
	return nil
}

// helpPreview は、一覧の項目のヘルプの語 word の説明を、幅 width のプレビューの中身にする。
//
// req: FR-462
func (e session) helpPreview(word string, width int) previewContent {
	p, ok := e.listedHelpPage(word)
	if !ok {
		return previewContent{note: word + " のヘルプがありません", line: -1}
	}
	text, decs := helpBuffer(p.layout(min(width, helpMaxWidth)))
	return previewContent{title: "ヘルプ: " + p.title, text: text, decorations: decs, line: -1}
}

// contentsPage は、目次の 1 画面を作る。docs/usage.md の 2 段目と 3 段目の見出しを、節へのリンクにして並べる。
//
// req: FR-461
func (e *Editor) contentsPage() *helpPage {
	d := e.helpSource().usage
	p := &helpPage{ref: helpRef{contents: true}, title: helpContentsWord}
	for i, h := range d.headings {
		if h.Level == 2 || h.Level == 3 {
			p.contents = append(p.contents, helpContent{
				indent: 2 * (h.Level - 2), item: helpItem{text: d.title(i), ref: helpRef{doc: d.path, line: h.Line}},
			})
		}
	}
	p.contents = append(p.contents, helpContent{item: helpItem{text: "この文書の全体", ref: helpRef{doc: d.path, whole: true}}})
	return p
}

// helpContent は、目次の行 1 つである。
type helpContent struct {
	indent int
	item   helpItem
}

// helpContentsLead は、目次の前に出す案内（Markdown）である。
const helpContentsLead = "キー、コマンド、設定の説明は `:help {語}` で出る。\n" +
	"例: `:help dd`、`:help :w`、`:help wrap`\n" +
	"下の節の名前の上で `<CR>` を打つと、その節を開く。"

// contents は、目次の行 cs を足す。幅に収まらない見出しは、字下げをそろえて折り返す。
func (b *helpLines) contents(cs []helpContent) {
	b.markdown(helpContentsLead, 0, 0)
	for _, c := range cs {
		if c.indent == 0 {
			b.lines = append(b.lines, helpLine{})
		}
		for i, t := range wrapPhrases(c.item.text, b.width-c.indent, 8) {
			start := c.indent
			l := helpLine{text: strings.Repeat(" ", start) + t}
			l.links = []helpLink{{start: start, end: len(l.text), ref: c.item.ref, cont: i > 0}}
			l.spans = []ui.MarkdownSpan{{Start: start, End: len(l.text), Style: ui.StyleHelpLink}}
			b.lines = append(b.lines, l)
		}
	}
}

// sortHelpWords は、ヘルプの語の一覧 ws を、一覧に出す順に並べ替える。使い始めに要る語（helpFirstWords）を先に、キーは :keys の
// 用途ごとの並び（groupKeyRows）の順に置く。続きを待つだけのキー（g、<Space>l）は、キーの最後に置く。ほかの語の順は変えない。
//
// req: FR-461
func (e *Editor) sortHelpWords(ws []ext.ListHelpWord) {
	place := map[string]int{}
	add := func(word string) {
		if _, ok := place[word]; !ok {
			place[word] = len(place)
		}
	}
	for _, w := range helpFirstWords {
		add(e.helpTableWord(w))
	}
	for _, g := range groupKeyRows(append(e.collectKeyRows("", nil), e.parserKeyRows()...)) {
		for _, rows := range g.entries {
			for _, r := range rows {
				if w := helpArgCut(r.Label); w != "" {
					add(w)
				} else {
					add(r.Label) // {回数}
				}
			}
		}
	}
	rest := len(place)
	of := func(w ext.ListHelpWord) int {
		if i, ok := place[w.Word]; ok && (w.Kind == ext.HelpKindKey || i < len(helpFirstWords)) {
			return i
		}
		if w.Kind == ext.HelpKindKey {
			return rest
		}
		return rest + 1
	}
	slices.SortStableFunc(ws, func(a, b ext.ListHelpWord) int { return of(a) - of(b) })
}

// remapHelpWords は、ヘルプの語の一覧 ws のキーを、設定の keymap が割り当てたとおりに直す。目的で探した語を打って、
// 違う操作が動くことが無いようにするためである。
//
//   - 設定が上書きしたキーの説明は、実際に効くものだけにする。どのモードでも効かなければ、そのことを説明に書く
//   - 設定が割り当てたキーで一覧に無いものを足す
//   - 別の言い方（helpKeywords）は、操作に付いて回る。u を別の操作に割り当て、U に undo を割り当てれば、「元に戻す」は U に当たる
//
// req: FR-461
func (e *Editor) remapHelpWords(ws []ext.ListHelpWord) []ext.ListHelpWord {
	s := e.helpSource()
	rows := e.collectKeyRows("", nil)
	if !slices.ContainsFunc(rows, func(r keyRow) bool { return r.Source == sourceUser }) {
		return ws
	}
	at := map[string]int{}
	for i, w := range ws {
		if w.Kind == ext.HelpKindKey {
			at[w.Word] = i
		}
	}
	// purposes は、操作の別の言い方である。dd のように重ねたキーは、オペレーターのキー（d）と操作が同じなので、分けて持つ。
	type operation struct {
		ref  editcmd.Ref
		line bool
	}
	purposes := map[operation][]string{}
	// lead は、キーの別の言い方が表す既定の操作である。モードで操作の違うキー（D、o）では、ノーマルモードの操作で、ほかのモードの
	// 操作（ビジュアルモードの D の delete-lines）には言い方を引き継がない。
	lead := map[string]operation{}
	for _, normal := range []bool{true, false} {
		for _, r := range rows {
			if _, ok := lead[r.Label]; !ok && r.Source != sourceUser && (r.Modes&input.MapNormal != 0) == normal {
				lead[r.Label] = operation{r.Ref, r.Line}
			}
		}
	}
	for _, r := range rows {
		o := operation{r.Ref, r.Line}
		if i, ok := at[r.Label]; ok && lead[r.Label] == o && len(ws[i].Keywords) > 0 && purposes[o] == nil {
			purposes[o] = ws[i].Keywords
		}
		if _, ok := at[r.Label]; !ok && r.Source == sourceUser {
			at[r.Label] = len(ws)
			ws = append(ws, ext.ListHelpWord{Word: r.Label, Kind: ext.HelpKindKey})
		}
	}
	for label, i := range at {
		keys := s.keys[label]
		if !slices.ContainsFunc(keys, func(r keyRow) bool { return r.Source == sourceUser || r.Overridden != 0 }) {
			continue
		}
		w := &ws[i]
		var descs []string
		// 設定の項目を通って元の操作になる行（"d": "\"_d" の d）があれば、項目の行（→ "_d）は重ねて書かない。
		through := slices.ContainsFunc(keys, func(r keyRow) bool { return len(r.Via) > 0 && r.Modes&^r.Overridden != 0 })
		for _, r := range keys {
			if through && r.Source == sourceUser && r.RHS != nil {
				continue
			}
			modes := modeLetters(r.Modes &^ r.Overridden)
			if r.CommandLine {
				modes += "c"
			}
			if modes == "" {
				continue
			}
			if r.Source == sourceUser {
				modes += "、設定"
			}
			descs = append(descs, helpPlain(s.describe(r.Ref, r.Description))+"（"+modes+"）")
		}
		if len(descs) == 0 {
			w.Description += "（設定の keymap が優先で、効かない）"
			w.Keywords = nil
			continue
		}
		w.Description = strings.Join(descs, "。")
		// 言い方は、並びの最初の、ノーマルモードで効くもの（helpSource.addKeys）の操作のものにする。右辺をキーの列で書いた項目は、
		// 何の操作になるかが分からないので付けない。
		w.Keywords = nil
		first := keys[0]
		if through {
			first = keys[slices.IndexFunc(keys, func(r keyRow) bool { return len(r.Via) > 0 })]
		}
		if first.RHS == nil {
			w.Keywords = purposes[operation{first.Ref, first.Line}]
		}
	}
	return ws
}

// helpTableWord は、下の表に書いた語 w を、一覧の語の表記にする。キーの <Leader> は、設定の leader に置き換える。
func (e *Editor) helpTableWord(w string) string {
	if strings.HasPrefix(w, "<") {
		return e.normalizeHelpKey(w)
	}
	return w
}

// helpFirstWords は、一覧の先頭に置く、使い始めに要る語である。保存と終了、入力、取り消し、消す・写す・貼る、選択、移動、検索、
// ファイルとタブ、コードの操作の順に並べる。読み込んでいない拡張機能の語は、一覧に無いので出ない。
var helpFirstWords = []string{
	":write", ":quit", ":wq", ":qall",
	"i", "a", "o", "A",
	"u", "<C-r>", ".",
	"dd", "yy", "p", "x", "cc", "d", "y", "c",
	"v", "V", "<Leader>a",
	"w", "b", "0", "$", "gg", "G", "<C-d>", "<C-u>", "<C-o>",
	"/", "n", "N", ":substitute",
	":edit", "<Leader>ff", "<Leader>fg", "<Leader>e", "<Tab>", "<S-Tab>",
	"gcc", ">", "<lt>", "<C-]>", "K", "gq",
	":help", ":keys",
}

// helpCombos は、一覧に出す、オペレーターと対象の組み合わせである。組み合わせは数が多いので、「単語を消す」のように、
// 1 つのキーの説明では着けない目的のものだけを挙げる。ほかの組み合わせは :help {語} で引ける。
var helpCombos = []string{"diw", "ciw", "yiw", "di(", `di"`, "ci(", `ci"`, "dip"}

// helpKeywords は、語の説明に無い、目的の別の言い方である。一覧の絞り込みで探す（FR-461）。
// 一覧は、当たった言い方と、当たったものが無ければ最初の言い方を行に出すので、最もふつうの言い方を最初に書く。
// 説明に書いてある言い方は、別の言い方の全体と一致させて上に出したいものだけを書く。
var helpKeywords = map[string][]string{
	// 保存、終了、ファイル
	":write": {"保存", "ファイルを保存", "上書き保存", "名前を付けて保存", "ほぞん", "セーブ", "書き込む", "save"},
	":wall":  {"すべて保存", "全部保存"},
	":wq":    {"保存して閉じる", "保存して終了", "セーブして終了"},
	":quit": {
		"閉じる", "終了", "終わる", "終わり", "やめる", "ファイルを閉じる", "保存せずに閉じる", "保存せずに終了", "保存せず終了", "強制終了",
		"とじる", "タブを消す", "保存しない", "保存しないで閉じる", "閉じた", "閉じて", "終わった", "exit", "close",
	},
	":qall":  {"エディタを終了", "すべて閉じる", "全部閉じる", "終了"},
	":wqall": {"すべて保存して終了", "全部保存して終了"},
	":edit": {
		"ファイルを開く", "開く", "読み直す", "再読み込み", "再読込", "読み込み直す", "リロード", "別のファイルを開く", "開いて", "開き方",
		"変更を破棄（:e! で読み直す）", "open",
	},
	":tab.new":                  {"新しいタブ", "タブを増やす", "タブを追加", "新しいファイル", "新規ファイル", "新規作成", "ファイルを作る", "ファイルを作成"},
	":checktime":                {"読み直す", "再読み込み", "再読込"},
	":readonly":                 {"読み取り専用"},
	":buffer.saveWithoutFormat": {"整形せずに保存"},

	// 入力、取り消し
	"i": {"文字を入力", "入力", "挿入", "挿入モード", "インサートモード", "insert"},
	"a": {"文字を入力", "入力", "追加"},
	"A": {"行末に追加"},
	"I": {"行の先頭に入力", "行頭に入力"},
	"o": {"新しい行", "行を追加", "改行", "空行を入れる"},
	"O": {"上に行を追加", "上に空行を入れる"},
	"<Esc>": {
		"入力をやめる", "入力を終える", "入力モードを抜ける", "挿入モードを抜ける", "モードを抜ける", "選択をやめる", "選択を解除", "ノーマルモード",
	},
	"u":     {"元に戻す", "取り消す", "取り消し", "戻す", "もとに戻す", "元にもどす", "もとにもどす", "もどす", "間違えた", "undo"},
	"<C-r>": {"やり直す", "やり直し", "やりなおす", "やりなおし", "取り消しを戻す", "redo"},
	"U":     {"やり直す", "やり直し", "redo"},
	".":     {"もう一度", "同じ操作を繰り返す", "繰り返し", "繰返し", "くりかえし", "repeat"},
	"q":     {"操作を記録", "マクロを記録", "マクロを止める", "記録を止める"},
	"@":     {"記録した操作を実行"},

	// 消す、写す、貼る
	"dd": {
		"行を削除", "行を切り取る", "削除", "消去", "カット", "1 行消す", "1行消す", "一行消す", "けす", "行をけす", "さくじょ", "消し方", "cut", "remove",
		"行を移動する（dd の後に p）", "行を下へ動かす（dd の後に p）", "行を入れ替える（dd の後に p）",
	},
	"d":          {"削除", "消去", "切り取り", "カット", "けす", "さくじょ", "cut"},
	"x":          {"文字を消す", "文字を削除", "1 文字消す", "1文字消す", "一文字消す"},
	":delete":    {"行を消す", "行を削除"},
	"di(":        {"括弧の中を消す", "カッコの中を消す"},
	`di"`:        {"引用符の中を消す"},
	"diw":        {"単語を消す", "単語を削除"},
	"ciw":        {"単語を書き換える", "単語を置き換える"},
	"yiw":        {"単語をコピー"},
	`ci"`:        {"引用符の中を書き換える"},
	"ci(":        {"括弧の中を書き換える"},
	"dip":        {"段落を消す", "段落を削除"},
	"D":          {"行末まで消す", "行末まで削除"},
	"yy":         {"行をコピー", "コピー", "行を複製", "複製", "コピペ", "こぴー", "copy"},
	"y":          {"コピー", "選択をコピー", "こぴー", "copy"},
	"Y":          {"行末までコピー"},
	"p":          {"貼り付け", "貼る", "貼りつけ", "張り付け", "はりつけ", "ペースト", "コピペ", "paste"},
	"P":          {"貼り付け", "貼りつけ", "ペースト", "paste"},
	"<C-p>":      {"前にコピーしたものを貼る", "コピーの履歴"},
	`"`:          {"クリップボード", "クリップボードにコピー", "クリップボードから貼り付け"},
	":registers": {"コピーの履歴", "クリップボードの履歴"},
	"cc":         {"行を書き換える", "行を置き換える"},
	"c":          {"書き換える", "変更する"},
	"r":          {"1 文字置き換える", "文字を置き換える"},
	"J":          {"行を連結", "行を結合", "行の結合", "改行を消す", "join"},
	">":          {"インデント", "字下げ", "インデントを増やす", "字下げを直す"},
	"~":          {"大文字小文字を変える"},
	"g~":         {"大文字小文字を変える"},
	"<lt>":       {"インデントを戻す", "字下げを戻す", "インデントを減らす", "インデントを消す"},
	"gU":         {"大文字", "大文字に変換"},
	"gu":         {"小文字", "小文字に変換"},
	"gcc":        {"コメント", "コメントアウト", "コメントにする", "コメントを外す", "コメントを消す", "コメント解除", "こめんと"},
	"gc":         {"コメント", "コメントアウト", "選んだ行をコメントにする", "複数行をコメント", "コメント解除"},
	"<C-a>":      {"数を増やす", "増やす", "数値を増やす", "日付を増やす", "true と false を切り替える", "インクリメント", "increment"},
	"<C-x>":      {"数を減らす", "減らす", "数値を減らす", "日付を減らす", "デクリメント", "decrement"},
	"sa":         {"括弧で囲む", "引用符で囲む", "カッコで囲む", "タグで囲む"},
	"sd":         {"括弧を消す", "引用符を消す", "括弧を外す", "引用符を外す", "タグを消す", "タグを外す"},
	"sr":         {"括弧を替える", "引用符を替える", "タグを替える", "タグ名を変える"},
	"sdb":        {"括弧を消す", "引用符を消す", "括弧を外す", "引用符を外す"},
	"srb":        {"括弧を替える", "引用符を替える"},

	// 選択、移動
	"v":         {"選択", "範囲選択", "文字を選ぶ", "せんたく", "select"},
	"V":         {"行を選ぶ", "行を選択", "選択", "複数行を選択", "行をまたいで選択"},
	"iw":        {"単語を選択（v の後に iw）"},
	"<Leader>a": {"全選択", "すべて選択", "全て選択", "全部選ぶ", "全部消す（この後に d）", "全部コピー（この後に y）", "select all"},
	"h":         {"左へ移動", "移動"},
	"j":         {"下へ移動", "次の行へ", "移動"},
	"k":         {"上へ移動", "前の行へ", "移動"},
	"e":         {"単語の終わり"},
	"l":         {"右へ移動", "移動"},
	"w":         {"次の単語", "単語ごとに移動", "移動"},
	"b":         {"前の単語"},
	"0":         {"行頭", "行の最初", "行頭へ", "行頭へ移動"},
	"$":         {"行末", "行の最後", "行末へ", "行末へ移動"},
	"%":         {"対応するカッコ", "対応する括弧へ移動", "対応する括弧へ飛ぶ", "括弧の対応"},
	"gg":        {"ファイルの先頭", "先頭へ移動", "最初へ移動", "一番上", "一番上へ", "カーソルを先頭へ戻す"},
	"G":         {"ファイルの末尾", "末尾へ移動", "最後へ移動", "一番下", "一番下へ", "行番号へ移動", "行番号へ飛ぶ", "指定した行へ", "行へ移動"},
	"<C-d>":     {"スクロール", "下へスクロール", "半ページ下へ", "半分スクロール"},
	"<C-u>":     {"スクロール", "上へスクロール", "半ページ上へ", "半分スクロール"},
	"<C-f>":     {"次のページ", "ページ送り"},
	"<C-b>":     {"前のページ", "ページ戻し"},
	"zz":        {"画面の中央に置く", "中央", "真ん中へ移動"},
	"za":        {"折りたたむ", "折りたたみ", "たたむ", "畳む", "折り畳む", "折り畳み"},
	"zc":        {"折りたたむ", "折りたたみを閉じる", "関数を閉じる", "たたむ", "畳む", "折り畳む"},
	"zo":        {"折りたたみを開く", "関数を開く"},
	"zM":        {"全部折りたたむ", "すべて折りたたむ", "全部たたむ", "折りたたみを全部閉じる"},
	"zR":        {"全部開く", "すべて開く", "折りたたみを全部開く"},
	"<C-o>":     {"前の場所に戻る", "元の場所に戻る", "戻る"},
	"<C-i>":     {"次の場所に進む", "進む"},

	// 検索、置換
	"/": {"検索", "探す", "文字を探す", "文字列を検索", "さがす", "けんさく", "search", "find"},
	"?": {"検索", "search"},
	"n": {"次の検索結果", "次の一致"},
	"N": {"前の検索結果", "前の一致"},
	"*": {"カーソルの単語を検索", "同じ単語を探す"},
	":substitute": {
		"置換", "置き換え", "置換え", "置きかえ", "一括置換", "すべて置換", "全部置換", "全置換", "検索と置換", "文字を置き換える", "replace",
	},
	":nohlsearch":            {"検索の色を消す", "検索結果の色を消す", "検索を解除", "ハイライトを消す"},
	":search.clearHighlight": {"ハイライトを消す"},
	"<Leader>fg":             {"全体を検索", "プロジェクトを検索", "ファイルの中を検索"},
	"<Leader>ff":             {"ファイルを開く", "ファイルを探す", "ファイルを検索", "ファイル名で検索"},
	"<Leader>e":              {"ファイルツリー", "ファイルの一覧", "フォルダー", "フォルダを開く", "フォルダーを開く", "ディレクトリ"},

	// タブ、ペイン、ほかの画面
	"<Tab>":           {"タブを切り替える", "次のタブ", "隣のタブ", "次のファイル"},
	"<S-Tab>":         {"タブを切り替える", "前のタブ", "隣のタブ", "前のファイル"},
	"<C-^>":           {"直前のタブ", "さっきのファイル"},
	"<Leader>fb":      {"タブの一覧", "開いているファイルの一覧"},
	":tabmove":        {"タブを並べ替える", "タブを移動"},
	":tab.split":      {"画面を分割", "分割", "ウィンドウを分割", "左右に分割", "縦分割", "上下に分割", "split"},
	":diffsplit":      {"ファイルを比べる", "比較", "差分"},
	":terminal.popup": {"ターミナル", "端末を開く", "シェルを開く"},
	":!":              {"シェルのコマンド", "コマンドを実行"},
	"<C-z>":           {"中断", "シェルに戻る"},

	// コードの操作
	"<C-]>":      {"定義へジャンプ", "定義へ飛ぶ", "定義へ移動", "定義元", "宣言"},
	"<Leader>ld": {"関数の定義を見る", "定義を見る"},
	"K":          {"型を見る", "ドキュメントを見る", "説明を見る"},
	"<Leader>lr": {"使っている場所", "使っている場所を探す", "使われている場所", "呼び出し元", "参照", "参照元"},
	"<Leader>ln": {"リネーム", "名前の変更", "変数名を変える"},
	"<Leader>la": {"修正の候補", "自動修正"},
	"<Leader>lj": {"次のエラー", "エラーへ移動"},
	"<Leader>lk": {"前のエラー", "エラーへ移動"},
	"<Leader>le": {"エラーの一覧", "エラーを見る", "エラー", "警告"},
	"<Leader>ls": {"関数の一覧", "関数を探す", "アウトライン"},
	"gq":         {"整形", "フォーマット", "コードを整える"},
	":format":    {"整形", "フォーマット"},
	":rename":    {"リネーム"},
	"<Leader>db": {"止める場所を置く"},
	"<Leader>dc": {"デバッグ", "実行する"},
	"<Leader>dn": {"ステップ実行", "1 行ずつ実行"},
	"<Leader>dt": {"デバッグを終了", "デバッグを止める"},
	"<Leader>du": {"変数の中身を見る"},
	"<Leader>dh": {"変数の値を見る", "式を評価"},
	"<Leader>dw": {"変数を見張る", "式を見張る"},
	"<Leader>gd": {"差分", "変更を見る", "git の差分"},
	"<Leader>gv": {"変更したファイルの一覧"},
	"<Leader>gb": {"誰が変えたか", "誰が書いたか"},
	"<Leader>gh": {"ファイルの履歴"},
	"]c":         {"次の変更", "変更箇所へ移動"},
	"[c":         {"前の変更", "変更箇所へ移動"},

	// 設定、ヘルプ
	"lineWrap.enabled": {"折り返し", "行の折り返し", "折り返す", "折りかえし", "自動折り返し", "折り返さない", "折り返したくない", "折り返しをやめる"},
	"lineNumber.show":  {"行番号", "行番号を出す", "行番号を消す"},
	"colorscheme":      {"配色を変える", "テーマ", "色を変える"},
	"indent.width":     {"インデントの幅"},
	"indent.useSpaces": {"タブをスペースにする", "タブをスペースに変換"},
	"indent.auto":      {"自動字下げ"},
	"tab.width":        {"タブの幅"},
	"whitespace.show":  {"空白を見えるようにする", "空白文字"},
	"mouse.enabled":    {"マウスを切る", "マウスを無効にする"},
	"search.highlight": {"検索の色", "ハイライト"},
	"search.ignoreCase": {
		"大文字と小文字を区別しない", "大文字小文字を区別しない", "大文字と小文字を区別する",
	},
	"completion.auto": {"自動補完"},
	"completion.enabled": {
		"補完", "補完を止める",
	},
	"keymap":         {"キーの割り当て", "ショートカット", "キーを変える"},
	"statusline":     {"ステータスライン"},
	"commandAliases": {"短縮コマンド"},
	":option.set":    {"設定を変える", "設定"},
	":option.get":    {"設定を確認", "設定を見る"},
	":option.toggle": {"設定を切り替える"},
	":set":           {"設定を変える"},
	":keys":          {"キーの割り当て", "ショートカット"},
	":help":          {"使い方", "ヘルプ"},
	":messages":      {"エラーを見直す", "エラーの履歴"},
	":ext":           {"プラグイン", "拡張機能を入れる", "拡張機能を再起動", "restart"},
	":acp.prompt":    {"AI に頼む"},
	"<Leader>k":      {"AI に質問", "AI に聞く", "コードの説明を聞く", "選んだ範囲を質問"},

	// 文書の節（helpSections）
	"コマンドラインと検索の入力の履歴": {"コマンドの履歴", "検索の履歴"},
	"本体に埋め込んだ文書":       {"--docs"},
}
