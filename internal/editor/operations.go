package editor

import (
	"fmt"
	"sync"

	"github.com/piplupflipper/vi-imitation/internal/command"
	"github.com/piplupflipper/vi-imitation/internal/editcmd"
)

// commandOperations は、本体の操作の宣言と実装の表を返す。最初に呼ばれたときに 1 回だけ作り、検査する。
// 実行の側（command.New）にはこの表を、入力の側（internal/input）にはこの表の宣言（Operations）を渡すので、両方が同じ表を引く。
// 表は変わらないので、どの goroutine から呼んでもよく、すべてのバッファの State で共有する。
var commandOperations = sync.OnceValue(func() *command.Operations {
	ops, err := command.NewOperations()
	if err != nil {
		// 表の誤りはプログラムの誤りで、テスト（TestOperations）で検出する。
		panic(fmt.Sprintf("本体の操作の表の誤り: %v", err))
	}
	return ops
})

// Operations は、本体の操作の宣言の表を返す（#1257）。既定のキーと操作の ID の一覧（internal/input）に渡す。
// internal/input と、実装を持つ internal/command は同じ層にあり、互いを import しないので、両方を import するこのパッケージが渡す。
func Operations() *editcmd.Table { return commandOperations().Table() }
