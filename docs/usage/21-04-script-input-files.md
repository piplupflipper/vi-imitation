### 1 行の入力を聞く

利用者に 1 行の文字列を聞くには、`AskInput` を使う（拡張機能 API の 0.21.0 から）。
本体は、コマンドラインの行に、`Title` を前置きにして、`Default` を入力の初めの中身として出す。
設定 `commandLine.popup` が真なら、画面の上の枠に出す。
`Title` と `Default` に改行は入れられない。

利用者は、次のキーで編集し、`<CR>` で確定し、`<Esc>` か `<C-c>` で取り消す。

- `:` のコマンドラインと同じ、文字、`<Tab>`、`<BS>`、貼り付け
- `<Left>`、`<Right>`、`<Home>`、`<End>`、`<Del>`
- インサートモードと同じ `<C-w>`、`<C-u>`

`:` のコマンドラインには無い移動のキーがあるので、既定値の途中だけを直せる。
中身を消し切った後の `<BS>` では取り消さないので、空の文字列でも答えられる。
空の文字列の確定と取り消しは、結果の `Cancelled` で見分ける。

ペインの中のキー（`contributes.popupKeys`）から聞いたときは、端末多重化ソフトのペインにも問いが出る。

答えを待つ間に `ctx` を取り消すと、本体はすぐに問いを画面から消し、取り下げたことを利用者に知らせる。
利用者が問いに打ちかけていたなら、取り下げから 1 秒の間に打ち続けたキーを、`<Esc>` か `<CR>` まで捨てる。
打ち続けたキーを、バッファの編集にしないためである。

問いは `AskChoice` の問いと同じ列に並び、一度に 1 つずつ出る。
答えを受け取ってから、次の問い（`AskInput` か `AskChoice`）を続けて送ってよい。

利用者が 2 行の貼り付けや先打ちで、答えと一緒に次の答えを送ることがある。
本体は、答えの後に届いていたキーを短い間（0.3 秒）処理せずに取っておき、その間に届いた次の問いの入力にする。
このため、2 つ目の答えがバッファの編集になることは無い。
一覧（`OpenPane` と `OpenPopup` の一覧と木）で項目を選んだ後に聞く問いでも、同じくキーを取っておく。
間に次の問いが届かないか、拡張機能がファイルかペインを開いたら（`OpenEditor`、`OpenPane`）、取っておいたキーをふつうのキーとして処理する。
答えた後に手で打つキーは取っておかないので、遅れない。

答えのキーはマクロに記録されないので、マクロの再生中の操作（`Sync` が真のコマンド）からは聞かない。
`AskInput` は利用者の答えを待つので、コマンドのハンドラーの中からは `go` で別の goroutine を起動して呼ぶ。
古い本体は誤りを返すので、`initialize` の `apiVersion` を `ext.VersionLess` で比べてから使う。

```go
s.Command("greet.ask", func(_ context.Context, _ *server.Buffer, _ *ext.CommandExecuteParams) (ext.CommandExecuteResult, error) {
	go func() {
		res, err := s.AskInput(context.Background(), ext.InputAskParams{Title: "名前: ", Default: "world"})
		if err != nil || res.Cancelled {
			return
		}
		_ = s.ShowMessage(ext.MessageInfo, "hello, "+res.Value)
	}()
	return ext.CommandExecuteResult{OK: true}, nil
})
```

### レジスターへ入れる

本体のレジスターへテキストを入れるには、`SetRegisterAsync` を使う（拡張機能 API の 0.25.0 から）。
`Register` に名前（`a`〜`z`、`A`〜`Z`、`_`）を書けばそのレジスターへ、省けば無名のレジスターへ入れる。
`Linewise` を `true` にすると行単位、省くと文字単位で入る。
行単位の `Text` の最後の改行は、書いても書かなくてもよい。

入れ方は、名前を付けた `y` と同じである。
`"ay` のように名前付きのレジスターに書いて履歴にも積み、大文字の名前は追記し、`_` には何も書かない。
履歴の先頭が変わったら、設定 `registers.clipboard` に従って、ホストのクリップボードへも送る。

本体は、`y` と同じく、入れたことを知らせない。
履歴の 1 件の上限を超えた値と、クリップボードへ送るには大きすぎる値だけ、本体がメッセージの行に出す。
使えない名前では、本体が E354 をメッセージの行に出し、誤りを返す。

利用者が `"a` のように名前を付けてペインやポップアップの中のキー（`contributes.popupKeys`）を打つと、`OnView` の `ViewEvent` の `Register` にその名前が入る。
名前を付けなければ、`Register` は空である。
この値を `SetRegisterAsync` の `Register` に渡せば、利用者が指定したレジスターへ入れられる。
`ViewEvent` の `Origin`（キーの番号）も `Origin` に渡すと、本体はメッセージとクリップボードを、そのキーを打った client へ送る。

レジスターの中身は、`ListEditor` に `ext.ListRegisters` を渡して読む（リクエスト `editor/list`）。
結果の `Registers` には、`:registers` の一覧と同じ並びで、履歴の項目と、中身のある名前付きのレジスターが入る。
名前を指定して 1 つのレジスターを読むリクエストは無いので、結果の中から `Name` で探す。
`Name` は、名前付きのレジスターでは `a`〜`z` の小文字で、履歴の項目では空である。
`ViewEvent` の `Register` で受け取った名前が大文字なら、小文字に直して探す。
`ListEditor` は本体の応答を待つので、コマンドのハンドラーとフックの中からは `go` で別の goroutine を起動して呼ぶ。
ハンドラーとフックが受け取った `ctx` は渡さず、`context.Background()` などを渡す。

`SetRegisterAsync` は応答を待たずに戻る。
入れるものは、前の応答を待ってから次を送る形で、呼んだ順に 1 つずつ本体へ送る。
本体は届いた順に書くので、続けて入れるもの（`"ac` の後の `"Ac`）は、フックの中か、拡張機能が持つ 1 本の goroutine から順に呼ぶ。
入れるたびに `go` で goroutine を起動して呼ぶと、呼ぶ順が決まらず、続けて入れたものの順が入れ替わる。

応答を待ちたいときは `SetRegister` を使う。
`SetRegister` は、`SetRegisterAsync` と同じ列に積み、その応答を待つ。
フックの中からは呼べない。

JSON にして 64 MiB（本体が読む 1 件のメッセージの上限）に近い値は、送らずに `server.ErrRegisterTooLarge` を返す。

マクロとドットリピートの再生の中でも打たれるキーは、宣言ファイルの `popupKeys` の項目に `"sync": true` を書く。
再生中にそのキーを打つと、本体は `ViewEvent` の `Sync` を真にして知らせ、応答を待ってから次のキーへ進む。
たとえば `"azy<Esc>"ap` の `"ap` は、入れた後の `a` を貼る。
フックは `e.Defer()` で応答の関数を受け取り、入れる中身を `ext.ViewKeyResult` の `Register` に入れて返す。
このときは `SetRegisterAsync` で送らない。
応答しないと、本体は再生の期限でその位置の再生を止める。

```go
// manifest.json: "popupKeys": [{ "id": "hello.copy", "keys": "c", "sync": true }]
s.OnView(func(_ context.Context, e *server.ViewEvent) {
	if e.Kind != server.ViewKey || e.Key != "hello.copy" {
		return
	}
	p := ext.RegisterSetParams{Register: e.Register, Text: e.Item, Origin: e.Origin}
	if reply := e.Defer(); reply != nil {
		_ = reply(ext.ViewKeyResult{Register: &p}) // 再生中。後から（別の goroutine で）呼んでもよい
		return
	}
	_ = s.SetRegisterAsync(p, nil)
})
```

### ファイルをタブとして開く

ファイルかバッファを開くには、`OpenEditor` を使う（`editor/open`）。
`Focus` を `true` にするとタブにして移り、`false` にするとカーソルを移さずに開く。
`Focus` が `false` で、まだどのタブでもないファイルは、タブを増やさずに、画面に出さないバッファとして開く（FR-109）。
画面に出さないバッファは、`buffer/save` で書き出したらすぐ閉じる。

カーソルを移さずにタブとして足したいときは、`Tab` を `true` にする（拡張機能 API の 0.38.0 から、FR-394）。
タブは、`Focus` が `true` のときと同じ client の、カーソルのあるタブの右に入る。
カーソルのあるタブとフォーカスは替わらない。
既にどれかの client のタブのファイルは、タブを動かさずにそのバッファを返す。
画面に出さないバッファは、そのままタブにし、保存の後も閉じない。
`Focus` が `true` のときと `Peek` のときは、`Tab` を読まない。
コマンドの結果の `Open`（`ext.CommandExecuteResult.Open`）でも、`Tab` を同じく使える。

続けて開いたタブは、どれもカーソルのあるタブのすぐ右に入るので、後に開いたものほど左に並ぶ。
複数のファイルを、カーソルのあるタブの右に順に並べるときは、逆の順に開く。

```go
// paths[0] へ移り、その右に paths[1:] を順に並べる。
if _, err := s.OpenEditor(ctx, ext.EditorOpenParams{Path: paths[0], Focus: true}); err != nil {
	return err
}
for i := len(paths) - 1; i >= 1; i-- {
	if _, err := s.OpenEditor(ctx, ext.EditorOpenParams{Path: paths[i], Tab: true}); err != nil {
		return err
	}
}
```

拡張機能 API が 0.38.0 より古い本体は、`Tab` を読まずに捨て、まだ開いていないファイルを画面に出さないバッファにする。
`InitializeEvent` の `APIVersion` を `ext.VersionLess` で比べ、古い本体では送らない形に代える。

### テキストの部品の中のキーの位置

テキストの部品（`ext.ViewText`）の中で `contributes.popupKeys` のキーを打つと、`OnView` の `ViewKey` の `Cursor` に、打った時点のカーソルの位置が入る（拡張機能 API の 0.41.0 から、FR-412）。
図や表をテキストで描き、カーソルを置いた所の項目を `<CR>` で開くときに使う。

`Cursor` は、色の範囲（`Highlights` に書く `ext.Decoration` の `Range`）と同じく、次のとおりに数える。

- `Line` は、渡した `Text` を改行で分けた行を、0 から数えた番号である
- `Byte` は、行の先頭からのバイト数である。全角の文字も UTF-8 のバイトで数える
- カーソルは文字の先頭にあるので、`Byte` は、行末では最後の文字の先頭、空の行では 0 になる
- `Format` が `markdown` の部品は、本体がコードの囲みの行を除いて出すが、`Line` は除く前の `Text` の行である

`Cursor` は、分割したペイン（`OpenPane`）、中央のポップアップ、切り替えの部品のテキストの子のどれでも入る。
カーソルの近くのポップアップは、`Focus` を `true` にして開いたときだけ部品の中でキーを打てる。

次の所では、`Cursor` は `nil` である。

- `Text` に当たる行が無い所。囲みの行しか無いときに本体が置いた空の行と、`markdown` の部品へ書き足した行がこれに当たる
- 一覧、木、入力の行、ファインダー、出力と入力の行の組の部品

位置は、キーを打った時点に本体が出していた中身で数える。
`UpdateView` は本体の応答を待たないので、描き直しを送った直後に打たれたキー（先行入力、マクロの再生）は、描き直す前の中身の位置で届く。

どの中身の位置かは `ViewEvent.Seq` で見分ける。
本体は、`UpdateView` の `Seq` を中身の印として保持し、その中身の中で打ったキーの `Seq` に入れる。
開いたときの中身の `Seq` は 0 である。
描き直しが無いまま続けて打ったキーは、同じ `Seq` で届く。

描き直しを送るときは、次のとおりにする。

- 描き直すたびに、1 から増やす `Seq` を付けて送る
- View と `Seq` の組ごとに中身と位置の対応を残しておき、届いた `View` と `Seq` の組で対応を検索する

`Seq` は View ごとに数える。
開いたときの中身はどの View でも `Seq` が 0 なので、`Seq` だけで検索すると、別の View の対応と重なる。

一度 `Seq` を付けた View の描き直しには、必ず `Seq` を付ける。
`Seq` を付けない描き直しを適用すると、本体の保持する `Seq` は 0 に戻る。
すると、0 の対応を上書きし、その前後で打ったキーを見分けられなくなる。
`Seq` をいつも付けずに描き直すと、どの知らせも `Seq` が 0 になり、どの中身の位置かは見分けられない。

```go
// manifest.json: "popupKeys": [{ "id": "hello.open", "keys": "<CR>" }]
var (
	mu    sync.Mutex
	seq   = map[ext.ViewID]uint64{}                            // View ごとの、最後に付けた Seq
	drawn = map[ext.ViewID]map[uint64]map[ext.Position]string{} // View と Seq の組ごとの、位置から開くファイルへの対応
)

// opened は、開いた View の、開いたときの中身の対応 m を Seq 0 で覚える。
func opened(view ext.ViewID, m map[ext.Position]string) {
	mu.Lock()
	defer mu.Unlock()
	drawn[view] = map[uint64]map[ext.Position]string{0: m}
}

// redraw は、View の図を描き直す。対応 m を、その View の新しい Seq で覚えてから送る。
func redraw(s *server.Server, view ext.ViewID, text string, m map[ext.Position]string) {
	mu.Lock()
	seq[view]++
	n := seq[view]
	drawn[view][n] = m
	mu.Unlock()
	_ = s.UpdateView(ext.ViewUpdateParams{View: view, Seq: n, Component: ext.ViewComponent{Kind: ext.ViewText, Text: text}})
}

s.OnView(func(_ context.Context, e *server.ViewEvent) {
	if e.Kind == server.ViewClosed {
		mu.Lock()
		delete(seq, e.View)
		delete(drawn, e.View)
		mu.Unlock()
		return
	}
	if e.Kind != server.ViewKey || e.Key != "hello.open" || e.Cursor == nil {
		return // 古い本体（0.40.0 まで）は Cursor を送らない
	}
	mu.Lock()
	path, ok := drawn[e.View][e.Seq][*e.Cursor] // 位置を数えた中身の対応で引く（実際は、行とバイトの範囲で引く）
	mu.Unlock()
	if ok {
		// LeavePane は、分割したペインで打ったときに、開いたファイルのペインへフォーカスを移す（次の節）。
		go func() {
			_, _ = s.OpenEditor(context.Background(), ext.EditorOpenParams{Path: path, Focus: true, LeavePane: true})
		}()
	}
})
```

同じ View の古い `Seq` の対応は、その View の新しい `Seq` のキーが届いた後に捨ててよい。
別の View の対応は捨てない。

描き直した後のカーソルは、前と同じ行の同じバイトに置く。
その位置が全角の文字の途中なら文字の先頭へ、行が短くなっていれば最後の文字の先頭へ移す。

`AppendView` で書き足しても `Seq` は変わらない。
書き足した 1 行が上限（`ext.ViewTextMaxLineBytes`）を超えて次の行へ送られたときと、古い行を捨てたときは、本体の行で数える。
本体の行は、`server.TextLog` の複製の行と同じである。

### ペインの中のキーで開いたファイルへフォーカスを移す

分割したペイン（`OpenPane`）の一覧と木の項目を `<CR>` で選んだ後に `OpenEditor`（`Focus` が `true`）で開くと、本体は端末多重化ソフト（tmux、herdr、herdr app）のフォーカスを、部品のペインから、ファイルを開いた client のペインへ移す。
`contributes.popupKeys` のキー（`OnView` の `ViewKey`）の後に開いたときは、フォーカスは部品のペインに残る。
本体は、キーの後に届いた `OpenEditor` が、そのキーへの応答か、別の理由（デバッガーが止まった位置など）で開いたものかを見分けられないので、ペインで打ち続けている利用者からフォーカスを奪わないようにしている。

`popupKeys` のキーへの応答で開いたファイルへフォーカスを移したいときは、`EditorOpenParams` の `LeavePane` を `true` にする（拡張機能 API の 0.42.0 から、FR-413）。
前の節の例のように、テキストの部品に描いた図の中の名前を `<CR>` で開き、そのまま編集するときに使う。
`sync` を付けたキーをマクロの再生で打ったときも、同じく移る。
このとき、`ViewKey` の `Sync` は `true` で、`e.Defer()` で応答する。

本体がフォーカスを移すのは、項目を選んだ後の `OpenEditor` と同じく、次のすべてを満たすときだけである。
満たさなければ、ファイルは開くが、フォーカスは部品のペインに残る。

- その拡張機能への最後の操作が、分割したペインの中で打った `popupKeys` のキーである。中央のポップアップ（`OpenPopup`、端末多重化ソフトの外で `OpenPane` が代わりに出すもの）のキーでは移さない
- キーの後の、その拡張機能からの最初の `OpenEditor` である。1 つのキーで 2 つのファイルを開くと、移るのは最初の 1 つだけである
- キーの後に、利用者がどの client でもキーを打っていない。マクロの再生の中の続きのキーは数えない
- キーから 1 秒の内に届いた。待ちの長い処理（言語サーバーへの問い合わせなど）の後に開くと移らない
- 端末多重化ソフトのアクティブなペインが、まだ部品のペインである。キーを打たずに別の window へ移った利用者を引き戻さないためである
- `Focus` が `true` で、そのキーを打った client のタブに開いた。別の client のタブのファイルなら、`LeavePane` に依らず、その client のペインへフォーカスが移る

本体は、その `OpenEditor` がキーへの応答かを見分けない。
上の条件を満たせば、キーと関係の無い理由（コマンドの応答、言語サーバーからの知らせ、時間のかかる処理の後）で送った `OpenEditor` でも、`LeavePane` が付いていれば移す。
たとえば、コマンドの応答で開く処理の途中に、利用者がペインで別の `popupKeys` のキーを打つことがある。
その 1 秒の内に `LeavePane` 付きの `OpenEditor` が届くと、フォーカスはペインから出る。

このため、`LeavePane` は `popupKeys` のキーへの応答の `OpenEditor` にだけ付ける。
開く処理の共通の関数で、いつも付ける形にはしない。
ペインでキーを打った後の最初の `OpenEditor` でなければ、`LeavePane` を付けてもフォーカスは動かない。

`Peek` と、コマンドの結果の `Open`（`ext.CommandExecuteResult.Open`）では、`LeavePane` を読まない。
拡張機能 API が 0.42.0 より古い本体は、`LeavePane` を読まずに捨て、フォーカスは部品のペインに残る。
このため、拡張機能 API のバージョンを比べずに付けて送ってよい。

### ブレークポイントを足し、消す

ファイルと行を指定してブレークポイントを足し、消すには、`EditBreakpoints` を使う（拡張機能 API の 0.45.0 から、FR-443）。
`Add` と `Remove` に、ファイルの絶対パス（`Path`）と、Vim の行番号と同じく 1 から数えた行（`Line`）を並べる。
`Add` には、条件の式（`Condition`）も書ける。
本体は、DAP の拡張機能（ブレークポイントの操作の提供者）へ渡す。
利用者が `<leader>db` で置いたときと同じく、行の左に `B` が出て、デバッグ中ならすぐデバッグアダプターへ送られる。

行とファイルは、次のとおりに扱う。

- 行は、そのファイルを開いていれば、開いているバッファの行（保存していない編集を含む）で数える
- 開いていないファイルにも置ける。そのファイルを開いたときに `B` が出る。デバッグを始めると、開いていなくてもそこで止まる
- 1 回の呼び出しの中では、消すものを先に、足すものを後に適用する

`Add` のものは、次のとおりに足す。

- その行に無ければ置き、あれば変えない（切り替えない）。`EditBreakpoints` で足したものがあれば、`Condition` を書くとその条件を置き換える
- 利用者が `<leader>db` などで手で置いたものがある行に足しても、`Condition` を含めて何も変えず、手で置いたもののまま残る
- 足したものが利用者の編集で別の行へずれた後に、同じ行へ足し直しても、その行には置かれない。足したときの行で「既にある」と扱うためである（#724）

`Remove` のものは、次のとおりに消す。

- `EditBreakpoints` で足したもののうち、その行のものだけを消す
- `EditBreakpoints` で足したものは、足したときの行で消せる。デバッグアダプターが行を移しても、利用者の編集で行がずれても同じである。debugpy は、関数の docstring の行に置いたものを `def` の行へ移す
- 利用者が手で置いたものは、行が一致しても消さず、`NotFound` に入る
- 一致するものが無かったものは、結果の `NotFound` に入る（`OK` は `true` のまま）。消したつもりのものが残ったかは、これで見る

足したものを、利用者は `<leader>db`、`:breakpoint.clear`、ペインのブレークポイントの区画の `d` で消せる。
次のものは、手で置いたものとして扱う。

- 足したものを、利用者が `<leader>db` で消して置き直したもの
- 足したものが、手で置いたものの行へ移ったもの。1 つにまとめて、手で置いたものを残す

次のときは何も変わらず、結果の `OK` が `false` になり、`Reason` に理由が入る（Go の `error` は `nil` である）。

- ブレークポイントの提供者が無い（DAP の拡張機能を使わない設定など）
- パスが絶対パスでない、行が 1 未満
- 足すファイルが無い、通常のファイルでない、足す行がファイルの行数を超える（消すものは、ファイルが無くても受け付ける）

デバッグアダプターが行を確かめたかは、結果に入らない。
行の左の印が `B` か `b` かで見る。

ブレークポイントの一覧を読むリクエストは無い。
自分が置いた行だけを後で消すときは、置いた一覧を拡張機能の側で保持しておく。

```go
// 置いた行を覚えておき、終わるときに消す。ループの上（ハンドラーの中）からは呼べないので、goroutine から呼ぶ。
locs := []ext.BreakpointLocation{
	{Path: "/srv/app/handler.py", Line: 12},
	{Path: "/srv/app/usecase.py", Line: 30, Condition: "user_id == 3"},
}
res, err := s.EditBreakpoints(ctx, ext.BreakpointEditParams{Add: locs})
switch {
case err != nil:
	// 本体が古い（0.44.0 まで）か、通信の誤り。
case !res.OK:
	_ = s.ShowMessage(ext.MessageError, "ブレークポイントを置けない: "+res.Reason)
}
// 後で: 足したときの一覧をそのまま渡す。res.NotFound が空でなければ、その行は消えずに残っているか、既に無い。
// res, err = s.EditBreakpoints(ctx, ext.BreakpointEditParams{Remove: locs})
```

拡張機能 API が 0.45.0 より古い本体は、`EditBreakpoints` に誤り（method not found）を返す。

### 構成を渡してデバッグを始める

拡張機能が求めた構成でデバッグを始めるには、`StartDebug` を使う（拡張機能 API の 0.57.0 から、FR-532）。
`FileType` にファイルの種類（`python` など）を、`Configuration` に構成の JSON を書く。
本体は、DAP の拡張機能（デバッグの操作の提供者）へ渡す。
構成の一覧は出ず、渡した構成ですぐに始まる。

構成は、設定の `configurations` の項目と同じ形である（[デバッグアダプターと構成](#デバッグアダプターと構成)）。
`name`、`type`、`request`（`launch` か `attach`）は省けない。
値は、次のとおりに扱う。

- 値は書いてあるとおりに使う。文字列の中の `${file}` などの変数は展開せず、文字のままアダプターへ送る
- アダプターは、`type` で、利用者の設定の `adapters`（`aliases` を含む）から選ぶ。`StartDebug` からアダプターの起動の方法は指定できない
- `resolveCommand`、`envFile`、`preLaunchTask`、`postDebugTask`、`serverReadyAction` は書けない。拡張機能の側で値を決めてから渡す

`OK` は、始める依頼を受け付けたことを表す。
ブレークポイントで止まるのは待たない。
受け付けた後の失敗（アダプターを起動できないなど）は、メッセージの行に出て、`StartDebug` の結果には入らない。

次のときは始まらず、結果の `OK` が `false` になり、`Reason` に理由が入る（Go の `error` は `nil` である）。
理由には、`env` の値など、構成に書いた値は入らない。

- デバッグの提供者が無い（DAP の拡張機能を使わない設定など）
- デバッグが既に始まっている、始める準備の途中
- `type` のアダプターが設定の `adapters` に無い。何も設定していないときに使う Delve も、`adapters` に書くまで選べない
- 構成の形が違う、書けない項目がある
- 選んだアダプターの `command`、`args`、`env`、`cwd` に、`${fileDirname}` のような、カーソルのあるファイルから決める変数がある

デバッグが動いている間は断られるので、`<leader>dc` で続行した直後でも、デバッグ対象が終わるまでは「デバッグは既に始まっている」になる。
利用者には、デバッグ対象が終わるのを待って選び直すように知らせる。
デバッグ対象が終わり、アダプターの後始末を待っている間なら、断られずに、後始末の後に始まる。

止まった位置は、一覧のペインでなく、一覧を開いた編集のペインに開く。
デバッグの情報のペインも、その編集のペインを分割して開く。
ただし、端末多重化ソフトのフォーカスは一覧のペインに残る。
編集のペインへ移すには、項目を選んだ後、`StartDebug` の前に、`OpenEditor`（`Focus` が `true`）でテストのファイルなどを開く。

```go
// 一覧で選んだテストを始める。ループの上（ハンドラーの中）からは呼べないので、goroutine から呼ぶ。
_, _ = s.OpenEditor(ctx, ext.EditorOpenParams{Path: "/srv/app/tests/test_user.py", Focus: true})
conf, err := json.Marshal(map[string]any{
	"name": "test_user", "type": "python", "request": "launch",
	"module": "pytest", "args": []string{"tests/test_user.py::test_create"},
	"python": []string{"/srv/app/.venv/bin/python"}, "cwd": "/srv/app",
	"env": map[string]string{"APP_ENV": "test"}, "justMyCode": true,
})
if err != nil {
	return
}
res, err := s.StartDebug(ctx, ext.DebugStartParams{FileType: "python", Configuration: conf})
switch {
case err != nil:
	// 本体が古い（0.56.0 まで）か、通信の誤り。
case !res.OK:
	_ = s.ShowMessage(ext.MessageError, "デバッグを始められない: "+res.Reason)
}
```

始めたデバッグの停止と終了を、拡張機能へ知らせるリクエストは無い。
止まった位置と終わりは、利用者がメッセージの行とデバッグの情報のペインで見る。

拡張機能 API が 0.57.0 より古い本体は、`StartDebug` に誤り（method not found）を返す。

### ペインの幅を変える

開いているペインの幅を変えるには、`ResizePanes` を使う（拡張機能 API の 0.46.0 から、FR-451）。
左から右へ隣り合って並ぶ 2 つ以上のペインを `Panes` に左から並べ、それぞれの幅を 1 回で渡す。

ペインは、次のどちらかで指す。

- `View` には、`OpenPane` で開いた部品の ID を書く
- `Buffer` には、バッファを書く。`OpenPane` の `Anchor` と同じく、そのバッファをタブに持つ client のペインを指す

幅は、次のどちらかで書く。
どちらも書かないペインは、残りを等分する。

- `Cells` には、境目の線を含まない桁数を書く
- `Percent` には、指したペインの桁数の和に対する百分率を書く

並びの外のペイン（左のシェルなど）の幅は変わらない。
境目を動かす順は本体が決めるので、呼ぶ順を考えなくてよい。

```go
// 木を、木と版とファイルの合計の 25% にし、版とファイルを残りの半分ずつにする。ループの上からは呼べないので、goroutine から呼ぶ。
res, err := s.ResizePanes(ctx, ext.PaneResizeParams{Panes: []ext.PaneSize{
	{View: tree, Percent: 25},
	{Buffer: version},
	{Buffer: file},
}})
switch {
case server.IsPaneUnsupported(err):
	// 端末多重化ソフトの外、herdr（CLI）、古い herdr app の mod。
case err != nil:
	// 本体が古い（0.45.0 まで）か、ペインを指せない、隣り合っていない、など。
default:
	_ = res.Cells // 動かした後の桁数
}
```

本体は、境目を動かし終えてから答える。
動かした後の幅は、見比べで比べる元のペインを開き直しても残る。

herdr app では、次の点に注意する。

- 境目を動かす処理を mod に依頼するので、1 秒ほどかかることがある
- ペインの幅の端数のため、指定した幅と 1 桁違うペインがあることがある
- mod が古い（この本体より前の配布物の mod）と、対応していない誤りになる。配布物の mod を入れ直す（「herdr app に mod を入れる」）
