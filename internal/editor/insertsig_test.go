package editor

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/ext/server"
	"github.com/piplupflipper/vi-imitation/internal/command"
	"github.com/piplupflipper/vi-imitation/internal/option"
)

// fakeSigs は、偽の提供者 compx が答える関数のシグネチャ（名前から、シグネチャと引数の列）である。
var fakeSigs = map[string]struct {
	label  string
	params []string
	count  int
}{
	"foo":  {label: "foo(a int, b string)", params: []string{"a int", "b string"}},
	"bar":  {label: "bar(x float64) int", params: []string{"x float64"}},
	"vari": {label: "vari(format string, args ...any)", params: []string{"format string", "args ...any"}},
	"over": {label: "over(s string, n int)", params: []string{"s string", "n int"}, count: 3},
	"slow": {label: "slow(a int, b int)", params: []string{"a int", "b int"}},
	"long": {
		label: "long(一番目の引数はとても長い名前 int, 二番目の引数もとても長い名前 string, third_argument_with_a_long_name map[string][]int, fourth float64) (結果 string, err error)",
		params: []string{
			"一番目の引数はとても長い名前 int", "二番目の引数もとても長い名前 string", "third_argument_with_a_long_name map[string][]int", "fourth float64",
		},
	},
}

// sigSlowDelay は、slow( と stubborn( のシグネチャの答えの遅れである（pyright の textDocument/signatureHelp の 137〜177 ms より遅くした）。
const sigSlowDelay = 300 * time.Millisecond

// fakeSigCall は、カーソルの前の文字列 before の中で、閉じていない最も内側の呼び出しの関数の名前と、いま打っている引数の番号を返す。
// 二重引用符の中の括弧と , は数えない。
func fakeSigCall(before string) (name string, arg int, ok bool) {
	type call struct {
		name   string
		commas int
	}
	var stack []call
	inStr := false
	for i, r := range before {
		switch {
		case r == '"':
			inStr = !inStr
		case inStr:
		case r == '(':
			j := i
			for j > 0 && ext.IsCompletionWordRune(rune(before[j-1])) {
				j--
			}
			stack = append(stack, call{name: before[j:i]})
		case r == ')' && len(stack) > 0:
			stack = stack[:len(stack)-1]
		case r == ',' && len(stack) > 0:
			stack[len(stack)-1].commas++
		}
	}
	if len(stack) == 0 {
		return "", 0, false
	}
	c := stack[len(stack)-1]
	return c.name, c.commas, true
}

// fakeSignature は、偽の提供者 compx の signatureHelp/request のハンドラーである。LSP の拡張機能と同じく、character は ( と , のときだけ
// 答え、ほかの文字は無いと答える。カーソルの前の閉じていない最も内側の呼び出しの関数で、次のように答える。
//
//   - fakeSigs の関数: そのシグネチャ。引数の番号が引数の数を超えたら、最後の引数（可変長の引数）にする。over は 3 つのうちの 2 つ目
//   - slow: sigSlowDelay の後に、"sig answered seq=N" の知らせを出して答える。取り消されたら誤りで答える
//   - stubborn: 取り消しを無視して sigSlowDelay の後に、問い合わせの番号を含む "stubborn(seq=N)" で答える（遅れて届く古い答え）
//   - hang: 取り消されるまで答えない
//   - crash: 誤りで答える（言語サーバーが落ちた）
//   - nocap: ok を偽で答える（言語サーバーがシグネチャを持たない）
//   - bad: 検査を通らない答え（改行を含む label）
//   - stale: 1 回目は、答える前にファイルの先頭へ行を足してから ok を偽で答え、2 回目から答える
//
// 前の行が ( か , で終わる間は、前の行をつないで呼び出しを探す（引数を 1 行に 1 つずつ書く呼び出し）。
//   - ほか（呼び出しの外を含む）: 無い（ok は真で label は空）
func fakeSignature(s *server.Server) server.AsyncSignatureHelpHandler {
	// hostCtx は、ハンドラーから起こした goroutine が本体へリクエストを送るときの ctx である。ハンドラーの ctx から作った ctx で送ると、
	// ハンドラーが戻る前に goroutine が進んだときに ErrEditInHandler になる（ext/server の Edit の doc。#795）。
	hostCtx := context.Background()
	return func(ctx context.Context, b *server.Buffer, p *ext.SignatureHelpParams, reply func(ext.SignatureHelpResult, error)) {
		if p.Trigger.Kind == ext.SignatureHelpTriggerCharacter && p.Trigger.Character != "(" && p.Trigger.Character != "," {
			reply(ext.SignatureHelpResult{OK: true}, nil)
			return
		}
		before := b.Line(p.Position.Line)[:p.Position.Byte]
		// 引数を 1 行に 1 つずつ書く呼び出し: 前の行が ( か , で終わる間は、前の行をつないで見る。
		for l := p.Position.Line - 1; l >= 0; l-- {
			prev := strings.TrimSpace(b.Line(l))
			if !strings.HasSuffix(prev, "(") && !strings.HasSuffix(prev, ",") {
				break
			}
			before = prev + " " + before
		}
		name, arg, ok := fakeSigCall(before)
		if !ok {
			reply(ext.SignatureHelpResult{OK: true}, nil)
			return
		}
		switch name {
		case "stubborn":
			res := ext.SignatureHelpResult{OK: true, Label: fmt.Sprintf("stubborn(seq=%d)", p.Seq)}
			go func() {
				time.Sleep(sigSlowDelay)
				reply(res, nil)
			}()
			return
		case "hang":
			go func() {
				<-ctx.Done()
				reply(ext.SignatureHelpResult{}, ctx.Err())
			}()
			return
		case "crash":
			reply(ext.SignatureHelpResult{}, errors.New("language server exited"))
			return
		case "nocap":
			reply(ext.SignatureHelpResult{}, nil)
			return
		case "bad":
			reply(ext.SignatureHelpResult{OK: true, Label: "bad(\nx)"}, nil)
			return
		case "stale":
			// 1 回目は、答える前にファイルの先頭へ "# edited" の行を buffer/edit で足し（キーを経ずに版が進む）、ok を偽で答える
			// （拡張機能の写しの版が違ったときの答えと同じ形）。2 回目からは stale(x int) で答える。
			if b.Line(0) == "# edited" {
				reply(ext.SignatureHelpResult{OK: true, Label: "stale(x int)", Active: &ext.SignatureParameter{Start: 6, End: 11}}, nil)
				return
			}
			id, version := b.ID(), b.Version()
			go func() {
				res, err := s.Edit(hostCtx, ext.BufferEditParams{
					Buffer: id, Transaction: ext.Transaction{BaseVersion: version, Edits: []ext.Edit{{Text: "# edited\n"}}},
				})
				if err != nil || !res.Applied {
					// 編集が適用されないと、問い直しの条件が成り立たない。理由を、待ちきれないときの message に残す。
					_ = s.ShowMessage(ext.MessageError, fmt.Sprintf("stale edit: base=%d result=%+v err=%v", version, res, err))
				}
				reply(ext.SignatureHelpResult{}, nil)
			}()
			return
		}
		sig, ok := fakeSigs[name]
		if !ok {
			reply(ext.SignatureHelpResult{OK: true}, nil)
			return
		}
		res := ext.SignatureHelpResult{OK: true, Label: sig.label}
		if sig.count > 0 {
			res.Count, res.Index = sig.count, 1
		}
		param := sig.params[min(arg, len(sig.params)-1)]
		i := strings.Index(sig.label, param)
		res.Active = &ext.SignatureParameter{Start: i, End: i + len(param)}
		if name != "slow" {
			reply(res, nil)
			return
		}
		go func() {
			select {
			case <-time.After(sigSlowDelay):
				_ = s.ShowMessage(ext.MessageInfo, fmt.Sprintf("sig answered seq=%d", p.Seq))
				reply(res, nil)
			case <-ctx.Done():
				reply(ext.SignatureHelpResult{}, ctx.Err())
			}
		}()
	}
}

// sigInfo は、読み込んでいる client のシグネチャの窓の、シグネチャと、いまの引数（無ければ空）である。出していなければ label は空。
type sigInfo struct {
	label, active string
	count, index  int
}

// sigOf は、イベントループの goroutine で、シグネチャの窓を返す。
func sigOf(e *Editor) sigInfo {
	s := e.here().uiSignature()
	if s == nil {
		return sigInfo{}
	}
	si := sigInfo{label: s.Label, count: s.Count, index: s.Index}
	if s.Active {
		si.active = s.Label[s.ActiveStart:s.ActiveEnd]
	}
	return si
}

// sig は、キーの処理が終わった後のシグネチャの窓を返す。
func (h *harness) sig() (si sigInfo) {
	h.settleInsert()
	h.e.do(func() { si = sigOf(h.e) })
	return si
}

// waitSig は、シグネチャの窓が label（空なら出していない）で、いまの引数が active になるまで待つ。
func (h *harness) waitSig(label, active string) {
	h.t.Helper()
	h.settleInsert()
	h.eventually(fmt.Sprintf("シグネチャ %q の %q", label, active), func() bool {
		si := sigOf(h.e)
		return si.label == label && si.active == active
	})
}

// sigSentCount は、送った signatureHelp/request の数を返す。
func (h *harness) sigSentCount() (n uint64) {
	h.e.do(func() { n = h.e.insertSig.sent })
	return n
}

// sigPending は、読み込んでいる client のシグネチャの、答えを待っている問い合わせがあるかを返す。
func (h *harness) sigPending() (p bool) {
	h.e.do(func() { p = h.e.isig != nil && h.e.isig.pending != 0 })
	return p
}

// noSigLeft は、シグネチャの窓を出しておらず、答えを待っている問い合わせも、画面に窓の残りも無いことを確かめる。
func (h *harness) noSigLeft(what string) {
	h.t.Helper()
	h.waitSig("", "")
	if h.sigPending() {
		h.t.Errorf("%s: 答えを待っている問い合わせが残った", what)
	}
	if scr := h.term.screen(); strings.Contains(scr, "a int,") || strings.Contains(scr, "b string)") {
		h.t.Errorf("%s: 窓が画面に残った:\n%s", what, scr)
	}
}

// ( と , の後に問い合わせ、カーソルの行の上に関数のシグネチャを出し、いまの引数を強調する。出している間は打つたびに問い合わせ直し、
// 引数を打ち進めると強調が移る。入れ子の呼び出しでは内側の関数を出し、閉じると外側に戻る。可変長の引数では最後の引数に留まる。
// シグネチャが複数なら番号と数を添える。語の文字だけでは問い合わせない（FR-428）。
//
// req: FR-428
func TestInsertSignatureShowAndMove(t *testing.T) {
	h := startInsertComplete(t, "\n\n\n", Config{})
	var def bool
	h.e.do(func() { def = h.e.options.Get(option.CompletionSignature).Bool() })
	if !def {
		t.Fatal("completion.signature の既定が偽")
	}
	before := h.sigSentCount()
	h.keys("jjifoo")
	h.settleInsert()
	if n := h.sigSentCount(); n != before {
		t.Errorf("語の文字で問い合わせた: %d → %d", before, n)
	}
	h.keys("(")
	h.waitSig("foo(a int, b string)", "a int")
	// 画面の 1 行目はタブの行で、カーソルの行は 4 行目、窓はその上の 3 行目である。
	h.waitScreen("カーソルの行の上の窓", func(scr string) bool {
		return strings.Contains(strings.Split(scr, "\n")[2], "foo(a int, b string)")
	})
	h.keys("x, ")
	h.waitSig("foo(a int, b string)", "b string")
	h.keys("bar(")
	h.waitSig("bar(x float64) int", "x float64")
	h.keys("1)")
	h.waitSig("foo(a int, b string)", "b string")
	h.keys(")")
	h.noSigLeft("閉じの )")
	if got := h.text(); got != "\n\nfoo(x, bar(1))" {
		t.Fatalf("中身 = %q", got)
	}
	// 可変長の引数と、複数のシグネチャ。
	h.keys("<CR>vari(f, a, b, c")
	h.waitSig("vari(format string, args ...any)", "args ...any")
	h.keys(") + over(")
	h.waitSig("over(s string, n int)", "s string")
	if si := h.sig(); si.count != 3 || si.index != 1 {
		t.Errorf("複数のシグネチャ = %+v", si)
	}
	h.waitScreen("番号と数", func(scr string) bool { return strings.Contains(scr, "over(s string, n int) (2/3)") })
	// 言語サーバーの triggerCharacters に無い文字（.）の問い合わせの答えを待つ間に ( まで続けて打っても、( の位置のシグネチャを出す
	// （fmt.Printf( と速く打ったとき。. の契機のまま問い直すと、拡張機能が無いと答える）。
	h.keys(")<CR>x.bar(")
	h.waitSig("bar(x float64) int", "x float64")
}

// 窓を閉じる契機（FR-428）: 関数の呼び出しを打ち終えた（閉じの )）、<Esc> でインサートモードを抜けた、関数の呼び出しの外の行へ
// 移った（<CR>。問い直して答えが空）、( を <BS> で消した。文字列の中の , では、関数の呼び出しの外なら窓を出さず、呼び出しの中なら
// 引数を進めない。どの場面でも、窓と答えを待っている問い合わせが残らない。
//
// req: FR-428
func TestInsertSignatureClose(t *testing.T) {
	h := startInsertComplete(t, "\n\n\n", Config{})
	h.keys("jji")
	for _, tt := range []struct {
		name, keys string
		// after は、窓を出した後に打つキーである。
		after string
	}{
		{"打ち終えた", "foo(a, b", ")"},
		{"<Esc>", "foo(a", "<Esc>"},
		{"呼び出しの外の行への <CR>", "foo(a", "<CR>"},
		{"( を <BS> で消した", "foo(", "<BS>"},
		{"呼び出しの中の , の後の )", `foo("a,b"`, ")"},
	} {
		h.keys(tt.keys)
		h.waitSig("foo(a int, b string)", map[bool]string{true: "b string", false: "a int"}[tt.keys == "foo(a, b"])
		h.keys(tt.after)
		h.noSigLeft(tt.name)
		if h.imenu().mode != command.ModeInsert {
			h.keys("o")
		} else {
			h.keys("<End><CR>")
		}
		h.settleInsert()
	}
	// 呼び出しの外の文字列の中の , では出さない。
	h.keys(`x = "a,b"`)
	time.Sleep(100 * time.Millisecond)
	h.noSigLeft("文字列の中の ,")
	// 呼び出しの中の文字列の , では、引数を進めない。
	h.keys(`<CR>foo("a,`)
	h.waitSig("foo(a int, b string)", "a int")
	h.keys(`b", `)
	h.waitSig("foo(a int, b string)", "b string")
}

// 言語サーバーが遅くても（slow は 300 ms。pyright の 137〜177 ms より遅い）、キーの処理は答えを待たない。次の問い合わせを送るときに、
// 答えを待っている前の問い合わせを取り消すので、問い合わせは溜まらない（答えを待つのはいつも 1 つで、拡張機能も前のものを取り消した）。
// 取り消した問い合わせの答えが後から届いても窓に出さず、窓を閉じた後に届いた答えも出さない（FR-428）。
//
// req: FR-428
func TestInsertSignatureSlowServer(t *testing.T) {
	h := startInsertComplete(t, "\n\n\n", Config{})
	h.keys("jjislow")
	h.settleInsert()
	before := h.sigSentCount()
	const commas = 10
	// キーの間を 15 ms 空けて、どの問い合わせも拡張機能の写しの版と合う（言語サーバーへ送られる）ようにする。
	for i, k := range "(" + strings.Repeat(",", commas) {
		start := time.Now()
		h.keys(string(k))
		h.settleInsert()
		if e := time.Since(start); e >= sigSlowDelay/2 {
			t.Errorf("%d 個目のキーの処理に %v かかった（答えを待った）", i+1, e)
		}
		time.Sleep(15 * time.Millisecond)
	}
	if sent := h.sigSentCount() - before; sent < commas+1 {
		t.Fatalf("送った問い合わせ = %d, want >= %d", sent, commas+1)
	}
	h.waitSig("slow(a int, b int)", "b int")
	// 拡張機能が最後まで答えたのは、最後の問い合わせだけである（前のものは取り消され、言語サーバーの答えを待ち続けなかった）。
	time.Sleep(sigSlowDelay + 100*time.Millisecond)
	var answered []string
	h.e.do(func() {
		for _, m := range h.e.msgHistory {
			if strings.HasPrefix(m.Text, "sig answered") {
				answered = append(answered, m.Text)
			}
		}
	})
	if len(answered) != 1 {
		t.Errorf("最後まで答えた問い合わせ = %q", answered)
	}

	// 取り消しを無視して遅れて届く古い答えは、窓に出さない。
	var seq uint64
	h.e.do(func() { seq = h.e.insertSig.seq })
	h.keys("<Esc>ostubborn(")
	h.settleInsert()
	time.Sleep(50 * time.Millisecond)
	h.keys(",")
	first, second := fmt.Sprintf("stubborn(seq=%d)", seq+1), fmt.Sprintf("stubborn(seq=%d)", seq+2)
	deadline := time.Now().Add(sigSlowDelay * 3)
	for time.Now().Before(deadline) {
		si := h.sig()
		if si.label == first {
			t.Fatalf("取り消した問い合わせの答え %q を出した", first)
		}
		if si.label == second {
			break
		}
		time.Sleep(2 * time.Millisecond)
	}
	h.waitSig(second, "")
	// 答えを待つ間に <Esc> で閉じたら、後から届いた答えを出さない。
	for _, k := range []string{"<Esc>"} {
		h.keys("<Esc>ostubborn(")
		h.settleInsert()
		if !h.sigPending() {
			t.Fatal("答えを待っていない（試験の前提が崩れた）")
		}
		h.keys(k)
		time.Sleep(sigSlowDelay + 150*time.Millisecond)
		h.noSigLeft(k + " の後の答え")
		if strings.Contains(h.term.screen(), "stubborn(seq=") {
			t.Errorf("%s の後に届いた答えを描いた:\n%s", k, h.term.screen())
		}
	}
}

// 答えが誤り（言語サーバーが落ちた）、ok が偽（言語サーバーがシグネチャを持たない）、検査を通らないときは、窓を閉じる。
// 取り消されるまで答えない言語サーバーでも、インサートモードを抜けると待っている問い合わせは残らない。シグネチャを名乗る提供者が
// 無ければ問い合わせない（FR-428）。
//
// req: FR-428
func TestInsertSignatureFailures(t *testing.T) {
	h := startInsertComplete(t, "\n\n\n", Config{})
	h.keys("jji")
	for _, name := range []string{"crash", "nocap", "bad"} {
		h.keys("foo(")
		h.waitSig("foo(a int, b string)", "a int")
		h.keys(name + "(")
		h.noSigLeft(name)
		h.keys("<CR>")
	}
	h.keys("hang(")
	h.settleInsert()
	if !h.sigPending() {
		t.Fatal("hang の答えを待っていない（試験の前提が崩れた）")
	}
	h.keys("<Esc>")
	h.noSigLeft("hang の後の <Esc>")

	// 補完だけを名乗る提供者には問い合わせない。
	term := newFakeTerm()
	term.w, term.h = 80, 24
	dir := writeFiles(t, map[string]string{"a.compft": "\n\n"})
	h = startTerm(t, term, Config{
		WorkDir: dir, Extensions: completionSpecsOps(t, ext.OpCompletion), FileTypes: map[string]string{".compft": "compft"},
	}, "a.compft")
	h.waitSeen("compx open")
	h.keys("jifoo(a, ")
	time.Sleep(100 * time.Millisecond)
	h.noSigLeft("提供者が無い")
	if n := h.sigSentCount(); n != 0 {
		t.Errorf("提供者が無いのに問い合わせた: %d", n)
	}
}

// completion.signature か completion.enabled が偽なら、問い合わせず出さない（FR-435、FR-429）。マクロとドットリピートの再生中は
// 問い合わせず、窓を出さない。窓はキーを読まないので、記録には打ったキーがそのまま残る（FR-428）。
//
// req: FR-428, FR-435
func TestInsertSignatureSettingsAndReplay(t *testing.T) {
	for _, opt := range []string{option.CompletionSignature, option.CompletionEnabled} {
		h := startInsertComplete(t, "\n\n", Config{Options: map[string]option.Value{opt: option.BoolValue(false)}})
		h.keys("ifoo(a, ")
		time.Sleep(100 * time.Millisecond)
		h.noSigLeft(opt + " が偽")
		if n := h.sigSentCount(); n != 0 {
			t.Errorf("%s が偽で問い合わせた: %d", opt, n)
		}
		// 実行中に真へ戻すと、次の契機から出す。
		h.keys("<Esc>:option.set " + opt + " true<CR>ofoo(")
		h.waitSig("foo(a int, b string)", "a int")
		// 出している間に偽にすると、すぐに出さない。
		h.keys("<Esc>:option.set " + opt + " false<CR>a")
		h.noSigLeft(opt + " を偽に戻した")
	}

	h := startInsertComplete(t, "\n\n\n\n", Config{})
	h.keys("qaifoo(a, b)<Esc>q")
	h.settleInsert()
	if got := h.regOf('a').Text; got != "ifoo(a, b)\x1b" {
		t.Errorf("記録 = %q", got)
	}
	sent := h.sigSentCount()
	h.keys("j@aj.")
	h.settleInsert()
	if n := h.sigSentCount(); n != sent {
		t.Errorf("再生で問い合わせた: %d → %d", sent, n)
	}
	if got := h.text(); got != "foo(a, b)\nfoo(a, b)\nfoo(a, b)\n" {
		t.Errorf("再生の後の中身 = %q", got)
	}
	h.noSigLeft("再生の後")
}

// 引数を打っている途中で補完の候補を選ぶと、補完の一覧、説明の窓、シグネチャの窓が同時に出る。シグネチャの窓は一覧と反対の側に
// 置き、3 つの窓とカーソルの行は重ならない。画面の上端と下端、狭いペイン、低いペインで確かめる。確定の結果（入れる文字列と記録）は
// シグネチャの窓があっても変わらない（FR-428。基本設計 6.3 の 2/2 の「窓の置き場所」）。
//
// req: FR-428
func TestInsertSignatureWithMenu(t *testing.T) {
	for _, tt := range []struct {
		name string
		w, h int
		// line は、打つ行（0 から）である。lines は、ファイルの行の数である。
		line, lines int
		// sig は、シグネチャの窓を出すか（反対の側に 1 行でも取れるか）である。
		sig bool
	}{
		{"中ほど", 80, 24, 8, 20, true},
		{"上端", 80, 24, 0, 20, false},
		{"下端", 80, 24, 19, 20, true},
		{"狭いペイン", 40, 24, 8, 20, true},
		{"低いペイン", 80, 8, 2, 5, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			term := newFakeTerm()
			term.w, term.h = tt.w, tt.h
			h := startInsertCompleteTerm(t, term, strings.Repeat("\n", tt.lines), Config{
				Options: map[string]option.Value{option.CompletionDocumentationDelayMs: option.IntValue(0)},
			})
			if tt.line > 0 {
				h.keys(fmt.Sprintf("%dG", tt.line+1))
			}
			h.keys("qaifoo(x, dq")
			h.waitIMenu(docCandNames)
			h.keys("<Tab>")
			h.waitIDoc("dqfast の説明")
			if tt.sig {
				h.waitSig("foo(a int, b string)", "b string")
			}
			rows := strings.Split(h.term.screen(), "\n")
			var sigRows, menuRows []int
			cursorRow := -1
			for i, r := range rows {
				switch {
				case strings.Contains(r, "foo(x, dq"):
					cursorRow = i
				case strings.Contains(r, "foo(a int"):
					sigRows = append(sigRows, i)
				case strings.Contains(r, "dqslow"):
					menuRows = append(menuRows, i)
				}
				if strings.Contains(r, "dqfast の説明") && strings.Contains(r, "foo(a int") {
					t.Errorf("説明の窓とシグネチャの窓が同じ行 %d にある: %q", i, r)
				}
			}
			if cursorRow < 0 || len(menuRows) != 1 {
				t.Fatalf("カーソルの行 %d、一覧の行 %v:\n%s", cursorRow, menuRows, strings.Join(rows, "\n"))
			}
			if !tt.sig {
				if len(sigRows) != 0 {
					t.Errorf("反対の側に行が無いのに出した:\n%s", strings.Join(rows, "\n"))
				}
			} else if len(sigRows) != 1 || (sigRows[0] < cursorRow) == (menuRows[0] < cursorRow) {
				t.Errorf("シグネチャの行 %v、カーソルの行 %d、一覧の行 %v:\n%s", sigRows, cursorRow, menuRows, strings.Join(rows, "\n"))
			}
			// 確定は、シグネチャの窓があっても同じ。
			h.keys("<CR>)<Esc>q")
			h.noSigLeft("確定して閉じた後")
			if got := h.regOf('a').Text; got != "ifoo(x, dq\b\bdqfast)\x1b" {
				t.Errorf("記録 = %q", got)
			}
			cur := h.cursor()
			if l := strings.Split(h.text(), "\n")[cur.Line]; l != "foo(x, dqfast)" {
				t.Errorf("確定の後の行 = %q", l)
			}
		})
	}
}

// 窓を出している間に別の行へ移っても（<CR> で改行した、矢印で移った）閉じずに問い直し、答えにシグネチャがあれば出し続け、
// 無ければ閉じる（引数を 1 行に 1 つずつ書く呼び出し。blink.cmp と同じ。#689 のレビューの裁定要 1）。行を移り続けても打鍵は答えを
// 待たず、問い合わせは溜まらない。移る前の問い合わせの答えが後から届いても出さない（FR-428）。
//
// req: FR-428
func TestInsertSignatureMultiLine(t *testing.T) {
	h := startInsertComplete(t, "\n\n\n\n\n\n", Config{})
	const foo = "foo(a int, b string)"
	h.keys("ifoo(")
	h.waitSig(foo, "a int")
	h.keys("<CR>")
	h.waitSig(foo, "a int")
	if h.sigSentCount() == 0 || h.cursor().Line != 1 {
		t.Fatalf("<CR> の後のカーソル = %+v", h.cursor())
	}
	h.keys("1,")
	h.waitSig(foo, "b string")
	h.keys("<CR>")
	h.waitSig(foo, "b string")
	// 矢印で上の行（1, の行の先頭）へ移ると、そこは 1 つ目の引数の中である。
	h.keys("<Up>")
	h.waitSig(foo, "a int")
	// 呼び出しの外の行へ移ると、答えが空なので閉じる。
	h.keys("<Down><Down>")
	h.noSigLeft("呼び出しの外の行へ移った")
	if got := h.text(); !strings.HasPrefix(got, "foo(\n1,\n\n") {
		t.Fatalf("中身 = %q", got)
	}

	// 遅い言語サーバーで行を移り続けても、キーの処理は答えを待たず、最後の問い合わせのほかは取り消す。
	// slow(、1,、空の行の 3 行は、どれも slow の呼び出しの中である。
	h.keys("<Esc>Goslow(<CR>1,<CR>")
	h.waitSig("slow(a int, b int)", "b int")
	h.e.do(func() { h.e.msgHistory = nil })
	for i := range 20 {
		start := time.Now()
		h.keys(map[bool]string{true: "<Up>", false: "<Down>"}[i%2 == 0])
		h.settleInsert()
		if e := time.Since(start); e >= sigSlowDelay/2 {
			t.Errorf("%d 回目の矢印の処理に %v かかった（答えを待った）", i+1, e)
		}
		time.Sleep(15 * time.Millisecond)
	}
	if !h.sigPending() {
		t.Fatal("答えを待っていない（試験の前提が崩れた）")
	}
	time.Sleep(sigSlowDelay + 150*time.Millisecond)
	var answered []string
	h.e.do(func() {
		for _, m := range h.e.msgHistory {
			if strings.HasPrefix(m.Text, "sig answered") {
				answered = append(answered, m.Text)
			}
		}
	})
	if len(answered) != 1 {
		t.Errorf("最後まで答えた問い合わせ = %q", answered)
	}
	h.waitSig("slow(a int, b int)", "b int")

	// 移る前の問い合わせの答え（取り消しを無視して遅れて届く）は出さず、移った後の問い直しの答えを出す。
	var seq uint64
	h.keys("<Esc>Gostubborn(")
	h.settleInsert()
	h.e.do(func() { seq = h.e.insertSig.seq })
	h.keys("<CR>")
	old, cur := fmt.Sprintf("stubborn(seq=%d)", seq), fmt.Sprintf("stubborn(seq=%d)", seq+1)
	deadline := time.Now().Add(sigSlowDelay * 3)
	for time.Now().Before(deadline) {
		si := h.sig()
		if si.label == old {
			t.Fatalf("移る前の問い合わせの答え %q を出した", old)
		}
		if si.label == cur {
			break
		}
		time.Sleep(2 * time.Millisecond)
	}
	h.waitSig(cur, "")
}

// インサートモードに入ったとき、カーソルの前が語の文字でも空白でもない文字なら問い合わせる（ci(、f( の後の <Esc>a、foo(a, の行の A）。
// 言語サーバーへ送るかは拡張機能が決める。行の先頭と語の文字の後では問い合わせない。マクロの再生中は問い合わせない（blink.cmp の
// 既定の show_on_insert_on_trigger_character。#689 のレビューの裁定要 2。FR-428）。
//
// req: FR-428
func TestInsertSignatureInsertEnter(t *testing.T) {
	h := startInsertComplete(t, "foo(1, 2)\nfoo(a,\nfoo\n\n", Config{})
	const foo = "foo(a int, b string)"
	h.keys("f1ci(")
	h.waitSig(foo, "a int")
	if got := strings.Split(h.text(), "\n")[0]; got != "foo()" {
		t.Fatalf("ci( の後の行 = %q", got)
	}
	h.keys("<Esc>")
	h.noSigLeft("<Esc>")
	h.keys("a")
	h.waitSig(foo, "a int")
	h.keys("<Esc>jA")
	h.waitSig(foo, "b string")
	h.keys("<Esc>")
	h.noSigLeft("<Esc>")
	sent := h.sigSentCount()
	h.keys("jA<Esc>jo<Esc>")
	h.settleInsert()
	if n := h.sigSentCount(); n != sent {
		t.Errorf("語の文字の後と行の先頭で入って問い合わせた: %d → %d", sent, n)
	}
	// マクロの再生中は、カーソルの前が ( でも問い合わせない。
	h.keys("ggqaA<Esc>q")
	h.settleInsert()
	sent = h.sigSentCount()
	h.keys("@a")
	h.settleInsert()
	if n := h.sigSentCount(); n != sent {
		t.Errorf("再生で問い合わせた: %d → %d", sent, n)
	}
	h.noSigLeft("再生の後")
}

// 答えが ok の偽でも、問い合わせを送った後に、この client のキーを経ずに版が進んでいれば（拡張機能の編集）、閉じずに同じ契機で
// 問い直す（拡張機能の写しの版が違ったときの ok の偽と見分けられないため。#689 のレビューの推奨 1。FR-428）。
//
// req: FR-428
func TestInsertSignatureStaleRetry(t *testing.T) {
	h := startInsertComplete(t, "\n\n", Config{})
	h.keys("istale(")
	h.waitSig("stale(x int)", "x int")
	if got := h.text(); !strings.HasPrefix(got, "# edited\nstale(") {
		t.Fatalf("中身 = %q", got)
	}
}
