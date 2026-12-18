package editor

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/internal/exthost"
)

// bpCallerSpec は、fake.bp で breakpoint/edit を送る拡張機能 bpcaller の定義を返す（fakeMain のハンドラーを使う）。
func bpCallerSpec(t *testing.T) exthost.Spec {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	m := ext.Manifest{
		ID: "bpcaller", Command: exe, Args: []string{fakeExtFlag, fakeMain},
		Activation:  []ext.Activation{{On: ext.ActivationCommand, ID: "fake.bp"}},
		Contributes: ext.Contributes{Commands: []ext.Contribution{{ID: "fake.bp"}}},
	}
	if _, err := ext.ValidateManifests([]ext.Manifest{m}); err != nil {
		t.Fatal(err)
	}
	return exthost.Spec{Manifest: m, Dir: t.TempDir()}
}

// bpEdit は、bpcaller に p で breakpoint/edit を送らせ、その結果のメッセージ（"bp ok=..."）が届くまで待って返す。
func (h *harness) bpEdit(p ext.BreakpointEditParams) string {
	h.t.Helper()
	b, err := json.Marshal(p)
	if err != nil {
		h.t.Fatal(err)
	}
	h.e.do(func() { h.e.msgHistory = nil })
	h.keys(":fake.bp " + string(b) + "<CR>")
	var got string
	h.eventually("bp の結果", func() bool {
		for _, m := range h.e.msgHistory {
			if strings.HasPrefix(m.Text, "bp ok=") {
				got = m.Text
				return true
			}
		}
		return false
	})
	return got
}

// applied は、直前の bpEdit の間に、提供者 dapx が受け取った breakpoint/apply の params の JSON を返す。受け取っていなければ空。
func (h *harness) applied() string {
	var got string
	h.e.do(func() {
		for _, m := range h.e.msgHistory {
			if s, ok := strings.CutPrefix(m.Text, "dapx apply "); ok {
				got = s
			}
		}
	})
	return got
}

// 拡張機能の breakpoint/edit は、パスを整え、足すファイルと行を確かめてから、breakpoint.toggle の提供者へ breakpoint/apply で中継し、
// 提供者の結果を返す。行数は、本体で開いているファイルならバッファ（保存していない編集を含む）で、開いていなければファイルで数える。
// 確かめに通らなければ、提供者へ送らずに OK が false の結果と理由を返す。消すものは、ファイルが無くても受け付ける。
//
// req: FR-443
func TestBreakpointEditRequest(t *testing.T) {
	dir := writeFiles(t, map[string]string{"a.go": "x\ny\nz\n", "b.go": "1\n2", "empty.go": "", "sub/c.go": "c\n"})
	specs := append([]exthost.Spec{bpCallerSpec(t)}, providerSpecs(t)...)
	h := start(t, Config{WorkDir: dir, Extensions: specs}, "a.go")
	path := func(name string) string { return filepath.Join(dir, name) }
	loc := func(name string, line int) ext.BreakpointLocation {
		return ext.BreakpointLocation{Path: path(name), Line: line}
	}

	// 開いていないファイル b.go の最後の行（改行で終わらない）と、開いている a.go。パスは整えて送り、条件の前後の空白は除く。
	got := h.bpEdit(ext.BreakpointEditParams{
		Add: []ext.BreakpointLocation{
			{Path: dir + "/./b.go", Line: 2, Condition: " n > 1 "},
			loc("a.go", 3),
		},
		Remove: []ext.BreakpointLocation{{Path: dir + "/sub/../a.go", Line: 1, Condition: "ignored"}},
	})
	if got != "bp ok=true reason= err=<nil>" {
		t.Errorf("result = %q", got)
	}
	want := fmt.Sprintf(`{"add":[{"path":%q,"line":2,"condition":"n \u003e 1"},{"path":%q,"line":3}],"remove":[{"path":%q,"line":1}]}`,
		path("b.go"), path("a.go"), path("a.go"))
	if a := h.applied(); a != want {
		t.Errorf("breakpoint/apply = %s, want %s", a, want)
	}

	// 足す行がファイルの行数を超える、ファイルが無い、通常のファイルでない、なら提供者へ送らずに断る。空のファイルは 1 行である。
	for _, c := range []struct {
		p    ext.BreakpointEditParams
		want string
	}{
		{ext.BreakpointEditParams{Add: []ext.BreakpointLocation{loc("b.go", 3)}}, "行 3 がファイルの行数（2 行）を超える"},
		{ext.BreakpointEditParams{Add: []ext.BreakpointLocation{loc("a.go", 4)}}, "行 4 がファイルの行数（3 行）を超える"},
		{ext.BreakpointEditParams{Add: []ext.BreakpointLocation{loc("empty.go", 2)}}, "行 2 がファイルの行数（1 行）を超える"},
		{ext.BreakpointEditParams{Add: []ext.BreakpointLocation{loc("none.go", 1)}}, "ファイルが無い"},
		{ext.BreakpointEditParams{Add: []ext.BreakpointLocation{loc("sub", 1)}}, "通常のファイルでない"},
		// 1 つでも誤りがあれば、ほかの要素も送らない。
		{ext.BreakpointEditParams{Add: []ext.BreakpointLocation{loc("b.go", 1), loc("none.go", 1)}}, "add[1]: ファイルが無い"},
	} {
		got := h.bpEdit(c.p)
		if !strings.HasPrefix(got, "bp ok=false reason=") || !strings.Contains(got, c.want) {
			t.Errorf("%+v: result = %q, want ok false with %q", c.p, got, c.want)
		}
		if a := h.applied(); a != "" {
			t.Errorf("%+v: breakpoint/apply was sent: %s", c.p, a)
		}
	}
	if got := h.bpEdit(ext.BreakpointEditParams{Add: []ext.BreakpointLocation{loc("empty.go", 1)}}); got != "bp ok=true reason= err=<nil>" {
		t.Errorf("line 1 of an empty file: %q", got)
	}

	// 開いているファイルは、保存していない編集を含むバッファの行数で数える（a.go に 2 行足して 5 行にする）。
	h.keys("Gop<Esc>oq<Esc>")
	h.settle()
	if got := h.bpEdit(ext.BreakpointEditParams{Add: []ext.BreakpointLocation{loc("a.go", 5)}}); got != "bp ok=true reason= err=<nil>" {
		t.Errorf("line 5 of the edited buffer: %q", got)
	}

	// 消すものは、ファイルが無くても、行数を超えても提供者へ送る。
	if got := h.bpEdit(ext.BreakpointEditParams{Remove: []ext.BreakpointLocation{loc("none.go", 99)}}); got != "bp ok=true reason= err=<nil>" {
		t.Errorf("remove from a missing file: %q", got)
	}
	if a := h.applied(); !strings.Contains(a, `"remove":[{"path":`) {
		t.Errorf("breakpoint/apply for remove = %q", a)
	}

	// 提供者が失敗を返したら、その理由を返す。何も無いリクエストは、送らずに成功する。
	if err := os.WriteFile(path("reject.go"), []byte("r\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := h.bpEdit(ext.BreakpointEditParams{Add: []ext.BreakpointLocation{loc("reject.go", 1)}}); got != "bp ok=false reason=拡張機能 dapx: rejected err=<nil>" {
		t.Errorf("rejected by the provider: %q", got)
	}
	if got := h.bpEdit(ext.BreakpointEditParams{}); got != "bp ok=true reason= err=<nil>" || h.applied() != "" {
		t.Errorf("empty request: %q, applied %q", got, h.applied())
	}
}

// breakpoint.toggle の提供者が無ければ、OK が false の結果と、提供者が無いことを返す。
//
// req: FR-443
func TestBreakpointEditNoProvider(t *testing.T) {
	dir := writeFiles(t, map[string]string{"a.go": "x\n"})
	h := start(t, Config{WorkDir: dir, Extensions: []exthost.Spec{bpCallerSpec(t)}}, "a.go")
	got := h.bpEdit(ext.BreakpointEditParams{Add: []ext.BreakpointLocation{{Path: filepath.Join(dir, "a.go"), Line: 1}}})
	if !strings.Contains(got, "bp ok=false reason=add[0]: breakpoint.toggle の提供者がありません（ファイルの種類 go）") {
		t.Errorf("result = %q", got)
	}
}
