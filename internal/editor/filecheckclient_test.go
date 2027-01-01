package editor

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// checkFiles は、外での変更を 1 回確かめ、結果を反映し終えるまで待つ。
func (p *noticePair) checkFiles() {
	p.t.Helper()
	p.e.do(func() { p.e.startCheck(false) })
	p.eventually("外での変更の確認", func() bool { return !p.e.fileCheck.running })
}

// remove は、ファイル name を消す。
func (p *noticePair) remove(name string) {
	p.t.Helper()
	if err := os.Remove(filepath.Join(p.dir, name)); err != nil {
		p.t.Fatal(err)
	}
}

// fileNotices は、client 2 の b.txt の外での変更の知らせの種類である。
var fileNotices = []struct {
	name string
	// noRead は、autoread を無効にすることである。
	noRead bool
	// keys は、外での変更の前に、client 2 で打つキーである。
	keys   string
	change func(p *noticePair)
	want   string
	// urgent は、誤りか警告で、操作中の client にも出すことである。
	urgent bool
}{
	{"読み直し", false, "l", rewriteB, `"b.txt" は外で変更されたので読み直しました`, false},
	{"消えたファイル", false, "l", func(p *noticePair) { p.remove("b.txt") }, `E211: ファイル "b.txt" はもう存在しません`, true},
	{"読めないファイル", false, "l", func(p *noticePair) {
		p.remove("b.txt")
		if err := os.Mkdir(filepath.Join(p.dir, "b.txt"), 0o700); err != nil {
			p.t.Fatal(err)
		}
	}, "b.txt を読めません: ", true},
	{"未変更のバッファの警告", true, "l", rewriteB, `W11: 警告: 編集を始めた後にファイル "b.txt" が変更されました (:checktime で確かめる)`, true},
	{"変更のあるバッファの警告", false, "x", rewriteB, `W12: 警告: ファイル "b.txt" が変更され、バッファも変更されています (:checktime で確かめる)`, true},
}

// rewriteB は、b.txt を外から書き換える。
func rewriteB(p *noticePair) { writeExternal(p.t, filepath.Join(p.dir, "b.txt"), "new\n") }

// 外での変更の誤りと警告は、操作中の client と、そのバッファをタブに持つ client の両方に出し、読み直した知らせは、後者だけに出す。
// 警告の後の :checktime の問いは、これまでどおり :checktime を実行した client に出る。
//
// req: FR-08
func TestFileCheckClient(t *testing.T) {
	for _, tt := range fileNotices {
		t.Run(tt.name, func(t *testing.T) {
			autoRead := !tt.noRead
			p := startNoticePair(t, Config{CheckInterval: 10 * time.Millisecond, AutoRead: &autoRead})
			p.b.keys(tt.keys)
			p.settle()
			p.operateFirst()
			tt.change(p)
			first, history := "", 0
			if tt.urgent {
				first, history = tt.want, 1
			}
			p.waitMessages(first, tt.want)
			if n := p.inHistory(tt.want); n != history {
				t.Errorf("履歴の知らせ = %d 件, want %d 件", n, history)
			}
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

// バッファをタブに持つ client が、一覧、コマンドライン、検索の途中なら、知らせはそれを壊さない。
// 誤りと警告は操作中の client に出し、読み直した知らせは履歴だけに残す。
//
// req: FR-08
func TestFileCheckClientHidden(t *testing.T) {
	for _, tt := range fileNotices {
		for _, sc := range hiddenScenes {
			t.Run(tt.name+"/"+sc.name, func(t *testing.T) {
				autoRead := !tt.noRead
				p := startNoticePair(t, Config{CheckInterval: -1, AutoRead: &autoRead})
				p.b.keys(tt.keys)
				p.checkHidden(sc.enter, sc.leave, tt.want, tt.urgent, func() { tt.change(p); p.checkFiles() })
			})
		}
	}
}

// :checktime が見つけた変更は、すぐに問うので、警告も問いも、:checktime を実行した client だけに出す。
// 警告だけをバッファの client にも出すと、問いに答えた後も、済んだ変更の警告がその画面に残る。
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
	p.remove("b.txt")
	p.checkFiles()
	p.waitMessages(`"b.txt"`, `"`+filepath.Join(filepath.Base(p.dir), "b.txt")+`"`)
}

// どの client のタブでもないバッファの知らせは、操作中の client に出す。client が 1 つなので、警告は履歴に残さない。
//
// req: FR-08
func TestFileCheckClientNoOwner(t *testing.T) {
	p := startNoticePair(t, Config{CheckInterval: 10 * time.Millisecond})
	p.b.keys("x")
	p.settle()
	p.b.term.closeInput() // 未保存の変更があるので、b.txt のバッファは残る
	p.eventually("client 2 の終わり", func() bool { return len(p.clients()) == 1 })
	p.operateFirst()
	rewriteB(p)
	const want = `W12: 警告: ファイル "b.txt" が変更され、バッファも変更されています`
	p.eventually(want, func() bool { return strings.Contains(p.messageInLoop().Text, want) })
	if n := p.inHistory("W12"); n != 0 {
		t.Errorf("履歴の警告 = %d 件", n)
	}
}

// ブランチの切り替えなどで、タブのファイルがいくつも消えたら、どちらの client にも、最後の警告を 1 行で出し、すべてを履歴に残す。
//
// req: FR-08
func TestFileCheckClientMany(t *testing.T) {
	p := startNoticePair(t, Config{CheckInterval: -1})
	for _, name := range []string{"c.txt", "d.txt"} {
		if err := os.WriteFile(filepath.Join(p.dir, name), []byte("ccc\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	p.b.keys(":e c.txt<CR>:e d.txt<CR>:b b.txt<CR>")
	p.settle()
	p.operateFirst()
	for _, name := range []string{"b.txt", "c.txt", "d.txt"} {
		p.remove(name)
	}
	p.checkFiles()
	const last = `E211: ファイル "d.txt" はもう存在しません`
	p.waitMessages(last, last)
	if n := p.inHistory("E211"); n != 3 {
		t.Errorf("履歴の警告 = %d 件, want 3 件", n)
	}
	p.b.keys("A")
	p.settle()
	p.b.keys("<Space>")
	p.settle()
	p.b.keys("z<Esc>")
	p.settle()
	if got := p.bufferText("b.txt"); got != "bbb z" {
		t.Errorf("A の後の <Space> と z: b.txt = %q", got)
	}
}
