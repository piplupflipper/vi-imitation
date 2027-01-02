package editor

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"syscall"
	"time"

	"github.com/piplupflipper/vi-imitation/internal/command"
	"github.com/piplupflipper/vi-imitation/internal/command/ex"
)

// shellOutputLimit は、:{range}! と :r ! の外部のコマンドの出力（標準出力と標準エラー出力の合計）の上限のバイト数である（仮）。
// 出力はメモリに溜めてから行に分けるので、上限が無いと :r !yes のようなコマンドでメモリを使い切り、保存していないバッファを失う。
// 値は、レジスターの 1 件の上限（command.DefaultMaxEntryBytes、1 MiB）と同じく「1 回の操作でバッファへ入れる量として十分に大きく、
// 溜めても本体が落ちない量」として決め、整形やソートで扱う大きなファイルが収まるように 64 倍の 64 MiB にした。
// 行に分けた写しとバッファへの適用で、一時的にこの数倍のメモリを使う。
// 超えたらプロセスグループを終わらせ、バッファは変えずに誤りを出す。テストが小さくするために変数にしている。
var shellOutputLimit = 64 << 20

// shellWaitDelay は、シェルが終わった後か中断した後に、パイプを持ったままの子孫（背景に回したコマンドや setsid で
// プロセスグループから抜けたコマンド）を待つ上限である（os/exec の Cmd.WaitDelay。仮）。
// 過ぎたらパイプを閉じて戻る。Vim は出力を一時ファイルで受けるので、シェルが終われば子孫を待たずに戻る。それに近づけるための短い値である。
const shellWaitDelay = 200 * time.Millisecond

// errShellOutputLimit は、外部のコマンドの出力が shellOutputLimit を超えたことを表す。
var errShellOutputLimit = errors.New("output limit exceeded")

// errShellBusy は、外部のコマンド（:!、:{range}!、:r !、権限を上げた保存）の実行中に、次の外部のコマンドを始めようとしたことを表す。
// 外部のコマンドは server に 1 つだけ動かせる（基本設計 10 章）。
var errShellBusy = errors.New("E319: 外部のコマンドの実行中です")

// shellJob は、実行中の外部のコマンドである。イベントループの goroutine だけが触る。
type shellJob struct {
	// bs は、コマンドを打ったバッファである。終わったら、このバッファの State の FinishShell に結果を渡す。
	bs *bufView
	// client は、コマンドを打った client である。実行中は、この client のキーだけを列に残す（keyAllowed）。
	client *clientView
	// waitScreen は、コマンドを打ったときのカーソルのある画面である（shellMoved）。
	waitScreen
	req *ex.ShellRequest
	// cancel は、子プロセスのプロセスグループを終わらせる。
	cancel context.CancelFunc
	// interrupted は、<C-c> で中断したかである。
	interrupted bool
	// replay は、マクロの再生の途中で始めたときの、再生の残りである（command.ErrShellPending）。
	// heldInput は、キーマップの展開の残りである。
	// どれも、出力を入れ終えた後に、この順で続ける。実行できなかった、中断したときは捨てる（Vim の再生とキーマップが誤りで止まるのと同じ）。
	replay []command.ReplaySegment
	heldInput

	// terminal は、client の端末を子プロセスへ渡した実行（:! と権限を上げた保存。handover.go）であることを表す。
	// 結果は shellDone ではなく、client の端末から TerminalResult で届く。id はその実行の ID である。
	terminal bool
	id       uint64
	// reclaimed は、実行中に、子孫が起動した待つだけの client（FR-83）のタブをコマンドを打った client に開き、
	// その client のキーを処理していることを表す（FR-117。keyAllowed）。端末を渡した実行では、端末も取り戻している。
	reclaimed bool
	// releasing は、タブが閉じられ、端末を子プロセスへ渡し直すのを待っている待つだけの client である。
	// client が渡し直したこと（TerminalResult.Released）を受けてから終わらせる。
	releasing []*waiter
	// save は、権限を上げた保存（FR-79、FR-116）のときの、終わった後の処理である。:! なら nil。
	save *elevatedSave
	// replaced は、実行中に、bs の内容が別のファイルのものに置き換わったことを表す（shellReplaced）。
	replaced bool
	// unseen は、端末を渡している間に画面かバッファが替わったことを表す（noteWaits）。エディタの画面は、コマンドが終わり、利用者が
	// 「続けるには ENTER を押してください」に答えるまで端末に出ない。その間に受け取ったキーは、替わった画面を見て打ったものではない。
	unseen bool
}

// shellReplaced は、バッファ bs の内容を別のファイルのものに置き換える前に呼ぶ（replaceBuffer）。bs で外部のコマンドを実行していれば、
// 出力を入れず、残りのキーを続けないことを覚える（shellStop）。
func (e *Editor) shellReplaced(bs *bufferState) {
	if job := e.shell; job != nil && job.bs.bufferState == bs {
		job.replaced = true
	}
}

// shellMoved は、外部のコマンドの実行中に画面かバッファが替わったので、残りのキー（マクロの残り、キーマップの展開の残り、待つ間に
// 打ったキー）を続けられないかを返す。続けられないのは、次のどれかのときである。
//
//   - カーソルのある画面が替わった（stays）。ポップアップの中で打った :! の間に、そのポップアップが閉じて下のタブに戻ったときは続ける
//   - コマンドを打ったバッファの本文が変わった、別のファイルに替わった、閉じた
//   - :! の間に、そのバッファのカーソルが動いた。:r ! と :{範囲}! では、動いても続ける（waitScreen.anyCursor）
//   - コマンドを打った分割したペインが閉じた。開いていれば、元のタブが替わっても、続きはペインで働かせるので続ける
//
// req: FR-81
func (e *Editor) shellMoved(job *shellJob) bool {
	reason, _ := e.shellStop(job)
	return reason != ""
}

// shellStop は、shellMoved のときに、残りのキーを続けない理由と、コマンドの出力も使えないか（lost）を返す。続けられるなら、理由は空である。
func (e *Editor) shellStop(job *shellJob) (reason string, lost bool) {
	now := e.screenOf(job.client, job.bs, &job.waitScreen)
	output := !job.terminal // :! の出力は、端末に出してある
	stays := e.stays(job.client, &job.waitScreen, waitTarget{})
	switch {
	case job.replaced:
		return "バッファが別のファイルに替わった", output
	case job.fromPane() && !slices.Contains(e.viewOf(job.client).panes, job.from):
		return "ペインが閉じた", output
	case !now.open && (output || job.from == nil):
		return "バッファが閉じた", output
	case job.changed(now) && now.version != job.start.version:
		return "バッファが変わった", output
	case !stays && !job.fromPane():
		return "カーソルのある画面が替わった", false
	case job.changed(now):
		return "カーソルが動いた", false
	}
	return "", false
}

// errShellStopped は、外部のコマンドの実行中に reason が起きたので、出力（lost）か、残りのキー（keys）を捨てたことを、利用者へ知らせる
// 誤りである。捨てるものが無ければ nil である。
func errShellStopped(reason string, lost, keys bool) error {
	var what string
	switch {
	case lost && keys:
		what = "出力と続きのキー"
	case lost:
		what = "出力"
	case keys:
		what = "続きのキー"
	default:
		return nil
	}
	return fmt.Errorf("E319: 外部のコマンドの実行中に、%sので、%sを捨てました", reason, what)
}

// shellOutcome は、外部のコマンドを動かす goroutine からイベントループへ送る結果である。
type shellOutcome struct {
	job    *shellJob
	out    []byte
	status int
	err    error
}

// startShell は、:{range}!{cmd} と :r !{cmd} の外部のコマンドを別の goroutine で動かし始める（FR-81、基本設計 4.9）。
//
// イベントループは止めない。実行中は、拡張機能のイベント、リサイズ、外での変更の確認の結果などを処理し続ける。
// FR-82 の環境変数のもとで子が起動した vi-imitation（FR-83）が server に繋いでも、イベントループと待ち合わないためである。
// コマンドを打った client のキーは <C-c>（中断）のほかは処理せずに列に残し、終わってから処理する。
// 他の client のキーは処理する（仮。基本設計 4.9。clients.go の doc）。
// 作業ディレクトリと、足す環境変数は、コマンドを打った client のもの（ClientInfo）である。
// 終わったら、結果を shellDone でイベントループへ送り、shellFinished がバッファを変える。
// :!{cmd}（req.Terminal）は startTerminalShell が、:terminal.popup（req.Popup）は端末多重化ソフトの中なら startPopupShell が動かし、
// 外なら :!{cmd} と同じく startTerminalShell が動かす（FR-168）。
//
// 始めたら nil を返し、再生の残り replay を引き受ける。始められなければ、その理由を返し、replay は引き受けない。呼び出し側が終える（endReplay）。
//
// req: FR-81, FR-168
func (e *Editor) startShell(bs *bufView, req *ex.ShellRequest, replay []command.ReplaySegment) error {
	// :terminal.popup（FR-168）は、端末多重化ソフトの中ならポップアップで動かし、外部のコマンドの実行（e.shell）として持たない。
	// 外なら、下の :! と同じ経路で動かす。
	if req.Popup && e.startPopupShell(bs, req, replay) {
		return nil
	}
	if e.shell != nil {
		return errShellBusy
	}
	if req.Terminal {
		return e.startTerminalShell(bs, req, replay)
	}
	ctx, cancel := context.WithCancel(context.Background())
	job := &shellJob{bs: bs, client: e.op, waitScreen: e.waitScreen(), req: req, cancel: cancel, replay: replay}
	job.anyCursor = true
	e.shell = job
	e.message = infoMessage("外部のコマンドを実行しています（<C-c> で中断します）")
	stop := e.stop
	dir, env := e.workDir(), e.childEnv()
	go func() {
		defer e.recoverPanic()
		out, status, err := runShell(ctx, cancel, req.Cmd, req.Input, dir, env, e.recoverPanic)
		cancel()
		select {
		case e.shellDone <- shellOutcome{job: job, out: out, status: status, err: err}:
		case <-stop:
		}
	}()
	if stop != nil {
		go func() {
			defer e.recoverPanic()
			// Run が戻ったら、子プロセスを残さない。
			select {
			case <-stop:
				cancel()
			case <-ctx.Done():
			}
		}()
	}
	return nil
}

// interruptShell は、実行中の外部のコマンドがあり、それを打った client の <C-c> の印が立っていれば中断する。
// 印は下ろさない（キーの列の <C-c> までの先打ちは、終わった後に shellFinished が捨てる）。
// 端末を渡した実行（:!）は中断しない（<C-c> は端末から子プロセスへ届く）。待つだけの client のタブを編集している間（reclaimed）も、
// <C-c> は編集のキー（<Esc>）であり、中断しない。
func (e *Editor) interruptShell() {
	if e.shell != nil && !e.shell.terminal && !e.shell.reclaimed && e.shell.client.intr.Load() && !e.shell.interrupted {
		e.shell.interrupted = true
		e.shell.cancel()
	}
}

// shellFinished は、外部のコマンドの結果を、コマンドを打ったバッファへ入れる（command.State.FinishShell）。
// 中断したときは、Vim と同じく <C-c> までの先打ちのキーを捨てる。残ったキーは、この後に処理する。
// 実行中に画面かバッファが替わっていれば、残りのキーを止めて知らせる（shellStop）。
//
// req: FR-81
func (e *Editor) shellFinished(o shellOutcome) {
	if o.job != e.shell {
		return
	}
	e.noteWaits()
	e.shell = nil
	job, c := o.job, o.job.client
	// 終わったのと同じ頃に <C-c> を打っていた（Run が intrCh より先に終わりを取り出した）ら、中断として扱い、再生を続けない。
	// 印だけを下ろして続けると、外部のコマンドを挟む再帰のマクロが <C-c> で止まらない（PR #249 の 4 回目の確認の必須）。
	pendingIntr := e.takeInterrupt(c)
	if !e.keys.empty() {
		signal(e.keys.ready)
	}
	if c.detached {
		return
	}
	reason, lost := e.shellStop(job)
	dropped := e.settleTyped(c, &job.waitScreen, reason != "", job.unseen)
	e.useClient(c)
	defer e.settleInterrupt(c) // 続きの途中に届いた <C-c>
	var stop error
	if reason != "" {
		stop = errShellStopped(reason, lost, dropped || len(job.replay) > 0 || job.any())
	}
	err := o.err
	switch {
	case job.interrupted, pendingIntr:
		err = command.ErrInterrupted
	case errors.Is(err, errShellOutputLimit):
		err = fmt.Errorf("外部のコマンドの出力が上限の %d バイトを超えたので、止めました", shellOutputLimit)
	case err != nil:
		err = fmt.Errorf("外部のコマンドを実行できません: %w", err)
	case lost:
		err = stop
	}
	e.message = noMessage
	// 分割したペインで打ったコマンドなら、続きもそのペインで働かせる（keyReplayAnswered と同じ）。元のタブで続けると、ペインに向けたキーが
	// 本文を書き換える。
	if f := job.from; job.fromPane() && slices.Contains(e.panes, f) && e.float != f {
		e.enterPane(f)
		defer func() {
			e.afterFloatKey()
			e.leavePane()
		}()
	}
	if !e.finishShellRequest(job.bs, job.req, o.out, o.status, err, stop, job.replay) {
		return
	}
	// 続きの中でまた外部のコマンドを始めたか、再生中の拡張機能の結果を待ち始めたら、まだ続けていないものをその待ちに引き継ぐ（resumeInput）。
	e.resumeInput(job.heldInput)
}

// finishShellRequest は、外部のコマンドの求め req の結果（出力 out、終了コード status、実行の誤り err）を、
// コマンドを打ったバッファ bs の command.State.FinishShell へ渡し、止めていたマクロの再生の残り replay を続ける。
// :! と :{range}! の終わり（shellFinished）と、:terminal.popup の起動を頼んだ後（startPopupShell）が、同じ手順で終えるための関数である。
// FinishShell が失敗したら（中断、実行できない、バッファが変わった）、失敗は handleResult が知らせ、再生とキーマップの展開の残りを捨てて false を返す。
// 残りを捨てるときも、残りにある再生の終わりの印は処理し、ドットリピートの対象を再生した値（@a）にする（command.State.AbortReplay。FR-57、#1210）。
// カーソルのあるバッファの State で処理するのは、実行中にタブが替わっていても、続けて打つ . がその State の値を使うためである。
// stop が nil でなければ、結果を渡した後に、残りを続けずに stop を知らせて false を返す（shellStop）。
// bs が閉じていれば、結果は渡さず、残りをカーソルのあるバッファで続けるか、止めて知らせる。
// キーマップの展開の残り（heldInput）は続けない。外部のコマンドの実行の間に止めていたもの（shellJob.heldInput）は
// 呼び出し側が resumeInput で続ける。:terminal.popup は外部のコマンドの実行として持たず、止めていないので、続けるものが無い。
func (e *Editor) finishShellRequest(
	bs *bufView, req *ex.ShellRequest, out []byte, status int, err, stop error, replay []command.ReplaySegment,
) bool {
	if !slices.Contains(e.bufs, bs.bufferState) {
		bs, stop = e.cur, cmp.Or(err, stop)
	} else if ferr := e.handleResult(bs, bs.state.FinishShell(req, out, status, err)); ferr != nil {
		_ = e.cur.state.AbortReplay(replay, ferr) // ferr は handleResult が知らせたので、結果は使わない
		e.remap.reset()
		return false
	}
	if stop != nil {
		_ = e.handleResult(bs, bs.state.AbortReplay(replay, stop)) // stop は handleResult が知らせる
		e.remap.reset()
		return false
	}
	if len(replay) > 0 {
		defer e.typedBy(e.view)() // 再生するキーも、利用者のキーである（closedByUser）
		next := e.cur
		_ = e.handleResult(next, next.state.ContinueReplay(replay)) // 失敗は handleResult が知らせる
	}
	return true
}

// limitedBuffer は、shellOutputLimit までを溜める io.Writer である。超えたら over を立て、cancel で子を止め、誤りを返す。
// Cmd.Stdout と Cmd.Stderr に同じ値を渡すので、os/exec は 1 つの goroutine からだけ Write を呼ぶ。
// その goroutine は os/exec が起こすので、Write が自分で recoverPanic（Editor.recoverPanic）を defer する（基本設計 8 章）。
type limitedBuffer struct {
	buf          bytes.Buffer
	limit        int
	over         bool
	cancel       context.CancelFunc
	recoverPanic func()
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	defer b.recoverPanic()
	if b.buf.Len()+len(p) > b.limit {
		b.over = true
		b.cancel()
		return 0, errShellOutputLimit
	}
	return b.buf.Write(p)
}

// shellPath は、server が外部のコマンドを渡すシェル（環境変数 SHELL、無ければ /bin/sh）を返す（:{range}!、:r !、:terminal.popup）。
// :! は client が自分の環境の SHELL で動かす（internal/client の runCommands）。server の環境は server を起動した編集の client のものである。
func shellPath() string {
	if sh := os.Getenv("SHELL"); sh != "" {
		return sh
	}
	return "/bin/sh"
}

// runShell は、シェル（環境変数 SHELL、無ければ /bin/sh）に -c で cmdline を渡し、端末を渡さずに実行して、終わるまで待つ。
// イベントループの goroutine では呼ばない（startShell）。
//
// input を標準入力へ渡し（nil なら /dev/null）、標準出力と標準エラー出力を 1 つのパイプで受けて、書かれた順のまま返す
// （Vim の 'shellredir' の既定 ">%s 2>&1" と同じく、標準エラー出力もバッファへ入る）。
// 作業ディレクトリは dir、環境変数は本体の環境の後に env を足したものである（FR-82 の口）。
// 終了コードが 0 でなくても、出力と終了コードを返す（扱いは ex が Vim に合わせる）。シグナルで終わったら誤りにする。
// ctx が終わったら（<C-c>、Run の終わり、出力の上限）、プロセスグループごと SIGKILL で終わらせる。
// シェルが終わった後か終わらせた後は、パイプを持つ子孫を shellWaitDelay だけ待ち、過ぎたらパイプを閉じて戻る。
// recoverPanic は、出力を受ける limitedBuffer が defer する関数（Editor.recoverPanic）である。
//
// req: FR-81
func runShell(ctx context.Context, cancel context.CancelFunc, cmdline string, input []byte, dir string, env []string, recoverPanic func()) ([]byte, int, error) {
	cmd := exec.CommandContext(ctx, shellPath(), "-c", cmdline) //nolint:gosec // 利用者が :! に書いたコマンドをシェルで実行するのが、この関数の役目である。
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), env...)
	if input != nil {
		cmd.Stdin = bytes.NewReader(input)
	}
	out := &limitedBuffer{limit: shellOutputLimit, cancel: cancel, recoverPanic: recoverPanic}
	// 同じ値を渡すと、os/exec は 1 つのパイプで受けるので、標準出力と標準エラー出力の順が保たれる。
	cmd.Stdout, cmd.Stderr = out, out
	// 孫プロセス（パイプでつないだコマンド）までまとめて終わらせられるように、新しいプロセスグループの先頭にする。
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = shellWaitDelay
	err := cmd.Run()
	var ee *exec.ExitError
	switch {
	case out.over:
		return nil, 0, errShellOutputLimit
	case ctx.Err() != nil:
		return nil, 0, ctx.Err()
	case err == nil, errors.Is(err, exec.ErrWaitDelay):
		// ErrWaitDelay は、シェルは成功で終わったが、パイプを持つ子孫を待ちきれずに閉じたことを表す。出力はそこまでのものを使う。
		return out.buf.Bytes(), 0, nil
	case errors.As(err, &ee) && ee.ExitCode() >= 0:
		return out.buf.Bytes(), ee.ExitCode(), nil
	default:
		return nil, 0, err
	}
}
