package client

import (
	"errors"
	"io"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/piplupflipper/vi-imitation/internal/editcmd"
	"github.com/piplupflipper/vi-imitation/internal/protocol"
	"github.com/piplupflipper/vi-imitation/internal/term"
	"github.com/piplupflipper/vi-imitation/internal/ui"
)

// fakeTerm は、テスト用の端末である。出したものを記録する。
type fakeTerm struct {
	in chan term.Event

	mu       sync.Mutex
	draws    []ui.Screen
	clip     []string
	restored int
}

func newFakeTerm() *fakeTerm { return &fakeTerm{in: make(chan term.Event, 8)} }

func (f *fakeTerm) Input() <-chan term.Event { return f.in }
func (f *fakeTerm) Size() (int, int)         { return 120, 40 }

func (f *fakeTerm) Draw(s ui.Screen) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.draws = append(f.draws, s)
	return nil
}

func (f *fakeTerm) SetClipboard(text string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.clip = append(f.clip, text)
	return nil
}

func (f *fakeTerm) Restore() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.restored++
	return nil
}

func runClient(tm Terminal, c protocol.ClientConn) <-chan error {
	done := make(chan error, 1)
	go func() { done <- Run(tm, c, nil) }()
	return done
}

func wait(t *testing.T, done <-chan error) {
	t.Helper()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run = %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not return")
	}
}

// client は、最初に編集の client の Hello で端末の大きさを送り、端末のキーをそのまま server へ送る。
// server から届いた画面とクリップボードへの書き込みを届いた順に端末へ出し、server が閉じたら端末を戻して戻る。
func TestRunForwardsAndApplies(t *testing.T) {
	tm := newFakeTerm()
	c, s := protocol.Pipe()
	done := runClient(tm, c)

	first, err := s.Recv()
	if err != nil {
		t.Fatal(err)
	}
	if want := (protocol.Hello{Kind: protocol.KindEdit, Width: 120, Height: 40}); !reflect.DeepEqual(first, want) {
		t.Fatalf("first message = %+v, want %+v", first, want)
	}
	key := editcmd.Key{Code: editcmd.CodeEsc}
	tm.in <- term.Event{Key: key}
	tm.in <- term.Event{Paste: "p"}
	if ev, err := s.Recv(); err != nil || ev != (protocol.Event{Key: key}) {
		t.Fatalf("event = %+v, %v; want <Esc>", ev, err)
	}
	if ev, err := s.Recv(); err != nil || ev != (protocol.Event{Paste: "p"}) {
		t.Fatalf("event = %+v, %v; want paste", ev, err)
	}

	g := ui.NewGrid(3, 2)
	if err := s.Send(protocol.Draw{Screen: ui.Screen{Grid: g}}); err != nil {
		t.Fatal(err)
	}
	if err := s.Send(protocol.SetClipboard{Text: "yank"}); err != nil {
		t.Fatal(err)
	}
	if err := s.Send(protocol.Exit{}); err != nil {
		t.Fatal(err)
	}
	_ = s.Close()
	wait(t, done)

	tm.mu.Lock()
	defer tm.mu.Unlock()
	if len(tm.draws) != 1 || tm.draws[0].Grid != g {
		t.Errorf("draws = %v, want the one screen the server sent", tm.draws)
	}
	if len(tm.clip) != 1 || tm.clip[0] != "yank" {
		t.Errorf("clipboard = %q, want [yank]", tm.clip)
	}
	if tm.restored != 1 {
		t.Errorf("Restore called %d times, want 1", tm.restored)
	}
}

// server が終わりの知らせ（Exit）を送らずに接続を閉じたら、client は端末を戻してから ErrServerLost を返す。
// 理由付きの Exit なら、その理由の ServerExitError を返す（PR #200 のレビューの推奨 2）。
func TestRunReportsServerEnd(t *testing.T) {
	for _, tt := range []struct {
		name string
		last []protocol.ServerMessage
		want func(error) bool
	}{
		{"lost", nil, func(err error) bool { return errors.Is(err, ErrServerLost) }},
		{"reason", []protocol.ServerMessage{protocol.Exit{Reason: "stopped"}}, func(err error) bool {
			var e *ServerExitError
			return errors.As(err, &e) && e.Reason == "stopped"
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			tm := newFakeTerm()
			c, s := protocol.Pipe()
			done := runClient(tm, c)
			if _, err := s.Recv(); err != nil {
				t.Fatal(err)
			}
			for _, m := range tt.last {
				if err := s.Send(m); err != nil {
					t.Fatal(err)
				}
			}
			_ = s.Close()
			select {
			case err := <-done:
				if !tt.want(err) {
					t.Fatalf("Run = %v", err)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("Run did not return")
			}
			tm.mu.Lock()
			defer tm.mu.Unlock()
			if tm.restored != 1 {
				t.Errorf("Restore called %d times, want 1", tm.restored)
			}
		})
	}
}

// 端末の入力が終わったら、client は接続を閉じて server に知らせ、端末を戻して戻る。
func TestRunClosesWhenTerminalInputEnds(t *testing.T) {
	tm := newFakeTerm()
	c, s := protocol.Pipe()
	done := runClient(tm, c)
	if _, err := s.Recv(); err != nil {
		t.Fatal(err)
	}
	close(tm.in)
	if _, err := s.Recv(); !errors.Is(err, io.EOF) {
		t.Fatalf("server Recv: err = %v, want io.EOF", err)
	}
	wait(t, done)
	tm.mu.Lock()
	defer tm.mu.Unlock()
	if tm.restored != 1 {
		t.Errorf("Restore called %d times, want 1", tm.restored)
	}
}

// Start は Hello を送って最初のメッセージを返し、端末には何も出さない。Continue はそのメッセージを最初に出してから続ける。
func TestStartContinue(t *testing.T) {
	tm := newFakeTerm()
	c, s := protocol.Pipe()
	hello := protocol.Hello{Kind: protocol.KindEdit, Width: 120, Height: 40, Files: []string{"/a"}, ReadOnly: true}
	go func() {
		if m, err := s.Recv(); err != nil || !reflect.DeepEqual(m, hello) {
			t.Errorf("server Recv = %#v, %v; want %#v", m, err, hello)
		}
		_ = s.Send(protocol.Draw{Screen: ui.Screen{Grid: ui.NewGrid(2, 1)}})
		_ = s.Send(protocol.Exit{})
		_ = s.Close()
	}()
	first, err := Start(c, hello)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := first.(protocol.Draw); !ok {
		t.Fatalf("first = %#v, want Draw", first)
	}
	tm.mu.Lock()
	n := len(tm.draws)
	tm.mu.Unlock()
	if n != 0 {
		t.Fatalf("Start が端末に %d 回描いた", n)
	}
	close(tm.in)
	if err := Continue(tm, c, first, nil); err != nil {
		t.Fatalf("Continue = %v", err)
	}
	tm.mu.Lock()
	defer tm.mu.Unlock()
	if len(tm.draws) != 1 || tm.restored != 1 {
		t.Errorf("draws %d, restored %d; want 1, 1", len(tm.draws), tm.restored)
	}
}

// finishTerm は、Finish を持つ端末である。Finish は、届いていた late を送り終えてから入力を閉じる。
type finishTerm struct {
	*fakeTerm
	late []editcmd.Key
}

func (f *finishTerm) Finish() {
	go func() {
		for _, k := range f.late {
			f.in <- term.Event{Key: k}
		}
		close(f.in)
	}()
}

// 部品の client は、終わりの知らせを受けても、端末に届いていたキーを server へ送り終えてから接続を閉じる（#1143）。
//
// req: FR-67
func TestRunComponentFinishesKeys(t *testing.T) {
	keys := editcmd.MustParseKeys(strings.Repeat("jk", 50))
	tm := &finishTerm{fakeTerm: newFakeTerm(), late: keys}
	c, s := protocol.Pipe()
	done := make(chan error, 1)
	go func() { done <- RunComponent(tm, c, protocol.KindPopup, 7, "", nil) }()
	if m, err := s.Recv(); err != nil || m.(protocol.Hello).View != 7 {
		t.Fatalf("最初のメッセージ = %+v, %v", m, err)
	}
	if err := s.Send(protocol.Exit{}); err != nil {
		t.Fatal(err)
	}
	defer time.AfterFunc(5*time.Second, func() { _ = s.Close() }).Stop() // 届かなければ、Recv を誤りで戻す
	for i, k := range keys {
		if ev, err := s.Recv(); err != nil || ev != (protocol.Event{Key: k}) {
			t.Fatalf("%d 個目 = %+v, %v; want %v", i, ev, err, k)
		}
	}
	if m, err := s.Recv(); err == nil {
		t.Errorf("送り終えた後のメッセージ = %+v", m)
	}
	wait(t, done)
}

// Start は、server が Hello を読まずに理由付きの終わりの知らせを送って閉じたときも、その知らせを返す。
func TestStartBusy(t *testing.T) {
	c, s := protocol.Pipe()
	go func() {
		_ = s.Send(protocol.Exit{Reason: "busy"})
		_ = s.Close()
	}()
	m, err := Start(c, protocol.Hello{Kind: protocol.KindEdit})
	if ex, ok := m.(protocol.Exit); err != nil || !ok || ex.Reason != "busy" {
		t.Errorf("Start = %#v, %v; want Exit busy", m, err)
	}
}
