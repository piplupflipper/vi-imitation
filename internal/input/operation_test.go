package input

import (
	"strings"
	"testing"

	"github.com/piplupflipper/vi-imitation/internal/editcmd"
)

// testOps は、既定のキーの表が keys と id だけで指す操作の、テスト用の宣言である。
// 本物の宣言は、同じ層の internal/command が持つので import できない。ここには、キーの解釈に使う項目（種類、モード、文字の引数）だけを本物と同じに書く。
// 本物の表と既定のキーの表が合うことは、internal/editor の TestOperations が確かめる。
var testOps = func() *editcmd.Table {
	t, err := editcmd.NewTable(
		editcmd.Operation{ID: "replace-char", Kind: editcmd.OpAction, Modes: editcmd.MapNormal, TakesChar: true, Description: "テスト"},
		editcmd.Operation{ID: "page-down", Kind: editcmd.OpAction, Modes: editcmd.MapNormal | editcmd.MapVisual, Description: "テスト"},
		editcmd.Operation{ID: "suspend", Kind: editcmd.OpAction, Modes: editcmd.MapNormal | editcmd.MapVisual, Description: "テスト"},
	)
	if err != nil {
		panic(err)
	}
	return t
}()

// keys と id だけの行は、操作の表の宣言で埋まる。宣言のある行は、表に無い操作として、行の宣言を使う。
// 宣言がどちらにも無い行と、両方にある行は、表を書いた誤りとして panic する。
func TestSpecResolve(t *testing.T) {
	kind, s := spec{keys: "r", id: "replace-char"}.resolve(BindMotion, testOps)
	if want := (spec{keys: "r", id: "replace-char", takesChar: true, modes: MapNormal, desc: "テスト"}); kind != BindAction || s != want {
		t.Errorf("参照だけの行 = %v, %+v, want %+v", kind, s, want)
	}
	own := spec{keys: "x", id: "delete-char", desc: "消す"}
	kind, s = own.resolve(BindAction, testOps)
	own.modes = MapNormal // 種類ごとの既定
	if kind != BindAction || s != own {
		t.Errorf("宣言のある行 = %v, %+v, want %+v", kind, s, own)
	}

	for _, tt := range []struct {
		s    spec
		want string
	}{
		{spec{keys: "x", id: "no-such-operation"}, "宣言が無い"},
		{spec{keys: "r", id: "replace-char", desc: "置き換える"}, "両方にある"},
	} {
		func() {
			defer func() {
				if got, _ := recover().(string); !strings.Contains(got, tt.want) {
					t.Errorf("%+v: panic = %q, want %q", tt.s, got, tt.want)
				}
			}()
			tt.s.resolve(BindAction, testOps)
		}()
	}
}

// 操作の表の宣言は、キーの登録、操作の ID の一覧、設定の keymap の割り当てに、同じ内容で入る。同じ操作を指す 2 つのキーは、一覧では 1 件になる。
//
// req: FR-03, FR-126
func TestOperationTableRows(t *testing.T) {
	km := DefaultKeymap(testOps)
	for _, op := range testOps.All() {
		n := 0
		for _, a := range Actions(testOps) {
			if a.ID != op.ID {
				continue
			}
			n++
			if a.Kind != op.Kind || a.Modes != op.Modes || a.Description != op.Description || a.takesChar != op.TakesChar {
				t.Errorf("Actions の %s = %+v, want %+v", op.ID, a, op)
			}
		}
		if n != 1 {
			t.Errorf("Actions に %s が %d 件ある", op.ID, n)
		}
		b, err := UserBinding(testOps, MapNormal, editcmd.MustParseKeys("<F2>"), op.ID)
		if err != nil || b.Kind != op.Kind || b.TakesChar != op.TakesChar || b.Description != op.Description {
			t.Errorf("UserBinding(%s) = %+v, %v", op.ID, b, err)
		}
	}
	for keys, id := range map[string]string{"r": "replace-char", "<PageDown>": "page-down", "<C-f>": "page-down", "<C-z>": "suspend"} {
		b, ok := km.Lookup(MapNormal, editcmd.MustParseKeys(keys))
		op, _ := testOps.Get(id)
		if !ok || b.Ref != builtin(id) || b.Kind != op.Kind || b.Modes != op.Modes || b.TakesChar != op.TakesChar || b.Description != op.Description {
			t.Errorf("%s = %+v, %v, want %+v", keys, b, ok, op)
		}
	}
}
