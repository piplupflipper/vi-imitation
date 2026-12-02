package main

import (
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
