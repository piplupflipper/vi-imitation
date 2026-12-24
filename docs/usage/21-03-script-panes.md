### ペインへ書き足す

ペイン（`OpenPane`）や中央のポップアップに開いたテキストの部品の末尾へは、`AppendView` で書き足せる（拡張機能 API の 0.20.0 から）。
部品の全体を送り直さずに、書き足すテキストだけを送る。
ペインのカーソルが最後の行にあれば、書き足すたびに最後の行へ追従し、`k` や `gg` で上の行へ動かしている間は、見ている行を動かさない。`G` で最後の行へ戻すと、また追従する。
1 つの部品が持つ行は 10000 行までで、超えたら古い行から捨てる。

利用者が閉じたペインを開き直したときに中身を戻すには、`server.NewTextLog` で作る写しを使う。
写しの `Append` で書き足すと、ペインが開いている間はペインへ送り、閉じている間は写しにだけ足す。
`Open` に、受け取った部品をペインに開いてその ID を返す関数を渡すと、閉じる前の中身と閉じている間に書き足した中身でペインを開き直す。
閉じた知らせ（`view/closed`）で写しをペインから外すのは `Server` が行うので、スクリプトの側で書かなくてよい。
`Open` は本体の応答を待つので、コマンドのハンドラーの中からは `go` で別の goroutine を起こして呼ぶ。

```go
tl := server.NewTextLog(s)
s.Command("log.show", func(_ context.Context, _ *server.Buffer, _ *ext.CommandExecuteParams) (ext.CommandExecuteResult, error) {
	go func() {
		_ = tl.Open(func(c ext.ViewComponent) (ext.ViewID, error) {
			c.Title = "log"
			res, err := s.OpenPane(context.Background(), ext.PaneOpenParams{Component: c, Direction: ext.PaneDown})
			return res.View, err
		}, "")
	}()
	return ext.CommandExecuteResult{OK: true}, nil
})
// どの goroutine からでも書き足せる。色の名前を渡すと、書き足したテキストの全体にその色を付ける。
_ = tl.Append("built\n", "")
_ = tl.Append("error: x\n", "diagnostic.error")
```

### 出力と入力の行の組を出す

書き足す出力と 1 行の入力の行を組にした部品（`ext.ViewConsole`）は、REPL やチャットの欄のように、打った入力を送り、返事を出力に書き足す画面に使う（拡張機能 API の 0.22.0 から）。
ペイン（`OpenPane`）にも中央のポップアップにも開ける。`OpenPopup` で開くと、`Placement` に依らず中央に出る。

本体は、上に出力を、最後の行に前置き（`Prompt`）と入力の行を出し、入力の行をインサートモードにして開く。
利用者が入力の行で `<CR>` を打つと、中身を `view/select`（`OnView` の `ViewSelected`。`Item` が中身）で知らせ、入力の行を空にする。空の中身でも知らせる。
送ったときは、出力を上へ動かして読み返していても、出力を末尾へ戻して返事が見えるようにする。
入力の行は 1 行で、貼り付けた改行は空白になる。
`<Up>` と `<Down>`（ノーマルモードでは `k` と `j` も）で、送った中身の履歴をたどれる。
たどり方はコマンドラインの履歴と同じで、入力の行に打った文字列で始まる履歴だけが出て、最も新しい履歴の次は打った行に戻る。呼び出した行を直すと、次は直した後の行で始まる履歴を探す。
`keymap` で `j` と `k` に操作の ID（`display-down` など）を割り当てていてもたどれる。`"k": "gk"` のようにキーの列へ展開する割り当てでは、`k` と `j` ではたどれないので、`<Up>` と `<Down>` を使う。
インサートモードの `<BS>`、`<Del>`、`<Left>`、`<Right>`、`<Home>`、`<End>`、`<C-w>`、`<C-u>` で入力の行を直せる（`AskInput` の問いの入力と同じく、結合文字は前の文字と一緒に 1 文字として扱う）。
`<Esc>` でノーマルモードへ戻っても閉じない。
ノーマルモードの `<C-w>w` で出力へ移ると、`k`、`/`、`y` などで出力を読み返せ、もう一度 `<C-w>w` で入力の行へ戻る。
[マウス](#マウス)を使っていれば、ホイールで出力を送り、クリックで出力と入力の行の間を移れる。
中央のポップアップはノーマルモードの `<Esc>` で、ペインは `:q` か端末多重化ソフトの操作で閉じる。
出力へは `AppendView` で書き足し、書き足しても、打ちかけの入力の行の中身、カーソル、モードは変わらない。
`UpdateView` は出力と前置きだけを置き換え、入力の行と履歴は変えない。

閉じた後に開き直して出力と履歴を戻すには、`server.NewConsoleLog` で作る写しを使う（使い方は `server.NewTextLog` と同じ）。
履歴は本体が閉じたら捨てるので、受けた中身を `ext.AppendConsoleHistory` で積んでおき、`Open` に渡す関数の中で部品の `History` に入れる。
次の例は、打った文字列をそのまま出力へ返すコマンド `echo.open` である。

```go
log := server.NewConsoleLog(s, "> ")
var mu sync.Mutex
var history []string
s.OnView(func(_ context.Context, e *server.ViewEvent) {
	view, _, ok := log.Attached()
	if e.Kind != server.ViewSelected || !ok || e.View != view {
		return
	}
	mu.Lock()
	history = ext.AppendConsoleHistory(history, e.Item)
	mu.Unlock()
	_ = log.Append("> "+e.Item+"\n", "comment")
	_ = log.Append(e.Item+"\n", "")
})
s.Command("echo.open", func(_ context.Context, _ *server.Buffer, _ *ext.CommandExecuteParams) (ext.CommandExecuteResult, error) {
	go func() {
		_ = log.Open(func(c ext.ViewComponent) (ext.ViewID, error) {
			c.Title = "echo"
			mu.Lock()
			c.History = append([]string(nil), history...)
			mu.Unlock()
			res, err := s.OpenPane(context.Background(), ext.PaneOpenParams{Component: c, Direction: ext.PaneDown, Size: 30, Focus: true})
			return res.View, err
		}, "")
	}()
	return ext.CommandExecuteResult{OK: true}, nil
})
```

#### 入力の行の補完

部品の `Complete` を `true` にして開いた組は、入力の行を拡張機能が返す候補で補う（拡張機能 API の 0.24.0 から）。
デバッガーの REPL で、式の続き（`obj.` の後の属性の名前など）を補うのに使う。
`Complete` は開くとき（`OpenPane`、`OpenPopup`、切り替えの部品の新しい子）だけ読み、`UpdateView` では変わらない。
`Complete` の無い組は今までどおりで、`<Tab>` はタブ文字として入る。

本体は、インサートモードで入力の行を打つたびに、入力の行の中身とカーソルの位置を `console/complete` で問い合わせ、返った候補を入力の行の上の一覧に出す。
カーソルの前が空白か入力の行の先頭なら問い合わせず、一覧を閉じる。
一覧の行の数の上限（`completionMenu.height`）と、選んだ候補と打った語の色は、コマンドラインの補完と同じである。
選んでいない候補は、組の窓と見分けられるように、本文と同じ色で描く。
選んでいる候補は、色に加えて、左の列の `>` でも示す。
キーは次のとおりである（オーナーの nvim の blink.cmp の設定に合わせた。`<C-y>` は blink.cmp の preset の `enter` に無いが、Vim の補完の一覧と同じく受ける）。

| キー（インサートモード） | 一覧を出しているとき | 一覧を出していないとき |
|---|---|---|
| `<C-n>`、`<Tab>`、`<Down>` | 次の候補を選ぶ（最初は何も選んでいない） | 補完では扱わない（`<Tab>` はタブ文字、`<Down>` は履歴） |
| `<C-p>`、`<S-Tab>`、`<Up>` | 前の候補を選ぶ | 補完では扱わない（`<Up>` は履歴） |
| `<C-Space>`（端末からは `<C-@>` として届く） | 補完では扱わない | 問い合わせて一覧を出す |
| `<CR>` | 選んだ候補を入れる。選んでいなければ一覧を閉じて送る | 送る |
| `<C-y>` | 選んだ候補を入れる。選んでいなければ一覧を閉じる | 補完では扱わない |
| `<C-e>` | 一覧を閉じる | 答えを待っていれば取り消す（後から一覧を出さない） |
| `<Esc>` | 一覧を閉じてノーマルモードへ戻る | ノーマルモードへ戻る |

問い合わせは、答えを待たずにキーの処理を続ける。
答えを待つ間に打ち足した文字は、前の答えの候補を絞り込んで出し続け、次の答えで置き換える。
選んだ候補は、打ち足した後も次の答えの後も、同じ候補が残っていれば選んだままにする（答えの届く時機で `<CR>` の結果が変わらない）。
本体は、入力の行が変わるたびに前の問い合わせを取り消し（`$/cancel`）、最後に送った問い合わせの答えだけを使う。

マクロとドットリピートには、一覧で選ぶキーと閉じるキーを記録せず、候補を入れたことを入れた文字列として記録する（置き換えた範囲を消す `<BS>` と `<Del>` と、入れた文字のキーの列）。
再生では問い合わせず、一覧も出さず、記録した文字列を入れる。
このため、利用者が設定の `keymap` でインサートモードの `<BS>` か `<Del>` の割り当てを変えていると、候補を入れたときの消し方もその割り当てに従う。
記録の `<BS>` と `<Del>` は、入力の行の `<BS>` と `<Del>` と同じく、結合文字を前の文字と一緒にした 1 文字を 1 つで消す数にする。
カーソルの後ろまでを置き換えた候補は、マクロに `<Del>` を記録する。
そのマクロをレジスターから貼ると、`<Del>` は `<80>kD` と見える（[マクロの中の特殊キー](#マクロの中の特殊キー)）。書き直して取り込み直しても、`<Del>` として再生する。
端末多重化ソフトで別のペインへ移っても、一覧は出たまま残る（本体は端末のフォーカスの出入りを読まない）。戻って打てば今までどおり絞り込む。

拡張機能は、`Server.ConsoleComplete`（時間のかかる問い合わせ先へ問うなら `ConsoleCompleteAsync`）で答えを返す。
候補（`ext.ConsoleCompletionItem`）は、一覧に出す `Label`、入れる文字列 `Text`（空なら `Label`）、選んだときに置き換える入力の行の中のバイトの範囲 `Start` と `End`、省ける種類 `Kind`（一覧の項目の右に出る）を持つ。
`Start` はカーソル（`p.Cursor`）より後ろにできない。カーソルの前の語の一部だけを置き換えるなら、語の始まりを `Start` に、カーソルを `End` にする。
候補を求められないときは、誤りでなく `OK` を `false` にして返す。

```go
s.ConsoleComplete(func(_ context.Context, p *ext.ConsoleCompleteParams) (ext.ConsoleCompleteResult, error) {
	before := p.Text[:p.Cursor]
	start := strings.LastIndexAny(before, " .(") + 1
	res := ext.ConsoleCompleteResult{OK: true}
	for _, w := range []string{"append", "apply", "items"} {
		if strings.HasPrefix(w, before[start:]) {
			res.Items = append(res.Items, ext.ConsoleCompletionItem{Label: w, Start: start, End: p.Cursor, Kind: "method"})
		}
	}
	return res, nil
})
```

### 複数の子を見出しの行で切り替える

<!-- help-words: view.child-* -->

切り替えの部品（`ext.ViewSwitcher`）は、テキスト、一覧、木、出力と入力の行の組の部品を子として並べ、見出しの行で選んだ 1 つの子だけを出す（拡張機能 API の 0.23.0 から）。
デバッガーの区画（変数、スタック、REPL、出力）のように、1 つのペインに複数の画面を重ねて置くのに使う。
ペイン（`OpenPane`）にも中央のポップアップ（`OpenPopup` の `Placement` が `center`）にも開ける。

子（`ext.ViewChild`）は、部品の中で一意な `ID`、見出しの行に出す `Title`、子の部品の `Component` と、省ける `Key`（その子へ直に切り替えるノーマルモードの 1 つのキー。見出しの行に `[S]` の形で出る）を持つ。
部品の `Selected` で、開いたときに選ぶ子を指す（省けば最初の子）。
本体は子ごとに中身（カーソル、スクロール、木の開閉、入力の行と履歴）を持ち、子を切り替えても捨てない。

利用者は、部品の中のノーマルモードで、次のキーで子を切り替える。

| キー | 操作の ID | 働き |
|---|---|---|
| `]v` | `view.child-next` | 次の子へ。回数の数だけ進み、最後の次は最初へ回る |
| `[v` | `view.child-prev` | 前の子へ。回数の数だけ戻り、最初の前は最後へ回る |
| `]V` | `view.child-last` | 最後の子へ |
| `[V` | `view.child-first` | 最初の子へ |
| 子の `Key` | - | その子へ |

見出しの行の子の名前をマウスで押しても切り替わる。
出力と入力の行の組の子では、出力と入力の行のどちらのノーマルモードでも切り替えのキーが効く。
組の子は入力の行のノーマルモードで始まり（`i` などで打ち始める）、切り替え直したときは、最後にいた出力か入力の行へノーマルモードで戻る。子を離れるときに、インサートモードとビジュアルモードは終わる。
利用者が切り替えると、`view/childSelect`（`OnView` の `ViewChildSelected`。`Child` が選んだ子）で知らせる。
見えていない子の中身は、この知らせを受けてから作ってもよい。

子の中身は、`UpdateView` と `AppendView` の `Child` に子の ID を入れて、その子だけを置き換えるか書き足す。見えていない子にも当たり、切り替えたときに最新の中身が出る。
`Child` を書かない `UpdateView` は部品の全体を置き換え、同じ ID の子は状態を保ったまま中身を替え、無くなった子を捨てる。`Selected` を書けばその子を選ぶ（このときは `view/childSelect` を送らない）。
全体の置き換えは、書き足した出力も送った中身で置き換えるので、選ぶ子だけを替えるときは `SelectViewChild(view, child)` を使う。子の中身（書き足した出力、打ちかけの入力）は変わらず、`view/childSelect` も送らない。
子の中で起きた知らせ（`ViewSelected`、`ViewKey`、`ViewExpanded`、`ViewInputChanged`）は、`Child` に子の ID が入る。
写し（`server.NewTextLog`、`server.NewConsoleLog`）を子に結びつけるときは、`Open` の 2 つ目の引数か `Rebind(view, child)` に子の ID を渡す。

宣言ファイルの `contributes.popupKeys` の項目に `children`（子の ID の列）を書くと、その子を出しているときだけキーが効く（書かない項目は、その拡張機能のどの部品でも効く）。
同じキーを子ごとに別の働きにできる。
`action` に `view.child-next`、`view.child-prev`、`view.child-first`、`view.child-last` を書くと、拡張機能を呼ばずに子を切り替える。
`popupKeys` は部品の中で本体の既定のキーより先に効くので、次のように書くと、部品の中の `<Tab>` と `<S-Tab>` が子の切り替えになり、エディタの側の `<Tab>` と `<S-Tab>` はタブの移動のままである。
子を切り替える `action` の項目は回数（`3<Tab>`）の数だけ進む。ほかの項目に回数を付けると、今までどおり回数とキーは本体の既定のキーとして働く。

```jsonc
"popupKeys": [
  { "id": "dap.next", "keys": "<Tab>", "action": "view.child-next", "children": ["scopes", "threads", "repl"] },
  { "id": "dap.prev", "keys": "<S-Tab>", "action": "view.child-prev", "children": ["scopes", "threads", "repl"] },
  { "id": "dap.remove", "keys": "d", "children": ["watches"] }
]
```

`children` を書かない `<Tab>` の項目は、その拡張機能のどの部品でも効き、切り替えの部品でない部品では何もしない（タブの移動にもならない）。
古い本体は `switcher` の部品を開けないので、`initialize` の `apiVersion` を `ext.VersionLess` で比べてから使う。
