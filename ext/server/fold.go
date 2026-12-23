package server

import (
	"encoding/json"
	"fmt"

	"github.com/piplupflipper/vi-imitation/ext"
)

// SetFolds は、本体へ fold/set を送り、バッファの折りたためる行の範囲の一覧を渡す（基本設計 6.7 の「折りたたみ」。FR-464）。
// 一覧はバッファ全体の分で、同じ拡張機能とバッファの前の一覧を置き換える。空の一覧で、その組の範囲を、閉じたものも含めて消す。
// 応答は待たない。どこから呼んでもよい。
//
// 行の番号は、p.Version のバッファの行で書く。本体は、その後の編集に合わせて行の番号をずらす。範囲の決まり（2 行以上、1 つの行から
// 始まる範囲は 1 つ、入れ子になるか重ならない）と、開閉の状態の引き継ぎは、ext.MethodFoldSet の doc にある。
// 行が負か、終わりが始まりより前の範囲を含む params（ext.FoldSetParams.Validate に通らないもの）は、送らずに誤りを返す
// （送れば本体が通知の全体を捨てる）。一覧の JSON が本体の受信の上限を超えるときは、送らずに ErrMessageTooLarge を返す。
// 0.46.0 までの本体は、知らない通知として捨てる。
func (s *Server) SetFolds(p ext.FoldSetParams) error {
	if err := p.Validate(); err != nil {
		return err
	}
	b, err := json.Marshal(p)
	if err != nil {
		return err
	}
	if len(b) > maxVirtualTextParams {
		return fmt.Errorf("%w: fold/set params are %d bytes (limit %d)", ErrMessageTooLarge, len(b), maxVirtualTextParams)
	}
	return s.notify(ext.MethodFoldSet, json.RawMessage(b))
}
