package main

import (
	"context"
	"log/slog"
	"slices"
	"testing"
	"time"
)

// closeRecorder は、closeServer が呼んだ順と、拡張機能を止める期限を記録する偽の server である。
type closeRecorder struct {
	calls []string
	// prepared は PrepareClose が戻った時刻、deadline は Close に渡された期限である。
	prepared, deadline time.Time
}

func (r *closeRecorder) PrepareClose() {
	r.calls = append(r.calls, "PrepareClose")
	r.prepared = time.Now()
}

func (r *closeRecorder) Close(ctx context.Context) error {
	r.calls = append(r.calls, "Close")
	r.deadline, _ = ctx.Deadline()
	return nil
}

// 拡張機能を止める期限は、カーソルの位置と入力の履歴を残し終えてから数え始める。
// 残す処理は、状態のファイルのロックを期限より長く待つことがある。先に数え始めると、拡張機能が後始末をする前に SIGKILL で終わる（#593）。
//
// req: FR-166, FR-449
func TestCloseServerDeadlineAfterSave(t *testing.T) {
	var r closeRecorder
	closeServer(&r, slog.New(slog.DiscardHandler))
	if want := []string{"PrepareClose", "Close"}; !slices.Equal(r.calls, want) {
		t.Fatalf("呼んだ順 = %q, want %q", r.calls, want)
	}
	if got := r.deadline.Sub(r.prepared); got < closeTimeout {
		t.Errorf("残し終えてから期限まで = %v, want %v 以上", got, closeTimeout)
	}
}
