package editor

import (
	"fmt"
	"strings"
	"testing"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/internal/option"
	"github.com/piplupflipper/vi-imitation/internal/ui"
)

// BenchmarkConsoleAppend は、行数（ext.ViewTextMaxLines）と 1 行の長さ（ext.ViewTextMaxLineBytes）の上限まで詰めた組の出力に、
// 1 行の途中へ少しずつ書き足して描く 1 回の時間を、折り返すときと折り返さないときで測る（#830）。
// tail は末尾に追従しているとき、reading は末尾の行の中を読んでいるときである。
func BenchmarkConsoleAppend(b *testing.B) {
	for _, long := range []bool{false, true} {
		for _, mode := range []string{"nowrap", "wrap", "wordBreak", "wordBreak reading"} {
			b.Run(fmt.Sprintf("long=%v/%s", long, mode), func(b *testing.B) {
				wrap := mode != "nowrap"
				e, err := New(newFakeTerm(), Config{Options: map[string]option.Value{
					option.LineWrapEnabled:   option.BoolValue(wrap),
					option.LineWrapWordBreak: option.BoolValue(strings.HasPrefix(mode, "wordBreak")),
				}})
				if err != nil {
					b.Fatal(err)
				}
				line := "short line\n"
				if long {
					line = strings.Repeat("長い行 word ", ext.ViewTextMaxLineBytes/15) + "\n"
				}
				f := e.newConsoleFloat(ext.ViewComponent{Kind: ext.ViewConsole, Text: strings.Repeat(line, ext.ViewTextMaxLines), Prompt: "> "}, "x")
				f.id, f.focused = 1, true
				r := &ui.Renderer{Width: 100, Height: 40}
				f.con.out.state.Viewport = consoleOutViewport{f: f, r: r, ct: f.floatContent}
				draw := func() { r.Render(&ui.Frame{Float: e.floatFrame(f)}) }
				draw()
				e.appendFloatText(f, strings.Repeat("詰めた行 ", 250), nil)
				draw()
				if strings.HasSuffix(mode, "reading") {
					_ = f.con.out.state.ScrollWheelTail(false, false)
					e.noteConsoleMove(f)
					draw()
				}
				for b.Loop() {
					e.appendFloatText(f, "少しの word ", nil)
					draw()
				}
			})
		}
	}
}
