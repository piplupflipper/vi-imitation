package editor

import (
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/internal/editcmd"
)

// 折りたためる範囲の多いファイルで、行の数を変える編集の時間を測る（#778）。
// 2 万行のファイルは、5 行ごとに "f {" から "}" までの関数が 4,000 個並ぶ。範囲の一覧は 1 回だけ送り、編集の後に送り直さない。
// 1 回は、キーの列を処理して画面を 1 回描くことである。

const foldBenchFuncs = 4000

// foldBenchRanges は、範囲の置き方ごとの一覧を返す。
func foldBenchRanges(layout string) []ext.FoldRange {
	const lines = foldBenchFuncs * 5
	var rs []ext.FoldRange
	switch layout {
	case "none":
	case "nested": // 100 段の入れ子が 40 個
		for g := range foldBenchFuncs / 100 {
			for d := range 100 {
				rs = append(rs, ext.FoldRange{StartLine: g*500 + d, EndLine: g*500 + 500 - d})
			}
		}
	case "deep": // 4,000 段の入れ子が 1 つ
		for d := range foldBenchFuncs {
			rs = append(rs, ext.FoldRange{StartLine: d, EndLine: lines - d})
		}
	default:
		for i := range foldBenchFuncs {
			rs = append(rs, ext.FoldRange{StartLine: i * 5, EndLine: i*5 + 4})
		}
	}
	return rs
}

// foldBenchEditor は、foldBenchRanges(layout) の範囲を持つエディタを作る。イベントループは動かさず、キーは feed で直に処理する。
// layout が "closed" なら、すべて閉じる。"one" なら、最後の範囲だけを閉じる。
func foldBenchEditor(b *testing.B, layout string) *Editor {
	b.Helper()
	path := filepath.Join(b.TempDir(), "a.txt")
	if err := os.WriteFile(path, []byte(strings.Repeat("f {\n\ta\n\tb\n}\n\n", foldBenchFuncs)), 0o600); err != nil {
		b.Fatal(err)
	}
	e, err := New(newFakeTerm(), Config{WorkDir: b.TempDir(), Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	if err != nil {
		b.Fatal(err)
	}
	if err := e.Open(path); err != nil {
		b.Fatal(err)
	}
	if rs := foldBenchRanges(layout); len(rs) > 0 {
		e.setFolds("x", ext.FoldSetParams{Buffer: e.cur.id, Version: ext.Version(e.cur.buf.Version()), Folds: rs})
		switch layout {
		case "closed":
			e.cur.folds.CloseAll()
		case "one":
			e.cur.folds.Close(foldBenchFuncs*5-5, 1)
		}
	}
	e.render()
	return e
}

func (e *Editor) feed(ks []editcmd.Key) {
	for _, k := range ks {
		e.handleKey(k)
	}
	e.render()
}

func (e *Editor) closeBench(b *testing.B) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := e.Close(ctx); err != nil {
		b.Error(err)
	}
}

// BenchmarkFoldEdit は、行の数を変える大きい操作の時間を、範囲の置き方ごとに測る。
func BenchmarkFoldEdit(b *testing.B) {
	for _, op := range []struct{ name, prep, keys string }{
		{"substitute", "", ":%s/$/\\r}/<CR>"},
		{"global", "", ":g/f/d<CR>"},
		{"macro", "qaojx<Esc>jqu", "4000@a"},
		{"undo", ":%s/$/\\r}/<CR>", "u"},
	} {
		for _, layout := range []string{"none", "open", "one", "closed", "nested", "deep"} {
			b.Run(op.name+"/"+layout, func(b *testing.B) {
				keys := editcmd.MustParseKeys(op.keys)
				for range b.N {
					b.StopTimer()
					e := foldBenchEditor(b, layout)
					e.feed(editcmd.MustParseKeys(op.prep))
					v := e.cur.buf.Version()
					b.StartTimer()
					e.feed(keys)
					b.StopTimer()
					if e.cur.buf.Version() == v {
						b.Fatalf("編集していない: %q", e.message.Text)
					}
					e.closeBench(b)
				}
			})
		}
	}
}

// BenchmarkFoldKey は、1 回のキーの時間を、範囲の置き方ごとに測る。
// type は 1 文字の入力、down は j と k の組、newline は一覧が届いた直後の改行の入力（一覧を受け取る時間は含めない）である。
func BenchmarkFoldKey(b *testing.B) {
	for _, op := range []struct{ name, prep, keys string }{
		{"type", "10000Gi", "x"},
		{"down", "10000G", "jk"},
		{"newline", "10000Gi", "<CR>"},
	} {
		for _, layout := range []string{"none", "open", "one", "closed", "nested"} {
			b.Run(op.name+"/"+layout, func(b *testing.B) {
				e := foldBenchEditor(b, layout)
				e.feed(editcmd.MustParseKeys(op.prep))
				keys := editcmd.MustParseKeys(op.keys)
				rs := foldBenchRanges(layout)
				b.ResetTimer()
				for range b.N {
					if op.name == "newline" {
						b.StopTimer()
						e.setFolds("x", ext.FoldSetParams{Buffer: e.cur.id, Version: ext.Version(e.cur.buf.Version()), Folds: rs})
						b.StartTimer()
					}
					e.feed(keys)
				}
				b.StopTimer()
				e.closeBench(b)
			})
		}
	}
}

// BenchmarkFoldOldList は、2 万個の編集より前の版で作った一覧が届いたときに、範囲をずらして持つ時間を測る。
func BenchmarkFoldOldList(b *testing.B) {
	e := foldBenchEditor(b, "none")
	defer e.closeBench(b)
	p := ext.FoldSetParams{Buffer: e.cur.id, Version: ext.Version(e.cur.buf.Version()), Folds: foldBenchRanges("open")}
	e.feed(editcmd.MustParseKeys(":%s/$/\\r}/<CR>"))
	b.ResetTimer()
	for range b.N {
		e.setFolds("x", p)
	}
}
