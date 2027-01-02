package command

import (
	"github.com/piplupflipper/vi-imitation/internal/buffer"
	"github.com/piplupflipper/vi-imitation/internal/editcmd"
)

// checkReadOnly は、編集を禁止したバッファで、cmd がテキストを変える操作かインサートモードへ移る操作なら、
// 実行の前に buffer.ErrReadOnly を返す（FR-85）。
//
// 断るのは、Vim 9.1 で 'modifiable' を切ったときに E21 になる操作に当たるものである。
// 本体のオペレーターと操作は、性質 Edits が EditsText のもの、ほかに、対象が再生ではない変更のドットリピート（.）を断る。
// 実行の前に断るので、d や x がレジスターを書き換えることも無い（Vim と同じ）。
// 拡張機能のオペレーターと操作は、テキストを変えるかを本体が知らないので、インサートモードへ移るもの（宣言の mode が insert）だけを断り、
// それ以外は問い合わせて、返ったトランザクションを buffer.Buffer.Apply が断る。
// マクロの再生（@a）は断らず、再生の中のテキストを変える操作が断られた時点で、FR-19 と同じく再生が止まる。
// 対象がマクロの再生の . も同じく断らない。. はレジスターの今の中身を再生し、再生の中で変更が起きたかどうかを問わない（FR-57）ので、
// 変更を含まないマクロ（ポップアップやペインの部品のキーだけのものなど）は、編集を禁止したバッファでも . で再生し直せる（#434）。
//
// req: FR-57, FR-85
func (s *State) checkReadOnly(cmd editcmd.Command) error {
	if !s.buf.ReadOnly() || !s.changesText(cmd) {
		return nil
	}
	if cmd.Kind == editcmd.KindRepeat && s.dot != nil && s.dot.Kind == editcmd.KindPlay {
		return nil
	}
	return buffer.ErrReadOnly
}

// changesText は、cmd がテキストを変えうる操作か、インサートモードへ移る操作かを返す。
// ドットリピート（.）は、対象を見ずに変えうるものとして扱う（対象が再生のときの例外は checkReadOnly が見る）。
func (s *State) changesText(cmd editcmd.Command) bool {
	switch cmd.Kind {
	case editcmd.KindOperator:
		if !cmd.Operator.Builtin() {
			return cmd.Mode == editcmd.ModeInsert
		}
		return !s.leavesText(cmd.Operator)
	case editcmd.KindAction:
		if !cmd.Action.Builtin() {
			return cmd.Mode == editcmd.ModeInsert
		}
		return !s.leavesText(cmd.Action)
	case editcmd.KindRepeat:
		return true
	case editcmd.KindMotion, editcmd.KindRecordStart, editcmd.KindRecordStop, editcmd.KindPlay:
	}
	return false
}

// leavesText は、ref が、本文を変えずインサートモードへも移らないと宣言した本体の操作（y など）であるかを返す。
// 表に無い操作と拡張機能の操作は、変えるかが分からないので false である。
func (s *State) leavesText(ref editcmd.Ref) bool {
	op, ok := s.ops.lookup(ref)
	return ok && op.Traits.Edits == editcmd.EditsNone
}
