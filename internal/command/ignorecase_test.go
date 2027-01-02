package command

import (
	"strings"
	"testing"

	"github.com/piplupflipper/vi-imitation/internal/command/target"
	"github.com/piplupflipper/vi-imitation/internal/editcmd"
	"github.com/piplupflipper/vi-imitation/internal/option"
)

// setupCase は、text（"|" がカーソル）を開き、設定の search.ignoreCase と search.smartCase を ignore と smart に、
// search.showCount を真にした State を返す。
func setupCase(t *testing.T, text string, ignore, smart bool) *State {
	t.Helper()
	s := setup(t, text)
	s.Ex.Options = &toggleOptions{vals: map[string]option.Value{
		option.SearchIgnoreCase: option.BoolValue(ignore), option.SearchSmartCase: option.BoolValue(smart),
		option.SearchShowCount: option.BoolValue(true),
	}}
	return s
}

// /、?、n、N、* の後の n と空のパターンの移り先と一致の件数が、設定の search.ignoreCase と search.smartCase に従う。
// * と # が決めたパターンは search.smartCase を見ず、/<Up> で呼び出して決めたパターンは打ったパターンと同じ扱いになる。
// 設定は使うたびに読むので、変えた後の n は新しい値に従う（件数も数え直す）。
// 移り先の期待値は、2026-12-24 に Vim 9.1 と Neovim 0.12.5 で確かめた。* は、本体では移らない（FR-139）ので n を足して確かめた。
//
// req: FR-474, FR-475, FR-476
func TestSearchIgnoreCase(t *testing.T) {
	const text = "|Foo\nfoo\nFOO\nFoo"
	for _, tt := range []struct {
		name          string
		ignore, smart bool
		keys          string
		cursor        string
		count         string // 最後に出した件数
	}{
		{"既定は区別する", false, false, "/foo<CR>", "1:0", "[1/1]"},
		{"smartCase だけでは区別する", false, true, "/foo<CR>n", "1:0", "W [1/1]"},
		{"小文字だけ", true, true, "/foo<CR>n", "2:0", "[3/4]"},
		{"大文字あり", true, true, "/Foo<CR>", "3:0", "[2/2]"},
		{"大文字ありの ?", true, true, "j?Foo<CR>", "0:0", "[1/2]"},
		{"smartCase が偽", true, false, "/Foo<CR>", "1:0", "[2/4]"},
		{"記法の中の大文字", true, true, `/\Soo<CR>`, "1:0", "[2/4]"},
		{"(?-i) で区別する", true, true, "/(?-i)foo<CR>", "1:0", "[1/1]"},
		{"(?i) で区別しない", false, false, "/(?i)Foo<CR>", "1:0", "[2/4]"},
		{"* の件数", true, true, "*", "0:0", "[1/4]"},
		{"* の後の n", true, true, "*n", "1:0", "[2/4]"},
		{"* の後の n と N", true, true, "*nnN", "1:0", "[2/4]"},
		{"# の後の n", true, true, "#n", "3:0", "W [4/4]"},
		{"* の後の /<CR>", true, true, "*/<CR>", "1:0", "[2/4]"},
		{"* の後の /<CR> の後の n", true, true, "*/<CR>n", "2:0", "[3/4]"},
		{"* の後の ?<CR>", true, true, "*?<CR>", "3:0", "W [4/4]"},
		{"* の後の /<Up><CR>", true, true, "*/<Up><CR>", "3:0", "[2/2]"},
		{"* の後に同じパターンを打つ", true, true, `*/\bFoo\b<CR>`, "3:0", "[2/2]"},
		{"打ったパターンの後の *", true, true, `/\bFoo\b<CR>gg*n`, "1:0", "[2/4]"},
		{"* の後の :s// の後の n", true, true, "*:s//Foo/<CR>n", "1:0", "[2/4]"},
		{"* でも ignoreCase が偽なら区別する", false, true, "*n", "3:0", "[2/2]"},
		{"/ の後に ignoreCase を偽にする", true, true, "/foo<CR>:set noignorecase<CR>n", "1:0", "W [1/1]"},
		{"/ の後に smartCase を偽にする", true, true, "/Foo<CR>gg:set nosmartcase<CR>n", "1:0", "[2/4]"},
		{"* の後に ignoreCase を偽にする", true, true, "*:set noic<CR>n", "3:0", "[2/2]"},
		{"/ の後に ignoreCase を真にする", false, false, "/foo<CR>:set ic<CR>n", "2:0", "[3/4]"},
		{":s の i は n に残らない", true, true, ":s/Foo/Foo/i<CR>n", "3:0", "[2/2]"},
		{":s の I は n に残らない", true, true, "j:s/foo/foo/I<CR>n", "2:0", "[3/4]"},
	} {
		s := setupCase(t, text, tt.ignore, tt.smart)
		m := lastMessage(s, tt.keys)
		if got := s.Cursor().String(); got != tt.cursor || m.Count != tt.count {
			t.Errorf("%s（%s）: cursor = %s, 件数 = %q, want %s, %q", tt.name, tt.keys, got, m.Count, tt.cursor, tt.count)
		}
		if strings.Contains(m.Text, "(?i)") != strings.Contains(tt.keys, "(?i)") {
			t.Errorf("%s: 通知 = %q", tt.name, m.Text)
		}
	}
}

// * が決めたパターンの扱いは、ドットリピートとマクロの再生でも落ちない。
// d/<CR> は空のパターンを * のパターンで埋めて値に残すので、その扱いも値に残す。
// 期待値は、2026-12-24 に Vim 9.1 と Neovim 0.12.5 で確かめた（* の後に 1 行目へ戻して同じキーを打った）。
//
// req: FR-476
func TestSearchIgnoreCaseRepeat(t *testing.T) {
	const text = "|Foo a\nfoo b\nFOO c\nFoo d"
	for _, tt := range []struct{ keys, want string }{
		{"*dn", "foo b\nFOO c\nFoo d"},
		{"*dn.", "FOO c\nFoo d"},
		{"*d/<CR>", "foo b\nFOO c\nFoo d"},
		{"*d/<CR>.", "FOO c\nFoo d"},
		{"d/Foo<CR>", "Foo d"},
		// 打ったパターンの値は、後で * を打っても打ったパターンのままである。. は区別して探すので Foo d に当たらず、何も消さない。
		{"/zzz<CR>d/FOO<CR>*.", "FOO c\nFoo d"},
		{"qadnq*@a", "foo b\nFOO c\nFoo d"},
		{"*qad/<CR>q@a", "FOO c\nFoo d"},
		{"*qad/<CR>q@a.", "Foo d"},
	} {
		s := setupCase(t, text, true, true)
		feedKeys(s, tt.keys)
		if got := s.buf.Text(); got != tt.want {
			t.Errorf("%s: text = %q, want %q", tt.keys, got, tt.want)
		}
	}
}

// * が決めたパターンの扱いは、同じ Shared を使うバッファと client の間で共有し、待ちを挟んで続ける処理が持つ値（repeatWork）にも入る。
//
// req: FR-58, FR-476
func TestSearchIgnoreCaseTakeOver(t *testing.T) {
	const text = "|Foo\nfoo\nFOO\nFoo"
	a, b := setupCase(t, text, true, true), setupCase(t, text, true, true)
	b.Attach(a.Shared)
	feedKeys(a, "*")
	feedKeys(b, "n")
	if got := b.Cursor().String(); got != "1:0" {
		t.Errorf("引き継いだ後の n = %s, want 1:0", got)
	}

	// 止めた処理がある間に、別の client の操作で直前のパターンが替わっても、続きは * のパターンを使う。
	held := a.confirmed.newWork()
	feedKeys(b, "/FOO<CR>")
	if a.LastSearch().Word {
		t.Error("打ったパターンを共有したのに Word が残った")
	}
	if r := a.ContinueReplay([]ReplaySegment{{Keys: editcmd.MustParseKeys("n"), Count: 1, work: held}}); r.Err != nil {
		t.Error(r.Err)
	}
	if got := a.Cursor().String(); got != "1:0" {
		t.Errorf("止めた処理の続きの n = %s, want 1:0", got)
	}
}

// 待ちを挟む再生（:.!cat の後の n）でも、* が決めたパターンの扱いが残る。
//
// req: FR-476
func TestSearchIgnoreCaseShellReplay(t *testing.T) {
	s := setupCase(t, "|Foo\nfoo\nFOO\nFoo", true, true)
	s.registers.named[0] = Register{Text: "*:.!cat\rn", keys: editcmd.MustParseKeys("*:.!cat<CR>n"), filled: true}
	res := feedKeys(s, "@a")
	last := res[len(res)-1]
	if last.Shell == nil {
		t.Fatalf("外部のコマンドを求めない: %+v", last)
	}
	out, status, err := shCommand(last.Shell.Cmd, last.Shell.Input)
	if fin := s.FinishShell(last.Shell, out, status, err); fin.Err != nil {
		t.Fatal(fin.Err)
	}
	if last = s.ContinueReplay(last.Remaining); last.Err != nil {
		t.Fatal(last.Err)
	}
	if got := s.Cursor().String(); got != "1:0" {
		t.Errorf("cursor = %s, want 1:0", got)
	}
}

// 打つたびの検索の問いは、打った分のパターンで区別するかを決める。大文字を打ち足した時点で区別するようになる。
// * の後に打ち始めても、打ったパターンとして扱う。設定が変わったら、同じパターンでも別の問いになる。
//
// req: FR-475
func TestIncSearchIgnoreCase(t *testing.T) {
	s := setupCase(t, "|Foo\nfoo\nFOO\nfoO", true, true)
	feedKeys(s, "*/fo")
	q, _ := s.IncSearch()
	if want := (target.Search{Pattern: "fo", IgnoreCase: true}); q.Search != want {
		t.Errorf("/fo の問い = %+v, want %+v", q.Search, want)
	}
	feedKeys(s, "O")
	q, _ = s.IncSearch()
	if want := (target.Search{Pattern: "foO"}); q.Search != want {
		t.Errorf("/foO の問い = %+v, want %+v", q.Search, want)
	}
	s.Ex.Options.(*toggleOptions).vals[option.SearchSmartCase] = option.BoolValue(false)
	if q2, _ := s.IncSearch(); q2 == q || !q2.Search.IgnoreCase {
		t.Errorf("設定を変えた後の問い = %+v", q2)
	}
}

// 誤りの文と検索の履歴には、打ったままのパターンを出し、区別しないために足すフラグを出さない。
//
// req: FR-474
func TestSearchIgnoreCaseText(t *testing.T) {
	for _, tt := range []struct{ keys, code string }{
		{"/foo(<CR>", "E383"},
		{"/a**<CR>", "E383"},
		{"/zzz<CR>", "E486"},
	} {
		s := setupCase(t, "|foo", true, true)
		var err error
		for _, r := range feedKeys(s, tt.keys) {
			if r.Err != nil {
				err = r.Err
			}
		}
		if err == nil || !strings.HasPrefix(err.Error(), tt.code) || strings.Contains(err.Error(), "(?i)") {
			t.Errorf("%s: err = %v, want %s", tt.keys, err, tt.code)
		}
		if got := strings.Join(histTexts(s, '/'), " "); strings.Contains(got, "(?i)") {
			t.Errorf("%s: 履歴 = %q", tt.keys, got)
		}
	}
}
