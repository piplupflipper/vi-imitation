package ext

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"
)

// インサートモードの補完とシグネチャ（API 0.43.0 で足した。#671、#679。基本設計 6.3 の 2/2 の「#671 のインサートモードの補完」、5.3 の
// 「#671 のインサートモードの補完のメッセージ」、5.5）。
//
// 本体は、インサートモードで、カーソルのあるバッファのファイルの種類で OpCompletion（OpSignatureHelp）を provides で名乗った
// 拡張機能（提供者。選び方は provider/invoke と同じ）へ、completion/request、completion/resolve、signatureHelp/request を送る。
// provider/invoke は使わない（答えを応答で受け取り、問い合わせの番号で古い答えを捨てるため）。
// 問い合わせはキーの処理を止めない（console/complete と同じく、FR-17 の期限で待たない）。本体は、前の問い合わせの答えを待たずに
// 次を送り（前のものは $/cancel で取り消す）、最後に送った Seq でない答えを捨てる。
// ただし、解決のできる候補を解決の答えが届く前に確定したときの completion/resolve だけは、答えを 100 ms（仮）まで待つ（FR-425）。
//
// 本体は、問い合わせの前に、そのバッファの buffer/change を送り終えている。ext/server の口（Server.Completion など）は、
// params の Version の写しを渡し、写しの版が違えば（または写しが無ければ）ハンドラーを呼ばずに OK を false にした結果を答える。
//
// 古い本体と古い拡張機能の組での振る舞いは次のとおりである。
//
//   - 0.42.0 までの本体は、この 3 つのリクエストを送らない。provides の "signatureHelp" は知らない操作として警告にして無視する
//     （Manifest.Validate）。"completion" は前から知っている名前で、警告にならないが、本体は問い合わせない。
//     ただし 0.42.0 までの本体は、provides で名乗った操作をコマンドラインの操作の名前に足すので、"completion" を名乗ると :completion が
//     現れ、打つと provider/invoke が届く（ext/server は、Server.Provider で登録していない操作の provider/invoke に
//     InvalidParams の誤りで答える）。拡張機能は、それを承知のうえで、initialize の apiVersion を VersionLess で比べずに
//     名乗ってよい（基本設計 6.3 の 2/2）
//   - 0.43.0 からの本体は、OpCompletion と OpSignatureHelp をコマンドラインの操作の名前に足さない（Operation.Invokable が偽）
//   - 0.43.0 より前の ext/server で作った拡張機能は、この 3 つのリクエストに、知らないメソッドとして MethodNotFound の誤りで答える。
//     本体は、誤りの応答を、OK が false の答えと同じに扱う（一覧とシグネチャを出さず、説明を出さない）。
//     そうした拡張機能は "completion" と "signatureHelp" を名乗っていないはずなので、ふつうは送られない
//   - 0.43.0 の ext/server で作った拡張機能が、ハンドラーを登録していなければ、ext/server が OK を false にした結果を答える

// 本体から拡張機能へのリクエストの名前（API 0.43.0 から）。
const (
	// MethodCompletionRequest は、本体から拡張機能へのリクエストである。params は CompletionRequestParams、result は CompletionRequestResult。
	// カーソルの位置の補完の候補を問い合わせる（FR-420、FR-430）。
	MethodCompletionRequest = "completion/request"
	// MethodCompletionResolve は、本体から拡張機能へのリクエストである。params は CompletionResolveParams、result は CompletionResolveResult。
	// completion/request で答えた候補 1 つの、説明と追加の編集を問い合わせる（FR-425、FR-427、FR-432。LSP の completionItem/resolve に当たる）。
	MethodCompletionResolve = "completion/resolve"
	// MethodSignatureHelpRequest は、本体から拡張機能へのリクエストである。params は SignatureHelpParams、result は SignatureHelpResult。
	// カーソルのある関数の呼び出しのシグネチャを問い合わせる（FR-428、FR-433）。
	MethodSignatureHelpRequest = "signatureHelp/request"
)

// CompletionTriggerKind は、completion/request を送った契機の種類である。
// 拡張機能は、知らない種類を CompletionInvoked と同じに扱う（後の版で種類が増えても、問い合わせに答えられるようにするため）。
type CompletionTriggerKind string

// 補完の問い合わせの契機。
const (
	// CompletionInvoked は、カーソルの前が語の文字（文字、数字、_）のときに打った（貼り付けを含む）か、
	// 一覧を出していないときの <C-@> で、カーソルの前に依らずに求めたことを表す（LSP の Invoked）。
	CompletionInvoked CompletionTriggerKind = "invoked"
	// CompletionTriggerCharacter は、カーソルの前が語の文字でも空白でもない文字（.、( など）になったことを表す。
	// その文字は CompletionTrigger.Character にある。言語サーバーへ送るかは、拡張機能が言語サーバーの triggerCharacters で決める。
	// 送らないときは、OK を true にして Items を空にして答える（FR-430）。
	CompletionTriggerCharacter CompletionTriggerKind = "character"
	// CompletionTriggerIncomplete は、前の答えが「候補は途中まで」（CompletionRequestResult.Incomplete）で、
	// カーソルの位置へ語の文字を打ち足したことを表す（LSP の TriggerForIncompleteCompletions）。
	CompletionTriggerIncomplete CompletionTriggerKind = "incomplete"
)

// CompletionTrigger は、completion/request を送った契機である。
type CompletionTrigger struct {
	Kind CompletionTriggerKind `json:"kind"`
	// Character は、Kind が CompletionTriggerCharacter のときの、カーソルの直前の文字（1 文字）である。ほかの種類では省く。
	Character string `json:"character,omitempty"`
}

// CompletionRequestParams は、completion/request の params である。
type CompletionRequestParams struct {
	Buffer BufferID `json:"buffer"`
	// Version は、問い合わせた時点のバッファのバージョン番号である。
	// 本体は、答えの候補の範囲（CompletionItem の Start と End）と追加の編集（CompletionItem.Edits）を、この版の中身の位置として覚え、
	// 確定の時点までの編集でずらしてから当てる（FR-424）。
	Version Version `json:"version"`
	// Position は、カーソルの位置である。
	Position Position `json:"position"`
	// Seq は、本体が補完の問い合わせごとに 1 から増やす番号である。本体は、最後に送った Seq の答えだけを使う。
	// 同じ拡張機能へ送る completion/request の間で重ならない（client が違っても、同じバッファへの問い合わせで同じ値を使わない）。
	// 拡張機能は、答えた候補を Seq と一緒に覚え、completion/resolve の Seq と CompletionItem.ID で引く。
	Seq uint64 `json:"seq"`
	// Trigger は、問い合わせた契機である。
	Trigger CompletionTrigger `json:"trigger"`
}

// CompletionRequestResult は、completion/request の result である。
type CompletionRequestResult struct {
	// OK は、候補を求められたかである。求められなかった（提供者が補完を持たない、写しの版が params の Version と違う、
	// 言語サーバーが失敗した）なら false にする。本体は、false の答えでは一覧を出さない。
	// 候補が 0 件のときは、OK を true にして Items を空にする。
	OK bool `json:"ok"`
	// Incomplete は、真なら「候補は途中まで」である（FR-422。LSP の isIncomplete）。本体は、中身が変わるたびに問い合わせ直し、
	// 次の答えが届くまでは、この答えを今の打った語で絞り込んで出す。偽（「候補はすべて」）なら、本体はカーソルの位置へ語の文字を
	// 打ち足すだけの間は問い合わせ直さず、この答えを絞り込んで出す。
	Incomplete bool `json:"incomplete,omitempty"`
	// Items は、候補である。並べた順に出す（本体は、打った語に前方一致する候補を先にするほかは、並びを変えない）。
	// 本体は、CompletionItem.Validate を通らない候補をログに残して捨て、残りを使う。
	// 本体が持つ候補は 1000 個（仮）までで、それより多い答えは先頭の 1000 個を使う。数千個になりうる言語サーバーの答えは、
	// 拡張機能が、打った語で MatchCompletion の照合をして絞り込み、残りが 1000 個を超えたら先頭の 1000 個を Incomplete を真にして
	// 答える（FR-431）。
	Items []CompletionItem `json:"items,omitempty"`
}

// CompletionItem は、インサートモードの補完の候補 1 つである。言語に依らない形で、LSP の型は拡張機能の中に閉じる。
//
// 範囲（Start と End）は、問い合わせの Position の行（カーソルの行）の中の、行の先頭から数えたバイトの位置である
// （Position.Byte と同じ数え方。行をまたぐ範囲は表せない）。問い合わせた時点の版（CompletionRequestParams.Version）の中身を指す。
// 確定すると、本体は、[Start, End) を Insert() で置き換え、カーソルを入れた文字列の後ろに置く。
// カーソルより前の部分は <BS> で、後ろの部分は <Del> で消してから入れた文字列のキーを打つ形で入れる（マクロとドットリピートの記録も
// その列になる。FR-426）。
//
// 一覧の 1 行は、Label、そのすぐ後ろに空白なしで LabelDetail、1 列空けて Description、1 列空けて Kind の順に並ぶ
// （幅が足りなければ Kind、Description の順に省く）。本体は、一覧で選んでいた候補を、Label、LabelDetail、Description、Insert() の
// 4 つが同じ候補として、絞り込みの後と次の答えの後も選んだままにする（FR-423）。
type CompletionItem struct {
	// ID は、拡張機能が決める、この候補の名前である。completion/resolve の CompletionResolveParams.ID で使う。
	// 同じ答えの中で重ならないようにする。Resolve が真なら空にしない。
	ID string `json:"id,omitempty"`
	// Label は、一覧に出す名前である。改行を含めない。
	Label string `json:"label"`
	// LabelDetail は、名前のすぐ後ろに空白なしで、名前より目立たない色で出す補足である（引数の形 "(s string)" など。
	// LSP の labelDetails.detail）。省ける。改行を含めない。
	LabelDetail string `json:"labelDetail,omitempty"`
	// Description は、補足の欄に名前より目立たない色で出す短い補足である（import 先 "math/rand"、完全な名前など。
	// LSP の labelDetails.description）。省ける。改行を含めない。長い説明（型の全体など）はここに入れず、解決の説明に入れる。
	Description string `json:"description,omitempty"`
	// Filter は、打った語と照合する絞り込みの文字列である（MatchCompletion の filter。LSP の filterText）。空なら Label を使う。
	Filter string `json:"filter,omitempty"`
	// Text は、確定したときに入れる文字列である。空なら Label を入れる。改行を含めてよく、本体は改行をそのまま入れて字下げを足さない。
	// タブ文字の他の制御文字は捨てる。スニペットの書式（$1 など）は解釈しない。
	// 解決（completion/resolve）で変わらない。
	Text string `json:"text,omitempty"`
	// Start と End は、確定したときに Text で置き換える範囲 [Start, End) である（範囲の数え方は型の doc）。
	// Start <= カーソルの Byte <= End で、両端は UTF-8 の文字の境目にあり、範囲は空白とタブ文字を含まない
	// （字下げの幅で消す <BS> が働かないようにするため）。Start からカーソルまでの文字が、打った語として MatchCompletion で照合される。
	// 一覧は、出す候補の Start の最小の文字の列から並べる。
	// 解決で変わらない。
	Start int `json:"start"`
	End   int `json:"end"`
	// Kind は、候補の種類の名前（"function"、"variable" など。LSP の CompletionItemKind を小文字の語にしたもの）である。
	// 省ける。一覧の右の欄に出す。改行を含めない。
	Kind string `json:"kind,omitempty"`
	// Resolve は、completion/resolve で説明か追加の編集を得られうるなら真である。
	// 本体は、偽の候補には completion/resolve を送らない（説明は無く、追加の編集は Edits のまま）。
	// 真の候補は、一覧で選んだ時点で送り、解決の答えが届く前に確定したら答えを 100 ms（仮）まで待つ（FR-425）。
	Resolve bool `json:"resolve,omitempty"`
	// Edits は、確定したときに、候補の挿入と一緒に当てる追加の編集（import 文の自動追加など。LSP の additionalTextEdits）である。省ける。
	// 位置は、問い合わせた時点の版（CompletionRequestParams.Version）の中身を指し、行をまたいでよい。
	// 列は逐次の数え方（Transaction.Edits と同じ。先頭から順に当て、各編集の範囲は直前の編集までを当てた後の位置で数える）で並べる。
	// 置き換える範囲 [Start, End) とも互いとも重ねない。
	// 本体は、確定の時点までの編集でずらしてから当て、ずらせないか、置き換える範囲と重なるか、バッファの外を指せば、
	// 1 つも当てずに候補だけを入れる（FR-424）。候補の挿入と同じアンドゥの単位に入り、マクロとドットリピートには記録しない（FR-426）。
	// 解決の答えが CompletionResolveResult.Edits を持てば、そちらに替わる。
	Edits []Edit `json:"edits,omitempty"`
}

// Insert は、候補 it を確定したときに入れる文字列（Text、空なら Label）を返す。
func (it *CompletionItem) Insert() string {
	if it.Text != "" {
		return it.Text
	}
	return it.Label
}

// FilterText は、候補 it の絞り込みの文字列（Filter、空なら Label）を返す。
func (it *CompletionItem) FilterText() string {
	if it.Filter != "" {
		return it.Filter
	}
	return it.Label
}

// Validate は、候補 it が、カーソルの行の中身 line と、その行の中のカーソル cursor（バイトの位置）への問い合わせの答えとして使えるかを
// 検査する。Label、LabelDetail、Description、Kind が改行を含まないこと、範囲が 0 <= Start <= cursor <= End <= len(line) で、
// 両端が UTF-8 の文字の境目にあること、範囲が空白とタブ文字を含まないこと、Resolve が真なら ID が空でないことを確かめる。
// Edits の位置は、確定の時点にずらしてから本体が確かめるので、ここでは見ない。
func (it *CompletionItem) Validate(line string, cursor int) error {
	switch {
	case containsNewline(it.Label):
		return fmt.Errorf("label が改行を含む")
	case containsNewline(it.LabelDetail):
		return fmt.Errorf("labelDetail が改行を含む")
	case containsNewline(it.Description):
		return fmt.Errorf("description が改行を含む")
	case containsNewline(it.Kind):
		return fmt.Errorf("kind が改行を含む")
	case it.Resolve && it.ID == "":
		return fmt.Errorf("resolve が真なのに id が空である")
	case it.Start < 0 || it.End < it.Start || it.End > len(line):
		return fmt.Errorf("範囲 [%d, %d) が行の外を指す", it.Start, it.End)
	case it.Start > cursor || cursor > it.End:
		return fmt.Errorf("範囲 [%d, %d) がカーソル %d を含まない", it.Start, it.End, cursor)
	case !runeBoundary(line, it.Start) || !runeBoundary(line, it.End):
		return fmt.Errorf("範囲 [%d, %d) が文字の途中を指す", it.Start, it.End)
	case strings.ContainsAny(line[it.Start:it.End], " \t"):
		return fmt.Errorf("範囲 [%d, %d) が空白かタブ文字を含む", it.Start, it.End)
	}
	return nil
}

// CompletionResolveParams は、completion/resolve の params である。
type CompletionResolveParams struct {
	Buffer BufferID `json:"buffer"`
	// Version は、解決を送った時点のバッファのバージョン番号である（候補を受け取った問い合わせの版とは限らない）。
	// 答えの Edits は、この版の中身の位置で数える。拡張機能は、写しの版がこれと違えば OK を false で答える
	// （ext/server の口は、ハンドラーを呼ばずにそう答える）。
	Version Version `json:"version"`
	// Seq は、候補を受け取った completion/request の Seq である。本体は、途中までの答えの後に前の答えの候補を出し続けるので、
	// 最後の問い合わせより古い Seq の候補の解決を求めることがある。拡張機能は、バッファごとに直近の 8 個（仮）の答えを覚え、
	// それより古い Seq には OK を false で答えてよい。
	Seq uint64 `json:"seq"`
	// ID は、解決する候補の CompletionItem.ID である。
	ID string `json:"id"`
}

// CompletionResolveResult は、completion/resolve の result である。
//
// 解決で変わるのは、説明（Documentation、Format）と追加の編集（Edits）だけである。候補の名前、補足、入れる文字列（Text）、
// 置き換える範囲（Start、End）は変わらない。言語サーバーが解決の答えで入れる文字列や範囲を変えてきても、拡張機能は本体へ送らない
// （本体は、記録した文字列と入れる文字列を食い違わせないため、一覧のときのものを入れる。FR-426）。
type CompletionResolveResult struct {
	// OK は、解決できたかである。false なら、本体は説明を出さず、追加の編集は一覧の候補の Edits のままにする。
	OK bool `json:"ok"`
	// Documentation は、説明の本文である。空なら説明は無い。本体は、一覧の横の窓に、ホバーと同じ整え方
	// （Markdown ならコードの囲みの行を除き、窓の幅で空白の位置で折り返す）で出す。
	Documentation string `json:"documentation,omitempty"`
	// Format は、Documentation の形式（popup/show と同じ PopupPlainText か PopupMarkdown）である。空なら PopupPlainText として扱う。
	Format PopupFormat `json:"format,omitempty"`
	// Edits は、追加の編集である。位置は params の Version の中身を指し、並べ方は CompletionItem.Edits と同じである。
	// 省けば（空なら）、一覧の候補の Edits のまま使う。
	Edits []Edit `json:"edits,omitempty"`
}

// Validate は、解決の答え r の Format が、空か PopupPlainText か PopupMarkdown であることを確かめる。
func (r *CompletionResolveResult) Validate() error {
	switch r.Format {
	case "", PopupPlainText, PopupMarkdown:
		return nil
	}
	return fmt.Errorf("format %q は未知の形式である", r.Format)
}

// SignatureHelpTriggerKind は、signatureHelp/request を送った契機の種類である。
// 拡張機能は、知らない種類を SignatureHelpInvoked と同じに扱う。
type SignatureHelpTriggerKind string

// シグネチャの問い合わせの契機。
const (
	// SignatureHelpTriggerCharacter は、シグネチャを出していないときに、カーソルの前が語の文字でも空白でもない文字になったことを表す。
	// その文字は SignatureHelpTrigger.Character にある。拡張機能は、言語サーバーの signatureHelpProvider の triggerCharacters に
	// その文字があるときだけ言語サーバーへ送り、無ければ OK を true にして Label を空にして答える（FR-433）。
	SignatureHelpTriggerCharacter SignatureHelpTriggerKind = "character"
	// SignatureHelpRetrigger は、シグネチャを出している間に、中身かカーソルが変わったことを表す（LSP の isRetrigger）。
	// 打った文字があれば SignatureHelpTrigger.Character にある（カーソルだけが動いたときは空）。
	SignatureHelpRetrigger SignatureHelpTriggerKind = "retrigger"
	// SignatureHelpInvoked は、利用者が求めたことを表す（LSP の Invoked。0.43.0 の本体は送らない）。
	SignatureHelpInvoked SignatureHelpTriggerKind = "invoked"
)

// SignatureHelpTrigger は、signatureHelp/request を送った契機である。
type SignatureHelpTrigger struct {
	Kind SignatureHelpTriggerKind `json:"kind"`
	// Character は、Kind が SignatureHelpTriggerCharacter か SignatureHelpRetrigger のときの、カーソルの直前に打った文字（1 文字）である。
	// 無ければ省く。
	Character string `json:"character,omitempty"`
}

// SignatureHelpParams は、signatureHelp/request の params である。
type SignatureHelpParams struct {
	Buffer BufferID `json:"buffer"`
	// Version は、問い合わせた時点のバッファのバージョン番号である。
	Version Version `json:"version"`
	// Position は、カーソルの位置である。
	Position Position `json:"position"`
	// Seq は、本体がシグネチャの問い合わせごとに 1 から増やす番号である。本体は、最後に送った Seq の答えだけを使う
	// （送った後に中身が変わっていても出し、カーソルの行が替わった後に届いた答えは捨てる）。拡張機能は使わなくてよい。
	Seq uint64 `json:"seq"`
	// Trigger は、問い合わせた契機である。
	Trigger SignatureHelpTrigger `json:"trigger"`
}

// SignatureHelpResult は、signatureHelp/request の result である。
// OK が false か Label が空なら、本体はシグネチャの窓を閉じる。
type SignatureHelpResult struct {
	// OK は、シグネチャを求められたかである。
	OK bool `json:"ok"`
	// Label は、有効なシグネチャ（"func Println(a ...any) (n int, err error)" など）である。改行を含めない。
	// 本体は 1 行で出し、窓の幅で折り返す。
	Label string `json:"label,omitempty"`
	// Active は、いま入力している引数の、Label の中のバイトの範囲である。本体は popup.match の色を付ける。無ければ省く。
	Active *SignatureParameter `json:"active,omitempty"`
	// Count と Index は、シグネチャの数と、Label のシグネチャの 0 から数えた番号である。
	// Count が 2 以上なら、本体は Index+1 と Count を "(2/3)" の形で右に添える。1 つなら省く。
	Count int `json:"count,omitempty"`
	Index int `json:"index,omitempty"`
}

// SignatureParameter は、シグネチャの Label の中の、1 つの引数のバイトの範囲 [Start, End) である。
type SignatureParameter struct {
	Start int `json:"start"`
	End   int `json:"end"`
}

// Validate は、シグネチャの答え r を検査する。Label が改行を含まないこと、Active が Label の中の文字の境目を指す範囲であること、
// 0 <= Index で、Count が 1 以上なら Index < Count であることを確かめる。
func (r *SignatureHelpResult) Validate() error {
	switch {
	case containsNewline(r.Label):
		return fmt.Errorf("label が改行を含む")
	case r.Count < 0 || r.Index < 0 || (r.Count > 0 && r.Index >= r.Count):
		return fmt.Errorf("index %d が count %d の外を指す", r.Index, r.Count)
	}
	if a := r.Active; a != nil {
		switch {
		case a.Start < 0 || a.End < a.Start || a.End > len(r.Label):
			return fmt.Errorf("active [%d, %d) が label の外を指す", a.Start, a.End)
		case !runeBoundary(r.Label, a.Start) || !runeBoundary(r.Label, a.End):
			return fmt.Errorf("active [%d, %d) が文字の途中を指す", a.Start, a.End)
		}
	}
	return nil
}

// MatchCompletion は、打った語 typed が、候補の絞り込みの文字列 filter（CompletionItem.FilterText）に合うかを返す（FR-422 の照合）。
// 合うのは、typed が空か、大文字と小文字を区別せずに、typed の最初の文字が filter の最初の文字と同じで、typed の残りの文字が
// filter のその後ろに同じ順で現れる（間に別の文字を挟んでよい）ときである。prefix は、filter が typed で始まる
// （大文字と小文字を区別しない）かで、合うときだけ真になりうる。本体は、合う候補のうち prefix が真のものを先に出す。
//
// 文字は Unicode の符号位置で数え、大文字と小文字は unicode.SimpleFold でたどれる文字どうしを同じとみなす（"É" と "é"、"K" と
// ケルビンの記号 U+212A）。結合文字は前の文字と別の 1 文字として照合する。
// 本体の絞り込みと、拡張機能の答える前の絞り込み（FR-431）が同じ関数を使い、拡張機能が除いた候補と本体が出す候補を食い違わせない。
// この規則を変えるときは、拡張機能 API の版を上げる（古い拡張機能が古い規則で除いた候補は本体に届かないため）。
func MatchCompletion(typed, filter string) (match, prefix bool) {
	if typed == "" {
		return true, true
	}
	t, f := typed, filter
	// 前方一致を先に見る。合えば、照合も合う。
	for t != "" && f != "" {
		tr, tn := utf8.DecodeRuneInString(t)
		fr, fn := utf8.DecodeRuneInString(f)
		if !foldEqual(tr, fr) {
			break
		}
		t, f = t[tn:], f[fn:]
	}
	if t == "" {
		return true, true
	}
	if len(t) == len(typed) {
		// 最初の文字が違う。
		return false, false
	}
	// 前方一致の続かなかった所から、残りの文字を順に探す。貪欲に最初に現れる所で合わせても、合う並びがあれば必ず見つかる。
	for t != "" {
		tr, tn := utf8.DecodeRuneInString(t)
		for {
			if f == "" {
				return false, false
			}
			fr, fn := utf8.DecodeRuneInString(f)
			f = f[fn:]
			if foldEqual(tr, fr) {
				break
			}
		}
		t = t[tn:]
	}
	return true, false
}

// foldEqual は、a と b が、大文字と小文字を区別せずに同じ文字かを返す（strings.EqualFold の 1 文字分）。
func foldEqual(a, b rune) bool {
	if a == b {
		return true
	}
	if a < utf8.RuneSelf && b < utf8.RuneSelf {
		if 'A' <= a && a <= 'Z' {
			a += 'a' - 'A'
		}
		if 'A' <= b && b <= 'Z' {
			b += 'a' - 'A'
		}
		return a == b
	}
	for r := unicode.SimpleFold(a); r != a; r = unicode.SimpleFold(r) {
		if r == b {
			return true
		}
	}
	return false
}
