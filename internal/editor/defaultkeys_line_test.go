package editor

import (
	"slices"
	"strings"
	"testing"

	"github.com/piplupflipper/vi-imitation/internal/editcmd"
	"github.com/piplupflipper/vi-imitation/internal/input"
)

// lineLabels は、行を対象にするキーの登録 bs を「キー: 説明」の並びにする。
func lineLabels(bs []input.Binding) []string {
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
	active, overridden := input.DefaultKeymap(Operations()).LineBindings()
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
		if b.Modes != input.MapNormal || b.Kind != input.BindOperator {
			t.Errorf("%s: modes %04b, kind %v", editcmd.KeysString(b.Keys), b.Modes, b.Kind)
		}
	}
	// ノーマルモードのオペレーターには、どれも行を対象にするときの説明文を書く。
	for _, b := range input.DefaultKeymap(Operations()).Bindings() {
		if b.Kind == input.BindOperator && b.Modes&input.MapNormal != 0 && b.LineDescription == "" {
			t.Errorf("%s (%s) has no LineDescription", editcmd.KeysString(b.Keys), b.Ref.ID)
		}
	}
}

// 拡張機能のオペレーターと、設定の keymap で操作の ID を割り当てたオペレーターも重ねられる。設定が上書きした既定のキーは overridden に入る。
//
// req: FR-456
func TestLineBindingsUserAndExtension(t *testing.T) {
	km := input.DefaultKeymap(Operations())
	for _, b := range []input.Binding{
		{Kind: input.BindOperator, Keys: editcmd.MustParseKeys("ys"), Ref: editcmd.Ref{ID: "x.wrap", Extension: "x"}, Description: "包む"},
		{Kind: input.BindOperator, Keys: editcmd.MustParseKeys("gz"), Ref: editcmd.Ref{ID: "x.zap", Extension: "x"}},
		// yy の後にさらに長い登録（y の後の yz）を待つときも、次のキーか時間切れで行を対象にするので、yy は残る。
		{Kind: input.BindTextObject, Keys: editcmd.MustParseKeys("yz"), Ref: editcmd.Ref{ID: "x.obj", Extension: "x"}},
	} {
		if err := km.Bind(b); err != nil {
			t.Fatal(err)
		}
	}
	for keys, id := range map[string]string{"X": "delete", "c": "undo", "dd": "redo"} {
		b, err := input.UserBinding(Operations(), input.MapNormal, editcmd.MustParseKeys(keys), id)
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
}

// overrideAll は、既定のキーマップに、設定の keymap の normal の割り当て（キーから操作の ID）を登録したものを返す。
func overrideAll(t *testing.T, actions map[string]string) *input.Keymap {
	t.Helper()
	km := input.DefaultKeymap(Operations())
	for keys, id := range actions {
		b, err := input.UserBinding(Operations(), input.MapNormal, editcmd.MustParseKeys(keys), id)
		if err != nil {
			t.Fatal(err)
		}
		if err := km.Override(b); err != nil {
			t.Fatal(err)
		}
	}
	return km
}

// 設定が同じキーに同じ操作を割り当て直したら、効くのは設定の登録なので、本体の重ねた列は overridden に入れる。
// 別のキーに同じ操作を割り当てただけなら、本体の重ねた列は効いたままである。
//
// req: FR-456
func TestLineBindingsSameAction(t *testing.T) {
	origins := func(bs []input.Binding) map[string]string {
		out := map[string]string{}
		for _, b := range bs {
			from := "本体"
			if b.User {
				from = "設定"
			}
			out[editcmd.KeysString(b.Keys)] += from
			if !b.Line {
				t.Errorf("%s: Line is not set", editcmd.KeysString(b.Keys))
			}
		}
		return out
	}
	active, overridden := overrideAll(t, map[string]string{"d": "delete", "gq": "format"}).LineBindings()
	act, over := origins(active), origins(overridden)
	for _, k := range []string{"dd", "gqq", "gqgq"} {
		if act[k] != "設定" || over[k] != "本体" {
			t.Errorf("same key: %s active %q, overridden %q", k, act[k], over[k])
		}
	}
	if act["yy"] != "本体" || len(over) != 3 {
		t.Errorf("same key: yy %q, overridden %v", act["yy"], over)
	}
	active, overridden = overrideAll(t, map[string]string{"X": "delete"}).LineBindings()
	if act = origins(active); act["dd"] != "本体" || act["XX"] != "設定" || len(overridden) != 0 {
		t.Errorf("another key: active %v, overridden %q", act, lineLabels(overridden))
	}
}

// オペレーターとモーションかテキストオブジェクトを組み合わせた列を、2 つの登録に分ける。
//
// req: FR-456
func TestSplitOperator(t *testing.T) {
	km := input.DefaultKeymap(Operations())
	for keys, want := range map[string][2]string{
		"ciw": {"c", "iw"}, "d$": {"d", "$"}, "dgg": {"d", "gg"}, "gUiw": {"gU", "iw"}, "yap": {"y", "ap"}, "gqip": {"gq", "ip"}, "gcgc": {"gc", "gc"},
		"df": {"d", "f"}, "dfx": {"d", "f"}, "saiw": {"sa", "iw"}, `saiw"`: {"sa", "iw"}, `saf,"`: {"sa", "f"},
		// 対象でない列（登録のあるキー、重ね押し、取らない文字の余り、オペレーターだけ、回数）。
		"x": {}, "dd": {}, "dwx": {}, "ciwx": {}, "d": {}, "gu": {}, "d2w": {}, "viw": {}, "zz": {}, "dx": {},
	} {
		s, ok := km.SplitOperator(editcmd.MustParseKeys(keys))
		got := [2]string{editcmd.KeysString(s.Operator.Keys), editcmd.KeysString(s.Target.Keys)}
		if got != want || ok != (want[1] != "") || s.Overridden {
			t.Errorf("SplitOperator(%s) = %q, %v, overridden %v, want %q", keys, got, ok, s.Overridden, want)
		}
	}
}

// 設定が上書きした既定のキーとして読んだ列は、Overridden にする。同じ操作を割り当て直したときは、効いている設定の登録で読む。
//
// req: FR-456
func TestSplitOperatorOverridden(t *testing.T) {
	for _, tt := range []struct {
		keys, id         string
		user, overridden bool
	}{
		{"c", "undo", false, true},
		{"ci", "undo", false, true},
		{"ciw", "undo", false, true},
		{"c", "change", true, false},
		{"X", "change", false, false},
	} {
		s, ok := overrideAll(t, map[string]string{tt.keys: tt.id}).SplitOperator(editcmd.MustParseKeys("ciw"))
		if !ok || s.Operator.Ref.ID != "change" || s.Target.Ref.ID != "inner-word" || s.Operator.User != tt.user || s.Overridden != tt.overridden {
			t.Errorf("%s = %s: SplitOperator(ciw) = %+v, %v", tt.keys, tt.id, s, ok)
		}
	}
}
