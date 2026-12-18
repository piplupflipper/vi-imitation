package server

import (
	"context"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/internal/rpc"
)

// この節は、拡張機能がファイルと行を指定してブレークポイントを足し、消す口（breakpoint/edit と breakpoint/apply。
// ext の breakpoint.go。API 0.45.0 から。#721。FR-443、FR-444）を扱う。

// EditBreakpoints は、本体へ breakpoint/edit を送り、ファイルと行を指定してブレークポイントを足し、消す（ext.MethodBreakpointEdit の doc）。
// 本体は、breakpoint.toggle の提供者（標準では DAP の拡張機能）へ中継し、その結果を返す。
// 失敗（提供者が無い、パスが絶対パスでない、行が 1 未満など）は、誤りでなく OK を false にした結果と Reason で返る。
// p が ext.BreakpointEditParams.Check を通らなければ、送らずに OK を false にした結果を返す。
// 古い本体（0.44.0 まで）は MethodNotFound の誤りで答える（誤りとして返る）。
// Edit と同じく、ループの上から呼ぶと ErrEditInHandler を返す。
//
// 置いた結果（デバッグアダプターが検証したか）は返らない。
// 消すもの（p.Remove）は、口で足したもののうち、今の行か、足したときに指定した行が一致するものを消す（デバッグアダプターが
// 行を移したものも、足したときの行で消せる）。利用者が手で置いたものは、行が一致しても消さない。
// 一致するものが無かった要素は、結果の NotFound に入る（OK は true のまま）。
// 足すもの（p.Add）の行に利用者が手で置いたものがあれば、Condition を書いても何も変えない（ext の breakpoint.go の doc）。
// 自分が置いた行を後で消すときは、足したときの一覧をそのまま Remove に渡し、NotFound が空かを見る。
func (s *Server) EditBreakpoints(ctx context.Context, p ext.BreakpointEditParams) (ext.BreakpointEditResult, error) {
	if err := p.Check(); err != nil {
		return ext.BreakpointEditResult{OK: false, Reason: err.Error()}, nil //nolint:nilerr // 本体と同じく、params の誤りは OK が false の結果で返す
	}
	return call[ext.BreakpointEditResult](ctx, s, ext.MethodBreakpointEdit, p)
}

// BreakpointApplyHandler は、breakpoint/apply（ext.MethodBreakpointApply の doc）に答えるハンドラーである。
// breakpoint.toggle を provides で名乗った提供者が登録する。ループの上で呼ばれるので、速やかに戻る
// （デバッグアダプターへの送信と応答待ちは別の goroutine で行う）。
// 当てられないときは、誤りでなく OK を false にした結果と Reason を返す。
// p.Remove のうち一致するものが無かった要素は、結果の NotFound に入れる（ext.BreakpointEditResult の doc）。
type BreakpointApplyHandler func(ctx context.Context, p *ext.BreakpointEditParams) ext.BreakpointEditResult

// OnBreakpointApply は、breakpoint/apply のハンドラーを登録する。2 回登録するか、Serve の後に呼ぶと panic する。
// 登録していなければ、Server は OK を false にした結果と、対応していないことを表す Reason を応答する。
func (s *Server) OnBreakpointApply(h BreakpointApplyHandler) {
	s.mustNotStarted()
	if s.breakpointApply != nil {
		panic("server: breakpoint/apply handler registered twice")
	}
	s.breakpointApply = h
}

// breakpointApplyRequest は、breakpoint/apply を、登録したハンドラーへ渡す。
func (s *Server) breakpointApplyRequest(ctx context.Context, req *rpc.Request, reply rpc.Replier) {
	var p ext.BreakpointEditParams
	if err := decodeParams(req, &p); err != nil {
		s.reply(req.Method, reply, nil, err)
		return
	}
	h := s.breakpointApply
	if h == nil {
		s.reply(req.Method, reply, ext.BreakpointEditResult{OK: false, Reason: "この拡張機能はファイルと行を指定したブレークポイントに対応していない"}, nil)
		return
	}
	var res ext.BreakpointEditResult
	if err := s.protect(req.Method, func() error {
		res = h(ctx, &p)
		return nil
	}); err != nil {
		s.reply(req.Method, reply, nil, err)
		return
	}
	s.reply(req.Method, reply, res, nil)
}
