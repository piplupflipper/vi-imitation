package editor

import (
	"cmp"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/piplupflipper/vi-imitation/internal/exthost"
)

// 待ちの期限を過ぎて失敗したときに、原因を見分けるための記録（#1140）である。次の 3 つを見分ける。
//
//   - 機械かプロセスが止まっていた: 一定の間隔で起きる goroutine の遅れ（pauses）
//   - イベントループが止まっている: ループが応じるかと、goroutine のスタック
//   - ループは動いているが、キーか応答が残っている: 列のキー、待ちの種類、問い、途中のキー
//
// 記録は失敗したときだけ出し、公開の CI のログに残るので、パスを短くする。

const (
	pauseTick = 20 * time.Millisecond
	// pauseFloor より短い遅れは、ふつうの混み合いとみなして数えない。
	pauseFloor = 200 * time.Millisecond
	// stallGroups と stallFrames は、記録に出すスタックの種類と、1 つのスタックの関数の数の上限である。
	stallGroups, stallFrames = 24, 8
)

// pause は、テストのプロセスが動いていなかった間である。
type pause struct {
	end time.Time
	d   time.Duration
}

// pauseLog は、テストのプロセスが動いていなかった間の記録である。pauseTick ごとに tick を呼び、呼ばれるのが遅れた分を止まっていた間とする。
type pauseLog struct {
	mu   sync.Mutex
	last time.Time
	list []pause
}

// pauses は、このプロセスの記録である。TestMain が watch を始める。
var pauses pauseLog

func (p *pauseLog) watch() {
	for {
		p.tick(time.Now())
		time.Sleep(pauseTick)
	}
}

// tick は、時刻 now に動いていたことを記録する。
func (p *pauseLog) tick(now time.Time) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if d := p.late(now); d > 0 {
		p.list = append(p.list, pause{now, d})
	}
	p.last = now
}

// late は、前の tick から時刻 now までに止まっていた長さを返す。p.mu を持って呼ぶ。
func (p *pauseLog) late(now time.Time) time.Duration {
	if d := now.Sub(p.last) - pauseTick; !p.last.IsZero() && d >= pauseFloor {
		return d
	}
	return 0
}

// since は、時刻 start から now までに止まっていた間の、長さの和と、最も長いものを返す。
// 止まった後に tick より先に呼ばれることがあるので、前の tick からの遅れも数える。
func (p *pauseLog) since(start, now time.Time) (sum, longest time.Duration) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, x := range append(slices.Clone(p.list), pause{now, p.late(now)}) {
		if d := min(x.d, x.end.Sub(start)); d > 0 {
			sum += d
			longest = max(longest, d)
		}
	}
	return sum, longest
}

// waited は、時刻 start から待った時間のうち、テストのプロセスが動いていた分を返す。
// 期限をこれで見ると、機械が数秒止まっても、動き出した後に待ち直すので、待っていた相手が動く前に失敗しない。
func waited(start time.Time) time.Duration {
	now := time.Now()
	sum, _ := pauses.since(start, now)
	return now.Sub(start) - sum
}

// tryDo は、f をイベントループの上で実行する（Editor.do）。limit の間にループが受け取らなければ、実行せずに false を返す。
func (h *harness) tryDo(f func(), limit time.Duration) bool {
	done := make(chan struct{})
	run := func() {
		defer close(done)
		f()
	}
	for start := time.Now(); ; {
		select {
		case h.e.inspect <- run:
			<-done
			return true
		case <-h.e.finished:
			f()
			return true
		case <-time.After(100 * time.Millisecond):
			if waited(start) > limit {
				return false
			}
		}
	}
}

// waitRun は、Run が戻るまで待ち、その戻り値を返す。
// 5 秒待っても戻らなければ、what と記録を出して失敗する。
func (h *harness) waitRun(what string) error {
	h.t.Helper()
	start := time.Now()
	ended, err := h.runEnded(5 * time.Second)
	if !ended {
		h.t.Fatalf("%s\n%s", what, h.stallRecord(start))
	}
	return err
}

// stallRecord は、時刻 start から待って期限を過ぎたときの記録を返す。
func (h *harness) stallRecord(start time.Time) string {
	now := time.Now()
	stacks := goroutineStacks() // ループの応答を待つ間に、止まっていた関数が戻ることがあるので、先に取る
	sum, longest := pauses.since(start, now)
	var b strings.Builder
	fmt.Fprintf(&b, "待った時間 %v のうち、このプロセスが止まっていた時間 %v（最長 %v）\n", now.Sub(start).Round(time.Millisecond), sum.Round(time.Millisecond), longest.Round(time.Millisecond))
	b.WriteString(machineState())
	state := "（2 秒待っても応じない。下のスタックを見る）\n"
	got := make(chan string, 1)
	if h.tryDo(func() { got <- h.loopState() }, 2*time.Second) {
		state = <-got
	}
	b.WriteString("イベントループ: " + state)
	b.WriteString(stacks)
	return hidePaths(b.String())
}

// loopState は、イベントループの待ちと列の状態を返す。イベントループの goroutine で呼ぶ。
func (h *harness) loopState() string {
	e := h.e
	var b strings.Builder
	fmt.Fprintf(&b, "送ったキー %d、列に届いたキー %d、知らせ %d、取っておいたイベント %d、入れ子の待ち %d\n", h.sent, e.forwarded.Load(), len(e.keys.ready), len(e.held.events), e.waiting)
	e.keys.mu.Lock()
	items := slices.Clone(e.keys.items)
	e.keys.mu.Unlock()
	for i, k := range items {
		if i == 10 {
			fmt.Fprintf(&b, "  ほか %d 個\n", len(items)-i)
			break
		}
		fmt.Fprintf(&b, "  列のキー %s: client %d、部品 %v、戻した %v、処理できる %v\n", cmp.Or(k.key.String(), "貼り付け"), k.c.info.ID, k.comp != nil, k.putBack, e.keyAllowed(k.c))
	}
	fmt.Fprintf(&b, "  問い: 確認 %v、本体 %v、拡張機能 %d、答えの後の間 %v、外部のコマンド %v\n", e.confirming.ex != nil, e.confirming.prompt != nil, len(e.extAsk.choices), e.extAsk.gap != nil, e.shell != nil)
	for _, c := range e.clients {
		v := e.viewOf(c)
		fmt.Fprintf(&b, "  client %d: 終わる %v、入力が閉じた %v、待ち（再生 %v、補完 %v、解決 %v、窓 %v）、キーを捨てる %v、途中のキー %v、時間切れ %v、message %q\n",
			c.info.ID, v.quit, c.inputClosed, c.replay != nil, c.completionJob != nil, c.resolveWait != nil, c.windowWait != nil, c.withdrawn != nil,
			v.remap.typed(), c.keyLate != 0 && c.keyLate == c.keyGen, v.message.Text)
		if v.cur != nil {
			fmt.Fprintf(&b, "    バッファ %q: モード %v、State の途中 %v、未保存 %v\n", filepath.Base(v.cur.path), v.cur.state.Mode(), v.cur.state.Pending(), v.cur.buf.Modified())
		}
		if f := v.float; f != nil {
			fmt.Fprintf(&b, "    ポップアップ %q: フォーカス %v、部品の client %v\n", f.title, f.focused, f.remote != nil)
		}
	}
	for _, s := range e.cfg.Extensions {
		if st, _ := e.host.State(s.Manifest.ID); st != exthost.StateNotStarted {
			fmt.Fprintf(&b, "  拡張機能 %s: %v\n", s.Manifest.ID, st)
		}
	}
	return b.String()
}

// machineState は、機械の混み具合と、このプロセスの子（拡張機能など）の状態を返す。Linux のほかでは、読めないものを省く。
func machineState() string {
	var b strings.Builder
	if load, err := os.ReadFile("/proc/loadavg"); err == nil {
		fmt.Fprintf(&b, "load %s", load)
	}
	for _, name := range []string{"cpu", "io", "memory"} {
		// 待たされた時間の割合（PSI）である。some は、どれかのプロセスが待った割合である。
		if p, err := os.ReadFile("/proc/pressure/" + name); err == nil {
			some, _, _ := strings.Cut(string(p), "\n")
			fmt.Fprintf(&b, "%s の待ち %s\n", name, some)
		}
	}
	tasks, _ := filepath.Glob("/proc/self/task/*/children")
	states := map[string]int{}
	for _, t := range tasks {
		pids, _ := os.ReadFile(t)
		for _, pid := range strings.Fields(string(pids)) {
			stat, _ := os.ReadFile("/proc/" + pid + "/stat") //nolint:gosec // G304: /proc の子プロセスのファイルである
			// 名前に空白か括弧が入りうるので、最後の ")" の後から読む。
			if i := strings.LastIndexByte(string(stat), ')'); i >= 0 {
				if f := strings.Fields(string(stat[i+1:])); len(f) > 0 {
					states[f[0]]++
				}
			}
		}
	}
	if len(states) > 0 {
		fmt.Fprintf(&b, "子プロセスの状態ごとの数（S は待ち、D はディスク待ち、T は停止）: %v\n", states)
	}
	return b.String()
}

// goroutineStacks は、すべての goroutine のスタックを、同じものをまとめて短くしたものを返す。
// エディタの関数を含むものを先に、数の少ないものを先に並べ、stallGroups 種類まで出す。
func goroutineStacks() string {
	buf := make([]byte, 1<<20)
	for {
		n := runtime.Stack(buf, true)
		if n < len(buf) {
			buf = buf[:n]
			break
		}
		buf = make([]byte, 2*len(buf))
	}
	return shortStacks(string(buf))
}

// stackHead は、スタックの 1 行目（goroutine 12 [select, 2 minutes]:）から、状態を取り出す。
var stackHead = regexp.MustCompile(`^goroutine \d+ .*?\[([^\]]*)\]:$`)

// shortStacks は、runtime.Stack の出力 dump を、goroutineStacks の形にする。
func shortStacks(dump string) string {
	type group struct {
		text  string
		n     int
		order int
	}
	groups := map[string]*group{}
	total := 0
	for _, g := range strings.Split(strings.TrimSpace(dump), "\n\n") {
		lines := strings.Split(g, "\n")
		m := stackHead.FindStringSubmatch(lines[0])
		if m == nil {
			continue
		}
		total++
		var frames []string
		for i := 1; i+1 < len(lines); i += 2 {
			fn, at := lines[i], strings.TrimSpace(lines[i+1])
			if strings.HasPrefix(fn, "created by ") {
				break
			}
			if strings.HasSuffix(fn, "stack unavailable") { // ほかのスレッドで動いている goroutine である
				frames = append(frames, "（動いているので取れない）", strings.TrimPrefix(at, "created by "))
				break
			}
			if j := strings.LastIndexByte(fn, '('); j > 0 {
				fn = fn[:j] // 引数のアドレスを除く
			}
			if strings.HasPrefix(fn, "runtime.") || strings.HasPrefix(fn, "internal/poll.") {
				continue
			}
			at, _, _ = strings.Cut(at, " ")
			frames = append(frames, strings.TrimPrefix(fn, "github.com/piplupflipper/vi-imitation/")+" "+filepath.Base(at))
		}
		if n := len(frames); n > stallFrames { // 一番外の関数は、何の goroutine かを表すので残す
			frames = append(frames[:stallFrames-1:stallFrames-1], "…", frames[n-1])
		}
		text := "[" + m[1] + "] " + strings.Join(frames, " < ")
		x := groups[text]
		if x == nil {
			x = &group{text: text, order: 2}
			switch {
			case strings.Contains(text, "internal/editor.(*Editor)"):
				x.order = 0
			case strings.Contains(text, "internal/"):
				x.order = 1
			}
			groups[text] = x
		}
		x.n++
	}
	list := make([]*group, 0, len(groups))
	for _, x := range groups {
		list = append(list, x)
	}
	slices.SortFunc(list, func(a, b *group) int {
		return cmp.Or(cmp.Compare(a.order, b.order), cmp.Compare(a.n, b.n), cmp.Compare(a.text, b.text))
	})
	var b strings.Builder
	fmt.Fprintf(&b, "goroutine %d 個、%d 種類:\n", total, len(list))
	for i, x := range list {
		if i == stallGroups {
			fmt.Fprintf(&b, "  ほか %d 種類\n", len(list)-i)
			break
		}
		fmt.Fprintf(&b, "  %d 個 %s\n", x.n, x.text)
	}
	return b.String()
}

// homeDir は、利用者の名前を含むホームディレクトリのパスである。
var homeDir = regexp.MustCompile(`/(home|Users)/[^/\s"]+`)

// hidePaths は、記録 s から、手元のユーザー名を含むパスを除く。
func hidePaths(s string) string {
	if home, err := os.UserHomeDir(); err == nil && len(home) > 1 {
		s = strings.ReplaceAll(s, home, "~")
	}
	return homeDir.ReplaceAllString(s, "~")
}

// 止まっていた間は、待った時間から除く。始めより前に始まった分と、短い遅れは数えない。
func TestPauseLog(t *testing.T) {
	at := func(d time.Duration) time.Time { return time.Unix(1000, 0).Add(d) }
	const s = time.Second
	var p pauseLog
	for _, d := range []time.Duration{0, pauseTick, 2 * pauseTick, 2*pauseTick + pauseFloor} { // 短い遅れだけ
		p.tick(at(d))
	}
	p.tick(at(s))
	p.tick(at(6*s + pauseTick)) // 5 秒止まった
	p.tick(at(8*s + 2*pauseTick))
	for _, tt := range []struct {
		start, now   time.Duration
		sum, longest time.Duration
	}{
		{s, 8*s + 2*pauseTick, 7 * s, 5 * s},
		{4*s + pauseTick, 7 * s, 2*s + 2*s, 2 * s}, // 途中から待った
		{8*s + 2*pauseTick, 8*s + 3*pauseTick, 0, 0},
		{8*s + 2*pauseTick, 18*s + 3*pauseTick, 10 * s, 10 * s}, // まだ tick していない
	} {
		if sum, longest := p.since(at(tt.start), at(tt.now)); sum != tt.sum || longest != tt.longest {
			t.Errorf("%v から %v: 止まっていた時間 %v（最長 %v）, want %v（%v）", tt.start, tt.now, sum, longest, tt.sum, tt.longest)
		}
	}
}

// 記録には、ループの状態と、短くしたスタックが入り、利用者の名前を含むパスは入らない。
func TestStallRecord(t *testing.T) {
	dir := writeFiles(t, map[string]string{"a.txt": "abc\n", "b.txt": "bb\n"})
	h := start(t, Config{WorkDir: dir, Extensions: fakeSpecs(t), Keymap: normalKeys("xq", "dd")}, "a.txt")
	b := h.attach(ClientInfo{ID: 2, Files: []string{filepath.Join(dir, "b.txt")}})
	b.keys(":fake.input<CR>")
	h.eventually("B の問い", h.asked)
	h.keys("x")
	h.arrived()
	rec := h.stallRecord(time.Now())
	for _, want := range []string{"列のキー x: client 0、部品 false、戻した false、処理できる false", "拡張機能 1、", "拡張機能 fake: running", "internal/rpc.(*Conn).writeLoop conn.go:", "このプロセスが止まっていた時間"} {
		if !strings.Contains(rec, want) {
			t.Errorf("記録に %q が無い", want)
		}
	}
	if n := strings.Count(rec, "\n"); n > 80 {
		t.Errorf("記録が %d 行ある", n)
	}
	if home, err := os.UserHomeDir(); strings.Contains(rec, "/home/") || strings.Contains(rec, "/Users/") || err == nil && len(home) > 1 && strings.Contains(rec, home) {
		t.Error("記録に、ホームディレクトリのパスがある")
	}
	if t.Failed() || testing.Verbose() {
		t.Log("\n" + rec)
	}

	// ループが止まっているときは、止まっている関数がスタックに出る。
	release := make(chan struct{})
	go h.e.do(func() { stuckInLoop(release) })
	for ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second); ; time.Sleep(time.Millisecond) {
		if strings.Contains(goroutineStacks(), "stuckInLoop") {
			cancel()
			break
		}
		if ctx.Err() != nil {
			cancel()
			t.Fatal("ループが止まらない")
		}
	}
	rec = h.stallRecord(time.Now())
	close(release)
	if !strings.Contains(rec, "応じない") || !strings.Contains(rec, "stuckInLoop") || !strings.Contains(rec, "internal/editor.(*Editor).Run editor.go:") {
		t.Errorf("止まったループの記録:\n%s", rec)
	}
}

// stuckInLoop は、release が閉じるまでイベントループを止める。
func stuckInLoop(release <-chan struct{}) { <-release }

// 長いスタックと、多い種類は切り詰める。パスは、ファイルの名前と行だけにする。
func TestShortStacks(t *testing.T) {
	var dump strings.Builder
	for i := range 2 * stallGroups {
		fmt.Fprintf(&dump, "goroutine %d [select, 2 minutes]:\n", i+1)
		for j := range 2 * stallFrames {
			fmt.Fprintf(&dump, "github.com/piplupflipper/vi-imitation/internal/x.(*T).f%d_%d(0xc000, {0x1, 0x2})\n\t/home/someone/src/x/x.go:%d +0x1d\n", i, j, j+1)
		}
		dump.WriteString("created by main.main in goroutine 1\n\t/home/someone/src/x/main.go:1 +0x1\n\n")
	}
	got := shortStacks(dump.String())
	lines := strings.Split(strings.TrimSpace(got), "\n")
	if len(lines) != stallGroups+2 || lines[len(lines)-1] != "  ほか "+strconv.Itoa(stallGroups)+" 種類" {
		t.Errorf("行の数 = %d\n%s", len(lines), got)
	}
	want, last := "  1 個 [select, 2 minutes] internal/x.(*T).f0_0 x.go:1 < ", fmt.Sprintf(" < … < internal/x.(*T).f0_%d x.go:%d", 2*stallFrames-1, 2*stallFrames)
	if !strings.HasPrefix(lines[1], want) || !strings.HasSuffix(lines[1], last) {
		t.Errorf("1 つ目 = %q, want %q で始まり、%q で終わる", lines[1], want, last)
	}
	if strings.Contains(got, "someone") {
		t.Errorf("パスが残った:\n%s", got)
	}
	running := "goroutine 7 [running]:\n\tgoroutine running on other thread; stack unavailable\ncreated by example.com/x.New in goroutine 1\n\t/home/someone/x.go:3 +0x1\n"
	if got := shortStacks(running); !strings.Contains(got, "[running] （動いているので取れない） < example.com/x.New in goroutine 1") {
		t.Errorf("動いている goroutine: %s", got)
	}
}
