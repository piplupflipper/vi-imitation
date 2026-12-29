//go:build linux

package main

import (
	"encoding/json"
	"maps"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/piplupflipper/vi-imitation/ext"
)

// run は、本体の役として debug/run を送り、結果を返す（本体が、ほかの拡張機能の debug/start を中継したときと同じ）。
func (h *host) run(configuration string) ext.DebugStartResult {
	h.t.Helper()
	var res ext.DebugStartResult
	p := ext.DebugStartParams{FileType: "go", Configuration: json.RawMessage(configuration)}
	if err := h.conn.Call(h.ctx(), ext.MethodDebugRun, p, &res); err != nil {
		h.t.Fatalf("debug/run: %v", err)
	}
	return res
}

// mustRun は、run の結果の OK が true であることを確かめる。
func (h *host) mustRun(configuration string) {
	h.t.Helper()
	if res := h.run(configuration); !res.OK || res.Reason != "" {
		h.t.Fatalf("debug/run = %+v, want ok", res)
	}
}

// refused は、debug/run が断られ、理由が want を含み、構成の中の値（secretValue）を含まないことを確かめる。
func (h *host) refused(what, configuration, want string) {
	h.t.Helper()
	res := h.run(configuration)
	if res.OK || !strings.Contains(res.Reason, want) {
		h.t.Errorf("%s: debug/run = %+v, want ok false with %q", what, res, want)
	}
	if strings.Contains(res.Reason, secretValue) {
		h.t.Errorf("%s: the reason contains a value of the configuration: %q", what, res.Reason)
	}
}

// runHost は、テスト用のアダプター fake（別名 fake-alias）と、起動の方法に問題のあるアダプターを設定に持ち、
// 2 行目（0 から数える）にブレークポイントを置いた本体の役を返す。
func runHost(t *testing.T) *host {
	t.Helper()
	fake := fakeDef(transportStdio)
	fake["aliases"] = []string{"fake-alias"}
	h := newHost(t, mustJSON(t, map[string]any{
		"adapters": map[string]any{
			"fake":    fake,
			"cursor":  map[string]any{"command": fakeAdapter, "cwd": "${fileDirname}"},
			"missing": map[string]any{"command": filepath.Join(t.TempDir(), "no-such-adapter")},
		},
		"configurations": map[string]any{"go": []any{
			map[string]any{"name": "one", "type": "fake", "request": "launch"},
			map[string]any{"name": "two", "type": "fake", "request": "launch"},
		}},
	}))
	h.openFT(srcPath, "go")
	h.mustExec(cmdToggleBreakpoint, 2)
	h.waitSigns(bp2)
	return h
}

// TestDebugRun は、debug/run で渡した構成で、一覧を出さずにデバッグを始めてブレークポイントで止まり、構成の値を書いてあるとおりに
// （${…} を展開せず、大きな整数を丸めずに）アダプターへ送ることと、続く debug.restart と debug.runLast が同じ構成で始めることを確かめる。
//
// req: FR-529
func TestDebugRun(t *testing.T) {
	h := runHost(t)
	want := map[string]any{
		"name": "渡した構成", "type": "fake-alias", "request": "launch", "module": "pytest", "justMyCode": true,
		"args": []any{"${file}::test_a", "${port}", "${input:x}", "${env:HOME}", "$${y}", "${閉じていない"},
		"env":  map[string]any{"TOKEN": secretValue, "REF": "${workspaceFolder}"},
	}
	sent := maps.Clone(want)
	big := json.Number("9007199254740993")
	sent["big"] = big
	// アダプターへ送らない項目は、設定の構成と同じく除く。
	sent["presentation"] = map[string]any{"group": "g"}
	launched := func(what string) {
		t.Helper()
		got := h.waitArgs("launch")
		// _pid は、テスト用のアダプターが足す。big は、テスト用のアダプターが float64 で読んで出すので、送る前の値で比べる。
		delete(got, "_pid")
		delete(got, "big")
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s: launch args = %v, want %v", what, got, want)
		}
		if ss := h.sessionsNow(); len(ss) != 1 || ss[0].spec.config["big"] != big {
			t.Errorf("%s: the big integer was changed (sessions = %d)", what, len(ss))
		}
		h.waitSigns(bp2, exec2)
	}
	h.mustRun(mustJSON(t, sent))
	launched("debug/run")

	h.drainOpens()
	h.mustExec(ext.OpDebugRestart, 0)
	launched("debug.restart")
	h.stopAndWait()
	h.mustExec(ext.OpDebugRunLast, 0)
	launched("debug.runLast")
	h.stopAndWait()
	for len(h.panes) > 0 {
		if p := <-h.panes; p.params.Component.Kind == ext.ViewList {
			t.Errorf("a list of configurations was opened: %q", p.labels())
		}
	}
}

// TestDebugRunRefused は、始められない debug/run が、何も始めずに、構成の中の値を含まない理由を返すことを確かめる。
//
// req: FR-529
func TestDebugRunRefused(t *testing.T) {
	h := runHost(t)
	with := func(extra map[string]any) string {
		c := map[string]any{"name": "n", "type": "fake", "request": "launch", "env": map[string]any{"TOKEN": secretValue}}
		maps.Copy(c, extra)
		return mustJSON(t, c)
	}
	for _, c := range []struct{ what, configuration, want string }{
		{"オブジェクトでない", `["` + secretValue + `"]`, "オブジェクトでない"},
		{"null", `null`, "オブジェクトでない"},
		{"name が無い", with(map[string]any{"name": ""}), "name"},
		{"type が文字列でない", with(map[string]any{"type": 1}), "type"},
		{"request が違う", with(map[string]any{"request": secretValue}), "request"},
		{"アダプターが無い", with(map[string]any{"type": secretValue}), "アダプターが設定の adapters に無い"},
		{"resolveCommand", with(map[string]any{"resolveCommand": map[string]any{"command": []string{secretValue}}}), "resolveCommand"},
		{"envFile", with(map[string]any{"envFile": secretValue}), "envFile"},
		{"preLaunchTask", with(map[string]any{"preLaunchTask": secretValue}), "preLaunchTask"},
		{"カーソルのファイルの変数", with(map[string]any{"type": "cursor"}), "${fileDirname}"},
	} {
		h.refused(c.what, c.configuration, c.want)
	}
	h.d.mu.Lock()
	preparing := h.d.preparing != nil
	h.d.mu.Unlock()
	if preparing || len(h.sessionsNow()) != 0 {
		t.Fatalf("a refused request started debugging: preparing = %v, sessions = %d", preparing, len(h.sessionsNow()))
	}

	// 構成を選んでいる途中。
	h.mustExec(cmdStart, 0)
	p := h.waitPane()
	h.refused("準備の途中", with(nil), "準備の途中")
	h.selectItem(p.id, p.params.Component.Items[0].ID)
	h.waitSigns(bp2, exec2)
	// デバッグ中。動いているデバッグは変えない。
	before := h.sessionsNow()
	h.refused("デバッグ中", with(nil), "既に始まっている")
	if after := h.sessionsNow(); !slices.Equal(before, after) {
		t.Errorf("sessions changed: %v, want %v", after, before)
	}
	h.stopAndWait()
}

// TestDebugRunFailureAfterAccept は、受け付けた後にアダプターを起動できなければ、debug/run の結果でなくメッセージで知らせることを確かめる。
//
// req: FR-529
func TestDebugRunFailureAfterAccept(t *testing.T) {
	h := runHost(t)
	h.mustRun(`{"name": "n", "type": "missing", "request": "launch"}`)
	if m := h.waitMessage("起動できない"); m.Level != ext.MessageError {
		t.Errorf("message = %+v, want an error", m)
	}
}

// TestDebugRunWhileEnding は、前のデバッグの後始末を待っている間の debug/run が、後始末の後に渡した構成で始めることと、
// 待っている間の 2 つ目の debug/run を断ることを確かめる。
//
// req: FR-529
func TestDebugRunWhileEnding(t *testing.T) {
	h, old := endingHost(t, false)
	h.drainOpens()
	h.mustRun(`{"name": "next", "type": "fake", "request": "launch", "marker": "${kept}"}`)
	h.waitAfterEnd()
	h.refused("後始末を待つ間", `{"name": "third", "type": "fake", "request": "launch"}`, "後始末を待っている")
	h.waitOpen()
	ss := h.sessionsNow()
	if len(ss) != 1 || ss[0] == old || ss[0].spec.name != "next" || ss[0].spec.config["marker"] != "${kept}" {
		t.Fatalf("sessions after the cleanup = %d; want one session of the passed configuration", len(ss))
	}
	h.stopAndWait()
}
