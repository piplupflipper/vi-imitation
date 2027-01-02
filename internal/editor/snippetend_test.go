package editor

import (
	"math/rand/v2"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/piplupflipper/vi-imitation/internal/buffer"
	"github.com/piplupflipper/vi-imitation/internal/command"
	"github.com/piplupflipper/vi-imitation/internal/config"
	"github.com/piplupflipper/vi-imitation/internal/editcmd"
	"github.com/piplupflipper/vi-imitation/internal/input"
	"github.com/piplupflipper/vi-imitation/internal/option"
	"github.com/piplupflipper/vi-imitation/internal/snippet"
)

// foreign は、カーソルのあるバッファに、利用者のキーでない 1 つの変更（拡張機能の buffer/edit と同じ経路）を当てる。
func (h *harness) foreign(eds ...buffer.Edit) {
	h.t.Helper()
	h.settle()
	h.e.do(func() {
		bs := h.cur()
		if _, err := h.e.applyExternal(bs, buffer.Transaction{BaseVersion: bs.buf.Version(), Edits: eds}); err != nil {
			h.t.Fatal(err)
		}
	})
}

// at は、行 l のバイト from から to までを text に置き換える編集である。
func at(l, from, to int, text string) buffer.Edit {
	return buffer.Edit{Range: buffer.Range{Start: buffer.Position{Line: l, Byte: from}, End: buffer.Position{Line: l, Byte: to}}, Text: text}
}

// 選んだ状態の入れ子の入力位置が、その端をまたぐ外からの編集で無くなったら、選んだ状態を解く。続けて打った文字は、どの文字も消さない。
// 移動は続き、次の <Tab> は外側の次の入力位置へ移る。
//
// req: FR-494, FR-495
func TestSnippetSelectedStopGone(t *testing.T) {
	for _, tt := range []struct {
		name string
		eds  []buffer.Edit
		want string
	}{
		{"後ろの端をまたぐ", []buffer.Edit{at(0, 2, 7, "WXYZ")}, "a q|WXYZ-"},
		{"前の端をまたぐ", []buffer.Edit{at(0, 1, 3, "WX")}, "aq|WXcd e-"},
		{"前からの置き換えと行頭への字下げ", []buffer.Edit{at(0, 1, 3, "WX"), at(0, 0, 0, "  ")}, "  aq|WXcd e-"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			h := startSession(t, "\n", Config{}, "${1:a ${2:bcd} e}-$3")
			h.keys("i")
			h.expand(1)
			h.steps(sessionStep{"<Tab>", "a [bcd] e-"})
			h.foreign(tt.eds...)
			if got := h.shown(); strings.Contains(got, "[") {
				t.Errorf("編集の後も選んだ状態である: %q", got)
			}
			h.steps(sessionStep{"q", tt.want}, sessionStep{"<Tab>", strings.Replace(tt.want, "|", "", 1) + "|"})
		})
	}
}

// 無作為な本文と外からの編集で、選んだ状態の範囲が、いつも元の文字列（とその中へ入った文字）だけを指すことを、バッファの全体の
// バイトの位置だけで数えた素直な模型と比べる。模型の端をまたぐ編集の後は、選んだ状態が残らない。
//
// req: FR-494, FR-495
func TestSnippetSelectedRandom(t *testing.T) {
	r := rand.New(rand.NewPCG(831, 1)) //nolint:gosec // テストの入力を作るだけで、暗号には使わない
	bodies := []string{
		"${1:a ${2:bcd} e}-$3", "${1:ab${2:cd${3:ef}gh}ij}\n\t${4:kl}", "(${2:x\ny}${1:zw})${3:é全}$0", "${1:p${2:q}${3:r}s}${4:t}$5",
	}
	kept, dropped := 0, 0
	for range 6000 {
		sn, err := snippet.Parse(bodies[r.IntN(len(bodies))])
		if err != nil {
			t.Fatal(err)
		}
		b := buffer.New("top\n12  34\nend\n")
		bs := &bufferState{buf: b, state: command.New(b, input.NewParser(input.DefaultKeymap(Operations())), commandOperations())}
		bs.state.SetCursor(buffer.Position{Line: 1, Byte: 3})
		bs.state.Feed(editcmd.Rune('i'))
		(&Editor{}).insertSnippet(bs, sn, 3, 3)
		for range r.IntN(3) {
			bs.jumpSnippet(1)
		}
		s := bs.topSnippet()
		if s == nil || !s.selected {
			continue
		}
		off := func(p buffer.Position) int {
			n := p.Byte
			for l := range p.Line {
				n += len(b.Line(l)) + 1
			}
			return n
		}
		lo, hi := off(s.stops[s.cur].start), off(s.stops[s.cur].end)
		cut := false
		for range 1 + r.IntN(3) {
			var eds []buffer.Edit
			for range 1 + r.IntN(2) {
				l := r.IntN(b.LineCount())
				line := b.Line(l)
				from := r.IntN(len(line) + 1)
				to := from + r.IntN(min(len(line)-from, 6)+1)
				ed := at(l, from, to, []string{"", "W", "XY", "  ", "\n", "Z\nV"}[r.IntN(6)])
				if len(eds) > 0 && l >= eds[0].Range.Start.Line {
					break // 2 つ目は、位置がずれない前の行だけにする
				}
				eds = append(eds, ed)
			}
			flat := make([][3]int, len(eds))
			for i, ed := range eds {
				flat[i] = [3]int{off(ed.Range.Start), off(ed.Range.End), len(ed.Text)}
			}
			ch, err := b.Apply(buffer.Transaction{BaseVersion: b.Version(), Edits: eds})
			if err != nil {
				continue // 文字の途中
			}
			bs.foreignEdit = ch.After
			bs.shiftSnippets(ch)
			bs.state.ShiftPositions(func(p buffer.Position) (buffer.Position, bool) { return shiftKept(p, ch.Edits) })
			for _, f := range flat {
				x, y, n := f[0], f[1], f[2]
				switch {
				case x >= lo && y <= hi: // 中（端へ入った文字を含む）
					hi += n - (y - x)
				case y <= lo:
					lo, hi = lo+n-(y-x), hi+n-(y-x)
				case x >= hi:
				default:
					cut = true
				}
			}
		}
		top := bs.topSnippet()
		hl := bs.snippetHighlights()
		ed, ok := bs.takeSnippetText()
		if ok != (len(hl) == 1) {
			t.Fatalf("色 %v と、打つと消えるか %v が違う", hl, ok)
		}
		if !ok {
			dropped++
			continue
		}
		kept++
		st := top.stops[top.cur]
		if cut || off(st.start) != lo || off(st.end) != hi || off(bs.state.Cursor()) != lo ||
			ed.After != len([]rune(b.Text()[lo:hi])) {
			t.Fatalf("選んだ範囲 [%d, %d)、模型 [%d, %d)、またいだか %v、消す文字 %d\n%q", off(st.start), off(st.end), lo, hi, cut, ed.After, b.Text())
		}
	}
	if kept < 500 || dropped < 500 {
		t.Errorf("試験の偏り: 残った %d 回、解けた %d 回", kept, dropped)
	}
}

// 入れた本文の外の文字を利用者が書き換えたら、編集の後のカーソルが本文の端にあっても、移動を終える。本文の中の端の編集では終えない。
//
// req: FR-495
func TestSnippetEditsAtBoundary(t *testing.T) {
	for _, tt := range []struct {
		name, body string
		steps      []sessionStep
	}{
		{"本文の前を <BS> で消す", "$1-$2-", []sessionStep{{"<BS>", "foo|--=bar"}, {"<Tab>", "foo\t|--=bar"}}},
		{"戻って打っても続かない", "$1-$2-", []sessionStep{{"<BS>x<Tab>", "foox\t|--=bar"}}},
		{"本文の後ろを <Del> で消す", "$1-$2-", []sessionStep{{"<Right><Right><Del><Tab>", "foo --\t|bar"}}},
		{"<C-w> で前の語まで消す", "$1-$2-", []sessionStep{{"<C-w><Tab>", "\t|--=bar"}}},
		{"最初の入力位置で打つ", "$1-$2-", []sessionStep{{"x<Tab>", "foo x-|-=bar"}}},
		{"打った文字を消す", "$1-$2-", []sessionStep{{"xy<BS><BS>", "foo |--=bar"}, {"<Tab>", "foo -|-=bar"}}},
		{"改行を打って消す", "$1-$2-", []sessionStep{{"x<CR><BS><BS><Tab>", "foo -|-=bar"}}},
		{"終わりの入力位置の中身を消す", "$1-$2", []sessionStep{{"<Tab>", "foo -|=bar"}}}, // 着いた時点で終わる
		{"終わりの手前の入力位置の中身を消す", "$1-$2$3", []sessionStep{
			{"<Tab>xy<BS><BS>", "foo -|=bar"},
			{"<S-Tab>", "foo |-=bar"},
		}},
		{"既定の文字列を消す", "${1:ab}-$2-", []sessionStep{{"<BS>", "foo |--=bar"}, {"<Tab>", "foo -|-=bar"}}},
		{"終わりの既定の文字列を消す", "$1-${2:ab}$3", []sessionStep{{"<Tab><Del>", "foo -|=bar"}, {"<S-Tab>", "foo |-=bar"}}},
		{"終わりに貼り付ける文字は本文の中", "$1-$2$3", []sessionStep{{"<Tab>z<S-Tab>", "foo |-z=bar"}}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			h := startSession(t, "foo =bar\n", Config{
				KeymapActions: map[string]map[string]string{"insert": {"<C-w>": "insert.delete-prev-word"}},
			}, tt.body)
			h.keys("ea<Right>")
			h.expand(1)
			h.steps(tt.steps...)
		})
	}
}

// 内側のスニペットの範囲の外で、外側の範囲の中へ出たら、内側の移動だけを終える。外側の外へ出たら、どちらも終える。
//
// req: FR-495
func TestSnippetNestedLeave(t *testing.T) {
	start := func() *harness {
		h := startSession(t, "-\n", Config{}, "($1;$2)", "{$1:$2}")
		h.keys("A")
		h.expand(1)
		h.expand(2)
		return h
	}
	// 内側の始まりの 1 つ前（外側の始まりちょうど）へ出て戻ると、内側は終わっていて、<Tab> は外側の次へ移る。
	h := start()
	h.steps(sessionStep{"a<Left><Left><Left>", "-|({a:};)"}, sessionStep{"<Right><Right><Tab>", "-({a:};|)"})
	h = start()
	h.steps(sessionStep{"a<Right><Right><Right>", "-({a:};|)"}, sessionStep{"<Left><Left><Tab>", "-({a:};|)"})
	// 内側の終わりちょうどは、内側の中である。
	h = start()
	h.steps(sessionStep{"a<Right><Right>", "-({a:}|;)"}, sessionStep{"<Tab>", "-({a:|};)"})
	// 外側の外へ出たら、どちらも終わる。
	h = start()
	h.steps(sessionStep{"a<Left><Left><Left><Left>", "|-({a:};)"}, sessionStep{"<Right><Right><Right><Tab>", "-({\t|a:};)"})
	// 内側の外で、外側の中を編集しても、内側だけが終わる。
	h = start()
	h.steps(sessionStep{"a<Left><Left><BS>", "-|{a:};)"}, sessionStep{"<Right><Tab>", "-{a:};|)"})
}

// カーソルを本文の外へ動かした後の <Tab> は、その行の字下げになる。マウスのクリックで動かしたときも同じで、本文の中のクリックでは
// 終わらない。マクロと、書き直して取り込み直したマクロは、打ったときと同じ本文を作る。
//
// req: FR-495, FR-426
func TestSnippetLeaveByCursor(t *testing.T) {
	h := startSession(t, "\nlong line\nlast\n", Config{}, "($1)($2)")
	h.keys("qai")
	h.expand(1)
	h.steps(sessionStep{"x<Down><Down><Home>", "(x)()\nlong line\n|last"}, sessionStep{"<Tab>y", "(x)()\nlong line\n\ty|last"})
	h.keys("<Esc>q")
	h.settle()
	h.e.do(func() {
		r, _ := h.cur().state.Registers().Get('a')
		h.cur().state.Registers().Set('b', command.Register{Text: r.Text})
	})
	h.keys("uu")
	h.settle()
	if got := h.text(); got != "\nlong line\nlast" {
		t.Fatalf("uu の後 = %q", got)
	}
	for _, m := range []string{"@a", "@b"} {
		h.keys("gg" + m)
		h.settle()
		if got := h.text(); got != "(x)()\nlong line\n\tylast" {
			t.Errorf("%s = %q", m, got)
		}
		h.keys("u")
		h.settle()
	}

	h = startSession(t, "\nlong line\n", Config{}, "($1)($2)")
	h.keys("i")
	h.expand(1)
	h.click(1, 3) // 1 行目（画面の先頭はタブの行）の、2 つ目の ( の上
	h.steps(sessionStep{"", "()(|)\nlong line"}, sessionStep{"<Left><Left><Tab>", "()(|)\nlong line"})
	h = startSession(t, "\nlong line\n", Config{}, "($1)($2)")
	h.keys("i")
	h.expand(1)
	h.click(2, 4)
	h.steps(sessionStep{"", "()()\nlong| line"}, sessionStep{"<Tab>", "()()\nlong\t| line"})
}

// 拡張機能の編集は、本文の外を書き換えても移動を終えない。カーソルが本文の端にあるときも、端にちょうど入った文字も同じである。
// 補完で入れた候補の追加の編集（import の行）も、本文の外の利用者の編集に数えない。
//
// req: FR-495, FR-424
func TestSnippetForeignOutside(t *testing.T) {
	h := startSession(t, "ab \n", Config{}, "$1-$2-")
	h.keys("A")
	h.expand(1)
	h.foreign(at(0, 0, 2, "XYZ"))
	h.steps(sessionStep{"", "XYZ |--"})
	h.foreign(at(0, 3, 4, "")) // 本文のすぐ前の文字を消す
	h.steps(sessionStep{"", "XYZ|--"})
	h.foreign(at(0, 5, 5, "T")) // 本文の終わりに入る
	h.foreign(at(0, 3, 3, "S")) // カーソルのある、本文の始まりに入る
	h.steps(sessionStep{"", "XYZS|--T"}, sessionStep{"<Tab>", "XYZS-|-T"})

	dir := writeFiles(t, map[string]string{"s.json": `{"s": {"prefix": "s1", "body": "( $1 ;$2)"}}`})
	h = startInsertComplete(t, "\n", Config{Snippets: []config.SnippetSource{{Path: filepath.Join(dir, "s.json"), FileTypes: []string{"compft"}}}})
	h.eventually("スニペットの読み込み", func() bool { return h.e.insertComplete.snippets != nil })
	h.keys("i")
	h.expand(1)
	h.keys("zzi")
	h.waitIMenu("zzimport")
	h.steps(sessionStep{"<Tab><CR>", "import zz\n( zzimport| ;)"}, sessionStep{"<Tab>", "import zz\n( zzimport ;|)"})
	// 解決を待ってから入れる候補（確定のキーの外で入る）も同じである。
	h.keys("<Esc>o")
	h.expand(1)
	h.keys("my_fun")
	h.waitIMenu("my_function")
	h.steps(sessionStep{"<Tab><CR>", "from m import my_function\nimport zz\n( zzimport ;)\n( my_function| ;)"},
		sessionStep{"<Tab>", "from m import my_function\nimport zz\n( zzimport ;)\n( my_function ;|)"})
}

// 別の client が、見比べの dp でこのバッファを書き換えても、本文の外なら移動は続く。本文を消したら終わる。
//
// req: FR-495, FR-101
func TestSnippetOtherClient(t *testing.T) {
	dir := writeFiles(t, map[string]string{
		"a.md": "one\ntwo\n", "b.md": "zero\nONE\ntwo\n", "s.json": `{"s": {"prefix": "s1", "body": "($1)\n($2)\n($3)"}}`,
	})
	calls := make(chan diffCall, 1)
	h := start(t, Config{
		WorkDir: dir, SplitPane: recordSplit(calls),
		Snippets: []config.SnippetSource{{Path: filepath.Join(dir, "s.json"), FileTypes: []string{"markdown"}}},
	}, "a.md")
	h.eventually("スニペットの読み込み", func() bool { return h.e.insertComplete.snippets != nil })
	h.e.do(func() { h.clients()[0].info = ClientInfo{ID: 1, Pane: "%1"} })
	h.keys(":diffsplit b.md<CR>")
	h.settle()
	var call diffCall
	select {
	case call = <-calls:
	case <-time.After(5 * time.Second):
		t.Fatal(":diffsplit がペインを開かない")
	}
	b := h.attach(ClientInfo{ID: 2, Pane: "%2", WorkDir: dir, Files: []string{call.file}, Env: call.env()})
	h.settle()

	h.keys("Go")
	h.expand(1)
	h.keys("x")
	h.settle()
	b.keys("ggdp")
	h.eventually("dp", func() bool { return strings.HasPrefix(h.bufferTextInLoop("a.md"), "zero\n") })
	h.steps(sessionStep{"<Tab>y", "zero\nONE\ntwo\n(x)\n(y|)\n()"})
	b.keys("GccTWO<Esc>") // two と本文の 3 行が、1 つの差分になる
	h.eventually("差分の計算", func() bool {
		return len(h.e.diff.sessions[0].res.Hunks) == 1 && h.bufferTextInLoop("b.md") == "zero\nONE\nTWO"
	})
	b.keys("dp")
	h.eventually("dp で消す", func() bool { return h.bufferTextInLoop("a.md") == "zero\nONE\nTWO" })
	h.keys("<Tab>")
	h.settle()
	if got := h.bufferText("a.md"); strings.ReplaceAll(got, "\t", "") != "zero\nONE\nTWO" || strings.Count(got, "\t") != 1 {
		t.Errorf("本文が消えた後の <Tab> = %q", got)
	}
}

// bufferTextInLoop は、bufferText の、イベントループの中（eventually の cond）で呼ぶ形である。
func (h *harness) bufferTextInLoop(name string) string {
	for _, bs := range h.e.bufs {
		if filepath.Base(bs.path) == name {
			return bs.buf.Text()
		}
	}
	return "<none>"
}

// 中身を替える操作の後は、移動を終える。:e! で読み直した後に入ったインサートモード、インサートモードの間の外での変更の読み直し、
// 別の版のバッファへの差し替え（replaceBuffer）で、前の本文の入力位置へ移らない。
//
// req: FR-495
func TestSnippetReload(t *testing.T) {
	h := startSession(t, "ab\n\n", Config{}, "($1)($2)", "($1\nmid\n$2)")
	h.keys("ji")
	h.expand(1)
	h.steps(sessionStep{"x<Esc>:e!<CR>", "ab\n|"}, sessionStep{"i<Tab>", "ab\n\t|"})

	h.keys("<Esc>o")
	h.expand(1)
	h.steps(sessionStep{"x", "ab\n\t\n(x|)()"})
	h.e.do(func() { h.e.reloadFromDisk(h.cur(), buffer.New("AB\n\t\n(x)()\n")) })
	h.steps(sessionStep{"<Tab>", "AB\n\t\n(x\t|)()"})
	// 本文の中の、入力位置の無い行だけが変わった読み直しでも終わる。
	h.keys("<Esc>o")
	h.expand(2)
	h.steps(sessionStep{"x", "AB\n\t\n(x\t)()\n(x|\nmid\n)"})
	h.e.do(func() { h.e.reloadFromDisk(h.cur(), buffer.New("AB\n\t\n(x\t)()\n(x\nMID\n)\n")) })
	h.steps(sessionStep{"<Tab>", "AB\n\t\n(x\t)()\n(x\t|\nMID\n)"}, sessionStep{"<Esc>3dd", "AB\n\t\n|(x\t)()"})

	h.keys("<Esc>o")
	h.expand(1)
	h.steps(sessionStep{"x", "AB\n\t\n(x\t)()\n(x|)()"})
	h.e.do(func() {
		bs := h.cur()
		h.e.replaceBuffer(bs, buffer.New("new\n"))
		if bs.snips != nil || bs.foreignEdit != 0 {
			t.Errorf("差し替えた後も移動の状態が残る: %d 個、%d", len(bs.snips), bs.foreignEdit)
		}
	})
}

// 閉じた範囲をまたぐ移動。本文の中の閉じた範囲の入力位置へ移ると、その範囲を開く。矢印で本文の外の閉じた範囲へ出たら、範囲を開き、
// 移動は終わる。
//
// req: FR-495, FR-468
func TestSnippetFold(t *testing.T) {
	closeAll := func(h *harness) {
		h.foldBraces()
		h.e.do(func() {
			h.cur().folds.CloseAll()
			h.cur().folds.Reveal(h.cur().state.Cursor().Line)
		})
	}
	h := startSession(t, "f {\n1\n}\n\ng {\n2\n}\n", Config{}, "($1)($2)", "$1\nk {\n$2\n}")
	h.keys("3ji")
	h.expand(1)
	closeAll(h)
	h.checkFold("本文の前後を閉じた", "#--.#--")
	h.steps(sessionStep{"x<Down><Home>", "f {\n1\n}\n(x)()\n|g {\n2\n}"}, sessionStep{"<Tab>", "f {\n1\n}\n(x)()\n\t|g {\n2\n}"})
	h.checkFold("<Down> の後", "#--....")

	h = startSession(t, "\n", Config{}, "", "$1\nk {\n$2\n}")
	h.keys("i")
	h.expand(2)
	closeAll(h)
	h.checkFold("本文の中を閉じた", ".#--")
	h.steps(sessionStep{"x<Tab>y", "x\nk {\ny|\n}"})
	h.checkFold("<Tab> の後", "....")
}

// 確定で置き換える範囲が、字下げの中で始まるか、空白を含んでも、範囲の外の文字を消さない（言語サーバーの候補の範囲。#821）。
//
// req: FR-494
func TestInsertSnippetRange(t *testing.T) {
	sn, err := snippet.Parse("[$1]")
	if err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		line       string
		start, end int
		want       string
	}{
		{"    ab", 2, 6, "  []"},
		{"    ", 0, 4, "[]"},
		{"\t ab c", 1, 6, "\t[]"},
		{"　é ab", 3, 8, "　[]"},
	} {
		b := buffer.New("top\n" + tt.line + "\nend\n")
		bs := &bufferState{buf: b, state: command.New(b, input.NewParser(input.DefaultKeymap(Operations())), commandOperations())}
		bs.state.SetCursor(buffer.Position{Line: 1})
		bs.state.Feed(editcmd.Rune('A'))
		(&Editor{}).insertSnippet(bs, sn, tt.start, tt.end)
		if got := b.Text(); got != "top\n"+tt.want+"\nend" {
			t.Errorf("%q の [%d, %d) = %q", tt.line, tt.start, tt.end, got)
		}
	}
}

// 回数付きの 3i の制限（基本設計 6.3 の 2/2）。カーソルが本文の途中にあるまま抜けると、2 回目からの本文はカーソルの位置に入る。
// 本文の終わりまで移ってから抜ければ、続けて並ぶ。
//
// req: FR-494
func TestSnippetCount(t *testing.T) {
	for _, tt := range []struct{ keys, want string }{
		{"x<Esc>", "<x<x<x>>>"},
		{"x<End><Esc>", "<x>"}, // カーソルキーで入力を区切ると、回数の分は入らない
	} {
		h := startSession(t, "\n", Config{}, "<$0>")
		h.keys("3i")
		h.expand(1)
		h.keys(tt.keys)
		h.settle()
		if got := h.text(); got != tt.want {
			t.Errorf("$0 が途中の本文の %s = %q, want %q", tt.keys, got, tt.want)
		}
	}
	h := startSession(t, "\n", Config{Options: map[string]option.Value{option.IndentAuto: option.BoolValue(true)}}, "<$1>")
	h.keys("3i")
	h.expand(1)
	h.keys("x<Tab><Esc>")
	h.settle()
	if got := h.text(); got != "<x><x><x>" {
		t.Errorf("終わりまで移った 3i = %q", got)
	}
}
