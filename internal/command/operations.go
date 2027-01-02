package command

import (
	"errors"
	"fmt"

	"github.com/piplupflipper/vi-imitation/internal/command/ex"
	"github.com/piplupflipper/vi-imitation/internal/command/target"
	"github.com/piplupflipper/vi-imitation/internal/editcmd"
)

// operation は、本体の操作 1 つの、宣言と実装の組である。
// 操作を足すときは、operationRows（optable.go）に 1 行を足す。既定のキーは、internal/input の表に ID で書く。
type operation struct {
	editcmd.Operation
	impl impl
}

// impl は、操作の実装である。関数の型は、実行の種類ごとに違う。
// どの項目を書くかは、宣言の種類とモードで決まり、過不足は NewOperations が誤りにする（operation.check）。
type impl struct {
	// action は、対象を取らない操作の、ノーマルモードとビジュアルモードの実装である。キーから呼んだときも Ex コマンドから呼んだときも、
	// この関数を実行する。
	action actionFunc
	// operator は、オペレーターの実装である。対象（ビジュアルモードでは選択）を解決した範囲を受け取る。
	operator operatorFunc
	// linewise は、ビジュアルモードだけのオペレーターを、ほかのオペレーターで表すときの、その ID である。選択を行単位にしてから、
	// そのオペレーターとして働く（D は d。visualOperator）。operator の代わりに書く。
	linewise string
	// lines は、オペレーターが、対象の行の全体に働くこと（>、gc、J）を表す。文字単位の対象でも、閉じた範囲の全体に広げる（lineOperator）。
	// 見るのはこのパッケージだけなので、宣言の性質（editcmd.Traits）でなく、ここに置く。
	lines bool
	// motion と textObject は、モーションとテキストオブジェクトを、バッファの上の位置と範囲に解決する関数である。
	// 宣言と一緒に、internal/command/target が持つ（targetRows）。
	motion     target.MotionFunc
	textObject target.TextObjectFunc
	// insert は、対象を取らない操作の、インサートモードの実装である。
	insert insertFunc
}

// check は、実装が宣言の種類とモードに合わなければ誤りを返す。宣言そのものの誤りは editcmd.NewTable が確かめる。
func (op operation) check() error {
	im, action, linewise := op.impl, op.Kind == editcmd.OpAction, op.impl.linewise != ""
	switch {
	case (im.motion != nil) != (op.Kind == editcmd.OpMotion),
		(im.textObject != nil) != (op.Kind == editcmd.OpTextObject),
		(im.operator != nil || linewise) != (op.Kind == editcmd.OpOperator),
		linewise && (im.operator != nil || op.Modes != editcmd.MapVisual), im.lines && im.operator == nil,
		(im.action != nil) != (action && op.Modes&(editcmd.MapNormal|editcmd.MapVisual) != 0),
		(im.insert != nil) != (action && op.Modes&editcmd.MapInsert != 0):
		return fmt.Errorf("operation %q: implementation does not match kind %v and modes %04b", op.ID, op.Kind, op.Modes)
	}
	return nil
}

// checkLinewise は、行 op が別のオペレーターで表すもの（impl.linewise）のとき、そのオペレーターが実装を持ち、性質、移るモード、文字の引数が
// op と同じでなければ誤りを返す。編集を禁止したバッファの検査とキーの解釈は op の宣言を、ドットリピートは置き換えた後の宣言を使うためである。
func (o *Operations) checkLinewise(op operation) error {
	if op.impl.linewise == "" {
		return nil
	}
	base, ok := o.rows[op.impl.linewise]
	if !ok || base.impl.operator == nil || base.Traits != op.Traits || base.NextMode != op.NextMode || base.Args != op.Args {
		return fmt.Errorf("operation %q: does not match the operator %q it runs linewise", op.ID, op.impl.linewise)
	}
	return nil
}

// Operations は、本体の操作の、宣言と実装の表である（#1263）。NewOperations が 1 回だけ検査して作り、作った後は変わらないので、
// 複数の State で共有できる。呼び出し側は、同じ表を State（New）に渡し、宣言（Table）を internal/input に渡す。
type Operations struct {
	table *editcmd.Table
	rows  map[string]operation // ID から行へ
}

// NewOperations は、操作の表を作る。
// 宣言の誤り、ID の重なり、宣言に合わない実装、Ex コマンドの表が呼べない操作を指していることは、表を書いたプログラムの誤りで、誤りを返す。
func NewOperations() (*Operations, error) {
	return newOperations(operationRows(), ex.OperationIDs())
}

// newOperations は、行 rows の表を作り、Ex コマンドから呼ぶ操作 exIDs が呼べるものかを確かめる（NewOperations）。
func newOperations(rows []operation, exIDs []string) (*Operations, error) {
	o := &Operations{rows: make(map[string]operation, len(rows))}
	decls := make([]editcmd.Operation, 0, len(rows))
	var errs []error
	for _, row := range rows {
		errs = append(errs, row.check())
		decls = append(decls, row.Operation)
		o.rows[row.ID] = row // ID の重なりは NewTable が誤りにする
	}
	table, err := editcmd.NewTable(decls...)
	errs = append(errs, err)
	for _, row := range rows {
		errs = append(errs, o.checkLinewise(row))
	}
	for _, id := range exIDs {
		errs = append(errs, o.checkEx(id))
	}
	if err := errors.Join(errs...); err != nil {
		return nil, err
	}
	o.table = table
	return o, nil
}

// Table は、操作の宣言の表を返す。キーマップと操作の ID の一覧を作るために、internal/input に渡す。
func (o *Operations) Table() *editcmd.Table { return o.table }

// lookup は、ref が指す操作の行を返す。表に無い ID と、拡張機能の操作では、ok は false である。
func (o *Operations) lookup(ref editcmd.Ref) (op operation, ok bool) {
	if !ref.Builtin() {
		return operation{}, false
	}
	op, ok = o.rows[ref.ID]
	return op, ok
}

// checkEx は、操作 id が、Ex コマンドから呼べるもの（表にあり、キーの後に対象も文字も取らず、インサートモードへ移らない）でなければ誤りを返す。
// 本文を変える操作は呼べる。"|" の右のコマンドは、操作が成り立った後の本文とカーソルで実行する（runLine）。
// インサートモードへ移る操作を断るのは、行の右のコマンドを、入力を終える前に実行することになるためである。
func (o *Operations) checkEx(id string) error {
	op, ok := o.rows[id]
	switch {
	case !ok:
		return fmt.Errorf("ex command refers to unknown operation %q", id)
	case op.impl.action == nil || op.Args != (editcmd.CharArgs{}):
		return fmt.Errorf("ex command refers to operation %q, which cannot run without a key", id)
	case op.NextMode == editcmd.ModeInsert:
		return fmt.Errorf("ex command refers to operation %q, which enters insert mode", id)
	}
	return nil
}

// exOperation は、Ex コマンドが求めた操作（ex.ActionOperation）を実行する。
// キーから呼んだときと同じ実装を実行し、編集を禁止したバッファでは、本文を変える操作を断る。
// Vim の Ex コマンドと同じく、ドットリピートには記録しない。編集は、行のほかの編集とアンドゥの 1 単位にまとめる（runLine）。
// 呼べない操作（checkEx）は、実行せずに失敗にする。Ex コマンドの表の行は NewOperations が確かめているので、失敗するのは、
// 行を通さずに作った動作だけである。
func (s *State) exOperation(ref editcmd.Ref) error {
	if err := s.ops.checkEx(ref.ID); err != nil {
		return failf("%v", err)
	}
	cmd := editcmd.Command{Kind: editcmd.KindAction, Action: ref, Count: 1}
	if err := s.checkReadOnly(cmd); err != nil {
		return err
	}
	return s.action(cmd)
}
