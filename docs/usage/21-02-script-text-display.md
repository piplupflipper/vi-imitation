### 色と仮想テキストを出す

範囲に色を付けるには `SetDecorations` を、本文に無い文字列（仮想テキスト）を出すには `SetVirtualTexts` を使う（拡張機能 API の 0.19.0 から）。
どちらもバッファ全体の一覧を毎回送り、同じ拡張機能とバッファの前の一覧を置き換える。
空の一覧を送ると、色と仮想テキストは消える。

色は、次の `Style` と `Attr` のどちらか、または両方で付ける。
両方を書くと、`Style` の色の上に `Attr` の色を重ねる。

- `Style` は、色を付ける対象の名前である。「見た目の設定」の表の名前を書く
- `Attr` は、直接付ける色である。`ext.TextAttr` の `Fg`、`Bg`、`Sp` に `"#rrggbb"` を書き、`Bold` などで飾りを付ける

仮想テキストの置き方（`Placement`）は、次の表から選ぶ。
それぞれ、Neovim の `nvim_buf_set_extmark` の `virt_text_pos` と同じ働きをする。

| 置き方 | 働き | 用途の例 |
|---|---|---|
| `ext.VirtualTextInline` | 位置の文字の前に挿入し、後ろの本文を右へずらす | インレイヒント |
| `ext.VirtualTextEOL` | 行末の後ろに 1 列空けて出す | 行末の注記 |
| `ext.VirtualTextOverlay` | 位置の文字の上に、本文をずらさずに重ねる | 行頭の空白の上の罫線 |

`ext.VirtualTextInline` では、カーソルは仮想テキストの上に止まらず、`j` と `k` の列は仮想テキストの列も数える。
`ext.VirtualTextEOL` と `ext.VirtualTextOverlay` の仮想テキストは、画面の右の端で切る。

仮想テキストの位置は、診断と同じく、送った後の編集に合わせて本体がずらす。

次の例のコマンド `vtdemo.show` は、仮想テキストと色を次のとおりに出す。
宣言ファイルは「スクリプトの拡張機能」の例と同じ形で、`id` と `args` とコマンドの ID を替える。

- `:=` の前に、インレイヒント `: int` を出す
- `//` で始まる行の行末に、注記を出す
- 4 つの空白で始まる行の先頭に、罫線を出す
- `#rrggbb` の文字の範囲を、その色で塗る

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

バッファの範囲を画面に出さないようにするには、`SetConceals` を使う（拡張機能 API の 0.31.0 から）。
隠した文字は描かずに、後ろの本文を左へ詰める。
この動作は、Neovim の extmark の `conceal` に `""` を付け、`conceallevel` を 3 にしたときと同じである。

1 つの範囲は、1 行の中に収める。
バッファ全体の一覧を毎回送り、空の一覧を送ると、隠すのをやめる。
範囲の代わりに記号を出したいときは、範囲の始まりの位置に `inline` の仮想テキストを置く。

隠すのは編集の画面だけで、ポップアップとプレビューの中には素の本文を出す。
インサートモードの間も、隠したままにする。
インサートモードの窓で素の本文を見せたい拡張機能は、一覧の `HideModes` に `ext.ModeInsert` を書く（拡張機能 API の 0.32.0 から）。
`HideModes` の動作は、下の「インサートモードの窓で描かない」にある。

位置の数え方とカーソルの移動では、隠した文字を次のとおりに扱う。

- 行の折り返し、`gj` と `gk`、タブ文字の幅、ルーラーの列、マウスで押した位置は、隠した後の見た目で数える。Neovim は、隠した文字も折り返しの幅に数える
- ノーマルモードとビジュアルモードの移動は、隠した文字の上に止まらない。`h`、`l`、`w`、`W`、`e`、`E`、`b`、`B` は、移動先が隠れていれば同じ動作を繰り返す。ほかの移動と、`x`、`dw`、`.`、`p`、`u` などの編集の後は、動いた向きの見える文字へ移す
- `dw` や `cw` のようなオペレーターの後の移動は、隠した文字も本文の文字として数える

拡張機能が範囲を後から送ったとき、カーソルが隠した文字の上にあれば、本体はカーソルを後ろの見える文字へ移す。
後ろに見える文字が無ければ、前の見える文字へ移す。
ファイルを開いた直後、`:N`、`G`、検索で移った先、`u` で戻した行では、範囲が後から届く。
モードごとの動作は、次のとおりである。

- ビジュアルモードでは、選択の両端を移す
- コマンドラインモードの間に届いたら、ノーマルモードへ戻ってから移す
- インサートモードを抜けた位置のカーソルは、抜けてからカーソルが動くかバッファが変わるまでの間に範囲が届いても動かさない。`zz` や `:w` を挟んでも動かさない
- ビジュアルモードを抜けた後に届いたら、`gv` で選び直すときに選択の端を移す

インサートモードを抜けた位置のカーソルが隠した文字の上にあるとき、画面のカーソルは後ろの見える文字（無ければ行末）に描くが、`a`、`i`、`x` は実際の位置を対象にする。
この動作は Neovim と同じである。
たとえば、行末の `**bold**` を閉じる `*` の上で `a` を打つと、文字は強調の後ろに入る。

`gv` で選び直すときは、ビジュアルモードを抜けたときに見えていた端を、選択の内側へだけ移す。

- 始まりは選択の中の最初の見える文字へ、終わりは最後の見える文字へ移す
- 行をまたぐ選択では、次の行と前の行の文字と、選択の中の改行も選択の中として探し、選択の外へは広げない
- 行単位の選択（`V`）では、選ぶ行を変えず、端の列だけをその行の中の見える文字へ移す
- 抜けたときにもう隠していた端は移さない。`va[` で選んだ、隠した `[` がこれに当たる
- markdown の描画を切った間（`:markdown.render.toggle`）に選んだ範囲も、描画を入れた後の `gv` で同じく移す
- 選択の中に見える文字が 1 つも無いときだけ、選択を見える 1 文字にする。その文字は、カーソルが隠した文字の上にあるときに範囲が届いて移る先（後ろの見える文字、無ければ前）である

次のキーは、画面を描かずに続けて解釈する。

- マクロの再生（回数付きの再生を含む）
- `keymap` に割り当てたキーの列
- 画面を描く前に打ったキー。`:9998<CR>x`、`Gx`、`9997jx`、`:9998<CR>.` を続けて打つ場合や、離れた行の `dd` を `gg` の後に `ux` で戻して続けて消す場合などである

その間に、まだ範囲の届いていない行へ移ると、本体はその行の文字を隠していないものとして扱う。
markdown の描画では、窓とその上下の描く範囲の外の行がこれに当たる。
このため、後で画面に描くと隠れる記号を書き換えることがある。
マクロでは、記録のときに範囲が届いてから打ったキーと違う文字を対象にすることがある（[Vim との違い](vim-differences.md)）。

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
render-markdown.nvim がインサートモードの間だけ素の Markdown を見せるのと同じ表示を、拡張機能との往復を待たずに作れる。

インサートモードの窓では、その一覧を描かない。
行の折り返しと列の数え方にも数えず、カーソルを隠した文字に置かない規則にも使わない。
`HideModes` を書いていない一覧（ほかの拡張機能の構文の色など）は、インサートモードでも描く。

本体は一覧を消さずに保持し、インサートモードの間の編集でも位置をずらす。
範囲の色の位置も、仮想テキストと同じくずらす。
インサートモードを抜けた窓は、一覧を送り直すのを待たずに、保持している一覧で描く。
インサートモードの間も編集のたびに一覧を送り直すと、抜けた瞬間の表示が本文と合う。

窓のモードは、窓に出しているバッファのモードである。
ポップアップの入力の行で打っている間も、下のバッファは素の本文にならない。

`HideModes` に書けるのは `ext.ModeInsert` だけである。
ほかの名前を書いた一覧は、本体が通知の全体を捨てる。
`SetDecorations` と `SetConceals` は、送る前に誤りを返す。

拡張機能 API が 0.32.0 より古い本体は、`HideModes` を読まずに捨て、インサートモードでも描く。
`InitializeEvent` の `APIVersion` を `ext.VersionLess` で比べ、古い本体では、インサートモードの窓（`OnWindowChange` の `Mode`）がある間は空の一覧を送る形に代える。

```go
hide := []ext.Mode{}
if !ext.VersionLess(apiVersion, "0.32.0") {
	hide = []ext.Mode{ext.ModeInsert}
}
err := s.SetConceals(ext.ConcealSetParams{Buffer: b.ID(), Version: b.Version(), Conceals: cs, HideModes: hide})
```

### 行の塊を折り返さずに描く

行を折り返す窓（`lineWrap.enabled` が真）の中で、指定した行の塊だけを折り返さずに描くには、`SetNoWraps` を使う（拡張機能 API の 0.34.0 から）。
幅に収まらない表を、罫線の列をそろえたまま横にずらして見せるときに使う。

1 つの塊は、最初の行（`StartLine`）と最後の行の次の行（`EndLine`）で書く。
バッファ全体の一覧を毎回送り、空の一覧を送ると、塊の行も折り返す。

塊の行の描き方と横の位置は、次のとおりである。

- 塊の行は、折り返さない窓の行と同じく 1 つの見た目の行に描き、右の端で切る。仮想テキスト、隠した範囲、色も同じく描く
- 塊の行は、同じ窓ではどれも同じ横の位置から描き、そろって横にずれる。塊の外の行は折り返す
- カーソルが塊の行にあれば、横の位置は、折り返さない窓の横のスクロールと同じく、`scroll.sideMargin` の余白を残してカーソルを見せる規則で動く
- カーソルが塊を出ても、横の位置は保つ
- 塊の中の空の行（罫線を仮想テキストで描いた行など）にカーソルがあるときも、横の位置は動かさず、カーソルを本文の 0 列目に描く
- 塊の行の上でマウスの横のホイールを回すと、その塊だけを `mouse.scrollColumns` の列だけ送る
- 塊の行の上の `j`、`k`、`gj`、`gk`、スクロール、マウスで押した位置は、塊の行の高さを 1 とし、塊の左の端から数えた見た目の列で数える。ルーラーの列は、行の先頭からの列である
- 左右に切れていることを示す記号（Vim の `listchars` の `extends` と `precedes`）は描かない
- 本体がどこまで横にずらしたかは、拡張機能へ知らせない

一覧は、次のとおりに扱う。

- 重なる塊は、つないで 1 つの塊として扱う。隣り合うだけの塊は別の塊である
- 一覧を送り直したときは、前の一覧の重なる塊の横の位置を引き継ぐ。編集のたびに送り直しても、横の位置は左の端へ戻らない
- `HideModes` に `ext.ModeInsert` を書くと、インサートモードの窓では塊の行も折り返す（上の「インサートモードの窓で描かない」）
- 行を折り返さない窓では、窓の全体が横にスクロールし、一覧は使わない

拡張機能 API が 0.34.0 より古い本体は、一覧を対応していない通知として捨て、塊の行も折り返す。
`InitializeEvent` の `APIVersion` を `ext.VersionLess` で比べ、古い本体では折り返されても崩れない形で描く。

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
