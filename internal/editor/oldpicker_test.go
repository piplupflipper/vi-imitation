package editor

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/internal/exthost"
	"github.com/piplupflipper/vi-imitation/internal/rpc"
)

// runOldPicker は、view/selectSync を知らない拡張機能の代役（fakeOldPicker）を、API のバージョン version を名乗って動かす。
// old.pick の引数（list か finder）の部品を、CloseOnSelect を付けた中央のポップアップに開く。引数に keep を続ければ、付けない。
// 選ばれたら fakeOpenedPath のファイルを開く。0.43.0 の時点のファイラと同じく、view/closed を受けた部品への view/select は捨てる。
func runOldPicker(version string) int {
	done := make(chan struct{})
	ready := make(chan struct{})
	var conn *rpc.Conn
	var mu sync.Mutex
	closed := map[ext.ViewID]bool{}
	pick := func(raw json.RawMessage, reply rpc.Replier) {
		var a struct{ Text string }
		_ = json.Unmarshal(raw, &a)
		kind, keep := strings.CutSuffix(a.Text, " keep")
		c := ext.ViewComponent{Kind: ext.ViewList, Title: "old", Items: []ext.ViewItem{{ID: "open", Label: "open"}}}
		if kind == "finder" {
			c.Kind = ext.ViewFinder
		}
		err := conn.Call(context.Background(), ext.MethodPaneOpen, ext.PaneOpenParams{Component: c, Placement: ext.PaneCenter, CloseOnSelect: !keep, Focus: true}, nil)
		_ = reply(ext.CommandExecuteResult{OK: err == nil}, nil)
	}
	conn = rpc.NewConn(os.Stdin, os.Stdout, rpc.HandlerFuncs{
		Request: func(_ context.Context, req *rpc.Request, reply rpc.Replier) {
			<-ready
			switch req.Method {
			case ext.MethodInitialize:
				_ = reply(ext.InitializeResult{APIVersion: version}, nil)
			case ext.MethodPing:
				_ = reply(ext.PingResult{}, nil)
			case ext.MethodCommandExecute:
				var p ext.CommandExecuteParams
				_ = json.Unmarshal(req.Params, &p)
				go pick(p.Args, reply)
			default:
				_ = reply(nil, &rpc.Error{Code: rpc.CodeMethodNotFound, Message: "method not found: " + req.Method})
			}
		},
		Notification: func(_ context.Context, n *rpc.Notification) {
			<-ready
			switch n.Method {
			case ext.MethodInputChange:
				// 絞り込まずに、同じ項目の一覧で答える。
				var p ext.InputChangeParams
				_ = json.Unmarshal(n.Params, &p)
				_ = conn.Notify(ext.MethodViewUpdate, ext.ViewUpdateParams{View: p.View, Seq: p.Seq, Component: ext.ViewComponent{
					Kind: ext.ViewFinder, Items: []ext.ViewItem{{ID: "open", Label: "open"}},
				}})
			case ext.MethodViewClosed:
				var p ext.ViewClosedParams
				_ = json.Unmarshal(n.Params, &p)
				mu.Lock()
				closed[p.View] = true
				mu.Unlock()
			case ext.MethodViewSelect:
				var p ext.ViewSelectParams
				_ = json.Unmarshal(n.Params, &p)
				mu.Lock()
				gone := closed[p.View]
				mu.Unlock()
				if !gone {
					go func() { //nolint:gosec // 知らせの処理が戻った後も続けるので、知らせの ctx でなく、終わらない ctx を使う
						_ = conn.Call(context.Background(), ext.MethodEditorOpen, ext.EditorOpenParams{Path: fakeOpenedPath(os.Getppid()), Focus: true}, nil)
					}()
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

// startOldPicker は、version を名乗る fakeOldPicker を持つエディタを、a.txt を開いて始める。opened は、選ぶと開くファイルのパスである。
func startOldPicker(t *testing.T, version string) (h *harness, opened string) {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	opened = fakeOpenedPath(os.Getpid())
	if err := os.WriteFile(opened, []byte("12345\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Remove(opened) })
	spec := exthost.Spec{Dir: t.TempDir(), Manifest: ext.Manifest{
		ID: "old", Command: exe, Args: []string{fakeExtFlag, fakeOldPicker + version},
		Activation:  []ext.Activation{{On: ext.ActivationCommand, ID: "old.pick"}},
		Contributes: ext.Contributes{Commands: []ext.Contribution{{ID: "old.pick"}}},
	}}
	dir := writeFiles(t, map[string]string{"a.txt": "one\n"})
	h = start(t, Config{WorkDir: dir, Extensions: []exthost.Spec{spec}, ReplayTimeout: 30 * time.Second}, "a.txt")
	return h, opened
}

// view/selectSync を足す前（API 0.43.0 まで）の拡張機能には、再生中でも view/select を送る。拡張機能は、部品を閉じた知らせ（view/closed）を
// 受ける前に選択を受けるので、選んだファイルが開く（PR #1100 のレビューの必須 1）。待たずに続けるのは、0.43.0 までの本体と同じである。
//
// req: FR-19, FR-105, FR-106
func TestSelectReplayOldExtension(t *testing.T) {
	for _, macro := range []string{
		":old.pick list\r\r", ":old.pick list keep\r\r",
		":old.pick finder\r\r", ":old.pick finder\rAabc\r", ":old.pick finder keep\r\r",
	} {
		t.Run(macro, func(t *testing.T) {
			h, opened := startOldPicker(t, "0.43.0")
			h.setMacro(macro)
			h.keys("@a")
			h.waitReplayStopped(t)
			h.eventually("選んだファイルのタブ", func() bool {
				cur := h.cur()
				if f := h.floatInLoop(); f != nil {
					cur = f.base
				}
				return cur.path == opened
			})
			if got := h.bufferText("a.txt"); got != "one" {
				t.Errorf("a.txt = %q", got)
			}
		})
	}
}

// 0.44.0 以降の API を名乗る拡張機能が view/selectSync に MethodNotFound で答え、選んだときに部品を閉じていたら、
// 選択を送り直しても処理されないので、再生を止めて知らせる。続く x は、元のファイルを書き換えない。
//
// req: FR-19, FR-105, FR-106
func TestSelectReplayMethodNotFound(t *testing.T) {
	for _, kind := range []string{"list", "finder"} {
		t.Run(kind, func(t *testing.T) {
			h, _ := startOldPicker(t, "0.44.0")
			h.setMacro(":old.pick " + kind + "\r\rx")
			h.keys("@a")
			h.waitReplayStopped(t)
			if got := h.bufferText("a.txt"); got != "one" {
				t.Errorf("a.txt = %q（変わらないはず）", got)
			}
			if msg := h.message(); !strings.Contains(msg, "view/selectSync") {
				t.Errorf("message = %q", msg)
			}
		})
	}
}
