package exthost

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/internal/buffer"
)

// 稼働中になる前に呼んだ Send の、送る順と、送らずに終える場合を確かめる（#1105）。
// 起動は Config.CheckManifest（manifestCheck）で止めておき、テストが決めた時点で進める。

// lateParams は、送信の列に積む処理が Host.mu の外で行われたら、later が閉じるまで JSON にするのを待たせる問い合わせの引数である。
// 稼働中へ移した後に別の goroutine が積む作りでは、後から呼んだものに必ず追い越される。
type lateParams struct {
	h      *Host
	params any
	later  <-chan struct{}
}

func (p lateParams) MarshalJSON() ([]byte, error) {
	if p.h.mu.TryLock() {
		p.h.mu.Unlock()
		<-p.later
	}
	return json.Marshal(p.params)
}

// startupHarness は、起動の途中（宣言ファイルの確かめ）で止まる拡張機能 x を持つ harness と、止めている確かめを返す。
func startupHarness(t *testing.T, mode string) (*harness, *manifestCheck) {
	t.Helper()
	check := newManifestCheck()
	check.stuck.Store(true)
	return newHarness(t, []Spec{fakeSpec(t, "x", mode, "")}, func(c *Config) {
		check.config(c)
		c.InitTimeout = time.Minute
		c.ShutdownTimeout = 50 * time.Millisecond // modeNoInit は shutdown で終わらない
	}, true), check
}

// proceed は、起動が止まるのを待ってから、進める。
func (m *manifestCheck) proceed(t *testing.T) {
	t.Helper()
	m.waitStuck(t)
	m.release()
}

// send は、ID が id の command/execute を拡張機能 x へ送る。wrap が nil でなければ、引数を包む。
func (hs *harness) send(id string, opts SendOptions, wrap func(any) any) *Query {
	hs.t.Helper()
	var params any = ext.CommandExecuteParams{ID: id}
	if wrap != nil {
		params = wrap(params)
	}
	opts.Tag = id
	q, err := hs.h.Send("x", ext.MethodCommandExecute, params, opts)
	if err != nil {
		hs.t.Fatalf("Send %s: %v", id, err)
	}
	return q
}

// result は、send で送った id の結果を待って返す。
func (hs *harness) result(id string) *QueryResult {
	hs.t.Helper()
	return hs.waitEvent("query result "+id, func(ev Event) bool {
		qr, ok := ev.(*QueryResult)
		return ok && qr.Tag == id
	}).(*QueryResult)
}

// change は、バッファ 1 の b の先頭に 1 文字を入れ、Host へ知らせる。
func (hs *harness) change(b *buffer.Buffer) buffer.Change {
	hs.t.Helper()
	c, err := b.Apply(buffer.Transaction{BaseVersion: b.Version(), Edits: []buffer.Edit{{Text: "z"}}})
	if err != nil {
		hs.t.Fatal(err)
	}
	if err := hs.h.ChangeBuffer(1, c); err != nil {
		hs.t.Fatal(err)
	}
	return c
}

// received は、偽の拡張機能が受け取ったもののうち、command/execute、バッファの同期、テストの通知を、届いた順に返す。
func (hs *harness) received() []string {
	hs.t.Helper()
	var got []string
	for _, l := range hs.fakeState().Log {
		if id, ok := strings.CutPrefix(l, "command:"); ok {
			id, _, _ = strings.Cut(id, ":")
			got = append(got, id)
		} else if note, ok := strings.CutPrefix(l, "notification:test/"); ok {
			got = append(got, note)
		} else if strings.HasPrefix(l, "open:") || strings.HasPrefix(l, "change:") || strings.HasPrefix(l, "resync:") {
			got = append(got, l)
		}
	}
	return got
}

// 起動を待つ間に呼んだ Send は、次の Send、稼働中になった直後の Send、buffer/change、Notify のどれにも追い越されない（#1105）。
// 起動を待つ間に変えたバッファの内容は、Send より先に全文で届く。
//
// req: FR-18
func TestSendOrderAcrossStartup(t *testing.T) {
	for _, tt := range []struct {
		name string
		// starting は、最初の Send の後の、起動を待つ間に行う。running は、稼働中になった後に行う。
		starting, running func(hs *harness, b *buffer.Buffer)
		// follower は、最初の Send の後に送る問い合わせの ID である。空なら無い。
		follower string
		want     []string
	}{
		{
			name:     "起動を待つ間の Send どうし",
			starting: func(hs *harness, _ *buffer.Buffer) { hs.send("second", SendOptions{}, nil) },
			follower: "second",
			want:     []string{"open:1:0", "first", "second"},
		},
		{
			name:     "稼働中になった直後の Send",
			running:  func(hs *harness, _ *buffer.Buffer) { hs.send("second", SendOptions{}, nil) },
			follower: "second",
			want:     []string{"open:1:0", "first", "second"},
		},
		{
			name:    "稼働中になった直後の buffer/change",
			running: func(hs *harness, b *buffer.Buffer) { hs.change(b) },
			want:    []string{"open:1:0", "first", "change:1:0->1"},
		},
		{
			name: "稼働中になった直後の Notify",
			running: func(hs *harness, _ *buffer.Buffer) {
				if err := hs.h.Notify("x", "test/note", nil); err != nil {
					hs.t.Fatal(err)
				}
			},
			want: []string{"open:1:0", "first", "note"},
		},
		{
			name:     "起動を待つ間に変えたバッファ",
			starting: func(hs *harness, b *buffer.Buffer) { hs.change(b) },
			want:     []string{"open:1:1", "first"},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			hs, check := startupHarness(t, modeNormal)
			later := make(chan struct{})
			release := sync.OnceFunc(func() { close(later) })
			t.Cleanup(release)
			b := buffer.New("a")
			if err := hs.h.OpenBuffer(snapshot(1, "", b)); err != nil {
				t.Fatal(err)
			}
			hs.send("first", SendOptions{}, func(p any) any { return lateParams{h: hs.h, params: p, later: later} })
			if tt.starting != nil {
				tt.starting(hs, b)
			}
			check.proceed(t)
			hs.waitState("x", StateRunning)
			if tt.running != nil {
				tt.running(hs, b)
			}
			if tt.follower != "" {
				if qr := hs.result(tt.follower); qr.Err != nil {
					t.Fatal(qr.Err)
				}
			}
			release()
			if qr := hs.result("first"); qr.Err != nil {
				t.Fatal(qr.Err)
			}
			if got := hs.received(); !slices.Equal(got, tt.want) {
				t.Errorf("届いた順 = %q, want %q", got, tt.want)
			}
		})
	}
}

// 起動を待つ間から稼働中になった後まで、Send、ChangeBuffer、Notify を続けて呼んでも、呼んだ順に届く。
// 稼働中になる前の変更は全文に含まれ、稼働中になる前の Notify は送らない。
//
// req: FR-16, FR-18
func TestSendOrderWhileBecomingRunning(t *testing.T) {
	hs, check := startupHarness(t, modeNormal)
	b := buffer.New("a")
	if err := hs.h.OpenBuffer(snapshot(1, "", b)); err != nil {
		t.Fatal(err)
	}
	const after = 100 // 稼働中になった後に続ける回数
	var versions []uint64
	round := func() {
		i := len(versions)
		hs.send(fmt.Sprintf("q%d", i), SendOptions{}, nil)
		versions = append(versions, hs.change(b).After)
		if err := hs.h.Notify("x", fmt.Sprintf("test/n%d", i), nil); err != nil {
			t.Fatal(err)
		}
	}
	round()
	check.proceed(t)
	// 起動を進めた直後から続けて呼び、稼働中になる時点を間に挟む。
	for hs.state("x") != StateRunning {
		round()
		if len(versions) > 500 {
			time.Sleep(100 * time.Microsecond) // 起動が遅いときに、問い合わせを溜めすぎない
		}
	}
	for range after {
		round()
	}

	got := hs.received()
	var open uint64
	if len(got) == 0 {
		t.Fatal("何も届いていない")
	}
	if _, err := fmt.Sscanf(got[0], "open:1:%d", &open); err != nil {
		t.Fatalf("最初に届いたもの = %q, want 全文", got[0])
	}
	want := []string{got[0]}
	for i, v := range versions {
		want = append(want, fmt.Sprintf("q%d", i))
		if v > open {
			want = append(want, fmt.Sprintf("change:1:%d->%d", v-1, v))
		}
		// 全文に含まれる最後の変更の直後の Notify は、稼働中になる前にも後にもなりうる。
		if n := fmt.Sprintf("n%d", i); v > open || v == open && slices.Contains(got, n) {
			want = append(want, n)
		}
	}
	for i := range min(len(got), len(want)) {
		if got[i] != want[i] {
			t.Fatalf("%d 件目 = %s, want %s（呼んだ順に届いていない）", i, got[i], want[i])
		}
	}
	if len(got) != len(want) {
		t.Fatalf("%d 件が届いた、want %d 件", len(got), len(want))
	}
}

// 起動を待つ間に期限を過ぎた問い合わせと、取り消した問い合わせは、稼働中になっても送らない。残りは送る。
//
// req: FR-17, FR-18
func TestSendExpiredWhileStarting(t *testing.T) {
	hs, check := startupHarness(t, modeNormal)
	hs.send("expired", SendOptions{Timeout: time.Millisecond}, nil)
	kept := hs.send("kept", SendOptions{}, nil)
	defer kept.Cancel()
	cancelled := hs.send("cancelled", SendOptions{}, nil)
	// StartTimeout は、起動を含む問い合わせの期限を延ばす。
	hs.send("extended", SendOptions{Timeout: time.Millisecond, StartTimeout: waitTimeout}, nil)
	late := hs.send("late", SendOptions{}, nil)
	if qr := hs.result("expired"); !errors.Is(qr.Err, ErrTimeout) {
		t.Errorf("期限を過ぎた問い合わせの誤り = %v", qr.Err)
	}
	cancelled.Cancel()
	if qr := hs.result("cancelled"); !errors.Is(qr.Err, context.Canceled) {
		t.Errorf("取り消した問い合わせの誤り = %v", qr.Err)
	}
	late.Cancel() // 結果を待たずに起動を進める
	check.proceed(t)
	if qr := hs.result("late"); !errors.Is(qr.Err, context.Canceled) {
		t.Errorf("起動を進める直前に取り消した問い合わせの誤り = %v", qr.Err)
	}
	for _, id := range []string{"kept", "extended"} {
		if qr := hs.result(id); qr.Err != nil {
			t.Errorf("%s: %v", id, qr.Err)
		}
	}
	if got, want := hs.received(), []string{"kept", "extended"}; !slices.Equal(got, want) {
		t.Errorf("届いた問い合わせ = %q, want %q", got, want)
	}
}

// 稼働中へ移すロックの中で、まだ待つ列に残っている取り消した問い合わせを見つけたら、送らずに終える。
//
// req: FR-18
func TestTransmitWaitingSkipsCancelled(t *testing.T) {
	hs := newHarness(t, []Spec{fakeSpec(t, "x", modeNormal, "")}, nil, true)
	if err := hs.h.Start("x"); err != nil {
		t.Fatal(err)
	}
	hs.waitState("x", StateRunning)
	done, cancel := context.WithCancel(ctx)
	cancel()
	mk := func(ctx context.Context, id string) *request {
		return &request{ctx: ctx, method: ext.MethodCommandExecute, params: ext.CommandExecuteParams{ID: id}, done: make(chan struct{})}
	}
	cancelled, kept := mk(done, "cancelled"), mk(ctx, "kept")
	hs.h.mu.Lock()
	e := hs.h.exts["x"]
	e.waiting = []*request{cancelled, kept}
	hs.h.transmitWaitingLocked(e, e.run)
	left := len(e.waiting)
	hs.h.mu.Unlock()
	<-cancelled.done
	<-kept.done
	if left != 0 || cancelled.sent != nil || !errors.Is(cancelled.err, context.Canceled) || kept.sent == nil || kept.err != nil {
		t.Errorf("残り %d 件、取り消した方 = %+v、残した方 = %+v", left, cancelled, kept)
	}
	if got := hs.received(); !slices.Equal(got, []string{"kept"}) {
		t.Errorf("届いた問い合わせ = %q", got)
	}
}

// 起動に失敗したか、起動の途中で止めたか、起動し直したら、待っていたすべての問い合わせが、1 回ずつ ErrUnavailable で終わる。
//
// req: FR-18, NFR-03
func TestSendFailsWhenStartFails(t *testing.T) {
	for _, tt := range []struct {
		name, mode string
		stop       func(hs *harness, check *manifestCheck) error
		// want は、誤りが ErrUnavailable のほかに包むものである。nil なら無い。
		want error
		text string
	}{
		{"プロセスがすぐに終わる", modeExit, nil, nil, "state restart-wait"},
		{"宣言ファイルが変わっている", modeNormal, func(_ *harness, c *manifestCheck) error { c.changed.Store(true); return nil }, ErrManifestChanged, ""},
		{"Disable", modeNoInit, func(hs *harness, _ *manifestCheck) error { return hs.h.Disable("x") }, nil, "state stopping"},
		{"Reload", modeNoInit, func(hs *harness, _ *manifestCheck) error { return hs.h.Reload("x") }, nil, "state stopping"},
		// Restart は、止める前の確かめ（CheckManifest）が済むと restartLocked で止める。
		{"Restart", modeNoInit, func(hs *harness, _ *manifestCheck) error {
			hs.h.mu.Lock()
			defer hs.h.mu.Unlock()
			hs.h.restartLocked(hs.h.exts["x"])
			return nil
		}, nil, "state stopping"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			hs, check := startupHarness(t, tt.mode)
			const n = 20
			for i := range n {
				hs.send(fmt.Sprint(i), SendOptions{Timeout: time.Minute}, nil)
			}
			check.waitStuck(t)
			if tt.stop != nil {
				if err := tt.stop(hs, check); err != nil {
					t.Fatal(err)
				}
			}
			check.stuck.Store(false)
			close(check.answer)
			for i := range n {
				qr := hs.result(fmt.Sprint(i))
				if !errors.Is(qr.Err, ErrUnavailable) || tt.want != nil && !errors.Is(qr.Err, tt.want) || !strings.Contains(qr.Err.Error(), tt.text) {
					t.Fatalf("%d 件目の誤り = %v", i, qr.Err)
				}
			}
			hs.h.mu.Lock()
			left := len(hs.h.exts["x"].waiting)
			hs.h.mu.Unlock()
			if left != 0 {
				t.Errorf("%d 件が待つ列に残った", left)
			}
			hs.mu.Lock()
			defer hs.mu.Unlock()
			results := 0
			for _, ev := range hs.events {
				if _, ok := ev.(*QueryResult); ok {
					results++
				}
			}
			if results != n {
				t.Errorf("結果 = %d 件, want %d 件", results, n)
			}
		})
	}
}

// 起動を待つ問い合わせが残っていても、Close は待たずに終わる。
func TestCloseWithWaitingSend(t *testing.T) {
	hs, check := startupHarness(t, modeNormal)
	hs.send("q", SendOptions{Timeout: time.Hour}, nil)
	check.waitStuck(t)
	if err := hs.h.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := hs.h.Send("x", ext.MethodCommandExecute, nil, SendOptions{}); !errors.Is(err, ErrClosed) {
		t.Errorf("Close の後の Send = %v", err)
	}
}
