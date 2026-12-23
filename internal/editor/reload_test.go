package editor

import (
	"bytes"
	"fmt"
	"math/rand/v2"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/internal/buffer"
)

// fileBytes は、バッファ b を、末尾の改行を補わずに書き出したときの中身を返す。
func fileBytes(t *testing.T, b *buffer.Buffer) string {
	t.Helper()
	fix := b.FixEndOfLine()
	b.SetFixEndOfLine(false)
	defer b.SetFixEndOfLine(fix)
	var w bytes.Buffer
	if _, err := b.WriteTo(&w); err != nil {
		t.Fatal(err)
	}
	return w.String()
}

// randomRewrites は、ファイルの中身と、それを外から書き換えた中身の組を n 個、無作為に作って f に渡す。
func randomRewrites(n int, f func(old, next string)) {
	r := rand.New(rand.NewPCG(808, 1)) //nolint:gosec // 再現できる乱数でよい
	pool := []string{"", "", "}", "}", "a", "b", "全角の行", "全角", "x\r", "\r", "\xff\xfe", "\xe3\x81", "\tif {", "  ", "同じ行", "同じ行"}
	line := func() string {
		if r.IntN(4) == 0 {
			return fmt.Sprintf("u%d", r.IntN(1000))
		}
		return pool[r.IntN(len(pool))]
	}
	randomLines := func(k int) []string {
		out := make([]string, k)
		for i := range out {
			out[i] = line()
		}
		return out
	}
	file := func(lines []string) string {
		s := strings.Join(lines, "\n")
		if r.IntN(3) > 0 && len(lines) > 0 {
			s += "\n"
		}
		return s
	}
	for range n {
		old := randomLines(r.IntN(40))
		next := slices.Clone(old)
		switch r.IntN(8) {
		case 0: // 全体の置き換え
			next = randomLines(r.IntN(40))
		case 1: // 行の並べ替え
			r.Shuffle(len(next), func(i, j int) { next[i], next[j] = next[j], next[i] })
		case 2: // 先頭と末尾の変更
			next = append(randomLines(r.IntN(3)), next...)
			next = append(next, randomLines(r.IntN(3))...)
		case 3: // 空にする
			next = nil
		case 4: // CRLF にする
			for i := range next {
				next[i] += "\r"
			}
		default: // 離れた所の追加、削除、変更
			for range 1 + r.IntN(6) {
				at := r.IntN(len(next) + 1)
				end := min(at+r.IntN(4), len(next))
				next = slices.Replace(next, at, end, randomLines(r.IntN(4))...)
			}
		}
		f(file(old), file(next))
	}
}

// 無作為な書き換えで、塊ごとの編集（reloadHunks）は 1 つの編集（reloadEdits）と同じテキストにし、ファイルの中身と一致する。
// u と <C-r> に当たるアンドゥとリドゥ 1 回で、末尾の改行も含めて前後の中身に戻る。
//
// req: FR-07, FR-08
func TestReloadHunksRandom(t *testing.T) {
	split := 0
	randomRewrites(20000, func(old, next string) {
		b, single, want := buffer.New(old), buffer.New(old), buffer.New(next)
		eds := reloadHunks(b, want)
		if len(eds) > 1 {
			split++
		}
		if _, err := single.ApplyReload(buffer.Transaction{Edits: reloadEdits(single, want)}, want.HasTrailingNewline()); err != nil {
			t.Fatalf("%q → %q: 1 つの編集: %v", old, next, err)
		}
		oldText := b.Text()
		ch, err := b.ApplyReload(buffer.Transaction{Edits: eds}, want.HasTrailingNewline())
		if err != nil {
			t.Fatalf("%q → %q: %v（%v）", old, next, err, eds)
		}
		if b.Text() != want.Text() || b.Text() != single.Text() || b.HasTrailingNewline() != want.HasTrailingNewline() {
			t.Fatalf("%q → %q: text = %q（%v）", old, next, b.Text(), eds)
		}
		if ch.Before == ch.After {
			return
		}
		if _, ok := b.Undo(); !ok || b.Text() != oldText || b.CanUndo() || b.HasTrailingNewline() != buffer.New(old).HasTrailingNewline() {
			t.Fatalf("%q → %q: アンドゥの後 = %q（%v）", old, next, b.Text(), eds)
		}
		if _, ok := b.Redo(); !ok || b.Text() != want.Text() || b.HasTrailingNewline() != want.HasTrailingNewline() {
			t.Fatalf("%q → %q: リドゥの後 = %q（%v）", old, next, b.Text(), eds)
		}
	})
	if split < 5000 {
		t.Errorf("塊が 2 つ以上の組が %d 個しか無い", split)
	}
}

// 無作為な書き換えを :e! で読み直すと、画面のバッファも拡張機能の複製もファイルの中身と一致し、u と <C-r> で前後の中身に戻る。
//
// req: FR-07, FR-08, FR-16
func TestReloadRandomOnEditor(t *testing.T) {
	dir := writeFiles(t, map[string]string{"a.txt": "start\n"})
	path := filepath.Join(dir, "a.txt")
	h := start(t, Config{WorkDir: dir, Extensions: fakeSpecs(t)}, "a.txt")
	// copied は、拡張機能の複製がバッファと同じになるのを待つ。不正な UTF-8 のバッファは拡張機能へ送らない。
	copied := func(what string) {
		t.Helper()
		var skip bool
		h.e.do(func() { skip = h.e.withheldBuffer(h.e.cur.id) })
		if skip {
			return
		}
		h.keys(`\d`)
		h.eventually(what+"の後の拡張機能の複製", func() bool {
			return h.e.message.Text == fmt.Sprintf("v%d:%q", h.e.cur.buf.Version(), h.e.cur.buf.Text())
		})
	}
	check := func(what, want string) {
		t.Helper()
		h.settle()
		h.e.do(func() {
			if got := fileBytes(t, h.e.cur.buf); got != want {
				t.Fatalf("%s: %q, want %q", what, got, want)
			}
		})
		copied(what)
	}
	randomRewrites(60, func(old, next string) {
		writeExternal(t, path, old)
		h.keys(":e!<CR>")
		check(":e!", old)
		writeExternal(t, path, next)
		h.keys(":e!<CR>")
		check(":e!", next)
		h.e.do(func() {
			if h.e.cur.buf.Modified() {
				t.Error("読み直した後に未保存の印が付いた")
			}
		})
		if buffer.New(old).Text() == buffer.New(next).Text() {
			return
		}
		// アンドゥとリドゥは、行の無いバッファの記録も位置ごとに戻す。
		h.keys("u")
		check("u", old)
		h.keys("<C-r>")
		check("<C-r>", next)
	})
}

// 編集の数の上限と、差分を計算する行の数の上限を超えると、1 つの編集に戻す。足すだけの変更（ログの追記）は、大きいファイルでも 1 つの編集である。
func TestReloadHunksLimits(t *testing.T) {
	numbered := func(n int) []string {
		out := make([]string, n)
		for i := range out {
			out[i] = fmt.Sprint(i)
		}
		return out
	}
	// alter は、lines の先頭から 1 行おきに k 行を変える。
	alter := func(lines []string, k int) []string {
		out := slices.Clone(lines)
		for i := range k {
			out[i*2] = "x"
		}
		return out
	}
	ends := func(lines []string) []string {
		out := slices.Clone(lines)
		out[0], out[len(out)-1] = "first", "last"
		return out
	}
	small, limit := numbered(3*maxReloadHunks), numbered(maxReloadDiffLines/2)
	over := append(slices.Clone(limit), "over")
	for _, tc := range []struct {
		name      string
		cur, next []string
		want      int
	}{
		{"塊の数が上限", small, alter(small, maxReloadHunks), maxReloadHunks},
		{"塊の数が上限を超える", small, alter(small, maxReloadHunks+1), 1},
		{"行の数が上限", limit, ends(limit), 2},
		{"行の数が上限を超える", over, ends(over), 1},
		{"追記", over, append(slices.Clone(over), "new"), 1},
	} {
		cur, next := buffer.New(strings.Join(tc.cur, "\n")), buffer.New(strings.Join(tc.next, "\n"))
		eds := reloadHunks(cur, next)
		if len(eds) != tc.want {
			t.Errorf("%s: 編集が %d 個, want %d", tc.name, len(eds), tc.want)
		}
		if _, err := cur.ApplyReload(buffer.Transaction{Edits: eds}, next.HasTrailingNewline()); err != nil || cur.Text() != next.Text() {
			t.Errorf("%s: 読み直しの後のテキストが違う（%v）", tc.name, err)
		}
	}
}

// 離れた 2 か所が外で変わったファイルを読み直しても、間の変わっていない閉じた範囲は閉じたまま残る。
// 変わっていない範囲の前後に関数を足しても、範囲は足した行まで広がらない。
//
// req: FR-464
func TestReloadKeepsUnchangedFolds(t *testing.T) {
	const funcs = "import a\n\n@dec\nf {\n1\n}\n\n@dec\ng {\n2\n}\n\n@dec\nh {\n3\n}\nend\n"
	for _, tc := range []struct{ name, next, before, after string }{
		{
			"import を足し、末尾の行を変える", "import a\nimport b\n\n@dec\nf {\n1\n}\n\n@dec\ng {\n2\n}\n\n@dec\nh {\n3\n}\nEND\n",
			"....#--..#--..#--.", "....#--..#--..#--.",
		},
		{
			"間の関数の本体も変える", "import b\n\n@dec\nf {\n1\n}\n\n@dec\ng {\n9\n}\n\n@dec\nh {\n3\n}\nEND\n",
			"...#--..#--..#--.", "...#--..#--..#--.",
		},
		{
			"間に関数を足す", "import b\n\n@dec\nf {\n1\n}\n\n@dec\nnew {\n9\n}\n\n@dec\ng {\n2\n}\n\n@dec\nh {\n3\n}\nEND\n",
			"...#--.......#--..#--.", "...#--.......#--..#--.",
		},
		{
			"間の関数を消す", "import b\n\n@dec\nf {\n1\n}\n\n@dec\nh {\n3\n}\nEND\n",
			"...#--..#--.", "...#--..#--.",
		},
	} {
		// decorated は、範囲を "@dec" の行から始める（Python のデコレーターの付いた関数）。
		for _, decorated := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/%v", tc.name, decorated), func(t *testing.T) {
				mask := func(s string) string {
					if decorated {
						return strings.ReplaceAll(s, ".#--", "#---")
					}
					return s
				}
				h := mouseStart(t, Config{CheckInterval: 10 * time.Millisecond}, map[string]string{"a.txt": funcs}, "a.txt")
				list := func() {
					h.settle()
					h.e.do(func() {
						b := h.e.cur.buf
						var rs []ext.FoldRange
						for l := range b.LineCount() {
							if !strings.HasSuffix(b.Line(l), "{") {
								continue
							}
							r := ext.FoldRange{StartLine: l, EndLine: l + 3}
							if decorated {
								r.StartLine--
							}
							rs = append(rs, r)
						}
						h.e.setFolds("x", ext.FoldSetParams{Buffer: h.e.cur.id, Version: ext.Version(b.Version()), Folds: rs})
					})
				}
				list()
				h.keys("4Gzc9Gzc14GzcG")
				h.checkFold("閉じた後", mask("...#--..#--..#--."))
				var path string
				h.e.do(func() { path = h.e.cur.path })
				writeExternal(t, path, tc.next)
				h.eventually("自動の読み直し", func() bool { return h.e.cur.buf.Text()+"\n" == tc.next })
				h.checkFold("一覧が届く前", mask(tc.before))
				list()
				h.checkFold("一覧が届いた後", mask(tc.after))
			})
		}
	}
}

// 離れた 2 か所が変わった読み直しで、間の行の印、診断、ジャンプリストの項目は、その行に付いて動く。カーソルは行の番号を保つ。
// u は、読み直す前のテキストに 1 回で戻る。
//
// req: FR-07, FR-08
func TestReloadMovesDisplayDataWithLines(t *testing.T) {
	dir := writeFiles(t, map[string]string{"a.txt": "l0\nl1\nl2\nl3\nl4\nl5\n"})
	h := start(t, Config{WorkDir: dir}, "a.txt")
	h.keys("3G4G")
	h.settle()
	h.e.do(func() {
		h.e.cur.signs["x"] = []ext.Sign{{Line: 2}}
		h.e.cur.diagnostics["x"] = []ext.Diagnostic{{Range: ext.Range{Start: ext.Position{Line: 3}, End: ext.Position{Line: 3, Byte: 2}}}}
	})
	writeExternal(t, filepath.Join(dir, "a.txt"), "new\nl0\nl1\nl2\nl3\nl4\nL5")
	h.keys(":e!<CR>")
	h.settle()
	h.e.do(func() {
		bs := h.e.cur
		if got := bs.signs["x"][0].Line; got != 3 {
			t.Errorf("印の行 = %d, want 3", got)
		}
		if got := bs.diagnostics["x"][0].Range; got.Start.Line != 4 || got.End != (ext.Position{Line: 4, Byte: 2}) {
			t.Errorf("診断 = %+v", got)
		}
		if got := bs.state.Cursor(); got != (buffer.Position{Line: 3}) {
			t.Errorf("カーソル = %+v", got)
		}
		if !slices.ContainsFunc(h.e.jumps, func(j jumpEntry) bool { return j.pos.Line == 3 }) {
			t.Errorf("ジャンプリスト = %+v", h.e.jumps)
		}
		if bs.buf.Modified() {
			t.Error("未保存の印が付いた")
		}
	})
	h.keys("u")
	h.settle()
	if got := h.text(); got != "l0\nl1\nl2\nl3\nl4\nl5" {
		t.Errorf("u: text = %q", got)
	}
	h.e.do(func() {
		if got := h.e.cur.signs["x"][0].Line; got != 2 {
			t.Errorf("u の後の印の行 = %d, want 2", got)
		}
	})
}
