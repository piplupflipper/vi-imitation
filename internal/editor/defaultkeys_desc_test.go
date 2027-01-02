package editor

import (
	"strings"
	"testing"

	"github.com/piplupflipper/vi-imitation/internal/editcmd"
	"github.com/piplupflipper/vi-imitation/internal/input"
)

// 本体の既定のキーは、どれもキーの一覧に出す説明文を持つ（PR #189 と PR #209 の未確認事項の sa、sd、sr、<、>、LSP と DAP の操作を含む）。
// <leader>l? と <leader>d? は、leader で始まる接頭辞のキーの一覧の操作として登録する。
//
// req: FR-90
func TestDescriptions(t *testing.T) {
	for _, b := range input.DefaultKeymap(Operations()).Bindings() {
		if b.Description == "" {
			t.Errorf("%s (%s) has no description", editcmd.KeysString(b.Keys), b.Ref.ID)
		}
	}
	// 同じ操作（delete）でも、ビジュアルモードだけの別名の x は、キーの行に書いた説明文を出す。
	def := input.DefaultKeymap(Operations())
	for keys, want := range map[string]string{"d": "消す", "x": "選択を消す"} {
		if b, ok := def.Lookup(input.MapVisual, editcmd.MustParseKeys(keys)); !ok || b.Ref.ID != "delete" || b.Description != want {
			t.Errorf("ビジュアルモードの %s = %+v, %v, want 説明文 %q", keys, b, ok, want)
		}
	}
	for _, k := range input.ParserKeys() {
		if k.Description == "" || k.Modes == 0 {
			t.Errorf("parser key %s: %+v", k.Keys, k)
		}
	}

	km, errs := input.DefaultKeymapLeader(Operations(), editcmd.MustParseKeys(","))
	if len(errs) > 0 {
		t.Fatal(errs)
	}
	for keys, want := range map[string][2]string{",l?": {input.KeyGroupLSP, ",l"}, ",d?": {input.KeyGroupDAP, ",d"}} {
		b, ok := km.Lookup(input.MapNormal, editcmd.MustParseKeys(keys))
		if !ok || !b.Ref.Provider() {
			t.Errorf("Lookup(%s) = %+v, %v", keys, b, ok)
			continue
		}
		g, prefix, ok := input.ParseKeyListID(b.Ref.ID)
		if !ok || g != want[0] || editcmd.KeysString(prefix) != want[1] || input.ProviderGroup(b.Ref.ID) != want[0] {
			t.Errorf("ParseKeyListID(%q) = %q, %q, %v", b.Ref.ID, g, editcmd.KeysString(prefix), ok)
		}
	}
	for id, want := range map[string]string{"hover": input.KeyGroupLSP, "diagnostic.next": input.KeyGroupLSP, "format": input.KeyGroupLSP, "debug.stepIn": input.KeyGroupDAP, "breakpoint.toggle": input.KeyGroupDAP, "nope": ""} {
		if got := input.ProviderGroup(id); got != want {
			t.Errorf("ProviderGroup(%q) = %q, want %q", id, got, want)
		}
	}
	for _, id := range input.ProviderOperations() {
		if strings.HasPrefix(id, input.KeyListPrefix) {
			t.Errorf("ProviderOperations has the key list %s", id)
		}
	}
}
