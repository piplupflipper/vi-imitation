package main

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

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

// errNoSelection は、ビジュアルモードで範囲を選んでいないことを表す。
var errNoSelection = errors.New("ビジュアルモードで範囲を選んでから呼ぶ")

// ask は、acp.ask のハンドラーである。ビジュアルモードで選んだ範囲を取り、質問を入力の行で受けて、質問の会話へ送る。
// 受け付けたことだけを ok で返し、本体の応答を待つ処理は別の goroutine（runAsk）で行う。
//
// マクロの再生中は断る。input/ask の答えのキーはマクロに記録されないので、再生の中では送らない取り決めである（ext.InputAskParams）。
//
// req: FR-497
func (c *client) ask(_ context.Context, b *server.Buffer, p *ext.CommandExecuteParams) (ext.CommandExecuteResult, error) {
	if p.Sync {
		return c.fail(cmdAsk + ": マクロの再生の中では使えない")
	}
	if b == nil {
		// 本体がバッファを送っていない（Withheld）。使えない理由は本体が知らせる。
		return ext.CommandExecuteResult{OK: false}, nil
	}
	c.mu.Lock()
	err := c.question.readyLocked()
	if err == nil && c.asking {
		err = errors.New("質問の入力を待っている")
	}
	if err == nil {
		c.asking = true
	}
	c.mu.Unlock()
	if err != nil {
		return c.fail(cmdAsk + ": " + err.Error())
	}
	go c.runAsk() //nolint:gosec // G118: ハンドラーの ctx は戻ると無効になるので引き継がない
	return ext.CommandExecuteResult{OK: true}, nil
}

// runAsk は、選択範囲とそのテキストを取ってから、入力の行を出し、答えを質問の会話へ送る。
// 入力の行を出している間に選択とバッファが変わっても、送るのは呼んだときの範囲とテキストである。
//
// 入力を待つ間に、ペインの入力の行から次の質問が始まっていると、送れない。打った質問を失わせないように覚え、
// 次の acp.ask の入力の行に、定型文の代わりに入れる。
//
// req: FR-497, FR-498
func (c *client) runAsk() {
	defer func() {
		c.mu.Lock()
		c.asking = false
		c.mu.Unlock()
	}()
	sel, err := c.selection()
	if err != nil {
		c.showError(cmdAsk + ": " + err.Error())
		return
	}
	c.mu.Lock()
	initial := defaultQuestion
	if p := c.settings.Ask.Prompt; p != nil {
		initial = *p
	}
	if c.unsent != "" {
		initial, c.unsent = c.unsent, ""
	}
	c.mu.Unlock()
	// 利用者の答えを待つので、期限を付けない。本体が終われば、接続が閉じて戻る。
	res, err := c.srv.AskInput(context.Background(), ext.InputAskParams{Title: "質問: ", Default: initial})
	if err != nil {
		c.showError(cmdAsk + ": 質問の入力の行を出せない: " + err.Error())
		return
	}
	if res.Cancelled {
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
// req: FR-497
func (c *client) selection() (selection, error) {
	ctx, cancel := context.WithTimeout(context.Background(), c.timeouts.request)
	defer cancel()
	for range selectionAttempts {
		st, err := c.srv.EditorState(ctx)
		if err != nil {
			return selection{}, fmt.Errorf("選択範囲を問い合わせられない: %w", err)
		}
		if len(st.Selections) == 0 {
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
		return readSelection(st, info, b)
	}
	return selection{}, errors.New("バッファが変わり続けているので、選んだ範囲を読めない")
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
	start, end := st.Selections[0].Start, st.Selections[len(st.Selections)-1].End
	last := end.Line
	if st.Mode == ext.ModeVisual && end.Byte == 0 && end.Line > start.Line && st.Cursor.Line != end.Line {
		// 文字単位で行末の改行まで選ぶと、終わりは次の行の先頭になる。その行は選んでいない。
		last--
	}
	return selection{
		path: info.Path, fileType: info.FileType, first: start.Line + 1, last: last + 1,
		text: text, modified: info.Modified, workDir: st.WorkDir,
	}, nil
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
