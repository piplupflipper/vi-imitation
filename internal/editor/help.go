package editor

import (
	"fmt"
	"slices"
	"strings"

	"github.com/piplupflipper/vi-imitation/docs"
	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/internal/buffer"
	"github.com/piplupflipper/vi-imitation/internal/command"
	"github.com/piplupflipper/vi-imitation/internal/editcmd"
	"github.com/piplupflipper/vi-imitation/internal/input"
	"github.com/piplupflipper/vi-imitation/internal/ui"
)

// ヘルプ（:help。FR-89）とキーの一覧（FR-90）。基本設計 7.2。
//
// ヘルプの語の説明は helpword.go、文書の引き方は helpdoc.go、画面の行は helpview.go、窓と窓の中の移動は helpnav.go にある。
// キーの一覧は、一覧の部品で画面の中央のポップアップに出し、<CR> で選んだキーを、そのキーを打ったのと同じく実行する（selectKeyRow）。
// どちらも、端末多重化ソフトのポップアップの部品の client（FR-66、FR-67）ができるまでは、編集の client の画面の中央に描く。
//
// :help と :keys は本体のコマンドだが、:ext（extsync.go）と同じく ex パッケージの表には置かず、
// 拡張機能のコマンド（ex.State.ExtCommand）と同じ口から呼ぶ。コマンドラインの表（exCommands）に helpExtension を入れ、
// extQuery.Action が helpAction へ渡す。引数を行末まで取ること、範囲と ! を取らないことは、拡張機能のコマンドと同じである。
//
// 接頭辞で絞ったキーの一覧は、接頭辞の後に ? を打って出す（<leader>l? で <leader>l に続くキー）。
// <leader>l? と <leader>d? は本体の既定のキー（input の keyListKeys）で、接頭辞に加えて LSP と DAP の操作のキー（K、gq など）も出す。
// 他の接頭辞の ? は addKeyListBindings が作る。
// どちらも Ref.Extension を input.ProviderExtension、ID を input.KeyListPrefix で始まる値にした操作で、helpAction が受け取る。

// helpExtension は、コマンドラインの表（exCommands）で :help と :keys に入れる拡張機能の ID の代わりの値である。
// 空白を含むので、宣言ファイルの拡張機能の ID（空白を含めない。ext.Manifest.Validate）と重ならない。
const helpExtension = " help"

// helpCommandNames は、:help のコマンドの名前である。Vim と同じく :h でも呼べる。
// 拡張機能のコマンドの口から呼ぶので、Vim のような途中までの省略（:he、:hel）はできない。
var helpCommandNames = []string{"help", "h"}

// keysCommandName は、キーの一覧を出すコマンドの名前（:keys {接頭辞}。名前は仮）である。
const keysCommandName = "keys"

// helpTitle と keyListTitle は、ヘルプとキーの一覧のタブの名前である（仮）。
const (
	helpTitle    = "[ヘルプ]"
	keyListTitle = "[キーの一覧]"
)

// addHelpCommands は、コマンドラインの表に :help、:h、:keys を足す。
// 拡張機能が同じ ID のコマンドを宣言していれば、本体のコマンドを優先し、誤りを返す（addExtManagerCommand と同じ）。
func addHelpCommands(cmds map[string]string) []error {
	var errs []error
	for _, name := range append(slices.Clone(helpCommandNames), keysCommandName) {
		if prev, ok := cmds[name]; ok {
			errs = append(errs, fmt.Errorf("拡張機能 %s のコマンド %s は本体の :%s と重なるので、コマンドラインからは呼べない", prev, name, name))
		}
		cmds[name] = helpExtension
	}
	return errs
}

// helpAction は、ref が :help、:keys、キーの一覧のキー（<leader>l? など）なら、それを行い、true と誤りを返す。
// それ以外の操作なら false を返す。text は、コマンドラインから呼んだときの引数である。
// bs は、操作を呼んだバッファである。出したポップアップへフォーカスが移ったら command.ErrBufferSwitched を返し、
// マクロの再生の残りをポップアップのバッファで続けさせる（navigator.Navigate の <Tab> と同じ）。
func (e *Editor) helpAction(bs *bufferState, ref editcmd.Ref, text string) (bool, error) {
	var err error
	switch {
	case ref.Extension == helpExtension && slices.Contains(helpCommandNames, ref.ID):
		err = e.openHelp(text)
	case ref.Extension == helpExtension && ref.ID == keysCommandName:
		prefix, perr := editcmd.ParseKeysLeader(strings.TrimSpace(text), e.leader)
		if perr != nil {
			return true, fmt.Errorf("E475: 無効な引数です: %s", text)
		}
		err = e.openKeyList("", prefix)
	case ref.Provider() && strings.HasPrefix(ref.ID, input.KeyListPrefix):
		group, prefix, ok := input.ParseKeyListID(ref.ID)
		if !ok {
			return true, fmt.Errorf("内部の誤り: キーの一覧の操作 %q を読めない", ref.ID)
		}
		err = e.openKeyList(group, prefix)
	default:
		return false, nil
	}
	if err == nil && e.cur != bs {
		err = command.ErrBufferSwitched
	}
	return true, err
}

// bufferTitle は、ステータス行に出すバッファの名前（パス。無ければファイルでないバッファの名前。どちらも無ければ空）を返す。
func bufferTitle(bs *bufferState) string {
	if bs.path != "" {
		return bs.path
	}
	return bs.title
}

// helpText は、語を付けない :help で開く文書である。docs/usage.md の後に、本体のキーの節（helpKeyLines）と、
// 設定ファイルの Ex コマンドの別名の節（FR-150。足した別名があるときだけ）と、
// 読み込んだ拡張機能の操作の節（宣言ファイルの contributes の ID、種類、キー、description）を足す。コマンドの ID は : を付けて書く。
// 拡張機能のキーの <Leader> は、キーの一覧と同じく設定の leader に置き換えて出す。
//
// req: FR-150
func (e *Editor) helpText() string {
	var sb strings.Builder
	sb.WriteString(strings.TrimRight(docs.Usage, "\n"))
	sb.WriteString("\n\n## 本体のキー\n\n")
	sb.WriteString("本体の既定のキーと、LSP と DAP の操作の既定のキーの一覧である（キーの一覧の説明文と同じ）。")
	sb.WriteString("括弧の中はモード（n はノーマル、v はビジュアル、o はオペレーターの後）である。\n\n")
	sb.WriteString(strings.Join(helpKeyLines(e.keymap), "\n"))
	sb.WriteString("\n")
	if added := e.aliases.Added(); len(added) > 0 {
		sb.WriteString("\n## 設定ファイルの Ex コマンドの別名\n\n")
		sb.WriteString("設定ファイルの commandAliases で足した別名である。括弧の中は、打てる最も短い省略形である。\n\n")
		for _, a := range added {
			fmt.Fprintf(&sb, "- `:%s`: `:%s` の別名（`:%s`）\n", a.Name, a.Target, a.Name[:a.Min])
		}
	}
	var lines []string
	doubled := e.extensionLineKeys()
	for _, s := range e.cfg.Extensions {
		m := s.Manifest
		groups := []struct {
			kind string
			cs   []ext.Contribution
			// colon は、ID の前に : を付けて書くことを表す。コマンドはコマンドラインから :ID で呼ぶので、
			// 本体の Ex コマンドと同じく :ID の形で書き、:help :ID でも :help ID でも引けるようにする（PR #309 のレビューの必須 1）。
			colon string
		}{
			{"オペレーター", m.Contributes.Operators, ""},
			{"モーション", m.Contributes.Motions, ""},
			{"テキストオブジェクト", m.Contributes.TextObjects, ""},
			{"コマンド", m.Contributes.Commands, ":"},
		}
		for _, g := range groups {
			for _, c := range g.cs {
				line := fmt.Sprintf("- `%s%s`（拡張機能 %s の%s", g.colon, c.ID, m.ID, g.kind)
				if c.Keys != "" {
					keys := c.Keys
					if ks, err := editcmd.ParseKeysLeader(c.Keys, e.leader); err == nil {
						keys = editcmd.KeysString(ks)
					}
					line += fmt.Sprintf("。キーは `%s`", keys)
				}
				if ds := doubled[editcmd.Ref{ID: c.ID, Extension: m.ID}]; len(ds) > 0 {
					var labels []string
					for _, d := range ds {
						labels = append(labels, editcmd.KeysString(d.Keys))
					}
					line += fmt.Sprintf("、行を対象にするキーは `%s`", strings.Join(labels, "`、`"))
				}
				line += "）"
				if c.Description != "" {
					line += ": " + c.Description
				}
				lines = append(lines, line)
			}
		}
	}
	if len(lines) > 0 {
		sb.WriteString("\n## 読み込んだ拡張機能の操作\n\n")
		sb.WriteString("本体が起動したときに読んだ宣言ファイルの contributes の一覧である。説明は宣言ファイルの description による。\n\n")
		sb.WriteString(strings.Join(lines, "\n"))
		sb.WriteString("\n")
	}
	return sb.String()
}

// extensionLineKeys は、拡張機能のオペレーターを重ねて行を対象にするキー（input.Keymap.LineBindings）を、操作ごとに返す。
// 設定の keymap が上書きしたものも含める（宣言のキーと同じく、上書きの有無によらず出す）。
//
// req: FR-456
func (e *Editor) extensionLineKeys() map[editcmd.Ref][]input.Binding {
	out := map[editcmd.Ref][]input.Binding{}
	active, overridden := e.keymap.LineBindings()
	for _, b := range append(active, overridden...) {
		if !b.User && !b.Ref.Builtin() && !b.Ref.Provider() {
			out[b.Ref] = append(out[b.Ref], b)
		}
	}
	return out
}

// helpKeyLines は、:help の「本体のキー」の節の行を、キーの表記の順（compareKeyLabels）に返す。
// 1 つのキーの表記に 1 行で、モードごとの説明を並べる（- `x`: 選択を消す（v）。カーソルの文字を消す（n））。
// オペレーターを重ねて行を対象にするキー（dd。input.Keymap.LineBindings）も 1 行にする（FR-456）。
// 他のキーの接頭辞になるノーマルモードのキー（s、g、<Space>）には、続くキーと、一覧を出すキーがあればそれ（s?）を添える。
//
// req: FR-456
func helpKeyLines(km *input.Keymap) []string {
	keys := helpKeys(km)
	lines := make([]string, len(keys))
	for i, k := range keys {
		lines[i] = fmt.Sprintf("- `%s`: %s", k.label, k.text())
	}
	return lines
}

// helpKeyWord は、本体のキー 1 つの表記と、モードごとの説明（Markdown）と、続くキーである。
type helpKeyWord struct {
	label       string
	descs, next []string
	// list は、表記の後に ? を打つと、続くキーの一覧が出ることを表す。
	list bool
}

// text は、説明を 1 行に並べる。
func (k helpKeyWord) text() string {
	parts := slices.Clone(k.descs)
	if len(k.next) > 0 {
		next := "続くキーは `" + strings.Join(k.next, "`、`") + "`"
		if k.list {
			next += fmt.Sprintf("（`%s?` で一覧）", k.label)
		}
		parts = append(parts, next)
	}
	return strings.Join(parts, "。")
}

// helpKeys は、本体のキーを、キーの表記の順（compareKeyLabels）に返す（helpKeyLines、listHelpWords）。
//
// req: FR-456
func helpKeys(km *input.Keymap) []helpKeyWord {
	descs := map[string][]string{}
	next := map[string][]string{}
	// add は、本体のキーの登録 b の説明を足す。本体のキーでなければ false を返す。
	add := func(b input.Binding) bool {
		// 設定の keymap に操作の ID で書いた割り当て（b.User）は、本体のキーではないので出さない。
		if b.User || !b.Ref.Builtin() && !b.Ref.Provider() && !b.Ref.CommandLine() || strings.HasPrefix(b.Ref.ID, input.KeyListPrefix) {
			return false
		}
		label := editcmd.KeysString(b.Keys)
		descs[label] = append(descs[label], fmt.Sprintf("%s（%s）", b.Description, modeLetters(b.Modes)))
		return true
	}
	// オペレーターを重ねたキー（dd）。Keymap の登録ではなく、続くキーの一覧（d?）を出す接頭辞も作らないので、下の続くキーには足さない。
	active, overridden := km.LineBindings()
	for _, b := range append(active, overridden...) {
		add(b)
	}
	// 設定の keymap の操作が取り除いた既定のキー（Overridden）も、本体のキーとして出す。
	for _, b := range append(km.Bindings(), km.Overridden()...) {
		if !add(b) || b.Modes&input.MapNormal == 0 {
			continue
		}
		for n := 1; n < len(b.Keys); n++ {
			p, c := editcmd.KeysString(b.Keys[:n]), editcmd.KeysString(b.Keys[:n+1])
			if !slices.Contains(next[p], c) {
				next[p] = append(next[p], c)
			}
			if _, ok := descs[p]; !ok {
				descs[p] = nil
			}
		}
	}
	// Parser が表を引く前に読むキー（q、@、.、" など）も足す。:help q が :q でなくマクロの記録に当たるようにする（#233）。
	// 引数の名前（{レジスター}）の前までを見出しのキーにし、引数を含む形は説明に添える。
	for _, k := range input.ParserKeys() {
		short, _, _ := strings.Cut(k.Keys, "{")
		if short == "" {
			short = k.Keys
		}
		desc := fmt.Sprintf("%s（%s）", k.Description, modeLetters(k.Modes))
		if short != k.Keys {
			desc += fmt.Sprintf("。`%s` と打つ", k.Keys)
		}
		descs[short] = append(descs[short], desc)
	}
	labels := make([]string, 0, len(descs))
	for l := range descs {
		labels = append(labels, l)
	}
	slices.SortFunc(labels, compareKeyLabels)
	out := make([]helpKeyWord, len(labels))
	for i, l := range labels {
		slices.SortFunc(next[l], compareKeyLabels)
		out[i] = helpKeyWord{label: l, descs: descs[l], next: next[l]}
		// それ自体が操作の接頭辞（d、gc）の後の ? は、検索の入力などになり、一覧は出ない。
		if ks, err := editcmd.ParseKeys(l + "?"); err == nil {
			b, ok := km.Lookup(input.MapNormal, ks)
			out[i].list = ok && strings.HasPrefix(b.Ref.ID, input.KeyListPrefix)
		}
	}
	return out
}

// namesOnly は、表の列 cell が `…` の名前を並べただけ（`:w`、`:write`（`:w`）、`<C-]>` か `<leader>lD`）かを返す。
// 名前の外に文が書かれた列（`dw`、`x` など、名前を省略した削除）は、その名前の定義の行として扱わない。
func namesOnly(cell string) bool {
	rest := cell
	for {
		i := strings.IndexByte(rest, '`')
		if i < 0 {
			break
		}
		j := strings.IndexByte(rest[i+1:], '`')
		if j < 0 {
			return false
		}
		rest = rest[:i] + " " + rest[i+1+j+1:]
	}
	return strings.Trim(rest, " 、/（）()か") == "" && strings.Contains(cell, "`")
}

// codeSpans は、Markdown の行 l の `…` の中身を、左から順に返す。“ ` “ のように 2 つ以上の ` で囲んだものも扱う。
func codeSpans(l string) []string {
	var out []string
	for {
		i := strings.IndexByte(l, '`')
		if i < 0 {
			return out
		}
		n := 1
		for i+n < len(l) && l[i+n] == '`' {
			n++
		}
		fence := l[i : i+n]
		rest := l[i+n:]
		j := strings.Index(rest, fence)
		if j < 0 {
			return out
		}
		out = append(out, strings.TrimSpace(rest[:j]))
		l = rest[j+n:]
	}
}

// keySource は、キーの一覧の行の出どころである。
type keySource int

const (
	// sourceBuiltin は、本体の既定のキー（LSP と DAP の既定のキーと、回数などの Parser が先に読むキーを含む）である。
	sourceBuiltin keySource = iota
	// sourceUser は、利用者のキーマップ（設定の keymap）である。
	sourceUser
	// sourceExtension は、拡張機能の宣言ファイルの contributes である。
	sourceExtension
)

// keyRow は、キーの一覧の 1 行である。表示の文字列（keyListLines）とは別に、キーの列と操作を持つ。
// 一覧の部品（基本設計 1.4）で選んだキーを実行するとき（selectKeyRow）と、拡張機能が本体のキーの一覧を問い合わせるとき（FR-107）に使う。
type keyRow struct {
	// Keys は、キーの列である。Parser が先に読むキー（{回数} など）では nil で、Label だけを持つ。
	Keys []editcmd.Key
	// Label は、キーの表記である（editcmd.KeysString。{回数} のような引数の名前を含むことがある）。
	Label string
	// Modes は、キーが効くモードである。CommandLine は、利用者のキーマップのコマンドラインモードの項目であることを表す。
	Modes       input.MapMode
	CommandLine bool
	// Source は出どころで、Extension は sourceExtension のときの拡張機能の ID である。
	Source    keySource
	Extension string
	// Kind と Ref は、キーマップの登録の操作である。利用者のキーマップの行では使わない。
	Kind input.BindingKind
	Ref  editcmd.Ref
	// Line は、オペレーターを重ねて行を対象にするキー（dd）の行であることを表す（input.Binding.Line）。
	// Kind と Ref はオペレーターの行（d）と同じなので、同じ操作の行をまとめるときは、これも比べて見分ける。
	Line bool
	// RHS は、利用者のキーマップの展開先のキーの列である。
	RHS []editcmd.Key
	// Description は、説明文である。
	Description string
	// Overridden は、利用者のキーマップが、同じキーの列かその手前の部分（s に対する sa など）を割り当てていて、
	// この行の操作が効かないモードの集合である。0 なら上書きされていない。
	// キーマップの展開は次のキーを待たないので、手前の部分を割り当てると、続くキーは打てなくなる（docs/usage.md。#233）。
	Overridden input.MapMode
}

// openKeyList は、接頭辞 prefix で始まるキーと、分類 group（input.KeyGroupLSP など。空なら無し）の操作のキーの一覧を出す。
// どちらも空なら、すべてのキーを用途ごとの見出しで分けて出し、カーソルを最初のキーの行に置く（keylist.go。FR-463）。
// 見出しと空の行の <CR> では何もしない。該当するキーが無ければ誤りを返す。
//
// req: FR-90, FR-463
func (e *Editor) openKeyList(group string, prefix []editcmd.Key) error {
	var head string
	var lines []string
	var at []*keyRow // 行ごとの、<CR> で実行するキー。見出しと空の行では nil
	var headings []int
	if group == "" && len(prefix) == 0 {
		rows := append(e.collectKeyRows("", nil), e.parserKeyRows()...)
		head = fmt.Sprintf("キーの一覧（すべて。%d 件）。<CR> で実行、{ } で見出しへ、q で閉じる", len(rows))
		lines, at, headings = groupedKeyLines(groupKeyRows(rows), ui.PopupTextWidth(e.renderer.Width), e.scratchTabWidth())
	} else {
		rows := e.keyRows(group, prefix)
		if len(rows) == 0 {
			return fmt.Errorf("%s で始まるキーはありません", editcmd.KeysString(prefix))
		}
		head, lines = keyListLines(group, prefix, rows)
		for i := range rows {
			at = append(at, &rows[i])
		}
	}
	f := &floatState{floatContent: &floatContent{kind: floatList}, title: head, scratch: true, center: true, focused: true, closeOnQ: true}
	f.bs = e.newPopupBuffer(keyListTitle, strings.Join(lines, "\n"), "", true)
	f.rows = make([]floatRow, len(lines))
	f.onSelect = func(i int) {
		if at[i] != nil {
			e.selectKeyRow(*at[i])
		}
	}
	if len(headings) > 0 {
		e.setPopupDecorations(f.bs, headingDecorations(lines, headings))
		f.bs.state.SetCursor(buffer.Position{Line: headings[0] + 1})
		f.grouped, f.groupedLine = true, headings[0]+1
	}
	e.openFloat(f)
	return nil
}

// selectKeyRow は、キーの一覧で選んだ行 r のキーを、ポップアップを閉じてから、そのキーを打ったのと同じく実行する（FR-90。#236）。
// 利用者のキーマップを通すので、設定の keymap が上書きした本体の行を選ぶと、上書きした方（打ったときに効く方）を実行する
// （PR #230 の未確認事項へのこの PR の決定）。ノーマルモードのキーでない行（インサートモードだけのキーなど）と、
// 操作の表に無い Parser のキー（回数、レジスター、マクロ、ドットリピート、do と dp）は、実行せずに理由を知らせる。
//
// req: FR-90
func (e *Editor) selectKeyRow(r keyRow) {
	e.closeFloat(true)
	switch {
	case len(r.Keys) == 0:
		e.message = infoMessage(fmt.Sprintf("%s は操作の表に無いキー（回数、レジスター、マクロなど）なので、一覧からは実行できません", r.Label))
		return
	case r.CommandLine || r.Modes&input.MapNormal == 0:
		e.message = infoMessage(fmt.Sprintf("%s はノーマルモードのキーではないので、一覧からは実行できません", r.Label))
		return
	}
	// 選んだ <CR> はマクロに記録されている（popupStateKey）ので、選んだキーは記録せずに渡す。再生では <CR> がもう一度選ぶ。
	e.noRecord = true
	defer func() { e.noRecord = false }()
	for _, k := range r.Keys {
		e.feedMapped(e.remap.feedTagged(e.mapMode(), k))
		if e.suspension() != nil {
			return
		}
	}
	e.feedMapped(e.remap.flushTagged())
}

// keyRows は、接頭辞 prefix で始まるキーと、分類 group の操作のキーの一覧の行（collectKeyRows）を、キーの表記の順に並べて返す（基本設計 7.2）。
//
// 並びは、キーの表記を大文字と小文字を区別せずに比べた順（同じなら小文字が先）で、キーの一覧の操作（? の行）は末尾に回す。
// prefix と group が空なら、Parser が先に読むキー（parserKeyRows）を、さらにその後に置く。
//
// req: FR-90
func (e *Editor) keyRows(group string, prefix []editcmd.Key) []keyRow {
	rows := e.collectKeyRows(group, prefix)
	slices.SortStableFunc(rows, func(a, b keyRow) int {
		ak, bk := strings.HasPrefix(a.Ref.ID, input.KeyListPrefix), strings.HasPrefix(b.Ref.ID, input.KeyListPrefix)
		if ak != bk {
			if ak {
				return 1
			}
			return -1
		}
		return compareKeyLabels(a.Label, b.Label)
	})
	if len(prefix) == 0 && group == "" {
		rows = append(rows, e.parserKeyRows()...)
	}
	return rows
}

// parserKeyRows は、Parser が表を引く前に読むキー（回数、レジスター、マクロ、ドットリピート。input.ParserKeys）の行を返す。
//
// これらのキーも、設定の keymap が割り当てれば効かなくなるので、効かないモードを Overridden に入れる（ほかの行と同じ。collectKeyRows）。
//
//   - 右辺をキーの列で書いた設定は、Parser より前に展開するので、同じキーか、その手前の部分（do に対する d）を割り当てたモードで効かない。
//     qa のような長い列を割り当てても、qb は記録を始めるので、q は効くとみなす。{回数} は、1 から 9 のすべてを割り当てたときだけ効かない
//   - 右辺に操作の ID を書いた設定は、do と dp と、その手前の d に割り当てたときに効かない（q や " には割り当てられない。
//     input.Keymap.Bind）。d に元と同じ delete を割り当て直したときは、続く o と p を今までどおり読むので効く
//
// req: FR-90
func (e *Editor) parserKeyRows() []keyRow {
	var rows []keyRow
	for _, k := range input.ParserKeys() {
		row := keyRow{Label: k.Keys, Modes: k.Modes, Description: k.Description}
		seqs := []string{helpArgCut(k.Keys)}
		if seqs[0] == "" {
			seqs = strings.Split("123456789", "")
		}
		for mode, mm := range map[mapMode]input.MapMode{mapNormal: input.MapNormal, mapVisual: input.MapVisual} {
			// works は、どれかのキーの列が、今も Parser に届くことを表す。
			works := slices.ContainsFunc(seqs, func(s string) bool {
				keys := editcmd.MustParseKeys(s)
				return !slices.ContainsFunc(e.userLHS(mode), func(lhs []editcmd.Key) bool { return hasKeyPrefix(keys, lhs) }) &&
					(mm != input.MapNormal || !e.userAction(keys))
			})
			if !works {
				row.Overridden |= k.Modes & mm
			}
		}
		rows = append(rows, row)
	}
	return rows
}

// userLHS は、設定の keymap のうち、右辺をキーの列で書いた項目の、モード mode の左辺を返す。
func (e *Editor) userLHS(mode mapMode) [][]editcmd.Key {
	if e.remap == nil {
		return nil
	}
	var out [][]editcmd.Key
	for _, m := range e.remap.maps[mode] {
		out = append(out, m.lhs)
	}
	return out
}

// userAction は、設定の keymap が、ノーマルモードの 2 つのキーの列 keys（do、dp）か、その最初のキー（d）に別の操作か Ex コマンドを
// 割り当てたために、keys が元の操作にならないかを返す。
func (e *Editor) userAction(keys []editcmd.Key) bool {
	if len(keys) != 2 {
		return false
	}
	if b, ok := e.keymap.Lookup(input.MapNormal, keys); ok && b.User {
		return true
	}
	b, ok := e.keymap.Lookup(input.MapNormal, keys[:1])
	return ok && b.User && (!b.Ref.Builtin() || b.Ref.ID != "delete")
}

// collectKeyRows は、接頭辞 prefix で始まるキーと、分類 group の操作のキーの行を、登録した順
// （本体の操作の表、拡張機能の宣言、行を対象にするキー、設定が取り除いた既定のキー、設定の keymap の順）に返す。
//
// 行は次の 2 つから作る。
//
//   - キーマップ（本体の既定のキー、LSP と DAP の既定のキー、拡張機能の contributes のキー）と、オペレーターを重ねて行を対象にするキー
//     （dd、guu、gugu。input.Keymap.LineBindings。出どころはオペレーターの登録と同じ。FR-456）。説明は input.Binding.Description で、
//     拡張機能の項目に説明文が無ければ操作の ID を出す。group が空でなければ、その分類の LSP か DAP の操作のキー（K、gq、<C-]> など）も、
//     接頭辞で始まらなくても出す（input.ProviderGroup。#227 のオーケストレータの決定）
//   - 利用者のキーマップ（設定の keymap）。右辺をキーの列で書いた項目の説明は展開先のキーの列である。説明文を書く項目は設定に足していない（仮）。
//     右辺に操作の ID を書いた項目（input.Binding.User。FR-126）はキーマップに登録してあり、出どころを「設定」、説明を操作の表の説明文にする。
//     その項目が取り除いた既定のキー（input.Keymap.Overridden）は、取り除いたモードを Overridden にして出す
//
// 利用者のキーマップが本体か拡張機能のキーと同じキーの列か、その手前の部分を同じモードで割り当てていれば、その行の Overridden に
// そのモードを入れる（効くのは利用者のキーマップ。#233）。
//
// req: FR-90, FR-456
func (e *Editor) collectKeyRows(group string, prefix []editcmd.Key) []keyRow {
	var rows []keyRow
	user := map[input.MapMode][][]editcmd.Key{
		input.MapNormal: e.userLHS(mapNormal), input.MapVisual: e.userLHS(mapVisual), input.MapInsert: e.userLHS(mapInsert),
	}
	lineActive, lineOverridden := e.keymap.LineBindings()
	overridden := append(e.keymap.Overridden(), lineOverridden...)
	bindings := slices.Concat(e.keymap.Bindings(), lineActive, overridden)
	for i, b := range bindings {
		inGroup := group != "" && b.Ref.Provider() && input.ProviderGroup(b.Ref.ID) == group
		if !hasKeyPrefix(b.Keys, prefix) && !inGroup {
			continue
		}
		row := keyRow{
			Keys: b.Keys, Label: editcmd.KeysString(b.Keys), Modes: b.Modes,
			Kind: b.Kind, Ref: b.Ref, Line: b.Line, Description: b.Description,
		}
		switch {
		case b.User:
			// 設定の keymap に操作の ID で書いた割り当て（FR-126）。説明文は操作の表の説明文である。
			row.Source = sourceUser
		case !b.Ref.Builtin() && !b.Ref.Provider() && !b.Ref.CommandLine():
			row.Source, row.Extension = sourceExtension, b.Ref.Extension
			if row.Description == "" {
				row.Description = b.Ref.ID
			}
		}
		if i >= len(bindings)-len(overridden) {
			// 設定の keymap の操作が取り除いた登録（input.Keymap.Overridden）。取り除いたモードでは設定が効く。
			row.Overridden = b.Modes
		}
		for mm, lhss := range user {
			if b.Modes&mm != 0 && slices.ContainsFunc(lhss, func(lhs []editcmd.Key) bool { return hasKeyPrefix(b.Keys, lhs) }) {
				row.Overridden |= mm
			}
		}
		rows = append(rows, row)
	}
	if r := e.remap; r != nil {
		for _, mode := range []mapMode{mapNormal, mapVisual, mapInsert, mapCommandLine} {
			for _, m := range r.maps[mode] {
				if !hasKeyPrefix(m.lhs, prefix) {
					continue
				}
				row := keyRow{
					Keys: m.lhs, Label: editcmd.KeysString(m.lhs), Source: sourceUser, RHS: m.rhs,
					Description: "→ " + editcmd.KeysString(m.rhs), CommandLine: mode == mapCommandLine,
				}
				switch mode {
				case mapNormal:
					row.Modes = input.MapNormal
				case mapVisual:
					row.Modes = input.MapVisual
				case mapInsert:
					row.Modes = input.MapInsert
				case mapNone, mapCommandLine:
				}
				rows = append(rows, row)
			}
		}
	}
	return rows
}

// compareKeyLabels は、キーの表記を、大文字と小文字を区別せずに比べ、同じなら小文字を先にする順で比べる（<Space>ld、<Space>lD、<Space>le の順）。
func compareKeyLabels(a, b string) int {
	if c := strings.Compare(strings.ToLower(a), strings.ToLower(b)); c != 0 {
		return c
	}
	return -strings.Compare(a, b)
}

// keyListLines は、キーの一覧の行 rows を、列をそろえた 1 行ずつの文字列にし、一覧の見出しと一緒に返す。
// 列はキー、モード（n、v、o、i、c）、出どころ（本体、設定、拡張機能の ID）、説明文の順である。
func keyListLines(group string, prefix []editcmd.Key, rows []keyRow) (head string, lines []string) {
	switch {
	case group != "":
		head = fmt.Sprintf("%s のキーの一覧（%s で始まるものと %s の操作。%d 件）", strings.ToUpper(group), editcmd.KeysString(prefix), strings.ToUpper(group), len(rows))
	case len(prefix) > 0:
		head = fmt.Sprintf("キーの一覧（%s で始まるもの。%d 件）", editcmd.KeysString(prefix), len(rows))
	default:
		head = fmt.Sprintf("キーの一覧（すべて。%d 件）", len(rows))
	}
	head += "。<CR> で実行、q か <Esc> で閉じる"
	cells := make([][3]string, len(rows))
	width := [3]int{}
	for i, r := range rows {
		origin := "本体"
		switch r.Source {
		case sourceUser:
			origin = "設定"
		case sourceExtension:
			origin = "拡張機能 " + r.Extension
		case sourceBuiltin:
		}
		cells[i] = [3]string{r.Label, r.modeColumn(), origin}
		for j, c := range cells[i] {
			width[j] = max(width[j], ui.StringWidth(c, 8))
		}
	}
	pad := func(s string, w int) string { return s + strings.Repeat(" ", w-ui.StringWidth(s, 8)+2) }
	lines = make([]string, len(rows))
	for i, r := range rows {
		lines[i] = strings.TrimRight(pad(cells[i][0], width[0])+pad(cells[i][1], width[1])+pad(cells[i][2], width[2])+r.describe(), " ")
	}
	return head, lines
}

// modeColumn は、行の効くモードを、n、v、o、i、c の文字の列にする。
func (r keyRow) modeColumn() string {
	if r.CommandLine {
		return modeLetters(r.Modes) + "c"
	}
	return modeLetters(r.Modes)
}

// fullyOverridden は、設定の keymap が上書きして、行の操作がどのモードでも効かないかを返す。
// 設定のコマンドラインモードの行は Modes が 0 で、上書きされない。
func (r keyRow) fullyOverridden() bool { return r.Modes != 0 && r.Overridden == r.Modes }

// describe は、行の説明文に、設定の keymap が上書きした行なら、その印を付けて返す。
func (r keyRow) describe() string {
	switch {
	case r.fullyOverridden():
		return r.Description + "（設定の keymap が優先）"
	case r.Overridden != 0:
		// 一部のモードだけを上書きしたとき（{"normal": {"gq": …}} の gq の n）は、上書きしたモードを書く（#233）。
		return r.Description + fmt.Sprintf("（%s では設定の keymap が優先）", modeLetters(r.Overridden))
	}
	return r.Description
}

// hasKeyPrefix は、keys が prefix で始まるかを返す。
func hasKeyPrefix(keys, prefix []editcmd.Key) bool {
	return len(keys) >= len(prefix) && slices.Equal(keys[:len(prefix)], prefix)
}

// modeLetters は、モードの集合を n、v、o、i の文字の列にする。
func modeLetters(m input.MapMode) string {
	var sb strings.Builder
	for _, x := range []struct {
		mode input.MapMode
		c    byte
	}{{input.MapNormal, 'n'}, {input.MapVisual, 'v'}, {input.MapOperatorPending, 'o'}, {input.MapInsert, 'i'}} {
		if m&x.mode != 0 {
			sb.WriteByte(x.c)
		}
	}
	return sb.String()
}

// addKeyListBindings は、ノーマルモードのキーの登録の接頭辞のうち、それ自体は操作でないもの（<Space>、<Space>l、g、<C-w> など）に、
// ? を続けたキーの一覧の操作（input.KeyListBinding）を足す（基本設計 7.2。仮）。
// 接頭辞は、km の登録（本体、LSP と DAP、拡張機能）と、利用者のキーマップ remap の左辺から集める。
// 既に登録のあるキーの列（既定の <leader>l? など）と、Parser が先に読むキーで始まるものは足さない。
// g? は Vim の rot13 のオペレーターと重なるが、本体に rot13 は無い（docs/vim-differences.md）。
//
// req: FR-90
func addKeyListBindings(km *input.Keymap, remap *remapper) {
	var seqs [][]editcmd.Key
	for _, b := range km.Bindings() {
		if b.Modes&input.MapNormal != 0 {
			seqs = append(seqs, b.Keys)
		}
	}
	userLHS := map[string]bool{}
	if remap != nil {
		for _, m := range remap.maps[mapNormal] {
			seqs = append(seqs, m.lhs)
			userLHS[editcmd.KeysString(m.lhs)] = true
		}
	}
	prefixes := map[string][]editcmd.Key{}
	for _, s := range seqs {
		for n := 1; n < len(s); n++ {
			prefixes[editcmd.KeysString(s[:n])] = s[:n]
		}
	}
	names := make([]string, 0, len(prefixes))
	for name := range prefixes {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		p := prefixes[name]
		if _, ok := km.Lookup(input.MapNormal, p); ok || userLHS[name] {
			continue
		}
		// 既にあるキーの列（既定の <leader>l?）と先に読むキーは、Bind が断る。断られたら足さない。
		_ = km.Bind(input.KeyListBinding(p, "", name+" で始まるキーの一覧"))
	}
}
