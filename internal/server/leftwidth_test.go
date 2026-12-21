package server

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/piplupflipper/vi-imitation/internal/editor"
	"github.com/piplupflipper/vi-imitation/internal/mux"
	"github.com/piplupflipper/vi-imitation/internal/mux/muxtest"
	"github.com/piplupflipper/vi-imitation/internal/protocol"
)

// fakeClock は、leftWidths の時計を、テストが進める時刻に替える。
func fakeClock(w *leftWidths) *time.Time {
	now := time.Unix(1_000_000, 0)
	w.now = func() time.Time { return now }
	return &now
}

// leftWidths は、版のペイン（t9）の client が終わったときの、版とファイルのペイン（t7）の client の幅と、ほかの client（木の部品 t8）の
// 幅を、閉じる直前の幅として返す（#735）。
// 版の client が終わった後にファイルのペインの幅が変わっても（閉じた版の幅を受け取った）、覚えた幅は変わらない。
// 前に開いていないペイン、版の client が繋ぐ前に終わったペイン、ファイルのペインの client が先に終わったペインからは、戻す幅を返さない。
//
// req: FR-450
func TestLeftWidths(t *testing.T) {
	ctx := context.Background()
	w := newLeftWidths()
	now := fakeClock(w)
	if r, why := w.take(ctx, "t7", time.Second); why != "none" || !reflect.DeepEqual(r, mux.SplitRestore{}) {
		t.Errorf("覚える前の take = %+v, %q, want 零値, none", r, why)
	}
	w.join(1, "t7", 200)
	w.join(4, "t8", 30)
	w.opened("t7", "t9", nil)
	w.join(2, "t9", 100)
	w.resize(2, 90)
	w.resize(1, 150)
	w.resize(4, 39)
	*now = now.Add(5 * time.Second)
	w.leave(2)
	w.resize(1, 240)
	w.resize(4, 80)
	want := mux.SplitRestore{New: 90, Target: 150, Gone: "t9", Others: map[string]int{"t8": 39}}
	if r, why := w.take(ctx, "t7", time.Second); why != "restore" || !reflect.DeepEqual(r, want) {
		t.Errorf("take = %+v, %q, want %+v, restore", r, why, want)
	}
	// 次の版を開いたら置き換える。版の client が繋ぐ前なら、待たずに分からないと答える。
	w.opened("t7", "t10", nil)
	start := time.Now()
	if r, why := w.take(ctx, "t7", time.Second); why != "unknown" || !reflect.DeepEqual(r, mux.SplitRestore{}) || time.Since(start) > 200*time.Millisecond {
		t.Errorf("版の client が繋ぐ前の take = %+v, %q（%v）, want 零値, unknown, 待たない", r, why, time.Since(start))
	}
	// ファイルのペインの client が先に終わったら、そのペインに覚えた値を捨てる。
	w.join(3, "t10", 80)
	w.leave(1)
	w.leave(3)
	if r, why := w.take(ctx, "t7", time.Second); why != "none" || !reflect.DeepEqual(r, mux.SplitRestore{}) {
		t.Errorf("ファイルのペインの client が終わった後の take = %+v, %q, want 零値, none", r, why)
	}
	// 2 回目の leave と、知らない client の resize は何もしない。nil でも呼べる。
	w.leave(3)
	w.resize(42, 10)
	var none *leftWidths
	none.join(1, "t7", 1)
	none.resize(1, 1)
	none.leave(1)
	none.opened("t7", "t9", nil)
	if _, why := none.take(ctx, "t7", time.Second); why != "none" {
		t.Errorf("nil の take = %q, want none", why)
	}
}

// 利用者が herdr app で版のペインを直接閉じると、閉じた版の幅を受け取ったファイルのペインと木の幅の知らせが、版の client の終わりより先に
// 届くことがある。server は、版の client が生きている間の幅（終わる前の leftWidthRecent の内に広がったものは、広がる前の幅）を覚える
// （#735。PR #739 のレビューの必須 1。規則 3）。leftWidthRecent より前に広がった幅（利用者が版を開いている間に境目を動かした）は、そのまま覚える。
//
// req: FR-450
func TestLeftWidthsUserClosed(t *testing.T) {
	ctx := context.Background()
	w := newLeftWidths()
	now := fakeClock(w)
	w.join(1, "t7", 172)
	w.join(4, "t8", 39)
	w.opened("t7", "t9", nil)
	w.join(2, "t9", 172)
	// 開いている間に、利用者が木と版の境目を動かす（木が 49 桁に広がる）。
	w.resize(4, 49)
	*now = now.Add(10 * time.Second)
	// 版のペインを閉じる。ファイルと木が広がった知らせが、版の client の終わりの 50 ms 前に届く。
	w.resize(1, 242)
	w.resize(4, 145)
	*now = now.Add(50 * time.Millisecond)
	w.leave(2)
	want := mux.SplitRestore{New: 172, Target: 172, Gone: "t9", Others: map[string]int{"t8": 49}}
	if r, why := w.take(ctx, "t7", time.Second); why != "restore" || !reflect.DeepEqual(r, want) {
		t.Errorf("take = %+v, %q, want %+v（広がる前の幅）, restore", r, why, want)
	}
	// 狭まった知らせ（閉じた版の幅を受け取ったのではない）は、そのまま覚える。
	w.opened("t7", "t10", nil)
	w.join(3, "t10", 100)
	*now = now.Add(10 * time.Second)
	w.resize(1, 160)
	*now = now.Add(50 * time.Millisecond)
	w.leave(3)
	if r, _ := w.take(ctx, "t7", time.Second); r.Target != 160 {
		t.Errorf("狭まった後の take の Target = %d, want 160", r.Target)
	}
}

// 版の client がまだ繋いでいれば、take は終わるのを待つ。期限までに終わればその幅を返し、終わらなければ戻す幅を返さない（#735）。
//
// req: FR-450
func TestLeftWidthsTakeWaits(t *testing.T) {
	w := newLeftWidths()
	now := fakeClock(w)
	w.join(1, "t7", 150)
	w.opened("t7", "t9", nil)
	w.join(2, "t9", 90)
	// 分割が終わってから leftWidthRecent より後に閉じる（すぐ閉じた初めての分割は覚えない。TestLeftWidthsQuickReopen）。
	*now = now.Add(5 * time.Second)
	go func() {
		time.Sleep(50 * time.Millisecond)
		w.leave(2)
	}()
	if r, why := w.take(context.Background(), "t7", 2*time.Second); why != "restore" ||
		!reflect.DeepEqual(r, mux.SplitRestore{New: 90, Target: 150, Gone: "t9", Others: map[string]int{}}) {
		t.Errorf("take = %+v, %q, want 90 と 150, restore", r, why)
	}
	w.opened("t7", "t10", nil)
	w.join(3, "t10", 90)
	start := time.Now()
	if r, why := w.take(context.Background(), "t7", 100*time.Millisecond); why != "open" || !reflect.DeepEqual(r, mux.SplitRestore{}) {
		t.Errorf("終わらない版の take = %+v, %q, want 零値, open", r, why)
	}
	if d := time.Since(start); d < 100*time.Millisecond || d > time.Second {
		t.Errorf("待った長さ = %v, want 100 ms ほど", d)
	}
}

// 版を開き直す（幅を戻す分割）と、0.3 秒後に版が閉じる、をくり返す（#735。PR #739 の再レビューの必須 1）。分割の途中と mod の合わせの
// 知らせ（半分に割った 84 桁、合わせた後の 172 桁）は、版が閉じる直前の 1 秒の内に届くが、覚えるのはその分割の結果の桁である。
// 5 回くり返しても、戻す幅はファイル 172 桁、版 172 桁のままである（直す前は、広がる前の 84 桁を覚え、ファイルが狭まり続けた）。
// 初めての分割（幅を戻さない）の後 1 秒の内に版が閉じたら、幅を覚えない（次は半分に割る）。
//
// req: FR-450
func TestLeftWidthsQuickReopen(t *testing.T) {
	ctx := context.Background()
	w := newLeftWidths()
	now := fakeClock(w)
	w.join(1, "t1", 172)
	w.join(2, "t2", 39)
	// 初めての分割の後、すぐ版が閉じる。
	w.opened("t1", "t9", nil)
	w.join(9, "t9", 172)
	*now = now.Add(300 * time.Millisecond)
	w.leave(9)
	if r, why := w.take(ctx, "t1", time.Second); why != "none" {
		t.Fatalf("すぐ閉じた初めての分割の後の take = %+v, %q, want none", r, why)
	}
	// 初めての分割の後、2 秒後に閉じる。閉じる直前の幅を覚える。
	*now = now.Add(5 * time.Second)
	w.opened("t1", "t10", nil)
	w.join(10, "t10", 172)
	*now = now.Add(2 * time.Second)
	w.leave(10)
	want := mux.SplitRestore{New: 172, Target: 172, Gone: "t10", Others: map[string]int{"t2": 39}}
	if r, why := w.take(ctx, "t1", time.Second); why != "restore" || !reflect.DeepEqual(r, want) {
		t.Fatalf("take = %+v, %q, want %+v", r, why, want)
	}
	for i := range 5 {
		ver := fmt.Sprintf("t%d", 11+i)
		id := editor.ClientID(11 + i)
		r, _ := w.take(ctx, "t1", time.Second)
		// 開き直す分割の途中の知らせ: 半分に割った直後の桁。
		w.join(id, ver, 84)
		w.resize(1, 84)
		*now = now.Add(100 * time.Millisecond)
		// 分割が終わる（mod の合わせの結果はファイル 172 桁、版 172 桁）。
		w.opened("t1", ver, &splitResult{newCols: r.New, fromCols: r.Target})
		// 合わせた後の知らせが、分割の後に遅れて届く。
		*now = now.Add(50 * time.Millisecond)
		w.resize(1, 172)
		w.resize(id, 172)
		*now = now.Add(300 * time.Millisecond)
		w.leave(id)
		want := mux.SplitRestore{New: 172, Target: 172, Gone: ver, Others: map[string]int{"t2": 39}}
		if got, why := w.take(ctx, "t1", time.Second); why != "restore" || !reflect.DeepEqual(got, want) {
			t.Fatalf("%d 回目の後の take = %+v, %q, want %+v", i+1, got, why, want)
		}
	}
}

// 開き直してから 2 秒後に利用者が境目を動かし（ファイルを 150 桁、版を 194 桁）、その後に版が閉じたら、動かした後の幅を覚える
// （#735。分割の結果を使うのは、分割が終わってから 1 秒の内に閉じたときだけ）。
//
// req: FR-450
func TestLeftWidthsDragAfterReopen(t *testing.T) {
	w := newLeftWidths()
	now := fakeClock(w)
	w.join(1, "t1", 172)
	w.opened("t1", "t9", &splitResult{newCols: 172, fromCols: 172})
	w.join(9, "t9", 172)
	*now = now.Add(2 * time.Second)
	w.resize(1, 150)
	w.resize(9, 194)
	*now = now.Add(2 * time.Second)
	w.leave(9)
	want := mux.SplitRestore{New: 194, Target: 150, Gone: "t9", Others: map[string]int{}}
	if r, why := w.take(context.Background(), "t1", time.Second); why != "restore" || !reflect.DeepEqual(r, want) {
		t.Errorf("take = %+v, %q, want %+v", r, why, want)
	}
}

// 版を開いて 2 秒後に利用者が境目を動かし、0.3 秒後に server が版を終わらせる（拡張機能の buffer/dispose。ending）と、終わらせ始めた
// 時点の幅（動かした後の幅）を覚え、その後に届く広がりの知らせでは覚え直さない（#735。PR #739 の 3 回目のレビューの必須 1。規則 1）。
// 直す前は、1 秒の内の広がり（動かしたファイルや木）を広がる前の幅に戻し、閉じた版の幅が木に残った。
//
// req: FR-450
func TestLeftWidthsServerEndAfterDrag(t *testing.T) {
	for _, tc := range []struct {
		name string
		drag func(w *leftWidths)
		want mux.SplitRestore
	}{
		{
			"版とファイルの境目を右へ 20 桁", func(w *leftWidths) { w.resize(1, 192); w.resize(9, 152) },
			mux.SplitRestore{New: 152, Target: 192, Gone: "t9", Others: map[string]int{"t2": 39}},
		},
		{
			"木と版の境目を動かして木を 10 桁広げる", func(w *leftWidths) { w.resize(2, 49); w.resize(9, 162) },
			mux.SplitRestore{New: 162, Target: 172, Gone: "t9", Others: map[string]int{"t2": 49}},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := newLeftWidths()
			now := fakeClock(w)
			w.join(1, "t1", 172)
			w.join(2, "t2", 39)
			w.opened("t1", "t9", nil)
			w.join(9, "t9", 172)
			*now = now.Add(2 * time.Second)
			tc.drag(w)
			*now = now.Add(300 * time.Millisecond)
			w.ending(9)
			// 終わらせ始めた後、版の client が終わるまでの間に、閉じた版の幅を受け取った広がりの知らせが届いても、覚えは変わらない。
			*now = now.Add(50 * time.Millisecond)
			w.resize(1, 300)
			w.resize(2, 200)
			w.leave(9)
			if r, why := w.take(context.Background(), "t1", time.Second); why != "restore" || !reflect.DeepEqual(r, tc.want) {
				t.Errorf("take = %+v, %q, want %+v", r, why, tc.want)
			}
		})
	}
}

// 前の回に閉じた版の幅を受け取った木の広がり（今の版を開く前）は、利用者が版を直接閉じた（leave だけ）ときも戻さない
// （#735。PR #739 の 3 回目のレビューの必須 1 の場面 B。規則 2）。server が終わらせた（ending）ときも、今の幅のままである。
// 版の client 自身の幅も同じ 1 秒の内に変わっていれば（利用者が境目を動かした）、ファイルの広がりも戻さない。
//
// req: FR-450
func TestLeftWidthsNoRevertBeforeOpen(t *testing.T) {
	for _, byServer := range []bool{false, true} {
		w := newLeftWidths()
		now := fakeClock(w)
		w.join(1, "t1", 100)
		w.join(2, "t2", 39)
		// 前の版が閉じ、木が閉じた幅を受け取る。
		w.resize(2, 195)
		*now = now.Add(50 * time.Millisecond)
		w.opened("t1", "t10", &splitResult{newCols: 88, fromCols: 100})
		w.join(10, "t10", 88)
		*now = now.Add(1500 * time.Millisecond)
		if byServer {
			w.ending(10)
		}
		w.leave(10)
		want := mux.SplitRestore{New: 88, Target: 100, Gone: "t10", Others: map[string]int{"t2": 195}}
		if r, why := w.take(context.Background(), "t1", time.Second); why != "restore" || !reflect.DeepEqual(r, want) {
			t.Errorf("byServer %v: take = %+v, %q, want %+v", byServer, r, why, want)
		}
	}
	// 利用者が境目を動かし（版とファイルが変わる）、0.3 秒後に版のペインを直接閉じた。ファイルの広がりは戻さない。
	w := newLeftWidths()
	now := fakeClock(w)
	w.join(1, "t1", 172)
	w.opened("t1", "t9", nil)
	w.join(9, "t9", 172)
	*now = now.Add(2 * time.Second)
	w.resize(1, 192)
	w.resize(9, 152)
	*now = now.Add(300 * time.Millisecond)
	w.leave(9)
	want := mux.SplitRestore{New: 152, Target: 192, Gone: "t9", Others: map[string]int{}}
	if r, why := w.take(context.Background(), "t1", time.Second); why != "restore" || !reflect.DeepEqual(r, want) {
		t.Errorf("動かした後に直接閉じた take = %+v, %q, want %+v", r, why, want)
	}
}

// restoreResult は、mod の結果の diag の f_end と n_est を、幅を戻す分割の結果にする。diag が無い、読めない、合わせを諦めた
// （why が done でない）ときは、狙いの桁にする（#735）。
//
// req: FR-450
func TestRestoreResult(t *testing.T) {
	r := mux.SplitRestore{New: 172, Target: 172}
	for _, tc := range []struct {
		diag string
		want splitResult
	}{
		{`{"why":"done","f_end":171,"n_est":173}`, splitResult{newCols: 173, fromCols: 171}},
		{`{"why":"done","f_end":171}`, splitResult{newCols: 172, fromCols: 171}},
		{`{"why":"no-new","f_end":84,"n_est":84}`, splitResult{newCols: 172, fromCols: 172}},
		{`not json`, splitResult{newCols: 172, fromCols: 172}},
		{``, splitResult{newCols: 172, fromCols: 172}},
	} {
		if got := restoreResult(json.RawMessage(tc.diag), r); *got != tc.want {
			t.Errorf("restoreResult(%s) = %+v, want %+v", tc.diag, *got, tc.want)
		}
	}
}

// 分割したペインの部品の client（KindPane。変更ファイルの木）は、幅を覚える（閉じた版の幅を受け取ったペインとして others に入る）。
// 中央のポップアップの部品の client は覚えない（#735。PR #739 の再レビューの推奨 1）。
//
// req: FR-450
func TestNewComponentTermWatchesPane(t *testing.T) {
	s := &Server{leftWidths: newLeftWidths(), log: slog.New(slog.DiscardHandler)}
	pane, pid := s.newComponentTerm(protocol.Hello{Kind: protocol.KindPane, Pane: "t8", Width: 39, View: 1})
	popup, _ := s.newComponentTerm(protocol.Hello{Kind: protocol.KindPopup, Pane: "t7", Width: 80, View: 2})
	if pane.onWidth == nil || pane.onGone == nil || popup.onWidth != nil {
		t.Fatalf("onWidth と onGone = %v %v、ポップアップ %v, want ペインだけ入れる", pane.onWidth != nil, pane.onGone != nil, popup.onWidth != nil)
	}
	pane.onWidth(45)
	if c := s.leftWidths.clients[pid]; c.pane != "t8" || c.cols != 45 || len(s.leftWidths.clients) != 1 {
		t.Errorf("覚えた client = %+v, want t8 の 45 桁だけ", s.leftWidths.clients)
	}
}

// ポップアップの中の client（Hello.InPopup）は、Pane が下のペインを指すので、幅を覚えない（#735）。herdr app の外（leftWidths が無い）では
// 何もしない。
func TestWatchWidthSkips(t *testing.T) {
	s := &Server{leftWidths: newLeftWidths()}
	s.watchWidth(&clientTerm{}, 1, protocol.Hello{Kind: protocol.KindEdit, Pane: "t7", Width: 50, InPopup: true})
	s.watchWidth(&clientTerm{}, 2, protocol.Hello{Kind: protocol.KindEdit, Width: 50})
	if len(s.leftWidths.clients) != 0 {
		t.Errorf("覚えた client = %v, want なし", s.leftWidths.clients)
	}
	ct := &clientTerm{}
	(&Server{}).watchWidth(ct, 3, protocol.Hello{Kind: protocol.KindEdit, Pane: "t7", Width: 50})
	if ct.onWidth != nil || ct.onGone != nil {
		t.Error("herdr app の外で onWidth か onGone を入れた")
	}
}

// waitCols は、server の leftWidths が、ペイン pane の client の幅を cols と覚えるまで待つ（client の知らせは別の goroutine で読むため）。
func waitCols(t *testing.T, srv *Server, pane string, cols int) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		w := srv.leftWidths
		w.mu.Lock()
		got := 0
		for _, c := range w.clients {
			if c.pane == pane {
				got = c.cols
			}
		}
		w.mu.Unlock()
		if got == cols {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("ペイン %s の幅 = %d, want %d", pane, got, cols)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// herdr app の中で見比べの版（diff/start の左。Transient）を開き直すと、server は、前の版のペイン（t9）の client が終わったときの版と
// ファイルのペイン（t7）の幅を、mod への依頼の restore に入れる（#735）。版の client が終わった後に届いたファイルのペインの幅
// （閉じた版の幅を受け取った）は使わない。最初の版と、右に開く見比べ（:diffsplit）には入れない。
// 開き直しを始めた時点で前の版の client がまだ繋いでいれば、終わるのを待ってから依頼を書く（拡張機能は前の版を閉じた直後に次を開く）。
// 調べるための記録の split の行に、狙った幅を残す（mod が古く、結果の diag が無いときも狙いが分かるように）。
// 開き直した版の client が 1 秒の内に終わったら、その開き直しの mod の結果（diag の f_end と n_est）を、次の開き直しの restore に入れる。
//
// req: FR-450
func TestDiffSplitHerdrAppRestore(t *testing.T) {
	old := herdrTraceDir.Load()
	traceDir := t.TempDir()
	herdrTraceDir.Store(&traceDir)
	t.Cleanup(func() { herdrTraceDir.Store(old) })
	if err := os.WriteFile(filepath.Join(traceDir, "herdr-app-mod.debug"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	hc := inHerdrApp(t)
	var mu sync.Mutex
	var splits []muxtest.Request
	hc.ServeMod(t, func(_ string, req muxtest.Request) muxtest.Reply {
		if req.Op != "split" {
			return muxtest.Reply{Error: "unknown op " + req.Op}
		}
		mu.Lock()
		defer mu.Unlock()
		splits = append(splits, req)
		rep := muxtest.Reply{Terminal: []string{"t9", "t10", "t11"}[min(len(splits)-1, 2)]}
		if req.Restore != nil {
			// mod が合わせた後のファイルの桁と、版の桁の見積もりを結果に書く（mod の fitRestore と同じ形）。
			rep.Diag = json.RawMessage(`{"why":"done","f_end":160,"n_est":170}`)
		}
		return rep
	})
	first, _, srv, wd := startHerdrAppServerAt(t)
	sock, _ := srv.sock.Load().(string)
	split := func(left bool) {
		t.Helper()
		if err := srv.splitPane("t7", "", wd, "1", diffSplitOpts(left)); err != nil {
			t.Fatalf("splitPane = %v", err)
		}
	}
	// 最初の版を開く。前の版を知らないので restore は無い。初めての分割の後 1 秒の内に閉じた版の幅は覚えないので、それより長く開いておく。
	split(true)
	time.Sleep(leftWidthRecent + 100*time.Millisecond)
	// 版のペイン t9 の client（ここでは、繋いだまま残る編集の client で真似る）が繋ぎ、幅を知らせる。ファイルのペインの幅も変わる。
	ver, err := protocol.Dial(sock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ver.Close() })
	if err = ver.Send(protocol.Hello{Kind: protocol.KindEdit, Width: 100, Height: 10, Pane: "t9", WorkDir: wd, Files: []string{filepath.Join(wd, "b.txt")}}); err != nil {
		t.Fatal(err)
	}
	waitScreenText(t, screens(ver), "b.txt")
	// 左隣のペイン t8（木の部品の client に当たる。ここでは編集の client で真似る）も繋ぐ。閉じる直前の幅が restore の others に入る。
	tree, err := protocol.Dial(sock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = tree.Close() })
	if err = tree.Send(protocol.Hello{Kind: protocol.KindEdit, Width: 39, Height: 10, Pane: "t8", WorkDir: wd}); err != nil {
		t.Fatal(err)
	}
	waitCols(t, srv, "t8", 39)
	for _, ev := range []struct {
		c    protocol.ClientConn
		pane string
		w    int
	}{{ver, "t9", 90}, {first, "t7", 150}} {
		if err = ev.c.Send(protocol.Event{Resize: true, Width: ev.w, Height: 10}); err != nil {
			t.Fatal(err)
		}
		waitCols(t, srv, ev.pane, ev.w)
	}
	// 版を開き直す。前の版の client は、開き直しを始めた後に終わる。
	done := make(chan struct{})
	go func() {
		defer close(done)
		time.Sleep(100 * time.Millisecond)
		_ = ver.Close()
		// 閉じた版の幅をファイルのペインが受け取る（版の client が終わった後の知らせ）。
		time.Sleep(20 * time.Millisecond)
		_ = first.Send(protocol.Event{Resize: true, Width: 243, Height: 10})
	}()
	split(true)
	<-done
	waitCols(t, srv, "t7", 243)
	// 開き直した版 t10 の client が繋いで、1 秒の内に終わる（PR #739 の 3 回目のレビューの推奨 1）。server は client の知らせでなく、
	// その開き直しの結果（mod の diag の f_end 160 と n_est 170）を閉じる直前の幅として覚え、次の開き直しの restore に入れる。
	quick, err := protocol.Dial(sock)
	if err != nil {
		t.Fatal(err)
	}
	if err = quick.Send(protocol.Hello{Kind: protocol.KindEdit, Width: 120, Height: 10, Pane: "t10", WorkDir: wd}); err != nil {
		t.Fatal(err)
	}
	waitCols(t, srv, "t10", 120)
	_ = quick.Close()
	split(true)
	// 右に開く見比べには入れない。
	split(false)

	mu.Lock()
	got := slices.Clone(splits)
	mu.Unlock()
	if len(got) != 4 {
		t.Fatalf("split の依頼 = %+v, want 4 つ", got)
	}
	if want := (&muxtest.Restore{New: 170, From: 160, Gone: "t10", Others: map[string]int{"t8": 39}}); got[2].Direction != "left" || !reflect.DeepEqual(got[2].Restore, want) {
		t.Errorf("すぐ閉じた版の後の開き直しの依頼 = %+v（restore %+v）, want 左で restore %+v（前の開き直しの結果）", got[2], got[2].Restore, want)
	}
	got = append(got[:2], got[3])
	if got[0].Restore != nil || got[0].Direction != "left" {
		t.Errorf("最初の版の依頼 = %+v, want 左で restore なし", got[0])
	}
	if want := (&muxtest.Restore{New: 90, From: 150, Gone: "t9", Others: map[string]int{"t8": 39}}); got[1].Direction != "left" || !reflect.DeepEqual(got[1].Restore, want) {
		t.Errorf("開き直しの依頼 = %+v（restore %+v）, want 左で restore %+v", got[1], got[1].Restore, want)
	}
	if got[2].Restore != nil || got[2].Direction != "right" {
		t.Errorf("右の依頼 = %+v, want restore なし", got[2])
	}

	log := filepath.Join(traceDir, "herdr-app-server.log")
	deadline := time.Now().Add(10 * time.Second)
	for {
		var restores []map[string]any
		b, _ := os.ReadFile(log)
		for line := range strings.SplitSeq(strings.TrimSpace(string(b)), "\n") {
			var m map[string]any
			if json.Unmarshal([]byte(line), &m) == nil && m["event"] == "split" {
				restores = append(restores, m)
			}
		}
		if len(restores) == 4 {
			r0, r1, r2 := restores[0], restores[1], restores[2]
			if r0["restore"] != "none" || r1["restore"] != "restore" || r1["restore_new"] != float64(90) || r1["restore_from"] != float64(150) ||
				r1["restore_gone"] != "t9" || r2["restore_new"] != float64(170) || r2["restore_from"] != float64(160) || restores[3]["restore"] != nil {
				t.Errorf("記録の split の行 = %v, want 1 行目は none、2 行目は 90 と 150 と t9、3 行目は 170 と 160、4 行目は restore なし", restores)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("記録の split の行が 4 つにならない:\n%s", b)
		}
		time.Sleep(20 * time.Millisecond)
	}
}
