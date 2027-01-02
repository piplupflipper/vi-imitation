package command

import (
	"slices"

	"github.com/piplupflipper/vi-imitation/internal/command/target"
	"github.com/piplupflipper/vi-imitation/internal/editcmd"
)

// Shared は、Vim でエディタ全体に 1 つの編集の値である（FR-58）。server では、全ての client とバッファで 1 つになる。
//
// 値は複製せず、State がポインターで同じものを指す（State.TakeOverShared）。New が作る State は専用の Shared を持ち、
// 呼び出し側（internal/editor）が、カーソルのあるバッファかキーを打つ client が替わるときに、それまで使っていた Shared を指させる。
// State と同じく、イベントループの goroutine 1 つだけが触る。
//
// 直前の検索のパターン、一致の色を消した状態、直前の :s も、エディタ全体に 1 つの値だが、ex.State にあるので、
// TakeOverShared が State ごとに代入する。マクロを記録している途中の状態は、client ごとの値なので含めない。
type Shared struct {
	registers Registers
	// hist は、コマンドラインと検索の入力の履歴である（cmdhistory.go。FR-446）。
	hist histories
	// lastFind は、; と , が繰り返す直前の f、F、t、T の検索である。
	lastFind target.Find

	// dot は、ドットリピートの対象である（FR-06）。マクロの再生の間は、再生専用の置き場を兼ねる（State.play）。
	dot *editcmd.Command
	// lastChange は、再生（@a）ではない直前の変更である。マクロの再生の置き場の初期値にする（FR-57）。
	// dot が再生ではない値の間は、dot より古いことがある（再生の始まりと終わりの noteChange で追いつく）。
	lastChange *editcmd.Command
	dotVisual  visualExtent
	// dotLines は、インサートモードの入力の記録をドットリピートの対象にしたときの、入力の位置を置いた行の範囲の大きさである（FR-141）。
	dotLines dotLines

	// lastSurrounds は、直前に入力欄で入力した囲みである（囲みの文字の I。FR-488）。
	lastSurrounds lastSurrounds
	// searchBackward は、直前の検索（/、?、*、#）が後ろ向きだったかである。n と N の向きを決める。
	searchBackward bool
	lastPlayed     rune // @@ が再生するレジスター
}

// clone は、s の複製を返す。その場で書き換える並び（レジスターの履歴と、入力の履歴）も複製するので、
// 複製への書き込みは s を変えない。dot などが指す値は、作った後に書き換えないので複製しない。
func (s *Shared) clone() *Shared {
	c := *s
	c.registers.history = slices.Clone(s.registers.history)
	c.hist = s.hist.clone()
	return &c
}
