package command

import (
	"slices"
	"strings"
	"time"

	"github.com/piplupflipper/vi-imitation/internal/option"
)

// コマンドライン（:）と検索（/、?）の入力の履歴（FR-446〜FR-448）。
//
// 履歴は State に持たせ、レジスターと同じく TakeOverShared で、カーソルのあるバッファの State と、キーを打つ client の State へ
// 引き継ぐ（server 全体で 1 つ。FR-58 のレジスターと同じ）。internal/editor に持たせないのは、マクロに記録した :<Up><CR> を
// 再生するときに、再生が State の中だけで進む（playKeys）ためである。再生の <Up> は、再生の時点の履歴を引く。
//
// 積む規則とたどる規則は Vim 9.1 と Neovim 0.12.5 に合わせた（#733 の表と、2026-12-21 に手元の Vim 9.1 と Neovim 0.12.5 で確かめた境界）。
// FR-274 の部品の入力の行の履歴（internal/editor の console.go の consoleHistory。FR-471）も、同じ規則で積み、たどる。
// 履歴が部品ごとで State に無いので、処理は別に持つ。片方の規則を変えるときは、もう片方も見る。

// HistoryEntry は、入力の履歴の 1 件である。
type HistoryEntry struct {
	// Text は、入力した行の全体（先頭の :、/、? を除く）である。検索では、オフセット（/foo/e の e）を含めて打ったままの文字列である。
	Text string
	// Delim は、検索の履歴で、入力を始めたキー（'/' か '?'）である。コマンドラインの履歴では ':' である。
	// * と # が積んだパターンは 0 である（区切りの文字を持たない。pushSearchWord）。
	// 検索の履歴を別の向きの入力で呼び出すときに、区切りの文字を書き換えるのに使う（recallText）。
	Delim rune
	// Time は、その行を積んだ時刻である。エディタを終えた後も履歴を残すとき（FR-449）に、複数の server の履歴を時刻の順に
	// 合わせるのに使う（internal/persist の MergeHistory）。同じ中身かの判定（sameEntry）には使わない。
	Time time.Time
}

// sameEntry は、履歴の 2 件が同じ中身（Text と Delim）かを返す。積んだ時刻（Time）は比べない。
// 同じ中身の行を積み直すと、古いほうを消して新しい時刻で最も新しい位置へ移す（addHistory）。
func sameEntry(a, b HistoryEntry) bool { return a.Text == b.Text && a.Delim == b.Delim }

// historyNow は、履歴に積む行の時刻（HistoryEntry.Time）を返す。テストが替える。
var historyNow = time.Now

// histories は、コマンドラインと検索の入力の履歴である。
//
// 2 つの並びは、どちらも古い順に並べる（最後が最も新しい）。push と trim はその場で書き換えるので、State の間で共有しない
// （TakeOverShared は複製を渡す。レジスターの履歴と同じ）。
// エディタを終えた後も残すとき（FR-449）は、internal/editor が State.Histories と State.SetHistories で 2 つの並びを出し入れする。
type histories struct {
	cmd, search []HistoryEntry
}

// Histories は、コマンドライン（:）と検索（/、?）の入力の履歴の写しを、どちらも古い順で返す（FR-449）。
// internal/editor が、server を終えるときに状態のファイルへ残すのに使う。返す並びは State と共有しない。
// 上限（commandLine.historySize）を下げた後にまだ捨てていない分は、ここで捨てた並びを返す。
func (s *State) Histories() (cmd, search []HistoryEntry) {
	n := s.historySize()
	cmd, search = slices.Clone(s.hist.cmd), slices.Clone(s.hist.search)
	trimHistory(&cmd, n)
	trimHistory(&search, n)
	return cmd, search
}

// SetHistories は、コマンドラインと検索の入力の履歴を、cmd と search（どちらも古い順）にする（FR-449）。
// internal/editor が、server の起動のときに状態のファイルから読んだ履歴を入れるのに使う。並びは複製して持つ。
// コマンドラインの行の区切りの文字（Delim）は ':' にそろえ、上限（commandLine.historySize）を超えた分は古いほうから捨てる。
// 同じ中身の行が複数あれば、最も新しい 1 件だけを残す（addHistory が前提にする、並びの中で中身が 1 つずつであることを保つ）。
//
// req: FR-449
func (s *State) SetHistories(cmd, search []HistoryEntry) {
	cmd = slices.Clone(cmd)
	for i := range cmd {
		cmd[i].Delim = ':'
	}
	s.hist = histories{cmd: uniqueHistory(cmd), search: uniqueHistory(slices.Clone(search))}
	n := s.historySize()
	trimHistory(&s.hist.cmd, n)
	trimHistory(&s.hist.search, n)
}

// uniqueHistory は、古い順の並び l から、同じ中身（sameEntry）の行のうち最も新しいもの（後ろのもの）以外を除いた並びを返す。
// 空の行も除く。起動のときに上限（10000）までの件数にかけるので、各行の最後の位置を map で 1 回で求め、線形の時間で除く
// （PR #740 のレビューの必須 1。後ろの全部を探す形は件数の 2 乗の時間で、10000 件で起動が約 0.37 秒延びた）。
func uniqueHistory(l []HistoryEntry) []HistoryEntry {
	type key struct {
		text  string
		delim rune
	}
	last := make(map[key]int, len(l))
	for i, e := range l {
		last[key{e.Text, e.Delim}] = i
	}
	out := make([]HistoryEntry, 0, len(last))
	for i, e := range l {
		if e.Text == "" || last[key{e.Text, e.Delim}] != i {
			continue
		}
		out = append(out, e)
	}
	return out
}

// clone は、並びを複製した histories を返す。
func (h histories) clone() histories {
	return histories{cmd: slices.Clone(h.cmd), search: slices.Clone(h.search)}
}

// histWalk は、入力している 1 行の、<Up> と <Down> でたどっている状態である。入力を始めるたびに作り直す（beginHistory）。
//
// 並びは、入力している間にも、別の client が積んで替わりうる（キーを打つ client が替わるたびの TakeOverShared）。
// このため、打った行にいることを並びの長さで表さず（recalled が false）、呼び出した行にいるときは、位置と一緒にその行の中身を持ち、
// たどる前に今の並びの中で位置を引き直す（walkStart）。入力の途中に積まれた行も、最も新しい行としてたどれる。
type histWalk struct {
	// recalled は、履歴の行を呼び出しているかである。false なら、打った行（履歴のどれでもない、最も新しい行の次）にいる。
	recalled bool
	// idx と entry は、呼び出している履歴の位置と、その行である。recalled が false なら使わない。
	idx   int
	entry HistoryEntry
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

// KeyMapped は、処理しているキーが、利用者のキーマップの展開から入ったキーかを返す（SetKeyMapped）。マクロの再生の中のキーでは
// false である。KeyHook が、利用者が打ったキーだけを扱うのに使う（internal/editor のヘルプの中の移動。FR-460）。
func (s *State) KeyMapped() bool { return s.keyMapped && !s.Replaying() }

// keyTyped は、処理しているキーが、利用者が打ったキーかを返す。キーマップの展開から入ったキー（SetKeyMapped）と、マクロの再生と
// ドットリピートの中のキー（Replaying）は、打ったキーではない。
func (s *State) keyTyped() bool { return !s.keyMapped && !s.Replaying() }

// beginHistory は、コマンドラインか検索の入力を始めたときに、たどる状態を作り直す。
func (s *State) beginHistory() {
	s.walk = histWalk{}
}

// walkStart は、今の並び l の中で、たどり始める位置を返す。打った行にいれば len(l)（最も新しい行の次）である。
// 呼び出している行の位置が、別の client が積んで（重複を消して、上限で捨てて）ずれていれば、行の中身で引き直す
// （並びの中の行は、重複を消すので 1 つしか無い）。行が並びから捨てられていれば -1（最も古い行の前）を返す。
func (w *histWalk) walkStart(l []HistoryEntry) int {
	if !w.recalled {
		return len(l)
	}
	if w.idx < len(l) && sameEntry(l[w.idx], w.entry) {
		return w.idx
	}
	return slices.IndexFunc(l, func(e HistoryEntry) bool { return sameEntry(e, w.entry) })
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
	s.addHistory(typ, HistoryEntry{Text: line, Delim: typ})
}

// addHistory は、履歴の 1 件 e を、今の時刻を付けて、入力の種類 typ の履歴の最も新しい位置に積む。
// 同じ中身（Text と Delim。sameEntry）があれば古いほうを消し、上限（commandLine.historySize）を超えた分を古いほうから捨てる
// （pushHistory と pushSearchWord）。
func (s *State) addHistory(typ rune, e HistoryEntry) {
	l := s.hist.list(typ)
	if i := slices.IndexFunc(*l, func(x HistoryEntry) bool { return sameEntry(x, e) }); i >= 0 {
		*l = slices.Delete(*l, i, i+1)
	}
	e.Time = historyNow()
	*l = append(*l, e)
	trimHistory(l, s.historySize())
}

// pushSearchWord は、* と # が決めたパターン pat を、検索の履歴に積む（FR-139、FR-446）。
// Vim 9.1 と Neovim 0.12.5 の * は、パターン（\<foo\>）を検索の履歴に積む（2026-12-21 に確かめた）。Vim 9.1 では、* の後に
// /\<foo\><CR> か ?\<foo\><CR> を打つと 2 件になり、* の後の # は 1 件のままだった（/ とも ? とも違う区切りで積む）。
// 本体も、区切りを 0 にして積む。
// 本体のパターンは Go の regexp の文法（\bfoo\b）なので、/ か ? で呼び出すと、そのまま同じ単語を探す。
//
// req: FR-446
func (s *State) pushSearchWord(pat string) {
	s.addHistory('/', HistoryEntry{Text: pat})
}

// walkHistory は、<Up>（older が true）か <Down> で、入力の種類の履歴をたどる（FR-447）。
//
// 絞り込む文字列は、最初の <Up> か <Down> の時点の行の全体である（前方一致）。本体のコマンドラインはカーソルを動かせず、カーソルは
// 常に行末にあるので、Vim の「カーソルより前の文字列で絞り込む」と同じになる。呼び出した行を直した後は、直した後の行で絞り込み直し、
// 探す位置は今たどっている位置から続ける（noteHistoryKey）。入力の途中に別の client が積んだ行も、今の並びでたどる（walkStart）。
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
	if !w.looking {
		w.look, w.looking = string(s.cmdline), true
	}
	j := w.walkStart(*l)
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
			if !w.recalled {
				return
			}
			w.recalled = false
			s.cmdline = append(s.cmdline[:0], []rune(w.look)...)
			return
		}
		if strings.HasPrefix((*l)[j].Text, w.look) {
			break
		}
	}
	w.recalled, w.idx, w.entry = true, j, (*l)[j]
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
