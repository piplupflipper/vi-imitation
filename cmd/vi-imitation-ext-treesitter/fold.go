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

// 折りたためる範囲は、文書の全体の、2 行以上の構文のまとまり（block.go）と、折りたたみのクエリ（foldquery.go）の範囲である。
// 解析が終わるたびに列挙し、fold/set で本体へ渡す（基本設計 6.1 の「折りたためる範囲」。FR-470、FR-511）。
// 開閉の状態は本体が持ち、拡張機能は知らない（ext.MethodFoldSet）。
//
// 入力の途中では構文木が崩れる。崩れた木から求めた範囲をそのまま送ると、閉じている範囲が下へ広がって見えていた行を隠すか、
// 縮んで隠れていた行を見せるか、別の範囲と重なって開いてしまう。閉じている範囲は、一覧に無ければ本体が閉じたまま残すので、
// 疑わしい範囲は送らない（trustedFolds）。疑わしいかは、前の範囲を編集に合わせてずらしたもの（予想。foldGuess）と比べて決める。
//
//   - 構文木に誤りが無いか、全文を受け取った直後なら、求めた範囲をすべて送る
//   - 誤りがある間は、予想と食い違う範囲（同じ行から始まって終わりが違うか、入れ子にならずに重なる）を送らず、予想を残す。
//     離れた行で "function f(" や引用符を打ちかけただけで、閉じた関数の範囲が変わるのを防ぐ
//   - ただし、食い違う予想の行に、予想を最後に確かめた後の編集が触れていれば、予想を捨てて、求めた範囲を送る。
//     誤りの残るファイルでも、関数の中に行を足すか "}" を動かせば、新しい終わりを送る
//   - 誤りのある構文木から初めて求めた範囲は、次からの予想にはするが、食い違う範囲を止めない（foldGuess.weak）
//   - 予想と食い違わない範囲は、範囲の中に誤りがあっても送る。新しい範囲は開いているので、何も隠さない
//
// 送る範囲が 1 つも無いときに空の一覧を送ると、本体は閉じた範囲も消す。空を送るのは、範囲が無いのが確かなとき（foldSet.certain）だけである。

// foldResendVersions は、前と同じ一覧でも送り直す、最後に送った一覧からの版の数である。
// 本体は、直近の 100 個の変更より前の版の一覧を捨てる（基本設計 6.7）。捨てたことは拡張機能に分からないので、
// 列挙の間に編集が進んで捨てられていても、続く入力で一覧が届くように、それより短い間隔で送り直す。
const foldResendVersions = 50

// foldSet は、文書の全体の折りたためる範囲である。
type foldSet struct {
	// ranges は、始まりの行の順に並ぶ。
	ranges []ext.FoldRange
	// broken は、構文木に誤りがあるかである。
	broken bool
	// certain は、ranges が空のとき、範囲が無いのが確かかである。構文木に誤りが無く、2 行以上にわたる葉（コメント、文字列）も無ければ真である。
	// 閉じていない /* や ` が、後ろにある */ や ` と組になると、誤りの無いまま、間のコードがすべてコメントか文字列になるためである。
	// limited が真なら、確かとしない。
	certain bool
	// limited は、折りたたみのクエリの一致が上限（foldMatchLimit）を超え、範囲の一部を求めていないことを表す。
	limited bool
}

// folds は、文書の全体の、折りたためる範囲を返す。
//
//   - 範囲は、2 行以上のまとまり（multilineBlocks。テキストオブジェクトの an と同じ単位）の行である。an が足す区切りの "," は、
//     まとまりの前の行から始まることがあるので、含めない
//   - 言語が折りたたみのクエリを持てば、クエリの範囲を足し、同じノードのまとまりの範囲はクエリの範囲で置き換える（withQueryFolds）。次の 2 つの決まりは、足した範囲にも当てる
//   - 同じ行から始まるまとまりが複数あれば、いちばん外のものだけにする
//   - まとまりの最後の行から別のまとまりが始まるとき（"}, {" や "} catch (e) {" の行）は、その行で終わるまとまりを、中のものも含めて、
//     手前の行で終える。2 行に満たなくなった範囲は除く
//
// d.cancel が真を返して途中でやめたら、ok は false である。
//
// req: FR-470
func (d *document) folds() (set foldSet, ok bool) {
	var blocks []foldCandidate
	longLeaf, ok := multilineBlocks(d.tree, d.src, d.cancel, func(n *sitter.Node) {
		if start, end := blockRows(n); start < end {
			blocks = append(blocks, foldCandidate{FoldRange: ext.FoldRange{StartLine: start, EndLine: end + 1}, node: n.Id()})
		}
	})
	var ranges []ext.FoldRange
	if ok && d.lang.folds != nil {
		ranges, set.limited, ok = d.withQueryFolds(blocks)
	} else {
		for _, b := range blocks {
			ranges = append(ranges, b.FoldRange)
		}
	}
	if !ok {
		return foldSet{}, false
	}
	byStart := map[int]ext.FoldRange{}
	for _, r := range ranges {
		if r.EndLine > byStart[r.StartLine].EndLine {
			byStart[r.StartLine] = r
		}
	}
	set.broken = d.broken()
	set.certain = !set.broken && !longLeaf && !set.limited
	for _, r := range byStart {
		if _, shared := byStart[r.EndLine-1]; shared {
			r.EndLine--
			if d.lang.folds != nil {
				r.EndLine = d.trimBlankRows(r.StartLine, r.EndLine-1) + 1
			}
		}
		if foldable(r) {
			set.ranges = append(set.ranges, r)
		}
	}
	slices.SortFunc(set.ranges, func(a, b ext.FoldRange) int { return cmp.Compare(a.StartLine, b.StartLine) })
	return set, true
}

// foldable は、範囲が 2 行以上かを返す。
func foldable(r ext.FoldRange) bool { return r.EndLine-r.StartLine >= 2 }

// lineEdit は、適用した 1 つの編集の、行に関わる部分である。位置は、前の編集を適用した後のテキストで数える（ext.Edit と同じ）。
type lineEdit struct {
	// start と end は置き換えた範囲、newEnd は置き換えた後のテキストの終わりである。
	start, end, newEnd ext.Position
	// atLineEnd は、end が、適用する直前のテキストで行末だったかである。
	atLineEnd bool
}

// before は、位置 p が q より前かを返す。
func before(p, q ext.Position) bool { return p.Line < q.Line || p.Line == q.Line && p.Byte < q.Byte }

// movesLines は、編集が行の数を変えるかを返す。
func (e *lineEdit) movesLines() bool {
	return e.start.Line != e.end.Line || e.newEnd.Line != e.end.Line
}

// appendsTo は、編集が、範囲 r の最後の行の行末への挿入（最後の行の上の o）かを返す。本体は、足した行を範囲に入れない。
func (e *lineEdit) appendsTo(r ext.FoldRange) bool {
	return e.start == e.end && e.atLineEnd && e.movesLines() && r.EndLine == e.start.Line+1
}

// touches は、編集が、適用する前の範囲 r の行に触れるかを返す。
// 範囲の最初の行の前への挿入と、最後の行の行末へ行を足す挿入は、範囲の行を変えないので、触れないとする。
func (e *lineEdit) touches(r ext.FoldRange) bool {
	return before(ext.Position{Line: r.StartLine}, e.end) && before(e.start, ext.Position{Line: r.EndLine}) && !e.appendsTo(r) ||
		// 最初の行の行頭への、改行を含まない挿入は、最初の行を変える。
		!e.movesLines() && e.start.Line == r.StartLine
}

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
	switch {
	case !before(e.start, end) || e.appendsTo(r):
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

// foldGuess は、範囲の予想である。前に求めた範囲を、その後の編集に合わせてずらしたものである。
type foldGuess struct {
	ext.FoldRange
	// touched は、予想を最後に確かめた（求めた範囲と同じだった）後の編集が、範囲の行に触れたかである（lineEdit.touches）。
	touched bool
	// weak は、誤りのある構文木から初めて求めた範囲であることを表す。食い違っても、求めた範囲を止めない。
	// 見出しの行を消すか打ち直している間の木には、関数の本体の断片から作った範囲が、何回も続けて現れる。それを確かな予想とすると、
	// 誤りの残るファイルでは、見出しを戻した後の本物の範囲をずっと止めてしまう。
	weak bool
}

// shiftGuesses は、予想 guesses（始まりの行の順で、どの 2 つも入れ子になるか重ならない）を編集に合わせてずらしたものを、同じ形で返す。
// 最初の行が置き換わった予想は除く。複数の予想が同じ行から始まるようになったら、いちばん外のものを残す。
func shiftGuesses(guesses []foldGuess, edits []lineEdit) []foldGuess {
	var out []foldGuess
	for _, g := range guesses {
		ok := true
		for i := 0; i < len(edits) && ok; i++ {
			e := &edits[i]
			g.touched = g.touched || e.touches(g.FoldRange)
			if e.movesLines() {
				g.FoldRange, ok = e.shift(g.FoldRange)
			}
		}
		switch n := len(out); {
		case !ok:
		case n > 0 && out[n-1].StartLine == g.StartLine:
			if g.EndLine > out[n-1].EndLine {
				out[n-1] = g
			}
		default:
			out = append(out, g)
		}
	}
	return out
}

// trustedFolds は、求めた範囲 ranges のうち本体へ送るものと、次に比べる予想を返す（この節の初めのコメント）。
// guesses は、前の範囲を今の行にずらした予想である。どちらの引数も始まりの行の順で、それぞれの中では入れ子になるか重ならない。
//
// broken が偽（構文木に誤りが無いか、全文を受け取った直後）なら、すべて送り、食い違う予想を捨てる。
//
// 送らない範囲と食い違う予想は残す。求めた範囲に現れず、送る範囲とも食い違わない予想も、誤りの無い木でも残す。本体が、一覧に無い閉じた範囲を
// 残すのと同じである。打ちかけのコードは、誤りの有る木と無い木を行き来しながら、離れた関数を一時的に消すことがある。
//
// req: FR-470
func trustedFolds(ranges []ext.FoldRange, guesses []foldGuess, broken bool) (send []ext.FoldRange, next []foldGuess) {
	// parent は、予想を直に含む予想の添字（無ければ -1）である。
	parent := make([]int, len(guesses))
	top := -1
	for i, g := range guesses {
		for top >= 0 && guesses[top].EndLine <= g.StartLine {
			top = parent[top]
		}
		parent[i], top = top, i
	}
	drop := make([]bool, len(guesses))
	for _, r := range ranges {
		// 食い違いうる予想は、範囲の最初の行か最後の行を含むものだけである。それぞれの行を含む予想を、内側から外側へたどる。
		var conflicts []int
		trusted := true
		for _, line := range []int{r.StartLine, r.EndLine - 1} {
			i, _ := slices.BinarySearchFunc(guesses, line+1, compareGuess)
			for i--; i >= 0; i = parent[i] {
				g := guesses[i]
				if g.StartLine < r.StartLine && g.EndLine >= r.EndLine {
					break // この予想と、その外の予想は、範囲を含む。
				}
				if !drop[i] && g.EndLine > line && conflictingFolds(r, g.FoldRange) {
					conflicts = append(conflicts, i)
					trusted = trusted && (!broken || g.touched || g.weak)
				}
			}
		}
		if !trusted {
			continue
		}
		at, known := slices.BinarySearchFunc(guesses, r.StartLine, compareGuess)
		send = append(send, r)
		next = append(next, foldGuess{FoldRange: r, weak: broken && (!known || guesses[at].FoldRange != r || guesses[at].weak)})
		for _, i := range conflicts {
			drop[i] = true
		}
	}
	for i, g := range guesses {
		// 送る範囲と同じ予想は、確かめたので、送る範囲のほうを残す。
		if _, sent := slices.BinarySearchFunc(send, g.StartLine, func(r ext.FoldRange, line int) int { return cmp.Compare(r.StartLine, line) }); !drop[i] && !sent {
			next = append(next, g)
		}
	}
	slices.SortFunc(next, func(a, b foldGuess) int { return cmp.Compare(a.StartLine, b.StartLine) })
	return send, next
}

// compareGuess は、予想の始まりの行を line と比べる（二分探索に使う）。
func compareGuess(g foldGuess, line int) int { return cmp.Compare(g.StartLine, line) }

// conflictingFolds は、範囲 a と b が食い違う（同じ行から始まって終わりが違うか、入れ子にならずに重なる）かを返す。
func conflictingFolds(a, b ext.FoldRange) bool {
	if a.StartLine == b.StartLine {
		return a.EndLine != b.EndLine
	}
	if a.StartLine > b.StartLine {
		a, b = b, a
	}
	return b.StartLine < a.EndLine && a.EndLine < b.EndLine
}

// foldBuffer は、1 つのバッファの、折りたためる範囲を送る仕事と、送った一覧の状態である。
type foldBuffer struct {
	// 次の 5 つは folder.mu で守る。
	// pending は、まだ列挙していない解析か、消す指示があることを表す。
	pending bool
	// version は、最後の解析のバージョン番号である。
	version ext.Version
	// edits は、最後の列挙の後に解析した編集である。
	edits []lineEdit
	// fresh は、最後の列挙の後に、全文から解析し直したことを表す。前の範囲を使わず、求めた範囲をすべて送る。
	fresh bool
	// erase は、範囲を消すことを表す（文法を持たない種類に変わった）。
	erase bool

	// 残りは、範囲を求める goroutine だけが触る。
	// guesses は、次に求める範囲と比べる予想である（trustedFolds）。
	guesses []foldGuess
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
// edits は、前の解析の後の編集である。whole は、編集を当てずに全文から解析したことを表す。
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
		b.guesses, b.moved = nil, true
		if len(b.sent) > 0 {
			f.publish(id, b, version, nil)
		}
		return
	}
	set, ok := d.folds()
	if !ok {
		return
	}
	if q := d.lang.folds; set.limited && !q.limitLogged {
		q.limitLogged = true
		f.log.Printf("parser %s: 折りたたみのクエリの一致が多すぎるので、範囲の一部を求めない（同時に持つ途中の一致の上限は %d）", d.lang.name, foldMatchLimit)
	}
	b.moved = b.moved || fresh || slices.ContainsFunc(edits, func(e lineEdit) bool { return e.movesLines() })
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

// accept は、求めた範囲 set から送る一覧を作り、予想を今のものにする。
// edits は、前に求めた後の編集である。fresh（全文から解析し直した）か、構文木に誤りが無ければ、前の予想と比べずに、すべて送る。
func (b *foldBuffer) accept(set foldSet, edits []lineEdit, fresh bool) []ext.FoldRange {
	if fresh {
		b.guesses, edits = nil, nil
	}
	var list []ext.FoldRange
	list, b.guesses = trustedFolds(set.ranges, shiftGuesses(b.guesses, edits), set.broken && !fresh)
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
