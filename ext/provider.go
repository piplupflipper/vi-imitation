package ext

import "encoding/json"

// MethodProviderInvoke は、本体から拡張機能へのリクエストである。
// params は ProviderInvokeParams、result は ProviderInvokeResult。
// 本体の操作（Operation）を、宣言ファイルの provides で名乗った拡張機能（提供者）へ問い合わせる（基本設計 5.3、5.5。FR-94）。
//
// 本体は、利用者が操作のキー（<leader>lh など）を打つか、コマンドラインから操作の名前で呼んだ（:rename 新しい名前）ときに、
// カーソルのあるバッファのファイルの種類で提供者を選んで送る（選び方は Manifest.Provides の doc）。
// 応答の扱いは command/execute と同じで、言語サーバーやデバッグアダプターの応答を待つ操作は、
// 受け付けたことだけを ok で返し、結果を後から editor/open、popup/show、buffer/edit などで届けてよい（基本設計 6 章の冒頭）。
const MethodProviderInvoke = "provider/invoke"

// Operation は、本体の操作の名前である（基本設計 5.5。名前は仮）。
// 本体は LSP と DAP のプロトコルを知らず、操作の名前と引数だけを提供者へ渡す。
type Operation string

// 本体の操作（基本設計 5.5 の表）。
//
// 移動の操作（OpDefinition、OpImplementation、OpTypeDefinition）は、Args の peek が true なら、
// 移らずに移動先の周りをポップアップに出す（要件定義 4.11 の「ポップアップで見る」。FR-110 の部品ができるまでは popup/show で出す）。
// OpFormat は、gq{モーション} から呼ばれたときは ProviderInvokeParams.Range に範囲が入る。範囲が無ければバッファの全体を整形する。
// OpRename は、Args の text が新しい名前である（コマンドラインの :rename 新しい名前）。
// 本体は <leader>ln でコマンドラインに現在の名前を入れるので、利用者が直さずに <CR> を打つと、今の名前と同じ text が届く（FR-520）。
// 本体は同じ名前かを判定しない。同じ名前のときに何も変えないようにするには、拡張機能が判定する。
// OpBreakpointConditional は、Args の text が条件の式である（:breakpoint.conditional i > 3）。
//
// 診断の一覧と移動（<leader>le、<leader>lj など）は、本体が diagnostic/set で受け取った診断から作るので、操作の名前を持たない（基本設計 5.5）。
const (
	OpDefinition       Operation = "definition"
	OpImplementation   Operation = "implementation"
	OpTypeDefinition   Operation = "typeDefinition"
	OpHover            Operation = "hover"
	OpReferences       Operation = "references"
	OpDocumentSymbols  Operation = "documentSymbols"
	OpWorkspaceSymbols Operation = "workspaceSymbols"
	OpFormat           Operation = "format"
	OpRename           Operation = "rename"
	OpCodeAction       Operation = "codeAction"
	// OpCompletion は、インサートモードの補完である（FR-420）。キーとコマンドラインから provider/invoke で呼ぶ操作でなく、
	// 本体がインサートモードの入力ごとに completion/request と completion/resolve で問い合わせる（API 0.43.0 から。completion.go）。
	// 0.42.0 までの本体は問い合わせない。
	OpCompletion Operation = "completion"
	// OpSignatureHelp は、関数の呼び出しのシグネチャの表示である（FR-428）。OpCompletion と同じく、本体がインサートモードの入力ごとに
	// signatureHelp/request で問い合わせる（API 0.43.0 から。completion.go）。0.42.0 までの本体は知らない操作として警告にして無視する。
	OpSignatureHelp Operation = "signatureHelp"

	OpBreakpointToggle      Operation = "breakpoint.toggle"
	OpBreakpointConditional Operation = "breakpoint.conditional"
	OpBreakpointClear       Operation = "breakpoint.clear"
	OpDebugContinue         Operation = "debug.continue"
	OpDebugPause            Operation = "debug.pause"
	OpDebugTerminate        Operation = "debug.terminate"
	OpDebugRestart          Operation = "debug.restart"
	OpDebugRunLast          Operation = "debug.runLast"
	OpDebugStepOver         Operation = "debug.stepOver"
	OpDebugStepIn           Operation = "debug.stepIn"
	OpDebugStepOut          Operation = "debug.stepOut"
	OpDebugToggleUI         Operation = "debug.toggleUI"
	// OpDebugEvaluate は、デバッグで止まっている間に式を評価し、値をカーソルの近くのポップアップに出す（FR-481、FR-482。API 0.49.0 で足した）。
	// 式は、Args の text（:debug.evaluate 式）、ProviderInvokeParams.Range の範囲の文字列（ビジュアルモードの選択）、
	// Cursor の位置の識別子の順に、あるものから取り出す。0.48.0 までの本体は知らない操作として警告にして無視する。
	OpDebugEvaluate Operation = "debug.evaluate"
	// OpDebugWatch は、式をウォッチ式に足す（FR-483。API 0.49.0 で足した）。式の取り出し方は OpDebugEvaluate と同じである。
	OpDebugWatch Operation = "debug.watch"
)

// Operations は、この版の API の知っている操作の一覧である（基本設計 5.5 の表の順）。
var Operations = []Operation{
	OpDefinition, OpImplementation, OpTypeDefinition, OpHover,
	OpReferences, OpDocumentSymbols, OpWorkspaceSymbols,
	OpFormat, OpRename, OpCodeAction, OpCompletion, OpSignatureHelp,
	OpBreakpointToggle, OpBreakpointConditional, OpBreakpointClear,
	OpDebugContinue, OpDebugPause, OpDebugTerminate, OpDebugRestart, OpDebugRunLast,
	OpDebugStepOver, OpDebugStepIn, OpDebugStepOut, OpDebugToggleUI,
	OpDebugEvaluate, OpDebugWatch,
}

// Known は、o がこの版の API の知っている操作かどうかを返す。
func (o Operation) Known() bool {
	for _, k := range Operations {
		if o == k {
			return true
		}
	}
	return false
}

// Invokable は、o を provider/invoke で呼ぶ操作か（キーとコマンドラインの操作の名前から呼べるか）を返す。
// この版の API の知らない操作と、本体がインサートモードの入力ごとに専用のリクエストで問い合わせる OpCompletion と OpSignatureHelp は
// 偽である。本体は、provides で名乗った操作のうち、これが真のものだけをコマンドラインの操作の名前（:hover など）に足す
// （OpCompletion と OpSignatureHelp を足すと provider/invoke が送られ、拡張機能が答える形を持たないため。基本設計 5.5）。
func (o Operation) Invokable() bool {
	return o.Known() && o != OpCompletion && o != OpSignatureHelp
}

// ProviderInvokeParams は、provider/invoke の params である。
// 項目の意味は、Operation と Range を除いて CommandExecuteParams と同じである。
type ProviderInvokeParams struct {
	// Operation は、問い合わせる本体の操作である。提供者が provides で名乗ったものに限る。
	Operation Operation `json:"operation"`
	Buffer    BufferID  `json:"buffer"`
	// Version は、問い合わせた時点のバージョン番号である。
	Version Version `json:"version"`
	// Cursor は、問い合わせた時点のカーソル位置である。
	Cursor Position `json:"cursor"`
	// Range は、範囲を取る操作（gq{モーション} の OpFormat、ビジュアルモードの OpDebugEvaluate と OpDebugWatch）の範囲である。
	// 範囲の無い呼び出しでは省く。
	Range *Range `json:"range,omitempty"`
	// Count は、回数である。0 は省略を表す。
	Count int `json:"count"`
	// Args は、操作の引数である。無ければ省く。形は Operation の定数の doc にある（{"peek":true}、{"text":"..."}）。
	Args json.RawMessage `json:"args,omitempty"`
	// Sync は、CommandExecuteParams.Sync と同じく、本体がマクロかドットリピートを再生していることを表す（FR-19）。
	// 一覧の操作（OpReferences、OpDocumentSymbols、OpWorkspaceSymbols）では、API 0.58.0 から、再生中でなくても true にする（FR-530）。
	// 窓が出るまでに打ったキーを、一覧の窓へ渡すためである。提供者は、窓を popup/open で開いてから応答する（OpensWindow の取り決めと
	// 同じ）。候補が 1 つなら、窓を開かずに、移動先を応答の Open で返してよい。本体は、残したキーを捨てて移る。
	Sync bool `json:"sync,omitempty"`
	// WindowToken は、CommandExecuteParams.WindowToken と同じ、一覧の窓の番号札である（API 0.58.0 で足した。FR-530）。
	// 一覧の操作を、再生中でないときに頼むと入る。ほかでは空である。提供者は、一覧を開く popup/open の WindowToken に入れる。
	WindowToken string `json:"windowToken,omitempty"`
	// Withheld は、CommandExecuteParams.Withheld と同じく、本体が Buffer を拡張機能へ送っていないことを表す。
	// デバッグの続行のように、バッファを使わない操作はそのまま行える。
	Withheld bool `json:"withheld,omitempty"`
}

// ProviderInvokeResult は、provider/invoke の result である。形と扱いは command/execute の result と同じである。
type ProviderInvokeResult = CommandExecuteResult

// ProviderArgs は、provider/invoke の Args の形である（仮）。
type ProviderArgs struct {
	// Peek は、移動の操作で、移らずにポップアップで見ることを表す（FR-110）。
	// 提供者は、移動先の場所を、Peek を true にした EditorOpenParams で本体へ渡す（editor/open か、再生中なら応答の Open）。
	// 定義の全体の範囲が分かれば、EditorOpenParams の PeekRange に入れる（API 0.55.0 から。FR-513）。
	// 本体は、その範囲の行（無ければ移動先の周りの行）の抜粋を、編集を禁止したバッファとしてポップアップに出す。
	Peek bool `json:"peek,omitempty"`
	// Text は、コマンドラインから呼んだときの、操作の名前の後の引数の文字列である（:rename 新しい名前）。
	Text string `json:"text,omitempty"`
}
