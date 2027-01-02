package editor

import (
	"testing"
	"unicode"

	"github.com/piplupflipper/vi-imitation/internal/editcmd"
	"github.com/piplupflipper/vi-imitation/internal/input"
)

// caseRelation は、大文字のキーの操作が、小文字のキーの操作の何に当たるかである（FR-144）。
type caseRelation int

const (
	caseReverse   caseRelation = iota + 1 // 向きを逆にしたもの（n と N）
	caseLarger                            // 単位を大きくしたもの（w と W）
	caseLineEdge                          // 行の端まで広げたもの（d と D）
	caseException                         // 例外（J と K。要件定義 FR-144）
)

// uppercaseKey は、既定のキーの表の、英字 1 文字の大文字のキー 1 つである。
type uppercaseKey struct {
	mode  input.MapMode
	upper rune
	// lower は、対になる小文字の側のキーの列である。lowerMode のモードで、本体の既定のキーとして登録してあることを確かめる。
	// 空なら確かめない（例外のキー）。
	lower     string
	lowerMode input.MapMode
	rel       caseRelation
}

// uppercaseKeys は、本体の既定のキーの、英字 1 文字の大文字のキーのすべてと、小文字のキーとの関係である（FR-144）。
// 大文字のキーを足すときは、ここに行を足す。どの関係にも当たらないキーは、要件定義の FR-144 の例外に書いてから caseException にする。
//
// 次の点は、#280 の issue の表に無いので、実装のときに決めた。
//   - G は gg と向きが逆（最後の行へ、最初の行へ）とした
//   - s は囲みの操作の接頭辞で、既定の操作が無い（要件定義 1.1）。S（ノーマルモードの cc と、ビジュアルモードの行の c）の対は、
//     ビジュアルモードの c（選択を消して入力する。Vim の v_s と同じで、Vim のノーマルモードの s は cl）とした
//   - ビジュアルモードの u と U は、小文字にする操作と大文字にする操作の組なので、向きが逆とした
//   - ビジュアルモードの I と A は、ノーマルモードの i と a を選んだ行ごとの行の端まで広げたもの（FR-141）とした
//     （ビジュアルモードの i と a は、テキストオブジェクトの接頭辞である）
var uppercaseKeys = []uppercaseKey{
	{input.MapNormal, 'N', "n", input.MapNormal, caseReverse},
	{input.MapNormal, 'F', "f", input.MapNormal, caseReverse},
	{input.MapNormal, 'T', "t", input.MapNormal, caseReverse},
	{input.MapNormal, 'G', "gg", input.MapNormal, caseReverse},
	{input.MapNormal, 'P', "p", input.MapNormal, caseReverse},
	{input.MapNormal, 'O', "o", input.MapNormal, caseReverse},
	{input.MapNormal, 'X', "x", input.MapNormal, caseReverse},
	{input.MapNormal, 'U', "u", input.MapNormal, caseReverse},
	{input.MapNormal, 'W', "w", input.MapNormal, caseLarger},
	{input.MapNormal, 'B', "b", input.MapNormal, caseLarger},
	{input.MapNormal, 'E', "e", input.MapNormal, caseLarger},
	{input.MapNormal, 'V', "v", input.MapNormal, caseLarger},
	{input.MapNormal, 'S', "c", input.MapVisual, caseLarger},
	{input.MapNormal, 'A', "a", input.MapNormal, caseLineEdge},
	{input.MapNormal, 'I', "i", input.MapNormal, caseLineEdge},
	{input.MapNormal, 'D', "d", input.MapNormal, caseLineEdge},
	{input.MapNormal, 'C', "c", input.MapNormal, caseLineEdge},
	{input.MapNormal, 'Y', "y", input.MapNormal, caseLineEdge},
	{input.MapNormal, 'J', "", 0, caseException},
	{input.MapNormal, 'K', "", 0, caseException},
	{input.MapVisual, 'N', "n", input.MapVisual, caseReverse},
	{input.MapVisual, 'F', "f", input.MapVisual, caseReverse},
	{input.MapVisual, 'T', "t", input.MapVisual, caseReverse},
	{input.MapVisual, 'G', "gg", input.MapVisual, caseReverse},
	{input.MapVisual, 'U', "u", input.MapVisual, caseReverse},
	{input.MapVisual, 'W', "w", input.MapVisual, caseLarger},
	{input.MapVisual, 'B', "b", input.MapVisual, caseLarger},
	{input.MapVisual, 'E', "e", input.MapVisual, caseLarger},
	{input.MapVisual, 'V', "v", input.MapVisual, caseLarger},
	{input.MapVisual, 'D', "d", input.MapVisual, caseLarger},
	{input.MapVisual, 'C', "c", input.MapVisual, caseLarger},
	{input.MapVisual, 'S', "c", input.MapVisual, caseLarger},
	{input.MapVisual, 'Y', "y", input.MapVisual, caseLarger},
	{input.MapVisual, 'I', "i", input.MapNormal, caseLineEdge},
	{input.MapVisual, 'A', "a", input.MapNormal, caseLineEdge},
	// ビジュアルモードの J（選んだ行をつなぐ。FR-340）は、ノーマルモードの J と同じ例外である。
	{input.MapVisual, 'J', "", 0, caseException},
}

// 本体の既定のキーの、ノーマルモードとビジュアルモードの英字 1 文字の大文字のキーは、どれも小文字のキーとの関係
// （向きが逆、単位が大きい、行の端まで）を uppercaseKeys に持ち、例外は J と K だけである。
// 対になる小文字のキーも、既定のキーとして登録してある。
//
// req: FR-144
func TestUppercaseKeys(t *testing.T) {
	km := input.DefaultKeymap(Operations())
	type key struct {
		mode  input.MapMode
		upper rune
	}
	bound := map[key]input.Binding{}
	for _, b := range km.Bindings() {
		if len(b.Keys) != 1 || !b.Keys[0].Plain() || b.Keys[0].Rune > unicode.MaxASCII || !unicode.IsUpper(b.Keys[0].Rune) {
			continue
		}
		for _, mode := range []input.MapMode{input.MapNormal, input.MapVisual} {
			if b.Modes&mode != 0 {
				bound[key{mode, b.Keys[0].Rune}] = b
			}
		}
	}
	listed := map[key]bool{}
	for _, u := range uppercaseKeys {
		k := key{u.mode, u.upper}
		if listed[k] {
			t.Errorf("%s の %c が uppercaseKeys に 2 行ある", input.ModeName(u.mode), u.upper)
		}
		listed[k] = true
		if _, ok := bound[k]; !ok {
			t.Errorf("%s の %c が既定のキーに無い", input.ModeName(u.mode), u.upper)
		}
		if u.rel == caseException {
			// 例外は、ノーマルモードの J と K と、ビジュアルモードの J（ノーマルモードの J と同じく行をつなぐ）だけである。
			if (u.mode != input.MapNormal || u.upper != 'J' && u.upper != 'K') && (u.mode != input.MapVisual || u.upper != 'J') {
				t.Errorf("%s の %c は FR-144 の例外ではない", input.ModeName(u.mode), u.upper)
			}
			continue
		}
		if _, ok := km.Lookup(u.lowerMode, editcmd.MustParseKeys(u.lower)); !ok {
			t.Errorf("%s の %c の対の %s（%s）が既定のキーに無い", input.ModeName(u.mode), u.upper, u.lower, input.ModeName(u.lowerMode))
		}
	}
	for k, b := range bound {
		if !listed[k] {
			t.Errorf("%s の %c（%s）の、小文字のキーとの関係が uppercaseKeys に無い（FR-144）", input.ModeName(k.mode), k.upper, b.Ref.ID)
		}
	}
}
