package editor

import (
	"strings"
	"testing"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/internal/ui"
)

// trimmedScreen は、描いた画面の各行の末尾の空白を除いて改行でつないだものを返す。
func (h *harness) trimmedScreen() string {
	lines := strings.Split(h.term.screen(), "\n")
	for i, l := range lines {
		lines[i] = strings.TrimRight(l, " ")
	}
	return strings.Join(lines, "\n")
}

// screenHas は、描いた画面（各行の末尾の空白を除いたもの）に s が出るまで待つ。
func (h *harness) screenHas(what, s string) {
	h.t.Helper()
	h.eventually(what, func() bool { return strings.Contains(h.trimmedScreen(), s) })
}

// sign/set の印は印の列に出し、1 つの行の印は優先順位の最も高いものを出す。印は編集に合わせてずれる。
// 印と診断が無くなれば、印の列を出さない。
//
// req: FR-31
func TestSignColumn(t *testing.T) {
	// 6 行の偽の端末の行の位置を確かめるので、タブが 1 つのときはタブの行を出さない。
	h := start(t, Config{TabLine: ui.TabLineMultiple})
	h.keys("ia<CR>b<CR>c<Esc>")
	h.settle()
	h.e.do(func() {
		bs := h.e.cur
		v := ext.Version(bs.buf.Version())
		h.e.setSigns("dap", ext.SignSetParams{Buffer: bs.id, Version: v, Signs: []ext.Sign{
			{Line: 0, Kind: ext.SignBreakpoint}, {Line: 2, Kind: ext.SignBreakpoint}, {Line: 2, Kind: ext.SignExecutionPoint},
		}})
		h.e.setDiagnostics("lsp", ext.DiagnosticSetParams{Buffer: bs.id, Version: v, Diagnostics: []ext.Diagnostic{
			{Range: ext.Range{Start: ext.Position{Line: 0}, End: ext.Position{Line: 0, Byte: 1}}, Severity: ext.SeverityError},
			{Range: ext.Range{Start: ext.Position{Line: 1}, End: ext.Position{Line: 1, Byte: 1}}, Severity: ext.SeverityWarning},
		}})
	})
	h.keys("gg")
	h.screenHas("印の列", "B a\nW b\n=>c")
	h.keys("Oz<Esc>")
	h.screenHas("行を足した後の印", "  z\nB a\nW b\n=>c")
	h.e.do(func() {
		bs := h.e.cur
		v := ext.Version(bs.buf.Version())
		h.e.setSigns("dap", ext.SignSetParams{Buffer: bs.id, Version: v})
		h.e.setDiagnostics("lsp", ext.DiagnosticSetParams{Buffer: bs.id, Version: v})
	})
	h.keys("<Esc>")
	h.screenHas("印の列を消す", "z\na\nb\nc")
}
