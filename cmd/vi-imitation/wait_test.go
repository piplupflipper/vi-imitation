package main

import (
	"errors"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/piplupflipper/vi-imitation/internal/editor"
	"github.com/piplupflipper/vi-imitation/internal/protocol"
)

// 待つだけの client は、ファイルを絶対パスにし、VI_IMITATION_CLIENT の client を Parent にした Hello を送り、
// 理由の無い終わりの知らせで nil を、理由付きで誤りを、知らせの無い切断で errWaitServerLost を返す（FR-83）。
//
// req: FR-83
func TestWaitClient(t *testing.T) {
	getenv := func(name string) string {
		if name == editor.EnvClient {
			return "7"
		}
		return ""
	}
	for _, tt := range []struct {
		name  string
		reply []protocol.ServerMessage
		want  error
	}{
		{"タブが閉じられた", []protocol.ServerMessage{protocol.Exit{}}, nil},
		{"開けない", []protocol.ServerMessage{protocol.Exit{Reason: "x を開けない"}}, errors.New("x を開けない")},
		{"切断", nil, errWaitServerLost},
	} {
		t.Run(tt.name, func(t *testing.T) {
			c, s := protocol.Pipe()
			done := make(chan error, 1)
			go func() { done <- waitClient(c, getenv, []string{"rel.txt"}, nil, true, 4) }()
			m, err := s.Recv()
			if err != nil {
				t.Fatal(err)
			}
			h, ok := m.(protocol.Hello)
			abs, _ := filepath.Abs("rel.txt")
			if !ok || h.Kind != protocol.KindWait || h.Parent != 7 || !h.ReadOnly || len(h.Files) != 1 || h.Files[0] != abs || h.Line != 4 {
				t.Fatalf("Hello = %#v", m)
			}
			for _, r := range tt.reply {
				if serr := s.Send(r); serr != nil {
					t.Fatal(serr)
				}
			}
			_ = s.Close()
			err = <-done
			switch {
			case tt.want == nil && err != nil, tt.want != nil && (err == nil || err.Error() != tt.want.Error()):
				t.Errorf("waitClient = %v, want %v", err, tt.want)
			}
		})
	}
}

// 起動の引数の先頭の +{行番号} は、行番号として取り出し、直後の -- を読み捨てる。+ の後が行番号でなければ誤りにする（FR-344）。
//
// req: FR-344
func TestParseStartLine(t *testing.T) {
	for _, tt := range []struct {
		args []string
		line int
		rest []string
		err  bool
	}{
		{nil, 0, nil, false},
		{[]string{"a.txt"}, 0, []string{"a.txt"}, false},
		{[]string{"+12", "a.txt"}, 12, []string{"a.txt"}, false},
		{[]string{"+3", "--", "+b.txt"}, 3, []string{"+b.txt"}, false},
		{[]string{"a.txt", "+3"}, 0, []string{"a.txt", "+3"}, false},
		{[]string{"+", "a.txt"}, 0, nil, true},
		{[]string{"+/foo", "a.txt"}, 0, nil, true},
	} {
		line, rest, err := parseStartLine(tt.args)
		if line != tt.line || !slices.Equal(rest, tt.rest) || (err != nil) != tt.err {
			t.Errorf("parseStartLine(%q) = %d, %q, %v; want %d, %q, 誤り %v", tt.args, line, rest, err, tt.line, tt.rest, tt.err)
		}
	}
}

// ポップアップの EDITOR、VISUAL、GIT_EDITOR は、実行ファイルのパスをシェルの語にして -remote を付けたものである（FR-343）。
//
// req: FR-343
func TestPopupEditorEnv(t *testing.T) {
	got := popupEditorEnv("/opt/vi imitation/it's/vi-imitation")
	v := `'/opt/vi imitation/it'\''s/vi-imitation' -remote`
	want := []string{"EDITOR=" + v, "VISUAL=" + v, "GIT_EDITOR=" + v}
	if !slices.Equal(got, want) {
		t.Errorf("popupEditorEnv = %q, want %q", got, want)
	}
	plain := popupEditorEnv("/usr/local/bin/vi-imitation")
	if plain[0] != "EDITOR=/usr/local/bin/vi-imitation -remote" {
		t.Errorf("popupEditorEnv = %q", plain)
	}
	// シェルが 1 つの語として読むこと。
	out, err := exec.Command("sh", "-c", `eval "set -- $1"; printf '%s|' "$@"`, "sh", strings.TrimPrefix(plain[0], "EDITOR=")).Output() //nolint:gosec // テストが作った値をシェルに読ませる
	if err != nil || string(out) != "/usr/local/bin/vi-imitation|-remote|" {
		t.Errorf("sh の読み = %q, %v", out, err)
	}
	out, err = exec.Command("sh", "-c", `eval "set -- $1"; printf '%s|' "$@"`, "sh", v).Output()
	if err != nil || string(out) != "/opt/vi imitation/it's/vi-imitation|-remote|" {
		t.Errorf("sh の読み = %q, %v", out, err)
	}
}
