package editor

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/internal/exthost"
	"github.com/piplupflipper/vi-imitation/internal/rpc"
)

// debugStart は、keys で打つ client から、bpcaller に、ファイルの種類 fileType と構成 configuration（JSON）で debug/start を送らせ、
// その結果のメッセージ（"debug ok=..."）が届くまで待って返す。
func (h *harness) debugStart(keys func(string), fileType, configuration string) string {
	h.t.Helper()
	b, err := json.Marshal(ext.DebugStartParams{FileType: fileType, Configuration: json.RawMessage(configuration)})
	if err != nil {
		h.t.Fatal(err)
	}
	h.e.do(func() { h.e.msgHistory = nil })
	keys(":fake.debug " + string(b) + "<CR>")
	var got string
	h.eventually("debug の結果", func() bool {
		for _, m := range h.e.msgHistory {
			if strings.HasPrefix(m.Text, "debug ok=") {
				got = m.Text
				return true
			}
		}
		return false
	})
	return got
}

// 拡張機能の debug/start は、debug.continue の提供者へ debug/run で中継し、構成を書いてあるとおりに渡して、提供者の結果を返す。
// 提供者が断ったら、OK が false の結果と理由を返す。
//
// req: FR-532
func TestDebugStartRequest(t *testing.T) {
	dir := writeFiles(t, map[string]string{"a.go": "x\n"})
	specs := append([]exthost.Spec{bpCallerSpec(t)}, providerSpecs(t)...)
	h := start(t, Config{WorkDir: dir, Extensions: specs}, "a.go")

	conf := `{"name":"n","type":"python","request":"launch","args":["${file}","$${x}"],"big":9007199254740993}`
	if got := h.debugStart(h.keys, "python", conf); got != "debug ok=true reason= err=<nil>" {
		t.Errorf("result = %q", got)
	}
	h.waitShown(`dapx run {"fileType":"python","configuration":` + conf + `}`)

	conf = `{"name":"n","type":"python","request":"launch","reject":"既に始まっている"}`
	if got := h.debugStart(h.keys, "python", conf); got != "debug ok=false reason=拡張機能 dapx: 既に始まっている err=<nil>" {
		t.Errorf("rejected by the provider: %q", got)
	}
}

// runRawDebug は、fakeRawDebug の動きである。fake.debug の引数の JSON を、確かめずにそのまま debug/start の params にして送り、
// bpcaller と同じ形のメッセージで結果を出す（ext/server の StartDebug は、構成の形が違うと送らないため）。
func runRawDebug() int {
	done := make(chan struct{})
	var conn *rpc.Conn
	ready := make(chan struct{})
	conn = rpc.NewConn(os.Stdin, os.Stdout, rpc.HandlerFuncs{
		Request: func(_ context.Context, req *rpc.Request, reply rpc.Replier) {
			switch req.Method {
			case ext.MethodInitialize:
				_ = reply(ext.InitializeResult{APIVersion: ext.APIVersion}, nil)
			case ext.MethodCommandExecute:
				var p ext.CommandExecuteParams
				var a struct{ Text string }
				_ = json.Unmarshal(req.Params, &p)
				_ = json.Unmarshal(p.Args, &a)
				_ = reply(ext.CommandExecuteResult{OK: true}, nil)
				go func() { //nolint:gosec // G118: 応答した後に debug/start を送るので、ハンドラーの ctx は使わない
					<-ready
					var r ext.DebugStartResult
					err := conn.Call(context.Background(), ext.MethodDebugStart, json.RawMessage(a.Text), &r)
					text := fmt.Sprintf("debug ok=%v reason=%s err=%v", r.OK, r.Reason, err)
					_ = conn.Notify(ext.MethodMessageShow, ext.MessageShowParams{Level: ext.MessageInfo, Text: text})
				}()
			default:
				_ = reply(ext.PingResult{}, nil)
			}
		},
		Notification: func(_ context.Context, n *rpc.Notification) {
			if n.Method == ext.MethodShutdown {
				close(done)
			}
		},
	})
	close(ready)
	select {
	case <-done:
	case <-conn.Done():
	}
	_ = conn.Close()
	return 0
}

// 構成の形が違う debug/start は、呼ぶ側の補助（StartDebug）を通らずに届いても、提供者へ送らずに、OK が false の結果と理由を返す。
//
// req: FR-532
func TestDebugStartInvalid(t *testing.T) {
	dir := writeFiles(t, map[string]string{"a.go": "x\n"})
	caller := bpCallerSpec(t)
	caller.Manifest.Args = []string{fakeExtFlag, fakeRawDebug}
	h := start(t, Config{WorkDir: dir, Extensions: append([]exthost.Spec{caller}, providerSpecs(t)...)}, "a.go")
	for _, c := range []struct{ conf, want string }{
		{`null`, "オブジェクトでない"},
		{`["SECRET"]`, "オブジェクトでない"},
		{`{"type":"SECRET","request":"launch"}`, "name"},
		{`{"name":"SECRET","request":"launch"}`, "type"},
		{`{"name":"SECRET","type":"SECRET","request":"SECRET"}`, "request"},
	} {
		got := h.debugStart(h.keys, "go", c.conf)
		if !strings.HasPrefix(got, "debug ok=false reason=configuration") || !strings.Contains(got, c.want) || strings.Contains(got, "SECRET") {
			t.Errorf("%s: result = %q, want a reason with %q and without the values", c.conf, got, c.want)
		}
		h.e.do(func() {
			for _, m := range h.e.msgHistory {
				if strings.HasPrefix(m.Text, "dapx run") {
					t.Errorf("%s: debug/run was sent: %s", c.conf, m.Text)
				}
			}
		})
	}
}

// 提供者が無いとき、ファイルの種類の合う提供者が無いとき、提供者が debug/run に対応していないときも、OK が false の結果と理由を返す。
//
// req: FR-532
func TestDebugStartRefused(t *testing.T) {
	const conf = `{"name":"n","type":"python","request":"launch"}`
	dir := writeFiles(t, map[string]string{"a.go": "x\n"})
	for _, c := range []struct {
		what     string
		provider []exthost.Spec
		want     string
	}{
		{"提供者が無い", nil, "debug ok=false reason=debug.continue の提供者がありません（ファイルの種類 python） err=<nil>"},
		{
			"種類の合う提供者が無い",
			[]exthost.Spec{bpProviderSpec(t, "dapft", fakeProvider, "go")},
			"debug ok=false reason=debug.continue の提供者がありません（ファイルの種類 python） err=<nil>",
		},
		{
			"古い提供者",
			[]exthost.Spec{bpProviderSpec(t, "oldx", fakeOldProvider, "")},
			"debug ok=false reason=拡張機能 oldx は構成を渡すデバッグの開始に対応していない err=<nil>",
		},
	} {
		h := start(t, Config{WorkDir: dir, Extensions: append([]exthost.Spec{bpCallerSpec(t)}, c.provider...)}, "a.go")
		if got := h.debugStart(h.keys, "python", conf); got != c.want {
			t.Errorf("%s: result = %q, want %q", c.what, got, c.want)
		}
	}
}

// ペインの一覧で選んだ後の debug/start では、提供者の後からの問いを出すペイン（extPane）を、その一覧のペインにする。
// 提供者が断ったら、届け先の client（extClient）と一緒に、元のペインに戻す。
//
// req: FR-532
func TestDebugStartPane(t *testing.T) {
	dir := writeFiles(t, map[string]string{"a.go": "x\n"})
	var calls muxCalls
	cfg := Config{WorkDir: dir, Extensions: append(fakeSpecs(t), providerSpecs(t)...)}
	calls.config(&cfg)
	h := start(t, cfg, "a.go")
	a := h.attach(ClientInfo{ID: 2, Pane: "%9"})
	a.keys(":fake.pane debug<CR>")
	h.eventually("OpenPane", func() bool { _, ok := calls.last(true); return ok })
	call, _ := calls.last(true)
	list := h.attachComponent(call.view, true)
	list.waitScreen("reject")

	// 提供者 dapx を最後に使ったのは、最初の client の、別のペインの部品のキーだったことにする。
	h.keys("<Space>dc")
	h.waitShownPrefix("dapx debug.continue")
	prev := &floatState{pane: true, remote: &component{}}
	var first, opener *clientView
	h.e.do(func() {
		first, opener = h.clientOf(h.term), h.clientOf(a.term)
		h.e.extPane["dapx"] = prev
	})
	check := func(what string, wantClient *clientView, wantPane func() *floatState) {
		t.Helper()
		h.e.do(func() {
			if got := h.e.extClient["dapx"]; got != wantClient {
				t.Errorf("%s: the provider's client = %p, want %p", what, got, wantClient)
			}
			if got, want := h.e.extPane["dapx"], wantPane(); got != want || got == nil {
				t.Errorf("%s: the provider's pane = %p, want %p", what, got, want)
			}
		})
	}
	list.keys("<CR>")
	h.waitShownPrefix("debug ok=false")
	check("断られた後", first, func() *floatState { return prev })

	list.keys("j<CR>")
	h.waitShownPrefix("debug ok=true")
	check("受け付けた後", opener, func() *floatState { return h.e.extPane["fake"] })
}

// 提供者が debug/start の後に届ける editor/open（止まった位置）は、提供者を最後に使った client でなく、debug/start を送った拡張機能を
// 使った client のタブに開く。提供者が断ったら、届け先を元の client に戻す（別の client で動いているデバッグの位置を、断られた client に
// 開かない）。
//
// req: FR-532
func TestDebugStartClient(t *testing.T) {
	dir := writeFiles(t, map[string]string{"a.go": "x\n", "stop.go": "s\n"})
	specs := append([]exthost.Spec{bpCallerSpec(t)}, providerSpecs(t)...)
	h := start(t, Config{WorkDir: dir, Extensions: specs}, "a.go")
	other := h.attach(ClientInfo{ID: 2})
	// 提供者 dapx を最後に使った client を other にする。
	other.keys("<Space>dc")
	h.waitShownPrefix("dapx debug.continue")
	providerClient := func() (c *clientView) {
		h.e.do(func() { c = h.e.extClient["dapx"] })
		return c
	}
	var first, second *clientView
	h.e.do(func() { first, second = h.clientOf(h.term), h.clientOf(other.term) })
	if got := providerClient(); got != second {
		t.Fatalf("the provider's client = %p, want the second client %p", got, second)
	}

	got := h.debugStart(h.keys, "go", `{"name":"n","type":"go","request":"launch","reject":"no"}`)
	if !strings.HasPrefix(got, "debug ok=false") {
		t.Fatalf("result = %q", got)
	}
	if got := providerClient(); got != second {
		t.Errorf("the provider's client after the refusal = %p, want the second client %p", got, second)
	}

	stop := filepath.Join(dir, "stop.go")
	got = h.debugStart(h.keys, "go", fmt.Sprintf(`{"name":"n","type":"go","request":"launch","open":%q}`, stop))
	if got != "debug ok=true reason= err=<nil>" {
		t.Fatalf("result = %q", got)
	}
	h.eventually("止まった位置のファイル", func() bool { return h.e.viewOf(first).cur.path == stop })
	h.e.do(func() {
		if p := h.e.viewOf(second).cur.path; p == stop {
			t.Errorf("the file opened in the client that used the provider last")
		}
	})
}
