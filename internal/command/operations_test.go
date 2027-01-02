package command

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/piplupflipper/vi-imitation/internal/buffer"
	"github.com/piplupflipper/vi-imitation/internal/command/ex"
	"github.com/piplupflipper/vi-imitation/internal/editcmd"
)

// 表に移した操作は、移す前の表（actions、operators、insertActions、repeatableActions、keepsTextActions）に残っていない。
func TestOperationRows(t *testing.T) {
	for _, op := range operationRows() {
		if actions[op.ID] != nil || operators[op.ID] != nil || insertActions[op.ID] != nil || repeatableActions[op.ID] || keepsTextActions[op.ID] {
			t.Errorf("操作 %s が、移す前の表にも残っている", op.ID)
		}
	}
}

// 操作の表は、宣言の誤り、ID の重なり、宣言に合わない実装、Ex コマンドの表が呼べない操作を指していることを、作るときに誤りにする。
func TestNewOperations(t *testing.T) {
	if ids := ex.OperationIDs(); len(ids) == 0 {
		t.Error("Ex コマンドから呼ぶ操作が 1 つも無い")
	}
	act := func(*State, editcmd.Command) error { return nil }
	oper := func(*State, editcmd.Command, region, opOptions) error { return nil }
	ins := func(*State) {}
	row := func(modes editcmd.MapMode, im impl) operation {
		return operation{editcmd.Operation{ID: "a", Kind: editcmd.OpAction, Modes: modes, Description: "A", Traits: keepsText}, im}
	}
	change := func(op operation, f func(op *operation)) operation { f(&op); return op }
	view := row(inNormal, impl{action: act})
	line := change(row(inNormal, impl{operator: oper}), func(op *operation) { op.Kind, op.LineDescription = editcmd.OpOperator, "行" })
	for _, tt := range []struct {
		name string
		rows []operation
		ids  []string
		want string // 誤りの文の一部。空なら誤りでない
	}{
		{"操作", []operation{view}, []string{"a", "a"}, ""},
		{"ノーマルモードとインサートモード", []operation{row(inNormalVisual|inInsert, impl{action: act, insert: ins})}, nil, ""},
		{"オペレーター", []operation{line}, nil, ""},
		{"宣言の誤り", []operation{change(view, func(op *operation) { op.Description = "" })}, nil, "no description"},
		{"ID の重なり", []operation{view, view}, nil, "duplicate ID"},
		{"実装が無い", []operation{row(inNormal, impl{})}, nil, "no implementation"},
		{"実装の種類が違う", []operation{row(inNormal, impl{operator: oper})}, nil, "does not match"},
		{"オペレーターに操作の実装", []operation{change(line, func(op *operation) { op.impl = impl{action: act} })}, nil, "does not match"},
		{"インサートモードの実装が無い", []operation{row(inNormal|inInsert, impl{action: act})}, nil, "does not match"},
		{"割り当てられないモードの実装", []operation{row(inInsert, impl{action: act, insert: ins})}, nil, "does not match"},
		{"Ex から、表に無い操作", []operation{view}, []string{"b"}, "unknown operation"},
		{"Ex から、本文を変える操作", []operation{change(view, func(op *operation) { op.Traits = editsText })}, []string{"a"}, "edits text"},
		{"Ex から、オペレーター", []operation{line}, []string{"a"}, "without a key"},
	} {
		ops, err := newOperations(tt.rows, tt.ids)
		if (err == nil) != (tt.want == "") || err != nil && !strings.Contains(err.Error(), tt.want) || (ops == nil) != (err != nil) {
			t.Errorf("%s: %v, %v, want %q", tt.name, ops, err, tt.want)
		}
	}
}

// 操作の性質は、編集を禁止したバッファで断るかと、ドットリピートの対象にするかを決める。
// 本文を変える r は断られ、. で繰り返す。表示領域を動かす <C-f> と、背面へ移す <C-z> は断られず、. は直前の変更を繰り返す。
//
// req: FR-06, FR-85
func TestOperationTraits(t *testing.T) {
	for _, tt := range []struct {
		keys string
		err  error
	}{{"rx", buffer.ErrReadOnly}, {"dd", buffer.ErrReadOnly}, {"saiw(", buffer.ErrReadOnly}, {"<C-f>", nil}, {"<C-z>", nil}} {
		s := setup(t, "|abc\ndef\nghi")
		s.Viewport = &fakeViewport{rows: 2}
		s.buf.SetReadOnly(true)
		res := feedKeys(s, tt.keys)
		if err := res[len(res)-1].Err; !errors.Is(err, tt.err) {
			t.Errorf("編集を禁止したバッファの %s: err = %v, want %v", tt.keys, err, tt.err)
		}
	}

	for _, keys := range []string{"rxl.", "rxl<C-z>.", "rx<C-f>ggl."} {
		s := setup(t, "|abc\ndef\nghi")
		s.Viewport = &fakeViewport{rows: 2}
		feedKeys(s, keys)
		if got, want := s.buf.Text(), "xxc\ndef\nghi"; got != want {
			t.Errorf("%s: text = %q, want %q", keys, got, want)
		}
	}
}

// Ex コマンドから呼んだ操作は、キーから呼んだときと同じ実装で動き、同じ行のほかの Ex コマンドの動作と、打った順に並ぶ。
// ドットリピートには記録しない。マクロの再生でも、その場で動作を行う。
//
// req: FR-453
func TestExOperation(t *testing.T) {
	suspend := ex.Action{Kind: ex.ActionSuspend}
	write := ex.Action{Kind: ex.ActionWrite}
	for _, tt := range []struct {
		line string
		want []ex.Action
	}{
		{"suspend", []ex.Action{suspend}},
		{"sus!", []ex.Action{suspend}},
		{"stop", []ex.Action{suspend}},
		{"st!", []ex.Action{suspend}},
		{"w|suspend", []ex.Action{write, suspend}},
		{"suspend|w", []ex.Action{suspend, write}},
	} {
		s := setup(t, "|abc")
		s.buf.SetReadOnly(true)
		res := s.ExecuteCommandLine(tt.line)
		if res.Err != nil || !reflect.DeepEqual(res.Actions, tt.want) {
			t.Errorf(":%s: actions = %+v, err = %v, want %+v", tt.line, res.Actions, res.Err, tt.want)
		}
	}

	s := setup(t, "|abc")
	feedKeys(s, "rxl:suspend<CR>.")
	if got, want := s.buf.Text(), "xxc"; got != want {
		t.Errorf(":suspend の後の .: text = %q, want %q", got, want)
	}

	s = setup(t, "|abc")
	nav := &recordNav{}
	s.Navigator = nav
	s.registers.Set('a', Register{Text: ":w|suspend\rx"})
	res := feedKeys(s, "@a")
	if last := res[len(res)-1]; last.Err != nil || len(last.Actions) != 0 || !reflect.DeepEqual(nav.got, [][]ex.Action{{write, suspend}}) {
		t.Errorf("再生の中の :w|suspend: actions = %+v, err = %v, RunActions = %+v", last.Actions, last.Err, nav.got)
	}

	// 表に無い操作と本文を変える操作を指すのはプログラムの誤りで、実行せずに失敗として返す。
	for _, id := range []string{"", "no-such-operation", "replace-char", "delete"} {
		s = setup(t, "|abc")
		s.applyExResult(ex.Result{Actions: []ex.Action{{Kind: ex.ActionOperation, Operation: editcmd.Ref{ID: id}}}}, nil)
		if res := s.take(); !errors.Is(res.Err, ErrFailed) || len(res.Actions) != 0 || s.buf.Text() != "abc" {
			t.Errorf("呼べない操作 %q: actions = %+v, err = %v, text = %q", id, res.Actions, res.Err, s.buf.Text())
		}
	}
}
