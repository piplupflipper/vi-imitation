package ext

import (
	"fmt"
	"path/filepath"
)

// 拡張機能がファイルと行を指定してブレークポイントを足し、消す口（API 0.45.0 で足した。#721。FR-443、FR-444。
// 基本設計 5.3 の「#721 のブレークポイントを足し、消す口」）。
//
// 拡張機能は breakpoint/edit（拡張機能 → 本体）で、足すものと消すものの一覧を渡す。本体は、パスと行を確かめた後、
// 本体の操作 breakpoint.toggle（OpBreakpointToggle）の提供者（標準では DAP の拡張機能）へ、breakpoint/apply（本体 → 拡張機能）で
// 中継し、提供者の結果を breakpoint/edit の結果として返す。ブレークポイントの列は提供者が持ち、本体は持たない（基本設計 6.4）。
//
//   - 行は 1 から数えたファイルの行（Vim と同じ数え方）である。そのファイルを本体が開いていれば、開いているバッファの行
//     （保存していない編集を含む、利用者に見えている行）を指す
//   - 足すものは、指定した行に「ある」状態にする。既にあれば何も変えない。口で足したものがあれば、Condition を書けばその条件を
//     置き換える。利用者が手で置いたもの（breakpoint.toggle、breakpoint.conditional）があれば、Condition を書いても条件を含めて
//     何も変えず、手で置いたもののまま残す（後で口から消しても消えない）
//   - 提供者は、口で足したブレークポイントに、足したときに指定された行を覚える。デバッグアダプターが行を移しても（Python の docstring の
//     行に置くと def の行へ移る）、編集で行がずれても、指定した行で消せる
//   - 消すものは、口で足したもののうち、今の行か、足したときに指定した行が一致するものだけを消す。利用者が手で置いたものは、
//     行が一致しても消さない（口で足した後に、利用者が消して置き直したものも、手で置いたものになる）。指定していない行のものも変えない
//   - 口で足したものを、利用者が breakpoint.toggle、breakpoint.clear、DAP のペインの区画で消すのは、今までどおりできる
//   - 口で足したものが移った先に、利用者が手で置いたものがあれば、1 つにまとめて手で置いたものを残し、指定の行は忘れる
//   - 消すもので、一致するものが無かった要素（手で置いたものしか無い行を含む）は、結果の NotFound で返す（OK は true のまま）
//   - 制約: 口で足したものが編集で別の行へずれた後に、同じ行へ足し直しても、覚えた指定の行で「既にある」と扱い、その行には置かない（#724）
//   - 同じリクエストの中では、消すものを先に、足すものを後に当てる（同じ行を両方に書けば、足した状態になる）
//   - 開いていないファイルにも置ける。そのファイルを後で開いたときに印が出る（FR-444）
//   - 失敗（提供者が無い、パスが絶対パスでない、行が 1 未満、足すファイルが無いか通常のファイルでない、足す行がファイルの行数を超える、
//     提供者が breakpoint/apply を知らない）は、誤りの応答でなく、OK を false にした結果と理由（Reason）で返す。そのときは何も変えない
//     （ただし、ファイルの種類で提供者が分かれ、一方の提供者だけが失敗したときは、成功した提供者の分は変わる）
//   - 置いた結果（デバッグアダプターが検証したか）は返さない。印の種類（SignBreakpoint、SignBreakpointUnverified）で見える
//
// 古い本体（0.44.0 まで）は breakpoint/edit に MethodNotFound の誤りで答え、breakpoint/apply を送らない。
// 使う拡張機能は、InitializeParams.APIVersion を VersionLess で "0.45.0" と比べるか、誤りの応答を見る。
// 0.44.0 までの ext/server で作った提供者は breakpoint/apply に MethodNotFound の誤りで答え、本体はそれを OK が false の結果にして返す。

// MethodBreakpointEdit は、拡張機能から本体へのリクエストである。params は BreakpointEditParams、result は BreakpointEditResult。
// 拡張機能が、ファイルのパスと行を指定してブレークポイントを足し、消す（API 0.45.0 で足した。#721。FR-443）。
// 本体は、パスと行を確かめた後、ファイルの種類ごとに breakpoint.toggle の提供者を選び、breakpoint/apply で中継する。
// 提供者が無い、パスが絶対パスでない、行が 1 未満、足すファイルが無い、足す行がファイルの行数を超える、のどれかなら、
// 提供者へ送らずに OK を false にした結果と理由を返す。
const MethodBreakpointEdit = "breakpoint/edit"

// MethodBreakpointApply は、本体から拡張機能へのリクエストである。params は BreakpointEditParams、result は BreakpointEditResult。
// 本体が、拡張機能から受けた breakpoint/edit を、breakpoint.toggle を provides で名乗った提供者へ中継する（API 0.45.0 で足した。
// #721。FR-443）。本体はパスを filepath.Clean で整え、行と足すファイルを確かめてから送る。
// 提供者は、ブレークポイントの列を変えて印を送り（開いているバッファだけ）、デバッグ中なら setBreakpoints を送り、
// デバッグアダプターの応答を待たずに答える。
const MethodBreakpointApply = "breakpoint/apply"

// BreakpointLocation は、ファイルの 1 つの行のブレークポイントである（breakpoint/edit と breakpoint/apply の要素）。
type BreakpointLocation struct {
	// Path は、ファイルの絶対パスである。本体はバッファのパスと同じく filepath.Clean で整え、シンボリックリンクは解決しない
	// （基本設計 6.7 のバッファのパス）。
	Path string `json:"path"`
	// Line は、1 から数えた行である（Vim と同じ数え方。Position.Line の 0 から数える行とは違う）。
	Line int `json:"line"`
	// Condition は、条件付きのブレークポイントの条件の式である。前後の空白は除く。BreakpointEditParams.Add でだけ読み、
	// 空なら、新しく置くものは条件の無いものになり、既にあるものの条件は変えない。Remove では読まない。
	Condition string `json:"condition,omitempty"`
}

// BreakpointEditParams は、breakpoint/edit と breakpoint/apply の params である。
type BreakpointEditParams struct {
	// Add は、足すブレークポイントである。
	Add []BreakpointLocation `json:"add,omitempty"`
	// Remove は、消すブレークポイントである。Condition は読まない。
	Remove []BreakpointLocation `json:"remove,omitempty"`
}

// Check は、Add と Remove のどの要素も、パスが絶対パスで、行が 1 以上かを確かめ、最初に見つけた誤りを返す。
// 本体と提供者は、誤りの応答でなく OK を false にした結果の Reason にこの誤りの文を入れる（MethodBreakpointEdit の doc）。
// ファイルがあるか、行がファイルの行数を超えないかは見ない（本体が確かめる）。
// exthost が誤りの応答で断らないよう、Validate とは名付けない。
func (p BreakpointEditParams) Check() error {
	for _, l := range []struct {
		name string
		list []BreakpointLocation
	}{{"add", p.Add}, {"remove", p.Remove}} {
		for i, b := range l.list {
			if !filepath.IsAbs(b.Path) {
				return fmt.Errorf("%s[%d]: パスが絶対パスでない: %q", l.name, i, b.Path)
			}
			if b.Line < 1 {
				return fmt.Errorf("%s[%d]: 行が 1 未満: %d", l.name, i, b.Line)
			}
		}
	}
	return nil
}

// BreakpointEditResult は、breakpoint/edit と breakpoint/apply の result である。
type BreakpointEditResult struct {
	// OK は、すべての要素を当てたかである。
	OK bool `json:"ok"`
	// Reason は、OK が false のときの理由である。利用者に見せてよい文である。
	Reason string `json:"reason,omitempty"`
	// NotFound は、Remove の要素のうち、今の行か、足したときに指定した行が一致する、口で足したブレークポイントが無かったものである
	// （利用者が手で置いたものだけがある行も含む。Path は本体が整えた形、Condition は空）。消すものがすべて当たったか、Remove が空なら省く。
	// 当たらなかったことは失敗にしない（OK は true のまま）。呼んだ拡張機能は、消したつもりのものが残ったかをこれで知る。
	NotFound []BreakpointLocation `json:"notFound,omitempty"`
}
