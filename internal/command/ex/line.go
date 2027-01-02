package ex

import (
	"slices"
	"strings"

	"github.com/piplupflipper/vi-imitation/internal/buffer"
)

// Line は、"|" で区切った Ex コマンドの行を、左から 1 件ずつ実行している途中の状態である。NewLine で作り、Execute に渡す。
//
// Execute は、呼び出し側の動作（Result.Actions）か外部のコマンド（Result.Shell）を求めるコマンドを 1 件実行したら、そこで戻る。
// 呼び出し側は動作を行い、成り立ったら、動作の後のバッファとカーソルで、同じ Line をもう一度 Execute に渡す。
// 動作が失敗したら、Line を捨てる。右のコマンドは実行されない（Vim と同じ）。
//
// 行が終わるまで残す値（行った動作と、書き出しの間に編集されたバッファ）も持つので、問いの答えや端末を渡した書き出しを待つ間は、
// 呼び出し側が Line を持っておけば、待った後に続きから実行できる。
type Line struct {
	// src と base は、まだ実行していない部分と、その先頭のコマンドラインの中の位置である。
	src  string
	base int
	// more は、まだ実行していないコマンドがあるかである。
	more bool
	// confirmed は、逆順の範囲を入れ替えてよいと答えた問いである（Confirm.Accept）。次の Execute が使って nil にする。
	confirmed *Confirm
	// done は、呼び出し側が行い終えた動作を、行った順に並べたものである（Did）。
	done []Action
	// edited は、この行の書き出しの間に編集され、書いた中身と違っているバッファである（NoteEdited）。
	edited []*buffer.Buffer
	// interrupted は、この行の動作の途中で、利用者が待ちをやめたかである（NoteInterrupted）。
	interrupted bool
	// left は、待つ間に、行を打った画面が替わった理由の文である（NoteLeft）。替わっていなければ空である。
	left string
}

// NewLine は、コマンドラインの文字列 cmdline を、先頭のコマンドから実行する Line を返す。
func NewLine(cmdline string) *Line { return &Line{src: cmdline, more: true} }

// More は、まだ実行していないコマンドがあるかを返す。
func (l *Line) More() bool { return l.more }

// Rest は、まだ実行していないコマンドの文字列を、先頭と末尾の空白と、先頭の ":" と空のコマンドを除いて返す。
// 実行するコマンドが残っていなければ（行が終わった、"|" の後が空か注釈だけである）、ok が false である。
// 呼び出し側が、残りを実行しなかったことを利用者に知らせるために使う。
func (l *Line) Rest() (rest string, ok bool) {
	if !l.more {
		return "", false
	}
	rest = trimCommand(l.src)
	return rest, rest != ""
}

// trimCommand は、コマンドの列 src から、先頭と末尾の空白と、先頭の ":" と空のコマンドを除く。注釈だけなら空を返す。
func trimCommand(src string) string {
	src = strings.TrimSpace(strings.TrimLeft(src, " \t:|"))
	if strings.HasPrefix(src, `"`) {
		return ""
	}
	return src
}

// NoteInterrupted は、この行の動作の途中で、利用者が <C-c> で待ち（保存の前の整形）をやめたことを記録する。
// 呼び出し側は、その動作が成り立っても、行の残りを実行しない。動作が問いか端末を渡した書き出しを待った後も判定できるように、行が持つ。
func (l *Line) NoteInterrupted() { l.interrupted = true }

// Interrupted は、この行の動作の途中で、利用者が待ちをやめたか（NoteInterrupted）を返す。
func (l *Line) Interrupted() bool { return l.interrupted }

// NoteLeft は、この行の動作が問いか端末を渡した書き出しを待つ間に、行を打った画面が、行の動作によらずに替わったことを記録する。
// why は、利用者への知らせに使う理由の文である。呼び出し側は、行の残りを実行しない。続けて何度待っても判定できるように、行が持つ。
func (l *Line) NoteLeft(why string) { l.left = why }

// Left は、NoteLeft で記録した理由の文を返す。記録が無ければ空を返す。
func (l *Line) Left() string { return l.left }

// QuitNext は、次に実行するコマンドが、範囲の無い :q（省略形と ! の付いたものを含む）かを返す。
// 名前は、Execute と同じ読み方で読み、本体の Ex コマンドの表で引く。別名は :q とみなさない。
func (l *Line) QuitNext() bool {
	rest, ok := l.Rest()
	if !ok {
		return false
	}
	cmd := lookup(readName(&scanner{src: rest}))
	return cmd != nil && cmd == lookup("quit")
}

// Did は、呼び出し側が、この行の動作 a を行い終えたことを記録する。
func (l *Line) Did(a Action) { l.done = append(l.done, a) }

// Done は、この行で行い終えた動作を、行った順に返す。返したスライスは書き換えない。
func (l *Line) Done() []Action { return l.done }

// NoteEdited は、この行の書き出しの間にバッファ b が編集され、書いた中身と違っていることを記録する。edited が false なら、記録を消す
// （書き出し直して、違いが無くなったとき）。
//
// 記録のあるバッファでは、! の無い :q と読み直しの :e は、未保存の変更があっても E37 にせずに動作を返す。呼び出し側は、動作を行う前に
// EditedMeanwhile を見て、書き出しの間に編集されたことを知らせて断る。
func (l *Line) NoteEdited(b *buffer.Buffer, edited bool) {
	l.edited = slices.DeleteFunc(l.edited, func(o *buffer.Buffer) bool { return o == b })
	if edited {
		l.edited = append(l.edited, b)
	}
}

// EditedMeanwhile は、この行の書き出しの間に b が編集されたと記録したか（NoteEdited）を返す。
func (l *Line) EditedMeanwhile(b *buffer.Buffer) bool { return slices.Contains(l.edited, b) }

// run は、行のコマンドを左から順に実行する。誤りがあるか、呼び出し側の動作か外部のコマンドを求めるコマンドを実行したら、そこで止まる。
//
// req: FR-08
func (l *Line) run(c *execCtx) error {
	for l.more {
		next, pos, more, err := c.runOne(l.src, l.base)
		if err != nil {
			l.more = false
			return err
		}
		l.src, l.base, l.more = next, pos, more
		if len(c.actions) > 0 || c.shell != nil {
			return nil
		}
	}
	return nil
}
