package editor

import (
	"context"
	"unicode/utf8"
)

// コマンドラインの補完（cmdcomplete.go）の、共通の先頭と、候補をイベントループの外で集める仕事（基本設計 7.4。FR-198、FR-199）。
//
// 候補の選び方は internal/complete の Choice にあり、コマンドラインの補完と、組の入力の行の補完（consolecomplete.go）が使う。
// 拡張機能に引数を補わせる口も、ここの集める仕事（completionJob）をそのまま使う想定である。

// longestCommonPrefix は、items の共通の先頭を返す。文字の単位で比べ、大文字と小文字を区別する（Neovim の find_longest_match）。
func longestCommonPrefix(items []string) string {
	if len(items) == 0 {
		return ""
	}
	p := items[0]
	for _, it := range items[1:] {
		n := 0
		for n < len(p) && n < len(it) {
			r1, s1 := utf8.DecodeRuneInString(p[n:])
			r2, _ := utf8.DecodeRuneInString(it[n:])
			if r1 != r2 {
				break
			}
			n += s1
		}
		p = p[:n]
	}
	return p
}

// completionJob は、イベントループの外で補完の候補を集めている仕事である（client ごとに 1 つ。clientView.completionJob）。
//
// 集めている間は、その client のキーと貼り付けを列に残し（keyAllowed）、キーマップの展開の残りを heldInput に止める（suspension）。
// 外部のコマンドと再生中の拡張機能の結果を待つときと同じ形である。集め終えて補った後に、止めた入力を順に続ける。
// このため、<Tab> と同じ読み込みで届いた <CR> や、キーマップの展開の中の <Tab><CR> も、補った後のコマンドラインで働く（FR-199）。
// 集めている間も、イベントループは止まらず、ほかの client のキー、拡張機能のイベント、描画は進む。
// <C-c> で集めるのを打ち切れ（interruptCompletion）、集める関数が返るのを待たずに、補う前の語のまま、<C-c> までに打ったキーを捨てて
// その client のキーの処理に戻る。
type completionJob struct {
	heldInput
	cancel context.CancelFunc
	// done は、集めた候補（取り消したか集められなければ err）を受け取って補う。集め終えた client を読み込んでから、
	// その client の session を渡して、イベントループの goroutine で呼ぶ。
	done func(e session, items, shown []string, err error)
}

// startCompletionJob は、対象の client に、collect をイベントループの外の goroutine で動かす仕事を始める。
// collect が終わったら、イベントループへ戻して done を呼び、止めていた入力を続ける（completionJobDone）。
// 拡張機能に引数を補わせる口を足すときは、collect で問い合わせの応答を待つ。
//
// req: FR-199
func (e session) startCompletionJob(collect func(ctx context.Context) (items, shown []string, err error), done func(e session, items, shown []string, err error)) *completionJob {
	ctx, cancel := context.WithCancel(context.Background())
	ed, c, stop := e.Editor, e.view, e.stop
	job := &completionJob{cancel: cancel, done: done}
	c.completionJob = job
	go func() {
		defer ed.recoverPanic()
		defer cancel()
		items, shown, err := collect(ctx)
		select {
		case ed.inspect <- func() { ed.on(c).completionJobDone(job, items, shown, err) }:
		case <-stop:
		}
	}()
	return job
}

// completionJobDone は、対象の client の仕事 job が集めた候補を受け取る。イベントループの goroutine で呼ぶ。
// 仕事をもう終えていれば（<C-c> で打ち切った。interruptCompletion）、届いた候補を捨てる。
// 集めている間に <C-c> を打っていれば（印を見る前に候補が届いた）、打ち切ったときと同じに終える。
// そうでなければ、列に残していたその client のキーを処理できるようにし、補ってから、止めていた入力を続ける。
//
// req: FR-199
func (e session) completionJobDone(job *completionJob, items, shown []string, err error) {
	c := e.view
	if c.completionJob != job {
		return
	}
	if e.keys.interrupted(c) {
		e.abortCompletion(job)
		return
	}
	c.completionJob = nil
	if !e.keys.empty() {
		signal(e.keys.ready)
	}
	if c.detached {
		return
	}
	e.useClient(c)
	job.done(e, items, shown, err)
	e.resumeInput(job.heldInput)
}

// interruptCompletion は、<C-c> を受けた client の、候補を集めている仕事を打ち切る（abortCompletion）。
// 集める関数が返るのを待たない。止まったファイルシステム（応答の無い NFS、切れた sshfs）の読み込みは、取り消しても返らないためである。
// 集める goroutine は、後で返ったら結果を捨てる（completionJobDone）。
//
// req: FR-199
func (e *Editor) interruptCompletion() {
	for _, c := range e.clients {
		if j := c.completionJob; j != nil && e.keys.interrupted(c) {
			e.on(c).abortCompletion(j)
		}
	}
}

// abortCompletion は、対象の client の仕事 job を、補わずに終える。集める関数を取り消し、<C-c> までに打ったその client のキーを捨て、
// 止めていたキーマップの展開の残りも捨てて、列に残したキーを処理できるようにする
// （Neovim 0.12.5 の補完の途中の <C-c> と同じく、コマンドラインは抜けず、補う前の語のまま残る）。
func (e session) abortCompletion(job *completionJob) {
	c := e.view
	job.cancel()
	c.completionJob = nil
	e.takeInterrupt(c)
	if !e.keys.empty() {
		signal(e.keys.ready)
	}
	if c.detached {
		return
	}
	e.useClient(c)
	job.done(e, nil, nil, context.Canceled)
	e.remap.reset()
}
