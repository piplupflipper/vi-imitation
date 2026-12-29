package editcmd

import "strings"

// Kind は、編集コマンドの値の種類を表す。
type Kind int

// 編集コマンドの値の種類。
const (
	// KindMotion は、モーションだけの移動である（例: 3j）。Target に移動先が入る。
	KindMotion Kind = iota + 1
	// KindOperator は、オペレーターと対象の組である（例: d2w、ci"、dd）。
	KindOperator
	// KindAction は、対象を取らない操作である（例: x、p、rx、i、:）。
	KindAction
	// KindRecordStart は、マクロの記録の開始（q{reg}）である。Char にレジスターの名前が入る。
	KindRecordStart
	// KindRecordStop は、マクロの記録の停止（記録中の q）である。
	// Parser は記録中かを知らないので、呼び出し元が Parser.SetRecording で知らせる。
	KindRecordStop
	// KindPlay は、マクロの再生（@{reg}）である。Char にレジスターの名前が入り、@@ では '@' が入る。
	KindPlay
	// KindRepeat は、ドットリピート（.）である。
	KindRepeat
)

// TargetKind は、オペレーターやモーションの対象の種類を表す。
type TargetKind int

// 対象の種類。
const (
	TargetNone       TargetKind = iota // 対象なし（KindAction）
	TargetMotion                       // モーション
	TargetTextObject                   // テキストオブジェクト
	TargetLine                         // オペレーターの重ね押し（dd、yy）による行単位の対象
)

// Mode は、コマンドの実行の後に移るモードを表す。
// モードの切り替えの実行は internal/command の担当で、この値はその指示である。
type Mode int

// 実行の後のモード。
const (
	ModeNormal      Mode = iota // ノーマルモードのまま
	ModeInsert                  // インサートモード（i、a、c など）
	ModeCommandLine             // コマンドラインモード（:）
)

// Ref は、操作（モーション、オペレーター、テキストオブジェクト、対象を取らない操作）を指す。
// Extension が空なら本体の操作で、ID は本体の中の名前である。
// 空でなければ拡張機能の ID で、ID はその拡張機能のコマンドの ID である。
// ドットリピートとマクロの再実行では、本体はこの組で同じ拡張機能へ問い合わせ直す。
//
// req: FR-12
type Ref struct {
	ID        string
	Extension string
}

// Builtin は、本体の操作であるかを返す。
func (r Ref) Builtin() bool { return r.Extension == "" }

// ProviderExtension は、提供者へ振り分ける本体の操作（LSP と DAP の操作。基本設計 5.5、FR-94）の Ref.Extension に入れる値である。
// 実行の側（internal/command）からは拡張機能の操作に見え、問い合わせる側（internal/editor）が呼ばれた時点の提供者に置き換える。
// 値は空白を含むので、宣言ファイルの拡張機能の ID（空白を含めない。ext.Manifest.Validate）と重ならない。
const ProviderExtension = " provider"

// Provider は、提供者へ振り分ける本体の操作であるかを返す。
func (r Ref) Provider() bool { return r.Extension == ProviderExtension }

// CommandLineExtension は、コマンドラインに文字列を入れて止まる本体の操作の Ref.Extension に入れる値である。
// Ref.ID には、コマンドラインに入れる文字列（先頭の : を除いたもの。"rename <identifier>" など）を入れる。
// 末尾の CommandLineIdentifier は、カーソルの位置の識別子に置き換える（CommandLineText）。
// 実行の側（internal/command）は、キーで呼ばれるとコマンドラインモードへ移り、文字列を入力した状態で止まる。
// 利用者が続けて打った文字を足して <CR> で実行し、<Esc> で何も実行せずに戻る。
// 値は空白を含むので、宣言ファイルの拡張機能の ID（空白を含めない。ext.Manifest.Validate）と重ならない。
const CommandLineExtension = " cmdline"

// CommandLineIdentifier は、CommandLineExtension の操作の Ref.ID の末尾に書くと、キーを打った時点のカーソルの位置の識別子を表す印である。
// 識別子の取り方は internal/command/target の IdentifierAt が決める。Vim の <cword> とは、文字の種類が変わる所で切らないことが違う。
const CommandLineIdentifier = "<identifier>"

// CommandLine は、コマンドラインに文字列を入れて止まる本体の操作であるかを返す（CommandLineExtension）。
func (r Ref) CommandLine() bool { return r.Extension == CommandLineExtension }

// CommandLineText は、CommandLineExtension の操作がコマンドラインに入れる文字列のうち、決まった部分（末尾の CommandLineIdentifier を除いたもの）と、
// 続けてカーソルの位置の識別子を入れるかを返す。
func (r Ref) CommandLineText() (text string, identifier bool) {
	return strings.CutSuffix(r.ID, CommandLineIdentifier)
}

// Target は、オペレーターまたはモーションの対象である。
type Target struct {
	Kind TargetKind
	Ref  Ref  // TargetLine と TargetNone では空
	Char rune // f、F、t、T のような文字の引数。<CR> は '\n'、<Tab> は '\t'。引数を取らない対象では 0
	// Pattern は、検索のモーション（/ と ?）のパターンである。Parser は埋めない。
	// 空のまま実行すると、internal/command がコマンドラインでパターンを受け取り、<CR> の時点で埋めてから実行する。
	// ドットリピートとマクロの再実行では、埋めた値で同じパターンを検索し直す（d/foo<CR> の後の . は foo を検索する）。
	Pattern string
	// WordPattern は、Pattern が * か # の決めたパターンであることを表す（* の後の d/<CR>）。Parser は埋めない。
	// 大文字と小文字の区別の決め方が打ったパターンと違う（FR-476）ので、ドットリピートでも同じ一致になるように値に残す。
	WordPattern bool
	// SearchSteps は、/ と ? のパターンを打っている間に、<C-g> を打った数から <C-t> を打った数を引いたものである（FR-153）。Parser は埋めない。
	// パターンを受け取った値が、囲みの文字（sa/foo<CR>( の ( ）を待つ間も持つために、値に置く。ドットリピートでは使わない。
	SearchSteps int
	// Surround は、囲みの文字を取るテキストオブジェクト（is と as）の、囲みの指定である。取らない対象ではゼロ値である。
	Surround Surround
}

// SearchDelim は、対象が、パターンをコマンドラインで受け取る検索のモーション（/ と ?）なら、コマンドラインの先頭の文字と true を返す。
// パターンを受け取った後の値（Pattern が空でない）でも true である。
func (t Target) SearchDelim() (delim rune, ok bool) {
	if t.Kind != TargetMotion || !t.Ref.Builtin() {
		return 0, false
	}
	switch t.Ref.ID {
	case "search-forward":
		return '/', true
	case "search-backward":
		return '?', true
	}
	return 0, false
}

// Command は、キーの列から解釈した編集コマンドの値である（基本設計 3 章の表）。
// ドットリピートはこの値を記録し、もう一度実行へ渡す。
//
// 基本設計の表の「提供元」は、値全体で 1 つではなく、Operator、Target.Ref、Action の
// それぞれの Ref に持つ。本体のオペレーターと拡張機能のテキストオブジェクトの組み合わせを表すためである。
//
// req: FR-02, FR-06
type Command struct {
	Kind Kind

	// Register は、"a のように指定したレジスターの名前。省略した場合は 0 で、既定のレジスターを表す。
	Register rune

	// Count は回数で、省略した場合は 1。オペレーターの前と後の回数の積である（2d3w は 6）。
	// KindRepeat で CountGiven が true のときは、記録した値の回数をこの回数で置き換える（Vim と同じく、
	// 2d3w の後の 3. は d3w ではなく 3 回の dw に当たる。積は取らない）。置き換えは実行の側が行う。
	Count int
	// CountGiven は、回数を明示したかを表す。G や :（範囲）のように、省略と 1 で意味が違う操作のために持つ。
	CountGiven bool

	// Operator は、KindOperator のときのオペレーター。
	Operator Ref
	// Target は、KindMotion と KindOperator のときの対象。
	Target Target
	// Action は、KindAction のときの操作。
	Action Ref
	// Char は、操作の後に取る文字の引数である。
	// KindAction では r の文字、KindOperator では、対象の後に文字を取るオペレーター（拡張機能の
	// surround の ysiw) の ')' など）の文字、KindRecordStart と KindPlay ではレジスターの名前が入る。
	// <CR> は '\n'、<Tab> は '\t' として入る。引数を取らなければ 0。
	// ドットリピートとマクロの再実行で、拡張機能の操作に同じ引数を渡すために値に残す（FR-12）。
	Char rune
	// Surrounds は、囲みの操作（sa、sd、sr）が取る囲みの指定を、打った順に並べたものである。
	// sa と、ビジュアルモードの sr では足す囲み（回数の数だけ、内側から順）、sd では消す囲み、
	// ノーマルモードの sr では前の囲みと後の囲みが入る。取らない操作では nil である。
	// 値を写した先と共有するので、書き換えるときは複製する。
	Surrounds []Surround
	// SurroundsLeft は、この操作がまだ受け取っていない囲みの文字の数である。
	// 0 でない値は途中のもので、Parser が、入力欄で文字列を聞く囲みの文字（SurroundAsks）か、
	// パターンをコマンドラインで受け取る対象（Target.SearchDelim。sa/ と sa?）を受け取ったときに返す。
	// 実行の側は、入力欄で受け取った文字列かパターンを入れてから Parser.Resume に渡し、残りの文字を受け取った値を実行する。
	SurroundsLeft int

	// Mode は、実行の後に移るモード。
	Mode Mode

	// Inserted は、c や i のように挿入を伴うコマンドで、インサートモードで入力したもの（文字と削除の操作）の列である。
	// Parser は埋めない。インサートモードを抜けた時点で internal/command が埋め、ドットリピートに使う。
	// 文字と削除の操作を別の種類（InsertInput.Op）で持つので、入力した制御文字（'\b' など）を削除と取り違えない（#257 のレビュー）。
	Inserted []InsertInput
}

// InsertOp は、インサートモードの入力の記録（InsertInput）の 1 件の種類である。
type InsertOp uint8

// 入力の記録の種類。
const (
	// InsertRune は、文字 Rune をそのまま入れる。'\n' は行を分け、'\t' はタブ文字を入れる。制御文字も文字として入れる。
	// 端末から貼り付けたテキスト（bracketed paste）の改行とタブ文字もこれで入れ、字下げの設定と自動インデントを当てない。
	InsertRune InsertOp = iota
	// InsertDeletePrev は、カーソルの前の文字を消す（insert.delete-prev-char。<BS>）。
	InsertDeletePrev
	// InsertDeleteChar は、カーソルの文字を消す（insert.delete-char。<Del>）。
	InsertDeleteChar
	// InsertDeleteToLineEnd は、カーソルから行末まで消す（insert.delete-to-line-end）。
	InsertDeleteToLineEnd
	// InsertDeletePrevWord は、カーソルの前の単語を消す（insert.delete-prev-word）。
	InsertDeletePrevWord
	// InsertDeleteToLineStart は、カーソルから行の先頭まで消す（insert.delete-to-line-start）。
	InsertDeleteToLineStart
	// InsertTab は、インサートモードで打った <Tab> である。字下げの設定（indent.useSpaces、indent.width、tab.width）に従って、
	// タブ文字かスペースを入れる（FR-160）。ドットリピートでは、繰り返す位置で設定を当て直す（Vim の redo と同じ）。
	InsertTab
	// InsertLineBreak は、インサートモードで打った <CR> である。行を分け、設定 indent.auto が true なら前の行の字下げを写す（FR-162）。
	InsertLineBreak
	// InsertBack と InsertForward は、カーソルを、行をまたいで 1 文字前と後ろへ動かす（<V-Left> と <V-Right>。改行も 1 文字に数える）。
	// スニペットの入力位置の移動（FR-495）の記録で、カーソルキーと違って入力を区切らないので、ドットリピートは移動を挟んだ入力の全体を
	// 繰り返す。動く数を文字で持つので、繰り返す位置の行の番号と列に依らない。
	InsertBack
	InsertForward
	// InsertEraseBack は、カーソルの前の 1 符号位置を消す（<V-BS>）。InsertDeletePrev と違い、字下げの中でも字下げの幅では消さない。
	// 行の先頭では、前の行との間の改行を消す。スニペットの確定で、置き換える範囲だけを消すのに使う（FR-494）。
	InsertEraseBack
)

// InsertInput は、インサートモードの入力の記録の 1 件である。Op が InsertRune のときだけ Rune を使う。
type InsertInput struct {
	Op   InsertOp
	Rune rune
}

// Status は、キーの列の解釈（internal/input の Parser）が返す結果の種類を表す。
type Status int

// 結果の種類。
const (
	// StatusDone は、編集コマンドの値が 1 つ完成したことを表す。
	StatusDone Status = iota + 1
	// StatusInvalid は、どの操作にも当たらない列（dq など）を受け取り、解釈を捨てて初期状態に戻ったことを表す。
	StatusInvalid
	// StatusCanceled は、Esc で解釈を捨てて初期状態に戻ったことを表す。
	StatusCanceled
)

// Result は、Parser の結果の 1 件である。Command は Status が StatusDone のときだけ意味を持つ。
type Result struct {
	Command Command
	Status  Status
}
