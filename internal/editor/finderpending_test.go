package editor

import (
	"strings"
	"testing"
	"time"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/internal/editcmd"
	"github.com/piplupflipper/vi-imitation/internal/exthost"
)

// この節は、ファインダーの一覧が今の入力に答える前に打った <CR>（floatState.pendingSelect）を確かめる（#1243）。

// pendingFinder は、一覧を返さない拡張機能のファインダーである。一覧は、テストが answer で届ける。
type pendingFinder struct {
	*harness
	// seq は、開いた時点の選択の番号（editorExecGrants.seq）である。
	seq uint64
}

// startPendingFinder は、fakeSteps の拡張機能のファインダーを開く。この拡張機能は、入力の変化に一覧を返さない。
func startPendingFinder(t *testing.T) *pendingFinder {
	t.Helper()
	dir := writeFiles(t, map[string]string{"a.txt": "one\ntwo\n"})
	h := start(t, Config{WorkDir: dir, Extensions: []exthost.Spec{fakeStepsSpec(t)}, ReplayTimeout: 30 * time.Second}, "a.txt")
	p := &pendingFinder{harness: h}
	h.keys(":steps.arm fail<CR>") // 再生中の選択（view/selectSync）に、何もせずに応答させる
	return p
}

// answer は、今の入力で始まる項目（read、readonly、write）の一覧を、拡張機能から届いたものとして処理し、選んだ項目を返す。
// 選ばなければ空である。
func (p *pendingFinder) answer() (selected string) {
	p.t.Helper()
	p.settleFinder()
	p.e.do(func() {
		f := p.floatInLoop()
		var items []ext.ViewItem
		for _, name := range []string{"read", "readonly", "write"} {
			if strings.HasPrefix(name, f.bs.buf.Line(0)) {
				items = append(items, ext.ViewItem{ID: name, Label: name})
			}
		}
		before := p.e.execGrants.seq
		p.e.handleEvent(&exthost.ViewUpdate{Extension: f.ext, Params: ext.ViewUpdateParams{
			View: ext.ViewID(f.id), Seq: f.inputSeq, Component: ext.ViewComponent{Kind: ext.ViewFinder, Items: items},
		}})
		if p.e.execGrants.seq != before {
			selected = floatItem(f)
		}
	})
	return selected
}

// settleFinder は、送ったキーをすべて処理するまで待つ。settle と違い、再生の待ちの間も戻る。
func (p *pendingFinder) settleFinder() {
	p.t.Helper()
	p.eventually("キーの処理", func() bool { return p.e.forwarded.Load() == p.sent && p.e.keys.empty() && p.floatInLoop() != nil })
}

// input は、入力の行の中身を返す。
func (p *pendingFinder) input() (s string) {
	p.settleFinder()
	p.e.do(func() { s = p.floatInLoop().bs.buf.Line(0) })
	return s
}

// 一覧が届く前に <CR> を打ち、その後に入力を変えたら、後から打った文字で絞った一覧の項目を選ばずに、やめたことを知らせる。
// 元の文字列に戻したときも、やめる。続けて打った文字は入力に入り、ファインダーは開いたままである。
// 入力を変えなければ、届いた一覧の先頭を選ぶ。
//
// req: FR-106
func TestFinderPendingSelect(t *testing.T) {
	// list は、キーの列の中で、一覧が届くことを表す。
	const list = "|"
	for _, tt := range []struct {
		name, keys string
		// selected は、選ぶ項目である。選ばないなら空である。input は、最後の入力の行の中身である。
		selected, input string
		canceled        bool
	}{
		{"続けて打った文字で別の項目に絞った", "read<CR>only" + list, "", "readonly", true},
		{"空になった一覧を、消して戻した", "readonly<CR>zz" + list + "<BS><BS>" + list, "", "readonly", false},
		{"空になった一覧が届く", "readonly<CR>zz" + list, "", "readonlyzz", true},
		{"元の文字列に戻した", "read<CR>x<BS>" + list, "", "read", true},
		{"一致しない <CR> の後に打ち直した", "zz<CR>" + list + "<BS><BS>read" + list, "", "read", true},
		{"カーソルを動かした", "read<CR><Left><Right><C-n>" + list, "read", "read", false},
		{"何も打たない", "read<CR>" + list, "read", "read", false},
		{"入力を変えた後に、もう一度 <CR> を打った", "read<CR>only<CR>" + list, "readonly", "readonly", false},
		{"やめた後に、もう一度 <CR> を打った", "read<CR>only" + list + "<CR>", "readonly", "readonly", false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			p := startPendingFinder(t)
			p.keys(":steps.do popup=openfinder<CR>")
			p.settleFinder()
			p.e.do(func() { p.seq = p.e.execGrants.seq })
			parts := strings.Split(tt.keys, list)
			for i, keys := range parts {
				if keys != "" {
					p.keysQueued(keys)
				}
				if i == len(parts)-1 {
					break
				}
				if got := p.answer(); got != tt.selected && got != "" {
					t.Errorf("%d 回目の一覧で選んだ項目 = %q, want %q", i+1, got, tt.selected)
				}
			}
			if got := p.input(); got != tt.input {
				t.Errorf("入力の行 = %q, want %q", got, tt.input)
			}
			p.e.do(func() {
				switch selections := p.e.execGrants.seq - p.seq; {
				case tt.selected == "" && selections != 0:
					t.Errorf("選ばないはずの項目を %d 回選んだ", selections)
				case tt.selected != "" && (selections != 1 || floatItem(p.floatInLoop()) != tt.selected):
					t.Errorf("選んだ回数 = %d, 項目 = %q, want 1 回、%q", selections, floatItem(p.floatInLoop()), tt.selected)
				}
				if got := p.messageInLoop().Text == selectCanceled; got != tt.canceled {
					t.Errorf("メッセージの行 = %q, やめた知らせ = %v, want %v", p.messageInLoop().Text, got, tt.canceled)
				}
			})
		})
	}
}

// 再生中の <CR> は、一覧が届くまで再生を止めるので、マクロの続きの文字は、<CR> で選ぶ項目を変えない。やめた知らせも出ない。
//
// req: FR-19, FR-106
func TestFinderPendingSelectInReplay(t *testing.T) {
	p := startPendingFinder(t)
	p.setMacro(":steps.do popup=openfinder\rread\ronly")
	p.keys("@a")
	p.eventually("一覧の待ち", func() bool { f := p.floatInLoop(); return p.e.replayPending() && f != nil && f.pendingSelect })
	if got := p.input(); got != "read" {
		t.Errorf("待つ間の入力の行 = %q, want %q", got, "read")
	}
	if got := p.answer(); got != "read" {
		t.Errorf("選んだ項目 = %q, want %q", got, "read")
	}
	p.waitReplayStopped(t)
	if got := p.input(); got != "readonly" {
		t.Errorf("再生の後の入力の行 = %q, want %q", got, "readonly")
	}
	if got := p.answer(); got != "" {
		t.Errorf("再生の後に届いた一覧で %q を選んだ", got)
	}
	if got := p.message(); got == selectCanceled {
		t.Errorf("再生の後のメッセージの行 = %q", got)
	}
}

// 標準のファインダーのコマンドの一覧で、read<CR>only を続けて打っても、:readonly を実行しない。もう一度 <CR> を打つと実行する。
//
// req: FR-106, FR-107
func TestStandardFinderPendingSelect(t *testing.T) {
	spec := buildFinder(t)
	dir := writeFiles(t, map[string]string{"a.txt": "one\n"})
	h := start(t, Config{WorkDir: dir, Extensions: []exthost.Spec{spec}}, "a.txt")
	h.keys("<Space>fc")
	h.eventually("コマンドの一覧", func() bool { return finderText(h.e) != "" })
	h.settle()
	var pending bool
	h.e.do(func() { // 一覧が届く前に、すべてのキーを処理する
		c := h.clients()[0]
		for _, k := range editcmd.MustParseKeys("read<CR>only") {
			h.e.keys.push(keyInput{c: c, key: k})
		}
		for !h.e.keys.empty() {
			h.e.handleKeys()
		}
		pending = h.floatInLoop().pendingSelect
	})
	if !pending {
		t.Fatal("<CR> が一覧を待っていない（試験の前提が崩れた）")
	}
	h.eventually("readonly で絞った一覧", func() bool {
		f := h.floatInLoop()
		return f == nil || f.listSeq >= f.inputSeq
	})
	h.e.do(func() {
		f := h.floatInLoop()
		if f == nil || f.bs.buf.Line(0) != "readonly" || h.messageInLoop().Text != selectCanceled {
			t.Errorf("<CR> の後に入力を変えたのに、項目を選んだ（message=%q）", h.messageInLoop().Text)
		}
	})
	if t.Failed() {
		return
	}
	h.keys("<CR>")
	h.eventually("実行した :readonly", func() bool { return h.floatInLoop() == nil && h.cur().buf.ReadOnly() })
}
