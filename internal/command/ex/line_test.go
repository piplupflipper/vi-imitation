package ex

import (
	"reflect"
	"testing"

	"github.com/piplupflipper/vi-imitation/internal/buffer"
)

// execute は、コマンドラインの文字列 cmdline を、呼び出し側の動作がすべて成り立つものとして、終わりまで実行する。
func execute(b *buffer.Buffer, st *State, cursor int, cmdline string) (Result, error) {
	return executeLine(b, st, cursor, NewLine(cmdline))
}

// executeLine は、行 l を終わりまで実行し、Execute の結果を 1 つにまとめて返す（execute）。
// 動作のうち、編集中のファイルへの書き出しは、保存済みにすることで代わりにする。ほかの動作では何もしない。
func executeLine(b *buffer.Buffer, st *State, cursor int, l *Line) (Result, error) {
	if st == nil {
		st = &State{}
	}
	all := Result{Cursor: cursor}
	for {
		res, err := Execute(b, st, all.Cursor, l)
		all.Cursor = res.Cursor
		if res.Move != CursorUnchanged {
			all.Move = res.Move
		}
		all.Actions = append(all.Actions, res.Actions...)
		all.Changes = append(all.Changes, res.Changes...)
		all.Deletions = append(all.Deletions, res.Deletions...)
		all.Jumped = all.Jumped || res.Jumped
		all.Confirm, all.Shell = res.Confirm, res.Shell
		if res.Notice.Text != "" {
			all.Notice = res.Notice
		}
		for _, a := range res.Actions {
			if a.Kind == ActionWrite && a.File == "" {
				b.MarkSaved()
			}
			l.Did(a)
		}
		if err != nil || !l.More() {
			return all, err
		}
	}
}

// Execute は、呼び出し側の動作を求めるコマンドを 1 件実行するたびに戻り、右のコマンドは、動作の後に、渡されたバッファとカーソルで実行する。
//
// req: FR-08
func TestExecuteStepsLine(t *testing.T) {
	a, b := buffer.New("a1\na2\n"), buffer.New("b1\nb2\nb3\n")
	st := &State{}
	l := NewLine("s/a/X/|b 2|2d|w|foo|q")
	step := func(b *buffer.Buffer, cursor int, want []Action, more bool) {
		t.Helper()
		res, err := Execute(b, st, cursor, l)
		if err != nil || !reflect.DeepEqual(res.Actions, want) || l.More() != more {
			t.Fatalf("actions = %+v, more = %v, err = %v, want %+v, %v", res.Actions, l.More(), err, want, more)
		}
	}
	step(a, 0, []Action{{Kind: ActionBuffer, Count: 2, Buffer: BufferGo}}, true)
	if a.Text() != "X1\na2" || b.Text() != "b1\nb2\nb3" {
		t.Fatalf("動作を行う前: a = %q, b = %q", a.Text(), b.Text())
	}
	step(b, 0, []Action{{Kind: ActionWrite}}, true)
	if a.Text() != "X1\na2" || b.Text() != "b1\nb3" {
		t.Errorf("移った後: a = %q, b = %q", a.Text(), b.Text())
	}
	if _, err := Execute(b, st, 0, l); errCode(t, err) != codeNotEditorCommand || l.More() {
		t.Errorf("誤りの後: err = %v, more = %v", err, l.More())
	}
}

// Rest は、動作を求めるコマンドの右の、まだ実行していないコマンドを返す。空のコマンドと注釈だけなら、残りは無い。
//
// req: FR-08
func TestLineRest(t *testing.T) {
	for _, tt := range []struct {
		line, rest string
		ok         bool
	}{
		{"w|1d|w", "1d|w", true},
		{"w | : 1d | w ", "1d | w", true},
		{"w||:| q", "q", true},
		{`w|1d "注釈`, `1d "注釈`, true},
		{"w", "", false},
		{"w|", "", false},
		{"w| |:", "", false},
		{`w| "注釈|q`, "", false},
	} {
		l := NewLine(tt.line)
		if _, err := Execute(buffer.New("a\n"), nil, 0, l); err != nil {
			t.Fatalf(":%s: %v", tt.line, err)
		}
		if rest, ok := l.Rest(); rest != tt.rest || ok != tt.ok {
			t.Errorf(":%s: Rest = %q, %v, want %q, %v", tt.line, rest, ok, tt.rest, tt.ok)
		}
	}
}

// QuitNext は、次のコマンドが、範囲の無い :q かを、Execute と同じ名前の読み方で返す。
//
// req: FR-08
func TestLineQuitNext(t *testing.T) {
	for _, tt := range []struct {
		rest string
		want bool
	}{
		{"q", true},
		{" : quit|1d", true},
		{"q!|w", true},
		{"|qui", true},
		{"qa", false},
		{"2q", false},
		{"wq", false},
		{"bd", false},
		{"1d|q", false},
		{"s/q/x/", false},
		{"", false},
		{`"q`, false},
	} {
		l := NewLine("w|" + tt.rest)
		if l.QuitNext() {
			t.Errorf(":w|%s: 実行の前に真", tt.rest)
		}
		if _, err := Execute(buffer.New("a\n"), nil, 0, l); err != nil {
			t.Fatalf(":w|%s: %v", tt.rest, err)
		}
		if got := l.QuitNext(); got != tt.want {
			t.Errorf(":w|%s: QuitNext = %v, want %v", tt.rest, got, tt.want)
		}
	}
}

// 書き出しの間に編集されたと記録したバッファでは、! の無い :q と読み直しの :e を E37 にせず、断るのを呼び出し側に任せる。
// 記録を消すか、別のバッファなら、未保存の変更で E37 にする。
//
// req: FR-08
func TestLineEditedMeanwhile(t *testing.T) {
	for _, cmd := range []string{"q", "e"} {
		b := buffer.New("a\n")
		if _, err := b.Apply(buffer.Transaction{Edits: []buffer.Edit{{Text: "x"}}}); err != nil {
			t.Fatal(err)
		}
		l := NewLine(cmd)
		l.NoteEdited(b, true)
		if res, err := Execute(b, nil, 0, l); err != nil || len(res.Actions) != 1 || !l.EditedMeanwhile(b) {
			t.Errorf(":%s: actions = %+v, err = %v", cmd, res.Actions, err)
		}
		l = NewLine(cmd)
		l.NoteEdited(b, true)
		l.NoteEdited(buffer.New(""), true)
		l.NoteEdited(b, false)
		if _, err := Execute(b, nil, 0, l); errCode(t, err) != CodeNoWrite {
			t.Errorf("記録を消した :%s: err = %v", cmd, err)
		}
	}
}
