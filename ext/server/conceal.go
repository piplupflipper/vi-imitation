package server

import (
	"encoding/json"
	"fmt"

	"github.com/piplupflipper/vi-imitation/ext"
)

// SetConceals は、本体へ conceal/set を送り、バッファの範囲を画面に出さないようにさせる（基本設計 6.1 の「隠した範囲」。FR-367）。
// 一覧はバッファ全体の分で、同じ拡張機能とバッファの前の一覧を置き換える。空の一覧で、その組の範囲を消す（隠さなくなる）。
// 応答は待たない。どこから呼んでもよい。
//
// 位置は、p.Version のバッファの位置で書く。本体は、その後の編集に合わせて位置をずらす（診断と同じ）。
// 範囲が負の位置を指すか、2 行にまたがるか、終わりが始まりより前の params（ext.ConcealSetParams.Validate に通らないもの）は、
// 送らずに誤りを返す（送れば本体が通知の全体を捨てる）。一覧の JSON が本体の受信の上限を超えるときは、送らずに ErrMessageTooLarge を返す
// （1 つの範囲は JSON で 60 バイトほどで、100 万個ほどで当たる）。
// 0.30.0 までの本体は、知らない通知として捨てる。
func (s *Server) SetConceals(p ext.ConcealSetParams) error {
	if err := p.Validate(); err != nil {
		return err
	}
	b, err := json.Marshal(p)
	if err != nil {
		return err
	}
	if len(b) > maxVirtualTextParams {
		return fmt.Errorf("%w: conceal/set params are %d bytes (limit %d)", ErrMessageTooLarge, len(b), maxVirtualTextParams)
	}
	return s.notify(ext.MethodConcealSet, json.RawMessage(b))
}
