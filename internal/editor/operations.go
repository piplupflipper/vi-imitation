package editor

import (
	"fmt"
	"sync"

	"github.com/piplupflipper/vi-imitation/internal/command"
	"github.com/piplupflipper/vi-imitation/internal/editcmd"
)

// operationTable は、Operations が返す表を、最初に呼ばれたときに 1 回だけ作る。
var operationTable = sync.OnceValue(func() *editcmd.Table {
	t, err := editcmd.NewTable(command.Operations()...)
	if err != nil {
		// 表の誤りはプログラムの誤りで、テスト（TestOperations）で検出する。
		panic(fmt.Sprintf("本体の操作の表の誤り: %v", err))
	}
	return t
})

// Operations は、本体の操作の表を返す（#1257）。
// 実装を持つパッケージが登録した宣言を集めたもので、既定のキーと操作の ID の一覧（internal/input）に渡す。
// internal/input と、実装を持つ internal/command は同じ層にあり、互いを import しないので、両方を import するこのパッケージが集める。
// 表は変わらないので、どの goroutine から呼んでもよい。
func Operations() *editcmd.Table { return operationTable() }
