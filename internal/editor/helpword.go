package editor

import (
	"cmp"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/piplupflipper/vi-imitation/docs"
	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/internal/command"
	"github.com/piplupflipper/vi-imitation/internal/command/ex"
	"github.com/piplupflipper/vi-imitation/internal/config"
	"github.com/piplupflipper/vi-imitation/internal/editcmd"
	"github.com/piplupflipper/vi-imitation/internal/input"
	"github.com/piplupflipper/vi-imitation/internal/option"
)

// 1 語の説明（FR-459。基本設計 7.2 の「語の説明」）を、キーの登録、Ex コマンドの表、設定の表、操作の表、拡張機能の宣言と、
// docs/usage.md の表から作る処理。
//
// 使い方: Editor.helpPage に語を渡すと、説明（helpPage）が返る。窓の幅に合わせた行にするのは helpPage.layout（helpview.go）、
// 窓に出すのは Editor.openHelp（helpnav.go）である。helpPage と layout は窓に触らないので、窓の外（一覧のプレビュー）からも使える。
//
// 材料（helpSource）は、起動した後に変わらないので、初めて使うときに 1 回だけ作る。設定の今の値だけは、説明を作るたびに読む。
// 材料（helpSource）は Editor を持たず、要る値を、作るときに helpInput で受け取る。ただし、設定の今の値は、説明を作るたびに、
// 関数 helpInput.optionValue を通して Editor の編集の状態から読む。このため、説明を作る処理（helpSource.entries など）は、
// イベントループの goroutine からだけ呼ぶ（基本設計 2.1「並行処理の方針」）。

// helpInput は、語の説明の材料を作るのに要る、本体の値である（newHelpSource）。optionValue が返す値のほかは、起動した後に変わらない。
type helpInput struct {
	// text は、使い方の文書である（Editor.helpText）。
	text string
	// rows は、キーの一覧の全部の行（Editor.keyRows）、commands は、コマンドの一覧（Editor.listCommands）である。
	rows     []keyRow
	commands []ext.ListCommand
	// manifests は、読み込んだ拡張機能の宣言ファイルの内容である（Config.Extensions の Manifest）。
	manifests []ext.Manifest
	// exCommands と aliases は、コマンドラインから呼べる拡張機能のコマンドの表と、Ex コマンドの別名の表である（Editor の同じ名前のフィールド）。
	exCommands map[string]string
	aliases    *ex.Aliases
	helpKeymap
	// optionValue は、設定の項目の今の値を返す。説明を作るたびに呼ぶ。実体は Editor.helpOptionValue で、呼ぶたびに、
	// エディタ全体の設定の値（Editor.options）か、カーソルのあるタブの設定の値を読む。どちらも排他制御の無い編集の状態なので、
	// イベントループの goroutine からだけ呼べる（基本設計 2.1「並行処理の方針」）。
	optionValue func(option.Def) option.Value
}

// helpKeymap は、キーの列の表記を読むのに要る値である。
type helpKeymap struct {
	keymap *input.Keymap
	// leader は、<Leader> を置き換えたキーの列である（Editor.leader）。
	leader []editcmd.Key
	// effects は、設定の keymap の下でキーが元の操作になるかの判定である（keyeffect.go）。
	effects *keyEffects
}

// helpSource は、語の説明の材料である。
type helpSource struct {
	helpKeymap
	// optionValue は、設定の項目の今の値を返す。イベントループの goroutine からだけ呼べる（helpInput.optionValue）。
	optionValue func(option.Def) option.Value

	usage *helpDoc
	docs  map[string]*helpDoc
	// marks は、節の印の語（helpWordsMark）から、usage の見出しの添字を引く表である。
	marks map[string][]int
	// keys は、キーの一覧の行（Editor.keyRows）を、キーの表記で引く表である。並びは、効く行、ノーマルモードの行が先である。
	keys map[string][]keyRow
	// next は、ノーマルモードのキーの途中までの表記（s、g、<Space>l）から、続くキーまでの表記を引く表である。
	next map[string][]string
	// chars は、文字の引数を取る登録を、操作で引く表である。
	chars map[editcmd.Ref]bool
	// ops は、本体の操作と拡張機能の操作（コマンドを含む）を、種類の順（本体の操作の表の順、宣言の順）に並べたものである。
	ops []helpOp
	// commands は、コマンドの一覧（listCommands）と、文書の表にだけあるコマンド（:!、:read）である。
	commands []helpCommand
	// commandRows、optionRows、settingRows は、文書の表の行を名前で引く表である。
	commandRows, optionRows, settingRows map[string]helpRow
	// vimOptions は、設定の正規の名前から、:set の Vim の名前を、長い順に引く表である。
	vimOptions map[string][]string
	// defaults は、既定のキー（本体と拡張機能の登録と、Parser が先に読むキー。設定が上書きしたものを含む）の表記から、
	// その操作（helpRowID。Parser が先に読むキーでは、その表記）を引く表である。
	defaults map[string][]string
}

// helpOp は、キーで呼べる操作 1 つ（本体の操作、拡張機能の contributes の項目）である。
type helpOp struct {
	id   string
	kind string // 種類の名前（モーション、オペレーター、テキストオブジェクト、操作、コマンド）
	desc string
	// extension は、宣言した拡張機能の ID である。本体の操作では空である。
	extension string
	modes     input.MapMode
	// keys は、既定のキーか設定で割り当てたキーのうち、効くものの表記である。declared は、宣言ファイルに書いたキーの表記で、
	// 設定が上書きしたものも含む。
	keys     []string
	declared string
}

// word は、操作を指すヘルプの語を返す。キーがあればキー、無ければコマンドの名前か ID である。
func (o helpOp) word() string {
	switch {
	case len(o.keys) > 0:
		return o.keys[0]
	case o.kind == helpKindCommand:
		return ":" + o.id
	}
	return o.id
}

// helpCommand は、Ex コマンド 1 つである。
type helpCommand struct {
	ext.ListCommand
	// target は、設定ファイルの別名（commandAliases）の付け替える先の名前である。別名でなければ空である。
	target string
	// provider は、LSP と DAP の操作の名前（:hover）であることを表す。
	provider bool
}

const helpKindCommand = "コマンド"

// helpSource は、語の説明の材料を返す。初めて呼んだときに作る。
func (e *Editor) helpSource() *helpSource {
	if e.help.source == nil {
		manifests := make([]ext.Manifest, len(e.cfg.Extensions))
		for i, x := range e.cfg.Extensions {
			manifests[i] = x.Manifest
		}
		e.help.source = newHelpSource(helpInput{
			text: e.helpText(), rows: e.keyRows("", nil), commands: e.listCommands(),
			manifests: manifests, exCommands: e.exCommands, aliases: e.aliases,
			helpKeymap: helpKeymap{keymap: e.keymap, leader: e.leader, effects: e.keyEffects()}, optionValue: e.helpOptionValue,
		})
	}
	return e.help.source
}

// helpOptionValue は、設定の項目 d の今の値を返す。範囲がバッファごとの項目では、カーソルのあるタブのものである。
func (e session) helpOptionValue(d option.Def) option.Value {
	if d.Scope != option.ScopeBuffer {
		return e.options.Get(d.Name)
	}
	if bs := e.tab(); bs != nil {
		return bs.option(d.Name)
	}
	return d.Default
}

// newHelpSource は、本体の値 in から、語の説明の材料を作る。
func newHelpSource(in helpInput) *helpSource {
	s := &helpSource{
		helpKeymap: in.helpKeymap, optionValue: in.optionValue,
		usage: newHelpDoc(usagePath, in.text), docs: map[string]*helpDoc{},
		keys: map[string][]keyRow{}, next: map[string][]string{}, chars: map[editcmd.Ref]bool{}, vimOptions: map[string][]string{},
		defaults: map[string][]string{},
	}
	s.usage.parse()
	s.docs[usagePath] = s.usage
	s.marks = s.usage.marks()
	byName := func(title string) map[string]helpRow {
		m := map[string]helpRow{}
		for _, r := range s.usage.rows(title) {
			for _, n := range r.names {
				// `:r !コマンド` のように引数を書いた名前は、コマンドの名前だけにする。
				if n, _, _ = strings.Cut(n, " "); n != "" {
					if _, ok := m[n]; !ok {
						m[n] = r
					}
				}
			}
		}
		return m
	}
	s.commandRows, s.optionRows, s.settingRows = byName(commandsSection), byName(optionsSection), byName(settingsSection)
	s.addKeys(in.rows)
	s.addOps(in.manifests)
	s.addCommands(in.commands, in.exCommands, in.aliases)
	for name, canon := range ex.VimOptionNames() {
		s.vimOptions[canon] = append(s.vimOptions[canon], name)
	}
	for _, names := range s.vimOptions {
		slices.SortFunc(names, func(a, b string) int { return cmp.Or(len(b)-len(a), strings.Compare(a, b)) })
	}
	return s
}

// addKeys は、キーの一覧の行 all と、続くキーを読む。
func (s *helpSource) addKeys(all []keyRow) {
	for _, r := range all {
		label := r.Label
		if len(r.Keys) == 0 {
			// Parser が先に読むキー（q{レジスター}）は、引数の前まで（q）で引く。{回数} はそのまま引く。
			label = cmp.Or(helpArgCut(label), label)
		}
		s.keys[label] = append(s.keys[label], r)
		if r.Source != sourceUser && !r.Line {
			s.defaults[label] = append(s.defaults[label], helpRowID(r))
		}
		if r.Modes&input.MapNormal == 0 || r.CommandLine || strings.HasPrefix(r.Ref.ID, input.KeyListPrefix) || r.Line {
			continue
		}
		for n := 1; n < len(r.Keys); n++ {
			p, c := editcmd.KeysString(r.Keys[:n]), editcmd.KeysString(r.Keys[:n+1])
			if !slices.Contains(s.next[p], c) {
				s.next[p] = append(s.next[p], c)
			}
		}
	}
	rank := func(r keyRow) int {
		n := 3 // どのモードでも、設定が上書きした
		switch works := r.Modes &^ r.Overridden; {
		case works&input.MapNormal != 0:
			n = 0
		case works&input.MapVisual != 0:
			n = 1
		case works != 0 || r.Modes == 0:
			n = 2
		}
		if n *= 2; len(r.Via) > 0 {
			n++ // 通る設定の行を先に置く
		}
		return n
	}
	for _, rows := range s.keys {
		slices.SortStableFunc(rows, func(a, b keyRow) int { return rank(a) - rank(b) })
	}
	for _, b := range append(s.keymap.Bindings(), s.keymap.Overridden()...) {
		if b.CharArgs() > 0 {
			s.chars[b.Ref] = true
		}
	}
}

// helpArgCut は、キーの表記 label の、引数の名前（{レジスター}）の前までを返す。
func helpArgCut(label string) string {
	short, _, _ := strings.Cut(label, "{")
	return short
}

// addOps は、本体の操作と、拡張機能の宣言 manifests の contributes の項目を読む。
func (s *helpSource) addOps(manifests []ext.Manifest) {
	keys := map[editcmd.Ref][]string{}
	for _, b := range s.keymap.Bindings() {
		label := editcmd.KeysString(b.Keys)
		ref := b.Ref
		if id, ok := input.CommandLineAction(ref.ID); ref.CommandLine() && ok {
			// <Leader>ln は、操作 rename のコマンドをコマンドラインに入れて止まる。操作 rename のキーとして扱う。
			ref = editcmd.Ref{ID: id, Extension: input.ProviderExtension}
		}
		dead := slices.ContainsFunc(s.keys[label], func(r keyRow) bool {
			return r.Ref == b.Ref && r.Modes == b.Modes && r.Overridden == r.Modes
		})
		if !dead && !slices.Contains(keys[ref], label) {
			keys[ref] = append(keys[ref], label)
		}
	}
	for _, a := range input.Actions(Operations()) {
		ref := editcmd.Ref{ID: a.ID}
		if a.Provider {
			ref.Extension = input.ProviderExtension
		}
		if n := len(s.ops); n > 0 && s.ops[n-1].id == a.ID {
			// ビジュアルモードでは選んだ範囲を取る操作（debug.evaluate と debug.watch）は、モードを合わせて 1 つの語にする。
			s.ops[n-1].modes |= a.Modes
			continue
		}
		s.ops = append(s.ops, helpOp{id: a.ID, kind: bindingKindName(a.Kind), desc: a.Description, modes: a.Modes, keys: keys[ref]})
	}
	for _, m := range manifests {
		for _, g := range []struct {
			kind string
			cs   []ext.Contribution
		}{
			{"オペレーター", m.Contributes.Operators},
			{"モーション", m.Contributes.Motions},
			{"テキストオブジェクト", m.Contributes.TextObjects},
			{helpKindCommand, m.Contributes.Commands},
		} {
			for _, c := range g.cs {
				desc := c.Description
				if desc == "" {
					desc = fmt.Sprintf("拡張機能 %s の%s", m.ID, g.kind)
				}
				o := helpOp{id: c.ID, kind: g.kind, desc: desc, extension: m.ID, keys: keys[editcmd.Ref{ID: c.ID, Extension: m.ID}]}
				// 本体やほかの拡張機能のキーと重なって登録されなかったキーは、語にしない。
				if label := s.normalizeKey(c.Keys); slices.ContainsFunc(s.keys[label], func(r keyRow) bool { return r.Ref.ID == c.ID && r.Ref.Extension == m.ID }) {
					o.declared = label
				}
				s.ops = append(s.ops, o)
			}
		}
	}
}

// bindingKindName は、操作の種類の名前を返す（docs/usage.md の操作の ID の一覧と同じ）。
func bindingKindName(k input.BindingKind) string {
	switch k {
	case input.BindMotion:
		return "モーション"
	case input.BindOperator:
		return "オペレーター"
	case input.BindTextObject:
		return "テキストオブジェクト"
	case input.BindAction:
	}
	return "操作"
}

// addCommands は、コマンドの一覧 list と、文書の表にだけあるコマンド（:!、:read）を読む。
// exCommands と aliases は、helpInput の同じ名前のフィールドである。
func (s *helpSource) addCommands(list []ext.ListCommand, exCommands map[string]string, aliases *ex.Aliases) {
	targets := map[string]string{}
	for _, a := range aliases.Added() {
		targets[a.Name] = a.Target
	}
	for _, c := range list {
		// 本体が拡張機能のコマンドと同じ口から呼ぶコマンド（:help、:messages）は、省略形（:h、:mes、:mess…）も 1 つずつ名前として
		// 並ぶので、最も長い名前にまとめる。口の名前は空白で始まり、拡張機能の ID と重ならない。
		if host := exCommands[c.Name]; strings.HasPrefix(host, " ") && host != input.ProviderExtension {
			longer := func(o ext.ListCommand) bool {
				return exCommands[o.Name] == host && len(o.Name) > len(c.Name) && strings.HasPrefix(o.Name, c.Name)
			}
			if slices.ContainsFunc(list, longer) {
				continue
			}
			for _, o := range list {
				if exCommands[o.Name] == host && strings.HasPrefix(c.Name, o.Name) && (c.Short == "" || len(o.Name) < len(c.Short)) {
					c.Short = o.Name
				}
			}
		}
		s.commands = append(s.commands, helpCommand{
			ListCommand: c, target: targets[c.Name], provider: exCommands[c.Name] == input.ProviderExtension,
		})
	}
	for _, r := range s.usage.rows(commandsSection) {
		// :{行番号} のように、名前の決まっていない行は、コマンドの名前にしない。
		names := slices.DeleteFunc(slices.Clone(r.names), func(n string) bool { return strings.ContainsAny(n, "{") })
		if len(names) == 0 || slices.ContainsFunc(names, func(n string) bool { _, ok := s.command(helpArg(n)); return ok }) {
			continue
		}
		short, long := helpArg(names[0]), helpArg(names[0])
		for _, n := range names {
			if n = helpArg(n); strings.HasPrefix(n, long) {
				long = n
			}
		}
		if long == ":!コマンド" {
			long = short
		}
		s.commands = append(s.commands, helpCommand{ListCommand: ext.ListCommand{Name: strings.TrimPrefix(long, ":"), Short: strings.TrimPrefix(short, ":")}})
	}
}

// helpArg は、`:r !コマンド` のような書き方から、コマンドの名前（:r）だけを返す。
func helpArg(s string) string {
	s, _, _ = strings.Cut(s, " ")
	return s
}

// command は、: で始まる語 word の Ex コマンドを引く。省略形（:wri）でも引ける。
func (s *helpSource) command(word string) (helpCommand, bool) {
	name, ok := strings.CutPrefix(word, ":")
	if !ok || name == "" {
		return helpCommand{}, false
	}
	for _, match := range []func(helpCommand) bool{
		func(c helpCommand) bool { return c.Name == name },
		func(c helpCommand) bool { return c.Short == name },
		func(c helpCommand) bool {
			return c.Short != "" && strings.HasPrefix(name, c.Short) && strings.HasPrefix(c.Name, name)
		},
	} {
		if i := slices.IndexFunc(s.commands, match); i >= 0 {
			return s.commands[i], true
		}
	}
	return helpCommand{}, false
}

// helpRange は、コマンドの前に書いた範囲（%、3,5、'<,'>）である。
var helpRange = regexp.MustCompile(`^:(?:[%.$0-9,;]|'[a-z<>])+([a-zA-Z!])`)

// typedCommand は、command と同じく引き、無ければ、打つときの形（:%s、:w!、:e ファイル）から、範囲と ! と引数を除いて引く。
func (s *helpSource) typedCommand(word string) (helpCommand, bool) {
	if c, ok := s.command(word); ok {
		return c, true
	}
	w := helpArg(helpRange.ReplaceAllString(word, ":$1"))
	if len(w) > len(":!") {
		w = strings.TrimSuffix(w, "!")
	}
	return s.command(w)
}

// op は、ID が id の操作を引く。
func (s *helpSource) op(id string) (helpOp, bool) {
	i := slices.IndexFunc(s.ops, func(o helpOp) bool { return o.id == id })
	if i < 0 {
		return helpOp{}, false
	}
	return s.ops[i], true
}

// helpEntry は、語の説明の画面に出す説明 1 つである。1 つの語が複数の意味を持てば（ノーマルモードとビジュアルモードの u）、
// 画面に並べて出す。文字列は Markdown で、無いものは空にする（layout が欄を出さない）。
type helpEntry struct {
	// name は見出しの語、kind は種類とモード（キー（ノーマル））である。
	name, kind string
	// desc は 1 行の説明、warning は設定の keymap が優先することの知らせ（overriddenNote）である。
	desc, warning string
	fields        []helpField
}

// helpField は、説明の欄 1 つである。label は欄の名前（使い方、関連）で、text（1 要素が 1 行の Markdown）か items を出す。
type helpField struct {
	label string
	text  []string
	items []helpItem
}

// helpItem は、欄に並べる、開ける語か節 1 つである。note があれば、語ごとに 1 行にして、後に note を添える。
type helpItem struct {
	text, note string
	ref        helpRef
}

// add は、中身のある欄を足す。
func (h *helpEntry) add(label string, text ...string) {
	if text = slices.DeleteFunc(text, func(t string) bool { return t == "" }); len(text) > 0 {
		h.fields = append(h.fields, helpField{label: label, text: text})
	}
}

// addItems は、開ける語か節の欄を足す。空なら足さない。
func (h *helpEntry) addItems(label string, items []helpItem) {
	if len(items) > 0 {
		h.fields = append(h.fields, helpField{label: label, items: items})
	}
}

// helpWords は、語 words を、開ける語の並びにする。
func helpWords(words []string) []helpItem {
	out := make([]helpItem, len(words))
	for i, w := range words {
		out[i] = helpItem{text: keyText(w), ref: helpRef{word: w}}
	}
	return out
}

// keyText は、キーの表記 label を、画面に出す形にする。< のキーは、設定とキーの一覧では <C-o> などの表記の始まりと
// 紛れないように <lt> と書くが、ヘルプでは < と出す（:help < でも引ける）。
func keyText(label string) string { return strings.ReplaceAll(label, "<lt>", "<") }

// keyCode は、キーの表記 label を、画面に出す形（keyText）の Markdown のコードにする。
func keyCode(label string) string { return code(keyText(label)) }

// normalizeHelpKey は、語 word を、本体のキーマップの leader で読んで、一覧と同じキーの表記にする（helpSource.normalizeKey）。
func (e *Editor) normalizeHelpKey(word string) string { return e.helpSource().normalizeKey(word) }

// normalizeKey は、語 word がキーの列なら、一覧と同じ表記にする（<c-O> は <C-o>、<leader>ff は <Space>ff）。読めなければ word のまま返す。
func (s *helpSource) normalizeKey(word string) string {
	if ks, err := editcmd.ParseKeysLeader(word, s.leader); err == nil && len(ks) > 0 {
		return editcmd.KeysString(ks)
	}
	return word
}

// helpEntries は、語 word の説明を、本体の材料から作って返す（helpSource.entries）。
func (e session) helpEntries(word string) []helpEntry { return e.helpSource().entries(word) }

// entries は、語 word の説明を、キー、設定、コマンド、操作の順に返す（Vim の :help と同じく、: の無い語はまずキーとして引く）。
// 語の一覧に無ければ空を返す。
//
// req: FR-456, FR-459
func (s *helpSource) entries(word string) []helpEntry {
	if len(word) > 1 && strings.HasPrefix(word, ":") {
		if c, ok := s.typedCommand(word); ok {
			return []helpEntry{s.commandEntry(c)}
		}
		return nil
	}
	out := s.keyEntries(word)
	// Vim の :help と同じく、'wrap' のように引用符で囲んだ設定の名前でも引ける。
	name := word
	if n := len(word); n > 2 && word[0] == '\'' && word[n-1] == '\'' {
		name = word[1 : n-1]
	}
	if canon, ok := ex.VimOptionNames()[name]; ok {
		name = canon
	}
	if d, ok := option.Lookup(name); ok {
		out = append(out, s.optionEntry(d))
	}
	if slices.Contains(config.TopLevelNames(), name) {
		out = append(out, s.settingEntry(name))
	} else if h := s.optionGroupEntry(name); len(h.fields) > 0 {
		out = append(out, h)
	}
	o, isOp := s.op(word)
	if c, ok := s.command(":" + word); ok && (!isOp || o.extension != "" || !c.provider) {
		out = append(out, s.commandEntry(c))
	}
	if isOp && o.kind != helpKindCommand {
		out = append(out, s.opEntry(o))
	}
	return out
}

// keyEntries は、語 word をキーの列として読んだ説明を返す。
func (s *helpSource) keyEntries(word string) []helpEntry {
	label := s.normalizeKey(word)
	if len(word) == 1 && word >= "1" && word <= "9" {
		label = "{回数}"
	}
	var out []helpEntry
	rows := s.keys[label]
	// 1 つの操作として割り当ててあるキーなら、組み合わせとして読むより先に、その操作が効く。
	bound := slices.ContainsFunc(rows, func(r keyRow) bool { return r.Modes&input.MapNormal != 0 && r.Overridden == 0 })
	if next := s.next[label]; len(next) > 0 && !slices.ContainsFunc(rows, func(r keyRow) bool { return r.Modes&input.MapNormal != 0 }) {
		out = append(out, s.prefixEntry(label, next))
	}
	combo, isCombo := s.comboEntry(label)
	if isCombo && !bound && combo.warning == "" {
		out = append(out, combo)
		isCombo = false
	}
	for _, r := range rows {
		out = append(out, s.keyEntry(label, r))
	}
	if isCombo {
		out = append(out, combo)
	}
	return out
}

// describe は、操作 ref の説明 desc を返す。宣言ファイルに description の無い拡張機能の操作（desc が空か ID）では、操作の一覧の説明にする。
func (s *helpSource) describe(ref editcmd.Ref, desc string) string {
	if o, ok := s.op(ref.ID); ok && (desc == "" || desc == ref.ID) {
		return o.desc
	}
	return desc
}

// modeNames は、モードの集合の名前を返す。オペレーターの後は、ほかのモードがあれば省く（モーションの「使い方」に書く）。
func modeNames(m input.MapMode, commandLine bool) string {
	var out []string
	for _, x := range []struct {
		mode input.MapMode
		name string
	}{{input.MapNormal, "ノーマル"}, {input.MapVisual, "ビジュアル"}, {input.MapInsert, "インサート"}} {
		if m&x.mode != 0 {
			out = append(out, x.name)
		}
	}
	if commandLine {
		out = append(out, "コマンドライン")
	}
	if len(out) == 0 || m&(input.MapNormal|input.MapOperatorPending) == input.MapOperatorPending {
		out = append(out, "オペレーターの後")
	}
	return strings.Join(out, "、")
}

// keyEntry は、キーの一覧の行 r の説明を作る。
func (s *helpSource) keyEntry(label string, r keyRow) helpEntry {
	h := helpEntry{name: keyText(label), kind: "キー（" + modeNames(r.Modes, r.CommandLine) + "）", desc: s.describe(r.Ref, r.Description)}
	h.warning = overriddenNote(r.Overridden, r.Modes)
	id := helpRowID(r)
	switch {
	case len(r.RHS) > 0:
		rhs := editcmd.KeysString(r.RHS)
		h.desc = code(rhs) + " と打つのと同じ"
		h.addItems("関連", helpWords(s.knownRHS(rhs)))
	case r.Ref.Extension == command.ExCommandExtension && r.Source == sourceUser:
		line := strings.TrimPrefix(r.Description, ":")
		h.desc = code(":"+line) + " を実行する"
		if c, ok := s.typedCommand(":" + line); ok {
			h.addItems("関連", helpWords([]string{":" + c.Name}))
		}
	}
	h.add("使い方", s.keyUsage(label, r)...)
	h.add("補足", newSentences(helpSentences(s.keyNote(label, r)), h.desc)...)
	h.add("設定", viaText(r.Via, r.Modes))
	switch r.Source {
	case sourceUser:
		h.add("出どころ", "設定の `keymap`")
	case sourceExtension:
		h.add("出どころ", "拡張機能 "+r.Extension)
	case sourceBuiltin:
	}
	if o, ok := s.op(id); ok && !r.Line {
		// 同じモードで同じ操作をするほかのキー。
		h.addItems("別のキー", helpWords(slices.DeleteFunc(slices.Clone(o.keys), func(k string) bool {
			return k == label || !slices.ContainsFunc(s.keys[k], func(x keyRow) bool { return x.Ref == r.Ref && x.Modes&r.Modes == r.Modes })
		})))
		if c, ok := s.command(":" + id); ok && (c.provider || o.kind == helpKindCommand) {
			h.addItems("コマンド", helpWords([]string{":" + id}))
		}
		if o.extension == "" {
			h.addItems("操作の ID", helpWords([]string{id}))
		}
	}
	if len(r.RHS) == 0 {
		h.addItems("関連", helpWords(s.related(label, id, r)))
	}
	words := []string{id}
	switch r.Source {
	case sourceBuiltin:
		words = append(words, label)
	case sourceExtension:
		words = append(words, label, r.Extension)
	case sourceUser:
		// 印に書いたキーの表記（do）は既定の操作のものなので、設定が割り当てたキーでは、操作の ID だけで引く。
	}
	h.addItems("詳しく", s.sections("", words...))
	return h
}

// keyNote は、キーの一覧の行 r の操作の補足を、その操作を扱うと印を付けた節（helpWordsMark）の、キーの表の行から返す（Markdown）。無ければ空である。
//
// 行は、キーの表記でなく、既定のキーの操作で選ぶ。設定が gj に別の操作を割り当てても、gj の行の説明は元の操作のものであるためである。
// 別のキーに割り当てた操作には、その操作の既定のキーの行を使う。
// 働きの違うキーを並べた行（`<leader>ld` / `<leader>lD`）は、どのキーの説明かを分けられないので使わない。
// 印の無い節の表は読まない。キーでない記号（git の変更一覧の A）や、ペインの中だけのキーの表もあるためである（#755）。
func (s *helpSource) keyNote(label string, r keyRow) string {
	id := helpRowID(r)
	if id == "" || r.Line || r.Source == sourceExtension {
		return ""
	}
	words := []string{id}
	if r.Source == sourceBuiltin {
		words = append(words, label)
	}
	for _, i := range s.marked(words...) {
		for _, row := range s.usage.tableRows(i) {
			other := func(n string) bool { return !slices.Contains(s.defaults[s.normalizeKey(n)], id) }
			if namesOnly(row.cell) && !slices.ContainsFunc(row.names, other) {
				return row.text
			}
		}
	}
	return ""
}

// helpRowID は、キーの一覧の行 r の操作の ID を返す。コマンドラインに入れて止まる操作（<Leader>ln の "rename "）は、代わりに受け持つ操作の ID にする。
// Parser が先に読むキーでは、その表記（q{レジスター}）である。操作の無い行（設定の右辺がキーの列か Ex コマンド）では空である。
func helpRowID(r keyRow) string {
	if len(r.Keys) == 0 {
		return r.Label
	}
	if r.Ref.CommandLine() {
		id, _ := input.CommandLineAction(r.Ref.ID)
		return id
	}
	return r.Ref.ID
}

// knownRHS は、設定の keymap の右辺の表記 rhs が、1 つのキーかコマンド（:w<CR>）として引けるなら、その語を返す。
func (s *helpSource) knownRHS(rhs string) []string {
	if line, ok := strings.CutSuffix(rhs, "<CR>"); ok && strings.HasPrefix(line, ":") {
		if c, ok := s.typedCommand(strings.ReplaceAll(line, "<Space>", " ")); ok {
			return []string{":" + c.Name}
		}
		return nil
	}
	if _, ok := s.keys[rhs]; ok {
		return []string{rhs}
	}
	if _, ok := s.splitOperator(rhs); ok {
		return []string{rhs}
	}
	return nil
}

// code は、s を Markdown のコードにする。
func code(s string) string {
	if strings.Contains(s, "`") {
		return "`` " + s + " ``"
	}
	return "`" + s + "`"
}

// helpTargets は、オペレーターの使い方の例に使う対象である。行を単位にする操作と、続けて文字を打つ操作では、よく使う対象が違う。
var helpTargets = map[string][]string{
	"comment": {"ip", "j", "G"}, "format": {"ip", "G", "j"}, "surround-add": {`iw"`, "iw)"}, "": {"w", "iw", "$"},
}

// keyUsage は、キーの一覧の行 r のキーの打ち方を返す（Markdown）。打ち方が 1 つしか無いキーでは空である。
func (s *helpSource) keyUsage(label string, r keyRow) []string {
	if len(r.Keys) == 0 || len(r.RHS) > 0 || r.CommandLine {
		if short := helpArgCut(r.Label); short != "" && short != r.Label {
			return []string{code(r.Label) + " と打つ"}
		}
		return nil
	}
	var out []string
	takesChar := s.chars[r.Ref]
	// combos は、オペレーター op と対象 targets を組み合わせた、今のキーで読める例である。
	combos := func(op string, targets []string) string {
		var ex []string
		for _, t := range targets {
			if x, ok := s.splitOperator(op + t); ok && !x.Overridden {
				ex = append(ex, keyCode(op+t))
			}
		}
		return strings.Join(ex, "、")
	}
	paren := func(s string) string {
		if s == "" {
			return ""
		}
		return "（" + s + "）"
	}
	switch r.Kind {
	case input.BindOperator:
		if r.Line {
			return []string{keyCode("3"+label) + " のように回数を付けると、その行数が対象"}
		}
		if r.Modes&input.MapNormal != 0 {
			targets, ok := helpTargets[r.Ref.ID]
			if !ok {
				targets = helpTargets[""]
			}
			usage := "対象を続けて打つ"
			if takesChar {
				usage = "対象と文字を続けて打つ"
			}
			out = append(out, usage+paren(combos(label, targets)))
			if lines := s.lineKeys(r.Ref); len(lines) > 0 {
				out = append(out, keyCode(lines[0])+" は、カーソルの行が対象")
			}
		}
		if r.Modes == input.MapNormal|input.MapVisual {
			out = append(out, "ビジュアルモードでは、選んだ範囲が対象")
		}
	case input.BindMotion:
		char := ""
		if takesChar {
			char = "x"
			out = append(out, "文字を 1 つ続けて打つ"+paren(keyCode(label+char)))
		}
		if ex := combos("d", []string{label + char}); ex != "" && r.Modes&input.MapOperatorPending != 0 {
			out = append(out, "オペレーターの後に打つと、移る先までが対象になる"+paren(ex))
		}
	case input.BindTextObject:
		ex := combos("d", []string{label})
		if r.Modes&input.MapVisual != 0 {
			if ex != "" {
				ex += "、"
			}
			ex += keyCode("v" + label)
			out = append(out, "オペレーターの後か、ビジュアルモードで打つ"+paren(ex))
		} else {
			out = append(out, "オペレーターの後に打つ"+paren(ex))
		}
	case input.BindAction:
		if takesChar && !strings.Contains(r.Description, label+"{") {
			out = append(out, "文字を 1 つ続けて打つ"+paren(keyCode(label+"x")))
		}
	}
	return out
}

// lineKeys は、オペレーター ref を重ねて行を対象にするキーのうち、効くものの表記を、短い順に返す。
func (s *helpSource) lineKeys(ref editcmd.Ref) []string {
	var out []string
	for label, rows := range s.keys {
		if slices.ContainsFunc(rows, func(r keyRow) bool { return r.Line && r.Ref == ref && r.Overridden == 0 }) {
			out = append(out, label)
		}
	}
	slices.SortFunc(out, func(a, b string) int { return cmp.Or(len(a)-len(b), strings.Compare(a, b)) })
	return out
}

// prefixEntry は、それ自体は操作でない、キーの列の途中まで（s、g、<Space>l）の説明を作る。
func (s *helpSource) prefixEntry(label string, next []string) helpEntry {
	h := helpEntry{name: keyText(label), kind: "キー（ノーマル）", desc: "続くキーを待つ"}
	next = slices.Clone(next)
	slices.SortFunc(next, compareKeyLabels)
	items := helpWords(next)
	for i, n := range next {
		rows := s.keys[n]
		if j := slices.IndexFunc(rows, func(r keyRow) bool { return r.Modes&input.MapNormal != 0 }); j >= 0 {
			items[i].note = rows[j].Description
			continue
		}
		items[i].note = fmt.Sprintf("（続くキーが %d 個）", len(s.next[n]))
	}
	h.addItems("続くキー", items)
	if list := label + "?"; s.isKeyList(list) {
		h.add("一覧", keyCode(list)+" で、続くキーをすべて出し、選んで実行する")
	}
	h.addItems("詳しく", s.sections("", label))
	return h
}

// isKeyList は、キーの列の表記 label が、キーの一覧を出す操作（<leader>l?、s?）かを返す。
func (s *helpSource) isKeyList(label string) bool {
	ks, err := editcmd.ParseKeys(label)
	if err != nil {
		return false
	}
	b, ok := s.keymap.Lookup(input.MapNormal, ks)
	return ok && strings.HasPrefix(b.Ref.ID, input.KeyListPrefix)
}

// splitOperator は、キーの列の表記 label が、オペレーターと対象を組み合わせた列（ciw）なら、2 つの登録に分けて返す（input.Keymap.SplitOperator）。
func (s *helpSource) splitOperator(label string) (keyCombo, bool) {
	ks, err := editcmd.ParseKeysLeader(label, s.leader)
	if err != nil {
		return keyCombo{}, false
	}
	x, ok := s.keymap.SplitOperator(ks)
	if !ok {
		return keyCombo{}, false
	}
	works, via := s.effects.combo(ks, x)
	x.Overridden = !works
	return keyCombo{OperatorSplit: x, via: via}, true
}

// keyCombo は、オペレーターと対象を組み合わせた列である。Overridden は、設定の keymap のために、打ってもそのとおりの操作に
// ならないことを表す。via は、通ってその操作になる、設定の項目である。
type keyCombo struct {
	input.OperatorSplit
	via *keyVia
}

// comboEntry は、オペレーターと対象を組み合わせた列（ciw、d$）の説明を、2 つのキーの説明を合わせて作る。
//
// req: FR-456
func (s *helpSource) comboEntry(label string) (helpEntry, bool) {
	x, ok := s.splitOperator(label)
	if !ok {
		return helpEntry{}, false
	}
	op, target := editcmd.KeysString(x.Operator.Keys), editcmd.KeysString(x.Target.Keys)
	opDesc, targetDesc := s.describe(x.Operator.Ref, x.Operator.Description), s.describe(x.Target.Ref, x.Target.Description)
	h := helpEntry{name: keyText(label), kind: "キーの組み合わせ（ノーマル）"}
	reach := targetDesc
	if x.Target.Kind == input.BindMotion {
		reach = "移る先まで"
	}
	h.desc = fmt.Sprintf("%s。対象は %s（%s）", opDesc, keyCode(target), reach)
	if x.Overridden {
		h.warning = overriddenNote(input.MapNormal, input.MapNormal)
	}
	parts := helpWords([]string{op, target})
	parts[0].note, parts[1].note = opDesc, targetDesc
	h.addItems("組み合わせ", parts)
	if x.via != nil {
		h.add("設定", viaText([]keyVia{*x.via}, input.MapNormal))
	}
	// 同じ対象を取る、ほかのよく使うオペレーター。
	var others []string
	for _, o := range []string{"d", "c", "y", "gu"} {
		if y, ok := s.splitOperator(o + target); o != op && ok && !y.Overridden && x.Operator.CharArgs() == 0 && x.Target.CharArgs() == 0 {
			others = append(others, o+target)
		}
	}
	h.addItems("関連", helpWords(others))
	// 組み合わせと同じ綴りの語（dap）を扱う節も並べる。
	h.addItems("詳しく", s.sections("", label, x.Operator.Ref.ID, x.Target.Ref.ID))
	return h, true
}

// commandEntry は、Ex コマンド c の説明を作る。
func (s *helpSource) commandEntry(c helpCommand) helpEntry {
	word := ":" + c.Name
	h := helpEntry{name: word, kind: "コマンド"}
	row, hasRow := s.commandRows[word]
	if !hasRow {
		row, hasRow = s.commandRows[":"+c.Short]
	}
	o, isOp := s.op(c.Name)
	if isOp = isOp && (c.provider || o.extension != ""); !isOp {
		o = helpOp{} // :delete と操作 delete のように、名前だけが同じもの
	}
	words := []string{word}
	if isOp {
		words = append(words, c.Name)
	}
	var note []string
	switch {
	case c.target != "":
		h.kind = "コマンド（設定の別名）"
		h.desc = code(":"+c.target) + " の別名"
		if t, ok := s.command(":" + c.target); ok {
			note = []string{s.commandEntry(t).desc}
		}
		words = append(words, ":"+c.target)
	case isOp:
		h.desc = o.desc
		if c.provider {
			h.kind = "コマンド（LSP、DAP の操作）"
		}
		if o.extension != "" {
			words = append(words, o.extension)
		}
		if hasRow {
			note = helpSentences(row.text)
		}
	case hasRow:
		ss := helpSentences(row.text)
		h.desc, note = ss[0], ss[1:]
	default:
		h.desc = "本体のコマンド"
	}
	h.add("補足", note...)
	if c.Short != "" && c.Short != c.Name {
		h.add("省略形", code(":"+c.Short))
	}
	if o.extension != "" {
		h.add("出どころ", "拡張機能 "+o.extension)
	}
	h.addItems("キー", helpWords(o.keys))
	if c.target != "" {
		h.addItems("関連", helpWords([]string{":" + c.target}))
	} else {
		id := word
		if isOp {
			id = c.Name
		}
		h.addItems("関連", helpWords(s.related(word, id, keyRow{})))
	}
	h.addItems("詳しく", s.sections(row.text, words...))
	return h
}

// optionEntry は、設定の項目 d の説明を作る。今の値は、カーソルのあるタブのものである。
func (s *helpSource) optionEntry(d option.Def) helpEntry {
	typ, scope := "真偽", "エディタ全体"
	switch d.Type {
	case option.Int:
		typ = "整数"
	case option.String:
		typ = "文字列"
	case option.Bool:
	}
	if d.Scope == option.ScopeBuffer {
		scope = "バッファごと"
	}
	h := helpEntry{name: d.Name, kind: fmt.Sprintf("設定（%s、%s）", typ, scope), desc: "設定の項目"}
	row := s.optionRows[d.Name]
	var note []string
	if ss := helpSentences(row.text); len(ss) > 0 {
		h.desc, note = ss[0], ss[1:]
	}
	value := func(v option.Value) string {
		if v.String() == "" {
			return "（空）"
		}
		return code(v.String())
	}
	h.add("今の値", value(s.optionValue(d)))
	if !d.Detected {
		h.add("既定値", value(d.Default))
	}
	if r := d.Range; r != nil {
		h.add("範囲", fmt.Sprintf("%d から %d", r.Min, r.Max))
	}
	if d.Words != nil {
		h.add("書ける語", "`"+strings.Join(d.Words.Words, "`、`")+"`")
	}
	example := "値"
	usage := []string{code(":option.set " + d.Name + " 値")}
	switch d.Type {
	case option.Bool:
		example = strconv.FormatBool(!d.Default.Bool())
		usage = []string{code(":option.toggle "+d.Name) + " で切り替える"}
	case option.String:
		example = `"値"`
	case option.Int:
	}
	if names := s.vimOptions[d.Name]; len(names) > 0 {
		if d.Type == option.Bool {
			usage = append(usage, code(":set "+names[0])+"、"+code(":set no"+names[0]))
		} else {
			usage = append(usage, code(":set "+names[0]+"=値"))
		}
	}
	h.add("使い方", usage...)
	if !d.Detected {
		h.add("設定の例", code(settingExample(d.Name, example)))
	}
	h.add("補足", note...)
	h.addItems("関連", helpWords(s.related(d.Name, d.Name, keyRow{})))
	h.addItems("詳しく", s.sections(row.text, d.Name))
	return h
}

// settingExample は、点で区切った設定の名前 name に値 value を書く、設定ファイルの 1 行（"lineWrap": { "enabled": true }）を返す。
func settingExample(name, value string) string {
	parts := strings.Split(name, ".")
	for i := len(parts) - 1; i >= 0; i-- {
		value = fmt.Sprintf("%q: %s", parts[i], value)
		if i > 0 {
			value = "{ " + value + " }"
		}
	}
	return value
}

// settingEntry は、設定ファイルの最上位の項目 name の説明を作る。
func (s *helpSource) settingEntry(name string) helpEntry {
	h := helpEntry{name: name, kind: "設定ファイルの項目", desc: "設定ファイルの項目"}
	row := s.settingRows[name]
	if ss := helpSentences(row.text); len(ss) > 0 {
		h.desc = ss[0]
		h.add("補足", ss[1:]...)
	}
	var related []string
	for _, d := range option.Defs() {
		if strings.HasPrefix(d.Name, name+".") {
			related = append(related, d.Name)
		}
	}
	h.addItems("関連", helpWords(related))
	h.addItems("詳しく", s.sections(row.text+"（["+settingsSection+"](#"+settingsSection+")）", name))
	return h
}

// optionGroupEntry は、点で区切った設定の名前の初めの部分 name（undo、lineWrap）の説明を、その設定の一覧として作る。
// 当たる設定が無ければ、欄の無い説明を返す。
func (s *helpSource) optionGroupEntry(name string) helpEntry {
	h := helpEntry{name: name, kind: "設定の名前の始まり", desc: code(name+".") + " で始まる設定"}
	var items []helpItem
	for _, d := range option.Defs() {
		if strings.HasPrefix(d.Name, name+".") {
			it := helpWords([]string{d.Name})[0]
			it.note = cmp.Or(append(helpSentences(s.optionRows[d.Name].text), d.Name)...)
			items = append(items, it)
		}
	}
	h.addItems("設定", items)
	return h
}

// opEntry は、操作 o の ID の説明を作る。
func (s *helpSource) opEntry(o helpOp) helpEntry {
	h := helpEntry{name: o.id, kind: "操作の ID（" + o.kind + "）", desc: o.desc}
	if o.extension != "" {
		h.kind = "拡張機能の操作（" + o.kind + "）"
		h.add("出どころ", "拡張機能 "+o.extension)
		h.addItems("キー", helpWords(o.keys))
		h.addItems("関連", helpWords(s.siblings(o.id, nil)))
		h.addItems("詳しく", s.sections("", o.id, o.extension))
		return h
	}
	h.addItems("キー", helpWords(o.keys))
	if len(o.keys) == 0 {
		h.add("キー", "既定のキーは無い")
	}
	if c, ok := s.command(":" + o.id); ok && c.provider {
		h.addItems("コマンド", helpWords([]string{":" + o.id}))
	}
	var modes []string
	for _, m := range []struct {
		mode input.MapMode
		name string
	}{{input.MapNormal, "normal"}, {input.MapVisual, "visual"}, {input.MapInsert, "insert"}} {
		if o.modes&m.mode != 0 {
			modes = append(modes, m.name)
		}
	}
	if len(modes) > 0 {
		h.add("使い方", "設定の "+code("keymap."+modes[0])+" に書いて、好きなキーに割り当てる")
		h.add("設定の例", code(fmt.Sprintf(`"<F5>": { "action": %q }`, o.id)))
		h.add("モード", "`"+strings.Join(modes, "`、`")+"`")
	}
	h.addItems("関連", helpWords(s.siblings(o.id, nil)))
	more := s.sections("", o.id)
	if ids := s.sections("[操作の ID](#操作の-id)"); !slices.Contains(more, ids[0]) {
		more = append(more, ids[0])
	}
	h.addItems("詳しく", more)
	return h
}

// helpGroups は、互いに関連する操作とコマンドの組である。操作の ID、Parser が先に読むキーの表記、: で始まるコマンドを書く。
// 逆向きの操作（next と prev）と、同じ用途で ID の初めの語が同じ操作（delete と delete-char）は、書かなくても関連する語になる（siblings）。
// 綴りと並びだけからは関連を決められないので、ほかの組はここに書く。書いていない操作には、関連の欄を出さない。
var helpGroups = [][]string{
	{"delete", "change", "yank", "put-after", "put-before"},
	{"change", "change-to-line-end", "substitute-line"},
	{"undo", "redo", "."},
	{"q{レジスター}", "@{レジスター}", "."},
	{"insert", "append", "insert-line-start", "append-line-end", "open-below", "open-above"},
	{"lowercase", "uppercase", "toggle-case"},
	{"search-forward", "search-backward", "search-next", "search-prev", "search-word-forward", "search-word-backward"},
	{"diff-next", "diff-prev", "do", "dp", "diff-fold-unchanged"},
	{"jump-older", "jump-newer", "alternate-buffer"},
	{"visual", "visual-line", "visual-reselect", "select-all"},
	{"page-down", "page-up", "half-page-down", "half-page-up"},
	{"put-older", "put-newer"},
	{"indent-line", "dedent-line"},
	{"indent", "dedent"},
	{"surround-add", "surround-delete", "surround-replace", "surround-delete-auto", "surround-replace-auto"},
	{"surround-add", "surround-delete-edges", "surround-replace-edges"},
	{"inner-surround-auto", "a-surround-auto", "inner-surround", "a-surround"},
	{"increment-at-cursor", "decrement-at-cursor"},
	{"increment-lines", "decrement-lines", "increment-sequence", "decrement-sequence"},
	{"till-forward", "till-backward", "find-repeat", "find-repeat-reverse"},
	{"hover", "definition", "references"},
	{"definition", "peek.definition"},
	{"implementation", "peek.implementation"},
	{"typeDefinition", "peek.typeDefinition"},
	{"definition", "implementation", "typeDefinition"},
	{"documentSymbols", "workspaceSymbols"},
	{"breakpoint.toggle", "debug.continue"},
	{":write", ":wq", ":xit", ":wall"},
	{":quit", ":wq", ":qall", ":bdelete"},
	{":wqall", ":wall", ":qall"},
	{":xall", ":wall", ":qall"},
	{":edit", ":tab.new", ":buffer"},
	{":buffer", ":buffers", ":bnext", ":bprevious", ":bdelete"},
	{":buffer", ":ls", ":bNext"},
	{":substitute", ":global", ":vglobal"},
	{":option.set", ":option.get", ":option.toggle", ":set"},
	{":help", ":keys"},
	{":!", ":read", ":terminal.popup"},
	{":popup", ":tabopen"},
	{":suspend", ":stop"},
	{":diffsplit", ":diffthis", ":diffoff", ":diffupdate"},
	{":search.clearHighlight", ":nohlsearch"},
}

// helpLinks は、操作かコマンドから、続けて知りたいものへの一方向の関連である。
var helpLinks = map[string][]string{
	"delete":                    {":delete"},
	":delete":                   {"delete"},
	`"{レジスター}`:                  {"yank", "put-after", ":registers"},
	":registers":                {"put-after", "put-older", `"{レジスター}`},
	"put-after":                 {"put-older"},
	"put-before":                {"put-older"},
	"put-older":                 {":registers"},
	"put-newer":                 {":registers"},
	"jump-older":                {":jumps"},
	"jump-newer":                {":jumps"},
	":jumps":                    {"jump-older", "jump-newer"},
	"tab-next":                  {":tabmove", ":tab.new"},
	"tab-prev":                  {":tabmove", ":tab.new"},
	":tabmove":                  {"tab-next", "tab-prev"},
	":bnext":                    {"tab-next"},
	":bprevious":                {"tab-prev"},
	"search-next":               {":nohlsearch"},
	"search-prev":               {":nohlsearch"},
	"definition":                {"jump-older"},
	"popup-focus":               {":popup", ":tabopen"},
	"suspend":                   {":suspend"},
	"format":                    {":buffer.saveWithoutFormat"},
	":write":                    {":buffer.saveWithoutFormat"},
	"diff-next":                 {":diffthis"},
	":diffthis":                 {"diff-next"},
	"command-line":              {"search-forward"},
	":buffer.saveWithoutFormat": {":write", "format"},
}

// helpOpposites は、操作の ID とコマンドの名前の中で、逆向きの操作を表す語の組である。
var helpOpposites = [][2]string{
	{"next", "prev"},
	{"up", "down"},
	{"left", "right"},
	{"forward", "backward"},
	{"older", "newer"},
	{"before", "after"},
	{"above", "below"},
	{"start", "end"},
	{"first", "last"},
	{"inner", "a"},
	{"next", "previous"},
}

// helpRelatedMax は、関連する語の数の上限である（仮）。
const helpRelatedMax = 8

// siblings は、操作かコマンドか設定 id に関連する語を、組（helpGroups）、逆向きの操作、初めの語と用途（input.PurposeOf）か
// 種類が同じもの、一方向の関連（helpLinks）の順に返す。綴りだけが同じもの（substitute-line と :substitute）は返さない。無ければ空である。
// id は、Parser が先に読むキーでは、その表記（q{レジスター}）である。
// 操作は、キーがあればキーで表す。prefer があれば、キーのうち prefer が true を返すものを選び、無ければその操作を外す。
func (s *helpSource) siblings(id string, prefer func(label string) bool) []string {
	var out []string
	seen := map[string]bool{id: true}
	self, _ := s.op(id)
	add := func(other string) {
		if seen[other] {
			return
		}
		seen[other] = true
		if _, _, ok := input.PurposeOf(other); ok && s.keys[helpArgCut(other)] != nil {
			out = append(out, helpArgCut(other)) // Parser が先に読むキー
			return
		}
		if o, ok := s.op(other); ok {
			w := o.word()
			if prefer != nil && len(o.keys) > 0 {
				i := slices.IndexFunc(o.keys, prefer)
				if i < 0 {
					return
				}
				w = o.keys[i]
			}
			if prefer != nil && w == o.id || slices.Contains(self.keys, w) || slices.Contains(out, w) {
				return // キーの説明では、キーの無い操作の ID は並べない
			}
			out = append(out, w)
			return
		}
		if c, ok := s.command(other); ok && ":"+c.Name == other {
			out = append(out, other)
		} else if _, ok := option.Lookup(other); ok {
			out = append(out, other)
		}
	}
	for _, g := range helpGroups {
		if slices.Contains(g, id) {
			for _, w := range g {
				add(w)
			}
		}
	}
	words := strings.FieldsFunc(id, helpWordBreak)
	for _, p := range helpOpposites {
		for i := range p {
			if slices.Contains(words, p[i]) {
				add(replaceHelpWord(id, p[i], p[1-i]))
			}
		}
	}
	stem := helpStem(id)
	purpose, _, _ := input.PurposeOf(id)
	for _, o := range s.ops {
		if self.id == "" || o.extension != self.extension || helpStem(o.id) != stem {
			continue
		}
		// 拡張機能の操作は、種類（コマンド、テキストオブジェクト）でそろえる。
		if p, _, _ := input.PurposeOf(o.id); p == purpose && (o.extension == "" || o.kind == self.kind) {
			add(o.id)
		}
	}
	for _, d := range option.Defs() {
		if self.id == "" && helpStem(d.Name) == stem {
			add(d.Name)
		}
	}
	for _, c := range s.commands {
		// 点のあるコマンドの名前（:tab.new と :tab.send）は、点の前が同じものを足す。
		if strings.HasSuffix(stem, ".") && helpStem(":"+c.Name) == stem {
			add(":" + c.Name)
		}
	}
	for _, w := range helpLinks[id] {
		add(w)
	}
	return out[:min(len(out), helpRelatedMax)]
}

// helpStem は、操作の ID かコマンドか設定の名前の、初めの区切りまで（delete-char の delete-、mouse.click の mouse.）を返す。
// 区切りの無い名前（delete）は、- を足したものにする（delete と delete-char が同じになる）。
func helpStem(id string) string {
	if i := strings.IndexFunc(id, helpWordBreak); i >= 0 {
		return id[:i+1]
	}
	return id + "-"
}

// helpWordBreak は、操作の ID、コマンド、設定の名前の中の語の切れ目かを返す。: は名前の一部として残す。
func helpWordBreak(r rune) bool { return r == '-' || r == '.' }

// replaceHelpWord は、id の中の語 from を to に替える。
func replaceHelpWord(id, from, to string) string {
	var sb strings.Builder
	for len(id) > 0 {
		n := strings.IndexFunc(id, helpWordBreak)
		w, rest := id, ""
		if n >= 0 {
			w, rest = id[:n], id[n:]
		}
		if w == from {
			w = to
		}
		sb.WriteString(w)
		if rest != "" {
			sb.WriteByte(rest[0])
			rest = rest[1:]
		}
		id = rest
	}
	return sb.String()
}

// related は、語 word（キーなら行 r、操作の ID は id）に関連する語を返す。
// キーでは、重ねる前か重ねた後のオペレーター、大文字と小文字の対（FR-144）を先に置く。
func (s *helpSource) related(word, id string, r keyRow) []string {
	var out []string
	var prefer func(string) bool
	if len(r.Keys) > 0 {
		usable := func(label string) bool {
			return label != word && slices.ContainsFunc(s.keys[label], func(x keyRow) bool { return x.Modes&r.Modes != 0 && x.Overridden == 0 })
		}
		prefer = usable
		if r.Line {
			op, _ := s.op(id)
			out = append(out, op.keys[:min(len(op.keys), 1)]...)
		} else if r.Kind == input.BindOperator && r.Modes&input.MapNormal != 0 {
			lines := s.lineKeys(r.Ref)
			out = append(out, lines[:min(len(lines), 1)]...)
		}
		// J（行をつなげる）と K（ホバー）は、小文字のキーと関係が無い（FR-144）。
		// 設定が割り当てたキーでは、対になるとは限らない。
		if ks := []rune(word); r.Source == sourceBuiltin && len(ks) == 1 && unicode.IsLetter(ks[0]) && !strings.ContainsAny(word, "jkJK") {
			other := string(unicode.ToUpper(ks[0]))
			if other == word {
				other = string(unicode.ToLower(ks[0]))
			}
			if usable(other) && len(s.defaults[other]) > 0 {
				out = append(out, other)
			}
		}
	}
	for _, w := range s.siblings(id, prefer) {
		if w != word && !slices.Contains(out, w) {
			out = append(out, w)
		}
	}
	return out[:min(len(out), helpRelatedMax)]
}

// marked は、語 words のどれかを扱うと印を付けた節の見出しの添字を、文書の順に返す。
func (s *helpSource) marked(words ...string) []int {
	var out []int
	for m, is := range s.marks {
		prefix, wild := strings.CutSuffix(m, "*")
		if slices.ContainsFunc(words, func(w string) bool {
			return w != "" && (w == m || wild && prefix != "" && strings.HasPrefix(w, prefix))
		}) {
			out = append(out, is...)
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// helpSectionsMax は、「詳しく」に並べる節の数の上限である（仮）。
const helpSectionsMax = 4

// sections は、「詳しく」に並べる節を返す。説明の文 md の中の見出しへのリンクを先に、語 words を扱うと印を付けた節を後に置く。
func (s *helpSource) sections(md string, words ...string) []helpItem {
	var out []helpItem
	add := func(i int) {
		t := s.usage.title(i)
		if !slices.ContainsFunc(out, func(x helpItem) bool { return x.text == t }) && len(out) < helpSectionsMax {
			out = append(out, helpItem{text: t, ref: helpRef{doc: usagePath, line: s.usage.headings[i].Line}})
		}
	}
	for _, m := range mdLink.FindAllStringSubmatch(md, -1) {
		if !strings.HasPrefix(m[2], "#") {
			continue
		}
		// リンクの文字列は、見出しか、見出しの括弧の前までである（TestHelpWordMarks）。リンクの行き先（anchor）は、文書の全体の整形が要るので使わない。
		i, ok := s.usage.headingNamed(m[1])
		if !ok {
			i = slices.IndexFunc(s.usage.headings, func(h docs.Heading) bool { return strings.HasPrefix(h.Title, m[1]+"（") })
		}
		if i >= 0 {
			add(i)
		}
	}
	for _, i := range s.marked(words...) {
		add(i)
	}
	return out
}

// mdLink は、Markdown のリンク（[文](行き先)）である。
var mdLink = regexp.MustCompile(`\[([^\]]*)\]\(([^)]*)\)`)

// mdSee は、文の途中に括弧で添えた、見出しへのリンクだけの案内（（[配色](#配色)））である。「詳しく」に出すので、説明の文からは除く。
var mdSee = regexp.MustCompile(`（(?:\[[^\]]*\]\(#[^)]*\)[、。]?)+）`)

// helpSentences は、説明の文 md（Markdown）を、。で文に分けて返す。括弧と ` の中の 。 では分けない。見出しへの案内（mdSee）と、文の終わりの 。 は除く。
func helpSentences(md string) []string {
	md = strings.ReplaceAll(mdSee.ReplaceAllString(md, ""), `\|`, "|")
	var out []string
	depth, start, inCode := 0, 0, false
	add := func(end int) {
		if t := strings.TrimSpace(md[start:end]); t != "" {
			out = append(out, t)
		}
	}
	for i, r := range md {
		switch {
		case r == '`':
			inCode = !inCode
		case inCode:
		case r == '（':
			depth++
		case r == '）':
			depth--
		case r == '。' && depth <= 0:
			add(i)
			start = i + len("。")
		}
	}
	add(len(md))
	return out
}

// helpPlain は、1 行の Markdown md から、` とリンクの行き先を除いた文字列を返す。
func helpPlain(md string) string {
	md = strings.ReplaceAll(mdLink.ReplaceAllString(md, "$1"), "`` ", "")
	return strings.ReplaceAll(strings.ReplaceAll(md, " ``", ""), "`", "")
}

// newSentences は、補足の文 ss（Markdown）から、1 行の説明 desc を繰り返すだけの文を除く。
// 説明の一部を抜き出した文（「切り替えの部品の最後の子へ切り替える」に対する「最後の子へ」）と、末尾の（LSP）、（DAP）だけが違う文も、繰り返しとみなす。
func newSentences(ss []string, desc string) []string {
	bare := func(s string) string {
		s = helpPlain(s)
		for _, kind := range []string{"（LSP）", "（DAP）"} {
			s = strings.TrimSuffix(s, kind)
		}
		return s
	}
	return slices.DeleteFunc(slices.Clone(ss), func(s string) bool { return strings.Contains(bare(desc), bare(s)) })
}

// listHelpWords は、:help で引ける語の一覧（editor/list の help。FR-148）を返す。同じ語は最初の 1 つだけにする。
//
//   - キー: 本体の既定のキー（オペレーターを重ねた dd、続くキーを待つ s、回数などの Parser が先に読むキーを含む）と、
//     拡張機能の宣言ファイルの既定のキー（と、そのオペレーターを重ねたキー）と、よく使う組み合わせ（helpCombos）。
//     設定の keymap が割り当てたキーは、remapHelpWords が、実際に効く説明に直して足す
//   - Ex コマンド: 本体の Ex コマンド、別名、拡張機能のコマンド
//   - 設定の名前: 実行中に変えられる設定の表（internal/option）の名前と、設定ファイルの最上位の項目の名前
//   - 操作の ID: 設定の keymap に書ける操作の ID と、拡張機能のオペレーター、モーション、テキストオブジェクトの ID
//   - 節: docs/usage.md の節の名前（helpSections）
//
// 説明は、その語の説明の画面（helpEntries）の 1 行の説明と同じである。キーでは、モードごとの説明にモードの文字を添えて 1 行に並べる。
// 並びは sortHelpWords、目的の別の言い方は helpKeywords が決める（helplist.go）。
//
// req: FR-148, FR-456
func (e *Editor) listHelpWords() []ext.ListHelpWord {
	s := e.helpSource()
	keywords := map[string][]string{}
	for w, ks := range helpKeywords {
		keywords[e.helpTableWord(w)] = ks
	}
	var out []ext.ListHelpWord
	seen := map[string]bool{}
	add := func(word, kind, desc string) {
		if word != "" && !seen[word] {
			seen[word] = true
			out = append(out, ext.ListHelpWord{Word: word, Kind: kind, Description: helpPlain(desc), Keywords: keywords[word]})
		}
	}
	for _, k := range helpKeys(e.keymap) {
		add(k.label, ext.HelpKindKey, k.text())
	}
	for _, w := range helpCombos {
		if h, ok := s.comboEntry(w); ok && h.warning == "" {
			add(w, ext.HelpKindKey, h.desc)
		}
	}
	doubled := e.extensionLineKeys()
	for _, o := range s.ops {
		if o.extension == "" {
			continue
		}
		add(o.declared, ext.HelpKindKey, o.desc)
		for _, b := range doubled[editcmd.Ref{ID: o.id, Extension: o.extension}] {
			add(editcmd.KeysString(b.Keys), ext.HelpKindKey, b.Description)
		}
	}
	for _, c := range s.commands {
		add(":"+c.Name, ext.HelpKindCommand, s.commandEntry(c).desc)
	}
	for _, d := range option.Defs() {
		add(d.Name, ext.HelpKindOption, s.optionEntry(d).desc)
	}
	for _, n := range config.TopLevelNames() {
		add(n, ext.HelpKindOption, s.settingEntry(n).desc)
	}
	for _, o := range s.ops {
		switch {
		case o.kind == helpKindCommand:
		case o.extension == "":
			add(o.id, ext.HelpKindAction, o.desc)
		default:
			add(o.id, ext.HelpKindOperation, o.desc)
		}
	}
	for _, w := range s.helpSections() {
		if !seen[w.Word] {
			seen[w.Word] = true
			out = append(out, w)
		}
	}
	out = e.remapHelpWords(out)
	e.sortHelpWords(out)
	return out
}
