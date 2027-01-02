package editcmd

import (
	"slices"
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
		{change(func(op *Operation) { op.ID, op.Internal = "c", true }), "internal operation with a description"},
		{change(func(op *Operation) { op.ID, op.Traits = "c", Traits{} }), "edits not specified"},
		{change(func(op *Operation) { op.ID, op.Traits.Edits = "c", EditsText+1 }), "edits not specified"},
		{change(func(op *Operation) { op.ID, op.Traits.Edits = "c", EditsNone }), "repeats without edits"},
		{change(func(op *Operation) { op.ID, op.NextMode = "c", ModeInsert }), "recorded instead"},
		{change(func(op *Operation) { op.ID, op.Modes = "c", MapInsert }), "recorded instead"},
		{change(func(op *Operation) { op.ID, op.NextMode, op.Traits = "c", ModeInsert, Traits{Edits: EditsNone} }), "insert mode without edits"},
		{change(func(op *Operation) { op.ID, op.Kind, op.Traits = "c", OpMotion, Traits{Edits: EditsText} }), "motion edits text"},
		{change(func(op *Operation) { op.ID, op.Kind, op.Traits = "c", OpTextObject, Traits{Edits: EditsText} }), "text object edits text"},
		{change(func(op *Operation) { op.ID, op.Traits.Jumps = "c", true }), "not a motion"},
		{change(func(op *Operation) { op.ID, op.Traits.Fold = "c", FoldOpenOnLineChange+1 }), "invalid fold rule"},
		{change(func(op *Operation) { op.ID, op.Kind, op.Traits.Fold = "c", OpOperator, FoldOpen }), "invalid fold rule"},
		{change(func(op *Operation) { op.ID, op.Traits.Fold = "c", FoldOpenOnLineChange }), "invalid fold rule"},
		{change(func(op *Operation) { op.ID, op.Kind = "c", OpOperator }), "line description"},
		{change(func(op *Operation) { op.ID, op.LineDescription = "c", "行" }), "line description"},
		{change(func(op *Operation) { op.ID, op.Args = "c", CharArgs{Kind: ArgChar, N: 2} }), "invalid character arguments"},
		{change(func(op *Operation) { op.ID, op.Modes = "c", MapOperatorPending }), "invalid modes"},
		{change(func(op *Operation) { op.ID, op.Modes, op.Args = "c", MapNormal|MapInsert, OneChar() }), "arguments in insert mode"},
	} {
		if _, err := NewTable(a, tt.op); err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("NewTable(a, %+v): err = %v, want %q", tt.op, err, tt.want)
		}
	}
}

// 文字の引数の取り方は、操作の種類ごとに、値に入れる場所のあるものだけを使える。
func TestCharArgsCheck(t *testing.T) {
	all := []OperationKind{OpMotion, OpOperator, OpTextObject, OpAction}
	for _, tt := range []struct {
		args CharArgs
		ok   []OperationKind
	}{
		{CharArgs{}, all},
		{OneChar(), all},
		{Surrounds(1), []OperationKind{OpOperator, OpTextObject, OpAction}},
		{Surrounds(2), []OperationKind{OpOperator, OpAction}},
		{SurroundsByCount(), []OperationKind{OpOperator, OpAction}},
		{CharArgs{N: 1}, nil},
		{CharArgs{Kind: ArgChar}, nil},
		{CharArgs{Kind: ArgChar, ByCount: true}, nil},
		{Surrounds(0), nil},
		{Surrounds(-1), nil},
		{CharArgs{Kind: ArgSurround, N: 1, ByCount: true}, nil},
		{PatternArg('/'), []OperationKind{OpMotion}},
		{PatternArg(0), nil},
		{CharArgs{Kind: ArgPattern, N: 1, Delim: '/'}, nil},
		{CharArgs{Kind: ArgChar, N: 1, Delim: '/'}, nil},
		{CharArgs{Kind: ArgSurround, N: 1, Delim: '/'}, nil},
		{CharArgs{Kind: ArgPattern + 1, N: 1}, nil},
	} {
		for _, kind := range all {
			if err := CheckCall(kind, MapVisual&AllowedModes(kind), tt.args); (err == nil) != slices.Contains(tt.ok, kind) {
				t.Errorf("CheckCall(%v, visual, %+v) = %v", kind, tt.args, err)
			}
		}
	}
}

// モードは、操作の種類ごとに割り当てられるものだけを使える。インサートモードを含む操作は、文字の引数を取れない。
//
// req: FR-127
func TestCheckCallModes(t *testing.T) {
	for _, tt := range []struct {
		kind  OperationKind
		modes MapMode
		args  CharArgs
		ok    bool
	}{
		{OpMotion, MapNormal | MapVisual | MapOperatorPending, OneChar(), true},
		{OpMotion, MapInsert, CharArgs{}, false},
		{OpOperator, MapNormal | MapVisual, SurroundsByCount(), true},
		{OpOperator, MapOperatorPending, CharArgs{}, false},
		{OpOperator, MapInsert, CharArgs{}, false},
		{OpTextObject, MapVisual | MapOperatorPending, Surrounds(1), true},
		{OpTextObject, MapNormal, CharArgs{}, false},
		{OpAction, MapNormal | MapVisual | MapInsert, CharArgs{}, true},
		{OpAction, MapOperatorPending, CharArgs{}, false},
		{OpAction, MapInsert, CharArgs{}, true},
		{OpAction, MapInsert, OneChar(), false},
		{OpAction, MapInsert, Surrounds(1), false},
		{OpAction, MapInsert, SurroundsByCount(), false},
		{OpAction, MapNormal | MapInsert, OneChar(), false},
		{OpAction, 0, CharArgs{}, false},
		{OpAction, MapInsert << 1, CharArgs{}, false},
		{OpAction + 1, MapNormal, CharArgs{}, false},
	} {
		if err := CheckCall(tt.kind, tt.modes, tt.args); (err == nil) != tt.ok {
			t.Errorf("CheckCall(%v, %04b, %+v) = %v", tt.kind, tt.modes, tt.args, err)
		}
	}
}
