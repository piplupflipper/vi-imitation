package editor

import (
	"strings"
	"testing"

	"github.com/piplupflipper/vi-imitation/internal/editcmd"
	"github.com/piplupflipper/vi-imitation/internal/input"
)

// LSP と DAP の操作の既定のキー（要件定義 4.11 の 2 つの表）は、leader に従って、提供者へ振り分ける操作として登録する。
// gq はオペレーターで、ノーマルモードとビジュアルモードで使える。
//
// req: FR-95, FR-96
func TestProviderDefaultKeys(t *testing.T) {
	want := map[string]string{
		"<Leader>lh": "hover", "K": "hover",
		"<Leader>ld": "peek.definition", "<Leader>lD": "definition", "<C-]>": "definition",
		"<Leader>li": "peek.implementation", "<Leader>lI": "implementation",
		"<Leader>lt": "peek.typeDefinition", "<Leader>lT": "typeDefinition",
		"<Leader>lr": "references", "<Leader>la": "codeAction",
		"<Leader>ls": "documentSymbols", "<Leader>lS": "workspaceSymbols",
		"<Leader>le": "diagnostic.list", "<Leader>lE": "diagnostic.listAll",
		"<Leader>lj": "diagnostic.next", "<Leader>lk": "diagnostic.prev",
		"<Leader>dc": "debug.continue", "<Leader>dp": "debug.pause", "<Leader>dt": "debug.terminate",
		"<Leader>dr": "debug.restart", "<Leader>db": "breakpoint.toggle", "<Leader>dB": "breakpoint.conditional",
		"<Leader>dX": "breakpoint.clear", "<Leader>dn": "debug.stepOver", "<Leader>di": "debug.stepIn",
		"<Leader>do": "debug.stepOut", "<Leader>dl": "debug.runLast", "<Leader>du": "debug.toggleUI",
		"<Leader>dh": "debug.evaluate", "<Leader>dw": "debug.watch",
	}
	for _, leader := range []string{"<Space>", ","} {
		lk := editcmd.MustParseKeys(leader)
		km, errs := input.DefaultKeymapLeader(Operations(), lk)
		if len(errs) != 0 {
			t.Fatalf("leader %s: %v", leader, errs)
		}
		for keys, id := range want {
			ks, err := editcmd.ParseKeysLeader(keys, lk)
			if err != nil {
				t.Fatal(err)
			}
			b, ok := km.Lookup(input.MapNormal, ks)
			if !ok || b.Kind != input.BindAction || b.Ref != (editcmd.Ref{ID: id, Extension: input.ProviderExtension}) {
				t.Errorf("leader %s, %s: got %+v, %v, want %s", leader, keys, b, ok, id)
			}
		}
		// <Leader>ln は、提供者を呼ばずに、コマンドラインに :rename と現在の名前を入れて止まる（#659、#726）。
		ks, err := editcmd.ParseKeysLeader("<Leader>ln", lk)
		if err != nil {
			t.Fatal(err)
		}
		b, ok := km.Lookup(input.MapNormal, ks)
		if !ok || b.Kind != input.BindAction || b.Ref != (editcmd.Ref{ID: "rename <identifier>", Extension: editcmd.CommandLineExtension}) ||
			b.NextMode != editcmd.ModeCommandLine || b.Description == "" {
			t.Errorf("leader %s, <Leader>ln: got %+v, %v", leader, b, ok)
		}
		if _, ok := km.Lookup(input.MapVisual, ks); ok {
			t.Errorf("leader %s, <Leader>ln is bound in visual mode", leader)
		}
		for _, mode := range []input.MapMode{input.MapNormal, input.MapVisual} {
			b, ok := km.Lookup(mode, editcmd.MustParseKeys("gq"))
			if !ok || b.Kind != input.BindOperator || b.Ref != (editcmd.Ref{ID: "format", Extension: input.ProviderExtension}) {
				t.Errorf("gq (mode %b): got %+v, %v", mode, b, ok)
			}
		}
		// 式の評価とウォッチ式への追加は、ビジュアルモードでは選んだ範囲を取るオペレーターである。
		for keys, id := range map[string]string{"<Leader>dh": "debug.evaluate", "<Leader>dw": "debug.watch"} {
			ks, err := editcmd.ParseKeysLeader(keys, lk)
			if err != nil {
				t.Fatal(err)
			}
			b, ok := km.Lookup(input.MapVisual, ks)
			if !ok || b.Kind != input.BindOperator || b.Ref != (editcmd.Ref{ID: id, Extension: input.ProviderExtension}) {
				t.Errorf("leader %s, %s (visual): got %+v, %v", leader, keys, b, ok)
			}
		}
	}
	// <Space> は既定の leader なので、DefaultKeymap でも同じに引ける。
	if b, ok := input.DefaultKeymap(Operations()).Lookup(input.MapNormal, editcmd.MustParseKeys("<Space>dc")); !ok || b.Ref.ID != "debug.continue" {
		t.Errorf("DefaultKeymap <Space>dc = %+v, %v", b, ok)
	}
	// 本体の操作と接頭辞を共有する leader でも、本体の操作は残る。
	km, errs := input.DefaultKeymapLeader(Operations(), editcmd.MustParseKeys("g"))
	if len(errs) != 0 {
		t.Errorf("leader g: %v", errs)
	}
	if b, ok := km.Lookup(input.MapNormal, editcmd.MustParseKeys("gg")); !ok || !b.Ref.Builtin() {
		t.Errorf("leader g: gg = %+v, %v", b, ok)
	}
}

// 本体の操作の表の <Leader>a（select-all）は、leader に従って、ノーマルモードとビジュアルモードの本体の操作として登録する。
// 利用者の leader で先に登録した本体のキーと同じ列になれば（leader が s なら sa と sdb）、登録せずに誤りを返し、先のキーを残す。
//
// req: FR-130
func TestLeaderSelectAll(t *testing.T) {
	for _, leader := range []string{"<Space>", ",", "g", "<C-x>"} {
		lk := editcmd.MustParseKeys(leader)
		km, errs := input.DefaultKeymapLeader(Operations(), lk)
		if len(errs) != 0 {
			t.Fatalf("leader %s: %v", leader, errs)
		}
		keys, err := editcmd.ParseKeysLeader("<Leader>a", lk)
		if err != nil {
			t.Fatal(err)
		}
		for _, mode := range []input.MapMode{input.MapNormal, input.MapVisual} {
			b, ok := km.Lookup(mode, keys)
			if !ok || b.Kind != input.BindAction || b.Ref != (editcmd.Ref{ID: "select-all"}) || b.Modes != input.MapNormal|input.MapVisual {
				t.Errorf("leader %s, %s: <Leader>a = %+v, %v", leader, input.ModeName(mode), b, ok)
			}
		}
	}
	for _, mode := range []input.MapMode{input.MapNormal, input.MapVisual} {
		if b, ok := input.DefaultKeymap(Operations()).Lookup(mode, editcmd.MustParseKeys("<Space>a")); !ok || b.Ref.ID != "select-all" {
			t.Errorf("DefaultKeymap %s <Space>a = %+v, %v", input.ModeName(mode), b, ok)
		}
	}
	km, errs := input.DefaultKeymapLeader(Operations(), editcmd.MustParseKeys("s"))
	// <Leader>db（ブレークポイントの切り替え）も、sdb（最も近い囲みを消す。FR-485）と同じ列になる。
	if len(errs) != 2 || !strings.Contains(errs[0].Error(), "select-all") || !strings.Contains(errs[1].Error(), "breakpoint.toggle") {
		t.Errorf("leader s: errs = %v", errs)
	}
	if b, ok := km.Lookup(input.MapNormal, editcmd.MustParseKeys("sa")); !ok || b.Ref.ID != "surround-add" {
		t.Errorf("leader s: sa = %+v, %v", b, ok)
	}
}
