package input

import (
	"slices"
	"testing"
)

// 本体の操作の表のどの行の操作と、Parser が先に読むどのキーも、用途の分類（purposes）にちょうど 1 回ある。
// 操作の表に行を足したら、purposes にも ID を書く。表に無い ID は、打ち間違いか、消した操作の消し忘れである。
//
// req: FR-463
func TestPurposes(t *testing.T) {
	known := map[string]bool{}
	for _, tb := range builtinTables {
		for _, s := range tb.specs {
			known[s.id] = true
		}
	}
	for _, s := range slices.Concat(providerKeys, previewKeys, viewChildKeys) {
		known[s.id] = true
	}
	for _, k := range ParserKeys() {
		known[k.Keys] = true
	}
	for id := range known {
		if _, _, ok := PurposeOf(id); !ok {
			t.Errorf("操作 %q に用途の分類が無い（purpose.go の purposes に書く）", id)
		}
	}
	names, seen := map[string]bool{}, map[string]string{}
	for i, p := range purposes {
		if p.name == "" || names[p.name] {
			t.Errorf("purposes[%d] の名前 %q が空か重なっている", i, p.name)
		}
		names[p.name] = true
		for _, id := range p.ids {
			if !known[id] {
				t.Errorf("分類 %s の %q は、本体の操作の表にも Parser が先に読むキーにも無い", p.name, id)
			}
			if first, ok := seen[id]; ok {
				t.Errorf("操作 %q が、分類 %s と %s の 2 か所にある", id, first, p.name)
			}
			seen[id] = p.name
		}
	}
}
