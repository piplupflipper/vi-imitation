package command

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/piplupflipper/vi-imitation/internal/buffer"
	"github.com/piplupflipper/vi-imitation/internal/command/ex"
	"github.com/piplupflipper/vi-imitation/internal/command/target"
	"github.com/piplupflipper/vi-imitation/internal/editcmd"
	"github.com/piplupflipper/vi-imitation/internal/fold"
	"github.com/piplupflipper/vi-imitation/internal/pattern"
)

// 操作の表は、宣言の誤り、ID の重なり、宣言に合わない実装、Ex コマンドの表が呼べない操作を指していることを、作るときに誤りにする。
func TestNewOperations(t *testing.T) {
	if ids := ex.OperationIDs(); len(ids) == 0 {
		t.Error("Ex コマンドから呼ぶ操作が 1 つも無い")
	}
	act := func(*State, editcmd.Command) error { return nil }
	oper := func(*State, editcmd.Command, region, opOptions) error { return nil }
	ins := func(*State) {}
	row := func(modes editcmd.MapMode, im impl) operation {
		return operation{editcmd.Operation{ID: "a", Kind: editcmd.OpAction, Modes: modes, Description: "A", Traits: keepsText}, im}
	}
	change := func(op operation, f func(op *operation)) operation { f(&op); return op }
	view := row(inNormal, impl{action: act})
	line := change(row(inNormal, impl{operator: oper}), func(op *operation) { op.Kind, op.LineDescription = editcmd.OpOperator, "行" })
	lines := change(row(inVisual, impl{linewise: "a"}), func(op *operation) { op.ID, op.Kind = "b", editcmd.OpOperator })
	for _, tt := range []struct {
		name string
		rows []operation
		ids  []string
		want string // 誤りの文の一部。空なら誤りでない
	}{
		{"操作", []operation{view}, []string{"a", "a"}, ""},
		{"ノーマルモードとインサートモード", []operation{row(inNormalVisual|inInsert, impl{action: act, insert: ins})}, nil, ""},
		{"オペレーター", []operation{line}, nil, ""},
		{"選択を行単位にするオペレーター", []operation{lines, line}, nil, ""},
		{"行単位にした後のオペレーターが無い", []operation{lines}, nil, "runs linewise"},
		{"行単位にした後の操作がオペレーターでない", []operation{lines, view}, nil, "runs linewise"},
		{"行単位にした後のオペレーターと性質が違う", []operation{change(lines, func(op *operation) { op.Traits = editsText }), line}, nil, "runs linewise"},
		{"ノーマルモードで選択を行単位にする", []operation{change(lines, func(op *operation) { op.Modes, op.LineDescription = inNormalVisual, "行" }), line}, nil, "does not match"},
		{"オペレーターの実装が 2 つある", []operation{change(lines, func(op *operation) { op.impl.operator = oper }), line}, nil, "does not match"},
		{"宣言の誤り", []operation{change(view, func(op *operation) { op.Description = "" })}, nil, "no description"},
		{"ID の重なり", []operation{view, view}, nil, "duplicate ID"},
		{"実装が無い", []operation{row(inNormal, impl{})}, nil, "does not match"},
		{"モーションに操作の実装", []operation{change(view, func(op *operation) { op.Kind = editcmd.OpMotion })}, nil, "does not match"},
		{"操作にモーションの実装", []operation{row(inNormal, impl{action: act, motion: target.Motions()[0].Func})}, nil, "does not match"},
		{"操作にテキストオブジェクトの実装", []operation{row(inNormal, impl{action: act, textObject: target.TextObjects()[0].Func})}, nil, "does not match"},
		{"操作に、行の全体に働くオペレーターの印", []operation{row(inNormal, impl{action: act, lines: true})}, nil, "does not match"},
		{"実装の種類が違う", []operation{row(inNormal, impl{operator: oper})}, nil, "does not match"},
		{"オペレーターに操作の実装", []operation{change(line, func(op *operation) { op.impl = impl{action: act} })}, nil, "does not match"},
		{"インサートモードの実装が無い", []operation{row(inNormal|inInsert, impl{action: act})}, nil, "does not match"},
		{"割り当てられないモードの実装", []operation{row(inInsert, impl{action: act, insert: ins})}, nil, "does not match"},
		{"Ex から、表に無い操作", []operation{view}, []string{"b"}, "unknown operation"},
		{"Ex から、本文を変える操作", []operation{change(view, func(op *operation) { op.Traits = editsText })}, []string{"a"}, ""},
		{"Ex から、キーの後に文字を取る操作", []operation{change(view, func(op *operation) { op.Args = editcmd.OneChar() })}, []string{"a"}, "without a key"},
		{"Ex から、インサートモードへ移る操作", []operation{change(view, func(op *operation) { op.Traits, op.NextMode = editsText, editcmd.ModeInsert })}, []string{"a"}, "insert mode"},
		{"Ex から、オペレーター", []operation{line}, []string{"a"}, "without a key"},
	} {
		ops, err := newOperations(tt.rows, tt.ids)
		if (err == nil) != (tt.want == "") || err != nil && !strings.Contains(err.Error(), tt.want) || (ops == nil) != (err != nil) {
			t.Errorf("%s: %v, %v, want %q", tt.name, ops, err, tt.want)
		}
	}
}

// 操作の性質は、編集を禁止したバッファで断るかと、ドットリピートの対象にするかを決める。
// 本文を変える r は断られ、. で繰り返す。表示領域を動かす <C-f> と、背面へ移す <C-z> は断られず、. は直前の変更を繰り返す。
//
// req: FR-06, FR-85
func TestOperationTraits(t *testing.T) {
	for _, tt := range []struct {
		keys string
		err  error
	}{{"rx", buffer.ErrReadOnly}, {"dd", buffer.ErrReadOnly}, {"saiw(", buffer.ErrReadOnly}, {"<C-f>", nil}, {"<C-f><C-b>", nil}, {"<C-z>", nil}} {
		s := setup(t, "|abc\ndef\nghi")
		s.Viewport = &fakeViewport{rows: 2}
		s.buf.SetReadOnly(true)
		res := feedKeys(s, tt.keys)
		if err := res[len(res)-1].Err; !errors.Is(err, tt.err) {
			t.Errorf("編集を禁止したバッファの %s: err = %v, want %v", tt.keys, err, tt.err)
		}
	}

	for _, keys := range []string{"rxl.", "rxl<C-z>.", "rx<C-f>ggl."} {
		s := setup(t, "|abc\ndef\nghi")
		s.Viewport = &fakeViewport{rows: 2}
		feedKeys(s, keys)
		if got, want := s.buf.Text(), "xxc\ndef\nghi"; got != want {
			t.Errorf("%s: text = %q, want %q", keys, got, want)
		}
	}
}

// 操作の性質は、実装の働きと合う。表のすべての操作を実行し、宣言した性質でなく、実行の結果から期待する動作を決めて確かめる。
//
//   - 本文を変えたかインサートモードへ移った操作は、編集を禁止したバッファで断られる。ほかの操作は断られない
//   - 本文を変えてノーマルモードに残った操作は、ドットリピートの対象になる。アンドゥ、リドゥと、貼り付けの置き換えは対象にならない
//
// インサートモードの操作は、編集を禁止したバッファでは実行できず、ドットリピートには入力の記録として入るので、宣言した性質と、
// 本文を変えたかを直に比べる。
//
// req: FR-06, FR-85
func TestOperationTraitsMatch(t *testing.T) {
	// prep は、操作が働く状態にするために、先に打つキーである。
	prep := map[string]string{
		"undo": "x", "redo": "xu", "put-after": "yiw", "put-before": "yiw", "put-older": "xyiwp", "put-newer": "xyiwp<C-p>",
		"surround-delete-edges": "va(", "surround-replace-edges": "va(",
		"increment-lines": "V", "decrement-lines": "V", "increment-sequence": "V", "decrement-sequence": "V",
	}
	// surrounds は、囲みの操作に渡す囲みの文字である。
	surrounds := map[string]string{"surround-add": "(", "surround-delete": "(", "surround-replace": "([", "surround-replace-auto": "[", "surround-replace-edges": "["}
	notRepeated := map[string]bool{"undo": true, "redo": true, "put-older": true, "put-newer": true, "diff-obtain": true}
	// run は、操作 op を、先に prep を打ったバッファで実行する。insert なら、インサートモードで実行する。
	run := func(op operation, insert, readOnly bool) (s *State, edited bool, err error) {
		s = setupComment(t, "zero\n  One (t|wo) 12 three\nfour\nfive", "// %s")
		s.Viewport = &fakeViewport{rows: 2}
		s.Mouse = traitsMouse{}
		nav := &traitsNav{}
		if !readOnly { // 禁止中は、バッファが断る誤りと、実行の前に断る誤りを取り違えないように、編集しない
			nav.obtain = s.buf
		}
		s.Navigator = nav
		feedKeys(s, prep[op.ID])
		switch {
		case insert:
			feedKeys(s, "i")
		case (op.Modes == inVisual || op.Kind == editcmd.OpTextObject) && !s.mode.visual():
			feedKeys(s, "v")
		}
		s.dot = &editcmd.Command{Kind: editcmd.KindAction, Action: editcmd.Ref{ID: "直前の変更"}, Count: 1}
		s.buf.SetReadOnly(readOnly)
		version := s.buf.Version()
		ref := editcmd.Ref{ID: op.ID}
		if insert {
			s.RunInsertAction(op.ID)
		} else {
			cmd := editcmd.Command{Count: 1, Char: 'Q', Mode: op.NextMode}
			switch op.Kind {
			case editcmd.OpMotion:
				cmd.Kind, cmd.Target = editcmd.KindMotion, editcmd.Target{Kind: editcmd.TargetMotion, Ref: ref, Char: 'o', Pattern: "o"}
			case editcmd.OpTextObject:
				cmd.Kind, cmd.Target = editcmd.KindMotion, editcmd.Target{Kind: editcmd.TargetTextObject, Ref: ref, Surround: editcmd.Surround{Char: '('}}
			case editcmd.OpOperator:
				cmd.Kind, cmd.Operator = editcmd.KindOperator, ref
				if op.Modes != inVisual {
					cmd.Target = editcmd.Target{Kind: editcmd.TargetLine}
				}
			case editcmd.OpAction:
				cmd.Kind, cmd.Action = editcmd.KindAction, ref
			}
			for _, c := range surrounds[op.ID] {
				cmd.Surrounds = append(cmd.Surrounds, editcmd.Surround{Char: c})
			}
			err = s.Execute(cmd).Err
		}
		return s, s.buf.Version() != version, err
	}
	for _, op := range operationRows() {
		if op.impl.insert != nil {
			if _, edited, _ := run(op, true, false); edited != (op.Traits.Edits == editcmd.EditsText) {
				t.Errorf("インサートモードの操作 %s: 本文を変えた = %v, 性質 = %+v", op.ID, edited, op.Traits)
			}
		}
		if op.Modes == inInsert {
			continue
		}
		s, edited, err := run(op, false, false)
		if edited && err != nil {
			t.Errorf("操作 %s: %v", op.ID, err)
		}
		insert := s.Mode() == ModeInsert
		recorded := op.ID
		if op.impl.linewise != "" {
			recorded = op.impl.linewise // D は d として記録する
		}
		if got, want := s.dot.Action.ID == recorded || s.dot.Operator.ID == recorded, edited && !insert && !notRepeated[op.ID]; got != want {
			t.Errorf("操作 %s: ドットリピートの対象になった = %v, want %v", op.ID, got, want)
		}
		if _, _, err := run(op, false, true); errors.Is(err, buffer.ErrReadOnly) != (edited || insert) {
			t.Errorf("操作 %s: 編集を禁止したバッファでの誤り = %v, 本文を変えるかインサートモードへ移る = %v", op.ID, err, edited || insert)
		}
	}
}

// モーションと、本文を変えない操作は、宣言したとおりに、ジャンプリストへの記録と、閉じた範囲を開くことを行う。
// 期待する動作は、宣言でなく、Vim 9.1 の :help jump-motions と、Neovim 0.12.5 の 'foldopen' の既定（検索、%、横の移動、単語と段落の移動、
// アンドゥで開き、j、k、gg、G で開かない）から決めた一覧である。どの行も閉じた範囲に入れ、操作の後のカーソルの行が閉じたままかを見る。
//
// req: FR-467, FR-468
func TestMotionTraitsMatch(t *testing.T) {
	jumps := map[string]bool{
		"file-start": true, "file-end": true, "search-forward": true, "search-backward": true, "search-next": true, "search-prev": true,
		"match-pair": true, "paragraph-prev": true, "paragraph-next": true,
	}
	keepsClosed := map[string]bool{
		"down": true, "up": true, "display-down": true, "display-up": true, "file-start": true, "file-end": true,
		"match-pair": true, // 下の本文では、同じ行の括弧へ移る
	}
	// opens は、性質で閉じた範囲を開く、対象を取らない操作である。
	// opensItself は、本文を変えず、性質でなく操作の中で開くものである（範囲を開く操作と、範囲の一部の文字を対象にする操作）。
	opens := map[string]bool{"undo": true, "redo": true, "jump-older": true, "jump-newer": true}
	opensItself := map[string]bool{
		"fold-toggle": true, "fold-open": true, "fold-open-recursive": true, "fold-open-all": true, "yank-to-line-end": true, "visual": true,
	}
	run := func(op operation, text string) (jumped int, closed bool, err error) {
		s := setup(t, text)
		nav := &traitsNav{}
		s.Navigator = nav
		s.Viewport = &fakeViewport{rows: 4}
		feedKeys(s, "xxu") // u と <C-r> が働く状態にする
		tb := &fold.Table{}
		n := s.buf.LineCount()
		var spans []fold.Span
		for l := 0; l+2 <= n; l += 2 {
			spans = append(spans, fold.Span{Start: l, End: l + 2})
		}
		tb.Set("x", spans, n)
		tb.CloseAll()
		s.Folds = func() *fold.Table { return tb }
		s.lastFind = target.Find{Char: 'o'}
		s.last.Pattern = pattern.Pattern{Text: "oo"}
		nav.jumps = 0
		cmd := editcmd.Command{Kind: editcmd.KindAction, Action: editcmd.Ref{ID: op.ID}, Count: 1, Mode: op.NextMode}
		if op.Kind == editcmd.OpMotion {
			cmd = editcmd.Command{Kind: editcmd.KindMotion, Count: 1, Target: editcmd.Target{
				Kind: editcmd.TargetMotion, Ref: editcmd.Ref{ID: op.ID}, Char: 'o', Pattern: "oo",
			}}
		}
		err = s.Execute(cmd).Err
		_, closed = tb.ClosedAt(s.Cursor().Line)
		return nav.jumps, closed, err
	}
	const text = "a oo (b) oo c\na oo (b) oo c\na oo (b) oo c\na oo (b) oo c\na oo| (b) oo c\na oo (b) oo c\na oo (b) oo c\na oo (b) oo c"
	for _, op := range operationRows() {
		// 性質の誤りは、実行の結果に出ないことがある（編集の前に自分で開く操作、閉じた範囲からはいつも別の行へ移る w など）ので、
		// 宣言を直に比べてから、実行の結果も確かめる。
		motion, rule := op.Kind == editcmd.OpMotion, editcmd.FoldKeep
		switch {
		case op.ID == "match-pair":
			rule = editcmd.FoldOpenOnLineChange
		case motion && !keepsClosed[op.ID] || opens[op.ID]:
			rule = editcmd.FoldOpen
		}
		if op.Traits.Fold != rule {
			t.Errorf("操作 %s: 性質 Fold = %d, want %d", op.ID, op.Traits.Fold, rule)
		}
		if !motion && (op.impl.action == nil || op.Traits.Edits != editcmd.EditsNone && !opens[op.ID]) {
			continue
		}
		jumped, closed, err := run(op, text)
		if motion && err != nil {
			t.Errorf("モーション %s: %v", op.ID, err)
		}
		if want := motion && jumps[op.ID]; jumped > 1 || (jumped == 1) != want {
			t.Errorf("操作 %s: ジャンプリストへの記録 = %d 回, want %v", op.ID, jumped, want)
		}
		if want := motion && keepsClosed[op.ID] || !motion && !opens[op.ID] && !opensItself[op.ID]; closed != want {
			t.Errorf("操作 %s: 閉じたまま = %v, want %v", op.ID, closed, want)
		}
	}
	// % は、別の行へ移ったときは開く。
	percent, _ := testOperations.lookup(editcmd.Ref{ID: "match-pair"})
	if _, closed, err := run(percent, "|((\na\nb\n)"); err != nil || closed {
		t.Errorf("別の行へ移った %%: 閉じたまま = %v, err = %v", closed, err)
	}
}

// 行の全体に働くオペレーター（>、<、gc、J、gJ）は、閉じた範囲の一部だけが掛かる文字単位の範囲を、閉じた範囲の全体に広げる。
// ほかのオペレーターは、範囲を広げずに、閉じた範囲を開く。
//
// req: FR-469
func TestLineOperators(t *testing.T) {
	lines := map[string]bool{"indent": true, "dedent": true, "comment": true, "join": true, "join-keep-spaces": true}
	for _, op := range operationRows() {
		if op.impl.operator == nil {
			continue
		}
		s, tb := foldState()
		tb.CloseAll()
		rg := s.foldRegion(
			editcmd.Command{Kind: editcmd.KindOperator, Operator: editcmd.Ref{ID: op.ID}},
			region{start: pos(2, 1), r: buffer.Range{Start: pos(2, 1), End: pos(2, 3)}, endLine: 2},
		)
		_, closed := tb.ClosedAt(2)
		if want := lines[op.ID]; rg.linewise != want || closed != want {
			t.Errorf("オペレーター %s: 行単位に広げた = %v, 閉じたまま = %v, want %v", op.ID, rg.linewise, closed, want)
		}
	}
}

// traitsMouse は、いつも本文の 3 行目を指す Mouse である。本文の上の出来事で呼ばれないメソッドは持たない。
type traitsMouse struct{ Mouse }

func (traitsMouse) Target(bool) MouseTarget { return MouseTarget{Kind: MouseText, Line: 2, Col: 1} }
func (traitsMouse) Wheel(bool) bool         { return false }

// traitsNav は、ジャンプリストへの記録を数え、<C-o> と <C-i> の移動を、カーソルの位置へ行う Navigator である。
// obtain があれば、do で、そのバッファの先頭に文字を入れる（相手の内容での置き換えの代わり）。
type traitsNav struct {
	recordNav
	jumps  int
	obtain *buffer.Buffer
}

func (n *traitsNav) MarkJump(buffer.Position) { n.jumps++ }

func (n *traitsNav) Navigate(a ex.Action, cursor buffer.Position) (buffer.Position, bool, error) {
	if a.Kind == ex.ActionDiff && a.Diff == ex.DiffObtain && n.obtain != nil {
		_, err := n.obtain.Apply(buffer.Transaction{BaseVersion: n.obtain.Version(), Edits: []buffer.Edit{{Text: "x"}}})
		return cursor, false, err
	}
	return cursor, a.Kind == ex.ActionJump, nil
}

// runWholeLine は、Ex の行 line を、呼び出し側の動作がすべて成り立つものとして終わりまで実行し、最後の結果と、求められた動作を返す。
func runWholeLine(s *State, line string) (Result, []ex.Action) {
	res := s.ExecuteCommandLine(line)
	acts := res.Actions
	for res.Err == nil && res.Line != nil && res.Line.More() {
		res = s.ContinueLine(res.Line)
		acts = append(acts, res.Actions...)
	}
	return res, acts
}

// Ex コマンドから呼ぶ操作は、本文を変えるものでも、左のコマンドの後に実行し、右のコマンドは、操作の後の本文とカーソルで実行する。
// 操作が失敗したら、右のコマンドは実行しない。編集は行の 1 単位で戻り、編集を禁止したバッファでは断る。
//
// req: FR-07, FR-08, FR-85
func TestExOperationEdits(t *testing.T) {
	write := ex.Action{Kind: ex.ActionWrite}
	op := func(id string) ex.Result {
		return ex.Result{Actions: []ex.Action{{Kind: ex.ActionOperation, Operation: editcmd.Ref{ID: id}}}}
	}
	s := setup(t, "|abc\ndef")
	s.begin(nil)
	s.applyExResult(newExLine(""), op("delete-char"), nil)
	if res := s.take(); res.Err != nil || s.buf.Text() != "bc\ndef" || s.dot != nil {
		t.Errorf("x に当たる操作: err = %v, text = %q, dot = %+v", res.Err, s.buf.Text(), s.dot)
	}
	s.buf.SetReadOnly(true)
	s.begin(nil)
	s.applyExResult(newExLine(""), op("delete-char"), nil)
	if res := s.take(); !errors.Is(res.Err, buffer.ErrReadOnly) {
		t.Errorf("編集を禁止したバッファ: err = %v", res.Err)
	}

	// 動作を挟んだ行の編集は、1 回の u で戻る。間にほかの編集が入れば、別の単位になる。
	s = setup(t, "|abc\ndef")
	if res, acts := runWholeLine(s, "s/a/X/|w|2s/d/Y/"); res.Err != nil || !reflect.DeepEqual(acts, []ex.Action{write}) || s.buf.Text() != "Xbc\nYef" {
		t.Fatalf("行: err = %v, actions = %+v, text = %q", res.Err, acts, s.buf.Text())
	}
	feedKeys(s, "u")
	if got := s.buf.Text(); got != "abc\ndef" {
		t.Errorf("u の後: text = %q", got)
	}
	res := s.ExecuteCommandLine("s/a/X/|w|2s/d/Y/")
	if _, err := s.buf.Apply(buffer.Transaction{BaseVersion: s.buf.Version(), Edits: []buffer.Edit{{Text: "-"}}}); err != nil {
		t.Fatal(err)
	}
	s.ContinueLine(res.Line)
	feedKeys(s, "u")
	if got := s.buf.Text(); got != "-Xbc\ndef" {
		t.Errorf("間に編集が入った行の u の後: text = %q", got)
	}
}

// 行の残りは、動作を待つ間に別の client の操作で直前の検索のパターンが替わっても、止めたときのパターンを使う。
// 行をまたぐ削除は、履歴の 1 件にまとめる。
//
// req: FR-08, FR-58
func TestContinueLineKeepsValues(t *testing.T) {
	a, b := setup(t, "|foo bar\n2\n3"), setup(t, "|bar")
	b.Attach(a.Shared)
	res := a.ExecuteCommandLine("/foo/|w|s//X/|2d|w|2d")
	feedKeys(b, "/bar<CR>")
	for res.Err == nil && res.Line != nil && res.Line.More() {
		res = a.ContinueLine(res.Line)
	}
	if got := a.buf.Text(); res.Err != nil || got != "X bar" {
		t.Errorf("text = %q, err = %v, want 止めたときのパターンでの置き換え", got, res.Err)
	}
	if n := len(a.Registers().List()); n != 1 {
		t.Errorf("レジスターと履歴 = %d 件, want 1", n)
	}
}

// Ex コマンドから呼んだ操作は、キーから呼んだときと同じ実装で動き、同じ行のほかの Ex コマンドの動作と、打った順に並ぶ。
// ドットリピートには記録しない。マクロの再生でも、その場で動作を行う。
//
// req: FR-453
func TestExOperation(t *testing.T) {
	suspend := ex.Action{Kind: ex.ActionSuspend}
	write := ex.Action{Kind: ex.ActionWrite}
	for _, tt := range []struct {
		line string
		want []ex.Action
	}{
		{"suspend", []ex.Action{suspend}},
		{"sus!", []ex.Action{suspend}},
		{"stop", []ex.Action{suspend}},
		{"st!", []ex.Action{suspend}},
		{"w|suspend", []ex.Action{write, suspend}},
		{"suspend|w", []ex.Action{suspend, write}},
	} {
		s := setup(t, "|abc")
		s.buf.SetReadOnly(true)
		if res, acts := runWholeLine(s, tt.line); res.Err != nil || !reflect.DeepEqual(acts, tt.want) {
			t.Errorf(":%s: actions = %+v, err = %v, want %+v", tt.line, acts, res.Err, tt.want)
		}
	}

	s := setup(t, "|abc")
	feedKeys(s, "rxl:suspend<CR>.")
	if got, want := s.buf.Text(), "xxc"; got != want {
		t.Errorf(":suspend の後の .: text = %q, want %q", got, want)
	}

	s = setup(t, "|abc")
	nav := &recordNav{}
	s.Navigator = nav
	s.registers.Set('a', Register{Text: ":w|suspend\rx"})
	res := feedKeys(s, "@a")
	if last := res[len(res)-1]; last.Err != nil || len(last.Actions) != 0 || !reflect.DeepEqual(nav.got, [][]ex.Action{{write}, {suspend}}) {
		t.Errorf("再生の中の :w|suspend: actions = %+v, err = %v, RunActions = %+v", last.Actions, last.Err, nav.got)
	}

	// 表に無い操作と、文字か対象を取る操作を指すのはプログラムの誤りで、実行せずに失敗として返す。
	for _, id := range []string{"", "no-such-operation", "replace-char", "delete", "insert"} {
		s = setup(t, "|abc")
		s.applyExResult(newExLine(""), ex.Result{Actions: []ex.Action{{Kind: ex.ActionOperation, Operation: editcmd.Ref{ID: id}}}}, nil)
		if res := s.take(); !errors.Is(res.Err, ErrFailed) || len(res.Actions) != 0 || s.buf.Text() != "abc" {
			t.Errorf("呼べない操作 %q: actions = %+v, err = %v, text = %q", id, res.Actions, res.Err, s.buf.Text())
		}
	}
}
