package persist

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"golang.org/x/sys/unix"
)

// ErrNewerItem は、state.json の項目が、この本体の知る版より新しい版で書かれていることを表す
// （パッケージの doc の「state.json の項目と版」）。その項目は読まず、書き換えずに残す。
// 新しい本体の server が書いた項目を、古い本体の server が壊さないためである。利用者には直せないので、呼び出し側は警告にしない。
var ErrNewerItem = errors.New("persist: state item was written by a newer version")

// lockMaxWait は、1 回の UpdateState が、ロックを待ち始めてから待つ時間の上限である（lockState）。
// UpdateState を呼ぶカーソルの位置の保存は、エディタのループの上で同期に待つので、上限を置く。
// 諦めた後の lockMaxWait の間は、待たずに 1 回だけ試す（gaveUp）。続けて呼んでも、同じ持ち主を待つ時間は重ならない。
// 持ち主が止まっているかは、時間から推測しない。state.json が書き換わらない時間で見分けると、fsync で待っている持ち主を
// 止まっているとみなし、待つ側の記録を捨てる（#593）。持ち主のプロセスが終われば、カーネルがロックを外す。
// 値は 10 秒にした（仮）。40 の書き手が同時に書く TestCursorConcurrent を 16 個のプロセスで同時に動かすと、中央値は 0.5 秒、
// 最長は 5.9 秒だった（条件は基本設計 4.10）。ディスクがこれより長く遅れれば、10 秒でも諦めることがある。
// テストが変えるので変数にしている。
var lockMaxWait = 10 * time.Second

// State は、state.json の中身である。項目の名前から、項目の JSON（{"version": 版, "data": 中身}）への対応を持つ。
// 読んだ項目のうち、State.SetItem で書き換えなかったものは、書くときにそのまま書き戻す（知らない名前と新しい版の項目を消さない）。
type State struct {
	items map[string]json.RawMessage
}

// item は、state.json の 1 項目の形である。
type item struct {
	Version int             `json:"version"`
	Data    json.RawMessage `json:"data"`
}

// Item は、名前が name の項目を、版が version のものとして v に読む（v は json.Unmarshal に渡す先）。
// 項目が無いか、壊れているか（JSON の形が違う、版が 1 より小さい）、version より古い版なら、ok を false にして誤りを返さない
// （古い版と壊れた項目は、SetItem で書き直す）。version より新しい版なら ErrNewerItem を返す。
func (s *State) Item(name string, version int, v any) (ok bool, err error) {
	raw, found := s.items[name]
	if !found {
		return false, nil
	}
	var it item
	if json.Unmarshal(raw, &it) != nil || it.Version < 1 || it.Version < version {
		return false, nil //nolint:nilerr // 壊れた項目と古い版の項目は無いものとして扱い、SetItem で書き直す（Item の doc）
	}
	if it.Version > version {
		return false, ErrNewerItem
	}
	// 壊れた中身は無いものとして扱い、SetItem で書き直す（Item の doc）。
	return json.Unmarshal(it.Data, v) == nil, nil
}

// SetItem は、名前が name の項目を、版が version の v（json.Marshal に渡すもの）にする。
// 今の項目が version より新しい版なら、書き換えずに ErrNewerItem を返す。
func (s *State) SetItem(name string, version int, v any) error {
	var probe struct{}
	if _, err := s.Item(name, version, &probe); errors.Is(err, ErrNewerItem) {
		return err
	}
	data, err := json.Marshal(v)
	if err != nil {
		return fmt.Errorf("persist: %w", err)
	}
	raw, err := json.Marshal(item{Version: version, Data: data})
	if err != nil {
		return fmt.Errorf("persist: %w", err)
	}
	if s.items == nil {
		s.items = map[string]json.RawMessage{}
	}
	s.items[name] = raw
	return nil
}

// ErrStateCorrupt は、state.json の中身が JSON のオブジェクトとして読めない（壊れている）ことを表す。
// UpdateState は、この誤りのときだけ、ファイルが無いときと同じく中身を捨てて空から書き直す。
var ErrStateCorrupt = errors.New("persist: state file is not a JSON object")

// ReadState は、置き場 dir の state.json を読む。ロックは掛けない（書く側が rename で置き換えるので、前か後の全体を読む）。
// 無ければ os.ErrNotExist を包んだ誤りを、JSON のオブジェクトとして読めなければ ErrStateCorrupt を包んだ誤りを返す。
// 許可が無い、入出力の誤りなどで読めなければ、その誤りを包んで返す。
func ReadState(dir string) (*State, error) {
	path := filepath.Join(dir, StateFileName)
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("persist: %w", err)
	}
	var items map[string]json.RawMessage
	if err := json.Unmarshal(data, &items); err != nil {
		return nil, fmt.Errorf("%w: %s: %w", ErrStateCorrupt, path, err)
	}
	if items == nil {
		return nil, fmt.Errorf("%w: %s", ErrStateCorrupt, path)
	}
	return &State{items: items}, nil
}

// UpdateState は、置き場 dir の state.json を、fn で書き換える（項目に依らない、読み直して合わせて書く手順）。
//
// 同じ state.json を、複数の server（tmux の window ごとに 1 つ。FR-59）が書く。
// このため、ロックのファイル（state.json.lock）に排他の flock を掛け（待ち始めから lockMaxWait が過ぎたら、書かずに誤りを返す）、
// その中で state.json を読み直し、
// 読み直した中身を fn に渡して合わせさせ、一時ファイルと rename で書き換える。ほかの server が書いた項目と記録は、fn が消さない限り残る。
// state.json が無いか、中身が壊れている（ErrStateCorrupt）ときだけ、空の中身を fn に渡す（壊れた中身は捨てて書き直す）。
// 許可が無い、入出力の誤りなどで読めないときは、前の中身を消さないよう、書かずにその誤りを返す（呼び出し側が警告を出す）。
// fn が誤りを返したら、書かずにその誤りを返す。置き場のディレクトリが無ければ 0700 で作る。
func UpdateState(dir string, fn func(*State) error) error {
	if err := ensureDir(dir); err != nil {
		return err
	}
	unlock, err := lockState(filepath.Join(dir, StateFileName+lockSuffix))
	if err != nil {
		return err
	}
	defer unlock()
	st, err := ReadState(dir)
	switch {
	case err == nil:
	case errors.Is(err, os.ErrNotExist), errors.Is(err, ErrStateCorrupt):
		st = &State{items: map[string]json.RawMessage{}}
	default:
		return err
	}
	if ferr := fn(st); ferr != nil {
		return ferr
	}
	data, err := json.MarshalIndent(st.items, "", "  ")
	if err != nil {
		return fmt.Errorf("persist: %w", err)
	}
	return writeFileAtomic(filepath.Join(dir, StateFileName), append(data, '\n'))
}

// gaveUp は、ロックのファイルのパスごとの、待って諦めた時刻である（lockState）。
//
// server を終えるときは、閉じたファイルのカーソルの位置、残っていたファイルの位置、入力の履歴を続けて残す。
// 諦めた相手は止まっている見込みが高いので、そのたびに lockMaxWait を待つと、結果が変わらないまま、待ちが回数だけ重なる（#593）。
// パスごとに分けるのは、置き場の違う書き手（並行して動くテストなど）の間で混ざらないようにするためである。
var gaveUp = struct {
	sync.Mutex
	at map[string]time.Time
}{at: map[string]time.Time{}}

// lockWait は、ロックのファイル path を待つ時間の上限を返す。待って諦めてから lockMaxWait が過ぎるまでは 0（1 回だけ試す）である。
// 時間が過ぎたら待ちに戻すのは、後のふつうの混み合いで、待てば取れる記録を捨てないためである。
func lockWait(path string) time.Duration {
	gaveUp.Lock()
	defer gaveUp.Unlock()
	if at, ok := gaveUp.at[path]; ok && time.Since(at) < lockMaxWait {
		return 0
	}
	return lockMaxWait
}

// noteLock は、ロックのファイル path を待った結果を記録する。取れたら諦めた記録を消し、wait まで待って取れなければ時刻を記録する。
// 1 回だけ試して（wait が 0）取れなかったときは、時刻を変えない。変えると、続けて試す間は、待ちに戻らなくなる。
func noteLock(path string, wait time.Duration, ok bool) {
	gaveUp.Lock()
	defer gaveUp.Unlock()
	switch {
	case ok:
		delete(gaveUp.at, path)
	case wait > 0:
		gaveUp.at[path] = time.Now()
	}
}

// lockState は、ロックのファイル path を、無ければ 0600 で作り、排他の flock を掛ける。掛けたら外す関数を返す。
// 他のプロセスか goroutine が持っていれば待ち、待ち始めから lockMaxWait が過ぎたら誤りを返す。
// 誤りを返した後の lockMaxWait の間は、待たずに 1 回だけ試す。その間に取れたら、次からはまた待つ。
func lockState(path string) (func(), error) {
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE|unix.O_NOFOLLOW|unix.O_CLOEXEC, filePerm)
	if err != nil {
		return nil, fmt.Errorf("persist: lock: %w", err)
	}
	wait := lockWait(path)
	deadline := time.Now().Add(wait)
	for {
		err = unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB)
		if err == nil {
			noteLock(path, wait, true)
			return func() { _ = f.Close() }, nil // 閉じるとロックも外れる。閉じる誤りは扱えない
		}
		busy := errors.Is(err, unix.EWOULDBLOCK)
		if !busy || !time.Now().Before(deadline) {
			if busy {
				noteLock(path, wait, false)
			}
			_ = f.Close() // ロックを掛けられなかったファイルを閉じる。誤りは扱えない
			return nil, fmt.Errorf("persist: lock: %w", err)
		}
		time.Sleep(10 * time.Millisecond)
	}
}
