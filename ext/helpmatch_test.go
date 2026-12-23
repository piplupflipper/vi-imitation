package ext

import (
	"slices"
	"strings"
	"testing"
)

// ヘルプの語の絞り込みは、語そのもの、説明の文か別の言い方の全体、先頭、途中、間に少しだけ他の文字を挟んだものの順に並べ、
// 同じよさなら渡した順にする。文の中に離れて現れるだけの文字には当てない。
//
// req: FR-461
func TestMatchHelpWords(t *testing.T) {
	words := []ListHelpWord{
		{Word: ":write", Kind: HelpKindCommand, Description: "バッファを書き出す", Keywords: []string{"保存", "ファイルを保存"}},
		{Word: ":wq", Kind: HelpKindCommand, Description: "書き出してタブを閉じる", Keywords: []string{"保存して閉じる"}},
		{Word: "D", Kind: HelpKindKey, Description: "行の末尾まで消す（n）。選んだ行を消す（v）"},
		{Word: "cc", Kind: HelpKindKey, Description: "行を消して入力する（n）"},
		{Word: "dd", Kind: HelpKindKey, Description: "行を消す（n）"},
		{Word: "z", Kind: HelpKindKey, Description: "続くキーは zb、zt、zz"},
		{Word: "w", Kind: HelpKindKey, Description: "次の単語の先頭へ（nvo）"},
		{Word: "W", Kind: HelpKindKey, Description: "次の空白区切りの単語の先頭へ（nvo）"},
		{Word: "undo.persist", Kind: HelpKindOption, Description: "履歴を、保護した置き場に残し、存続させるか"},
		{Word: "保存する節", Kind: HelpKindSection, Description: "行を消す入力"},
	}
	for _, tt := range []struct{ query, want string }{
		{"行を消す", "dd D cc"},
		{"行 消す", "D dd"},
		{"行消す", "D dd"},
		{"保存", ":write :wq 保存する節"},
		{"入力", "cc"},
		{"w", "w W :write :wq"},
		{"W", "W w :write :wq"},
		{"WRITE", ":write"},
		// 語尾を外した形の全体の一致は、打ったとおりの形の途中の一致より先にする。
		{"保存する", ":write 保存する節 :wq"},
		{"保存したい", ":write :wq 保存する節"},
		{"保存する方法", ":write :wq 保存する節"},
		{"行を消したい", "cc dd D"},
		{"行を消すには", "dd cc D"},
		{"閉じたい", ":wq"},
		{"閉じ方", ":wq"},
		{"保存の方法", ":write :wq 保存する節"},
		// 打ち消しは、反対の操作に当てない。
		{"保存しない", ""},
		{"閉じない", ""},
		// 助詞の「へ」と「に」は同じである。
		{"単語の先頭に", "w W"},
		// 全体の一致が無ければ、助詞で区切り、部分のすべて、最後の部分だけ、最後を除いた残りの順に探す。
		{"バッファを保存", ":write :wq 保存する節"},
		{"タブを消す", "D dd"},
		{"タブの消し方", "cc"},
		{"単語を数えたい", "w W"},
		{"行を数える", ""},
		// 何をするかを決めない動詞は、区切った部分に数えない。
		{"バッファを使いたい", ":write"},
		// ひらがな 1 文字が余るところは、助詞でない。
		{"下がる", ""},
		{"write", ":write"},
		{":write", ":write"},
		{"wrte", ":write"},
		{"コマンド", ":write :wq"},
		{"zzzz", ""},
		{"　保存　閉じる", ":wq"},
	} {
		var got []string
		for _, m := range MatchHelpWords(words, tt.query) {
			got = append(got, words[m.Index].Word)
			fields := words[m.Index].SearchFields()
			for _, s := range m.Spans {
				if s.Start < 0 || s.End <= s.Start || s.End > len(fields[s.Field]) || !strings.Contains(string(helpRunes(tt.query)), string(helpRunes(fields[s.Field][s.Start:s.End]))) {
					t.Errorf("%q: %s の一致の範囲 %+v（%q）", tt.query, words[m.Index].Word, s, fields[s.Field])
				}
			}
		}
		if s := strings.Join(got, " "); s != tt.want {
			t.Errorf("MatchHelpWords(%q) = %q, want %q", tt.query, s, tt.want)
		}
	}
	// 空の入力では、渡した順のまま返す。
	all := MatchHelpWords(words, " ")
	if len(all) != len(words) || !slices.IsSortedFunc(all, func(a, b HelpWordMatch) int { return a.Index - b.Index }) {
		t.Errorf("empty query = %+v", all)
	}
}
