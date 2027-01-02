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

// Operation は、操作の宣言である。実装を持つパッケージが、実装と同じ行に書く（internal/command の operations）。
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
	// Description は、キーの一覧（FR-90）と操作の ID の一覧に出す説明文である。
	Description string
	// TakesChar は、キーの列の後に、文字の引数を 1 つ取るかを表す（r）。
	TakesChar bool
	// Traits は、操作の性質である。
	Traits Traits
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
	Repeats bool
}

// check は、宣言に足りない項目か、矛盾する項目があれば誤りを返す。
func (op Operation) check() error {
	switch {
	case op.ID == "":
		return errors.New("operation without ID")
	case op.Kind < OpMotion || op.Kind > OpAction:
		return fmt.Errorf("operation %q: invalid kind %v", op.ID, op.Kind)
	case op.Modes == 0:
		return fmt.Errorf("operation %q: no modes", op.ID)
	case op.Description == "":
		return fmt.Errorf("operation %q: no description", op.ID)
	case op.Traits.Edits != EditsNone && op.Traits.Edits != EditsText:
		return fmt.Errorf("operation %q: edits not specified", op.ID)
	case op.Traits.Repeats && op.Traits.Edits != EditsText:
		return fmt.Errorf("operation %q: repeats without edits", op.ID)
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
