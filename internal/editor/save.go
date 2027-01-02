package editor

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/internal/buffer"
	"github.com/piplupflipper/vi-imitation/internal/command"
	"github.com/piplupflipper/vi-imitation/internal/command/ex"
	"github.com/piplupflipper/vi-imitation/internal/diff"
	"github.com/piplupflipper/vi-imitation/internal/exthost"
	"github.com/piplupflipper/vi-imitation/internal/fold"
	"github.com/piplupflipper/vi-imitation/internal/option"
	"github.com/piplupflipper/vi-imitation/internal/ui"
)

// 画面に出す誤り（Vim のエラー番号を先頭に付ける）。
var (
	errNoFileName = errors.New("E32: ファイル名がありません")
	errFileExists = errors.New("E13: ファイルが存在します (! を付けると上書きします)")
	errNoWrite    = errors.New("E37: 最後の変更が保存されていません（! を付けると変更を捨てます）")
)

// checkOthersSaved は、bs 以外に未保存の変更のあるバッファが bufs にあれば、最初のものへ移り、名前を入れた E162 を返す
// （Vim 9.1 の :q と :qa が、未保存のバッファへ移って知らせるのと同じ）。
// 別の client のタブのバッファは、移らずにその client のペインへフォーカスを移す（enter）。
func (e *Editor) checkOthersSaved(bs *bufferState, bufs []*bufferState) error {
	for _, o := range bufs {
		if o != bs && o.buf.Modified() {
			e.enter(o.view)
			return fmt.Errorf("E162: バッファ \"%s\" の変更は保存されていません (! を付けると破棄します)", e.bufferName(o))
		}
	}
	return nil
}

// endsServer は、操作中の client の最後のタブを閉じると server が終わるか（繋いでいる client がこの 1 つだけか）を返す。
// server が終わると、どのタブでもないバッファの変更も失うので、:q と :qa はそれも確かめる。
func (e *Editor) endsServer() bool {
	return len(e.clients) == 1
}

// quitTab は、:q と :wq と :x の終わりの動作である。カーソルのあるタブ bs を閉じ、そのバッファも閉じる（FR-64）。
// 最後のタブなら client を終える（FR-114）。未保存の変更の確認（E37）は ex が行う。
// ! が無く、閉じると server が終わるとき（最後の client の最後のタブ）は、Vim 9.1 の :q と同じく、
// 他に未保存の変更のあるバッファがあれば E162 で閉じない。
//
// カーソルが bs にあれば、閉じて移った先を outcome の next に入れて返す。待つ間に画面が替わっていれば、bs を閉じるだけで、移らない。
//
// req: FR-64, FR-114
func (e *Editor) quitTab(bs *bufferState, force bool) (outcome, error) {
	if !force && len(e.view.tabs) <= 1 && e.endsServer() {
		if err := e.checkOthersSaved(bs, e.bufs); err != nil {
			return outcome{}, err
		}
	}
	here := e.cur.bufferState == bs
	e.closeBufferState(bs)
	if here {
		return movedTo(e.cur), nil
	}
	return outcome{}, nil
}

// quitsServer は、:qa、:wqa、:xa の範囲を server に繋いだすべての編集の client に広げるか（設定 quitAll.allClients。FR-399）を返す。
// コマンドを打つたびに読む。
func (e *Editor) quitsServer() bool {
	return e.options.Get(option.QuitAllAllClients).Bool()
}

// quitAll は、:qa、:wqa、:xa の終わりの動作である。操作中の client のタブをすべて閉じ、client を終える（FR-114、FR-124）。
// 他の client のタブは閉じない。! が無ければ、閉じるタブ（閉じると server が終わるときは、どのタブでもないバッファも）に
// 未保存の変更があれば、そのタブへ移って E37 か E162 で閉じない（Vim 9.1 と同じ）。
// 設定 quitAll.allClients が真なら、範囲を server に繋いだすべての編集の client に広げる（quitServer。FR-399）。
//
// req: FR-114, FR-124
func (e *Editor) quitAll(bs *bufferState, force bool) error {
	if e.quitsServer() {
		return e.quitServer(bs, force)
	}
	if !force {
		if bs.buf.Modified() {
			return errNoWrite
		}
		check := buffersOf(e.view.tabs)
		if e.endsServer() {
			check = slices.Clone(e.bufs)
		}
		if err := e.checkOthersSaved(bs, check); err != nil {
			return err
		}
	}
	for _, o := range slices.Clone(e.view.tabs) {
		e.closeBufferState(o.bufferState)
	}
	return nil
}

// quitServer は、設定 quitAll.allClients が真のときの :qa、:wqa、:xa の終わりの動作である（FR-399）。
// server に繋いだすべての編集の client のタブを閉じ、すべての client を終える。最後の client が終われば server も終わる。
// 各 client が開いたペインの部品とポップアップは、その client を外すときに閉じる（removeClient。FR-61）。
// ほかの client が問いを出している間は、問いに答えるまでこの client のキーを待たせる（clients.go）ので、
// その間に打った :qa は、問いに答えた後に行う。
//
// ! が無ければ、server のすべてのバッファ（どのタブでもないバッファを含む）の未保存の変更を確かめ、あれば閉じない。
// カーソルのあるタブなら E37、ほかのバッファなら名前を入れた E162 を返す。ほかの client のタブのバッファは、
// 移らずにその client のペインへフォーカスを移す（checkOthersSaved。FR-63）。
//
// req: FR-399
func (e *Editor) quitServer(bs *bufferState, force bool) error {
	if !force {
		if bs.buf.Modified() {
			return errNoWrite
		}
		if err := e.checkOthersSaved(bs, slices.Clone(e.bufs)); err != nil {
			return err
		}
	}
	for _, c := range slices.Clone(e.clients) {
		for _, o := range slices.Clone(c.tabs) {
			e.closeBufferState(o.bufferState)
		}
		// タブの無い client（閉じ終えた client を含む）も、終える印を立てる（reapClients が外す）。
		e.viewOf(c).quit = true
	}
	return nil
}

// writeAll は、:wa を行う。未保存の変更のあるバッファを、番号の順に保存の流れ（save）で書き出す。
// clientOnly なら操作中の client のタブだけ（:wqa、:xa）を、そうでなければ server のすべてのバッファ（:wa。仮）を書き出す。
// 名前の無いバッファは書き出さずに E141 にし、他のバッファは書き出す（Vim 9.1 と同じ）。最初の誤りを返す。
// force が false なら、:w と同じく外で変わったファイルを確かめ（writeConflict）、変わっていれば errChangedOnDisk を返す。
//
// 止まっている拡張機能の整形を省いたことは、最後の書き込んだ知らせに 1 つにまとめる（showSkipped）。
// 誤りか問いで終わるときは、メッセージの行を誤りと問いに使うので、:messages の履歴だけに残す。
//
// どれかのバッファの整形を <C-c> でやめたら、誤りか問いで終わるときも、stopInterrupted を返す。
//
// req: FR-08, FR-506
func (e *Editor) writeAll(force, clientOnly bool) (out outcome, first error) {
	var skipped []string // 整形を省いた拡張機能の ID
	written, unformatted := 0, 0
	defer func() {
		switch {
		case first != nil:
			e.noteMessage(withSkipped(ui.Message{}, skipped, unformatted))
		case written > 1:
			e.showSkipped(skipped, unformatted)
		case written == 1:
			e.showSkipped(skipped, 0)
		}
	}()
	bufs := slices.Clone(e.bufs)
	if clientOnly {
		bufs = buffersOf(e.view.tabs)
	}
	for _, o := range bufs {
		if !o.buf.Modified() {
			continue
		}
		var err error
		switch {
		case o.path == "":
			err = fmt.Errorf("E141: バッファ %d にファイル名がありません", o.id)
		case !force && writeConflict(o) != nil:
			// :w と同じく、外で変わったファイルへは書き込むかを問う（errChangedOnDisk なら runActions が問い、y なら ! を付けて
			// :wa をやり直す。書き出し済みのバッファは変更が無いので、やり直しでは書かない）。
			err = writeConflict(o)
			if errors.Is(err, errChangedOnDisk) {
				return out, err
			}
		default:
			var r saveResult
			r, err = e.saveBuffer(o.view, o.path, false)
			if r.interrupted {
				out.stop = stopInterrupted
			}
			if err != nil {
				break
			}
			out.synced = append(out.synced, o)
			written++
			if len(r.skipped) > 0 {
				unformatted++
			}
			for _, id := range r.skipped {
				if !slices.Contains(skipped, id) {
					skipped = append(skipped, id)
				}
			}
		}
		if first == nil {
			first = err
		}
	}
	return out, first
}

// prepareAction は、行 line が求めた動作 acts の i 番目を行う直前に呼ぶ。i 番目がバッファを閉じるか本文を捨てる動作（:q、:qa、:bd、:e）で、
// ! が無ければ、待つ間に届いた編集を失わないように、次を行う（#1265）。
//
// 保存の前の整形と問いを待つ間に届いた拡張機能の編集は、まだ本文に入っていない（hold）。ex が済ませた未保存の変更の確認（E37）にも、
// 書き出した中身にも入っていないので、そのまま閉じると失う。そこで、先に本文へ適用する（applyHeldEdits）。適用して本文が変わったら、
//
//   - 行が前に :wa を行っていれば、i 番目の前に :wa をもう 1 つ入れた動作の列を返し、編集も書き出してから続けさせる（:wqa、:wa|q）。
//     保存のたびに編集する拡張機能があっても終わるように、入れるのは 1 回だけにする
//   - :q と :e が bs の変更を捨てるなら、E37 を返す（quitTab と edit は確かめないため）。:qa と :bd と、:q がほかのバッファの
//     変更を捨てるときは、それぞれの動作が自分で確かめて断る
//
// 権限を上げた書き出しの間に bs が編集されていれば（ex.Line の EditedMeanwhile。elevatedDone）、bs の変更を捨てる :q と :e を同じ E37 で断る。
// 保存が自分で適用した整形の結果は、書き出した中身に入っているので、断る理由にしない。
//
// req: FR-08
func (e *Editor) prepareAction(bs *bufView, acts []ex.Action, i int, line *command.ExLine) ([]ex.Action, error) {
	a := acts[i]
	if discardsUnchecked(a) && line.EditedMeanwhile(bs.buf) {
		return acts, e.editedMeanwhile(bs.bufferState, a)
	}
	changed, own := false, false
	for _, o := range e.discardedBy(bs, a) {
		if e.applyHeldEdits(o) && o.buf.Modified() {
			changed = true
			own = own || o == bs.bufferState
		}
	}
	if !changed {
		return acts, nil
	}
	done := line.Done()
	isWriteAll := func(a ex.Action) bool { return a.Kind == ex.ActionWriteAll }
	if j := slices.IndexFunc(done, isWriteAll); j >= 0 && !slices.ContainsFunc(done[j+1:], isWriteAll) {
		return slices.Insert(slices.Clone(acts), i, done[j]), nil
	}
	if !own || !discardsUnchecked(a) {
		return acts, nil
	}
	wrote := func(a ex.Action) bool { return a.Kind == ex.ActionWrite || isWriteAll(a) }
	if !slices.ContainsFunc(done, wrote) {
		// 書き出しは別のコマンドだった（マクロの :w<CR>:q<CR>）ので、:q だけを打ったときと同じ文で断る。
		return acts, errNoWrite
	}
	return acts, e.editedMeanwhile(bs.bufferState, a)
}

// discardedBy は、動作 a が閉じるか本文を捨てるバッファのうち、! が無いので未保存の変更を確かめるものを返す。無ければ空を返す。
// 最後の client が終わると、どのタブでもないバッファの変更も失うので、それも入れる（endsServer）。
func (e *Editor) discardedBy(bs *bufView, a ex.Action) []*bufferState {
	if a.Force {
		return nil
	}
	switch {
	case a.Kind == ex.ActionQuit && len(e.view.tabs) <= 1 && e.endsServer(),
		a.Kind == ex.ActionQuitAll && (e.quitsServer() || e.endsServer()):
		return slices.Clone(e.bufs)
	case a.Kind == ex.ActionQuitAll:
		// :popup で縮めたタブは、タブの並びに無いが、doAction が並びへ戻してから閉じるので、bs も入れる。
		return append(slices.DeleteFunc(buffersOf(e.view.tabs), func(o *bufferState) bool { return o == bs.bufferState }), bs.bufferState)
	case a.Kind == ex.ActionBufferDelete:
		if target, err := e.bufferArg(a); err != nil {
			return nil // deleteBuffer が同じ誤りを返す
		} else if target != nil {
			return []*bufferState{target.bufferState}
		}
		return []*bufferState{bs.bufferState}
	case discardsUnchecked(a):
		return []*bufferState{bs.bufferState}
	}
	return nil
}

// discardsUnchecked は、動作 a が、コマンドを打ったバッファの本文を、未保存の変更を確かめずに捨てるか（! の無い :q と、読み直しの :e）を返す。
// この 2 つの未保存の変更の確認は、ex がコマンドを実行した時点で済ませている。
func discardsUnchecked(a ex.Action) bool {
	return !a.Force && (a.Kind == ex.ActionQuit || a.Kind == ex.ActionEdit && a.File == "")
}

// editedMeanwhile は、書き出しの間に bs が編集されたので、続きの動作 a（discardsUnchecked）を行わないことを知らせる E37 を返す。
func (e *Editor) editedMeanwhile(bs *bufferState, a ex.Action) error {
	refused := "閉じません"
	if a.Kind == ex.ActionEdit {
		refused = "読み直しません"
	}
	return fmt.Errorf("E37: %s は書き込みの間に編集されたので%s（:w で保存）", filepath.Base(e.bufferName(bs)), refused)
}

// applyHeldEdits は、取っておいたイベント（hold）のうち、バッファ bs への編集（buffer/edit）だけを、届いた順に処理して列から除く。
// 本文のバージョン番号が変わったかを返す。
//
// ほかのイベントを追い越すが、編集は元にした版が今の版と同じときだけ適用する（editRequest）ので、違う本文には当たらない。
// 先に届いた保存の頼み（buffer/save）も追い越すが、版を付けた頼みは、編集で版が進むと saved=false で断る（bufferSaveRequest）ので、
// 頼んだ拡張機能が知らない本文を書き出すことは無い。
// ほかのイベントは、窓を開くなど続きの動作の途中で行えないものがあるので、列に残す。
func (e *Editor) applyHeldEdits(bs *bufferState) bool {
	before := bs.buf.Version()
	var edits []exthost.Event
	e.held.events = slices.DeleteFunc(e.held.events, func(ev exthost.Event) bool {
		r, ok := ev.(*exthost.EditRequest)
		if ok = ok && r.Params.Buffer == bs.id; ok {
			edits = append(edits, ev)
		}
		return ok
	})
	for _, ev := range edits {
		e.handleEvent(ev)
	}
	return bs.buf.Version() != before
}

// displayName は、バッファの名前（パス、無ければ "[No Name]"）を返す。
func displayName(bs *bufferState) string {
	if bs.path == "" {
		return "[No Name]"
	}
	return bs.path
}

// focusedFloatOf は、読み込んでいる client のフォーカスのあるポップアップかペインの部品が、バッファ bs を出していれば、それを返す。
// 出していなければ nil を返す。
func (e *Editor) focusedFloatOf(bs *bufferState) *floatState {
	f := e.float
	if f != nil && f.focused && (bs == f.bs.bufferState || (bs == f.preview.bs.bufferOrNil() && f.preview.focus) || (f.con != nil && bs == f.con.out.bufferOrNil())) {
		return f
	}
	return nil
}

// doAction は、Ex コマンドが求めるエディタの動作を 1 つ行う（:w、:q、:e）。
// 成り立った動作が、操作した client の中で済んだか、別の所へ頼んだだけかは、動作の側が outcome で返す。別の所へ頼むだけで戻る動作を足すときは、
// その動作の関数から handedOff を返す。カーソルを別のバッファへ移す動作を足すときは、movedTo を返す。
// ファイルの引数（:w、:e、:tab.new、:diffsplit の File）の先頭の "~" と環境変数は、ex が展開している（ex.State.FileEnv。FR-200）。
func (e *Editor) doAction(bs *bufView, a ex.Action) (out outcome, err error) {
	if f := e.focusedFloatOf(bs.bufferState); f != nil {
		typed := bs
		defer func() {
			if bs != typed && out.next == nil {
				out.next = bs // ポップアップを閉じて、下のタブで行った動作
			}
		}()
		// フォーカスのあるポップアップの中で打った、タブに関わるコマンド（popup.go）。
		if err := consoleFileAction(f, a); err != nil {
			return outcome{}, err
		}
		switch a.Kind {
		case ex.ActionQuit:
			// Vim で浮かべた窓を :q で閉じるのと同じく、ポップアップを閉じる。:popup で縮めたタブは、閉じずにタブの並びへ戻す。
			e.closeFloat(true)
			return movedTo(e.cur), nil
		case ex.ActionBufferDelete:
			if a.Count == 0 && a.Text == "" {
				e.closeFloat(true)
				return movedTo(e.cur), nil
			}
		case ex.ActionTabSend:
			// 送るのは開いたときのタブなので、利用者が見ているポップアップのバッファ（:popup で縮めたタブなど）と違うものが動く。
			// ポップアップの中では送らない（PR #644 のレビューの必須 2）。ペインの部品の中では、案内を替える。
			if f == e.activePane.part {
				return outcome{}, errTabSendInPane
			}
			return outcome{}, errTabSendInPopup
		case ex.ActionTabSplit:
			// ポップアップとペインの部品の中では、下の tabSplit が断る（tabSplitRefused。FR-410）。
		case ex.ActionQuitAll, ex.ActionTabMove, ex.ActionDiff, ex.ActionTabNew:
			// タブを対象にするコマンドは、ポップアップを閉じてから、開いたときのタブで行う。
			e.closeFloat(true)
			bs = e.cur
		case ex.ActionEdit:
			if a.File != "" {
				e.closeFloat(true)
				bs = e.cur
			}
		case ex.ActionWrite, ex.ActionWriteAll, ex.ActionCheckTime, ex.ActionBuffer,
			ex.ActionJump, ex.ActionJumpList, ex.ActionRegisterList, ex.ActionExtCommand, ex.ActionPopup, ex.ActionSuspend,
			ex.ActionOperation:
		}
	}
	switch a.Kind {
	case ex.ActionPopup:
		return e.floatAction(bs, a)
	case ex.ActionWrite:
		return e.write(bs, a)
	case ex.ActionQuit:
		return e.quitTab(bs.bufferState, a.Force)
	case ex.ActionQuitAll:
		return outcome{}, e.quitAll(bs.bufferState, a.Force)
	case ex.ActionWriteAll:
		// :wqa と :xa は、設定 quitAll.allClients が真なら、:qa と同じく server のすべてのバッファを書き出す（FR-399）。
		return e.writeAll(a.Force, a.ClientOnly && !e.quitsServer())
	case ex.ActionTabMove:
		return outcome{}, e.tabMove(bs, a)
	case ex.ActionDiff:
		return e.diffCommand(bs, a)
	case ex.ActionBufferDelete:
		return e.deleteBuffer(bs, a)
	case ex.ActionEdit:
		return e.edit(bs, a)
	case ex.ActionTabNew:
		return e.newTab(), nil
	case ex.ActionTabSend:
		return e.tabSend(bs, a)
	case ex.ActionTabSplit:
		return e.tabSplit(bs, a)
	case ex.ActionSuspend:
		return e.suspendClient()
	case ex.ActionCheckTime:
		// 確かめるのは別の goroutine だが、結果はこの client に出るので、右を続ける。手で続けて打ったときも、結果を待たない。
		e.checkTime()
		return outcome{}, nil
	case ex.ActionBuffer:
		return e.bufferAction(bs, a)
	case ex.ActionJumpList:
		e.message = infoMessage(e.jumpListText())
		return outcome{}, nil
	case ex.ActionRegisterList:
		return outcome{}, e.openRegisterList(bs)
	case ex.ActionJump:
		// command.State が Navigator で行うので、Result.Actions には入らない。来たら内部の誤りである。
		return outcome{}, errors.New("内部の誤り: ジャンプリストの移動が本体の動作として渡された")
	case ex.ActionExtCommand:
		// command.State が問い合わせるので、Result.Actions には入らない。来たら内部の誤りである。
		return outcome{}, fmt.Errorf("内部の誤り: 拡張機能のコマンド %s が本体の動作として渡された", a.Command)
	case ex.ActionOperation:
		// command.State が実行するので、Result.Actions には入らない。来たら内部の誤りである。
		return outcome{}, fmt.Errorf("内部の誤り: 操作 %s が本体の動作として渡された", a.Operation.ID)
	}
	return outcome{}, fmt.Errorf("未知の動作 %d", a.Kind)
}

// write は、:w を行う。
// 引数が無いか、バッファのファイルと同じなら保存の流れ（基本設計 6.7）を通す。
// 名前の無いバッファに名前を付けて書くと、そのファイルのバッファにする（Vim と同じ）。
// ファイルの種類は、空のときだけ新しい名前と 1 行目から判定する（:set filetype= で決めた種類は残す。Vim 9.1 と同じ）。
// 名前のあるバッファの書き出しでは、種類が空でも判定しない（空のファイルに #! を書いて :w しても変わらない。Neovim 0.12.5 と同じ）。
// 別のファイルへ書くときは、保存の流れを通さずに書き出すだけにし、バッファは保存済みにしない。
// バッファのファイルへ書くときは、! が無ければ、読み込んだ後にファイルが外で変わっていないかを先に確かめる（writeConflict）。
// 変わっていれば errChangedOnDisk を返し、呼び出し側が書き込むかを問う。
//
// a.SkipHooks（:buffer.saveWithoutFormat）なら、保存の流れのうち、拡張機能の保存の前の編集を飛ばす。
// 書き込むかの問い（askWrite）に y と答えた後は、同じ a でここをやり直すので、そのときも飛ばす。
// 権限を上げる問い（askElevate）に y と答えた後は、ここを通らずに、そのときのバッファの中身を書く（startElevatedSave）。
//
// req: FR-08, FR-452
func (e *Editor) write(bs *bufView, a ex.Action) (outcome, error) {
	path := bs.path
	if a.File != "" {
		path = e.absPath(a.File)
	}
	if path == "" {
		return outcome{}, errNoFileName
	}
	if path != bs.path {
		if _, err := os.Stat(path); err == nil && !a.Force {
			return outcome{}, errFileExists
		}
		if bs.path != "" {
			made, err := makeParentDir(path)
			if err != nil {
				return outcome{}, forBuffer(err, bs, false)
			}
			if err := writeBuffer(bs.buf, path); err != nil {
				if pe := asPermissionError(path, err); pe != nil {
					return outcome{}, forBuffer(pe, bs, false)
				}
				return outcome{}, writeError(path, made, err)
			}
			e.message = infoMessage(writtenText(path, made))
			return outcome{}, nil
		}
		bs.path = path
		// ファイルの種類を :set filetype= などで決めてあれば、それを残す（Vim 9.1 も、'filetype' が空のときだけ判定し直す）。
		if bs.fileType() == "" {
			bs.setFileType(e.detectFileType(path, bs.buf.Line(0)))
		}
		e.renameBufferOptions(bs.bufferState)
		e.notifyBufferAttrs(bs.bufferState)
	}
	if !a.Force {
		if err := writeConflict(bs.bufferState); err != nil {
			return outcome{}, err
		}
	}
	return e.save(bs, path, a.SkipHooks)
}

// save は、バッファを保存の流れ（基本設計 6.7）で path へ書き出す。path はバッファのファイルである。
//
//  1. 宣言ファイルの saveHook が true の稼働中の拡張機能へ、1 つずつ順に buffer/willSave を送る（skipHooks なら飛ばす）
//  2. 応答のトランザクションの BaseVersion が現在と一致すれば適用し、次の拡張機能には適用した後のバージョン番号で問い合わせる
//  3. 期限を超えた拡張機能は待たずに次へ進み、1 行のメッセージで知らせる（exthost が $/cancel を送る）
//  4. 書き出し、稼働中の拡張機能すべてへ buffer/didSave を送る
//
// 応答を待つ間は入れ子の待ち（wait）なので、画面の描画は続き、キー入力と拡張機能からのリクエストは待ちが終わってから処理する。
//
// 止まっている拡張機能の整形を省いて書き出したら、書き込んだ知らせと同じ 1 行で知らせる（showSkipped）。
//
// 応答を待つ間に利用者が <C-c> を打ったら、整形をやめて書き出す。このときは、書き出せなくても stopInterrupted を返す。
//
// req: FR-506
func (e *Editor) save(bs *bufView, path string, skipHooks bool) (out outcome, err error) {
	r, err := e.saveBuffer(bs, path, skipHooks)
	if r.interrupted {
		out.stop = stopInterrupted
	}
	if err != nil {
		return out, err
	}
	out.synced = []*bufferState{bs.bufferState}
	e.showSkipped(r.skipped, 0)
	return out, nil
}

// saveResult は、saveBuffer の結果のうち、誤りのほかのものである。書き出せなかったときも、値が入る。
type saveResult struct {
	// skipped は、止まっていて保存の前の整形を省いた拡張機能の ID である。ほかの拡張機能が整形したら（didFormat）、空にする。
	skipped []string
	// interrupted は、操作中の client の <C-c> で、どれかの拡張機能の整形をやめたかである。
	interrupted bool
}

// saveBuffer は、save の本体である。整形を省いた知らせは、結果を受けた呼び出し側が出す。
// 権限の不足で書けなかったら、整形を省いた拡張機能の ID を permissionError にも入れる（権限を上げて書けた後に知らせる。elevatedDone）。
//
// req: FR-506
func (e *Editor) saveBuffer(bs *bufView, path string, skipHooks bool) (saveResult, error) {
	var notes, skipped []string
	interrupted := false
	// 編集を禁止したバッファ（FR-85）では、保存の前の編集を適用できないので、buffer/willSave を送らない（整形のたびの警告と無駄な問い合わせを避ける）。
	if !skipHooks && !bs.buf.ReadOnly() {
		// 問い合わせる拡張機能の一覧より先に取る。間に稼働中になった拡張機能は一覧に入り、送れた時点で skipped から除く。
		// 稼働中だった拡張機能が、2 つの一覧の間に止まると、省いたことを知らせない（基本設計 6.7）。
		formatters := e.host.SaveFormatters(bs.id)
		for _, f := range formatters {
			if f.Stopped && e.wouldFormat(bs.bufferState, f) {
				skipped = append(skipped, f.ID)
			}
		}
		formatted := false
		for _, id := range e.host.SaveHookExtensions() {
			fi := slices.IndexFunc(formatters, func(f exthost.SaveFormatter) bool { return f.ID == id })
			e.tagSeq++
			tag := queryTag(e.tagSeq)
			q, err := e.host.SendWillSave(id, ext.BufferWillSaveParams{Buffer: bs.id, Version: ext.Version(bs.buf.Version())}, exthost.SendOptions{Tag: tag})
			if err != nil {
				// 一覧を取った後に止まった。
				if fi >= 0 && e.wouldFormat(bs.bufferState, formatters[fi]) && !slices.Contains(skipped, id) {
					skipped = append(skipped, id)
				}
				continue
			}
			skipped = slices.DeleteFunc(skipped, func(s string) bool { return s == id })
			r, stopped := e.wait(q, tag)
			interrupted = interrupted || stopped
			var res ext.BufferWillSaveResult
			if err := r.Decode(&res); err != nil {
				notes = append(notes, e.willSaveNote(id, err))
				continue
			}
			did := fi >= 0 && e.didFormat(id, &res)
			if did {
				e.recordFormat(bs.bufferState, id)
			}
			if res.Transaction != nil {
				if _, err := e.applyExternal(bs.bufferState, fromExtTx(*res.Transaction)); err != nil {
					notes = append(notes, fmt.Sprintf("拡張機能 %s の保存の前の編集を適用できません: %v", id, err))
					continue
				}
			}
			formatted = formatted || did
		}
		if formatted {
			skipped = nil
		}
	}
	result := saveResult{skipped: skipped, interrupted: interrupted}
	// 権限の不足なら、呼び出し側（runActions）が権限を上げて書くかを問う（FR-79）。
	denied := func(pe *permissionError) error {
		pe.skipped = skipped
		return forBuffer(pe, bs, true)
	}
	made, err := makeParentDir(path)
	if err != nil {
		var pe *permissionError
		if errors.As(err, &pe) {
			return result, denied(pe)
		}
		return result, err
	}
	if err := writeBuffer(bs.buf, path); err != nil {
		if pe := asPermissionError(path, err); pe != nil {
			return result, denied(pe)
		}
		return result, writeError(path, made, err)
	}
	if st, err := statFile(path); err == nil {
		bs.setDisk(st)
	}
	bs.buf.MarkSaved()
	// アンドゥの履歴は、Vim の 'undofile' と同じく、バッファのファイルへ書いたときに残す（FR-165）。書けなくても保存は失敗にしない。
	undoNote := e.saveUndo(bs.bufferState)
	if err := e.host.DidSave(ext.BufferDidSaveParams{Buffer: bs.id, Version: ext.Version(bs.buf.Version()), Path: path}); err != nil {
		e.log.Error("buffer/didSave を送れない", "err", err)
	}
	// 拡張機能の誤りとアンドゥの履歴を残せなかったことの両方があれば、どちらも 1 行に出す（履歴が残っていないことに気付けるように）。
	extra := ""
	if undoNote != "" {
		extra = "。" + undoNote
	}
	switch {
	case len(notes) > 0 && made != "":
		e.message = ui.Message{Text: fmt.Sprintf("%s（ディレクトリ \"%s\" を作りました%s）", notes[0], made, extra), Level: ui.MessageWarning}
	case len(notes) > 0 && undoNote != "":
		e.message = ui.Message{Text: fmt.Sprintf("%s（%s）", notes[0], undoNote), Level: ui.MessageWarning}
	case len(notes) > 0:
		e.message = ui.Message{Text: notes[0], Level: ui.MessageWarning}
	case undoNote != "":
		e.message = ui.Message{Text: fmt.Sprintf("%s（%s）", writtenText(path, made), undoNote), Level: ui.MessageWarning}
	default:
		e.message = infoMessage(writtenText(path, made))
	}
	written := e.message
	e.settleFailure(bs.bufferState, func() ui.Message { return written }) // ほかの client に出ている bs の失敗
	return result, nil
}

// formattedSince は、buffer/willSave の応答に Formatted を足した拡張機能 API のバージョンである。
const formattedSince = "0.53.0"

// didFormat は、拡張機能 id の buffer/willSave の応答 res が、整形したことを表すかを返す。
//
// 整形したと数えるのは、Formatted が真の応答である。編集があっても Formatted が偽なら、整形のほかの編集（行末の空白の削除など）とみなす。
// formattedSince より前の API を前提にした拡張機能は Formatted を返せないので、その拡張機能に限り、編集のある応答を整形したものと数える。
// その拡張機能の編集の無い応答は、変更の無い整形と見分けられないので、整形したものと数えない。
//
// req: FR-506
func (e *Editor) didFormat(id string, res *ext.BufferWillSaveResult) bool {
	return res.Formatted || res.Transaction != nil && ext.VersionLess(e.host.APIVersion(id), formattedSince)
}

// formatRecord は、保存の前の整形の記録（Editor.formatRecords）の鍵である。
type formatRecord struct{ ext, fileType string }

// recordFormat は、拡張機能 id が、bs のファイルの種類のバッファを保存の前に整形したことを記録する。
// 整形に対応するかは、拡張機能の設定と言語サーバーで決まり、どちらも server が動いている間は変わらないものとして、記録は server が終わるまで残す。
func (e *Editor) recordFormat(bs *bufferState, id string) {
	if e.formatRecords == nil {
		e.formatRecords = map[formatRecord]bool{}
	}
	e.formatRecords[formatRecord{id, bs.fileType()}] = true
}

// wouldFormat は、拡張機能 f が稼働していれば、保存の前に bs を整形したはずだと言えるかを返す。
//
//   - 宣言と設定から、必ず整形すると決まる（整形ツールの拡張機能。exthost.SaveFormatter の Declared）
//   - この server で、同じファイルの種類のバッファを保存の前に整形したことがある（LSP の拡張機能など。formatRecords）
//
// どちらでもなければ、整形に対応しない言語サーバーかもしれないので、省いたとは知らせない。
//
// req: FR-506
func (e *Editor) wouldFormat(bs *bufferState, f exthost.SaveFormatter) bool {
	return f.Declared || e.formatRecords[formatRecord{f.ID, bs.fileType()}]
}

// skipNotice は、client のメッセージの行に出した、保存の前の整形を省いた知らせである。
type skipNotice struct {
	msg ui.Message
	// ids は、省いた拡張機能の ID である。
	ids []string
}

// showSkipped は、メッセージの行の書き出した知らせに、止まっている拡張機能 ids の整形を省いたことを足し（withSkipped）、履歴にも残す。
// ids が空なら何もしない。
//
// req: FR-506
func (e *Editor) showSkipped(ids []string, buffers int) {
	if len(ids) == 0 {
		return
	}
	e.message = withSkipped(e.message, ids, buffers)
	e.skipNotice = skipNotice{msg: e.message, ids: ids}
	e.noteMessage(e.message)
}

// showRestarted は、拡張機能 id の :ext restart の起動し直しが済んだことを知らせる。
// メッセージの行に、整形を省いた知らせが出ていれば、上書きで消えないように、1 つの警告にまとめる。
// 省いたのが id なら、起動し直す前の保存で省いたことを添える。ほかの拡張機能だけなら、省いた知らせをそのまま後ろに続ける。
//
// req: FR-505, FR-506
func (e *Editor) showRestarted(id string) {
	m := infoMessage(fmt.Sprintf("拡張機能 %s を起動し直しました", id))
	n := e.skipNotice
	switch {
	case len(n.ids) == 0 || e.message != n.msg:
	case slices.Contains(n.ids, id):
		m = warnMessage(m.Text + "（起動し直す前の保存では、整形を省きました）")
	default:
		m = warnMessage(m.Text + "。" + n.msg.Text)
		n.msg = m
	}
	e.showLaterMessage(m)
	if e.message == n.msg {
		e.skipNotice = n
	}
}

// withSkipped は、書き出した後のメッセージ m に、止まっている拡張機能 ids の整形を省いたことを足した、警告のメッセージを返す。
// ids が空なら m をそのまま返す。buffers は、:wa で整形を省いたバッファの数で、0 なら数を書かない（書き出したのが 1 つだけのとき）。
//
// m が書き込んだ知らせなら、拡張機能の ID と整形を省いたことを前に置く。パスが長くて行の後ろが画面の幅で切れても、残すためである。
// m がほかの警告（期限を超えた整形など）なら、警告を先に残して、後ろに足す。
//
// req: FR-506
func withSkipped(m ui.Message, ids []string, buffers int) ui.Message {
	if len(ids) == 0 {
		return m
	}
	text := fmt.Sprintf("拡張機能 %s が稼働していないので", strings.Join(ids, "、"))
	if buffers > 0 {
		text += fmt.Sprintf(" %d 個のバッファの", buffers)
	}
	switch {
	case m.Text == "":
		text += "整形を省きました"
	case m.Level == ui.MessageInfo:
		text += "整形を省き、" + m.Text
	default:
		text = m.Text + "。" + text + "整形を省きました"
	}
	return ui.Message{Text: text, Level: ui.MessageWarning}
}

// willSaveNote は、拡張機能 id の buffer/willSave の応答が誤り err だったときに、メッセージの行へ出す 1 行を返す。
//
// 期限（exthost.ErrTimeout）を超えたときは、内部の誤りの文字列を出さずに、どの拡張機能の整形を待たずに保存したかと、
// 期限の値と、期限を変える設定（extensions.willSaveTimeoutMs。FR-177）を出す（#342）。
// それ以外の誤り（拡張機能が誤りを応答した、終わったなど）は、原因が分かるように誤りの文字列を付ける。
func (e *Editor) willSaveNote(id string, err error) string {
	if errors.Is(err, exthost.ErrTimeout) {
		timeout := e.cfg.Host.WillSaveTimeout
		if timeout <= 0 {
			timeout = exthost.DefaultWillSaveTimeout
		}
		return fmt.Sprintf("拡張機能 %s の整形が期限（%d ms）を超えたので、整形を待たずに保存しました（期限は extensions.willSaveTimeoutMs）", id, timeout.Milliseconds())
	}
	return fmt.Sprintf("拡張機能 %s の保存の前の処理が失敗しました: %v", id, err)
}

// makeParentDir は、書き出す先 path の親のディレクトリが無ければ、利用者に聞かずに作る（FR-78。基本設計 4.7）。
// 作ったら、path の親のディレクトリを返す（途中のディレクトリも作ったときでも、最も深いもの。:w a/b/c/f で a から作っても a/b/c）。
// あれば何もせずに空を返す。
// 権限は os.MkdirAll に 0o777 を渡して umask に任せる（シェルの mkdir -p と同じ）。
// 作れなければ E212 の誤りを返す。権限の不足（EACCES）で作れないときは permissionError を返し、
// 呼び出し側が権限を上げて mkdir -p してから tee するかを問う（FR-116。handover.go）。
// 親が無いか分からない（stat が ENOENT 以外の誤りを返した。途中がファイルなど）ときは作らず、書き出しの誤りに任せる。
// 途中のディレクトリに検索の権限が無いと stat は EACCES を返し、親が無くても作らずに書き出しが EACCES で失敗する。
// その EACCES は asPermissionError が「親のディレクトリがあるか分からない」として扱い、権限を上げて mkdir -p してから tee する。
//
// req: FR-78, FR-116
func makeParentDir(path string) (string, error) {
	dir := filepath.Dir(path)
	if _, err := os.Stat(dir); !errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	if err := os.MkdirAll(dir, 0o777); err != nil { //nolint:gosec // 基本設計 4.7 で、mkdir -p と同じく umask に任せると決めている
		if pe := asPermissionError(path, err); pe != nil {
			return "", pe
		}
		return "", fmt.Errorf("E212: ディレクトリ %s を作れません: %w", dir, err)
	}
	return dir, nil
}

// writeError は、書き出しの失敗の E212 を返す。made が空でなければ、作ったディレクトリ（消さずに残す）も同じ文で知らせる（FR-78）。
func writeError(path, made string, err error) error {
	if made != "" {
		return fmt.Errorf("E212: %s を書けません（ディレクトリ \"%s\" は作りました）: %w", path, made, err)
	}
	return fmt.Errorf("E212: %s を書けません: %w", path, err)
}

// writtenText は、書き出した後のメッセージの行の文言である。made が空でなければ、作ったディレクトリを同じ 1 行に入れる（FR-78）。
func writtenText(path, made string) string {
	if made != "" {
		return fmt.Sprintf("ディレクトリ \"%s\" を作り、\"%s\" を書き込みました", made, path)
	}
	return fmt.Sprintf("\"%s\" を書き込みました", path)
}

// edit は、:e を行う。引数が無ければ、バッファのファイルを読み直す（未保存の変更の確認は ex が済ませている）。
func (e *Editor) edit(bs *bufView, a ex.Action) (outcome, error) {
	if a.File != "" {
		_, out, err := e.openPath(a.File, true)
		return out, err
	}
	if bs.path == "" {
		return outcome{}, errNoFileName
	}
	// Vim 9.1 と同じく、:e の読み直しもジャンプとして記録する。
	e.markJumpAt(bs, bs.state.Cursor())
	if err := e.reloadFile(bs); err != nil {
		return outcome{}, err
	}
	// ファイルを開き直したので、バッファごとの設定の項目を初めの値に戻す（Vim 9.1 の :e と :e! も 'filetype' を判定し直す）。
	// 外での変更の読み直し（autoread と W11 の (L)oad File）では戻さない（Vim 9.1 の buf_reload も 'filetype' を残す）。
	e.resetBufferOptions(bs.bufferState, bs.buf)
	e.notifyBufferAttrs(bs.bufferState)
	return outcome{synced: []*bufferState{bs.bufferState}}, nil
}

// reloadFromDisk は、バッファ bs の内容を、読み直したファイル b の内容にする。バッファの番号は変えない（Vim の :e と同じ）。
//
// 読み直しは、変わった行の塊ごとに 1 つの編集（reloadHunks）として適用する（#143、#808）。
// アンドゥの単位と拡張機能へ送る差分（buffer/change）の大きさは変わった行の数に比例し、変わっていない行の印と診断と折りたたみは、その行に付いて動く。
// 末尾の改行の有無の記録も同じ単位で変える（buffer.Buffer.ApplyReload）ので、アンドゥ 1 回で、末尾の改行も含めて読み直す前へ戻れる
// （Vim 9.1 の 'undoreload' の範囲の読み直しと同じ）。
// 外での変更を問わずに読み直す（autoread）ときに毎秒呼ばれても、ログの追記のような変更ならアンドゥの履歴は追記した行の分しか増えない。
// カーソルは、Vim と同じく行の番号を保つ。
//
// 塊が閉じた折りたたみの最初の行を別の関数の見出しに替えるときは、先に開く（openMovedFolds）。
func (e *Editor) reloadFromDisk(bs *bufView, b *buffer.Buffer) {
	hunks := reloadHunks(bs.buf, b)
	bs.openMovedFolds(b, hunks)
	e.applyReload(bs, b, hunkEdits(bs.buf, b, hunks))
}

// openMovedFolds は、読み直しの塊 hunks が最初の行を書き換える閉じた範囲のうち、書き換えた後の最初の行が、読み直しの前のバッファの
// どこかにあった行であるものを開く。編集を当てる前に呼ぶ。
//
// 本体の似た関数 a と b を入れ替えた変更は、行の差分では、a の見出しを b の見出しに、b の見出しを a の見出しに書き換える 2 つの塊になる。
// a だけを閉じていると、閉じた印が b へ移り、利用者が閉じていない関数が閉じる。前からあった行が見出しに来たら、ほかの範囲が動いてきたと
// みて、開く側に倒す（折りたたみの引き継ぎと同じ決め。fold.Table の Set）。
// 外で関数の名前や引数を書き換えたときは、新しい見出しが前のバッファに無いので、閉じたまま残る。
// 最初の行を消す塊では、残りの行が最初の行になるので開く。閉じた範囲の中の閉じた範囲も、それぞれ同じ規則で見る。
//
// req: FR-464
func (bs *bufferState) openMovedFolds(b *buffer.Buffer, hunks []diff.Hunk) {
	for _, t := range bs.foldTables() {
		openMovedFolds(t, bs.buf, b, hunks)
	}
}

// openMovedFolds は、bufferState の openMovedFolds の、1 つの表 t に対するものである。old は読み直しの前のバッファである。
func openMovedFolds(t *fold.Table, old, b *buffer.Buffer, hunks []diff.Hunk) {
	heads := map[string][]int{} // 書き換えた後の最初の行ごとの、範囲の今の最初の行
	open := map[int]bool{}
	i := 0
	for _, start := range t.ClosedStarts() {
		for i < len(hunks) && hunks[i].A.End <= start {
			i++
		}
		if i == len(hunks) {
			break
		}
		h := hunks[i]
		if start < h.A.Start {
			continue
		}
		// 範囲の最初の行は、塊の最初の行へ寄る。塊の最後の行から始まる範囲だけは、入れた行の最後の行へ動く（fold.Edit の shiftStart）。
		line := h.B.Start
		if start > h.A.Start && start == h.A.End-1 {
			line = h.B.End - 1
		}
		if h.B.Len() == 0 {
			open[start] = true
		} else {
			heads[b.Line(line)] = append(heads[b.Line(line)], start)
		}
	}
	for l := 0; l < old.LineCount() && len(heads) > 0; l++ {
		line := old.Line(l)
		for _, start := range heads[line] {
			open[start] = true
		}
		delete(heads, line) // 同じ行が繰り返すファイルで、行の数と範囲の数の積の時間がかからないようにする
	}
	t.OpenAt(open)
}

// reload は、ファイルでないバッファ（ポップアップの中身、入力の行、拡張機能の buffer/update など）bs の内容を、b の内容にする。
// reloadFromDisk と違い、行の差分は取らず、前後の共通の行を除いた範囲を 1 つの編集（reloadEdits）で置き換える。
// 部品の中身は打鍵のたびに替わりうるので、差分の計算の時間を足さないためである。
func (e *Editor) reload(bs *bufView, b *buffer.Buffer) {
	e.applyReload(bs, b, reloadEdits(bs.buf, b))
}

// applyReload は、reloadFromDisk と reload の本体である。edits は、bs の行を b の行にする編集である。
func (e *Editor) applyReload(bs *bufView, b *buffer.Buffer, edits []buffer.Edit) {
	cur := bs.buf
	cursor := bs.state.Cursor()
	ch, err := cur.ApplyReload(buffer.Transaction{BaseVersion: cur.Version(), Edits: edits}, b.HasTrailingNewline())
	if err != nil {
		e.showError(err)
		return
	}
	if ch.Before != ch.After {
		cur.SetUndoCursor(cursor)
		e.commitChange(bs.bufferState, ch)
	}
	// 読み直したファイルが空なら、Vim と同じく行の無いバッファにする（書き出すと空のファイルになる）。
	// 空の行 1 つ（"\n"）なら、テキストが同じでも行の無いバッファの記録を外す。
	if b.NoLines() {
		cur.MarkNoLines()
	} else {
		cur.MarkHasLines()
	}
	e.syncFinalNewline(bs.bufferState)
	cur.MarkSaved()
	bs.state.SetCursor(cursor)
	bs.snips = nil // カーソルを編集に合わせてずらさないので、スニペットの入力位置の移動も終える（FR-495）
}

// maxReloadHunks は、reloadHunks が塊ごとの編集に分ける、塊の数の上限（仮）である。
// 編集 1 つの適用には、本体でも拡張機能でも、行の数か全文の長さに比例する時間がかかる。1 万行の Go のファイルでは、
// tree-sitter の拡張機能が編集を 1 つずつ適用する時間が、およそ 1000 個で、全文から解析し直す時間に並ぶ（基本設計 6.1 の表）。
const maxReloadHunks = 1000

// maxReloadMoves は、reloadHunks が塊ごとの編集に分ける、塊の後ろにある行の数の、すべての塊での和の上限（仮）である。
// 行の数が変わる編集は、本体の 2 つの写しと拡張機能の写しで、後ろの行をすべて動かす。
// 読み直しがイベントループを止める時間を 100 ms 以内にする値である。2026-12-24 の実測では、和が約 2,000 万行になる、100 万行の
// ファイルの先頭 4 万行の 20 か所への挿入に、66 ms かかった。
const maxReloadMoves = 20_000_000

// maxReloadDiffLines は、reloadHunks が行の差分を計算する、両側の行の数の和の上限（仮）である。前後の共通の行は数えない。
// 差分の計算はイベントループの上で行うので、最も遅い形でも読み直しの全体が 100 ms を超えない値にする。2026-12-24 の実測では、
// 種類の少ない行を無作為に並べた両側 49,900 行ずつで、行の種類が 5、20、100、300、1000 のうち、最も遅い 100 種類に 66 ms かかった。
const maxReloadDiffLines = 100_000

// reloadHunks は、バッファ cur（A の側）と、読み直した b（B の側）の、変わった行の塊を、上から順に返す。行が同じなら空を返す。
// 間の変わっていない行を編集の範囲に入れないので、その行の折りたたみ、印、診断は、読み直しの後も残る（#808）。
//
// 塊の数が maxReloadHunks を、動かす行の数が maxReloadMoves を、差分を計算する行の数が maxReloadDiffLines を超えたら、
// reloadEdits と同じく、前後の共通の行を除いた範囲の全体を 1 つの塊にする。
// 足すだけか消すだけの変更（ログの追記など）では、差分を計算しない。
func reloadHunks(cur, b *buffer.Buffer) []diff.Hunk {
	h := changedLines(cur, b)
	if h.A.Len()+h.B.Len() == 0 {
		return nil
	}
	hunks := []diff.Hunk{h}
	if h.A.Len() > 0 && h.B.Len() > 0 && h.A.Len()+h.B.Len() <= maxReloadDiffLines {
		hs := diff.Compute(diff.Text{Lines: linesOf(cur, h.A)}, diff.Text{Lines: linesOf(b, h.B)}).Hunks
		moves := 0
		for i := range hs {
			hs[i].A = diff.Span{Start: hs[i].A.Start + h.A.Start, End: hs[i].A.End + h.A.Start}
			hs[i].B = diff.Span{Start: hs[i].B.Start + h.B.Start, End: hs[i].B.End + h.B.Start}
			moves += cur.LineCount() - hs[i].A.End
		}
		if len(hs) <= maxReloadHunks && moves <= maxReloadMoves {
			hunks = hs
		}
	}
	slideHunks(cur, b, hunks)
	return hunks
}

// hunkEdits は、cur の行を b の行にする塊 hunks を、塊ごとの編集にして返す。
//
// 編集は、後ろの塊から順に並べる。編集の位置は逐次の数え方（buffer.Transaction）だが、後ろから適用すれば、前の塊の位置は cur の位置のままになる。
func hunkEdits(cur, b *buffer.Buffer, hunks []diff.Hunk) []buffer.Edit {
	edits := make([]buffer.Edit, 0, len(hunks))
	for _, h := range slices.Backward(hunks) {
		edits = append(edits, replaceLines(cur, b, h))
	}
	return edits
}

// slideHunks は、行を足すだけか消すだけの塊の位置を、関数などの区切りに合わせてずらす。
//
// 塊の前後に同じ行があると、同じ変更を違う位置の塊で表せる。"}" で終わる関数 f の後ろに関数を足した変更は、f の "}" の前に
// "}" から始まる行を足した変更とも読める。後のほうで編集すると、変わっていない f の範囲が、足した関数まで広がる。
// そこで、すぐ前の行が空行になる位置（無ければ、最も後ろの位置）を選ぶ。空行を見るのは、同じデコレーターや注釈で始まる関数が並ぶときに、
// 塊をデコレーターと関数の間に置かないためである。
//
// 隣の塊との間には、同じ行を 1 行以上残す（replaceLines が、塊の前の行の行末を編集の始まりに使うため）。
// 末尾に足すだけの塊は動かさない。
func slideHunks(cur, b *buffer.Buffer, hunks []diff.Hunk) {
	for i := range hunks {
		h := &hunks[i]
		if h.A.Len() > 0 && h.B.Len() > 0 || h.A.Start == cur.LineCount() {
			continue
		}
		lo, hi := 0, cur.LineCount()
		if i > 0 {
			lo = hunks[i-1].A.End + 1
		}
		if i+1 < len(hunks) {
			hi = hunks[i+1].A.Start - 1
		}
		text, s := b, h.B
		if h.B.Len() == 0 {
			text, s = cur, h.A
		}
		d := slideOffset(text, s, h.A.Start-lo, hi-h.A.End)
		h.A.Start, h.A.End, h.B.Start, h.B.End = h.A.Start+d, h.A.End+d, h.B.Start+d, h.B.End+d
	}
}

// slideOffset は、text の行の範囲 s を、中身の同じ変更のまま動かす行数を返す（規則は slideHunks）。上へ up 行、下へ down 行まで動かせる。
func slideOffset(text *buffer.Buffer, s diff.Span, up, down int) int {
	last := 0
	for last < down && text.Line(s.Start+last) == text.Line(s.End+last) {
		last++
	}
	for d := last; ; d-- {
		if s.Start+d == 0 || strings.TrimSpace(text.Line(s.Start+d-1)) == "" {
			return d
		}
		if d == -up || text.Line(s.Start+d-1) != text.Line(s.End+d-1) {
			return last
		}
	}
}

// reloadEdits は、バッファ cur の行を b の行にする 1 つの編集を返す。
// 先頭と末尾から同じ行を数えて除き、残った行の範囲を置き換える。行が同じなら空を返す。
func reloadEdits(cur, b *buffer.Buffer) []buffer.Edit {
	h := changedLines(cur, b)
	if h.A.Len()+h.B.Len() == 0 {
		return nil
	}
	return []buffer.Edit{replaceLines(cur, b, h)}
}

// changedLines は、cur（A の側）と b（B の側）の、前後の共通の行を除いた行の範囲を返す。行が同じなら、両側とも空である。
func changedLines(cur, b *buffer.Buffer) diff.Hunk {
	n, m := cur.LineCount(), b.LineCount()
	p := 0
	for p < n && p < m && cur.Line(p) == b.Line(p) {
		p++
	}
	s := 0
	for s < n-p && s < m-p && cur.Line(n-1-s) == b.Line(m-1-s) {
		s++
	}
	return diff.Hunk{A: diff.Span{Start: p, End: n - s}, B: diff.Span{Start: p, End: m - s}}
}

// linesOf は、バッファ b の範囲 s の行を返す。
func linesOf(b *buffer.Buffer, s diff.Span) []string {
	lines := make([]string, 0, s.Len())
	for i := s.Start; i < s.End; i++ {
		lines = append(lines, b.Line(i))
	}
	return lines
}

// replaceLines は、cur の行 h.A を b の行 h.B で置き換える編集を返す。h.A と h.B の両方が空であってはならない。
func replaceLines(cur, b *buffer.Buffer, h diff.Hunk) buffer.Edit {
	n := cur.LineCount()
	text := strings.Join(linesOf(b, h.B), "\n")
	endOf := func(i int) buffer.Position { return buffer.Position{Line: i, Byte: len(cur.Line(i))} }
	start := buffer.Position{Line: h.A.Start}
	switch {
	case h.A.Len() > 0 && h.B.Len() > 0:
		// 両方に行がある。
		return buffer.Edit{Range: buffer.Range{Start: start, End: endOf(h.A.End - 1)}, Text: text}
	case h.B.Len() > 0 && h.A.Start < n:
		// 行を足すだけ（h.A.Start 行目の前）。
		return buffer.Edit{Range: buffer.Range{Start: start, End: start}, Text: text + "\n"}
	case h.B.Len() > 0:
		// 末尾に行を足すだけ。
		return buffer.Edit{Range: buffer.Range{Start: endOf(n - 1), End: endOf(n - 1)}, Text: "\n" + text}
	case h.A.End < n:
		// 行を消すだけ（後ろに行が残る）。
		return buffer.Edit{Range: buffer.Range{Start: start, End: buffer.Position{Line: h.A.End}}}
	default:
		// 末尾の行を消すだけ（h.A.Start > 0。b にも行が 1 つ以上あるので、行は少なくとも 1 つ残る）。
		return buffer.Edit{Range: buffer.Range{Start: endOf(h.A.Start - 1), End: endOf(n - 1)}}
	}
}
