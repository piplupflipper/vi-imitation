package config

import (
	"reflect"
	"strings"
	"testing"
)

// increment.words は、語の組の列として読む。使えない組だけを位置付きの誤りにして除き、書いた値は（空でも）既定の組を置き換える。
//
// req: FR-478
func TestParseIncrementWords(t *testing.T) {
	for _, tt := range []struct {
		src  string
		want [][]string
		errs []string
	}{
		{`{}`, nil, nil},
		{`{"increment": {}}`, nil, nil},
		{`{"increment": {"words": []}}`, [][]string{}, nil},
		{`{"increment": {"words": [["true", "false"], ["&&", "||"], ["月", "火", "水"]]}}`, [][]string{{"true", "false"}, {"&&", "||"}, {"月", "火", "水"}}, nil},
		{`{"increment": {"words": [["on", "ON"]]}}`, [][]string{{"on", "ON"}}, nil},
		{`{"increment": 1}`, nil, []string{"1:15: increment は"}},
		{`{"increment": {"words": "true"}}`, nil, []string{"1:25: increment.words は配列にする"}},
		{`{"increment": {"word": []}}`, nil, []string{"1:16: 未知の項目 increment.word を無視する"}},
		{
			`{"increment": {"words": [["a"], ["b", ""], ["c", "d\n"], ["e", "f", "e"], ["g", 1], "h", ["i", "j"]]}}`,
			[][]string{{"i", "j"}},
			[]string{
				"1:26: increment.words の 1 番目の組 は 2 つ以上の語にする",
				"1:39: increment.words の 2 番目の組に空の語がある",
				"1:50: increment.words の 3 番目の組に改行を含む語",
				`1:69: increment.words の 4 番目の組に語 "e" が重なっている`,
				"1:81: increment.words の 5 番目の組の語 は文字列にする",
				"1:85: increment.words の 6 番目の組 は配列にする",
			},
		},
	} {
		cfg, errs := Parse("config.jsonc", []byte(tt.src))
		if !reflect.DeepEqual(cfg.IncrementWords, tt.want) {
			t.Errorf("%s: IncrementWords = %q, want %q", tt.src, cfg.IncrementWords, tt.want)
		}
		if len(errs) != len(tt.errs) {
			t.Errorf("%s: errs = %v, want %d 件", tt.src, errs, len(tt.errs))
			continue
		}
		for i, want := range tt.errs {
			if got := errs[i].Error(); !strings.HasPrefix(got, "config.jsonc:"+want) {
				t.Errorf("%s: %d 番目の誤り = %s, want %s で始まる", tt.src, i+1, got, want)
			}
		}
	}
}
