package command

import (
	"strings"
	"testing"
)

// ビジュアルモードの c の入力中に、同じ Shared を使う別の State（別の client）でキーを打っても、. は値と範囲の大きさを組で使う。
//
//   - 入力の途中の、別の State の . は、c の前のオペレーターを、そのオペレーターの大きさの範囲に実行する
//   - 入力の途中に別の State で変更しても、入力を終えた後の . は、c を、c で選んだ大きさの範囲に実行する
//
// req: FR-06, FR-58
func TestVisualChangeExtentTakeOver(t *testing.T) {
	lines := func(s ...string) string { return strings.Join(s, "\n") }
	text := lines("abc", "abc", "abc", "abc", "abc")
	for _, tt := range []struct {
		name string
		// first は A で打つキー、other は次に B で打つキー、last はその後に A で打つキーである。
		first, other, last string
		a, b               string
	}{
		{"入力の途中の B の .", "Vjjdvc", ".", "<Esc>", lines("bc", "abc"), lines("abc", "abc")},
		{"文字を打った後の B の .", "Vjjdvlcxy", ".", "<Esc>", lines("xyc", "abc"), lines("abc", "abc")},
		{"入力を終えた後の B の .", "VjjdvcX<Esc>", ".", "", lines("Xbc", "abc"), lines("Xbc", "abc", "abc", "abc", "abc")},
		{"カーソルキーで区切った後の B の .", "VjjdvlcX<Right>", ".", "<Esc>", lines("Xc", "abc"), lines("Xc", "abc", "abc", "abc", "abc")},
		{"入力の途中の B の変更", "vcX", "Vjd", "<Esc>j0.", lines("Xbc", "Xbc", "abc", "abc", "abc"), lines("abc", "abc", "abc")},
	} {
		a, b := setup(t, "|"+text), setup(t, "|"+text)
		b.Attach(a.Shared)
		feedKeys(a, tt.first)
		feedKeys(b, tt.other)
		feedKeys(a, tt.last)
		if gotA, gotB := a.buf.Text(), b.buf.Text(); gotA != tt.a || gotB != tt.b {
			t.Errorf("%s: A = %q, B = %q, want %q, %q", tt.name, gotA, gotB, tt.a, tt.b)
		}
	}
}

// ビジュアルモードの c の入力中に別のバッファへ移ると、入力と一緒に範囲の大きさも移り（SuspendMode と ResumeMode）、移った先で入力を
// 終えた後の . は、c で選んだ大きさの範囲を置き換える。入力を引き継がずに捨てれば、. は c の前のオペレーターのままである。
//
// req: FR-06, FR-154
func TestVisualChangeExtentSuspend(t *testing.T) {
	const text = "|abcdef\nabcdef\nabcdef"
	old, next := setup(t, text), setup(t, text)
	next.Attach(old.Shared)
	feedKeys(old, "vlcX")
	carry := old.SuspendMode()
	next.TakeOver(old)
	next.ResumeMode(carry)
	feedKeys(next, "Y<Esc>j0.")
	if got, want := next.buf.Text(), "Yabcdef\nXYcdef\nabcdef"; got != want {
		t.Errorf("引き継いだ入力の後の .: text = %q, want %q", got, want)
	}

	s := setup(t, text)
	feedKeys(s, "vlldvc")
	s.SuspendMode()
	feedKeys(s, "j0.")
	if got, want := s.buf.Text(), "ef\ndef\nabcdef"; got != want {
		t.Errorf("捨てた入力の後の .: text = %q, want %q", got, want)
	}
}
