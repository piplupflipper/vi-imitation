package term

import (
	"errors"
	"fmt"
	"syscall"
)

// このファイルは、利用者の <C-z> と :suspend で、シェルの背面へ移す操作である（基本設計 4.9。FR-453、FR-454）。

// ErrNoJobControl は、本体のプロセスグループが孤立していて（orphanedPgrp）、止めても fg で続けさせるシェルが無いので、
// Suspend が何もしなかったことを表す。
var ErrNoJobControl = errors.New("term: no shell can resume this process group")

// ErrNotHeld は、端末を既に手放している（Restore の後、Release の間、一時停止の途中）ので、Suspend が何もしなかったことを表す。
var ErrNotHeld = errors.New("term: the terminal is not held")

// Suspend は、端末を Open の前の状態に戻してから、本体のプロセスグループの全体を止め、続けられて端末に入り直すまで戻らない。
// 続いたら、一時停止（SIGTSTP）からの再開と同じく、raw モードと代替画面に入り直し、Resize のイベントを送って全体を描き直させる。
//
// 自分だけでなくグループの全体を止めるのは、エディタを子として起動したスクリプトや git がいると、シェルが見ているのはその親のプロセスで、
// エディタだけが止まってもシェルは前面を取り戻さないためである。
// シグナルは、SIGTSTP でなく SIGSTOP にする。グループの中に SIGTSTP を無視するか捕まえるプロセスがいても、必ず全体が止まる。
//
// 止めるのは端末を戻し終えた後である。先に止めると、シェルが前面を取って自分の端末の設定にした後に、こちらが設定を変えうる。
// 孤立しているかは、端末に触る前に確かめる。孤立していれば画面を切り替えずに ErrNoJobControl を返す。
//
// bg で背面のまま続けられたら、端末に入り直すところで SIGTTOU によりまた止まるので、fg で前面に戻るまで戻らない。
// Terminal の入力のイベントを読む goroutine が動いている間に呼ぶ。
//
// req: FR-453, FR-454
func (t *Terminal) Suspend() error {
	if orphanedPgrp() {
		return ErrNoJobControl
	}
	// 前の再開（外からの kill -TSTP など）の知らせが残っていれば捨てる。
	select {
	case <-t.resumed:
	default:
	}
	if !t.suspend() {
		return ErrNotHeld
	}
	if err := syscall.Kill(0, syscall.SIGSTOP); err != nil {
		t.resume()
		return fmt.Errorf("term: stop: %w", err)
	}
	// 自分へのシグナルでも、kill(2) が戻ってから止まるまでに少し進むことがある。再開（SIGCONT）を loop が処理するまで待つ。
	select {
	case <-t.resumed:
	case <-t.loopDone:
	}
	return nil
}
