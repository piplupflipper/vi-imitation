package editcmd

import (
	"strings"
	"testing"
)

// 操作の表は、登録の順を保ち、ID で引ける。足りない項目、矛盾する性質、重なる ID のある宣言では作れない。
func TestTable(t *testing.T) {
	a := Operation{ID: "a", Kind: OpAction, Modes: MapNormal, Description: "A", Traits: Traits{Edits: EditsText, Repeats: true}}
	b := Operation{ID: "b", Kind: OpMotion, Modes: MapNormal | MapVisual, Description: "B", Traits: Traits{Edits: EditsNone}}
	tb, err := NewTable(b, a)
	if err != nil {
		t.Fatal(err)
	}
	if all := tb.All(); len(all) != 2 || all[0] != b || all[1] != a {
		t.Errorf("All = %+v", all)
	}
	if got, ok := tb.Get("a"); !ok || got != a {
		t.Errorf("Get(a) = %+v, %v", got, ok)
	}
	if got, ok := tb.Get("c"); ok {
		t.Errorf("Get(c) = %+v", got)
	}
	if _, ok := (*Table)(nil).Get("a"); ok || (*Table)(nil).All() != nil {
		t.Error("nil の表が空でない")
	}

	change := func(f func(op *Operation)) Operation {
		op := a
		f(&op)
		return op
	}
	for _, tt := range []struct {
		op   Operation
		want string
	}{
		{a, "duplicate ID"},
		{change(func(op *Operation) { op.ID = "" }), "without ID"},
		{change(func(op *Operation) { op.ID, op.Kind = "c", 0 }), "invalid kind"},
		{change(func(op *Operation) { op.ID, op.Kind = "c", OpAction+1 }), "invalid kind"},
		{change(func(op *Operation) { op.ID, op.Modes = "c", 0 }), "no modes"},
		{change(func(op *Operation) { op.ID, op.Description = "c", "" }), "no description"},
		{change(func(op *Operation) { op.ID, op.Traits = "c", Traits{} }), "edits not specified"},
		{change(func(op *Operation) { op.ID, op.Traits.Edits = "c", EditsText+1 }), "edits not specified"},
		{change(func(op *Operation) { op.ID, op.Traits.Edits = "c", EditsNone }), "repeats without edits"},
	} {
		if _, err := NewTable(a, tt.op); err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("NewTable(a, %+v): err = %v, want %q", tt.op, err, tt.want)
		}
	}
}
