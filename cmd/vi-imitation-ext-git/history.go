package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
)

// ファイルの更新履歴を読む処理（FR-442）。表示（historypicker.go）と分けて置き、そのコミットが入れた変更の見比べなど、
// 履歴を使う他の機能からも使えるようにする。

// fileHistory は、1 つのファイルを変えたコミットの一覧である。
type fileHistory struct {
	// Root は、作業ツリーの根の絶対パスである（worktree ではその worktree の根）。
	Root string
	// Name は、今のファイルの、作業ツリーの根からの相対パスである。
	Name string
	// Commits は、そのファイルを変えたコミットを、新しい順に並べたものである。
	Commits []historyCommit
}

// historyCommit は、ファイルを変えたコミット 1 つである。
type historyCommit struct {
	// Hash は、コミットの名前（40 桁か 64 桁の 16 進数）である。
	Hash string
	// Short は、短いハッシュ（git の %h）である。
	Short string
	// Date は、作者の日付（git の %as。作者の時間帯の YYYY-MM-DD）である。
	Date string
	// Author は、作者の名前である。git が出したバイトのままで、UTF-8 として正しいとは限らない。
	Author string
	// Subject は、コミットメッセージの件名（git の %s）である。Author と同じく、バイトのままである。
	Subject string
	// Path は、そのコミットの時点のファイルの、作業ツリーの根からの相対パスである。名前を変える前のコミットでは、今のパスと違う。
	Path string
	// Deleted は、そのコミットがファイルを消したこと（その時点の版が無いこと）を表す。
	Deleted bool
}

// historyRecordSep は、git log の --format の、コミットの始まりの印（ASCII の RS）である。
const historyRecordSep = "\x1e"

// historyFormat は、git log の --format である。印の後に、名前、短い名前、日付、作者、件名を NUL で区切って並べる。
const historyFormat = "--format=" + "%x1e%H%x00%h%x00%as%x00%an%x00%s"

// readFileHistory は、絶対パス path のファイルを変えたコミットを、名前を変える前まで辿って（git log --follow）、新しい順に読む。
// 誤りの文言は、画面のメッセージの行に出せる日本語である。履歴が無い（追跡していない、まだコミットしていない）ファイルは、
// 誤りでなく Commits が空の結果を返す。
//
// 一覧に入るコミットは git log --follow の出方に従い、git のバージョンで変わりうる。--follow は今の名前から、名前の変更を見つけるたびに
// 元の名前へ移る 1 本の名前の列を辿るので、git によっては次のコミットが入らない（仕様として選んだのではなく、--follow の限界である）。
//
//   - マージコミット。衝突を手で解いたマージで足した変更も入らない（git blame はそのマージコミットを出す）。git 2.43.0 で確かめ、
//     2026-12-17 の CI の git 2.56.1 でも TestReadFileHistory が通った
//   - 名前の変更が片方の枝にあるマージで、もう片方の枝で元の名前のまま変えたコミット（git blame はそのコミットを出す。PR #709 のレビューの必須 1）。
//     git 2.43.0 では入らず、CI の git 2.56.1 では元の名前のパスと一緒に入った（TestReadFileHistoryRenameOnBranch）
//
// 名前の変更が無い履歴では、マージした両側の枝のコミットが入る。
// ファイルを消して足し直した履歴は、足し直したコミット、消したコミット、その前の履歴の順に続けて出る（git 2.43.0 で確かめた）。
//
// req: FR-442
func readFileHistory(ctx context.Context, path string) (fileHistory, error) {
	if err := lookGit(); err != nil {
		return fileHistory{}, err
	}
	// シンボリックリンクは、リンクの先のファイルの履歴を読む（readHead と同じ）。
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		path = resolved
	}
	dir, base := filepath.Dir(path), filepath.Base(path)
	// .git の中と bare のリポジトリでは --show-toplevel が失敗する（2026-12-17 に git 2.43.0 で確かめた）。
	out, err := git(ctx, dir, "rev-parse", "--is-inside-work-tree", "--show-toplevel", "--show-prefix")
	if errors.Is(err, errGitTimeout) {
		return fileHistory{}, fmt.Errorf("git rev-parse が %s 以内に終わらないので、%s の履歴を読めません", timeoutText(), path)
	}
	if err != nil {
		return fileHistory{}, fmt.Errorf("%s は git の作業ツリーの中のファイルではありません（%w）", path, err)
	}
	// 出力は 1 行に 1 つで、行の区切りの改行だけを除く。パスの前後の空白（名前が空白で始まるディレクトリ）は、パスの一部なので残す
	// （TrimSpace で削ると、無いパスで git log を打って履歴が空になった。PR #709 のレビューの推奨 4）。
	lines := strings.Split(string(out), "\n")
	if len(lines) < 3 || lines[0] != "true" {
		return fileHistory{}, fmt.Errorf("%s は git の作業ツリーの中のファイルではありません", path)
	}
	h := fileHistory{Root: lines[1], Name: lines[2] + base}
	if _, herr := revParse(ctx, h.Root, "HEAD"); herr != nil {
		return fileHistory{}, fmt.Errorf("まだコミットの無いリポジトリなので、%s の履歴はありません", h.Name)
	}
	// --literal-pathspecs は、パスの * や : を pathspec の記法として読まないためである。
	// --no-relative、--no-color、--no-show-signature は、利用者の git の設定（diff.relative、color.ui、log.showSignature）で
	// 出力の形が変わらないためである。名前の変更は --follow が見つける（diff.renames を false にしても辿る。2026-12-17 に確かめた）。
	// --encoding=UTF-8 は、利用者の i18n.logOutputEncoding（SHIFT_JIS など）で作者と件名が別の符号化で出ないためである
	// （PR #709 のレビューの推奨 3）。
	raw, err := git(ctx, h.Root, "--literal-pathspecs", "log", "--follow", "--name-status", "-z",
		"--no-relative", "--no-color", "--no-show-signature", "--encoding=UTF-8", historyFormat, "HEAD", "--", h.Name)
	if errors.Is(err, errGitTimeout) {
		return fileHistory{}, fmt.Errorf("git log が %s 以内に終わらないので、%s の履歴を読めません", timeoutText(), h.Name)
	}
	if err != nil {
		return fileHistory{}, fmt.Errorf("%s の履歴を読めません（%w）", h.Name, err)
	}
	h.Commits, err = parseHistory(raw, h.Name)
	if err != nil {
		return fileHistory{}, fmt.Errorf("%s の履歴を読めません（%w）", h.Name, err)
	}
	return h, nil
}

// parseHistory は、historyFormat の git log --follow --name-status -z の出力を読む。
// 1 つのコミットは、印で始まる名前、短い名前、日付、作者、件名の 5 つと、改行で始まる変更の状態、パス（名前の変更とコピーでは元と先の 2 つ）を、
// どれも NUL で区切って並べたものである（2026-12-17 に git 2.43.0 の出力で確かめた）。
// 変更の状態の無いコミット（--follow では出ない見込みだが、念のため）は、一つ新しいコミットの変更の元の側のパス（最初のコミットなら name）にする。
func parseHistory(raw []byte, name string) ([]historyCommit, error) {
	fields := bytes.Split(bytes.TrimSuffix(raw, []byte{0}), []byte{0})
	var out []historyCommit
	path := name
	for i := 0; i < len(fields); {
		head := string(fields[i])
		if head == "" {
			i++
			continue
		}
		hash, ok := strings.CutPrefix(head, historyRecordSep)
		if !ok || !isHexName(hash) || i+5 > len(fields) {
			return nil, fmt.Errorf("git log の出力を読めない: %q", head)
		}
		c := historyCommit{Hash: hash, Short: string(fields[i+1]), Date: string(fields[i+2]), Author: string(fields[i+3]), Subject: string(fields[i+4]), Path: path}
		i += 5
		if i < len(fields) && bytes.HasPrefix(fields[i], []byte("\n")) {
			status := strings.TrimSpace(string(fields[i]))
			i++
			if status == "" {
				return nil, fmt.Errorf("git log の変更の状態が空: %s", hash)
			}
			need := 1
			if status[0] == 'R' || status[0] == 'C' {
				need = 2
			}
			if i+need > len(fields) {
				return nil, fmt.Errorf("git log のパスが足りない: %s %q", hash, status)
			}
			// 名前の変更とコピーは、先のパスがそのコミットの時点のパスで、元のパスが一つ前のコミットの時点のパスである。
			c.Path = string(fields[i+need-1])
			c.Deleted = status[0] == 'D'
			path = string(fields[i])
			i += need
		}
		out = append(out, c)
	}
	return out, nil
}
