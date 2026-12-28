package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/piplupflipper/vi-imitation/internal/mux"
)

// herdr app の中の中央のポップアップ（#452。FR-325、FR-326）。
//
// herdr app の中では、中央のポップアップ（部品の client と :terminal.popup）を、mod に頼んで herdr app の窓に出す（mux.HerdrApp.OpenPopup）。
// mod が入っていないか、ポップアップの依頼を知らない古い mod なら、今までどおり部品を client の画面の中に描き、:terminal.popup を :! と同じく動かす。
// editor は、ポップアップを開くか :! で動かすかを、イベントループの上で待たずに決める（editor.Config.PopupReady）。
// このため server は、mod がポップアップを知っているかを前もって mod に問い（mux.HerdrApp.PopupSupported）、答えを覚えておく（herdrPopups）。
//
// 問うのは、ペインを知らせた編集の client が繋いだときと、覚えた答えが「開けない」でポップアップを開こうとしたときである。
// 「開けない」の答えは herdrPopupRetry の間は問い直さない（mod の無い herdr app で、開くたびに mux.HerdrAppWait の待ちと hc の呼び出しを重ねない）。
// 問い終えるまでは「開けない」として扱う。server を起動した直後に繋いだ client が、問いの終わる前（mod が依頼を探す間隔の 0.5〜2 秒）に
// ポップアップを開くと、client の画面の中に描く。

// herdrAppPopup は、herdr app の中の中央のポップアップの状態をまとめる。Server が appPopup に値で 1 つ持つ。
//
// ゼロ値は、herdr app の外の状態を表す。popups と standby を作ってあるかは、フィールドごとに nil で判定する。
// フィールドを作る処理（withMux）は、Server のメソッドを editor.Config に入れるので、Server のメソッドに置く。
// 開く処理（openPopup、openWarmPopup）と片付ける処理（Serve の終わりと Close）も、イベントループ、client の接続、
// 途中の操作の待ち（Server.muxOps）との順序を守る必要があるので、Server のメソッドに置く。
// 見比べの版のペインの幅（Server.leftWidths）は、ポップアップの状態でなく、作る条件も違うので、ここに入れない。
type herdrAppPopup struct {
	// popups は、herdr app の mod がポップアップを知っているかの覚えた答えである（#452）。
	// herdr app の中で withMux がポップアップの関数を入れたときだけ作る。ほかは nil である。
	// withMux の後は代入しないので、排他せずに読める。
	popups *herdrPopups
	// standby は、herdr app の中で前もって起動して待たせる中央のポップアップの部品の client である（#459。herdrstandby.go）。
	// popups と同じく、herdr app の中で withMux がポップアップの関数を入れたときだけ作る。ほかは nil である。
	// withMux の後は代入しないので、排他せずに読める。
	standby *herdrStandby
	// started は、部品の ID（uint64）ごとの、中央のポップアップを開き始めた時刻（time.Time）である（herdr app の中だけ）。
	// 部品の client が繋いだときに、開き始めてからの長さを調べるための記録に書く（#459）。
	started sync.Map
	// standbyTerms は、待たせる部品の client の待ちの番号（uint64）ごとの、その client の端末の番地（string）である（herdr app の中だけ）。
	// 調べるための記録の component_size の行に端末の番地を入れ、opened の行（窓に出した端末の番地）と突き合わせるためである（#473）。
	// 端末を起動したら入れ、その client の接続が終わったら消す。
	standbyTerms sync.Map
}

// herdrTraceDir は、herdr app のポップアップを調べるための記録（herdrTrace）の置き場である。空なら ~/.local/state/vi-imitation である。
// テストは一時ディレクトリにする（利用者の記録に書かない）。テストが server を動かしたまま替えるので、atomic で持つ。
var herdrTraceDir atomic.Pointer[string]

// herdrTraceMax は、記録のファイルの大きさの上限である。超えたら .1 に移して書き直す。
const herdrTraceMax = 1 << 20

// herdrTrace は、目印のファイル herdr-app-mod.debug（mod の記録と同じ。使い方の「herdr app に mod を入れる」）があるときだけ、
// server が herdr app のポップアップを開くかを決めた箇所の記録を、同じディレクトリの herdr-app-server.log に 1 行の JSON で追記する
// （2026-11-27 にオーナーの herdr app で、2 回目からポップアップの依頼が mod に届かなかった原因を、実物で調べるため。#452）。
// kv は名前と値の組で、誤りは文言にする。書けなくても何もしない。
// server の中からは herdrTracer（Server.trace）を通して呼ぶ。server の Close の後に書かないためである。
func herdrTraceWrite(event string, kv ...any) {
	dir := ""
	if p := herdrTraceDir.Load(); p != nil {
		dir = *p
	}
	if dir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return
		}
		dir = filepath.Join(home, ".local", "state", "vi-imitation")
	}
	if _, err := os.Stat(filepath.Join(dir, "herdr-app-mod.debug")); err != nil {
		return
	}
	m := map[string]any{"time": time.Now().UTC().Format(time.RFC3339Nano), "pid": os.Getpid(), "event": event}
	for i := 0; i+1 < len(kv); i += 2 {
		v := kv[i+1]
		if err, ok := v.(error); ok {
			v = err.Error()
		}
		m[fmt.Sprint(kv[i])] = v
	}
	b, err := json.Marshal(m)
	if err != nil {
		return
	}
	path := filepath.Join(dir, "herdr-app-server.log")
	if fi, serr := os.Stat(path); serr == nil && fi.Size() > herdrTraceMax {
		_ = os.Rename(path, path+".1")
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return
	}
	_, _ = f.Write(append(b, '\n'))
	_ = f.Close()
}

// herdrTracer は、server ごとの調べるための記録の書き手である。close の後は書かない。
// close は書いている途中の記録を待ってから戻るので、Server.Close が戻った後に記録のファイルを作ることは無い
// （Close の後に繋いだ部品の client の記録や、取り消された問いの記録が、server の終わりの後に書かれていた。PR #453 の CI の TestHerdrTrace）。
// ゼロ値で使える。
type herdrTracer struct {
	mu     sync.RWMutex
	closed bool
}

// trace は、close の前なら herdrTraceWrite で記録を書く。
func (t *herdrTracer) trace(event string, kv ...any) {
	t.mu.RLock()
	defer t.mu.RUnlock()
	if t.closed {
		return
	}
	herdrTraceWrite(event, kv...)
}

// close は、書いている途中の記録を待ち、以後の記録を書かないようにする。
func (t *herdrTracer) close() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.closed = true
}

// herdrPopupRetry は、herdr app の mod がポップアップを知らないと分かった後に、問い直さない間である（仮）。
// 利用者が mod を入れ直したら、この間の後に開こうとしたときに問い直して、窓に出すようになる。
const herdrPopupRetry = time.Minute

// herdrPopups は、herdr app の mod がポップアップの依頼を知っているかの、覚えた答えである。メソッドは並行に呼んでよい。
type herdrPopups struct {
	// probe は、端末 target に書いた依頼で mod に、知っている操作を問う関数である（mux.PopupStandby の ModOps）。テストでは偽物にする。
	// 答えに popup があれば、ポップアップを開ける。
	probe func(ctx context.Context, target string) ([]string, error)
	// answered は、問いの答え（mod の知っている操作。問えなかったときと、fail で覚え直したときは nil）を知らせる関数である。nil なら知らせない。
	// server は、待たせる部品の client（herdrStandby）を起動するかを決める（#459）。p.mu を持たずに呼ぶ。
	answered func(ops []string)
	// ctx は、問いに渡す ctx の元を返す（Server.muxContext。server の終わりで待ちを打ち切る）。
	ctx func() context.Context
	log *slog.Logger
	// trace は、調べるための記録を書く関数である（Server.trace）。nil なら書かない。
	trace func(event string, kv ...any)
	// onPanic は、問いの goroutine の panic で呼ぶ関数である（recoverPanic）。
	onPanic func()

	mu sync.Mutex
	// ready は、mod がポップアップを知っていると答えたことを表す。
	ready bool
	// asking は、問いの途中であることを表す。
	asking bool
	// failed は、最後に「開けない」と分かった時刻である。ゼロなら、まだ問い終えていない。
	failed time.Time
	// done は、問いを終えるたびに閉じて作り直すチャネルである（テストが問いの終わりを待つ）。
	done chan struct{}
	// closed は、server が終わったことを表す。以後は問わない。
	closed bool
	// wg は、問いの goroutine である。close で待つ（server の Close が戻った後に hc を呼ばない。PR #462 のレビューの必須 1）。
	wg sync.WaitGroup
}

// close は、以後は問わないようにし、問いの途中の goroutine が終わるのを待つ。問いの ctx（Server.muxContext）は先に取り消しておく。
func (p *herdrPopups) close() {
	p.mu.Lock()
	p.closed = true
	p.mu.Unlock()
	p.wg.Wait()
}

// newHerdrPopups は、probe で問う herdrPopups を作る。
func newHerdrPopups(log *slog.Logger, ctx func() context.Context, probe func(context.Context, string) ([]string, error)) *herdrPopups {
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	return &herdrPopups{probe: probe, ctx: ctx, log: log, done: make(chan struct{})}
}

// tracef は、p.trace があれば記録を書く。
func (p *herdrPopups) tracef(event string, kv ...any) {
	if p.trace != nil {
		p.trace(event, kv...)
	}
}

// Ready は、editor.Config.PopupReady である。mod がポップアップを知っていると覚えていれば true を返す。
// そうでなければ、問いの途中でなく、「開けない」と分かってから herdrPopupRetry が経っていれば、端末 from に書いた依頼で問い直し始めて、false を返す。
// イベントループから呼ぶので待たない。
//
// req: FR-326
func (p *herdrPopups) Ready(from string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.tracef("ready", "from", from, "ready", p.ready, "asking", p.asking, "failed", p.failed.UTC().Format(time.RFC3339Nano))
	if p.ready {
		return true
	}
	p.askLocked(from)
	return false
}

// prime は、ペインを知らせた編集の client が繋いだときに呼び、まだ答えを得ていなければ、端末 from に書いた依頼で問い始める。
// 最初のポップアップの前に答えを得ておくためである。
func (p *herdrPopups) prime(from string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.ready && p.failed.IsZero() {
		p.askLocked(from)
	}
}

// askLocked は、問いの途中でなく、問い直してよければ、別の goroutine で問い始める。p.mu を持って呼ぶ。
func (p *herdrPopups) askLocked(from string) {
	if p.closed || p.asking || from == "" || (!p.failed.IsZero() && time.Since(p.failed) < herdrPopupRetry) {
		return
	}
	p.asking = true
	p.wg.Add(1)
	go func() {
		defer p.wg.Done()
		defer recoverPanic(p.onPanic)
		ctx, cancel := context.WithTimeout(p.ctx(), mux.HerdrAppSplitWait)
		ops, err := p.probe(ctx, from)
		cancel()
		ok := err == nil && slices.Contains(ops, "popup")
		if !ok {
			ops = nil
		}
		// 待たせる部品の client を起動するかを先に決める（問いの終わりを待つテストが、起動の始まりも待てるように）。
		if p.answered != nil {
			p.answered(ops)
		}
		p.mu.Lock()
		defer p.mu.Unlock()
		p.tracef("probe", "from", from, "ok", ok, "ops", ops, "err", err)
		p.asking = false
		p.ready = ok
		if !ok {
			// 問えなかった（mod が無い、server が終わった）ときも「開けない」として覚える。
			// 結果が届かなかったときは、記録にも mod とレイアウトのブロックの案内を書く（herdrHint。#619）。
			p.failed = time.Now()
			p.log.Info("herdr app の mod の窓にポップアップを出さず、client の画面の中に描く", "terminal", from, "err", herdrHint(err))
		}
		close(p.done)
		p.done = make(chan struct{})
	}()
}

// fail は、ポップアップを開けなかった誤り err が、mod が無いか古いことを表すなら、「開けない」と覚え直す。
// 開いた後で利用者が mod を外したか、古い mod に入れ替えたときに、次からは client の画面の中に描くためである。
func (p *herdrPopups) fail(err error) {
	if !errors.Is(err, mux.ErrHerdrAppNoReply) && !errors.Is(err, mux.ErrHerdrAppModOutdated) {
		return
	}
	p.tracef("fail", "err", err)
	if p.answered != nil {
		p.answered(nil)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.ready = false
	p.failed = time.Now()
}

// waitAsked は、今の問いが終わるまで待つ（テスト用）。問いの途中でなければすぐ戻る。
func (p *herdrPopups) waitAsked(ctx context.Context) error {
	p.mu.Lock()
	if !p.asking {
		p.mu.Unlock()
		return nil
	}
	done := p.done
	p.mu.Unlock()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
