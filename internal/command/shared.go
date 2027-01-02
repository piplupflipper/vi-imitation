package command

import "slices"

// Shared は、Vim でエディタ全体に 1 つの編集の値のうち、全ての State が同じものを読み書きするものである（FR-58）。
// server では、全ての client とバッファで 1 つになる。
//
// 値は複製せず、State がポインターで同じものを指す（State.TakeOverShared）。New が作る State は専用の Shared を持ち、
// 呼び出し側（internal/editor）が、カーソルのあるバッファかキーを打つ client が替わるときに、それまで使っていた Shared を指させる。
// State と同じく、イベントループの goroutine 1 つだけが触る。
//
// ドットリピートの対象、直前の検索、直前の f、直前に入力した囲みなどもエディタ全体に 1 つの値だが、ここには置かない。
// 再生と、期限 0 で保留した操作が、途中の作業の値としても使うためである。State が持ち、TakeOverShared が複製して引き継ぐ。
type Shared struct {
	registers Registers
	// hist は、コマンドラインと検索の入力の履歴である（cmdhistory.go。FR-446）。
	hist histories
}

// clone は、s の複製を返す。その場で書き換える並び（レジスターの履歴と、入力の履歴）も複製するので、
// 複製への書き込みは s を変えない。
func (s *Shared) clone() *Shared {
	c := *s
	c.registers.history = slices.Clone(s.registers.history)
	c.hist = s.hist.clone()
	return &c
}
