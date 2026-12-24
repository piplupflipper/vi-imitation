package server

import (
	"context"
	"errors"
	"sync/atomic"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/internal/rpc"
)

// この節は、インサートモードの補完とシグネチャ（completion/request、completion/resolve、signatureHelp/request。ext の completion.go。
// API 0.43.0 から。FR-420〜FR-433）を扱う。
//
// どのハンドラーも、b に params の Buffer の写しを受け取り、その版は params の Version と一致する。
// 写しが無いか、版が違うか、写しが本体との食い違いで送り直しを待っている（buffer/resync を送った後）ときは、Server はハンドラーを呼ばず、OK を false にした
// 結果を応答する（基本設計 6.3 の 2/2 の「LSP の拡張機能の補完とシグネチャの応答」の「版」）。本体は問い合わせの前に buffer/change を送り終えているので、
// ふつうは一致する。宣言ファイルに noBufferSync を書いた拡張機能は写しを持たないので、いつも OK が false になる。
// ハンドラーを登録していなければ、Server は OK を false にした結果を応答する（console/complete と同じ）。
//
// 言語サーバーの応答を待つハンドラーは、Async の版で登録し、メッセージを処理する goroutine を塞がない（ping の応答が遅れ、
// 本体の生存確認の期限切れで強制終了されるため）。守ることは他の非同期のハンドラー（AsyncMotionHandler の上の doc）と同じで、
// reply を必ず 1 回呼び、b を戻った後に読むなら戻る前に b.Clone() を取る。
// 本体は、次の問い合わせを送るときと一覧を閉じるときに、前の問い合わせを $/cancel で取り消すので、ctx が取り消されたら ctx.Err() で
// reply してよい。Server は、取り消された ctx の誤り（ctx.Err() を包んだものを含む）を、処理する前に取り消された問い合わせと同じ
// RequestCancelled（-32800、LSP と同じ値）の誤りにして応答する。本体は、取り消した問い合わせの応答を、誤りでも記録せずに捨てる。
//
// 写しの版が違って OK を false で答えたことは、拡張機能の記録（ErrorLog）に、バッファごとに、違いが続く間は最初の 1 回だけ書く。
// そのバッファへの問い合わせが写しの版と合ったら（違いが解けたら）、次の違いをまた 1 回書く。

// CompletionHandler は、completion/request に答えるハンドラーである（FR-430）。
// b は p.Buffer の写しで、その版は p.Version と一致する。候補を求められないとき（言語サーバーが補完を持たないなど）は、
// 誤りでなく OK を false にした結果を返す。誤りを返すと、本体は OK が false の答えと同じに扱う。
type CompletionHandler func(ctx context.Context, b *Buffer, p *ext.CompletionRequestParams) (ext.CompletionRequestResult, error)

// AsyncCompletionHandler は、completion/request に後から答えるハンドラーである。
type AsyncCompletionHandler func(ctx context.Context, b *Buffer, p *ext.CompletionRequestParams, reply func(ext.CompletionRequestResult, error))

// CompletionResolveHandler は、completion/resolve に答えるハンドラーである（FR-432）。
// b は p.Buffer の写しで、その版は p.Version（解決を送った時点の版）と一致する。答えの Edits はこの版の位置で数える。
// p.Seq と p.ID の候補を覚えていなければ、OK を false にした結果を返す。
type CompletionResolveHandler func(ctx context.Context, b *Buffer, p *ext.CompletionResolveParams) (ext.CompletionResolveResult, error)

// AsyncCompletionResolveHandler は、completion/resolve に後から答えるハンドラーである。
type AsyncCompletionResolveHandler func(ctx context.Context, b *Buffer, p *ext.CompletionResolveParams, reply func(ext.CompletionResolveResult, error))

// SignatureHelpHandler は、signatureHelp/request に答えるハンドラーである（FR-433）。
// b は p.Buffer の写しで、その版は p.Version と一致する。シグネチャが無ければ、OK を true にして Label を空にするか、OK を false にする。
type SignatureHelpHandler func(ctx context.Context, b *Buffer, p *ext.SignatureHelpParams) (ext.SignatureHelpResult, error)

// AsyncSignatureHelpHandler は、signatureHelp/request に後から答えるハンドラーである。
type AsyncSignatureHelpHandler func(ctx context.Context, b *Buffer, p *ext.SignatureHelpParams, reply func(ext.SignatureHelpResult, error))

// Completion は、completion/request のハンドラーを登録する。登録は 1 つだけで、どのバッファの問い合わせも届く。
// 2 回登録するか（CompletionAsync との重複を含む）、Serve の後に呼ぶと panic する。
// 本体が問い合わせるのは、宣言ファイルの provides に ext.OpCompletion を書いた拡張機能だけである。
func (s *Server) Completion(h CompletionHandler) {
	registerOne(s, &s.completion, "completion", syncEntry[ext.CompletionRequestParams, ext.CompletionRequestResult](h))
}

// CompletionAsync は、Completion の非同期版である。
func (s *Server) CompletionAsync(h AsyncCompletionHandler) {
	registerOne(s, &s.completion, "completion", asyncEntry[ext.CompletionRequestParams, ext.CompletionRequestResult](h))
}

// CompletionResolve は、completion/resolve のハンドラーを登録する。登録の規則は Completion と同じである。
// 本体が送るのは、completion/request の答えで CompletionItem.Resolve を真にした候補だけである。
func (s *Server) CompletionResolve(h CompletionResolveHandler) {
	registerOne(s, &s.completionResolve, "completion resolve", syncEntry[ext.CompletionResolveParams, ext.CompletionResolveResult](h))
}

// CompletionResolveAsync は、CompletionResolve の非同期版である。
func (s *Server) CompletionResolveAsync(h AsyncCompletionResolveHandler) {
	registerOne(s, &s.completionResolve, "completion resolve", asyncEntry[ext.CompletionResolveParams, ext.CompletionResolveResult](h))
}

// SignatureHelp は、signatureHelp/request のハンドラーを登録する。登録の規則は Completion と同じである。
// 本体が問い合わせるのは、宣言ファイルの provides に ext.OpSignatureHelp を書いた拡張機能だけである。
func (s *Server) SignatureHelp(h SignatureHelpHandler) {
	registerOne(s, &s.signatureHelp, "signature help", syncEntry[ext.SignatureHelpParams, ext.SignatureHelpResult](h))
}

// SignatureHelpAsync は、SignatureHelp の非同期版である。
func (s *Server) SignatureHelpAsync(h AsyncSignatureHelpHandler) {
	registerOne(s, &s.signatureHelp, "signature help", asyncEntry[ext.SignatureHelpParams, ext.SignatureHelpResult](h))
}

func registerOne[P, R any](s *Server, slot *entry[P, R], kind string, h entry[P, R]) {
	s.mustNotStarted()
	if *slot != nil {
		panic("server: " + kind + " handler registered twice")
	}
	*slot = h
}

// answerAt は、params の Buffer の写しが Version の時点にあればハンドラー h へ渡し、その結果を応答する。
// h が nil か、写しが Version の時点に無ければ、R の零値（OK が false の結果）を応答する。
func answerAt[P, R any](
	ctx context.Context, s *Server, req *rpc.Request, reply rpc.Replier,
	h entry[P, R], meta func(*P) (ext.BufferID, ext.Version),
) {
	var p P
	if err := decodeParams(req, &p); err != nil {
		s.reply(req.Method, reply, nil, err)
		return
	}
	var zero R
	if h == nil {
		s.reply(req.Method, reply, zero, nil)
		return
	}
	bufID, version := meta(&p)
	b, err := s.bufferAt(bufID, version)
	if err != nil {
		// 版の違いは、写しの送り直しの間などに起きうる。問い合わせのたびに書かないよう、違いが続く間は最初の 1 回だけ書く。
		if !s.completionStaleLogged[bufID] {
			s.completionStaleLogged[bufID] = true
			msg := err.Error()
			var rerr *rpc.Error
			if errors.As(err, &rerr) {
				msg = rerr.Message
			}
			s.logf("%s: %s; answering ok=false (logged once until a query matches the replica)", req.Method, msg)
		}
		s.reply(req.Method, reply, zero, nil)
		return
	}
	// 版が合ったので、違いは解けた。次に違いが起きたら、また 1 回書く。
	delete(s.completionStaleLogged, bufID)
	var replied atomic.Bool
	respond := func(res R, err error) {
		if !replied.CompareAndSwap(false, true) {
			s.logf("%s: reply called more than once", req.Method)
			return
		}
		if err != nil && ctx.Err() != nil && errors.Is(err, ctx.Err()) {
			// 取り消された問い合わせは、処理する前に取り消されたものと同じ形（RequestCancelled）で答える。
			err = &rpc.Error{Code: codeRequestCancelled, Message: "request cancelled: " + req.Method}
		}
		if err != nil {
			s.reply(req.Method, reply, nil, err)
			return
		}
		s.reply(req.Method, reply, res, nil)
	}
	err = s.protect(req.Method, func() error {
		h(ctx, b, &p, respond)
		return nil
	})
	if err != nil && !replied.Load() {
		respond(zero, err)
	}
}
