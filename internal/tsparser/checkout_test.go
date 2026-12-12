package tsparser

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/piplupflipper/vi-imitation/ext"
)

// TestPrepareHidesCredentials は、取得元の URL に埋めた利用者の情報が、取得の始めのログ、git の失敗の誤り、ビルドの誤り、進み具合のどれにも
// 出ないことと、ログの URL の残りの部分と版は読めることを確かめる。
//
// req: FR-401
func TestPrepareHidesCredentials(t *testing.T) {
	const repo = "http://bob:SECRET@127.0.0.1:1/x.git" //nolint:gosec // G101: 除くことを確かめる偽の値
	dir := t.TempDir()
	var out []string
	p := &Preparer[struct{}]{
		Env: Env{
			DataDir: filepath.Join(dir, "data"), LockPath: filepath.Join(dir, "lock.json"),
			Env:          []string{"GIT_CONFIG_GLOBAL=" + os.DevNull, "GIT_CONFIG_NOSYSTEM=1", "no_proxy=*", "NO_PROXY=*"},
			FetchTimeout: time.Minute, BuildTimeout: time.Minute,
		},
		Progress: func(p ext.ProgressReportParams) { out = append(out, p.Message) },
		Logf:     func(format string, args ...any) { out = append(out, fmt.Sprintf(format, args...)) },
	}
	spec := Spec{Name: "p", Repo: repo, Version: "v1", Path: "sub"}
	_, err := p.Prepare(context.Background(), spec)
	if err == nil {
		t.Fatal("閉じたポートの取得元なのに誤りが無い")
	}
	out = append(out, err.Error())
	if err = p.build(context.Background(), spec, dir, "", filepath.Join(dir, "out")); err == nil {
		t.Fatal("parser.c が無いのに誤りが無い")
	}
	out = append(out, err.Error())
	text := strings.Join(out, "\n")
	if strings.Contains(text, "SECRET") || strings.Contains(text, "bob") {
		t.Errorf("利用者の情報が出た:\n%s", text)
	}
	for _, want := range []string{"parser p: http://127.0.0.1:1/x.git の v1 を取得する", "http://127.0.0.1:1/x.git に sub/src/parser.c が無い"} {
		if !strings.Contains(text, want) {
			t.Errorf("%q が無い:\n%s", want, text)
		}
	}
}
