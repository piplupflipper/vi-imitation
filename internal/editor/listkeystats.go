package editor

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/piplupflipper/vi-imitation/internal/ui"
	"github.com/piplupflipper/vi-imitation/internal/version"
)

// プレビュー付きの一覧のキーの集計（#491）。
//
// オーナーの herdr app（SSH 越し）で、プレビュー付きの一覧の j と k を押し続けると滑らかでない。手元の tmux では再現しないので、
// 実物の経路でキーがどの間隔で届き、押し続けの途中でプレビューが開いているか、どれだけの画面を送っているかを、
// 日常の配布物の記録に残して読む。
// 集計の最後の移動のキーの時刻と、押し続けの途中か（listKeyStats.held）は、プレビューを開くまでの待ち（preview.go の「開く時点」）も読む。
// 押し続けの判定を、記録の間隔の幅と同じ時刻（keyInput.at）と同じ境目（listStatsRepeat、listStatsBreak）で行い、同じ値を別に持たないためである。
//
// # 集める部品と期間
//
// プレビューの欄を持つ一覧、木、ファインダー（previewCapable）の部品ごとに、描く前（syncPreview）に初めて見たときから、
// 閉じる（closePreview）までを 1 つの期間とする。閉じたときに 1 行を書く。期間の中で移動のキーが listStatsFlushKeys 個に達したら、
// その時点で 1 行（partial が true）を書き、数を 0 から数え直す（長く開いたままの一覧の記録を、閉じるまで待たずに残すため）。
// キーごとには書かない。キーの経路では数を足すだけで、ファイルへ書くのは閉じたときと上限に達したときだけである。
//
// # 数えるもの
//
//   - 移動のキー: 部品がキーを受けて、一覧のカーソルの行（ファインダーでは一覧のバッファの行）が変わったキー（j、k、<C-n> など）。
//     時刻は、本体が client からキーを受け取った時刻（キーの列へ積んだ時刻。keyInput.at）である。処理が詰まって列に溜まった間も、
//     届いた間隔を数える
//   - キーの間隔: 前の移動のキーからの間を、25、50、100、200、500 ms 未満の 5 つの幅で数える。500 ms 以上空いたら押し続けの切れ目として
//     間隔に数えず、breaks に数える。期間の最初の移動のキーは間隔を持たない
//   - プレビューを開いた数: プレビューの中身を出した（setPreview で出すものが空でない）か、同じバッファのまま行を移した（movePreviewLine）回数
//   - 押し続けの途中で開いた数: プレビューを開いてから listStatsMidHold（300 ms）より前に、次の移動のキーが届いた回数。
//     押し続けの途中の揺れ（開くまでの待ちを超える間）で開いた回を数える。待ちは、単発の移動なら previewDelay（100 ms）、
//     押し続けの途中なら最後の移動のキーから previewHoldDelay（300 ms）である（#491）
//   - 送った画面: 期間の中で、部品を描く client（端末多重化ソフトの部品の client か、画面の中に描く編集の client）へ送った画面の数と、
//     送ったメッセージのバイト数の合計と最大（DrawMeter）。server のソケットの上の画面のメッセージ（変わった行だけを載せた JSON）の大きさで、
//     client が端末へ書くバイト数ではない。ソケットを通さない接続（1 つのプロセスで動かすとき、テスト）では分からないので bytesKnown が false
//   - 描画の長さ: その client の画面を組み立てて端末へ渡すまで（ui.Renderer.Render と Terminal.Draw）の 1 回の長さの最大
//   - キーから送り終えるまで: 移動のキーを受け取った時刻から、そのキーを映した画面を送り終えた時刻までの最大。端末が送り終えを
//     知らせられる（MeteredTerminal。server）なら送り終えた時刻、そうでなければ Terminal.Draw が戻った時刻で測る
//
// ファイルのパスと項目の文字は書かない。部品は持ち主の拡張機能の ID と種類、窓は描く画面の桁数で表す。
//
// # 置き場
//
// 状態の置き場（Config.StateDir。既定は ~/.local/state/vi-imitation）の list-keys.log に、1 行の JSON で追記する。
// 本体のログ（--log）は既定で書かず、herdr app の記録（herdr-app-server.log）は目印のファイルがあるときだけ書くので、
// 既定で残る記録として、それと同じディレクトリに別のファイルを置く。listStatsMax を超えたら .1 に移して書き直す。
// StateDir が空なら書かない。

const (
	// listStatsFileName は、集計の記録のファイルの名前である。
	listStatsFileName = "list-keys.log"
	// listStatsMax は、記録のファイルの大きさの上限である。超えたら .1 に移して書き直す。
	listStatsMax = 1 << 20
	// listStatsMidHold は、プレビューを開いてから次の移動のキーまでの間が、これより短ければ押し続けの途中で開いたと数える長さである。
	listStatsMidHold = 300 * time.Millisecond
	// listStatsBreak は、移動のキーの間がこれ以上空いたら、押し続けの切れ目として間隔に数えない長さである。
	listStatsBreak = 500 * time.Millisecond
	// listStatsRepeat は、移動のキーの間がこれより短ければ、キーの繰り返し（押し続け）で届いた間と見る長さである。
	// 手で 1 回ずつ速く刻んでも 120〜150 ms 程度なので届かず、記録（2026-12-02）の押し続けの間は主に 25〜50 ms である。
	listStatsRepeat = 100 * time.Millisecond
	// listStatsHoldRun は、押し続けに入るのに要る listStatsRepeat より短い間の続けての数で、抜けるのに要る
	// listStatsRepeat 以上の間の続けての数でもある。入る側は、1 回では手で 2 回素早く打った（ダブルタップ）だけで入るので 2 回にする
	// （キーの繰り返しなら 2 つ目の間はすぐ来る）。抜ける側は、1 回では押し続けの途中の揺れ（記録では遅い間が 1 回ずつ入る）で抜けるので
	// 2 回にする。押し続けの後に 1 回ずつ押す・刻むと、2 回目のキーから抜ける。
	listStatsHoldRun = 2
)

// listStatsFlushKeys は、期間の途中で 1 行を書く、移動のキーの数の既定である（Editor.listFlushKeys）。
const listStatsFlushKeys = 5000

// listStatsBounds は、キーの間隔を数える幅の上の端（その値未満）である。最後の幅の上の端は listStatsBreak である。
var listStatsBounds = [...]time.Duration{25 * time.Millisecond, 50 * time.Millisecond, listStatsRepeat, 200 * time.Millisecond, listStatsBreak}

// listKeyStats は、プレビュー付きの一覧の部品 1 つの、今の期間の集計である（floatState.stats）。イベントループだけが触る。
// 送った画面の数（meter）だけは、server の送る goroutine が足す。
type listKeyStats struct {
	start time.Time
	keys  int
	gaps  [len(listStatsBounds)]int
	// breaks は、間が listStatsBreak 以上空いた移動のキーの数である。
	breaks  int
	lastKey time.Time
	// held は、押し続けの途中であることを表す。listStatsRepeat より短い間が listStatsHoldRun 回続いたら入る。
	// 入った後は、間が listStatsBreak 以上空いたときか、listStatsRepeat 以上の間が listStatsHoldRun 回続いたときに抜ける
	// （遅い間が 1 回入ってすぐ速い間に戻る途中の揺れでは抜けない）。fast と slow は、今続いている listStatsRepeat より短い間と、
	// listStatsRepeat 以上 listStatsBreak 未満の間の数である。
	// 間隔の幅（gaps）と同じ境目で決め、プレビューを開くまでの待ち（previewWait）が読む。
	held bool
	fast int
	slow int
	// previewOpens と midHold は、プレビューを開いた数と、そのうち押し続けの途中で開いた数である。
	// openAt は最後に開いた時刻で、openPending はその後に移動のキーがまだ来ていないことを表す。
	previewOpens int
	midHold      int
	openAt       time.Time
	openPending  bool
	// shown は、期間の中でプレビューを窓に出すと決めたことがあるかである。
	shown bool
	// route と cols は、最後に描いた経路（popup、pane、inline）と、その画面の桁数である。
	route string
	cols  int
	// renderMax は、描画 1 回の長さの最大である。keyMax は、キーから送り終えるまで（または端末へ渡すまで）の最大である。
	renderMax time.Duration
	keyMax    time.Duration
	// pendingKey は、まだ画面に映していない最初の移動のキーの時刻で、ゼロなら無い。
	pendingKey time.Time
	// meter は、送った画面を数える。
	meter *DrawMeter
}

// DrawMeter は、プレビュー付きの一覧の期間の中で client へ送った画面を数える（#491）。
// 端末（MeteredTerminal）が、画面を送り終えるたびに Sent を呼ぶ。別の goroutine から呼ばれるので、錠で守る。
type DrawMeter struct {
	mu       sync.Mutex
	frames   int
	bytes    int64
	maxBytes int
	unknown  bool
	keyMax   time.Duration
}

// Sent は、画面を 1 つ送り終えたことを数える。size は送ったメッセージのバイト数で、負なら分からない。
// keyAt がゼロでなければ、その画面が映した最初の移動のキーを受け取った時刻で、done は送り終えた時刻である。
func (m *DrawMeter) Sent(size int, keyAt, done time.Time) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.frames++
	if size < 0 {
		m.unknown = true
	} else {
		m.bytes += int64(size)
		m.maxBytes = max(m.maxBytes, size)
	}
	if !keyAt.IsZero() {
		m.keyMax = max(m.keyMax, done.Sub(keyAt))
	}
}

// Take は、今までの数（送った画面の数、バイト数の合計と最大、大きさの分からない画面があったか、キーから送り終えるまでの最大）を返し、
// 0 から数え直す。
func (m *DrawMeter) Take() (frames int, bytes int64, maxBytes int, unknown bool, keyMax time.Duration) {
	m.mu.Lock()
	defer m.mu.Unlock()
	frames, bytes, maxBytes, unknown, keyMax = m.frames, m.bytes, m.maxBytes, m.unknown, m.keyMax
	m.frames, m.bytes, m.maxBytes, m.unknown, m.keyMax = 0, 0, 0, false, 0
	return frames, bytes, maxBytes, unknown, keyMax
}

// MeteredTerminal は、画面を送り終えたことを DrawMeter で知らせられる端末である（server の client。#491）。
// Terminal の Draw の代わりに呼ぶ。keyAt は、その画面がまだ映していなかった最初の移動のキーを受け取った時刻で、ゼロなら無い。
// 実装は、まだ送っていない前の画面を置き換えるときは、keyAt を早い方にそろえて、送り終えたら m.Sent を呼ぶ。
type MeteredTerminal interface {
	DrawMetered(s ui.Screen, m *DrawMeter, keyAt time.Time) error
}

// now は、集計の時計（Config.Now）の今の時刻を返す。
func (e *Editor) now() time.Time { return e.cfg.Now() }

// listStats は、部品 f がプレビューの欄を持つ一覧なら、その集計を返す（無ければ作る）。そうでなければ nil である。
func (e *Editor) listStats(f *floatState) *listKeyStats {
	if f == nil || !e.previewCapable(f) {
		return nil
	}
	if f.stats == nil {
		f.stats = &listKeyStats{start: e.now(), meter: &DrawMeter{}}
	}
	return f.stats
}

// noteListShown は、描く前（syncPreview）に、部品 f の経路と桁数と、プレビューを窓に出すかを集計に残す。
func (e *Editor) noteListShown(f *floatState, shown bool) {
	st := e.listStats(f)
	if st == nil {
		return
	}
	st.shown = st.shown || shown
	switch {
	case f.remote != nil && f.pane:
		st.route, st.cols = "pane", f.remote.r.Width
	case f.remote != nil:
		st.route, st.cols = "popup", f.remote.r.Width
	default:
		st.route, st.cols = "inline", e.renderer.Width
	}
}

// listCursorRow は、部品 f の一覧のカーソルの行を返す（ファインダーでは一覧のバッファ）。無ければ -1 である。
func listCursorRow(f *floatState) int {
	src := f.bs
	if f.kind == floatFinder {
		src = f.list
	}
	if src == nil {
		return -1
	}
	return src.state.Cursor().Line
}

// listKeyTarget は、キー in を受ける、集計を持つ部品と、キーを処理する前のカーソルの行を返す。無ければ nil である。
// in の client を読み込んだ（useClient）後に呼ぶ。
func (e *Editor) listKeyTarget(in keyInput) (*floatState, int) {
	f := e.float
	if in.comp != nil {
		f = in.comp.f
	}
	if f == nil || f.stats == nil || (in.comp == nil && !f.focused) {
		return nil, 0
	}
	return f, listCursorRow(f)
}

// noteListKey は、キー in を処理した後に、部品 f の一覧のカーソルの行が row から変わっていれば、移動のキーとして数える。
func (e *Editor) noteListKey(f *floatState, row int, in keyInput) {
	st := f.stats
	if st == nil || listCursorRow(f) == row {
		return
	}
	at := in.at
	if at.IsZero() {
		at = e.now()
	}
	if st.lastKey.IsZero() {
		st.held, st.fast, st.slow = false, 0, 0
	} else {
		gap := at.Sub(st.lastKey)
		switch {
		case gap >= listStatsBreak:
			st.held, st.fast, st.slow = false, 0, 0
		case gap < listStatsRepeat:
			st.fast++
			st.slow = 0
			st.held = st.held || st.fast >= listStatsHoldRun
		default:
			st.fast = 0
			st.slow++
			st.held = st.held && st.slow < listStatsHoldRun
		}
		if gap >= listStatsBreak {
			st.breaks++
		} else {
			for i, b := range listStatsBounds {
				if gap < b {
					st.gaps[i]++
					break
				}
			}
		}
	}
	if st.openPending && at.Sub(st.openAt) < listStatsMidHold {
		st.midHold++
	}
	st.openPending = false
	st.lastKey = at
	st.keys++
	if st.pendingKey.IsZero() {
		st.pendingKey = at
	}
	if st.keys >= e.listFlushKeys {
		e.writeListStats(f, true)
	}
}

// noteListPreviewOpen は、部品 f のプレビューを開いた（中身を出したか、行を移した）ことを集計に残す。
func (e *Editor) noteListPreviewOpen(f *floatState) {
	st := f.stats
	if st == nil {
		return
	}
	st.previewOpens++
	st.openAt, st.openPending = e.now(), true
}

// drawListFrame は、端末 t へ画面 scr を出し、部品 f が集計を持てば、描画の長さ（start から）と送った画面を数える。
// f が nil なら Terminal.Draw と同じである。
func (e *Editor) drawListFrame(t Terminal, scr ui.Screen, f *floatState, start time.Time) error {
	var st *listKeyStats
	if f != nil {
		st = f.stats
	}
	if st == nil {
		return t.Draw(scr)
	}
	keyAt := st.pendingKey
	st.pendingKey = time.Time{}
	var err error
	if mt, ok := t.(MeteredTerminal); ok {
		err = mt.DrawMetered(scr, st.meter, keyAt)
	} else {
		err = t.Draw(scr)
		done := e.now()
		if !keyAt.IsZero() {
			st.keyMax = max(st.keyMax, done.Sub(keyAt))
		}
		st.meter.Sent(-1, time.Time{}, done)
	}
	st.renderMax = max(st.renderMax, e.now().Sub(start))
	return err
}

// listStatsLine は、記録の 1 行である。
type listStatsLine struct {
	Time    string `json:"time"`
	Event   string `json:"event"`
	Version string `json:"version"`
	PID     int    `json:"pid"`
	// Ext と Kind は、部品の持ち主の拡張機能の ID（本体の部品なら空）と、部品の種類（list、tree、finder）である。
	Ext     string `json:"ext"`
	Kind    string `json:"kind"`
	Route   string `json:"route"`
	Cols    int    `json:"cols"`
	Preview bool   `json:"preview"`
	Partial bool   `json:"partial"`
	// OpenMs は、期間の長さ（ms）である。
	OpenMs       int64 `json:"openMs"`
	Keys         int   `json:"keys"`
	Gaps         []int `json:"gaps"`
	Breaks       int   `json:"breaks"`
	PreviewOpens int   `json:"previewOpens"`
	MidHold      int   `json:"previewOpensMidHold"`
	Frames       int   `json:"frames"`
	Bytes        int64 `json:"bytes"`
	BytesMax     int   `json:"bytesMax"`
	BytesKnown   bool  `json:"bytesKnown"`
	RenderMaxUs  int64 `json:"renderMaxUs"`
	KeyMaxUs     int64 `json:"keyToSentMaxUs"`
}

// floatKindName は、記録に書く部品の種類の名前である。
func floatKindName(k floatKind) string {
	switch k {
	case floatList:
		return "list"
	case floatTree:
		return "tree"
	case floatFinder:
		return "finder"
	case floatText, floatInput, floatConsole:
	}
	return "other"
}

// closeListStats は、部品 f を閉じるときに、集計を 1 行書いて捨てる。移動のキーもプレビューを開いた回も無ければ書かない。
func (e *Editor) closeListStats(f *floatState) {
	if f.stats == nil {
		return
	}
	if f.stats.keys > 0 || f.stats.previewOpens > 0 {
		e.writeListStats(f, false)
	}
	f.stats = nil
}

// writeListStats は、部品 f の今の期間の集計を 1 行書き、partial なら同じ部品の次の期間を始める。
func (e *Editor) writeListStats(f *floatState, partial bool) {
	st := f.stats
	now := e.now()
	frames, bytes, maxBytes, unknown, keyMax := st.meter.Take()
	line := listStatsLine{
		Time: now.UTC().Format(time.RFC3339Nano), Event: "list-keys", Version: version.String(), PID: os.Getpid(),
		Ext: f.ext, Kind: floatKindName(f.kind), Route: st.route, Cols: st.cols, Preview: st.shown, Partial: partial,
		OpenMs: now.Sub(st.start).Milliseconds(), Keys: st.keys, Gaps: st.gaps[:], Breaks: st.breaks,
		PreviewOpens: st.previewOpens, MidHold: st.midHold,
		Frames: frames, Bytes: bytes, BytesMax: maxBytes, BytesKnown: !unknown && frames > 0,
		RenderMaxUs: st.renderMax.Microseconds(), KeyMaxUs: max(keyMax, st.keyMax).Microseconds(),
	}
	appendListStats(e.cfg.StateDir, line)
	if partial {
		f.stats = &listKeyStats{start: now, meter: st.meter, route: st.route, cols: st.cols, shown: st.shown, lastKey: st.lastKey, held: st.held, fast: st.fast, slow: st.slow}
	}
}

// appendListStats は、状態の置き場 dir の list-keys.log へ line を 1 行の JSON で追記する。dir が空なら何もしない。
// 書けなくても何もしない（記録のために編集を止めない）。
func appendListStats(dir string, line listStatsLine) {
	if dir == "" {
		return
	}
	b, err := json.Marshal(line)
	if err != nil {
		return
	}
	if os.MkdirAll(dir, 0o700) != nil {
		return
	}
	path := filepath.Join(dir, listStatsFileName)
	if fi, serr := os.Stat(path); serr == nil && fi.Size() > listStatsMax {
		_ = os.Rename(path, path+".1") // 移せなければ、そのまま書き足す
	}
	fp, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return
	}
	_, _ = fp.Write(append(b, '\n')) // 書けなくても編集は続ける
	_ = fp.Close()
}
