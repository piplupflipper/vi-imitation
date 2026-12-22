package command

import (
	"reflect"
	"testing"

	"github.com/piplupflipper/vi-imitation/internal/command/ex"
)

// <C-z> は、ノーマルモードとビジュアルモードで背面へ移す動作を返し、ビジュアルモードはノーマルモードに戻す。
// 編集を禁止したバッファでも使える。インサートモードでは動作を返さない。
//
// req: FR-453
func TestSuspendKey(t *testing.T) {
	want := []ex.Action{{Kind: ex.ActionSuspend}}
	for _, keys := range []string{"<C-z>", "3<C-z>", "v<C-z>", "Vj<C-z>"} {
		s := setup(t, "|abc\ndef")
		s.buf.SetReadOnly(true)
		res := feedKeys(s, keys)
		last := res[len(res)-1]
		if last.Err != nil || !reflect.DeepEqual(last.Actions, want) {
			t.Errorf("%s: actions = %+v, err = %v", keys, last.Actions, last.Err)
		}
		if s.mode != ModeNormal {
			t.Errorf("%s: mode = %v, want ノーマルモード", keys, s.mode)
		}
	}
	s := setup(t, "|abc")
	for _, r := range feedKeys(s, "i<C-z>") {
		if len(r.Actions) != 0 {
			t.Errorf("インサートモードの <C-z>: actions = %+v", r.Actions)
		}
	}
	if s.mode != ModeInsert {
		t.Errorf("インサートモードの <C-z> の後の mode = %v", s.mode)
	}
}
