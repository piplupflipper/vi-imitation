package main

import (
	"go/ast"
	"go/parser"
	"go/token"
	"slices"
	"strings"
	"testing"
)

// editorSource は、internal/editor の型の形だけを写したパッケージである。
const editorSource = `package editor

type clientView struct{ v viewFields }

type viewFields struct{ cur, alt int }

func (v *viewFields) tab() int { return v.cur }

type Editor struct {
	*viewFields
	view *clientView
	bufs int
	ch   chan func()
}

type session struct {
	*Editor
	*viewFields
	view *clientView
}

func (e *Editor) on(c *clientView) session { return session{e, &c.v, c} }
func (e *Editor) here() session            { return e.on(e.view) }
func (e *Editor) switchView(c *clientView) { e.viewFields, e.view = &c.v, c }
func (e *Editor) useClient(c *clientView)  { e.switchView(c); _ = e.cur }
func (e *Editor) withView(c *clientView, f func(e session)) {
	prev := e.view
	e.switchView(c)
	f(e.here())
	e.switchView(prev)
}

func (e *Editor) server() int              { return e.bufs }
func (e *Editor) readsCur() int            { return e.cur }
func (e *Editor) readsTab() int            { return e.tab() }
func (e *Editor) deep() int                { return middle(e) }
func (e *Editor) dirOf(c *clientView) int  { return c.v.cur }
func (e *Editor) dir() int                 { return e.dirOf(e.view) }
func (e session) dir() int                 { return e.dirOf(e.view) }
func (e *Editor) loads(c *clientView)      { e.withView(c, func(e session) { e.readsCur() }) }
func (e *Editor) callsSession(c *clientView) { e.on(c).ownFields() }
func middle(e *Editor) int                 { return e.readsCur() }

`

// methods は、session のメソッドごとの本体と、検出するものの並びである。
var methods = []struct {
	name, body string
	want       []string
}{
	{"ownFields", `_, _, _ = e.cur, e.view, e.viewFields.alt`, nil},
	{"serverOnly", `e.server()`, nil},
	{"explicit", `e.dir(); e.dirOf(e.view)`, nil},
	{"otherSession", `e.on(e.view).callsReads()`, nil},
	{"loaderOnly", `e.useClient(e.view); e.loads(e.view); e.callsSession(e.view)`, nil},
	{"insideWithView", `e.withView(e.view, func(e session) { e.readsCur() })`, nil},
	{"callsReads", `e.readsCur()`, []string{"Editor.readsCur"}},
	{"promoted", `e.readsTab()`, []string{"Editor.readsTab"}},
	{"callsDeep", `e.deep()`, []string{"Editor.deep"}},
	{"callsFunc", `middle(e.Editor)`, []string{"middle"}},
	{"editorDir", `e.Editor.dir()`, []string{"Editor.dir"}},
	{"bridge", `e.here()`, []string{"Editor.here"}},
	{"direct", `ed := e.Editor; _, _ = ed.cur, e.Editor.view`, []string{"Editor.cur", "Editor.view"}},
	{"value", `f := e.readsCur; f()`, []string{"Editor.readsCur"}},
	{"later", `ed := e.Editor; go func() { ed.ch <- func() { ed.readsCur() } }()`, []string{"Editor.readsCur"}},
}

// 読み込んでいる client に依存するものだけを、直に読むときも、何段か先で読むときも検出する。
func TestCheck(t *testing.T) {
	var b strings.Builder
	b.WriteString(editorSource)
	for _, m := range methods {
		b.WriteString("func (e session) " + m.name + "() { " + m.body + " }\n")
	}
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "editor.go", b.String(), parser.SkipObjectResolution)
	if err != nil {
		t.Fatal(err)
	}
	src, err := typed(fset, "editor", []*ast.File{f}, nil)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string][]string{}
	for _, g := range check(src) {
		got[g.method] = append(got[g.method], g.uses)
		if g.uses == "Editor.deep" && g.path != "Editor.deep → middle → Editor.readsCur → Editor.cur" {
			t.Errorf("道筋 = %q", g.path)
		}
	}
	for _, m := range methods {
		if !slices.Equal(got[m.name], m.want) {
			t.Errorf("%s: %s\n検出 = %q, want %q", m.name, m.body, got[m.name], m.want)
		}
		delete(got, m.name)
	}
	if len(got) > 0 {
		t.Errorf("ほかの検出 = %q", got)
	}
}

// 許す一覧に無い検出と、検出しなくなった許す項目の、どちらも報告する。
func TestReport(t *testing.T) {
	a, b, c := mix{"a", "Editor.x"}, mix{"b", "Editor.x"}, mix{"c", "Editor.x"}
	got := []found{{a, "Editor.x → Editor.cur"}, {b, "Editor.x → Editor.cur"}}
	var out strings.Builder
	if n := report(&out, got, []allowance{{a, "理由"}, {c, "理由"}}); n != 2 {
		t.Errorf("件数 = %d, want 2", n)
	}
	for _, want := range []string{"session.b が、", "Editor.x → Editor.cur", "session.c は "} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("出力に %q が無い:\n%s", want, out.String())
		}
	}
	out.Reset()
	if n := report(&out, got, []allowance{{a, "理由"}, {b, "理由"}}); n != 0 || out.Len() > 0 {
		t.Errorf("一覧と同じとき: 件数 = %d, 出力 = %q", n, out.String())
	}
}

// 許す一覧は、並べる順を守り、どの項目にも理由を書く。
func TestAllowed(t *testing.T) {
	for i, a := range allowed {
		if a.why == "" {
			t.Errorf("%s と %s に理由が無い", a.method, a.uses)
		}
		if i > 0 && allowed[i-1].method+" "+allowed[i-1].uses >= a.method+" "+a.uses {
			t.Errorf("%s と %s の順が違うか、重なっている", a.method, a.uses)
		}
	}
}
