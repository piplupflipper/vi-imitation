package editor

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/internal/config"
	"github.com/piplupflipper/vi-imitation/internal/option"
	"github.com/piplupflipper/vi-imitation/internal/ui"
	"github.com/piplupflipper/vi-imitation/internal/version"
)

// 起動の案内（Vim と Neovim の :intro の画面。FR-205〜FR-207。ロゴは FR-535。基本設計 7.2 の「起動の案内」）。
//
// 起動の案内は、描くたびに（bufferFrame の uiIntro）次のすべてを満たすかを確かめ、満たす間だけ編集の client の画面に出す（FR-205）。
// 条件は、Neovim 0.12.5 の may_show_intro（src/nvim/version.c）を本体の言葉に写したものである。
//
//   - 設定 intro.show が真である（Neovim の 'shortmess' に I が無い。FR-206）
//   - 繋いでいる編集の client が 1 つである（Neovim の one_window。2 つ目の client のペインは、窓を分けたのに当たる）
//   - その client が、端末多重化ソフトのペインに部品を開いていない（pane/open。FR-115。Neovim では窓を分けることになる）
//   - カーソルのあるバッファ（フォーカスのあるポップアップを開いていれば、そのバッファ）が、エディタが最初に作ったバッファである
//     （Neovim の curbuf->handle == 1 と、curwin が最初の窓であること）
//   - そのバッファに名前が無く（Neovim の b_fname == NULL）、中身が空である（行が 1 つで、その行が空。Neovim の buf_is_empty）
//
// 一度でも満たさなかったら、その後は満たしても出さない（introState.off。Neovim の update_screen の still_may_intro）。
// このため、文字を打ってアンドゥで空に戻しても、窓を分けて閉じても、ファイルを開いてから最初のバッファへ戻っても、もう出ない。
// インサートモードに入る、Ex コマンドを打つ、メッセージを出す、端末の大きさを変える、フォーカスの無いポップアップ（ホバー）を出すのは、
// 上の条件を崩さないので消す契機にならない（Neovim 0.12.5 と同じ。Neovim の one_window は浮かべた窓を数えない）。
// 消える契機を Neovim 0.12.5 の nvim --clean で確かめた結果は、基本設計 7.2 の「起動の案内」にある。
//
// :intro（FR-207）は、上の条件によらず、打った client の画面に、表示領域を空白で塗ってから案内を出し、その client の次のキーを 1 つ待つ。
// そのキーは案内を消すだけで、コマンドとしては使わない（Neovim 0.12.5 の ex_intro が plain_vgetc で 1 文字を読んで捨てるのと同じ）。
// 次のキーは、利用者の端末のキー（handleKey）か、キーマップの展開の残りのキー（feedMapped）である。
// マクロとドットリピートの再生の中の :intro は、案内を出さず、キーも待たない。再生の残りのキーは command.State が自分で読み、
// 本体はその 1 つを捨てられないので、出すと再生の後に案内が残り、利用者が次に打ったキーを捨ててしまうためである（PR #358 のレビューの推奨 4）。
// Neovim は再生の次のキーを読んで捨てる。違いは docs/vim-differences.md にある。
// 案内を消したキーは、マクロに記録しない（記録は command.State がキーを受けたときに行う）。これも Neovim と違う。
//
// 設定ファイルがあるかは、案内の文面を作るときに 1 回だけ確かめて覚え、:intro のたびに確かめ直す（introState.lines。PR #358 のレビューの推奨 1）。
// 案内を見て設定ファイルを置き、:intro で確かめられるようにするためである。

// introExtension は、コマンドラインの表（exCommands）で :intro に入れる拡張機能の ID の代わりの値である（messagesExtension と同じ形）。
const introExtension = " intro"

// introCommandNames は、:intro として受けるコマンドの名前である（Vim と同じく :int まで縮められる）。
var introCommandNames = []string{"int", "intr", "intro"}

// firstBufferID は、エディタが最初に作るバッファの ID である（Editor.nextID の初めの値）。
// 起動の引数のファイルが無ければ、起動したときの名前の無い空のバッファがこの ID になる。
const firstBufferID ext.BufferID = 1

// introState は、起動の案内の状態である（このファイルの doc）。
type introState struct {
	// off は、起動の案内を出す条件が一度崩れたことを表す。立てたら下ろさない。
	off bool
	// forced は、:intro で案内を出している client である。その client の次のキーで nil に戻す（dismissIntro）。
	forced *clientView
	// lines は、案内の文面の覚えである。最初に出すときと :intro のたびに作り直す（描くたびに設定ファイルがあるかを確かめないため）。
	lines []ui.IntroLine
}

// addIntroCommand は、コマンドラインの表に :intro を足す。拡張機能が同じ ID のコマンドを宣言していれば、本体の :intro を優先し、誤りを返す。
func addIntroCommand(cmds map[string]string) []error {
	var errs []error
	for _, name := range introCommandNames {
		if prev, ok := cmds[name]; ok {
			errs = append(errs, fmt.Errorf("拡張機能 %s のコマンド %s は本体の :intro と重なるので、コマンドラインからは呼べない", prev, name))
		}
		cmds[name] = introExtension
	}
	return errs
}

// showIntro は、:intro で、操作中の client の画面に起動の案内を出す（FR-207。このファイルの doc）。
// 引数は取らず、付ければ E488 にする（Vim 9.1 と Neovim 0.12.5 の :intro x と同じ）。
// replaying（マクロとドットリピートの再生の中）なら、案内を出さず、キーも待たない（このファイルの doc）。
// 文面は作り直し、設定ファイルがあるかを確かめ直す。
//
// req: FR-207
func (e *Editor) showIntro(args string, replaying bool) error {
	if args = strings.TrimSpace(args); args != "" {
		return fmt.Errorf("E488: 余分な文字があります: %s", args)
	}
	if replaying {
		return nil
	}
	e.intro.lines = nil
	e.intro.forced = e.op
	return nil
}

// dismissIntro は、操作中の client に :intro の案内を出していれば消して true を返す（FR-207）。
// handleKey（利用者のキー）と feedMapped（キーマップの展開の残りのキー）は、true ならそのキーをコマンドとして使わない。
//
// req: FR-207
func (e *Editor) dismissIntro() bool {
	if e.intro.forced == nil || e.intro.forced != e.op {
		return false
	}
	e.intro.forced = nil
	return true
}

// uiIntro は、読み込んでいる client（e.view）の画面に出す起動の案内（ui.Frame.Intro）を返す。出さなければ nil を返す。
// 描くたびに、起動の案内を出す条件（mayShowIntro）を確かめ、崩れていたら、その後は出さない（このファイルの doc）。
// :intro の案内（FR-207）は、条件によらず、打った client の画面に出す。
// どちらにもロゴの候補を渡し、収まるものを選ぶのは ui の drawIntro が行う（FR-535）。
// 使うのは bufferFrame だけである（ポップアップの窓の中と部品の client の画面には出さない）。
//
// req: FR-205, FR-206, FR-535
func (e *Editor) uiIntro() *ui.Intro {
	if !e.intro.off && !e.mayShowIntro() {
		e.intro.off = true
	}
	switch {
	case e.intro.forced != nil && e.intro.forced == e.view:
		return &ui.Intro{Lines: e.introText(), Logos: ui.IntroLogos(), Clear: true}
	case !e.intro.off:
		return &ui.Intro{Lines: e.introText(), Logos: ui.IntroLogos()}
	}
	return nil
}

// mayShowIntro は、起動の案内を出す条件（このファイルの doc の箇条書き）を、読み込んでいる client について確かめる。
func (e *Editor) mayShowIntro() bool {
	bs := e.cur
	return e.options.Get(option.IntroShow).Bool() &&
		len(e.clients) == 1 && e.clients[0] == e.view && len(e.panes) == 0 &&
		bs != nil && bs.id == firstBufferID && bs.path == "" && !bs.popup &&
		bs.buf.LineCount() == 1 && bs.buf.Line(0) == ""
}

// introText は、起動の案内の文面を返す。覚えが無ければ作って覚える（introState.lines）。
func (e *Editor) introText() []ui.IntroLine {
	if e.intro.lines == nil {
		e.intro.lines = introLines(version.String(), e.introConfig())
	}
	return e.intro.lines
}

// introConfigFile は、起動の案内に出す設定ファイルの場所である（introLines の入力）。
type introConfigFile struct {
	// path は、設定ファイルのパスである。ホームディレクトリの下なら "~/" で始まる形にしてある（shortHome）。
	// 場所を決められなかったら空である。
	path string
	// exists は、path にファイルがあることを表す。
	exists bool
}

// introConfig は、起動のときに読む設定ファイルの場所（cmd/vi-imitation の loadConfig と同じく config.DefaultPath。
// :ext sync と同じく、Config.ExtManager.ConfigPath があればそれ）と、そこにファイルがあるかを返す。
func (e *Editor) introConfig() introConfigFile {
	path := e.cfg.ExtManager.ConfigPath
	if path == "" {
		p, err := config.DefaultPath()
		if err != nil {
			return introConfigFile{}
		}
		path = p
	}
	_, err := os.Stat(path)
	return introConfigFile{path: shortHome(path, os.Getenv("HOME")), exists: err == nil || !errors.Is(err, os.ErrNotExist)}
}

// shortHome は、path がホームディレクトリ home の下なら、home の部分を "~" にした形を返す（Neovim の fnamemodify の :~ と同じ）。
// home が空か、下でなければ path をそのまま返す。案内に、手元のユーザー名を含むパスをそのまま出さないためでもある。
func shortHome(path, home string) string {
	if home == "" {
		return path
	}
	home = filepath.Clean(home)
	if rel, err := filepath.Rel(home, path); err == nil && rel != ".." && !strings.HasPrefix(rel, "../") && !filepath.IsAbs(rel) {
		if rel == "." {
			return "~"
		}
		return "~/" + rel
	}
	return path
}

// introName は、案内の最初の行に出すエディタの名前である。
const introName = "vi-imitation"

// introNameStops は、introName の文字の色の補間の端の色である（introNameSpans）。ロゴの色と同じ系統の固定の色で、配色では変えない（#1300）。
var introNameStops = [][3]uint8{{0x25, 0xeb, 0xff}, {0x5f, 0x8c, 0xff}, {0xbe, 0x5a, 0xff}, {0xff, 0x3c, 0x8c}}

// introNameSpans は、introName の 1 文字ごとに、introNameStops の間を均等に補間した色を付ける範囲を返す。
// 最初の文字は最初の端の色、最後の文字は最後の端の色になる。
func introNameSpans() []ui.IntroSpan {
	n := len(introName) // ASCII だけなので、バイトの数と文字の数は同じ
	spans := make([]ui.IntroSpan, n)
	for i := range n {
		pos := i * (len(introNameStops) - 1) // 端から端までを n-1 等分した位置の、n-1 倍の値
		stop := min(pos/(n-1), len(introNameStops)-2)
		rest := pos - stop*(n-1)
		var c [3]uint8
		for k := range c {
			a, b := int(introNameStops[stop][k]), int(introNameStops[stop+1][k])
			c[k] = uint8((a*(n-1-rest) + b*rest + (n-1)/2) / (n - 1) & 0xff) // 2 つの端の値の間なので、0〜255 に収まる
		}
		spans[i] = ui.IntroSpan{Start: i, End: i + 1, Attr: ui.Attr{Fg: ui.RGB(c[0], c[1], c[2])}}
	}
	return spans
}

// introStyled は、全体に色の名前 style の色を付けた案内の行を返す。
func introStyled(text, style string) ui.IntroLine {
	return ui.IntroLine{Text: text, Spans: []ui.IntroSpan{{Start: 0, End: len(text), Style: style}}}
}

// introLines は、起動の案内の文面と色である（#355、#1300）。文面を変えるときは、この関数と、文面を照合する TestIntroLines を変える。
// 本体のほかのメッセージと違い、文面は英語にする（#1300）。説明の文（「to quit」など）には色を付けず、明るい背景の端末でも読めるようにする。
// ほかのテストは、この関数の返す行から期待値を作る。
// 中身は、名前と版、:q で終わる案内、:help の案内、設定ファイルの場所の 4 つである（#355 の本文）。
// ui の drawIntro が行ごとに表示領域の中央へ寄せて描くので、列をそろえたい行（コマンドの表）は introTable で表示幅をそろえる。
// 案内の全体が表示領域に余白付きで収まらなければ出さない（drawIntro）。ただし、設定ファイルのパスの行は省いてよい行（ui.IntroLine.Elide）にし、
// 幅に収まらなければ左を詰めて描く。パスは利用者の環境（XDG_CONFIG_HOME）で長くなるので、その行だけで案内の全体が出なくならないようにする
// （PR #358 のレビューの推奨 2）。パスを見出しと別の行にするのは、詰めても見出しを読めるようにするためである。
func introLines(ver string, cfg introConfigFile) []ui.IntroLine {
	conf := []ui.IntroLine{
		introStyled("Cannot locate the config file", ui.StyleIntroLabel),
		introStyled("(XDG_CONFIG_HOME and HOME are not set)", ui.StyleIntroLabel),
	}
	if cfg.path != "" {
		label := "Config file"
		if !cfg.exists {
			label = "Config file (not created yet)"
		}
		path := introStyled(cfg.path, ui.StyleIntroPath)
		path.Elide = true
		conf = []ui.IntroLine{introStyled(label, ui.StyleIntroLabel), path}
	}
	name := ui.IntroLine{Text: introName + " " + ver, Spans: introNameSpans()}
	name.Spans = append(name.Spans, ui.IntroSpan{Start: len(introName) + 1, End: len(name.Text), Style: ui.StyleIntroVersion})
	lines := []ui.IntroLine{name, {}}
	lines = append(lines, introTable([]introCommand{
		{":q", ui.StyleIntroQuit, "to quit"},
		{":help", ui.StyleIntroHelp, "to look up commands and keys"},
	})...)
	lines = append(lines, ui.IntroLine{})
	return append(lines, conf...)
}

// introCommand は、案内のコマンドの表の 1 行である（introTable）。
type introCommand struct {
	name  string // コマンド。後に introEnter を付けて出す
	style string // name に付ける色の名前
	desc  string // 説明。色を付けない
}

// introEnter は、案内のコマンドの後に付ける、Enter キーの表記である。
const introEnter = "<Enter>"

// introTable は、コマンドと説明の組を、コマンドの列の幅をそろえ（間は 2 列）、行の表示幅もそろえた行にする。
// drawIntro は行ごとに中央へ寄せるので、表示幅をそろえた行は同じ列から描かれ、列がそろう。
func introTable(rows []introCommand) []ui.IntroLine {
	width := func(s string) int { return ui.StringWidth(s, ui.DefaultTabStop) }
	left, right := 0, 0
	for _, r := range rows {
		left = max(left, width(r.name+introEnter))
		right = max(right, width(r.desc))
	}
	out := make([]ui.IntroLine, len(rows))
	for i, r := range rows {
		key := r.name + introEnter
		out[i] = ui.IntroLine{
			Text: key + strings.Repeat(" ", left-width(key)+2) + r.desc + strings.Repeat(" ", right-width(r.desc)),
			Spans: []ui.IntroSpan{
				{Start: 0, End: len(r.name), Style: r.style},
				{Start: len(r.name), End: len(key), Style: ui.StyleIntroEnter},
			},
		}
	}
	return out
}
