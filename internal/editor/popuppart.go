package editor

import "github.com/piplupflipper/vi-imitation/internal/editcmd"

// この節は、ポップアップの部品の種類ごとの動作である。

// floatPart は、部品の種類 1 つの動作である（floatKind.part）。種類ごとに値だけが違うものは floatTraits に置く。
// 実装の型は状態を持たない。状態は、引数の f の floatContent にある。
//
// 既定の動作を持つ型は用意しない。種類を足したときに、メソッドの書き忘れをコンパイルで見つけるためである。
type floatPart interface {
	// keyFirst は、部品 f のキー k を、拡張機能の popupKeys より先に見る。floatKey が、"a の後のキーを分けた後に、
	// ノーマルモードとインサートモード（insert）のどちらでも最初に呼ぶ。
	// 扱ったら 1 つ目の戻り値で true を返す。2 つ目の戻り値は、k の前に State に解釈させるキーである（command.State.KeyHook の held）。
	// 偽と空を返したら、floatKey が続きのキーを見る。
	//
	// popupKeys の列か回数の途中（floatState.midKeys）でも呼ぶ。途中のキーを扱わない種類は、自分で確かめる。
	keyFirst(e *Editor, f *floatState, k editcmd.Key, insert bool) (bool, []editcmd.Key)
	// keyLast は、部品 f のノーマルモードのキー k が、popupKeys、ヘルプのキー、閉じるキーのどれでもないときに見る。扱ったら true を返す。
	keyLast(e *Editor, f *floatState, k editcmd.Key) bool
}

// part は、種類 k の動作を返す。
func (k floatKind) part() floatPart {
	switch k {
	case floatText:
		return textPart{}
	case floatList:
		return listPart{}
	case floatTree:
		return treePart{}
	case floatInput:
		return inputPart{}
	case floatFinder:
		return finderPart{}
	case floatConsole:
		return consolePart{}
	}
	return textPart{}
}

// textPart は、テキストの部品（floatText）の動作である。固有のキーを持たない。
type textPart struct{}

func (textPart) keyFirst(*Editor, *floatState, editcmd.Key, bool) (bool, []editcmd.Key) {
	return false, nil
}

func (textPart) keyLast(*Editor, *floatState, editcmd.Key) bool { return false }

// listPart は、一覧の部品（floatList）の動作である。
type listPart struct{}

func (listPart) keyFirst(*Editor, *floatState, editcmd.Key, bool) (bool, []editcmd.Key) {
	return false, nil
}

func (listPart) keyLast(e *Editor, f *floatState, k editcmd.Key) bool { return e.selectKey(f, k) }

// treePart は、木の部品（floatTree）の動作である。
type treePart struct{}

func (treePart) keyFirst(*Editor, *floatState, editcmd.Key, bool) (bool, []editcmd.Key) {
	return false, nil
}

func (treePart) keyLast(e *Editor, f *floatState, k editcmd.Key) bool { return e.selectKey(f, k) }

// inputPart は、1 行の入力の部品（floatInput）の動作である。
type inputPart struct{}

// インサートモードの <CR> と入力の行のキーは、popupKeys の列か回数の途中（midKeys）かを確かめずに扱う。
func (inputPart) keyFirst(e *Editor, f *floatState, k editcmd.Key, insert bool) (bool, []editcmd.Key) {
	return insert && (e.selectKey(f, k) || e.inputLineKey(f, k)), nil
}

func (inputPart) keyLast(e *Editor, f *floatState, k editcmd.Key) bool { return e.selectKey(f, k) }

// finderPart は、ファインダー（floatFinder）の動作である。
type finderPart struct{}

func (finderPart) keyFirst(e *Editor, f *floatState, k editcmd.Key, insert bool) (bool, []editcmd.Key) {
	if !f.midKeys() && e.finderKey(f, k, insert) {
		return true, nil
	}
	return insert && e.inputLineKey(f, k), nil
}

func (finderPart) keyLast(e *Editor, f *floatState, k editcmd.Key) bool { return e.selectKey(f, k) }

// consolePart は、書き足すテキストと入力の行の組（floatConsole）の動作である。キーは入力の行のもので、出力のキーは
// consoleOutputKey が扱う。
type consolePart struct{}

func (consolePart) keyFirst(e *Editor, f *floatState, k editcmd.Key, insert bool) (bool, []editcmd.Key) {
	if f.midKeys() {
		return false, nil
	}
	return e.consoleKey(f, k, insert)
}

func (consolePart) keyLast(e *Editor, f *floatState, k editcmd.Key) bool {
	return e.selectKey(f, k) || e.consoleNormalKey(f, k)
}
