package ext

import (
	"encoding/json"
	"testing"
)

// TestHideModesJSON は、3 つの一覧の hideModes の JSON の形（空なら書かない）と読み戻しを確かめる。
func TestHideModesJSON(t *testing.T) {
	ins := []Mode{ModeInsert}
	roundTrip(t, DecorationSetParams{Buffer: 1, Version: 2, Decorations: []Decoration{{Range: rng(0, 0, 0, 1), Style: "a"}}, HideModes: ins},
		`{"buffer":1,"version":2,"styles":["a"],"data":[0,0,0,1,0],"hideModes":["insert"]}`)
	roundTrip(t, DecorationSetParams{Buffer: 1, Version: 2, Decorations: []Decoration{}, HideModes: ins},
		`{"buffer":1,"version":2,"styles":[],"data":[],"hideModes":["insert"]}`)
	roundTrip(t, VirtualTextSetParams{Buffer: 1, Version: 2, VirtualTexts: []VirtualText{
		{Position: Position{Line: 0, Byte: 1}, Placement: VirtualTextInline, Chunks: []VirtualTextChunk{{Text: "a"}}},
	}, HideModes: ins}, `{"buffer":1,"version":2,"virtualTexts":[{"position":{"line":0,"byte":1},"placement":"inline","chunks":[{"text":"a"}]}],"hideModes":["insert"]}`)
	roundTrip(t, ConcealSetParams{Buffer: 1, Version: 2, Conceals: []Conceal{{Range: rng(0, 0, 0, 1)}}, HideModes: ins},
		`{"buffer":1,"version":2,"conceals":[{"range":{"start":{"line":0,"byte":0},"end":{"line":0,"byte":1}}}],"hideModes":["insert"]}`)
	// 空なら項目を書かない（0.31.0 までと同じ JSON）。
	roundTrip(t, ConcealSetParams{Buffer: 1, Version: 2, Conceals: []Conceal{}}, `{"buffer":1,"version":2,"conceals":[]}`)
	roundTrip(t, DecorationSetParams{Buffer: 1, Version: 2, Decorations: []Decoration{}}, `{"buffer":1,"version":2,"styles":[],"data":[]}`)
	// JSONSize は hideModes の分も数える。
	p := DecorationSetParams{Buffer: 1, Version: 2, Decorations: []Decoration{{Range: rng(0, 0, 0, 1), Style: "a"}}, HideModes: ins}
	b, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	if got := p.JSONSize(); got != len(b) {
		t.Errorf("JSONSize = %d, want %d for %s", got, len(b), b)
	}
}

// TestHideModesValidate は、0.32.0 の本体が知らないモードの名前（insert のほか）を、3 つの一覧のどれでも誤りにすることを確かめる。
// 本体は誤りの通知の全体を捨てるので、知らない名前を黙って読み飛ばして、どのモードでも描くことにはしない。
func TestHideModesValidate(t *testing.T) {
	for _, ms := range [][]Mode{nil, {}, {ModeInsert}, {ModeInsert, ModeInsert}} {
		if err := (&DecorationSetParams{HideModes: ms}).Validate(); err != nil {
			t.Errorf("decoration %v: %v", ms, err)
		}
		if err := (&VirtualTextSetParams{HideModes: ms}).Validate(); err != nil {
			t.Errorf("virtualText %v: %v", ms, err)
		}
		if err := (&ConcealSetParams{HideModes: ms}).Validate(); err != nil {
			t.Errorf("conceal %v: %v", ms, err)
		}
	}
	for _, ms := range [][]Mode{{ModeVisual}, {ModeInsert, ModeNormal}, {"replace"}, {""}, {ModeCommandLine}} {
		if err := (&DecorationSetParams{HideModes: ms}).Validate(); err == nil {
			t.Errorf("decoration %q: Validate = nil, want an error", ms)
		}
		if err := (&VirtualTextSetParams{HideModes: ms}).Validate(); err == nil {
			t.Errorf("virtualText %q: Validate = nil, want an error", ms)
		}
		if err := (&ConcealSetParams{HideModes: ms}).Validate(); err == nil {
			t.Errorf("conceal %q: Validate = nil, want an error", ms)
		}
	}
	var p DecorationSetParams
	if err := json.Unmarshal([]byte(`{"buffer":1,"version":1,"styles":[],"data":[],"hideModes":["visual"]}`), &p); err == nil {
		t.Errorf("Unmarshal with an unknown mode succeeded with %+v, want an error", p)
	}
}
