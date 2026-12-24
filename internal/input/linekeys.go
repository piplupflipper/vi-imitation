package input

import (
	"slices"

	"github.com/piplupflipper/vi-imitation/internal/editcmd"
)

// オペレーターを重ねて行を対象にするキー（dd、guu、gugu）と、オペレーターと対象を組み合わせた列（ciw）を、
// キーの一覧（FR-90）とヘルプ（FR-89）のために、オペレーターの登録から求める。
// どちらも Keymap に登録された 1 件のキーの列ではなく、Parser がオペレーターの後のキーとして読む（Parser.match）。

// LineBindings は、オペレーターを重ねて行を対象にするキーの列を、オペレーターの登録（本体、拡張機能、利用者の設定）の順に返す。
// 重ね方は Parser と同じ 2 つ（最後のキーを重ねる guu と、キーの列の全体を重ねる gugu）で、Parser に実際に読ませて、
// 行を対象にするオペレーターになる列だけを返す。次の列は、重ねた形でも行を対象にするオペレーターとして読まれないので返さない。
//
//   - gcc: comment-line の登録がある（Bindings の側に出る）。gcgc: 続くコメントの行のテキストオブジェクトを対象にする
//   - >> と <<: ノーマルモードの > と < は、対象を待たない操作である（打つと 2 回ずれる）
//   - saa: 続けて打つ文字が " や ( のとき、a" や a( のテキストオブジェクトとして読まれる（行を囲むのは sasa）
//
// 返す値は一覧に出すためのもので、Kind と Ref はオペレーターのもの、Keys は重ねた列、Modes は MapNormal、
// Description は Binding.LineDescription（無ければオペレーターの説明か ID から作る）、Line は true である。
// Bind には渡せるが、登録しなくても効く。
//
// overridden は、利用者の設定が操作を割り当てた（Override）ために効かなくなった、本体と拡張機能の列である
// （d に操作を割り当てたときと、dd そのものに操作を割り当てたとき）。d に元と同じ delete を割り当て直したときも、効くのは設定の
// 登録なので、d の登録（Overridden）と同じく、本体の dd は overridden に、設定の dd は active に入れる。
// 別のキー（X）に delete を割り当てただけなら、本体の dd は active のままである。
//
// req: FR-456
func (m *Keymap) LineBindings() (active, overridden []Binding) {
	add := func(b Binding, keys []editcmd.Key, dst *[]Binding) {
		b.Keys, b.Modes, b.Description, b.Line = keys, MapNormal, lineDescription(b), true
		*dst = append(*dst, b)
	}
	base := m.Defaults()
	for _, b := range base.bindings {
		// 設定が同じ操作を割り当て直したオペレーターは、読んだ結果（readsAsLine）では元の登録と見分けられないので、登録で見る。
		op, _ := m.Lookup(MapNormal, b.Keys)
		for _, keys := range doubledKeys(b) {
			switch {
			case !base.readsAsLine(keys, b):
			case !op.User && m.readsAsLine(keys, b):
				add(b, keys, &active)
			default:
				add(b, keys, &overridden)
			}
		}
	}
	for _, b := range m.bindings {
		if !b.User {
			continue
		}
		for _, keys := range doubledKeys(b) {
			if m.readsAsLine(keys, b) {
				add(b, keys, &active)
			}
		}
	}
	return active, overridden
}

// OperatorSplit は、オペレーターとモーションかテキストオブジェクトを組み合わせたキーの列（ciw）を、2 つの登録に分けたものである（SplitOperator）。
type OperatorSplit struct {
	// Operator はオペレーター（c）の登録、Target は対象（iw）の登録である。
	Operator, Target Binding
	// Overridden は、利用者の設定が操作の表に登録した割り当て（UserBinding）のために今は効かず、
	// 上書きされた既定のキー（本体と拡張機能の登録）として読んだことを表す。
	// 右辺をキーの列で書いた設定（internal/editor の remapper）はこの表に無いので、ここには入らない。
	Overridden bool
}

// SplitOperator は、keys が、ノーマルモードのオペレーターと、モーションかテキストオブジェクトを組み合わせた列（ciw、d$、gUiw）なら、
// 2 つの登録に分けて返す。文字の引数（dfx の x、saiw" の "）は、書いても省いてもよい。回数とレジスターを含む列は false である。
// 今のキーマップで読めなければ、利用者の設定が上書きした既定のキーとして読む（Overridden。キーの一覧とヘルプは、
// 上書きされた既定のキーも出すため）。c を別の操作にしたときと、ciw そのものや途中の ci に操作を割り当てたときである。
//
// req: FR-456
func (m *Keymap) SplitOperator(keys []editcmd.Key) (OperatorSplit, bool) {
	if s, ok := m.splitOperator(keys); ok {
		return s, true
	}
	s, ok := m.Defaults().splitOperator(keys)
	s.Overridden = ok
	return s, ok
}

// splitOperator は、m の登録だけで keys を分ける。Parser と同じく、keys の先頭に一致する最も長い登録に決め、
// それがオペレーターでなければ false を返す。
func (m *Keymap) splitOperator(keys []editcmd.Key) (OperatorSplit, bool) {
	for n := len(keys); n > 0; n-- {
		op, ok := m.Lookup(MapNormal, keys[:n])
		if !ok {
			continue
		}
		if op.Kind != BindOperator {
			break
		}
		t, ok := m.targetOf(op, keys[n:])
		if !ok {
			break
		}
		return OperatorSplit{Operator: op, Target: t}, true
	}
	return OperatorSplit{}, false
}

// targetOf は、オペレーター op の後のキーの列 rest が対象（と、対象と op が取る文字の引数）なら、対象の登録を返す。
func (m *Keymap) targetOf(op Binding, rest []editcmd.Key) (Binding, bool) {
	for n := len(rest); n > 0; n-- {
		if n < len(rest) {
			if _, ok := charArg(rest[n]); !ok {
				return Binding{}, false
			}
		}
		t, ok := m.Lookup(MapOperatorPending, rest[:n])
		if !ok {
			continue
		}
		chars := 0
		for _, b := range []Binding{op, t} {
			chars += b.CharArgs()
		}
		if len(rest)-n <= chars {
			return t, true
		}
	}
	return Binding{}, false
}

// Defaults は、利用者の設定の割り当て（User）を除き、それが取り除いた登録を戻したキーマップを返す。
// 設定の下でもキーが元の操作になるかを、設定が無いときの結果と比べて決めるのに使う（internal/editor の keyEffects）。
func (m *Keymap) Defaults() *Keymap {
	out := NewKeymap()
	for _, b := range slices.Concat(m.bindings, m.overridden) {
		if !b.User {
			out.bindings = append(out.bindings, b)
		}
	}
	return out
}

// doubledKeys は、ノーマルモードのオペレーター b を重ねたキーの列（Parser.match の 2 つの形）を返す。オペレーターでなければ nil である。
func doubledKeys(b Binding) [][]editcmd.Key {
	if b.Kind != BindOperator || b.Modes&MapNormal == 0 {
		return nil
	}
	out := [][]editcmd.Key{append(slices.Clone(b.Keys), b.Keys[len(b.Keys)-1])}
	if len(b.Keys) > 1 {
		out = append(out, slices.Concat(b.Keys, b.Keys))
	}
	return out
}

// readsAsLine は、m を引く Parser が、ノーマルモードの初期状態から打った keys を、行を対象にするオペレーター op の 1 つの値として読むかを返す。
// 対象の後に文字を取るオペレーター（sa）では、keys を打ち終えた時点で文字を待っていなければ false にする。
// より長い登録を待っていれば、続けて打つ文字が対象の一部として読まれうるためである（saa の後の "）。
// 文字を取らないオペレーターでは、より長い登録を待っていても、次のキーか時間切れで行を対象にするので true にする。
func (m *Keymap) readsAsLine(keys []editcmd.Key, op Binding) bool {
	p := NewParser(m)
	var rs []editcmd.Result
	for _, k := range keys {
		rs = append(rs, p.Feed(k)...)
	}
	if op.CharArgs() > 0 {
		if p.st != stChar || p.charFor != charCommand && p.charFor != charSurround {
			return false
		}
		rs = append(rs, p.Feed(editcmd.Rune('x'))...)
	} else {
		rs = append(rs, p.Flush()...)
	}
	return len(rs) == 1 && rs[0].Status == editcmd.StatusDone && rs[0].Command.Kind == editcmd.KindOperator &&
		rs[0].Command.Operator == op.Ref && rs[0].Command.Target.Kind == editcmd.TargetLine
}

// lineDescription は、オペレーター b を重ねたキーの説明文である。本体のオペレーターは表の説明文（LineDescription）、
// 無いもの（拡張機能のオペレーター）は、オペレーターの説明文（無ければ ID）に、行が対象であることを添える。
func lineDescription(b Binding) string {
	switch {
	case b.LineDescription != "":
		return b.LineDescription
	case b.Description != "":
		return b.Description + "（行が対象）"
	}
	return b.Ref.ID + "（行が対象）"
}
