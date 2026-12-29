// Command fakels は、vi-imitation-ext-lsp のテストで言語サーバーの代わりに使う、LSP を話すプログラムである。
//
// 受け取った文書を、自分の位置の数え方（-encoding）で contentChanges を適用して持ち、次のとおりに答える。
// 位置の変換は、拡張機能の実装とは別に、unicode/utf16 で数えて書く。
//
//   - 文書を開くか変えるたびに、"ERR" の出現ごとにエラー、"WARN" の出現ごとに code 42 の警告の診断を、その版の番号で送る
//   - textDocument/definition、implementation、typeDefinition: 開いている文書と -defpath のファイルの中の "TARGET" の出現の位置をすべて返す。
//     -links なら LocationLink で返し、-targetrange があれば、どの出現にもその範囲を targetRange として付ける
//   - workspace/symbol: 開いている文書と -defpath のファイルの中の query の出現を、containerName が pkg の変数として返す
//   - textDocument/rename: 開いている文書と、開いていなければ -defpath のファイルの中の "TARGET" を、すべて新しい名前にする
//   - textDocument/hover: "char=<位置の文字>" を Markdown で返す
//   - textDocument/formatting: "fmtme" の出現ごとに、同じ開始の位置の 2 つの編集（"<" の挿入と "FMTME" への置き換え）を、後ろの出現から順に返す。
//     -fmt-whole なら、同じ結果の全文で、文書の全体（文書の末尾まで。末尾が改行なら、その後ろの空の行の先頭）を置き換える 1 つの編集を返す
//   - didChange の後の文書が "CRASH" を含めば、終了コード 3 で終わる
//   - -publish-on-close なら、didClose を受け取ったときに、閉じる前の文書の診断を送ってから文書を捨て、"published on close" の行を書く
//     （閉じた文書の診断を後から送る言語サーバーの代役）
//   - -inlay なら inlayHintProvider を返し、textDocument/inlayHint に、範囲の中の "HINT" の出現ごとにその後ろへラベル ": T<世代>"
//     （文字列、kind 1、paddingLeft）を、"PARAM" の出現ごとにその前へラベル "p" と ":" の部品（kind 2、paddingRight）を返す。
//     世代は 0 から始まり、didSave を受け取るたびに 1 増やして workspace/inlayHint/refresh を送る（応答を "refresh result" の行に書く）。
//     -inlay-delay の分だけ応答を遅らせ、取り消されたら "inlayHint cancelled" の行を書く
//   - -pull なら diagnosticProvider（identifier "fake"）を返し、textDocument/diagnostic に、"PULL" の出現ごとに情報の診断
//     （message "pull <世代>"、source は -pull-source で、既定は "fakels-pull"）を full で返す。resultId は世代と全文から作り、previousResultId が同じなら
//     unchanged で返す（"diagnostic unchanged" の行を書く）。世代は 0 から始まり、"BUMP" を含む文書の didSave で 1 増やす。
//     didSave を受け取るたびに workspace/diagnostic/refresh を送る（応答を "diagnostic refresh result" の行に書く）。
//     -pull-delay の分だけ応答を遅らせ、取り消されたら "diagnostic cancelled" の行を書く。
//     -pull-cancel-first なら、最初の問い合わせに ServerCancelled（retriggerRequest が true）で答える。
//     -pull-delay-first なら、-pull-delay で遅らせるのは最初の問い合わせだけにする。
//     -pull-hold なら、最初の didChange を受け取るまで答えを待たせ、-pull-delay はその後から数える
//     （応答が届く前に利用者が編集を進めた場面を、時間に頼らずに作る）。
//     -pull-inter なら interFileDependencies を true にし、ほかの開いている文書が "BROKEN" を含むとき、"USE" の出現ごとに
//     エラーの診断（message "dep"）を足す
//   - -no-push なら、textDocument/publishDiagnostics を送らない（pull 型でしか診断を返さない言語サーバーの代役）
//   - -completion なら、そのファイルの JSON（answersFile の形）の completionProvider と signatureHelpProvider を能力に入れ、
//     textDocument/completion、completionItem/resolve、textDocument/signatureHelp に、同じファイルの completion、resolve、signature を
//     そのまま答える（resolve が無ければ params をそのまま返す）。ファイルの答えは、実物の言語サーバーの答えを写したもの（testdata の
//     completion-*.json）である。-completion-delay の分だけ textDocument/completion の応答を遅らせ、取り消されたら
//     "completion cancelled" の行を書く
//   - -hover なら、そのファイルの JSON（hoverAnswers の形。hover.go）で textDocument/definition、documentSymbol、hover に答え、
//     documentSymbolProvider を能力に入れる
//   - -content-modified なら、文書の didOpen、didChange、didClose を受け取ったときに待たせている hover、definition、inlayHint に、
//     ContentModified（-32801）で答え、"<メソッド> modified" の行を書く
//   - 開いている文書の didOpen と、開いていない文書の didClose を受け取ったら、"protocol error" の行を書く
//
// 受け取ったメッセージと、各時点の文書の全文は、-log のファイルへ JSON の行で書き足す。
// 起動したときに、自分と親（拡張機能）のプロセス ID を "start" の行で、環境変数 VIRTUAL_ENV と起動されたパス（os.Args[0]）を "env" の行で書く。
// どの行にも、書いたプロセスの ID を pid に付ける
// （根ごとに起動した複数のプロセスが同じログに書くため）。
// exit を受け取ると、それより前に取り消されたリクエストの "… cancelled" の行を書き終えてから、終了コード 0 で終わる。
// initialized を受け取ると、-config-sections の section を workspace/configuration で問い合わせ、答えを "configuration result" の行に書く。
// -linger なら、接続が閉じても終わらない（拡張機能が強制終了されたときに残らないことを確かめるのに使う）。
// 文書に CRASH を含めると終了コード 3 で終わる。-crash-stderr があれば、その前に標準エラー出力へ書く。
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"hash/fnv"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/piplupflipper/vi-imitation/internal/rpc"
)

var (
	encodingFlag = flag.String("encoding", "utf-16", "選ぶ位置の数え方。utf-16、utf-8、または none（positionEncoding を省く）")
	syncFlag     = flag.Int("sync", 2, "TextDocumentSyncKind")
	logFlag      = flag.String("log", "", "受け取ったメッセージを書き足すファイル")
	defPath      = flag.String("defpath", "", "定義の候補に足すファイル")
	renamePaths  = flag.String("renamepaths", "", "名前の変更で、開いていなくても数えるファイル（, で区切る）")
	links        = flag.Bool("links", false, "定義を LocationLink の配列で返す")
	targetRange  = flag.String("targetrange", "", "-links の LocationLink の targetRange にする範囲の JSON。空なら TARGET の範囲")
	fmtWhole     = flag.Bool("fmt-whole", false, "整形を全体の置き換えで返す")
	fmtDelay     = flag.Duration("fmt-delay", 0, "整形の応答を遅らせる時間")
	initDelay    = flag.Duration("init-delay", 0, "initialize の応答を遅らせる時間")
	hangShutdown = flag.Bool("hang-on-shutdown", false, "shutdown に応答せず、exit でも終わらない（止まった言語サーバーの代役）")
	publishClose = flag.Bool("publish-on-close", false, "didClose を受け取ったときに、閉じる前の文書の診断を送る")
	linger       = flag.Bool("linger", false, "接続が閉じても終わらない（標準入力の終わりで終わらない言語サーバーの代役）")
	progressFlag = flag.Bool("progress", false, "クライアントが window.workDoneProgress を申し出たら、initialized の後に進み具合（$/progress）を送る")
	inlayFlag    = flag.Bool("inlay", false, "textDocument/inlayHint に答える")
	inlayDelay   = flag.Duration("inlay-delay", 0, "textDocument/inlayHint の応答を遅らせる時間")
	pullFlag     = flag.Bool("pull", false, "textDocument/diagnostic に答える")
	pullDelay    = flag.Duration("pull-delay", 0, "textDocument/diagnostic の応答を遅らせる時間")
	pullCancel   = flag.Bool("pull-cancel-first", false, "最初の textDocument/diagnostic に ServerCancelled で答える")
	pullFirst    = flag.Bool("pull-delay-first", false, "-pull-delay で遅らせるのを最初の textDocument/diagnostic だけにする")
	pullHold     = flag.Bool("pull-hold", false, "最初の textDocument/didChange を受け取るまで、textDocument/diagnostic に答えない")
	pullSource   = flag.String("pull-source", "fakels-pull", "pull 型の診断の source（言語サーバーを見分けるのに使う）")
	pullInter    = flag.Bool("pull-inter", false, "interFileDependencies を true にし、ほかの文書の BROKEN で USE に診断を付ける")
	noPush       = flag.Bool("no-push", false, "textDocument/publishDiagnostics を送らない")
	crashStderr  = flag.String("crash-stderr", "", "CRASH で終わる前に、標準エラー出力へ書く文字列")
	crashRepeat  = flag.Int("crash-stderr-repeat", 1, "-crash-stderr の文字列を書く回数")
	crashCount   = flag.String("crash-count", "", "CRASH で終わった回数を数えるファイル。-crash-stderr の %n を、この回を含めた回数に替える")
	completionFile  = flag.String("completion", "", "補完とシグネチャの答えのファイル（answersFile の形の JSON）")
	completionDelay = flag.Duration("completion-delay", 0, "textDocument/completion の応答を遅らせる時間")
	sections        = flag.String("config-sections","fake,other", "initialized の後に workspace/configuration で問い合わせる section（, で区切る。空は空の section、"+noSection+" は section の無い項目）")
)

// answersFile は、-completion のファイルの形である。どの項目も、言語サーバーの能力か答えの JSON をそのまま持つ。
type answersFile struct {
	CompletionProvider    json.RawMessage `json:"completionProvider"`
	SignatureHelpProvider json.RawMessage `json:"signatureHelpProvider"`
	Completion            json.RawMessage `json:"completion"`
	Resolve               json.RawMessage `json:"resolve"`
	Signature             json.RawMessage `json:"signature"`
}

// answers は、-completion のファイルを読んだものである。-completion が無ければ nil である。
var answers *answersFile

// noSection は、-config-sections で section の無い項目を表す名前である。
const noSection = "<none>"

// hintGen は、インレイヒントのラベルに付ける世代である（-inlay の doc）。mu で守る。
var hintGen int

// pullGen は、pull 型の診断の本文に付ける世代である（-pull の doc）。pulled は、textDocument/diagnostic を受け取った数である。mu で守る。
var pullGen, pulled int

// inflight は、まだ答えていない textDocument/diagnostic の数である。mu で守る。
var inflight int

// changed は、textDocument/didChange を初めて受け取り、その版の診断（publish）を送った後に閉じる（-pull-hold の doc）。
var (
	changed     = make(chan struct{})
	changedOnce sync.Once
)

// pullReport は、文書 uri（全文 text）の pull 型の診断の結果を返す（-pull の doc）。
func pullReport(uri, text, previous string) map[string]any {
	mu.Lock()
	gen := pullGen
	broken := false
	if *pullInter {
		for u, t := range docs {
			if u != uri && strings.Contains(t, "BROKEN") {
				broken = true
			}
		}
	}
	mu.Unlock()
	h := fnv.New64a()
	_, _ = h.Write([]byte(text))
	id := fmt.Sprintf("%d-%t-%x", gen, broken, h.Sum64())
	if id == previous {
		logEntry("diagnostic unchanged", id)
		return map[string]any{"kind": "unchanged", "resultId": id}
	}
	items := []map[string]any{}
	for _, o := range occurrences(text, "PULL") {
		items = append(items, map[string]any{
			"range": rng{position(text, o), position(text, o+4)}, "severity": 3, "message": fmt.Sprintf("pull %d", gen), "source": *pullSource,
		})
	}
	if broken {
		for _, o := range occurrences(text, "USE") {
			items = append(items, map[string]any{
				"range": rng{position(text, o), position(text, o+3)}, "severity": 1, "message": "dep", "source": *pullSource,
			})
		}
	}
	return map[string]any{"kind": "full", "resultId": id, "items": items}
}

// inlayHints は、text の範囲 r の中のインレイヒントを返す（-inlay の doc）。
func inlayHints(text string, r rng) []map[string]any {
	mu.Lock()
	gen := hintGen
	mu.Unlock()
	s, e := offset(text, r.Start), offset(text, r.End)
	hints := []map[string]any{}
	for _, o := range occurrences(text, "HINT") {
		if o >= s && o+4 <= e {
			hints = append(hints, map[string]any{
				"position": position(text, o+4), "label": fmt.Sprintf(": T%d", gen), "kind": 1, "paddingLeft": true,
			})
		}
	}
	for _, o := range occurrences(text, "PARAM") {
		if o >= s && o+5 <= e {
			hints = append(hints, map[string]any{
				"position": position(text, o), "label": []map[string]any{{"value": "p"}, {"value": ":", "tooltip": "x"}},
				"kind": 2, "paddingRight": true,
			})
		}
	}
	return hints
}

type pos struct {
	Line      int `json:"line"`
	Character int `json:"character"`
}

type rng struct {
	Start pos `json:"start"`
	End   pos `json:"end"`
}

var (
	mu      sync.Mutex
	docs    = map[string]string{}
	vers    = map[string]int64{}
	logFile *os.File
	conn    *rpc.Conn
	// workDone は、クライアントが initialize で window.workDoneProgress を申し出たかである。
	workDone bool
)

// sendProgress は、window/workDoneProgress/create で識別子 "load" を作り、$/progress で begin、report、end を送る。
// 間に、作っていない識別子の report と、部分の結果（value が配列）の $/progress を挟み、最後に識別子 7 の begin だけを送って終えない。
func sendProgress() {
	var res json.RawMessage
	if err := conn.Call(context.Background(), "window/workDoneProgress/create", map[string]any{"token": "load"}, &res); err != nil {
		logEntry("progress create error", err.Error())
		return
	}
	for _, p := range []map[string]any{
		{"token": "bogus", "value": map[string]any{"kind": "report", "message": "x"}},
		{"token": "load", "value": map[string]any{"kind": "begin", "title": "Loading", "percentage": 0}},
		{"token": "load", "value": map[string]any{"kind": "report", "message": "1/2", "percentage": 50.4}},
		{"token": "part", "value": []int{1, 2}},
		{"token": "load", "value": map[string]any{"kind": "end", "message": "done"}},
		{"token": 7, "value": map[string]any{"kind": "begin", "title": "Indexing"}},
	} {
		_ = conn.Notify("$/progress", p)
	}
}

func logEntry(kind string, v any) {
	mu.Lock()
	defer mu.Unlock()
	if logFile == nil {
		return
	}
	// pid は、同じログに書く複数のプロセス（根ごとの言語サーバー）を見分けるために付ける。
	data, _ := json.Marshal(map[string]any{"kind": kind, "value": v, "pid": os.Getpid()})
	_, _ = logFile.Write(append(data, '\n'))
}

// units は、r を数え方で数えた単位の数である。
func units(r rune) int {
	switch *encodingFlag {
	case "utf-8":
		return utf8.RuneLen(r)
	default:
		return len(utf16.Encode([]rune{r}))
	}
}

// offset は、text の中の LSP の位置 p をバイト位置にする。
func offset(text string, p pos) int {
	lines := strings.SplitAfter(text, "\n")
	off := 0
	for i := 0; i < p.Line && i < len(lines); i++ {
		off += len(lines[i])
	}
	if p.Line >= len(lines) {
		return len(text)
	}
	line := strings.TrimSuffix(lines[p.Line], "\n")
	n := 0
	for i, r := range line {
		if n >= p.Character {
			return off + i
		}
		n += units(r)
	}
	return off + len(line)
}

// position は、text のバイト位置 off を LSP の位置にする。
func position(text string, off int) pos {
	before := text[:off]
	line := strings.Count(before, "\n")
	start := strings.LastIndex(before, "\n") + 1
	n := 0
	for _, r := range before[start:] {
		n += units(r)
	}
	return pos{Line: line, Character: n}
}

func occurrences(text, word string) []int {
	var offs []int
	for i := 0; ; {
		j := strings.Index(text[i:], word)
		if j < 0 {
			return offs
		}
		offs = append(offs, i+j)
		i += j + len(word)
	}
}

func publish(uri string) {
	if *noPush {
		return
	}
	mu.Lock()
	text, v := docs[uri], vers[uri]
	mu.Unlock()
	diags := []map[string]any{}
	for _, o := range occurrences(text, "ERR") {
		diags = append(diags, map[string]any{
			"range": rng{position(text, o), position(text, o+3)}, "severity": 1, "message": "err", "source": "fakels",
		})
	}
	for _, o := range occurrences(text, "WARN") {
		diags = append(diags, map[string]any{
			"range": rng{position(text, o), position(text, o+4)}, "severity": 2, "message": "warn", "code": 42,
		})
	}
	_ = conn.Notify("textDocument/publishDiagnostics", map[string]any{"uri": uri, "version": v, "diagnostics": diags})
}

// countCrash は、ファイル path に 1 行を書き足し、書き足した後の行の数（CRASH で終わった回数）を返す。
func countCrash(path string) int {
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err == nil {
		_, _ = f.WriteString("crash\n")
		_ = f.Close()
	}
	b, _ := os.ReadFile(path) //nolint:gosec // テストが渡したファイルである
	return strings.Count(string(b), "\n")
}

func main() {
	flag.Parse()
	if *logFlag != "" {
		f, err := os.OpenFile(*logFlag, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		logFile = f
	}
	if *completionFile != "" {
		data, err := os.ReadFile(*completionFile)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		answers = &answersFile{}
		if err := json.Unmarshal(data, answers); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	}
	logEntry("start", map[string]int{"pid": os.Getpid(), "ppid": os.Getppid()})
	logEntry("env", map[string]string{"virtualEnv": os.Getenv("VIRTUAL_ENV"), "exe": os.Args[0]})
	// NewConn は、戻る前に読み取りを始める。ハンドラーは conn を使うので、conn に入れ終えるまで待たせる（#1087）。
	ready := make(chan struct{})
	conn = rpc.NewConn(os.Stdin, os.Stdout, rpc.HandlerFuncs{
		Request: func(ctx context.Context, req *rpc.Request, reply rpc.Replier) {
			<-ready
			request(ctx, req, reply)
		},
		Notification: func(ctx context.Context, n *rpc.Notification) {
			<-ready
			notification(ctx, n)
		},
	}, rpc.WithCancelMethod("$/cancelRequest"))
	close(ready)
	<-conn.Done()
	logEntry("closed", conn.Err().Error())
	if *linger {
		// select {} では、ほかの goroutine が無いと runtime が deadlock として終わらせるので、眠り続ける。
		for {
			time.Sleep(time.Hour)
		}
	}
	os.Exit(4)
}

func request(ctx context.Context, req *rpc.Request, reply rpc.Replier) {
	logEntry(req.Method, req.Params)
	if answerHover(ctx, req, reply) {
		return
	}
	switch req.Method {
	case "initialize":
		var ip struct {
			Capabilities struct {
				Window struct {
					WorkDoneProgress bool `json:"workDoneProgress"`
				} `json:"window"`
			} `json:"capabilities"`
		}
		_ = json.Unmarshal(req.Params, &ip)
		mu.Lock()
		workDone = ip.Capabilities.Window.WorkDoneProgress
		mu.Unlock()
		caps := map[string]any{
			"textDocumentSync":           map[string]any{"openClose": true, "change": *syncFlag, "save": map[string]any{"includeText": true}},
			"definitionProvider":         true,
			"implementationProvider":     true,
			"typeDefinitionProvider":     true,
			"hoverProvider":              map[string]any{},
			"documentFormattingProvider": true,
			"referencesProvider":         true,
			"renameProvider":             true,
			"workspaceSymbolProvider":    true,
		}
		if *encodingFlag != "none" {
			caps["positionEncoding"] = *encodingFlag
		}
		if *inlayFlag {
			caps["inlayHintProvider"] = map[string]any{}
		}
		if *pullFlag {
			caps["diagnosticProvider"] = map[string]any{"identifier": "fake", "interFileDependencies": *pullInter, "workspaceDiagnostics": false}
		}
		if answers != nil {
			if answers.CompletionProvider != nil {
				caps["completionProvider"] = answers.CompletionProvider
			}
			if answers.SignatureHelpProvider != nil {
				caps["signatureHelpProvider"] = answers.SignatureHelpProvider
			}
		}
		if a := readHover(); a != nil {
			caps["documentSymbolProvider"] = true
			for _, k := range a.Without {
				delete(caps, k)
			}
		}
		go func() {
			time.Sleep(*initDelay)
			_ = reply(map[string]any{"capabilities": caps}, nil)
		}()
	case "shutdown":
		if *hangShutdown {
			return
		}
		_ = reply(nil, nil)
	case "textDocument/rename":
		// 開いている文書の TARGET をすべて newName に変える。
		var p struct {
			NewName string `json:"newName"`
		}
		_ = json.Unmarshal(req.Params, &p)
		changes := map[string][]map[string]any{}
		mu.Lock()
		add := func(u, text string) {
			for _, o := range occurrences(text, "TARGET") {
				changes[u] = append(changes[u], map[string]any{"range": rng{position(text, o), position(text, o+6)}, "newText": p.NewName})
			}
		}
		for u, text := range docs {
			add(u, text)
		}
		mu.Unlock()
		// -defpath と -renamepaths のファイルは、開いていなければ、ファイルの中身で数える（開いていない文書に及ぶ名前の変更。FR-109）。
		extra := []string{*defPath}
		if *renamePaths != "" {
			extra = append(extra, strings.Split(*renamePaths, ",")...)
		}
		for _, path := range extra {
			if u := "file://" + path; path != "" && changes[u] == nil {
				if data, err := os.ReadFile(path); err == nil {
					add(u, string(data))
				}
			}
		}
		if len(changes) == 0 {
			_ = reply(nil, nil)
			return
		}
		_ = reply(map[string]any{"changes": changes}, nil)
	case "textDocument/definition", "textDocument/implementation", "textDocument/typeDefinition", "textDocument/references":
		// 参照の一覧も、定義の候補と同じく、開いている文書（と -defpath のファイル）の TARGET の位置を返す。
		var p struct {
			TextDocument struct{ URI string } `json:"textDocument"`
		}
		_ = json.Unmarshal(req.Params, &p)
		mu.Lock()
		uris := make([]string, 0, len(docs))
		for u := range docs {
			uris = append(uris, u)
		}
		sort.Strings(uris)
		var locs []any
		add := func(uri, text string) {
			for _, o := range occurrences(text, "TARGET") {
				r := rng{position(text, o), position(text, o+6)}
				if *links {
					whole := any(r)
					if *targetRange != "" {
						whole = json.RawMessage(*targetRange)
					}
					locs = append(locs, map[string]any{"targetUri": uri, "targetRange": whole, "targetSelectionRange": r})
				} else {
					locs = append(locs, map[string]any{"uri": uri, "range": r})
				}
			}
		}
		for _, u := range uris {
			add(u, docs[u])
		}
		mu.Unlock()
		if *defPath != "" {
			data, err := os.ReadFile(*defPath)
			if err == nil {
				add("file://"+*defPath, string(data))
			}
		}
		if len(locs) == 0 {
			_ = reply(nil, nil)
			return
		}
		_ = reply(locs, nil)
	case "workspace/symbol":
		// 開いている文書（と -defpath のファイル）の query の出現を、containerName を pkg にした変数の SymbolInformation で返す。
		var p struct {
			Query string `json:"query"`
		}
		_ = json.Unmarshal(req.Params, &p)
		var syms []any
		add := func(uri, text string) {
			if p.Query == "" {
				return
			}
			for _, o := range occurrences(text, p.Query) {
				r := rng{position(text, o), position(text, o+len(p.Query))}
				syms = append(syms, map[string]any{
					"name": p.Query, "kind": 13, "containerName": "pkg", "location": map[string]any{"uri": uri, "range": r},
				})
			}
		}
		mu.Lock()
		uris := make([]string, 0, len(docs))
		for u := range docs {
			uris = append(uris, u)
		}
		sort.Strings(uris)
		for _, u := range uris {
			add(u, docs[u])
		}
		mu.Unlock()
		if *defPath != "" {
			if data, err := os.ReadFile(*defPath); err == nil {
				add("file://"+*defPath, string(data))
			}
		}
		_ = reply(syms, nil)
	case "textDocument/hover":
		var p struct {
			TextDocument struct{ URI string } `json:"textDocument"`
			Position     pos                  `json:"position"`
		}
		_ = json.Unmarshal(req.Params, &p)
		mu.Lock()
		text := docs[p.TextDocument.URI]
		mu.Unlock()
		o := offset(text, p.Position)
		r, _ := utf8.DecodeRuneInString(text[o:])
		_ = reply(map[string]any{"contents": map[string]any{"kind": "markdown", "value": fmt.Sprintf("char=%c", r)}}, nil)
	case "textDocument/formatting":
		var p struct {
			TextDocument struct{ URI string } `json:"textDocument"`
		}
		_ = json.Unmarshal(req.Params, &p)
		mu.Lock()
		text := docs[p.TextDocument.URI]
		mu.Unlock()
		answerLater(ctx, func() {
			if *fmtDelay > 0 {
				select {
				case <-time.After(*fmtDelay):
				case <-ctx.Done():
					logEntry("formatting cancelled", nil)
					_ = reply(nil, &rpc.Error{Code: -32800, Message: "cancelled"})
					return
				}
			}
			_ = reply(formatEdits(text), nil)
		})
	case "textDocument/inlayHint":
		var p struct {
			TextDocument struct{ URI string } `json:"textDocument"`
			Range        rng                  `json:"range"`
		}
		_ = json.Unmarshal(req.Params, &p)
		mu.Lock()
		text := docs[p.TextDocument.URI]
		mu.Unlock()
		hints := inlayHints(text, p.Range)
		changed := untilModified()
		answerLater(ctx, func() {
			if *inlayDelay > 0 {
				select {
				case <-time.After(*inlayDelay):
				case <-changed:
					replyModified(req.Method, reply)
					return
				case <-ctx.Done():
					logEntry("inlayHint cancelled", nil)
					_ = reply(nil, &rpc.Error{Code: -32800, Message: "cancelled"})
					return
				}
			}
			_ = reply(hints, nil)
		})
	case "textDocument/diagnostic":
		var p struct {
			TextDocument     struct{ URI string } `json:"textDocument"`
			PreviousResultID string               `json:"previousResultId"`
		}
		_ = json.Unmarshal(req.Params, &p)
		mu.Lock()
		text := docs[p.TextDocument.URI]
		pulled++
		first := pulled == 1
		inflight++
		n := inflight
		mu.Unlock()
		// 応答を待たせている問い合わせの数（この問い合わせを含む）を書く。
		logEntry("diagnostic inflight", n)
		reply := func(result any, err error) error {
			mu.Lock()
			inflight--
			mu.Unlock()
			return reply(result, err)
		}
		if *pullCancel && first {
			_ = reply(nil, &rpc.Error{Code: -32802, Message: "server cancelled", Data: json.RawMessage(`{"retriggerRequest":true}`)})
			return
		}
		answerLater(ctx, func() {
			if *pullHold {
				select {
				case <-changed:
				case <-ctx.Done():
				}
			}
			if *pullDelay > 0 && (!*pullFirst || first) {
				select {
				case <-time.After(*pullDelay):
				case <-ctx.Done():
				}
			}
			if ctx.Err() != nil {
				logEntry("diagnostic cancelled", nil)
				_ = reply(nil, &rpc.Error{Code: -32800, Message: "cancelled"})
				return
			}
			_ = reply(pullReport(p.TextDocument.URI, text, p.PreviousResultID), nil)
		})
	case "textDocument/completion":
		answerLater(ctx, func() {
			if *completionDelay > 0 {
				select {
				case <-time.After(*completionDelay):
				case <-ctx.Done():
					logEntry("completion cancelled", nil)
					_ = reply(nil, &rpc.Error{Code: -32800, Message: "cancelled"})
					return
				}
			}
			_ = reply(answerOf(func(a *answersFile) json.RawMessage { return a.Completion }), nil)
		})
	case "completionItem/resolve":
		res := answerOf(func(a *answersFile) json.RawMessage { return a.Resolve })
		if res == nil {
			res = req.Params
		}
		_ = reply(res, nil)
	case "textDocument/signatureHelp":
		_ = reply(answerOf(func(a *answersFile) json.RawMessage { return a.Signature }), nil)
	default:
		_ = reply(nil, &rpc.Error{Code: rpc.CodeMethodNotFound, Message: req.Method})
	}
}

// laterAnswer は、別の goroutine で答えるリクエストの ctx と、答え終えると閉じるチャネルである。
type laterAnswer struct {
	ctx  context.Context
	done chan struct{}
}

// later は、answerLater で答えるリクエストである。接続の読み取りの goroutine（request と notification）だけが触る。
var later []laterAnswer

// answerLater は、リクエスト（渡された ctx を持つもの）に答える f を、別の goroutine で実行する。request から呼ぶ。
func answerLater(ctx context.Context, f func()) {
	done := make(chan struct{})
	later = append(later, laterAnswer{ctx: ctx, done: done})
	go func() {
		defer close(done)
		f()
	}()
}

// waitCancelled は、取り消されたリクエストの f が終わる（"… cancelled" の行を書き終える）まで待つ。exit で終わる前に、notification から呼ぶ。
// 待たずに終わると、取り消しを受け取っていても、行がログに残らないことがある（#1032）。
// rpc.Conn は、メッセージを届いた順に処理し、取り消しを受け取った時点で ctx を取り消す。このため、exit の時点で ctx が
// 取り消されていないリクエストには、取り消しが届いていない。それは待たず、行も書かせない。
func waitCancelled() {
	for _, a := range later {
		if a.ctx.Err() != nil {
			<-a.done
		}
	}
}

// answerOf は、-completion のファイルの項目を返す。ファイルが無いか項目が無ければ nil（null）である。
func answerOf(get func(*answersFile) json.RawMessage) json.RawMessage {
	if answers == nil {
		return nil
	}
	return get(answers)
}

func formatEdits(text string) []map[string]any {
	offs := occurrences(text, "fmtme")
	if *fmtWhole {
		formatted := strings.ReplaceAll(text, "fmtme", "<FMTME")
		return []map[string]any{{"range": rng{pos{0, 0}, position(text, len(text))}, "newText": formatted}}
	}
	edits := []map[string]any{}
	for i := len(offs) - 1; i >= 0; i-- {
		o := offs[i]
		s, e := position(text, o), position(text, o+5)
		edits = append(edits,
			map[string]any{"range": rng{s, s}, "newText": "<"},
			map[string]any{"range": rng{s, e}, "newText": "FMTME"},
		)
	}
	return edits
}

func notification(_ context.Context, n *rpc.Notification) {
	logEntry(n.Method, n.Params)
	markModified(n.Method)
	switch n.Method {
	case "initialized":
		go func() {
			var res json.RawMessage
			var items []map[string]any
			for s := range strings.SplitSeq(*sections, ",") {
				if s == noSection {
					items = append(items, map[string]any{})
					continue
				}
				items = append(items, map[string]any{"section": s})
			}
			err := conn.Call(context.Background(), "workspace/configuration", map[string]any{"items": items}, &res)
			if err != nil {
				logEntry("configuration error", err.Error())
				return
			}
			logEntry("configuration result", res)
		}()
		mu.Lock()
		wd := workDone
		mu.Unlock()
		if *progressFlag && wd {
			go sendProgress()
		}
	case "exit":
		if *hangShutdown {
			return
		}
		waitCancelled()
		os.Exit(0)
	case "textDocument/didOpen":
		var p struct {
			TextDocument struct {
				URI     string `json:"uri"`
				Version int64  `json:"version"`
				Text    string `json:"text"`
			} `json:"textDocument"`
		}
		_ = json.Unmarshal(n.Params, &p)
		mu.Lock()
		_, dup := docs[p.TextDocument.URI]
		docs[p.TextDocument.URI] = p.TextDocument.Text
		vers[p.TextDocument.URI] = p.TextDocument.Version
		mu.Unlock()
		if dup {
			logEntry("protocol error", "didOpen for an open document: "+p.TextDocument.URI)
		}
		logEntry("text", map[string]any{"uri": p.TextDocument.URI, "version": p.TextDocument.Version, "text": p.TextDocument.Text})
		publish(p.TextDocument.URI)
	case "textDocument/didChange":
		var p struct {
			TextDocument struct {
				URI     string `json:"uri"`
				Version int64  `json:"version"`
			} `json:"textDocument"`
			ContentChanges []struct {
				Range *rng   `json:"range"`
				Text  string `json:"text"`
			} `json:"contentChanges"`
		}
		_ = json.Unmarshal(n.Params, &p)
		uri := p.TextDocument.URI
		mu.Lock()
		text := docs[uri]
		for _, c := range p.ContentChanges {
			if c.Range == nil {
				text = c.Text
				continue
			}
			s, e := offset(text, c.Range.Start), offset(text, c.Range.End)
			text = text[:s] + c.Text + text[e:]
		}
		docs[uri] = text
		vers[uri] = p.TextDocument.Version
		mu.Unlock()
		logEntry("text", map[string]any{"uri": uri, "version": p.TextDocument.Version, "text": text})
		if strings.Contains(text, "CRASH") {
			if *crashStderr != "" {
				// 設定の JSON は不正な UTF-8 を通さないので、Go の文字列の書き方（\xff など）で受け取って戻す。
				s, err := strconv.Unquote(`"` + *crashStderr + `"`)
				if err != nil {
					s = *crashStderr
				}
				if *crashCount != "" {
					s = strings.ReplaceAll(s, "%n", strconv.Itoa(countCrash(*crashCount)))
				}
				_, _ = os.Stderr.WriteString(strings.Repeat(s, *crashRepeat))
			}
			os.Exit(3)
		}
		publish(uri)
		changedOnce.Do(func() { close(changed) })
	case "textDocument/didSave":
		if *pullFlag {
			var p struct {
				TextDocument struct{ URI string } `json:"textDocument"`
			}
			_ = json.Unmarshal(n.Params, &p)
			mu.Lock()
			if strings.Contains(docs[p.TextDocument.URI], "BUMP") {
				pullGen++
			}
			mu.Unlock()
			go func() {
				var res json.RawMessage
				if err := conn.Call(context.Background(), "workspace/diagnostic/refresh", nil, &res); err != nil {
					logEntry("diagnostic refresh error", err.Error())
					return
				}
				logEntry("diagnostic refresh result", res)
			}()
		}
		if !*inlayFlag {
			return
		}
		mu.Lock()
		hintGen++
		mu.Unlock()
		go func() {
			var res json.RawMessage
			if err := conn.Call(context.Background(), "workspace/inlayHint/refresh", nil, &res); err != nil {
				logEntry("refresh error", err.Error())
				return
			}
			logEntry("refresh result", res)
		}()
	case "textDocument/didClose":
		var p struct {
			TextDocument struct{ URI string } `json:"textDocument"`
		}
		_ = json.Unmarshal(n.Params, &p)
		if *publishClose {
			publish(p.TextDocument.URI)
			logEntry("published on close", p.TextDocument.URI)
		}
		mu.Lock()
		_, open := docs[p.TextDocument.URI]
		delete(docs, p.TextDocument.URI)
		mu.Unlock()
		if !open {
			logEntry("protocol error", "didClose for a closed document: "+p.TextDocument.URI)
		}
	}
}
