package input

import (
	"strings"
	"testing"

	"github.com/piplupflipper/vi-imitation/internal/editcmd"
)

// testOps は、このパッケージのテストのための、架空の操作の表である。本体の操作の宣言の写しではない。
// 本物の宣言は、同じ層の internal/command が持つ。本体の既定のキーと、宣言と、実装がつながることは、internal/editor のテストが
// 本物の表で確かめる（TestDefaultKeys、TestOperations）。
var testOps = func() *editcmd.Table {
	edits := editcmd.Traits{Edits: editcmd.EditsText}
	t, err := editcmd.NewTable(
		editcmd.Operation{ID: "erase", Kind: editcmd.OpOperator, Modes: MapNormal | MapVisual, Description: "消す", LineDescription: "行を消す", Traits: edits},
		editcmd.Operation{
			ID: "wrap", Kind: editcmd.OpOperator, Modes: MapNormal | MapVisual, Description: "囲む", LineDescription: "行を囲む",
			Args: editcmd.SurroundsByCount(), Traits: edits,
		},
		editcmd.Operation{ID: "rewrite", Kind: editcmd.OpAction, Modes: MapNormal, Description: "書く", Args: editcmd.OneChar(), Traits: edits},
		editcmd.Operation{ID: "rewrap", Kind: editcmd.OpAction, Modes: MapNormal, Description: "囲み直す", Args: editcmd.Surrounds(2), Traits: edits},
		editcmd.Operation{ID: "type", Kind: editcmd.OpAction, Modes: MapNormal, Description: "入力する", NextMode: editcmd.ModeInsert, Traits: edits},
		editcmd.Operation{ID: "page", Kind: editcmd.OpAction, Modes: MapNormal | MapVisual, Description: "送る", Traits: editcmd.Traits{Edits: editcmd.EditsNone}},
	)
	if err != nil {
		panic(err)
	}
	return t
}()

// testTables は、Parser と Keymap のテストのための、既定のキーの表である。Parser の文法の確かめに要る種類のキーだけを持つ。
// キーは本体と同じ形にしてあるが、どのキーがどの操作になるかは本体の表と関係が無い。
var testTables = []keyTable{
	{BindMotion, []spec{
		{keys: "j", id: "down"},
		{keys: "<Down>", id: "down"},
		{keys: "w", id: "word"},
		{keys: "0", id: "start"},
		{keys: "<End>", id: "end"},
		{keys: "gg", id: "first"},
		{keys: "f", id: "find", args: editcmd.OneChar()},
		{keys: "t", id: "till", args: editcmd.OneChar()},
		{keys: "/", id: "search-forward"}, // ID は editcmd.Target.SearchDelim が見る
	}},
	{BindOperator, []spec{
		{keys: "d", id: "erase", inTable: true},
		{keys: "x", id: "erase", inTable: true, modes: MapVisual, desc: "選択を消す"},
		{keys: "c", id: "retype", next: editcmd.ModeInsert},
		{keys: "y", id: "copy"},
		{keys: "gc", id: "mark"},
		{keys: "sa", id: "wrap", inTable: true},
		{keys: "sr", id: "rewrap-edges", args: editcmd.SurroundsByCount(), modes: MapVisual},
		{keys: "sd", id: "unwrap-edges", modes: MapVisual},
		{keys: ">", id: "shift", modes: MapVisual},
	}},
	{BindTextObject, []spec{
		{keys: "iw", id: "in-word"},
		{keys: `i"`, id: "in-quote"},
		{keys: "is", id: "in-wrap", args: editcmd.Surrounds(1)},
		{keys: "as", id: "a-wrap", args: editcmd.Surrounds(1)},
	}},
	{BindAction, []spec{
		{keys: "x", id: "cut"},
		{keys: "r", id: "rewrite", inTable: true},
		{keys: "p", id: "put"},
		{keys: "i", id: "type", inTable: true},
		{keys: ":", id: "line", next: editcmd.ModeCommandLine},
		{keys: "o", id: "open"},
		{keys: "o", id: "swap", modes: MapVisual},
		{keys: ">", id: "shift-line"},
		{keys: "gcc", id: "mark-line"},
		{keys: "<C-w>w", id: "focus"},
		{keys: "<PageDown>", id: "page", inTable: true},
		{keys: "sd", id: "unwrap", args: editcmd.Surrounds(1)},
		{keys: "sdb", id: "unwrap-auto"},
		{keys: "sr", id: "rewrap", inTable: true},
		{keys: "srb", id: "rewrap-auto", args: editcmd.Surrounds(1)},
	}},
}

// testKeymap は、testTables のキーマップを返す。
func testKeymap(t *testing.T) *Keymap {
	t.Helper()
	km, errs := tableKeymap(testTables, testOps, nil)
	if len(errs) != 0 {
		t.Fatal(errs)
	}
	return km
}

// inTable の行は、操作の表の宣言を引き、キーが働くモードを狭めることと、説明文を替えることだけができる。ほかの行は、行に書いた宣言を使う。
// 宣言が無い行、両方にある行（宣言と同じ説明文を含む）、宣言に無いモードを書いた行は、表を書いた誤りとして panic する。
func TestSpecResolve(t *testing.T) {
	both := MapNormal | MapVisual
	get := func(id string) editcmd.Operation {
		op, ok := testOps.Get(id)
		if !ok {
			t.Fatalf("testOps に %s が無い", id)
		}
		return op
	}
	for _, tt := range []struct {
		s    spec
		want resolvedSpec
	}{
		{spec{keys: "r", id: "rewrite", inTable: true}, resolvedSpec{"r", MapNormal, "書く", get("rewrite")}},
		{spec{keys: "d", id: "erase", inTable: true}, resolvedSpec{"d", both, "消す", get("erase")}},
		{spec{keys: "x", id: "erase", inTable: true, modes: MapVisual}, resolvedSpec{"x", MapVisual, "消す", get("erase")}},
		{spec{keys: "x", id: "erase", inTable: true, modes: MapVisual, desc: "選択を消す"}, resolvedSpec{"x", MapVisual, "選択を消す", get("erase")}},
		// 宣言が行にある操作の種類とモードの既定は、行のある表の種類で決まる。
		{
			spec{keys: "c", id: "retype", args: editcmd.OneChar(), next: editcmd.ModeInsert, desc: "直す", line: "行を直す"},
			resolvedSpec{"c", both, "直す", editcmd.Operation{
				ID: "retype", Kind: BindOperator, Modes: both, Description: "直す", LineDescription: "行を直す", Args: editcmd.OneChar(), NextMode: editcmd.ModeInsert,
			}},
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
		{spec{keys: "r", id: "rewrite", inTable: true, desc: "書く"}, "両方にある"},
		{spec{keys: "r", id: "rewrite", inTable: true, args: editcmd.OneChar()}, "両方にある"},
		{spec{keys: "r", id: "rewrite", inTable: true, next: editcmd.ModeInsert}, "両方にある"},
		{spec{keys: "r", id: "rewrite", inTable: true, line: "行"}, "両方にある"},
		{spec{keys: "r", id: "rewrite", desc: "替える"}, "両方にある"},
		{spec{keys: "r", id: "rewrite"}, "両方にある"},
		{spec{keys: "r", id: "rewrite", inTable: true, modes: MapVisual}, "含まれない"},
		{spec{keys: "r", id: "rewrite", inTable: true, modes: both}, "含まれない"},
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
// キーの行に書いた説明文とモードは、そのキーの登録だけを変える。一部のモードだけで働くキーは、ほかのモードの同じキーの操作と衝突せず、
// 操作は、そのキーが働かないモードにも、設定の keymap で割り当てられる。行を対象にするキーの説明文は、ノーマルモードのキーだけが持つ。
//
// req: FR-03, FR-126
func TestOperationTableRows(t *testing.T) {
	km, actions := testKeymap(t), tableActions(testTables, testOps)
	k := editcmd.MustParseKeys
	for _, op := range testOps.All() {
		n := 0
		for _, a := range actions {
			if a.ID != op.ID {
				continue
			}
			n++
			if a.Kind != op.Kind || a.Modes != op.Modes || a.Description != op.Description || a.args != op.Args || a.next != op.NextMode || a.line != op.LineDescription {
				t.Errorf("操作の ID の一覧の %s = %+v, want %+v", op.ID, a, op)
			}
		}
		if n != 1 {
			t.Errorf("操作の ID の一覧に %s が %d 件ある", op.ID, n)
		}
		for _, mode := range []MapMode{MapNormal, MapVisual} {
			b, err := userBinding(actions, mode, k("<F2>"), op.ID)
			if op.Modes&mode == 0 {
				if err == nil {
					t.Errorf("userBinding(%s, %s) = %+v, want 誤り", ModeName(mode), op.ID, b)
				}
				continue
			}
			if err != nil || b.Kind != op.Kind || b.Modes != mode || b.Args != op.Args || b.NextMode != op.NextMode || b.Description != op.Description {
				t.Errorf("userBinding(%s, %s) = %+v, %v", ModeName(mode), op.ID, b, err)
			}
		}
	}
	for _, tt := range []struct {
		mode           MapMode
		keys, id       string
		modes          MapMode
		desc, lineDesc string
	}{
		{MapNormal, "d", "erase", MapNormal | MapVisual, "消す", "行を消す"},
		{MapVisual, "x", "erase", MapVisual, "選択を消す", ""},
		{MapNormal, "x", "cut", MapNormal, "", ""},
		{MapNormal, "r", "rewrite", MapNormal, "書く", ""},
		{MapVisual, "<PageDown>", "page", MapNormal | MapVisual, "送る", ""},
	} {
		b, ok := km.Lookup(tt.mode, k(tt.keys))
		if !ok || b.Ref != builtin(tt.id) || b.Modes != tt.modes || b.Description != tt.desc || b.LineDescription != tt.lineDesc {
			t.Errorf("%s の %s = %+v, %v, want %+v", ModeName(tt.mode), tt.keys, b, ok, tt)
		}
	}
}
