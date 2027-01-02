package command

// TakeOver は、カーソルのあるバッファが prev の State からこの State へ移るときに、記録している途中のマクロを引き継ぐ。
// 呼び出し側（internal/editor）は、バッファを切り替えるたびと、バッファの State を作り直すたびに呼ぶ。
// レジスター、直前の検索、ドットリピートの値などは、全ての State が同じものを使う（Shared）ので、引き継ぐ処理は無い。
//
// マクロを記録している途中なら、prev の記録を止めずにこの State へ移し、この State で続ける（qa:bn<CR>jq は、
// :bn の前後のキーをまとめて a に記録する。Vim 9.1 と同じ）。prev は記録していない状態に戻す。
// キーを打つ編集の client が替わるだけのときは呼ばない。記録は、記録を始めた client のキーだけを入れる（基本設計 10 章の仮の扱い）。
//
// req: FR-05
func (s *State) TakeOver(prev *State) {
	if prev == nil || prev == s {
		return
	}
	s.macroRecord.recording, s.macroRecord.recorded = prev.macroRecord.recording, prev.macroRecord.recorded
	s.parser.SetRecording(s.macroRecord.recording != 0)
	if prev.macroRecord.recording != 0 {
		prev.macroRecord.recording, prev.macroRecord.recorded = 0, nil
		prev.parser.SetRecording(false)
	}
}
