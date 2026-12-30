package command

import (
	"slices"

	"github.com/piplupflipper/vi-imitation/internal/buffer"
	"github.com/piplupflipper/vi-imitation/internal/editcmd"
)

// インサートモードの補完（internal/editor の insertcomplete.go。FR-424〜FR-426。基本設計 6.3 の 2/2 の「確定と追加の編集」）が、
// キーの処理の外から、インサートモードの入力に編集とキーを足すための口である。
//
// 候補の挿入は、ふつうは確定のキーの KeyHook の中で SubstituteKey が行う。解決の答えを待ってから入れる候補（FR-425）は、
// 確定のキーの Feed が戻った後に入れるので、記録の置き換えだけを KeyHook の中で済ませ（SubstituteKey(record, nil)）、
// 挿入は InsertKeysUnrecorded で、追加の編集は ApplyInInsert で行う。待った後に確定をやめたら、DropRecordedTail で
// 置き換えた列を記録から取り除く。

// ApplyInInsert は、インサートモードの今の入力のアンドゥのグループに、編集の列 edits を 1 つのトランザクションとして足す
// （候補の追加の編集。FR-424、FR-426）。edits は buffer.Transaction と同じく、直前の編集までを当てた後の位置で数える。
// インサートモードを抜けずに当て、入力の記録（ドットリピートの対象）とマクロの記録には入れない。
// 変更は、処理中の Feed の結果（Feed の外で呼んだなら PendingChanges）に溜める。
// カーソルと同時の入力の位置はずらさない。呼び出し側が、返した変更で ShiftPositions を呼ぶ。
// インサートモードでなければ何もせず、ok が false である。
// カーソルキーで入力を区切った後（Vim の arrow_used）に呼ぶと、編集は新しいアンドゥの単位になる（補完の確定は候補の文字を入れた後に
// 呼ぶので、入力を始め直した後である）。
//
// req: FR-424, FR-426
func (s *State) ApplyInInsert(edits []buffer.Edit) (ch buffer.Change, ok bool, err error) {
	if s.mode != ModeInsert {
		return buffer.Change{}, false, nil
	}
	if len(edits) == 0 {
		return buffer.Change{Before: s.buf.Version(), After: s.buf.Version()}, true, nil
	}
	at := s.cursor
	ch, err = s.buf.Apply(buffer.Transaction{BaseVersion: s.buf.Version(), Edits: edits})
	if err != nil {
		return ch, false, err
	}
	s.buf.SetUndoCursor(at)
	s.res.Changes = append(s.res.Changes, ch)
	return ch, true, nil
}

// InsertKeysUnrecorded は、Feed の外から、キーの列 keys を KeyHook を通さずにインサートモードのキーとして解釈し、その結果を返す
// （解決を待ってから入れる補完の候補。FR-425）。記録中のマクロには記録しない（記録は、確定のキーの KeyHook の中の SubstituteKey が
// 置き換え済みである）。インサートモードの入力として入るので、ドットリピートの記録には入る（SubstituteKey と同じ）。
// 呼ぶ前に溜まっていた結果は捨てる（Feed が戻った後なので、呼び出し側は受け取り済みである）。インサートモードでなければ何もしない。
//
// req: FR-425, FR-426
func (s *State) InsertKeysUnrecorded(keys []editcmd.Key) Result {
	s.res = Result{}
	if s.mode != ModeInsert {
		return s.take()
	}
	for _, k := range keys {
		s.dispatch(k)
	}
	return s.take()
}

// DropRecordedTail は、記録中のマクロの末尾が keys なら、それを取り除いて true を返す（FR-426）。
// 記録していないか、末尾が keys でなければ何もせずに false を返す。keys が空なら何もせずに true を返す。
// 解決を待った後に補完の確定をやめたときに、確定のキーの KeyHook の中で置き換えた列（SubstituteKey(record, nil) の record）を
// 取り除くのに使う。待つ間はその client のキーを処理しないので、記録の末尾は置き換えた列のままである。
func (s *State) DropRecordedTail(keys []editcmd.Key) bool {
	if len(keys) == 0 {
		return true
	}
	n := len(s.macroRecord.recorded)
	if s.macroRecord.recording == 0 || n < len(keys) || !slices.Equal(s.macroRecord.recorded[n-len(keys):], keys) {
		return false
	}
	s.macroRecord.recorded = s.macroRecord.recorded[:n-len(keys)]
	return true
}

// InsertingAtSites は、インサートモードで、行ごとの同時の入力（FR-141。ビジュアルモードの I と A など）の間かを返す。
// インサートモードの補完は、この間は問い合わせない（FR-421）。
func (s *State) InsertingAtSites() bool {
	return s.mode == ModeInsert && len(s.insert.others) > 0
}
