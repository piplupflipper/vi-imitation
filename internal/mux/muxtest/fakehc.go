// Package muxtest は、internal/mux の herdr app の実装（mux.HerdrApp）を試すための、偽の hc と、
// herdr app の mod（internal/mux/herdr-app-mod/main.js）の依頼の処理を真似た偽の係である（#440）。テストからだけ使う。
//
// 偽の hc は、テストの実行ファイルそのものを hc という名前のシンボリックリンクから起動したものである。
// テストのパッケージの TestMain の最初で RunIfHC を呼ぶと、hc として起動されたときだけ偽の hc として動いて終わる。
// ラベルは、環境変数 FAKE_HC_DIR のディレクトリのファイルに覚える。本物の hc（herdr-core）には繋がない。
//
// このパッケージは internal/mux を import しない（mux のテストからも使うため）。依頼と結果の JSON の形は、mod と同じものをここにも書く。
package muxtest

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

// EnvDir は、偽の hc がラベルと呼び出しの記録を置くディレクトリを渡す環境変数の名前である。
const EnvDir = "FAKE_HC_DIR"

// ラベルの名前は mod（herdr-app-mod/main.js）と internal/mux と同じである。
const (
	requestPrefix = "vi-imitation.req."
	replyPrefix   = "vi-imitation.res."
	claimPrefix   = "vi-imitation.claim."
	pendingLabel  = "vi-imitation.pending"
)

// HC は、偽の hc である。
type HC struct {
	// Dir は、ラベルと呼び出しの記録を置くディレクトリ（EnvDir）である。
	Dir string
	// BinDir は、hc という名前のシンボリックリンクを置いたディレクトリである。PATH の先頭に足す。
	BinDir string

	mu     sync.Mutex
	served []Served
}

// Served は、偽の係が処理した依頼と、依頼のあった端末である。
type Served struct {
	Terminal string
	Request  Request
}

// Served は、偽の係（ServeMod）が処理した依頼を、処理した順に返す。
func (h *HC) Served() []Served {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Clone(h.served)
}

// Killed は、偽の hc が kill で終わらせた端末の番地を、受けた順に返す。
func (h *HC) Killed(t *testing.T) []string {
	t.Helper()
	var killed []string
	err := withStore(h.Dir, func(s *store) error {
		killed = slices.Clone(s.Killed)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return killed
}

// Install は、偽の hc を用意し、PATH の先頭と EnvDir を t.Setenv で設定する。
// 呼んだテストのパッケージの TestMain は RunIfHC を呼んでいなければならない。
func Install(t *testing.T) *HC {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	h := &HC{Dir: t.TempDir(), BinDir: t.TempDir()}
	if err := os.Symlink(exe, filepath.Join(h.BinDir, "hc")); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", h.BinDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv(EnvDir, h.Dir)
	// -race で作ったテストの実行ファイルは、終わるときに既定で 1 秒待つ。偽の hc の 1 回の呼び出しが 1 秒かからないように、待たせない。
	t.Setenv("GORACE", strings.TrimSpace(os.Getenv("GORACE")+" atexit_sleep_ms=0"))
	return h
}

// ScrubMultiplexerEnv は、端末多重化ソフトの判定（mux.Detect）に使う環境変数（TMUX、TMUX_PANE、HERDR_ENV、HERDR_PANE_ID、
// HERDR_SOCKET_PATH と、HC_ で始まるもの）を、このプロセスの環境から外す（#736。PR #743 のレビュー）。
// テストのパッケージの TestMain で、m.Run の前に呼ぶ。テストを流す端末が tmux、herdr、herdr app の中でも、偽物を入れないテストや、
// 偽物を入れたテストの後に残った goroutine が、利用者の本物の端末多重化ソフト（本物の hc）を判定して呼ばないためである。
// 偽物を使うテストは、t.Setenv で自分で値を入れる。
func ScrubMultiplexerEnv() {
	for _, kv := range os.Environ() {
		name, _, _ := strings.Cut(kv, "=")
		switch {
		case name == "TMUX", name == "TMUX_PANE", name == "HERDR_ENV", name == "HERDR_PANE_ID", name == "HERDR_SOCKET_PATH",
			strings.HasPrefix(name, "HC_"):
			_ = os.Unsetenv(name)
		}
	}
}

// RunIfHC は、このプロセスが hc という名前で起動されていれば、偽の hc として動いて os.Exit で終わる。
// そうでなければ何もしない。テストのパッケージの TestMain の最初で呼ぶ。
func RunIfHC() {
	if filepath.Base(os.Args[0]) != "hc" {
		return
	}
	sleepDelay(os.Getenv(EnvDelay))
	if err := runHC(os.Getenv(EnvDir), os.Args[1:], os.Stdout); err != nil {
		if !errors.Is(err, errReported) {
			fmt.Fprintln(os.Stderr, err)
		}
		os.Exit(1)
	}
	os.Exit(0)
}

// EnvDelay は、偽の hc の 1 回の呼び出しに持たせる長さを渡す環境変数の名前である（Delay）。
const EnvDelay = "FAKE_HC_DELAY"

// Delay は、以後の偽の hc の 1 回の呼び出しを、lo 以上 hi 以下の長さだけ待たせてから処理させる（t.Setenv で設定する）。
// 実物の hc（SSH 越しで 1 回 90〜165 ms）に近い長さを持たせ、呼び出しが動いている間に起きる待ちを出すためである（dev-cycle の 3 章）。
func (h *HC) Delay(t *testing.T, lo, hi time.Duration) {
	t.Helper()
	t.Setenv(EnvDelay, lo.String()+"-"+hi.String())
}

// sleepDelay は、EnvDelay の値 v（"<lo>-<hi>"）の範囲の長さだけ待つ。v が空か読めなければ待たない。
// 長さは、プロセスの番号で範囲の中に散らす（同じテストの中でも呼び出しごとに少しずつ違う長さにする）。
func sleepDelay(v string) {
	a, b, ok := strings.Cut(v, "-")
	if !ok {
		return
	}
	lo, err1 := time.ParseDuration(a)
	hi, err2 := time.ParseDuration(b)
	if err1 != nil || err2 != nil || lo < 0 || hi < lo {
		return
	}
	d := lo
	if span := hi - lo; span > 0 {
		d += time.Duration(os.Getpid()) % (span + 1)
	}
	time.Sleep(d)
}

// errReported は、誤りを本物の hc と同じく標準出力の JSON（{"error":{"kind":…}}）に出し終えて、1 で終わることを表す。
var errReported = errors.New("fake hc: reported on stdout")

// Call は、偽の hc の 1 回の呼び出しの引数である。
type Call []string

// Calls は、偽の hc が受けた呼び出しを、受けた順に返す。
func (h *HC) Calls(t *testing.T) []Call {
	t.Helper()
	var calls []Call
	err := withStore(h.Dir, func(s *store) error {
		calls = slices.Clone(s.Calls)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return calls
}

// Labels は、端末 terminal の今のラベルを返す。
func (h *HC) Labels(t *testing.T, terminal string) map[string]string {
	t.Helper()
	var labels map[string]string
	err := withStore(h.Dir, func(s *store) error {
		labels = maps.Clone(s.Labels[terminal])
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return labels
}

// SetLabels は、端末 terminal にラベルを付ける（herdr app が付ける herdr.tab など）。
func (h *HC) SetLabels(t *testing.T, terminal string, labels map[string]string) {
	t.Helper()
	err := withStore(h.Dir, func(s *store) error {
		s.terminal(terminal)
		maps.Copy(s.Labels[terminal], labels)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// Request は、mod への依頼である（internal/mux の herdrAppRequest と同じ形）。
type Request struct {
	ID        string   `json:"id"`
	Op        string   `json:"op"`
	Direction string   `json:"direction,omitempty"`
	Argv      []string `json:"argv,omitempty"`
	Cwd       string   `json:"cwd,omitempty"`
	Width     int      `json:"width,omitempty"`
	Height    int      `json:"height,omitempty"`
	Size      float64  `json:"size,omitempty"`
	Focus     bool     `json:"focus"`
	Terminal  string   `json:"terminal,omitempty"`
	Keep      string   `json:"keep,omitempty"`
	// Restore は、split の left で、割った後の新しいペインと元のペインの桁数を合わせる狙いである（#735）。
	Restore *Restore `json:"restore,omitempty"`
	// Panes は、resize で幅を変える端末と狙いの桁数である（#736）。
	Panes []ResizePane `json:"panes,omitempty"`
}

// ResizePane は、resize の依頼の 1 つの端末である（internal/mux の herdrAppResizePane と同じ形。#736）。
type ResizePane struct {
	Terminal string `json:"terminal"`
	Cells    int    `json:"cells"`
	Now      int    `json:"now"`
}

// Restore は、split の依頼の restore である（internal/mux の herdrAppRestore と同じ形。#735）。
type Restore struct {
	New    int            `json:"new"`
	From   int            `json:"from"`
	Gone   string         `json:"gone,omitempty"`
	Others map[string]int `json:"others,omitempty"`
}

// Reply は、mod が書き返す結果である（internal/mux の herdrAppReply と同じ形）。
type Reply struct {
	ID         string   `json:"id"`
	Error      string   `json:"error,omitempty"`
	Terminal   string   `json:"terminal,omitempty"`
	FocusError string   `json:"focus_error,omitempty"`
	Focused    bool     `json:"focused,omitempty"`
	Busy       bool     `json:"busy,omitempty"`
	Ops        []string `json:"ops,omitempty"`
	// Cells と Layout は、resize の結果の、動かした後の各端末の桁数と、並びの誤りの印である（#736）。
	Cells  []int `json:"cells,omitempty"`
	Layout bool  `json:"layout,omitempty"`
	// Diag は、mod が popup と popup_show の結果に書く窓の大きさの材料である（#473）。
	Diag json.RawMessage `json:"diag,omitempty"`
}

// ServeMod は、mod の依頼の処理を真似た偽の係を、テストが終わるまで別の goroutine で動かす。
// 係は、印のラベルのある端末の依頼のラベルを読み、handle の結果を結果のラベルとして書き返し、依頼のラベルを消す。
// 依頼が残っていなければ印のラベルも消す（mod と同じ手順）。handle は係の goroutine から呼ぶ。
func (h *HC) ServeMod(t *testing.T, handle func(terminal string, req Request) Reply) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	t.Cleanup(func() {
		cancel()
		<-done
	})
	go func() {
		defer close(done)
		tick := time.NewTicker(20 * time.Millisecond)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
			}
			// 依頼をロックの下で取り出し、handle はロックの外で呼ぶ（handle の中で偽の hc を動かせるように。#444）。
			type job struct {
				terminal, id, raw string
			}
			var jobs []job
			_ = withStore(h.Dir, func(s *store) error {
				for _, terminal := range slices.Sorted(maps.Keys(s.Labels)) {
					labels := s.Labels[terminal]
					if labels[pendingLabel] != "1" {
						continue
					}
					for _, key := range slices.Sorted(maps.Keys(labels)) {
						if id, ok := strings.CutPrefix(key, requestPrefix); ok {
							jobs = append(jobs, job{terminal, id, labels[key]})
							delete(labels, key)
							// mod と同じく、処理する間は引き受けの印を付けておく。
							labels[claimPrefix+id] = "fake"
						}
					}
					delete(labels, pendingLabel)
				}
				return nil
			})
			for _, j := range jobs {
				var req Request
				rep := Reply{ID: j.id}
				if err := json.Unmarshal([]byte(j.raw), &req); err != nil {
					rep.Error = err.Error()
				} else {
					h.mu.Lock()
					h.served = append(h.served, Served{Terminal: j.terminal, Request: req})
					h.mu.Unlock()
					rep = handle(j.terminal, req)
					rep.ID = j.id
				}
				b, _ := json.Marshal(rep)
				_ = withStore(h.Dir, func(s *store) error {
					s.terminal(j.terminal)[replyPrefix+j.id] = string(b)
					delete(s.terminal(j.terminal), claimPrefix+j.id)
					return nil
				})
			}
		}
	}()
}

// splitLabel は、split で開いた新しい端末が自分に付けるラベルの名前である（internal/mux の HerdrAppSplitLabel と同じ。#444）。
const splitLabel = "vi-imitation.split"

// RunSplitScript は、split の依頼の argv を、新しいペインの端末 terminal の中で動いたものとして sh で動かす（HC_TERMINAL_ID に terminal）。
// 起動するコマンド（argv の env と環境変数の後ろ）は true に替える。
// 包んだスクリプトは、偽の hc で自分の端末にラベルを付け、コマンドの後に自分の端末を hc kill する。
// herdr app の mod が pane.split で開いた端末の中で、本体の包んだスクリプトが動くことを真似る。偽の係の handle から呼ぶ。
func (h *HC) RunSplitScript(t *testing.T, argv []string, terminal string) {
	t.Helper()
	i := slices.Index(argv, "env")
	if i < 0 {
		t.Errorf("argv = %q, want env を含む", argv)
		return
	}
	i++
	for i < len(argv) && strings.Contains(argv[i], "=") {
		i++
	}
	args := append(slices.Clone(argv[:i]), "true")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, args[0], args[1:]...) //nolint:gosec // テストで包んだスクリプトを動かす
	cmd.Env = append(os.Environ(), "HC_TERMINAL_ID="+terminal)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Errorf("包んだスクリプト: %v\n%s", err, out)
	}
}

// FindSplit は、依頼の番号 id のラベル（splitLabel）を付けた端末の番地を返す。無ければ空を返す。
// mod が hc ls --label vi-imitation.split=<id> で新しい端末を探すのに当たる。
func (h *HC) FindSplit(t *testing.T, id string) string {
	t.Helper()
	var found string
	err := withStore(h.Dir, func(s *store) error {
		for _, term := range slices.Sorted(maps.Keys(s.Labels)) {
			if s.Labels[term][splitLabel] == id {
				found = term
				break
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return found
}

// store は、偽の hc の状態（ファイル store.json）である。
type store struct {
	// Labels は、端末の番地ごとのラベルである。
	Labels map[string]map[string]string `json:"labels"`
	// Calls は、受けた呼び出しの引数である。
	Calls []Call `json:"calls"`
	// Killed は、kill で終わらせた端末の番地である。
	Killed []string `json:"killed"`
	// Finished は、終わった端末の番地である（kill）。get はこの端末の state を finished にする。
	Finished []string `json:"finished"`
	// Removed は、終わって消えた端末の番地である（Finish）。get は本物の hc と同じく、標準出力の JSON に not_found を出して 1 で終わる。
	Removed []string `json:"removed"`
	// NoEvents は、events を使えない（すぐ誤りで終わる）ことを表す（NoEvents。#465）。
	NoEvents bool `json:"no_events"`
	// Runs は、run で起動したことにした端末である（#459）。
	Runs []Run `json:"runs"`
	// FailRun は、run を誤りにすることを表す（FailRun）。
	FailRun bool `json:"fail_run"`
	// Cols は、端末の番地ごとの桁数である（SetCols。#736）。get は、あれば cols に入れて返す。
	Cols map[string]int `json:"cols,omitempty"`
}

// SetCols は、端末 terminal の桁数を cols にする（get が cols に入れて返す。#736 の pane/resize の偽の係が、動かした後の桁にする）。
// 偽の係の goroutine からも呼べるように、*testing.T を取らずに誤りを返す。
func (h *HC) SetCols(terminal string, cols int) error {
	return withStore(h.Dir, func(s *store) error {
		if s.Cols == nil {
			s.Cols = map[string]int{}
		}
		s.Cols[terminal] = cols
		return nil
	})
}

// NoEvents は、以後の events を使えなくするか（off が true）、戻すかを決める（#465。hc events の無い hc を真似る）。
func (h *HC) NoEvents(t *testing.T, off bool) {
	t.Helper()
	err := withStore(h.Dir, func(s *store) error {
		s.NoEvents = off
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// eventsPoll は、偽の hc の events がラベルの変化を確かめる間隔である。
const eventsPoll = 5 * time.Millisecond

// eventsMax は、偽の hc の events が動き続ける上限である（呼び出し側が止め忘れても、テストの後に残らないため）。
const eventsMax = 2 * time.Minute

// runEvents は、偽の hc の events である（#465）。本物の hc（0.1.22）と同じく、最初に今の様子を 1 行出し
// （{"channel":null,"seq":…,"terminals":[…]}）、--terminal の端末か、--label をすべて持つ端末（持っていた端末を含む）のラベルが変わるたびに、
// {"jsonrpc":"2.0","method":"event","params":{"data":{"labels":{…}},"seq":…,"terminal":…,"type":"labels"}} を 1 行出す。
// 呼び出し側が止めるか、eventsMax が経つまで動く。呼び出しの記録には 1 回だけ残す。
func runEvents(dir string, args []string, out io.Writer) error {
	var term string
	var want []string
	for i := 1; i+1 < len(args); i++ {
		switch args[i] {
		case "--terminal":
			term = args[i+1]
			i++
		case "--label":
			want = append(want, args[i+1])
			i++
		}
	}
	match := func(t string, labels map[string]string) bool {
		return (term == "" || t == term) && hasAll(labels, want)
	}
	var prev map[string]map[string]string
	var off bool
	err := withStore(dir, func(s *store) error {
		s.Calls = append(s.Calls, slices.Clone(args))
		off = s.NoEvents
		prev = map[string]map[string]string{}
		for t, l := range s.Labels {
			prev[t] = maps.Clone(l)
		}
		return nil
	})
	if err != nil {
		return err
	}
	if off {
		return errors.New("fake hc events: unavailable")
	}
	seq := 0
	terms := []map[string]any{}
	for _, t := range slices.Sorted(maps.Keys(prev)) {
		if match(t, prev[t]) {
			terms = append(terms, map[string]any{"address": t, "labels": prev[t]})
		}
	}
	enc := json.NewEncoder(out)
	if err := enc.Encode(map[string]any{"channel": nil, "seq": seq, "terminals": terms}); err != nil {
		return err
	}
	deadline := time.Now().Add(eventsMax)
	for time.Now().Before(deadline) {
		time.Sleep(eventsPoll)
		var cur map[string]map[string]string
		if err := readStore(dir, func(s *store) { cur = s.Labels }); err != nil {
			return err
		}
		for _, t := range slices.Sorted(maps.Keys(cur)) {
			old, now := prev[t], cur[t]
			if maps.Equal(old, now) || (!match(t, old) && !match(t, now)) {
				continue
			}
			seq++
			ev := map[string]any{"jsonrpc": "2.0", "method": "event", "params": map[string]any{
				"data": map[string]any{"labels": now}, "seq": seq, "terminal": t, "type": "labels",
			}}
			if err := enc.Encode(ev); err != nil {
				return err
			}
		}
		prev = cur
	}
	return nil
}

// readStore は、dir の状態をファイルのロックの下で読み、f に渡す。書き戻さない。
func readStore(dir string, f func(*store)) error {
	lock, err := os.OpenFile(filepath.Join(dir, "lock"), os.O_CREATE|os.O_RDWR, 0o600) //nolint:gosec // テストの一時ディレクトリのファイル
	if err != nil {
		return err
	}
	defer func() { _ = lock.Close() }()
	if err = syscall.Flock(int(lock.Fd()), syscall.LOCK_SH); err != nil {
		return err
	}
	var s store
	b, err := os.ReadFile(filepath.Join(dir, "store.json")) //nolint:gosec // テストの一時ディレクトリのファイル
	switch {
	case err == nil:
		if err = json.Unmarshal(b, &s); err != nil {
			return err
		}
	case !errors.Is(err, os.ErrNotExist):
		return err
	}
	f(&s)
	return nil
}

// Run は、偽の hc の run の 1 回の呼び出しである（#459）。偽の hc はコマンドを動かさず、端末の番地を振ってラベルを付けるだけにする。
// テストは、Argv を、その端末の中で動いたものとして動かす（待たせる部品の client なら、server のソケットに繋ぐ）。
type Run struct {
	// Address は、振った端末の番地である（t100、t101、…）。
	Address string `json:"address"`
	// Options は、-- より前のオプションである。
	Options []string `json:"options"`
	// Argv は、-- より後のコマンドである。
	Argv []string `json:"argv"`
}

// Runs は、偽の hc が run で起動したことにした端末を、受けた順に返す（#459）。
// テストの goroutine の外（run の端末の中身を真似る goroutine）からも呼べるように、*testing.T を取らずに誤りを返す。
func (h *HC) Runs() ([]Run, error) {
	var runs []Run
	err := withStore(h.Dir, func(s *store) error {
		runs = slices.Clone(s.Runs)
		return nil
	})
	return runs, err
}

// FailRun は、以後の run を誤りにするか（fail が true）、戻すかを決める（#459。hc run が使えないときの扱いを試す）。
func (h *HC) FailRun(t *testing.T, fail bool) {
	t.Helper()
	err := withStore(h.Dir, func(s *store) error {
		s.FailRun = fail
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// Finish は、端末 terminal が終わって消えたことにする（hc run --rm で起動した端末が終わったときに当たる）。
// hc get は、本物の hc と同じく、標準出力の JSON に not_found の誤りを出して 1 で終わる。
// herdr app の窓の端末のコマンドが終わったことを真似る（#452）。偽の係の goroutine からも呼べるように、*testing.T を取らずに誤りを返す。
func (h *HC) Finish(terminal string) error {
	return withStore(h.Dir, func(s *store) error {
		s.Removed = append(s.Removed, terminal)
		return nil
	})
}

func (s *store) terminal(t string) map[string]string {
	if s.Labels == nil {
		s.Labels = map[string]map[string]string{}
	}
	if s.Labels[t] == nil {
		s.Labels[t] = map[string]string{}
	}
	return s.Labels[t]
}

// withStore は、dir の状態をファイルのロックの下で読み、f を呼んでから書き戻す。
func withStore(dir string, f func(*store) error) error {
	if dir == "" {
		return errors.New("fake hc: " + EnvDir + " is not set")
	}
	lock, err := os.OpenFile(filepath.Join(dir, "lock"), os.O_CREATE|os.O_RDWR, 0o600) //nolint:gosec // テストの一時ディレクトリのファイル
	if err != nil {
		return err
	}
	defer func() { _ = lock.Close() }()
	if err = syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		return err
	}
	path := filepath.Join(dir, "store.json")
	var s store
	b, err := os.ReadFile(path) //nolint:gosec // テストの一時ディレクトリのファイル
	switch {
	case err == nil:
		if err = json.Unmarshal(b, &s); err != nil {
			return err
		}
	case !errors.Is(err, os.ErrNotExist):
		return err
	}
	if err = f(&s); err != nil {
		return err
	}
	if b, err = json.Marshal(&s); err != nil {
		return err
	}
	return writeStore(dir, path, b)
}

// EnvStall は、偽の hc の書き戻しの途中で止める印のファイルを渡す環境変数の名前である（#479。テストが書き戻しの途中で殺すため）。
// 設定されていれば、偽の hc は、新しい状態を書き終える前にこのファイルを作り、stallMax の間止まる。
const EnvStall = "FAKE_HC_STALL"

// stallMax は、EnvStall で止まる長さの上限である（テストが殺し忘れても残らないため）。
const stallMax = 10 * time.Second

// writeStore は、状態 b を、一時ファイルに書いてから store.json（path）へ名前を替えて書き戻す。
// 偽の hc は、呼び出し側の ctx の終わりで SIGKILL されることがある（mux.HerdrApp が、最初の 1 行を herdrAppWatchStart の間に出さない
// hc events を止めるなど）。store.json を直に書き直すと、切り詰めた後、書き終える前に殺されたときに空か途中までのファイルが残り、
// 次の呼び出しが「unexpected end of JSON input」で失敗していた（#479。CI の TestTerminalPopupHerdrApp の「hc label: unexpected end of JSON input」）。
// 名前の替えは 1 回で済むので、殺されても store.json は前の状態か新しい状態のどちらかである。殺されて残った一時ファイルは読まない。
func writeStore(dir, path string, b []byte) error {
	f, err := os.CreateTemp(dir, "store-*.tmp")
	if err != nil {
		return err
	}
	tmp := f.Name()
	if _, err = f.Write(b); err != nil {
		_ = f.Close()
		_ = os.Remove(tmp) //nolint:gosec // テストの一時ディレクトリに作ったファイル
		return err
	}
	if err = f.Close(); err != nil {
		_ = os.Remove(tmp) //nolint:gosec // テストの一時ディレクトリに作ったファイル
		return err
	}
	if marker := os.Getenv(EnvStall); marker != "" {
		_ = os.WriteFile(marker, nil, 0o600) //nolint:gosec // テストが渡した印のファイル
		time.Sleep(stallMax)
	}
	return os.Rename(tmp, path) //nolint:gosec // テストの一時ディレクトリのファイル
}

// runHC は、偽の hc の 1 回の呼び出しである。label、get、ls、kill、run を受ける。
func runHC(dir string, args []string, out io.Writer) error {
	if len(args) == 0 {
		return errors.New("fake hc: no command")
	}
	if args[0] == "events" {
		return runEvents(dir, args, out)
	}
	var res any
	failed := false
	err := withStore(dir, func(s *store) error {
		s.Calls = append(s.Calls, slices.Clone(args))
		switch args[0] {
		case "label":
			if len(args) < 3 {
				return errors.New("fake hc label: want a terminal and k=v")
			}
			labels := s.terminal(args[1])
			for _, kv := range args[2:] {
				k, v, ok := strings.Cut(kv, "=")
				if !ok {
					return fmt.Errorf("fake hc label: %q is not k=v", kv)
				}
				if v == "" {
					delete(labels, k)
				} else {
					labels[k] = v
				}
			}
			return nil
		case "get":
			if len(args) < 2 {
				return errors.New("fake hc get: want <terminal>")
			}
			if slices.Contains(s.Removed, args[1]) {
				// 本物の hc（0.1.22）は、無い端末の誤りを標準出力の JSON に出して 1 で終わる（PR #453 の再レビューの推奨 1 で確かめた形）。
				res = map[string]any{"error": map[string]any{
					"hint": "see `hc ls --all`", "kind": "not_found", "message": fmt.Sprintf("no terminal %q", args[1]),
				}}
				failed = true
				return nil
			}
			state := "live"
			if slices.Contains(s.Finished, args[1]) {
				state = "finished"
			}
			m := map[string]any{"address": args[1], "labels": s.terminal(args[1]), "state": state}
			if c, ok := s.Cols[args[1]]; ok {
				m["cols"], m["rows"] = c, 40
			}
			res = m
			return nil
		case "ls":
			var want []string
			for i := 1; i < len(args); i++ {
				if args[i] == "--label" && i+1 < len(args) {
					want = append(want, args[i+1])
					i++
				}
			}
			terms := []map[string]any{}
			for _, t := range slices.Sorted(maps.Keys(s.Labels)) {
				if hasAll(s.Labels[t], want) {
					terms = append(terms, map[string]any{"address": t})
				}
			}
			res = map[string]any{"terminals": terms}
			return nil
		case "kill":
			if len(args) < 2 {
				return errors.New("fake hc kill: want <terminal>")
			}
			// ラベルは消さずに残す（終わった端末のラベルを、テストが後から読めるように）。
			s.Killed = append(s.Killed, args[1])
			s.Finished = append(s.Finished, args[1])
			return nil
		case "run":
			// コマンドは動かさず、端末の番地を振ってラベルを付ける（#459）。
			if s.FailRun {
				// 呼び出しを記録に残すため、誤りは本物の hc と同じく標準出力の JSON に出して 1 で終わる。
				res = map[string]any{"error": map[string]any{"kind": "failed", "message": "fake hc run: failed"}}
				failed = true
				return nil
			}
			i := slices.Index(args, "--")
			if i < 0 || i+1 >= len(args) {
				return errors.New("fake hc run: want -- <argv>")
			}
			r := Run{Address: fmt.Sprintf("t%d", 100+len(s.Runs)), Options: slices.Clone(args[1:i]), Argv: slices.Clone(args[i+1:])}
			labels := s.terminal(r.Address)
			for j := 1; j < i; j++ {
				if args[j] == "--label" && j+1 < i {
					k, v, _ := strings.Cut(args[j+1], "=")
					labels[k] = v
					j++
				}
			}
			s.Runs = append(s.Runs, r)
			res = map[string]any{"address": r.Address}
			return nil
		}
		return fmt.Errorf("fake hc: unknown command %q", args[0])
	})
	if err != nil || res == nil {
		return err
	}
	if err := json.NewEncoder(out).Encode(res); err != nil {
		return err
	}
	if failed {
		return errReported
	}
	return nil
}

// hasAll は、labels が want の k=v をすべて持つかを返す。
func hasAll(labels map[string]string, want []string) bool {
	for _, kv := range want {
		k, v, _ := strings.Cut(kv, "=")
		if labels[k] != v {
			return false
		}
	}
	return true
}
