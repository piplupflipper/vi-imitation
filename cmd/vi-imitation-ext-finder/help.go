package main

import (
	"slices"
	"strings"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/ext/listtext"
	"github.com/piplupflipper/vi-imitation/ext/server"
	"github.com/piplupflipper/vi-imitation/internal/ui"
)

// ヘルプの語のファインダー（finder.help。FR-148、FR-461、FR-462）。
//
// 本体の :help は、語を付けないときと、説明が見つからない語のときに、このコマンドを呼ぶ。語は引数で受け、入力に入れて開く。
// 絞り込みは、ほかの種類のあいまい一致でなく ext.MatchHelpWords で行う。本体が、一覧を開くかを同じ規則で決めるためである。

// helpPreviewAPIVersion は、ヘルプの語のプレビュー（ext.ViewPreview.Help）を出せる本体の、拡張機能 API の版である。
const helpPreviewAPIVersion = "0.48.0"

// helpWordWidth は、語の列の表示幅である。よく使うキーとコマンドが収まる幅にし、説明を左に寄せる。長い語では、説明が右へずれる。
const helpWordWidth = 12

// help は、ヘルプの語のファインダーを開く（finder.help）。引数があれば、入力に入れて開く。
//
// req: FR-461
func (f *finder) help(_ *server.Buffer, p *ext.CommandExecuteParams, done func()) error {
	go f.openEditorListAsync(ext.ListHelp, argText(p), done)
	return nil
}

// filterHelp は、ヘルプの語の候補 items を入力 q で絞り、上位 limit 件を、一致した文字に色を付けて返す。
// 2 つ目の戻り値は、一致した候補の数、3 つ目は、入力の一部だけで探したときに見出しに足す知らせである。
func filterHelp(items []item, q string, limit int) ([]item, int, string) {
	words := make([]ext.ListHelpWord, len(items))
	for i, it := range items {
		words[i] = *it.help
	}
	ms := ext.MatchHelpWords(words, q)
	n, note := len(ms), helpPartNote(ms)
	if limit > 0 && n > limit {
		ms = ms[:limit]
	}
	out := make([]item, len(ms))
	for i, m := range ms {
		out[i] = items[m.Index]
		out[i].label, out[i].spans = helpLabel(words[m.Index], m.Spans)
	}
	return out, n, note
}

// helpPartNote は、一致した語 ms が、入力の全体でなく一部だけに一致したもの（ext.HelpWordMatch.Part）で始まるなら、どの部分で探したかの
// 知らせを返す。「ファイル名を変更」のように対応する操作の無い文で、「変更」だけに一致した語を、目当てと取り違えないようにするためである。
//
// req: FR-461
func helpPartNote(ms []ext.HelpWordMatch) string {
	if len(ms) == 0 || ms[0].Part == "" {
		return ""
	}
	var parts []string
	for _, m := range ms {
		if p := "「" + listtext.CleanLabel(m.Part) + "」"; !slices.Contains(parts, p) {
			parts = append(parts, p)
		}
	}
	return strings.Join(parts, "か") + "だけで探した"
}

// helpLabel は、ヘルプの語 w の行の表示と、色の範囲を返す。語、一致した別の言い方、説明、種類の順に並べる。
// matched は、一致した文字の範囲である。
//
// 説明を種類より先に置くのは、狭い窓で行の右が切れても、説明が読めるようにするためである。一致した別の言い方を説明より先に置くのも、
// 説明に入力の語が無いのに行が残った理由が、切れずに見えるようにするためである。一致したものが無ければ、「ヤンク」や「アンドゥ」を
// 知らなくても分かるように、最初の 1 つを説明の後に出す（説明と重なるものは出さない）。
func helpLabel(w ext.ListHelpWord, matched []ext.HelpWordSpan) (string, []ext.ViewSpan) {
	fields := w.SearchFields()
	// order は、行に並べる順の、SearchFields の添字である。
	order := []int{0}
	for f := 3; f < len(fields); f++ {
		if slices.ContainsFunc(matched, func(s ext.HelpWordSpan) bool { return s.Field == f }) {
			order = append(order, f)
		}
	}
	first := len(order) == 1 && len(w.Keywords) > 0 && !strings.Contains(w.Description, w.Keywords[0])
	order = append(order, 2)
	if first {
		order = append(order, 3)
	}
	order = append(order, 1)
	var sb strings.Builder
	var spans []ext.ViewSpan
	at := map[int]int{}
	for _, f := range order {
		text := listtext.CleanLabel(fields[f])
		if text == "" {
			continue
		}
		if f > 0 {
			sb.WriteString("  ")
		}
		start := sb.Len()
		at[f] = start
		sb.WriteString(text)
		switch f {
		case 0:
			// 文字の色を変えると、選んだ行の背景（popup.selected）と同じ色になって消える配色があるので、太字だけにする。
			spans = append(spans, ext.ViewSpan{Start: start, End: sb.Len(), Style: ui.StyleHelpStrong})
			sb.WriteString(strings.Repeat(" ", max(helpWordWidth-ui.StringWidth(text, 1), 0)))
		case 1:
			spans = append(spans, ext.ViewSpan{Start: start, End: sb.Len(), Style: ui.StyleHelpEmphasis})
		}
	}
	for _, s := range matched {
		start, ok := at[s.Field]
		if ok && start+s.End <= sb.Len() {
			spans = append(spans, ext.ViewSpan{Start: start + s.Start, End: start + s.End, Style: matchStyle})
		}
	}
	return sb.String(), spans
}
