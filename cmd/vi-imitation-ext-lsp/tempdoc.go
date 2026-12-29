package main

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"unicode/utf8"

	"github.com/piplupflipper/vi-imitation/ext"
)

// 本体が開いていないファイルについて言語サーバーへ問い合わせるときの、一時的な didOpen と didClose を扱う（#1050。FR-515）。
//
// ty 0.0.39 と vtsls 0.3.0 は、didOpen を送っていないファイルの textDocument/documentSymbol に、誤りか null を返す（2026-12-29 に確認）。
// このため、問い合わせる間だけ didOpen で開き、終わったら didClose で閉じる。
//
// 一時的に開いた文書（tempDoc）は、本体のバッファの写し（client.docs）とは別に client.temps に持つ。
// 診断（publishDiagnostics）は docs の文書のものだけを本体へ送るので、一時的に開いている間の文書の診断は捨てられる。
// インレイヒントと pull 型の診断も docs の文書についてだけ問い合わせる。

// tempDocVersion は、一時的に開く文書の版の番号である。
// 本体のバージョン番号は 0 以上なので、利用者が同じファイルを開いた後に、一時的に開いていた間の診断が遅れて届いても、
// 利用者の文書のものと見分けられる（publishDiagnostics は負の番号の診断を捨てる）。
// ty 0.0.39、pyright 1.1.410、gopls 0.25.0、vtsls 0.3.0、lua-language-server 3.18.2 は、-1 の文書に問い合わせに答える（2026-12-29 に確認）。
const tempDocVersion = -1

// maxTempDocBytes は、一時的に開くファイルの大きさの上限である（仮）。超えるファイルは開かない。
// 大きな型の定義のファイル（TypeScript の lib.dom.d.ts は約 2 MB）で、送る全文と返るシンボルの一覧が大きくなりすぎないようにする。
const maxTempDocBytes = 1 << 20

// errDocChanged は、問い合わせの間に、文書が編集されたか、閉じられたか、利用者が開いたことを表す。
var errDocChanged = errors.New("document changed while waiting")

// tempDoc は、言語サーバー proc へ一時的に didOpen を送った文書である。client.mu で守る。
type tempDoc struct {
	proc *proc
	uri  string
	// lines は、didOpen で送った全文の行である。書き換えない。
	lines lines
	// refs は、この文書を使っている heldDoc の数である。0 になったら didClose を送る。
	refs int
}

// heldDoc は、言語サーバーが開いている文書への参照である。
// 利用者の文書（本体のバッファ。temp が nil）か、一時的に開いた文書（temp が nil でない）を指す。使い終えたら release を呼ぶ。
type heldDoc struct {
	c    *client
	proc *proc
	path string
	uri  string
	// lines は、参照を作った時点の文書の行である。書き換えない。
	lines lines
	enc   encoding
	// buffer と version は、利用者の文書のバッファの番号と、参照を作った時点の版の番号である。一時的に開いた文書では 0 である。
	buffer  ext.BufferID
	version ext.Version
	temp    *tempDoc
}

// hold は、パス path の文書への参照を返す。プロセス p が稼働中でなければ errNotReady を返す。
//
// 利用者が開いている文書ならそれを使い、何も送らない。開いていなければ、ファイルを読んで、languageID の文書として didOpen を送る。
// 既に一時的に開いていれば、didOpen を重ねずに、同じ文書を使う。
// ファイルを読む間は mu を持たないので、読んだ後に、利用者の文書と一時的に開いた文書をもう一度探す。
//
// req: FR-515
func (c *client) hold(p *proc, path, languageID string) (*heldDoc, error) {
	if d, err := c.holdOpen(p, path); d != nil || err != nil {
		return d, err
	}
	text, err := readTempDoc(path)
	if err != nil {
		return nil, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if d, err := c.holdOpenLocked(p, path); d != nil || err != nil {
		return d, err
	}
	t := &tempDoc{proc: p, uri: pathToURI(path), lines: strings.Split(strings.TrimSuffix(text, "\n"), "\n")}
	if p.sync.OpenClose {
		c.notify(p, lspDidOpen, didOpenParams{TextDocument: textDocumentItem{
			URI: t.uri, LanguageID: languageID, Version: tempDocVersion, Text: text,
		}})
	}
	if c.temps == nil {
		c.temps = make(map[string]*tempDoc)
	}
	c.temps[path] = t
	return c.holdTemp(t, path), nil
}

// readTempDoc は、一時的に開くファイルの全文を読む。通常のファイルでないもの、maxTempDocBytes を超えるもの、UTF-8 でないものは誤りにする。
func readTempDoc(path string) (string, error) {
	st, err := os.Stat(path)
	switch {
	case err != nil:
		return "", err
	case !st.Mode().IsRegular():
		return "", fmt.Errorf("%s is not a regular file", path)
	case st.Size() > maxTempDocBytes:
		return "", fmt.Errorf("%s is too large (%d bytes)", path, st.Size())
	}
	data, err := os.ReadFile(path) //nolint:gosec // 言語サーバーが定義の場所として返したファイルである
	if err != nil {
		return "", err
	}
	if !utf8.Valid(data) {
		return "", fmt.Errorf("%s is not valid UTF-8", path)
	}
	return string(data), nil
}

// holdOpen は、開いている文書への参照を返す。開いていなければ nil を返す。
func (c *client) holdOpen(p *proc, path string) (*heldDoc, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.holdOpenLocked(p, path)
}

// holdOpenLocked は、mu を持った状態で、利用者の文書か、既に一時的に開いた文書への参照を返す。どちらも無ければ nil を返す。
func (c *client) holdOpenLocked(p *proc, path string) (*heldDoc, error) {
	if c.readyProc() != p {
		return nil, errNotReady
	}
	if d := c.docByPath(path); d != nil {
		cur := d.current()
		return &heldDoc{c: c, proc: p, path: path, uri: d.uri, lines: cur.lines, enc: p.enc, buffer: d.buffer, version: cur.version}, nil
	}
	if t := c.temps[path]; t != nil {
		return c.holdTemp(t, path), nil
	}
	return nil, nil
}

// holdTemp は、mu を持った状態で、一時的に開いた文書 t への参照を作る。
func (c *client) holdTemp(t *tempDoc, path string) *heldDoc {
	t.refs++
	return &heldDoc{c: c, proc: t.proc, path: path, uri: t.uri, lines: t.lines, enc: t.proc.enc, temp: t}
}

// release は、参照を終える。一時的に開いた文書の最後の参照なら、didClose を送る。
// その間に利用者が同じファイルを開いていれば（closeTemp）、文書は利用者のものなので閉じない。
// 言語サーバーが終了していれば、何も送らない。
//
// req: FR-515
func (h *heldDoc) release() {
	c := h.c
	c.mu.Lock()
	defer c.mu.Unlock()
	if h.temp == nil {
		return
	}
	h.temp.refs--
	if h.temp.refs == 0 && c.temps[h.path] == h.temp {
		c.closeTemp(h.temp.proc, h.path)
	}
}

// closeTemp は、mu を持った状態で、一時的に開いた文書があれば外し、プロセス p が稼働中なら didClose を送る。
// 利用者の文書の didOpen の直前（client.didOpen）にも呼ぶ。同じ URI の didOpen を重ねず、利用者の文書の全文と版の番号で開き直すためである。
// 外した文書の参照（heldDoc）は、その後の問い合わせが errDocChanged になる。
//
// req: FR-515
func (c *client) closeTemp(p *proc, path string) {
	t := c.temps[path]
	if t == nil {
		return
	}
	delete(c.temps, path)
	if t.proc == p && c.readyProc() == p && p.sync.OpenClose {
		c.notify(p, lspDidClose, didCloseParams{TextDocument: textDocumentIdentifier{URI: t.uri}})
	}
}

// send は、文書について言語サーバーへリクエスト method を送る。
// 言語サーバーが終了したか、その機能を持たないか、参照を作った後に文書が変わっていれば送らない。
// 返す request は、応答を待つ（wait）ためのもので、どのバッファの操作でもない。
func (h *heldDoc) send(method string, has func(*serverCapabilities) bool, params any) (*request, error) {
	c := h.c
	c.mu.Lock()
	defer c.mu.Unlock()
	switch {
	case c.readyProc() != h.proc:
		return nil, errNotReady
	case !has(&h.proc.caps):
		return nil, errUnsupported
	case h.temp != nil && c.temps[h.path] != h.temp:
		return nil, errDocChanged
	case h.temp == nil:
		if d := c.docs[h.buffer]; d == nil || d.path != h.path || d.current().version != h.version {
			return nil, errDocChanged
		}
	}
	f, err := h.proc.conn.Go(method, params)
	if err != nil {
		return nil, err
	}
	return &request{c: c, future: f, enc: h.enc, path: h.path, lines: h.lines, proc: h.proc}, nil
}
