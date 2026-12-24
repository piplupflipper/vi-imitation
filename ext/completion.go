package ext

import (
	"fmt"
	"slices"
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
	// 本体が持つ候補は MaxCompletionItems 個までで、それより多い答えは先頭の MaxCompletionItems 個を使い、Incomplete が偽でも
	// 「候補は途中まで」として扱う（中身が変わるたびに問い合わせ直し、残りの候補が届くようにする）。
	// 数千個になりうる言語サーバーの答えは、拡張機能が、打った語で MatchCompletion の照合をして絞り込み、残りが MaxCompletionItems 個を
	// 超えたら先頭の MaxCompletionItems 個を Incomplete を真にして答える（FR-431）。
	Items []CompletionItem `json:"items,omitempty"`
}

// MaxCompletionItems は、本体が 1 つの completion/request の答えから持つ候補の数の上限である（仮。FR-431）。
// 本体と拡張機能が同じ値を使い、拡張機能が切った数と本体が切る数を食い違わせない。
const MaxCompletionItems = 1000

// IsCompletionWordRune は、r が補完の「語の文字」（文字、数字、_）かを返す。文字は unicode.IsLetter、数字は unicode.IsDigit
// （10 進の数字。Nd）で判定する。
// 本体は、カーソルの前の文字がこれなら CompletionInvoked で問い合わせ、そうでなく空白でもなければ CompletionTriggerCharacter で
// 問い合わせ、「候補はすべて」の答えの後にこれを打ち足すだけなら問い合わせ直さない（FR-420、FR-422）。
// 拡張機能は、言語サーバーが置き換える範囲を返さない候補の範囲の始まりを CompletionWordStart で決める（FR-431）。
// 本体と拡張機能が同じ判定を使い、問い合わせの契機と範囲の始まりを食い違わせない。
func IsCompletionWordRune(r rune) bool {
	return r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r)
}

// CompletionWordStart は、行の中身 line のバイトの位置 cursor の前の語（IsCompletionWordRune の文字の続き）の始まりの位置を返す。
// カーソルの前が語の文字でなければ cursor を返す。不正な UTF-8 のバイトは語の文字でないものとして扱う。
func CompletionWordStart(line string, cursor int) int {
	i := cursor
	for i > 0 {
		r, n := utf8.DecodeLastRuneInString(line[:i])
		if (r == utf8.RuneError && n <= 1) || !IsCompletionWordRune(r) {
			break
		}
		i -= n
	}
	return i
}

// 候補の種類の名前（CompletionItem.Kind）。LSP 3.17 の CompletionItemKind の名前の先頭を小文字にした綴り（lowerCamelCase）である。
// 拡張機能は、この表に無い名前を送ってもよい（本体は表示するだけで、意味を持たせない）。
const (
	CompletionKindText          = "text"
	CompletionKindMethod        = "method"
	CompletionKindFunction      = "function"
	CompletionKindConstructor   = "constructor"
	CompletionKindField         = "field"
	CompletionKindVariable      = "variable"
	CompletionKindClass         = "class"
	CompletionKindInterface     = "interface"
	CompletionKindModule        = "module"
	CompletionKindProperty      = "property"
	CompletionKindUnit          = "unit"
	CompletionKindValue         = "value"
	CompletionKindEnum          = "enum"
	CompletionKindKeyword       = "keyword"
	CompletionKindSnippet       = "snippet"
	CompletionKindColor         = "color"
	CompletionKindFile          = "file"
	CompletionKindReference     = "reference"
	CompletionKindFolder        = "folder"
	CompletionKindEnumMember    = "enumMember"
	CompletionKindConstant      = "constant"
	CompletionKindStruct        = "struct"
	CompletionKindEvent         = "event"
	CompletionKindOperator      = "operator"
	CompletionKindTypeParameter = "typeParameter"
)

// CompletionKinds は、LSP 3.17 の CompletionItemKind の値の順の種類の名前である（CompletionKinds[k-1] が値 k の名前）。
var CompletionKinds = []string{
	CompletionKindText, CompletionKindMethod, CompletionKindFunction, CompletionKindConstructor, CompletionKindField,
	CompletionKindVariable, CompletionKindClass, CompletionKindInterface, CompletionKindModule, CompletionKindProperty,
	CompletionKindUnit, CompletionKindValue, CompletionKindEnum, CompletionKindKeyword, CompletionKindSnippet,
	CompletionKindColor, CompletionKindFile, CompletionKindReference, CompletionKindFolder, CompletionKindEnumMember,
	CompletionKindConstant, CompletionKindStruct, CompletionKindEvent, CompletionKindOperator, CompletionKindTypeParameter,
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
	// 別の答え（問い直しの後の答え）では、同じ ID が別の候補を指しうる。本体は、解決の答えを、候補を受け取った問い合わせの Seq と ID の
	// 組で覚え、ID だけで引かない。
	ID string `json:"id,omitempty"`
	// Label は、一覧に出す名前である。空にせず、改行を含めない。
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
	// タブ文字の他の制御文字は捨てる。Snippet が偽なら、スニペットの書式（$1 など）を解釈せずにそのまま入れる。
	// 空の文字列を入れる（範囲を消すだけの）候補は表せない（空の Text は「Label を入れる」と同じになる）。
	// 解決（completion/resolve）で変わらない。
	Text string `json:"text,omitempty"`
	// Snippet は、Insert() が、スニペットの書式（VS Code と LSP 3.17 のスニペットの構文）の本文であることを表す（API 0.51.0 で足した。
	// #821。FR-496）。省ける。真なら、本体は、確定したときに、設定のスニペットと同じく本文を展開して入れ、2 行目以降を確定した行の
	// 字下げに合わせ、最初の入力位置（$1 など）へカーソルを置き、<Tab> と <S-Tab> で入力位置を移れるようにする（FR-494、FR-495）。
	// 知らない名前の変数（SCSS の mixin の引数の $a など）は、LSP 3.17 のとおり名前を入れて読む。
	// 本体が読めない本文（閉じていない ${、TM_FILENAME などの値の決まった変数、変換、展開すると大きすぎるもの）の候補も一覧には出し、
	// 確定したら、何も入れずに理由を知らせる。
	// 0.50.0 までの本体はこれを読まずに捨て、本文を $1 などのまま入れるので、拡張機能は、initialize の apiVersion を VersionLess で比べ、
	// 古い本体にはスニペットの候補を送らない。
	Snippet bool `json:"snippet,omitempty"`
	// Start と End は、確定したときに Text で置き換える範囲 [Start, End) である（範囲の数え方は型の doc）。
	// Start <= カーソルの Byte <= End で、両端は UTF-8 の文字の境目にあり、Snippet が偽なら、範囲は空白とタブ文字を含まない
	// （字下げの幅で消す <BS> が働かないようにするため。スニペットは文字の数で消すので、含んでよい）。
	// Start からカーソルまでの文字が、打った語として MatchCompletion で照合される。
	// 一覧は、出す候補の Start の最小の文字の列から並べる。
	// 解決で変わらない。
	Start int `json:"start"`
	End   int `json:"end"`
	// Kind は、候補の種類の名前（CompletionKindFunction の "function"、CompletionKindEnumMember の "enumMember" など。
	// 綴りは CompletionKinds の表）である。省ける。一覧の右の欄に出す。改行を含めない。
	Kind string `json:"kind,omitempty"`
	// Resolve は、completion/resolve で説明か追加の編集を得られうるなら真である。
	// 本体は、偽の候補には completion/resolve を送らない（説明は無く、追加の編集は Edits のまま）。
	// 真の候補は、一覧で選んだ時点で送り、解決の答えが届く前に確定したら答えを 100 ms（仮）まで待つ（FR-425）。
	Resolve bool `json:"resolve,omitempty"`
	// Edits は、確定したときに、候補の挿入と一緒に当てる追加の編集（import 文の自動追加など。LSP の additionalTextEdits）である。省ける。
	// 位置の数え方は、Transaction.Edits の逐次の数え方と違う（ValidateCompletionEdits の doc）。どの編集の位置も、問い合わせた時点の版
	// （CompletionRequestParams.Version）の中身を指し、行をまたいでよい。編集どうしと置き換える範囲 [Start, End) を重ねず、
	// 開始の位置の降順、同じ始まりなら終わりの位置の降順（空でない範囲を先、挿入を後）に並べる（SortCompletionEdits で並べられる）。
	// Validate がこれを確かめる。
	// 置き換える範囲が空（Start == End）のときは、その位置への挿入も置き換える範囲と重なるとして弾かれる（空の行の先頭で <C-@> を打ち、
	// 言語サーバーがファイルの先頭への import を返したときなど）。本体は空の範囲の位置にある点を挿入の後ろへずらすので、弾かないと
	// import が候補の後ろに入るためである。拡張機能は、そうした候補の Edits を空にし、EditsDropped を真にする。
	// 本体は、確定の時点までの編集でずらしてから当て、ずらせないか、置き換える範囲と重なるか、バッファの外を指せば、
	// 1 つも当てずに候補だけを入れる（FR-424）。候補の挿入と同じアンドゥの単位に入り、マクロとドットリピートには記録しない（FR-426）。
	// 解決の答えが CompletionResolveResult.Edits を持てば、そちらに替わる。
	Edits []Edit `json:"edits,omitempty"`
	// EditsDropped は、拡張機能が、言語サーバーの返した追加の編集を、検査（ValidateCompletionEdits）を通らないなどの理由で捨てたことを
	// 表す（捨てた後の Edits は空にする）。省ける。本体は、この候補を確定したとき、確定の時点で追加の編集を当てられなかったときと同じ
	// 「追加の編集を当てられなかった」の知らせ（基本設計 6.3 の 2/2 の「1 回の確定で出す知らせ」の順 2）を出す。
	// 解決の答えが CompletionResolveResult.Edits を持てば、そちらの CompletionResolveResult.EditsDropped に替わる。
	EditsDropped bool `json:"editsDropped,omitempty"`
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

// Replace は、候補 it の置き換える範囲 [Start, End) を、カーソルの行の番号 line のバッファの範囲にして返す。
func (it *CompletionItem) Replace(line int) Range {
	return Range{Start: Position{Line: line, Byte: it.Start}, End: Position{Line: line, Byte: it.End}}
}

// Validate は、候補 it が、カーソルの行の中身 line と、カーソル cursor（問い合わせの Position）への問い合わせの答えとして使えるかを
// 検査する。Label が空でなく、Label、LabelDetail、Description、Kind が改行を含まないこと、範囲が
// 0 <= Start <= cursor.Byte <= End <= len(line) で、両端が UTF-8 の文字の境目にあること、Snippet が偽なら範囲が空白とタブ文字を
// 含まないこと、Resolve が真なら ID が空でないこと、Edits が ValidateCompletionEdits を通ることを確かめる。
// Edits がバッファの外を指さないかは、確定の時点にずらしてから本体が確かめるので、ここでは見ない。
func (it *CompletionItem) Validate(line string, cursor Position) error {
	switch {
	case it.Label == "":
		return fmt.Errorf("label が空である")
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
	case it.Start > cursor.Byte || cursor.Byte > it.End:
		return fmt.Errorf("範囲 [%d, %d) がカーソル %d を含まない", it.Start, it.End, cursor.Byte)
	case !runeBoundary(line, it.Start) || !runeBoundary(line, it.End):
		return fmt.Errorf("範囲 [%d, %d) が文字の途中を指す", it.Start, it.End)
	case !it.Snippet && strings.ContainsAny(line[it.Start:it.End], " \t"):
		return fmt.Errorf("範囲 [%d, %d) が空白かタブ文字を含む", it.Start, it.End)
	}
	r := it.Replace(cursor.Line)
	if err := ValidateCompletionEdits(it.Edits, &r); err != nil {
		return fmt.Errorf("edits: %w", err)
	}
	return nil
}

// ValidateCompletionEdits は、補完の追加の編集の列 edits（CompletionItem.Edits、CompletionResolveResult.Edits）を検査する。
// どの編集の範囲も負の位置を含まず始まりが終わりより後ろにないこと、開始の位置の降順に並ぶこと、編集どうしが重ならないことを
// 確かめる。replace が nil でなければ、どの編集も replace（候補の置き換える範囲）と重ならないことも確かめる。
// 並びは、開始の位置の降順、同じ始まりなら終わりの位置の降順（空でない範囲を先、挿入を後）でなければならない。
// 言語サーバーの答え（gopls は昇順で返す）は、SortCompletionEdits で並べ直してから確かめる。
//
// 追加の編集の位置の数え方は、拡張機能 API のほかの編集の列（Transaction.Edits、buffer/change の Edits。直前の編集までを当てた後の
// 位置で数える逐次の数え方）と違い、どの編集の位置も、同じ版（候補なら問い合わせの版、解決の答えなら解決の版）の中身を指す。
// 本体は、その版から確定の時点までに入った編集で、追加の編集を 1 つずつその版の位置からずらして当てる（基本設計 6.3 の 2/2 の
// 「確定と追加の編集」）ので、どの位置も同じ版を指していないと、ずらし方が決まらないためである。
// この順に並べ、重ねないので、この列を先頭から逐次に当てても、同じ版の位置として当てた結果と同じになる（同じ始まりの削除と挿入は、
// 削除を先に当てるので、挿入した文字を消さない）。
//
// 重なりは、次のとおりに判定する。空でない 2 つの範囲は、共通の部分があれば重なる（端が接するだけなら重ならない）。
// 空の範囲（挿入）は、空でない範囲の内側（始まりより後ろで終わりより前）にあれば重なり、端にあれば重ならない。
// 空の範囲どうしは、同じ位置なら重なる（同じ位置への 2 つの挿入は、当てる順で結果が変わるため）。
func ValidateCompletionEdits(edits []Edit, replace *Range) error {
	var prev Range
	for i, e := range edits {
		r := e.Range
		switch {
		case r.Start.Line < 0 || r.Start.Byte < 0 || r.End.Line < 0 || r.End.Byte < 0:
			return fmt.Errorf("[%d] の範囲が負の位置を含む", i)
		case posLess(r.End, r.Start):
			return fmt.Errorf("[%d] の範囲の終わりが始まりより前にある", i)
		case replace != nil && rangesOverlap(r, *replace):
			return fmt.Errorf("[%d] の範囲が置き換える範囲と重なる", i)
		}
		if i > 0 {
			switch {
			case posLess(prev.Start, r.Start):
				return fmt.Errorf("[%d] が開始の位置の降順に並んでいない", i)
			case prev.Start == r.Start && posLess(prev.End, r.End):
				return fmt.Errorf("[%d] が同じ始まりの [%d] より後ろに並んでいる（同じ始まりは終わりの位置の降順）", i, i-1)
			case rangesOverlap(r, prev):
				return fmt.Errorf("[%d] の範囲が [%d] と重なる", i, i-1)
			case posLess(prev.Start, r.End):
				// 降順で前の編集の始まりより後ろまで伸びる（前の編集を内に含む）。
				return fmt.Errorf("[%d] の範囲が [%d] と重なる", i, i-1)
			}
		}
		prev = r
	}
	return nil
}

// SortCompletionEdits は、追加の編集の列 edits を、ValidateCompletionEdits の求める順（開始の位置の降順、同じ始まりなら終わりの位置の
// 降順）にその場で並べ替える。始まりも終わりも同じ編集は元の順を保つ（同じ位置への 2 つの挿入は、並べ替えても検査で弾かれる）。
// 拡張機能が、言語サーバーの答え（LSP の additionalTextEdits。gopls は昇順で返す）を本体へ送る前に使う。
func SortCompletionEdits(edits []Edit) {
	slices.SortStableFunc(edits, func(a, b Edit) int {
		switch {
		case a.Range.Start != b.Range.Start:
			if posLess(a.Range.Start, b.Range.Start) {
				return 1
			}
			return -1
		case a.Range.End != b.Range.End:
			if posLess(a.Range.End, b.Range.End) {
				return 1
			}
			return -1
		}
		return 0
	})
}

// posLess は、位置 a が b より前にあるかを返す。
func posLess(a, b Position) bool {
	return a.Line < b.Line || (a.Line == b.Line && a.Byte < b.Byte)
}

// rangesOverlap は、範囲 a と b が重なるかを返す（判定の規則は ValidateCompletionEdits の doc）。
func rangesOverlap(a, b Range) bool {
	aEmpty, bEmpty := a.Start == a.End, b.Start == b.End
	switch {
	case aEmpty && bEmpty:
		return a.Start == b.Start
	case aEmpty:
		return posLess(b.Start, a.Start) && posLess(a.Start, b.End)
	case bEmpty:
		return posLess(a.Start, b.Start) && posLess(b.Start, a.End)
	}
	return posLess(a.Start, b.End) && posLess(b.Start, a.End)
}

// CompletionResolveParams は、completion/resolve の params である。
type CompletionResolveParams struct {
	Buffer BufferID `json:"buffer"`
	// Version は、解決を送った時点のバッファのバージョン番号である（候補を受け取った問い合わせの版とは限らない）。
	// 答えの Edits は、この版の中身の位置で数える。拡張機能は、写しの版がこれと違えば OK を false で答える
	// （ext/server の口は、ハンドラーを呼ばずにそう答える）。
	Version Version `json:"version"`
	// Seq は、候補を受け取った completion/request の Seq である。本体は、途中までの答えの後に前の答えの候補を出し続けるので、
	// 最後の問い合わせより古い Seq の候補の解決を求めることがある。同じバッファで複数の client が打つときは、別の client の問い合わせの
	// 後に、自分が受け取った Seq の解決を求める。拡張機能は、答えをいくつ覚えるかを自分で決め、覚えていない Seq には OK を false で
	// 答えてよい（本体は、解決できなかった候補として扱う）。LSP の拡張機能が覚える数は、基本設計 6.3 の 2/2 の「LSP の拡張機能の側」にある。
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
	// （Markdown ならコードの囲みの行を除き、コードの外のエスケープと文字参照を解く。長い行は窓の幅で空白の位置で折り返す）で出す。
	Documentation string `json:"documentation,omitempty"`
	// Format は、Documentation の形式（popup/show と同じ PopupPlainText か PopupMarkdown）である。空なら PopupPlainText として扱う。
	Format PopupFormat `json:"format,omitempty"`
	// Edits は、追加の編集である。どの編集の位置も params の Version の中身を指し、数え方と並べ方は CompletionItem.Edits と同じである
	// （ValidateCompletionEdits）。
	// 本体の読み方は次の 3 通りである。
	//
	//   - 欄が無い（Go では Edits が nil）: 一覧の候補の Edits のまま使う
	//   - null（"edits": null）: 欄が無いのと同じに読む
	//   - 空の配列（"edits": []）: 追加の編集を当てない（一覧の候補の Edits も当てない）
	//
	// Go で空の配列にするときは NoCompletionEdits() を使う。nil のスライスへのポインタ（var eds []Edit; r.Edits = &eds）は、
	// encoding/json が null に書くので、空の配列でなく「一覧のまま」になる。
	// LSP の拡張機能は、言語サーバーの解決の答えの additionalTextEdits の「欄が無い」と「[]」を区別して読み（LSP の側の型もポインタか
	// json.RawMessage にする）、前者なら Edits を省き、後者なら NoCompletionEdits() にする。
	// 置き換える範囲との重なりは、本体が確定の時点の位置にずらしてから確かめる。
	Edits *[]Edit `json:"edits,omitempty"`
	// EditsDropped は、拡張機能が、解決の答えの追加の編集を捨てたことを表す（CompletionItem.EditsDropped と同じ。捨てたときは
	// Edits を NoCompletionEdits() にする）。省ける。
	EditsDropped bool `json:"editsDropped,omitempty"`
}

// NoCompletionEdits は、CompletionResolveResult.Edits に入れる「追加の編集なし」（JSON の空の配列 []）を返す。
// 返すのは、長さ 0 の nil でないスライスへのポインタである。
func NoCompletionEdits() *[]Edit {
	edits := []Edit{}
	return &edits
}

// Validate は、解決の答え r の Format が、空か PopupPlainText か PopupMarkdown であることと、Edits があれば
// ValidateCompletionEdits を通ること（置き換える範囲との重なりは見ない）を確かめる。
// 本体は、OK が真でも通らない答えを OK が偽の答えと同じに扱い（説明を出さず、確定するときは一覧のときの候補のまま入れる）、
// その候補を確定したときは、確定の時点で追加の編集を当てられなかったときと同じ「追加の編集を当てられなかった」の知らせ
// （基本設計 6.3 の 2/2 の「1 回の確定で出す知らせ」の順 2）を出し、ログに書く。
func (r *CompletionResolveResult) Validate() error {
	switch r.Format {
	case "", PopupPlainText, PopupMarkdown:
	default:
		return fmt.Errorf("format %q は未知の形式である", r.Format)
	}
	if r.Edits != nil {
		if err := ValidateCompletionEdits(*r.Edits, nil); err != nil {
			return fmt.Errorf("edits: %w", err)
		}
	}
	return nil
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
// 0 <= Index で、Count が 1 以上なら Index < Count、Count が 0（省いた）なら Index も 0 であることを確かめる。
// 本体は、通らない答えではシグネチャを出さず（出していれば閉じ）、ログに書く。
func (r *SignatureHelpResult) Validate() error {
	switch {
	case containsNewline(r.Label):
		return fmt.Errorf("label が改行を含む")
	case r.Count < 0 || r.Index < 0 || (r.Count > 0 && r.Index >= r.Count) || (r.Count == 0 && r.Index != 0):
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
// ただし、typed と filter の先頭に、語の文字（IsCompletionWordRune）でない文字の同じ並びがあれば、その並びを除いた残りで照合する
// （除いた残りの typed が空なら合う）。「最初の文字」は、その並びの後ろの文字になる。vtsls は "document." の直後の問い合わせに、
// 置き換える範囲が "." を含み、filter が ".body" や ".ATTRIBUTE_NODE" の候補を答える。並びを除かないと、"document.bo" の
// 打った語 ".bo" が、最初の "." で合い、残りの "b" と "o" が ATTRIBUTE_NODE の中に順に現れるだけで合っていた（#686）。
// 並びが食い違う（typed が ".bo" で filter が "body"）ときは、除かずに比べる（最初の文字が違うので合わない）。
//
// 文字は Unicode の符号位置で数え、大文字と小文字は unicode.SimpleFold でたどれる文字どうしを同じとみなす（"É" と "é"、"K" と
// ケルビンの記号 U+212A）。結合文字は前の文字と別の 1 文字として照合する。
// 不正な UTF-8 のバイトは、どの文字とも（同じバイトとも）合わない文字として扱う（"\xff" と "\xfe" を同じ U+FFFD として合わせない）。
// 本体は不正な UTF-8 のバッファを拡張機能へ送らず、encoding/json は不正なバイトを U+FFFD に替えるので、ふつうは届かない。
// 本体の絞り込みと、拡張機能の答える前の絞り込み（FR-431）が同じ関数を使い、拡張機能が除いた候補と本体が出す候補を食い違わせない。
// この規則を、前に合わなかった組が合うように変えるときは、拡張機能 API の版を上げる（古い拡張機能が古い規則で除いた候補は本体に
// 届かないため）。前に合った組の一部だけが合うように狭める変更（#686）は、古い拡張機能が残した候補を本体が新しい規則で
// 絞り込み直すので、版を上げなくてよい。
func MatchCompletion(typed, filter string) (match, prefix bool) {
	if typed == "" {
		return true, true
	}
	t, f := typed, filter
	// 先頭の、語の文字でない文字の同じ並びを除く（#686）。
	for t != "" && f != "" {
		tr, tn := decodeMatchRune(t, invalidTyped)
		fr, fn := decodeMatchRune(f, invalidFilter)
		if IsCompletionWordRune(tr) || !foldEqual(tr, fr) {
			break
		}
		t, f = t[tn:], f[fn:]
	}
	if t == "" {
		return true, true
	}
	head := len(t)
	// 前方一致を先に見る。合えば、照合も合う。
	for t != "" && f != "" {
		tr, tn := decodeMatchRune(t, invalidTyped)
		fr, fn := decodeMatchRune(f, invalidFilter)
		if !foldEqual(tr, fr) {
			break
		}
		t, f = t[tn:], f[fn:]
	}
	if t == "" {
		return true, true
	}
	if len(t) == head {
		// 最初の文字が違う。
		return false, false
	}
	// 前方一致の続かなかった所から、残りの文字を順に探す。貪欲に最初に現れる所で合わせても、合う並びがあれば必ず見つかる。
	for t != "" {
		tr, tn := decodeMatchRune(t, invalidTyped)
		for {
			if f == "" {
				return false, false
			}
			fr, fn := decodeMatchRune(f, invalidFilter)
			f = f[fn:]
			if foldEqual(tr, fr) {
				break
			}
		}
		t = t[tn:]
	}
	return true, false
}

// invalidTyped と invalidFilter は、打った語と絞り込みの文字列の不正な UTF-8 のバイトを表す、符号位置でない値である。
// 2 つを違う値にして、不正なバイトどうしを合わせない。
const (
	invalidTyped  rune = -1
	invalidFilter rune = -2
)

// decodeMatchRune は、s の先頭の文字とそのバイト数を返す。不正な UTF-8 のバイトなら invalid と 1 を返す。
func decodeMatchRune(s string, invalid rune) (rune, int) {
	r, n := utf8.DecodeRuneInString(s)
	if r == utf8.RuneError && n == 1 {
		return invalid, 1
	}
	return r, n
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
