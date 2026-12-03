package main

import (
	"regexp"
	"strings"
)

// リンクのアイコン（render-markdown.nvim の link の既定。コミット d0eec75532054052517b493f70d9e804fb40a35c の
// lua/render-markdown/settings.lua）。アイコンは、リンクの始まりの位置に inline の仮想テキストで置く（#530。FR-379）。
const (
	// iconHyperlink は、URL が下の表のどれにも合わないリンクと、参照のリンク（[文字][ref]）のアイコンである（link.hyperlink）。
	iconHyperlink = "\U000f0339 "
	// iconImage は、画像（![説明](URL)）のアイコンである（link.image）。URL が下の表に合えば、表のアイコンにする（link.image_custom の既定の true）。
	iconImage = "\U000f0976 "
	// iconEmail は、<> で囲んだメールアドレスのアイコンである（link.email）。
	iconEmail = "\U000f0013 "
)

// linkIconRule は、URL の形で選ぶアイコンの 1 つである（render-markdown.nvim の link.custom の 1 項目）。
type linkIconRule struct {
	icon string
	// prefix が空でなければ、URL がこれで始まるときに合う（kind を書かない項目の Lua のパターン ^http）。
	prefix string
	// host が nil でなければ、kind が url の項目の判定をする（linkIconRule.match）。
	host *regexp.Regexp
	// priority は、複数の項目が合ったときに比べる値で、render-markdown.nvim と同じくパターンの文字列の長さである。大きいほうを使う。
	priority int
}

// urlRule は、kind が url の項目を作る。pattern は、Lua のパターンを Go の正規表現に直したものである（%.を \. に）。
// luaLen は、もとの Lua のパターンの長さ（優先度）である。
func urlRule(icon, pattern string, luaLen int) linkIconRule {
	return linkIconRule{icon: icon, host: regexp.MustCompile(`^(.*)(?:` + pattern + `)`), priority: luaLen}
}

// linkIconRules は、render-markdown.nvim の link.custom の既定の表である。
var linkIconRules = []linkIconRule{
	{icon: "\U000f059f ", prefix: "http", priority: len("^http")},
	urlRule(" ", `apple\.com`, len("apple%.com")),
	urlRule("\U000f066f ", `discord\.com`, len("discord%.com")),
	urlRule("\U000f02a4 ", `github\.com`, len("github%.com")),
	urlRule("\U000f0ba0 ", `gitlab\.com`, len("gitlab%.com")),
	urlRule("\U000f02ad ", `google\.com`, len("google%.com")),
	urlRule(" ", `ycombinator\.com`, len("ycombinator%.com")),
	urlRule("\U000f033b ", `linkedin\.com`, len("linkedin%.com")),
	urlRule(" ", `microsoft\.com`, len("microsoft%.com")),
	urlRule(" ", `neovim\.io`, len("neovim%.io")),
	urlRule("\U000f044d ", `reddit\.com`, len("reddit%.com")),
	urlRule("\U000f04b1 ", `slack\.com`, len("slack%.com")),
	urlRule("\U000f04cc ", `stackoverflow\.com`, len("stackoverflow%.com")),
	urlRule(" ", `steampowered\.com`, len("steampowered%.com")),
	urlRule(" ", `twitter\.com`, len("twitter%.com")),
	urlRule("\U000f05ac ", `wikipedia\.org`, len("wikipedia%.org")),
	urlRule(" ", `x\.com`, len("x%.com")),
	urlRule("\U000f05c3 ", `youtube[^.]*\.com`, len("youtube[^.]*%.com")),
	urlRule("\U000f05c3 ", `youtu\.be`, len("youtu%.be")),
}

// match は、URL dest がこの項目に合うかを返す。
// kind が url の項目は、render-markdown.nvim の Config:set_link_text と同じく、パターンの前の部分（最後に合った位置の前）から
// 頭の http:// か https:// と www. を除き、残りが空か . で終わるときに合う（github.com と api.github.com は合い、notgithub.com は合わない）。
func (l linkIconRule) match(dest string) bool {
	if l.host == nil {
		return strings.HasPrefix(dest, l.prefix)
	}
	// Lua の '^(.*)' .. pattern と同じく、.* が最長に合うので、最後に現れたパターンの前を取る。
	m := l.host.FindStringSubmatch(dest)
	if m == nil {
		return false
	}
	prefix := strings.TrimPrefix(strings.TrimPrefix(m[1], "https://"), "http://")
	prefix = strings.TrimPrefix(prefix, "www.")
	return prefix == "" || strings.HasSuffix(prefix, ".")
}

// linkIcon は、URL dest のリンクのアイコンを返す。表のどれにも合わなければ fallback を返す。
// 合った項目が複数あれば、優先度の最も大きいものにする（同じ優先度なら表の後ろのもの）。
//
// req: FR-379
func linkIcon(dest, fallback string) string {
	best, icon := -1, fallback
	for _, l := range linkIconRules {
		if l.priority >= best && l.match(dest) {
			best, icon = l.priority, l.icon
		}
	}
	return icon
}
