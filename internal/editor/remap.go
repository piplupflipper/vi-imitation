package editor

import (
	"fmt"
	"slices"
	"sort"

	"github.com/piplupflipper/vi-imitation/internal/editcmd"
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
// 登録の接頭辞を受け取っている間はキーを溜め、続くキーで登録に進めなくなった時点か、時間切れ（flush）で確定させる。
// マクロには展開した後のキーが記録される。再生は Parser へ直接渡すので、展開の層を通らなくても同じ結果になる。
type remapper struct {
	maps    map[mapMode][]mapping
	pending []editcmd.Key
	mode    mapMode
}

// newRemapper は、設定のキーマップから remapper を作る。表記の誤りのある項目は捨て、誤りを返す。
// キーマップは本体が持つので、拡張機能の起動を待たずに効く（FR-41）。
//
// 左辺と右辺の <Leader> は leader に置き換える（FR-97。editcmd.ParseKeysLeader）。leader が空なら editcmd.DefaultLeader を使う。
//
// 左辺の表記が違っても、置き換えた後のキーの列が同じになる項目（"<Leader>w"、"<leader>w"、"<Space>w"）は、
// 左辺の表記をバイトの順に並べて最初の項目を使い、残りを誤りとして返す。Go の map の順に依らず、起動ごとに同じ項目が効く。
//
// req: FR-41, FR-97
func newRemapper(cfg map[string]map[string]string, leader []editcmd.Key) (*remapper, []error) {
	r := &remapper{maps: map[mapMode][]mapping{}}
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
	return r.mode == mapNormal && len(r.pending) > 0 && r.pending[0] == ctrlW
}

// reset は、溜めたキーを捨てる。
func (r *remapper) reset() { r.pending = nil }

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

// feed は、キーを 1 個受け取り、command.State へ渡すキーの列を返す。登録の途中なら空を返す。
func (r *remapper) feed(mode mapMode, k editcmd.Key) []editcmd.Key {
	return untagKeys(r.feedTagged(mode, k))
}

// flush は、溜めた列を確定させる（時間切れ、または続くキーで登録に進めなくなったとき）。
func (r *remapper) flush() []editcmd.Key {
	return untagKeys(r.flushTagged())
}

// feedTagged は、feed と同じく、キーを 1 個受け取り、command.State へ渡すキーの列を返す。
// 各キーに、キーマップの展開から入ったかの印（remapKey.mapped）を付ける。
func (r *remapper) feedTagged(mode mapMode, k editcmd.Key) []remapKey {
	var out []remapKey
	if len(r.pending) > 0 && mode != r.mode {
		out = r.flushTagged()
	}
	typed := remapKey{key: k}
	if mode == mapNone || len(r.maps[mode]) == 0 {
		return append(out, typed)
	}
	r.mode = mode
	seq := append(slices.Clone(r.pending), k)
	exact, longer := r.lookup(mode, seq)
	switch {
	case longer:
		r.pending = seq
		return out
	case exact != nil:
		r.pending = nil
		return append(out, tagKeys(exact.rhs, true)...)
	case len(r.pending) == 0:
		return append(out, typed)
	}
	// 溜めた列は登録の接頭辞だったが、k で進めなくなった。k を加えた列を確定させる。
	r.pending = seq
	return append(out, r.flushTagged()...)
}

// flushTagged は、flush と同じく溜めた列を確定させ、各キーに印（remapKey.mapped）を付けて返す。
// 溜めた列の最も長い接頭辞が登録と一致すれば展開し、残りを読み直す。一致しなければ先頭の 1 個をそのまま渡し、残りを読み直す。
//
// ノーマルモードの <C-w> をそのまま渡すときは、続く 1 個も読み直さずにそのまま渡す。<C-w> は本体の操作（<C-w>w など）の
// 接頭辞なので、続くキーは State の列の途中のキーで、展開の対象ではない（Editor.mapMode）。読み直すと、<C-w>v だけを割り当てたときに、
// <C-w><C-w> の 2 個目が <C-w>v の接頭辞として溜まり、w の割り当てがあれば <C-w>w の w が展開される（#1025）。
func (r *remapper) flushTagged() []remapKey {
	p := r.pending
	r.pending = nil
	if len(p) == 0 {
		return nil
	}
	n := 1
	if r.mode == mapNormal && p[0] == ctrlW {
		n = min(2, len(p))
	}
	out, rest := tagKeys(p[:n], false), p[n:]
	for i := len(p); i > 0; i-- {
		if m, _ := r.lookup(r.mode, p[:i]); m != nil {
			out, rest = tagKeys(m.rhs, true), p[i:]
			break
		}
	}
	for _, k := range rest {
		out = append(out, r.feedTagged(r.mode, k)...)
	}
	return out
}
