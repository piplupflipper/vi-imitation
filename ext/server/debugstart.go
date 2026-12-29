package server

import (
	"context"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/internal/rpc"
)

// この節は、拡張機能が構成を渡してデバッグを始めるリクエスト（debug/start と debug/run。ext の debugstart.go。
// API 0.56.0 から。#1137。FR-529）を扱う。

// StartDebug は、本体へ debug/start を送り、構成を 1 つ渡してデバッグを始める（ext.MethodDebugStart の doc）。
// 本体は、debug.continue の提供者（標準では DAP の拡張機能）へ中継し、その結果を返す。
// OK は、始める依頼を受け付けたことを表す。最初の停止は待たず、受け付けた後の失敗はメッセージの行で利用者に知らせる。
// 断られたとき（提供者が無い、デバッグが既に始まっている、type のアダプターが設定に無いなど）は、誤りでなく OK を false にした結果と
// Reason で返る。
// p が ext.DebugStartParams.Check を通らなければ、送らずに OK を false にした結果を返す。
// 古い本体（0.55.0 まで）は MethodNotFound の誤りで答える（誤りとして返る）。
// Edit と同じく、ループの上から呼ぶと ErrEditInHandler を返す。
func (s *Server) StartDebug(ctx context.Context, p ext.DebugStartParams) (ext.DebugStartResult, error) {
	if err := p.Check(); err != nil {
		return ext.DebugStartResult{OK: false, Reason: err.Error()}, nil //nolint:nilerr // 本体と同じく、params の誤りは OK が false の結果で返す
	}
	return call[ext.DebugStartResult](ctx, s, ext.MethodDebugStart, p)
}

// DebugRunHandler は、debug/run（ext.MethodDebugRun の doc）に答えるハンドラーである。
// debug.continue を provides で名乗った提供者が登録する。ループの上で呼ばれるので、速やかに戻る
// （アダプターの起動と応答待ちは別の goroutine で行う）。
// 始められないときは、誤りでなく OK を false にした結果と Reason を返す。Reason には、構成の中の値を入れない。
type DebugRunHandler func(ctx context.Context, p *ext.DebugStartParams) ext.DebugStartResult

// OnDebugRun は、debug/run のハンドラーを登録する。2 回登録するか、Serve の後に呼ぶと panic する。
// 登録していなければ、Server は OK を false にした結果と、対応していないことを表す Reason を応答する。
func (s *Server) OnDebugRun(h DebugRunHandler) {
	s.mustNotStarted()
	if s.debugRun != nil {
		panic("server: debug/run handler registered twice")
	}
	s.debugRun = h
}

// debugRunRequest は、debug/run を、登録したハンドラーへ渡す。
func (s *Server) debugRunRequest(ctx context.Context, req *rpc.Request, reply rpc.Replier) {
	var p ext.DebugStartParams
	if err := decodeParams(req, &p); err != nil {
		s.reply(req.Method, reply, nil, err)
		return
	}
	h := s.debugRun
	if h == nil {
		s.reply(req.Method, reply, ext.DebugStartResult{OK: false, Reason: "この拡張機能は構成を渡すデバッグの開始に対応していない"}, nil)
		return
	}
	var res ext.DebugStartResult
	if err := s.protect(req.Method, func() error {
		res = h(ctx, &p)
		return nil
	}); err != nil {
		s.reply(req.Method, reply, nil, err)
		return
	}
	s.reply(req.Method, reply, res, nil)
}
