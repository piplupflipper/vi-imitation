// Package testenv は、テストのプロセスと、テストから起動する本体と server を、テストを流した利用者の置き場から切り離す（#761）。
// テストからだけ使う。
//
// 本体は、状態のファイル（コマンドラインと検索の入力の履歴、カーソルの位置、アンドゥの履歴）を $XDG_STATE_HOME に書き、
// 設定を $XDG_CONFIG_HOME から、拡張機能を $XDG_DATA_HOME から読む。差し替えないと、テストのコマンドが利用者の state.json に残る。
// 起動するテストごとに環境変数を足すと足し忘れるので、テストのパッケージの TestMain で、m.Run の代わりに Run を呼ぶ。
// 子のプロセスは、テストのプロセスの環境を引き継ぐ。
//
// 本体か server を動かせるパッケージが Run を呼んでいることは、このパッケージのテストが確かめる。
package testenv

import (
	"cmp"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

// xdgHomes は、差し替える環境変数と、変数が無いときに使われる $HOME の下の場所である。
//
// XDG_CACHE_HOME は替えない。本体は使わず、テストの中の go build のキャッシュ（GOCACHE）が空になって遅くなるためである。
// HOME も同じ理由（GOCACHE と GOPATH の既定）で替えない。
var xdgHomes = []struct{ name, sub string }{
	{"XDG_CONFIG_HOME", ".config"},
	{"XDG_DATA_HOME", filepath.Join(".local", "share")},
	{"XDG_STATE_HOME", filepath.Join(".local", "state")},
}

// toolDirs は、xdgHomes から場所を決める道具の環境変数である。差し替える前の場所に固定する。
// 固定しないと、go env -w の設定（GOPROXY など）が効かず、mise の shim（go、rg など）が、道具が無いとみて入れ直すか失敗する。
var toolDirs = []struct{ name, xdg, sub string }{
	{"GOENV", "XDG_CONFIG_HOME", filepath.Join("go", "env")},
	{"MISE_CONFIG_DIR", "XDG_CONFIG_HOME", "mise"},
	{"MISE_DATA_DIR", "XDG_DATA_HOME", "mise"},
	{"MISE_STATE_DIR", "XDG_STATE_HOME", "mise"},
}

// stateHome は、Run が差し替えた XDG_STATE_HOME である。
var stateHome string

// StateHome は、Run が差し替えた XDG_STATE_HOME を返す。Run の中でなければ空を返す。
func StateHome() string { return stateHome }

// Run は、XDG_CONFIG_HOME、XDG_DATA_HOME、XDG_STATE_HOME を空の一時ディレクトリに向けてから m.Run を呼び、その終了コードを返す。
// 一時ディレクトリは、返る前に消す。差し替えられなければ、テストを流さずに 1 を返す。
//
// TestMain で os.Exit(testenv.Run(m)) の形で呼ぶ。テストの実行ファイルを本体や偽の道具として動かす分岐は、その前に置く。
func Run(m *testing.M) int {
	// 引数の誤りは、m.Run の中で見つかると os.Exit で終わり、一時ディレクトリが残るので、作る前に解析する。
	// internal/server のテストでは、本体が、自分の実行ファイル（テストの実行ファイル）を本体の引数で起動する。
	flag.Parse()
	dir, err := os.MkdirTemp("", "vi-imitation-testenv-")
	if err != nil {
		fmt.Fprintln(os.Stderr, "testenv:", err)
		return 1
	}
	defer os.RemoveAll(dir) //nolint:errcheck // テストの一時ディレクトリの後始末
	if err := isolate(dir); err != nil {
		fmt.Fprintln(os.Stderr, "testenv:", err)
		return 1
	}
	return m.Run()
}

// isolate は、toolDirs を今の場所に固定してから、xdgHomes を dir の下へ向ける。
func isolate(dir string) error {
	home := os.Getenv("HOME")
	old := map[string]string{}
	for _, x := range xdgHomes {
		// 相対パスは無効とみなす（XDG Base Directory の決まり）。
		if v := os.Getenv(x.name); filepath.IsAbs(v) {
			old[x.name] = v
		} else if home != "" {
			old[x.name] = filepath.Join(home, x.sub)
		}
	}
	var errs []error
	for _, d := range toolDirs {
		if base := old[d.xdg]; base != "" {
			errs = append(errs, os.Setenv(d.name, cmp.Or(os.Getenv(d.name), filepath.Join(base, d.sub))))
		}
	}
	for _, x := range xdgHomes {
		p := filepath.Join(dir, filepath.Base(x.sub))
		errs = append(errs, os.Mkdir(p, 0o700), os.Setenv(x.name, p))
		if x.name == "XDG_STATE_HOME" {
			stateHome = p
		}
	}
	return errors.Join(errs...)
}
