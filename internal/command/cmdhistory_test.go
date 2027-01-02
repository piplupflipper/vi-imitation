package command

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"testing"
	"time"

	"github.com/piplupflipper/vi-imitation/internal/editcmd"
	"github.com/piplupflipper/vi-imitation/internal/option"
)

// histTexts は、入力の種類 typ の履歴の行を、古い順に返す。
func histTexts(s *State, typ rune) []string {
	var out []string
	for _, e := range *s.hist.list(typ) {
		out = append(out, e.Text)
	}
	return out
}

// addHistory は、入力の種類 typ（':' か '/' か '?'）の行を、打って <Esc> で抜けて履歴に積む。
func addHistory(t *testing.T, s *State, typ rune, lines ...string) {
	t.Helper()
	for _, l := range lines {
		s.Feed(editcmd.Rune(typ))
		for _, r := range l {
			s.Feed(editcmd.Rune(r))
		}
		s.Feed(editcmd.Esc)
	}
}

// lineAfter は、keys を打った後のコマンドラインを返す。最後に <Esc> は打たない。
func lineAfter(s *State, keys string) string {
	feedKeys(s, keys)
	return s.CommandLine()
}

// <CR> と <Esc> で終えた行を積み、空の行と空の行の <BS> は積まず、空白だけの行は積む。同じ中身は古いほうを消して最新へ移す。
// コマンドラインと検索の履歴は分かれ、/ と ? は同じ検索の履歴を使う（#733 の表。Vim 9.1 と Neovim 0.12.5）。
//
// req: FR-446
func TestHistoryPush(t *testing.T) {
	s := setup(t, "|abc")
	feedKeys(s, ":echo 1<Esc>:<CR>:<BS>:  <CR>/abc<Esc>?b<CR>/<BS>:echo 2<Esc>:echo 1<CR>")
	if got, want := histTexts(s, ':'), []string{"  ", "echo 2", "echo 1"}; !slices.Equal(got, want) {
		t.Errorf("コマンドラインの履歴 = %q, want %q", got, want)
	}
	if got, want := histTexts(s, '/'), []string{"abc", "b"}; !slices.Equal(got, want) {
		t.Errorf("検索の履歴 = %q, want %q", got, want)
	}
	// 検索の履歴は、入力を始めたキーも同じときだけ同じ中身とする（Vim 9.1 で /xyz と ?xyz は 2 件になった）。
	feedKeys(s, "?abc<Esc>/b<Esc>?abc<Esc>")
	if got, want := histTexts(s, '?'), []string{"abc", "b", "b", "abc"}; !slices.Equal(got, want) {
		t.Errorf("? を足した検索の履歴 = %q, want %q", got, want)
	}
	if got := lineAfter(s, ":<Up>"); got != "echo 1" {
		t.Errorf(":<Up> = %q", got)
	}
}

// <Up> と <Down> は、打った行で始まる履歴を前方一致でたどる。端では留まるか打った行に戻る。
// 呼び出した行を直した後は、直した後の行で、今の位置から探す（#733 の表）。
//
// req: FR-447
func TestHistoryWalk(t *testing.T) {
	s := setup(t, "|abc")
	addHistory(t, s, ':', "echo 1", "eval 2", "echo 3")
	tests := []struct {
		keys string
		want string
	}{
		{":ec<Up>", "echo 3"},
		{":ec<Up><Up>", "echo 1"},
		{":ec<Up><Up><Up>", "echo 1"}, // 最古で留まる
		{":ec<Up><Down>", "ec"},       // 最新の次は打った行
		{":ec<Down>", "ec"},           // 打った行では何もしない
		{":<Up><Up>", "eval 2"},
		{":zz<Up>", "zz"}, // 当たらなければ何もしない
		// eval 2 を出してから ec に直し、<Up> は eval 2 より古いほうから ec で探す。<Down> は echo 3。
		{":ev<Up><BS><BS><BS><BS><BS>c<Up>", "echo 1"},
		{":ev<Up><BS><BS><BS><BS><BS>c<Up><Down>", "echo 3"},
		{":ev<Up><BS><BS><BS><BS><BS>c<Up><Down><Down>", "ec"},
	}
	for _, tt := range tests {
		got := lineAfter(s, tt.keys)
		feedKeys(s, "<Esc>")
		// 行は <Esc> で積まれるので、表の後の行に効かないよう履歴を元に戻す。
		s.hist.cmd = []HistoryEntry{{Text: "echo 1", Delim: ':'}, {Text: "eval 2", Delim: ':'}, {Text: "echo 3", Delim: ':'}}
		if got != tt.want {
			t.Errorf("%s = %q, want %q", tt.keys, got, tt.want)
		}
	}
}

// 多バイト文字の前方一致、打った行と同じ中身の履歴（飛ばさない）を確かめる（2026-12-21 に Vim 9.1 で確かめた結果）。
//
// req: FR-447
func TestHistoryWalkPrefix(t *testing.T) {
	s := setup(t, "|abc")
	addHistory(t, s, ':', `echo "あいう"`, `echo "あか"`, "echo 9")
	if got := lineAfter(s, `:echo "あい<Up>`); got != `echo "あいう"` {
		t.Errorf("多バイト = %q", got)
	}
	feedKeys(s, "<Esc>")
	s.hist.cmd = []HistoryEntry{{Text: "echo 22", Delim: ':'}, {Text: "echo 2", Delim: ':'}}
	if got := lineAfter(s, ":echo 2<Up>"); got != "echo 2" {
		t.Errorf("同じ中身の <Up> = %q", got)
	}
	if got := lineAfter(s, "<Up>"); got != "echo 22" {
		t.Errorf("続く <Up> = %q", got)
	}
}

// 検索の履歴を、積んだときと違う向きで呼び出すと、区切りの文字を書き換える（Vim 9.1 で、/ の a?b/c を ? で呼ぶと a\?b?c）。
// 呼び出した行の <CR> は、今の向きの検索として実行する。
//
// req: FR-447
func TestHistorySearchDelimiter(t *testing.T) {
	s := setup(t, "|abc")
	addHistory(t, s, '/', `a?b/c`, `a\/b?c\?d`)
	if got := lineAfter(s, "?<Up>"); got != `a\/b\?c\?d` {
		t.Errorf("? <Up> = %q", got)
	}
	if got := lineAfter(s, "<Up>"); got != `a\?b?c` {
		t.Errorf("? <Up><Up> = %q", got)
	}
	feedKeys(s, "<Esc>")
	if got := lineAfter(s, "/<Up><Up><Up>"); got != `a?b/c` {
		t.Errorf("/ <Up> = %q", got)
	}
	feedKeys(s, "<Esc>")
	// 絞り込みは、積んだままの文字列で行う（Vim と同じ）。
	if got := lineAfter(s, "?a/<Up>"); got != "a/" {
		t.Errorf("?a/<Up> = %q", got)
	}
	feedKeys(s, "<Esc>")
	s.hist.search = nil
	addHistory(t, s, '/', "b")
	feedKeys(s, "?<Up><CR>")
	if got := s.LastSearch(); got.Pattern != "b" || !got.Backward {
		t.Errorf("? で呼んだ検索 = %+v", got)
	}
}

// マクロの再生の : の行は積まず、検索の行は積む（Vim 9.1 と Neovim 0.12.5）。
// マクロに記録した <Up> は、再生した時点の履歴を引く。
//
// req: FR-446, FR-447
func TestHistoryMacro(t *testing.T) {
	s := setup(t, "|abc")
	feedKeys(s, "qa:s/a/X/<CR>q")
	if got := s.buf.Text(); got != "Xbc" {
		t.Fatalf("記録した :s の後 = %q", got)
	}
	feedKeys(s, "u:other<Esc>@a")
	if got := s.buf.Text(); got != "Xbc" {
		t.Fatalf("@a の後 = %q", got)
	}
	if got, want := histTexts(s, ':'), []string{"s/a/X/", "other"}; !slices.Equal(got, want) {
		t.Errorf("再生の後のコマンドラインの履歴 = %q, want %q", got, want)
	}

	feedKeys(s, "qb/c<CR>q/b<Esc>@b")
	if got, want := histTexts(s, '/'), []string{"b", "c"}; !slices.Equal(got, want) {
		t.Errorf("再生の後の検索の履歴 = %q, want %q", got, want)
	}

	// :<Up><CR> を記録し、別の行を積んでから再生すると、再生の時点の最新の行を実行する。
	feedKeys(s, "u")
	s.hist.cmd = []HistoryEntry{{Text: "s/a/X/", Delim: ':'}}
	feedKeys(s, "qc:<Up><CR>q")
	if got := s.buf.Text(); got != "Xbc" {
		t.Fatalf("記録した :<Up><CR> の後 = %q", got)
	}
	feedKeys(s, "u:s/b/Y/<Esc>@c")
	if got := s.buf.Text(); got != "aYc" {
		t.Errorf("再生した :<Up><CR> の後 = %q", got)
	}
}

// キーマップの展開から入ったキーだけの : の行は積まない。打ったキーが 1 つでも入れば積む（Vim 9.1 と Neovim 0.12.5）。
// 検索の行は、展開から入っても積む。
//
// req: FR-446
func TestHistoryMappedKeys(t *testing.T) {
	s := setup(t, "|abc")
	feedMapped := func(keys string) {
		for _, k := range editcmd.MustParseKeys(keys) {
			s.SetKeyMapped(true)
			s.Feed(k)
			s.SetKeyMapped(false)
		}
	}
	feedMapped(":echo 5<CR>")
	if got := histTexts(s, ':'); len(got) != 0 {
		t.Errorf("展開だけの行 = %q", got)
	}
	feedMapped(":echo 6")
	feedKeys(s, "<Esc>")
	if got, want := histTexts(s, ':'), []string{"echo 6"}; !slices.Equal(got, want) {
		t.Errorf("打った <Esc> の行 = %q, want %q", got, want)
	}
	feedMapped("/b<CR>")
	if got, want := histTexts(s, '/'), []string{"b"}; !slices.Equal(got, want) {
		t.Errorf("展開の検索 = %q, want %q", got, want)
	}
	// 貼り付けは打ったキーと同じに扱う。
	feedMapped(":")
	s.Paste("echo 7")
	feedMapped("<CR>")
	if got, want := histTexts(s, ':'), []string{"echo 6", "echo 7"}; !slices.Equal(got, want) {
		t.Errorf("貼り付けた行 = %q, want %q", got, want)
	}
}

// 件数の上限（commandLine.historySize）を超えた分は古いほうから捨てる。上限を下げたら、次に積むかたどるときに溢れた分を捨てる。
// 0 なら残さない。
//
// req: FR-448
func TestHistorySize(t *testing.T) {
	s := setup(t, "|abc")
	o := fakeOptions{vs: &option.Values{}}
	s.Ex.Options = o
	if got := s.historySize(); got != 200 {
		t.Errorf("既定 = %d", got)
	}
	o.set(t, option.CommandLineHistorySize, option.IntValue(3))
	addHistory(t, s, ':', "c1", "c2", "c3", "c4", "c5")
	if got, want := histTexts(s, ':'), []string{"c3", "c4", "c5"}; !slices.Equal(got, want) {
		t.Errorf("上限 3 = %q, want %q", got, want)
	}
	o.set(t, option.CommandLineHistorySize, option.IntValue(2))
	if got := lineAfter(s, ":<Up><Up><Up>"); got != "c4" {
		t.Errorf("上限 2 の <Up> = %q", got)
	}
	feedKeys(s, "<Esc>")
	if got, want := histTexts(s, ':'), []string{"c5", "c4"}; !slices.Equal(got, want) {
		t.Errorf("上限 2 = %q, want %q", got, want)
	}
	o.set(t, option.CommandLineHistorySize, option.IntValue(0))
	addHistory(t, s, ':', "c6")
	if got := histTexts(s, ':'); len(got) != 0 {
		t.Errorf("上限 0 = %q", got)
	}
	if got := lineAfter(s, ":c<Up>"); got != "c" {
		t.Errorf("上限 0 の <Up> = %q", got)
	}
}

// 入力している間に、別の State（別の client）が積んだ並びを TakeOverShared で引き継いでも、<Up> は今の並びの最も新しい行からたどる。
// たどっている途中に引き継いだときは、呼び出している行の位置を中身で引き直す（PR #738 のレビューの必須 1）。
//
// req: FR-447
func TestHistoryTakeOverWhileWalking(t *testing.T) {
	a, b := setup(t, "|abc"), setup(t, "|def")
	addHistory(t, a, ':', "echo 1")
	b.TakeOverShared(a)
	feedKeys(a, ":")
	addHistory(t, b, ':', "echo 2")
	a.TakeOverShared(b)
	if got := lineAfter(a, "<Up>"); got != "echo 2" {
		t.Errorf("引き継いだ後の <Up> = %q, want echo 2", got)
	}
	if got := lineAfter(a, "<Up>"); got != "echo 1" {
		t.Errorf("続く <Up> = %q, want echo 1", got)
	}
	if got := lineAfter(a, "<Down><Down>"); got != "" {
		t.Errorf("<Down><Down> = %q, want 打った行", got)
	}
	feedKeys(a, "<Esc>")

	// たどっている途中（<Up> を 1 回打った後）に、別の State が新しい行と、呼び出している行より古い行の重複を積む。
	a, b = setup(t, "|abc"), setup(t, "|def")
	addHistory(t, a, ':', "echo 1", "echo 2", "echo 3")
	b.TakeOverShared(a)
	if got := lineAfter(a, ":<Up><Up>"); got != "echo 2" {
		t.Fatalf(":<Up><Up> = %q", got)
	}
	addHistory(t, b, ':', "echo 4", "echo 1") // 並びは echo 2、echo 3、echo 4、echo 1 になる
	a.TakeOverShared(b)
	if got := lineAfter(a, "<Up>"); got != "echo 2" {
		t.Errorf("引き継いだ後の <Up> = %q, want echo 2 に留まる", got)
	}
	for _, want := range []string{"echo 3", "echo 4", "echo 1", ""} {
		if got := lineAfter(a, "<Down>"); got != want {
			t.Errorf("<Down> = %q, want %q", got, want)
		}
	}
	feedKeys(a, "<Esc>")
}

// たどっている途中に、別の State が積んで呼び出している行の位置がずれても、次の <Up> と <Down> は、呼び出している行の位置から続ける
// （walkStart が中身で位置を引き直す。PR #738 の再レビューの推奨）。
// (a) echo 3 を呼び出している間に、別の State が echo 1 を積む（echo 1 が最新へ移り、echo 3 の位置が 1 つ前へずれる）。
// (b) 上限で古い行が捨てられる（呼び出している c2 の位置が 1 つ前へずれる）。
//
// req: FR-447
func TestHistoryTakeOverShiftedPosition(t *testing.T) {
	a, b := setup(t, "|abc"), setup(t, "|def")
	addHistory(t, a, ':', "echo 1", "echo 2", "echo 3")
	b.TakeOverShared(a)
	if got := lineAfter(a, ":<Up>"); got != "echo 3" {
		t.Fatalf(":<Up> = %q", got)
	}
	addHistory(t, b, ':', "echo 1") // 並びは echo 2、echo 3、echo 1 になる
	a.TakeOverShared(b)
	if got := lineAfter(a, "<Up>"); got != "echo 2" {
		t.Errorf("(a) 引き継いだ後の <Up> = %q, want echo 2", got)
	}
	feedKeys(a, "<Esc>")

	a, b = setup(t, "|abc"), setup(t, "|def")
	for _, s := range []*State{a, b} {
		o := fakeOptions{vs: &option.Values{}}
		o.set(t, option.CommandLineHistorySize, option.IntValue(3))
		s.Ex.Options = o
	}
	addHistory(t, a, ':', "c1", "c2", "c3")
	b.TakeOverShared(a)
	if got := lineAfter(a, ":<Up><Up>"); got != "c2" {
		t.Fatalf(":<Up><Up> = %q", got)
	}
	addHistory(t, b, ':', "c4") // 上限 3 で c1 が捨てられ、並びは c2、c3、c4 になる
	a.TakeOverShared(b)
	if got := lineAfter(a, "<Down>"); got != "c3" {
		t.Errorf("(b) 引き継いだ後の <Down> = %q, want c3", got)
	}
	if got := lineAfter(a, "<Down>"); got != "c4" {
		t.Errorf("(b) 続く <Down> = %q, want c4", got)
	}
	feedKeys(a, "<Esc>")
}

// * と # は、決めたパターンを、区切りの文字を持たない行として検索の履歴に積む（Vim 9.1 と Neovim 0.12.5。Vim は \<foo\> を積む）。
// 同じ単語の * と # は 1 件にまとまり、/ で打った同じパターンとは別の行になる（Vim 9.1 で確かめた）。
//
// req: FR-446
func TestHistorySearchWord(t *testing.T) {
	s := setup(t, "|foo bar foo")
	feedKeys(s, "*")
	pat := s.LastSearch().Pattern
	if got, want := histTexts(s, '/'), []string{pat}; !slices.Equal(got, want) {
		t.Fatalf("* の後の検索の履歴 = %q, want %q", got, want)
	}
	feedKeys(s, "#")
	if got := histTexts(s, '/'); len(got) != 1 {
		t.Errorf("# の後の検索の履歴 = %q, want 1 件", got)
	}
	if got := lineAfter(s, "?<Up>"); got != pat {
		t.Errorf("?<Up> = %q, want %q", got, pat)
	}
	feedKeys(s, "<CR>")
	if got := len(histTexts(s, '/')); got != 2 {
		t.Errorf("? で打った同じパターンの後の件数 = %d, want 2", got)
	}
}

// 積んだ行には積んだ時刻を付け、同じ中身の行を積み直すと、古い時刻の行を消して新しい時刻で最も新しい位置へ移す。
// 呼び出している行が、時刻だけ違う同じ中身の行に替わっても、その位置からたどる（時刻は同じ中身かの判定に使わない）。
//
// req: FR-446, FR-449
func TestHistoryTime(t *testing.T) {
	now := time.Unix(100, 0)
	historyNow = func() time.Time { return now }
	t.Cleanup(func() { historyNow = time.Now })
	s := setup(t, "|abc")
	addHistory(t, s, ':', "one", "two")
	now = time.Unix(200, 0)
	addHistory(t, s, ':', "one")
	if got := s.hist.cmd; len(got) != 2 || got[0].Text != "two" || !got[0].Time.Equal(time.Unix(100, 0)) ||
		got[1].Text != "one" || !got[1].Time.Equal(time.Unix(200, 0)) {
		t.Errorf("積み直した後 = %+v", got)
	}
	if got := lineAfter(s, ":<Up>"); got != "one" {
		t.Fatalf(":<Up> = %q", got)
	}
	s.hist.cmd[1].Time = time.Unix(300, 0)
	if got := lineAfter(s, "<Up>"); got != "two" {
		t.Errorf("時刻が替わった後の <Up> = %q, want two", got)
	}
	feedKeys(s, "<Esc>")
}

// SetHistories は、残した履歴を入れる。コマンドラインの行の区切りの文字を ':' にそろえ、同じ中身の行は最も新しいものだけを残し、
// 上限を超えた分を古いほうから捨てる。Histories は写しを返し、上限を下げた後の溢れた分を除く。
//
// req: FR-449
func TestSetHistories(t *testing.T) {
	s := setup(t, "|abc")
	s.SetHistories(
		[]HistoryEntry{{Text: "a", Time: time.Unix(1, 0)}, {Text: "b"}, {Text: ""}, {Text: "a", Time: time.Unix(3, 0)}},
		[]HistoryEntry{{Text: "x", Delim: '/'}, {Text: "x", Delim: '?'}, {Text: `\bw\b`}},
	)
	if got, want := histTexts(s, ':'), []string{"b", "a"}; !slices.Equal(got, want) {
		t.Errorf("コマンドラインの履歴 = %q, want %q", got, want)
	}
	if got := s.hist.cmd; got[0].Delim != ':' || !got[1].Time.Equal(time.Unix(3, 0)) {
		t.Errorf("コマンドラインの履歴の行 = %+v", got)
	}
	if got, want := histTexts(s, '/'), []string{"x", "x", `\bw\b`}; !slices.Equal(got, want) {
		t.Errorf("検索の履歴 = %q, want %q", got, want)
	}
	if got := lineAfter(s, ":<Up><Up>"); got != "b" {
		t.Errorf(":<Up><Up> = %q", got)
	}
	feedKeys(s, "<Esc>")

	o := fakeOptions{vs: &option.Values{}}
	s.Ex.Options = o
	o.set(t, option.CommandLineHistorySize, option.IntValue(1))
	cmd, search := s.Histories()
	// 上の :<Up><Up> の後の <Esc> が、呼び出した b を積み直したので、最も新しい行は b である。
	if len(cmd) != 1 || cmd[0].Text != "b" || len(search) != 1 || search[0].Text != `\bw\b` {
		t.Errorf("Histories = %+v, %+v", cmd, search)
	}
	cmd[0].Text = "changed"
	if got := histTexts(s, ':'); got[len(got)-1] != "b" {
		t.Errorf("Histories の写しを書き換えると State の並びが変わった: %q", got)
	}
}

// uniqueHistoryRef は、uniqueHistory の元の形（行ごとに後ろの全部を探す、件数の 2 乗の時間の形）である。
// 線形の時間にした uniqueHistory と結果が同じかを確かめるのに使う。
func uniqueHistoryRef(l []HistoryEntry) []HistoryEntry {
	out := make([]HistoryEntry, 0, len(l))
	for i, e := range l {
		if e.Text == "" || slices.ContainsFunc(l[i+1:], func(x HistoryEntry) bool { return sameEntry(x, e) }) {
			continue
		}
		out = append(out, e)
	}
	return out
}

// uniqueHistory を線形の時間にしても、重複と空の行を含む並びで、元の形と同じ結果になる。
// SetHistories の結果（重複を除いてから上限で切る）も、元の形で除いてから切ったものと同じになる。
// 時間が件数の 2 乗で伸びないことは、TestSetHistoriesGrowth（cmdhistorygrowth_linux_test.go）で確かめる。
//
// req: FR-449
func TestSetHistoriesUnique(t *testing.T) {
	rng := rand.New(rand.NewPCG(1, 2)) //nolint:gosec // テストの入力を作るだけで、暗号には使わない
	for round := range 200 {
		n := rng.IntN(60)
		var l []HistoryEntry
		for i := range n {
			e := HistoryEntry{Text: fmt.Sprint(rng.IntN(15)), Time: time.Unix(int64(i), 0)}
			if rng.IntN(10) == 0 {
				e.Text = ""
			}
			e.Delim = []rune{'/', '?', 0}[rng.IntN(3)]
			l = append(l, e)
		}
		if got, want := uniqueHistory(l), uniqueHistoryRef(l); !slices.Equal(got, want) {
			t.Fatalf("%d 回目: uniqueHistory = %v, want %v", round, got, want)
		}
		s := setup(t, "|abc")
		o := fakeOptions{vs: &option.Values{}}
		s.Ex.Options = o
		limit := rng.IntN(20)
		o.set(t, option.CommandLineHistorySize, option.IntValue(limit))
		s.SetHistories(nil, l)
		want := uniqueHistoryRef(l)
		trimHistory(&want, limit)
		if !slices.Equal(s.hist.search, want) {
			t.Fatalf("%d 回目: SetHistories（上限 %d）= %v, want %v", round, limit, s.hist.search, want)
		}
	}
}

// 履歴は TakeOverShared で引き継ぎ、引き継いだ後に片方で積むと、もう片方でも同じ並びになる（Shared を共有する）。
//
// req: FR-447
func TestHistoryTakeOver(t *testing.T) {
	a, b := setup(t, "|abc"), setup(t, "|def")
	addHistory(t, a, ':', "one", "two")
	b.TakeOverShared(a)
	addHistory(t, b, ':', "one")
	if got, want := histTexts(a, ':'), []string{"two", "one"}; !slices.Equal(got, want) {
		t.Errorf("引き継いだ元 = %q, want %q", got, want)
	}
	if got, want := histTexts(b, ':'), []string{"two", "one"}; !slices.Equal(got, want) {
		t.Errorf("引き継いだ先 = %q, want %q", got, want)
	}
	if got := lineAfter(b, ":<Up><Up>"); got != "two" {
		t.Errorf("引き継いだ先の <Up> = %q", got)
	}
}

// DetachShared の間の書き込みは、同じ Shared を指す別の State の、レジスター、入力の履歴、ドットリピートの対象を変えない。
// 元へ戻すと捨て、その間に別の State が書いた値を読む。
//
// req: FR-18, FR-51
func TestDetachShared(t *testing.T) {
	a, b := setup(t, "|a1 a2 a3"), setup(t, "|b1 b2 b3")
	feedKeys(a, "ywwyw")
	addHistory(t, a, ':', "one", "two")
	b.TakeOverShared(a)
	regs := func(s *State) []string {
		var out []string
		for _, r := range s.Registers().History() {
			out = append(out, r.Text)
		}
		return out
	}

	restore := a.DetachShared()
	feedKeys(a, "dw")
	addHistory(t, a, ':', "one")
	if got, want := regs(a), []string{"a2 ", "a2 ", "a1 "}; !slices.Equal(got, want) {
		t.Errorf("差し替えの間の a のレジスターの履歴 = %q, want %q", got, want)
	}
	if got, want := regs(b), []string{"a2 ", "a1 "}; !slices.Equal(got, want) {
		t.Errorf("差し替えの間の b のレジスターの履歴 = %q, want %q", got, want)
	}
	if got, want := histTexts(b, ':'), []string{"one", "two"}; !slices.Equal(got, want) {
		t.Errorf("差し替えの間の b の入力の履歴 = %q, want %q", got, want)
	}
	feedKeys(b, ".") // 対象が a の dw なら b1 を消す
	if got := b.buf.Text(); got != "b1 b2 b3" {
		t.Errorf("差し替えの間の b の . の text = %q", got)
	}

	feedKeys(b, "x")
	restore()
	if got, want := regs(a), []string{"b", "a2 ", "a1 "}; !slices.Equal(got, want) {
		t.Errorf("戻した後の a のレジスターの履歴 = %q, want %q", got, want)
	}
	feedKeys(a, "0.") // 対象は b の x
	if got := a.buf.Text(); got != "1 a3" {
		t.Errorf("戻した後の a の . の text = %q", got)
	}
}
