package command

import (
	"slices"
	"strings"
	"testing"

	"github.com/piplupflipper/vi-imitation/internal/buffer"
	"github.com/piplupflipper/vi-imitation/internal/fold"
	"github.com/piplupflipper/vi-imitation/internal/option"
)

// このファイルの *TagCases の期待値は、sandwichCases と同じく、Neovim 0.12.5 と vim-sandwich（74cf93d58ccc567d8e2310a69860f1b93af19403）の
// 既定の設定で、keys を feedkeys(keys, "xt") で入力した結果である（2026-12-24）。空の行（<CR>）のレシピだけを外した。
// vim-sandwich と意図して変えた点のケースは、ownTagCases にある。

// addTagCases は、タグで囲む sa（FR-490）である。
var addTagCases = []surroundCase{
	{"w|ord", "saiwtp<CR>", "<p>word</p>", "0:3"},
	{"w|ord x", "saiwTp.a<CR>", `<p class="a">word</p> x`, "0:13"},
	{"w|ord x", "saiwt<CR>", "word x", "0:1"},
	{"w|ord x", "saiwt<Esc>", "word x", "0:1"},
	{"|a b", "saiwTp<CR>u", "a b", "0:0"},
	{"|a b", "vesatp.x<CR>", `<p class="x">a b</p>`, "0:13"},
	{"a|a bb", "viwsatb<CR>", "<b>aa</b> bb", "0:3"},
	{"w|ord x", "2saiwta<CR>b<CR>", "b<a>word</a>b x", "0:4"},
	{"w|ord x", "2saiwta<CR>(", "(<a>word</a>) x", "0:4"},
	{"|(word)", "v$hsatb<CR>", "<b>(word)</b>", "0:3"},
	// 行単位の対象では、開始タグと終了タグを独立した行にする。
	{"a|a\nbb\n\ncc", "saiptdetails<CR>", "<details>\naa\nbb\n</details>\n\ncc", "1:0"},
	{"  a|a\n    bb\n\ncc", "saiptdetails<CR>", "  <details>\n  aa\n    bb\n    </details>\n\ncc", "1:2"},
	{"a|a\nbb\n\ncc", "Vjsatdetails<CR>", "<details>\naa\nbb\n</details>\n\ncc", "1:0"},
	{"|a\n\nb", "saiptp<CR>.", "<p>\n<p>\na\n</p>\n</p>\n\nb", "1:0"},
	// 省略の書き方。
	{"|x", "saiwt.a.b<CR>", `<div class="a b">x</div>`, "0:17"},
	{"|x", "saiwt#a<CR>", `<div id="a">x</div>`, "0:12"},
	{"|x", "saiwta[href=x]<CR>", `<a href="x">x</a>`, "0:12"},
	{"|x", `saiwta[href="x y" b]<CR>`, `<a href="x y" b="">x</a>`, "0:19"},
	{"|x", "saiwta[b='x y']<CR>", "<a b='x y'>x</a>", "0:11"},
	{"|x", "saiwta[]<CR>", "<a>x</a>", "0:3"},
	{"|x", "saiwta[b][c=1]<CR>", `<a b="" c="1">x</a>`, "0:14"},
	{"|x", "saiwta[b=1][b=2]<CR>", `<a b="2">x</a>`, "0:9"},
	{"|x", "saiwta.b[class=x]<CR>", `<a class="x">x</a>`, "0:13"},
	{"|x", "saiwta[id=x]#b<CR>", `<a id="b">x</a>`, "0:10"},
	{"|x", "saiwta[=x]<CR>", `<a ="x">x</a>`, "0:8"},
	{"|x", "saiwta[b==x]<CR>", `<a b="" ="x">x</a>`, "0:13"},
	{"|x", "saiwta[b= x]<CR>", `<a b="" x="">x</a>`, "0:13"},
	{"|x", "saiwta[b=]<CR>", `<a b="">x</a>`, "0:8"},
	{"|x", `saiwta[b="x"c]<CR>`, `<a b="x" c="">x</a>`, "0:14"},
	{"|x", "saiwta.<CR>", `<a class="">x</a>`, "0:12"},
	{"|x", "saiwta..b<CR>", `<a class="b">x</a>`, "0:13"},
	{"|x", "saiwt[b]<CR>", `<div b="">x</div>`, "0:10"},
	{"|x", `saiwtdiv."q"<CR>`, `<div class="q">x</div>`, "0:15"},
	// 省略の書き方として読めなければ、打った文字列をそのまま開始タグに入れる。
	{"|x", "saiwtdetails open<CR>", "<details open>x</details>", "0:14"},
	{"|x", `saiwta href="x"<CR>`, `<a href="x">x</a>`, "0:12"},
	{"|x", "saiwta  href='x'<CR>", "<a  href='x'>x</a>", "0:13"},
}

// deleteTagCases は、タグの囲みを消す sd と sdb（FR-491）である。
var deleteTagCases = []surroundCase{
	{"<p>w|ord</p>", "sdt", "word", "0:0"},
	{"<p>w|ord</p>", "sdT", "word", "0:0"},
	{"|<p>word</p>", "sdt", "word", "0:0"},
	{"<p|>word</p>", "sdt", "word", "0:0"},
	{"<p>word|</p>", "sdt", "word", "0:0"},
	{"<p>word</p|>", "sdt", "word", "0:0"},
	{`<p class="a">w|ord</p>`, "sdt", "word", "0:0"},
	{`<div><p class="a">w|ord</p> x</div>`, "sdt.", "word x", "0:0"},
	{"<p>w|ord", "sdt", "<p>word", "0:4"},
	{"w|ord</p>", "sdt", "word</p>", "0:1"},
	{"a < b && c| > d", "sdt", "a < b && c > d", "0:10"},
	{"a < b && c| > d", "sdb", "a  b && c  d", "0:2"},
	{"<my-x>w|ord</my-x>", "sdt", "word", "0:0"},
	{"<P>w|ord</P>", "sdt", "word", "0:0"},
	// 入れ子は、名前ごとに数える。
	{"<p><b>a</b> w|ord <b>a</b></p>", "sdt", "<b>a</b> word <b>a</b>", "0:0"},
	{"<p><p>a</p> w|ord</p>", "sdt", "<p>a</p> word", "0:0"},
	{"<b><i>w|ord</b></i>", "sdt", "<b>word</b>", "0:3"},
	{"<ul>\n  <li>a|</li>\n  <li>b</li>\n</ul>", "sdt.", "  a\n  <li>b</li>", "0:2"},
	{"<p> | <div>w</div></p>\nx", "sdt", "  <div>w</div>\nx", "0:2"},
	{" | <div>w</div>\nx", "sdt", "  <div>w</div>\nx", "0:1"},
	{`<p title="a>b">w|ord</p>`, "sdt", "word", "0:0"},
	{`<p title="a>b" |x>word</p>`, "sdt", "word", "0:0"},
	{"<!-- <p>w|ord</p> -->", "sdt", "<!-- word -->", "0:5"},
	// 行をまたぐ開始タグ。
	{"<p\n class=\"a\">\nw|ord</p>", "sdt", "word", "0:0"},
	{"<p\n class=\"a\">\nw|ord</p>", "sdb", "word", "0:0"},
	// 空白だけになった開始タグの行と終了タグの行は、行ごと消す。
	{"<div>\nw|ord\n</div>", "sdt", "word", "0:0"},
	{"<div>\n  w|ord\n</div>\nx", "sdt", "  word\nx", "0:2"},
	{"<div>\n  w|ord\n</div>", "sdb", "  word", "0:2"},
	{"  <div>\n    w|ord\n  </div>", "sdt", "    word", "0:4"},
	{"    <div>\nwo|rd\n    </div>", "sdt", "word", "0:0"},
	{"x <div>\n  w|ord\n</div> y", "sdt", "x \n  word\n y", "0:1"},
	{"<div>wo|rd\n</div>", "sdt", "word", "0:0"},
	{"<div>\nwo|rd</div>", "sdt", "word", "0:0"},
	{"<div>\n\nwo|rd\n\n</div>", "sdt", "\nword\n", "0:0"},
	{"<div>|\n</div>", "sdt", "", "0:0"},
	{"<div>\n<p>wo|rd</p>\n</div>", "sdt.", "word", "0:0"},
	{"    <div>\nwo|rd\n    </div>", "sdtu", "    <div>\nword\n    </div>", "0:4"},
	// sdb は、最も近い囲みがタグなら、タグを消す。
	{`<p class="a">w|ord</p>`, "sdb", "word", "0:0"},
	{"(<b>w|ord</b>)", "sdb", "(word)", "0:1"},
	{"<b>(w|ord)</b>", "sdb", "<b>word</b>", "0:3"},
	{"<b>(w|ord)</b>", "sdb.", "word", "0:0"},
	{"<b>|(word)</b>", "sdb", "(word)", "0:0"},
	{`<b a="x|y">word</b>`, "sdb", "<b a=xy>word</b>", "0:5"},
	{"(\n<b>\nx|y\n</b>\n)", "sdb", "(\nxy\n)", "1:0"},
	{"(\n<b>\nx|y\n</b>\n)", "sdb.", "\nxy\n", "0:0"},
}

// replaceTagCases は、タグの囲みを替える sr と srb（FR-491）のうち、vim-sandwich と同じものである。t は名前だけを、T は全体を替える。
var replaceTagCases = []surroundCase{
	{`<p class="a">w|ord</p>`, "srttdiv<CR>", `<div class="a">word</div>`, "0:4"},
	{`<p class="a">w|ord</p>`, "srttdiv.b<CR>", `<div class="b" class="a">word</div>`, "0:14"},
	{`<p class="a">w|ord</p>`, "srTTdiv.b<CR>", `<div class="b">word</div>`, "0:15"},
	{`<b |a="xy">word</b>`, "srttu<CR>", `<u a="xy">word</u>`, "0:2"},
	{`<p title="a>b">w|ord</p>`, "srttdiv<CR>", `<div title="a>b">word</div>`, "0:4"},
	{"<foo.bar x>w|ord</foo.bar>", "srttu<CR>", "<u x>word</u>", "0:2"},
	{"<a:b>w|ord</a:b>", "srttu<CR>", "<u>word</u>", "0:2"},
	{"<p>w|ord</p>", "srtt<CR>", "<p>word</p>", "0:4"},
	{"<p>w|ord</p>", "srtt<Esc>", "<p>word</p>", "0:4"},
	{"<p>a <br> w|ord</p>", "srttdiv<CR>", "<div>a <br> word</div>", "0:4"},
	{"<p>a <br /> w|ord</p>", "srttdiv<CR>", "<div>a <br /> word</div>", "0:4"},
	{`<div><p class="a">w|ord</p> x</div>`, "2srttb<CR>", `<b><p class="a">word</p> x</b>`, "0:2"},
	{"<p\n class=\"a\">\nw|ord</p>", "srttdiv<CR>", "<div\n class=\"a\">\nword</div>", "1:1"},
	{"<p\n class=\"a\">\nw|ord</p>", "srTTdiv<CR>", "<div>\nword</div>", "1:0"},
	{"<div>\n  w|ord\n</div>", "srttp<CR>", "<p>\n  word\n</p>", "0:2"},
	{"<div>\n  w|ord\n</div>", "srTTp<CR>", "<p>\n  word\n</p>", "1:2"},
	{"<div>\n  wo|rd\n</div>", "srttp<CR>u", "<div>\n  word\n</div>", "0:1"},
	{"<ul>\n  <li>a|</li>\n  <li>b</li>\n</ul>", "srttp<CR>j.", "<ul>\n  <p>a</p>\n  <p>b</p>\n</ul>", "2:4"},
	// タグとほかの囲みの間。
	{`<p class="a">w|ord</p>`, "srT(", "(word)", "0:1"},
	{`<p class="a">w|ord</p>`, "srbtdiv<CR>", `<div class="a">word</div>`, "0:4"},
	{"<b>|(word)</b>", "srb[", "<b>[word]</b>", "0:4"},
	{`<p>"a|"</p>`, "2srbtb<CR>", `<b>"a"</b>`, "0:2"},
	{"(w|ord)", "sr(Tb<CR>", "<b>word</b>", "0:3"},
}

// tagRuleCases は、タグの囲みを替えるときの規則（surroundReplacement）のケースである。名前だけを替えて属性を残すのは、タグを t に
// 替えるときだけで、そのほかの組は、囲みの全体を、囲みの全体に替える。期待値は設計から決めた。
var tagRuleCases = []surroundCase{
	{`<b k="v">|x</b>`, "srttp<CR>", `<p k="v">x</p>`, "0:2"},
	{`<b k="v">|x</b>`, "srbtp<CR>", `<p k="v">x</p>`, "0:2"},
	{`<b k="v">|x</b>`, "srTTp<CR>", "<p>x</p>", "0:3"},
	{`<b k="v">|x</b>`, "srb(", "(x)", "0:1"},
	{`<b k="v">|x</b>`, "srt(", "(x)", "0:1"},
	{"(|x)", "sr(tp<CR>", "<p>x</p>", "0:3"},
	{"(|x)", "srbtp<CR>", "<p>x</p>", "0:3"},
	{"(|x)", "sr(tp.a<CR>", `<p class="a">x</p>`, "0:13"},
	{`<b k="v">|x</b>`, "srtffn<CR>", "fn(x)", "0:3"},
	{`<b k="v">|x</b>`, "srti1<CR>2<CR>", "1x2", "0:1"},
	{`<b k="v">|x</b>`, `srt"`, `"x"`, "0:1"},
	// 前後の文字の t と T が食い違うときは、後の文字が決める。
	{`<b k="v">|x</b>`, "srTtp<CR>", `<p k="v">x</p>`, "0:2"},
	{`<b k="v">|x</b>`, "srtTp<CR>", "<p>x</p>", "0:3"},
	{`<b k="v">|x</b>`, "srbTp<CR>", "<p>x</p>", "0:3"},
	// 回数。
	{`<b k="v">"|x"</b>`, "2srb(", `("x")`, "0:1"},
	{`<b k="v">(|x)</b>`, "2srbtp<CR>", `<p k="v">(x)</p>`, "0:2"},
	{`(<b k="v">|x</b>)`, "2srbtp<CR>", `<p><b k="v">x</b></p>`, "0:3"},
	{`(<b k="v">|x</b>)`, "srb[", "([x])", "0:2"},
	{"<b k><i>|x</i></b>", "2srt(", "(<i>x</i>)", "0:1"},
	// . とマクロは、次の囲みがタグかどうかで、名前だけか全体かを決め直す。
	{`<b k="v">|x</b> (y)`, "srbtp<CR>$.", `<p k="v">x</p> <p>y</p>`, "0:18"},
	{`(|y) <b k="v">x</b>`, "srbtp<CR>$.", `<p>y</p> <p k="v">x</p>`, "0:11"},
	{"<b k>|x</b> <i>y</i>", "srb($.", "(x) (y)", "0:5"},
	{"<b k>|x</b>\n<i>y</i>", "qasrb(qj$@a", "(x)\n(y)", "1:1"},
	{"<b k>|x</b>\n(y)", "qasrbtp<CR>qj$@a", "<p k>x</p>\n<p>y</p>", "1:3"},
	{"<b k>|x</b>", "srb(u", "<b k>x</b>", "0:0"},
	// ビジュアルモード。前の文字が無いので、srb と同じに扱う。
	{`|<b k="v">x</b>`, "Vsrtp<CR>", `<p k="v">x</p>`, "0:2"},
	{"|(x)", "Vsrtp<CR>", "<p>x</p>", "0:3"},
	{`|<b k="v">x</b>`, `Vsr"`, `"x"`, "0:1"},
	{`|<b k="v">x</b>`, "Vsrfg<CR>", "g(x)", "0:2"},
	{`|<b k="v">(x)</b>`, "V2srtp<CR>ti<CR>", `<p k="v"><i>x</i></p>`, "0:12"},
	{`|(<b k="v">x</b>)`, "V2srtp<CR>(", "<p>(x)</p>", "0:4"},
	// 行をまたぐ開始タグ。
	{"<b\n k=\"v\">\n|x\n</b>", "srt(", "(\nx\n)", "1:0"},
	{"(\n|x\n)", "sr(tp<CR>", "<p>\nx\n</p>", "1:0"},
}

// visualTagCases は、ビジュアルモードの sd と sr で、選択の両端がタグの囲みのもの（FR-491）である。
var visualTagCases = []surroundCase{
	{"|<div>\n  word\n</div>", "Vjjsd", "  word", "0:2"},
	{"|<div>\n  word\n</div>", "vjj$hsd", "  word", "0:2"},
	{"  |<div>\nword\n  </div>", "vjj$hsd", "word", "0:0"},
	{`|<p class="a">word</p>`, "v$hsd", "word", "0:0"},
	{"|<p><b>a</b></p>", "v$h2sd", "a", "0:0"},
	{"|<div>\n<b>\na\n</b>\n</div>", "V4j2sd", "a", "0:0"},
	{"|<p>a</p>x", "Vsd", "<p>a</p>x", "0:0"},
	{"|<div>\n  word\n</div>", "VjjsrTp<CR>", "<p>\n  word\n</p>", "1:2"},
	{`|<p class="a">word</p>`, "v$hsrTdiv<CR>", "<div>word</div>", "0:5"},
	{`|<p class="a">word</p>`, "v$hsr(", "(word)", "0:1"},
	{"|<p><b>a</b></p>", "v$h2srTx<CR>Ty<CR>", "<x><y>a</y></x>", "0:6"},
}

// tagObjectCases は、タグの囲みのテキストオブジェクト（is、as、ib、ab。FR-491）である。
var tagObjectCases = []surroundCase{
	{`<p class="a">w|ord</p>`, "dist", `<p class="a"></p>`, "0:13"},
	{`<p class="a">w|ord</p>`, "disT", `<p class="a"></p>`, "0:13"},
	{`x<p class="a">w|ord</p>`, "dast", "x", "0:0"},
	{`<p class="a">w|ord</p>`, "dib", `<p class="a"></p>`, "0:13"},
	{`x<p class="a">w|ord</p>`, "dab", "x", "0:0"},
	{`<p class="a">w|ord</p>`, "vibd", `<p class="a"></p>`, "0:13"},
	{`x<p class="a">w|ord</p>`, "vabd", "x", "0:0"},
	{"<div>\n  w|ord\n</div>", "dib", "<div></div>", "0:5"},
	{"<div>\n  w|ord\n</div>", "dab", "", "0:0"},
	{"<p\n class=\"a\">\nw|ord</p>", "dib", "<p\n class=\"a\"></p>", "1:11"},
	{`<b a="x|y">word</b>`, "dib", `<b a="">word</b>`, "0:6"},
	{"<p>a|</p>", "yistP", "<p>aa</p>", "0:3"},
	{"<p>a|</p>", "yastP", "<p>a</p><p>a</p>", "0:7"},
	{"<p>a|</p>", "cistX<Esc>", "<p>X</p>", "0:3"},
}

// ownTagCases は、タグの囲みで、vim-sandwich と意図して変えた点（docs/vim-differences.md の「vim-sandwich との違い」）のケースである。
// 期待値は設計から決めた。
var ownTagCases = []surroundCase{
	// 終了タグの無いタグ、閉じたタグ、コメントが間にあっても、外側のタグを探す（vim-sandwich は何もしない）。
	{"<p>a <br> w|ord</p>", "sdt", "a <br> word", "0:0"},
	{"<p>a <br|> word</p>", "sdt", "a <br> word", "0:0"},
	{"<p>a <br/> w|ord</p>", "sdt", "a <br/> word", "0:0"},
	{`<p>a <img src="x"> w|ord</p>`, "sdt", `a <img src="x"> word`, "0:0"},
	{"<b><i>w|ord</b>", "sdt", "<i>word", "0:0"},
	{"<p>\n | <div>w</div>\n</p>\nx", "sdt", "  <div>w</div>\nx", "0:2"},
	{"<b><i>w|ord</b></i>", "srttu<CR>", "<b><u>word</b></u>", "0:5"},
	// コメントの中のタグは、外のタグと組にしない（vim-sandwich は、コメントの中の <p> を消す）。
	{"<p>a <!-- <p> --> w|ord</p>", "sdt", "a <!-- <p> --> word", "0:0"},
	{"<p>a <!-- </p> --> w|ord</p>", "sdt", "a <!-- </p> --> word", "0:0"},
	{"<p>a <!-- <p> w|ord --> x</p>", "sdt", "a <!-- <p> word --> x", "0:0"},
	{"<p>a <!-- <!-- <b>w|ord</b> --> x</p>", "sdt.", "a <!-- <!-- word --> x", "0:0"},
	// 名前の大文字と小文字を区別しない。
	{"<P>w|ord</p>", "sdt", "word", "0:0"},
	// 終了タグの > の前の空白と改行。
	{"<p>w|ord</p >", "srttu<CR>", "<u>word</u >", "0:2"},
	{"<p>w|ord</p\n>", "sdt", "word", "0:0"},
	// {…} の中の > は、タグの終わりにしない（vim-sandwich は " 1}>word" を残す）。
	{"<a b={() => 1}>w|ord</a>", "sdt", "word", "0:0"},
	{"<a {...{b: 1 > 0}}>w|ord</a>", "sdt", "word", "0:0"},
	// 式、総称型、URL は、タグとして読まない。
	{"if (a<b) |c </b>", "sdt", "if (a<b) c </b>", "0:9"},
	{"<https://a.b/c> |d </https:>", "sdt", "<https://a.b/c> d </https:>", "0:16"},
	{"<a/<b>|x</b>", "sdt", "<a/x", "0:3"},
	{"<b,c>|d</b>", "sdt", "<b,c>d</b>", "0:5"},
	{"<b <i>|d</b>", "sdt", "<b <i>d</b>", "0:6"},
	{"<b x=\"1>|d</b>", "sdt", "<b x=\"1>d</b>", "0:8"},
	{"<b {1>|d</b>", "sdt", "<b {1>d</b>", "0:6"},
	{"<b>|d</b x>", "sdt", "<b>d</b x>", "0:3"},
	{"<a href=x/>|d</a>", "sdt", "d", "0:0"},
	{"<a href=x />|d</a>", "sdt", "<a href=x />d</a>", "0:12"},
	// 中身の無いタグ（vim-sandwich の sdt は < だけを残す）。
	{"x\n<div>|</div>\ny", "sdt", "x\n\ny", "1:0"},
	{"a<div>|</div>b", "sdt", "ab", "0:1"},
	{"<p>|</p>", "cistX<Esc>", "<p>X</p>", "0:3"},
	// 回数は、内側から数える。
	{"<div><p>w|ord</p> x</div>", "2sdt", "<p>word</p> x", "0:0"},
	{"<div><p>w|ord</p> x</div>", "2sdb", "<p>word</p> x", "0:0"},
	{"<div><p>w|ord</p> x</div>", "2srTTb<CR>", "<b><p>word</p> x</b>", "0:3"},
	{"<div><p>w|ord</p> x</div>", "d2ist", "<div></div>", "0:5"},
	{"<div><p>w|ord</p> x</div>", "vibibd", "<div></div>", "0:5"},
	{"<div><p>w|ord</p> x</div>", "vististd", "<div></div>", "0:5"},
	// 組のあるタグの上の sdb、srb、ib は、そのタグの < と > でなく、タグの囲みを対象にする。
	{"<b|>(word)</b>", "sdb", "(word)", "0:0"},
	{"<b>word</|b>", "sdb", "word", "0:0"},
	{"<b|>(word)</b>", "srbtu<CR>", "<u>(word)</u>", "0:2"},
	{"<b|>word</b>", "dib", "<b></b>", "0:3"},
	{"<div|>\nword\n</div>", "sdb", "word", "0:0"},
	{"Vec<T|>", "sdb", "VecT", "0:3"},
	{"<p>Vec<T|> x</p>", "sdb", "<p>VecT x</p>", "0:6"},
	{"a <br|> b", "sdb", "a br b", "0:2"},
	{"<b|>word</b>", "sd<lt>", "bword</b>", "0:0"},
	{"|<p x><b y>a</b></p>", "v$h2srtx<CR>ty<CR>", "<x x><y y>a</y></x>", "0:7"},
	// 選択の両端が別々のタグなら、< と > を外さない。
	{"|<p>a</p><p>b</p>", "Vsd", "<p>a</p><p>b</p>", "0:0"},
	{"|<p>a</p><p>b</p>", "VsrTu<CR>", "<p>a</p><p>b</p>", "0:0"},
	{"|<p>\na</p\n>\n<p>b</p\n>", "V4jsd", "<p>\na</p\n>\n<p>b</p\n>", "4:0"},
	{"|<a> x <b>", "Vsd", "<a> x <b>", "0:0"},
	{`|<img src="a"> と <img src="b">`, "Vsd", `<img src="a"> と <img src="b">`, "0:0"},
	{`|<img src="a"> と <img src="b">`, "Vsrtp<CR>", `<img src="a"> と <img src="b">`, "0:0"},
	{"|<p>a</p> <br>", "Vsd", "<p>a</p> <br>", "0:0"},
	{"|</p>a<p>", "Vsd", "</p>a<p>", "0:0"},
	{"|<br/>a<br/>", "Vsd", "<br/>a<br/>", "0:0"},
	{`|<p>a</p><img alt="<">`, "Vsd", `<p>a</p><img alt="<">`, "0:0"},
	{"|<p <b>x</p>", "Vsd", "<p <b>x</p>", "0:0"},
	{"|<!-- a --> <b>", "Vsd", "<!-- a --> <b>", "0:0"},
	{"|<b>x <!-- a -->", "Vsd", "<b>x <!-- a -->", "0:0"},
	// 1 つのタグだけか、片方の端がタグでなければ、今までどおり山括弧として外す。
	{"|<p> x", "v2lsd", "p x", "0:0"},
	{"|<a b, <p>x</p> c>", "Vsd", "a b, <p>x</p> c", "0:0"},
	{"|<p>x</p> c>", "Vsd", "p>x</p> c", "0:0"},
	{"|< c <p>", "Vsd", " c <p", "0:1"},
	// 1 行の中の組を消しても、行は消さない。sa が独立した行として足したタグは、行ごと消す。
	{"a\n|\nb", "saiwtp<CR>sdt", "a\n\nb", "1:0"},
	{"a\n  <td>|</td>\nb", "sdt", "a\n  \nb", "1:1"},
	{"a\n  <td>|</td>\nb", "sdb", "a\n  \nb", "1:1"},
	{"a\n  |<td></td>\nb", "v$hsd", "a\n  \nb", "1:1"},
	{"a\n|  \nb", "saiwtp<CR>sdt", "a\n  \nb", "1:0"},
	{"a\n\n  |b\n\nc", "saiptp<CR>sdt", "a\n\n  b\n\nc", "2:2"},
	// タグの名前を読み取れなければ、何も足さない。
	{"|x", "saiwt =1<CR>", "x", "0:0"},
	{"|x", "saiwt <CR>", "x", "0:0"},
	{"|x", "saiwt[<CR>", "x", "0:0"},
	{"|x", "saiwt　p<CR>", "x", "0:0"},
	{"|x", "saiwt p<CR>", "x", "0:0"},
	{"|x", "saiwtあ<CR>", "x", "0:0"},
	{"|x", "saiwt1a<CR>", "x", "0:0"},
	{"|x", `saiwta"b<CR>`, "x", "0:0"},
	{"|x", "saiwtp<lt>b<CR>", "x", "0:0"},
	{"|x", "saiwt<lt>p><CR>", "x", "0:0"},
	{"|x", "saiwta/<CR>", "x", "0:0"},
	{"|x", "saiwta[b]c<CR>", "x", "0:0"},
	{"|x", `saiwta[b="x]<CR>`, "x", "0:0"},
	{"|x", "saiwtあ.b<CR>", "x", "0:0"},
	{"|x", "saiwtmy-x_1:b<CR>", "<my-x_1:b>x</my-x_1:b>", "0:10"},
	{"<p>|x</p>", "srtt=<CR>", "<p>x</p>", "0:3"},
	// vim-sandwich の内部の変数と重なる名前の属性も、ほかの属性と同じに扱う。
	{"|x", "saiwta[class=c].b<CR>", `<a class="c b">x</a>`, "0:15"},
	{"|x", "saiwta[className=c]<CR>", `<a className="c">x</a>`, "0:17"},
	{"|x", "saiwta[element=c]<CR>", `<a element="c">x</a>`, "0:15"},
	// 入力欄を挟むマクロ。
	{"|a\nb\nc", "qasaiwtp<CR>jq2@a", "<p>a</p>\n<p>b</p>\n<p>c</p>", "2:3"},
	{"<b>|a</b>\n<b>b</b>\n<b>c</b>", "qasrttu<CR>jq2@a", "<u>a</u>\n<u>b</u>\n<u>c</u>", "2:2"},
}

// brokenTagCases は、> までを読み取れない開始タグが本文にあるときのケースである。間に同じ名前の読み取れない開始タグがある組は、
// 外側の開始タグと内側の終了タグを組にしうるので、選ばない。期待値は設計から決めた。
var brokenTagCases = []surroundCase{
	// 属性の並びの中の <?…?> と <%…%> は、1 つの値として読む。
	{phpDoc, "3Gsdt", strings.Replace(strings.Replace(phpDoc[1:], "  <div <?php post_class(); ?>>\n", "", 1), "\n  </div>", "", 1), "1:4"},
	{phpDoc, "sdt", "  <div <?php post_class(); ?>>\n    word\n  </div>\n  <p>x</p>", "0:2"},
	{"<div>\n wo|rd\n <div <%= attrs %>>x</div>\n</div>", "sdt", " word\n <div <%= attrs %>>x</div>", "0:1"},
	{"<div>\n <div <%= a >\n b %> c>wo|rd</div>\n</div>", "sdt", "<div>\n word\n</div>", "1:1"},
	{"<div>\n <div class=<?= $c ?>>wo|rd</div>\n</div>", "srttp<CR>", "<div>\n <p class=<?= $c ?>>word</p>\n</div>", "1:3"},
	{"<div>\n <div class=a<?= $c ?>b/>wo|rd</div>\n</div>", "sdt", "<div>\n word\n</div>", "1:1"},
	{"<div><a href=<?= $u ?>/>wo|rd</a></div>", "sdt", "<div>word</div>", "0:5"},
	// 読み取れない理由ごと。
	{"<div>\n wo|rd <div <? x>x</div>\n b\n</div>", "sdt", "<div>\n word <div <? x>x</div>\n b\n</div>", "1:3"},
	{"<div>\n wo|rd <div <% x>x</div>\n b\n</div>", "sdt", "<div>\n word <div <% x>x</div>\n b\n</div>", "1:3"},
	{"<div>\n wo|rd <div <b>>x</div>\n b\n</div>", "sdt", "<div>\n word <div <b>>x</div>\n b\n</div>", "1:3"},
	{"<div>\n <div a={{}>wo|rd</div>\n b\n</div>", "sdt", "<div>\n <div a={{}>word</div>\n b\n</div>", "1:14"},
	{"<div>\n wo|rd <div title=\"a>x</div>\n b\n</div>", "sdt", "<div>\n word <div title=\"a>x</div>\n b\n</div>", "1:3"},
	{"<div>wo|rd</div> <div", "sdt", "word <div", "0:0"},
	{"<div>x <div>wo|rd</div> <div", "2sdt", "<div>x <div>word</div> <div", "0:14"},
	// 閉じていない引用符が、後ろの別の引用符と対になっても、離れた > までを開始タグと読まない。閉じの直後の文字で分かる。
	{"<div>0\n<div title=\"a>wo|rd</div>\n<p class=\"q\">b</p>\n</div>", "sdt", "<div>0\n<div title=\"a>word</div>\n<p class=\"q\">b</p>\n</div>", "1:16"},
	{"<div>0\n<div title=\"a>wo|rd</div>\n<p class=\"\">b</p>\n</div>", "sdt", "<div>0\n<div title=\"a>word</div>\n<p class=\"\">b</p>\n</div>", "1:16"},
	{"<div>0\n<div title='a>wo|rd</div>\n<p class='q'>b</p>\n</div>", "sdb", "<div>0\n<div title='a>word</div>\n<p class='q'>b</p>\n</div>", "1:16"},
	{"<div>0\n<div a={b>wo|rd</div>\n{x}y}z > c\n</div>", "sdt", "<div>0\n<div a={b>word</div>\n{x}y}z > c\n</div>", "1:12"},
	// 後ろの値が属性の区切りの文字で始まっても、値が > を含み、閉じの直前が = であることで分かる。
	{"<div>0\n<div title=\"a>wo|rd</div>\n<a href=\"/p\">b</a>\n</div>", "sdt", "<div>0\n<div title=\"a>word</div>\n<a href=\"/p\">b</a>\n</div>", "1:16"},
	{"<div>0\n<div title=\"a>wo|rd</div>\n<a href = \"/p\">b</a>\n</div>", "sdt", "<div>0\n<div title=\"a>word</div>\n<a href = \"/p\">b</a>\n</div>", "1:16"},
	{"<div>0\n<div title=\"a>wo|rd</div>\n<a href=\n\"/p\">b</a>\n</div>", "sdt", "<div>0\n<div title=\"a>word</div>\n<a href=\n\"/p\">b</a>\n</div>", "1:16"},
	{"<div>0\n<div title=\"a>wo|rd</div>\n<p class=\" q\">b</p>\n</div>", "sdt", "<div>0\n<div title=\"a>word</div>\n<p class=\" q\">b</p>\n</div>", "1:16"},
	{"<div>0\n<div title=\"a>wo|rd</div>\n<p class=\"{q}\">b</p>\n</div>", "sdt", "<div>0\n<div title=\"a>word</div>\n<p class=\"{q}\">b</p>\n</div>", "1:16"},
	{"<div>0\n<div title=\"a>wo|rd</div>\n<p class=\"<?= $c ?>\">b</p>\n</div>", "sdt", "<div>0\n<div title=\"a>word</div>\n<p class=\"<?= $c ?>\">b</p>\n</div>", "1:16"},
	{"<div>0\n<div title='a>wo|rd</div>\n<p class='<% c %>'>b</p>\n</div>", "sdb", "<div>0\n<div title='a>word</div>\n<p class='<% c %>'>b</p>\n</div>", "1:16"},
	{"<a href=\"?q=\">wo|rd</a>", "sdt", "word", "0:0"},
	{"<p title=\"a > b\">wo|rd</p>", "sdt", "word", "0:0"},
	{"<p title=\"<b>x</b>\">wo|rd</p>", "sdt", "word", "0:0"},
	{"<p title=\"<?= $a > 1 ?> b=\">wo|rd</p>", "sdt", "word", "0:0"},
	{"<p title=\"a > b <?= $a = ?>\">wo|rd</p>", "sdt", "word", "0:0"},
	{"<p title=\"a >= <\">wo|rd</p>", "sdt", "word", "0:0"},
	// 読み取れない開始タグの要素の中では、名前の違う外側のタグにも働かない。中の、読み取れる組には働く。
	{"<div>\n<p title=\"a>wo|rd</p>\n</div>", "sdt", "<div>\n<p title=\"a>word</p>\n</div>", "1:14"},
	{"<div>\n<p title=\"a>wo|rd</p>\n</div>", "srttb<CR>", "<div>\n<p title=\"a>word</p>\n</div>", "1:14"},
	{"<div>\n<p title=\"a>wo|rd</p>\n</div>", "dist", "<div>\n<p title=\"a>word</p>\n</div>", "1:14"},
	{"<div>\n<p title=\"a>wo|rd</p>\n</div>", "sdb", "<div>\n<p title=\"a>word</p>\n</div>", "1:14"},
	{"<div>\n<p title=\"a>(wo|rd)</p>\n</div>", "sdb", "<div>\n<p title=\"a>word</p>\n</div>", "1:12"},
	{"<p title=\"a><b>wo|rd</b></p>", "sdt", "<p title=\"a>word</p>", "0:12"},
	{"<div><p title=\"a><b>wo|rd</b></p></div>", "2sdt", "<div><p title=\"a><b>word</b></p></div>", "0:22"},
	{"<div><!-- <p title=\"a>wo|rd</p> --></div>", "sdt", "<div><!-- <p title=\"a>word</p> --></div>", "0:24"},
	{"<div><p a <b && c>wo|rd <p && x</p></div>", "sdt", "<div><p a <b && c>word <p && x</p></div>", "0:20"},
	{"<div>if a <b && c wo|rd</div>", "sdt", "if a <b && c word", "0:0"},
	{"<div>if a <b && c wo|rd <b>x</b></div>", "sdt", "if a <b && c word <b>x</b>", "0:0"},
	{"<div><p title=\"a>x</p>wo|rd</div>", "sdt", "<p title=\"a>x</p>word", "0:0"},
	{"<div><p title=\"a>x</p|></div>", "sdt", "<div><p title=\"a>x</p></div>", "0:21"},
	// 引用符の値の中の {%…%} と {{…}}。
	{"<ul>\n  <li><a href=\"{% url \"home\" %}\">wo|rd</a></li>\n</ul>", "sdt", "<ul>\n  <li>word</li>\n</ul>", "1:6"},
	{"<div><p class=\"{{ if eq .A \"b\" }}on{{ end }}\">wo|rd</p></div>", "sdt", "<div>word</div>", "0:5"},
	{"<div><p class=\"{% if a > \"b\" %}on{% endif %}\">wo|rd</p></div>", "sdt", "<div>word</div>", "0:5"},
	{"<div><p class=\"{{ a > b= }}\">wo|rd</p></div>", "sdt", "<div>word</div>", "0:5"},
	{"<div><p class=\"{{ a {% b {\">wo|rd</p></div>", "sdt", "<div>word</div>", "0:5"},
	// 文字として書いた {{ などは、後ろの別の閉じと対にしない。後ろの、閉じている {{…}} は読める。
	{"<div>\n<div title=\"{{\">wo|rd</div>\n<a href=\"{{ x }}\">y</a> end\n</div>", "sdt", "<div>\nword\n<a href=\"{{ x }}\">y</a> end\n</div>", "1:0"},
	{"<div>\n<div title=\"{%\">wo|rd</div>\n<a href=\"{% x %}\">y</a> end\n</div>", "sdt", "<div>\nword\n<a href=\"{% x %}\">y</a> end\n</div>", "1:0"},
	{"<div>\n<div title=\"<?\">wo|rd</div>\n<a href=\"<? x ?>\">y</a> end\n</div>", "sdt", "<div>\nword\n<a href=\"<? x ?>\">y</a> end\n</div>", "1:0"},
	{"<div>\n<div title=\"<%\">wo|rd</div>\n<a href=\"<% x %>\">y</a> end\n</div>", "sdt", "<div>\nword\n<a href=\"<% x %>\">y</a> end\n</div>", "1:0"},
	{"<div>\n<div title=\"{{\">word</div>\n<a href=\"{{ \"x\" }}\">y|</a> end\n</div>", "sdt", "<div>\n<div title=\"{{\">word</div>\ny end\n</div>", "2:0"},
	{"<div>\n<input placeholder=\"{{\">\n<p>wo|rd</p>\n<a href=\"{{ x }}\">z</a>\n</div>", "sdt", "<div>\n<input placeholder=\"{{\">\nword\n<a href=\"{{ x }}\">z</a>\n</div>", "2:0"},
	{"<div>\n<input placeholder=\"{{\">\n<a href=\"{{ x }}\">wo|rd</a>\n</div>", "sdt", "<div>\n<input placeholder=\"{{\">\nword\n</div>", "2:0"},
	{"<div alt=\"{{a}+b}\">wo|rd</div>\n<img alt=\"{\\sqrt {x}}\">", "sdt", "word\n<img alt=\"{\\sqrt {x}}\">", "0:0"},
	{"<div>\n<div <? a>wo|rd</div>\n<a href=\"<? x ?>\">y</a>\n</div>", "sdt", "<div>\n<div <? a>word</div>\n<a href=\"<? x ?>\">y</a>\n</div>", "1:12"},
	{"<div><p class=\"{{ \"a\" }}{{ \"b\" }}{{{ \"c\" }}}\">wo|rd</p></div>", "sdt", "<div>word</div>", "0:5"},
	{"<div><p <?php\nif (a) { ?>\nclass=\"{%\n\"b\" %}\"<?php } ?>>wo|rd</p></div>", "sdt", "<div>word</div>", "0:5"},
	// 属性の {…} の中の要素は、そのタグの組より先に選ぶ。
	{gateDoc, "sdt", "<Gate ok={a} fallback={word}>\n  <p>x</p>\n</Gate>", "0:23"},
	{gateDoc, "2sdt", "  <p>x</p>", "0:2"},
	{gateDoc, "dist", "<Gate ok={a} fallback={<b></b>}>\n  <p>x</p>\n</Gate>", "0:26"},
	{gateDoc, "sdb", "<Gate ok={a} fallback={word}>\n  <p>x</p>\n</Gate>", "0:23"},
	{"<Gate a={<b>x</b>|} c>word</Gate>", "sdt", "word", "0:0"},
	{"<Gate a={<b>x</b>} c>wo|rd</Gate>", "sdt", "word", "0:0"},
	{"<Gate a={<b>wo|rd</b>} c={d}>x</Gate>", "sdt", "<Gate a={word} c={d}>x</Gate>", "0:9"},
	{"<Gate a={|<b>x</b>} />", "sdt", "<Gate a={x} />", "0:9"},
	{"<Form><F render={({ field }) => (<I><span>wo|rd</span></I>)} /></Form>", "sdt", "<Form><F render={({ field }) => (<I>word</I>)} /></Form>", "0:36"},
	{"<Form><F render={({ field }) => (<I><span>wo|rd</span></I>)} /></Form>", "2sdt", "<Form><F render={({ field }) => (<span>word</span>)} /></Form>", "0:33"},
	{"<Form><F render={({ field }) => (<I><span>wo|rd</span></I>)} /></Form>", "3sdt", "<F render={({ field }) => (<I><span>word</span></I>)} />", "0:0"},
	{"<A a={<B b={<i>wo|rd</i>}>x</B>}>y</A>", "sdt", "<A a={<B b={word}>x</B>}>y</A>", "0:12"},
	{"<A a={<B b={<i>wo|rd</i>}>x</B>}>y</A>", "2sdt", "<A a={x}>y</A>", "0:6"},
	{"<A a={<p t=\"x>wo|rd</p>}>y</A>", "sdt", "<A a={<p t=\"x>word</p>}>y</A>", "0:16"},
	// 引用符の値と {…} の直後に続けられる文字。
	{"<p a=\"x\" b='y'>wo|rd</p>", "sdt", "word", "0:0"},
	{"<p a=\"x\"\nb='y'\n>wo|rd</p>", "sdt", "word", "0:0"},
	{"<p>a<p a=\"x\"/>wo|rd</p>", "sdt", "a<p a=\"x\"/>word", "0:0"},
	{"<p>a<p a={x}/>wo|rd</p>", "sdt", "a<p a={x}/>word", "0:0"},
	{"<A a=\"x\"{...p}>wo|rd</A>", "sdt", "word", "0:0"},
	{"<A a={x} {...p}>wo|rd</A>", "sdt", "word", "0:0"},
	{"<A a={x}{...p}>wo|rd</A>", "sdt", "word", "0:0"},
	{"<A a=\"x\"<?= $b ?>c={x}<% d %>>wo|rd</A>", "sdt", "word", "0:0"},
	// {…} の中の文字列の { と } は数えない。同じ行で閉じない引用符は、ただの文字である。
	{"<div>\n <div a={\"{\"}>wo|rd</div>\n b\n</div>", "sdt", "<div>\n word\n b\n</div>", "1:1"},
	{"<div>\n {c && <div a={\"{\"}>wo|rd</div>}\n a > b\n</div>", "sdt", "<div>\n {c && word}\n a > b\n</div>", "1:7"},
	{"<A a={'}' + `{` + \"}\\\"}\"}>wo|rd</A>", "sdt", "word", "0:0"},
	{"<A a={x /* don't */}>wo|rd</A>", "sdt", "word", "0:0"},
	{"<A a={x // don't\n}>wo|rd it's</A>", "sdt", "word it's", "0:0"},
	{"<A a={\\\"{\\\"\\\"}}>wo|rd</A>", "sdt", "word", "0:0"},
	// 引用符の値の中の <?…?> と <%…%> は、中に同じ引用符があっても読み飛ばす。閉じていなければ、ただの文字である。
	{"<div class=\"<?php echo \"a\"; ?>\">wo|rd</div>", "sdt", "word", "0:0"},
	{"<div class='a <%= b['c'] %> d'>wo|rd</div>", "sdt", "word", "0:0"},
	{"<div class=\"<?php\necho \"a\";\n?>\">wo|rd</div>", "sdt", "word", "0:0"},
	{"<div class=\"a <? b\" c=\"<% <?\">wo|rd</div>", "sdt", "word", "0:0"},
	// 名前のすぐ後の <?…?> と <%…%>。
	{"<div>\n wo|rd\n <div<?= $a ?>>x</div>\n b\n</div>", "sdt", " word\n <div<?= $a ?>>x</div>\n b", "0:1"},
	{"<div>\n <div<% a %> b=\"c\">wo|rd</div>\n b\n</div>", "sdt", "<div>\n word\n b\n</div>", "1:1"},
	{"<div>wo|rd <div<?= $a >x</div> y</div>", "sdt", "<div>word <div<?= $a >x</div> y</div>", "0:7"},
	{"<div<b>wo|rd</b></div>", "sdt", "<divword</div>", "0:4"},
	{"<div>wo|rd <div<b></div>", "sdt", "word <div<b>", "0:0"},
	// 閉じの無い <?、引用符があると分かった後に、手前の開始タグを読み直すとき。閉じの無い <? の後は、続きから読む。
	{"<b a=\"x<p <?= 1 ?>>wo|rd</p> <? y", "sdt", "<b a=\"xword <? y", "0:7"},
	{"<b {x<p a={'}'}>wo|rd</p> don't", "sdt", "<b {xword don't", "0:5"},
	{"<div class=\"a <? b\">wo|rd</div>\nx", "sdt", "word\nx", "0:0"},
	// どの操作も、その組には働かない。
	{"<div>wo|rd <div <b>x</div> y</div>", "srttp<CR>", "<div>word <div <b>x</div> y</div>", "0:7"},
	{"<div>wo|rd <div <b>x</div> y</div>", "srt(", "<div>word <div <b>x</div> y</div>", "0:7"},
	{"<div>wo|rd <div <b>x</div> y</div>", "dist", "<div>word <div <b>x</div> y</div>", "0:7"},
	{"<div>wo|rd <div <b>x</div> y</div>", "dast", "<div>word <div <b>x</div> y</div>", "0:7"},
	{"<div>wo|rd <div <b>x</div> y</div>", "sdb", "<div>word <div <b>x</div> y</div>", "0:7"},
	{"<div>wo|rd <div <b>x</div> y</div>", "dib", "<div>word <div <b>x</div> y</div>", "0:7"},
	{"|<div>word <div <b>x</div>", "Vsd", "<div>word <div <b>x</div>", "0:0"},
	{"<div>(wo|rd) <div <b>x</div> y</div>", "sdb", "<div>word <div <b>x</div> y</div>", "0:5"},
	{"<p><div>wo|rd <div <b>x</div> y</div></p>", "sdb", "<div>word <div <b>x</div> y</div>", "0:0"},
	// 読み取れない開始タグが、実はタグでないとき。内側の開始タグと外側の終了タグも組にしない。外側の組も選ばない。
	{"<div><div>wo|rd a <div && x</div> y</div>", "sdt", "<div><div>word a <div && x</div> y</div>", "0:12"},
	{"<div><div>wo|rd a <div && x</div> y</div>", "2sdt", "<div><div>word a <div && x</div> y</div>", "0:12"},
	{"<div>a <div && x <div>b</div> wo|rd</div>", "sdt", "<div>a <div && x <div>b</div> word</div>", "0:32"},
	// 当たらない場面。名前が違うとき、組の範囲の前と後ろにあるとき、名前がそこで終わっていないとき。
	{"if a <b && c\n<b>wo|rd</b>", "sdt", "if a <b && c\nword", "1:0"},
	{"<b>wo|rd</b>\nif a <b && c", "sdt", "word\nif a <b && c", "0:0"},
	{"<b>wo|rd a <i && c</b>", "sdt", "word a <i && c", "0:0"},
	{"<b>wo|rd (a<b) c</b>", "sdt", "word (a<b) c", "0:0"},
	{"<div>a <div && x <div>wo|rd</div></div>", "sdt", "<div>a <div && x word</div>", "0:17"},
	{"<div><div>wo|rd</div> a <div && x</div>", "sdt", "<div>word a <div && x</div>", "0:5"},
	{"<b>wo|rd <!-- <b x --> y</b>", "sdt", "word <!-- <b x --> y", "0:0"},
}

// phpDoc は、WordPress のテンプレートの形の、属性の並びの中に <?php … ?> がある本文である。
const phpDoc = "|<div class=\"wrap\">\n  <div <?php post_class(); ?>>\n    word\n  </div>\n  <p>x</p>\n</div>"

// gateDoc は、属性の {…} の中に要素を書いた JSX の本文である。
const gateDoc = "<Gate ok={a} fallback={<b>wo|rd</b>}>\n  <p>x</p>\n</Gate>"

// 読み取れない開始タグが間にある組と、読み取れない開始タグの要素の外側の組は選ばない。
//
// req: FR-491
func TestTagBroken(t *testing.T) { runSurroundCases(t, brokenTagCases) }

// 読み捨てた量が上限（maxTagWaste）を超えると、属性の値のある開始タグを読まなくなる。そのときも、組を取り違えずに、何も変えない。
// 上限までは、正しい組に働く。
//
// req: FR-491
func TestTagWasteLimit(t *testing.T) {
	for _, tt := range []struct {
		broken int // 100 KB の文章の終わりまで { の閉じを探す「<x {」の数
		found  bool
	}{{5, true}, {20, false}} {
		before := "<div>\nword\n" + strings.Repeat("<x {\n", tt.broken) + "<div class=\"a\">x</div>\n"
		after := strings.Repeat("0123456789 abcdefg\n", 5500)
		s := setup(t, before+"</div>\n"+after)
		s.SetCursor(pos(1, 2))
		feedKeys(s, "sdt")
		want := before + "</div>\n" + after
		if tt.found {
			want = strings.TrimPrefix(before, "<div>\n") + after
		}
		if got := s.buf.Text(); strings.TrimRight(got, "\n") != strings.TrimRight(want, "\n") {
			t.Errorf("<x { が %d 行のときの sdt: %q …", tt.broken, got[:min(len(got), 200)])
		}
	}
}

// 囲みの文字の t と T は、sa ではタグを聞いて、範囲を開始タグと終了タグで囲む。
//
// req: FR-490
func TestTagAdd(t *testing.T) { runSurroundCases(t, addTagCases) }

// sdt はカーソルを含む最も内側のタグを消し、srtt は属性を残して名前だけを、srTT は全体を替える。ib、ab、is、as、sdb、srb と、
// ビジュアルモードの sd、sr もタグを扱う。
//
// req: FR-491
func TestTagSurround(t *testing.T) {
	runSurroundCases(t, slices.Concat(deleteTagCases, replaceTagCases, tagRuleCases, visualTagCases, tagObjectCases, ownTagCases))
}

// Markdown の文書を、後からタグで囲み、消し、替える。コードの囲みの中と、文中のコードのタグも、ふつうのタグとして数える。
//
// req: FR-490, FR-491
func TestTagMarkdown(t *testing.T) {
	const doc = "# 見出し\n\n長い説明の 1 行目 a < b。\n2 行目の `<br>` と `<details>`。\n\n```html\n<p>例</p>\n```\n\n最後の段落。\n"
	s := setup(t, "|"+doc)
	feedKeys(s, "jjsaiptdetails<CR>")
	details := strings.Replace(strings.Replace(doc, "長い", "<details>\n長い", 1), "`。\n", "`。\n</details>\n", 1)
	if got := s.buf.Text(); got != details {
		t.Fatalf("saipt = %q, want %q", got, details)
	}
	// 終了タグは、文中の <details> の相手になるので、外側の <details> には相手が無い。別のものを消さずに、何もしない（Vim の it も同じ）。
	feedKeys(s, "sdt")
	if got := s.buf.Text(); got != details {
		t.Errorf("文中に同じ名前のタグがあるときの sdt = %q", got)
	}
	feedKeys(s, "jf<lt>;df>k0sdt")
	if got, want := s.buf.Text(), strings.Replace(doc, "<details>", "", 1); got != want {
		t.Errorf("文中のタグを消した後の sdt = %q, want %q", got, want)
	}
	s = setup(t, "|"+doc)
	feedKeys(s, "6jfpsdt")
	if got, want := s.buf.Text(), strings.Replace(doc, "<p>例</p>", "例", 1); got != want {
		t.Errorf("コードの囲みの中の sdt = %q, want %q", got, want)
	}
}

// 行をまたぐ開始タグを消すか替えるときは、開始タグの途中の行を隠している閉じた範囲も開く。
//
// req: FR-469, FR-491
func TestTagOpensFold(t *testing.T) {
	for _, keys := range []string{"sdt", "srTTb<CR>"} {
		// 変えた後のカーソルの行（2 行目まで）が範囲に入らない位置を閉じておく。範囲を編集に合わせてずらすのは internal/editor である。
		s := setup(t, "<p\n  a\n  b\n  c\n  d>\n|x\n</p>")
		tb := &fold.Table{}
		tb.Set("x", []fold.Span{{Start: 2, End: 4}}, 7)
		tb.CloseAll()
		if _, closed := tb.ClosedAt(2); !closed {
			t.Fatal("範囲が閉じていない")
		}
		s.Folds = func() *fold.Table { return tb }
		feedKeys(s, keys)
		if _, closed := tb.ClosedAt(2); closed {
			t.Errorf("%s の後も、開始タグの行が隠れている", keys)
		}
	}
}

// 省略の書き方の . は、JSX のファイルの種類では className になる。
//
// req: FR-490
func TestTagClassName(t *testing.T) {
	for _, tt := range []struct{ fileType, keys, want string }{
		{"typescriptreact", "saiwta.b.c<CR>", `<a className="b c">x</a>`},
		{"javascriptreact", "saiwta[class=c].b<CR>", `<a class="c" className="b">x</a>`},
		{"typescriptreact", "saiwta.b[className=c]<CR>", `<a className="c">x</a>`},
		{"html", "saiwta.b<CR>", `<a class="b">x</a>`},
		{"typescript", "saiwta.b<CR>", `<a class="b">x</a>`},
	} {
		s := setup(t, "|x")
		o := fakeOptions{vs: &option.Values{}}
		o.set(t, option.FileType, option.StringValue(tt.fileType))
		s.Ex.Options = o
		feedKeys(s, tt.keys)
		if got := s.buf.Text(); got != tt.want {
			t.Errorf("%s の %s = %q, want %q", tt.fileType, tt.keys, got, tt.want)
		}
	}
}

// タグの入力欄は、足すときはタグ、名前だけを替えると分かっているとき（srtt）はタグ名を聞く。探すだけの t では聞かない。貼り付けの改行は本文に入れない。
// 入力の間に本文が外から変わっても、ずらした後のカーソルから対象を求め直す。
//
// req: FR-490, FR-491
func TestTagInputField(t *testing.T) {
	for _, tt := range []struct{ text, keys, want string }{
		{"|foo", "saiwt", "タグ: "},
		{"|foo", "saiwT", "タグ: "},
		{"|foo", "vesat", "タグ: "},
		{"<p>|a</p>", "srtt", "タグ名: "},
		{"<p>|a</p>", "srTT", "タグ: "},
		{"<p>|a</p>", "srTt", "タグ名: "},
		{"<p>|a</p>", "srbt", "タグ: "}, // 見つける囲みがタグとは限らない
		{"<p>|a</p>", "srbT", "タグ: "},
		{"(|a)", "sr(t", "タグ: "},
		{"|<p>a</p>", "Vsrt", "タグ: "},
		{"<p>|a</p>", "srt", ""},
		{"<p>|a</p>", "sdt", ""},
		{"<p>|a</p>", "dist", ""},
	} {
		s := setup(t, tt.text)
		feedKeys(s, tt.keys)
		if got, _ := s.InputPrompt(); got != tt.want {
			t.Errorf("%s の問いの文 = %q, want %q", tt.keys, got, tt.want)
		}
	}

	s := setup(t, "|foo")
	feedKeys(s, "saiwt")
	s.Paste("details\nopen\n")
	feedKeys(s, "<CR>")
	if got := s.buf.Text(); got != "<details open>foo</details>" {
		t.Errorf("貼り付け = %q", got)
	}

	s = setup(t, "x <p>|a</p>")
	feedKeys(s, "srttd")
	externalEdit(t, s, buffer.Range{Start: pos(0, 0), End: pos(0, 1)}, "new\nline")
	feedKeys(s, "iv<CR>")
	if got := s.buf.Text(); got != "new\nline <div>a</div>" {
		t.Errorf("入力の途中の編集 = %q", got)
	}
}

// タグの操作は、1 回の u で戻り、無名のレジスターを変えない。色で示す囲みは、行をまたぐ開始タグでは改行を含み、行ごと消したものは入らない。
//
// req: FR-489, FR-491
func TestTagUndoAndHighlight(t *testing.T) {
	const text = "<div\n  id=\"a\">x</div>\n<p>\ny\n</p>\n<b>\nzz</b>"
	for _, tt := range []struct {
		at             buffer.Position
		keys           string
		added, deleted []string
	}{
		{pos(1, 9), "sdt", nil, []string{"0:0 <div\n  id=\"a\">", "0:1 </div>"}},
		{pos(1, 9), "srttb<CR>", []string{"b", "b"}, nil},
		{pos(1, 9), "srTTb<CR>", []string{"<b>", "</b>"}, nil},
		{pos(3, 0), "sdt", nil, nil},
		{pos(6, 0), "sdt", nil, []string{"5:2 </b>"}},
	} {
		s := setup(t, "|"+text)
		s.SetCursor(tt.at)
		s.registers.history = []Register{{Text: "U", filled: true}}
		var last *Surrounded
		for _, r := range feedKeys(s, tt.keys) {
			if r.Surrounded != nil {
				last = r.Surrounded
			}
		}
		if last == nil {
			t.Errorf("%s: 示す囲みが無い", tt.keys)
			continue
		}
		var added, deleted []string
		for _, r := range last.Added {
			str, err := s.buf.Slice(r)
			if err != nil {
				t.Fatal(err)
			}
			added = append(added, str)
		}
		for _, d := range last.Deleted {
			deleted = append(deleted, d.At.String()+" "+d.Text)
		}
		if !slices.Equal(added, tt.added) || !slices.Equal(deleted, tt.deleted) {
			t.Errorf("%s: 足した %q, 消した %q, want %q, %q", tt.keys, added, deleted, tt.added, tt.deleted)
		}
		if unnamed, _ := s.registers.Get(0); unnamed.Text != "U" {
			t.Errorf("%s: 無名のレジスターが %q に変わった", tt.keys, unnamed.Text)
		}
		feedKeys(s, "u")
		if got := s.buf.Text(); got != text {
			t.Errorf("%s の u の後 = %q", tt.keys, got)
		}
	}
}
