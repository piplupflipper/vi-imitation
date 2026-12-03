package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/piplupflipper/vi-imitation/ext"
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
//	  // 色。名前ごとに既定の色を置き換える（既定とは混ぜない）。値は本体の設定の colors と同じ形（fg、bg、bold など）
//	  "colors": { "heading1": { "fg": "#e2a478", "bg": "#3a4850" } },
//	  // 文法の取得元と版（tree-sitter の拡張機能の parsers の項目の repo と version と同じ意味）と、ビルドする C コンパイラ。
//	  // 省くと既定（grammar.go の defaultGrammarRepo、defaultGrammarVersion、cc）
//	  "parser": { "repo": "https://github.com/tree-sitter-grammars/tree-sitter-markdown", "version": "v0.5.4" },
//	  "compiler": "cc",
//	  // 描くバッファの大きさと 1 行の長さの上限（バイト）。超えたバッファは描かずに素のまま見せる。既定は 10 MiB と 64 KiB
//	  "maxBytes": 10485760,
//	  "maxLineBytes": 65536
//	}
type settings struct {
	Enabled  *bool                    `json:"enabled,omitempty"`
	Heading  *iconsSettings           `json:"heading,omitempty"`
	Bullet   *iconsSettings           `json:"bullet,omitempty"`
	Checkbox *checkboxSettings        `json:"checkbox,omitempty"`
	Code     *concealSettings         `json:"code,omitempty"`
	Quote    *iconSettings            `json:"quote,omitempty"`
	Dash     *iconSettings            `json:"dash,omitempty"`
	Table    *elementSettings         `json:"table,omitempty"`
	Emphasis *concealSettings         `json:"emphasis,omitempty"`
	Link     *linkSettings            `json:"link,omitempty"`
	Colors   map[string]colorSettings `json:"colors,omitempty"`
	Parser   *parserSettings          `json:"parser,omitempty"`
	Compiler *string                  `json:"compiler,omitempty"`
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

// colorSettings は、1 つの色の名前の値である。本体の設定の colors の値と同じ項目を持つ（ext.TextAttr の JSON と同じ）。
type colorSettings struct {
	Fg        string `json:"fg,omitempty"`
	Bg        string `json:"bg,omitempty"`
	Sp        string `json:"sp,omitempty"`
	Bold      bool   `json:"bold,omitempty"`
	Italic    bool   `json:"italic,omitempty"`
	Underline bool   `json:"underline,omitempty"`
	Undercurl bool   `json:"undercurl,omitempty"`
	Reverse   bool   `json:"reverse,omitempty"`
}

// colorName は、この拡張機能が描く色の名前である。設定の colors の名前で、表は defaultColors にある。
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

// colorNames は、colorName の設定の上の名前である。
var colorNames = [numColors]string{
	"heading1", "heading2", "heading3", "heading4", "heading5", "heading6",
	"bullet", "checkbox.unchecked", "checkbox.checked",
	"code", "code.language", "code.inline",
	"quote", "dash", "table.head", "table.row",
	"bold", "italic", "strikethrough", "link", "url",
}

// defaultColors は、色の既定である。
//
// 本体の色の名前（ext.Decoration.Style）には Markdown の要素に当たるものが無いので、どれも直の色（ext.TextAttr）で付ける。
// 値は、2026-12-03 にオーナーの nvim（iceberg.vim の配色と render-markdown.nvim のコミット d0eec75532054052517b493f70d9e804fb40a35c、
// nvim-treesitter のコミット d3b72927d068ca6d30a7e2abf2eea660a14414a9）を tmux で動かし、capture-pane -e で読んだ色である。
// render-markdown.nvim のハイライトグループとの対応は次のとおりである。
//
//   - heading1〜heading6: 文字は RenderMarkdownH1〜H6（@markup.heading.N.markdown）、背景は RenderMarkdownH1Bg〜H6Bg
//     （DiffText、DiffAdd、DiffChange、DiffDelete、Visual、CursorColumn）
//   - bullet: RenderMarkdownBullet（Normal）。色を付けない
//   - checkbox.unchecked、checkbox.checked: RenderMarkdownUnchecked、RenderMarkdownChecked（@markup.list.unchecked、@markup.list.checked）
//   - code: RenderMarkdownCode（ColorColumn）の背景と、コードブロックの本文の @markup.raw.block の文字の色
//   - code.language: 言語の名前。render-markdown.nvim は nvim-web-devicons の言語ごとの色で描くが、この拡張機能は言語の表を持たないので、
//     本文の文字の色（Normal）にした
//   - code.inline: RenderMarkdownCodeInline と @markup.raw
//   - quote: RenderMarkdownQuote（@markup.quote）。記号と引用の本文の文字の色
//   - dash: RenderMarkdownDash（LineNr）
//   - table.head、table.row: RenderMarkdownTableHead（@markup.heading）、RenderMarkdownTableRow（Normal）
//   - bold、italic: @markup.strong、@markup.italic
//   - strikethrough: @markup.strikethrough。nvim は打ち消し線を引くが、本体の飾り（ext.TextAttr）に打ち消し線が無いので、
//     iceberg の Comment の文字の色で薄く見せる
//   - link、url: @markup.link.label と @markup.link.url
var defaultColors = [numColors]ext.TextAttr{
	colorHeading1:      {Fg: "#e2a478", Bg: "#3a4850"},
	colorHeading2:      {Fg: "#e2a478", Bg: "#232830"},
	colorHeading3:      {Fg: "#e2a478", Bg: "#232830"},
	colorHeading4:      {Fg: "#e2a478", Bg: "#38272f"},
	colorHeading5:      {Fg: "#e2a478", Bg: "#272c42"},
	colorHeading6:      {Fg: "#e2a478", Bg: "#1e2132"},
	colorBullet:        {},
	colorUnchecked:     {Fg: "#b4be82"},
	colorChecked:       {Fg: "#b4be82"},
	colorCode:          {Fg: "#b4be82", Bg: "#1e2132"},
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
	// colors は、色の名前ごとの直の色である。色の無い名前（bullet と table.row の既定）は nil である。
	// 同じ名前の範囲は同じポインターを指す（ext.Decoration.Attr の doc。本体は読むだけにする）。
	colors [numColors]*ext.TextAttr
}

// defaultConfig は、設定を書かなかったときの config を返す。
func defaultConfig() *config {
	c := &config{
		enabled: true, heading: true, bullet: true, checkbox: true, code: true, quote: true, dash: true, table: true, emphasis: true, link: true,
		codeConceal: true, emphasisConceal: true, linkConceal: true, linkIcons: true,
		headingIcons: defaultHeadingIcons, bulletIcons: defaultBulletIcons,
		unchecked: defaultUnchecked, checked: defaultChecked, quoteIcon: defaultQuoteIcon, dashIcon: defaultDashIcon,
		grammar:  grammarSource{repo: defaultGrammarRepo, version: defaultGrammarVersion, compiler: defaultCompiler},
		maxBytes: defaultMaxBytes, maxLineBytes: defaultMaxLineBytes,
	}
	for i := range numColors {
		c.colors[i] = attrPtr(defaultColors[i])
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
// 誤りのある項目は使わずに既定のままにし、誤りを並べて返す（呼び出し側は、最初の buffer/open で利用者に知らせる）。
//
// req: FR-365, FR-381
func parseSettings(raw json.RawMessage) (*config, []string) {
	c := defaultConfig()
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
				problems = append(problems, fmt.Sprintf("parser.%s %q は - で始めない", f.name, f.v))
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
	names := slices.Sorted(func(yield func(string) bool) {
		for n := range s.Colors {
			if !yield(n) {
				return
			}
		}
	})
	for _, name := range names {
		i := slices.Index(colorNames[:], name)
		if i < 0 {
			problems = append(problems, fmt.Sprintf("colors: 知らない名前 %q（使える名前: %s）", name, strings.Join(colorNames[:], "、")))
			continue
		}
		v := s.Colors[name]
		a := ext.TextAttr{Fg: v.Fg, Bg: v.Bg, Sp: v.Sp, Bold: v.Bold, Italic: v.Italic, Underline: v.Underline, Undercurl: v.Undercurl, Reverse: v.Reverse}
		if err := a.Validate(); err != nil {
			problems = append(problems, fmt.Sprintf("colors.%s: %v", name, err))
			continue
		}
		c.colors[i] = attrPtr(a)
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
