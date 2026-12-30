package command

import (
	"unicode"
	"unicode/utf8"

	"github.com/piplupflipper/vi-imitation/internal/buffer"
	"github.com/piplupflipper/vi-imitation/internal/command/target"
	"github.com/piplupflipper/vi-imitation/internal/editcmd"
)

// 隠した文字の上にカーソルを置かない規則（FR-370〜FR-373。基本設計 6.1 の「隠した範囲」）。
//
// 拡張機能が隠した範囲（conceal/set）の文字は画面に出ないので、ノーマルモードとビジュアルモードでは、カーソルをその上に置かない。
// inline の仮想テキストの上にカーソルを置かない規則（FR-232）は列の数え方（Columns）だけで済むが、隠した文字はバッファの文字なので、
// カーソルの位置そのものを動かす。
//
//   - キーを 1 つ解釈し終えたとき（feed）に、そのキーのモーションか編集のコマンド（x、オペレーター、r、~、.、p、J、u など）が置いた
//     カーソルが隠した文字の上にあれば、動いた向き（動かなければ後ろ。検索のモーションの後はどちらへ動いても後ろ）の同じ行の最初の見える文字へ移し、
//     無ければ逆の向きの最初の見える文字へ移す（avoidConceal）。編集の後に残すと、次の x や . が見えない文字を書き換える（PR #526 の再レビューの
//     必須 1。Neovim 0.12.5 は残す）。インサートモードを抜けた位置で隠した文字の上にあるカーソルは動かさない。次のコマンドはその
//     実際の位置に働く（a はその文字の後ろ、i は前、x はその文字。Neovim 0.12.5 と同じ）。
//     画面のカーソルは後ろの見える文字のセル（無ければ行末）に描くので、キーの前に見える文字へ移すと、描いた位置と編集される位置がずれる
//     （PR #526 のレビューの必須 1。行末の **bold** の後の <Esc> と a が、強調の内側に入った）
//   - 拡張機能が範囲を後から送ったとき（ConcealChanged）は、カーソルが隠した文字の上にあれば、上と同じ規則で見える文字へ移す（FR-374）。
//     ただし、インサートモードを抜けてから、カーソルが動くかバッファが変わるまでの間に届いた一覧では移さない（上の <Esc> の後の a のため）。
//     コマンドラインモードの間とキーの列の途中に届いた一覧は、ノーマルモードかビジュアルモードへ戻ってから移す。ビジュアルモードでは選択の始まりも移す。
//     ビジュアルモードを抜けた後に届いた一覧では、gv で選び直すときに、抜けたときには見えていた端を移す（concealReselect）
//   - h、l、w、W、e、E、b、B は、回数の 1 回ずつ、着地点が隠した文字なら同じ動作を繰り返す（concealMotion）。オーナーの nvim の
//     markdown/motions.lua と同じ形で、[hoge](fuga/piyo.html) の [ と ](fuga/piyo.html) を隠した行で、w が hoge に 1 回だけ止まる
//   - オペレーターの後の移動（dw、cw など）は、隠した文字も本文の文字として数える（オーナーの motions.lua が operator-pending を
//     素のままにしているのと同じ）。オペレーターの後のカーソルが隠した文字の上なら、上の規則で移す
//   - インサートモードでは移さない。隠した範囲の中にもカーソルを置け、画面のカーソルは次の見える文字の列に描く（Neovim 0.12.5 と同じ）
//
// Neovim 0.12.5（conceallevel=3、concealcursor=nvic）は、どのモーションでも隠した文字の上にカーソルを置き、画面のカーソルを次の見える文字の
// 列に描く（2026-12-03 に nvim --clean の extmark の conceal で、w が隠した文字にも止まること、/ と $ と dw の後のカーソルが隠した文字の
// 上に残ることを確かめた）。本体は、オーナーの決め（#521）で、隠した文字を飛ばすのを本体の動作にした（docs/vim-differences.md）。

// Conceal は、隠した文字の問い合わせ先である（State.Conceal）。
// 隠した範囲は拡張機能が送り、表示幅と一緒に数えるので、internal/editor が internal/ui の表につないで差し込む。
type Conceal interface {
	// Active は、このバッファに隠した文字が 1 つでもありうるかを返す。false なら、隠した文字のための処理を何もしない。
	Active() bool
	// Hidden は、n 行目（テキスト line）の byteOff の位置の文字を隠しているかを返す。
	Hidden(n int, line string, byteOff int) bool
}

// concealState は、隠した文字の上にカーソルを置かない規則のために、キーをまたいで持つ状態と、処理中のキーの印である。
type concealState struct {
	// ahead は、処理中のキーで検索のモーションが成り立ったかである。隠した文字の上に着いたカーソルを、動いた向きによらず後ろの
	// 見える文字へ移す（feed と conceal.go の avoidConceal）。一致の始まりが隠れていても、一致の中の見える文字に置くためである。
	ahead bool
	// moved は、処理中のキーでモーションがカーソルを動かした（moveMotion か visualRight が成り立った）かである。
	// 隠した文字の上から見える文字へ移すのは、モーションの着地点だけにする（feed）。
	moved bool
	// from は、検索のモーションで隠した文字に着いたカーソルを見える文字へ移したときの、移す前の位置と移した先と、そのときのバージョン番号である。
	// カーソルが移した先にある間の検索のモーション（n、N など）は、移す前の位置（一致の始まり）から検索する（conceal.go の searchCursor）。
	// 移した先から検索すると、N が同じ一致の始まりに戻り、また同じ見える文字へ移されて進まないためである。
	from *concealShift
	// hold は、インサートモードを抜けた位置のカーソルを、拡張機能の一覧が後から届いても動かさない間かである（conceal.go の ConcealChanged）。
	// インサートモードを抜けたとき（concealNote と SuspendMode）に、そのときのカーソルとバージョン番号（holdAt と holdVersion）と一緒に立てる。
	// カーソルがそこから動くか、バッファが変わったら終わる（concealHeld。スクロール、:w、モードの出入りだけでは終わらない）。
	hold        bool
	holdAt      buffer.Position
	holdVersion uint64
	// pending は、一覧が届いたときに、コマンドラインモードかキーの列の途中で移せなかったかである。
	// ノーマルモードかビジュアルモードで次のキーを解釈する前か、キーの列の途中でないノーマルモードかビジュアルモードへ戻ったキーの後に移す（feed）。
	pending bool
	// searchLanded は、直前に解釈したキーの検索のモーションが成り立ったときの、カーソルの位置とバージョン番号である（from と version だけを使う）。
	// 一覧が後から届いて、検索で着いた隠した文字から見える文字へ移すときに、concealState.from を記録するのに使う（ConcealChanged）。
	searchLanded *concealShift
}

// concealRepeat は、着地点が隠した文字なら同じ動作を繰り返すモーションの ID である（FR-371）。
var concealRepeat = map[string]bool{
	"left": true, "right": true,
	"word-next": true, "bigword-next": true, "word-prev": true, "bigword-prev": true, "word-end": true, "bigword-end": true,
}

// concealStepLimit は、隠した文字を飛ばすために 1 回の動作を繰り返す回数の上限である。行の長さより十分に大きくし、万一の無限の繰り返しを止める。
const concealStepLimit = 1 << 16

// concealActive は、隠した文字のための処理が要るかを返す。
func (s *State) concealActive() bool { return s.Conceal != nil && s.Conceal.Active() }

// hidden は、位置 p の文字を隠しているかを返す。行末の位置は隠していない。
func (s *State) hidden(p buffer.Position) bool {
	line := s.line(p.Line)
	return p.Byte < len(line) && s.Conceal.Hidden(p.Line, line, p.Byte)
}

// visibleNear は、p の行の、p から forward の向き（true なら後ろ、false なら前）の最初の見える文字の位置を返す。
// その向きに無ければ逆の向きの最初の見える文字を、行のどの文字も隠していれば p を返す。p が見える文字なら p を返す。
//
// req: FR-370
func (s *State) visibleNear(p buffer.Position, forward bool) buffer.Position {
	if !s.hidden(p) {
		return p
	}
	line := s.line(p.Line)
	for _, fwd := range []bool{forward, !forward} {
		b := p.Byte
		for {
			if fwd {
				b = nextChar(line, b)
				if b >= len(line) {
					break
				}
			} else {
				if b == 0 {
					break
				}
				b = clusterStart(line, prevChar(line, b))
			}
			if !s.Conceal.Hidden(p.Line, line, b) {
				return pos(p.Line, b)
			}
		}
	}
	return p
}

// clusterStart は、行 line の b の文字が結合文字なら、前の基底の文字の位置まで戻した位置を返す（target の prevCell と同じ区切り）。
func clusterStart(line string, b int) int {
	for b > 0 {
		r, _ := utf8.DecodeRuneInString(line[b:])
		if !unicode.In(r, unicode.Mn, unicode.Me) {
			break
		}
		b = prevChar(line, b)
	}
	return b
}

// avoidConceal は、ノーマルモードとビジュアルモードで、カーソルが隠した文字の上にあれば、visibleNear で見える文字へ移す。
// 望みの列は、keepWant なら変えず、そうでなければ移した先の列にする（行末を表す target.WantEOL は変えない）。
// ビジュアルモードでは、選択の動く側の端（head）もカーソルに合わせる。インサートモードでは移さない（FR-373）。
//
// req: FR-370, FR-373
func (s *State) avoidConceal(forward, keepWant bool) {
	if s.mode != ModeNormal && !s.mode.visual() || !s.concealActive() {
		return
	}
	p := s.visibleNear(s.cursor, forward)
	if p == s.cursor {
		return
	}
	if s.conceal.ahead {
		s.conceal.from = &concealShift{from: s.cursor, to: p, version: s.buf.Version()}
	}
	s.cursor = p
	s.followCursor()
	if !keepWant && s.want != target.WantEOL {
		s.updateWant()
	}
}

// ConcealChanged は、拡張機能の隠した範囲の一覧が届いたとき（internal/editor の conceal/set）に呼ぶ。
// ノーマルモードとビジュアルモードで、カーソルが隠した文字の上にあれば、モーションの着地点と同じ規則（avoidConceal）で見える文字へ移す。
// カーソルは動いていないので、動かなかったときと同じく後ろ（無ければ前）の見える文字へ移し、望みの列は保つ。
// 移した先は、画面がもう描いていたカーソルの文字なので、次のキーは描いた文字に働く。
// 一覧の届く前にモーションが着いた行（開いてすぐの 1 行目、:N、G、<C-d>、検索で移った先）や、u で戻した行で、
// 隠した文字の上に残ったカーソルが、見えない文字を書き換えないためである（#532。PR #531 のレビューで見つかった）。
//
// ただし、インサートモードを抜けてから、カーソルが動くかバッファが変わるまでの間（concealHeld）は動かさない。スクロール（zz、<C-e>）、
// :w、モードの出入りだけでは、この間は終わらない。行末で **bold** を打って <Esc> を押し、a で続きを打つと、間に :w や zz を挟んでも、
// 強調の後ろに入る（Neovim 0.12.5 と同じ。PR #526 のレビューの必須 1、PR #534 のレビューの必須 1）。
//
// 一覧が届いたのがコマンドラインモードの間か、キーの列の途中（回数、レジスターの名前、オペレーターの待ち）なら、その場では移さず覚えておき
// （concealState.pending）、ノーマルモードかビジュアルモードで次のキーを解釈する前か、そこへ戻ったキーの後に移す（feed の concealArrive）。
// 移さずに捨てると、一覧は次に送り直されるまで届かないので、:9998<CR> の直後に : を打ち、<Esc> で戻った後の x が、隠した [ を消す
// （PR #534 のレビューの必須 2）。インサートモードの間に届いた一覧では何もしない（抜けた位置は上の「動かさない」の扱いになる）。
//
// ビジュアルモードでは、選択の動く側の端（カーソル）に加えて、選択の始まり（anchor）が隠した文字の上にあれば、それも見える文字へ移す。
// anchor が選択の前の端なら後ろへ、後ろの端なら前へ移し、選択が画面に見える範囲と、編集される範囲をそろえる（同じ位置なら後ろ）。
// :9998<CR> の直後に v を打ち、一覧が届いてから d を打つと、画面の選択の i だけが消える（PR #534 のレビューの必須 2）。
//
// 直前のキーの検索のモーションが置いたカーソルを移したときは、検索のモーションの後に移したときと同じく、移す前の位置を記録する
// （searchCursor。N が同じ一致に戻って進まなくならないため）。
//
// req: FR-374
func (s *State) ConcealChanged() {
	switch {
	case s.concealHeld():
		s.conceal.pending = false
	case s.mode == ModeInsert:
	case (s.mode == ModeNormal || s.mode.visual()) && !s.parser.Pending():
		s.concealArrive()
	default:
		s.conceal.pending = true
	}
}

// concealHeld は、インサートモードを抜けた位置からカーソルが動かず、バッファも変わっていないか（concealState.hold の間か）を返す。
// 終わっていれば concealState.hold を降ろす。feed を通らない動き（SetCursor、拡張機能の編集の ShiftPositions）でも、位置と版で終わりが分かる。
func (s *State) concealHeld() bool {
	if s.conceal.hold && (s.cursor != s.conceal.holdAt || s.buf.Version() != s.conceal.holdVersion) {
		s.conceal.hold = false
	}
	return s.conceal.hold
}

// holdConceal は、インサートモードを抜けた今のカーソルの位置で concealState.hold を立てる（concealNote と SuspendMode）。
func (s *State) holdConceal() {
	s.conceal.hold, s.conceal.holdAt, s.conceal.holdVersion = true, s.cursor, s.buf.Version()
	s.conceal.pending = false
}

// concealArrive は、一覧が届いた後のカーソルとビジュアルモードの選択の始まりを、隠した文字の上から見える文字へ移す（ConcealChanged の doc）。
// concealState.hold の間は移さない。
//
// req: FR-374
func (s *State) concealArrive() {
	s.conceal.pending = false
	if s.concealHeld() || !s.concealActive() {
		return
	}
	if s.mode.visual() {
		a := s.visual.anchor
		if a.Line < s.buf.LineCount() {
			s.visual.anchor = s.visibleNear(a, !s.cursor.Less(a))
		}
	}
	ahead := s.conceal.ahead
	l := s.conceal.searchLanded
	s.conceal.ahead = l != nil && l.from == s.cursor && l.version == s.buf.Version()
	s.avoidConceal(true, true)
	s.conceal.ahead = ahead
}

// concealReselect は、gv が選び直す選択の始まり start と終わり end（どちらも丸めた位置）のうち、ビジュアルモードを抜けたときには
// 見えていて（startHid、endHid が false）、今は隠した文字の上にある端を、選択の内側の見える文字へ移して返す。
// 始まりは選択の中の最初の見える文字へ、終わりは選択の中の最後の見える文字へ移す（visibleWithin）。行をまたぐ選択では、
// 次の行と前の行の文字と、選択の中の改行の位置（行末の後。画面では行末のセル）も選択の中として探す。選択の外へは広げない。
// 行の中だけで探して見つからなければ逆の向きへ探す形（visibleNear）にしていた間は、行末まで隠れた連なりから始まって改行をまたぐ
// 選択（[doc](url) の f]v$、f]vj）で、始まりが選択の外の前の c へ移り、gvd が c も消した（PR #553 の再レビューの必須 1）。
//
// 一覧が届く前に選んで抜けた選択の端は、一覧が届いて選択の中のカーソルを移したとき（concealArrive）と同じ見える文字へ移す。
// :9998<CR> の直後に v、<Esc> を打ち、一覧が届いてから gv、d を打つと、画面の選択の i だけが消える（#536。PR #534 の再レビューの推奨 1。
// 移さないと、見えない [ も消えた）。抜けたときに隠していた端（va[ で選んだ隠した [）は移さず、main と同じ範囲を選び直す。
// その端は、選んだときから隠れた文字の上にあり、届いた一覧で移す対象（届いた時機で結果が変わる端）ではないためである。
// 描画を切った間（:markdown.render.toggle）に選んだ端も、抜けたときには見えていたので、同じく移す。
//
// 移す端の選択の中に見える文字が 1 つも無い（選んだ範囲の全体が後から隠れた）ときだけ、選択を見える 1 文字にする。その文字は、
// 選び直したカーソル（head。headFirst なら始まり、そうでなければ終わり）が隠した文字の上にあるときに一覧が届いて移る先
// （ConcealChanged と同じく後ろの見える文字、無ければ前）で、選択の外の文字になる。隠した文字の上にカーソルを置かない規則を守るためである。
// 両端を別々に移すと、始まりが隠れた連なりの後ろへ、終わりが前へ移って交差し、選んでいない前後の見える文字を両方とも消した
// （x [hoge](fuga/piyo.html) y の ]( を選んで gvd を打つと、x [hogy になった。PR #553 のレビューの必須 1）。
//
// 行単位の選択（linewise）では、選ぶ行の集まりを変えない。端の行は元のまま、移す端の列だけを、その行の中の見える文字へ移す
// （visibleNear。その行に見える文字が無ければ元の列のまま）。行単位の選択は列を使わないので、列は画面のカーソルのためだけにある。
// 文字単位と同じく選択の中を探すと、行頭の隠れた文字にある終わりの端が前の行の改行の位置へ移り、gvd が最後の行を落とした
// （0Vj の後の gvd が 1 行だけを消した。PR #553 の 3 回目のレビューの必須）。
//
// req: FR-374
func (s *State) concealReselect(start, end buffer.Position, startHid, endHid, headFirst, linewise bool) (buffer.Position, buffer.Position) {
	if !s.concealActive() {
		return start, end
	}
	ns, ne := start, end
	if linewise {
		if !startHid {
			ns = s.visibleNear(start, true)
		}
		if !endHid {
			ne = s.visibleNear(end, end == start)
		}
		return ns, ne
	}
	okS, okE := true, true
	if !startHid {
		ns, okS = s.visibleWithin(start, end, true)
	}
	if !endHid {
		ne, okE = s.visibleWithin(start, end, false)
	}
	if !okS || !okE {
		head := end
		if headFirst {
			head = start
		}
		p := s.visibleNear(head, true)
		return p, p
	}
	return ns, ne
}

// visibleWithin は、start から end まで（どちらも含む）の選択の中で、forward なら最初の、そうでなければ最後の見える位置と true を返す。
// 見える位置は、隠していない文字と、選択の中の改行の位置（行末の後）である。端が隠していない位置なら、その端を返す。
// 選択の中に見える位置が無ければ false を返す。
//
// req: FR-374
func (s *State) visibleWithin(start, end buffer.Position, forward bool) (buffer.Position, bool) {
	p := end
	if forward {
		p = start
	}
	for !p.Less(start) && !end.Less(p) {
		if !s.hidden(p) {
			return p, true
		}
		line := s.line(p.Line)
		switch {
		case forward && p.Byte < len(line):
			p.Byte = nextChar(line, p.Byte)
		case forward:
			if p.Line >= s.lastLine() {
				return buffer.Position{}, false
			}
			p = pos(p.Line+1, 0)
		case p.Byte > 0:
			p.Byte = clusterStart(line, prevChar(line, p.Byte))
		default:
			if p.Line == 0 {
				return buffer.Position{}, false
			}
			p = pos(p.Line-1, len(s.line(p.Line-1)))
		}
	}
	return buffer.Position{}, false
}

// concealNote は、feed がキーを 1 個解釈した後に、一覧が後から届いたときの扱い（ConcealChanged）のための記録を付ける。
// mode は、キーを解釈する前のモードである。インサートモードで解釈したキーがインサートモードを抜けたら、その位置で concealState.hold を立てる。
// それ以外のキーの後は、カーソルが動いたかバッファが変わったかを確かめ、変わっていれば降ろす（concealHeld）。
func (s *State) concealNote(mode Mode) {
	if mode == ModeInsert {
		if s.mode != ModeInsert {
			s.holdConceal()
		}
	} else {
		s.concealHeld()
	}
	s.conceal.searchLanded = nil
	if s.conceal.ahead {
		s.conceal.searchLanded = &concealShift{from: s.cursor, to: s.cursor, version: s.buf.Version()}
	}
}

// concealShift は、検索のモーションの後に、隠した文字の上のカーソルを見える文字へ移したことの記録である（concealState.from）。
type concealShift struct {
	from, to buffer.Position
	version  uint64
}

// searchCursor は、検索のモーションを始める位置を返す。直前の検索のモーションの後に隠した文字から見える文字へ移したカーソルが、
// その後に動いておらず、バッファも変わっていなければ、移す前の位置（一致の始まり）を返し、そうでなければカーソルを返す。
// Neovim 0.12.5 は一致の始まり（隠した文字）にカーソルを置いたまま n と N で次の一致へ進むので、同じ一致の数え方にする。
//
// req: FR-370
func (s *State) searchCursor() buffer.Position {
	if c := s.conceal.from; c != nil && c.to == s.cursor && c.version == s.buf.Version() {
		return c.from
	}
	return s.cursor
}

// concealMotion は、FR-371 のモーション cmd を、回数の 1 回ずつ、着地点が隠した文字なら同じ動作を繰り返して解決する。
// op はオペレーターの種類（ビジュアルモードの l は、行末の後へ進めるので AnyOperator で解く）、clamp は着地点をカーソルの位置に丸める関数である。
// 2 回目からの失敗（バッファの端）では、そこまでに動いた位置を返す。繰り返しても隠した文字から出られなければ、同じ行の見える文字へ寄せ
// （visibleNear）、それが動く前の位置なら、Vim の l が行末で失敗するのと同じく、失敗にする。
// カーソルと望みの列は変えない（呼び出し側が結果で動かす）。
//
// req: FR-371
func (s *State) concealMotion(cmd editcmd.Command, op target.Operator, clamp func(buffer.Position) buffer.Position) (target.Result, error) {
	start, want := s.cursor, s.want
	defer func() { s.cursor, s.want = start, want }()
	one := cmd
	one.Count, one.CountGiven = 1, false
	var res target.Result
	for i := range max(cmd.Count, 1) {
		r, err := s.resolveMotion(cmd.Target, one, op)
		if err != nil {
			if i == 0 {
				return r, err
			}
			break
		}
		for range concealStepLimit {
			p := clamp(r.Pos)
			if !s.hidden(p) {
				break
			}
			s.cursor, s.want = p, r.Want
			next, err := s.resolveMotion(cmd.Target, one, op)
			if err != nil || clamp(next.Pos) == p {
				break
			}
			r = next
		}
		res = r
		s.cursor, s.want = clamp(r.Pos), r.Want
	}
	if p := clamp(res.Pos); s.hidden(p) {
		q := s.visibleNear(p, start.Less(p))
		if q == start {
			return target.Result{}, failf("%v", target.ErrNoTarget)
		}
		res.Pos = q
		res.Want = s.columns().Column(q.Line, s.line(q.Line), q.Byte)
	}
	return res, nil
}

// usesConcealMotion は、モーションの対象 t を concealMotion で解くかを返す。
func (s *State) usesConcealMotion(t editcmd.Target) bool {
	return t.Kind == editcmd.TargetMotion && t.Ref.Builtin() && concealRepeat[t.Ref.ID] && s.concealActive()
}
