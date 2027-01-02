package command

import (
	"github.com/piplupflipper/vi-imitation/internal/buffer"
	"github.com/piplupflipper/vi-imitation/internal/editcmd"
	"github.com/piplupflipper/vi-imitation/internal/input"
)

// testOperations は、このパッケージの操作の表である。すべてのテストの State で共有する。
var testOperations = func() *Operations {
	ops, err := NewOperations()
	if err != nil {
		panic(err)
	}
	return ops
}()

// operationTable は、このパッケージが登録した操作の宣言の表を返す。
func operationTable() *editcmd.Table { return testOperations.Table() }

// defaultKeymap は、本体の既定のキーマップを返す。
func defaultKeymap() *input.Keymap { return input.DefaultKeymap(operationTable()) }

// newBuffer は、text の行をそのまま行とするバッファを作る（Vim の setline(1, split(text, "\n", 1)) と同じ行になる）。
func newBuffer(text string) *buffer.Buffer { return buffer.New(text + "\n") }

// feedKeys は、Vim の表記のキーの列を 1 個ずつ Feed し、結果を全て返す。
func feedKeys(s *State, keys string) []Result {
	var out []Result
	for _, k := range editcmd.MustParseKeys(keys) {
		out = append(out, s.Feed(k))
	}
	return out
}
