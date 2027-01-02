package input

import (
	"fmt"
	"slices"
	"strings"

	"github.com/piplupflipper/vi-imitation/internal/editcmd"
)

// spec は、本体の操作の表の 1 行で、既定のキーと操作の対応を表す。
//
// inTable が真の行は、宣言（種類、割り当てられるモード、説明文など）が操作の表（editcmd.Table）にある操作を指す。keys と id と、要れば modes と
// desc だけを書く。
// 偽の行は、まだ操作の表に移していない操作で、残りの項目に宣言を書く。どちらの行も resolve で読む。
type spec struct {
	keys string // editcmd.ParseKeysLeader の表記。<Leader> を含んでよい（tableKeymap）
	id   string
	// inTable は、操作の宣言が操作の表にあることを表す。
	inTable bool
	args    editcmd.CharArgs
	next    editcmd.Mode // 実行の後のモード
	// modes は、このキーが働くモードである。0 なら、inTable の行では操作の宣言のモード、ほかの行では種類ごとの既定（defaultModes）である。
	// 操作を割り当てられるモードの一部だけで働くキー（ノーマルモードでは別の操作のキーである、ビジュアルモードの x など）に書く。
	modes MapMode
	// desc は、キーの一覧（FR-90）に出す説明文である（Binding.Description）。
	// inTable の行では、省くと宣言の説明文になる。宣言と違う説明文を出すキー（ビジュアルモードの x の「選択を消す」など）だけに書く。
	desc string
	// line は、オペレーターを重ねて行を対象にするキー（dd）の説明文である（Binding.LineDescription）。
	// ノーマルモードのオペレーターの行にはどれも書く（テストが確かめる）。
	line string
}

// resolvedSpec は、操作の宣言を引いた行である（spec.resolve）。
type resolvedSpec struct {
	keys string
	// modes は、このキーが働くモード、desc は、このキーの説明文である。
	modes MapMode
	desc  string
	// op は、操作の宣言である。操作の表に移していない操作では、行に書いた宣言から作るので、Modes はこの行のモードだけになる
	// （操作の全部のモードは、同じ ID の行を合わせたものになる。Actions）。性質（Traits）は入らない。
	op editcmd.Operation
}

// resolve は、行 s の操作の宣言を引く。inTable の行では操作の表 ops の宣言を、ほかの行では行に書いた宣言と、行のある表の種類 kind を使う。
// 次の行は、表を書いたプログラムの誤りなので panic する。
//   - inTable の行で、宣言が ops に無いか、行にも宣言（宣言と同じ説明文を含む）が書いてあるか、modes が宣言のモードに含まれない
//   - inTable でない行で、宣言が ops にもある
func (s spec) resolve(kind BindingKind, ops *editcmd.Table) resolvedSpec {
	op, ok := ops.Get(s.id)
	if !s.inTable {
		if ok {
			panic(fmt.Sprintf("操作 %s の宣言が、操作の表と既定のキーの表の両方にある", s.id))
		}
		if s.modes == 0 {
			s.modes = defaultModes[kind]
		}
		return resolvedSpec{keys: s.keys, modes: s.modes, desc: s.desc, op: editcmd.Operation{
			ID: s.id, Kind: kind, Modes: s.modes, Description: s.desc, LineDescription: s.line, Args: s.args, NextMode: s.next,
		}}
	}
	switch {
	case !ok:
		panic(fmt.Sprintf("既定のキー %q の操作 %s の宣言が、操作の表に無い", s.keys, s.id))
	case s != spec{keys: s.keys, id: s.id, inTable: true, modes: s.modes, desc: s.desc} || s.desc == op.Description:
		panic(fmt.Sprintf("操作 %s の宣言が、操作の表と既定のキーの表の両方にある", s.id))
	case s.modes&^op.Modes != 0:
		panic(fmt.Sprintf("既定のキー %q のモード（%04b）が、操作 %s を割り当てられるモード（%04b）に含まれない", s.keys, s.modes, s.id, op.Modes))
	}
	r := resolvedSpec{keys: s.keys, modes: s.modes, desc: s.desc, op: op}
	if r.modes == 0 {
		r.modes = op.Modes
	}
	if r.desc == "" {
		r.desc = op.Description
	}
	return r
}

// binding は、行をキーの列 keys の登録にする。行を対象にするキー（dd）はノーマルモードだけにあるので、その説明文は、
// ノーマルモードで働くキーだけに入れる。
func (r resolvedSpec) binding(keys []editcmd.Key) Binding {
	b := Binding{
		Kind: r.op.Kind, Modes: r.modes, Keys: keys, Ref: editcmd.Ref{ID: r.op.ID},
		Args: r.op.Args, NextMode: r.op.NextMode, Description: r.desc,
	}
	if r.modes&MapNormal != 0 {
		b.LineDescription = r.op.LineDescription
	}
	return b
}

// 本体の操作の一覧。
// 一覧は issue #9 の「3.」の案（段階 1）で、裁定待ちである。
// 追加・削除はこの表の行の変更だけで済み、Parser には手を入れなくてよい。
// 実行の側（internal/command）がこの ID で実装を引く。
// 操作の宣言は、実装を持つパッケージの操作の表（internal/command の operations）へ移していく（#1257）。移した操作の行には inTable を書く。
// ID は公開のインターフェイスである。利用者は設定の keymap の右辺に { "action": "<ID>" } と書いて、キーに操作を割り当てる
// （FR-126。UserBinding）。ID の名前を変えると利用者の設定が壊れるので、変えない。消すときは要件定義の ID と同じく欠番にする。
// ID の一覧は docs/usage.md の「操作の ID の一覧」にあり、テスト（TestActionIDDoc）が表と照合する。
// desc はキーの一覧（FR-90。基本設計 7.2）に出す説明文で、inTable の行のほかは、どの行にも書く（テストが確かめる）。
// キーの一覧を分ける用途の分類（FR-463）は、purpose.go の表に ID で書く。ID を足したら、そちらにも足す（テストが確かめる）。
//
// ~ は Vim の既定（tildeop が off）に合わせ、対象を取らない操作にした。大文字と小文字のオペレーターは g~、gu、gU である。
// マクロ（q、@）とドットリピート（.）は、Parser が記録中かどうかで読み方を変えるので、表ではなく Parser が持つ。
// その説明文は parserKeys にある。
// 有効なモードは、modes を書かない行では種類ごとの既定（defaultModes）である。
// ビジュアルモードでは、オペレーター（d、c、y など）は選択を対象にする。ビジュアルモードだけの登録は modes に MapVisual を書く。
//
// 英字 1 文字の大文字のキーは、同じモードの小文字のキーの操作の、向きを逆にしたもの（n と N）、単位を大きくしたもの（w と W）、
// 行の端まで広げたもの（d と D）のどれかにする（FR-144）。例外は J（行をつなげる）と K（ホバー）だけである。
// 大文字のキーを足すときは、TestUppercaseKeys の表にその関係を書く。
//
// req: FR-03, FR-144
var (
	builtinMotions = []spec{
		{keys: "h", id: "left", desc: "左へ"},
		{keys: "j", id: "down", desc: "下の行へ"},
		{keys: "k", id: "up", desc: "上の行へ"},
		{keys: "l", id: "right", desc: "右へ"},
		{keys: "gj", id: "display-down", desc: "見た目の行で 1 行下へ（行を折り返さないときは j と同じ）"},
		{keys: "gk", id: "display-up", desc: "見た目の行で 1 行上へ（行を折り返さないときは k と同じ）"},
		{keys: "w", id: "word-next", desc: "次の単語の先頭へ"},
		{keys: "b", id: "word-prev", desc: "前の単語の先頭へ"},
		{keys: "e", id: "word-end", desc: "単語の末尾へ"},
		{keys: "W", id: "bigword-next", desc: "次の空白区切りの単語の先頭へ"},
		{keys: "B", id: "bigword-prev", desc: "前の空白区切りの単語の先頭へ"},
		{keys: "E", id: "bigword-end", desc: "空白区切りの単語の末尾へ"},
		{keys: "0", id: "line-start", desc: "行の先頭へ"},
		{keys: "^", id: "line-first-nonblank", desc: "行の最初の空白でない文字へ"},
		{keys: "$", id: "line-end", desc: "行の末尾へ"},
		{keys: "gg", id: "file-start", desc: "最初の行へ（回数があればその行へ）"},
		{keys: "G", id: "file-end", desc: "最後の行へ（回数があればその行へ）"},
		{keys: "f", id: "find-forward", args: editcmd.OneChar(), desc: "行の中で右の {文字} へ"},
		{keys: "F", id: "find-backward", args: editcmd.OneChar(), desc: "行の中で左の {文字} へ"},
		{keys: "t", id: "till-forward", args: editcmd.OneChar(), desc: "行の中で右の {文字} の手前へ"},
		{keys: "T", id: "till-backward", args: editcmd.OneChar(), desc: "行の中で左の {文字} の手前へ"},
		{keys: ";", id: "find-repeat", desc: "直前の f、F、t、T を繰り返す"},
		{keys: ",", id: "find-repeat-reverse", desc: "直前の f、F、t、T を逆向きに繰り返す"},
		{keys: "%", id: "match-pair", desc: "対応する括弧へ"},
		{keys: "{", id: "paragraph-prev", desc: "前の段落へ"},
		{keys: "}", id: "paragraph-next", desc: "次の段落へ"},
		// 検索。/ と ? は、実行の側（internal/command）がコマンドラインでパターンを受け取ってから移る。
		// n と N は直前の検索を繰り返す。* と # は移らない操作なので、操作の表（builtinActions）にある。
		{keys: "/", id: "search-forward", desc: "前方へ検索する"},
		{keys: "?", id: "search-backward", desc: "後方へ検索する"},
		{keys: "n", id: "search-next", desc: "直前の検索を同じ向きに繰り返す"},
		{keys: "N", id: "search-prev", desc: "直前の検索を逆向きに繰り返す"},
		// 矢印キーと Home、End は、Vim 9.1 の既定（'whichwrap' に < > が無い）と同じく h、j、k、l、0、$ と同じ働きにする。
		// 修飾キーの付いたもの（<S-Right> の w、<C-Home> の gg など）は登録しない。
		{keys: "<Left>", id: "left", desc: "左へ"},
		{keys: "<Down>", id: "down", desc: "下の行へ"},
		{keys: "<Up>", id: "up", desc: "上の行へ"},
		{keys: "<Right>", id: "right", desc: "右へ"},
		{keys: "<Home>", id: "line-start", desc: "行の先頭へ"},
		{keys: "<End>", id: "line-end", desc: "行の末尾へ"},
	}

	builtinOperators = []spec{
		{keys: "d", id: "delete", inTable: true},
		{keys: "c", id: "change", next: editcmd.ModeInsert, desc: "消して入力する", line: "行を消して入力する"},
		{keys: "y", id: "yank", desc: "ヤンクする", line: "行をヤンクする"},
		{keys: "g~", id: "toggle-case", desc: "大文字と小文字を入れ替える", line: "行の大文字と小文字を入れ替える"},
		{keys: "gu", id: "lowercase", desc: "小文字にする", line: "行を小文字にする"},
		{keys: "gU", id: "uppercase", desc: "大文字にする", line: "行を大文字にする"},
		// 行のコメントを切り替える（Neovim 0.12.5 の gc。FR-169）。ビジュアルモードでは選んだ行を切り替える。
		// ビジュアルモードの <C-_> と <C-/> は、オーナーの nvim の割り当て（ビジュアルモードでは gc）に合わせた。
		// 端末は Ctrl-/ を多くの場合 0x1f で送り、internal/term は <C-_> と読む。<C-/> は CSI u で区別して送る端末のための登録である。
		// req: FR-169
		{keys: "gc", id: "comment", desc: "行のコメントを切り替える", line: "行のコメントを切り替える"},
		{keys: "<C-_>", id: "comment", modes: MapVisual, desc: "選んだ行のコメントを切り替える（gc）"},
		{keys: "<C-/>", id: "comment", modes: MapVisual, desc: "選んだ行のコメントを切り替える（gc）"},
		// 囲みを足す（vim-sandwich の sa。FR-73、FR-484、基本設計 4.8）。対象の後に囲みの文字を、sa の前の回数の数だけ取る（FR-487）。
		// ビジュアルモードの s は、囲みの操作の接頭辞にした（要件定義 1.1）。選択を消して入力する操作は c にある。
		// req: FR-484, FR-487
		{keys: "sa", id: "surround-add", inTable: true},
		// ビジュアルモードの sd と sr は、選択の両端にある囲みを対象にする（FR-484）。カーソルを含む囲みを探すノーマルモードの sd と sr
		// （操作の表）とは対象の決め方と取る文字の数が違うので、ID を分ける。
		// req: FR-484
		{keys: "sd", id: "surround-delete-edges", modes: MapVisual, desc: "選択の両端の囲みを消す"},
		{keys: "sr", id: "surround-replace-edges", args: editcmd.SurroundsByCount(), modes: MapVisual, desc: "選択の両端の囲みを {文字} の囲みに替える（sr{文字}）"},
		// > と < は、ビジュアルモードだけのオペレーターである。ノーマルモードの > と < は、モーションを待たずに
		// 行をずらす操作（操作の表の indent-line と dedent-line。FR-76、要件定義 1.1）にする。
		{keys: ">", id: "indent", modes: MapVisual, desc: "選んだ行を右へずらす（選択は残す）"},
		{keys: "<", id: "dedent", modes: MapVisual, desc: "選んだ行を左へずらす（選択は残す）"},
		// ビジュアルモードだけの別名。x は d に当たる。~、u、U は選択の大文字と小文字を変える。
		// Vim の v_s（c と同じ）は、囲みの操作の接頭辞にしたので無い。
		{keys: "x", id: "delete", inTable: true, modes: MapVisual, desc: "選択を消す"},
		{keys: "~", id: "toggle-case", modes: MapVisual, desc: "選択の大文字と小文字を入れ替える"},
		{keys: "u", id: "lowercase", modes: MapVisual, desc: "選択を小文字にする"},
		{keys: "U", id: "uppercase", modes: MapVisual, desc: "選択を大文字にする"},
		// ビジュアルモードの D、C、S、Y は、選択を行単位にしてから d、c、c、y を働かせる（Vim の v_D、v_C、v_S、v_Y）。
		// 文字単位の選択でも、選択した行の全体を対象にする。
		{keys: "D", id: "delete-lines", modes: MapVisual, desc: "選んだ行を消す"},
		{keys: "C", id: "change-lines", next: editcmd.ModeInsert, modes: MapVisual, desc: "選んだ行を消して入力する"},
		{keys: "S", id: "change-lines", next: editcmd.ModeInsert, modes: MapVisual, desc: "選んだ行を消して入力する"},
		{keys: "Y", id: "yank-lines", modes: MapVisual, desc: "選んだ行をヤンクする"},
		// ビジュアルモードの J と gJ は、選んだ行をつなぐ（Vim の v_J と v_gJ。1 行だけなら次の行とつなぐ。FR-340）。
		// ノーマルモードの J と gJ（操作の表の join-lines と join-lines-keep-spaces）と同じ規則でつなぐ。回数は使わない。
		// req: FR-340
		{keys: "J", id: "join", modes: MapVisual, desc: "選んだ行をつなげる（1 行なら次の行と）"},
		{keys: "gJ", id: "join-keep-spaces", modes: MapVisual, desc: "選んだ行を、空白を足さず消さずにつなげる（1 行なら次の行と）"},
		// ビジュアルモードの <C-a> と <C-x> は、選んだ各行の最初の数値、日付、語を増減する（Vim の v_CTRL-A。FR-480）。
		// g を付けると、行ごとに増減の量を増やして連番を作る（Vim の v_g_CTRL-A）。
		// req: FR-480
		{keys: "<C-a>", id: "increment-lines", modes: MapVisual, desc: "選んだ各行の最初の数値か日付を増やす（true と false などの語は次の語にする）"},
		{keys: "<C-x>", id: "decrement-lines", modes: MapVisual, desc: "選んだ各行の最初の数値か日付を減らす（true と false などの語は前の語にする）"},
		{keys: "g<C-a>", id: "increment-sequence", modes: MapVisual, desc: "選んだ各行の最初の数値か日付を、行ごとに量を増やしながら増やす（連番を作る）"},
		{keys: "g<C-x>", id: "decrement-sequence", modes: MapVisual, desc: "選んだ各行の最初の数値か日付を、行ごとに量を増やしながら減らす（逆順の連番を作る）"},
	}

	builtinTextObjects = []spec{
		{keys: "iw", id: "inner-word", desc: "単語"},
		{keys: "aw", id: "a-word", desc: "単語と後ろの空白"},
		{keys: "iW", id: "inner-bigword", desc: "空白区切りの単語"},
		{keys: "aW", id: "a-bigword", desc: "空白区切りの単語と後ろの空白"},
		{keys: `i"`, id: "inner-double-quote", desc: `"…" の中`},
		{keys: `a"`, id: "a-double-quote", desc: `"…" の全体`},
		{keys: "i'", id: "inner-single-quote", desc: "'…' の中"},
		{keys: "a'", id: "a-single-quote", desc: "'…' の全体"},
		// 括弧のテキストオブジェクトは、Vim と同じく閉じ括弧と B の別名を持つ。
		// ib と ab は、(…) でなく、最も近い囲みを選ぶ（下の inner-surround-auto。FR-486）。
		{keys: "i(", id: "inner-paren", desc: "(…) の中"},
		{keys: "i)", id: "inner-paren", desc: "(…) の中"},
		{keys: "a(", id: "a-paren", desc: "(…) の全体"},
		{keys: "a)", id: "a-paren", desc: "(…) の全体"},
		{keys: "i[", id: "inner-bracket", desc: "[…] の中"},
		{keys: "i]", id: "inner-bracket", desc: "[…] の中"},
		{keys: "a[", id: "a-bracket", desc: "[…] の全体"},
		{keys: "a]", id: "a-bracket", desc: "[…] の全体"},
		{keys: "i{", id: "inner-brace", desc: "{…} の中"},
		{keys: "i}", id: "inner-brace", desc: "{…} の中"},
		{keys: "iB", id: "inner-brace", desc: "{…} の中"},
		{keys: "a{", id: "a-brace", desc: "{…} の全体"},
		{keys: "a}", id: "a-brace", desc: "{…} の全体"},
		{keys: "aB", id: "a-brace", desc: "{…} の全体"},
		// 囲み（vim-sandwich の ib、ab、is、as。FR-486、基本設計 4.8）。
		// req: FR-486
		{keys: "ib", id: "inner-surround-auto", desc: "最も近い囲み（括弧、引用符、タグ）の中"},
		{keys: "ab", id: "a-surround-auto", desc: "最も近い囲み（括弧、引用符、タグ）の全体"},
		{keys: "is", id: "inner-surround", args: editcmd.Surrounds(1), desc: "{文字} の囲みの中"},
		{keys: "as", id: "a-surround", args: editcmd.Surrounds(1), desc: "{文字} の囲みの全体"},
		{keys: "ip", id: "inner-paragraph", desc: "段落"},
		{keys: "ap", id: "a-paragraph", desc: "段落と後ろの空行"},
		// カーソルの行を含む、続くコメントの行（Neovim 0.12.5 のオペレーターの後の gc。FR-169）。
		// ビジュアルモードの gc はオペレーターなので、既定のキーはオペレーターの後だけに置き、ビジュアルモードには既定のキーの無い行を置く
		// （設定の keymap の visual で割り当てられる）。
		// req: FR-169
		{keys: "gc", id: "commented-lines", modes: MapOperatorPending, desc: "続くコメントの行"},
		{keys: "", id: "commented-lines", modes: MapVisual, desc: "続くコメントの行"},
	}

	builtinActions = []spec{
		// ID は、オペレーターの g~（toggle-case）と分ける（#257 のレビューの必須 1。操作の ID は一意にする）。
		{keys: "~", id: "toggle-case-char", desc: "カーソルの文字の大文字と小文字を入れ替える"},
		{keys: "p", id: "put-after", desc: "カーソルの後に貼る"},
		{keys: "P", id: "put-before", desc: "カーソルの前に貼る"},
		{keys: "x", id: "delete-char", desc: "カーソルの文字を消す"},
		{keys: "X", id: "delete-char-before", desc: "カーソルの前の文字を消す"},
		{keys: "r", id: "replace-char", inTable: true},
		// 省略形のコマンド。D は d$、C は c$、S は cc、Y は y$ に当たり、実行の側（internal/command）が
		// オペレーターと対象の組に置き換えて実行する。オペレーターの表ではなく操作の表に置くのは、
		// 対象を待たずに 1 キーで完結するからである。ビジュアルモードの D、C、S、Y は、オペレーターの表のビジュアルモードだけの行である。
		// ノーマルモードの s（cl）は、囲みの操作（sa、sd、sr）に使うので割り当てない（要件定義 1.1）。
		// Y は、D と C にそろえて行の末尾までヤンクする（FR-146。Vim の Y は yy で、Neovim の既定は y$）。
		// yy に当たる yank-line は既定のキーを持たず、設定の keymap で Y に割り当てれば Vim の Y に戻る。
		// req: FR-146
		{keys: "D", id: "delete-to-line-end", desc: "行の末尾まで消す（d$）"},
		{keys: "C", id: "change-to-line-end", next: editcmd.ModeInsert, desc: "行の末尾まで消して入力する（c$）"},
		{keys: "S", id: "substitute-line", next: editcmd.ModeInsert, desc: "行を消して入力する（cc）"},
		{keys: "Y", id: "yank-to-line-end", desc: "行の末尾までヤンクする（y$）"},
		{keys: "", id: "yank-line", desc: "行をヤンクする（yy）"},
		// ノーマルモードの > と < は、Vim の >> と << と同じく、回数の行数だけ行をずらす（FR-76）。次のキーを待たないので、
		// >> と打つと 2 回ずれる（#177 のコメントの決定）。
		{keys: ">", id: "indent-line", desc: "行を右へずらす（>>。回数は行数）"},
		{keys: "<", id: "dedent-line", desc: "行を左へずらす（<<。回数は行数）"},
		// 囲みを消す（sd{文字}）と替える（sr{前の文字}{後の文字}）。vim-sandwich の sd と sr に当たる（FR-74、FR-75、基本設計 4.8）。
		// sdb と srb は、囲みの文字を指定せずに、最も近い囲みを対象にする（FR-485）。sd と sr の後の b も同じ意味にしてある
		// （internal/command の surroundReady）ので、sd の後に時間を置いて b を打っても、設定で sd を別のキーに割り当てても、同じになる。
		{keys: "sd", id: "surround-delete", args: editcmd.Surrounds(1), desc: "{文字} の囲みを消す（sd{文字}）"},
		{keys: "sr", id: "surround-replace", args: editcmd.Surrounds(2), desc: "囲みを替える（sr{前の文字}{後の文字}）"},
		// req: FR-485
		{keys: "sdb", id: "surround-delete-auto", desc: "最も近い囲みを消す"},
		{keys: "srb", id: "surround-replace-auto", args: editcmd.Surrounds(1), desc: "最も近い囲みを {文字} の囲みに替える（srb{文字}）"},
		// gcc は、Neovim 0.12.5 と同じく gc の後の行単位の対象（回数は行数）に当たる省略形にする（FR-169）。
		// gc（オペレーター）と gcc の両方があるので、gc の後は次のキーを待つ（Parser の説明。Neovim の gc と gcc の割り当てと同じ）。
		// <C-_> と <C-/> は、オーナーの nvim の割り当て（ノーマルモードでは gcc）に合わせた。
		// req: FR-169
		{keys: "gcc", id: "comment-line", modes: MapNormal, desc: "行のコメントを切り替える（gcc。回数は行数）"},
		{keys: "<C-_>", id: "comment-line", modes: MapNormal, desc: "行のコメントを切り替える（gcc。回数は行数）"},
		{keys: "<C-/>", id: "comment-line", modes: MapNormal, desc: "行のコメントを切り替える（gcc。回数は行数）"},
		{keys: "J", id: "join-lines", desc: "行をつなげる"},
		// gJ は、J と違い、空白を足さず、次の行の先頭の空白も消さずにつなぐ（Vim の gJ。FR-340）。
		// req: FR-340
		{keys: "gJ", id: "join-lines-keep-spaces", modes: MapNormal, desc: "空白を足さず消さずに行をつなげる（gJ）"},
		// カーソルの下か、行の右側で最も近い数値、日付、語を増減する（Vim の CTRL-A と CTRL-X。FR-477〜FR-479）。
		// ID は、ビジュアルモードの increment-lines、設定の項目の increment と分ける。
		// req: FR-477
		{keys: "<C-a>", id: "increment-at-cursor", modes: MapNormal, desc: "カーソルか右側の数値か日付を増やす（true と false などの語は次の語にする）"},
		{keys: "<C-x>", id: "decrement-at-cursor", modes: MapNormal, desc: "カーソルか右側の数値か日付を減らす（true と false などの語は前の語にする）"},
		{keys: "o", id: "open-below", next: editcmd.ModeInsert, desc: "下に行を足して入力する"},
		{keys: "O", id: "open-above", next: editcmd.ModeInsert, desc: "上に行を足して入力する"},
		{keys: "i", id: "insert", next: editcmd.ModeInsert, desc: "カーソルの前から入力する"},
		{keys: "a", id: "append", next: editcmd.ModeInsert, desc: "カーソルの後から入力する"},
		// I と A は、ビジュアルモードでは選んだ行ごとに同じ位置から同時に入力する（FR-141）。文字単位と行単位で同じである。
		{keys: "I", id: "insert-line-start", next: editcmd.ModeInsert, modes: MapNormal | MapVisual, desc: "行の最初の空白でない文字の前から入力する（ビジュアルモードでは選んだ行ごと）"},
		{keys: "A", id: "append-line-end", next: editcmd.ModeInsert, modes: MapNormal | MapVisual, desc: "行の末尾から入力する（ビジュアルモードでは選んだ行ごと）"},
		// U は、u の向きを逆にしたリドゥである（FR-145）。Vim の U（最後に変えた 1 行をまとめて戻す）は本体に無い。
		// ビジュアルモードの U（選択を大文字にする）は、オペレーターの表のビジュアルモードだけの行で、変えない。
		// req: FR-145
		{keys: "u", id: "undo", desc: "アンドゥ"},
		{keys: "U", id: "redo", desc: "リドゥ"},
		{keys: "<C-r>", id: "redo", desc: "リドゥ"},
		// Ex コマンド（:w など）の一覧と解釈はコマンドラインの担当で、ここでは切り替えだけを持つ。
		// ビジュアルモードの : は、選択した行の範囲（'<,'>）を入力した状態で始める。
		{keys: ":", id: "command-line", next: editcmd.ModeCommandLine, modes: MapNormal | MapVisual, desc: "コマンドラインに入る"},
		// ビジュアルモードへの出入り。ビジュアルモードの中では、同じ種類なら抜け、違う種類なら切り替える。
		{keys: "v", id: "visual", modes: MapNormal | MapVisual, desc: "文字単位のビジュアルモード"},
		{keys: "V", id: "visual-line", modes: MapNormal | MapVisual, desc: "行単位のビジュアルモード"},
		// ビジュアルモードの o は、カーソルを選択の反対の端へ移す。
		{keys: "o", id: "visual-swap", modes: MapVisual, desc: "選択の反対の端へ移る"},
		// 最後に抜けたビジュアルモードの選択を選び直す（Vim の gv。FR-341）。ビジュアルモードの中では、今の選択と入れ替える（v_gv）。
		// req: FR-341
		{keys: "gv", id: "visual-reselect", modes: MapNormal | MapVisual, desc: "直前のビジュアルモードの選択を選び直す（ビジュアルモードでは今の選択と入れ替える）"},
		// バッファの全体を文字単位のビジュアルモードで選ぶ。カーソルも画面も動かさない（FR-130。#263）。
		// 既定のキーは、ノーマルモードとビジュアルモードの <Leader>a である（オーナーの決め。#364）。
		// <Leader> は、LSP と DAP の既定のキー（providerKeys）と同じく、キーマップを作る時点の leader にする（tableKeymap）。
		// req: FR-130
		{keys: "<Leader>a", id: "select-all", modes: MapNormal | MapVisual, desc: "カーソルを動かさずにバッファの全体を選ぶ"},
		// スクロールの操作（FR-173）。画面の表示領域を動かすので、モーションではなく操作にする。
		// Vim と同じく、オペレーターの後では使えない（d<PageDown>、d<C-d>、dzt は誤りになる）。
		// <PageDown> と <C-f>、<PageUp> と <C-b> は、Vim 9.1 と Neovim 0.12.5 と同じく同じ操作である（Neovim の nv_page。#337）。
		// req: FR-173
		{keys: "<PageDown>", id: "page-down", inTable: true},
		{keys: "<C-f>", id: "page-down", inTable: true},
		{keys: "<PageUp>", id: "page-up", modes: MapNormal | MapVisual, desc: "1 画面上へスクロールする"},
		{keys: "<C-b>", id: "page-up", modes: MapNormal | MapVisual, desc: "1 画面上へスクロールする"},
		{keys: "<C-d>", id: "half-page-down", modes: MapNormal | MapVisual, desc: "半画面（回数があれば回数の行）下へスクロールし、カーソルも同じ行数動かす"},
		{keys: "<C-u>", id: "half-page-up", modes: MapNormal | MapVisual, desc: "半画面（回数があれば回数の行）上へスクロールし、カーソルも同じ行数動かす"},
		{keys: "<C-e>", id: "scroll-line-down", modes: MapNormal | MapVisual, desc: "表示領域を 1 行（回数の行）下へスクロールする"},
		{keys: "<C-y>", id: "scroll-line-up", modes: MapNormal | MapVisual, desc: "表示領域を 1 行（回数の行）上へスクロールする"},
		{keys: "zt", id: "scroll-cursor-top", modes: MapNormal | MapVisual, desc: "カーソルの行（回数があればその行）を画面の上の端に置く"},
		{keys: "z<CR>", id: "scroll-cursor-top-first-nonblank", modes: MapNormal | MapVisual, desc: "zt の後に、行の最初の空白でない文字へ移る"},
		{keys: "zz", id: "scroll-cursor-center", modes: MapNormal | MapVisual, desc: "カーソルの行（回数があればその行）を画面の中ほどに置く"},
		{keys: "z.", id: "scroll-cursor-center-first-nonblank", modes: MapNormal | MapVisual, desc: "zz の後に、行の最初の空白でない文字へ移る"},
		{keys: "zb", id: "scroll-cursor-bottom", modes: MapNormal | MapVisual, desc: "カーソルの行（回数があればその行）を画面の下の端に置く"},
		{keys: "z-", id: "scroll-cursor-bottom-first-nonblank", modes: MapNormal | MapVisual, desc: "zb の後に、行の最初の空白でない文字へ移る"},
		// 折りたたみの開閉（FR-467。基本設計 6.7 の「折りたたみ」）。範囲は拡張機能が fold/set で渡す。キーと動きは Vim と同じである。
		// req: FR-467
		{keys: "za", id: "fold-toggle", modes: MapNormal | MapVisual, desc: "折りたたみを開閉する（閉じていれば zo、開いていれば zc）"},
		{keys: "zc", id: "fold-close", modes: MapNormal | MapVisual, desc: "折りたたみを 1 段（回数の段）閉じる"},
		{keys: "zo", id: "fold-open", modes: MapNormal | MapVisual, desc: "折りたたみを 1 段（回数の段）開く"},
		{keys: "zC", id: "fold-close-recursive", modes: MapNormal | MapVisual, desc: "カーソルの行を含む折りたたみをすべて閉じる"},
		{keys: "zO", id: "fold-open-recursive", modes: MapNormal | MapVisual, desc: "カーソルの行の折りたたみを、中のものも含めてすべて開く"},
		{keys: "zM", id: "fold-close-all", modes: MapNormal | MapVisual, desc: "バッファの折りたたみをすべて閉じる"},
		{keys: "zR", id: "fold-open-all", modes: MapNormal | MapVisual, desc: "バッファの折りたたみをすべて開く"},
		// カーソルの近くのポップアップ（ホバーなど）へフォーカスを入れ、入っていれば元のタブへ戻す（FR-68。基本設計 1.4。キーは仮）。
		// Vim で次のウィンドウへ移るキーである。
		{keys: "<C-w>w", id: "popup-focus", modes: MapNormal, desc: "ポップアップへフォーカスを入れる、元のタブへ戻る"},
		// ジャンプリスト（Vim の CTRL-O と CTRL-I）と、裏のバッファへの切り替え（CTRL-^）。
		// 端末は CTRL-I を Tab と同じ 0x09 で送り、internal/term は <Tab> に読む。<Tab> はタブの移動に使うので（FR-98）、
		// 既定では端末から CTRL-I でジャンプリストを進められない（要件定義 1.1）。
		// <C-i> は、CTRL-I を区別して送る端末（CSI u）と、設定の keymap で別のキーを <C-i> に展開したときのための登録である。
		{keys: "<C-o>", id: "jump-older", modes: MapNormal, desc: "ジャンプリストを戻る"},
		{keys: "<C-i>", id: "jump-newer", modes: MapNormal, desc: "ジャンプリストを進む"},
		{keys: "<C-^>", id: "alternate-buffer", modes: MapNormal, desc: "裏のタブへ移る"},
		// client の中の次と前のタブへ移る（FR-98。基本設計 4.4 の「client ごとのタブとバッファ」）。
		{keys: "<Tab>", id: "tab-next", modes: MapNormal, desc: "次のタブへ移る"},
		{keys: "<S-Tab>", id: "tab-prev", modes: MapNormal, desc: "前のタブへ移る"},
		// シェルの背面へ移す（FR-453）。インサートモードでは Vim と同じく文字の入力なので置かない。
		{keys: "<C-z>", id: "suspend", inTable: true},
		// 貼り付けの直後に、貼ったテキストを履歴の古いほう（<C-p>）、新しいほう（<C-n>）の項目に置き換える（FR-55。キーは仮。基本設計 4.5）。
		// Vim のノーマルモードの CTRL-P と CTRL-N は k と j と同じ移動で、ここでは移動に割り当てていない。
		{keys: "<C-p>", id: "put-older", modes: MapNormal, desc: "貼った直後に、履歴の古い項目に貼り直す"},
		{keys: "<C-n>", id: "put-newer", modes: MapNormal, desc: "貼った直後に、履歴の新しい項目に貼り直す"},
		// 見比べ（基本設計 6.8。FR-101）。Vim と同じキーで、次と前の差分へ移る。
		// do と dp は、Vim と同じく d のオペレーターの後の o と p として Parser が読む（Parser.match）ので、表には置かない。
		{keys: "]c", id: "diff-next", modes: MapNormal, desc: "見比べで、次の差分へ"},
		{keys: "[c", id: "diff-prev", modes: MapNormal, desc: "見比べで、前の差分へ"},
		// 既定のキーは、mrreview.nvim の未変更行の開閉と同じである（#1056）。
		{keys: "<Leader>z", id: "diff-fold-unchanged", modes: MapNormal, desc: "見比べで、変更の無い行をまとめて閉じる、開く"},
		// * と # は、カーソルの単語を検索のパターンと向きにするだけで、カーソルを動かさない（FR-139）。次の一致へは n で移る。
		// 移らないのでモーションでなく操作にし、オペレーターの後には使えない（d* は誤りになる）。ID はモーションだったときのまま変えない。
		{keys: "*", id: "search-word-forward", modes: MapNormal | MapVisual, desc: "カーソルの単語を前方への検索のパターンにする（移らない）"},
		{keys: "#", id: "search-word-backward", modes: MapNormal | MapVisual, desc: "カーソルの単語を後方への検索のパターンにする（移らない）"},
		// マウスの出来事（FR-181〜FR-184）。設定の mouse.enabled が真の間だけ端末から届く。Neovim 0.12.5 の mouse=a の既定の働きに合わせ、
		// ノーマルモード、ビジュアルモード、インサートモードに同じ操作の ID で置く（インサートモードの操作の ID の insert. は付けない。
		// どのモードでも「マウスの位置へ移る」などの同じ操作で、モードごとの違いは実装の側が持つ。internal/command の mouse.go）。
		// オペレーターの後には置かない（d<LeftMouse> は誤りになる）。<4-LeftMouse> は、矩形のビジュアルモードが無いので 1 回目と同じにした。
		// 中と右のボタンの出来事（<MiddleMouse>、<RightMouse> など）と、修飾キーの付いた出来事は、既定では割り当てない。
		// 右端のスクロールバーのつまみのドラッグと印のクリック（FR-210、FR-211）は、別の ID にせず、mouse.click、mouse.drag、mouse.release が
		// 位置で分ける（Neovim の <LeftMouse> が、押した位置で窓、ステータス行、タブの行の働きを分けるのと同じ）。
		// req: FR-181, FR-182, FR-183, FR-184
		{keys: "<LeftMouse>", id: "mouse.click", modes: MapNormal | MapVisual | MapInsert, desc: "マウスの位置へ移る（タブの行ならそのタブへ、スクロールバーの印ならその行へ移り、つまみならドラッグを始める）"},
		{keys: "<4-LeftMouse>", id: "mouse.click", modes: MapNormal | MapVisual | MapInsert, desc: "マウスの位置へ移る（タブの行ならそのタブへ、スクロールバーの印ならその行へ移り、つまみならドラッグを始める）"},
		{keys: "<LeftDrag>", id: "mouse.drag", modes: MapNormal | MapVisual | MapInsert, desc: "ボタンを押した位置からマウスの位置までを選ぶ（スクロールバーのつまみなら表示領域を動かす）"},
		{keys: "<LeftRelease>", id: "mouse.release", modes: MapNormal | MapVisual | MapInsert, desc: "ドラッグを終える（つまみの上の印を動かさずに離したら、その行へ移る）"},
		{keys: "<2-LeftMouse>", id: "mouse.select-word", modes: MapNormal | MapVisual | MapInsert, desc: "マウスの位置の単語を選ぶ"},
		{keys: "<3-LeftMouse>", id: "mouse.select-line", modes: MapNormal | MapVisual | MapInsert, desc: "マウスの位置の行を選ぶ"},
		{keys: "<ScrollWheelDown>", id: "mouse.scroll-down", modes: MapNormal | MapVisual | MapInsert, desc: "表示領域を mouse.scrollLines の行だけ下へ送る"},
		{keys: "<ScrollWheelUp>", id: "mouse.scroll-up", modes: MapNormal | MapVisual | MapInsert, desc: "表示領域を mouse.scrollLines の行だけ上へ送る"},
		{keys: "<ScrollWheelRight>", id: "mouse.scroll-right", modes: MapNormal | MapVisual | MapInsert, desc: "行を折り返さないとき、表示領域を mouse.scrollColumns の列だけ右へ送る（折り返すときは、拡張機能が指定した折り返さない塊の行の上でその塊を送る）"},
		{keys: "<ScrollWheelLeft>", id: "mouse.scroll-left", modes: MapNormal | MapVisual | MapInsert, desc: "行を折り返さないとき、表示領域を mouse.scrollColumns の列だけ左へ送る（折り返すときは、拡張機能が指定した折り返さない塊の行の上でその塊を送る）"},
	}

	// builtinInsert は、インサートモードのカーソルの移動と削除の操作である（FR-127）。internal/command の State.runInsert が実装を引く。
	// ID には接頭辞 insert. を付け、ノーマルモードのモーションの ID と分ける（$ と <End> は止まる位置が違うため。#257 の決定）。
	// keys が空の行は、既定のキーを持たない操作で、設定の keymap で割り当てたときだけ使える。
	// 文字の入力、<CR>、<Tab>、<Esc> は、1 文字の入力の速さに触れないために表を通さない（要件定義 8.1。checkInsertKeys）。
	// 前の単語と行の先頭までを消す 2 つの操作（insert.delete-prev-word、insert.delete-to-line-start）は #260 で足した（FR-128）。
	//
	// req: FR-127, FR-128
	builtinInsert = []spec{
		{keys: "<Left>", id: "insert.left", modes: MapInsert, desc: "左へ"},
		{keys: "<Right>", id: "insert.right", modes: MapInsert, desc: "右へ"},
		{keys: "<Up>", id: "insert.up", modes: MapInsert, desc: "上の行へ"},
		{keys: "<Down>", id: "insert.down", modes: MapInsert, desc: "下の行へ"},
		{keys: "<Home>", id: "insert.line-start", modes: MapInsert, desc: "行の先頭へ"},
		{keys: "<End>", id: "insert.line-end", modes: MapInsert, desc: "行末の位置へ"},
		{keys: "<PageUp>", id: "insert.page-up", modes: MapInsert, desc: "1 画面上へスクロールする"},
		{keys: "<PageDown>", id: "insert.page-down", modes: MapInsert, desc: "1 画面下へスクロールする"},
		{keys: "<BS>", id: "insert.delete-prev-char", modes: MapInsert, desc: "前の文字を消す"},
		{keys: "<Del>", id: "insert.delete-char", inTable: true},
		{keys: "", id: "insert.delete-to-line-end", inTable: true},
		{keys: "", id: "insert.delete-prev-word", modes: MapInsert, desc: "前の単語を消す（行の先頭では前の行とつなげる）"},
		{keys: "", id: "insert.delete-to-line-start", modes: MapInsert, desc: "カーソルから行の先頭まで消す"},
	}
)

// parserKeys は、表を引く前に読むキー（回数、レジスター、マクロ、ドットリピート、<Esc>）の、キーの一覧（FR-90）に出す説明である。
// これらは Keymap に登録しないので（Keymap.Bind の doc）、一覧を作る側が Bindings の後に足す。
var parserKeys = []KeyHelp{
	{Keys: "{回数}", Modes: MapNormal | MapVisual | MapOperatorPending, Description: "1〜9 で始まる数字。続く操作を繰り返す回数"},
	{Keys: `"{レジスター}`, Modes: MapNormal | MapVisual, Description: "続く操作で使うレジスターを選ぶ"},
	{Keys: "q{レジスター}", Modes: MapNormal, Description: "マクロの記録を始める（記録中の q で終える）"},
	{Keys: "@{レジスター}", Modes: MapNormal, Description: "マクロを再生する（@@ は直前のマクロ）"},
	{Keys: ".", Modes: MapNormal, Description: "直前の変更を繰り返す"},
	// do と dp は、d のオペレーターの後の o と p として Parser が読む（Parser.match）。
	{Keys: "do", Modes: MapNormal, Description: "見比べで、カーソルの差分を相手の内容で置き換える"},
	{Keys: "dp", Modes: MapNormal, Description: "見比べで、相手の差分をカーソルの差分の内容で置き換える"},
	// <Esc> は、command.State がモードごとに読む。
	{Keys: "<Esc>", Modes: MapVisual | MapInsert, Description: "ノーマルモードに戻る"},
}

// KeyHelp は、Keymap に登録しないキーの、キーの一覧（FR-90）に出す説明である。
type KeyHelp struct {
	// Keys は、キーの表記である。{回数} のような引数の名前を含む。
	Keys string
	// Modes は、キーが効くモードである。
	Modes MapMode
	// Description は、説明文である。
	Description string
}

// ParserKeys は、表を引く前に読むキー（回数、レジスター、マクロ、ドットリピート、<Esc>）の説明を返す。
func ParserKeys() []KeyHelp {
	return append([]KeyHelp(nil), parserKeys...)
}

// ProviderExtension は、提供者へ振り分ける本体の操作（基本設計 5.5。FR-94）の Binding.Ref.Extension に入れる値である（editcmd.ProviderExtension）。
//
// LSP と DAP の操作は、どの拡張機能が引き受けるかを、呼ばれた時点のバッファのファイルの種類で決める（exthost.Host.Provider）。
// そのためキーマップには拡張機能の ID を書けず、この値を入れておき、問い合わせる側（internal/editor）が提供者に置き換える。
// 実行の側（internal/command）からは拡張機能の操作に見えるので、問い合わせ（command.Extensions）を通る。
// ただしドットリピートは、対象を取らない操作（K、<leader>db など）を記録しない（command の repeatable。FR-06）。
const ProviderExtension = editcmd.ProviderExtension

// 提供者へ振り分ける操作の ID のうち、ext.Operation の名前でないもの。
const (
	// ProviderPeekPrefix は、移動の操作の「ポップアップで見る」を表す ID の接頭辞である（peek.definition）。
	// 後ろは ext.OpDefinition などの操作の名前で、提供者へは Args の peek を true にして問い合わせる。
	ProviderPeekPrefix = "peek."
	// 診断の一覧と移動は、本体が受け取った診断から作り、提供者へ問い合わせない（基本設計 5.5）。
	ProviderDiagnosticList    = "diagnostic.list"
	ProviderDiagnosticListAll = "diagnostic.listAll"
	ProviderDiagnosticNext    = "diagnostic.next"
	ProviderDiagnosticPrev    = "diagnostic.prev"
	// KeyListPrefix は、キーの一覧（FR-90）を出す操作の ID の接頭辞である。
	// 後ろは「操作の分類（KeyGroupLSP などか空）:一覧を絞る接頭辞のキーの列（editcmd.KeysString の表記）」である（ParseKeyListID）。
	// <leader>l? なら "keys.lsp:<Space>l"、g? なら "keys.:g" になる。提供者へは問い合わせず、internal/editor が一覧を出す。
	// ProviderExtension の操作にするのは、ドットリピートに記録せず（command の repeatable）、
	// 編集を禁止したバッファでも断らない（command の changesText）扱いを、テキストを変えない LSP の操作と揃えるためである。
	KeyListPrefix = "keys."
)

// providerSpec は、提供者へ振り分ける操作の既定のキーの表の 1 行である。
type providerSpec struct {
	keys string // editcmd.ParseKeysLeader の表記。<Leader> を含んでよい
	id   string // ext.Operation の名前か、上の定数
	kind BindingKind
	// modes は、有効なモードである。0 なら種類ごとの既定（defaultModes）である。
	modes MapMode
	// desc は、キーの一覧（FR-90）に出す説明文である。
	desc string
	// line は、オペレーターを重ねて行を対象にするキー（gqq）の説明文である（Binding.LineDescription）。
	line string
	// cmdline が空でなければ、キーは提供者をすぐに呼ばずに、コマンドラインに cmdline を入れて止まる
	// （editcmd.CommandLineExtension の操作。#659）。末尾の editcmd.CommandLineIdentifier は、カーソルの位置の識別子になる。
	// 設定の keymap で id を割り当てたキーも、既定のキーと同じ動作になる（UserBinding）。
	cmdline string
}

// providerKeys は、LSP と DAP の操作の既定のキーである（要件定義 4.11 の 2 つの表。FR-95、FR-96）。
// K、gq、<C-]> は Vim の標準の操作と重なるが、nvim が LSP の有効なバッファで同じキーを LSP の操作にしているのに合わせる（基本設計 6.3）。
// <leader>l? と <leader>d?（キーの一覧。FR-90）は keyListKeys にある。補完は、まだ割り当てない。
// 名前の変更の <leader>ln は、新しい名前を受け取るために、提供者を呼ばずに、コマンドラインに :rename と現在の名前を入れて止まる
// （cmdline。#659、#726）。
//
// req: FR-95, FR-96
var providerKeys = []providerSpec{
	{keys: "<Leader>lh", id: "hover", kind: BindAction, desc: "ホバー（LSP）"},
	{keys: "K", id: "hover", kind: BindAction, desc: "ホバー（LSP）"},
	{keys: "<Leader>ld", id: ProviderPeekPrefix + "definition", kind: BindAction, desc: "定義をポップアップで見る（LSP）"},
	{keys: "<Leader>lD", id: "definition", kind: BindAction, desc: "定義へ移る（LSP）"},
	{keys: "<C-]>", id: "definition", kind: BindAction, desc: "定義へ移る（LSP）"},
	{keys: "<Leader>li", id: ProviderPeekPrefix + "implementation", kind: BindAction, desc: "実装をポップアップで見る（LSP）"},
	{keys: "<Leader>lI", id: "implementation", kind: BindAction, desc: "実装へ移る（LSP）"},
	{keys: "<Leader>lt", id: ProviderPeekPrefix + "typeDefinition", kind: BindAction, desc: "型の定義をポップアップで見る（LSP）"},
	{keys: "<Leader>lT", id: "typeDefinition", kind: BindAction, desc: "型の定義へ移る（LSP）"},
	{keys: "<Leader>lr", id: "references", kind: BindAction, desc: "参照の一覧（LSP）"},
	{keys: "<Leader>ln", id: "rename", kind: BindAction, desc: "名前を変える（LSP）", cmdline: "rename " + editcmd.CommandLineIdentifier},
	{keys: "<Leader>la", id: "codeAction", kind: BindAction, desc: "コードアクション（LSP）"},
	{keys: "<Leader>ls", id: "documentSymbols", kind: BindAction, desc: "ファイルのシンボルの一覧（LSP）"},
	{keys: "<Leader>lS", id: "workspaceSymbols", kind: BindAction, desc: "ワークスペースのシンボルの一覧（LSP）"},
	{keys: "<Leader>le", id: ProviderDiagnosticList, kind: BindAction, desc: "ファイルの診断の一覧"},
	{keys: "<Leader>lE", id: ProviderDiagnosticListAll, kind: BindAction, desc: "ワークスペースの診断の一覧"},
	{keys: "<Leader>lj", id: ProviderDiagnosticNext, kind: BindAction, desc: "次の診断へ移る"},
	{keys: "<Leader>lk", id: ProviderDiagnosticPrev, kind: BindAction, desc: "前の診断へ移る"},
	// gq はオペレーターで、範囲を format の引数にする（基本設計 5.5）。ビジュアルモードでは選択を範囲にする。
	{keys: "gq", id: "format", kind: BindOperator, desc: "整形する（LSP）", line: "行を整形する（LSP）"},

	{keys: "<Leader>dc", id: "debug.continue", kind: BindAction, desc: "デバッグを始める、続行する（DAP）"},
	{keys: "<Leader>dp", id: "debug.pause", kind: BindAction, desc: "一時停止する（DAP）"},
	{keys: "<Leader>dt", id: "debug.terminate", kind: BindAction, desc: "デバッグを終える（DAP）"},
	{keys: "<Leader>dr", id: "debug.restart", kind: BindAction, desc: "デバッグをやり直す（DAP）"},
	{keys: "<Leader>db", id: "breakpoint.toggle", kind: BindAction, desc: "ブレークポイントを切り替える（DAP）"},
	{keys: "<Leader>dB", id: "breakpoint.conditional", kind: BindAction, desc: "条件付きのブレークポイントを置く（DAP）"},
	{keys: "<Leader>dX", id: "breakpoint.clear", kind: BindAction, desc: "ブレークポイントをすべて消す（DAP）"},
	{keys: "<Leader>dn", id: "debug.stepOver", kind: BindAction, desc: "ステップオーバー（DAP）"},
	{keys: "<Leader>di", id: "debug.stepIn", kind: BindAction, desc: "ステップイン（DAP）"},
	{keys: "<Leader>do", id: "debug.stepOut", kind: BindAction, desc: "ステップアウト（DAP）"},
	{keys: "<Leader>dl", id: "debug.runLast", kind: BindAction, desc: "前回の設定で実行する（DAP）"},
	{keys: "<Leader>du", id: "debug.toggleUI", kind: BindAction, desc: "DAP のペインを切り替える（DAP）"},
	// 式の評価とウォッチ式への追加は、ノーマルモードではカーソルの位置の式を、ビジュアルモードでは選んだ範囲を式にする（FR-481〜FR-483）。
	// 選んだ範囲を渡すため、ビジュアルモードでは同じ ID をオペレーターとして登録する。ノーマルモードのオペレーター（モーションを待つ）にはしない。
	{keys: "<Leader>dh", id: "debug.evaluate", kind: BindAction, desc: "カーソルの位置の式の値を見る（DAP）"},
	{keys: "<Leader>dh", id: "debug.evaluate", kind: BindOperator, modes: MapVisual, desc: "選んだ式の値を見る（DAP）"},
	{keys: "<Leader>dw", id: "debug.watch", kind: BindAction, desc: "カーソルの位置の式をウォッチ式に足す（DAP）"},
	{keys: "<Leader>dw", id: "debug.watch", kind: BindOperator, modes: MapVisual, desc: "選んだ式をウォッチ式に足す（DAP）"},
}

// 操作の分類（ProviderGroup）。<leader>l? と <leader>d? の一覧は、接頭辞に加えてこの分類の操作のキーを出す
// （K、gq、<C-]> のような <leader>l で始まらない LSP のキーを含めるため。#227 のオーケストレータの決定）。
const (
	KeyGroupLSP = "lsp"
	KeyGroupDAP = "dap"
)

// keyListKeys は、キーの一覧（FR-90）を出す既定のキーである（要件定義 4.11 の表の <leader>l? と <leader>d?）。
// keys の最後の ? の手前が一覧を絞る接頭辞で、group はその一覧に含める操作の分類である。
// 他の接頭辞の ? は、internal/editor が登録の接頭辞から作る（基本設計 7.2）。
var keyListKeys = []struct {
	keys, group, desc string
}{
	{keys: "<Leader>l?", group: KeyGroupLSP, desc: "LSP のキーの一覧"},
	{keys: "<Leader>d?", group: KeyGroupDAP, desc: "DAP のキーの一覧"},
}

// PreviewPrefix は、ポップアップとペインの項目のプレビュー（FR-149）をスクロールする操作の ID の接頭辞である（FR-159）。
// 後ろは向きと単位（page-down、page-up、down、up）である。提供者へは問い合わせず、internal/editor が、
// プレビューを出している一覧、木、ファインダーの中で、フォーカスを一覧（ファインダーの入力の行）に置いたままスクロールする。
// プレビューを出していないところ（編集のバッファ、プレビューの無いポップアップ）では何もしない。
// ProviderExtension の操作にするのは、キーの一覧（KeyListPrefix）と同じく、ドットリピートに記録せず、
// 編集を禁止したバッファ（ファイラの木、プレビュー）でも断らない扱いにするためである。
const PreviewPrefix = "preview."

// previewKeys は、プレビューをスクロールする操作の既定のキーである（FR-159）。
// キーは fzf-lua の既定（keymap.builtin の <S-down>、<S-up>、<M-S-down>、<M-S-up>）に合わせた（#308 の決まったこと）。
// ファインダーは入力の行がインサートモードで、ファイラの木はノーマルモードなので、どちらのモードにも割り当てる。
// Vim の <S-Down> と <S-Up>（1 画面のスクロール）は、本体では今まで割り当てていなかった。
//
// req: FR-159
var previewKeys = []providerSpec{
	{keys: "<S-Down>", id: PreviewPrefix + "page-down", kind: BindAction, modes: MapNormal | MapInsert, desc: "プレビューを 1 画面下へスクロールする"},
	{keys: "<S-Up>", id: PreviewPrefix + "page-up", kind: BindAction, modes: MapNormal | MapInsert, desc: "プレビューを 1 画面上へスクロールする"},
	{keys: "<A-S-Down>", id: PreviewPrefix + "down", kind: BindAction, modes: MapNormal | MapInsert, desc: "プレビューを 1 行下へスクロールする"},
	{keys: "<A-S-Up>", id: PreviewPrefix + "up", kind: BindAction, modes: MapNormal | MapInsert, desc: "プレビューを 1 行上へスクロールする"},
}

// ViewChildPrefix は、切り替えの部品（FR-269）の子を切り替える操作の ID の接頭辞である。後ろは next、prev、first、last である。
// 提供者へは問い合わせず、internal/editor が、キーを受けているバッファが切り替えの部品の子に属するときだけ切り替える。
// ほかのバッファ（編集のバッファ、ほかの部品）では何もせず、誤りも出さない。PreviewPrefix と同じく ProviderExtension の操作にして、
// ドットリピートに記録せず、編集を禁止したバッファ（一覧、木、出力）でも断らない扱いにする。
const ViewChildPrefix = "view.child-"

// viewChildKeys は、切り替えの部品の子を切り替える操作の既定のキーである（FR-269）。
// キーは nvim-dap-view（コミット b4486a6e83c45db4712849c09a76ef95b41a2133）の lua/dap-view/config.lua の keymaps.base の既定
// （next_view が ]v、prev_view が [v、jump_to_first が [V、jump_to_last が ]V）に合わせた（基本設計 1.4）。インサートモードには割り当てない。
//
// req: FR-269
var viewChildKeys = []providerSpec{
	{keys: "]v", id: ViewChildPrefix + "next", kind: BindAction, modes: MapNormal, desc: "切り替えの部品の次の子へ切り替える"},
	{keys: "[v", id: ViewChildPrefix + "prev", kind: BindAction, modes: MapNormal, desc: "切り替えの部品の前の子へ切り替える"},
	{keys: "[V", id: ViewChildPrefix + "first", kind: BindAction, modes: MapNormal, desc: "切り替えの部品の最初の子へ切り替える"},
	{keys: "]V", id: ViewChildPrefix + "last", kind: BindAction, modes: MapNormal, desc: "切り替えの部品の最後の子へ切り替える"},
}

// KeyListBinding は、接頭辞 prefix で始まるキーと、分類 group（空なら無し）の操作のキーの一覧（FR-90）を出す、
// prefix の後に ? を続けたキーの登録を返す。Ref.ID は KeyListPrefix で始まり（ParseKeyListID）、Ref.Extension は ProviderExtension である。
func KeyListBinding(prefix []editcmd.Key, group, desc string) Binding {
	keys := append(append([]editcmd.Key(nil), prefix...), editcmd.Rune('?'))
	return Binding{
		Kind: BindAction, Modes: MapNormal, Keys: keys, Description: desc,
		Ref: editcmd.Ref{ID: KeyListPrefix + group + ":" + editcmd.KeysString(prefix), Extension: ProviderExtension},
	}
}

// ParseKeyListID は、キーの一覧の操作の ID（KeyListBinding）から、分類と接頭辞を取り出す。キーの一覧の ID でなければ ok は false である。
func ParseKeyListID(id string) (group string, prefix []editcmd.Key, ok bool) {
	rest, ok := strings.CutPrefix(id, KeyListPrefix)
	if !ok {
		return "", nil, false
	}
	group, keys, ok := strings.Cut(rest, ":")
	if !ok {
		return "", nil, false
	}
	prefix, err := editcmd.ParseKeys(keys)
	if err != nil {
		return "", nil, false
	}
	return group, prefix, true
}

// ProviderGroup は、提供者へ振り分ける操作の ID の分類（KeyGroupLSP か KeyGroupDAP）を返す。
// debug. と breakpoint. で始まる操作は DAP、それ以外の providerKeys の操作（診断を含む）は LSP である（要件定義 4.11 の 2 つの表）。
// キーの一覧の操作はその一覧の分類を返す。どれでもなければ空を返す。
func ProviderGroup(id string) string {
	if g, _, ok := ParseKeyListID(id); ok {
		return g
	}
	if strings.HasPrefix(id, "debug.") || strings.HasPrefix(id, "breakpoint.") {
		return KeyGroupDAP
	}
	for _, s := range providerKeys {
		if s.id == id {
			return KeyGroupLSP
		}
	}
	return ""
}

// ProviderOperations は、既定のキーの表（providerKeys）にある、提供者へ振り分ける操作の ID の一覧を、表の順に重なりなく返す。
// ProviderPeekPrefix の付いたものと診断のものを含む。キーの一覧（keyListKeys）は含まない。
// キーが提供者をすぐに呼ばずにコマンドラインに入る行（cmdline。<leader>ln の rename）の ID も含む。その操作は、既定のキーからも、
// 設定の keymap で割り当てたキーからも直に呼ばれず、コマンドライン（:rename 新しい名前）から呼ばれる。
func ProviderOperations() []string {
	var ids []string
	seen := map[string]bool{}
	for _, s := range providerKeys {
		if !seen[s.id] {
			seen[s.id] = true
			ids = append(ids, s.id)
		}
	}
	return ids
}

// DefaultKeymap は、本体の操作を登録したキーマップを返す。<Leader> は既定の leader（editcmd.DefaultLeader）にする。
// 呼ぶたびに新しい値を返すので、拡張機能の操作を足しても他の呼び出し元に影響しない。
//
// ops は、操作の表である。実装を持つパッケージの宣言（command.Operations）から、呼び出し側が作って渡す。
// このパッケージは、実装を持つパッケージと同じ層にあり、import できないためである。既定のキーの操作の宣言が ops に無ければ panic する。
//
// req: FR-03
func DefaultKeymap(ops *editcmd.Table) *Keymap {
	m, _ := DefaultKeymapLeader(ops, nil)
	return m
}

// DefaultKeymapLeader は、DefaultKeymap と同じだが、本体の操作の表（builtinActions の <Leader>a など）と、
// LSP と DAP の操作の既定のキー（providerKeys）と、キーの一覧の既定のキー（keyListKeys）の <Leader> を leader にする。
// leader が nil なら既定の leader を使う。
// 利用者の leader によって、先に登録した既定のキーと同じキーの列になった既定のキーは登録せず、errs に返す
// （<Leader> を含まない本体の操作のキーを優先する）。
//
// req: FR-03, FR-95, FR-96, FR-97
func DefaultKeymapLeader(ops *editcmd.Table, leader []editcmd.Key) (m *Keymap, errs []error) {
	m, errs = tableKeymap(builtinTables, ops, leader)
	for _, s := range providerKeys {
		keys, err := editcmd.ParseKeysLeader(s.keys, leader)
		if err == nil {
			err = m.Bind(providerBinding(s, keys))
		}
		if err != nil {
			errs = append(errs, fmt.Errorf("本体の操作 %s の既定のキー %s を登録できない: %w", s.id, s.keys, err))
		}
	}
	for _, s := range keyListKeys {
		keys, err := editcmd.ParseKeysLeader(s.keys, leader)
		if err == nil {
			err = m.Bind(KeyListBinding(keys[:len(keys)-1], s.group, s.desc))
		}
		if err != nil {
			errs = append(errs, fmt.Errorf("キーの一覧の既定のキー %s を登録できない: %w", s.keys, err))
		}
	}
	for _, s := range slices.Concat(previewKeys, viewChildKeys) {
		err := m.Bind(Binding{
			Kind: s.kind, Modes: s.modes, Keys: editcmd.MustParseKeys(s.keys),
			Ref: editcmd.Ref{ID: s.id, Extension: ProviderExtension}, Description: s.desc,
		})
		if err != nil {
			// 表の誤りはプログラムの誤りで、テストで検出する。
			panic(fmt.Sprintf("プレビューの操作の表の誤り: %v", err))
		}
	}
	return m, errs
}

// providerBinding は、providerKeys の行 s を、キーの列 keys の登録にする。
// cmdline が空なら提供者へ振り分ける操作 s.id（Ref.Extension が ProviderExtension）、空でなければコマンドラインに cmdline を入れて止まる操作
// （Ref.Extension が editcmd.CommandLineExtension、Ref.ID が cmdline）にする。
//
// req: FR-95
func providerBinding(s providerSpec, keys []editcmd.Key) Binding {
	if s.cmdline == "" {
		return Binding{
			Kind: s.kind, Modes: s.modes, Keys: keys, Ref: editcmd.Ref{ID: s.id, Extension: ProviderExtension},
			Description: s.desc, LineDescription: s.line,
		}
	}
	b := Binding{Kind: s.kind, Modes: s.modes, Keys: keys, Description: s.desc}
	b.setCommandLine(s.cmdline)
	return b
}

// setCommandLine は、登録 b を、コマンドラインに cmdline（providerSpec.cmdline）を入れて止まる操作にし、そのことを説明文に足す。
// 既定のキー（providerBinding）と、設定の keymap で操作の ID を割り当てたキー（UserBinding）の両方で使う。
//
// req: FR-520
func (b *Binding) setCommandLine(cmdline string) {
	b.Ref = editcmd.Ref{ID: cmdline, Extension: editcmd.CommandLineExtension}
	b.NextMode = editcmd.ModeCommandLine
	text, identifier := b.Ref.CommandLineText()
	b.Description += "。コマンドラインに :" + strings.TrimSpace(text)
	if identifier {
		b.Description += " と現在の名前"
	} else {
		b.Description += " "
	}
	b.Description += "を入れる"
}

// CommandLineAction は、コマンドラインに文字列を入れて止まるキーの登録（setCommandLine。Ref.ID が cmdline）について、
// そのキーが受け持つ提供者の操作の ID（<leader>ln の "rename <identifier>" なら rename）を返す。
// 既定のキーの表（providerKeys）に cmdline の行が無ければ ok は false である。
// internal/editor がコマンドラインへ入る前に提供者の有無を確かめるのと、文書の生成（cmd/docgen）が既定のキーを操作の ID の行に出すのに使う。
//
// req: FR-95
func CommandLineAction(cmdline string) (id string, ok bool) {
	for _, s := range providerKeys {
		if s.cmdline != "" && s.cmdline == cmdline {
			return s.id, true
		}
	}
	return "", false
}

// keyTable は、既定のキーの表の 1 つである。kind は、操作の表に移していない行の操作の種類である。
type keyTable struct {
	kind  BindingKind
	specs []spec
}

// builtinTables は、本体の操作の表と、その種類である。順は、ID から操作を引くとき（UserBinding）の優先の順でもある。
var builtinTables = []keyTable{
	{BindMotion, builtinMotions},
	{BindOperator, builtinOperators},
	{BindTextObject, builtinTextObjects},
	{BindAction, builtinActions},
	{BindAction, builtinInsert},
}

// tableKeymap は、既定のキーの表 tables（本体では builtinTables）の行を登録したキーマップを返す。行の操作の宣言は ops から引く（spec.resolve）。
// keys が空の行（既定のキーの無い操作）は登録しない。
// keys の <Leader> は leader（nil なら既定の leader）にする（editcmd.ParseKeysLeader）。
// <Leader> を含む行は、利用者の leader によっては先に登録した行と同じキーの列になる（leader が s なら <Leader>a は sa になる）ので、
// 登録できなかった行は panic せずに errs に返す（providerKeys と同じ扱い）。
// 既定の leader で errs が空であること（表の誤りが無いこと）は、internal/editor のテスト（TestOperations）が確かめる。
func tableKeymap(tables []keyTable, ops *editcmd.Table, leader []editcmd.Key) (m *Keymap, errs []error) {
	m = NewKeymap()
	for _, t := range tables {
		for _, row := range t.specs {
			if row.keys == "" {
				continue
			}
			r := row.resolve(t.kind, ops)
			keys, err := editcmd.ParseKeysLeader(r.keys, leader)
			if err == nil {
				err = m.Bind(r.binding(keys))
			}
			if err != nil {
				errs = append(errs, fmt.Errorf("本体の操作 %s の既定のキー %s を登録できない: %w", r.op.ID, r.keys, err))
			}
		}
	}
	return m, errs
}
