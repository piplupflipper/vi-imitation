package input

import (
	"errors"
	"reflect"
	"testing"

	"github.com/piplupflipper/vi-imitation/internal/editcmd"
)

// feed は、表記 s のキーを順に Feed し、全ての結果を返す。
func feed(p *Parser, s string) []editcmd.Result {
	var out []editcmd.Result
	for _, k := range editcmd.MustParseKeys(s) {
		out = append(out, p.Feed(k)...)
	}
	return out
}

func builtin(id string) editcmd.Ref { return editcmd.Ref{ID: id} }

func done(c editcmd.Command) editcmd.Result {
	return editcmd.Result{Command: c, Status: editcmd.StatusDone}
}

// req: FR-02, FR-06
func TestParserBuiltin(t *testing.T) {
	invalid := editcmd.Result{Status: editcmd.StatusInvalid}
	canceled := editcmd.Result{Status: editcmd.StatusCanceled}
	tests := []struct {
		name string
		keys string
		want []editcmd.Result
	}{
		{"d2w", "d2w", []editcmd.Result{done(editcmd.Command{
			Kind: editcmd.KindOperator, Count: 2, CountGiven: true, Operator: builtin("erase"),
			Target: editcmd.Target{Kind: editcmd.TargetMotion, Ref: builtin("word")},
		})}},
		{"回数は前と後の積", "2d3w", []editcmd.Result{done(editcmd.Command{
			Kind: editcmd.KindOperator, Count: 6, CountGiven: true, Operator: builtin("erase"),
			Target: editcmd.Target{Kind: editcmd.TargetMotion, Ref: builtin("word")},
		})}},
		{"レジスターと重ね押し", `"ayy`, []editcmd.Result{done(editcmd.Command{
			Kind: editcmd.KindOperator, Register: 'a', Count: 1, Operator: builtin("copy"),
			Target: editcmd.Target{Kind: editcmd.TargetLine},
		})}},
		{"レジスターの前後の回数", `2"a3yy`, []editcmd.Result{done(editcmd.Command{
			Kind: editcmd.KindOperator, Register: 'a', Count: 6, CountGiven: true, Operator: builtin("copy"),
			Target: editcmd.Target{Kind: editcmd.TargetLine},
		})}},
		{"テキストオブジェクト", `ci"`, []editcmd.Result{done(editcmd.Command{
			Kind: editcmd.KindOperator, Count: 1, Operator: builtin("retype"), Mode: editcmd.ModeInsert,
			Target: editcmd.Target{Kind: editcmd.TargetTextObject, Ref: builtin("in-quote")},
		})}},
		{"dd", "dd", []editcmd.Result{done(editcmd.Command{
			Kind: editcmd.KindOperator, Count: 1, Operator: builtin("erase"), Target: editcmd.Target{Kind: editcmd.TargetLine},
		})}},
		{"3dd", "3dd", []editcmd.Result{done(editcmd.Command{
			Kind: editcmd.KindOperator, Count: 3, CountGiven: true, Operator: builtin("erase"),
			Target: editcmd.Target{Kind: editcmd.TargetLine},
		})}},
		{"cc はインサートモードへ", "cc", []editcmd.Result{done(editcmd.Command{
			Kind: editcmd.KindOperator, Count: 1, Operator: builtin("retype"), Mode: editcmd.ModeInsert,
			Target: editcmd.Target{Kind: editcmd.TargetLine},
		})}},
		{"3<Down> は 3j", "3<Down>", []editcmd.Result{done(editcmd.Command{
			Kind: editcmd.KindMotion, Count: 3, CountGiven: true, Target: editcmd.Target{Kind: editcmd.TargetMotion, Ref: builtin("down")},
		})}},
		{"d<End> は d$", "d<End>", []editcmd.Result{done(editcmd.Command{
			Kind: editcmd.KindOperator, Count: 1, Operator: builtin("erase"),
			Target: editcmd.Target{Kind: editcmd.TargetMotion, Ref: builtin("end")},
		})}},
		{"2<PageDown>", "2<PageDown>", []editcmd.Result{done(editcmd.Command{
			Kind: editcmd.KindAction, Count: 2, CountGiven: true, Action: builtin("page"),
		})}},
		{"オペレーターの後の操作は誤り", "d<PageDown>", []editcmd.Result{invalid}},
		{"割り当ての無いキー", "<F1><Insert>", []editcmd.Result{invalid, invalid}},
		{"fx", "fx", []editcmd.Result{done(editcmd.Command{
			Kind: editcmd.KindMotion, Count: 1, Target: editcmd.Target{Kind: editcmd.TargetMotion, Ref: builtin("find"), Char: 'x'},
		})}},
		{"f の引数の数字は回数でない", "2f3", []editcmd.Result{done(editcmd.Command{
			Kind: editcmd.KindMotion, Count: 2, CountGiven: true,
			Target: editcmd.Target{Kind: editcmd.TargetMotion, Ref: builtin("find"), Char: '3'},
		})}},
		{"dtx", "dtx", []editcmd.Result{done(editcmd.Command{
			Kind: editcmd.KindOperator, Count: 1, Operator: builtin("erase"),
			Target: editcmd.Target{Kind: editcmd.TargetMotion, Ref: builtin("till"), Char: 'x'},
		})}},
		{"3j", "3j", []editcmd.Result{done(editcmd.Command{
			Kind: editcmd.KindMotion, Count: 3, CountGiven: true, Target: editcmd.Target{Kind: editcmd.TargetMotion, Ref: builtin("down")},
		})}},
		{"0 はモーション", "0", []editcmd.Result{done(editcmd.Command{
			Kind: editcmd.KindMotion, Count: 1, Target: editcmd.Target{Kind: editcmd.TargetMotion, Ref: builtin("start")},
		})}},
		{"10 の 0 は回数", "10j", []editcmd.Result{done(editcmd.Command{
			Kind: editcmd.KindMotion, Count: 10, CountGiven: true, Target: editcmd.Target{Kind: editcmd.TargetMotion, Ref: builtin("down")},
		})}},
		{"d0", "d0", []editcmd.Result{done(editcmd.Command{
			Kind: editcmd.KindOperator, Count: 1, Operator: builtin("erase"),
			Target: editcmd.Target{Kind: editcmd.TargetMotion, Ref: builtin("start")},
		})}},
		{"gg は 2 キーのモーション", "dgg", []editcmd.Result{done(editcmd.Command{
			Kind: editcmd.KindOperator, Count: 1, Operator: builtin("erase"),
			Target: editcmd.Target{Kind: editcmd.TargetMotion, Ref: builtin("first")},
		})}},
		{"rx", "3rx", []editcmd.Result{done(editcmd.Command{
			Kind: editcmd.KindAction, Count: 3, CountGiven: true, Action: builtin("rewrite"), Char: 'x',
		})}},
		{"x", `"_x`, []editcmd.Result{done(editcmd.Command{
			Kind: editcmd.KindAction, Register: '_', Count: 1, Action: builtin("cut"),
		})}},
		{"操作は回数とレジスターを持つ", `"a3x`, []editcmd.Result{done(editcmd.Command{
			Kind: editcmd.KindAction, Register: 'a', Count: 3, CountGiven: true, Action: builtin("cut"),
		})}},
		{"i はインサートモードへ", "i", []editcmd.Result{done(editcmd.Command{
			Kind: editcmd.KindAction, Count: 1, Action: builtin("type"), Mode: editcmd.ModeInsert,
		})}},
		{"r<CR> は改行", "r<CR>", []editcmd.Result{done(editcmd.Command{
			Kind: editcmd.KindAction, Count: 1, Action: builtin("rewrite"), Char: '\n',
		})}},
		{"f<Tab> はタブ", "f<Tab>", []editcmd.Result{done(editcmd.Command{
			Kind: editcmd.KindMotion, Count: 1, Target: editcmd.Target{Kind: editcmd.TargetMotion, Ref: builtin("find"), Char: '\t'},
		})}},
		{"f<Space>", "f<Space>", []editcmd.Result{done(editcmd.Command{
			Kind: editcmd.KindMotion, Count: 1, Target: editcmd.Target{Kind: editcmd.TargetMotion, Ref: builtin("find"), Char: ' '},
		})}},
		{"マクロの記録", "qa", []editcmd.Result{done(editcmd.Command{Kind: editcmd.KindRecordStart, Count: 1, Char: 'a'})}},
		{"マクロの再生", "3@a", []editcmd.Result{done(editcmd.Command{Kind: editcmd.KindPlay, Count: 3, CountGiven: true, Char: 'a'})}},
		{"直前のマクロの再生", "@@", []editcmd.Result{done(editcmd.Command{Kind: editcmd.KindPlay, Count: 1, Char: '@'})}},
		{"ドットリピート", ".", []editcmd.Result{done(editcmd.Command{Kind: editcmd.KindRepeat, Count: 1})}},
		{"回数つきのドットリピート", "3.", []editcmd.Result{done(editcmd.Command{Kind: editcmd.KindRepeat, Count: 3, CountGiven: true})}},
		{": はコマンドラインモードへ", ":", []editcmd.Result{done(editcmd.Command{
			Kind: editcmd.KindAction, Count: 1, Action: builtin("line"), Mode: editcmd.ModeCommandLine,
		})}},

		// 不正な列
		{"dq", "dq", []editcmd.Result{invalid}},
		{"dy", "dy", []editcmd.Result{invalid}},
		{"g の後に無い文字", "gz", []editcmd.Result{invalid}},
		{"オペレーターの後のレジスター", `d"`, []editcmd.Result{invalid}},
		{"レジスターの名前でない", `"<C-a>`, []editcmd.Result{invalid}},
		{"テキストオブジェクトはオペレーターの後だけ", "iw", []editcmd.Result{
			done(editcmd.Command{Kind: editcmd.KindAction, Count: 1, Action: builtin("type"), Mode: editcmd.ModeInsert}),
			done(editcmd.Command{Kind: editcmd.KindMotion, Count: 1, Target: editcmd.Target{Kind: editcmd.TargetMotion, Ref: builtin("word")}}),
		}},
		{"f の引数に特殊キー", "f<Up>", []editcmd.Result{invalid}},
		{"r の引数に修飾キーつきの文字", "r<C-a>", []editcmd.Result{invalid}},
		// レジスターの名前は検査せずに値へ入れる。使えない名前は command が失敗させてメッセージを出す（基本設計 4.5）。
		{"q の後の名前は検査しない", "q_", []editcmd.Result{done(editcmd.Command{Kind: editcmd.KindRecordStart, Count: 1, Char: '_'})}},
		{"@ の後の名前は検査しない", "@0", []editcmd.Result{done(editcmd.Command{Kind: editcmd.KindPlay, Count: 1, Char: '0'})}},
		{`" の後の名前は検査しない`, `"0p`, []editcmd.Result{done(editcmd.Command{
			Kind: editcmd.KindAction, Register: '0', Count: 1, Action: builtin("put"),
		})}},
		{"@ の引数に特殊キー", "@<CR>", []editcmd.Result{invalid}},
		{"不正な列の後は初期状態", "dqj", []editcmd.Result{invalid, done(editcmd.Command{
			Kind: editcmd.KindMotion, Count: 1, Target: editcmd.Target{Kind: editcmd.TargetMotion, Ref: builtin("down")},
		})}},

		// 途中の Esc
		{"オペレーターの後の Esc", "d<Esc>", []editcmd.Result{canceled}},
		{"回数の後の Esc", "3<Esc>j", []editcmd.Result{canceled, done(editcmd.Command{
			Kind: editcmd.KindMotion, Count: 1, Target: editcmd.Target{Kind: editcmd.TargetMotion, Ref: builtin("down")},
		})}},
		{"テキストオブジェクトの途中の Esc", "di<Esc>", []editcmd.Result{canceled}},
		{"f の引数の代わりの Esc", "f<Esc>", []editcmd.Result{canceled}},
		{"レジスター名の代わりの Esc", `"<Esc>`, []editcmd.Result{canceled}},
		{"q の後の Esc", "q<Esc>", []editcmd.Result{canceled}},
		{"初期状態の Esc", "<Esc>", []editcmd.Result{canceled}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := NewParser(testKeymap(t))
			got := feed(p, tt.keys)
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("%s:\n got  %+v\n want %+v", tt.keys, got, tt.want)
			}
			if p.Pending() {
				t.Errorf("%s: 結果を返した後も解釈の途中である", tt.keys)
			}
		})
	}
}

// 対象を取らない操作は次のキーを待たず、>> は 2 回の操作になる。
// 囲みの文字を取る操作は、宣言（Binding.Args）の数だけ文字を取る。sa は対象の後に回数の数だけ取るオペレーター、sd は 1 つ、sr は 2 つ取る
// 操作である（FR-73〜FR-75）。
// sa の前の回数は囲みの文字の数で、対象の回数に掛けない（FR-487）。入力欄で文字列を聞く文字（f と i）では、残りの文字を待たずに値を返す。
// 登録の途中の s は、それだけでは何にも当たらない。
//
// req: FR-73, FR-74, FR-75, FR-487
func TestParserShiftAndSurround(t *testing.T) {
	chars := func(s string) (out []editcmd.Surround) {
		for _, r := range s {
			out = append(out, editcmd.Surround{Char: r})
		}
		return out
	}
	word := editcmd.Target{Kind: editcmd.TargetTextObject, Ref: builtin("in-word")}
	invalid := editcmd.Result{Status: editcmd.StatusInvalid}
	shift := func(id string, n int) editcmd.Result {
		return done(editcmd.Command{Kind: editcmd.KindAction, Count: n, CountGiven: n != 1, Action: builtin(id)})
	}
	tests := []struct {
		name string
		keys string
		want []editcmd.Result
	}{
		{"> は待たずに完成する", ">", []editcmd.Result{shift("shift-line", 1)}},
		{"3> は 3 行", "3>", []editcmd.Result{shift("shift-line", 3)}},
		{">> は 2 回", ">>", []editcmd.Result{shift("shift-line", 1), shift("shift-line", 1)}},
		{"d> は誤り", "d>", []editcmd.Result{invalid}},
		{"saiw)", "saiw)", []editcmd.Result{done(editcmd.Command{
			Kind: editcmd.KindOperator, Count: 1, Operator: builtin("wrap"), Surrounds: chars(")"), Target: word,
		})}},
		{"2sa3w([ の回数は掛けない", "2sa3w([", []editcmd.Result{done(editcmd.Command{
			Kind: editcmd.KindOperator, Count: 3, CountGiven: true, Operator: builtin("wrap"), Surrounds: chars("(["),
			Target: editcmd.Target{Kind: editcmd.TargetMotion, Ref: builtin("word")},
		})}},
		{"2saiw(<Esc> は全体を取り消す", "2saiw(<Esc>", []editcmd.Result{{Status: editcmd.StatusCanceled}}},
		{"2saiwf は残りの文字を待たない", "2saiwf", []editcmd.Result{done(editcmd.Command{
			Kind: editcmd.KindOperator, Count: 1, Operator: builtin("wrap"), Surrounds: chars("f"), SurroundsLeft: 1, Target: word,
		})}},
		{"2saiw(f は残りが無い", "2saiw(f", []editcmd.Result{done(editcmd.Command{
			Kind: editcmd.KindOperator, Count: 1, Operator: builtin("wrap"), Surrounds: chars("(f"), Target: word,
		})}},
		{"saisi は囲みの文字を待たない", "saisi", []editcmd.Result{done(editcmd.Command{
			Kind: editcmd.KindOperator, Count: 1, Operator: builtin("wrap"), SurroundsLeft: 1,
			Target: editcmd.Target{Kind: editcmd.TargetTextObject, Ref: builtin("in-wrap"), Surround: editcmd.Surround{Char: 'i'}},
		})}},
		{"d2as(", "d2as(", []editcmd.Result{done(editcmd.Command{
			Kind: editcmd.KindOperator, Count: 2, CountGiven: true, Operator: builtin("erase"),
			Target: editcmd.Target{Kind: editcmd.TargetTextObject, Ref: builtin("a-wrap"), Surround: editcmd.Surround{Char: '('}},
		})}},
		{"sd(", "sd(", []editcmd.Result{done(editcmd.Command{
			Kind: editcmd.KindAction, Count: 1, Action: builtin("unwrap"), Surrounds: chars("("),
		})}},
		{"2sd\"", `2sd"`, []editcmd.Result{done(editcmd.Command{
			Kind: editcmd.KindAction, Count: 2, CountGiven: true, Action: builtin("unwrap"), Surrounds: chars(`"`),
		})}},
		{"2sdb", "2sdb", []editcmd.Result{done(editcmd.Command{
			Kind: editcmd.KindAction, Count: 2, CountGiven: true, Action: builtin("unwrap-auto"),
		})}},
		{"srb(", "srb(", []editcmd.Result{done(editcmd.Command{
			Kind: editcmd.KindAction, Count: 1, Action: builtin("rewrap-auto"), Surrounds: chars("("),
		})}},
		{"sr\"'", `sr"'`, []editcmd.Result{done(editcmd.Command{
			Kind: editcmd.KindAction, Count: 1, Action: builtin("rewrap"), Surrounds: chars(`"'`),
		})}},
		{"sr の後の文字に <Tab>", "sr(<Tab>", []editcmd.Result{done(editcmd.Command{
			Kind: editcmd.KindAction, Count: 1, Action: builtin("rewrap"), Surrounds: chars("(\t"),
		})}},
		{"sr の後の文字に矢印は誤り", "sr(<Up>", []editcmd.Result{invalid}},
		{"sr の途中の Esc", "sr(<Esc>", []editcmd.Result{{Status: editcmd.StatusCanceled}}},
		{"s の後の x は誤り", "sx", []editcmd.Result{invalid}},
		{"s の後の Esc", "s<Esc>", []editcmd.Result{{Status: editcmd.StatusCanceled}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := NewParser(testKeymap(t))
			got := feed(p, tt.keys)
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("%s:\n got  %+v\n want %+v", tt.keys, got, tt.want)
			}
			if len(tt.want) > 0 && p.Pending() {
				t.Errorf("%s: 結果を返した後も解釈の途中である", tt.keys)
			}
		})
	}
	// 途中で返した値は、Resume で残りの文字を足して完成する。回数、レジスター、受け取った文字は残る。Esc は値ごと捨てる。
	p := NewParser(testKeymap(t))
	part := feed(p, `"a3sa2wi`)[0].Command
	if part.SurroundsLeft != 2 || p.Pending() {
		t.Fatalf("3sa2wi = %+v, Pending %v", part, p.Pending())
	}
	p.Resume(part)
	want := part
	want.SurroundsLeft, want.Surrounds = 0, chars("i([")
	if got := feed(p, "(["); !p.Pending() && !reflect.DeepEqual(got, []editcmd.Result{done(want)}) || p.Pending() {
		t.Errorf("Resume の後 = %+v, want %+v", got, want)
	}
	if len(part.Surrounds) != 1 {
		t.Errorf("Resume に渡した値が変わった: %+v", part.Surrounds)
	}
	p.Resume(part)
	if got := feed(p, "(<Esc>"); !reflect.DeepEqual(got, []editcmd.Result{{Status: editcmd.StatusCanceled}}) || p.Pending() {
		t.Errorf("Resume の後の Esc = %+v", got)
	}
	// 対象が / なら、囲みの文字を待つ前に値を返す（続くキーはパターンである）。パターンを入れて Resume に渡すと、囲みの文字を待つ。
	part = feed(p, "2sa3/")[0].Command
	if part.SurroundsLeft != 2 || part.Count != 3 || part.Target.Ref != builtin("search-forward") || p.Pending() {
		t.Fatalf("2sa3/ = %+v, Pending %v", part, p.Pending())
	}
	part.Target.Pattern = "x"
	p.Resume(part)
	want = part
	want.SurroundsLeft, want.Surrounds = 0, chars("([")
	if got := feed(p, "(["); !reflect.DeepEqual(got, []editcmd.Result{done(want)}) || p.Pending() {
		t.Errorf("パターンを入れた Resume の後 = %+v, want %+v", got, want)
	}
	// sd の後に時間が切れても、続く b は囲みの文字として読む（実行の側が sdb と同じ意味にする）。
	feed(p, "sd")
	if rs := p.Flush(); len(rs) != 0 || !p.Pending() {
		t.Errorf("sd の後の Flush = %+v, Pending %v", rs, p.Pending())
	}
	if got := feed(p, "b"); len(got) != 1 || !reflect.DeepEqual(got[0].Command.Surrounds, chars("b")) {
		t.Errorf("sd、時間切れ、b = %+v", got)
	}
	// ビジュアルモードの s は接頭辞で、sa と sr は回数の数だけ文字を取り、sd は取らない（FR-484）。
	p.SetVisual(true)
	for keys, op := range map[string]editcmd.Command{
		"2sa([": {Operator: builtin("wrap"), Surrounds: chars("([")},
		"sr(":   {Operator: builtin("rewrap-edges"), Surrounds: chars("(")},
		"3sd":   {Operator: builtin("unwrap-edges"), Count: 3, CountGiven: true},
	} {
		op.Kind, op.Count = editcmd.KindOperator, max(op.Count, 1)
		if got := feed(p, keys); !reflect.DeepEqual(got, []editcmd.Result{done(op)}) {
			t.Errorf("ビジュアルモードの %s = %+v, want %+v", keys, got, op)
		}
	}
	if got := feed(p, "sx"); !reflect.DeepEqual(got, []editcmd.Result{invalid}) {
		t.Errorf("ビジュアルモードの sx = %+v", got)
	}
	// sa の対象の後と、sr の 1 つ目の文字の後は、解釈の途中である。
	p = NewParser(testKeymap(t))
	for _, keys := range []string{"saiw", "sr(", "s", "2saiw(", "dis"} {
		if rs := feed(p, keys); len(rs) != 0 || !p.Pending() {
			t.Errorf("%s: got %+v, Pending %v", keys, rs, p.Pending())
		}
		feed(p, "<Esc>")
	}
}

// req: FR-02
func TestParserPending(t *testing.T) {
	p := NewParser(testKeymap(t))
	for _, s := range []string{"2", "d", "3", "i"} {
		if rs := feed(p, s); len(rs) != 0 {
			t.Fatalf("%q の時点で結果 %+v を返した", s, rs)
		}
		if !p.Pending() {
			t.Fatalf("%q の後で Pending が false", s)
		}
	}
}

// AwaitsCommand は、初期状態と、回数とレジスターだけを読んだ後で true を返し、回数の数字の途中かも返す。
func TestParserAwaitsCommand(t *testing.T) {
	for _, tt := range []struct {
		keys         string
		ok, counting bool
	}{
		{"", true, false},
		{"3", true, true},
		{"30", true, true},
		{`"`, false, false},
		{`"a`, true, false},
		{`3"a`, true, false},
		{`"a3`, true, true},
		{"d", false, false},
		{"2d", false, false},
		{"d2", false, true},
		{"g", false, false},
		{"3g", false, true},
		{"f", false, false},
		{"q", false, false},
		{"<C-w>", false, false},
		{"dw", true, false},
	} {
		p := NewParser(testKeymap(t))
		feed(p, tt.keys)
		if ok, counting := p.AwaitsCommand(); ok != tt.ok || counting != tt.counting {
			t.Errorf("%q の後の AwaitsCommand = %v, %v, want %v, %v", tt.keys, ok, counting, tt.ok, tt.counting)
		}
	}
}

// req: FR-02
func TestParserCountClamp(t *testing.T) {
	p := NewParser(testKeymap(t))
	rs := feed(p, "99999999999d99999999999w")
	if len(rs) != 1 || rs[0].Command.Count != MaxCount {
		t.Errorf("got %+v, want Count %d", rs, MaxCount)
	}
}

// 記録中は q だけで記録の停止になり、記録中でなければレジスターの名前を待つ。
func TestParserRecording(t *testing.T) {
	p := NewParser(testKeymap(t))
	p.SetRecording(true)
	if got, want := feed(p, "q"), []editcmd.Result{done(editcmd.Command{Kind: editcmd.KindRecordStop, Count: 1})}; !reflect.DeepEqual(got, want) {
		t.Errorf("記録中の q:\n got  %+v\n want %+v", got, want)
	}
	// 記録中の状態は、値を返した後や Esc の後も残る。
	feed(p, "<Esc>")
	if got, want := feed(p, "q"), []editcmd.Result{done(editcmd.Command{Kind: editcmd.KindRecordStop, Count: 1})}; !reflect.DeepEqual(got, want) {
		t.Errorf("Esc の後の記録中の q:\n got  %+v\n want %+v", got, want)
	}
	// オペレーターの後の q は記録の停止ではない（q はモーションに無いので不正）。
	if got := feed(p, "dq"); !reflect.DeepEqual(got, []editcmd.Result{{Status: editcmd.StatusInvalid}}) {
		t.Errorf("記録中の dq = %+v", got)
	}
	p.SetRecording(false)
	if rs := feed(p, "q"); len(rs) != 0 {
		t.Errorf("記録中でない q が %+v を返した", rs)
	}
}

// ビジュアルモードでは、オペレーターは対象を待たずに完成し、テキストオブジェクトは移動の値になり、
// ビジュアルモードだけの登録（x、o）を引く。q と . はマクロとドットリピートとして読まない。
//
// req: FR-01
func TestParserVisual(t *testing.T) {
	p := NewParser(testKeymap(t))
	p.SetVisual(true)
	tests := []struct {
		keys string
		want []editcmd.Result
	}{
		{"d", []editcmd.Result{done(editcmd.Command{Kind: editcmd.KindOperator, Count: 1, Operator: builtin("erase")})}},
		{`"a3>`, []editcmd.Result{done(editcmd.Command{Kind: editcmd.KindOperator, Register: 'a', Count: 3, CountGiven: true, Operator: builtin("shift")})}},
		{"x", []editcmd.Result{done(editcmd.Command{Kind: editcmd.KindOperator, Count: 1, Operator: builtin("erase")})}},
		{`"ac`, []editcmd.Result{done(editcmd.Command{
			Kind: editcmd.KindOperator, Register: 'a', Count: 1, Operator: builtin("retype"), Mode: editcmd.ModeInsert,
		})}},
		{"iw", []editcmd.Result{done(editcmd.Command{
			Kind: editcmd.KindMotion, Count: 1, Target: editcmd.Target{Kind: editcmd.TargetTextObject, Ref: builtin("in-word")},
		})}},
		{"2w", []editcmd.Result{done(editcmd.Command{
			Kind: editcmd.KindMotion, Count: 2, CountGiven: true, Target: editcmd.Target{Kind: editcmd.TargetMotion, Ref: builtin("word")},
		})}},
		{"o", []editcmd.Result{done(editcmd.Command{Kind: editcmd.KindAction, Count: 1, Action: builtin("swap")})}},
		{"q", []editcmd.Result{{Status: editcmd.StatusInvalid}}},
		{".", []editcmd.Result{{Status: editcmd.StatusInvalid}}},
	}
	for _, tt := range tests {
		if got := feed(p, tt.keys); !reflect.DeepEqual(got, tt.want) {
			t.Errorf("%q:\n got  %+v\n want %+v", tt.keys, got, tt.want)
		}
	}
	// 記録中の q は、ビジュアルモードでも記録の停止である。
	p.SetRecording(true)
	if got, want := feed(p, "q"), []editcmd.Result{done(editcmd.Command{Kind: editcmd.KindRecordStop, Count: 1})}; !reflect.DeepEqual(got, want) {
		t.Errorf("記録中の q:\n got  %+v\n want %+v", got, want)
	}
	p.SetRecording(false)
	// ノーマルモードへ戻ると、o は行を開く操作、d はオペレーターに戻る。
	p.SetVisual(false)
	if got := feed(p, "o"); len(got) != 1 || got[0].Command.Action.ID != "open" {
		t.Errorf("ノーマルモードの o = %+v", got)
	}
	if got := feed(p, "d"); len(got) != 0 || !p.Pending() {
		t.Errorf("ノーマルモードの d = %+v", got)
	}
}

// 本体の操作の途中では、Flush は何もせず次のキーを待ち続ける。
//
// req: FR-02
func TestParserFlushKeepsBuiltinPrefix(t *testing.T) {
	tests := []struct {
		before, after string
		want          editcmd.Command
	}{
		{"g", "g", editcmd.Command{Kind: editcmd.KindMotion, Count: 1, Target: editcmd.Target{Kind: editcmd.TargetMotion, Ref: builtin("first")}}},
		{"3g", "g", editcmd.Command{Kind: editcmd.KindMotion, Count: 3, CountGiven: true, Target: editcmd.Target{Kind: editcmd.TargetMotion, Ref: builtin("first")}}},
		{"di", "w", editcmd.Command{Kind: editcmd.KindOperator, Count: 1, Operator: builtin("erase"), Target: editcmd.Target{Kind: editcmd.TargetTextObject, Ref: builtin("in-word")}}},
		{"ci", `"`, editcmd.Command{Kind: editcmd.KindOperator, Count: 1, Operator: builtin("retype"), Mode: editcmd.ModeInsert, Target: editcmd.Target{Kind: editcmd.TargetTextObject, Ref: builtin("in-quote")}}},
		{`"a`, "x", editcmd.Command{Kind: editcmd.KindAction, Register: 'a', Count: 1, Action: builtin("cut")}},
		{"f", "x", editcmd.Command{Kind: editcmd.KindMotion, Count: 1, Target: editcmd.Target{Kind: editcmd.TargetMotion, Ref: builtin("find"), Char: 'x'}}},
		{"d", "w", editcmd.Command{Kind: editcmd.KindOperator, Count: 1, Operator: builtin("erase"), Target: editcmd.Target{Kind: editcmd.TargetMotion, Ref: builtin("word")}}},
	}
	for _, tt := range tests {
		p := NewParser(testKeymap(t))
		feed(p, tt.before)
		if rs := p.Flush(); rs != nil {
			t.Errorf("%s の後の Flush が %+v を返した", tt.before, rs)
		}
		if got, want := feed(p, tt.after), []editcmd.Result{done(tt.want)}; !reflect.DeepEqual(got, want) {
			t.Errorf("%s, Flush, %s:\n got  %+v\n want %+v", tt.before, tt.after, got, want)
		}
	}
}

// 拡張機能の宣言（基本設計 5.1 の surround の例）と同じ操作を登録して解釈する。
// 拡張機能の ID、コマンドの ID、オペレーターの文字の引数が値に残る。
//
// req: FR-11, FR-12
func TestParserExtension(t *testing.T) {
	km := testKeymap(t)
	add := editcmd.Ref{ID: "surround.add", Extension: "surround"}
	inner := editcmd.Ref{ID: "surround.inner", Extension: "surround"}
	if err := km.Bind(Binding{Kind: BindOperator, Keys: editcmd.MustParseKeys("ys"), Ref: add, Args: editcmd.OneChar()}); err != nil {
		t.Fatal(err)
	}
	if err := km.Bind(Binding{Kind: BindTextObject, Keys: editcmd.MustParseKeys("iz"), Ref: inner}); err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name string
		keys string
		want []editcmd.Result
	}{
		{"拡張機能のオペレーターと本体のテキストオブジェクトと文字の引数", "ysiw)", []editcmd.Result{done(editcmd.Command{
			Kind: editcmd.KindOperator, Count: 1, Operator: add, Char: ')',
			Target: editcmd.Target{Kind: editcmd.TargetTextObject, Ref: builtin("in-word")},
		})}},
		{"対象の文字の引数とオペレーターの文字の引数", `ystx"`, []editcmd.Result{done(editcmd.Command{
			Kind: editcmd.KindOperator, Count: 1, Operator: add, Char: '"',
			Target: editcmd.Target{Kind: editcmd.TargetMotion, Ref: builtin("till"), Char: 'x'},
		})}},
		{"拡張機能のオペレーターの重ね押し", "2yss]", []editcmd.Result{done(editcmd.Command{
			Kind: editcmd.KindOperator, Count: 2, CountGiven: true, Operator: add, Char: ']', Target: editcmd.Target{Kind: editcmd.TargetLine},
		})}},
		{"オペレーターの文字の引数の代わりの Esc", "ysiw<Esc>", []editcmd.Result{{Status: editcmd.StatusCanceled}}},
		{"本体のオペレーターと拡張機能のテキストオブジェクト", "diz", []editcmd.Result{done(editcmd.Command{
			Kind: editcmd.KindOperator, Count: 1, Operator: builtin("erase"),
			Target: editcmd.Target{Kind: editcmd.TargetTextObject, Ref: inner},
		})}},
		{"y は ys の接頭辞だが、次のキーで y に決まる", "yw", []editcmd.Result{done(editcmd.Command{
			Kind: editcmd.KindOperator, Count: 1, Operator: builtin("copy"),
			Target: editcmd.Target{Kind: editcmd.TargetMotion, Ref: builtin("word")},
		})}},
		{"yy も y に決まる", "yy", []editcmd.Result{done(editcmd.Command{
			Kind: editcmd.KindOperator, Count: 1, Operator: builtin("copy"), Target: editcmd.Target{Kind: editcmd.TargetLine},
		})}},
		{"y の後の Esc はオペレーターごと捨てる", "y<Esc>", []editcmd.Result{{Status: editcmd.StatusCanceled}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := feed(NewParser(km), tt.keys)
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("%s:\n got  %+v\n want %+v", tt.keys, got, tt.want)
			}
		})
	}
}

// Settles は、完成した操作（x）と長い登録（xyz）の両方を待っていて、続くキーで長い方に進めないときだけ true を返し、状態を変えない。
func TestParserSettles(t *testing.T) {
	km := testKeymap(t)
	if err := km.Bind(Binding{Kind: BindAction, Keys: editcmd.MustParseKeys("xyz"), Ref: editcmd.Ref{ID: "x.y", Extension: "ext"}}); err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		keys, next    string
		timeout, want bool
	}{
		{"x", "w", false, true},
		{"x", "yw", false, true},
		{"x", "yzw", false, false},
		{"x", "y", false, false},
		{"x", "y", true, true},
		{"xy", "w", false, true},
		{"x", "", false, false},
		{"x", "", true, true},
		{"gc", "w", false, true},
		{"gc", "c", false, false},
		{"", "w", false, false},
		{"g", "w", false, false},
		{"d", "w", false, false},
		{"f", "w", true, false},
		{"3", "w", true, false},
	} {
		p := NewParser(km)
		feed(p, tt.keys)
		if got := p.Settles(editcmd.MustParseKeys(tt.next), tt.timeout); got != tt.want {
			t.Errorf("%q の後の Settles(%q, %v) = %v, want %v", tt.keys, tt.next, tt.timeout, got, tt.want)
		}
		if tt.keys != "" && !p.Pending() {
			t.Errorf("%q の後の Settles(%q) が、解釈の途中の状態を捨てた", tt.keys, tt.next)
		}
	}
}

// 短い登録に決めた後、残りのキーを続けて解釈する。
//
// req: FR-02, FR-11
func TestParserShorterMatchAndFlush(t *testing.T) {
	km := testKeymap(t)
	xyz := editcmd.Ref{ID: "x.y", Extension: "ext"}
	if err := km.Bind(Binding{Kind: BindAction, Keys: editcmd.MustParseKeys("xyz"), Ref: xyz}); err != nil {
		t.Fatal(err)
	}
	delChar := done(editcmd.Command{Kind: editcmd.KindAction, Count: 1, Action: builtin("cut")})
	yankLine := done(editcmd.Command{Kind: editcmd.KindOperator, Count: 1, Operator: builtin("copy"), Target: editcmd.Target{Kind: editcmd.TargetLine}})
	canceled := editcmd.Result{Status: editcmd.StatusCanceled}

	tests := []struct {
		name  string
		keys  string
		flush bool // keys の後に Flush を呼ぶ
		want  []editcmd.Result
	}{
		{"続かないキーで短い方に決まる", "xyy", false, []editcmd.Result{delChar, yankLine}},
		{"長い登録", "xyz", false, []editcmd.Result{done(editcmd.Command{Kind: editcmd.KindAction, Count: 1, Action: xyz})}},
		{"x の後の Flush は x に決める", "x", true, []editcmd.Result{delChar}},
		{"xy の後の Flush は x に決め、y はオペレーターとして待つ", "xy", true, []editcmd.Result{delChar}},
		{"x の後の Esc は x を実行してから取り消す（Vim と同じ）", "x<Esc>", false, []editcmd.Result{delChar, canceled}},
		{"xy の後の Esc は x を実行し、y を取り消す", "xy<Esc>", false, []editcmd.Result{delChar, canceled}},
		{"回数は短い方に付く", "3x<Esc>", false, []editcmd.Result{
			done(editcmd.Command{Kind: editcmd.KindAction, Count: 3, CountGiven: true, Action: builtin("cut")}), canceled,
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := NewParser(km)
			got := feed(p, tt.keys)
			if tt.flush {
				got = append(got, p.Flush()...)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("%s:\n got  %+v\n want %+v", tt.keys, got, tt.want)
			}
		})
	}

	// xy の Flush の後、y はオペレーターとして待っている。
	p := NewParser(km)
	feed(p, "xy")
	p.Flush()
	if got, want := feed(p, "y"), []editcmd.Result{yankLine}; !reflect.DeepEqual(got, want) {
		t.Errorf("Flush の後の y:\n got  %+v\n want %+v", got, want)
	}
	if rs := p.Flush(); rs != nil {
		t.Errorf("待っていないときの Flush が %+v を返した", rs)
	}
}

// req: FR-11
func TestKeymapBind(t *testing.T) {
	km := testKeymap(t)
	ext := editcmd.Ref{ID: "e", Extension: "ext"}
	keys := editcmd.MustParseKeys

	conflicts := []Binding{
		{Kind: BindMotion, Keys: keys("x"), Ref: ext},     // 本体の操作 x とノーマルモードで重なる
		{Kind: BindTextObject, Keys: keys("w"), Ref: ext}, // 本体のモーション w とオペレーターの後で重なる
		{Kind: BindOperator, Keys: keys("d"), Ref: ext},   // 本体の d を置き換えない
		{Kind: BindMotion, Keys: keys("gg"), Ref: ext},    // 同じ種類でも置き換えない
	}
	for _, b := range conflicts {
		if err := km.Bind(b); !errors.Is(err, ErrConflict) {
			t.Errorf("Bind(%v %s): err = %v, want ErrConflict", b.Kind, editcmd.KeysString(b.Keys), err)
		}
	}
	// 拡張機能どうしの衝突も拒む。
	if err := km.Bind(Binding{Kind: BindOperator, Keys: keys("ys"), Ref: editcmd.Ref{ID: "a", Extension: "one"}}); err != nil {
		t.Fatal(err)
	}
	if err := km.Bind(Binding{Kind: BindOperator, Keys: keys("ys"), Ref: editcmd.Ref{ID: "b", Extension: "two"}}); !errors.Is(err, ErrConflict) {
		t.Errorf("拡張機能どうしの ys: err = %v, want ErrConflict", err)
	}
	// モードが重ならなければ、同じキーでも登録できる。
	if err := km.Bind(Binding{Kind: BindTextObject, Modes: MapOperatorPending, Keys: keys("d"), Ref: ext}); err != nil {
		t.Errorf("オペレーターの後だけのテキストオブジェクト d: %v", err)
	}
	if err := km.Bind(Binding{Kind: BindAction, Modes: MapInsert, Keys: keys("<C-w>"), Ref: ext}); err != nil {
		t.Errorf("インサートモードの操作: %v", err)
	}
	for _, b := range []Binding{
		{Kind: BindMotion, Ref: ext},
		{Kind: BindMotion, Keys: keys("Q")},
		{Kind: BindMotion, Keys: keys("1Q"), Ref: ext},
		{Kind: BindAction, Keys: keys(`"Q`), Ref: ext},
		{Kind: BindAction, Keys: keys("qQ"), Ref: ext},
		{Kind: BindAction, Keys: keys("@Q"), Ref: ext},
		{Kind: BindAction, Keys: keys(".Q"), Ref: ext},
		{Kind: BindTextObject, Modes: MapNormal, Keys: keys("Q"), Ref: ext},
		{Kind: BindOperator, Modes: MapOperatorPending, Keys: keys("Q"), Ref: ext},
		{Kind: bindLine, Keys: keys("Q"), Ref: ext},
		// 種類とモードに合わない文字の引数（editcmd.CheckCall）。
		{Kind: BindMotion, Keys: keys("Q"), Ref: ext, Args: editcmd.Surrounds(1)},
		{Kind: BindAction, Modes: MapInsert, Keys: keys("<C-q>"), Ref: ext, Args: editcmd.OneChar()},
		{Kind: BindAction, Modes: MapNormal | MapInsert, Keys: keys("<C-q>"), Ref: ext, Args: editcmd.Surrounds(1)},
	} {
		if err := km.Bind(b); err == nil || errors.Is(err, ErrConflict) {
			t.Errorf("Bind(%+v): err = %v, want 衝突以外のエラー", b, err)
		}
	}
	// インサートモードの左辺は、表を引く 1 つのキーに限る（FR-127）。文字の列、修飾キーの付かない文字、<Esc>、<CR>、<Tab> は登録できない。
	for _, k := range []string{"qq", "q", "<Esc>", "<CR>", "<Tab>", "<C-w>x"} {
		if err := km.Bind(Binding{Kind: BindAction, Modes: MapInsert, Keys: keys(k), Ref: ext}); err == nil || errors.Is(err, ErrConflict) {
			t.Errorf("インサートモードの %s: err = %v, want 衝突以外のエラー", k, err)
		}
	}
	if err := km.Bind(Binding{Kind: BindAction, Modes: MapInsert, Keys: keys("<S-Tab>"), Ref: ext}); err != nil {
		t.Errorf("インサートモードの <S-Tab>: %v", err)
	}

	// 置き換えは Unbind してから Bind する（利用者の設定による上書き）。
	if !km.Unbind(MapNormal|MapVisual|MapOperatorPending, keys("w")) {
		t.Fatal("Unbind(w) = false")
	}
	if err := km.Bind(Binding{Kind: BindMotion, Keys: keys("w"), Ref: ext}); err != nil {
		t.Fatal(err)
	}
	if b, ok := km.Lookup(MapNormal, keys("w")); !ok || b.Ref != ext {
		t.Errorf("Lookup(w) = %+v, %v", b, ok)
	}
	// 一部のモードだけ取り除く。
	if !km.Unbind(MapNormal, keys("w")) {
		t.Error("Unbind(normal, w) = false")
	}
	if got := feed(NewParser(km), "w"); !reflect.DeepEqual(got, []editcmd.Result{{Status: editcmd.StatusInvalid}}) {
		t.Errorf("Unbind の後の w = %+v", got)
	}
	if got := feed(NewParser(km), "dw"); len(got) != 1 || got[0].Command.Target.Ref != ext {
		t.Errorf("オペレーターの後の w = %+v", got)
	}
	if km.Unbind(MapNormal, keys("w")) {
		t.Error("2 回目の Unbind(normal, w) = true")
	}
}
