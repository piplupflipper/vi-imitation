package editor

import (
	"strings"
	"testing"

	"github.com/piplupflipper/vi-imitation/internal/buffer"
	"github.com/piplupflipper/vi-imitation/internal/command"
	"github.com/piplupflipper/vi-imitation/internal/editcmd"
	"github.com/piplupflipper/vi-imitation/internal/input"
)

// この名前で始まるテスト（defaultkeys_*_test.go）は、本体の既定のキーを、本物の操作の表（Operations）で確かめる。
// 既定のキーは internal/input、操作の宣言と実装は internal/command にあり、2 つは同じ層で互いを import しないので、このパッケージに置く。
// キーの列を解釈する規則そのものは、internal/input のテストが架空の操作で確かめる。

// 既定のキーは、宣言の種類、文字の引数の取り方、実行の後のモードのとおりに解釈され、その操作の値になる。
// 省略形の D、C、S、Y は、オペレーターでなく、回数とレジスターを持つ操作である。Y は y$（FR-146）、U は <C-r> と同じリドゥ（FR-145）である。
// ノーマルモードの > と < は、次のキーを待たない操作で、>> は 2 回ずらす（FR-76）。
// 囲みの sa は対象の後に回数の数だけ、sd は 1 つ、sr は 2 つ、srb は 1 つの文字を取る（FR-73〜FR-75、FR-485）。
//
// req: FR-02, FR-03, FR-73, FR-74, FR-75, FR-76, FR-145, FR-146, FR-485, FR-487
func TestDefaultKeys(t *testing.T) {
	type want struct {
		id        string // オペレーター、操作、モーションとテキストオブジェクトの ID。空なら誤りの列
		count     int
		char      string // 受け取った文字の引数
		mode      editcmd.Mode
		operators bool // id がオペレーターの ID か
	}
	for _, tt := range []struct {
		visual bool
		keys   string
		want   []want
	}{
		{false, "3rx", []want{{id: "replace-char", count: 3, char: "x"}}},
		{false, `"_x`, []want{{id: "delete-char"}}},
		{false, "3D", []want{{id: "delete-to-line-end", count: 3}}},
		{false, "2C", []want{{id: "change-to-line-end", count: 2, mode: editcmd.ModeInsert}}},
		{false, "S", []want{{id: "substitute-line", mode: editcmd.ModeInsert}}},
		{false, "3Y", []want{{id: "yank-to-line-end", count: 3}}},
		{false, "2U", []want{{id: "redo", count: 2}}},
		{false, "<C-r>", []want{{id: "redo"}}},
		{false, "i", []want{{id: "insert", mode: editcmd.ModeInsert}}},
		{false, "o", []want{{id: "open-below", mode: editcmd.ModeInsert}}},
		{false, ":", []want{{id: "command-line", mode: editcmd.ModeCommandLine}}},
		{false, "d<PageUp>", []want{{}}},
		{false, "<F1><Insert>", []want{{}, {}}},
		{false, "3<lt>", []want{{id: "dedent-line", count: 3}}},
		{false, ">>", []want{{id: "indent-line"}, {id: "indent-line"}}},
		{false, "d>", []want{{}}},
		{false, "2dw", []want{{id: "delete", count: 2, operators: true}}},
		{false, "ciw", []want{{id: "change", mode: editcmd.ModeInsert, operators: true}}},
		{false, "2sa3w([", []want{{id: "surround-add", count: 3, char: "([", operators: true}}},
		{false, `2sd"`, []want{{id: "surround-delete", count: 2, char: `"`}}},
		{false, "sdb", []want{{id: "surround-delete-auto"}}},
		{false, `sr"'`, []want{{id: "surround-replace", char: `"'`}}},
		{false, "srb(", []want{{id: "surround-replace-auto", char: "("}}},
		{false, "sx", []want{{}}},
		{false, "fx", []want{{id: "find-forward", char: "x"}}},

		{true, "d", []want{{id: "delete", operators: true}}},
		{true, "3>", []want{{id: "indent", count: 3, operators: true}}},
		{true, "x", []want{{id: "delete", operators: true}}},
		{true, "gU", []want{{id: "uppercase", operators: true}}},
		{true, "D", []want{{id: "delete-lines", operators: true}}},
		{true, "C", []want{{id: "change-lines", mode: editcmd.ModeInsert, operators: true}}},
		{true, "S", []want{{id: "change-lines", mode: editcmd.ModeInsert, operators: true}}},
		{true, "Y", []want{{id: "yank-lines", operators: true}}},
		// ノーマルモードの U（リドゥ）は、ビジュアルモードの u と U（小文字と大文字にする）を変えない。
		{true, "u", []want{{id: "lowercase", operators: true}}},
		{true, "U", []want{{id: "uppercase", operators: true}}},
		{true, "iw", []want{{id: "inner-word"}}},
		{true, "ib", []want{{id: "inner-surround-auto"}}},
		{true, "i(", []want{{id: "inner-paren"}}},
		{true, "o", []want{{id: "visual-swap"}}},
		{true, "2sa([", []want{{id: "surround-add", char: "([", operators: true}}},
		{true, "sr(", []want{{id: "surround-replace-edges", char: "(", operators: true}}},
		{true, "3sd", []want{{id: "surround-delete-edges", count: 3, operators: true}}},
	} {
		p := input.NewParser(input.DefaultKeymap(Operations()))
		p.SetVisual(tt.visual)
		var got []want
		for _, k := range editcmd.MustParseKeys(tt.keys) {
			for _, r := range p.Feed(k) {
				c := r.Command
				w := want{id: c.Action.ID + c.Operator.ID, char: strings.Trim(string(c.Char)+string(c.Target.Char), "\x00"), mode: c.Mode, operators: c.Operator.ID != ""}
				if w.id == "" {
					w.id = c.Target.Ref.ID
				}
				if c.CountGiven {
					w.count = c.Count
				}
				for _, s := range c.Surrounds {
					w.char += string(s.Char)
				}
				got = append(got, w)
			}
		}
		if len(got) != len(tt.want) {
			t.Errorf("visual %v, %s = %+v, want %+v", tt.visual, tt.keys, got, tt.want)
			continue
		}
		for i := range got {
			if got[i] != tt.want[i] {
				t.Errorf("visual %v, %s = %+v, want %+v", tt.visual, tt.keys, got, tt.want)
			}
		}
	}

	// DefaultKeymap は呼ぶたびに別の値を返す。
	if err := input.DefaultKeymap(Operations()).Bind(input.Binding{Kind: input.BindMotion, Keys: editcmd.MustParseKeys("Q"), Ref: editcmd.Ref{ID: "q"}}); err != nil {
		t.Fatal(err)
	}
	if _, ok := input.DefaultKeymap(Operations()).Lookup(input.MapNormal, editcmd.MustParseKeys("Q")); ok {
		t.Error("DefaultKeymap が登録を共有している")
	}
}

// 操作の ID の一覧にある本体の操作は、どのモードでも、実行の側（command.State）に実装がある。
// 実装の種類が宣言に合うことは、表を作るときの検査（command.NewOperations）が確かめる。ここでは、実行の側が、種類ごとに表の実装を引いて
// 実行することを、値を実行して確かめる。インサートモードの操作は、internal/command の TestOperationTraitsMatch が実行する。
//
// req: FR-02, FR-03
func TestDefaultKeysImplemented(t *testing.T) {
	n := 0
	for _, a := range input.Actions(Operations()) {
		if a.Provider || a.Modes&(input.MapNormal|input.MapVisual) == 0 {
			continue
		}
		n++
		ref := editcmd.Ref{ID: a.ID}
		cmd := editcmd.Command{Count: 1, Char: 'b', Surrounds: []editcmd.Surround{{Char: '('}, {Char: '['}}}
		switch a.Kind {
		case input.BindMotion:
			cmd.Kind, cmd.Target = editcmd.KindMotion, editcmd.Target{Kind: editcmd.TargetMotion, Ref: ref, Char: 'b'}
		case input.BindTextObject:
			cmd.Kind, cmd.Operator = editcmd.KindOperator, editcmd.Ref{ID: "yank"}
			cmd.Target = editcmd.Target{Kind: editcmd.TargetTextObject, Ref: ref, Surround: editcmd.Surround{Char: '('}}
		case input.BindOperator:
			cmd.Kind, cmd.Operator, cmd.Target = editcmd.KindOperator, ref, editcmd.Target{Kind: editcmd.TargetLine}
		case input.BindAction:
			cmd.Kind, cmd.Action = editcmd.KindAction, ref
		}
		if a.Modes&input.MapNormal == 0 && a.Kind != input.BindTextObject { // ビジュアルモードだけの操作は、選択に対して実行する
			cmd.Target = editcmd.Target{}
		}
		st := command.New(buffer.New("(ab) [cd]\n"), input.NewParser(input.DefaultKeymap(Operations())), commandOperations())
		if a.Modes&input.MapNormal == 0 {
			st.Feed(editcmd.Rune('v'))
		}
		if err := st.Execute(cmd).Err; err != nil && strings.Contains(err.Error(), "unknown") {
			t.Errorf("操作 %s（%v）: %v", a.ID, a.Kind, err)
		}
	}
	if n < 100 {
		t.Errorf("確かめた操作が %d 件しかない", n)
	}
	st := command.New(buffer.New("ab\n"), input.NewParser(input.DefaultKeymap(Operations())), commandOperations())
	if err := st.Execute(editcmd.Command{Kind: editcmd.KindAction, Action: editcmd.Ref{ID: "no-such-operation"}}).Err; err == nil || !strings.Contains(err.Error(), "unknown") {
		t.Errorf("実装の無い操作の誤り = %v", err)
	}
}
