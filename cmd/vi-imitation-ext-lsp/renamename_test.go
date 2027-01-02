package main

import (
	"math/rand/v2"
	"strings"
	"testing"

	"github.com/piplupflipper/vi-imitation/internal/buffer"
	editorcmd "github.com/piplupflipper/vi-imitation/internal/command"
	"github.com/piplupflipper/vi-imitation/internal/editcmd"
	"github.com/piplupflipper/vi-imitation/internal/input"
)

// renameQuery は、本体の State から、名前の変更の操作の問い合わせだけを受け取る。ほかの問い合わせは来ない。
type renameQuery struct {
	editorcmd.Extensions
	got []editorcmd.ActionQuery
}

func (q *renameQuery) Action(_ editcmd.Ref, b *buffer.Buffer, a editorcmd.ActionQuery, _ editorcmd.QueryInfo) (buffer.Transaction, error) {
	q.got = append(q.got, a)
	return buffer.Transaction{BaseVersion: b.Version()}, nil
}

// typeRename は、line の at にカーソルを置いて <leader>ln を打ち、コマンドラインに入った名前 name を返す。
// 続けて <CR> を打ち、問い合わせで渡る新しい名前とカーソルの位置を返す。ops は本体の操作の表、km は本体の既定のキーマップである。
func typeRename(t *testing.T, ops *editorcmd.Operations, km *input.Keymap, line string, at int) (name string, query editorcmd.ActionQuery) {
	t.Helper()
	q := &renameQuery{}
	s := editorcmd.New(buffer.New(line+"\n"), input.NewParser(km), ops)
	s.Extensions = q
	s.Ex.ExtCommand = func(id string) (string, bool) { return "lsp", id == "rename" }
	s.SetCursor(buffer.Position{Byte: at})
	feed := func(keys string) {
		for _, k := range editcmd.MustParseKeys(keys) {
			if r := s.Feed(k); r.Err != nil {
				t.Fatalf("%q の %d で %s: %v", line, at, keys, r.Err)
			}
		}
	}
	feed("<Space>ln")
	name, ok := strings.CutPrefix(s.CommandLine(), "rename ")
	if !ok {
		t.Fatalf("%q の %d: コマンドライン = %q", line, at, s.CommandLine())
	}
	feed("<CR>")
	if len(q.got) != 1 {
		t.Fatalf("%q の %d: 問い合わせ = %+v, want 1 件", line, at, q.got)
	}
	return name, q.got[0]
}

// 本体が <leader>ln でコマンドラインに入れる名前（internal/command/target の IdentifierAt）と、この拡張機能が今の名前とみなす名前（wordAt）は、
// 同じ取り方である。2 つが違うと、名前を直さずに <CR> を打ったときに「同じ名前」の判定に当たらず、名前が変わる（PR #1078 のレビューの必須 1）。
//
// 決めた行と、無作為に作った行（多バイト文字、結合文字、記号を含む）のすべての文字の位置で、次を確かめる。
//   - 入った名前は、拡張機能の取る名前と同じである。名前が入らないのは、カーソルが識別子の文字の上に無いときだけである
//   - 直さずに <CR> を打つと、拡張機能には今の名前と同じ新しい名前が渡る（rename は問い合わせずに終わる。TestRenameSameName）
//
// req: FR-520
func TestRenameUnchangedName(t *testing.T) {
	ops, err := editorcmd.NewOperations()
	if err != nil {
		t.Fatal(err)
	}
	km := input.DefaultKeymap(ops.Table())
	check := func(line string) {
		t.Helper()
		for at, r := range line {
			name, q := typeRename(t, ops, km, line, at)
			cur := q.Cursor.Byte // 結合文字の途中を指した位置は、State が文字の先頭へ寄せることがある
			if cur == at && name == "" && (r == '_' || wordAt(string(r), 0) != "") {
				t.Errorf("%q の %d（%q）: 識別子の上なのに名前が入らない", line, at, r)
			}
			if name == "" {
				continue
			}
			if ext := wordAt(line, cur); name != ext || strings.TrimSpace(q.Text) != ext {
				t.Errorf("%q の %d（%q）: 入った名前 %q、渡った名前 %q、拡張機能の名前 %q", line, at, r, name, q.Text, ext)
			}
		}
	}

	for _, line := range []string{
		"func test顧客の一覧() {}", "def test_正常系の場合():", "x := fooBar(1)", "カナ漢字かなABC１２３", "が\u3099く = か\u3099く",
		"$store.count", "this.#priv", "<my-box>", "é_e\u0301a", "a.b", "_", "  名前",
	} {
		check(line)
	}

	parts := []string{
		"a", "Z", "_", "0", "9", "é", "ß", "漢", "字", "か", "ナ", "ー", "한", "я", "１", "٣", "²", "Ⅷ", "ª", "𝒳", "𠮷",
		"\u3099", "\u0301", "\u200d", "\ufe0f", "😀", " ", "\t", "　", ".", "(", ")", "-", "$", "#", "|", "\"", "\\", "<", "、", "・",
	}
	rng := rand.New(rand.NewPCG(726, 1078)) //nolint:gosec // 再現できる無作為な行を作るためで、暗号の用途ではない
	for range 3000 {
		var sb strings.Builder
		for range 1 + rng.IntN(10) {
			sb.WriteString(parts[rng.IntN(len(parts))])
		}
		check(sb.String())
	}
}
