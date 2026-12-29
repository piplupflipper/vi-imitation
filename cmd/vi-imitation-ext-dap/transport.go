package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/piplupflipper/vi-imitation/ext/expand"
)

// この節は、アダプターのつなぎ方（基本設計 6.4 の「アダプターのつなぎ方」と開始の流れの 7。FR-279）である。
//
//	| transport    | 起動 | 接続 |
//	| stdio        | command を起動する | 子プロセスの標準入出力。標準エラー出力はログへ |
//	| clientSocket | Unix ドメインソケットで待ち受け、${clientAddr} を置き換えて起動する | アダプターが繋いでくるのを待つ。標準出力と標準エラー出力はデバッグ対象の出力へ |
//	| serverPort   | 空いた TCP のポートを決め、${port} を置き換えて起動する | そのポートへ、期限まで間を置いて接続を試し直す。標準出力と標準エラー出力はログへ |
//	| server       | 起動しない | host と port へ接続する |
//
// アダプターの connectFrom のキーを構成が持てば（runSpec の adapter.direct）、transport に依らず、起動せずにそのつなぐ先へ直に繋ぐ。
// 起動するアダプターは、どのつなぎ方でも startAdapter で起動する（Linux では Setsid と Pdeathsig の組を指定し、Linux 以外では何も指定しない）。

// dialRetryInterval は、serverPort でアダプターが待ち受けるまで接続を試し直す間である（仮）。
const dialRetryInterval = 50 * time.Millisecond

// eofGrace は、アダプターが終わった後、接続に届いているメッセージを読み終える（EOF に着く）のを待つ上限である（仮。dapConn.closeAfterEOF）。
// アダプターの子孫が書き込み口を引き継いで開いたままにしていると、ここまで待つ。見張りも同じ口を持つが、アダプターの終わりを
// 知らせる前に手放す（guard_linux.go の releaseStdio）ので、子孫が引き継いでいなければ待たない。
const eofGrace = time.Second

// adapterProcess は、つなぐ段階の展開を終えたアダプターの起動の方法である。
type adapterProcess struct {
	command string
	args    []string
	env     []string
	cwd     string
	// port は、serverPort で、アダプターに待ち受けさせる TCP のポートである。ほかのつなぎ方では 0。
	// 見張りが、別のコマンド（シェルのスクリプトなど）が子として起動したアダプターを見分けるのに使う（guard_linux.go の guardPortArg）。
	port int
}

// adapterLink は、起動するアダプターの標準入出力の用意と、アダプターへの接続の作り方を、つなぎ方ごとに決める。
// つなぎ方の種類ごとの型（stdioLink、clientSocketLink、serverPortLink、directLink）が実装する。型は session を参照しない。
// session が 1 つ持つ。型の値を作るのは、newSession（空の stdioLink）、spawn（connectFrom、server、clientSocket、serverPort）、
// spawnChild（親のアダプターに繋ぐ serverPort の子のセッション）である。stdio では、newSession が作った stdioLink をそのまま使う。
//
// session.link と、型のフィールドは、session.run を呼ぶ前に newSession、spawn、spawnChild、pipeStdio が決める。その後に変わるのは、
// serverPort でポートを選び直したときの serverPortLink の dial と exited だけで、run の goroutine が接続を作る前に替える
// （session.openLink が呼ぶ session.respawn）。このため、排他制御をしない。
// アダプターの終わりを待つ goroutine（startProcess）が session.link を読むので、選び直すときも session.link は代入し直さない。
//
// アダプターのプロセス（session.proc）と、プロセスも替える起動し直しの関数（session.respawn）は、つなぎ方の値だけで閉じないので含めない。
type adapterLink interface {
	// open は、アダプターへの接続を作る。clientSocket ではアダプターからの接続を、serverPort ではアダプターが待ち受けるまでを、
	// timeout まで待つ。server と connectFrom では、待ち受けを待たずに 1 回だけ試す。
	// serverPort でアダプターが待ち受ける前に終わると、adapterExitedError を返す。起動し直すかは、呼び出した session.openLink が決める。
	open(timeout time.Duration) (adapterStream, error)
	// closeSocket は、clientSocket で待ち受けるソケットを閉じ、置いたディレクトリを消す。ほかのつなぎ方では何もしない。
	// 複数の goroutine から、何回呼んでもよい。
	closeSocket()
	// pipeStdio は、起動する前のアダプター cmd の標準入出力につなぐパイプを作り、cmd に入れる。作った端は、作った順に ends へ足す。
	// 途中で失敗しても閉じずに、作った分を ends に残して誤りを返す。閉じるのは、呼び出した startProcess である。
	// 拡張機能がアダプターを起動するつなぎ方（stdio、clientSocket、serverPort）だけで呼ぶ。起動しない directLink は、誤りを返す。
	pipeStdio(cmd *exec.Cmd, ends *pipeEnds) (adapterOutput, error)
}

// adapterStream は、アダプターへの接続の、読み取り口、書き込み口、閉じるものである。newDAPConn に渡す。
type adapterStream struct {
	r      io.Reader
	w      io.Writer
	closer io.Closer
}

// pipeEnds は、アダプターの子プロセスにつなぐパイプの端を、拡張機能の側（parent）と子プロセスの側（child）に分けて、作った順に持つ。
type pipeEnds struct {
	parent, child []*os.File
}

// pipe は、子プロセスが w に書き、拡張機能が r から読むパイプを作り、両方の端を e に足す。
func (e *pipeEnds) pipe() (r, w *os.File, err error) {
	r, w, err = os.Pipe()
	if err == nil {
		e.parent, e.child = append(e.parent, r), append(e.child, w)
	}
	return r, w, err
}

// adapterOutput は、アダプターの標準出力と標準エラー出力のうち、DAP の接続に使わないものの読み取り口である。
type adapterOutput struct {
	r *os.File
	// debuggee は、出力がデバッグ対象のものかである。偽なら、アダプターのログである。
	debuggee bool
}

// stdioLink は、拡張機能が起動したアダプターの標準入出力で話すつなぎ方（stdio）である。
// 空の stdioLink は、つなぎ方を決める前の session が持つ（newSession）。
type stdioLink struct {
	// stdinW と stdoutR は、子プロセスの標準入力への書き込み口と標準出力の読み取り口である。pipeStdio が入れる。
	stdinW  *os.File
	stdoutR *os.File
}

func (l *stdioLink) open(time.Duration) (adapterStream, error) {
	return adapterStream{l.stdoutR, l.stdinW, multiCloser{l.stdinW, l.stdoutR}}, nil
}

func (l *stdioLink) closeSocket() {}

func (l *stdioLink) pipeStdio(cmd *exec.Cmd, ends *pipeEnds) (adapterOutput, error) {
	inR, inW, err := os.Pipe()
	if err != nil {
		return adapterOutput{}, err
	}
	ends.parent, ends.child = append(ends.parent, inW), append(ends.child, inR)
	outR, outW, err := ends.pipe()
	if err != nil {
		return adapterOutput{}, err
	}
	errR, errW, err := ends.pipe()
	if err != nil {
		return adapterOutput{}, err
	}
	cmd.Stdin, cmd.Stdout, cmd.Stderr = inR, outW, errW
	l.stdinW, l.stdoutR = inW, outR
	// 標準入出力で話すときは、標準エラー出力はデバッグアダプターのログである。
	return adapterOutput{r: errR}, nil
}

// clientSocketLink は、拡張機能が Unix ドメインソケットで待ち受け、起動したアダプターに接続させるつなぎ方（clientSocket）である。
type clientSocketLink struct {
	// ln は、待ち受けるソケットである。
	ln *net.UnixListener
	// sockDir は、ln のソケットを置いた一時のディレクトリである。
	sockDir string
}

func (l *clientSocketLink) open(timeout time.Duration) (adapterStream, error) {
	if err := l.ln.SetDeadline(time.Now().Add(timeout)); err != nil {
		return adapterStream{}, err
	}
	nc, err := l.ln.Accept()
	l.closeSocket()
	if err != nil {
		return adapterStream{}, fmt.Errorf("accept connection from adapter: %w", err)
	}
	return adapterStream{nc, nc, nc}, nil
}

func (l *clientSocketLink) closeSocket() {
	_ = l.ln.Close()
	_ = os.RemoveAll(l.sockDir)
}

func (l *clientSocketLink) pipeStdio(cmd *exec.Cmd, ends *pipeEnds) (adapterOutput, error) {
	// dlv dap は、デバッグ対象の標準出力と標準エラー出力を output の event で送らず、自分の標準出力と標準エラー出力へ書く
	// （https://github.com/go-delve/delve/blob/master/Documentation/api/dap/README.md）。デバッグ対象の出力として書き足す。
	r, w, err := ends.pipe()
	if err != nil {
		return adapterOutput{}, err
	}
	cmd.Stdout, cmd.Stderr = w, w
	return adapterOutput{r: r, debuggee: true}, nil
}

// serverPortLink は、拡張機能が起動したアダプターが待ち受ける TCP のポートへ接続するつなぎ方（serverPort と、その子のセッション）である。
type serverPortLink struct {
	// ctx は、接続の取り消しを受け取る。session では、session.eventCtx を入れる。
	ctx context.Context
	// dial は、つなぐ先である。spawn がポートを決めるまで nil。
	dial *endpoint
	// exited は、dial で待ち受けるアダプターのプロセスが終わると閉じる（adapterProc の done）。spawn がアダプターを起動するまで nil。
	// 排他制御をしないので、session.run の goroutine（open）だけが読む。stop などのほかの goroutine からも呼ぶ処理（disconnect と
	// hurryEnd など）は、アダプターの終わりを session.procDone で待つ。
	exited <-chan struct{}
	// dialTCP は、addr への TCP の接続を 1 回試す。newServerPortLink が net.Dialer の関数を入れる。テストは、試す時点を決めるために替える。
	dialTCP func(ctx context.Context, addr string) (net.Conn, error)
}

// newServerPortLink は、dial で待ち受けるアダプターへ繋ぐ serverPortLink を作る。引数は、同じ名前のフィールドに入れる。
func newServerPortLink(ctx context.Context, dial *endpoint, exited <-chan struct{}) *serverPortLink {
	var dialer net.Dialer
	return &serverPortLink{ctx: ctx, dial: dial, exited: exited, dialTCP: func(ctx context.Context, addr string) (net.Conn, error) {
		return dialer.DialContext(ctx, "tcp", addr)
	}}
}

// open は、アダプターが待ち受けるまで、dialRetryInterval の間を置いて接続を試し直す。timeout が過ぎるか、ctx が取り消されると、誤りを返す。
// アダプターが待ち受ける前に終わったら、adapterExitedError を返す。
func (l *serverPortLink) open(timeout time.Duration) (adapterStream, error) {
	ctx, cancel := context.WithTimeout(l.ctx, timeout)
	defer cancel()
	for {
		nc, err := l.dialTCP(ctx, l.dial.String())
		if err == nil {
			return adapterStream{nc, nc, nc}, nil
		}
		select {
		case <-l.exited:
			return adapterStream{}, adapterExitedError{*l.dial}
		case <-ctx.Done():
			return adapterStream{}, fmt.Errorf("connect to adapter %s: %w", l.dial, err)
		case <-time.After(dialRetryInterval):
		}
	}
}

// adapterExitedError は、拡張機能が起動したアダプターが、dial で待ち受ける前に終わったことを表す（serverPortLink の open）。
type adapterExitedError struct{ dial endpoint }

func (e adapterExitedError) Error() string {
	return fmt.Sprintf("adapter exited before listening on %s", e.dial)
}

func (l *serverPortLink) closeSocket() {}

func (l *serverPortLink) pipeStdio(cmd *exec.Cmd, ends *pipeEnds) (adapterOutput, error) {
	// アダプターの標準出力と標準エラー出力は、アダプターのログである。
	r, w, err := ends.pipe()
	if err != nil {
		return adapterOutput{}, err
	}
	cmd.Stdout, cmd.Stderr = w, w
	return adapterOutput{r: r}, nil
}

// directLink は、既に動いているアダプターへ TCP で直に接続するつなぎ方（server と、connectFrom で決まるつなぐ先）である。
// 拡張機能がアダプターを起動しないので、試し直しと起動し直しを行わず、アダプターのプロセスの状態も使わない。
type directLink struct {
	// ctx は、接続の取り消しを受け取る。session では、session.eventCtx を入れる。
	ctx context.Context
	// dial は、つなぐ先である。
	dial endpoint
}

// open は、つなぐ先への接続を 1 回だけ試す。timeout が過ぎるか、ctx が取り消されると、接続の途中でも誤りを返す。
func (l *directLink) open(timeout time.Duration) (adapterStream, error) {
	ctx, cancel := context.WithTimeout(l.ctx, timeout)
	defer cancel()
	var dialer net.Dialer
	nc, err := dialer.DialContext(ctx, "tcp", l.dial.String())
	if err != nil {
		return adapterStream{}, fmt.Errorf("connect to adapter %s: %w", l.dial, err)
	}
	return adapterStream{nc, nc, nc}, nil
}

func (l *directLink) closeSocket() {}

// pipeStdio は、誤りを返す。起動するアダプターが無いので、session は呼ばない。
func (l *directLink) pipeStdio(*exec.Cmd, *pipeEnds) (adapterOutput, error) {
	return adapterOutput{}, errors.New("this link does not launch an adapter")
}

// expandConnect は、つなぐ段階の展開（基本設計 6.7 の「DAP での使い方」）で、launch の ${port} と ${clientAddr} だけを置き換える。
// values に無い変数（つなぎ方で使えない変数）が残れば、変数を並べた誤りにする。ほかの ${…} は文字のまま残す（展開し直さない）。
//
// req: FR-279
func expandConnect(launch map[string]any, transport string, values map[string]string) (map[string]any, error) {
	vars := map[string]expand.Entry{}
	for name, value := range values {
		vars[name] = expand.Entry{Value: func(string) (string, error) { return value, nil }}
	}
	v, err := expand.Expand(launch, expand.Resolver{Vars: vars, Unknown: expand.Defer, Env: expand.Defer})
	if err != nil {
		return nil, err
	}
	// ${port} と ${clientAddr} のうち、このつなぎ方で置き換えなかったものだけを誤りにする。ほかの ${…} は文字のまま渡す。
	left, err := connectVars(v)
	if err != nil {
		return nil, err
	}
	if len(left) > 0 {
		return nil, fmt.Errorf("つなぎ方 %s では %s を使えない", transport, varList(left))
	}
	return expand.Plain(v).(map[string]any), nil
}

// processOf は、展開を終えた launch から、起動するコマンドを読む。
func processOf(launch map[string]any) (adapterProcess, error) {
	var p adapterProcess
	c, _ := launch["command"].(string)
	if c == "" {
		return p, errors.New("command が空")
	}
	p.command = c
	args, err := expand.Strings(launch["args"])
	if err != nil {
		return p, fmt.Errorf("args: %w", err)
	}
	p.args = args
	env, err := expand.StringMap(launch["env"])
	if err != nil {
		return p, fmt.Errorf("env: %w", err)
	}
	if len(env) > 0 {
		p.env = os.Environ()
		for k, v := range env {
			p.env = append(p.env, k+"="+v)
		}
	}
	if cwd, ok := launch["cwd"]; ok && cwd != nil {
		s, ok := cwd.(string)
		if !ok {
			return p, errors.New("cwd が文字列でない")
		}
		p.cwd = s
	}
	return p, nil
}

// freePort は、127.0.0.1 の空いた TCP のポートを返す。待ち受けて番号を得てから閉じるので、
// アダプターが待ち受けるまでの間に別のプロセスが取ることはありうる（基本設計 6.4。そのときは接続に失敗して始めない）。
func freePort() (int, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	port := ln.Addr().(*net.TCPAddr).Port
	return port, ln.Close()
}

// spawn は、spec のアダプターを、つなぎ方に従って起動する（起動しないつなぎ方では、つなぐ先を決めるだけ）。
// 接続と DAP の初期化はまだ行わない（run が行う）。起動できなければ誤りを返し、子プロセスとソケットを残さない。
// 待たない処理だけなので、ext/server のループの上から呼んでよい。
//
// req: FR-279
func spawn(d *debugger, spec *runSpec) (*session, error) {
	s := newSession(d, spec)
	a := spec.adapter
	if a.direct != nil {
		s.link = &directLink{ctx: s.eventCtx, dial: *a.direct}
		return s, nil
	}
	values := map[string]string{}
	switch a.transport {
	case transportServer:
		launch, err := expandConnect(a.launch, a.transport, values)
		if err != nil {
			return nil, err
		}
		ep, err := parseEndpoint(map[string]any{"host": launch["host"], "port": launch["port"]})
		if err != nil {
			return nil, fmt.Errorf("adapters.%s: %w", a.name, err)
		}
		s.link = &directLink{ctx: s.eventCtx, dial: ep}
		return s, nil
	case transportClientSocket:
		dir, err := os.MkdirTemp("", "vi-imitation-ext-dap-")
		if err != nil {
			return nil, err
		}
		path := filepath.Join(dir, "dap.sock")
		ln, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
		if err != nil {
			_ = os.RemoveAll(dir)
			return nil, err
		}
		s.link = &clientSocketLink{ln: ln, sockDir: dir}
		// dlv の --client-addr の書き方（unix: に続けてソケットのパス）に合わせる。
		values["clientAddr"] = "unix:" + path
	case transportServerPort:
		host := "127.0.0.1"
		if h, ok := a.launch["host"].(string); ok && h != "" && !strings.Contains(h, "${") {
			host = h
		}
		link := newServerPortLink(s.eventCtx, nil, nil)
		s.link = link
		start := func() error {
			port, err := freePort()
			if err != nil {
				return err
			}
			launch, err := expandConnect(a.launch, a.transport, map[string]string{"port": strconv.Itoa(port)})
			if err != nil {
				return err
			}
			p, err := processOf(launch)
			if err != nil {
				return err
			}
			p.port = port
			link.dial = &endpoint{host: host, port: port}
			if err := s.startProcess(p); err != nil {
				return err
			}
			link.exited = s.procDone()
			return nil
		}
		if err := start(); err != nil {
			return nil, err
		}
		// 決めたポートを、アダプターが待ち受ける前に別のプロセスに取られると、アダプターは待ち受けられずに終わる。
		// そのときは、ポートを選び直して 1 回だけ起動し直す（#408 のレビューの推奨 4）。
		s.respawn = start
		return s, nil
	default:
	}
	launch, err := expandConnect(a.launch, a.transport, values)
	if err != nil {
		s.link.closeSocket()
		return nil, err
	}
	p, err := processOf(launch)
	if err != nil {
		s.link.closeSocket()
		return nil, err
	}
	if err := s.startProcess(p); err != nil {
		s.link.closeSocket()
		return nil, err
	}
	return s, nil
}

// spawnChild は、親のセッション parent が受けた startDebugging（request と configuration）から、子のセッションを作る
// （FR-285。基本設計 6.4 の「セッションと状態の分離」）。接続と DAP の初期化は run が行う。待たない処理だけで、debugger.mu を持って呼ぶ。
//
// 子のつなぎ方は次のとおりに決める。
//
//   - 親のアダプターの connectFrom のキーを configuration が持てば、そのつなぐ先へ直に繋ぐ（debugpy の子のプロセス）
//   - 持たず、親が直に繋いだ（connectFrom）なら、親と同じつなぐ先へ新しく繋ぐ
//   - serverPort なら、親が起動したアダプターの同じホストとポートへ新しく繋ぐ（vscode-js-debug）。アダプターは親と子で共に使い、
//     最後の使い手が抜けたときに止める（adapterProc の users）
//   - server なら、同じホストとポートへ新しく繋ぐ
//   - stdio と clientSocket なら、同じ起動の方法でアダプターをもう 1 つ起動する
//
// 子の構成は configuration をそのまま送り、変数の展開も resolveCommand もしない。名前は configuration の name（無ければ親の名前）、
// アダプターの表の名前と adapterID は親と同じにする。終え方は親の request で引く（runSpec の endAs）。
//
// req: FR-285
func spawnChild(d *debugger, parent *session, request string, config map[string]any) (*session, error) {
	ps := parent.spec
	name, _ := config["name"].(string)
	if name == "" {
		name = ps.name
	}
	a := ps.adapter
	a.direct = nil
	if a.connectFrom != "" {
		if raw, ok := config[a.connectFrom]; ok {
			ep, err := parseEndpoint(raw)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", a.connectFrom, err)
			}
			a.direct = &ep
		}
	}
	if a.direct == nil && ps.adapter.direct != nil {
		ep := *ps.adapter.direct
		a.direct = &ep
	}
	spec := &runSpec{name: name, request: request, endAs: ps.endAs, config: config, adapter: a}
	if a.direct == nil && a.transport == transportServerPort {
		s := newSession(d, spec)
		s.parent = parent
		p := parent.getProc()
		p.acquire()
		s.proc = p
		if l, ok := parent.link.(*serverPortLink); ok {
			ep := *l.dial
			s.link = newServerPortLink(s.eventCtx, &ep, p.done)
		}
		return s, nil
	}
	s, err := spawn(d, spec)
	if err != nil {
		return nil, err
	}
	s.parent = parent
	return s, nil
}

// startProcess は、アダプターの子プロセスを起動し、つなぎ方に従って標準入出力をつなぐ（adapterLink の pipeStdio）。
// 起動できなければ、作ったパイプの端をすべて閉じて誤りを返す。
func (s *session) startProcess(p adapterProcess) error {
	d := s.d
	// 子プロセスの実行ファイルと引数は、利用者の設定から来る。拡張機能はそれを起動するためにある。
	// Linux では、アダプターを見張り（guard_linux.go）の下で起動し、拡張機能が SIGKILL で終わってもデバッグ対象を残さない。
	var cmd *exec.Cmd
	if guardAvailable {
		var err error
		if cmd, err = guardCommand(p); err != nil {
			return err
		}
	} else {
		cmd = exec.Command(p.command, p.args...) //nolint:gosec // 利用者が設定したデバッグアダプターを起動する
	}
	cmd.Dir = p.cwd
	cmd.Env = p.env
	var ends pipeEnds
	closeAll := func(fs []*os.File) {
		for _, f := range fs {
			_ = f.Close()
		}
	}
	fail := func(err error) error {
		closeAll(ends.parent)
		closeAll(ends.child)
		return err
	}
	out, err := s.link.pipeStdio(cmd, &ends)
	if err != nil {
		return fail(err)
	}
	if out.debuggee {
		go s.forward(out.r, s.appendStream)
	} else {
		// アダプターのログは、拡張機能のログ（本体が記録する）へ書く。
		go s.forward(out.r, func(text string) { d.logf("adapter: %s", strings.TrimRight(text, "\n")) })
	}
	// 見張りの下で起動するときは、アダプターが終わったことを知らせる口を渡す（guardNotifyArg。#677）。
	// 見張りは、アダプターが終わった後も、デバッグ対象が置いていった子孫を止めるまで残りうるので、見張りの終わりでなく口の終わりで、
	// アダプターが終わったと見る。
	var notifyR *os.File
	if guardAvailable {
		r, w, err := os.Pipe()
		if err != nil {
			return fail(err)
		}
		ends.parent, ends.child = append(ends.parent, r), append(ends.child, w)
		cmd.ExtraFiles = []*os.File{w}
		notifyR = r
	}
	if err := startAdapter(cmd); err != nil {
		return fail(err)
	}
	proc := newAdapterProc(cmd)
	s.procMu.Lock()
	s.proc = proc
	s.procMu.Unlock()
	closeAll(ends.child)
	var doneOnce sync.Once
	adapterDone := func() {
		doneOnce.Do(func() {
			if s.getProc() != proc {
				// ポートを選び直して起動し直した後の、前のプロセスの終わりである。
				proc.markDone()
				proc.stopDescendants()
				return
			}
			// 見張りが残っていれば、デバッグ対象が置いていった子孫を、前と同じ時点まで残す（#677）。
			// 後始末（sessionEnded）が次のデバッグを始める前に lingering に置くため、done を閉じる前に呼ぶ。
			d.lingerAdapter(s, proc)
			proc.markDone()
			// 子プロセスが終わったら、ソケットを閉じて Accept を終わらせ、接続は、届いているメッセージを読み終えてから閉じる（#781）。
			s.link.closeSocket()
			if c := s.getConn(); c != nil {
				go c.closeAfterEOF(eofGrace)
			}
		})
	}
	if notifyR != nil {
		go func() {
			_, _ = io.Copy(io.Discard, notifyR)
			_ = notifyR.Close()
			adapterDone()
		}()
	}
	go func() {
		_ = cmd.Wait()
		proc.markGuardDone()
		adapterDone()
	}()
	return nil
}
