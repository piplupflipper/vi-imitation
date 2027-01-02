package editor

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/internal/buffer"
	"github.com/piplupflipper/vi-imitation/internal/command"
	"github.com/piplupflipper/vi-imitation/internal/exthost"
	"github.com/piplupflipper/vi-imitation/internal/option"
)

// 表示の無いバッファ（bufview.go の doc）を確かめる。

// viewlessKinds は、表示の無いバッファの種類である。どれも、本文は b1、b2、b3 の 3 行から始め、2 行目の先頭に X を足して未保存にする。
var viewlessKinds = []struct {
	name string
	file bool // ファイル b.txt のバッファか
	make func(h *harness, dir string)
}{
	{"接続が切れた client のもの", true, func(h *harness, dir string) {
		b := h.attach(ClientInfo{ID: 2, WorkDir: dir, Files: []string{filepath.Join(dir, "b.txt")}})
		b.keys("jiX")
		h.settle()
		b.term.closeInput()
		h.eventually("client 2 を外す", func() bool { return len(h.clients()) == 1 })
		h.keys("<Esc>") // 残したことの知らせを消す
	}},
	{"画面に出さないもの", true, func(h *harness, dir string) {
		h.e.do(func() {
			bs, err := h.e.openFile(filepath.Join(dir, "b.txt"), false)
			if err != nil {
				h.t.Error(err)
				return
			}
			bs.offscreen = true
			bs.setCursor(buffer.Position{Line: 1})
			h.insertExternal(bs, buffer.Position{Line: 1}, "X")
		})
	}},
	{"buffer/create で作ったもの", false, func(h *harness, _ string) {
		h.e.do(func() {
			bs := h.e.newBuffer(buffer.New("b1\nb2\nb3\n"), "", "")
			bs.title, bs.creator = "made", "fake"
			bs.setCursor(buffer.Position{Line: 1})
			h.insertExternal(bs, buffer.Position{Line: 1}, "X")
		})
	}},
}

// insertExternal は、拡張機能の buffer/edit と同じ経路で、バッファ bs の at に text を入れる。イベントループの goroutine で呼ぶ。
func (h *harness) insertExternal(bs *bufferState, at buffer.Position, text string) {
	tx := buffer.Transaction{BaseVersion: bs.buf.Version(), Edits: []buffer.Edit{{Range: buffer.Range{Start: at, End: at}, Text: text}}}
	if _, err := h.e.applyExternal(bs, tx); err != nil {
		h.t.Errorf("バッファ %d の編集: %v", bs.id, err)
	}
}

// eachViewless は、表示の無いバッファの種類ごとに、未保存の a.txt をカーソルのあるタブにした client 1 と、表示の無いバッファ bs を用意して f を呼ぶ。
func eachViewless(t *testing.T, f func(t *testing.T, h *harness, dir string, bs *bufferState, file bool)) {
	for _, k := range viewlessKinds {
		t.Run(k.name, func(t *testing.T) {
			dir := writeFiles(t, map[string]string{"a.txt": "a\n", "b.txt": "b1\nb2\nb3\n"})
			h := start(t, Config{WorkDir: dir, CheckInterval: -1, Extensions: fakeSpecs(t)}, "a.txt")
			h.runFake() // buffer/open と buffer/close を、初めから記録させる
			h.keys("<Esc>iA<Esc>")
			h.settle()
			k.make(h, dir)
			h.settle()
			var bs *bufferState
			h.e.do(func() {
				bs = h.e.bufs[len(h.e.bufs)-1]
				if len(h.e.bufs) != 2 || bs.view != nil || !bs.buf.Modified() || bs.buf.Text() != "b1\nXb2\nb3" {
					t.Fatalf("用意したバッファ: 全部で %d 個、表示=%v、本文=%q", len(h.e.bufs), bs.view != nil, bs.buf.Text())
				}
			})
			f(t, h, dir, bs, k.file)
			h.e.do(func() {
				for _, err := range h.e.viewErrors() {
					t.Error(err)
				}
				if a := h.e.findPath(filepath.Join(dir, "a.txt")); a == nil || a.buf.Text() != "Aa" {
					t.Error("カーソルのあるバッファ a.txt を、閉じたか変えた")
				}
			})
		})
	}
}

// 表示の無いバッファを番号か名前で指した :bd は、指したバッファだけを対象にする。カーソルのあるバッファを、変更ごと閉じない。
//
// req: FR-08, FR-64
func TestViewlessDelete(t *testing.T) {
	eachViewless(t, func(t *testing.T, h *harness, _ string, bs *bufferState, _ bool) {
		h.keys(fmt.Sprintf(":bd %d<CR>", bs.id))
		h.settle()
		if got := h.message(); !strings.HasPrefix(got, fmt.Sprintf("E89: バッファ %d ", bs.id)) {
			t.Errorf(":bd の message = %q, want E89", got)
		}
		h.e.do(func() {
			if !slices.Contains(h.e.bufs, bs) {
				t.Error(":bd が、未保存の変更のあるバッファを閉じた")
			}
		})
		h.keys(fmt.Sprintf(":bd! %d<CR>", bs.id))
		h.settle()
		h.e.do(func() {
			if slices.Contains(h.e.bufs, bs) || len(h.clients()[0].tabs) != 1 {
				t.Errorf(":bd! の後: 指したバッファが残る=%v、タブ %d 個", slices.Contains(h.e.bufs, bs), len(h.clients()[0].tabs))
			}
		})
	})
}

// 表示の無いバッファを :b で開くと、最後のカーソルに置いて新しいタブにする。続く編集、:w、拡張機能の保存は、そのバッファに働き、
// 保存しても閉じない。拡張機能へは、buffer/open を送り直さない。
//
// req: FR-08, FR-109, FR-113
func TestViewlessGo(t *testing.T) {
	eachViewless(t, func(t *testing.T, h *harness, dir string, bs *bufferState, file bool) {
		h.keys(fmt.Sprintf(":b %d<CR>", bs.id))
		h.settle()
		h.e.do(func() {
			if h.cur().bufferState != bs || bs.tabOwner() != h.clients()[0] || bs.offscreen {
				t.Errorf(":b の後: カーソルのあるバッファ=%d、タブである=%v、offscreen=%v", h.cur().id, bs.inTab(), bs.offscreen)
			}
			if c := h.cur().state.Cursor(); c.Line != 1 || h.cur().state.Mode() != command.ModeNormal {
				t.Errorf(":b の後のカーソル = %+v、モード = %v", c, h.cur().state.Mode())
			}
		})
		h.keys("IY<Esc>:w<CR>")
		h.settle()
		h.e.do(func() {
			if got := bs.buf.Text(); got != "b1\nYXb2\nb3" || !slices.Contains(h.e.bufs, bs) {
				t.Errorf("編集と :w の後の本文 = %q、開いている=%v", got, slices.Contains(h.e.bufs, bs))
			}
		})
		if got, err := os.ReadFile(filepath.Join(dir, "b.txt")); file && (err != nil || string(got) != "b1\nYXb2\nb3\n") {
			t.Errorf("b.txt = %q, %v", got, err)
		}
		h.keys(":fake.bufs<CR>")
		h.eventually("fake.bufs", func() bool { return strings.HasPrefix(h.messageInLoop().Text, "bufs:") })
		if got := h.message(); strings.Count(got, fmt.Sprintf("open %d ", bs.id)) != 1 || strings.Contains(got, fmt.Sprintf("close %d", bs.id)) {
			t.Errorf("バッファ %d の buffer/open と buffer/close の記録 = %q, want open が 1 回だけ", bs.id, got)
		}
	})
}

// 表示の無いファイルのバッファを :e で開くと、ディスクから読み直さずに、そのバッファをタブにする。:wa は、表示の無いバッファも書き出す。
//
// req: FR-08
func TestViewlessEditAndWriteAll(t *testing.T) {
	eachViewless(t, func(t *testing.T, h *harness, dir string, bs *bufferState, file bool) {
		h.keys(":wa<CR>")
		h.settle()
		got, err := os.ReadFile(filepath.Join(dir, "b.txt"))
		if !file {
			if m := h.message(); !strings.HasPrefix(m, "E141") || string(got) != "b1\nb2\nb3\n" {
				t.Errorf("名前の無いバッファの :wa: message = %q、b.txt = %q", m, got)
			}
			return
		}
		h.e.do(func() {
			if string(got) != "b1\nXb2\nb3\n" || err != nil || bs.buf.Modified() || bs.view != nil {
				t.Errorf(":wa の後: b.txt = %q, %v、未保存=%v、表示=%v", got, err, bs.buf.Modified(), bs.view != nil)
			}
			h.insertExternal(bs, buffer.Position{}, "Z")
		})
		h.keys(":e b.txt<CR>")
		h.settle()
		h.e.do(func() {
			if h.cur().bufferState != bs || bs.buf.Text() != "Zb1\nXb2\nb3" {
				t.Errorf(":e の後: カーソルのあるバッファ=%d、本文=%q", h.cur().id, bs.buf.Text())
			}
		})
	})
}

// 表示の無いバッファへの拡張機能の編集は、最後のカーソルをずらす。拡張機能の保存は、指したバッファを書き出し、画面に出さないバッファだけを閉じる。
//
// req: FR-15, FR-109
func TestViewlessExternal(t *testing.T) {
	eachViewless(t, func(t *testing.T, h *harness, dir string, bs *bufferState, file bool) {
		h.e.do(func() {
			before := bs.cursor()
			h.insertExternal(bs, buffer.Position{}, "n1\nn2\n")
			if got := bs.cursor(); got.Line != before.Line+2 || got.Byte != before.Byte {
				t.Errorf("2 行足した後のカーソル = %+v, want %+v の 2 行下", got, before)
			}
			// カーソルの行を消すと、残った行の中に丸める。
			end := buffer.Position{Line: bs.buf.LineCount() - 1, Byte: 2}
			tx := buffer.Transaction{BaseVersion: bs.buf.Version(), Edits: []buffer.Edit{{Range: buffer.Range{Start: buffer.Position{Line: 1}, End: end}}}}
			if _, err := h.e.applyExternal(bs, tx); err != nil {
				t.Error(err)
			}
			if got := bs.cursor(); got != (buffer.Position{Line: 1}) || bs.buf.Text() != "n1\n" {
				t.Errorf("消した後のカーソル = %+v、本文 = %q", got, bs.buf.Text())
			}
		})
		if !file {
			return
		}
		offscreen := false
		h.e.do(func() { offscreen = bs.offscreen })
		h.keys(":fake.write " + filepath.Join(dir, "b.txt") + "<CR>")
		if out := h.waitWrite(); !strings.Contains(out, "errs=[]") {
			t.Fatalf("fake.write = %s", out)
		}
		h.settle()
		if got, err := os.ReadFile(filepath.Join(dir, "b.txt")); err != nil || string(got) != "written b.txt\n" {
			t.Errorf("b.txt = %q, %v", got, err)
		}
		h.e.do(func() {
			if open := slices.Contains(h.e.bufs, bs); open == offscreen || bs.inTab() {
				t.Errorf("保存の後: 開いている=%v、タブである=%v、画面に出さないバッファだった=%v", open, bs.inTab(), offscreen)
			}
		})
	})
}

// 外で変わったファイルの、表示の無いバッファは、行の番号を保って読み直す。表示の無いバッファは、閉じてもカーソルの位置を残す。
//
// req: FR-08, FR-166
func TestViewlessReload(t *testing.T) {
	dir := writeFiles(t, map[string]string{"a.txt": "a\n", "b.txt": "b1\nb2\nb3\n"})
	cfg := persistConfig(dir, t.TempDir(), false, true)
	cfg.CheckInterval = -1
	h := start(t, cfg, "a.txt")
	path := filepath.Join(dir, "b.txt")
	var bs *bufferState
	h.e.do(func() {
		var err error
		if bs, err = h.e.openFile(path, false); err != nil {
			t.Fatal(err)
		}
		bs.setCursor(buffer.Position{Line: 2, Byte: 9})
		if got := bs.cursor(); got != (buffer.Position{Line: 2, Byte: 1}) {
			t.Errorf("行の長さを超える位置 = %+v, want 最後の文字", got)
		}
	})
	if err := os.WriteFile(path, []byte("new\nb1\nb2\nb3\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	h.keys(":checktime<CR>")
	h.eventually("読み直し", func() bool { return bs.buf.Text() == "new\nb1\nb2\nb3" })
	h.e.do(func() {
		if got := bs.cursor(); got != (buffer.Position{Line: 2, Byte: 1}) || bs.view != nil {
			t.Errorf("読み直した後のカーソル = %+v、表示=%v", got, bs.view != nil)
		}
	})
	h.keys(fmt.Sprintf(":bd %d<CR>:e b.txt<CR>", bs.id))
	h.settle()
	h.e.do(func() {
		if got := h.cur().state.Cursor(); h.cur().path != path || h.cur().bufferState == bs || got != (buffer.Position{Line: 2, Byte: 1}) {
			t.Errorf("開き直した後: %s %+v", filepath.Base(h.cur().path), got)
		}
	})
}

// インサートモードの途中で接続が切れた client のバッファは、切れた時点で入力とアンドゥの単位を閉じる。開き直すと、カーソルだけが戻り、
// モードと選択は戻らない。切れた後の拡張機能の編集は、切れる前の入力と別のアンドゥの単位になる。
func TestLostClientKeepsOnlyCursor(t *testing.T) {
	for _, tt := range []struct {
		name, keys string
		at         buffer.Position // 残るカーソル
		undone     string          // 拡張機能の編集の後に、1 回アンドゥした本文
	}{
		{"インサートモード", "jAxy", buffer.Position{Line: 1, Byte: 3}, "b1\nb2xy\nb3"},
		{"回数を付けた入力", "j3Ax", buffer.Position{Line: 1, Byte: 2}, "b1\nb2x\nb3"},
		{"ビジュアルモード", "xvjl", buffer.Position{Line: 1, Byte: 1}, "1\nb2\nb3"},
		{"キーの列の途中", "xj2d", buffer.Position{Line: 1}, "1\nb2\nb3"},
		{"コマンドラインモード", "xj:s/b", buffer.Position{Line: 1}, "1\nb2\nb3"},
		{"確認の問い", "xj:s/2/Q/c<CR>", buffer.Position{Line: 1}, "1\nb2\nb3"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			dir := writeFiles(t, map[string]string{"a.txt": "a\n", "b.txt": "b1\nb2\nb3\n"})
			h := start(t, Config{WorkDir: dir, CheckInterval: -1}, "a.txt")
			b := h.attach(ClientInfo{ID: 2, WorkDir: dir, Files: []string{filepath.Join(dir, "b.txt")}})
			b.keys(tt.keys)
			h.settle()
			b.term.closeInput()
			h.eventually("client 2 を外す", func() bool { return len(h.clients()) == 1 })
			h.e.do(func() {
				bs := h.e.findPath(filepath.Join(dir, "b.txt"))
				if bs.view != nil || bs.cursor() != tt.at {
					t.Errorf("切れた後: 表示=%v、カーソル=%+v, want %+v", bs.view != nil, bs.cursor(), tt.at)
				}
				h.insertExternal(bs, buffer.Position{Line: 2, Byte: 2}, "E")
			})
			h.keys("<Esc>:b b.txt<CR>")
			h.settle()
			h.e.do(func() {
				st := h.cur().state
				if filepath.Base(h.cur().path) != "b.txt" || st.Mode() != command.ModeNormal || st.Pending() || st.Cursor() != tt.at {
					t.Errorf("開き直した後: モード=%v、途中=%v、カーソル=%+v, want %+v", st.Mode(), st.Pending(), st.Cursor(), tt.at)
				}
			})
			h.keys("u")
			h.settle()
			if got := h.text(); got != tt.undone {
				t.Errorf("1 回アンドゥした本文 = %q, want %q（拡張機能の編集だけを戻す）", got, tt.undone)
			}
		})
	}
}

// 拡張機能の結果を待つ間に接続が切れると、待ちを終えてから表示を終える。後から届く結果は、残ったバッファに働かない。
// 切れた後の編集は、切れる前の編集と別のアンドゥの単位になる。
//
// req: FR-18, FR-19
func TestLostClientWhileWaiting(t *testing.T) {
	for _, tt := range []struct {
		name    string
		timeout time.Duration // SyncTimeout
		keys    string
		macro   string
	}{
		{"期限 0 の結果", 0, "iX<Esc>diz", ""},
		{"マクロの再生", 5 * time.Second, "@a", "iX\x1bdizoY\x1b"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			dir := writeFiles(t, map[string]string{"a.txt": "aaa\n", "b.txt": "bbb\n"})
			h := start(t, Config{
				WorkDir: dir, CheckInterval: -1, Extensions: []exthost.Spec{fakeStepsSpec(t)}, SyncTimeout: &tt.timeout, ReplayTimeout: 20 * time.Second,
			}, "a.txt")
			b := h.attach(ClientInfo{ID: 2, WorkDir: dir, Files: []string{filepath.Join(dir, "b.txt")}})
			h.e.do(func() { h.e.shared.Registers().Set('a', command.Register{Text: tt.macro}) })
			b.keys(tt.keys)
			h.eventually("結果の待ち", func() bool { return h.e.deferred != nil || h.e.replayPending() })
			b.term.closeInput()
			h.eventually("client 2 を外す", func() bool { return len(h.clients()) == 1 })
			h.e.do(func() {
				if h.e.deferred != nil || h.e.replayPending() {
					t.Errorf("待ちが残る: 期限 0=%v、再生=%v", h.e.deferred != nil, h.e.replayPending())
				}
			})
			releaseSteps(t)
			h.keys("<Esc>diz") // 同じ拡張機能の次の結果が届くまで待てば、前の結果も届いている
			h.eventually("次の結果", func() bool { return h.e.findPath(filepath.Join(dir, "a.txt")).buf.Text() == "" })
			if got := h.bufferText("b.txt"); got != "Xbbb" {
				t.Errorf("切れた後に届いた結果の後の b.txt = %q, want Xbbb", got)
			}
			h.e.do(func() { h.insertExternal(h.e.findPath(filepath.Join(dir, "b.txt")), buffer.Position{}, "E") })
			h.keys(":b b.txt<CR>u")
			h.settle()
			if got := h.text(); got != "Xbbb" {
				t.Errorf("1 回アンドゥした本文 = %q, want Xbbb", got)
			}
		})
	}
}

// :popup で縮めたタブを出している client の接続が切れたら、縮めていないタブと同じに扱う。変更の無いバッファは閉じ、あれば残して知らせる。
func TestLostClientWithShrunkTab(t *testing.T) {
	for _, tt := range []struct{ name, edit string }{{"変更なし", ""}, {"変更あり", "x"}} {
		t.Run(tt.name, func(t *testing.T) {
			dir := writeFiles(t, map[string]string{"a.txt": "a\n", "b.txt": "b1\nb2\n", "c.txt": "c\n"})
			h := start(t, Config{WorkDir: dir, CheckInterval: -1}, "a.txt")
			b := h.attach(ClientInfo{ID: 2, WorkDir: dir, Files: []string{filepath.Join(dir, "b.txt"), filepath.Join(dir, "c.txt")}})
			b.keys(tt.edit + ":popup<CR>")
			h.eventually("縮めたタブ", func() bool { f := h.clients()[1].v.float; return f != nil && f.shrunk })
			b.term.closeInput()
			h.eventually("client 2 を外す", func() bool { return len(h.clients()) == 1 })
			h.e.do(func() {
				bs := h.e.findPath(filepath.Join(dir, "b.txt"))
				if (bs != nil) != (tt.edit != "") || bs != nil && bs.view != nil {
					t.Errorf("b.txt が残る=%v, want %v", bs != nil, tt.edit != "")
				}
				for _, err := range h.e.viewErrors() {
					t.Error(err)
				}
			})
			if got := strings.Contains(h.message(), "b.txt"); got != (tt.edit != "") {
				t.Errorf("message = %q, want b.txt を残した知らせ=%v", h.message(), tt.edit != "")
			}
			h.keys("<Esc>:e b.txt<CR>")
			h.settle()
			h.e.do(func() {
				if filepath.Base(h.cur().path) != "b.txt" || h.cur().tabOwner() != h.clients()[0] {
					t.Errorf("開き直せない: カーソルのあるバッファ = %q", h.cur().path)
				}
			})
		})
	}
}

// 見比べの片側の client の接続が切れて、未保存のバッファが残っても、見比べは続く。その間の編集も差分に入り、別の client のタブに戻すと、
// また両側のカーソルをそろえる。
//
// req: FR-99, FR-100
func TestLostClientKeepsDiff(t *testing.T) {
	h, b, _, _ := startDiffPair(t, map[string]string{"a.txt": "1\n2\n3\n4\n5\n", "b.txt": "1\n2\n3\n4\n5\n"})
	b.keys("GoX<Esc>")
	h.settle()
	b.term.closeInput()
	h.eventually("client 2 を外す", func() bool { return len(h.clients()) == 1 })
	check := func(when string, hunks int) {
		t.Helper()
		h.eventually(when, func() bool {
			return len(h.e.diff.sessions) == 1 && !h.e.diff.sessions[0].stale() && len(h.e.diff.sessions[0].res.Hunks) == hunks
		})
	}
	check("切れた後の見比べ", 1)
	h.e.do(func() { h.insertExternal(h.e.diff.sessions[0].bs[1], buffer.Position{}, "0\n") })
	h.keys("<Esc>gg")
	check("表示の無い側の編集", 2)
	c := h.attach(ClientInfo{ID: 3, Pane: "%3"})
	c.keys(":b b.txt<CR>gg")
	h.settle()
	h.keys("3G")
	h.settle()
	h.eventually("戻した側のカーソル", func() bool {
		v := h.clients()[1].v.cur
		return filepath.Base(v.path) == "b.txt" && v.state.Cursor().Line == 3
	})
	h.keys(":diffoff<CR>")
	h.eventually("見比べの終わり", func() bool { return len(h.e.diff.sessions) == 0 })
}

// プレビューに出している、開いているバッファの表示が無くなっても、そのまま出し続ける。表示の無いバッファも、プレビューに出せる。
//
// req: FR-149
func TestViewlessPreview(t *testing.T) {
	dir := writeFiles(t, map[string]string{"a.txt": "a\n", "b.txt": "b1\nb2\nb3\n"})
	term := newFakeTerm()
	term.w, term.h = 200, 30
	h := startTerm(t, term, Config{WorkDir: dir, CheckInterval: -1}, "a.txt")
	b := h.attach(ClientInfo{ID: 2, WorkDir: dir, Files: []string{filepath.Join(dir, "b.txt")}})
	b.keys("iLOST")
	h.settle()
	h.keys("<Esc>") // client 1 を、操作中の client にする
	h.settle()
	f := openPreviewFloat(h, ext.ViewList, []ext.ViewItem{{ID: "b", Label: "b", Preview: pvOf(filepath.Join(dir, "b.txt"), 1)}})
	h.screenHas("タブのバッファのプレビュー", "LOSTb1")
	b.term.closeInput()
	h.eventually("client 2 を外す", func() bool { return len(h.clients()) == 1 })
	h.e.do(func() {
		bs := h.e.findPath(filepath.Join(dir, "b.txt"))
		if f.preview.bs != bs || f.preview.copied != nil || bs.view != nil {
			t.Errorf("切れた後のプレビュー: %+v、表示=%v", f.preview, bs.view != nil)
		}
		h.insertExternal(bs, buffer.Position{}, "AGAIN")
	})
	h.screenHas("表示の無いバッファのプレビュー", "AGAINLOSTb1")
	h.keys("<C-w>w")
	h.settle()
	h.e.do(func() {
		if f.preview.copied == nil || h.cur() != f.preview.copied || h.cur().place != atPreview {
			t.Errorf("プレビューへ移した後: %+v", f.preview)
		}
	})
}

// 表示の無い間に届いた隠す範囲は、タブにしたときに働く。カーソルが隠した文字の上にあれば、見える文字へ移す。望みの列は保つ。
//
// req: FR-374
func TestViewlessConceal(t *testing.T) {
	dir := writeFiles(t, map[string]string{"a.txt": "a\n", "b.txt": "[hoge](x)\nabcd\n"})
	h := start(t, Config{WorkDir: dir, CheckInterval: -1}, "a.txt")
	h.e.do(func() {
		bs, err := h.e.openFile(filepath.Join(dir, "b.txt"), false)
		if err != nil {
			t.Fatal(err)
		}
		h.e.setConceals("x", ext.ConcealSetParams{Buffer: bs.id, Version: ext.Version(bs.buf.Version()), Conceals: []ext.Conceal{concealRange(0, 0, 1)}})
	})
	h.keys(":b b.txt<CR>")
	h.settle()
	if got := h.cursor(); got != (buffer.Position{Byte: 1}) {
		t.Errorf("タブにした後のカーソル = %+v, want 隠した [ の次", got)
	}
	h.keys("j")
	h.settle()
	if got := h.cursor(); got != (buffer.Position{Line: 1}) {
		t.Errorf("j = %+v, want 望みの列の 0", got)
	}
}

// 表示の無い間に閉じた範囲の中へカーソルを置くと、JumpTo と同じく開く。編集で範囲が広がって隠したときも開く。
//
// req: FR-464, FR-468
func TestViewlessFold(t *testing.T) {
	dir := writeFiles(t, map[string]string{"a.txt": "a\n", "b.txt": "0\nf {\n1\n2\n}\n5\n"})
	h := start(t, Config{WorkDir: dir, CheckInterval: -1}, "a.txt")
	b := h.attach(ClientInfo{ID: 2, WorkDir: dir, Files: []string{filepath.Join(dir, "b.txt")}})
	h.e.do(func() {
		bs := h.e.findPath(filepath.Join(dir, "b.txt"))
		h.e.setFolds("x", ext.FoldSetParams{Buffer: bs.id, Version: ext.Version(bs.buf.Version()), Folds: []ext.FoldRange{{StartLine: 1, EndLine: 5}}})
	})
	b.keys("x2Gzc")
	h.settle()
	b.term.closeInput()
	h.eventually("client 2 を外す", func() bool { return len(h.clients()) == 1 })
	h.e.do(func() {
		bs := h.e.findPath(filepath.Join(dir, "b.txt"))
		if got := maskOf(bs); got != ".#---." || bs.cursor().Line != 1 {
			t.Errorf("切れた後 = %s、カーソル %+v", got, bs.cursor())
		}
		bs.setCursor(buffer.Position{Line: 3})
		if got := maskOf(bs); got != ".#---." || bs.cursor().Line != 1 {
			t.Errorf("隠した行への setCursor = %s、カーソル %+v, want 残る行", got, bs.cursor())
		}
		bs.jumpTo(buffer.Position{Line: 3})
		if got := maskOf(bs); got != "......" || bs.cursor().Line != 3 {
			t.Errorf("隠した行への jumpTo = %s、カーソル %+v, want 開く", got, bs.cursor())
		}
	})
}

// 画面に出さないバッファと、部品のバッファでキーを受けると、作ったときに読み込んでいた client でなく、表示を持つ client のマクロに記録する。
//
// req: FR-05, FR-58
func TestViewlessRecorder(t *testing.T) {
	dir := writeFiles(t, map[string]string{"a.txt": "a\n", "b.txt": "b\n", "c.txt": "c\n"})
	h := start(t, Config{WorkDir: dir, CheckInterval: -1}, "a.txt")
	b := h.attach(ClientInfo{ID: 2, WorkDir: dir, Files: []string{filepath.Join(dir, "b.txt")}})
	h.e.do(func() {
		h.e.withView(h.clients()[0], func(e session) {
			if _, err := e.openFile("c.txt", false); err != nil {
				t.Error(err)
			}
		})
	})
	h.keys("qz")
	h.settle()
	b.keys(":b c.txt<CR>qaiB<Esc>q")
	h.settle()
	h.keys("iA<Esc>q")
	h.settle()
	h.e.do(func() {
		for r, want := range map[rune]string{'a': "iB\x1b", 'z': "iA\x1b"} {
			if got, _ := h.e.shared.Registers().Get(r); got.Text != want {
				t.Errorf("レジスター %c = %q, want %q", r, got.Text, want)
			}
		}
	})
	if got := h.bufferText("c.txt"); got != "Bc" {
		t.Errorf("c.txt = %q, want Bc", got)
	}
}

// 縮めたタブと、広げたポップアップでは、スクロールの操作が、置き場所の窓に働く。State に表示領域を入れ直さない。
//
// req: FR-70, FR-173
func TestViewportFollowsPlace(t *testing.T) {
	lines := strings.Repeat("line\n", 100)
	dir := writeFiles(t, map[string]string{"a.txt": "a\n", "b.txt": lines})
	h := start(t, Config{WorkDir: dir, CheckInterval: -1, Options: map[string]option.Value{option.LineWrapEnabled: option.BoolValue(false)}}, "a.txt", "b.txt")
	h.keys(":b b.txt<CR>")
	h.settle()
	tops := func() (tab, float int) {
		h.e.do(func() {
			tab = h.e.renderer.Top()
			if r := h.e.renderer.FloatRenderer(); r != nil && h.e.float != nil {
				float = r.Top()
			}
		})
		return tab, float
	}
	var vp command.Viewport
	h.e.do(func() { vp = h.cur().state.Viewport })
	h.keys("3<C-e>:popup<CR>")
	h.eventually("縮めたタブ", func() bool { return h.e.float != nil && h.e.renderer.FloatRenderer() != nil })
	h.keys("gg5<C-e>")
	h.settle()
	if tab, float := tops(); tab != 0 || float != 5 {
		t.Errorf("ポップアップの中の 5<C-e>: 下のタブの最初の行 = %d、窓の最初の行 = %d, want 0、5", tab, float)
	}
	h.keys(":tabopen<CR>gg7<C-e>")
	h.settle()
	if tab, _ := tops(); tab != 7 {
		t.Errorf("タブに戻した後の 7<C-e>: 最初の行 = %d, want 7", tab)
	}
	h.e.do(func() {
		if h.cur().state.Viewport != vp {
			t.Error("State の表示領域を入れ直した")
		}
	})
}
