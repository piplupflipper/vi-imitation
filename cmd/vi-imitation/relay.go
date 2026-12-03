package main

import (
	"fmt"
	"os"
	"strconv"

	"github.com/piplupflipper/vi-imitation/internal/client"
	"github.com/piplupflipper/vi-imitation/internal/protocol"
)

// exitCodeError は、run が返す、その値の終了コードで終わることを表す誤りである（-popup-relay の中のコマンドの終了コード。#517）。
// main は、文言を出さずに os.Exit で終わる。0 は返さない（0 なら run は nil を返す）。
type exitCodeError int

func (c exitCodeError) Error() string { return "終了コード " + strconv.Itoa(int(c)) }

// popupRelay は、-popup-relay のときの本体で、herdr app の :terminal.popup の中継として動く（基本設計 1.3。#517）。
// server が herdr app の窓の中で起動する。argv（-- の後）を自分の pty で動かし、sock（-connect）の server に繋いで、
// :terminal.popup を打った client の端末から読んだ入力を受けて pty に書く（client.RunRelay）。
// server に繋げなくても（server が先に終わった、ソケットが無い）、コマンドは動かす（窓を押せば、窓の入力で操作できる）。
// コマンドと同じ終了コードで終わる。
//
// req: FR-356
func popupRelay(id uint64, argv []string, in, out *os.File, logPath, sock string) error {
	if len(argv) == 0 {
		return fmt.Errorf("%s の後に動かすコマンドが無い", "-popup-relay")
	}
	logger, closeLog, err := openLog(logPath)
	if err != nil {
		return err
	}
	defer closeLog()
	var conn protocol.ClientConn
	if sock != "" {
		if c, derr := protocol.Dial(sock); derr != nil {
			logger.Warn("中継が server に繋げない。窓の入力だけで動かす", "err", derr)
		} else {
			conn = c
		}
	}
	code, err := client.RunRelay(client.RelayOptions{In: in, Out: out, Conn: conn, View: id, Argv: argv, Logger: logger})
	if err != nil {
		return err
	}
	if code != 0 {
		return exitCodeError(code)
	}
	return nil
}
