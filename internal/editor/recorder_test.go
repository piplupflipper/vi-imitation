package editor

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/piplupflipper/vi-imitation/internal/buffer"
	"github.com/piplupflipper/vi-imitation/internal/command"
)

// この節は、マクロの記録の途中で、キーを受けるバッファか client が替わったときの、記録の中身を確かめる（#1281）。
// 記録している途中のマクロは client ごとに持つ（clientView.recorder）。以下の A と B は、別のファイルを開いた 2 つの編集の client で、
// P は、A が開いたペインの部品の client である。

// recScene は、A、B、P で順にキーを打つ場面である。レジスター a と b には、始めに old を入れておく。
type recScene struct {
	name string
	// files は A が開くファイルである。最後のファイルがカーソルのあるタブになる。B は b.txt を開く。
	files []string
	pane  bool // 始めに A がペインを開く
	// steps は、"A qax" のように、打つ client とキーを並べたものである。キーでない操作は recScene.step にある。
	steps []string
	// a と b は、終わった後のレジスター a と b である。
	a, b string
	// recording は、画面に recording を出している client である（A、B、P の順に並べる）。
	recording string
}

// recRun は、場面を動かしている間の client である。
type recRun struct {
	h     *harness
	dir   string
	calls *muxCalls
	split chan splitCall
	b, c  *peer // c は、後から繋いだ client である
	pane  *compPeer
}

// step は、1 つの操作を行い、終わるまで待つ。
func (r *recRun) step(t *testing.T, s string) {
	t.Helper()
	who, keys, _ := strings.Cut(s, " ")
	switch who {
	case "A":
		r.h.keys(keys)
	case "B":
		r.b.keys(keys)
	case "C":
		r.c.keys(keys)
	case "P":
		r.pane.keys(keys)
	case "Aの切断":
		n := 0
		r.h.e.do(func() { n = len(r.h.clients()) })
		r.h.term.closeInput()
		r.h.eventually("A を外す", func() bool { return len(r.h.clients()) == n-1 })
	case "Cの接続": // keys のファイルを開く client を繋ぐ
		r.c = r.h.attach(ClientInfo{ID: 3, Files: []string{filepath.Join(r.dir, keys)}})
	case "分割の接続": // :tab.split のペインの client を繋ぐ
		r.c = r.h.attachSplit(waitSplitCall(t, r.split), 3, "%3")
	case "Bのタブの置き換え": // A を読み込んでいる間に、B のカーソルのあるタブの中身を置き換える（buffer/update と同じ）
		r.h.e.do(func() {
			bs := r.h.e.viewOf(r.h.clientOf(r.b.term)).cur
			r.h.e.withView(r.h.clientOf(r.h.term), func(e session) { e.replaceBuffer(bs.bufferState, buffer.New("new\nnew\n")) })
		})
	default:
		t.Fatalf("unknown step %q", s)
	}
	r.h.settle()
}

func (sc recScene) run(t *testing.T) {
	r := &recRun{calls: &muxCalls{}, split: make(chan splitCall, 1)}
	text := strings.Repeat("abcabc\n", 8)
	r.dir = writeFiles(t, map[string]string{"a.txt": text, "a2.txt": text, "b.txt": text})
	cfg := Config{
		WorkDir: r.dir, Extensions: fakeSpecs(t),
		FocusPane: func(string, string) error { return nil },
		SplitPane: func(from, file, _, token string, opts SplitOptions) error {
			r.split <- splitCall{from: from, file: file, token: token, opts: opts}
			return nil
		},
	}
	r.calls.config(&cfg)
	r.h = start(t, cfg, sc.files...)
	r.h.e.do(func() {
		r.h.clients()[0].info = ClientInfo{ID: 1, Pane: "%1", WorkDir: r.dir}
		for _, n := range "ab" {
			r.h.e.shared.Registers().Set(n, command.Register{Text: "old"})
		}
	})
	r.b = r.h.attach(ClientInfo{ID: 2, Pane: "%2", WorkDir: r.dir, Files: []string{filepath.Join(r.dir, "b.txt")}})
	if sc.pane {
		r.h.keys(":fake.pane tree<CR>")
		r.h.eventually("OpenPane", func() bool { _, ok := r.calls.last(true); return ok })
		call, _ := r.calls.last(true)
		r.h.waitPaneOpened(call.view)
		r.pane = r.h.attachComponent(call.view, true)
		r.pane.waitScreen("▸ dir")
	}
	for _, s := range sc.steps {
		r.step(t, s)
	}
	reg := map[rune]string{}
	r.h.e.do(func() {
		for _, n := range "ab" {
			v, _ := r.h.e.shared.Registers().Get(n)
			reg[n] = v.Text
		}
	})
	if reg['a'] != sc.a || reg['b'] != sc.b {
		t.Errorf(`"a = %q, "b = %q, want %q, %q（message %q）`, reg['a'], reg['b'], sc.a, sc.b, r.h.message())
	}
	if got := r.shown(); got != sc.recording {
		t.Errorf("recording を出している client = %q, want %q", got, sc.recording)
	}
}

// shown は、画面に recording を出している、繋いでいる client を、A、B、C、P の順に並べて返す。
func (r *recRun) shown() (names string) {
	add := func(name, screen string) {
		if strings.Contains(screen, "recording @") {
			names += name
		}
	}
	var gone bool
	r.h.e.do(func() { gone = r.h.clientOf(r.h.term) == nil }) // 終わった A の端末には、最後の画面が残っている
	if !gone {
		add("A", r.h.term.screen())
	}
	add("B", r.b.term.screen())
	if r.c != nil {
		add("C", r.c.term.screen())
	}
	if r.pane != nil {
		add("P", r.pane.term.screen())
	}
	return names
}

// 記録は、記録を始めた client のキーだけを、受けるバッファが替わっても続けて入れる。client が終われば、記録を捨ててレジスターを変えない。
//
// req: FR-05, FR-58
func TestRecorderPerClient(t *testing.T) {
	one, two := []string{"a.txt"}, []string{"a2.txt", "a.txt"}
	for _, sc := range []recScene{
		{
			name: "別のバッファへ移る", files: two,
			steps: []string{"A qax:bn<CR>x", "A q"},
			a:     "x:bn\rx", b: "old",
		},
		{
			name: "新しいタブで名前の無いバッファを使い直す", files: two,
			steps: []string{"A qa:tab.new<CR>:e a2.txt<CR>x", "A :bd!<CR>", "A q"},
			a:     ":tab.new\r:e a2.txt\rx:bd!\r", b: "old",
		},
		{
			name: "別の client のキー", files: one,
			steps: []string{"A qax", "B dd", "A l"},
			a:     "old", b: "old", recording: "A",
		},
		{
			name: "2 つの client の記録", files: one,
			steps: []string{"A qax", "B qbdd", "A l", "B jq", "A hq"},
			a:     "xlh", b: "ddj",
		},
		{
			name: "別の client の q は、自分の記録だけを終える", files: one,
			steps: []string{"A qax", "B qbdd", "B q", "A l"},
			a:     "old", b: "dd", recording: "A",
		},
		{
			name: "タブを送る", files: two,
			steps: []string{"A qax:tab.send 2<CR>", "B dd", "A l", "B qbjq", "A q"},
			a:     "x:tab.send 2\rl", b: "j",
		},
		{
			name: "タブを送った後の表示", files: two,
			steps: []string{"A qax:tab.send 2<CR>", "B dd"},
			a:     "old", b: "old", recording: "A",
		},
		{
			name: "全部のタブを送る", files: two,
			steps: []string{"A qax:tab.sendall 2<CR>", "B dd", "B qbjq", "B :bn<CR>k"},
			a:     "old", b: "j",
		},
		{
			name: "入力の途中の client へ送ったタブへ、後から移る", files: two,
			steps: []string{"B i", "A qax:tab.send 2<CR>", "B x<Esc>:b a.txt<CR>dd", "A l", "B qbjq", "A q"},
			a:     "x:tab.send 2\rl", b: "j",
		},
		{
			name: "記録中の client へタブを送る", files: two,
			steps: []string{"B qbj", "A :tab.send 2<CR>", "B kq", "A qaxq"},
			a:     "x", b: "jk",
		},
		{
			name: "両方が記録している間にタブを送る", files: two,
			steps: []string{"A qax", "B qbj", "A :tab.send 2<CR>", "B k", "A lq", "B hq"},
			a:     "x:tab.send 2\rl", b: "jkh",
		},
		{
			name: "タブを新しい client へ切り出す", files: two,
			steps: []string{"A qax:tab.split<CR>", "分割の接続", "C dd", "A l", "C qbjq", "A q"},
			a:     "x:tab.split\rl", b: "j",
		},
		{
			name: "切断", files: one,
			steps: []string{"A qax", "Aの切断", "B j"},
			a:     "old", b: "old",
		},
		{
			name: "切断の後に、残ったバッファを開く", files: one,
			steps: []string{"A qax", "Aの切断", "B :b a.txt<CR>j", "B qbkq"},
			a:     "old", b: "k",
		},
		{
			name: "切断の後に、残ったバッファを新しい client で開く", files: one,
			steps: []string{"A qax", "Aの切断", "Cの接続 a.txt", "C j", "C qbkq"},
			a:     "old", b: "k",
		},
		{
			name: "B が記録している間の、A の切断の後に、残ったバッファを開く", files: one,
			steps: []string{"B qbj", "A qax", "Aの切断", "B :b a.txt<CR>lq"},
			a:     "old", b: "j:b a.txt\rl",
		},
		{
			name: "タブをポップアップへ縮めて戻す", files: two,
			steps: []string{"A qa:popup<CR>j", "B dd", "A <Esc>x", "A q"},
			a:     ":popup\rj\x1bx", b: "old",
		},
		{
			name: "縮めたポップアップの中の記録", files: two,
			steps: []string{"A :popup<CR>qaj", "A :tabopen<CR>x"},
			a:     "old", b: "old", recording: "A",
		},
		{
			name: "縮めたポップアップの中で終える", files: two,
			steps: []string{"A qax:popup<CR>jq", "A <Esc>x"},
			a:     "x:popup\rj", b: "old",
		},
		{
			name: "ヘルプの部品", files: one,
			steps: []string{"A qa:help<CR>j", "B dd", "A <Esc>x", "A q"},
			a:     ":help\rj\x1bx", b: "old",
		},
		{
			name: "ペインの部品のキー", files: one, pane: true,
			steps: []string{"A qax", "P j", "B dd", "P k", "A l", "A q"},
			a:     "xjkl", b: "old",
		},
		{
			name: "ペインの部品で始めて、タブで終える", files: one, pane: true,
			steps: []string{"P qaj", "A x", "A q"},
			a:     "jx", b: "old",
		},
		{
			name: "タブで始めて、ペインの部品で終える", files: one, pane: true,
			steps: []string{"A qax", "P jq", "A l"},
			a:     "xj", b: "old",
		},
		{
			name: "ペインの部品の間の表示は、元の client にだけ出す", files: one, pane: true,
			steps: []string{"P qaj"},
			a:     "old", b: "old", recording: "A",
		},
		{
			name: "記録している間にペインを閉じる", files: one, pane: true,
			steps: []string{"A qax", "P :q<CR>", "A l", "A q"},
			a:     "x:q\rl", b: "old",
		},
		{
			name: "B が A のタブを開こうとして、A のタブが替わる", files: two,
			steps: []string{"A qax", "B :b a2.txt<CR>", "A l", "A q"},
			a:     "xl", b: "old",
		},
		{
			name: "記録している間に、タブの中身を置き換える", files: one,
			steps: []string{"B qbj", "A qax", "Bのタブの置き換え", "B k", "A l", "B q", "A q"},
			a:     "xl", b: "jk",
		},
	} {
		t.Run(sc.name, sc.run)
	}
}

// 補完の候補の解決を待つ間に別のバッファへ移ったら、候補は入れないが、確定のキーを置き換えた列は、移った先で続く記録に残る。
// 移らずに待ちが終われば、候補の文字列が入り、同じ列が記録に残る。
//
// req: FR-05, FR-426
func TestRecorderResolveMoved(t *testing.T) {
	const record = "imy_slo\b\b\b\b\b\bmy_slow\x1bl"
	for _, tt := range []struct {
		moved bool
		text  string // 補完したバッファの中身
	}{{false, "my_slow"}, {true, "my_slo"}} {
		h := startInsertComplete(t, "\n", Config{})
		var from, other *bufView
		h.e.do(func() {
			from = h.cur()
			other = h.e.addTab(h.e.newUnnamedBuffer("other\n"))
		})
		h.keys("qaimy_slo")
		h.waitIMenu("my_slow")
		h.keys("<Tab><CR>")
		h.eventually("解決の待ち", func() bool { return h.clients()[0].resolveWait != nil })
		if tt.moved {
			h.e.do(func() { h.e.enter(other.bufferState) })
		}
		h.settleInsert()
		h.keys("<Esc>lq")
		h.settle()
		var text, reg string
		h.e.do(func() {
			r, _ := h.e.shared.Registers().Get('a')
			text, reg = from.buf.Text(), r.Text
		})
		if text != tt.text || reg != record {
			t.Errorf(`移った=%v: text = %q, "a = %q, want %q, %q`, tt.moved, text, reg, tt.text, record)
		}
	}
}
