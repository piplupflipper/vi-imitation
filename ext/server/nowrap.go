package server

import (
	"encoding/json"
	"fmt"

	"github.com/piplupflipper/vi-imitation/ext"
)

// SetNoWraps は、本体へ noWrap/set を送り、行を折り返す窓の中で、指定した行の塊を折り返さずに描かせる
// （基本設計 6.7 の「行の折り返し」の「折り返さない塊」。FR-388）。
// 一覧はバッファ全体の分で、同じ拡張機能とバッファの前の一覧を置き換える。空の一覧で、その組の塊を消す（折り返して描く）。
// 応答は待たない。どこから呼んでもよい。
//
// 行の番号は、p.Version のバッファの行で書く。本体は、その後の編集に合わせて行の番号をずらす（gutter/set と同じ）。
// 行が負か、終わりが始まりより前の塊を含む params（ext.NoWrapSetParams.Validate に通らないもの）は、送らずに誤りを返す
// （送れば本体が通知の全体を捨てる）。一覧の JSON が本体の受信の上限を超えるときは、送らずに ErrMessageTooLarge を返す。
// 0.33.0 までの本体は、知らない通知として捨てる。
func (s *Server) SetNoWraps(p ext.NoWrapSetParams) error {
	if err := p.Validate(); err != nil {
		return err
	}
	b, err := json.Marshal(p)
	if err != nil {
		return err
	}
	if len(b) > maxVirtualTextParams {
		return fmt.Errorf("%w: noWrap/set params are %d bytes (limit %d)", ErrMessageTooLarge, len(b), maxVirtualTextParams)
	}
	return s.notify(ext.MethodNoWrapSet, json.RawMessage(b))
}
