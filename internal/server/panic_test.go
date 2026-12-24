package server

import (
	"context"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/piplupflipper/vi-imitation/internal/editor"
	"github.com/piplupflipper/vi-imitation/internal/protocol"
)

// envPanicCase は、TestPanicHook が自分自身を子プロセスとして起動し、名前の場合の goroutine を panic させるための環境変数である。
// panic は他の goroutine の recover で捕まえられずにプロセスを終わらせるので、子プロセスで起こす。
const envPanicCase = "VI_IMITATION_SERVER_PANIC_CASE"

// panicConn は、呼ばれると panic する接続である。block が nil でなければ、Send は block が閉じるまで待つ。
type panicConn struct{ block chan struct{} }

func (c panicConn) Send(protocol.ServerMessage) error {
	if c.block != nil {
		<-c.block
		return nil
	}
	panic("boom")
}

func (panicConn) Recv() (protocol.ClientMessage, error) { panic("boom") }

func (panicConn) Close() error { panic("boom") }

// panicCases は、server が起こす goroutine の中で panic を起こす場合である。hook を onPanic に渡す。
var panicCases = map[string]func(hook func()){
	"idleExpired": func(hook func()) {
		idleExpired(time.Millisecond, func() time.Duration { panic("boom") }, nil, hook)
	},
	"handshakeKinds": func(hook func()) {
		_, _ = handshakeKinds(context.Background(), panicConn{}, hook, protocol.KindEdit)
	},
	"reject": func(hook func()) {
		s := &Server{onPanic: hook, log: slog.New(slog.DiscardHandler)}
		s.reject(panicConn{block: make(chan struct{})}, "")
	},
	"relayOut.run": func(hook func()) {
		out := newRelayOut(panicConn{})
		out.onPanic = hook
		go out.run()
		out.send([]byte("x"))
	},
	"herdrPopups.askLocked": func(hook func()) {
		p := newHerdrPopups(nil, context.Background, func(context.Context, string) ([]string, error) { panic("boom") })
		p.onPanic = hook
		p.prime("t7")
	},
	"herdrStandby.start": func(hook func()) {
		h := &herdrStandby{
			launch:  func(context.Context, uint64) (string, error) { panic("boom") },
			ctx:     context.Background,
			log:     slog.New(slog.DiscardHandler),
			onPanic: hook,
		}
		h.setEnabled(true)
	},
	"herdrStandby.watchLocked": func(hook func()) {
		h := &herdrStandby{
			kill:    func(context.Context, string) error { panic("boom") },
			log:     slog.New(slog.DiscardHandler),
			onPanic: hook,
		}
		events := make(chan editor.TermEvent)
		h.cur = &standby{term: "t1", conn: &clientTerm{events: events}}
		h.mu.Lock()
		h.watchLocked(h.cur)
		h.mu.Unlock()
		close(events) // client が終わった
	},
}

// TestPanicHook は、server が起こす goroutine の panic で、editor.Config.OnPanic（端末を戻す関数）を呼んでから panic を続け、
// プロセスが終わることを確かめる（#914、基本設計 8 章）。
func TestPanicHook(t *testing.T) {
	if name := os.Getenv(envPanicCase); name != "" {
		panicCases[name](func() { fmt.Fprintln(os.Stderr, "hook called") })
		time.Sleep(10 * time.Second)
		t.Fatal("panic で終わらなかった")
	}
	for name := range panicCases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			cmd := exec.Command(os.Args[0], "-test.run=^TestPanicHook$") //nolint:gosec // テストの実行ファイル自身を起動する
			// panic で終わる子は、TestMain の一時ディレクトリを消せないので、テストの一時ディレクトリの下に作らせる。
			cmd.Env = append(os.Environ(), envPanicCase+"="+name, "TMPDIR="+t.TempDir())
			out, err := cmd.CombinedOutput()
			var ee *exec.ExitError
			if !errors.As(err, &ee) || ee.ExitCode() != 2 {
				t.Fatalf("子プロセスの終了 = %v, want panic の終了コード 2。出力:\n%s", err, out)
			}
			hook, pnc := strings.Index(string(out), "hook called"), strings.Index(string(out), "panic: boom")
			if hook < 0 || pnc < 0 || hook > pnc {
				t.Errorf("フックの出力が panic の出力より前に無い:\n%s", out)
			}
		})
	}
}

// noRecover は、recoverPanic を defer しなくてよい goroutine の一覧である。キーは「パッケージのディレクトリ/関数/起動するもの」で、
// 起動するものは、関数リテラルなら func、ほかは名前である。どれも、本体のコードを動かさずに標準ライブラリの関数だけを呼ぶ（基本設計 8 章）。
var noRecover = map[string]string{
	"exthost/startProcess/func":   "cmd.Wait",
	"exthost/queryContext/cancel": "context の取り消しの関数",
	"extmgr/onSpawnThread/func":   "cmd.Start",
	"mux/OpenPopup/func":          "cmd.Wait",
	"mux/call/func":               "net.Conn の Close",
}

// noRecoverDirs は、TestGoroutinesRecoverPanic が見ないディレクトリである。
var noRecoverDirs = map[string]string{
	"client":       "端末を持つ側で、term.Terminal の Restore と RestoreOnPanic で戻す",
	"term":         "端末を持つ側で、term.Terminal の Restore と RestoreOnPanic で戻す",
	"mux/muxtest":  "テストの道具",
	"term/ptytest": "テストの道具",
}

// TestGoroutinesRecoverPanic は、internal の下のパッケージの go の文と AfterFunc の関数が、recoverPanic を defer していることを、
// ソースを読んで確かめる（#914）。defer を忘れると、1 つのプロセスの構成で、その goroutine の panic の後に端末が戻らない（基本設計 8 章）。
func TestGoroutinesRecoverPanic(t *testing.T) {
	used := map[string]bool{}
	checked := 0
	err := filepath.WalkDir("..", func(path string, d fs.DirEntry, err error) error {
		if err != nil || !d.IsDir() {
			return err
		}
		if d.Name() == "testdata" {
			return filepath.SkipDir
		}
		dir := strings.TrimPrefix(filepath.ToSlash(path), "../")
		if noRecoverDirs[dir] != "" {
			return nil
		}
		for _, g := range goroutinesIn(t, path) {
			key := dir + "/" + g.fn + "/" + g.what
			checked++
			switch {
			case noRecover[key] != "":
				used[key] = true
			case g.body == nil || !defersRecover(g.body):
				t.Errorf("%s: %s が起こす goroutine（%s）が recoverPanic を defer していない", g.pos, g.fn, g.what)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for key := range noRecover {
		if !used[key] {
			t.Errorf("noRecover の %s に当たる goroutine が無い", key)
		}
	}
	if checked < 50 {
		t.Errorf("見つけた goroutine = %d 個。ソースを読めていない", checked)
	}
}

// goroutine は、ソースの中の go の文か AfterFunc の呼び出しである。
type goroutine struct {
	pos  token.Position
	fn   string // それを含む関数の名前
	what string // 起動する関数の名前。関数リテラルなら func
	body *ast.BlockStmt
}

// goroutinesIn は、dir のパッケージのテストを除くソースから、go の文と AfterFunc の呼び出しを集める。
// 起動する関数が名前なら、同じパッケージのその名前の関数の本体を body にする。見つからなければ nil にする。
func goroutinesIn(t *testing.T, dir string) []goroutine {
	t.Helper()
	paths, err := filepath.Glob(filepath.Join(dir, "*.go"))
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	bodies := map[string]*ast.BlockStmt{}
	var funcs []*ast.FuncDecl
	for _, p := range paths {
		if strings.HasSuffix(p, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, p, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, decl := range f.Decls {
			if fd, ok := decl.(*ast.FuncDecl); ok && fd.Body != nil {
				funcs = append(funcs, fd)
				bodies[fd.Name.Name] = fd.Body
			}
		}
	}
	var out []goroutine
	for _, fd := range funcs {
		ast.Inspect(fd.Body, func(n ast.Node) bool {
			var run ast.Expr
			switch n := n.(type) {
			case *ast.GoStmt:
				run = n.Call.Fun
			case *ast.CallExpr:
				if calledName(n) != "AfterFunc" || len(n.Args) != 2 {
					return true
				}
				run = n.Args[1]
			default:
				return true
			}
			g := goroutine{pos: fset.Position(n.Pos()), fn: fd.Name.Name}
			switch run := run.(type) {
			case *ast.FuncLit:
				g.what, g.body = "func", run.Body
			case *ast.Ident:
				g.what = run.Name
			case *ast.SelectorExpr:
				g.what = run.Sel.Name
			}
			if g.body == nil {
				g.body = bodies[g.what]
			}
			out = append(out, g)
			return true
		})
	}
	return out
}

// calledName は、呼び出し c の関数かメソッドの名前を返す。
func calledName(c *ast.CallExpr) string {
	switch f := c.Fun.(type) {
	case *ast.Ident:
		return f.Name
	case *ast.SelectorExpr:
		return f.Sel.Name
	}
	return ""
}

// defersRecover は、関数の本体 b が、最初の文の並びの defer で recoverPanic を呼ぶかを返す。
func defersRecover(b *ast.BlockStmt) bool {
	for _, st := range b.List {
		d, ok := st.(*ast.DeferStmt)
		if !ok {
			return false
		}
		if calledName(d.Call) == "recoverPanic" {
			return true
		}
	}
	return false
}
