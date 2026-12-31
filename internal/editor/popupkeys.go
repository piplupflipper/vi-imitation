package editor

import (
	"slices"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/internal/buffer"
	"github.com/piplupflipper/vi-imitation/internal/command"
	"github.com/piplupflipper/vi-imitation/internal/editcmd"
	"github.com/piplupflipper/vi-imitation/internal/input"
)

// この節は、フォーカスのあるポップアップのキーの処理である。

// popupStateKey は、バッファ bs の State の KeyHook である（command.State.KeyHook）。
// bs が読み込んでいる client のフォーカスのあるポップアップのバッファなら、キー k をポップアップの操作として扱えれば扱い（floatKey）、
// true を返す。State がキーを解釈する前に呼ぶので、扱ったキーもマクロに記録され、再生でも同じく扱う（PR #242 のレビューの必須 1）。
// ポップアップを閉じてキーを受けるバッファが替わったら command.ErrBufferSwitched を返し、再生の残りを移った先で続けさせる。
func (e *Editor) popupStateKey(bs *bufferState, k editcmd.Key, insert bool) (bool, []editcmd.Key, error) {
	bs.settleSnippets()
	if insert && e.insertCompleteKey(bs, k) {
		// インサートモードの補完のキー（insertcomplete.go。FR-423）。一覧を出していないときに扱うキーは、insertCompleteKey の doc にある。
		return true, nil, nil
	}
	if insert && e.snippetKey(bs, k) {
		// スニペットの入力位置を移る <Tab> と <S-Tab> など（snippetsession.go。FR-495）。入力位置が残っていなければ扱わない。
		return true, nil, nil
	}
	f := e.float
	_, regPending := bs.state.PendingRegister()
	if f != nil && f.focused && f.preview.bs == bs && f.preview.focus {
		// プレビューのバッファでは、ノーマルモードの <Esc> でフォーカスを一覧へ戻す。ほかのキーは通常のキーである（FR-149、FR-71）。
		// "a の後の <Esc> は、通常のキーとして " と名前を捨てる。
		if insert || k != editcmd.Esc || regPending {
			return false, nil, nil
		}
		e.leavePreview(f)
		return true, nil, command.ErrBufferSwitched
	}
	if f != nil && f.focused && f.con != nil && f.con.out == bs {
		// 書き足すテキストと入力の行の組の出力（フォーカスを移したとき。FR-274）。
		done, held := e.consoleOutputKey(f, k, insert)
		switch {
		case !done:
			return false, held, nil
		case e.cur != bs:
			return true, nil, command.ErrBufferSwitched
		}
		return true, nil, f.takeKeyErr()
	}
	if f == nil || !f.focused || f.bs != bs {
		return false, nil, nil
	}
	done, held := e.floatKey(f, k, insert)
	if !done {
		return false, held, nil
	}
	// 再生中のファインダーの <CR>（finderreplay.go）は、閉じてバッファが替わっても、待ち（ErrQueryPending）か送れなかった誤りを返す。
	// 続きは、待ちが終わった後に keyReplayAnswered が替わった先のバッファで再生する。
	if err := f.takeKeyErr(); err != nil {
		return true, nil, err
	}
	if e.cur != bs {
		return true, nil, command.ErrBufferSwitched
	}
	return true, nil, nil
}

// takeKeyErr は、popupKey が残した操作の失敗（keyErr）を返して消す。
func (f *floatState) takeKeyErr() error {
	err := f.keyErr
	f.keyErr = nil
	return err
}

// floatKey は、フォーカスのあるポップアップ f で、キー k をポップアップの操作として扱えれば扱い、true を返す。
// popupKeys の列の途中で当たらなかったら、預かっていたキーを 2 つ目の戻り値で返す（popupKey）。
// State がノーマルモードでキーの列の途中でないときか、インサートモードのときに呼ばれる（popupStateKey）。
//
// キーを見る順は、"a の後のキー、部品の種類ごとのキー（floatPart.keyFirst）、インサートモードならプレビューのスクロール、
// ノーマルモードなら contributes.popupKeys、ヘルプのキー、閉じるキー（<Esc>、q）、部品の種類ごとの残りのキー（floatPart.keyLast）
// である。次に、扱うキーを挙げる。ファインダーと組のほかのキーは、finderKey と consoleKey の doc にある。
//
//   - contributes.popupKeys のキー（拡張機能のポップアップの、ノーマルモード）: 持ち主へ view/key を送る（FR-69）
//   - ノーマルモードの <Esc>: ポップアップを閉じる（FR-68）
//   - ヘルプとキーの一覧（closeOnQ）のノーマルモードの q: <Esc> と同じく閉じる（FR-457）。マクロを記録している間は扱わず、
//     今までどおり記録を終える。このため、記録したマクロの中に閉じる q は入らない。q を含む列をレジスターへ書いて再生したときは、
//     打ったときと同じく閉じ、残りを閉じた先で続ける。fq や "q や 3q の q は、State がキーの列の途中なのでここへ来ない
//     （ヘルプでは 3 を helpKey が預かり、続く q と一緒に State へ返す）
//   - ヘルプのノーマルモードの <CR>、<C-]>、<C-o>、<C-i>、<Tab>、<S-Tab> と、その前の回数: ヘルプの中の移動（helpKey。FR-460）
//   - 一覧と木のノーマルモードの <CR>: カーソルの行の項目を選ぶ。木で子を持つ項目なら開閉する
//   - 入力の行のノーマルモードかインサートモードの <CR>: 中身を選んだものとして知らせる
//   - 書き足すテキストと入力の行の組の入力の行の、ノーマルモードの <Up>、<Down>、k、j: 入力の履歴をたどる（consoleNormalKey。FR-471）
//
// req: FR-68, FR-457
func (e *Editor) floatKey(f *floatState, k editcmd.Key, insert bool) (bool, []editcmd.Key) {
	if _, ok := f.bs.state.PendingRegister(); ok {
		// "a の後は、popupKeys のキーだけを引く（FR-315）。<Esc>、<CR> などは通常のキーとして " と名前に続けて解釈する。
		if f.ext == "" {
			return false, nil
		}
		return e.popupKey(f, k, f.bs.state)
	}
	if done, held := f.kind.part().keyFirst(e, f, k, insert); done || len(held) > 0 {
		return done, held
	}
	if insert {
		// プレビューのスクロール（<S-Down> など。FR-159）。インサートモードの State は提供者へ振り分ける操作を実行しないので、ここで引く。
		return e.previewInsertKey(f, k), nil
	}
	if f.ext != "" {
		done, held := e.popupKey(f, k, f.bs.state)
		if done || len(held) > 0 {
			return done, held
		}
	}
	if f.help != nil {
		if done, held := e.helpKey(f, k); done || len(held) > 0 {
			return done, held
		}
	}
	switch {
	case k == editcmd.Esc && !f.pane:
		// ペインの部品は <Esc> で閉じない（端末多重化ソフトでペインを閉じるか、:q で閉じる。component.go）。
		e.closeFloat(true)
		return true, nil
	case k == editcmd.Rune('q') && f.closeOnQ && f.bs.state.Recording() == 0:
		e.closeFloat(true)
		return true, nil
	}
	return f.kind.part().keyLast(e, f, k), nil
}

// midKeys は、部品 f が popupKeys の列か回数の途中である（次のキーを popupKey が続きとして見る）かを返す。
func (f *floatState) midKeys() bool { return len(f.pending) > 0 || len(f.count) > 0 }

// selectKey は、キー k が <CR> なら、部品 f のカーソルの行の項目か、入力の行の中身を選び（selectFloat）、true を返す。
func (e *Editor) selectKey(f *floatState, k editcmd.Key) bool {
	if k != editcmd.Special(editcmd.CodeEnter) {
		return false
	}
	e.selectFloat(f)
	return true
}

// ファインダーの一覧のカーソルを動かすキー（fzf の既定の割り当てに合わせた。仮）。
var (
	finderNextKeys = editcmd.MustParseKeys("<C-n><C-j><Down>")
	finderPrevKeys = editcmd.MustParseKeys("<C-p><C-k><Up>")
)

// finderKey は、ファインダー f のキー k を、ノーマルモードとインサートモードのどちらでも次のとおりに扱い、扱ったら true を返す（FR-106）。
// キーを受けるのは入力の行のバッファで、一覧のカーソルはこのキーだけで動かす（入力の行の編集を妨げないため）。
//
//   - <C-n>、<C-j>、<Down>: 一覧の次の項目へ。<C-p>、<C-k>、<Up>: 前の項目へ（端で止まる）
//   - <CR>: 一覧のカーソルの項目を選ぶ（view/select）
//   - インサートモードの <Esc>: 閉じる（fzf と同じく 1 回で閉じる。ノーマルモードの <Esc> は floatKey が閉じる）
//
// req: FR-106
func (e *Editor) finderKey(f *floatState, k editcmd.Key, insert bool) bool {
	switch {
	case slices.Contains(finderNextKeys, k):
		e.moveFinderCursor(f, 1)
	case slices.Contains(finderPrevKeys, k):
		e.moveFinderCursor(f, -1)
	case k == editcmd.Special(editcmd.CodeEnter):
		// 一覧がまだ今の入力に答えていなければ（打ってすぐの <CR>、マクロの再生）、答えた一覧が届いてから選ぶ（finderUpdate）。
		// 届く前の一覧の項目を選ぶと、記録したときと違う項目を選ぶためである（PR #249 のレビューの必須 2）。
		e.notifyInputChange(f)
		replaying := f.ext != "" && f.bs.state.Replaying()
		if replaying {
			// 再生中は、選んで拡張機能が処理し終えるまで再生を止める（finderreplay.go。#676）。止めないと、続くキーが
			// 答えた一覧の届く前の入力の行に入るか、拡張機能が開く前の位置で働く。再生でなければ待たない。
			f.keyErr = e.startSelectReplay(f)
		}
		// 再生中は、今の入力に答えていても、拡張機能がまだ候補を足している途中の一覧なら（空でなくても）、足し終えるのを待つ。
		// 途中の一覧の項目を選ぶと、足し終えた後の並びと違う項目を選びうるためである（PR #694 の再レビューの推奨 2）。
		if f.listSeq < f.inputSeq || (replaying && f.listLoading) {
			f.pendingSelect = true
			break
		}
		e.selectFloat(f)
	case k == editcmd.Esc && insert:
		e.closeFloat(true)
	default:
		return false
	}
	return true
}

// inputLineKey は、ファインダーと 1 行の入力の部品 f の入力の行で、インサートモードの <C-w> と <C-u> に、前の単語と行の先頭までを
// 消す操作（insert.delete-prev-word、insert.delete-to-line-start）を実行し、true を返す。
// 本体のインサートモードには 2 つの操作の既定のキーが無いので、: のコマンドラインと同じキーを、入力の行には既定で持たせる。
// 設定の keymap のインサートモードにそのキーの割り当てがあれば扱わず、割り当てた操作を使わせる。
//
// req: FR-527
func (e *Editor) inputLineKey(f *floatState, k editcmd.Key) bool {
	var id string
	switch k {
	case consoleCtrlW:
		id = "insert.delete-prev-word"
	case consoleCtrlU:
		id = "insert.delete-to-line-start"
	default:
		return false
	}
	if _, bound := e.keymap.Lookup(input.MapInsert, []editcmd.Key{k}); bound {
		return false
	}
	f.bs.state.RunInsertAction(id)
	return true
}

// moveFinderCursor は、ファインダー f の一覧のカーソルを d 行動かす。一覧の範囲で止める。
func (e *Editor) moveFinderCursor(f *floatState, d int) {
	n := len(f.rows)
	if n == 0 {
		return
	}
	line := min(max(f.list.state.Cursor().Line+d, 0), n-1)
	f.list.state.SetCursor(buffer.Position{Line: line})
}

// popupKey は、拡張機能のポップアップ f で、k までのキーの列が持ち主の contributes.popupKeys のキーに当たれば view/key を送る（FR-69）。
// action が select のキーなら、view/key を送らずに <CR> と同じく選ぶ（selectFloat。FR-105）。
// キーの列の途中なら覚えて true を返す。当たらなければ、覚えていたキーを held で返す。State は held を通常のキーとして解釈してから
// k を解釈する（command.State.KeyHook。Vim のマッピングの途中で当たらなかったキーと同じ扱い。PR #242 の再レビューの必須）。
// このため、g で始まる popupKeys（gx）を宣言しても、gg は先頭へ移る。
//
// 切り替えの部品（FR-269）では、キーの列の途中でなければ、先に子の直に切り替えるキー（ext.ViewChild.Key）を引く（childKey）。
// children を並べた項目は、その子を出しているときだけ引き、切り替えの部品でない部品では引かない（FR-271）。
// action が子を切り替える操作（ext.PopupKeyChildNext など）のキーは、拡張機能を呼ばずに子を切り替える（切り替えの部品でなければ何もしない）。
// view/key の Child には、キーを打ったときに出していた子の ID を入れる。
// テキストの部品（切り替えの部品のテキストの子を含む）では、view/key の Cursor に、打った時点のカーソルの位置を元の Text の行で入れ、
// Seq に、その中身を置いた view/update の Seq を入れる（FR-412）。
// 子を切り替える action の項目がある部品では、回数の数字を預かり（floatState.count）、子を切り替える action のキーなら回数の数だけ進む。
// ほかのキーなら預かった数字を held で State へ返し、回数とキーを今までどおり本体の既定のキーとして解釈させる（子のキーも回数を読まない）。
//
// st は、キーを解釈している State である。st がレジスターの名前だけを待ち終えた後（"a。command.State.PendingRegister）なら、
// view/key を送る項目だけを引き、当たったら名前を st から受け取って view/key の Register に入れる（FR-315）。
// 子を直に切り替えるキー、回数、子を切り替える action、select の action は、名前を付けても引かずに held で State へ返す
// （"a の後の通常のキーとして解釈する）。名前が FR-50 で使えないものなら、view/key を送らずに E354 を出す（本体の y と同じ）。
//
// req: FR-69, FR-269, FR-271, FR-315, FR-412
func (e *Editor) popupKey(f *floatState, k editcmd.Key, st *command.State) (bool, []editcmd.Key) {
	_, regPending := st.PendingRegister()
	if !regPending && len(f.count) == 0 && e.childKey(f, k) {
		return true, nil
	}
	keys := e.popupKeys[f.ext]
	if len(keys) == 0 {
		return false, nil
	}
	if !regPending && len(f.pending) == 0 && isCountKey(k, len(f.count) > 0) && hasChildAction(keys, f.child) {
		// 回数（3<Tab> の 3）。State に渡すと、続くキーが KeyHook を通らずに本体の既定のキー（<Tab> のタブの移動）に落ちるので、
		// ここで預かる。続くキーが子を切り替える action なら回数の数だけ進み、そうでなければ回数を State へ返す（popupKeyCount）。
		f.count = append(f.count, k)
		return true, nil
	}
	seq := append(slices.Clone(f.pending), k)
	prefix := false
	for _, pk := range keys {
		if len(pk.children) > 0 && !slices.Contains(pk.children, f.child) {
			continue
		}
		if regPending && (pk.child != "" || pk.selects) {
			continue
		}
		switch {
		case slices.Equal(pk.keys, seq) && pk.child != "":
			// 子を切り替える action（DAP の <Tab> と <S-Tab>）。拡張機能を呼ばない。回数があれば、その数だけ進む（nvim-dap-view の count1）。
			n := popupKeyCount(f.count)
			f.pending, f.count = nil, nil
			e.moveChild(f, pk.child, n)
			return true, nil
		case slices.Equal(pk.keys, seq) && len(f.count) > 0:
			// 回数を付けたほかの popupKeys は、今までどおり、回数とキーを本体の既定のキーとして解釈させる（預かった回数を返す）。
			held := slices.Concat(f.count, f.pending)
			f.pending, f.count = nil, nil
			return false, held
		case slices.Equal(pk.keys, seq) && pk.selects:
			// action が select のキー（ファイラの l）は、<CR> と同じく選ぶか開閉する（ext.PopupKeySelect。FR-105）。
			f.pending = nil
			if f.kind == floatFinder {
				e.finderKey(f, editcmd.Special(editcmd.CodeEnter), false)
			} else {
				e.selectFloat(f)
			}
			return true, nil
		case slices.Equal(pk.keys, seq):
			f.pending = nil
			p := ext.ViewKeyParams{View: ext.ViewID(f.id), ID: pk.id, Child: f.child}
			if regPending {
				name := st.TakeRegister()
				if err := command.CheckRegister(name); err != nil {
					f.keyErr = err // popupStateKey が操作の失敗として State へ返す（マクロの再生も止まる）
					return true, nil
				}
				p.Register = string(name)
			}
			switch f.kind {
			case floatInput, floatConsole:
				p.Item = f.bs.buf.Line(0)
			case floatFinder:
				p.Item, p.Input = floatItem(f), f.bs.buf.Line(0)
			case floatText:
				// テキストの部品では、打った時点のカーソルの行と行の中のバイトを、元の Text の行で知らせ、その中身を置いた
				// view/update の Seq を添える（FR-412）。切り替えの部品の子なら、f.bs と f.seq は出している子のものである。
				// 分割したペインのキーも enterPane で f を出してから来るので、同じ位置を読む。
				// 元の Text に当たる行が無い（Markdown の部品で本体が置いた空の行など）なら、どちらも省く。
				p.Item = floatItem(f)
				c := f.bs.state.Cursor()
				if line, ok := f.textSourceLine(c.Line); ok {
					p.Cursor, p.Seq = &ext.Position{Line: line, Byte: c.Byte}, f.seq
				}
			case floatList, floatTree:
				p.Item = floatItem(f)
			}
			p.Origin = e.noteKeyOrigin()
			if pk.sync && st.Replaying() {
				// 再生中の Sync のキーは、応答を待ってから次のキーへ進む（keysync.go。FR-19、FR-315）。
				f.keyErr = e.sendKeyReplay(f, pk.id, p)
				return true, nil
			}
			e.notifyView(f, ext.MethodViewKey, p)
			return true, nil
		case hasKeyPrefix(pk.keys, seq):
			prefix = true
		}
	}
	if prefix {
		f.pending = seq
		return true, nil
	}
	held := slices.Concat(f.count, f.pending)
	f.pending, f.count = nil, nil
	return false, held
}

// isCountKey は、k がノーマルモードの回数の数字かを返す。started（既に回数の数字を預かっている）でなければ、0 は回数でない（行頭への移動）。
func isCountKey(k editcmd.Key, started bool) bool {
	if k.Code != editcmd.CodeRune || k.Mod != 0 || k.Rune < '0' || k.Rune > '9' {
		return false
	}
	return started || k.Rune != '0'
}

// popupKeyCount は、預かった回数の数字 count の値を返す。無ければ 1 である。
func popupKeyCount(count []editcmd.Key) int {
	n := 0
	for _, k := range count {
		n = min(n*10+int(k.Rune-'0'), 1_000_000)
	}
	return max(n, 1)
}

// hasChildAction は、popupKeys の項目 keys に、子 child で効く、子を切り替える action の項目があるかを返す。
// 回数を預かる（popupKey）のは、この項目がある部品の中だけにし、ほかの部品では回数を今までどおり State に渡す。
func hasChildAction(keys []popupKeyBinding, child string) bool {
	return slices.ContainsFunc(keys, func(pk popupKeyBinding) bool {
		return pk.child != "" && (len(pk.children) == 0 || slices.Contains(pk.children, child))
	})
}
