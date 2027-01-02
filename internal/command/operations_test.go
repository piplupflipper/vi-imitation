package command

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/piplupflipper/vi-imitation/internal/buffer"
	"github.com/piplupflipper/vi-imitation/internal/command/ex"
)

// 操作の表の行は、実装を持ち、宣言に誤りが無い。表に移した操作は、移す前の表（actions、repeatableActions、keepsTextActions）に残っていない。
func TestOperationRows(t *testing.T) {
	operationTable() // 宣言の誤りと ID の重なりでは panic する
	for _, op := range operations {
		if op.run == nil {
			t.Errorf("操作 %s の実装が無い", op.ID)
		}
		_, old := actions[op.ID]
		if old || repeatableActions[op.ID] || keepsTextActions[op.ID] {
			t.Errorf("操作 %s が、移す前の表にも残っている", op.ID)
		}
	}
}

// Ex コマンドの表が指せるのは、操作の表にあり、本文を変えない操作だけである。違反は、表を作るときに panic する。
func TestCheckExOperations(t *testing.T) {
	if ids := ex.OperationIDs(); len(ids) == 0 {
		t.Error("Ex コマンドから呼ぶ操作が 1 つも無い")
	}
	for _, tt := range []struct {
		ids  []string
		want string // 誤りの文の一部。空なら誤りでない
	}{
		{[]string{"suspend", "suspend"}, ""},
		{[]string{"suspend", "replace-char"}, "edits text"},
		{[]string{"no-such-operation"}, "unknown operation"},
	} {
		err := checkExOperations(tt.ids)
		if (err == nil) != (tt.want == "") || err != nil && !strings.Contains(err.Error(), tt.want) {
			t.Errorf("checkExOperations(%q) = %v, want %q", tt.ids, err, tt.want)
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
	}{{"rx", buffer.ErrReadOnly}, {"<C-f>", nil}, {"<C-z>", nil}} {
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

	// 表に無い操作を指すのはプログラムの誤りで、失敗として返す。
	s = setup(t, "|abc")
	s.applyExResult(ex.Result{Actions: []ex.Action{{Kind: ex.ActionOperation}}}, nil)
	if res := s.take(); !errors.Is(res.Err, ErrFailed) || len(res.Actions) != 0 {
		t.Errorf("表に無い操作: actions = %+v, err = %v", res.Actions, res.Err)
	}
}
