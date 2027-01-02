package editor

import "errors"

// このファイルは、編集の client をシェルの背面へ移す操作（<C-z>、:suspend、:stop）である（基本設計 4.9。FR-453〜FR-455）。
//
// 端末を持つのも、シェルのジョブなのも client なので、イベントループは操作した client に頼むだけで、server は止まらない。
// 頼んでから返事が届くまでの間、その client を止まっているとみなす（clientView.suspendID）。
// 1 つのプロセスで動く構成（FR-60）では、server も一緒に止まって一緒に続く。

// TerminalSuspender は、シェルの背面へ移せる client の端末が実装する口である（internal/server の clientTerm）。
// イベントループの goroutine から呼び、送り終えるのを待たない。
type TerminalSuspender interface {
	// SuspendsTerminal は、この client が背面へ移すことを扱えるか（client が Hello で宣言したか）を返す。
	SuspendsTerminal() bool
	// SuspendTerminal は、端末を戻してから止まるよう頼む。続いたか、止まれなかったら、Suspended の TerminalResult が届く。
	SuspendTerminal(id uint64)
}

// 背面へ移せないときの誤りである。
var (
	errSuspendInComponent = errors.New("部品のペインとポップアップは、シェルの背面へ移せません")
	errSuspendUnsupported = errors.New("この client は、シェルの背面へ移すことを扱えません")
)

// suspendClient は、操作中の client に、シェルの背面へ移るよう頼む。頼めたら、止まるのを待たずに、別の所へ頼んだことを表す結果を返す。
//
// req: FR-453
func (e *Editor) suspendClient() (outcome, error) {
	if f := e.float; f != nil && (f.remote != nil || f == e.activePane.part) {
		// 部品の client が開いているポップアップか、キーを処理しているペインである。
		// 部品の client は端末多重化ソフトが起動していて、fg で続けさせるシェルが無い。
		// 元の client を止めても、利用者が見ているのは部品なので、止めない。
		return outcome{}, errSuspendInComponent
	}
	s, ok := e.term.(TerminalSuspender)
	if !ok || !s.SuspendsTerminal() {
		return outcome{}, errSuspendUnsupported
	}
	if e.view.suspendID == 0 { // 0 でなければ、頼んである（続けて打った <C-z>）
		e.termJobs.seq++
		e.view.suspendID = e.termJobs.seq
		s.SuspendTerminal(e.termJobs.seq)
	}
	return outcome{stop: stopHandedOff, why: "シェルの背面へ移るので"}, nil
}

// suspendResult は、背面へ移した client c が続いたか、止まれなかった知らせを扱う。止まれなかった理由は、その client に出す。
//
// req: FR-454
func (e *Editor) suspendResult(c *clientView, r TerminalResult) {
	if c.suspendID != r.ID || !c.attached() {
		return
	}
	c.suspendID = 0
	if r.Err != "" {
		e.withView(c, func(e session) { e.showError(errors.New(r.Err)) })
	}
}

// suspendedNote は、client c がシェルの背面で止まっていれば、c のタブであることを知らせるメッセージの後に足す文を返す。
// 止まっていなければ空である。
//
// req: FR-455
func suspendedNote(c *clientView) string {
	if c.suspendID == 0 {
		return ""
	}
	return "。シェルの背面で止まっています（fg で戻れます）"
}
