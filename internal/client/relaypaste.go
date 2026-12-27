package client

import (
	"bytes"
	"slices"
	"strings"
)

// 中継の貼り付けの括弧（bracketed paste。#517 の PR #518 のレビューの推奨 1）。
//
// 下の client の端末は、エディタのためにいつも貼り付けの括弧（DECSET 2004）を求めているので、下のペインで貼り付けると、
// 中のコマンドが求めていなくても ESC [ 200 ~ と ESC [ 201 ~ で囲んだ入力が届く。中継は、pty の出力から中のコマンドの
// DECSET と DECRST（ESC [ ? 番号 ; 番号 … h と l）を追い、番号のどれかが 2004 なら求めを覚え（pasteModeTracker。
// ESC [ ? 1049 ; 2004 h のようにまとめた形も読む。PR #518 の再レビューの推奨 3）、求めていない間は、入力から括弧の印を外して
// 中身だけを書く（stripPasteMarks）。下の端末の DECSET 2004 は変えない。

var (
	pasteOpen  = []byte("\x1b[200~")
	pasteClose = []byte("\x1b[201~")
)

// privateModeMax は、pasteModeTracker が読む DECSET と DECRST の列の長さの上限である（仮）。これより長い列は読まない。
const privateModeMax = 64

// pasteModeTracker は、pty の出力の中の、貼り付けの括弧を求める列と止める列を追う。ゼロ値は「求めていない」である。
type pasteModeTracker struct {
	// tail は、前の塊の終わりの、列の途中かもしれないバイトである。
	tail []byte
	on   bool
}

// observe は、出力の塊 b を読み、2004 を含む DECSET か DECRST を見たら求めているかを更新して返す。
func (p *pasteModeTracker) observe(b []byte) bool {
	buf := slices.Concat(p.tail, b)
	p.tail = nil
	for i := 0; i < len(buf); i++ {
		if buf[i] != 0x1b {
			continue
		}
		n, set, has2004, partial := privateMode(buf[i:])
		if partial {
			p.tail = slices.Clone(buf[i:])
			break
		}
		if n == 0 {
			continue
		}
		if has2004 {
			p.on = set
		}
		i += n - 1
	}
	return p.on
}

// privateMode は、ESC で始まる b の先頭が DECSET か DECRST（ESC [ ? 番号 ; … h か l）なら、その長さと、h か（set）と、
// 番号に 2004 があるかを返す。列の途中で b が終わっていれば partial を true にする。列でなければ n は 0 である。
func privateMode(b []byte) (n int, set, has2004, partial bool) {
	const prefix = "\x1b[?"
	for i := 1; i < len(prefix); i++ {
		if i >= len(b) {
			return 0, false, false, true
		}
		if b[i] != prefix[i] {
			return 0, false, false, false
		}
	}
	for i := len(prefix); i < len(b) && i < privateModeMax; i++ {
		switch c := b[i]; {
		case c >= '0' && c <= '9', c == ';':
		case c == 'h' || c == 'l':
			has := slices.Contains(strings.Split(string(b[len(prefix):i]), ";"), "2004")
			return i + 1, c == 'h', has, false
		default:
			return 0, false, false, false
		}
	}
	if len(b) < privateModeMax {
		return 0, false, false, true
	}
	return 0, false, false, false
}

// pasteInputTracker は、入力の中の貼り付けの括弧の印を追い、貼り付けの途中（始まりの印の後で、終わりの印がまだ来ていない）かを返す。
// ゼロ値は「途中でない」である。2 つの経路の入力を 1 つの列として読むので、片方の経路の印の途中にもう片方の入力が挟まると、その印を見落とす。
type pasteInputTracker struct {
	// tail は、前の塊までの終わりの、印の途中かもしれないバイトである。印の長さより短いので、同じ印を 2 度読まない。
	tail []byte
	open bool
}

// observe は、入力の塊 b を読み、b の後が貼り付けの途中かを返す。塊の境目で切れた印も読む。印がいくつあっても、最後の印で決める。
func (p *pasteInputTracker) observe(b []byte) bool {
	buf := slices.Concat(p.tail, b)
	if begin, end := bytes.LastIndex(buf, pasteOpen), bytes.LastIndex(buf, pasteClose); begin != end { // 等しいのは、どちらも無いときだけである
		p.open = begin > end
	}
	p.tail = slices.Clone(buf[max(0, len(buf)-len(pasteOpen)+1):])
	return p.open
}

// stripPasteMarks は、入力の塊 b から貼り付けの括弧の印を外したものを返す。
// 印が塊の境目で切れていても保留せず、切れた印はそのまま書く（<Esc> の単独や ESC [ 20 ~ の F9 を遅らせない。PR #518 の再レビューの推奨 1）。
// 端末は貼り付けを 1 回の書き込みで送り、server は溜まった入力をまとめて送るので、印が切れるのはまれと見た。
func stripPasteMarks(b []byte) []byte {
	if !bytes.Contains(b, pasteOpen) && !bytes.Contains(b, pasteClose) {
		return b
	}
	b = bytes.ReplaceAll(b, pasteOpen, nil)
	return bytes.ReplaceAll(b, pasteClose, nil)
}
