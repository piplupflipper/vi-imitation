package mux

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

// herdr app（GUI の herdr。端末のサーバーは herdr-core で、コマンドの名前は hc）の中の実装である（#440）。
//
// herdr app の中のシェルには、環境変数 HC_TERMINAL_ID（その端末の番地。t10 など）と HC_TERMINAL_SOCKET だけが入る。
// ペインを割る命令（pane.split など）は herdr app の命令で、herdr app が別のマシンで動き、SSH でこのホストの hc connect に繋ぐときは、
// このホストから呼べない。このため、herdr app の mod（配布物の herdr-app-mod/。利用者が herdr app に入れる）に依頼を受け渡させる。
//
//  1. 本体は、依頼を、元の client の端末に hc label でラベル（HerdrAppRequestPrefix + 依頼の番号）として書き、
//     mod が依頼のある端末だけを hc ls --label で探せるように、印のラベル（HerdrAppPendingLabel=1）も付ける
//  2. mod は、印のある端末のラベルを読み、依頼のとおりに herdr app の命令（pane.split、pane.swap、pane.focus）を呼ぶ。
//     結果を同じ端末に結果のラベル（HerdrAppReplyPrefix + 依頼の番号）で書き返し、依頼のラベルを消す
//  3. 本体は、結果のラベルを hc get で待つ。期限までに結果が無ければ、mod が入っていないとみなして ErrHerdrAppNoReply を返す
//
// ラベルの名前と、依頼と結果の JSON の形は、mod（herdr-app-mod/main.js）と合わせる。

// 依頼と結果のラベルの名前である。値は JSON（herdrAppRequest、herdrAppReply）である。
const (
	// HerdrAppRequestPrefix は、依頼のラベルの名前の前置きである。後ろに依頼の番号を付ける。
	HerdrAppRequestPrefix = "vi-imitation.req."
	// HerdrAppReplyPrefix は、結果のラベルの名前の前置きである。後ろに依頼の番号を付ける。
	HerdrAppReplyPrefix = "vi-imitation.res."
	// HerdrAppPendingLabel は、依頼のある端末に付ける印のラベルの名前である（値は 1）。
	// mod は hc ls --label vi-imitation.pending=1 で、依頼のある端末だけを引く（hc ls はラベルを返さない）。
	HerdrAppPendingLabel = "vi-imitation.pending"
)

// HerdrAppWait は、herdr app の mod が依頼を引き受ける（引き受けの印のラベルを付ける）のを待つ上限である（仮）。
// この間にどの mod も引き受けなければ、mod が入っていないとみなして ErrHerdrAppNoReply を返す。
// server は、フォーカスを移すときに、この長さの期限を ctx に付ける。
// mod は依頼のあった後の 30 秒は 0.5 秒ごと、ほかは 2 秒ごとに依頼を探し（herdr-app-mod/main.js）、herdr app が別のマシンなら、hc の呼び出しは SSH を通る。
const HerdrAppWait = 10 * time.Second

// HerdrAppSplitWait は、herdr app の中でペインを分割するときに、mod が引き受けた後に結果を待つ上限の目安である（仮。#448 のレビューの推奨 1）。
// server は、ペインの分割の ctx にこの長さの期限を付ける。mod が引き受けていれば、HerdrAppWait を過ぎても誤りにせず、
// 結果（入れ替えとフォーカスの移し直しの後）かこの期限まで待つ。diff/start の wait（#447）が、見比べが始まった後の mod の遅れを、
// 「mod が入っていない」の誤りで応答しないためである。期限を過ぎたら ErrHerdrAppSlow を返す。
const HerdrAppSplitWait = 40 * time.Second

// herdrAppClaimWait は、ask が mod の引き受けを待つ上限で、HerdrAppWait である。テストは短くする。
var herdrAppClaimWait = HerdrAppWait

// herdrAppPoll は、本体が結果のラベルを読む間隔である。herdrAppMark は、待つ間に印のラベルを付け直す間隔である。
// mod が別の依頼を片付けた後に印を消すのと、本体が依頼を書くのが重なって印が消えても、付け直せば mod が見つける。
const (
	herdrAppPoll = 100 * time.Millisecond
	herdrAppMark = time.Second
)

// ErrHerdrAppNoReply は、herdr app の mod に頼んだ操作の結果が期限までに届かなかったことを表す。
// mod を herdr app に入れていないか、herdr app が動いていない。hc が遅く、期限までに依頼を書き終えなかったときも、mod の引き受けを見ていなければ、
// これを返す（#1199）。
var ErrHerdrAppNoReply = errors.New("mux: no reply from the vi-imitation mod of the herdr app")

// ErrHerdrAppModOutdated は、herdr app の mod が依頼の操作を知らない（古い mod）ことを表す（#452）。
// mod は知らない操作に unknown op の誤りを書き返す。利用者は配布物の mod を入れ直す。
var ErrHerdrAppModOutdated = errors.New("mux: the vi-imitation mod of the herdr app is outdated")

// ErrHerdrAppSlow は、herdr app の mod が依頼を引き受けたが、期限までに結果を書かなかったことを表す。
// mod は入っていて動いているが、herdr app の命令（pane.split、pane.swap、pane.focus）が終わっていない。ErrHerdrAppNoReply とは別である。
var ErrHerdrAppSlow = errors.New("mux: the vi-imitation mod of the herdr app did not finish in time")

// HerdrApp は、herdr app の中の実装である（#440）。
//
// ペインの識別子は、hc の端末の番地（t10 など）である。herdr app のペインは端末を 1 つずつ持ち、
// 端末を終わらせるとペインも閉じるので、本体はペインを端末の番地で指す。
// 中央のポップアップ（OpenPopup、ClosePopup）も mod に頼む（#452）。mod は、コマンドを herdr.* のラベルの無い端末として
// hc run で起動し、その端末を herdr app の窓（openOverlay の kind window）で画面の中央に出す。
// mod がポップアップの依頼を知っているかは PopupSupported で問う。
type HerdrApp struct {
	// Bin は、hc の実行ファイルの絶対パスである（Detect が、渡された環境の PATH から決める）。
	// 絶対パスでなければ、どの操作も hc を呼ばずに誤りを返す。
	Bin string
	// Socket は、herdr-core のソケットのパス（環境変数 HC_TERMINAL_SOCKET）である。Unit で使う。
	Socket string
	// Terminal は、この層を作ったプロセスがいる端末の番地（環境変数 HC_TERMINAL_ID）である。
	Terminal string

	// onPanic は、この層が起こす goroutine の panic で呼ぶ関数である（WithPanicHook）。
	onPanic func()
}

var _ Mux = (*HerdrApp)(nil)

// internal/server は、次の 2 つを型アサーションで選ぶ。メソッドの形がずれると、型アサーションが誤りを出さずに false になり、
// herdr app の中でもポップアップの終わりを待たず、部品の client を待たせなくなるので、コンパイルのときに確かめる（#978）。
var (
	_ PopupWaiter  = (*HerdrApp)(nil)
	_ PopupStandby = (*HerdrApp)(nil)
)

// herdrAppRequest は、mod への依頼である（依頼のラベルの値）。
type herdrAppRequest struct {
	// ID は、依頼の番号である（ラベルの名前の後ろと同じ）。
	ID string `json:"id"`
	// Op は、操作である。split（ペインを割る）、focus（Terminal の端末のペインへフォーカスを移す）、
	// focused（Terminal の端末のペインにフォーカスがあるかを問う）、popup（中央の窓でコマンドを動かす。#452）、
	// popup_show（既に動いている Terminal の端末を中央の窓に出す。#459）、
	// popup_close（依頼を書いた端末から開いた窓を閉じる）、hello（mod の知っている操作を問う）、
	// resize（Panes の端末の幅を変える。#736）のどれかである。
	Op string `json:"op"`
	// Direction は、split の向き（right、down、left）である。left は、mod が右に割ってから元のペインと入れ替える。
	Direction string `json:"direction,omitempty"`
	// Argv は、split で新しいペインの端末で起動するコマンドと、popup で窓の端末で起動するコマンドである。
	Argv []string `json:"argv,omitempty"`
	// Cwd は、popup で窓の端末のコマンドを起動するディレクトリである。空なら hc run の既定である。
	Cwd string `json:"cwd,omitempty"`
	// Width と Height は、popup の窓の大きさの、herdr app の画面の大きさに対する百分率（1〜100）である。0 なら mod の既定である。
	Width  int `json:"width,omitempty"`
	Height int `json:"height,omitempty"`
	// Size は、split で新しいペインの大きさの、分割する向きの元のペインの大きさに対する百分率（1〜100。SplitOptions.Size）である。
	// 0 なら書かず、mod は半分のまま開く。mod は割った後に pane.resize で境目を動かして合わせる（#570）。
	// 大きさを読まない古い mod は、このフィールドを無視して半分のまま開く。
	// SplitOptions.Cells があれば、mod に狙わせる桁数（行数。herdrAppSplitTarget）を SplitOptions.Whole に対する百分率に直した値で、
	// 小数を含む（#642。herdrAppSplitPercent）。
	// mod は Number で読み、round(元の端末の桁 × size / 100) を狙いにするので、小数のままでよい。
	Size float64 `json:"size,omitempty"`
	// Focus は、split で新しいペインへフォーカスを移すかである。false なら mod は元のペインへフォーカスを戻す。
	Focus bool `json:"focus"`
	// Terminal は、focus と focused の相手の端末の番地と、popup_show で窓に出す端末の番地である。
	Terminal string `json:"terminal,omitempty"`
	// Keep は、split で Focus が false のときにフォーカスを戻す端末の番地である（SplitOptions.Keep。#584）。
	// 空なら、mod は依頼を書いた端末（割ったペイン）へ戻す。keep を読まない古い mod も、依頼を書いた端末へ戻す。
	Keep string `json:"keep,omitempty"`
	// Restore は、split の left で、割った後の新しいペインと元のペインの桁数を合わせる狙いである（SplitOptions.Restore。#735）。
	// nil なら書かない。mod は、あれば Size より先にこれで合わせる（herdr-app-mod/main.js の fitRestore）。
	// restore を読まない古い mod は、このフィールドを無視して半分のまま開く（今までどおり。誤りにしない）。
	Restore *herdrAppRestore `json:"restore,omitempty"`
	// Panes は、resize で幅を変える端末を、左から右への並びの順に並べたものである（ResizePanes。#736）。
	Panes []herdrAppResizePane `json:"panes,omitempty"`
}

// herdrAppResizePane は、resize の依頼の 1 つの端末である（#736。FR-451）。
type herdrAppResizePane struct {
	// Terminal は、端末の番地である。
	Terminal string `json:"terminal"`
	// Cells は、狙いの桁数である（本体が resizeTargets で決めたもの）。
	Cells int `json:"cells"`
	// Now は、依頼を書く前に本体が hc get で読んだ今の桁数である（mod は最初の読み直しを省き、これから動かし始める）。
	Now int `json:"now"`
}

// herdrAppRestore は、split の依頼の restore である（#735。FR-450）。
type herdrAppRestore struct {
	// New と From は、新しいペインと元のペインの狙いの桁数である（SplitRestore の New と Target）。
	New  int `json:"new"`
	From int `json:"from"`
	// Gone は、前に開いて閉じたペインの端末の番地である（SplitRestore.Gone）。mod は、その端末を出すペインがあれば、無くなるまで待ってから割る。
	Gone string `json:"gone,omitempty"`
	// Others は、閉じる直前のほかのペインの端末の番地ごとの桁である（SplitRestore.Others）。
	Others map[string]int `json:"others,omitempty"`
}

// herdrAppReply は、mod が書き返す結果である（結果のラベルの値）。
type herdrAppReply struct {
	// ID は、依頼の番号である。
	ID string `json:"id"`
	// Error は、操作の誤りである。空なら成功である。
	Error string `json:"error,omitempty"`
	// Terminal は、split で新しいペインの端末の番地である（このホストの番地。herdr app の machine/ の前置きは mod が外す）。
	Terminal string `json:"terminal,omitempty"`
	// FocusError は、split でペインを割った後に、フォーカスを Focus のとおりに移せなかった誤りである。
	FocusError string `json:"focus_error,omitempty"`
	// Focused は、focused の答えである。
	Focused bool `json:"focused,omitempty"`
	// Busy は、popup で、この herdr app に mod の窓が既に開いていて開かなかったことを表す（Error も書く）。
	Busy bool `json:"busy,omitempty"`
	// Ops は、hello の答えで、mod の知っている操作である。
	Ops []string `json:"ops,omitempty"`
	// Cells は、resize で、動かした後の各端末の桁数である（依頼の panes と同じ順。読めなければ 0。#736）。
	Cells []int `json:"cells,omitempty"`
	// Layout は、resize で、端末が左から右へ隣り合って並んでいない（境目を動かしても隣の端末の桁が変わらない）か、
	// 依頼の panes の形が違うことを表す（Error も書く。#736）。
	Layout bool `json:"layout,omitempty"`
	// Diag は、popup と popup_show で、mod が窓を出したときに集めた、窓の大きさを決めるための材料（window() の値の形、元の端末と窓の端末の
	// 桁と行など。#473）と、Size のある split で、mod が新しいペインの大きさを合わせた材料と結果（#570）と、Restore のある split で、
	// mod が狙った桁数と合わせた後の桁数（#735）である。
	// 本体は、調べるための記録に写す（HerdrAppTiming.Diag）。Restore のある split では、合わせた後の桁数（f_end と n_est）も読む（internal/server の restoreResult）。
	Diag json.RawMessage `json:"diag,omitempty"`
}

// herdrAppDiagMax は、HerdrAppTiming.Diag に写す材料の長さの上限（バイト）である。超えたら写さない（記録の 1 行を長くしすぎない）。
const herdrAppDiagMax = 4096

// herdrAppUnknownOp は、mod が知らない操作の依頼に書き返す誤りの前置きである（herdr-app-mod/main.js の handle）。
const herdrAppUnknownOp = "unknown op "

// herdrAppPopupClosed は、mod が、窓を開いている途中に利用者が閉じた（帯の × を押した、窓が mod の外で消えた）ときに書き返す誤りである
// （herdr-app-mod/main.js の showPopup と openWindow）。
const herdrAppPopupClosed = "popup closed while opening"

// ErrPopupClosed は、herdr app の mod が窓を開いている途中に、利用者が窓を閉じたことを表す（#468）。窓の端末は mod が終わらせている。
// 開けなかったのではないので、呼び出し側は開き直さない。
var ErrPopupClosed = errors.New("mux: the popup was closed while opening")

// herdrAppSeq は、依頼の番号の連番である。番号はプロセスの ID と連番を - でつないだものにする。
var herdrAppSeq atomic.Uint64

// newHerdrAppID は、新しい依頼の番号を返す。
func newHerdrAppID() string {
	return strconv.Itoa(os.Getpid()) + "-" + strconv.FormatUint(herdrAppSeq.Add(1), 10)
}

// HerdrAppSplitLabel は、split で開いた新しい端末が、自分に付けるラベルの名前である。値は依頼の番号である（herdrAppScript）。
// herdr app の mod の run("pane.split") は、作ったペインと端末を返さないことがある（2026-11-26 にオーナーの herdr app で、
// 戻り値に番地が無かった。#444）。mod は、このラベルの付いた端末を hc ls --label で探して、新しい端末とペインを見つける。
const HerdrAppSplitLabel = "vi-imitation.split"

// Kind は KindHerdrApp を返す。
func (*HerdrApp) Kind() Kind { return KindHerdrApp }

// CurrentPane は、HC_TERMINAL_ID の端末の番地を返す。
func (a *HerdrApp) CurrentPane(context.Context) (string, error) { return a.Terminal, nil }

// Unit は、HC_TERMINAL_ID の端末のタブを、herdr-core のソケットのパスとタブの ID をコロンでつないだ文字列で返す（基本設計 1.2 の規則 3）。
// タブの ID は、herdr app が端末に付けるラベル herdr.tab である（hc get で読む）。
// ラベルが無ければ（herdr app に出していない端末）、端末の番地で代え、端末ごとに 1 つの server にする。
func (a *HerdrApp) Unit(ctx context.Context) (string, error) {
	labels, err := a.labels(ctx, a.Terminal)
	if err != nil {
		return "", err
	}
	if tab := labels["herdr.tab"]; tab != "" {
		return a.Socket + ":" + tab, nil
	}
	return a.Socket + ":" + a.Terminal, nil
}

// SplitPane は、mod に split を頼み、新しいペインの端末の番地を返す。
// herdr app の pane.split は大きさを受け付けないので、opts.Size は依頼の size に入れ、mod が割った後に pane.resize で境目を動かして
// 合わせる（#570）。mod が合わせられなかったとき（pane.resize の誤りなど）と、大きさを読まない古い mod では、半分のまま開き、誤りにしない。
// 起動するコマンドの環境変数と作業ディレクトリは、pane.split が受け付けないので、コマンドを sh と env で包んで渡す（herdrAppArgv）。
// mod がペインを割った後にフォーカスだけを移せなかったときは、新しい端末の番地と ErrFocusAfterSplit を包んだ誤りを返す。
// 依頼は opts.Target の端末に書き、mod はその端末のペインを割る。Focus が false で opts.Keep があれば、依頼の keep に入れ、
// mod は割った後にフォーカスを Keep の端末のペインへ戻す（#584。カーソルのあるペインと別のペインを割るとき）。
// opts.Cells があれば、mod に狙わせる桁数（行数。herdrAppSplitTarget。上限に収めた桁数か、それに 1 足したもの）を opts.Whole に対する
// 百分率に直して size に入れる（#642。herdrAppSplitPercent）。
// mod は今までどおり百分率から狙いの桁数を作るので、mod を変えずに済む。
// Left で opts.Restore があれば、依頼の restore に入れる（#735）。mod は、割った後に新しいペインと元のペインの桁数をその狙いに合わせる
// （herdr-app-mod/main.js の fitRestore）。restore を読まない古い mod では半分のまま開き、誤りにしない。
//
// req: FR-316, FR-393, FR-411, FR-450
func (a *HerdrApp) SplitPane(ctx context.Context, opts SplitOptions) (string, error) {
	if err := checkCommand(opts.Target, opts.Command); err != nil {
		return "", err
	}
	if err := checkPercent("size", opts.Size); err != nil {
		return "", err
	}
	id := newHerdrAppID()
	req := herdrAppRequest{ID: id, Op: "split", Argv: herdrAppArgv(opts.Command, a.Bin, opts.Target, id), Size: herdrAppSplitPercent(opts), Focus: opts.Focus}
	if !opts.Focus && opts.Keep != opts.Target {
		req.Keep = opts.Keep
	}
	switch opts.Direction {
	case Right:
		req.Direction = "right"
	case Down:
		req.Direction = "down"
	case Left:
		req.Direction = "left"
		if opts.Restore.ok() {
			req.Restore = &herdrAppRestore{New: opts.Restore.New, From: opts.Restore.Target, Gone: opts.Restore.Gone, Others: opts.Restore.Others}
		}
	}
	rep, err := a.ask(ctx, opts.Target, req)
	if err != nil {
		return "", err
	}
	if rep.Terminal == "" {
		return "", errors.New("mux: the herdr app mod replied without a terminal")
	}
	if rep.FocusError != "" {
		return rep.Terminal, fmt.Errorf("%w: %s", ErrFocusAfterSplit, rep.FocusError)
	}
	return rep.Terminal, nil
}

// herdrAppSplitPercent は、split の依頼の size を返す。opts.Cells があれば、herdrAppSplitTarget の桁数（行数）を opts.Whole に対する
// 百分率に直し、小数第 4 位に丸めた値である（#642）。無ければ opts.Size のままである。
// mod（herdr-app-mod/main.js の fitSplit）は、引き受けた端末の桁（行）src から round(src × size / 100) を狙いにする。
// src が Whole と同じなら、丸めの誤差は 1 桁（1 行）に届かず、狙いは herdrAppSplitTarget の桁数（行数）になる。
//
// req: FR-411
func herdrAppSplitPercent(opts SplitOptions) float64 {
	n := herdrAppSplitTarget(opts)
	if n <= 0 {
		return float64(opts.Size)
	}
	return math.Round(float64(n)*100/float64(opts.Whole)*1e4) / 1e4
}

// herdrAppSplitTarget は、mod に狙わせる新しいペインの桁数（行数）を返す。Cells が無ければ 0 である（#642）。
//
// mod（fitSplit）は、割った直後の新しいペインの桁（行）n1 が狙いと FIT_TOL_CELLS（1）以内なら境目を動かさない。
// 狙いを上限に収めた桁数 c そのものにすると、n1 が c − 1 のときに動かずに c − 1 で終わり、部品の窓の最後の 1 行（1 桁）が切れた
// （25 行のペインに窓 11 行を頼むと、ペインは 13 行のはずが 12 行。PR #646 のレビューの推奨 1）。
// そこで、mod を変えずに、c + 1 を狙わせる。n1 が c から c + 2 なら動かずにそのまま、それ以外なら c + 1 へ動かす。
// mod が動かしたときは、1 桁の px の見込みが外れても狙いから 1 桁（1 行）以内で止まるので、c を下回らない。
// 割った直後が c + 2 か c + 3 のときに c を狙わせる形は、1 桁の見込みが実際より大きいと動かしすぎて c − 1 で止まった
// （割るペイン 298 桁、size 0、cells 147、1 桁が本当は 8 px で mod の見込みが 9 px のとき 146 桁。PR #646 の再レビューの必須 1）ので採らない。
// 出来上がりは c から c + 2 で、1〜2 桁（行）大きく開くことがある（図が切れるより、広いほうがよい。オーケストレータの決め）。
//
// c + 1 が上限（splitLimit）を超えるとき（c が上限ちょうどか、上限に削ったとき）は c を狙わせる。このときは、n1 が c − 1 なら
// 動かずに c − 1 で終わり、頼んだ値より 1 小さく開くことがある（同じ再レビューの推奨 1。直していない）。
// また、狙いが上限でも、mod は差が 1 以内なら動かさないので、上限を 1 超えて開くことがある（size だけで頼む経路も同じ）。
func herdrAppSplitTarget(opts SplitOptions) int {
	c := splitCells(opts)
	if c <= 0 {
		return 0
	}
	if c+1 > splitLimit(opts) {
		return c
	}
	return c + 1
}

// HerdrAppPopupLabel は、mod が popup で起動する窓の端末に付けるラベルの名前である。値は依頼の番号である。
// mod は、hc ls --label でこのラベルの端末が無くなった（中のコマンドが終わった）のを見て、窓を閉じる（#452）。
const HerdrAppPopupLabel = "vi-imitation.popup"

// OpenPopup は、mod に popup を頼み、herdr app の画面の中央の窓でコマンドを動かす（#452）。依頼は opts.Target の端末に書く。
//
// mod は、この herdr app に自分の窓が既に開いていれば Busy を書き返し、OpenPopup は ErrPopupBusy を包んだ誤りを返す。
// そうでなければ、コマンドを hc run --bg で herdr.* のラベルの無い端末として起動し（ラベル HerdrAppPopupLabel を付ける）、
// その端末を openOverlay の kind window で画面の中央に出して、キーボードをその端末へ移す。
// 窓の大きさは、opts.Width と opts.Height の百分率を、mod が herdr app の画面の大きさ（window()。論理ピクセル）から決める。
// 中のコマンドが終わって端末が無くなると、mod が窓を閉じる。opts.KeepOnFailure なら、コマンドを keepOnFailure で包み、
// 0 でない終了コードで終わったときにキーを待ってから端末を終わらせる。
// 起動するコマンドの環境変数は、hc run が受け付けないので env で足す（herdrAppEnvArgv）。作業ディレクトリは hc run の --cwd で渡す。
// mod が popup を知らなければ（古い mod）、ErrHerdrAppModOutdated を包んだ誤りを返す。
//
// req: FR-325
func (a *HerdrApp) OpenPopup(ctx context.Context, opts PopupOptions) error {
	_, err := a.OpenPopupTerminal(ctx, opts)
	return err
}

// OpenPopupTerminal は、OpenPopup と同じく窓を開き、窓の端末の番地（このホストの番地）を返す。
// 窓のコマンドの終わりを WaitTerminal で待つのに使う（:terminal.popup の間、元のペインのキーを編集に使わない。PR #453 の再レビューの必須 2）。
//
// req: FR-325
func (a *HerdrApp) OpenPopupTerminal(ctx context.Context, opts PopupOptions) (string, error) {
	if err := checkCommand(opts.Target, opts.Command); err != nil {
		return "", err
	}
	if err := checkPercent("width", opts.Width); err != nil {
		return "", err
	}
	if err := checkPercent("height", opts.Height); err != nil {
		return "", err
	}
	c := opts.Command
	if opts.KeepOnFailure {
		c = keepOnFailure(c)
	}
	req := herdrAppRequest{Op: "popup", Argv: herdrAppEnvArgv(c), Cwd: c.Dir, Width: opts.Width, Height: opts.Height}
	rep, err := a.ask(ctx, opts.Target, req)
	switch {
	case err == nil:
		return rep.Terminal, nil
	case rep.Busy:
		return "", fmt.Errorf("%w: %w", ErrPopupBusy, err)
	case strings.HasPrefix(rep.Error, herdrAppUnknownOp):
		return "", fmt.Errorf("%w: %w", ErrHerdrAppModOutdated, err)
	}
	return "", err
}

// herdrAppWaitPoll は、WaitTerminal が端末を確かめる間隔である。テストは短くする。
var herdrAppWaitPoll = 300 * time.Millisecond

// herdrAppWaitFails は、WaitTerminal が hc get の誤りを続けて受けたら待つのをやめる回数である。
const herdrAppWaitFails = 3

// WaitTerminal は、端末 term が終わる（hc get で状態が live でなくなるか、端末が無くなる）まで待つ。
// hc run --rm で起動した窓の端末は、終わると hc get で見つからなくなる。ctx が終わったら ctx.Err() を返す。
// hc get が端末の無いこと以外の誤りを herdrAppWaitFails 回続けて返したら、その誤りを返す（待ち続けない）。
//
// req: FR-325
func (a *HerdrApp) WaitTerminal(ctx context.Context, term string) error {
	fails := 0
	for {
		out, err := a.runOut(ctx, "get", term, "--json")
		// 本物の hc（0.1.22）は、無い端末の誤りを標準出力の JSON（{"error":{"kind":"not_found",…}}）に出して 1 で終わる
		// （PR #453 の再レビューの推奨 1）。標準出力は、成功でも誤りでも読む。
		var t struct {
			State string `json:"state"`
			Error *struct {
				Kind string `json:"kind"`
			} `json:"error"`
		}
		parsed := json.Unmarshal([]byte(out), &t) == nil
		switch {
		case parsed && t.Error != nil && t.Error.Kind == "not_found":
			return nil
		case err == nil:
			fails = 0
			if parsed && t.State != "" && t.State != "live" {
				return nil
			}
		case ctx.Err() != nil:
			return ctx.Err()
		case strings.Contains(err.Error(), "not_found") || strings.Contains(err.Error(), "no terminal"):
			return nil
		default:
			if fails++; fails >= herdrAppWaitFails {
				return err
			}
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(herdrAppWaitPoll):
		}
	}
}

// ClosePopup は、mod に popup_close を頼み、target の端末から開いた窓を閉じさせる（#452）。依頼は target の端末に書く。
// mod は、その窓の端末を hc kill で終わらせてから窓を閉じる。開いた窓が無ければ何もしない。
// mod が popup_close を知らなければ（古い mod）、ErrHerdrAppModOutdated を包んだ誤りを返す。
//
// req: FR-325
func (a *HerdrApp) ClosePopup(ctx context.Context, target string) error {
	if target == "" {
		return ErrNoTarget
	}
	rep, err := a.ask(ctx, target, herdrAppRequest{Op: "popup_close"})
	if err != nil && strings.HasPrefix(rep.Error, herdrAppUnknownOp) {
		return fmt.Errorf("%w: %w", ErrHerdrAppModOutdated, err)
	}
	return err
}

// PopupSupported は、mod に hello を頼み、mod が popup の依頼を知っているかを返す（#452）。依頼は target の端末に書く。
// hello を知らない mod（#452 より前の mod）は popup も知らないので、false と nil を返す。
// mod から結果が届かない（mod が入っていない。ErrHerdrAppNoReply）など、問えなかったときは false と誤りを返す。
//
// req: FR-326
func (a *HerdrApp) PopupSupported(ctx context.Context, target string) (bool, error) {
	ops, err := a.ModOps(ctx, target)
	return slices.Contains(ops, "popup"), err
}

// ModOps は、mod に hello を頼み、mod の知っている操作（popup、popup_show など）を返す。依頼は target の端末に書く。
// hello を知らない mod（#452 より前の mod）なら、nil と nil を返す。
// mod から結果が届かない（mod が入っていない。ErrHerdrAppNoReply）など、問えなかったときは nil と誤りを返す。
func (a *HerdrApp) ModOps(ctx context.Context, target string) ([]string, error) {
	if target == "" {
		return nil, ErrNoTarget
	}
	rep, err := a.ask(ctx, target, herdrAppRequest{Op: "hello"})
	if err != nil {
		if strings.HasPrefix(rep.Error, herdrAppUnknownOp) {
			return nil, nil
		}
		return nil, err
	}
	return rep.Ops, nil
}

// HerdrAppShowOp は、既に動いている端末を中央の窓に出す依頼の操作の名前である（#459）。
// mod が hello でこの操作を答えたときだけ、server は中央のポップアップの部品の client を前もって起動して待たせる（FR-332）。
const HerdrAppShowOp = "popup_show"

// HerdrAppStandbyLabel は、前もって起動して待たせる部品の client の端末（StartTerminal）に付けるラベルの名前である（#459）。
// 値は起動した server のプロセスの ID である。herdr.* のラベルではないので、端末はタブに取り込まれず画面に出ない。
const HerdrAppStandbyLabel = "vi-imitation.standby"

// StartTerminal は、c を、画面に出さない端末（herdr.* のラベルを付けない端末）として hc run で起動し、端末の番地を返す（#459）。
// mod に頼まずに、このホストの hc で起動する（hc run は herdr-core の命令で、herdr app の命令ではない）。
// 中央の窓の hc run（mod の openPopup）と同じく、--no-parent で元の端末の子として扱わせず、--no-notify で元の端末へ知らせを打ち込ませず、
// --rm で終わったら端末を消す。labels は端末に付けるラベルである。環境変数は env で足し、作業ディレクトリは c.Dir を --cwd で渡す。
// 起動した端末は、ShowPopupTerminal で窓に出すまで画面に出ない。
//
// req: FR-332
func (a *HerdrApp) StartTerminal(ctx context.Context, c Command, labels map[string]string) (string, error) {
	if len(c.Args) == 0 {
		return "", errors.New("mux: empty command")
	}
	args := []string{"run", "--bg", "--json", "--no-parent", "--no-notify", "--rm"}
	for _, k := range slices.Sorted(maps.Keys(labels)) {
		args = append(args, "--label", k+"="+labels[k])
	}
	if c.Dir != "" {
		args = append(args, "--cwd", c.Dir)
	}
	args = append(args, "--")
	args = append(args, herdrAppEnvArgv(c)...)
	out, err := a.run(ctx, args...)
	if err != nil {
		return "", err
	}
	var t struct {
		Address string `json:"address"`
	}
	if err := json.Unmarshal([]byte(out), &t); err != nil {
		return "", fmt.Errorf("hc run: invalid output: %w", err)
	}
	if t.Address == "" {
		return "", errors.New("hc run: no terminal address")
	}
	return t.Address, nil
}

// ShowPopupTerminal は、mod に popup_show を頼み、既に動いている端末 term（StartTerminal で起動したもの）を、
// OpenPopup と同じく herdr app の画面の中央の窓に出す（#459）。依頼は opts.Target の端末に書き、窓の大きさは opts.Width と opts.Height である。
// opts.Command と opts.KeepOnFailure は使わない（コマンドは既に動いている）。
// mod は、窓が既に開いていれば Busy を書き返し、ShowPopupTerminal は ErrPopupBusy を包んだ誤りを返す。
// 窓を出したら、OpenPopup の窓の端末と同じく、端末が無くなった（中のコマンドが終わった）ときに mod が窓を閉じる。
// mod が popup_show を知らなければ（古い mod）、ErrHerdrAppModOutdated を包んだ誤りを返す。
// 窓を開いている途中に利用者が閉じたら、ErrPopupClosed を包んだ誤りを返す（#468）。
//
// req: FR-332
func (a *HerdrApp) ShowPopupTerminal(ctx context.Context, opts PopupOptions, term string) error {
	if opts.Target == "" {
		return ErrNoTarget
	}
	if term == "" {
		return errors.New("mux: no terminal to show")
	}
	if err := checkPercent("width", opts.Width); err != nil {
		return err
	}
	if err := checkPercent("height", opts.Height); err != nil {
		return err
	}
	req := herdrAppRequest{Op: HerdrAppShowOp, Terminal: term, Width: opts.Width, Height: opts.Height}
	rep, err := a.ask(ctx, opts.Target, req)
	switch {
	case err == nil:
		return nil
	case rep.Busy:
		return fmt.Errorf("%w: %w", ErrPopupBusy, err)
	case strings.HasPrefix(rep.Error, herdrAppUnknownOp):
		return fmt.Errorf("%w: %w", ErrHerdrAppModOutdated, err)
	case rep.Error == herdrAppPopupClosed:
		return fmt.Errorf("%w: %w", ErrPopupClosed, err)
	}
	return err
}

var _ Resizer = (*HerdrApp)(nil)

// ResizePanes は、panes の端末のペイン（左から右へ隣り合う並び）の幅を、resizeTargets の狙いにし、動かした後の各端末の桁数を返す
// （拡張機能の pane/resize。#736。FR-451）。
//
// まず、各端末の今の桁数を、このホストの hc get で並べて読み（mod を待たずに読める）、resizeTargets で狙いを決める（狙いが 1 桁に
// 満たなければ、mod に頼まずに ErrResizeLayout を包んだ誤りを返す）。次に、最初の端末に resize の依頼（各端末の番地、狙い、今の桁数）を
// 書き、mod に並びの中の境目を pane.resize で動かさせる（herdr-app-mod/main.js の resizePanes。境目ごとに fitBorder で桁を読みながら
// 合わせる）。mod は動かし終えてから、動かした後の各端末の桁数を結果に書く。
// mod が resize を知らなければ（古い mod）、ErrHerdrAppModOutdated を包んだ誤りを返す（呼び出し側は対応していない誤りにする）。
// mod は、境目ごとに先に 1〜2 桁だけ動かして、指した 2 つの端末だけが変わることを確かめ、違えば（間に別のペインがある、順が違う、
// 上下に割った列をまたぐ）、それまでに動かした境目をすべて戻してから、結果の layout を真にした誤りを書く。このとき ErrResizeLayout を
// 包んだ誤りを返す。戻せなかったときは、mod の誤りの文に "could not restore" が入る（PR #743 のレビューの必須 1）。
//
// req: FR-451
func (a *HerdrApp) ResizePanes(ctx context.Context, panes []ResizePane) ([]int, error) {
	if len(panes) < 2 {
		return nil, fmt.Errorf("%w: %d panes", ErrResizeLayout, len(panes))
	}
	widths, err := a.terminalCols(ctx, panes)
	if err != nil {
		return nil, err
	}
	targets, err := resizeTargets(widths, panes)
	if err != nil {
		return nil, err
	}
	req := herdrAppRequest{Op: "resize"}
	for i, p := range panes {
		req.Panes = append(req.Panes, herdrAppResizePane{Terminal: p.Pane, Cells: targets[i], Now: widths[i]})
	}
	rep, err := a.ask(ctx, panes[0].Pane, req)
	switch {
	case err == nil:
	case strings.HasPrefix(rep.Error, herdrAppUnknownOp):
		return nil, fmt.Errorf("%w: %w", ErrHerdrAppModOutdated, err)
	case rep.Layout:
		return nil, fmt.Errorf("%w: %w", ErrResizeLayout, err)
	default:
		return nil, err
	}
	if len(rep.Cells) != len(panes) {
		return nil, fmt.Errorf("mux: the herdr app mod replied %d widths for %d panes", len(rep.Cells), len(panes))
	}
	return rep.Cells, nil
}

// terminalCols は、panes の各端末の桁数を、このホストの hc get で並べて読む（ResizePanes。#736）。読めない端末があれば誤りを返す。
func (a *HerdrApp) terminalCols(ctx context.Context, panes []ResizePane) ([]int, error) {
	cols := make([]int, len(panes))
	errs := make([]error, len(panes))
	done := make(chan struct{}, len(panes))
	for i, p := range panes {
		go func() {
			defer func() { done <- struct{}{} }()
			defer recoverPanic(a.onPanic)
			out, err := a.run(ctx, "get", p.Pane, "--json")
			if err != nil {
				errs[i] = err
				return
			}
			var t struct {
				Cols int `json:"cols"`
			}
			if err := json.Unmarshal([]byte(out), &t); err != nil || t.Cols <= 0 {
				errs[i] = fmt.Errorf("hc get %s: no cols in the output", p.Pane)
				return
			}
			cols[i] = t.Cols
		}()
	}
	for range panes {
		<-done
	}
	if err := errors.Join(errs...); err != nil {
		return nil, err
	}
	return cols, nil
}

// herdrAppEnvArgv は、c を、環境変数を env で足してから c.Args を起動する argv にする（hc run に渡す。作業ディレクトリは渡さない）。
// 環境変数は名前の順に並べる（テストで比べられるように）。
func herdrAppEnvArgv(c Command) []string {
	argv := []string{"env"}
	for _, name := range slices.Sorted(maps.Keys(c.Env)) {
		argv = append(argv, name+"="+c.Env[name])
	}
	return append(argv, c.Args...)
}

// FocusPane は、mod に focus を頼み、from の端末のペインから pane の端末のペインへフォーカスを移す。
// 依頼は from の端末に書く。
//
// req: FR-316
func (a *HerdrApp) FocusPane(ctx context.Context, from, pane string) error {
	if from == "" {
		return ErrNoTarget
	}
	_, err := a.ask(ctx, from, herdrAppRequest{Op: "focus", Terminal: pane})
	return err
}

// ClosePane は、hc kill で端末を終わらせる。herdr app は、端末が終わるとそのペインを閉じる。
func (a *HerdrApp) ClosePane(ctx context.Context, pane string) error {
	_, err := a.run(ctx, "kill", pane)
	return err
}

// PaneFocused は、mod に focused を頼み、pane の端末のペインにフォーカスがあるかを返す。依頼は pane の端末に書く。
// hc は herdr app のフォーカスを知らないためである。
func (a *HerdrApp) PaneFocused(ctx context.Context, pane string) (bool, error) {
	rep, err := a.ask(ctx, pane, herdrAppRequest{Op: "focused", Terminal: pane})
	if err != nil {
		return false, err
	}
	return rep.Focused, nil
}

// ask は、端末 target に依頼 req を書き、mod の結果を待って返す。
// ctx が終わるまでに結果が無ければ、依頼のラベルを消して ErrHerdrAppNoReply（mod が引き受けていれば ErrHerdrAppSlow）を包んだ誤りを返す
// （giveUp）。依頼を書く hc label の途中で ctx が終わったときも同じである（#1199）。
// 依頼を書く前に ctx が終わっていれば、hc を呼ばず、取り下げもせずに、ErrHerdrAppNoReply を包んだ誤りを返す。
// 結果の Error が空でなければ、それを誤りにして返す。
// 結果は、target のラベルの変化を hc events で待って読む（watchLabels。#465）。待てなければ herdrAppPoll ごとに hc get で読む。
// ctx に HerdrAppTiming があれば（WithHerdrAppTiming）、各段の長さを書く。
//
// req: FR-334, FR-335
func (a *HerdrApp) ask(ctx context.Context, target string, req herdrAppRequest) (herdrAppReply, error) {
	if req.ID == "" {
		req.ID = newHerdrAppID()
	}
	b, err := json.Marshal(req)
	if err != nil {
		return herdrAppReply{}, err
	}
	reqKey, repKey := HerdrAppRequestPrefix+req.ID, HerdrAppReplyPrefix+req.ID
	tm := herdrAppTimingOf(ctx)
	begun := time.Now()
	// 依頼を書く前に、target のラベルの変化を hc events で待ち始める（結果を書かれたらすぐ読む。#465）。
	// 待てなければ（hc events が無い、起動が遅い）、herdrAppPoll ごとに hc get で読む今までの形にする。
	w := a.watchLabels(ctx, target)
	var events <-chan map[string]string
	interval := herdrAppPoll
	if w != nil {
		defer w.stop()
		events = w.labels
		interval = herdrAppWatchPoll
	}
	if tm != nil {
		tm.Op, tm.Events, tm.Watch, tm.Terminal = req.Op, w != nil, time.Since(begun), req.Terminal
	}
	if err := ctx.Err(); err != nil {
		// 依頼を書く前に ctx が終わった。消すラベルが無いので、取り下げない（server の終わりで、順を待っていた操作の数だけ取り下げを待たない）。
		return herdrAppReply{}, fmt.Errorf("%w (%s %s): the request was not written: %w", ErrHerdrAppNoReply, req.Op, target, err)
	}
	if _, err := a.run(ctx, "label", target, reqKey+"="+string(b), HerdrAppPendingLabel+"=1"); err != nil {
		if ctx.Err() != nil {
			// hc label が終わる前に ctx が終わった。hc が書いた後に止めたなら依頼が残っているので、結果を待つ間に終わったときと同じく取り下げる。
			return herdrAppReply{}, a.giveUp(ctx, target, req, false, fmt.Errorf("%w: could not write the request: %w", ctx.Err(), err), nil)
		}
		return herdrAppReply{}, err
	}
	claimKey := herdrAppClaimPrefix + req.ID
	started := time.Now()
	if tm != nil {
		tm.Written = started.Sub(begun)
	}
	marked := started
	claimed := false
	tick := time.NewTicker(interval)
	defer tick.Stop()
	for {
		var labels map[string]string
		select {
		case <-ctx.Done():
			return herdrAppReply{}, a.giveUp(ctx, target, req, claimed, ctx.Err(), nil)
		case l, ok := <-events:
			if !ok {
				// hc events が終わった。読みに行く形に戻す。
				events = nil
				tick.Reset(herdrAppPoll)
				continue
			}
			labels = l
		case <-tick.C:
		}
		if labels == nil {
			var err error
			if labels, err = a.labels(ctx, target); err != nil {
				if ctx.Err() != nil {
					continue
				}
				return herdrAppReply{}, err
			}
		}
		v, ok := labels[repKey]
		if !claimed && (ok || labels[claimKey] != "") && tm != nil {
			tm.Claimed = time.Since(begun)
		}
		if !ok && labels[claimKey] != "" {
			claimed = true
		}
		if ok && tm != nil {
			tm.Replied = time.Since(begun)
		}
		if !ok && !claimed && time.Since(started) >= herdrAppClaimWait {
			// HerdrAppWait の間、どの mod も引き受けない。mod が入っていないとみなす。
			return herdrAppReply{}, a.giveUp(ctx, target, req, false, fmt.Errorf("no mod claimed the request in %v", herdrAppClaimWait),
				fmt.Errorf("a mod claimed the request just as the %v limit for a claim passed", herdrAppClaimWait))
		}
		if !ok {
			if time.Since(marked) >= herdrAppMark && labels[HerdrAppPendingLabel] != "1" {
				if _, err := a.run(ctx, "label", target, HerdrAppPendingLabel+"=1"); err == nil {
					marked = time.Now()
				}
			}
			continue
		}
		_, _ = a.run(ctx, "label", target, repKey+"=")
		var rep herdrAppReply
		if err := json.Unmarshal([]byte(v), &rep); err != nil {
			return herdrAppReply{}, fmt.Errorf("mux: invalid reply from the herdr app mod: %w", err)
		}
		if tm != nil && len(rep.Diag) > 0 {
			tm.Diag = rep.Diag
			if len(rep.Diag) > herdrAppDiagMax {
				// 写さなかったことを記録に残す（記録に材料が無い理由が分かるように。PR #474 の再レビューの推奨 1）。
				tm.Diag = json.RawMessage(fmt.Sprintf(`{"error":"diag too long (%d bytes)"}`, len(rep.Diag)))
			}
		}
		if rep.Error != "" {
			return rep, fmt.Errorf("herdr app %s: %s", req.Op, rep.Error)
		}
		return rep, nil
	}
}

// giveUp は、端末 target に書いた依頼 req の待ちを打ち切る。依頼を取り下げ（withdraw）、打ち切った理由 why を包んだ誤りを返す。
// 誤りは、mod が依頼を引き受けたのを見ていれば（待つ間に見たことを claimed で受けるか、取り下げのときに見れば）ErrHerdrAppSlow を、
// 見ていなければ ErrHerdrAppNoReply を包む。取り下げの hc label が失敗してラベルが残ったかもしれないときは、その誤りも包む
// （この層は記録を持たないので、呼び出し側が記録と画面に出す誤りに残す）。
// whySeen は、取り下げのときに引き受けを見た場合に、why の代わりに包む理由である。why が「引き受けなかった」ことを述べるときに渡す。
// nil なら why のままにする。
func (a *HerdrApp) giveUp(ctx context.Context, target string, req herdrAppRequest, claimed bool, why, whySeen error) error {
	seen, werr := a.withdraw(ctx, target, HerdrAppRequestPrefix+req.ID, HerdrAppReplyPrefix+req.ID)
	kind := ErrHerdrAppNoReply
	if claimed || seen {
		kind = ErrHerdrAppSlow
	}
	if seen && whySeen != nil {
		why = whySeen
	}
	err := fmt.Errorf("%w (%s %s): %w", kind, req.Op, target, why)
	if werr != nil {
		return fmt.Errorf("%w (could not withdraw the request: %w)", err, werr)
	}
	return err
}

// herdrAppWatchPoll は、hc events でラベルの変化を待てているときに、念のため hc get で読みに行く間隔である（#465）。
// hc events の知らせを取りこぼしても、この間隔で結果に気づく。
// テストは長くする（hc events だけで結果に気づくことを確かめる）。
var herdrAppWatchPoll = 500 * time.Millisecond

// herdrAppWatchStart は、hc events が最初の 1 行（今の様子）を出すのを待つ上限である（#465）。
// これまでに出なければ、hc events を止めて読みに行く形にする（依頼を書くのを長く待たせない）。
const herdrAppWatchStart = 300 * time.Millisecond

// HerdrAppTiming は、mod への 1 回の依頼の各段の長さである（#465）。WithHerdrAppTiming で ctx に入れると、依頼（ask）が書き込む。
// 長さはどれも依頼を始めた時刻からで、server の時計で測る（mod の時計とずれない）。
type HerdrAppTiming struct {
	// Op は、依頼の操作である。
	Op string
	// Events は、結果を hc events で待てたことを表す。false なら herdrAppPoll ごとに hc get で読んだ。
	Events bool
	// Watch は hc events を待ち始めるまで、Written は依頼を書き終えるまで、Claimed は mod の引き受けの印か結果を見るまで、
	// Replied は結果を読むまでの長さである。見なかった段は 0 である。
	Watch, Written, Claimed, Replied time.Duration
	// Diag は、結果に mod が書いた窓の大きさの材料（herdrAppReply.Diag。#473）である。無ければ nil で、herdrAppDiagMax を超えれば
	// 写さずに、超えたことを表す { error } にする。
	Diag json.RawMessage
	// Terminal は、依頼の terminal（popup_show で窓に出す端末の番地）である。記録の opened の行と component_size の行を突き合わせるのに使う（#473）。
	Terminal string
}

type herdrAppTimingKey struct{}

// WithHerdrAppTiming は、t に依頼の各段の長さを書かせる ctx を返す（#465。server が調べるための記録に書く）。
func WithHerdrAppTiming(ctx context.Context, t *HerdrAppTiming) context.Context {
	return context.WithValue(ctx, herdrAppTimingKey{}, t)
}

// herdrAppTimingOf は、ctx の HerdrAppTiming を返す。無ければ nil を返す。
func herdrAppTimingOf(ctx context.Context) *HerdrAppTiming {
	t, _ := ctx.Value(herdrAppTimingKey{}).(*HerdrAppTiming)
	return t
}

// herdrAppWatch は、1 つの端末のラベルの変化を hc events で待つものである（watchLabels）。
type herdrAppWatch struct {
	// labels は、変化の後のラベルを送る。hc events が終わったら閉じる。
	labels chan map[string]string
	cancel context.CancelFunc
	done   chan struct{}
}

// stop は、hc events を止め、読む goroutine が終わるのを待つ。
func (w *herdrAppWatch) stop() {
	w.cancel()
	<-w.done
}

// watchLabels は、端末 target のラベルの変化を hc events --json --terminal で待ち始める（#465。FR-334）。
// hc events は最初に今の様子を 1 行出し、ラベルが変わるたびに type が labels の行（data.labels に変わった後のラベル）を出す
// （2026-11-30 にこのホストの hc 0.1.22 で、自分で起動したラベルの無い端末で確かめた）。最初の 1 行が herdrAppWatchStart の間に
// 出なければ（hc events が無い、遅い）、止めて nil を返す。呼び出し側は、使い終えたら stop を呼ぶ。
func (a *HerdrApp) watchLabels(ctx context.Context, target string) *herdrAppWatch {
	if !filepath.IsAbs(a.Bin) {
		return nil
	}
	cctx, cancel := context.WithCancel(ctx)
	cmd := exec.CommandContext(cctx, a.Bin, "events", "--json", "--terminal", target) //nolint:gosec // 実行するのは hc で、引数は本体が組み立てたもの
	out, err := cmd.StdoutPipe()
	if err != nil {
		cancel()
		return nil
	}
	if err := cmd.Start(); err != nil {
		cancel()
		return nil
	}
	w := &herdrAppWatch{labels: make(chan map[string]string, 1), cancel: cancel, done: make(chan struct{})}
	ready := make(chan struct{})
	go func() {
		defer close(w.done)
		defer close(w.labels)
		defer func() { _ = cmd.Wait() }()
		defer cancel() // panic で抜けるときも hc events を止め、上の Wait を待たせずにプロセスを終わらせる
		defer recoverPanic(a.onPanic)
		sc := bufio.NewScanner(out)
		sc.Buffer(make([]byte, 0, 64*1024), 4<<20)
		first := true
		for sc.Scan() {
			if first {
				// 無い端末なら、最初の行が誤りの JSON（{"error":{"kind":"not_found",…}}）になる。待てないので終える。
				if hcErrorLine(sc.Bytes()) {
					break
				}
				first = false
				close(ready)
				continue
			}
			var ev struct {
				Params struct {
					Type     string `json:"type"`
					Terminal string `json:"terminal"`
					Data     struct {
						Labels map[string]string `json:"labels"`
					} `json:"data"`
				} `json:"params"`
			}
			if json.Unmarshal(sc.Bytes(), &ev) != nil || ev.Params.Type != "labels" || ev.Params.Terminal != target ||
				ev.Params.Data.Labels == nil {
				continue
			}
			// 読む側が遅れたら、古いラベルを捨てて新しいラベルだけを残す（読む側が欲しいのは今のラベル）。
			select {
			case <-w.labels:
			default:
			}
			select {
			case w.labels <- ev.Params.Data.Labels:
			case <-cctx.Done():
				return
			}
		}
		cancel()
		// 読み終えた（hc events が終わった）後の行は無い。標準出力の残りは捨てる。
		_, _ = io.Copy(io.Discard, out)
	}()
	timer := time.NewTimer(herdrAppWatchStart)
	defer timer.Stop()
	select {
	case <-ready:
		return w
	case <-w.done:
	case <-timer.C:
	}
	w.stop()
	return nil
}

// hcErrorLine は、hc が出した 1 行 line が誤りの JSON（{"error":{…}}）かを返す。
func hcErrorLine(line []byte) bool {
	var t struct {
		Error json.RawMessage `json:"error"`
	}
	return json.Unmarshal(line, &t) == nil && len(t.Error) > 0 && string(t.Error) != "null"
}

// herdrAppWithdrawWait は、withdraw が hc の 1 回の呼び出しを待つ上限である。
// withdraw は、hc get、hc kill、hc label の最大 3 回を続けて呼ぶ。ask の戻りと server の終わり（server.Server.PrepareClose）が、待ちを
// 打ち切った後に遅れる長さの上限は、この 3 倍である。hc がまったく応答しないときは、hc get が失敗して hc kill を呼ばないので、2 回分になる。
const herdrAppWithdrawWait = time.Second

// herdrAppWithdrawContext は、withdraw が hc を 1 回呼ぶごとに、その 1 回だけに使う ctx を作る（期限は herdrAppWithdrawWait）。
// テストは、期限の無い ctx と、始めから終わっている ctx に替え、機械の速さに依らずに確かめる。
var herdrAppWithdrawContext = func(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(ctx, herdrAppWithdrawWait)
}

// withdraw は、待ちを打ち切った依頼を取り下げる。期限を過ぎた ctx では hc を呼べないので、ctx の終わりを引き継がず、短い期限で呼ぶ。
// 期限は、hc の 1 回の呼び出しごとに付ける（herdrAppWithdrawContext）。1 つの期限を分け合うと、hc get と hc kill が遅いだけで、
// 最後の hc label を呼べずに依頼が残り、後から引き受けた mod が、待つ人のいないペインを開くことがある（#1181）。
// 依頼と結果のラベルを消す。打ち切る直前に mod が処理を終えていて、結果に新しいペインの端末があれば、そのペインを hc kill で閉じる
// （待つ人のいない新しいペインを残さない。PR #441 のレビューの推奨 3）。
// mod が処理の途中なら、その後に書く結果とペインは残りうる（mod は pane.split の直前に依頼のラベルを読み直して、この窓を狭める）。
// 引き受けの印は、mod ごとの印（herdrAppClaimPrefix）も、読んだラベルにあるものをすべて消す（#793）。読んだ後に書かれた印は、書いた mod が
// 依頼の無いことに気づくか、処理を終えたときに消す。
// claimed は、読んだラベルに、mod の引き受けの印か結果があったことを表す。hc get で読めなければ false である。
// err は、ラベルを消す hc label の誤りである。nil でなければ、依頼のラベルが残っているかもしれない。
func (a *HerdrApp) withdraw(ctx context.Context, target, reqKey, repKey string) (claimed bool, err error) {
	ctx = context.WithoutCancel(ctx)
	run := func(args ...string) error {
		cctx, cancel := herdrAppWithdrawContext(ctx)
		defer cancel()
		_, err := a.run(cctx, args...)
		return err
	}
	claimKey := herdrAppClaimPrefix + strings.TrimPrefix(reqKey, HerdrAppRequestPrefix)
	args := []string{"label", target, reqKey + "=", repKey + "=", claimKey + "="}
	getCtx, cancel := herdrAppWithdrawContext(ctx)
	labels, gerr := a.labels(getCtx, target)
	cancel()
	if gerr == nil {
		var rep herdrAppReply
		v, ok := labels[repKey]
		claimed = ok || labels[claimKey] != ""
		if ok && json.Unmarshal([]byte(v), &rep) == nil && rep.Terminal != "" && rep.Terminal != target {
			_ = run("kill", rep.Terminal)
		}
		for _, k := range slices.Sorted(maps.Keys(labels)) {
			if strings.HasPrefix(k, claimKey+".") {
				args = append(args, k+"=")
			}
		}
	}
	return claimed, run(args...)
}

// herdrAppClaimPrefix は、mod が依頼を引き受けた印のラベルの名前の前置きである（後ろに依頼の番号）。
// split と resize では、mod はほかに、後ろに「.」と mod ごとの値を足した名前の印も書く（2 台の PC の mod のうち 1 つだけが処理するため。
// #793。herdr-app-mod/main.js の claim）。
// 本体は書かず、待ちを打ち切るときに依頼と一緒に消す（引き受けた mod が途中で止まっても印を残さない）。
const herdrAppClaimPrefix = "vi-imitation.claim."

// labels は、hc get で端末 terminal のラベルを読む。
func (a *HerdrApp) labels(ctx context.Context, terminal string) (map[string]string, error) {
	out, err := a.run(ctx, "get", terminal, "--json")
	if err != nil {
		return nil, err
	}
	var t struct {
		Labels map[string]string `json:"labels"`
	}
	if err := json.Unmarshal([]byte(out), &t); err != nil {
		return nil, fmt.Errorf("hc get: invalid output: %w", err)
	}
	return t.Labels, nil
}

// runOut は、run と同じく hc を起動し、誤りで終わったときも標準出力を返す（hc は誤りを標準出力の JSON にも出す）。
func (a *HerdrApp) runOut(ctx context.Context, args ...string) (string, error) {
	if !filepath.IsAbs(a.Bin) {
		return "", fmt.Errorf("hc %s: hc not found in PATH", args[0])
	}
	cmd := exec.CommandContext(ctx, a.Bin, args...) //nolint:gosec // 実行するのは hc で、引数は本体が組み立てたもの
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	if err != nil {
		msg := strings.TrimSpace(cmp.Or(stderr.String(), stdout.String()))
		if msg == "" {
			return stdout.String(), fmt.Errorf("hc %s: %w", args[0], err)
		}
		return stdout.String(), fmt.Errorf("hc %s: %s: %w", args[0], msg, err)
	}
	return stdout.String(), nil
}

// herdrAppErrorText は、hc が標準出力に出した誤りの JSON（{"error":{"kind":…,"message":…}}）を「kind: message」の文言にする。
// 誤りの JSON でなければ空を返す。
func herdrAppErrorText(out string) string {
	var t struct {
		Error *struct {
			Kind    string `json:"kind"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if json.Unmarshal([]byte(out), &t) != nil || t.Error == nil {
		return ""
	}
	if t.Error.Kind == "" {
		return t.Error.Message
	}
	return strings.TrimSuffix(t.Error.Kind+": "+t.Error.Message, ": ")
}

// run は、hc を args で起動し、標準出力を返す。
func (a *HerdrApp) run(ctx context.Context, args ...string) (string, error) {
	if !filepath.IsAbs(a.Bin) {
		// PATH を引き直して別の hc を呼ばない（lookPath）。
		return "", fmt.Errorf("hc %s: hc not found in PATH", args[0])
	}
	cmd := exec.CommandContext(ctx, a.Bin, args...) //nolint:gosec // 実行するのは hc で、引数は本体が組み立てたもの
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		// hc（0.1.22）は --json のときに誤りを標準出力の JSON に出し、標準エラー出力は空にする（PR #462 のレビューの推奨 2）。
		msg := cmp.Or(strings.TrimSpace(stderr.String()), herdrAppErrorText(stdout.String()))
		if msg == "" {
			return "", fmt.Errorf("hc %s: %w", args[0], err)
		}
		return "", fmt.Errorf("hc %s: %s: %w", args[0], msg, err)
	}
	return stdout.String(), nil
}

// herdrAppScript は、新しいペインの端末で動かす sh のスクリプトである。引数は、作業ディレクトリ（空なら移らない）、hc の実行ファイル、
// 依頼した元の端末の番地、依頼の番号、起動するコマンドの順である。
// 最初に、自分の端末（HC_TERMINAL_ID）が元の端末と違えば、ラベル HerdrAppSplitLabel=<依頼の番号> を付ける。
// mod は pane.split の戻り値に頼らず、このラベルで新しい端末を見つける（#444）。
// コマンドを動かし、終わったら、自分の端末（HC_TERMINAL_ID）が元の端末と違うときだけ hc kill で終わらせて、同じ終了コードで終わる。
// herdr app の pane.split が argv を利用者の対話のシェルの中で動かす（tab.new の argv はそうだと herdr app の AGENTS.md にある）なら、
// コマンドが終わってもシェルが残ってペインが閉じない。見比べの版のペインは、拡張機能が buffer/dispose で版を閉じると client が終わり
// （editor の bufferDisposeRequest）、ペインが閉じる前提なので、端末を終わらせてペインを確かに閉じる（PR #441 のレビューの必須 3）。
// argv がそのまま動く場合も、自分の端末を終わらせるだけなので害は無い。元の端末と同じ番地なら（HC_TERMINAL_ID を引き継いだなど）終わらせない。
const herdrAppScript = `[ -z "$1" ] || cd -- "$1" || exit; hc=$2; from=$3; id=$4; shift 4; ` +
	`own=; if [ -n "$HC_TERMINAL_ID" ] && [ "$HC_TERMINAL_ID" != "$from" ]; then own=$HC_TERMINAL_ID; fi; ` +
	`[ -z "$own" ] || "$hc" label "$own" "` + HerdrAppSplitLabel + `=$id" >/dev/null 2>&1; ` +
	`"$@"; s=$?; [ -z "$own" ] || "$hc" kill "$own" >/dev/null 2>&1; exit "$s"`

// herdrAppArgv は、c を、herdr app の pane.split の argv に渡す形にする。bin は hc の実行ファイル、from は依頼した元の端末の番地、
// id は依頼の番号である。
// pane.split は作業ディレクトリと環境変数を受け付けないので、sh で c.Dir へ移り、env で c.Env を足してから c.Args を起動する（herdrAppScript）。
// 環境変数は名前の順に並べる（テストで比べられるように）。
func herdrAppArgv(c Command, bin, from, id string) []string {
	argv := []string{"sh", "-c", herdrAppScript, "sh", c.Dir, bin, from, id, "env"}
	names := make([]string, 0, len(c.Env))
	for name := range c.Env {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		argv = append(argv, name+"="+c.Env[name])
	}
	return append(argv, c.Args...)
}
