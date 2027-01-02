package command

import "testing"

// 同じ Recorder を指す State は、どれで受けたキーも 1 つの記録に入れ、どれの q でも記録を終える。
// Recorder を替えた State のキーは、前の Recorder の記録に入らず、その q は新しい記録を始める。
//
// req: FR-05
func TestRecorderShared(t *testing.T) {
	a, b := setup(t, "|abcdef"), setup(t, "|abcdef")
	b.Attach(a.Shared)
	rec := &Recorder{}
	a.AttachRecorder(rec)
	b.AttachRecorder(rec)
	feedKeys(a, "qax")
	if r := b.Recording(); r != 'a' {
		t.Errorf("同じ Recorder の b の Recording = %q, want a", r)
	}
	feedKeys(b, "lq")
	if got, _ := a.registers.Get('a'); got.Text != "xl" || a.Recording() != 0 {
		t.Errorf(`"a = %q、a の Recording = %q, want "xl"、0`, got.Text, a.Recording())
	}

	// a は、記録を終えたことを、次のキーの解釈で使う（q は新しい記録を始める）。
	feedKeys(a, "qbx")
	b.AttachRecorder(&Recorder{})
	feedKeys(b, "xqclq")
	feedKeys(a, "hq")
	for name, want := range map[rune]string{'b': "xh", 'c': "l"} {
		if got, _ := a.registers.Get(name); got.Text != want {
			t.Errorf(`"%c = %q, want %q`, name, got.Text, want)
		}
	}
}
