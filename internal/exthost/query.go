package exthost

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/internal/rpc"
)

// Call は、拡張機能 id へリクエスト method を送り、応答を待つ（基本設計 5.4）。
// 成功の応答なら、結果の JSON を result（ポインター）へ読み込む。result が nil なら読み捨てる。
//
// 待つのは timeout の間と、ctx が終わるまでの短い方である。
// ctx は、利用者の中断（マクロの再生の中止など）で待つのをやめるために使う。
// timeout が 0 以下なら、何も送らずに誤りを返す。
//
// 拡張機能が未起動なら起動を始め、起動中なら稼働中になるのを待ち、同じ期限の中で起動と応答を待つ。
// 再起動待ちと無効の拡張機能へは送らず、すぐに [ErrUnavailable] を包んだ誤りを返す。
//
// timeout を超えたら [ErrTimeout] を、ctx が取り消されたら context.Canceled を包んだ誤りを返す。
// どちらの場合も、リクエストを送った後なら、拡張機能へ $/cancel を送り、後から届いた応答は捨てる（FR-17）。
// 拡張機能が誤りで応答したら、その *rpc.Error を包んだ誤りを返す。
//
// 呼んだ goroutine は、応答か期限まで止まる。
// イベントループは、待つ間も画面の描画と利用者の中断を処理する（基本設計 5.4）ので、Call を直接呼ばない。
// 待たずに戻り、結果をイベントで受け取る [Host.Send] を使うか、Call を別の goroutine で呼んで結果を自分のチャネルで受ける。
//
// req: FR-17
func (h *Host) Call(ctx context.Context, id, method string, params any, timeout time.Duration, result any) error {
	if timeout <= 0 {
		return fmt.Errorf("exthost: call %s: timeout must be positive, got %s", method, timeout)
	}
	ctx, cancel := h.queryContext(ctx, timeout)
	defer cancel()
	h.mu.Lock()
	if e, ok := h.exts[id]; ok {
		params = withheldParams(e, params)
	}
	h.mu.Unlock()
	conn, err := h.waitRunning(ctx, id)
	if err != nil {
		return fmt.Errorf("exthost: call %s on %q: %w", method, id, err)
	}
	if err := conn.Call(ctx, method, params, result); err != nil {
		return fmt.Errorf("exthost: call %s on %q: %w", method, id, h.classify(ctx, err))
	}
	return nil
}

// queryContext は、ctx と Host の終了の両方で終わり、timeout で期限を迎える ctx を作る。
func (h *Host) queryContext(ctx context.Context, timeout time.Duration) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	stop := context.AfterFunc(h.ctx, cancel)
	return ctx, func() {
		stop()
		cancel()
	}
}

// ResolveMotion は、motion/resolve を問い合わせて応答を待つ。誤りの扱いと使い方の注意は [Host.Call] と同じである。
// 結果の Version と OK を確かめて適用するかどうかを決めるのは、呼び出し側である。
func (h *Host) ResolveMotion(ctx context.Context, id string, p ext.MotionResolveParams, timeout time.Duration) (ext.MotionResolveResult, error) {
	var res ext.MotionResolveResult
	err := h.Call(ctx, id, ext.MethodMotionResolve, p, timeout, &res)
	return res, err
}

// ResolveTextObject は、textObject/resolve を問い合わせて応答を待つ。誤りの扱いと使い方の注意は [Host.Call] と同じである。
func (h *Host) ResolveTextObject(ctx context.Context, id string, p ext.TextObjectResolveParams, timeout time.Duration) (ext.TextObjectResolveResult, error) {
	var res ext.TextObjectResolveResult
	err := h.Call(ctx, id, ext.MethodTextObjectResolve, p, timeout, &res)
	return res, err
}

// ApplyOperator は、operator/apply を問い合わせて応答を待つ。誤りの扱いと使い方の注意は [Host.Call] と同じである。
// 返ったトランザクションは、BaseVersion が現在のバージョン番号と一致した場合だけ適用する（FR-15）。
func (h *Host) ApplyOperator(ctx context.Context, id string, p ext.OperatorApplyParams, timeout time.Duration) (ext.OperatorApplyResult, error) {
	var res ext.OperatorApplyResult
	err := h.Call(ctx, id, ext.MethodOperatorApply, p, timeout, &res)
	return res, err
}

// ExecuteCommand は、command/execute を問い合わせて応答を待つ。誤りの扱いと使い方の注意は [Host.Call] と同じである。
// 返ったトランザクション（あれば）は、BaseVersion が現在のバージョン番号と一致した場合だけ適用する（FR-15）。
// コマンドの呼び出しを起動の契機にする拡張機能は、[Host.Activate] を呼ばなくても、この呼び出しで起動する。
//
// 結果の Open があり、[ext.EditorOpenParams.Validate] を通らなければ、結果と一緒に誤りを返す。呼び出し側は操作の失敗として扱う。
// [Host.Send] で command/execute を送った場合は、イベントループが [ValidateCommandResult] で同じ検査をする。
func (h *Host) ExecuteCommand(ctx context.Context, id string, p ext.CommandExecuteParams, timeout time.Duration) (ext.CommandExecuteResult, error) {
	var res ext.CommandExecuteResult
	if err := h.Call(ctx, id, ext.MethodCommandExecute, p, timeout, &res); err != nil {
		return res, err
	}
	if err := ValidateCommandResult(&res); err != nil {
		return res, fmt.Errorf("exthost: call %s on %q: %w", ext.MethodCommandExecute, id, err)
	}
	return res, nil
}

// ValidateCommandResult は、command/execute の結果の Open が [ext.EditorOpenParams.Validate] を通るかを検査する。
// Open が無ければ nil を返す。
// editor/open のリクエストは Host が検査してからイベントにするが、command/execute の結果の Open は Host の外で読まれうるので、
// イベントループは結果の Open を使う前にこれを呼ぶ。
func ValidateCommandResult(res *ext.CommandExecuteResult) error {
	if res.Open == nil {
		return nil
	}
	if err := res.Open.Validate(); err != nil {
		return fmt.Errorf("invalid open in command result: %w", err)
	}
	return nil
}

// SendOptions は、[Host.Send] の設定である。
type SendOptions struct {
	// Tag は、結果の [QueryResult] の Tag にそのまま入れる値である。
	// イベントループは、問い合わせた時点のバージョン番号とカーソル位置を入れておき、結果が届いたときに照合する（FR-18）。
	Tag any
	// Timeout は、起動と応答を待つ上限である。0 以下なら [Config.SendTimeout] を使う。
	// 期限 0 の設定（FR-18）でも、応答しない問い合わせの待ち受けが溜まらないように、この上限で打ち切る。
	Timeout time.Duration
	// StartTimeout は、起動を含む問い合わせ（Send を呼んだ時点で拡張機能が未起動か起動中のもの）で、Timeout の代わりに使う期限である（基本設計 5.2）。
	// 大きなバッファを開いた直後の最初の問い合わせが、全文の送信を含む起動の時間で失敗しないようにする（#43 の裁定 1-b）。
	// Timeout（0 以下なら [Config.SendTimeout]）より短いか 0 以下なら使わない。
	// 稼働中の拡張機能への問い合わせには使わない。
	StartTimeout time.Duration
	// Into は、nil でなければ、成功した結果の JSON を読み込む先（ポインター）である。応答を受け取った goroutine で読み込んでから
	// [QueryResult] にするので、大きな結果（数千個の補完の候補）を読む時間がイベントループに掛からない（基本設計 6.3 の 2/2 の
	// 「絞り込みとキーの応答」）。読み込めなければ、QueryResult.Err にその誤りを入れる。結果は [QueryResult.Value] で受け取る。
	// 送った後に、呼び出し側は Into を読み書きしない（QueryResult を受け取るまで、別の goroutine が書く）。
	Into any
}

// Query は、[Host.Send] で送った問い合わせである。
type Query struct {
	cancel context.CancelFunc
}

// Cancel は、問い合わせを取り消す。リクエストを送った後なら、拡張機能へ $/cancel を送る。
// 結果がまだ決まっていなければ、context.Canceled を包んだ Err の [QueryResult] を渡す。
// 新しい問い合わせで古い問い合わせが要らなくなったときに呼ぶ。何度呼んでもよい。
func (q *Query) Cancel() {
	q.cancel()
}

// Send は、拡張機能 id へリクエスト method を送り、応答を待たずに戻る。
// 結果は、決まった時点で [QueryResult] のイベントとして [Host.Events] へ 1 回だけ渡す。
// 期限が正の設定（FR-17）でも、イベントループは Send を使えば、待つ間も描画と中断を処理できる。
//
// 拡張機能が未起動なら起動を始め、稼働中になってから送る。
// 拡張機能が無いか、再起動待ちか無効なら、何も送らずに誤りを返し、イベントも渡さない。
// 期限を超えたら [ErrTimeout] を包んだ Err、起動に失敗するか応答の前に拡張機能が終わったら [ErrUnavailable] を包んだ Err の
// QueryResult を渡す。期限を超えたか取り消した問い合わせへ後から届いた応答は捨てる。
//
// 稼働中の拡張機能へは、Send が戻る前に送信の列に積む。このため、Send の後に呼んだ [Host.ChangeBuffer] の buffer/change、
// [Host.Notify] の通知、次の Send のリクエストより先に届く。拡張機能は、問い合わせた時点のバージョン番号の複製で答えられる。
//
// 稼働中になる前に呼んだ Send は、呼んだ順に並べておき、稼働中へ移すロックの中で、その順に送信の列に積む（transmitWaitingLocked）。
// このため、稼働中になる前に呼んだ Send どうしも、稼働中になった直後の Send、buffer/change、Notify との間も、呼んだ順に届く（#1105）。
// 待つ間に期限を過ぎたか取り消した問い合わせは送らない。
//
// 呼んだ順に届かないのは、稼働中になる前に呼んだ Send と、その後で稼働中になる前に変えたバッファの内容の組だけである。
// 起動を待つ間は buffer/change を送らず、稼働中になった時点の全文を buffer/open で送るので、変えた内容が必ず先に届く。
// 起動を待つ間の [Host.Notify] は、何も送らない。
//
// req: FR-18
func (h *Host) Send(id, method string, params any, opts SendOptions) (*Query, error) {
	return h.send(id, method, params, opts, h.cfg.SendTimeout, h.ensureStartedLocked)
}

// send は、Send の本体である。opts.Timeout が 0 以下なら defaultTimeout を使う。
// check は、送る前に Host.mu を持ったまま呼び、誤りを返したら送らない。
func (h *Host) send(id, method string, params any, opts SendOptions, defaultTimeout time.Duration, check func(*extension) error) (*Query, error) {
	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = defaultTimeout
	}
	h.mu.Lock()
	e, err := h.lookupLocked(id)
	if err == nil {
		params = withheldParams(e, params)
		err = check(e)
		starting := e.state == StateNotStarted || e.state == StateStarting || h.kickedLocked(e)
		if err == nil && starting && opts.StartTimeout > timeout {
			timeout = opts.StartTimeout
		}
	}
	if err != nil {
		h.mu.Unlock()
		return nil, fmt.Errorf("exthost: send %s to %q: %w", method, id, err)
	}
	// 稼働中なら、ここで送信の列に積む。下の goroutine で積むと、呼び出し側が続けて送る buffer/change に追い越される（#772）。
	// 稼働中でなければ、呼んだ順に並べ、稼働中へ移すとき（initialize）に積む（#1105）。
	rq := &request{method: method, params: params, done: make(chan struct{})}
	running := e.state == StateRunning
	if running {
		h.transmitLocked(e.run, rq)
	}
	ctx, cancel := h.queryContext(context.Background(), timeout)
	if !running {
		rq.ctx = ctx
		e.waiting = append(e.waiting, rq)
	}
	h.wg.Add(1)
	h.mu.Unlock()

	var once sync.Once
	q := &Query{cancel: func() { once.Do(cancel) }}
	go func() {
		defer h.wg.Done()
		defer q.cancel()
		defer h.recoverPanic()
		qr := &QueryResult{Extension: id, Method: method, Tag: opts.Tag}
		if err := h.await(ctx, e, rq, &qr.result); err != nil {
			qr.Err = fmt.Errorf("exthost: send %s to %q: %w", method, id, err)
		} else if opts.Into != nil {
			if err := json.Unmarshal(qr.result, opts.Into); err != nil {
				qr.Err = fmt.Errorf("exthost: decode %s result: %w", method, err)
			} else {
				qr.value = opts.Into
			}
		}
		h.mu.Lock()
		defer h.mu.Unlock()
		if !h.closing {
			_ = h.pushLocked(qr, nil)
		}
	}()
	return q, nil
}

// request は、[Host.Send] の 1 回の問い合わせの、送るまでの状態である。
// 送信の列に積んだか、送らないと決まったら、Host.mu の中で sent か err を入れて done を閉じる。sent と err は、done が閉じた後に読む。
type request struct {
	// ctx は、稼働中になるのを待つ間の期限と取り消しである。稼働中の拡張機能へすぐに送ったものでは nil。
	ctx    context.Context
	method string
	params any
	done   chan struct{}
	sent   *rpc.Future
	err    error
}

// settle は、問い合わせ rq を送信の列に積んだ結果（sent）か、送らなかった理由（err）を決める。Host.mu を持って、1 回だけ呼ぶ。
func (rq *request) settle(sent *rpc.Future, err error) {
	rq.sent, rq.err = sent, err
	close(rq.done)
}

// transmitLocked は、問い合わせ rq を、プロセス r への送信の列に積む。書き込みの完了は待たない（[rpc.Conn.Go]）。
func (h *Host) transmitLocked(r *run, rq *request) {
	sent, err := r.conn.Go(rq.method, rq.params)
	if err != nil {
		err = h.classify(h.ctx, err)
	}
	rq.settle(sent, err)
}

// transmitWaitingLocked は、拡張機能 e が稼働中になるのを待っていた問い合わせを、呼んだ順に、プロセス r への送信の列に積む。
// 期限を過ぎたか取り消したものは送らない。
// 稼働中へ移して全文を送るのと同じロックの中で呼ぶ。後から呼んだ Send、[Host.ChangeBuffer]、[Host.Notify] は、このロックを待つので追い越さない。
//
// req: FR-18
func (h *Host) transmitWaitingLocked(e *extension, r *run) {
	waiting := e.waiting
	e.waiting = nil
	for _, rq := range waiting {
		if err := rq.ctx.Err(); err != nil {
			rq.settle(nil, h.classify(rq.ctx, err))
			continue
		}
		h.transmitLocked(r, rq)
	}
}

// failWaitingLocked は、拡張機能 e が稼働中になるのを待っていたすべての問い合わせを、送らずに err で終える。
func (e *extension) failWaitingLocked(err error) {
	for _, rq := range e.waiting {
		rq.settle(nil, err)
	}
	e.waiting = nil
}

// await は、拡張機能 e への問い合わせ rq の結果が決まるまで待つ。まだ送っていなければ、送るのも待つ。
// 送る前に ctx が終わったら、待つ列から外し、送らずに誤りを返す。
func (h *Host) await(ctx context.Context, e *extension, rq *request, result *json.RawMessage) error {
	select {
	case <-rq.done:
	case <-ctx.Done():
		h.mu.Lock()
		if i := slices.Index(e.waiting, rq); i >= 0 {
			e.waiting = slices.Delete(e.waiting, i, i+1)
			rq.settle(nil, h.classify(ctx, ctx.Err()))
		}
		h.mu.Unlock()
		// 待つ列に無ければ、送ったか、送らないと決まった後である。done は、列から外すロックの中で閉じている。
		<-rq.done
	}
	if rq.err != nil {
		return rq.err
	}
	if err := rq.sent.Wait(ctx, result); err != nil {
		return h.classify(ctx, err)
	}
	return nil
}

// ensureStartedLocked は、未起動の拡張機能を起動する。停止中か再起動待ちか無効なら誤りを返す。
// [Host.Restart] で止める前の確かめの途中も、停止中と同じく誤りにする。
func (h *Host) ensureStartedLocked(e *extension) error {
	if e.restartCheck != nil {
		return fmt.Errorf("%w: restart requested", ErrUnavailable)
	}
	switch e.state {
	case StateNotStarted:
		h.startLocked(e)
	case StateStarting, StateRunning:
	case StateRestartWait:
		// 起動の契機 socket の拡張機能が、異常の後の待ち時間を過ぎて接続を待っているなら、接続を待たずに起動する（基本設計 6.2）。
		if !h.kickLocked(e) {
			return fmt.Errorf("%w: state %s", ErrUnavailable, e.state)
		}
	case StateStopping, StateDisabled:
		return e.unavailable()
	}
	return nil
}

// unavailable は、停止中か無効の拡張機能 e への問い合わせを断る誤りを返す。宣言ファイルが変わったので無効なら、その理由も包む。
func (e *extension) unavailable() error {
	if e.refused != nil {
		return fmt.Errorf("%w: %w", ErrUnavailable, e.refused)
	}
	return fmt.Errorf("%w: state %s", ErrUnavailable, e.state)
}

// waitRunning は、拡張機能を必要なら起動し、稼働中になるまで待って、その接続を返す（[Host.Call]）。
// 待つ間に停止中か再起動待ちか無効になったら、[ErrUnavailable] を包んだ誤りを返す。
func (h *Host) waitRunning(ctx context.Context, id string) (*rpc.Conn, error) {
	h.mu.Lock()
	e, err := h.lookupLocked(id)
	if err == nil {
		err = h.ensureStartedLocked(e)
	}
	if err != nil {
		h.mu.Unlock()
		return nil, err
	}
	for {
		switch e.state {
		case StateRunning:
			conn := e.run.conn
			h.mu.Unlock()
			return conn, nil
		case StateRestartWait:
			if !h.kickedLocked(e) {
				h.mu.Unlock()
				return nil, fmt.Errorf("%w: state %s", ErrUnavailable, StateRestartWait)
			}
		case StateStopping, StateDisabled:
			err := e.unavailable()
			h.mu.Unlock()
			return nil, err
		case StateNotStarted, StateStarting:
		}
		changed := e.changed
		h.mu.Unlock()
		select {
		case <-changed:
		case <-ctx.Done():
			return nil, h.classify(ctx, ctx.Err())
		}
		h.mu.Lock()
		if h.closing {
			h.mu.Unlock()
			return nil, ErrClosed
		}
	}
}

// classify は、通信の誤りを、このパッケージの誤りの種類で包み直す。
func (h *Host) classify(ctx context.Context, err error) error {
	switch {
	case h.ctx.Err() != nil:
		return fmt.Errorf("%w: %w", ErrClosed, err)
	case errors.Is(err, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded):
		return fmt.Errorf("%w: %w", ErrTimeout, err)
	case errors.Is(err, rpc.ErrClosed):
		return fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	return err
}
