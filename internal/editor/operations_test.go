package editor

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/piplupflipper/vi-imitation/internal/input"
)

// 実装を持つパッケージが登録した操作（internal/command の operationRows）は、どれも、internal/input の既定のキーの表に行を持ち
// （既定のキーの無い操作も、キーの列が空の行を持つ）、用途の分類を持つ。行が無いと、設定の keymap に書けず、操作の ID の一覧にも出ない。
// 既定のキーの表が指す操作は、どれも宣言がある（無ければ、キーマップと一覧を作るときに panic する）。
func TestOperations(t *testing.T) {
	if _, errs := input.DefaultKeymapLeader(Operations(), nil); len(errs) > 0 {
		t.Errorf("既定のキーマップの誤り: %v", errs)
	}
	actions := input.Actions(Operations())
	for _, op := range Operations().All() {
		if op.Internal { // 利用者に見せない操作は、一覧にも分類にも無い
			continue
		}
		if !slices.ContainsFunc(actions, func(a input.Action) bool { return a.ID == op.ID }) {
			t.Errorf("操作 %s の行が、internal/input の既定のキーの表に無い", op.ID)
		}
		if _, _, ok := input.PurposeOf(op.ID); !ok {
			t.Errorf("操作 %s に用途の分類が無い（internal/input の purposes に書く）", op.ID)
		}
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
