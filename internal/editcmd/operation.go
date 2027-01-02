package editcmd

import (
	"errors"
	"fmt"
	"slices"
)

// OperationKind は、操作の種類を表す。キーの後に何を読むかと、実行の側がどう働かせるかが、種類で決まる。
type OperationKind int

// 操作の種類。
const (
	// OpMotion は、モーションである。ノーマルモードでは移動、オペレーターの後では対象になる。
	OpMotion OperationKind = iota + 1
	// OpOperator は、対象を取るオペレーターである（d、c、y など）。
	OpOperator
	// OpTextObject は、オペレーターの後（とビジュアルモード）で使うテキストオブジェクトである。
	OpTextObject
	// OpAction は、対象を取らずに完結する操作である（x、p、i など）。
	OpAction
)

func (k OperationKind) String() string {
	switch k {
	case OpMotion:
		return "motion"
	case OpOperator:
		return "operator"
	case OpTextObject:
		return "text object"
	case OpAction:
		return "action"
	}
	return fmt.Sprintf("OperationKind(%d)", int(k))
}

// MapMode は、キーの割り当てが有効なモードの集合を表すビットの集合である。
// 基本設計 7 章の設定の keymap がモードごとであることに合わせた軸である。
type MapMode uint8

// キーの割り当てが有効なモード。
const (
	MapNormal          MapMode = 1 << iota // ノーマルモード
	MapVisual                              // ビジュアルモード
	MapOperatorPending                     // オペレーターの後（対象を待つ間）
	MapInsert                              // インサートモード
)

// Operation は、操作の宣言である。実装を持つパッケージが、実装と同じ行に書く（internal/command の operationRows と、
// internal/command/target の Motions と TextObjects）。
// 実装の関数は持たない。関数の型は、実装を持つパッケージの状態に依存するためである。
// どのキーに割り当てるかも持たない。既定のキーは internal/input が、ID で操作を指して決める。
type Operation struct {
	// ID は、操作の名前である。表の中で一意で、設定の keymap に書ける公開の名前なので変えない。
	ID string
	// Kind は、操作の種類である。
	Kind OperationKind
	// Modes は、キーを割り当てられるモードである。設定の keymap は、このモードのどれにでも割り当てられる。
	// 既定のキーがこのうちの一部のモードだけで働くときは、internal/input の既定のキーの行に、そのキーのモードを書く。
	Modes MapMode
	// Internal は、利用者に見せない操作であることを表す。設定の keymap に書けず、操作の ID の一覧にも出ない。
	// Parser が、決まったキーの読み方から直接作る操作（見比べの do と dp）に使う。そのキーの説明文は internal/input の ParserKeys にある。
	Internal bool
	// Description は、キーの一覧（FR-90）と操作の ID の一覧に出す説明文である。Internal の操作には書かない。
	Description string
	// LineDescription は、オペレーターを重ねて行を対象にするキー（dd）の説明文である（FR-456）。
	// ノーマルモードに割り当てられるオペレーターには必ず書き、ほかの操作には書かない。
	LineDescription string
	// Args は、文字の引数の取り方である。ゼロ値は、取らないことを表す。
	Args CharArgs
	// NextMode は、実行の後に移るモードである（i ならインサートモード）。
	NextMode Mode
	// Traits は、操作の性質である。
	Traits Traits
}

// CharArgKind は、操作が取る文字の引数の種類である。受け取った文字を編集コマンドの値のどこに入れるかが、種類で決まる。
type CharArgKind int

// 文字の引数の種類。
const (
	// ArgNone は、文字の引数を取らないことを表す。
	ArgNone CharArgKind = iota
	// ArgChar は、1 つの文字である（r、f）。モーションとテキストオブジェクトでは Target.Char に、ほかの操作では Command.Char に入る。
	ArgChar
	// ArgSurround は、囲みの文字である（sa、sd、sr、is。基本設計 4.8）。テキストオブジェクトでは Target.Surround に、ほかの操作では
	// Command.Surrounds に入る。
	ArgSurround
	// ArgPattern は、検索のパターンである（/、?）。Target.Pattern に入る。1 文字ずつのキーではなく、実行の側がコマンドラインで
	// 受け取るので、Parser はパターンを待たずに、パターンの無い値を返す。
	ArgPattern
)

// CharArgs は、操作が文字の引数をいくつ、何として取るかの宣言である。ゼロ値は、取らないことを表す。
// 取る位置は、オペレーターでは対象の後（ビジュアルモードではキーの列の直後）、ほかの操作ではキーの列の直後である。
// OneChar、Surrounds、SurroundsByCount、PatternArg で作る。
type CharArgs struct {
	// Kind は、文字の引数の種類である。
	Kind CharArgKind
	// N は、Parser がキーとして取る数である。ByCount が真のときと、パターンでは 0 にする。
	N int
	// ByCount は、キーの前の回数の数だけ取ることを表す（2saiw([。回数を省けば 1 つ）。この回数は、対象の回数に掛けない（FR-487）。
	ByCount bool
	// Delim は、パターンを受け取るコマンドラインの先頭に出し、パターンの終わりの区切りにもする文字である（/ か ?）。ほかの種類では 0 である。
	Delim rune
}

// OneChar は、文字を 1 つ取る宣言を返す（r、f）。
func OneChar() CharArgs { return CharArgs{Kind: ArgChar, N: 1} }

// Surrounds は、囲みの文字を n 個取る宣言を返す（sd は 1、sr は 2）。
func Surrounds(n int) CharArgs { return CharArgs{Kind: ArgSurround, N: n} }

// SurroundsByCount は、囲みの文字を、キーの前の回数の数だけ取る宣言を返す（sa と、ビジュアルモードの sr）。
func SurroundsByCount() CharArgs { return CharArgs{Kind: ArgSurround, ByCount: true} }

// PatternArg は、検索のパターンを、先頭の文字が delim のコマンドラインで受け取る宣言を返す（/、?）。
func PatternArg(delim rune) CharArgs { return CharArgs{Kind: ArgPattern, Delim: delim} }

// AllowedModes は、種類が kind の操作のキーを割り当てられるモードを返す。種類が正しくなければ 0 である。
func AllowedModes(kind OperationKind) MapMode {
	switch kind {
	case OpMotion:
		return MapNormal | MapVisual | MapOperatorPending
	case OpOperator:
		return MapNormal | MapVisual
	case OpTextObject:
		return MapVisual | MapOperatorPending
	case OpAction:
		return MapNormal | MapVisual | MapInsert
	}
	return 0
}

// CheckCall は、操作の種類 kind、キーを割り当てるモード modes、文字の引数の取り方 args の組が、キーの解釈と実行で扱えるものでなければ
// 誤りを返す。操作の表を作るとき（NewTable）と、キーを登録するとき（internal/input の Keymap.Bind）の両方が、この規則で確かめる。
//
//   - modes は、kind のキーを割り当てられるモード（AllowedModes）に含まれる
//   - args は、kind の操作が値に入れる場所を持つ取り方である
//   - modes にインサートモードが含まれるなら、args は取らないことを表すゼロ値である。インサートモードは 1 つのキーで操作を呼び、
//     続く文字を待たないためである
func CheckCall(kind OperationKind, modes MapMode, args CharArgs) error {
	if modes == 0 || modes&^AllowedModes(kind) != 0 {
		return fmt.Errorf("invalid modes for %v: %04b", kind, modes)
	}
	if modes&MapInsert != 0 && args != (CharArgs{}) {
		return fmt.Errorf("character arguments in insert mode: %+v", args)
	}
	return args.check(kind)
}

// check は、種類が kind の操作に使えない取り方なら誤りを返す（CheckCall）。
func (a CharArgs) check(kind OperationKind) error {
	ok := false
	switch a.Kind {
	case ArgNone:
		ok = a == CharArgs{}
	case ArgChar:
		ok = a == OneChar()
	case ArgSurround:
		switch kind {
		case OpMotion:
		case OpTextObject:
			ok = a == Surrounds(1) // 対象の前の回数は、対象に掛ける（d2as(）
		case OpOperator, OpAction:
			ok = a.ByCount == (a.N == 0) && a.N >= 0 && a.Delim == 0
		}
	case ArgPattern:
		ok = kind == OpMotion && a.Delim != 0 && a == PatternArg(a.Delim)
	}
	if !ok {
		return fmt.Errorf("invalid character arguments for %v: %+v", kind, a)
	}
	return nil
}

// EditKind は、操作が、カーソルのあるバッファの本文を変えるかを表す。
// ゼロ値は「指定していない」で、NewTable が断る。指定を忘れた操作が、編集を禁止したバッファで断られずに動くことを防ぐためである。
type EditKind int

// 本文を変えるか。
const (
	// EditsNone は、本文を変えず、インサートモードへも移らないことを表す。編集を禁止したバッファでも実行する。
	EditsNone EditKind = iota + 1
	// EditsText は、本文を変えうるか、インサートモードへ移ることを表す。編集を禁止したバッファでは、実行の前に断る（FR-85）。
	EditsText
)

// Traits は、操作の性質である。
type Traits struct {
	// Edits は、本文を変えるかである。省略できない。
	Edits EditKind
	// Repeats は、ドットリピート（.）で繰り返すことを表す（FR-06）。Edits が EditsText の操作だけが真にできる。
	// インサートモードへ移る操作は、インサートモードを抜けた時点で記録するので、偽にする。
	// インサートモードだけの操作も、入力の記録の一部として繰り返すので、偽にする。
	Repeats bool
	// Jumps は、成り立ったときに、移る前のカーソルの位置をジャンプリストに残すことを表す（Vim の jump-motions）。モーションだけが真にできる。
	// オペレーターの対象にしたとき（dG）とビジュアルモードの移動でも、移る先が同じ位置（1 行目での gg）でも残す（Vim 9.1 で確かめた）。
	Jumps bool
	// Fold は、成り立った後に、カーソルのある閉じた範囲を開くかである（FR-468）。モーションと、対象を取らない操作だけが、閉じたまま
	// （FoldKeep）以外にできる。モーションでは移動として使ったときだけに効き、オペレーターの対象にしたときは見ない。
	Fold FoldRule
}

// FoldRule は、操作の後に、カーソルのある閉じた範囲（折りたたみ）をどう扱うかを表す。
type FoldRule int

// 閉じた範囲の扱い。
const (
	// FoldKeep は、閉じたままにすることを表す（j、G、スクロール）。カーソルは、範囲の残る行に置く。
	FoldKeep FoldRule = iota
	// FoldOpen は、カーソルの行が見えるまで開くことを表す（w、n、u）。
	FoldOpen
	// FoldOpenOnLineChange は、別の行へ移ったときだけ開くことを表す（%）。モーションだけに書ける。
	FoldOpenOnLineChange
)

// check は、宣言に足りない項目か、矛盾する項目があれば誤りを返す。
func (op Operation) check() error {
	switch {
	case op.ID == "":
		return errors.New("operation without ID")
	case op.Kind < OpMotion || op.Kind > OpAction:
		return fmt.Errorf("operation %q: invalid kind %v", op.ID, op.Kind)
	case op.Modes == 0:
		return fmt.Errorf("operation %q: no modes", op.ID)
	case op.Description == "" && !op.Internal:
		return fmt.Errorf("operation %q: no description", op.ID)
	case op.Description != "" && op.Internal:
		return fmt.Errorf("operation %q: internal operation with a description", op.ID)
	case op.Traits.Edits != EditsNone && op.Traits.Edits != EditsText:
		return fmt.Errorf("operation %q: edits not specified", op.ID)
	case op.Traits.Repeats && op.Traits.Edits != EditsText:
		return fmt.Errorf("operation %q: repeats without edits", op.ID)
	case op.Traits.Repeats && (op.NextMode == ModeInsert || op.Modes == MapInsert):
		return fmt.Errorf("operation %q: repeats, but the input in insert mode is recorded instead", op.ID)
	case op.NextMode == ModeInsert && op.Traits.Edits != EditsText:
		return fmt.Errorf("operation %q: enters insert mode without edits", op.ID)
	case (op.Kind == OpMotion || op.Kind == OpTextObject) && op.Traits.Edits != EditsNone:
		return fmt.Errorf("operation %q: %v edits text", op.ID, op.Kind)
	case op.Traits.Jumps && op.Kind != OpMotion:
		return fmt.Errorf("operation %q: records a jump, but is not a motion", op.ID)
	case op.Traits.Fold < FoldKeep || op.Traits.Fold > FoldOpenOnLineChange,
		op.Traits.Fold != FoldKeep && op.Kind != OpMotion && (op.Kind != OpAction || op.Traits.Fold != FoldOpen):
		return fmt.Errorf("operation %q: invalid fold rule %d for %v", op.ID, op.Traits.Fold, op.Kind)
	case (op.Kind == OpOperator && op.Modes&MapNormal != 0) != (op.LineDescription != ""):
		return fmt.Errorf("operation %q: line description must be given exactly for operators in normal mode", op.ID)
	}
	if err := CheckCall(op.Kind, op.Modes, op.Args); err != nil {
		return fmt.Errorf("operation %q: %w", op.ID, err)
	}
	return nil
}

// Table は、操作の宣言を ID で引く表である。作った後は変わらないので、複数の goroutine から読める。
// nil の *Table は、空の表として使える。
type Table struct {
	ops   []Operation
	index map[string]int // ID から ops の添字へ
}

// NewTable は、ops を登録の順に持つ表を作る。宣言に足りない項目があるか、ID が重なれば誤りを返す。
func NewTable(ops ...Operation) (*Table, error) {
	t := &Table{ops: slices.Clone(ops), index: make(map[string]int, len(ops))}
	for i, op := range t.ops {
		if err := op.check(); err != nil {
			return nil, err
		}
		if _, dup := t.index[op.ID]; dup {
			return nil, fmt.Errorf("operation %q: duplicate ID", op.ID)
		}
		t.index[op.ID] = i
	}
	return t, nil
}

// Get は、ID が id の操作の宣言を返す。無ければ ok は false である。
func (t *Table) Get(id string) (op Operation, ok bool) {
	if t == nil {
		return Operation{}, false
	}
	i, ok := t.index[id]
	if !ok {
		return Operation{}, false
	}
	return t.ops[i], true
}

// All は、操作の宣言を登録の順に返す。返す値は写しである。
func (t *Table) All() []Operation {
	if t == nil {
		return nil
	}
	return slices.Clone(t.ops)
}
