package editor

import (
	"fmt"
	"slices"
	"sort"

	"github.com/piplupflipper/vi-imitation/internal/editcmd"
	"github.com/piplupflipper/vi-imitation/internal/input"
)

// mapMode は、利用者のキーマップを引くモードである。
type mapMode int

const (
	mapNone mapMode = iota
	mapNormal
	mapVisual
	mapInsert
	mapCommandLine
)

// mapModeNames は、設定のモードの名前（基本設計 7 章の keymap のキー）である。
var mapModeNames = map[string]mapMode{
	"normal":      mapNormal,
	"visual":      mapVisual,
	"insert":      mapInsert,
	"commandLine": mapCommandLine,
}

// mapping は、利用者のキーマップの 1 件である。
type mapping struct {
	lhs, rhs []editcmd.Key
}

// remapper は、利用者のキーマップ（基本設計 7 章の keymap）で、キーの列を別のキーの列に展開する。
// internal/input の Parser の前段の層である（input.Keymap の doc）。
//
// 展開した列は、もう一度展開しない（この点は Vim の noremap と同じ）。展開した列は、利用者が操作を割り当てた後の操作の表
// （applyKeymapActions）で解釈するので、操作を割り当てたキーはその操作になる（Vim の noremap と違う）。
// 登録の接頭辞を受け取っている間はキーを溜め、続くキーで登録に進めなくなった時点か、時間切れで、先頭から順に確定させる（next）。
// マクロには展開した後のキーが記録される。再生は Parser へ直接渡すので、展開の層を通らなくても同じ結果になる。
type remapper struct {
	maps map[mapMode][]mapping
	// km は、操作の表である。State へ渡す前に展開を試すとき（expand）に、キーの列の途中かを決めるのに使う。
	km *input.Keymap
	// pending は、利用者が打ち、まだ確定していないキーの入力の列、mode は、pending の続きのキーを待ち始めたときのモードである。
	// 確定しなかった残りを入力の列（keyQueue）へ戻せるように、キーだけでなく入力（受けた client や部品）を持つ。
	pending []keyInput
	mode    mapMode
	// probe は、feed を続けて呼ぶ間の、前のキーまでを解釈した Parser である。
	probe *input.Parser
}

// newRemapper は、設定のキーマップ cfg と操作の表 km から remapper を作る。表記の誤りのある項目は捨て、誤りを返す。
// キーマップは本体が持つので、拡張機能の起動を待たずに効く（FR-41）。
//
// 左辺と右辺の <Leader> は leader に置き換える（FR-97。editcmd.ParseKeysLeader）。leader が空なら editcmd.DefaultLeader を使う。
//
// 左辺の表記が違っても、置き換えた後のキーの列が同じになる項目（"<Leader>w"、"<leader>w"、"<Space>w"）は、
// 左辺の表記をバイトの順に並べて最初の項目を使い、残りを誤りとして返す。Go の map の順に依らず、起動ごとに同じ項目が効く。
//
// req: FR-41, FR-97
func newRemapper(cfg map[string]map[string]string, leader []editcmd.Key, km *input.Keymap) (*remapper, []error) {
	r := &remapper{maps: map[mapMode][]mapping{}, km: km}
	var errs []error
	names := make([]string, 0, len(cfg))
	for n := range cfg {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, name := range names {
		mode, ok := mapModeNames[name]
		if !ok {
			errs = append(errs, fmt.Errorf("keymap: 未知のモード %q", name))
			continue
		}
		lhsTexts := make([]string, 0, len(cfg[name]))
		for t := range cfg[name] {
			lhsTexts = append(lhsTexts, t)
		}
		sort.Strings(lhsTexts)
		used := map[string]string{} // 置き換えた後の左辺（KeysString）から、使う項目の左辺の表記へ
		for _, lhsText := range lhsTexts {
			rhsText := cfg[name][lhsText]
			lhs, err := editcmd.ParseKeysLeader(lhsText, leader)
			if err != nil {
				errs = append(errs, fmt.Errorf("keymap.%s: キーの列 %q を読めない: %w", name, lhsText, err))
				continue
			}
			if len(lhs) == 0 {
				errs = append(errs, fmt.Errorf("keymap.%s: キーの列が空です", name))
				continue
			}
			rhs, err := editcmd.ParseKeysLeader(rhsText, leader)
			if err != nil {
				errs = append(errs, fmt.Errorf("keymap.%s: 展開する列 %q を読めない: %w", name, rhsText, err))
				continue
			}
			key := editcmd.KeysString(lhs)
			if first, ok := used[key]; ok {
				errs = append(errs, fmt.Errorf("keymap.%s: %q は %q と同じキーの列 %s になるので、%q を使う", name, lhsText, first, key, first))
				continue
			}
			used[key] = lhsText
			r.maps[mode] = append(r.maps[mode], mapping{lhs: lhs, rhs: rhs})
		}
	}
	return r, errs
}

// leaderKeys は、設定の leader（editor.Config.Leader）をキーの列にする。
// 空なら editcmd.DefaultLeader を使う。読めないときは誤りを返し、既定の leader を返す。
func leaderKeys(s string) ([]editcmd.Key, error) {
	def := editcmd.MustParseKeys(editcmd.DefaultLeader)
	if s == "" {
		return def, nil
	}
	keys, err := editcmd.ParseLeader(s)
	if err != nil {
		return def, fmt.Errorf("leader: %w。既定の %s を使う", err, editcmd.DefaultLeader)
	}
	return keys, nil
}

// pendingKeys は、登録の接頭辞を溜めているかを返す。
func (r *remapper) pendingKeys() bool { return len(r.pending) > 0 }

// ctrlWPending は、ノーマルモードの、<C-w> で始まる登録の接頭辞を溜めているかを返す。
func (r *remapper) ctrlWPending() bool {
	return r.mode == mapNormal && len(r.pending) > 0 && r.pending[0].key == ctrlW
}

// reset は、溜めたキーを捨てる。
func (r *remapper) reset() { r.pending, r.probe = nil, nil }

// lookup は、mode で keys と一致する登録と、keys より長く keys で始まる登録があるかを返す。
func (r *remapper) lookup(mode mapMode, keys []editcmd.Key) (exact *mapping, longer bool) {
	for i := range r.maps[mode] {
		m := &r.maps[mode][i]
		switch {
		case slices.Equal(m.lhs, keys):
			exact = m
		case len(m.lhs) > len(keys) && slices.Equal(m.lhs[:len(keys)], keys):
			longer = true
		}
	}
	return exact, longer
}

// remapKey は、remapper が command.State へ渡すキーの 1 個である。
type remapKey struct {
	key editcmd.Key
	// mapped は、キーマップの展開（登録の右辺）から入ったキーかである。false なら、利用者が打ったキーをそのまま渡す。
	// コマンドラインの行を入力の履歴に積むかを決めるのに使う（command.State.SetKeyMapped。FR-446）。
	mapped bool
}

// tagKeys は、キーの列 keys を、どれも mapped の値の remapKey の列にする。
func tagKeys(keys []editcmd.Key, mapped bool) []remapKey {
	out := make([]remapKey, len(keys))
	for i, k := range keys {
		out[i] = remapKey{key: k, mapped: mapped}
	}
	return out
}

// untagKeys は、remapKey の列からキーの列を取り出す。
func untagKeys(keys []remapKey) []editcmd.Key {
	out := make([]editcmd.Key, len(keys))
	for i, k := range keys {
		out[i] = k.key
	}
	return out
}

// push は、利用者のキーの入力 in を、溜めた列の後ろに足す。
// 複製（*r の写し）に足しても元の列を書き換えないように、列を作り直す。
func (r *remapper) push(in ...keyInput) {
	r.pending = slices.Concat(r.pending, in)
}

// typed は、溜めた列のキーを返す。
func (r *remapper) typed() []editcmd.Key { return inputKeys(r.pending) }

// take は、溜めた列を取り出して空にする。
func (r *remapper) take() []keyInput {
	in := r.pending
	r.pending = nil
	return in
}

// inputKeys は、入力の列 in のキーを返す。
func inputKeys(in []keyInput) []editcmd.Key {
	out := make([]editcmd.Key, len(in))
	for i, x := range in {
		out[i] = x.key
	}
	return out
}

// next は、溜めた列の先頭を 1 回だけ確定させ、command.State へ渡すキーの列を返す。mode は、次のキーを読むモードである。
// 溜めた列が空か、mode の登録の途中で続くキーを待つなら、false を返す。timeout なら、登録の途中でも待たずに確定させる。
// counting なら、回数の数字を読んでいる途中なので、先頭の 0 は回数の続きで、割り当てを引かずにそのまま返す（3 の後の 0。Vim と同じ）。
//
// 溜めた列の最も長い接頭辞が登録と一致すれば、その右辺を返す。一致しなければ、先頭の 1 個をそのまま返す。残りは溜めたままにする。
// 残りのキーがオペレーターか <C-w> の列の途中のキーになるか、別のモード（i の後のインサートモード）や問いのキーになるかは、
// 返した列を実行するまで決まらない（#1027）。このため、呼び出し側は、残りを、返した列を渡した後に読み直す（Editor.feedPending）。
// Vim も、割り当てに当たらなかったキーを 1 個ずつ取り出し、残りはそれを読む時点のモードで割り当てを引く（src/getchar.c の vgetorpeek）。
//
// req: FR-41
func (r *remapper) next(mode mapMode, counting, timeout bool) ([]remapKey, bool) {
	if len(r.pending) == 0 {
		return nil, false
	}
	keys := r.typed()
	if counting && keys[0] == editcmd.Rune('0') {
		mode = mapNone
	}
	if _, longer := r.lookup(mode, keys); longer && !timeout {
		r.mode = mode
		return nil, false
	}
	for n := len(keys); n > 0; n-- {
		if m, _ := r.lookup(mode, keys[:n]); m != nil {
			r.pending = r.pending[n:]
			return tagKeys(m.rhs, true), true
		}
	}
	r.pending = r.pending[1:]
	return []remapKey{{key: keys[0]}}, true
}

// keySettler は、完成した操作と、より長い登録のどちらになるかを待っているキーの列が、続くキー next で長い方に進めないかを返す。
// command.State と input.Parser が満たす。
type keySettler interface {
	Settles(next []editcmd.Key, timeout bool) bool
}

// settles は、溜めた列を渡す前に、s が待っている操作を確定させるかを返す（Editor.feedPending の doc）。
// ahead は、溜めた列の後に読むと分かっているキーである。
// 割り当てが 1 つも無ければ、確定させても展開するキーが無いので、いつも false を返す。
func (r *remapper) settles(s keySettler, ahead []editcmd.Key, timeout bool) bool {
	return len(r.maps) > 0 && len(r.pending) > 0 && s.Settles(slices.Concat(r.typed(), ahead), timeout)
}

// expand は、溜めた列を、続くキーを待つところまで確定させ、確定したキーと、それを p で解釈した結果を返す。
// 操作を実行せずに結果を知りたいとき（ポップアップを閉じるかの判定、キーの一覧の判定）に使う。
//
// mode は、p がコマンドの最初のキーを待つときのモードである。p は、State の代わりに確定したキーを解釈する Parser で、キーの列の途中かを決める。
// p が nil なら、いつも mode で引く。操作がモードを変えても（i、:）、mode のまま引く。
// timeout なら、最初の 1 回は待たずに確定させる。
func (r *remapper) expand(mode mapMode, p *input.Parser, timeout bool) (keys []remapKey, results []editcmd.Result) {
	late := false
	for {
		m, counting := mode, false
		if p != nil {
			if r.settles(p, nil, late) {
				results = append(results, p.Flush()...)
			}
			var first bool
			if first, counting = p.AwaitsCommand(); !first {
				m = mapNone
			}
		}
		next, ok := r.next(m, counting, timeout)
		if !ok {
			return keys, results
		}
		keys = append(keys, next...)
		if p != nil {
			for _, k := range next {
				results = append(results, p.Feed(k.key)...)
			}
		}
		late, timeout = timeout, false
	}
}

// newProbe は、expand に渡す、mode の初期状態の Parser を作る。ノーマルモードとビジュアルモードのほかでは nil を返す。
func (r *remapper) newProbe(mode mapMode) *input.Parser {
	if mode != mapNormal && mode != mapVisual {
		return nil
	}
	p := input.NewParser(r.km)
	p.SetVisual(mode == mapVisual)
	return p
}

// feed は、キーを 1 個受け取り、expand で確定したキーの列を返す。登録の途中なら空を返す。
// 続けて呼ぶと、前の feed で返したキーの続きとして解釈する。始まりは、最初の feed の mode の初期状態で、flush と reset で終わる。
func (r *remapper) feed(mode mapMode, k editcmd.Key) []editcmd.Key {
	if r.probe == nil {
		r.probe = r.newProbe(mode)
	}
	r.push(keyInput{key: k})
	keys, _ := r.expand(mode, r.probe, false)
	return untagKeys(keys)
}

// flush は、feed の後に続くキーが来なかったときの、残りの列を返す。溜めた列は空になる。
func (r *remapper) flush() []editcmd.Key {
	var out []editcmd.Key
	for r.pendingKeys() {
		keys, _ := r.expand(r.mode, r.probe, true)
		out = append(out, untagKeys(keys)...)
	}
	r.probe = nil
	return out
}

// feedTagged は、State が mode の初期状態にあるとして、溜めた列にキー k を足し、expand で確定したキーの列を返す。
// 各キーに、キーマップの展開から入ったかの印（remapKey.mapped）を付ける。
func (r *remapper) feedTagged(mode mapMode, k editcmd.Key) []remapKey {
	r.push(keyInput{key: k})
	keys, _ := r.expand(mode, r.newProbe(mode), false)
	return keys
}

// flushTagged は、State が溜め始めたときのモードの初期状態にあるとして、時間切れで確定するキーの列を、feedTagged と同じ形で返す。
func (r *remapper) flushTagged() []remapKey {
	keys, _ := r.expand(r.mode, r.newProbe(r.mode), true)
	return keys
}
