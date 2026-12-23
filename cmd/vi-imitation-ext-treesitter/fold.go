package main

import (
	"cmp"
	"log"
	"slices"
	"sync"

	sitter "github.com/tree-sitter/go-tree-sitter"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/ext/server"
)

// 折りたためる範囲は、文書の全体の、2 行以上の構文のまとまり（block.go）である。解析が終わるたびに列挙し、fold/set で本体へ渡す
// （基本設計 6.1 の「折りたためる範囲」。FR-470）。開閉の状態は本体が持ち、拡張機能は知らない（ext.MethodFoldSet）。
//
// 入力の途中では構文木が崩れる。崩れた木から求めた範囲をそのまま送ると、閉じている範囲が下へ広がって、見えていた行を隠すか、
// 別の範囲と重なって開いてしまう。閉じている範囲は、一覧に無ければ本体が閉じたまま残すので、疑わしい範囲は送らない（trustedFolds）。
//
//   - 構文の誤りを含まない範囲は送る
//   - 構文の誤りを含む範囲は、前の一覧の範囲を編集に合わせてずらしたもの（予想）と、始まりと終わりの行が同じときだけ送る。
//     開いたときから誤りのある範囲（C のマクロを含む関数）は、編集しても予想と同じなので、送り続ける
//   - 全文を受け取った直後は、閉じた範囲がまだ無いので、すべて送る
//
// 送る範囲が 1 つも無いときに空の一覧を送ると、本体は閉じた範囲も消す。空を送るのは、範囲が無いのが確かなとき（foldSet.certain）だけである。

// foldResendVersions は、前と同じ一覧でも送り直す、最後に送った一覧からの版の数である。
// 本体は、直近の 100 個の変更より前の版の一覧を捨てる（基本設計 6.7）。捨てたことは拡張機能に分からないので、
// 列挙の間に編集が進んで捨てられていても、続く入力で一覧が届くように、それより短い間隔で送り直す。
const foldResendVersions = 50

// foldBlock は、折りたためる範囲の 1 つである。
type foldBlock struct {
	ext.FoldRange
	// hasError は、範囲のもとになったまとまりが、構文の誤りを含むかである。
	hasError bool
}

// foldSet は、文書の全体の折りたためる範囲である。
type foldSet struct {
	// blocks は、始まりの行の順に並ぶ。
	blocks []foldBlock
	// broken は、構文木に誤りがあるかである。
	broken bool
	// certain は、blocks が空のとき、範囲が無いのが確かかである。構文木に誤りが無く、2 行以上にわたる葉（コメント、文字列）も無ければ真である。
	// 閉じていない /* や ` が、後ろにある */ や ` と組になると、誤りの無いまま、間のコードがすべてコメントか文字列になるためである。
	certain bool
}

// folds は、文書の全体の、折りたためる範囲を返す。
//
//   - 範囲は、2 行以上のまとまり（multilineBlocks。テキストオブジェクトの an と同じ単位）の行である。an が足す区切りの "," は、
//     まとまりの前の行から始まることがあるので、含めない
//   - 同じ行から始まるまとまりが複数あれば、いちばん外のものだけにする
//   - まとまりの最後の行から別のまとまりが始まるとき（"}, {" や "} catch (e) {" の行）は、その行で終わるまとまりを、中のものも含めて、
//     手前の行で終える。2 行に満たなくなった範囲は除く
//
// d.cancel が真を返して途中でやめたら、ok は false である。
//
// req: FR-470
func (d *document) folds() (set foldSet, ok bool) {
	byStart := map[int]foldBlock{}
	longLeaf, ok := multilineBlocks(d.tree, d.src, d.cancel, func(n *sitter.Node) {
		start, end := blockRows(n)
		if start < end && end+1 > byStart[start].EndLine {
			byStart[start] = foldBlock{ext.FoldRange{StartLine: start, EndLine: end + 1}, n.HasError()}
		}
	})
	if !ok {
		return foldSet{}, false
	}
	set.broken = d.tree.RootNode().HasError()
	set.certain = !set.broken && !longLeaf
	for _, b := range byStart {
		if _, shared := byStart[b.EndLine-1]; shared {
			b.EndLine--
		}
		if foldable(b.FoldRange) {
			set.blocks = append(set.blocks, b)
		}
	}
	slices.SortFunc(set.blocks, func(a, b foldBlock) int { return cmp.Compare(a.StartLine, b.StartLine) })
	return set, true
}

// foldable は、範囲が 2 行以上かを返す。
func foldable(r ext.FoldRange) bool { return r.EndLine-r.StartLine >= 2 }

// lineEdit は、行の数を変えた 1 つの編集である。位置は、前の編集を適用した後のテキストで数える（ext.Edit と同じ）。
type lineEdit struct {
	// start と end は置き換えた範囲、newEnd は置き換えた後のテキストの終わりである。
	start, end, newEnd ext.Position
	// atLineEnd は、end が、適用する直前のテキストで行末だったかである。
	atLineEnd bool
}

// before は、位置 p が q より前かを返す。
func before(p, q ext.Position) bool { return p.Line < q.Line || p.Line == q.Line && p.Byte < q.Byte }

// shift は、範囲 r を編集に合わせてずらす。最初の行が行ごと置き換わったか、2 行に満たなくなれば ok は false である。
// 規則は、本体が持っている範囲をずらすもの（ext.MethodFoldSet の「一覧の扱い」）と同じである。
func (e *lineEdit) shift(r ext.FoldRange) (_ ext.FoldRange, ok bool) {
	delta := e.newEnd.Line - e.end.Line
	if start := (ext.Position{Line: r.StartLine}); !before(start, e.end) {
		// 編集は、範囲の始まりより前で終わる。
		r.StartLine += delta
	} else if before(e.start, start) {
		if r.StartLine != e.end.Line {
			return r, false
		}
		r.StartLine = e.newEnd.Line
	}
	end := ext.Position{Line: r.EndLine}
	appended := e.start == e.end && e.atLineEnd && r.EndLine == e.start.Line+1
	switch {
	case !before(e.start, end) || appended:
	case before(end, e.end):
		// 終わりが置き換えた中にある。編集の始まりの行までにする。
		r.EndLine = e.start.Line
		if e.start.Byte > 0 {
			r.EndLine++
		}
	case end.Line == e.end.Line && e.newEnd.Byte > 0:
		r.EndLine = e.newEnd.Line + 1
	default:
		r.EndLine += delta
	}
	return r, foldable(r)
}

// trustedFolds は、範囲 blocks のうち、本体へ送るものを返す（この節の初めのコメント）。
// known は、前に求めた範囲を今の行にずらしたもの（始まりの行から終わりの次の行への表）である。
//
// req: FR-470
func trustedFolds(blocks []foldBlock, known map[int]int) []ext.FoldRange {
	var out []ext.FoldRange
	for _, b := range blocks {
		if !b.hasError || known[b.StartLine] == b.EndLine {
			out = append(out, b.FoldRange)
		}
	}
	return out
}

// foldBuffer は、1 つのバッファの、折りたためる範囲を送る仕事と、送った一覧の状態である。
type foldBuffer struct {
	// 次の 5 つは folder.mu で守る。
	// pending は、まだ列挙していない解析か、消す指示があることを表す。
	pending bool
	// version は、最後の解析のバージョン番号である。
	version ext.Version
	// edits は、最後の列挙の後に解析した編集のうち、行の数を変えたものである。
	edits []lineEdit
	// fresh は、最後の列挙の後に、全文から解析し直したことを表す。前の範囲を使わず、求めた範囲をすべて送る。
	fresh bool
	// erase は、範囲を消すことを表す（文法を持たない種類に変わった）。
	erase bool

	// 残りは、範囲を求める goroutine だけが触る。
	// known は、最後に求めたか、ずらして残した範囲である（trustedFolds）。
	known map[int]int
	// sent は、最後に送った一覧、sentVersion は、そのバージョン番号である。
	sent        []ext.FoldRange
	sentVersion ext.Version
	// moved は、sent を送った後に、行の数を変える編集か、全文からの解析があったかである。
	// 本体は、編集に合わせて範囲をずらし、最初の行が置き換わった範囲を使わなくなるので、同じ一覧でも送り直さないと戻らない。
	moved bool
}

// folder は、バッファごとの折りたためる範囲を求めて送る。
//
// 解析の goroutine の parsed は、仕事を覚えて、範囲を求める goroutine（work）を起こすだけである。
// 列挙は大きいファイルで解析と同じほどの時間がかかるので、メッセージを処理する goroutine でも、色の一覧を作る解析の goroutine でもなく、
// 別の goroutine で行う。列挙の間に次の解析が終わったら、今の列挙を終えて送ってから、最後の構文木でもう 1 回だけ列挙する
// （途中でやめると、入力が続く間は一覧が届かない）。
type folder struct {
	trees *treeStore
	log   *log.Logger
	// send は、fold/set を送る関数である。register が Server.SetFolds を入れる。
	send func(ext.FoldSetParams) error

	mu   sync.Mutex
	bufs map[ext.BufferID]*foldBuffer // mu で守る
	wake chan struct{}                // 仕事を足したことを知らせる。容量 1
	stop chan struct{}
	done chan struct{} // 範囲を求める goroutine が終わったら閉じる。start の前は nil
}

func newFolder(trees *treeStore, logger *log.Logger) *folder {
	return &folder{
		trees: trees,
		log:   logger,
		bufs:  map[ext.BufferID]*foldBuffer{},
		wake:  make(chan struct{}, 1),
		stop:  make(chan struct{}),
	}
}

// register は、送る関数を s から入れ、範囲を求める goroutine を動かし始める。
func (f *folder) register(s *server.Server) {
	f.send = s.SetFolds
	f.done = make(chan struct{})
	go f.work()
}

// close は、範囲を求める goroutine を止めて終わりを待つ。列挙の途中なら、途中でやめさせる。
func (f *folder) close() {
	if f.done != nil {
		close(f.stop)
		<-f.done
		f.done = nil
	}
}

// parsed は、バッファ id の version を解析し終え、構文木を trees に置いたことを知らせる。解析の goroutine で呼ぶ。
// edits は、前の解析の後の編集のうち、行の数を変えたものである。whole は、編集を当てずに全文から解析したことを表す。
func (f *folder) parsed(id ext.BufferID, version ext.Version, edits []lineEdit, whole bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	b, ok := f.bufs[id]
	if !ok {
		b = &foldBuffer{}
		f.bufs[id] = b
	}
	b.version, b.pending, b.erase = version, true, false
	if whole {
		b.fresh, b.edits = true, nil
	}
	b.edits = append(b.edits, edits...)
	f.signal()
}

// dropped は、バッファ id の構文木を捨てたことを知らせる。erase が真なら、送った範囲を消させる。解析の goroutine で呼ぶ。
func (f *folder) dropped(id ext.BufferID, version ext.Version, erase bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	b, ok := f.bufs[id]
	switch {
	case !ok:
	case erase:
		b.version, b.pending, b.erase = version, true, true
		f.signal()
	default:
		delete(f.bufs, id)
	}
}

func (f *folder) signal() {
	select {
	case f.wake <- struct{}{}:
	default:
	}
}

// work は、範囲を求める goroutine の本体である。stop が閉じるまで、仕事のあるバッファの範囲を求めて送る。
func (f *folder) work() {
	defer close(f.done)
	for {
		select {
		case <-f.stop:
			return
		case <-f.wake:
		}
		f.mu.Lock()
		var todo []ext.BufferID
		for id, b := range f.bufs {
			if b.pending {
				todo = append(todo, id)
			}
		}
		f.mu.Unlock()
		for _, id := range todo {
			if f.stopping() {
				return
			}
			f.update(id)
		}
	}
}

func (f *folder) stopping() bool {
	select {
	case <-f.stop:
		return true
	default:
		return false
	}
}

// update は、バッファ id の範囲を求め、要るなら送る。
//
// req: FR-470
func (f *folder) update(id ext.BufferID) {
	d, version := f.trees.latest(id)
	if d != nil {
		defer d.close()
		d.cancel = f.stopping
	}
	f.mu.Lock()
	b, ok := f.bufs[id]
	if !ok || !b.pending || !b.erase && (d == nil || version != b.version) {
		// 構文木が、覚えた編集より新しい。その構文木の parsed がすぐ後に起こすので、そのときに求める。
		f.mu.Unlock()
		return
	}
	edits, fresh, erase := b.edits, b.fresh, b.erase
	version = b.version
	b.edits, b.fresh, b.pending = nil, false, false
	f.mu.Unlock()

	if erase {
		b.known, b.moved = nil, true
		if len(b.sent) > 0 {
			f.publish(id, b, version, nil)
		}
		return
	}
	set, ok := d.folds()
	if !ok {
		return
	}
	b.moved = b.moved || fresh || len(edits) > 0
	list := b.accept(set, edits, fresh)
	switch {
	case len(list) == 0 && (len(b.sent) == 0 || !set.certain):
		// 送った範囲が無いので消すものが無いか、範囲が無いのが確かでない。
		return
	case !b.moved && version < b.sentVersion+foldResendVersions && slices.Equal(list, b.sent):
		return
	}
	f.publish(id, b, version, list)
}

// accept は、求めた範囲 set から送る一覧を作り、次に比べるための範囲（known）を今のものにする。
// edits は、前に求めた後の、行の数を変えた編集である。fresh なら、前の範囲を使わず、すべて送る。
//
// 送らなかった範囲も、予想を known に残す。崩れている間に抜けた範囲が、直った後も誤りを含むとき（C のマクロを含む関数）に、また送れるようにする。
// 誤りの無い文書では、前の範囲は要らないので残さない。
func (b *foldBuffer) accept(set foldSet, edits []lineEdit, fresh bool) []ext.FoldRange {
	known := map[int]int{}
	if !fresh && set.broken {
		for start, end := range b.known {
			r, ok := ext.FoldRange{StartLine: start, EndLine: end}, true
			for i := 0; i < len(edits) && ok; i++ {
				r, ok = edits[i].shift(r)
			}
			if ok {
				known[r.StartLine] = max(known[r.StartLine], r.EndLine)
			}
		}
	}
	if fresh {
		for _, k := range set.blocks {
			known[k.StartLine] = k.EndLine
		}
	}
	list := trustedFolds(set.blocks, known)
	for _, r := range list {
		known[r.StartLine] = r.EndLine
	}
	b.known = known
	return list
}

// publish は、一覧 list を送り、送ったことを覚える。求めている間にバッファが閉じていたら送らない。送れなければログに書く。
func (f *folder) publish(id ext.BufferID, b *foldBuffer, version ext.Version, list []ext.FoldRange) {
	f.mu.Lock()
	current := f.bufs[id] == b
	f.mu.Unlock()
	if !current {
		return
	}
	b.sent, b.sentVersion, b.moved = list, version, false
	if list == nil {
		list = []ext.FoldRange{}
	}
	if err := f.send(ext.FoldSetParams{Buffer: id, Version: version, Folds: list}); err != nil {
		f.log.Printf("buffer %d: fold/set: %v", id, err)
	}
}
