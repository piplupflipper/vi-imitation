package editor

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/ext/server"
	"github.com/piplupflipper/vi-imitation/internal/editcmd"
	"github.com/piplupflipper/vi-imitation/internal/exthost"
	"github.com/piplupflipper/vi-imitation/internal/rpc"
	"github.com/piplupflipper/vi-imitation/internal/testenv"
	"github.com/piplupflipper/vi-imitation/internal/ui"
)

// テスト用の拡張機能は、テストの実行ファイル自身を、引数 fakeExtFlag と動き方の名前を付けて起動したものである。
// TestMain はこの引数を見たら、テストを実行せずに ext/server で書いた拡張機能として動く。
const fakeExtFlag = "-editor-fake-ext"

// 拡張機能の動き方。
const (
	// fakeMain は、テキストオブジェクトとコマンドを持つ拡張機能（ID は "fake"）である。
	fakeMain = "main"
	// fakeFileType は、ファイルの種類 "fakeft" の契機だけで起動する拡張機能（ID は "ftx"）である。
	fakeFileType = "ft"
	// fakeSlowInit は、initialize の応答を slowInitDelay だけ遅らせる拡張機能（ID は "slow"）である。
	fakeSlowInit = "slowinit"
	// fakeProvider は、本体の操作の提供者（provides）である拡張機能である（provider_test.go）。
	fakeProvider = "provider"
	// fakeCompletion は、インサートモードの補完の提供者（provides の completion）である拡張機能である（insertcomplete_test.go）。
	fakeCompletion = "completion"
	// fakeChatty は、バッファを開くたびに message/show を続けて送る拡張機能である（gopls の進み具合の知らせの代役。messages_test.go）。
	fakeChatty = "chatty"
	// fakeWindow は、window/change を受けて、窓の上端にバッファの最初の行の帯を置く拡張機能である（window_test.go）。
	fakeWindow = "window"
	// fakeSlowWindow は、fakeWindow と同じだが、知らせのたびに slowWindowDelay だけループを止める拡張機能である（window_test.go）。
	fakeSlowWindow = "slowwindow"
	// fakeOldProvider は、0.44.0 までの ext/server で作った breakpoint.toggle の提供者の代役である（breakpoint_test.go）。
	fakeOldProvider = "oldprovider"
	// fakeRawDebug は、ext/server を使わずに debug/start を送る拡張機能の代役である（debugstart_test.go）。
	fakeRawDebug = "rawdebug"
	// fakeOldFormatter は、0.52.0 の ext/server で作った、保存の前に整形する拡張機能の代役である（saveskip_test.go）。
	fakeOldFormatter = "oldformatter"
	// fakeOldPicker は、view/selectSync を知らない拡張機能の動き方の名前の始まりである。後に、名乗る API のバージョンを続ける（oldpicker_test.go）。
	fakeOldPicker = "oldpicker-"
	// fakeHelpFinder は、finder.help だけを持つ拡張機能の動き方の名前の始まりである。後に、一覧の開き方を続ける（helpwait_test.go）。
	fakeHelpFinder = "helpfinder-"
	// fakeSteps は、引数の操作（窓を閉じる、ファイルを開くなど）を順に行ってから応答する拡張機能である（replayclose_test.go）。
	fakeSteps = "steps"
	// fakeSaveEdit は、buffer/willSave を受けている間に buffer/edit を送る拡張機能の動き方の名前の始まりである。後に、送り方を続ける（savewait_test.go）。
	fakeSaveEdit = "saveedit-"
)

const (
	slowWindowDelay = 400 * time.Millisecond
	slowDelay       = 300 * time.Millisecond
	slowInitDelay   = 1500 * time.Millisecond
)

func TestMain(m *testing.M) {
	for i, a := range os.Args {
		if a == fakeExtFlag && i+1 < len(os.Args) {
			var results fakeResults
			if i+2 < len(os.Args) {
				results = fakeResults(os.Args[i+2])
			}
			os.Exit(runFakeExt(os.Args[i+1], results))
		}
	}
	// -race で作った実行ファイルは、終わるときに、残りの goroutine の競合の報告を待って既定で 1 秒眠る（GORACE の atexit_sleep_ms）。
	// テスト用の拡張機能もこの実行ファイルなので、拡張機能を起動するテストの後始末が 1 秒ずつ延びていた（#790）。
	// 拡張機能の側の競合の報告（標準エラー出力）を確かめるテストは無いので、子のプロセスでは眠らせない。
	// このプロセスの値は起動のときに決まっていて、変わらない（エディタの側の競合は、今までどおり見つける）。
	if !strings.Contains(os.Getenv("GORACE"), "atexit_sleep_ms") {
		if err := os.Setenv("GORACE", strings.TrimSpace(os.Getenv("GORACE")+" atexit_sleep_ms=0")); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	}
	go pauses.watch()
	os.Exit(testenv.Run(m))
}

// lineRange は、カーソルの行の全体の範囲を返す。
func lineRange(b *server.Buffer, line int) ext.Range {
	return ext.Range{Start: ext.Position{Line: line}, End: ext.Position{Line: line, Byte: len(b.Line(line))}}
}

// fakeWrite は、path を editor/open（focus が false）で開き、全文を content に置き換えて、buffer/save で書き出させる。
// skipHooks が真なら ACP の拡張機能の openAsBuffer と、偽なら MCP の open_file、edit、save_buffer と同じ手順である（fake.write）。
func fakeWrite(ctx context.Context, s *server.Server, path, content string, skipHooks bool) error {
	res, err := s.OpenEditor(ctx, ext.EditorOpenParams{Path: path, Focus: false})
	if err != nil {
		return fmt.Errorf("editor/open: %w", err)
	}
	b, err := s.WaitBuffer(ctx, res.Buffer, res.Version)
	if err != nil {
		return fmt.Errorf("wait: %w", err)
	}
	last := b.LineCount() - 1
	er, err := s.Edit(ctx, ext.BufferEditParams{Buffer: res.Buffer, Transaction: ext.Transaction{
		BaseVersion: b.Version(),
		Edits:       []ext.Edit{{Range: ext.Range{End: ext.Position{Line: last, Byte: len(b.Line(last))}}, Text: strings.TrimSuffix(content, "\n")}},
	}})
	if err != nil || !er.Applied {
		return fmt.Errorf("buffer/edit: applied=%v %w", er.Applied, err)
	}
	v := er.Version
	sr, err := s.SaveBuffer(ctx, ext.BufferSaveParams{Buffer: res.Buffer, Version: &v, SkipHooks: skipHooks})
	if err != nil || !sr.Saved {
		return fmt.Errorf("buffer/save: saved=%v %w", sr.Saved, err)
	}
	return nil
}

// fakeResults は、拡張機能 fake が、本体への問い合わせの結果（問いの答え、開いたファイルなど）をテストへ渡す、テスト専用の受け口である。
// 値はディレクトリのパスで、結果は名前ごとのファイルに、受け取った順に書き足す。fakeSpecs が、テストごとの一時ディレクトリを引数で渡す。
// 本体への通知で渡さないのは、メッセージの行や部品の中身が変わり、テストが確かめている画面に混ざるためである。
type fakeResults string

// path は、名前 name の結果のファイルのパスを返す。
func (r fakeResults) path(name string) string { return filepath.Join(string(r), "result-"+name) }

// add は、名前 name の結果の末尾に text を書き足す。1 回の書き込みで足すので、複数の goroutine から呼んでも行は混ざらない。
func (r fakeResults) add(name, text string) {
	f, err := os.OpenFile(r.path(name), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600) //nolint:gosec // 書く先は、テストが渡した一時ディレクトリの中である
	if err == nil {
		_, err = f.WriteString(text)
		err = errors.Join(err, f.Close())
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "fake result:", err)
	}
}

// fakeResults は、h のエディタの拡張機能 fake が結果を書く受け口を返す。
func (h *harness) fakeResults() fakeResults {
	for _, s := range h.e.cfg.Extensions {
		if s.Manifest.ID == "fake" && len(s.Manifest.Args) > 2 {
			return fakeResults(s.Manifest.Args[2])
		}
	}
	h.t.Error("拡張機能 fake の結果の受け口が無い")
	return ""
}

// outputOf は、拡張機能 fake が名前 name の結果に書き足した中身を返す。まだ無ければ空である。
func (h *harness) outputOf(name string) string {
	b, err := os.ReadFile(h.fakeResults().path(name))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		h.t.Error(err)
	}
	return string(b)
}

// runFakeExt は、動き方 mode の拡張機能として動く。results は、fakeMain が結果を書く受け口である。
func runFakeExt(mode string, results fakeResults) int {
	if mode == fakeOldProvider {
		return runOldProvider()
	}
	if mode == fakeRawDebug {
		return runRawDebug()
	}
	if mode == fakeOldFormatter {
		return runOldFormatter()
	}
	if version, ok := strings.CutPrefix(mode, fakeOldPicker); ok {
		return runOldPicker(version)
	}
	if how, ok := strings.CutPrefix(mode, fakeHelpFinder); ok {
		return runHelpFinder(how)
	}
	if plan, ok := strings.CutPrefix(mode, fakeSaveEdit); ok {
		return runSaveEdit(plan, results)
	}
	if mode == fakeSteps {
		return runFakeSteps()
	}
	s := server.New()
	if hold := os.Getenv(fakeHoldStopEnv); hold != "" {
		// shutdown を受け取っても、テストがファイル hold を消すまで終わらない（extrestart_test.go の gatedExt）。
		s.OnShutdown(func(context.Context, *server.ShutdownEvent) {
			for deadline := time.Now().Add(30 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
				if _, err := os.Stat(hold); err != nil { //nolint:gosec // G703: テストが渡した一時ディレクトリの中のパスである
					return
				}
			}
		})
	}
	// hostCtx は、ハンドラーから起こした goroutine が本体へリクエストを送るときの ctx である。
	// ハンドラーの ctx で送ると ErrEditInHandler になる（ext/server の Edit の doc）。
	hostCtx := context.Background()
	var mu sync.Mutex
	opened := map[ext.BufferID]bool{}
	var bufLog, saveLog []string
	switch mode {
	case fakeMain:
		s.TextObject("fake.line", func(_ context.Context, b *server.Buffer, p *ext.TextObjectResolveParams) (ext.TextObjectResolveResult, error) {
			return ext.TextObjectResolveResult{OK: true, Range: lineRange(b, p.Cursor.Line)}, nil
		})
		s.TextObjectAsync("fake.slow", func(_ context.Context, b *server.Buffer, p *ext.TextObjectResolveParams, reply func(ext.TextObjectResolveResult, error)) {
			r := ext.TextObjectResolveResult{OK: true, Version: p.Version, Range: lineRange(b, p.Cursor.Line)}
			go func() {
				time.Sleep(slowDelay)
				reply(r, nil)
			}()
		})
		s.TextObjectAsync("fake.hang", func(ctx context.Context, _ *server.Buffer, _ *ext.TextObjectResolveParams, reply func(ext.TextObjectResolveResult, error)) {
			go func() {
				<-ctx.Done()
				reply(ext.TextObjectResolveResult{}, ctx.Err())
			}()
		})
		s.Command("fake.upper", func(_ context.Context, b *server.Buffer, p *ext.CommandExecuteParams) (ext.CommandExecuteResult, error) {
			l := p.Cursor.Line
			tx := ext.Transaction{Edits: []ext.Edit{{Range: lineRange(b, l), Text: strings.ToUpper(b.Line(l))}}}
			return ext.CommandExecuteResult{OK: true, Transaction: &tx}, nil
		})
		// 書き足すテキストと入力の行の組の補完（fakePopup の complete と cswitcher。FR-297）は fakeComplete が答える。
		s.ConsoleCompleteAsync(func(ctx context.Context, p *ext.ConsoleCompleteParams, reply func(ext.ConsoleCompleteResult, error)) {
			fakeComplete(ctx, s, p, reply)
		})
		// fake.popup は、引数（list、tree、input、text）の部品のポップアップを popup/open で開く（#236）。
		// 利用者の操作の知らせは message/show で出し、select の項目が close なら view/close で、update なら view/update で応える。
		s.Command("fake.popup", func(_ context.Context, _ *server.Buffer, p *ext.CommandExecuteParams) (ext.CommandExecuteResult, error) {
			var a struct{ Text string }
			_ = json.Unmarshal(p.Args, &a)
			go func() {
				r, err := s.OpenPopup(hostCtx, fakePopup(a.Text))
				_ = s.ShowMessage(ext.MessageInfo, fmt.Sprintf("opened %d err=%v", r.View, err))
			}()
			return ext.CommandExecuteResult{OK: true}, nil
		})
		// fake.syncfinder は、fakePopup の finder を開く。再生中（sync）は、標準のファインダーと同じく、開いてから応答する（#676）。
		// 引数が pane なら、pane/open の中央のポップアップ（選んだら本体が閉じる closeOnSelect）に開く。tree なら、fakePopup の tree を開く。
		s.CommandAsync("fake.syncfinder", func(_ context.Context, _ *server.Buffer, p *ext.CommandExecuteParams, reply func(ext.CommandExecuteResult, error)) {
			var a struct{ Text string }
			_ = json.Unmarshal(p.Args, &a)
			sync := p.Sync
			if !sync {
				reply(ext.CommandExecuteResult{OK: true}, nil)
			}
			go func() {
				switch a.Text {
				case "tree":
					_, _ = s.OpenPopup(hostCtx, fakePopup("tree"))
				case "pane":
					_, _ = s.OpenPane(hostCtx, ext.PaneOpenParams{
						Component: fakePopup("finder").Component, Placement: ext.PaneCenter, CloseOnSelect: true, Direction: ext.PaneDown, Size: 30,
					})
				case "loading", "loadingitems":
					// 開いた直後の入力（番号 0）に、候補を足している途中の一覧（loading は空、loadingitems は apple だけ）を送ってから
					// 応答し、少し後に足し終えた一覧（cherry だけ）を送る。
					p := fakePopup("finder")
					p.Component.Items = nil
					r, err := s.OpenPopup(hostCtx, p)
					if err == nil {
						var partial []ext.ViewItem
						if a.Text == "loadingitems" {
							partial = []ext.ViewItem{{ID: "a", Label: "apple"}}
						}
						_ = s.UpdateView(ext.ViewUpdateParams{View: r.View, Loading: true, Component: ext.ViewComponent{Kind: ext.ViewFinder, Title: "finder 0", Items: partial}})
						go func() {
							time.Sleep(300 * time.Millisecond)
							_ = s.UpdateView(ext.ViewUpdateParams{View: r.View, Component: ext.ViewComponent{
								Kind: ext.ViewFinder, Title: "finder 1", Items: []ext.ViewItem{{ID: "c", Label: "cherry"}},
							}})
						}()
					}
				default:
					_, _ = s.OpenPopup(hostCtx, fakePopup("finder"))
				}
				if sync {
					reply(ext.CommandExecuteResult{OK: true}, nil)
				}
			}()
		})
		// fake.headdiff は、buffer/create で編集を禁止した "HEAD:x" のバッファ（中身は one と TWO の 2 行）を作り、
		// diff/start でカーソルのあるバッファ（A）と見比べさせる（#245。git 連携の拡張機能の代役）。
		// 引数が数なら、作らずにその番号のバッファを B にし、notab なら、作った 2 つのバッファを見比べさせる。
		// base なら、作ったバッファを A（左の側）に、カーソルのあるバッファを B にする（#437。git 連携の拡張機能の並び）。
		// 結果は message/show で "headdiff buf=<作った番号> split=<分割したか> err=<誤り>" と出す。
		// "update <番号> <テキスト>" なら buffer/update を、"dispose <番号>" なら buffer/dispose を送り、
		// "headdiff update version=<番号> err=<誤り>" か "headdiff dispose err=<誤り>" と出す。
		s.Command("fake.headdiff", func(_ context.Context, _ *server.Buffer, p *ext.CommandExecuteParams) (ext.CommandExecuteResult, error) {
			var a struct{ Text string }
			_ = json.Unmarshal(p.Args, &a)
			cur := p.Buffer
			plain := func(err error) error {
				var re *rpc.Error
				if errors.As(err, &re) {
					return errors.New(re.Message)
				}
				return err
			}
			// "retitle <番号> <名前> <ファイルの種類> <テキスト>" なら、名前とファイルの種類も付けた buffer/update を送る（#449）。
			// ファイルの種類の "-" は省く（nil）ことを表し、"''" は空の種類を表す。
			if f := strings.SplitN(a.Text, " ", 5); len(f) == 5 && f[0] == "retitle" {
				n, _ := strconv.ParseUint(f[1], 10, 64)
				params := ext.BufferUpdateParams{Buffer: ext.BufferID(n), Text: strings.ReplaceAll(f[4], `\n`, "\n"), Title: &f[2]}
				switch f[3] {
				case "-":
				case "''":
					params.FileType = new(string)
				default:
					params.FileType = &f[3]
				}
				go func() {
					r, err := s.UpdateBuffer(hostCtx, params)
					_ = s.ShowMessage(ext.MessageInfo, fmt.Sprintf("headdiff retitle version=%d err=%v", r.Version, plain(err)))
				}()
				return ext.CommandExecuteResult{OK: true}, nil
			}
			if f := strings.SplitN(a.Text, " ", 3); len(f) >= 2 && (f[0] == "update" || f[0] == "dispose") {
				n, _ := strconv.ParseUint(f[1], 10, 64)
				go func() {
					if f[0] == "dispose" {
						err := s.DisposeBuffer(hostCtx, ext.BufferID(n))
						_ = s.ShowMessage(ext.MessageInfo, fmt.Sprintf("headdiff dispose err=%v", plain(err)))
						return
					}
					text := ""
					if len(f) == 3 {
						text = strings.ReplaceAll(f[2], `\n`, "\n")
					}
					r, err := s.UpdateBuffer(hostCtx, ext.BufferUpdateParams{Buffer: ext.BufferID(n), Text: text})
					_ = s.ShowMessage(ext.MessageInfo, fmt.Sprintf("headdiff update version=%d err=%v", r.Version, plain(err)))
				}()
				return ext.CommandExecuteResult{OK: true}, nil
			}
			go func() {
				var created ext.BufferCreateResult
				var err error
				dp := ext.DiffStartParams{A: cur}
				// "wait" と "wait base" は、Wait を付けて送る（#447）。
				if rest, ok := strings.CutPrefix(a.Text, "wait"); ok {
					dp.Wait = true
					a.Text = strings.TrimSpace(rest)
				}
				if n, perr := strconv.ParseUint(a.Text, 10, 64); perr == nil {
					dp.B = ext.BufferID(n)
				} else {
					created, err = s.CreateBuffer(hostCtx, ext.BufferCreateParams{Title: "HEAD:x", Text: "one\nTWO"})
					dp.B = created.Buffer
					switch {
					case err == nil && a.Text == "notab":
						var other ext.BufferCreateResult
						other, err = s.CreateBuffer(hostCtx, ext.BufferCreateParams{Title: "other", Text: ""})
						dp.A = other.Buffer
					case a.Text == "base":
						dp.A, dp.B = dp.B, dp.A
					}
				}
				var r ext.DiffStartResult
				if err == nil {
					r, err = s.StartDiff(hostCtx, dp)
				}
				_ = s.ShowMessage(ext.MessageInfo, fmt.Sprintf("headdiff buf=%d split=%v err=%v", created.Buffer, r.Split, plain(err)))
			}()
			return ext.CommandExecuteResult{OK: true}, nil
		})
		// fake.pane は、引数（list、tree、input、text）の部品を pane/open でペインに開く（#244）。
		// 引数の前に "center " を付けると中央のポップアップに、"closing " を付けると分割したペインに、どちらも closeOnSelect を付けて開く（FR-147）。
		// "center " と "closing " の後に "focus " を書ける。
		// paneKnown は、Wait の fake.pane で覚えた部品の ID、paneWaiting は、応答を待っている Wait の fake.pane の数である。
		var paneKnown sync.Map
		var paneWaiting atomic.Int32
		// redraws は、popupKeys の zr（fake.redraw）で描き直した回数である。n 回目の描き直しの view/update の Seq を n にする（FR-412）。
		var redraws atomic.Uint64
		s.Command("fake.pane", func(_ context.Context, _ *server.Buffer, p *ext.CommandExecuteParams) (ext.CommandExecuteResult, error) {
			var a struct{ Text string }
			_ = json.Unmarshal(p.Args, &a)
			// 先頭に "wait " を付けると、分割が終わるまで応答を待たせる（ext.PaneOpenParams.Wait。#575）。
			// "wait thendiff " なら、応答の後に、fake.headdiff base と同じく "HEAD:x" を作って、Wait の diff/start で
			// カーソルのあるバッファと見比べさせる（mrreview-vi の木と版の並べ方の代役）。結果を "panediff split=<> err=<>" と出す。
			// さらに前に "at <バッファの ID> " を付けると、そのバッファをタブに持つ client のペインを割る（ext.PaneOpenParams.Anchor。#584）。
			var anchor ext.BufferID
			text := a.Text
			if rest, ok := strings.CutPrefix(text, "at "); ok {
				n, after, _ := strings.Cut(rest, " ")
				id, _ := strconv.ParseUint(n, 10, 64)
				anchor, text = ext.BufferID(id), after
			}
			// その後に "cells <数> " を付けると、新しいペインの部品の窓の桁数（行数）を頼む（ext.PaneOpenParams.Cells。#642）。
			var cells int
			if rest, ok := strings.CutPrefix(text, "cells "); ok {
				n, after, _ := strings.Cut(rest, " ")
				cells, _ = strconv.Atoi(n)
				text = after
			}
			kind, wait := strings.CutPrefix(text, "wait ")
			kind, thenDiff := strings.CutPrefix(kind, "thendiff ")
			kind, center := strings.CutPrefix(kind, "center ")
			kind, closing := strings.CutPrefix(kind, "closing ")
			// "focus " を付けると、新しいペインへフォーカスを移して開く（ext.PaneOpenParams.Focus。#329）。
			kind, focus := strings.CutPrefix(kind, "focus ")
			// "left " を付けると、元のペインの左に開く（ext.PaneLeft。#569）。付けなければ下に開く。
			kind, left := strings.CutPrefix(kind, "left ")
			params := ext.PaneOpenParams{Component: fakePopup(kind).Component, Direction: ext.PaneDown, Size: 30, CloseOnSelect: center || closing, Focus: focus, Wait: wait, Anchor: anchor, Cells: cells}
			if left {
				params.Direction = ext.PaneLeft
			}
			if center {
				params.Placement = ext.PaneCenter
			}
			cur := p.Buffer
			go func() {
				var r ext.PaneOpenResult
				var err error
				if wait {
					// Wait なら、mrreview-vi と同じく応答の ID を覚え、OnView で照らす（PR #576 の再レビューの必須 1）。
					// ID は OpenPaneThen の opened で覚える。覚える前の知らせは、OnView が " unknown" を付けて出す。
					paneWaiting.Add(1)
					r, err = s.OpenPaneThen(hostCtx, params, func(v ext.ViewID) { paneKnown.Store(v, true) })
					paneWaiting.Add(-1)
				} else {
					r, err = s.OpenPane(hostCtx, params)
				}
				msg := fmt.Sprintf("pane %d err=%v", r.View, err)
				if wait {
					// Wait なら、応答の時点の出す場所も出す（ext.PaneOpenResult.Placement。#575）。
					msg += fmt.Sprintf(" placement=%s", r.Placement)
				}
				_ = s.ShowMessage(ext.MessageInfo, msg)
				if !thenDiff || err != nil {
					return
				}
				created, err := s.CreateBuffer(hostCtx, ext.BufferCreateParams{Title: "HEAD:x", Text: "one\nTWO"})
				var d ext.DiffStartResult
				if err == nil {
					d, err = s.StartDiff(hostCtx, ext.DiffStartParams{A: created.Buffer, B: cur, Wait: true})
				}
				_ = s.ShowMessage(ext.MessageInfo, fmt.Sprintf("panediff split=%v err=%v", d.Split, err))
			}()
			return ext.CommandExecuteResult{OK: true}, nil
		})
		// fake.resize は、引数の空白で区切った要素を pane/resize の panes にして送る（#736）。要素は "v<部品の ID>" か "b<バッファの ID>" で、
		// 後に ":c<桁数>" か ":p<百分率>" を付けられる。結果を "resize cells=<桁数の列> code=<誤りのコード> err=<誤り>" と出す
		// （code は誤りの応答の code で、誤りでなければ 0）。
		s.Command("fake.resize", func(_ context.Context, _ *server.Buffer, p *ext.CommandExecuteParams) (ext.CommandExecuteResult, error) {
			var a struct{ Text string }
			_ = json.Unmarshal(p.Args, &a)
			var params ext.PaneResizeParams
			for f := range strings.FieldsSeq(a.Text) {
				var ps ext.PaneSize
				head, size, _ := strings.Cut(f, ":")
				n, _ := strconv.ParseUint(head[1:], 10, 64)
				if head[0] == 'v' {
					ps.View = ext.ViewID(n)
				} else {
					ps.Buffer = ext.BufferID(n)
				}
				if v, ok := strings.CutPrefix(size, "c"); ok {
					ps.Cells, _ = strconv.Atoi(v)
				} else if v, ok := strings.CutPrefix(size, "p"); ok {
					ps.Percent, _ = strconv.Atoi(v)
				}
				params.Panes = append(params.Panes, ps)
			}
			go func() {
				r, err := s.ResizePanes(hostCtx, params)
				var code int64
				var re *rpc.Error
				if errors.As(err, &re) {
					code = re.Code
				}
				_ = s.ShowMessage(ext.MessageInfo, fmt.Sprintf("resize cells=%v code=%d err=%v", r.Cells, code, err))
			}()
			return ext.CommandExecuteResult{OK: true}, nil
		})
		// fake.exec は、引数の JSON（ext.EditorExecuteParams と、テストが送らせるまで待つかの "hold"、すぐ送るかの "now"、
		// 2 回送るかの "twice"）を覚え、次の view/select の後に、その選択の番号で editor/execute を送る（selection を書けばその番号で送る）。
		// hold なら、テストが fakeReleasePath(本体のプロセス ID, "exec") のファイルを作るまで送らない。時間で遅らせると、
		// 負荷でテストが打つキーと送る順が入れ替わるためである（#313）。
		// now なら、選択を待たずにすぐ送る。成功したら "exec ok" と出す（PR #249 の再レビューと 3 回目の確認の検証）。
		type fakeExec struct {
			ext.EditorExecuteParams
			Hold  bool `json:"hold"`
			Now   bool `json:"now"`
			Twice bool `json:"twice"`
		}
		var armed atomic.Pointer[fakeExec]
		sendExec := func(x fakeExec, selection uint64) {
			if x.Selection == 0 {
				x.Selection = selection
			}
			if x.Hold && !fakeWaitRelease(hostCtx, fakeReleasePath(os.Getppid(), "exec")) {
				_ = s.ShowMessage(ext.MessageError, "exec: not released")
				return
			}
			n := 1
			if x.Twice {
				n = 2
			}
			for range n {
				if err := s.Execute(hostCtx, x.EditorExecuteParams); err != nil {
					// 本体が出した理由を上書きしないように、断られたら出さない。
					fmt.Fprintf(os.Stderr, "exec err=%v\n", err)
					return
				}
				_ = s.ShowMessage(ext.MessageInfo, "exec ok")
			}
		}
		s.Command("fake.exec", func(_ context.Context, _ *server.Buffer, p *ext.CommandExecuteParams) (ext.CommandExecuteResult, error) {
			var a struct{ Text string }
			_ = json.Unmarshal(p.Args, &a)
			var x fakeExec
			_ = json.Unmarshal([]byte(a.Text), &x)
			if x.Now {
				go sendExec(x, 0)
			} else {
				armed.Store(&x)
			}
			return ext.CommandExecuteResult{OK: true}, nil
		})
		// fake.setreg は、引数 "<名前> <c か l> <テキスト>" で register/set を送る（FR-315）。名前の - は省くことを表す。
		// テキストは Go の引用符付きの文字列（"値\n"）か、big:<N>（N バイトの x）である。誤りなら "setreg err=<誤り>" を出す。
		s.Command("fake.setreg", func(_ context.Context, _ *server.Buffer, p *ext.CommandExecuteParams) (ext.CommandExecuteResult, error) {
			var a struct{ Text string }
			_ = json.Unmarshal(p.Args, &a)
			name, rest, _ := strings.Cut(a.Text, " ")
			kind, text, _ := strings.Cut(rest, " ")
			if name == "-" {
				name = ""
			}
			if n, ok := strings.CutPrefix(text, "big:"); ok {
				size, _ := strconv.Atoi(n)
				text = strings.Repeat("x", size)
			} else if u, err := strconv.Unquote(text); err == nil {
				text = u
			}
			go func() {
				if err := s.SetRegister(hostCtx, ext.RegisterSetParams{Register: name, Text: text, Linewise: kind == "l"}); err != nil {
					_ = s.ShowMessage(ext.MessageInfo, "setreg err="+err.Error())
				}
			}()
			return ext.CommandExecuteResult{OK: true}, nil
		})
		// fake.bp は、引数の JSON（ext.BreakpointEditParams）で breakpoint/edit を送り、"bp ok=<OK> reason=<Reason> err=<誤り>" を出す（FR-443）。
		// NotFound があれば、reason の後に " notFound=<JSON>" を挟む。
		s.Command("fake.bp", func(_ context.Context, _ *server.Buffer, p *ext.CommandExecuteParams) (ext.CommandExecuteResult, error) {
			var a struct{ Text string }
			_ = json.Unmarshal(p.Args, &a)
			var bp ext.BreakpointEditParams
			if err := json.Unmarshal([]byte(a.Text), &bp); err != nil {
				return ext.CommandExecuteResult{}, err
			}
			go func() {
				r, err := s.EditBreakpoints(hostCtx, bp)
				nf := ""
				if len(r.NotFound) > 0 {
					b, _ := json.Marshal(r.NotFound)
					nf = " notFound=" + string(b)
				}
				_ = s.ShowMessage(ext.MessageInfo, fmt.Sprintf("bp ok=%v reason=%s%s err=%v", r.OK, r.Reason, nf, err))
			}()
			return ext.CommandExecuteResult{OK: true}, nil
		})
		// fake.debug は、引数の JSON（ext.DebugStartParams）で debug/start を送り、"debug ok=<OK> reason=<Reason> err=<誤り>" を出す（FR-532）。
		s.Command("fake.debug", func(_ context.Context, _ *server.Buffer, p *ext.CommandExecuteParams) (ext.CommandExecuteResult, error) {
			var a struct{ Text string }
			_ = json.Unmarshal(p.Args, &a)
			var dp ext.DebugStartParams
			if err := json.Unmarshal([]byte(a.Text), &dp); err != nil {
				return ext.CommandExecuteResult{}, err
			}
			go func() {
				r, err := s.StartDebug(hostCtx, dp)
				_ = s.ShowMessage(ext.MessageInfo, fmt.Sprintf("debug ok=%v reason=%s err=%v", r.OK, r.Reason, err))
			}()
			return ext.CommandExecuteResult{OK: true}, nil
		})
		// fake.list は、引数の一覧（tabs、commands、keys、registers、jumps）を editor/list で問い合わせ、結果の JSON を出す（FR-107）。
		s.Command("fake.list", func(_ context.Context, _ *server.Buffer, p *ext.CommandExecuteParams) (ext.CommandExecuteResult, error) {
			var a struct{ Text string }
			_ = json.Unmarshal(p.Args, &a)
			go func() {
				r, err := s.ListEditor(hostCtx, ext.EditorListKind(a.Text))
				b, _ := json.Marshal(r)
				_ = s.ShowMessage(ext.MessageInfo, fmt.Sprintf("list %s err=%v", b, err))
			}()
			return ext.CommandExecuteResult{OK: true}, nil
		})
		s.OnView(func(_ context.Context, e *server.ViewEvent) {
			if strings.HasPrefix(e.Item, "quiet") {
				// fakePopup の quiet の項目では、何も知らせず、何もしない（知らせの順をテストが決めるため。popupnotice_test.go）。
				return
			}
			// 再生中のファインダーの選択（view/selectSync。#676）。cherry（c）を入力 f:ch で選んだら応答しない（再生の期限で止まる）。
			// 入力 f:cherr で選んだら、応答せずに拡張機能のプロセスを終わらせる。banana（b）を選んだら、fakeOpenedPath のファイルを
			// editor/open で開き終えてから応答する。
			// 入力が f:die になったら（<CR> が送る input/change）、一覧を返さずに終わらせる（答えた一覧を待つ間に終わる）。
			// 入力 f:hold には一覧を返さない。入力 f:prog には、候補を足している途中（Loading）の空の一覧を送り、少し後に
			// 足し終えた cherry の一覧を送る（rg の検索の代役）。
			switch {
			case e.Kind == server.ViewSelected && e.Sync && e.Item == "c" && e.Input == "f:ch":
				_ = e.Defer()
			case e.Kind == server.ViewSelected && e.Sync && e.Item == "c" && e.Input == "f:cherr":
				os.Exit(3)
			case e.Kind == server.ViewSelected && e.Sync && e.Item == "b":
				reply := e.Defer()
				go func() {
					_, err := s.OpenEditor(hostCtx, ext.EditorOpenParams{Path: fakeOpenedPath(os.Getppid()), Focus: true})
					_ = s.ShowMessage(ext.MessageInfo, fmt.Sprintf("synced b err=%v", err))
					_ = reply(ext.ViewKeyResult{})
				}()
			case e.Kind == server.ViewInputChanged && e.Item == "f:die":
				os.Exit(3)
			case e.Kind == server.ViewInputChanged && e.Item == "f:hold":
				return
			case e.Kind == server.ViewInputChanged && e.Item == "f:prog":
				// 途中の一覧には apple を入れ、足し終えた一覧には入れない（途中の一覧で選ばないことを確かめる）。
				view, seq := e.View, e.Seq
				_ = s.UpdateView(ext.ViewUpdateParams{View: view, Seq: seq, Loading: true, Component: ext.ViewComponent{
					Kind: ext.ViewFinder, Title: "finder 1", Items: []ext.ViewItem{{ID: "a", Label: "apple"}},
				}})
				go func() {
					time.Sleep(300 * time.Millisecond)
					_ = s.UpdateView(ext.ViewUpdateParams{View: view, Seq: seq, Component: ext.ViewComponent{
						Kind: ext.ViewFinder, Title: "finder 1", Items: []ext.ViewItem{{ID: "c", Label: "cherry"}},
					}})
				}()
				return
			}
			msg := fmt.Sprintf("view %d kind=%d item=%s key=%s", e.View, e.Kind, e.Item, e.Key)
			if _, ok := paneKnown.Load(e.View); !ok && paneWaiting.Load() > 0 {
				// Wait の pane/open の応答の ID を覚える前に届いた知らせ（#575）。
				msg += " unknown"
			}
			if e.Kind == server.ViewExpanded {
				msg += fmt.Sprintf(" expanded=%v", e.Expanded)
			}
			if e.Seq != 0 || e.Input != "" {
				msg += fmt.Sprintf(" seq=%d input=%s", e.Seq, e.Input)
			}
			if e.Child != "" {
				msg += " child=" + e.Child
			}
			if e.Register != "" {
				msg += " register=" + e.Register
			}
			if e.Cursor != nil {
				// テキストの部品の中のキーのカーソルの位置（FR-412）。view/keySync で届いたら sync を付ける。
				msg += fmt.Sprintf(" cursor=%d:%d", e.Cursor.Line, e.Cursor.Byte)
				if e.Sync {
					msg += " sync"
				}
			}
			_ = s.ShowMessage(ext.MessageInfo, msg)
			if e.Kind == server.ViewClosed {
				// 閉じた知らせを受けた時点で開いているバッファ（buffer/open と buffer/close の届いた分で数える）を、結果 viewclosed に書き足す。
				mu.Lock()
				ids := slices.Sorted(maps.Keys(opened))
				mu.Unlock()
				results.add("viewclosed", fmt.Sprintf("view %d open=%v\n", e.View, ids))
			}
			if e.Kind == server.ViewKey && e.Key == "fake.yank" {
				// ポップアップの中の zy は、カーソルの項目を、キーの前に付けたレジスターへ入れる（DAP のウォッチ式の c の形。FR-315）。
				// 再生中（Sync）は、少し待ってから応答で返す（評価の往復の代わり）。ほかは SetRegisterAsync で、打った順に積む。
				// 項目が lazy（fakePopup の tree）なら、再生中は、テストが fakeReleasePath のファイルを作るまで応答しない。
				p := ext.RegisterSetParams{Register: e.Register, Text: "yank:" + e.Item, Origin: e.Origin}
				if reply, item := e.Defer(), e.Item; reply != nil {
					go func() {
						if item == "lazy" {
							_ = fakeWaitRelease(hostCtx, fakeReleasePath(os.Getppid(), item))
						}
						time.Sleep(20 * time.Millisecond)
						_ = reply(ext.ViewKeyResult{Register: &p})
					}()
				} else if e.Item == "update" {
					// update の項目は、300 ms 後に送る（その間にほかの client がこの拡張機能へ問い合わせても、打った client へ送ることの確かめ）。
					time.AfterFunc(300*time.Millisecond, func() { _ = s.SetRegisterAsync(p, nil) })
				} else if err := s.SetRegisterAsync(p, func(err error) {
					if err != nil {
						_ = s.ShowMessage(ext.MessageInfo, "setreg err="+err.Error())
					}
				}); err != nil {
					_ = s.ShowMessage(ext.MessageInfo, "setreg err="+err.Error())
				}
			}
			if e.Kind == server.ViewKey && e.Key == "fake.noreply" {
				// 再生中の zn は、応答しない（本体は再生の期限で止める。FR-19）。
				_ = e.Defer()
			}
			if e.Child != "" && fakeSwitcherEvent(s, e) {
				return
			}
			if e.Kind == server.ViewKey && e.Key == "fake.redraw" {
				// テキストの部品を描き直す（archview-vi がタブを替えるたびに図を描き直す形。FR-412）。n 回目は fakeRedrawText(n) を Seq n で送る。
				// 送るのは、テストが fakeReleasePath(本体のプロセス ID, "redraw<n>") のファイルを作ってからである（描き直しの前に打ったキーを確かめるため）。
				n, view := redraws.Add(1), e.View
				go func() {
					if !fakeWaitRelease(hostCtx, fakeReleasePath(os.Getppid(), fmt.Sprint("redraw", n))) {
						_ = s.ShowMessage(ext.MessageError, "redraw: not released")
						return
					}
					_ = s.UpdateView(ext.ViewUpdateParams{View: view, Seq: n, Component: ext.ViewComponent{Kind: ext.ViewText, Text: fakeRedrawText(n)}})
				}()
			}
			if e.Kind == server.ViewKey && e.Key == "fake.leave" {
				// popupKeys の zl は、fakeOpenedPath のファイルを、LeavePane を付けた editor/open で開く（archview-vi の <CR> の形。FR-413）。
				// 開いたら "picked leave <項目>" を出す。再生中（Sync。view/keySync）は、" sync" を足して出し、開いてから応答する。
				// 項目が slow か late なら、fake.pane files の項目と同じく、テストが fakeReleasePath のファイルを作るまで開かない。
				reply, item := e.Defer(), e.Item
				go func() {
					if (item == "slow" || item == "late") && !fakeWaitRelease(hostCtx, fakeReleasePath(os.Getppid(), item)) {
						_ = s.ShowMessage(ext.MessageError, "leave: not released: "+item)
						return
					}
					if _, err := s.OpenEditor(hostCtx, ext.EditorOpenParams{Path: fakeOpenedPath(os.Getppid()), Focus: true, LeavePane: true}); err != nil {
						_ = s.ShowMessage(ext.MessageError, "leave: "+err.Error())
						return
					}
					if reply == nil {
						_ = s.ShowMessage(ext.MessageInfo, "picked leave "+item)
						return
					}
					_ = s.ShowMessage(ext.MessageInfo, "picked leave "+item+" sync")
					_ = reply(ext.ViewKeyResult{})
				}()
			}
			if e.Kind == server.ViewKey && e.Key == "fake.peek" {
				// popupKeys の zp は、fakeOpenedPath のファイルの 1 行目を、Peek と Focus と LeavePane を付けた editor/open で
				// 「ポップアップで見る」（FR-110、FR-413）。応答を受けたら "picked peek err=<誤り>" を出す。
				go func() {
					_, err := s.OpenEditor(hostCtx, ext.EditorOpenParams{
						Path: fakeOpenedPath(os.Getppid()), Position: &ext.Position{}, Peek: true, Focus: true, LeavePane: true,
					})
					_ = s.ShowMessage(ext.MessageInfo, fmt.Sprintf("picked peek err=%v", err))
				}()
			}
			if e.Kind == server.ViewKey && e.Key == "fake.watch" {
				// ペインの中のキーから input/ask を送る（DAP のウォッチ式の追加。PR #411 の裁定要 1）。
				go func() {
					r, err := s.AskInput(hostCtx, ext.InputAskParams{Title: "ウォッチ式: "})
					results.add("input", fmt.Sprintf("value=%q cancelled=%v err=%v\n", r.Value, r.Cancelled, err))
				}()
			}
			switch {
			case e.Kind == server.ViewSelected && strings.HasPrefix(e.Item, "debug "):
				// fake.pane debug の項目。fake.debug と同じ形で結果を出す（FR-532）。
				conf := strings.TrimPrefix(e.Item, "debug ")
				go func() {
					r, err := s.StartDebug(hostCtx, ext.DebugStartParams{FileType: "go", Configuration: json.RawMessage(conf)})
					_ = s.ShowMessage(ext.MessageInfo, fmt.Sprintf("debug ok=%v reason=%s err=%v", r.OK, r.Reason, err))
				}()
			case e.Kind == server.ViewSelected && strings.HasPrefix(e.Item, "say "):
				// 書き足すテキストと入力の行の組（fakePopup の console）の入力を、出力へ書き足して返す（FR-274）。
				_ = s.AppendView(ext.ViewAppendParams{View: e.View, Text: strings.TrimPrefix(e.Item, "say ") + "\n"})
			case e.Kind == server.ViewSelected && strings.HasPrefix(e.Item, "flood "):
				// 指定の行数を、1 行ずつの view/append で書き足す。書き終えたら "flooded" と出す。
				n, _ := strconv.Atoi(strings.TrimPrefix(e.Item, "flood "))
				view := e.View
				go func() {
					for i := range n {
						_ = s.AppendView(ext.ViewAppendParams{View: view, Text: fmt.Sprintf("line %d\n", i)})
					}
					_ = s.ShowMessage(ext.MessageInfo, "flooded")
				}()
			case e.Kind == server.ViewInputChanged && strings.HasPrefix(e.Item, "f:"):
				// ファインダー（入力が f: で始まる）は、候補のうち入力の残りを含むものを、同じ seq で返す（FR-106）。
				q := strings.TrimPrefix(e.Item, "f:")
				var items []ext.ViewItem
				for _, it := range fakePopup("finder").Component.Items {
					if i := strings.Index(it.Label, q); i >= 0 {
						it.Highlights = []ext.ViewSpan{{Start: i, End: i + len(q), Style: "finder.match"}}
						items = append(items, it)
					}
				}
				_ = s.UpdateView(ext.ViewUpdateParams{View: e.View, Seq: e.Seq, Component: ext.ViewComponent{
					Kind: ext.ViewFinder, Title: fmt.Sprintf("finder %d", len(items)), Items: items,
				}})
			case e.Kind == server.ViewSelected && e.Item == "top":
				// 拡張機能から開閉を指定し直す（dir を閉じ、lazy を開いたまま子を付ける）。
				c := fakePopup("tree").Component
				closed := false
				c.Items[0].Expanded = &closed
				c.Items[1].Children = []ext.ViewItem{{ID: "lazy/x", Label: "lazy/x"}}
				_ = s.UpdateView(ext.ViewUpdateParams{View: e.View, Component: c})
			case e.Kind == server.ViewExpanded && e.Item == "lazy" && e.Expanded:
				// 子を後から読む項目の子を足して送り直す。dir の Expanded は false のままで、本体は利用者が開いた状態を保つ。
				c := fakePopup("tree").Component
				c.Items[1].Children = []ext.ViewItem{{ID: "lazy/x", Label: "lazy/x"}}
				_ = s.UpdateView(ext.ViewUpdateParams{View: e.View, Component: c})
			case e.Kind == server.ViewSelected && e.Item == "ask":
				// 選んだ項目の後に input/ask で続けて聞き、答えを結果 seq に書き足す（fakePopup の asklist。#420）。
				go func() {
					r, err := s.AskInput(hostCtx, ext.InputAskParams{Title: "引数: "})
					results.add("seq", fmt.Sprintf("args value=%q cancelled=%v err=%v\n", r.Value, r.Cancelled, err))
				}()
			case e.Kind == server.ViewSelected && e.Item == "close":
				_ = s.CloseView(e.View)
			case e.Kind == server.ViewSelected && e.Item == "update":
				_ = s.UpdateView(ext.ViewUpdateParams{View: e.View, Component: ext.ViewComponent{
					Kind: ext.ViewList, Items: []ext.ViewItem{{ID: "new", Label: "updated"}},
				}})
			case (e.Kind == server.ViewSelected || (e.Kind == server.ViewKey && e.Key != "fake.leave" && e.Key != "fake.peek")) && (e.Item == "open" || e.Item == "slow" || e.Item == "late"):
				// ファイラと同じく、選んだファイルを editor/open で開く（#244 の PR #248 のレビューの必須）。フックの中では応答を待てない。
				// 開くのは fakeOpenedPath のファイルで、開いたら "picked <項目>" を出す。
				// slow と late は、テストが fakeReleasePath のファイルを作るまで開かない（PR #248 の再レビューの必須）。
				// テストは、その間に別の client でキーを打つ（slow）か、選んだ時刻をフォーカスを戻す上限より前にずらす（late）。
				// 時間で遅らせると、負荷でテストの操作と開く順が入れ替わるためである（#313）。
				// popupKeys のキー（view/key）でも同じく開く（view/key の後はフォーカスを戻さないことを確かめるため）。
				// 再生中の選択（view/selectSync）は、開いてから応答する（#697）。slow と late は、ファイルができるまで応答しない。
				var reply server.ViewKeyReply
				if e.Kind == server.ViewSelected {
					reply = e.Defer()
				}
				go func() {
					if reply != nil {
						defer func() { _ = reply(ext.ViewKeyResult{}) }()
					}
					if e.Item != "open" && !fakeWaitRelease(hostCtx, fakeReleasePath(os.Getppid(), e.Item)) {
						_ = s.ShowMessage(ext.MessageError, "open: not released: "+e.Item)
						return
					}
					if _, err := s.OpenEditor(hostCtx, ext.EditorOpenParams{Path: fakeOpenedPath(os.Getppid()), Focus: true}); err != nil {
						_ = s.ShowMessage(ext.MessageError, "open: "+err.Error())
						return
					}
					_ = s.ShowMessage(ext.MessageInfo, "picked "+e.Item)
				}()
			}
			// fake.exec で覚えた実行は、閉じる view/close を送った後に送る（ファインダーと同じ順）。
			if e.Kind == server.ViewSelected {
				if x := armed.Swap(nil); x != nil {
					go sendExec(*x, e.Selection)
				}
			}
		})
		s.Command("fake.jump", func(_ context.Context, b *server.Buffer, p *ext.CommandExecuteParams) (ext.CommandExecuteResult, error) {
			id := b.ID()
			to := ext.Position{Line: min(p.Cursor.Line+1, b.LineCount()-1)}
			tx := ext.Transaction{Edits: []ext.Edit{{Range: ext.Range{Start: p.Cursor, End: p.Cursor}, Text: "*"}}}
			return ext.CommandExecuteResult{OK: true, Transaction: &tx, Open: &ext.EditorOpenParams{Buffer: &id, Position: &to}}, nil
		})
		s.Command("fake.later", func(_ context.Context, b *server.Buffer, p *ext.CommandExecuteParams) (ext.CommandExecuteResult, error) {
			id, v, end := b.ID(), p.Version, ext.Position{Line: 0, Byte: len(b.Line(0))}
			go func() {
				_, _ = s.Edit(hostCtx, ext.BufferEditParams{Buffer: id, Transaction: ext.Transaction{
					BaseVersion: v, Edits: []ext.Edit{{Range: ext.Range{Start: end, End: end}, Text: "!"}},
				}})
			}()
			return ext.CommandExecuteResult{OK: true}, nil
		})
		// fake.empty、fake.lines、fake.endofline は、buffer/edit の noLines と endOfLine を試す。
		// fake.empty は全文を消して行の無いバッファにし、残りの 2 つは編集を持たずに状態だけを変える。
		lineState := func(id string, noLines, endOfLine *bool, erase bool) {
			s.Command(id, func(_ context.Context, b *server.Buffer, p *ext.CommandExecuteParams) (ext.CommandExecuteResult, error) {
				tx := ext.Transaction{BaseVersion: p.Version}
				if erase {
					last := b.LineCount() - 1
					tx.Edits = []ext.Edit{{Range: ext.Range{End: ext.Position{Line: last, Byte: len(b.Line(last))}}}}
				}
				go func() {
					r, err := s.Edit(hostCtx, ext.BufferEditParams{Buffer: b.ID(), Transaction: tx, NoLines: noLines, EndOfLine: endOfLine})
					_ = s.ShowMessage(ext.MessageInfo, fmt.Sprintf("%s applied=%v v%d err=%v", id, r.Applied, r.Version, err))
				}()
				return ext.CommandExecuteResult{OK: true}, nil
			})
		}
		yes, no := true, false
		lineState("fake.empty", &yes, nil, true)
		lineState("fake.lines", &no, nil, false)
		lineState("fake.endofline", nil, &yes, false)
		s.Command("fake.dump", func(_ context.Context, b *server.Buffer, _ *ext.CommandExecuteParams) (ext.CommandExecuteResult, error) {
			if b == nil {
				// 本体がバッファを送っていない（p.Withheld。基本設計 5.3）。
				return ext.CommandExecuteResult{OK: false}, nil
			}
			_ = s.ShowMessage(ext.MessageInfo, fmt.Sprintf("v%d:%q", b.Version(), b.Text()))
			return ext.CommandExecuteResult{OK: true}, nil
		})
		// fake.save は、カーソルのあるバッファを buffer/save（skipHooks）で保存させ、結果を表示する。
		// 引数は、空白で区切った次の指定と、最後に置くパスである。パスがあれば、その FIFO に書かれるまで待ってから保存させる。
		// -hooks は skipHooks を付けない。-quiet は結果を表示しない。-ask は、結果を表示する前に choice/ask で問う。
		s.Command("fake.save", func(_ context.Context, b *server.Buffer, p *ext.CommandExecuteParams) (ext.CommandExecuteResult, error) {
			var args struct{ Text string }
			if err := json.Unmarshal(p.Args, &args); len(p.Args) > 0 && err != nil {
				return ext.CommandExecuteResult{}, err
			}
			words := strings.Fields(args.Text)
			id := b.ID()
			go func() {
				if n := len(words); n > 0 && filepath.IsAbs(words[n-1]) {
					if _, err := os.ReadFile(words[n-1]); err != nil {
						_ = s.ShowMessage(ext.MessageError, err.Error())
						return
					}
				}
				r, err := s.SaveBuffer(hostCtx, ext.BufferSaveParams{Buffer: id, SkipHooks: !slices.Contains(words, "-hooks")})
				if slices.Contains(words, "-ask") {
					_, _ = s.AskChoice(hostCtx, ext.ChoiceAskParams{Title: "どれ?", Choices: []ext.Choice{{ID: "a", Label: "A"}, {ID: "b", Label: "B"}}})
				}
				if !slices.Contains(words, "-quiet") {
					_ = s.ShowMessage(ext.MessageInfo, fmt.Sprintf("saved=%v err=%v", r.Saved, err))
				}
			}()
			return ext.CommandExecuteResult{OK: true}, nil
		})
		// fake.write は、引数の空白で区切ったパスを順に、ACP の fs/write_text_file と同じ手順（editor/open（focus が false）、
		// buffer/edit、skipHooks の buffer/save）で "written <名前>" にし、終わったら結果 write に書く（FR-109）。
		// 引数の先頭が -hooks なら、MCP の save_buffer と同じく skipHooks を付けない。
		s.Command("fake.write", func(_ context.Context, _ *server.Buffer, p *ext.CommandExecuteParams) (ext.CommandExecuteResult, error) {
			var args struct{ Text string }
			if err := json.Unmarshal(p.Args, &args); err != nil {
				return ext.CommandExecuteResult{}, err
			}
			go func() {
				var errs []string
				text, hooks := strings.CutPrefix(args.Text, "-hooks ")
				for _, path := range strings.Fields(text) {
					if err := fakeWrite(hostCtx, s, path, "written "+filepath.Base(path)+"\n", !hooks); err != nil {
						errs = append(errs, err.Error())
					}
				}
				results.add("write", fmt.Sprintf("done errs=%q\n", errs))
			}()
			return ext.CommandExecuteResult{OK: true}, nil
		})
		// fake.touch は、引数のパスを editor/open（focus が false）で開き、編集せずに buffer/save を送り、応答を結果 write に書く。
		// 名前の変更を取り消した LSP の拡張機能と同じく、変えていない画面に出さないバッファを閉じさせる（#237）。
		s.Command("fake.touch", func(_ context.Context, _ *server.Buffer, p *ext.CommandExecuteParams) (ext.CommandExecuteResult, error) {
			var args struct{ Text string }
			if err := json.Unmarshal(p.Args, &args); err != nil {
				return ext.CommandExecuteResult{}, err
			}
			go func() {
				res, err := s.OpenEditor(hostCtx, ext.EditorOpenParams{Path: args.Text, Focus: false})
				if err == nil {
					var sr ext.BufferSaveResult
					sr, err = s.SaveBuffer(hostCtx, ext.BufferSaveParams{Buffer: res.Buffer, SkipHooks: true})
					if err == nil && !sr.Saved {
						err = errors.New("not saved")
					}
				}
				results.add("write", fmt.Sprintf("done err=%v\n", err))
			}()
			return ext.CommandExecuteResult{OK: true}, nil
		})
		// fake.echo は、受け取った command/execute の args をそのまま表示する。
		s.Command("fake.openlater", func(_ context.Context, _ *server.Buffer, p *ext.CommandExecuteParams) (ext.CommandExecuteResult, error) {
			// 引数のパスを、応答の 300ms 後に editor/open（focus）で開き、開いたことを message/show で知らせる（#215 の client の振り分け）。
			var args struct{ Text string }
			if err := json.Unmarshal(p.Args, &args); err != nil {
				return ext.CommandExecuteResult{}, err
			}
			go func() {
				time.Sleep(300 * time.Millisecond)
				if _, err := s.OpenEditor(hostCtx, ext.EditorOpenParams{Path: args.Text, Focus: true}); err == nil {
					_ = s.ShowMessage(ext.MessageInfo, "opened later")
				}
			}()
			return ext.CommandExecuteResult{OK: true}, nil
		})
		// fake.opentabs は、空白で区切った引数のパスのうち、最初のものを editor/open（focus）で開き、残りを逆の順に
		// editor/open（focus が false で tab）で開く（mrreview-vi が :MrReview で変更ファイルをタブに並べる手順。#591）。
		// 1 つ開くごとに応答を結果 opentabs に書き、終わったら done を書く。
		s.Command("fake.opentabs", func(_ context.Context, _ *server.Buffer, p *ext.CommandExecuteParams) (ext.CommandExecuteResult, error) {
			var args struct{ Text string }
			if err := json.Unmarshal(p.Args, &args); err != nil {
				return ext.CommandExecuteResult{}, err
			}
			paths := strings.Fields(args.Text)
			go func() {
				open := func(op ext.EditorOpenParams) {
					res, err := s.OpenEditor(hostCtx, op)
					results.add("opentabs", fmt.Sprintf("%s buffer=%d moved=%v err=%v\n", filepath.Base(op.Path), res.Buffer, res.Moved, err))
				}
				if len(paths) > 0 {
					open(ext.EditorOpenParams{Path: paths[0], Focus: true})
				}
				for i := len(paths) - 1; i >= 1; i-- {
					open(ext.EditorOpenParams{Path: paths[i], Tab: true})
				}
				results.add("opentabs", "done\n")
			}()
			return ext.CommandExecuteResult{OK: true}, nil
		})
		// fake.openp は、引数の JSON を editor/open の params として送り、応答を結果 openp に書く（#591）。
		s.Command("fake.openp", func(_ context.Context, _ *server.Buffer, p *ext.CommandExecuteParams) (ext.CommandExecuteResult, error) {
			var args struct{ Text string }
			if err := json.Unmarshal(p.Args, &args); err != nil {
				return ext.CommandExecuteResult{}, err
			}
			var op ext.EditorOpenParams
			if err := json.Unmarshal([]byte(args.Text), &op); err != nil {
				return ext.CommandExecuteResult{}, err
			}
			go func() {
				res, err := s.OpenEditor(hostCtx, op)
				results.add("openp", fmt.Sprintf("buffer=%d moved=%v err=%v done\n", res.Buffer, res.Moved, err))
			}()
			return ext.CommandExecuteResult{OK: true}, nil
		})
		// fake.opentab は、引数のパスを、focus が false で tab の Open として結果で返す（command/execute の結果の Open。#591）。
		s.Command("fake.opentab", func(_ context.Context, _ *server.Buffer, p *ext.CommandExecuteParams) (ext.CommandExecuteResult, error) {
			var args struct{ Text string }
			if err := json.Unmarshal(p.Args, &args); err != nil {
				return ext.CommandExecuteResult{}, err
			}
			return ext.CommandExecuteResult{OK: true, Open: &ext.EditorOpenParams{Path: args.Text, Tab: true}}, nil
		})
		s.Command("fake.echo", func(_ context.Context, _ *server.Buffer, p *ext.CommandExecuteParams) (ext.CommandExecuteResult, error) {
			_ = s.ShowMessage(ext.MessageInfo, fmt.Sprintf("args=%s", p.Args))
			return ext.CommandExecuteResult{OK: true}, nil
		})
		// fake.eol は、複製の FinalNewline（buffer/open の finalNewline）を表示する。
		s.Command("fake.eol", func(_ context.Context, b *server.Buffer, _ *ext.CommandExecuteParams) (ext.CommandExecuteResult, error) {
			_ = s.ShowMessage(ext.MessageInfo, fmt.Sprintf("b%d finalNewline=%v", b.ID(), b.FinalNewline()))
			return ext.CommandExecuteResult{OK: true}, nil
		})
		// fake.ft は、複製のパスの名前とファイルの種類（buffer/open の path と fileType）を表示する。
		s.Command("fake.ft", func(_ context.Context, b *server.Buffer, _ *ext.CommandExecuteParams) (ext.CommandExecuteResult, error) {
			_ = s.ShowMessage(ext.MessageInfo, fmt.Sprintf("b%d %s ft=%s", b.ID(), filepath.Base(b.Path()), b.FileType()))
			return ext.CommandExecuteResult{OK: true}, nil
		})
		// fake.env は、本体から受け取った環境変数 ext.EnvMCPSocket の値を表示する。
		s.Command("fake.env", func(context.Context, *server.Buffer, *ext.CommandExecuteParams) (ext.CommandExecuteResult, error) {
			v, ok := os.LookupEnv(ext.EnvMCPSocket)
			_ = s.ShowMessage(ext.MessageInfo, fmt.Sprintf("mcp=%q set=%v", v, ok))
			return ext.CommandExecuteResult{OK: true}, nil
		})
		s.Command("fake.ask", func(_ context.Context, _ *server.Buffer, _ *ext.CommandExecuteParams) (ext.CommandExecuteResult, error) {
			go func() {
				r, err := s.AskChoice(hostCtx, ext.ChoiceAskParams{Title: "どれ?", Choices: []ext.Choice{{ID: "a", Label: "A"}, {ID: "b", Label: "B"}}})
				_ = s.ShowMessage(ext.MessageInfo, fmt.Sprintf("selected=%s cancelled=%v err=%v", r.Selected, r.Cancelled, err))
			}()
			return ext.CommandExecuteResult{OK: true}, nil
		})
		// fake.ask3 は、choice/ask の問いを 3 つ続けて送り、それぞれの答えを結果 ask に書き足す（#151）。
		// 3 つ目は 1 つ目と 2 つ目より後に届くように、少し待ってから送る。
		s.Command("fake.ask3", func(context.Context, *server.Buffer, *ext.CommandExecuteParams) (ext.CommandExecuteResult, error) {
			for i := range 3 {
				go func() {
					time.Sleep(time.Duration(i) * 30 * time.Millisecond)
					r, err := s.AskChoice(hostCtx, ext.ChoiceAskParams{Title: "どれ?", Choices: []ext.Choice{{ID: "a", Label: "A"}, {ID: "b", Label: "B"}}})
					results.add("ask", fmt.Sprintf("selected=%s cancelled=%v err=%v\n", r.Selected, r.Cancelled, err))
				}()
			}
			return ext.CommandExecuteResult{OK: true}, nil
		})
		// fake.askseq は、choice/ask の問いを 3 つ、前の問いの答えを受け取ってから次を送る（opencode 1.19.4 の権限の問いと同じ順。#151）。
		s.Command("fake.askseq", func(context.Context, *server.Buffer, *ext.CommandExecuteParams) (ext.CommandExecuteResult, error) {
			go func() {
				for range 3 {
					r, err := s.AskChoice(hostCtx, ext.ChoiceAskParams{Title: "どれ?", Choices: []ext.Choice{{ID: "a", Label: "A"}, {ID: "b", Label: "B"}}})
					results.add("ask", fmt.Sprintf("selected=%s cancelled=%v err=%v\n", r.Selected, r.Cancelled, err))
				}
			}()
			return ext.CommandExecuteResult{OK: true}, nil
		})
		// fake.input は、input/ask で「名前: 」を聞き、答えを結果 input に書き足す（FR-275）。
		// コマンドラインから引数を付けて呼ぶと（:fake.input 既定）、引数を初めの中身にする。
		s.Command("fake.input", func(_ context.Context, _ *server.Buffer, p *ext.CommandExecuteParams) (ext.CommandExecuteResult, error) {
			var a struct {
				Text string `json:"text"`
			}
			_ = json.Unmarshal(p.Args, &a)
			go func() {
				r, err := s.AskInput(hostCtx, ext.InputAskParams{Title: "名前: ", Default: a.Text})
				results.add("input", fmt.Sprintf("value=%q cancelled=%v err=%v\n", r.Value, r.Cancelled, err))
			}()
			return ext.CommandExecuteResult{OK: true}, nil
		})
		// fake.mixed は、choice/ask、input/ask（初めの中身 x）、input/ask の 3 つの問いを、この順に届くように間を置いて続けて送り、
		// それぞれの答えを結果 ask に書き足す（DAP の構成の選択の後に inputs の値を聞く順。FR-275）。
		s.Command("fake.mixed", func(context.Context, *server.Buffer, *ext.CommandExecuteParams) (ext.CommandExecuteResult, error) {
			go func() {
				r, err := s.AskChoice(hostCtx, ext.ChoiceAskParams{Title: "どれ?", Choices: []ext.Choice{{ID: "a", Label: "A"}, {ID: "b", Label: "B"}}})
				results.add("ask", fmt.Sprintf("choice selected=%s cancelled=%v err=%v\n", r.Selected, r.Cancelled, err))
			}()
			for i, title := range []string{"式: ", "値: "} {
				go func() {
					time.Sleep(time.Duration(i+1) * 50 * time.Millisecond)
					def := ""
					if i == 0 {
						def = "x"
					}
					r, err := s.AskInput(hostCtx, ext.InputAskParams{Title: title, Default: def})
					results.add("ask", fmt.Sprintf("input%d value=%q cancelled=%v err=%v\n", i+1, r.Value, r.Cancelled, err))
				}()
			}
			return ext.CommandExecuteResult{OK: true}, nil
		})
		// fake.inputseq は、input/ask の「モジュール: 」に答えを受け取ってから 50 ms 待ち、続けて「引数: 」を聞き、
		// それぞれの答えを結果 seq に書き足す（DAP の拡張機能の inputs が、モジュールと引数を続けて聞く順。#420）。
		// 引数が choice なら、2 つ目を choice/ask で聞く。50 ms は、答えから次の問いが届くまでの往復の間を、テストで確実に作るための待ちである。
		s.Command("fake.inputseq", func(_ context.Context, _ *server.Buffer, p *ext.CommandExecuteParams) (ext.CommandExecuteResult, error) {
			var a struct {
				Text string `json:"text"`
			}
			_ = json.Unmarshal(p.Args, &a)
			go func() {
				r, err := s.AskInput(hostCtx, ext.InputAskParams{Title: "モジュール: "})
				results.add("seq", fmt.Sprintf("module value=%q cancelled=%v err=%v\n", r.Value, r.Cancelled, err))
				if err != nil || r.Cancelled {
					return
				}
				time.Sleep(50 * time.Millisecond)
				if a.Text == "choice" {
					c, cerr := s.AskChoice(hostCtx, ext.ChoiceAskParams{Title: "どれ?", Choices: []ext.Choice{{ID: "a", Label: "A"}, {ID: "b", Label: "B"}}})
					results.add("seq", fmt.Sprintf("choice selected=%s cancelled=%v err=%v\n", c.Selected, c.Cancelled, cerr))
					return
				}
				r, err = s.AskInput(hostCtx, ext.InputAskParams{Title: "引数: "})
				results.add("seq", fmt.Sprintf("args value=%q cancelled=%v err=%v\n", r.Value, r.Cancelled, err))
			}()
			return ext.CommandExecuteResult{OK: true}, nil
		})
		// fake.inputcancel は、input/ask（引数が choice なら choice/ask）を送り、答えを待たずに 400 ms で取り消す（拡張機能の側からの取り下げ）。
		s.Command("fake.inputcancel", func(_ context.Context, _ *server.Buffer, p *ext.CommandExecuteParams) (ext.CommandExecuteResult, error) {
			var a struct {
				Text string `json:"text"`
			}
			_ = json.Unmarshal(p.Args, &a)
			go func() {
				ctx, cancel := context.WithTimeout(hostCtx, 400*time.Millisecond)
				defer cancel()
				if a.Text == "choice" {
					_, _ = s.AskChoice(ctx, ext.ChoiceAskParams{Title: "どれ?", Choices: []ext.Choice{{ID: "a", Label: "A"}, {ID: "b", Label: "B"}}})
					return
				}
				_, _ = s.AskInput(ctx, ext.InputAskParams{Title: "式: "})
			}()
			return ext.CommandExecuteResult{OK: true}, nil
		})
		// fake.inputexit は、input/ask を送り、答えを待つ間に拡張機能のプロセスを終わらせる（FR-275 の取り下げ）。
		s.Command("fake.inputexit", func(context.Context, *server.Buffer, *ext.CommandExecuteParams) (ext.CommandExecuteResult, error) {
			go func() {
				go func() { _, _ = s.AskInput(hostCtx, ext.InputAskParams{Title: "終わる: ", Default: "d"}) }()
				// テストが問いに 1 キーを打ち終えるまで待つ（負荷で遅れても打ち終えるように、長めにした）。
				time.Sleep(1500 * time.Millisecond)
				os.Exit(3)
			}()
			return ext.CommandExecuteResult{OK: true}, nil
		})
		s.Command("fake.state", func(_ context.Context, _ *server.Buffer, _ *ext.CommandExecuteParams) (ext.CommandExecuteResult, error) {
			go func() {
				st, err := s.EditorState(hostCtx)
				_ = s.ShowMessage(ext.MessageInfo, fmt.Sprintf("mode=%s cursor=%d:%d buffers=%d err=%v", st.Mode, st.Cursor.Line, st.Cursor.Byte, len(st.Buffers), err))
			}()
			return ext.CommandExecuteResult{OK: true}, nil
		})
		// fake.focus は、少し待ってから、カーソルのない方のバッファを editor/open（focus）で開かせる。
		s.Command("fake.focus", func(context.Context, *server.Buffer, *ext.CommandExecuteParams) (ext.CommandExecuteResult, error) {
			go func() {
				time.Sleep(100 * time.Millisecond)
				st, err := s.EditorState(hostCtx)
				if err != nil {
					return
				}
				for _, b := range st.Buffers {
					if b.Buffer != st.Buffer {
						id := b.Buffer
						_, _ = s.OpenEditor(hostCtx, ext.EditorOpenParams{Buffer: &id, Focus: true})
						return
					}
				}
			}()
			return ext.CommandExecuteResult{OK: true}, nil
		})
		// fake.goto は、別のバッファ（複製を持つもののうち番号の最も小さいもの）の 2 行目へ移る open を、結果で返す。
		s.Command("fake.goto", func(_ context.Context, b *server.Buffer, _ *ext.CommandExecuteParams) (ext.CommandExecuteResult, error) {
			mu.Lock()
			defer mu.Unlock()
			var other ext.BufferID
			for id := range opened {
				if id != b.ID() && (other == 0 || id < other) {
					other = id
				}
			}
			if other == 0 {
				return ext.CommandExecuteResult{OK: false}, nil
			}
			return ext.CommandExecuteResult{OK: true, Open: &ext.EditorOpenParams{Buffer: &other, Position: &ext.Position{Line: 1}, Focus: true}}, nil
		})
		// fake.bufs は、届いた buffer/open と buffer/close の記録を、届いた順に表示する。
		s.Command("fake.bufs", func(context.Context, *server.Buffer, *ext.CommandExecuteParams) (ext.CommandExecuteResult, error) {
			mu.Lock()
			defer mu.Unlock()
			_ = s.ShowMessage(ext.MessageInfo, "bufs: "+strings.Join(bufLog, ", "))
			return ext.CommandExecuteResult{OK: true}, nil
		})
		s.OnBufferOpen(func(_ context.Context, ev *server.BufferOpenEvent) {
			mu.Lock()
			defer mu.Unlock()
			opened[ev.Buffer.ID()] = true
			bufLog = append(bufLog, fmt.Sprintf("open %d %s", ev.Buffer.ID(), filepath.Base(ev.Buffer.Path())))
		})
		s.OnBufferClose(func(_ context.Context, ev *server.BufferCloseEvent) {
			mu.Lock()
			defer mu.Unlock()
			delete(opened, ev.Buffer)
			bufLog = append(bufLog, fmt.Sprintf("close %d", ev.Buffer))
		})
		s.OnBufferDidSave(func(_ context.Context, ev *server.BufferDidSaveEvent) {
			mu.Lock()
			defer mu.Unlock()
			saveLog = append(saveLog, fmt.Sprintf("save %d", ev.Params.Buffer))
		})
		// fake.saves は、届いた buffer/didSave の記録を、届いた順に表示する。
		s.Command("fake.saves", func(context.Context, *server.Buffer, *ext.CommandExecuteParams) (ext.CommandExecuteResult, error) {
			mu.Lock()
			defer mu.Unlock()
			_ = s.ShowMessage(ext.MessageInfo, "saves: "+strings.Join(saveLog, ", "))
			return ext.CommandExecuteResult{OK: true}, nil
		})
		s.BufferWillSave(func(_ context.Context, b *server.Buffer, _ *ext.BufferWillSaveParams) (ext.BufferWillSaveResult, error) {
			if b.LineCount() > 0 && strings.Contains(b.Line(0), "willSaveFail") {
				// 保存の前の処理が失敗したときのメッセージを確かめるテスト（TestUndoPersistWriteFailsWithExtError）のため。
				return ext.BufferWillSaveResult{}, errors.New("willSave failed")
			}
			if b.LineCount() > 0 && strings.Contains(b.Line(0), "willSaveProgress") {
				// 保存の前の整形の待ちの間に進み具合が出ることを確かめるテスト（TestProgressDuringWillSave）のため。
				// begin を送り、ファイルの隣の release ができるまで待ってから end を送る。
				_ = s.ReportProgress(ext.ProgressReportParams{Token: "fmt", Kind: ext.ProgressBegin, Title: "fake", Message: "formatting"})
				release := filepath.Join(filepath.Dir(b.Path()), "release")
				for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
					if _, err := os.Stat(release); err == nil {
						break
					}
				}
				_ = s.ReportProgress(ext.ProgressReportParams{Token: "fmt", Kind: ext.ProgressEnd, Message: "formatted"})
				return ext.BufferWillSaveResult{}, nil
			}
			for i := range b.LineCount() {
				if j := strings.Index(b.Line(i), "fmt"); j >= 0 {
					p := ext.Position{Line: i, Byte: j}
					return ext.BufferWillSaveResult{Transaction: &ext.Transaction{Edits: []ext.Edit{{
						Range: ext.Range{Start: p, End: ext.Position{Line: i, Byte: j + 3}}, Text: "FMT",
					}}}}, nil
				}
			}
			return ext.BufferWillSaveResult{}, nil
		})
	case fakeProvider:
		registerFakeProvider(s)
	case fakeCompletion:
		registerFakeCompletion(s)
	case fakeChatty:
		s.OnBufferOpen(func(context.Context, *server.BufferOpenEvent) {
			for i := range 3 {
				_ = s.ShowMessage(ext.MessageInfo, fmt.Sprintf("chatty: loading %d", i+1))
			}
		})
	case fakeWindow, fakeSlowWindow:
		// 最初の行が見えていなければ、最初の行を帯にする（nvim-treesitter-context の、関数の中を見ているときの見出しの代役）。
		// fakeSlowWindow は、知らせを受けるたびにループの上で slowWindowDelay だけ待つ（本体の間引きの間隔より遅い拡張機能）。
		s.OnWindowChange(func(_ context.Context, e *server.WindowChangeEvent) {
			p := e.Params
			if p.Closed || e.Buffer == nil {
				return
			}
			if mode == fakeSlowWindow {
				time.Sleep(slowWindowDelay)
			}
			band := ext.BandSetParams{Window: p.Window, Buffer: p.Buffer, Version: p.Version, Seq: p.Seq}
			if p.Top > 0 {
				band.Lines = []ext.BandLine{{Text: e.Buffer.Line(0), Line: ext.SourceLine(0), Highlights: []ext.BandHighlight{{Start: 0, End: 4, Style: "keyword"}}}}
			}
			_ = s.SetBand(band)
		})
	case fakeSlowInit:
		s.OnInitialize(func(context.Context, *server.InitializeEvent) error {
			time.Sleep(slowInitDelay)
			return nil
		})
	}
	if err := s.Run(hostCtx); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	return 0
}

// fakeOpenedPath は、fake.pane files の項目を選んだときに偽の拡張機能が開くファイルのパスである。pid はテストのプロセスの ID である
// （偽の拡張機能はテストのプロセスの子なので、os.Getppid で同じパスを作れる）。
func fakeOpenedPath(pid int) string {
	return filepath.Join(os.TempDir(), fmt.Sprintf("vi-imitation-fake-%d-opened.txt", pid))
}

// fakeReleasePath は、テストの実行ファイル（プロセス ID が pid）が、差し止めた送り出しを進めさせる印のファイルのパスである。
// item は、fake.pane の項目（slow か late）か、fake.exec の hold（exec）である。
func fakeReleasePath(pid int, item string) string {
	return filepath.Join(os.TempDir(), fmt.Sprintf("vi-imitation-fake-%d-release-%s", pid, item))
}

// fakeWaitRelease は、印のファイル path ができるまで待ち、できたら消して true を返す。ctx が終わるか 30 秒で false を返す。
func fakeWaitRelease(ctx context.Context, path string) bool {
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) && ctx.Err() == nil {
		if err := os.Remove(path); err == nil {
			return true
		}
		time.Sleep(5 * time.Millisecond)
	}
	return false
}

// fakeRedrawText は、fake.redraw の n 回目の描き直しの中身である。1 回目は、wtext の 0:10（x）が全角の文字（い）の途中に当たる行、
// 2 回目は、それより短い行にする（描き直した後のカーソルの位置。PR #645 のレビューの推奨 1）。
func fakeRedrawText(n uint64) string {
	switch n {
	case 1:
		return "abcdeあいう\nxy\n"
	case 2:
		return "ab\n"
	}
	return fmt.Sprintf("redraw %d\n", n)
}

// fakeLongText は、fake.popup の longtext の中身である。1 行目は 40 列の画面の表示領域に収まらず、末尾に多バイト文字がある。
var fakeLongText = func() string {
	var b strings.Builder
	for i := range 100 {
		fmt.Fprintf(&b, "<%03d>", i)
	}
	return b.String() + "終わり\nnext"
}()

// fakePopup は、fake.popup の引数 kind の部品のポップアップの params を返す。
func fakePopup(kind string) ext.PopupOpenParams {
	switch kind {
	case "tree":
		return ext.PopupOpenParams{Placement: ext.PopupCenter, Component: ext.ViewComponent{Kind: ext.ViewTree, Title: "tree", Items: []ext.ViewItem{
			{ID: "dir", Label: "dir", Children: []ext.ViewItem{{ID: "dir/a", Label: "a"}, {ID: "dir/b", Label: "b"}}},
			{ID: "lazy", Label: "lazy", HasChildren: true},
			{ID: "top", Label: "top"},
		}}}
	case "input":
		return ext.PopupOpenParams{Placement: ext.PopupCenter, Component: ext.ViewComponent{Kind: ext.ViewInput, Title: "name", Text: "old"}}
	case "files":
		return ext.PopupOpenParams{Placement: ext.PopupCenter, Component: ext.ViewComponent{Kind: ext.ViewList, Title: "files", Items: []ext.ViewItem{
			{ID: "open", Label: "opened.txt"}, {ID: "slow", Label: "slow"}, {ID: "late", Label: "late"},
		}}}
	case "quiet":
		// 操作しても、拡張機能が何も知らせない木。
		return ext.PopupOpenParams{Placement: ext.PopupCenter, Component: ext.ViewComponent{Kind: ext.ViewTree, Title: "quiet", Items: []ext.ViewItem{
			{ID: "quiet-dir", Label: "dir", Children: []ext.ViewItem{{ID: "quiet-child", Label: "child"}}}, {ID: "quiet-leaf", Label: "leaf"},
		}}}
	case "debug":
		// 選ぶと、ID の "debug " の後の構成で debug/start を送る一覧（debugstart_test.go）。
		return ext.PopupOpenParams{Placement: ext.PopupCenter, Component: ext.ViewComponent{Kind: ext.ViewList, Title: "debug", Items: []ext.ViewItem{
			{ID: `debug {"name":"n","type":"go","request":"launch","reject":"no"}`, Label: "reject"},
			{ID: `debug {"name":"n","type":"go","request":"launch"}`, Label: "accept"},
		}}}
	case "asklist":
		// 選ぶと input/ask で続けて聞く一覧（DAP の構成の一覧の後の inputs。#420）。
		return ext.PopupOpenParams{Placement: ext.PopupCenter, Component: ext.ViewComponent{Kind: ext.ViewList, Title: "asklist", Items: []ext.ViewItem{
			{ID: "ask", Label: "ask"},
		}}}
	case "finder":
		// placement を書かなくても、本体はファインダーを中央に出す。
		return ext.PopupOpenParams{Component: ext.ViewComponent{Kind: ext.ViewFinder, Title: "finder", Text: "f:", Items: []ext.ViewItem{
			{ID: "a", Label: "apple"}, {ID: "b", Label: "banana"}, {ID: "c", Label: "cherry"},
		}}}
	case "text":
		return ext.PopupOpenParams{Component: ext.ViewComponent{
			Kind: ext.ViewText, Text: "alpha beta\ngamma",
			Highlights: []ext.Decoration{{Range: ext.Range{End: ext.Position{Byte: 5}}, Style: "keyword"}},
		}}
	case "wtext":
		// 全角の文字を含む行、空の行、最終行を持つテキスト（FR-412 のカーソルの位置）。中央に出し、フォーカスを入れる。
		return ext.PopupOpenParams{Placement: ext.PopupCenter, Component: ext.ViewComponent{
			Kind: ext.ViewText, Title: "wtext", Text: "あいう x\n\nend\n",
		}}
	case "openfinder":
		// 選ぶと fakeOpenedPath のファイルを開く項目 open だけのファインダー（files のファインダーの形）。
		return ext.PopupOpenParams{Component: ext.ViewComponent{Kind: ext.ViewFinder, Title: "openfinder", Items: []ext.ViewItem{{ID: "open", Label: "opened.txt"}}}}
	case "saytree", "sayfinder":
		// 選ぶと view/append を送り返す項目 say だけの木とファインダー（書き足せない部品への書き足し）。
		c := ext.ViewComponent{Kind: ext.ViewTree, Title: "say", Items: []ext.ViewItem{{ID: "say hello", Label: "item"}}}
		if kind == "sayfinder" {
			c.Kind = ext.ViewFinder
		}
		return ext.PopupOpenParams{Placement: ext.PopupCenter, Component: c}
	case "longtext":
		// 1 行が画面より長いテキスト（DAP の値の全文。FR-501）。
		return ext.PopupOpenParams{Placement: ext.PopupCenter, Component: ext.ViewComponent{Kind: ext.ViewText, Title: "long", Text: fakeLongText}}
	case "longlist", "longtree":
		// 項目が画面より長い一覧と木。
		c := ext.ViewComponent{Kind: ext.ViewList, Title: "long", Items: []ext.ViewItem{{ID: "long", Label: strings.TrimSuffix(fakeLongText, "\nnext")}}}
		if kind == "longtree" {
			c.Kind = ext.ViewTree
		}
		return ext.PopupOpenParams{Placement: ext.PopupCenter, Component: c}
	case "longswitcher":
		// 画面より長い行のテキストの子を選んで開く切り替えの部品。
		return ext.PopupOpenParams{Placement: ext.PopupCenter, Component: ext.ViewComponent{Kind: ext.ViewSwitcher, Title: "long", Selected: "text", Children: []ext.ViewChild{
			{ID: "list", Title: "List", Component: fakePopup("list").Component},
			{ID: "text", Title: "Text", Component: fakePopup("longtext").Component},
		}}}
	case "mdtext":
		// Markdown のテキスト。本体はコードの囲みの行を除いて出すので、bar.py はバッファの行 1 で、Text の行 3 である（FR-412）。
		return ext.PopupOpenParams{Placement: ext.PopupCenter, Component: ext.ViewComponent{
			Kind: ext.ViewText, Format: ext.PopupMarkdown, Text: "```text\nfoo.py\n```\nbar.py",
			Highlights: []ext.Decoration{{Range: ext.Range{Start: ext.Position{Line: 3}, End: ext.Position{Line: 3, Byte: 6}}, Style: "keyword"}},
		}}
	case "mdfence":
		// コードの囲みの行しか無い Markdown のテキスト。本体は空の行を 1 つ置く。
		return ext.PopupOpenParams{Placement: ext.PopupCenter, Component: ext.ViewComponent{
			Kind: ext.ViewText, Format: ext.PopupMarkdown, Text: "```\n```",
		}}
	case "switcher", "switcher1":
		// 切り替えの部品（FR-269）。木（キー T）、一覧（キー L）、テキスト（キー無し）、組（キー R）の 4 つの子を持つ。switcher1 は木の子だけを持つ。
		// 組の子で say <文字列> を送ると、偽の拡張機能はその文字列の行を見えていないテキストの子 out へ書き足す（fakeSwitcherAppend）。
		children := []ext.ViewChild{
			{ID: "tree", Title: "Tree", Key: "T", Component: fakePopup("tree").Component},
			{ID: "list", Title: "List", Key: "L", Component: fakePopup("list").Component},
			{ID: "out", Title: "Out", Component: ext.ViewComponent{Kind: ext.ViewText, Text: "start\n", Tail: true}},
			{ID: "repl", Title: "Repl", Key: "R", Component: ext.ViewComponent{Kind: ext.ViewConsole, Text: "repl\n", Prompt: "> "}},
		}
		if kind == "switcher1" {
			children = children[:1]
		}
		return ext.PopupOpenParams{Placement: ext.PopupCenter, Component: ext.ViewComponent{Kind: ext.ViewSwitcher, Title: "dap", Children: children}}
	case "complete":
		// 補完を引き受ける書き足すテキストと入力の行の組（FR-297）。候補は fakeComplete が返す。
		return ext.PopupOpenParams{Component: ext.ViewComponent{Kind: ext.ViewConsole, Title: "complete", Prompt: "> ", Complete: true}}
	case "cswitcher":
		// 組の子 repl が補完を引き受ける切り替えの部品（FR-297、FR-301）。
		p := fakePopup("switcher")
		p.Component.Children[3].Component.Complete = true
		return p
	case "console":
		// 書き足すテキストと入力の行の組（FR-274）。placement を書かなくても、本体は中央に出す。
		// 入力の行で say <文字列> を送ると、偽の拡張機能はその文字列の行を出力へ書き足し、flood <行数> を送ると、その行数を書き足す。
		return ext.PopupOpenParams{Component: ext.ViewComponent{
			Kind: ext.ViewConsole, Title: "console", Text: "welcome\n", Prompt: "> ", History: []string{"h1"},
		}}
	}
	return ext.PopupOpenParams{Placement: ext.PopupCenter, Component: ext.ViewComponent{Kind: ext.ViewList, Title: "list", Items: []ext.ViewItem{
		{ID: "one", Label: "first", Highlights: []ext.ViewSpan{{Start: 0, End: 5, Style: "keyword"}}},
		{ID: "close", Label: "close me"},
		{ID: "update", Label: "update me"},
	}}}
}

// fakeSwitcherEvent は、切り替えの部品（fakePopup の switcher）の子の知らせ e に応え、応えたら true を返す（#416）。
//
//   - 組の子 repl で say <文字列> を送ると、その文字列の行を見えていないテキストの子 out へ書き足す。flood <行数> なら、その行数を
//     1 行ずつ out へ書き足し、書き終えたら "flooded" と出す
//   - 一覧の子 list で update を選ぶと、list の項目を置き換え、見えていない out の中身を "replaced" にする（子を指す view/update）
//   - 一覧の子 list で zs を打つと、部品の全体を置き換える（木の子を捨て、out を先頭に並べ直して中身を替え、out を選ぶ）
func fakeSwitcherEvent(s *server.Server, e *server.ViewEvent) bool {
	view := e.View
	switch {
	case e.Kind == server.ViewSelected && e.Child == "repl" && strings.HasPrefix(e.Item, "say "):
		_ = s.AppendView(ext.ViewAppendParams{View: view, Child: "out", Text: strings.TrimPrefix(e.Item, "say ") + "\n"})
	case e.Kind == server.ViewSelected && e.Child == "repl" && strings.HasPrefix(e.Item, "flood "):
		n, _ := strconv.Atoi(strings.TrimPrefix(e.Item, "flood "))
		go func() {
			for i := range n {
				_ = s.AppendView(ext.ViewAppendParams{View: view, Child: "out", Text: fmt.Sprintf("line %d\n", i)})
			}
			_ = s.ShowMessage(ext.MessageInfo, "flooded")
		}()
	case e.Kind == server.ViewSelected && e.Child == "list" && e.Item == "update":
		_ = s.UpdateView(ext.ViewUpdateParams{View: view, Child: "list", Component: ext.ViewComponent{
			Kind: ext.ViewList, Items: []ext.ViewItem{{ID: "new", Label: "updated"}},
		}})
		_ = s.UpdateView(ext.ViewUpdateParams{View: view, Child: "out", Component: ext.ViewComponent{Kind: ext.ViewText, Text: "replaced\n"}})
	case e.Kind == server.ViewKey && e.Key == "fake.swap":
		c := fakePopup("switcher").Component
		out := c.Children[2]
		out.Component.Text = "swapped\n"
		c.Children = []ext.ViewChild{out, c.Children[1], c.Children[3]}
		c.Selected = "out"
		_ = s.UpdateView(ext.ViewUpdateParams{View: view, Component: c})
	default:
		return false
	}
	return true
}

// fakeSwitcherChildren は、fakePopup の switcher の子の ID である。
var fakeSwitcherChildren = []string{"tree", "list", "out", "repl"}

// fakeSpecs は、テスト用の拡張機能の定義を返す。
func fakeSpecs(t *testing.T) []exthost.Spec {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	contrib := func(id, keys string) ext.Contribution { return ext.Contribution{ID: id, Keys: keys} }
	act := func(kind ext.ActivationKind, id string) ext.Activation { return ext.Activation{On: kind, ID: id} }
	dir := t.TempDir() // fake の結果の受け口（fakeResults）も、この下に置く
	ms := []ext.Manifest{
		{
			ID: "fake", Command: exe, Args: []string{fakeExtFlag, fakeMain, dir}, SaveHook: true,
			Activation: []ext.Activation{
				act(ext.ActivationTextObject, "fake.line"), act(ext.ActivationTextObject, "fake.slow"),
				act(ext.ActivationTextObject, "fake.hang"), act(ext.ActivationCommand, "fake.upper"),
				act(ext.ActivationCommand, "fake.echo"), act(ext.ActivationCommand, "fake.openlater"),
				act(ext.ActivationCommand, "fake.write"), act(ext.ActivationCommand, "fake.touch"),
				act(ext.ActivationCommand, "fake.popup"), act(ext.ActivationCommand, "fake.headdiff"),
				act(ext.ActivationCommand, "fake.pane"), act(ext.ActivationCommand, "fake.list"), act(ext.ActivationCommand, "fake.exec"),
				act(ext.ActivationCommand, "fake.input"), act(ext.ActivationCommand, "fake.inputcancel"),
				act(ext.ActivationCommand, "fake.inputseq"), act(ext.ActivationCommand, "fake.setreg"),
				act(ext.ActivationCommand, "fake.opentabs"), act(ext.ActivationCommand, "fake.openp"),
				act(ext.ActivationCommand, "fake.opentab"), act(ext.ActivationCommand, "fake.syncfinder"),
				act(ext.ActivationCommand, "fake.resize"),
			},
			Contributes: ext.Contributes{
				TextObjects: []ext.Contribution{contrib("fake.line", "il"), contrib("fake.slow", "iz"), contrib("fake.hang", "ih")},
				Commands: []ext.Contribution{
					contrib("fake.upper", `\u`), contrib("fake.jump", `\j`), contrib("fake.later", `\l`),
					contrib("fake.dump", `\d`), contrib("fake.ask", `\a`), contrib("fake.state", `\s`),
					contrib("fake.focus", `\f`), contrib("fake.goto", `\g`), contrib("fake.eol", `\e`),
					contrib("fake.env", `\v`), contrib("fake.empty", `\z`), contrib("fake.lines", `\n`),
					contrib("fake.endofline", `\o`), contrib("fake.echo", ""), contrib("fake.openlater", ""), contrib("fake.save", `\w`),
					contrib("fake.bufs", `\b`), contrib("fake.ask3", `\3`), contrib("fake.askseq", `\4`),
					contrib("fake.write", ""), contrib("fake.touch", ""), contrib("fake.ft", `\y`),
					contrib("fake.popup", ""), contrib("fake.headdiff", ""), contrib("fake.pane", ""), contrib("fake.list", ""),
					contrib("fake.exec", ""), contrib("fake.input", `\i`), contrib("fake.mixed", `\m`), contrib("fake.inputexit", `\x`),
					contrib("fake.inputcancel", ""), contrib("fake.inputseq", ""), contrib("fake.setreg", ""),
					contrib("fake.opentabs", ""), contrib("fake.openp", ""), contrib("fake.opentab", ""), contrib("fake.syncfinder", ""),
					contrib("fake.resize", ""), contrib("fake.saves", ""),
				},
				// ポップアップの中だけで効くキー（FR-69）。x は本体では文字を消すキーで、ポップアップの中ではこちらが先に効く。
				// gx は g で始まるので、gg はキーの列が当たらずに本体の gg として動く。
				// <Tab> と <S-Tab> は、切り替えの部品（fakePopup の switcher）の子の中でだけ、子を切り替える（DAP の拡張機能の形。#416）。
				// d と zs は、一覧の子 list の中でだけ効く（FR-271）。
				PopupKeys: []ext.Contribution{
					contrib("fake.pick", "x"), contrib("fake.two", "zq"), contrib("fake.gx", "gx"), contrib("fake.watch", "zw"),
					{ID: "fake.yank", Keys: "zy", Sync: true},
					{ID: "fake.noreply", Keys: "zn", Sync: true},
					{ID: "fake.redraw", Keys: "zr"},
					{ID: "fake.leave", Keys: "zl", Sync: true},
					{ID: "fake.peek", Keys: "zp"},
					{ID: "fake.next", Keys: "<Tab>", Action: ext.PopupKeyChildNext, Children: fakeSwitcherChildren},
					{ID: "fake.prev", Keys: "<S-Tab>", Action: ext.PopupKeyChildPrev, Children: fakeSwitcherChildren},
					{ID: "fake.del", Keys: "d", Children: []string{"list"}},
					{ID: "fake.swap", Keys: "zs", Children: []string{"list"}},
				},
			},
		},
		{
			ID: "ftx", Command: exe, Args: []string{fakeExtFlag, fakeFileType},
			Activation: []ext.Activation{{On: ext.ActivationFileType, Pattern: "fakeft"}},
		},
		{
			ID: "slow", Command: exe, Args: []string{fakeExtFlag, fakeSlowInit},
			Activation: []ext.Activation{{On: ext.ActivationFileType, Pattern: "slowft"}},
		},
	}
	if _, err := ext.ValidateManifests(ms); err != nil {
		t.Fatal(err)
	}
	specs := make([]exthost.Spec, len(ms))
	for i, m := range ms {
		specs[i] = exthost.Spec{Manifest: m, Dir: dir}
	}
	return specs
}

// fakeTerm は、テスト用の偽の端末である。キーを送り、最後に描いた画面を持つ。
type fakeTerm struct {
	in chan TermEvent
	// closeIn は、in を 1 回だけ閉じるためのものである（closeInput）。
	closeIn sync.Once

	mu   sync.Mutex
	last ui.Screen
	// clips は、SetClipboard で送られたテキストを、送られた順に並べたものである。
	clips []string
	// w と h は、Size が返す大きさである。w が 0 なら 120 列と 6 行である。
	w, h int
	// onDraw は、nil でなければ、Draw のたびに（描いた画面を持った後、mu を持たずに）呼ぶ。Run の前に入れる。
	onDraw func()
	// onClipboard は、nil でなければ、次の SetClipboard で 1 回だけ（mu を持たずに）呼ぶ。イベントループの goroutine で入れる。
	onClipboard func()
}

// closeInput は、端末の入力を閉じる（端末が失われた）。何度呼んでもよい。
func (f *fakeTerm) closeInput() { f.closeIn.Do(func() { close(f.in) }) }

func (f *fakeTerm) SetClipboard(text string) error {
	if g := f.onClipboard; g != nil {
		f.onClipboard = nil
		g()
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.clips = append(f.clips, text)
	return nil
}

// clipboard は、SetClipboard で送られたテキストの複製を返す。
func (f *fakeTerm) clipboard() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.clips)
}

func newFakeTerm() *fakeTerm { return &fakeTerm{in: make(chan TermEvent, 1024)} }

func (f *fakeTerm) Input() <-chan TermEvent { return f.in }

func (f *fakeTerm) Size() (int, int) {
	if f.w > 0 {
		return f.w, f.h
	}
	return 120, 6
}

func (f *fakeTerm) Draw(s ui.Screen) error {
	f.mu.Lock()
	f.last = s
	f.mu.Unlock()
	if f.onDraw != nil {
		f.onDraw()
	}
	return nil
}

func (f *fakeTerm) screen() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.last.Grid == nil {
		return ""
	}
	return f.last.Grid.String()
}

// harness は、偽の端末で動かしたエディタである。
type harness struct {
	t      *testing.T
	e      *Editor
	term   *fakeTerm
	done   chan error
	sent   int64
	cancel context.CancelFunc
	// peers は、Attach で足した client の偽の端末である。後始末で入力を閉じる。
	peers []*fakeTerm
}

// start は、cfg でエディタを作り、files を開いて、別の goroutine で Run する。テストの終わりに止めて Close する。
func start(t *testing.T, cfg Config, files ...string) *harness {
	t.Helper()
	return startTerm(t, newFakeTerm(), cfg, files...)
}

// startTerm は、start の、偽の端末 term（大きさを変えたもの）を使う形である。
func startTerm(t *testing.T, term *fakeTerm, cfg Config, files ...string) *harness {
	t.Helper()
	return startTermWith(t, term, cfg, func(e *Editor) error {
		for _, f := range files {
			if err := e.Open(f); err != nil {
				return err
			}
		}
		return nil
	})
}

// startWith は、start と同じく cfg でエディタを作り、Run の前に open を呼んでから、別の goroutine で Run する。
func startWith(t *testing.T, cfg Config, open func(e *Editor) error) *harness {
	t.Helper()
	return startTermWith(t, newFakeTerm(), cfg, open)
}

// startTermWith は、startWith の、偽の端末 term を使う形である。
func startTermWith(t *testing.T, term *fakeTerm, cfg Config, open func(e *Editor) error) *harness {
	t.Helper()
	if cfg.WorkDir == "" {
		cfg.WorkDir = t.TempDir()
	}
	if cfg.Logger == nil {
		cfg.Logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	e, err := New(term, cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := open(e); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	h := &harness{t: t, e: e, term: term, done: make(chan error, 1), cancel: cancel}
	go func() { h.done <- e.Run(ctx) }()
	t.Cleanup(func() {
		cancel()
		began := time.Now()
		switch ended, err := h.runEnded(5 * time.Second); {
		case !ended:
			t.Errorf("Run が終わらない\n%s", h.stallRecord(began))
		case err != nil && !errors.Is(err, context.Canceled) && !errors.Is(err, ErrTerminalLost):
			t.Errorf("Run = %v", err)
		}
		// 入力を読む goroutine（forwardInput）を残さないよう、偽の端末の入力を閉じる（PR #223 のレビューの並行処理の節）。
		term.closeInput()
		for _, p := range h.peers {
			p.closeInput()
		}
		closeCtx, stop := context.WithTimeout(context.Background(), 5*time.Second)
		defer stop()
		if err := e.Close(closeCtx); err != nil {
			t.Errorf("Close = %v", err)
		}
	})
	return h
}

// keys は、Vim の表記のキーの列を端末から送る。
func (h *harness) keys(s string) {
	h.t.Helper()
	for _, k := range editcmd.MustParseKeys(s) {
		h.term.in <- TermEvent{Key: k}
		h.sent++
	}
}

// eventually は、cond がイベントループの goroutine で true を返すまで待つ。
// 10 秒待っても返さなければ、原因を見分けるための記録（stallRecord）を出して失敗する。このプロセスが止まっていた時間は数えない（waited）。
// イベントループが 30 秒の間 cond を受け取らないときも、記録を出して失敗する。
func (h *harness) eventually(what string, cond func() bool) {
	h.t.Helper()
	for start := time.Now(); ; {
		var ok bool
		if !h.tryDo(func() { ok = cond() }, 30*time.Second) {
			h.t.Fatalf("イベントループが応じない: %s\n%s", what, h.stallRecord(start))
		}
		if ok {
			return
		}
		if waited(start) > 10*time.Second {
			h.t.Fatalf("待ちきれない: %s（text=%q, message=%q）\n%s", what, h.text(), h.message(), h.stallRecord(start))
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// settle は、端末から送ったキーを、イベントループがすべて処理し終えるまで待つ。
// 再生中の拡張機能の結果を待っている（replayWait）間と、コマンドラインの補完の候補を集めている（completionJob）間は、
// キーの処理が終わっていないものとして待つ。集めている間、キーマップの展開の残りはキーの列でなく仕事の側に止まるので、
// 列が空かを見るだけでは、展開の途中で戻る（#1022）。
func (h *harness) settle() {
	h.t.Helper()
	h.eventually("キーの処理", func() bool {
		completing := slices.ContainsFunc(h.clients(), func(c *clientView) bool { return c.completionJob != nil })
		return h.e.forwarded.Load() == h.sent && h.e.keys.empty() && !h.e.replayPending() && !completing
	})
}

// cur は、カーソルのあるバッファを返す。イベントループの goroutine で（do か eventually に渡す関数の中で）呼ぶ。中で do は呼ばない。
// テストは Editor のフィールドを直接読まず、これを通して読む。フィールドを移すときに直す箇所を、ここだけにするためである（#980）。
func (h *harness) cur() *bufferState { return h.e.cur }

// clients は、繋いでいる編集の client を、繋いだ順に返す。呼ぶ goroutine と、これを通して読む理由は cur と同じである。
// 要素はポインターなので、欄への書き込み（h.clients()[0].info = …）は Editor の client に届く。端末から client を探すときは clientOf を使う。
func (h *harness) clients() []*clientView { return h.e.clients }

// floatInLoop は、読み込んでいる client のポップアップを返す。出していなければ nil である。呼ぶ goroutine と、これを通して読む理由は cur と同じである。
// Editor が持つポインターをそのまま返し、閉じる条件（expireFloat）は確かめない。イベントループの外で呼ぶときは、中で do を呼んでコピーを返す float を使う。
func (h *harness) floatInLoop() *floatState { return h.e.float }

// messageInLoop は、読み込んでいる client のメッセージの行を、値のコピーで返す。呼ぶ goroutine と、これを通して読む理由は cur と同じである。
// イベントループの外で呼ぶときは、中で do を呼んで本文だけを返す message を使う。識別子で選んだ client の本文は clientMessageInLoop が返す。
func (h *harness) messageInLoop() ui.Message { return h.e.message }

// setMessageInLoop は、読み込んでいる client のメッセージの行を、色の種類と右に寄せる文字列も含めて m に置き換える。呼ぶ goroutine は cur と同じである。
func (h *harness) setMessageInLoop(m ui.Message) { h.e.message = m }

// clearMessageTextInLoop は、メッセージの行の本文だけを空にし、色の種類と右に寄せる文字列を残す。呼ぶ goroutine は cur と同じである。
func (h *harness) clearMessageTextInLoop() {
	m := h.messageInLoop()
	m.Text = ""
	h.setMessageInLoop(m)
}

func (h *harness) text() string {
	var s string
	h.e.do(func() { s = h.cur().buf.Text() })
	return s
}

// message は、読み込んでいる client のメッセージの行の本文を返す。
// 中で do を呼ぶので、イベントループの外（テストの goroutine）で呼ぶ。do か eventually に渡す関数の中では、messageInLoop を使う。
func (h *harness) message() string {
	var s string
	h.e.do(func() { s = h.e.message.Text })
	return s
}

// waitPopupOpened は、fake.popup が popup/open の応答の後に出す "opened <view> err=<nil>" を、イベントループが処理するまで待つ。
// fake.popup はこの知らせを popup/open の応答を待つ goroutine から出すので、負荷で遅れると、利用者の操作の知らせ（OnView）の後に届き、
// そのメッセージを上書きする。waitMessage はいまのメッセージだけを見るので、上書きされると待ちきれなくなる（#313）。
// ポップアップの操作を waitMessage で確かめるテストは、開いた後にこれを呼んでから操作する。
func (h *harness) waitPopupOpened(view uint64) {
	h.t.Helper()
	h.waitShown(fmt.Sprintf("opened %d err=<nil>", view))
}

// waitPaneOpened は、fake.pane が pane/open の応答の後に出す "pane <view> err=<nil>" を、イベントループが処理するまで待つ。
// waitPopupOpened と同じ理由で、ペインの操作を waitMessage で確かめるテストは、開いた後にこれを呼んでから操作する（#313）。
func (h *harness) waitPaneOpened(view uint64) {
	h.t.Helper()
	h.waitShown(fmt.Sprintf("pane %d err=<nil>", view))
}

// waitShown は、text と同じメッセージがメッセージの履歴に入るまで待つ。
func (h *harness) waitShown(text string) {
	h.t.Helper()
	h.eventually(text, func() bool {
		return slices.ContainsFunc(h.e.msgHistory, func(m ui.Message) bool { return m.Text == text })
	})
}

func (h *harness) state(id string) exthost.State {
	st, _ := h.e.host.State(id)
	return st
}

func durationPtr(d time.Duration) *time.Duration { return &d }
