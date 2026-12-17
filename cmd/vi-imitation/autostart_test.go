package main

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"testing"
	"time"

	"github.com/piplupflipper/vi-imitation/internal/mux"
	"github.com/piplupflipper/vi-imitation/internal/protocol"
	"github.com/piplupflipper/vi-imitation/internal/server"
)

// closeCountConn は、Close を呼んだかを覚える接続である。connectStarted は Close のほかは呼ばない。
type closeCountConn struct {
	protocol.ClientConn
	closed bool
}

func (c *closeCountConn) Close() error {
	c.closed = true
	return nil
}

// connectStarted は、終わる途中の server に繋いだ（最初のメッセージが理由 server.EndingReason の終わりの知らせ）ら、
// 接続を閉じて connect からやり直し、次の server の最初のメッセージを返す（#625）。
// ほかの理由の終わりの知らせと画面は、やり直さずに返す。期限を過ぎても断られ続けたら、その終わりの知らせを返す。
//
// req: FR-59
func TestConnectStartedRetriesEndingServer(t *testing.T) {
	logger := slog.New(slog.DiscardHandler)
	draw := protocol.Draw{}
	ending := protocol.Exit{Reason: server.EndingReason}
	cases := []struct {
		name     string
		firsts   []protocol.ServerMessage // connect の回ごとの、start が返す最初のメッセージ
		deadline time.Duration
		want     protocol.ServerMessage
		connects int
	}{
		{"終わる途中の server の次に起動し直した server", []protocol.ServerMessage{ending, ending, draw}, time.Minute, draw, 3},
		{"画面", []protocol.ServerMessage{draw}, time.Minute, draw, 1},
		{"ほかの理由の終わりの知らせ", []protocol.ServerMessage{protocol.Exit{Reason: "a.txt を開けない"}, draw}, time.Minute, protocol.Exit{Reason: "a.txt を開けない"}, 1},
		{"理由の無い終わりの知らせ", []protocol.ServerMessage{protocol.Exit{}, draw}, time.Minute, protocol.Exit{}, 1},
		{"期限を過ぎた", []protocol.ServerMessage{ending, draw}, 0, ending, 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var conns []*closeCountConn
			connect := func() (protocol.ClientConn, error) {
				c := &closeCountConn{}
				conns = append(conns, c)
				return c, nil
			}
			start := func(protocol.ClientConn) (protocol.ServerMessage, error) {
				return tc.firsts[len(conns)-1], nil
			}
			conn, first, problem := connectStarted(context.Background(), time.Now().Add(tc.deadline), connect, start, logger)
			if problem != nil {
				t.Fatalf("problem = %v, want nil", problem)
			}
			if first != tc.want {
				t.Errorf("first = %#v, want %#v", first, tc.want)
			}
			if len(conns) != tc.connects {
				t.Fatalf("connect が %d 回呼ばれた。want %d", len(conns), tc.connects)
			}
			if conn != conns[len(conns)-1] {
				t.Errorf("返した接続が最後に繋いだ接続でない")
			}
			for i, c := range conns {
				if last := i == len(conns)-1; c.closed == last {
					t.Errorf("接続 %d の closed = %v, want %v", i, c.closed, !last)
				}
			}
		})
	}
}

// connectStarted は、connect が接続を返さなければその problem を返し、start が problem を返したら接続を閉じて problem を返す。
// 繋ぎ直しを待つ間に ctx が終われば、接続を返さずに誤りを返す。
func TestConnectStartedProblems(t *testing.T) {
	logger := slog.New(slog.DiscardHandler)
	errUnit := errors.New("tmux の window を引けない")
	conn, first, problem := connectStarted(context.Background(), time.Now().Add(time.Minute),
		func() (protocol.ClientConn, error) { return nil, errUnit },
		func(protocol.ClientConn) (protocol.ServerMessage, error) {
			t.Fatal("start was called")
			return nil, nil
		}, logger)
	if conn != nil || first != nil || !errors.Is(problem, errUnit) {
		t.Errorf("connect の誤り: %v, %#v, %v; want nil, nil, %v", conn, first, problem, errUnit)
	}

	errLost := errors.New("server との接続が切れた")
	c := &closeCountConn{}
	conn, first, problem = connectStarted(context.Background(), time.Now().Add(time.Minute),
		func() (protocol.ClientConn, error) { return c, nil },
		func(protocol.ClientConn) (protocol.ServerMessage, error) { return nil, errLost }, logger)
	if conn != nil || first != nil || !errors.Is(problem, errLost) || !c.closed {
		t.Errorf("start の誤り: %v, %#v, %v, closed %v; want nil, nil, %v, true", conn, first, problem, c.closed, errLost)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	conn, _, problem = connectStarted(ctx, time.Now().Add(time.Minute),
		func() (protocol.ClientConn, error) { return &closeCountConn{}, nil },
		func(protocol.ClientConn) (protocol.ServerMessage, error) {
			return protocol.Exit{Reason: server.EndingReason}, nil
		}, logger)
	if conn != nil || !errors.Is(problem, context.Canceled) {
		t.Errorf("ctx の終わり: %v, %v; want nil, context.Canceled", conn, problem)
	}
}

// clientHello は、:terminal.popup のポップアップの中の印（mux.EnvInPopup。mux.InPane が足す）を Hello.InPopup で知らせる。
// ペインは、印があっても下のペインのまま知らせる（同じ server に繋ぎ、-remote が閉じるポップアップを決めるため）。
//
// req: FR-354
func TestClientHelloInPopup(t *testing.T) {
	env := map[string]string{"TMUX": "/tmp/t/default,1,0", "TMUX_PANE": "%3"}
	getenv := func(name string) string { return env[name] }
	if h := clientHello(getenv, nil, false, 80, 24); h.InPopup || h.Pane != "%3" {
		t.Errorf("印なし: InPopup = %v, Pane = %q; want false, %%3", h.InPopup, h.Pane)
	}
	env[mux.EnvInPopup] = "1"
	if h := clientHello(getenv, nil, false, 80, 24); !h.InPopup || h.Pane != "%3" {
		t.Errorf("印あり: InPopup = %v, Pane = %q; want true, %%3", h.InPopup, h.Pane)
	}
}

// ポップアップの中の client（印 mux.EnvInPopup を持つ）が server を起動しても、server の環境には印を残さない。
// server の環境は、拡張機能とほかの client の外部のコマンドへ引き継がれるためである（PR #514 のレビューの推奨 3）。
// VI_IMITATION_SOCKET と前の起動の結果のパイプの番号も外し、起動の結果のパイプを 3 番として足す。
//
// req: FR-354
func TestServerEnvDropsPopupMark(t *testing.T) {
	environ := []string{"PATH=/bin", "TMUX_PANE=%3", mux.EnvInPopup + "=1", envSocket + "=/run/s", envServerStatusFD + "=7"}
	got := serverEnv(environ)
	want := []string{"PATH=/bin", "TMUX_PANE=%3", envServerStatusFD + "=3"}
	if !slices.Equal(got, want) {
		t.Errorf("serverEnv = %q, want %q", got, want)
	}
}
