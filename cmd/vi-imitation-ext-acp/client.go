package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/ext/server"
)

// コマンドの ID。宣言ファイル manifest.json の contributes.commands と揃える（基本設計 6.5。名前は仮）。
const (
	cmdPrompt = "acp.prompt"
	cmdAsk    = "acp.ask"
	cmdCancel = "acp.cancel"
	cmdShow   = "acp.show"
)

// minAPIVersion は、この拡張機能が要る本体の拡張機能 API の版である。返答のペイン（ext.ViewConsole。0.22.0）、
// 書き足し（view/append。0.20.0）、質問の入力の行（input/ask。0.21.0）を使う。
// 古い本体では、別の形に代えずに、コマンドを断る（基本設計 1.4 の「古い本体での標準の拡張機能」）。
const minAPIVersion = "0.22.0"

// envMCPSocket は、本体が拡張機能へ MCP のソケットのパスを渡す環境変数の名前である（基本設計 6.2。仮）。
// MCP の中継コマンド（cmd/vi-imitation-mcp-bridge）が読む名前と同じにする。
// 本体（internal/editor）が起動ごとにパスを決め、MCP の拡張機能はそのパスで待ち受ける。
const envMCPSocket = ext.EnvMCPSocket

// mcpBridgeName は、MCP の中継コマンドの実行ファイルの名前である。
const mcpBridgeName = "vi-imitation-mcp-bridge"

// mcpServerName は、session/new で渡す MCP サーバーの名前である（仮）。
const mcpServerName = "vi-imitation"

// clientName は、initialize の clientInfo の name である。
const clientName = "vi-imitation"

// settings は、利用者の設定のうち、この拡張機能に向けた部分（initialize の settings）である。項目の名前は仮である。
//
//	{
//	  "agent": { "command": "my-acp-agent", "args": ["--acp"], "env": { "KEY": "value" } },
//	  "ask": { "prompt": "これは何をしている？" },
//	  "mcpBridge": "/opt/vi-imitation/vi-imitation-mcp-bridge"
//	}
//
// agent.command には既定の値が無い。省くと acp.prompt と acp.ask は失敗し、設定を求めるメッセージを出す。
// ask.prompt は、acp.ask の入力の行の初めの中身（定型文）である。
// mcpBridge は MCP の中継コマンドの絶対パスで、省くと mcpBridgePath の規則で探す。
type settings struct {
	Agent     agentConfig `json:"agent"`
	Ask       askSettings `json:"ask"`
	MCPBridge string      `json:"mcpBridge,omitempty"`
}

// timeouts は、待つ時間の上限である。値は仮で、テストが短くする。
type timeouts struct {
	// start は、エージェントの起動から session/new の応答までを待つ時間である。
	start time.Duration
	// request は、fs/* の処理と、ペインを開く処理と、選択範囲の問い合わせで、本体の応答と複製を待つ時間である。
	request time.Duration
	// stopGrace は、エージェントを終わらせるときの、標準入力を閉じてから SIGTERM まで、SIGTERM から SIGKILL まで、
	// SIGKILL から待つのをやめるまでの、それぞれの猶予である（agentProcess.stop）。
	// 本体は shutdown を送ってから期限（仮に 3 秒。internal/exthost の DefaultShutdownTimeout。基本設計 5.2）を過ぎると
	// 拡張機能のプロセスグループへ SIGTERM を送るので、3 倍してもその期限より短くする。
	stopGrace time.Duration
	// cancel は、acp.cancel で session/cancel を送ってから、エージェントがプロンプトに応答するのを待つ時間である。
	// 過ぎたら、取り消しに応じないエージェントとして止め、プロンプトを終える（次に送るときに起動し直す）。
	cancel time.Duration
}

func defaultTimeouts() timeouts {
	return timeouts{start: 60 * time.Second, request: 30 * time.Second, stopGrace: 800 * time.Millisecond, cancel: 5 * time.Second}
}

// client は、ACP の拡張機能の状態である。ACP のクライアントとして、設定のエージェントを子プロセスで起動して話す。
// 会話（エージェントのプロセス、セッション、返答のペイン）は conversation が持つ。
//
// 状態は、会話のものも含めて mu で守る。Server のループ（コマンドのハンドラーとフック）、プロンプトの goroutine、
// エージェントとの接続の goroutine（lineConn）の 3 つから触る。mu を持ったまま、応答を待つ処理を行わない。
//
// エージェントは会話の最初の 1 件で起動し、異常終了したら次の 1 件で起動し直す。
type client struct {
	srv      *server.Server
	settings settings
	timeouts timeouts
	logger   *log.Logger
	// unopened は、開いていないファイルへの fs/write_text_file の書き方である（#43 の裁定 3 の A で、本体にバッファとして開かせる。unopenedFileWriter）。
	unopened unopenedFileWriter
	// getenv と executable は、環境変数と自分の実行ファイルのパスを得る関数である。テストが差し替える。
	getenv     func(string) string
	executable func() (string, error)
	// work は acp.prompt の会話、question は acp.ask の会話である。作った後は変えない。
	work, question *conversation
	// oldHost は、本体の拡張機能 API の版が minAPIVersion より古いときの、その版である。古くなければ空である。
	oldHost string
	// askOpened は、最後に届いた acp.ask が、問いを本体に渡し終えるか、断ると閉じるチャネルである。ハンドラー（ループの上）だけが使う。
	askOpened chan struct{}

	mu sync.Mutex
	// last は、最後に送った会話である。まだ送っていなければ nil である。
	last *conversation
	// asking は、acp.ask が質問の入力を待っている問いである。待っていなければ nil である。
	asking *askInput
	// unsent は、入力の行で受けたが、質問の会話が処理中で送れなかった質問である。次の acp.ask の入力の行に入れる。
	unsent string
	// paths は、開いているバッファのパスから番号への対応である（基本設計 6.7 のバッファのパス）。
	paths    map[string]ext.BufferID
	shutdown bool
	// cwd は、拡張機能の作業ディレクトリ（本体のもの。基本設計 5.1）である。エージェントのプロセスをここで起動する。
	cwd string
}

func newClient() *client {
	c := &client{
		timeouts:   defaultTimeouts(),
		logger:     log.New(os.Stderr, "vi-imitation-ext-acp: ", log.LstdFlags),
		getenv:     os.Getenv,
		executable: os.Executable,
		paths:      make(map[string]ext.BufferID),
		askOpened:  make(chan struct{}),
	}
	close(c.askOpened)
	c.unopened = openAsBuffer{c: c}
	c.srv = c.newServer()
	c.work = newConversation(c, cmdPrompt, "プロンプト", "エージェント", "> ", false)
	c.question = newConversation(c, cmdAsk, "質問", "エージェントへの質問（読み取りだけ）", "質問> ", true)
	return c
}

// newServer は、コマンドとフックを登録した Server を作る。
func (c *client) newServer() *server.Server {
	s := server.New()
	s.ErrorLog = c.logger
	s.OnInitialize(c.onInitialize)
	s.OnBufferOpen(c.onBufferOpen)
	s.OnBufferClose(c.onBufferClose)
	s.OnView(c.onView)
	s.Command(cmdPrompt, c.supported(c.prompt))
	s.CommandAsync(cmdAsk, c.ask)
	s.Command(cmdCancel, c.noArgs(cmdCancel, c.cancel))
	s.Command(cmdShow, c.supported(c.noArgs(cmdShow, c.show)))
	s.OnShutdown(func(context.Context, *server.ShutdownEvent) { c.stop() })
	return s
}

func (c *client) onInitialize(_ context.Context, e *server.InitializeEvent) error {
	if wd, err := os.Getwd(); err == nil {
		c.cwd = wd
	}
	if ext.VersionLess(e.APIVersion, minAPIVersion) {
		c.oldHost = e.APIVersion
	}
	if len(e.Settings) == 0 || string(e.Settings) == "null" {
		return nil
	}
	var s settings
	if err := json.Unmarshal(e.Settings, &s); err != nil {
		return fmt.Errorf("invalid settings: %w", err)
	}
	c.settings = s
	return nil
}

// supported は、本体の拡張機能 API の版が minAPIVersion より古ければ h を呼ばずに断る、ハンドラーを返す。
func (c *client) supported(h server.CommandHandler) server.CommandHandler {
	return func(ctx context.Context, b *server.Buffer, p *ext.CommandExecuteParams) (ext.CommandExecuteResult, error) {
		if c.oldHost != "" {
			return c.fail(fmt.Sprintf("ACP の拡張機能には本体の拡張機能 API %s 以上が要ります（この本体は %s）", minAPIVersion, c.oldHost))
		}
		return h(ctx, b, p)
	}
}

func (c *client) onBufferOpen(_ context.Context, e *server.BufferOpenEvent) {
	if path := e.Buffer.Path(); path != "" {
		c.mu.Lock()
		c.paths[path] = e.Buffer.ID()
		c.mu.Unlock()
	}
}

func (c *client) onBufferClose(_ context.Context, e *server.BufferCloseEvent) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for p, id := range c.paths {
		if id == e.Buffer {
			delete(c.paths, p)
		}
	}
}

// onView は、返答のペインの知らせを受け取る。閉じたら覚え、入力の行で送った文は、そのペインの会話へ送る。
//
// req: FR-500
func (c *client) onView(_ context.Context, e *server.ViewEvent) {
	c.mu.Lock()
	var cv *conversation
	for _, x := range c.conversations() {
		if e.View != 0 && x.view == e.View {
			cv = x
		}
	}
	if cv != nil && e.Kind == server.ViewClosed {
		// 写しの結びつきは ext/server が外す。
		cv.view = 0
	}
	c.mu.Unlock()
	if cv != nil && e.Kind == server.ViewSelected {
		cv.submit(e.Item)
	}
}

// conversations は、2 つの会話を返す。
func (c *client) conversations() []*conversation { return []*conversation{c.question, c.work} }

// bufferFor は、path のバッファの複製を持っていれば、その番号を返す。
func (c *client) bufferFor(path string) (ext.BufferID, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	id, ok := c.paths[path]
	return id, ok
}

// stop は、拡張機能が終わるときに、処理中のプロンプトを取り消し、エージェントを終わらせる。
// 本体から shutdown を受け取ったとき（OnShutdown のフック）と、Serve が戻った後（main の run）に呼ぶ。
// 本体の強制終了（拡張機能のプロセスグループへの SIGKILL）では走らず、エージェントは Pdeathsig の SIGTERM で終わる（startAgent）。
// 会話ごとのエージェントは並べて止める。順に止めると、本体が待つ期限（timeouts.stopGrace の doc）を過ぎうる。
//
// req: FR-34
func (c *client) stop() {
	c.mu.Lock()
	c.shutdown = true
	var agents []*agentProcess
	for _, cv := range c.conversations() {
		if cv.cancelTurn != nil {
			cv.cancelTurn()
		}
		if cv.agent != nil {
			agents = append(agents, cv.agent)
		}
	}
	c.mu.Unlock()
	var wg sync.WaitGroup
	for _, ag := range agents {
		wg.Go(func() { ag.stop(c.timeouts.stopGrace) })
	}
	wg.Wait()
}

func (c *client) logf(format string, args ...any) { c.logger.Printf(format, args...) }

func (c *client) showError(text string) { c.message(ext.MessageError, text) }

func (c *client) message(level ext.MessageLevel, text string) {
	if err := c.srv.ShowMessage(level, text); err != nil {
		c.logf("message/show: %v", err)
	}
}

// fail は、コマンドを失敗させ、理由を利用者へ表示する。
func (c *client) fail(text string) (ext.CommandExecuteResult, error) {
	c.showError(text)
	return ext.CommandExecuteResult{OK: false}, nil
}

// promptArgs は、acp.prompt の command/execute の args である（基本設計 6.5。仮）。
// 本体は、コマンドラインの :acp.prompt の後の引数の文字列を Text に入れて送る（ext の package の doc）。
type promptArgs struct {
	Text string `json:"text"`
}

// noArgs は、引数を取らないコマンド（acp.ask、acp.cancel、acp.show）のハンドラー h を包む。
// コマンドラインから引数を付けて呼んだ（:acp.cancel foo）ら、h を呼ばずに、引数を取らないことを知らせて失敗させる。
// DAP の拡張機能の引数を取らないコマンドと同じ扱いである。
func (c *client) noArgs(id string, h server.CommandHandler) server.CommandHandler {
	return func(ctx context.Context, b *server.Buffer, p *ext.CommandExecuteParams) (ext.CommandExecuteResult, error) {
		var a promptArgs
		if len(p.Args) > 0 {
			if err := json.Unmarshal(p.Args, &a); err != nil {
				return c.fail(fmt.Sprintf("%s: 引数を読めない: %v", id, err))
			}
		}
		if strings.TrimSpace(a.Text) != "" {
			return c.fail(id + ": 引数を取らない")
		}
		return h(ctx, b, p)
	}
}

// prompt は、acp.prompt のハンドラーである。受け付けたことだけを ok で返し、エージェントの起動とプロンプトの送信は別の goroutine で行う。
// 結果は返答のペインと message/show で後から届ける（基本設計 6 章の冒頭）。
//
// params の sync（マクロとドットリピートの再生）は見ない。プロンプトの結果は表示とファイルの書き込みで、
// command/execute の応答の transaction と open で返す編集やカーソルの移動を持たないためである。
//
// req: FR-34
func (c *client) prompt(_ context.Context, _ *server.Buffer, p *ext.CommandExecuteParams) (ext.CommandExecuteResult, error) {
	var a promptArgs
	if len(p.Args) > 0 {
		if err := json.Unmarshal(p.Args, &a); err != nil {
			return c.fail(fmt.Sprintf("%s: 引数を読めない: %v", cmdPrompt, err))
		}
	}
	if strings.TrimSpace(a.Text) == "" {
		return c.fail(cmdPrompt + ": プロンプトの本文が空である")
	}
	if err := c.work.start(message{text: a.Text, shown: a.Text}); err != nil {
		return c.fail(cmdPrompt + ": " + err.Error())
	}
	return ext.CommandExecuteResult{OK: true}, nil
}

// cancel は、acp.cancel のハンドラーである。2 つの会話のうち、処理中のものをすべて取り消す（conversation.cancelLocked）。
//
// req: FR-34
func (c *client) cancel(_ context.Context, _ *server.Buffer, _ *ext.CommandExecuteParams) (ext.CommandExecuteResult, error) {
	c.mu.Lock()
	cancelled := false
	for _, cv := range c.conversations() {
		cancelled = cv.cancelLocked() || cancelled
	}
	c.mu.Unlock()
	if !cancelled {
		return c.fail(cmdCancel + ": 処理中のプロンプトも質問も無い")
	}
	return ext.CommandExecuteResult{OK: true}, nil
}

// show は、acp.show のハンドラーである。閉じた返答のペインを、中身を保って開き直す（写しは conversation.log が持つ）。
// 2 つの会話のどちらのペインも閉じていれば、最後に送った会話のものを開く。その会話のペインが開いていれば、もう一方を開く。
//
// req: FR-500
func (c *client) show(_ context.Context, _ *server.Buffer, _ *ext.CommandExecuteParams) (ext.CommandExecuteResult, error) {
	c.mu.Lock()
	last := c.last
	var closed *conversation
	for _, cv := range c.conversations() {
		if cv.used && cv.view == 0 && !cv.opening && (closed == nil || cv == last) {
			closed = cv
		}
	}
	c.mu.Unlock()
	switch {
	case last == nil:
		return c.fail(cmdShow + ": まだ何も送っていない")
	case closed == nil:
		return c.fail(cmdShow + ": 返答のペインは開いている")
	}
	go closed.openPane()
	return ext.CommandExecuteResult{OK: true}, nil
}

// mcpServers は、session/new でエージェントへ渡す MCP サーバーの一覧を返す（基本設計 6.2、6.5）。
// 本体が環境変数 VI_IMITATION_MCP_SOCKET でソケットのパスを渡していて、中継コマンドが見つかれば、
// 中継コマンドを `--socket <パス>` の引数で起動する標準入出力の MCP サーバーとして渡す。そうでなければ空の一覧を返す。
//
// req: FR-34
func (c *client) mcpServers() []mcpServer {
	sock := c.getenv(envMCPSocket)
	if sock == "" {
		return []mcpServer{}
	}
	bridge := c.mcpBridgePath()
	if bridge == "" {
		c.logf("%s not found; the agent is started without the editor's MCP server", mcpBridgeName)
		return []mcpServer{}
	}
	return []mcpServer{{Name: mcpServerName, Command: bridge, Args: []string{"--socket", sock}, Env: []envVariable{}}}
}

// mcpBridgePath は、MCP の中継コマンドの絶対パスを探す。見つからなければ空を返す。
//
// 探す順は、設定の mcpBridge、この拡張機能の実行ファイルと同じディレクトリ、その 2 つ上のディレクトリ（make dist の配布物では
// 拡張機能が extensions/acp/ に、中継コマンドが本体と同じ階層に置かれる）、PATH である。
// 拡張機能を探す規則（要件定義 7 章）が決まったら、この規則もそれに合わせる（基本設計 6.5）。
func (c *client) mcpBridgePath() string {
	if p := c.settings.MCPBridge; p != "" {
		if abs, err := filepath.Abs(p); err == nil {
			return abs
		}
		return ""
	}
	if exe, err := c.executable(); err == nil {
		dir := filepath.Dir(exe)
		for _, cand := range []string{
			filepath.Join(dir, mcpBridgeName),
			filepath.Join(dir, "..", "..", mcpBridgeName),
		} {
			if st, err := os.Stat(cand); err == nil && st.Mode().IsRegular() {
				return filepath.Clean(cand)
			}
		}
	}
	if p, err := exec.LookPath(mcpBridgeName); err == nil {
		if abs, err := filepath.Abs(p); err == nil {
			return abs
		}
	}
	return ""
}
