// Package complete は、1 行の中身とカーソル（バイトの位置）の上で働く補完の状態と規則を持つ（基本設計 6.3 の「補完の処理の分担」）。
//
// 問い合わせるか閉じるかの判定、答えの当て方と捨て方、打ち足した文字での絞り込み、選んだ候補を保つこと、補完のキーの振り分け、
// 候補を入れるキーの列と記録する列（ReplaceKeys）を受け持つ。書き足すテキストと入力の行の組の入力の行の補完（FR-297。
// internal/editor の consolecomplete.go）と、インサートモードの補完（FR-420。internal/editor の insertcomplete.go）が、
// 同じ規則をそれぞれ入力の行とバッファのカーソルの行に使う。
// 入力の先（入力の行か、バッファのカーソルの行か）と問い合わせの先（console/complete か、提供者の completion か）は持たず、
// 違う点（基本設計 6.3 の「補完の処理の分担」の、REPL とバッファで違う点の表のうち「引数」のもの）は Options と ReplaceKeys の Units で差し替える。
//
// 問い合わせを送ること（internal/exthost）、キーの解釈とマクロの記録（internal/command）、一覧の描画（internal/ui）は
// 呼び出し側が行う。このパッケージは、送った問い合わせを取り消す関数と、届いた答えの候補（Item）と、キーと中身だけを受け取る。
//
// 基本設計 2 章の機能の層にあり、internal/editcmd だけを import する。1 つの State を使うのは、イベントループの goroutine 1 つだけである。
package complete

import (
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/piplupflipper/vi-imitation/internal/editcmd"
)

// Item は、言語に依らない補完の候補である。範囲は、答えを求めた 1 行の中身の中のバイトの位置で、Start ≦ カーソル ≦ End である。
// 範囲と文字列の検査（ext.ConsoleCompletionItem.Validate など）は、候補にする前に呼び出し側が行う。
type Item struct {
	// Label は、一覧に出す名前である。
	Label string
	// LabelDetail と Description は、名前の補足である（REPL の候補は持たない）。同じ候補の判定（Options.Same）に使える。
	LabelDetail, Description string
	// Filter は、絞り込みの文字列である。空なら Label である。
	Filter string
	// Text は、入れる文字列である。空なら Label である。
	Text string
	// Start と End は、置き換える範囲である。
	Start, End int
	// Kind は、種類の名前である。省ける。
	Kind string
	// Index は、呼び出し側が、答えの中の元の候補へ戻るための添字である（バッファの補完が、解決と追加の編集のために
	// ext.CompletionItem を引く。PR #681 のレビューの推奨 2）。このパッケージは読まず、Apply で受けた値をそのまま
	// Menu、Accept、Selected で返す。REPL は使わない。
	Index int
	// Local は、Options.Local が返した候補であることである（FR-492）。State が立てる。Index は、Options.Local が決めた値である。
	Local bool
}

// InsertText は、入れる文字列を返す。
func (it *Item) InsertText() string {
	if it.Text == "" {
		return it.Label
	}
	return it.Text
}

// FilterText は、絞り込みの文字列を返す。
func (it *Item) FilterText() string {
	if it.Filter == "" {
		return it.Label
	}
	return it.Filter
}

// MatchInsertPrefix は、入れる文字列が打った語 typed で始まるか（大文字と小文字を区別しない）を返す（REPL の照合。FR-297）。
// 当たるものはどれも前方一致である。
func MatchInsertPrefix(it *Item, typed string) (ok, prefix bool) {
	s := it.InsertText()
	ok = len(s) >= len(typed) && strings.EqualFold(s[:len(typed)], typed)
	return ok, ok
}

// SameLabelText は、表示の文字列と入れる文字列が同じかを返す（REPL の同じ候補の判定。FR-297）。
func SameLabelText(a, b *Item) bool {
	return a.Label == b.Label && a.InsertText() == b.InsertText()
}

// Options は、入力の先と問い合わせの先ごとに違う規則である（基本設計 6.3 の「補完の処理の分担」の、REPL とバッファで違う点の表の「引数」の行）。
// 零値は、答えを待つ間の <C-e> を扱わないことのほかは REPL と同じである。
type Options struct {
	// CancelWhilePending は、一覧を出していないで答えを待っている間の <C-e> を、問い合わせの取り消しとして扱い、キーを消費するかである。
	// REPL は真、バッファは偽（元のキーとして働く）である。
	CancelWhilePending bool
	// DocKey は、一覧を出している間の <C-@>（<C-Space>）を、説明を出すか閉じるキー（ActionDoc）として扱うかである。バッファは真である。
	DocKey bool
	// FilterOnAnswer は、答えを当てたときに、打った語（候補の範囲の始まりからカーソルまで）で絞り込むかである。
	// 偽なら答えの全部を出す（REPL）。
	FilterOnAnswer bool
	// Match は、候補 it が打った語 typed に当たるか（ok）と、前方一致か（prefix）を返す。前方一致の候補を先に並べ、
	// それぞれの中では答えの順を保つ。nil なら MatchInsertPrefix である。
	Match func(it *Item, typed string) (ok, prefix bool)
	// Same は、選んでいた候補 a と、絞り込み直した後か次の答えの候補 b が同じ候補かを返す。nil なら SameLabelText である。
	Same func(a, b *Item) bool
	// Local は、問い合わせずに本体の中だけで決まる候補（スニペット。FR-492）を、今の中身 text とカーソル at について返す。
	// 一覧を絞り込み直すたびに呼び、答えの候補と 1 つの一覧にまとめる（refresh）。返す候補の範囲は text の中の位置で、終わりはカーソルである。
	// invoked は、補完のキーで求めた（Invoke）ときの中身のままであることで、打った語が無くても候補を返してよい。nil なら持たない。
	Local func(text string, at int, invoked bool) []Item
}

// State は、1 つの入力の先（REPL では組ごと、バッファでは client ごと）の補完の状態である。New で作る。
type State struct {
	opts Options
	// seq は、最後に送った問い合わせの番号である。
	seq uint64
	// pending は、答えを待っている問い合わせの番号である。0 なら待っていない。cancel はその問い合わせを取り消す関数である。
	pending uint64
	cancel  func()
	// asked と askedAt は、待っている問い合わせで送った中身とカーソルである。
	asked   string
	askedAt int
	// items は、出している答えの候補である。base と baseAt は、その答えを求めた中身とカーソルで、候補の範囲はここを指す。
	// incomplete は、その答えが「候補は途中まで」であることである。
	items      []Item
	base       string
	baseAt     int
	incomplete bool
	// local は、今の中身（text と at）についての Options.Local の候補である。invoked は、補完のキーで求めたときの中身のままであることである。
	local   []Item
	invoked bool
	// shown は、今の中身（text と at）に合わせて絞り込んだ候補の、items の後ろに local を続けた並びの添字である（item）。
	// selected は shown の添字（-1 なら選んでいない）である。
	shown    []int
	text     string
	at       int
	selected int
	// menuID は、一覧を見分ける番号である。答えが替わるたびに替える。
	menuID uint64
	// last と lastAt は、キーの処理の後に最後に見た中身とカーソルである（AfterKey）。
	last   string
	lastAt int
}

// New は、規則 opts の補完の状態を作る。中身 text とカーソル at を、最後に見た中身として覚える（次のキーの処理までは問い合わせない）。
func New(opts Options, text string, at int) State {
	if opts.Match == nil {
		opts.Match = MatchInsertPrefix
	}
	if opts.Same == nil {
		opts.Same = SameLabelText
	}
	return State{opts: opts, selected: -1, last: text, lastAt: at}
}

// Seq は、最後に送った問い合わせの番号を返す。
func (s *State) Seq() uint64 { return s.seq }

// Pending は、答えを待っている問い合わせの番号を返す。待っていなければ 0 である。
func (s *State) Pending() uint64 { return s.pending }

// Request は、中身 text とカーソル at で問い合わせる（FR-297）。答えを待っている前の問い合わせは取り消す。
// 番号を 1 つ進めて send に渡し、send が送れた（ok）なら、返した取り消しの関数と一緒に、答えを待つ問い合わせとして覚える。
// 出している一覧は閉じない（答えが届くまで、打ち足した文字で絞り込んで出し続ける）。
//
// req: FR-297
func (s *State) Request(text string, at int, send func(seq uint64) (cancel func(), ok bool)) {
	s.DropPending()
	s.seq++
	cancel, ok := send(s.seq)
	if !ok {
		return
	}
	s.pending, s.cancel, s.asked, s.askedAt = s.seq, cancel, text, at
}

// DropPending は、答えを待っている問い合わせを取り消す。一覧は閉じない。
func (s *State) DropPending() {
	if s.cancel != nil {
		s.cancel()
	}
	s.cancel, s.pending = nil, 0
}

// Close は、一覧を閉じ、答えを待っている問い合わせを取り消す。
func (s *State) Close() {
	s.DropPending()
	s.items, s.local, s.shown, s.selected, s.invoked = nil, nil, nil, -1, false
}

// Invoke は、補完のキーで求めたことを受けて、中身 text とカーソル at の Options.Local の候補を出す（FR-492）。中身が変わるまでは、
// 打った語が無くても候補を出す。呼び出し側は、問い合わせの先があれば、続けて Request を呼ぶ。
//
// req: FR-492
func (s *State) Invoke(text string, at int) {
	if s.opts.Local == nil {
		return
	}
	s.invoked = true
	s.last, s.lastAt = text, at
	s.refresh(text, at, nil)
}

// DropAnswer は、問い合わせが失敗したことを受けて、答えの候補を捨て、Options.Local の候補だけを出し続ける（FR-492）。
// Options.Local の候補が無ければ、Close と同じである。
//
// req: FR-492
func (s *State) DropAnswer() {
	if len(s.local) == 0 {
		s.Close()
		return
	}
	s.DropPending()
	keep := s.selectedItem()
	s.items, s.incomplete = nil, false
	s.refresh(s.text, s.at, keep)
}

// item は、items の後ろに local を続けた並びの i 番目の候補を返す。
func (s *State) item(i int) *Item {
	if i < len(s.items) {
		return &s.items[i]
	}
	return &s.local[i-len(s.items)]
}

// Reset は、入力の先が中身を替えた（REPL の履歴をたどった、送って空にした）ことを受けて、一覧を閉じ、中身 text とカーソル at を
// 最後に見た中身として覚える。次のキーの処理の後に、替えた中身では問い合わせない。
func (s *State) Reset(text string, at int) {
	s.Close()
	s.last, s.lastAt = text, at
}

// Settle は、番号 seq の問い合わせの答えが届いたことを受ける。最後に送った問い合わせの答えなら、待つのを終えて true を返す。
// そうでなければ（古い答えか、取り消した問い合わせの答え）false を返し、呼び出し側は答えを捨てる。
// 答えが失敗（誤り、候補を求められなかった）なら、呼び出し側は続けて Close を呼ぶ。
//
// req: FR-297
func (s *State) Settle(seq uint64) bool {
	if s.pending == 0 || seq != s.pending {
		return false
	}
	s.cancel, s.pending = nil, 0
	return true
}

// Asked は、中身 text とカーソル at が、Settle で受けた問い合わせを送ったときと同じかを返す。違えば、呼び出し側は答えを捨てる
// （変わるたびに次を送っているので、その答えを待つ）。
func (s *State) Asked(text string, at int) bool {
	return text == s.asked && at == s.askedAt
}

// Apply は、答えの候補 items を、答えを求めた中身 text とカーソル at の候補として当て、一覧を絞り込む（FR-297）。
// incomplete は、答えが「候補は途中まで」であることである（REPL の console/complete の答えは、いつも真として渡す）。
// 選んでいた候補は、新しい答えにも同じ候補（Options.Same）があれば選んだままにする（PR #428 のレビューの必須 2）。
// 出していた一覧が今の中身のものでなければ（閉じていた）、選んでいた候補も無いものとする。
//
// req: FR-297
func (s *State) Apply(text string, at int, items []Item, incomplete bool) {
	keep := s.selectedItem()
	if len(s.shown) == 0 || s.text != text || s.at != at {
		keep = nil
	}
	s.items, s.base, s.baseAt, s.incomplete = items, text, at, incomplete
	s.menuID++
	s.refresh(text, at, keep)
}

// refresh は、一覧を、今の中身 text とカーソル at に合わせて絞り込む。
// 答えを求めたときと同じなら、すべての候補を出す（Options.FilterOnAnswer なら打った語で絞り込む）。答えを求めた後にカーソルの位置へ
// 文字を打ち足しただけなら、置き換える範囲の始まりからカーソルまでの文字（打った語）に当たる候補（Options.Match）だけを、前方一致の
// 候補を先にして出す。ほかの変わり方なら、一覧を閉じる。
// 選んでいた候補 keep（nil なら選んでいない）と同じ候補（Options.Same）が出す候補にあれば、それを選び、無ければ選んでいない状態に戻す
// （blink.cmp の completion/list.lua の、利用者が選んだ候補が新しい一覧にもあれば選び直す形。PR #428 のレビューの必須 2）。
//
// Options.Local の候補は、答えの候補の後ろに続ける。前方一致のものを先にすることは、2 つを合わせた並びで行う（FR-492）。
func (s *State) refresh(text string, at int, keep *Item) {
	var shown, rest []int
	add := func(i int, it *Item) {
		ok, prefix := s.opts.Match(it, text[it.Start:at])
		switch {
		case !ok:
		case prefix:
			shown = append(shown, i)
		default:
			rest = append(rest, i)
		}
	}
	switch {
	case len(s.items) == 0:
	case text == s.base && at == s.baseAt && !s.opts.FilterOnAnswer:
		for i := range s.items {
			shown = append(shown, i)
		}
	case text == s.base && at == s.baseAt, typedAfter(s.base, s.baseAt, text, at):
		for i := range s.items {
			add(i, &s.items[i])
		}
	}
	s.local = nil
	if s.opts.Local != nil {
		s.local = s.opts.Local(text, at, s.invoked)
		for i := range s.local {
			s.local[i].Local = true
			add(len(s.items)+i, &s.local[i])
		}
	}
	shown = append(shown, rest...)
	s.selected = -1
	if keep != nil {
		s.selected = slices.IndexFunc(shown, func(i int) bool { return s.opts.Same(keep, s.item(i)) })
	}
	if len(s.shown) == 0 && len(s.local) > 0 {
		// 答えを待たずに一覧が出直した。前に出していた一覧と見分ける。
		s.menuID++
	}
	s.shown, s.text, s.at = shown, text, at
}

// selectedItem は、選んでいる候補の写しを返す。選んでいなければ nil である。
func (s *State) selectedItem() *Item {
	if s.selected < 0 || s.selected >= len(s.shown) {
		return nil
	}
	it := *s.item(s.shown[s.selected])
	return &it
}

// Open は、答えを待っている問い合わせがあるか、候補を持っている（一覧を閉じていない）かを返す。
// バッファの補完は、打つたびに問い合わせない設定（completion.auto が偽）で、<C-@> で始めた補完の続き（絞り込みと問い直し）かを
// これで決める。
func (s *State) Open() bool { return s.pending != 0 || len(s.items) > 0 || len(s.local) > 0 }

// Selected は、選んでいる候補を返す。選んでいなければ ok が false である。
// バッファの補完は、選んだ時点で候補の解決（completion/resolve）を送るのに使う（基本設計 6.3 の 2/2 の「説明の表示」）。
func (s *State) Selected() (it Item, ok bool) {
	p := s.selectedItem()
	if p == nil {
		return Item{}, false
	}
	return *p, true
}

// TypedAfter は、中身 text とカーソル at が、中身 base のカーソル baseAt の位置へ文字を打ち足しただけのもの（同じ中身は含まない）かを返す。
// バッファの補完が、確定のときに、答えを求めた後の行の変わり方が自分の打ち足しだけかを確かめるのに使う（FR-424）。
func TypedAfter(base string, baseAt int, text string, at int) bool {
	return typedAfter(base, baseAt, text, at)
}

// typedAfter は、中身 text とカーソル at が、中身 base のカーソル baseAt の位置へ文字を打ち足しただけのものかを返す。
func typedAfter(base string, baseAt int, text string, at int) bool {
	n := at - baseAt
	return n > 0 && len(text) == len(base)+n && text[:baseAt] == base[:baseAt] && text[at:] == base[baseAt:]
}

// Shown は、一覧を、中身 text とカーソル at に合わせて出しているか（絞り込んだ候補が 1 つ以上あり、それが今の中身のものか）を返す。
// フォーカスとモードによる出す出さないは、呼び出し側が決める。
func (s *State) Shown(text string, at int) bool {
	return len(s.shown) > 0 && s.text == text && s.at == at
}

// Menu は、出している一覧である。
type Menu struct {
	// ID は、一覧を見分ける番号である。答えが替わるたびに替わる。
	ID uint64
	// Items は、出す候補を並べた順に持つ。Selected は、選んでいる候補の添字である（-1 なら選んでいない）。
	Items    []Item
	Selected int
	// Start は、出す候補の置き換える範囲の始まりとカーソルのうち、最も前のバイトの位置である（一覧を並べる列）。
	Start int
	// Typed は、打った語（最初の候補の置き換える範囲の始まりからカーソルまでの文字）である。
	Typed string
}

// Menu は、出している一覧を返す。出していなければ（絞り込んだ候補が無ければ）、Items が空のものを返す。
func (s *State) Menu() Menu {
	m := Menu{ID: s.menuID, Selected: s.selected, Start: s.at}
	for _, i := range s.shown {
		it := *s.item(i)
		m.Items = append(m.Items, it)
		m.Start = min(m.Start, it.Start)
	}
	if len(s.shown) > 0 {
		m.Typed = s.text[s.item(s.shown[0]).Start:s.at]
	}
	return m
}

// 補完のキー（blink.cmp の preset の enter と、オーナーの設定の <Tab>、<S-Tab>。基本設計 1.4 の「入力の行の補完」の「キー」）。
var (
	nextKeys   = editcmd.MustParseKeys("<C-n><Tab><Down>")
	prevKeys   = editcmd.MustParseKeys("<C-p><S-Tab><Up>")
	acceptKeys = editcmd.MustParseKeys("<C-y><CR>")
	enterKey   = editcmd.Special(editcmd.CodeEnter)
	closeKey   = editcmd.MustParseKeys("<C-e>")[0]
	// startKeys は、一覧を出していないときに問い合わせを始めるキーである（blink.cmp の preset の <C-space> の show）。
	// 端末と tmux は Ctrl-Space を 0x00 で送り、本体はそれを <C-@> と読む（internal/term の decode。PR #428 のレビューの必須 1）。
	// kitty のキーボードのプロトコルを使う端末から届く形の <C-Space> も受ける。一覧を出している間は、説明のキー（Options.DocKey）である。
	startKeys = editcmd.MustParseKeys("<C-@><C-Space>")
)

// IsAcceptKey は、k が、一覧で選んでいる候補を入れるキー（<C-y>、<CR>）かを返す。
func IsAcceptKey(k editcmd.Key) bool { return slices.Contains(acceptKeys, k) }

// Action は、Key がキーをどう扱ったかである。
type Action int

const (
	// ActionPass は、補完の操作として扱わなかったことである。呼び出し側は、キーを元のキーとして解釈させる。
	ActionPass Action = iota
	// ActionHandled は、補完の操作として扱った（選ぶ候補を変えた、一覧を閉じた、問い合わせを取り消した）ことである。
	// 呼び出し側は、キーを消費し、マクロの記録から外す。
	ActionHandled
	// ActionAccept は、選んでいる候補を入れることである。呼び出し側は、Accept で候補と範囲を得て入れ、キーの記録を入れた列に置き換える。
	ActionAccept
	// ActionRequest は、問い合わせを始めることである。呼び出し側は、問い合わせを送り（Request）、キーを消費して記録から外す。
	ActionRequest
	// ActionDoc は、選んでいる候補の説明を出すか閉じることである（Options.DocKey のときだけ）。呼び出し側は、キーを消費して記録から外す。
	ActionDoc
)

// Key は、入力の先のインサートモードのキー k を、補完の操作として振り分ける（FR-297）。menu は、一覧を出しているか
// （Shown に、呼び出し側のフォーカスとモードの条件を合わせたもの）である。マクロの再生中は、呼び出し側が呼ばない
// （記録に補完のキーが残っていないため）。
//
// 一覧を出していれば、選ぶキー（<C-n>、<Tab>、<Down> で次、<C-p>、<S-Tab>、<Up> で前。端の先は選んでいない状態へ戻る）、
// 入れるキー（<C-y>、<CR>）、閉じるキー（<C-e>）を扱う。選んでいないときの <C-y> は一覧を閉じてキーを消費し、<CR> は一覧を閉じて
// ActionPass を返す（呼び出し側が元の <CR> として扱う）。一覧を出していなければ、<C-@>（<C-Space>）で問い合わせを始め、
// Options.CancelWhilePending なら、答えを待っている間の <C-e> で取り消す（PR #428 のレビューの推奨 2）。
// 一覧を出していないときの <Tab>、<S-Tab>、<C-n>、<C-p> は扱わない（blink.cmp の fallback と同じく、元のキーになる）。
//
// req: FR-297
func (s *State) Key(k editcmd.Key, menu bool) Action {
	if menu {
		switch {
		case slices.Contains(nextKeys, k):
			s.selected = s.choice().Step(1)
		case slices.Contains(prevKeys, k):
			s.selected = s.choice().Step(-1)
		case slices.Contains(acceptKeys, k):
			if s.selected >= 0 {
				return ActionAccept
			}
			s.Close()
			if k == enterKey {
				return ActionPass
			}
		case k == closeKey:
			s.Close()
		case s.opts.DocKey && slices.Contains(startKeys, k):
			return ActionDoc
		default:
			return ActionPass
		}
		return ActionHandled
	}
	switch {
	case slices.Contains(startKeys, k):
		return ActionRequest
	case k == closeKey && s.pending != 0 && s.opts.CancelWhilePending:
		s.Close()
		return ActionHandled
	}
	return ActionPass
}

// choice は、出している候補と選んでいる候補を、コマンドラインの補完と同じ選び方（Choice）の形にして返す。
// 最後の候補の次と最初の候補の前は、選んでいない状態（-1）へ戻り、その次はもう一方の端へ回る（Neovim の補完の一覧と同じ）。
func (s *State) choice() *Choice {
	items := make([]string, len(s.shown))
	for i, j := range s.shown {
		items[i] = s.item(j).InsertText()
	}
	return &Choice{Items: items, Shown: items, Orig: s.text, Selected: s.selected}
}

// Pick は、入れる候補と、今の中身の上の置き換える範囲である（Accept）。
type Pick struct {
	Item Item
	// Text と At は、今の中身とカーソルである。
	Text string
	At   int
	// Start と End は、今の中身の上の置き換える範囲である。Start ≦ At ≦ End である。
	Start, End int
}

// Accept は、選んでいる候補と、その範囲を今の中身の位置へ移したもの（答えを求めた後に打ち足した文字の分だけ終わりをずらす）を返し、
// 一覧を閉じる（FR-297）。Key が ActionAccept を返した直後に呼ぶ。入れた後の中身は、呼び出し側が Seen で覚えさせる
// （入れたことで一覧が出直さないため。blink.cmp と同じ）。
// 呼び出し側は、ReplaceKeys(p.Text, p.Start, p.At, p.End, 入れる文字列, units) で候補を入れるキーの列を作る。
//
// req: FR-297
func (s *State) Accept() Pick {
	it := *s.item(s.shown[s.selected])
	text, at := s.text, s.at
	start, end := it.Start, it.End
	if !it.Local && end >= s.baseAt { // Options.Local の候補の範囲は、今の中身の位置である
		end += at - s.baseAt
	}
	end = min(max(end, at), len(text))
	s.Close()
	return Pick{Item: it, Text: text, At: at, Start: start, End: end}
}

// Seen は、中身 text とカーソル at を、最後に見た中身として覚える（候補を入れた直後の中身で問い合わせないため）。
func (s *State) Seen(text string, at int) {
	s.last, s.lastAt = text, at
}

// Follow は、AfterKey の後に呼び出し側がすることである。
type Follow int

const (
	// FollowNone は、何もしないことである（中身もカーソルも変わっていない、入力の先が補完を受けていない）。
	FollowNone Follow = iota
	// FollowClosed は、一覧を閉じ、待っている問い合わせを取り消したことである。
	FollowClosed
	// FollowFiltered は、一覧を絞り込み直し、問い合わせないことである（前の答えが「候補はすべて」で、語の文字を打ち足しただけ）。
	FollowFiltered
	// FollowRequest は、一覧を絞り込み直し、問い合わせることである。呼び出し側は Request を呼ぶ。
	FollowRequest
)

// TriggerKind は、問い合わせの契機の種類である（基本設計 6.3 の「問い合わせの契機」）。REPL の console/complete は使わない。
type TriggerKind int

const (
	// TriggerInvoked は、語の文字を打った、または補完のキーで求めたことである。
	TriggerInvoked TriggerKind = iota + 1
	// TriggerCharacter は、語の文字でも空白でもない文字（Trigger.Char）を打ったことである。
	TriggerCharacter
	// TriggerIncomplete は、前の答えが「候補は途中まで」で、語の文字を打ち足したことである。
	TriggerIncomplete
)

// Trigger は、問い合わせの契機である。
type Trigger struct {
	Kind TriggerKind
	// Char は、TriggerCharacter のときの打った文字である。
	Char rune
}

// AfterKey は、入力の先のキーの処理の後に、中身 text かカーソル at が変わっていれば補完を決め直す（FR-297）。
// active は、入力の先が補完を受けている（インサートモードで、フォーカスがあり、マクロの再生中でない）かである。偽なら一覧を閉じる。
// 中身が変わり、カーソルの前が空白でも先頭でもなければ、一覧を絞り込み直して問い合わせる（FollowRequest）。
// ただし、前の答えが「候補はすべて」で、待っている問い合わせが無く、その答えを求めた後にカーソルの位置へ語の文字（文字、数字、_）を
// 打ち足しただけなら、問い合わせない（FollowFiltered）。中身が変わらずにカーソルだけが動いたときと、カーソルの前が空白か先頭なら、
// 一覧を閉じる（FollowClosed）。
// 「候補はすべて」で候補が 0 個の答えの後は、打ち足しても問い合わせ直す（FollowRequest）。候補の無い答えは一覧を出さないので、
// 絞り込みに使うものが無く、言語サーバーが答えを作り終える前の空の答え（読み込みの途中など）で補完が止まったままにならないようにする
// ためである（PR #681 のレビューの推奨 4 への決め。#683）。
//
// 中身が変わったかは、最後に見た中身（1 行の文字列）と text を比べて決めるので、同じ行のうちの変化だけを渡す前提である。
// 入力の先の行が替わったとき（バッファで別の行へ移った、ほかの client の編集で行が変わった）は、呼ぶ側が AfterKey の前に
// Reset か Seen を呼ぶ。呼ばないと、行を移っただけで中身が変わったものとして問い合わせる。REPL の入力の行は 1 行なので当たらない。
//
// req: FR-297
func (s *State) AfterKey(text string, at int, active bool) (Follow, Trigger) {
	if !active {
		f := FollowNone
		if s.Open() {
			s.Close()
			f = FollowClosed
		}
		s.last, s.lastAt = text, at
		return f, Trigger{}
	}
	if text == s.last && at == s.lastAt {
		return FollowNone, Trigger{}
	}
	changed := text != s.last
	s.last, s.lastAt = text, at
	r := lastRune(text[:at])
	if !changed || at == 0 || unicode.IsSpace(r) {
		s.Close()
		return FollowClosed, Trigger{}
	}
	s.invoked = false
	s.refresh(text, at, s.selectedItem())
	if !isWordRune(r) {
		return FollowRequest, Trigger{Kind: TriggerCharacter, Char: r}
	}
	if len(s.items) > 0 && typedAfter(s.base, s.baseAt, text, at) && strings.IndexFunc(text[s.baseAt:at], isNotWordRune) < 0 {
		if !s.incomplete && s.pending == 0 {
			return FollowFiltered, Trigger{}
		}
		if s.incomplete {
			return FollowRequest, Trigger{Kind: TriggerIncomplete}
		}
	}
	return FollowRequest, Trigger{Kind: TriggerInvoked}
}

// isWordRune は、r が語の文字（文字、数字、_）かを返す（基本設計 6.3 の「問い合わせの契機」）。
func isWordRune(r rune) bool {
	return r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r)
}

// isNotWordRune は、r が語の文字でないかを返す。
func isNotWordRune(r rune) bool { return !isWordRune(r) }

// lastRune は、s の最後の文字を返す。s が空なら utf8.RuneError を返す。
func lastRune(s string) rune {
	r, _ := utf8.DecodeLastRuneInString(s)
	return r
}
