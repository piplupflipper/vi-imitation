package editor

import (
	"strings"
	"testing"

	"github.com/piplupflipper/vi-imitation/internal/complete"
)

// matchCand は、filterAfterTyping に渡す、答えの候補の名前と絞り込みの文字列（空なら名前）である。
type matchCand struct{ label, filter string }

// filterAfterTyping は、インサートモードの補完の規則（insertCompleteOptions）で、中身 asked の末尾で問い合わせた答え cands
// （範囲は start から asked の末尾まで）を当て、続けて typed を 1 文字ずつ打ち足した後の一覧の名前を , でつないで返す。
// 打ち足す文字は語の文字だけにする（言語サーバーへ問い直さず、本体の絞り込みだけで出す場面。FR-422）。
func filterAfterTyping(t *testing.T, asked string, start int, cands []matchCand, typed string) string {
	t.Helper()
	s := complete.New(insertCompleteOptions, asked, len(asked))
	s.Request(asked, len(asked), func(uint64) (func(), bool) { return nil, true })
	if !s.Settle(s.Seq()) {
		t.Fatal("答えを受けない")
	}
	var items []complete.Item
	for _, c := range cands {
		items = append(items, complete.Item{Label: c.label, Filter: c.filter, Start: start, End: len(asked)})
	}
	s.Apply(asked, len(asked), items, false)
	text := asked
	for _, r := range typed {
		text += string(r)
		if f, _ := s.AfterKey(text, len(text), true); f != complete.FollowFiltered {
			t.Fatalf("%q の後: 問い直さずに絞り込むはずが %v", text, f)
		}
	}
	var out []string
	for _, it := range s.Menu().Items {
		out = append(out, it.Label)
	}
	return strings.Join(out, ",")
}

// vtsls は "document." の直後の問い合わせに、置き換える範囲が "." を含み、絞り込みの文字列が "." で始まる候補を答える。
// その後に打ち足した "bo" と "ch" で、"." の後ろの最初の文字が違う候補（ATTRIBUTE_NODE、match）を出さない（#686）。
// "." で始まらない、ほかの言語サーバーの形（gopls の fmt.Pr、pyright の os.pa と辞書のキー）の一覧は変わらない。
//
// req: FR-422
func TestInsertCompleteMatchAfterDot(t *testing.T) {
	tests := []struct {
		name, asked string
		start       int
		cands       []matchCand
		typed, want string
	}{
		{
			name: "vtsls document.bo", asked: "document.", start: 8,
			cands: []matchCand{{"activeElement", ".activeElement"}, {"ATTRIBUTE_NODE", ".ATTRIBUTE_NODE"}, {"body", ".body"}, {"bgColor", ".bgColor"}},
			// bgColor は、b の後ろに o が現れるので合う（直す前から合う）。
			typed: "bo", want: "body,bgColor",
		},
		{
			name: "vtsls s.ch", asked: "s.", start: 1,
			cands: []matchCand{{"at", ".at"}, {"charAt", ".charAt"}, {"match", ".match"}, {"matchAll", ".matchAll"}, {"search", ".search"}},
			typed: "ch", want: "charAt",
		},
		{
			name: "gopls fmt.Pr", asked: "fmt.", start: 4,
			cands: []matchCand{{"Errorf", ""}, {"Print", ""}, {"Printf", ""}, {"Println", ""}, {"Sprint", ""}},
			typed: "Pr", want: "Print,Printf,Println",
		},
		{
			name: "pyright os.pa", asked: "os.", start: 3,
			cands: []matchCand{{"path", ""}, {"pardir", ""}, {"getpid", ""}, {"spawnv", ""}},
			typed: "pa", want: "path,pardir",
		},
		{
			name: `pyright d["ke`, asked: `d["`, start: 2,
			cands: []matchCand{{`"keyname"`, ""}, {`"other"`, ""}, {`"kite"`, ""}},
			typed: "ke", want: `"keyname","kite"`,
		},
		{
			// 引用符も語の文字でないので除く。引用符の後ろの最初の文字が違うキー（"fake"）は、直す前は合っていたが、合わなくなる。
			name: `pyright d["ke の "fake"`, asked: `d["`, start: 2,
			cands: []matchCand{{`"keyname"`, ""}, {`"fake"`, ""}},
			typed: "ke", want: `"keyname"`,
		},
	}
	for _, tt := range tests {
		if got := filterAfterTyping(t, tt.asked, tt.start, tt.cands, tt.typed); got != tt.want {
			t.Errorf("%s: 一覧 = %q, want %q", tt.name, got, tt.want)
		}
	}
}
