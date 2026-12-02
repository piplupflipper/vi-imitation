package main

import (
	"bytes"
	"errors"
	"log/slog"
	"math"
	"os"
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

// 起動の引数の先頭の +{行番号} は、行番号として取り出し、直後の -- を読み捨てる。+ だけなら最後の行にする。
// + の後が行番号でなければ誤りにする。-- の後の + で始まる引数はファイルとして読む（Vim 9.1 と同じ。FR-344）。
//
// req: FR-344
func TestParseStartLine(t *testing.T) {
	for _, tt := range []struct {
		args     []string
		dashDash bool
		line     int
		rest     []string
		err      bool
	}{
		{nil, false, 0, nil, false},
		{[]string{"a.txt"}, false, 0, []string{"a.txt"}, false},
		{[]string{"+12", "a.txt"}, false, 12, []string{"a.txt"}, false},
		{[]string{"+0", "a.txt"}, false, 1, []string{"a.txt"}, false},
		{[]string{"+3", "--", "+b.txt"}, false, 3, []string{"+b.txt"}, false},
		{[]string{"a.txt", "+3"}, false, 0, []string{"a.txt", "+3"}, false},
		{[]string{"+", "a.txt"}, false, math.MaxInt32, []string{"a.txt"}, false},
		{[]string{"+/foo", "a.txt"}, false, 0, nil, true},
		{[]string{"+plus.txt"}, false, 0, nil, true},
		{[]string{"+-3", "a.txt"}, false, 0, nil, true},
		// vi-imitation -- +plus.txt（flag が -- を読み捨てた後）。
		{[]string{"+plus.txt"}, true, 0, []string{"+plus.txt"}, false},
		// vi-imitation -- -- +plus.txt は、-- という名前のファイルと +plus.txt（Vim 9.1 も同じ）。
		{[]string{"--", "+plus.txt"}, true, 0, []string{"--", "+plus.txt"}, false},
	} {
		line, rest, err := parseStartLine(tt.args, tt.dashDash)
		if line != tt.line || !slices.Equal(rest, tt.rest) || (err != nil) != tt.err {
			t.Errorf("parseStartLine(%q, %v) = %d, %q, %v; want %d, %q, 誤り %v", tt.args, tt.dashDash, line, rest, err, tt.line, tt.rest, tt.err)
		}
	}
}

// vi-imitation -- +plus.txt は、+plus.txt を行番号として読まずにファイルとして開く（FR-344。PR #505 のレビューの必須 1）。
// 端末でない入出力で run を呼び、引数の誤りでなく端末の誤りまで進むことで確かめる。
//
// req: FR-344
func TestRunDashDashPlusFile(t *testing.T) {
	t.Setenv(envSocket, "")
	for _, args := range [][]string{{"--", "+plus.txt"}, {"-R", "--", "+plus.txt"}, {"+2", "--", "+plus.txt"}} {
		var out bytes.Buffer
		if err := run(args, strings.NewReader(""), &out, &out); !errors.Is(err, errNotTerminal) {
			t.Errorf("run(%q) = %v, want errNotTerminal（引数は読めた）", args, err)
		}
	}
	var out bytes.Buffer
	if err := run([]string{"+plus.txt"}, strings.NewReader(""), &out, &out); err == nil || errors.Is(err, errNotTerminal) {
		t.Errorf("run(+plus.txt) = %v, want 引数の誤り", err)
	}
}

// 実行ファイルの名前が vi-imitation-remote なら -remote を、vi-imitation-remote-tab なら -remote-tab を付けたものとして読む（FR-343、FR-355）。
//
// req: FR-343, FR-355
func TestRemoteArgs(t *testing.T) {
	if got := remoteArgs("/opt/d/vi-imitation-remote", []string{"+2", "a.txt"}); !slices.Equal(got, []string{"-remote", "+2", "a.txt"}) {
		t.Errorf("remoteArgs = %q", got)
	}
	if got := remoteArgs("/opt/d/vi-imitation-remote-tab", []string{"+2", "a.txt"}); !slices.Equal(got, []string{"-remote-tab", "+2", "a.txt"}) {
		t.Errorf("remoteArgs = %q", got)
	}
	if got := remoteArgs("/opt/d/vi-imitation", []string{"a.txt"}); !slices.Equal(got, []string{"a.txt"}) {
		t.Errorf("remoteArgs = %q", got)
	}
}

// ポップアップの EDITOR と VISUAL は、本体の隣に vi-imitation-remote-tab があればそのパスの 1 語で（FR-355）、
// GIT_EDITOR は、本体の隣に vi-imitation-remote があればそのパスの 1 語である（FR-343。git commit がエディタの終わりを待つので -remote のまま）。
// 無ければ、実行ファイルのパスをシェルの語にして -remote-tab か -remote を付けたものである。
// withChildEnv は、その値を editor.Config.PopupEnv に入れる。
//
// req: FR-343, FR-355
func TestPopupEditorEnv(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "d")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	exe := filepath.Join(dir, "vi-imitation")
	if err := os.WriteFile(exe, []byte("#!/bin/sh\n"), 0o700); err != nil { //nolint:gosec // 実行できる偽の本体
		t.Fatal(err)
	}
	if got, want := popupEditorEnv(exe), []string{"EDITOR=" + exe + " -remote-tab", "VISUAL=" + exe + " -remote-tab", "GIT_EDITOR=" + exe + " -remote"}; !slices.Equal(got, want) {
		t.Errorf("symlink の無いときの popupEditorEnv = %q, want %q", got, want)
	}
	for _, name := range []string{remoteName, remoteTabName} {
		if err := os.Symlink("vi-imitation", filepath.Join(dir, name)); err != nil {
			t.Fatal(err)
		}
	}
	sib, tab := filepath.Join(dir, remoteName), filepath.Join(dir, remoteTabName)
	if got, want := popupEditorEnv(exe), []string{"EDITOR=" + tab, "VISUAL=" + tab, "GIT_EDITOR=" + sib}; !slices.Equal(got, want) {
		t.Errorf("popupEditorEnv = %q, want %q", got, want)
	}

	// withChildEnv は、本体の実行ファイル（テストの実行ファイル）の値を PopupEnv に入れる。
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cfg := withChildEnv(editor.Config{}, "/s/server.sock", slog.New(slog.DiscardHandler))
	if want := popupEditorEnv(self); !slices.Equal(cfg.PopupEnv, want) {
		t.Errorf("withChildEnv の PopupEnv = %q, want %q", cfg.PopupEnv, want)
	}

	got := popupEditorEnv("/opt/vi imitation/it's/vi-imitation")
	v := `'/opt/vi imitation/it'\''s/vi-imitation' -remote`
	if want := []string{"EDITOR=" + v + "-tab", "VISUAL=" + v + "-tab", "GIT_EDITOR=" + v}; !slices.Equal(got, want) {
		t.Errorf("popupEditorEnv = %q, want %q", got, want)
	}
	plain := popupEditorEnv("/usr/local/bin/vi-imitation")
	if plain[2] != "GIT_EDITOR=/usr/local/bin/vi-imitation -remote" {
		t.Errorf("popupEditorEnv = %q", plain)
	}
	// シェルが 1 つの語として読むこと。
	out, err := exec.Command("sh", "-c", `eval "set -- $1"; printf '%s|' "$@"`, "sh", strings.TrimPrefix(plain[2], "GIT_EDITOR=")).Output() //nolint:gosec // テストが作った値をシェルに読ませる
	if err != nil || string(out) != "/usr/local/bin/vi-imitation|-remote|" {
		t.Errorf("sh の読み = %q, %v", out, err)
	}
	out, err = exec.Command("sh", "-c", `eval "set -- $1"; printf '%s|' "$@"`, "sh", v).Output()
	if err != nil || string(out) != "/opt/vi imitation/it's/vi-imitation|-remote|" {
		t.Errorf("sh の読み = %q, %v", out, err)
	}
}
