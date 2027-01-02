package editor

import (
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/internal/editcmd"
)

// 見比べの間の折りたたみの時間を測る（#996）。1 万行のファイルは、10 行ごとに "f {" から "}" までの関数が 1,000 個並び、相手のファイルとは、
// 10 個に 1 個の関数の中の 1 行と、足した 1 行が違う。1 回は、キーの列を処理して、両側の画面を描くことである。

const diffFoldBenchFuncs = 1000

// diffFoldBenchEditor は、見比べている 2 つの client のエディタを作る。イベントループは動かさず、キーは feed で直に処理する。
// layout が "none" なら範囲を送らず、"open" ならすべて開き、"closed" ならすべて閉じる。
func diffFoldBenchEditor(b *testing.B, layout string) *Editor {
	b.Helper()
	dir := b.TempDir()
	const body = "f {\n\ta\n\tb\n\tc\n\td\n\te\n\tg\n\th\n}\n\n"
	var other strings.Builder
	for i := range diffFoldBenchFuncs {
		if i%10 == 0 {
			other.WriteString(strings.Replace(body, "\tc\n", "\tC\n\tadded\n", 1))
		} else {
			other.WriteString(body)
		}
	}
	paths := [2]string{filepath.Join(dir, "a.txt"), filepath.Join(dir, "b.txt")}
	for i, text := range []string{strings.Repeat(body, diffFoldBenchFuncs), other.String()} {
		if err := os.WriteFile(paths[i], []byte(text), 0o600); err != nil {
			b.Fatal(err)
		}
	}
	term := func() *fakeTerm {
		t := newFakeTerm()
		t.w, t.h = 120, 50
		return t
	}
	e, err := New(term(), Config{WorkDir: dir, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	if err != nil {
		b.Fatal(err)
	}
	if err := e.Open(paths[0]); err != nil {
		b.Fatal(err)
	}
	done := make(chan error, 1)
	e.attach(attachRequest{term: term(), info: ClientInfo{ID: 2, WorkDir: dir, Files: paths[1:]}, done: done})
	if err := <-done; err != nil {
		b.Fatal(err)
	}
	var bs [2]*bufView
	for i, c := range e.clients {
		bs[i] = e.viewOf(c).cur
	}
	e.startDiff(bs[0].bufferState, bs[1].bufferState)
	if layout != "none" {
		for i := range bs {
			lines := make([]string, bs[i].buf.LineCount())
			for l := range lines {
				lines[l] = bs[i].buf.Line(l)
			}
			e.setFolds("x", ext.FoldSetParams{Buffer: bs[i].id, Folds: bracesOf(lines)})
		}
	}
	e.useClient(e.clients[0])
	e.feed(editcmd.MustParseKeys("4995G")) // 関数の中
	if layout == "closed" {
		e.feed(editcmd.MustParseKeys("zM"))
	}
	return e
}

// BenchmarkDiffFoldKey は、1 回のキーの時間を、範囲の開閉ごとに測る。draw は描画だけ、move は j、toggle は za の 2 回、all は zM と
// zR の組、unchanged は <Leader>z の 2 回、edit はファイルの先頭に行を足して消す編集である。j は 1 回ごとに 1 行進むので、回数は -benchtime で、見えている行の数の半分（1,000 回）より少なくする。
func BenchmarkDiffFoldKey(b *testing.B) {
	for _, op := range []struct{ name, keys string }{{"draw", ""}, {"move", "j"}, {"toggle", "zaza"}, {"all", "zMzR"}, {"unchanged", "<Space>z<Space>z"}, {"edit", "ggOx<Esc>dd"}} {
		for _, layout := range []string{"none", "open", "closed"} {
			b.Run(op.name+"/"+layout, func(b *testing.B) {
				e := diffFoldBenchEditor(b, layout)
				defer e.closeBench(b)
				keys := editcmd.MustParseKeys(op.keys)
				b.ResetTimer()
				for range b.N {
					e.feed(keys)
				}
			})
		}
	}
}
