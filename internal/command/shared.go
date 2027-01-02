package command

import "slices"

// Shared は、Vim でエディタ全体に 1 つの編集の値である（FR-58）。全ての State が同じものを読み書きする。
// server では、全ての client とバッファで 1 つになる。呼び出し側（internal/editor）が NewShared で作り、State.Attach で全ての State に指させる。
// State と同じく、イベントループの goroutine 1 つだけが触る。
type Shared struct {
	registers Registers
	// hist は、コマンドラインと検索の入力の履歴である（cmdhistory.go。FR-446）。
	hist histories
	// confirmed は、ドットリピートの対象、直前の検索、直前の f、直前に入力した囲みなどである（repeat.go）。
	// 処理の途中の値は含まない。再生と、期限 0 で保留した操作は、途中の値を自分で持つ（repeatWork）。
	confirmed Repeat
}

// NewShared は、空の Shared を、レジスターの履歴の設定を cfg にして作る。
func NewShared(cfg RegisterConfig) *Shared {
	sh := &Shared{}
	sh.registers.SetConfig(cfg)
	return sh
}

// Registers は、レジスターを返す。呼び出し側が読み書きしてよい。
func (s *Shared) Registers() *Registers { return &s.registers }

// clone は、s の複製を返す。その場で書き換える並び（レジスターの履歴と、入力の履歴）も複製するので、
// 複製への書き込みは s を変えない。
func (s *Shared) clone() *Shared {
	c := *s
	c.registers.history = slices.Clone(s.registers.history)
	c.hist = s.hist.clone()
	return &c
}

// Attach は、この State が使う Shared を sh にする。State を作った後、キーを渡す前に呼ぶ。
// 記録している途中のマクロは Shared に無い。キーを受ける画面ごとに、AttachRecorder で渡す。
//
// req: FR-05, FR-06, FR-58, FR-447
func (s *State) Attach(sh *Shared) {
	s.Shared = sh
	s.useValues(&sh.confirmed.repeatValues)
}

// DetachShared は、この State が指す Shared を使い捨ての複製に差し替え、元の Shared へ戻す関数を返す。
// 戻すまでの間、この State でのレジスター、入力の履歴、ドットリピートの対象などへの書き込みは、ほかの State から見えず、戻すと捨てる。
//
// カーソルの無いバッファに、保留した操作の結果が後から届いたときに、呼び出し側（internal/editor）が ApplyDeferred の前後で使う。
// 利用者は別のバッファで操作を続けているので、消した文字列をレジスターの履歴の先頭に積むと、続けて打つ p が貼る文字列が替わる。
//
// req: FR-18, FR-51
func (s *State) DetachShared() (restore func()) {
	saved := s.Shared
	s.Attach(saved.clone())
	return func() { s.Attach(saved) }
}
