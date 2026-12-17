package main

import (
	"context"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/internal/ui"
)

// 一覧の行は「<日付> <短いハッシュ> <作者>  <件名>」で、短いハッシュと作者の桁を表示幅でそろえる。
// 名前を変える前のコミットは当時のパスを、ファイルを消したコミットはそのことを、末尾に足す。
//
// req: FR-442
func TestHistoryLabels(t *testing.T) {
	commits := []historyCommit{
		{Short: "a2b0cb5", Date: "2026-12-16", Author: "piplupflipper", Subject: "fix: 利用者が止めたとき", Path: "new.txt"},
		{Short: "1234567", Date: "2026-12-15", Author: "山田", Subject: "rm", Path: "new.txt", Deleted: true},
		{Short: "89abcdef", Date: "2026-12-14", Author: "x", Subject: "init", Path: "old.txt"},
	}
	got := historyLabels(commits, "new.txt")
	want := []string{
		"2026-12-16 a2b0cb5  piplupflipper  fix: 利用者が止めたとき",
		"2026-12-15 1234567  山田           rm（消したコミット）",
		"2026-12-14 89abcdef x              init（old.txt）",
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("行 %d = %q, want %q", i, got[i], want[i])
		}
	}
}

// 作者と件名の不正な UTF-8、制御文字（端末のエスケープ、改行、タブ）、文字の向きを変える書式の文字は、部品に入れる前に無害にし、
// 長い作者と件名は表示幅の上限で切る。できた部品は検査（Validate）に通る。
//
// req: FR-442
func TestHistoryLabelsSanitize(t *testing.T) {
	commits := []historyCommit{{
		Short: "abc1234", Date: "2026-12-17",
		Author:  "Bad\xff\x1b[31mName" + string(rune(0x202e)) + strings.Repeat("長", 30),
		Subject: "line1\nline2\ttab\x07bell\x1b]0;title\x07" + strings.Repeat("x", 500),
		Path:    "a.txt",
	}}
	label := historyLabels(commits, "a.txt")[0]
	if !utf8.ValidString(label) {
		t.Fatalf("不正な UTF-8 が残った: %q", label)
	}
	for _, r := range label {
		if r < 0x20 || r == 0x7f || r == 0x202e {
			t.Fatalf("制御文字 %U が残った: %q", r, label)
		}
	}
	if !strings.Contains(label, "Bad��[31mName�") || !strings.Contains(label, "line1 line2 tab�bell") {
		t.Errorf("置き換えが違う: %q", label)
	}
	if w := ui.StringWidth(label, 1); w > 10+1+7+1+historyAuthorWidth+2+historySubjectWidth {
		t.Errorf("行の表示幅 %d が上限を超えた: %q", w, label)
	}
	if !strings.HasSuffix(label, historyEllipsis) {
		t.Errorf("長い件名を切っていない: %q", label)
	}
	p := &historyPicker{hist: fileHistory{Name: "a\x1b.txt"}, commits: commits, labels: []string{label}}
	c := p.component("")
	if err := c.Validate(); err != nil {
		t.Error(err)
	}
	if strings.ContainsRune(c.Title, 0x1b) {
		t.Errorf("見出しに ESC が残った: %q", c.Title)
	}
}

// 絞り込みは、行の全体（日付、ハッシュ、作者、件名）を対象にし、新しい順のまま並べる。一覧に送る項目の上限（pickerLimit）より
// 履歴が長いときも、絞り込みは履歴の全体から行う。プレビューもファイルのアイコンも付けない。
//
// req: FR-442
func TestHistoryPickerComponent(t *testing.T) {
	var commits []historyCommit
	n := pickerLimit*3 + 7
	for i := range n {
		commits = append(commits, historyCommit{Short: fmt.Sprintf("%07x", i), Date: "2026-12-17", Author: "alice", Subject: fmt.Sprintf("commit %d", i), Path: "a.txt"})
	}
	commits[n-1].Author, commits[n-1].Subject = "zed", "oldest subject"
	p := &historyPicker{hist: fileHistory{Name: "a.txt"}, commits: commits, labels: historyLabels(commits, "a.txt")}
	c := p.component("")
	if c.Kind != ext.ViewFinder || c.HasPreview() || len(c.Items) != pickerLimit || c.Title != fmt.Sprintf("git の履歴 a.txt  %d/%d", n, n) {
		t.Fatalf("component = kind %s preview %v items %d title %q", c.Kind, c.HasPreview(), len(c.Items), c.Title)
	}
	if it := c.Items[0]; it.ID != "0" || it.File != nil || it.Preview != nil {
		t.Errorf("items[0] = %+v", it)
	}
	// 一覧に送らなかった一番古いコミットも、作者と件名で絞り込める。
	c = p.component("zed oldest")
	if len(c.Items) != 1 || c.Items[0].ID != fmt.Sprint(n-1) || c.Title != fmt.Sprintf("git の履歴 a.txt  1/%d", n) {
		t.Fatalf("絞り込んだ一覧 = %+v, title %q", c.Items, c.Title)
	}
	// 日付とハッシュの部分にも一致する。
	c = p.component("2026-12-17 " + commits[5].Short)
	if len(c.Items) == 0 || c.Items[0].ID != "5" {
		t.Errorf("ハッシュで絞り込んだ一覧 = %+v", c.Items)
	}
	// 並びは新しい順のまま（点数で並べ替えない）。
	c = p.component("commit 1")
	for i := 1; i < len(c.Items); i++ {
		prev, _ := strconv.Atoi(c.Items[i-1].ID)
		cur, _ := strconv.Atoi(c.Items[i].ID)
		if prev >= cur {
			t.Fatalf("並びが新しい順でない: %s, %s", c.Items[i-1].ID, c.Items[i].ID)
		}
	}
	if err := c.Validate(); err != nil {
		t.Error(err)
	}
}

// 本物の git のリポジトリの、作者と件名に不正な UTF-8 と端末のエスケープを含むコミットも、一覧の行にできる。
//
// req: FR-442
func TestHistoryLabelsFromRepo(t *testing.T) {
	isolateGit(t)
	dir := newRepo(t, map[string]string{"a.txt": "a\n"})
	writeTestFiles(t, dir, map[string]string{"a.txt": "b\n"})
	commitAs(t, dir, "Mal\xff\x1b[2J", "2026-12-17T10:00:00+0900", "subject \x1b[31mred\xfe\n\nbody\n")
	h, err := readFileHistory(context.Background(), filepath.Join(dir, "a.txt"))
	if err != nil {
		t.Fatal(err)
	}
	labels := historyLabels(h.Commits, h.Name)
	// git 2.43.0 は、UTF-8 として正しくないメッセージを Latin-1 とみなして UTF-8 に直して出す（\xff が ÿ になる）ことがあるので、
	// 直したかどうかによらず、正しい UTF-8 で ESC を含まないことを確かめる。
	if len(labels) != 2 || !utf8.ValidString(labels[0]) || strings.ContainsRune(labels[0], 0x1b) || !strings.Contains(labels[0], "subject �[31mred") {
		t.Errorf("一覧の行 = %q", labels)
	}
}

func TestCleanTextAndTruncate(t *testing.T) {
	if got := cleanText("a\tb\r\nc\x00d\u0085e" + string(rune(0x2066)) + "f"); got != "a b  c�d�e�f" {
		t.Errorf("cleanText = %q", got)
	}
	for _, c := range []struct {
		s     string
		width int
		want  string
	}{
		{"abc", 3, "abc"},
		{"abcd", 3, "ab…"},
		{"日本語です", 6, "日本…"},
		{"日本語です", 7, "日本語…"},
	} {
		if got := truncateWidth(c.s, c.width); got != c.want {
			t.Errorf("truncateWidth(%q, %d) = %q, want %q", c.s, c.width, got, c.want)
		}
	}
}
