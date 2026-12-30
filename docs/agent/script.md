<!-- AI エージェント向けの文書（vi-imitation --docs script）。印の間は make docs が生成する。印の間を手で編集しない。 -->
# スクリプトの拡張機能

Go のソースファイル 1 つを、配布物の `vi-imitation-ext-script` が yaegi で実行する拡張機能である。
宣言ファイルとスクリプトの例は `vi-imitation --docs usage スクリプトの拡張機能` にある。
書く前に、Go と違う点を `vi-imitation --docs usage 'yaegi の制限'` で読む。
メッセージの型（`ext`）は `vi-imitation --docs extensions` と `vi-imitation --docs extension-types <型の名前>` にある。

```go
package main

import (
	"context"
	"log"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/ext/server"
)

func main() {
	s := server.New()
	// 使わない引数にも _ と名前を付ける（yaegi の制限）
	s.Command("hello.say", func(ctx context.Context, _ *server.Buffer, p *ext.CommandExecuteParams) (ext.CommandExecuteResult, error) {
		if err := s.ShowMessage(ext.MessageInfo, "hello"); err != nil {
			return ext.CommandExecuteResult{}, err
		}
		return ext.CommandExecuteResult{OK: true}, nil
	})
	if err := s.Run(context.Background()); err != nil {
		log.Fatal(err)
	}
}
```

## import できるパッケージ

次の標準ライブラリと、`github.com/piplupflipper/vi-imitation/ext`、`github.com/piplupflipper/vi-imitation/ext/server` だけを import できる。
パッケージごとの使える記号は `vi-imitation --docs script-symbols <import のパス>` で出す。
一覧に無い記号（型の引数を取る関数の `slices.Sort` など）は使えない。

<!-- generated:script-packages:begin -->
`archive/tar`、`archive/zip`、`bufio`、`bytes`、`cmp`、`compress/bzip2`、`compress/flate`、`compress/gzip`、`compress/lzw`、`compress/zlib`、`container/heap`、`container/list`、`container/ring`、`context`、`crypto/aes`、`crypto/cipher`、`crypto/des`、`crypto/dsa`、`crypto/ecdh`、`crypto/ecdsa`、`crypto/ed25519`、`crypto/elliptic`、`crypto/hmac`、`crypto/md5`、`crypto/rand`、`crypto/rc4`、`crypto/rsa`、`crypto/sha1`、`crypto/sha256`、`crypto/sha512`、`crypto/subtle`、`crypto/tls`、`crypto/x509/pkix`、`crypto/x509`、`crypto`、`database/sql/driver`、`database/sql`、`debug/buildinfo`、`debug/dwarf`、`debug/elf`、`debug/gosym`、`debug/macho`、`debug/pe`、`debug/plan9obj`、`encoding/ascii85`、`encoding/asn1`、`encoding/base32`、`encoding/base64`、`encoding/binary`、`encoding/csv`、`encoding/gob`、`encoding/hex`、`encoding/json/v2`、`encoding/json`、`encoding/pem`、`encoding/xml`、`encoding`、`errors`、`expvar`、`flag`、`fmt`、`go/ast`、`go/build/constraint`、`go/build`、`go/constant`、`go/doc/comment`、`go/doc`、`go/format`、`go/importer`、`go/parser`、`go/printer`、`go/scanner`、`go/token`、`go/types`、`go/version`、`hash/adler32`、`hash/crc32`、`hash/crc64`、`hash/fnv`、`hash/maphash`、`hash`、`html/template`、`html`、`image/color/palette`、`image/color`、`image/draw`、`image/gif`、`image/jpeg`、`image/png`、`image`、`index/suffixarray`、`io/fs`、`io/ioutil`、`io`、`log/slog`、`log/syslog`、`log`、`maps`、`math/big`、`math/bits`、`math/cmplx`、`math/rand/v2`、`math/rand`、`math`、`mime/multipart`、`mime/quotedprintable`、`mime`、`net/http/cgi`、`net/http/cookiejar`、`net/http/fcgi`、`net/http/httptest`、`net/http/httptrace`、`net/http/httputil`、`net/http/pprof`、`net/http`、`net/mail`、`net/netip`、`net/rpc/jsonrpc`、`net/rpc`、`net/smtp`、`net/textproto`、`net/url`、`net`、`os/exec`、`os/signal`、`os/user`、`os`、`path/filepath`、`path`、`reflect`、`regexp/syntax`、`regexp`、`runtime/debug`、`runtime/metrics`、`runtime/pprof`、`runtime/trace`、`runtime`、`slices`、`sort`、`strconv`、`strings`、`sync/atomic`、`sync`、`syscall`、`testing/fstest`、`testing/iotest`、`testing/quick`、`testing/slogtest`、`testing`、`text/scanner`、`text/tabwriter`、`text/template/parse`、`text/template`、`time`、`unicode/utf16`、`unicode/utf8`、`unicode`
<!-- generated:script-packages:end -->

## ext/server の API

`ext` と `ext/server` の公開の記号は、すべてスクリプトから使える。

<!-- generated:server-api:begin -->
#### 関数と変数

- `func CheckRegisterSet(p ext.RegisterSetParams) error`: p が ext.RegisterSetParams.Validate を通り、JSON にした大きさが MaxRegisterSetBytes 以下かを確かめる。
  大きすぎれば、JSON にした大きさを添えて ErrRegisterTooLarge を包んだ誤りを返す。
  SetRegister、SetRegisterAsync、ViewEvent.Defer の応答は、これで確かめてから送る。
- `func InheritedSocket() (ln net.Listener, conns []net.Conn, err error)`: 本体が起動の契機 socket（ext.ActivationSocket（socket））で引き継いだ、待ち受けているソケットと、
  本体が受け付けて渡した接続を返す。
- `func IsPaneUnsupported(err error) bool`: err が、端末多重化ソフトがペインの大きさを変えられないことを表す誤りの応答（code が ext.ErrorCodePaneUnsupported（-32002））
  かを返す。ResizePanes が返した誤りに使う。
- `func IsReadOnly(err error) bool`: err が、編集を禁止したバッファへの buffer/edit を本体が断った誤りの応答（code が ext.ErrorCodeReadOnly（-32001））かを返す。
  Edit が返した誤りに使う。
- `MaxRegisterSetBytes`: register/set の params（と、view/keySync の result）を JSON にした後の大きさの上限（バイト）である。
  本体は、拡張機能から届く 1 件のメッセージの本文を rpc.DefaultMaxMessageSize（64 MiB）までしか読まず、超えたら接続を切って
  拡張機能を止める。JSON-RPC の封筒（jsonrpc、id、method）の分として 4 KiB を引いた。
  大きさは、送るときと同じ encoding/json で数える（"<" は 6 バイトの "<" になる）。
- `ErrBufferClosed`: WaitBuffer で待っている間か、待ち始める前に、そのバッファの buffer/close が届いた（その後に buffer/open が届いていない）ことを表す。
  本体は、不正な UTF-8 を含むバッファと大きすぎるバッファを拡張機能へ送らず、editor/open で開いたときは buffer/open の代わりに buffer/close を送る（ext.BufferCloseParams）。
- `ErrChildUnsupported`: API 0.20.0 から 0.22.0 の間、切り替えの部品の子（空でない child）へ Rebind したことを表した。
  API 0.23.0 で子を指す view/update を足したので、Rebind はこの誤りを返さなくなった。スクリプトの拡張機能が名前を参照していても
  動くように残す。
- `ErrEditInHandler`: Server が呼んだハンドラーかフックの中から、その ctx で、本体の応答を待つ関数を呼んだことを表す。
  対象は Edit、EditorState、OpenEditor、SaveBuffer、ListDiagnostics、AskChoice、AskInput、WaitBuffer である。
  待つと詰まるので、これらはリクエストを送らずにこの誤りを返す。
- `ErrInvalidPosition`: 位置がバッファの外にあるか、UTF-8 の文字の途中を指すことを表す。
- `ErrInvalidRange`: 範囲の終わりが始まりより前にあることを表す。
- `ErrMessageTooLarge`: 本体の受信の上限を超えるので送らなかったことを表す（SetVirtualTexts）。
  上限を超えたメッセージを本体は読まずに接続を閉じるので、送る前に断る。接続は切れず、ほかの通知とリクエストはそのまま使える。
- `ErrNoBufferSync`: 本体がこの拡張機能へバッファの同期を送らない（宣言ファイルの noBufferSync。ext.InitializeParams の NoBufferSync）ので、
  WaitBuffer がバッファの複製を待たなかったことを表す。待っても buffer/open は届かず、ctx の期限まで戻らなくなるためである。
- `ErrNotRunning`: Serve の前か後に、本体へメッセージを送ろうとしたことを表す。
- `ErrOpening`: TextLog が開き直している最中（Open の open を呼んでいる間）に、Open か Rebind を呼んだことを表す。
- `ErrRegisterTooLarge`: register/set の params が MaxRegisterSetBytes を超えたので送らなかったことを表す。errors.Is で見分ける。

#### `server.AsyncBufferWillSaveHandler`

buffer/willSave に後から答えるハンドラーである。
言語サーバーへ整形を問い合わせるときに使う。守ることは他の非同期のハンドラーと同じである。

`type AsyncBufferWillSaveHandler func(ctx context.Context, b *Buffer, p *ext.BufferWillSaveParams, reply func(ext.BufferWillSaveResult, error))`


#### `server.AsyncCommandHandler`

command/execute に後から答えるハンドラーである。
b が nil になる場合は CommandHandler と同じである。

`type AsyncCommandHandler func(ctx context.Context, b *Buffer, p *ext.CommandExecuteParams, reply func(ext.CommandExecuteResult, error))`


#### `server.AsyncCompletionHandler`

completion/request に後から答えるハンドラーである。

`type AsyncCompletionHandler func(ctx context.Context, b *Buffer, p *ext.CompletionRequestParams, reply func(ext.CompletionRequestResult, error))`


#### `server.AsyncCompletionResolveHandler`

completion/resolve に後から答えるハンドラーである。

`type AsyncCompletionResolveHandler func(ctx context.Context, b *Buffer, p *ext.CompletionResolveParams, reply func(ext.CompletionResolveResult, error))`


#### `server.AsyncConsoleCompleteHandler`

console/complete に後から答えるハンドラーである。
デバッグアダプターの completions のように、答えに時間のかかる問い合わせ先へ問うときに使う。守ることは他の非同期のハンドラーと同じである。
本体は、入力の行が変わるたびに前の問い合わせを $/cancel で取り消すので、ctx が取り消されたら ctx.Err() で reply してよい。

`type AsyncConsoleCompleteHandler func(ctx context.Context, p *ext.ConsoleCompleteParams, reply func(ext.ConsoleCompleteResult, error))`


#### `server.AsyncMotionHandler`

motion/resolve に後から答えるハンドラーである。

`type AsyncMotionHandler func(ctx context.Context, b *Buffer, p *ext.MotionResolveParams, reply func(ext.MotionResolveResult, error))`


#### `server.AsyncOperatorHandler`

operator/apply に後から答えるハンドラーである。

`type AsyncOperatorHandler func(ctx context.Context, b *Buffer, p *ext.OperatorApplyParams, reply func(ext.OperatorApplyResult, error))`


#### `server.AsyncProviderHandler`

provider/invoke に後から答えるハンドラーである。

`type AsyncProviderHandler func(ctx context.Context, b *Buffer, p *ext.ProviderInvokeParams, reply func(ext.ProviderInvokeResult, error))`


#### `server.AsyncSignatureHelpHandler`

signatureHelp/request に後から答えるハンドラーである。

`type AsyncSignatureHelpHandler func(ctx context.Context, b *Buffer, p *ext.SignatureHelpParams, reply func(ext.SignatureHelpResult, error))`


#### `server.AsyncTextObjectHandler`

textObject/resolve に後から答えるハンドラーである。

`type AsyncTextObjectHandler func(ctx context.Context, b *Buffer, p *ext.TextObjectResolveParams, reply func(ext.TextObjectResolveResult, error))`


#### `server.BreakpointApplyHandler`

breakpoint/applyに答えるハンドラーである。
breakpoint.toggle を provides で名乗った提供者が登録する。ループの上で呼ばれるので、速やかに戻る
（デバッグアダプターへの送信と応答待ちは別の goroutine で行う）。
当てられないときは、誤りでなく OK を false にした結果と Reason を返す。
p.Remove のうち一致するものが無かった要素は、結果の NotFound に入れる（ext.`vi-imitation --docs extension-types BreakpointEditResult`）。

`type BreakpointApplyHandler func(ctx context.Context, p *ext.BreakpointEditParams) ext.BreakpointEditResult`


#### `server.Buffer`

本体のバッファの複製である。
buffer/open で受け取った全文に、buffer/change の差分を順に適用して、本体と同じ内容を保つ。

- `func (b *Buffer) Clone() *Buffer`: 内容とバージョン番号が同じ、独立した複製を返す。
  返した Buffer は、元の Buffer の更新の影響を受けないので、別の goroutine に渡してよい。
- `func (b *Buffer) FileType() string`: ファイルの種類を返す。決まらなければ空である。
- `func (b *Buffer) FinalNewline() bool`: 本体がこのバッファをファイルへ書き出したときに、最後の行の後に改行が付くかどうかを返す。
  Text は末尾の改行を含まないので、ファイルとしての内容は、これが true なら Text に "\n" を足したものになる。
  最後に受け取った buffer/open の finalNewline の値で、省かれていれば true である（ext.BufferOpenParams）。
  buffer/change では変わらない。
- `func (b *Buffer) ID() ext.BufferID`: バッファの番号を返す。
- `func (b *Buffer) Line(i int) string`: i 番目（0 始まり）の行を、改行を含まずに返す。
  i が 0 以上 LineCount() 未満でなければ panic する。
- `func (b *Buffer) LineCount() int`: 行の数を返す。空のバッファでも 1 以上である。
- `func (b *Buffer) Path() string`: バッファに対応するファイルのパスを返す。ファイルに対応しないバッファでは空である。
- `func (b *Buffer) Slice(r ext.Range) (string, error)`: 範囲 r のテキストを返す。
  範囲がバッファの外にあるか、文字の途中を指す場合は ErrInvalidPosition を、
  終わりが始まりより前にある場合は ErrInvalidRange を包んだ誤りを返す。
- `func (b *Buffer) Text() string`: 行を "\n" でつないだ全文を返す。
- `func (b *Buffer) Version() ext.Version`: 複製の内容に対応するバージョン番号を返す。

#### `server.BufferChangeEvent`

buffer/change の差分を複製に適用したことを表す。
差分が欠けて buffer/resync を送った場合は呼ばれず、次の buffer/open で BufferOpenEvent が届く。

- `Buffer *Buffer`: 差分を適用した後の複製である。フックが戻るまでの間だけ内容を保つ。
- `FromVersion ext.Version`: Edits を適用する前のバージョン番号である。
- `ToVersion ext.Version`: Edits を適用した後のバージョン番号で、Buffer.Version() と等しい。
- `Edits []ext.Edit`: 適用した編集の列で、受け取った逐次の数え方のままである（ext.BufferChangeParams）。
  構文の解析や LSP の増分の同期に使う。

#### `server.BufferCloseEvent`

buffer/close を受け取り、複製を捨てたことを表す。
開いていないバッファの buffer/close では呼ばれない。

- `Buffer ext.BufferID`: 閉じたバッファの番号である。

#### `server.BufferDidSaveEvent`

buffer/didSave を受け取ったことを表す。

- `Buffer *Buffer`: 書き出したバッファの複製である。複製を持っていないか、送り直しを待っている場合は nil。
  フックが戻るまでの間だけ内容を保つ。
- `Params ext.BufferDidSaveParams`: 受け取った params である。Params.Version は書き出した時点のバージョン番号である。

#### `server.BufferOpenEvent`

buffer/open で全文を受け取り、複製を作り直したことを表す。

- `Buffer *Buffer`: 作った複製である。フックが戻るまでの間だけ内容を保つ。
- `Reopen bool`: 既に持っていたバッファの全文を受け取ったかどうかである。
  buffer/resync の応答として本体が送り直したときは true になる。
  LSP の拡張機能なら、false で textDocument/didOpen を、true で全文の textDocument/didChange を送る、といった振り分けに使う。

#### `server.BufferWillSaveHandler`

buffer/willSave に答えるハンドラーである。
b は p.Buffer の複製で、そのバージョン番号は p.Version と一致する。
返した result に Transaction があれば、その BaseVersion は、Server が p.Version で上書きする。
編集しないなら、Transaction を省いた result を返す。

`type BufferWillSaveHandler func(ctx context.Context, b *Buffer, p *ext.BufferWillSaveParams) (ext.BufferWillSaveResult, error)`


#### `server.CommandHandler`

command/execute に答えるハンドラーである。
b は p.Buffer の複製で、そのバージョン番号は p.Version と一致する。
ただし p.Withheld が true（本体が不正な UTF-8 か大きすぎるためにバッファを送っていない）なら b は nil である。
バッファを使うコマンドは、そのとき OK を false で返す。
宣言ファイルに noBufferSync を書いた拡張機能では、本体がどのバッファも送らず、p.Withheld をいつも立てるので、b はいつも nil である
（ext.Manifest.NoBufferSync）。そうした拡張機能では、バッファの複製を待つ WaitBuffer も、待たずに ErrNoBufferSync を返す。
返した result に Transaction があれば、その BaseVersion は、Server が p.Version で上書きする。

`type CommandHandler func(ctx context.Context, b *Buffer, p *ext.CommandExecuteParams) (ext.CommandExecuteResult, error)`


#### `server.CompletionHandler`

completion/request に答えるハンドラーである。
b は p.Buffer の写しで、その版は p.Version と一致する。候補を求められないとき（言語サーバーが補完を持たないなど）は、
誤りでなく OK を false にした結果を返す。誤りを返すと、本体は OK が false の答えと同じに扱う。

`type CompletionHandler func(ctx context.Context, b *Buffer, p *ext.CompletionRequestParams) (ext.CompletionRequestResult, error)`


#### `server.CompletionResolveHandler`

completion/resolve に答えるハンドラーである。
b は p.Buffer の写しで、その版は p.Version（解決を送った時点の版）と一致する。答えの Edits はこの版の位置で数える。
p.Seq と p.ID の候補を覚えていなければ、OK を false にした結果を返す。

`type CompletionResolveHandler func(ctx context.Context, b *Buffer, p *ext.CompletionResolveParams) (ext.CompletionResolveResult, error)`


#### `server.ConsoleCompleteHandler`

console/complete に答えるハンドラーである（API 0.24.0 から）。
部品を開くときに ext.ViewComponent.Complete を真にした console の部品で、本体が入力の行の中身 p.Text とカーソル p.Cursor への候補を問う。
候補を求められないとき（デバッグのセッションが無いなど）は、誤りでなく OK を false にした結果を返す。

`type ConsoleCompleteHandler func(ctx context.Context, p *ext.ConsoleCompleteParams) (ext.ConsoleCompleteResult, error)`


#### `server.DebugRunHandler`

debug/runに答えるハンドラーである。
debug.continue を provides で名乗った提供者が登録する。ループの上で呼ばれるので、速やかに戻る
（アダプターの起動と応答待ちは別の goroutine で行う）。
始められないときは、誤りでなく OK を false にした結果と Reason を返す。Reason には、構成の中の値を入れない。

`type DebugRunHandler func(ctx context.Context, p *ext.DebugStartParams) ext.DebugStartResult`


#### `server.InitializeEvent`

initialize を受け取ったことを表す。

- `APIVersion string`: 本体が実装している拡張機能 API のバージョンである。
- `Settings json.RawMessage`: 利用者の設定ファイルのうち、この拡張機能に向けた部分である。無ければ nil。
- `NoBufferSync bool`: 本体がこの拡張機能へバッファの同期を送らない（宣言ファイルの noBufferSync）ことを表す。
  true なら、ハンドラーの b はいつも nil で、WaitBuffer は ErrNoBufferSync を返す。

#### `server.InputQuestion`

StartInput で送り、本体が受け取った問いである。

- `func (q *InputQuestion) Answer(ctx context.Context) (ext.InputAskResult, error)`: 利用者の答え（取り消しを含む）を待つ。ctx が終わると、問いを取り下げて誤りを返す。
  利用者の答えを待つので、フックとハンドラーの中（ループの上）から呼ばない。
- `func (q *InputQuestion) Answered() <-chan struct{}`: 利用者の答え（取り消しを含む）が届くか、接続が終わると閉じるチャネルを返す。

#### `server.MotionHandler`

motion/resolve に答えるハンドラーである。
b は p.Buffer の複製で、そのバージョン番号は p.Version と一致する。
返した result の Version は、Server が p.Version で上書きする。

`type MotionHandler func(ctx context.Context, b *Buffer, p *ext.MotionResolveParams) (ext.MotionResolveResult, error)`


#### `server.OperatorHandler`

operator/apply に答えるハンドラーである。
b は p.Buffer の複製で、そのバージョン番号は p.Version と一致する。
返した result の Transaction.BaseVersion は、Server が p.Version で上書きする。

`type OperatorHandler func(ctx context.Context, b *Buffer, p *ext.OperatorApplyParams) (ext.OperatorApplyResult, error)`


#### `server.ProviderHandler`

provider/invoke に答えるハンドラーである。
b が nil になる場合と、結果の Transaction の BaseVersion の扱いは CommandHandler と同じである。

`type ProviderHandler func(ctx context.Context, b *Buffer, p *ext.ProviderInvokeParams) (ext.ProviderInvokeResult, error)`


#### `server.Server`

拡張機能の側のメッセージループである。
本体との JSON-RPC の接続、バッファの複製の管理、登録したハンドラーの呼び出しを行う。

- `ErrorLog *log.Logger`: panic と内部の誤りを書くロガーである。nil なら標準エラー出力へ書く。
- `func New() *Server`: ハンドラーを登録していない Server を作る。
- `func (s *Server) AppendView(p ext.ViewAppendParams) error`: 本体へ view/append を送り、開いたテキストの部品の末尾へ書き足させる。応答は待たない。どこから呼んでもよい。
  p が ext.ViewAppendParams.Validate を通らなければ、送らずにその誤りを返す。
  閉じた後に開き直したときに中身を戻したいときは、TextLog を使う。
- `func (s *Server) AskChoice(ctx context.Context, p ext.ChoiceAskParams) (ext.ChoiceAskResult, error)`: 本体へ choice/ask を送り、利用者に選択肢から 1 つ選ばせる。
  本体は利用者の応答を待つので、応答までの時間に上限は無い。打ち切るときは ctx を取り消す。
  Edit と同じく、ループの上から呼ぶと ErrEditInHandler を返す。
- `func (s *Server) AskInput(ctx context.Context, p ext.InputAskParams) (ext.InputAskResult, error)`: 本体へ input/ask を送り、利用者に 1 行の文字列を聞く（拡張機能 API の 0.21.0 から）。
  確定した中身（空の文字列を含む）と取り消しは、result の Value と Cancelled で分かる。
  AskChoice と同じく、本体は利用者の応答を待つので、応答までの時間に上限は無い。打ち切るときは ctx を取り消す。
  古い本体は method not found の誤りを返すので、使う拡張機能は initialize の apiVersion を見てから送る。
  Edit と同じく、ループの上から呼ぶと ErrEditInHandler を返す。
  改行を含む Title と Default（ext.InputAskParams.Validate に通らない params）は、送らずに誤りを返す。
- `func (s *Server) BufferWillSave(h BufferWillSaveHandler)`: 保存の直前の buffer/willSave に答えるハンドラーを登録する。
  本体が buffer/willSave を送るのは、宣言ファイルの saveHook が true の拡張機能だけである。
  2 回登録するか（BufferWillSaveAsync との重複を含む）、Serve の後に呼ぶと panic する。
- `func (s *Server) BufferWillSaveAsync(h AsyncBufferWillSaveHandler)`: BufferWillSave の非同期版である。
- `func (s *Server) CloseView(id ext.ViewID) error`: 本体へ view/close を送り、開いたポップアップを閉じさせる。応答は待たない。どこから呼んでもよい。
  本体は、この知らせで閉じたポップアップについて view/closed を送らない。
- `func (s *Server) Command(id string, h CommandHandler)`: 宣言ファイルの contributes.commands に書いた id のコマンドのハンドラーを登録する。
  同じ id を 2 回登録するか（CommandAsync との重複を含む）、Serve の後に呼ぶと panic する。
- `func (s *Server) CommandAsync(id string, h AsyncCommandHandler)`: Command の非同期版である。
- `func (s *Server) Completion(h CompletionHandler)`: completion/request のハンドラーを登録する。登録は 1 つだけで、どのバッファの問い合わせも届く。
  2 回登録するか（CompletionAsync との重複を含む）、Serve の後に呼ぶと panic する。
  本体が問い合わせるのは、宣言ファイルの provides に ext.OpCompletion（completion） を書いた拡張機能だけである。
- `func (s *Server) CompletionAsync(h AsyncCompletionHandler)`: Completion の非同期版である。
- `func (s *Server) CompletionResolve(h CompletionResolveHandler)`: completion/resolve のハンドラーを登録する。登録の規則は Completion と同じである。
  本体が送るのは、completion/request の答えで CompletionItem.Resolve を真にした候補だけである。
- `func (s *Server) CompletionResolveAsync(h AsyncCompletionResolveHandler)`: CompletionResolve の非同期版である。
- `func (s *Server) ConsoleComplete(h ConsoleCompleteHandler)`: console/complete のハンドラーを登録する。登録は 1 つだけで、拡張機能が開いたどの console の部品の
  問い合わせも届く（p.View と p.Child で見分ける）。2 回登録するか（ConsoleCompleteAsync との重複を含む）、Serve の後に呼ぶと panic する。
  登録していなければ、Server は OK を false にした結果を応答する。
- `func (s *Server) ConsoleCompleteAsync(h AsyncConsoleCompleteHandler)`: ConsoleComplete の非同期版である。
- `func (s *Server) CreateBuffer(ctx context.Context, p ext.BufferCreateParams) (ext.BufferCreateResult, error)`: 本体へ buffer/create を送り、p のテキストでファイルでないバッファを作らせる。応答は作ったバッファの番号である。
  p が ext.BufferCreateParams.Validate を通らなければ、送らずにその誤りを返す。
  Edit と同じく、ループの上から呼ぶと ErrEditInHandler を返す。
- `func (s *Server) DisposeBuffer(ctx context.Context, id ext.BufferID) error`: 本体へ buffer/dispose を送り、CreateBuffer で作ったバッファを閉じさせる。
  Edit と同じく、ループの上から呼ぶと ErrEditInHandler を返す。
- `func (s *Server) Edit(ctx context.Context, p ext.BufferEditParams) (ext.BufferEditResult, error)`: 本体へ buffer/edit を送り、応答を待つ。
  補完の確定や整形のように、拡張機能の側から始める編集に使う。
  編集を禁止したバッファへの要求は、本体が誤りの応答で断るので、IsReadOnly が true を返す誤りになる。作り直しても通らない。
  適用されると、本体は buffer/change を送り、複製はループがそれを処理した時点で更新される（Edit が戻った時点ではまだ古いことがある）。
- `func (s *Server) EditBreakpoints(ctx context.Context, p ext.BreakpointEditParams) (ext.BreakpointEditResult, error)`: 本体へ breakpoint/edit を送り、ファイルと行を指定してブレークポイントを足し、消す。
  本体は、breakpoint.toggle の提供者（標準では DAP の拡張機能）へ中継し、その結果を返す。
  失敗（提供者が無い、パスが絶対パスでない、行が 1 未満など）は、誤りでなく OK を false にした結果と Reason で返る。
  p が ext.BreakpointEditParams.Check を通らなければ、送らずに OK を false にした結果を返す。
  古い本体（0.44.0 まで）は MethodNotFound の誤りで答える（誤りとして返る）。
  Edit と同じく、ループの上から呼ぶと ErrEditInHandler を返す。
- `func (s *Server) EditorState(ctx context.Context) (ext.EditorStateResult, error)`: 本体へ editor/state を送り、編集の状態（カーソルのあるバッファ、カーソル位置、モード、選択範囲、
  開いているバッファの一覧）を問い合わせる。
  Edit と同じく、ループの上から呼ぶと ErrEditInHandler を返す。
- `func (s *Server) Execute(ctx context.Context, p ext.EditorExecuteParams) error`: 本体へ editor/execute を送り、キーの一覧のキーかコマンドを、利用者が打ったのと同じく実行させる。
  本体は実行の前に応答する。p が ext.EditorExecuteParams.Validate を通らなければ、送らずにその誤りを返す。
  Edit と同じく、ループの上から呼ぶと ErrEditInHandler を返す。
- `func (s *Server) GetOptions(ctx context.Context, p ext.OptionGetParams) (ext.OptionGetResult, error)`: 本体へ option/get を送り、設定の項目の今の値を読む。
  Edit と同じく、ループの上から呼ぶと ErrEditInHandler を返す。
- `func (s *Server) ListDiagnostics(ctx context.Context, p ext.DiagnosticListParams) (ext.DiagnosticListResult, error)`: 本体へ diagnostic/list を送り、本体が受け取り済みの診断を問い合わせる。
  Edit と同じく、ループの上から呼ぶと ErrEditInHandler を返す。
- `func (s *Server) ListEditor(ctx context.Context, list ext.EditorListKind) (ext.EditorListResult, error)`: 本体へ editor/list を送り、本体が持つ一覧（タブ、コマンド、キーの一覧、レジスターの履歴、ジャンプリスト）の 1 つを
  問い合わせる。応答は、問い合わせた list の欄だけを埋めたものである。
  list が知らない種類なら、送らずにその誤りを返す。Edit と同じく、ループの上から呼ぶと ErrEditInHandler を返す。
- `func (s *Server) Motion(id string, h MotionHandler)`: 宣言ファイルの contributes.motions に書いた id のモーションのハンドラーを登録する。
  同じ id を 2 回登録するか（MotionAsync との重複を含む）、Serve の後に呼ぶと panic する。
- `func (s *Server) MotionAsync(id string, h AsyncMotionHandler)`: Motion の非同期版である。
- `func (s *Server) OnBreakpointApply(h BreakpointApplyHandler)`: breakpoint/apply のハンドラーを登録する。2 回登録するか、Serve の後に呼ぶと panic する。
  登録していなければ、Server は OK を false にした結果と、対応していないことを表す Reason を応答する。
- `func (s *Server) OnBufferChange(f func(ctx context.Context, e *BufferChangeEvent))`: buffer/change の差分を複製に適用したときに呼ぶ関数を登録する。Serve の後に呼ぶと panic する。
- `func (s *Server) OnBufferClose(f func(ctx context.Context, e *BufferCloseEvent))`: buffer/close を受け取って複製を捨てたときに呼ぶ関数を登録する。Serve の後に呼ぶと panic する。
- `func (s *Server) OnBufferDidSave(f func(ctx context.Context, e *BufferDidSaveEvent))`: buffer/didSave を受け取ったときに呼ぶ関数を登録する。Serve の後に呼ぶと panic する。
  LSP の拡張機能が textDocument/didSave を、DAP の拡張機能がブレークポイントの送り直しを行うのに使う。
- `func (s *Server) OnBufferOpen(f func(ctx context.Context, e *BufferOpenEvent))`: buffer/open で複製を作ったときに呼ぶ関数を登録する。Serve の後に呼ぶと panic する。
- `func (s *Server) OnDebugRun(h DebugRunHandler)`: debug/run のハンドラーを登録する。2 回登録するか、Serve の後に呼ぶと panic する。
  登録していなければ、Server は OK を false にした結果と、対応していないことを表す Reason を応答する。
- `func (s *Server) OnInitialize(f func(ctx context.Context, e *InitializeEvent) error)`: initialize を受け取ったときに呼ぶ関数を登録する。
  f が誤りを返すと、initialize に失敗を応答する。本体はそれを起動の失敗として扱う。
  Serve の後に呼ぶと panic する。
- `func (s *Server) OnShutdown(f func(ctx context.Context, e *ShutdownEvent))`: shutdown を受け取ったときに呼ぶ関数を登録する。Serve の後に呼ぶと panic する。
- `func (s *Server) OnView(f func(ctx context.Context, e *ViewEvent))`: ポップアップの利用者の操作の知らせを受け取ったときに呼ぶ関数を登録する。Serve の後に呼ぶと panic する。
  他のフックと同じくループの上で呼ばれるので、f の中で本体の応答を待つ関数（OpenPopup など）をこの ctx で呼ぶと ErrEditInHandler になる。
  応答を待たない UpdateView と CloseView は呼んでよい。
- `func (s *Server) OnWindowChange(f func(ctx context.Context, e *WindowChangeEvent))`: window/change を受け取ったときに呼ぶ関数を登録する。Serve の後に呼ぶと panic する。
  本体が送るのは、宣言ファイルの windowEvents が true の拡張機能だけである。
- `func (s *Server) OpenEditor(ctx context.Context, p ext.EditorOpenParams) (ext.EditorOpenResult, error)`: 本体へ editor/open を送り、ファイルかバッファを開かせる。
  p が ext.EditorOpenParams.Validate を通らなければ、送らずにその誤りを返す。
  Edit と同じく、ループの上から呼ぶと ErrEditInHandler を返す。
- `func (s *Server) OpenPane(ctx context.Context, p ext.PaneOpenParams) (ext.PaneOpenResult, error)`: 本体へ pane/open を送り、表示の部品を中身にしたペインを端末多重化ソフトで開かせる。応答はペインの ID である。
  端末多重化ソフトの外では、本体はペインに代えて中央のポップアップに出す。どちらでも、以後は同じ ID で
  UpdateView と CloseView を送れ、利用者の操作は OnView で届く。
  p が ext.PaneOpenParams.Validate を通らなければ、送らずにその誤りを返す。
  Edit と同じく、ループの上から呼ぶと ErrEditInHandler を返す。
- `func (s *Server) OpenPaneThen(ctx context.Context, p ext.PaneOpenParams, opened func(ext.ViewID)) (ext.PaneOpenResult, error)`: OpenPane と同じく pane/open を送り、応答を受けたら、ループの上で opened にペインの ID を渡してから戻る。
  opened は、その ID の部品の知らせを OnView に渡すより先に呼ぶ。ext/server は、応答を待っている間にループへ届いた、
  まだ応答で受け取っていない ID の知らせを溜め、opened の後に届いた順に渡す。このため、opened の中で ID を覚えれば、
  OnView でその ID を照らして取りこぼさない。
  opened は他のフックと同じくループの上で呼ぶので、中で本体の応答を待つ関数を呼ばない。誤りで応答したときは呼ばない。
  opened が nil なら OpenPane と同じである。
  opened があれば、応答の後にループが opened を呼び終えるのを待ってから戻る。このため、ループの上で動くハンドラーやフックの中から、
  OpenPaneThen を呼んだ goroutine の終わりを（チャネルなどで）待つと、ループが進まず、接続が閉じるまで固まる。
  OpenPane（opened が nil）はループを待たないので、同じ形でも固まらない。
- `func (s *Server) OpenPopup(ctx context.Context, p ext.PopupOpenParams) (ext.PopupOpenResult, error)`: 本体へ popup/open を送り、表示の部品を中身にしたポップアップを開かせる。応答はポップアップの ID である。
  p が ext.PopupOpenParams.Validate を通らなければ、送らずにその誤りを返す。
  Edit と同じく、ループの上から呼ぶと ErrEditInHandler を返す。
  応答の ID を OnView で照らす拡張機能は、OpenPopupThen で ID を覚える。
- `func (s *Server) OpenPopupThen(ctx context.Context, p ext.PopupOpenParams, opened func(ext.ViewID)) (ext.PopupOpenResult, error)`: OpenPopup と同じく popup/open を送り、応答を受けたら、ループの上で opened に ID を渡してから戻る。
  opened は、その ID の部品の知らせ（OnView）より先に呼ぶ。opened が nil なら OpenPopup と同じである。
  opened があればループを待ってから戻るので、ループの上のハンドラーやフックの中から、これを呼んだ goroutine の終わりを待たない
  （固まる）。
- `func (s *Server) Operator(id string, h OperatorHandler)`: 宣言ファイルの contributes.operators に書いた id のオペレーターのハンドラーを登録する。
  同じ id を 2 回登録するか（OperatorAsync との重複を含む）、Serve の後に呼ぶと panic する。
- `func (s *Server) OperatorAsync(id string, h AsyncOperatorHandler)`: Operator の非同期版である。
- `func (s *Server) Provider(op ext.Operation, h ProviderHandler)`: 宣言ファイルの provides に書いた本体の操作 op のハンドラーを登録する。
  同じ op を 2 回登録するか（ProviderAsync との重複を含む）、Serve の後に呼ぶと panic する。
  登録していない操作の provider/invoke には、JSON-RPC のエラー（InvalidParams）を応答する。
- `func (s *Server) ProviderAsync(op ext.Operation, h AsyncProviderHandler)`: Provider の非同期版である。
- `func (s *Server) ReportProgress(p ext.ProgressReportParams) error`: 本体へ progress/report を送り、時間のかかる処理の進み具合を知らせる。
  p.Kind が ext.ProgressBegin（begin） なら始め、ext.ProgressReport（report） なら本文か百分率を変え、ext.ProgressEnd（end） なら終える。
  識別子 p.Token は拡張機能の中で一意にする。応答は待たない。どこから呼んでもよい。
- `func (s *Server) ResizePanes(ctx context.Context, p ext.PaneResizeParams) (ext.PaneResizeResult, error)`: 本体へ pane/resize を送り、左から右へ隣り合って並ぶペインの幅を 1 回で変えさせる。
  本体は境目を動かし終えてから応答し、結果の Cells は動かした後の各ペインの桁数である。
  p が ext.PaneResizeParams.Validate を通らなければ、送らずにその誤りを返す。
  Edit と同じく、ループの上から呼ぶと ErrEditInHandler を返す。
- `func (s *Server) Run(ctx context.Context) error`: 標準入力と標準出力で本体と通信し、Serve と同じく動く。
  拡張機能の main から呼ぶ。
- `func (s *Server) SaveBuffer(ctx context.Context, p ext.BufferSaveParams) (ext.BufferSaveResult, error)`: 本体へ buffer/save を送り、バッファをファイルへ書き出させる。
  Edit と同じく、ループの上から呼ぶと ErrEditInHandler を返す。
- `func (s *Server) SelectViewChild(view ext.ViewID, child string) error`: 本体へ選ぶ子だけを替える view/update（ext.ViewUpdateParams.SelectsOnly）を送り、開いた切り替えの部品
  （ext.ViewSwitcher（switcher））の子 child を選ばせる（API 0.23.0 から）。子の中身（書き足した出力、打ちかけの入力）は変わらない。
  本体は view/childSelect を送らない。応答は待たない。どこから呼んでもよい。
- `func (s *Server) Serve(ctx context.Context, r io.Reader, w io.Writer) error`: r から本体のメッセージを読み、w へ書き、接続が終わるまでメッセージを処理する。
  r と w が io.Closer を実装していれば、終わるときに閉じる。
- `func (s *Server) SetBand(p ext.BandSetParams) error`: 本体へ band/set を送り、窓の上端に行を重ねて描く帯を置く。
  p.Lines が空なら帯を消す。p.Seq には、帯を作る元にした知らせの WindowChangeEvent.Params.Seq を書く。
  応答は待たない。どこから呼んでもよい。
  p.Validate を通らない帯は、送らずに誤りを返す（本体も捨てる）。
- `func (s *Server) SetConceals(p ext.ConcealSetParams) error`: 本体へ conceal/set を送り、バッファの範囲を画面に出さないようにさせる。
  一覧はバッファ全体の分で、同じ拡張機能とバッファの前の一覧を置き換える。空の一覧で、その組の範囲を消す（隠さなくなる）。
  応答は待たない。どこから呼んでもよい。
- `func (s *Server) SetDecorations(p ext.DecorationSetParams) error`: 本体へ decoration/set を送る。応答は待たない。どこから呼んでもよい。
  p が ext.DecorationSetParams.Validate を通らなければ（範囲の外の重ねる順や、"#rrggbb" でない直の色）、送らずにその誤りを返す
  （SetGutter と同じ）。本体は通知の全体を捨てて前の色を残すので、送ってしまうと拡張機能は気づけない。
- `func (s *Server) SetDiagnostics(p ext.DiagnosticSetParams) error`: 本体へ diagnostic/set を送る。応答は待たない。どこから呼んでもよい。
- `func (s *Server) SetFolds(p ext.FoldSetParams) error`: 本体へ fold/set を送り、バッファの折りたためる行の範囲の一覧を渡す。
  一覧はバッファ全体の分で、同じ拡張機能とバッファの前の一覧を置き換える。空の一覧で、その組の範囲を、閉じたものも含めて消す。
  応答は待たない。どこから呼んでもよい。
- `func (s *Server) SetGutter(p ext.GutterSetParams) error`: 本体へ gutter/set を送り、行の範囲（半開）ごとに行番号の列に色を付けさせる。
  一覧はバッファ全体の分で、同じ拡張機能とバッファの前の一覧を置き換える。空の一覧で、その組の色を消す。応答は待たない。どこから呼んでもよい。
  範囲が負の行を指すか、終わりが始まりより前か、色が "#rrggbb" でない params（ext.GutterSetParams.Validate に通らないもの）は、送らずに誤りを返す。
  0.28.0 までの本体は、知らない通知として捨てる。
- `func (s *Server) SetNoWraps(p ext.NoWrapSetParams) error`: 本体へ noWrap/set を送り、行を折り返す窓の中で、指定した行の塊を折り返さずに描かせる
  。
  一覧はバッファ全体の分で、同じ拡張機能とバッファの前の一覧を置き換える。空の一覧で、その組の塊を消す（折り返して描く）。
  応答は待たない。どこから呼んでもよい。
- `func (s *Server) SetOptions(ctx context.Context, p ext.OptionSetParams) error`: 本体へ option/set を送り、本体の設定の項目の値を変える。
  p.Buffer を書けばそのバッファの範囲がバッファごとの項目を、省けば範囲がエディタ全体の項目を変える。
  値は利用者が :set で変えた値には勝たない。表に無い名前や範囲の外の値があれば、本体はどの値も入れずに誤りで応答する。
  p が ext.OptionSetParams.Validate を通らなければ、送らずにその誤りを返す。
  Edit と同じく、ループの上から呼ぶと ErrEditInHandler を返す（buffer/open のフックからは goroutine を起こして呼ぶ）。
- `func (s *Server) SetRegister(ctx context.Context, p ext.RegisterSetParams) error`: SetRegisterAsync と同じく列に積み、その応答を待つ。順は SetRegisterAsync と同じく呼んだ順である。
  ctx が先に終われば ctx の誤りを返すが、積んだものは送る。
  Edit と同じく、ループの上から呼ぶと ErrEditInHandler を返す（積まない）。フックの中からは SetRegisterAsync を使う。
- `func (s *Server) SetRegisterAsync(p ext.RegisterSetParams, done func(error)) error`: 本体へ送る register/set（API 0.25.0 から）を列に積み、応答を待たずに戻る。
  積んだ順に 1 件ずつ送り、前の応答を待ってから次を送るので、本体は呼んだ順に書く（"ac の後の "Ac が入れ替わらない）。順は、この関数を呼んだ順である。続けて入れるものは、同じ goroutine（OnView のフックか、拡張機能が持つ 1 本の
  goroutine）から順に呼ぶ。別々の goroutine を起こしてから呼ぶと、呼ぶ順が決まらない。
  ループの上（フックの中）からも呼べる。done は、応答か誤りを受けたときに、送る goroutine から呼ぶ（nil でよい）。
  p が CheckRegisterSet を通らなければ、積まずにその誤りを返す（done は呼ばない）。
- `func (s *Server) SetSigns(p ext.SignSetParams) error`: 本体へ sign/set を送る。応答は待たない。どこから呼んでもよい。
- `func (s *Server) SetStatusLine(part, text, style string) error`: 本体へ statusline/set を送り、宣言ファイルの contributes.statusline で足した部品 part の中身を text にする
  。style は部品の色の名前で、空なら利用者の設定の statusline.ext の色で描く。text が空なら部品を出さない。
  応答は待たない。どこから呼んでもよい。
- `func (s *Server) SetVirtualTexts(p ext.VirtualTextSetParams) error`: 本体へ virtualText/set を送り、バッファの位置に本文に無い文字列（仮想テキスト）を出させる
  。一覧はバッファ全体の分で、同じ拡張機能とバッファの前の一覧を置き換える。
  空の一覧で、その組の仮想テキストを消す。応答は待たない。どこから呼んでもよい。
- `func (s *Server) Settle(ctx context.Context) error`: これまでに本体へ送ったメッセージを本体が処理し、それまでに本体が送った知らせを、OnView などのフックが処理し終えるまで待つ。
- `func (s *Server) ShowMessage(level ext.MessageLevel, text string) error`: 本体へ message/show を送り、利用者へメッセージを表示させる。応答は待たない。どこから呼んでもよい。
- `func (s *Server) ShowPopup(p ext.PopupShowParams) error`: 本体へ popup/show を送る。応答は待たない。どこから呼んでもよい。
- `func (s *Server) SignatureHelp(h SignatureHelpHandler)`: signatureHelp/request のハンドラーを登録する。登録の規則は Completion と同じである。
  本体が問い合わせるのは、宣言ファイルの provides に ext.OpSignatureHelp（signatureHelp） を書いた拡張機能だけである。
- `func (s *Server) SignatureHelpAsync(h AsyncSignatureHelpHandler)`: SignatureHelp の非同期版である。
- `func (s *Server) StartDebug(ctx context.Context, p ext.DebugStartParams) (ext.DebugStartResult, error)`: 本体へ debug/start を送り、構成を 1 つ渡してデバッグを始める。
  本体は、debug.continue の提供者（標準では DAP の拡張機能）へ中継し、その結果を返す。
  OK は、始める依頼を受け付けたことを表す。最初の停止は待たず、受け付けた後の失敗はメッセージの行で利用者に知らせる。
  断られたとき（提供者が無い、デバッグが既に始まっている、type のアダプターが設定に無いなど）は、誤りでなく OK を false にした結果と
  Reason で返る。
  p が ext.DebugStartParams.Check を通らなければ、送らずに OK を false にした結果を返す。
  古い本体（0.56.0 まで）は MethodNotFound の誤りで答える（誤りとして返る）。
  Edit と同じく、ループの上から呼ぶと ErrEditInHandler を返す。
- `func (s *Server) StartDiff(ctx context.Context, p ext.DiffStartParams) (ext.DiffStartResult, error)`: 本体へ diff/start を送り、2 つのバッファの見比べを始めさせる。
  p が ext.DiffStartParams.Validate を通らなければ、送らずにその誤りを返す。
  見比べを始められなければ（端末多重化ソフトの外、同じ client の 2 つのタブなど）、本体は誤りで応答する。誤りの文言は画面に出せる日本語である。
  Edit と同じく、ループの上から呼ぶと ErrEditInHandler を返す。
- `func (s *Server) StartInput(ctx context.Context, p ext.InputAskParams) (*InputQuestion, error)`: AskInput と同じ input/ask を送り、本体が問いを受け取ったら、利用者の答えを待たずに戻る。答えは、返した問いの
  Answer で待つ。本体が問いを断ったら（改行を含む Title、input/ask を扱わない古い本体など）、その誤りを返す。
- `func (s *Server) TextObject(id string, h TextObjectHandler)`: 宣言ファイルの contributes.textObjects に書いた id のテキストオブジェクトのハンドラーを登録する。
  同じ id を 2 回登録するか（TextObjectAsync との重複を含む）、Serve の後に呼ぶと panic する。
- `func (s *Server) TextObjectAsync(id string, h AsyncTextObjectHandler)`: TextObject の非同期版である。
- `func (s *Server) UpdateBuffer(ctx context.Context, p ext.BufferUpdateParams) (ext.BufferUpdateResult, error)`: 本体へ buffer/update を送り、CreateBuffer で作ったバッファの中身を置き換えさせる。応答は置き換えた後のバージョン番号である。
  p.Title と p.FileType（API 0.28.0 から）を付けると、名前とファイルの種類も差し替えさせる（ext.`vi-imitation --docs extension-types BufferUpdateParams`）。
  p が ext.BufferUpdateParams.Validate を通らなければ、送らずにその誤りを返す。
  Edit と同じく、ループの上から呼ぶと ErrEditInHandler を返す。
- `func (s *Server) UpdateView(p ext.ViewUpdateParams) error`: 本体へ view/update を送り、開いたポップアップの部品の中身を置き換えさせる。応答は待たない。どこから呼んでもよい。
  p が ext.ViewUpdateParams.Validate を通らなければ、送らずにその誤りを返す。
  切り替えの部品（ext.ViewSwitcher（switcher））の 1 つの子だけを置き換えるときは、p.Child にその子の ID を入れる（API 0.23.0 から）。
- `func (s *Server) WaitBuffer(ctx context.Context, id ext.BufferID, version ext.Version) (*Buffer, error)`: バッファ id の複製が、バージョン番号 version 以降になるまで待ち、その時点の複製の Clone を返す。
  既にそうなっていれば待たずに返す。
  editor/open（OpenEditor）の応答を受け取った後に、本体が先に送った buffer/open の処理を待つのに使う。
  本体が buffer/edit を適用した後の buffer/change を待つのにも使える。

#### `server.ShutdownEvent`

本体から shutdown を受け取ったことを表す。
中身は無いが、後から項目を足せるように構造体にしている。


#### `server.SignatureHelpHandler`

signatureHelp/request に答えるハンドラーである。
b は p.Buffer の写しで、その版は p.Version と一致する。シグネチャが無ければ、OK を true にして Label を空にするか、OK を false にする。

`type SignatureHelpHandler func(ctx context.Context, b *Buffer, p *ext.SignatureHelpParams) (ext.SignatureHelpResult, error)`


#### `server.TextLog`

テキストの部品へ書き足す中身の写しである。

- `func NewConsoleLog(s *Server, prompt string) *TextLog`: 書き足すテキストと入力の行の組（ext.ViewConsole（console））の出力の写しを作る。
  NewTextLog と同じく使い、Open が open に渡す部品と、Open と Rebind が送る view/update の部品を、出力を写しの中身にし、
  入力の行の前置きを prompt にした console の部品にする（view/update が前置きを空にしないため）。
  入力の行の最初の中身（ext.ViewComponent.Input）と入力の履歴（History）は、Open の open の中で、受け取った部品に入れてから開く。
  履歴は、view/select で受けた中身を ext.AppendConsoleHistory で積んでおいたものを渡すと、閉じる前と同じになる。
  prompt が改行を含むと、開く部品が ext.ViewComponent.Validate を通らない。
- `func NewTextLog(s *Server) *TextLog`: s の上の空の写しを作る。行数の上限は本体と同じ値（ext.ViewTextMaxLines（10000））である。
- `func (t *TextLog) Append(text, style string) error`: text を写しに足す。style は 7.1 の色の名前で、空でなければ text の全体にその色を付ける。
  結びついていれば、錠を持ったまま view/append（結びついた部品と子）を送る。開き直している最中（Open）なら、送らずに
  「開いている間の書き足し」に積み、開き終えたときに送る。送る順は呼んだ順である。
  text が不正な UTF-8 を含めば、何もせずに誤りを返す。誤りは、送れなかったとき（接続が無いとき）にも返すが、写しには足してある。
- `func (t *TextLog) Attached() (view ext.ViewID, child string, ok bool)`: 結びついた部品と子を返す。結びついていなければ ok が false である。
  部品が閉じた（view/closed を受けた）後と、別の写しが同じ部品に付け替えた後は、結びついていない。
- `func (t *TextLog) Detach()`: 結びつきを外す。その後の Append は写しにだけ足す。
  開き直している最中（Open が open を呼んでいる間）に呼ぶと、Open は open が戻っても結びつけず、その間の書き足しも送らない
  （開いた部品は、拡張機能の側で閉じる）。
- `func (t *TextLog) Open(open func(ext.ViewComponent) (ext.ViewID, error), child string) error`: 写しの中身を部品にして開き直し、開いた部品に結びつける。
- `func (t *TextLog) Rebind(view ext.ViewID, child string) error`: 開いている部品 view に結びつけ直し、写しの中身で部品の中身を置き換える。
  錠の中で、前の結びつきと、同じ部品に結びついていた別の写しを外し、写しの中身を部品にした view/update を送り、結びつける。
  view/update と view/append を同じ錠の中で送るので、付け替えの前の書き足しは view/update の中身に入り、後の書き足しは
  view/update の後の view/append になる。部品が既に閉じていれば、何も送らずに結びつけない。

#### `server.TextObjectHandler`

textObject/resolve に答えるハンドラーである。
b は p.Buffer の複製で、そのバージョン番号は p.Version と一致する。
返した result の Version は、Server が p.Version で上書きする。

`type TextObjectHandler func(ctx context.Context, b *Buffer, p *ext.TextObjectResolveParams) (ext.TextObjectResolveResult, error)`


#### `server.ViewEvent`

本体からポップアップの利用者の操作の知らせ（view/closed、view/select、input/change、view/key、view/expand、
view/tabChange）を受け取ったことを表す。

- `Kind ViewEventKind`
- `View ext.ViewID`: ポップアップの ID である。
- `Item string`: 選んだ項目の ID か、入力の行の中身である。ViewClosed では空である。
- `Key string`: ViewKey のときの contributes.popupKeys の項目の ID である。
- `Expanded bool`: ViewExpanded のときの、項目を開いたかどうかである。
- `Seq uint64`: ViewInputChanged のときの input/change の番号である（ext.InputChangeParams.Seq）。
  ファインダー（ext.ViewFinder（finder））の一覧を返す view/update の Seq に入れる。
  ViewKey のときは、Cursor を数えた中身を置いた view/update の Seq である（ext.ViewKeyParams.Seq。API 0.41.0 で足した）。
  開いたときの中身と、Seq を付けない view/update の中身では 0 である。
- `Input string`: ファインダーの ViewSelected と ViewKey のときの、入力の行の中身である。
- `Selection uint64`: ViewSelected のときの選択の番号である（ext.ViewSelectParams.Selection）。Execute に渡す。
- `Buffer ext.BufferID`: ViewTabChanged のときの、替わった後のタブのバッファの番号である。
- `Child string`: 切り替えの部品（ext.ViewSwitcher（switcher））の中の知らせ（ViewSelected、ViewInputChanged、ViewKey、ViewExpanded）なら、
  その子の ID である。ViewChildSelected では選んだ子の ID である。ほかでは空である（API 0.23.0 で足した）。
- `Register string`: ViewKey のときの、利用者がキーの前に付けたレジスターの名前（"ac の "a"）である。付けなければ空である
  （ext.ViewKeyParams.Register。API 0.25.0 で足した）。レジスターへ入れるキーは、これを SetRegisterAsync の Register に入れる。
- `Origin uint64`: ViewKey のときの、本体がそのキーに付けた番号である（ext.ViewKeyParams.Origin。API 0.25.0 で足した）。
  そのキーの結果として入れる register/set の Origin に入れると、本体はキーを打った client へメッセージとクリップボードを送る。
- `Sync bool`: 本体がマクロとドットリピートの再生中に view/keySync で送り、応答を待っている ViewKey であることを表す
  （宣言ファイルの popupKeys の Sync。API 0.25.0 で足した）。フックは Defer で応答を後に回し、結果を応答で返す。
  ViewSelected では、本体が再生中に view/selectSync で送り、応答を待っていることを表す（API 0.44.0 で足した）。
  フックは Defer で応答を後に回し、選んだ項目への処理を終えてから応答する。
- `Cursor *ext.Position`: ViewKey のときの、テキストの部品（ext.ViewText（text）。切り替えの部品の子を含む）の中で打ったキーの、打った時点の
  カーソルの位置（Highlights と同じく、元の Text の行と、行の中のバイト）である（ext.ViewKeyParams.Cursor。API 0.41.0 で足した）。
  どの中身で数えたかは Seq で見分ける。ほかの部品と、0.40.0 までの本体と、元の Text に当たる行が無い所では nil である。
  nil なら位置が分からないものとして扱う。
- `func (e *ViewEvent) Defer() ViewKeyReply`: Sync の ViewKey（view/keySync）か ViewSelected（view/selectSync）の応答を後に回し、応答する関数を返す。フックの中で呼ぶ。
  Sync でない知らせでは nil を返す（拡張機能は、そのときは SetRegisterAsync で入れる）。
  ViewSelected では、返した関数に渡す結果を読まない。選んだ項目への処理（editor/open など）を終えてから呼ぶ。
  返した関数は必ず 1 回呼ぶ。呼ばないと、本体は再生の期限まで待ち、その位置で再生を止める。

#### `server.ViewEventKind`

ViewEvent の種類である。

`type ViewEventKind int`

- `ViewClosed`: view/closed である。利用者か本体がポップアップを閉じた。
- `ViewSelected`: view/select である。Item に項目の ID（入力の行では中身）が入る。
- `ViewInputChanged`: input/change である。Item に入力の行の中身が入る。
- `ViewKey`: view/key である。Key に contributes.popupKeys の項目の ID が、Item にカーソルの行の項目の ID が入る。
- `ViewExpanded`: view/expand である。Item に開閉した木の項目の ID が、Expanded に開いたかどうかが入る。
- `ViewTabChanged`: view/tabChange である（API 0.10.0 で足した）。分割したペインを開いた元の client のカーソルのあるタブが替わった。
  Buffer にそのタブのバッファの番号が、Item にそのファイルの絶対パス（ファイルでなければ空）が入る（ext.ViewTabChangeParams）。
- `ViewChildSelected`: view/childSelect である（API 0.23.0 で足した）。利用者が切り替えの部品の子を切り替えた。
  Child に選んだ子の ID が入る（ext.ViewChildSelectParams）。

#### `server.ViewKeyReply`

view/keySync に応答する関数である（ViewEvent.Defer）。1 回だけ呼ぶ。どの goroutine から呼んでもよい。
res.Register が CheckRegisterSet を通らなければ、Register を省いた結果で応答し（本体は再生を続ける）、その誤りを返す。

`type ViewKeyReply func(res ext.ViewKeyResult) error`


#### `server.WindowChangeEvent`

本体から window/change を受け取ったことを表す。

- `Params ext.WindowChangeParams`: 受け取った知らせである。Params.Closed が true なら、窓が無くなった。
  帯を送るときは、Params.Seq を ext.BandSetParams.Seq に書く（本体が、古い知らせから作った帯を捨てる）。
- `Buffer *Buffer`: 窓のバッファの複製である。持っていない（拡張機能へ送っていないバッファ、窓が無くなった）なら nil である。
  フックが戻るまでの間だけ内容を保つ。
  本体は window/change より前にそれまでの buffer/change を送るので、複製のバージョン番号はふつう Params.Version と同じである。
  差分が欠けて buffer/open の送り直しを待っている間は、複製が古いことがある（Buffer.Version で確かめる）。
<!-- generated:server-api:end -->
