package editor

import (
	"fmt"
	"path/filepath"
	"slices"
	"testing"

	"github.com/piplupflipper/vi-imitation/internal/command"
	"github.com/piplupflipper/vi-imitation/internal/input"
)

// addTestView は、Editor を起動せずに作ったバッファ bs に、bs.buf を編集する表示を足して返す。
func addTestView(bs *bufferState) *bufView {
	bs.view = &bufView{
		bufferState: bs,
		state:       command.New(bs.buf, input.NewParser(input.DefaultKeymap(Operations())), commandOperations()),
	}
	return bs.view
}

// viewErrors は、バッファと表示の対応の誤りを返す。無ければ空を返す。イベントループの goroutine で呼ぶ。
//
//   - 表示は、そのバッファを指し、繋いでいる client のもので、置き場所がある
//   - client のタブの並びの表示は、その client のもので、place が atTab である。ほかの表示は atTab でない（部品のバッファを番号で指して
//     タブにしたものも、並びにあるので atTab である）
//   - 部品のバッファには、必ず表示がある
func (e *Editor) viewErrors() (errs []string) {
	bad := func(bs *bufferState, format string, args ...any) {
		errs = append(errs, fmt.Sprintf("バッファ %d %q: ", bs.id, bs.nameFrom(""))+fmt.Sprintf(format, args...))
	}
	for _, bs := range e.bufs {
		v := bs.view
		switch {
		case v == nil && bs.role.forPart():
			bad(bs, "部品のバッファに表示が無い")
		case v == nil:
		case v.bufferState != bs || v.state == nil || v.state.Buffer() != bs.buf:
			bad(bs, "表示が別のバッファを指す")
		case !slices.Contains(e.clients, v.client):
			bad(bs, "表示の client を外してある")
		case slices.Contains(v.client.tabs, v) != (v.place == atTab):
			bad(bs, "タブの並びにある=%v、place=%d", slices.Contains(v.client.tabs, v), v.place)
		case v.place == atNowhere, bs.offscreen:
			bad(bs, "表示があるのに、place=%d、offscreen=%v", v.place, bs.offscreen)
		}
	}
	for _, c := range e.clients {
		for _, v := range c.tabs {
			if v.client != c || v.view != v {
				bad(v.bufferState, "client %d のタブの表示の対応が違う", c.info.ID)
			}
		}
	}
	return errs
}

// 表示は、タブと部品にだけあり、名前の無い空のバッファを使い回しても替わらない。閉じると無くなる。
func TestBufferViews(t *testing.T) {
	dir := writeFiles(t, map[string]string{"a.txt": "a\n", "b.txt": "b\n", "c.txt": "c\n"})
	h := start(t, Config{WorkDir: dir, CheckInterval: -1, Extensions: fakeSpecs(t)})
	check := func(when string) {
		t.Helper()
		h.settle()
		h.e.do(func() {
			for _, err := range h.e.viewErrors() {
				t.Errorf("%s: %s", when, err)
			}
		})
	}
	check("起動")
	var first *bufView
	h.e.do(func() { first = h.cur() })
	h.keys(":e " + filepath.Join(dir, "a.txt") + "<CR>")
	check("空のバッファの使い回し")
	h.e.do(func() {
		if h.cur() != first {
			t.Error("空のバッファを使い回して、表示が替わった")
		}
		if bs, err := h.e.openFile("c.txt", false); err != nil || bs.view != nil {
			t.Errorf("focus の無い openFile: 表示 = %v, %v", bs.view != nil, err)
		}
	})
	h.keys(":e b.txt<CR>")
	check("2 つ目のファイル")
	h.keys(":popup<CR>")
	check("縮めたタブ")
	h.keys("<Esc>:fake.popup list<CR>")
	h.eventually("ポップアップ", func() bool { return h.e.float != nil && h.e.float.focused && h.e.float.kind == floatList })
	check("ポップアップ")
	var closed *bufView
	h.e.do(func() { closed = h.e.float.bs })
	h.keys("<Esc>:b c.txt<CR>")
	check("表示の無いバッファへの移動")
	h.keys(":bd<CR>")
	check("閉じた後")
	h.e.do(func() {
		if closed.view != nil || closed.place != atNowhere {
			t.Errorf("閉じた部品の表示が残る: %v, place=%d", closed.view != nil, closed.place)
		}
	})
}
