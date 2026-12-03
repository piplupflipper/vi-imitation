package term

import (
	"fmt"
	"os"
	"syscall"

	"golang.org/x/sys/unix"
)

// OpenPTY は、新しい疑似端末（pty）の組を開く（herdr app の :terminal.popup の中継。#517）。
// master は中継が読み書きする側で、tty は中で動かすコマンドの端末にする側である。どちらも呼び出し側が閉じる。
// 外部のライブラリは使わず、Linux の /dev/ptmx を ioctl で開く（internal/term/ptytest と同じ手順。NFR-02）。
func OpenPTY() (master, tty *os.File, err error) {
	m, err := os.OpenFile("/dev/ptmx", os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		return nil, nil, fmt.Errorf("term: open pty: %w", err)
	}
	mfd, err := fdOf(m)
	if err == nil {
		err = unix.IoctlSetPointerInt(mfd, unix.TIOCSPTLCK, 0)
	}
	var n int
	if err == nil {
		n, err = unix.IoctlGetInt(mfd, unix.TIOCGPTN)
	}
	if err != nil {
		_ = m.Close() // 元の誤りを返す
		return nil, nil, fmt.Errorf("term: open pty: %w", err)
	}
	s, err := os.OpenFile(fmt.Sprintf("/dev/pts/%d", n), os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		_ = m.Close() // 元の誤りを返す
		return nil, nil, fmt.Errorf("term: open pty: %w", err)
	}
	return m, s, nil
}

// SetSize は、端末 f の大きさを cols 列 rows 行にする。f が pty の master なら、tty を制御端末にした前面のプロセスグループへ
// カーネルが SIGWINCH を送る。
func SetSize(f *os.File, cols, rows int) error {
	fd, err := fdOf(f)
	if err != nil {
		return err
	}
	ws := &unix.Winsize{Row: uint16(min(max(rows, 0), 0xffff)), Col: uint16(min(max(cols, 0), 0xffff))}
	if err := unix.IoctlSetWinsize(fd, unix.TIOCSWINSZ, ws); err != nil {
		return fmt.Errorf("term: set size: %w", err)
	}
	return nil
}

// GetSize は、端末 f の列数と行数を返す。端末でなければ誤りを返す。
func GetSize(f *os.File) (cols, rows int, err error) {
	fd, err := fdOf(f)
	if err != nil {
		return 0, 0, err
	}
	ws, err := unix.IoctlGetWinsize(fd, unix.TIOCGWINSZ)
	if err != nil {
		return 0, 0, fmt.Errorf("term: get size: %w", err)
	}
	return int(ws.Col), int(ws.Row), nil
}
