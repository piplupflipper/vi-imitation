package editor

import (
	"cmp"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/internal/buffer"
	"github.com/piplupflipper/vi-imitation/internal/command"
	"github.com/piplupflipper/vi-imitation/internal/command/ex"
	"github.com/piplupflipper/vi-imitation/internal/ui"
)

// タブの切り替え（:ls、:b、:bn、:bp、<C-^>、<Tab>、<S-Tab>）とジャンプリスト（<C-o>、<C-i>）。
//
// # タブ
//
// 段階 3 では、開いたバッファはどれかの client のタブになり（tabs.go）、隠れたバッファを持たない（FR-64）。
// 拡張機能へは、開いたときの buffer/open と閉じたときの buffer/close を送り、タブの切り替えでは送らない。
// タブを移る操作（:b、:bn、:bp、<C-^>、<Tab>、<S-Tab>、別のタブへの <C-o>）は、未保存の変更があっても断らない
// （離れたタブも画面のタブの行に残るため。基本設計 4.4 の「client ごとのタブとバッファ」）。"!" を付けても同じである。
// 移る先が別の client のタブなら、移らずにその client のペインへフォーカスを移す（FR-63。focusOwner）。
// 移る先がどのタブでもないバッファなら、そのバッファを新しいタブにする。
//
// # ジャンプリスト
//
// ジャンプリストは Vim のウィンドウごとのものに当たり、client ごとに 1 つ持つ（viewFields。基本設計 4.4 の「client ごとのジャンプリスト」。仮）。
// 項目はバッファの番号と位置で、上限は Vim と同じ 100 件である。
// 規則は Vim 9.1（'jumpoptions' が空）に合わせ、手元の Vim 9.1 で getjumplist() を読んで確かめた。
//
//   - ジャンプ（性質 editcmd.Traits.Jumps のモーション、:s、:g、:d、バッファの切り替え、拡張機能の editor/open による移動）の前の位置を末尾に足し、
//     指す位置（jumpIdx）を末尾の次にする。<C-o> で戻った途中からジャンプしても、後ろの項目は消さずに末尾に足す
//   - 同じバッファの同じ行の項目は、新しいものだけを残す（<C-o> と <C-i> の前に整理する。Vim の cleanup_jumplist）
//   - 末尾の次を指しているときの <C-o> は、現在の位置を末尾に足してから戻る。足す前に、末尾の項目が現在の行と同じなら消す
//   - 行の挿入と削除に合わせて行をずらし、消した行の中の項目は消した範囲の最初の行へ寄せる（Vim の mark_adjust）。列は動かさない
type jumpEntry struct {
	buf ext.BufferID
	pos buffer.Position
}

// maxJumps は、ジャンプリストの項目の上限である（Vim の JUMPLISTSIZE と同じ）。
const maxJumps = 100

// 画面に出す誤り（Vim のエラー番号を先頭に付ける）。
var (
	errNoAlternate     = errors.New("E23: 裏バッファがありません")
	errInvalidMarkLine = errors.New("E19: マークの行番号が正しくありません")
)

// markJumpAt は、bs の位置 p をジャンプリストの末尾に足す（Vim の setpcmark）。
// 先に、bs の State が処理中の操作で適用した変更を、ずらす対象として取り込む（commitChange）。
// 記録した位置は、それより後の変更でずらす。
func (e *Editor) markJumpAt(bs *bufView, p buffer.Position) {
	e.syncChanges(bs.bufferState, bs.state.PendingChanges())
	e.jumps = append(e.jumps, jumpEntry{buf: bs.id, pos: p})
	if n := len(e.jumps); n > maxJumps {
		e.jumps = append([]jumpEntry(nil), e.jumps[n-maxJumps:]...)
	}
	e.jumpIdx = len(e.jumps)
}

// cleanupJumps は、同じバッファの同じ行の項目を、新しいものだけを残して消し、指す位置を同じ項目に保つ（Vim 9.1 の cleanup_jumplist）。
func (v *viewFields) cleanupJumps() {
	to := 0
	n := len(v.jumps)
	for from := range n {
		if v.jumpIdx == from {
			v.jumpIdx = to
		}
		dup := false
		for _, later := range v.jumps[from+1:] {
			if later.buf == v.jumps[from].buf && later.pos.Line == v.jumps[from].pos.Line {
				dup = true
				break
			}
		}
		if !dup {
			v.jumps[to] = v.jumps[from]
			to++
		}
	}
	if v.jumpIdx == n {
		v.jumpIdx = to
	}
	v.jumps = v.jumps[:to]
}

// jumpListText は、:jumps の一覧を、Vim 9.1 と同じ形の行を改行でつないで返す。先に整理する（cleanupJumps）。
//
//	 jump line  col file/text
//	   2     1    0 package main
//	   1     7    6 util.go
//	>
//
// 番号は指す位置からの距離、行は 1 始まり、列は 0 始まりのバイト位置である。
// カーソルのあるバッファの項目にはその行の先頭の空白を除いたテキストを、他のバッファの項目にはバッファの名前を出す。
// 指す位置の項目の先頭に ">" を付け、末尾の次を指していれば最後に ">" だけの行を置く。
func (e *Editor) jumpListText() string {
	e.cleanupJumps()
	lines := []string{" jump line  col file/text"}
	for i, j := range e.jumps {
		mark := ' '
		if i == e.jumpIdx {
			mark = '>'
		}
		bs := e.findBuffer(j.buf)
		text := ""
		switch {
		case bs == nil:
		case bs == e.cur.bufferState && j.pos.Line < bs.buf.LineCount():
			text = strings.TrimLeft(bs.buf.Line(j.pos.Line), " \t")
		default:
			text = e.bufferName(bs)
		}
		dist := i - e.jumpIdx
		if dist < 0 {
			dist = -dist
		}
		lines = append(lines, fmt.Sprintf("%c %2d %5d %4d %s", mark, dist, j.pos.Line+1, j.pos.Byte, text))
	}
	if e.jumpIdx == len(e.jumps) {
		lines = append(lines, ">")
	}
	return strings.Join(lines, "\n")
}

// shiftJumps は、すべての client のジャンプリストの、バッファ bs の項目の行を、変更 ch に合わせてずらす（Vim の mark_adjust）。
func (e *Editor) shiftJumps(bs *bufferState, ch buffer.Change) {
	for _, c := range e.clients {
		v := e.viewOf(c)
		for i := range v.jumps {
			if v.jumps[i].buf != bs.id {
				continue
			}
			for _, ed := range ch.Edits {
				v.jumps[i].pos = shiftMarkLine(v.jumps[i].pos, ed)
			}
		}
	}
}

// shiftMarkLine は、印の位置 p を編集 ed の後のテキストの位置へずらす。Vim の印と同じく行だけを動かし、列はそのまま残す。
//
//   - 編集より前の行は動かさない。1 行の中の編集（改行を含まない置き換え）でも動かさない
//   - 消した範囲の中の位置は、消した最初の行へ寄せる（Vim の one_adjust_nodel）。範囲が行の途中（前の行の行末）から始まり、
//     位置が範囲の始まりより後の行にあれば、始まりの次の行を最初の行とする。最後の行まで消した dG では、
//     その行はもう無いが、Vim と同じく行を残す。その項目へ移ると、Vim 9.1 と同じく E19 で移らない（jumpBy）
//   - 範囲の終わりより後ろの位置は、増減した行数だけ動かす。範囲の終わりと同じ行で、終わりより後ろにあれば、
//     その行の残りが移った先の行と列へ動かす（行の結合と分割）
func shiftMarkLine(p buffer.Position, ed buffer.Edit) buffer.Position {
	s, end := ed.Range.Start, ed.Range.End
	nl := strings.Count(ed.Text, "\n")
	switch {
	case p.Line < s.Line:
		return p
	case s.Line == end.Line && nl == 0:
		return p
	case p.Less(end):
		if p.Line > s.Line && s.Byte > 0 {
			return buffer.Position{Line: s.Line + 1, Byte: p.Byte}
		}
		return buffer.Position{Line: s.Line, Byte: p.Byte}
	case p.Line > end.Line || end.Byte == 0:
		return buffer.Position{Line: p.Line + s.Line + nl - end.Line, Byte: p.Byte}
	}
	return shiftPos(p, ed)
}

// navigator は、command.Navigator の実装である。バッファごとに 1 つ持ち、そのバッファの State へ渡す。
type navigator struct {
	e  *Editor
	bs *bufView
	// st は、この navigator を渡した State である。:e が bs の State を作り直した（replaceBuffer）かを、bs.state と比べて知る。
	st *command.State
}

// MarkJump は、command.Navigator.MarkJump である。
func (n navigator) MarkJump(from buffer.Position) { n.e.markJumpAt(n.bs, from) }

// Navigate は、command.Navigator.Navigate である。<C-o>、<C-i>、<C-^>、<Tab>、<S-Tab> を行う。
func (n navigator) Navigate(a ex.Action, cursor buffer.Position) (buffer.Position, bool, error) {
	e := n.e
	switch {
	case a.Kind == ex.ActionJump:
		return e.jumpBy(n.bs, cursor, a.Count)
	case a.Kind == ex.ActionDiff:
		return e.diffNavigate(n.bs, a, cursor)
	case a.Kind == ex.ActionPopup:
		if _, err := e.floatAction(n.bs, a); err != nil {
			return buffer.Position{}, false, err
		}
		if e.cur != n.bs {
			return buffer.Position{}, false, command.ErrBufferSwitched
		}
		return buffer.Position{}, false, nil
	case a.Kind == ex.ActionBuffer && (a.Buffer == ex.BufferAlternate || a.Buffer == ex.BufferNext || a.Buffer == ex.BufferPrev):
		if _, err := e.bufferAction(n.bs, a); err != nil {
			return buffer.Position{}, false, err
		}
		if e.cur != n.bs {
			return buffer.Position{}, false, command.ErrBufferSwitched
		}
		return buffer.Position{}, false, nil
	}
	return buffer.Position{}, false, fmt.Errorf("内部の誤り: 移動として渡せない動作 %d", a.Kind)
}

// RunActions は、command.Navigator.RunActions である。マクロの再生の途中の Ex コマンドの動作（:w、:e、:b など）を、その場で行う（#172）。
//
// 動作の前に、再生でまだ知らせていない変更を exthost へ送る（:w が書き出す内容と、移る前のバッファの複製を揃える）。
// :w が外での変更を見つけたら、再生の外と同じく書き込むかを問い（askWrite）、再生はそこで止める。
// Vim 9.1 も問いでは利用者の答えを待つが、y か n の答えの後にマクロの残りを続ける。ここでは、答えの後に行の残り（:w|q の q）だけを続け、
// マクロの残りのキーは捨てる（#174）。
//
// 動作が、残りを続けない形で済んだ（lineStop）ら、lineStoppedError を返し、行の残りとマクロの残りのキーを止める。残りのキーも、利用者が手で打てば、
// 頼んだ先の client かシェルに入り、このバッファには届かないためである。
//
// 起動したときの名前の無い空のバッファで :e すると、bufferState と bufView は同じまま buf と state を作り直す（replaceBuffer）。
// このときも、呼んだ State は捨てた State なので ErrBufferSwitched を返し、再生の残りを作り直した State で続ける。
// 続けるバッファは、動作の結果（outcome の next）から決め、ErrBufferSwitched を表す switchedError で返す。
func (n navigator) RunActions(acts []ex.Action, line *command.ExLine) (err error) {
	e, bs := n.e, n.bs
	e.syncChanges(bs.bufferState, n.st.PendingChanges())
	// 動作は、再生したキーで実行したコマンドのものである。移る理由をキーからの実行にする（switchTo。FR-154）。
	e.keyActions++
	defer func() { e.keyActions-- }()
	next := bs
	defer func() {
		replaced := bs.state != n.st
		if replaced {
			bs.replacedInReplay = true
		}
		if err == nil && (replaced || next != bs) {
			err = &switchedError{to: next}
		}
	}()
	for i := 0; i < len(acts); i++ {
		var out outcome
		var err error
		acts, out, err = e.runAction(bs, acts, i, line)
		a := acts[i]
		if errors.Is(err, errChangedOnDisk) {
			e.askWrite(bs, a, acts[i+1:], line)
			return fmt.Errorf("%w: replay stopped at a write prompt", command.ErrFailed)
		}
		var pe *permissionError
		if errors.As(err, &pe) {
			// 権限を上げて書くかを問う（FR-79）。問いの答えを待つので、再生はここで止める（:w の上書きの問いと同じ）。
			e.askElevate(bs, a, acts[i+1:], pe, line)
			return fmt.Errorf("%w: replay stopped at an elevate prompt", command.ErrFailed)
		}
		if err != nil {
			return err
		}
		if e.quit {
			// 最後のタブを閉じた client は終わるので、再生の残りは捨てる。
			return fmt.Errorf("%w: replay stopped because the client quit", command.ErrFailed)
		}
		if s := lineStop(out, acts[i+1:], line); s != nil {
			return s // 行とマクロの残りを実行しなかったことは、handleResult が知らせる
		}
		if out.next != nil {
			next = out.next
		}
	}
	return nil
}

// jumpBy は、ジャンプリストを count だけ進める（負なら戻る）。bs はカーソルのあるバッファ、cursor はそのカーソルである（Vim 9.1 の movemark）。
// 移る先が bs の中なら、その位置と true を返す。別のバッファなら、切り替えてカーソルを置き、command.ErrBufferSwitched を返す。
// 移る先が無ければ command.ErrFailed を包んだエラーを返す（Vim と同じくビープだけで、メッセージは出さない）。
// 移る先が別の client のタブなら、その client のペインへフォーカスを移し、その client のカーソルを項目の位置へ動かす（仮。focusOwner）。
// 項目が最後の行より後ろを指していれば E19 を返す。
//
// ジャンプリストは要件定義の FR のどれにも当たらないので、req: の注釈は付けない（#142 の PR #150 のレビュー）。
func (e *Editor) jumpBy(bs *bufView, cursor buffer.Position, count int) (buffer.Position, bool, error) {
	e.syncChanges(bs.bufferState, bs.state.PendingChanges())
	e.cleanupJumps()
	if n := len(e.jumps); n > 0 && e.jumpIdx == n && e.jumps[n-1].buf == bs.id && e.jumps[n-1].pos.Line == cursor.Line {
		// 末尾の次を指していて、末尾の項目が現在の行なら、その項目を消す（G<C-o> の後の 3<C-o> などで Vim 9.1 と同じ結果になる）。
		e.jumps = e.jumps[:n-1]
		e.jumpIdx--
	}
	fail := fmt.Errorf("%w: jump list has no entry %+d from %d", command.ErrFailed, count, e.jumpIdx)
	if len(e.jumps) == 0 || e.jumpIdx+count < 0 || e.jumpIdx+count >= len(e.jumps) {
		return buffer.Position{}, false, fail
	}
	if e.jumpIdx == len(e.jumps) {
		// 最初の <C-o> は、戻ってこられるように現在の位置を足してから、足した項目を飛ばして戻る。
		e.markJumpAt(bs, cursor)
		e.jumpIdx--
		if e.jumpIdx+count < 0 {
			return buffer.Position{}, false, fail
		}
	}
	e.jumpIdx += count
	j := e.jumps[e.jumpIdx]
	target := e.findBuffer(j.buf)
	if target == nil {
		return buffer.Position{}, false, fail
	}
	if j.pos.Line >= target.buf.LineCount() {
		// 最後の行より後ろを指す項目（dG で消した行の中の項目）へは移らない。指す位置はその項目のままにする（Vim 9.1 と同じ）。
		return buffer.Position{}, false, errInvalidMarkLine
	}
	if target == bs.bufferState {
		return j.pos, true, nil
	}
	if target.inTab() && target.tabOwner() != e.view {
		// その client が入力の途中なら、タブもカーソルも替えない（focusOwner）。
		if e.focusOwner(target.view) {
			target.jumpTo(j.pos)
		}
		return buffer.Position{}, false, nil
	}
	if !target.inTab() {
		e.addTab(target)
	}
	e.alt = bs
	e.switchTo(target.view)
	target.jumpTo(j.pos)
	return buffer.Position{}, false, command.ErrBufferSwitched
}

// enter は、カーソルのあるタブを bs にする。別のタブから移るときは、移る前の位置をジャンプリストに足し、
// 移る前のタブを裏のタブ（<C-^> の移り先）にする。
// bs が別の client のタブなら、移らずにその client のペインへフォーカスを移す（FR-63。focusOwner）。
// このときだけ、別の所へ頼んだことを表す結果（stopHandedOff）を返す。ほかのときは、移らずに済んだときも、bs の表示を outcome の next に
// 入れて返す。
// bs がどのタブでもなければ、読み込んでいる client の新しいタブにする（FR-113）。表示が無ければ作る（addTab）ので、stopHandedOff でない
// 結果を返した後は、bs に表示がある。
//
// req: FR-62, FR-113
func (e *Editor) enter(bs *bufferState) outcome {
	if e.cur.bufferOrNil() == bs {
		return movedTo(e.cur)
	}
	if e.activePane.part != nil && e.float == e.activePane.part {
		// ペインの部品の中で打ったコマンドで移る（:e など）。ペインは閉じずに元の client のタブへ戻ってから移る（component.go）。
		e.leavePane()
		if e.cur.bufferOrNil() == bs {
			return movedTo(e.cur)
		}
	}
	if f := e.float; f != nil && f.focused {
		// フォーカスのあるポップアップから別のタブへ移るときは、ポップアップを閉じてから移る（popup.go）。
		f.landed = true
		e.closeFloat(true)
		if e.cur.bufferOrNil() == bs {
			return movedTo(e.cur)
		}
	}
	if bs.inTab() && bs.tabOwner() != e.view {
		e.focusOwner(bs.view)
		where := ownerName(bs) + " のタブ"
		if bs.tabOwner().suspendID != 0 {
			where += "（fg で戻れます）" // suspendedNote を、知らせに収まる長さにしたものである（FR-455）
		}
		return handedOff(e.bufferName(bs), " は "+where+"なので")
	}
	if !bs.inTab() {
		e.addTab(bs)
	}
	if e.cur != nil {
		e.markJumpAt(e.cur, e.cur.state.Cursor())
		e.alt = e.cur
	}
	e.switchTo(bs.view)
	return movedTo(bs.view)
}

// gotoBuffer は、from（カーソルのあるタブ）から target へ移る（:b、:bn、:bp、<C-^>、<Tab>）。target が from なら何もしない。
// 段階 3 では隠れたバッファが無いので、未保存の変更があっても移る（基本設計 4.4 の「client ごとのタブとバッファ」）。
// 返す値は、enter のものである。
//
// req: FR-08, FR-98
func (e *Editor) gotoBuffer(from *bufView, target *bufferState) outcome {
	if target == from.bufferState {
		return outcome{}
	}
	return e.enter(target)
}

// alternate は、<C-^> の移り先を返す。n が 0 より大きければ番号 n のバッファ、そうでなければ裏のバッファである。
func (e *Editor) alternate(n int) (*bufferState, error) {
	if n > 0 {
		bs := e.findBuffer(ext.BufferID(n))
		if bs == nil {
			return nil, fmt.Errorf("E92: バッファ %d が見つかりません", n)
		}
		return bs, nil
	}
	if e.alt == nil || e.findBuffer(e.alt.id) != e.alt.bufferState {
		return nil, errNoAlternate
	}
	return e.alt.bufferState, nil
}

// bufferAction は、:ls、:b、:bn、:bp を行う。
//
// req: FR-08
func (e *Editor) bufferAction(bs *bufView, a ex.Action) (outcome, error) {
	switch a.Buffer {
	case ex.BufferList:
		e.message = infoMessage(e.bufferList())
		return outcome{}, nil
	case ex.BufferGo:
		target, err := e.bufferArg(a)
		if err != nil || target == nil {
			return outcome{}, err
		}
		return e.gotoBuffer(bs, target), nil
	case ex.BufferNext, ex.BufferPrev:
		// req: FR-98
		step := a.Count
		if a.Buffer == ex.BufferPrev {
			step = -step
		}
		if next := e.nextTab(bs, step); next != nil {
			return e.gotoBuffer(bs, next.bufferState), nil
		}
		return outcome{}, nil
	case ex.BufferAlternate:
		target, err := e.alternate(a.Count)
		if err != nil {
			return outcome{}, err
		}
		return e.gotoBuffer(bs, target), nil
	}
	return outcome{}, fmt.Errorf("未知のバッファの操作 %d", a.Buffer)
}

// bufferArg は、:b と :bd の引数（ex.Action の Count の番号か Text の名前）に当たるバッファを返す。
// nil を返すのは、引数が無いときだけである。番号のバッファが無ければ E86 を、名前のバッファが無ければ E94 を返す。
// 返すバッファには、表示が無いことがある。表示を返さないのは、表示の無いバッファを指した :bd! 3 が、引数の無い :bd! として、
// カーソルのあるバッファを変更ごと閉じないようにするためである。
func (e *Editor) bufferArg(a ex.Action) (*bufferState, error) {
	switch {
	case a.Count > 0:
		target := e.findBuffer(ext.BufferID(a.Count))
		if target == nil {
			return nil, fmt.Errorf("E86: バッファ %d はありません", a.Count)
		}
		return target, nil
	case a.Text != "":
		return e.bufferByName(a.Text)
	}
	return nil, nil
}

// deleteBuffer は、:bd を行う。引数のバッファ（無ければ bs）のタブとバッファを閉じ、拡張機能へ buffer/close を送り、
// 一覧とジャンプリストから除く（closeBufferState）。
// "!" が無く、閉じるバッファに未保存の変更があれば E89 で閉じない（Vim 9.1 と同じ）。"!" があれば変更を捨てる。
// カーソルのあるタブを閉じるときは、裏のタブ、無ければ右の（無ければ左の）タブへ移る。
// 最後のタブを閉じたら、その client を終える（FR-114。基本設計 4.4 の「client ごとのタブとバッファ」）。
// 別の client のタブは閉じない。
// ペインの部品の中で打ったときは、ペインを出て元の client の画面に戻してから閉じ、ペインが残っていれば戻る（leavePaneToClose、returnToPane）。
//
// Vim の :bd は、バッファを一覧から外すだけで番号とジャンプリストの項目を残すが、ここでは閉じたバッファを持たないので、
// その項目もジャンプリストから消す。
//
// カーソルが bs にあれば、閉じた後にカーソルのあるバッファを outcome の next に入れて返す。
//
// req: FR-08, FR-16, FR-64
func (e *Editor) deleteBuffer(bs *bufView, a ex.Action) (outcome, error) {
	target, err := e.bufferArg(a)
	if err != nil {
		return outcome{}, err
	}
	if target == nil {
		target = bs.bufferState
	}
	if target.inTab() && target.tabOwner() != e.view {
		return outcome{}, fmt.Errorf("バッファ %d は %s のタブなので、閉じません", target.id, ownerName(target))
	}
	if !a.Force && target.buf.Modified() {
		return outcome{}, fmt.Errorf("E89: バッファ %d の変更は保存されていません (! を付けると破棄します)", target.id)
	}
	here := e.cur == bs
	p := e.leavePaneToClose()
	e.closeBufferState(target)
	if p != nil {
		e.returnToPane(p)
	}
	if here {
		return movedTo(e.cur), nil
	}
	return outcome{}, nil
}

// bufferByName は、:b の名前の引数に当たるバッファを返す（Vim の buflist_findpat を簡単にしたもの）。
// 次の順に探し、ある段で 1 つに決まればそれを、2 つ以上なら E93 を返す。どの段にも無ければ E94 を返す。
//
//  1. 一覧に出す名前（bufferName）か絶対パスが、引数と一致する
//  2. 一覧に出す名前か、ファイル名（パスの最後の要素）が、引数で始まる
//  3. 一覧に出す名前が、引数を含む
//
// Vim と違い、引数をパターン（* や ? のワイルドカード）としては読まない。
func (e *Editor) bufferByName(name string) (*bufferState, error) {
	abs := e.absPath(name)
	levels := []func(bs *bufferState, shown string) bool{
		func(bs *bufferState, shown string) bool { return shown == name || (bs.path != "" && bs.path == abs) },
		func(bs *bufferState, shown string) bool {
			return strings.HasPrefix(shown, name) || (bs.path != "" && strings.HasPrefix(filepath.Base(bs.path), name))
		},
		func(_ *bufferState, shown string) bool { return strings.Contains(shown, name) },
	}
	for _, match := range levels {
		var found []*bufferState
		for _, bs := range e.bufs {
			if match(bs, e.bufferName(bs)) {
				found = append(found, bs)
			}
		}
		switch len(found) {
		case 0:
			continue
		case 1:
			return found[0], nil
		}
		return nil, fmt.Errorf("E93: %s に一致するバッファが複数あります", name)
	}
	return nil, fmt.Errorf("E94: %s に一致するバッファがありません", name)
}

// bufferName は、:ls に出すバッファの名前を、読み込んでいる client に出す形で返す（nameFrom）。
func (e *Editor) bufferName(bs *bufferState) string { return bs.nameFrom(e.workDir()) }

// bufferName は、:ls に出すバッファの名前を、対象の client に出す形で返す（nameFrom）。
func (e session) bufferName(bs *bufferState) string { return bs.nameFrom(e.workDir()) }

// nameFrom は、:ls に出すバッファの名前を返す。作業ディレクトリ workDir の下のファイルは workDir からの相対パス、
// それ以外は絶対パス、名前の無いバッファは "[No Name]" である（Vim と同じく、ホームディレクトリを ~ にはしない点だけが違う）。
func (bs *bufferState) nameFrom(workDir string) string {
	if bs.path == "" {
		return cmp.Or(bs.title, "[No Name]")
	}
	if rel, err := filepath.Rel(workDir, bs.path); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return rel
	}
	return bs.path
}

// bufferList は、:ls の一覧を、Vim 9.1 と同じ形の行を改行でつないで返す。server のすべてのバッファを出す。
//
//	1 %a   "a.txt"                        line 5
//	2 #h + "b.txt"                        line 1
//	3  a   "c.txt"                        line 1 [client 2]
//
// 印は、番号の後の 1 文字目が % （カーソルのあるタブ）か # （裏のタブ）、2 文字目が a （どれかの client のカーソルのあるタブ）か
// h （それ以外）、4 文字目が + （未保存の変更がある）である。行番号は、そのバッファのカーソルの行である。
// 別の client のタブには [client N] を、どのタブでもないバッファには [タブなし] を、行の後に添える（仮。基本設計 4.4）。
func (e *Editor) bufferList() string {
	lines := make([]string, 0, len(e.bufs))
	for _, bs := range e.bufs {
		if bs.role.forPart() {
			// ポップアップのために作ったバッファ（ホバーの説明など。popup.go）は、閉じれば消えるので出さない。
			continue
		}
		cur, active, mod := ' ', 'h', ' '
		switch bs {
		case e.cur.bufferOrNil():
			cur = '%'
		case e.alt.bufferOrNil():
			cur = '#'
		}
		if o := bs.tabOwner(); o != nil && e.viewOf(o).cur.bufferOrNil() == bs {
			active = 'a'
		}
		if bs.buf.Modified() {
			mod = '+'
		}
		head := fmt.Sprintf("%3d %c%c %c \"%s\"", bs.id, cur, active, mod, e.bufferName(bs))
		pad := max(40-ui.StringWidth(head, 8), 1)
		line := fmt.Sprintf("%s%sline %d", head, strings.Repeat(" ", pad), bs.cursor().Line+1)
		switch {
		case !bs.inTab():
			line += " [タブなし]"
		case bs.tabOwner() != e.view:
			line += " [" + ownerName(bs) + "]"
		}
		lines = append(lines, line)
	}
	return strings.Join(lines, "\n")
}
