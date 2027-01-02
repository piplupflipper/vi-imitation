package command

// TakeOver は、カーソルのあるバッファが prev の State からこの State へ移るときに、Vim でエディタ全体に 1 つの状態を引き継ぐ。
// 呼び出し側（internal/editor）は、バッファを切り替えるたびと、バッファの State を作り直すたびに呼ぶ。
//
// 引き継ぐのは、レジスター、直前の検索（n、N）と一致の色を消した状態（:nohlsearch）、直前の :s（:s//~/ と ~）、直前の f、F、t、T（;、,）、
// ドットリピートの値、@@ のレジスター、マクロの記録である。
// マクロを記録している途中なら、prev の記録を止めずにこの State へ移し、この State で続ける（qa:bn<CR>jq は、
// :bn の前後のキーをまとめて a に記録する。Vim 9.1 と同じ）。prev は記録していない状態に戻す。
//
// req: FR-05, FR-06
func (s *State) TakeOver(prev *State) {
	if prev == nil || prev == s {
		return
	}
	s.TakeOverShared(prev)
	s.macroRecord.recording, s.macroRecord.recorded = prev.macroRecord.recording, prev.macroRecord.recorded
	s.parser.SetRecording(s.macroRecord.recording != 0)
	if prev.macroRecord.recording != 0 {
		prev.macroRecord.recording, prev.macroRecord.recorded = 0, nil
		prev.parser.SetRecording(false)
	}
}

// TakeOverShared は、TakeOver のうち、マクロの記録を除いたもの（レジスター、直前の検索、直前の :s、直前の f、ドットリピートの値、
// @@ のレジスター、直前に入力した囲み（囲みの文字の I）、コマンドラインと検索の入力の履歴）を prev から引き継ぐ。記録の状態は、この State と prev のそれぞれに残す。
// 入力している行の、履歴をたどる状態（walk）も引き継がない。
//
// レジスターと入力の履歴は、prev と同じ Shared を指すので、引き継いだ後のどちらの State での書き込みも、もう片方で読める。
// ほかの値は複製なので、引き継いだ後の書き込みは、次に呼ぶまで伝わらない。再生と、期限 0 で保留した操作は、これらの値を途中の作業の値としても使う。
// 共有すると、拡張機能の応答や外部のコマンドを待つ間に別の client が打ったキーの値が、止めている処理に混ざる。
//
// 段階 3 の server で、キーを打つ編集の client が替わるときに呼ぶ（基本設計 1.2、4.4）。
// レジスターなどは client の間で共有し（FR-58）、マクロの記録は記録を始めた client のキーだけを記録する（基本設計 10 章の仮の扱い）。
//
// req: FR-58, FR-447
func (s *State) TakeOverShared(prev *State) {
	if prev == nil || prev == s {
		return
	}
	s.Shared = prev.Shared
	// 一致の色を消した状態（FR-138）は、直前の検索と組で引き継ぐ。値は消したときに作り、後から書き換えないので共有してよい。
	s.Ex.LastPattern, s.searchBackward, s.Ex.ClearedHighlight = prev.Ex.LastPattern, prev.searchBackward, prev.Ex.ClearedHighlight
	s.Ex.LastSubstitute = prev.Ex.LastSubstitute
	s.lastFind = prev.lastFind
	s.dot, s.lastChange, s.dotVisual, s.dotLines = prev.dot, prev.lastChange, prev.dotVisual, prev.dotLines
	s.lastPlayed = prev.lastPlayed
	s.lastSurrounds = prev.lastSurrounds
}
