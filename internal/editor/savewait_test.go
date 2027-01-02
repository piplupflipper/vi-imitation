package editor

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/internal/exthost"
	"github.com/piplupflipper/vi-imitation/internal/option"
	"github.com/piplupflipper/vi-imitation/internal/rpc"
)

// 保存の前の整形（buffer/willSave）の応答を待つ間に届いた編集が、続きの動作（:wq の :q など）で失われないことのテストである（#1265）。

// editWatcher は、書いた buffer/edit を sent へ知らせる、標準出力の代わりである。
// 代役が、buffer/edit を送り終えてから buffer/willSave に応答し、本体に必ずこの順で届けるために使う。
type editWatcher struct {
	io.Writer
	sent chan struct{}
}

func (w editWatcher) Write(p []byte) (int, error) {
	n, err := w.Writer.Write(p)
	if bytes.Contains(p, []byte(ext.MethodBufferEdit)) {
		w.sent <- struct{}{}
	}
	return n, err
}

// runSaveEdit は、fakeSaveEdit の動きである。buffer/willSave を受けたら、応答の前にバッファの先頭へ行 EXT を足す buffer/edit を送り、
// その応答を結果 edit に書く。plan は、次の語を "," で区切ったものである。
//
//   - edit=<名前>: 編集するファイルの名前。無ければ編集しない
//   - format: 先頭に行 FMT を足す編集を、保存の前の編集として返す
//   - after: 編集の元の版を、format の編集を適用した後の版にする（前の拡張機能の整形を見てから送った編集の代わり）
//   - always: 保存のたびに編集する。無ければ 1 回だけ編集する
//   - late: 応答の後、結果の置き場にファイル go ができてから編集する
func runSaveEdit(plan string, results fakeResults) int {
	words := strings.Split(plan, ",")
	var target string
	for _, w := range words {
		if name, ok := strings.CutPrefix(w, "edit="); ok {
			target = name
		}
	}
	type doc struct {
		name    string
		version ext.Version
	}
	var mu sync.Mutex
	docs := map[ext.BufferID]*doc{}
	edited := false
	top := func(text string) []ext.Edit { return []ext.Edit{{Text: text + "\n"}} }
	done, ready := make(chan struct{}), make(chan struct{})
	out := editWatcher{Writer: os.Stdout, sent: make(chan struct{}, 16)}
	var conn *rpc.Conn
	edit := func(shift ext.Version) {
		mu.Lock()
		var p ext.BufferEditParams
		for id, d := range docs {
			if d.name == target {
				p = ext.BufferEditParams{Buffer: id, Transaction: ext.Transaction{BaseVersion: d.version + shift, Edits: top("EXT")}}
			}
		}
		mu.Unlock()
		var r ext.BufferEditResult
		err := conn.Call(context.Background(), ext.MethodBufferEdit, p, &r)
		results.add("edit", fmt.Sprintf("applied=%v err=%v\n", r.Applied, err))
	}
	conn = rpc.NewConn(os.Stdin, out, rpc.HandlerFuncs{
		Request: func(_ context.Context, req *rpc.Request, reply rpc.Replier) {
			switch req.Method {
			case ext.MethodInitialize:
				_ = reply(ext.InitializeResult{APIVersion: ext.APIVersion}, nil)
			case ext.MethodBufferWillSave:
				<-ready
				var p ext.BufferWillSaveParams
				_ = json.Unmarshal(req.Params, &p)
				var res ext.BufferWillSaveResult
				var shift ext.Version
				if slices.Contains(words, "format") {
					res.Formatted = true
					res.Transaction = &ext.Transaction{BaseVersion: p.Version, Edits: top("FMT")}
				}
				if slices.Contains(words, "after") {
					shift = 1
				}
				if target != "" && (!edited || slices.Contains(words, "always")) {
					edited = true
					if slices.Contains(words, "late") {
						go func() {
							for deadline := time.Now().Add(30 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
								if _, err := os.Stat(results.path("go")); err == nil { //nolint:gosec // G703: テストが渡した一時ディレクトリの中のパスである
									edit(shift)
									return
								}
							}
						}()
					} else {
						go edit(shift)
						<-out.sent
					}
				}
				_ = reply(res, nil)
			default:
				_ = reply(ext.PingResult{}, nil)
			}
		},
		Notification: func(_ context.Context, n *rpc.Notification) {
			mu.Lock()
			defer mu.Unlock()
			switch n.Method {
			case ext.MethodBufferOpen:
				var p ext.BufferOpenParams
				_ = json.Unmarshal(n.Params, &p)
				docs[p.Buffer] = &doc{name: filepath.Base(p.Path), version: p.Version}
			case ext.MethodBufferChange:
				var p ext.BufferChangeParams
				_ = json.Unmarshal(n.Params, &p)
				if d := docs[p.Buffer]; d != nil {
					d.version = p.ToVersion
				}
			case ext.MethodShutdown:
				close(done)
			}
		},
	})
	close(ready)
	select {
	case <-done:
	case <-conn.Done():
	}
	_ = conn.Close()
	return 0
}

// saveEditSpec は、動き方 plan の拡張機能 fakeSaveEdit の定義を返す。ID は、結果を outputOf で読めるように fake にする。
func saveEditSpec(t *testing.T, plan string) exthost.Spec {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	return exthost.Spec{Dir: dir, Manifest: ext.Manifest{
		ID: "fake", Command: exe, Args: []string{fakeExtFlag, fakeSaveEdit + plan, dir}, SaveHook: true,
		Activation: []ext.Activation{{On: ext.ActivationStartup}},
	}}
}

// startSaveEdit は、client 1 で a.txt を、client 2 で a2.txt と b.txt を開き、拡張機能 fakeSaveEdit を動き方 plan で稼働中にする。
// client 2 のカーソルは b.txt にある。allClients は、設定 quitAll.allClients の値である。
func startSaveEdit(t *testing.T, plan, dir string, allClients bool) (*harness, *handoverPeer) {
	t.Helper()
	h := start(t, Config{
		WorkDir: dir, CheckInterval: -1, Extensions: []exthost.Spec{saveEditSpec(t, plan)}, ElevateCommand: []string{"/fake/doas"},
		Options: map[string]option.Value{option.QuitAllAllClients: option.BoolValue(allClients)},
		Host:    exthost.Config{WillSaveTimeout: 30 * time.Second, InitTimeout: 30 * time.Second},
	}, filepath.Join(dir, "a.txt"))
	h.waitState("fake", exthost.StateRunning)
	return h, h.attachHandover(dir, "b.txt", "a2.txt")
}

// editReply は、拡張機能 fakeSaveEdit が送った最初の buffer/edit の応答を待って返す。
func (h *harness) editReply() string {
	h.t.Helper()
	var first string
	h.eventually("buffer/edit の応答", func() bool {
		var ok bool
		first, _, ok = strings.Cut(h.outputOf("edit"), "\n")
		return ok
	})
	return first
}

// 保存の前の整形を待つ間に拡張機能がバッファを編集したら、書き出したのは編集の前の中身なので、バッファを閉じるか本文を捨てる続きの動作を
// 行わずに知らせ、編集を未保存のまま残す。! を付けた動作は、変更を捨てる指示なので行う。:wa の続きでは、編集も書き出してから閉じる。
// 編集が届かなければ、今までどおり続ける。整形の結果は、保存が自分で適用した編集なので、数えない。
//
// req: FR-08
func TestSaveWaitKeepsEdit(t *testing.T) {
	const (
		applied = "applied=true err=<nil>"
		kept    = "E37: b.txt は書き込みの間に編集されたので閉じません（:w で保存）"
		reread  = "E37: b.txt は書き込みの間に編集されたので読み直しません（:w で保存）"
		noWrite = "E37: 最後の変更が保存されていません"
		edit    = "edit=b.txt"
	)
	for _, tt := range []struct {
		name, plan string
		cmd        string // b.txt を変えた後に client 2 で打つキー
		macro      bool   // cmd を、マクロの再生で打つ
		open       bool   // 終わった後に b.txt のタブが残る
		msg        string // client 2 のメッセージの行が含む文。残るときだけ確かめる
		text       string // 残った b.txt の本文。未保存の変更があることも確かめる
		saved      bool   // 残った b.txt に、未保存の変更が無い
		reply      string // 拡張機能が受け取った、1 回目の buffer/edit の応答
		files      map[string]string
		allClients bool   // 設定 quitAll.allClients
		gone       string // タブが閉じたはずの、b.txt でないファイル
	}{
		// 断る。
		{name: ":wq", plan: edit, cmd: ":wq<CR>", open: true, msg: kept, text: "EXT\nnew", reply: applied, files: map[string]string{"b.txt": "new\n"}},
		{name: ":x", plan: edit, cmd: ":x<CR>", open: true, msg: kept, text: "EXT\nnew", reply: applied, files: map[string]string{"b.txt": "new\n"}},
		{name: ":w|q", plan: edit, cmd: ":w|q<CR>", open: true, msg: kept, text: "EXT\nnew", reply: applied, files: map[string]string{"b.txt": "new\n"}},
		{name: ":w|bd", plan: edit, cmd: ":w|bd<CR>", open: true, msg: "E89: ", text: "EXT\nnew", reply: applied, files: map[string]string{"b.txt": "new\n"}},
		{name: ":w|e", plan: edit, cmd: ":w|e<CR>", open: true, msg: reread, text: "EXT\nnew", reply: applied, files: map[string]string{"b.txt": "new\n"}},
		{name: ":w|qa", plan: edit, cmd: ":w|qa<CR>", open: true, msg: noWrite, text: "EXT\nnew", reply: applied, files: map[string]string{"b.txt": "new\n"}},
		{name: "整形の後の編集と :wq", plan: edit + ",format,after", cmd: ":wq<CR>", open: true, msg: kept, text: "EXT\nFMT\nnew", reply: applied, files: map[string]string{"b.txt": "FMT\nnew\n"}},
		{name: "2 つ目の書き出しを挟む", plan: edit, cmd: ":w|w c.txt|q<CR>", open: true, msg: kept, text: "EXT\nnew", reply: applied, files: map[string]string{"b.txt": "new\n", "c.txt": "new\n"}},
		{name: ":popup の中の :wq", plan: edit, cmd: ":popup<CR>:wq<CR>", open: true, msg: kept, text: "EXT\nnew", reply: applied, files: map[string]string{"b.txt": "new\n"}},
		{name: "マクロの :wq", plan: edit, cmd: ":wq\r", macro: true, open: true, msg: kept, text: "EXT\nnew", reply: applied, files: map[string]string{"b.txt": "new\n"}},
		{name: "マクロの :w と :q", plan: edit, cmd: ":w\r:q\r", macro: true, open: true, msg: noWrite, text: "EXT\nnew", reply: applied, files: map[string]string{"b.txt": "new\n"}},
		{name: "保存のたびに編集する :wqa", plan: edit + ",always", cmd: ":wqa<CR>", open: true, msg: noWrite, text: "EXT\nEXT\nnew", reply: applied, files: map[string]string{"b.txt": "EXT\nnew\n"}},
		{name: "裏のタブの編集と :w|qa", plan: "edit=a2.txt", cmd: ":w|qa<CR>", open: true, msg: "E162: ", text: "new", saved: true, reply: applied, files: map[string]string{"b.txt": "new\n", "a2.txt": "aaa\n"}},
		{name: "裏のタブの編集と :w|bd a2.txt", plan: "edit=a2.txt", cmd: ":w|bd a2.txt<CR>", open: true, msg: "E89: ", text: "new", saved: true, reply: applied, files: map[string]string{"b.txt": "new\n", "a2.txt": "aaa\n"}},
		{name: ":popup の中の :w|qa", plan: edit, cmd: ":popup<CR>:w|qa<CR>", open: true, msg: "E162: ", text: "EXT\nnew", reply: applied, files: map[string]string{"b.txt": "new\n"}},
		{name: "ほかの client のタブの編集と、allClients の :w|qa", plan: "edit=a.txt", cmd: ":w|qa<CR>", allClients: true, open: true, msg: "E162: ", text: "new", saved: true, reply: applied, files: map[string]string{"b.txt": "new\n", "a.txt": "aaa\n"}},

		// 編集も書き出してから閉じる。:wa|q は、カーソルのあるバッファが未保存なら、前から E37 で閉じないので、変更の無い a2.txt で打つ。
		{name: ":wa|q", plan: "edit=a2.txt", cmd: ":b a2.txt<CR>:wa|q<CR>", open: true, text: "new", saved: true, gone: "a2.txt", reply: applied, files: map[string]string{"b.txt": "new\n", "a2.txt": "EXT\naaa\n"}},
		{name: ":wqa", plan: edit, cmd: ":wqa<CR>", reply: applied, files: map[string]string{"b.txt": "EXT\nnew\n"}},
		{name: "マクロの :wqa", plan: edit, cmd: ":wqa\r", macro: true, reply: applied, files: map[string]string{"b.txt": "EXT\nnew\n"}},
		{name: "裏のタブの編集と :wqa", plan: "edit=a2.txt", cmd: ":wqa<CR>", reply: applied, files: map[string]string{"b.txt": "new\n", "a2.txt": "EXT\naaa\n"}},

		// 今までどおりにする。
		{name: ":w だけ", plan: edit, cmd: ":w<CR>", open: true, msg: "を書き込みました", text: "EXT\nnew", reply: applied, files: map[string]string{"b.txt": "new\n"}},
		{name: "編集の無い :wq", cmd: ":wq<CR>", files: map[string]string{"b.txt": "new\n"}},
		{name: "編集の無い :w|bd", cmd: ":w|bd<CR>", files: map[string]string{"b.txt": "new\n"}},
		{name: "編集の無い :w|e", cmd: ":w|e<CR>", open: true, text: "new", saved: true, files: map[string]string{"b.txt": "new\n"}},
		{name: "編集の無い :wq c.txt", cmd: ":wq c.txt<CR>", files: map[string]string{"b.txt": "bbb\n", "c.txt": "new\n"}},
		{name: "整形だけの :wq", plan: "format", cmd: ":wq<CR>", files: map[string]string{"b.txt": "FMT\nnew\n"}},
		{name: "整形だけの :wqa", plan: "format", cmd: ":wqa<CR>", files: map[string]string{"b.txt": "FMT\nnew\n"}},
		{name: "整形で版が合わなくなった編集と :wq", plan: edit + ",format", cmd: ":wq<CR>", reply: "applied=false err=<nil>", files: map[string]string{"b.txt": "FMT\nnew\n"}},
		{name: ":wq!", plan: edit, cmd: ":wq!<CR>", files: map[string]string{"b.txt": "new\n"}},
		{name: ":w|bd!", plan: edit, cmd: ":w|bd!<CR>", files: map[string]string{"b.txt": "new\n"}},
		{name: "裏のタブの編集と :wq", plan: "edit=a2.txt", cmd: ":wq<CR>", reply: applied, files: map[string]string{"b.txt": "new\n", "a2.txt": "aaa\n"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			dir := writeFiles(t, map[string]string{"a.txt": "aaa\n", "a2.txt": "aaa\n", "b.txt": "bbb\n"})
			h, b := startSaveEdit(t, tt.plan, dir, tt.allClients)
			b.keys("ccnew<Esc>")
			if tt.macro {
				h.settle()
				h.setMacro(tt.cmd)
				b.keys("@a")
			} else {
				b.keys(tt.cmd)
			}
			h.settle()
			if tt.reply != "" {
				if got := h.editReply(); got != tt.reply {
					t.Errorf("buffer/edit の応答 = %q, want %q", got, tt.reply)
				}
			}
			for name, want := range tt.files {
				if got := readFile(t, filepath.Join(dir, name)); got != want {
					t.Errorf("%s = %q, want %q", name, got, want)
				}
			}
			h.e.do(func() {
				if tt.gone != "" && h.e.findPath(filepath.Join(dir, tt.gone)) != nil {
					t.Errorf("%s のタブが残る", tt.gone)
				}
				bs := h.e.findPath(filepath.Join(dir, "b.txt"))
				if (bs != nil) != tt.open {
					t.Errorf("b.txt のタブが残る = %v, want %v", bs != nil, tt.open)
				}
				if bs == nil || !tt.open {
					return
				}
				if got := bs.buf.Text(); got != tt.text || bs.buf.Modified() == tt.saved {
					t.Errorf("本文 = %q, 未保存の変更 = %v, want %q, %v", got, bs.buf.Modified(), tt.text, !tt.saved)
				}
				if got := h.clientMessageInLoop(2); !strings.Contains(got, tt.msg) {
					t.Errorf("message = %q, want %q", got, tt.msg)
				}
			})
		})
	}
}

// 書き出しが失敗したら、編集が届いていても、今までどおり E212 を出して続きの :q を行わず、編集は未保存のまま残す。
//
// req: FR-08
func TestSaveWaitWriteFails(t *testing.T) {
	dir := writeFiles(t, map[string]string{"a.txt": "aaa\n", "a2.txt": "aaa\n", "b.txt": "bbb\n"})
	path := filepath.Join(dir, "b.txt")
	h, b := startSaveEdit(t, "edit=b.txt", dir, false)
	// ファイルをディレクトリに替えて、権限の不足のほかの理由で失敗させる。
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}
	b.keys("ccnew<Esc>:w!|q<CR>")
	h.settle()
	h.editReply()
	if got := h.bufferText("b.txt"); got != "EXT\nnew" {
		t.Errorf("本文 = %q", got)
	}
	h.e.do(func() {
		if got := h.clientMessageInLoop(2); !strings.HasPrefix(got, "E212: ") {
			t.Errorf("message = %q, want E212", got)
		}
	})
}

// 断った後の :wq は、残った編集も書き出して閉じる。
//
// req: FR-08
func TestSaveWaitThenSaveAgain(t *testing.T) {
	dir := writeFiles(t, map[string]string{"a.txt": "aaa\n", "a2.txt": "aaa\n", "b.txt": "bbb\n"})
	path := filepath.Join(dir, "b.txt")
	h, b := startSaveEdit(t, "edit=b.txt", dir, false)
	b.keys("ccnew<Esc>:wq<CR>")
	h.settle()
	h.editReply()
	b.keys(":wq<CR>")
	h.eventually("b.txt のタブを閉じる", func() bool { return h.e.findPath(path) == nil })
	if got := readFile(t, path); got != "EXT\nnew\n" {
		t.Errorf("b.txt = %q", got)
	}
}

// server が終わる :wq（最後の client の最後のタブ）では、どのタブでもないバッファへの編集も失うので、確かめて閉じない。
//
// req: FR-08
func TestSaveWaitLastTab(t *testing.T) {
	dir := writeFiles(t, map[string]string{"b.txt": "bbb\n", "d.txt": "ddd\n"})
	h := start(t, Config{
		WorkDir: dir, CheckInterval: -1, Extensions: []exthost.Spec{saveEditSpec(t, "edit=d.txt")},
		Host: exthost.Config{WillSaveTimeout: 30 * time.Second, InitTimeout: 30 * time.Second},
	}, filepath.Join(dir, "b.txt"))
	h.waitState("fake", exthost.StateRunning)
	h.e.do(func() {
		if _, err := h.e.openFile(filepath.Join(dir, "d.txt"), false); err != nil {
			t.Error(err)
		}
	})
	h.keys("ccnew<Esc>:wq<CR>")
	h.settle()
	if got := h.editReply(); got != "applied=true err=<nil>" {
		t.Errorf("buffer/edit の応答 = %q", got)
	}
	if got := h.message(); !strings.HasPrefix(got, "E162: ") {
		t.Errorf("message = %q, want E162", got)
	}
	if got := h.bufferText("d.txt"); got != "EXT\nddd" {
		t.Errorf("d.txt の本文 = %q", got)
	}
}

// 書き込むかの問い（外で変わったファイル）を出している間に届いた編集も、問いに y と答えた :wq で失わない。
//
// req: FR-08
func TestSavePromptKeepsEdit(t *testing.T) {
	dir := writeFiles(t, map[string]string{"a.txt": "aaa\n", "a2.txt": "aaa\n", "b.txt": "bbb\n"})
	path := filepath.Join(dir, "b.txt")
	h, b := startSaveEdit(t, "edit=b.txt,late", dir, false)
	b.keys("cc1<Esc>:w<CR>") // 拡張機能に、編集の用意をさせる
	h.settle()
	writeExternal(t, path, "X\n")
	b.keys("ccnew<Esc>:wq<CR>")
	h.eventually("書き込むかの問い", func() bool { return h.e.confirming.prompt != nil })
	h.sendLateEdit()
	b.keys("y")
	h.settle()
	if got := h.editReply(); got != "applied=true err=<nil>" {
		t.Errorf("buffer/edit の応答 = %q", got)
	}
	if got := readFile(t, path); got != "new\n" {
		t.Errorf("b.txt = %q", got)
	}
	if got := h.bufferText("b.txt"); got != "EXT\nnew" {
		t.Errorf("本文 = %q, want 編集した後の本文", got)
	}
}

// sendLateEdit は、問いを出している間に、動き方 late の拡張機能に編集を送らせ、本体がそれを取っておくまで待つ。
func (h *harness) sendLateEdit() {
	h.t.Helper()
	h.fakeResults().add("go", "go\n")
	h.eventually("問いの間に届いた編集", func() bool {
		return slices.ContainsFunc(h.e.held.events, func(ev exthost.Event) bool {
			_, ok := ev.(*exthost.EditRequest)
			return ok
		})
	})
}

// 権限を上げた書き出しでも、待つ間の編集を失わない。
//
//   - :w|w ro/c.txt|q の 2 つ目の書き出しの問いの間に届いた編集では、b.txt を閉じない
//   - :w|e の書き出しの間に届いた編集では、読み直さない
//
// req: FR-79
func TestElevatedSaveKeepsEdit(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root は権限の不足にならない")
	}
	for _, tt := range []struct {
		name, file, cmd, out, msg string
		prompt                    bool // 編集を、権限を上げる問いの間に送る。偽なら、書き出しの間に送る
	}{
		{"2 つ目の書き出しの問いの間の編集", "b.txt", ":w|w ro/c.txt|q", "ro/c.txt", "E37: b.txt は書き込みの間に編集されたので閉じません（:w で保存）", true},
		{"書き出しの間の編集と :w|e", "ro/r.txt", ":w|e", "ro/r.txt", "E37: r.txt は書き込みの間に編集されたので読み直しません（:w で保存）", false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			dir := writeFiles(t, map[string]string{"a.txt": "aaa\n", "a2.txt": "aaa\n", "b.txt": "bbb\n", "ro/r.txt": "rrr\n"})
			ro := filepath.Join(dir, "ro")
			setMode(t, filepath.Join(ro, "r.txt"), 0o400)
			setMode(t, ro, 0o500)
			t.Cleanup(func() { _ = os.Chmod(ro, 0o700) }) //nolint:gosec // 一時ディレクトリを消せるように書き込みを戻すだけである
			h, b := startSaveEdit(t, "late,edit="+filepath.Base(tt.file), dir, false)
			if tt.file != "b.txt" {
				b.keys(":e " + tt.file + "<CR>")
			}
			b.keys("ccnew<Esc>" + tt.cmd + "<CR>")
			h.eventually("権限を上げる問い", func() bool { return h.e.confirming.prompt != nil })
			if tt.prompt {
				h.sendLateEdit()
			}
			b.keys("y")
			j := b.job()
			if !tt.prompt {
				h.fakeResults().add("go", "go\n")
			}
			if got := h.editReply(); got != "applied=true err=<nil>" {
				t.Errorf("buffer/edit の応答 = %q", got)
			}
			// テストが tee の代わりに書く。
			out := filepath.Join(dir, tt.out)
			setMode(t, ro, 0o700)
			_ = os.Remove(out)
			if err := os.WriteFile(out, j.Commands[0].Input, 0o600); err != nil {
				t.Fatal(err)
			}
			b.reply(TerminalResult{ID: j.ID})
			h.eventually("権限を上げた保存の終わり", func() bool { return h.e.shell == nil })
			if got := h.bufferText(filepath.Base(tt.file)); got != "EXT\nnew" {
				t.Errorf("本文 = %q, want 編集した後の本文", got)
			}
			h.e.do(func() {
				if got := h.clientMessageInLoop(2); got != tt.msg {
					t.Errorf("message = %q, want %q", got, tt.msg)
				}
			})
		})
	}
}
