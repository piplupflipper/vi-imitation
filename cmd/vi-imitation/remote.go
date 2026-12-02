package main

import (
	"fmt"
	"strconv"
	"strings"
)

// このファイルは、ポップアップの中の道具から呼ぶエディタ（-remote。FR-342、FR-343）と、起動の引数の +{行番号}（FR-344）である。

// remoteFlag は、-remote のオプションの名前である（FR-342）。ポップアップの EDITOR などに入れる値（popupEditor）にも使う。
const remoteFlag = "-remote"

// parseStartLine は、起動の引数（オプションを除いたもの）args の先頭の +{行番号}（FR-344）を取り出し、行番号と残りの引数を返す。
// 書いていなければ 0 と args を返す。+{行番号} の直後の -- は、ファイルの前の区切りとして読み捨てる
// （lazygit などは +{行番号} -- {ファイル} の形で呼ぶ。Go の flag は最初のオプションでない引数で読むのをやめるので、-- が残る）。
// Vim の + と +/{パターン} と +{Ex コマンド} は扱わず、誤りにする。+ で始まる名前のファイルは、-- の後に書く（Vim と同じ）。
//
// req: FR-344
func parseStartLine(args []string) (int, []string, error) {
	if len(args) == 0 || !strings.HasPrefix(args[0], "+") {
		return 0, args, nil
	}
	n, err := strconv.Atoi(args[0][1:])
	if err != nil || n < 0 {
		return 0, nil, fmt.Errorf("%s は使えない（+ の後は行番号だけを書ける。+ で始まる名前のファイルは -- の後に書く）", args[0])
	}
	rest := args[1:]
	if len(rest) > 0 && rest[0] == "--" {
		rest = rest[1:]
	}
	return n, rest, nil
}

// popupEditorEnv は、:terminal.popup のポップアップの中のコマンドの環境変数に足す "名前=値" の列である（FR-343。editor.Config.PopupEnv）。
// EDITOR、VISUAL、GIT_EDITOR を、実行ファイル exe を -remote で起動するコマンドの文字列にする。
// git と lazygit は、この値をシェルの語として読む（git は空白を含む値を sh -c で動かす）ので、exe はシェルの引用で囲む。
// 値をシェルを通さずに 1 つの実行ファイルの名前として使う道具では、-remote が付いているので起動できない（基本設計 1.3）。
//
// req: FR-343
func popupEditorEnv(exe string) []string {
	v := shellWord(exe) + " " + remoteFlag
	return []string{"EDITOR=" + v, "VISUAL=" + v, "GIT_EDITOR=" + v}
}

// shellWord は、s を POSIX のシェルで 1 つの語として読まれる形にする。引用の要らない文字だけなら囲まない。
func shellWord(s string) string {
	safe := func(r rune) bool {
		return r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("/._-+:,@%=", r)
	}
	if s != "" && strings.IndexFunc(s, func(r rune) bool { return !safe(r) }) < 0 {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
