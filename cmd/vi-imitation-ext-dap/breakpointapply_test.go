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
	// 口で足したものがある行に足しても、切り替えずに残す。条件を書けば置き換える。
	// 利用者が手で置いたものがある行に足しても、条件を含めて何も変えず、口で足した印（asked）も付けない。
	h.mustApply(ext.BreakpointEditParams{Add: []ext.BreakpointLocation{
		{Path: srcPath, Line: 6}, {Path: srcPath, Line: 6, Condition: " i > 2 "}, {Path: srcPath, Line: 3, Condition: "x"},
	}})
	if got := h.bpsOf(srcPath); len(got) != 2 || got[0].line != 2 || got[0].cond != "" || len(got[0].asked) != 0 ||
		got[1].line != 5 || got[1].cond != "i > 2" {
		t.Errorf("bps after add = %+v, want the manual line 2 unchanged and line 5 with i > 2", got)
	}
	// 条件を書かずに足しても、ある条件は変えない。
	h.mustApply(ext.BreakpointEditParams{Add: []ext.BreakpointLocation{{Path: srcPath, Line: 6}}})
	if got := h.bpsOf(srcPath); len(got) != 2 || got[1].cond != "i > 2" {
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

// applyNotFound は、apply の結果の OK が true であることを確かめ、NotFound を返す。
func (h *host) applyNotFound(p ext.BreakpointEditParams) []ext.BreakpointLocation {
	h.t.Helper()
	res := h.apply(p)
	if !res.OK {
		h.t.Fatalf("breakpoint/apply %+v: ok = false (%s)", p, res.Reason)
	}
	return res.NotFound
}

// TestBreakpointApplyMovedByAdapter は、口で足したブレークポイントをデバッグアダプターが別の行へ移した後も、足したときの行で
// 消せることを確かめる（PR #723 のレビューの必須 1）。2 つの行に足して 1 つの行にまとまったものは、両方の行を消して消える。
// 利用者が手で置いたものは、足したときの行を持たないので、今の行が一致しない消す要求では消えない。
// 一致するものが無かった消すものは NotFound で返る。
//
// req: FR-443
func TestBreakpointApplyMovedByAdapter(t *testing.T) {
	// DAP の行 2 と 3（本体の行 1 と 2）に置いたものを、DAP の行 1（本体の行 0）へ移す（debugpy が docstring の行の
	// ブレークポイントを def の行へ移すのに当たる）。
	h := newHost(t, fakeSettings(t, nil, map[string]any{"moveLines": map[string]int{"2": 1, "3": 1}}))
	h.open(1, srcPath, srcText)
	// 利用者が手で置いたもの（本体の行 4。DAP の行 5 は移らない）。
	h.mustExec(cmdToggleBreakpoint, 4)
	h.mustApply(ext.BreakpointEditParams{Add: []ext.BreakpointLocation{{Path: srcPath, Line: 2}, {Path: srcPath, Line: 3}}})
	h.mustExec(cmdStart, 0)
	bp0 := ext.Sign{Line: 0, Kind: ext.SignBreakpoint}
	bp4 := ext.Sign{Line: 4, Kind: ext.SignBreakpoint}
	exec0 := ext.Sign{Line: 0, Kind: ext.SignExecutionPoint}
	h.waitSigns(bp0, bp4, exec0)
	if got := h.bpsOf(srcPath); len(got) != 2 || got[0].line != 0 || !slices.Equal(got[0].asked, []int{1, 2}) || len(got[1].asked) != 0 {
		t.Fatalf("bps after the move = %+v, want line 0 asked [1 2] and the manual line 4", got)
	}

	// 移った先の行でも、手で置いたものの行でもない行を消しても、何も消えずに NotFound で返る。
	// 手で置いたもの（今の行 4。ファイルの行 5）は、ファイルの行 4 を消す要求では消えない。
	if nf := h.applyNotFound(ext.BreakpointEditParams{Remove: []ext.BreakpointLocation{{Path: srcPath, Line: 4}}}); len(nf) != 1 || nf[0].Line != 4 {
		t.Errorf("NotFound for line 4 = %+v", nf)
	}
	// 2 つの行のうち 1 つを消しても、もう 1 つの行のためにまだ残る。
	if nf := h.applyNotFound(ext.BreakpointEditParams{Remove: []ext.BreakpointLocation{{Path: srcPath, Line: 3}}}); len(nf) != 0 {
		t.Errorf("NotFound for line 3 = %+v", nf)
	}
	if got := h.bpsOf(srcPath); len(got) != 2 || !slices.Equal(got[0].asked, []int{1}) {
		t.Errorf("bps after removing line 3 = %+v", got)
	}
	// 足したときの行 2 で消すと、移った行 0 のものが消える。
	if nf := h.applyNotFound(ext.BreakpointEditParams{Remove: []ext.BreakpointLocation{{Path: srcPath, Line: 2}}}); len(nf) != 0 {
		t.Errorf("NotFound for line 2 = %+v", nf)
	}
	h.waitOutput("setBreakpoints main.go [5]")
	h.waitSigns(bp4, exec0)
	if got := h.bpsOf(srcPath); len(got) != 1 || got[0].line != 4 {
		t.Errorf("bps after removing line 2 = %+v, want only the manual line 4", got)
	}
	h.mustExec(cmdStop, 0)
	h.waitEnded()
}

// TestBreakpointApplyMovedOntoManual は、口で足したものが、利用者が手で置いたものの行へ移ったとき、1 つにまとめて手で置いたものを
// 残し、足したときの行で消しても手で置いたものは消えない（NotFound で返る）ことを確かめる。
//
// req: FR-443
func TestBreakpointApplyMovedOntoManual(t *testing.T) {
	// 口で足した DAP の行 2（本体の行 1）を、利用者が手で置いた DAP の行 3（本体の行 2）へ移す。
	// 並びで前にある口のものが、後ろの手で置いたものへ重なる（前のほうを残す規則では、口のものが残ってしまう順）。
	h := newHost(t, fakeSettings(t, nil, map[string]any{"moveLines": map[string]int{"2": 3}}))
	h.open(1, srcPath, srcText)
	h.mustExec(cmdToggleBreakpoint, 2)
	h.mustApply(ext.BreakpointEditParams{Add: []ext.BreakpointLocation{{Path: srcPath, Line: 2}}})
	h.mustExec(cmdStart, 0)
	h.waitSigns(ext.Sign{Line: 2, Kind: ext.SignBreakpoint}, ext.Sign{Line: 2, Kind: ext.SignExecutionPoint})
	if got := h.bpsOf(srcPath); len(got) != 1 || got[0].line != 2 || len(got[0].asked) != 0 {
		t.Fatalf("bps after the move = %+v, want only the manual line 2", got)
	}
	nf := h.applyNotFound(ext.BreakpointEditParams{Remove: []ext.BreakpointLocation{{Path: srcPath, Line: 2}}})
	if len(nf) != 1 || nf[0].Path != srcPath || nf[0].Line != 2 {
		t.Errorf("NotFound = %+v, want line 2", nf)
	}
	if got := h.bpsOf(srcPath); len(got) != 1 || got[0].line != 2 {
		t.Errorf("bps after the remove = %+v, want the manual line 2 kept", got)
	}
	h.mustExec(cmdStop, 0)
	h.waitEnded()
}

// TestBreakpointApplyDropsStaleResponse は、口で列を変えたら世代を進め、変える前の列へ送った setBreakpoints の応答が後から届いても
// 印に使わないことを確かめる（応答の並びが今の列と合わないため）。
//
// req: FR-443
func TestBreakpointApplyDropsStaleResponse(t *testing.T) {
	h := newHost(t, "")
	h.open(1, srcPath, srcText)
	h.mustApply(ext.BreakpointEditParams{Add: []ext.BreakpointLocation{{Path: srcPath, Line: 3}}})
	// setBreakpoints を送った後のセッションの代役。応答は applyBreakpoints へ直に渡す。
	s := &session{d: h.d}
	h.d.mu.Lock()
	h.d.sessions = append(h.d.sessions, s)
	gen := h.d.gens[srcPath]
	h.d.mu.Unlock()
	defer func() {
		h.d.mu.Lock()
		h.d.sessions = slices.DeleteFunc(h.d.sessions, func(x *session) bool { return x == s })
		h.d.mu.Unlock()
	}()
	h.mustApply(ext.BreakpointEditParams{Add: []ext.BreakpointLocation{{Path: srcPath, Line: 6}}})
	// 行 3 だけの列へ送った応答（確かめられなかった）が、行 6 を足した後に届いた。
	h.d.applyBreakpoints(s, srcPath, gen, []breakpoint{{Verified: false, Line: 3}})
	if got := h.bpsOf(srcPath); len(got) != 2 || got[0].state != bpPending || got[1].state != bpPending {
		t.Errorf("bps after the stale response = %+v, want both pending", got)
	}
}

// TestBreakpointApplyKeepsManual は、口の消す要求が口で足したものだけを消し、利用者が手で置いたものは行が一致しても消さずに
// NotFound で返すことを確かめる（PR #723 の再レビューの必須 1 へのオーケストレータの決め）。
// 口で足したものを、利用者が breakpoint.toggle と breakpoint.clear で消すのは、今までどおりできる。
//
// req: FR-443
func TestBreakpointApplyKeepsManual(t *testing.T) {
	h := newHost(t, "")
	h.open(1, srcPath, srcText)
	loc := func(line int) ext.BreakpointEditParams {
		return ext.BreakpointEditParams{Remove: []ext.BreakpointLocation{{Path: srcPath, Line: line}}}
	}
	add := func(line int) ext.BreakpointEditParams {
		return ext.BreakpointEditParams{Add: []ext.BreakpointLocation{{Path: srcPath, Line: line}}}
	}

	// 当たる場面: 口で 5 行目に足して、口で 5 行目を消すと消える。
	h.mustApply(add(5))
	if nf := h.applyNotFound(loc(5)); len(nf) != 0 || len(h.bpsOf(srcPath)) != 0 {
		t.Errorf("remove what the extension added: NotFound = %+v, bps = %+v", nf, h.bpsOf(srcPath))
	}

	// 当たってはいけない場面 1: 手で 5 行目（本体の行 4）に置いた後に口で足しても、手で置いたもののまま変えない。
	// 口で 5 行目を消しても残り、NotFound に出る。
	h.mustExec(cmdToggleBreakpoint, 4)
	h.mustApply(add(5))
	if got := h.bpsOf(srcPath); len(got) != 1 || len(got[0].asked) != 0 {
		t.Errorf("bps after adding onto the manual one = %+v, want it kept manual", got)
	}
	if nf := h.applyNotFound(loc(5)); len(nf) != 1 || nf[0].Line != 5 {
		t.Errorf("NotFound for the manual line 5 = %+v", nf)
	}
	if got := h.bpsOf(srcPath); len(got) != 1 || got[0].line != 4 {
		t.Errorf("bps after removing the manual line = %+v, want it kept", got)
	}

	// 当たってはいけない場面 2: 口で 7 行目（本体の行 6）に足した後、利用者が <leader>db で消して置き直すと、手で置いたものになり、
	// 口で 7 行目を消しても残る。
	h.mustApply(add(7))
	h.mustExec(cmdToggleBreakpoint, 6)
	if got := h.bpsOf(srcPath); len(got) != 1 {
		t.Fatalf("bps after the user toggled off the added one = %+v, want only line 4", got)
	}
	h.mustExec(cmdToggleBreakpoint, 6)
	if nf := h.applyNotFound(loc(7)); len(nf) != 1 || nf[0].Line != 7 {
		t.Errorf("NotFound for the re-placed line 7 = %+v", nf)
	}
	if got := h.bpsOf(srcPath); len(got) != 2 || got[1].line != 6 || len(got[1].asked) != 0 {
		t.Errorf("bps after removing the re-placed line = %+v, want lines 4 and 6 kept", got)
	}

	// 口で足したものも、breakpoint.clear で消える。
	h.mustApply(add(8))
	h.mustExec(ext.OpBreakpointClear, 0)
	if got := h.bpsOf(srcPath); len(got) != 0 {
		t.Errorf("bps after breakpoint.clear = %+v", got)
	}
}

// TestBreakpointApplyReAddAtMovedLine は、口で足してデバッグアダプターが移したものに、口で移った先の行へ足し直すと、
// その行も足したときの行に加わり、両方の行を消して初めて消えることを確かめる（足し直した行の求めを、前の行の消す要求で消さない）。
//
// req: FR-443
func TestBreakpointApplyReAddAtMovedLine(t *testing.T) {
	h := newHost(t, fakeSettings(t, nil, map[string]any{"moveLines": map[string]int{"2": 1}}))
	h.open(1, srcPath, srcText)
	h.mustApply(ext.BreakpointEditParams{Add: []ext.BreakpointLocation{{Path: srcPath, Line: 2}}})
	h.mustExec(cmdStart, 0)
	h.waitSigns(ext.Sign{Line: 0, Kind: ext.SignBreakpoint}, ext.Sign{Line: 0, Kind: ext.SignExecutionPoint})
	// 移った先の 1 行目へ足し直す。重ねずに、足したときの行に加える。
	h.mustApply(ext.BreakpointEditParams{Add: []ext.BreakpointLocation{{Path: srcPath, Line: 1}}})
	if got := h.bpsOf(srcPath); len(got) != 1 || !slices.Equal(got[0].asked, []int{0, 1}) {
		t.Fatalf("bps after re-adding = %+v, want one with asked [0 1]", got)
	}
	// 前の 2 行目を消しても、1 行目の求めのために残る。
	if nf := h.applyNotFound(ext.BreakpointEditParams{Remove: []ext.BreakpointLocation{{Path: srcPath, Line: 2}}}); len(nf) != 0 {
		t.Errorf("NotFound for line 2 = %+v", nf)
	}
	if got := h.bpsOf(srcPath); len(got) != 1 {
		t.Errorf("bps after removing line 2 = %+v, want it kept for line 1", got)
	}
	if nf := h.applyNotFound(ext.BreakpointEditParams{Remove: []ext.BreakpointLocation{{Path: srcPath, Line: 1}}}); len(nf) != 0 {
		t.Errorf("NotFound for line 1 = %+v", nf)
	}
	if got := h.bpsOf(srcPath); len(got) != 0 {
		t.Errorf("bps after removing line 1 = %+v", got)
	}
	h.mustExec(cmdStop, 0)
	h.waitEnded()
}
