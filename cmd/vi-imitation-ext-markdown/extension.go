package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"sync"
	"unsafe"

	sitter "github.com/tree-sitter/go-tree-sitter"

	"github.com/piplupflipper/vi-imitation/cmd/vi-imitation-ext-markdown/internal/grammar/block"
	"github.com/piplupflipper/vi-imitation/cmd/vi-imitation-ext-markdown/internal/grammar/inline"
	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/ext/server"
)

// toggleCommand は、描画を切り替えるコマンドの ID である（render-markdown.nvim の :RenderMarkdown toggle）。
const toggleCommand = "markdown.render.toggle"

// minAPIVersion は、範囲に直に色を付けられ（ext.Decoration.Attr）、仮想テキスト（virtualText/set）を出せる本体の拡張機能 API の版である。
// これより古い本体には送らない。
const minAPIVersion = "0.19.0"

// fileType は、描く対象のファイルの種類である（本体が .md のファイルに付ける種類。宣言ファイルの起動の契機と同じ）。
const fileType = "markdown"

// defaultRows は、窓の知らせがまだ無いバッファについて描く行の数である。
const defaultRows = 200

// rangeMargin は、描く行の範囲を、窓に見えている行の上と下に広げる行の数の下限である（rangeOf）。
const rangeMargin = 100

// windowState は、1 つの窓の最後の知らせである。
type windowState struct {
	buffer           ext.BufferID
	mode             ext.Mode
	diff             bool
	top, bottom      int
	rows, cols, left int
}

// job は、まだ処理していない、1 つのバッファへの指示である。
// ループ（Server がメッセージを処理する goroutine）が積み、解析の goroutine が取り出す。
// 取り出す前に同じバッファの指示が続けて届いたら、1 つの job にまとめる。
type job struct {
	// reset は、全文から解析し直すための複製である。nil なら、解析の goroutine が持つ文書に edits を適用する。
	reset *server.Buffer
	// edits は、reset（nil なら前回の処理）の後に届いた buffer/change の編集を、届いた順に並べたものである。
	edits []ext.Edit
	// latest は、最後に届いた全文か差分の後の複製である。edits を適用できなかったときに全文から解析し直すのに使う。
	latest *server.Buffer
	// version は、edits をすべて適用した後のバージョン番号である。
	version ext.Version
	// view は、描くときの窓の条件である。
	view view
	// enabled は、描画が有効か（コマンドで切り替える）である。
	enabled bool
	// drop は、文書を捨てることを表す。
	drop bool
}

// extension は、markdown の描画の拡張機能である。
//
// 仕事は 2 つの goroutine に分ける（dev-cycle の skill の 2.2 と、tree-sitter の拡張機能の highlighter と同じ形）。
//
//   - フック（buffer/open、buffer/change、buffer/close、window/change、コマンド）は、ext/server のメッセージを処理する goroutine
//     （ループ）から呼ばれる。ループは、バッファの複製と編集と窓の条件を job に積んで、解析の goroutine を起こすだけにする
//   - 解析の goroutine（work）は、job を取り出し、編集を構文木に適用し、解析し直して描き、decoration/set と virtualText/set を送る。
//     解析の間に同じバッファの job が溜まれば、次の 1 回でまとめて処理し、途中の結果は送らない
type extension struct {
	srv *server.Server
	log *log.Logger
	// setDecorations、setVirtualTexts、notify は、本体へ送る関数である。srv のメソッドを入れる。
	setDecorations  func(ext.DecorationSetParams) error
	setVirtualTexts func(ext.VirtualTextSetParams) error
	notify          func(ext.MessageLevel, string) error

	// cfg は、initialize で入れ、その後は変えない。
	cfg *config

	// 以下はループだけが触る。
	// problems は、設定の誤りである。最初の buffer/open で知らせる。
	problems []string
	// supported は、本体が minAPIVersion 以降かである。warnedOld は、古い本体を知らせたかである。
	supported, warnedOld bool
	// enabled は、描画が有効か（設定の enabled で始まり、コマンドで切り替える）である。
	enabled bool
	// buffers は、描く対象のバッファと、そのバッファについて最後に積んだ窓の条件である。
	buffers map[ext.BufferID]view
	// windows は、窓ごとの最後の知らせである。
	windows map[ext.WindowID]windowState

	mu sync.Mutex
	// pending は、まだ取り出されていない job である。mu で守る。
	pending map[ext.BufferID]*job
	// busy は、解析の goroutine が job を処理している間 true である。mu で守る。
	busy bool
	wake chan struct{}
	stop chan struct{}
	done chan struct{}

	// 以下は解析の goroutine だけが触る。
	docs map[ext.BufferID]*docState
	rend *renderer
}

// docState は、解析の goroutine が持つ、1 つのバッファの文書と、送った結果の状態である。
type docState struct {
	doc *document
	// version は、doc のもとのバッファのバージョン番号である。
	version ext.Version
	// shown は、最後に送った一覧が空でないかである。描かない間に空の一覧を続けて送らないために使う。
	shown bool
}

// newExtension は、フックを登録した拡張機能を作り、解析の goroutine を動かし始める。終わったら close を呼ぶ。
func newExtension() *extension {
	x := &extension{
		srv:     server.New(),
		log:     log.New(os.Stderr, "vi-imitation-ext-markdown: ", log.LstdFlags),
		cfg:     defaultConfig(),
		enabled: true,
		buffers: map[ext.BufferID]view{},
		windows: map[ext.WindowID]windowState{},
		pending: map[ext.BufferID]*job{},
		wake:    make(chan struct{}, 1),
		stop:    make(chan struct{}),
		done:    make(chan struct{}),
		docs:    map[ext.BufferID]*docState{},
	}
	x.srv.ErrorLog = x.log
	x.setDecorations = x.srv.SetDecorations
	x.setVirtualTexts = x.srv.SetVirtualTexts
	x.notify = x.srv.ShowMessage
	x.rend = &renderer{cfg: x.cfg, inl: newInlineParser(newParser(inline.Language))}
	x.srv.OnInitialize(func(_ context.Context, e *server.InitializeEvent) error {
		x.cfg, x.problems = parseSettings(e.Settings)
		x.rend.cfg = x.cfg
		x.enabled = x.cfg.enabled
		x.supported = !ext.VersionLess(e.APIVersion, minAPIVersion)
		return nil
	})
	x.srv.OnBufferOpen(func(_ context.Context, e *server.BufferOpenEvent) { x.open(e.Buffer) })
	x.srv.OnBufferChange(func(_ context.Context, e *server.BufferChangeEvent) { x.change(e) })
	x.srv.OnBufferClose(func(_ context.Context, e *server.BufferCloseEvent) { x.closeBuffer(e.Buffer) })
	x.srv.OnWindowChange(func(_ context.Context, e *server.WindowChangeEvent) { x.windowChanged(e.Params) })
	x.srv.Command(toggleCommand, func(context.Context, *server.Buffer, *ext.CommandExecuteParams) (ext.CommandExecuteResult, error) {
		x.toggle()
		return ext.CommandExecuteResult{OK: true}, nil
	})
	go x.work()
	return x
}

// newParser は、文法 language を設定したパーサーを作る。同梱の文法の ABI の版は go-tree-sitter が受け付ける範囲にある（grammar パッケージの doc）ので、
// 設定に失敗したら panic する。
func newParser(language func() unsafe.Pointer) *sitter.Parser {
	p := sitter.NewParser()
	if err := p.SetLanguage(sitter.NewLanguage(language())); err != nil {
		panic(fmt.Sprintf("tree-sitter-markdown: %v", err))
	}
	return p
}

// close は、解析の goroutine を止めて終わりを待ち、構文木とパーサーの C のメモリを解放する。Serve が戻った後に呼ぶ。
func (x *extension) close() {
	close(x.stop)
	<-x.done
	for _, s := range x.docs {
		s.doc.close()
	}
	clear(x.docs)
	x.rend.inl.close()
}

// open は、buffer/open で受け取った全文を、解析の goroutine で全文から解析させる。ループの上で呼ぶ。
// 描く対象でない種類のファイルは解析しない。送り直された全文（buffer/resync の応答）で種類が対象でなくなったら、文書を捨てて描いたものを消させる。
//
// req: FR-357
func (x *extension) open(b *server.Buffer) {
	x.reportProblems()
	id := b.ID()
	_, was := x.buffers[id]
	if b.FileType() != fileType || !x.supported {
		if was {
			delete(x.buffers, id)
			x.put(id, &job{drop: true, version: b.Version()})
		}
		return
	}
	v := x.viewOf(id, was)
	x.buffers[id] = v
	x.put(id, &job{reset: b.Clone(), latest: nil, version: b.Version(), view: v, enabled: x.enabled})
}

// change は、buffer/change の編集を、まだ取り出されていない同じバッファの job に足す。ループの上で呼ぶ。
//
// req: FR-358
func (x *extension) change(e *server.BufferChangeEvent) {
	id := e.Buffer.ID()
	v, ok := x.buffers[id]
	if !ok {
		return
	}
	latest := e.Buffer.Clone()
	x.mu.Lock()
	j, ok := x.pending[id]
	if !ok {
		j = &job{}
		x.pending[id] = j
	}
	j.edits = append(j.edits, e.Edits...)
	j.latest = latest
	j.version = e.ToVersion
	j.view = v
	j.enabled = x.enabled
	x.mu.Unlock()
	x.signal()
}

// closeBuffer は、buffer/close を受け取ったバッファの文書を捨てさせる。ループの上で呼ぶ。
func (x *extension) closeBuffer(id ext.BufferID) {
	if _, ok := x.buffers[id]; !ok {
		return
	}
	delete(x.buffers, id)
	x.put(id, &job{drop: true})
}

// windowChanged は、窓の知らせを覚え、描く対象のバッファの窓の条件が変わったら、描き直させる。ループの上で呼ぶ。
// カーソルが動いただけの知らせ（ほとんどの知らせ）では、条件は変わらないので何もしない。
//
// req: FR-361, FR-366
func (x *extension) windowChanged(p ext.WindowChangeParams) {
	old, had := x.windows[p.Window]
	if p.Closed {
		delete(x.windows, p.Window)
	} else {
		x.windows[p.Window] = windowState{
			buffer: p.Buffer, mode: p.Mode, diff: p.Diff, top: p.Top, bottom: p.Bottom,
			rows: p.Rows, cols: p.Columns, left: p.Left,
		}
	}
	if had && (p.Closed || old.buffer != p.Buffer) {
		x.refresh(old.buffer)
	}
	if !p.Closed {
		x.refresh(p.Buffer)
	}
}

// refresh は、バッファ id の窓の条件を作り直し、前に積んだものと違えば、描き直させる。
func (x *extension) refresh(id ext.BufferID) {
	prev, ok := x.buffers[id]
	if !ok {
		return
	}
	v := x.viewOf(id, true)
	if v == prev {
		return
	}
	x.buffers[id] = v
	x.update(id, v)
}

// update は、バッファ id の job の窓の条件と描画の有効を新しくする。編集は無ければ足さない。
func (x *extension) update(id ext.BufferID, v view) {
	x.mu.Lock()
	j, ok := x.pending[id]
	if !ok {
		j = &job{}
		x.pending[id] = j
	}
	j.view = v
	j.enabled = x.enabled
	x.mu.Unlock()
	x.signal()
}

// toggle は、描画の有効を切り替え、すべての対象のバッファを描き直させるか、描いたものを消させる。ループの上で呼ぶ。
//
// req: FR-362
func (x *extension) toggle() {
	x.enabled = !x.enabled
	for id, v := range x.buffers {
		x.update(id, v)
	}
}

// viewOf は、バッファ id を出している窓の知らせから、描くときの条件を作る。
//
// 装飾の一覧は拡張機能とバッファの組ごとに 1 つなので、同じバッファを複数の窓（client）が出していれば、窓ごとには描き分けられない。
// 次のようにまとめる。
//
//   - どれかの窓がインサートモードなら、描かない（素の Markdown を打っている窓で、装飾が本文に重ならないようにする）
//   - どれかの窓が見比べの片側なら、コードブロックの背景を塗らない
//   - テーブルが収まるかは、最も狭い窓の列数で決め、行末から右を塗る幅は、最も広い窓（横のスクロールの位置を足したもの）に合わせる
//   - 描く行の範囲は、窓に見えている行の範囲をすべて含むものにする（rangeOf）
//
// 窓に出ていないバッファ（ほかのタブにあるもの）は、前に積んだ条件（keep が true のとき）の範囲を保ち、インサートモードでないとする。
//
// req: FR-361, FR-366
func (x *extension) viewOf(id ext.BufferID, keep bool) view {
	var v view
	shown := false
	// [seeLo, seeHi) は窓に見えている行の範囲、[lo, hi) はそれを上と下に広げた範囲である。
	var seeLo, seeHi, lo, hi, margin int
	for _, w := range x.windows {
		if w.buffer != id {
			continue
		}
		if w.mode == ext.ModeInsert {
			v.insert = true
		}
		v.diff = v.diff || w.diff
		if w.cols > 0 && (v.minColumns == 0 || w.cols < v.minColumns) {
			v.minColumns = w.cols
		}
		v.fill = max(v.fill, w.cols+w.left)
		m := max(rangeMargin, 2*w.rows)
		a, b := w.top, max(w.bottom, w.top+w.rows)
		if !shown {
			seeLo, seeHi, lo, hi, margin = a, b, max(a-m, 0), b+m, m
		} else {
			seeLo, seeHi, lo, hi, margin = min(seeLo, a), max(seeHi, b), min(lo, max(a-m, 0)), max(hi, b+m), min(margin, m)
		}
		shown = true
	}
	if v.fill == 0 {
		v.fill = defaultFill
	}
	prev, had := x.buffers[id]
	switch {
	case shown && had && keep && prev.from <= max(seeLo-margin/2, 0) && prev.to >= seeHi+margin/2:
		// 見えている行の上と下に余裕を残して前に描いた範囲に収まっていれば、範囲を変えない（スクロールのたびに描き直さない）。
		v.from, v.to = prev.from, prev.to
	case shown:
		v.from, v.to = lo, hi
	case had && keep:
		v.from, v.to = prev.from, prev.to
	default:
		v.from, v.to = 0, defaultRows
	}
	return v
}

// reportProblems は、設定の誤りと古い本体を、最初の 1 回だけメッセージの行に出す。ループの上で呼ぶ。
func (x *extension) reportProblems() {
	if !x.supported && !x.warnedOld {
		x.warnedOld = true
		x.problems = append(x.problems, fmt.Sprintf("本体の拡張機能 API が %s より古いので描かない", minAPIVersion))
	}
	if len(x.problems) == 0 {
		return
	}
	for _, p := range x.problems {
		x.log.Printf("settings: %s", p)
	}
	text := "markdown: " + x.problems[0]
	if n := len(x.problems) - 1; n > 0 {
		text += fmt.Sprintf("（ほか %d 件）", n)
	}
	x.problems = nil
	if err := x.notify(ext.MessageWarning, text); err != nil {
		x.log.Printf("message/show: %v", err)
	}
}

// put は、バッファの job を j で置き換える。まだ取り出されていない前の job は、j が全文から解析し直すか捨てるので要らない。
func (x *extension) put(id ext.BufferID, j *job) {
	x.mu.Lock()
	x.pending[id] = j
	x.mu.Unlock()
	x.signal()
}

func (x *extension) signal() {
	select {
	case x.wake <- struct{}{}:
	default:
	}
}

// idle は、まだ取り出されていない job が無く、解析の goroutine が処理していないかを返す。テストが待つのに使う。
func (x *extension) idle() bool {
	x.mu.Lock()
	defer x.mu.Unlock()
	return len(x.pending) == 0 && !x.busy
}

// work は、解析の goroutine の本体である。stop が閉じるまで、積まれた job を取り出して処理する。
func (x *extension) work() {
	defer close(x.done)
	for {
		select {
		case <-x.stop:
			return
		case <-x.wake:
		}
		x.mu.Lock()
		jobs := x.pending
		x.pending = map[ext.BufferID]*job{}
		x.busy = true
		x.mu.Unlock()
		for id, j := range jobs {
			x.process(id, j)
		}
		x.mu.Lock()
		x.busy = false
		x.mu.Unlock()
	}
}

// process は、1 つのバッファの job を処理し、描いた結果を送る。
// 処理の間に同じバッファの次の job が積まれていれば、この結果は古いので送らない。
//
// req: FR-358, FR-361
func (x *extension) process(id ext.BufferID, j *job) {
	s, ok := x.docs[id]
	if j.drop {
		if ok {
			s.doc.close()
			delete(x.docs, id)
			// 閉じたバッファ（version が 0）には送らない。種類が対象でなくなったバッファは、描いたものを消させる。
			if s.shown && j.version != 0 {
				x.publish(id, j.version, output{decs: []ext.Decoration{}, virts: []ext.VirtualText{}})
			}
		}
		return
	}
	switch {
	case j.reset != nil:
		if ok {
			s.doc.reset(j.reset.Text())
		} else {
			s = &docState{doc: newDocument(newParser(block.Language), j.reset.Text())}
			x.docs[id] = s
		}
	case !ok:
		// 全文を受け取る前の差分は無い（open が先に job を積む）。念のため捨てる。
		return
	}
	if len(j.edits) > 0 {
		if err := s.doc.applyEdits(j.edits); err != nil {
			x.log.Printf("buffer %d: %v; reparsing the whole text", id, err)
			s.doc.reset(j.latest.Text())
		}
	}
	if j.reset != nil || len(j.edits) > 0 {
		s.version = j.version
	}
	if !j.enabled || j.view.insert {
		if s.shown {
			s.shown = false
			x.publish(id, s.version, output{decs: []ext.Decoration{}, virts: []ext.VirtualText{}})
		}
		return
	}
	s.doc.parse()
	out := x.rend.render(s.doc, j.view)
	if x.superseded(id) {
		return
	}
	s.shown = len(out.decs) > 0 || len(out.virts) > 0
	x.publish(id, s.version, out)
}

// superseded は、バッファの次の job が積まれているかどうかを返す。
func (x *extension) superseded(id ext.BufferID) bool {
	x.mu.Lock()
	defer x.mu.Unlock()
	_, ok := x.pending[id]
	return ok
}

// publish は、decoration/set と virtualText/set を送る。送れなければログに書く。
// 仮想テキストの一覧が本体の受信の上限を超えるときは、仮想テキストを消す（server.ErrMessageTooLarge）。
func (x *extension) publish(id ext.BufferID, version ext.Version, out output) {
	if err := x.setDecorations(ext.DecorationSetParams{Buffer: id, Version: version, Decorations: out.decs}); err != nil {
		x.log.Printf("buffer %d: decoration/set: %v", id, err)
	}
	if err := x.setVirtualTexts(ext.VirtualTextSetParams{Buffer: id, Version: version, VirtualTexts: out.virts}); err != nil {
		x.log.Printf("buffer %d: virtualText/set: %v", id, err)
	}
}
