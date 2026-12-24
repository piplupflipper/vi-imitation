package editor

import "testing"

// 設定の increment.words の組は、どのバッファの <C-a> と <C-x> でも使い、バッファを移った後の . も同じ組で切り替える。
// 項目が無ければ true と false だけを、空なら何も切り替えない。
//
// req: FR-478
func TestIncrementWordsConfig(t *testing.T) {
	for _, tt := range []struct {
		name  string
		words [][]string
		want  string // a.txt と b.txt の中身を "|" でつないだもの
	}{
		{"既定", nil, "yes false|no true"},
		{"設定", [][]string{{"yes", "no"}}, "no true|yes false"},
		{"空", [][]string{}, "yes true|no false"}, // どちらの行にも対象が無く、. の対象も無い
	} {
		t.Run(tt.name, func(t *testing.T) {
			dir := writeFiles(t, map[string]string{"a.txt": "yes true\n", "b.txt": "no false\n"})
			h := start(t, Config{WorkDir: dir, IncrementWords: tt.words}, "a.txt")
			var got [2]string
			h.keys("<C-a>")
			h.settle()
			h.e.do(func() { got[0] = h.e.cur.buf.Text() })
			h.keys(":w<CR>:e b.txt<CR>.")
			h.settle()
			h.e.do(func() { got[1] = h.e.cur.buf.Text() })
			if s := got[0] + "|" + got[1]; s != tt.want {
				t.Errorf("%s, want %s", s, tt.want)
			}
		})
	}
}
