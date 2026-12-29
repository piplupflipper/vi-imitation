package main

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/ext/server"
)

// defaultQuestion は、acp.ask の入力の行の初めの中身（定型文）の既定である。設定の ask.prompt で変える（FR-498）。
const defaultQuestion = "これは何をしている？"

// askSettings は、設定の ask（acp.ask）である。
type askSettings struct {
	// Prompt は、入力の行の初めの中身である。省くと defaultQuestion、空の文字列なら空の入力の行で始める。改行は書けない。
	Prompt *string `json:"prompt,omitempty"`
}

// selectionAttempts は、選択範囲を問い合わせてから読むまでの間にバッファが変わったときに、問い合わせ直す回数の上限である（仮）。
const selectionAttempts = 3

var (
	// errNoSelection は、ビジュアルモードで範囲を選んでいないことを表す。
	errNoSelection = errors.New("ビジュアルモードで範囲を選んでから呼ぶ")
	// errOtherBuffer は、acp.ask を呼んだバッファと、editor/state の選択範囲のバッファが違うことを表す。返答のペインの出力で
	// 呼ぶと、editor/state はペインを開いた client のファイルの選択範囲を返すので、そのまま送ると、選んでいない所が送られる。
	errOtherBuffer = errors.New("ここで選んだ範囲は送れない。返答については、ペインの入力の行から続けて訊ける")
	// errMoved は、acp.ask を呼んでから選択範囲を問い合わせるまでに、カーソルが動いたことを表す。
	errMoved = errors.New("呼んだ直後にカーソルが動いたので送らない。選び直してから呼ぶ")
)

// ask は、acp.ask のハンドラーである。ビジュアルモードで選んだ範囲を取り、質問を入力の行で受けて、質問の会話へ送る。
// 本体の応答を待つ処理は、別の goroutine（runAsk）で行う。
//
// 宣言ファイルの opens に input を書いてあるので（ext.OpensInput。FR-529）、本体は、入力の行が出るまでに打ったキーを、質問の入力にする。
// 本体が input/ask を受け取ってから応答し、入力の行を出せないと分かったら、ok を false にして応答する。
// 番号札が空なら（opens の input を扱わない古い本体）、受け付けた時点で応答する。応答を待つ間に editor/state を処理しないためである。
//
// 番号札があれば、届いた順に 1 つずつ、本体が問いを受け取るか、断ると決まるまで処理する。待つ間に利用者がやめて頼み直すと、
// 前の問いが断られる前に次の acp.ask が届くので、前の問いの答えを見ずに決めると、頼み直した方を断ってしまう。
//
// req: FR-497, FR-529
func (c *client) ask(ctx context.Context, b *server.Buffer, p *ext.CommandExecuteParams, reply func(ext.CommandExecuteResult, error)) {
	res, err := c.supported(c.noArgs(cmdAsk, c.checkAsk))(ctx, b, p)
	if err != nil || !res.OK {
		reply(res, err)
		return
	}
	buffer, cursor, token := p.Buffer, p.Cursor, p.WindowToken // p は、ハンドラーが戻るまでの間だけ読める
	if token == "" {
		in, err := c.acceptAsk()
		reply(ext.CommandExecuteResult{OK: err == nil}, nil)
		if err == nil {
			go c.runAsk(in, buffer, cursor, "", func(bool) {}) //nolint:gosec // G118: ハンドラーの ctx は戻ると無効になるので引き継がない
		}
		return
	}
	prev, opened := c.askOpened, make(chan struct{})
	c.askOpened = opened
	go func() {
		<-prev
		answer := func(ok bool) {
			reply(ext.CommandExecuteResult{OK: ok}, nil)
			close(opened)
		}
		in, err := c.acceptAsk()
		if err != nil {
			answer(false)
			return
		}
		c.runAsk(in, buffer, cursor, token, answer)
	}()
}

// checkAsk は、acp.ask を、前の質問に関わらず断る場面かを確かめる。
//
// マクロの再生中は断る。input/ask の答えのキーはマクロに記録されないので、再生の中では送らない取り決めである（ext.InputAskParams）。
func (c *client) checkAsk(_ context.Context, b *server.Buffer, p *ext.CommandExecuteParams) (ext.CommandExecuteResult, error) {
	if p.Sync {
		return c.fail(cmdAsk + ": マクロの再生の中では使えない")
	}
	if b == nil {
		// 本体がバッファを送っていない（Withheld）。使えない理由は本体が知らせる。
		return ext.CommandExecuteResult{OK: false}, nil
	}
	return ext.CommandExecuteResult{OK: true}, nil
}

// askInput は、acp.ask の 1 つの問いである。
type askInput struct {
	// question は、本体が受け取った問いである。受け取るまでは nil である。c.mu で守る。
	question *server.InputQuestion
	// done は、答えの後始末（質問を送るか、やめる）が済むと閉じる。
	done chan struct{}
}

// acceptAsk は、今 acp.ask を受け付けられるかを確かめ、受け付けたら、質問の入力を待っている問いを作って c.asking に置く。
// runAsk が外す。受け付けられなければ、理由を知らせて誤りを返す。
//
// 前の問いの答え（取り消しを含む）が届いていれば、その後始末が済むのを待ってから決める。答えの後に頼まれた acp.ask を、答えを待つ
// goroutine が動く前に処理しても、断らないためである。
//
// req: FR-529
func (c *client) acceptAsk() (*askInput, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if in := c.asking; in != nil && in.question != nil && answered(in.question) {
		c.mu.Unlock()
		<-in.done
		c.mu.Lock()
	}
	err := c.question.readyLocked()
	if err == nil && c.asking != nil {
		err = errors.New("質問の入力を待っている")
	}
	if err != nil {
		c.showError(cmdAsk + ": " + err.Error())
		return nil, err
	}
	c.asking = &askInput{done: make(chan struct{})}
	return c.asking, nil
}

// answered は、問い q の答え（取り消しを含む）が届いているかを返す。
func answered(q *server.InputQuestion) bool {
	select {
	case <-q.Answered():
		return true
	default:
		return false
	}
}

// runAsk は、選択範囲とそのテキストを取ってから、入力の行を出し、答えを質問の会話へ送る。
// 入力の行を出している間に選択とバッファが変わっても、送るのは呼んだときの範囲とテキストである。
// in は、acceptAsk の返した問いである。buffer と cursor は、呼んだときのバッファとカーソルである（selection）。
// token は、コマンドの番号札である（ext.InputAskParams.WindowToken）。answer は、入力の行を出せたかを command/execute に応答する。
// 利用者の答えを待つ前に、1 回だけ呼ぶ。
//
// 入力を待つ間に、ペインの入力の行から次の質問が始まっていると、送れない。打った質問を失わせないように覚え、
// 次の acp.ask の入力の行に、定型文の代わりに入れる。
//
// req: FR-497, FR-498
func (c *client) runAsk(in *askInput, buffer ext.BufferID, cursor ext.Position, token string, answer func(ok bool)) {
	defer func() {
		c.mu.Lock()
		c.asking = nil
		c.mu.Unlock()
		close(in.done)
	}()
	sel, err := c.selection(buffer, cursor)
	if err != nil {
		c.showError(cmdAsk + ": " + err.Error())
		answer(false)
		return
	}
	c.mu.Lock()
	initial := defaultQuestion
	if p := c.settings.Ask.Prompt; p != nil {
		initial = *p
	}
	unsent := c.unsent
	if unsent != "" {
		initial, c.unsent = unsent, ""
	}
	c.mu.Unlock()
	// 利用者の答えを待つので、期限を付けない。本体が終われば、接続が閉じて戻る。
	ctx := context.Background()
	question, err := c.srv.StartInput(ctx, ext.InputAskParams{Title: "質問: ", Default: initial, WindowToken: token})
	c.mu.Lock()
	in.question = question
	if err != nil {
		c.unsent = unsent // 入力の行は出ていないので、次の入力の行に入れる
	}
	c.mu.Unlock()
	if err != nil {
		c.showError(cmdAsk + ": 質問の入力の行を出せない: " + err.Error())
		answer(false)
		return
	}
	// 利用者が出る前にやめた問いには、本体が、受け取った時に取り消しを応答するので、もう届いている。続けて打った <CR> の答えも、
	// もう届いていることがあるので、取り消しかどうかは、答えの中身で見る。
	early := answered(question)
	answer(true)
	res, err := question.Answer(ctx)
	if err != nil {
		c.showError(cmdAsk + ": 質問の入力の行を出せない: " + err.Error())
		return
	}
	if res.Cancelled {
		if early {
			c.mu.Lock()
			c.unsent = unsent // 入力の行は出ていないので、次の入力の行に入れる
			c.mu.Unlock()
		}
		return
	}
	q := strings.TrimSpace(res.Value)
	if q == "" {
		c.message(ext.MessageInfo, cmdAsk+": 質問が空なので送らなかった")
		return
	}
	if err := c.question.start(message{text: sel.compose(q), shown: q, where: sel.where(), workDir: sel.workDir}); err != nil {
		c.mu.Lock()
		c.unsent = q
		c.mu.Unlock()
		c.showError(cmdAsk + ": " + err.Error() + "。打った質問は、次の " + cmdAsk + " の入力の行に入れる")
	}
}

// selection は、質問の対象の、選んだ範囲である。
type selection struct {
	// path は、ファイルの絶対パスである。ファイルに対応しないバッファでは空である。
	path     string
	fileType string
	// first と last は、範囲の最初と最後の行で、1 から数える。
	first, last int
	// text は、選んだテキストである。保存していない変更を含む。
	text string
	// modified は、バッファに保存していない変更があるかである。
	modified bool
	// workDir は、操作中の client の作業ディレクトリである。
	workDir string
}

// selection は、本体に選択範囲を問い合わせ、そのときの版のバッファの複製からテキストを読む。
// 問い合わせてから読むまでにバッファが変わったら、範囲が指す所がずれるので、問い合わせ直す。
//
// 選択範囲は、呼んだときのものを command/execute で受け取れず、後から問い合わせる。その間に別の所の選択に替わっていないように、
// 呼んだときのバッファ buffer とカーソル cursor が、問い合わせた結果と違えば断る（errOtherBuffer、errMoved）。
//
// req: FR-497
func (c *client) selection(buffer ext.BufferID, cursor ext.Position) (selection, error) {
	ctx, cancel := context.WithTimeout(context.Background(), c.timeouts.request)
	defer cancel()
	for range selectionAttempts {
		st, err := c.srv.EditorState(ctx)
		if err != nil {
			return selection{}, fmt.Errorf("選択範囲を問い合わせられない: %w", err)
		}
		switch {
		case st.Buffer != buffer:
			return selection{}, errOtherBuffer
		case len(st.Selections) == 0:
			return selection{}, errNoSelection
		}
		var info ext.BufferInfo
		for _, b := range st.Buffers {
			if b.Buffer == st.Buffer {
				info = b
			}
		}
		b, err := c.srv.WaitBuffer(ctx, st.Buffer, info.Version)
		if err != nil {
			return selection{}, fmt.Errorf("バッファを読めない: %w", err)
		}
		if b.Version() != info.Version {
			continue
		}
		if !sameCursor(cursor, st.Cursor, b) {
			return selection{}, errMoved
		}
		return readSelection(st, info, b)
	}
	return selection{}, errors.New("バッファが変わり続けているので、選んだ範囲を読めない")
}

// sameCursor は、呼んだときのカーソル called が、問い合わせたときのカーソル now と同じ所かを返す。
// ビジュアルモードの $ の後のカーソルは行末の後ろにあり、本体は拡張機能のコマンドの後に行の最後の文字へ寄せるので、
// この 2 つも同じ所とみなす。
func sameCursor(called, now ext.Position, b *server.Buffer) bool {
	if called == now {
		return true
	}
	if called.Line != now.Line || called.Line >= b.LineCount() {
		return false
	}
	line := b.Line(called.Line)
	_, size := utf8.DecodeLastRuneInString(line)
	return called.Byte == len(line) && now.Byte == len(line)-size
}

// readSelection は、st の選択範囲を b から読む。矩形の選択（行ごとの範囲）は、行ごとのテキストを改行でつなぐ。
// st と b は同じ版のものである。
func readSelection(st ext.EditorStateResult, info ext.BufferInfo, b *server.Buffer) (selection, error) {
	parts := make([]string, 0, len(st.Selections))
	for _, r := range st.Selections {
		s, err := b.Slice(r)
		if err != nil {
			return selection{}, fmt.Errorf("選んだ範囲を読めない: %w", err)
		}
		parts = append(parts, s)
	}
	text := strings.Join(parts, "\n")
	if strings.Trim(text, "\n") == "" {
		return selection{}, errors.New("選んだ範囲が空である")
	}
	if st.Mode == ext.ModeVisualLine {
		text += "\n" // 行単位の範囲は最後の行の改行を含まない（ext.EditorStateResult.Selections）
	}
	return selection{
		path: info.Path, fileType: info.FileType, first: st.Selections[0].Start.Line + 1, last: lastSelectedLine(st, b) + 1,
		text: text, modified: info.Modified, workDir: st.WorkDir,
	}, nil
}

// lastSelectedLine は、st の選択範囲の最後の行（0 から数える）を返す。
//
// 文字単位で行末の改行まで選ぶと、範囲の終わりは次の行の先頭になり、その行は選んでいない。
// ただし、空の最後の行を選んだときも、終わりは同じくその行の先頭になる（ext.EditorStateResult.Selections）。最後の行が空なら、
// カーソルが前の行にあって選択の終わりの側にあるときだけ、前の行までを選んだものとする。カーソルが始まりの側にあると
// どちらかを決められないので、最後の行を含める（届くテキストはどちらでも同じである）。
func lastSelectedLine(st ext.EditorStateResult, b *server.Buffer) int {
	start, end, cur := st.Selections[0].Start, st.Selections[len(st.Selections)-1].End, st.Cursor
	if st.Mode != ext.ModeVisual || end.Byte != 0 || end.Line == start.Line {
		return end.Line
	}
	if end.Line == b.LineCount()-1 && b.Line(end.Line) == "" {
		if cur.Line != end.Line-1 || cur == start {
			return end.Line
		}
	}
	return end.Line - 1
}

// lines は、行の範囲の表記（12 か 12-20）である。
func (s selection) lines() string {
	if s.first == s.last {
		return fmt.Sprint(s.first)
	}
	return fmt.Sprintf("%d-%d", s.first, s.last)
}

// where は、ペインに書く、訊いた範囲の表記である。作業ディレクトリの下のファイルは相対パスで書く。
func (s selection) where() string {
	name := s.path
	switch rel, err := filepath.Rel(s.workDir, s.path); {
	case s.path == "":
		name = "（名前の無いバッファ）"
	case s.workDir != "" && err == nil && filepath.IsLocal(rel):
		name = rel
	}
	return name + ":" + s.lines()
}

// compose は、質問 q と範囲から、エージェントへ送る全文を作る。
// テキストを囲む ` の数は、テキストの中の ` の最も長い並びより多くする（Markdown の本文を選んでも、囲みが途中で閉じない）。
//
// req: FR-497
func (s selection) compose(q string) string {
	path := s.path
	if path == "" {
		path = "（ファイルに対応しないバッファ）"
	}
	longest, run := 0, 0
	for _, r := range s.text {
		if r != '`' {
			run = 0
			continue
		}
		run++
		longest = max(longest, run)
	}
	fence := strings.Repeat("`", max(3, longest+1))
	var sb strings.Builder
	fmt.Fprintf(&sb, "%s\n\nファイル: %s\n行: %s\n", q, path, s.lines())
	if s.modified {
		sb.WriteString("このバッファには、ファイルに保存していない変更がある。下のテキストは、変更を含むバッファの内容である。\n")
	}
	fmt.Fprintf(&sb, "選んだテキスト:\n\n%s%s\n%s\n%s\n", fence, s.fileType, strings.TrimSuffix(s.text, "\n"), fence)
	return sb.String()
}
