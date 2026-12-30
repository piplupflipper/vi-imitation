package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/piplupflipper/vi-imitation/internal/client"
	"github.com/piplupflipper/vi-imitation/internal/protocol"
	"github.com/piplupflipper/vi-imitation/internal/term"
)

// component は、-popup と -pane のときの本体で、部品の client として動く（基本設計 1.2、1.3。FR-67、FR-115）。
// server が端末多重化ソフトのポップアップかペインの中で起動する。sock（-connect）の server に繋ぎ、
// 部品 view を描き、受けたキーを server へ送る。server が部品を閉じるか、端末の入力が終わったら、端末を戻して終わる。
//
// req: FR-67, FR-115
func component(kind protocol.ClientKind, view uint64, in, out *os.File, logPath, sock string) error {
	if sock == "" {
		return errors.New("-connect が無いので、部品の client として繋げない")
	}
	logger, closeLog, err := openLog(logPath)
	if err != nil {
		return err
	}
	defer closeLog()
	ctx, stop, renotify := signalContext()
	defer stop()
	// 端末は、server に繋ぐ前に raw モードにする。利用者は、ペインかポップアップが開いた時からキーを打てる。raw モードにする前は、
	// <CR> が LF に変わり、<C-c> がこのプロセスを終わらせるので、その間を短くする（#791。FR-531）。
	tm, err := term.Open(in, out, term.Options{CookedEnter: true})
	if errors.Is(err, term.ErrNotTerminal) {
		return errNotTerminal
	}
	if err != nil {
		return fmt.Errorf("端末を開けない: %w", err)
	}
	tm.SetInterruptRestore(renotify)
	defer func() { _ = tm.Close() }() // Close は誤りを返さない
	conn, err := protocol.Dial(sock)
	if err != nil {
		_ = tm.Restore() // 繋げない理由を返す
		return fmt.Errorf("server に繋げない: %w", err)
	}
	return guard(tm.Restore, func() error {
		// 部品の client のペイン（tmux の分割したペインには TMUX_PANE が、herdr のプラグインのペインには HERDR_PANE_ID が入る）。
		// herdr のポップアップの中には入らない（#177 の「参考」）が、ポップアップではフォーカスを戻さないので要らない。
		// herdr app のペインには、その端末の番地が HC_TERMINAL_ID に入る（#440）。
		pane := cmp.Or(os.Getenv("TMUX_PANE"), os.Getenv("HERDR_PANE_ID"), os.Getenv("HC_TERMINAL_ID"))
		return componentUntil(ctx, tm, conn, func() error { return client.RunComponent(tm, conn, kind, view, pane, logger) })
	})
}

// componentFinishWait は、シグナルを受けた部品の client が、端末に届いていたキーを server へ送り終えるのを待つ上限である（仮）。
const componentFinishWait = 500 * time.Millisecond

// componentUntil は、部品の client として動く run を、ctx が終わったら終わらせる形で動かす。
// 端末多重化ソフトがポップアップかペインを閉じると、シグナルが届く。server が tmux のポップアップを閉じるときも同じである。閉じる前に
// 端末へ届いていたキーは、server が元の client のキーとして扱うので、送り終えてから接続を閉じる（#1143）。
// 送り終えなければ、componentFinishWait で接続を閉じる。閉じられて終わるのは誤りではないので、シグナルで終わったことは返さない。
func componentUntil(ctx context.Context, tm *term.Terminal, conn protocol.ClientConn, run func() error) error {
	defer context.AfterFunc(ctx, func() {
		tm.Finish() // 送り終えると、client.RunComponent が接続を閉じて戻る
		time.AfterFunc(componentFinishWait, func() { _ = conn.Close() })
	})()
	return run()
}
