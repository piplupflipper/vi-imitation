package input

import (
	"testing"

	"github.com/piplupflipper/vi-imitation/internal/editcmd"
)

// Bindings は登録の写しを返し、返した値を変えても Keymap は変わらない。
func TestBindingsCopy(t *testing.T) {
	km := NewKeymap()
	if err := km.Bind(Binding{Kind: BindAction, Keys: editcmd.MustParseKeys("ab"), Ref: editcmd.Ref{ID: "x"}, Description: "d"}); err != nil {
		t.Fatal(err)
	}
	bs := km.Bindings()
	bs[0].Keys[0] = editcmd.Rune('z')
	if _, ok := km.Lookup(MapNormal, editcmd.MustParseKeys("ab")); !ok {
		t.Error("changing Bindings changed the keymap")
	}
	if bs[0].Description != "d" {
		t.Errorf("Description = %q", bs[0].Description)
	}
}

// 設定の leader として受け付けるキーで始まる列は、どのモードでも操作の表に登録でき（先に読むキーの表を共有する）、
// 先に読むキーで始まる leader は誤りになる。本体の既定の表と拡張機能の <Leader> のキーが、leader の値で登録できなくならない。
//
// req: FR-97
func TestLeaderNotReserved(t *testing.T) {
	ref := editcmd.Ref{ID: "x.op", Extension: "x"}
	for r := rune(0x21); r < 0x7f; r++ {
		k := editcmd.Rune(r)
		_, leaderErr := editcmd.ParseLeader(editcmd.KeysString([]editcmd.Key{k}))
		reserved := reservedFirstKey(k, MapNormal|MapVisual|MapOperatorPending)
		if reserved != (leaderErr != nil) {
			t.Errorf("%q: 先に読むキー = %v, ParseLeader の誤り = %v", r, reserved, leaderErr)
		}
		if leaderErr != nil {
			continue
		}
		keys, err := editcmd.ParseKeysLeader("<Leader>zz", []editcmd.Key{k})
		if err != nil {
			t.Fatal(err)
		}
		km := NewKeymap()
		if err := km.Bind(Binding{Kind: BindMotion, Keys: keys, Ref: ref}); err != nil {
			t.Errorf("leader %q: %v", r, err)
		}
	}
}

// インサートモードで操作の表を引くのは、修飾キーの付かない文字、<CR>、<Tab>、<Esc> のほかのキーである。
//
// req: FR-127
func TestInsertTableKey(t *testing.T) {
	for keys, want := range map[string]bool{
		"a": false, "<CR>": false, "<Tab>": false, "<Esc>": false, "<C-a>": true, "<S-Tab>": true, "<BS>": true, "<Left>": true, "<F1>": true,
	} {
		if got := InsertTableKey(editcmd.MustParseKeys(keys)[0]); got != want {
			t.Errorf("InsertTableKey(%s) = %v, want %v", keys, got, want)
		}
	}
}
