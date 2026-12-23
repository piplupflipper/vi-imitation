package editor

import (
	"reflect"
	"slices"
	"strings"

	"github.com/piplupflipper/vi-imitation/internal/editcmd"
	"github.com/piplupflipper/vi-imitation/internal/input"
)

// キーの一覧（:keys）とヘルプ（:help）に出すキーが、設定の keymap の下でも元の操作になるかの判定（FR-90、FR-459。基本設計 7.2）。
//
// 設定の左辺が手前に当たるかでは決めない。右辺がオペレーターで終わる設定（"d": "\"_d"）では、展開した後もオペレーターが対象を
// 待つので、続くキー（dd、diw、do）は今までどおり効くためである。実際に打ったときと同じく、キーの列を展開の層（remapper）と
// Parser に流し、前に付いたレジスターと回数を除いた結果が、設定が無いときと同じ 1 つの操作になれば、効くとする。

// keyEffects は、判定の材料と、判定した結果の行である。設定とキーマップは起動した後に変わらないので、初めて使うときに 1 回だけ作る。
type keyEffects struct {
	remap *remapper
	// current は今のキーマップ、defaults は、利用者の設定が操作を割り当てる前のキーマップである。
	current, defaults *input.Keymap
	// rows は、接頭辞で絞らないキーの一覧の行（collectKeyRows の順）、parser は、Parser が先に読むキーの行である。
	rows, parser []keyRow
}

// keyVia は、元の操作になるが、設定の keymap の項目を通ることを表す。
type keyVia struct {
	// Modes は、通るモードである。
	Modes input.MapMode
	// LHS は項目の左辺、RHS は右辺のキーの列である。右辺が操作の ID か Ex コマンドなら、RHS は nil である。
	LHS, RHS []editcmd.Key
}

// keyEffects は、判定の材料を返す。
func (e *Editor) keyEffects() *keyEffects {
	if e.effects == nil {
		t := &keyEffects{remap: e.remap, current: e.keymap, defaults: e.keymap.Defaults()}
		if t.remap == nil {
			t.remap = &remapper{}
		}
		t.rows, t.parser = t.collectRows(), t.parserRows()
		e.effects = t
	}
	return e.effects
}

// feed は、モード mode（mapNormal か mapVisual）の初期状態から keys を打ち、続くキーが時間内に来なかったときの結果を返す。
// mapped なら設定の右辺のキーの列に展開し、そうでなければ展開しない。打ち終えても操作が決まらなければ nil を返す。
// ノーマルモードの初期状態で打つ <Esc> は何もしないので、その結果（StatusCanceled）は除く。
func (t *keyEffects) feed(km *input.Keymap, mapped bool, mode mapMode, keys []editcmd.Key) []editcmd.Result {
	p := input.NewParser(km)
	p.SetVisual(mode == mapVisual)
	r := &remapper{}
	if mapped {
		r.maps = t.remap.maps
	}
	var out []editcmd.Result
	send := func(ks []editcmd.Key) {
		for _, k := range ks {
			out = append(out, p.Feed(k)...)
		}
	}
	for _, k := range keys {
		// Editor.mapMode と同じく、キーの列の途中では展開しない。
		m := mode
		if p.Pending() {
			m = mapNone
		}
		send(r.feed(m, k))
	}
	for r.pendingKeys() {
		send(r.flush())
	}
	out = append(out, p.Flush()...)
	if p.Pending() {
		return nil
	}
	if mode == mapNormal {
		out = slices.DeleteFunc(out, func(r editcmd.Result) bool { return r.Status == editcmd.StatusCanceled })
	}
	return out
}

// same は、mode で keys を打つと、設定の右辺のキーの列が無いときの km の操作と同じ 1 つの操作になるかを返す。
// keys だけでは操作が決まらないキー（オペレーター、文字を取る操作）は、tails のどれかを続けて打って比べる。
// prefix なら、keys はレジスターか回数そのものなので、それも比べる。
// どの tails でも元の操作が決まらなければ、設定のどの項目も通らないときだけ、同じとみなす。
func (t *keyEffects) same(km *input.Keymap, mode mapMode, keys []editcmd.Key, tails [][]editcmd.Key, prefix bool) bool {
	command := func(rs []editcmd.Result) (editcmd.Command, bool) {
		if len(rs) != 1 || rs[0].Status != editcmd.StatusDone {
			return editcmd.Command{}, false
		}
		c := rs[0].Command
		if !prefix {
			c.Register, c.Count, c.CountGiven = 0, 1, false
		}
		return c, true
	}
	known := false
	for _, tail := range tails {
		typed := slices.Concat(keys, tail)
		want, ok := command(t.feed(km, false, mode, typed))
		if !ok {
			continue
		}
		known = true
		if got, ok := command(t.feed(t.current, true, mode, typed)); ok && reflect.DeepEqual(got, want) {
			return true
		}
	}
	return !known && t.via(mode, keys) == nil
}

// via は、mode で keys を打つと最初に通る、設定の keymap の項目を返す。通らなければ nil である。
func (t *keyEffects) via(mode mapMode, keys []editcmd.Key) *keyVia {
	mm := input.MapNormal
	if mode == mapVisual {
		mm = input.MapVisual
	}
	for n := len(keys); n > 0; n-- {
		if m, _ := t.remap.lookup(mode, keys[:n]); m != nil {
			return &keyVia{Modes: mm, LHS: m.lhs, RHS: m.rhs}
		}
	}
	for n := len(keys); n > 0; n-- {
		if b, ok := t.current.Lookup(mm, keys[:n]); ok {
			if b.User {
				return &keyVia{Modes: mm, LHS: b.Keys}
			}
			break
		}
	}
	return nil
}

// judge は、登録 b の操作が効かないモードと、設定の項目を通って効くモードを返す。
// replaced は、設定が操作の ID で割り当てたために取り除かれた登録（input.Keymap.Overridden）であることを表す。
func (t *keyEffects) judge(b input.Binding, replaced bool) (dead input.MapMode, via []keyVia) {
	km := t.defaults
	if b.User {
		km = t.current
	}
	add := func(v *keyVia) {
		if v == nil || b.User && v.RHS == nil {
			return // 設定の割り当てそのものの行
		}
		i := slices.IndexFunc(via, func(x keyVia) bool { return slices.Equal(x.LHS, v.LHS) && slices.Equal(x.RHS, v.RHS) })
		if i < 0 {
			via = append(via, *v)
			return
		}
		via[i].Modes |= v.Modes
	}
	for _, x := range []struct {
		mode mapMode
		mm   input.MapMode
	}{{mapNormal, input.MapNormal}, {mapVisual, input.MapVisual}} {
		switch {
		case b.Modes&x.mm == 0:
		case t.same(km, x.mode, b.Keys, keyTails(b, x.mode), false):
			add(t.via(x.mode, b.Keys))
		default:
			dead |= x.mm
		}
	}
	// オペレーターの後とインサートモードでは、Parser に流せない（command.State が表を引く）か、展開しないので、登録で見る。
	for _, mm := range []input.MapMode{input.MapOperatorPending, input.MapInsert} {
		if b.Modes&mm == 0 {
			continue
		}
		if mm == input.MapInsert && t.insertMapped(b.Keys) {
			dead |= mm
			continue
		}
		if !replaced {
			continue
		}
		if now, ok := t.current.Lookup(mm, b.Keys); ok && now.Kind == b.Kind && now.Ref == b.Ref {
			add(&keyVia{Modes: mm, LHS: now.Keys})
			continue
		}
		dead |= mm
	}
	return dead, via
}

// insertMapped は、インサートモードで keys を打つと、設定の keymap の項目が先に当たるかを返す。
func (t *keyEffects) insertMapped(keys []editcmd.Key) bool {
	return slices.ContainsFunc(t.remap.maps[mapInsert], func(m mapping) bool { return hasKeyPrefix(keys, m.lhs) })
}

// 判定のために続けて打つキーである。設定が一部を別の操作に替えていても比べられるように、いくつか試す。
var (
	tailTargets = editcmd.MustParseKeys("wj$b")
	tailCounted = [][]editcmd.Key{editcmd.MustParseKeys("yy"), editcmd.MustParseKeys("dd"), editcmd.MustParseKeys("x"), editcmd.MustParseKeys("p")}
	tailChosen  = [][]editcmd.Key{editcmd.MustParseKeys("y"), editcmd.MustParseKeys("d"), editcmd.MustParseKeys("c"), editcmd.MustParseKeys("U")}
)

// keyTails は、登録 b の操作が mode で決まるまでに、キーの後に続けて打つキーの列の候補を返す。
func keyTails(b input.Binding, mode mapMode) [][]editcmd.Key {
	var chars []editcmd.Key
	if b.TakesChar {
		chars = append(chars, editcmd.Rune('x'))
	}
	if b.TakesSecondChar {
		chars = append(chars, editcmd.Rune('y'))
	}
	if b.Kind != input.BindOperator || b.Line || mode == mapVisual {
		return [][]editcmd.Key{chars}
	}
	var out [][]editcmd.Key
	for _, t := range tailTargets {
		out = append(out, append([]editcmd.Key{t}, chars...))
	}
	return out
}

// parserRows は、表を引く前に読むキー（回数、レジスター、マクロ、ドットリピート、<Esc>。input.ParserKeys）の行を返す。
//
// 引数を取るキーは、引数のどれかで元の働きになれば効くとする。設定が qa だけを割り当てても、qb は記録を始めるためである。
// {回数} は、1 から 9 のどれかで効けば効くとする。
func (t *keyEffects) parserRows() []keyRow {
	var names []editcmd.Key
	for r := 'a'; r <= 'z'; r++ {
		names = append(names, editcmd.Rune(r))
	}
	var rows []keyRow
	for _, k := range input.ParserKeys() {
		row := keyRow{Label: k.Keys, Modes: k.Modes, Description: k.Description}
		head := helpArgCut(k.Keys)
		for _, x := range []struct {
			mode mapMode
			mm   input.MapMode
			next [][]editcmd.Key // 回数とレジスターの後に打つ操作
		}{{mapNormal, input.MapNormal, tailCounted}, {mapVisual, input.MapVisual, tailChosen}} {
			if k.Modes&x.mm == 0 {
				continue
			}
			works := false
			switch head {
			case "":
				for _, d := range editcmd.MustParseKeys("123456789") {
					works = works || t.same(t.defaults, x.mode, []editcmd.Key{d}, x.next, true)
				}
			case `"`:
				for _, n := range names {
					works = works || t.same(t.defaults, x.mode, []editcmd.Key{editcmd.Rune('"'), n}, x.next, true)
				}
			default:
				keys := editcmd.MustParseKeys(head)
				tails := [][]editcmd.Key{nil}
				if head != k.Keys {
					tails = nil
					for _, n := range names {
						tails = append(tails, []editcmd.Key{n})
					}
				}
				if works = t.same(t.defaults, x.mode, keys, tails, false); works {
					if v := t.via(x.mode, keys); v != nil {
						row.Via = append(row.Via, *v)
					}
				}
			}
			if !works {
				row.Overridden |= x.mm
			}
		}
		if k.Modes&input.MapInsert != 0 && t.insertMapped(editcmd.MustParseKeys(head)) {
			row.Overridden |= input.MapInsert
		}
		rows = append(rows, row)
	}
	return rows
}

// combo は、オペレーターと対象を組み合わせた列 keys を x と読んだとき（input.Keymap.SplitOperator）、打つとそのとおりの操作になるかと、
// 通る設定の項目を返す。
func (t *keyEffects) combo(keys []editcmd.Key, x input.OperatorSplit) (works bool, via *keyVia) {
	km := t.current
	if x.Overridden {
		km = t.defaults
	}
	if !t.same(km, mapNormal, keys, [][]editcmd.Key{nil, {editcmd.Rune('x')}, editcmd.MustParseKeys("xy")}, false) {
		return false, nil
	}
	if via = t.via(mapNormal, keys); via != nil && via.RHS == nil {
		// 設定が操作を割り当てたオペレーター（X に delete）の組み合わせは、その操作として読んだものなので、書き添えない。
		via = nil
	}
	return true, via
}

// overriddenNote は、モード modes のキーのうち、over で設定の keymap が優先することの知らせである。over が 0 なら空を返す。
// 一部のモードだけなら、そのモードを書く（#233）。キーの一覧の印と、ヘルプの知らせの両方に使う。
//
// 「効かない」とは書かない。設定の右辺が、元の操作に何かを足した列（"n": "nzz"）か、同じ働きの別の書き方（"Y": "y$"）なら、
// 打つと元の説明のとおりにも動くためである。
func overriddenNote(over, modes input.MapMode) string {
	const note = "設定の keymap が優先"
	if over == 0 {
		return ""
	}
	if over == modes {
		return note
	}
	return modeLetters(over) + " では" + note
}

// viaNote は、設定の項目を通って効く行の、キーの一覧に添える印である。モードの一部だけなら、そのモードを書く。
func viaNote(v keyVia, modes input.MapMode) string {
	s := "設定の " + editcmd.KeysString(v.LHS) + " を通る"
	if v.Modes != modes {
		s = modeLetters(v.Modes) + " では" + s
	}
	return s
}

// viaText は、設定の項目を通って効くことの、ヘルプに出す説明（Markdown）を返す。
func viaText(via []keyVia, modes input.MapMode) string {
	var out []string
	for _, v := range via {
		s := "`keymap` の " + keyCode(editcmd.KeysString(v.LHS)) + " "
		if v.RHS != nil {
			s = strings.TrimSuffix(s, " ") + "（" + keyCode(editcmd.KeysString(v.RHS)) + " と打つのと同じ）"
		}
		s += "を通って、この操作になる"
		if v.Modes != modes {
			s = modeNames(v.Modes, false) + "モードでは、" + s
		}
		out = append(out, s)
	}
	return strings.Join(out, "。")
}
