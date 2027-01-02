package input

import (
	"strings"
	"testing"

	"github.com/piplupflipper/vi-imitation/internal/editcmd"
)

// testOps は、既定のキーの表の inTable の行が指す操作の、テスト用の宣言である。
// 本物の宣言は、同じ層の internal/command が持つので import できない。ここには、キーの解釈に使う項目（種類、モード、文字の引数）だけを本物と同じに書く。
// 本物の表と既定のキーの表が合うことは、internal/editor の TestOperations が確かめる。
var testOps = func() *editcmd.Table {
	none := editcmd.Traits{Edits: editcmd.EditsNone}
	t, err := editcmd.NewTable(
		editcmd.Operation{
			ID: "replace-char", Kind: editcmd.OpAction, Modes: editcmd.MapNormal, TakesChar: true, Description: "テスト",
			Traits: editcmd.Traits{Edits: editcmd.EditsText},
		},
		editcmd.Operation{ID: "page-down", Kind: editcmd.OpAction, Modes: editcmd.MapNormal | editcmd.MapVisual, Description: "テスト", Traits: none},
		editcmd.Operation{ID: "suspend", Kind: editcmd.OpAction, Modes: editcmd.MapNormal | editcmd.MapVisual, Description: "テスト", Traits: none},
	)
	if err != nil {
		panic(err)
	}
	return t
}()

// inTable の行は、操作の表の宣言で埋まり、キーが働くモードだけを狭められる。ほかの行は、行に書いた宣言を使う。
// 宣言が無い行、両方にある行、宣言に無いモードを書いた行は、表を書いた誤りとして panic する。
func TestSpecResolve(t *testing.T) {
	both := MapNormal | MapVisual
	for _, tt := range []struct {
		s    spec
		want resolvedSpec
	}{
		{
			spec{keys: "r", id: "replace-char", inTable: true},
			resolvedSpec{spec{keys: "r", id: "replace-char", inTable: true, takesChar: true, modes: MapNormal, desc: "テスト"}, BindAction, MapNormal},
		},
		{
			spec{keys: "x", id: "page-down", inTable: true},
			resolvedSpec{spec{keys: "x", id: "page-down", inTable: true, modes: both, desc: "テスト"}, BindAction, both},
		},
		{
			spec{keys: "x", id: "page-down", inTable: true, modes: MapVisual},
			resolvedSpec{spec{keys: "x", id: "page-down", inTable: true, modes: MapVisual, desc: "テスト"}, BindAction, both},
		},
		{ // 宣言が行にある操作の種類とモードの既定は、行のある表の種類で決まる
			spec{keys: "x", id: "delete", desc: "消す"},
			resolvedSpec{spec{keys: "x", id: "delete", desc: "消す", modes: both}, BindOperator, both},
		},
	} {
		if got := tt.s.resolve(BindOperator, testOps); got != tt.want {
			t.Errorf("%+v = %+v, want %+v", tt.s, got, tt.want)
		}
	}

	for _, tt := range []struct {
		s    spec
		want string
	}{
		{spec{keys: "x", id: "no-such-operation", inTable: true}, "操作の表に無い"},
		{spec{keys: "r", id: "replace-char", inTable: true, desc: "置き換える"}, "両方にある"},
		{spec{keys: "r", id: "replace-char", desc: "置き換える"}, "両方にある"},
		{spec{keys: "r", id: "replace-char"}, "両方にある"},
		{spec{keys: "r", id: "replace-char", inTable: true, modes: MapVisual}, "含まれない"},
		{spec{keys: "r", id: "replace-char", inTable: true, modes: both}, "含まれない"},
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

// 一部のモードだけで働く既定のキーは、ほかのモードの同じキーの操作と衝突しない（delete の別名である、ビジュアルモードの x と、ノーマルモードの x）。
// 操作は、そのキーが働かないモードにも、設定の keymap で割り当てられる。
//
// req: FR-03, FR-126
func TestKeyModes(t *testing.T) {
	tables := builtinTables
	t.Cleanup(func() { builtinTables = tables })
	builtinTables = []struct {
		kind  BindingKind
		specs []spec
	}{{BindAction, []spec{{keys: "x", id: "delete-char", desc: "消す"}, {keys: "x", id: "page-down", inTable: true, modes: MapVisual}}}}
	km, errs := builtinKeymap(testOps, nil)
	if len(errs) != 0 {
		t.Fatal(errs)
	}
	for mode, want := range map[MapMode]string{MapNormal: "delete-char", MapVisual: "page-down"} {
		if b, ok := km.Lookup(mode, editcmd.MustParseKeys("x")); !ok || b.Ref.ID != want {
			t.Errorf("%s の x = %+v, %v, want %s", ModeName(mode), b, ok, want)
		}
		if b, err := UserBinding(testOps, mode, editcmd.MustParseKeys("<F2>"), "page-down"); err != nil || b.Modes != mode {
			t.Errorf("UserBinding(%s, page-down) = %+v, %v", ModeName(mode), b, err)
		}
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
