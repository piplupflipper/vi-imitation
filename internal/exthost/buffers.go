package exthost

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/internal/buffer"
)

// ErrBufferState は、バッファの開閉や版の並びが食い違っていることを表す（開いていないバッファの変更、同じバッファを 2 回開くなど）。
// 呼び出し側の誤りであり、このとき拡張機能へは何も送らない。
var ErrBufferState = errors.New("exthost: inconsistent buffer state")

// BufferSnapshot は、バッファを開いた時点の全文と付随する情報である。
type BufferSnapshot struct {
	ID ext.BufferID
	// Path は、バッファに対応するファイルのパスである。ファイルに対応しないバッファでは空。
	Path string
	// FileType は、ファイルの種類（"markdown" など）である。決まらなければ空。
	FileType string
	// Version は、Text の時点のバージョン番号である。
	Version uint64
	// Text は、バッファの全文である。internal/buffer の Buffer.Text が返すもの（末尾の改行を含まない）を渡す。
	Text string
	// NoFinalNewline は、ファイルへ書き出したときに最後の行の後に改行が付かないことを表す。
	// internal/buffer の Buffer.FinalNewline が false を返すバッファと、行の無いバッファ（Buffer.NoLines）で true にする。
	// ゼロ値（false）は改行が付くことを表し、拡張機能へは ext.BufferOpenParams の FinalNewline を true にして送る。
	NoFinalNewline bool
}

// WithheldReason は、本体がバッファを拡張機能へ送っていない理由である（基本設計 5.3）。
type WithheldReason int

const (
	// NotWithheld は、バッファを拡張機能へ送っていることを表す（開いていないバッファにも使う）。
	NotWithheld WithheldReason = iota
	// WithheldInvalidUTF8 は、バッファが不正な UTF-8 を含むので送っていないことを表す。
	WithheldInvalidUTF8
	// WithheldTooLarge は、全文を送る buffer/open が、拡張機能が読める 1 件のメッセージの上限（[Config.MaxBufferMessageBytes]）を
	// 超えるので送っていないことを表す（#385）。
	WithheldTooLarge
)

// openMessageOverhead は、buffer/open の 1 件の本文のうち、全文とパスとファイルの種類の文字列の中身を除いた部分の、
// バイト数の見積もりである。JSON-RPC の包みと項目の名前と 2 つの番号（最大で 20 桁ずつ）で 170 バイトほどなので、余裕を持たせた。
const openMessageOverhead = 512

// editMessageOverhead は、buffer/change の編集 1 件のうち、Text の中身を除いた部分のバイト数の見積もりである。
// 項目の名前と括弧で 71 バイト、4 つの位置の数（最大で 19 桁ずつ）で 76 バイトなので、余裕を持たせた。
const editMessageOverhead = 160

// document は、Host が持つバッファの写しである。
// 再起動した拡張機能と buffer/resync に全文を送るために、本体のバッファと同じ内容を保つ。
type document struct {
	id       ext.BufferID
	path     string
	fileType string
	version  ext.Version
	// lines は、テキストを "\n" で分けた行である。少なくとも 1 要素を持つ。
	lines []string
	// finalNewline は、書き出したときに最後の行の後に改行が付くかどうかである。
	finalNewline bool
	// textStats は、lines の不正な UTF-8 の行の数と、全文を JSON の文字列にしたときのバイト数である。
	// 編集のたびに、触った行の分だけ数え直す（[applyEditsCounting]）。
	// 不正な UTF-8 の行が 1 つでもあるか、全文を送る buffer/open が limit を超える間は、拡張機能へバッファを送らない（withheld）。
	textStats
	// limit は、拡張機能へ送る 1 件のメッセージの本文の上限のバイト数である（[Config.MaxBufferMessageBytes]）。
	limit int
}

// textStats は、行の並びの、拡張機能へ送れるかどうかを決める数である。
type textStats struct {
	// invalid は、不正な UTF-8 を含む行の数である。
	invalid int
	// jsonBytes は、行を "\n" でつないだ全文を encoding/json で JSON の文字列にしたときの、前後の引用符を除いたバイト数である。
	// 全文が正しい UTF-8 なら正確な値で、不正なバイトは 1 バイトに数える（そのときは送らないので、近似でよい）。
	jsonBytes int
}

func (s textStats) add(o textStats) textStats {
	return textStats{invalid: s.invalid + o.invalid, jsonBytes: s.jsonBytes + o.jsonBytes}
}

func (s textStats) sub(o textStats) textStats {
	return textStats{invalid: s.invalid - o.invalid, jsonBytes: s.jsonBytes - o.jsonBytes}
}

// withheld は、写しを拡張機能へ送らないバッファかどうかを返す（基本設計 4.1、5.3）。理由は [document.reason] が返す。
func (d *document) withheld() bool { return d.reason() != NotWithheld }

// reason は、写しを拡張機能へ送らない理由を返す。両方に当たるなら不正な UTF-8 を返す。
//
// 不正な UTF-8: JSON の文字列は不正なバイトを表せず、encoding/json は U+FFFD（3 バイト）に置き換えて送るので、
// 送ると本体と拡張機能の複製で行頭からのバイト数がずれる。
// 送らなければ、拡張機能はそのバッファの複製を持たないので、位置が食い違うことは無い。
//
// 大きすぎる: 拡張機能は上限を超えるメッセージを読めず、接続の誤りで終わる。
// 起動し直すたびに同じ全文を受け取って終わるので、失敗が続いて無効になる（#385）。
func (d *document) reason() WithheldReason {
	switch {
	case d.invalid > 0:
		return WithheldInvalidUTF8
	case d.openMessageBytes() > d.limit:
		return WithheldTooLarge
	}
	return NotWithheld
}

// openMessageBytes は、このバッファの buffer/open の 1 件の本文のバイト数の見積もり（実際より小さくならない）を返す。
func (d *document) openMessageBytes() int {
	return openMessageOverhead + jsonEscapedLen(d.path) + jsonEscapedLen(d.fileType) + d.jsonBytes
}

// changeMessageBytes は、編集の列 edits を送る buffer/change の 1 件の本文のバイト数の見積もり（実際より小さくならない）を返す。
func changeMessageBytes(edits []ext.Edit) int {
	n := openMessageOverhead
	for _, e := range edits {
		n += editMessageOverhead + jsonEscapedLen(e.Text)
	}
	return n
}

// measure は、行の並び lines の [textStats] を返す。lines は少なくとも 1 要素を持つ。
// "\n" は多バイト文字の一部にならないので、テキスト全体が正しい UTF-8 であることと、各行が正しいことは同じである。
// 行の間の "\n" は、JSON で "\n" の 2 バイトになる。
func measure(lines []string) textStats {
	s := textStats{jsonBytes: 2 * (len(lines) - 1)}
	for _, l := range lines {
		valid, n := measureLine(l)
		if !valid {
			s.invalid++
		}
		s.jsonBytes += n
	}
	return s
}

// measureLine は、s が正しい UTF-8 かどうかと、[jsonEscapedLen] の値を、s を 1 回なめて返す。
// 編集のたびに触った行を数え直すので、検査と数えを別々になめると、1 行がとても長いバッファで 1 キーごとの手間が倍になる（#385 のレビュー）。
func measureLine(s string) (valid bool, n int) {
	valid, n = true, len(s)
	i := 0
	for {
		// ASCII の並びは、表を引くだけの短いループで数える（ほとんどのテキストはここで済む）。
		for ; i < len(s) && s[i] < utf8.RuneSelf; i++ {
			n += int(jsonExtra[s[i]])
		}
		if i >= len(s) {
			return valid, n
		}
		r, size := utf8.DecodeRuneInString(s[i:])
		switch {
		case r == utf8.RuneError && size == 1:
			// 不正なバイトは 1 バイトに数える。
			valid = false
		case r == 0x2028 || r == 0x2029:
			// U+2028 と U+2029（3 バイト）は、16 進で逃がした 6 バイトになる。
			n += 3
		}
		i += size
	}
}

// jsonExtra は、ASCII の各バイトが encoding/json の文字列で増やすバイト数である。
// 引用符、逆斜線、\b、\f、\n、\r、\t は 2 バイトに、ほかの制御文字と、HTML のために逃がす <、>、& は、16 進の逃がし方（逆斜線、u、16 進の 4 桁）の 6 バイトになる。
// 0x80 以上の添字は使わない（0 のまま）。256 個にしたのは、バイトで引くときの範囲の検査を省くためである。
var jsonExtra = func() (t [256]uint8) {
	for c := range utf8.RuneSelf {
		switch {
		case c == '"' || c == '\\' || c == '\b' || c == '\f' || c == '\n' || c == '\r' || c == '\t':
			t[c] = 1
		case c < 0x20 || c == '<' || c == '>' || c == '&':
			t[c] = 5
		}
	}
	return t
}()

// jsonEscapedLen は、s を encoding/json（json.Marshal）で JSON の文字列にしたときの、前後の引用符を除いたバイト数を返す。
// s が正しい UTF-8 なら json.Marshal の結果と一致する。不正なバイトは 1 バイトに数える（json.Marshal では U+FFFD を 16 進で逃がした 6 バイトになる）。
func jsonEscapedLen(s string) int {
	_, n := measureLine(s)
	return n
}

func (d *document) openParams() ext.BufferOpenParams {
	finalNewline := d.finalNewline
	return ext.BufferOpenParams{
		Buffer:       d.id,
		Path:         d.path,
		FileType:     d.fileType,
		Version:      d.version,
		Text:         strings.Join(d.lines, "\n"),
		FinalNewline: &finalNewline,
	}
}

// Withheld は、開いているバッファ id を拡張機能へ送っていない（不正な UTF-8 を含むか、大きすぎる）かどうかを返す（基本設計 4.1、5.3）。
// 開いていないバッファなら false を返す。
//
// イベントループは、送っていないバッファについて、拡張機能の表示のデータ（色、診断、印）を消して受け取らず、
// motion/resolve などの問い合わせを送らずに失敗させ、command/execute には params の Withheld を立てて送る。
func (h *Host) Withheld(id ext.BufferID) bool {
	return h.WithheldReason(id) != NotWithheld
}

// WithheldReason は、開いているバッファ id を拡張機能へ送っていない理由を返す。送っているか、開いていないバッファなら [NotWithheld] を返す。
// イベントループは、送っていないために操作が失敗したときの文言と、大きすぎて送らなくなったことの知らせ（#385）に使う。
func (h *Host) WithheldReason(id ext.BufferID) WithheldReason {
	h.mu.Lock()
	defer h.mu.Unlock()
	d, ok := h.docs[id]
	if !ok {
		return NotWithheld
	}
	return d.reason()
}

// OpenBuffer は、バッファを開いたことを知らせる。
// 稼働中の拡張機能へ buffer/open で全文を送り、ファイルの種類の契機が成り立つ未起動の拡張機能を起動する（FR-14）。
// 起動中の拡張機能には、稼働中になった時点で全文を送る。
// 全文が不正な UTF-8 を含むか、buffer/open が [Config.MaxBufferMessageBytes] を超えるなら、buffer/open を送らない
// （[document.withheld]。基本設計 4.1、5.3。#385）。
// 起動の契機は、送るかどうかに依らず同じに扱う。
// 同じ ID のバッファが既に開いていれば、何もせずに [ErrBufferState] を包んだ誤りを返す。
//
// req: FR-14, FR-16, FR-345
func (h *Host) OpenBuffer(s BufferSnapshot) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closing {
		return ErrClosed
	}
	if _, ok := h.docs[s.ID]; ok {
		return fmt.Errorf("%w: buffer %d is already open", ErrBufferState, s.ID)
	}
	d := &document{
		id:       s.ID,
		path:     s.Path,
		fileType: s.FileType,
		version:  ext.Version(s.Version),
		lines:    strings.Split(s.Text, "\n"),

		finalNewline: !s.NoFinalNewline,
		limit:        h.cfg.MaxBufferMessageBytes,
	}
	d.textStats = measure(d.lines)
	h.docs[s.ID] = d
	if !d.withheld() {
		h.broadcastLocked(ext.MethodBufferOpen, d.openParams())
	}
	h.activateLocked(ext.ActivationFileType, s.FileType)
	return nil
}

// ChangeBuffer は、バッファに変更を適用したことを知らせ、稼働中の拡張機能へ buffer/change で差分を送る（FR-16）。
// c は、internal/buffer の Apply、Undo、Redo が返したものをそのまま渡す。
// 写しへの適用は、編集が触る行だけを置き換える。行の数が変わらない編集（行の中の挿入と削除）の手間は、バッファの大きさに依らない。
//
// c.Before が Host の知っているバージョン番号と一致しないか、c.Edits を写しに適用できなければ、
// 何も送らずに [ErrBufferState] を包んだ誤りを返す。
// c.Before と c.After が等しい（何も変わらなかった）なら何もしない。
//
// 不正な UTF-8 を含むバッファと大きすぎるバッファは拡張機能へ送らない（[document.withheld]。基本設計 4.1、5.3）ので、
// 送るものは変更の前後で次のように変わる。
//
//   - 前後とも送れる: buffer/change で差分を送る。ただし途中の編集の Text が不正なバイトを含むか、
//     差分の buffer/change が [Config.MaxBufferMessageBytes] を超えるなら、buffer/open で全文を送る（全文は上限に収まる）
//   - 変更で送れなくなった（不正なバイトが入った、上限を超えた）: buffer/close を送り、拡張機能に複製を捨てさせる
//   - 変更で送れるようになった: buffer/open で全文を送る
//   - 前後とも送れない: 何も送らない
//
// req: FR-16, FR-345
func (h *Host) ChangeBuffer(id ext.BufferID, c buffer.Change) error {
	edits := make([]ext.Edit, len(c.Edits))
	for i, e := range c.Edits {
		edits[i] = toExtEdit(e)
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closing {
		return ErrClosed
	}
	d, ok := h.docs[id]
	if !ok {
		return fmt.Errorf("%w: buffer %d is not open", ErrBufferState, id)
	}
	if ext.Version(c.Before) != d.version {
		return fmt.Errorf("%w: buffer %d: change from version %d, host has %d", ErrBufferState, id, c.Before, d.version)
	}
	if c.Before == c.After {
		return nil
	}
	if c.After < c.Before {
		return fmt.Errorf("%w: buffer %d: version goes back from %d to %d", ErrBufferState, id, c.Before, c.After)
	}
	// 失敗しても applyEditsCounting は内容を戻すが、配列を取り替えていることがあるので、戻り値を常に写しにする。
	wasWithheld := d.withheld()
	lines, delta, err := applyEditsCounting(d.lines, edits, d.invalid)
	d.lines = lines
	if err != nil {
		return fmt.Errorf("%w: buffer %d: %w", ErrBufferState, id, err)
	}
	d.textStats = d.add(delta)
	d.version = ext.Version(c.After)
	switch {
	case wasWithheld && d.withheld():
		// 送っていないバッファのまま。何も送らない。
	case wasWithheld:
		// 不正なバイトが無くなったか、上限に収まった。拡張機能は複製を持っていないので、全文を送る。
		h.broadcastLocked(ext.MethodBufferOpen, d.openParams())
	case d.withheld():
		// 不正なバイトが入ったか、上限を超えた。拡張機能に複製を捨てさせる。
		h.broadcastLocked(ext.MethodBufferClose, ext.BufferCloseParams{Buffer: id})
	case !validEditTexts(edits):
		// 前後とも正しいが、途中の編集が不正なバイトを挿入して後の編集で消している。
		// その編集の Text は JSON で置き換わるので、差分ではなく全文を送る。
		h.broadcastLocked(ext.MethodBufferOpen, d.openParams())
	case changeMessageBytes(edits) > d.limit:
		// 差分が上限を超える（大きな貼り付けを同じトランザクションで消した、多くの行の置換）。全文は上限に収まるので、全文を送る。
		h.broadcastLocked(ext.MethodBufferOpen, d.openParams())
	default:
		h.broadcastLocked(ext.MethodBufferChange, ext.BufferChangeParams{
			Buffer:      id,
			FromVersion: ext.Version(c.Before),
			ToVersion:   ext.Version(c.After),
			Edits:       edits,
		})
	}
	return nil
}

// validEditTexts は、編集の列のすべての Text が正しい UTF-8 かどうかを返す。
func validEditTexts(edits []ext.Edit) bool {
	for _, e := range edits {
		if !utf8.ValidString(e.Text) {
			return false
		}
	}
	return true
}

// CloseBuffer は、バッファを閉じたことを知らせ、稼働中の拡張機能へ buffer/close を送る。
// 開いていないバッファなら [ErrBufferState] を包んだ誤りを返す。
// 拡張機能へ送っていないバッファ（不正な UTF-8 を含むもの）なら、buffer/close も送らない。
func (h *Host) CloseBuffer(id ext.BufferID) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closing {
		return ErrClosed
	}
	d, ok := h.docs[id]
	if !ok {
		return fmt.Errorf("%w: buffer %d is not open", ErrBufferState, id)
	}
	delete(h.docs, id)
	if d.withheld() {
		return nil
	}
	h.broadcastLocked(ext.MethodBufferClose, ext.BufferCloseParams{Buffer: id})
	return nil
}

// UpdateBuffer は、開いているバッファのパスとファイルの種類が変わったことを知らせる（別名での保存、:set filetype= など）。
// 稼働中の拡張機能へ、新しいパスとファイルの種類で buffer/open を送り直す（拡張機能は持っている内容を置き換える。[ext.BufferOpenParams]）。
// 新しいファイルの種類の契機が成り立つ未起動の拡張機能を起動する（FR-14）。
// 拡張機能へ送っていないバッファ（不正な UTF-8 を含むもの、大きすぎるもの）なら、記録だけ変えて buffer/open は送らない。
// 長いパスで buffer/open が上限を超えるようになったら buffer/close を送る（[Host.resendLocked]）。
// 開いていないバッファなら [ErrBufferState] を包んだ誤りを返す。
//
// req: FR-14
func (h *Host) UpdateBuffer(id ext.BufferID, path, fileType string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closing {
		return ErrClosed
	}
	d, ok := h.docs[id]
	if !ok {
		return fmt.Errorf("%w: buffer %d is not open", ErrBufferState, id)
	}
	if d.path == path && d.fileType == fileType {
		return nil
	}
	wasWithheld := d.withheld()
	d.path, d.fileType = path, fileType
	h.resendLocked(d, wasWithheld)
	h.activateLocked(ext.ActivationFileType, fileType)
	return nil
}

// resendLocked は、全文の送り直しが要る属性（パス、ファイルの種類、finalNewline）を変えた写し d を、稼働中の拡張機能へ送り直す。
// wasWithheld は、変える前に送っていなかったかどうかである。
// 変えた後に送らないバッファなら、変える前に送っていれば buffer/close を送り、送っていなければ何も送らない。
// 変えた後に送るバッファなら、buffer/open を送る（拡張機能は持っている内容を置き換える。[ext.BufferOpenParams]）。
func (h *Host) resendLocked(d *document, wasWithheld bool) {
	switch {
	case d.withheld() && !wasWithheld:
		h.broadcastLocked(ext.MethodBufferClose, ext.BufferCloseParams{Buffer: d.id})
	case !d.withheld():
		h.broadcastLocked(ext.MethodBufferOpen, d.openParams())
	}
}

// SetFinalNewline は、開いているバッファを書き出したときに最後の行の後に改行が付くかどうかが変わったことを知らせる
// （末尾の改行を補う設定を利用者が切り替えた場合など）。
// finalNewline は、BufferSnapshot の NoFinalNewline の逆で、行の無いバッファになったとき、そうでなくなったときにも変わる。
// 値が変わったなら、稼働中の拡張機能へ buffer/open を送り直す（拡張機能は持っている内容を置き換える。[ext.BufferOpenParams]）。
// 変わらなければ何もしない。拡張機能へ送っていないバッファ（不正な UTF-8 を含むもの、大きすぎるもの）なら、記録だけ変えて送らない。
// 開いていないバッファなら [ErrBufferState] を包んだ誤りを返す。
func (h *Host) SetFinalNewline(id ext.BufferID, finalNewline bool) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closing {
		return ErrClosed
	}
	d, ok := h.docs[id]
	if !ok {
		return fmt.Errorf("%w: buffer %d is not open", ErrBufferState, id)
	}
	if d.finalNewline == finalNewline {
		return nil
	}
	wasWithheld := d.withheld()
	d.finalNewline = finalNewline
	h.resendLocked(d, wasWithheld)
	return nil
}

// resync は、拡張機能からの buffer/resync に応じ、そのバッファの全文を buffer/open で送り直す。
// 閉じたバッファか、拡張機能へ送っていないバッファ（不正な UTF-8 を含むもの、大きすぎるもの）か、既に終わらせたプロセスからの要求なら何もしない。
// 送っていないバッファへの要求は、送らなくなる前の差分の欠けで、buffer/close と行き違ったものである。
//
// req: FR-16
func (h *Host) resync(e *extension, r *run, p ext.BufferResyncParams) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if e.run != r || e.state != StateRunning {
		return
	}
	d, ok := h.docs[p.Buffer]
	if !ok || d.withheld() || !e.syncsBuffers() {
		return
	}
	id := e.spec.Manifest.ID
	h.log.Info("extension requested resync", "extension", id, "buffer", p.Buffer, "extension_version", p.Version, "host_version", d.version)
	h.notifyLocked(id, r, ext.MethodBufferOpen, d.openParams())
}

// broadcastLocked は、稼働中のすべての拡張機能へ、バッファの同期の通知（buffer/open、buffer/change、buffer/close、buffer/didSave）を送る。
// 宣言ファイルの noBufferSync の拡張機能（[extension.syncsBuffers] が false）へは送らない（#367）。
// 送信は列に積むだけで待たないので、Host.mu を持ったまま呼んでよい。
// 積む順が Host.mu の中で決まるので、稼働中になったときの全文と、その後の差分の順が入れ替わることは無い。
//
// req: FR-229
func (h *Host) broadcastLocked(method string, params any) {
	for _, e := range h.order {
		if e.state == StateRunning && e.run != nil && e.syncsBuffers() {
			h.notifyLocked(e.spec.Manifest.ID, e.run, method, params)
		}
	}
}

// notifyLocked は、プロセス r の拡張機能へ通知を送る。失敗（接続の終了）は記録だけする。監視の goroutine が異常として扱う。
//
// 送る前に、送信の列に残っている量が [Config.MaxOutboxBytes] を超えていたら、送らずに r を異常とする（[ErrOutboxFull]）。
// 判断は拡張機能ごとに行うので、標準入力を読まない拡張機能が、他の拡張機能を巻き込むことは無い。
// 列が空なら上限より大きいメッセージも送るので、大きなバッファの全文で、読んでいる拡張機能を異常とすることは無い。
func (h *Host) notifyLocked(id string, r *run, method string, params any) {
	if queued := r.conn.OutboxBytes(); queued > h.cfg.MaxOutboxBytes {
		r.fail(fmt.Errorf("%w: %d bytes queued, limit %d", ErrOutboxFull, queued, h.cfg.MaxOutboxBytes))
		return
	}
	if err := r.conn.Notify(method, params); err != nil {
		h.log.Debug("notify extension failed", "extension", id, "method", method, "error", err)
	}
}

// sortedDocsLocked は、開いているバッファの写しを ID の順に返す。
func (h *Host) sortedDocsLocked() []*document {
	docs := make([]*document, 0, len(h.docs))
	for _, d := range h.docs {
		docs = append(docs, d)
	}
	slices.SortFunc(docs, func(a, b *document) int {
		switch {
		case a.id < b.id:
			return -1
		case a.id > b.id:
			return 1
		}
		return 0
	})
	return docs
}

func toExtEdit(e buffer.Edit) ext.Edit {
	return ext.Edit{
		Range: ext.Range{
			Start: ext.Position{Line: e.Range.Start.Line, Byte: e.Range.Start.Byte},
			End:   ext.Position{Line: e.Range.End.Line, Byte: e.Range.End.Byte},
		},
		Text: e.Text,
	}
}

// applyEdits は、行の配列 lines に、逐次の数え方の編集の列を先頭から順に適用した結果を返す。
// 誤りの扱いと lines の配列の扱いは [applyEditsCounting] と同じである。
func applyEdits(lines []string, edits []ext.Edit) ([]string, error) {
	// 増減は捨てるので、不正な UTF-8 の行の数はどの値でもよい。
	lines, _, err := applyEditsCounting(lines, edits, 0)
	return lines, err
}

// applyEditsCounting は、行の配列 lines に、逐次の数え方の編集の列を先頭から順に適用した結果と、
// [textStats]（不正な UTF-8 を含む行の数と、JSON の文字列にしたときのバイト数）の増減を返す。
// lines の配列をその場で書き換える（返す値は lines と同じ配列を指すことがある）。
// 編集ごとに、触る行だけを置き換えるので、手間は触る行の数と、行の数が変わるときの後ろの行の移動に比例する。
// 増減も、置き換えた行と置き換える前の行だけを調べて数える。
// invalid は、lines の不正な UTF-8 の行の数である。lines の全体が正しい UTF-8 の間の 1 行の中の編集は、
// 行の全体を数え直さずに、消す範囲と入れる文字列だけを数える（[inLineDelta]）。
//
// 位置が行の外を指すか、終わりが始まりより前にあれば、それまでの編集を戻して誤りを返す。
// このとき lines の内容は呼んだ前と同じで、増減は 0 である。
// UTF-8 の文字の途中かどうかは検査しない（写しに送る変更は、本体のバッファが検査済みである）。
func applyEditsCounting(lines []string, edits []ext.Edit, invalid int) ([]string, textStats, error) {
	type undo struct {
		at, n int
		old   []string
	}
	var undos []undo
	var delta textStats
	for i, e := range edits {
		s, end := e.Range.Start, e.Range.End
		var err error
		switch {
		case !validPos(lines, s) || !validPos(lines, end):
			err = fmt.Errorf("edit %d: position out of range", i)
		case end.Line < s.Line || (end.Line == s.Line && end.Byte < s.Byte):
			err = fmt.Errorf("edit %d: range end before start", i)
		}
		if err != nil {
			for k := len(undos) - 1; k >= 0; k-- {
				u := undos[k]
				lines = slices.Replace(lines, u.at, u.at+u.n, u.old...)
			}
			return lines, textStats{}, err
		}
		joined := lines[s.Line][:s.Byte] + e.Text + lines[end.Line][end.Byte:]
		repl := strings.Split(joined, "\n")
		old := slices.Clone(lines[s.Line : end.Line+1])
		if d, ok := inLineDelta(lines[s.Line], s.Byte, end.Byte, e.Text, invalid+delta.invalid == 0 && s.Line == end.Line); ok {
			delta = delta.add(d)
		} else {
			delta = delta.add(measure(repl)).sub(measure(old))
		}
		undos = append(undos, undo{at: s.Line, n: len(repl), old: old})
		lines = slices.Replace(lines, s.Line, end.Line+1, repl...)
	}
	return lines, delta, nil
}

// inLineDelta は、正しい UTF-8 の行 line の from から to までを text に置き換える 1 行の中の編集の、[textStats] の増減を、
// 行の全体をなめずに、消す範囲と text だけを数えて返す（#385 のレビュー。1 行がとても長いバッファで、1 キーごとに行の全体を数え直さない）。
// 使えるのは、ok が true のとき（applies が true で、text が改行を含まず正しい UTF-8 で、from と to が文字の境目のとき）だけである。
// 正しい UTF-8 の行を文字の境目で切って、正しい UTF-8 の text をはさんでも正しいままで、
// JSON のバイト数は文字ごとに決まる（U+2028 と U+2029 も 1 文字）ので、切った部分の和から差し引ける。
// applies には、写しの全体が正しい UTF-8 であること（行ごとの正しさを持たないので、全体で判断する）と、1 行の中の編集であることを渡す。
func inLineDelta(line string, from, to int, text string, applies bool) (textStats, bool) {
	if !applies || strings.Contains(text, "\n") || !runeBoundary(line, from) || !runeBoundary(line, to) {
		return textStats{}, false
	}
	valid, n := measureLine(text)
	if !valid {
		return textStats{}, false
	}
	return textStats{jsonBytes: n - jsonEscapedLen(line[from:to])}, true
}

// runeBoundary は、s の i バイト目が文字の境目（先頭、末尾、文字の先頭のバイト）かを返す。
func runeBoundary(s string, i int) bool {
	return i == len(s) || utf8.RuneStart(s[i])
}

func validPos(lines []string, p ext.Position) bool {
	return p.Line >= 0 && p.Line < len(lines) && p.Byte >= 0 && p.Byte <= len(lines[p.Line])
}
