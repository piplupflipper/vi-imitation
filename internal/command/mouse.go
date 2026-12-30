package command

import (
	"github.com/piplupflipper/vi-imitation/internal/buffer"
	"github.com/piplupflipper/vi-imitation/internal/command/target"
	"github.com/piplupflipper/vi-imitation/internal/editcmd"
	"github.com/piplupflipper/vi-imitation/internal/option"
	"github.com/piplupflipper/vi-imitation/internal/scroll"
)

// MouseKind は、マウスの出来事の位置にあるものの種類である（Mouse.Target）。
type MouseKind int

const (
	// MouseNone は、マウスで操作するものが無い位置である（ステータス行、コマンドラインの行、ポップアップの枠線など）。
	MouseNone MouseKind = iota
	// MouseText は、この State のバッファのテキストの位置である。
	MouseText
	// MouseElsewhere は、この State のバッファの外の、呼び出し側が扱う部品の位置である（タブの行のタブの見出し、
	// フォーカスのあるポップアップの外のバッファなど）。ボタンを押したことは Mouse.Activate で呼び出し側に行わせる。
	MouseElsewhere
	// MouseWindow は、この State の表示領域の窓の、テキストでない部分（ステータス行、コマンドラインの行）である。
	// ボタンを押しても何もせず、ホイールはこの表示領域を送る（Neovim 0.12.5 と同じ。FR-182）。
	MouseWindow
	// MouseScrollbar は、この State の表示領域の右端のスクロールバー（FR-186）の、つまみか印を描いたセルである（FR-189）。
	// 左のボタンを押すと、つまみならドラッグを始め、印ならその印の行へ移る（FR-210、FR-211）。ホイールはこの表示領域を送る。
	// ボタンをスクロールバーで押した後のドラッグ（Target の drag が true）は、列に依らずスクロールバーの行として解く。
	MouseScrollbar
	// MouseBand は、この State の表示領域の上の端の帯（拡張機能の band/set。FR-237）の、バッファの行に当たる行である（FR-238）。
	// ノーマルモードで左のボタンを押すと、その行（BandLine）へ移る。ほかのモードと、ほかの出来事（ドラッグ、2 回目のクリック、ホイール）は、
	// 帯の下に隠れた本文の位置（Line と Col。MouseText と同じ）として扱う（nvim-treesitter-context と同じ）。
	MouseBand
	// MouseFoldMark は、この State の表示領域の行番号の列に描いた折りたたみの印（FR-466）の上である。Line は閉じた範囲の残る行で、
	// Col は MouseText と同じである。左のボタンを押すと、範囲を 1 段開く（OpenFoldMark）。ホイールはこの表示領域を送る。
	// ほかの位置でボタンを押した後のドラッグ（Target の drag が true）は、印の上でも MouseText になる。
	MouseFoldMark
)

// scrollable は、t の位置のホイールでこの State の表示領域を送るかを返す。
func (t MouseTarget) scrollable() bool {
	switch t.Kind {
	case MouseText, MouseWindow, MouseScrollbar, MouseBand, MouseFoldMark:
		return true
	case MouseNone, MouseElsewhere:
	}
	return false
}

// MouseTarget は、マウスの出来事の位置を、この State のバッファの位置に解いたものである（Mouse.Target）。
type MouseTarget struct {
	Kind MouseKind
	// Line と Col は、Kind が MouseText のときの、バッファの行と表示の列である。列は望みの列（State の want）と同じ数え方で、
	// 行を折り返すときは見た目の行の列（target.Columns）で数える。行末より右と、印の列と行番号の列の上も、その位置の列のまま入れる。
	// 最後の行より下の位置は、最後の行にする（Neovim 0.12.5 と同じ）。
	Line, Col int
	// Over は、ドラッグの間（Target の drag が true）に、位置が表示領域の上（負）か下（正）へはみ出していた行の数である。
	Over int
	// Row は、Kind が MouseScrollbar のときの、位置の表示領域の中の行（0 から数える）である。ドラッグの間は、表示領域の外へ
	// はみ出した行もそのまま数える。ThumbRow は、直前の描画が描いたつまみの最初の行（表示領域の中の行）である。
	Row, ThumbRow int
	// Thumb は、Kind が MouseScrollbar のときに、位置のセルがつまみの上かである。
	Thumb bool
	// Marks は、Kind が MouseScrollbar のときの、位置のセルに描いた印の種類の行（そのセルに割り付けた行の範囲に入るもの）を、
	// 小さい順に並べたものである。印が無ければ空である。描いた印と同じ選び方の種類の行で、書き換えない。
	Marks []int
	// BandLine は、Kind が MouseBand のときの、押した帯の行に当たるバッファの行である。
	BandLine int
}

// Mouse は、マウスの出来事の位置を解く口である（FR-181〜FR-185）。
// 画面の部品の配置は描画の側が持つので、呼び出し側（internal/editor）が State.Mouse に差し込む。
// どの出来事も、いま処理しているマウスのキーの位置を解く。位置はキーの値に含めず、キーと一緒に届く（editcmd の CodeLeftMouse の doc）。
// マクロの再生で記録したマウスのキーを実行するときは、最後に届いたマウスの出来事の位置を解く（Vim と同じ）。
type Mouse interface {
	// Target は、いま処理しているマウスの出来事の位置を解く。drag なら、ボタンを押した部品の中へ寄せて解く（ドラッグの間。Over を入れる）。
	Target(drag bool) MouseTarget
	// Activate は、Target が MouseElsewhere を返した位置でボタンを押したことを、呼び出し側に行わせる
	// （タブの見出しならそのタブへ移り、フォーカスのあるポップアップの外のテキストなら、元のタブへ戻ってその位置へ移る）。
	// 別のバッファへ移したら ErrBufferSwitched を返す。
	Activate() error
	// ScrollbarTop は、直前の描画が描いたスクロールバーのつまみの最初の行を、表示領域の row 行目へ動かすときの、表示領域の中へ
	// 寄せた行 at と、表示領域の最初の行 line を返す（つまみのドラッグ。FR-210）。スクロールバーを描いていなければ ok は false である。
	ScrollbarTop(row int) (at, line int, ok bool)
	// HoldScrollbarThumb は、表示領域の最初の行が line の間、次からの描画がつまみの最初の行を row 行目に描くようにする
	// （ドラッグの間に、つまみをマウスの行に置く。FR-210）。
	HoldScrollbarThumb(row, line int)
	// Wheel は、縦のホイールを回した位置が、呼び出し側が送る先を決める部品（書き足すテキストと入力の行の組。FR-472）の上なら、
	// 送る先の State の ScrollWheelTail を呼び、true を返す。そうでなければ何もせずに false を返す。
	Wheel(down bool) bool
}

// mouseState は、マウスのボタンを押してから離すまでの状態である。
type mouseState struct {
	// anchor は、マウスのボタンを押した位置（ドラッグで選ぶ範囲の始まり）である。ボタンを押していなければ nil である（mouse.go）。
	anchor *buffer.Position
	// dragging は、ボタンを押した後にドラッグで選び始め、まだ離していないことを表す（MouseDragging）。
	dragging bool
	// bar は、スクロールバーのつまみを押してから離すまでの、つまみのドラッグの状態である。押していなければ nil である（mouse.go）。
	bar *mouseBarDrag
}

// HorizontalViewport は、行を折り返さないときに横の位置も動かせる表示領域である（ホイールの横のスクロール。FR-182）。
// State.Viewport がこれを満たさなければ、横のスクロールは何もしない。
type HorizontalViewport interface {
	Viewport
	// Left は、表示領域の左の端に当たる表示の列を返す。
	Left() int
	// Columns は、本文の列数を返す。
	Columns() int
	// SetLeft は、表示領域の左の端の列を left にする。次の描画は、カーソルが余白を残して入っていれば動かさない。
	SetLeft(left int)
}

// mouseActions は、マウスの出来事の操作の ID から、実装への対応である（FR-181〜FR-183）。
// ノーマルモード、ビジュアルモード、インサートモードで同じ ID を使う（internal/input の表で、3 つのモードに同じ行を置く）。
// どれもテキストを変えないので、編集を禁止したバッファでも使え（keepsTextActions）、ドットリピートに記録しない。
// オペレーターの後のマウスの出来事は、表に無いので誤りになる（Neovim の d<LeftMouse> はマウスの位置までを対象にするが、本体は写していない）。
//
// req: FR-181, FR-182, FR-183
var mouseActions = map[string]func(s *State) error{
	"mouse.click":        (*State).mouseClick,
	"mouse.drag":         (*State).mouseDrag,
	"mouse.release":      (*State).mouseRelease,
	"mouse.select-word":  func(s *State) error { return s.mouseSelect(false) },
	"mouse.select-line":  func(s *State) error { return s.mouseSelect(true) },
	"mouse.scroll-down":  func(s *State) error { return s.mouseScroll(true) },
	"mouse.scroll-up":    func(s *State) error { return s.mouseScroll(false) },
	"mouse.scroll-right": func(s *State) error { return s.mouseScrollHorizontal(true) },
	"mouse.scroll-left":  func(s *State) error { return s.mouseScrollHorizontal(false) },
}

// actMouse は、ノーマルモードとビジュアルモードのマウスの出来事の操作である。
func actMouse(id string) actionFunc {
	return func(s *State, _ editcmd.Command) error { return mouseActions[id](s) }
}

// insertMouse は、インサートモードのマウスの出来事の操作である。失敗を結果に入れる（インサートモードの操作は誤りを返さないため）。
func insertMouse(id string) func(*State) {
	return func(s *State) {
		if err := mouseActions[id](s); err != nil {
			s.fail(err)
		}
	}
}

// mouseClick は、<LeftMouse>（mouse.click）である。マウスの位置へカーソルを移す（FR-181）。Neovim 0.12.5 の mouse=a に合わせた。
//
//   - 行末より右の位置は、ノーマルモードとビジュアルモードでは最後の文字、インサートモードでは行末の位置にする
//   - 印の列と行番号の列の上は、その行の本文の左の端の列にする。最後の行より下の "~" の行は、最後の行のその列にする
//   - 望みの列は、押した位置の列にする（行末より右を押した後の j は、押した列へ移る）
//   - ビジュアルモードでは、選択を終えてノーマルモードへ戻ってから移る。インサートモードでは、インサートモードのまま移り、入力を区切る
//   - タブの行のタブの見出しは、そのタブへ移る（Mouse.Activate）
//   - 右端のスクロールバーのつまみは、つまみのドラッグを始め、印はその印の行へ移る（mouseBarPress。FR-210、FR-211）
//   - 上の端の帯の行は、ノーマルモードならその行へ移り（mouseBandJump。FR-238）、ほかのモードでは帯の下の本文の位置へ移る
//   - 折りたたみの印は、カーソルもモードも変えずに、範囲を 1 段開く（OpenFoldMark。FR-466）
//
// 押した位置は、続くドラッグ（mouse.drag）の選択の始まりとして覚える（折りたたみの印とスクロールバーを除く）。
//
// req: FR-181
func (s *State) mouseClick() error {
	s.mouse.anchor, s.mouse.dragging, s.mouse.bar = nil, false, nil
	if s.Mouse == nil {
		return nil
	}
	t := s.Mouse.Target(false)
	switch t.Kind {
	case MouseNone, MouseWindow:
		return nil
	case MouseElsewhere:
		return s.Mouse.Activate()
	case MouseScrollbar:
		s.mouseBarPress(t)
		return nil
	case MouseBand:
		if s.mode == ModeNormal {
			s.mouseBandJump(t.BandLine)
			return nil
		}
		t.Kind = MouseText
	case MouseFoldMark:
		s.OpenFoldMark(t.Line)
		return nil
	case MouseText:
	}
	if s.mode.visual() {
		s.exitVisual()
	}
	s.mouseMove(t)
	at := s.cursor
	s.mouse.anchor = &at
	return nil
}

// OpenFoldMark は、閉じた範囲の残る行 line の、折りたたみの印を押したことである（FR-466）。範囲を、中の範囲は閉じたまま 1 段開く。
//
//   - カーソル、望みの列、モードと、ビジュアルモードの選択の両端は変えず、インサートモードの入力も区切らない。
//     カーソルは隠した行に残らない（settleFold と ShowCursorLine）ので、開いた後にカーソルを移すことも、カーソルの行のほかの範囲を開くことも無い
//   - 行単位の選択は、端にある閉じた範囲の全体に広げて見せている（State.Selection）。その範囲を開くと、za と同じく、選択は残る行だけになる
//   - 押した位置を、続くドラッグの選択の始まりとして覚えない。離すまでに動かしても、何も選ばない
//   - 縦の位置は、次の描画が決め直す（zo と同じ）。カーソルが表示領域の外へ押し出されるときだけ、カーソルが入るまで送る
//
// 描画の後に範囲が開いていれば（キーで開いた、新しい一覧が届いた）、何もしない。
//
// req: FR-466
func (s *State) OpenFoldMark(line int) { s.folds().Open(line, 1) }

// MoveToMouse は、マウスのボタンを押したほかの部品から移ってきたバッファで、カーソルを t の位置（Kind は MouseText）へ移す
// （フォーカスのあるポップアップの外を押して、元のタブへ戻ったとき。internal/editor の mouseLocator.Activate）。
// ビジュアルモードなら選択を終える。押した位置は、続くドラッグの選択の始まりとして覚える。
//
// req: FR-181
func (s *State) MoveToMouse(t MouseTarget) {
	if t.Kind != MouseText {
		return
	}
	if s.mode.visual() {
		s.exitVisual()
	}
	s.mouseMove(t)
	at := s.cursor
	s.mouse.anchor = &at
}

// mousePos は、t の位置に当たるカーソルの位置を、今のモードで返す。インサートモードでは行末の位置にも置く（insertByteAt）。
func (s *State) mousePos(t MouseTarget) buffer.Position {
	l := min(max(t.Line, 0), s.lastLine())
	if s.mode == ModeInsert {
		return pos(l, s.insertByteAt(l, t.Col))
	}
	return s.clampNormal(s.clampPos(pos(l, s.columns().ByteAt(l, s.line(l), t.Col))))
}

// mouseMove は、カーソルを t の位置へ移し、望みの列を t の列にする。インサートモードでは入力を区切る（afterInsertMove）。
func (s *State) mouseMove(t MouseTarget) {
	old := s.cursor
	s.viewMoved = true
	s.cursor = s.mousePos(t)
	s.want = t.Col
	if s.mode == ModeInsert {
		s.afterInsertMove(old)
		return
	}
	if s.mode.visual() {
		s.cursor = s.visualCursor()
	}
	s.followCursor()
}

// mouseDrag は、<LeftDrag>（mouse.drag）である。ボタンを押した位置からマウスの位置までを、文字単位のビジュアルモードで選ぶ（FR-183）。
//
//   - 押した位置から動いたら、ビジュアルモードに入る。インサートモードでは、インサートモードを抜けてから入る
//     （Neovim の "-- (insert) VISUAL --" は本体に無い。docs/vim-differences.md）
//   - 行末より右へ動かすと、その行の改行まで選ぶ（Neovim と同じ。望みの列が行の幅より右なので visualCursor が行末の後に置く）
//   - 表示領域の上（タブの行）か下（ステータス行、コマンドラインの行）へはみ出したら、はみ出した行の数だけ表示領域を送り、
//     表示領域の端の行へ移る（Neovim と同じ）
//   - 選び始めてから離すまでは、上下の余白（scroll.margin）を残さない（MouseDragging。Neovim の mouse_dragging と同じく、
//     表示領域の端の行へドラッグしても表示領域を送らない）
//   - ボタンを押した位置がこのバッファのテキストでなければ（タブの行など）、何もしない
//
// スクロールバーのつまみを押した後のドラッグは、選ばずに表示領域を動かす（mouseBarMove。FR-210）。
//
// req: FR-183
func (s *State) mouseDrag() error {
	if s.Mouse != nil && s.mouse.bar != nil {
		s.mouseBarMove()
		return nil
	}
	if s.Mouse == nil || s.mouse.anchor == nil {
		return nil
	}
	t := s.Mouse.Target(true)
	if t.Kind != MouseText {
		return nil
	}
	if s.mode.visual() {
		s.mouse.dragging = true
	}
	if t.Over != 0 {
		if v, ok := s.scrollView(); ok && v.Smooth {
			line, col := s.dragScrollRows(v, t.Over)
			t.Line, t.Col = line, col+t.Col%max(s.screenWidth(), 1)
		} else if line, ok := s.mouseDragScroll(t.Over); ok {
			t.Line = line
		}
	}
	if !s.mode.visual() {
		if s.mousePos(t) == *s.mouse.anchor {
			return nil // 押した文字の上から動いていない
		}
		anchor := *s.mouse.anchor
		if s.mode == ModeInsert {
			s.finishInsert()
		}
		s.mode = ModeVisual
		s.visual.anchor = s.clampNormal(s.clampPos(anchor))
		s.parser.SetVisual(true)
		s.mouse.dragging = true
	}
	s.mouseMove(t)
	return nil
}

// MouseDragging は、マウスのボタンを押した後にドラッグで選び始め、まだ離していないかを返す（FR-183）。
// その間は、描画もスクロールの数え方も、上下の余白（scroll.margin）を残さない（internal/editor の marginsFor と scrollMargin）。
func (s *State) MouseDragging() bool { return s.mouse.anchor != nil && s.mouse.dragging }

// mouseDragScroll は、ドラッグの位置が表示領域の上（over が負）か下（正）へはみ出した行の数だけ表示領域を送り、
// 送った後の表示領域の端（上へなら最初の行、下へなら最後まで見える最後の行）の行を返す。表示領域が無ければ ok は false である。
func (s *State) mouseDragScroll(over int) (line int, ok bool) {
	v, ok := s.scrollView()
	if !ok {
		return 0, false
	}
	down := over > 0
	v.ScrollRedraw(down, max(over, -over), s.viewCursor(), false)
	s.setView(v, false)
	if !down {
		return s.viewLine(v.Top), true
	}
	bot, _ := v.Botline()
	return s.viewLine(max(bot-1, v.Top)), true
}

// mouseRelease は、<LeftRelease>（mouse.release）である。ドラッグを終える。選択はそのまま残す（Neovim と同じ）。
// つまみの上に描いた印を押して、つまみを動かさずに離したら、その印の行へ移る（mouseBarPress。FR-211）。
//
// req: FR-183, FR-211
func (s *State) mouseRelease() error {
	bar := s.mouse.bar
	s.mouse.anchor, s.mouse.dragging, s.mouse.bar = nil, false, nil
	if bar != nil && !bar.moved && len(bar.marks) > 0 {
		s.mouseMarkJump(bar.marks)
	}
	return nil
}

// mouseBarDrag は、スクロールバーのつまみを押してから離すまでの状態である（mouseState.bar）。
type mouseBarDrag struct {
	// offset は、つまみの最初の行から押した行を引いた行の数である。ドラッグの間、マウスの行とつまみの最初の行の差をこの値に保つ。
	offset int
	// prev は、最後に表示領域の最初の行を決めたときの、表示領域の中へ寄せたつまみの最初の行である（押したときはつまみの最初の行）。
	// moved は、それが押したときから変わったかである（変わらないドラッグでは表示領域を動かさず、印へ移る）。
	prev  int
	moved bool
	// cursorRow と cursorCol は、押したときのカーソルの、表示領域の中の見た目の行と列である。行を折り返さないときの列は、
	// 行の先頭からの表示の列である（縦に送っても横の位置は変わらないため）。
	cursorRow, cursorCol int
	// marks は、つまみの上に描いた印を押したときの、その印の種類の行である（離したときに移る。無ければ空）。
	marks []int
}

// mouseBarPress は、右端のスクロールバーのつまみか印（t。Kind は MouseScrollbar）で左のボタンを押したことである（FR-210、FR-211）。
// nvim-scrollview（コミット ce007c654e6af5f9dc5a8c92ea300e623fface1a の lua/scrollview.lua の handle_mouse）に合わせた。
//
//   - ビジュアルモードなら、選択を終えてノーマルモードへ戻る（nvim-scrollview も、マウスを扱う前にビジュアルモードを抜ける）。
//     インサートモードはインサートモードのままにする
//   - つまみの外の印なら、すぐにその印の行へ移る（mouseMarkJump）
//   - つまみなら、つまみのドラッグを始める。押しただけではカーソルも表示領域も動かさない。つまみの上に描いた印なら、
//     つまみを動かさずに離したときにその印の行へ移る（つまみと印を 1 列に重ねて描くので、どちらも押せるようにする）
//
// req: FR-210, FR-211
func (s *State) mouseBarPress(t MouseTarget) {
	if s.mode.visual() {
		s.exitVisual()
	}
	if !t.Thumb {
		if len(t.Marks) > 0 {
			s.mouseMarkJump(t.Marks)
		}
		return
	}
	v, ok := s.scrollView()
	if !ok {
		return
	}
	d := &mouseBarDrag{offset: t.ThumbRow - t.Row, prev: t.ThumbRow, marks: t.Marks}
	// カーソルの見た目の行の、表示領域の最初の行からの行数。
	d.cursorRow = -v.Skip + s.cursorRow()
	for l := v.Top; l < s.viewCursor(); l++ {
		d.cursorRow += v.Lines.Rows(l)
	}
	d.cursorCol = s.cursorColumn()
	if w := s.screenWidth(); w > 0 {
		d.cursorCol %= w
	}
	s.mouse.bar = d
}

// mouseBarMove は、つまみを押した後のドラッグ（<LeftDrag>）である（FR-210）。nvim-scrollview の handle_mouse に合わせた。
//
//   - つまみの最初の行を、マウスの行に押したときの差（mouseBarDrag.offset）を足した行（表示領域の外なら端の行）へ動かす。
//     表示領域の最初の行は Mouse.ScrollbarTop が決める（0 行目なら最初の行、最後の行ならバッファの最後の行）。
//     つまみは、その行に描かせる（Mouse.HoldScrollbarThumb）
//   - 寄せたつまみの行が前のドラッグ（初めは押したときのつまみの行）から変わらなければ、何もしない（nvim-scrollview の
//     previous_row ~= row。つまみを掴んだまま横へ動かしても、表示領域は動かない）
//   - ドラッグの途中でマウスでないキーを受けたら、ドラッグを終える（State.feed。nvim-scrollview も、マウスでない入力でドラッグを終える）
//   - カーソルは、押したときと同じ表示領域の中の見た目の行と列に置く。その行が最後の行より下なら最後の行にする。上下の余白
//     （scroll.margin）の中になったら、表示領域を動かさずに、余白の外の行へ移す（View.CursorCorrect）。望みの列は置いた列にする。
//     nvim-scrollview は、ドラッグの間はカーソルを最初の行に置き、離したときに押したときの位置へ戻す（H0 と gj と l で動かす）が、
//     本体はドラッグの間から戻した位置に置く（離した後は同じ位置になる）
//   - ジャンプリストには記録しない（nvim-scrollview は keepjumps で動かす）
//   - インサートモードでは、インサートモードのまま、カーソルが動いたときだけ入力を区切る
//
// req: FR-210
func (s *State) mouseBarMove() {
	d := s.mouse.bar
	t := s.Mouse.Target(true)
	if t.Kind != MouseScrollbar {
		return
	}
	at, top, ok := s.Mouse.ScrollbarTop(t.Row + d.offset)
	if !ok || at == d.prev {
		return
	}
	v, ok := s.scrollView()
	if !ok {
		return
	}
	d.prev, d.moved = at, true
	v.Top, v.Skip = s.folds().Index(min(max(top, 0), s.lastLine())), 0
	s.Mouse.HoldScrollbarThumb(at, s.viewLine(v.Top))
	// 押したときのカーソルの見た目の行に当たる、新しい表示領域の行（見えている行の番号）と、その行の中の見た目の行。
	line, k, last := v.Top, max(d.cursorRow, 0), v.Lines.LineCount()-1
	for line < last && k >= v.Lines.Rows(line) {
		k -= v.Lines.Rows(line)
		line++
	}
	k = min(k, v.Lines.Rows(line)-1)
	if c := v.CursorCorrect(line); c != line {
		line, k = c, 0
	}
	col := d.cursorCol
	if w := s.screenWidth(); w > 0 {
		col += k * w
	}
	old := s.cursor
	s.cursor = s.mousePos(MouseTarget{Kind: MouseText, Line: s.viewLine(line), Col: col})
	s.updateWant()
	s.setView(v, true)
	if s.mode == ModeInsert && s.cursor != old {
		s.afterInsertMove(old)
	}
}

// mouseMarkJump は、スクロールバーの印を押したことである（FR-211）。印の種類の行 lines（小さい順）のうち、カーソルの行より後の
// 最初の行へ移り、無ければ最初の行へ回る（nvim-scrollview の handle_mouse の subsequent(props.lines, current, 1, true)）。
// nvim-scrollview はその行へ normal! {行}G で移るので、本体も G と同じく、移る前の位置をジャンプリストに記録し（<C-o> で戻れる）、
// 行の最初の空白でない文字へ移る。インサートモードでは、インサートモードのまま移り、入力を区切る。
// 印の行を隠している閉じた範囲は開く。印は検索の一致や診断の行なので、検索と診断への移動と同じ扱いにした（G では開かない）。
//
// req: FR-211, FR-468
func (s *State) mouseMarkJump(lines []int) {
	if len(lines) == 0 {
		return
	}
	to := lines[0]
	for _, l := range lines {
		if l > s.cursor.Line {
			to = l
			break
		}
	}
	to = min(max(to, 0), s.lastLine())
	old := s.cursor
	s.markJump()
	s.cursor = s.firstNonBlankPos(to)
	if s.mode != ModeInsert {
		s.cursor = s.clampNormal(s.clampPos(s.cursor))
	}
	s.updateWant()
	s.followCursor()
	s.settleFold(true)
	if s.mode == ModeInsert {
		s.afterInsertMove(old)
	}
}

// mouseBandJump は、ノーマルモードで、表示領域の上の端の帯の、バッファの行 line に当たる行を押したことである（FR-238）。
// 移る前の位置をジャンプリストに記録し、line 行の先頭（バイト 0）へ移り、望みの列をその列にする。
// nvim-treesitter-context（コミット 8decd73460d26ef0a0befb745d022dd1fc2c38b8 の lua/treesitter-context.lua の on_key）が、
// ノーマルモードの <LeftMouse> を受けて normal! m' と nvim_win_set_cursor(winid, { line, 0 }) で移り、押下を捨てるのと同じにした。
// 押した位置を、続くドラッグの選択の始まりとしては覚えない（nvim-treesitter-context も押下を捨てる）。
// 拡張機能が示した行を見せるための移動なので、その行の閉じた範囲は開く。
//
// req: FR-238
func (s *State) mouseBandJump(line int) {
	s.markJump()
	s.cursor = s.clampNormal(s.clampPos(pos(min(max(line, 0), s.lastLine()), 0)))
	s.updateWant()
	s.followCursor()
	s.settleFold(true)
}

// mouseSelect は、<2-LeftMouse>（line が false。mouse.select-word）と <3-LeftMouse>（line が true。mouse.select-line）である
// （FR-183）。マウスの位置へ移ってから、単語（iw と同じ範囲。空白の上なら空白の並び）を文字単位の、行を行単位のビジュアルモードで選ぶ。
// 単語を選んだときのカーソルは単語の終わりに、行を選んだときのカーソルは押した位置に置く（Neovim 0.12.5 と同じ）。
// インサートモードでは、インサートモードを抜けてから選ぶ。続くドラッグは、選んだ範囲の始まりから文字単位で広げる
// （Neovim は単語と行の単位で広げる。docs/vim-differences.md）。
// 4 回目のクリック（Neovim の矩形の選択）は、本体に矩形のビジュアルモードが無いので、1 回目と同じ操作（mouse.click）にした。
// 右端のスクロールバーのつまみと印の上では、もう 1 回の 1 回目のクリックとして扱う（mouseBarPress。印をすばやく続けて押して、
// 同じセルの印の行を順に回れるようにする。docs/vim-differences.md）。折りたたみの印の上も、1 回目のクリックとして扱う（FR-466）。
//
// req: FR-183, FR-211
func (s *State) mouseSelect(line bool) error {
	s.mouse.anchor, s.mouse.dragging, s.mouse.bar = nil, false, nil
	if s.Mouse == nil {
		return nil
	}
	t := s.Mouse.Target(false)
	switch t.Kind {
	case MouseNone, MouseWindow:
		return nil
	case MouseScrollbar:
		s.mouseBarPress(t)
		return nil
	case MouseElsewhere:
		return s.Mouse.Activate()
	case MouseFoldMark:
		// 印を押した後の 2 回目からのクリックは、呼び出し側（internal/editor の mouseLocator.Target）が MouseNone にする。
		// ここに来るのは、1 回目のクリックで表示領域が動き、2 回目に印が来たときだけなので、1 回目のクリックとして扱う。
		s.OpenFoldMark(t.Line)
		return nil
	case MouseBand:
		// 帯の上の 2 回目と 3 回目のクリックは、帯の下の本文の位置で選ぶ（nvim-treesitter-context は <LeftMouse> だけを扱い、
		// <2-LeftMouse> は Neovim が帯の下の本文の窓で扱う）。
		t.Kind = MouseText
	case MouseText:
	}
	if s.mode == ModeInsert {
		s.finishInsert()
	}
	if s.mode.visual() {
		s.exitVisual()
	}
	s.mouseMove(t)
	s.parser.SetVisual(true)
	s.visual.anchor, s.visual.head = s.cursor, s.cursor
	if line {
		s.mode = ModeVisualLine
	} else {
		s.mode = ModeVisual
		cmd := editcmd.Command{Count: 1, Target: editcmd.Target{Kind: editcmd.TargetTextObject, Ref: editcmd.Ref{ID: "inner-word"}}}
		if err := s.visualTextObject(cmd); err != nil {
			return err
		}
		s.followCursor()
	}
	at := s.visual.anchor
	s.mouse.anchor = &at
	return nil
}

// mouseScroll は、<ScrollWheelDown>（down が true。mouse.scroll-down）と <ScrollWheelUp>（mouse.scroll-up）である（FR-182）。
// マウスの位置がこのバッファのテキストか、この表示領域のステータス行かコマンドラインの行（MouseWindow。Neovim 0.12.5 と同じ）なら、
// 表示領域を設定の mouse.scrollLines の行だけ送る。送り方は <C-e> と <C-y> と同じで
// （Neovim 0.12.5 の mousescroll=ver:3 の既定と同じく、カーソルが表示領域から出たら、余白を残した端の行へ移す）、
// ビジュアルモードでは選択の端も動き、インサートモードではインサートモードのまま、カーソルが動いたときだけ入力を区切る。
// 0 行の設定と、ほかの部品の位置（タブの行、枠線など）では何もしない。
// 書き足すテキストと入力の行の組の上では、送る先（出力）が、キーを受けたこの State と違うことがあるので、呼び出し側に送らせる（Mouse.Wheel）。
//
// req: FR-182
func (s *State) mouseScroll(down bool) error {
	if s.Mouse == nil || s.Mouse.Wheel(down) || !s.Mouse.Target(false).scrollable() {
		return nil
	}
	return s.scrollWheel(down, s.optionInt(option.MouseScrollLines))
}

// scrollWheel は、この State の表示領域を、ホイールで n 行だけ下（down が true）か上へ送る（mouseScroll の送る部分）。
// マウスの位置は見ない。n が 0 以下なら何もしない。
//
// req: FR-182
func (s *State) scrollWheel(down bool, n int) error {
	if n <= 0 {
		return nil
	}
	old := s.cursor
	if err := actScrollLine(down)(s, editcmd.Command{Count: n, CountGiven: true}); err != nil {
		return err
	}
	if s.mode == ModeInsert && s.cursor != old {
		s.afterInsertMove(old)
	}
	return nil
}

// ScrollWheelTail は、末尾を見続ける表示領域（カーソルが最後の行にある間だけ、書き足しに追従する。FR-272）を、ホイール 1 回の分だけ
// 下（down が true）か上へ送る（FR-472）。送り方はほかのバッファのホイール（scrollWheel）と同じだが、下へは、最後の行が表示領域の
// 一番下の行に見える位置までしか送らない（linesToTail）。既にその位置より下まで送ってあれば、下へのホイールで表示領域を動かさない
// （引き戻さない）。0 行の設定では何もしない。
//
// focused は、キーのフォーカスがこの State にあるかである。フォーカスがあれば、読んでいるカーソルを最後の行へ飛ばさない。
// フォーカスが無ければ、送った後に最後の行が見えているかでカーソルの行を決める。
//
//   - 下へ送って最後の行が見えたら、カーソルを最後の行へ置く（追従を続ける）
//   - 上へ送っても最後の行が見えていれば、最後の行にあったカーソルを最後の行に残す（余白の分だけ上へ動かさない）
//   - 最後の行が見えなくなったら、カーソルは scrollWheel が表示領域の中の行へ動かしている（追従を止める）
//
// 置き直しても表示領域は動かさない。カーソルの列は、望みの列で決める。
//
// req: FR-472
func (s *State) ScrollWheelTail(down, focused bool) error {
	n := s.optionInt(option.MouseScrollLines)
	if n <= 0 {
		return nil
	}
	if v, ok := s.scrollView(); ok && v.Smooth {
		s.scrollWheelTailRows(v, down, focused, n)
		return nil
	}
	atTail := s.cursor.Line >= s.lastLine()
	if down {
		n = s.linesToTail(n)
	}
	if err := s.scrollWheel(down, n); err != nil {
		return err
	}
	if focused || (!down && !atTail) {
		return nil
	}
	if v, ok := s.scrollView(); ok && s.tailShown(&v) {
		s.cursorToLine(s.lastLine())
		s.setView(v, true)
	}
	return nil
}

// linesToTail は、表示領域を下へ何行送ると最後の行が見えるかを、limit までの数で返す。既に見えていれば 0 である。
func (s *State) linesToTail(limit int) int {
	v, ok := s.scrollView()
	if !ok {
		return limit
	}
	n := 0
	for n < limit && !s.tailShown(&v) {
		v.Top, v.Skip = v.Top+1, 0
		n++
	}
	return n
}

// tailShown は、表示領域 v に、最後の行が最後まで見えているかを返す。
// 表示領域より高い最後の行は、最初の行になったときを見えているとする（最後までは見えないので Botline では分からない）。
func (s *State) tailShown(v *scroll.View) bool {
	bot, _ := v.Botline()
	return bot > s.lastLine() || v.Top >= s.lastLine()
}

// NoWrapViewport は、行を折り返すときに、拡張機能が指定した折り返さない塊（noWrap/set。FR-388）の横の位置を動かせる表示領域である
// （塊の行の上の横のホイール。FR-389）。State.Viewport がこれを満たさなければ、行を折り返すときの横のホイールは何もしない。
type NoWrapViewport interface {
	// NoWrapBlock は、行 line が折り返さない塊の行なら、塊の最初の行 start、最後の行の次の行 end、塊の左の端の列 left を、
	// ok を true にして返す。列は行の先頭から数える。
	NoWrapBlock(line int) (start, end, left int, ok bool)
	// SetNoWrapLeft は、行 line を含む塊の左の端の列を left にする。次の描画は、カーソルが塊の行にあり、余白を残して見えていれば動かさない。
	SetNoWrapLeft(line, left int)
	// NoWrapColumns は、塊の行の列を、塊の左の端でなく行の先頭から数える数え方である（State.Columns は塊の左の端から数える）。
	NoWrapColumns() target.Columns
}

// mouseScrollHorizontal は、<ScrollWheelRight>（right が true。mouse.scroll-right）と <ScrollWheelLeft>（mouse.scroll-left）である
// （FR-182）。行を折り返さないときに、マウスの位置がこのバッファのテキストなら、表示領域の左の端を設定の mouse.scrollColumns の列だけ送る。
// Neovim 0.12.5 の mousescroll=hor:6 に合わせた（scrollColumns）。
// 縦のホイールと同じく、ステータス行とコマンドラインの行の上でも送る。
//
// 行を折り返すときは、マウスの位置が折り返さない塊（FR-388）の行のテキストなら、その塊の左の端だけを同じ規則で送る（FR-389。noWrapScroll）。
// 塊の外の位置では、今までどおり何もしない。
// 0 列の設定、ほかの部品の位置、横の位置を持たない表示領域では何もしない。
//
// req: FR-182, FR-389
func (s *State) mouseScrollHorizontal(right bool) error {
	n := s.optionInt(option.MouseScrollColumns)
	if s.Mouse == nil || n <= 0 {
		return nil
	}
	t := s.Mouse.Target(false)
	if !t.scrollable() {
		return nil
	}
	if s.screenWidth() > 0 {
		h, ok := s.noWrapScroll(t)
		if !ok {
			return nil
		}
		return s.scrollColumns(h, right, n)
	}
	hv, ok := s.Viewport.(HorizontalViewport)
	if !ok {
		return nil
	}
	top := min(max(hv.Top(), 0), s.lastLine())
	h := hscroll{
		left: hv.Left(), width: hv.Columns(), first: top,
		last: min(s.viewLine(s.folds().Index(top)+max(hv.Rows(), 1)-1), s.lastLine()),
		cols: s.columns(), set: hv.SetLeft, cursorIn: true,
	}
	return s.scrollColumns(h, right, n)
}

// hscroll は、横のホイールで送る横の位置と、送る規則に使う値である（scrollColumns）。
type hscroll struct {
	// left は今の左の端の列、width は本文の列数である。
	left, width int
	// first と last は、最も長い行を探す行の範囲（両端を含む）である。
	first, last int
	// cols は、行の先頭から数える列の数え方である。
	cols target.Columns
	// set は、左の端の列を変える。
	set func(left int)
	// cursorIn は、カーソルの行がこの横の位置で描かれる（カーソルを表示領域の中へ移す）かである。
	cursorIn bool
	// relative は、望みの列（State.Columns）が、行の先頭でなく左の端から数える列であることを表す（折り返さない塊）。
	relative bool
}

// noWrapScroll は、行を折り返すときに、マウスの位置 t が折り返さない塊の行のテキストなら、その塊を送る hscroll を返す（FR-389）。
// 最も長い行は、塊の行のうちから探す。カーソルが塊の外にあれば、カーソルは動かさない（塊の位置は、カーソルが塊の行に入るまで保たれる）。
func (s *State) noWrapScroll(t MouseTarget) (hscroll, bool) {
	nv, ok := s.Viewport.(NoWrapViewport)
	if !ok || t.Kind != MouseText {
		return hscroll{}, false
	}
	start, end, left, ok := nv.NoWrapBlock(t.Line)
	if !ok {
		return hscroll{}, false
	}
	line := t.Line
	return hscroll{
		left: left, width: s.screenWidth(), first: start, last: min(end-1, s.lastLine()), cols: nv.NoWrapColumns(),
		set:      func(l int) { nv.SetNoWrapLeft(line, l) },
		cursorIn: s.cursor.Line >= start && s.cursor.Line < end, relative: true,
	}, true
}

// scrollColumns は、h の横の位置を n 列だけ右（right が true）か左へ送る（FR-182、FR-389）。Neovim 0.12.5 の mousescroll=hor:6 に合わせた。
//
//   - 左の端は、h の行のうち最も長い行の、最後の列（幅から 1 を引いた列）より右へ送らない
//   - 送った後の左の端がカーソルの行の幅より右なら、カーソルを h の行のうち最も長い行の先頭へ移す
//   - カーソルが左右の余白（scroll.sideMargin）を残した範囲から出たら、範囲の端の列へ移し、望みの列をその列にする
//
// カーソルの行が h の位置で描かれないとき（h.cursorIn が偽）は、位置だけを送る。
//
// req: FR-182, FR-389
func (s *State) scrollColumns(h hscroll, right bool, n int) error {
	w, cols := h.width, h.cols
	if w <= 0 {
		return nil
	}
	width := func(l int) int {
		line := s.line(l)
		return cols.Column(l, line, len(line))
	}
	longest, widest := s.cursor.Line, 0
	for l := h.first; l <= h.last; l = s.folds().Next(l) {
		// 閉じた範囲の行は、横の位置によらず行の先頭から描くので、長さを見ない（FR-465）。
		if _, ok := s.folds().ClosedAt(l); ok {
			continue
		}
		if lw := width(l); lw > widest {
			longest, widest = l, lw
		}
	}
	next := h.left - n
	if right {
		next = h.left + n
	}
	next = min(max(next, 0), max(widest-1, 0))
	if next == h.left {
		return nil
	}
	// 望みの列を決める（updateWant）前に送る。折り返さない塊の望みの列は、送った後の左の端から数えるためである。
	h.set(next)
	if !h.cursorIn {
		return nil
	}
	old := s.cursor
	if next > width(s.cursor.Line) {
		s.cursor = pos(longest, 0)
	}
	siso := min(s.optionInt(option.ScrollSideMargin), (w-1)/2)
	lo, hi := next+siso, next+w-1-siso
	cl := s.cursor.Line
	line := s.line(cl)
	want := -1
	if line != "" {
		start, end := charColumns(cols, cl, line, s.cursor.Byte)
		switch {
		case start < lo:
			// Neovim の set_leftcol と同じく、左の端に掛かる文字（全角文字、タブ）は、その次の文字にする。
			b := cols.ByteAt(cl, line, lo)
			if st, _ := charColumns(cols, cl, line, b); st < next && b < lastCharStart(line) {
				b = nextChar(line, b)
			}
			s.cursor.Byte, want = b, lo
		case end > hi:
			// 右の端に掛かる文字は、その前の文字にする。
			b := cols.ByteAt(cl, line, hi)
			if _, e := charColumns(cols, cl, line, b); e > next+w-1 && b > 0 {
				b = prevChar(line, b)
			}
			s.cursor.Byte, want = b, hi
		}
	}
	if s.mode == ModeInsert {
		s.cursor = s.clampPos(s.cursor)
	} else {
		s.cursor = s.clampNormal(s.clampPos(s.cursor))
	}
	if s.cursor != old {
		switch {
		case want >= 0 && h.relative:
			s.want = want - next
		case want >= 0:
			s.want = want
		default:
			s.updateWant()
		}
		if s.mode.visual() {
			s.cursor = s.visualCursor()
		}
		s.followCursor()
	}
	if s.mode == ModeInsert && s.cursor != old {
		s.afterInsertMove(old)
	}
	return nil
}

// optionInt は、エディタ全体の整数の設定 name の今の値を返す。設定の口が無ければ（テスト）表の既定値である。
func (s *State) optionInt(name string) int {
	d, ok := option.Lookup(name)
	if !ok {
		return 0
	}
	if s.Ex.Options == nil {
		return d.Default.Int()
	}
	return s.Ex.Options.Get(d).Int()
}

// charColumns は、n 行目（テキスト line）の b の文字が占める最初と最後の表示の列を返す（タブと全角文字は複数の列を占める）。
// 望みの列の数え方（target.Columns）は、文字が占める列を返さないので、ByteAt で前後の列を引いて求める。
// 文字の前に inline の仮想テキストがあれば、その列も文字が占める列に入る（ByteAt が仮想テキストの列をその後の文字として引くため）。
// 使うのは横のホイールでカーソルを表示領域の中へ移す判定だけで、仮想テキストの分だけ早く次の文字へ移すことになるが、カーソルが表示領域の
// 外に出ることは無いので、口を足さずにこの数え方のままにした。
func charColumns(cols target.Columns, n int, line string, b int) (start, end int) {
	width := cols.Column(n, line, len(line))
	c := min(cols.Column(n, line, b), max(width-1, 0))
	start, end = c, c
	for start > 0 && cols.ByteAt(n, line, start-1) == b {
		start--
	}
	for end+1 < width && cols.ByteAt(n, line, end+1) == b {
		end++
	}
	return start, end
}
