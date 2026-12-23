package ext

import "testing"

// TestFoldSetJSON は、fold/set の params の JSON の形と読み戻しを確かめる。
func TestFoldSetJSON(t *testing.T) {
	roundTrip(t, FoldSetParams{Buffer: 1, Version: 2, Folds: []FoldRange{{StartLine: 3, EndLine: 7}}},
		`{"buffer":1,"version":2,"folds":[{"startLine":3,"endLine":7}]}`)
	roundTrip(t, FoldSetParams{Buffer: 1, Version: 2, Folds: []FoldRange{}}, `{"buffer":1,"version":2,"folds":[]}`)
}

// TestFoldSetValidate は、負の行と、終わりが始まりより前の範囲を誤りにし、本体が 1 つずつ捨てる範囲（1 行の範囲、始まりが同じ範囲、
// 入れ子にならない範囲）は誤りにしないことを確かめる。
func TestFoldSetValidate(t *testing.T) {
	for _, p := range []FoldSetParams{
		{},
		{Folds: []FoldRange{{StartLine: 0, EndLine: 9}, {StartLine: 2, EndLine: 5}}},
		{Folds: []FoldRange{{StartLine: 0, EndLine: 1}, {StartLine: 2, EndLine: 5}, {StartLine: 2, EndLine: 4}, {StartLine: 3, EndLine: 8}}},
	} {
		if err := p.Validate(); err != nil {
			t.Errorf("Validate(%+v) = %v", p, err)
		}
	}
	for _, p := range []FoldSetParams{
		{Folds: []FoldRange{{StartLine: -1, EndLine: 2}}},
		{Folds: []FoldRange{{StartLine: 0, EndLine: 2}, {StartLine: 4, EndLine: 3}}},
	} {
		if err := p.Validate(); err == nil {
			t.Errorf("Validate(%+v) = nil, want an error", p)
		}
	}
}
