package editor

// session は、1 つの client を対象にする処理の受け手である。作った後に対象を替えない。
// server に 1 つの状態は埋め込んだ *Editor から、対象の client の画面の状態は埋め込んだ *viewFields から読み書きする。
//
// session は、イベントループの 1 回の処理の中だけで使う。goroutine とタイマーには *Editor と *clientView を持たせ、
// イベントループに戻ってから Editor.on で作る。client が外れた後に、古い session で続けないためである。
//
// 受け手が *Editor のメソッドは、読み込んでいる client（Editor.view）を対象にする。session のメソッドからも呼ぶので、
// 両者の対象がそろっている必要がある。そろえるのは withView と here で、on はそろえない。
type session struct {
	*Editor
	*viewFields
	view *clientView
}

// on は、client c を対象にする session を返す。読み込んでいる client は替えない。
// 受け手が *Editor のメソッドが残っている間に直に使うのは、useClient で始まるメソッド（finishResolveWait など）を呼ぶときに限る。
// ほかは withView を通す。
func (e *Editor) on(c *clientView) session {
	return session{Editor: e, viewFields: &c.v, view: c}
}

// here は、読み込んでいる client を対象にする session を返す。受け手が *Editor のメソッドから、session のメソッドを呼ぶために使う。
func (e *Editor) here() session { return e.on(e.view) }

// tab は、対象の client が選んでいるタブを返す。フォーカスのあるポップアップかペインの部品があれば、それを開いたときのタブである。
func (e session) tab() *bufferState { return e.viewFields.tab() }

// keyView は、対象の client のキーを受けるバッファを返す。フォーカスのあるポップアップかペインの部品があれば、その部品のバッファで、
// 無ければ選んでいるタブ（tab）である。
func (e session) keyView() *bufferState { return e.cur }
