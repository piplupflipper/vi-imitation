package editor

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/piplupflipper/vi-imitation/internal/buffer"
	"github.com/piplupflipper/vi-imitation/internal/command"
	"github.com/piplupflipper/vi-imitation/internal/command/ex"
	"github.com/piplupflipper/vi-imitation/internal/editcmd"
	"github.com/piplupflipper/vi-imitation/internal/ui"
)

// DefaultCheckInterval は、開いているバッファのファイルが外で変わっていないかを確かめる間隔の既定値（仮）である（基本設計 6.7）。
// エージェントがディスクへ直接書いた変更を、利用者が気づく前に画面へ出すため、Vim の契機（フォーカスの復帰、:checktime）を待たずに定期的に確かめる。
// 1 回の確認はバッファごとに stat を 1 回呼ぶだけなので、1 秒にした。
const DefaultCheckInterval = time.Second

// errChangedOnDisk は、:w が、読み込んだ後にファイルが外で変わっていたことを見つけたことを表す。
// 呼び出し側（runActions）は誤りとして知らせず、Vim と同じく書き込むかを問う。
var errChangedOnDisk = errors.New("読み込んだ後にファイルが変更されています")

// editorFileCheck は、外での変更の確認の状態のうち、本体の全体で 1 つだけ持つものである（Editor.fileCheck）。
// バッファごとの状態（disk、seen、notice）は bufferState が、表示中の問いは、ほかの問いと共用の Editor.confirming の prompt が持つ。
// 読み書きするのはイベントループの goroutine だけである。確かめる goroutine には、始めるときに done と stat の値を渡す（startCheck）。
type editorFileCheck struct {
	// done は、別の goroutine で確かめた外での変更の結果を、イベントループへ渡す（startCheck）。
	done chan []fileResult
	// running は、外での変更を別の goroutine で確かめている途中かである。
	running bool
	// ask は、確かめている途中の結果で、W11〜W13 を問ってよいか（:checktime が求めた確認か）である。
	ask bool
	// stat は、外での変更の確認で使う stat である。nil なら statFile を使う。テストが、戻らない stat に差し替える。
	stat func(string) (fileStamp, error)
	// start は、外での変更の確認を別の goroutine で始めた時刻、warned はその確認が長引いていると知らせたかである。
	start  time.Time
	warned bool
	// stall は、確認が長引いていると知らせるまでの時間である。0 なら checkStallTimeout を使う。テストが短くする。
	stall time.Duration
}

// fileStamp は、ディスク上のファイルの状態（有無、更新時刻、大きさ）である。外での変更の検知に使う（基本設計 6.7）。
// Vim と同じく、中身ではなく更新時刻と大きさで変更を見分ける。更新時刻の刻みより短い間に同じ大きさで書き換えられると見逃す。
type fileStamp struct {
	exists bool
	mtime  time.Time
	size   int64
}

// statFile は、path のファイルの状態を返す。ファイルが無ければ exists が false の値を返し、誤りにしない。
func statFile(path string) (fileStamp, error) {
	fi, err := os.Stat(path)
	if errors.Is(err, os.ErrNotExist) {
		return fileStamp{}, nil
	}
	if err != nil {
		return fileStamp{}, err
	}
	return fileStamp{exists: true, mtime: fi.ModTime(), size: fi.Size()}, nil
}

// differs は、s と o が違う状態かを返す。
func (s fileStamp) differs(o fileStamp) bool {
	return s.exists != o.exists || !s.mtime.Equal(o.mtime) || s.size != o.size
}

// setDisk は、バッファとファイルの内容が一致した時点（読み込み、書き出し、読み直し）のファイルの状態を記録する。
// 記録していた外での変更の問い（notice）は、もう当たらないので消す。
// 同じ時点で、バッファのパスの symlink をたどった先のパス（resolved）も求め直して覚える（-remote の受け渡しが比べる。handOver。FR-342）。
func (bs *bufferState) setDisk(st fileStamp) {
	bs.disk, bs.seen = st, st
	bs.notice = ""
	bs.resolved = resolvePath(bs.path)
}

// resolvePath は、絶対パス path の symlink をたどった先の絶対パスを返す（filepath.EvalSymlinks）。
// たどれない（ファイルが無い、権限が無い）か path が空なら、path をそのまま返す。
func resolvePath(path string) string {
	if path == "" {
		return ""
	}
	if r, err := filepath.EvalSymlinks(path); err == nil {
		return r
	}
	return path
}

// promptKey は、本体の問いへのキーを処理する。答えの処理が新しい問いを出すことがある（:w|w のような続きの動作）。
func (e *Editor) promptKey(k editcmd.Key) {
	p := e.confirming.prompt
	e.confirming.prompt = nil
	e.message = noMessage
	switch {
	case !p.answer(k):
		e.confirming.prompt = p
	case p.answered != nil:
		p.answered()
	}
}

// runActions は、行 line の Ex コマンドが求めた動作（:w、:q、:e など）を順に行う。すべて行えたら ok は true で、next は、行の残りを
// 実行するバッファである。動作の結果が移った先（outcome の next）を持てばそのバッファ、持たなければ bs になる。
// 動作が失敗したら誤りを知らせ、残りの動作と行の残りを捨てて false を返す（Vim は :w が失敗すると右のコマンドを実行しない）。
// :w が外での変更を見つけたら、書き込むかを問い（askWrite）、残りは答えが y のときに行う。このときも false を返す。
// 動作が、残りを続けない形で済んだ（lineStop）ら、残りを実行しなかったことを知らせて false を返す。
// 閉じる動作の前には、待つ間に届いた編集を失わないかを確かめる（prepareAction）。
//
// req: FR-08
func (e *Editor) runActions(bs *bufView, acts []ex.Action, line *command.ExLine) (next *bufView, ok bool) {
	// 動作は、利用者のキーで実行したコマンド（Ex コマンド）のものである。移る理由をキーからの実行にする（switchTo。FR-154）。
	e.keyActions++
	defer func() { e.keyActions-- }()
	next = bs
	for i := 0; i < len(acts); i++ {
		var (
			out outcome
			err error
			pe  *permissionError
		)
		acts, out, err = e.runAction(bs, acts, i, line)
		a := acts[i]
		switch {
		case err == nil:
			if s := lineStop(out, acts[i+1:], line); s != nil && s.left {
				e.tellStopped(s)
				return next, false
			}
			if out.next != nil {
				next = out.next
			}
			continue
		case errors.Is(err, errChangedOnDisk):
			e.askWrite(bs, a, acts[i+1:], line)
		case errors.As(err, &pe):
			// 権限の不足で書けなかった。権限を上げて書くかを問い、続きの動作は書けた後に行う（FR-79、FR-116）。
			e.askElevate(bs, a, acts[i+1:], pe, line)
		default:
			e.showError(err)
		}
		return next, false
	}
	return next, true
}

// runAction は、バッファ bs で打った行 line が求めた動作 acts の i 番目を、待つ間に届いた編集を失わないかを確かめてから（prepareAction）行い、
// 結果を行に記録する。返す acts は、i 番目の前に動作を足すことがある。そのときの i 番目は、足した動作である。
//
//   - 成り立ったら、行い終えた動作として記録する（ex.Line の Did）
//   - ファイルと同じ中身にしたバッファ（outcome の synced）では、動作の成否によらず、前の書き出しの間に編集された記録（ex.Line の NoteEdited）を
//     消す。:wa が、書き終えた後に、ほかのバッファの問いで止まったときも、書き終えたバッファは失うものが無いためである
//   - 利用者が <C-c> で待ちをやめたら、動作の成否によらず記録する（ex.Line の NoteInterrupted）。問いの答えの後に書けたときも、残りを止めるためである
func (e *Editor) runAction(bs *bufView, acts []ex.Action, i int, line *command.ExLine) ([]ex.Action, outcome, error) {
	acts, err := e.prepareAction(bs, acts, i, line)
	if err != nil {
		return acts, outcome{}, err
	}
	out, err := e.doAction(bs, acts[i])
	if out.stop == stopInterrupted {
		line.NoteInterrupted()
	}
	for _, o := range out.synced {
		line.NoteEdited(o.buf, false)
	}
	if err != nil {
		return acts, out, err
	}
	line.Did(acts[i])
	return acts, out, nil
}

// resumeLine は、問いか端末を渡した書き出しを待つために、at で止めた行 line を続ける。止めたコマンドの残りの動作 acts（:wq の :q など）を、
// 行を打ったバッファで行い、すべて成り立ったら、行の残りを実行する。
// 待つ間に、行を打った画面が替わっていれば（whyLeft）、そのことを行に記録する（ex.Line の NoteLeft）。行の残りは continueLine が止める。
func (e *Editor) resumeLine(at linePlace, acts []ex.Action, line *command.ExLine) {
	if why := e.whyLeft(at); why != "" {
		line.NoteLeft(why)
	}
	if next, ok := e.runActions(at.bs, acts, line); ok {
		_ = e.continueLine(next, line) // 失敗は handleResult が知らせる
	}
}

// continueLine は、行 line の残りを、バッファ bs で実行し、失敗（無ければ nil）を返す。
// 残りが無いか、前の動作（:q など）で client が終わるなら、何もしない。
// bs が閉じていて、カーソルが別のバッファにあれば（権限を上げた書き出しの間にタブが替わった :w|q|1d の 1d）、残りを実行せずに知らせる。
//
// 待つ間に、行を打った画面が替わっていれば（ex.Line の Left）、替わった先が :b の移る先と同じでも、残りを実行せずに知らせる。
// 次のコマンドが :q なら実行する。利用者が指した bs のタブを閉じるだけで、本文もファイルも変えないためである。ただし、カーソルが bs にあれば、
// bs が別のファイルに使い直されたか、次の待ちの間に画面が元へ戻ったので、:q も実行しない。
//
// req: FR-08
func (e *Editor) continueLine(bs *bufView, line *command.ExLine) error {
	if !line.More() || e.quit {
		return nil
	}
	if bs != e.cur && !slices.Contains(e.bufs, bs.bufferState) {
		e.dropRest(e.whyClosed(bs.bufferState), nil, line)
		return nil
	}
	if why := line.Left(); why != "" && (bs == e.cur || !line.QuitNext()) {
		e.dropRest(why, nil, line)
		return nil
	}
	return e.handleResult(bs, bs.state.ContinueLine(line))
}

// askWrite は、Vim の「WARNING: The file has been changed since reading it!!!」と同じく、外で変わったファイルへ書き込むかを問う。
// y なら、:w! と同じく確かめずに書き出し、続きの動作（:wq の :q など）と行の残りを続ける。
// n か <Esc> なら、書き出しも続きも行わず、残りがあれば、実行しなかったことを知らせる。
//
// req: FR-08
func (e *Editor) askWrite(bs *bufView, a ex.Action, rest []ex.Action, line *command.ExLine) {
	at := e.linePlace(bs)
	e.confirming.prompt = &prompt{
		text: "警告: 読み込んだ後にファイルが変更されています!!! 本当に書き込みますか (y/n)?",
		answer: func(k editcmd.Key) bool {
			switch k {
			case editcmd.Rune('y'):
				a.Force = true
				e.resumeLine(at, append([]ex.Action{a}, rest...), line)
			case editcmd.Rune('n'), editcmd.Esc:
				e.dropRest("書き込まなかったので", rest, line)
			default:
				return false
			}
			return true
		},
	}
}

// writeConflict は、:w（バッファのファイルへの書き出し）の前に、ファイルが外で変わっていないかを確かめる（Vim と同じ）。
//   - 読み込んだとき（最後に書き出したとき）より後に更新時刻か大きさが変わっていれば errChangedOnDisk を返す
//   - 読み込んだときに無かったファイルが、今はあれば E13 を返す（Vim 9.1 も、新しいファイルの編集中に外で作られたファイルへの :w は E13）
//
// 読み込んだ後に消されたファイルへは、確かめずに書き出す（Vim と同じ）。状態を得られなければ、書き出しの誤りに任せる。
func writeConflict(bs *bufferState) error {
	now, ok := stampOf(bs.path)
	switch {
	case !ok:
		// 状態を得られなければ、書き出しの誤りに任せる。
	case !bs.disk.exists && now.exists:
		return errFileExists
	case bs.disk.exists && now.exists && bs.disk.differs(now):
		return errChangedOnDisk
	}
	return nil
}

// stampOf は、statFile の結果を、得られたかどうかの真偽で返す。
func stampOf(path string) (fileStamp, bool) {
	st, err := statFile(path)
	return st, err == nil
}

// checkInterval は、外での変更を確かめる間隔を返す。0 なら確かめない。
func (e *Editor) checkInterval() time.Duration {
	switch {
	case e.cfg.CheckInterval < 0:
		return 0
	case e.cfg.CheckInterval == 0:
		return DefaultCheckInterval
	}
	return e.cfg.CheckInterval
}

// autoRead は、未変更のバッファのファイルが外で変わったときに、問わずに読み直すかを返す（Config.AutoRead）。
func (e *Editor) autoRead() bool {
	return e.cfg.AutoRead == nil || *e.cfg.AutoRead
}

// idle は、利用者が入力の途中でなく、外での変更を確かめて結果を反映してよいかを返す。
// ノーマルモードで、キーの解釈の途中でも利用者のキーマップの接頭辞の途中でもなく、処理していないキーが無く、
// 問い（Ex の確認、本体の問い、choice/ask、hit-enter）を出していないときである。
// 編集中の行がその場で置き換わったり、問いが入力の途中に割り込んだりしないためである。
func (e *Editor) idle() bool {
	st := e.cur.state
	return !e.asking() && e.shell == nil && !e.replayPending() && e.activeChoice() == nil && !e.hitEnter() && e.keys.empty() && !e.remap.pendingKeys() &&
		st.Mode() == command.ModeNormal && !st.Pending()
}

// fileResult は、別の goroutine で確かめた、1 つのバッファのファイルの状態である（startCheck）。
type fileResult struct {
	// bs は、結果を返す先のバッファである。確かめる goroutine は読まない（見分けるためだけに持つ）。
	bs *bufferState
	// path と seen は、確かめ始めた時点のバッファのパスと、最後に確かめた状態である。結果を反映する時点で違えば捨てる。
	path string
	seen fileStamp
	now  fileStamp
	// b は、ファイルが変わっていて、あったときに読んだ内容である。readErr は読めなかった理由である。
	b       *buffer.Buffer
	readErr error
}

// startCheck は、開いているバッファのファイルが外で変わっていないかを、別の goroutine で確かめ始める（基本設計 2.1、6.7）。
// 結果は fileCheck.done からイベントループへ届き、applyCheck が反映する。
// stat とファイルの読み込みをイベントループで行わないのは、大きなファイルの読み込みと、止まりうるファイルシステムの stat で
// キー入力の処理を待たせないためである。
// ask が true なら（:checktime）、結果の問いをその場で出す。確かめている途中なら、新しく始めずに ask だけを引き継ぐ。
func (e *Editor) startCheck(ask bool) {
	if e.fileCheck.running {
		e.fileCheck.ask = e.fileCheck.ask || ask
		return
	}
	var jobs []fileResult
	for _, bs := range e.bufs {
		if bs.path != "" {
			jobs = append(jobs, fileResult{bs: bs, path: bs.path, seen: bs.seen})
		}
	}
	if len(jobs) == 0 {
		return
	}
	e.fileCheck.running, e.fileCheck.ask = true, ask
	e.fileCheck.start, e.fileCheck.warned = time.Now(), false
	done, stop := e.fileCheck.done, e.stop
	stat := e.fileCheck.stat
	if stat == nil {
		stat = statFile
	}
	go func() {
		defer e.recoverPanic()
		for i := range jobs {
			j := &jobs[i]
			now, err := stat(j.path)
			if err != nil {
				// 状態を得られなければ、変わっていないものとして扱う。
				now = j.seen
			}
			j.now = now
			if now.exists && now.differs(j.seen) {
				j.b, j.readErr = buffer.ReadFile(j.path)
			}
		}
		select {
		case done <- jobs:
		case <-stop:
		}
	}()
}

// applyCheck は、別の goroutine で確かめた結果を反映する。画面を描き直す要があれば true を返す。
// 反映する時点で利用者が入力の途中なら（idle でない）、何もせずに捨てる。最後に確かめた状態を更新しないので、次の確認でまた見つかる。
// 確かめている間にバッファが読み直されたり、書き出されたり、閉じられたりしたら、そのバッファの結果は捨てる。
func (e *Editor) applyCheck(rs []fileResult) bool {
	e.fileCheck.running = false
	ask := e.fileCheck.ask
	e.fileCheck.ask = false
	if !e.idle() {
		return false
	}
	changed := false
	for _, r := range rs {
		if !slices.Contains(e.bufs, r.bs) || r.bs.path != r.path || r.bs.seen.differs(r.seen) || !r.now.differs(r.seen) {
			continue
		}
		e.checkFile(r, ask)
		changed = true
	}
	if ask && e.askNotice() {
		changed = true
	}
	return changed
}

// checkFile は、バッファのファイルが、最後に確かめた後に外で変わっていた結果 r を、Vim と同じく次のように扱う。
//   - 消えた: E211 の警告を出す
//   - 未変更のバッファで、ファイルの中身がバッファと同じ: 何も出さず、読み込んだときの状態を更新する
//   - 未変更のバッファで、autoread が有効: 読み直す（:e と同じくアンドゥで戻れる）
//   - それ以外: W11（未変更のバッファ）、W12（変更のあるバッファ）、W13（読み込んだときに無かったファイル）の問いを記録し、
//     警告のメッセージで知らせる。問いは安全な時点（askNotice）で出す
//
// 一度知らせた変更は、ファイルがまた変わるまで知らせない（Vim と同じ）。ただし問いで読み込まなかった変更は、
// :w の確認（writeConflict）では変わったままに扱う（Vim 9.1 で、W11 に OK と答えた後の :w は警告を出す）。
//
// 誤りと警告は、操作中の client に出し、バッファをタブに持つ client にも出す（showBoth）。読み直した知らせは、バッファをタブに持つ client に
// 出す（tellAsker）。どの client のタブでもなければ、どれも操作中の client に出す。
// 読み直したときに、同じバッファの誤りか警告（消えたファイルの E211 など）が行に出ていれば、読み直した知らせに替える（settleFailure）。
// ask（:checktime が求めた確認で、続けて askNotice が問う）なら、W11〜W13 の警告は、問いを出す操作中の client だけに出す。
// 続けて出る問いが同じ文を含むためである。
// ただし、バッファの client に前の警告（E211 など）が出ていれば、もう当たらないので、そこも今の警告に替える。
//
// req: FR-08
func (e *Editor) checkFile(r fileResult, ask bool) {
	bs, now := r.bs, r.now
	bs.seen = now
	if !now.exists {
		e.showBoth(bs.tabOwner(), shownNotice{bs: bs}, func(e session) ui.Message {
			return warnMessage(fmt.Sprintf("E211: ファイル \"%s\" はもう存在しません", e.shortName(bs)))
		})
		return
	}
	if !bs.buf.Modified() {
		if r.readErr != nil {
			e.showBoth(bs.tabOwner(), shownNotice{bs: bs}, func(e session) ui.Message {
				return ui.Message{Text: fmt.Sprintf("%s を読めません: %v", e.shortName(bs), r.readErr), Level: ui.MessageError}
			})
			return
		}
		if sameContent(bs.buf, r.b) {
			bs.disk = now
			return
		}
		if e.autoRead() {
			r.b.SetFixEndOfLine(bs.buf.FixEndOfLine())
			e.reloadFromDisk(bs.view, r.b)
			bs.setDisk(now)
			text := func(e session) ui.Message {
				return infoMessage(fmt.Sprintf("\"%s\" は外で変更されたので読み直しました", e.shortName(bs)))
			}
			e.settleFailure(bs, func() ui.Message { return text(e.here()) }) // E211 などを出したままなら、操作中の client でも替える
			e.tellAsker(bs.tabOwner(), text)
			return
		}
	}
	bs.notice = e.changedText(bs)
	owner := bs.tabOwner()
	if ask && owner != nil && !e.viewOf(owner).showsFailure(bs) {
		owner = nil
	}
	e.showBoth(owner, shownNotice{bs: bs, changed: &now}, func(e session) ui.Message { return warnMessage(e.changedText(bs) + " (:checktime で確かめる)") })
}

// changedText は、外で変わったファイルのバッファ bs の、W11〜W13 の警告の文を、読み込んでいる client に出す形で返す。
func (e *Editor) changedText(bs *bufferState) string {
	name := e.shortName(bs)
	switch {
	case bs.buf.Modified():
		return fmt.Sprintf("W12: 警告: ファイル \"%s\" が変更され、バッファも変更されています", name)
	case !bs.disk.exists:
		return fmt.Sprintf("W13: 警告: 編集を始めた後にファイル \"%s\" が作成されました", name)
	}
	return fmt.Sprintf("W11: 警告: 編集を始めた後にファイル \"%s\" が変更されました", name)
}

// askNotice は、記録した外での変更の問い（W11〜W13）を、出してよい時点（idle）なら 1 つ出す。出したら true を返す。
// 出してよい時点は、:checktime の後と、拡張機能のコマンドの後である（Vim が問いを出す :checktime とシェルのコマンドの後に当たる）。
// 定期的な確認の時点では出さない。利用者がノーマルモードのコマンドを打っている途中に割り込み、
// 続くキー（o や l）を答えとして取ってしまうためである（PR #149 のレビュー）。
// :w の前は、書き込むかの問い（askWrite）が同じ変更を問うので、ここでは出さない。
// 利用者が答えたら、ほかの client に出ている同じ変更の警告を消す（clearAnswered）。読み直せなければ、食い違いが残っているので消さない。
func (e *Editor) askNotice() bool {
	if !e.idle() {
		return false
	}
	for _, bs := range e.bufs {
		if bs.notice == "" {
			continue
		}
		text := bs.notice
		bs.notice = ""
		changed, failed := bs.seen, false // 読み直すと bs.seen が変わるので、問うた変更の状態を取っておく
		e.confirming.prompt = &prompt{
			text: text + " [O]K, (L)oad File:",
			answered: func() {
				if !failed {
					e.clearAnswered(bs, changed)
				}
			},
			answer: func(k editcmd.Key) bool {
				switch k {
				case editcmd.Rune('l'), editcmd.Rune('L'), editcmd.Rune('a'), editcmd.Rune('A'):
					// a（Vim の Load File (a)nd Options）は、読み直すオプションが無いので l と同じにする。
					if err := e.reloadFile(bs.view); err != nil {
						failed = true // 食い違いは残っている
						e.showError(err)
					}
				case editcmd.Rune('o'), editcmd.Rune('O'), editcmd.Esc, editcmd.Special(editcmd.CodeEnter):
				default:
					return false
				}
				return true
			},
		}
		return true
	}
	return false
}

// checkTime は、:checktime を行う。記録した問いがあれば出し、無ければ外での変更をすぐに確かめ、見つけた問いを出す。
//
// req: FR-08
func (e *Editor) checkTime() {
	if e.askNotice() {
		return
	}
	if e.fileCheck.running && time.Since(e.fileCheck.start) >= e.stallTimeout() {
		// 前の確認が戻らない（stat が固まっている）。黙って待たずに知らせる。終われば、その結果で問う。
		e.fileCheck.ask = true
		e.warnStalled()
		return
	}
	e.startCheck(true)
}

// checkStallTimeout は、外での変更の確認が終わらないと知らせるまでの時間（仮）である。
// NFS のように stat が戻らないファイルシステムで、定期的な確認と :checktime が黙って止まって見えないようにする。
const checkStallTimeout = 5 * time.Second

func (e *Editor) stallTimeout() time.Duration {
	if e.fileCheck.stall > 0 {
		return e.fileCheck.stall
	}
	return checkStallTimeout
}

// checkStalled は、定期的な確認の時点で、前の確認が期限を過ぎても終わっていなければ、1 回だけ知らせる。知らせたら true を返す。
// 固まった goroutine の上に新しい確認を重ねても同じところで止まるので、新しくは始めず、終わるのを待つ。
func (e *Editor) checkStalled() bool {
	if !e.fileCheck.running || e.fileCheck.warned || time.Since(e.fileCheck.start) < e.stallTimeout() {
		return false
	}
	e.warnStalled()
	return true
}

// warnStalled は、外での変更の確認が終わらないことを知らせる。
func (e *Editor) warnStalled() {
	e.fileCheck.warned = true
	e.message = ui.Message{
		Text:  fmt.Sprintf("警告: 外での変更の確認が %d 秒たっても終わりません（ファイルシステムが応答していない可能性があります）", int(time.Since(e.fileCheck.start).Seconds())),
		Level: ui.MessageWarning,
	}
}

// shortName は、問いと警告に出すバッファの名前を返す。作業ディレクトリの下のファイルなら相対パスにする。
// 問いの答え方（[O]K, (L)oad File:）を行の末尾に置くので、絶対パスで行の幅を超えて答え方が見えなくなるのを避けるためである（Vim も開いたときの名前で出す）。
func (e *Editor) shortName(bs *bufferState) string {
	if rel, err := filepath.Rel(e.workDir(), bs.path); err == nil && filepath.IsLocal(rel) {
		return rel
	}
	return displayName(bs)
}

// sameContent は、バッファ a と b の内容（書き出したときのファイルの中身を決めるもの）が同じかを返す。
// 全文の文字列を作らずに、行ごとに比べる。
func sameContent(a, b *buffer.Buffer) bool {
	if a.LineCount() != b.LineCount() || a.HasTrailingNewline() != b.HasTrailingNewline() || a.NoLines() != b.NoLines() {
		return false
	}
	for i := range a.LineCount() {
		if a.Line(i) != b.Line(i) {
			return false
		}
	}
	return true
}

// reloadFile は、バッファ bs をファイルから読み直す（:e、:e!、W11〜W13 の問いの (L)oad File）。
// ファイルが無ければ、行の無いバッファにする。読み直したときのファイルの状態を記録する。
func (e *Editor) reloadFile(bs *bufView) error {
	st, _ := statFile(bs.path)
	b, err := buffer.ReadFile(bs.path)
	switch {
	case errors.Is(err, os.ErrNotExist):
		b = buffer.New("")
	case err != nil:
		return fmt.Errorf("%s を読めません: %w", filepath.Base(bs.path), err)
	}
	e.reloadFromDisk(bs, b)
	bs.setDisk(st)
	return nil
}
