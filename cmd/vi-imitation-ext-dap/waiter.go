package main

import (
	"context"
	"sync"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/ext/server"
)

// この節は、再生中の操作の応答を、次の停止かデバッグの終わりまで遅らせる仕組みである。

// opHandler は、この拡張機能の操作のハンドラーである。
// w が nil でなければ、provider/invoke の応答を、w に結果が届くまで遅らせる（asyncProvider）。
// w を返すのは、本体がマクロかドットリピートを再生している（p.Sync）ときだけである。
type opHandler func(ctx context.Context, b *server.Buffer, p *ext.ProviderInvokeParams) (res ext.ProviderInvokeResult, w *waiter)

// waiter は、再生中（p.Sync）の provider/invoke の応答を、操作の完了まで遅らせるための結果の受け口である（基本設計 6 章の冒頭。FR-19）。
// 本体は再生中に応答を待ってから次の操作へ進むので、応答を遅らせれば、次の操作（2 回目のステップ実行など）は前の操作の完了の後に届く。
type waiter struct {
	ch chan ext.ProviderInvokeResult

	mu sync.Mutex
	// resolved は、resolve を呼んだことを表す。abandoned は、本体が待つのをやめた（abandon）ことを表す。
	resolved, abandoned bool
}

func newWaiter() *waiter { return &waiter{ch: make(chan ext.ProviderInvokeResult, 1)} }

// resolve は、結果を届け、本体へ応答として届く見込みがあるかを返す。2 回目からは捨てて true を返す。
// 本体が既に待つのをやめていれば（abandon の後）、届けずに false を返す。呼び出し側は、結果の open を editor/open で送り直す。
// w が nil なら何もせずに true を返す。どこから呼んでもよい。
func (w *waiter) resolve(r ext.ProviderInvokeResult) bool {
	if w == nil {
		return true
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.resolved {
		return true
	}
	w.resolved = true
	if w.abandoned {
		return false
	}
	w.ch <- r
	return true
}

// abandon は、本体が待つのをやめたことを記録する。既に届いていて応答に使っていない結果があれば、それを返す。
func (w *waiter) abandon() (ext.ProviderInvokeResult, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.abandoned = true
	select {
	case r := <-w.ch:
		return r, true
	default:
		return ext.ProviderInvokeResult{}, false
	}
}

// asyncProvider は、h を provider/invoke のハンドラーにする。
// h が waiter を返したら、別の goroutine でその結果を待ってから応答する。Server のループは止めない。
// 本体が待つのをやめた（期限を超えて $/cancel を送った）ら、waiter を外して取り消しで応答する。
// その後の停止は、再生中でないときと同じく editor/open で知らせる。
// 期限とほぼ同時に止まり、結果が既に届いていたときも、本体はその応答を捨てるので、結果の open を editor/open で送り直す（#217 のレビュー）。
func (d *debugger) asyncProvider(h opHandler) server.AsyncProviderHandler {
	return func(ctx context.Context, b *server.Buffer, p *ext.ProviderInvokeParams, reply func(ext.ProviderInvokeResult, error)) {
		if !d.apiSupported(p.Operation) {
			reply(ext.ProviderInvokeResult{OK: false}, nil)
			return
		}
		res, w := h(ctx, b, p)
		if w == nil {
			reply(res, nil)
			return
		}
		go func() {
			select {
			case r := <-w.ch:
				if ctx.Err() == nil {
					reply(r, nil)
					return
				}
				d.openLater(r.Open)
			case <-ctx.Done():
				d.dropStopWaiter(w)
				// 前のデバッグの後始末を待っている（#677）なら、待つのをやめて始めない（再生中の <C-c> と期限切れ）。
				d.dropAfterEnd(w)
				if r, ok := w.abandon(); ok {
					d.openLater(r.Open)
				}
			}
			reply(ext.ProviderInvokeResult{}, ctx.Err())
		}()
	}
}

// openLater は、本体が捨てた応答の open を、再生中でないときと同じく editor/open で送る。open が nil なら何もしない。
// Server のループの外から呼ぶ。
func (d *debugger) openLater(open *ext.EditorOpenParams) {
	if open == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), d.timeouts.request)
	defer cancel()
	if _, err := d.srv.OpenEditor(ctx, *open); err != nil {
		d.logf("editor/open: %v", err)
	}
}

// waitStopLocked は、セッション scope（tree なら、とその子孫）の次の停止か、scope の終わりに結果を届ける waiter を置いて返す。
// mu を持って呼ぶ。scope が nil なら、どのセッションの停止でも届ける。
// 前の waiter が残っていれば（本体が待つのをやめた後の取り消しがまだ届いていないなど）、失敗を届けて置き換える。
//
// 複数のセッションがあるとき、再生中の続行、ステップ実行、一時停止（FR-19）は、その操作を送ったセッションだけの停止を待つ（基本設計 5.5）。
// デバッグの開始と restart は、最上位のセッションか、その子孫のセッションの最初の停止を待つ（vscode-js-debug は子のセッションで止まる）。
//
// req: FR-19
func (d *debugger) waitStopLocked(scope *session, tree bool) *waiter {
	d.stopWaiter.resolve(ext.ProviderInvokeResult{OK: false})
	d.stopWaiter = newWaiter()
	d.waitScope, d.waitTree = scope, tree
	return d.stopWaiter
}

// takeStopWaiterLocked は、置いてある waiter を外して返す。無ければ nil。mu を持って呼ぶ。
func (d *debugger) takeStopWaiterLocked() *waiter {
	w := d.stopWaiter
	d.stopWaiter = nil
	d.waitScope = nil
	return w
}

// takeStopWaiterForLocked は、置いてある waiter が s の停止を待っていれば（s が待つセッションかその子孫なら）外して返す。
// そうでなければ nil。mu を持って呼ぶ。
func (d *debugger) takeStopWaiterForLocked(s *session) *waiter {
	if d.stopWaiter == nil || !d.inScopeLocked(s) {
		return nil
	}
	return d.takeStopWaiterLocked()
}

// inScopeLocked は、s が、置いてある waiter の待つセッション（waitTree なら、かその子孫）か（待つセッションが nil なら常に）を返す。
// mu を持って呼ぶ。
func (d *debugger) inScopeLocked(s *session) bool {
	if d.waitScope == nil || s == d.waitScope {
		return true
	}
	if !d.waitTree {
		return false
	}
	for x := s.parent; x != nil; x = x.parent {
		if x == d.waitScope {
			return true
		}
	}
	return false
}

// dropStopWaiter は、w が置いてある waiter なら外す。
func (d *debugger) dropStopWaiter(w *waiter) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.stopWaiter == w {
		d.stopWaiter = nil
		d.waitScope = nil
	}
}
