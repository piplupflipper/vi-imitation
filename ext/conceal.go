package ext

import "fmt"

// MethodConcealSet は、拡張機能から本体への通知である（#523 で API 0.31.0 に足した）。params は ConcealSetParams。
// バッファの範囲を画面に出さない（隠す）ようにする（基本設計 6.1 の「隠した範囲」。FR-367〜FR-373。Neovim 0.12.5 の extmark の
// conceal に "" を付け、conceallevel を 3、concealcursor を nvic にしたときの見え方）。
// markdown の描画の拡張機能が、強調の記号やリンクの URL を隠すのに使う。
//
// 隠した範囲の文字は描かず、後ろの本文を左へ詰める。行の折り返し、gj と gk、横のスクロール、タブ文字の幅、ルーラーの列、望みの列、
// マウスで押した位置は、隠した後の見た目で数える。ノーマルモードとビジュアルモードの移動と編集のコマンドは、カーソルを隠した文字の上に
// 置かない（着地点が隠した文字なら、見えている文字へ移す）。一覧が届いたときに、カーソル（ビジュアルモードでは選択の両端）が隠した文字の上に
// あれば、同じく見えている文字へ移す（ファイルを開いた直後や、:N、G、検索で一覧の届いていない行へ移った後。Neovim は動かさない）。
// コマンドラインモードの間に届いた一覧では、ノーマルモードへ戻ってから移す。ただし、インサートモードを抜けた位置のカーソルは、
// 抜けてからカーソルが動くかバッファが変わるまでの間に一覧が届いても動かさず（スクロールや :w を挟んでも）、次のコマンドはその位置に働く
// （Neovim と同じ。行末の **bold** の閉じの * の上の a は、強調の後ろに入る）。オペレーターの後の移動（dw など）は、
// 隠した文字も本文の文字として数える。
// インサートモードの間も隠したままにする（隠した範囲の中にもカーソルを置ける）。インサートモードの窓では素の本文を見せたい拡張機能は、
// HideModes に ModeInsert を書く（0.32.0 から。hidemode.go）。古い本体では、空の一覧を送って戻す。
// 隠すのは編集の client の画面のバッファの表示領域だけで、ポップアップとプレビューの中には素の本文を描く。
//
// 範囲の代わりに文字列を出したいときは、範囲の始まりの位置に inline の仮想テキスト（virtualText/set）を置く。
// 隠した範囲の中の位置の inline の仮想テキストは隠さず、範囲の後ろの最初の見える文字の前に出る。
//
// 一覧は、送った拡張機能とバッファの組ごとに持ち、同じ組の前の一覧だけを置き換える。空の一覧を送ると、その組の範囲を消す（隠さなくなる）。
// 位置は、診断（diagnostic/set）と同じく、本体がバッファへ編集を適用するたびにその編集に合わせてずらす（基本設計 6.7 の表示のデータ）。
// ずらし方は Neovim の extmark の既定と同じく、範囲の始まりへの挿入は範囲の前に、終わりへの挿入は範囲の後ろに入って隠さず、
// 範囲の内側への挿入は範囲を広げて隠す。ずらして空になった範囲と、改行を入れて 2 行に分かれた範囲は捨てる。
// Version の扱いも診断と同じである（現在より新しい番号の一覧は捨て、本体が覚えている編集より古い番号の空でない一覧も捨てる）。
// 拡張機能が異常で終わるか止まったら、本体はその拡張機能の範囲をすべて消す。
//
// 古い本体（0.30.0 まで）は、知らない通知として捨てる（ログに残すだけ）ので、何も隠さない。
// 使う拡張機能は、要る版を VersionLess で initialize の apiVersion と比べ、古い本体では隠さずに描く形に代える。
const MethodConcealSet = "conceal/set"

// Conceal は、隠すバッファの 1 つの範囲である。
// 項目ごとのオブジェクトにしてあるので、後の版で、範囲の代わりの文字や、行の全体を隠す指定を、省ける項目として足せる。
type Conceal struct {
	// Range は、隠す範囲である（終わりの位置を含まない）。始まりと終わりは同じ行でなければならない（行の区切りは隠さない）。
	// 端が文字（後に続く結合文字を含む 1 文字）の途中を指すときは、仮想テキストの位置と同じく、その文字の位置として扱う
	// （始まりが文字の途中ならその文字から隠し、終わりが文字の途中ならその文字は隠さない）。行の長さより後ろは、行の長さで切る。
	// 空の範囲は何も隠さない。同じ拡張機能や別の拡張機能の範囲と重なってもよい。
	Range Range `json:"range"`
}

// ConcealSetParams は、conceal/set の params である。
type ConcealSetParams struct {
	Buffer BufferID `json:"buffer"`
	// Version は、一覧を計算するもとにしたバージョン番号である。
	Version Version `json:"version"`
	// Conceals は、バッファ全体について、この拡張機能が隠す範囲の一覧である。空（nil を含む）なら、その組の範囲を消す。
	Conceals []Conceal `json:"conceals"`
	// HideModes は、この一覧を無いものとして扱うモードの名前である（API 0.32.0 で足した。#528。hidemode.go）。
	// ModeInsert を書くと、インサートモードの窓では隠さず、カーソルの規則にも使わない。空なら、どのモードでも隠す。
	// 古い本体（0.31.0 まで）は読まずに捨てる。
	HideModes []Mode `json:"hideModes,omitempty"`
}

// Validate は、どの範囲も位置が負でなく、始まりと終わりが同じ行で、終わりが始まりより前でないことと、
// HideModes の名前を本体が知ることを確かめる。
// 本体は、誤りのある通知をログに書いて捨てる（前の一覧を残す）。
func (p *ConcealSetParams) Validate() error {
	if err := checkHideModes(p.HideModes); err != nil {
		return err
	}
	for i, c := range p.Conceals {
		s, e := c.Range.Start, c.Range.End
		switch {
		case s.Line < 0 || s.Byte < 0 || e.Byte < 0:
			return fmt.Errorf("conceals[%d]: negative position", i)
		case s.Line != e.Line:
			return fmt.Errorf("conceals[%d]: range spans lines %d to %d", i, s.Line, e.Line)
		case e.Byte < s.Byte:
			return fmt.Errorf("conceals[%d]: end %d is before start %d", i, e.Byte, s.Byte)
		}
	}
	return nil
}
