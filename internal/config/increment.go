package config

import (
	"fmt"
	"slices"
	"strings"

	"github.com/tailscale/hujson"
)

// increment は、increment の値を読み、words の語の組を返す（基本設計 7 章。FR-478）。
//
// 値は words だけを持つオブジェクトで、words は、2 つ以上の語の文字列の配列（組）の配列である。
// words を書けば、既定の組（true と false）を置き換える。空の配列なら、どの語も切り替えない（nil でない空の列を返す）。
// words が無いか、配列でなければ nil（既定の組）を返す。
// 使えない組（語が 2 つ未満、文字列でない要素、空の語、改行を含む語、同じ語の重なり）は、誤りとして記録して除く。ほかの組は使う。
//
// req: FR-478
func (s *source) increment(v *hujson.Value) [][]string {
	obj, ok := s.object(v, "increment")
	if !ok {
		return nil
	}
	var words [][]string
	for _, m := range s.members(obj, "increment") {
		path := join("increment", m.name)
		if m.name != "words" {
			s.report(m.nameOff, "未知の項目 %s を無視する", path)
			continue
		}
		arr, ok := s.array(m.value, path)
		if !ok {
			continue
		}
		words = [][]string{}
		for i := range arr.Elements {
			if g, ok := s.wordGroup(&arr.Elements[i], fmt.Sprintf("%s の %d 番目の組", path, i+1)); ok {
				words = append(words, g)
			}
		}
	}
	return words
}

// wordGroup は、increment.words の組 1 つを読む。使えなければ、最初の誤りを記録して false を返す。path は誤りの文言に出す組の名前である。
func (s *source) wordGroup(v *hujson.Value, path string) ([]string, bool) {
	arr, ok := s.array(v, path)
	if !ok {
		return nil, false
	}
	if len(arr.Elements) < 2 {
		s.report(v.StartOffset, "%s は 2 つ以上の語にする。この組を使わない", path)
		return nil, false
	}
	var out []string
	for i := range arr.Elements {
		el := &arr.Elements[i]
		w, ok := s.str(el, path+"の語")
		if !ok {
			return nil, false
		}
		var reason string
		switch {
		case w == "":
			reason = "空の語がある"
		case strings.ContainsAny(w, "\r\n"):
			reason = fmt.Sprintf("改行を含む語 %q がある", w)
		case slices.Contains(out, w):
			reason = fmt.Sprintf("語 %q が重なっている", w)
		}
		if reason != "" {
			s.report(el.StartOffset, "%sに%s。この組を使わない", path, reason)
			return nil, false
		}
		out = append(out, w)
	}
	return out, true
}
