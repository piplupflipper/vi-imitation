package command

import (
	"errors"
	"strings"
	"testing"

	"github.com/piplupflipper/vi-imitation/internal/editcmd"
	"github.com/piplupflipper/vi-imitation/internal/input"
)

// longerKeymap は、extKeymap に、x と h と gD で始まる長い登録（xpp、hq、gDD）を足したキーマップを返す。
// x と h と gD は、続くキーを待つので、マクロの最後にあると、再生が残ったキーを確定させる（settle）まで実行されない。
func longerKeymap(t *testing.T) *input.Keymap {
	t.Helper()
	km := extKeymap(t)
	for _, keys := range []string{"xpp", "hq", "gDD"} {
		if err := km.Bind(input.Binding{Kind: input.BindAction, Keys: editcmd.MustParseKeys(keys), Ref: editcmd.Ref{ID: "undo"}}); err != nil {
			t.Fatal(err)
		}
	}
	return km
}

// 待ちを挟んだ再生は、最後に残ったキーを実行してから、ドットリピートの対象を再生した値にする。結果は、待ちを挟まないマクロと同じになる。
// 待ちは、外部のコマンド（ContinueReplay）と、拡張機能の結果（ResumeReplay）の 2 つで確かめる。外部のコマンドの出力は、
// 入力と同じ行を FinishShell に渡し、プロセスは起動しない。
//
// req: FR-05, FR-19, FR-57
func TestReplayWaitSettlesLastKey(t *testing.T) {
	const wait = "<wait>" // マクロの中の待ちの位置
	for _, tt := range []struct {
		name, a, b string
		// played は @a の後の、repeated はその後の . の後の本文である。dot は @a の後のドットリピートの対象（dotString）である。
		played, repeated string
		fails            bool
	}{
		// どの待ちもカーソルを行の先頭へ移すので、待ちの前の 0 で、待ち無しのときも同じ列から始める。
		{"残ったキーの後の終わり", "0" + wait + "~x", "", "Acdefghi", "adefghi", false},
		{"入れ子の内側に残ったキー", "@b.", "0" + wait + "~x", "adefghi", "afghi", false},
		{"外側のキーとつながらない", "@bpp", "0" + wait + "~x", "Acbbdefghi", "abccbdefghi", false},
		{"失敗の後に残ったキー", "0" + wait + "hx", "", "bcdefghi", "cdefghi", true},
		// 残った gD（行を複製する拡張機能の操作）の実行は、もう一度待つ。再生の終わりの印は、その待ちの後に処理する。
		{"残った拡張機能の操作", "0" + wait + "gD", "", "abcdefghi\nabcdefghi", "abcdefghi\nabcdefghi\nabcdefghi", false},
	} {
		for _, by := range []struct{ name, keys string }{
			{"待ち無し", ""},
			{"外部のコマンド", ":.!cat\r"},
			{"拡張機能の結果", "\"_yil"},
		} {
			t.Run(tt.name+"、"+by.name, func(t *testing.T) {
				inner := &fakeExt{}
				s := setupKeymap(t, "|abcdefghi", longerKeymap(t))
				s.Extensions = &pendingExt{inner: inner}
				waits := 0
				play := func(keys string) (last Result) {
					for _, k := range editcmd.MustParseKeys(keys) {
						last = s.Feed(k)
						for suspendsReplay(last.Err) {
							if waits++; waits > 20 {
								t.Fatal("再生が終わらない")
							}
							if last.Shell == nil {
								last, _ = resumeAll(t, s, inner, last)
								continue
							}
							if fin := s.FinishShell(last.Shell, last.Shell.Input, 0, nil); fin.Err != nil {
								t.Fatalf("FinishShell: %v", fin.Err)
							}
							last = s.ContinueReplay(last.Remaining)
						}
					}
					return last
				}
				for name, keys := range map[rune]string{'a': tt.a, 'b': tt.b} {
					s.registers.Set(name, Register{Text: strings.ReplaceAll(keys, wait, by.keys)})
				}
				if r := play("@a"); errors.Is(r.Err, ErrFailed) != tt.fails {
					t.Errorf("@a: err = %v", r.Err)
				}
				if got := s.buf.Text(); got != tt.played {
					t.Errorf("@a: text = %q, want %q", got, tt.played)
				}
				if got := dotString(s.dot); got != "@a" {
					t.Errorf("@a: dot = %s, want @a", got)
				}
				play(".")
				if got := s.buf.Text(); got != tt.repeated {
					t.Errorf(".: text = %q, want %q", got, tt.repeated)
				}
				if by.keys != "" && waits == 0 {
					t.Error("再生が 1 回も待たなかった")
				}
			})
		}
	}
}
