package command

import (
	"slices"
	"strings"

	"github.com/piplupflipper/vi-imitation/internal/command/target"
	"github.com/piplupflipper/vi-imitation/internal/editcmd"
)

// 囲みの文字の f、i（FR-488）と、t、T（FR-490、FR-491）の入力欄（基本設計 4.8）。
//
// 入力欄は、/ と ? のパターンの入力（search.go）と同じ作りである。対象を決める前に、文字列を待っている値を State に取っておいて
// コマンドラインモードへ移り、<CR> で受け取った文字列を値に入れて実行し直す。
//
//   - 打ったキーは State の中だけで処理するので、マクロに記録した入力も、再生でそのまま入力欄へ入る。拡張機能の 1 行の入力の問い
//     （input/ask）は、本体（internal/editor）が答えを待つ作りで、再生の中では使えないので、描画だけを同じにした
//   - 対象と囲みは、<CR> の時点のカーソルと選択から求める。入力の途中に、ほかの client か拡張機能が本文を変えても、ずらした後の
//     カーソルから求め直すので、古い位置の文字を変えない（ShiftPositions）
//   - 取り消し（<Esc> と、空の行の <BS>）では、値を捨てるだけなので、本文もドットリピートの対象も変わらない
//   - 受け取った文字列は編集コマンドの値に残るので、ドットリピートは入力欄を出さない

// surroundInput は、囲みの文字列を入力している間の、文字列を待っている編集コマンドの値である。
type surroundInput struct {
	cmd editcmd.Command
	// slot は、文字列を入れる囲みの指定の、cmd.Surrounds の添字である。targetSlot なら cmd.Target.Surround である。
	slot int
	// back は、入力を終えたときに戻るモード（ノーマルモードかビジュアルモード）である。
	back Mode
	// prompts は、順に聞く問いの文、texts は、受け取った文字列である。
	prompts, texts []string
	// add は、足す囲みの文字列か（探す囲みなら false）である。
	add bool
}

// targetSlot は、テキストオブジェクトの囲みの指定（Target.Surround）を指す surroundInput.slot の値である。
const targetSlot = -1

// lastSurrounds は、直前に i で入力した囲みである（囲みの文字の I）。Entered が false なら、まだ無い。
// 足す囲みと探す囲みを別に覚える（vim-sandwich と同じ）。
type lastSurrounds struct{ added, searched editcmd.Surround }

// surroundAddsFrom は、値 cmd の Surrounds のうち、足す囲みの最初の添字を返す。それより前は、探す囲みである。
func surroundAddsFrom(cmd editcmd.Command) int {
	if cmd.Kind == editcmd.KindAction {
		switch cmd.Action.ID {
		case "surround-delete", "surround-replace":
			return 1
		}
	}
	return 0
}

// surroundPrompts は、囲みの文字 c を足すとき（add が true）か探すときに、入力欄で聞く文字列の問いの文を返す。聞かないなら nil である。
// fromTag は、タグを別の囲みに替えると打った文字だけで分かるか（srt と srT）で、名前だけを替えることを問いの文に出すのに使う。
// srb とビジュアルモードの sr では、見つける囲みがタグとは限らないので、タグを足すときと同じ文にする。
// 文字列を聞く種類を足すときは、ここに行を足し、editcmd.SurroundAsks にも足す（種類を足すときに触る場所の全部は surround.go の先頭）。
func surroundPrompts(c rune, add, fromTag bool) []string {
	switch {
	case c == 'f' && add:
		return []string{"関数名: "}
	case c == 't' && add && fromTag:
		return []string{"タグ名: "}
	case (c == 't' || c == 'T') && add:
		return []string{"タグ: "}
	case c == 'i':
		return []string{"前の文字列: ", "後ろの文字列: "}
	}
	return nil
}

// surroundReady は、囲みの操作の値 cmd を、実行できる形にして返す。
//
//   - sd と sr の 1 つ目の文字の b は、sdb と srb にする（FR-485）
//   - 入力欄で聞く囲みがあれば、入力欄を出し、ok を false で返す。受け取った後に、もう一度 executeCommand から実行する
//   - まだ受け取っていない囲みの文字があれば（SurroundsLeft）、Parser に戻して続きを待ち、ok を false で返す
//   - 対象が / か ? で、囲みの文字をまだ 1 つも受け取っていなければ、待つ前に検索する。囲むテキストが無ければ待たない（searchForSurround）
//   - I は、直前に i で入力した文字列にする。無ければ失敗する
//
// 囲みの操作でなければ、cmd をそのまま返す。
//
// req: FR-73, FR-485, FR-487, FR-488, FR-490
func (s *State) surroundReady(cmd editcmd.Command) (ready editcmd.Command, ok bool, err error) {
	if len(cmd.Surrounds) == 0 && cmd.Target.Surround.Char == 0 && cmd.SurroundsLeft == 0 {
		return cmd, true, nil
	}
	from := surroundAddsFrom(cmd)
	if sp := cmd.Target.Surround; !sp.Entered {
		if ps := surroundPrompts(sp.Char, false, false); ps != nil {
			s.startSurroundInput(surroundInput{cmd: cmd, slot: targetSlot, prompts: ps})
			return cmd, false, nil
		}
	}
	fromTag := from == 1 && len(cmd.Surrounds) > 0 && (cmd.Surrounds[0].Char == 't' || cmd.Surrounds[0].Char == 'T')
	for i, sp := range cmd.Surrounds {
		if ps := surroundPrompts(sp.Char, i >= from, fromTag); ps != nil && !sp.Entered {
			s.startSurroundInput(surroundInput{cmd: cmd, slot: i, prompts: ps, add: i >= from})
			return cmd, false, nil
		}
	}
	if cmd.SurroundsLeft > 0 {
		if _, search := s.patternDelim(cmd.Target); search && len(cmd.Surrounds) == 0 {
			if found, searchErr := s.searchForSurround(cmd); !found || searchErr != nil {
				return cmd, false, searchErr
			}
		}
		s.parser.Resume(cmd)
		return cmd, false, nil
	}
	recall := func(sp *editcmd.Surround, last editcmd.Surround) {
		if sp.Char != 'I' || sp.Entered {
			return
		}
		if !last.Entered {
			err = failf("no previous surround input")
		}
		*sp = last
	}
	recall(&cmd.Target.Surround, s.lastSurrounds.searched)
	if slices.ContainsFunc(cmd.Surrounds, func(sp editcmd.Surround) bool { return sp.Char == 'I' }) {
		cmd.Surrounds = slices.Clone(cmd.Surrounds) // 値は、ドットリピートの記録と共有している
		for i := range cmd.Surrounds {
			last := s.lastSurrounds.searched
			if i >= from {
				last = s.lastSurrounds.added
			}
			recall(&cmd.Surrounds[i], last)
		}
	}
	if err != nil {
		return cmd, false, err
	}
	if from == 1 && cmd.Surrounds[0].Char == 'b' && !cmd.Surrounds[0].Entered {
		cmd.Action.ID += "-auto" // surround-delete-auto と surround-replace-auto
		cmd.Surrounds = cmd.Surrounds[1:]
	}
	return cmd, true, nil
}

// searchForSurround は、対象が / か ? の sa（パターンを受け取った値 cmd）の検索を、囲みの文字を待つ前に 1 回行い、囲むテキストがあるかを返す。
//
// vim-sandwich は、パターンの <CR> で検索してから囲みの文字を聞くので、見つからなければ聞かず、続くキーはふつうのコマンドになる。
// 一致がカーソルの位置だけのとき（端で折り返して戻った）も聞かない。直前の検索のパターン、ジャンプリスト、通知も、この時点で変わる。
// 範囲は覚えない。待つ間にほかの client か拡張機能が本文を変えても古い位置を囲まないように、囲みの文字がそろってから検索し直す。
//
// req: FR-73
func (s *State) searchForSurround(cmd editcmd.Command) (found bool, err error) {
	res, err := s.resolveMotion(cmd.Target, cmd, target.AnyOperator)
	if err != nil {
		return false, err
	}
	return res.Pos != s.cursor, nil
}

// startSurroundInput は、囲みの文字列を入力するコマンドラインモードへ移る。
func (s *State) startSurroundInput(in surroundInput) {
	in.back = s.mode
	s.surround = &in
	s.cmdline = s.cmdline[:0]
	s.mode = ModeCommandLine
	s.beginHistory()
}

// InputPrompt は、本体が 1 行の文字列を聞く入力欄（囲みの関数名と文字列）を出しているなら、その問いの文を返す。
// 打っている中身は CommandLine で返す。: と / と ? の入力の間は、ok が false である。
//
// req: FR-488
func (s *State) InputPrompt() (prompt string, ok bool) {
	if s.surround == nil {
		return "", false
	}
	return s.surround.prompts[len(s.surround.texts)], true
}

// cancelSurround は、囲みの文字列の入力を取り消し、入力を始めたモードへ戻る。待っていた値は捨てる。
// ビジュアルモードから始めたなら、選択を残したままビジュアルモードへ戻る（/ の取り消しと同じ）。
func (s *State) cancelSurround() {
	s.mode = s.surround.back
	s.surround = nil
	s.cmdline = s.cmdline[:0]
}

// surroundInputText は、入力欄へ入れる文字列 text を 1 行にして返す。末尾の改行は全部捨て、途中の改行は 1 つにつき空白 1 つにする。
// "\r\n" は改行 1 つと数える。ほかの文字は変えない。入力欄の文字列はそのまま本文に入るので、改行も CR も残さない。
//
// req: FR-488
func surroundInputText(text string) string {
	text = strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\r", "\n")
	return strings.ReplaceAll(strings.TrimRight(text, "\n"), "\n", " ")
}

// finishSurround は、<CR> で決めた文字列 text を受け取る。続けて聞く文字列があれば次を聞き、そろったら、取っておいた値に入れて実行する。
//
// 改行は、貼り付け（Paste）では入力欄へ入れる前に除いてある。文字のキーとしての改行は、: への貼り付けを記録したマクロの再生が
// 入力欄の中で続いたとき（途中で再生するレジスターを、記録の後に書き換えたときなど）と、設定のキーマップに改行の文字をそのまま書いたときに入りうるので、ここでも同じ規則で除く。
//
// 関数名が空か、探す囲みの前か後ろの文字列が空なら、失敗して何も変えない。足す囲みでは、片方が空でもよい（空の側には足さない）。
// 探す囲みの前の文字列が空のときは、後ろの文字列を聞かずに失敗する（vim-sandwich と同じ）。
// タグが空か、タグの名前を読み取れないとき（expandTag）も、失敗して何も変えない。
//
// req: FR-488, FR-490, FR-491
func (s *State) finishSurround(text string) {
	in := s.surround
	text = surroundInputText(text)
	in.texts = append(in.texts, text)
	if text == "" && (!in.add || len(in.prompts) == 1) {
		s.cancelSurround()
		s.fail(failf("empty surround input"))
		return
	}
	if len(in.texts) < len(in.prompts) {
		return
	}
	s.mode = in.back
	s.surround = nil
	cmd := in.cmd
	sp := editcmd.Surround{Former: in.texts[0], Entered: true}
	if len(in.texts) > 1 {
		sp.Latter = in.texts[1]
	}
	if in.slot == targetSlot {
		sp.Char = cmd.Target.Surround.Char
		cmd.Target.Surround = sp
	} else {
		sp.Char = cmd.Surrounds[in.slot].Char
		if sp.Char == 't' || sp.Char == 'T' {
			var ok bool
			if sp.Former, sp.Latter, ok = expandTag(text, s.jsx()); !ok {
				s.fail(failf("no tag name in %q", text))
				return
			}
		}
		cmd.Surrounds = slices.Clone(cmd.Surrounds)
		cmd.Surrounds[in.slot] = sp
	}
	switch {
	case sp.Char != 'i':
	case in.add:
		s.lastSurrounds.added = sp
		s.confirm(itemAdded)
	default:
		s.lastSurrounds.searched = sp
		s.confirm(itemSearched)
	}
	s.run(cmd)
}

// baseMode は、パターンか囲みの文字列を入力している間なら、入力を終えたときに戻るモードを返す。そうでなければ今のモードを返す。
// 入力の間も、選択とカーソルは戻るモードのものとして保つ（ShiftPositions）。
func (s *State) baseMode() Mode {
	if s.mode == ModeCommandLine {
		switch {
		case s.search.pending != nil:
			return s.search.pending.back
		case s.surround != nil:
			return s.surround.back
		}
	}
	return s.mode
}
