package main

import (
	"errors"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/piplupflipper/vi-imitation/internal/term/ptytest"
)

// -popup-relay（herdr app の :terminal.popup の中継。#517）は、-- の後のコマンドを自分の pty で動かし、出力を自分の端末へ流す。
// server に繋げなくても（-connect のソケットが無い）コマンドを動かし、自分の端末の入力をコマンドへ書く。
// コマンドが 0 でない終了コードで終わったら、閉じ方を出してキーを待ち、同じ終了コードで終わる。端末の設定は起動の前に戻す。
//
// req: FR-356
func TestPopupRelayInPTY(t *testing.T) {
	sock := filepath.Join(t.TempDir(), "none.sock")
	p := startEditor(t, "-popup-relay", "1", "-connect", sock, "--", "/bin/sh", "-c", "read line; echo got=$line; exit 5")
	before := ptytest.Termios(t, p.tty)
	p.write(t, "hello\r")
	p.out.WaitForString(t, "got=hello")
	p.out.WaitForString(t, "シェルが 5 を返しました")
	p.write(t, "q")
	err := p.wait(t)
	if ee, ok := errors.AsType[*exec.ExitError](err); !ok || ee.ExitCode() != 5 {
		t.Errorf("終わり方 = %v, want 終了コード 5", err)
	}
	if after := ptytest.Termios(t, p.tty); after != before {
		t.Errorf("端末の設定が戻っていない:\n before %+v\n after  %+v", before, after)
	}
}
