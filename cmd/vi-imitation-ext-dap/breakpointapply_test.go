package main

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/piplupflipper/vi-imitation/ext"
)

// otherPath は、テストで開いていないファイルとして扱うパスである（srcPath と同じディレクトリ）。
const (
	otherPath = "/src/app/other.go"
	otherText = "package main\n\nfunc other() {\n\tprintln(1)\n}"
)

// apply は、本体の役として breakpoint/apply を送り、結果を返す（本体が、ほかの拡張機能の breakpoint/edit を中継したときと同じ）。
func (h *host) apply(p ext.BreakpointEditParams) ext.BreakpointEditResult {
	h.t.Helper()
	var res ext.BreakpointEditResult
	if err := h.conn.Call(h.ctx(), ext.MethodBreakpointApply, p, &res); err != nil {
		h.t.Fatalf("breakpoint/apply: %v", err)
	}
	return res
}

// mustApply は、apply の結果の OK が true であることを確かめる。
func (h *host) mustApply(p ext.BreakpointEditParams) {
	h.t.Helper()
	if res := h.apply(p); !res.OK {
		h.t.Fatalf("breakpoint/apply %+v: ok = false (%s)", p, res.Reason)
	}
}

// waitSignsIn は、waitSigns と同じく、バッファ buf の sign/set のうち、印が want と同じになるものが届くまで待つ。
func (h *host) waitSignsIn(buf ext.BufferID, want ...ext.Sign) {
	h.t.Helper()
	if want == nil {
		want = []ext.Sign{}
	}
	var last []ext.Sign
	deadline := time.After(testTimeout)
	for {
		select {
		case p := <-h.signs:
			if p.Buffer != buf {
				continue
			}
			last = p.Signs
			if slices.Equal(p.Signs, want) {
				return
			}
		case <-deadline:
			h.t.Fatalf("sign/set %v for buffer %d did not arrive; last = %v", want, buf, last)
			return
		}
	}
}

// bpsOf は、拡張機能が持つ path のブレークポイントの写しを返す。
func (h *host) bpsOf(path string) []bp {
	h.d.mu.Lock()
	defer h.d.mu.Unlock()
	return slices.Clone(h.d.bps[path])
}

// TestBreakpointApply は、breakpoint/apply が、指定した行に「ある」状態にし（あれば変えず、条件があれば置き換え）、
// 指定した行のものだけを消し、利用者が手で置いたほかの行のブレークポイントを変えないことを確かめる。
// 行は 1 から数え、印の行（0 から）へ直す。デバッグ中は setBreakpoints を送る。
//
// req: FR-443
func TestBreakpointApply(t *testing.T) {
	h := newHost(t, fakeSettings(t, nil, nil))
	h.open(1, srcPath, srcText)
	// 利用者が手で置いたもの（行 2。0 から数える）。
	h.mustExec(cmdToggleBreakpoint, 2)
	h.waitSigns(bp2)

	h.mustApply(ext.BreakpointEditParams{Add: []ext.BreakpointLocation{{Path: srcPath, Line: 6}}})
	h.waitSigns(bp2, bp5)
	// 既にある行に足しても、切り替えずに残す。条件を書けば置き換える。
	h.mustApply(ext.BreakpointEditParams{Add: []ext.BreakpointLocation{{Path: srcPath, Line: 6}, {Path: srcPath, Line: 3, Condition: " i > 2 "}}})
	if got := h.bpsOf(srcPath); len(got) != 2 || got[0].line != 2 || got[0].cond != "i > 2" || got[1].line != 5 || got[1].cond != "" {
		t.Errorf("bps after add = %+v, want line 2 with i > 2 and line 5", got)
	}
	// 条件を書かずに足しても、ある条件は変えない。
	h.mustApply(ext.BreakpointEditParams{Add: []ext.BreakpointLocation{{Path: srcPath, Line: 3}}})
	if got := h.bpsOf(srcPath); len(got) != 2 || got[0].cond != "i > 2" {
		t.Errorf("bps after add without condition = %+v, want the condition kept", got)
	}

	// 消すのは指定した行だけ。置いていない行を消しても何もしない。
	h.mustApply(ext.BreakpointEditParams{Remove: []ext.BreakpointLocation{{Path: srcPath, Line: 6}, {Path: srcPath, Line: 9}}})
	h.waitSigns(bp2)
	// 同じリクエストの消すものと足すものは、消すものを先に当てる。
	h.mustApply(ext.BreakpointEditParams{
		Add:    []ext.BreakpointLocation{{Path: srcPath, Line: 6}},
		Remove: []ext.BreakpointLocation{{Path: srcPath, Line: 6}},
	})
	h.waitSigns(bp2, bp5)

	// パスが絶対パスでないか、行が 1 未満なら、何も変えずに ok を false で返す。
	for _, p := range []ext.BreakpointEditParams{
		{Add: []ext.BreakpointLocation{{Path: "main.go", Line: 1}}},
		{Remove: []ext.BreakpointLocation{{Path: srcPath, Line: 0}}},
	} {
		if res := h.apply(p); res.OK || res.Reason == "" {
			t.Errorf("apply %+v = %+v, want ok false with a reason", p, res)
		}
	}
	if got := h.bpsOf(srcPath); len(got) != 2 {
		t.Errorf("bps after the invalid requests = %+v", got)
	}

	// デバッグ中は、変えたファイルの setBreakpoints を送る。
	h.mustExec(cmdStart, 0)
	h.waitOutput("setBreakpoints main.go [3 6]")
	h.mustApply(ext.BreakpointEditParams{Add: []ext.BreakpointLocation{{Path: srcPath, Line: 8}}})
	h.waitOutput("setBreakpoints main.go [3 6 8]")
	h.mustApply(ext.BreakpointEditParams{Remove: []ext.BreakpointLocation{{Path: srcPath, Line: 8}}})
	h.waitOutput("setBreakpoints main.go [3 6]")
	h.mustExec(cmdStop, 0)
	h.waitEnded()
}

// TestBreakpointApplyUnopenedFile は、開いていないファイルに置いたブレークポイントの印が、そのファイルを開いたときに出て、
// 閉じて開き直しても出ること、デバッグを始めると setBreakpoints で送られ、そこで止まることを確かめる。
//
// req: FR-443, FR-444
func TestBreakpointApplyUnopenedFile(t *testing.T) {
	h := newHost(t, fakeSettings(t, nil, nil))
	h.open(1, srcPath, srcText)
	h.mustApply(ext.BreakpointEditParams{Add: []ext.BreakpointLocation{{Path: otherPath, Line: 4}}})
	// 開いていないバッファの印は送らない（本体が受け取る先が無い）。
	select {
	case p := <-h.signs:
		t.Errorf("sign/set %+v was sent for an unopened file", p)
	case <-time.After(100 * time.Millisecond):
	}

	bp3 := ext.Sign{Line: 3, Kind: ext.SignBreakpoint}
	h.open(2, otherPath, otherText)
	h.waitSignsIn(2, bp3)
	if err := h.conn.Notify(ext.MethodBufferClose, ext.BufferCloseParams{Buffer: 2}); err != nil {
		t.Fatal(err)
	}
	h.open(3, otherPath, otherText)
	h.waitSignsIn(3, bp3)
	if err := h.conn.Notify(ext.MethodBufferClose, ext.BufferCloseParams{Buffer: 3}); err != nil {
		t.Fatal(err)
	}

	// 開いていない間に始めても、setBreakpoints で送り、そこで止まる（main.go には置いていない）。
	h.mustExec(cmdStart, 0)
	out := strings.Join(h.waitOutput("setBreakpoints other.go [4]"), "")
	if strings.Contains(out, "setBreakpoints main.go") {
		t.Errorf("setBreakpoints for main.go was sent: %q", out)
	}
	h.waitMessage("停止した（breakpoint）: " + otherPath + ":4")
	// 開いていないファイルなので、まずパスで開かせる（本体の役はバッファを送らないので、その後のカーソルの移動は確かめない）。
	select {
	case p := <-h.opens:
		if p.Path != otherPath {
			t.Errorf("editor/open = %+v, want %s", p, otherPath)
		}
	case <-time.After(testTimeout):
		t.Fatal("editor/open did not arrive")
	}

	// デバッグ中に開いていないファイルから消すと、空の setBreakpoints を送る。
	h.mustApply(ext.BreakpointEditParams{Remove: []ext.BreakpointLocation{{Path: otherPath, Line: 4}}})
	h.waitOutput("setBreakpoints other.go []")
	if got := h.bpsOf(otherPath); len(got) != 0 {
		t.Errorf("bps of %s after remove = %+v", otherPath, got)
	}
	h.mustExec(cmdStop, 0)
	h.waitEnded()
}
