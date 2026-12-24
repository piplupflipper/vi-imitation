### 色と仮想テキストを出す

範囲に色を付けるのは `SetDecorations`、本文に無い文字列（仮想テキスト）を出すのは `SetVirtualTexts` である（拡張機能 API の 0.19.0 から）。
どちらもバッファ全体の一覧を毎回送り、同じ拡張機能とバッファの前の一覧を置き換える。空の一覧で消える。
色は、色を付ける対象の名前（`Style`。「見た目の設定」の表の名前）と、直に付ける色（`Attr`。`ext.TextAttr` の `Fg`、`Bg`、`Sp` の `"#rrggbb"` と、`Bold` などの飾り）のどちらか、または両方で付ける。両方なら名前の色の上に直の色を重ねる。

仮想テキストの置き方（`Placement`）は次の 3 つで、Neovim の `nvim_buf_set_extmark` の `virt_text_pos` と同じ働きをする。

| 置き方 | 働き |
|---|---|
| `ext.VirtualTextInline` | 位置の文字の前に差し込み、後ろの本文を右へずらす（インレイヒント）。カーソルは仮想テキストの上に止まらず、`j` と `k` の列は仮想テキストの列も数える |
| `ext.VirtualTextEOL` | 行末の後ろに 1 列空けて出す（行末の注記）。画面の右の端で切る |
| `ext.VirtualTextOverlay` | 位置の文字の上に、本文をずらさずに重ねる（行頭の空白の上の罫線）。画面の右の端で切る |

仮想テキストの位置は、送った後の編集に合わせて本体がずらす（診断と同じ）。
次の例は、`:=` の前にインレイヒント `: int` を、`//` で始まる行の行末に注記を、4 つの空白で始まる行の先頭に罫線を出し、`#rrggbb` の文字の範囲をその色で塗るコマンド `vtdemo.show` である（宣言ファイルは「スクリプトの拡張機能」の例と同じ形で、`id` と `args` とコマンドの ID を替える）。

```go
s.Command("vtdemo.show", func(_ context.Context, b *server.Buffer, p *ext.CommandExecuteParams) (ext.CommandExecuteResult, error) {
	var vts []ext.VirtualText
	var decs []ext.Decoration
	hint := &ext.TextAttr{Fg: "#8b80a8", Italic: true}
	for i := 0; i < b.LineCount(); i++ {
		line := b.Line(i)
		if j := strings.Index(line, " :="); j >= 0 {
			vts = append(vts, ext.VirtualText{Position: ext.Position{Line: i, Byte: j}, Placement: ext.VirtualTextInline,
				Chunks: []ext.VirtualTextChunk{{Text: ": int", Attr: hint}}})
		}
		if strings.HasPrefix(line, "//") {
			vts = append(vts, ext.VirtualText{Position: ext.Position{Line: i, Byte: len(line)}, Placement: ext.VirtualTextEOL,
				Chunks: []ext.VirtualTextChunk{{Text: "eol note", Style: "comment"}}})
		}
		if strings.HasPrefix(line, "    ") {
			vts = append(vts, ext.VirtualText{Position: ext.Position{Line: i, Byte: 0}, Placement: ext.VirtualTextOverlay,
				Chunks: []ext.VirtualTextChunk{{Text: "│", Attr: &ext.TextAttr{Fg: "#ff8800"}}}})
		}
		for k := 0; k+7 <= len(line); k++ {
			if line[k] == '#' && ext.IsHexColor(line[k:k+7]) {
				decs = append(decs, ext.Decoration{Range: ext.Range{Start: ext.Position{Line: i, Byte: k}, End: ext.Position{Line: i, Byte: k + 7}},
					Attr: &ext.TextAttr{Bg: line[k : k+7]}})
			}
		}
	}
	if err := s.SetVirtualTexts(ext.VirtualTextSetParams{Buffer: b.ID(), Version: b.Version(), VirtualTexts: vts}); err != nil {
		return ext.CommandExecuteResult{}, err
	}
	if err := s.SetDecorations(ext.DecorationSetParams{Buffer: b.ID(), Version: b.Version(), Decorations: decs}); err != nil {
		return ext.CommandExecuteResult{}, err
	}
	return ext.CommandExecuteResult{OK: true}, nil
})
```

### 範囲を隠す

バッファの範囲を画面に出さないようにするのは `SetConceals` である（拡張機能 API の 0.31.0 から）。
Neovim の extmark の `conceal` に `""` を付け、`conceallevel` を 3 にしたときと同じく、隠した文字を描かずに後ろの本文を左へ詰める。
1 つの範囲は 1 行の中だけで、バッファ全体の一覧を毎回送る。空の一覧で、隠すのをやめる。
範囲の代わりに記号を出したいときは、範囲の始まりの位置に `inline` の仮想テキストを置く。

隠した文字の扱いは次のとおりである。

- 行の折り返し、`gj` と `gk`、タブ文字の幅、ルーラーの列、マウスで押した位置は、隠した後の見た目で数える（Neovim は隠した文字も折り返しの幅に数える）
- ノーマルモードとビジュアルモードの移動は、隠した文字の上に着地しない。`h`、`l`、`w`、`W`、`e`、`E`、`b`、`B` は、着地点が隠れていれば同じ動作を繰り返し、ほかの移動と、`x`、`dw`、`.`、`p`、`u` などの編集の後は、動いた向きの見える文字へ移す
- 拡張機能が範囲を後から送ったとき（ファイルを開いた直後、`:N`、`G`、検索で移った先、`u` で戻した行）、カーソルが隠した文字の上にあれば、後ろの見える文字（無ければ前）へ移す。ビジュアルモードでは選択の両端を移す。コマンドラインモードの間に届いたら、ノーマルモードへ戻ってから移す。ビジュアルモードを抜けた後に届いたら、`gv` で選び直すときに、抜けたときには見えていた端を選択の内側へだけ移す。始まりは選択の中の最初の見える文字へ、終わりは最後の見える文字へ移し、行をまたぐ選択では次の行と前の行の文字と選択の中の改行も選択の中として探し、選択の外へは広げない。行単位の選択（`V`）は選ぶ行を変えず、端の列だけをその行の中の見える文字へ移す（`va[` で選んだ隠した `[` のように、抜けたときにもう隠していた端は移さない）。markdown の描画を切った間（`:markdown.render.toggle`）に選んだ範囲も、入れた後の `gv` で同じく移す。選択の中に見える文字が 1 つも無いときだけ、選択を見える 1 文字にし、その文字は、カーソルが隠した文字の上にあるときに範囲が届いて移る先（後ろの見える文字、無ければ前）にする
- マクロの再生（回数付きの再生を含む）、keymap に割り当てたキーの列、画面を描く前に打ち込んだキー（`:9998<CR>x`、`Gx`、`9997jx`、`:9998<CR>.` を続けて打つ、離れた行の `dd` を `gg` の後に `ux` で戻して続けて消すなど）は、画面を描かずにキーを続けて解釈する。その間にまだ範囲の届いていない行（markdown の描画では、窓とその上下の描く範囲の外の行）へ移ると、その行の文字は隠していないものとして働き、後で画面に描くと隠れる記号を書き換えることがある。マクロでは、記録のときに範囲が届いてから打ったキーと違う文字に働くことがある（[Vim との違い](vim-differences.md)）
- ただし、インサートモードを抜けた位置のカーソルは、抜けてからカーソルが動くかバッファが変わるまでの間に範囲が届いても動かさない（`zz` や `:w` を挟んでも動かさない）。画面のカーソルは後ろの見える文字（無ければ行末）に描くが、`a`、`i`、`x` は実際の位置に働く（Neovim と同じ。行末の `**bold**` の閉じの `*` の上の `a` は、強調の後ろに入る）
- `dw` や `cw` のようなオペレーターの後の移動は、隠した文字も本文の文字として数える
- インサートモードの間も隠したままにする。インサートモードの窓では素の本文を見せたい拡張機能は、一覧の `HideModes` に `ext.ModeInsert` を書く（拡張機能 API の 0.32.0 から。下の「インサートモードの窓で描かない」）
- 隠すのは編集の画面だけで、ポップアップとプレビューの中には素の本文を出す

次の例は、markdown のリンク `[text](url)` の `[` と `](url)` を隠すコマンド `conceal.links` である。

```go
link := regexp.MustCompile(`\[([^\]]*)\]\([^)]*\)`)
s.Command("conceal.links", func(_ context.Context, b *server.Buffer, _ *ext.CommandExecuteParams) (ext.CommandExecuteResult, error) {
	var cs []ext.Conceal
	for i := 0; i < b.LineCount(); i++ {
		for _, m := range link.FindAllStringSubmatchIndex(b.Line(i), -1) {
			// m[0] は [ の位置、m[3] は ] の位置、m[1] は ) の後ろの位置である。
			cs = append(cs,
				ext.Conceal{Range: ext.Range{Start: ext.Position{Line: i, Byte: m[0]}, End: ext.Position{Line: i, Byte: m[0] + 1}}},
				ext.Conceal{Range: ext.Range{Start: ext.Position{Line: i, Byte: m[3]}, End: ext.Position{Line: i, Byte: m[1]}}})
		}
	}
	if err := s.SetConceals(ext.ConcealSetParams{Buffer: b.ID(), Version: b.Version(), Conceals: cs}); err != nil {
		return ext.CommandExecuteResult{}, err
	}
	return ext.CommandExecuteResult{OK: true}, nil
})
```

### インサートモードの窓で描かない

範囲の色（`SetDecorations`）、仮想テキスト（`SetVirtualTexts`）、隠した範囲（`SetConceals`）の一覧ごとに、`HideModes` に `ext.ModeInsert` を書くと、本体はインサートモードの窓ではその一覧を無いものとして扱う（拡張機能 API の 0.32.0 から）。
render-markdown.nvim がインサートモードの間だけ素の Markdown を見せるのと同じ見え方を、拡張機能との往復を待たずに作るためのものである。

- インサートモードの窓では、その一覧を描かず、行の折り返しと列の数え方にも数えず、カーソルを隠した文字に置かない規則にも使わない。書いていない一覧（ほかの拡張機能の構文の色など）は、インサートモードでもこれまでどおり描く
- 一覧は消さずに持ち、インサートモードの間の編集でも位置をずらす（範囲の色も、仮想テキストと同じくずらす）。インサートモードを抜けた窓は、一覧を送り直すのを待たずに、持っている一覧で描く。インサートモードの間も、編集のたびに一覧を送り直すと、抜けた瞬間の見え方が本文と合う
- 窓のモードは、窓に出しているバッファのモードである。ポップアップの入力の行で打っている間は、下のバッファを素にしない
- `HideModes` に書けるのは `ext.ModeInsert` だけである。ほかの名前を書いた一覧は、本体が通知の全体を捨てる（`SetDecorations` と `SetConceals` は、送る前に誤りを返す）
- 拡張機能 API が 0.32.0 より古い本体は `HideModes` を読まずに捨て、インサートモードでも描く。`InitializeEvent` の `APIVersion` を `ext.VersionLess` で比べ、古い本体では、インサートモードの窓（`OnWindowChange` の `Mode`）がある間は空の一覧を送る形に代える

```go
hide := []ext.Mode{}
if !ext.VersionLess(apiVersion, "0.32.0") {
	hide = []ext.Mode{ext.ModeInsert}
}
err := s.SetConceals(ext.ConcealSetParams{Buffer: b.ID(), Version: b.Version(), Conceals: cs, HideModes: hide})
```

### 行の塊を折り返さずに描く

行を折り返す窓（`lineWrap.enabled` が真）の中で、指定した行の塊だけを折り返さずに描かせるのは `SetNoWraps` である（拡張機能 API の 0.34.0 から）。
幅に収まらない表を、罫線の列をそろえたまま横にずらして見せるためのものである。
1 つの塊は、最初の行（`StartLine`）と最後の行の次の行（`EndLine`）で書く。バッファ全体の一覧を毎回送り、空の一覧で、折り返さないのをやめる。

塊の行の扱いは次のとおりである。

- 塊の行は、折り返さない窓の行と同じく 1 つの見た目の行に描き、右の端で切る。仮想テキスト、隠した範囲、色も同じく描く
- 塊の行は、同じ窓ではどれも同じ横の位置から描き、そろって横にずれる。塊の外の行は、今までどおり折り返す
- 横の位置は、カーソルが塊の行にあれば、折り返さない窓の横のスクロールと同じ規則（`scroll.sideMargin` の余白を残してカーソルを見せる）で動く。カーソルが塊を出ても、位置は保つ。塊の中の空の行（罫線を仮想テキストで描いた行など）にカーソルがあるときも位置は動かさず、カーソルを本文の 0 列目に描く
- 塊の行の上でマウスの横のホイールを回すと、その塊だけを `mouse.scrollColumns` の列だけ送る
- 塊の行の上の `j`、`k`、`gj`、`gk`、スクロール、マウスで押した位置は、塊の行の高さを 1 とし、塊の左の端から数えた見た目の列で数える。ルーラーの列は、行の先頭からの列である
- 重なる塊は、つないで 1 つの塊として扱う。隣り合うだけの塊は別の塊である
- 一覧を送り直したときは、前の一覧の重なる塊の横の位置を引き継ぐ。編集のたびに送り直しても、横の位置は左の端へ戻らない
- `HideModes` に `ext.ModeInsert` を書くと、インサートモードの窓では塊の行も折り返す（上の「インサートモードの窓で描かない」）
- 行を折り返さない窓では、一覧は何もしない（窓の全体が横にスクロールする）
- 左右に切れていることを示す記号（Vim の `listchars` の `extends` と `precedes`）は描かない。本体がどこまで横にずらしたかは、拡張機能へ知らせない
- 拡張機能 API が 0.34.0 より古い本体は、知らない通知として捨て、塊の行も折り返す。`InitializeEvent` の `APIVersion` を `ext.VersionLess` で比べ、古い本体では折り返されても崩れない形で描く

次の例は、`|` で始まる行の続きを 1 つの塊にするコマンド `table.nowrap` である。

```go
s.Command("table.nowrap", func(_ context.Context, b *server.Buffer, _ *ext.CommandExecuteParams) (ext.CommandExecuteResult, error) {
	var rs []ext.NoWrapRegion
	for i := 0; i < b.LineCount(); i++ {
		if !strings.HasPrefix(b.Line(i), "|") {
			continue
		}
		start := i
		for i < b.LineCount() && strings.HasPrefix(b.Line(i), "|") {
			i++
		}
		rs = append(rs, ext.NoWrapRegion{StartLine: start, EndLine: i})
	}
	if err := s.SetNoWraps(ext.NoWrapSetParams{Buffer: b.ID(), Version: b.Version(), Regions: rs}); err != nil {
		return ext.CommandExecuteResult{}, err
	}
	return ext.CommandExecuteResult{OK: true}, nil
})
```
