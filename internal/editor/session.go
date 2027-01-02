package editor

// session は、1 つの client を対象にする処理の受け手である。作った後に対象を替えない。
// server に 1 つの状態は埋め込んだ *Editor から、対象の client の画面の状態は埋め込んだ *viewFields から読み書きする。
//
// session は、イベントループの 1 回の処理の中だけで使う。goroutine とタイマーには *Editor と *clientView を持たせ、
// イベントループに戻ってから Editor.on で作る。client が外れた後に、古い session で続けないためである。
//
// # 読み込んでいる client との混在
//
// 受け手が *Editor のメソッドには、読み込んでいる client（Editor.view）を読むものがある。session のメソッドからも呼べるので、
// session の対象と読み込んでいる client が違うと、1 つの処理が 2 つの client の状態を読み書きする。型の誤りにはならない。
// 受け手の移行の間は、次のとおりにする。
//
//   - 両者は、withView か here でそろえる。on はそろえない
//   - session のメソッドで使う、client に依存する値（作業ディレクトリ、バッファの名前など）は、client を引数で受ける関数
//     （workDirOf など）と、同じ名前の session のメソッドで求める
//   - session のメソッドから、読み込んでいる client を読む *Editor のメソッドを新しく呼ばない。make session-check が検出する。
//     残すときは、両者がそろう理由を、cmd/sessioncheck の allowed に書く
type session struct {
	*Editor
	*viewFields
	view *clientView
}

// on は、client c を対象にする session を返す。読み込んでいる client は替えない。
// 受け手の移行の間に直に使うのは、次のどちらかのメソッドを呼ぶときに限る。ほかは withView を通す。
//
//   - 読み込んでいる client を読む前に、useClient で対象を読み込む（completionJobDone、finishResolveWait など）
//   - 読み込んでいる client を使わない（確定を待っていない候補の答えを受ける insertResolved など）。make session-check の許す一覧にある
//     メソッドは、これに当たらない
//
// どちらでもないメソッドを呼ぶことと、返した session を変数に入れるか関数に渡すことは、make session-check が検出する。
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
