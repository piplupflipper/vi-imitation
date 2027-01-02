package editor

import (
	"path/filepath"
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

// どのバッファも、自分を指す表示を 1 つ持ち、名前の無い空のバッファを使い回しても、閉じても、表示は替わらない。
// 表示どうしの比較とバッファどうしの比較が同じ結果になることは、この対応による（bufView の doc）。
func TestEveryBufferHasItsView(t *testing.T) {
	dir := writeFiles(t, map[string]string{"a.txt": "a\n", "b.txt": "b\n"})
	h := start(t, Config{WorkDir: dir, CheckInterval: -1, Extensions: fakeSpecs(t)})
	views := map[*bufferState]*bufView{}
	check := func(when string) {
		t.Helper()
		h.e.do(func() {
			for _, bs := range h.e.bufs {
				v := bs.view
				if v == nil || v.bufferState != bs || v.state == nil {
					t.Errorf("%s: バッファ %d の表示 = %+v", when, bs.id, v)
				}
				if old := views[bs]; old != nil && old != v {
					t.Errorf("%s: バッファ %d の表示が替わった", when, bs.id)
				}
				views[bs] = v
			}
		})
	}
	check("起動")
	h.keys(":e " + filepath.Join(dir, "a.txt") + "<CR>")
	h.settle()
	check("空のバッファの使い回し")
	h.keys(":e b.txt<CR>")
	h.settle()
	check("2 つ目のファイル")
	h.keys(":fake.popup text<CR>")
	h.eventually("ポップアップ", func() bool { return h.e.float != nil })
	check("ポップアップ")
	h.keys("<Esc>:bd<CR>")
	h.settle()
	check("閉じた後")
	if len(views) < 3 {
		t.Errorf("確かめたバッファ = %d、ポップアップのバッファを含まない", len(views))
	}
}
