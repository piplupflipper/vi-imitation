package ui

import (
	"strings"
	"testing"

	"github.com/piplupflipper/vi-imitation/internal/buffer"
)

// 印の列は、印か診断があるときだけ 2 列で出し、1 つの行に複数の印があれば優先順位の最も高いものを出す。
// 止まった位置（=>）はブレークポイントより、ブレークポイントは診断より上に出る。表示領域の外の印は描かない。
//
// req: FR-31
func TestGoldenSigns(t *testing.T) {
	b := buffer.New("l0\nl1\nl2\nl3\nl4\nl5\nl6\nl7\n")
	theme := testTheme()
	theme[StyleSignBreakpoint] = Attr{Fg: Indexed(1)}
	theme[StyleSignExecutionPoint] = Attr{Fg: Indexed(3)}
	theme[StyleSignDiagnosticWarning] = Attr{Fg: Indexed(7)}
	r := &Renderer{Width: 12, Height: 7, Theme: theme}
	signs := []Sign{
		{Line: 0, Kind: SignBreakpoint},
		{Line: 1, Kind: SignBreakpoint},
		{Line: 1, Kind: SignExecutionPoint}, // ブレークポイントより上
		{Line: 2, Kind: SignBreakpointUnverified},
		{Line: 3, Kind: "unknown"}, // 知らない種類は描かない
		{Line: 7, Kind: SignBreakpoint},
	}
	diags := []Diagnostic{
		{Range: buffer.Range{Start: pos(0, 0), End: pos(0, 1)}, Severity: SeverityError}, // ブレークポイントに隠れる
		{Range: buffer.Range{Start: pos(4, 1), End: pos(5, 0)}, Severity: SeverityWarning},
		{Range: buffer.Range{Start: pos(4, 0), End: pos(4, 0)}, Severity: SeverityHint}, // warning に隠れる
	}
	golden(t, "signs", renderSteps(r, []step{
		{"印と診断", Frame{Text: b, Cursor: pos(1, 1), Signs: signs, Diagnostics: diags}},
		{"下へスクロール", Frame{Text: b, Cursor: pos(7, 0), Signs: signs, Diagnostics: diags}},
		{"印が無ければ列を出さない", Frame{Text: b, Cursor: pos(7, 0)}},
	}))
}

// 折り返しは表示幅で数え、全角文字が収まらなければ次の行へ送る。1 文字が幅より広ければ、その文字だけで 1 行にする。
func TestWrapLine(t *testing.T) {
	tests := []struct {
		s     string
		width int
		want  []string
	}{
		{"", 5, []string{""}},
		{"abcdefg", 3, []string{"abc", "def", "g"}},
		{"aあい", 4, []string{"aあ", "い"}},
		{"あ", 1, []string{"あ"}},
		{"a\tb", 4, []string{"a", "\t", "b"}},
	}
	for _, tt := range tests {
		var got []string
		for _, row := range wrapLine(tt.s, tt.width, 8) {
			got = append(got, tt.s[row.start:row.end])
		}
		if strings.Join(got, "|") != strings.Join(tt.want, "|") {
			t.Errorf("wrapLine(%q, %d) = %q, want %q", tt.s, tt.width, got, tt.want)
		}
	}
}
