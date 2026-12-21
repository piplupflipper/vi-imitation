package persist

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// hist は、テストの履歴の行を作る。sec は積んだ時刻の Unix 秒である。
func hist(text string, delim rune, sec int64) HistoryEntry {
	return HistoryEntry{Text: text, Delim: delim, Time: time.Unix(sec, 0)}
}

// histTexts は、履歴の行の中身を、区切りの文字を前に付けて並べる（区切りの文字が 0 なら * を付ける）。
func histTexts(l []HistoryEntry) []string {
	out := make([]string, 0, len(l))
	for _, e := range l {
		d := string(e.Delim)
		if e.Delim == 0 {
			d = "*"
		}
		out = append(out, d+e.Text)
	}
	return out
}

// mustSaveHistory は、h を上限 200 件で残す。
func mustSaveHistory(t *testing.T, dir string, h Histories) {
	t.Helper()
	if err := SaveHistory(dir, h, 200); err != nil {
		t.Fatal(err)
	}
}

// mustLoadHistory は、残した履歴を読む。
func mustLoadHistory(t *testing.T, dir string) Histories {
	t.Helper()
	h, err := LoadHistory(dir)
	if err != nil {
		t.Fatal(err)
	}
	return h
}

// 合わせ方: 時刻の順に並べ、同じ中身は最も新しい 1 件だけを残し、上限を超えたら古いほうから捨てる。
//
// req: FR-449
func TestMergeHistory(t *testing.T) {
	tests := []struct {
		name       string
		file, mine []HistoryEntry
		limit      int
		want       []string
	}{
		{
			name:  "時刻の順",
			file:  []HistoryEntry{hist("a1", ':', 1), hist("b1", ':', 3)},
			mine:  []HistoryEntry{hist("a2", ':', 2), hist("a3", ':', 4)},
			limit: 10,
			want:  []string{":a1", ":a2", ":b1", ":a3"},
		},
		{
			// 起動のときに読んだ x（時刻 1）を、ほかの server が後で積み直した（時刻 5）。後で終えた server の古い x は残らない。
			name:  "積み直した時刻を採る",
			file:  []HistoryEntry{hist("y", ':', 2), hist("x", ':', 5)},
			mine:  []HistoryEntry{hist("x", ':', 1), hist("z", ':', 3)},
			limit: 10,
			want:  []string{":y", ":z", ":x"},
		},
		{
			name:  "時刻が同じなら server の行を新しいとする",
			file:  []HistoryEntry{hist("f", ':', 1)},
			mine:  []HistoryEntry{hist("m", ':', 1)},
			limit: 10,
			want:  []string{":f", ":m"},
		},
		{
			name:  "検索は区切りの文字も見る",
			file:  []HistoryEntry{hist("foo", '/', 1), hist(`\bw\b`, 0, 2)},
			mine:  []HistoryEntry{hist("foo", '?', 3), hist("foo", '/', 4), hist(`\bw\b`, 0, 5)},
			limit: 10,
			want:  []string{"?foo", "/foo", `*\bw\b`},
		},
		{
			name:  "上限",
			file:  []HistoryEntry{hist("a", ':', 1), hist("b", ':', 3)},
			mine:  []HistoryEntry{hist("c", ':', 2), hist("d", ':', 4)},
			limit: 2,
			want:  []string{":b", ":d"},
		},
		{
			name:  "上限が 0",
			file:  []HistoryEntry{hist("a", ':', 1)},
			mine:  []HistoryEntry{hist("b", ':', 2)},
			limit: 0,
			want:  []string{},
		},
	}
	for _, tt := range tests {
		got := histTexts(MergeHistory(tt.file, tt.mine, tt.limit))
		if !slices.Equal(got, tt.want) {
			t.Errorf("%s: MergeHistory = %q, want %q", tt.name, got, tt.want)
		}
	}
}

// 残した履歴を読み戻せる。ほかの項目（カーソルの位置）を消さず、state.json は 0600 で作る。
//
// req: FR-449
func TestHistorySaveLoad(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "vi-imitation")
	if err := SaveCursor(dir, "/a", Position{Line: 2}, time.Unix(1, 0)); err != nil {
		t.Fatal(err)
	}
	h := Histories{
		Cmd:    []HistoryEntry{hist("s/a/b/", ':', 10), hist("echo 'あ'", ':', 11)},
		Search: []HistoryEntry{hist("a/b", '/', 12), hist("c", '?', 13), hist(`\bw\b`, 0, 14)},
	}
	mustSaveHistory(t, dir, h)
	got := mustLoadHistory(t, dir)
	if !slices.Equal(got.Cmd, h.Cmd) || !slices.Equal(got.Search, h.Search) {
		t.Errorf("LoadHistory = %+v, want %+v", got, h)
	}
	if _, ok, cerr := LoadCursor(dir, "/a"); !ok || cerr != nil {
		t.Errorf("カーソルの位置が消えた: %v, %v", ok, cerr)
	}
	if fi, serr := os.Stat(filepath.Join(dir, StateFileName)); serr != nil || fi.Mode().Perm() != 0o600 {
		t.Errorf("state.json の許可属性 = %v, %v", fi, serr)
	}
	data, err := os.ReadFile(filepath.Join(dir, StateFileName))
	if err != nil {
		t.Fatal(err)
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatal(err)
	}
	var it struct {
		Version int `json:"version"`
		Data    struct {
			Cmd    []map[string]any `json:"cmd"`
			Search []map[string]any `json:"search"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw[HistoryItem], &it); err != nil {
		t.Fatal(err)
	}
	if it.Version != HistoryFormat || len(it.Data.Cmd) != 2 || it.Data.Cmd[0]["text"] != "s/a/b/" || it.Data.Cmd[0]["timeMs"] != float64(10000) {
		t.Errorf("項目の形 = %+v", it)
	}
	if _, ok := it.Data.Cmd[0]["delim"]; ok {
		t.Errorf("コマンドラインの行に delim がある: %v", it.Data.Cmd[0])
	}
	if it.Data.Search[0]["delim"] != "/" || it.Data.Search[1]["delim"] != "?" {
		t.Errorf("検索の delim = %v", it.Data.Search)
	}
	if _, ok := it.Data.Search[2]["delim"]; ok {
		t.Errorf("* の行に delim がある: %v", it.Data.Search[2])
	}
}

// tmux の window ごとの 2 つの server が、同じ state.json を交互に書いても、両方の履歴が残る。
// どちらも起動のときに読んだ履歴を持ったまま、別々に積み、終える順を入れ替える。
//
// req: FR-449
func TestHistoryTwoServers(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "vi-imitation")
	mustSaveHistory(t, dir, Histories{Cmd: []HistoryEntry{hist("echo 0", ':', 1)}})
	start := mustLoadHistory(t, dir)
	// A と B は同じ履歴を読んで起動し、A は echo A と /a を、B は echo B と echo 0（積み直し）を積む。
	a := Histories{Cmd: append(slices.Clone(start.Cmd), hist("echo A", ':', 2)), Search: []HistoryEntry{hist("a", '/', 3)}}
	b := Histories{Cmd: []HistoryEntry{hist("echo B", ':', 4), hist("echo 0", ':', 5)}}
	// B が先に終え、A が後で終える。
	mustSaveHistory(t, dir, b)
	mustSaveHistory(t, dir, a)
	got := mustLoadHistory(t, dir)
	if want := []string{":echo A", ":echo B", ":echo 0"}; !slices.Equal(histTexts(got.Cmd), want) {
		t.Errorf("コマンドラインの履歴 = %q, want %q", histTexts(got.Cmd), want)
	}
	if want := []string{"/a"}; !slices.Equal(histTexts(got.Search), want) {
		t.Errorf("検索の履歴 = %q, want %q", histTexts(got.Search), want)
	}
	// 次の起動で、もう一度 A と B が交互に終える（A が先）。
	a2 := Histories{Cmd: append(slices.Clone(got.Cmd), hist("echo A2", ':', 6))}
	b2 := Histories{Cmd: append(slices.Clone(got.Cmd), hist("echo B2", ':', 7))}
	mustSaveHistory(t, dir, a2)
	mustSaveHistory(t, dir, b2)
	got = mustLoadHistory(t, dir)
	if want := []string{":echo A", ":echo B", ":echo 0", ":echo A2", ":echo B2"}; !slices.Equal(histTexts(got.Cmd), want) {
		t.Errorf("2 回目のコマンドラインの履歴 = %q, want %q", histTexts(got.Cmd), want)
	}
	if want := []string{"/a"}; !slices.Equal(histTexts(got.Search), want) {
		t.Errorf("2 回目の検索の履歴 = %q, want %q", histTexts(got.Search), want)
	}
}

// 壊れた記録は読み飛ばし、正しくない UTF-8 を含む行は残さない。新しい版の項目は読まず、書き換えずに残す。
//
// req: FR-449
func TestHistoryBadRecords(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "vi-imitation")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	state := `{"history": {"version": 1, "data": {"cmd": [{"text": "", "timeMs": 1}, {"text": "ok", "timeMs": 2}],` +
		` "search": [{"text": "x", "delim": ":", "timeMs": 3}, {"text": "y", "delim": "?", "timeMs": 4}]}}}`
	if err := os.WriteFile(filepath.Join(dir, StateFileName), []byte(state), 0o600); err != nil {
		t.Fatal(err)
	}
	got := mustLoadHistory(t, dir)
	if !slices.Equal(histTexts(got.Cmd), []string{":ok"}) || !slices.Equal(histTexts(got.Search), []string{"?y"}) {
		t.Errorf("LoadHistory = %q %q", histTexts(got.Cmd), histTexts(got.Search))
	}
	mustSaveHistory(t, dir, Histories{Search: []HistoryEntry{hist("a\xffb", 0, 5), hist("z", '/', 6)}})
	got = mustLoadHistory(t, dir)
	if want := []string{"?y", "/z"}; !slices.Equal(histTexts(got.Search), want) {
		t.Errorf("正しくない UTF-8 の後の検索の履歴 = %q, want %q", histTexts(got.Search), want)
	}

	// 欄の型が違う記録は、読むときも書くときも読み飛ばす（PR #740 のレビューの推奨 1。読むと項目全体を捨て、書くと残していた）。
	typed := `{"history": {"version": 1, "data": {"cmd": [{"text": "echo keep1", "timeMs": 1},` +
		` {"text": "echo bad", "timeMs": "x"}, 5, {"text": "echo keep2", "timeMs": 3}], "search": []}}}`
	if err := os.WriteFile(filepath.Join(dir, StateFileName), []byte(typed), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, want := histTexts(mustLoadHistory(t, dir).Cmd), []string{":echo keep1", ":echo keep2"}; !slices.Equal(got, want) {
		t.Errorf("型の違う記録の後の LoadHistory = %q, want %q", got, want)
	}
	mustSaveHistory(t, dir, Histories{Cmd: []HistoryEntry{hist("echo new", ':', 4)}})
	if got, want := histTexts(mustLoadHistory(t, dir).Cmd), []string{":echo keep1", ":echo keep2", ":echo new"}; !slices.Equal(got, want) {
		t.Errorf("型の違う記録の後の SaveHistory = %q, want %q", got, want)
	}
	if data, err := os.ReadFile(filepath.Join(dir, StateFileName)); err != nil || strings.Contains(string(data), "echo bad") {
		t.Errorf("型の違う記録を書き戻した: %s, %v", data, err)
	}

	// 項目の形が違う（cmd が配列でない）ときは、項目全体を無いものとし、書くときは途中まで読めた記録も使わずに書き直す。
	broken := `{"history": {"version": 1, "data": {"search": [{"text": "s1", "delim": "/", "timeMs": 1}], "cmd": "x"}}}`
	if err := os.WriteFile(filepath.Join(dir, StateFileName), []byte(broken), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := mustLoadHistory(t, dir); len(got.Cmd) != 0 || len(got.Search) != 0 {
		t.Errorf("壊れた項目の LoadHistory = %+v", got)
	}
	mustSaveHistory(t, dir, Histories{Cmd: []HistoryEntry{hist("echo new", ':', 4)}})
	if got := mustLoadHistory(t, dir); !slices.Equal(histTexts(got.Cmd), []string{":echo new"}) || len(got.Search) != 0 {
		t.Errorf("壊れた項目の後の SaveHistory = %q %q", histTexts(got.Cmd), histTexts(got.Search))
	}

	newer := `{"history": {"version": 99, "data": {"future": true}}}`
	if err := os.WriteFile(filepath.Join(dir, StateFileName), []byte(newer), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadHistory(dir); !errors.Is(err, ErrNewerItem) {
		t.Errorf("新しい版の LoadHistory = %v, want ErrNewerItem", err)
	}
	if err := SaveHistory(dir, Histories{Cmd: []HistoryEntry{hist("a", ':', 1)}}, 200); !errors.Is(err, ErrNewerItem) {
		t.Errorf("新しい版の SaveHistory = %v, want ErrNewerItem", err)
	}
	data, err := os.ReadFile(filepath.Join(dir, StateFileName))
	if err != nil || !strings.Contains(string(data), `"future": true`) {
		t.Errorf("新しい版の項目が書き換わった: %s, %v", data, err)
	}
}
