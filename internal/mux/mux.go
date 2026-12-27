// Package mux は、端末多重化ソフト（tmux、herdr、herdr app）を操作する層である（基本設計 1.3。FR-66、FR-67、FR-316）。
//
// server だけがこの層を使う。拡張機能はこの層を直接使わず、本体へのリクエスト（pane/open、popup/open）で頼む（FR-115）。
// このパッケージは、どのペインに何を出すかを知らない。呼び出し側が、起動するコマンドと環境変数を渡す。
//
// # 実装
//
// Detect が環境変数から、tmux 用、herdr 用、herdr app 用、どれでもないときの 4 つの実装のどれかを選ぶ。
// 判定の順は、server のソケットのパスの規則（基本設計 1.2）と同じく、tmux、herdr、herdr app、どれでもない、の順である。
//
//   - tmux: tmux のコマンドを、環境変数 TMUX の先頭のソケットのパスを -S に渡して起動する（tmux.go）
//   - herdr: herdr の socket API（protocol 22）へ、改行で区切った JSON のリクエストを送る（herdr.go）
//   - herdr app: herdr app の mod に、hc のラベルで依頼を受け渡す（herdrapp.go）
//   - どちらでもない（FR-60）: どの操作も ErrUnsupported を返す
//
// # 並行性
//
// メソッドは複数の goroutine から同時に呼んでよい（tmux の実装が持つ、開いたポップアップの表は mutex で守る）。
// どの操作も外部のコマンドかソケットを使うので時間がかかる。
// イベントループ（基本設計 2.1）から同期で呼ばず、別の goroutine で呼んで結果をチャネルで受ける前提である。
package mux

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"strings"
)

// Kind は、端末多重化ソフトの種類である。
type Kind int

// 端末多重化ソフトの種類。
const (
	// KindNone は、端末多重化ソフトの外である（FR-60）。
	KindNone Kind = iota
	// KindTmux は、tmux の中である。
	KindTmux
	// KindHerdr は、herdr の中である。
	KindHerdr
	// KindHerdrApp は、herdr app（GUI の herdr。端末のサーバーは herdr-core）の中である（#440）。
	KindHerdrApp
)

// String は、種類の名前を返す。
func (k Kind) String() string {
	switch k {
	case KindNone:
		return "none"
	case KindTmux:
		return "tmux"
	case KindHerdr:
		return "herdr"
	case KindHerdrApp:
		return "herdr-app"
	}
	return "unknown"
}

// ErrUnsupported は、端末多重化ソフトの外（FR-60）で、操作ができないことを表す。
// 呼び出し側は、ポップアップを編集の client の画面の中央に描くなど、代わりの手段を取る（基本設計 1.2、1.4）。
var ErrUnsupported = errors.New("mux: no terminal multiplexer")

// ErrPopupBusy は、ポップアップが既に開いていて、新しいポップアップを開けなかったことを表す。
// tmux も herdr も、1 つの画面（tmux の client、herdr の端末）にポップアップを 1 つしか開かない。
// herdr app の mod も、1 つの herdr app に自分の窓を 1 つしか開かない（#452）。
var ErrPopupBusy = errors.New("mux: a popup is already open")

// ErrFocusAfterSplit は、Mux.SplitPane がペインを開いた後に、SplitOptions.Focus のとおりにフォーカスを移せなかったことを表す
// （herdr の Left。PR #438 のレビューの推奨 2）。このとき SplitPane は新しいペインの識別子も返し、ペインと中のコマンドは動いている。
// 呼び出し側は、開けなかった扱いにせず、警告に留める。
var ErrFocusAfterSplit = errors.New("mux: could not move the focus after the split")

// ErrNoTarget は、元の client のペイン（SplitOptions.Target、PopupOptions.Target）が空であることを表す。
var ErrNoTarget = errors.New("mux: empty target pane")

// Direction は、ペインを分割する向きである。
type Direction int

// 分割の向き。新しいペインは、元のペインの右、下、左のどれかに開く。
const (
	// Right は、元のペインの右に開く（tmux の split-window -h、herdr の right）。
	Right Direction = iota
	// Down は、元のペインの下に開く（tmux の split-window -v、herdr の down）。
	Down
	// Left は、元のペインの左に開く（tmux の split-window -h -b）。
	// herdr 0.9.0 の plugin.pane.open は分割の向きに right と down しか受け付けないので、herdr では右に開いてから
	// pane.swap で元のペインと入れ替え、Focus のとおりにフォーカスを移し直す（Herdr.SplitPane。#437）。
	Left
)

// Command は、ペインかポップアップの中で起動するコマンドである。
type Command struct {
	// Args は、起動するプログラムとその引数である。空にしない。
	// 端末多重化ソフトにはシェルのコマンドの文字列として渡すので、各要素はシェルの引用で囲んで渡す。
	Args []string
	// Env は、足す環境変数である（server のソケットのパス VI_IMITATION_SOCKET など。基本設計 1.3）。
	Env map[string]string
	// Dir は、起動するディレクトリである。空なら端末多重化ソフトの既定に任せる。
	Dir string
}

// SplitOptions は、ペインを分割して開くときの指定である。
type SplitOptions struct {
	// Target は、分割する元のペインの識別子である（元の client のペイン）。空にしない（ErrNoTarget）。
	// server は、server を起動した編集の client より長く動き（FR-61）、そのペインは閉じたり別の window へ動いたり（FR-112）するので、
	// Mux.CurrentPane（server の環境変数のペイン）を既定にせず、常に元の client のペインを渡す。
	Target string
	// Direction は、分割の向きである。
	Direction Direction
	// Size は、新しいペインの大きさを、分割する向きの元のペインの大きさに対する百分率（1〜100）で表す。
	// 0 なら端末多重化ソフトの既定に任せる。
	// herdr 0.9.0 は、プラグインのペインを分割で開くときの大きさを受け付けないので、herdr では無視する。
	// herdr app では、mod が割った後に境目を動かして合わせる（#570。合わせられなければ半分のまま）。
	// Cells があるときは、Cells の上限として扱う（splitCells）。
	Size int
	// Cells は、新しいペインの大きさを、分割する向きの桁数（Right と Left）か行数（Down）で表す（#642。FR-411）。
	// ペインとペインの境目の線は含まない（tmux の pane_width と pane_height と同じ数え方）。
	// 0 か、Whole が 0 なら読まず、Size で割る。Size の百分率（0 なら 50%）と、元のペインに 1 桁（1 行）を残す大きさを上限にする（splitCells）。
	// tmux は split-window -l に桁数（行数）をそのまま渡す。herdr app は、Whole に対する百分率に直して依頼の size に入れる
	// （mod は百分率から狙いの桁数を作るので、mod を変えずに済む）。herdr app では、出来上がりが Cells を下回らないよう狙いを 1 足し
	// （herdrAppSplitTarget）、1〜2 桁（行）大きく開くことがある。上限ちょうどのときは 1 小さく、上限を 1 超えて開くこともある。herdr 0.9.0 は Size と同じく無視する。
	Cells int
	// Whole は、分割する前の元のペインの、分割する向きの桁数（行数）である（Cells の上限と、herdr app の百分率の換算に使う）。
	// 呼び出し側（server）が、元のペインの client の端末の大きさから渡す。client の端末の大きさは、直前の分割や左隣の幅の戻し
	// （Tmux.restoreLeftNeighbor）の後の大きさとずれうるので、tmux は分割の直前に読んだ実際のペインの大きさで置き換える（PR #646 のレビューの必須 1）。
	Whole int
	// Command は、新しいペインで起動するコマンドである。
	Command Command
	// Focus は、新しいペインへフォーカスを移すかである。
	Focus bool
	// Keep は、Focus が false のときにフォーカスを残すペインの識別子である（#584。pane/open の Anchor で、カーソルのあるペインと別の
	// ペインを割るとき）。空なら、Target に残す（今までどおり）。
	// tmux は、split-window -d がアクティブなペインを変えないので読まない。herdr は、左の入れ替えの後にフォーカスを移し直す先にする。
	// herdr app は、依頼の keep に入れ、mod がフォーカスを戻す先にする（keep を読まない古い mod は Target に戻す）。
	Keep string
	// Transient は、新しいペインが、閉じては同じ元のペインから開き直されるペインであることを表す（diff/start の版のペイン。#439）。
	// tmux で Left に開くときだけ使う。次に Left で開くときに、このペインがまだ左隣にあれば、閉じかけとみて閉じるのを待ってから
	// 左隣のペインの幅を戻す（Tmux.SplitPane）。pane/open で開くペイン（木など。開いたまま残す）では false にする。
	// herdr app の層は読まない。herdr app では、呼び出し側（server）が Restore を埋める（#735）。
	Transient bool
	// Restore は、Left で開くときに、新しいペインと元のペインの幅を、前に同じ元のペインの左に開いた Transient のペインが閉じる直前の
	// 幅に戻す指定である（#735。FR-450）。零値なら戻さない。
	// herdr app の層だけが読み、依頼の restore に入れる（mod が割った後に境目を動かして合わせる）。tmux は restoreLeftNeighbor で
	// 左隣の幅を戻すので読まず、herdr（CLI）は大きさを受け付けないので読まない。
	Restore SplitRestore
}

// SplitRestore は、SplitOptions.Restore の幅である（#735。FR-450）。
// herdr app は、閉じたペインの幅を左隣と元のペインのどちらへ渡すかの規則が分かっていない（#735 の issue の表）。どちらへ渡っても合うように、
// 割った後の新しいペインと元のペインの桁数を、閉じる直前の桁数に合わせる。新しいペインと元のペインの和が足りない分は、閉じた幅を受け取った
// 左隣（Others に閉じる直前の桁があり、その分だけ広がったペイン）から取り戻す。受け取ったペインを確かめられなければ、左隣は動かさない。
type SplitRestore struct {
	// New は、新しいペインの桁数（前に開いたペインが閉じる直前の桁数）である。0 なら戻さない。
	New int
	// Target は、元のペインの桁数（前に開いたペインが閉じる直前の元のペインの桁数）である。0 なら戻さない。
	Target int
	// Gone は、前に開いて閉じたペインの識別子（herdr app の端末の番地）である。mod は、このペインがまだ画面にあれば、
	// 閉じ切るのを待ってから割る。空なら待たない。
	Gone string
	// Others は、前に開いたペインが閉じる直前の、ほかのペイン（server に繋いだ client のペイン。変更ファイルの木など）の識別子ごとの
	// 桁数である。mod は、今の桁と比べて、閉じたペインの幅をどのペインが受け取ったかを確かめる。nil なら、左隣から取り戻さない。
	Others map[string]int
}

// ok は、r が戻す指定を持つか（New と Target がどちらも 1 以上か）を返す。
func (r SplitRestore) ok() bool { return r.New > 0 && r.Target > 0 }

// PopupOptions は、画面の中央のポップアップを開くときの指定である（FR-67）。
type PopupOptions struct {
	// Target は、ポップアップを開いた元のペイン（元の client のペイン）の識別子である。空にしない（ErrNoTarget。SplitOptions.Target と同じ理由）。
	// tmux では、このペインの window を表示している tmux の client の上に開く。
	// herdr 0.9.0 は、ポップアップをアクティブなペインの上にしか開けないので、herdr では使わない。
	// このため herdr では、キーを受けてから開くまでの間に利用者が別のタブへ移ると、移った先のタブの上に開く。
	Target string
	// Width と Height は、端末全体に対する百分率（1〜100）である。0 なら端末多重化ソフトの既定に任せる。
	Width, Height int
	// Command は、ポップアップの中で起動するコマンドである。コマンドが終わるとポップアップは閉じる。
	Command Command
	// KeepOnFailure は、コマンドが 0 でない終了コードで終わったときに、ポップアップを閉じずに残すことを表す（FR-168）。
	// 残したポップアップには、コマンドの最後の出力と、終了コードと閉じ方の案内が見えたままになり、利用者が何かキーを打つと閉じる。
	// tmux も herdr も、コマンドを同じ sh のスクリプトで包む（keepOnFailure）。
	// false なら、終了コードに依らずコマンドが終わると閉じる（tmux の display-popup -E。部品の client）。
	KeepOnFailure bool
}

// Mux は、端末多重化ソフトを操作する口である（基本設計 1.3）。
//
// ペインの識別子は、tmux では %1 のようなペインの ID、herdr では wW:p7 のようなペインの ID である。
type Mux interface {
	// Kind は、端末多重化ソフトの種類を返す。
	Kind() Kind

	// CurrentPane は、Detect に渡した環境変数のペインの識別子を返す。
	// 編集の client が起動したときに、server へ自分のペインを知らせる（基本設計 1.2）のに使う。
	// server の中で呼ぶと、server を起動した編集の client のペインが返り、今の元の client のペインとは限らない。
	CurrentPane(ctx context.Context) (string, error)

	// Unit は、Detect に渡した環境変数のペインの、server の単位（tmux の window、herdr のタブ）を、
	// ほかの単位と区別できる文字列で返す（基本設計 1.2）。
	// 編集の client が起動したときに、この文字列から server のソケットのパスを作る（FR-59）のに使う。
	// 端末多重化ソフトのサーバー（tmux のソケット、herdr のソケット）が異なれば、識別子が同じでも文字列は異なる。
	Unit(ctx context.Context) (string, error)

	// SplitPane は、ペインを分割して開き、中でコマンドを起動し、新しいペインの識別子を返す。
	// コマンドが終わるとペインは閉じる。
	// 開いた後にフォーカスだけを移せなかったときは、新しいペインの識別子と ErrFocusAfterSplit を包んだ誤りを返す。
	SplitPane(ctx context.Context, opts SplitOptions) (string, error)

	// OpenPopup は、画面の中央のポップアップを開き、中でコマンドを起動する（FR-67、FR-168）。
	// コマンドが終わるとポップアップは閉じる（PopupOptions.KeepOnFailure なら、0 で終わったときだけ閉じる）。
	// 中のコマンドが起動したら、終わりを待たずに戻る。
	// ポップアップが既に開いていて開けないときは ErrPopupBusy を返す。開いているのが誰のポップアップでも同じである。
	OpenPopup(ctx context.Context, opts PopupOptions) error

	// ClosePopup は、開いているポップアップを外から閉じる。target は、OpenPopup の PopupOptions.Target と同じものを渡す。
	//
	// tmux では、この層が target に開いたポップアップがまだ開いているときだけ閉じ、そうでなければ何もせずに nil を返す。
	// herdr では、開いているポップアップを、誰が開いたものかを問わず閉じる（popup.close は引数を取らず、
	// 開いたポップアップの ID も返らないため。herdr 0.9.0）。利用者が入れた他のプラグイン（starkeep など）のポップアップも閉じうる。
	// herdr app では、mod が target の端末から開いた窓だけを閉じる（#452）。
	// このため server が自分のポップアップを閉じるときは、ポップアップの部品の client へ server のソケットで終わりを伝える形を基本にし、
	// ClosePopup は部品の client が応答しないときの最後の手段にする。
	ClosePopup(ctx context.Context, target string) error

	// FocusPane は、from のペインから pane のペインへフォーカスを移す（FR-63）。
	// ペインが別の window（タブ）にあれば、その window（タブ）へ移る。移せないときは誤りを返す。
	// from は、操作を受けた元の client のペインで、空にしない（ErrNoTarget）。
	// tmux では、from のペインの window を表示している tmux の client を切り替える。herdr では使わない。
	FocusPane(ctx context.Context, from, pane string) error

	// ClosePane は、ペインを閉じる。
	ClosePane(ctx context.Context, pane string) error

	// PaneFocused は、ペインが利用者の見ているアクティブなペインかを返す（#244）。
	// tmux では、そのペインが window のアクティブなペインで、その window をどれかの tmux の client が表示していることである。
	// herdr では、pane.get の focused である。ペインが無ければ誤りを返す。
	// ペインの部品で選んだ後に元の client のペインへフォーカスを戻す前に、利用者がまだそのペインにいるかを確かめるのに使う。
	PaneFocused(ctx context.Context, pane string) (bool, error)
}

// FocusEventer は、中のペインへフォーカスの通知（DECSET 1004 の CSI I と CSI O）を送る設定かを読める端末多重化ソフトの層である
// （tmux の focus-events。#669。herdr と herdr app は持たない）。設定は読むだけで変えない。
type FocusEventer interface {
	// FocusEvents は、中のペインへフォーカスの通知を送る設定なら true を返す。
	FocusEvents(ctx context.Context) (bool, error)
}

// Resizer は、左から右へ隣り合って並ぶペインの幅を変えられる端末多重化ソフトの層である（拡張機能の pane/resize。#736。FR-451）。
// tmux と herdr app が持つ。herdr（CLI）と端末多重化ソフトの外は持たない（呼び出し側は対応していない誤りにする）。
type Resizer interface {
	// ResizePanes は、panes のペイン（左から右へ、間に境目の線だけを挟んで隣り合う並び）の幅を、各要素の指定（resizeTargets）にし、
	// 動かした後の各ペインの桁数を panes と同じ順で返す。並びの中の境目だけを動かし、並びの外側の境目は動かさない。
	// 境目を動かし終えてから戻る。並んでいない、狙いが 1 桁に満たないときは ErrResizeLayout を包んだ誤りを返す。
	ResizePanes(ctx context.Context, panes []ResizePane) ([]int, error)
}

// ResizePane は、Resizer.ResizePanes の 1 つのペインと、その幅の指定である（#736）。
type ResizePane struct {
	// Pane は、ペインの識別子（tmux のペインの ID、herdr app の端末の番地）である。
	Pane string
	// Cells は、狙いの桁数（境目の線を含まない）である。0 なら Percent か残りで決める。
	Cells int
	// Percent は、狙いの、並びの合計の桁数に対する百分率である。0 なら Cells か残りで決める。
	Percent int
}

// ErrResizeLayout は、Resizer.ResizePanes のペインが左から右へ隣り合って並んでいないか、狙いの幅が 1 桁に満たないことを表す（#736）。
var ErrResizeLayout = errors.New("mux: the panes cannot be resized as requested")

// resizeTargets は、今の桁数 widths のペインの並びの、各ペインの狙いの桁数を返す（#736。決め方は ext の paneresize.go の doc と同じ）。
// 並びの合計 T は widths の和で、変わらない。Cells があれば Cells、Percent があれば (T × Percent + 50) / 100、どちらも無いペインは
// 残りを floor(R × (i + 1) / k) − floor(R × i / k) で等分する。どちらも無いペインが無ければ、最も右のペインを残りにする。
// 狙いのどれかが 1 桁に満たなければ、ErrResizeLayout を包んだ誤りを返す。
//
// req: FR-451
func resizeTargets(widths []int, panes []ResizePane) ([]int, error) {
	if len(widths) != len(panes) || len(panes) < 2 {
		return nil, fmt.Errorf("%w: %d panes for %d widths", ErrResizeLayout, len(panes), len(widths))
	}
	total := 0
	for _, w := range widths {
		total += w
	}
	targets := make([]int, len(panes))
	var share []int
	fixed := 0
	for i, p := range panes {
		switch {
		case p.Cells > 0:
			targets[i] = p.Cells
		case p.Percent > 0:
			targets[i] = (total*p.Percent + 50) / 100
		default:
			share = append(share, i)
			continue
		}
		fixed += targets[i]
	}
	if len(share) == 0 {
		last := len(panes) - 1
		fixed -= targets[last]
		share = []int{last}
	}
	rest := total - fixed
	if rest < len(share) {
		return nil, fmt.Errorf("%w: the panes are %d cells in all, and %d cells are left for %d panes", ErrResizeLayout, total, rest, len(share))
	}
	k := len(share)
	for j, i := range share {
		targets[i] = rest*(j+1)/k - rest*j/k
	}
	for i, t := range targets {
		if t < 1 {
			return nil, fmt.Errorf("%w: pane %d would be %d cells", ErrResizeLayout, i, t)
		}
	}
	return targets, nil
}

// ScreenWidther は、ポップアップを出す端末の幅を返せる端末多重化ソフトの層である（tmux。herdr は持たない）。
// PopupOptions.Width の百分率は端末の幅に対するものなので、開くポップアップの幅を前もって知るのに使う（FR-149）。
type ScreenWidther interface {
	// ScreenWidth は、OpenPopup で target のペインの上にポップアップを出す先の端末の列数を返す。
	ScreenWidth(ctx context.Context, target string) (int, error)
}

// PopupWaiter は、開いた中央のポップアップの中のコマンドが終わるのを待てる端末多重化ソフトの層である（:terminal.popup。FR-168）。
// いま実装するのは herdr app だけである。tmux と herdr（CLI）と端末多重化ソフトの外は持たない（呼び出し側は Mux.OpenPopup で開き、終わりを待たない）。
type PopupWaiter interface {
	// OpenPopupTerminal は、Mux.OpenPopup と同じくポップアップを開き、中のコマンドが動く端末の識別子を返す。誤りも Mux.OpenPopup と同じである。
	// ポップアップを開いたが端末の識別子が分からないときは、空の文字列と nil を返す（呼び出し側は終わりを待てない）。
	OpenPopupTerminal(ctx context.Context, opts PopupOptions) (string, error)

	// WaitTerminal は、OpenPopupTerminal が返した端末 term が終わるまで待ち、終わったら nil を返す。
	// ctx が終わったら ctx.Err() を返す。端末の状態を続けて読めなければ、待つのをやめてその誤りを返す。
	WaitTerminal(ctx context.Context, term string) error
}

// PopupStandby は、コマンドを画面に出さない端末で前もって起動しておき、後からその端末を中央のポップアップに出せる端末多重化ソフトの層である
// （中央のポップアップの部品の client を待たせる。#459。FR-332）。
// いま実装するのは herdr app だけである。tmux と herdr（CLI）と端末多重化ソフトの外は持たない（呼び出し側は、開くたびに Mux.OpenPopup で起動する）。
//
// Mux を含むのは、待たせた端末を同じ層で終わらせる（Mux.ClosePane に端末の識別子を渡す）ためと、呼び出し側が、
// ポップアップが既に開いているときに開き直す処理を Mux.OpenPopup と共有するためである。
type PopupStandby interface {
	Mux

	// ModOps は、端末多重化ソフトの側で本体の依頼を受けるプラグイン（herdr app の mod）が、いま受け付ける操作の名前を返す。
	// ポップアップを開けるかと、ShowPopupTerminal を使えるか（HerdrAppShowOp があるか）を、開く前に確かめるのに使う。
	// target は、依頼を出すペインの識別子で、空にしない（ErrNoTarget）。
	// プラグインが操作の名前の問いに答えない古いものなら nil と nil を、プラグインが無いなど、問えなかったときは nil と誤りを返す。
	ModOps(ctx context.Context, target string) ([]string, error)

	// StartTerminal は、c を画面に出さない端末で起動し、端末の識別子を返す。labels は、端末に付ける名前と値の組である。
	// 端末は、ShowPopupTerminal で出すまで画面に出ない。中のコマンドが終わると端末は無くなる。
	StartTerminal(ctx context.Context, c Command, labels map[string]string) (string, error)

	// ShowPopupTerminal は、StartTerminal で起動した端末 term を、Mux.OpenPopup と同じ中央のポップアップに出す。
	// opts は Target と Width と Height だけを使う（コマンドは既に動いている）。中のコマンドが終わるとポップアップは閉じる。
	// ポップアップが既に開いていて出せないときは ErrPopupBusy を、開いている途中に利用者が閉じたときは ErrPopupClosed を、
	// プラグインがこの操作を受け付けない古いものなら ErrHerdrAppModOutdated を包んだ誤りを返す。
	ShowPopupTerminal(ctx context.Context, opts PopupOptions, term string) error
}

// Option は、[Detect] に渡す設定である。
type Option func(*options)

type options struct {
	onPanic func()
}

// WithPanicHook は、この層が起こす goroutine が panic したときに、その goroutine の上で f を呼んでから、同じ値で panic を続けさせる。
// panic を止めはしない。端末を持つプロセスが、どの goroutine の panic でも端末を元に戻してから終わるために使う
// （基本設計 8 章。rpc.WithPanicHook と同じ形）。
// f は、どの goroutine からも、何度呼ばれてもよいものにする。nil なら何もしない（既定）。
func WithPanicHook(f func()) Option {
	return func(o *options) { o.onPanic = f }
}

// recoverPanic は、この層が起こす goroutine の始めに defer で呼ぶ（他の defer より後に書き、先に動かす）。
// panic していれば、WithPanicHook の onPanic を呼んでから、同じ値で panic を続ける。
func recoverPanic(onPanic func()) {
	if onPanic == nil {
		return
	}
	if p := recover(); p != nil {
		onPanic()
		panic(p)
	}
}

// Detect は、環境変数から端末多重化ソフトを判定し、その実装を返す。
// getenv には os.Getenv を渡す。テストでは偽の環境を渡す。
//
//   - TMUX と TMUX_PANE があれば tmux（tmux のソケットのパスは TMUX の最初のカンマの前）
//   - HERDR_ENV が 1 で、HERDR_PANE_ID と HERDR_SOCKET_PATH があれば herdr
//   - TMUX も HERDR_ENV も無く、HC_TERMINAL_ID と HC_TERMINAL_SOCKET があれば herdr app（#440）
//   - どれでもなければ、どの操作も ErrUnsupported を返す実装
//
// herdr app の判定に TMUX と HERDR_ENV が無いことを求めるのは、herdr app の端末の中で tmux か herdr を起動したとき、
// 中のプロセスにも HC_TERMINAL_ID が残るためである。tmux か herdr の環境変数がそろわない（herdr のポップアップの中など）ときは、
// herdr app のペインを割ると外側の端末を割ることになるので、どれでもない扱いにする。
//
// req: FR-316
func Detect(getenv func(string) string, opts ...Option) Mux {
	var o options
	for _, opt := range opts {
		opt(&o)
	}
	if tmux, pane := getenv("TMUX"), getenv("TMUX_PANE"); tmux != "" && pane != "" {
		socket, _, _ := strings.Cut(tmux, ",")
		return &Tmux{Bin: "tmux", Socket: socket, Pane: pane, onPanic: o.onPanic}
	}
	if getenv("HERDR_ENV") == "1" {
		if pane, socket := getenv("HERDR_PANE_ID"), getenv("HERDR_SOCKET_PATH"); pane != "" && socket != "" {
			return &Herdr{Socket: socket, Pane: pane}
		}
	}
	if getenv("TMUX") == "" && getenv("HERDR_ENV") == "" {
		if terminal, socket := getenv("HC_TERMINAL_ID"), getenv("HC_TERMINAL_SOCKET"); terminal != "" && socket != "" {
			return &HerdrApp{Bin: lookPath("hc", getenv("PATH")), Socket: socket, Terminal: terminal, onPanic: o.onPanic}
		}
	}
	return None{}
}

// lookPath は、path（環境変数 PATH の値）のディレクトリから、実行できる name の絶対パスを探す。見つからなければ空を返す。
// herdr app の層は、hc を Detect のときに決めた絶対パスで呼び、呼ぶたびに PATH を引き直さない。
// テストが偽の hc を PATH に置いて層を作ったとき、テストが終わって PATH が戻った後に残った待ちが、
// 打った人の PATH の本物の hc を呼ばないためである（PR #441 のレビューの必須 1）。
func lookPath(name, path string) string {
	for _, dir := range filepath.SplitList(path) {
		if !filepath.IsAbs(dir) {
			continue
		}
		p := filepath.Join(dir, name)
		if fi, err := os.Stat(p); err == nil && fi.Mode().IsRegular() && fi.Mode().Perm()&0o111 != 0 {
			return p
		}
	}
	return ""
}

// None は、端末多重化ソフトの外（FR-60）の実装である。Kind を除くどの操作も ErrUnsupported を返す。
type None struct{}

var _ Mux = None{}

// Kind は KindNone を返す。
func (None) Kind() Kind { return KindNone }

// CurrentPane は ErrUnsupported を返す。
func (None) CurrentPane(context.Context) (string, error) { return "", ErrUnsupported }

// Unit は ErrUnsupported を返す。
func (None) Unit(context.Context) (string, error) { return "", ErrUnsupported }

// SplitPane は ErrUnsupported を返す。
func (None) SplitPane(context.Context, SplitOptions) (string, error) { return "", ErrUnsupported }

// OpenPopup は ErrUnsupported を返す。
func (None) OpenPopup(context.Context, PopupOptions) error { return ErrUnsupported }

// ClosePopup は ErrUnsupported を返す。
func (None) ClosePopup(context.Context, string) error { return ErrUnsupported }

// FocusPane は ErrUnsupported を返す。
func (None) FocusPane(context.Context, string, string) error { return ErrUnsupported }

// ClosePane は ErrUnsupported を返す。
func (None) ClosePane(context.Context, string) error { return ErrUnsupported }

// PaneFocused は ErrUnsupported を返す。
func (None) PaneFocused(context.Context, string) (bool, error) { return false, ErrUnsupported }

// keepScript は、PopupOptions.KeepOnFailure のときにポップアップのコマンドを包む sh のスクリプトである（FR-168）。
// 引数のコマンドを動かし、0 で終わればそのまま終わる（ポップアップが閉じる）。
// 0 でなければ、終了コードと閉じ方を出し、端末を 1 文字ずつ読む形にして、何かキーを 1 つ読んでから同じ終了コードで終わる。
// キーを待つ前に、コマンドの実行中に打って端末に溜まっていた入力を、待たずに読む形（min 0 time 0）で読み捨てる。
// 溜まった入力で、出力を読む前に閉じないためである（PR #323 の再レビューの推奨。実行中の j 1 つで閉じた）。
// 1 回の読み捨ては 4096 バイトまでで、それより多く溜まっていれば残りで閉じうる。
// :! の後の問い（internal/client の handover.go）と同じく終了コードを出し、q で閉じる癖のある TUI の利用者が q でも閉じられるように、
// Enter に限らずどのキーでも閉じる。端末でなければ（テスト）stty は失敗し、標準入力の 1 バイトを読む。
//
// tmux の display-popup -EE（0 で終わったときだけ閉じる）は、残したポップアップに閉じ方を出さず、Escape と C-c でしか閉じない
// （2026-11-21 に tmux 3.6 で確かめた。q、Enter、Space では閉じなかった。PR #323 のレビュー）。herdr 0.9.0 のプラグインのポップアップには
// 同じ指定が無い。このため、どちらもこのスクリプトで包み、tmux は display-popup -E で開く。
const keepScript = `"$@"; s=$?; [ "$s" -eq 0 ] && exit 0; ` +
	`printf '\nシェルが %d を返しました\n閉じるには何かキーを押してください' "$s"; ` +
	`stty -icanon -echo min 0 time 0 2>/dev/null && dd bs=4096 count=1 >/dev/null 2>&1; ` +
	`stty min 1 2>/dev/null; dd bs=1 count=1 >/dev/null 2>&1; exit "$s"`

// herdrPaneEnv は、herdr のポップアップの中へ下のペインの識別子を渡す環境変数の名前である（InPane）。
const herdrPaneEnv = "VI_IMITATION_MUX_PANE"

// EnvInPopup は、InPane が端末多重化ソフトのポップアップの中のコマンドに足す印の環境変数の名前である。値は "1" である。
// ポップアップの中で起動した vi-imitation（中の client）が、自分のペインの識別子が下のペインのものであって、
// ペインを分けたり、フォーカスを移したり、端末多重化ソフトのポップアップを重ねたりする先にできないことを知るのに使う（FR-354）。
const EnvInPopup = "VI_IMITATION_IN_POPUP"

// herdrPaneScript は、herdrPaneEnv の値を HERDR_PANE_ID に入れてから、引数のコマンドを exec する sh のスクリプトである（InPane）。
const herdrPaneScript = `HERDR_PANE_ID=$` + herdrPaneEnv + `; export HERDR_PANE_ID; unset ` + herdrPaneEnv + `; exec "$@"`

// InPane は、ペイン pane の上に開くポップアップの中で c を起動したときに、c とその子のプロセスが、pane で起動したプロセスと同じく
// 端末多重化ソフトと自分のペインを判定できる（Detect が同じ実装を選び、Unit が pane の window かタブを返す）ように、
// c の環境変数を足すか、c を包んだコマンドを返す（FR-168）。端末多重化ソフトの外（None）なら c をそのまま返す。
// ポップアップの中で起動した vi-imitation が、pane で起動したときと同じ server（同じ window かタブの server。FR-59）に繋ぐためである。
//
// tmux 3.6 の display-popup は、ポップアップの中に TMUX は入れるが、TMUX_PANE は入れない（中の TMUX_PANE は tmux のグローバルな環境の値で、
// ふつうは無い。2026-11-21 に確かめた。PR #323 の再レビュー）。このため -e で TMUX_PANE に pane を入れる。
// herdr 0.9.0 のプラグインのポップアップには、HERDR_ENV と HERDR_SOCKET_PATH は入るが HERDR_PANE_ID は入らず、plugin.pane.open の env で
// HERDR_PANE_ID を渡しても中のプロセスに届かなかった（2026-11-21 に確かめた。ほかの名前の環境変数は届いた）。
// このため別の名前（herdrPaneEnv）で渡し、中で HERDR_PANE_ID に入れ直してから c を exec する sh のスクリプト（herdrPaneScript）で包む。
// herdr app の窓（HerdrApp.OpenPopup）の端末は hc run で起動した別の端末で、中の HC_TERMINAL_ID はその端末の番地になり、
// herdr app のタブのラベル（herdr.tab）も無い。このため HC_TERMINAL_ID に pane を入れる（env で足すので、hc run の入れた値より後に効く。FR-327）。
//
// どの実装でも、印の環境変数 EnvInPopup を足す。中で起動した vi-imitation は、pane を自分のペインとして server に知らせるが、
// そのペインは下のペインで、ポップアップの裏にある。印で、ペインを分ける・フォーカスを移す・ポップアップを重ねる先にしないことを知る（FR-354）。
// 端末多重化ソフトの外（None）では、ポップアップを開かないので印も足さない。
//
// req: FR-327, FR-354
func InPane(m Mux, pane string, c Command) Command {
	switch m.(type) {
	case *HerdrApp:
		c.Env = withEnv(c.Env, "HC_TERMINAL_ID", pane)
	case *Tmux:
		c.Env = withEnv(c.Env, "TMUX_PANE", pane)
	case *Herdr:
		c.Env = withEnv(c.Env, herdrPaneEnv, pane)
		c.Args = append([]string{"sh", "-c", herdrPaneScript, "sh"}, c.Args...)
	default:
		return c
	}
	c.Env = withEnv(c.Env, EnvInPopup, "1")
	return c
}

// withEnv は、env の写しに name=value を足したものを返す。
func withEnv(env map[string]string, name, value string) map[string]string {
	out := make(map[string]string, len(env)+1)
	maps.Copy(out, env)
	out[name] = value
	return out
}

// keepOnFailure は、c のコマンドを keepScript で包んだコマンドを返す。
func keepOnFailure(c Command) Command {
	c.Args = append([]string{"sh", "-c", keepScript, "sh"}, c.Args...)
	return c
}

// shellJoin は、args の各要素を POSIX のシェルの単一引用で囲み、空白でつないだ 1 つのコマンドの文字列にする。
// 引用の要らない文字だけの要素は囲まない。
func shellJoin(args []string) string {
	quoted := make([]string, len(args))
	for i, a := range args {
		quoted[i] = shellQuote(a)
	}
	return strings.Join(quoted, " ")
}

// shellQuote は、s を POSIX のシェルで 1 つの語として読まれる形にする。
func shellQuote(s string) string {
	if s == "" {
		return "''"
	}
	safe := true
	for _, r := range s {
		if !isShellSafe(r) {
			safe = false
			break
		}
	}
	if safe {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// isShellSafe は、r がシェルの引用なしで書いてよい文字かを返す。
// = は含めない。先頭の語の a=b は、シェルが環境変数の代入として読むためである。
func isShellSafe(r rune) bool {
	switch {
	case 'a' <= r && r <= 'z', 'A' <= r && r <= 'Z', '0' <= r && r <= '9':
		return true
	}
	return strings.ContainsRune("-_./:@%+,", r)
}

// checkCommand は、元のペインと起動するコマンドが空でないことを確かめる。
func checkCommand(target string, c Command) error {
	if target == "" {
		return ErrNoTarget
	}
	if len(c.Args) == 0 {
		return errors.New("mux: empty command")
	}
	return nil
}

// splitDefaultPercent は、SplitOptions.Cells の上限の百分率の、Size が 0 のときの値である（Size を省いた分割と同じ半分。#642）。
const splitDefaultPercent = 50

// splitCells は、SplitOptions の Cells と Whole と Size から、新しいペインの大きさの桁数（行数）を返す（#642）。
// Cells か Whole が 0 以下なら 0 を返し、呼び出し側は今までどおり Size で割る。
// 上限は、Whole の Size %（Size が 0 なら splitDefaultPercent %。端数は切り捨て。tmux の -l の百分率と同じ）と、
// 元のペインに 1 桁（1 行）と境目の 1 桁（1 行）を残す Whole − 2 の小さい方である。1 未満にはしない。
//
// req: FR-411
func splitCells(o SplitOptions) int {
	if o.Cells <= 0 || o.Whole <= 0 {
		return 0
	}
	return max(min(o.Cells, splitLimit(o)), 1)
}

// splitLimit は、splitCells の上限（Whole の Size %（0 なら splitDefaultPercent %）と Whole − 2 の小さい方）を返す。
func splitLimit(o SplitOptions) int {
	pct := o.Size
	if pct == 0 {
		pct = splitDefaultPercent
	}
	return min(o.Whole*pct/100, o.Whole-2)
}

// checkPercent は、百分率の指定が 0〜100 であることを確かめる。
func checkPercent(name string, v int) error {
	if v < 0 || v > 100 {
		return errors.New("mux: " + name + " must be between 0 and 100")
	}
	return nil
}
