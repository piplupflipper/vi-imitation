package editor

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/internal/ui"
)

// fakeClock は、テストが進める時計である（Config.Now）。
type fakeClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *fakeClock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *fakeClock) add(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

// startListStats は、時計 clk と状態の置き場 state で、プレビューを出す幅の偽の端末のエディタを起動し、6 項目の一覧を開く。
func startListStats(t *testing.T, clk *fakeClock, state string) (*harness, *fakeTimers, *floatState, string) {
	t.Helper()
	dir := previewDir(t)
	term := newFakeTerm()
	term.w, term.h = 200, 12
	h := startTerm(t, term, Config{WorkDir: dir, StateDir: state, Now: clk.now})
	ft := &fakeTimers{}
	h.e.do(func() { h.e.afterFunc = ft.after })
	h.settle()
	var items []ext.ViewItem
	for _, name := range []string{"x1.txt", "x2.txt", "x3.txt", "a.go", "b.txt", "c.txt"} {
		items = append(items, ext.ViewItem{ID: name, Label: name, Preview: pvOf(filepath.Join(dir, name))})
	}
	f := openPreviewFloat(h, ext.ViewList, items)
	return h, ft, f, dir
}

// readListStats は、状態の置き場 state の list-keys.log の行を読む。
func readListStats(t *testing.T, state string) ([]listStatsLine, string) {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(state, listStatsFileName))
	if err != nil {
		t.Fatal(err)
	}
	var lines []listStatsLine
	sc := bufio.NewScanner(strings.NewReader(string(b)))
	for sc.Scan() {
		var l listStatsLine
		if err := json.Unmarshal(sc.Bytes(), &l); err != nil {
			t.Fatalf("line %q: %v", sc.Text(), err)
		}
		lines = append(lines, l)
	}
	return lines, string(b)
}

// プレビュー付きの一覧を閉じたら、開いていた間の移動のキーの数と間隔の分布、押し続けの切れ目、プレビューを開いた数と
// 押し続けの途中で開いた数、送った画面の数、経路と桁数を、状態の置き場の list-keys.log に 1 行で書く（#491）。
// カーソルの動かないキーは数えない。ファイルのパスと項目の文字は書かない。
func TestListKeyStats(t *testing.T) {
	clk := &fakeClock{t: time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC)}
	state := t.TempDir()
	h, ft, f, dir := startListStats(t, clk, state)
	step := func(d time.Duration, key string) {
		t.Helper()
		clk.add(d)
		h.keys(key)
		h.settle()
	}
	ms := time.Millisecond

	fireLast(h, ft, 0) // x1.txt のプレビューを開く（開いた数 1）
	waitPreview(h, f, "p:"+filepath.Join(dir, "x1.txt")+"#-")
	step(100*ms, "j")  // 開いてから 100 ms（押し続けの途中で開いた数 1）。最初のキーは間隔を持たない
	step(10*ms, "j")   // 25 ms 未満
	step(30*ms, "j")   // 50 ms 未満
	step(80*ms, "j")   // 100 ms 未満
	step(150*ms, "k")  // 200 ms 未満
	step(400*ms, "k")  // 500 ms 未満
	step(600*ms, "k")  // 切れ目
	fireLast(h, ft, 7) // x2.txt のプレビューを開く（開いた数 2）
	h.eventually("2 回目のプレビュー", func() bool { return !f.preview.loading && f.preview.key != "" && f.stats.previewOpens == 2 })
	step(350*ms, "j") // 500 ms 未満。開いてから 300 ms を過ぎたので、途中で開いた数に数えない
	step(20*ms, "k")  // 25 ms 未満
	step(20*ms, "k")  // 25 ms 未満（先頭の行）
	step(20*ms, "k")  // 先頭の行なので動かない。数えない
	h.e.do(func() {
		if f.stats == nil {
			t.Fatal("no stats on a list with a preview")
		}
	})
	h.keys("<Esc>")
	h.settle()

	lines, raw := readListStats(t, state)
	if len(lines) != 1 {
		t.Fatalf("lines = %d, want 1:\n%s", len(lines), raw)
	}
	l := lines[0]
	if l.Event != "list-keys" || l.Kind != "list" || l.Route != "inline" || l.Cols != 200 || !l.Preview || l.Partial {
		t.Errorf("header = %+v", l)
	}
	if l.Keys != 10 || !slices.Equal(l.Gaps, []int{3, 1, 1, 1, 2}) || l.Breaks != 1 {
		t.Errorf("keys %d, gaps %v, breaks %d; want 10, [3 1 1 1 2], 1", l.Keys, l.Gaps, l.Breaks)
	}
	if l.PreviewOpens != 2 || l.MidHold != 1 {
		t.Errorf("previewOpens %d, midHold %d; want 2, 1", l.PreviewOpens, l.MidHold)
	}
	// 偽の端末は送り終えを知らせないので、画面は数えるが大きさは分からない。
	if l.Frames == 0 || l.BytesKnown || l.Bytes != 0 {
		t.Errorf("frames %d, bytes %d, known %v; want frames > 0 with unknown sizes", l.Frames, l.Bytes, l.BytesKnown)
	}
	if want := (100 + 10 + 30 + 80 + 150 + 400 + 600 + 350 + 60) * ms; l.OpenMs != want.Milliseconds() {
		t.Errorf("openMs = %d, want %d", l.OpenMs, want.Milliseconds())
	}
	if strings.Contains(raw, dir) || strings.Contains(raw, "x1.txt") {
		t.Errorf("the record has a path or an item: %s", raw)
	}
}

// 移動のキーが上限の数に達したら、閉じるのを待たずに partial の行を書き、数え直す（#491）。
// プレビューの欄を持たない一覧は数えない。
func TestListKeyStatsPartial(t *testing.T) {
	clk := &fakeClock{t: time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC)}
	state := t.TempDir()
	h, _, _, _ := startListStats(t, clk, state)
	h.e.do(func() { h.e.listFlushKeys = 3 })
	for range 4 {
		clk.add(30 * time.Millisecond)
		h.keys("j")
		h.settle()
	}
	lines, raw := readListStats(t, state)
	if len(lines) != 1 || !lines[0].Partial || lines[0].Keys != 3 || !slices.Equal(lines[0].Gaps, []int{0, 2, 0, 0, 0}) {
		t.Fatalf("after 4 keys:\n%s", raw)
	}
	h.keys("<Esc>")
	h.settle()
	lines, raw = readListStats(t, state)
	// 2 行目の最初のキーは、前の行の最後のキーからの間隔を持つ。
	if len(lines) != 2 || lines[1].Partial || lines[1].Keys != 1 || !slices.Equal(lines[1].Gaps, []int{0, 1, 0, 0, 0}) {
		t.Fatalf("after closing:\n%s", raw)
	}

	// プレビューの欄を持たない一覧（hasPreview が無い）は数えない。
	h.e.do(func() {
		f := h.e.newComponentFloat(ext.ViewComponent{Kind: ext.ViewList, Items: []ext.ViewItem{{ID: "1", Label: "1"}, {ID: "2", Label: "2"}}}, "")
		f.center, f.focused = true, true
		h.e.openFloat(f)
	})
	h.keys("j<Esc>")
	h.settle()
	if lines, raw = readListStats(t, state); len(lines) != 2 {
		t.Errorf("a list without a preview was recorded:\n%s", raw)
	}
}

// fakeMetered は、送り終えを知らせられる偽の端末（MeteredTerminal）である。
type fakeMetered struct {
	*fakeTerm
	keyAt []time.Time
}

func (m *fakeMetered) DrawMetered(s ui.Screen, dm *DrawMeter, keyAt time.Time) error {
	m.keyAt = append(m.keyAt, keyAt)
	dm.Sent(100, keyAt, keyAt.Add(40*time.Millisecond))
	return m.Draw(s)
}

// 端末が送り終えを知らせられるなら、まだ映していない最初の移動のキーの時刻を渡し、送った大きさとキーから送り終えるまでを端末に数えさせる。
func TestListKeyStatsMetered(t *testing.T) {
	clk := &fakeClock{t: time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC)}
	h, _, f, _ := startListStats(t, clk, "")
	clk.add(30 * time.Millisecond)
	h.keys("j")
	h.settle()
	h.e.do(func() {
		st := f.stats
		at := clk.now().Add(-5 * time.Millisecond)
		st.pendingKey = at
		st.meter.Take() // 偽の端末（送り終えを知らせない）へ出した画面を捨てる
		mt := &fakeMetered{fakeTerm: newFakeTerm()}
		_ = h.e.drawListFrame(mt, ui.Screen{Grid: ui.NewGrid(1, 1)}, f, clk.now())
		_ = h.e.drawListFrame(mt, ui.Screen{Grid: ui.NewGrid(1, 1)}, f, clk.now())
		if len(mt.keyAt) != 2 || !mt.keyAt[0].Equal(at) || !mt.keyAt[1].IsZero() {
			t.Errorf("keyAt = %v, want the pending key, then none", mt.keyAt)
		}
		frames, bytes, maxBytes, unknown, keyMax := st.meter.Take()
		if frames != 2 || bytes != 200 || maxBytes != 100 || unknown || keyMax != 40*time.Millisecond {
			t.Errorf("meter = %d %d %d %v %v", frames, bytes, maxBytes, unknown, keyMax)
		}
	})
}
