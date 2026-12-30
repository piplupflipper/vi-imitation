package server

import (
	"context"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/internal/rpc"
)

// この節は、ポップアップと表示の部品（ext の view.go。基本設計 1.4、5.3 の段階 3 の表）を扱う。

// OpenPopup は、本体へ popup/open を送り、表示の部品を中身にしたポップアップを開かせる。応答はポップアップの ID である。
// p が ext.PopupOpenParams.Validate を通らなければ、送らずにその誤りを返す。
// Edit と同じく、ループの上から呼ぶと ErrEditInHandler を返す。
// 応答の ID を OnView で照らす拡張機能は、OpenPopupThen で ID を覚える（OpenPaneThen の doc）。
func (s *Server) OpenPopup(ctx context.Context, p ext.PopupOpenParams) (ext.PopupOpenResult, error) {
	return s.OpenPopupThen(ctx, p, nil)
}

// OpenPopupThen は、OpenPopup と同じく popup/open を送り、応答を受けたら、ループの上で opened に ID を渡してから戻る。
// opened は、その ID の部品の知らせ（OnView）より先に呼ぶ（OpenPaneThen の doc）。opened が nil なら OpenPopup と同じである。
// opened があればループを待ってから戻るので、ループの上のハンドラーやフックの中から、これを呼んだ goroutine の終わりを待たない
// （固まる。OpenPaneThen の doc）。
func (s *Server) OpenPopupThen(ctx context.Context, p ext.PopupOpenParams, opened func(ext.ViewID)) (ext.PopupOpenResult, error) {
	if err := p.Validate(); err != nil {
		return ext.PopupOpenResult{}, err
	}
	return openView(ctx, s, ext.MethodPopupOpen, p, func(r ext.PopupOpenResult) ext.ViewID { return r.View }, opened)
}

// openView は、部品を開くリクエスト（popup/open か pane/open）を送り、応答を待つ（#575。PR #576 の再レビューの必須 1）。
//
// 応答は呼び出した goroutine へ、部品の知らせはループへ別々に渡るので、何もしないと、呼び出し元が応答の ID を覚える前に
// その ID の知らせを OnView に渡しうる（本体は Wait の pane/open で、応答の直後に溜めた知らせを送る）。このため、
// 送る前にループで opening を数え、その間にループへ届いた、まだ応答で受け取っていない ID の部品の知らせは、渡さずに溜める（holdView）。
// 応答を受けたら、ループで ID を覚え、opened を呼んでから、溜めた知らせのうちその ID のものを届いた順に渡す（viewOpened）。
// 応答を待つ呼び出しが無くなったら、ID を照らせなかった知らせも渡す（今までどおり）。
// opened があれば、ループで opened を呼び終えてから戻る。
func openView[P, R any](ctx context.Context, s *Server, method string, p P, id func(R) ext.ViewID, opened func(ext.ViewID)) (R, error) {
	var res R
	if onLoop(ctx, s) {
		return res, ErrEditInHandler
	}
	conn, q := s.conn.Load(), s.loopq.Load()
	if conn == nil || q == nil {
		return res, ErrNotRunning
	}
	// 送る前に積むので、応答の後に読み取りの goroutine が積む知らせより、ループで先に数える。
	q.push(inbound{fn: func() { s.opening++ }})
	res, err := call[R](ctx, s, method, p)
	done := make(chan struct{})
	view := id(res)
	q.push(inbound{fn: func() {
		defer close(done)
		s.viewOpened(view, err == nil, opened)
	}})
	if opened != nil {
		select {
		case <-done:
		case <-conn.Done():
		}
	}
	return res, err
}

// viewOpened は、部品を開くリクエストの応答を受けたときに、ループで呼ぶ。ok なら view を覚えて opened を呼び、
// 溜めた知らせのうち、ID を覚えたもの（応答を待つ呼び出しが無くなったら全部）を届いた順に渡す。
func (s *Server) viewOpened(view ext.ViewID, ok bool, opened func(ext.ViewID)) {
	if ok {
		if s.views == nil {
			s.views = map[ext.ViewID]bool{}
		}
		s.views[view] = true
		if opened != nil {
			s.hook("view opened hook", func() { opened(view) })
		}
	}
	s.opening--
	held := s.heldViews
	s.heldViews = nil
	for _, m := range held {
		// まだ ID を照らせず、応答を待つ呼び出しが残っていれば、holdView がもう一度溜める。
		s.dispatch(m)
	}
}

// holdView は、応答を待っている部品を開くリクエストがあり、m がまだ応答で受け取っていない ID の部品の知らせなら、溜めて true を返す。
func (s *Server) holdView(m inbound) bool {
	if s.opening <= 0 || !isViewMethod(m.note.Method) {
		return false
	}
	var p struct {
		View ext.ViewID `json:"view"`
	}
	if err := decodeParams(m.note, &p); err != nil || s.views[p.View] {
		return false
	}
	s.heldViews = append(s.heldViews, m)
	return true
}

// isViewMethod は、method が部品についての本体からの知らせ（viewNotification が ViewEvent にするもの）かを返す。
func isViewMethod(method string) bool {
	switch method {
	case ext.MethodViewClosed, ext.MethodViewSelect, ext.MethodInputChange, ext.MethodViewKey, ext.MethodViewExpand,
		ext.MethodViewChildSelect, ext.MethodViewTabChange:
		return true
	}
	return false
}

// OpenPane は、本体へ pane/open を送り、表示の部品を中身にしたペインを端末多重化ソフトで開かせる（FR-115）。応答はペインの ID である。
// 端末多重化ソフトの外では、本体はペインに代えて中央のポップアップに出す（FR-123）。どちらでも、以後は同じ ID で
// UpdateView と CloseView を送れ、利用者の操作は OnView で届く。
// p が ext.PaneOpenParams.Validate を通らなければ、送らずにその誤りを返す。
// Edit と同じく、ループの上から呼ぶと ErrEditInHandler を返す。
//
// p.Wait（API 0.36.0 から）を付けると、端末多重化ソフトの分割が終わるまで応答が来ない。herdr app の mod が分割を終えるのを
// 待つ期限（40 秒）まで遅れうるので、それより短い期限の ctx を渡さない。
// この 40 秒は、期限を過ぎた後に本体が依頼を取り下げる時間（最大 3 秒）を含まない。
// 古い本体（API 0.35.0 まで）は Wait を読まずに捨て、分割を頼む前に応答する（ext.PaneOpenParams.Wait の doc）。
//
// p.Anchor（API 0.37.0 から。#584）に buffer/create で作ったバッファ（見比べの版など）の ID を入れると、そのバッファをタブに持つ client の
// ペインを割る。どの client のタブでもなければ、本体は ext.CodeInvalidParams の *ext.Error で断る。
// 古い本体（API 0.36.0 まで）は Anchor を読まずに捨て、元の client のペインを割る（ext.PaneOpenParams.Anchor の doc）。
//
// 戻り値の ID を覚えて OnView で照らす拡張機能は、OpenPaneThen を使う。OpenPane が戻った後に ID を覚えると、
// 覚える前にその ID の知らせ（Wait なら、応答の前に起きて本体が溜めた view/closed など）を OnView で受け取りうる。
func (s *Server) OpenPane(ctx context.Context, p ext.PaneOpenParams) (ext.PaneOpenResult, error) {
	return s.OpenPaneThen(ctx, p, nil)
}

// OpenPaneThen は、OpenPane と同じく pane/open を送り、応答を受けたら、ループの上で opened にペインの ID を渡してから戻る（#575）。
// opened は、その ID の部品の知らせを OnView に渡すより先に呼ぶ。ext/server は、応答を待っている間にループへ届いた、
// まだ応答で受け取っていない ID の知らせを溜め、opened の後に届いた順に渡す。このため、opened の中で ID を覚えれば、
// OnView でその ID を照らして取りこぼさない（PR #576 の再レビューの必須 1）。
// opened は他のフックと同じくループの上で呼ぶので、中で本体の応答を待つ関数を呼ばない。誤りで応答したときは呼ばない。
// opened が nil なら OpenPane と同じである。
// opened があれば、応答の後にループが opened を呼び終えるのを待ってから戻る。このため、ループの上で動くハンドラーやフックの中から、
// OpenPaneThen を呼んだ goroutine の終わりを（チャネルなどで）待つと、ループが進まず、接続が閉じるまで固まる。
// OpenPane（opened が nil）はループを待たないので、同じ形でも固まらない。
func (s *Server) OpenPaneThen(ctx context.Context, p ext.PaneOpenParams, opened func(ext.ViewID)) (ext.PaneOpenResult, error) {
	if err := p.Validate(); err != nil {
		return ext.PaneOpenResult{}, err
	}
	return openView(ctx, s, ext.MethodPaneOpen, p, func(r ext.PaneOpenResult) ext.ViewID { return r.View }, opened)
}

// UpdateView は、本体へ view/update を送り、開いたポップアップの部品の中身を置き換えさせる。応答は待たない。どこから呼んでもよい。
// p が ext.ViewUpdateParams.Validate を通らなければ、送らずにその誤りを返す。
// 切り替えの部品（ext.ViewSwitcher）の 1 つの子だけを置き換えるときは、p.Child にその子の ID を入れる（API 0.23.0 から）。
func (s *Server) UpdateView(p ext.ViewUpdateParams) error {
	if err := p.Validate(); err != nil {
		return err
	}
	return s.notify(ext.MethodViewUpdate, p)
}

// SelectViewChild は、本体へ選ぶ子だけを替える view/update（ext.ViewUpdateParams.SelectsOnly）を送り、開いた切り替えの部品
// （ext.ViewSwitcher）の子 child を選ばせる（API 0.23.0 から。FR-270）。子の中身（書き足した出力、打ちかけの入力）は変わらない。
// 本体は view/childSelect を送らない。応答は待たない。どこから呼んでもよい。
func (s *Server) SelectViewChild(view ext.ViewID, child string) error {
	return s.UpdateView(ext.ViewUpdateParams{View: view, Component: ext.ViewComponent{Kind: ext.ViewSwitcher, Selected: child}})
}

// CloseView は、本体へ view/close を送り、開いたポップアップを閉じさせる。応答は待たない。どこから呼んでもよい。
// 本体は、この知らせで閉じたポップアップについて view/closed を送らない。
func (s *Server) CloseView(id ext.ViewID) error {
	if q := s.loopq.Load(); q != nil {
		// 本体は view/closed を送らないので、応答で覚えた ID（openView）をここで忘れる（PR #576 の再レビュー 2 の必須 1）。
		// 覚えた ID はループだけが触るので、ループで消す。
		q.push(inbound{fn: func() { delete(s.views, id) }})
	}
	return s.notify(ext.MethodViewClose, ext.ViewCloseParams{View: id})
}

// Settle は、これまでに本体へ送ったメッセージを本体が処理し、それまでに本体が送った知らせを、OnView などのフックが処理し終えるまで待つ。
//
// 応答は呼び出した goroutine へ、知らせはループへ別々に渡るので、OpenPopup や CloseView が戻った時点では、その結果の知らせを
// まだ処理していないことがある。もう一度実行すると自分の窓を閉じるコマンドは、次のときに Settle で待つ（ext.OpensWindow）。
//
//   - 窓を閉じた後、command/execute に応答する前。本体は、応答と通知を、送った順に処理するとは限らない
//   - 窓を開いた後、次のコマンドを処理する前。利用者がやめたコマンドの窓は、本体が開かずに、応答の後に view/closed を送る
//
// 中で editor/state を 1 回送る。ctx が終わったら ctx.Err() を、接続が終わったら誤りを返す。
//
// Edit と同じく、ループの上から呼ぶと ErrEditInHandler を返す。ループの上かは、フックとハンドラーの受け取った ctx で見分ける。
// フックとハンドラーの中で、ほかの ctx（context.Background() など）を渡すと見分けられず、渡した ctx か接続が終わるまで戻らない。
// フックとハンドラーの中で、Settle を呼んだ goroutine の終わりを待っても、同じく戻らない。どちらも、待つ間はループが次の知らせを
// 処理できないためである。ハンドラーの中で始めた別の goroutine から呼び、その終わりをハンドラーの中で待たない。
//
// req: FR-518, FR-519
func (s *Server) Settle(ctx context.Context) error {
	if _, err := s.EditorState(ctx); err != nil {
		return err
	}
	conn, q := s.conn.Load(), s.loopq.Load()
	if conn == nil || q == nil {
		return ErrNotRunning
	}
	// 接続を読む goroutine は、応答より前に届いた知らせを、もうループに積んでいる。
	done := make(chan struct{})
	q.push(inbound{fn: func() { close(done) }})
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	case <-conn.Done():
		return ErrNotRunning
	}
}

// ViewEventKind は、ViewEvent の種類である。
type ViewEventKind int

// ViewEvent の種類。
const (
	// ViewClosed は、view/closed である。利用者か本体がポップアップを閉じた。
	ViewClosed ViewEventKind = iota
	// ViewSelected は、view/select である。Item に項目の ID（入力の行では中身）が入る。
	ViewSelected
	// ViewInputChanged は、input/change である。Item に入力の行の中身が入る。
	ViewInputChanged
	// ViewKey は、view/key である。Key に contributes.popupKeys の項目の ID が、Item にカーソルの行の項目の ID が入る。
	ViewKey
	// ViewExpanded は、view/expand である。Item に開閉した木の項目の ID が、Expanded に開いたかどうかが入る。
	ViewExpanded
	// ViewTabChanged は、view/tabChange である（API 0.10.0 で足した）。分割したペインを開いた元の client のカーソルのあるタブが替わった。
	// Buffer にそのタブのバッファの番号が、Item にそのファイルの絶対パス（ファイルでなければ空）が入る（ext.ViewTabChangeParams）。
	ViewTabChanged
	// ViewChildSelected は、view/childSelect である（API 0.23.0 で足した）。利用者が切り替えの部品の子を切り替えた。
	// Child に選んだ子の ID が入る（ext.ViewChildSelectParams）。
	ViewChildSelected
)

// ViewEvent は、本体からポップアップの利用者の操作の知らせ（view/closed、view/select、input/change、view/key、view/expand、
// view/tabChange）を受け取ったことを表す。
type ViewEvent struct {
	Kind ViewEventKind
	// View は、ポップアップの ID である。
	View ext.ViewID
	// Item は、選んだ項目の ID か、入力の行の中身である。ViewClosed では空である。
	Item string
	// Key は、ViewKey のときの contributes.popupKeys の項目の ID である。
	Key string
	// Expanded は、ViewExpanded のときの、項目を開いたかどうかである。
	Expanded bool
	// Seq は、ViewInputChanged のときの input/change の番号である（ext.InputChangeParams.Seq）。
	// ファインダー（ext.ViewFinder）の一覧を返す view/update の Seq に入れる。
	// ViewKey のときは、Cursor を数えた中身を置いた view/update の Seq である（ext.ViewKeyParams.Seq。FR-412。API 0.41.0 で足した）。
	// 開いたときの中身と、Seq を付けない view/update の中身では 0 である。
	Seq uint64
	// Input は、ファインダーの ViewSelected と ViewKey のときの、入力の行の中身である。
	Input string
	// Selection は、ViewSelected のときの選択の番号である（ext.ViewSelectParams.Selection）。Execute に渡す。
	Selection uint64
	// Buffer は、ViewTabChanged のときの、替わった後のタブのバッファの番号である。
	Buffer ext.BufferID
	// Child は、切り替えの部品（ext.ViewSwitcher）の中の知らせ（ViewSelected、ViewInputChanged、ViewKey、ViewExpanded）なら、
	// その子の ID である。ViewChildSelected では選んだ子の ID である。ほかでは空である（API 0.23.0 で足した）。
	Child string
	// Register は、ViewKey のときの、利用者がキーの前に付けたレジスターの名前（"ac の "a"）である。付けなければ空である
	// （ext.ViewKeyParams.Register。API 0.25.0 で足した）。レジスターへ入れるキーは、これを SetRegisterAsync の Register に入れる。
	Register string
	// Origin は、ViewKey のときの、本体がそのキーに付けた番号である（ext.ViewKeyParams.Origin。API 0.25.0 で足した）。
	// そのキーの結果として入れる register/set の Origin に入れると、本体はキーを打った client へメッセージとクリップボードを送る。
	Origin uint64
	// Sync は、本体がマクロとドットリピートの再生中に view/keySync で送り、応答を待っている ViewKey であることを表す
	// （宣言ファイルの popupKeys の Sync。API 0.25.0 で足した）。フックは Defer で応答を後に回し、結果を応答で返す。
	// ViewSelected では、本体が再生中に view/selectSync で送り、応答を待っていることを表す（API 0.44.0 で足した。#676）。
	// フックは Defer で応答を後に回し、選んだ項目への処理を終えてから応答する。
	Sync bool
	// Cursor は、ViewKey のときの、テキストの部品（ext.ViewText。切り替えの部品の子を含む）の中で打ったキーの、打った時点の
	// カーソルの位置（Highlights と同じく、元の Text の行と、行の中のバイト）である（ext.ViewKeyParams.Cursor。FR-412。API 0.41.0 で足した）。
	// どの中身で数えたかは Seq で見分ける。ほかの部品と、0.40.0 までの本体と、元の Text に当たる行が無い所では nil である。
	// nil なら位置が分からないものとして扱う。
	Cursor *ext.Position

	// respond と deferred は、Sync の知らせの応答の関数と、フックが Defer を呼んだかである（register.go）。
	respond  ViewKeyReply
	deferred bool
}

// ListEditor は、本体へ editor/list を送り、本体が持つ一覧（タブ、コマンド、キーの一覧、レジスターの履歴、ジャンプリスト）の 1 つを
// 問い合わせる（FR-107）。応答は、問い合わせた list の欄だけを埋めたものである。
// list が知らない種類なら、送らずにその誤りを返す。Edit と同じく、ループの上から呼ぶと ErrEditInHandler を返す。
func (s *Server) ListEditor(ctx context.Context, list ext.EditorListKind) (ext.EditorListResult, error) {
	p := ext.EditorListParams{List: list}
	if err := p.Validate(); err != nil {
		return ext.EditorListResult{}, err
	}
	return call[ext.EditorListResult](ctx, s, ext.MethodEditorList, p)
}

// Execute は、本体へ editor/execute を送り、キーの一覧のキーかコマンドを、利用者が打ったのと同じく実行させる。
// 本体は実行の前に応答する。p が ext.EditorExecuteParams.Validate を通らなければ、送らずにその誤りを返す。
// Edit と同じく、ループの上から呼ぶと ErrEditInHandler を返す。
func (s *Server) Execute(ctx context.Context, p ext.EditorExecuteParams) error {
	if err := p.Validate(); err != nil {
		return err
	}
	_, err := call[ext.EditorExecuteResult](ctx, s, ext.MethodEditorExecute, p)
	return err
}

// OnView は、ポップアップの利用者の操作の知らせを受け取ったときに呼ぶ関数を登録する。Serve の後に呼ぶと panic する。
// 他のフックと同じくループの上で呼ばれるので、f の中で本体の応答を待つ関数（OpenPopup など）をこの ctx で呼ぶと ErrEditInHandler になる。
// 応答を待たない UpdateView と CloseView は呼んでよい。
func (s *Server) OnView(f func(ctx context.Context, e *ViewEvent)) {
	s.mustNotStarted()
	s.onView = f
}

// viewNotification は、ポップアップの知らせ n を ViewEvent にして OnView のフックへ渡す。知らせでなければ何もしない。
func (s *Server) viewNotification(ctx context.Context, n *rpc.Notification) {
	var e ViewEvent
	var err error
	switch n.Method {
	case ext.MethodViewClosed:
		var p ext.ViewClosedParams
		err = decodeParams(n, &p)
		e = ViewEvent{Kind: ViewClosed, View: p.View}
	case ext.MethodViewSelect:
		var p ext.ViewSelectParams
		err = decodeParams(n, &p)
		e = ViewEvent{Kind: ViewSelected, View: p.View, Item: p.Item, Input: p.Input, Selection: p.Selection, Child: p.Child}
	case ext.MethodInputChange:
		var p ext.InputChangeParams
		err = decodeParams(n, &p)
		e = ViewEvent{Kind: ViewInputChanged, View: p.View, Item: p.Text, Seq: p.Seq, Child: p.Child}
	case ext.MethodViewKey:
		var p ext.ViewKeyParams
		err = decodeParams(n, &p)
		e = ViewEvent{
			Kind: ViewKey, View: p.View, Item: p.Item, Key: p.ID, Input: p.Input, Child: p.Child,
			Register: p.Register, Origin: p.Origin, Cursor: p.Cursor, Seq: p.Seq,
		}
	case ext.MethodViewExpand:
		var p ext.ViewExpandParams
		err = decodeParams(n, &p)
		e = ViewEvent{Kind: ViewExpanded, View: p.View, Item: p.Item, Expanded: p.Expanded, Child: p.Child}
	case ext.MethodViewChildSelect:
		var p ext.ViewChildSelectParams
		err = decodeParams(n, &p)
		e = ViewEvent{Kind: ViewChildSelected, View: p.View, Child: p.Child}
	case ext.MethodViewTabChange:
		var p ext.ViewTabChangeParams
		err = decodeParams(n, &p)
		e = ViewEvent{Kind: ViewTabChanged, View: p.View, Item: p.Path, Buffer: p.Buffer}
	default:
		return
	}
	if err != nil {
		s.logf("%v", err)
		return
	}
	if e.Kind == ViewClosed {
		// 拡張機能のフックより先に、閉じた部品に結びついた写しを外す（TextLog。FR-273）。
		s.viewClosed(e.View)
	}
	if s.onView != nil {
		s.hook("view hook", func() { s.onView(ctx, &e) })
	}
	if e.Kind == ViewClosed {
		// 本体は ID を使い回さないので、閉じた ID は覚えておかなくてよい（openView）。
		delete(s.views, e.View)
	}
}
