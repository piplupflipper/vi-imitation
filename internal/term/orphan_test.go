package term

import (
	"bufio"
	"errors"
	"os/exec"
	"syscall"
	"testing"
)

// fakeProc は、orphanedFrom に渡すプロセス 1 つの情報である。
type fakeProc struct {
	ppid, pgid, sid int
	// status は、/proc/<pid>/status の中身である。空なら読めない。
	status string
}

func tableOf(procs map[int]fakeProc) procTable {
	get := func(f func(fakeProc) int) func(int) (int, error) {
		return func(pid int) (int, error) {
			p, ok := procs[pid]
			if !ok {
				return 0, errors.New("no such process")
			}
			return f(p), nil
		}
	}
	return procTable{
		parent:      get(func(p fakeProc) int { return p.ppid }),
		pgid:        get(func(p fakeProc) int { return p.pgid }),
		sid:         get(func(p fakeProc) int { return p.sid }),
		ignoresTSTP: func(pid int) bool { return statusIgnores(procs[pid].status, syscall.SIGTSTP) },
	}
}

// 本体を出た最初の祖先が、fg で続けさせられるシェルかを見分ける。
// SigIgn の値は、2026-12-22 に docker の中で PID 1 の /proc/1/status から読んだものである。
//
// req: FR-454
func TestOrphanedFrom(t *testing.T) {
	const (
		bash       = "SigBlk:\t0000000000010000\nSigIgn:\t0000000000384004\nSigCgt:\t000000004b813efb\n"
		dash       = "SigIgn:\t0000000000284004\n"
		dockerInit = "SigBlk:\t0000000000000000\nSigIgn:\t0000000000300000\nSigCgt:\t0000000000000000\n"
		plainShell = "SigIgn:\t0000000000000000\n"
		// notIgnored は、SIGTSTP を止めておくか捕まえるだけで、無視していないプロセスを真似る（実物の値ではない）。
		notIgnored = "SigBlk:\t0000000000080000\nSigIgn:\t0000000000000000\nSigCgt:\t0000000000080000\n"
	)
	const self = 100
	for _, tt := range []struct {
		name  string
		procs map[int]fakeProc
		want  bool
	}{
		{"ホストの対話のシェル", map[int]fakeProc{self: {50, self, 50, ""}, 50: {1, 50, 50, plainShell}, 1: {0, 1, 1, plainShell}}, false},
		{"対話のシェルのスクリプトの子", map[int]fakeProc{self: {90, 90, 50, ""}, 90: {50, 90, 50, ""}, 50: {1, 50, 50, ""}}, false},
		{"別のセッションの親（端末多重化ソフト）", map[int]fakeProc{self: {50, self, self, ""}, 50: {1, 50, 50, bash}}, true},
		{"ホストの init が親", map[int]fakeProc{self: {1, self, self, ""}, 1: {0, 1, 1, plainShell}}, true},
		{"PID 1 が対話の bash", map[int]fakeProc{self: {1, self, 1, ""}, 1: {0, 1, 1, bash}}, false},
		{"PID 1 が対話の dash", map[int]fakeProc{self: {1, self, 1, ""}, 1: {0, 1, 1, dash}}, false},
		{"PID 1 が対話の bash で、スクリプトの子", map[int]fakeProc{self: {90, 90, 1, ""}, 90: {1, 90, 1, ""}, 1: {0, 1, 1, bash}}, false},
		{"PID 1 が docker-init", map[int]fakeProc{self: {1, self, 1, ""}, 1: {0, 1, 1, dockerInit}}, true},
		{"docker-init の下の対話のシェル", map[int]fakeProc{self: {7, self, 1, ""}, 7: {1, 7, 1, bash}, 1: {0, 1, 1, dockerInit}}, false},
		{"PID 1 がジョブ制御の無いシェルで、別のグループ", map[int]fakeProc{self: {1, self, 1, ""}, 1: {0, 1, 1, plainShell}}, true},
		{"PID 1 がジョブ制御の無いシェルで、同じグループ", map[int]fakeProc{self: {1, 1, 1, ""}, 1: {0, 1, 1, plainShell}}, true},
		{"PID 1 が SIGTSTP を捕まえるだけで、無視していない", map[int]fakeProc{self: {1, self, 1, ""}, 1: {0, 1, 1, notIgnored}}, true},
		{"PID 1 の status を読めない", map[int]fakeProc{self: {1, self, 1, ""}, 1: {0, 1, 1, ""}}, true},
		{"PID 1 のプロセスグループを読めない", map[int]fakeProc{self: {1, self, 1, ""}}, true},
		{"本体が PID 1 に当たる（親が無い）", map[int]fakeProc{self: {0, self, self, ""}}, true},
	} {
		if got := orphanedFrom(self, tableOf(tt.procs)); got != tt.want {
			t.Errorf("%s: 孤立 = %v, want %v", tt.name, got, tt.want)
		}
	}
}

// ignoresTSTP は、実際のプロセスが SIGTSTP を無視しているかを /proc から読む。
//
// req: FR-454
func TestIgnoresTSTP(t *testing.T) {
	for script, want := range map[string]bool{
		"trap '' TSTP; echo ready; read x": true,
		"trap '' TTIN; echo ready; read x": false,
	} {
		cmd := exec.Command("sh", "-c", script) //nolint:gosec // 上の決まったスクリプトである
		in, err := cmd.StdinPipe()
		if err != nil {
			t.Fatal(err)
		}
		out, err := cmd.StdoutPipe()
		if err != nil {
			t.Fatal(err)
		}
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		if _, err := bufio.NewReader(out).ReadString('\n'); err != nil {
			t.Errorf("%s: %v", script, err)
		}
		if got := ignoresTSTP(cmd.Process.Pid); got != want {
			t.Errorf("%s: ignoresTSTP = %v, want %v", script, got, want)
		}
		_ = in.Close() // read を終わらせる
		_ = cmd.Wait() // read は入力の終わりで 1 を返す
	}
	if ignoresTSTP(1 << 30) {
		t.Error("無いプロセスで true を返した")
	}
}
