package docs

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// agent/ の文書は、どれも話題として埋め込んである。文書を足して Topics に書き忘れると落ちる。
// 話題の中身は、ファイルから 1 行だけの HTML のコメントの行を除いたものである。
func TestTopicsCoverFiles(t *testing.T) {
	files := map[string]bool{"debugging.md": true, "usage.md": true}
	paths, err := filepath.Glob("agent/*.md")
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range paths {
		files[filepath.ToSlash(p)] = true
	}
	for _, tp := range Topics() {
		if !files[tp.File] {
			t.Errorf("話題 %s のファイル %s が無い", tp.Name, tp.File)
		}
		delete(files, tp.File)
		data, err := os.ReadFile(tp.File)
		if err != nil {
			t.Fatal(err)
		}
		text := string(data)
		if tp.File == "usage.md" {
			// 中身は、目次の usage.md でなく、分けたファイルをつないだものである（ファイルとの照合は TestUsageFiles）。
			text = Usage()
		}
		if want := strip(text); tp.Text != want || strings.Contains(tp.Text, "<!-- generated:") {
			t.Errorf("話題 %s の中身がファイルと違う", tp.Name)
		}
		if tp.Summary == "" {
			t.Errorf("話題 %s に説明が無い", tp.Name)
		}
		if got, ok := LookupTopic(tp.Name); !ok || got.File != tp.File {
			t.Errorf("LookupTopic(%q) = %+v, %v", tp.Name, got, ok)
		}
	}
	for f := range files {
		t.Errorf("%s が話題に無い", f)
	}
	// usage.md の --docs の節は、話題の名前を並べる。話題を足したら、そこにも書く。
	sec, ok := Section(Usage(), "本体に埋め込んだ文書（--docs）")
	if !ok {
		t.Fatal("usage.md に --docs の節が無い")
	}
	for _, tp := range Topics() {
		if !strings.Contains(sec, "`"+tp.Name+"`") {
			t.Errorf("usage.md の --docs の節に話題 %s が無い", tp.Name)
		}
	}
	if _, ok := LookupTopic("nope"); ok {
		t.Error("知らない話題が見つかった")
	}
}

// 使い方の文書は、目次（usage.md）の順に、usage/ のファイルを空行を 1 つずつ挟んでつないだものである。
// 目次には、文書の 3 段目までの見出しが、文書の順に、見出しのあるファイルへのリンクで全部ある。
// ファイルを足すか、見出しを変えて、目次を直し忘れると落ちる。
func TestUsageFiles(t *testing.T) {
	index, err := os.ReadFile("usage.md")
	if err != nil {
		t.Fatal(err)
	}
	// 目次の項目は「  - [見出し](usage/ファイル#アンカー)」の形で、字下げが見出しの段を表す。
	// アンカーは、internal/ui の TestUsageIndexAnchors が確かめる。
	item := regexp.MustCompile(`(?m)^( *)- \[(.+)\]\((usage/[^)#]+\.md)(?:#[^)]*)?\)$`)
	var files, listed []string
	for _, m := range item.FindAllStringSubmatch(string(index), -1) {
		if len(files) == 0 || files[len(files)-1] != m[3] {
			files = append(files, m[3])
		}
		listed = append(listed, m[3]+m[1]+" "+m[2])
	}
	// 埋め込むのは usage/ の直下の *.md だけなので、ほかのファイルとディレクトリは、置いても本体に入らない。
	entries, err := os.ReadDir("usage")
	if err != nil {
		t.Fatal(err)
	}
	name := regexp.MustCompile(`^[0-9]{2}(-[0-9]{2})?-[a-z][a-z0-9-]*\.md$`)
	var want []string
	for _, e := range entries {
		if !e.Type().IsRegular() || !name.MatchString(e.Name()) {
			t.Errorf("usage/%s が、NN-名前.md か NN-MM-名前.md のファイルでない", e.Name())
			continue
		}
		want = append(want, "usage/"+e.Name())
	}
	if !slices.Equal(files, want) {
		t.Fatalf("目次のファイルの順 = %q, want %q", files, want)
	}

	var texts, headings []string
	for i, file := range want {
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		text := string(data)
		texts = append(texts, text)
		// ファイルは見出しで始まり、改行 1 つで終わる。つなぐときに、間の空行が 1 つになる。
		hs := Headings(text)
		if len(hs) == 0 || hs[0].Line != 0 || hs[0].Level > 3 || (hs[0].Level == 1) != (i == 0) {
			t.Errorf("%s が、## か ### の見出し（最初のファイルは #）で始まらない", file)
		}
		if !strings.HasSuffix(text, "\n") || strings.HasSuffix(text, "\n\n") {
			t.Errorf("%s が、改行 1 つで終わらない", file)
		}
		for _, h := range hs {
			switch {
			case h.Level <= 2:
				headings = append(headings, file+" "+h.Title)
			case h.Level == 3:
				headings = append(headings, file+"   "+h.Title)
			}
		}
	}
	if Usage() != strings.Join(texts, "\n") {
		t.Error("埋め込んだ使い方の文書が、目次の順のファイルをつないだものと違う")
	}
	for i := range max(len(listed), len(headings)) {
		var got, want string
		if i < len(listed) {
			got = listed[i]
		}
		if i < len(headings) {
			want = headings[i]
		}
		if got != want {
			t.Fatalf("目次の %d 番目の項目 = %q, want %q", i+1, got, want)
		}
	}
}

// 文書の中の「vi-imitation --docs <話題> <節>」の案内が、どれも本当にある話題と節を指す。
// usage.md の見出しを変えて、案内を直し忘れると落ちる。
func TestDocsReferences(t *testing.T) {
	ref := regexp.MustCompile("`vi-imitation --docs ([a-z-]+)(?: ([^`]+))?`")
	for _, tp := range Topics() {
		for _, m := range ref.FindAllStringSubmatch(tp.Text, -1) {
			target, ok := LookupTopic(m[1])
			if !ok {
				t.Errorf("%s: 知らない話題 %q を指す", tp.Name, m[0])
				continue
			}
			sec := strings.Trim(m[2], "'")
			if sec == "" || strings.HasPrefix(sec, "<") && strings.HasSuffix(sec, ">") {
				continue // 節の無い案内と、<型の名前> のような置き場所
			}
			if _, ok := Section(target.Text, sec); !ok {
				t.Errorf("%s: %s の節 %q が無い", tp.Name, m[1], sec)
			}
		}
	}
}

// 見出しは、コードの囲みの中の # で始まる行を含まない。節は、同じかより上の段の次の見出しの手前までで、下の段の節を含む。
func TestSection(t *testing.T) {
	text := "# 題\n\n## `a` と b\n\n本文\n\n```sh\n# コメント\n```\n\n### 子\n\n子の本文\n\n## 次\n\n次の本文\n"
	hs := Headings(text)
	var titles []string
	for _, h := range hs {
		titles = append(titles, h.Title)
	}
	if got := strings.Join(titles, "|"); got != "題|`a` と b|子|次" {
		t.Errorf("見出し = %q", got)
	}
	want := "## `a` と b\n\n本文\n\n```sh\n# コメント\n```\n\n### 子\n\n子の本文\n"
	for _, title := range []string{"`a` と b", "a と b"} {
		if got, ok := Section(text, title); !ok || got != want {
			t.Errorf("Section(%q) = %q, %v, want %q", title, got, ok, want)
		}
	}
	if got, ok := Section(text, "次"); !ok || got != "## 次\n\n次の本文\n" {
		t.Errorf("Section(次) = %q, %v", got, ok)
	}
	if _, ok := Section(text, "コメント"); ok {
		t.Error("コードの囲みの中の行が節になった")
	}
}
