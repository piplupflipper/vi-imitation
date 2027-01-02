package editor

import (
	"errors"
	"path/filepath"

	"github.com/piplupflipper/vi-imitation/internal/command"
	"github.com/piplupflipper/vi-imitation/internal/command/ex"
	"github.com/piplupflipper/vi-imitation/internal/ui"
)

// Ex コマンドの動作（doAction）が、どこまで済んだかを返す値と、行の残りを実行しないときの知らせ（#1290）。
//
// "|" の右のコマンドは、左の動作の後の、カーソルのあるバッファで実行する。動作が別の所へ頼んだだけで戻ったときは、利用者が指した先は
// 別の client かシェルにあり、カーソルのあるバッファは、利用者が指したものではない。そこで、行の残りを実行せずに知らせる。
// 動作が別の所へ頼んだかと、動作が移った先のバッファは、動作の側が outcome で返す。行を進める側（runActions と navigator.RunActions）は、
// カーソルのあるバッファが替わったかなどから推測せずに、lineStop と outcome の next で決める。
//
// 動作が、問いか端末を渡した書き出しを待つ間に、別の client などが、行を打った画面を替えることがある。その行の残りは、利用者が見ている
// 画面に向けたものか決められないので、実行せずに知らせる（linePlace、resumeLine。#1294）。

// stopReason は、成り立った動作の右を実行しない理由の種類である。
type stopReason int

const (
	// stopNone は、操作した client の中で済んだので、右を続けることを表す。
	stopNone stopReason = iota
	// stopHandedOff は、別の所（別の client、client の端末、分割する新しいペイン）へ頼んだだけで戻ったことを表す。
	// 結果は後で決まり、利用者が続けて打つキーは、この client に届かない。
	stopHandedOff
	// stopInterrupted は、動作は成り立ったが、途中で利用者が <C-c> を打ち、待ち（保存の前の整形）をやめたことを表す。
	stopInterrupted
)

// outcome は、Ex コマンドの動作の結果のうち、誤りのほかのものである。ゼロ値は、操作した client の中で済んだことを表す。
type outcome struct {
	stop stopReason
	// why は、stop が stopHandedOff のときに、知らせの先頭に置く、場所と理由の文である（「z.txt は client 1 のタブなので」）。
	why string
	// next は、動作がカーソルを移した先で、行の残りを続けるバッファである。nil なら、動作を行ったバッファで続ける。
	next *bufferState
	// synced は、動作がファイルの中身と同じにしたバッファ（書き出したか、読み直したもの）である。動作が誤りか問いで終わっても、
	// それまでに同じにしたものを入れる（ほかのバッファの問いで止まった :wa）。
	synced []*bufferState
}

// movedTo は、同じ client の中で済み、カーソルをバッファ bs へ移した動作の結果を返す。
func movedTo(bs *bufferState) outcome { return outcome{next: bs} }

// handedOff は、別の所へ頼んだだけで戻った動作の結果を返す。name と reason は whyOf のものである。
func handedOff(name, reason string) outcome {
	return outcome{stop: stopHandedOff, why: whyOf(name, reason)}
}

// whyInterrupted は、保存の前の整形を <C-c> でやめた行の残りを、実行しない理由の文である。保存が成り立った後だけに使う。
const whyInterrupted = "整形を中断して保存したので"

// whyClosed は、行を打ったバッファ bs が閉じたので、行の残りを実行しない理由の文である。
func (e *Editor) whyClosed(bs *bufferState) string {
	return whyOf(e.bufferName(bs), " を閉じたので")
}

const (
	// notRun は、行の残りを実行していないことを、理由の後に続ける文である。
	notRun = "、残りを実行していません"
	// noticeColumns は、行の残りを実行していないことまでを収める桁数で、端末のふつうの幅である。
	noticeColumns = 80
	// noticeNameColumns は、縮めた名前に残す桁数の下限である。
	noticeNameColumns = 8
)

// whyOf は、行の残りを実行しない理由の文を、場所を表すファイルの名前 name（パスなら最後の要素だけを使う）と、続く文 reason から作る。
// 名前が長くて、残りを実行していないことまでが noticeColumns に収まらなければ、名前の後ろを切って "…" を付ける。
func whyOf(name, reason string) string {
	name = filepath.Base(name)
	room := max(noticeColumns-ui.StringWidth(reason+notRun, 0), noticeNameColumns)
	if ui.StringWidth(name, 0) <= room {
		return name + reason
	}
	runes := []rune(name)
	for len(runes) > 0 && ui.StringWidth(string(runes)+"…", 0) > room {
		runes = runes[:len(runes)-1]
	}
	return string(runes) + "…" + reason
}

// linePlace は、Ex の行が、問いか端末を渡した書き出しを待ち始めたときの、行を打ったバッファ（カーソルのあるバッファ）である。
// 続きの動作は、待つ間に画面が替わっても、このバッファで行う。
type linePlace struct {
	bs *bufferState
	// path は、待ち始めたときの bs のパスである。名前の無い空のバッファは、別のファイルを開くときに使い直す（reusable）ので、パスも比べる。
	path string
	// name は、待ち始めたときの bs の名前である（知らせに使う）。
	name string
}

// linePlace は、行を打ったバッファ bs で待ち始めるときの linePlace を返す。
func (e *Editor) linePlace(bs *bufferState) linePlace {
	return linePlace{bs: bs, path: bs.path, name: e.bufferName(bs)}
}

// whyLeft は、待ち始めたときの at から、読み込んでいる client の画面が替わっていれば、行の残りを実行しない理由の文を返す。
// 替わっていないか、替わった後に元へ戻っていれば、空を返す。
func (e *Editor) whyLeft(at linePlace) string {
	if e.cur == at.bs && at.bs.path == at.path {
		return ""
	}
	return whyOf(at.name, " から画面が替わったので")
}

// switchedError は、マクロの再生の途中の動作が、カーソルをバッファ to へ移したことを表す（command.ErrBufferSwitched）。再生の残りは to で続ける。
type switchedError struct{ to *bufferState }

func (s *switchedError) Error() string { return command.ErrBufferSwitched.Error() }

func (s *switchedError) Unwrap() error { return command.ErrBufferSwitched }

// switchedTo は、command.ErrBufferSwitched を表す誤り err で止めた再生の残りを、続けるバッファを返す。
// Ex コマンドの動作は、移った先を switchedError で返す。キーの操作と拡張機能のコマンドは返さないので、カーソルのあるバッファにする。
func (e *Editor) switchedTo(err error) *bufferState {
	var s *switchedError
	if errors.As(err, &s) {
		return s.to
	}
	return e.cur
}

// lineStoppedError は、成り立った動作の後の、行の残りと、マクロの残りのキーを実行しないことを表す。
// マクロの再生の途中では、navigator.RunActions がこれを誤りとして返し、command.State が再生を止める。
type lineStoppedError struct {
	// why は、知らせの先頭に置く理由の文である。
	why string
	// left は、行に、実行しなかった動作かコマンドがあるかである。無ければ、マクロの残りのキーがあるときだけ知らせる。
	left bool
	// rest は、実行しなかったコマンドの文字列である。残りが、同じコマンドの続きの動作（:wq の :q）だけなら空である。
	rest string
}

func (s *lineStoppedError) Error() string { return s.why + notRun }

// text は、知らせの文を返す。幅が足りずに切れても理由が残るように、コマンドの文字列を最後に置く。
func (s *lineStoppedError) text() string {
	if s.rest == "" {
		return s.Error()
	}
	return s.Error() + ": " + s.rest
}

// lineStop は、行 line の動作が out で成り立った後に、残りの動作 acts と行の残りを実行しないなら、その理由を返す。続けるなら nil を返す。
// <C-c> で待ちをやめた行でも、残りが無ければ nil を返す（マクロの残りのキーは、command.State.Interrupted が止める）。
func lineStop(out outcome, acts []ex.Action, line *command.ExLine) *lineStoppedError {
	switch out.stop {
	case stopHandedOff:
		return stopWith(out.why, acts, line)
	case stopNone, stopInterrupted:
		// 中断は、問いと端末を渡した書き出しをまたいで残るように、行の記録（runAction の NoteInterrupted）で見る。
	}
	if !line.Interrupted() {
		return nil
	}
	if s := stopWith(whyInterrupted, acts, line); s.left {
		return s
	}
	return nil
}

// stopWith は、理由 why で、残りの動作 acts と行 line の残りを実行しないことを表す値を返す。
func stopWith(why string, acts []ex.Action, line *command.ExLine) *lineStoppedError {
	rest, more := line.Rest()
	return &lineStoppedError{why: why, left: more || len(acts) > 0, rest: rest}
}

// tellStopped は、行の残りを実行しなかったことを、読み込んでいる client のメッセージの行と、メッセージの履歴に出す。
// 履歴にも残すのは、頼んだ先の結果（タブを切り出した知らせなど）が、後からメッセージの行を上書きするためである。
// client が終わる途中なら、知らせる先が無いので、何もしない。
//
// req: FR-08
func (e *Editor) tellStopped(s *lineStoppedError) {
	if e.quit {
		return
	}
	e.message = warnMessage(s.text())
	e.noteMessage(e.message)
}

// dropRest は、問いへの答えか、待つ間に起きたことのために、残りの動作 acts と行 line の残りを実行しないことを、理由 why で知らせる。
// 残りが無ければ、何もしない。
func (e *Editor) dropRest(why string, acts []ex.Action, line *command.ExLine) {
	if s := stopWith(why, acts, line); s.left {
		e.tellStopped(s)
	}
}
