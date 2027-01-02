//go:build linux

package editor

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"golang.org/x/sys/unix"

	"github.com/piplupflipper/vi-imitation/internal/option"
	"github.com/piplupflipper/vi-imitation/internal/persist"
)

// stateWrites は、ディレクトリ dir の state.json が書き換わった回数を数える関数を返す。返す関数は、前に呼んだ後の回数を返す。
// 書き換えは同じディレクトリの一時ファイルの rename なので、inotify で state.json への rename を数える。
func stateWrites(t *testing.T, dir string) func() int {
	t.Helper()
	fd, err := unix.InotifyInit1(unix.IN_NONBLOCK | unix.IN_CLOEXEC)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = unix.Close(fd) })
	// inotify は、続けて起きた同じ中身のイベントを 1 つにまとめる。一時ファイルの名前は毎回違うので、その IN_MOVED_FROM も受けて区切る。
	if _, err := unix.InotifyAddWatch(fd, dir, unix.IN_MOVED_FROM|unix.IN_MOVED_TO); err != nil {
		t.Fatal(err)
	}
	return func() int {
		t.Helper()
		count := 0
		buf := make([]byte, 64*1024)
		for {
			n, err := unix.Read(fd, buf)
			if errors.Is(err, unix.EAGAIN) {
				return count
			}
			if err != nil {
				t.Fatal(err)
			}
			for off := 0; off < n; {
				size := int(binary.NativeEndian.Uint32(buf[off+12:]))
				name := buf[off+unix.SizeofInotifyEvent : off+unix.SizeofInotifyEvent+size]
				if string(bytes.TrimRight(name, "\x00")) == persist.StateFileName {
					count++
				}
				off += unix.SizeofInotifyEvent + size
			}
		}
	}
}

// fiveFiles は、10 行のファイル f0.txt から f4.txt を作り、ディレクトリとパスを返す。
func fiveFiles(t *testing.T) (dir string, paths []string) {
	t.Helper()
	files := map[string]string{"other.txt": "other\n"}
	for i := range 5 {
		files[fmt.Sprintf("f%d.txt", i)] = strings.Repeat("x\n", 10)
	}
	dir = writeFiles(t, files)
	for i := range 5 {
		paths = append(paths, filepath.Join(dir, fmt.Sprintf("f%d.txt", i)))
	}
	return dir, paths
}

// checkCursorLines は、paths の i 番目のファイルに残した行が i+1（0 から数える）であることを確かめる。
func checkCursorLines(t *testing.T, stateDir string, paths []string) {
	t.Helper()
	for i, path := range paths {
		if p, ok, err := persist.LoadCursor(stateDir, path); !ok || err != nil || p.Line != i+1 {
			t.Errorf("%s: %v, %v, %v; want 行 %d", filepath.Base(path), p, ok, err, i+1)
		}
	}
}

// moveLines は、5 つのタブの最初から順に回り、i 番目のタブのカーソルを i+2 行目に置くキーの列である。最後は最初のタブに戻る。
// 起動の引数で開くと最後のタブから始まるので、start で開いたときは、前に <Tab> を足して最初のタブへ移る。
const moveLines = "2G<Tab>3G<Tab>4G<Tab>5G<Tab>6G<Tab>"

// 複数のタブを閉じる操作（:qa、設定 quitAll.allClients の :qa、端末の切れた client の後始末）は、カーソルの位置を
// 1 回の書き換えでまとめて残す。タブごとに書くと、ロックを取れないときの待ちが、タブの数だけ重なる（#593）。
//
// req: FR-166
func TestCloseTabsWritesCursorsOnce(t *testing.T) {
	t.Run(":qa", func(t *testing.T) {
		dir, paths := fiveFiles(t)
		stateDir := t.TempDir()
		h := start(t, persistConfig(dir, stateDir, false, true), paths...)
		h.keys("<Tab>" + moveLines)
		h.settle()
		writes := stateWrites(t, stateDir)
		h.quit(":qa<CR>")
		if n := writes(); n != 1 {
			t.Errorf(":qa の state.json の書き換え = %d 回, want 1", n)
		}
		checkCursorLines(t, stateDir, paths)
	})
	t.Run("allClients", func(t *testing.T) {
		dir, paths := fiveFiles(t)
		stateDir := t.TempDir()
		cfg := persistConfig(dir, stateDir, false, true)
		cfg.Options[option.QuitAllAllClients] = option.BoolValue(true)
		h := start(t, cfg, filepath.Join(dir, "other.txt"))
		b := h.attach(ClientInfo{ID: 2, Files: paths})
		b.keys(moveLines)
		h.settle()
		writes := stateWrites(t, stateDir)
		h.quit(":qa<CR>")
		if n := writes(); n != 1 {
			t.Errorf("すべての client を終える :qa の state.json の書き換え = %d 回, want 1", n)
		}
		checkCursorLines(t, stateDir, paths)
	})
	t.Run("端末が切れた client", func(t *testing.T) {
		dir, paths := fiveFiles(t)
		stateDir := t.TempDir()
		h := start(t, persistConfig(dir, stateDir, false, true), filepath.Join(dir, "other.txt"))
		b := h.attach(ClientInfo{ID: 2, Files: paths})
		b.keys(moveLines)
		h.settle()
		writes := stateWrites(t, stateDir)
		b.term.closeInput()
		h.eventually("client 2 の終わり", func() bool { return len(h.clients()) == 1 })
		h.e.do(func() {}) // client を外した周回の終わりまで待つ
		if n := writes(); n != 1 {
			t.Errorf("端末が切れた client の state.json の書き換え = %d 回, want 1", n)
		}
		checkCursorLines(t, stateDir, paths)
	})
}

// 未保存の変更があって :qa を断るときは、どのタブも閉じないので、カーソルの位置を書かない。:qa! は、変更を捨てて 1 回で残す。
//
// req: FR-166
func TestRefusedQuitAllKeepsCursorState(t *testing.T) {
	dir, paths := fiveFiles(t)
	stateDir := t.TempDir()
	h := start(t, persistConfig(dir, stateDir, false, true), paths...)
	h.keys("<Tab>" + moveLines + "x")
	h.settle()
	writes := stateWrites(t, stateDir)
	h.keys(":qa<CR>")
	h.waitMessage("E37")
	h.e.do(func() {
		if n := len(h.clients()[0].tabs); n != 5 {
			t.Errorf("断った後のタブ = %d, want 5", n)
		}
	})
	if n := writes(); n != 0 {
		t.Errorf("断った :qa の state.json の書き換え = %d 回, want 0", n)
	}
	h.quit(":qa!<CR>")
	if n := writes(); n != 1 {
		t.Errorf(":qa! の state.json の書き換え = %d 回, want 1", n)
	}
	checkCursorLines(t, stateDir, paths)
}

// 1 行に書いた :bd | e は、閉じるのと開き直すのを、イベントループの同じ周回で行う。
// このときも、開き直す前に位置を書くので（restoreCursor）、カーソルは閉じたときの位置に戻る。
//
// req: FR-166
func TestReopenInSameIterationRestoresCursor(t *testing.T) {
	dir, paths := fiveFiles(t)
	h := start(t, persistConfig(dir, t.TempDir(), false, true), paths[1], paths[0])
	h.keys("7G:bd | e f0.txt<CR>")
	h.settle()
	h.e.do(func() {
		if got := h.cur().path; got != paths[0] {
			t.Errorf("開き直した後のバッファ = %q", got)
		}
	})
	if got := h.cursor(); got.Line != 6 {
		t.Errorf("開き直した後の行 = %d, want 6", got.Line)
	}
}

// exitHook は、終わりを知らされたときに onExit を呼ぶ偽の端末である。
type exitHook struct {
	*exitTerm
	onExit func()
}

func (x *exitHook) Exit(reason string) {
	x.onExit()
	x.exitTerm.Exit(reason)
}

// ほかの client が残るときの :q は、閉じたファイルの位置を書いてから、client に終わりを知らせる。
// 端末が戻ってすぐに、別の server で同じファイルを開いても、閉じたときの位置を読めるようにするためである。
//
// req: FR-166
func TestCursorWrittenBeforeExit(t *testing.T) {
	dir, paths := fiveFiles(t)
	stateDir := t.TempDir()
	h := start(t, persistConfig(dir, stateDir, false, true), filepath.Join(dir, "other.txt"))
	term := &exitHook{exitTerm: &exitTerm{fakeTerm: newFakeTerm()}}
	atExit := make(chan string, 1)
	term.onExit = func() {
		p, ok, err := persist.LoadCursor(stateDir, paths[0])
		atExit <- fmt.Sprintf("行 %d, %v, %v", p.Line, ok, err)
	}
	h.peers = append(h.peers, term.fakeTerm)
	if err := h.e.Attach(term, ClientInfo{ID: 2, Files: paths[:1]}); err != nil {
		t.Fatal(err)
	}
	(&peer{h: h, term: term.exitTerm}).keys("4G:q<CR>")
	h.eventually("client 2 の終わり", func() bool { return len(term.exits()) == 1 })
	if got, want := <-atExit, "行 3, true, <nil>"; got != want {
		t.Errorf("終わりを知らせた時点の位置 = %s, want %s", got, want)
	}
}

// SaveState は、カーソルの位置と入力の履歴を 1 回ずつ書き、続く Close は、もう書かない。
// 拡張機能を止める期限を、書き終えてから決められるようにするためである（cmd/vi-imitation の closeServer。#593）。
//
// req: FR-166, FR-449
func TestSaveStateBeforeClose(t *testing.T) {
	dir, paths := fiveFiles(t)
	stateDir := t.TempDir()
	cfg := persistConfig(dir, stateDir, false, true)
	cfg.Options[option.CommandLineHistoryPersist] = option.BoolValue(true)
	h := start(t, cfg, paths...)
	h.keys("<Tab>" + moveLines + ":set wrap<CR>")
	h.settle()
	writes := stateWrites(t, stateDir)
	h.cancel()
	if err := <-h.done; !errors.Is(err, context.Canceled) {
		t.Errorf("Run = %v", err)
	}
	h.done <- nil
	h.e.SaveState()
	if n := writes(); n != 2 {
		t.Errorf("SaveState の書き換え = %d 回, want 2（カーソルの位置と履歴）", n)
	}
	checkCursorLines(t, stateDir, paths)
	if err := h.e.Close(t.Context()); err != nil {
		t.Errorf("Close = %v", err)
	}
	if n := writes(); n != 0 {
		t.Errorf("SaveState の後の Close の書き換え = %d 回, want 0", n)
	}
}

// カーソルの位置を書けなければ、エディタが続くときはメッセージの行に警告を出す。終わるときは画面に出せないので、ログに残す。
//
// req: FR-166
func TestCursorWriteFails(t *testing.T) {
	dir, paths := fiveFiles(t)
	blocker := filepath.Join(t.TempDir(), "file") // 置き場の親がファイルなので、ディレクトリを作れない
	if err := os.WriteFile(blocker, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	var log bytes.Buffer
	cfg := persistConfig(dir, filepath.Join(blocker, "state"), false, true)
	cfg.Logger = slog.New(slog.NewTextHandler(&log, nil))
	h := start(t, cfg, paths[:2]...)
	h.keys(":bd<CR>")
	h.waitMessage("カーソルの位置を残せません")
	const warned = "カーソルの位置を残せない"
	var before int
	h.e.do(func() { before = strings.Count(log.String(), warned) })
	h.quit(":q<CR>")
	if after := strings.Count(log.String(), warned); before != 1 || after != 2 {
		t.Errorf("ログの警告 = :bd の後 %d 件、:q の後 %d 件, want 1 と 2:\n%s", before, after, log.String())
	}
}

// 1 回にまとめて残す位置の並びは、1 つずつ閉じたときと同じく、後から閉じたものほど新しい。件数の上限では、先に閉じたものから捨てる。
//
// req: FR-166
func TestClosedCursorsOrder(t *testing.T) {
	dir, paths := fiveFiles(t)
	h := start(t, persistConfig(dir, t.TempDir(), false, true), paths...)
	h.e.do(func() {
		for _, bs := range slices.Clone(h.clients()[0].tabs[:3]) {
			h.e.closeBufferState(bs.bufferState)
		}
		var got []string
		for _, c := range h.e.closed.list {
			got = append(got, filepath.Base(c.Path))
		}
		if want := []string{"f2.txt", "f1.txt", "f0.txt"}; !slices.Equal(got, want) {
			t.Errorf("取っておいた位置の並び = %q, want %q", got, want)
		}
	})
}
