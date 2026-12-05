package ext

import "testing"

// TestNoWrapSetJSON は、noWrap/set の params の JSON の形（hideModes は空なら書かない）と読み戻しを確かめる。
func TestNoWrapSetJSON(t *testing.T) {
	roundTrip(t, NoWrapSetParams{Buffer: 1, Version: 2, Regions: []NoWrapRegion{{StartLine: 3, EndLine: 7}}, HideModes: []Mode{ModeInsert}},
		`{"buffer":1,"version":2,"regions":[{"startLine":3,"endLine":7}],"hideModes":["insert"]}`)
	roundTrip(t, NoWrapSetParams{Buffer: 1, Version: 2, Regions: []NoWrapRegion{}}, `{"buffer":1,"version":2,"regions":[]}`)
}

// TestNoWrapSetValidate は、負の行、終わりが始まりより前の塊、知らないモードの名前を誤りにし、空の塊は受けることを確かめる。
func TestNoWrapSetValidate(t *testing.T) {
	for _, p := range []NoWrapSetParams{
		{},
		{Regions: []NoWrapRegion{{StartLine: 0, EndLine: 0}, {StartLine: 2, EndLine: 5}, {StartLine: 3, EndLine: 4}}},
		{HideModes: []Mode{ModeInsert}},
	} {
		if err := p.Validate(); err != nil {
			t.Errorf("Validate(%+v) = %v", p, err)
		}
	}
	for _, p := range []NoWrapSetParams{
		{Regions: []NoWrapRegion{{StartLine: -1, EndLine: 2}}},
		{Regions: []NoWrapRegion{{StartLine: 0, EndLine: 1}, {StartLine: 4, EndLine: 3}}},
		{HideModes: []Mode{ModeNormal}},
	} {
		if err := p.Validate(); err == nil {
			t.Errorf("Validate(%+v) = nil, want an error", p)
		}
	}
}
