package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/internal/extmgr"
	"github.com/piplupflipper/vi-imitation/internal/ui"
)

// settings は、利用者の設定のうち、この拡張機能に向けた部分（extensions.settings.markdown）である。
// 項目の名前は仮で、render-markdown.nvim の設定の名前（heading.icons、bullet.icons、checkbox.unchecked.icon など）に寄せた。
// 知らない項目は誤りにする（綴りの誤りで形が黙って変わらないのを避ける。色コードの着色の拡張機能と同じ）。
//
//	"markdown": {
//	  // 起動したときに描くか。省くと true。コマンド markdown.render.toggle で切り替える
//	  "enabled": true,
//	  // 要素ごとに描くか。省いた要素は描く
//	  "heading": { "enabled": true, "icons": ["󰲡 ", "󰲣 ", "󰲥 ", "󰲧 ", "󰲩 ", "󰲫 "] },
//	  "bullet": { "enabled": true, "icons": ["●", "○", "◆", "◇"] },
//	  "checkbox": { "enabled": true, "unchecked": "󰄱 ", "checked": "󰱒 " },
//	  // conceal は、記号（インラインのコードの `、強調の * など、リンクの [ と ] と URL）を隠すか。省くと true
//	  "code": { "enabled": true, "conceal": true },
//	  "quote": { "enabled": true, "icon": "▋" },
//	  "dash": { "enabled": true, "icon": "─" },
//	  "table": { "enabled": true },
//	  "emphasis": { "enabled": true, "conceal": true },
//	  // icons は、リンクの前に URL の種類のアイコンを出すか。省くと true
//	  "link": { "enabled": true, "conceal": true, "icons": true },
//	  // 文法の取得元と版（tree-sitter の拡張機能の parsers の項目の repo と version と同じ意味）と、ビルドする C コンパイラ。
//	  // 省くと既定（grammar.go の defaultGrammarRepo、defaultGrammarVersion、cc）
//	  "parser": { "repo": "https://github.com/tree-sitter-grammars/tree-sitter-markdown", "version": "v0.5.4" },
//	  "compiler": "cc",
//	  // 描くバッファの大きさと 1 行の長さの上限（バイト）。超えたバッファは描かずに素のまま見せる。既定は 10 MiB と 64 KiB
//	  "maxBytes": 10485760,
//	  "maxLineBytes": 65536
//	}
type settings struct {
	Enabled  *bool             `json:"enabled,omitempty"`
	Heading  *iconsSettings    `json:"heading,omitempty"`
	Bullet   *iconsSettings    `json:"bullet,omitempty"`
	Checkbox *checkboxSettings `json:"checkbox,omitempty"`
	Code     *concealSettings  `json:"code,omitempty"`
	Quote    *iconSettings     `json:"quote,omitempty"`
	Dash     *iconSettings     `json:"dash,omitempty"`
	Table    *elementSettings  `json:"table,omitempty"`
	Emphasis *concealSettings  `json:"emphasis,omitempty"`
	Link     *linkSettings     `json:"link,omitempty"`
	// Colors は、#548 より前の色の設定である。色は本体の色の名前（markdown. で始まる名前）で付けるようになったので使わず、
	// 書いてあれば、本体の設定の colors に書くよう知らせる（parseSettings）。知らない項目として設定の全体を捨てないために読む。
	Colors   json.RawMessage `json:"colors,omitempty"`
	Parser   *parserSettings `json:"parser,omitempty"`
	Compiler *string         `json:"compiler,omitempty"`
	// MaxBytes と MaxLineBytes は、描くバッファの大きさと 1 行の長さの上限（バイト）である。超えたバッファは描かずに素のまま見せる。
	MaxBytes     *int `json:"maxBytes,omitempty"`
	MaxLineBytes *int `json:"maxLineBytes,omitempty"`
}

// 描くバッファの大きさと 1 行の長さの上限の既定（仮）である。
//
//   - defaultMaxBytes は、tree-sitter の拡張機能の一覧の大きさの上限（maxDecorationSetBytes）と同じ 10 MiB にした
//   - defaultMaxLineBytes は、色コードの着色の拡張機能が長い行として扱う長さ（longLineBytes）と同じ 64 KiB にした。
//     インラインの解析は、描く範囲に掛かる段落のテキストを全体ごと解析するので、1 行が 1.8 MB の段落で 1 回の編集に CPU 1.5 秒、
//     RSS 376 MB になった（PR #527 のレビュー）
const (
	defaultMaxBytes     = 10 << 20
	defaultMaxLineBytes = 64 << 10
)

// parserSettings は、文法の取得元と版である。省いた項目は既定のままにする。
type parserSettings struct {
	Repo    string `json:"repo,omitempty"`
	Version string `json:"version,omitempty"`
}

// elementSettings は、1 つの要素を描くかである。
type elementSettings struct {
	Enabled *bool `json:"enabled,omitempty"`
}

// concealSettings は、記号を隠せる要素（インラインのコードと強調）の設定である。
// Conceal は、本体が範囲を隠せる（拡張機能 API 0.31.0 以降）ときに、記号を隠すかである（FR-381）。
type concealSettings struct {
	Enabled *bool `json:"enabled,omitempty"`
	Conceal *bool `json:"conceal,omitempty"`
}

// linkSettings は、リンクの設定である。Conceal は記号と URL を隠すか、Icons はリンクの前にアイコンを出すかである（FR-381）。
type linkSettings struct {
	Enabled *bool `json:"enabled,omitempty"`
	Conceal *bool `json:"conceal,omitempty"`
	Icons   *bool `json:"icons,omitempty"`
}

// iconsSettings は、深さやレベルで替える記号の列を持つ要素の設定である。
type iconsSettings struct {
	Enabled *bool    `json:"enabled,omitempty"`
	Icons   []string `json:"icons,omitempty"`
}

// iconSettings は、1 つの記号を持つ要素の設定である。
type iconSettings struct {
	Enabled *bool  `json:"enabled,omitempty"`
	Icon    string `json:"icon,omitempty"`
}

// checkboxSettings は、チェックボックスの設定である。
type checkboxSettings struct {
	Enabled   *bool  `json:"enabled,omitempty"`
	Unchecked string `json:"unchecked,omitempty"`
	Checked   string `json:"checked,omitempty"`
}

// colorName は、この拡張機能が描く色の種類である。本体の色の名前は colorStyles、古い本体で付ける直の色は legacyColors にある。
type colorName int

const (
	colorHeading1 colorName = iota
	colorHeading2
	colorHeading3
	colorHeading4
	colorHeading5
	colorHeading6
	colorBullet
	colorUnchecked
	colorChecked
	colorCode
	colorCodeText
	colorCodeLanguage
	colorCodeInline
	colorQuote
	colorDash
	colorTableHead
	colorTableRow
	colorBold
	colorItalic
	colorStrikethrough
	colorLink
	colorURL
	numColors
)

// colorStyles は、colorName の本体の色の名前である（#548。本体の ui.StyleMarkdown...。docs/usage.md の「見た目の設定」の表）。
// 利用者は、本体の設定の colors と配色（colorscheme）でこの名前の色を変える。
var colorStyles = [numColors]string{
	ui.StyleMarkdownHeading1, ui.StyleMarkdownHeading2, ui.StyleMarkdownHeading3,
	ui.StyleMarkdownHeading4, ui.StyleMarkdownHeading5, ui.StyleMarkdownHeading6,
	ui.StyleMarkdownBullet, ui.StyleMarkdownCheckboxUnchecked, ui.StyleMarkdownCheckboxChecked,
	ui.StyleMarkdownCode, ui.StyleMarkdownCodeText, ui.StyleMarkdownCodeLanguage, ui.StyleMarkdownCodeInline,
	ui.StyleMarkdownQuote, ui.StyleMarkdownDash, ui.StyleMarkdownTableHead, ui.StyleMarkdownTableRow,
	ui.StyleMarkdownBold, ui.StyleMarkdownItalic, ui.StyleMarkdownStrikethrough, ui.StyleMarkdownLink, ui.StyleMarkdownURL,
}

// legacyColors は、本体の色の名前を知らない古い本体（拡張機能 API が styleAPIVersion より古い）で付ける直の色（ext.TextAttr）である。
// 値は、本体に同梱した配色 iceberg の同じ名前の色（internal/config/colors/iceberg.jsonc）と同じで、2026-12-03 にオーナーの nvim
// （iceberg.vim の配色と render-markdown.nvim のコミット d0eec75532054052517b493f70d9e804fb40a35c、nvim-treesitter のコミット
// d3b72927d068ca6d30a7e2abf2eea660a14414a9）を tmux で動かし、capture-pane -e で読んだ色である（render-markdown.nvim のグループとの対応は
// iceberg.jsonc のコメント）。bold と italic は本体の既定（太字と斜体）と同じ飾り、bullet と table.row は色なしである。
// 古い本体では、本体の配色を替えてもこの色は変わらない。
var legacyColors = [numColors]ext.TextAttr{
	colorHeading1:      {Fg: "#e2a478", Bg: "#3a4850"},
	colorHeading2:      {Fg: "#e2a478", Bg: "#232830"},
	colorHeading3:      {Fg: "#e2a478", Bg: "#232830"},
	colorHeading4:      {Fg: "#e2a478", Bg: "#38272f"},
	colorHeading5:      {Fg: "#e2a478", Bg: "#272c42"},
	colorHeading6:      {Fg: "#e2a478", Bg: "#1e2132"},
	colorBullet:        {},
	colorUnchecked:     {Fg: "#b4be82"},
	colorChecked:       {Fg: "#b4be82"},
	colorCode:          {Bg: "#1e2132"},
	colorCodeText:      {Fg: "#b4be82"},
	colorCodeLanguage:  {Fg: "#c6c8d1", Bg: "#1e2132"},
	colorCodeInline:    {Fg: "#b4be82", Bg: "#1e2132"},
	colorQuote:         {Fg: "#b4be82"},
	colorDash:          {Fg: "#444b71"},
	colorTableHead:     {Fg: "#e2a478"},
	colorTableRow:      {},
	colorBold:          {Bold: true},
	colorItalic:        {Italic: true},
	colorStrikethrough: {Fg: "#6b7089"},
	colorLink:          {Fg: "#84a0c6", Underline: true},
	colorURL:           {Fg: "#84a0c6", Underline: true},
}

// paint は、1 つの色の種類の付け方である。本体の色の名前（style）か、直の色（attr）のどちらか一方を持つ。
// 両方とも空なら色を付けない（古い本体での bullet と table.row）。
type paint struct {
	// style は、本体の色の名前である。本体が styleAPIVersion 以降のときに使う。
	style string
	// attr は、古い本体で付ける直の色である。同じ種類の範囲は同じポインターを指す（ext.Decoration.Attr の doc。本体は読むだけにする）。
	attr *ext.TextAttr
}

// none は、色を付けないかを返す。
func (p paint) none() bool { return p.style == "" && p.attr == nil }

// chunk は、文字列 text をこの色で描く仮想テキストの 1 つの文字列を返す。
func (p paint) chunk(text string) ext.VirtualTextChunk {
	return ext.VirtualTextChunk{Text: text, Style: p.style, Attr: p.attr}
}

// paints は、本体が色の名前を知る（named）かで、色の種類ごとの付け方を返す。
//
// req: FR-384
func paints(named bool) [numColors]paint {
	var out [numColors]paint
	for i := range numColors {
		if named {
			out[i] = paint{style: colorStyles[i]}
		} else {
			out[i] = paint{attr: attrPtr(legacyColors[i])}
		}
	}
	return out
}

// 記号の既定は、render-markdown.nvim（コミット d0eec75532054052517b493f70d9e804fb40a35c）の lua/render-markdown/settings.lua の既定である。
var (
	defaultHeadingIcons = []string{"󰲡 ", "󰲣 ", "󰲥 ", "󰲧 ", "󰲩 ", "󰲫 "}
	defaultBulletIcons  = []string{"●", "○", "◆", "◇"}
)

const (
	defaultUnchecked = "󰄱 "
	defaultChecked   = "󰱒 "
	defaultQuoteIcon = "▋"
	defaultDashIcon  = "─"
)

// config は、settings を検査して既定値を埋めたものである。作った後は変えない。
type config struct {
	// enabled は、起動したときに描くかである。
	enabled bool
	// grammar は、文法の取得元と版と C コンパイラである。
	grammar grammarSource
	// maxBytes と maxLineBytes は、描くバッファの大きさと 1 行の長さの上限（バイト）である。
	maxBytes, maxLineBytes int
	// heading から link は、要素ごとに描くかである。
	heading, bullet, checkbox, code, quote, dash, table, emphasis, link bool
	// codeConceal、emphasisConceal、linkConceal は、要素の記号（とリンクの URL）を隠すかである。linkIcons は、リンクの前にアイコンを出すかである。
	// どれも、要素を描き（code、emphasis、link が true）、本体が範囲を隠せるときにだけ効く（renderer.concealing）。
	codeConceal, emphasisConceal, linkConceal, linkIcons bool

	headingIcons, bulletIcons []string
	unchecked, checked        string
	quoteIcon, dashIcon       string
	// named は、本体の色の名前で色を付けるか（本体が styleAPIVersion 以降か）である。
	named bool
	// colors は、色の種類ごとの付け方である（paints）。
	colors [numColors]paint
}

// defaultConfig は、設定を書かなかったときの config を返す。named は、本体の色の名前で色を付けるかである。
func defaultConfig(named bool) *config {
	c := &config{
		named: named, colors: paints(named),
		enabled: true, heading: true, bullet: true, checkbox: true, code: true, quote: true, dash: true, table: true, emphasis: true, link: true,
		codeConceal: true, emphasisConceal: true, linkConceal: true, linkIcons: true,
		headingIcons: defaultHeadingIcons, bulletIcons: defaultBulletIcons,
		unchecked: defaultUnchecked, checked: defaultChecked, quoteIcon: defaultQuoteIcon, dashIcon: defaultDashIcon,
		grammar:  grammarSource{repo: defaultGrammarRepo, version: defaultGrammarVersion, compiler: defaultCompiler},
		maxBytes: defaultMaxBytes, maxLineBytes: defaultMaxLineBytes,
	}
	return c
}

// attrPtr は、a が空なら nil を、そうでなければ a の写しへのポインターを返す。
func attrPtr(a ext.TextAttr) *ext.TextAttr {
	if a == (ext.TextAttr{}) {
		return nil
	}
	return &a
}

// parseSettings は、initialize の settings を読んで検査する。settings が無ければ既定の設定を返す。
// named は、本体の色の名前で色を付けるか（本体が styleAPIVersion 以降か）である。
// 誤りのある項目は使わずに既定のままにし、誤りを並べて返す（呼び出し側は、最初の buffer/open で利用者に知らせる）。
// #548 より前の色の設定（colors）は、本体によらず使わずに知らせる。本体が名前を知れば本体の設定の colors に書くよう案内し、
// 古い本体では、本体を 0.33.0 以降にすれば変えられることを案内する（古い本体の colors は markdown. の名前を受け付けないため）。
//
// req: FR-365, FR-381, FR-384
func parseSettings(raw json.RawMessage, named bool) (*config, []string) {
	c := defaultConfig(named)
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || string(trimmed) == "null" {
		return c, nil
	}
	var s settings
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&s); err != nil {
		return c, []string{fmt.Sprintf("extensions.settings.markdown を読めない: %v", err)}
	}
	var problems []string
	set := func(dst *bool, v *bool) {
		if v != nil {
			*dst = *v
		}
	}
	set(&c.enabled, s.Enabled)
	if p := s.Parser; p != nil {
		for _, f := range []struct {
			name, v string
			dst     *string
		}{{"repo", p.Repo, &c.grammar.repo}, {"version", p.Version, &c.grammar.version}} {
			switch {
			case f.v == "":
			case strings.HasPrefix(f.v, "-"):
				problems = append(problems, fmt.Sprintf("parser.%s %q は - で始めない", f.name, extmgr.RedactURL(f.v)))
			default:
				*f.dst = f.v
			}
		}
	}
	for _, f := range []struct {
		name string
		v    *int
		dst  *int
	}{{"maxBytes", s.MaxBytes, &c.maxBytes}, {"maxLineBytes", s.MaxLineBytes, &c.maxLineBytes}} {
		switch {
		case f.v == nil:
		case *f.v <= 0:
			problems = append(problems, fmt.Sprintf("%s は 1 以上の整数にする", f.name))
		default:
			*f.dst = *f.v
		}
	}
	if s.Compiler != nil {
		if *s.Compiler == "" {
			problems = append(problems, "compiler は空でない文字列にする")
		} else {
			c.grammar.compiler = *s.Compiler
		}
	}
	if h := s.Heading; h != nil {
		set(&c.heading, h.Enabled)
		if h.Icons != nil {
			if err := checkIcons(h.Icons, 0); err != nil {
				problems = append(problems, "heading.icons: "+err.Error())
			} else {
				c.headingIcons = h.Icons
			}
		}
	}
	if b := s.Bullet; b != nil {
		set(&c.bullet, b.Enabled)
		if b.Icons != nil {
			if err := checkIcons(b.Icons, 1); err != nil {
				problems = append(problems, "bullet.icons: "+err.Error())
			} else {
				c.bulletIcons = b.Icons
			}
		}
	}
	if b := s.Checkbox; b != nil {
		set(&c.checkbox, b.Enabled)
		for _, f := range []struct {
			name string
			v    string
			dst  *string
		}{{"unchecked", b.Unchecked, &c.unchecked}, {"checked", b.Checked, &c.checked}} {
			if f.v == "" {
				continue
			}
			if err := checkIcons([]string{f.v}, 0); err != nil {
				problems = append(problems, "checkbox."+f.name+": "+err.Error())
				continue
			}
			*f.dst = f.v
		}
	}
	for _, f := range []struct {
		name string
		v    *iconSettings
		on   *bool
		icon *string
	}{{"quote", s.Quote, &c.quote, &c.quoteIcon}, {"dash", s.Dash, &c.dash, &c.dashIcon}} {
		if f.v == nil {
			continue
		}
		set(f.on, f.v.Enabled)
		if f.v.Icon == "" {
			continue
		}
		if err := checkIcons([]string{f.v.Icon}, 1); err != nil {
			problems = append(problems, f.name+".icon: "+err.Error())
			continue
		}
		*f.icon = f.v.Icon
	}
	if s.Table != nil {
		set(&c.table, s.Table.Enabled)
	}
	for _, f := range []struct {
		v           *concealSettings
		on, conceal *bool
	}{{s.Code, &c.code, &c.codeConceal}, {s.Emphasis, &c.emphasis, &c.emphasisConceal}} {
		if f.v != nil {
			set(f.on, f.v.Enabled)
			set(f.conceal, f.v.Conceal)
		}
	}
	if l := s.Link; l != nil {
		set(&c.link, l.Enabled)
		set(&c.linkConceal, l.Conceal)
		set(&c.linkIcons, l.Icons)
	}
	switch {
	case len(s.Colors) == 0:
	case named:
		problems = append(problems, "colors は使わない。色は本体の設定の colors に markdown.heading1 などの名前で書く")
	default:
		// 古い本体は markdown. の名前を知らないので、本体の colors に書いても効かない（本体が未知の名前として知らせる）。
		problems = append(problems, "colors は使わない。本体を拡張機能 API 0.33.0 以降にすると、本体の設定の colors に markdown.heading1 などの名前で書いて変えられる")
	}
	for i := range problems {
		problems[i] = "extensions.settings.markdown." + problems[i]
	}
	return c, problems
}

// checkIcons は、記号の列を検査する。width が 0 でなければ、どの記号も表示幅が width であることを求める（本文の 1 文字に重ねる記号）。
// 空の列、空の記号、改行とタブ文字を含む記号は誤りにする。
func checkIcons(icons []string, width int) error {
	if len(icons) == 0 {
		return errors.New("空の列は書けない")
	}
	for _, s := range icons {
		if s == "" || strings.ContainsAny(s, "\t\r\n") {
			return fmt.Errorf("%q は書けない（空の記号と、タブ文字と改行を含む記号は書けない）", s)
		}
		if width > 0 && ui.StringWidth(s, ui.DefaultTabStop) != width {
			return fmt.Errorf("%q は表示幅を %d にする", s, width)
		}
	}
	return nil
}
