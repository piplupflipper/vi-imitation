package command

import (
	"github.com/piplupflipper/vi-imitation/internal/editcmd"
	"github.com/piplupflipper/vi-imitation/internal/fold"
)

// 折りたたみ（FR-465、FR-467。基本設計 6.7 の「折りたたみ」）の、コマンドの側の扱いである。
//
// 範囲と開閉の状態の表（fold.Table）は呼び出し側（internal/editor）が持ち、State.Folds で引く。閉じた範囲は、最初の行だけが残る 1 行になる。
//
//   - za、zc、zo、zC、zO、zM、zR（actFold、actFoldAll）が開閉する。閉じて隠れた行にいるカーソルは、残る行へ移す（LeaveHidden）
//   - j、k、gj、gk、回数を付けた $ は、閉じた範囲を 1 行として動く（target の Request.Folds）
//   - スクロールの操作は、隠した行を除いて数えた行の番号（見えている行の番号。fold.Table の Index）の上で、internal/scroll を使う
//     （scrollView、setView、viewLine）
//   - 閉じた範囲に着いたときに開くか（FR-468）と、閉じた範囲の上の編集の対象（FR-469）は、foldedit.go にある

// NoFoldError は、za などで、カーソルの位置に折りたためる範囲が無いことを表す（Neovim の E490）。
// ErrFailed を包まないので、呼び出し側（internal/editor）はメッセージの行に出す。
type NoFoldError struct{}

func (*NoFoldError) Error() string { return "E490: 折りたためる範囲がありません" }

// folds は、折りたたみの表を返す。無ければ nil で、fold.Table のメソッドは nil でも範囲の無い表として働く。
func (s *State) folds() *fold.Table {
	if s.Folds == nil {
		return nil
	}
	return s.Folds()
}

// LeaveHidden は、カーソルが閉じた範囲の隠した行にあれば、残る行（範囲の最初の行）の望みの列へ移す。望みの列は変えない。
// 見比べの間に、もう片側の操作が範囲を閉じたときは、呼び出し側（internal/editor）が呼ぶ。
//
// req: FR-467, FR-507
func (s *State) LeaveHidden() {
	if l := s.folds().Head(s.cursor.Line); l != s.cursor.Line {
		s.cursorToLine(l)
	}
}

// foldKind は、カーソルの行か選択の行の範囲を開閉するキー（actFold）の種類である。
type foldKind int

const (
	foldToggle       foldKind = iota // za
	foldClose                        // zc
	foldOpen                         // zo
	foldCloseRecurse                 // zC
	foldOpenRecurse                  // zO
)

// actFold は、za、zc、zo、zC、zO である。動きは Neovim 0.12.5 に合わせた（internal/fold の toggle.go）。
//
//   - zo は、カーソルの行を隠している最も外側の範囲を、回数の段だけ開く。zc は、開いている最も内側の範囲を、回数の段だけ閉じる
//     （閉じた行の上では、その 1 つ外を閉じる）。za は、閉じた行の上なら zo、そうでなければ zc と同じである
//   - zO は、カーソルの行を隠している範囲と、その中のすべての範囲を開く。zC は、カーソルの行を含むすべての範囲を閉じる。回数は使わない
//   - ビジュアルモードの zc、zo、zC、zO は、選んだ行のそれぞれに働き、ノーマルモードへ戻って、カーソルを選択の始まりへ移す。回数は使わない。
//     za は、ビジュアルモードのまま、カーソルの行の範囲だけを変える
//   - 折りたためる範囲が無ければ、誤り（NoFoldError）にする。ビジュアルモードでは、選んだ行のどれにも無いときだけである
//   - 閉じて隠れた行にいるカーソルは、残る行へ移す。Neovim は、画面では残る行に描くが、カーソルの位置は隠れた行のままにする
//
// req: FR-467
func actFold(kind foldKind) actionFunc {
	return func(s *State, cmd editcmd.Command) error {
		t := s.folds()
		line, found := s.cursor.Line, false
		opening, recurse := kind == foldOpen || kind == foldOpenRecurse, kind == foldOpenRecurse || kind == foldCloseRecurse
		switch {
		case kind == foldToggle:
			found = t.Toggle(line, cmd.Count)
		case s.mode.visual():
			rg := s.visualRegion()
			found = t.Range(rg.r.Start.Line, rg.endLine, opening, recurse)
			s.exitVisual()
			s.setCursorNormal(rg.start)
		case kind == foldOpen:
			found = t.Open(line, cmd.Count)
		case kind == foldClose:
			found = t.Close(line, cmd.Count)
		case opening:
			found = t.OpenRecursive(line)
		default:
			found = t.CloseRecursive(line)
		}
		if !found {
			return &NoFoldError{}
		}
		s.LeaveHidden()
		return nil
	}
}

// actFoldAll は、zM（closed が true）と zR である。すべての範囲を、中の範囲も含めて閉じるか開く。
// zM の後に zo で外側の範囲を開くと、中の範囲は閉じたままである。範囲が無くても失敗しない（Neovim と同じ）。
//
// req: FR-467
func actFoldAll(closed bool) actionFunc {
	return func(s *State, _ editcmd.Command) error {
		if t := s.folds(); closed {
			t.CloseAll()
		} else {
			t.OpenAll()
		}
		s.LeaveHidden()
		return nil
	}
}
