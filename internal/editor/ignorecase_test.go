package editor

import (
	"strings"
	"testing"

	"github.com/piplupflipper/vi-imitation/internal/option"
	"github.com/piplupflipper/vi-imitation/internal/ui"
)

// startIgnoreCase は、90 行の a.txt を、20 列 12 行の端末（表示領域は 9 行）で開いてエディタを起動する。
// 1 行目（0 から数える）は foo、2 行目は Foo、45 行目は FOO、85 行目は Foo で、ほかの行には一致が無い。
// 一致の色、件数、スクロールバーの検索の印を出し、search.ignoreCase と search.smartCase を真にする。
func startIgnoreCase(t *testing.T) *harness {
	t.Helper()
	lines := make([]string, 90)
	for i := range lines {
		lines[i] = "line"
	}
	lines[1], lines[2], lines[45], lines[85] = "foo", "Foo", "FOO", "Foo"
	yes := option.BoolValue(true)
	term := newFakeTerm()
	term.w, term.h = 20, 12
	h := startTerm(t, term, Config{
		WorkDir: writeFiles(t, map[string]string{"a.txt": strings.Join(lines, "\n") + "\n"}),
		Options: scrollbarOpts(map[string]option.Value{
			option.SearchIgnoreCase: yes, option.SearchSmartCase: yes, option.SearchHighlight: yes, option.SearchShowCount: yes,
			option.ScrollbarMarks: option.StringValue("search"),
		}),
		Colors: map[string]ui.Attr{ui.StyleSearch: srchAttr, ui.StyleIncSearch: incAttr},
	}, "a.txt")
	h.settle()
	return h
}

// 一致の色、一致の件数、スクロールバーの印は、同じ判定で一致を決める。設定か、* が決めたパターンかが変わったら、
// 覚えていた結果を使わずにどれも作り直す。色と印は、:set の直後の描画でそろって変わる。
//
// req: FR-475, FR-476
func TestIgnoreCaseShown(t *testing.T) {
	h := startIgnoreCase(t)
	// 色は表示領域の 1 行目と 2 行目（画面の 2 行目と 3 行目）で見る。右端の列は、10 行を 1 セルにまとめたものである。
	check := func(keys, colors, column, count string) {
		t.Helper()
		h.keys(keys)
		h.settle()
		h.eventually(keys+" の色", func() bool {
			return searchMarks(h.term, 2, srchAttr)+"|"+searchMarks(h.term, 3, srchAttr) == colors
		})
		waitColumn(h, h.term, column)
		if count != "" {
			h.eventually(keys+" の件数", func() bool { return strings.HasSuffix(h.screenRow(11), count) })
		}
	}
	check("/foo<CR>", "^^^|^^^", "=...=...=", "[1/4]")
	check(":set noignorecase<CR>", "^^^|", "=........", "")
	check("n", "^^^|", "=........", "W [1/1]")
	check(":set ignorecase<CR>", "^^^|^^^", "=...=...=", "")
	check("n", "^^^|^^^", "=...=...=", "[2/4]")
	check(`gg/\bFoo\b<CR>`, "|^^^", "=.......=", "[1/2]")
	// 同じ文字列のパターンでも、* が決めたものは smartCase を見ない。
	check("*", "^^^|^^^", "=...=...=", "[2/4]")
	check(":set nosmartcase<CR>gg/Foo<CR>", "^^^|^^^", "=...=...=", "[1/4]")
	check(":set smartcase<CR>", "|^^^", "=.......=", "")
}

// 打っている間の一致と色も同じ判定で決まり、大文字を打ち足した時点で一致が狭まる。
//
// req: FR-475
func TestIgnoreCaseIncSearch(t *testing.T) {
	h := startIgnoreCase(t)
	rows := func(a ui.Attr) string { return searchMarks(h.term, 2, a) + "|" + searchMarks(h.term, 3, a) }
	h.keys("/f")
	h.eventually("/f", func() bool { return rows(incAttr) == "^|" && rows(srchAttr) == "|^" })
	h.keys("<BS>F")
	h.eventually("/F", func() bool { return rows(incAttr) == "|^" && rows(srchAttr) == "|" })
	h.keys("oo<CR>")
	h.settle()
	h.eventually("/Foo<CR>", func() bool { return rows(srchAttr) == "|^^^" && h.e.cur.state.Cursor().String() == "2:0" })
}

// * が決めたパターンの扱いは、別の client と、別のタブのバッファにも引き継ぐ。
//
// req: FR-476
func TestIgnoreCaseAcrossClients(t *testing.T) {
	h := startIgnoreCase(t)
	peer := h.attach(ClientInfo{ID: 2, Pane: "%9"})
	peer.keys("iline<CR>foo<CR>Foo<Esc>gg")
	h.keys("jj*")
	h.settle()
	h.eventually("別の client の画面の色", func() bool {
		return searchMarks(peer.term.fakeTerm, 2, srchAttr)+"|"+searchMarks(peer.term.fakeTerm, 3, srchAttr) == "^^^|^^^"
	})
	peer.keys("n")
	h.settle()
	h.eventually("別の client の n", func() bool { return h.e.cur.state.Cursor().String() == "1:0" })
	peer.keys(":tab.new<CR>iline<CR>foo<CR>Foo<Esc>ggn")
	h.settle()
	h.eventually("別のタブの n", func() bool { return h.e.cur.state.Cursor().String() == "1:0" })
}
