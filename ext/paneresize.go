package ext

import (
	"errors"
	"fmt"
)

// 開いているペインの幅を変える口（API 0.46.0 で足した。#736。FR-451。基本設計 5.3 の「#736 のペインの幅を変える pane/resize」）。
//
// 拡張機能は pane/resize（拡張機能 → 本体）で、左から右へ隣り合って並ぶ 2 つ以上のペインと、それぞれの幅の指定を 1 回で渡す。
// 本体は、並びの中の境目（隣り合う 2 つのペインの間の境目）だけを端末多重化ソフトで動かし、各ペインを指定の幅にする。
// 境目を動かす順は本体が決めるので、拡張機能は呼ぶ順を考えなくてよい。
//
// # ペインの指し方
//
// PaneSize の View か Buffer のどちらか一方で指す。
//
//   - View: その拡張機能が pane/open で開き、分割したペインに出している部品の ID（PaneOpenResult.View）。中央のポップアップに出した部品
//     （PaneCenter、端末多重化ソフトの外、ペインを開けなかった）と、ペインの部品の client がまだ繋いでいない部品（pane/open の応答の直後）は
//     指せない。ほかの拡張機能の部品も指せない
//   - Buffer: そのバッファをタブに持つ編集の client のペイン（PaneOpenParams.Anchor と同じ指し方）。見比べ（diff/start）の版のバッファや、
//     ファイルのバッファを指す。ポップアップの中の client（端末多重化ソフトのポップアップの中で起動した vi-imitation）のタブのバッファは指せない
//
// # 大きさの数え方
//
// 幅は、端末の桁数で数える。ペインとペインの境目の線は数えない（PaneOpenParams.Cells と同じ数え方。tmux の pane_width と、
// herdr app のペインの端末の桁）。
// 並びの合計 T は、指したペインの今の桁数の和である（境目の線を含まない）。並びの外側の境目（最も左のペインの左の境目と、最も右の
// ペインの右の境目）は動かさないので、T は変わらず、並びの外のペイン（左にあるシェルなど）の幅も変わらない。
// 各ペインの狙いの桁数は、次の順に決める。
//
//  1. Cells があるペインは、その桁数にする
//  2. Percent があるペインは、T の Percent %（桁未満は四捨五入。(T × Percent + 50) / 100 の切り捨て）にする
//  3. どちらも無いペインは、T から 1 と 2 の和を引いた残り R を等分する。どちらも無いペインが k 個なら、左から i 番目（0 から数える）は
//     floor(R × (i + 1) / k) − floor(R × i / k) 桁である（端数は右のペインに寄る）
//  4. どちらも無いペインが 1 つも無ければ、最も右のペインを「どちらも無いペイン」として扱う（その Cells と Percent は読まない）。
//     並びの合計が変わらないので、最も右のペインは残りになる
//
// 狙いのどれかが 1 桁に満たないとき（指定の和が T を超えるなど）は、どの境目も動かさずに誤りで断る。
//
// 例: mrreview-vi の「木を、木と版とファイルの幅の合計の 30% にし、版とファイルを残りの半分ずつにする」は、1 回の呼び出しで
// Panes に {View: 木, Percent: 30}、{Buffer: 版}、{Buffer: ファイル} を左から並べる。木の左にシェルのペインがあっても、シェルの幅は変わらない。
//
// # 応答の時機と結果
//
// 本体は、境目を動かし終えてから応答する（PaneOpenParams.Wait と同じ考え方）。結果の PaneResizeResult.Cells は、動かした後に
// 端末多重化ソフトから読んだ各ペインの桁数（Panes と同じ順）である。
//
//   - tmux: 境目を桁数で動かすので、狙いのとおりになる。待つ上限は 2 秒である
//   - herdr app: 境目を px で動かし、桁を読み直して合わせる（mod の fitBorder）。ペインの px の端数のため、狙いと 1 桁違うペインが
//     あることがある。mod に頼むので、応答は秒の単位になりうる（偽の herdr app で、hc の 1 回が約 90 ms のとき 3 つのペインで約 1.2 秒）。
//     待つ上限は 40 秒である。並びの外側の境目（最も左のペインの左など）を動かさないことは変わらない
//   - herdr（CLI）と端末多重化ソフトの外: 大きさを変える手段が無いので、ErrorCodePaneUnsupported の誤りで断る
//
// 同じ端末多重化ソフトの上の pane/resize は 1 つずつ処理する。処理中のペインの分割（pane/open、diff/start、:diffsplit など）があれば、
// その終わりを待ってから始め、pane/resize の処理の間に頼まれた分割は、pane/resize の終わりを待ってから分割する（境目の動かし方が混ざらない）。
// 応答を待つ間も、本体はキーとほかのリクエストを処理する。ext/server の Server.ResizePanes には、40 秒より短い期限の ctx を渡さない
// （分割の終わりを待つときは、その分さらに遅れうる）。
//
// # 誤りのコード
//
// 誤りで断るときは、どのペインの幅も変えない（変えられなかったときは、誤りの文にそう書く）。
//
//   - JSON-RPC の Invalid params（-32602）: PaneResizeParams.Validate を通らない、知らない部品か中央のポップアップの部品か
//     部品の client がまだ繋いでいない部品を View で指した、どの client のタブでもないバッファを Buffer で指した、同じペインを 2 回指した、
//     指したペインが左から右へ隣り合って並んでいない（間に別のペインがある、順が違う、上下に割った列をまたぐ）、狙いが 1 桁に満たない。
//     tmux では並びを読んで動かす前に確かめる。window をズームしているときは、並びを読めないので、ズーム中であることを誤りの文に書いて断る
//     （ズームは解かない）。herdr app では並びを読めないので、境目ごとに先に 1〜2 桁だけ動かして、指した 2 つのペインだけが変わることを
//     確かめ、違えば、それまでに動かした境目をすべて戻してから断る
//   - ErrorCodePaneUnsupported（-32002）: 端末多重化ソフトの外、herdr（CLI）、resize を知らない古い herdr app の mod
//   - JSON-RPC の Internal error（-32603）: 端末多重化ソフトの操作に失敗した（herdr app の mod が応答しない、境目を動かせなかったなど）。
//     herdr app では、それまでに動かした境目を戻してから断る
//
// # 古い本体での見分け方
//
// 古い本体（0.45.0 まで）は pane/resize に MethodNotFound（-32601）の誤りで答える。使う拡張機能は、InitializeParams.APIVersion を
// VersionLess で "0.46.0" と比べるか、誤りの応答を見る。どちらの場合も、本体は何も動かさない。
//
// # 動かした後の幅と、見比べの版の開き直し
//
// 動かした後の幅は、見比べの版（diff/start）を開き直すときに戻す幅（tmux の左隣の幅の覚え。herdr app の閉じる直前の幅。FR-450）にも入る。
// 版を閉じて開き直しても、動かす前の幅へは戻らない。版が閉じている間にファイルのペインの幅を変えたときは、次に版を開くときに、
// ファイルのペインを半分に割る（版とファイルが同じ幅になる）。

// MethodPaneResize は、拡張機能から本体へのリクエストである。params は PaneResizeParams、result は PaneResizeResult。
// 左から右へ隣り合って並ぶ 2 つ以上のペインの幅を、1 回で変える（API 0.46.0 で足した。#736。FR-451）。
// ペインは、その拡張機能が pane/open で開いた部品の ID（PaneSize.View）か、そのバッファをタブに持つ client のペイン（PaneSize.Buffer。
// PaneOpenParams.Anchor と同じ）で指す。幅は境目の線を含まない桁数で数え、指したペインの桁数の和（並びの合計）は変わらない
// （並びの外側の境目は動かさないので、並びの外のペインの幅は変わらない）。各ペインの狙いは、Cells があればその桁数、Percent があれば
// 並びの合計の Percent %（四捨五入）、どちらも無ければ残りの等分（端数は右へ）で、どちらも無いペインが無ければ最も右のペインが残りになる。
// 本体は境目を動かす順を決め、動かし終えてから、動かした後の各ペインの桁数（PaneResizeResult.Cells）で応答する。tmux では狙いのとおり、
// herdr app では狙いと 1 桁違うペインがあることがあり、応答は秒の単位になりうる（待つ上限 40 秒）。
// 誤りは、params の誤り・指せないペイン・隣り合っていない並び・1 桁に満たない狙いが Invalid params（-32602）、端末多重化ソフトの外と
// herdr（CLI）と resize を知らない古い herdr app の mod が ErrorCodePaneUnsupported（-32002）、端末多重化ソフトの操作の失敗が
// Internal error（-32603）である。古い本体（0.45.0 まで）は MethodNotFound（-32601）で答えるので、要る版を VersionLess で
// initialize の apiVersion と "0.46.0" と比べる。詳しくは ext の paneresize.go の冒頭の doc にある。
const MethodPaneResize = "pane/resize"

// ErrorCodePaneUnsupported は、端末多重化ソフトがペインの大きさを変えられないときに、本体が pane/resize を断る誤りの応答の code である
// （API 0.46.0 で足した。#736）。JSON-RPC 2.0 で実装が定める誤りの範囲（-32000〜-32099）の値である。
// 端末多重化ソフトの外、herdr（CLI）、resize を知らない古い herdr app の mod のときに返す。同じ環境で繰り返しても通らない。
// ext/server を使う拡張機能は、server.IsPaneUnsupported で見分けられる。
const ErrorCodePaneUnsupported int64 = -32002

// PaneResizeParams は、pane/resize の params である。
type PaneResizeParams struct {
	// Panes は、幅を変えるペインを、左から右への並びの順に並べたものである（2 つ以上）。隣り合うペインは、間に境目の線だけを挟んで
	// 接していなければならない（間に別のペインがあれば断る）。
	Panes []PaneSize `json:"panes"`
}

// PaneSize は、pane/resize の 1 つのペインと、その幅の指定である。
type PaneSize struct {
	// View は、ペインを、その拡張機能が pane/open で開いた部品の ID で指す。Buffer と併せない。
	View ViewID `json:"view,omitempty"`
	// Buffer は、ペインを、そのバッファをタブに持つ編集の client のペインで指す（PaneOpenParams.Anchor と同じ）。View と併せない。
	Buffer BufferID `json:"buffer,omitempty"`
	// Cells は、狙いの幅の桁数（境目の線を含まない）である。0（省く）なら Percent か残りで決める。Percent と併せない。
	Cells int `json:"cells,omitempty"`
	// Percent は、狙いの幅の、並びの合計（指したペインの桁数の和）に対する百分率（1〜100）である。0（省く）なら Cells か残りで決める。
	Percent int `json:"percent,omitempty"`
}

// PaneResizeResult は、pane/resize の result である。
type PaneResizeResult struct {
	// Cells は、動かした後の各ペインの桁数である（PaneResizeParams.Panes と同じ順）。herdr app では、狙いと 1 桁違うことがある。
	Cells []int `json:"cells"`
}

// Validate は、Panes の数と、各要素の指し方と幅の指定を検査する。百分率の和が 100 を超えるときと、同じ部品か同じバッファを 2 回指すときも誤りにする。
func (p *PaneResizeParams) Validate() error {
	if len(p.Panes) < 2 {
		return errors.New("panes には隣り合うペインを 2 つ以上並べる")
	}
	pct := 0
	views := map[ViewID]bool{}
	bufs := map[BufferID]bool{}
	for i, s := range p.Panes {
		switch {
		case s.View == 0 && s.Buffer == 0:
			return fmt.Errorf("panes[%d] に view も buffer も無い", i)
		case s.View != 0 && s.Buffer != 0:
			return fmt.Errorf("panes[%d] に view と buffer の両方がある", i)
		case s.Cells < 0:
			return fmt.Errorf("panes[%d] の cells %d は 0 以上でない", i, s.Cells)
		case s.Percent < 0 || s.Percent > 100:
			return fmt.Errorf("panes[%d] の percent %d は 0〜100 でない", i, s.Percent)
		case s.Cells > 0 && s.Percent > 0:
			return fmt.Errorf("panes[%d] に cells と percent の両方がある", i)
		case s.View != 0 && views[s.View]:
			return fmt.Errorf("panes[%d] の view %d は 2 回目である", i, s.View)
		case s.Buffer != 0 && bufs[s.Buffer]:
			return fmt.Errorf("panes[%d] の buffer %d は 2 回目である", i, s.Buffer)
		}
		views[s.View], bufs[s.Buffer] = true, true
		pct += s.Percent
	}
	if pct > 100 {
		return fmt.Errorf("percent の和 %d は 100 を超える", pct)
	}
	return nil
}
