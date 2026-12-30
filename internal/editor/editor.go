package editor

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"sync/atomic"
	"time"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/internal/buffer"
	"github.com/piplupflipper/vi-imitation/internal/command"
	"github.com/piplupflipper/vi-imitation/internal/command/ex"
	"github.com/piplupflipper/vi-imitation/internal/command/target"
	"github.com/piplupflipper/vi-imitation/internal/config"
	"github.com/piplupflipper/vi-imitation/internal/editcmd"
	"github.com/piplupflipper/vi-imitation/internal/editorconfig"
	"github.com/piplupflipper/vi-imitation/internal/exthost"
	"github.com/piplupflipper/vi-imitation/internal/fold"
	"github.com/piplupflipper/vi-imitation/internal/input"
	"github.com/piplupflipper/vi-imitation/internal/option"
	"github.com/piplupflipper/vi-imitation/internal/ui"
)

// 設定の既定値（仮）。
const (
	// DefaultSyncTimeout は、キー入力ごとに結果が要る問い合わせの期限の既定値である（FR-17）。
	// 既定値は #43 の裁定 1-a で 100 ms に決まった（段階 1 の計測からの提案値。PR #37）。
	DefaultSyncTimeout = 100 * time.Millisecond
	// DefaultStartSyncTimeout は、起動を含む問い合わせ（拡張機能が未起動か起動中のときの問い合わせ）の期限の既定値（仮）である（基本設計 5.2）。
	// #43 の裁定 1-b で、起動を含む問い合わせだけ別の長い期限を使うことに決まった。
	// 段階 1 の計測では、起動から最初の応答まで 10 万行で 43〜56 ms、100 万行で 411〜547 ms だったので、仮に 1 秒にした。
	DefaultStartSyncTimeout = time.Second
	// DefaultKeyTimeout は、曖昧なキーの列（利用者のキーマップの接頭辞、本体の y と拡張機能の ys）を確定させるまでの待ち時間である。
	// Vim の 'timeoutlen' の既定と同じ 1000 ms にした。
	DefaultKeyTimeout = time.Second
	// maxHistory は、診断と印をずらすために、バッファごとに覚えておく直近の変更の数である（基本設計 6.7。仮に 100）。
	maxHistory = 100
)

// interruptKey は、中断のキー（<C-c>）である。
// マクロの再生と拡張機能の応答の待ちを止める。それ以外のときは <Esc> として扱う。
// 端末の側は、このキーを特別に扱わずに TermEvent で送ればよい。
var interruptKey = editcmd.Key{Code: editcmd.CodeRune, Rune: 'c', Mod: editcmd.ModCtrl}

// ErrTerminalLost は、端末の入力（Terminal.Input）が閉じたので Run が終わったことを表す。
// :q で終わったときの nil と区別し、呼び出し側が未保存の変更の退避などを判断できるようにする。
var ErrTerminalLost = errors.New("editor: terminal input closed")

// Terminal は、端末の口である。端末の制御のライブラリ（#9 で裁定待ち）を包んだものを、呼び出し側が差し込む。
type Terminal interface {
	// Input は、キーとリサイズのイベントを届いた順に送るチャネルを返す。
	// 閉じると、Run は終わる（端末が失われた）。
	Input() <-chan TermEvent
	// Size は、端末の現在の列数と行数を返す。Run の始めに 1 回だけ呼ぶ。
	Size() (width, height int)
	// Draw は、画面の内容とカーソルを端末へ出す。前回との差分だけを書くのは実装の自由である。
	// Run の goroutine から呼ぶ。誤りはログに記録し、編集は続ける。
	// s の格子は描くたびに新しく作り、渡した後に変えない。実装は s を別の goroutine へ渡して後で出してもよい（internal/server）。
	Draw(s ui.Screen) error
	// SetClipboard は、text をホストのクリップボードへ送る（FR-56。実物の端末では OSC 52 の制御シーケンス）。
	// 端末の応答は待たない。Run の goroutine から呼ぶ。誤りはログに記録し、編集は続ける。
	SetClipboard(text string) error
}

// TermEvent は、端末からのイベント 1 件である。
type TermEvent struct {
	// Key は、押されたキーである。Resize が true か Paste が空でなければ読まない。
	Key editcmd.Key
	// Paste は、端末から貼り付けた（bracketed paste）テキストである。空でなければ、このイベントは貼り付けである。
	// 改行は "\n" にそろえ、"\n" と "\t" の他の制御文字を含まない形で渡す。
	// キーの列と違い、利用者のキーマップを通さず、ノーマルモードとビジュアルモードでもコマンドとして解釈しない（command.State.Paste）。
	Paste string
	// Resize は、端末の大きさが Width と Height に変わったことを表す。
	Resize        bool
	Width, Height int
	// MouseRow と MouseCol は、Key がマウスの出来事（editcmd.Key.IsMouse）のときの、この端末の画面の行と列（0 から数える）である（FR-184）。
	// 部品の client の端末なら、その部品の画面の座標である（mouse.go）。
	MouseRow, MouseCol int
	// Client は、このイベントを受けた client である（基本設計 2.1 の段階 3）。internal/server が接続ごとに割り当てる。
	// 今は編集の client が 1 つだけなので、イベントループは読まない。forwardInput がキーの列に積むときに捨て、大きさも 1 つに上書きする。
	// 2 段目以降の複数の client の issue で、キーの列、中断の印、キーの列の待ち、オペレーターの途中の状態を client ごとに分けるときに使う（基本設計 2.1、FR-62）。
	Client ClientID
	// Terminal は、端末を子プロセスへ渡した実行（TerminalHandover）の結果である。nil でなければ、このイベントはキーではない（handover.go）。
	// キーと同じ列で届けるので、結果より前に打ったキーは結果より前に、後に打ったキーは後に届く。
	Terminal *TerminalResult
	// Raw は、RawInputter.SetRawInput(true) の間に client の端末から読んだバイト列を、解読せずに持つ（#517）。
	// 空でなければ、このイベントは生の入力で、Key、Paste、Resize は読まない。herdr app の :terminal.popup の中継へ届ける（terminalpopup.go）。
	// UTF-8 とは限らないバイト列を string に入れる。
	Raw string
	// Focus は、このイベントがキーではなく、端末のフォーカスの通知（DECSET 1004 の CSI I と CSI O）であることを表す（FR-415）。
	// true なら Key、Paste、Resize、Raw は読まない。Focused は、フォーカスを得たなら true、失ったなら false である。
	// キーの列には積まず、端末ごとのフォーカスの状態（termFocus）だけを変える（focus.go）。
	Focus, Focused bool
}

// RawInputter は、端末から読んだ入力を解読せずに届けさせられる端末である（internal/server の client の端末。#517）。
type RawInputter interface {
	// RawInputs は、この client が生の入力を扱えるか（client が Hello で宣言したか）を返す。
	RawInputs() bool
	// SetRawInput は、on なら以後の入力を TermEvent.Raw で、off なら解読したキーで届けるよう頼む。待たない。
	SetRawInput(on bool)
}

// ClientID は、server に繋いだ client の識別子である。0 は「client を区別しない」（server を通さずに端末をつないだ場合）を表す。
type ClientID uint64

// Config は、エディタの設定である。ゼロ値の項目は既定値を使う。
// 設定ファイル（FR-40、FR-41）の読み込みは #9 の裁定の後に作り、読み込んだ値をこの形で渡す。
type Config struct {
	// Keymap は、利用者のキーマップ（基本設計 7 章の keymap）である。
	// モードの名前（"normal"、"visual"、"insert"、"commandLine"）から、キーの列の表記から展開するキーの列の表記への対応である。
	// 展開した列は、もう一度キーマップで展開しない（この点は Vim の noremap と同じ）。
	// ただし、展開した列は、KeymapActions を登録した後の操作の表で解釈するので、利用者が操作を割り当てたキーはその操作になる
	// （Vim の noremap は本体の既定の働きを使う。PR #258 のレビューの推奨 7）。
	// 拡張機能の起動を待たずに反映する（FR-41）。
	Keymap map[string]map[string]string
	// KeymapActions は、利用者のキーマップのうち、右辺に本体の操作の ID を書いた割り当て（{ "action": "<ID>" }。FR-126）である。
	// モードの名前（"normal"、"visual"、"insert"）から、キーの列の表記から操作の ID への対応である。
	// Keymap と違ってキーの列に展開せず、操作の表（input.Keymap）へ登録し、同じモードの同じキーの列の本体の既定の登録に勝つ
	// （applyKeymapActions）。使えない項目は捨て、起動後に設定の誤りとして知らせる。
	KeymapActions map[string]map[string]string
	// KeymapCommands は、利用者のキーマップのうち、右辺に Ex コマンドを書いた割り当て（{ "command": "<正規の名前>", "args": "<引数>" }。FR-154）である。
	// モードの名前（"normal"、"visual"、"insert"）から、キーの列の表記から Ex コマンドへの対応である。
	// KeymapActions と同じく操作の表へ登録し、キーで呼ばれると、コマンドラインを出さずに、コマンドラインで打ったときと同じ口で実行する。
	// 書ける名前は、本体の Ex コマンドの正規の名前と、Extensions が宣言した拡張機能のコマンドの ID である（別名は CommandAliases で引く）。
	// 使えない項目は捨て、起動後に設定の誤りとして知らせる（applyKeymapActions）。
	KeymapCommands map[string]map[string]config.KeymapCommand
	// Leader は、キーの表記の <Leader> に当たるキーの列の表記である（基本設計 7.2 の leader。FR-97）。
	// 空なら editcmd.DefaultLeader（<Space>）を使う。Keymap と、拡張機能の宣言の keys の <Leader> をこの値に置き換える。
	Leader string
	// SyncTimeout は、キー入力ごとに結果が要る問い合わせの期限（基本設計 7 章の syncTimeoutMs）である。
	// nil なら DefaultSyncTimeout を使う。0 は「待たない」（FR-18）。
	SyncTimeout *time.Duration
	// StartSyncTimeout は、キー入力ごとに結果が要る問い合わせのうち、起動を含むもの（問い合わせた時点で拡張機能が未起動か起動中）の期限である（基本設計 5.2）。
	// 0 以下なら DefaultStartSyncTimeout を使う。SyncTimeout より短ければ SyncTimeout を使う。
	// SyncTimeout が 0（待たない）のときと、マクロとドットリピートの再生中は使わない。
	StartSyncTimeout time.Duration
	// ReplayTimeout は、マクロとドットリピートの再生中に、拡張機能の応答を待つ上限である（FR-19 の「応答が無ければ」）。
	// 0 以下なら exthost の Config.SendTimeout を使う。
	ReplayTimeout time.Duration
	// KeyTimeout は、曖昧なキーの列を確定させるまでの待ち時間である。0 以下なら DefaultKeyTimeout を使う。
	KeyTimeout time.Duration
	// FileTypes は、ファイルの種類の対応表に足す項目である（基本設計 6.7 のファイルの種類の判定）。
	// キーは拡張子（".md"）かファイル名（"Makefile"）、値はファイルの種類の名前である。既定の表より優先する。
	FileTypes map[string]string
	// Options は、設定の項目（option の表。基本設計 7.3）の初めの値である（設定ファイルの最上位から読んだもの。config.Config.Options）。
	// 正規の名前から値への対応で、無い項目は表の既定値を使う。範囲がエディタ全体の項目はエディタの初めの値に、範囲がバッファごとの項目は
	// バッファを開くときの初めの値（options.go の optionLayers の 1 の段。FR-163）に使う。表に無い名前は使わない。
	Options map[string]option.Value
	// FileTypeOptions は、ファイルの種類の名前から、そのファイルの種類のバッファを開くときに当てる値への対応である
	// （設定ファイルの fileTypeOptions。config.Config.FileTypeOptions。options.go の optionLayers の 3 の段。FR-163）。
	FileTypeOptions map[string]map[string]option.Value
	// CommandAliases は、Ex コマンドの別名の表である（本体の別名に設定ファイルの commandAliases を足したもの。FR-150）。
	// 作るのは呼び出し側で、CommandAliases（この関数に Extensions と同じ定義を渡す）で作り、設定の別名を足してから入れる。
	// nil なら本体の別名だけを使う。
	CommandAliases *ex.Aliases
	// IncrementWords は、<C-a> と <C-x> で切り替える語の組である（設定ファイルの increment.words。config.Config.IncrementWords。FR-478）。
	// nil なら既定の組（true と false）を使い、空なら語を切り替えない。
	IncrementWords [][]string
	// Extensions は、拡張機能の定義（検査済みの宣言ファイル）の一覧である。宣言ファイルを探して読むのは呼び出し側である。
	Extensions []exthost.Spec
	// Host は、exthost.Host の設定である。
	Host exthost.Config
	// WorkDir は、相対パスを解決する作業ディレクトリである。空なら os.Getwd を使う。
	WorkDir string
	// MCPSocket は、すべての拡張機能へ環境変数 ext.EnvMCPSocket で渡す MCP のソケットのパスである（基本設計 6.2）。
	// 空なら、New が exthost.NewMCPSocket で起動ごとに一意なパスを決め、Close でそのディレクトリを消す。
	// 決められなければ、空の値を渡す（本体の環境の同じ名前の変数は引き継がない）。
	// 指定したパスは、呼び出し側が用意し、後始末する。
	// Host.SocketPath が空なら、このパスを入れる。起動の契機 socket の拡張機能があれば、本体はこのパスで起動時から待ち受け、
	// 待ち受けたソケットのファイルは Close で消す（exthost.Config.SocketPath）。
	MCPSocket string
	// StateDir は、状態のファイル（アンドゥの履歴とカーソルの位置。FR-165、FR-166）の置き場のディレクトリ
	// （$XDG_STATE_HOME/vi-imitation。config.StateDir）である。空なら、設定の undo.persist と cursor.restore によらず、読みも書きもしない。
	StateDir string
	// Now は、プレビュー付きの一覧のキーの集計（listkeystats.go。#491）が読む時計である。nil なら time.Now である。
	// テストが、キーの間隔を決めて集計を確かめるために差し替える。
	Now func() time.Time
	// Logger は、ログの記録先である。nil なら slog.Default() を使う。
	Logger *slog.Logger
	// OnPanic は、Editor が起こす goroutine（端末の入力の受け取り、色の表の作成）が panic したときに、
	// その goroutine の上で呼ぶ関数である。呼んだ後、同じ値で panic を続ける。nil なら何もしない。
	// Host.OnPanic が nil なら、exthost の goroutine にも同じ関数を使う。
	// 呼び出し側は、端末を元に戻す関数を渡す（基本設計 8 章、#114）。どの goroutine からも、何度呼ばれてもよい関数にする。
	// Run を呼ぶ goroutine（イベントループ）の panic は、Run の呼び出し側が recover で扱う。
	OnPanic func()
	// FixEndOfLine は、書き出すときに末尾の改行を補うかどうか（基本設計 4.1。Vim の 'fixendofline'）である。
	// 開くバッファすべてに buffer.Buffer.SetFixEndOfLine で設定する。nil なら既定の有効（true）である。
	FixEndOfLine *bool
	// ReadOnlyArgs は、Open で開くファイル（起動の引数のファイル）を、編集を禁止した状態で開くことを表す（起動のオプション -R。FR-119）。
	// :e などで後から開くファイルには効かない（基本設計 4.6）。
	ReadOnlyArgs bool
	// ReadOnlyPaths は、開いた時点で編集を禁止にするファイルの置き場所である（設定の readonlyPaths。FR-120）。
	// 各項目はディレクトリの絶対パスか、"/" を含まないディレクトリの名前（"node_modules"）で、照合の規則は underReadOnlyPath にある。
	ReadOnlyPaths []string
	// Snippets は、インサートモードの補完の候補に出すスニペットの JSON ファイルと、それを使うファイルの種類である（設定の snippets。
	// FR-492）。ファイルは、最初の画面を描いた後に読む（snippet.go の loadSnippets）。
	Snippets []config.SnippetSource
	// ColorScheme は、設定の colorscheme で選んだ配色の、色の名前から属性への対応（FR-125）である。
	// ui.DefaultTheme を名前ごとに置き換える（ui.Theme.WithColors）。nil なら配色を選んでいない。
	ColorScheme map[string]ui.Attr
	// Colors は、色の名前から属性への対応（設定の colors。FR-91）である。
	// ui.DefaultTheme に ColorScheme を重ねたものを、さらに名前ごとに置き換える（ui.Theme.WithColors）。
	Colors map[string]ui.Attr
	// Symbols は、記号の名前から描く文字列への対応（設定の symbols。FR-93）である。値は ui.CheckSymbol を通したものにする。
	Symbols ui.Symbols
	// Icons は、ファイルの種類のアイコンの表（設定の icons のうち表の項目。FR-152）である。ui.DefaultIcons を名前ごとに置き換える
	// （ui.Icons.With）。文字列は ui.CheckIcon を通したものにする。nil なら既定の表だけを使う。
	// アイコンを付けるかどうかは、設定の表の icons.show（option.IconsShow）で決める。
	Icons ui.Icons
	// StatusLine は、ステータス行に並べる部品の列（設定の statusline。FR-92）である。nil なら ui.DefaultStatusLine を使う。
	StatusLine *ui.StatusLine
	// TabLine は、タブの行を出す場合（設定の tabline.show。FR-62）である。ゼロ値は、タブが 1 つでも出す（ui.TabLineAlways。#215 のオーナーの裁定）。
	TabLine ui.TabLineMode
	// TabLineParts は、タブの行に並べる部品の列（設定の tabline の left と right。FR-92）である。nil なら ui.DefaultTabLineParts を使う。
	TabLineParts *ui.StatusLine
	// SplitPane は、:diffsplit（基本設計 6.8。FR-99）と :tab.split（FR-410）で、from のペインを分割し、新しいペインで file を開く
	// 編集の client を、このエディタの server に繋ぐ形で起動する関数である（internal/mux の Mux.SplitPane を包んだもの）。
	// dir は起動するディレクトリである。
	// file が空なら、ファイルを渡さずに起動する（拡張機能の diff/start と :tab.split。diffstart.go、tabsplit.go）。
	// 開く向きとフォーカスは opts による。見比べでは、右に開いたら新しいペインへフォーカスを移し、左に開いたら from のペインに残す
	// （diff/start で、タブでないバッファが見比べの左の側 A のとき左。#437）。:tab.split は、どの向きでも新しいペインへ移す。
	// 新しい client は、環境変数 EnvSplit に token を入れて起動する。client はそれを Hello の Env で知らせ、イベントループが待ちと照らし合わせる。
	// イベントループを止めないよう、別の goroutine で呼ぶ。nil なら :diffsplit と :tab.split は端末多重化ソフトの外として誤りにする。
	SplitPane func(from, file, dir, token string, opts SplitOptions) error
	// FocusPane は、別の編集の client のタブのファイルを開こうとしたときに、from のペインから pane のペインへ
	// フォーカスを移す関数である（FR-63。internal/mux の Mux.FocusPane を包んだもの）。ペインは ClientInfo.Pane である。
	// イベントループを止めないよう、別の goroutine で呼ぶ。nil なら移さず、メッセージだけを出す。
	FocusPane func(from, pane string) error
	// PaneFocused は、ペイン pane が利用者の見ているアクティブなペインかを返す関数である（internal/mux の Mux.PaneFocused を包んだもの）。
	// ペインの部品で選んだ後に元の client のペインへフォーカスを戻す前に、利用者がまだ部品のペインにいるかを確かめる（component.go）。
	// 別の goroutine で呼ぶ。nil なら戻さない。
	PaneFocused func(pane string) (bool, error)
	// OpenPopup は、中央のポップアップ（基本設計 1.4。FR-67）を、端末多重化ソフトのポップアップとして開き、その中で部品 view を描く
	// ポップアップの部品の client を、このエディタの server に繋ぐ形で起動する関数である（internal/mux の Mux.OpenPopup を包んだもの。component.go）。
	// from は元の client のペイン、dir は起動するディレクトリ、opts はポップアップの大きさである。部品の client が繋いだら、server が AttachComponent を呼ぶ。
	// イベントループを止めないよう、別の goroutine で呼ぶ。nil か、元の client のペインを知らないときは、編集の client の画面の中央に描く。
	// 誤りを返したら、誤りを元の client のメッセージの行に出し、編集の client の画面の中央に描く。
	OpenPopup func(from string, view uint64, dir string, opts PopupOptions) error
	// PopupScreenWidth は、元の client のペイン from の上に端末多重化ソフトのポップアップを出す端末の列数を返す関数である
	// （internal/mux の ScreenWidther を包んだもの。tmux の client_width）。OpenPopup の PopupOptions.Width の百分率はこの列数に対するもので、
	// プレビュー（FR-149）を出すかと、ポップアップの幅を、同じ列数から決めるのに使う（requestPopup）。
	// 別の goroutine で呼ぶ。nil か誤りなら、元の client の画面（ペイン）の幅で代える（herdr は端末の幅を返す口を持たない）。
	PopupScreenWidth func(from string) (int, error)
	// PaneFocusEvents は、端末多重化ソフトが中のペインへフォーカスの通知を送る設定（tmux の focus-events が on）かを返す関数である
	// （internal/mux の FocusEventer を包んだもの。#669。FR-417）。設定は読むだけで変えない。
	// pane/open でフォーカスを移さずにペインを開くときに、OpenPane を呼ぶ goroutine で 1 回だけ呼ぶ（打鍵と描画の経路では呼ばない）。
	// true なら、そのペインの部品の client の端末の初めの状態を「フォーカスを失った」にする（focus.go）。nil なら呼ばず、初めの状態を変えない。
	PaneFocusEvents func() bool
	// OpenPane は、拡張機能の pane/open（FR-115）で、from のペインを分割し、新しいペインで部品 view を描くペインの部品の client を
	// 起動する関数である（internal/mux の Mux.SplitPane を包んだもの。component.go）。使い方は OpenPopup と同じである。
	// nil か、元の client のペインを知らないときは、ペインに代えて中央のポップアップに出す（FR-123）。
	OpenPane func(from string, view uint64, dir string, opts PaneOptions) error
	// ResizePanes は、拡張機能の pane/resize（#736。FR-451）で、左から右へ隣り合って並ぶペイン panes の幅を変え、動かした後の各ペインの
	// 桁数を panes と同じ順で返す関数である（internal/mux の Resizer を包んだもの。paneresize.go）。境目を動かし終えてから戻るので、
	// 別の goroutine で呼ぶ。端末多重化ソフトが大きさを変えられなければ ErrResizeUnsupported を、並びや狙いが合わなければ
	// ErrResizeLayout を包んだ誤りを返す。nil なら、pane/resize を ext.ErrorCodePaneUnsupported の誤りで断る。
	ResizePanes func(panes []PaneResize) ([]int, error)
	// RunPopup は、:terminal.popup（FR-168）で、元の client のペイン from の上に端末多重化ソフトのポップアップを開き、
	// その中で argv を作業ディレクトリ dir で起動する関数である（internal/mux の Mux.OpenPopup を包んだもの。terminalpopup.go）。
	// コマンドが 0 で終わったらポップアップを閉じ、0 でなければ開いたまま残す（mux.PopupOptions.KeepOnFailure）。
	// 中のコマンドが起動したら、終わりを待たずに戻る。イベントループを止めないよう、別の goroutine で呼ぶ。
	// nil か、元の client のペインを知らない（端末多重化ソフトの外）ときは、:! と同じく端末を子プロセスへ渡して動かす。
	RunPopup func(from string, argv []string, dir string, opts PopupOptions) error
	// CloseRunPopup は、RunPopup がペイン from の上に開いたポップアップがまだ開いていれば、外から閉じる関数である
	// （internal/mux の Mux.ClosePopup を包んだもの）。-remote（FR-342）の編集の client が、自分のペインと同じペインの client
	// （ポップアップの下の client）にファイルを見せたときに、下の client を操作できるように呼ぶ。中のコマンドは終わる。
	// RunPopup が開いていないポップアップ（利用者が端末多重化ソフトの設定で開いたものなど）は閉じない。
	// イベントループを止めないよう、別の goroutine で呼ぶ。nil なら閉じない。
	CloseRunPopup func(from string) error
	// PopupEnv は、RunPopup で起動するコマンドの環境変数に足す "名前=値" の列である（FR-343。PopupOptions.Env）。
	// ポップアップの中の道具がエディタを呼ぶときに、-remote-tab（EDITOR、VISUAL。FR-355）と -remote（GIT_EDITOR）の vi-imitation を呼ぶように入れる。
	// 値は呼び出し側（cmd/vi-imitation）が本体の実行ファイルのパスから作る。
	PopupEnv []string
	// PopupReady は、元の client のペイン from の上に、端末多重化ソフトのポップアップ（OpenPopup と RunPopup）を今開けるかを返す関数である
	// （herdr app の mod がポップアップの依頼を知っているか。FR-326）。イベントループから呼ぶので、待たずに覚えている答えを返す。
	// false なら OpenPopup と RunPopup を呼ばず、それらが nil のときと同じく、中央のポップアップを編集の client の画面の中央に描き、
	// :terminal.popup を :! と同じく動かす。nil なら常に開ける扱いにする（tmux、herdr）。
	PopupReady func(from string) bool
	// PopupAwaitRemote は、OpenPopup を頼んでから部品の client が繋ぐまで、中央のポップアップを編集の client の画面に描かないことを表す
	// （herdr app。2026-11-27 にオーナーが、画面の中に描いてから 0.5 秒ほど遅れて窓に出るのを使いにくいと報告した。#452）。
	// OpenPopup が誤りを返したとき、成功の後 PopupAwaitTimeout までに部品の client が繋がないときは、画面の中に描く。
	// false なら（tmux、herdr）、繋ぐまでは画面の中に描く。
	PopupAwaitRemote bool
	// PopupLayoutInWindow は、中央のポップアップのプレビュー（FR-149）を出すかを、ポップアップの部品の client の端末（窓）の実際の列数で決めることを表す
	// （herdr app。#473）。窓の大きさは mod が herdr app の画面の大きさから決め、本体は画面の列数を前もって知る口を持たないため、
	// 元の client のペインの列数で決めると、同じ大きさの窓でも、割った狭いペインから開いたときだけプレビューが出なかった。
	// true なら、プレビューの欄を持つ部品は常に PopupOptions.Width を preview.windowWidthPercent にして開かせ、部品の client が繋いだ後は、
	// その画面の全体を窓として（分割したペインの部品と同じ規則で）出すかを決める。窓の大きさが変われば決め直す。
	// false なら（tmux、herdr）、PopupScreenWidth の列数（得られなければ元の client の画面の幅）で決める。
	PopupLayoutInWindow bool
	// PopupAwaitTimeout は、PopupAwaitRemote のときに、OpenPopup が成功してから部品の client が繋ぐのを待つ上限である。
	// 0 なら DefaultPopupAwaitTimeout である。
	PopupAwaitTimeout time.Duration
	// RunPopupWaits は、RunPopup が、ポップアップの中のコマンドが終わるまで戻らないことを表す（herdr app。PR #453 の再レビューの必須 2）。
	// herdr app には窓の端末へキーボードを移す命令が無く、キーボードは元のペインに残る。このとき editor は、RunPopup が戻るまで、
	// :terminal.popup を打った client のキーを編集に使わずに捨て、窓を押すようにメッセージで案内する（<C-c> で捨てるのをやめる）。
	// false なら（tmux、herdr）、キーボードは端末多重化ソフトのポップアップに移るので、RunPopup は起動を頼んだら戻る。
	RunPopupWaits bool
	// Problems は、呼び出し側が設定ファイルと宣言ファイルを読んだときの誤り（位置と内容）である（基本設計 8 章）。
	// New は、すべてをログに記録し、New 自身が見つけた設定の誤りより先に並べて、最初の 1 件を起動後のメッセージで知らせる。
	Problems []error
	// CheckInterval は、開いているバッファのファイルが外で変わっていないかを確かめる間隔である（基本設計 6.7）。
	// 0 なら DefaultCheckInterval、負なら確かめない（:w の前の確認は、この値によらず行う）。
	CheckInterval time.Duration
	// AutoRead は、未変更のバッファのファイルが外で変わったときに、問わずに読み直すかどうか（Vim の 'autoread'）である。
	// nil なら既定の有効（true）である。Vim の既定は無効だが、エージェントがディスクへ直接書いた変更をすぐ画面へ出すために有効にした（Neovim の既定と同じ）。
	AutoRead *bool
	// Registers は、レジスターの履歴の設定（基本設計 7 章の registers。FR-52、FR-53）である。
	// ゼロ値は、すべての項目が既定値の設定である。すべてのバッファの command.State のレジスターに設定する。
	Registers command.RegisterConfig
	// NoClipboard は、レジスターの履歴の先頭をホストのクリップボードへ送らないことを表す（基本設計 7 章の registers.clipboard が "off"）。
	// ゼロ値の false は既定の "osc52" で、履歴の先頭が変わるたびに Terminal.SetClipboard で送る（FR-56）。
	NoClipboard bool
	// ChildEnv は、本体が起動する外部のコマンド（:{range}! と :r ! のシェル）の環境変数に、本体の環境の後に足す "名前=値" の列である。
	// 外部のコマンドはイベントループを止めずに動くので、子が起動した vi-imitation（FR-83）が server に繋いでも詰まらない。
	// 同じ名前は後のものが勝つ（os/exec の決まり）。
	// FR-82 の server のソケットのパス（仮に VI_IMITATION_SOCKET）と、EDITOR、GIT_EDITOR を入れる口で、
	// 値は server のソケットができてから呼び出し側が入れる（#190）。
	// :! のシェル（client が起動する。FR-80）と、権限を上げた保存のコマンド（FR-79）の環境変数にも、client の環境の後に足す。
	ChildEnv []string
	// ElevateCommand は、権限の不足で書けないファイルを書くときに、tee <パス> の前に付けるコマンドである（設定の elevateCommand。FR-79）。
	// 空なら DefaultElevateCommand（["sudo"]）を使う。
	ElevateCommand []string
	// ExtManager は、:ext sync（拡張機能の管理。基本設計 5.6）の設定である。ゼロ値は本体の既定の置き場所を使う（extsync.go）。
	ExtManager ExtManagerConfig
}

// Editor は、イベントループと、編集の状態の全体である。New で作り、Run で動かし、Close で終える。
// Run 以外のメソッド（Open）は、Run の前に、Run と同じ goroutine から呼ぶ。
//
// 編集の client ごとの画面の状態（viewFields）は、イベントループが扱っている client のものを Editor に埋め込んだ欄に置き、
// 他の client のものは clientView に退避する（clients.go。基本設計 1.2、4.4 の段階 3）。
type Editor struct {
	cfg    Config
	log    *slog.Logger
	host   *exthost.Host
	keymap *input.Keymap
	// exCommands は、コマンドラインから呼べる拡張機能のコマンドの ID から、宣言した拡張機能の ID への表である（commandLineTable）。
	exCommands map[string]string
	// keyActions は、利用者のキーで実行したコマンドの動作（Ex コマンドの Result.Actions）を行っている入れ子の深さである（runActions と
	// navigator.RunActions）。0 でなければ、その間にバッファを移る理由はキーからの実行で、switchTo はインサートモードを移った先へ持ち込む（FR-154）。
	keyActions int
	// aliases は、Ex コマンドの別名の表である（Config.CommandAliases。nil なら本体の行だけ）。バッファの ex.State.Aliases に入れる。
	aliases *ex.Aliases
	// incWords は、Config.IncrementWords を探せる形にしたものである（nil なら既定の組）。バッファの command.State.IncWords に入れる。
	incWords *target.IncWords
	// leader は、<Leader> を置き換えたキーの列（Config.Leader を読んだもの。FR-97）である。キーの一覧（FR-90）で使う。
	leader   []editcmd.Key
	fileType map[string]string
	// icons は、ファイルの種類のアイコンの表（既定の表に Config.Icons を重ねたもの。FR-152）である。
	icons ui.Icons
	// options は、範囲がエディタ全体の設定の項目の値である（options.go。初めの値は Config.Options）。
	options option.Values
	// layers は、バッファごとの設定の項目の初めの値の段を当てる順に並べたものである（options.go の optionLayers の写し）。
	// テストは、後で足す段を、この末尾に足して確かめる。
	layers []optionLayer
	// extOptions は、拡張機能が option/set で入れた範囲がエディタ全体の項目の値を、拡張機能の ID ごとに持つ（options.go。FR-191）。
	extOptions map[string]map[string]option.Value
	// userOptions は、範囲がエディタ全体の項目のうち、利用者が :option.set と :set で変えた項目の名前である（options.go。FR-191）。
	// この項目には、拡張機能の値を当てない。
	userOptions map[string]bool
	// fixEOL は、開くバッファに設定する末尾の改行の補い（Config.FixEndOfLine）である。
	fixEOL bool
	// popupKeys は、拡張機能の ID から、その拡張機能の contributes.popupKeys のキーへの表である（FR-69。popup.go）。
	popupKeys map[string][]popupKeyBinding
	// floatSeq は、最後に開いたポップアップの番号である（floatState.id）。
	floatSeq uint64
	// popupHoldSeq は、最後に付けた :terminal.popup の窓の印の番号である（clientView.popupHold。terminalpopup.go）。
	popupHoldSeq uint64
	// previewSeq は、最後に付けたプレビューの中身の番号である（previewState.id。preview.go）。
	previewSeq uint64
	// paneActive と paneSaved は、ペインの部品の client のキーを処理している間（paneInput）の、そのペインの部品と、
	// 退避した元の client のポップアップである（component.go）。処理していなければ nil である。
	paneActive, paneSaved *floatState
	// selectionSeq は、最後に拡張機能のポップアップで利用者が選んだときの選択の番号で、execGrants は、拡張機能ごとの、
	// まだ使っていない editor/execute の許し（list.go）である。
	selectionSeq uint64
	execGrants   map[string]execGrant
	// noRecord は、feedKey がマクロに記録せずに State へ渡す間であることを表す（キーの一覧で選んだキー。selectKeyRow）。
	// 選んだ <CR> がもう記録されているので、選んだキーまで記録すると、再生で 2 回動くためである。
	noRecord bool

	// mcpSocket は、New が決めた MCP のソケットのパスである。Config.MCPSocket を指定したときと、決められなかったときは nil。
	mcpSocket *exthost.MCPSocket

	// viewFields は、いま読み込んでいる client（view）の画面の状態である。
	viewFields
	// clients は、繋いでいる編集の client を、繋いだ順に並べたものである（clients.go）。
	clients []*clientView
	// view は、viewFields を読み込んでいる client である。描画は client ごとに読み込み直す（render）。
	view *clientView
	// op は、操作中の client（最後にキーを受けた編集の client。基本設計 1.2）である。拡張機能の editor/open などはこの client のタブに開く。
	op *clientView
	// focused は、本体が知る限りで端末多重化ソフトのフォーカスのある client である。キーを受けた client（useClient）と、
	// 本体がフォーカスを移した先の client（focusOwner。FR-63）にする。スクロールバーの scrollbar.currentOnly（FR-186）が使う。
	// nil なら op を使う。
	focused *clientView
	// shared は、レジスターなどの client の間で共有する状態（command.State.TakeOverShared）を最後に持った State である。
	// キーを打つ client が替わったら、その client のカーソルのあるバッファの State へ引き継ぐ（useClient）。
	shared *command.State
	// searchRegexp は、検索の一致の色付け（uiSearch）が直前にコンパイルしたパターンである。
	searchRegexp searchRegexp
	// asker は、確認の問いか選択肢の問いを出している client である。問いが無ければ nil（syncAsker）。
	asker *clientView
	// extClient は、拡張機能の ID から、その拡張機能へ最後に問い合わせ（command/execute、provider/invoke など）を始めた client への表である。
	// 拡張機能が後から届ける editor/open、message/show、choice/ask を、その client に出すのに使う（extView。基本設計 1.2）。
	extClient map[string]*clientView
	// extFromPane は、拡張機能の ID のうち、最後の操作がペインの部品の client のキーだったものから、そのキーを処理した時刻への表である
	// （noteViewClient、focusAfterPane）。
	extFromPane map[string]paneMark
	// extPane は、拡張機能の ID のうち、最後の問い合わせか利用者の操作の知らせがペインの部品の client のキーから始まったものから、
	// そのペインへの表である。その拡張機能の問い（choice/ask、input/ask）を、頼んだペインに出すのに使う（questionPane。#409）。
	extPane map[string]*floatState
	// paneFocus は、ペインで選んでからフォーカスを戻すまでの上限である（focusAfterPane）。0 なら paneFocusWindow を使う。
	// テストが長くして、負荷で応答が遅れても上限の内に届いたものとして扱わせる（#313）。
	paneFocus time.Duration
	// attachCh は、Attach が渡す新しい client を、イベントループへ送る。
	attachCh chan attachRequest
	// goneCh は、端末の入力が閉じた client を、イベントループへ送る（forwardInput）。
	goneCh chan *clientView
	// keyFireCh は、曖昧なキーの列の時間切れ（client ごとのタイマー）を、イベントループへ送る。
	keyFireCh chan keyFire
	// endErr は、最後の client が終わったときに Run が返す値である（:q などで終われば nil、端末が失われたら ErrTerminalLost）。
	endErr error
	// finished は、Run が戻ると閉じる。Attach が、イベントループの終わりを知るために使う。
	finished chan struct{}
	// questionGone は、拡張機能の問いの Done が閉じたことを、イベントループへ知らせる（watchQuestion。容量は 1）。
	// 拡張機能が問いを取り下げた時点で、問いを画面から消して知らせるために使う（PR #411 の再レビューの推奨 2）。
	questionGone chan struct{}
	// diff は、見比べ（diff.go。基本設計 6.8）の状態である。
	diff *diffState
	// splitTab は、:tab.split（tabsplit.go。FR-410）の、分割したペインの client を待つ状態である。
	splitTab tabSplitState
	// intro は、起動の案内（intro.go。FR-205〜FR-207）の状態である。
	intro introState

	bufs   []*bufferState
	nextID ext.BufferID

	// input は、handleKeys が処理している（処理し終えた）入力である。イベントループだけが触る（typedInput）。
	input keyInput
	keys  *keyQueue
	// typing は、キーを処理している client である。処理の間だけ入り、部品を利用者のキーで閉じたかを決めるのに使う（typedBy、closedByUser）。
	typing *clientView
	// extResults は、拡張機能ごとの、選んだ項目への結果を伝えた回数である（settleClosed）。
	extResults map[string]int
	// closedViews は、部品の client が繋ぐ前に、利用者のキーで閉じた部品である（closedView）。
	closedViews []*closedView
	// forwarded は、端末から読んで列に積んだキーの数である。テストが、送ったキーを処理し終えたかを知るために使う。
	forwarded atomic.Int64
	intrCh    chan struct{}
	// shell は、実行中の外部のコマンド（:{range}! と :r !）である。無ければ nil。shellDone へ結果が届く（shell.go）。
	shell     *shellJob
	shellDone chan shellOutcome
	// termSeq は、端末を子プロセスへ渡す実行の ID の連番である（handover.go）。
	termSeq uint64
	// termCh は、client の端末から届いた、端末を渡した実行の結果を、イベントループへ送る（forwardInput）。
	termCh chan termResult
	// waiters は、待つだけの client（FR-83）である。waitCh と waitGoneCh で足し、外す（handover.go）。
	waiters    []*waiter
	waitCh     chan waitRequest
	waitGoneCh chan *waiter
	// extManage は、:ext による拡張機能の管理の状態である（extsync.go、extrestart.go）。
	extManage editorExtManage
	// formatRecords は、この server で、拡張機能が保存の前に整形したファイルの種類の記録である（save.go の recordFormat。FR-506）。
	formatRecords map[formatRecord]bool
	resizeCh      chan struct{}
	// focusCh は、どれかの端末のフォーカスの状態が変わったことを、イベントループに知らせて描き直させる（focus.go）。溜めは 1。
	focusCh chan struct{}
	// inspect は、別の goroutine から関数をイベントループの goroutine で実行させる。テストが状態を読むのと（do）、
	// :ext sync の進み具合と結果を渡すのと（extsync.go）、一時的な色付けの時間が来たタイマーが色を外すのに使う（flash.go の addFlash）。
	// 受け取った関数を実行した後に描き直す（Run）ので、外した色は次の描画で画面から消える。
	inspect chan func()
	// completeSeq は、インサートモードの補完の問い合わせ（completion/request）に最後に振った番号である。エディタ全体で 1 つの数を増やし、
	// 同じ拡張機能へ送る問い合わせの間で重ならないようにする（insertcomplete.go。#679）。completeSent は、送れた問い合わせの数である
	// （テストが、再生で問い合わせないことを確かめるのに読む）。
	completeSeq, completeSent uint64
	// snippets は、ファイルの種類ごとの、補完の候補に出すスニペットの表である（snippet.go。FR-492）。読み終わるまでは nil である。
	snippets map[string]*snippetTable
	// resolveSent は、送れた候補の解決（completion/resolve）の数である（テストが、選ぶ候補を替え続けたときに読む）。
	// docSeq は、補完の候補の説明の窓の本文に最後に振った番号である（insertdoc.go の setInsertDoc。ui.CompletionDoc.ID）。
	resolveSent, docSeq uint64
	// sigSeq は、シグネチャの問い合わせ（signatureHelp/request）に最後に振った番号で、エディタ全体で 1 つの数を増やす（insertsig.go）。
	// sigSent は、送れた問い合わせの数である（テストが、再生と設定で問い合わせないことを確かめるのに読む）。
	sigSeq, sigSent uint64
	// afterFunc は、時間が来たら f を別の goroutine で呼ぶタイマーを掛け、止める関数を返す（flash.go）。既定は time.AfterFunc で、
	// テストが時間を待たずに確かめるために差し替える。
	afterFunc func(d time.Duration, f func()) (stop func() bool)
	// listFlushKeys は、プレビュー付きの一覧のキーの集計を期間の途中で書く、移動のキーの数である（listkeystats.go）。
	// 既定は listStatsFlushKeys で、テストが小さくする。
	listFlushKeys int
	// holdListeners は、カーソルが止まった契機を待つものの一覧である（cursorhold.go）。初めの値は defaultHoldListeners で、
	// テストが、インサートモードで受けるものなどを差し込むために足す。
	holdListeners []holdListener
	// flash は、決まった時間が過ぎたら消える色付け（ヤンクした範囲の色。FR-140）である。本体の全体で 1 つだけ持つ（flash.go）。
	// 無ければ nil。
	flash *flash
	// findMatch は、打つたびの検索（FR-153）が、イベントループの外の goroutine で一致を探す関数である（incsearch.go）。
	// 既定は target.FindMatch で、テストが、検索の終わる順と時間の上限を超えたときを確かめるために差し替える。
	findMatch func(ctx context.Context, src target.Lines, from buffer.Position, s target.Search, count, steps int) (target.Match, error)
	// decoDone は、別の goroutine で作り終えた構文の色の層を、イベントループへ渡す（startDecoBuild）。
	decoDone chan decoBuilt
	// fileCheck は、外での変更の確認の状態のうち、本体の全体で 1 つだけ持つものである（filecheck.go）。
	fileCheck editorFileCheck
	// extRan は、直前のキーの処理で拡張機能のコマンド（command/execute）を実行したかである。
	// 実行した後は、記録した外での変更の問いを出してよい時点である（afterKey）。
	extRan bool
	// fromCmdline は、直前に処理した利用者のキーを、コマンドラインモードで打ったかである（handleKey）。
	fromCmdline bool
	// wildMenuID は、コマンドラインの補完の候補の一覧を出すたびに進める番号である（cmdcomplete.go の wildShowMenu）。
	wildMenuID uint64
	// help は、ヘルプの状態のうち、本体の全体で 1 つだけ持つものである（help.go）。
	help editorHelp
	// windowWaits は、:help の一覧の待ちのうち、待っている途中のものと、待つのをやめたが応答がまだ届いていないものである。頼んだ順に並べる。
	// 届いた窓が、どの待ちのものかを見分けるのに使う（windowwait.go の windowFor）。
	windowWaits []*windowWait
	// windowCommands は、宣言ファイルの opens で、窓か入力の行を開くと宣言した拡張機能のコマンドから、開くものの種類への表である
	// （windowopens.go。FR-518、FR-529）。
	windowCommands map[editcmd.Ref]ext.OpensKind
	// windowTokens は、そのコマンドの番号札から待ちへの表、windowTokenSeq は、番号札を最後に作った番号である（windowopens.go）。
	windowTokens   map[string]*windowWait
	windowTokenSeq uint64
	// effects は、設定の keymap の下でキーが元の操作になるかの判定（keyeffect.go）である。最初に使うときに作る。
	effects *keyEffects
	// wildCollect は、ファイルの補完の候補を集める関数である。nil なら collectFiles を使う。テストが、集め終えない関数に差し替える。
	wildCollect func(ctx context.Context, q fileQuery) (items, shown []string, err error)
	// stop は、Run が戻ると閉じる。イベントループへ渡す先の無くなった goroutine を終わらせる。
	stop chan struct{}

	// ctx は、Run に渡された ctx である。入れ子の待ちも、これが終わったらやめる。
	ctx context.Context

	// held は、処理せずに取っておいた拡張機能のイベントの状態である（query.go の hold）。
	held editorHeld
	// waiting は、入れ子の待ちの深さである。
	waiting int
	// interruptUsed は、Run のこの周回で、操作中の client の <C-c> が処理（Editor.wait かマクロの再生）を止めたことを表す（settleInterrupt）。
	interruptUsed bool
	// tagSeq は、問い合わせの Tag の連番である。
	tagSeq uint64
	// deferred は、期限 0 の設定で結果を待たずに戻った問い合わせである（FR-18）。
	deferred *pendingQuery
	// pendingOpen は、command/execute の結果の Open のうち、別のバッファへ移るもので、Feed が戻ってから行うものである。
	pendingOpen []openRequest

	// closed は、閉じたファイルのカーソルの位置のうち、まだ状態のファイルへ書いていないものである（persist.go）。
	closed closedCursors
	// stateSaved は、SaveState を呼んだことを表す。
	stateSaved bool

	// msgHistory は、メッセージの履歴（本体の誤りと拡張機能の message/show）を古い順に並べたものである（:messages。messages.go）。
	// client の間で共有する（仮）。
	msgHistory []ui.Message

	// clipPushes は、ホストのクリップボードへ最後に送ったか、送るかを判定したときの command.Registers.Pushes の値である（syncClipboard）。
	clipPushes uint64
	// origins は、拡張機能のポップアップのキー（view/key）に付けた番号と、そのキーを打った client の組である（keysync.go。FR-315）。
	origins keyOrigins

	// choices は、拡張機能の問い（choice/ask と input/ask。FR-275）の 1 本の列である。先頭の 1 つだけを出し、残りは届いた順に待たせる。
	choices []*extQuestion
	// choiceDone は、続けて届いた問い（choices が空になるまでの一続き）のうち、答えたか取り下げられた問いの数である。
	// 表示中の問いが何件目か（choiceDone+1）を出すのに使い、choices が空になったら 0 に戻す（#151）。
	choiceDone int
	// choiceNote は、表示中の問いの上に出す知らせ（前の問いへの答え、捨てたキーの数）である。空なら出さない（#151）。
	choiceNote string
	// choiceDropped は、表示中の問いに対して、答えにならずに捨てたキーと貼り付けの数である。答えるたびに 0 に戻す（#151）。
	choiceDropped int
	// withdrawWindow は、テストが替える、問いの取り下げの後と、窓が出なかった後にキーを捨てる間（clientView.withdrawn）である。
	// 0 なら withdrawnDiscardWindow を使う。
	withdrawWindow time.Duration
	// askGap は、拡張機能の問いに答えた後、次の問いが届くのを待って、利用者のキーを列に取っておいている間の状態である。
	// nil なら取っておいていない（keyAllowed。#420）。
	askGap *askGap
	// askGapWindow は、テストが替える、問いに答えた後にキーを取っておく間である。0 なら askGapDefault を使う。
	askGapWindow time.Duration
	// askGapEnd は、取っておく間が過ぎたことを、イベントループへ知らせる（endAskGap。容量は 1）。
	askGapEnd chan *askGap
	// confirm は、表示中の Ex の確認の問いと、問いを出したバッファである。
	confirm   *ex.Confirm
	confirmBS *bufferState
	// prompt は、表示中の本体の問い（外で変わったファイルへの :w の確認、W11〜W13）である。
	prompt *prompt
	// statusParts は、拡張機能がステータス行とタブ行に足す部品の状態である（statusparts.go）。
	statusParts editorStatusParts
	// progress は、拡張機能が知らせた進み具合の状態である（progress.go）。
	progress editorProgress
	// windows は、窓の変化の知らせ（window/change）を送った中身と、間引きのタイマーである（window.go。FR-235、FR-236）。
	windows windowNotifier
	// bands は、拡張機能が band/set で送った帯を、窓と拡張機能の組ごとに持つ（window.go。FR-237）。
	bands map[ext.WindowID]map[string]ext.BandSetParams
}

// bufferState は、開いているバッファ 1 つの状態である。
type bufferState struct {
	// owner は、このバッファをタブに持つ編集の client である（FR-62。tabs.go）。どのタブでもなければ nil。
	owner *clientView
	// offscreen は、拡張機能が editor/open（focus が false）で、どのタブにもしないまま開いた、画面に出さないバッファであることを表す
	// （FR-109。offscreen.go）。拡張機能の buffer/save で書き出したら閉じる。タブにしたら下ろす（addTab）。
	offscreen bool
	id        ext.BufferID
	buf       *buffer.Buffer
	state     *command.State
	path      string
	// options は、範囲がバッファごとの設定の項目のうち、利用者が :set で変えた値と、ファイルから判定して決める項目（filetype）の値である
	// （options.go。読むときは option、ファイルの種類は fileType で読む）。
	options option.Values
	// layered は、範囲がバッファごとの設定の項目の、初めの値の段（optionLayers）を順に当てた値である（refreshOptionLayers）。
	// options に値の無い項目は、この値を使う。
	layered option.Values
	// masked は、ファイルの種類が変わったときに、新しい種類の段が値を持つので、options の値を隠して layered の値を使う項目の名前である
	// （changeFileTypeOptions）。項目を :set で変えると外す。
	masked map[string]bool
	// layeredType は、layered を作ったときのファイルの種類である。
	// ファイルの種類が変わったら（:set filetype=）、段を当て直す（FR-163）。
	layeredType string
	// editorConfig は、バッファを開いたとき（と、:e で開き直したとき、名前を付けたとき）に読んだ .editorconfig の項目である（FR-164）。
	// 段を当て直すときは、読み直さずにこれを使う（Neovim も .editorconfig を読むのはバッファを読んだときと名前を変えたときだけである）。
	editorConfig editorconfig.Properties
	// extOptions は、拡張機能が option/set で入れた範囲がバッファごとの項目の値を、拡張機能の ID ごとに持つ（options.go。FR-190）。
	// 初めの値の段の最後の段が読む。:e で開き直しても、ファイルの種類が変わっても捨てず、拡張機能が止まったら捨てる。
	extOptions map[string]map[string]option.Value
	// extMask は、ファイルの種類が変わった後に拡張機能が送った値で :set の値を隠すための状態である（options.go。FR-190）。
	extMask extMaskState
	// title は、ファイルでないバッファ（:help のヘルプ、キーの一覧。help.go）の名前である。タブの行、ステータス行、:ls に
	// path の代わりに出す。ファイルのバッファと、名前の無いバッファ（[No Name]）では空である。
	title string
	// creator は、このバッファを buffer/create で作った拡張機能の ID である（diffstart.go）。それ以外のバッファでは空。
	creator string
	// sent は、exthost へ知らせたバージョン番号である（FR-16）。
	sent uint64
	// toldTooLarge は、このバッファが大きすぎて拡張機能へ送らないことを、利用者へ知らせたことを表す（warnTooLarge。FR-346）。
	// 別のファイルの内容に置き換えたとき（replaceBuffer）に下ろす。
	toldTooLarge bool
	// incLines は、打つたびの検索（incsearch.go。FR-153）のために最後に写した、このバッファの行である。
	incLines lineSnapshot
	// scrollSearch は、スクロールバーの検索の一致の印（scrollbar.go。FR-188）のために集めた、一致のある行と、集めている検索である。
	scrollSearch scrollSearch
	// replacedInReplay は、マクロの再生の途中の :e で、この bufferState の buf と state を作り直した（replaceBuffer）ことを表す。
	// 作り直す前の State が返す結果は捨てたバッファのものなので、handleResult はその変更を exthost へ送らず、
	// 再生の残りを作り直した State で続ける（PR #173 のレビュー）。handleResult が読んで下ろす。
	replacedInReplay bool
	// popup は、ポップアップのために作ったバッファ（popup.go の newPopupBuffer）であることを表す。どのタブにもならず、:ls に出さない。
	popup bool
	// history は、直近の変更である（基本設計 6.7 の表示のデータ）。
	history []buffer.Change
	// snips は、スニペットの入力位置の移動の状態の積み重ねである（snippetsession.go。FR-495）。最後の要素が一番上（内側）で、無ければ nil である。
	snips []*snippetSession
	// foreignEdit は、最後に入った、利用者のキーでない変更（applyExternal と、補完の追加の編集）の後の版である。無ければ 0 である。
	// shiftSnippets が、本文の外の利用者の編集と見分けるのに使う。
	foreignEdit uint64
	// decorations は、拡張機能ごとの、最後に受け取った範囲の色の一覧（decoration/set）である。decoLayers は、それから作って今の版まで
	// ずらした層（位置は今の版のもの）で、decoView はそれを並べた描画の表である（decoration.go）。層が無ければ decoView は nil である。
	// decoLayers は、一覧を受け取ってから層を作り終えるまでは、前の一覧の層である。
	decorations map[string]decorationSet
	decoLayers  map[string]*ui.DecoLayer
	decoView    *ui.Decorations
	// decoHide は、インサートモードの窓では描かない（hideModes に insert を書いた）一覧から作った層の拡張機能の ID である。
	// decoInsert は、それを除いて並べた、インサートモードの窓に描く表である（hidemode.go。FR-382）。decoSplit は、decoHide が空でなく
	// decoInsert を使うかである（無ければ decoView を使う）。
	decoHide    map[string]bool
	decoInsert  *ui.Decorations
	decoSplit   bool
	diagnostics map[string][]ext.Diagnostic
	signs       map[string][]ext.Sign
	// gutters は、拡張機能ごとの行番号の列の色（gutter/set。位置は今の版のもの。gutter.go）である。nil の map でもよい。
	gutters map[string][]ext.GutterHighlight
	// virtLayers は、拡張機能ごとの仮想テキスト（virtualText/set。位置は今の版のもの）で、virtView はそれを並べた描画の表である
	// （virtualtext.go）。仮想テキストが無ければ virtView は nil である。
	virtLayers map[string]*ui.VirtualLayer
	virtView   *ui.VirtualTexts
	// virtHide は、インサートモードの窓では描かない（hideModes に insert を書いた）仮想テキストの一覧を送った拡張機能の ID である。
	// virtInsert は、それを除いて並べた、インサートモードの窓の描画の表である（hidemode.go。FR-382）。virtHide が空なら使わない。
	virtHide   map[string]bool
	virtInsert *ui.VirtualTexts
	// concealLayers は、拡張機能ごとの隠した範囲（conceal/set。位置は今の版のもの）で、concealView はそれを並べた描画の表である
	// （conceal.go）。隠した範囲が無ければ concealView は nil である。
	concealLayers map[string]*ui.ConcealLayer
	concealView   *ui.Conceals
	// concealHide と concealInsert は、隠した範囲の virtHide と virtInsert である。
	concealHide   map[string]bool
	concealInsert *ui.Conceals
	// concealVersion は、concealLayers を編集に合わせてずらし終えたバージョン番号である（shiftAllConceals）。
	concealVersion uint64
	// noWrapLayers は、拡張機能ごとの折り返さない塊（noWrap/set。行は今の版のもの）で、noWrapView はそれを並べた描画の表である
	// （nowrap.go）。塊が無ければ noWrapView は nil である。noWrapHide と noWrapInsert は、隠した範囲の concealHide と concealInsert に当たる。
	noWrapLayers map[string][]*ui.NoWrapBlock
	noWrapView   *ui.NoWraps
	noWrapHide   map[string]bool
	noWrapInsert *ui.NoWraps
	// folds は、折りたためる範囲と開閉の状態（fold/set と za など。行は今の版のもの。fold.go）である。一覧が届くまでは nil である。
	// diffFolds は、見比べの間だけ folds の代わりに使う、見比べの組の表（difffold.go）で、見比べていなければ nil である。
	// foldVersion は、folds と diffFolds を編集に合わせてずらし終えたバージョン番号である（shiftAllFolds）。
	folds, diffFolds *fold.Table
	foldVersion      uint64

	// decoBuilds は、拡張機能ごとの、別の goroutine で作っている途中の層の記録である（startDecoBuild）。
	// 色を消すとき（removeDecorations、clearDecorations）に記録も消すので、消す前の一覧から作った層は、届いても記録と違うので使わない。
	decoBuilds map[string]*decoBuild

	// disk は、バッファとファイルの内容が最後に一致した時点（読み込み、書き出し、読み直し）のファイルの状態である。
	// :w の前に、外で変わっていないかをこれと比べる（Vim の b_mtime_read に当たる）。
	disk fileStamp
	// resolved は、path の symlink をたどった先の絶対パス（たどれなければ path）で、読み込み、書き出し、読み直しの時点に求める（setDisk）。
	// -remote（FR-342）の受け渡しが、symlink をたどった先のパスを渡す道具（lazygit）と比べるのに使う（handOver）。
	// 探すたびに求め直さないので、イベントループの上でほかのバッファのファイルシステムを触らない。
	resolved string
	// seen は、外での変更を最後に確かめた時点のファイルの状態である。同じ変更を何度も知らせないために使う（Vim の b_mtime に当たる）。
	seen fileStamp
	// notice は、定期的な確認で見つけ、まだ問うていない外での変更の問い（W11〜W13 の文）である。空なら無い。
	// 問いは打鍵の途中に割り込まないよう、安全な時点（askNotice）まで出さない。読み込み、書き出し、読み直しで消える（setDisk）。
	notice string
}

// New は、エディタを作る。拡張機能は起動しない（FR-14、NFR-04）。バッファは Open で開き、開かなければ Run が空のバッファを作る。
// 設定の誤り（キーマップの表記の誤り、拡張機能のキーの衝突）は、その項目を捨てて作り、最初の 1 件をメッセージで知らせる（基本設計 8 章）。
func New(term Terminal, cfg Config) (*Editor, error) {
	lg := cfg.Logger
	if lg == nil {
		lg = slog.Default()
	}
	if cfg.Host.Logger == nil {
		cfg.Host.Logger = lg
	}
	if cfg.Host.OnPanic == nil {
		cfg.Host.OnPanic = cfg.OnPanic
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.WorkDir == "" {
		wd, err := os.Getwd()
		if err != nil {
			return nil, fmt.Errorf("作業ディレクトリを得られない: %w", err)
		}
		cfg.WorkDir = wd
	}
	var sock *exthost.MCPSocket
	if cfg.MCPSocket == "" {
		// 決められなくてもエディタは動かす。本体は待ち受けず、MCP の拡張機能はソケットを引き継がなかったことを mcp.start で利用者へ知らせ、
		// ACP の拡張機能はエージェントへ MCP サーバーを渡さない。
		s, err := exthost.NewMCPSocket()
		if err != nil {
			lg.Warn("MCP のソケットのパスを決められない", "err", err)
		} else {
			sock = s
			cfg.MCPSocket = s.Path
		}
	}
	// 決められなかったときも空の値で上書きし、本体の環境の古い値（ACP のエージェントの中で起動したときの外側のエディタのパスなど）を
	// 拡張機能へ引き継がない。拡張機能と中継コマンドは、空の値を変数が無いのと同じに扱う（os.Getenv）。
	cfg.Host.Env = append(slices.Clone(cfg.Host.Env), ext.EnvMCPSocket+"="+cfg.MCPSocket)
	// 起動の契機 socket の拡張機能（MCP）のために、本体が起動時からこのパスで待ち受ける（基本設計 6.2）。
	if cfg.Host.SocketPath == "" {
		cfg.Host.SocketPath = cfg.MCPSocket
	}
	cfg.Host.CheckManifest = checkManifest
	host, err := exthost.New(cfg.Extensions, cfg.Host)
	if err != nil {
		_ = sock.Remove()
		return nil, err
	}
	e := &Editor{
		cfg:        cfg,
		log:        lg,
		host:       host,
		mcpSocket:  sock,
		keys:       newKeyQueue(),
		intrCh:     make(chan struct{}, 1),
		shellDone:  make(chan shellOutcome, 1),
		termCh:     make(chan termResult),
		waitCh:     make(chan waitRequest),
		waitGoneCh: make(chan *waiter),
		resizeCh:   make(chan struct{}, 1),
		focusCh:    make(chan struct{}, 1),
		inspect:    make(chan func()),
		// listFlushKeys は、キーの集計の途中の書き出しの数の既定である（listkeystats.go）。
		listFlushKeys: listStatsFlushKeys,
		// holdListeners は、フィールドの初期化子で入れる。パッケージの変数にすると初期化の循環になる（defaultHoldListeners）。
		holdListeners: defaultHoldListeners(),
		findMatch:     target.FindMatch,
		decoDone:      make(chan decoBuilt),
		fileCheck:     editorFileCheck{done: make(chan []fileResult)},
		attachCh:      make(chan attachRequest),
		goneCh:        make(chan *clientView),
		keyFireCh:     make(chan keyFire),
		extClient:     map[string]*clientView{},
		extFromPane:   map[string]paneMark{},
		extPane:       map[string]*floatState{},
		windowTokens:  map[string]*windowWait{},
		finished:      make(chan struct{}),
		questionGone:  make(chan struct{}, 1),
		askGapEnd:     make(chan *askGap, 1),
		diff:          newDiffState(),
		nextID:        1,
		statusParts:   editorStatusParts{contents: map[string]ui.ExtPart{}},
	}
	e.afterFunc = e.startTimer
	e.statusParts.owners = buildStatusOwners(cfg.Extensions)
	e.fileType = defaultFileTypes()
	for k, v := range cfg.FileTypes {
		e.fileType[k] = v
	}
	e.icons = ui.DefaultIcons().With(cfg.Icons)
	e.fixEOL = cfg.FixEndOfLine == nil || *cfg.FixEndOfLine
	e.options = editorOptions(cfg.Options)
	e.layers = optionLayers()
	warnings := slices.Clone(cfg.Problems)
	leader, err := leaderKeys(cfg.Leader)
	if err != nil {
		warnings = append(warnings, err)
	}
	e.leader = leader
	var w1 []error
	e.keymap, w1 = buildKeymap(cfg.Extensions, leader)
	warnings = append(warnings, w1...)
	var w4 []error
	e.popupKeys, w4 = loadPopupKeys(cfg.Extensions, leader)
	warnings = append(warnings, w4...)
	var w3 []error
	e.exCommands, w3 = commandLineTable(cfg.Extensions)
	warnings = append(warnings, w3...)
	e.windowCommands = windowCommands(cfg.Extensions)
	warnings = append(warnings, removedCommandWarnings(cfg.Keymap, e.exCommands)...)
	e.aliases = cfg.CommandAliases
	if cfg.IncrementWords != nil {
		e.incWords = target.NewIncWords(cfg.IncrementWords)
	}
	warnings = append(warnings, e.collectStatusExtensions()...)
	var w2 []error
	var remap *remapper
	remap, w2 = newRemapper(cfg.Keymap, leader, e.keymap)
	warnings = append(warnings, w2...)
	user := userKeymap{
		actions: cfg.KeymapActions, commands: cfg.KeymapCommands,
		aliases: cfg.CommandAliases, extCommands: keymapExtCommands(cfg.Extensions),
	}
	warnings = append(warnings, applyKeymapActions(e.keymap, user, leader, remap)...)
	addKeyListBindings(e.keymap, remap)
	// 最初の編集の client は term である（server では、最初に繋いだ client。後の client は Attach で足す）。
	first := e.newClientView(term, remap)
	e.clients = []*clientView{first}
	e.view, e.op = first, first
	e.viewFields = first.v
	for _, w := range warnings {
		lg.Warn("設定の誤り", "err", w)
		e.noteMessage(ui.Message{Text: w.Error(), Level: ui.MessageError})
	}
	if len(warnings) > 0 {
		// 拡張機能の message/show は、利用者が次のキーを打つまでこれを上書きしない（showExtMessage。#211）。
		e.message = ui.Message{Text: problemsText(warnings), Level: ui.MessageError}
	}
	return e, nil
}

// problemsText は、設定の誤り problems（空でない）を、メッセージの行に出す 1 行にする。
func problemsText(problems []error) string {
	text := problems[0].Error()
	if n := len(problems); n > 1 {
		// 他にも誤りがあることを知らせる。全件は :messages とログ（Config.Logger）にある。
		// 件数と案内は、1 件目の文が長くても端末の幅で切れないように前に置く（#229 のレビューの推奨 5）。
		text = fmt.Sprintf("設定の誤り %d 件（:messages）: %s", n, text)
	}
	return text
}

// newRenderer は、設定の見た目（色、記号、ステータス行の並び、タブの行）を持った描画の部品を作る。client ごとに 1 つ持つ。
// 色は、本体の既定の対応、選んだ配色（Config.ColorScheme）、設定の colors（Config.Colors）の順に、名前ごとに置き換えて重ねる。
// アイコンの色（FR-152）は、アイコンの表から ui.IconStyle の名前で足す（その名前は colors に書けないので、上の段と重ならない）。
//
// req: FR-125
func (e *Editor) newRenderer() *ui.Renderer {
	return &ui.Renderer{
		Theme:        ui.DefaultTheme().WithColors(e.cfg.ColorScheme).WithColors(e.cfg.Colors).WithIcons(e.icons),
		Symbols:      e.cfg.Symbols,
		StatusLine:   e.cfg.StatusLine,
		TabLine:      e.cfg.TabLine,
		TabLineParts: e.cfg.TabLineParts,
	}
}

// buildKeymap は、本体の操作に、拡張機能が宣言した操作（contributes）を足したキーマップを作る（FR-11）。
// 登録できない操作（キーの衝突など）は捨て、誤りを返す。
// 宣言の keys の <Leader> は leader に置き換える（FR-97）。
func buildKeymap(specs []exthost.Spec, leader []editcmd.Key) (*input.Keymap, []error) {
	// LSP と DAP の操作の既定のキー（FR-95、FR-96）も leader で登録する。
	km, errs := input.DefaultKeymapLeader(leader)
	for _, s := range specs {
		m := s.Manifest
		groups := []struct {
			kind input.BindingKind
			cs   []ext.Contribution
		}{
			{input.BindOperator, m.Contributes.Operators},
			{input.BindMotion, m.Contributes.Motions},
			{input.BindTextObject, m.Contributes.TextObjects},
			{input.BindAction, m.Contributes.Commands},
		}
		for _, g := range groups {
			for _, c := range g.cs {
				if c.Keys == "" {
					continue
				}
				var modes input.MapMode // 0 なら種類ごとの既定
				if g.kind == input.BindAction && len(c.Modes) > 0 {
					if modes = commandModes(c.Modes); modes == 0 {
						continue // 書けるモードの名前が無い（ext.Manifest.Validate が警告する）
					}
				}
				keys, err := editcmd.ParseKeysLeader(c.Keys, leader)
				if err == nil {
					err = km.Bind(input.Binding{Kind: g.kind, Modes: modes, Keys: keys, Ref: editcmd.Ref{ID: c.ID, Extension: m.ID}, Description: c.Description})
				}
				if err != nil {
					errs = append(errs, fmt.Errorf("拡張機能 %s の %s（%s）を登録できない: %w", m.ID, c.ID, c.Keys, err))
				}
			}
		}
	}
	return km, errs
}

// commandModes は、宣言ファイルの contributes.commands の modes（ext.Contribution.Modes）を、キーマップのモードの集合にする。
// 書けない名前は無視する。
func commandModes(names []ext.Mode) input.MapMode {
	var modes input.MapMode
	for _, n := range names {
		if n == ext.ModeNormal {
			modes |= input.MapNormal
		}
		if n == ext.ModeVisual {
			modes |= input.MapVisual
		}
	}
	return modes
}

// buildExCommands は、拡張機能が宣言したコマンド（contributes.commands）を、コマンドラインから ID で呼ぶための表にする
// （:acp.prompt 説明して。ex.State.ExtCommand）。
// 2 つの拡張機能が同じ ID のコマンドを宣言していたら、先の拡張機能のものを残し、誤りを返す。
// 本体の Ex コマンドと同じ名前の ID は表に残すが、コマンドラインでは本体のコマンドを優先する（ex パッケージの runExtCommand）。
func buildExCommands(specs []exthost.Spec) (map[string]string, []error) {
	cmds := map[string]string{}
	var errs []error
	for _, s := range specs {
		for _, c := range s.Manifest.Contributes.Commands {
			if prev, ok := cmds[c.ID]; ok {
				errs = append(errs, fmt.Errorf("拡張機能 %s のコマンド %s は拡張機能 %s のものと重なるので、コマンドラインからは %s のものを呼ぶ", s.Manifest.ID, c.ID, prev, prev))
				continue
			}
			cmds[c.ID] = s.Manifest.ID
		}
	}
	ms := make([]ext.Manifest, len(specs))
	for i, s := range specs {
		ms[i] = s.Manifest
	}
	providerExCommands(cmds, ms)
	return cmds, errs
}

// commandLineTable は、コマンドラインから呼べる拡張機能のコマンドの表（exCommands）を作る。
// 拡張機能が宣言したコマンドと provides の操作の名前（buildExCommands）に、本体が同じ口から呼ぶ :ext、:help、:keys、:messages、:intro を足す。
func commandLineTable(specs []exthost.Spec) (map[string]string, []error) {
	cmds, errs := buildExCommands(specs)
	if err := addExtManagerCommand(cmds); err != nil {
		errs = append(errs, err)
	}
	errs = append(errs, addHelpCommands(cmds)...)
	errs = append(errs, addMessagesCommand(cmds)...)
	errs = append(errs, addIntroCommand(cmds)...)
	return cmds, errs
}

// HostCommandNames は、本体のコマンドのうち、Ex コマンドの表（ex.Names）に無く、拡張機能のコマンドと同じ口から呼ぶもの
// （:ext、:help と :h、:keys、:messages と :intro とその省略形）の名前を、名前の順に返す。
// 拡張機能を読み込まない表（commandLineTable）から取るので、provides の操作の名前（:hover など）は含まない。
// AI エージェント向けの文書の Ex コマンドの一覧（cmd/docgen。FR-172）が、Ex コマンドの表の後に並べる。
func HostCommandNames() []string {
	cmds, _ := commandLineTable(nil) // 拡張機能が無いので、重なりの誤りは起きない
	names := make([]string, 0, len(cmds))
	for name := range cmds {
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}

// CommandAliases は、設定ファイルの別名（config.Config.CommandAliases。FR-150）を足していく Ex コマンドの別名の表と、
// 1 件を表の最後に足す関数を返す。表は本体の別名の行（:set、:nohlsearch）から始まる。
// 付け替える先にできる拡張機能のコマンドは、specs（Config.Extensions に渡すもの）が宣言したコマンドと、
// 本体が拡張機能のコマンドと同じ口から呼ぶコマンド（:help、:keys、:ext、:messages、provides の操作の名前）である。
// 呼び出し側（cmd/vi-imitation）は、誤りに位置を付けるために、足す関数を config.Config.CheckCommandAliases へ渡し、
// その後に表を Config.CommandAliases に入れる。
//
// req: FR-150
func CommandAliases(specs []exthost.Spec) (*ex.Aliases, func(config.CommandAlias) error) {
	cmds, _ := commandLineTable(specs) // 重なりの誤りは New が知らせる
	ids := make([]string, 0, len(cmds))
	for id := range cmds {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	t := ex.NewAliases()
	return t, func(a config.CommandAlias) error {
		return t.Add(ex.RenameAlias{Name: a.Name, Min: a.Min, Target: a.Command}, ids)
	}
}

// extCommand は、コマンドラインのコマンド名 id が拡張機能のコマンドなら、宣言した拡張機能の ID を返す（ex.State.ExtCommand）。
func (e *Editor) extCommand(id string) (string, bool) {
	extID, ok := e.exCommands[id]
	return extID, ok
}

// Close は、拡張機能のプロセスをすべて正常に止める（exthost.Host.CloseContext。基本設計 5.2）。
// ctx が終わったら、止まっていない拡張機能を待たずに SIGKILL で終わらせ、ctx.Err() を返す。
//
// 終わるときの順序は次のとおりにする。
//
//  1. Run が戻る
//  2. 呼び出し側が端末の後始末（画面の復元）をする。拡張機能の終了は最大で数秒かかるので、
//     その間にエディタが止まって見えないように、先に端末を戻す
//  3. Close を呼ぶ
//  4. 端末の入力を閉じる。Run が戻った後も、入力を読む goroutine は Terminal.Input が閉じるまで残る
//
// 拡張機能を止めた後に、New が決めた MCP のソケットのディレクトリを消す（Config.MCPSocket）。
// 消せなかったときは記録だけして、拡張機能の終了の結果を返す。
//
// 拡張機能を止める前に、カーソルの位置と入力の履歴を残す（SaveState）。先に SaveState を呼んでいれば、残さずに止め始める。
func (e *Editor) Close(ctx context.Context) error {
	e.SaveState()
	err := e.host.CloseContext(ctx)
	if rerr := e.mcpSocket.Remove(); rerr != nil {
		e.log.Warn("MCP のソケットのディレクトリを消せない", "err", rerr)
	}
	return err
}

// MCPSocket は、拡張機能へ環境変数 ext.EnvMCPSocket で渡す MCP のソケットのパスを返す（Config.MCPSocket）。
// パスを決められなかったときは空を返す。
func (e *Editor) MCPSocket() string { return e.cfg.MCPSocket }

// Open は、path のファイルを開き、カーソルのあるバッファにする。
// ファイルが無ければ、そのパスの空のバッファを作る（Vim の :e newfile と同じ）。
// 既に開いているファイルなら、そのバッファへ移る。
// 起動の引数のファイルを開くためのもので、ジャンプリストと裏のバッファ（<C-^> の移り先）には記録しない
// （Vim が引数のファイルを開いたときと同じ）。バッファの番号は、開いた順に 1 から付ける。
func (e *Editor) Open(path string) error {
	return e.OpenWith(path, e.cfg.ReadOnlyArgs)
}

// OpenWith は Open と同じく起動の引数のファイルを開く。Config.ReadOnlyArgs に代えて、readOnly で編集を禁止するかを決める。
// 段階 3 の server が、繋いだ編集の client の引数のファイルを、その client の -R に従って開くのに使う（#201）。
func (e *Editor) OpenWith(path string, readOnly bool) error {
	bs, err := e.openFile(path, true)
	e.jumps, e.jumpIdx, e.alt = nil, 0, nil
	if err == nil && readOnly {
		// req: FR-119
		bs.buf.SetReadOnly(true)
	}
	return err
}

// StartLine は、起動の引数の +{行番号}（FR-344）で、カーソルのあるバッファのカーソルを line 行目の最初の空白でない文字に置く。
// 起動の引数のファイルを開いた後、Run の前に呼ぶ（1 つのプロセスの構成。FR-60）。開いたバッファが無いか、line が 0 以下なら何もしない。
//
// req: FR-344
func (e *Editor) StartLine(line int) {
	if e.cur != nil {
		startLine(e.cur, line)
	}
}

// Run は、イベントループを動かす。:q で終了するか、端末の入力が閉じるか、ctx が終わるまで戻らない。
// :q では nil を、端末の入力の終わりでは ErrTerminalLost を、ctx の終わりでは ctx.Err() を返す。
// 拡張機能の応答を待っている途中（入れ子の待ち）に ctx が終わっても、待ちをやめて戻る。
// 戻った後の後始末の順序は Close の doc にある。
//
// 拡張機能の起動は待たない。起動は exthost の goroutine で進み、その間もキーを処理する（NFR-04）。
//
// req: NFR-04
func (e *Editor) Run(ctx context.Context) error {
	defer close(e.finished)
	e.ctx = ctx
	e.stop = make(chan struct{})
	defer close(e.stop)
	for _, c := range e.clients {
		e.startClient(c)
	}
	var checkC <-chan time.Time
	if d := e.checkInterval(); d > 0 {
		t := time.NewTicker(d)
		defer t.Stop()
		checkC = t.C
	}
	e.render()
	// 本体の起動で起動する拡張機能は、最初の画面を描いた後に起動する（NFR-05。#367）。
	e.startResidentExtensions()
	e.loadSnippets()
	for {
		e.interruptUsed = false
		e.noteWaits()
		// 終わる client（:q で最後のタブを閉じた、端末の入力が閉じた）を外す。最後の client が終われば戻る（FR-61、FR-114）。
		if e.reapAndSave(); len(e.clients) == 0 {
			return e.endErr
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if len(e.held.events) > 0 && !e.asking() {
			ev := e.held.events[0]
			e.held.events = e.held.events[1:]
			e.handleEvent(ev)
			if len(e.held.events) == 0 {
				e.flushAppendLost()
			}
			e.renderIdle()
			continue
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case c := <-e.goneCh:
			c.inputClosed = true
		case req := <-e.attachCh:
			e.attach(req)
		case f := <-e.keyFireCh:
			// この周回の終わりに確定させる。キーを処理できない client では、処理できるようになった周回まで残す（flushLate）。
			if f.gen == f.c.keyGen {
				f.c.keyLate = f.gen
			}
		case <-e.keys.ready:
			e.handleKeys()
		case <-e.resizeCh:
			e.applySize()
		case <-e.focusCh:
			// 端末のフォーカスの状態が変わった（focus.go）。この周回の終わりの描画で、ステータス行を描き直す。
			for _, c := range slices.Clone(e.clients) {
				e.settleWindow(c.windowWait) // 開いたペインへフォーカスが移るのを待っていれば、終える（windowpane.go）
			}
		case <-e.questionGone:
			// 取り下げた問いを列から外して知らせる（activeChoice の noteWithdrawn）。この後の描画で問いを画面から消す。
			e.activeChoice()
		case g := <-e.askGapEnd:
			// 問いに答えた後に次の問いが届かなかったので、取っておいたキーをふつうのキーとして処理する（inputask.go の startAskGap）。
			e.endAskGap(g)
		case <-e.intrCh:
			// <C-c> のキーそのものは列から届くので、ここでは外部のコマンドと再生中の拡張機能の待ちの中断だけをする。
			e.interruptShell()
			e.interruptReplay()
			e.interruptCompletion()
			e.interruptWindowWait()
		case o := <-e.shellDone:
			e.shellFinished(o)
		case r := <-e.termCh:
			e.terminalResult(r)
		case req := <-e.waitCh:
			e.addWaiter(req)
		case w := <-e.waitGoneCh:
			e.waiterGone(w)
		case ev, ok := <-e.host.Events():
			if !ok {
				return nil
			}
			if e.asking() {
				// 確認の問いに答えるまでは、Vim の問いと同じく他の処理をしない。問いを出したバッファと範囲を変えないためである。
				e.hold(ev)
			} else {
				e.handleEvent(ev)
			}
		case f := <-e.inspect:
			f()
		case r := <-e.decoDone:
			e.decorationsBuilt(r)
		case r := <-e.diff.done:
			e.diffBuilt(r)
		case <-checkC:
			if e.checkStalled() {
				break // 確認が終わらないことを知らせたので描き直す
			}
			if e.idle() {
				e.startCheck(false)
			}
			continue // 確かめ始めただけで、画面は変わらない
		case rs := <-e.fileCheck.done:
			if !e.applyCheck(rs) {
				continue // 何も変わらなければ描き直さない
			}
		}
		e.flushLate()
		if e.reapAndSave(); len(e.clients) > 0 {
			e.renderIdle()
		}
	}
}

// reapAndSave は、終わる client を外し（reapClients）、この周回で閉じたファイルのカーソルの位置を残す（flushCursors）。
// 外す前にも残すのは、:q などで終わる client に終わりを知らせる前に書き終えるためである。
// 端末の切れた client と、見比べで分割したペインの client（closeDerived）のタブは、外すときに閉じるので、後にも残す。
// 分割したペインの client だけは、終わりを知らせた後に書くことになる。
func (e *Editor) reapAndSave() {
	e.flushCursors()
	e.reapClients()
	e.flushCursors()
}

// renderIdle は、列に処理できるキーが無いときだけ描く。
// 貼り付けのようにキーがまとめて届いたときは、溜まったキーを処理し終えてから 1 回描く。
// 外部のコマンドの実行中や問いの間に止めている client のキー（keyAllowed）は数えない。
//
// 処理できるキーがあれば、描く代わりに、列の知らせ（ready）を立てる。止めていたキーは、積んだときの知らせがもう使われているので、
// 止める理由がキーのほかの出来事（拡張機能が問いを取り下げたなど）で無くなったときに立てないと、次のキーが届くまで処理されない（#1114）。
// 問いを出している client（asker）は、取り下げの後もそのまま残っているので、先に決め直す。
func (e *Editor) renderIdle() {
	e.syncAsker()
	if e.keys.any(e.keyAllowed) {
		signal(e.keys.ready)
		return
	}
	e.render()
}

// recoverPanic は、Editor が起こす goroutine の始めに defer で呼ぶ（他の defer より後に書き、先に動かす）。
// panic していれば、Config.OnPanic を呼んでから同じ値で panic を続ける（基本設計 8 章）。
func (e *Editor) recoverPanic() {
	if e.cfg.OnPanic == nil {
		return
	}
	if p := recover(); p != nil {
		e.cfg.OnPanic()
		panic(p)
	}
}

// signal は、容量 1 のチャネルへ、詰まらずに知らせを送る。
func signal(ch chan struct{}) {
	select {
	case ch <- struct{}{}:
	default:
	}
}

// do は、f をイベントループの goroutine で実行し、終わるまで待つ。テストが状態を読むために使う。
// Run が戻った後は、f をこの goroutine で呼ぶ（イベントループはもう状態を触らない）。
func (e *Editor) do(f func()) {
	done := make(chan struct{})
	select {
	case e.inspect <- func() {
		defer close(done)
		f()
	}:
		<-done
	case <-e.finished:
		f()
	}
}

// newBuffer は、バッファを開いた状態に加え、exthost へ知らせる。カーソルのあるバッファがまだ無ければ、そのバッファにする。
// 他のバッファがあるときは移らない（移るのは呼び出し側が enter か switchTo で行う）。
// exthost は、fileType の契機を宣言した未起動の拡張機能をここで初めて起動する（FR-14）。
//
// req: FR-14
func (e *Editor) newBuffer(b *buffer.Buffer, path, fileType string) *bufferState {
	bs := &bufferState{
		id:          e.nextID,
		buf:         b,
		path:        path,
		sent:        b.Version(),
		decorations: map[string]decorationSet{},
		diagnostics: map[string][]ext.Diagnostic{},
		signs:       map[string][]ext.Sign{},
	}
	bs.setFileType(fileType)
	bs.editorConfig = e.readEditorConfig(path)
	e.applyOptionLayers(bs)
	e.nextID++
	e.initState(bs)
	e.bufs = append(e.bufs, bs)
	if e.cur == nil {
		e.addTab(bs)
		e.cur = bs
		if e.shared == nil {
			e.shared = bs.state
			// 最初のバッファの State が、client の間で共有する状態の最初の持ち主になるので、ここで残した入力の履歴を読む（FR-449）。
			e.loadHistory(bs.state)
		}
	}
	return bs
}

// initState は、bs.buf を編集する command.State を作り、exthost へ buffer/open で知らせる。
func (e *Editor) initState(bs *bufferState) {
	b := bs.buf
	bs.sent = b.Version()
	bs.state = command.New(b, input.NewParser(e.keymap))
	// レジスターはバッファを切り替えるたびに TakeOver で引き継ぐので、ここでの設定は最初のバッファのものが全体に残る。
	bs.state.Registers().SetConfig(e.cfg.Registers)
	bs.state.Viewport = viewport{r: e.renderer}
	bs.state.ScreenLines = screenLines{e: e, bs: bs, st: bs.state}
	bs.state.Columns = wrapColumns{sl: screenLines{e: e, bs: bs, st: bs.state}}
	bs.state.TextWidth = ui.StringWidth
	bs.state.IncWords = e.incWords
	bs.state.Extensions = &extQuery{e: e, bs: bs}
	bs.state.Navigator = navigator{e: e, bs: bs, st: bs.state}
	bs.state.Mouse = mouseLocator{e: e, bs: bs}
	bs.state.Conceal = concealQuery{bs: bs, st: bs.state}
	bs.state.Folds = e.stateFolds(bs, bs.state)
	bs.state.Ex.ExtCommand = e.extCommand
	bs.state.Ex.Options = optionAccess{e: e, bs: bs}
	bs.state.Ex.Aliases = e.aliases
	bs.state.Ex.FileEnv = editorFileEnv{e: e}
	bs.state.Ex.CanTabSplit = func() bool { return e.tabSplitRefused(bs) == nil }
	bs.state.Interrupted = e.replayInterrupted
	bs.state.KeyHook = func(k editcmd.Key, insert bool) (bool, []editcmd.Key, error) { return e.popupStateKey(bs, k, insert) }
	bs.state.CommandLineCheck = func(text string) error { return e.commandLineProvider(bs, text) }
	bs.state.Component = func() bool { return bs.popup }
	if err := e.host.OpenBuffer(exthost.BufferSnapshot{
		ID: bs.id, Path: bs.path, FileType: bs.fileType(), Version: b.Version(), Text: b.Text(),
		NoFinalNewline: !finalNewline(b),
	}); err != nil {
		e.log.Error("buffer/open を送れない", "err", err)
	}
	e.warnTooLarge(bs)
}

// finalNewline は、拡張機能へ送る buffer/open の finalNewline（書き出したときに最後の行の後に改行が付くか）を返す。
// 行の無いバッファは空のファイルとして書き出すので false にする（基本設計 4.1）。
func finalNewline(b *buffer.Buffer) bool {
	return b.FinalNewline() && !b.NoLines()
}

// syncFinalNewline は、bs の finalNewline が拡張機能へ送った値と変わっていれば、buffer/open で送り直させる（exthost.Host.SetFinalNewline）。
// 行の無いバッファになったとき（全ての行の削除）と、そうでなくなったとき（入力、アンドゥ、:e）に変わる。
// 変更（buffer/change）を送った後に呼ぶ。1 つの Result に複数の変更があるときは、各変更の後に最後の状態の値で呼ぶので、
// 途中の値は送らないことがあるが、最後に送る値は現在のバッファと一致する。
func (e *Editor) syncFinalNewline(bs *bufferState) {
	if err := e.host.SetFinalNewline(bs.id, finalNewline(bs.buf)); err != nil {
		e.log.Error("finalNewline を送り直せない", "buffer", bs.id, "err", err)
	}
}

// switchTo は、カーソルのあるバッファを bs にする。レジスター、直前の検索、ドットリピート、マクロの記録などの
// Vim でエディタ全体に 1 つの状態は引き継ぐ（command.State.TakeOver）。
// 別のバッファへ移るときは、画面の位置を、bs に残したカーソルを中ほどに置く位置に決め直す（ui.Renderer.EnterBuffer。Vim 9.1 の enter_buffer）。
// 移った後に呼び出し側がカーソルを動かせば（<C-o> の移り先、定義へ移動）、次の描画がその位置から画面に収める。
//
// Vim と同じくモードはエディタ全体に 1 つとして扱い、移る前のバッファのインサートモードの入力とビジュアルモードの選択は終える
// （command.State.SuspendMode）。移った先へインサートモードを持ち込むかは、移る理由で決める（FR-154）。
//
//   - 利用者のキーで実行したコマンドの動作（Ex コマンドの Result.Actions を行っている間。keyActions）で移ったときは、
//     移った先でインサートモードを続ける（command.State.ResumeMode。Vim 9.1 の <Cmd>tabnew<CR> と同じ）
//   - 外からの要求（待つだけの client が開いたファイルなど）で移ったときは、持ち込まず、どちらのバッファもノーマルモードにする
//     （Vim 9.1 の --remote-wait-silent で開いたときと同じ）
func (e *Editor) switchTo(bs *bufferState) {
	if e.cur != nil && e.cur != bs {
		carry := e.cur.state.SuspendMode()
		bs.state.TakeOver(e.cur.state)
		if e.keyActions > 0 {
			bs.state.ResumeMode(carry)
		}
		e.renderer.EnterBuffer(bs.buf.LineCount(), bs.state.Cursor().Line)
		if e.shared == e.cur.state {
			e.shared = bs.state
		}
	}
	e.cur = bs
}

// findBuffer は、番号が id のバッファを返す。
func (e *Editor) findBuffer(id ext.BufferID) *bufferState {
	for _, bs := range e.bufs {
		if bs.id == id {
			return bs
		}
	}
	return nil
}

// absPath は、path を作業ディレクトリをもとに絶対パスにする。シンボリックリンクは解決しない（基本設計 6.7 のバッファのパス）。
func (e *Editor) absPath(path string) string {
	if filepath.IsAbs(path) {
		return filepath.Clean(path)
	}
	return filepath.Join(e.workDir(), path)
}

// openFile は、path のファイルを開く。既に開いていればそのバッファを返す。
// focus が true ならカーソルのあるバッファにし、移る前の位置をジャンプリストに足す（enter）。
// focus が true で、カーソルのあるバッファが起動したときの空の名前の無いバッファ（reusable）なら、
// 新しい番号を作らずにそのバッファを開いたファイルのものにする（Vim と同じく、:ls に [No Name] を残さない）。
func (e *Editor) openFile(path string, focus bool) (*bufferState, error) {
	abs := e.absPath(path)
	for _, bs := range e.bufs {
		if bs.path == abs {
			if focus {
				e.enter(bs)
			}
			return bs, nil
		}
	}
	// 状態は読む前に得る。読む間に書き換えられても、次の確認で変更として見つかる（読んだ後に得ると、その変更を見逃す）。
	st, _ := statFile(abs)
	// 中身はバイトのまま読み、アンドゥの履歴を読み戻すときに、履歴を書いた時点の中身とハッシュで比べる（FR-165）。
	data, err := os.ReadFile(abs)
	var b *buffer.Buffer
	switch {
	case errors.Is(err, os.ErrNotExist):
		// 新しいファイルは、Vim と同じく行の無いバッファにする。編集せずに書き出すと空のファイルに、編集すれば末尾に改行を付けて書き出す（基本設計 4.1）。
		b = buffer.New("")
	case err != nil:
		return nil, fmt.Errorf("%s を開けない: %w", path, err)
	default:
		b = buffer.New(string(data))
		e.restoreUndo(b, abs, data)
	}
	// :e での読み直し（reload）は、元のバッファの設定を引き継ぐので、ここで設定するのは開くときだけである。
	b.SetFixEndOfLine(e.fixEOL)
	// req: FR-120
	b.SetReadOnly(underReadOnlyPath(abs, e.cfg.ReadOnlyPaths))
	prev := e.cur
	if focus && reusable(prev) {
		// Vim 9.1 と同じく、移る前の位置（1 行目）をジャンプリストに足す。番号が同じなので、開いたファイルの 1 行目を指す。
		e.markJumpAt(prev, prev.state.Cursor())
		prev.path = abs
		// 使い回す前に名前の無いバッファで決めた設定の値は、開いたファイルへ引き継がない。
		e.resetBufferOptions(prev, b)
		e.replaceBuffer(prev, b)
		prev.setDisk(st)
		if e.restoreCursor(prev) && prev.owner != nil {
			// 新しいバッファは enter が画面の位置を決め直すが、使い回したバッファは移らないので、ここで戻した位置を中ほどに置く。
			e.viewOf(prev.owner).renderer.EnterBuffer(b.LineCount(), prev.state.Cursor().Line)
		}
		return prev, nil
	}
	bs := e.newBuffer(b, abs, e.detectFileType(abs, b.Line(0)))
	bs.setDisk(st)
	e.restoreCursor(bs)
	if focus {
		e.enter(bs)
	}
	return bs, nil
}

// reusable は、bs が、別のファイルを開くときにそのファイルのバッファとして使い直せる、名前の無い空のバッファかを返す。
// 名前が無く、変更が無く、テキストが空のバッファである（Vim が起動したときのバッファを :e で使い直すのと同じ）。
func reusable(bs *bufferState) bool {
	return bs != nil && bs.path == "" && bs.title == "" && !bs.buf.Modified() && bs.buf.LineCount() == 1 && bs.buf.Line(0) == ""
}

// replaceBuffer は、バッファ bs の内容を b に置き換える。番号は変えず、拡張機能へは同じ番号で buffer/close と buffer/open を送り直す。
// アンドゥの履歴と、診断と印と色は消す。バージョン番号は、前の内容の番号の続きから数える。数え直すと、置き換える前の番号をもとに計算した
// 編集（拡張機能の buffer/edit と応答、外部のコマンドの出力）が、番号の比較を通って、置き換えた後の内容に入る（#1157）。
// エディタ全体に 1 つの状態（command.State.TakeOver）とカーソルの位置は引き継ぐ。bs.path とファイルの種類（setFileType）は、呼ぶ前に新しい値にしておく。
func (e *Editor) replaceBuffer(bs *bufferState, b *buffer.Buffer) {
	if err := e.host.CloseBuffer(bs.id); err != nil {
		e.log.Error("buffer/close を送れない", "err", err)
	}
	e.shellReplaced(bs)
	b.FollowVersion(bs.buf)
	old := bs.state
	bs.buf = b
	bs.history = nil
	bs.snips, bs.foreignEdit = nil, 0
	bs.clearDecorations()
	bs.diagnostics = map[string][]ext.Diagnostic{}
	bs.signs = map[string][]ext.Sign{}
	bs.gutters = nil
	bs.clearVirtualTexts()
	bs.clearConceals()
	bs.clearNoWraps()
	bs.clearFolds()
	bs.toldTooLarge = false
	e.initState(bs)
	bs.state.TakeOver(old)
	bs.state.SetCursor(old.Cursor())
	if e.shared == old {
		e.shared = bs.state
	}
	if bs.owner != nil {
		bs.state.Viewport = viewport{r: e.viewOf(bs.owner).renderer}
	}
}

// detectFileType は、path のファイルの種類を判定する（基本設計 6.7 のファイルの種類の判定）。firstLine は、ファイルの内容の 1 行目である。
// 対応表（fileTypeByName）で決まればそれを使い、決まらなければ 1 行目の shebang から決める（shebangFileType）。
// path が空（名前の無いバッファ）なら、1 行目によらず空を返す。Neovim 0.12.5 も、名前の無いバッファに打ち込んだ中身は名前を付けるまで
// 判定しないが、標準入力から読んだ中身は読んだ時点で判定する（StdinReadPost）。この差は docs/vim-differences.md に書く。
//
// req: FR-406
func (e *Editor) detectFileType(path, firstLine string) string {
	if path == "" {
		return ""
	}
	if ft := e.fileTypeByName(path); ft != "" {
		return ft
	}
	return shebangFileType(firstLine)
}

// fileTypeByName は、ファイル名と拡張子から、対応表（既定の対応に設定の fileTypes を重ねたもの）でファイルの種類を決める。
// 表に無ければ空を返す。ファイルは読まないので、パスだけを持つ箇所（一覧と木のアイコン）はこれを直に使う。
func (e *Editor) fileTypeByName(path string) string {
	base := filepath.Base(path)
	if ft, ok := e.fileType[base]; ok {
		return ft
	}
	return e.fileType[filepath.Ext(base)]
}

// defaultFileTypes は、ファイルの種類の既定の対応表（仮）を返す。
func defaultFileTypes() map[string]string {
	return map[string]string{
		".go": "go", "go.mod": "gomod", ".md": "markdown", ".json": "json", ".jsonc": "jsonc",
		".py": "python", ".c": "c", ".h": "c", ".js": "javascript", ".ts": "typescript", ".rs": "rust",
		".sh": "sh", ".yaml": "yaml", ".yml": "yaml", ".toml": "toml", "Makefile": "make",
		// git が編集させるメッセージのファイル。名前と種類は Vim 9.1 の filetype.vim と同じにした。カーソルの位置を戻さない種類
		// （FR-166）の判定に使う。Vim が gitrebase にする git-rebase-todo は、既定のアイコンの表（ui.DefaultIcons）に種類が無いので、まだ足さない。
		"COMMIT_EDITMSG": "gitcommit", "MERGE_MSG": "gitcommit", "TAG_EDITMSG": "gitcommit", "NOTES_EDITMSG": "gitcommit",
		"EDIT_DESCRIPTION": "gitcommit",
	}
}

// syncTimeout は、キー入力ごとの問い合わせの期限を返す。
func (e *Editor) syncTimeout() time.Duration {
	if e.cfg.SyncTimeout == nil {
		return DefaultSyncTimeout
	}
	return max(*e.cfg.SyncTimeout, 0)
}

// startSyncTimeout は、起動を含む問い合わせの期限を返す。
func (e *Editor) startSyncTimeout() time.Duration {
	if e.cfg.StartSyncTimeout <= 0 {
		return DefaultStartSyncTimeout
	}
	return e.cfg.StartSyncTimeout
}

// keyTimeout は、曖昧なキーの列を確定させるまでの待ち時間を返す。
func (e *Editor) keyTimeout() time.Duration {
	if e.cfg.KeyTimeout <= 0 {
		return DefaultKeyTimeout
	}
	return e.cfg.KeyTimeout
}

// showError は、誤りを 1 行のメッセージで知らせ、メッセージの履歴に残す（基本設計 8 章。:messages）。
// 次のキーで消えるまで、拡張機能の message/show はこれを上書きしない（showExtMessage）。
func (e *Editor) showError(err error) {
	e.message = ui.Message{Text: err.Error(), Level: ui.MessageError}
	e.noteMessage(e.message)
}
