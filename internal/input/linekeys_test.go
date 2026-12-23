package input

import (
	"slices"
	"strings"
	"testing"

	"github.com/piplupflipper/vi-imitation/internal/editcmd"
)

// lineLabels は、行を対象にするキーの登録 bs を「キー: 説明」の並びにする。
func lineLabels(bs []Binding) []string {
	out := make([]string, 0, len(bs))
	for _, b := range bs {
		out = append(out, editcmd.KeysString(b.Keys)+": "+b.Description)
	}
	return out
}

// 本体のオペレーターを重ねて行を対象にするキーは、オペレーターの登録から作る。gcc（comment-line の登録）、gcgc（テキストオブジェクト）、
// saa（続く文字がテキストオブジェクトとして読まれる）、>> と <<（ノーマルモードではオペレーターでない）は含めない。
//
// req: FR-456
func TestLineBindings(t *testing.T) {
	active, overridden := DefaultKeymap().LineBindings()
	want := []string{
		"dd: 行を消す", "cc: 行を消して入力する", "yy: 行をヤンクする",
		"g~~: 行の大文字と小文字を入れ替える", "g~g~: 行の大文字と小文字を入れ替える",
		"guu: 行を小文字にする", "gugu: 行を小文字にする",
		"gUU: 行を大文字にする", "gUgU: 行を大文字にする",
		"sasa: 行を、続けて打つ {文字} で囲む",
		"gqq: 行を整形する（LSP）", "gqgq: 行を整形する（LSP）",
	}
	if got := lineLabels(active); !slices.Equal(got, want) {
		t.Errorf("active = %q\nwant %q", got, want)
	}
	if len(overridden) != 0 {
		t.Errorf("overridden = %q", lineLabels(overridden))
	}
	for _, b := range active {
		if b.Modes != MapNormal || b.Kind != BindOperator {
			t.Errorf("%s: modes %04b, kind %v", editcmd.KeysString(b.Keys), b.Modes, b.Kind)
		}
	}
	// ノーマルモードのオペレーターには、どれも行を対象にするときの説明文を書く。
	for _, b := range DefaultKeymap().Bindings() {
		if b.Kind == BindOperator && b.Modes&MapNormal != 0 && b.LineDescription == "" {
			t.Errorf("%s (%s) has no LineDescription", editcmd.KeysString(b.Keys), b.Ref.ID)
		}
	}
}

// 拡張機能のオペレーターと、設定の keymap で操作の ID を割り当てたオペレーターも重ねられる。設定が上書きした既定のキーは overridden に入る。
//
// req: FR-456
func TestLineBindingsUserAndExtension(t *testing.T) {
	km := DefaultKeymap()
	for _, b := range []Binding{
		{Kind: BindOperator, Keys: editcmd.MustParseKeys("ys"), Ref: editcmd.Ref{ID: "x.wrap", Extension: "x"}, Description: "包む"},
		{Kind: BindOperator, Keys: editcmd.MustParseKeys("gz"), Ref: editcmd.Ref{ID: "x.zap", Extension: "x"}},
		// yy の後にさらに長い登録（y の後の yz）を待つときも、次のキーか時間切れで行を対象にするので、yy は残る。
		{Kind: BindTextObject, Keys: editcmd.MustParseKeys("yz"), Ref: editcmd.Ref{ID: "x.obj", Extension: "x"}},
	} {
		if err := km.Bind(b); err != nil {
			t.Fatal(err)
		}
	}
	for keys, id := range map[string]string{"X": "delete", "c": "undo", "dd": "redo"} {
		b, err := UserBinding(MapNormal, editcmd.MustParseKeys(keys), id)
		if err != nil {
			t.Fatal(err)
		}
		if err := km.Override(b); err != nil {
			t.Fatal(err)
		}
	}
	active, overridden := km.LineBindings()
	got := lineLabels(active)
	for _, want := range []string{"yy: 行をヤンクする", "yss: 包む（行が対象）", "ysys: 包む（行が対象）", "gzz: x.zap（行が対象）", "XX: 行を消す"} {
		if !slices.Contains(got, want) {
			t.Errorf("active lacks %q: %q", want, got)
		}
	}
	for _, s := range got {
		if strings.HasPrefix(s, "cc:") || strings.HasPrefix(s, "dd:") {
			t.Errorf("active has the overridden %q", s)
		}
	}
	if got, want := lineLabels(overridden), []string{"dd: 行を消す", "cc: 行を消して入力する"}; !slices.Equal(got, want) {
		t.Errorf("overridden = %q, want %q", got, want)
	}
	for _, b := range active {
		if want := editcmd.KeysString(b.Keys) == "XX"; b.User != want {
			t.Errorf("%s: User = %v", editcmd.KeysString(b.Keys), b.User)
		}
	}
	// 上書きした c でも、既定のキーとして ciw を読む。
	if b, ok := km.OperatorTarget(editcmd.MustParseKeys("ciw")); !ok || b.Ref.ID != "inner-word" {
		t.Errorf("OperatorTarget(ciw) = %+v, %v", b, ok)
	}
}

// オペレーターとモーションかテキストオブジェクトを組み合わせた列から、対象の登録を引く。
//
// req: FR-456
func TestOperatorTarget(t *testing.T) {
	km := DefaultKeymap()
	for keys, want := range map[string]string{
		"ciw": "iw", "d$": "$", "dgg": "gg", "gUiw": "iw", "yap": "ap", "gqip": "ip", "gcgc": "gc",
		"df": "f", "dfx": "f", "saiw": "iw", `saiw"`: "iw", `saf,"`: "f",
		// 対象でない列（登録のあるキー、重ね押し、取らない文字の余り、オペレーターだけ、回数）。
		"x": "", "dd": "", "dwx": "", "ciwx": "", "d": "", "gu": "", "d2w": "", "viw": "", "zz": "", "dx": "",
	} {
		b, ok := km.OperatorTarget(editcmd.MustParseKeys(keys))
		if got := editcmd.KeysString(b.Keys); got != want || ok != (want != "") {
			t.Errorf("OperatorTarget(%s) = %q, %v, want %q", keys, got, ok, want)
		}
	}
}
