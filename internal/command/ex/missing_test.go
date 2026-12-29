package ex

import (
	"errors"
	"testing"

	"github.com/piplupflipper/vi-imitation/internal/buffer"
)

// 本体に無い分割のコマンドは、E492 のまま、代わりの :tab.split を次の行で案内する。
// 省略できる長さは Vim 9.1 と同じで、案内する向きは、Vim の既定で窓が並ぶ向きに合わせる。
//
// req: FR-521
func TestMissingSplitCommands(t *testing.T) {
	const (
		down  = ":tab.split down で、いまのタブを新しいペインへ移せます（画面は分割できません）"
		right = ":tab.split right で、いまのタブを新しいペインへ移せます（画面は分割できません）"
	)
	for _, tt := range []struct{ cmdline, name, hint string }{
		{"split", "split", down},
		{"sp", "sp", down},
		{"sp a.txt", "sp a.txt", down},
		{"5split", "5split", down},
		{"split!", "split!", down},
		{"vsplit", "vsplit", right},
		{"vs", "vs", right},
		{"new", "new", down},
		{"vne", "vne", right},
		{"vnew a.txt", "vnew a.txt", right},
		{"g/a/vs", "vs", right},
		// 似た名前には案内を付けない。:ne は Vim の :next である。
		{"ne", "ne", ""},
		{"splitx", "splitx", ""},
		{"news", "news", ""},
		{"foo", "foo", ""},
	} {
		_, err := Execute(buffer.New("a\n"), &State{CanSplit: func() bool { return true }}, 0, tt.cmdline)
		want := "E492: エディタのコマンドではありません: " + tt.name
		if tt.hint != "" {
			want += "\n" + tt.hint
		}
		var e *Error
		if !errors.As(err, &e) || e.Code != "E492" || e.Error() != want {
			t.Errorf(":%s = %q, want %q", tt.cmdline, err, want)
		}
	}

	// 端末多重化ソフトの外（State.CanSplit が偽か nil）では、:tab.split を使える場所を書く。
	for _, st := range []*State{nil, {CanSplit: func() bool { return false }}} {
		_, err := Execute(buffer.New("a\n"), st, 0, "vsplit")
		want := "E492: エディタのコマンドではありません: vsplit\n" +
			"tmux か herdr の中では、:tab.split right で、いまのタブを新しいペインへ移せます"
		if err == nil || err.Error() != want {
			t.Errorf("端末多重化ソフトの外の :vsplit = %q, want %q", err, want)
		}
	}
}

// 本体のコマンドか別名に当たる名前（設定ファイルの別名の :split など）は、案内を出さずに実行する。
//
// req: FR-521
func TestMissingCommandsYield(t *testing.T) {
	al := NewAliases()
	if err := al.Add(RenameAlias{Name: "split", Min: 2, Target: tabSplitName}, nil); err != nil {
		t.Fatal(err)
	}
	res, err := Execute(buffer.New("a\n"), &State{Aliases: al}, 0, "sp down")
	if err != nil || len(res.Actions) != 1 || res.Actions[0].Kind != ActionTabSplit || res.Actions[0].Split != SplitDown {
		t.Errorf("別名の :sp down = %+v, %v", res.Actions, err)
	}
	// 表の名前は、本体のコマンドと別名に当たらない。当たる行は案内を出せない。
	for _, m := range missingCommands {
		for n := m.min; n <= len(m.name); n++ {
			if cmd := (*Aliases)(nil).resolve(m.name[:n]); cmd != nil {
				t.Errorf(":%s は本体の :%s に当たるので、案内の表から消す", m.name[:n], cmd.name)
			}
		}
	}
}
