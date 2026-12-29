package main

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/ext/expand"
)

// この節は、ほかの拡張機能が渡した構成でデバッグを始める処理である（本体が中継する debug/run。ext.MethodDebugStart の doc。
// 基本設計 6.4 の「ほかの拡張機能から始めるデバッグ」。FR-532）。

// refusedRunKeys は、debug/run の構成に書かれていたら断る項目である。
// resolveCommand と envFile は、debug/start の取り決めで扱わない。ignorableKeys は、設定の構成なら無視して続けるかを利用者に聞くが、
// 渡した拡張機能が構成から除けばよいので、聞かずに断る。
var refusedRunKeys = append([]string{"resolveCommand", "envFile"}, ignorableKeys...)

// cursorVars は、カーソルのあるファイルから決める変数の名前である（resolver）。debug/run はどのバッファにも結び付かないので決められない。
// resolver の表と食い違うと、TestCursorVars が失敗する。
var cursorVars = []string{
	"file", "fileBasename", "fileBasenameNoExtension", "fileExtname", "fileDirname", "fileDirnameBasename", "fileWorkspaceFolder",
	"relativeFile", "relativeFileDirname", "lineNumber", "columnNumber",
}

// runConfiguration は、本体が中継した debug/run（ほかの拡張機能の debug/start）で渡された構成で、デバッグを始める。
//
// 始められるかだけをここで確かめ、値の決定とアダプターの起動は、debug.continue と同じ処理（beginPrepareLocked）が別の goroutine で行う。
// 受け付けた後の失敗は、その処理が message/show で知らせる。
//
//   - 構成の値は書いてあるとおりに使い、文字列の中の ${…} を展開しない（candidate の literal）
//   - アダプターは、構成の type で設定の adapters（aliases を含む）から選ぶ。1 組の設定（legacySettings）のアダプターは選ばない。
//     アダプターの起動の方法の変数は、設定の値なので展開する。カーソルのあるファイルから決める変数（cursorVars）があれば断る
//   - すべてのセッションが終わりかけなら、後始末の後に始める（startAfterCleanup と同じ）。既に次のデバッグが待っていれば断る。
//     debug.continue と違い、待っているのは別の構成なので、受け付けたことにしない
//
// 断る理由には、構成の名前と項目の名前だけを入れ、構成の中の値を入れない（resolveCandidate と同じ。#730）。
//
// req: FR-532
func (d *debugger) runConfiguration(_ context.Context, p *ext.DebugStartParams) ext.DebugStartResult {
	refuse := func(reason string) ext.DebugStartResult { return ext.DebugStartResult{OK: false, Reason: reason} }
	if err := p.Check(); err != nil {
		return refuse(err.Error())
	}
	v, err := decodeJSON(p.Configuration)
	cfg, isObject := v.(map[string]any)
	if err != nil || !isObject {
		return refuse("configuration が JSON のオブジェクトでない")
	}
	name, _ := cfg["name"].(string)
	var bad []string
	for _, k := range refusedRunKeys {
		if _, ok := cfg[k]; ok {
			bad = append(bad, k)
		}
	}
	if len(bad) > 0 {
		return refuse(fmt.Sprintf("構成 %s の %s は、拡張機能が渡す構成では扱えない", name, strings.Join(bad, "、")))
	}
	cand := candidate{name: name, config: cfg, literal: true}

	d.mu.Lock()
	defer d.mu.Unlock()
	a, err := d.settings.lookupAdapter(cand)
	if err != nil {
		return refuse(err.Error())
	}
	vars, err := expand.Vars(a.launch)
	if err != nil {
		return refuse(fmt.Sprintf("構成 %s の type のアダプターの起動の方法を読めない: %v", name, err))
	}
	vars = slices.DeleteFunc(vars, func(x expand.Var) bool { return !slices.Contains(cursorVars, x.Name) })
	if len(vars) > 0 {
		return refuse(fmt.Sprintf("構成 %s の type のアダプターの起動の方法にある %s は、カーソルのあるファイルから決めるので、拡張機能が渡す構成では扱えない",
			name, varList(vars)))
	}
	switch {
	case d.restartPending:
		return refuse("デバッグを始め直している途中")
	case d.preparing != nil:
		return refuse("デバッグを始める準備の途中（やめるときは debug.terminate）")
	case d.afterEnd != nil:
		return refuse("前のデバッグの後始末を待っている（やめるときは debug.terminate）")
	case len(d.sessions) > 0 && !d.allEndingLocked():
		return refuse("デバッグは既に始まっている")
	}
	d.beginPrepareLocked(func(ctx context.Context) (*runSpec, error) {
		return d.resolveCandidate(ctx, invocation{line: 1, column: 1}, d.workDir(ctx), cand)
	})
	return ext.DebugStartResult{OK: true}
}
