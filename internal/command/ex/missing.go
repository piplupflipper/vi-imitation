package ex

import "strings"

// missingCommand は、Vim にあって本体に無い Ex コマンドの名前に、代わりに使うコマンドの案内を対応付ける表の 1 行である。
//
// 表は、名前がどのコマンドにも別名にも当たらず、E492 にするときだけ引く。本体のコマンド、設定ファイルの別名（FR-150）、
// 拡張機能のコマンドに同じ名前があれば、そちらを実行し、案内は出さない。
type missingCommand struct {
	name string // Vim の省略しない名前
	min  int    // Vim で省略できる最短の長さ
	// hint は、E492 の文の後ろに括弧で付ける案内を返す。st は、案内を選ぶのに使う実行中の状態である。空なら案内を付けない。
	// 本体は 1 行のメッセージを画面の幅で切るので、引数の無いコマンドの誤りが 80 桁に収まる長さにする。改行は含めない
	// （2 行にすると、続けるためのキーを待つ問いが出て、続けて打った <Space> と <CR> を消費する）。
	hint func(st *State) string
}

// missingCommands は、案内を出す名前の表である。省略できる長さは、Vim 9.1 の fullcommand() で確かめた（2026-12-29。
// :sp は :split、:vs は :vsplit、:vne は :vnew になり、:ne は :next、:v は :vglobal、:s は :substitute になる）。
//
// 画面の分割（:split など）は、要件定義 3.2 の対象外なので作らない。向きは、Vim の既定で窓が並ぶ向き（:split と :new は上下、
// :vsplit と :vnew は左右）に合わせる。
//
// req: FR-521
var missingCommands = []missingCommand{
	{name: "split", min: 2, hint: splitHint(SplitDown)},
	{name: "vsplit", min: 2, hint: splitHint(SplitRight)},
	{name: "new", min: 3, hint: splitHint(SplitDown)},
	{name: "vnew", min: 3, hint: splitHint(SplitRight)},
}

// splitHint は、分割のコマンドの代わりに、向き d の :tab.split を案内する関数を返す。
// :tab.split は、同じバッファを 2 つの窓に出す Vim の :split と違い、タブを新しいペインへ移すので、そのことを文に書く。
// :tab.split を実行しても断られる場所（端末多重化ソフトの外、ポップアップの中、見比べのペインなど。State.CanTabSplit）では、案内しない。
func splitHint(d SplitDir) func(st *State) string {
	return func(st *State) string {
		if st.CanTabSplit == nil || !st.CanTabSplit() {
			return ""
		}
		return ":" + tabSplitName + " " + splitDirWords[d] + " でタブを移す"
	}
}

// notEditorCommand は、コマンドの名前 name がどのコマンドにも当たらないことを表す誤り（E492）を返す。
// src は、誤りに出すコマンドラインである。name が missingCommands の行に当たれば、案内を付ける。
//
// req: FR-521
func (c *execCtx) notEditorCommand(pos int, name, src string) *Error {
	err := errAt(pos, codeNotEditorCommand, "エディタのコマンドではありません: %s", strings.TrimSpace(src))
	for _, m := range missingCommands {
		if len(name) >= m.min && strings.HasPrefix(m.name, name) {
			if hint := m.hint(c.st); hint != "" {
				err.Msg += "（" + hint + "）"
			}
			break
		}
	}
	return err
}
