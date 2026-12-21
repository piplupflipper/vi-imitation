package command

import (
	"slices"
	"strings"

	"github.com/piplupflipper/vi-imitation/internal/option"
)

// コマンドライン（:）と検索（/、?）の入力の履歴（FR-446〜FR-448）。
//
// 履歴は State に持たせ、レジスターと同じく TakeOverShared で、カーソルのあるバッファの State と、キーを打つ client の State へ
// 引き継ぐ（server 全体で 1 つ。FR-58 のレジスターと同じ）。internal/editor に持たせないのは、マクロに記録した :<Up><CR> を
// 再生するときに、再生が State の中だけで進む（playKeys）ためである。再生の <Up> は、再生の時点の履歴を引く。
//
// 積む規則とたどる規則は Vim 9.1 と Neovim 0.12.5 に合わせた（#733 の表と、2026-12-21 に手元の Vim 9.1 と Neovim 0.12.5 で確かめた境界）。
// FR-274 の部品の入力の行（internal/editor の console.go）のような、たどっている途中で直した中身を位置ごとに覚える動きは持たない。

// HistoryEntry は、入力の履歴の 1 件である。
type HistoryEntry struct {
	// Text は、入力した行の全体（先頭の :、/、? を除く）である。検索では、オフセット（/foo/e の e）を含めて打ったままの文字列である。
	Text string
	// Delim は、検索の履歴で、入力を始めたキー（'/' か '?'）である。コマンドラインの履歴では ':' である。
	// 検索の履歴を別の向きの入力で呼び出すときに、区切りの文字を書き換えるのに使う（recallText）。
	Delim rune
}

// histories は、コマンドラインと検索の入力の履歴である。
//
// 2 つの並びは、どちらも古い順に並べる（最後が最も新しい）。push と trim はその場で書き換えるので、State の間で共有しない
// （TakeOverShared は複製を渡す。レジスターの履歴と同じ）。
// 永続化（#734）は、この 2 つの並びを読み書きする。
type histories struct {
	cmd, search []HistoryEntry
}

// clone は、並びを複製した histories を返す。
func (h histories) clone() histories {
	return histories{cmd: slices.Clone(h.cmd), search: slices.Clone(h.search)}
}

// histWalk は、入力している 1 行の、<Up> と <Down> でたどっている状態である。入力を始めるたびに作り直す（beginHistory）。
type histWalk struct {
	// idx は、今たどっている履歴の位置である。履歴の長さと同じなら、打った行（履歴のどれでもない）にいる。
	idx int
	// look は、前方一致で絞り込む文字列である。looking が false なら決めておらず、次の <Up> か <Down> で今の行にする。
	look    string
	looking bool
	// typed は、この行に、利用者が打ったキー（キーマップの展開でもマクロの再生でもないキー）が 1 つでも入ったかである。
	typed bool
}

// DefaultCommandLineHistorySize は、入力の履歴の件数の上限の既定値である（FR-448。option の commandLine.historySize の既定と同じ）。
const DefaultCommandLineHistorySize = 200

// historySize は、設定の commandLine.historySize の今の値を返す（FR-448）。設定の口が無ければ既定値を返す。
//
// req: FR-448
func (s *State) historySize() int {
	d, ok := option.Lookup(option.CommandLineHistorySize)
	if !ok {
		return DefaultCommandLineHistorySize
	}
	if s.Ex.Options == nil {
		return d.Default.Int()
	}
	return max(s.Ex.Options.Get(d).Int(), 0)
}

// list は、入力の種類 typ（':'、'/'、'?'）の履歴の並びを指す。
func (h *histories) list(typ rune) *[]HistoryEntry {
	if typ == ':' {
		return &h.cmd
	}
	return &h.search
}

// trimHistory は、履歴の並び l を、新しいほうから n 件に切り詰める。n が 0 なら空にする（Vim の 'history' が 0 のときと同じ）。
// 上限を下げたときに溢れた分は、古いほうから捨てる。
func trimHistory(l *[]HistoryEntry, n int) {
	if over := len(*l) - n; over > 0 {
		*l = slices.Delete(*l, 0, over)
	}
}

// SetKeyMapped は、次に Feed か FeedUnrecorded へ渡すキーが、利用者のキーマップの展開から入ったキーかを知らせる（internal/editor）。
// 展開から入ったキーだけで作ったコマンドラインの行は、コマンドラインの履歴に積まない（FR-446。Vim の、マッピングから入った :
// の行と同じ）。呼び出し側は、キーを渡すたびに呼ぶ。呼ばなければ、利用者が打ったキーとして扱う。
func (s *State) SetKeyMapped(mapped bool) { s.keyMapped = mapped }

// keyTyped は、処理しているキーが、利用者が打ったキーかを返す。キーマップの展開から入ったキー（SetKeyMapped）と、マクロの再生と
// ドットリピートの中のキー（Replaying）は、打ったキーではない。
func (s *State) keyTyped() bool { return !s.keyMapped && !s.Replaying() }

// beginHistory は、コマンドラインか検索の入力を始めたときに、たどる状態を作り直す。
func (s *State) beginHistory() {
	s.walk = histWalk{idx: len(*s.hist.list(s.CommandLineType()))}
}

// noteHistoryKey は、入力している行で処理するキーを記録する。利用者が打ったキーなら、行を積んでよい印（histWalk.typed）を立てる。
// <Up> と <Down> でないキー（edit が true）なら、行を直したとして、次の <Up> か <Down> は直した後の行で絞り込む（Vim と同じ）。
// 今たどっている位置は変えないので、続く <Up> は、その位置から古いほうを探す。
func (s *State) noteHistoryKey(edit bool) {
	if s.keyTyped() {
		s.walk.typed = true
	}
	if edit {
		s.walk.looking = false
	}
}

// pushHistory は、入力を終えた行 line を、入力の種類 typ（':'、'/'、'?'）の履歴に積む（FR-446）。
//
//   - 空の行は積まない。空白だけの行は積む（Vim と同じ）
//   - コマンドラインの行は、利用者が打ったキーが 1 つでも入ったときだけ積む。キーマップの展開から入ったキーとマクロの再生のキー
//     だけの行は積まない（Vim の some_key_typed）。検索の行は、打ったキーが無くても積む（Vim 9.1 と Neovim 0.12.5 は、
//     マクロの再生とマッピングから入った検索の行も積む。2026-12-21 に確かめた）
//   - 同じ中身が履歴にあれば、古いほうを消して最も新しい位置へ移す。検索の履歴は、入力を始めたキー（/ か ?）も同じときだけ同じとする
//     （Vim と同じ。/abc と ?abc は別の 2 件になる）
//   - 件数が上限（commandLine.historySize。FR-448）を超えたら、古いほうから捨てる
//
// req: FR-446, FR-448
func (s *State) pushHistory(typ rune, line string) {
	if line == "" || (typ == ':' && !s.walk.typed) {
		return
	}
	l := s.hist.list(typ)
	e := HistoryEntry{Text: line, Delim: typ}
	if i := slices.Index(*l, e); i >= 0 {
		*l = slices.Delete(*l, i, i+1)
	}
	*l = append(*l, e)
	trimHistory(l, s.historySize())
}

// walkHistory は、<Up>（older が true）か <Down> で、入力の種類の履歴をたどる（FR-447）。
//
// 絞り込む文字列は、最初の <Up> か <Down> の時点の行の全体である（前方一致）。本体のコマンドラインはカーソルを動かせず、カーソルは
// 常に行末にあるので、Vim の「カーソルより前の文字列で絞り込む」と同じになる。呼び出した行を直した後は、直した後の行で絞り込み直し、
// 探す位置は今たどっている位置から続ける（noteHistoryEdit）。
//
//   - <Up>: 今の位置より古い、絞り込む文字列で始まる最も新しい履歴を入れる。無ければ何もしない（最古の履歴に留まる）
//   - <Down>: 今の位置より新しい、絞り込む文字列で始まる最も古い履歴を入れる。無ければ、絞り込む文字列（打った行）に戻る。
//     打った行にいるときは何もしない
//
// 検索の履歴を、積んだときと違う向き（/ で積んだ履歴を ? で）で呼び出すときは、区切りの文字を書き換える（recallText）。
//
// req: FR-447
func (s *State) walkHistory(older bool) {
	typ := s.CommandLineType()
	l := s.hist.list(typ)
	trimHistory(l, s.historySize())
	w := &s.walk
	w.idx = min(w.idx, len(*l))
	if !w.looking {
		w.look, w.looking = string(s.cmdline), true
	}
	j := w.idx
	for {
		if older {
			j--
		} else {
			j++
		}
		if j < 0 {
			return
		}
		if j >= len(*l) {
			if older || w.idx == len(*l) {
				return
			}
			w.idx = len(*l)
			s.cmdline = append(s.cmdline[:0], []rune(w.look)...)
			return
		}
		if strings.HasPrefix((*l)[j].Text, w.look) {
			break
		}
	}
	w.idx = j
	s.cmdline = append(s.cmdline[:0], []rune(recallText((*l)[j], typ))...)
}

// recallText は、履歴の 1 件 e を、入力の種類 typ の行へ入れるときの文字列を返す。
// 検索の履歴を、積んだときと違う向きで呼び出すときは、"\" の付かない元の区切りの文字を今の区切りの文字に替え、"\" の付かない今の
// 区切りの文字の前に "\" を足す（Vim と同じ。/ で積んだ a?b/c を ? で呼び出すと a\?b?c になる）。
// "\" の後の 1 文字は、"\" と組のまま書き換えない（パターンとオフセットを分ける target.SplitSearch と同じ読み方）。
func recallText(e HistoryEntry, typ rune) string {
	if typ == ':' || e.Delim == typ {
		return e.Text
	}
	var b strings.Builder
	esc := false
	for _, r := range e.Text {
		switch {
		case esc:
			esc = false
		case r == '\\':
			esc = true
		case r == e.Delim:
			r = typ
		case r == typ:
			b.WriteRune('\\')
		}
		b.WriteRune(r)
	}
	return b.String()
}
