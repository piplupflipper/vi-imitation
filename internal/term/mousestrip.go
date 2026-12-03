package term

import "slices"

// mouseStripper は、生の入力（Terminal.SetRawInput）から、SGR の形（DECSET 1006）のマウスの報告（ESC [ < 数 ; 数 ; 数 M か m）を除く（#517）。
// 生の入力に切り替えた後も、端末へマウスの報告を止める列（seqMouseOff）が届くまでは報告が来うる。下の端末の座標の報告を、
// 中継の先のコマンドへ届けないためである。本体は SGR の形だけを求める（seqMouseOn）ので、ほかの形は除かない。
// 列が読んだ塊の境目で切れていれば、続きが届くまで保留する（呼び出し側は、保留が時間内に終わらなければ flush で出す）。
// 保留するのは ESC [ < まで読めたときだけである。ESC と ESC [ で終わる塊は保留せずにすぐ出す（<Esc> の単独や矢印を遅らせない。
// PR #518 の再レビューの推奨 1）。ESC [ < で始まるキーの列は無いので、保留してもキーは遅れない。
// このため ESC か ESC [ の直後で切れた報告は除けない（報告は 1 回の書き込みで届くので、まれと見た）。ゼロ値で使える。
type mouseStripper struct {
	pending []byte
}

// feed は、読んだバイト列 b を足し、マウスの報告を除いて確定したバイト列を返す。
func (m *mouseStripper) feed(b []byte) []byte {
	buf := slices.Concat(m.pending, b)
	m.pending = nil
	out := make([]byte, 0, len(buf))
	for i := 0; i < len(buf); {
		if buf[i] != 0x1b {
			out = append(out, buf[i])
			i++
			continue
		}
		n, partial := sgrMouseLen(buf[i:])
		switch {
		case partial:
			m.pending = append([]byte(nil), buf[i:]...)
			return out
		case n > 0:
			i += n
		default:
			out = append(out, buf[i])
			i++
		}
	}
	return out
}

// hasPending は、マウスの報告の途中かもしれないバイトを保留しているかを返す。
func (m *mouseStripper) hasPending() bool { return len(m.pending) > 0 }

// flush は、保留しているバイトを、マウスの報告の続きが来ないものとしてそのまま返す。
func (m *mouseStripper) flush() []byte {
	b := m.pending
	m.pending = nil
	return b
}

// sgrMouseLen は、ESC で始まる b の先頭が SGR の形のマウスの報告なら、その長さを返す。
// ESC [ < まで読めた報告の途中で b が終わっていれば partial を true にする。報告でないか、ESC [ < まで読めずに終わっていれば 0 を返す。
func sgrMouseLen(b []byte) (n int, partial bool) {
	const prefix = "\x1b[<"
	for i := 1; i < len(prefix); i++ {
		if i >= len(b) || b[i] != prefix[i] {
			return 0, false
		}
	}
	for i := len(prefix); i < len(b); i++ {
		switch c := b[i]; {
		case c >= '0' && c <= '9', c == ';':
		case c == 'M' || c == 'm':
			return i + 1, false
		default:
			return 0, false
		}
	}
	return 0, true
}
