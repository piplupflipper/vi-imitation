package editor

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/internal/buffer"
)

// BenchmarkReload は、ファイルの読み直し（reloadFromDisk）の時間を、変わった行の置き方ごとに測る（#808）。
// "hunks" は塊ごとの編集、"single" は前後の共通の行を除いた 1 つの編集（reloadEdits）である。ファイルを読む時間と描く時間は含めない。
// バッファには、10 行ごとの折りたためる範囲（半分は閉じる）と、それぞれ 200 件の診断と印がある。
func BenchmarkReload(b *testing.B) {
	for _, n := range []int{10_000, 100_000} {
		base := make([]string, n)
		for i := range base {
			base[i] = fmt.Sprintf("\tline %d of the file := something(%d)", i, i*7)
		}
		// scatter は、離れた k か所の 1 行を 2 行に変える。
		scatter := func(k int) string {
			lines := strings.Split(strings.Join(base, "\n"), "\n")
			for i := range k {
				lines[i*(n-1)/max(k-1, 1)] = fmt.Sprintf("changed %d\nadded", i)
			}
			return strings.Join(lines, "\n") + "\n"
		}
		for _, c := range []struct{ name, text string }{
			{"append", strings.Join(base, "\n") + "\nnew line\n"},
			{"2", scatter(2)},
			{"100", scatter(100)},
			{"1000", scatter(1000)},
			{"3000", scatter(3000)},
			{"all", strings.ReplaceAll(strings.Join(base, "\n"), "line", "LINE") + "\n"},
		} {
			for _, mode := range []string{"single", "hunks"} {
				b.Run(fmt.Sprintf("%d/%s/%s", n, c.name, mode), func(b *testing.B) {
					next := buffer.New(c.text)
					for range b.N {
						b.StopTimer()
						e := reloadBenchEditor(b, base)
						b.StartTimer()
						if mode == "single" {
							e.reload(e.cur.bufferState, next)
						} else {
							e.reloadFromDisk(e.cur.bufferState, next)
						}
						b.StopTimer()
						if e.cur.buf.Text()+"\n" != c.text {
							b.Fatal("読み直しの後のテキストが違う")
						}
						ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
						if err := e.Close(ctx); err != nil {
							b.Error(err)
						}
						cancel()
					}
				})
			}
		}
	}
}

// reloadBenchEditor は、lines のファイルを開き、BenchmarkReload の表示のデータを付けたエディタを作る。
func reloadBenchEditor(b *testing.B, lines []string) *Editor {
	b.Helper()
	dir := b.TempDir()
	path := filepath.Join(dir, "a.txt")
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		b.Fatal(err)
	}
	e, err := New(newFakeTerm(), Config{WorkDir: dir, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	if err != nil {
		b.Fatal(err)
	}
	if err := e.Open(path); err != nil {
		b.Fatal(err)
	}
	bs, n := e.cur, len(lines)
	var folds []ext.FoldRange
	for i := 0; i+10 <= n; i += 10 {
		folds = append(folds, ext.FoldRange{StartLine: i, EndLine: i + 9})
	}
	e.setFolds("x", ext.FoldSetParams{Buffer: bs.id, Version: ext.Version(bs.buf.Version()), Folds: folds})
	for i := 0; i+10 <= n; i += 20 {
		bs.folds.Close(i, 1)
	}
	for i := range 200 {
		l := i * n / 200
		bs.signs["x"] = append(bs.signs["x"], ext.Sign{Line: l})
		bs.diagnostics["x"] = append(bs.diagnostics["x"], ext.Diagnostic{Range: ext.Range{Start: ext.Position{Line: l}, End: ext.Position{Line: l, Byte: 2}}})
	}
	return e
}
