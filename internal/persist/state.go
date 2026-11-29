package persist

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"golang.org/x/sys/unix"
)

// ErrNewerItem は、state.json の項目が、この本体の知る版より新しい版で書かれていることを表す
// （パッケージの doc の「state.json の項目と版」）。その項目は読まず、書き換えずに残す。
// 新しい本体の server が書いた項目を、古い本体の server が壊さないためである。利用者には直せないので、呼び出し側は警告にしない。
var ErrNewerItem = errors.New("persist: state item was written by a newer version")

// lockTimeout は、状態のファイルのロックを待つ間に、state.json が書き換わらないまま待つ時間の上限である（lockState）。
// ロックは読み直して書き換える間（ミリ秒の単位。負荷の下で fsync が遅いと数十ミリ秒）しか持たないので、
// その間にどの持ち主も書き換えなければ、持ち主が止まっているとみなし、書かずに誤りにする。
// 待ち始めからの時間で切らないのは、同時に書く server が多いと、止まった持ち主がいなくても待ちが持ち主の数だけ延びるためである（#463）。
// テストが短くするので変数にしている。
var lockTimeout = 2 * time.Second

// lockMaxWait は、state.json が書き換わり続けていても、ロックを待ち始めてから待つ時間の上限である（lockState）。
// ロックは LOCK_NB の flock を間を置いて試すので、待つ順は守られない。書き続ける持ち主がいると、lockTimeout の期限は延び続け、
// 待つ側がいつまでも取れないことがある（PR #464 のレビューの推奨 1）。UpdateState を呼ぶカーソルの位置の保存は、エディタのループの上で
// 同期に待つので、上限を置く。
// 値は、正当に混み合ったときの待ちより十分に長く、エディタが止まって見える時間としては短くなるよう 10 秒にした（仮）。
// 正当な混み合いの目安は、40 の書き手が同時に書く TestCursorConcurrent の最後の待ちで、同期書き込みの負荷の下で約 2 秒だった（#463 の測り）。
// テストが短くするので変数にしている。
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
// このため、ロックのファイル（state.json.lock）に排他の flock を掛け（state.json が lockTimeout の間書き換わらないか、待ち始めから
// lockMaxWait が過ぎたら、書かずに誤りを返す）、その中で state.json を読み直し、
// 読み直した中身を fn に渡して合わせさせ、一時ファイルと rename で書き換える。ほかの server が書いた項目と記録は、fn が消さない限り残る。
// state.json が無いか、中身が壊れている（ErrStateCorrupt）ときだけ、空の中身を fn に渡す（壊れた中身は捨てて書き直す）。
// 許可が無い、入出力の誤りなどで読めないときは、前の中身を消さないよう、書かずにその誤りを返す（呼び出し側が警告を出す）。
// fn が誤りを返したら、書かずにその誤りを返す。置き場のディレクトリが無ければ 0700 で作る。
func UpdateState(dir string, fn func(*State) error) error {
	if err := ensureDir(dir); err != nil {
		return err
	}
	unlock, err := lockState(filepath.Join(dir, StateFileName+lockSuffix), filepath.Join(dir, StateFileName))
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

// lockState は、ロックのファイル path を、無ければ 0600 で作り、排他の flock を掛ける。掛けたら外す関数を返す。
// 他のプロセスか goroutine が持っていれば待つ。待つ間に、ロックで守るファイル guarded（state.json）が書き換わったら、持ち主は
// 進んでいるので、待つ期限を延ばす。guarded が lockTimeout の間書き換わらなければ、持ち主が止まっているとみなして誤りを返す。
// 書き換わり続けていても、待ち始めから lockMaxWait が過ぎたら誤りを返す。
func lockState(path, guarded string) (func(), error) {
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE|unix.O_NOFOLLOW|unix.O_CLOEXEC, filePerm)
	if err != nil {
		return nil, fmt.Errorf("persist: lock: %w", err)
	}
	seen := statFile(guarded)
	start := time.Now()
	deadline, limit := start.Add(lockTimeout), start.Add(lockMaxWait)
	for {
		err = unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB)
		if err == nil {
			return func() { _ = f.Close() }, nil // 閉じるとロックも外れる。閉じる誤りは扱えない
		}
		if errors.Is(err, unix.EWOULDBLOCK) {
			if now := statFile(guarded); now != seen {
				seen, deadline = now, time.Now().Add(lockTimeout)
			}
		}
		if now := time.Now(); !errors.Is(err, unix.EWOULDBLOCK) || now.After(deadline) || now.After(limit) {
			_ = f.Close() // ロックを掛けられなかったファイルを閉じる。誤りは扱えない
			return nil, fmt.Errorf("persist: lock: %w", err)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// fileStamp は、ファイルを書き換えたかを見分けるための、i ノードの番号と更新の時刻と大きさである（lockState）。
// 書き換えは同じディレクトリの一時ファイルの rename なので、i ノードの番号が変わる（デバイスは変わらないので比べない）。
// 消えた前の i ノードの番号が次の一時ファイルに使い回されても、更新の時刻と大きさで見分ける。
// ファイルが無いか stat できなければ、ゼロの値である。
type fileStamp struct {
	ino   uint64
	mtime unix.Timespec
	size  int64
}

// statFile は、path の fileStamp を返す。
func statFile(path string) fileStamp {
	var st unix.Stat_t
	if unix.Stat(path, &st) != nil {
		return fileStamp{}
	}
	return fileStamp{ino: st.Ino, mtime: st.Mtim, size: st.Size}
}
