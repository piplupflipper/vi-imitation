package editor

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/piplupflipper/vi-imitation/internal/command"
)

// editor/open の tab（ext.EditorOpenParams.Tab。FR-394）のテスト。

// waitOutputDone は、拡張機能 fake の結果 name に done を含む行が n 行そろうまで待ち、結果の全体を返す。
func (h *harness) waitOutputDone(name string, n int) string {
	h.t.Helper()
	var out string
	h.eventually("fake の結果 "+name, func() bool {
		out = h.outputOf(name)
		return strings.Count(out, "done") >= n
	})
	return out
}

// tabState は、バッファ bs がどの client のタブか（client 0 なら 0、どのタブでもなければ -1）と、画面に出さないバッファかを、
// 失敗の表示に使う短い文字列にする。bs が nil なら "nil" を返す。
func (h *harness) tabState(bs *bufView) string {
	if bs == nil {
		return "nil"
	}
	return fmt.Sprintf("client=%d offscreen=%v", slices.Index(h.clients(), bs.owner), bs.offscreen)
}

// curTab は、読み込んでいる client のカーソルのあるタブのファイル名を返す。
func (h *harness) curTab() string {
	var s string
	h.e.do(func() { s = filepath.Base(h.cur().path) })
	return s
}

// openp は、fake.openp で、JSON の params の editor/open を送り、応答の行を返す。n は、これで何回目の fake.openp かである。
func (h *harness) openp(n int, params string) string {
	h.t.Helper()
	h.keys(":fake.openp " + params + "<CR>")
	lines := strings.Split(strings.TrimSpace(h.waitOutputDone("openp", n)), "\n")
	h.settle()
	return lines[len(lines)-1]
}

// mrreview-vi が :MrReview で変更ファイルをタブに並べる手順（最初のファイルを focus で開き、残りを逆の順に tab で開く）で、
// 最初のファイルの右に、渡した順にタブが並ぶ。カーソルは最初のファイルに残り、tab で開いたものは画面に出さないバッファにならない。
// カーソルのあるタブの右に足すので、元からあるカーソルの右のタブ（z.txt）は、並べたタブの右に押し出される。
//
// req: FR-394
func TestEditorOpenTabOrder(t *testing.T) {
	files := map[string]string{"a.txt": "a\n", "z.txt": "z\n"}
	names := []string{"b.txt", "c.txt", "d.txt", "e.txt"}
	for _, n := range names {
		files[n] = n + "\n"
	}
	dir := writeFiles(t, files)
	h := start(t, Config{WorkDir: dir, Extensions: fakeSpecs(t)}, "a.txt", "z.txt")
	h.keys(":bp<CR>")
	h.settle()
	if got := h.tabNames(0); got != "a.txt z.txt" {
		t.Fatalf("始めのタブ = %q", got)
	}
	if got := h.curTab(); got != "a.txt" {
		t.Fatalf("始めのカーソルのあるタブ = %q", got)
	}
	var paths []string
	for _, n := range names {
		paths = append(paths, filepath.Join(dir, n))
	}
	h.keys(":fake.opentabs " + strings.Join(paths, " ") + "<CR>")
	out := h.waitOutputDone("opentabs", 1)
	if strings.Count(out, "err=<nil>") != len(names) {
		t.Fatalf("fake.opentabs = %s", out)
	}
	h.settle()
	if got, want := h.tabNames(0), "a.txt b.txt c.txt d.txt e.txt z.txt"; got != want {
		t.Errorf("タブ = %q, want %q", got, want)
	}
	if got := h.curTab(); got != "b.txt" {
		t.Errorf("カーソルのあるタブ = %q, want b.txt", got)
	}
	h.e.do(func() {
		for _, p := range paths {
			bs := h.e.findPath(p)
			if bs == nil || bs.view.owner != h.clients()[0] || bs.offscreen {
				t.Errorf("%s のバッファ = %s, want client 0 のタブ", filepath.Base(p), h.tabState(bs.viewOrNil()))
			}
		}
		if m := h.cur().state.Mode(); m != command.ModeNormal {
			t.Errorf("mode = %v, want normal", m)
		}
	})
}

// tab で開いても、カーソルのあるタブは替えない。Position を付ければ、開いたタブのバッファのカーソルを動かす。
// 既にタブのファイルは、タブを動かさずにそのバッファを返す。
//
// req: FR-394
func TestEditorOpenTabKeepsCursor(t *testing.T) {
	dir := writeFiles(t, map[string]string{"a.txt": "a\n", "x.txt": "x1\nx2\n", "y.txt": "y\n"})
	h := start(t, Config{WorkDir: dir, Extensions: fakeSpecs(t)}, "a.txt")
	x, y := filepath.Join(dir, "x.txt"), filepath.Join(dir, "y.txt")
	res := h.openp(1, fmt.Sprintf(`{"path":%q,"position":{"line":1,"byte":0},"tab":true}`, x))
	if !strings.Contains(res, "moved=true err=<nil>") {
		t.Fatalf("x.txt の editor/open = %s", res)
	}
	if got := h.tabNames(0); got != "a.txt x.txt" {
		t.Errorf("タブ = %q, want a.txt x.txt", got)
	}
	if got := h.curTab(); got != "a.txt" {
		t.Errorf("カーソルのあるタブ = %q, want a.txt", got)
	}
	var xid string
	h.e.do(func() {
		bs := h.e.findPath(x)
		xid = fmt.Sprintf("buffer=%d ", bs.id)
		if c := bs.view.state.Cursor(); c.Line != 1 {
			t.Errorf("x.txt のカーソル = %+v, want 2 行目", c)
		}
	})
	h.openp(2, fmt.Sprintf(`{"path":%q,"tab":true}`, y))
	if got := h.tabNames(0); got != "a.txt y.txt x.txt" {
		t.Errorf("タブ = %q, want a.txt y.txt x.txt", got)
	}
	// 既にタブの x.txt は、動かさない。
	res = h.openp(3, fmt.Sprintf(`{"path":%q,"tab":true}`, x))
	if !strings.HasPrefix(res, xid) {
		t.Errorf("既にタブの x.txt の editor/open = %s, want %s…", res, xid)
	}
	if got := h.tabNames(0); got != "a.txt y.txt x.txt" {
		t.Errorf("既にタブのファイルを開いた後のタブ = %q, want a.txt y.txt x.txt", got)
	}
	if got := h.curTab(); got != "a.txt" {
		t.Errorf("カーソルのあるタブ = %q, want a.txt", got)
	}
}

// 別の client のタブのファイルを tab で開いても、どちらの client のタブも動かさない。
// tab で足すタブは、focus が true のときと同じく、問い合わせを始めた client のタブにする。
//
// req: FR-394
func TestEditorOpenTabClients(t *testing.T) {
	dir := writeFiles(t, map[string]string{"a.txt": "a\n", "b.txt": "b\n", "n.txt": "n\n"})
	h := start(t, Config{WorkDir: dir, Extensions: fakeSpecs(t)}, "a.txt")
	b := h.attach(ClientInfo{ID: 2, Files: []string{filepath.Join(dir, "b.txt")}})
	h.settle()
	res := h.openp(1, fmt.Sprintf(`{"path":%q,"tab":true}`, filepath.Join(dir, "b.txt")))
	if !strings.Contains(res, "err=<nil>") {
		t.Fatalf("b.txt の editor/open = %s", res)
	}
	if got := h.tabNames(0); got != "a.txt" {
		t.Errorf("A のタブ = %q, want a.txt", got)
	}
	if got := h.tabNames(1); got != "b.txt" {
		t.Errorf("B のタブ = %q, want b.txt", got)
	}
	b.keys(fmt.Sprintf(`:fake.openp {"path":%q,"tab":true}<CR>`, filepath.Join(dir, "n.txt")))
	h.waitOutputDone("openp", 2)
	h.settle()
	if got := h.tabNames(0); got != "a.txt" {
		t.Errorf("B が開いた後の A のタブ = %q, want a.txt", got)
	}
	if got := h.tabNames(1); got != "b.txt n.txt" {
		t.Errorf("B が開いた後の B のタブ = %q, want b.txt n.txt", got)
	}
}

// 画面に出さないバッファ（FR-109）を tab で開くと、同じバッファのままタブにし、保存の後に閉じる扱いを外す。
//
// req: FR-109, FR-394
func TestEditorOpenTabOffscreen(t *testing.T) {
	dir := writeFiles(t, map[string]string{"a.txt": "a\n", "w.txt": "w\n"})
	h := start(t, Config{WorkDir: dir, Extensions: fakeSpecs(t)}, "a.txt")
	w := filepath.Join(dir, "w.txt")
	first := h.openp(1, fmt.Sprintf(`{"path":%q}`, w))
	if got := h.tabNames(0); got != "a.txt" {
		t.Fatalf("tab を付けずに開いた後のタブ = %q, want a.txt", got)
	}
	h.e.do(func() {
		if bs := h.e.findPath(w); bs == nil || !bs.offscreen || bs.view.owner != nil {
			t.Fatalf("w.txt のバッファ = %s, want 画面に出さないバッファ", h.tabState(bs.viewOrNil()))
		}
	})
	second := h.openp(2, fmt.Sprintf(`{"path":%q,"tab":true}`, w))
	if first != second {
		t.Errorf("tab で開いた応答 = %s, want 同じバッファ（%s）", second, first)
	}
	if got := h.tabNames(0); got != "a.txt w.txt" {
		t.Errorf("タブ = %q, want a.txt w.txt", got)
	}
	if got := h.curTab(); got != "a.txt" {
		t.Errorf("カーソルのあるタブ = %q, want a.txt", got)
	}
	h.e.do(func() {
		if bs := h.e.findPath(w); bs == nil || bs.offscreen || bs.view.owner != h.clients()[0] {
			t.Errorf("w.txt のバッファ = %s, want client 0 のふつうのタブ", h.tabState(bs.viewOrNil()))
		}
	})
}

// focus が true のときと peek のときは、tab を読まない。focus は今までどおりタブへ移り、peek はタブを足さない。
//
// req: FR-394
func TestEditorOpenTabIgnored(t *testing.T) {
	dir := writeFiles(t, map[string]string{"a.txt": "a\n", "f.txt": "f\n", "p.txt": "p1\np2\n"})
	h := start(t, Config{WorkDir: dir, Extensions: fakeSpecs(t)}, "a.txt")
	h.openp(1, fmt.Sprintf(`{"path":%q,"position":{"line":0,"byte":0},"peek":true,"tab":true}`, filepath.Join(dir, "p.txt")))
	if got := h.tabNames(0); got != "a.txt" {
		t.Errorf("peek の後のタブ = %q, want a.txt", got)
	}
	h.e.do(func() {
		if h.e.findPath(filepath.Join(dir, "p.txt")) != nil {
			t.Errorf("peek で p.txt を開いた")
		}
	})
	h.keys("<Esc>")
	h.settle()
	h.openp(2, fmt.Sprintf(`{"path":%q,"focus":true,"tab":true}`, filepath.Join(dir, "f.txt")))
	if got := h.tabNames(0); got != "a.txt f.txt" {
		t.Errorf("focus の後のタブ = %q, want a.txt f.txt", got)
	}
	if got := h.curTab(); got != "f.txt" {
		t.Errorf("focus の後のカーソルのあるタブ = %q, want f.txt", got)
	}
}

// command/execute の結果の Open に tab を付けると、editor/open と同じく、カーソルを動かさずにタブを足す。
//
// req: FR-394
func TestCommandOpenTab(t *testing.T) {
	dir := writeFiles(t, map[string]string{"a.txt": "a\n", "r.txt": "r\n"})
	h := start(t, Config{WorkDir: dir, Extensions: fakeSpecs(t)}, "a.txt")
	h.keys(":fake.opentab " + filepath.Join(dir, "r.txt") + "<CR>")
	h.settle()
	h.eventually("r.txt のタブ", func() bool { return h.e.findPath(filepath.Join(dir, "r.txt")) != nil })
	if got := h.tabNames(0); got != "a.txt r.txt" {
		t.Errorf("タブ = %q, want a.txt r.txt", got)
	}
	if got := h.curTab(); got != "a.txt" {
		t.Errorf("カーソルのあるタブ = %q, want a.txt", got)
	}
}
