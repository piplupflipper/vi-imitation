package main

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// 1 行の blame を読む処理（FR-441）。表示（blamepopup.go）と分けて置き、行末の blame など、blame の結果を使う他の機能からも使えるようにする。

// lineBlame は、1 行を最後に変えたコミットの、git blame --porcelain の情報である。
type lineBlame struct {
	// Dir は、git を実行したディレクトリ（ファイルのディレクトリ。シンボリックリンクは解いたもの）である。
	// 同じリポジトリでコミットを読む（readCommit）ときに使う。
	Dir string
	// Commit は、コミットの名前（40 桁の 16 進数）である。まだコミットしていない行は、0 だけの名前である。
	Commit string
	// Author は、作者の名前である。git が出したバイトのままで、UTF-8 として正しいとは限らない。
	Author string
	// AuthorMail は、作者のメールアドレス（<> で囲んだもの）である。
	AuthorMail string
	// AuthorTime は、作者の日時である。時間帯は作者の時間帯（author-tz）である。
	AuthorTime time.Time
	// Summary は、コミットメッセージの 1 行目である。
	Summary string
	// Filename は、そのコミットでのファイルのパス（リポジトリの根から）である。名前を変えたファイルでは、今のパスと違う。
	Filename string
}

// Uncommitted は、行がまだコミットしていない（作業ツリーか索引にしか無い）ことを返す。
func (l lineBlame) Uncommitted() bool {
	return l.Commit != "" && strings.Trim(l.Commit, "0") == ""
}

// blameLine は、絶対パス path のファイルの中身を contents として、0 始まりの line 行目を最後に変えたコミットを git blame で調べる。
//
// contents は、ファイルへ書き出したときの全文（バッファの全文に、末尾の改行が付くなら "\n" を足したもの）で、
// git blame --contents - の標準入力に渡す。保存していない変更があっても、line は contents の行の番号である。
//
// 最後の行は、git がファイルの末尾の改行の有無も行の中身として比べるので、改行の有無だけが HEAD と違うと「まだコミットしていない行」になる
// （2026-12-17 に git 2.43.0 で確かめた。HEAD が "a\nb" のファイルに "a\nb\n" を渡すと、2 行目が 0 だけのコミットになる）。
// 本体は fixendofline が真なら、改行の無いファイルでも書き出すときに改行を足すので、編集していないファイルでもこの違いが出る（PR #708 のレビューの必須 1）。
// 行の blame は行の中身について出すものなので、最後の行がまだコミットしていない行になったときに限り、末尾の改行の有無を逆にした中身で
// もう一度 blame し、コミットの行になればそれを返す。最後の行の文字を変えたか、最後に行を足したなら、2 回目もまだコミットしていない行になる。
// 最後でない行では、2 回目を実行しない。
//
// 誤りの文言は、画面のメッセージの行に出せる日本語である。
//
// req: FR-441
func blameLine(ctx context.Context, path, contents string, line int) (lineBlame, error) {
	if err := lookGit(); err != nil {
		return lineBlame{}, err
	}
	if line < 0 || line >= countLines(contents) {
		return lineBlame{}, fmt.Errorf("%s の %d 行目は、ファイルの行ではないので blame できません", filepath.Base(path), line+1)
	}
	// シンボリックリンクは、リンクの先のファイルを blame する（readHead と同じ）。
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		path = resolved
	}
	dir, base := filepath.Dir(path), filepath.Base(path)
	// .git の中と bare のリポジトリでは、--is-inside-work-tree が false になる（git rev-parse は成功する）。
	out, err := git(ctx, dir, "rev-parse", "--is-inside-work-tree", "--show-prefix")
	if err != nil {
		return lineBlame{}, fmt.Errorf("%s は git の作業ツリーの中のファイルではありません（%w）", path, err)
	}
	inside, prefix, _ := strings.Cut(string(out), "\n")
	if strings.TrimSpace(inside) != "true" {
		return lineBlame{}, fmt.Errorf("%s は git の作業ツリーの中のファイルではありません（.git の中か、bare のリポジトリです）", path)
	}
	name := strings.TrimSpace(prefix) + base
	b, err := runBlame(ctx, dir, base, contents, line)
	if err != nil {
		return lineBlame{}, blameError(ctx, dir, base, name, err)
	}
	if b.Uncommitted() && line == countLines(contents)-1 {
		toggled := toggleFinalNewline(contents)
		if countLines(toggled) == countLines(contents) {
			if again, err := runBlame(ctx, dir, base, toggled, line); err == nil && !again.Uncommitted() {
				b = again
			}
		}
	}
	b.Dir = dir
	return b, nil
}

// runBlame は、dir で git blame --contents - を実行し、base の中身を contents とした 0 始まりの line 行目の結果を読む。
// テストが、実行の回数を数えるために差し替える。
var runBlame = func(ctx context.Context, dir, base, contents string, line int) (lineBlame, error) {
	n := strconv.Itoa(line + 1)
	out, err := gitInput(ctx, dir, strings.NewReader(contents), "blame", "--porcelain", "-L", n+","+n, "--contents", "-", "--", base)
	if err != nil {
		return lineBlame{}, err
	}
	b, err := parseBlamePorcelain(out)
	if err != nil {
		return lineBlame{}, fmt.Errorf("blame の出力を読めません: %w", err)
	}
	return b, nil
}

// toggleFinalNewline は、contents の末尾の改行を、あれば 1 つ除き、無ければ足したものを返す。
func toggleFinalNewline(contents string) string {
	if s, ok := strings.CutSuffix(contents, "\n"); ok {
		return s
	}
	return contents + "\n"
}

// countLines は、ファイルの全文 contents の行の数（git blame が数える行の数）を返す。末尾の改行の後は行に数えない。
func countLines(contents string) int {
	n := strings.Count(contents, "\n")
	if contents != "" && !strings.HasSuffix(contents, "\n") {
		n++
	}
	return n
}

// blameError は、git blame が失敗した理由を、利用者に分かる文言にする。
// 追跡していないファイルと、コミットの無いリポジトリでは、git の文言（no such path 'x' in HEAD など）の代わりにそのことを出す。
// git が期限（gitTimeout）を過ぎたら、git の文言（signal: killed）の代わりにそのことを出す（PR #708 のレビューの推奨 1）。
func blameError(ctx context.Context, dir, base, name string, err error) error {
	if errors.Is(err, errGitTimeout) {
		return fmt.Errorf("git blame が %s 以内に終わらないので、%s を blame できません", timeoutText(), name)
	}
	if _, e := git(ctx, dir, "ls-files", "--error-unmatch", "--", base); e != nil {
		return fmt.Errorf("%s は git が追跡していないファイルなので、blame できません", name)
	}
	if _, e := git(ctx, dir, "rev-parse", "--verify", "--quiet", "HEAD^{commit}"); e != nil {
		return fmt.Errorf("まだコミットの無いリポジトリなので、%s を blame できません", name)
	}
	return fmt.Errorf("%s の blame を得られません（%w）", name, err)
}

// parseBlamePorcelain は、git blame --porcelain の 1 行分の出力を読む。
// 最初の行は「<コミット> <元の行> <今の行> <行の数>」、続く行は「<キー> <値>」で、タブで始まる行（行の中身）で終わる（git-blame(1) の
// THE PORCELAIN FORMAT）。知らないキー（boundary、previous、committer など）は読み飛ばす。
func parseBlamePorcelain(out []byte) (lineBlame, error) {
	sc := bufio.NewScanner(bytes.NewReader(out))
	sc.Buffer(make([]byte, 0, 64*1024), len(out)+1)
	if !sc.Scan() {
		return lineBlame{}, errors.New("出力が空です")
	}
	commit, _, _ := strings.Cut(sc.Text(), " ")
	if !isHexName(commit) {
		return lineBlame{}, fmt.Errorf("コミットの名前ではありません: %q", commit)
	}
	b := lineBlame{Commit: commit}
	var unix int64
	var tz string
	for sc.Scan() {
		l := sc.Text()
		if strings.HasPrefix(l, "\t") {
			break
		}
		key, value, _ := strings.Cut(l, " ")
		switch key {
		case "author":
			b.Author = value
		case "author-mail":
			b.AuthorMail = value
		case "author-time":
			unix, _ = strconv.ParseInt(value, 10, 64)
		case "author-tz":
			tz = value
		case "summary":
			b.Summary = value
		case "filename":
			b.Filename = value
		}
	}
	b.AuthorTime = time.Unix(unix, 0).In(zoneOf(tz))
	return b, nil
}

// isHexName は、s が git のオブジェクトの名前（SHA-1 の 40 桁か SHA-256 の 64 桁の 16 進数）かを返す。
func isHexName(s string) bool {
	if len(s) != 40 && len(s) != 64 {
		return false
	}
	for _, c := range s {
		if !strings.ContainsRune("0123456789abcdef", c) {
			return false
		}
	}
	return true
}

// zoneOf は、git の時間帯の書き方（+0900、-0430）を time.Location にする。読めなければ UTC にする。
func zoneOf(tz string) *time.Location {
	if len(tz) != 5 || (tz[0] != '+' && tz[0] != '-') {
		return time.UTC
	}
	h, err1 := strconv.Atoi(tz[1:3])
	m, err2 := strconv.Atoi(tz[3:5])
	if err1 != nil || err2 != nil {
		return time.UTC
	}
	off := (h*60 + m) * 60
	if tz[0] == '-' {
		off = -off
	}
	return time.FixedZone(tz, off)
}

// commitInfo は、コミットの短い名前とメッセージの全文である。
type commitInfo struct {
	// Short は、短いハッシュ（git の %h）である。
	Short string
	// Message は、コミットメッセージの全文（git の %B）から、末尾の空白と改行を除いたものである。UTF-8 として正しいとは限らない。
	Message string
}

// readCommit は、dir のリポジトリのコミット commit の短い名前とメッセージの全文を読む。誤りの文言は画面に出せる日本語である。
func readCommit(ctx context.Context, dir, commit string) (commitInfo, error) {
	// --no-show-signature は、利用者の設定の log.showSignature で署名の検証の結果が混ざらないためである。
	out, err := git(ctx, dir, "show", "-s", "--no-show-signature", "--no-color", "--format=%h%x00%B", commit, "--")
	if errors.Is(err, errGitTimeout) {
		return commitInfo{}, fmt.Errorf("git show が %s 以内に終わらないので、コミット %s を読めません", timeoutText(), commit)
	}
	if err != nil {
		return commitInfo{}, fmt.Errorf("コミット %s を読めません（%w）", commit, err)
	}
	short, msg, ok := strings.Cut(string(out), "\x00")
	if !ok {
		return commitInfo{}, fmt.Errorf("コミット %s を読めません（出力の形が違います）", commit)
	}
	return commitInfo{Short: short, Message: strings.TrimRight(msg, " \t\r\n")}, nil
}
