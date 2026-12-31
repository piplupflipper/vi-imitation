package editor

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// 外での変更の知らせは、操作中の client でなく、そのバッファをタブに持つ client に出す。
// 警告の後の :checktime の問いは、これまでどおり :checktime を実行した client に出る。
//
// req: FR-08
func TestFileCheckClient(t *testing.T) {
	no := false
	rewrite := func(t *testing.T, path string) { t.Helper(); writeExternal(t, path, "new\n") }
	remove := func(t *testing.T, path string) {
		t.Helper()
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
	}
	for _, tt := range []struct {
		name   string
		cfg    Config
		keys   string // 外での変更の前に、client 2 で打つキー
		change func(t *testing.T, path string)
		want   string // client 2 のメッセージの行に含まれる文
	}{
		{"読み直し", Config{}, "l", rewrite, `"b.txt" は外で変更されたので読み直しました`},
		{"消えたファイル", Config{}, "l", remove, `E211: ファイル "b.txt" はもう存在しません`},
		{"読めないファイル", Config{}, "l", func(t *testing.T, path string) {
			t.Helper()
			remove(t, path)
			if err := os.Mkdir(path, 0o700); err != nil {
				t.Fatal(err)
			}
		}, "b.txt を読めません: "},
		{"未変更のバッファの警告", Config{AutoRead: &no}, "l", rewrite, `W11: 警告: 編集を始めた後にファイル "b.txt" が変更されました (:checktime で確かめる)`},
		{"変更のあるバッファの警告", Config{}, "x", rewrite, `W12: 警告: ファイル "b.txt" が変更され、バッファも変更されています (:checktime で確かめる)`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			tt.cfg.CheckInterval = 10 * time.Millisecond
			p := startNoticePair(t, tt.cfg)
			p.b.keys(tt.keys)
			p.settle()
			p.operateFirst()
			tt.change(t, filepath.Join(p.dir, "b.txt"))
			p.waitNotice(p.second, tt.want)
			p.e.do(func() {
				if p.e.op != p.first || p.e.view != p.first {
					t.Error("操作中の client が替わった")
				}
			})
			if !strings.HasPrefix(tt.want, "W1") {
				return
			}
			p.b.keys(":checktime<CR>")
			p.settle()
			if q := p.promptText(); !strings.HasPrefix(q, tt.want[:3]) {
				t.Fatalf(":checktime の問い = %q", q)
			}
			p.eventually("client 2 の画面の問い", func() bool { return strings.Contains(p.b.term.screen(), "(L)oad File:") })
			p.b.keys("l")
			p.settle()
			if got := p.bufferText("b.txt"); got != "new" {
				t.Errorf("(L)oad File の後の b.txt = %q", got)
			}
		})
	}
}

// :checktime が見つけた変更は、すぐに問うので、警告も問いも、:checktime を実行した client に出す。
// 警告だけをバッファの client に出すと、問いに答えた後も、済んだ変更の警告がその画面に残る。
//
// req: FR-08
func TestFileCheckClientAsk(t *testing.T) {
	no := false
	p := startNoticePair(t, Config{CheckInterval: -1, AutoRead: &no})
	writeExternal(t, filepath.Join(p.dir, "b.txt"), "new\n")
	p.keys(":checktime<CR>")
	p.eventually("client 1 の画面の問い", func() bool {
		return p.e.confirming.prompt != nil && strings.Contains(p.term.screen(), "(L)oad File:")
	})
	p.keys("l")
	p.settle()
	if got := p.bufferText("b.txt"); got != "new" {
		t.Errorf("(L)oad File の後の b.txt = %q", got)
	}
	if got := p.clientMessage(2); got != "" {
		t.Errorf("問いに答えた後の client 2 の message = %q", got)
	}
}

// 知らせのファイルの名前は、出す client の作業ディレクトリからの相対パスにする。
func TestFileCheckClientWorkDir(t *testing.T) {
	p := startNoticePair(t, Config{CheckInterval: -1})
	p.e.do(func() { p.second.info.WorkDir = filepath.Dir(p.dir) })
	p.operateFirst()
	writeExternal(t, filepath.Join(p.dir, "b.txt"), "new\n")
	p.e.do(func() { p.e.startCheck(false) })
	p.waitNotice(p.second, `"`+filepath.Join(filepath.Base(p.dir), "b.txt")+`" は外で変更されたので読み直しました`)
}

// どの client のタブでもないバッファの知らせは、操作中の client に出す。
//
// req: FR-08
func TestFileCheckClientNoOwner(t *testing.T) {
	p := startNoticePair(t, Config{CheckInterval: 10 * time.Millisecond})
	p.b.keys("x")
	p.settle()
	p.b.term.closeInput() // 未保存の変更があるので、b.txt のバッファは残る
	p.eventually("client 2 の終わり", func() bool { return len(p.clients()) == 1 })
	p.operateFirst()
	writeExternal(t, filepath.Join(p.dir, "b.txt"), "new\n")
	p.waitNotice(p.first, `W12: 警告: ファイル "b.txt" が変更され、バッファも変更されています`)
}

// バッファをタブに持つ client が hit-enter の問いで一覧を出していれば、知らせは一覧を上書きせず、履歴に残る。
//
// req: FR-08
func TestFileCheckClientKeepsListing(t *testing.T) {
	p := startNoticePair(t, Config{CheckInterval: 10 * time.Millisecond})
	p.b.keys(":ls<CR>")
	p.settle()
	listing := p.clientMessage(2)
	p.operateFirst()
	writeExternal(t, filepath.Join(p.dir, "b.txt"), "new\n")
	p.eventually("読み直し", func() bool { return p.e.viewOf(p.second).cur.buf.Text() == "new" })
	if got := p.clientMessage(2); got != listing || !strings.Contains(listing, "\n") {
		t.Errorf("一覧が替わった: %q, want %q", got, listing)
	}
	if n := p.inHistory("読み直しました"); n != 1 {
		t.Errorf("履歴の知らせ = %d 件, want 1 件", n)
	}
	p.checkHeld("<CR>", "読み直しました")
}

// バッファをタブに持つ client が一覧、コマンドライン、検索の間に届いた知らせは、抜けた後に、その client のメッセージの行に出す。
//
// req: FR-08
func TestFileCheckClientHeld(t *testing.T) {
	no := false
	rewrite := func(p *noticePair, path string) { writeExternal(p.t, path, "new\n") }
	remove := func(p *noticePair, path string) {
		if err := os.Remove(path); err != nil {
			p.t.Fatal(err)
		}
	}
	for _, kind := range []struct {
		name   string
		cfg    Config
		keys   string
		change func(p *noticePair, path string)
		want   string
	}{
		{"読み直し", Config{}, "l", rewrite, `"b.txt" は外で変更されたので読み直しました`},
		{"消えたファイル", Config{}, "l", remove, `E211: ファイル "b.txt" はもう存在しません`},
		{"読めないファイル", Config{}, "l", func(p *noticePair, path string) {
			remove(p, path)
			if err := os.Mkdir(path, 0o700); err != nil {
				p.t.Fatal(err)
			}
		}, "b.txt を読めません: "},
		{"W11", Config{AutoRead: &no}, "l", rewrite, `W11: 警告: 編集を始めた後にファイル "b.txt" が変更されました (:checktime で確かめる)`},
		{"W12", Config{}, "x", rewrite, `W12: 警告: ファイル "b.txt" が変更され、バッファも変更されています (:checktime で確かめる)`},
	} {
		for _, sc := range hiddenScenes {
			t.Run(kind.name+"/"+sc.name, func(t *testing.T) {
				kind.cfg.CheckInterval = -1
				p := startNoticePair(t, kind.cfg)
				p.b.keys(kind.keys + sc.enter)
				p.settle()
				p.operateFirst()
				kind.change(p, filepath.Join(p.dir, "b.txt"))
				p.checkFiles()
				p.checkHeld(sc.leave, kind.want)
			})
		}
	}
	t.Run("W13", func(t *testing.T) {
		p := startNoticePair(t, Config{CheckInterval: -1, AutoRead: &no})
		p.b.keys(":e c.txt<CR>:abc")
		p.settle()
		p.operateFirst()
		writeExternal(t, filepath.Join(p.dir, "c.txt"), "new\n")
		p.checkFiles()
		p.checkHeld("<Esc>", `W13: 警告: 編集を始めた後にファイル "c.txt" が作成されました (:checktime で確かめる)`)
	})
}

// ブランチの切り替えなどで、タブのファイルがいくつも消えたときの警告は、抜けた後に 1 行で出す。続けて打ったキーは、ふだんどおり動く。
//
// req: FR-08
func TestFileCheckClientHeldMany(t *testing.T) {
	p := startNoticePair(t, Config{CheckInterval: -1})
	for _, name := range []string{"c.txt", "d.txt"} {
		if err := os.WriteFile(filepath.Join(p.dir, name), []byte("ccc\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	p.b.keys(":e c.txt<CR>:e d.txt<CR>:b b.txt<CR>:ls<CR>")
	p.settle()
	p.operateFirst()
	for _, name := range []string{"b.txt", "c.txt", "d.txt"} {
		if err := os.Remove(filepath.Join(p.dir, name)); err != nil {
			t.Fatal(err)
		}
	}
	p.checkFiles()
	p.b.keys("A") // 一覧を閉じ、行末で入力を始める
	p.settle()
	if got, want := p.clientMessage(2), `E211: ファイル "d.txt" はもう存在しません（ほか 2 件。:messages）`; got != want {
		t.Errorf("message = %q, want %q", got, want)
	}
	if n := p.inHistory("E211"); n != 3 {
		t.Errorf("履歴の警告 = %d 件, want 3 件", n)
	}
	p.b.keys("<Space>")
	p.settle()
	p.b.keys("z<Esc>")
	p.settle()
	if got := p.bufferText("b.txt"); got != "bbb z" {
		t.Errorf("A の後の <Space> と z: b.txt = %q", got)
	}
}

// checkFiles は、外での変更を 1 回確かめ、結果を反映し終えるまで待つ。
func (p *noticePair) checkFiles() {
	p.t.Helper()
	p.e.do(func() { p.e.startCheck(false) })
	p.eventually("外での変更の確認", func() bool { return !p.e.fileCheck.running })
}

// 取っておいた W11〜W13 の警告は、出すまでの間に別の client で問いに答えたら、済んだ変更の警告なので出さない。
//
// req: FR-08
func TestFileCheckClientHeldAnswered(t *testing.T) {
	no := false
	p := startNoticePair(t, Config{CheckInterval: -1, AutoRead: &no})
	p.b.keys(":abc")
	p.settle()
	p.operateFirst()
	writeExternal(t, filepath.Join(p.dir, "b.txt"), "new\n")
	p.checkFiles()
	p.keys(":checktime<CR>")
	p.settle()
	if q := p.promptText(); !strings.HasPrefix(q, "W11") {
		t.Fatalf(":checktime の問い = %q", q)
	}
	p.keys("l")
	p.settle()
	p.b.keys("<Esc>")
	p.settle()
	if got := p.clientMessage(2); got != "" {
		t.Errorf("client 2 の message = %q", got)
	}
}
