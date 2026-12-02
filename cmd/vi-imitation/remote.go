package main

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// このファイルは、ポップアップの中の道具から呼ぶエディタ（-remote と -remote-tab。FR-342、FR-343、FR-355）と、起動の引数の +{行番号}（FR-344）である。

// remoteFlag は、-remote のオプションの名前である（FR-342）。
const remoteFlag = "-remote"

// remoteName は、-remote を付けて起動したものとみなす実行ファイルの名前である（FR-343）。
// 配布物（make dist）と make build は、本体の隣にこの名前の symlink を置く。ポップアップの EDITOR などにはこのパスを 1 語で入れる。
const remoteName = "vi-imitation-remote"

// remoteTabFlag は、-remote-tab のオプションの名前である（FR-355）。
// -remote と同じく開いているファイルへ移り、ポップアップの中なら、誰のタブでもないファイルもポップアップの下のエディタのタブに開く。
// 名前は、ファイルを server の Vim の新しいタブに開いて待たない Vim の --remote-tab にならった。
const remoteTabFlag = "-remote-tab"

// remoteTabName は、-remote-tab を付けて起動したものとみなす実行ファイルの名前である（FR-355）。
// 配布物（make dist）と make build は、本体の隣にこの名前の symlink を置く。ポップアップの EDITOR と VISUAL にはこのパスを 1 語で入れる。
const remoteTabName = "vi-imitation-remote-tab"

// remoteArgs は、実行ファイルの名前 argv0 が remoteName なら args の前に -remote を、remoteTabName なら -remote-tab を足して返す。
// どちらでもなければ args を返す。
//
// req: FR-343, FR-355
func remoteArgs(argv0 string, args []string) []string {
	switch filepath.Base(argv0) {
	case remoteName:
		return append([]string{remoteFlag}, args...)
	case remoteTabName:
		return append([]string{remoteTabFlag}, args...)
	}
	return args
}

// afterDashDash は、起動の引数 args（オプションを含むもの）のうち、オプションでない残り nArg 個の直前に -- があったかを返す。
// Go の flag は、オプションの後の最初の -- を読み捨てるので、残りの引数からは -- があったかが分からない。
// オプションの値に -- を書いたとき（-log --）も -- があったと読む（その後をファイルとして読むだけで、+ を行番号として読まない）。
func afterDashDash(args []string, nArg int) bool {
	i := len(args) - nArg - 1
	return i >= 0 && args[i] == "--"
}

// parseStartLine は、起動の引数（オプションを除いたもの）args の先頭の +{行番号}（FR-344）を取り出し、行番号と残りの引数を返す。
// 書いていなければ 0 と args を返す。dashDash（-- の後の引数）なら、+ で始まるものもファイルとして読む（Vim 9.1 の -- と同じ）。
// + だけなら最後の行（Vim 9.1 と同じ）にする。+0 は 1 行目にする。
// +{行番号} の直後の -- は、ファイルの前の区切りとして読み捨てる（lazygit などは +{行番号} -- {ファイル} の形で呼ぶ。
// Go の flag は最初のオプションでない引数で読むのをやめるので、+{行番号} の後の -- は残る）。
// Vim の +/{パターン} と +{Ex コマンド} は扱わず、誤りにする。+ で始まる名前のファイルは、-- の後に書く（Vim 9.1 と同じ）。
//
// req: FR-344
func parseStartLine(args []string, dashDash bool) (int, []string, error) {
	if dashDash || len(args) == 0 || !strings.HasPrefix(args[0], "+") {
		return 0, args, nil
	}
	n := math.MaxInt32
	if args[0] != "+" {
		v, err := strconv.Atoi(args[0][1:])
		if err != nil || v < 0 || !isDigits(args[0][1:]) {
			return 0, nil, fmt.Errorf("%s は使えない（+ の後は行番号だけを書ける。+ で始まる名前のファイルは -- の後に書く: vi-imitation -- %s）", args[0], args[0])
		}
		n = max(v, 1)
	}
	rest := args[1:]
	if len(rest) > 0 && rest[0] == "--" {
		rest = rest[1:]
	}
	return n, rest, nil
}

// isDigits は、s が空でなく 0〜9 だけでできているかを返す。
func isDigits(s string) bool {
	return s != "" && strings.Trim(s, "0123456789") == ""
}

// popupEditor は、:terminal.popup のポップアップの中の EDITOR などに入れる値を返す（FR-343、FR-355）。
// name と flag は、隣に置く実行ファイルの名前と、それが無いときに付けるオプションの組（remoteName と remoteFlag、remoteTabName と remoteTabFlag）である。
// 本体 exe の隣に name の実行ファイル（配布物と make build が置く symlink）があれば、そのパスを 1 語で返す。
// シェルを通さずに値を 1 つの実行ファイルの名前として使う道具（Python の subprocess.call([os.environ["EDITOR"], f]) など）と、
// 引用せずに展開するシェルのスクリプト（$EDITOR "$f"）でも起動できるようにするためである。
// 無ければ（go run、go install）、exe をシェルの語にして flag を付けた値を返す（git と、値を sh -c で読む道具だけが起動できる）。
// パスに空白などシェルの特別な文字があれば、git が読めるように引用で囲む（1 つの実行ファイルとして使う道具では起動できない）。
//
// req: FR-343, FR-355
func popupEditor(exe, name, flag string) string {
	if p := filepath.Join(filepath.Dir(exe), name); isExecutable(p) {
		return shellWord(p)
	}
	return shellWord(exe) + " " + flag
}

// isExecutable は、path が実行できる通常のファイル（symlink ならたどった先）かを返す。
func isExecutable(path string) bool {
	fi, err := os.Stat(path)
	return err == nil && fi.Mode().IsRegular() && fi.Mode().Perm()&0o111 != 0
}

// popupEditorEnv は、:terminal.popup のポップアップの中のコマンドの環境変数に足す "名前=値" の列である（FR-343。editor.Config.PopupEnv）。
// EDITOR と VISUAL を -remote-tab（FR-355）の、GIT_EDITOR を -remote（FR-342）の本体 exe の popupEditor にする。
// GIT_EDITOR を -remote に残すのは、git commit や git rebase -i がエディタの終わりを待つからである。下のエディタで開くとポップアップと一緒に
// git も終わり、コミットが止まる。git は GIT_EDITOR を EDITOR と VISUAL より先に使う（git-var(1)）ので、git のメッセージはポップアップの中で書け、
// git 以外の道具（lazygit の e など）が EDITOR で開くファイルは下のエディタに開く（#325 の 2026-12-02 の裁定）。
//
// req: FR-343, FR-355
func popupEditorEnv(exe string) []string {
	tab, git := popupEditor(exe, remoteTabName, remoteTabFlag), popupEditor(exe, remoteName, remoteFlag)
	return []string{"EDITOR=" + tab, "VISUAL=" + tab, "GIT_EDITOR=" + git}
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
