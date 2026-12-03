package client

import (
	"bytes"
	"slices"
)

// 中継の貼り付けの括弧（bracketed paste。#517 の PR #518 のレビューの推奨 1）。
//
// 下の client の端末は、エディタのためにいつも貼り付けの括弧（DECSET 2004）を求めているので、下のペインで貼り付けると、
// 中のコマンドが求めていなくても ESC [ 200 ~ と ESC [ 201 ~ で囲んだ入力が届く。中継は、pty の出力から中のコマンドの
// ESC [ ? 2004 h と ESC [ ? 2004 l を追い（pasteModeTracker）、求めていない間は、入力から括弧の印を外して中身だけを書く（pasteFilter）。
// 下の端末の DECSET 2004 は変えない。追うのは単独の形だけで、ほかの番号と ; でまとめた形（ESC [ ? 1049 ; 2004 h）は読まない。

var (
	pasteModeOn  = []byte("\x1b[?2004h")
	pasteModeOff = []byte("\x1b[?2004l")
	pasteOpen    = []byte("\x1b[200~")
	pasteClose   = []byte("\x1b[201~")
)

// pasteModeTracker は、pty の出力の中の、貼り付けの括弧を求める列と止める列を追う。ゼロ値は「求めていない」である。
type pasteModeTracker struct {
	// tail は、前の塊の終わりの、列の途中かもしれないバイトである。
	tail []byte
	on   bool
}

// observe は、出力の塊 b を読み、最後に見た列で求めているかを更新して返す。
func (p *pasteModeTracker) observe(b []byte) bool {
	buf := slices.Concat(p.tail, b)
	on, off := bytes.LastIndex(buf, pasteModeOn), bytes.LastIndex(buf, pasteModeOff)
	switch {
	case on > off:
		p.on = true
	case off > on:
		p.on = false
	}
	// 次の塊とまたがる列のために、末尾の列の長さ - 1 バイトを残す。
	keep := min(len(buf), len(pasteModeOn)-1)
	p.tail = append(p.tail[:0:0], buf[len(buf)-keep:]...)
	return p.on
}

// pasteFilter は、入力から貼り付けの括弧の印を外す。印が塊の境目で切れていれば、続きが届くまで保留する。ゼロ値で使える。
type pasteFilter struct {
	pending []byte
}

// strip は、入力の塊 b を足し、括弧の印を外して確定したバイト列を返す。
func (f *pasteFilter) strip(b []byte) []byte {
	buf := slices.Concat(f.pending, b)
	f.pending = nil
	out := make([]byte, 0, len(buf))
	for i := 0; i < len(buf); {
		if buf[i] != 0x1b {
			out = append(out, buf[i])
			i++
			continue
		}
		rest := buf[i:]
		if bytes.HasPrefix(rest, pasteOpen) || bytes.HasPrefix(rest, pasteClose) {
			i += len(pasteOpen)
			continue
		}
		if len(rest) < len(pasteOpen) && (bytes.HasPrefix(pasteOpen, rest) || bytes.HasPrefix(pasteClose, rest)) {
			f.pending = append([]byte(nil), rest...)
			return out
		}
		out = append(out, buf[i])
		i++
	}
	return out
}

// flush は、保留しているバイトを、印の続きが来ないものとしてそのまま返す。
func (f *pasteFilter) flush() []byte {
	b := f.pending
	f.pending = nil
	return b
}
