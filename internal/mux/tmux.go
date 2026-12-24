package mux

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Tmux は、tmux 用の実装である（基本設計 1.3）。
//
// server は tmux のペインの中のプロセスではないので、どのコマンドにも対象のペインを -t で渡す。
// -t を省くと、対象はアクティブな window になり、起動したペインの window とは限らない（基本設計 1.2）。
type Tmux struct {
	// Bin は、tmux の実行ファイルである。
	Bin string
	// Socket は、tmux のサーバーのソケットのパスである（環境変数 TMUX の最初のカンマの前）。-S に渡す。
	// 空なら -S を付けず、tmux の既定のサーバーを使う。
	Socket string
	// Pane は、Detect に渡した環境変数のペインの ID（TMUX_PANE）である。
	Pane string

	// onPanic は、この層が起こす goroutine の panic で呼ぶ関数である（WithPanicHook）。
	onPanic func()

	mu sync.Mutex
	// popups は、OpenPopup で開いたポップアップを、PopupOptions.Target ごとに持つ。
	popups map[string]*tmuxPopup
}

// tmuxPopup は、OpenPopup で開いたポップアップである。
type tmuxPopup struct {
	// client は、ポップアップを開いた tmux の client の名前である。
	client string
	// exited は、display-popup のプロセスが終わった（ポップアップが閉じた）ときに閉じる。
	exited chan struct{}
}

var _ Mux = (*Tmux)(nil)

// Kind は KindTmux を返す。
func (*Tmux) Kind() Kind { return KindTmux }

// CurrentPane は、TMUX_PANE のペインの ID を返す。tmux のペインの ID は、ペインを別の window へ動かしても変わらない。
func (t *Tmux) CurrentPane(context.Context) (string, error) {
	return t.Pane, nil
}

// Unit は、TMUX_PANE のペインのある window を、tmux のサーバーのソケットのパスと window の ID を
// コロンでつないだ文字列で返す（基本設計 1.2 の規則 2）。
//
// セッションの ID は含めない。グループにしたセッション（new-session -t）では、同じペインの session_id が、
// セッションを足したり消したりするたびに変わる（PR #188 のレビューで、2026-11-18 に tmux 3.4 で確かめた）。
// window の ID は 1 つの tmux のサーバーの中で一意なので、セッションに依らずに window を指せる。
func (t *Tmux) Unit(ctx context.Context) (string, error) {
	out, err := t.run(ctx, "display-message", "-p", "-t", t.Pane, "#{socket_path}:#{window_id}")
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(out), nil
}

// SplitPane は、split-window でペインを分割して開く。
// Focus が false なら -d を付け、フォーカスを元のペインに残す。-d はアクティブなペインを変えないので、
// Target と別のペイン（opts.Keep。#584）がアクティブなら、そのペインに残る。このため Keep は読まない。
// Left なら、分割の前に元のペインの左隣のペインの幅を戻す（restoreLeftNeighbor。#439）。
// 分割の後に、元のペインと新しいペインに左の並びと幅を覚えさせ、元のペインより右のペインに覚えた値を覚え直す（refreshRightMemos。#584）。
// opts.Cells があれば、splitCells で上限に収めた桁数（行数）を -l にそのまま渡す（#642）。tmux 3.4 の -l の数は新しいペインの大きさで、
// 境目の線は元のペインの側から引かれる。上限の元にする元のペインの大きさ（opts.Whole）は、分割の直前に tmux から読み直す（paneExtent）。
//
// req: FR-411
func (t *Tmux) SplitPane(ctx context.Context, opts SplitOptions) (string, error) {
	if err := checkCommand(opts.Target, opts.Command); err != nil {
		return "", err
	}
	if err := checkPercent("size", opts.Size); err != nil {
		return "", err
	}
	var (
		memo   leftMemo
		memoOK bool
	)
	if opts.Direction == Left {
		memo, memoOK = t.restoreLeftNeighbor(ctx, opts.Target)
	}
	if opts.Cells > 0 {
		// 上限は、client の端末の大きさ（opts.Whole）でなく、分割の直前の実際のペインの大きさから決める（PR #646 のレビューの必須 1）。
		// 左隣の幅を戻した後（restoreLeftNeighbor が元のペインを広げる）と、前の分割の大きさがまだ client に届いていないときに、
		// client の端末の大きさが実際と食い違い、Size の上限が狂った（左に開き直すと 41 桁のはずが 29 桁、続けて開くと元のペインが 18 桁）。
		// 読めなければ opts.Whole のまま使う。
		if w, err := t.paneExtent(ctx, opts.Target, opts.Direction); err == nil {
			opts.Whole = w
		}
	}
	args := []string{"split-window", "-P", "-F", "#{pane_id}", "-t", opts.Target}
	switch opts.Direction {
	case Right:
		args = append(args, "-h")
	case Down:
		args = append(args, "-v")
	case Left:
		args = append(args, "-h", "-b")
	}
	if !opts.Focus {
		args = append(args, "-d")
	}
	if n := splitCells(opts); n > 0 {
		// 桁数（行数）で頼む（#642。FR-411）。-l の数は新しいペインの pane_width（pane_height）で、境目の線を含まない。
		args = append(args, "-l", strconv.Itoa(n))
	} else if opts.Size > 0 {
		args = append(args, "-l", strconv.Itoa(opts.Size)+"%")
	}
	args = append(args, t.commandArgs("-c", opts.Command)...)
	out, err := t.run(ctx, args...)
	if err != nil {
		return "", err
	}
	pane := strings.TrimSpace(out)
	switch {
	case opts.Direction != Left:
	case !memoOK && opts.Transient && memo.window > 0:
		// 左隣が無い元のペインの左に、閉じては開き直すペイン（diff/start の版）を開いた。並びの無い値（window の幅と開いたペイン）を覚える。
		// 後で版のペインの左に木を開く（pane/open の Anchor。#584）と、refreshRightMemos が、覚えた値のあるこのペインの並びに木を入れて覚え直す。
		// 覚えた値を消すと覚え直す相手から漏れ、木を開いたままファイルを移るたびに、版の幅を受け取った木を戻せず、
		// 元のペインが半分に割られた（200 列で 99 → 49 列。PR #586 のレビューの必須 1）。
		_, _ = t.run(ctx, "set-option", "-p", "-t", opts.Target, leftMemoOption, leftMemo{window: memo.window, opened: pane}.String())
	case !memoOK:
		// 左隣が無い（か、ペインの並びを読めなかった）。覚えた値を消し、次に左隣ができても、その幅を前の値で変えない。
		_, _ = t.run(ctx, "set-option", "-p", "-u", "-t", opts.Target, leftMemoOption)
	default:
		// 閉じては開き直すペインだけ、閉じかけを待つ相手として ID を覚える。それ以外は ID の代わりに leftNotTransient を置く。
		memo.opened = leftNotTransient
		if opts.Transient {
			memo.opened = pane
		}
		_, _ = t.run(ctx, "set-option", "-p", "-t", opts.Target, leftMemoOption, memo.String())
		// 新しいペインの左の並びは、分割の前の元のペインの左の並びと同じで、幅も変わらない。新しいペインにも同じ並びと幅を覚えさせ、
		// 後で新しいペインを指して左に開く（pane/open の Anchor で版のペインの左に木を開く。#584）ときに戻せるようにする。
		_, _ = t.run(ctx, "set-option", "-p", "-t", pane, leftMemoOption, leftMemo{window: memo.window, opened: leftNotTransient, widths: memo.widths}.String())
	}
	if opts.Direction == Left {
		t.refreshRightMemos(ctx, opts.Target, pane)
	}
	return pane, nil
}

// paneExtent は、ペイン target の、分割の向き d の大きさ（Right と Left なら pane_width、Down なら pane_height）を返す（#642）。
func (t *Tmux) paneExtent(ctx context.Context, target string, d Direction) (int, error) {
	format := "#{pane_width}"
	if d == Down {
		format = "#{pane_height}"
	}
	out, err := t.run(ctx, "display-message", "-p", "-t", target, format)
	if err != nil {
		return 0, err
	}
	n, err := strconv.Atoi(strings.TrimSpace(out))
	if err != nil || n <= 0 {
		return 0, fmt.Errorf("mux: unexpected pane size %q", strings.TrimSpace(out))
	}
	return n, nil
}

// refreshRightMemos は、target の左に pane を開いた後に、target より右にあって左の並びに pane が入ったペインのうち、
// 覚えた値（leftMemoOption）のあるものの並びと幅を、今の並びと幅で覚え直す（#584）。覚えた値の opened はそのまま残す。
//
// pane/open の Anchor で版のペインの左に木を開くと、木は、ファイルのペイン（版を開いた元のペイン）の左の並びにも入る。
// ファイルのペインに覚えた値は木を知らないので、そのままだと、ファイルを移る（版を閉じてファイルのペインの左に開き直す）ときに、
// 閉じた版の幅を受け取った木を戻せず、ファイルのペインが狭まり続けた（200 列で 69、34、16、7 列。TestTmuxSplitPaneLeftOfAnchor）。
// 元のペインそのものの左に開くとき（今までの pane/open と diff/start）は、元のペインより右に覚えた値のあるペインがふつう無いので、何も変えない。
// 分割の後の手当てなので、tmux の誤りは無視する。
//
// req: FR-393
func (t *Tmux) refreshRightMemos(ctx context.Context, target, pane string) {
	l, ok := t.leftLayout(ctx, target)
	if !ok {
		return
	}
	for _, p := range l.panes {
		m, found := l.memos[p.id]
		if !found || p.id == target || p.id == pane {
			continue
		}
		chain := leftChain(l.panes, p)
		if !slices.ContainsFunc(chain, func(c tmuxPaneBox) bool { return c.id == pane }) {
			continue
		}
		next := leftMemo{window: l.window, opened: m.opened}
		for _, c := range chain {
			next.widths = append(next.widths, leftWidth{id: c.id, width: c.width})
		}
		_, _ = t.run(ctx, "set-option", "-p", "-t", p.id, leftMemoOption, next.String())
	}
}

var _ Resizer = (*Tmux)(nil)

// ResizePanes は、panes のペイン（左から右へ隣り合う並び）の幅を、resizeTargets の狙いにし、動かした後の各ペインの桁数を返す
// （拡張機能の pane/resize。#736。FR-451）。
//
// 最初のペインの window のペインの並び（list-panes）を読み、各ペインが window にあり、隣のペインの左端が前のペインの右端から境目の 1 列を
// 挟んだ位置で、縦の範囲が重なることを確かめる（違えば ErrResizeLayout）。並びの中の境目ごとに、狙いの右端の位置（最も左のペインの
// 左端から狙いの桁と境目の 1 列を足したもの）を決め、restoreLeftBorders と同じく、その境目を動かせるペイン（tmuxCell.rightBorderPane）を
// resize-pane -L（-R）で動かす。動かす順は、境目の深さの浅いものから、同じ深さでは左へ動かす境目を左から、右へ動かす境目を右から
// にする。こうすると、どのペインも途中で狙いと今の幅の小さい方より狭くならず、tmux が最小の幅で止めて並びの外のペインを動かさない。
// 1 つ動かすたびに並びを読み直し、残りの差だけを動かす。並びの外側の境目は動かさないので、並びの外のペイン（左のシェルなど）の幅は変わらない。
//
// 動かした後、window のペインのうち左隣の幅を覚えた値（leftMemoOption）を持ち、その左の並び（leftChain）に幅が変わったペインを含むものの
// 並びと幅を、今の並びと幅で覚え直す（覚えた値の opened はそのまま残す。refreshRightMemos と同じ）。覚え直さないと、次に見比べの版を
// 左に開き直すとき（restoreLeftNeighbor）に、木などの幅が動かす前の幅へ戻った（#736 の issue の最後の「やること」）。
//
// req: FR-451
func (t *Tmux) ResizePanes(ctx context.Context, panes []ResizePane) ([]int, error) {
	if len(panes) < 2 {
		return nil, fmt.Errorf("%w: %d panes", ErrResizeLayout, len(panes))
	}
	l, ok := t.leftLayout(ctx, panes[0].Pane)
	if !ok {
		return nil, fmt.Errorf("mux: cannot read the panes of the window of %s", panes[0].Pane)
	}
	boxes, err := resizeBoxes(l.panes, panes)
	if err != nil {
		// ズーム中の window は、ズームしたペインだけが window の全体に見え、ほかのペインの並びを読めない（PR #743 のレビューの推奨 3）。
		// 並んでいないと答えると、拡張機能と利用者には並びが違うように見えるので、ズーム中であることを誤りの文に書く。ズームは解かない。
		if out, zerr := t.run(ctx, "display-message", "-p", "-t", panes[0].Pane, "#{window_zoomed_flag}"); zerr == nil && strings.TrimSpace(out) == "1" {
			return nil, fmt.Errorf("%w: the window of %s is zoomed; unzoom it to resize the panes", ErrResizeLayout, panes[0].Pane)
		}
		return nil, err
	}
	widths := make([]int, len(boxes))
	for i, b := range boxes {
		widths[i] = b.width
	}
	// before は、動かす前の window のペインごとの幅である（覚えた値を覚え直す相手を選ぶ。refreshResizedMemos）。
	before := map[string]int{}
	for _, p := range l.panes {
		before[p.id] = p.width
	}
	targets, err := resizeTargets(widths, panes)
	if err != nil {
		return nil, err
	}
	// want は、境目 i（ペイン i とペイン i+1 の間）の左のペインの、狙いの右端の列である。
	want := make([]int, len(boxes)-1)
	right := boxes[0].left - 2
	for i := range want {
		right += targets[i] + 1
		want[i] = right
	}
	root, err := t.layoutTree(ctx, panes[0].Pane)
	if err != nil {
		return nil, err
	}
	if err = rowSiblings(root, panes); err != nil {
		return nil, err
	}
	type border struct {
		i, depth int
		pane     string
		delta    int
	}
	borders := make([]border, 0, len(want))
	for i := range want {
		pane, depth, found := root.rightBorderPane(boxes[i].id)
		if !found {
			return nil, fmt.Errorf("%w: the border on the right of %s cannot be moved", ErrResizeLayout, boxes[i].id)
		}
		borders = append(borders, border{i: i, depth: depth, pane: pane, delta: boxes[i].right - want[i]})
	}
	slices.SortStableFunc(borders, func(a, b border) int {
		if c := cmp.Compare(a.depth, b.depth); c != 0 {
			return c
		}
		// 左へ動かす境目（delta > 0）を先に左から、右へ動かす境目を後に右から動かす。
		ga, gb := cmp.Compare(0, a.delta), cmp.Compare(0, b.delta)
		if c := cmp.Compare(ga, gb); c != 0 {
			return c
		}
		if a.delta > 0 {
			return cmp.Compare(a.i, b.i)
		}
		return cmp.Compare(b.i, a.i)
	})
	for _, b := range borders {
		l, ok = t.leftLayout(ctx, panes[0].Pane)
		if !ok {
			return nil, fmt.Errorf("mux: cannot read the panes of the window of %s", panes[0].Pane)
		}
		cur, cerr := resizeBoxes(l.panes, panes)
		if cerr != nil {
			return nil, cerr
		}
		d := cur[b.i].right - want[b.i]
		if d == 0 {
			continue
		}
		flag := "-L"
		if d < 0 {
			flag, d = "-R", -d
		}
		if _, err = t.run(ctx, "resize-pane", "-t", b.pane, flag, strconv.Itoa(d)); err != nil {
			return nil, err
		}
	}
	l, ok = t.leftLayout(ctx, panes[0].Pane)
	if !ok {
		return nil, fmt.Errorf("mux: cannot read the panes of the window of %s", panes[0].Pane)
	}
	after, err := resizeBoxes(l.panes, panes)
	if err != nil {
		return nil, err
	}
	cells := make([]int, len(after))
	for i, b := range after {
		cells[i] = b.width
	}
	t.refreshResizedMemos(ctx, l, before)
	return cells, nil
}

// resizeBoxes は、window のペインの並び all から、panes のペインの位置と大きさを panes の順に引く。無いペインがあるか、隣のペインの左端が
// 前のペインの右端から境目の 1 列を挟んだ位置でないか、縦の範囲が重ならなければ、ErrResizeLayout を包んだ誤りを返す（#736）。
func resizeBoxes(all []tmuxPaneBox, panes []ResizePane) ([]tmuxPaneBox, error) {
	boxes := make([]tmuxPaneBox, len(panes))
	for i, p := range panes {
		j := slices.IndexFunc(all, func(b tmuxPaneBox) bool { return b.id == p.Pane })
		if j < 0 {
			return nil, fmt.Errorf("%w: pane %s is not in the window of %s", ErrResizeLayout, p.Pane, panes[0].Pane)
		}
		boxes[i] = all[j]
		if i == 0 {
			continue
		}
		prev, cur := boxes[i-1], boxes[i]
		if cur.left != prev.right+2 || cur.top > prev.bottom || cur.bottom < prev.top {
			return nil, fmt.Errorf("%w: pane %s is not next to the right of %s", ErrResizeLayout, cur.id, prev.id)
		}
	}
	return boxes, nil
}

// rowSiblings は、panes のペインが、layout の木（root）の同じ左右の分割の、左から順に隣り合う子（葉）であるかを確かめ、違えば
// ErrResizeLayout を包んだ誤りを返す（#736。PR #743 の再レビューの必須 2）。
// 上下に割った列の中の 1 段のペインを指すと、その境目を動かしたときに同じ列のほかの段のペイン（指していないペイン）の幅も変わる。
// 指していないペインの幅は変えない規則（herdr app の mod と同じ）なので、動かす前に断る。
// ウィンドウ全体が上下に割れていても、指したペインがどれも上の段の同じ左右の分割の子なら、下の段の幅は変わらないので通す。
//
// req: FR-451
func rowSiblings(root *tmuxCell, panes []ResizePane) error {
	var row *tmuxCell
	start := -1
	for i, p := range panes {
		c := root.find(p.Pane)
		switch {
		case c == nil:
			return fmt.Errorf("%w: pane %s is not in the layout", ErrResizeLayout, p.Pane)
		case c.parent == nil || !c.parent.horizontal:
			return fmt.Errorf("%w: pane %s is stacked in a column with other panes, which would be resized too", ErrResizeLayout, p.Pane)
		case i == 0:
			row, start = c.parent, slices.Index(c.parent.children, c)
		case c.parent != row || slices.Index(row.children, c) != start+i:
			return fmt.Errorf("%w: panes %s and %s are not next to each other in one row", ErrResizeLayout, panes[i-1].Pane, p.Pane)
		}
	}
	return nil
}

// refreshResizedMemos は、ResizePanes で境目を動かした後の並び l で、覚えた値（leftMemoOption）のあるペインのうち、左の並びに
// 幅が変わった（動かす前の幅 before と違う）ペインを含むものの並びと幅を、今の並びと幅で覚え直す（#736）。覚えた値の opened はそのまま残す。
// 動かした後の手当てなので、tmux の誤りは無視する。
//
// req: FR-451
func (t *Tmux) refreshResizedMemos(ctx context.Context, l tmuxLeftLayout, before map[string]int) {
	for _, p := range l.panes {
		m, found := l.memos[p.id]
		if !found {
			continue
		}
		chain := leftChain(l.panes, p)
		if !slices.ContainsFunc(chain, func(c tmuxPaneBox) bool { w, ok := before[c.id]; return ok && w != c.width }) {
			continue
		}
		next := leftMemo{window: l.window, opened: m.opened}
		for _, c := range chain {
			next.widths = append(next.widths, leftWidth{id: c.id, width: c.width})
		}
		_, _ = t.run(ctx, "set-option", "-p", "-t", p.id, leftMemoOption, next.String())
	}
}

// leftMemoOption は、Left で開く前の、元のペインの左に並ぶペインと幅を覚えておく、元のペインのユーザーオプション（set-option -p）の名前である（#439、#579）。
// 値は leftMemo.String の形である。
// Tmux は server が分割のたびに Detect で作り直すので、覚えた値を tmux の側に置く。元のペインが閉じれば値も消える。
const leftMemoOption = "@vi_imitation_left"

// leftNotTransient は、leftMemo.opened に置く、閉じかけを待たないことを表す印である（tmux のペインの ID は % で始まるので重ならない）。
const leftNotTransient = "-"

// leftMemo は、leftMemoOption に覚える値である。
type leftMemo struct {
	// window は、覚えたときの window の幅である。
	window int
	// opened は、左に開いたペインの ID である。SplitOptions.Transient でなければ leftNotTransient である。
	opened string
	// widths は、左に開く前の、元のペインの左に並ぶペイン（leftChain）とその幅である。元のペインに近いものから並べる。
	widths []leftWidth
}

// leftWidth は、leftMemo に覚えたペインの ID と幅である。
type leftWidth struct {
	id    string
	width int
}

// String は、leftMemo を leftMemoOption の値にする。
// 「window の幅、左に開いたペインの ID、左隣のペインの ID、その幅、その左隣のペインの ID、その幅、…」を空白で区切ったものである。
func (m leftMemo) String() string {
	var b strings.Builder
	fmt.Fprintf(&b, "%d %s", m.window, m.opened)
	for _, w := range m.widths {
		fmt.Fprintf(&b, " %s %d", w.id, w.width)
	}
	return b.String()
}

// parseLeftMemo は、leftMemoOption の値を空白で分けたもの f を読む。形が違えば ok は false である
// （#579 より前の「左隣のペインの ID、その幅、window の幅、左に開いたペインの ID」の形を含む。そのときは覚えていない扱いにする）。
// 並びの無い「window の幅、左に開いたペインの ID」だけの値も読む（左隣の無いペインの左に版を開いたとき。#584）。
func parseLeftMemo(f []string) (m leftMemo, ok bool) {
	if len(f) < 2 || len(f)%2 != 0 {
		return leftMemo{}, false
	}
	window, err := strconv.Atoi(f[0])
	if err != nil || window <= 0 || (f[1] != leftNotTransient && !strings.HasPrefix(f[1], "%")) {
		return leftMemo{}, false
	}
	m = leftMemo{window: window, opened: f[1]}
	for i := 2; i < len(f); i += 2 {
		w, err := strconv.Atoi(f[i+1])
		if err != nil || w <= 0 || !strings.HasPrefix(f[i], "%") {
			return leftMemo{}, false
		}
		m.widths = append(m.widths, leftWidth{id: f[i], width: w})
	}
	return m, true
}

// width は、ペイン id に覚えた幅を、今の window の幅 window の比で直して返す（四捨五入。1 以上）。覚えていなければ ok は false である。
func (m leftMemo) width(id string, window int) (int, bool) {
	for _, w := range m.widths {
		if w.id == id {
			if window <= 0 {
				return 0, false
			}
			return max(1, (w.width*window+m.window/2)/m.window), true
		}
	}
	return 0, false
}

// leftCloseWait は、前に Left で開いたペインがまだ元のペインの左隣にあるときに、閉じるのを待つ上限である（仮。#439）。
// git 連携の拡張機能は、前の版を閉じた（buffer/dispose）直後に次の版で diff/start を送る。版のペインの client が終わって
// tmux がペインを閉じるより先に分割すると、閉じたペインの幅がまた左隣へ行くので、閉じるのを待ってから幅を戻す。
const leftCloseWait = 500 * time.Millisecond

// leftClosePoll は、leftCloseWait の間にペインの並びを読み直す間隔である。
const leftClosePoll = 20 * time.Millisecond

// tmuxPaneBox は、list-panes で得たペインの位置と大きさである。right と bottom は、ペインの最後の列と行である（tmux の pane_right、pane_bottom）。
type tmuxPaneBox struct {
	id                       string
	left, right, top, bottom int
	width                    int
}

// restoreLeftNeighbor は、元のペイン target の左に並ぶペインの幅を、前に Left で開いたときの幅に戻し、
// 分割の後に覚える値（leftMemo。opened は呼び出し側が埋める）を返す。左隣が無いか、ペインの並びを読めなければ ok は false である（#439、#579）。
//
// tmux 3.4 は、閉じたペインの幅を、同じ並びの左隣のペインへ渡す（左端のペインなら右隣へ渡す）。
// このため、左隣に別のペイン（拡張機能が pane/open で開いた木など）がある元のペインの左に開いたペイン（diff/start の見比べの版）を閉じると、
// 幅は元のペインに戻らず左隣のペインへ行く。開き直すたびに元のペインを半分に割るので、元のペインは狭くなり続けた
// （200 列の端末で、左隣が 60 列のとき、元のペインは 69、34、16 列になった）。
// pane/open で左に開いた木そのものを閉じたときも同じで、木の幅はその左隣（シェルなど）へ行き、開き直した木は狭まった元のペインを割るので狭くなった（#579）。
// そこで、Left で開いたら、開く前の元のペインの左に並ぶペイン（左隣、その左隣、…。leftChain）と幅を元のペインのユーザーオプション（leftMemoOption）に覚えておき、
// 次に Left で開く前に、今の左の並びのうち覚えたペインが覚えた幅より広くなっていれば、覚えた幅に戻す（restoreLeftBorders。左の列が入れ子の分割でも戻す。#583）。
// 縮んだ分は、そのペインの右隣が受け取る。左端のペインから順に戻すので、閉じたペインの幅は元のペインまで送られる。
// 閉じたペインの幅が元のペインに戻り、それを前と同じく割るので、元のペインの幅は前に開いたときと同じになる。
// 左隣より左のペインも覚えるのは、「シェル | 木 | 版 | ファイル」で木を閉じた後に左に開くとき、左隣はシェルになり、
// シェルの幅は木を開く前（シェルが左隣だったとき）に覚えた値でしか戻せないためである（#579）。
//
// 前に左に開いたペインが、閉じては開き直すペイン（SplitOptions.Transient。diff/start の版）で、そのペインの ID のまま
// まだ左隣にあれば、閉じかけているとみて leftCloseWait まで閉じるのを待つ。閉じ切らなければ、幅を戻さず、覚えた並びと幅もそのまま残して分割する
// （閉じかけのペインを左隣として覚えると、そのペインが閉じた後に左隣の幅を戻せなくなり、元のペインが狭まったまま固定される。PR #577 のレビューの推奨 1）。
// pane/open で開いたペイン（木など）は閉じる前提ではないので覚えた値に ID を残さず、それが左隣でも待たない（同じレビューの推奨 3）。
//
// window の幅が覚えたときと違えば（端末の大きさを変えた、大きさの違う tmux の client から繋いだ）、覚えた幅を window の幅の比で直してから比べ、
// 直した幅を覚え直す。tmux は window の大きさが変わると、各ペインから同じ列数ずつ増減するので、比で直した幅とは数列ずれうるが、
// 開き直すたびにずれが積み重なることは無い（窓の幅の変更を理由に戻すのをやめると、左隣が広がった幅を覚え直し、元のペインが狭まったまま固定された。
// 同じレビューの必須 1）。
//
// 覚えた幅より狭いペインは、そのままにして今の幅を覚え直す。広ければ、利用者が手で広げた場合も覚えた幅へ戻す
// （閉じたペインの幅を受け取ったのか、手で広げたのかを区別する手がかりが無い。同じレビューの推奨 4）。
// 左の並び全体を戻すので、左隣より遠いペインも同じである。「A | B | ファイル」で利用者が手で A を広げても（B が狭まる）、
// 次に左に開く（mrreview-vi や git 連携がファイルを移るたびに版を開き直す）と、A と B は前に左に開いたときの幅へ戻る（PR #582 のレビューの推奨 2）。
// 覚えた値は、開くたびに今の左の並びで置き換える。並びから外れたペイン（閉じた木など）は忘れる。
// どれも分割の前の手当てなので、tmux の誤り（オプションを読めない、幅を変えられない）は無視し、分割は続ける。
func (t *Tmux) restoreLeftNeighbor(ctx context.Context, target string) (leftMemo, bool) {
	l, ok := t.leftLayout(ctx, target)
	closing := func() bool {
		return ok && l.memoOK && l.memo.opened != leftNotTransient && len(l.chain) > 0 && l.chain[0].id == l.memo.opened
	}
	if closing() {
		deadline := time.Now().Add(leftCloseWait)
		for closing() && time.Now().Before(deadline) {
			select {
			case <-ctx.Done():
				return leftMemo{}, false
			case <-time.After(leftClosePoll):
			}
			l, ok = t.leftLayout(ctx, target)
		}
		if closing() {
			// 閉じ切らなかった。閉じかけのペインを左隣として覚えず、覚えた並びと幅を残す。
			return l.memo, len(l.memo.widths) > 0
		}
	}
	if !ok {
		return leftMemo{}, false
	}
	if len(l.chain) == 0 {
		// 左隣が無い（並びは読めた）。window の幅だけを返す（SplitPane が Transient のときに並びの無い値を覚える。#584）。
		return leftMemo{window: l.window}, false
	}
	if l.memoOK {
		if next, moved := t.restoreLeftBorders(ctx, target, l); moved {
			if len(next.chain) != len(l.chain) {
				return leftMemo{}, false
			}
			l = next
		}
	}
	m := leftMemo{window: l.window}
	for _, p := range l.chain {
		m.widths = append(m.widths, leftWidth{id: p.id, width: p.width})
	}
	return m, true
}

// restoreLeftBorders は、l.chain のペインのうち覚えた幅より広いものを、左端のペインから順に覚えた幅へ戻す（restoreLeftNeighbor。#439、#583）。
// 戻した後の並び（読み直したもの）と、幅を変えたかを返す。読み直せなければ、並びの空の値と true を返す。
//
// ペインの幅ではなく、ペインの右の境目の位置で戻す。左端のペインの左端から、覚えた幅（覚えていないか、今の幅の方が狭ければ今の幅）を順に足して、
// 各ペインの右の境目の位置を決め、境目を tmux の layout の木（window_layout）の浅いものから順にその位置へ動かす。
// resize-pane は、ペインから根へたどって最初に出会う左右の分割の中で、そのペインを含む子の右の境目（最後の子なら左の境目）しか動かさない。
// 左の列が入れ子の分割（「[A | B] / C | ファイル」）だと、B の -x は A と B の間の境目を動かすだけで、列とファイルのペインの間の境目は動かず、
// 閉じた木の幅（tmux は列に渡し、列の中では上の段の A と B に等分する）がファイルのペインへ戻らなかった（#583。200 列でファイルのペインが 109、85、66、51 列）。
// そこで境目ごとに、その境目を動かせるペイン（tmuxCell.rightBorderPane）を選び、resize-pane -L（-R）で列数を指して動かす。
// 外側の境目を動かすと、tmux は入れ子の中の子に幅を分け直し、内側の境目もずれるので、外側（浅いもの）から動かし、内側は後で決めた位置へ合わせ直す。
// 入れ子でない並びでは、境目はどれも同じ深さで、左端から順に動かすので、#439 と #579 の「左端から resize-pane -x で戻す」と同じ結果になる。
// 動かせるペインが無い境目（同じ向きの分割が入れ子になり、境目の右の子が最後でないとき）は動かさない。
func (t *Tmux) restoreLeftBorders(ctx context.Context, target string, l tmuxLeftLayout) (tmuxLeftLayout, bool) {
	want := map[string]int{}
	changed := false
	left := l.chain[len(l.chain)-1].left
	for i := len(l.chain) - 1; i >= 0; i-- {
		p := l.chain[i]
		right := p.right
		if w, found := l.memo.width(p.id, l.window); found {
			right = min(right, left+w-1)
		}
		want[p.id] = right
		changed = changed || right != p.right
		left = right + 2
	}
	if !changed {
		return l, false
	}
	root, err := t.layoutTree(ctx, target)
	if err != nil {
		return l, false
	}
	type border struct {
		id, pane string
		depth    int
	}
	var borders []border
	for i := len(l.chain) - 1; i >= 0; i-- {
		if pane, depth, ok := root.rightBorderPane(l.chain[i].id); ok {
			borders = append(borders, border{id: l.chain[i].id, pane: pane, depth: depth})
		}
	}
	slices.SortStableFunc(borders, func(a, b border) int { return cmp.Compare(a.depth, b.depth) })
	moved := false
	for _, b := range borders {
		i := slices.IndexFunc(l.panes, func(p tmuxPaneBox) bool { return p.id == b.id })
		if i < 0 {
			return tmuxLeftLayout{}, true
		}
		d := l.panes[i].right - want[b.id]
		if d == 0 {
			continue
		}
		flag := "-L"
		if d < 0 {
			flag, d = "-R", -d
		}
		if _, err := t.run(ctx, "resize-pane", "-t", b.pane, flag, strconv.Itoa(d)); err != nil {
			continue
		}
		moved = true
		next, ok := t.leftLayout(ctx, target)
		if !ok {
			return tmuxLeftLayout{}, true
		}
		l = next
	}
	return l, moved
}

// layoutTree は、ペイン target の window の layout（window_layout）を読んで木にする（#583）。
func (t *Tmux) layoutTree(ctx context.Context, target string) (*tmuxCell, error) {
	out, err := t.run(ctx, "display-message", "-p", "-t", target, "#{window_layout}")
	if err != nil {
		return nil, err
	}
	return parseTmuxLayout(strings.TrimSpace(out))
}

// tmuxCell は、tmux の layout の木の 1 つの枠である（#583）。葉ならペインで、そうでなければ子を左右（{}）か上下（[]）に並べた分割である。
type tmuxCell struct {
	parent   *tmuxCell
	children []*tmuxCell
	// horizontal は、子を左右に並べる分割か（layout の文字列の {}）である。
	horizontal bool
	// pane は、葉のペインの ID（% で始まる）である。分割なら空である。
	pane string
}

// parseTmuxLayout は、window_layout の値（「チェックサム,枠」。枠は「幅x高さ,左端,上端」に「,ペインの番号」か「{枠,…}」か「[枠,…]」が続く）を読む。
func parseTmuxLayout(s string) (*tmuxCell, error) {
	_, rest, ok := strings.Cut(s, ",")
	if !ok {
		return nil, fmt.Errorf("mux: unexpected window_layout %q", s)
	}
	c, rest, err := parseTmuxCell(rest, nil)
	if err != nil || rest != "" {
		return nil, fmt.Errorf("mux: unexpected window_layout %q", s)
	}
	return c, nil
}

// layoutToken は、s の先頭の、数字と x だけの並びと、その後の残りを返す。
func layoutToken(s string) (tok, rest string) {
	n := strings.IndexFunc(s, func(r rune) bool { return (r < '0' || r > '9') && r != 'x' })
	if n < 0 {
		n = len(s)
	}
	return s[:n], s[n:]
}

// parseTmuxCell は、s の先頭の枠を読み、枠と残りを返す。
func parseTmuxCell(s string, parent *tmuxCell) (*tmuxCell, string, error) {
	bad := errors.New("mux: unexpected layout cell")
	size, s := layoutToken(s)
	if !strings.Contains(size, "x") {
		return nil, "", bad
	}
	for range 2 { // 左端と上端
		if !strings.HasPrefix(s, ",") {
			return nil, "", bad
		}
		var n string
		if n, s = layoutToken(s[1:]); n == "" || strings.Contains(n, "x") {
			return nil, "", bad
		}
	}
	c := &tmuxCell{parent: parent}
	switch {
	case strings.HasPrefix(s, ","):
		id, rest := layoutToken(s[1:])
		if id == "" || strings.Contains(id, "x") {
			return nil, "", bad
		}
		c.pane = "%" + id
		return c, rest, nil
	case strings.HasPrefix(s, "{"), strings.HasPrefix(s, "["):
		c.horizontal = s[0] == '{'
		end := "]"
		if c.horizontal {
			end = "}"
		}
		s = s[1:]
		for {
			child, rest, err := parseTmuxCell(s, c)
			if err != nil {
				return nil, "", err
			}
			c.children = append(c.children, child)
			switch {
			case strings.HasPrefix(rest, ","):
				s = rest[1:]
			case strings.HasPrefix(rest, end):
				return c, rest[len(end):], nil
			default:
				return nil, "", bad
			}
		}
	}
	return nil, "", bad
}

// find は、c の中のペイン id の葉を返す。無ければ nil を返す。
func (c *tmuxCell) find(id string) *tmuxCell {
	if c.pane == id {
		return c
	}
	for _, ch := range c.children {
		if f := ch.find(id); f != nil {
			return f
		}
	}
	return nil
}

// last は、c が親の最後の子かを返す。
func (c *tmuxCell) last() bool {
	return c.parent != nil && c.parent.children[len(c.parent.children)-1] == c
}

// columnLeaf は、c から上下の分割だけをたどって行ける葉を返す（c が葉なら c）。無ければ nil を返す。
// この葉から根へたどって最初に出会う左右の分割は、c の親の左右の分割である。
func (c *tmuxCell) columnLeaf() *tmuxCell {
	if c.pane != "" {
		return c
	}
	if c.horizontal {
		return nil
	}
	for _, ch := range c.children {
		if l := ch.columnLeaf(); l != nil {
			return l
		}
	}
	return nil
}

// rightBorderPane は、ペイン id の右の境目を resize-pane -L（-R）で動かせるペインと、境目の深さ（境目を持つ左右の分割の、根からの深さ）を返す（#583）。
// 動かせるペインが無いか、右の境目が無い（window の右端に接する）か、id が無ければ ok は false である。
//
// tmux 3.4 の resize-pane は、ペインから根へたどって最初に出会う左右の分割の子（そのペインを含むもの）を選び、
// それが最後の子なら 1 つ前の子に替えて、その子の右の境目を動かす。
// id の右の境目は、id の葉から根へたどって、左右の分割の最後でない子になった枠 c の右の境目である。
// c から上下の分割だけをたどって行ける葉（columnLeaf）があれば、それを指す。無ければ、c の次の子が最後の子なら、その中の columnLeaf を指す。
func (c *tmuxCell) rightBorderPane(id string) (pane string, depth int, ok bool) {
	cell := c.find(id)
	if cell == nil {
		return "", 0, false
	}
	for cell.parent != nil && (!cell.parent.horizontal || cell.last()) {
		cell = cell.parent
	}
	if cell.parent == nil {
		return "", 0, false
	}
	for p := cell.parent.parent; p != nil; p = p.parent {
		depth++
	}
	if l := cell.columnLeaf(); l != nil {
		return l.pane, depth, true
	}
	siblings := cell.parent.children
	next := siblings[slices.Index(siblings, cell)+1]
	if next.last() {
		if l := next.columnLeaf(); l != nil {
			return l.pane, depth, true
		}
	}
	return "", 0, false
}

// tmuxLeftLayout は、leftLayout が読んだ、元のペインの左の並びと覚えた値である。
type tmuxLeftLayout struct {
	// chain は、元のペインの左に並ぶペイン（leftChain）である。
	chain []tmuxPaneBox
	// memo は、元のペインに覚えた値である。memoOK が false なら、覚えた値が無いか形が違う。
	memo   leftMemo
	memoOK bool
	// window は、window の幅である。
	window int
	// panes は、window のすべてのペインである。memos は、そのうち覚えた値のあるペインの ID と値である（refreshRightMemos）。
	panes []tmuxPaneBox
	memos map[string]leftMemo
}

// leftLayout は、元のペイン target の左に並ぶペインと、target に覚えた値（leftMemoOption）と、window の幅を返す。
// ペインの並びを読めないか、target が無ければ ok は false である。
func (t *Tmux) leftLayout(ctx context.Context, target string) (l tmuxLeftLayout, ok bool) {
	out, err := t.run(ctx, "list-panes", "-t", target, "-F",
		"#{pane_id} #{pane_left} #{pane_right} #{pane_top} #{pane_bottom} #{pane_width} #{window_width} #{"+leftMemoOption+"}")
	if err != nil {
		return tmuxLeftLayout{}, false
	}
	var (
		panes []tmuxPaneBox
		self  = -1
	)
	for line := range strings.Lines(out) {
		f := strings.Fields(line)
		if len(f) < 7 {
			continue
		}
		var n [5]int
		valid := true
		for i := range n {
			if n[i], err = strconv.Atoi(f[i+1]); err != nil {
				valid = false
			}
		}
		if !valid {
			continue
		}
		panes = append(panes, tmuxPaneBox{id: f[0], left: n[0], right: n[1], top: n[2], bottom: n[3], width: n[4]})
		if m, mok := parseLeftMemo(f[7:]); mok {
			if l.memos == nil {
				l.memos = map[string]leftMemo{}
			}
			l.memos[f[0]] = m
		}
		if f[0] == target {
			self = len(panes) - 1
			l.memo, l.memoOK = parseLeftMemo(f[7:])
			l.window, err = strconv.Atoi(f[6])
			if err != nil {
				return tmuxLeftLayout{}, false
			}
		}
	}
	if self < 0 {
		return tmuxLeftLayout{}, false
	}
	l.chain = leftChain(panes, panes[self])
	l.panes = panes
	return l, true
}

// leftChain は、panes のうち、self の左隣（leftNeighbor）、その左隣、… と左端までたどったペインを、self に近いものから返す。
func leftChain(panes []tmuxPaneBox, self tmuxPaneBox) []tmuxPaneBox {
	var chain []tmuxPaneBox
	for p := leftNeighbor(panes, self); p != nil && len(chain) < len(panes); p = leftNeighbor(panes, *p) {
		chain = append(chain, *p)
	}
	return chain
}

// leftNeighbor は、panes のうち、self の左に区切りの 1 列を挟んで接し、縦の範囲が self と重なるペインを返す。無ければ nil を返す。
// 左に縦に積んだペインが複数あれば、self の上端の行を含むものを選び、無ければ最初のものを選ぶ
// （積んだペインは同じ列の枠に入るので、どれの幅を変えても列の幅が変わる）。
func leftNeighbor(panes []tmuxPaneBox, self tmuxPaneBox) *tmuxPaneBox {
	var found *tmuxPaneBox
	for i := range panes {
		p := &panes[i]
		if p.id == self.id || p.right+2 != self.left || p.bottom < self.top || p.top > self.bottom {
			continue
		}
		if p.top <= self.top && self.top <= p.bottom {
			return p
		}
		if found == nil {
			found = p
		}
	}
	return found
}

// popupReadyScript は、ポップアップの中で、印のファイル（$0）を作ってからコマンドを exec する sh のスクリプトである。
const popupReadyScript = `: > "$0" && exec "$@"`

// popupPoll は、ポップアップの中のコマンドが起動したかを確かめる間隔である。
const popupPoll = 5 * time.Millisecond

// OpenPopup は、display-popup -E でポップアップを開く。opts.KeepOnFailure なら、コマンドを keepOnFailure で包む。
//
// display-popup は、ポップアップを出す tmux の client（-c）が要る。server は tmux の client ではないので、
// 元のペインの window を表示している tmux の client を探して -c に渡す（client）。
//
// display-popup は、ポップアップが閉じるまで戻らない。一方、tmux の client にポップアップが既に開いていると、
// 何も開かずにすぐ終了コード 0 で戻る（PR #188 のレビューで、2026-11-18 に tmux 3.4 で確かめた）。
// この 2 つを分けるため、中のコマンドの前に印のファイルを作らせ（popupReadyScript）、
// 印ができたら開いたとして戻り、印ができないまま display-popup が 0 で終わったら ErrPopupBusy を返す。
// 印は一時ディレクトリに作り、戻る前に消す。
//
// 開いたか分かる前に ctx が終わったら、ctx の誤りを返す。
// このとき開きかけのポップアップは残さない。層は戻った後も display-popup のプロセスを見張り、
// 印ができたら（ctx が終わった直後に開いた場合を含む）display-popup -C で閉じ、display-popup が終わってから印のディレクトリを消す。
// このため、ctx の誤りが返った後に、中のコマンドが一瞬起動して閉じられることはある（部品の client が繋いですぐ切れる）。
func (t *Tmux) OpenPopup(ctx context.Context, opts PopupOptions) error {
	if err := checkCommand(opts.Target, opts.Command); err != nil {
		return err
	}
	if err := checkPercent("width", opts.Width); err != nil {
		return err
	}
	if err := checkPercent("height", opts.Height); err != nil {
		return err
	}
	c, err := t.client(ctx, opts.Target)
	if err != nil {
		return err
	}
	client := c.name
	dir, err := os.MkdirTemp("", "vi-imitation-popup-")
	if err != nil {
		return fmt.Errorf("tmux display-popup: %w", err)
	}
	// ctx が先に終わったときは、見張りの goroutine が印のディレクトリを消す。
	keepDir := false
	defer func() {
		if !keepDir {
			_ = os.RemoveAll(dir)
		}
	}()
	ready := filepath.Join(dir, "ready")

	args := []string{"display-popup", "-E", "-c", client, "-t", opts.Target}
	if opts.Width > 0 {
		args = append(args, "-w", strconv.Itoa(opts.Width)+"%")
	}
	if opts.Height > 0 {
		args = append(args, "-h", strconv.Itoa(opts.Height)+"%")
	}
	inner := opts.Command
	if opts.KeepOnFailure {
		// 0 でなければキーを待ってから終わるので、-E のまま閉じるのを遅らせる（keepScript の doc）。
		inner = keepOnFailure(inner)
	}
	wrapped := inner
	wrapped.Args = append([]string{"sh", "-c", popupReadyScript, ready}, inner.Args...)
	args = append(args, t.commandArgs("-d", wrapped)...)

	// ポップアップの寿命は呼び出しの ctx に結びつけないので、exec.CommandContext を使わない。
	cmd := exec.Command(t.Bin, t.withSocket(args)...) //nolint:gosec // 実行するのは tmux で、引数は本体が組み立てたもの
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err = cmd.Start(); err != nil {
		return fmt.Errorf("tmux display-popup: %w", err)
	}
	p := &tmuxPopup{client: client, exited: make(chan struct{})}
	var waitErr error
	go func() {
		waitErr = cmd.Wait()
		close(p.exited)
	}()

	opened := func() bool {
		_, statErr := os.Stat(ready)
		return statErr == nil
	}
	tick := time.NewTicker(popupPoll)
	defer tick.Stop()
	for {
		select {
		case <-p.exited:
			if opened() {
				// 中のコマンドがすぐ終わり、ポップアップも閉じた。
				return nil
			}
			if waitErr != nil {
				return fmt.Errorf("tmux display-popup: %s: %w", strings.TrimSpace(stderr.String()), waitErr)
			}
			return ErrPopupBusy
		case <-tick.C:
			if opened() {
				t.mu.Lock()
				if t.popups == nil {
					t.popups = make(map[string]*tmuxPopup)
				}
				t.popups[opts.Target] = p
				t.mu.Unlock()
				return nil
			}
		case <-ctx.Done():
			keepDir = true
			go t.abandonPopup(p, dir, opened) //nolint:gosec // 呼び出しの ctx が終わった後の後始末なので、その ctx には結びつけない
			return fmt.Errorf("tmux display-popup: %w", ctx.Err())
		}
	}
}

// popupAbandonTimeout は、ctx が終わった後に開いたポップアップを閉じる display-popup -C の期限である。
const popupAbandonTimeout = 5 * time.Second

// abandonPopup は、開いたか分かる前に ctx が終わった OpenPopup の display-popup を見張る。
// 印ができたら display-popup -C でポップアップを閉じ、display-popup が終わったら印のディレクトリを消す。
// 印ができている間は、この層の display-popup のプロセスが動いているので、-C が閉じるのはこの層のポップアップである。
func (t *Tmux) abandonPopup(p *tmuxPopup, dir string, opened func() bool) {
	defer func() { _ = os.RemoveAll(dir) }()
	defer recoverPanic(t.onPanic)
	tick := time.NewTicker(popupPoll)
	defer tick.Stop()
	for {
		select {
		case <-p.exited:
			return
		case <-tick.C:
			if !opened() {
				continue
			}
			ctx, cancel := context.WithTimeout(context.Background(), popupAbandonTimeout)
			_, _ = t.run(ctx, "display-popup", "-C", "-c", p.client)
			cancel()
			select {
			case <-p.exited:
			case <-time.After(popupAbandonTimeout):
			}
			return
		}
	}
}

// ClosePopup は、この層が target に開いたポップアップがまだ開いていれば、display-popup -C で閉じる。
// 開いていなければ、何もせずに nil を返す。
//
// display-popup -C は、その tmux の client のポップアップを、誰が開いたかを問わず閉じる。
// この層のポップアップが開いている間は、同じ tmux の client に別のポップアップは開けないので、
// display-popup のプロセスが動いている間に打つ -C は、この層のポップアップを閉じる。
func (t *Tmux) ClosePopup(ctx context.Context, target string) error {
	t.mu.Lock()
	p := t.popups[target]
	t.mu.Unlock()
	if p == nil {
		return nil
	}
	select {
	case <-p.exited:
		t.forgetPopup(target, p)
		return nil
	default:
	}
	if _, err := t.run(ctx, "display-popup", "-C", "-c", p.client); err != nil {
		return err
	}
	select {
	case <-p.exited:
		t.forgetPopup(target, p)
	case <-ctx.Done():
	}
	return nil
}

// forgetPopup は、閉じたポップアップを表から消す。
func (t *Tmux) forgetPopup(target string, p *tmuxPopup) {
	t.mu.Lock()
	if t.popups[target] == p {
		delete(t.popups, target)
	}
	t.mu.Unlock()
}

// FocusPane は、from のペインを表示している tmux の client を、pane のペインへ移す。
//
// 切り替える tmux の client は、ポップアップと同じ規則（client）で from のペインから選ぶ。
// その client が pane の window を表示していれば、select-pane だけを打つ。
// そうでなければ switch-client -c <client> -t <ペイン> で、その window とペインへ移る。
// ペインを別のセッションの window へ動かした client（FR-112）へも、これで移れる。
// tmux の client が 1 つも無ければ、select-window と select-pane で、ペインのセッションの中だけを切り替える。
func (t *Tmux) FocusPane(ctx context.Context, from, pane string) error {
	if from == "" {
		return ErrNoTarget
	}
	window, err := t.paneWindow(ctx, pane)
	if err != nil {
		return err
	}
	clients, err := t.clients(ctx)
	if err != nil {
		return err
	}
	if len(clients) == 0 {
		_, err = t.run(ctx, "select-window", "-t", pane, ";", "select-pane", "-t", pane)
		return err
	}
	c, err := t.client(ctx, from)
	if err != nil {
		return err
	}
	if c.window == window {
		_, err = t.run(ctx, "select-pane", "-t", pane)
		return err
	}
	_, err = t.run(ctx, "switch-client", "-c", c.name, "-t", pane)
	return err
}

// ClosePane は、kill-pane でペインを閉じる。
func (t *Tmux) ClosePane(ctx context.Context, pane string) error {
	_, err := t.run(ctx, "kill-pane", "-t", pane)
	return err
}

// commandArgs は、起動するディレクトリ（dirFlag で渡す）、環境変数（-e）、コマンドの文字列の引数を返す。
// 環境変数は、引数の並びが毎回同じになるように名前の順に並べる。
func (*Tmux) commandArgs(dirFlag string, c Command) []string {
	var args []string
	if c.Dir != "" {
		args = append(args, dirFlag, c.Dir)
	}
	keys := make([]string, 0, len(c.Env))
	for k := range c.Env {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, k := range keys {
		args = append(args, "-e", k+"="+c.Env[k])
	}
	return append(args, "--", shellJoin(c.Args))
}

// PaneFocused は、ペインが window のアクティブなペインで、その window をどれかの tmux の client が表示しているかを返す。
// tmux の client が 1 つも無ければ、利用者は見ていないので false である。
func (t *Tmux) PaneFocused(ctx context.Context, pane string) (bool, error) {
	out, err := t.run(ctx, "list-panes", "-a", "-F", "#{pane_id}\t#{window_id}\t#{pane_active}")
	if err != nil {
		return false, err
	}
	window, active, found := "", false, false
	for line := range strings.SplitSeq(strings.TrimSpace(out), "\n") {
		f := strings.Split(line, "\t")
		if len(f) == 3 && f[0] == pane {
			window, active, found = f[1], f[2] == "1", true
			break
		}
	}
	if !found {
		return false, fmt.Errorf("%w: %s", errNoPane, pane)
	}
	if !active {
		return false, nil
	}
	clients, err := t.clients(ctx)
	if err != nil {
		return false, err
	}
	return slices.ContainsFunc(clients, func(c tmuxClient) bool { return c.window == window }), nil
}

// errNoPane は、ペインが見つからないことを表す。
var errNoPane = errors.New("tmux: no such pane")

// paneWindow は、ペインのある window の ID を返す。
// display-message -t は、無いペインを指しても誤りにならないので、list-panes -a で探す。
func (t *Tmux) paneWindow(ctx context.Context, pane string) (string, error) {
	out, err := t.run(ctx, "list-panes", "-a", "-F", "#{pane_id}\t#{window_id}")
	if err != nil {
		return "", err
	}
	for line := range strings.SplitSeq(strings.TrimSpace(out), "\n") {
		if id, window, ok := strings.Cut(line, "\t"); ok && id == pane {
			return window, nil
		}
	}
	return "", fmt.Errorf("%w: %s", errNoPane, pane)
}

// tmuxClient は、list-clients の 1 行である。
type tmuxClient struct {
	name, session, window string
	activity              int64
	// width は、client の端末の列数（client_width）である。
	width int
}

// clients は、tmux の client の一覧を返す。
func (t *Tmux) clients(ctx context.Context) ([]tmuxClient, error) {
	out, err := t.run(ctx, "list-clients", "-F", "#{client_name}\t#{session_id}\t#{window_id}\t#{client_activity}\t#{client_width}")
	if err != nil {
		return nil, err
	}
	var cs []tmuxClient
	for line := range strings.SplitSeq(strings.TrimSpace(out), "\n") {
		f := strings.Split(line, "\t")
		if len(f) != 5 {
			continue
		}
		activity, _ := strconv.ParseInt(f[3], 10, 64)
		width, _ := strconv.Atoi(f[4])
		cs = append(cs, tmuxClient{name: f[0], session: f[1], window: f[2], activity: activity, width: width})
	}
	return cs, nil
}

// ScreenWidth は、target のペインの上にポップアップを出す tmux の client（OpenPopup と同じ選び方。client）の端末の列数を返す
// （mux.ScreenWidther）。display-popup -w の百分率は、この列数に対するものである（FR-149）。
//
// req: FR-149
func (t *Tmux) ScreenWidth(ctx context.Context, target string) (int, error) {
	if target == "" {
		return 0, ErrNoTarget
	}
	c, err := t.client(ctx, target)
	if err != nil {
		return 0, err
	}
	if c.width <= 0 {
		return 0, fmt.Errorf("tmux: client %s has no width", c.name)
	}
	return c.width, nil
}

// FocusEvents は、tmux のサーバーの設定 focus-events が on かを返す（mux.FocusEventer。#669）。設定は読むだけで変えない。
// focus-events はサーバーの設定なので、show-options -s で読む（set -g で書いても同じ値が読める。2026-12-16 に tmux 3.4 で確かめた）。
//
// req: FR-417
func (t *Tmux) FocusEvents(ctx context.Context) (bool, error) {
	out, err := t.run(ctx, "show-options", "-sv", "focus-events")
	if err != nil {
		return false, err
	}
	return strings.TrimSpace(out) == "on", nil
}

// client は、target のペインを表示している tmux の client を返す（ポップアップを出す先と、FocusPane で切り替える先）。
// target のペインの window を表示している client を優先し、無ければ同じセッションの client を使う。
// window の ID は tmux のサーバーの中で一意なので、window はセッションの ID に依らずに比べる。
// グループにしたセッションでは、同じ window を表示している client のセッションの ID が、
// display-message -t <ペイン> の session_id と異なりうるためである（PR #188 のレビュー）。
//
// 候補が複数なら、最後に操作された（client_activity の大きい）ものを選ぶ。
// client_activity は秒の単位なので、同じ順位で同じ秒に操作された client が複数あれば、list-clients の先に出たものを選ぶ。
// どれを選んでも target の window（または同じセッション）を表示している client なので、選び違えても別の window には出ない。
// ただし、同じ window を 2 つの端末で表示していると、利用者が見ていない方の端末に出ることはある。
func (t *Tmux) client(ctx context.Context, target string) (tmuxClient, error) {
	where, err := t.run(ctx, "display-message", "-p", "-t", target, "#{session_id}\t#{window_id}")
	if err != nil {
		return tmuxClient{}, err
	}
	session, window, _ := strings.Cut(strings.TrimSpace(where), "\t")
	clients, err := t.clients(ctx)
	if err != nil {
		return tmuxClient{}, err
	}
	var best *tmuxClient
	bestRank := 0
	for i := range clients {
		c := &clients[i]
		rank := 0
		switch {
		case c.window == window:
			rank = 2
		case c.session == session:
			rank = 1
		default:
			continue
		}
		if best == nil || rank > bestRank || (rank == bestRank && c.activity > best.activity) {
			best, bestRank = c, rank
		}
	}
	if best == nil {
		return tmuxClient{}, fmt.Errorf("tmux: no client is attached to the session of pane %s", target)
	}
	return *best, nil
}

// withSocket は、Socket があれば先頭に -S を足す。
func (t *Tmux) withSocket(args []string) []string {
	if t.Socket == "" {
		return args
	}
	return append([]string{"-S", t.Socket}, args...)
}

// run は、tmux のコマンドを起動し、標準出力を返す。失敗したら標準エラー出力を誤りに含める。
func (t *Tmux) run(ctx context.Context, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, t.Bin, t.withSocket(args)...) //nolint:gosec // 実行するのは tmux で、引数は本体が組み立てたもの
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			return "", fmt.Errorf("tmux %s: %w", args[0], err)
		}
		return "", fmt.Errorf("tmux %s: %s: %w", args[0], msg, err)
	}
	return stdout.String(), nil
}
