package extmgr

import (
	"bytes"
	"context"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Receiving は、取得元からの受信の進み具合である（CheckoutOptions.Progress）。
type Receiving struct {
	// Percentage は、受信したオブジェクトの数の百分率（0 から 100）である。
	// 負なら、受信する git を起動したところで、まだ何も受信していない（前に知らせた値は、終わった受信のものである）。
	Percentage int
	// Size と Speed は、受信した量（"6.45 MiB"）と速度（"888.00 KiB/s"）で、git の出力のままの文字列である。
	// 受信の始めのように、git がまだ出していなければ、どちらも空である。
	Size, Speed string
}

// receiveLogInterval は、git が書き換えながら出す進み具合の行をログに書く間隔の下限である。
const receiveLogInterval = time.Second

// receiveEnv は、受信する git に足す環境変数である。標準エラー出力の行を読めるように、形を固定する。
//
//   - LC_ALL: 出力の言語を英語にする
//   - COLUMNS: 幅が行より短いと、git は進み具合の見出しと値を 2 行に分けて出す（2026-12-12 に git 2.53.0 で確かめた）
var receiveEnv = []string{"LC_ALL=C", "COLUMNS=1000"}

// fetchCommand は、receive に渡す git fetch である。git fetch が終わった後に裏で動く自動の整理（git maintenance、git gc）を止める。
//
// 整理は、別のセッションのプロセスになり、git fetch が終わった後も、取り消しても、本体が終わっても、ソースの .git を書き換え続ける。
// 続く取り出しと参照のロックを取り合い、次の Sync がソースを消す途中（removeSource）と、次の Checkout が残った跡を消す処理（removeLeftovers）とも重なる（#1120）。
// Sync と Checkout が使うほかの git のサブコマンドは、整理を起動しない（git 2.43.0 と 2.56.1 で確かめた。TestStartsNoMaintenance）。
//
// ソースは、利用者がその中で git を使うまで整理されない。取得 1 回で増えるのは、1 つのパックか、fetch.unpackLimit（既定は 100）個未満のオブジェクトである。
var fetchCommand = []string{"-c", "gc.auto=0", "-c", "maintenance.auto=false", "fetch"}

// receive は、dir で、取得元から受信する git のサブコマンド（clone か fetch）を実行する。
// command はサブコマンドまでの引数、args はその後の引数である。
//
// Sync では、間に --quiet を入れて git に何も出させず、ほかの git と同じに扱う。
// Checkout では、代わりに --progress を入れ（標準エラー出力が端末でないと、付けなければ進み具合を出さない。--quiet と一緒に付けると、受信の行が出ない）、
// 標準エラー出力を 1 行ずつ読んで CheckoutOptions の Progress と Log に渡す。失敗の誤りには、進み具合の行と、
// --quiet を付けないと出る参照の一覧を除いて入れる（gitOutput）。
func (s *syncer) receive(ctx context.Context, dir string, command []string, args ...string) error {
	if s.checkoutOpts == nil {
		_, err := s.git(ctx, dir, slices.Concat(command, []string{"--quiet"}, args)...)
		return err
	}
	out := &gitOutput{progress: func(r Receiving) {
		if s.checkoutOpts.Progress != nil {
			s.checkoutOpts.Progress(r)
		}
	}, log: func(line string) { s.logf("git: %s", redactText(line)) }}
	out.progress(Receiving{Percentage: -1})
	err := s.runTo(ctx, dir, receiveEnv, &bytes.Buffer{}, out, s.opts.Git, slices.Concat(command, []string{"--progress"}, args)...)
	return err
}

// logf は、Checkout の経過の 1 行を CheckoutOptions.Log に渡す。Sync では何もしない。
func (s *syncer) logf(format string, args ...any) {
	if s.checkoutOpts != nil && s.checkoutOpts.Log != nil {
		s.checkoutOpts.Log(fmt.Sprintf(format, args...))
	}
}

// maxReasonLines は、reason が残す誤りの文言の行の数の上限である。
const maxReasonLines = 5

// reason は、err の文言を、ログの 1 行に書ける形にする。行を " / " でつなぎ（":" で終わる行は、続きの行とそのままつなぐ）、
// maxReasonLines を超えた行は数だけを書く。
func reason(err error) string {
	lines := strings.Split(strings.ReplaceAll(err.Error(), ":\n", ": "), "\n")
	if n := len(lines) - maxReasonLines; n > 0 {
		lines = append(lines[:maxReasonLines], fmt.Sprintf("（ほか %d 行）", n))
	}
	return strings.Join(lines, " / ")
}

// gitOutput は、受信する git（--progress）の標準エラー出力を受け取る io.Writer である。
//
// exec.Cmd の Stderr に渡す。読む goroutine は os/exec が持ち、Cmd.Wait がその終わりを待つので、
// Wait が返った後に Write は呼ばれず、progress と log も呼ばれない。git を止めたときも同じである
// （git の孫が口を握ったままなら、Cmd.WaitDelay の後に os/exec が口を閉じて終わらせる）。
//
// req: FR-401
type gitOutput struct {
	// progress は、受信の進み具合の行を読むたびに呼ぶ。受信の後の処理（Resolving deltas など）の行でも、最後の値でもう一度呼ぶ。
	// 呼ばれる側が間引いて最後の値を捨てても、次の行で拾えるようにするためである。
	progress func(Receiving)
	// log は、ログに書く 1 行ごとに呼ぶ。git が \r で書き換える途中の進み具合の行は、receiveLogInterval に 1 行までに間引く。
	log func(line string)

	// line は、行の終わりがまだ来ていない出力である。
	line []byte
	// last は、最後に読んだ受信の進み具合である。received は、1 つでも読んだかを表す。
	last     Receiving
	received bool
	// logged は、書き換える途中の行を最後にログに書いた時刻である。
	logged time.Time
	// rest は、進み具合でも参照の一覧でもない行（git の誤りと警告、取得元の知らせ）である。
	rest strings.Builder
}

// Write は、p を、\n か \r で終わる行に分けて読む。行の途中で切れていれば、続きを待つ。
func (o *gitOutput) Write(p []byte) (int, error) {
	n := len(p)
	for {
		i := bytes.IndexAny(p, "\r\n")
		if i < 0 {
			o.line = append(o.line, p...)
			return n, nil
		}
		o.line = append(o.line, p[:i]...)
		o.read(string(o.line), p[i] == '\r')
		o.line = o.line[:0]
		p = p[i+1:]
	}
}

// String は、進み具合の行と参照の一覧を除いた出力を返す。失敗の誤りの文言に使う。
func (o *gitOutput) String() string {
	rest := o.rest.String()
	if tail := string(o.line); !isGitProgress(tail) && !gitRefLine.MatchString(tail) {
		rest += tail
	}
	return rest
}

// read は、1 行を読む。rewritten は、git が次の行で書き換える行（\r で終わる）かを表す。
func (o *gitOutput) read(line string, rewritten bool) {
	line = strings.TrimRight(line, " ")
	if line == "" || gitRefLine.MatchString(line) {
		return
	}
	if !isGitProgress(line) {
		o.rest.WriteString(line + "\n")
		o.log(line)
		return
	}
	if now := time.Now(); !rewritten || now.Sub(o.logged) >= receiveLogInterval {
		if rewritten {
			o.logged = now
		}
		o.log(line)
	}
	if r, ok := parseReceiving(line); ok {
		o.last, o.received = r, true
	}
	if o.received {
		o.progress(o.last)
	}
}

var (
	// gitProgressLine は、git が経過を知らせる行である。次のどれかの形をとる。
	//
	//   - "<見出し>:  25% (640/2482)" の後に、量と速度と ", done." が続くことがある。取得元の側の経過には "remote: " が付く
	//   - "Enumerating objects: 1118, done." のように、全体の数の分からない数え上げ。
	//     "remote: ERROR: 403" のような誤りと取り違えないよう、見出しを ～ing で始まるものに限る
	//   - 取得元が送り終えたときの "remote: Total 88 (delta 2), ..." と、git clone の始めの "Cloning into '...'..."
	gitProgressLine = regexp.MustCompile(`^(?:(?:remote: )?(?:[^:]+: +\d+% \(\d+/\d+\)|[A-Z][a-z]+ing [a-z]+: +\d+)(?:, .*)?|remote: Total \d+ \(delta \d+\).*|Cloning into .*\.\.\.)$`)
	// gitRefLine は、git fetch が --quiet を付けないと出す、参照の一覧と後始末の知らせの行である。次のどれかの形をとる。
	// タグとブランチの数だけ並ぶので、ログにも誤りの文言にも入れない。
	//
	//   - "From <取得元>"
	//   - 更新した参照。" * [new tag]         v1         -> v1" のように、空白、結果の印、空白で始まる。
	//     印が "!" の行（" ! [rejected] ..."）は失敗の理由なので、ここに入れない
	//   - "   refs/remotes/origin/HEAD has become dangling after ... was deleted"
	//   - 取得の後に動く自動の整理（gc）の知らせ
	gitRefLine = regexp.MustCompile(`^(?:From .+| [ +\-t*=] .+ -> .+|   .+ (?:has|will) become dangling.*|Auto packing the repository .+|See "git help gc" for manual housekeeping\.)$`)
	// receivingLine は、受信の進み具合の行である。"Receiving objects:  25% (640/2482), 6.45 MiB | 888.00 KiB/s" の形をとる。
	// 始めの行には量と速度が無く、終わりの行には ", done." が付く。
	receivingLine = regexp.MustCompile(`^Receiving objects: +(\d{1,3})% \(\d+/\d+\)(?:, ([\d.]+ (?:bytes?|[KMG]iB)) \| ([\d.]+ (?:bytes?|[KMG]iB)/s))?(?:, done\.)?$`)
)

// isGitProgress は、line が git の経過を知らせる行かを返す。
func isGitProgress(line string) bool {
	return gitProgressLine.MatchString(strings.TrimRight(line, " "))
}

// parseReceiving は、受信の進み具合の行 line を読む。知らない形の行なら false を返す。
//
// req: FR-401
func parseReceiving(line string) (Receiving, bool) {
	m := receivingLine.FindStringSubmatch(line)
	if m == nil {
		return Receiving{}, false
	}
	pct, err := strconv.Atoi(m[1])
	if err != nil || pct > 100 {
		return Receiving{}, false
	}
	return Receiving{Percentage: pct, Size: m[2], Speed: m[3]}, true
}
