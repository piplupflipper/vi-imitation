package editor

import (
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/piplupflipper/vi-imitation/internal/config"
)

// popupCall は、Config.RunPopup が受けた呼び出しである。
type popupCall struct {
	from string
	argv []string
	dir  string
	opts PopupOptions
}

// popupRecorder は、Config.RunPopup の偽物である。受けた呼び出しを記録し、err を返す。
type popupRecorder struct {
	mu    sync.Mutex
	calls []popupCall
	err   error
}

func (r *popupRecorder) run(from string, argv []string, dir string, opts PopupOptions) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.calls = append(r.calls, popupCall{from: from, argv: slices.Clone(argv), dir: dir, opts: opts})
	return r.err
}

func (r *popupRecorder) list() []popupCall {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.calls)
}

// attachPaneHandover は、端末を子プロセスへ渡せ、端末多重化ソフトのペイン pane にいる client（識別子 2、作業ディレクトリ dir）を足す。
// pane が空なら、端末多重化ソフトの外の client である。
func (h *harness) attachPaneHandover(dir, pane string, files ...string) *handoverPeer {
	h.t.Helper()
	return h.attachHandoverInfo(ClientInfo{ID: 2, WorkDir: dir, Pane: pane, Files: files})
}

// attachHandoverInfo は、端末を子プロセスへ渡せる client を、info で h のエディタに足す。
func (h *harness) attachHandoverInfo(info ClientInfo) *handoverPeer {
	h.t.Helper()
	ho := &handoverTerm{exitTerm: &exitTerm{fakeTerm: newFakeTerm()}}
	h.peers = append(h.peers, ho.fakeTerm)
	if err := h.e.Attach(ho, info); err != nil {
		h.t.Fatalf("Attach = %v", err)
	}
	return &handoverPeer{peer: &peer{h: h, term: ho.exitTerm}, ho: ho}
}

// clientMessage は、識別子 id の client のメッセージの行を返す。
func (h *harness) clientMessage(id ClientID) string {
	var msg string
	h.e.do(func() { msg = h.clientMessageInLoop(id) })
	return msg
}

// clientMessageInLoop は、clientMessage の、イベントループの上（eventually の条件の中）で呼ぶ形である。
func (h *harness) clientMessageInLoop(id ClientID) string {
	return h.e.viewOf(h.e.findClient(id)).message.Text
}

// 端末多重化ソフトの中の client の :terminal.popup は、そのペインの上のポップアップで、:{range}! と同じシェルに -c でコマンドを渡し、
// :! と同じ作業ディレクトリ（client の作業ディレクトリ）で動かす。幅はファインダーの窓と同じ preview.windowWidthPercent である。
// 端末は子プロセスへ渡さず、エディタは止めない（続くキーをすぐ処理する）。
// 環境変数には Config.PopupEnv を足す（FR-343）。
//
// req: FR-168, FR-343
func TestTerminalPopup(t *testing.T) {
	t.Setenv("SHELL", "/bin/test-shell")
	dir := writeFiles(t, map[string]string{"a.txt": "abc\n", "b.txt": "xyz\n"})
	rec := &popupRecorder{}
	env := []string{"EDITOR=/opt/vi-imitation -remote", "VISUAL=/opt/vi-imitation -remote"}
	h := start(t, Config{WorkDir: dir, RunPopup: rec.run, PopupEnv: env}, "a.txt")
	b := h.attachPaneHandover(dir, "%5", filepath.Join(dir, "b.txt"))
	b.keys(":terminal.popup git log --oneline | head<CR>x")
	h.eventually("ポップアップの頼みと続くキー", func() bool {
		return len(rec.list()) == 1 && h.e.findPath(filepath.Join(dir, "b.txt")).buf.Text() == "yz"
	})
	got := rec.list()[0]
	// 環境変数には Config.PopupEnv（EDITOR などを -remote の vi-imitation にしたもの。FR-343）を足す。
	want := popupCall{from: "%5", argv: []string{"/bin/test-shell", "-c", "git log --oneline | head"}, dir: dir, opts: PopupOptions{Width: 90, Env: env}}
	if got.from != want.from || !slices.Equal(got.argv, want.argv) || got.dir != want.dir || got.opts.Width != want.opts.Width ||
		got.opts.Opened != nil || !slices.Equal(got.opts.Env, want.opts.Env) {
		t.Errorf("RunPopup = %+v, want %+v", got, want)
	}
	if log := b.ho.log(); len(log) != 0 {
		t.Errorf("端末を子プロセスへ渡した: %q", log)
	}
	if msg := h.clientMessage(2); msg != "" {
		t.Errorf("メッセージ = %q, want 空", msg)
	}
	h.e.do(func() {
		if h.e.shell != nil {
			t.Error("外部のコマンドの実行として持った")
		}
	})
	// 幅は設定 preview.windowWidthPercent に従う。
	b.keys(":option.set preview.windowWidthPercent 70<CR>:terminal.popup ls<CR>")
	h.eventually("2 回目の頼み", func() bool { return len(rec.list()) == 2 })
	if got := rec.list()[1]; got.opts.Width != 70 || got.argv[2] != "ls" {
		t.Errorf("2 回目の RunPopup = %+v", got)
	}
}

// 端末多重化ソフトの外の client（ペインを知らない）の :terminal.popup は、:! と同じく端末を子プロセスへ渡して動かし（同じ頼み、同じ問い）、
// 外で動かしたことを知らせない。Config.RunPopup は呼ばない。引数が無ければ E471 で、何も動かさない。
//
// req: FR-168
func TestTerminalPopupOutsideMux(t *testing.T) {
	dir := writeFiles(t, map[string]string{"a.txt": "abc\n", "b.txt": "xyz\n"})
	rec := &popupRecorder{}
	h := start(t, Config{WorkDir: dir, RunPopup: rec.run, ChildEnv: []string{"EDITOR=/bin/me"}}, "a.txt")
	b := h.attachPaneHandover(dir, "", filepath.Join(dir, "b.txt"))
	b.keys(":terminal.popup git log --oneline<CR>")
	j := b.job()
	if len(j.Commands) != 1 || j.Commands[0].Shell != "git log --oneline" || !j.Prompt {
		t.Errorf("頼み = %+v, want :! と同じ頼み", j)
	}
	if want := []string{"EDITOR=/bin/me", EnvClient + "=2"}; !slices.Equal(j.Env, want) {
		t.Errorf("Env = %q, want %q", j.Env, want)
	}
	b.reply(TerminalResult{ID: j.ID})
	h.eventually("実行の終わり", func() bool { return h.e.shell == nil })
	if msg := h.clientMessage(2); msg != "" {
		t.Errorf("メッセージ = %q, want 空（外で動かしたことを知らせない）", msg)
	}
	if calls := rec.list(); len(calls) != 0 {
		t.Errorf("外で RunPopup を呼んだ: %+v", calls)
	}

	b.keys(":terminal.popup<CR>")
	h.eventually("引数の無い誤り", func() bool { return strings.HasPrefix(h.clientMessageInLoop(2), "E471") })
	if j2, _ := b.ho.lastJob(); j2.ID != j.ID || len(rec.list()) != 0 {
		t.Errorf("引数が無いのに動かした")
	}
}

// 端末多重化ソフトのポップアップを開けない（herdr のポップアップが開いている mux.ErrPopupBusy が、server の開き直しの後も続いたなど）ときは、
// 誤りを、コマンドを打った client のメッセージの行に出す。:! へは切り替えない。
//
// req: FR-168
func TestTerminalPopupBusy(t *testing.T) {
	dir := writeFiles(t, map[string]string{"a.txt": "abc\n", "b.txt": "xyz\n"})
	rec := &popupRecorder{err: errors.New("mux: a popup is already open")}
	h := start(t, Config{WorkDir: dir, RunPopup: rec.run}, "a.txt")
	b := h.attachPaneHandover(dir, "wW:p7", filepath.Join(dir, "b.txt"))
	b.keys(":terminal.popup keifu-wt<CR>")
	h.eventually("誤りの知らせ", func() bool {
		return h.clientMessageInLoop(2) == "端末多重化ソフトのポップアップを開けません: mux: a popup is already open"
	})
	if log := b.ho.log(); len(log) != 0 {
		t.Errorf("開けないときに端末を子プロセスへ渡した: %q", log)
	}
}

// ポップアップを今開けない（Config.PopupReady が false。herdr app に mod が無いか古い）client の :terminal.popup は、
// 端末多重化ソフトの外と同じく :! と同じ経路で動かし、RunPopup を呼ばず、誤りも出さない。
// 中央のポップアップの部品も OpenPopup を呼ばずに、元の client の画面の中央に描き、誤りを出さない。
// PopupReady が true に変われば、どちらも端末多重化ソフトのポップアップに出す。PopupReady には client のペインを渡す。
//
// req: FR-326
func TestTerminalPopupNotReady(t *testing.T) {
	dir := writeFiles(t, map[string]string{"a.txt": "abc\n", "b.txt": "xyz\n"})
	rec := &popupRecorder{}
	var mu sync.Mutex
	ready := false
	var asked []string
	var calls muxCalls
	cfg := Config{WorkDir: dir, RunPopup: rec.run, Extensions: fakeSpecs(t), PopupReady: func(from string) bool {
		mu.Lock()
		defer mu.Unlock()
		asked = append(asked, from)
		return ready
	}}
	calls.config(&cfg)
	h := start(t, cfg, "a.txt")
	b := h.attachPaneHandover(dir, "t7", filepath.Join(dir, "b.txt"))
	message := func() string {
		var msg string
		h.e.do(func() { msg = h.e.viewOf(h.e.findClient(2)).message.Text })
		return msg
	}
	b.keys(":terminal.popup git log --oneline<CR>")
	j := b.job()
	if len(j.Commands) != 1 || j.Commands[0].Shell != "git log --oneline" {
		t.Errorf("頼み = %+v, want :! と同じ頼み", j)
	}
	b.reply(TerminalResult{ID: j.ID})
	h.eventually("実行の終わり", func() bool { return h.e.shell == nil })
	if msg := message(); msg != "" {
		t.Errorf("メッセージ = %q, want 空", msg)
	}

	b.keys(":fake.popup list<CR>")
	h.eventually("元の client の画面のポップアップ", func() bool { return strings.Contains(b.term.screen(), "close me") })
	h.settle()
	calls.mu.Lock()
	n := len(calls.popups)
	calls.mu.Unlock()
	if n != 0 || len(rec.list()) != 0 {
		t.Errorf("開けないのに OpenPopup（%d 回）か RunPopup（%+v）を呼んだ", n, rec.list())
	}
	if msg := message(); strings.Contains(msg, "端末多重化ソフト") {
		t.Errorf("メッセージ = %q, want 端末多重化ソフトのポップアップの誤りを出さない", msg)
	}
	b.keys("<Esc>")
	h.eventually("ポップアップを閉じる", func() bool { return h.e.viewOf(h.e.findClient(2)).float == nil })

	mu.Lock()
	ready = true
	mu.Unlock()
	b.keys(":terminal.popup ls<CR>")
	h.eventually("開けるようになった後の頼み", func() bool { return len(rec.list()) == 1 })
	b.keys(":fake.popup list<CR>")
	h.eventually("開けるようになった後の OpenPopup", func() bool { _, ok := calls.last(false); return ok })
	mu.Lock()
	defer mu.Unlock()
	if len(asked) < 4 || slices.ContainsFunc(asked, func(p string) bool { return p != "t7" }) {
		t.Errorf("PopupReady の引数 = %q, want client のペイン t7 で 4 回以上", asked)
	}
}

// Config.RunPopupWaits（herdr app）なら、窓が開いてから（PopupOptions.Opened が閉じてから）RunPopup が戻る（窓のコマンドが終わる）まで、
// :terminal.popup を打った client の端末のキーを編集に使わずに捨て、窓を押すよう案内する。窓が開く前（ほかの窓を待つ間）は捨てない。
// ほかの client のキーは使う。戻ったら、その client のキーを使う。<C-c> は、捨てるのをやめて、このペインのキーを使うように戻す。
//
// req: FR-325
func TestTerminalPopupHoldsKeys(t *testing.T) {
	dir := writeFiles(t, map[string]string{"a.txt": "abc\n", "b.txt": "w\nx\ny\nz\n"})
	release := make(chan struct{}, 4)
	open := make(chan struct{}, 4)
	var mu sync.Mutex
	runs := 0
	run := func(_ string, _ []string, _ string, opts PopupOptions) error {
		mu.Lock()
		runs++
		mu.Unlock()
		<-open
		if opts.Opened != nil {
			close(opts.Opened)
		}
		<-release
		return nil
	}
	h := start(t, Config{WorkDir: dir, RunPopup: run, RunPopupWaits: true}, "a.txt")
	b := h.attachPaneHandover(dir, "t7", filepath.Join(dir, "b.txt"))
	message := func() string {
		var msg string
		h.e.do(func() { msg = h.e.viewOf(h.e.findClient(2)).message.Text })
		return msg
	}
	text := func() string { return h.e.findPath(filepath.Join(dir, "b.txt")).buf.Text() }

	b.keys(":terminal.popup lazygit<CR>")
	h.eventually("RunPopup", func() bool { mu.Lock(); defer mu.Unlock(); return runs == 1 })
	// 窓が開く前のキーは使う。
	b.keys("dd")
	h.eventually("窓が開く前の編集", func() bool { return text() == "x\ny\nz" })
	if msg := message(); msg == popupHoldMessage {
		t.Errorf("窓が開く前に、窓を押す案内を出した")
	}
	open <- struct{}{}
	h.eventually("窓が開いた後の案内", func() bool { return h.e.viewOf(h.e.findClient(2)).message.Text == popupHoldMessage })
	b.keys("jddq")
	h.settle()
	if got := text(); got != "x\ny\nz" {
		t.Errorf("窓が開いている間にバッファが変わった: %q", got)
	}
	if msg := message(); msg != popupHoldMessage {
		t.Errorf("メッセージ = %q, want 窓を押す案内", msg)
	}
	// ほかの client のキーは使う。
	h.keys("x")
	h.eventually("ほかの client の編集", func() bool { return h.e.findPath(filepath.Join(dir, "a.txt")).buf.Text() == "bc" })

	// 窓のコマンドが終わったら、このペインのキーを使う。
	release <- struct{}{}
	h.eventually("案内が消える", func() bool { return h.e.viewOf(h.e.findClient(2)).message.Text == "" })
	b.keys("dd")
	h.eventually("終わった後の編集", func() bool { return text() == "y\nz" })

	// <C-c> は、捨てるのをやめる。
	b.keys(":terminal.popup lazygit<CR>")
	h.eventually("2 回目の RunPopup", func() bool { mu.Lock(); defer mu.Unlock(); return runs == 2 })
	open <- struct{}{}
	h.eventually("2 回目の窓の案内", func() bool { return h.e.viewOf(h.e.findClient(2)).message.Text == popupHoldMessage })
	b.keys("dd")
	h.settle()
	if got := text(); got != "y\nz" {
		t.Errorf("窓が開いている間にバッファが変わった: %q", got)
	}
	b.keys("<C-c>dd")
	h.eventually("<C-c> の後の編集", func() bool { return text() == "z" })
	release <- struct{}{}
}

// rawTerm は、生の入力（RawInputter）を扱える偽の client の端末である。SetRawInput の呼び出しを順に記録する。
type rawTerm struct {
	*exitTerm
	modesMu sync.Mutex
	modes   []bool
}

func (r *rawTerm) RawInputs() bool { return true }

func (r *rawTerm) SetRawInput(on bool) {
	r.modesMu.Lock()
	defer r.modesMu.Unlock()
	r.modes = append(r.modes, on)
}

func (r *rawTerm) modeList() []bool {
	r.modesMu.Lock()
	defer r.modesMu.Unlock()
	return slices.Clone(r.modes)
}

// relaySink は、中継へ送った生の入力を溜める偽物である。
type relaySink struct {
	mu  sync.Mutex
	buf []byte
}

func (s *relaySink) send(b []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.buf = append(s.buf, b...)
}

func (s *relaySink) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return string(s.buf)
}

// Config.RunPopupWaits（herdr app）で、打った client が生の入力を扱えれば、RunPopup に PopupOptions.Relay を渡す（#517）。
// 中継が繋いだら（Relay を送り先で呼んだら）、窓が開く前でも、その client の端末に生の入力を頼み、届いた生の入力をそのまま中継へ送る
// （<Esc>、<C-c>、矢印、貼り付けの括弧付きの入力も、解読せずに届く）。その間、解読したキー（切り替わる前に届いたもの）は捨て、<C-c> でも戻らない。
// 窓のコマンドが終わったら（RunPopup が戻ったら）解読に戻し、キーを編集に使う。
// 中継が切れたら（Relay を nil で呼んだら）、RunPopup が戻るのを待たずに解読に戻し、キーを編集に使う。
// 中継が繋がなければ、今までどおりキーを捨てて窓を押す案内を出す。
//
// req: FR-356
func TestTerminalPopupRelay(t *testing.T) {
	dir := writeFiles(t, map[string]string{"a.txt": "abc\n", "b.txt": "w\nx\ny\nz\n"})
	type started struct {
		relay  func(func([]byte))
		opened chan struct{}
	}
	runs := make(chan started, 4)
	release := make(chan struct{}, 4)
	run := func(_ string, _ []string, _ string, opts PopupOptions) error {
		runs <- started{relay: opts.Relay, opened: opts.Opened}
		<-release
		return nil
	}
	h := start(t, Config{WorkDir: dir, RunPopup: run, RunPopupWaits: true}, "a.txt")
	rt := &rawTerm{exitTerm: &exitTerm{fakeTerm: newFakeTerm()}}
	h.peers = append(h.peers, rt.fakeTerm)
	if err := h.e.Attach(rt, ClientInfo{ID: 2, WorkDir: dir, Pane: "t7", Files: []string{filepath.Join(dir, "b.txt")}}); err != nil {
		t.Fatalf("Attach = %v", err)
	}
	b := &peer{h: h, term: rt.exitTerm}
	message := func() string {
		var msg string
		h.e.do(func() { msg = h.e.viewOf(h.e.findClient(2)).message.Text })
		return msg
	}
	text := func() string { return h.e.findPath(filepath.Join(dir, "b.txt")).buf.Text() }
	// msgIs は、イベントループの上（eventually の中）で、client 2 のメッセージが want かを返す。
	msgIs := func(want string) func() bool {
		return func() bool { return h.e.viewOf(h.e.findClient(2)).message.Text == want }
	}
	// rawMouse は、client 2 の端末に最後に描いた画面が、マウスの報告を求めているかを返す。
	rawMouse := func() bool {
		rt.mu.Lock()
		defer rt.mu.Unlock()
		return rt.last.Mouse
	}
	b.keys(":option.set mouse.enabled true<CR>")
	h.eventually("マウスの報告を求めた画面", rawMouse)

	b.keys(":terminal.popup lazygit<CR>")
	var s started
	select {
	case s = <-runs:
	case <-time.After(5 * time.Second):
		t.Fatal("RunPopup が呼ばれない")
	}
	if s.relay == nil {
		t.Fatal("生の入力を扱える client なのに、PopupOptions.Relay が無い")
	}
	sink := &relaySink{}
	// 窓が開く前に中継が繋いだ。
	s.relay(sink.send)
	h.eventually("生の入力の頼み", func() bool { return slices.Equal(rt.modeList(), []bool{true}) })
	h.eventually("中継の案内", msgIs(popupRelayMessage))
	// 中継へ回している間は、この client の端末にマウスの報告を求めない（PR #518 のレビューの必須）。
	h.eventually("マウスの報告を止めた画面", func() bool { return !rawMouse() })
	raw := "jdd\x1b\x03\x1b[A\x1b[200~p\r\nq\x1b[201~"
	rt.in <- TermEvent{Raw: raw}
	h.eventually("中継へ届いた生の入力", func() bool { return sink.String() == raw })
	// 生の入力に切り替わる前に解読したキーは捨てる。<C-c> でも戻らない。
	b.keys("dd<C-c>dd")
	close(s.opened)
	h.settle()
	if got := text(); got != "w\nx\ny\nz" {
		t.Errorf("中継が繋いでいる間にバッファが変わった: %q", got)
	}
	if msg := message(); msg != popupRelayMessage {
		t.Errorf("窓が開いた後のメッセージ = %q, want 中継の案内", msg)
	}
	// 窓のコマンドが終わったら、解読に戻してキーを使う。
	release <- struct{}{}
	h.eventually("解読に戻す頼み", func() bool { return slices.Equal(rt.modeList(), []bool{true, false}) })
	h.eventually("案内が消える", msgIs(""))
	h.eventually("マウスの報告を設定どおりに求め直した画面", rawMouse)
	b.keys("dd")
	h.eventually("終わった後の編集", func() bool { return text() == "x\ny\nz" })
	// 終わった後に届いた生の入力は、中継へ送らない。
	rt.in <- TermEvent{Raw: "zz"}
	h.settle()
	if got := sink.String(); got != raw {
		t.Errorf("終わった後に中継へ送った: %q", got)
	}

	// 窓が開いた後に中継が繋ぐまでは、キーを捨てて窓を押す案内を出す。中継が切れたら、RunPopup が戻る前でもキーを使う。
	b.keys(":terminal.popup lazygit<CR>")
	select {
	case s = <-runs:
	case <-time.After(5 * time.Second):
		t.Fatal("2 回目の RunPopup が呼ばれない")
	}
	close(s.opened)
	h.eventually("窓が開いた後の案内", msgIs(popupHoldMessage))
	b.keys("dd")
	h.settle()
	if got := text(); got != "x\ny\nz" {
		t.Errorf("中継が繋ぐ前の窓が開いている間にバッファが変わった: %q", got)
	}
	s.relay(sink.send)
	h.eventually("2 回目の中継の案内", msgIs(popupRelayMessage))
	s.relay(nil)
	h.eventually("中継が切れた後の頼み", func() bool { return slices.Equal(rt.modeList(), []bool{true, false, true, false}) })
	h.eventually("中継が切れた後に案内が消える", msgIs(""))
	b.keys("dd")
	h.eventually("中継が切れた後の編集", func() bool { return text() == "y\nz" })
	release <- struct{}{}
	h.settle()
	if got := rt.modeList(); len(got) != 4 {
		t.Errorf("RunPopup が戻った後に、また頼んだ: %v", got)
	}
}

// :terminal.popup の窓（Config.RunPopupWaits）の中の -remote（FR-342）は、窓が開いた知らせと、中継が繋いだ知らせより先に届くことがある。
// 先に届いても、-remote の知らせを窓の案内で上書きせず、窓のコマンドが終わった後も残す（#1066）。キーは、窓のコマンドが終わるまで捨てる。
// -remote で移っていない次の窓では、案内を出す。
//
// req: FR-342
func TestTerminalPopupKeepsRemoteMessage(t *testing.T) {
	dir := writeFiles(t, map[string]string{"a.txt": "abc\n", "b.txt": "w\nx\n"})
	runs := make(chan PopupOptions, 4)
	release := make(chan struct{}, 4)
	run := func(_ string, _ []string, _ string, opts PopupOptions) error {
		runs <- opts
		<-release
		return nil
	}
	h := start(t, Config{WorkDir: dir, RunPopup: run, RunPopupWaits: true}, "a.txt")
	file := filepath.Join(dir, "b.txt")
	rt := &rawTerm{exitTerm: &exitTerm{fakeTerm: newFakeTerm()}}
	h.peers = append(h.peers, rt.fakeTerm)
	if err := h.e.Attach(rt, ClientInfo{ID: 2, WorkDir: dir, Pane: "t7", Files: []string{file}}); err != nil {
		t.Fatalf("Attach = %v", err)
	}
	b := &peer{h: h, term: rt.exitTerm}
	popup := func() PopupOptions {
		t.Helper()
		b.keys(":terminal.popup lazygit<CR>")
		select {
		case opts := <-runs:
			return opts
		case <-time.After(5 * time.Second):
			t.Fatal("RunPopup が呼ばれない")
			return PopupOptions{}
		}
	}
	// held は、イベントループの上（eventually の中）で、client 2 のキーを捨てているかを返す。
	held := func() bool { return h.e.findClient(2).popupHold != 0 }

	const want = "-remote で b.txt を開きました"
	for _, tt := range []struct {
		name  string
		begin func(PopupOptions)
	}{
		{"窓が開いた知らせ", func(opts PopupOptions) { close(opts.Opened) }},
		{"中継が繋いだ知らせ", func(opts PopupOptions) { opts.Relay(func([]byte) {}) }},
	} {
		opts := popup()
		err := h.e.Attach(&exitTerm{fakeTerm: newFakeTerm()}, ClientInfo{ID: 3, WorkDir: dir, Pane: "t7", Files: []string{file}, Remote: true})
		if !errors.Is(err, ErrHandedOver) {
			t.Fatalf("%s: -remote の Attach = %v, want ErrHandedOver", tt.name, err)
		}
		tt.begin(opts)
		h.eventually(tt.name+"の処理", held)
		if msg := h.clientMessage(2); msg != want {
			t.Errorf("%sの後のメッセージ = %q, want %q", tt.name, msg, want)
		}
		release <- struct{}{}
		h.eventually("窓のコマンドの終わり", func() bool { return !held() })
		if msg := h.clientMessage(2); msg != want {
			t.Errorf("%sの後に窓のコマンドが終わった後のメッセージ = %q, want %q", tt.name, msg, want)
		}
	}

	close(popup().Opened)
	h.eventually("次の窓の案内", func() bool { return h.clientMessageInLoop(2) == popupHoldMessage })
	release <- struct{}{}
}

// キーに { "command": "terminal.popup", "args": ... } で割り当てると、コマンドラインを出さずに同じくポップアップで動かす（FR-154）。
// マクロに記録した :terminal.popup は、再生でもポップアップを開き、ポップアップの終わりを待たずに再生の残りを続ける。
//
// req: FR-168
func TestTerminalPopupKeymapAndMacro(t *testing.T) {
	t.Setenv("SHELL", "/bin/sh")
	dir := writeFiles(t, map[string]string{"a.txt": "abc\n", "b.txt": "uvwxyz\n"})
	rec := &popupRecorder{}
	h := start(t, Config{
		WorkDir: dir, RunPopup: rec.run,
		KeymapCommands: map[string]map[string]config.KeymapCommand{
			"normal": {"<Leader>gk": {Name: "terminal.popup", Args: "keifu-wt"}},
		},
	}, "a.txt")
	if msg := h.message(); msg != "" {
		t.Fatalf("起動の message = %q", msg)
	}
	b := h.attachPaneHandover(dir, "%5", filepath.Join(dir, "b.txt"))
	b.keys("<Space>gk")
	h.eventually("キーの頼み", func() bool { return len(rec.list()) == 1 })
	if got := rec.list()[0]; got.from != "%5" || !slices.Equal(got.argv, []string{"/bin/sh", "-c", "keifu-wt"}) {
		t.Errorf("RunPopup = %+v", got)
	}

	b.keys("qa:terminal.popup true<CR>xq")
	h.eventually("記録の中の頼み", func() bool { return len(rec.list()) == 2 })
	b.keys("2@a")
	h.eventually("再生の残り", func() bool {
		return len(rec.list()) == 4 && h.e.findPath(filepath.Join(dir, "b.txt")).buf.Text() == "xyz"
	})
	if log := b.ho.log(); len(log) != 0 {
		t.Errorf("端末を子プロセスへ渡した: %q", log)
	}
}
