package ext

import (
	"encoding/json"
	"math"
	"math/rand/v2"
	"reflect"
	"slices"
	"testing"
)

func rng(sl, sb, el, eb int) Range {
	return Range{Start: Position{Line: sl, Byte: sb}, End: Position{Line: el, Byte: eb}}
}

// TestDecorationSetJSON は、decoration/set の JSON の形（範囲を 5 つの整数にした列）を、典型の一覧で確かめる。
func TestDecorationSetJSON(t *testing.T) {
	p := DecorationSetParams{Buffer: 2, Version: 9, Decorations: []Decoration{
		{Range: rng(0, 0, 0, 7), Style: "keyword"},
		{Range: rng(0, 8, 0, 12), Style: "function"},
		{Range: rng(2, 1, 4, 3), Style: "comment"}, // 行をまたぐ
		{Range: rng(4, 5, 4, 6), Style: "keyword"},
	}}
	roundTrip(t, p, `{"buffer":2,"version":9,"styles":["keyword","function","comment"],"data":[0,0,0,7,0,0,8,0,4,1,2,1,2,3,2,2,5,0,1,0]}`)
	roundTrip(t, DecorationSetParams{Buffer: 1, Version: 1, Decorations: []Decoration{}}, `{"buffer":1,"version":1,"styles":[],"data":[]}`)
}

// TestDecorationSetJSONAnyOrder は、並んでいない範囲、終わりが開始より前の範囲、負の値、int の端の値も、順序を含めて読み戻せることを確かめる。
func TestDecorationSetJSONAnyOrder(t *testing.T) {
	r := rand.New(rand.NewPCG(53, 1)) //nolint:gosec // 再現できる無作為な一覧を作るためで、暗号の用途ではない
	vals := []int{0, 1, -1, 7, 1000, math.MaxInt, math.MinInt}
	pick := func() int {
		if r.IntN(2) == 0 {
			return vals[r.IntN(len(vals))]
		}
		return r.IntN(50)
	}
	styles := []string{"keyword", "string", "", "名前"}
	for range 200 {
		n := r.IntN(20)
		decs := make([]Decoration, n)
		for i := range decs {
			decs[i] = Decoration{Range: rng(pick(), pick(), pick(), pick()), Style: styles[r.IntN(len(styles))]}
		}
		p := DecorationSetParams{Buffer: BufferID(r.Uint64()), Version: Version(r.Uint64()), Decorations: decs}
		data, err := json.Marshal(p)
		if err != nil {
			t.Fatal(err)
		}
		var back DecorationSetParams
		if err := json.Unmarshal(data, &back); err != nil {
			t.Fatalf("Unmarshal(%s): %v", data, err)
		}
		if !reflect.DeepEqual(back, p) {
			t.Fatalf("Unmarshal(%s) = %+v, want %+v", data, back, p)
		}
	}
}

// TestDecorationSetJSONSpaces は、空白を含む JSON と、空の data を読めることを確かめる。
func TestDecorationSetJSONSpaces(t *testing.T) {
	var p DecorationSetParams
	if err := json.Unmarshal([]byte(`{ "buffer": 1, "version": 2, "styles": [ "a", "b" ], "data": [ 0 , -1,0,3, 1 ,
		1,2,0,1,0 ] }`), &p); err != nil {
		t.Fatal(err)
	}
	want := []Decoration{{Range: rng(0, -1, 0, 2), Style: "b"}, {Range: rng(1, 2, 1, 3), Style: "a"}}
	if !reflect.DeepEqual(p.Decorations, want) {
		t.Errorf("Decorations = %+v, want %+v", p.Decorations, want)
	}
	for _, s := range []string{`{"buffer":1,"version":2,"styles":[],"data":[]}`, `{"buffer":1,"version":2,"data":[ ]}`} {
		p = DecorationSetParams{}
		if err := json.Unmarshal([]byte(s), &p); err != nil {
			t.Fatalf("Unmarshal(%s): %v", s, err)
		}
		if p.Decorations == nil || len(p.Decorations) != 0 || p.Buffer != 1 {
			t.Errorf("Unmarshal(%s) = %+v, want an empty list", s, p)
		}
	}
}

// TestDecorationSetJSONErrors は、整数の列として読めない data と、styles の外を指す style を誤りにすることを確かめる。
func TestDecorationSetJSONErrors(t *testing.T) {
	for _, data := range []string{
		`[0,0,0,1]`,                      // 5 の倍数でない
		`[0,0,0,1,1]`,                    // styles の外
		`[0,0,0,1,-1]`,                   // 負の添字
		`[0,0,0,1.5,0]`,                  // 整数でない
		`[0,0,0,1e2,0]`,                  // 指数の表記
		`[0,0,0,"1",0]`,                  // 文字列
		`[0,0,0,1,0,]`,                   // encoding/json が誤りにする
		`{"a":1}`,                        // 配列でない
		`[0,0,0,99999999999999999999,0]`, // int に収まらない
		`null`,
	} {
		var p DecorationSetParams
		err := json.Unmarshal([]byte(`{"buffer":1,"version":1,"styles":["a"],"data":`+data+`}`), &p)
		if err == nil {
			t.Errorf("data %s: Unmarshal succeeded with %+v, want an error", data, p)
		}
	}
}

// TestDecorationSetJSONOldFormat は、data の無い通知と、API 0.1.0 までの形（decorations）の通知を、空の一覧ではなく誤りにすることを確かめる。
func TestDecorationSetJSONOldFormat(t *testing.T) {
	for _, s := range []string{
		`{"buffer":1,"version":3,"decorations":[{"range":{"start":{"line":0,"byte":0},"end":{"line":0,"byte":1}},"style":"keyword"}]}`,
		`{"buffer":1,"version":3,"decorations":[]}`,
		`{"buffer":1,"version":3,"styles":[],"data":[],"decorations":[]}`,
		`{"buffer":1,"version":3}`,
		`{"buffer":1,"version":3,"styles":[]}`,
	} {
		var p DecorationSetParams
		if err := json.Unmarshal([]byte(s), &p); err == nil {
			t.Errorf("Unmarshal(%s) succeeded with %+v, want an error", s, p)
		}
	}
}

// TestDecorationSetJSONSize は、JSONSize が MarshalJSON の結果の長さと一致することを確かめる。
func TestDecorationSetJSONSize(t *testing.T) {
	r := rand.New(rand.NewPCG(53, 2)) //nolint:gosec // 再現できる無作為な一覧を作るためで、暗号の用途ではない
	vals := []int{0, 1, -1, 9, 10, -10, 99999, math.MaxInt, math.MinInt}
	styles := []string{"keyword", "a\"b", "", "名前", "\u0001<>&"}
	for range 500 {
		decs := make([]Decoration, r.IntN(20))
		for i := range decs {
			v := func() int { return vals[r.IntN(len(vals))] }
			decs[i] = Decoration{Range: rng(v(), v(), v(), v()), Style: styles[r.IntN(len(styles))]}
		}
		p := DecorationSetParams{Buffer: BufferID(r.Uint64()), Version: Version(r.Uint64() >> r.IntN(64)), Decorations: decs}
		data, err := json.Marshal(p)
		if err != nil {
			t.Fatal(err)
		}
		if got := p.JSONSize(); got != len(data) {
			t.Fatalf("JSONSize = %d, want %d for %s", got, len(data), data)
		}
	}
}

// TestDecorationSetJSONAttr は、直に付ける色（Decoration.Attr。FR-230）のある範囲を、styles の表の名前と色のオブジェクトにし、
// 同じ組の範囲は同じ添字を指し、読み戻せることを確かめる。名前の無い組と、名前だけの組（文字列）も混ぜる。
func TestDecorationSetJSONAttr(t *testing.T) {
	hint := &TextAttr{Fg: "#8b80a8", Italic: true}
	red := &TextAttr{Bg: "#FF0000"}
	p := DecorationSetParams{Buffer: 2, Version: 9, Decorations: []Decoration{
		{Range: rng(0, 0, 0, 7), Style: "keyword"},
		{Range: rng(0, 8, 0, 12), Style: "comment", Attr: hint},
		{Range: rng(1, 0, 1, 7), Attr: red},
		{Range: rng(2, 0, 2, 7), Style: "comment", Attr: &TextAttr{Fg: "#8b80a8", Italic: true}}, // hint と同じ値
		{Range: rng(3, 0, 3, 1), Style: "comment"},
	}}
	want := `{"buffer":2,"version":9,"styles":["keyword",{"style":"comment","attr":{"fg":"#8b80a8","italic":true}},{"attr":{"bg":"#FF0000"}},"comment"],` +
		`"data":[0,0,0,7,0,0,8,0,4,1,1,0,0,7,2,1,0,0,7,1,1,0,0,1,3]}`
	roundTrip(t, p, want)
	if got := p.JSONSize(); got != len(want) {
		t.Errorf("JSONSize = %d, want %d", got, len(want))
	}
	var back DecorationSetParams
	if err := json.Unmarshal([]byte(want), &back); err != nil {
		t.Fatal(err)
	}
	if back.Decorations[1].Attr != back.Decorations[3].Attr {
		t.Errorf("the decorations with the same styles entry do not share Attr")
	}
}

// TestDecorationSetJSONAttrErrors は、"#rrggbb" でない色と、名前でも色のオブジェクトでもない styles の項目を誤りにすることを確かめる。
func TestDecorationSetJSONAttrErrors(t *testing.T) {
	for _, st := range []string{
		`{"attr":{"fg":"red"}}`,
		`{"attr":{"bg":"#12345"}}`,
		`{"attr":{"sp":"#12345g"}}`,
		`{"attr":{"fg":1}}`,
		`1`,
		`["a"]`,
	} {
		var p DecorationSetParams
		if err := json.Unmarshal([]byte(`{"buffer":1,"version":1,"styles":[`+st+`],"data":[0,0,0,1,0]}`), &p); err == nil {
			t.Errorf("styles %s: Unmarshal succeeded with %+v, want an error", st, p)
		}
	}
}

// TestDecorationSetJSONPriority は、重ねる順（Decoration.Priority。FR-352）のある範囲を styles の項目の priority にし、
// 省いた（nil の）範囲は今までどおりの形（名前の文字列か、priority の無いオブジェクト）にし、0 は priority の 0 として書き、
// 読み戻せることを確かめる。同じ名前と色でも重ねる順が違えば（省いたのと 0 も）、表の別の項目にする。
func TestDecorationSetJSONPriority(t *testing.T) {
	white := &TextAttr{Fg: "#000000", Bg: "#ffffff"}
	p := DecorationSetParams{Buffer: 2, Version: 9, Decorations: []Decoration{
		{Range: rng(0, 0, 0, 7), Style: "keyword"},
		{Range: rng(0, 8, 0, 12), Style: "keyword", Priority: DecorationPriority(120)},
		{Range: rng(1, 0, 1, 7), Attr: white, Priority: DecorationPriority(150)},
		{Range: rng(2, 0, 2, 7), Attr: white},
		{Range: rng(3, 0, 3, 1), Attr: &TextAttr{Fg: "#000000", Bg: "#ffffff"}, Priority: DecorationPriority(150)}, // 3 番目と同じ組
		{Range: rng(3, 2, 3, 3), Style: "keyword", Priority: DecorationPriority(MaxDecorationPriority)},
		{Range: rng(4, 0, 4, 1), Style: "keyword", Priority: DecorationPriority(0)},
	}}
	want := `{"buffer":2,"version":9,"styles":["keyword",{"style":"keyword","priority":120},{"attr":{"fg":"#000000","bg":"#ffffff"},"priority":150},` +
		`{"attr":{"fg":"#000000","bg":"#ffffff"}},{"style":"keyword","priority":65535},{"style":"keyword","priority":0}],` +
		`"data":[0,0,0,7,0,0,8,0,4,1,1,0,0,7,2,1,0,0,7,3,1,0,0,1,2,0,2,0,1,4,1,0,0,1,5]}`
	roundTrip(t, p, want)
	if got := p.JSONSize(); got != len(want) {
		t.Errorf("JSONSize = %d, want %d", got, len(want))
	}
}

// TestDecorationSetValidate は、範囲の外の重ねる順と "#rrggbb" でない直の色を断り、省いたのと 0 と最大の値を受け付けることを確かめる。
//
// req: FR-352
func TestDecorationSetValidate(t *testing.T) {
	ok := []Decoration{
		{Range: rng(0, 0, 0, 1), Style: "a"},
		{Range: rng(0, 0, 0, 1), Style: "a", Priority: DecorationPriority(0)},
		{Range: rng(0, 0, 0, 1), Style: "a", Priority: DecorationPriority(MaxDecorationPriority)},
		{Range: rng(0, 0, 0, 1), Attr: &TextAttr{Bg: "#ff0000"}},
	}
	if err := (&DecorationSetParams{Decorations: ok}).Validate(); err != nil {
		t.Errorf("Validate(%+v) = %v, want nil", ok, err)
	}
	for _, d := range []Decoration{
		{Range: rng(0, 0, 0, 1), Priority: DecorationPriority(-1)},
		{Range: rng(0, 0, 0, 1), Priority: DecorationPriority(70000)},
		{Range: rng(0, 0, 0, 1), Attr: &TextAttr{Fg: "red"}},
	} {
		p := DecorationSetParams{Decorations: append(slices.Clone(ok), d)}
		if err := p.Validate(); err == nil {
			t.Errorf("Validate(%+v) = nil, want an error", d)
		}
	}
}

// TestDecorationSetJSONPriorityErrors は、0 から MaxDecorationPriority までの整数でない重ねる順を、通知の全体の誤りにすることを確かめる
// （色の誤りと同じ扱い）。
//
// req: FR-352
func TestDecorationSetJSONPriorityErrors(t *testing.T) {
	for _, st := range []string{
		`{"style":"a","priority":-1}`,
		`{"style":"a","priority":65536}`,
		`{"style":"a","priority":1.5}`,
		`{"style":"a","priority":"150"}`,
		`{"style":"a","priority":99999999999999999999}`,
	} {
		var p DecorationSetParams
		if err := json.Unmarshal([]byte(`{"buffer":1,"version":1,"styles":[`+st+`],"data":[0,0,0,1,0]}`), &p); err == nil {
			t.Errorf("styles %s: Unmarshal succeeded with %+v, want an error", st, p)
		}
	}
	// 0 は省いたのと区別して 0 として読む。
	var p DecorationSetParams
	if err := json.Unmarshal([]byte(`{"buffer":1,"version":1,"styles":[{"style":"a","priority":0},{"style":"a"}],"data":[0,0,0,1,0,0,0,0,1,1]}`), &p); err != nil {
		t.Fatal(err)
	}
	want := []Decoration{{Range: rng(0, 0, 0, 1), Style: "a", Priority: DecorationPriority(0)}, {Range: rng(0, 0, 0, 1), Style: "a"}}
	if !reflect.DeepEqual(p.Decorations, want) {
		t.Errorf("Decorations = %+v, want %+v", p.Decorations, want)
	}
}

// TestVirtualTextSetValidate は、virtualText/set の置き方と色の検査を確かめる。
func TestVirtualTextSetValidate(t *testing.T) {
	ok := []VirtualTextSetParams{
		{},
		{VirtualTexts: []VirtualText{
			{Position: Position{Line: 1, Byte: 2}, Placement: VirtualTextInline, Chunks: []VirtualTextChunk{{Text: ": int", Attr: &TextAttr{Fg: "#8b80a8"}}}},
			{Placement: VirtualTextEOL, Chunks: []VirtualTextChunk{{Text: "x", Style: "comment"}}},
			{Placement: VirtualTextOverlay},
			{Placement: VirtualTextOverlay, Offset: 4, HLMode: VirtualTextCombine},
			{Placement: VirtualTextEOL, HLMode: VirtualTextReplace},
		}},
	}
	for _, p := range ok {
		if err := p.Validate(); err != nil {
			t.Errorf("Validate(%+v) = %v, want nil", p, err)
		}
	}
	bad := []VirtualTextSetParams{
		{VirtualTexts: []VirtualText{{Placement: "right_align"}}},
		{VirtualTexts: []VirtualText{{}}},
		{VirtualTexts: []VirtualText{{Placement: VirtualTextEOL, Chunks: []VirtualTextChunk{{Text: "x", Attr: &TextAttr{Bg: "#ff00"}}}}}},
		{VirtualTexts: []VirtualText{{Placement: VirtualTextOverlay, Offset: -1}}},
		{VirtualTexts: []VirtualText{{Placement: VirtualTextInline, Offset: 1}}},
		{VirtualTexts: []VirtualText{{Placement: VirtualTextOverlay, HLMode: "blend"}}},
	}
	for _, p := range bad {
		if err := p.Validate(); err == nil {
			t.Errorf("Validate(%+v) = nil, want an error", p)
		}
	}
	roundTrip(t, VirtualTextSetParams{Buffer: 1, Version: 2, VirtualTexts: []VirtualText{
		{Position: Position{Line: 0, Byte: 3}, Placement: VirtualTextInline, Chunks: []VirtualTextChunk{{Text: "a", Style: "comment", Attr: &TextAttr{Bold: true}}}},
	}}, `{"buffer":1,"version":2,"virtualTexts":[{"position":{"line":0,"byte":3},"placement":"inline","chunks":[{"text":"a","style":"comment","attr":{"bold":true}}]}]}`)
	roundTrip(t, VirtualTextSetParams{Buffer: 1, Version: 2, VirtualTexts: []VirtualText{
		{Position: Position{Line: 5}, Placement: VirtualTextOverlay, Offset: 4, HLMode: VirtualTextCombine, Chunks: []VirtualTextChunk{{Text: "║", Style: "chunk"}}},
	}}, `{"buffer":1,"version":2,"virtualTexts":[{"position":{"line":5,"byte":0},"placement":"overlay","chunks":[{"text":"║","style":"chunk"}],"offset":4,"hlMode":"combine"}]}`)
}

// TestGutterSetValidate は、gutter/set の範囲と色の検査と、JSON の形を確かめる。
func TestGutterSetValidate(t *testing.T) {
	ok := []GutterSetParams{
		{},
		{Highlights: []GutterHighlight{
			{StartLine: 0, EndLine: 0},
			{StartLine: 3, EndLine: 7, Number: &GutterStyle{Style: "chunk.linenr", Attr: &TextAttr{Bg: "#123456"}}},
		}},
	}
	for _, p := range ok {
		if err := p.Validate(); err != nil {
			t.Errorf("Validate(%+v) = %v, want nil", p, err)
		}
	}
	bad := []GutterSetParams{
		{Highlights: []GutterHighlight{{StartLine: -1, EndLine: 0}}},
		{Highlights: []GutterHighlight{{StartLine: 3, EndLine: 2}}},
		{Highlights: []GutterHighlight{{StartLine: 0, EndLine: 1, Number: &GutterStyle{Attr: &TextAttr{Fg: "red"}}}}},
		{Highlights: []GutterHighlight{{StartLine: 0, EndLine: 1, Number: &GutterStyle{Attr: &TextAttr{Bg: "#12345"}}}}},
	}
	for _, p := range bad {
		if err := p.Validate(); err == nil {
			t.Errorf("Validate(%+v) = nil, want an error", p)
		}
	}
	roundTrip(t, GutterSetParams{Buffer: 1, Version: 2, Highlights: []GutterHighlight{
		{StartLine: 3, EndLine: 7, Number: &GutterStyle{Style: "chunk.linenr", Attr: &TextAttr{Bold: true}}},
	}}, `{"buffer":1,"version":2,"highlights":[{"startLine":3,"endLine":7,"number":{"style":"chunk.linenr","attr":{"bold":true}}}]}`)
}
