//go:build linux

package main

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/piplupflipper/vi-imitation/ext"
)

// この節は、アダプターの起動（session.startProcess）が、起動に成功しても失敗しても、使わないパイプの端を拡張機能に残さないことの
// テストである（#985）。端は /proc/self/fd で数える。

// startTransports は、拡張機能がアダプターを起動するつなぎ方と、起動のために作るパイプの数（見張りの知らせの口を含む）である。
var startTransports = []struct {
	transport string
	pipes     int
}{
	{transportStdio, 4},
	{transportClientSocket, 2},
	{transportServerPort, 2},
}

// startSpec は、command と args のアダプターを transport で起動する構成を返す。cwd が空でなければ、作業ディレクトリにする。
func startSpec(transport, cwd, command string, args ...any) *runSpec {
	launch := map[string]any{"command": command, "args": args}
	if cwd != "" {
		launch["cwd"] = cwd
	}
	return &runSpec{
		name: "n", request: "launch", endAs: "launch", config: map[string]any{},
		adapter: adapterRun{name: "fake", transport: transport, adapterID: "fake", launch: launch},
	}
}

// openPipes は、このプロセスが開いているパイプごとの、開いている端の数を返す。
func openPipes(t *testing.T) map[string]int {
	t.Helper()
	entries, err := os.ReadDir("/proc/self/fd")
	if err != nil {
		t.Fatal(err)
	}
	pipes := map[string]int{}
	for _, e := range entries {
		// 一覧を読むために開いたものは、もう閉じているので読めない。
		if link, err := os.Readlink(filepath.Join("/proc/self/fd", e.Name())); err == nil && strings.HasPrefix(link, "pipe:") {
			pipes[link]++
		}
	}
	return pipes
}

// pipesSince は、before に無いパイプごとの、開いている端の数を返す。
func pipesSince(t *testing.T, before map[string]int) map[string]int {
	t.Helper()
	pipes := openPipes(t)
	for p := range before {
		delete(pipes, p)
	}
	return pipes
}

// waitNoPipesSince は、before に無いパイプの端がすべて閉じるまで待つ。
func waitNoPipesSince(t *testing.T, before map[string]int) {
	t.Helper()
	deadline := time.Now().Add(testTimeout)
	for len(pipesSince(t, before)) > 0 {
		if time.Now().After(deadline) {
			t.Fatalf("pipes remain open: %v", pipesSince(t, before))
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// withFreeFDs は、このプロセスが新しく開けるファイル記述子を n 個だけにして f を呼び、戻ったら元に戻す。
// 並列のテスト（t.Parallel）では使えない。下げる上限（RLIMIT_NOFILE）はプロセスの全体に効くので、f を呼んでいる間は、同じプロセスの
// ほかのテストと goroutine も、ファイルを開けない。
func withFreeFDs(t *testing.T, n int, f func()) {
	t.Helper()
	entries, err := os.ReadDir("/proc/self/fd")
	if err != nil {
		t.Fatal(err)
	}
	highest := 0
	for _, e := range entries {
		if fd, err := strconv.Atoi(e.Name()); err == nil {
			highest = max(highest, fd)
		}
	}
	var limit syscall.Rlimit
	if err := syscall.Getrlimit(syscall.RLIMIT_NOFILE, &limit); err != nil {
		t.Fatal(err)
	}
	low := limit
	low.Cur = uint64(highest + 1 + n) //nolint:gosec // ファイル記述子の番号と個数の和で、負にならない
	if err := syscall.Setrlimit(syscall.RLIMIT_NOFILE, &low); err != nil {
		t.Fatal(err)
	}
	// 空いている番号をすべて埋めてから、n 個だけ空ける。
	var filled []int
	defer func() {
		for _, fd := range filled {
			_ = syscall.Close(fd)
		}
		if err := syscall.Setrlimit(syscall.RLIMIT_NOFILE, &limit); err != nil {
			t.Error(err)
		}
	}()
	for {
		fd, err := syscall.Open(os.DevNull, syscall.O_RDONLY|syscall.O_CLOEXEC, 0)
		if errors.Is(err, syscall.EMFILE) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		filled = append(filled, fd)
	}
	for range n {
		_ = syscall.Close(filled[len(filled)-1])
		filled = filled[:len(filled)-1]
	}
	f()
}

// TestStartFailureClosesPipes は、アダプターのプロセスを起動できない（作業ディレクトリが無い）とき、spawn が誤りを返し、パイプの端も
// ソケットのディレクトリも残さないことを、つなぎ方ごとに確かめる。
func TestStartFailureClosesPipes(t *testing.T) {
	for _, tc := range startTransports {
		t.Run(tc.transport, func(t *testing.T) {
			h := newHost(t, "")
			gone := filepath.Join(t.TempDir(), "gone")
			// ソケットのパスには長さの上限があるので、テストの名前を含まない短いディレクトリに置かせる。
			tmp, err := os.MkdirTemp("", "d-")
			if err != nil {
				t.Fatal(err)
			}
			defer os.RemoveAll(tmp) //nolint:errcheck // 一時ディレクトリの後始末だけ
			t.Setenv("TMPDIR", tmp)
			before := openPipes(t)
			s, err := spawn(h.d, startSpec(tc.transport, gone, "sleep", "600"))
			if err == nil {
				s.kill()
				t.Fatal("spawn = nil error, want a failure")
			}
			if s != nil || !errors.Is(err, fs.ErrNotExist) {
				t.Errorf("spawn = %v, %v; want no session and the error of the missing directory", s, err)
			}
			if left := pipesSince(t, before); len(left) > 0 {
				t.Errorf("pipes remain open after the failure: %v", left)
			}
			if left, err := os.ReadDir(tmp); err != nil || len(left) > 0 {
				t.Errorf("temporary files remain after the failure: %v, %v", left, err)
			}
		})
	}
}

// TestPipeFailureClosesPipes は、パイプを作る途中でファイル記述子が足りなくなったとき、startProcess が、何本目で失敗しても誤りを返し、
// それまでに作ったパイプの端を残さないことを、つなぎ方ごとに確かめる。
// パイプをすべて作れる数だけ空けると、プロセスの起動が、ファイル記述子が足りずに失敗する。
func TestPipeFailureClosesPipes(t *testing.T) {
	for _, tc := range startTransports {
		for made := range tc.pipes + 1 {
			t.Run(tc.transport+"/"+strconv.Itoa(made), func(t *testing.T) {
				h := newHost(t, "")
				s := newSession(h.d, startSpec(tc.transport, "", "sleep", "600"))
				switch tc.transport {
				case transportClientSocket:
					s.link, _ = newClientSocketLink(t)
				case transportServerPort:
					s.link = newServerPortLink(s.eventCtx, &endpoint{host: "127.0.0.1", port: 1}, nil)
				}
				idle := s.getProc()
				before := openPipes(t)
				var err error
				withFreeFDs(t, 2*made, func() { err = s.startProcess(adapterProcess{command: "sleep", args: []string{"600"}}) })
				if err == nil {
					s.kill()
					t.Fatal("startProcess = nil error, want a failure")
				}
				if !errors.Is(err, syscall.EMFILE) {
					t.Errorf("startProcess = %v, want EMFILE", err)
				}
				// os.Pipe の誤りは pipe2 で始まる。
				if byPipe := strings.HasPrefix(err.Error(), "pipe2: "); byPipe != (made < tc.pipes) {
					t.Errorf("startProcess = %v after %d pipes, want %d pipes to be made before the process", err, made, tc.pipes)
				}
				if s.getProc() != idle {
					t.Error("the process was replaced though it did not start")
				}
				if left := pipesSince(t, before); len(left) > 0 {
					t.Errorf("pipes remain open after the failure: %v", left)
				}
			})
		}
	}
}

// TestStartClosesChildPipes は、アダプターを起動したら、拡張機能が、パイプの子プロセスの側の端を閉じて自分の側だけを持ち、
// アダプターと接続が終わったら、それも閉じることを、つなぎ方ごとに確かめる。
func TestStartClosesChildPipes(t *testing.T) {
	for _, tc := range startTransports {
		t.Run(tc.transport, func(t *testing.T) {
			h := newHost(t, "")
			before := openPipes(t)
			s, err := spawn(h.d, startSpec(tc.transport, "", "sleep", "600"))
			if err != nil {
				t.Fatal(err)
			}
			pipes := pipesSince(t, before)
			s.kill()
			checkGuardGone(t, s)
			if len(pipes) != tc.pipes {
				t.Errorf("%d pipes are open after the start, want %d: %v", len(pipes), tc.pipes, pipes)
			}
			for p, ends := range pipes {
				if ends != 1 {
					t.Errorf("%s has %d open ends after the start, want only the end of the extension", p, ends)
				}
			}
			if tc.transport == transportStdio {
				// 標準入力と標準出力の端は、接続が閉じる。
				st, err := s.link.open(testTimeout)
				if err != nil {
					t.Fatal(err)
				}
				if err := st.closer.Close(); err != nil {
					t.Errorf("close: %v", err)
				}
			}
			waitNoPipesSince(t, before)
		})
	}
}

// TestServerPortRespawnStartFailure は、待ち受ける前に終わったアダプターを起動し直すとき、プロセスを起動できなければ、その理由を添えて
// 開始に失敗したことを知らせて終わり、パイプの端を残さないことを確かめる。
func TestServerPortRespawnStartFailure(t *testing.T) {
	dir := t.TempDir()
	cwd := filepath.Join(dir, "cwd")
	if err := os.Mkdir(cwd, 0o700); err != nil {
		t.Fatal(err)
	}
	// 1 つ目が自分の作業ディレクトリを消して終わるので、2 つ目は起動できない。
	def := scriptDef(dir, `rmdir "$1/cwd"; exit 1`)
	def["cwd"] = cwd
	h := tcpHost(t, def, "launch", nil)
	var log logBuffer
	h.d.logger.SetOutput(&log)
	before := openPipes(t)
	h.mustExec(cmdStart, 0)
	m := h.waitMessage("デバッグを開始できない")
	if !strings.HasSuffix(m.Text, syscall.ENOENT.Error()) || m.Level != ext.MessageError {
		t.Errorf("message = %+v, want the error of the missing directory", m)
	}
	h.waitEnded()
	if n := strings.Count(log.String(), "retrying with another port"); n != 1 {
		t.Errorf("log has %d retries, want 1:\n%s", n, log.String())
	}
	runs := waitRuns(t, dir, 1)
	if len(runs) != 1 {
		t.Errorf("adapter runs = %v, want 1", runs)
	}
	waitGone(t, "adapter", runs[0].pid)
	waitNoPipesSince(t, before)
}
