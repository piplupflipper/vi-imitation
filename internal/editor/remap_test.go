package editor

import (
	"strings"
	"testing"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/internal/editcmd"
	"github.com/piplupflipper/vi-imitation/internal/exthost"
	"github.com/piplupflipper/vi-imitation/internal/input"
)

// 利用者のキーマップの左辺と右辺の <Leader> は、leader に置き換える。
// 同じキーマップでも leader を変えれば、<Leader> を書いた割り当てはすべて新しい leader で始まる。
//
// req: FR-97
func TestRemapperLeader(t *testing.T) {
	keymap := map[string]map[string]string{
		"normal": {"<Leader>w": ":w<CR>", "<leader>x": "dd", "Q": "<Leader>w"},
	}
	cases := []struct {
		leader string
		in     []string
		want   []string
	}{
		{"", []string{"<Space>w", "<Space>x", "Q"}, []string{":w<CR>", "dd", "<Space>w"}},
		{",", []string{",w", ",x", "Q", "<Space>w"}, []string{":w<CR>", "dd", ",w", "<Space>w"}},
		{"<C-k>a", []string{"<C-k>aw", "<C-k>ax", "Q"}, []string{":w<CR>", "dd", "<C-k>aw"}},
	}
	for _, c := range cases {
		leader, err := leaderKeys(c.leader)
		if err != nil {
			t.Fatal(err)
		}
		r, errs := newRemapper(keymap, leader, input.DefaultKeymap(Operations()))
		if len(errs) != 0 {
			t.Fatalf("leader %q: errs = %v", c.leader, errs)
		}
		for i, in := range c.in {
			var out []editcmd.Key
			for _, k := range editcmd.MustParseKeys(in) {
				out = append(out, r.feed(mapNormal, k)...)
			}
			out = append(out, r.flush()...)
			if got := editcmd.KeysString(out); got != c.want[i] {
				t.Errorf("leader %q: %s → %q, want %q", c.leader, in, got, c.want[i])
			}
		}
	}
}

// 設定の leader が読めなければ、誤りを返して既定の <Space> を使う。
//
// req: FR-97
func TestLeaderKeysInvalid(t *testing.T) {
	for _, bad := range []string{"<Leader>", "<Foo>", "q", "1", `"`, "@", ".", "<Esc>", "<CR>"} {
		keys, err := leaderKeys(bad)
		if err == nil || editcmd.KeysString(keys) != "<Space>" {
			t.Errorf("%q: keys = %q, err = %v", bad, editcmd.KeysString(keys), err)
		}
	}
	h := start(t, Config{Leader: "<Foo>"})
	if got := h.message(); !strings.HasPrefix(got, "leader: ") {
		t.Errorf("message = %q", got)
	}
}

// 拡張機能の宣言ファイルの keys の <Leader> も leader に置き換え、leader を変えれば追従する。
//
// req: FR-97
func TestBuildKeymapLeader(t *testing.T) {
	specs := []exthost.Spec{{Manifest: ext.Manifest{ID: "lx", Contributes: ext.Contributes{
		// <Leader>lh は本体の LSP の操作（FR-95）の既定のキーなので、重ならないキーにする。
		Commands: []ext.Contribution{{ID: "lx.hover", Keys: "<Leader>xh"}},
	}}}}
	for _, leader := range []string{"<Space>", ","} {
		km, errs := buildKeymap(specs, editcmd.MustParseKeys(leader))
		if len(errs) != 0 {
			t.Fatalf("errs = %v", errs)
		}
		b, ok := km.Lookup(input.MapNormal, editcmd.MustParseKeys(leader+"xh"))
		if !ok || b.Ref.ID != "lx.hover" || b.Ref.Extension != "lx" {
			t.Errorf("leader %q: %sxh = %+v, %v", leader, leader, b, ok)
		}
	}
}

// 宣言ファイルの contributes.commands の modes に書いたモードでだけ、既定のキーが効く。省けばノーマルモードだけである。
// 書けないモードの名前だけなら、キーを割り当てない。
func TestBuildKeymapModes(t *testing.T) {
	for _, tc := range []struct {
		modes          []ext.Mode
		normal, visual bool
	}{
		{nil, true, false},
		{[]ext.Mode{ext.ModeVisual}, false, true},
		{[]ext.Mode{ext.ModeNormal, ext.ModeVisual}, true, true},
		{[]ext.Mode{ext.ModeInsert}, false, false},
	} {
		specs := []exthost.Spec{{Manifest: ext.Manifest{ID: "x", Contributes: ext.Contributes{
			Commands: []ext.Contribution{{ID: "x.ask", Keys: "<Leader>xk", Modes: tc.modes}},
		}}}}
		km, errs := buildKeymap(specs, editcmd.MustParseKeys("<Space>"))
		if len(errs) != 0 {
			t.Fatalf("%v: errs = %v", tc.modes, errs)
		}
		keys := editcmd.MustParseKeys("<Space>xk")
		_, normal := km.Lookup(input.MapNormal, keys)
		_, visual := km.Lookup(input.MapVisual, keys)
		if normal != tc.normal || visual != tc.visual {
			t.Errorf("%v: normal = %v, visual = %v, want %v, %v", tc.modes, normal, visual, tc.normal, tc.visual)
		}
	}
}

// 設定の leader とキーマップの <Leader> を、起動したエディタで使える。
//
// req: FR-97
func TestUserKeymapLeader(t *testing.T) {
	dir := writeFiles(t, map[string]string{"a.txt": "one\ntwo\nthree\n"})
	h := start(t, Config{
		WorkDir: dir,
		Leader:  ",",
		Keymap:  map[string]map[string]string{"normal": {"<Leader>d": "dd"}},
	}, "a.txt")
	if got := editcmd.KeysString(h.e.leader); got != "," {
		t.Errorf("leader = %q", got)
	}
	h.keys(",d")
	h.settle()
	if got := h.text(); got != "two\nthree" {
		t.Errorf(",d: text = %q", got)
	}
}

// 左辺の表記が違っても置き換えた後のキーの列が同じになる項目は、表記をバイトの順に並べた最初の項目を使い、残りを誤りにする。
// 何度作っても同じ項目が効く（Go の map の順に依らない）。
//
// req: FR-97
func TestRemapperDuplicateLHS(t *testing.T) {
	keymap := map[string]map[string]string{
		"normal": {"<leader>w": "yy", "<Space>w": "x", "<Leader>w": "dd", "<space>w": "p"},
	}
	for range 50 {
		r, errs := newRemapper(keymap, nil, input.DefaultKeymap(Operations()))
		if len(errs) != 3 {
			t.Fatalf("errs = %v", errs)
		}
		for _, err := range errs {
			if !strings.Contains(err.Error(), `と同じキーの列 <Space>w になるので、"<Leader>w" を使う`) {
				t.Errorf("err = %v", err)
			}
		}
		var out []editcmd.Key
		for _, k := range editcmd.MustParseKeys("<Space>w") {
			out = append(out, r.feed(mapNormal, k)...)
		}
		if got := editcmd.KeysString(out); got != "dd" {
			t.Fatalf("<Space>w → %q", got)
		}
	}
}

// 利用者のキーマップの展開。接頭辞を溜め、進めなくなったら確定させる。展開した列は展開し直さない。
//
// req: FR-41
func TestRemapper(t *testing.T) {
	r, errs := newRemapper(map[string]map[string]string{
		"normal": {"ab": "X", "abc": "Y", "Q": "ab", "<Foo>": "x", "<F5>": "dd", "<Insert>": "i"},
		"nomode": {"a": "b"},
	}, nil, input.DefaultKeymap(Operations()))
	if len(errs) != 2 {
		t.Errorf("errs = %v", errs)
	}
	feed := func(keys string) string {
		var out []editcmd.Key
		for _, k := range editcmd.MustParseKeys(keys) {
			out = append(out, r.feed(mapNormal, k)...)
		}
		return editcmd.KeysString(out)
	}
	tests := []struct{ in, want, flushed string }{
		{"abc", "Y", ""},
		{"ab", "", "X"},
		{"abd", "Xd", ""},
		{"ad", "ad", ""},
		{"Q", "ab", ""},
		{"zz", "zz", ""},
		{"a", "", "a"},
		// F キーと Insert は本体の既定の割り当てが無く、利用者のキーマップで使う（#112）。
		{"<F5>", "dd", ""},
		{"<Insert>", "i", ""},
	}
	for _, tt := range tests {
		if got := feed(tt.in); got != tt.want {
			t.Errorf("%s: feed = %q, want %q", tt.in, got, tt.want)
		}
		if got := editcmd.KeysString(r.flush()); got != tt.flushed {
			t.Errorf("%s: flush = %q, want %q", tt.in, got, tt.flushed)
		}
	}
	// モードの無い場面では展開しない。
	if got := r.feed(mapNone, editcmd.Rune('Q')); editcmd.KeysString(got) != "Q" {
		t.Errorf("mapNone: %v", got)
	}
}

// 割り当てが 1 つも無ければ、どのモードでも、打ったキーを溜めずに 1 個ずつそのまま渡し、State が待っている操作も先に確定させない。
func TestRemapperEmpty(t *testing.T) {
	r, errs := newRemapper(map[string]map[string]string{}, nil, input.DefaultKeymap(Operations()))
	if len(errs) != 0 {
		t.Fatalf("errs = %v", errs)
	}
	for _, mode := range []mapMode{mapNone, mapNormal, mapVisual, mapInsert, mapCommandLine} {
		p := input.NewParser(input.DefaultKeymap(Operations()))
		for _, k := range editcmd.MustParseKeys(`3"adwgccgc<C-w>w<Esc>`) {
			r.push(keyInput{key: k})
			if r.settles(p, nil, true) {
				t.Errorf("モード %d の %v: 待っている操作を先に確定させる", mode, k)
			}
			keys, ok := r.next(mode, false, false)
			if !ok || len(keys) != 1 || keys[0] != (remapKey{key: k}) || r.pendingKeys() {
				t.Errorf("モード %d の %v: next = %v, %v、溜めた列 %v", mode, k, keys, ok, r.pending)
			}
			p.Feed(k)
		}
	}
}

// ノーマルモードの登録に進めなくなったら、先頭のキーを渡し、残りは、先頭のキーの列が続く間は展開せずに渡す（#1025、#1027）。
// 列が終わった後のキーと、ほかのモードでは、読み直して展開する。
// <C-w>a は、操作の表に <C-w>a で始まる登録が無ければ 2 個で終わる列なので、続く w を展開する（Vim 9.1 と同じ）。
// 登録（<C-w>ac）があれば、続くキーは列の途中のキーなので、展開しない。
//
// req: FR-41
func TestRemapperCtrlW(t *testing.T) {
	keymap := map[string]string{"<C-w>v": "X", "<C-w>ab": "Y", "<C-w>pb": "Y", "w": "b", "c": "x", "gz": "Z"}
	km := input.DefaultKeymap(Operations())
	if err := km.Bind(input.Binding{
		Keys: editcmd.MustParseKeys("<C-w>pc"), Modes: input.MapNormal, Kind: input.BindAction, Ref: editcmd.Ref{ID: "popup-focus"},
	}); err != nil {
		t.Fatal(err)
	}
	r, errs := newRemapper(map[string]map[string]string{"normal": keymap, "insert": keymap}, nil, km)
	if len(errs) != 0 {
		t.Fatalf("errs = %v", errs)
	}
	for _, tt := range []struct {
		mode              mapMode
		in, want, flushed string
	}{
		{mapNormal, "<C-w>v", "X", ""},
		{mapNormal, "<C-w>w", "<C-w>w", ""},
		{mapNormal, "<C-w>ww", "<C-w>wb", ""},
		{mapNormal, "<C-w><C-w>", "<C-w><C-w>", ""},
		{mapNormal, "<C-w>g", "<C-w>g", ""},
		{mapNormal, "<C-w>aw", "<C-w>ab", ""},
		{mapNormal, "<C-w>pc", "<C-w>pc", ""},
		{mapNormal, "<C-w>pcw", "<C-w>pcb", ""},
		{mapNormal, "<C-w>", "", "<C-w>"},
		{mapNormal, "<C-w>a", "", "<C-w>a"},
		{mapNormal, "gw", "gw", ""},
		{mapNormal, "gww", "gwb", ""},
		{mapInsert, "<C-w>w", "<C-w>b", ""},
	} {
		var out []editcmd.Key
		for _, k := range editcmd.MustParseKeys(tt.in) {
			out = append(out, r.feed(tt.mode, k)...)
		}
		if got := editcmd.KeysString(out); got != tt.want {
			t.Errorf("モード %d の %s: feed = %q, want %q", tt.mode, tt.in, got, tt.want)
		}
		if got := editcmd.KeysString(r.flush()); got != tt.flushed {
			t.Errorf("モード %d の %s: flush = %q, want %q", tt.mode, tt.in, got, tt.flushed)
		}
	}
}
