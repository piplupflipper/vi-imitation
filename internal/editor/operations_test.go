package editor

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/piplupflipper/vi-imitation/internal/editcmd"
	"github.com/piplupflipper/vi-imitation/internal/input"
)

// 本体の既定のキーの表が指す操作は、どれも宣言がある（無ければ、キーマップを作るときに panic する）。
// 宣言された操作は、既定のキーが無くても（yank-line など）、設定の keymap に書けて、操作の ID の一覧に出る。
// 利用者に見せない操作（見比べの do と dp）は、どちらにも出ない。
func TestOperations(t *testing.T) {
	km, errs := input.DefaultKeymapLeader(Operations(), nil)
	if len(errs) > 0 {
		t.Errorf("既定のキーマップの誤り: %v", errs)
	}
	keyed := map[string]bool{}
	for _, b := range km.Bindings() {
		keyed[b.Ref.ID] = true
	}
	actions := input.Actions(Operations())
	var unkeyed, internal []string
	for _, op := range Operations().All() {
		listed := slices.ContainsFunc(actions, func(a input.Action) bool { return a.ID == op.ID })
		if listed == op.Internal {
			t.Errorf("操作 %s: 一覧にある = %v, 利用者に見せない = %v", op.ID, listed, op.Internal)
		}
		mode := input.MapNormal
		for ; op.Modes&mode == 0; mode <<= 1 {
		}
		if _, err := input.UserBinding(Operations(), mode, editcmd.MustParseKeys("<F2>"), op.ID); (err == nil) == op.Internal {
			t.Errorf("操作 %s を設定の keymap に書く: err = %v, 利用者に見せない = %v", op.ID, err, op.Internal)
		}
		switch {
		case op.Internal:
			internal = append(internal, op.ID)
		case !keyed[op.ID]:
			unkeyed = append(unkeyed, op.ID)
		}
	}
	if want := []string{"yank-line", "insert.delete-to-line-end", "insert.delete-prev-word", "insert.delete-to-line-start"}; !slices.Equal(unkeyed, want) {
		t.Errorf("既定のキーの無い操作 = %q, want %q", unkeyed, want)
	}
	if want := []string{input.DiffObtainID, input.DiffPutID}; !slices.Equal(internal, want) {
		t.Errorf("利用者に見せない操作 = %q, want %q（Parser が作る操作）", internal, want)
	}
}

// 本体のどの操作と、Parser が先に読むどのキーも、用途の分類（internal/input の purposes）にちょうど 1 回ある。
// 操作を足したら、purposes にも ID を書く。操作に無い ID は、打ち間違いか、消した操作の消し忘れである。
//
// req: FR-463
func TestPurposes(t *testing.T) {
	known := map[string]bool{}
	for _, a := range input.Actions(Operations()) {
		known[a.ID] = true
	}
	for _, k := range input.ParserKeys() {
		known[k.Keys] = true
	}
	for id := range known {
		if _, _, ok := input.PurposeOf(id); !ok {
			t.Errorf("操作 %q に用途の分類が無い（purpose.go の purposes に書く）", id)
		}
	}
	seen := map[string]bool{}
	for _, id := range input.PurposeIDs() {
		if !known[id] {
			t.Errorf("分類の %q は、本体の操作にも Parser が先に読むキーにも無い", id)
		}
		if seen[id] {
			t.Errorf("操作 %q が、分類の 2 か所にある", id)
		}
		seen[id] = true
	}
	names := input.PurposeNames()
	slices.Sort(names)
	if names[0] == "" || len(slices.Compact(slices.Clone(names))) != len(names) {
		t.Errorf("分類の名前が空か重なっている: %q", names)
	}
}

// actionIDTable は、docs/usage.md の「操作の ID の一覧」の表（Markdown）を、input.Actions から作って返す。
func actionIDTable() string {
	kinds := map[input.BindingKind]string{
		input.BindMotion: "モーション", input.BindOperator: "オペレーター", input.BindTextObject: "テキストオブジェクト", input.BindAction: "操作",
	}
	var sb strings.Builder
	sb.WriteString("| ID | 種類 | モード | 説明 |\n|---|---|---|---|\n")
	for _, a := range input.Actions(Operations()) {
		var modes []string
		for _, m := range []input.MapMode{input.MapNormal, input.MapVisual, input.MapInsert} {
			if a.Modes&m != 0 {
				modes = append(modes, "`"+input.ModeName(m)+"`")
			}
		}
		fmt.Fprintf(&sb, "| `%s` | %s | %s | %s |\n", a.ID, kinds[a.Kind], strings.Join(modes, "、"),
			strings.ReplaceAll(a.Description, "|", `\|`))
	}
	return sb.String()
}

// 操作の ID の一覧（docs/usage.md の「操作の ID の一覧」）が、input.Actions と同じである。
// 説明文などの宣言は internal/command と internal/input に分かれているので、両方を import できるこのパッケージで確かめる。
// 本文は docs/usage/ のファイルに分けてあるので、印のあるファイルを探す。
// ずれたら、失敗の文言に出す表で、文言が指すファイルの印の間を置き換える。
//
// req: FR-126
func TestActionIDDoc(t *testing.T) {
	const begin, end = "<!-- action-ids:begin -->\n", "<!-- action-ids:end -->"
	paths, err := filepath.Glob("../../docs/usage/*.md")
	if err != nil {
		t.Fatal(err)
	}
	var file, rest string // 始まりの印のあるファイルと、印の後の本文
	for _, p := range paths {
		data, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		_, after, ok := strings.Cut(string(data), begin)
		if !ok {
			continue
		}
		if file != "" {
			t.Fatalf("%q が %s と docs/usage/%s にある", begin, file, filepath.Base(p))
		}
		file, rest = "docs/usage/"+filepath.Base(p), after
	}
	if file == "" {
		t.Fatalf("docs/usage/ のファイルに %q が無い", begin)
	}
	got, _, ok := strings.Cut(rest, end)
	if !ok {
		t.Fatalf("%s に %q が無い", file, end)
	}
	if want := actionIDTable(); got != want {
		t.Errorf("%s の操作の ID の一覧が操作の表とずれている。印の間を次の表に置き換える:\n%s", file, want)
	}
	seen := map[string]bool{}
	for _, a := range input.Actions(Operations()) {
		if a.Description == "" || a.Modes == 0 {
			t.Errorf("%s: %+v", a.ID, a)
		}
		if seen[a.ID+a.Kind.String()] {
			t.Errorf("%s (%v) が 2 件ある", a.ID, a.Kind)
		}
		seen[a.ID+a.Kind.String()] = true
	}
}
