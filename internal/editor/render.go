package editor

import (
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/piplupflipper/vi-imitation/internal/command"
	"github.com/piplupflipper/vi-imitation/internal/command/target"
	"github.com/piplupflipper/vi-imitation/internal/option"
	"github.com/piplupflipper/vi-imitation/internal/pattern"
	"github.com/piplupflipper/vi-imitation/internal/ui"
)

// uiMode は、command のモードを描画のモードにする。
func uiMode(m command.Mode) ui.Mode {
	switch m {
	case command.ModeInsert:
		return ui.ModeInsert
	case command.ModeVisual:
		return ui.ModeVisual
	case command.ModeVisualLine:
		return ui.ModeVisualLine
	case command.ModeCommandLine:
		return ui.ModeCommandLine
	case command.ModeNormal:
	}
	return ui.ModeNormal
}

// frame は、カーソルのあるバッファの状態と表示のデータから、描画の入力を作る。
// コマンドラインの行には、確認の問い、選択肢の問い、メッセージの順に、最初にあるものを出す。
// 問いが無ければ、ポップアップを浮かべる。問いもポップアップもメッセージも無く、ノーマルモードで
// キーの列の途中でなければ、カーソルの行の診断の本文をメッセージの行に出す（cursorDiagnostic）。
// ただし、診断をポップアップに出す設定（diagnostic.popup）なら出さない（diagpopup.go。FR-171）。
//
// フォーカスのあるポップアップがあれば、バッファの表示領域には開いたときのタブ（tab）を描き、
// ステータス行、モード、コマンドラインは、キーを受けるポップアップのバッファ（cur）のものを出す。
// タブ文字の幅（ui.Frame.TabStop）は、描くたびに、表示領域に描くバッファの設定の今の値（tab.width）を読む（FR-161）。
//
// req: FR-161, FR-171
//
// 行番号の列（ui.Frame.LineNumbers）は詰めない。出すのは client の画面のバッファの表示領域だけなので、
// その画面を描く renderView の 1 か所で詰める（bufferFrame）。frame を元に作る部品の client の画面（popupComponentFrame）には、
// 消し忘れても行番号が載らない（PR #272 のレビューの必須 1）。
func (e *Editor) frame() *ui.Frame {
	bs := e.tab()
	cur := e.cur
	st := cur.state
	f := &ui.Frame{
		Text:             bs.buf,
		LineLayout:       e.lineLayout(bs, false), // 空白の記号を描くかは bufferFrame が決め直す
		Margins:          e.marginsFor(bs.state),
		Name:             bufferTitle(cur.bufferState),
		Modified:         cur.buf.Modified(),
		ReadOnly:         cur.buf.ReadOnly(),
		FileType:         cur.fileType(),
		Mode:             uiMode(st.Mode()),
		Cursor:           bs.state.Cursor(),
		CommandLine:      st.CommandLine(),
		CommandLineType:  st.CommandLineType(),
		Completion:       e.here().wildMenuFrame(cur.bufferState),
		InsertCompletion: e.here().uiInsertMenu(),
		CommandLinePopup: e.cmdlinePopup(),
		Input:            stateInput(st),
		Recording:        st.Recording(),
		Message:          e.message,
		Decorations:      bs.shownDecorations(bs.inInsert()),
		Diagnostics:      bs.uiDiagnostics(),
		Signs:            bs.uiSigns(),
		Gutter:           bs.uiGutter(),
		Tabs:             e.uiTabs(),
		Diff:             e.uiDiff(bs.bufferState),
		ExtParts:         e.statusParts.contents,
	}
	f.InsertCompletionDoc = e.here().uiInsertDoc() // 補完の候補の説明の窓（FR-427）
	f.Signature = e.here().uiSignature()           // シグネチャの窓（FR-428）
	f.HitEnter = e.hitEnter()
	f.OperatorPending = st.Mode() == command.ModeNormal && st.Pending()
	// ビジュアルモードから / か ? で打っている間も選択を出し、打つたびの検索の一致まで広げる（command.State.ShownSelection。FR-153）。
	if start, end, linewise, ok := st.ShownSelection(); ok && cur == bs {
		f.Selection = ui.Selection{Active: true, Start: start, End: end, Linewise: linewise}
	}
	// 問いは、問いを出した client の画面にだけ出す（clients.go の doc）。
	question := e.showsQuestion()
	switch {
	case question && e.confirming.ex != nil:
		f.Message = ui.Message{Text: e.confirming.ex.Prompt, Level: ui.MessageWarning}
	case question && e.confirming.prompt != nil:
		f.Message = ui.Message{Text: e.confirming.prompt.text, Level: ui.MessageWarning}
	case question && e.activeChoice() != nil && e.extAsk.choices[0].input != nil:
		// 1 行の入力の問い（input/ask。FR-275）は、コマンドラインの行か画面の上のポップアップに出す（ui の drawInput）。
		// 本体の入力欄（stateInput）を出している間に届いたら、拡張機能の問いを先に出す（キーも問いが先に受ける）。
		f.Input = e.uiInput()
	case question && e.activeChoice() != nil:
		f.Choice = e.uiChoice()
		f.List = e.uiRegList()
	case !question && (e.asking() || e.activeChoice() != nil):
		// 問いの間は、このペインのキーを処理せずに待たせるので、その理由を出す（PR #223 のレビューの推奨 2）。
		q := e.asker
		if q == nil {
			q = e.op
		}
		f.Message = ui.Message{Text: fmt.Sprintf("client %d の問いの答えを待っています（答えるまで、このペインのキーは処理しません）", q.info.ID), Level: ui.MessageWarning}
	case e.regList != nil:
		f.List = e.uiRegList()
	case e.float != nil:
		if e.float.remote == nil && !e.float.awaitRemote {
			// 部品の client が描くポップアップ（端末多重化ソフトのポップアップの中。component.go）は、この画面には描かない。
			// 部品の client が繋ぐのを待っている間（awaitRemote。herdr app）も描かない（画面の中に描いてから窓へ移るちらつきを出さない）。
			f.Float = e.floatFrame(e.float)
		}
	case f.Message.Text == "" && st.Mode() == command.ModeNormal && !st.Pending() && !e.wantsDiagnosticPopup():
		// 他に出すものが無ければ、カーソルの行の診断の本文を出す。
		// 診断をポップアップに出す設定（diagnostic.popup）なら、Neovim の open_float と同じく、メッセージの行には出さない（FR-171）。
		if m, ok := bs.cursorDiagnostic(toExtPos(st.Cursor())); ok {
			f.Message = m
		}
	}
	return f
}

// stateInput は、State が 1 行の文字列を聞く入力欄（囲みの関数名と文字列。command.State.InputPrompt）を出しているなら、
// その描画の入力を返す。拡張機能の 1 行の入力の問い（input/ask）と同じ形で描く。出していなければ nil である。
//
// req: FR-488
func stateInput(st *command.State) *ui.Input {
	prompt, ok := st.InputPrompt()
	if !ok {
		return nil
	}
	text := st.CommandLine()
	return &ui.Input{Prompt: prompt, Text: text, Cursor: len(text)}
}

// bufferFrame は、client の画面（バッファの表示領域のある画面）の描画の入力を作る。frame に行番号の列の出し方、検索の一致のパターン、
// 一時的な色付け（タブのバッファのものなら。flashHighlights。FR-140）を足したものである。
// 行番号を出すかは、この 1 か所で決める。部品の client の画面の Frame は、ここを通らないので行番号が載らない。
// ポップアップの窓の中の入力（ui.Content）は、行番号の列の出し方を持たない。
// / か ? でパターンを打っている間は、打つたびの検索で出す一致を足す（incSearchFrame。FR-153）。
//
// 行を折り返すか（ui.Frame.Wrap）も、描くたびに設定の今の値（lineWrap.enabled）から詰める（FR-156）。
// 行の文字の並べ方（ui.Frame.LineLayout。タブ文字の幅と、空白の記号を描くか）は、gj と gk と望みの列と同じ lineLayout で作る（FR-170）。
// 行番号の列と同じく、空白の記号を描くのは client の画面のバッファの表示領域だけである（ポップアップとプレビューの中には描かない）。
// 拡張機能の進み具合（uiProgress。FR-178）と、右端のスクロールバーと印（uiScrollbar。FR-186、FR-187）と、
// 起動の案内（uiIntro。FR-205、FR-207）と、拡張機能の窓の上端の帯（uiBand。FR-237）も、この画面にだけ重ねる。
// 折りたたみ（shownFolds。FR-465）も、この画面でだけ使う。
//
// req: FR-135, FR-140, FR-153, FR-156, FR-170, FR-178, FR-186, FR-205, FR-237, FR-465
func (e *Editor) bufferFrame() *ui.Frame {
	f := e.frame()
	f.LineNumbers = e.uiLineNumbers()
	f.Wrap = e.lineWrap()
	bs := e.tab()
	f.LineLayout = e.lineLayout(bs, true)
	f.Virtual = e.flashGhosts(bs.bufferState, f.Virtual) // 消した囲み（FR-489）
	f.Folds = bs.shownFolds()
	f.Search = e.uiSearch()
	f.Highlights = append(bs.snippetHighlights(), e.flashHighlights(bs.bufferState)...) // 選んだ状態の既定の文字列（FR-494）
	f.Progress = e.uiProgress()
	f.Scrollbar = e.uiScrollbar(bs.bufferState, f.Search)
	f.Intro = e.uiIntro()
	f.Band = e.uiBand(bs.bufferState)
	e.here().incSearchFrame(f)
	return f
}

// uiSearch は、検索の一致に色を付けるパターンを、エディタ全体の設定の今の値（search.highlight）と直前の検索のパターンから作る（FR-137）。
// 色を付けないとき（設定が false、:search.clearHighlight で消した、パターンが無い、パターンが正しくない）は nil を返す。
// 描くたびに読むので、:set hlsearch、/、*、:nohlsearch の後に呼ぶ処理は無い（基本設計 7.3）。
// 色を付けるのは、行番号の列と同じく client の画面のバッファの表示領域だけである（bufferFrame）。
//
// 直前の検索は全ての State で共有する（e.shared）ので、カーソルのあるバッファの State から読む。設定もエディタ全体に 1 つの項目である。
// 別の client で検索した直後でも、この client の画面に同じパターンの色が付く（Vim で窓をまたいで同じ色が付くのと同じ）。
// この client で / か ? を打っている間は、直前の検索のパターンの代わりに、打つたびの検索のパターンを使う（incSearchPattern。FR-153）。
//
// 大文字と小文字を区別するかも、描くたびに設定の今の値で決まる（command.State.HighlightPattern）。
// スクロールバーの印（searchScrollbarMarks）も、ここで返した正規表現で作る。
//
// req: FR-137, FR-138, FR-153, FR-475
func (e *Editor) uiSearch() *regexp.Regexp {
	if !e.options.Get(option.SearchHighlight).Bool() {
		return nil
	}
	if e.cur == nil {
		return nil
	}
	sr := e.cur.state.HighlightPattern(e.options.Revision(option.SearchHighlight))
	if inc, ok := e.here().incSearchPattern(); ok {
		sr = inc
	}
	if sr.Pattern == "" {
		return nil
	}
	if c := &e.searchRegexp; c.pattern != sr.Pattern || c.ignoreCase != sr.IgnoreCase {
		// 描くたびにコンパイルしないよう、直前のパターンの結果を覚えておく。正しくないパターンは nil を覚える。
		re, err := pattern.Compile(sr.Pattern, sr.IgnoreCase)
		if err != nil {
			re = nil
		}
		c.pattern, c.ignoreCase, c.re = sr.Pattern, sr.IgnoreCase, re
	}
	return e.searchRegexp.re
}

// searchRegexp は、uiSearch がコンパイルした直前のパターンと、大文字と小文字を区別しなかったかと、その結果である。
type searchRegexp struct {
	pattern    string
	ignoreCase bool
	re         *regexp.Regexp
}

// uiLineNumbers は、行番号の列の出し方を、エディタ全体の設定の今の値（lineNumber.show と lineNumber.minWidth）から作る（FR-135、FR-136）。
// 描くたびに読むので、:set number などで値を変えたときに呼ぶ処理は無い（基本設計 7.3）。
// 使うのは bufferFrame だけである。
//
// req: FR-135
func (e *Editor) uiLineNumbers() ui.LineNumbers {
	return ui.LineNumbers{
		Show:     e.options.Get(option.LineNumberShow).Bool(),
		MinWidth: e.options.Get(option.LineNumberMinWidth).Int(),
	}
}

// margins は、カーソルの上下と左右に残す余白を、エディタ全体の設定の今の値（scroll.margin、scroll.sideMargin）から作る（FR-174）。
// 描くたびに読むので、:set scrolloff= などで値を変えたときに呼ぶ処理は無い（基本設計 7.3）。
// client の画面のバッファ（frame）の ui.Frame と、ポップアップの中のバッファ（floatFrame）とプレビューの中身（uiPreview）の ui.Content に詰める。
// ファインダーの一覧（fzf に当たる部品）には詰めない。スクロールの操作（internal/command）は、同じ設定を State の設定の口から読む。
//
// req: FR-174
func (e *Editor) margins() ui.Margins {
	return ui.Margins{
		Rows:    e.options.Get(option.ScrollMargin).Int(),
		Columns: e.options.Get(option.ScrollSideMargin).Int(),
	}
}

// marginsFor は、State st の表示領域に詰める余白を返す。マウスでドラッグして選んでいる間（command.State.MouseDragging）は、
// Neovim 0.12.5 と同じく上下の余白を残さない（ドラッグの位置が表示領域の端の行でも、表示領域を送らない。FR-183）。
//
// req: FR-174, FR-183
func (e *Editor) marginsFor(st *command.State) ui.Margins {
	m := e.margins()
	if st != nil && st.MouseDragging() {
		m.Rows = 0
	}
	return m
}

// lineWrap は、長い行を折り返して描くかを、エディタ全体の設定の今の値（lineWrap.enabled）から返す（FR-156）。
// 描くたびと、gj と gk で見た目の行を数えるたびに読むので、:set wrap などで値を変えたときに呼ぶ処理は無い（基本設計 7.3）。
// 使うのは、client の画面のバッファの表示領域（bufferFrame）と、ポップアップのプレビューの中身（floatFrame）と、
// 書き足すテキストと入力の行の組の出力（syncConsoleWrap。FR-503）と、screenLines である。
// ホバーとヘルプのポップアップは、窓の幅で折り返してからバッファにする（今のまま）ので、ここを読まない。
// 拡張機能が中央に出したテキストのポップアップ（floatState.wrap）は、設定に依らずに折り返す。
func (e *Editor) lineWrap() bool {
	return e.options.Get(option.LineWrapEnabled).Bool()
}

// lineLayout は、バッファ bs の行の文字の並べ方（ui.LineLayout）を、設定の今の値（tab.width と whitespace.show）から作る。
// onScreen は、client の画面のバッファの表示領域に描く（または、そこに描くバッファの列を数える）かである。
// 描画（frame、bufferFrame、ポップアップとプレビューの中身の ui.Content）、gj と gk（screenLines）、望みの列（wrapColumns）は、どれもこの 1 か所で作るので、
// 並べ方に項目を足しても、描き方と列の数え方が食い違わない（PR #334 のレビューの推奨 3 と再レビューの推奨）。
// 描くたびと、列を数えるたびに読むので、:set list や :set tabstop= で値を変えたときに呼ぶ処理は無い（基本設計 7.3）。
//
// 空白の記号を描くのは client の画面のバッファの表示領域（onScreen）だけで、ポップアップとプレビューの中のバッファには描かない（FR-170）。
// プレビューに開いているバッファを出すときも、そのバッファの State の表示領域でなく、描く先（プレビュー）で決める。
// 記号を描くときは、タブ文字の上のカーソルの列と望みの列が、タブの最初の列になる（ui.Columns の doc）。
//
// 拡張機能の仮想テキスト（virtualText/set。FR-231）も、空白の記号と同じく client の画面のバッファの表示領域にだけ描き、
// その表示領域の State の列だけを仮想テキストの列で数える（ポップアップとプレビューの中には描かない。FR-234）。
//
// 拡張機能が隠した範囲（conceal/set。FR-367）も、仮想テキストと同じく client の画面のバッファの表示領域でだけ隠す。
// 拡張機能の折り返さない塊（noWrap/set。FR-388）も、client の画面のバッファの表示領域でだけ使う（ポップアップとプレビューの中身は塊も折り返す）。
// どれも、バッファの窓がインサートモードなら、インサートモードの窓で描かない一覧を除いた表を使う（hidemode.go。FR-382）。
//
// req: FR-161, FR-170, FR-234, FR-367, FR-382, FR-388
func (e *Editor) lineLayout(bs *bufView, onScreen bool) ui.LineLayout {
	l := e.partLayout(bs.bufferState)
	if onScreen {
		insert := bs.inInsert()
		l.Whitespace = e.options.Get(option.WhitespaceShow).Bool()
		l.Virtual = bs.shownVirtual(insert)
		l.Conceal = bs.shownConceals(insert)
		l.NoWrap = bs.shownNoWraps(insert)
	}
	return l
}

// partLayout は、lineLayout の onScreen が false のときの並べ方を返す。プレビューに出す開いているバッファは、表示が無いことがあるので、
// 表示でなくバッファから作る。
func (e *Editor) partLayout(bs *bufferState) ui.LineLayout {
	return ui.LineLayout{
		TabStop: bs.tabWidth(),
		// 単語の切れ目での折り返し（FR-385）は折り返し方の設定なので、プレビューの中身も本文と同じ値で切る（lineWrap.enabled と同じ）。
		WordBreak: e.options.Get(option.LineWrapWordBreak).Bool(),
	}
}

// screenLines は、行を折り返して描くときの見た目の行の数え方（command.State.ScreenLines。gj と gk、ページ単位のスクロール）を、
// 表示を描く描画の部品（bufView.renderer）につなぐ口である（FR-157）。折り返して数えるかは、描き方と同じく表示の置き場所で決まる
// （bufView.wraps）。
// 表示領域の幅は、その描画の部品の直前の描画の本文の幅で、まだ描いていない（幅が 0）なら折り返さないとして数える。
//
// 同じ口で、State の望みの列の数え方（command.State.Columns。wrapColumns）も、折り返して数えるときは描画と同じ列（ui.WrapLines）にする。
// Vim も 'wrap' のときは、j と k の望みの列（curswant）を、全角文字を送った ">" の列を含む列で数える。
//
// タブ文字の幅は、どちらの数え方も、State のバッファ（bs）の設定の今の値（tab.width。FR-161）で数える。描画（Frame.TabStop）と同じ値である。
type screenLines struct {
	e  *Editor
	bs *bufView
}

// lines は、折り返して数えるなら、その数え方を ok を true にして返す。
//
// req: FR-161, FR-503
func (s screenLines) lines() (l ui.WrapLines, ok bool) {
	if !s.bs.wraps(s.e) {
		return l, false
	}
	r := s.bs.renderer()
	if r == nil || r.TextWidth() <= 0 {
		return l, false
	}
	return r.WrapLines(s.e.lineLayout(s.bs, s.bs.onScreen())), true
}

// Wrap は、行を折り返して数えるかを返す。
func (s screenLines) Wrap() bool {
	_, ok := s.lines()
	return ok
}

// Width は、ui.WrapLines.Width である。
func (s screenLines) Width() int {
	l, _ := s.lines()
	return l.Width()
}

// BreakWidth は、ui.WrapLines.BreakWidth である。
func (s screenLines) BreakWidth() int {
	l, _ := s.lines()
	return l.BreakWidth()
}

// Rows は、ui.WrapLines.Rows である。
func (s screenLines) Rows(n int, line string) int {
	l, _ := s.lines()
	return l.Rows(n, line)
}

// wrapColumns は、State の望みの列の数え方（command.State.Columns）である。行を折り返して数えるとき（screenLines）は
// 描画と同じ列（ui.WrapLines の Column と ByteAt）で、そうでなければ行の先頭からの表示の列（ui.Columns）で数える。
// どちらも、タブ文字の幅は State のバッファの今の tab.width で数える（FR-161）。
type wrapColumns struct {
	sl screenLines
}

// plain は、行を折り返さないときの数え方を返す。
func (c wrapColumns) plain() ui.Columns {
	cols := ui.Columns{LineLayout: c.sl.e.lineLayout(c.sl.bs, c.sl.bs.onScreen())}
	if r := c.sl.e.renderer; r != nil {
		cols.Symbols = r.Symbols
	}
	return cols
}

// Column は、target.Columns の Column である。
//
// req: FR-161
func (c wrapColumns) Column(n int, line string, byteOff int) int {
	if l, ok := c.sl.lines(); ok {
		return l.Column(n, line, byteOff)
	}
	return c.plain().Column(n, line, byteOff)
}

// ByteAt は、target.Columns の ByteAt である。
func (c wrapColumns) ByteAt(n int, line string, col int) int {
	if l, ok := c.sl.lines(); ok {
		return l.ByteAt(n, line, col)
	}
	return c.plain().ByteAt(n, line, col)
}

// hitEnter は、読み込んでいる client が、hit-enter の問いを出しているかを返す（hitEnterOn）。
func (e *Editor) hitEnter() bool { return e.hitEnterOn(e.viewFields) }

// hitEnterOn は、画面の状態が v の client が、改行を含むメッセージを出していて、Vim の hit-enter の問いと同じくキーを待っているかを返す。
// 待っている間は、メッセージの下に問いを出してカーソルをその末尾に置き（ui.Frame.HitEnter）、<CR> と <Space> はメッセージを消すだけにする（handleKey）。
// 確認の問いと選択肢の問いを出している間と、コマンドラインモード（コマンドラインの行にメッセージを出さない）では待たない。
// モードは問わない。インサートモードの間に拡張機能のメッセージが届いても待つ（Vim も、インサートモードの間に出た複数行のメッセージで hit-enter の問いを出す）。
func (e *Editor) hitEnterOn(v *viewFields) bool {
	return !e.asking() && e.activeChoice() == nil && v.cur.state.Mode() != command.ModeCommandLine &&
		strings.Contains(strings.TrimRight(v.message.Text, "\n"), "\n")
}

// viewport は、表示 v の表示領域（v を描く ui.Renderer の縦のスクロールの位置）を、command.State のスクロールの操作
// （<C-e>、<C-d>、<C-f>、zt など。FR-173）へ渡す口である（command.Viewport）。
//
// 描く先の ui.Renderer は、使うたびに v の置き場所から求める（bufView.renderer）。表示がタブ、ポップアップ、ペインの間で移っても、
// State に入れ直す要は無い。部品の窓をまだ描いていなければ、1 行の表示領域として扱う。
type viewport struct{ v *bufView }

// Top は、表示領域の最初の行を返す。
func (p viewport) Top() int {
	if r := p.v.renderer(); r != nil {
		return r.Top()
	}
	return 0
}

// Skip は、最初の行の上に隠している見た目の行の数を返す。
func (p viewport) Skip() int {
	if r := p.v.renderer(); r != nil {
		return r.Skip()
	}
	return 0
}

// Rows は、表示領域の行数を返す。直前の描画で、ステータス行とコマンドラインの行を除いた行数である。
// 画面の大きさがまだ届いていないとき（0 行）も、1 行として扱う。
func (p viewport) Rows() int {
	if r := p.v.renderer(); r != nil {
		return max(r.TextRows(), 1)
	}
	return 1
}

// SetView は、command.Viewport の SetView である。hold が負なら、次の描画でカーソルに合わせて決め直す（ui.Renderer.SetScrollHeld）。
func (p viewport) SetView(top, skip, hold int) {
	if r := p.v.renderer(); r != nil {
		r.SetScrollHeld(top, skip, hold)
	}
}

// SmoothScroll は、command.SmoothViewport の SmoothScroll である。書き足すテキストと入力の行の組の出力だけを、見た目の行の単位で送る（FR-503）。
func (p viewport) SmoothScroll() bool {
	switch p.v.place {
	case atShrunk, atFloat, atPane:
		return p.v.part.output
	case atTab, atPreview, atNowhere:
	}
	return false
}

// Left は、command.HorizontalViewport の Left である（ホイールの横のスクロール。FR-182）。
// 横の位置を持つのは client の画面の表示領域だけで、部品の中では、列数（Columns）を 0 にして横のスクロールを何もしない操作にする。
func (p viewport) Left() int {
	if p.v.onScreen() {
		return p.v.renderer().Left()
	}
	return 0
}

// Columns は、command.HorizontalViewport の Columns である。直前の描画の本文の列数で、部品の中では 0 である。
func (p viewport) Columns() int {
	if p.v.onScreen() {
		return p.v.renderer().TextWidth()
	}
	return 0
}

// SetLeft は、command.HorizontalViewport の SetLeft である。
func (p viewport) SetLeft(left int) {
	if p.v.onScreen() {
		p.v.renderer().SetLeft(left)
	}
}

// NoWrapBlock は、command.NoWrapViewport の NoWrapBlock である（折り返さない塊の上の横のホイール。FR-389）。
// 直前の描画の塊で答える。部品の中では、塊は無いと答える。
func (p viewport) NoWrapBlock(line int) (start, end, left int, ok bool) {
	if p.v.onScreen() {
		return p.v.renderer().NoWrapBlock(line)
	}
	return 0, 0, 0, false
}

// SetNoWrapLeft は、command.NoWrapViewport の SetNoWrapLeft である。
func (p viewport) SetNoWrapLeft(line, left int) {
	if p.v.onScreen() {
		p.v.renderer().SetNoWrapLeft(line, left)
	}
}

// NoWrapColumns は、command.NoWrapViewport の NoWrapColumns である。直前の描画の行の並べ方で、行の先頭から数える。
func (p viewport) NoWrapColumns() target.Columns { return noWrapColumns{r: p.v.renderer()} }

// noWrapColumns は、折り返さない塊の行の列を行の先頭から数える数え方（target.Columns）である（ui.Renderer の NoWrapColumn と NoWrapByteAt）。
type noWrapColumns struct{ r *ui.Renderer }

// Column は、target.Columns の Column である。
func (c noWrapColumns) Column(n int, line string, byteOff int) int {
	return c.r.NoWrapColumn(n, line, byteOff)
}

// ByteAt は、target.Columns の ByteAt である。
func (c noWrapColumns) ByteAt(n int, line string, col int) int { return c.r.NoWrapByteAt(n, line, col) }

// render は、繋いでいるすべての client の画面を描いて、それぞれの端末へ出す。
// 描き終えたら、読み込む client を描く前のものに戻す。
// 見比べている組は、描く前に差分の計算し直しを始め、描いた後に両側のスクロールをそろえる（diff.go）。
// 描いた後に、窓の変化を拡張機能へ知らせる（window.go の notifyWindows。FR-235）。
func (e *Editor) render() {
	e.syncAsker()
	e.refreshDiffs()
	e.settleDiffCursors()
	e.eachView(func(*clientView) {
		e.dropWriteHint()
		e.expireFloat()
		e.notifyPaneTabs()
		e.syncPreviews()
		e.here().syncHelp()
		// 打つたびの検索（FR-153）は、描く前に問いを読んで検索を始め、画面の位置を決め直す。
		e.here().syncIncSearch()
		e.renderView()
		e.renderComponents()
		if e.settleConsoleTails() {
			// 窓が低くなるか狭くなって、追従しているカーソルと末尾が同時に入らなかった（consolewrap.go）。末尾へ移して描き直す。
			e.renderView()
			e.renderComponents()
		}
	})
	e.syncDiffScroll()
	e.notifyWindows()
}

// renderView は、読み込んでいる client の画面を描いて端末へ出す。
// 端末のフォーカスを失ったと知らされた client なら、ステータス行をフォーカスの無いものとして描く（focus.go。
// 通知を受けていなければ今までどおり）。
//
// req: FR-415, FR-416
func (e *Editor) renderView() {
	if e.cur == nil || e.quit || e.renderer.Width <= 0 || e.renderer.Height <= 0 {
		return
	}
	// 画面の中に描くプレビュー付きの一覧は、この画面を数える（listkeystats.go。#491）。
	var listF *floatState
	start := time.Time{}
	if f := e.float; f != nil && f.remote == nil && f.stats != nil {
		listF, start = f, e.now()
	}
	f := e.bufferFrame()
	// 端末のフォーカスを失ったと知らされた client の画面は、ステータス行を statuslinenc の色にし、モードの名前を出さない（focus.go。FR-415）。
	f.Unfocused = e.view != nil && e.view.focus.lost()
	scr := e.renderer.Render(f)
	// 端末にマウスの報告を求めるかは、描くたびに設定の今の値で決める（FR-180。:option.set の後の次の描画から効く）。
	// herdr app の :terminal.popup の中継へ生の入力を回している間は、この client の端末のマウスの報告を止める（#517。FR-356）。
	// 下のペインの座標の報告が、中継の先のコマンドに届かないようにする。中継が切れたら、設定どおりに戻る。
	scr.Mouse = e.mouseEnabled() && (e.view == nil || e.view.popupRelay.Load() == nil)
	if err := e.drawListFrame(e.term, scr, listF, start); err != nil {
		e.log.Error("描画に失敗", "err", err)
	}
}
