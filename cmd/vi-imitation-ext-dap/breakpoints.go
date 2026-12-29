package main

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/ext/server"
)

// この節は、ブレークポイントの列の編集、デバッグアダプターへの送信と応答の反映、バッファの印の送信である。

// bpState は、ブレークポイントがデバッグアダプターに検証されたかどうかである。
type bpState int

const (
	// bpPending は、デバッグアダプターに送っていないか、応答をまだ受け取っていないことを表す。breakpoint の印で表示する（基本設計 6.4）。
	bpPending bpState = iota
	bpVerified
	bpUnverified
)

// bp は、1 つのブレークポイントである。
type bp struct {
	// line は、0 から数えた行で、拡張機能の持つバッファの複製の現在のバージョン番号の位置を指す。
	// バッファを開いていないファイル（breakpoint/apply で置いたもの、閉じたバッファのもの）では、ファイルの行を指す。
	line  int
	state bpState
	// cond は、条件付きのブレークポイント（breakpoint.conditional）の条件の式である。条件の無いものは空。
	// DAP の SourceBreakpoint の condition で送る。
	cond string
	// asked は、ほかの拡張機能が breakpoint/apply（#721）で足したときに指定した行（0 から数える）の昇順の列である。
	// 空なら、利用者が手で置いたもの（breakpoint.toggle、breakpoint.conditional）である。
	// デバッグアダプターが行を移しても、編集で行がずれても変えず、breakpoint/apply の消すものをこの行でも照合する
	// （applyBreakpointEdit。口で足した行で消せるように）。breakpoint/apply の消すものは、asked が空でないものだけを消す
	// （利用者が手で置いたものを消さない）。同じ行に重なったときのまとめ方は normalize にある。
	asked []int
}

// bpResult は、1 つのセッションの、1 つのファイルの setBreakpoints の応答である。gen は、送ったときのブレークポイントの列の世代（debugger.gens）である。
type bpResult struct {
	gen uint64
	res []breakpoint
}

// configuredLocked は、setBreakpoints をその都度送るセッション（初期化で送る対象を決め終えたもの）を返す。
// ブレークポイントは、すべてのセッションに送る（FR-285）。mu を持って呼ぶ。
func (d *debugger) configuredLocked() []*session {
	var out []*session
	for _, s := range d.sessions {
		if s.configured {
			out = append(out, s)
		}
	}
	return out
}

// sendBreakpoints は、ループの外で setBreakpoints を送る。
func (d *debugger) sendBreakpoints(s *session, path string) {
	ctx, cancel := context.WithTimeout(context.Background(), d.timeouts.request)
	defer cancel()
	if err := s.sendBreakpoints(ctx, path); err != nil {
		d.logf("setBreakpoints %s: %v", path, err)
	}
}

// toggleBreakpoint は、カーソルの行のブレークポイントを切り替える（基本設計 6.4。本体の操作 breakpoint.toggle）。
// 印は sign/set ですぐ送り、デバッグ中なら setBreakpoints も送る。
//
// req: FR-31, FR-94
func (d *debugger) toggleBreakpoint(_ context.Context, b *server.Buffer, p *ext.ProviderInvokeParams) (ext.ProviderInvokeResult, *waiter) {
	return d.editBreakpoints(b, p.Sync, func(bps []bp) []bp {
		line := p.Cursor.Line
		if i := slices.IndexFunc(bps, func(x bp) bool { return x.line == line }); i >= 0 {
			return slices.Delete(bps, i, i+1)
		}
		return normalize(append(bps, bp{line: line, state: bpPending}))
	})
}

// conditionalBreakpoint は、カーソルの行に、条件付きのブレークポイントを置く（本体の操作 breakpoint.conditional）。
// 条件の式は、コマンドラインの引数（:breakpoint.conditional i > 3）で受け取る。
// その行に既にブレークポイントがあれば、条件を置き換える。
// キーで呼ばれて引数が無ければ、渡し方を知らせて失敗する（入力の行の部品（基本設計 1.4）ができるまでの仮の形）。
//
// req: FR-94
func (d *debugger) conditionalBreakpoint(_ context.Context, b *server.Buffer, p *ext.ProviderInvokeParams) (ext.ProviderInvokeResult, *waiter) {
	text, err := argsText(p)
	if err != nil {
		return d.fail(fmt.Sprintf("%s: 引数を読めない: %v", p.Operation, err))
	}
	cond := strings.TrimSpace(text)
	if cond == "" {
		return d.fail("条件の式を :breakpoint.conditional 式 で渡す")
	}
	return d.editBreakpoints(b, p.Sync, func(bps []bp) []bp {
		line := p.Cursor.Line
		bps = slices.DeleteFunc(bps, func(x bp) bool { return x.line == line })
		return normalize(append(bps, bp{line: line, state: bpPending, cond: cond}))
	})
}

// editBreakpoints は、バッファ b のファイルのブレークポイントの列を edit で変え、印を送り、デバッグ中なら setBreakpoints を送る。
// sync（再生中）なら、setBreakpoints の応答を受け取ってから応答する。
// 再生の次の操作（続行など）が、置いたブレークポイントより先にデバッグアダプターへ届かないようにするためである。
func (d *debugger) editBreakpoints(b *server.Buffer, sync bool, edit func([]bp) []bp) (ext.ProviderInvokeResult, *waiter) {
	if b == nil {
		// 本体が不正な UTF-8 のためにバッファを送っていない（p.Withheld）。本体が理由を利用者へ知らせる。
		return ext.ProviderInvokeResult{OK: false}, nil
	}
	path := b.Path()
	if path == "" {
		return d.fail("ファイルに対応しないバッファにはブレークポイントを置けない")
	}
	d.mu.Lock()
	d.buffers[path] = bufState{id: b.ID(), version: b.Version()}
	d.paths[b.ID()] = path
	bps := edit(slices.Clone(d.bps[path]))
	if len(bps) == 0 {
		delete(d.bps, path)
	} else {
		d.bps[path] = bps
	}
	d.gens[path]++
	d.publishLocked(path)
	targets := d.configuredLocked()
	d.mu.Unlock()
	if len(targets) == 0 {
		return ok()
	}
	// ハンドラーの ctx は戻ると無効になるので引き継がない。
	return d.sendBreakpointsAll(targets, []string{path}, sync)
}

// sendBreakpointsAll は、paths のブレークポイントを、セッション targets のそれぞれへ、ループの外で setBreakpoints で送る（FR-285）。
// wait（再生中）なら、すべて送り終えてから成功を届ける waiter を返す。
func (d *debugger) sendBreakpointsAll(targets []*session, paths []string, wait bool) (ext.ProviderInvokeResult, *waiter) {
	if !wait {
		for _, s := range targets {
			for _, path := range paths {
				go d.sendBreakpoints(s, path)
			}
		}
		return ok()
	}
	w := newWaiter()
	go func() {
		var wg sync.WaitGroup
		for _, s := range targets {
			wg.Go(func() {
				for _, path := range paths {
					d.sendBreakpoints(s, path)
				}
			})
		}
		wg.Wait()
		w.resolve(ext.ProviderInvokeResult{OK: true})
	}()
	return ext.ProviderInvokeResult{}, w
}

// applyBreakpointEdit は、本体が中継した breakpoint/apply（ほかの拡張機能の breakpoint/edit。ext.MethodBreakpointEdit の doc）で、
// ファイルと行を指定してブレークポイントを足し、消す（#721）。
//
// 消すものを先に、足すものを後に当てる。
//
//   - 足すもの: 今の行か、口で足したときの指定の行（bp.asked）がその行のものがあれば、それを使う。無ければ、指定の行を覚えて置く。
//     あるものが口で足したもの（asked が空でない）なら、その行を指定の行に加え、Condition が空でなく今の条件と違うときだけ
//     条件を置き換える。利用者が手で置いたもの（asked が空）なら、何も変えない。指定の行も条件も付けず、手で置いたもののまま
//     残す（口の消す要求で消えないように。PR #723 の再レビューの必須 1 へのオーケストレータの決め）
//   - 消すもの: 口で足したものだけを照合する。指定の行にその行を持つものがあれば、その指定の行を外し、指定の行が無くなったら消す
//     （2 つの行に足したものがデバッグアダプターの移した行で 1 つにまとまったときは、両方の行を消して初めて消える）。無ければ、
//     今の行がその行の、口で足したものを消す。利用者が手で置いたものは、行が一致しても消さない。どれにも一致しなければ、
//     結果の NotFound に入れる
//   - ほかの行のものと、利用者が手で置いたもの（breakpoint.toggle、breakpoint.conditional）は変えない。口で足したものを利用者が
//     breakpoint.toggle、breakpoint.clear、区画の d で消すのは、今までどおりできる
//
// 制約（#724）: asked は編集でずらさないので、口で足したものが編集で別の行へずれた後に、同じ行へ足し直しても、指定の行で
// 「既にある」と扱い、その行には置かない。
//
// 行は 1 から数えた行で、この拡張機能の行（0 から）へ直す。ファイルを開いていれば、複製の今の版の行として扱う（本体が開いている
// バッファの行で数えて確かめた後に送るのと同じ）。開いていないファイルのブレークポイントも同じ表（bps）に持ち、印は送らない。
// そのファイルを開いたときに onBufferOpen が印を送る（FR-444）。
// 列が変わったファイルだけ、印を送り（開いていれば）、デバッグ中なら setBreakpoints を送る。デバッグアダプターの応答は待たない。
//
// req: FR-443, FR-444
func (d *debugger) applyBreakpointEdit(_ context.Context, p *ext.BreakpointEditParams) ext.BreakpointEditResult {
	if err := p.Check(); err != nil {
		return ext.BreakpointEditResult{OK: false, Reason: err.Error()}
	}
	d.mu.Lock()
	var changed []string
	var notFound []ext.BreakpointLocation
	// edit は、path の列の写しを f で変える。f は、変えなければ editNone、指定の行だけを変えたなら editAsked（デバッグアダプターへ
	// 送る列は変わらない）、送る列を変えたなら editSend を返す。asked は共有している写しがあるので、f は書き換えずに作り直す。
	edit := func(path string, f func([]bp) ([]bp, editKind)) editKind {
		bps, kind := f(slices.Clone(d.bps[path]))
		if kind == editNone {
			return kind
		}
		if len(bps) == 0 {
			delete(d.bps, path)
		} else {
			d.bps[path] = bps
		}
		if kind == editSend && !slices.Contains(changed, path) {
			changed = append(changed, path)
		}
		return kind
	}
	for _, b := range p.Remove {
		line := b.Line - 1
		kind := edit(b.Path, func(bps []bp) ([]bp, editKind) {
			if i := slices.IndexFunc(bps, func(x bp) bool { return slices.Contains(x.asked, line) }); i >= 0 {
				asked := slices.DeleteFunc(slices.Clone(bps[i].asked), func(l int) bool { return l == line })
				if len(asked) > 0 {
					bps[i].asked = asked
					return bps, editAsked
				}
				return slices.Delete(bps, i, i+1), editSend
			}
			if i := slices.IndexFunc(bps, func(x bp) bool { return x.line == line && len(x.asked) > 0 }); i >= 0 {
				return slices.Delete(bps, i, i+1), editSend
			}
			return nil, editNone
		})
		if kind == editNone {
			notFound = append(notFound, ext.BreakpointLocation{Path: b.Path, Line: b.Line})
		}
	}
	for _, b := range p.Add {
		line, cond := b.Line-1, strings.TrimSpace(b.Condition)
		edit(b.Path, func(bps []bp) ([]bp, editKind) {
			i := slices.IndexFunc(bps, func(x bp) bool { return slices.Contains(x.asked, line) })
			if i < 0 {
				i = slices.IndexFunc(bps, func(x bp) bool { return x.line == line })
			}
			if i < 0 {
				return normalize(append(bps, bp{line: line, state: bpPending, cond: cond, asked: []int{line}})), editSend
			}
			if len(bps[i].asked) == 0 {
				// 利用者が手で置いたもの。条件も含めて変えない。
				return nil, editNone
			}
			kind := editNone
			if !slices.Contains(bps[i].asked, line) {
				asked := append(slices.Clone(bps[i].asked), line)
				slices.Sort(asked)
				bps[i].asked = asked
				kind = editAsked
			}
			if cond != "" && bps[i].cond != cond {
				bps[i].cond, bps[i].state = cond, bpPending
				kind = editSend
			}
			return bps, kind
		})
	}
	for _, path := range changed {
		d.gens[path]++
		d.publishLocked(path)
	}
	targets := d.configuredLocked()
	d.mu.Unlock()
	if len(targets) > 0 && len(changed) > 0 {
		d.sendBreakpointsAll(targets, changed, false)
	}
	return ext.BreakpointEditResult{OK: true, NotFound: notFound}
}

// editKind は、applyBreakpointEdit が 1 つの要素で列をどう変えたかである。
type editKind int

const (
	editNone  editKind = iota // 変えない
	editAsked                 // 口で足したときの指定の行（bp.asked）だけを変えた。デバッグアダプターへ送る列は変わらない
	editSend                  // デバッグアダプターへ送る列（行か条件）を変えた
)

// clearBreakpoints は、すべてのファイルのブレークポイントを消す（本体の操作 breakpoint.clear）。
// 印を消し、デバッグ中なら、消したファイルごとに空の setBreakpoints を送る。
//
// req: FR-94
func (d *debugger) clearBreakpoints(_ context.Context, _ *server.Buffer, p *ext.ProviderInvokeParams) (ext.ProviderInvokeResult, *waiter) {
	d.mu.Lock()
	paths := slices.Sorted(maps.Keys(d.bps))
	for _, path := range paths {
		delete(d.bps, path)
		d.gens[path]++
		d.publishLocked(path)
	}
	targets := d.configuredLocked()
	d.mu.Unlock()
	d.showInfo(fmt.Sprintf("ブレークポイントを消した（%d ファイル）", len(paths)))
	if len(targets) == 0 {
		return ok()
	}
	return d.sendBreakpointsAll(targets, paths, p.Sync)
}

// configure は、s の初期化で setBreakpoints を送るファイルの一覧を返し、以後の変更をその都度送るようにする。
func (d *debugger) configure(s *session) []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	if !slices.Contains(d.sessions, s) {
		return nil
	}
	s.configured = true
	return slices.Sorted(maps.Keys(d.bps))
}

// snapshotBreakpoints は、path のブレークポイント（行と条件）の写しと、列を変えた回数を返す。
func (d *debugger) snapshotBreakpoints(path string) ([]bp, uint64) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return slices.Clone(d.bps[path]), d.gens[path]
}

// applyBreakpoints は、セッション s の setBreakpoints の応答を path のブレークポイントへ反映し、印を付け直す（基本設計 6.4）。
// 送った後に列が変わっていれば（gen が違えば）、応答を捨てる。
//
// ブレークポイントはすべてのセッションに送る（FR-285）ので、応答もセッションごとに覚え、mergeBreakpointsLocked で合わせる。
//
// req: FR-31, FR-285
func (d *debugger) applyBreakpoints(s *session, path string, gen uint64, res []breakpoint) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.gens[path] != gen || !slices.Contains(d.sessions, s) {
		return
	}
	if d.bpRes[path] == nil {
		d.bpRes[path] = map[*session]bpResult{}
	}
	d.bpRes[path][s] = bpResult{gen: gen, res: res}
	d.mergeBreakpointsLocked(path)
}

// breakpointChanged は、セッション s の breakpoint の event（reason が changed）で、setBreakpoints の応答で ID が b.ID だった
// ブレークポイントの検証の結果と行を b に替え、印を付け直す（DAP の仕様の Breakpoint Event の「The id attribute is used to find
// the target breakpoint, the other attributes are used as the new values」）。
// vscode-js-debug は、setBreakpoints の応答では verified を false にし、デバッグ対象のスクリプトを読んだ後にこの event で検証を知らせる
// （2026-11-25 に、手元の vscode-js-debug の launch で確かめた）。
func (d *debugger) breakpointChanged(s *session, b breakpoint) {
	d.updateBreakpointResults(s, []int{b.ID}, func(breakpoint) breakpoint { return b })
}

// breakpointsHit は、セッション s が stopped の hitBreakpointIds で知らせた ID のブレークポイントを、検証できたものにする。
// vscode-js-debug の attach は、setBreakpoints の応答で verified を false にしたまま breakpoint の event を送らず、
// そのブレークポイントで止まる（2026-11-25 に、手元の vscode-js-debug で node --inspect のプロセスへ attach して確かめた）。
func (d *debugger) breakpointsHit(s *session, ids []int) {
	d.updateBreakpointResults(s, ids, func(b breakpoint) breakpoint {
		b.Verified = true
		return b
	})
}

// updateBreakpointResults は、セッション s の setBreakpoints の応答のうち、ID が ids のどれかのものを f で替え、印を付け直す。
func (d *debugger) updateBreakpointResults(s *session, ids []int, f func(breakpoint) breakpoint) {
	d.mu.Lock()
	defer d.mu.Unlock()
	for path, byS := range d.bpRes {
		r, ok := byS[s]
		if !ok || r.gen != d.gens[path] {
			continue
		}
		changed := false
		for i := range r.res {
			if r.res[i].ID != 0 && slices.Contains(ids, r.res[i].ID) {
				if !changed {
					r.res = slices.Clone(r.res)
					changed = true
				}
				r.res[i] = f(r.res[i])
			}
		}
		if changed {
			byS[s] = r
			d.mergeBreakpointsLocked(path)
		}
	}
}

// mergeBreakpointsLocked は、path のブレークポイントの印を、セッションごとの応答（今の列の世代のもの）から決め直す。mu を持って呼ぶ。
// どれかのセッションが検証できたものは breakpoint、応答があってどのセッションも検証できなかったものは breakpointUnverified にする
// （vscode-js-debug の親のセッションのように、デバッグ対象を持たないセッションの応答で、子のセッションの検証を消さないため）。
// 応答の行が送った行と違えば、デバッグアダプターが実際に置いた行へ移す。行は、セッションを始めた順に、検証できた応答の行を先に採る。
// 移した結果、ブレークポイントが重なって数が変わったら、列の世代を進める（ほかのセッションの応答の並びと合わなくなるため）。
// 今の世代の応答が 1 つも無ければ、何もしない。
func (d *debugger) mergeBreakpointsLocked(path string) {
	gen := d.gens[path]
	var results [][]breakpoint
	for _, s := range d.sessions {
		if r, ok := d.bpRes[path][s]; ok && r.gen == gen {
			results = append(results, r.res)
		}
	}
	if len(results) == 0 {
		return
	}
	bps := slices.Clone(d.bps[path])
	for i := range bps {
		answered, verified, line, anyLine := false, false, 0, 0
		for _, res := range results {
			if i >= len(res) {
				continue
			}
			answered = true
			if res[i].Verified && !verified {
				verified = true
				line = res[i].Line
			}
			if anyLine == 0 {
				anyLine = res[i].Line
			}
		}
		if !answered {
			continue
		}
		bps[i].state = bpUnverified
		if verified {
			bps[i].state = bpVerified
		}
		if line == 0 {
			line = anyLine
		}
		if line > 0 {
			bps[i].line = fromDAPLine(line, linesStartAt1)
		}
	}
	merged := normalize(bps)
	if len(merged) != len(d.bps[path]) {
		d.gens[path]++
	}
	d.bps[path] = merged
	d.publishLocked(path)
}

// publishLocked は、path のバッファの印（ブレークポイントと実行位置）のすべてを sign/set で送る。
// バッファを開いていなければ何もしない。mu を持って呼ぶ。
//
// 印は、行の昇順のブレークポイントの後に実行位置を並べる。1 つの行に複数の印があるときの表示の優先順位は本体が決める（基本設計 6.7）。
func (d *debugger) publishLocked(path string) {
	// ブレークポイントの区画も作り直す（ブレークポイントの列か検証の印が変わったとき、ここを通る）。
	d.pane.markDirty(secBreakpoints)
	buf, ok := d.buffers[path]
	if !ok {
		return
	}
	signs := []ext.Sign{}
	for _, x := range d.bps[path] {
		kind := ext.SignBreakpoint
		if x.state == bpUnverified {
			kind = ext.SignBreakpointUnverified
		}
		signs = append(signs, ext.Sign{Line: x.line, Kind: kind})
	}
	// 実行位置の印は、止まっているセッションごとに付ける（FR-285）。同じ行に重なれば 1 つにする。
	var execLines []int
	for _, s := range d.sessions {
		if s.exec != nil && s.exec.path == path && !slices.Contains(execLines, s.exec.line) {
			execLines = append(execLines, s.exec.line)
		}
	}
	for _, line := range execLines {
		signs = append(signs, ext.Sign{Line: line, Kind: ext.SignExecutionPoint})
	}
	if err := d.srv.SetSigns(ext.SignSetParams{Buffer: buf.id, Version: buf.version, Signs: signs}); err != nil {
		d.logf("sign/set: %v", err)
	}
}
