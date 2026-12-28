package extmgr

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// tagExt は、files を足した拡張機能をコミットし、名前 tag のタグを付けて、コミットのハッシュを返す。中身が "" のファイルは消す。
func (r *repo) tagExt(tag string, files map[string]string) string {
	r.t.Helper()
	for name, body := range files {
		if body == "" {
			remove(r.t, r.dir, name)
		} else {
			put(r.t, r.dir, name, body)
		}
	}
	c := r.commitExt(tag)
	r.git("tag", tag)
	return c
}

// wantFile は、dir の下の name の中身が want であることを確かめる。
func wantFile(t *testing.T, dir, name, want string) {
	t.Helper()
	if b, err := os.ReadFile(filepath.Join(dir, name)); err != nil || string(b) != want {
		t.Errorf("%s = %q, %v; want %q", name, b, err, want)
	}
}

// 版の間で改行と ident の属性が変わっても、利用者が変えていないソースは更新する。
// git checkout は中身の変わらないファイルを書き直さないので、前の版の属性で書き出したファイルが残る（PR #1060 のレビュー）。
func TestSyncAttributesChanged(t *testing.T) {
	t.Parallel()
	const source = "// $Id$\nx\n"
	for name, attr := range map[string]string{"改行": "*.txt text eol=crlf\n", "ident": "*.txt ident\n", "両方": "*.txt text eol=crlf ident\n"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := newRepo(t)
			r.tagExt("v1", map[string]string{".gitattributes": attr, "a.txt": source})
			r.tagExt("v2", map[string]string{".gitattributes": ""})
			r.tagExt("v3", map[string]string{"other": "x"})
			e := newEnv(t)
			for _, v := range []string{"v1", "v2", "v3"} {
				out := e.sync(t, Spec{Name: "hello", Repo: r.dir, Version: v})
				if out[0].Err != nil {
					t.Fatalf("%s: %v", v, out[0].Err)
				}
				if v != "v2" {
					continue
				}
				// 同じ秒に書いたファイルは、git が中身を比べ直して書き直すことがあるので、前の属性で書き出した形にそろえる。
				form := source
				if strings.Contains(attr, "ident") {
					form = strings.ReplaceAll(form, "$Id$", "$Id: "+blobHash([]byte(source), 40)+" $")
				}
				if strings.Contains(attr, "crlf") {
					form = strings.ReplaceAll(form, "\n", "\r\n")
				}
				put(t, e.source(t, "hello").dir, "a.txt", form)
			}
			e.wantRuns(t, "hello", "v3")
		})
	}
}

// clean の変換が捨てる部分に利用者が書いた中身は、git add や git status がインデックスの時刻を控え直した後でも、残して失敗にする（#1055）。
func TestSyncKeepsChangesHiddenByClean(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name, attr, body string
		// edit は、取り出した中身から、同じ大きさの変更を作る。git status は、大きさが違えば中身を比べずに変更ありとする。
		edit func(string) string
		// filter は、filter の属性を .git/info/attributes に付け、控え直した後に外すことである。
		filter bool
	}{
		{name: "$Id$ の中の文", attr: "*.txt ident\n", body: "$Id$\nx\n", edit: func(s string) string {
			i := strings.Index(s, " $")
			return "$Id: " + strings.Repeat("m", i-len("$Id: ")) + s[i:]
		}},
		{name: "$Id$ の中の空白のある文", attr: "*.txt ident\n", body: "$Id$\nx\n", edit: func(s string) string {
			i := strings.Index(s, " $")
			return "$Id: my note " + strings.Repeat("m", i-len("$Id: my note ")) + s[i:]
		}},
		{name: "一部の行の CRLF", attr: "*.txt text\n", body: "a\nb\n", edit: func(string) string { return "a\r\nb\n" }},
		{name: "フィルターが捨てる部分", body: "a xxxxxx\n", edit: func(string) string { return "a SECRET\n" }, filter: true},
	} {
		for _, refresh := range []string{"add", "status"} {
			t.Run(tt.name+"/"+refresh, func(t *testing.T) {
				t.Parallel()
				r := newRepo(t)
				attr := tt.attr
				if attr == "" {
					attr = "# none\n"
				}
				r.tagExt("v1", map[string]string{".gitattributes": attr, "a.txt": tt.body})
				r.tagExt("v2", map[string]string{"a.txt": tt.body + "more\n"})
				e := newEnv(t)
				e.sync(t, Spec{Name: "hello", Repo: r.dir, Version: "v1"})
				src := e.source(t, "hello")
				if tt.filter {
					put(t, src.dir, ".git/info/attributes", "a.txt filter=strip\n")
					src.git("config", "filter.strip.clean", "sed s/SECRET/xxxxxx/")
				}
				b, err := os.ReadFile(filepath.Join(src.dir, "a.txt"))
				if err != nil {
					t.Fatal(err)
				}
				mine := tt.edit(string(b))
				if mine == string(b) {
					t.Fatalf("変更が無い: %q", mine)
				}
				put(t, src.dir, "a.txt", mine)
				src.git(refresh)
				if refresh == "add" {
					src.git("add", "a.txt")
				}
				if tt.filter {
					remove(t, src.dir, ".git/info/attributes")
				}
				out := e.sync(t, Spec{Name: "hello", Repo: r.dir, Version: "v2"})
				wantOutcomes(t, out, Outcome{Name: "hello", Action: ActionFailed})
				if !strings.Contains(fmt.Sprint(out[0].Err), `"a.txt"`) {
					t.Errorf("Err = %v, want a.txt を含む", out[0].Err)
				}
				wantFile(t, src.dir, "a.txt", mine)
			})
		}
	}
}

// 属性の変わる取り出しの途中で止まっても、index.lock を消せば復帰する（PR #1060 のレビューの入力 B）。
func TestSyncRecoversInterruptedAttributes(t *testing.T) {
	t.Parallel()
	const lf, crlf = "*.txt text eol=lf\n", "*.txt text eol=crlf\n"
	for _, tt := range []struct {
		name, before, after string
		// file と partial は、書き終わる前に止まった形にするファイルと、その中身である。
		file, partial string
	}{
		{name: "CRLF から LF", before: crlf, after: lf, file: "+a.txt", partial: "new\nli"},
		// "+a.txt" は ".gitattributes" より先に書き出される。書きかけは、今の作業ツリーに無い属性の形になる。
		{name: "LF から CRLF", before: lf, after: crlf, file: "+a.txt", partial: "new\r\nli"},
	} {
		// 属性のファイルが新しいときと、まだ古いとき。
		for _, attrWritten := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s、属性を書いた=%v", tt.name, attrWritten), func(t *testing.T) {
				t.Parallel()
				r := newRepo(t)
				r.tagExt("v1", map[string]string{".gitattributes": tt.before, "+a.txt": "old\nline\n", "kill": "1\n", "z.txt": "old\nline\n"})
				c2 := r.tagExt("v2", map[string]string{".gitattributes": tt.after, "+a.txt": "new\nline\n", "kill": "2\n", "z.txt": "new\nline\n"})
				e := newEnv(t)
				e.sync(t, Spec{Name: "hello", Repo: r.dir, Version: "v1"})
				attr := filepath.Join(t.TempDir(), "attr")
				if err := os.WriteFile(attr, []byte("kill filter=kill\n"), 0o600); err != nil {
					t.Fatal(err)
				}
				e.setGitConfig(t, fmt.Sprintf("[core]\n\tattributesFile = %s\n[filter \"kill\"]\n\tsmudge = kill -9 $PPID\n", attr))
				out := e.sync(t, Spec{Name: "hello", Repo: r.dir, Version: "v2"})
				wantOutcomes(t, out, Outcome{Name: "hello", Action: ActionFailed})
				e.opts.Env = testEnv

				src := e.source(t, "hello")
				wantFile(t, src.dir, ".gitattributes", tt.after)
				if b, err := os.ReadFile(filepath.Join(src.dir, "z.txt")); err != nil || !strings.HasPrefix(string(b), "old") {
					t.Fatalf("z.txt = %q, %v; want 前の版のまま", b, err)
				}
				put(t, src.dir, tt.file, tt.partial)
				if !attrWritten {
					put(t, src.dir, ".gitattributes", tt.before)
				}
				if err := os.Remove(filepath.Join(src.dir, ".git", "index.lock")); err != nil {
					t.Fatal(err)
				}
				wantOutcomes(t, e.sync(t, Spec{Name: "hello", Repo: r.dir, Version: "v2"}), Outcome{Name: "hello", Action: ActionUpdated, Commit: c2})
				e.wantRuns(t, "hello", "v2")
			})
		}
	}
}

// ファイル全体の改行を CRLF に変えただけの変更は、消える文が無いので、更新で元に戻す。一部の行だけの変更は失敗にする（#1055）。
func TestSyncLineEndings(t *testing.T) {
	t.Parallel()
	r := newUnsavedRepo(t)
	for body, want := range map[string]Action{
		strings.ReplaceAll(longV1, "\n", "\r\n"):     ActionUpdated,
		strings.Replace(longV1, "\n", "\r\n", 1):     ActionFailed,
		strings.TrimSuffix(longV1, "\n") + "\r\n":    ActionFailed,
		strings.ReplaceAll(longV1, "\n", "\r\r\n"):   ActionFailed,
		strings.ReplaceAll(longV1, "\n", "\r"):       ActionFailed,
		strings.ReplaceAll(longV1, "\n", "\r\n\r\n"): ActionFailed,
	} {
		t.Run(strconv.Quote(body), func(t *testing.T) {
			t.Parallel()
			e := newEnv(t)
			e.sync(t, r.spec("hello", "v1"))
			src := e.source(t, "hello")
			put(t, src.dir, "long.txt", body)
			wantOutcomes(t, e.sync(t, r.spec("hello", "v2")), Outcome{Name: "hello", Action: want})
			if want == ActionFailed {
				wantFile(t, src.dir, "long.txt", body)
			}
		})
	}
}

// 終わらないフィルターは、上限の時間で止め、比べられないものとして失敗にする。フィルターのプロセスを残さない（PR #1060 のレビュー）。
func TestSyncStuckFilter(t *testing.T) {
	t.Parallel()
	r := newRepo(t)
	r.tagExt("v1", map[string]string{".gitattributes": "*.bin filter=slow\n", "x.bin": "pointer\n", "y.bin": "pointer\n"})
	c2 := r.tagExt("v2", map[string]string{"other": "x"})
	e := newEnv(t)
	e.setGitConfig(t, "[filter \"slow\"]\n\tsmudge = sed s/pointer/content/\n")
	e.sync(t, Spec{Name: "hello", Repo: r.dir, Version: "v1"})
	src := e.source(t, "hello")
	wantFile(t, src.dir, "x.bin", "content\n")

	pids := filepath.Join(t.TempDir(), "pids")
	e.setGitConfig(t, fmt.Sprintf("[filter \"slow\"]\n\tsmudge = \"echo $$ >>'%s'; sleep 1000 & echo $! >>'%s'; wait\"\n", pids, pids))
	s := newSyncer(e.opts)
	s.filterTimeout = 2 * time.Second
	out, err := s.sync(context.Background(), []Spec{{Name: "hello", Repo: r.dir, Version: "v2"}})
	if err != nil {
		t.Fatal(err)
	}
	wantOutcomes(t, out, Outcome{Name: "hello", Action: ActionFailed})
	for _, want := range []string{`"x.bin"（比べられない: git のフィルターが 2s 以内に終わらない）`, `"y.bin"（比べられない: git のフィルターが 2s 以内に終わらない）`} {
		if !strings.Contains(fmt.Sprint(out[0].Err), want) {
			t.Errorf("Err = %v, want %s を含む", out[0].Err, want)
		}
	}
	wantFile(t, src.dir, "x.bin", "content\n")

	b, err := os.ReadFile(pids)
	fields := strings.Fields(string(b))
	// 期限はすべてのファイルで 1 つなので、2 つ目のファイルのフィルターは起動しない。
	if err != nil || len(fields) != 2 {
		t.Fatalf("フィルターのプロセス = %q, %v; want 2 つ", b, err)
	}
	for _, f := range fields {
		pid, err := strconv.Atoi(f)
		if err != nil {
			t.Fatal(err)
		}
		// 止めたプロセスは、init が回収するまでゾンビとして残ることがある。
		for i := 0; !processGone(pid); i++ {
			if i > 100 {
				t.Errorf("フィルターのプロセス %d が残っている", pid)
				break
			}
			time.Sleep(50 * time.Millisecond)
		}
	}

	// 案内どおりにファイルを消すと、更新が進む。
	e.opts.Env = testEnv
	remove(t, src.dir, "x.bin")
	remove(t, src.dir, "y.bin")
	wantOutcomes(t, e.sync(t, Spec{Name: "hello", Repo: r.dir, Version: "v2"}), Outcome{Name: "hello", Action: ActionUpdated, Commit: c2})
}

// processGone は、プロセス pid が無いか、終わって回収を待っていることを返す。
func processGone(pid int) bool {
	if errors.Is(syscall.Kill(pid, 0), syscall.ESRCH) {
		return true
	}
	b, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		return errors.Is(err, os.ErrNotExist)
	}
	_, state, _ := strings.Cut(string(b), ") ")
	return strings.HasPrefix(state, "Z")
}

// 誤りの文のとおりに変更を捨てると、次の Sync で更新される（PR #1060 のレビュー）。
func TestSyncUnsavedGuide(t *testing.T) {
	t.Parallel()
	r := newUnsavedRepo(t)
	for _, tt := range []struct {
		name    string
		prepare func(t *testing.T, src source)
		// want と notWant は、誤りの 1 行目に含む文と、含まない文である。
		want, notWant string
		// remove は、文のとおりに消すファイルである。
		remove string
	}{
		{name: "追跡していないファイル", want: "消してから", notWant: "git reset", remove: "note.txt", prepare: func(t *testing.T, src source) {
			t.Helper()
			put(t, src.dir, "note.txt", "mine")
		}},
		{name: "git add した変更", want: "git reset", remove: "main.go", prepare: func(t *testing.T, src source) {
			t.Helper()
			put(t, src.dir, "main.go", "mine")
			src.git("add", "main.go")
		}},
		{name: "git add した新しいファイル", want: "git reset", remove: "note.txt", prepare: func(t *testing.T, src source) {
			t.Helper()
			put(t, src.dir, "note.txt", "mine")
			src.git("add", "note.txt")
		}},
		{name: "git add した後に戻した", want: "git reset", prepare: func(t *testing.T, src source) {
			t.Helper()
			put(t, src.dir, "long.txt", "mine")
			src.git("add", "long.txt")
			put(t, src.dir, "long.txt", longV1)
		}},
		{name: "入れ子の git リポジトリ", want: "別の場所へ移すか消して", notWant: "ブランチを作って", remove: "nested", prepare: func(t *testing.T, src source) {
			t.Helper()
			put(t, src.dir, "nested/a", "mine")
			(&repo{t: t, dir: filepath.Join(src.dir, "nested")}).git("init", "--quiet")
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			e := newEnv(t)
			e.sync(t, r.spec("hello", "v1"))
			src := e.source(t, "hello")
			tt.prepare(t, src)
			out := e.sync(t, r.spec("hello", "v2"))
			wantOutcomes(t, out, Outcome{Name: "hello", Action: ActionFailed})
			first, _, _ := strings.Cut(fmt.Sprint(out[0].Err), "\n")
			if !strings.Contains(first, tt.want) || (tt.notWant != "" && strings.Contains(first, tt.notWant)) {
				t.Errorf("誤りの 1 行目 = %q, want %q を含み、%q を含まない", first, tt.want, tt.notWant)
			}
			if tt.want == "git reset" {
				src.git("reset", "--quiet")
			}
			if tt.remove != "" {
				remove(t, src.dir, tt.remove)
			}
			wantOutcomes(t, e.sync(t, r.spec("hello", "v2")), Outcome{Name: "hello", Action: ActionUpdated, Commit: r.c2})
			e.wantRuns(t, "hello", "v2")
		})
	}
}

// 取り出した submodule は、HEAD と目的のコミットの両方にあり、submodule.recurse が有効でなければ、中を変えずに更新する。
// ほかのときは、取り出しか後始末が中を消すので、失敗にする（#1055）。
func TestSyncSubmodule(t *testing.T) {
	t.Parallel()
	lib := newRepo(t)
	lib.commit(map[string]string{"lib.txt": "lib\n"})
	r := newRepo(t)
	r.git("-c", "protocol.file.allow=always", "submodule", "--quiet", "add", lib.dir, "third_party/lib")
	r.tagExt("v1", nil)
	r.tagExt("v2", map[string]string{"other": "x"})
	r.git("rm", "--quiet", "-f", "third_party/lib")
	r.tagExt("v3", nil)

	for _, tt := range []struct {
		name, version string
		local, global string
		want          string // 誤りに含む文。空なら更新する
	}{
		{name: "両方にある", version: "v2"},
		{name: "recurse を false にした", version: "v2", local: "false", global: "true"},
		{name: "ソースの設定の recurse", version: "v2", local: "true", want: "submodule.recurse が有効"},
		{name: "利用者の全体の設定の recurse", version: "v2", global: "true", want: "submodule.recurse が有効"},
		{name: "目的のコミットに無い", version: "v3", want: "入れ子の git リポジトリを別の場所へ移すか消して"},
		{name: "目的のコミットに無く、recurse が有効", version: "v3", local: "true", want: "入れ子の git リポジトリを別の場所へ移すか消して"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			e := newEnv(t)
			if tt.global != "" {
				e.setGitConfig(t, "[submodule]\n\trecurse = "+tt.global+"\n")
			}
			e.sync(t, Spec{Name: "hello", Repo: r.dir, Version: "v1"})
			src := e.source(t, "hello")
			src.git("-c", "protocol.file.allow=always", "submodule", "--quiet", "update", "--init")
			if tt.local != "" {
				src.git("config", "submodule.recurse", tt.local)
			}
			put(t, src.dir, "third_party/lib/lib.txt", "mine")
			put(t, src.dir, "third_party/lib/note.txt", "mine")
			out := e.sync(t, Spec{Name: "hello", Repo: r.dir, Version: tt.version})
			wantFile(t, src.dir, "third_party/lib/lib.txt", "mine")
			wantFile(t, src.dir, "third_party/lib/note.txt", "mine")
			if tt.want == "" {
				wantOutcomes(t, out, Outcome{Name: "hello", Action: ActionUpdated})
				return
			}
			wantOutcomes(t, out, Outcome{Name: "hello", Action: ActionFailed})
			text := fmt.Sprint(out[0].Err)
			for _, want := range []string{`"third_party/lib/"（`, tt.want} {
				if !strings.Contains(text, want) {
					t.Errorf("Err = %v, want %q を含む", text, want)
				}
			}
			// 文のとおりに操作すると、更新が進む。
			recurse := tt.local == "true" || tt.global == "true"
			if got := strings.Contains(text, "git config submodule.recurse false を実行する"); got != recurse {
				t.Errorf("Err = %v, submodule.recurse の案内 = %v, want %v", text, got, recurse)
			}
			if recurse {
				src.git("config", "submodule.recurse", "false")
			}
			if tt.version == "v3" {
				remove(t, src.dir, "third_party/lib")
			}
			wantOutcomes(t, e.sync(t, Spec{Name: "hello", Repo: r.dir, Version: tt.version}), Outcome{Name: "hello", Action: ActionUpdated})
			if tt.version == "v2" {
				wantFile(t, src.dir, "third_party/lib/lib.txt", "mine")
			}
		})
	}

	// HEAD で追跡しているファイルのあるディレクトリが submodule に替わるとき、取り出しはそのファイルを消す。
	t.Run("ディレクトリが submodule に替わる", func(t *testing.T) {
		t.Parallel()
		r := newRepo(t)
		r.tagExt("v1", map[string]string{"lib/lib.txt": "lib\n"})
		r.git("rm", "--quiet", "-r", "lib")
		r.git("-c", "protocol.file.allow=always", "submodule", "--quiet", "add", lib.dir, "lib")
		r.tagExt("v2", nil)
		e := newEnv(t)
		e.sync(t, Spec{Name: "hello", Repo: r.dir, Version: "v1"})
		src := e.source(t, "hello")
		put(t, src.dir, "lib/lib.txt", "mine")
		(&repo{t: t, dir: filepath.Join(src.dir, "lib")}).git("init", "--quiet")
		wantOutcomes(t, e.sync(t, Spec{Name: "hello", Repo: r.dir, Version: "v2"}), Outcome{Name: "hello", Action: ActionFailed})
		wantFile(t, src.dir, "lib/lib.txt", "mine")
	})
}

// ソースのディレクトリが symlink なら、その先の中身を確かめる（PR #1060 のレビュー）。
func TestSyncSymlinkedSource(t *testing.T) {
	t.Parallel()
	r := newUnsavedRepo(t)
	e := newEnv(t)
	e.sync(t, r.spec("hello", "v1"))
	src := e.source(t, "hello")
	clone := filepath.Join(t.TempDir(), "clone")
	if err := os.Rename(src.dir, clone); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(clone, src.dir); err != nil {
		t.Fatal(err)
	}
	put(t, clone, "note.txt", "mine")
	out := e.sync(t, r.spec("hello", "v2"))
	wantOutcomes(t, out, Outcome{Name: "hello", Action: ActionFailed})
	if !strings.Contains(fmt.Sprint(out[0].Err), `: "note.txt"。`) {
		t.Errorf("Err = %v, want note.txt だけ", out[0].Err)
	}
	wantFile(t, clone, "note.txt", "mine")
	remove(t, clone, "note.txt")
	wantOutcomes(t, e.sync(t, r.spec("hello", "v2")), Outcome{Name: "hello", Action: ActionUpdated, Commit: r.c2})
	wantFile(t, clone, "long.txt", longV2)
}

// メモリに入らない大きさのファイルは、丸ごと読まずに比べる（PR #1060 のレビュー）。丸ごと読むと、テストのプロセスごと落ちる。
func TestSyncHugeFile(t *testing.T) {
	t.Parallel()
	r := newUnsavedRepo(t)
	e := newEnv(t)
	e.sync(t, r.spec("hello", "v1"))
	path := filepath.Join(e.source(t, "hello").dir, "long.txt")
	const size = 8 << 40
	if err := os.Truncate(path, size); err != nil {
		t.Skipf("疎なファイルを作れない: %v", err)
	}
	t.Cleanup(func() { _ = os.Remove(path) })
	out := e.sync(t, r.spec("hello", "v2"))
	wantOutcomes(t, out, Outcome{Name: "hello", Action: ActionFailed})
	if !strings.Contains(fmt.Sprint(out[0].Err), `"long.txt"。`) {
		t.Errorf("Err = %v, want long.txt", out[0].Err)
	}
	if info, err := os.Stat(path); err != nil || info.Size() != size {
		t.Errorf("long.txt = %v, %v; want 大きさ %d", info, err, int64(size))
	}
}
