package editcmd

// Surround は、囲みの操作（sa、sd、sr と、テキストオブジェクトの is、as）が取る、囲みの指定 1 つである（基本設計 4.8）。
//
// 入力の解釈（internal/input）は Char だけを入れる。入力欄で文字列を聞く文字（SurroundAsks）では、実行の側（internal/command）が
// 入力欄で受け取った文字列を Former と Latter に入れ、Entered を true にしてから実行する。
// 値は編集コマンドの値（Command）に残るので、ドットリピートは入力欄を出さずに同じ文字列を使う。
type Surround struct {
	// Char は、打った囲みの文字である。<Tab> は '\t'、<CR> は '\n' として入る。0 なら指定が無い。
	Char rune
	// Former と Latter は、入力欄で受け取った文字列である。f（関数名）では Former だけを使い、関数の名前が入る。
	// i と I では、前の文字列と後ろの文字列が入る。t と T（タグ）では、省略の書き方を展開した、開始タグの < と > の間の文字列と、
	// 終了タグの名前が入る。
	Former, Latter string
	// Entered は、Former と Latter が決まっているかである。
	Entered bool
}

// SurroundAsks は、囲みの文字 c が、入力欄で文字列を聞きうる文字（f、i、t、T）かを返す。
//
// 足す囲みか、探す囲みかで聞くかどうかは違う（f、t、T は足すときだけ聞く）が、ここでは区別しない。Parser は、この文字を受け取ったら、
// 続けて囲みの文字を取る操作（2saiw の 1 つ目、sr の前の文字）でも、いったん値を返す（Command.SurroundsLeft）。
// 入力欄が、次の囲みの文字より先に打鍵を受け取るためである（vim-sandwich の 2saiwffoo<CR>( と同じ順）。
func SurroundAsks(c rune) bool { return c == 'f' || c == 'i' || c == 't' || c == 'T' }
