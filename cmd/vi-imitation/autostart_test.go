package main

import (
	"slices"
	"testing"

	"github.com/piplupflipper/vi-imitation/internal/mux"
)

// clientHello は、:terminal.popup のポップアップの中の印（mux.EnvInPopup。mux.InPane が足す）を Hello.InPopup で知らせる。
// ペインは、印があっても下のペインのまま知らせる（同じ server に繋ぎ、-remote が閉じるポップアップを決めるため）。
//
// req: FR-354
func TestClientHelloInPopup(t *testing.T) {
	env := map[string]string{"TMUX": "/tmp/t/default,1,0", "TMUX_PANE": "%3"}
	getenv := func(name string) string { return env[name] }
	if h := clientHello(getenv, nil, false, 80, 24); h.InPopup || h.Pane != "%3" {
		t.Errorf("印なし: InPopup = %v, Pane = %q; want false, %%3", h.InPopup, h.Pane)
	}
	env[mux.EnvInPopup] = "1"
	if h := clientHello(getenv, nil, false, 80, 24); !h.InPopup || h.Pane != "%3" {
		t.Errorf("印あり: InPopup = %v, Pane = %q; want true, %%3", h.InPopup, h.Pane)
	}
}

// ポップアップの中の client（印 mux.EnvInPopup を持つ）が server を起動しても、server の環境には印を残さない。
// server の環境は、拡張機能とほかの client の外部のコマンドへ引き継がれるためである（PR #514 のレビューの推奨 3）。
// VI_IMITATION_SOCKET と前の起動の結果のパイプの番号も外し、起動の結果のパイプを 3 番として足す。
//
// req: FR-354
func TestServerEnvDropsPopupMark(t *testing.T) {
	environ := []string{"PATH=/bin", "TMUX_PANE=%3", mux.EnvInPopup + "=1", envSocket + "=/run/s", envServerStatusFD + "=7"}
	got := serverEnv(environ)
	want := []string{"PATH=/bin", "TMUX_PANE=%3", envServerStatusFD + "=3"}
	if !slices.Equal(got, want) {
		t.Errorf("serverEnv = %q, want %q", got, want)
	}
}
