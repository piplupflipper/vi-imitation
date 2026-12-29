package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"sync"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/ext/server"
)

// 拡張機能の状態と、本体とのやり取り。
//
// 開いた木（pane/open の部品）ごとに tree を持つ。本体からの知らせ（OnView）は ext/server のループの上で呼ばれるので、
// そこでは木の列に操作を積むだけにする（tree.post）。

// paneSize は、分割したペインの大きさ（元のペインの幅に対する百分率）である（仮。ext.PaneOpenParams.Size）。
const paneSize = 30

// popupKey の ID（manifest.json の contributes.popupKeys）。filer.open は action が select なので、本体は view/key を送らない。
const (
	keyClose         = "filer.close"
	keyToggleIgnored = "filer.toggleIgnored"
)

// filer は、拡張機能 1 つの状態である。
type filer struct {
	srv *server.Server
	// ctx は、拡張機能が終わるまで続く ctx である。本体へのリクエスト（OpenPane など）はループの外からこの ctx で送る。
	ctx context.Context

	// commands は、コマンドを届いた順に 1 つずつ処理する列である。ハンドラーは届いた順に呼ばれるので（ext/server のループ）、その中で積む。
	//
	//   - コマンドごとに goroutine を始めると、始めた順に動くとは限らない。利用者がやめた 1 回目が、2 回目の開いた木を閉じ、
	//     続けて打ったキーが元のバッファを編集する（#791）
	//   - 開きかけの木（pane/open の応答を待っている木）は f.trees にまだ無いので、その間に次の toggle が f.trees を見ると、
	//     開いた木が無いと見てもう 1 つ開いてしまう（#316）。次の toggle は、前の toggle が開き終えてから、その木を閉じる
	//
	// cmd/vi-imitation-ext-dap の debug.toggleUI（pane.toggle）が、開け閉めを 1 つの列で順に動かすのと同じ形である。
	commands *serial

	mu    sync.Mutex
	trees map[ext.ViewID]*tree
	// early は、OpenPane の応答より先に届いた、まだ木に結び付けていない部品の知らせである。
	// ext/server は応答を待っている goroutine へ、知らせをループへ渡すので、応答と知らせの順は保たれない（cmd/vi-imitation-ext-finder と同じ）。
	early map[ext.ViewID][]viewEvent
	// closed は、この拡張機能が view/close で閉じた部品の ID である。閉じた後に届いた知らせを early に溜めないために覚える。
	closed map[ext.ViewID]bool
}

// viewEvent は、本体からの部品の知らせと、その応答の関数の組である。
// reply は、再生中の選択（view/selectSync）の応答の関数で、ほかでは nil である。選んだファイルを開き終えてから（tree.choose）呼ぶ。
type viewEvent struct {
	server.ViewEvent
	reply server.ViewKeyReply
}

// newFiler は、拡張機能を作り、コマンドと知らせのハンドラーを登録する。
func newFiler(ctx context.Context) *filer {
	f := &filer{
		srv: server.New(), ctx: ctx, commands: newSerial(),
		trees: map[ext.ViewID]*tree{}, early: map[ext.ViewID][]viewEvent{}, closed: map[ext.ViewID]bool{},
	}
	go f.commands.run()
	for id, split := range map[string]bool{"filer.popup": false, "filer.pane": true} {
		f.srv.CommandAsync(id, func(_ context.Context, _ *server.Buffer, p *ext.CommandExecuteParams, reply func(ext.CommandExecuteResult, error)) {
			if err := noArgs(p); err != nil {
				_ = f.srv.ShowMessage(ext.MessageError, err.Error())
				reply(ext.CommandExecuteResult{}, nil)
				return
			}
			// 再生中（sync）は、木を開いてから応答する。本体は応答を待つ間に pane/open を処理して中央のポップアップへフォーカスを移し、
			// 再生の残りのキーをポップアップへ渡す（cmd/vi-imitation-ext-finder と同じ。PR #249 のレビューの必須 2）。
			// 宣言ファイルの opens に window を書いた filer.popup では、再生中でなくても true である（ext.OpensWindow）。
			replay, token := p.Sync, p.WindowToken
			if !replay {
				reply(ext.CommandExecuteResult{OK: true}, nil)
			}
			f.commands.post(func() {
				err := f.toggle(split, token)
				if err != nil {
					_ = f.srv.ShowMessage(ext.MessageError, err.Error())
				}
				if replay {
					reply(ext.CommandExecuteResult{OK: err == nil}, nil)
				}
				// 利用者がやめたコマンドの木は、本体が出さずに、応答の後に view/closed を送る。それを処理してから次のコマンドに進む。
				// 進むのが先だと、次の toggle は、出ていない木を閉じて終わる。
				_ = f.srv.Settle(f.ctx)
			})
		})
	}
	f.srv.OnView(f.onView)
	return f
}

// noArgs は、コマンドラインから引数を付けて呼ばれたら誤りを返す（ext の doc の「引数を取らないコマンド」）。
func noArgs(p *ext.CommandExecuteParams) error {
	if len(p.Args) == 0 {
		return nil
	}
	var a struct{ Text string }
	if err := json.Unmarshal(p.Args, &a); err == nil && a.Text != "" {
		return fmt.Errorf("%s は引数を取りません", p.ID)
	}
	return nil
}

// toggle は、filer.popup（split が false）と filer.pane（true）の中身である。同じコマンドで開いた木があれば閉じ、無ければ開く
// （neo-tree の toggle。オーナーの nvim の <leader>e と <leader>E は toggle = true）。f.commands の列で呼ぶ。
// 前の toggle が開いている最中（pane/open の応答を待っている間）に届いたコマンドは、開き終えてから、その木を閉じる。
// 開いている最中の木を数えて閉じに回る形にしないのは、応答を受ける前は部品の ID が分からず、view/close を送れないためである。
// token は、コマンドの番号札である（ext.PaneOpenParams.WindowToken）。
//
// 閉じたときは、本体が view/close を処理し終えるのを待ってから戻る。本体は、応答と通知を、送った順に処理するとは限らない。
// command/execute の応答が先に処理されると、本体は、木を閉じたのでなく、窓が開かなかったものとして、続けて打ったキーを捨てる。
//
// req: FR-105
func (f *filer) toggle(split bool, token string) error {
	f.mu.Lock()
	var open []*tree
	for id, t := range f.trees {
		if t.split == split {
			open = append(open, t)
			delete(f.trees, id)
			f.closed[id] = true
		}
	}
	f.mu.Unlock()
	if len(open) > 0 {
		for _, t := range open {
			t.end()
			_ = f.srv.CloseView(t.view)
		}
		_ = f.srv.Settle(f.ctx)
		return nil
	}
	return f.open(split, token)
}

// open は、操作中の client の作業ディレクトリを根にした木を、カーソルのあるファイルの場所まで開いて、pane/open で出す。
// split が false なら中央のポップアップに出し、選んだら閉じさせる。true なら分割したペインに出す。
// 分割したペインにも closeOnSelect を付けるのは、端末多重化ソフトの外とペインを開けなかったときに、本体が代わりに出す中央のポップアップを
// 選んだら閉じさせるためである（分割したペインは選んでも閉じない。ext.PaneOpenParams.CloseOnSelect）。
//
// req: FR-105, FR-147
func (f *filer) open(split bool, token string) error {
	st, err := f.srv.EditorState(f.ctx)
	if err != nil {
		return fmt.Errorf("ファイラを開けません: %w", err)
	}
	root := st.WorkDir
	if root == "" {
		if root, err = os.Getwd(); err != nil {
			return fmt.Errorf("ファイラを開けません: %w", err)
		}
	}
	current := ""
	for _, b := range st.Buffers {
		if b.Buffer == st.Buffer {
			current = b.Path
		}
	}
	t := newTree(f, root, split)
	t.ensure(t.root)
	cursor, opened := t.reveal(current)
	force := map[string]bool{}
	for _, d := range opened {
		force[d] = true
	}
	p := ext.PaneOpenParams{Component: t.component(cursor, force), CloseOnSelect: true, Focus: true, Size: paneSize, WindowToken: token}
	if !split {
		p.Placement = ext.PaneCenter
	}
	r, err := f.srv.OpenPane(f.ctx, p)
	if err != nil {
		t.cancel()
		return fmt.Errorf("ファイラを開けません: %w", err)
	}
	f.register(t, r.View)
	return nil
}

// register は、開いた木 t に部品の ID id を結び付け、木の goroutine を始める。応答より先に届いていた知らせを、届いた順に渡す。
func (f *filer) register(t *tree, id ext.ViewID) {
	f.mu.Lock()
	defer f.mu.Unlock()
	t.view = id
	evs := f.early[id]
	delete(f.early, id)
	f.trees[id] = t
	t.start()
	for _, e := range evs {
		f.dispatch(t, e)
	}
}

// closeAll は、コマンドの列と、すべての木の goroutine と子プロセスを止める。
func (f *filer) closeAll() {
	f.commands.stop()
	f.mu.Lock()
	defer f.mu.Unlock()
	for id, t := range f.trees {
		t.end()
		delete(f.trees, id)
	}
}

// onView は、本体からの部品の知らせを、その木の列に積む。ループの上で呼ばれるので、重い処理はしない。
func (f *filer) onView(_ context.Context, e *server.ViewEvent) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.closed[e.View] {
		return
	}
	ev := viewEvent{ViewEvent: *e}
	if e.Kind == server.ViewSelected {
		// 再生中（view/selectSync）は、開き終えてから応答する。応答の前に戻ると、本体は続くキーを、ファイルを開く前のタブで再生する（#697）。
		ev.reply = e.Defer()
	}
	t := f.trees[e.View]
	if t == nil {
		f.early[e.View] = append(f.early[e.View], ev)
		return
	}
	f.dispatch(t, ev)
}

// dispatch は、知らせ e を木 t の操作にして列に積む。f.mu を持って呼ぶ。
func (f *filer) dispatch(t *tree, e viewEvent) {
	switch e.Kind {
	case server.ViewClosed:
		delete(f.trees, t.view)
		t.end()
	case server.ViewExpanded:
		t.post(func() { t.expand(e.Item, e.Expanded) })
	case server.ViewSelected:
		// 読み込みの列（post）に積まない（tree の doc の goroutine）。
		t.opens.post(func() { t.choose(e.Item, e.reply) })
	case server.ViewKey:
		switch e.Key {
		case keyClose:
			t.post(func() { t.collapse(e.Item) })
		case keyToggleIgnored:
			t.post(t.toggleIgnored)
		}
	case server.ViewTabChanged:
		if t.split {
			t.post(func() { t.follow(e.Item) })
		}
	case server.ViewInputChanged, server.ViewChildSelected:
	}
}
