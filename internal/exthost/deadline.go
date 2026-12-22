package exthost

import "time"

// stallThreshold は、deadline の刻みの間がこれより長く空いたら、本体が止まっていたとみなす長さである（仮）。
const stallThreshold = 500 * time.Millisecond

// deadline は、拡張機能の応答を待つ期限を、本体が動いている間だけで測る。
//
// 1 つのプロセスの構成（FR-60）で利用者が <C-z> を押すと（FR-453）、本体は止まるが、時計は進む。
// 続いた直後に time.Timer の期限が切れると、応答を読む前に、動いている拡張機能を強制終了してしまう。
// そこで、短い刻みで時刻を見て、刻みの間が stallThreshold より空いたら、止まっていたとみなして期限を数え直す。
type deadline struct {
	tick  *time.Ticker
	total time.Duration
	left  time.Duration
	last  time.Time
}

func newDeadline(d time.Duration) *deadline {
	step := min(max(d/20, time.Millisecond), stallThreshold/2)
	return &deadline{tick: time.NewTicker(step), total: d, left: d, last: time.Now()}
}

// expired は、tick を受けた時点の時刻 now で、期限が切れたかを返す。
func (d *deadline) expired(now time.Time) bool {
	gap := now.Sub(d.last)
	d.last = now
	if gap > stallThreshold {
		d.left = d.total
		return false
	}
	d.left -= gap
	return d.left <= 0
}

func (d *deadline) stop() { d.tick.Stop() }
