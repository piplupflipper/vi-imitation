package input

import (
	"slices"
	"strings"
	"testing"

	"github.com/piplupflipper/vi-imitation/internal/editcmd"
)

// testOps は、このパッケージのテストのための、架空の操作の表である。本体の操作の宣言の写しではない。Parser の文法の確かめに要る種類の操作を持つ。
// 本物の宣言は、同じ層の internal/command が持つ。本体の既定のキーと、宣言と、実装がつながることは、internal/editor のテストが
// 本物の表で確かめる（TestDefaultKeys、TestOperations）。
var testOps = func() *editcmd.Table {
	type operation = editcmd.Operation
	const both, insert = MapNormal | MapVisual, editcmd.ModeInsert
	char, surround := editcmd.OneChar(), editcmd.Surrounds(1)
	add := func(kind editcmd.OperationKind, ops ...operation) (out []operation) {
		for _, op := range ops {
			op.Kind = kind
			if op.Modes == 0 {
				op.Modes = defaultModes[kind]
			}
			if op.Description == "" && !op.Internal {
				op.Description = op.ID + " の説明"
			}
			if kind == editcmd.OpOperator && op.Modes&MapNormal != 0 && op.LineDescription == "" {
				op.LineDescription = "行を対象にする " + op.ID
			}
			op.Traits.Edits = editcmd.EditsNone
			if op.NextMode == insert {
				op.Traits.Edits = editcmd.EditsText
			}
			out = append(out, op)
		}
		return out
	}
	t, err := editcmd.NewTable(slices.Concat(
		add(
			BindMotion,
			operation{ID: "down"}, operation{ID: "word"}, operation{ID: "start"}, operation{ID: "end"}, operation{ID: "first"},
			operation{ID: "find", Args: char}, operation{ID: "till", Args: char}, operation{ID: "search", Args: editcmd.PatternArg('/')},
		),
		add(
			BindOperator,
			operation{ID: "erase", Description: "消す", LineDescription: "行を消す"},
			operation{ID: "retype", NextMode: insert}, operation{ID: "copy"}, operation{ID: "mark"},
			operation{ID: "wrap", Args: editcmd.SurroundsByCount()}, operation{ID: "rewrap-edges", Args: editcmd.SurroundsByCount(), Modes: MapVisual},
			operation{ID: "unwrap-edges", Modes: MapVisual}, operation{ID: "shift", Modes: MapVisual},
		),
		add(
			BindTextObject,
			operation{ID: "in-word"}, operation{ID: "in-quote"}, operation{ID: "in-wrap", Args: surround}, operation{ID: "a-wrap", Args: surround},
		),
		add(
			BindAction,
			operation{ID: "cut"}, operation{ID: "rewrite", Description: "書く", Args: char}, operation{ID: "put"}, operation{ID: "type", NextMode: insert},
			operation{ID: "line", NextMode: editcmd.ModeCommandLine}, operation{ID: "open"}, operation{ID: "swap", Modes: MapVisual},
			operation{ID: "shift-line"}, operation{ID: "mark-line"}, operation{ID: "focus"}, operation{ID: "page", Description: "送る", Modes: both},
			operation{ID: "unwrap", Args: surround}, operation{ID: "unwrap-auto"}, operation{ID: "rewrap", Args: editcmd.Surrounds(2)},
			operation{ID: "rewrap-auto", Args: surround}, operation{ID: "unkeyed"}, operation{ID: "hidden", Internal: true},
		),
	)...)
	if err != nil {
		panic(err)
	}
	return t
}()

// testKeys は、Parser と Keymap のテストのための、既定のキーの表である。
// キーは本体と同じ形にしてあるが、どのキーがどの操作になるかは本体の表と関係が無い。
var testKeys = []spec{
	{keys: "j", id: "down"},
	{keys: "<Down>", id: "down"},
	{keys: "w", id: "word"},
	{keys: "0", id: "start"},
	{keys: "<End>", id: "end"},
	{keys: "gg", id: "first"},
	{keys: "f", id: "find"},
	{keys: "t", id: "till"},
	{keys: "/", id: "search"},

	{keys: "d", id: "erase"},
	{keys: "x", id: "erase", modes: MapVisual, desc: "選択を消す"},
	{keys: "c", id: "retype"},
	{keys: "y", id: "copy"},
	{keys: "gc", id: "mark"},
	{keys: "sa", id: "wrap"},
	{keys: "sr", id: "rewrap-edges"},
	{keys: "sd", id: "unwrap-edges"},
	{keys: ">", id: "shift"},

	{keys: "iw", id: "in-word"},
	{keys: `i"`, id: "in-quote"},
	{keys: "is", id: "in-wrap"},
	{keys: "as", id: "a-wrap"},

	{keys: "x", id: "cut"},
	{keys: "r", id: "rewrite"},
	{keys: "p", id: "put"},
	{keys: "i", id: "type"},
	{keys: ":", id: "line"},
	{keys: "o", id: "open"},
	{keys: "o", id: "swap"},
	{keys: ">", id: "shift-line"},
	{keys: "gcc", id: "mark-line"},
	{keys: "<C-w>w", id: "focus"},
	{keys: "<PageDown>", id: "page"},
	{keys: "sd", id: "unwrap"},
	{keys: "sdb", id: "unwrap-auto"},
	{keys: "sr", id: "rewrap"},
	{keys: "srb", id: "rewrap-auto"},
}

// testKeymap は、testKeys のキーマップを返す。
func testKeymap(t *testing.T) *Keymap {
	t.Helper()
	km, errs := tableKeymap(testKeys, testOps, nil)
	if len(errs) != 0 {
		t.Fatal(errs)
	}
	return km
}

// 既定のキーの行は、操作の表の宣言を引き、キーが働くモードを狭めることと、説明文を替えることだけができる。
// 行を対象にするキーの説明文は、ノーマルモードで働くキーだけが持つ。
// 宣言が無い行、利用者に見せない操作の行、宣言と同じ説明文を書いた行、宣言に無いモードを書いた行は、表を書いた誤りとして panic する。
//
// req: FR-03
func TestSpecBinding(t *testing.T) {
	both := MapNormal | MapVisual
	for _, tt := range []struct {
		s              spec
		modes          MapMode
		desc, lineDesc string
	}{
		{spec{keys: "r", id: "rewrite"}, MapNormal, "書く", ""},
		{spec{keys: "d", id: "erase"}, both, "消す", "行を消す"},
		{spec{keys: "x", id: "erase", modes: MapVisual}, MapVisual, "消す", ""},
		{spec{keys: "x", id: "erase", modes: MapVisual, desc: "選択を消す"}, MapVisual, "選択を消す", ""},
		{spec{keys: "X", id: "erase", modes: MapNormal, desc: "1 つ消す"}, MapNormal, "1 つ消す", "行を消す"},
	} {
		op, _ := testOps.Get(tt.s.id)
		keys := editcmd.MustParseKeys(tt.s.keys)
		b := tt.s.binding(testOps, keys)
		if b.Ref != builtin(tt.s.id) || !slices.Equal(b.Keys, keys) || b.Kind != op.Kind || b.Args != op.Args || b.NextMode != op.NextMode ||
			b.Modes != tt.modes || b.Description != tt.desc || b.LineDescription != tt.lineDesc {
			t.Errorf("%+v = %+v, want %+v", tt.s, b, tt)
		}
	}

	for _, tt := range []struct {
		s    spec
		want string
	}{
		{spec{keys: "x", id: "no-such-operation"}, "操作の表に無いか"},
		{spec{keys: "x", id: "hidden"}, "利用者に見せない"},
		{spec{keys: "r", id: "rewrite", desc: "書く"}, "宣言と同じ"},
		{spec{keys: "r", id: "rewrite", modes: MapVisual}, "含まれない"},
		{spec{keys: "r", id: "rewrite", modes: both}, "含まれない"},
	} {
		func() {
			defer func() {
				if got, _ := recover().(string); !strings.Contains(got, tt.want) {
					t.Errorf("%+v: panic = %q, want %q", tt.s, got, tt.want)
				}
			}()
			tt.s.binding(testOps, editcmd.MustParseKeys(tt.s.keys))
		}()
	}
}

// 操作の表の宣言は、操作の ID の一覧と、設定の keymap の割り当てに、同じ内容で、表の順に入る。既定のキーの無い操作も入り、
// 利用者に見せない操作は入らない。操作は、既定のキーが働かないモードにも、設定の keymap で割り当てられる。
//
// req: FR-126
func TestActionsFromTable(t *testing.T) {
	var ids []string
	for _, a := range Actions(testOps) {
		if a.Provider {
			continue
		}
		ids = append(ids, a.ID)
		op, _ := testOps.Get(a.ID)
		if a.Kind != op.Kind || a.Modes != op.Modes || a.Description != op.Description || a.args != op.Args || a.next != op.NextMode || a.line != op.LineDescription {
			t.Errorf("操作の ID の一覧の %s = %+v, want %+v", op.ID, a, op)
		}
	}
	var want []string
	for _, op := range testOps.All() {
		if op.ID != "hidden" {
			want = append(want, op.ID)
		}
		for _, mode := range []MapMode{MapNormal, MapVisual} {
			b, err := UserBinding(testOps, mode, editcmd.MustParseKeys("<F2>"), op.ID)
			if op.Modes&mode == 0 || op.Internal {
				if err == nil {
					t.Errorf("UserBinding(%s, %s) = %+v, want 誤り", ModeName(mode), op.ID, b)
				}
				continue
			}
			if err != nil || b.Kind != op.Kind || b.Modes != mode || b.Args != op.Args || b.NextMode != op.NextMode || b.Description != op.Description {
				t.Errorf("UserBinding(%s, %s) = %+v, %v", ModeName(mode), op.ID, b, err)
			}
		}
	}
	if !slices.Equal(ids, want) {
		t.Errorf("操作の ID の一覧 = %q, want %q", ids, want)
	}
}
