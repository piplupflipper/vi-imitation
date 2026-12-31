package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

// waitDelay は、整形ツールを止めた後、整形ツールが起動した孫プロセスが標準出力を持ったままでも Wait を戻すまでの時間（仮）である。
const waitDelay = 500 * time.Millisecond

// maxStderr は、整形ツールの標準エラー出力を取っておくバイト数の上限である。知らせに使うのは 1 行だけである（gist）。
const maxStderr = 64 << 10

// maxGist は、知らせに含める標準エラー出力の要旨の、文字数の上限である。メッセージの行は画面の幅で切れる。
const maxGist = 200

// findUp は、dir から根へ向かって 1 つずつ上のディレクトリへたどり、各ディレクトリの下の rels の相対パスを列の順に match に渡して、
// match が true を返した最初のパスを返す。見つからなければ ok が false である。
// barred が nil でなければ、barred が true を返したディレクトリの中を調べずに、そこで止める（isWorldWritable）。
// stop が nil でなければ、stop が true を返したディレクトリを調べた後で、それより上へはたどらない（isGitRoot で Git の根に止める）。
// dir は無くてもよい（まだ無いディレクトリの新しいファイル）。無いディレクトリでは match が当たらないだけで、上へたどり続ける。
//
// 実行ファイルの探し方（findCommand）が使う。整形ツールの設定ファイル（biome.json、pyproject.toml など）を
// ファイルのディレクトリから上へ探す処理（indent.go）も、rels に候補を優先の順に並べ、
// match に中身の確かめ（pyproject.toml の [tool.ruff] の有無など）を渡して使う。
// 設定ファイルを探す処理は、barred を渡さない。読むのはインデントの値だけで、見つけたファイルを起動しないためと、
// 整形ツールが自分で探す設定ファイルと食い違わないようにするためである（#986）。
func findUp(dir string, rels []string, match func(path string) bool, barred, stop func(dir string) bool) (path string, ok bool) {
	for d := filepath.Clean(dir); ; {
		if barred != nil && barred(d) {
			return "", false
		}
		for _, r := range rels {
			if p := filepath.Join(d, r); match(p) {
				return p, true
			}
		}
		parent := filepath.Dir(d)
		if parent == d || (stop != nil && stop(d)) {
			return "", false
		}
		d = parent
	}
}

// isGitRoot は、dir が Git の作業ツリーの根（.git のディレクトリか、worktree と submodule の .git のファイルがあるディレクトリ）かを返す。
func isGitRoot(dir string) bool {
	_, err := os.Lstat(filepath.Join(dir, ".git"))
	return err == nil
}

// isWorldWritable は、dir が、他の利用者が書けるディレクトリ（パーミッションの 0o002 が立つもの。/tmp など）かを返す。
// シンボリックリンクは、リンクの先を見る。無いディレクトリと、調べられないディレクトリでは false である。
// ext/project の探索が止まる条件と同じである。
func isWorldWritable(dir string) bool {
	fi, err := os.Stat(dir)
	return err == nil && fi.IsDir() && fi.Mode().Perm()&0o002 != 0
}

// existingDir は、dir が在ればそのまま、無ければ在る一番近い上のディレクトリを返す。
// 整形ツールの作業ディレクトリに使う。保存の流れは、親のディレクトリを作る（FR-78）より先に buffer/willSave を送る（基本設計 6.7）ので、
// まだ無いディレクトリの新しいファイルの最初の :w では、ファイルのディレクトリが無い。
func existingDir(dir string) string {
	for d := filepath.Clean(dir); ; {
		if fi, err := os.Stat(d); err == nil && fi.IsDir() {
			return d
		}
		parent := filepath.Dir(d)
		if parent == d {
			return d
		}
		d = parent
	}
}

// isExecutable は、path が実行できる通常のファイル（シンボリックリンクの先を含む）かを返す。
func isExecutable(path string) bool {
	fi, err := os.Stat(path) //nolint:gosec // G703: 利用者の環境（VIRTUAL_ENV）と設定から作った実行ファイルの候補のパスを、読まずに調べるだけ
	return err == nil && fi.Mode().IsRegular() && fi.Mode().Perm()&0o111 != 0
}

// errNotFound は、整形ツールの実行ファイルが見つからないことを表す。
var errNotFound = errors.New("not found")

// stoppedError は、プロジェクトの依存の探索を、他の利用者が書けるディレクトリ dir で止め、VIRTUAL_ENV と PATH でも
// 見つからなかったことを表す。errNotFound を包む。
type stoppedError struct{ dir string }

func (e *stoppedError) Error() string {
	return "not found: stopped at world-writable directory " + e.dir
}

func (e *stoppedError) Unwrap() error { return errNotFound }

// findCommand は、整形ツールの実行ファイルを探して、そのパスを返す（FR-175）。
//
// command が絶対パスか ~/ で始まるパスなら、そのパスを使う。名前なら、次の順に探す。
//
//  1. ファイルのディレクトリ fileDir から上へ、各ディレクトリの下の localBinDirs（node_modules/.bin、.venv/bin）。
//     Git の根（isGitRoot）より上へはたどらない。Git の作業ツリーの外のファイルでは、ファイルシステムの根までたどる。
//     どちらでも、他の利用者が書けるディレクトリ（isWorldWritable）に当たったら、その中を探さずに止め、2 へ進む。
//     他の利用者がそこに置いた実行ファイルを、自分の権限で起動しないためである（#986。ext/project と同じ守り）。
//     /tmp/proj/.venv のように、その下の、そうでないディレクトリの中のものは使う
//  2. 環境変数 VIRTUAL_ENV（有効にした Python の仮想環境。絶対パスのときだけ）の bin
//  3. PATH
//
// プロジェクトの中の依存を、整形ツールの種類を問わず、有効にした仮想環境より先に使う（PR #341 の再レビューの推奨 2）。
// 近いプロジェクトの依存を先に使うのは conform.nvim の util.from_node_modules と同じで、Git の根で止めることと VIRTUAL_ENV を見ることは、
// オーナーの nvim の conform.nvim の command の解き方に合わせた（PR #341 のレビューの推奨 5）。
// fileDir が空（ファイルの無いバッファ）なら 1 を飛ばす。
// 見つからなければ errNotFound を返す。1 を他の利用者が書けるディレクトリで止めていれば、それを包んだ *stoppedError を返す。
//
// req: FR-175
func findCommand(command, fileDir string, localBinDirs []string) (string, error) {
	if rest, ok := strings.CutPrefix(command, "~/"); ok {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", fmt.Errorf("%w: %w", errNotFound, err)
		}
		command = filepath.Join(home, rest)
	}
	if filepath.IsAbs(command) {
		if isExecutable(command) {
			return command, nil
		}
		return "", errNotFound
	}
	notFound := errNotFound
	if fileDir != "" && len(localBinDirs) > 0 {
		rels := make([]string, len(localBinDirs))
		for i, d := range localBinDirs {
			rels[i] = filepath.Join(d, command)
		}
		barred := func(dir string) bool {
			if !isWorldWritable(dir) {
				return false
			}
			notFound = &stoppedError{dir: dir}
			return true
		}
		if p, ok := findUp(fileDir, rels, isExecutable, barred, isGitRoot); ok {
			return p, nil
		}
	}
	if venv := os.Getenv("VIRTUAL_ENV"); filepath.IsAbs(venv) {
		if p := filepath.Join(venv, "bin", command); isExecutable(p) {
			return p, nil
		}
	}
	p, err := exec.LookPath(command)
	if err != nil {
		return "", notFound
	}
	return p, nil
}

// formatError は、整形ツールが失敗したことを表す。Error は、利用者へ知らせる日本語の 1 行である。
type formatError struct{ msg string }

func (e *formatError) Error() string { return e.msg }

func failf(format string, args ...any) error { return &formatError{msg: fmt.Sprintf(format, args...)} }

// notFoundMessage は、findCommand(f.Command, dir, localBinDirs) が誤り err を返したときの、利用者への知らせを作る。
//
// Command がパス（絶対パスか ~/ で始まるパス）なら、調べたのはそのパスだけなので、設定に書いた形のパスだけを出す。
// 名前なら、探した場所を並べる。他の利用者が書けるディレクトリで探索を止めていれば（stoppedError）、止めた場所も出す。
// メッセージの行は画面の幅で切れるので、止めた場所を、探した場所より前に置く（#986）。
func notFoundMessage(f formatterConfig, dir string, localBinDirs []string, err error) error {
	if filepath.IsAbs(f.Command) || strings.HasPrefix(f.Command, "~/") {
		return failf("整形ツール %s が見つからない（%s が無いか、実行できない）", f.Name, f.Command)
	}
	note := ""
	var stopped *stoppedError
	if errors.As(err, &stopped) {
		note = fmt.Sprintf("探索を止めた場所: %s。他の利用者が書けるので、そこと、それより上の依存は探していない。", stopped.dir)
	}
	var where []string
	// ファイルのディレクトリで止めたときは、依存をどこも探していない。
	if dir != "" && (stopped == nil || stopped.dir != dir) {
		where = append(where, localBinDirs...)
	}
	if filepath.IsAbs(os.Getenv("VIRTUAL_ENV")) {
		where = append(where, "$VIRTUAL_ENV/bin")
	}
	where = append(where, "PATH")
	return failf("整形ツール %s が見つからない（%s%s を探した）", f.Name, note, strings.Join(where, "、"))
}

// runFormatter は、整形ツール f に input を標準入力で渡して走らせ、標準出力を返す（FR-175）。
//
// path はバッファのファイルの絶対パスで、Args の {path} を置き換え、そのディレクトリを作業ディレクトリにする（設定ファイルを
// ファイルの近くから探す整形ツールのため）。ディレクトリがまだ無ければ、在る一番近い上のディレクトリにする（existingDir）。
// path が空なら作業ディレクトリは拡張機能のもの（本体の作業ディレクトリ）で、{path} を含む Args の整形ツールは走らせずに失敗にする。
//
// 整形ツールは自分のプロセスグループで起動し（startFormatter）、時間の上限か ctx の取り消しで止めるときは、グループ全体に SIGKILL を送る
// （killFormatter）。node_modules/.bin/biome のように、整形ツールの本体が整形ツールの子プロセス（拡張機能の孫プロセス）になるものも止めるためである
// （PR #341 のレビューの必須 1）。
//
// 失敗は *formatError で返す。見つからない、起動できない、終了コードが 0 でない、時間の上限（cfg.timeout）を超えた、
// 正しくない UTF-8 を出力した、空でない入力に空白だけの出力を返した（conform.nvim と同じく、対象外のファイルで何も出さない整形ツールのため）
// のどれかである。ctx が取り消されたら（本体の $/cancel）、ctx.Err() を返す。
// 整形ツールを起動する前に取り消されたときと、時間の上限を超えたときも、起動した後と同じ誤りを返す（#1184）。
// 整形ツールが見つからないか、引数に要るパスが無いときは、取り消されていても、その失敗を返す。
//
// req: FR-175
func runFormatter(ctx context.Context, cfg *config, f formatterConfig, path, input string) (string, error) {
	dir := ""
	if path != "" {
		dir = filepath.Dir(path)
	}
	exe, err := findCommand(f.Command, dir, cfg.localBinDirs)
	if err != nil {
		return "", notFoundMessage(f, dir, cfg.localBinDirs, err)
	}
	args := make([]string, len(f.Args))
	for i, a := range f.Args {
		if strings.Contains(a, pathPlaceholder) && path == "" {
			return "", failf("整形ツール %s は引数にファイルのパスが要るので、ファイルの無いバッファを整形できない", f.Name)
		}
		args[i] = strings.ReplaceAll(a, pathPlaceholder, path)
	}

	runCtx, cancel := context.WithTimeout(ctx, cfg.timeout)
	defer cancel()
	cmd := exec.CommandContext(runCtx, exe, args...) //nolint:gosec // 利用者が設定に書いた整形ツールを走らせる
	if dir != "" {
		cmd.Dir = existingDir(dir)
	}
	cmd.Stdin = strings.NewReader(input)
	var stdout bytes.Buffer
	stderr := &limitedBuffer{max: maxStderr}
	cmd.Stdout = &stdout
	cmd.Stderr = stderr
	cmd.WaitDelay = waitDelay
	cmd.Cancel = func() error {
		killFormatter(cmd)
		return nil
	}
	timedOut := func() error { return failf("整形ツール %s が %v で終わらなかった", f.Name, cfg.timeout) }
	if err = startFormatter(cmd); err != nil {
		// exec.Cmd の Start は、呼んだ時点で runCtx が終わっていると、起動せずに runCtx の誤りを返す。整形ツールを起動できないのではない。
		switch {
		case ctx.Err() != nil:
			return "", ctx.Err()
		case errors.Is(err, context.DeadlineExceeded):
			return "", timedOut()
		}
		return "", failf("整形ツール %s を起動できない: %v", f.Name, err)
	}
	err = cmd.Wait()
	// 止めたとき（Cancel はグループに送り済み）と、整形ツールが終わっても子プロセスが標準出力を持ったまま残ったとき（ErrWaitDelay）は、
	// 残った子プロセスをグループごと止める。グループに誰も残っていなければ何もしない。
	if runCtx.Err() != nil || errors.Is(err, exec.ErrWaitDelay) {
		killFormatter(cmd)
	}
	switch {
	case ctx.Err() != nil:
		return "", ctx.Err()
	case runCtx.Err() != nil:
		return "", timedOut()
	case err != nil:
		msg := fmt.Sprintf("整形ツール %s が失敗した", f.Name)
		var exit *exec.ExitError
		if errors.As(err, &exit) && exit.ExitCode() >= 0 {
			msg += fmt.Sprintf("（終了コード %d）", exit.ExitCode())
		} else {
			msg += fmt.Sprintf("（%v）", err)
		}
		if g := gist(stderr.String()); g != "" {
			msg += ": " + g
		}
		return "", &formatError{msg: msg}
	}
	out := stdout.String()
	if !utf8.ValidString(out) {
		return "", failf("整形ツール %s が正しくない UTF-8 を出力したので、適用しなかった", f.Name)
	}
	if strings.TrimSpace(out) == "" && strings.TrimSpace(input) != "" {
		return "", failf("整形ツール %s が空の出力を返したので、適用しなかった", f.Name)
	}
	return out, nil
}

// ansiEscape は、端末の色などの制御シーケンス（CSI）である。知らせの行から除く。
var ansiEscape = regexp.MustCompile("\x1b\\[[0-9;?]*[ -/]*[@-~]")

// gist は、整形ツールの標準エラー出力の要旨として、制御シーケンスを除いた空でない行のうち、
// error を含む（大文字と小文字を区別しない）最初の行を、無ければ最初の行を、maxGist 文字までで返す。
// biome 2.4.15 は、構文の誤りで整形をやめたとき、最初の行に見出し（format ━━━…）を、その後の行に
// 「× Code formatting aborted due to parsing errors.…」を出す（2026-11-21 に確かめた）。見出しより理由の行を知らせる。
func gist(stderr string) string {
	first := ""
	for line := range strings.SplitSeq(ansiEscape.ReplaceAllString(stderr, ""), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if first == "" {
			first = line
		}
		if strings.Contains(strings.ToLower(line), "error") {
			first = line
			break
		}
	}
	if !utf8.ValidString(first) {
		first = strings.ToValidUTF8(first, "?")
	}
	if r := []rune(first); len(r) > maxGist {
		first = string(r[:maxGist]) + "…"
	}
	return first
}

// limitedBuffer は、max バイトまでを取っておき、残りを捨てる io.Writer である。
type limitedBuffer struct {
	buf bytes.Buffer
	max int
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	if room := b.max - b.buf.Len(); room > 0 {
		b.buf.Write(p[:min(len(p), room)])
	}
	return len(p), nil
}

func (b *limitedBuffer) String() string { return b.buf.String() }
