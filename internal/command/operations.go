package command

import (
	"fmt"

	"github.com/piplupflipper/vi-imitation/internal/command/ex"
	"github.com/piplupflipper/vi-imitation/internal/editcmd"
)

// operation は、本体の操作 1 つの、宣言と実装の組である。
// 操作を足すときは、operations に 1 行を足す。既定のキーは、internal/input の表に ID で書く。
type operation struct {
	editcmd.Operation
	// run は、操作の実装である。キーから呼んだときも Ex コマンドから呼んだときも、この関数を実行する。
	run actionFunc
}

// operations は、このパッケージが実装を持つ操作の表である（#1257）。
// 表に移していない操作は、宣言が internal/input の表に、実装が actions に、性質が repeatableActions と keepsTextActions にある。
// 1 つの操作を、この表とそれらの両方には書かない。
var operations []operation

// operationIndex は、operations の行を ID で引く表である。
var operationIndex map[string]*operation

func init() {
	// run の関数は State のメソッドを通して表を参照するので、初期化の循環を避けて init で作る。
	operations = []operation{
		{editcmd.Operation{
			ID: "replace-char", Kind: editcmd.OpAction, Modes: editcmd.MapNormal, TakesChar: true,
			Description: "カーソルの文字を {文字} に置き換える",
			Traits:      editcmd.Traits{Edits: editcmd.EditsText, Repeats: true},
		}, actReplaceChar},
		{editcmd.Operation{
			ID: "page-down", Kind: editcmd.OpAction, Modes: editcmd.MapNormal | editcmd.MapVisual,
			Description: "1 画面下へスクロールする",
			Traits:      editcmd.Traits{Edits: editcmd.EditsNone},
		}, actPage(true)},
		// Ex コマンドの :suspend と :stop も、この操作を呼ぶ（ex.ActionOperation）。
		{editcmd.Operation{
			ID: "suspend", Kind: editcmd.OpAction, Modes: editcmd.MapNormal | editcmd.MapVisual,
			Description: "シェルの背面へ移す（シェルの fg で戻る）",
			Traits:      editcmd.Traits{Edits: editcmd.EditsNone},
		}, actSuspend},
	}
	operationIndex = make(map[string]*operation, len(operations))
	for i := range operations {
		operationIndex[operations[i].ID] = &operations[i]
	}
	if err := checkExOperations(ex.OperationIDs()); err != nil {
		panic(err) // 表の誤りはプログラムの誤りである
	}
}

// checkExOperations は、Ex コマンドから呼ぶ操作 ids が、どれも operations にあり、本文を変えない（EditsNone）ことを確かめる。
// 本文を変える操作を呼べない理由は、ex.ActionOperation の doc にある。
func checkExOperations(ids []string) error {
	for _, id := range ids {
		op, ok := operationIndex[id]
		if !ok {
			return fmt.Errorf("ex command refers to unknown operation %q", id)
		}
		if op.Traits.Edits != editcmd.EditsNone {
			return fmt.Errorf("ex command refers to operation %q, which edits text", id)
		}
	}
	return nil
}

// Operations は、このパッケージが実装を持つ操作の宣言を、表の順に返す。
// internal/editor が、キーマップと操作の ID の一覧を作るための表（editcmd.Table）にする。
func Operations() []editcmd.Operation {
	out := make([]editcmd.Operation, len(operations))
	for i, op := range operations {
		out[i] = op.Operation
	}
	return out
}

// lookupOperation は、ref が指す操作の行を返す。表に移していない本体の操作と、拡張機能の操作では、ok は false である。
func lookupOperation(ref editcmd.Ref) (op *operation, ok bool) {
	if !ref.Builtin() {
		return nil, false
	}
	op, ok = operationIndex[ref.ID]
	return op, ok
}

// exOperation は、Ex コマンドが求めた操作（ex.ActionOperation）を実行する。
// キーから呼んだときと同じ実装を実行する。Vim の Ex コマンドと同じく、ドットリピートには記録しない。
// 呼べるのは本文を変えない操作だけ（checkExOperations）なので、編集を禁止したバッファかを確かめず、アンドゥの単位も作らない。
func (s *State) exOperation(ref editcmd.Ref) error {
	return s.action(editcmd.Command{Kind: editcmd.KindAction, Action: ref, Count: 1})
}
