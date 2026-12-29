// Command vi-imitation は、エディタ本体の実行ファイルである。
//
// 引数のファイルを開き、端末（標準入力と標準出力）でエディタを動かす。
// 編集の状態を持つのは server（internal/server）で、端末を持つのは編集の client（internal/client）である（基本設計 1.2）。
//
// tmux と herdr の中では、server を window（タブ）ごとに別のプロセスで動かす（FR-59）。
// 起動したらソケットのパスを決め（autostart.go の connectAuto）、そのパスの server に編集の client として繋ぐ。
// server がいなければ、自分の子として -server で起動してから繋ぐ。
// それ以外（FR-60）では、server と編集の client を 1 つのプロセスの中で組み立て、両者を internal/protocol の接続でつなぐ。
// このときも server のソケットを待ち受ける。
//
// 要件定義 8.1 の応答の計測のために、server と編集の client を別のプロセスで動かすオプションを持つ（利用者向けではない）。
// -listen <パス> は server だけを起動し、-connect <パス> はそのパスの server に編集の client として繋ぐ。
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"syscall"
	"time"

	"github.com/piplupflipper/vi-imitation/internal/client"
	"github.com/piplupflipper/vi-imitation/internal/command"
	"github.com/piplupflipper/vi-imitation/internal/config"
	"github.com/piplupflipper/vi-imitation/internal/editor"
	"github.com/piplupflipper/vi-imitation/internal/exthost"
	"github.com/piplupflipper/vi-imitation/internal/mux"
	"github.com/piplupflipper/vi-imitation/internal/protocol"
	"github.com/piplupflipper/vi-imitation/internal/server"
	"github.com/piplupflipper/vi-imitation/internal/term"
	"github.com/piplupflipper/vi-imitation/internal/version"
)

// closeTimeout は、終了のときに拡張機能が止まるのを待つ上限である。超えたら残りを SIGKILL で終わらせる（editor.Editor.Close）。
const closeTimeout = 5 * time.Second

// wrapLogHandler は、テストだけが設定する。nil でなければ、edit はロガーの Handler をこれで包む。
// pty の結合のテストが、拡張機能の goroutine（標準エラー出力の記録）の中で panic を起こし、端末が戻ることを確かめるのに使う。
var wrapLogHandler func(slog.Handler) slog.Handler

func main() {
	// 実行ファイルの名前が vi-imitation-remote（配布物の symlink）なら -remote を、vi-imitation-remote-tab なら -remote-tab を
	// 付けたものとして動く（FR-343、FR-355）。
	if err := run(remoteArgs(os.Args[0], os.Args[1:]), os.Stdin, os.Stdout, os.Stderr); err != nil {
		// -h と --help は、使い方を表示したうえで正常終了とする。
		if errors.Is(err, flag.ErrHelp) {
			return
		}
		// 中継（-popup-relay）は、中のコマンドと同じ終了コードで終わる（#517）。
		if code, ok := errors.AsType[exitCodeError](err); ok {
			os.Exit(int(code))
		}
		fmt.Fprintln(os.Stderr, "vi-imitation:", err)
		os.Exit(1)
	}
}

// run は、コマンドライン引数を解釈して処理を実行する。
// テストから呼び出せるように、引数と入出力を受け取る形にしている。
// エディタを動かすのは、stdin と stdout がどちらも端末の *os.File のときだけである。
func run(args []string, stdin io.Reader, stdout, stderr io.Writer) error {
	flags := flag.NewFlagSet("vi-imitation", flag.ContinueOnError)
	flags.SetOutput(stderr)
	flags.Usage = func() {
		_, _ = fmt.Fprintln(flags.Output(), "使い方: vi-imitation [オプション] [ファイル ...]\n       vi-imitation --docs [話題 [節]]\n       vi-imitation --docs --headings 話題") // 使い方を書けなくても続ける
		flags.PrintDefaults()
	}
	showVersion := flags.Bool("version", false, "バージョンを表示して終了する")
	// req: FR-172
	showDocs := flags.Bool("docs", false, "本体に埋め込んだ文書（設定、キーの割り当て、Ex コマンド、拡張機能、デバッグの案内）を出して終了する。--docs で話題の一覧、--docs <話題> [節] でその文書")
	docsHeadings := flags.Bool("headings", false, "--docs と一緒に書き、話題の文書の見出しの一覧を出す（--docs --headings <話題>）")
	logPath := flags.String("log", "", "ログを追記するファイル。指定しなければログを書かない（画面を崩さないため、標準エラー出力には書かない）")
	// req: FR-119
	readOnly := flags.Bool("R", false, "引数のファイルを、編集を禁止した状態で開く（:readonly で解ける）")
	listen := flags.String("listen", "", "計測用（利用者向けではない）。端末を使わずに server だけを起動し、このパスのソケットで編集の client を待つ")
	connect := flags.String("connect", "", "内部用と計測用（利用者向けではない）。このパスのソケットの server に編集の client として繋ぎ、引数のファイルをこの client のタブに開かせる（server が見比べのために分割したペインの client もこれで繋ぐ）")
	serverPath := flags.String("server", "", "内部用（利用者は指定しない）。tmux と herdr の中で起動した編集の client が、このパスのソケットの server として自分の子に起動する")
	// req: FR-84
	newServer := flags.Bool("new", false, "環境変数 "+envSocket+" があっても親の server に繋がず、新しい server と client を起動する（エディタの中で起動したエディタを、別のエディタとして使う）")
	popupView := flags.Uint64(server.ComponentFlagPopup[1:], 0, "内部用（利用者は指定しない）。server が端末多重化ソフトのポップアップの中で、この ID の部品を描く client として起動する")
	paneView := flags.Uint64(server.ComponentFlagPane[1:], 0, "内部用（利用者は指定しない）。server が端末多重化ソフトのペインの中で、この ID の部品を描く client として起動する")
	// req: FR-356
	relayID := flags.Uint64(server.RelayFlag[1:], 0, "内部用（利用者は指定しない）。server が herdr app の :terminal.popup の窓の中で、この ID の中継として起動する。-- の後のコマンドを自分の pty で動かし、-connect の server から届いた入力も書く")
	// req: FR-342
	remote := flags.Bool(remoteFlag[1:], false, "引数のファイルがすべて同じ server の別の編集の client のタブなら、新しい画面を作らずにそのタブを見せて終わる（下のエディタを覆うポップアップは閉じる）。そうでなければ -remote を付けないときと同じく編集する。:terminal.popup のポップアップの中の GIT_EDITOR に使う")
	// req: FR-355
	remoteTab := flags.Bool(remoteTabFlag[1:], false, "-remote と同じく、引数のファイルがすべて別の編集の client のタブならそのタブを見せて終わる。:terminal.popup のポップアップの中では、誰のタブでもないファイルも、その場で編集せずにポップアップの下のエディタのタブに開いて終わる（ポップアップは閉じる）。:terminal.popup のポップアップの中の EDITOR と VISUAL に使う")

	if err := flags.Parse(args); err != nil {
		return fmt.Errorf("引数の解釈に失敗: %w", err)
	}

	if *showVersion {
		_, err := fmt.Fprintln(stdout, version.String())
		return err
	}
	if *showDocs {
		// 起動の引数のファイルと名前がぶつからないよう、サブコマンド（vi-imitation docs）にせずオプションにした。
		// 端末を使わないので、端末かどうかを確かめる前に出す。
		return runDocs(flags.Args(), *docsHeadings, stdout)
	}
	if *docsHeadings {
		return errors.New("--headings は --docs と一緒に書く（vi-imitation --docs --headings <話題>）")
	}
	if *relayID != 0 {
		in, _ := stdin.(*os.File)
		out, outOK := stdout.(*os.File)
		if !outOK {
			return errNotTerminal
		}
		return popupRelay(*relayID, flags.Args(), in, out, *logPath, *connect)
	}
	if *popupView != 0 || *paneView != 0 {
		in, inOK := stdin.(*os.File)
		out, outOK := stdout.(*os.File)
		if !inOK || !outOK {
			return errNotTerminal
		}
		if *popupView != 0 && *paneView != 0 {
			return errors.New("-popup と -pane は同時に指定できない")
		}
		kind, view := protocol.KindPopup, *popupView
		if *paneView != 0 {
			kind, view = protocol.KindPane, *paneView
		}
		return component(kind, view, in, out, *logPath, *connect)
	}
	line, files, err := parseStartLine(flags.Args(), afterDashDash(args, flags.NArg()))
	if err != nil {
		return err
	}
	fromStdin, err := hasStdinArg(files)
	if err != nil {
		return err
	}
	sock := os.Getenv(envSocket)
	waiting := sock != "" && !*newServer && countSet(*listen, *connect, *serverPath) == 0
	var stdinText *string
	var tty *os.File
	if fromStdin {
		// req: FR-158
		if *listen != "" || *serverPath != "" {
			return errors.New("-listen と -server では - を指定できない")
		}
		// 読んでから断ると読んだ中身を失うので、読む前に、待つだけの client かエディタとして動けるかを確かめる。
		// VI_IMITATION_SOCKET の server がもういなければ（古い環境変数が残っている）、エディタとして動く（下の waiting の Dial と同じ）。
		if waiting && !serverAlive(sock) {
			waiting = false
		}
		if !waiting {
			// エディタとして動くには、標準出力が端末で、キーを読む端末を開ける必要がある。
			if out, ok := stdout.(*os.File); !ok || !term.IsTerminal(out) {
				return errNotTerminal
			}
			if tty, err = os.OpenFile(ttyPath, os.O_RDWR, 0); err != nil {
				return fmt.Errorf("キーを読む端末を開けない: %w", err)
			}
			defer func() { _ = tty.Close() }() // 閉じる誤りは扱えない
		}
		text, rerr := readStdin(stdin, stderr)
		if rerr != nil {
			return rerr
		}
		stdinText, files = &text, nil
	}
	if waiting {
		// :! などの子孫として起動した vi-imitation は、待つだけの client になる（FR-83）。
		// VI_IMITATION_SOCKET の server がもう無ければ、規則 2 以降でソケットを決める編集の client として動く（基本設計 1.2）。
		if conn, derr := protocol.Dial(sock); derr == nil {
			return waitClient(conn, os.Getenv, files, stdinText, *readOnly, line)
		}
	}
	switch {
	case countSet(*listen, *connect, *serverPath) > 1:
		return errors.New("-listen、-connect、-server は同時に指定できない")
	case *listen != "":
		return serve(*listen, files, *readOnly, *logPath)
	case *serverPath != "":
		if flags.NArg() > 0 || *readOnly {
			return errors.New("-server ではファイルと -R を指定できない（繋いだ client が送る）")
		}
		return serveAuto(*serverPath, *logPath)
	}

	in, inOK := stdin.(*os.File)
	out, outOK := stdout.(*os.File)
	if stdinText != nil {
		// 標準入力は読み終えたので、キーは端末から読む（FR-158。Vim 9.1 も読み終えた後は端末から読む）。
		if tty == nil {
			// 読む前には VI_IMITATION_SOCKET の server がいたが、読む間に終わった。端末は読む前に確かめていない
			if tty, err = os.OpenFile(ttyPath, os.O_RDWR, 0); err != nil {
				return fmt.Errorf("キーを読む端末を開けない: %w", err)
			}
			defer func() { _ = tty.Close() }() // 閉じる誤りは扱えない
		}
		in, inOK = tty, true
	}
	if !inOK || !outOK {
		return errNotTerminal
	}
	return edit(launch{files: files, stdin: stdinText, readOnly: *readOnly, line: line, remote: *remote || *remoteTab, remoteTab: *remoteTab}, in, out, *logPath, *connect, *newServer)
}

// launch は、起動の引数で開くものである。
type launch struct {
	// files は、起動の引数のファイルである。
	files []string
	// stdin は、起動の引数の - で標準入力から読んだ中身である（FR-158）。nil なら - を書いていない。files とは一緒にならない（hasStdinArg）。
	stdin *string
	// readOnly は、起動のオプション -R で、files と stdin を編集を禁止した状態で開く（FR-119）。
	readOnly bool
	// line は、起動の引数の +{行番号}（FR-344）で、最初のタブのカーソルを置く行である。0 なら書いていない。
	line int
	// remote は、起動のオプション -remote（FR-342）である。server に繋ぐ編集の client の Hello に載せる。
	// 1 つのプロセスの構成（FR-60）では、ほかの client がいないので使わない。
	remote bool
	// remoteTab は、起動のオプション -remote-tab（FR-355）である。remote と一緒に立てる。server に繋ぐ編集の client の Hello に載せる。
	remoteTab bool
}

// releaseStdin は、server へ送り終えた標準入力の中身を、この client で手放す（FR-158。releaseMemory）。
func (a *launch) releaseStdin() {
	if a.stdin != nil {
		a.stdin = nil
		releaseMemory()
	}
}

var errNotTerminal = errors.New("標準入力と標準出力が端末のときだけ起動できる")

// countSet は、values のうち空でないものの数を返す。
func countSet(values ...string) int {
	n := 0
	for _, v := range values {
		if v != "" {
			n++
		}
	}
	return n
}

// edit は、端末を開いてエディタを動かし、終わったら端末を元に戻す。
//
// 端末は、次のどの終わり方でも元に戻す（基本設計 8 章）。
//
//   - :q などで Run が戻ったとき
//   - SIGTERM、SIGHUP、SIGINT を受けたとき（Run の ctx を取り消し、Run が戻ってから戻す）。
//     シグナルの受け付けは端末を開く前に始めるので、起動の途中（設定とファイルの読み込み）に受けても、
//     既定の動作で終わらずに、読み込みを終えてから Run が直ちに戻り、端末を戻す
//   - 本体の goroutine で panic したとき（その goroutine の上で戻してから panic を続ける。#114）。
//     この goroutine（イベントループ）は guard、internal/term の goroutine と client を動かす goroutine は term.Terminal.RestoreOnPanic、
//     client がキーを送る goroutine と、端末を渡して子プロセスを動かす goroutine は internal/client の中の recover、
//     internal/editor、internal/server、internal/mux、internal/exthost（拡張機能との接続の internal/rpc を含む）の goroutine は
//     editor.Config.OnPanic で戻す
//
// Go の panic は他の goroutine の recover で捕まえられないので、戻すのは panic した goroutine 自身である。
// 標準ライブラリの関数だけを呼ぶ goroutine（signalContext、子プロセスの回収の cmd.Wait など。一覧は基本設計 8 章）の panic と、
// clientUntil が接続を閉じる関数の panic と、SIGKILL で終わったときは戻せない。
// args は起動の引数で開くもので、ファイルか、- で標準入力から読んだ中身（FR-158）である。args.readOnly（-R）なら編集を禁止した状態で開く（editor.Config.ReadOnlyArgs）。
// in は、キーを読む端末である。- で標準入力を読んだときは、呼び出し側が開いた /dev/tty である。
// connect が空でなければ、server を動かさずに、そのパスの server に編集の client として繋ぎ、args をその client のタブに開かせる。
// newServer（--new。FR-84）なら、端末多重化ソフトの中でも同じ window の server に繋がず、1 つのプロセスの構成で新しい server と client を動かす
// （server のソケットは、プロセス ID と乱数の名前のディレクトリに置く。基本設計 4.9）。
//
// 端末を子プロセスへ渡している間（:!。FR-80）は、端末の <C-c> と <C-\> が本体にも SIGINT と SIGQUIT で届くので、
// その間は internal/client が signal.Ignore で無視にし、終わったら signalContext の受け取りを登録し直す（term.Terminal.SetInterruptRestore）。
func edit(args launch, in, out *os.File, logPath, connect string, newServer bool) (err error) {
	logger, closeLog, err := openLog(logPath)
	if err != nil {
		return err
	}
	defer closeLog()
	if wrapLogHandler != nil {
		logger = slog.New(wrapLogHandler(logger.Handler()))
	}

	ctx, stop, renotify := signalContext()
	defer stop()
	tm, err := term.Open(in, out, term.Options{})
	if errors.Is(err, term.ErrNotTerminal) {
		return errNotTerminal
	}
	if err != nil {
		return fmt.Errorf("端末を開けない: %w", err)
	}
	tm.SetInterruptRestore(renotify)
	defer func() { _ = tm.Close() }() // Close は誤りを返さない
	return guard(tm.Restore, func() error {
		if connect != "" {
			conn, err := protocol.Dial(connect)
			if err != nil {
				return fmt.Errorf("server に繋げない: %w", err)
			}
			// ファイルとペインと作業ディレクトリを載せた Hello で繋ぐ（server が分割したペインの client は、
			// 見比べの印の環境変数とペインを知らせる要がある。#245）。
			first, problem := startClient(conn, tm, args)
			if problem != nil {
				_ = conn.Close() // 使わない接続。閉じる誤りは扱えない
				return problem
			}
			args.releaseStdin()
			return continueClient(ctx, conn, first, tm, logger)
		}
		if newServer {
			// req: FR-84
			return runEditor(ctx, args, tm, logger, nil)
		}
		start := func(path string) (*serverChild, error) {
			return startServerProcess(path, startOptions{logPath: logPath})
		}
		connect := func() (protocol.ClientConn, error) {
			return connectAuto(ctx, os.Getenv, mux.Detect(os.Getenv), start, logger)
		}
		hello := func(c protocol.ClientConn) (protocol.ServerMessage, error) { return startClient(c, tm, args) }
		// 終わる途中の server に繋いだら、server を起動し直して繋ぎ直す（#625）。
		conn, first, problem := connectStarted(ctx, time.Now().Add(startTimeout), connect, hello, logger)
		if conn != nil {
			args.releaseStdin()
			return continueClient(ctx, conn, first, tm, logger)
		}
		if problem != nil {
			logger.Warn("server を使えない", "err", problem)
		}
		return runEditor(ctx, args, tm, logger, problem)
	})
}

// guard は、f を実行し、f が戻るか panic したら restore を呼ぶ。
// panic は restore の後にそのまま続ける（スタックトレースが、元に戻した端末に出る）。
// f の誤りを、restore の誤りより優先して返す。
func guard(restore func() error, f func() error) (err error) {
	defer func() {
		if p := recover(); p != nil {
			_ = restore() // panic を続けるので、戻す誤りは捨てる
			panic(p)
		}
	}()
	err = f()
	if rerr := restore(); rerr != nil && err == nil {
		err = fmt.Errorf("端末を戻せない: %w", rerr)
	}
	return err
}

// runEditor は、server と編集の client を 1 つのプロセスの中で組み立て（FR-60 の構成。基本設計 1.2）、args を開いて、server の Run が戻るまで動かす。
// args.stdin（FR-158）は、同じプロセスの中なので写さずに server へ渡す。
// server と client の間は protocol.Pipe でつなぐ。server の Run はこの goroutine で、client の Run は別の goroutine で動かす。
// server の Run が戻ると接続が閉じ、client が端末を戻す。それを待ってから拡張機能を止める（editor.Editor.Close の doc の順序）。
// ctx はシグナルで取り消される。起動の途中で取り消されていれば、Run は直ちに戻る。
// problem が nil でなければ、端末多重化ソフトの中なのに server を使えなかった理由で、起動後のメッセージで知らせる（基本設計 1.2）。
//
// req: FR-60
func runEditor(ctx context.Context, args launch, tm *term.Terminal, logger *slog.Logger, problem error) error {
	cfg := loadConfig(logger)
	cfg.ReadOnlyArgs = args.readOnly
	if problem != nil {
		cfg.Problems = append(cfg.Problems, problem)
	}
	// editor、exthost、server が起こす goroutine の panic でも、その goroutine の上で端末を戻してから panic を続ける（基本設計 8 章）。
	// 端末を持つのは client だが、同じプロセスの中なので server の側からも戻せる。
	cfg.OnPanic = func() { _ = tm.Restore() } // panic を続けるので、戻す誤りは捨てる
	// server のソケットは、MCP のソケットと同じディレクトリに置く（基本設計 1.2 の `<名前>/`）。
	// 1 つのプロセスの構成の `<名前>` は、MCP のソケットと同じくプロセス ID と乱数から作る（FR-60）。
	sock, err := exthost.NewMCPSocket()
	if err != nil {
		logger.Warn("server と MCP のソケットのディレクトリを作れない", "err", err)
		sock = nil
	} else {
		cfg.MCPSocket = sock.Path
		cfg = withChildEnv(cfg, filepath.Join(filepath.Dir(sock.Path), server.SocketName), logger)
	}
	defer func() {
		if rerr := sock.Remove(); rerr != nil { // 拡張機能を止めた後（closeServer の後）に消す
			logger.Warn("ソケットのディレクトリを消せない", "err", rerr)
		}
	}()
	srv, err := server.New(cfg)
	if err != nil {
		return fmt.Errorf("エディタを作れない: %w", err)
	}
	if args.stdin != nil {
		// req: FR-158
		srv.OpenStdin(*args.stdin, args.readOnly)
	}
	if err = openFiles(srv, args.files); err != nil {
		closeServer(srv, logger)
		return err
	}
	srv.StartLine(args.line) // req: FR-344
	// 1 つのプロセスの構成でも server のソケットを待ち受ける（FR-60。基本設計 1.2）。待ち受けられなくても編集は続ける。
	var ln net.Listener
	if sock != nil {
		if ln, err = server.ListenInOwnDir(filepath.Join(filepath.Dir(sock.Path), server.SocketName)); err != nil {
			logger.Warn("server のソケットで待ち受けられない", "err", err)
			ln = nil
		}
	}

	clientConn, serverConn := protocol.Pipe()
	clientDone := make(chan error, 1)
	go func() {
		defer tm.RestoreOnPanic()
		clientDone <- client.Run(tm, clientConn, logger)
	}()
	runErr := srv.Serve(ctx, ln, serverConn)
	// 拡張機能の終了は数秒かかることがあるので、先に client に端末を戻させる（editor.Editor.Close の doc）。
	// server の終わり方（client.ErrServerLost など）は、同じプロセスの server の runErr で知らせるので、ここでは端末を戻す誤りだけを見る。
	var exitErr *client.ServerExitError
	if err := <-clientDone; err != nil && !errors.Is(err, client.ErrServerLost) && !errors.As(err, &exitErr) {
		logger.Error("端末を戻せない", "err", err)
	}
	closeServer(srv, logger)

	switch {
	case runErr == nil:
		return nil
	case errors.Is(runErr, editor.ErrTerminalLost):
		return errors.New("端末の入力が閉じた")
	case ctx.Err() != nil:
		return fmt.Errorf("シグナルを受けて終了した: %w", context.Cause(ctx))
	}
	return runErr
}

// openFiles は、files を srv で開く。
// Vim と同じく、引数の順にバッファの番号（:ls、:b N）を付け、最初のファイルをカーソルのあるバッファにする。
// Open は開いたバッファへ移るので、最後に最初のファイルをもう一度開いて移る（開いているファイルは開き直さない）。
func openFiles(srv *server.Server, files []string) error {
	order := files
	if len(files) > 1 {
		order = append(slices.Clone(files), files[0])
	}
	for _, f := range order {
		if err := srv.Open(f); err != nil {
			return fmt.Errorf("%s を開けない: %w", f, err)
		}
	}
	return nil
}

// serve は、-listen のときの本体で、server だけを動かす（基本設計 1.2 の計測のためのオプション。利用者向けではない）。
// 端末を使わない。path のソケットで待ち受け、files を開き、最初に繋いだ編集の client の終わり（:q か、接続が切れた）かシグナルで終わる。
func serve(path string, files []string, readOnly bool, logPath string) error {
	logger, closeLog, err := openLog(logPath)
	if err != nil {
		return err
	}
	defer closeLog()
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGHUP, syscall.SIGINT)
	defer stop()

	cfg := withChildEnv(loadConfig(logger), path, logger)
	cfg.ReadOnlyArgs = readOnly
	srv, err := server.New(cfg)
	if err != nil {
		return fmt.Errorf("エディタを作れない: %w", err)
	}
	defer closeServer(srv, logger)
	if err = openFiles(srv, files); err != nil {
		return err
	}
	ln, err := server.Listen(path)
	if err != nil {
		return fmt.Errorf("server のソケットで待ち受けられない: %w", err)
	}
	err = srv.Serve(ctx, ln, nil)
	switch {
	case err == nil, errors.Is(err, editor.ErrTerminalLost):
		// 最後の編集の client が終わったら、server も終わる（FR-61）
		return nil
	case ctx.Err() != nil:
		return fmt.Errorf("シグナルを受けて終了した: %w", context.Cause(ctx))
	}
	return err
}

// continueClient は、startClient で最初のメッセージ first を受けた conn で、編集の client として動く（基本設計 1.2）。
// tmux と herdr の中で server に繋いだときと、-connect のときに使う。
// server が接続を閉じるか、端末の入力が終わるまで動かす。ctx が終わったら接続を閉じ、端末を戻して終わる。
func continueClient(ctx context.Context, conn protocol.ClientConn, first protocol.ServerMessage, tm *term.Terminal, logger *slog.Logger) error {
	return clientUntil(ctx, conn, func() error { return client.Continue(tm, conn, first, logger) })
}

// startClient は、tmux と herdr の中で繋いだ server へ、起動の引数のファイル（絶対パスにしたもの）と -R とペインと作業ディレクトリを
// 載せた Hello を送り（clientHello）、最初のメッセージを返す（client.Start）。server は、この client を繋いだ後にファイルを開く。
// 同じ server に別の編集の client が繋いでいても、この client を足す（FR-62）。
//
// 最初のメッセージの前に接続が切れたときは、problem に理由を入れて返す。呼び出し側は、それを知らせて 1 つのプロセスで動かす。
// 理由付きの終わりの知らせ（ファイルを開けないなど）は first として返し、client.Continue がその理由で終わる。
// args.stdin（FR-158）は Hello.Stdin に載せる。server はそれを名前の無いバッファのタブとして開く。
func startClient(conn protocol.ClientConn, tm *term.Terminal, args launch) (first protocol.ServerMessage, problem error) {
	abs := make([]string, len(args.files))
	for i, f := range args.files {
		a, err := filepath.Abs(f)
		if err != nil {
			return nil, fmt.Errorf("%s の絶対パスを決められないので 1 つのプロセスで動かす: %w", f, err)
		}
		abs[i] = a
	}
	w, h := tm.Size()
	hello := clientHello(os.Getenv, abs, args.readOnly, w, h)
	hello.Stdin = args.stdin // req: FR-158
	hello.Line, hello.Remote, hello.RemoteTab = args.line, args.remote, args.remoteTab
	// 見比べの待ちの印は Hello で知らせたら要らない。この client が端末を渡して起動する子プロセス（:! のシェル）に残さない（PR #247 の再レビューの推奨 2）。
	_ = os.Unsetenv(editor.EnvSplit) // 外せなくても、印は server が照らし合わせ済みの値なので害は無い
	hello.Features = client.Features(tm)
	first, err := client.Start(conn, hello)
	if err != nil {
		return nil, fmt.Errorf("server に繋げないので 1 つのプロセスで動かす: %w", err)
	}
	return first, nil
}

// clientUntil は、編集の client として動く run を、ctx が終わったら conn を閉じる形で動かす。
func clientUntil(ctx context.Context, conn protocol.ClientConn, run func() error) error {
	stopClose := context.AfterFunc(ctx, func() { _ = conn.Close() }) // client.Run が端末を戻して戻る
	defer stopClose()
	if err := run(); err != nil {
		return err
	}
	if ctx.Err() != nil {
		return fmt.Errorf("シグナルを受けて終了した: %w", context.Cause(ctx))
	}
	return nil
}

// loadConfig は、設定ファイルと拡張機能の宣言ファイルを internal/config で読み、editor.Config に写す。
// 置き場所は config.DefaultPath と config.ExtensionDirs（どちらも仮）に従う。
// 誤り（位置と内容）は editor.Config.Problems に入れ、エディタが起動後に最初の 1 件を知らせる（基本設計 8 章）。
// 誤りのある項目は config が既定値のままにするので、誤りがあっても起動する。
// 設定の extensions.memoryLimitMb（FR-20）は、exthost.Config.MemoryLimitMB にそのまま写す（#107）。
// 設定の extensions.willSaveTimeoutMs（FR-177）は、exthost.Config.WillSaveTimeout にそのまま写す（#339）。
//
// req: FR-177
func loadConfig(logger *slog.Logger) editor.Config {
	var problems []error
	var cfg config.Config
	path, pathErr := config.DefaultPath()
	var cfgErrs []error
	if pathErr != nil {
		problems = append(problems, fmt.Errorf("設定ファイルの場所を決められない: %w", pathErr))
	} else {
		cfg, cfgErrs = config.Load(path)
		cfgErrs = append(cfgErrs, cfg.CheckAppearance(appearanceCheck)...)
		// keymap の右辺に書いた操作の ID（FR-126）を本体の操作の表で確かめ、使えない項目を位置付きの誤りにして除く。
		cfgErrs = append(cfgErrs, cfg.CheckKeymapActions(editor.KeymapActionCheck(cfg.Leader))...)
	}
	exe, err := os.Executable()
	if err != nil {
		logger.Warn("実行ファイルのパスを決められないので、同梱の拡張機能を探さない", "err", err)
		exe = ""
	}
	exts, extErrs := config.LoadExtensions(config.ExtensionDirs(exe), cfg)
	specs := make([]exthost.Spec, len(exts))
	for i, x := range exts {
		specs[i] = exthost.Spec(x)
	}
	// commandAliases の別名（FR-150）を、本体の別名の表に書いた順に足す。付け替える先に拡張機能のコマンドを書けるので、
	// 宣言ファイルを読んだ後に確かめ、足せない別名を位置付きの誤りにして除く。
	aliases, addAlias := editor.CommandAliases(specs)
	if pathErr == nil {
		cfgErrs = append(cfgErrs, cfg.CheckCommandAliases(addAlias)...)
		// keymap の右辺に書いた Ex コマンド（FR-154）は、拡張機能のコマンドと別名の名前で書けるかが決まるので、別名を足した後に確かめる。
		cfgErrs = append(cfgErrs, cfg.CheckKeymapCommands(editor.KeymapCommandCheck(cfg.Leader, specs, aliases))...)
		config.SortErrors(cfgErrs)
		problems = append(problems, cfgErrs...)
		// 配色のファイルの誤りは、設定ファイルの誤りの後に知らせる（最初の 1 件は設定ファイルの誤りにする）。
		problems = append(problems, cfg.LoadColorScheme(filepath.Dir(path), appearanceCheck)...)
	}
	problems = append(problems, extErrs...)
	for i, p := range problems {
		problems[i] = shortProblem(p)
	}
	host := exthost.Config{Logger: logger, MemoryLimitMB: cfg.MemoryLimitMB, WillSaveTimeout: cfg.WillSaveTimeout}
	// 設定ファイルの checkIntervalMs の 0 は「定期的に確かめない」で、editor.Config.CheckInterval では負の値に当たる。
	var interval time.Duration
	if d := cfg.CheckInterval; d != nil {
		interval = *d
		if interval == 0 {
			interval = -1
		}
	}
	return editor.Config{
		AutoRead:         cfg.AutoRead,
		CheckInterval:    interval,
		Keymap:           cfg.Keymap,
		KeymapActions:    cfg.KeymapActions,
		KeymapCommands:   cfg.KeymapCommands,
		Leader:           cfg.Leader,
		SyncTimeout:      cfg.SyncTimeout,
		StartSyncTimeout: cfg.StartSyncTimeout,
		FileTypes:        cfg.FileTypes,
		FixEndOfLine:     cfg.FixEndOfLine,
		Options:          cfg.Options,
		FileTypeOptions:  cfg.FileTypeOptions,
		CommandAliases:   aliases,
		IncrementWords:   cfg.IncrementWords,
		ReadOnlyPaths:    cfg.ReadOnlyPaths,
		Snippets:         cfg.Snippets,
		ColorScheme:      uiColors(cfg.SchemeColors),
		Colors:           uiColors(cfg.Colors),
		Symbols:          cfg.Symbols,
		Icons:            uiIcons(cfg.Icons),
		StatusLine:       uiStatusLine(cfg.StatusLine),
		TabLine:          uiTabLine(cfg.TabLineShow),
		TabLineParts:     uiStatusLine(cfg.TabLineParts),
		Registers: command.RegisterConfig{
			HistorySize:     cfg.RegisterHistorySize,
			MaxEntryBytes:   cfg.RegisterMaxEntryBytes,
			DeleteToHistory: cfg.DeleteToHistory,
		},
		NoClipboard:    cfg.RegisterClipboard == config.ClipboardOff,
		ElevateCommand: cfg.ElevateCommand,
		StateDir:       stateDir(logger),
		Extensions:     specs,
		Host:           host,
		Logger:         logger,
		Problems:       problems,
	}
}

// stateDir は、状態のファイル（アンドゥの履歴とカーソルの位置。FR-165、FR-166）の置き場（config.StateDir）を返す。
// XDG_STATE_HOME と HOME がどちらも無くて決められなければ、ログに記録して空を返す（状態を残さない）。
func stateDir(logger *slog.Logger) string {
	dir, err := config.StateDir()
	if err != nil {
		logger.Warn("状態のファイルの置き場を決められない", "err", err)
		return ""
	}
	return dir
}

// shortProblem は、画面の 1 行に出す設定の誤りの、ファイルのパスを短くする。
// 設定ファイルはファイル名だけ（config.jsonc）、宣言ファイルは拡張機能のディレクトリの名前とファイル名（line/manifest.json）、
// 配色のファイルは配色のディレクトリの名前とファイル名（colors/iceberg.jsonc）にする。
// 絶対パスのままだと、80 桁の端末では位置と内容がコマンドラインの行の幅で切れて見えない。
// 置き場所は config.DefaultPath と config.ExtensionDirs で決まるので、名前だけで利用者が辿れる。
func shortProblem(err error) error {
	ce, ok := err.(*config.Error) //nolint:errorlint // 包んだ誤りは、包んだ文言を保つために短くしない
	if !ok || ce.Path == "" {
		return err
	}
	short := *ce
	short.Path = filepath.Base(ce.Path)
	if short.Path == config.ManifestFileName || filepath.Base(filepath.Dir(ce.Path)) == config.ColorSchemeDir {
		short.Path = filepath.Join(filepath.Base(filepath.Dir(ce.Path)), short.Path)
	}
	return &short
}

// serverCloser は、closeServer が終わらせる server である（server.Server）。テストが、呼ぶ順を確かめるために差し替える。
type serverCloser interface {
	PrepareClose()
	Close(ctx context.Context) error
}

// closeServer は、srv の後始末をしてから、拡張機能を止める。
// 拡張機能を止める期限（closeTimeout）は、カーソルの位置と入力の履歴を残し終えてから数え始める。
// 残す処理は、状態のファイルのロックを closeTimeout より長く待つことがあるためである（server.Server.PrepareClose。#593）。
func closeServer(srv serverCloser, logger *slog.Logger) {
	srv.PrepareClose()
	ctx, cancel := context.WithTimeout(context.Background(), closeTimeout)
	defer cancel()
	if err := srv.Close(ctx); err != nil {
		logger.Error("拡張機能の終了に失敗", "err", err)
	}
}

// openLog は、path へ追記するロガーを返す。path が空なら、何も書かないロガーを返す。
func openLog(path string) (*slog.Logger, func(), error) {
	if path == "" {
		return slog.New(slog.DiscardHandler), func() {}, nil
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return nil, nil, fmt.Errorf("ログのファイルを開けない: %w", err)
	}
	return slog.New(slog.NewTextHandler(f, nil)), func() { _ = f.Close() }, nil // 閉じる誤りは記録する先が無い
}
