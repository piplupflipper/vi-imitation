package main

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/ext/server"
)

// 返答のペインの行に付ける色の名前（基本設計 7.1）。
const (
	styleQuestion = "keyword"
	styleNote     = "comment"
	styleError    = "diagnostic.error"
)

// paneSize は、返答のペインの大きさ（元のペインの幅に対する百分率）である（仮）。
const paneSize = 40

// conversation は、エージェントとの会話 1 つである。エージェントのプロセス、セッション、返答のペインを、会話ごとに 1 つずつ持つ。
//
// 会話は 2 つある。acp.prompt の会話（client.work）は、ファイルの書き込みの能力を申し出る。acp.ask の会話（client.question）は、
// 読み取りだけにする（readOnly。FR-499）。initialize の能力はエージェントとの接続ごとに決まるので、プロセスを分ける。
// ペインも分けるのは、ペインの入力の行から送った文が、どちらの会話に届くかを、出ているペインだけで決めるためである。
//
// c.mu で守る項目は、下の「c.mu で守る」の後に並べる。
type conversation struct {
	c *client
	// command は、この会話を始めるコマンドの ID で、知らせの文に書く。noun は、送るものの呼び名（プロンプト、質問）である。
	command, noun string
	// title は、返答のペインの題である。
	title string
	// readOnly は、エージェントにファイルの編集とコマンドの実行をさせない会話であることを表す（FR-499）。
	readOnly bool
	// log は、返答のペインの出力の写しである。ペインを閉じている間の書き足しも持つ（FR-273）。
	log *server.TextLog

	// 以下は c.mu で守る。

	agent *agentProcess
	// turn は、処理中のプロンプトの ctx で、プロンプトが無ければ nil である。
	// acp.cancel で取り消し、処理中の権限の確認を cancelled で終わらせる（ACP の Prompt Turn の Cancellation）。
	turn       context.Context
	cancelTurn context.CancelFunc
	// turnDone は、処理中のプロンプトが終わったときに閉じる。acp.cancel の期限の監視が使う。
	turnDone chan struct{}
	// toolCalls は、処理中のプロンプトで session/update の tool_call と tool_call_update で届いた、
	// ツールの呼び出しの表示の項目である。権限の確認の toolCall に欠けた項目を補うのに使う（requestPermission）。
	toolCalls map[string]toolCallUpdate
	// cwd は、session/new の cwd である。空なら client.cwd を使う。
	cwd string
	// midLine は、ペインへ最後に書き足したテキストが、行の途中で終わっているかである。
	midLine bool
	// view は、開いているペインの ID で、閉じていれば 0 である。opening は、pane/open の応答を待っていることを表す。
	view    ext.ViewID
	opening bool
	// history は、ペインの入力の行で送った文である。開き直すときに渡す（FR-471）。
	history []string
	// used は、1 度でも送ったかである。
	used bool
}

func newConversation(c *client, command, noun, title, prompt string, readOnly bool) *conversation {
	return &conversation{
		c: c, command: command, noun: noun, title: title, readOnly: readOnly,
		log:       server.NewConsoleLog(c.srv, prompt),
		toolCalls: make(map[string]toolCallUpdate),
	}
}

// message は、エージェントへ送る 1 件である。
type message struct {
	// text は、エージェントへ送る全文である。
	text string
	// shown は、ペインに「> 」を付けて書く文、where は、その次の行に書く、何について訊いたかである（無ければ空）。
	shown, where string
	// workDir は、まだエージェントを起動していないときに、session/new の cwd にする場所である。空なら変えない。
	workDir string
}

// start は、m を送り始める。待たずに戻り、送信と返答の処理は別の goroutine で行う。
// 送れなければ、何もせずに理由を返す。1 つのセッションでは一度に 1 つのプロンプトだけを扱う（ACP の Prompt Turn）ので、処理中なら断る。
func (cv *conversation) start(m message) error {
	c := cv.c
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := cv.readyLocked(); err != nil {
		return err
	}
	if cv.agent == nil && m.workDir != "" {
		cv.cwd = m.workDir
	}
	turn, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	cv.turn, cv.cancelTurn, cv.turnDone = turn, cancel, done
	cv.used = true
	c.last = cv
	go cv.run(turn, done, m)
	return nil
}

// readyLocked は、今 start を呼べば送れるかを確かめ、送れなければ理由を返す。c.mu を持って呼ぶ。
func (cv *conversation) readyLocked() error {
	switch {
	case cv.c.settings.Agent.Command == "":
		return errors.New("エージェントが設定されていない（設定の agent.command に書く）")
	case cv.c.shutdown:
		return errors.New("拡張機能は終了の処理中である")
	case cv.turn != nil:
		return fmt.Errorf("前の%sを処理している（%s で取り消せる）", cv.noun, cmdCancel)
	}
	return nil
}

// run は、ペインを開き、セッションが無ければエージェントを起動してセッションを作り、session/prompt を送って応答を待つ。
// 終わったら done を閉じる。
//
// req: FR-34
func (cv *conversation) run(turn context.Context, done chan struct{}, m message) {
	c := cv.c
	defer func() {
		c.mu.Lock()
		cv.cancelTurn()
		cv.turn, cv.cancelTurn, cv.turnDone = nil, nil, nil
		clear(cv.toolCalls)
		c.mu.Unlock()
		close(done)
	}()
	cv.appendLine("> "+m.shown, styleQuestion)
	if m.where != "" {
		cv.appendLine("  "+m.where, styleNote)
	}
	// 閉じてあれば、送るたびに開く。訊いた返答を見るために、開き直すコマンドを打たせない。
	cv.openPane()
	ag, err := cv.ensureSession(turn)
	if turn.Err() != nil {
		// session/prompt を送る前に取り消された。送ると、先に届いた session/cancel の後から始まってしまう。
		cv.appendLine("["+stopCancelled+"]", styleNote)
		return
	}
	if err != nil {
		c.showError("ACP: " + err.Error())
		cv.appendLine("[error] "+err.Error(), styleError)
		return
	}
	c.mu.Lock()
	sid := ag.sessionID
	c.mu.Unlock()
	var res sessionPromptResult
	// 取り消しは session/cancel で伝え、エージェントが cancelled の stopReason で応答するのを待つ（ACP の Prompt Turn）。
	// このため、応答を待つ ctx に turn を使わない。エージェントが終われば、接続が閉じて待つのが終わる。
	err = ag.conn.call(context.Background(), methodSessionPrompt, sessionPromptParams{
		SessionID: sid,
		Prompt:    []contentBlock{{Type: "text", Text: m.text}},
	}, &res)
	switch {
	case errors.Is(err, errConnClosed) && ag.stopped() && turn.Err() != nil:
		// 取り消しに応じないので止めた（cancel の期限）。知らせは watchCancel が出している。
		cv.appendLine("["+stopCancelled+"]", styleNote)
	case errors.Is(err, errConnClosed):
		// エージェントの終了そのものは onAgentExit が message/show で知らせる。
		// ペインには、この 1 件が終わらなかったことを書く。
		cv.appendLine("[error] エージェントとの接続が切れたので、この"+cv.noun+"は終わらなかった", styleError)
	case err != nil:
		c.showError("ACP: session/prompt: " + err.Error())
		cv.appendLine("[error] "+err.Error(), styleError)
	default:
		cv.appendLine("["+res.StopReason+"]", styleNote)
	}
}

// ensureSession は、エージェントが起動していなければ起動して initialize を送り、セッションが無ければ session/new で作る。
// 途中で失敗したら、起動したエージェントを終わらせる。
//
// req: FR-34
func (cv *conversation) ensureSession(turn context.Context) (*agentProcess, error) {
	c := cv.c
	c.mu.Lock()
	ag := cv.agent
	if ag != nil && ag.conn.closed() {
		// 接続は閉じたが、onAgentExit がまだ呼ばれていない（プロセスの終了を待っている）。終わったものとして起動し直す。
		ag = nil
	}
	if ag != nil && ag.sessionID != "" {
		c.mu.Unlock()
		return ag, nil
	}
	cwd := cv.cwd
	if cwd == "" {
		cwd = c.cwd
	}
	c.mu.Unlock()
	ctx, cancel := context.WithTimeout(turn, c.timeouts.start)
	defer cancel()
	if ag == nil {
		var err error
		ag, err = startAgentProcess(c.settings.Agent, c.cwd, c.logger, cv.handleRequest, cv.handleNotification, cv.onAgentExit)
		if err != nil {
			return nil, err
		}
		c.mu.Lock()
		if c.shutdown {
			c.mu.Unlock()
			ag.stop(c.timeouts.stopGrace)
			return nil, errors.New("拡張機能は終了の処理中である")
		}
		cv.agent = ag
		c.mu.Unlock()
	}
	sid, err := cv.newSession(ctx, ag, cwd)
	if err != nil {
		c.mu.Lock()
		if cv.agent == ag {
			cv.agent = nil
		}
		c.mu.Unlock()
		ag.stop(c.timeouts.stopGrace)
		return nil, err
	}
	c.mu.Lock()
	ag.sessionID = sid
	c.mu.Unlock()
	return ag, nil
}

// newSession は、initialize と session/new を送り、セッションの ID を返す。端末の能力は申し出ない（基本設計 6.5）。
//
// 読み取りだけの会話では、ファイルの書き込みの能力を申し出ず、エディタの MCP サーバー（edit_buffer と save_buffer のツールを持つ）を
// 渡さず、_meta で使えるツールを読み取りのものに絞る（readOnlyMeta）。_meta の指定は claude-agent-acp に固有で、
// ほかのエージェントが自分のツールで書き込むことは止められない。
//
// req: FR-34, FR-499
func (cv *conversation) newSession(ctx context.Context, ag *agentProcess, cwd string) (string, error) {
	var ir initializeResult
	err := ag.conn.call(ctx, methodInitialize, initializeParams{
		ProtocolVersion:    protocolVersion,
		ClientCapabilities: clientCapabilities{FS: fsCapabilities{ReadTextFile: true, WriteTextFile: !cv.readOnly}},
		ClientInfo:         implementation{Name: clientName, Version: ext.APIVersion},
	}, &ir)
	if err != nil {
		return "", fmt.Errorf("initialize: %w", err)
	}
	if ir.ProtocolVersion != protocolVersion {
		return "", fmt.Errorf("initialize: エージェントの ACP の版 %d に対応していない（対応する版は %d）", ir.ProtocolVersion, protocolVersion)
	}
	params := sessionNewParams{Cwd: cwd, MCPServers: []mcpServer{}}
	if cv.readOnly {
		params.Meta = readOnlyMeta()
	} else {
		params.MCPServers = cv.c.mcpServers()
	}
	var sr sessionNewResult
	if err := ag.conn.call(ctx, methodSessionNew, params, &sr); err != nil {
		return "", fmt.Errorf("session/new: %w", err)
	}
	if sr.SessionID == "" {
		return "", errors.New("session/new: sessionId が空である")
	}
	return sr.SessionID, nil
}

// cancelLocked は、処理中のプロンプトがあれば取り消しを始めて true を返す。c.mu を持って呼び、待たない。
// 処理中のプロンプトへ session/cancel を送り、応答を待っている権限の確認を cancelled で終わらせる（ACP の Prompt Turn の Cancellation）。
// プロンプトの応答（stopReason が cancelled）は、run が受け取ってペインへ書く。
//
// req: FR-34
func (cv *conversation) cancelLocked() bool {
	if cv.turn == nil {
		return false
	}
	cancelTurn, done, ag := cv.cancelTurn, cv.turnDone, cv.agent
	if ag == nil || ag.sessionID == "" {
		// セッションを作る前なら、作るのをやめさせる（run）。
		cancelTurn()
		return true
	}
	sid := ag.sessionID
	// session/cancel を、権限の確認の cancelled の応答より先に送る。エージェントが cancelled の応答を受け取った時点で
	// 取り消しを知っていれば、プロンプトを cancelled の stopReason で終えられる（ACP の Prompt Turn の Cancellation）。
	// エージェントが標準入力を読んでいないと書き込みが詰まりうるので、ループの上で書かない。
	go func() {
		if err := ag.conn.notify(methodSessionCancel, sessionCancelParams{SessionID: sid}); err != nil {
			cv.c.logf("session/cancel: %v", err)
		}
		cancelTurn()
	}()
	go cv.watchCancel(ag, done)
	return true
}

// watchCancel は、acp.cancel の後、期限（timeouts.cancel）までにプロンプトが終わらなければ、
// 取り消しに応じないエージェントとして止める。止めると接続が閉じ、run はプロンプトを cancelled として終える。
// 止めずにおくと、session/prompt の応答を待ち続け、次のプロンプトを断り続ける。
//
// req: FR-34
func (cv *conversation) watchCancel(ag *agentProcess, done <-chan struct{}) {
	c := cv.c
	t := time.NewTimer(c.timeouts.cancel)
	defer t.Stop()
	select {
	case <-done:
		return
	case <-t.C:
	}
	c.showError(fmt.Sprintf("ACP: エージェントが %v 以内に取り消しに応じなかったので止めた。次の %s で起動し直す", c.timeouts.cancel, cv.command))
	ag.stop(c.timeouts.stopGrace)
}

// onAgentExit は、エージェントのプロセスが終わったときに呼ばれる。
// 拡張機能が終わらせたのでなければ（異常終了なら）、利用者へ知らせる。次に送るときにエージェントを起動し直す。
// 処理中のプロンプトの session/prompt は、接続が閉じたことで終わる。
//
// req: FR-34
func (cv *conversation) onAgentExit(ag *agentProcess) {
	c := cv.c
	c.mu.Lock()
	if cv.agent == ag {
		cv.agent = nil
	}
	c.mu.Unlock()
	if ag.stopped() {
		return
	}
	status := "終了コード 0"
	if ag.exitErr != nil {
		status = ag.exitErr.Error()
	}
	c.showError("ACP: エージェントが終了した（" + status + "）。次の " + cv.command + " で起動し直す")
	cv.appendLine("[エージェントが終了した: "+status+"]", styleError)
}

// openPane は、返答のペインが閉じていれば、写しの中身を出して開く。開いているか、開いている途中なら何もしない。
// フォーカスはコードの側に残す。本体の応答を待つので、ext/server のループの上で呼ばない。
// 端末多重化ソフトの外では、本体が中央のポップアップに代える（FR-123）。
//
// req: FR-111, FR-500
func (cv *conversation) openPane() {
	c := cv.c
	c.mu.Lock()
	if c.shutdown || cv.opening || cv.view != 0 {
		c.mu.Unlock()
		return
	}
	cv.opening = true
	history := slices.Clone(cv.history)
	c.mu.Unlock()
	err := cv.log.Open(func(comp ext.ViewComponent) (ext.ViewID, error) {
		comp.Title, comp.History = cv.title, history
		ctx, cancel := context.WithTimeout(context.Background(), c.timeouts.request)
		defer cancel()
		// 応答の直後に届く知らせ（view/closed など）を取りこぼさないように、ID はループの上で覚える（server.OpenPaneThen）。
		res, err := c.srv.OpenPaneThen(ctx, ext.PaneOpenParams{Component: comp, Direction: ext.PaneRight, Size: paneSize}, func(id ext.ViewID) {
			c.mu.Lock()
			cv.view = id
			c.mu.Unlock()
		})
		return res.View, err
	}, "")
	c.mu.Lock()
	cv.opening = false
	c.mu.Unlock()
	if err != nil {
		c.showError(fmt.Sprintf("ACP: 返答のペインを開けない: %v", err))
	}
}

// submit は、ペインの入力の行で送った文 text を、この会話の続きとして送る。空なら何もしない。
// 処理中などで送れなければ、理由を知らせる。本体は送った文を入力の行から消すが、入力の履歴に積んでいるので、<Up> で呼び戻せる（FR-471）。
// ext/server のループの上で呼ばれるので、待たない。
//
// req: FR-500
func (cv *conversation) submit(text string) {
	if strings.TrimSpace(text) == "" {
		return
	}
	c := cv.c
	c.mu.Lock()
	cv.history = ext.AppendConsoleHistory(cv.history, text)
	c.mu.Unlock()
	if err := cv.start(message{text: text, shown: text}); err != nil {
		c.showError("ACP: " + err.Error() + "。打った文は、入力の行の <Up> で呼び戻せる")
	}
}

// appendText は、text をペインへそのまま書き足す。
//
// req: FR-111
func (cv *conversation) appendText(text, style string) {
	if text == "" {
		return
	}
	cv.c.mu.Lock()
	defer cv.c.mu.Unlock()
	cv.appendLocked(text, style)
}

// appendLine は、text を 1 行としてペインへ書き足す。直前の書き足しが行の途中で終わっていれば、改行してから書く。
//
// req: FR-111
func (cv *conversation) appendLine(text, style string) {
	cv.c.mu.Lock()
	defer cv.c.mu.Unlock()
	if cv.midLine {
		text = "\n" + text
	}
	cv.appendLocked(text+"\n", style)
}

// appendLocked は、text を写しに足し、ペインを開いていれば本体へも送る。c.mu を持ったまま送り、書き足す順序を保つ
// （view/append は応答を待たない通知である）。
func (cv *conversation) appendLocked(text, style string) {
	text = strings.ToValidUTF8(strings.ReplaceAll(text, "\r\n", "\n"), "\uFFFD")
	if err := cv.log.Append(text, style); err != nil {
		cv.c.logf("view/append: %v", err)
	}
	cv.midLine = !strings.HasSuffix(text, "\n")
}
